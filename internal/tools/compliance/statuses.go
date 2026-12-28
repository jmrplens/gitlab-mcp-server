// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// queryListStatuses reads a page of the statuses of the requirements the
// projects of a group are held to. notApplicableCount is GitLab 19.6's.
const queryListStatuses = `
query($fullPath: ID!, $filters: GroupProjectRequirementComplianceStatusInput, $orderBy: ProjectComplianceRequirementStatusOrderBy, $first: Int, $after: String, $last: Int, $before: String, $withNotApplicable: Boolean!) {
  owner: group(fullPath: $fullPath) {
    list: projectComplianceRequirementsStatus(filters: $filters, orderBy: $orderBy, first: $first, after: $after, last: $last, before: $before) {
      nodes {
        id updatedAt passCount failCount pendingCount
        notApplicableCount @include(if: $withNotApplicable)
        project { id name fullPath webUrl }
        complianceFramework { id name }
        complianceRequirement { id name }
      }
      pageInfo { hasNextPage hasPreviousPage endCursor startCursor }
    }
  }
}`

// queryListProjectStatuses reads a page of the statuses of the requirements
// one project is held to.
const queryListProjectStatuses = `
query($fullPath: ID!, $filters: ProjectRequirementComplianceStatusInput, $orderBy: ProjectComplianceRequirementStatusOrderBy, $first: Int, $after: String, $last: Int, $before: String, $withNotApplicable: Boolean!) {
  owner: project(fullPath: $fullPath) {
    list: complianceRequirementStatuses(filters: $filters, orderBy: $orderBy, first: $first, after: $after, last: $last, before: $before) {
      nodes {
        id updatedAt passCount failCount pendingCount
        notApplicableCount @include(if: $withNotApplicable)
        project { id name fullPath webUrl }
        complianceFramework { id name }
        complianceRequirement { id name }
      }
      pageInfo { hasNextPage hasPreviousPage endCursor startCursor }
    }
  }
}`

// queryListControlStatuses reads a page of the statuses of the controls one
// project is checked against.
const queryListControlStatuses = `
query($fullPath: ID!, $filters: ProjectComplianceControlStatusInput, $first: Int, $after: String, $last: Int, $before: String) {
  owner: project(fullPath: $fullPath) {
    list: complianceControlStatus(filters: $filters, first: $first, after: $after, last: $last, before: $before) {
      nodes {
        id status updatedAt
        complianceRequirementsControl { id name controlType externalControlName complianceRequirement { id name framework { id name } } }
      }
      pageInfo { hasNextPage hasPreviousPage endCursor startCursor }
    }
  }
}`

// flagNotApplicable is the flag the documents put the counts of 19.6 behind.
const flagNotApplicable = "withNotApplicable"

// The labels the status lists report their errors under.
const (
	opStatusList        = "list_compliance_statuses"
	opStatusListProject = "list_project_compliance_statuses"
	opControlStatusList = "list_project_compliance_control_statuses"
)

// What a caller can check when a status list answers nothing.
const (
	needsGroupStatus   = "reading the compliance status of a group needs " + reportReaders + " in it, and an Ultimate license"
	needsProjectStatus = "reading the compliance status of a project needs " + reportReaders + " in it or its group, an Ultimate license, and a project that is in a group"
)

// ListStatusesInput selects a page of the statuses of a group's projects.
type ListStatusesInput struct {
	GroupPath     string `json:"group_path"               jsonschema:"Full path of a group. The status of its projects and of its subgroups' projects is listed,required"`
	FrameworkID   *int64 `json:"framework_id,omitempty"   jsonschema:"Only the requirements of the framework with this numeric ID (from compliance.framework_list)"`
	RequirementID *int64 `json:"requirement_id,omitempty" jsonschema:"Only the requirement with this numeric ID (from compliance.framework_get)"`
	ProjectID     *int64 `json:"project_id,omitempty"     jsonschema:"Only the project with this numeric ID"`
	OrderBy       string `json:"order_by,omitempty"       jsonschema:"Whose ID to order the statuses by: FRAMEWORK, PROJECT or REQUIREMENT. GitLab lists the last updated first when it is omitted"`
	toolutil.GraphQLCursorPaginationInput
}

