// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupmembers

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/members"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The names these specs register under, and the canonical catalog IDs they are
// published as.
//
// A spec is registered under its bare name and the catalog publishes it under
// the group it is aggregated into, buildGroupActionSpecs in
// internal/tools/action_specs.go, so the ID a model calls is "group." plus
// that name. Every RelatedActions entry in this file used to spell the bare
// form: "group_member_edit" resolves to no action, and a model that followed
// one was answered "unknown action". Each ID below is written out whole, as a
// join of two constants is an expression no coverage profile reaches, and
// TestActionIDs_EachIsTheGroupDomainAndItsSpecName holds each to the spec it
// names, so renaming an action without its ID fails there.
const (
	specMemberGet            = "group_member_get"
	specMemberGetInherited   = "group_member_get_inherited"
	specMemberAdd            = "group_member_add"
	specMemberEdit           = "group_member_edit"
	specMemberRemove         = "group_member_remove"
	specMemberShare          = "group_member_share"
	specMemberUnshare        = "group_member_unshare"
	specBillableMembers      = "group_billable_members_list"
	specBillableMemberships  = "group_billable_member_memberships_list"
	specBillableMemberRemove = "group_billable_member_remove"

	actionGroupGet     = "group.get"
	actionGroupMembers = "group.members"

	actionMemberGet            = "group.group_member_get"
	actionMemberGetInherited   = "group.group_member_get_inherited"
	actionMemberEdit           = "group.group_member_edit"
	actionMemberRemove         = "group.group_member_remove"
	actionMemberShare          = "group.group_member_share"
	actionMemberUnshare        = "group.group_member_unshare"
	actionBillableMembers      = "group.group_billable_members_list"
	actionBillableMemberships  = "group.group_billable_member_memberships_list"
	actionBillableMemberRemove = "group.group_billable_member_remove"

	toolBillableMembers           = "gitlab_list_billable_group_members"
	toolBillableMemberMemberships = "gitlab_list_billable_member_memberships"
	toolBillableMemberRemove      = "gitlab_remove_billable_group_member"

	// The member routes of GitLab's Enterprise Edition R-ROUTE's final stack
	// reached: the indirect billable memberships, the LDAP override and the
	// approval of members awaiting it.
	specBillableMemberIndirect = "group_billable_member_indirect_list"
	specMemberOverrideSet      = "group_member_override_set"
	specMemberOverrideRemove   = "group_member_override_remove"
	specMemberApprove          = "group_member_approve"
	specMemberApproveAll       = "group_member_approve_all"
	specPendingMembers         = "group_pending_member_list"
	specMemberStateUpdate      = "group_member_state_update"

	actionMemberOverrideSet    = "group.group_member_override_set"
	actionMemberOverrideRemove = "group.group_member_override_remove"
	actionMemberApprove        = "group.group_member_approve"
	actionMemberApproveAll     = "group.group_member_approve_all"
	actionPendingMembers       = "group.group_pending_member_list"
	actionMemberStateUpdate    = "group.group_member_state_update"

	toolBillableMemberIndirect = "gitlab_group_billable_member_indirect_list"
	toolMemberOverrideSet      = "gitlab_group_member_override_set"
	toolMemberOverrideRemove   = "gitlab_group_member_override_remove"
	toolMemberApprove          = "gitlab_group_member_approve"
	toolMemberApproveAll       = "gitlab_group_member_approve_all"
	toolPendingMembers         = "gitlab_group_pending_member_list"
	toolMemberStateUpdate      = "gitlab_group_member_state_update"
)

