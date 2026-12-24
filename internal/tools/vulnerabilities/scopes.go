// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package vulnerabilities

import (
	"context"
	"errors"
	"fmt"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// GitLab answers the same vulnerability list and the same count by severity
// for a group, every project below it included, and for the projects the
// caller added to their own instance Security Dashboard. The documents, the
// filters and the output are the project's; what differs is which filters
// each scope takes.

// groupFilterVariables and groupFilterArguments are the filters only a group
// takes, and projectIDVariable and projectIDArgument the one a group and the
// instance do.
const (
	projectIDVariable = `
  $projectId: [ID!]`
	projectIDArgument = `
      projectId: $projectId`
	groupFilterVariables = projectIDVariable + `
  $securityAttributesFilters: [AttributeFilterInput!]`
	groupFilterArguments = projectIDArgument + `
      securityAttributesFilters: $securityAttributesFilters`
)

const queryListGroupVulnerabilities = `
query(
  $groupPath: ID!` + pageVariables + filterVariables + advancedFilterVariables + groupFilterVariables + `
) {
  group(fullPath: $groupPath) {
    vulnerabilities(` + pageArguments + filterArguments + advancedFilterArguments + groupFilterArguments + `
    ) {` + pageSelection + `
    }
  }
}
`

const queryListInstanceVulnerabilities = `
query(` + pageVariables + filterVariables + projectIDVariable + `
) {
  vulnerabilities(` + pageArguments + filterArguments + projectIDArgument + `
  ) {` + pageSelection + `
  }
}
`

const queryGroupSeverityCount = `
query(
  $groupPath: ID!
  $capped: Boolean` + filterVariables + advancedFilterVariables + groupFilterVariables + `
) {
  group(fullPath: $groupPath) {
    vulnerabilitySeveritiesCount(
      capped: $capped` + filterArguments + advancedFilterArguments + groupFilterArguments + `
    ) {` + severityCountSelection + `}
  }
}
`

const queryInstanceSeverityCount = `
query(
  $capped: Boolean` + filterVariables + projectIDVariable + `
) {
  instanceSecurityDashboard {
    vulnerabilitySeveritiesCount(
      capped: $capped` + filterArguments + projectIDArgument + `
    ) {` + severityCountSelection + `}
  }
}
`

// ProjectFilterInput narrows a group or the instance to some of its projects.
type ProjectFilterInput struct {
	ProjectID []toolutil.StringOrInt `json:"project_id,omitempty" jsonschema:"Only the vulnerabilities of these projects: numeric IDs or global IDs (gid://gitlab/Project/42), not paths"`
}

// variables adds the projects the caller named to vars.
func (f ProjectFilterInput) variables(vars map[string]any) error {
	projects, err := projectIDs(f.ProjectID)
	if err != nil {
		return err
	}
	setList(vars, "projectId", projects)
	return nil
}

// GroupFilterInput holds the filters only a group takes.
type GroupFilterInput struct {
	ProjectFilterInput
	SecurityAttributes []SecurityAttributeFilterInput `json:"security_attributes,omitempty" jsonschema:"Only the vulnerabilities of projects whose security attributes match every one of these filters, at most 20. Needs advanced search and GitLab 19.5"`
}

// variables adds the filters the caller gave to vars.
func (f GroupFilterInput) variables(vars map[string]any) error {
	attributes, err := securityAttributeVariable(f.SecurityAttributes)
	if err != nil {
		return err
	}
	if len(attributes) > 0 {
		vars["securityAttributesFilters"] = attributes
	}
	return f.ProjectFilterInput.variables(vars)
}

// groupFilterEnumOverrides publishes the operators of the security attribute
// filters.
func groupFilterEnumOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		toolutil.SchemaEnumOverride("security_attributes.operator", securityAttributeOperators...),
	}
}

// GroupListInput is the input for listing the vulnerabilities of a group.
type GroupListInput struct {
	GroupPath string `json:"group_path" jsonschema:"Full path of the group (e.g. my-group/my-subgroup). Every project below it is covered,required"`
	GroupFilterInput
	FilterInput
	AdvancedFilterInput
	PageInput
}

