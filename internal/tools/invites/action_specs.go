// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package invites

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs referenced as RelatedActions across surfaces.
const (
	actionInviteProject     = "access.invite_project"
	actionInviteGroup       = "access.invite_group"
	actionInviteListProject = "access.invite_list_project"
	actionInviteListGroup   = "access.invite_list_group"

	actionInviteUpdateProject = "access.invite_update_project"
	actionInviteUpdateGroup   = "access.invite_update_group"
	actionInviteDeleteProject = "access.invite_delete_project"
	actionInviteDeleteGroup   = "access.invite_delete_group"

	actionMembersProject = "project.members"
	actionMembersGroup   = "group.members"
)

// ActionSpecs returns canonical specs for project and group invitation actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		inviteReadSpec("invite_list_project", toolutil.RouteAction(client, ListPendingProjectInvitations), "gitlab_project_invite_list_pending"),
		inviteReadSpec("invite_list_group", toolutil.RouteAction(client, ListPendingGroupInvitations), "gitlab_group_invite_list_pending"),
		inviteCreateSpec("invite_project", toolutil.RouteAction(client, ProjectInvites), "gitlab_project_invite", toolutil.ProjectAccessLevels),
		inviteCreateSpec("invite_group", toolutil.RouteAction(client, GroupInvites).WithMemberNeeds(toolutil.GroupAccessLevels.LevelNeeds("access_level")), "gitlab_group_invite", toolutil.GroupAccessLevels),
		inviteUpdateSpec("invite_update_project", toolutil.RouteAction(client, UpdateProjectInvitation), "gitlab_project_invite_update"),
		inviteUpdateSpec("invite_update_group", toolutil.RouteAction(client, UpdateGroupInvitation), "gitlab_group_invite_update"),
		inviteDeleteSpec("invite_delete_project", toolutil.DestructiveVoidAction(client, DeleteProjectInvitation), "gitlab_project_invite_delete"),
		inviteDeleteSpec("invite_delete_group", toolutil.DestructiveVoidAction(client, DeleteGroupInvitation), "gitlab_group_invite_delete"),
	}
}

// inviteUpdateSpec builds the update of a pending invitation, whose
// access_level is published as the levels the route takes, the same for a
// project and a group, and which names at least one thing to change: GitLab
// answers a body naming none with 400, so the handler refuses it before
// sending anything.
func inviteUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := inviteOptions(individualTool)
	decorateInviteMeta(&options, individualTool)
	options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		toolutil.InvitationUpdateAccessLevels.SchemaOverride("access_level"),
		toolutil.SchemaAnyOfRequired("access_level", "expires_at", "member_role_id"),
	}
	return toolutil.NewUpdateActionSpec(name, route, options)
}

// inviteDeleteSpec builds the deletion of a pending invitation, destructive
// because the invitation link already sent stops working and no call brings it
// back.
func inviteDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := inviteOptions(individualTool)
	decorateInviteMeta(&options, individualTool)
	return toolutil.NewDeleteActionSpec(name, route, options)
}

func inviteReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := inviteOptions(individualTool)
	decorateInviteMeta(&options, individualTool)
	return toolutil.NewReadActionSpec(name, route, options)
}

// inviteCreateSpec builds an invitation, whose email takes one address or
// several separated by commas (GitLab splits the value and checks each one),
// so it is published with none of the email format every other endpoint's
// email carries, which names a single address (issue 1272), and whose
// access_level is published as the levels the scope grants (issue 1280).
func inviteCreateSpec(name string, route toolutil.ActionRoute, individualTool string, levels toolutil.AccessLevelSet) toolutil.ActionSpec {
	options := inviteOptions(individualTool)
	decorateInviteMeta(&options, individualTool)
	options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		toolutil.SchemaNoFormatOverride("email"),
		levels.SchemaOverride("access_level"),
	}
	return toolutil.NewCreateActionSpec(name, route, options)
}

func inviteOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute invites domain action.", Tags: []string{"access", "invite"},
		OpenWorld:      true,
		OwnerPackage:   "invites",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
}

// decorateInviteMeta fills non-generic Usage, natural-language Aliases,
// canonical RelatedActions, ParameterGuidance, and the
// "Returns: … See also: …" individual-tool description for each invite
// action (1:1 audit R-META).
func decorateInviteMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	meta, ok := inviteActionMeta[individualTool]
	if !ok {
		return
	}
	options.Usage = meta.usage
	options.Aliases = append([]string(nil), meta.aliases...)
	options.RelatedActions = append([]string(nil), meta.related...)
	options.IndividualTool.Description = meta.description
	// Assigned unguarded: [inviteOptions] leaves ParameterGuidance nil, so an
	// entry carrying none writes back the value that was already there. The
	// guard that used to stand here could not change a result and no input
	// could reach its other side.
	options.ParameterGuidance = meta.guidance
}

