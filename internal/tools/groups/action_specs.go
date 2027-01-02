// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groups

import (
	"context"
	"fmt"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The canonical catalog IDs this package publishes, to related actions and to
// result hints alike. Both readers take them from this one block so the two
// cannot drift: the related actions used to spell the push-rule and member
// routes by the verb-first individual tool names ("group.get_push_rules",
// "group.member_add"), which resolve to nothing, while the cards beside them
// already named the routes the catalog really holds.
const (
	actionGroupGet            = "group.get"
	actionGroupUpdate         = "group.update"
	actionGroupProjects       = "group.projects"
	actionGroupSubgroups      = "group.subgroups"
	actionGroupSharedWith     = "group.shared_with"
	actionGroupMembers        = "group.members"
	actionGroupList           = "group.list"
	actionGroupHookList       = "group.hook_list"
	actionGroupHookGet        = "group.hook_get"
	actionGroupCreate         = "group.create"
	actionGroupTransferLocs   = "group.transfer_locations"
	actionGroupDelete         = "group.delete"
	actionGroupMemberAdd      = "group.group_member_add"
	actionGroupMemberEdit     = "group.group_member_edit"
	actionProjectGet          = "project.get"
	actionProjectCreate       = "project.create"
	actionGroupHookAdd        = "group.hook_add"
	actionGroupHookEdit       = "group.hook_edit"
	actionGroupHookDelete     = "group.hook_delete"
	actionGroupTransfer       = "group.transfer"
	actionGroupUnshare        = "group.unshare_from_group"
	actionGroupPushRuleGet    = "group.push_rule_get"
	actionGroupPushRuleAdd    = "group.push_rule_add"
	actionGroupPushRuleEdit   = "group.push_rule_edit"
	actionGroupPushRuleDelete = "group.push_rule_delete"
)

const (
	paramGroupID           = "group_id"
	roleScopeGroup         = "scope_group"
	statusSuccess          = "success"
	tagGroup               = "group"
	paramSearch            = "search"
	paramHookID            = "hook_id"
	hintHookIDSource       = "Numeric hook ID from group.hook_list."
	toolGroupHookAdd       = "gitlab_group_hook_add"
	toolGroupHookTest      = "gitlab_group_hook_test"
	toolGroupHookResend    = "gitlab_group_hook_resend_event"
	toolGroupHookSetHeader = "gitlab_group_hook_set_custom_header"
	toolGroupHookDelHeader = "gitlab_group_hook_delete_custom_header"
	toolGroupHookSetURLVar = "gitlab_group_hook_set_url_variable"
	toolGroupHookDelURLVar = "gitlab_group_hook_delete_url_variable"

	toolGroupSharedProjectDelete = "gitlab_group_shared_project_delete"
	actionGroupSharedProjects    = "group.shared_projects"

	// The group hierarchy and membership reads R-ROUTE's final stack added.
	toolGroupMemberDirectList    = "gitlab_group_member_direct_list"
	toolGroupSubgroupDirectList  = "gitlab_group_subgroup_direct_list"
	toolGroupTransferToOrg       = "gitlab_group_transfer_to_organization"
	toolGroupCertClusterDiscover = "gitlab_group_cert_cluster_discover"
	toolGroupHookEventList       = "gitlab_group_hook_event_list"
	toolGroupAvatarDownload      = "gitlab_group_avatar_download"
)

// ActionSpecs returns canonical specs for core group and group hook actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_group_list — list groups visible to the authenticated user.
		groupReadSpec("list", toolutil.RouteAction(client, List), "gitlab_group_list"),
		// gitlab_group_get — fetch a single group by ID or path (returns a structured not-found result on 404).
		groupReadSpec("get", groupGetRoute(client), "gitlab_group_get").
			WithEmbeddedResource("gitlab://group/{group_id}"),
		// gitlab_group_create — create a new top-level group or subgroup.
		groupCreateSpec("create", toolutil.RouteAction(client, Create), "gitlab_group_create"),
		// gitlab_group_update — update an existing group.
		groupUpdateSpec("update", toolutil.RouteAction(client, Update), "gitlab_group_update"),
		// gitlab_group_delete — delete a group and all its projects (destructive).
		groupDeleteSpec("delete", toolutil.DestructiveVoidAction(client, Delete), "gitlab_group_delete"),
		// gitlab_group_restore — restore a previously deleted group.
		groupUpdateSpec("restore", toolutil.RouteAction(client, Restore), "gitlab_group_restore"),
		// gitlab_group_archive — archive a group (destructive, idempotent).
		groupConfirmedUpdateSpec("archive", toolutil.RouteAction(client, ArchiveOutput), "gitlab_group_archive"),
		// gitlab_group_unarchive: unarchive a group (idempotent).
		groupUpdateSpec("unarchive", toolutil.RouteAction(client, UnarchiveOutput), "gitlab_group_unarchive"),
		// gitlab_group_search — search for groups by name or path.
		groupReadSpec(paramSearch, toolutil.RouteAction(client, Search), "gitlab_group_search"),
		// gitlab_group_transfer_project: transfer a project into a group (destructive).
		groupConfirmedUpdateSpec("transfer_project", toolutil.RouteAction(client, TransferProject), "gitlab_group_transfer_project"),
		// gitlab_group_projects — list the projects that belong to a group.
		groupReadSpec("projects", toolutil.RouteAction(client, ListProjects), "gitlab_group_projects"),
		// gitlab_group_members_list — list the members of a group.
		groupReadSpec("members", toolutil.RouteAction(client, MembersList), "gitlab_group_members_list"),
		// gitlab_subgroups_list — list the subgroups of a group.
		groupReadSpec("subgroups", toolutil.RouteAction(client, SubgroupsList), "gitlab_subgroups_list"),
		// gitlab_group_shared_with_list — list groups shared with a group.
		groupReadSpec("shared_with", toolutil.RouteAction(client, SharedWithList), "gitlab_group_shared_with_list"),
		// gitlab_group_invited_list — list groups invited to a group.
		groupReadSpec("invited_groups", toolutil.RouteAction(client, InvitedList), "gitlab_group_invited_list"),
		// gitlab_group_transfer_locations — list candidate parent groups for a transfer.
		groupReadSpec("transfer_locations", toolutil.RouteAction(client, TransferLocationsList), "gitlab_group_transfer_locations"),
		// gitlab_group_hook_list: list group webhooks.
		groupHookSpec(groupReadSpec("hook_list", toolutil.RouteAction(client, ListHooks), "gitlab_group_hook_list")),
		// gitlab_group_hook_get: fetch a single group webhook by ID.
		groupHookSpec(groupReadSpec("hook_get", toolutil.RouteAction(client, GetHook), "gitlab_group_hook_get")),
		// gitlab_group_hook_add: create a new group webhook.
		groupHookSpec(groupHookAddSpec("hook_add", toolutil.RouteAction(client, AddHook), toolGroupHookAdd)),
		// gitlab_group_hook_edit: update an existing group webhook.
		groupHookSpec(groupUpdateSpec("hook_edit", toolutil.RouteAction(client, EditHook), "gitlab_group_hook_edit")),
		// gitlab_group_hook_delete: delete a group webhook (destructive).
		groupHookSpec(groupDeleteSpec("hook_delete", toolutil.DestructiveVoidAction(client, DeleteHook), "gitlab_group_hook_delete")),
		// gitlab_group_hook_set_custom_header: set a custom header on a group webhook.
		groupHookSpec(groupUpdateSpec("hook_set_custom_header", toolutil.RouteAction(client, SetHookCustomHeaderOutput), toolGroupHookSetHeader)),
		// gitlab_group_hook_delete_custom_header: delete a custom header from a group webhook (destructive).
		groupHookSpec(groupDeleteSpec("hook_delete_custom_header", toolutil.DestructiveVoidAction(client, DeleteHookCustomHeader), toolGroupHookDelHeader)),
		// gitlab_group_hook_set_url_variable: set a templated URL variable on a group webhook.
		groupHookSpec(groupUpdateSpec("hook_set_url_variable", toolutil.RouteAction(client, SetHookURLVariableOutput), toolGroupHookSetURLVar)),
		// gitlab_group_hook_delete_url_variable: delete a URL variable from a group webhook (destructive).
		groupHookSpec(groupDeleteSpec("hook_delete_url_variable", toolutil.DestructiveVoidAction(client, DeleteHookURLVariable), toolGroupHookDelURLVar)),
		// gitlab_group_hook_test: trigger a test group hook event.
		groupHookSpec(groupUpdateSpec("hook_test", toolutil.RouteAction(client, TestHookOutput).WithMemberNeeds(toolutil.ValueNeeds("trigger", map[string]string{"vulnerability_events": "ultimate"})), toolGroupHookTest)),
		// gitlab_group_hook_resend_event: resend a specific group hook event.
		groupHookSpec(groupUpdateSpec("hook_resend_event", toolutil.RouteAction(client, ResendHookEventOutput), toolGroupHookResend)),
		// gitlab_group_share_with_group — share a group with another group (Groups API).
		groupCreateSpec("share_with_group", toolutil.RouteAction(client, ShareGroupWithGroup).WithMemberNeeds(toolutil.GroupAccessLevels.LevelNeeds("group_access")), "gitlab_group_share_with_group"),
		// gitlab_group_unshare_from_group — revoke a group-to-group share (Groups API, destructive).
		groupDeleteSpec("unshare_from_group", toolutil.DestructiveVoidAction(client, UnshareGroupFromGroup), "gitlab_group_unshare_from_group"),
		// gitlab_group_shared_projects_list — list projects shared with a group.
		groupReadSpec("shared_projects", toolutil.RouteAction(client, ListSharedProjects), "gitlab_group_shared_projects_list"),
		// gitlab_group_shared_project_delete: remove a project shared with a group, from the group's side (destructive).
		groupDeleteSpec("shared_project_delete", toolutil.DestructiveVoidAction(client, DeleteSharedProject), toolGroupSharedProjectDelete),
		// gitlab_group_transfer: move a group under a new parent group or to top level (destructive).
		groupConfirmedUpdateSpec("transfer", toolutil.RouteActionWithRequest(client, TransferSubGroup), "gitlab_group_transfer"),
		// gitlab_group_upload_avatar — upload or replace a group's avatar image.
		groupUpdateSpec("upload_avatar", toolutil.RouteAction(client, UploadAvatar), "gitlab_group_upload_avatar"),
		// gitlab_group_list_provisioned_users — list users provisioned via SAML/SCIM (Premium/Ultimate).
		groupPremiumSpec(groupReadSpec("list_provisioned_users", toolutil.RouteAction(client, ListProvisionedUsers), "gitlab_group_list_provisioned_users")),
		// gitlab_group_get_push_rules — get a group's push-rule configuration (Premium/Ultimate).
		groupPremiumSpec(groupReadSpec("push_rule_get", toolutil.RouteAction(client, GetPushRules), "gitlab_group_get_push_rules")),
		// gitlab_group_add_push_rule — add push rules to a group (Premium/Ultimate).
		groupPremiumSpec(groupCreateSpec("push_rule_add", toolutil.RouteAction(client, AddPushRule), "gitlab_group_add_push_rule")),
		// gitlab_group_edit_push_rule — edit a group's push rules (Premium/Ultimate).
		groupPremiumSpec(groupUpdateSpec("push_rule_edit", toolutil.RouteAction(client, EditPushRule), "gitlab_group_edit_push_rule")),
		// gitlab_group_delete_push_rule — delete a group's push rules (Premium/Ultimate, destructive).
		groupPremiumSpec(groupDeleteSpec("push_rule_delete", toolutil.RouteAction(client, DeletePushRuleOutput), "gitlab_group_delete_push_rule")),
		// The hierarchy and membership reads R-ROUTE's final stack added.
		groupReadSpec("member_direct_list", toolutil.RouteAction(client, MemberDirectList), toolGroupMemberDirectList),
		groupReadSpec("subgroup_direct_list", toolutil.RouteAction(client, SubgroupDirectList), toolGroupSubgroupDirectList),
		groupConfirmedUpdateSpec("transfer_to_organization", toolutil.RouteAction(client, TransferToOrganization), toolGroupTransferToOrg),
		groupListSpec("cert_cluster_discover", toolutil.RouteAction(client, CertClusterDiscover), toolGroupCertClusterDiscover),
		groupHookSpec(groupReadSpec("hook_event_list", toolutil.RouteAction(client, HookEventList), toolGroupHookEventList)),
		groupReadSpec("avatar_download", toolutil.RouteAction(client, AvatarDownload), toolGroupAvatarDownload),
	}
}

