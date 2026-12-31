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
	// categoryOffered is a value the input offers that the recorded route does
	// not list and a caller still has to be able to send: GitLab builds the
	// list from its own configuration and the feature behind the value was off
	// on the recorded instance, an older release this server also serves takes
	// it, or the handler sends it as something else.
	categoryOffered = "offered"
	// categoryOpen is a field the input offers without an enum though a route
	// closes it, because the values it takes are more than the record lists or
	// are not one list to publish; its description says what they are.
	categoryOpen = "open"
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

// routeTables are the three declaration tables a run reads. open is keyed by
// a whole field.
type routeTables struct {
	values  map[valueKey]routeEnumDeclaration
	open    map[valueKey]string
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
	// reasonRegistryScopes: Gitlab::Auth.registry_scopes returns the two only
	// where Gitlab.config.registry.enabled (lib/gitlab/auth.rb at
	// v19.7.0-ee), and the instance the record is taken from runs without a
	// container registry.
	reasonRegistryScopes = "GitLab lists read_registry and write_registry only where its container registry is enabled (registry_scopes in lib/gitlab/auth.rb at v19.7.0-ee), and the recorded instance runs without one"
	// The integration slugs. INTEGRATIONS.keys is one list for the project and
	// the group route, and each refuses the integrations of the other scope.
	reasonProjectIntegration = "GitLab has the integration on a project alone and answers a group with \"Integration not available\" (PROJECT_LEVEL_ONLY_INTEGRATION_NAMES in app/models/concerns/integrations/base/integration.rb and its EE counterpart at v19.7.0-ee)"
	reasonGroupIntegration   = "GitLab has workday on a group alone (EE_GROUP_LEVEL_ONLY_INTEGRATION_NAMES in ee/app/models/concerns/ee/integrations/base/integration.rb at v19.7.0-ee) and answers a project with 404"
	reasonZentao             = "GitLab disables zentao on every project (Project#disabled_integrations in app/models/project.rb at v19.7.0-ee) and answers a project with 404"
	reasonJiraCloudApp       = "GitLab answers the delete of jira-cloud-app with a 422, \"You cannot disable the GitLab for Jira Cloud app integration from the API\" (lib/api/integrations/integratable_operations.rb:156 at v19.7.0-ee), so offering it offers a refusal"
	reasonSlackSlashCommands = "GitLab dropped slack-slash-commands from the integrations its API takes in 19.0 (lib/api/helpers/integrations_helpers.rb holds it at v18.5.0-ee and not at v19.0.0-ee), and an instance before that still takes it"
	reasonSlackApplication   = "the only name the project delete of release 3.10.1 took for the GitLab for Slack app, which the handler sends as gitlab-slack-application"
	// reasonProjectMinimalAccess: ee/lib/ee/api/helpers/members_helpers.rb
	// adds MINIMAL_ACCESS to member_access_levels for both invitation routes.
	reasonProjectMinimalAccess = "GitLab declares Minimal access on the invitation of a project as on a group's and refuses it when it builds the project's member, whose level has to be in Gitlab::Access.all_values (access_level_inclusion in app/models/members/project_member.rb at v19.7.0-ee)"
	// reasonInstancePersonalProjects: the route shares its params with the
	// scopes of a user's token, which can reach the user's own projects.
	reasonInstancePersonalProjects = "GitLab declares personal_projects on an instance application as on a user's token and refuses it when it checks the scope, since the application belongs to no user (ALLOWED_ACCESS in app/models/authz/granular_scopes/instance_boundary_rule.rb at v19.7.0-ee), so offering it offers a refusal"
	reasonOrbitJSON                = "the handler sends json as raw, which is GitLab's name for the structured JSON, and the descriptions offered it before the enum did"
	reasonOffsetPagination         = "the handler sends offset as legacy, the name these routes give the same method (lib/api/repositories.rb and lib/api/commits.rb at v19.7.0-ee), and the descriptions offered offset before the enum did"
	// reasonEmptyPackageLevel: the route documents null, which Grape lets
	// past the values it declares, as what removes a rule's minimum.
	reasonEmptyPackageLevel = "the handler sends an empty level as null, which the route takes to remove the rule's minimum (lib/api/project_packages_protection_rules.rb at v19.7.0-ee)"
	reasonOlderRuleKind     = "GitLab dropped calendar and environment from the rule kinds a policy may be written with in 19.7 (WRITABLE_RULE_TYPES in ee/lib/api/govern/policies.rb at v19.7.0-ee, where v19.6.0-ee declares Rules::ALL), and an instance before that still takes them"
	// reasonContributedSimilarity: see projectContributedOrderByOverride in
	// internal/tools/projects (issue 1838).
	reasonContributedSimilarity = "the route orders by similarity only beside a search, which it never filters by; GitLab.com answered order_by=similarity alone with a 500 and beside a search left the list unordered (issue 1838)"
	// reasonIssueSearchMerged: the search route shares one state param among
	// its scopes, and an issue has no merged scope for the finder to apply.
	reasonIssueSearchMerged = "the search route declares one state param for issues and merge requests alike (search_states in lib/api/helpers/search_helpers.rb at v19.7.0-ee); no issue is merged, and basic search answers the value with the closed issues (by_state in app/finders/issuable_finder.rb), which closed already asks for"
)