// inviteActionMetaEntry is the discovery metadata for one invite action.
type inviteActionMetaEntry struct {
	usage       string
	aliases     []string
	related     []string
	description string
	guidance    map[string]toolutil.ParameterGuidance
}

// inviteGuidance builds the guidance map for an invite action: the
// scope-specific entry (project_id or group_id) plus the email, user_id,
// access_level, and expires_at entries that are identical for the project
// and group invite surfaces but for the levels the scope grants.
func inviteGuidance(scopeParam string, scope toolutil.ParameterGuidance, levels toolutil.AccessLevelSet) map[string]toolutil.ParameterGuidance {
	return map[string]toolutil.ParameterGuidance{
		scopeParam: scope,
		"email": {
			SemanticRole:     "invite_email",
			ValueSource:      "Email address of the person to invite when they may not have an account yet, or several addresses separated by commas to invite each of them.",
			ExampleBinding:   `params.email:"newhire@example.com"`,
			CommonConfusions: []string{"Provide either email or user_id. Supply email for people who are not yet GitLab users."},
		},
		"user_id": {
			SemanticRole:     "user_id",
			ValueSource:      "Numeric user ID when inviting an existing GitLab user.",
			ExampleBinding:   "params.user_id:42",
			CommonConfusions: []string{"Use user_id for existing accounts and email otherwise. Do not pass a username here."},
		},
		"access_level": {
			SemanticRole:     "access_level",
			ValueSource:      "Role to grant: " + levels.Choices() + ".",
			ExampleBinding:   "params.access_level:30",
			CommonConfusions: []string{"Pass the numeric access level, not a role name like 'developer'."},
		},
		"expires_at": {
			SemanticRole:     "calendar_date",
			ValueSource:      "Date the invitation should expire, when the user requests one.",
			ExampleBinding:   `params.expires_at:"2026-12-31"`,
			CommonConfusions: []string{"Use YYYY-MM-DD date only. This invitation field is not an RFC3339 timestamp."},
		},
		"invite_source": {
			ValueSource:      "Name of the flow that started the invitation, recorded by GitLab for attribution.",
			ExampleBinding:   `params.invite_source:"mcp-server"`,
			CommonConfusions: []string{"This labels where the invitation came from. It does not change who is invited or what they get."},
		},
		"member_role_id": {
			SemanticRole:     "member_role_id",
			ValueSource:      "Numeric ID of a custom role to assign instead of relying on access_level alone.",
			ExampleBinding:   "params.member_role_id:12",
			CommonConfusions: []string{"Ultimate only, and the role's base access level still has to match access_level."},
		},
	}
}