// ActionSpecs returns canonical specs for group member actions. The get,
// get_inherited, add, edit, remove, share, and unshare routes are projected
// into the dynamic, meta, individual, and audit surfaces by the action catalog
// (ADR-0004). Each spec carries action-specific discovery metadata (Usage,
// natural-language Aliases, canonical RelatedActions, ParameterGuidance, and an
// individual-tool Description) per the 1:1 audit R-META requirement.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		groupMemberReadSpec(specMemberGet, toolutil.RouteAction(client, GetMember), "gitlab_group_member_get"),
		groupMemberReadSpec(specMemberGetInherited, toolutil.RouteAction(client, GetInheritedMember), "gitlab_group_member_get_inherited"),
		groupMemberAddSpec(client),
		groupMemberUpdateSpec(specMemberEdit, levelRoute(toolutil.RouteAction(client, EditMember), "gitlab_group_member_edit"), "gitlab_group_member_edit"),
		groupMemberDeleteSpec(specMemberRemove, toolutil.DestructiveAction(client, removeMemberOutput), "gitlab_group_member_remove"),
		groupMemberCreateSpec(specMemberShare, levelRoute(toolutil.RouteAction(client, ShareGroup), "gitlab_group_share"), "gitlab_group_share"),
		groupMemberDeleteSpec(specMemberUnshare, toolutil.DestructiveAction(client, unshareGroupOutput), "gitlab_group_unshare"),
		billableMembersListSpec(client),
		billableMemberReadSpec(specBillableMemberships, toolutil.RouteAction(client, ListBillableMemberMemberships), toolBillableMemberMemberships),
		billableMemberDeleteSpec(specBillableMemberRemove, toolutil.DestructiveAction(client, removeBillableMemberOutput), toolBillableMemberRemove),
		billableMemberReadSpec(specBillableMemberIndirect, toolutil.RouteAction(client, ListBillableIndirect), toolBillableMemberIndirect),
		billableMemberReadSpec(specPendingMembers, toolutil.RouteAction(client, ListPending), toolPendingMembers),
		premiumMemberWriteSpec(specMemberOverrideSet, toolutil.RouteAction(client, SetOverride), toolMemberOverrideSet),
		premiumMemberRemoveSpec(specMemberOverrideRemove, toolutil.DestructiveAction(client, RemoveOverride), toolMemberOverrideRemove),
		enterpriseBuildMemberWriteSpec(specMemberApprove, toolutil.RouteAction(client, Approve), toolMemberApprove),
		enterpriseBuildMemberConfirmedWriteSpec(specMemberApproveAll, toolutil.RouteAction(client, ApproveAll), toolMemberApproveAll),
		memberStateUpdateSpec(client),
	}
}

// premiumMemberWriteSpec builds an idempotent write over a member route of
// GitLab's Enterprise Edition, gated to Premium/Ultimate.
func premiumMemberWriteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupMemberOptions(individualTool)
	options.Edition = "premium"
	decorateGroupMemberMeta(&options, individualTool)
	return toolutil.NewUpdateActionSpec(name, route, options)
}

// premiumMemberRemoveSpec is premiumMemberWriteSpec for a DELETE that takes
// something away from a member, which asks for confirmation.
func premiumMemberRemoveSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupMemberOptions(individualTool)
	options.Edition = "premium"
	decorateGroupMemberMeta(&options, individualTool)
	return toolutil.NewDeleteActionSpec(name, route, options)
}

// enterpriseBuildMemberWriteSpec builds an idempotent write over a member route
// GitLab mounts only in its Enterprise Edition and asks no license for, so it
// is served at every tier of that build and on no Community Edition instance
// ([toolutil.ActionSpec.EnterpriseBuildOnly]).
func enterpriseBuildMemberWriteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupMemberOptions(individualTool)
	options.EnterpriseBuildOnly = true
	decorateGroupMemberMeta(&options, individualTool)
	return toolutil.NewUpdateActionSpec(name, route, options)
}

// enterpriseBuildMemberConfirmedWriteSpec is enterpriseBuildMemberWriteSpec for
// an update that asks for confirmation. Only the destructive bit changes: the constructor,
// and with it the idempotency hint, stays the update's. group_member_approve_all
// takes it, because one call admits every membership awaiting approval in the
// top-level group's hierarchy, users nobody reviewed one by one, and each one
// takes a billable seat that reverting the membership does not give back.
func enterpriseBuildMemberConfirmedWriteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupMemberOptions(individualTool)
	options.EnterpriseBuildOnly = true
	options.Destructive = true
	decorateGroupMemberMeta(&options, individualTool)
	return toolutil.NewUpdateActionSpec(name, route, options)
}

