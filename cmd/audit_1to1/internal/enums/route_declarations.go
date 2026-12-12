// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package enums

import "slices"

// The categories a route declaration comes in.
const (
	// categoryTracked is a difference that is a defect of the published
	// enum, tracked by an open issue whose fix removes the declaration.
	categoryTracked = "tracked"
	// categoryDeliberate is a value GitLab takes that the input leaves out on
	// purpose, with the reason why; never a value GitLab refuses.
	categoryDeliberate = "deliberate"
	// categoryNotSent is a route the action sends that declares a param of
	// the field's name, when the field is not what the action sends it: the
	// route is a lookup the handler makes with values of its own.
	categoryNotSent = "not-sent"
)

// issueRouteEnums is the issue that publishes each list's values as its route
// takes them (issue 1670): the ordering fields and the other published enums
// the first record with Grape's values: showed differing, the values GitLab
// takes that the inputs never offered and the one value an input offers that
// GitLab refuses. Every tracked declaration names it.
const issueRouteEnums = 1670

// valueKey names what a route declaration answers: one field of an action
// when whole is set, or one value of it otherwise, the empty string being a
// value GitLab can take like any other. A value declaration answers the value
// whether the input leaves it out or offers it alone.
type valueKey struct {
	action string
	field  string
	value  string
	whole  bool
}

// routeKey names one route an action sends, for one of its fields.
type routeKey struct {
	action string
	field  string
	route  string
}

// routeEnumDeclaration is one answer: its category, the issue a tracked one
// rests on, and the reason, which cites GitLab where it can.
type routeEnumDeclaration struct {
	Category string
	Issue    int
	Reason   string
}

// routeTables are the two declaration tables a run reads.
type routeTables struct {
	values  map[valueKey]routeEnumDeclaration
	notSent map[routeKey]string
}

// Reasons shared by several declarations.
const (
	reasonOrdering = "the route declares its own ordering values and the input publishes others; the ordering fields of every list are adjudicated together"
	reasonStateAll = "the route also takes all, which the input does not offer; leaving state out lists every state anyway, so the gap is a value a model cannot name rather than a list it cannot get"
	// reasonDashedScope: lib/api/helpers/issues_helpers.rb and
	// merge_requests_helpers.rb keep the dashed spellings beside the
	// underscored ones for clients written before the rename, and both
	// spellings select the same issues.
	reasonDashedScope = "assigned-to-me and created-by-me are the dashed spellings GitLab keeps beside assigned_to_me and created_by_me for older clients, and select the same items; the input offers the underscored ones"
	// reasonEmptyDueDate: an empty string in an enum is refused by Gemini's
	// parameters field (issue 1508), and GitLab reads it as no filter, which
	// leaving the field out already is.
	reasonEmptyDueDate = "GitLab reads an empty due_date as no filter, which leaving the field out already is, and an empty string in an enum is refused by clients that map the schema onto Gemini's parameters field (issue 1508)"
	reasonIssueType    = "GitLab 19.6 takes requirement and ticket as issue types, which the input does not offer"
	reasonIterStarted  = "the route documents started as deprecated in favor of current, which the input offers"
	reasonRunnerStatus = "the route documents active and paused as deprecated statuses, replaced by the paused parameter"
	reasonRunnerScope  = "the route takes the runner types and the never_contacted and stale statuses as scopes, which the input does not offer; scope itself is deprecated in favor of type and status, and shared and specific are deprecated spellings of instance_type and project_type"
	reasonPipelineSrc  = "GitLab 19.6 takes container_registry_push, dependency_management_security_update, duo_workflow, pipeline_execution_policy_schedule and unknown as sources, none of which the input offers"
	reasonPackageType  = "GitLab 19.6 takes cargo, debian, ml_model, rpm, rubygems and swift as package types, which the input does not offer"
	reasonHookTrigger  = "the route tests confidential note, deployment, feature flag and vulnerability events (and the group route resource deploy token events), which the input does not offer"
	reasonCreationLvl  = "GitLab 19.6 takes owner as a project creation level, which the input does not offer"
)