// inviteActionMeta maps each individual invite tool to its discovery metadata.
var inviteActionMeta = map[string]inviteActionMetaEntry{
	"gitlab_project_invite": {
		usage:       "Invite a user to a project by email address or user_id with a chosen access_level. Use when adding someone who is not yet a project member, including external users invited by email. For users who already have an account prefer project.member_add.",
		aliases:     []string{"invite user to project", "add user to project by email", "send project invitation"},
		related:     []string{actionInviteListProject, "project.member_add", "access.request_project", actionMembersProject},
		description: "Invite a user to a project by email or user ID with an access level. Returns: an invitation result with status, per-email messages, and any users queued for administrator approval. See also: gitlab_project_invite_list_pending, gitlab_project_member_add, gitlab_access_request_request_project.",
		guidance: inviteGuidance("project_id", toolutil.ParameterGuidance{
			SemanticRole:     "scope_project",
			ValueSource:      "Project ID or full namespace path the user is being invited to.",
			ExampleBinding:   `params.project_id:"group/project"`,
			CommonConfusions: []string{"Use the target project here. Use group_id only with access.invite_group."},
		}, toolutil.ProjectAccessLevels),
	},
	"gitlab_group_invite": {
		usage:       "Invite a user to a group by email address or user_id with a chosen access_level. Use when adding someone who is not yet a group member, including external users invited by email. For users who already have an account prefer group.group_member_add.",
		aliases:     []string{"invite user to group", "add user to group by email", "send group invitation"},
		related:     []string{actionInviteListGroup, "group.group_member_add", "access.request_group", actionMembersGroup},
		description: "Invite a user to a group by email or user ID with an access level. Returns: an invitation result with status, per-email messages, and any users queued for administrator approval. See also: gitlab_group_invite_list_pending, gitlab_group_member_add, gitlab_access_request_request_group.",
		guidance: inviteGuidance("group_id", toolutil.ParameterGuidance{
			SemanticRole:     "scope_group",
			ValueSource:      "Group ID or full group path the user is being invited to.",
			ExampleBinding:   `params.group_id:"platform/backend"`,
			CommonConfusions: []string{"Use group_id for the group scope. Use project_id only with access.invite_project."},
		}, toolutil.GroupAccessLevels),
	},
	"gitlab_project_invite_list_pending": {
		usage:       "List the pending (not yet accepted) invitations for a project. Use to audit outstanding email invitations before resending or revoking them. This lists invitations, not current members.",
		aliases:     []string{"list pending project invitations", "show outstanding project invites", "pending project invitations"},
		related:     []string{actionInviteProject, actionInviteUpdateProject, actionInviteDeleteProject, actionMembersProject, "access.request_list_project"},
		description: "List a project's pending invitations. Returns: pending invitations with invite email, access level, creator, creation and expiry dates, plus pagination metadata. See also: gitlab_project_invite, gitlab_project_members_list.",
		guidance: map[string]toolutil.ParameterGuidance{
			"project_id": {
				SemanticRole:     "scope_project",
				ValueSource:      "Project ID or full namespace path whose pending invitations should be listed.",
				ExampleBinding:   `params.project_id:"group/project"`,
				CommonConfusions: []string{"Lists pending invitations, not accepted members. Use project.members for current members."},
			},
			"query": {
				ValueSource:      "Exact email address the invitation was sent to.",
				ExampleBinding:   `params.query:"newhire@example.com"`,
				CommonConfusions: []string{"A name or part of an address finds nothing. query filters within this project's pending invitations and does not replace project_id."},
			},
		},
	},
	"gitlab_group_invite_list_pending": {
		usage:       "List the pending (not yet accepted) invitations for a group. Use to audit outstanding email invitations before resending or revoking them. This lists invitations, not current members.",
		aliases:     []string{"list pending group invitations", "show outstanding group invites", "pending group invitations"},
		related:     []string{actionInviteGroup, actionInviteUpdateGroup, actionInviteDeleteGroup, actionMembersGroup, "access.request_list_group"},
		description: "List a group's pending invitations. Returns: pending invitations with invite email, access level, creator, creation and expiry dates, plus pagination metadata. See also: gitlab_group_invite, gitlab_group_members_list.",
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": {
				SemanticRole:     "scope_group",
				ValueSource:      "Group ID or full group path whose pending invitations should be listed.",
				ExampleBinding:   `params.group_id:"platform/backend"`,
				CommonConfusions: []string{"Lists pending invitations, not accepted members. Use group.members for current members."},
			},
			"query": {
				ValueSource:      "Exact email address the invitation was sent to.",
				ExampleBinding:   `params.query:"newhire@example.com"`,
				CommonConfusions: []string{"A name or part of an address finds nothing. query filters within this group's pending invitations and does not replace group_id."},
			},
		},
	},
	"gitlab_project_invite_update": {
		usage:       "Change the access_level, expires_at or member_role_id of a pending (not yet accepted) invitation to a project, found by the email it was sent to. Provide at least one of the three. Use access.invite_list_project to find the address. An accepted invitation is a membership, changed with project.member_edit.",
		aliases:     []string{"update project invitation", "change pending project invitation access level", "extend project invitation expiry"},
		related:     []string{actionInviteListProject, actionInviteDeleteProject, actionInviteProject, "project.member_edit"},
		description: "Update a pending invitation to a project: its access level, expiry date or custom role. Returns: the invitation with invite email, access level, creator, creation and expiry dates. See also: gitlab_project_invite_list_pending, gitlab_project_invite_delete, gitlab_project_invite.",
		guidance:    invitationChangeGuidance("project_id", projectInvitationScopeGuidance("Project ID or full namespace path the pending invitation is to.")),
	},
	"gitlab_group_invite_update": {
		usage:       "Change the access_level, expires_at or member_role_id of a pending (not yet accepted) invitation to a group, found by the email it was sent to. Provide at least one of the three. Use access.invite_list_group to find the address. An accepted invitation is a membership, changed with group.group_member_edit.",
		aliases:     []string{"update group invitation", "change pending group invitation access level", "extend group invitation expiry"},
		related:     []string{actionInviteListGroup, actionInviteDeleteGroup, actionInviteGroup, "group.group_member_edit"},
		description: "Update a pending invitation to a group: its access level, expiry date or custom role. Returns: the invitation with invite email, access level, creator, creation and expiry dates. See also: gitlab_group_invite_list_pending, gitlab_group_invite_delete, gitlab_group_invite.",
		guidance:    invitationChangeGuidance("group_id", groupInvitationScopeGuidance("Group ID or full group path the pending invitation is to.")),
	},
	"gitlab_project_invite_delete": {
		usage:       "Delete a pending (not yet accepted) invitation to a project, found by the email it was sent to, so the link already sent stops working. Destructive: confirm with the user first. An accepted invitation is a membership, removed with project.member_delete.",
		aliases:     []string{"delete project invitation", "revoke pending project invitation", "cancel project invite"},
		related:     []string{actionInviteListProject, actionInviteUpdateProject, actionInviteProject, "project.member_delete"},
		description: "Delete a pending invitation to a project by the email it was sent to. Requires confirmation. Returns: a success confirmation. See also: gitlab_project_invite_list_pending, gitlab_project_invite_update.",
		guidance: map[string]toolutil.ParameterGuidance{
			"project_id": projectInvitationScopeGuidance("Project ID or full namespace path the pending invitation is to."),
			"email":      invitationEmailGuidance,
		},
	},
	"gitlab_group_invite_delete": {
		usage:       "Delete a pending (not yet accepted) invitation to a group, found by the email it was sent to, so the link already sent stops working. Destructive: confirm with the user first. An accepted invitation is a membership, removed with group.group_member_remove.",
		aliases:     []string{"delete group invitation", "revoke pending group invitation", "cancel group invite"},
		related:     []string{actionInviteListGroup, actionInviteUpdateGroup, actionInviteGroup, "group.group_member_remove"},
		description: "Delete a pending invitation to a group by the email it was sent to. Requires confirmation. Returns: a success confirmation. See also: gitlab_group_invite_list_pending, gitlab_group_invite_update.",
		guidance: map[string]toolutil.ParameterGuidance{
			"group_id": groupInvitationScopeGuidance("Group ID or full group path the pending invitation is to."),
			"email":    invitationEmailGuidance,
		},
	},
}