// ListProjectStatusesInput selects a page of the statuses of one project.
type ListProjectStatusesInput struct {
	ProjectPath   string `json:"project_path"             jsonschema:"Full path of the project (namespace/project),required"`
	FrameworkID   *int64 `json:"framework_id,omitempty"   jsonschema:"Only the requirements of the framework with this numeric ID (from compliance.framework_list_project)"`
	RequirementID *int64 `json:"requirement_id,omitempty" jsonschema:"Only the requirement with this numeric ID (from compliance.framework_get)"`
	OrderBy       string `json:"order_by,omitempty"       jsonschema:"Whose ID to order the statuses by: FRAMEWORK, REQUIREMENT or PROJECT, which is the same in every status of one project. GitLab lists the last updated first when it is omitted"`
	toolutil.GraphQLCursorPaginationInput
}

// ListControlStatusesInput selects a page of the statuses of the controls of
// one project.
type ListControlStatusesInput struct {
	ProjectPath   string `json:"project_path"             jsonschema:"Full path of the project (namespace/project),required"`
	RequirementID *int64 `json:"requirement_id,omitempty" jsonschema:"Only the controls of the requirement with this numeric ID (from compliance.framework_get)"`
	toolutil.GraphQLCursorPaginationInput
}

// RequirementStatus is how one project meets one requirement: how many of the
// requirement's controls it passes, fails and waits for.
type RequirementStatus struct {
	ID            int64          `json:"id"                             jsonschema:"Numeric ID of the status"`
	Project       ProjectRef     `json:"project"`
	Framework     FrameworkRef   `json:"framework"`
	Requirement   RequirementRef `json:"requirement"`
	Passed        int64          `json:"passed"                         jsonschema:"Controls of the requirement the project passes"`
	Failed        int64          `json:"failed"                         jsonschema:"Controls of the requirement the project fails"`
	Pending       int64          `json:"pending"                        jsonschema:"Controls GitLab waits for the answer of"`
	NotApplicable *int64         `json:"not_applicable,omitempty"       jsonschema:"Controls that do not apply to the project. Absent before GitLab 19.6"`
	UpdatedAt     string         `json:"updated_at"`
}

// ListStatusesOutput is a page of the statuses of requirements.
type ListStatusesOutput struct {
	toolutil.HintableOutput
	Statuses   []RequirementStatus              `json:"statuses"`
	Pagination toolutil.GraphQLPaginationOutput `json:"pagination"`

	// partial is GitLab's account of a page it answered in part, empty for a
	// page answered whole, and capped says that GitLab cuts the whole list.
	// Both are the formatter's to name.
	partial string
	capped  bool
}

// ControlStatus is how one project meets one control.
type ControlStatus struct {
	ID        int64      `json:"id"         jsonschema:"Numeric ID of the status"`
	Status    string     `json:"status"     jsonschema:"PASS, FAIL, PENDING or NOT_APPLICABLE"`
	UpdatedAt string     `json:"updated_at"`
	Control   ControlRef `json:"control"`
}

// ListControlStatusesOutput is a page of the statuses of controls.
type ListControlStatusesOutput struct {
	toolutil.HintableOutput
	Statuses   []ControlStatus                  `json:"statuses"`
	Pagination toolutil.GraphQLPaginationOutput `json:"pagination"`

	// partial is GitLab's account of a page it answered in part, empty for a
	// page answered whole, and the formatter's to name.
	partial string
}

// gqlRequirementStatus is a requirement's status as both documents select it.
type gqlRequirementStatus struct {
	ID                 string        `json:"id"`
	UpdatedAt          string        `json:"updatedAt"`
	PassCount          int64         `json:"passCount"`
	FailCount          int64         `json:"failCount"`
	PendingCount       int64         `json:"pendingCount"`
	NotApplicableCount *int64        `json:"notApplicableCount"`
	Project            gqlProjectRef `json:"project"`
	Framework          gqlNamed      `json:"complianceFramework"`
	Requirement        gqlNamed      `json:"complianceRequirement"`
}

// gqlControlStatus is a control's status.
type gqlControlStatus struct {
	ID        string        `json:"id"`
	Status    string        `json:"status"`
	UpdatedAt string        `json:"updatedAt"`
	Control   gqlControlRef `json:"complianceRequirementsControl"`
}