// memberStateUpdateSpec is enterpriseBuildMemberConfirmedWriteSpec with state held to
// the two values ee/lib/ee/api/members.rb accepts. It asks for confirmation
// because state=awaiting runs Members::AwaitService, which holds every
// membership of the user in the top-level group's hierarchy and so takes the
// user's access to all of its subgroups and projects away in one call, the
// effect users.block and users.deactivate are destructive for.
func memberStateUpdateSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := groupMemberOptions(toolMemberStateUpdate)
	options.EnterpriseBuildOnly = true
	options.Destructive = true
	decorateGroupMemberMeta(&options, toolMemberStateUpdate)
	options.InputSchemaOverrides = append(options.InputSchemaOverrides, toolutil.SchemaEnumOverride("state", "awaiting", "active"))
	return toolutil.NewUpdateActionSpec(specMemberStateUpdate, toolutil.RouteAction(client, UpdateState), options)
}

// billableMemberReadSpec builds a read-only canonical spec for a
// billable-member action, on the build billableMemberOptions gates it to.
func billableMemberReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, billableMemberOptions(individualTool))
}

// billableMembersListSpec is billableMemberReadSpec plus the sort enum this one
// action needs.
//
// The billable members endpoint takes a combined field_direction token, and
// without the override toolutil.canonicalParamEnums injects the REST-wide
// [asc, desc] pair, which this endpoint accepts none of: the server would then
// refuse every value GitLab documents while advertising two it rejects. The
// sibling memberships action needs none, since its route declares no sort
// (issue 1670).
//
// GitLab API docs: https://docs.gitlab.com/api/members/#list-all-billable-members-of-a-group
func billableMembersListSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := billableMemberOptions(toolBillableMembers)
	options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		toolutil.SchemaPropertyOverride("sort", map[string]any{"enum": []any{
			"access_level_asc", "access_level_desc",
			"last_joined", "oldest_joined",
			"name_asc", "name_desc",
			"oldest_sign_in", "recent_sign_in",
			"last_activity_on_asc", "last_activity_on_desc",
		}}),
	}
	return toolutil.NewReadActionSpec(specBillableMembers, toolutil.RouteAction(client, ListBillableMembers), options)
}

// billableMemberDeleteSpec builds a destructive canonical spec for a
// billable-member action, on the build billableMemberOptions gates it to.
func billableMemberDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, billableMemberOptions(individualTool))
}

// billableMemberOptions returns the base options for a billable-member action,
// decorated with the action-specific discovery metadata from
// groupMemberActionMeta. GitLab documents the routes for Premium and Ultimate
// and checks no license on them: an Enterprise Edition instance without one
// answers them all, and only a Community Edition instance does not mount them
// ([toolutil.ActionSpec.EnterpriseBuildOnly]).
func billableMemberOptions(individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute groupmembers domain action.", Tags: []string{"group", "member", "billable"},
		RelatedActions:      []string{actionGroupGet, actionGroupMembers},
		OpenWorld:           true,
		EnterpriseBuildOnly: true,
		OwnerPackage:        "groupmembers",
		IndividualTool:      toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	decorateGroupMemberMeta(&options, individualTool)
	return options
}

func groupMemberReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupMemberOptions(individualTool)
	decorateGroupMemberMeta(&options, individualTool)
	return toolutil.NewReadActionSpec(name, route, options)
}

func groupMemberCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupMemberOptions(individualTool)
	decorateGroupMemberMeta(&options, individualTool)
	return toolutil.NewCreateActionSpec(name, route, options)
}

// groupMemberAddSpec is groupMemberCreateSpec plus the one constraint GitLab
// puts on who is added: user_id and username are each optional and at least
// one of them is required (at_least_one_of in lib/api/members.rb), which the
// anyOf says and a required list cannot.
func groupMemberAddSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := groupMemberOptions("gitlab_group_member_add")
	decorateGroupMemberMeta(&options, "gitlab_group_member_add")
	options.InputSchemaOverrides = append(options.InputSchemaOverrides, toolutil.SchemaAnyOfRequired("user_id", "username"))
	return members.WithWriteAnswerSchema(toolutil.NewCreateActionSpec(specMemberAdd, levelRoute(toolutil.RouteAction(client, AddMember), "gitlab_group_member_add"), options))
}

// groupMemberUpdateSpec builds the edit of a member, whose route answers with
// a [WriteOutput].
func groupMemberUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupMemberOptions(individualTool)
	decorateGroupMemberMeta(&options, individualTool)
	return members.WithWriteAnswerSchema(toolutil.NewUpdateActionSpec(name, route, options))
}

func groupMemberDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupMemberOptions(individualTool)
	decorateGroupMemberMeta(&options, individualTool)
	return toolutil.NewDeleteActionSpec(name, route, options)
}

func groupMemberOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute groupmembers domain action.", Tags: []string{"group", "member"},
		RelatedActions:       []string{actionGroupGet, actionGroupMembers},
		OpenWorld:            true,
		OwnerPackage:         "groupmembers",
		IndividualTool:       toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
		InputSchemaOverrides: groupAccessLevelOverrides(individualTool),
	}
}

// groupAccessLevelParams names the parameter each action grants a level of
// group membership with, which its schema holds to
// [toolutil.GroupAccessLevels] (issue 1280).
var groupAccessLevelParams = map[string]string{
	"gitlab_group_member_add":  "access_level",
	"gitlab_group_member_edit": "access_level",
	"gitlab_group_share":       "group_access",
}

// groupAccessLevelOverrides returns the override that publishes an action's
// group membership level as the levels a group grants, or none for an action
// that takes no level.
func groupAccessLevelOverrides(individualTool string) []toolutil.InputSchemaOverride {
	param, ok := groupAccessLevelParams[individualTool]
	if !ok {
		return nil
	}
	return []toolutil.InputSchemaOverride{toolutil.GroupAccessLevels.SchemaOverride(param)}
}

// levelRoute returns the route of an action that grants a level of group
// membership with what the levels a license pays for need
// ([toolutil.AccessLevelSet.LevelNeeds]).
func levelRoute(route toolutil.ActionRoute, individualTool string) toolutil.ActionRoute {
	return route.WithMemberNeeds(toolutil.GroupAccessLevels.LevelNeeds(groupAccessLevelParams[individualTool]))
}

// decorateGroupMemberMeta fills non-generic Usage, natural-language Aliases,
// canonical RelatedActions, ParameterGuidance, and the "Returns: … See also: …"
// individual-tool description for each group-member tool, replacing the generic
// placeholder metadata from groupMemberOptions (1:1 audit R-META).
func decorateGroupMemberMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	meta, ok := groupMemberActionMeta[individualTool]
	if !ok {
		return
	}
	applyGroupMemberMeta(options, individualTool, meta)
}

// applyGroupMemberMeta writes one entry over the generic options, leaving in
// place whatever the entry does not carry.
//
// It takes the entry rather than looking it up because that is the whole
// contract worth testing here: every entry of the table fills every field, so
// through [decorateGroupMemberMeta] the fallback each guard exists for can
// never be reached, and a partial entry is exactly what a new action starts
// out as.
func applyGroupMemberMeta(options *toolutil.ActionSpecOptions, individualTool string, meta groupMemberActionMetaEntry) {
	if meta.usage != "" {
		options.Usage = meta.usage
	}
	// Aliases and guidance are written unguarded, because an entry carrying
	// neither writes back what was already there: the base aliases are exactly
	// the tool name this prepends, and the base guidance is nil. Only usage,
	// related and description would be blanked by an empty entry, so only they
	// are guarded.
	options.Aliases = append([]string{individualTool}, meta.aliases...)
	if len(meta.related) > 0 {
		options.RelatedActions = append([]string(nil), meta.related...)
	}
	options.ParameterGuidance = meta.guidance
	if meta.description != "" {
		options.IndividualTool.Description = meta.description
	}
}

// groupMemberActionMetaEntry is the discovery metadata for one group-member
// action.
type groupMemberActionMetaEntry struct {
	usage       string
	aliases     []string
	related     []string
	guidance    map[string]toolutil.ParameterGuidance
	description string
}

// groupIDGuidance is the shared parameter guidance for the group_id argument
// that every group-member action accepts.
func groupIDGuidance() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "scope_group",
		ValueSource:      "Group ID or full namespace path that owns the membership.",
		ExampleBinding:   `params.group_id:"my-org/platform"`,
		CommonConfusions: []string{"Use the group here, not a project path or project member action. Project members use the project-member tools."},
	}
}

// userIDGuidance returns parameter guidance for the user_id argument with the
// supplied value-source description.
func userIDGuidance(valueSource string) toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "user_id",
		ValueSource:      valueSource,
		ExampleBinding:   "params.user_id:42",
		CommonConfusions: []string{"Use the numeric user ID, not the username. Resolve usernames with user.list first."},
	}
}

