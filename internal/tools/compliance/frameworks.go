// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"
	"fmt"
	"slices"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// queryListFrameworks reads a page of the frameworks a namespace may use: its
// top-level group's, and those of the group the organization manages
// compliance from. count is GitLab 18.6's.
const queryListFrameworks = `
query($fullPath: ID!, $ids: [ComplianceManagementFrameworkID!], $search: String, $sort: ComplianceFrameworkSort, $first: Int, $after: String, $last: Int, $before: String, $withCount: Boolean!) {
  namespace(fullPath: $fullPath) {
    complianceFrameworks(ids: $ids, search: $search, sort: $sort, first: $first, after: $after, last: $last, before: $before) {
      count @include(if: $withCount)
      nodes { id name description color default updatedAt namespaceId editPath }
      pageInfo { hasNextPage hasPreviousPage endCursor startCursor }
    }
  }
}`

// queryListProjectFrameworks reads a page of the frameworks a project carries,
// with the count of 18.6 as [queryListFrameworks] does.
const queryListProjectFrameworks = `
query($fullPath: ID!, $sort: ComplianceFrameworkSort, $first: Int, $after: String, $last: Int, $before: String, $withCount: Boolean!) {
  project(fullPath: $fullPath) {
    complianceFrameworks(sort: $sort, first: $first, after: $after, last: $last, before: $before) {
      count @include(if: $withCount)
      nodes { id name description color default updatedAt namespaceId editPath }
      pageInfo { hasNextPage hasPreviousPage endCursor startCursor }
    }
  }
}`

// queryGetFramework reads one framework with what it is made of and a page of
// the projects that carry it. GitLab holds at most 50 requirements in a
// framework and 5 controls in a requirement, so both come whole; it pages the
// security policies by 20 and no more, so the rest are said to be missing.
// securityPolicies is GitLab 19.0's, and hasActiveProjects 19.5's.
const queryGetFramework = `
query($fullPath: ID!, $id: ComplianceManagementFrameworkID!, $first: Int, $after: String, $last: Int, $before: String, $withSecurityPolicies: Boolean!, $withActiveProjects: Boolean!) {
  namespace(fullPath: $fullPath) {
    complianceFrameworks(id: $id) {
      nodes {
        id name description color default updatedAt namespaceId editPath
        complianceRequirements {
          nodes {
            id name description
            complianceRequirementsControls {
              nodes { id name controlType expression externalControlName externalUrl pingEnabled }
            }
          }
        }
        securityPolicies @include(if: $withSecurityPolicies) {
          nodes {
            name type
            hasActiveProjects @include(if: $withActiveProjects)
            source {
              ... on ProjectSecurityPolicySource { project { fullPath } }
              ... on GroupSecurityPolicySource { inherited namespace { fullPath } }
            }
          }
          pageInfo { hasNextPage }
        }
        projects(first: $first, after: $after, last: $last, before: $before) {
          count
          nodes { id name fullPath webUrl }
          pageInfo { hasNextPage hasPreviousPage endCursor startCursor }
        }
      }
    }
  }
}`

// The labels the framework reads report their errors under.
const (
	opFrameworkList        = "list_compliance_frameworks"
	opFrameworkListProject = "list_project_compliance_frameworks"
	opFrameworkGet         = "get_compliance_framework"
)

// The flags the framework documents put their newer fields behind: the count of
// both lists, from 18.6, and the two of [queryGetFramework], from 19.0 and
// 19.5.
const (
	flagCount            = "withCount"
	flagSecurityPolicies = "withSecurityPolicies"
	flagActiveProjects   = "withActiveProjects"
)

// What a caller can check when a framework read answers nothing.
const (
	hintFramework = "verify framework_id is the framework's numeric ID (from compliance.framework_list) and that namespace_path is a group of the top-level group that defines it"
	hintProject   = "verify project_path is the full namespace/project path, not a numeric ID"

	needsMembership = "listing the frameworks of a group needs membership of it"
	needsReporter   = "listing the frameworks of a project needs at least the Reporter role in it and a Premium or Ultimate license"
)