// groupHookSpec marks a spec as one of the group webhook actions. GitLab's
// routes check no license, and it sends a group webhook nothing without the
// group_webhooks feature, which Premium has and registration features open as
// well (EE::Group#execute_hooks in ee/app/models/ee/group.rb and
// STARTER_FEATURES_WITH_USAGE_PING in
// ee/app/models/gitlab_subscriptions/features.rb at v19.7.0-ee). So a webhook
// is offered where it may fire, and the condition says what happens elsewhere.
func groupHookSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	return spec.AsRegistrationFeature("Elsewhere GitLab keeps a group webhook and sends it no event.")
}

// groupPremiumSpec marks a spec as a GitLab Premium/Ultimate (Enterprise) action.
func groupPremiumSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.Edition = "premium"
	return spec
}

// SetHookCustomHeaderOutput sets a group webhook custom header and returns the legacy success message shape.
func SetHookCustomHeaderOutput(ctx context.Context, client *gitlabclient.Client, input SetHookCustomHeaderInput) (toolutil.VoidOutput, error) {
	if err := SetHookCustomHeader(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("Custom header %q set on group webhook %d in group %s", input.Key, input.HookID, input.GroupID)}, nil
}

// SetHookURLVariableOutput sets a group webhook URL variable and returns the legacy success message shape.
func SetHookURLVariableOutput(ctx context.Context, client *gitlabclient.Client, input SetHookURLVariableInput) (toolutil.VoidOutput, error) {
	if err := SetHookURLVariable(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("URL variable %q set on group webhook %d in group %s", input.Key, input.HookID, input.GroupID)}, nil
}

// TestHookOutput triggers a test group hook event and returns the legacy success message shape.
func TestHookOutput(ctx context.Context, client *gitlabclient.Client, input TestHookInput) (toolutil.VoidOutput, error) {
	if err := TestHook(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("Test %s event triggered for group webhook %d in group %s", input.Trigger, input.HookID, input.GroupID)}, nil
}

// ResendHookEventOutput resends a group hook event and returns the legacy success message shape.
func ResendHookEventOutput(ctx context.Context, client *gitlabclient.Client, input ResendHookEventInput) (toolutil.VoidOutput, error) {
	if err := ResendHookEvent(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("Hook event %d resent for group webhook %d in group %s", input.HookEventID, input.HookID, input.GroupID)}, nil
}

// DeletePushRuleOutput deletes a group's push rules and returns the legacy success message shape.
func DeletePushRuleOutput(ctx context.Context, client *gitlabclient.Client, input DeletePushRuleInput) (toolutil.DeleteOutput, error) {
	if err := DeletePushRule(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: statusSuccess, Message: fmt.Sprintf("Successfully deleted push rules for group %s.", input.GroupID)}, nil
}

func groupGetRoute(client *gitlabclient.Client) toolutil.ActionRoute {
	return toolutil.RouteAction(client, Get).WrapNotFound(func(params map[string]any) any {
		return groupNotFoundOutput{Identifier: toolutil.ParamText(params[paramGroupID])}
	})
}

// ArchiveOutput archives a GitLab group and returns the legacy success message shape.
func ArchiveOutput(ctx context.Context, client *gitlabclient.Client, input ArchiveInput) (toolutil.DeleteOutput, error) {
	if err := Archive(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: statusSuccess, Message: fmt.Sprintf("Group %s archived successfully", input.GroupID)}, nil
}

// UnarchiveOutput unarchives a GitLab group and returns the legacy success message shape.
func UnarchiveOutput(ctx context.Context, client *gitlabclient.Client, input ArchiveInput) (toolutil.DeleteOutput, error) {
	if err := Unarchive(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: statusSuccess, Message: fmt.Sprintf("Group %s unarchived successfully", input.GroupID)}, nil
}

func groupReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, groupOptionsForAction(individualTool))
}

// groupListSpec is groupReadSpec for a list the output's shape cannot show:
// the certificate cluster discovery publishes two lists, the groups and the
// projects, beside the group it read, which the catalog would derive as a
// read of one object.
func groupListSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	spec := groupReadSpec(name, route, individualTool)
	spec.ContentKind = toolutil.ActionSpecContentList
	return spec
}

func groupCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, groupOptionsForAction(individualTool))
}

func groupUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, groupOptionsForAction(individualTool))
}

