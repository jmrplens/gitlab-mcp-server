// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package enums

import (
	"maps"
	"slices"
)

// Shared reasons. A client-go value type is declared once for the whole SDK,
// while GitLab documents what each endpoint accepts, so the same type-wide
// constant is excused on many fields for the same documented reason.
const (
	// The membership reasons below cite the routes and models at v19.5.0-ee
	// rather than the API pages, which listed levels the routes refuse until
	// GitLab's documentation was corrected. The schemas offer what
	// toolutil.AccessLevelSet holds (issue 1280).
	//
	// membershipNoAdmin: 60 (Admin) is a constant on AccessLevelValue because
	// a protected ref can be restricted to administrators, not because a
	// membership can carry it.
	membershipNoAdmin = "60 (Admin) is not a level a membership can carry: no member, invitation, access request, share or group link route accepts it at v19.5.0-ee, the group member update included"
	// membershipNoAccessGrant: 0 (No access) is a level a membership reads
	// back with, not one any write grants.
	membershipNoAccessGrant = "0 (No access) is read back on a membership but never granted: no write route accepts it at v19.5.0-ee, and an access request approval answers it with 201 while the request stays pending, so the approvals refuse it before the request"
	// projectNoMinimalAccess: Minimal access is a group level.
	projectNoMinimalAccess = "5 (Minimal access) is refused on a project in every edition at v19.5.0-ee: a project member, invitation, share and approval are held to Gitlab::Access.all_values, Guest (10) to Owner (50)"
	// groupLinkNoAccess: a SAML or LDAP group link grants a role.
	groupLinkNoAccess = "the SAML and LDAP group link routes declare values_with_minimal_access at v19.5.0-ee, Minimal access (5) to Owner (50), so 0 (No access) is refused though doc/api/saml.md and group_ldap_links.md list it"
	// memberRoleBaseLevels: a custom role is based on a role a member can
	// hold, below Owner.
	memberRoleBaseLevels = "the create route declares MemberRole::LEVELS, which is options_for_custom_roles, at v19.7.0-ee, so Minimal access (5) to Maintainer (40) is what it accepts: 0, 50 (Owner) and 60 (Admin) are refused"
	// broadcastTargetLevels: the roles a banner can target.
	broadcastTargetLevels = "the routes declare target_access_levels with values: System::BroadcastMessage::ALLOWED_TARGET_ACCESS_LEVELS at v19.5.0-ee, Guest, Planner, Reporter, Developer, Maintainer and Owner; 0, 5 (Minimal access), 25 (Security Manager) and 60 (Admin) are AccessLevelValue constants outside it, though doc/api/broadcast_messages.md lists 25"
	// minAccessLevelFilter: the list filters take the membership roles a
	// caller can hold.
	minAccessLevelFilter = "every min_access_level and shared_min_access_level route declares values: Gitlab::Access.all_values at v19.5.0-ee, Guest (10) to Owner (50) in every edition: 0 filters nothing, 5 (Minimal access) is refused and 60 (Admin) is not a membership level"
	// resourceTokenLevels: a project or group access token is created with
	// a membership role, which leaves out both ends of AccessLevelValue and
	// the minimal access level.
	resourceTokenLevels = "lib/api/resource_access_tokens.rb validates access_level against Gitlab::Access.options_with_owner, and doc/api/project_access_tokens.md#create-a-project-access-token and group_access_tokens.md#create-a-group-access-token list the same roles, 10 (Guest) through 50 (Owner): 0 (No access), 5 (Minimal access) and 60 (Admin) are no role a token is created with"
	// notificationLevelNames: the type's constants are integers, and what
	// goes out is the name each one stands for.
	notificationLevelNames = "NotificationLevelValue is an int whose String and MarshalJSON write the level's name (client-go types.go), so its constants read 0 through 5 while doc/api/notification_settings.md documents the names disabled, participating, watch, global, mention and custom, which the input offers and notifications.buildUpdateOpts maps onto the constants; global is the level a group or project falls back to and is not one the global settings take"
	// shareAccessLevel covers the two share endpoints, which grant a role.
	shareAccessLevel = "a group share declares values_with_minimal_access and a project share Gitlab::Access.all_values at v19.5.0-ee: 0 grants nothing, 60 (Admin) is not a membership level, and a project share refuses 5 (Minimal access) as well"
	// protectedBranchLevels is the four-value set every protection level
	// parameter documents, against the membership-wide AccessLevelValue.
	protectedBranchLevels      = "doc/api/protected_branches.md#valid-access-levels lists 0 (No access, push and merge only), 30, 40 and 60 (GitLab Self-Managed only); AccessLevelValue is the membership-wide set, and the other levels are not protection levels"
	groupProtectedBranchLevels = "doc/api/group_protected_branches.md#valid-access-levels lists 0, 30, 40 and 60; the other AccessLevelValue constants are membership roles, not protection levels"
	// featureAccessLevelPublic: AccessControlValue carries public for the
	// two features whose visibility can exceed the project's.
	featureAccessLevelPublic   = "lib/api/helpers/projects_helpers.rb declares the feature access level with values disabled, private and enabled at v19.7.0-ee; public is a value of pages_access_level and package_registry_access_level alone, which offer it"
	groupWikiAccessLevelPublic = "doc/api/groups.md documents wiki_access_level as disabled, private or enabled; public is the AccessControlValue constant only a project's Pages and package registry take" //nolint:gosec // a documentation citation, not a credential
	// deploymentCreated: a deployment is read in that state, never put in it.
	deploymentCreated = "doc/api/deployments.md documents the status a deployment is created with or updated to as running, success, failed or canceled; created is a state a deployment is read in (and the list filter offers it)"
	// The SDK gaps below last until client-go declares the constant.
	eventActionApproved = "approved is a documented contribution event action (doc/api/events.md links the contributions calendar page that lists it); client-go's EventTypeValue has no constant for it"
	// eventFilterAccepted: the events routes filter on the model, not on
	// doc/api/events.md, which lists epic (refused) and omits these three
	// (filtered on). Grape validates target_type only: Event.actions is a
	// Hash, which Grape 2.4 reads as an options hash with no value set.
	eventFilterAccepted  = "the events routes filter action on Event.actions (EventsFinder#by_action) and validate target_type against Event.target_types (lib/api/helpers/events_helpers.rb, app/models/event.rb), which hold it although doc/api/events.md does not list it; client-go's EventTypeValue and EventTargetTypeValue have no constant for it"
	todoActionUndeclared = "doc/api/todos.md#get-a-list-of-to-do-items lists it as a filter value; client-go's TodoAction has no constant for it"
	// todoActionAccepted: the route validates action against the model's set,
	// which is wider than the page's list; transfer_failed is the item a
	// background transfer leaves when it fails, which the transfer hints send a
	// model to find.
	todoActionAccepted = "lib/api/todos.rb validates action against Todo.action_names (app/models/todo.rb and ee/app/models/ee/todo.rb), which holds it although doc/api/todos.md does not list it; client-go's TodoAction has no constant for it"
	// The route-declared values below are what each route takes at
	// v19.6.1-ee, published by issue 1670 where the input had offered only
	// what client-go names; they last until client-go declares the constant.
	tokenStateAll         = "lib/api/helpers/personal_access_tokens_helpers.rb:12 declares state with values all, active and inactive for every token list at v19.6.1-ee; client-go's AccessTokenState has no constant for all" //nolint:gosec // a source citation, not a credential
	dependencyManagerList = "ee/lib/api/dependencies.rb:38 declares package_manager with values: ::Sbom::DependenciesFinder::FILTER_PACKAGE_MANAGERS_VALUES at v19.6.1-ee, which hold it; client-go's DependencyPackageManagerValue has no constant for it"
	pipelineSourceKeys    = "lib/api/ci/user_pipelines.rb:31 declares source with values: ::Ci::Pipeline.sources.keys at v19.6.1-ee, which hold it; client-go's PipelineSource has no constant for it"
	registryLevelRemoved  = "lib/api/project_container_registry_protection_rules.rb and its tag rule sibling declare the update's levels with values: <levels> << \"\" at v19.7.0-ee, the empty string unsetting the level; client-go's ProtectionRuleAccessLevel has no constant for it"
	todoActionRouteValue  = "lib/api/todos.rb:54 declares action with values: Todo.action_names at v19.6.1-ee, which hold it; client-go's TodoAction has no constant for it"
	reviewerStrategyDAP   = "doc/api/projects.md documents reviewer_assignment_strategy as disabled or code_owners on input; dap_powered can only be read back from projects configured before GitLab 19.4"
)