// Framework is one compliance framework.
type Framework struct {
	ID          int64  `json:"id"                    jsonschema:"Numeric ID of the framework"`
	GID         string `json:"gid"                   jsonschema:"GraphQL global ID of the framework"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Color       string `json:"color"                 jsonschema:"Color of the framework's label, as #RRGGBB"`
	Default     bool   `json:"default"               jsonschema:"Whether GitLab gives the framework to every new project of the group"`
	NamespaceID int64  `json:"namespace_id"          jsonschema:"Numeric ID of the group that defines the framework"`
	UpdatedAt   string `json:"updated_at,omitempty"`
	EditPath    string `json:"edit_path"             jsonschema:"Path of the framework's page on the GitLab instance"`
}

// FrameworkRequirement is one requirement of a framework with its controls.
type FrameworkRequirement struct {
	ID          int64     `json:"id"                 jsonschema:"Numeric ID of the requirement"`
	GID         string    `json:"gid"                jsonschema:"GraphQL global ID of the requirement"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Controls    []Control `json:"controls,omitempty" jsonschema:"What GitLab checks for the requirement. Absent for a requirement nothing checks"`
}

// Control is one control of a requirement. GitLab never returns the secret
// token of an external one.
type Control struct {
	ID                  int64  `json:"id"                              jsonschema:"Numeric ID of the control"`
	GID                 string `json:"gid"                             jsonschema:"GraphQL global ID of the control"`
	Name                string `json:"name"                            jsonschema:"Name of the predefined control, or external_control"`
	ControlType         string `json:"control_type"                    jsonschema:"internal for a check GitLab runs, external for one a service answers"`
	Expression          string `json:"expression,omitempty"            jsonschema:"What an internal control checks, as the JSON GitLab stores"`
	ExternalControlName string `json:"external_control_name,omitempty" jsonschema:"Name given to an external control"`
	ExternalURL         string `json:"external_url,omitempty"          jsonschema:"Address GitLab sends the project to for an external control"`
	PingEnabled         bool   `json:"ping_enabled"                    jsonschema:"Whether GitLab pings the service of an external control"`
}

// FrameworkPolicy is one security policy scoped to a framework.
type FrameworkPolicy struct {
	Name              string `json:"name"`
	Type              string `json:"type,omitempty"`
	HasActiveProjects *bool  `json:"has_active_projects,omitempty" jsonschema:"Whether the policy applies to a project that is not archived, in which case GitLab refuses to delete the framework. Absent before GitLab 19.5"`
	Source            string `json:"source,omitempty"              jsonschema:"Full path of the project or group that defines the policy"`
	Inherited         bool   `json:"inherited,omitempty"           jsonschema:"Whether the policy comes from a parent group"`
}

// ProjectRef names a project.
type ProjectRef struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	FullPath string `json:"full_path"`
	WebURL   string `json:"web_url,omitempty"`
}

// ListFrameworksInput selects a page of the frameworks a group may use.
type ListFrameworksInput struct {
	NamespacePath string  `json:"namespace_path"          jsonschema:"Full path of a group. A group below another answers with the frameworks of its top-level group, since GitLab keeps them there,required"`
	Search        string  `json:"search,omitempty"        jsonschema:"Only frameworks whose name matches this text"`
	FrameworkIDs  []int64 `json:"framework_ids,omitempty" jsonschema:"Only the frameworks with these numeric IDs"`
	Sort          string  `json:"sort,omitempty"          jsonschema:"Order of the frameworks. GitLab lists the last updated first when it is omitted"`
	toolutil.GraphQLCursorPaginationInput
}

// ListProjectFrameworksInput selects a page of the frameworks of a project.
type ListProjectFrameworksInput struct {
	ProjectPath string `json:"project_path"   jsonschema:"Full path of the project (namespace/project),required"`
	Sort        string `json:"sort,omitempty" jsonschema:"Order of the frameworks. GitLab lists the last updated first when it is omitted"`
	toolutil.GraphQLCursorPaginationInput
}

// ListFrameworksOutput is a page of frameworks. The total is a pointer because
// a release before 18.6 does not count them, and no framework is a count.
type ListFrameworksOutput struct {
	toolutil.HintableOutput
	Frameworks []Framework                      `json:"frameworks"`
	TotalCount *int64                           `json:"total_count,omitempty" jsonschema:"Frameworks that match, in every page. Absent, and so unknown, before GitLab 18.6"`
	Pagination toolutil.GraphQLPaginationOutput `json:"pagination"`

	// partial is GitLab's account of a page it answered in part, empty for a
	// page answered whole, and the formatter's to name.
	partial string
}

// GetFrameworkInput names one framework and a page of its projects.
type GetFrameworkInput struct {
	NamespacePath string `json:"namespace_path" jsonschema:"Full path of the top-level group that defines the framework. The path of a group below it works too, but GitLab may then answer only the projects of that group,required"`
	FrameworkID   int64  `json:"framework_id"   jsonschema:"Numeric ID of the framework (from compliance.framework_list),required"`
	toolutil.GraphQLCursorPaginationInput
}