// groupConfirmedUpdateSpec is an update that asks for confirmation. Only the
// destructive bit changes: the constructor, and with it the idempotency hint,
// stays the update's. Four actions take it:
//
//   - transfer and transfer_project: a transfer changes the path and the URLs
//     of the project or the group and of everything under it, and who
//     inherits access to it, and the members and tokens the old namespace
//     granted stop reaching it. project.transfer makes the same move through
//     PUT /projects/:id/transfer and is destructive, so the three actions
//     that move a namespace answer alike.
//   - transfer_to_organization: moving a top-level group, with its subgroups
//     and projects, into another organization changes the organization they
//     belong to, and with it who can see the group, which is what the other
//     three moves of a namespace ask for confirmation for.
//   - archive: archiving a group does more than make it and its projects
//     read-only. GitLab takes every project of the group out of its fork
//     network and closes the open merge requests from and to their forks, and
//     group.unarchive restores neither. That is what project.archive does to
//     one project and project.delete_fork_relation is destructive for.
func groupConfirmedUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupOptionsForAction(individualTool)
	options.Destructive = true
	return toolutil.NewUpdateActionSpec(name, route, options)
}

// groupHookAddSpec is a create that asks for confirmation. A group webhook
// deletes nothing, and from then on GitLab posts the events it subscribes
// to, of every project of the group, to the host named in its url, which is
// a parameter a model can take from text the user never read. That is what
// project.hook_add and project.mirror_add are destructive for, and
// group.hook_delete stops the delivery without recalling what was sent. Only
// the destructive bit is added to the create.
func groupHookAddSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupOptionsForAction(individualTool)
	options.Destructive = true
	return toolutil.NewCreateActionSpec(name, route, options)
}

func groupDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, groupOptionsForAction(individualTool))
}

// groupOptionsForAction builds the discovery metadata for one individual
// tool. It keys on the individual tool name alone: every action here maps to
// exactly one individual tool, so the catalog action name would say nothing
// the tool name does not.
func groupOptionsForAction(individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute groups domain action.", Tags: []string{tagGroup},
		OpenWorld:      true,
		OwnerPackage:   "groups",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}

	if applyGroupHookMetadata(individualTool, &options) {
		return options
	}

	switch individualTool {
	case "gitlab_group_get":
		options.Usage = "Get one exact group by group_id (numeric ID or full path). Use this when the prompt already targets a specific group and needs metadata such as visibility, parent, web URL, or statistics."
		options.Aliases = []string{"get group", "show group details", "lookup group by path"}
		options.RelatedActions = []string{actionGroupList, actionGroupMembers, actionGroupProjects, actionGroupUpdate}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:     roleScopeGroup,
				ValueSource:      "Group numeric ID or full path from the prompt or prior discovery step.",
				ExampleBinding:   `params.group_id:"my-org/platform"`,
				CommonConfusions: []string{"Use group_id for path or ID. Do not send project_id for group lookups."},
			},
		}
		options.IndividualTool.Description = "Get one GitLab group by ID or path. Returns: group metadata, visibility, parent information, and web URL. See also: gitlab_group_list, gitlab_group_members_list, gitlab_group_projects, gitlab_group_update."
	case "gitlab_group_list":
		options.Usage = "List groups visible to the authenticated user. Use search, owned, min_access_level, and pagination when the user asks for matching or accessible groups."
		options.Aliases = []string{"list groups", "show visible groups", "find groups"}
		options.RelatedActions = []string{actionGroupGet, "group.search", actionGroupCreate}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramSearch: {
				ValueSource:      "Group name/path keywords from the user query.",
				ExampleBinding:   `params.search:"platform"`,
				CommonConfusions: []string{"search filters visible groups. It does not accept project paths."},
			},
		}
		options.IndividualTool.Description = "List accessible GitLab groups with filtering and pagination. Returns: matching groups including path, name, and visibility metadata. See also: gitlab_group_get, gitlab_group_search, gitlab_group_create."
	case "gitlab_group_create":
		options.Usage = "Create a group with name and path. Optionally set parent_id, description, visibility, and project creation permissions when requested."
		options.Aliases = []string{"create group", "create subgroup", "new group"}
		options.RelatedActions = []string{actionGroupGet, actionGroupUpdate, actionGroupDelete}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"name": {
				SemanticRole:   "group_name",
				ValueSource:    "Human-readable group display name from user intent.",
				ExampleBinding: `params.name:"Platform Team"`,
			},
			"path": {
				SemanticRole:     "group_path_segment",
				ValueSource:      "URL-safe group path segment.",
				ExampleBinding:   `params.path:"platform-team"`,
				CommonConfusions: []string{"path is a slug segment, not a full URL or namespace with slashes unless creating nested groups via parent_id."},
			},
		}
		options.IndividualTool.Description = "Create a GitLab group or subgroup. Returns: created group metadata including ID, full path, and visibility. See also: gitlab_group_get, gitlab_group_update, gitlab_group_delete."
	case "gitlab_group_members_list":
		options.Usage = "List the direct and inherited members of a group. Use query, user_ids, show_seat_info, and pagination when the user asks who belongs to a group or at what access level."
		options.Aliases = []string{"list group members", "show group members", "who is in this group"}
		options.RelatedActions = []string{actionGroupGet, actionGroupProjects, actionGroupMemberAdd}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:   roleScopeGroup,
				ValueSource:    "Group numeric ID or full path whose members are listed.",
				ExampleBinding: `params.group_id:"my-org/platform"`,
			},
		}
		options.IndividualTool.Description = "List the members of a GitLab group (direct and inherited). Returns: members with username, access level, and seat/role metadata. See also: gitlab_group_get, gitlab_group_projects, gitlab_group_member_add."
	case "gitlab_group_projects":
		options.Usage = "List the projects that belong to a group. Use include_subgroups, archived, visibility, topic, and ordering when the user asks which projects live under a group. For a long list on GitLab 19.7 and later, set pagination to keyset with order_by=id and follow next_page_token when the answer carries one: the instance serves keyset pages there behind the feature flag keyset_pagination_on_group_projects_api, off by default, and answers numbered pages otherwise."
		options.Aliases = []string{"list group projects", "show projects in group", "group repositories"}
		options.RelatedActions = []string{actionGroupGet, actionGroupSubgroups, "group.transfer_project"}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:     roleScopeGroup,
				ValueSource:      "Group numeric ID or full path whose projects are listed.",
				ExampleBinding:   `params.group_id:"my-org/platform"`,
				CommonConfusions: []string{"Set include_subgroups=true to also include projects in descendant groups."},
			},
		}
		options.IndividualTool.Description = "List the projects in a GitLab group. Returns: compact project rows with names and paths, web and clone URLs, visibility, default branch, topics, star and fork counts, archived status, and created and last-activity times. See also: gitlab_group_get, gitlab_subgroups_list, gitlab_group_transfer_project."
	case "gitlab_group_search":
		options.Usage = "Search for groups by name or path keywords. Use when the user wants to find groups matching a term without already knowing an ID or path."
		options.Aliases = []string{"search groups", "find group by name", "lookup groups"}
		options.RelatedActions = []string{actionGroupGet, actionGroupList, actionGroupCreate}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"query": {
				ValueSource:    "Group name/path keywords from the user query.",
				ExampleBinding: `params.query:"platform"`,
			},
		}
		options.IndividualTool.Description = "Search GitLab groups by name or path. Returns: matching groups with path, name, and visibility. See also: gitlab_group_list, gitlab_group_get, gitlab_group_create."
	case "gitlab_subgroups_list":
		options.Usage = "List the descendant groups (subgroups at all depths) of a group. Use search, min_access_level, visibility, and ordering when the user asks which groups nest under a group."
		options.Aliases = []string{"list subgroups", "show descendant groups", "nested groups"}
		options.RelatedActions = []string{actionGroupGet, actionGroupProjects, actionGroupTransferLocs}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:     roleScopeGroup,
				ValueSource:      "Group numeric ID or full path whose subgroups are listed.",
				ExampleBinding:   `params.group_id:"my-org/platform"`,
				CommonConfusions: []string{"Returns descendants at all depths. Set top_level_only=true for direct children only."},
			},
		}
		options.IndividualTool.Description = "List the subgroups (descendant groups) of a GitLab group. Returns: descendant groups with path, name, and visibility. See also: gitlab_group_get, gitlab_group_projects, gitlab_group_transfer_locations."
	case "gitlab_group_update":
		options.Usage = "Update an existing group's settings. Send group_id plus only the fields to change (name, path, visibility, default branch protection, Duo, runner limits, and on Premium and Ultimate the merge checks, etc.)."
		options.Aliases = []string{"update group", "edit group settings", "change group configuration"}
		options.RelatedActions = []string{actionGroupGet, actionGroupCreate, actionGroupDelete}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:   roleScopeGroup,
				ValueSource:    "Group numeric ID or full path to update.",
				ExampleBinding: `params.group_id:"my-org/platform"`,
			},
		}
		options.IndividualTool.Description = "Update a GitLab group's settings. Returns: the updated group metadata. See also: gitlab_group_get, gitlab_group_create, gitlab_group_delete."
	case "gitlab_group_delete":
		options.Usage = "Delete a group (marks it for deletion, or permanently removes it with permanently_remove=true). Destructive: this removes the group and all its projects. Confirm before calling."
		options.Aliases = []string{"delete group", "remove group", "destroy group"}
		options.RelatedActions = []string{actionGroupGet, "group.restore", actionGroupUpdate}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:     roleScopeGroup,
				ValueSource:      "Group numeric ID or full path to delete.",
				ExampleBinding:   `params.group_id:"my-org/legacy"`,
				CommonConfusions: []string{"permanently_remove=true requires full_path and bypasses the retention window."},
			},
		}
		options.IndividualTool.Description = "Delete a GitLab group and its projects. Returns: a success confirmation. See also: gitlab_group_restore, gitlab_group_get, gitlab_group_update."
	case "gitlab_group_restore":
		options.Usage = "Restore a group that was marked for deletion (within the retention window, before permanent removal). Use after an accidental delete to recover the group."
		options.Aliases = []string{"restore group", "undelete group", "recover deleted group"}
		options.RelatedActions = []string{actionGroupGet, actionGroupDelete, actionGroupList}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:   roleScopeGroup,
				ValueSource:    "Group numeric ID or full path that was marked for deletion.",
				ExampleBinding: `params.group_id:"my-org/legacy"`,
			},
		}
		options.IndividualTool.Description = "Restore a GitLab group marked for deletion. Returns: the restored group metadata. See also: gitlab_group_delete, gitlab_group_get, gitlab_group_list."
	case "gitlab_group_archive":
		options.Usage = "Archive a group, making it and its projects read-only. Use when the user wants to freeze a group without deleting it. Idempotent. Archiving an archived group is a no-op. Destructive: GitLab also removes every project of the group from its fork network and closes the open merge requests from and to their forks, and unarchive restores neither, so confirm with the user first."
		options.Aliases = []string{"archive group", "freeze group", "make group read-only"}
		options.RelatedActions = []string{actionGroupGet, "group.unarchive", actionGroupUpdate}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:   roleScopeGroup,
				ValueSource:    "Group numeric ID or full path to archive.",
				ExampleBinding: `params.group_id:"my-org/platform"`,
			},
		}
		options.IndividualTool.Description = "Archive a GitLab group, making it and its projects read-only in GitLab. Requires confirmation. Returns: a success confirmation. See also: gitlab_group_unarchive, gitlab_group_get, gitlab_group_update."
	case "gitlab_group_unarchive":
		options.Usage = "Unarchive a previously archived group, restoring write access. Idempotent. Unarchiving a non-archived group is a no-op."
		options.Aliases = []string{"unarchive group", "unfreeze group", "restore group write access"}
		options.RelatedActions = []string{actionGroupGet, "group.archive", actionGroupUpdate}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:   roleScopeGroup,
				ValueSource:    "Group numeric ID or full path to unarchive.",
				ExampleBinding: `params.group_id:"my-org/platform"`,
			},
		}
		options.IndividualTool.Description = "Unarchive a GitLab group (restore write access). Returns: a success confirmation. See also: gitlab_group_archive, gitlab_group_get, gitlab_group_update."
	case "gitlab_group_upload_avatar":
		options.Tags = []string{tagGroup, "avatar"}
		options.Usage = "Upload or replace a group's avatar image. Send group_id, filename, and exactly one of file_path (a local image the MCP server reads) or content_base64 (inline base64-encoded image). Image must be JPG/PNG/GIF under 200 KB. Requires Owner role."
		options.Aliases = []string{"upload group avatar", "set group avatar", "change group logo", "replace group picture"}
		options.RelatedActions = []string{actionGroupGet, actionGroupUpdate, actionGroupCreate}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:   roleScopeGroup,
				ValueSource:    "Group numeric ID or full path whose avatar is set.",
				ExampleBinding: `params.group_id:"my-org/platform"`,
			},
			"file_path": {
				ValueSource:      "Absolute path to a local image file on the MCP server filesystem.",
				ExampleBinding:   `params.file_path:"/tmp/logo.png"`,
				CommonConfusions: []string{"Provide exactly one of file_path or content_base64, not both. Filename is always required."},
			},
			"content_base64": {
				ValueSource:    "Base64-encoded image bytes when no local file path is available.",
				ExampleBinding: `params.content_base64:"iVBORw0KGgo..."`,
			},
		}
		options.IndividualTool.Description = "Upload or replace a GitLab group's avatar image. Returns: the updated group metadata. See also: gitlab_group_update, gitlab_group_get, gitlab_group_create."
	case "gitlab_group_list_provisioned_users":
		options.Tags = []string{tagGroup, "scim", "saml"}
		options.Usage = "List the users provisioned for a group through SAML/SCIM (Premium/Ultimate). Use username, search, active, blocked, created_after, created_before, and pagination to filter. Requires Owner role on a SAML/SCIM-enabled group."
		options.Aliases = []string{"list provisioned users", "show scim provisioned users", "saml provisioned group users", "list group enterprise users"}
		options.RelatedActions = []string{actionGroupGet, actionGroupMembers, actionGroupList}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:     roleScopeGroup,
				ValueSource:      "Group numeric ID or full path whose provisioned users are listed.",
				ExampleBinding:   `params.group_id:"my-org/platform"`,
				CommonConfusions: []string{"Lists users provisioned via the group's SAML/SCIM provider, not all members. Use group.members for membership."},
			},
			paramSearch: {
				ValueSource:    "Name, username, or email keywords to filter provisioned users.",
				ExampleBinding: `params.search:"jane"`,
			},
		}
		options.IndividualTool.Description = "List the users provisioned for a GitLab group via SAML/SCIM (Premium/Ultimate). Returns: provisioned users with username, name, state, and identity metadata. See also: gitlab_group_members_list, gitlab_group_get, gitlab_group_list."
	default:
		if !applyGroupShareTransferMetadata(individualTool, &options) {
			applyGroupRelationMetadata(individualTool, &options)
		}
	}

	applyGroupInputEnums(individualTool, &options)
	return options
}