// GroupList retrieves the vulnerabilities of every project below a group.
func GroupList(ctx context.Context, client *gitlabclient.Client, input GroupListInput) (ListOutput, error) {
	const op = "vulnerability_group_list"
	if input.GroupPath == "" {
		return ListOutput{}, toolutil.ErrRequiredString(op, "group_path")
	}
	vars, flags, err := input.PageInput.variables(queryListGroupVulnerabilities, ownedListCost)
	if err == nil {
		err = errors.Join(input.GroupFilterInput.variables(vars), input.FilterInput.variables(vars), input.AdvancedFilterInput.variables(vars))
	}
	if err != nil {
		return ListOutput{}, fmt.Errorf("%s: %w", op, err)
	}
	vars["groupPath"] = input.GroupPath

	var resp struct {
		Data struct {
			Group *gqlVulnerabilitiesOwner `json:"group"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	_, err = client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     toolutil.TrimGraphQLDocument(queryListGroupVulnerabilities, vars, flags...),
		Variables: vars,
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithHint(op, err, "verify group_path is the group's full path and your token can read its vulnerabilities, which needs the Developer role on the group")
	}
	if resp.Data.Group == nil {
		return ListOutput{}, groupNotFound(op, input.GroupPath, resp.Errors)
	}
	return listPage(op, "the group's vulnerabilities", resp.Data.Group.Vulnerabilities, resp.Errors)
}

// groupNotFound reports a group GitLab answered null for: with GitLab's own
// reason when it gave one, and otherwise as a group that does not exist or
// that the caller cannot read, which GitLab does not tell apart.
func groupNotFound(op, groupPath string, responseErrors []toolutil.GraphQLError) error {
	if err := toolutil.GraphQLTopLevelError(op, responseErrors); err != nil {
		return err
	}
	return fmt.Errorf("%s: group %q not found, or this token cannot read it", op, groupPath)
}

// InstanceListInput is the input for listing the vulnerabilities of the
// projects on the caller's instance Security Dashboard.
type InstanceListInput struct {
	ProjectFilterInput
	FilterInput
	PageInput
}

// InstanceList retrieves the vulnerabilities of the projects the caller added
// to their instance Security Dashboard.
func InstanceList(ctx context.Context, client *gitlabclient.Client, input InstanceListInput) (ListOutput, error) {
	const op = "vulnerability_instance_list"
	vars, flags, err := input.PageInput.variables(queryListInstanceVulnerabilities, instanceListCost)
	if err == nil {
		err = errors.Join(input.ProjectFilterInput.variables(vars), input.FilterInput.variables(vars))
	}
	if err != nil {
		return ListOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	var resp struct {
		Data   gqlVulnerabilitiesOwner `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	_, err = client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     toolutil.TrimGraphQLDocument(queryListInstanceVulnerabilities, vars, flags...),
		Variables: vars,
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithHint(op, err, instanceDashboardHint)
	}
	return listPage(op, "the vulnerabilities of your instance Security Dashboard", resp.Data.Vulnerabilities, resp.Errors)
}

// instanceDashboardHint names what the instance scope needs, which is not an
// administrator's role: the dashboard is the caller's own list of projects.
const instanceDashboardHint = "the instance Security Dashboard needs GitLab Ultimate and holds only the projects you added to it; use vulnerability.group_list or vulnerability.list for others"

// GroupSeverityCountInput is the input for counting a group's vulnerabilities
// by severity.
type GroupSeverityCountInput struct {
	GroupPath string `json:"group_path" jsonschema:"Full path of the group (e.g. my-group/my-subgroup). Every project below it is counted,required"`
	CappedInput
	GroupFilterInput
	FilterInput
	AdvancedFilterInput
}

// GroupSeverityCount counts the vulnerabilities of every project below a
// group by severity.
func GroupSeverityCount(ctx context.Context, client *gitlabclient.Client, input GroupSeverityCountInput) (SeverityCountOutput, error) {
	const op = "vulnerability_group_severity_count"
	if input.GroupPath == "" {
		return SeverityCountOutput{}, toolutil.ErrRequiredString(op, "group_path")
	}
	vars := map[string]any{"groupPath": input.GroupPath}
	setFlag(vars, "capped", input.Capped)
	if err := errors.Join(input.GroupFilterInput.variables(vars), input.FilterInput.variables(vars), input.AdvancedFilterInput.variables(vars)); err != nil {
		return SeverityCountOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	var resp struct {
		Data struct {
			Group *gqlSeverityCountOwner `json:"group"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	_, err := client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     toolutil.TrimGraphQLDocument(queryGroupSeverityCount, vars),
		Variables: vars,
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return SeverityCountOutput{}, toolutil.WrapErrWithHint(op, err, "verify group_path is the group's full path and your token can read its vulnerabilities, which needs the Developer role on the group")
	}
	if resp.Data.Group == nil {
		return SeverityCountOutput{}, groupNotFound(op, input.GroupPath, resp.Errors)
	}
	return severityCounts(op, fmt.Sprintf("group %q", input.GroupPath), resp.Data.Group, resp.Errors)
}

// InstanceSeverityCountInput is the input for counting the vulnerabilities of
// the caller's instance Security Dashboard by severity.
type InstanceSeverityCountInput struct {
	CappedInput
	ProjectFilterInput
	FilterInput
}

// InstanceSeverityCount counts the vulnerabilities of the projects on the
// caller's instance Security Dashboard by severity.
func InstanceSeverityCount(ctx context.Context, client *gitlabclient.Client, input InstanceSeverityCountInput) (SeverityCountOutput, error) {
	const op = "vulnerability_instance_severity_count"
	vars := map[string]any{}
	setFlag(vars, "capped", input.Capped)
	if err := errors.Join(input.ProjectFilterInput.variables(vars), input.FilterInput.variables(vars)); err != nil {
		return SeverityCountOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	var resp struct {
		Data struct {
			Dashboard *gqlSeverityCountOwner `json:"instanceSecurityDashboard"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	_, err := client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     toolutil.TrimGraphQLDocument(queryInstanceSeverityCount, vars),
		Variables: vars,
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return SeverityCountOutput{}, toolutil.WrapErrWithHint(op, err, instanceDashboardHint)
	}
	return severityCounts(op, "your instance Security Dashboard", resp.Data.Dashboard, resp.Errors)
}