// GetFrameworkOutput is one framework, what it is made of and a page of the
// projects that carry it.
type GetFrameworkOutput struct {
	toolutil.HintableOutput
	Framework
	Requirements            []FrameworkRequirement           `json:"requirements,omitempty"              jsonschema:"Every requirement of the framework"`
	SecurityPolicies        []FrameworkPolicy                `json:"security_policies,omitempty"         jsonschema:"Security policies scoped to the framework, the first 20"`
	MoreSecurityPolicies    bool                             `json:"more_security_policies,omitempty"    jsonschema:"Whether the framework has more security policies than the 20 GitLab answers"`
	SecurityPoliciesUnknown bool                             `json:"security_policies_unknown,omitempty" jsonschema:"True on a GitLab before 19.0, which does not answer the security policies of a framework: it may have some"`
	Projects                []ProjectRef                     `json:"projects"                            jsonschema:"Projects that carry the framework, a page of them"`
	ProjectsCount           int64                            `json:"projects_count"                      jsonschema:"Projects that carry the framework, in every page, the ones the token cannot see included. Only those of the subgroup when GitLab limits them to the one namespace_path names"`
	ProjectsPagination      toolutil.GraphQLPaginationOutput `json:"projects_pagination"`

	// partial is GitLab's account of what it answered null in the framework.
	partial string
}

// gqlFramework is a framework as every document of the package selects it.
type gqlFramework struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Color       string `json:"color"`
	Default     bool   `json:"default"`
	UpdatedAt   string `json:"updatedAt"`
	NamespaceID string `json:"namespaceId"`
	EditPath    string `json:"editPath"`
}

// gqlFrameworkPage is a page of frameworks with how many match in all, null
// from a release that was not asked.
type gqlFrameworkPage struct {
	page[gqlFramework]
	Count *int64 `json:"count"`
}

// gqlRequirement is a requirement with its controls.
type gqlRequirement struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Controls    *nodes[gqlControl] `json:"complianceRequirementsControls"`
}

// gqlControl is a control as every document of the package selects it.
type gqlControl struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	ControlType         string `json:"controlType"`
	Expression          string `json:"expression"`
	ExternalControlName string `json:"externalControlName"`
	ExternalURL         string `json:"externalUrl"`
	PingEnabled         bool   `json:"pingEnabled"`
}

// gqlProjectRef is a project as the framework's page of them names it.
type gqlProjectRef struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	FullPath string `json:"fullPath"`
	WebURL   string `json:"webUrl"`
}

// gqlProjectPage is a page of projects with how many there are in all.
type gqlProjectPage struct {
	page[gqlProjectRef]
	Count int64 `json:"count"`
}

// gqlPath is an object read for its path alone, null for one GitLab does not
// show the caller.
type gqlPath struct {
	FullPath string `json:"fullPath"`
}

// gqlPolicy is a security policy of a framework. Its source is a project or a
// group, and only the fields of the one it is are answered.
type gqlPolicy struct {
	Name              string `json:"name"`
	Type              string `json:"type"`
	HasActiveProjects *bool  `json:"hasActiveProjects"`
	Source            *struct {
		Inherited bool     `json:"inherited"`
		Project   *gqlPath `json:"project"`
		Namespace *gqlPath `json:"namespace"`
	} `json:"source"`
}

// gqlFrameworkDetail is a framework as [queryGetFramework] selects it.
type gqlFrameworkDetail struct {
	gqlFramework
	Requirements *nodes[gqlRequirement] `json:"complianceRequirements"`
	Policies     *struct {
		Nodes    []*gqlPolicy `json:"nodes"`
		PageInfo struct {
			HasNextPage bool `json:"hasNextPage"`
		} `json:"pageInfo"`
	} `json:"securityPolicies"`
	Projects *gqlProjectPage `json:"projects"`
}

// frameworksOf is the frameworks of the namespace or the project a document
// names, null when GitLab does not let the caller list them.
type frameworksOf[P any] struct {
	Frameworks *P `json:"complianceFrameworks"`
}

// namespaceData is the data of a read of a namespace, null for one GitLab does
// not find or does not show the caller.
type namespaceData[P any] struct {
	Namespace *frameworksOf[P] `json:"namespace"`
}

// projectData is the data of a read of a project, null as a namespace is.
type projectData[P any] struct {
	Project *frameworksOf[P] `json:"project"`
}

// output converts a framework.
func (f gqlFramework) output() Framework {
	return Framework{
		ID:          gidNumber(f.ID),
		GID:         f.ID,
		Name:        f.Name,
		Description: f.Description,
		Color:       f.Color,
		Default:     f.Default,
		NamespaceID: gidNumber(f.NamespaceID),
		UpdatedAt:   f.UpdatedAt,
		EditPath:    f.EditPath,
	}
}