// accessLevelGuidance returns parameter guidance for the access_level argument.
func accessLevelGuidance() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "access_level",
		ValueSource:      groupAccessLevelChoices("Numeric role level for the membership: "),
		ExampleBinding:   "params.access_level:30",
		CommonConfusions: []string{"Use the numeric level, not the role name."},
	}
}

// groupAccessLevelChoices returns lead followed by the levels a group grants,
// as the parameter guidance offers them.
func groupAccessLevelChoices(lead string) string {
	return lead + toolutil.GroupAccessLevels.Choices() + "."
}

// shareGroupIDGuidance returns parameter guidance for the share_group_id
// argument used by the share/unshare actions.
func shareGroupIDGuidance(valueSource string) toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "share_group_id",
		ValueSource:      valueSource,
		ExampleBinding:   "params.share_group_id:100",
		CommonConfusions: []string{"share_group_id must be a numeric group ID, not a path, and is distinct from group_id (the group being shared)."},
	}
}

// The member_role_id guidance the add and edit actions share: a membership's
// custom role is Ultimate and matches its access_level.
const (
	memberRoleIDValueSource = "ID of a custom member role to assign (Ultimate). Its base access level must match access_level."
	memberRoleIDConfusion   = "member_role_id references a custom role definition, not access_level. Only Ultimate assigns one."
)

// memberRoleIDGuidance returns parameter guidance for the member_role_id
// argument the add, edit and share actions take. The access level the role
// must match and the tier that honors it differ between a membership and a
// share, so both sentences are the caller's.
func memberRoleIDGuidance(valueSource, confusion string) toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "member_role_id",
		ValueSource:      valueSource,
		ExampleBinding:   "params.member_role_id:7",
		CommonConfusions: []string{confusion},
	}
}