// applyGroupInputEnums injects model-authoritative JSON Schema enum constraints
// for prose-described finite value sets in group action inputs. It is called
// after the per-action switch in groupOptionsForAction so each action retains
// its own usage/guidance while the enum injection stays in one place.
func applyGroupInputEnums(individualTool string, options *toolutil.ActionSpecOptions) {
	// Append rather than assign: applyGroupInputEnums runs after the per-action
	// switch, so any overrides a future action sets there must be preserved.
	switch individualTool {
	case "gitlab_group_list", "gitlab_subgroups_list", toolGroupSubgroupDirectList:
		options.InputSchemaOverrides = append(
			options.InputSchemaOverrides,
			toolutil.SchemaPropertyOverride("order_by", map[string]any{
				"enum": []any{"name", "path", "id", "similarity"},
			}),
		)
	case "gitlab_group_projects":
		// GET /groups/:id/projects declares star_count beside the other
		// fields (lib/api/groups.rb:593 at v19.6.1-ee) and orders by it in
		// handle_star_count_order (:240, issue 1670).
		options.InputSchemaOverrides = append(
			options.InputSchemaOverrides,
			toolutil.SchemaPropertyOverride("order_by", map[string]any{
				"enum": []any{"id", "name", "path", "created_at", "updated_at", "last_activity_at", "similarity", "star_count"},
			}),
		)
	case "gitlab_group_shared_projects_list":
		options.InputSchemaOverrides = append(
			options.InputSchemaOverrides,
			toolutil.SchemaEnumOverride("order_by", "id", "name", "path", "created_at", "updated_at", "star_count", "last_activity_at"),
		)
	case "gitlab_group_shared_with_list":
		options.InputSchemaOverrides = append(
			options.InputSchemaOverrides,
			toolutil.SchemaEnumOverride("order_by", "name", "path", "id", "similarity"),
		)
	case "gitlab_group_invited_list":
		options.InputSchemaOverrides = append(
			options.InputSchemaOverrides,
			toolutil.SchemaItemsEnumOverride("relation", "direct", "inherited"),
		)
	case "gitlab_group_create":
		options.InputSchemaOverrides = append(options.InputSchemaOverrides, groupCreateUpdateEnumOverrides(false)...)
		options.InputSchemaOverrides = append(options.InputSchemaOverrides, createSettingsOverrides()...)
	case "gitlab_group_update":
		options.InputSchemaOverrides = append(options.InputSchemaOverrides, groupCreateUpdateEnumOverrides(true)...)
		options.InputSchemaOverrides = append(options.InputSchemaOverrides, updateSettingsOverrides()...)
	case "gitlab_group_members_list":
		options.InputSchemaOverrides = append(options.InputSchemaOverrides, toolutil.SchemaEnumOverride("state", "awaiting", "active"))
	case "gitlab_group_share_with_group":
		options.InputSchemaOverrides = append(options.InputSchemaOverrides, toolutil.GroupAccessLevels.SchemaOverride("group_access"))
	}
}