// declaredRouteEnums is the table of known differences between a published
// enum and its routes' values. An entry that answers no difference is
// reported stale and fails the gate, so the table shrinks as the fixes land.
func declaredRouteEnums() map[valueKey]routeEnumDeclaration {
	table := map[valueKey]routeEnumDeclaration{}
	tracked := func(reason, field string, actions ...string) {
		for _, action := range actions {
			table[valueKey{action: action, field: field, whole: true}] = routeEnumDeclaration{Category: categoryTracked, Issue: issueRouteEnums, Reason: reason}
		}
	}
	deliberate := func(reason, field string, values []string, actions ...string) {
		for _, action := range actions {
			for _, value := range values {
				table[valueKey{action: action, field: field, value: value}] = routeEnumDeclaration{Category: categoryDeliberate, Reason: reason}
			}
		}
	}

	// issueLists are the four actions that list issues, which three
	// declarations name together.
	issueLists := []string{"group.issues", "issue.list", "issue.list_all", "issue.list_group"}

	// The ordering fields.
	tracked(reasonOrdering, "sort", "branch.list", "group.group_milestone_list", "project.milestone_list")
	tracked(reasonOrdering, "order_by",
		"environment.deployment_list", "group.projects",
		"merge_request.list", "merge_request.list_global", "merge_request.list_group",
		"project.list", "project.list_forks", "project.list_user_contributed", "project.list_user_projects", "project.list_user_starred")

	// The other published enums.
	tracked(reasonStateAll, "state",
		"access.token_group_list", "access.token_personal_list", "access.token_project_list",
		"group.credential_list_pats", "group.credential_list_resource_tokens",
		"group.service_account_pat_list", "project.service_account_pat_list",
		"group.group_milestone_list", "project.milestone_list")
	tracked(reasonIssueType, "issue_type", append([]string{"issue.create", "issue.update"}, issueLists...)...)
	tracked(reasonPipelineSrc, "source", "pipeline.latest", "pipeline.list", "pipeline.list_mine")
	tracked(reasonPackageType, "package_type", "package.list", "package.group_list")
	tracked(reasonRunnerScope, "scope", "runner.list", "runner.list_all", "runner.list_project")
	tracked(reasonHookTrigger, "trigger", "group.hook_test")
	tracked(reasonHookTrigger, "event", "project.hook_test")
	tracked(reasonCreationLvl, "project_creation_level", "group.create", "group.update")
	tracked("the route takes apk, bun, cargo, conda, poetry and pub as package managers, which the input does not offer", "package_manager", "dependency.list")
	tracked("the route takes skipped as a deployment status, which the input does not offer", "status", "environment.deployment_list")
	tracked("GitLab 19.6 filters to-do items by review_approved, review_changes_requested and orbit_access_granted, which the input does not offer", "action", "user.todo_list")
	tracked("the input offers internal, which POST /organizations refuses with a 400: an organization is private or public", "visibility", "group.organization_create")

	// What the inputs leave out on purpose.
	dashedScopeActions := slices.Concat([]string{"environment.deployment_merge_requests"}, issueLists, []string{
		"issue.statistics_get_group", "issue.statistics_get_project",
		"merge_request.list", "merge_request.list_global", "merge_request.list_group",
	})
	deliberate(reasonDashedScope, "scope", []string{"assigned-to-me", "created-by-me"}, dashedScopeActions...)
	deliberate(reasonEmptyDueDate, "due_date", []string{""}, issueLists...)
	deliberate(reasonRunnerStatus, "status", []string{"active", "paused"}, "runner.list", "runner.list_all", "runner.list_group", "runner.list_project")
	deliberate(reasonIterStarted, "state", []string{"started"}, "issue.iteration_list_group", "issue.iteration_list_project")
	return table
}

// declaredNotSent is the table of routes an action sends whose param of a
// field's name is not what the field fills.
func declaredNotSent() map[routeKey]string {
	const milestoneLookup = "the handler resolves the milestone by its iid on the milestone list, sending no sort there, and sends sort to the milestone's issues or merge requests, whose route declares none (issue 1670)"
	return map[routeKey]string{
		{action: "group.group_milestone_issues", field: "sort", route: "GET /groups/:id/milestones"}:         milestoneLookup,
		{action: "group.group_milestone_merge_requests", field: "sort", route: "GET /groups/:id/milestones"}: milestoneLookup,
		{action: "project.milestone_issues", field: "sort", route: "GET /projects/:id/milestones"}:           milestoneLookup,
		{action: "project.milestone_merge_requests", field: "sort", route: "GET /projects/:id/milestones"}:   milestoneLookup,
	}
}
