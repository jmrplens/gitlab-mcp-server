// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs of the violations and the reports. The names of the
// statuses and the coverage repeat what they are of, since find gives an action
// called status_list the first place in every query for a list of statuses.
const (
	actionViolationList        = "compliance.violation_list"
	actionViolationGet         = "compliance.violation_get"
	actionViolationUpdate      = "compliance.violation_update"
	actionViolationIssueLink   = "compliance.violation_issue_link_create"
	actionViolationIssueUnlink = "compliance.violation_issue_link_delete"
	actionStatusList           = "compliance.compliance_status_list"
	actionStatusListProject    = "compliance.compliance_status_list_project"
	actionControlStatusList    = "compliance.control_status_list_project"
	actionCoverageGet          = "compliance.framework_coverage_get"

	actionIssueCreate = "issue.create"
	actionIssueGet    = "issue.get"
)

// What the usage of several of these actions says.
const (
	reportRoleUsage    = "Needs the Owner, Security Manager or Auditor role, or a custom role with the read_compliance_dashboard permission."
	violationRoleUsage = "Needs the Owner or Security Manager role in the project or its group."
	refreshUsage       = "GitLab checks the projects every 12 hours, and some minutes after a framework is given to one, so a project without a status is one it has not checked yet or one with no framework."
	cappedUsage        = "GitLab answers at most 100 records for a whole group, in every page together."
)

// The enums of the reports.
var (
	// violationStatuses is the ComplianceViolationStatus GraphQL enum.
	violationStatuses = []string{"DETECTED", "IN_REVIEW", "RESOLVED", "DISMISSED"}
	// notesFilters is the NotesFilterType GraphQL enum.
	notesFilters = []string{"ALL_NOTES", "ONLY_COMMENTS", "ONLY_ACTIVITY"}
	// statusOrders is the ProjectComplianceRequirementStatusOrderBy GraphQL
	// enum.
	statusOrders = []string{"FRAMEWORK", "PROJECT", "REQUIREMENT"}
)

// reportSpecs returns the specs of the violations and the reports.
func reportSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		violationListSpec(toolutil.RouteAction(client, ListViolations)),
		violationGetSpec(toolutil.RouteAction(client, GetViolation)),
		violationUpdateSpec(toolutil.RouteAction(client, UpdateViolation)),
		violationIssueLinkSpec(toolutil.RouteAction(client, LinkViolationIssue)),
		violationIssueUnlinkSpec(toolutil.DestructiveAction(client, UnlinkViolationIssue)),
		statusListSpec(toolutil.RouteAction(client, ListStatuses)),
		statusListProjectSpec(toolutil.RouteAction(client, ListProjectStatuses)),
		controlStatusListSpec(toolutil.RouteAction(client, ListControlStatuses)),
		coverageGetSpec(toolutil.RouteAction(client, GetCoverage)),
	}
}

// oneEnum closes one input to the values GitLab takes.
func oneEnum(path string, values []string) []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride(path, values...)}
}

// violationIDGuidance says where a violation's ID comes from.
func violationIDGuidance() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "compliance_violation_id",
		ValueSource:      "Numeric id of a violation (from compliance.violation_list).",
		ExampleBinding:   "params.violation_id:31",
		CommonConfusions: []string{"It is one number for the whole instance. The ID of the audit event or of the control is another one."},
	}
}

// groupPathGuidance says which group a report is read for.
func groupPathGuidance() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "group_full_path",
		ValueSource:      "Full path of a group (from group.list).",
		ExampleBinding:   "params.group_path:'my-group'",
		CommonConfusions: []string{"A subgroup's path reports on that subgroup alone. A numeric group ID is not a path."},
	}
}

// reportProjectPathGuidance says which project a report is read for.
func reportProjectPathGuidance() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "project_full_path",
		ValueSource:      "path_with_namespace of a project (from project.get).",
		ExampleBinding:   "params.project_path:'my-group/my-app'",
		CommonConfusions: []string{"A numeric project ID is not a path. compliance.compliance_status_list filters a group's report by one."},
	}
}

func violationListSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_violation_list", editionUltimate,
		"list compliance violations", "compliance violations of a group", "who broke a compliance control", "merge requests that broke a compliance control")
	opts.Tags = append(opts.Tags, "violations")
	opts.Usage = "List the changes that broke a compliance control in the projects of a group and its subgroups, the last detected first, each with its project, control and the audit event that raised it. Filter by project_id, control_id, status or the dates of detection. GitLab records violations of a few controls only, such as merge requests approved by their author, so no violation does not mean that every control passes: read compliance.compliance_status_list for that. " + cappedUsage + " " + reportRoleUsage + " " + releases[opViolationList] + " GitLab 18.2 records no violation unless its enable_project_compliance_violations feature flag is on."
	opts.RelatedActions = []string{actionViolationGet, actionViolationUpdate, actionStatusList, actionCoverageGet}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"group_path": groupPathGuidance(), "control_id": controlIDGuidance()}
	opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		toolutil.SchemaItemsEnumOverride("status", violationStatuses...),
		toolutil.SchemaFormatOverride("created_after", "date"), toolutil.SchemaFormatOverride("created_before", "date"),
	}
	opts.IndividualTool.Description = "List the compliance violations of a group's projects. Returns: id, global id, status, detection time, web URL, project, control with its requirement and framework, and audit event per violation, and pagination cursors. See also: gitlab_compliance_violation_get, gitlab_compliance_compliance_status_list."
	return toolutil.NewReadActionSpec("violation_list", route, opts)
}

func violationGetSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_violation_get", editionUltimate,
		"show a compliance violation", "notes of a compliance violation", "issues linked to a compliance violation")
	opts.Usage = "Read one compliance violation with the whole audit event that raised it, the issues linked to it and a page of its notes. first, after, last and before page the notes, and notes_filter=ONLY_COMMENTS leaves out GitLab's own records of changes. " + reportRoleUsage + " " + releases[opViolationGet]
	opts.RelatedActions = []string{actionViolationUpdate, actionViolationIssueLink, actionViolationIssueUnlink, actionViolationList, actionFrameworkGet}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"violation_id": violationIDGuidance()}
	opts.InputSchemaOverrides = oneEnum("notes_filter", notesFilters)
	opts.ContentKind = toolutil.ActionSpecContentDetail
	opts.IndividualTool.Description = "Get one compliance violation. Returns: the violation's fields, the audit event with its details, up to 100 linked issues, and a page of its notes with their cursors. See also: gitlab_compliance_violation_list, gitlab_compliance_violation_update."
	return toolutil.NewReadActionSpec("violation_get", route, opts)
}

func violationUpdateSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_violation_update", editionUltimate,
		"resolve a compliance violation", "dismiss a compliance violation", "change the status of a compliance violation")
	opts.Usage = "Change the status of a compliance violation. Any status can follow any other, GitLab records each change in a note and an audit event, and the status it already has changes nothing. It says how far the review is and changes nothing in the project. " + violationRoleUsage + " " + releases[opViolationUpdate]
	opts.RelatedActions = []string{actionViolationGet, actionViolationList, actionViolationIssueLink}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"violation_id": violationIDGuidance()}
	opts.InputSchemaOverrides = oneEnum("status", violationStatuses)
	opts.IndividualTool.Description = "Change the status of a compliance violation. Returns: the violation's fields, its linked issues, and warnings for what GitLab does not show. See also: gitlab_compliance_violation_get, gitlab_compliance_violation_list."
	return toolutil.NewUpdateActionSpec("violation_update", route, opts)
}

func violationIssueLinkSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_violation_issue_link_create", editionUltimate,
		"link an issue to a compliance violation", "track a compliance violation in an issue")
	opts.Usage = "Link an existing issue of any project the token can read to a compliance violation. Create the issue first with issue.create. GitLab refuses an issue the violation already has. " + violationRoleUsage + " " + releases[opIssueLink]
	opts.RelatedActions = []string{actionIssueCreate, actionIssueGet, actionViolationGet, actionViolationIssueUnlink}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"violation_id": violationIDGuidance()}
	opts.IndividualTool.Description = "Link an issue to a compliance violation. Returns: the violation's fields, its linked issues, and warnings for what GitLab does not show. See also: gitlab_compliance_violation_get, gitlab_compliance_violation_issue_link_delete."
	return toolutil.NewCreateActionSpec("violation_issue_link_create", route, opts)
}

func violationIssueUnlinkSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_violation_issue_link_delete", editionUltimate,
		"unlink an issue from a compliance violation", "remove an issue from a compliance violation")
	opts.Usage = "Take an issue off a compliance violation. Destructive: the link is gone and has to be created again, while the issue itself stays. GitLab refuses an issue the violation does not have. " + violationRoleUsage + " " + releases[opIssueUnlink]
	opts.RelatedActions = []string{actionViolationGet, actionViolationIssueLink, actionIssueGet}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"violation_id": violationIDGuidance()}
	opts.IndividualTool.Description = "Unlink an issue from a compliance violation. Requires confirmation. Returns: the violation's fields, the issues left, and warnings for what GitLab does not show. See also: gitlab_compliance_violation_get, gitlab_compliance_violation_issue_link_create."
	return toolutil.NewDeleteActionSpec("violation_issue_link_delete", route, opts)
}

func statusListSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_compliance_status_list", editionUltimate,
		"compliance status of a group", "which projects fail a compliance requirement", "compliance status report")
	opts.Tags = append(opts.Tags, "compliance_status", "group_compliance_status")
	opts.Usage = "List how each project of a group and its subgroups meets each requirement of its compliance frameworks: how many of the requirement's controls it passes, fails and waits for. Filter by framework_id, requirement_id or project_id. " + cappedUsage + " One project's are answered whole. " + refreshUsage + " " + reportRoleUsage + " " + experimentUsage
	opts.RelatedActions = []string{actionStatusListProject, actionControlStatusList, actionCoverageGet, actionViolationList, actionFrameworkGet}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		"group_path": groupPathGuidance(), "framework_id": frameworkIDGuidance(), "requirement_id": requirementIDGuidance(),
	}
	opts.InputSchemaOverrides = oneEnum("order_by", statusOrders)
	opts.IndividualTool.Description = "List the compliance status of a group's projects. Returns: id, project, framework, requirement, counts of controls passed, failed, pending and not applicable, and update time per status, and pagination cursors. See also: gitlab_compliance_compliance_status_list_project, gitlab_compliance_framework_coverage_get."
	return toolutil.NewReadActionSpec("compliance_status_list", route, opts)
}

func statusListProjectSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_compliance_status_list_project", editionUltimate,
		"compliance status of a project", "does a project meet its compliance requirements", "failed compliance requirements of a project")
	opts.Tags = append(opts.Tags, "compliance_status", "project_compliance_status")
	opts.Usage = "List how one project meets each requirement of the compliance frameworks it carries. compliance.control_status_list_project says which control of a requirement fails. " + refreshUsage + " " + reportRoleUsage + " " + releases[opStatusListProject] + " " + experimentUsage
	opts.RelatedActions = []string{actionControlStatusList, actionFrameworkListProject, actionStatusList, actionProjectGet}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		"project_path": reportProjectPathGuidance(), "framework_id": frameworkIDGuidance(), "requirement_id": requirementIDGuidance(),
	}
	opts.InputSchemaOverrides = oneEnum("order_by", statusOrders)
	opts.IndividualTool.Description = "List the compliance status of one project. Returns: id, project, framework, requirement, counts of controls passed, failed, pending and not applicable, and update time per status, and pagination cursors. See also: gitlab_compliance_control_status_list_project, gitlab_compliance_compliance_status_list."
	return toolutil.NewReadActionSpec("compliance_status_list_project", route, opts)
}

func controlStatusListSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_control_status_list_project", editionUltimate,
		"compliance control status of a project", "which compliance controls fail in a project", "why does a project fail a compliance requirement")
	opts.Tags = append(opts.Tags, "compliance_control_status")
	opts.Usage = "List the answer of each compliance control in one project: PASS, FAIL, PENDING or NOT_APPLICABLE. Use requirement_id to see why one requirement fails. " + refreshUsage + " " + reportRoleUsage + " " + releases[opControlStatusList] + " " + experimentUsage
	opts.RelatedActions = []string{actionStatusListProject, actionFrameworkGet, actionControlLibrary, actionViolationList}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"project_path": reportProjectPathGuidance(), "requirement_id": requirementIDGuidance()}
	opts.IndividualTool.Description = "List the status of the compliance controls of one project. Returns: id, status, update time, and control with its requirement and framework per entry, and pagination cursors. See also: gitlab_compliance_compliance_status_list_project, gitlab_compliance_framework_get."
	return toolutil.NewReadActionSpec("control_status_list_project", route, opts)
}

func coverageGetSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_framework_coverage_get", editionUltimate,
		"compliance overview of a group", "projects without a compliance framework", "compliance frameworks that need attention", "compliance coverage")
	opts.Tags = append(opts.Tags, "compliance_overview", "group_compliance_overview", "compliance_coverage")
	opts.Usage = "Read the compliance overview of a group and its subgroups in one call: how many projects carry a framework, how many requirements and controls pass, fail or wait, the projects each framework covers, and the frameworks that need attention because no project carries them or they have a requirement nothing checks. The project counts leave archived projects out, and the requirement and control counts do not. " + reportRoleUsage + " " + releases[opCoverageGet] + " " + experimentUsage
	opts.RelatedActions = []string{actionStatusList, actionViolationList, actionFrameworkList, actionFrameworkGet}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"group_path": groupPathGuidance()}
	opts.IndividualTool.Description = "Get the compliance overview of a group. Returns: active and covered project counts, requirement and control counts per state, covered projects per framework, and the frameworks that need attention. See also: gitlab_compliance_compliance_status_list, gitlab_compliance_violation_list."
	return toolutil.NewReadActionSpec("framework_coverage_get", route, opts)
}