// duoAgentLevelOverride closes one of the lowest roles a group asks for on the
// GitLab Duo Agent Platform to the levels GitLab takes for it, which the
// field's description already names with their roles.
func duoAgentLevelOverride(ability string, levels ...any) toolutil.InputSchemaOverride {
	return toolutil.SchemaPropertyOverride("ai_settings_attributes.minimum_access_level_"+ability, map[string]any{"enum": levels})
}

// groupCreateUpdateEnumOverrides returns the shared enum overrides for group
// create and update. When includeUpdateOnly is true, shared_runners_setting
// (present only on UpdateInput) is appended.
func groupCreateUpdateEnumOverrides(includeUpdateOnly bool) []toolutil.InputSchemaOverride {
	overrides := []toolutil.InputSchemaOverride{
		// The values create and update declare,
		// ::Gitlab::Access.project_creation_string_values
		// (lib/api/helpers/groups_helpers.rb:18 at v19.6.1-ee): owner among
		// them, which client-go also declares and doc/api/groups.md does not
		// list (issue 1670).
		toolutil.SchemaPropertyOverride("project_creation_level", map[string]any{
			"enum": []any{"noone", "owner", "maintainer", "developer", "administrator"},
		}),
		toolutil.SchemaPropertyOverride("subgroup_creation_level", map[string]any{
			"enum": []any{"owner", "maintainer"},
		}),
		toolutil.SchemaPropertyOverride("duo_availability", map[string]any{
			"enum": []any{"always_on", "default_on", "default_off", "never_on"},
		}),
		toolutil.SchemaPropertyOverride("enabled_git_access_protocol", map[string]any{
			"enum": []any{"ssh", "http", "all"},
		}),
		toolutil.SchemaPropertyOverride("wiki_access_level", map[string]any{
			"enum": []any{"disabled", "private", "enabled"},
		}),
		// Gitlab::Access.protection_values.
		toolutil.SchemaPropertyOverride("default_branch_protection", map[string]any{
			"enum": []any{0, 1, 2, 3, 4},
		}),
		// GitLab takes each level as an object naming it, and the handler
		// builds those from the list of levels published here.
		toolutil.ProtectedRefAccessLevels.SchemaItemsOverride("default_branch_protection_defaults.allowed_to_push"),
		toolutil.ProtectedRefAccessLevels.SchemaItemsOverride("default_branch_protection_defaults.allowed_to_merge"),
		// The ai_settings_attributes of
		// ee/lib/ee/api/helpers/groups_helpers.rb at v19.7.0-ee.
		toolutil.SchemaEnumOverride("ai_settings_attributes.prompt_injection_protection_level", "no_checks", "log_only", "interrupt"),
		duoAgentLevelOverride("enable_on_projects", 30, 40, 50),
		duoAgentLevelOverride("execute", 10, 15, 20, 30, 40, 50),
		duoAgentLevelOverride("execute_async", 30, 40, 50),
		duoAgentLevelOverride("manage", 30, 40, 50),
	}
	if includeUpdateOnly {
		overrides = append(overrides, toolutil.SchemaPropertyOverride("shared_runners_setting", map[string]any{
			"enum": []any{"enabled", "disabled_and_overridable", "disabled_and_unoverridable"},
		}))
	}
	return overrides
}

// applyGroupShareTransferMetadata fills in discovery metadata for the group
// sharing, shared-project listing, subgroup transfer, and push-rule tools.
// Returns true when it handled individualTool.
func applyGroupShareTransferMetadata(individualTool string, options *toolutil.ActionSpecOptions) bool {
	switch individualTool {
	case "gitlab_group_share_with_group":
		options.Usage = "Share this group with another group via the Groups API, granting that group's members access at a chosen access level. Send group_id, shared_group_id, and group_access. Requires Owner role. (group.group_member_share reaches the same route and names the recipient share_group_id.)"
		options.Aliases = []string{"share group via groups api", "grant another group access to this group", "create group-to-group share link"}
		options.RelatedActions = []string{actionGroupSharedWith, actionGroupUnshare, actionGroupGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"shared_group_id": {
				ValueSource:      "Numeric ID of the group to grant access to.",
				ExampleBinding:   `params.shared_group_id:123`,
				CommonConfusions: []string{"group_id is the group being shared. shared_group_id is the group receiving access."},
			},
			"group_access": {
				ValueSource:    "Access level: " + toolutil.GroupAccessLevels.Choices() + ".",
				ExampleBinding: `params.group_access:30`,
			},
			"member_role_id": {
				SemanticRole:     "member_role_id",
				ValueSource:      "ID of a custom member role the share grants (Ultimate). Its base access level must equal group_access.",
				ExampleBinding:   "params.member_role_id:7",
				CommonConfusions: []string{"member_role_id references a custom role definition, not group_access. Without Ultimate custom roles GitLab records the share without it."},
			},
		}
		options.IndividualTool.Description = "Share a GitLab group with another group (Groups API). Returns: a confirmation with the granted access role. See also: gitlab_group_shared_with_list, gitlab_group_unshare_from_group, gitlab_group_get."
	case "gitlab_group_unshare_from_group":
		options.Usage = "Revoke a group-to-group share via the Groups API, removing the shared group's access. Destructive. Send group_id and shared_group_id. Requires Owner role. (group.group_member_unshare is the GroupMembers-API equivalent.)"
		options.Aliases = []string{"unshare group from group via groups api", "revoke group-to-group share link", "remove shared group access link"}
		options.RelatedActions = []string{actionGroupSharedWith, "group.share_with_group", actionGroupGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"shared_group_id": {
				ValueSource:      "Numeric ID of the group whose share is removed.",
				ExampleBinding:   `params.shared_group_id:123`,
				CommonConfusions: []string{"Use group.shared_with to find the shared group IDs first."},
			},
		}
		options.IndividualTool.Description = "Revoke a group-to-group share (Groups API). Returns: a success confirmation. See also: gitlab_group_share_with_group, gitlab_group_shared_with_list, gitlab_group_get."
	case "gitlab_group_shared_projects_list":
		options.Usage = "List the projects shared *into* this group from elsewhere (not the group's own projects). Use when the user asks which external projects a group can access via sharing."
		options.Aliases = []string{"list group shared projects", "projects shared with group", "show externally shared projects"}
		options.RelatedActions = []string{actionGroupProjects, "group.shared_project_delete", actionGroupSharedWith, actionGroupGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:     roleScopeGroup,
				ValueSource:      "Group numeric ID or full path whose shared projects are listed.",
				ExampleBinding:   `params.group_id:"my-org/platform"`,
				CommonConfusions: []string{"Lists projects shared *into* the group. Use group.projects for the group's own projects."},
			},
		}
		options.IndividualTool.Description = "List projects shared with a GitLab group. Returns: compact project rows with names and paths, web and clone URLs, visibility, default branch, topics, star and fork counts, archived status, and created and last-activity times. See also: gitlab_group_projects, gitlab_group_shared_project_delete, gitlab_group_shared_with_list, gitlab_group_get."
	case toolGroupSharedProjectDelete:
		options.Usage = "Remove a project shared *into* this group, from the group's side: the share project.share_with_group created, which project.delete_shared_group removes from the project's side. Destructive. Send group_id and the numeric project_id group.shared_projects lists. Requires the Owner role on the group, and no access to the project."
		options.Aliases = []string{"remove shared project from group", "remove project shared into group", "revoke project shared with group", "delete group project share link"}
		options.RelatedActions = []string{actionGroupSharedProjects, "project.delete_shared_group", "project.share_with_group", actionGroupGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:     roleScopeGroup,
				ValueSource:      "Group numeric ID or full path the project is shared with.",
				ExampleBinding:   `params.group_id:"my-org/platform"`,
				CommonConfusions: []string{"group_id is the group the project was shared into, not the project's own namespace."},
			},
			"project_id": {
				ValueSource:      "Numeric ID of the shared project, from group.shared_projects.",
				ExampleBinding:   `params.project_id:42`,
				CommonConfusions: []string{"GitLab takes the numeric ID alone here, not the project's path."},
			},
		}
		options.IndividualTool.Description = "Remove a project shared with a GitLab group, from the group's side. Returns: a success confirmation. See also: gitlab_group_shared_projects_list, gitlab_project_delete_shared_group, gitlab_project_share_with_group, gitlab_group_get."
	case "gitlab_group_transfer":
		options.Usage = "Move this group under a new parent group, or omit parent_id to promote a subgroup to a top-level group. Destructive: the move changes the path and URLs of everything under the group and who inherits access to it, so confirm with the user first. Use group.transfer_locations first to find valid parents. Requires Owner role on both ends. GitLab 19.4 and later move the group in the background, so this waits up to 45 seconds for the move and answers an error if GitLab reports it failed, quoting GitLab's reason from 19.5. If it has neither landed nor failed by then the answer carries transfer_queued and shows the group where it still is: read it back with group.get later, and do not send the transfer again, which GitLab runs a second time while the first is queued and refuses while it runs."
		options.Aliases = []string{"transfer group", "move group to new parent", "promote subgroup to top level", "change group parent"}
		options.RelatedActions = []string{actionGroupTransferLocs, actionGroupGet, actionGroupSubgroups}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"parent_id": {
				ValueSource:      "Numeric ID of the destination parent group. Omit to promote to top level.",
				ExampleBinding:   `params.parent_id:42`,
				CommonConfusions: []string{"parent_id is the destination. group_id is the group being moved. Omit parent_id to make the group top-level."},
			},
		}
		options.IndividualTool.Description = "Transfer a GitLab group under a new parent (or to top level), waiting up to 45 seconds for GitLab to apply the move. Requires confirmation. Returns: the group under its new parent, or with transfer_queued set and its current parent when GitLab has not applied the move yet, or an error when GitLab reports the move failed, with GitLab's reason from 19.5. See also: gitlab_group_transfer_locations, gitlab_group_get, gitlab_subgroups_list."
	default:
		return applyGroupPushRuleMetadata(individualTool, options)
	}
	return true
}