// invitationEmailGuidance is the email of the update and the delete of a
// pending invitation, which name one invitation by the address it was sent to.
var invitationEmailGuidance = toolutil.ParameterGuidance{
	SemanticRole:     "invite_email",
	ValueSource:      "The exact address the pending invitation was sent to, as the pending invitations listing shows it under invite_email.",
	ExampleBinding:   `params.email:"newhire@example.com"`,
	CommonConfusions: []string{"One address only, not a comma-separated list. GitLab answers 404 for an invitation that was already accepted or deleted."},
}

// projectInvitationScopeGuidance and groupInvitationScopeGuidance are the
// scope of a write to one pending invitation.
func projectInvitationScopeGuidance(valueSource string) toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "scope_project",
		ValueSource:      valueSource,
		ExampleBinding:   `params.project_id:"group/project"`,
		CommonConfusions: []string{"Use the project the invitation was sent for. Use group_id only with the group variant."},
	}
}

func groupInvitationScopeGuidance(valueSource string) toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "scope_group",
		ValueSource:      valueSource,
		ExampleBinding:   `params.group_id:"platform/backend"`,
		CommonConfusions: []string{"Use the group the invitation was sent for. Use project_id only with the project variant."},
	}
}

// invitationChangeGuidance builds the guidance of an invitation update: the
// scope, the address and the three fields it can change.
func invitationChangeGuidance(scopeParam string, scope toolutil.ParameterGuidance) map[string]toolutil.ParameterGuidance {
	return map[string]toolutil.ParameterGuidance{
		scopeParam: scope,
		"email":    invitationEmailGuidance,
		"access_level": {
			SemanticRole:     "access_level",
			ValueSource:      "New role the invitation grants once accepted: " + toolutil.InvitationUpdateAccessLevels.Choices() + ".",
			ExampleBinding:   "params.access_level:40",
			CommonConfusions: []string{"Pass the numeric access level, not a role name. Leave it out to keep the current level."},
		},
		"expires_at": {
			SemanticRole:     "calendar_date",
			ValueSource:      "New date the membership the invitation grants expires, or an empty string to remove the expiry.",
			ExampleBinding:   `params.expires_at:"2026-12-31"`,
			CommonConfusions: []string{"Use YYYY-MM-DD. Leaving it out keeps the current expiry, and an empty string removes it."},
		},
		"member_role_id": {
			SemanticRole:     "member_role_id",
			ValueSource:      "Numeric ID of a custom role the invited user gets instead of relying on access_level alone.",
			ExampleBinding:   "params.member_role_id:12",
			CommonConfusions: []string{"Ultimate only, and the role's base access level has to match the invitation's access level."},
		},
	}
}