// acceptedEnumGaps adjudicates the enum values the rule would otherwise
// report. Two key forms:
//   - "<pkg>.<MCPType>.<tag>"          — the whole field: every missing and
//     extra value on it is excused, for a value set the endpoint documents as
//     a subset of the SDK's type-wide constants.
//   - "<pkg>.<MCPType>.<tag>=<value>"  — one value, missing or extra.
//
// Each entry carries a reason that cites the GitLab API doc, or the route
// and model where the doc lists a value they refuse, and an entry
// that excuses nothing (the field is gone, or the gap closed) is a finding,
// so the table cannot outlive what it describes.
var acceptedEnumGaps = buildAcceptedEnumGaps()

// buildAcceptedEnumGaps assembles the table: the hand-written entries plus
// the one family large enough to spell out programmatically, the project
// feature access levels, which all carry the same documented three-value set.
func buildAcceptedEnumGaps() map[string]string {
	table := map[string]string{
		// --- Membership access levels (AccessLevelValue) ---
		"accessrequests.ApproveGroupInput.access_level=0":    membershipNoAccessGrant,
		"accessrequests.ApproveGroupInput.access_level=60":   membershipNoAdmin,
		"accessrequests.ApproveProjectInput.access_level=0":  membershipNoAccessGrant,
		"accessrequests.ApproveProjectInput.access_level=5":  projectNoMinimalAccess,
		"accessrequests.ApproveProjectInput.access_level=60": membershipNoAdmin,
		"groupmembers.AddInput.access_level=60":              membershipNoAdmin,
		"groupmembers.EditInput.access_level=60":             membershipNoAdmin,
		"invites.GroupInvitesInput.access_level=0":           membershipNoAccessGrant,
		"invites.GroupInvitesInput.access_level=60":          membershipNoAdmin,
		"invites.ProjectInvitesInput.access_level=0":         membershipNoAccessGrant,
		"invites.ProjectInvitesInput.access_level=5":         projectNoMinimalAccess,
		"invites.ProjectInvitesInput.access_level=60":        membershipNoAdmin,
		"members.AddInput.access_level=5":                    projectNoMinimalAccess,
		"members.AddInput.access_level=60":                   membershipNoAdmin,
		"members.EditInput.access_level=5":                   projectNoMinimalAccess,
		"members.EditInput.access_level=60":                  membershipNoAdmin,
		"members.AddInput.access_level=0":                    membershipNoAccessGrant,
		"members.EditInput.access_level=0":                   membershipNoAccessGrant,
		"groupmembers.AddInput.access_level=0":               membershipNoAccessGrant,
		"groupmembers.EditInput.access_level=0":              membershipNoAccessGrant,
		"groupldap.AddInput.group_access=0":                  groupLinkNoAccess,
		"groupldap.AddInput.group_access=60":                 membershipNoAdmin,
		"groupsaml.AddInput.access_level=0":                  groupLinkNoAccess,
		"groupsaml.AddInput.access_level=60":                 membershipNoAdmin,

		"memberroles.CreateInstanceInput.base_access_level=0":  memberRoleBaseLevels,
		"memberroles.CreateInstanceInput.base_access_level=50": memberRoleBaseLevels,
		"memberroles.CreateInstanceInput.base_access_level=60": memberRoleBaseLevels,

		"broadcastmessages.CreateInput.target_access_levels=0":  broadcastTargetLevels,
		"broadcastmessages.CreateInput.target_access_levels=5":  broadcastTargetLevels,
		"broadcastmessages.CreateInput.target_access_levels=25": broadcastTargetLevels,
		"broadcastmessages.CreateInput.target_access_levels=60": broadcastTargetLevels,
		"broadcastmessages.UpdateInput.target_access_levels=0":  broadcastTargetLevels,
		"broadcastmessages.UpdateInput.target_access_levels=5":  broadcastTargetLevels,
		"broadcastmessages.UpdateInput.target_access_levels=25": broadcastTargetLevels,
		"broadcastmessages.UpdateInput.target_access_levels=60": broadcastTargetLevels,

		"groups.InvitedListInput.min_access_level=0":                 minAccessLevelFilter,
		"groups.InvitedListInput.min_access_level=5":                 minAccessLevelFilter,
		"groups.InvitedListInput.min_access_level=60":                minAccessLevelFilter,
		"groups.ListInput.min_access_level=0":                        minAccessLevelFilter,
		"groups.ListInput.min_access_level=5":                        minAccessLevelFilter,
		"groups.ListInput.min_access_level=60":                       minAccessLevelFilter,
		"groups.ListProjectsInput.min_access_level=0":                minAccessLevelFilter,
		"groups.ListProjectsInput.min_access_level=5":                minAccessLevelFilter,
		"groups.ListProjectsInput.min_access_level=60":               minAccessLevelFilter,
		"groups.ListSharedProjectsInput.min_access_level=0":          minAccessLevelFilter,
		"groups.ListSharedProjectsInput.min_access_level=5":          minAccessLevelFilter,
		"groups.ListSharedProjectsInput.min_access_level=60":         minAccessLevelFilter,
		"groups.SharedWithListInput.min_access_level=0":              minAccessLevelFilter,
		"groups.SharedWithListInput.min_access_level=5":              minAccessLevelFilter,
		"groups.SharedWithListInput.min_access_level=60":             minAccessLevelFilter,
		"groups.SubgroupsListInput.min_access_level=0":               minAccessLevelFilter,
		"groups.SubgroupsListInput.min_access_level=5":               minAccessLevelFilter,
		"groups.SubgroupsListInput.min_access_level=60":              minAccessLevelFilter,
		"projects.ListInvitedGroupsInput.min_access_level=0":         minAccessLevelFilter,
		"projects.ListInvitedGroupsInput.min_access_level=5":         minAccessLevelFilter,
		"projects.ListInvitedGroupsInput.min_access_level=60":        minAccessLevelFilter,
		"projects.ListProjectGroupsInput.shared_min_access_level=0":  minAccessLevelFilter,
		"projects.ListProjectGroupsInput.shared_min_access_level=5":  minAccessLevelFilter,
		"projects.ListProjectGroupsInput.shared_min_access_level=60": minAccessLevelFilter,
		// The project lists build their options in a helper the handlers
		// hand their input's fields, or their input whole, which is where the
		// pairing meets them.
		"projects.ListInput.min_access_level=0":                     minAccessLevelFilter,
		"projects.ListInput.min_access_level=5":                     minAccessLevelFilter,
		"projects.ListInput.min_access_level=60":                    minAccessLevelFilter,
		"projects.ListForksInput.min_access_level=0":                minAccessLevelFilter,
		"projects.ListForksInput.min_access_level=5":                minAccessLevelFilter,
		"projects.ListForksInput.min_access_level=60":               minAccessLevelFilter,
		"projects.ListUserProjectsInput.min_access_level=0":         minAccessLevelFilter,
		"projects.ListUserProjectsInput.min_access_level=5":         minAccessLevelFilter,
		"projects.ListUserProjectsInput.min_access_level=60":        minAccessLevelFilter,
		"projects.ListUserStarredProjectsInput.min_access_level=0":  minAccessLevelFilter,
		"projects.ListUserStarredProjectsInput.min_access_level=5":  minAccessLevelFilter,
		"projects.ListUserStarredProjectsInput.min_access_level=60": minAccessLevelFilter,

		// The group member role is built by the instance one's builder, and
		// the two access token creates in a helper handed an intermediate.
		"memberroles.CreateGroupInput.base_access_level=0":  memberRoleBaseLevels,
		"memberroles.CreateGroupInput.base_access_level=50": memberRoleBaseLevels,
		"memberroles.CreateGroupInput.base_access_level=60": memberRoleBaseLevels,
		"accesstokens.GroupCreateInput.access_level=0":      resourceTokenLevels,
		"accesstokens.GroupCreateInput.access_level=5":      resourceTokenLevels,
		"accesstokens.GroupCreateInput.access_level=60":     resourceTokenLevels,
		"accesstokens.ProjectCreateInput.access_level=0":    resourceTokenLevels,
		"accesstokens.ProjectCreateInput.access_level=5":    resourceTokenLevels,
		"accesstokens.ProjectCreateInput.access_level=60":   resourceTokenLevels,

		"groups.ShareGroupInput.group_access=0":      shareAccessLevel,
		"groups.ShareGroupInput.group_access=60":     shareAccessLevel,
		"groupmembers.ShareInput.group_access=0":     shareAccessLevel,
		"groupmembers.ShareInput.group_access=60":    shareAccessLevel,
		"projects.ShareProjectInput.group_access=0":  shareAccessLevel,
		"projects.ShareProjectInput.group_access=5":  shareAccessLevel,
		"projects.ShareProjectInput.group_access=60": shareAccessLevel,

		// --- Protection levels (AccessLevelValue) ---
		"branches.ProtectInput.push_access_level":                    protectedBranchLevels,
		"branches.ProtectInput.merge_access_level":                   protectedBranchLevels,
		"branches.ProtectInput.unprotect_access_level":               protectedBranchLevels,
		"groupprotectedbranches.ProtectInput.push_access_level":      groupProtectedBranchLevels,
		"groupprotectedbranches.ProtectInput.merge_access_level":     groupProtectedBranchLevels,
		"groupprotectedbranches.ProtectInput.unprotect_access_level": groupProtectedBranchLevels,
		"tags.ProtectTagInput.create_access_level":                   "doc/api/protected_tags.md lists 0 (No access), 30 (Developer) and 40 (Maintainer) as the recognized create access levels; the other AccessLevelValue constants are membership roles",

		// --- Feature visibility (AccessControlValue) ---
		"groups.CreateInput.wiki_access_level=public": groupWikiAccessLevelPublic,
		"groups.UpdateInput.wiki_access_level=public": groupWikiAccessLevelPublic,
		// client-go types this role field with the visibility enum, so the
		// two value sets share nothing.
		"projects.UpdateInput.ci_restrict_pipeline_cancellation_role": "doc/api/projects.md documents developer, maintainer and no_one; client-go types the field as AccessControlValue, whose constants are the feature-visibility set",

		// --- Documented subsets of other value types ---
		"commits.SetStatusInput.state":                                     "doc/api/commits.md#set-the-pipeline-status-of-a-commit lists pending, running, success, failed, canceled and skipped; BuildStateValue is the full job status set, which includes states a status cannot be set to",
		"deployments.CreateInput.status=created":                           deploymentCreated,
		"deployments.UpdateInput.status=created":                           deploymentCreated,
		"groups.UpdateInput.shared_runners_setting=disabled_with_override": "doc/api/groups.md#options-for-shared_runners_setting marks disabled_with_override deprecated in favor of disabled_and_overridable, which is offered",
		"projects.UpdateInput.reviewer_assignment_strategy=dap_powered":    reviewerStrategyDAP,

		// --- Documented values client-go has no constant for (extras) ---
		"events.ListContributionEventsInput.action=approved":   eventActionApproved,
		"events.ListProjectEventsInput.action=approved":        eventActionApproved,
		"users.ListContributionEventsInput.action=approved":    eventActionApproved,
		"todos.ListInput.action=member_access_requested":       todoActionUndeclared,
		"todos.ListInput.action=merge_train_removed":           todoActionUndeclared,
		"todos.ListInput.action=unmergeable":                   todoActionUndeclared,
		"todos.ListInput.action=added_approver":                todoActionAccepted,
		"todos.ListInput.action=duo_core_access_granted":       todoActionAccepted,
		"todos.ListInput.action=duo_enterprise_access_granted": todoActionAccepted,
		"todos.ListInput.action=duo_pro_access_granted":        todoActionAccepted,
		"todos.ListInput.action=duo_workflow_input_required":   todoActionAccepted,
		"todos.ListInput.action=okr_checkin_requested":         todoActionAccepted,
		"todos.ListInput.action=review_requested":              todoActionAccepted,
		"todos.ListInput.action=review_submitted":              todoActionAccepted,
		"todos.ListInput.action=ssh_key_expired":               todoActionAccepted,
		"todos.ListInput.action=ssh_key_expiring_soon":         todoActionAccepted,
		"todos.ListInput.action=transfer_failed":               todoActionAccepted,
		"todos.ListInput.action=orbit_access_granted":          todoActionRouteValue,
		"todos.ListInput.action=review_approved":               todoActionRouteValue,
		"todos.ListInput.action=review_changes_requested":      todoActionRouteValue,

		// --- Values the route declares and client-go has no constant for (extras) ---
		"accesstokens.GroupListInput.state=all":                                           tokenStateAll,
		"containerregistry.UpdateProtectionRuleInput.minimum_access_level_for_delete=":    registryLevelRemoved,
		"containerregistry.UpdateProtectionRuleInput.minimum_access_level_for_push=":      registryLevelRemoved,
		"containerregistry.UpdateTagProtectionRuleInput.minimum_access_level_for_delete=": registryLevelRemoved,
		"containerregistry.UpdateTagProtectionRuleInput.minimum_access_level_for_push=":   registryLevelRemoved,
		"dependencies.ListInput.package_manager=apk":                                      dependencyManagerList,
		"dependencies.ListInput.package_manager=bun":                                      dependencyManagerList,
		"dependencies.ListInput.package_manager=cargo":                                    dependencyManagerList,
		"dependencies.ListInput.package_manager=conda":                                    dependencyManagerList,
		"dependencies.ListInput.package_manager=poetry":                                   dependencyManagerList,
		"dependencies.ListInput.package_manager=pub":                                      dependencyManagerList,
		"pipelines.ListMineInput.source=container_registry_push":                          pipelineSourceKeys,
		"pipelines.ListMineInput.source=dependency_management_security_update":            pipelineSourceKeys,
		"pipelines.ListMineInput.source=duo_workflow":                                     pipelineSourceKeys,
		"pipelines.ListMineInput.source=pipeline_execution_policy_schedule":               pipelineSourceKeys,
		"pipelines.ListMineInput.source=unknown":                                          pipelineSourceKeys,

		// --- Event filter values the model holds and the page omits (extras) ---
		"events.ListContributionEventsInput.action=transferred": eventFilterAccepted,
		"events.ListProjectEventsInput.action=transferred":      eventFilterAccepted,
		"users.ListContributionEventsInput.action=transferred":  eventFilterAccepted,
		"events.ListContributionEventsInput.target_type=wiki":   eventFilterAccepted,
		"events.ListProjectEventsInput.target_type=wiki":        eventFilterAccepted,
		"users.ListContributionEventsInput.target_type=wiki":    eventFilterAccepted,
		"events.ListContributionEventsInput.target_type=design": eventFilterAccepted,
		"events.ListProjectEventsInput.target_type=design":      eventFilterAccepted,
		"users.ListContributionEventsInput.target_type=design":  eventFilterAccepted,
	}
	maps.Copy(table, projectFeatureAccessLevelExemptions())
	maps.Copy(table, notificationLevelExemptions())
	return table
}