// applyGroupPushRuleMetadata fills in discovery metadata for the group push-rule
// tools. Returns true when it handled individualTool.
func applyGroupPushRuleMetadata(individualTool string, options *toolutil.ActionSpecOptions) bool {
	options.Tags = []string{tagGroup, "push_rule"}
	options.RelatedActions = []string{actionGroupPushRuleGet, actionGroupPushRuleAdd, actionGroupPushRuleEdit, actionGroupPushRuleDelete}
	options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		paramGroupID: {
			SemanticRole:     roleScopeGroup,
			ValueSource:      "Group that owns the singleton push rule.",
			ExampleBinding:   `params.group_id:"my-org/platform"`,
			CommonConfusions: []string{"Group push rules are a group-scoped singleton. There is no push_rule_id parameter."},
		},
	}
	switch individualTool {
	case "gitlab_group_get_push_rules":
		options.Usage = "Get a group's push rules. Returns the singleton push-rule configuration such as commit_message_regex and reject_unsigned_commits. Premium/Ultimate, Owner role."
		options.Aliases = []string{"get group push rules", "show group push rule configuration", "view group push rule", "fetch group push rules"}
		options.IndividualTool.Description = "Get a GitLab group's push rules. Returns: the singleton push-rule configuration. See also: gitlab_group_add_push_rule, gitlab_group_edit_push_rule."
	case "gitlab_group_add_push_rule":
		options.Usage = "Add push rules to a group. Include at least one rule-setting parameter such as commit_message_regex, reject_unsigned_commits, prevent_secrets, branch_name_regex, or deny_delete_tag. Do not call add with group_id alone. Premium/Ultimate, Owner role."
		options.Aliases = []string{"add group push rule", "create group push rules", "set group push rule", "configure group push rules"}
		options.IndividualTool.Description = "Add push rules to a GitLab group. Returns: the created push-rule configuration. See also: gitlab_group_get_push_rules, gitlab_group_edit_push_rule."
	case "gitlab_group_edit_push_rule":
		options.Usage = "Edit a group's push rules. Send group_id plus only the settings to change. Use reject_unsigned_commits, not deny_unsigned_commits. Premium/Ultimate, Owner role. " + toolutil.PushRuleRelaxUsage
		options.Aliases = []string{"edit group push rule", "update group push rules", "modify group push rule", "change group push rule"}
		options.IndividualTool.Description = "Edit a GitLab group's push rules. Relaxing a rule requires confirmation. Returns: the updated push-rule configuration. See also: gitlab_group_get_push_rules, gitlab_group_add_push_rule."
	case "gitlab_group_delete_push_rule":
		options.Usage = "Delete a group's push rules. Destructive. Send group_id. Premium/Ultimate, Owner role."
		options.Aliases = []string{"delete group push rule", "remove group push rules", "drop group push rules", "clear group push rule"}
		options.IndividualTool.Description = "Delete a GitLab group's push rules. Returns: a success confirmation. See also: gitlab_group_get_push_rules, gitlab_group_add_push_rule."
	default:
		return false
	}
	return true
}

// applyGroupRelationMetadata fills in discovery metadata for the group-relation
// tools (transfer-project, shared-with, invited-groups, transfer-locations).
// Split out of groupOptionsForAction to keep its maintainability index above
// the linter threshold.
func applyGroupRelationMetadata(individualTool string, options *toolutil.ActionSpecOptions) {
	switch individualTool {
	case "gitlab_group_transfer_project":
		options.Usage = "Move an existing project into this group's namespace, as an administrator. Destructive: the move changes the project's path and URLs and who inherits access to it, so confirm with the user first. GitLab refuses this route to anyone else, the project's owner included, who moves a project with project.transfer instead. The move is applied before GitLab answers, and the answer is the destination group rather than the project: read the project with project.get to see its new path. To discover which groups a group itself can be transferred into, use group.transfer_locations instead."
		options.Aliases = []string{"transfer project to group", "move project into group", "relocate project namespace"}
		options.RelatedActions = []string{actionGroupGet, actionGroupTransferLocs, actionGroupProjects, "project.transfer"}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"project_id": {
				SemanticRole:     "scope_project",
				ValueSource:      "Numeric ID or full path of the project to move.",
				ExampleBinding:   `params.project_id:"my-org/legacy-service"`,
				CommonConfusions: []string{"project_id is the project being moved. group_id is the destination group."},
			},
		}
		options.IndividualTool.Description = "Transfer a project into a GitLab group namespace (administrators only). Requires confirmation. Returns: the destination group's metadata, not the project's. See also: gitlab_group_transfer_locations, gitlab_group_get, gitlab_group_projects."
	case "gitlab_group_shared_with_list":
		options.Usage = "List the groups that have been shared with this group (group-to-group shares granting members access). Use when the user asks which groups can access a group via sharing, not its members or subgroups."
		options.Aliases = []string{"groups shared with this group", "list shared groups", "group share grants", "who shares this group"}
		options.RelatedActions = []string{actionGroupGet, actionGroupMembers, "group.invited_groups", actionGroupSubgroups}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:     roleScopeGroup,
				ValueSource:      "Group numeric ID or full path whose inbound shares are listed.",
				ExampleBinding:   `params.group_id:"my-org/platform"`,
				CommonConfusions: []string{"Lists groups shared *with* this group. It does not list this group's members or the projects it was shared into."},
			},
		}
		options.IndividualTool.Description = "List groups shared with a GitLab group (group-to-group shares). Returns: the shared groups with path, visibility, and access metadata. See also: gitlab_group_invited_list, gitlab_group_members_list, gitlab_subgroups_list."
	case "gitlab_group_invited_list":
		options.Usage = "List the groups invited to this group. Use when the user asks which groups were invited (directly or by inheritance) to collaborate on a group."
		options.Aliases = []string{"invited groups", "groups invited to group", "list group invitations", "group collaborators"}
		options.RelatedActions = []string{actionGroupGet, actionGroupSharedWith, actionGroupMembers}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:   roleScopeGroup,
				ValueSource:    "Group numeric ID or full path whose invited groups are listed.",
				ExampleBinding: `params.group_id:"my-org/platform"`,
			},
			"relation": {
				ValueSource:      "Inheritance filter: direct, inherited, or both.",
				ExampleBinding:   `params.relation:["direct"]`,
				CommonConfusions: []string{"relation filters by how the invitation reaches the group. It is not an access level."},
			},
		}
		options.IndividualTool.Description = "List groups invited to a GitLab group. Returns: the invited groups with path and access metadata. See also: gitlab_group_shared_with_list, gitlab_group_members_list, gitlab_group_get."
	case "gitlab_group_transfer_locations":
		options.Usage = "List the parent groups this group can be transferred (moved) into. Use this BEFORE attempting a group transfer to discover valid destinations. The caller needs the Owner role on a destination for it to appear."
		options.Aliases = []string{"transfer locations", "where can I move this group", "candidate parent groups", "available group transfer targets", "valid destinations for group transfer"}
		options.RelatedActions = []string{actionGroupGet, "group.transfer_project", actionGroupSubgroups}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:     roleScopeGroup,
				ValueSource:      "Group numeric ID or full path that would be moved.",
				ExampleBinding:   `params.group_id:"my-org/legacy-team"`,
				CommonConfusions: []string{"This lists destinations for moving the *group itself*. To move a project into a group, use group.transfer_project."},
			},
		}
		options.IndividualTool.Description = "List candidate parent groups for transferring a GitLab group. Returns: eligible destination groups with id, name, and full path. See also: gitlab_group_transfer_project, gitlab_group_get, gitlab_subgroups_list."
	default:
		applyGroupHierarchyMetadata(individualTool, options)
	}
}