// output converts a requirement with its controls.
func (r gqlRequirement) output() FrameworkRequirement {
	return FrameworkRequirement{
		ID:          gidNumber(r.ID),
		GID:         r.ID,
		Name:        r.Name,
		Description: r.Description,
		Controls:    nested(r.Controls, gqlControl.output),
	}
}

// output converts a control.
func (c gqlControl) output() Control {
	return Control{
		ID:                  gidNumber(c.ID),
		GID:                 c.ID,
		Name:                c.Name,
		ControlType:         c.ControlType,
		Expression:          c.Expression,
		ExternalControlName: c.ExternalControlName,
		ExternalURL:         c.ExternalURL,
		PingEnabled:         c.PingEnabled,
	}
}

// output converts a project.
func (p gqlProjectRef) output() ProjectRef {
	return ProjectRef{ID: gidNumber(p.ID), Name: p.Name, FullPath: p.FullPath, WebURL: p.WebURL}
}

// output converts a policy with the path of whichever source it has.
func (p gqlPolicy) output() FrameworkPolicy {
	out := FrameworkPolicy{Name: p.Name, Type: p.Type, HasActiveProjects: p.HasActiveProjects}
	if p.Source == nil {
		return out
	}
	out.Inherited = p.Source.Inherited
	for _, source := range []*gqlPath{p.Source.Project, p.Source.Namespace} {
		if source != nil {
			out.Source = source.FullPath
		}
	}
	return out
}

// nested converts a connection inside an object, null for one GitLab does not
// show.
func nested[N, I any](connection *nodes[N], convert func(N) I) []I {
	if connection == nil {
		return nil
	}
	return toolutil.NestedNodes(connection.Nodes, convert)
}

// ListFrameworks returns a page of the frameworks a group may use.
func ListFrameworks(ctx context.Context, client *gitlabclient.Client, input ListFrameworksInput) (ListFrameworksOutput, error) {
	path, err := requirePath("namespace_path", input.NamespacePath)
	if err != nil {
		return ListFrameworksOutput{}, err
	}
	if invalid := requireIDs("framework_ids", input.FrameworkIDs); invalid != nil {
		return ListFrameworksOutput{}, invalid
	}
	vars, err := input.Variables(queryListFrameworks)
	if err != nil {
		return ListFrameworksOutput{}, fmt.Errorf("%s: %w", opFrameworkList, err)
	}
	vars["fullPath"] = path
	if input.FrameworkIDs != nil {
		vars["ids"] = gids(gidFramework, input.FrameworkIDs)
	}
	setText(vars, "search", input.Search)
	setText(vars, "sort", input.Sort)
	data, said, err := read[namespaceData[gqlFrameworkPage]](ctx, client, opFrameworkList, queryListFrameworks, vars, flagCount)
	if err != nil {
		return ListFrameworksOutput{}, err
	}
	if data.Namespace == nil {
		return ListFrameworksOutput{}, missing(opFrameworkList, hintNamespace, said)
	}
	return frameworkPage(opFrameworkList, needsMembership, data.Namespace.Frameworks, said)
}

// ListProjectFrameworks returns a page of the frameworks a project carries.
func ListProjectFrameworks(ctx context.Context, client *gitlabclient.Client, input ListProjectFrameworksInput) (ListFrameworksOutput, error) {
	path, err := requirePath("project_path", input.ProjectPath)
	if err != nil {
		return ListFrameworksOutput{}, err
	}
	vars, err := input.Variables(queryListProjectFrameworks)
	if err != nil {
		return ListFrameworksOutput{}, fmt.Errorf("%s: %w", opFrameworkListProject, err)
	}
	vars["fullPath"] = path
	setText(vars, "sort", input.Sort)
	data, said, err := read[projectData[gqlFrameworkPage]](ctx, client, opFrameworkListProject, queryListProjectFrameworks, vars, flagCount)
	if err != nil {
		return ListFrameworksOutput{}, err
	}
	if data.Project == nil {
		return ListFrameworksOutput{}, missing(opFrameworkListProject, hintProject, said)
	}
	return frameworkPage(opFrameworkListProject, needsReporter, data.Project.Frameworks, said)
}

// frameworkPage converts the page either list was answered.
func frameworkPage(op, needs string, answered *gqlFrameworkPage, said []toolutil.GraphQLError) (ListFrameworksOutput, error) {
	if answered == nil || answered.Nodes == nil {
		return ListFrameworksOutput{}, withheld(op, "the compliance frameworks", needs, said)
	}
	frameworks, nulled := toolutil.NodesAnswered(answered.Nodes, gqlFramework.output)
	partial, err := toolutil.GraphQLPartialPage(op, said, len(frameworks), nulled)
	if err != nil {
		return ListFrameworksOutput{}, err
	}
	return ListFrameworksOutput{
		Frameworks: frameworks,
		TotalCount: answered.Count,
		Pagination: toolutil.PageInfoToOutput(answered.PageInfo),
		partial:    partial,
	}, nil
}