// output converts the status of a requirement.
func (s gqlRequirementStatus) output() RequirementStatus {
	return RequirementStatus{
		ID:            gidNumber(s.ID),
		Project:       s.Project.output(),
		Framework:     s.Framework.framework(),
		Requirement:   s.Requirement.requirement(),
		Passed:        s.PassCount,
		Failed:        s.FailCount,
		Pending:       s.PendingCount,
		NotApplicable: s.NotApplicableCount,
		UpdatedAt:     s.UpdatedAt,
	}
}

// output converts the status of a control.
func (s gqlControlStatus) output() ControlStatus {
	return ControlStatus{ID: gidNumber(s.ID), Status: s.Status, UpdatedAt: s.UpdatedAt, Control: s.Control.output()}
}

// ListStatuses returns a page of the statuses of the requirements the projects
// of a group are held to.
func ListStatuses(ctx context.Context, client *gitlabclient.Client, input ListStatusesInput) (ListStatusesOutput, error) {
	path, err := requirePath("group_path", input.GroupPath)
	if err != nil {
		return ListStatusesOutput{}, err
	}
	filters := map[string]any{}
	if invalid := setIDs(filters,
		idFilter{"framework_id", "frameworkId", gidFramework, input.FrameworkID},
		idFilter{"requirement_id", "requirementId", gidRequirement, input.RequirementID},
		idFilter{"project_id", "projectId", gidProject, input.ProjectID}); invalid != nil {
		return ListStatusesOutput{}, invalid
	}
	vars := reportVars(path, filters)
	setText(vars, "orderBy", input.OrderBy)
	got, err := readReport(ctx, client, report{
		op: opStatusList, document: queryListStatuses, vars: vars, newer: []string{flagNotApplicable},
		what: whatStatuses, hint: hintGroup, needs: needsGroupStatus,
	}, input.GraphQLCursorPaginationInput, gqlRequirementStatus.output)
	if err != nil {
		return ListStatusesOutput{}, err
	}
	// GitLab reads the statuses of one project whole and cuts those of a group.
	return ListStatusesOutput{Statuses: got.items, Pagination: got.pagination, partial: got.partial, capped: input.ProjectID == nil}, nil
}

// ListProjectStatuses returns a page of the statuses of the requirements one
// project is held to.
func ListProjectStatuses(ctx context.Context, client *gitlabclient.Client, input ListProjectStatusesInput) (ListStatusesOutput, error) {
	path, err := requirePath("project_path", input.ProjectPath)
	if err != nil {
		return ListStatusesOutput{}, err
	}
	filters := map[string]any{}
	if invalid := setIDs(filters,
		idFilter{"framework_id", "frameworkId", gidFramework, input.FrameworkID},
		idFilter{"requirement_id", "requirementId", gidRequirement, input.RequirementID}); invalid != nil {
		return ListStatusesOutput{}, invalid
	}
	vars := reportVars(path, filters)
	setText(vars, "orderBy", input.OrderBy)
	got, err := readReport(ctx, client, report{
		op: opStatusListProject, document: queryListProjectStatuses, vars: vars, newer: []string{flagNotApplicable},
		what: whatStatuses, hint: hintProject, needs: needsProjectStatus,
	}, input.GraphQLCursorPaginationInput, gqlRequirementStatus.output)
	if err != nil {
		return ListStatusesOutput{}, err
	}
	return ListStatusesOutput{Statuses: got.items, Pagination: got.pagination, partial: got.partial}, nil
}

// ListControlStatuses returns a page of the statuses of the controls one
// project is checked against.
func ListControlStatuses(ctx context.Context, client *gitlabclient.Client, input ListControlStatusesInput) (ListControlStatusesOutput, error) {
	path, err := requirePath("project_path", input.ProjectPath)
	if err != nil {
		return ListControlStatusesOutput{}, err
	}
	filters := map[string]any{}
	if invalid := setIDs(filters, idFilter{"requirement_id", "complianceRequirementId", gidRequirement, input.RequirementID}); invalid != nil {
		return ListControlStatusesOutput{}, invalid
	}
	got, err := readReport(ctx, client, report{
		op: opControlStatusList, document: queryListControlStatuses, vars: reportVars(path, filters),
		what: whatStatuses, hint: hintProject, needs: needsProjectStatus,
	}, input.GraphQLCursorPaginationInput, gqlControlStatus.output)
	if err != nil {
		return ListControlStatusesOutput{}, err
	}
	return ListControlStatusesOutput{Statuses: got.items, Pagination: got.pagination, partial: got.partial}, nil
}