// groupIDParamGuidance is the group_id guidance the hierarchy actions share.
func groupIDParamGuidance(valueSource string) map[string]toolutil.ParameterGuidance {
	return map[string]toolutil.ParameterGuidance{
		paramGroupID: {SemanticRole: roleScopeGroup, ValueSource: valueSource, ExampleBinding: `params.group_id:"my-org/platform"`},
	}
}

// applyGroupHierarchyMetadata fills in discovery metadata for the group
// hierarchy and membership reads R-ROUTE's final stack added: the direct
// members and subgroups, the move to an organization, the certificate-based
// cluster discovery, a hook's delivered events and the avatar download.
func applyGroupHierarchyMetadata(individualTool string, options *toolutil.ActionSpecOptions) {
	switch individualTool {
	case toolGroupMemberDirectList:
		options.Usage = "List only the direct members of a group, leaving out anyone who reaches it through an ancestor group or an invited group. group.members lists every member, the inherited ones included."
		options.Aliases = []string{"list direct group members", "group members without inherited", "who was added to this group directly"}
		options.RelatedActions = []string{actionGroupMembers, actionGroupMemberAdd, actionGroupGet}
		options.ParameterGuidance = groupIDParamGuidance("Group numeric ID or full path whose direct members are listed.")
		options.IndividualTool.Description = "List the direct members of a GitLab group. Returns: members with username, access level, and seat/role metadata, and pagination. See also: gitlab_group_members_list, gitlab_group_member_add."
	case toolGroupSubgroupDirectList:
		options.Usage = "List only the immediate subgroups of a group, one level down. group.subgroups lists the descendant groups at every depth. Takes the same filters."
		options.Aliases = []string{"list direct subgroups", "immediate child groups", "one level of subgroups"}
		options.RelatedActions = []string{actionGroupSubgroups, actionGroupGet, actionGroupProjects}
		options.ParameterGuidance = groupIDParamGuidance("Group numeric ID or full path whose direct subgroups are listed.")
		options.IndividualTool.Description = "List the direct subgroups of a GitLab group. Returns: subgroups with path, name, and visibility, and pagination. See also: gitlab_subgroups_list, gitlab_group_get."
	case toolGroupTransferToOrg:
		options.Usage = "Move a top-level group, with its subgroups and projects, into another organization (an experiment). Destructive: it changes who can see the group, so confirm with the user first. Needs the Owner role. A self-managed instance holds one organization, so GitLab answers 400 there for a group already in it."
		options.Aliases = []string{"move group to organization", "transfer group organization", "change group organization"}
		options.RelatedActions = []string{actionGroupGet, actionGroupTransfer}
		options.ParameterGuidance = groupIDParamGuidance("Group numeric ID or full path of the top-level group to move.")
		options.IndividualTool.Description = "Transfer a GitLab group to an organization. Requires confirmation. Returns: the group as GitLab answered when it accepted the move. See also: gitlab_group_transfer, gitlab_group_get."
	case toolGroupCertClusterDiscover:
		options.Usage = "List the certificate-based Kubernetes clusters left in a group's hierarchy, grouped by the group or project that holds them, before GitLab removes them. Counts only the groups and projects where the caller is a Maintainer. Takes the group's numeric ID."
		options.Aliases = []string{"find certificate based clusters", "discover cert clusters", "legacy kubernetes clusters in group"}
		options.RelatedActions = []string{actionGroupGet, actionGroupSubgroups}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {SemanticRole: roleScopeGroup, ValueSource: "Numeric group ID from group.get. GitLab takes no path here.", ExampleBinding: "params.group_id:42"},
		}
		options.IndividualTool.Description = "Discover the certificate-based clusters in a GitLab group's hierarchy. Returns: the clusters (id, name) of each group and project that holds any. See also: gitlab_group_get, gitlab_subgroups_list."
	case toolGroupHookEventList:
		options.Usage = "List the events a group webhook delivered, with the request it sent and the answer it got, filtered by status code or class. Requires Owner role. Pages hold at most 20 events. The hook's secret token is never shown."
		options.Aliases = []string{"list group hook events", "group webhook delivery log", "group webhook history"}
		options.RelatedActions = []string{actionGroupHookGet, actionGroupHookList, "group.hook_resend_event"}
		options.ParameterGuidance = groupIDParamGuidance("Group numeric ID or full path that owns the hook.")
		options.ParameterGuidance[paramHookID] = toolutil.ParameterGuidance{SemanticRole: "hook_id", ValueSource: hintHookIDSource, ExampleBinding: "params.hook_id:7"}
		options.IndividualTool.Description = "List the delivered events of a GitLab group webhook. Returns: each event's trigger, URL, request and response headers and bodies, status, and duration, and pagination. See also: gitlab_group_hook_get, gitlab_group_hook_resend_event."
	case toolGroupAvatarDownload:
		options.Usage = "Download a group's avatar image, base64-encoded, up to the shared download ceiling. GitLab answers 404 for a group that has no avatar."
		options.Aliases = []string{"download group avatar", "get group image", "fetch group logo"}
		options.RelatedActions = []string{actionGroupGet, "group.upload_avatar"}
		options.ParameterGuidance = groupIDParamGuidance("Group numeric ID or full path whose avatar is downloaded.")
		options.IndividualTool.Description = "Download the avatar of a GitLab group. Returns: the image base64-encoded with its media type and size. See also: gitlab_group_get, gitlab_group_upload_avatar."
	}
}