// groupMemberActionMeta maps each individual group-member tool to its discovery
// metadata.
var groupMemberActionMeta = map[string]groupMemberActionMetaEntry{
	"gitlab_group_member_get": {
		usage:   "Get one direct member of a group by group_id plus user_id. Use this when the prompt names a known user and group and you need that user's exact access level, expiry, or custom member role. Inherited members are not returned. Use group_member_get_inherited for those.",
		aliases: []string{"get group member", "show group member access", "check user role in group"},
		related: []string{actionGroupMembers, actionMemberGetInherited, actionMemberEdit},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": groupIDGuidance(),
			"user_id":  userIDGuidance("Numeric user ID of the direct group member to inspect."),
		},
		description: "Get a single direct member of a group by user ID. Returns: access level, custom member role, created_by, expiry, public email, SAML identity, and seat usage. See also: gitlab_group_members_list, gitlab_group_member_get_inherited, gitlab_group_member_edit.",
	},
	"gitlab_group_member_get_inherited": {
		usage:   "Get a member of a group including membership inherited from ancestor groups, by group_id plus user_id. Use this when a user may be a member via a parent group rather than a direct membership.",
		aliases: []string{"get inherited group member", "show inherited member access", "check inherited role"},
		related: []string{actionMemberGet, actionGroupMembers, actionMemberEdit},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": groupIDGuidance(),
			"user_id":  userIDGuidance("Numeric user ID of the member to inspect, including inherited memberships."),
		},
		description: "Get a single member of a group including inherited memberships from ancestor groups. Returns: effective access level, custom member role, created_by, expiry, public email, SAML identity, and seat usage. See also: gitlab_group_member_get, gitlab_group_members_list, gitlab_group_member_edit.",
	},
	"gitlab_group_member_add": {
		usage:   "Add a user as a direct member of a group with a chosen access level. Use this to grant a known user a role in a group. Supply user_id or username plus access_level, and optionally expires_at and, on Ultimate, member_role_id for a custom role. A " + members.WriteStatusPending + " status means an administrator has to approve the user first (Ultimate).",
		aliases: []string{"add group member", "add existing user to group", "grant group access"},
		related: []string{actionGroupMembers, actionMemberEdit, actionMemberGet},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id":       groupIDGuidance(),
			"user_id":        userIDGuidance("Numeric user ID to add as a member (alternative to username)."),
			"access_level":   accessLevelGuidance(),
			"member_role_id": memberRoleIDGuidance(memberRoleIDValueSource, memberRoleIDConfusion),
		},
		description: "Add a user as a direct member of a group. Returns: a status and the created membership with access level, custom member role, expiry, and seat usage, or " + members.WriteStatusPending + " and the users waiting when an administrator has to approve them. See also: gitlab_group_members_list, gitlab_group_member_edit, gitlab_group_member_get.",
	},
	"gitlab_group_member_edit": {
		usage:   "Edit a direct group member's access level, expiry, or custom member role by group_id plus user_id. Use this to promote, demote, change expiry, or reassign the custom role of an existing direct member. Inherited members cannot be edited here. A " + members.WriteStatusPending + " status means nothing changed yet: an administrator has to approve it first (Ultimate).",
		aliases: []string{"edit group member", "change group member access level", "update group role"},
		related: []string{actionGroupMembers, actionMemberGet, actionMemberRemove},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id":       groupIDGuidance(),
			"user_id":        userIDGuidance("Numeric user ID of the direct member to edit."),
			"access_level":   accessLevelGuidance(),
			"member_role_id": memberRoleIDGuidance(memberRoleIDValueSource, memberRoleIDConfusion),
		},
		description: "Edit a direct group member's access level, expiry, or custom member role. Returns: a status and the updated membership, or " + members.WriteStatusPending + " and the user waiting when an administrator has to approve it. See also: gitlab_group_members_list, gitlab_group_member_get, gitlab_group_member_remove.",
	},
	"gitlab_group_member_remove": {
		usage:   "Remove a direct member from a group by group_id plus user_id. Destructive: requires confirmation. Inherited members cannot be removed here. Remove them from the ancestor group where they were added directly.",
		aliases: []string{"remove group member", "revoke group access", "delete group member"},
		related: []string{actionGroupMembers, actionMemberGet, actionMemberEdit},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": groupIDGuidance(),
			"user_id":  userIDGuidance("Numeric user ID of the direct member to remove."),
		},
		description: "Remove a direct member from a group (destructive, requires confirmation). Returns: a delete confirmation. See also: gitlab_group_members_list, gitlab_group_member_get, gitlab_group_member_edit.",
	},
	"gitlab_group_share": {
		usage:   "Share a group with another group so its members gain access at a chosen group_access level. Use this for cross-group collaboration. Supply group_id (the group to share) and share_group_id (the recipient group), and optionally expires_at or member_role_id for a custom role (Ultimate). Group shares accept Guest through Owner, and Minimal access only on a top-level group with a Premium or Ultimate license.",
		aliases: []string{"share group with group", "grant group access to another group", "add group share"},
		related: []string{actionMemberUnshare, actionGroupGet, actionGroupMembers},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id":       groupIDGuidance(),
			"share_group_id": shareGroupIDGuidance("Numeric ID of the recipient group that should gain access."),
			"group_access": {
				SemanticRole:     "access_level",
				ValueSource:      groupAccessLevelChoices("Access level granted to the recipient group's members: "),
				ExampleBinding:   "params.group_access:30",
				CommonConfusions: []string{"60 (Admin) is not a share level and is rejected. With member_role_id, group_access must equal the custom role's base access level."},
			},
			"member_role_id": memberRoleIDGuidance(
				"ID of a custom member role the share grants (Ultimate). Its base access level must equal group_access.",
				"member_role_id references a custom role definition, not group_access. Without Ultimate custom roles GitLab records the share without it.",
			),
		},
		description: "Share a group with another group at a chosen access level, optionally granting a custom member role. Returns: the shared group's id, names, paths, visibility and web URL, and every group it is now shared with, the new share among them with its access level, expiry and custom role. See also: gitlab_group_unshare, gitlab_group_get, gitlab_group_members_list.",
	},
	"gitlab_group_unshare": {
		usage:   "Stop sharing a group with another group by group_id plus share_group_id. Destructive: requires confirmation. Use this to revoke a previously created group share.",
		aliases: []string{"unshare group", "revoke group share", "remove group share"},
		related: []string{actionMemberShare, actionGroupGet, actionGroupMembers},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id":       groupIDGuidance(),
			"share_group_id": shareGroupIDGuidance("Numeric ID of the group whose share should be revoked."),
		},
		description: "Revoke an existing group-to-group share (destructive, requires confirmation). Returns: a delete confirmation. See also: gitlab_group_share, gitlab_group_get, gitlab_group_members_list.",
	},
	"gitlab_list_billable_group_members": {
		usage:   "List the billable members of a group: the users who count toward the group's seat usage, including members inherited from subgroups and shared projects. Use this to audit license/seat consumption (GitLab Enterprise Edition). Filter with search and order with sort.",
		aliases: []string{"list billable group members", "show seats used in group", "audit billable members", "list licensed users in group"},
		related: []string{actionBillableMemberships, actionBillableMemberRemove, actionGroupMembers},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": groupIDGuidance(),
			"search": {
				SemanticRole:     "search_query",
				ValueSource:      "Substring of a member's name or username to filter the billable list.",
				ExampleBinding:   `params.search:"jane"`,
				CommonConfusions: []string{"search filters by name/username, not by email or user ID."},
			},
			"sort": {
				SemanticRole:     "sort_order",
				ValueSource:      "Sort key for the billable list (e.g. name_asc, last_activity_on_desc).",
				ExampleBinding:   `params.sort:"last_activity_on_desc"`,
				CommonConfusions: []string{"sort is a combined field_direction token, not a separate order_by/direction pair."},
			},
		},
		description: "List the billable members of a group (GitLab Enterprise Edition). Returns: each member's id, username, name, state, email, membership type, removable flag, is_last_owner, last activity, and last login, plus pagination. See also: gitlab_list_billable_member_memberships, gitlab_remove_billable_group_member, gitlab_group_members_list.",
	},
	"gitlab_list_billable_member_memberships": {
		usage:   "List the memberships through which a single billable member counts toward a group's seats: the source groups/projects and their access levels. Use this to understand why a user is billable before removing them (GitLab Enterprise Edition). Supply group_id plus the billable member's user_id.",
		aliases: []string{"list billable member memberships", "why is user billable", "show member seat sources", "list user memberships in group"},
		related: []string{actionBillableMembers, actionBillableMemberRemove, actionGroupMembers},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": groupIDGuidance(),
			"user_id":  userIDGuidance("Numeric user ID of the billable member whose memberships to list. From group.group_billable_members_list."),
		},
		description: "List the memberships of a billable group member (GitLab Enterprise Edition). Returns: each membership's source id, source full name, source members URL, access level (numeric + string), created/expiry dates, plus pagination. See also: gitlab_list_billable_group_members, gitlab_remove_billable_group_member, gitlab_group_members_list.",
	},
	"gitlab_remove_billable_group_member": {
		usage:   "Remove a billable member from a group to free a seat (GitLab Enterprise Edition). Destructive: requires confirmation. Only members whose 'removable' flag is true can be removed here. The last owner cannot be removed. Supply group_id plus the billable member's user_id.",
		aliases: []string{"remove billable group member", "free a group seat", "revoke billable member", "remove licensed user from group"},
		related: []string{actionBillableMembers, actionBillableMemberships, actionGroupMembers},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": groupIDGuidance(),
			"user_id":  userIDGuidance("Numeric user ID of the removable billable member. Check the 'removable' flag from group.group_billable_members_list first."),
		},
		description: "Remove a billable member from a group, freeing a seat (GitLab Enterprise Edition, destructive, requires confirmation). Returns: a removal confirmation. See also: gitlab_list_billable_group_members, gitlab_list_billable_member_memberships, gitlab_group_members_list.",
	},
	toolBillableMemberIndirect: {
		usage:   "List the memberships a billable member of a top-level group holds through a group invited to it or to one of its projects, the indirect seat sources (GitLab Enterprise Edition). group.group_billable_member_memberships_list lists the direct ones. Supply group_id plus the billable member's user_id.",
		aliases: []string{"list billable member indirect memberships", "seat through invited group", "indirect seat sources"},
		related: []string{actionBillableMemberships, actionBillableMembers, actionGroupMembers},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": groupIDGuidance(),
			"user_id":  userIDGuidance("Numeric user ID of the billable member. From group.group_billable_members_list."),
		},
		description: "List the indirect memberships of a billable group member, those held through an invited group (GitLab Enterprise Edition). Returns: each membership's source, access level, dates, plus pagination. See also: gitlab_list_billable_member_memberships, gitlab_list_billable_group_members.",
	},
	toolMemberOverrideSet: {
		usage:   "Let an LDAP-synced member's access level differ from the one LDAP group sync gives (Premium/Ultimate), by group_id plus user_id. GitLab refuses it for a member who is not LDAP-synced.",
		aliases: []string{"override ldap access level", "keep member access despite ldap sync", "set ldap override"},
		related: []string{actionMemberOverrideRemove, actionMemberEdit, actionMemberGet},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": groupIDGuidance(),
			"user_id":  userIDGuidance("Numeric user ID of the LDAP-synced member."),
		},
		description: "Set the LDAP access level override of a group member (Premium/Ultimate). Returns: the member with its access level and override flag. See also: gitlab_group_member_override_remove, gitlab_group_member_edit.",
	},
	toolMemberOverrideRemove: {
		usage:   "Return an LDAP-synced member's access level to the one LDAP group sync gives, removing the override (Premium/Ultimate), by group_id plus user_id. Destructive: requires confirmation, since the next sync may lower the member's access.",
		aliases: []string{"remove ldap override", "restore ldap access level", "clear member override"},
		related: []string{actionMemberOverrideSet, actionMemberGet},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": groupIDGuidance(),
			"user_id":  userIDGuidance("Numeric user ID of the LDAP-synced member."),
		},
		description: "Remove the LDAP access level override of a group member (Premium/Ultimate). Returns: the member with its access level and override flag. See also: gitlab_group_member_override_set, gitlab_group_member_get.",
	},
	toolMemberApprove: {
		usage:   "Approve one membership awaiting approval in a top-level group, which also activates the user's other memberships in its hierarchy (GitLab Enterprise Edition, Owner role). member_id is the id group.group_pending_member_list answers.",
		aliases: []string{"approve pending member", "activate awaiting member", "approve group member"},
		related: []string{actionPendingMembers, actionMemberApproveAll, actionMemberStateUpdate},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": groupIDGuidance(),
		},
		description: "Approve a group membership awaiting approval (GitLab Enterprise Edition). Returns: a confirmation naming the membership. See also: gitlab_group_pending_member_list, gitlab_group_member_approve_all.",
	},
	toolMemberApproveAll: {
		usage:   "Approve every membership awaiting approval in a top-level group and its hierarchy at once (GitLab Enterprise Edition, Owner role). Destructive: requires confirmation, since it admits users nobody reviewed one by one and each one approved takes a billable seat. To approve a single membership instead, use group.group_member_approve.",
		aliases: []string{"approve all pending members", "activate all awaiting members", "bulk approve group members", "approve every awaiting membership"},
		related: []string{actionPendingMembers, actionMemberApprove},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": groupIDGuidance(),
		},
		description: "Approve every pending membership of a top-level group (GitLab Enterprise Edition). Returns: a confirmation naming the group. See also: gitlab_group_pending_member_list, gitlab_group_member_approve.",
	},
	toolPendingMembers: {
		usage:   "List the members awaiting approval and the email invitations without an account of a top-level group and its hierarchy (GitLab Enterprise Edition, Owner role).",
		aliases: []string{"list pending members", "members awaiting approval", "show awaiting group members"},
		related: []string{actionMemberApprove, actionMemberApproveAll, actionMemberStateUpdate},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": groupIDGuidance(),
		},
		description: "List the pending members of a top-level group (GitLab Enterprise Edition). Returns: each membership's id, the user's name, username and web URL or the invited email, and the invited and approved flags, plus pagination. See also: gitlab_group_member_approve, gitlab_group_member_approve_all.",
	},
	toolMemberStateUpdate: {
		usage:   "Set every membership of a user in a top-level group's hierarchy to awaiting (held for approval, no seat) or active (GitLab Enterprise Edition, Owner role), by group_id, user_id and state. Destructive: requires confirmation, since awaiting takes the user's access to every group and project of the hierarchy away at once.",
		aliases: []string{"set member state", "put member awaiting", "activate member state", "deactivate group member seat"},
		related: []string{actionPendingMembers, actionMemberApprove, actionMemberGet},
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": groupIDGuidance(),
			"user_id":  userIDGuidance("Numeric user ID whose memberships change state."),
		},
		description: "Update the membership state of a user in a top-level group (GitLab Enterprise Edition). Returns: a confirmation naming the user and the state. See also: gitlab_group_pending_member_list, gitlab_group_member_approve.",
	},
}