// declaredRouteEnums is the table of known differences between a published
// enum and its routes' values. An entry that answers no difference is
// reported stale and fails the gate, so the table shrinks as the fixes land.
// It holds no tracked entry since issue 1670 published every ordering field
// and every other enum as its route takes it: what is left is a value GitLab
// takes that an input leaves out on purpose, and one an input offers that the
// recorded route does not list.
func declaredRouteEnums() map[valueKey]routeEnumDeclaration {
	table := map[valueKey]routeEnumDeclaration{}
	declare := func(category, reason, field string, values, actions []string) {
		for _, action := range actions {
			for _, value := range values {
				table[valueKey{action: action, field: field, value: value}] = routeEnumDeclaration{Category: category, Reason: reason}
			}
		}
	}
	deliberate := func(reason, field string, values []string, actions ...string) {
		declare(categoryDeliberate, reason, field, values, actions)
	}
	offered := func(reason, field string, values []string, actions ...string) {
		declare(categoryOffered, reason, field, values, actions)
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
	deliberate(reasonIssueSearchMerged, "state", []string{"merged"}, "search.issues")
	const projectIntegrationDelete = "project.integration_delete"
	projectIntegrations := []string{"project.integration_get", projectIntegrationDelete}
	groupIntegrations := []string{"project.integration_get_group", "project.integration_delete_group"}
	deliberate(reasonProjectIntegration, "slug",
		[]string{"apple-app-store", "github", "google-cloud-platform-artifact-registry", "google-play", "jenkins"}, groupIntegrations...)
	deliberate(reasonGroupIntegration, "slug", []string{"workday"}, projectIntegrations...)
	deliberate(reasonZentao, "slug", []string{"zentao"}, projectIntegrations...)
	deliberate(reasonJiraCloudApp, "slug", []string{"jira-cloud-app"}, projectIntegrationDelete, "project.integration_delete_group")
	deliberate(reasonProjectMinimalAccess, "access_level", []string{"5"}, "access.invite_project")
	deliberate(reasonInstancePersonalProjects, "granular_scopes[access]", []string{"personal_projects"}, "admin.application_create")

	// What the inputs offer that the recorded routes do not list.
	offered(reasonRegistryScopes, "scopes", []string{"read_registry", "write_registry"},
		"access.token_group_create", "access.token_project_create",
		"group.service_account_pat_create", "project.service_account_pat_create",
		"user.create_personal_access_token")
	offered(reasonSlackSlashCommands, "slug", []string{"slack-slash-commands"}, slices.Concat(projectIntegrations, groupIntegrations)...)
	offered(reasonSlackApplication, "slug", []string{"slack-application"}, projectIntegrationDelete)
	offered(reasonOrbitJSON, "response_format", []string{"json"}, "orbit.query", "orbit.named_query", "orbit.context", "orbit.grep")
	offered(reasonOffsetPagination, "pagination", []string{"offset"}, "repository.commit_list", "repository.file_history", "repository.tree")
	offered(reasonEmptyPackageLevel, "minimum_access_level_for_push", []string{""}, "package.protection_rule_update")
	offered(reasonEmptyPackageLevel, "minimum_access_level_for_delete", []string{""}, "package.protection_rule_update")
	offered(reasonOlderRuleKind, "rules[type]", []string{"calendar", "environment"},
		"compliance_policy.store_group_create", "compliance_policy.store_group_update",
		"compliance_policy.store_organization_create", "compliance_policy.store_organization_update")
	return table
}

// declaredOpenFields is the table of fields an input leaves open though a
// route closes them, each with its reason. An entry whose field publishes an
// enum, or that no route closes any more, is stale and fails the gate.
func declaredOpenFields() map[valueKey]string {
	const (
		hookStatus = "the route takes every HTTP status Rack names (Rack::Utils::HTTP_STATUS_CODES in lib/api/hooks/events.rb at v19.7.0-ee) beside three words, a list that is Rack's and moves with its version; the description says any other code is refused, and gives the words"
		grepScopes = "GitLab reads aliases before it checks the list, a node type such as MergeRequest or a word such as mr or comment (GrepService.normalize_scopes in ee/lib/api/orbit/data.rb at v19.7.0-ee), and an enum of the ten scopes would refuse them"
	)
	return map[valueKey]string{
		{action: "group.hook_event_list", field: "status", whole: true}:   hookStatus,
		{action: "project.hook_event_list", field: "status", whole: true}: hookStatus,
		{action: "orbit.grep", field: "scopes", whole: true}:              grepScopes,
	}
}

// declaredNotSent is the table of routes an action sends whose param of a
// field's name is not what the field fills. It is empty since the milestone
// issues and merge requests actions stopped offering a sort their routes do
// not declare (issue 1670).
func declaredNotSent() map[routeKey]string {
	return map[routeKey]string{}
}
