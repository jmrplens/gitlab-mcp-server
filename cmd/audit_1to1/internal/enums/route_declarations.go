// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package enums

import "slices"

// The categories a route declaration comes in.
const (
	// categoryTracked is a difference that is a defect of the published
	// enum, tracked by an open issue whose fix removes the declaration. The
	// committed table holds none since issue 1670 corrected the last of them;
	// the category stays for what a re-pin of the live record brings.
	categoryTracked = "tracked"
	// categoryDeliberate is a value GitLab takes that the input leaves out on
	// purpose, with the reason why; never a value GitLab refuses.
	categoryDeliberate = "deliberate"
	// categoryNotSent is a route the action sends that declares a param of
	// the field's name, when the field is not what the action sends it: the
	// route is a lookup the handler makes with values of its own.
	categoryNotSent = "not-sent"
)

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
	// reasonDashedScope: lib/api/helpers/issues_helpers.rb and
	// merge_requests_helpers.rb keep the dashed spellings beside the
	// underscored ones for clients written before the rename, and both
	// spellings select the same issues.
	reasonDashedScope = "assigned-to-me and created-by-me are the dashed spellings GitLab keeps beside assigned_to_me and created_by_me for older clients, and select the same items; the input offers the underscored ones"
	// reasonEmptyDueDate: an empty string in an enum is refused by Gemini's
	// parameters field (issue 1508), and GitLab reads it as no filter, which
	// leaving the field out already is.
	reasonEmptyDueDate = "GitLab reads an empty due_date as no filter, which leaving the field out already is, and an empty string in an enum is refused by clients that map the schema onto Gemini's parameters field (issue 1508)"
	reasonIterStarted  = "the route documents started as deprecated in favor of current, which the input offers"
	reasonRunnerStatus = "the route documents active and paused as deprecated statuses, replaced by the paused parameter"
	// reasonRunnerType: GET /runners declares every scope, and then refuses
	// a runner type with a 400 (lib/api/ci/runners.rb:187 at v19.6.1-ee),
	// since it lists only the caller's own runners.
	reasonRunnerType = "GET /runners declares the runner types as scopes and refuses each of them with a 400 (lib/api/ci/runners.rb:187 at v19.6.1-ee), since it lists the caller's own runners; the type filter is offered as type"
	// reasonUntestableHook: TestHooks::BaseService answers a trigger whose
	// data the project or group service does not build with "Testing not
	// available for this hook" (app/services/test_hooks/base_service.rb:17
	// and project_service.rb:17 at v19.6.1-ee), which the route returns as
	// a 422.
	reasonUntestableHook = "GitLab builds no test data for this trigger and answers \"Testing not available for this hook\" with a 422 (app/services/test_hooks/base_service.rb:17 and project_service.rb:17 at v19.6.1-ee), so offering it offers a refusal"
	// reasonGroupDeployToken: lib/api/group_hooks.rb declares the project
	// hook triggers, and a group hook has no resource deploy token trigger
	// (ee/app/models/hooks/group_hook.rb:16 at v19.6.1-ee), so the service
	// finds no trigger key and refuses it.
	reasonGroupDeployToken = "a group hook has no resource deploy token trigger (ee/app/models/hooks/group_hook.rb:16 at v19.6.1-ee), so GitLab finds no trigger key and answers \"Testing not available for this hook\" with a 422"
	// reasonContributedSimilarity: see projectContributedOrderByOverride in
	// internal/tools/projects (issue 1838).
	reasonContributedSimilarity = "the route orders by similarity only beside a search, which it never filters by; GitLab.com answered order_by=similarity alone with a 500 and beside a search left the list unordered (issue 1838)"
)

// declaredRouteEnums is the table of known differences between a published
// enum and its routes' values. An entry that answers no difference is
// reported stale and fails the gate, so the table shrinks as the fixes land.
// It holds no tracked entry since issue 1670 published every ordering field
// and every other enum as its route takes it: what is left is a value GitLab
// takes that an input leaves out on purpose.
func declaredRouteEnums() map[valueKey]routeEnumDeclaration {
	table := map[valueKey]routeEnumDeclaration{}
	deliberate := func(reason, field string, values []string, actions ...string) {
		for _, action := range actions {
			for _, value := range values {
				table[valueKey{action: action, field: field, value: value}] = routeEnumDeclaration{Category: categoryDeliberate, Reason: reason}
			}
		}
	}

	// issueLists are the four actions that list issues, which two
	// declarations name together.
	issueLists := []string{"group.issues", "issue.list", "issue.list_all", "issue.list_group"}
	untestableHooks := []string{"confidential_note_events", "deployment_events", "feature_flag_events"}

	// What the inputs leave out on purpose.
	dashedScopeActions := slices.Concat([]string{"environment.deployment_merge_requests"}, issueLists, []string{
		"issue.statistics_get_group", "issue.statistics_get_project",
		"merge_request.list", "merge_request.list_global", "merge_request.list_group",
	})
	deliberate(reasonDashedScope, "scope", []string{"assigned-to-me", "created-by-me"}, dashedScopeActions...)
	deliberate(reasonEmptyDueDate, "due_date", []string{""}, issueLists...)
	deliberate(reasonRunnerStatus, "status", []string{"active", "paused"}, "runner.list", "runner.list_all", "runner.list_group", "runner.list_project")
	deliberate(reasonIterStarted, "state", []string{"started"}, "issue.iteration_list_group", "issue.iteration_list_project")
	deliberate(reasonRunnerType, "scope", []string{"specific", "shared", "instance_type", "group_type", "project_type"}, "runner.list")
	deliberate(reasonUntestableHook, "event", untestableHooks, "project.hook_test")
	deliberate(reasonUntestableHook, "trigger", untestableHooks, "group.hook_test")
	deliberate(reasonGroupDeployToken, "trigger", []string{"resource_deploy_token_events"}, "group.hook_test")
	deliberate(reasonContributedSimilarity, "order_by", []string{"similarity"}, "project.list_user_contributed")
	return table
}

// declaredNotSent is the table of routes an action sends whose param of a
// field's name is not what the field fills. It is empty since the milestone
// issues and merge requests actions stopped offering a sort their routes do
// not declare (issue 1670).
func declaredNotSent() map[routeKey]string {
	return map[routeKey]string{}
}