// applyGroupHookMetadata fills in discovery metadata for the five group-webhook
// tools. It returns true when it handled individualTool, letting the caller
// short-circuit. Split out of groupOptionsForAction to keep that function's
// cyclomatic complexity flat.
func applyGroupHookMetadata(individualTool string, options *toolutil.ActionSpecOptions) bool {
	switch individualTool {
	case "gitlab_group_hook_list":
		options.Usage = "List the webhooks configured on a group. Use when the user asks which webhooks fire for a group and its subgroups/projects. Requires Owner role."
		options.Aliases = []string{"list group hooks", "show group webhooks", "group webhook list"}
		options.RelatedActions = []string{actionGroupHookGet, actionGroupHookAdd, actionGroupGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramGroupID: {
				SemanticRole:   roleScopeGroup,
				ValueSource:    "Group numeric ID or full path whose webhooks are listed.",
				ExampleBinding: `params.group_id:"my-org/platform"`,
			},
		}
		options.IndividualTool.Description = "List the webhooks on a GitLab group. Returns: hooks with URL, enabled events, and SSL settings. See also: gitlab_group_hook_get, gitlab_group_hook_add, gitlab_group_get."
	case "gitlab_group_hook_get":
		options.Usage = "Fetch a single group webhook by hook_id. Use to inspect a webhook's URL, enabled events, and SSL/header settings. Requires Owner role."
		options.Aliases = []string{"get group hook", "show group webhook", "view group webhook details"}
		options.RelatedActions = []string{actionGroupHookList, actionGroupHookEdit, actionGroupHookDelete}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramHookID: {
				ValueSource:    hintHookIDSource,
				ExampleBinding: `params.hook_id:42`,
			},
		}
		options.IndividualTool.Description = "Get a single GitLab group webhook by ID. Returns: the hook's URL, enabled events, and SSL/header metadata. See also: gitlab_group_hook_list, gitlab_group_hook_edit, gitlab_group_hook_delete."
	case "gitlab_group_hook_delete":
		options.Usage = "Delete a group webhook by hook_id. Destructive and irreversible. Confirm before calling. Requires Owner role."
		options.Aliases = []string{"delete group hook", "remove group webhook", "destroy group webhook"}
		options.RelatedActions = []string{actionGroupHookList, actionGroupHookGet, actionGroupHookAdd}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramHookID: {
				ValueSource:    hintHookIDSource,
				ExampleBinding: `params.hook_id:42`,
			},
		}
		options.IndividualTool.Description = "Delete a GitLab group webhook. Returns: a success confirmation. See also: gitlab_group_hook_list, gitlab_group_hook_get, gitlab_group_hook_add."
	case toolGroupHookAdd, "gitlab_group_hook_edit":
		applyGroupHookAddEditMetadata(individualTool, options)
	case toolGroupHookSetHeader, toolGroupHookDelHeader,
		toolGroupHookSetURLVar, toolGroupHookDelURLVar,
		toolGroupHookTest, toolGroupHookResend:
		applyGroupHookSubOpMetadata(individualTool, options)
	default:
		return false
	}
	return true
}

// applyGroupHookSubOpMetadata fills in discovery metadata for the group-webhook
// sub-operation tools (custom headers, URL variables, test triggers, resends).
func applyGroupHookSubOpMetadata(individualTool string, options *toolutil.ActionSpecOptions) {
	options.RelatedActions = []string{actionGroupHookGet, actionGroupHookList, actionGroupHookEdit}
	options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		paramHookID: {
			ValueSource:    hintHookIDSource,
			ExampleBinding: `params.hook_id:42`,
		},
	}
	switch individualTool {
	case toolGroupHookSetHeader:
		options.Usage = "Set (create or update) a custom HTTP header on a group webhook by hook_id and key. The value is write-only and masked on read. Requires Owner role. " + toolutil.HookSetValueUsage
		options.Aliases = []string{"set group hook custom header", "add webhook header to group hook", "configure group webhook header"}
		options.IndividualTool.Description = "Set a custom header on a GitLab group webhook. Replacing a header the webhook already has requires confirmation. Returns: a success confirmation. See also: gitlab_group_hook_delete_custom_header, gitlab_group_hook_get."
	case toolGroupHookDelHeader:
		options.Usage = "Delete a custom HTTP header from a group webhook by hook_id and key. Destructive. Requires Owner role."
		options.Aliases = []string{"delete group hook custom header", "remove webhook header from group hook", "drop group webhook header", "clear group hook custom header"}
		options.IndividualTool.Description = "Delete a custom header from a GitLab group webhook. Returns: a success confirmation. See also: gitlab_group_hook_set_custom_header, gitlab_group_hook_get."
	case toolGroupHookSetURLVar:
		options.Usage = "Set (create or update) a templated URL variable on a group webhook by hook_id and key. The value is write-only and masked on read. Requires Owner role. " + toolutil.HookSetValueUsage
		options.Aliases = []string{"set group hook url variable", "add url variable to group webhook", "configure group webhook url variable", "create group hook url variable"}
		options.IndividualTool.Description = "Set a URL variable on a GitLab group webhook. Replacing a variable the webhook already has requires confirmation. Returns: a success confirmation. See also: gitlab_group_hook_delete_url_variable, gitlab_group_hook_get."
	case toolGroupHookDelURLVar:
		options.Usage = "Delete a templated URL variable from a group webhook by hook_id and key. Destructive. Requires Owner role."
		options.Aliases = []string{"delete group hook url variable", "remove url variable from group webhook", "drop group webhook url variable", "clear group hook url variable"}
		options.IndividualTool.Description = "Delete a URL variable from a GitLab group webhook. Returns: a success confirmation. See also: gitlab_group_hook_set_url_variable, gitlab_group_hook_get."
	case toolGroupHookTest:
		options.Usage = "Trigger a test event for a group webhook by hook_id and trigger event type (push_events, pipeline_events, etc.). Use to verify webhook delivery. Requires Owner role."
		options.Aliases = []string{"test group webhook", "trigger group hook test", "send test event to group webhook", "fire test event for group hook"}
		options.IndividualTool.Description = "Trigger a test event for a GitLab group webhook. Returns: a success confirmation. See also: gitlab_group_hook_get, gitlab_group_hook_resend_event."
		// The event names GitLab can test on POST
		// /groups/:id/hooks/:hook_id/test/:trigger. The route declares every
		// ProjectHook trigger (lib/api/hooks/trigger_test.rb:30 at
		// v19.6.1-ee); TestHooks::BaseService refuses one the group hook does
		// not have, resource_deploy_token_events
		// (ee/app/models/hooks/group_hook.rb:16), and one
		// TestHooks::ProjectService builds no data for, confidential_note_events,
		// deployment_events and feature_flag_events
		// (app/services/test_hooks/base_service.rb:17, issue 1670).
		options.InputSchemaOverrides = append(
			options.InputSchemaOverrides,
			toolutil.SchemaEnumOverride("trigger",
				"push_events", "tag_push_events", "issues_events", "confidential_issues_events", "note_events",
				"merge_requests_events", "job_events", "pipeline_events", "wiki_page_events", "releases_events",
				"milestone_events", "emoji_events", "resource_access_token_events", "vulnerability_events"),
		)
	case toolGroupHookResend:
		options.Usage = "Resend a specific previously-delivered group hook event by hook_id and hook_event_id. Use to retry a failed webhook delivery. Requires Owner role."
		options.Aliases = []string{"resend group hook event", "retry group webhook delivery", "redeliver group hook event", "replay group webhook event"}
		options.IndividualTool.Description = "Resend a GitLab group hook event. Returns: a success confirmation. See also: gitlab_group_hook_test, gitlab_group_hook_get."
	}
}

// applyGroupHookAddEditMetadata fills in shared and per-tool metadata for the
// hook add/edit tools, including the branch_filter_strategy enum override.
func applyGroupHookAddEditMetadata(individualTool string, options *toolutil.ActionSpecOptions) {
	// branch_filter_strategy is an enum on the GitLab side (wildcard, regex,
	// all_branches). The jsonschema tag on HookInput already lists the three
	// values in the description; this override adds the same values as a proper
	// schema enum so the LLM can rely on validation rather than just textual
	// inference.
	options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		toolutil.SchemaPropertyOverride("branch_filter_strategy", map[string]any{
			"enum": []any{"wildcard", "regex", "all_branches"},
		}),
	}
	options.RelatedActions = []string{actionGroupHookList, actionGroupHookGet, actionGroupHookDelete}
	options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		"url": {
			ValueSource:      "HTTP(S) endpoint that should receive webhook payloads.",
			ExampleBinding:   `params.url:"https://ci.example.com/gitlab-hook"`,
			CommonConfusions: []string{"Enable specific event flags (push_events, merge_requests_events, etc.). A hook with no events fires nothing."},
		},
	}
	if individualTool == toolGroupHookAdd {
		options.Usage = "Create a group webhook. Send url plus the event flags to enable (push_events, merge_requests_events, pipeline_events, etc.) and optional token/custom_headers/custom_webhook_template. Requires Owner role. " + toolutil.HookAddUsage
		options.Aliases = []string{"add group hook", "create group webhook", "register group webhook"}
		options.IndividualTool.Description = "Create a webhook on a GitLab group. Requires confirmation. Returns: the created hook with URL, enabled events, and SSL/header metadata. See also: gitlab_group_hook_list, gitlab_group_hook_get, gitlab_group_hook_delete."
		return
	}
	options.Usage = "Update an existing group webhook by hook_id. Send only the fields to change. Unset fields keep their current values. Requires Owner role. " + toolutil.HookEditUsage
	options.Aliases = []string{"edit group hook", "update group webhook", "modify group webhook"}
	options.IndividualTool.Description = "Update a GitLab group webhook. Pointing it at another URL or replacing a secret requires confirmation. Returns: the updated hook with URL, enabled events, and SSL/header metadata. See also: gitlab_group_hook_list, gitlab_group_hook_get, gitlab_group_hook_delete."
}