// projectFeatureAccessLevels lists the project feature visibility parameters
// that doc/api/projects.md documents as disabled, private or enabled, on both
// the create and the update input. pages_access_level and
// package_registry_access_level are deliberately absent: they are the two
// features that take public, and offer it.
var projectFeatureAccessLevels = []string{
	"analytics_access_level",
	"builds_access_level",
	"container_registry_access_level",
	"environments_access_level",
	"feature_flags_access_level",
	"forking_access_level",
	"infrastructure_access_level",
	"issues_access_level",
	"merge_requests_access_level",
	"model_experiments_access_level",
	"model_registry_access_level",
	"monitor_access_level",
	"releases_access_level",
	"repository_access_level",
	"requirements_access_level",
	"security_and_compliance_access_level",
	"snippets_access_level",
	"wiki_access_level",
}

// notificationLevelConstants are the values of client-go's
// NotificationLevelValue constants as the rule reads them, disabled (0)
// through custom (5).
var notificationLevelConstants = []string{"0", "1", "2", "3", "4", "5"}

// notificationLevelOffers lists, per notification settings input, the level
// names its schema offers: the global settings take every level but global,
// which is the one a group or project falls back to.
var notificationLevelOffers = map[string][]string{
	"UpdateGlobalInput":  {"custom", "disabled", "mention", "participating", "watch"},
	"UpdateGroupInput":   {"custom", "disabled", "global", "mention", "participating", "watch"},
	"UpdateProjectInput": {"custom", "disabled", "global", "mention", "participating", "watch"},
}

// notificationLevelExemptions excuses the notification level value by value:
// each integer the SDK's constants read as, and each name an input offers in
// their place. It is spelled per value rather than per field so that a
// constant client-go adds, or a name an input drops, is a finding instead of
// being excused with the rest of the field.
func notificationLevelExemptions() map[string]string {
	out := map[string]string{}
	for input, offered := range notificationLevelOffers {
		for _, value := range slices.Concat(notificationLevelConstants, offered) {
			out["notifications."+input+".level="+value] = notificationLevelNames
		}
	}
	return out
}

// projectFeatureAccessLevelExemptions excuses the public constant on every
// feature access level of the project create and update inputs.
func projectFeatureAccessLevelExemptions() map[string]string {
	// No size hint: a hint is invisible to every caller, so the arithmetic
	// one carried was code no test could hold to anything.
	out := map[string]string{}
	for _, field := range projectFeatureAccessLevels {
		out["projects.CreateInput."+field+"=public"] = featureAccessLevelPublic
		out["projects.UpdateInput."+field+"=public"] = featureAccessLevelPublic
	}
	return out
}