// GetFramework returns one framework with its requirements, controls, security
// policies and a page of its projects.
func GetFramework(ctx context.Context, client *gitlabclient.Client, input GetFrameworkInput) (GetFrameworkOutput, error) {
	path, err := requirePath("namespace_path", input.NamespacePath)
	if err != nil {
		return GetFrameworkOutput{}, err
	}
	if input.FrameworkID <= 0 {
		return GetFrameworkOutput{}, toolutil.ErrRequiredInt64(opFrameworkGet, "framework_id")
	}
	vars, err := input.Variables(queryGetFramework)
	if err != nil {
		return GetFrameworkOutput{}, fmt.Errorf("%s: %w", opFrameworkGet, err)
	}
	vars["fullPath"] = path
	vars["id"] = toolutil.FormatGID(gidFramework, input.FrameworkID)
	data, said, served, err := readServed[namespaceData[nodes[gqlFrameworkDetail]]](ctx, client, opFrameworkGet, queryGetFramework, vars, []string{flagSecurityPolicies, flagActiveProjects})
	if err != nil {
		return GetFrameworkOutput{}, err
	}
	if data.Namespace == nil {
		return GetFrameworkOutput{}, missing(opFrameworkGet, hintNamespace, said)
	}
	if data.Namespace.Frameworks == nil || data.Namespace.Frameworks.Nodes == nil {
		return GetFrameworkOutput{}, withheld(opFrameworkGet, "the compliance frameworks", needsMembership, said)
	}
	found := data.Namespace.Frameworks.Nodes
	if len(found) == 0 || found[0] == nil {
		return GetFrameworkOutput{}, missing(opFrameworkGet, hintFramework, said)
	}
	return found[0].detail(slices.Contains(served, flagSecurityPolicies), said), nil
}

// detail converts a framework read whole. withPolicies says whether this
// release was asked for the security policies: null is then something GitLab
// hides, and otherwise something nobody asked.
func (f gqlFrameworkDetail) detail(withPolicies bool, said []toolutil.GraphQLError) GetFrameworkOutput {
	out := GetFrameworkOutput{
		Framework:               f.output(),
		Requirements:            nested(f.Requirements, gqlRequirement.output),
		SecurityPoliciesUnknown: !withPolicies,
		Projects:                []ProjectRef{},
	}
	nulled := requirementNulls(f.Requirements)
	if f.Policies == nil {
		if withPolicies {
			nulled++
		}
	} else {
		out.SecurityPolicies = toolutil.NestedNodes(f.Policies.Nodes, gqlPolicy.output)
		out.MoreSecurityPolicies = f.Policies.PageInfo.HasNextPage
		nulled += toolutil.HiddenNodes(f.Policies.Nodes)
	}
	if f.Projects == nil {
		nulled++
	} else {
		out.Projects, _ = toolutil.NodesAnswered(f.Projects.Nodes, gqlProjectRef.output)
		out.ProjectsCount = f.Projects.Count
		out.ProjectsPagination = toolutil.PageInfoToOutput(f.Projects.PageInfo)
		nulled += toolutil.HiddenNodes(f.Projects.Nodes)
	}
	// The framework itself was answered, so the page is never empty and
	// GraphQLPartialPage has no error to return.
	out.partial, _ = toolutil.GraphQLPartialPage(opFrameworkGet, said, 1, nulled)
	return out
}

// requirementNulls counts what GitLab answered null in the requirements of a
// framework: the connection, a requirement, a requirement's controls or one of
// them. Left out in silence, each would read as something the framework does
// not have.
func requirementNulls(requirements *nodes[gqlRequirement]) int {
	count := requirements.hidden()
	if requirements == nil {
		return count
	}
	return count + toolutil.SumNodes(requirements.Nodes, func(r gqlRequirement) int { return r.Controls.hidden() })
}

// setText sends a filter the caller gave. An empty one filters nothing, so it
// is left out.
func setText(vars map[string]any, name, value string) {
	if value != "" {
		vars[name] = value
	}
}

// setGiven sends each field the caller gave, the empty ones included: what an
// empty text means is GitLab's to say.
func setGiven(fields map[string]any, given map[string]*string) {
	for name, value := range given {
		if value != nil {
			fields[name] = *value
		}
	}
}
