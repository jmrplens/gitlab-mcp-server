// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package users

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/events"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/tokengrantdata"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// formatDateTime is the JSON Schema format of an input that takes a time.
const formatDateTime = "date-time"

const (
	actionUserGet              = "user.get"
	actionUserModify           = "user.modify"
	actionUserCurrent          = "user.current"
	actionUserList             = "user.list"
	actionUserBlock            = "user.block"
	actionUserCurrentStatus    = "user.current_user_status"
	actionUserUnblock          = "user.unblock"
	actionUserSSHKeys          = "user.ssh_keys"
	actionUserSSHKeysForUser   = "user.ssh_keys_for_user"
	actionUserGetSSHKey        = "user.get_ssh_key"
	actionUserGetSSHKeyForUser = "user.get_ssh_key_for_user"
	actionUserDelete           = "user.delete"
	actionUserDeleteSSHKey     = "user.delete_ssh_key"
	actionUserDelSSHKeyForUser = "user.delete_ssh_key_for_user"
	actionUserAssociations     = "user.associations_count"
	actionUserAddSSHKey        = "user.add_ssh_key"
	actionUserAddSSHKeyForUser = "user.add_ssh_key_for_user"
	roleMe                     = "me"
	toolUserCurrent            = "gitlab_user_current"
)

// ActionSpecs returns canonical specs for user account, status, SSH key, and
// misc actions, including the Free-tier instance service-account specs. It
// returns every spec whatever the instance's tier: the catalog tier filter
// gates them by each spec's Edition.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	specs := []toolutil.ActionSpec{
		// gitlab_user_current — return the authenticated user profile for the current token.
		userReadSpec("current", toolutil.RouteAction(client, Current), toolUserCurrent),
		// gitlab_user_current (alias for "me") — same as gitlab_user_current, registered under a friendlier name.
		userReadSpec(roleMe, toolutil.RouteAction(client, Current), toolUserCurrent),
		// gitlab_list_users — list users visible to the authenticated caller with optional filters.
		userReadSpec("list", toolutil.RouteAction(client, List), "gitlab_list_users"),
		// gitlab_get_user — fetch a single user by numeric ID (returns a structured not-found result on 404).
		userReadSpec("get", userGetRoute(client), "gitlab_get_user"),
		// gitlab_get_user_status: fetch a user's status (emoji, message, availability), by ID or username.
		userReadSpec("get_status", toolutil.RouteAction(client, GetStatus), "gitlab_get_user_status"),
		// gitlab_set_user_status — update the current user's status.
		userUpdateSpec("set_status", toolutil.RouteAction(client, SetStatus), "gitlab_set_user_status"),
		// gitlab_list_ssh_keys — list the current user's SSH keys.
		userReadSpec("ssh_keys", toolutil.RouteAction(client, ListSSHKeys), "gitlab_list_ssh_keys"),
		// gitlab_list_emails — list the current user's email addresses.
		userReadSpec("emails", toolutil.RouteAction(client, ListEmails), "gitlab_list_emails"),
		// gitlab_list_user_contribution_events: list a user's recent contribution events, by ID or username.
		userReadSpec("contribution_events", toolutil.RouteAction(client, ListContributionEvents), "gitlab_list_user_contribution_events"),
		// gitlab_get_user_associations_count — return the user's count of groups/projects owned.
		userReadSpec("associations_count", toolutil.RouteAction(client, GetAssociationsCount), "gitlab_get_user_associations_count"),
		// gitlab_block_user: block a user from signing in (destructive, reversible via unblock).
		userDeleteSpec("block", toolutil.DestructiveAction(client, BlockUser), "gitlab_block_user"),
		// gitlab_unblock_user — unblock a previously blocked user.
		userUpdateSpec("unblock", toolutil.RouteAction(client, UnblockUser), "gitlab_unblock_user"),
		// gitlab_ban_user: ban a user from a top-level group (destructive, reversible via unban).
		userDeleteSpec("ban", toolutil.DestructiveAction(client, BanUser), "gitlab_ban_user"),
		// gitlab_unban_user — unban a previously banned user.
		userUpdateSpec("unban", toolutil.RouteAction(client, UnbanUser), "gitlab_unban_user"),
		// gitlab_activate_user — activate a deactivated user account (admin-only).
		userUpdateSpec("activate", toolutil.RouteAction(client, ActivateUser), "gitlab_activate_user"),
		// gitlab_deactivate_user: deactivate an active user (destructive, reversible via activate).
		userDeleteSpec("deactivate", toolutil.DestructiveAction(client, DeactivateUser), "gitlab_deactivate_user"),
		// gitlab_approve_user — approve a pending sign-up.
		userUpdateSpec("approve", toolutil.RouteAction(client, ApproveUser), "gitlab_approve_user"),
		// gitlab_reject_user — reject a pending sign-up (destructive).
		userDeleteSpec("reject", toolutil.DestructiveAction(client, RejectUser), "gitlab_reject_user"),
		// gitlab_disable_two_factor: disable 2FA for a user (destructive, reversible only by the user enrolling again).
		userDeleteSpec("disable_two_factor", toolutil.DestructiveAction(client, DisableTwoFactor), "gitlab_disable_two_factor"),
		// gitlab_create_user — provision a new user account (admin-only).
		userCreateSpec("create", toolutil.RouteAction(client, Create), "gitlab_create_user"),
		// gitlab_modify_user — update an existing user's profile fields.
		userUpdateSpec("modify", toolutil.RouteAction(client, Modify), "gitlab_modify_user"),
		// gitlab_delete_user — delete a user account (destructive, admin-only).
		// The refusal of an unconfirmed hard delete names what it destroys.
		userDeleteSpec("delete", toolutil.DestructiveAction(client, Delete).
			WithDestructiveEffect(toolutil.DestructiveEffectOf(hardDeleteEffect)), "gitlab_delete_user"),
		// gitlab_list_ssh_keys_for_user: list SSH keys for a specific user, by ID or username.
		userReadSpec("ssh_keys_for_user", toolutil.RouteAction(client, ListSSHKeysForUser), "gitlab_list_ssh_keys_for_user"),
		// gitlab_get_ssh_key — fetch the current user's SSH key by ID.
		userReadSpec("get_ssh_key", toolutil.RouteAction(client, GetSSHKey), "gitlab_get_ssh_key"),
		// gitlab_get_ssh_key_for_user — fetch an SSH key for a specific user.
		userReadSpec("get_ssh_key_for_user", toolutil.RouteAction(client, GetSSHKeyForUser), "gitlab_get_ssh_key_for_user"),
		// gitlab_add_ssh_key — add an SSH key to the current user's account.
		userKeyAddSpec("add_ssh_key", toolutil.RouteAction(client, AddSSHKey), "gitlab_add_ssh_key"),
		// gitlab_add_ssh_key_for_user — add an SSH key to a specific user (admin-only).
		userKeyAddSpec("add_ssh_key_for_user", toolutil.RouteAction(client, AddSSHKeyForUser), "gitlab_add_ssh_key_for_user"),
		// gitlab_delete_ssh_key — delete the current user's SSH key (destructive).
		userDeleteSpec("delete_ssh_key", toolutil.DestructiveAction(client, DeleteSSHKey), "gitlab_delete_ssh_key"),
		// gitlab_delete_ssh_key_for_user — delete an SSH key for a specific user (admin-only).
		userDeleteSpec("delete_ssh_key_for_user", toolutil.DestructiveAction(client, DeleteSSHKeyForUser), "gitlab_delete_ssh_key_for_user"),
		// gitlab_current_user_status — fetch the authenticated user's status.
		userReadSpec("current_user_status", toolutil.RouteAction(client, CurrentUserStatus), "gitlab_current_user_status"),
		// gitlab_get_user_activities — list the authenticated user's recent activities.
		userReadSpec("activities", toolutil.RouteAction(client, GetUserActivities), "gitlab_get_user_activities"),
		// gitlab_get_user_memberships — list the authenticated user's group memberships.
		userReadSpec("memberships", toolutil.RouteAction(client, GetUserMemberships), "gitlab_get_user_memberships"),
		// gitlab_create_user_runner — register a runner scoped to the current user.
		userCreateSpec("create_runner", toolutil.RouteAction(client, CreateUserRunner), "gitlab_create_user_runner"),
		// gitlab_delete_user_identity — delete an external authentication identity (destructive).
		userDeleteSpec("delete_identity", toolutil.DestructiveAction(client, DeleteUserIdentity), "gitlab_delete_user_identity"),
		// gitlab_create_current_user_pat — create a personal access token for the authenticated user.
		userCreateSpec("create_current_user_pat", toolutil.RouteAction(client, CreateCurrentUserPAT), "gitlab_create_current_user_pat"),
		// gitlab_upload_user_avatar — set the current authenticated user's avatar image (non-destructive replace).
		userUpdateSpec("upload_avatar", toolutil.RouteAction(client, UploadCurrentUserAvatar), "gitlab_upload_user_avatar"),
		// Instance-level service accounts are Free tier (admin-only) per
		// doc/api/service_accounts.md (page tier = Free, Premium, Ultimate; the
		// Instance section adds an admin requirement, not a licensing tier).
		userCreateSpec("create_service_account", toolutil.RouteAction(client, CreateServiceAccount), "gitlab_create_service_account"),
		userReadSpec("list_service_accounts", toolutil.RouteAction(client, ListServiceAccounts), "gitlab_list_service_accounts"),
		userUpdateSpec("update_service_account", toolutil.RouteAction(client, UpdateInstanceServiceAccount), "gitlab_update_instance_service_account"),
	}
	return append(specs, accountActionSpecs(client)...)
}

// userGetRoute wraps the canonical Get route to return a structured not-found output
// when GitLab responds with HTTP 404, mirroring the branches package behavior.
func userGetRoute(client *gitlabclient.Client) toolutil.ActionRoute {
	return toolutil.RouteAction(client, Get).WrapNotFound(func(params map[string]any) any {
		return userNotFoundOutput{Identifier: "ID " + toolutil.ParamText(params["user_id"])}
	})
}

// userReadSpec builds the canonical read-only spec for a user tool.
func userReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, userOptionsForAction(name, individualTool))
}

// userCreateSpec builds the canonical create spec for a user tool.
func userCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, userOptionsForAction(name, individualTool))
}

// userKeyAddSpec is a create that asks for confirmation. An SSH key added to
// an account lets whoever holds its private half read and write over Git
// everything the user can, from then on, and the key is a parameter a model
// can take from text the user never read. That is a credential handed to a
// party the call names, which the catalog classifies as it does the push
// mirror that hands a repository to a host. Deleting the key ends the access
// and recalls nothing that was cloned or pushed. Only the destructive bit is
// added to the create.
func userKeyAddSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := userOptionsForAction(name, individualTool)
	options.Destructive = true
	return toolutil.NewCreateActionSpec(name, route, options)
}

// userUpdateSpec builds the canonical update spec for a user tool.
func userUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, userOptionsForAction(name, individualTool))
}

// userDeleteSpec builds the canonical destructive delete spec for a user tool.
func userDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, userOptionsForAction(name, individualTool))
}

// userToolMeta carries the discovery metadata (R-META) for a user individual
// tool whose only customization is purpose-specific text. Tools needing richer
// metadata (parameter guidance, conditional aliases) stay in the switch.
type userToolMeta struct {
	usage          string
	aliases        []string
	relatedActions []string
	description    string
}

// userToolMetadata maps individual tool names to their discovery metadata.
// Every entry supplies a purpose-specific Usage, natural-language aliases,
// RelatedActions cross-links, and a "Returns: … See also: …" description so the
// metadata-completeness audit (R-META) reports no gaps for the users package.
var userToolMetadata = map[string]userToolMeta{
	"gitlab_get_user_status": {
		usage:          "Get a user's status (emoji, message, availability, clear-at time) by user_id, the user's ID or username. Use when the prompt asks whether someone is busy or what their status message says.",
		aliases:        []string{"get user status", "show user availability", "user status"},
		relatedActions: []string{actionUserGet, actionUserCurrentStatus, "user.set_status"},
		description:    "Get a user's status by ID or username. Returns: emoji, message, availability, and clear-status time. See also: gitlab_current_user_status, gitlab_set_user_status, gitlab_get_user.",
	},
	"gitlab_set_user_status": {
		usage:          "Set the authenticated user's status with emoji, message, availability, and an optional auto-clear duration. Use when the prompt asks to update your own status.",
		aliases:        []string{"set my status", "update user status", "change status"},
		relatedActions: []string{actionUserCurrentStatus, "user.get_status"},
		description:    "Set the current user's status. Returns: the updated emoji, message, availability, and clear-status time. See also: gitlab_current_user_status, gitlab_get_user_status.",
	},
	"gitlab_current_user_status": {
		usage:          "Get the authenticated user's own status (emoji, message, availability). Use when the prompt asks about the caller's current status.",
		aliases:        []string{"my status", "current user status", "show my status"},
		relatedActions: []string{actionUserCurrent, "user.set_status", "user.get_status"},
		description:    "Get the current user's status. Returns: emoji, message, availability, and clear-status time. See also: gitlab_set_user_status, gitlab_get_user_status, gitlab_user_current.",
	},
	"gitlab_list_ssh_keys": {
		usage:          "List the authenticated user's SSH keys with pagination. Use when the prompt asks which SSH keys are on the current account.",
		aliases:        []string{"list my ssh keys", "list ssh keys", "show ssh keys"},
		relatedActions: []string{actionUserGetSSHKey, actionUserAddSSHKey, actionUserDeleteSSHKey},
		description:    "List the current user's SSH keys. Returns: key summaries with ID, title, fingerprint, usage type, and expiry. See also: gitlab_get_ssh_key, gitlab_add_ssh_key, gitlab_delete_ssh_key.",
	},
	"gitlab_get_ssh_key": {
		usage:          "Get one of the authenticated user's SSH keys by key_id. Use when the prompt references a specific key and needs its details.",
		aliases:        []string{"get ssh key", "show ssh key", "lookup ssh key"},
		relatedActions: []string{actionUserSSHKeys, actionUserAddSSHKey, actionUserDeleteSSHKey},
		description:    "Get one of the current user's SSH keys by ID. Returns: key ID, title, public key, usage type, and expiry. See also: gitlab_list_ssh_keys, gitlab_add_ssh_key, gitlab_delete_ssh_key.",
	},
	"gitlab_add_ssh_key": {
		usage:          "Add an SSH public key to the authenticated user's account with a title and optional expiry and usage type. Use when the prompt asks to register a new key. Destructive: whoever holds the key's private half can read and write over Git as the user from then on, and deleting the key recalls nothing, so confirm with the user first.",
		aliases:        []string{"add ssh key", "create ssh key", "register ssh key"},
		relatedActions: []string{actionUserSSHKeys, actionUserGetSSHKey, actionUserDeleteSSHKey},
		description:    "Add an SSH key to the current user. Requires confirmation. Returns: created key ID, title, usage type, and expiry. See also: gitlab_list_ssh_keys, gitlab_get_ssh_key, gitlab_delete_ssh_key.",
	},
	"gitlab_delete_ssh_key": {
		usage:          "Delete one of the authenticated user's SSH keys by key_id. Use when the prompt asks to remove a key from the current account.",
		aliases:        []string{"delete ssh key", "remove ssh key", "revoke ssh key"},
		relatedActions: []string{actionUserSSHKeys, actionUserGetSSHKey, actionUserAddSSHKey},
		description:    "Delete one of the current user's SSH keys. Returns: confirmation with the deleted key ID. See also: gitlab_list_ssh_keys, gitlab_get_ssh_key, gitlab_add_ssh_key.",
	},
	"gitlab_list_ssh_keys_for_user": {
		usage:          "List SSH keys belonging to a specific user by user_id, the user's ID or username, with pagination. Use when the prompt asks which keys another user has registered.",
		aliases:        []string{"list ssh keys for user", "user ssh keys", "show another user's keys"},
		relatedActions: []string{actionUserGetSSHKeyForUser, actionUserAddSSHKeyForUser, actionUserDelSSHKeyForUser},
		description:    "List a specific user's SSH keys by ID or username. Returns: key summaries with ID, title, fingerprint, usage type, and expiry. See also: gitlab_get_ssh_key_for_user, gitlab_add_ssh_key_for_user, gitlab_delete_ssh_key_for_user.",
	},
	"gitlab_get_ssh_key_for_user": {
		usage:          "Get a specific SSH key for a specific user by user_id and key_id. Use when the prompt references one of another user's keys.",
		aliases:        []string{"get ssh key for user", "show user's ssh key", "lookup user ssh key"},
		relatedActions: []string{actionUserSSHKeysForUser, actionUserAddSSHKeyForUser, actionUserDelSSHKeyForUser},
		description:    "Get a specific user's SSH key by ID. Returns: key ID, title, public key, usage type, and expiry. See also: gitlab_list_ssh_keys_for_user, gitlab_add_ssh_key_for_user, gitlab_delete_ssh_key_for_user.",
	},
	"gitlab_add_ssh_key_for_user": {
		usage:          "Add an SSH public key to a specific user's account (admin only) with title and optional expiry. Use when the prompt asks to register a key on behalf of another user. Destructive: whoever holds the key's private half can read and write over Git as that user from then on, and deleting the key recalls nothing, so confirm with the user first.",
		aliases:        []string{"add ssh key for user", "create ssh key for user", "register user ssh key"},
		relatedActions: []string{actionUserSSHKeysForUser, actionUserGetSSHKeyForUser, actionUserDelSSHKeyForUser},
		description:    "Add an SSH key to a specific user. Requires confirmation. Returns: created key ID, title, usage type, and expiry. Requires admin token. See also: gitlab_list_ssh_keys_for_user, gitlab_get_ssh_key_for_user, gitlab_delete_ssh_key_for_user.",
	},
	"gitlab_delete_ssh_key_for_user": {
		usage:          "Delete a specific SSH key from a specific user's account (admin only) by user_id and key_id. Use when the prompt asks to remove another user's key.",
		aliases:        []string{"delete ssh key for user", "remove user ssh key", "revoke user ssh key"},
		relatedActions: []string{actionUserSSHKeysForUser, actionUserGetSSHKeyForUser, actionUserAddSSHKeyForUser},
		description:    "Delete a specific user's SSH key. Returns: confirmation with the deleted key ID. Requires admin token. See also: gitlab_list_ssh_keys_for_user, gitlab_get_ssh_key_for_user, gitlab_add_ssh_key_for_user.",
	},
	"gitlab_list_emails": {
		usage:          "List the authenticated user's registered email addresses, one page at a time with page and per_page. Use when the prompt asks which emails are on the current account.",
		aliases:        []string{"list emails", "list my emails", "show email addresses"},
		relatedActions: []string{actionUserCurrent, actionUserModify},
		description:    "List the current user's email addresses. Returns: email entries with ID, address, and confirmation time, with pagination metadata. See also: gitlab_user_current, gitlab_modify_user.",
	},
	"gitlab_list_user_contribution_events": {
		usage:          "List a user's recent contribution events (pushes, comments, merges) by user_id, the user's ID or username, filtered by action, target type, date range, and scope. Use when the prompt asks what a user has done recently.",
		aliases:        []string{"list contribution events", "user activity feed", "recent contributions"},
		relatedActions: []string{actionUserGet, "user.activities", actionUserAssociations},
		description:    "List a user's contribution events by ID or username. Returns: event entries with action, target type/title and link, project, author, timestamp, the push, note or wiki page the event concerns, and its import origin. See also: gitlab_get_user, gitlab_get_user_activities, gitlab_get_user_associations_count.",
	},
	"gitlab_get_user_associations_count": {
		usage:          "Get a user's association counts (groups, projects, issues, merge requests) by user_id. Use when the prompt asks how much a user owns or is involved in before deletion.",
		aliases:        []string{"user associations count", "count user associations", "user ownership counts"},
		relatedActions: []string{actionUserGet, "user.memberships", actionUserDelete},
		description:    "Get a user's association counts. Returns: groups, projects, issues, and merge-requests counts. See also: gitlab_get_user, gitlab_get_user_memberships, gitlab_delete_user.",
	},
	"gitlab_get_user_activities": {
		usage:          "List recent user activities (last_activity_on per username) optionally filtered by a from-date (admin only). Use when the prompt asks who has been active recently.",
		aliases:        []string{"list user activities", "user activity report", "last activity dates"},
		relatedActions: []string{actionUserList, "user.contribution_events", "user.memberships"},
		description:    "List user activities (admin). Returns: username and last-activity date per user. See also: gitlab_list_users, gitlab_list_user_contribution_events, gitlab_get_user_memberships.",
	},
	"gitlab_get_user_memberships": {
		usage:          "List a user's project and group memberships by user_id, optionally filtered by type (Project or Namespace). Use when the prompt asks where a user is a member and at what access level.",
		aliases:        []string{"list user memberships", "user memberships", "where is user a member"},
		relatedActions: []string{actionUserGet, actionUserAssociations, "user.activities"},
		description:    "List a user's memberships. Returns: source ID, name, type, and access level per membership. See also: gitlab_get_user, gitlab_get_user_associations_count, gitlab_get_user_activities.",
	},
	"gitlab_create_user_runner": {
		usage:          "Register a CI runner scoped to the current user as instance, group, or project type. Use when the prompt asks to create a runner and provide an authentication token. On Premium and Ultimate from GitLab 18.10 on, token_expires_at and token_rotation_deadline bound how long that token works and can be rotated.",
		aliases:        []string{"create user runner", "register user runner", "new user ci runner"},
		relatedActions: []string{actionUserCurrent, "user.create_current_user_pat"},
		description:    "Create a runner linked to the current user. Returns: runner ID, authentication token, and token expiry. See also: gitlab_user_current, gitlab_create_current_user_pat.",
	},
	"gitlab_create_current_user_pat": {
		usage:          "Create a personal access token for the authenticated user with a name, exactly one of scopes (k8s_proxy or self_rotate, the only classic scopes this route takes) or granular_scopes (a fine-grained grant), and an optional description and expiry. Use when the prompt asks to mint a new token for the current account.",
		aliases:        []string{"create personal access token", "create pat", "new access token", "create fine-grained token"},
		relatedActions: []string{actionUserCurrent, "user.create_runner"},
		description:    "Create a personal access token for the current user, classic or fine-grained. Returns: token ID, the secret token, scopes or granular scopes, and expiry. See also: gitlab_user_current, gitlab_create_user_runner.",
	},
	"gitlab_upload_user_avatar": {
		usage:          "Set or replace the current authenticated user's avatar image. Provide a filename plus exactly one of file_path (a local image on the MCP server) or content_base64 (base64-encoded JPG/PNG/GIF under 200 KB). Targets the token's own user. There is no user_id parameter.",
		aliases:        []string{"upload my avatar", "set current user avatar", "change my profile picture", "update user avatar"},
		relatedActions: []string{actionUserCurrent, actionUserModify, actionUserCurrentStatus},
		description:    "Upload the current user's avatar. Returns: the updated user profile including the new avatar URL. GitLab 19 responds with only avatar_url, so other profile fields (including id) may be empty. Use user.current for the full profile. Provide filename and exactly one of file_path or content_base64. See also: gitlab_user_current, gitlab_modify_user.",
	},
	"gitlab_delete_user_identity": {
		usage:          "Delete a user's external authentication identity by user_id and provider name (admin only). Use when the prompt asks to unlink an SSO/LDAP identity from a user.",
		aliases:        []string{"delete user identity", "remove identity provider", "unlink user identity"},
		relatedActions: []string{actionUserGet, actionUserModify},
		description:    "Delete a user's external identity. Returns: confirmation with user ID and provider. Requires admin token. See also: gitlab_get_user, gitlab_modify_user.",
	},
	"gitlab_modify_user": {
		usage:          "Update an existing user's profile fields (email, name, pronouns, flags, social links), color scheme and compute minutes limits by user_id (admin only). Use when the prompt asks to change a user's account details. Sending password, email, provider or extern_uid replaces what the account signs in or is recovered with, so it needs confirm=true (or an approved elicitation prompt): pass it only after the user approves. An edit that sends none of them asks nothing.",
		aliases:        []string{"modify user", "update user", "edit user account"},
		relatedActions: []string{actionUserGet, "user.create", actionUserDelete},
		description:    "Modify an existing user. Replacing the password, the email address or the external identity requires confirmation. Returns: the updated user profile metadata. See also: gitlab_get_user, gitlab_create_user, gitlab_delete_user.",
	},
	"gitlab_delete_user": {
		usage:          "Delete a user account by user_id (admin only), with the user's personal projects. By default GitLab moves the user's issues, merge requests, comments and other contributions to its ghost user, and refuses the sole owner of a group. hard_delete=true deletes those contributions as well, and every group the user alone owns with its projects, and nothing brings them back. It needs an approval of its own, beyond the one to delete the account, and confirm=true answers for both: name what it deletes to the user before sending it. GitLab deletes in the background after it answers. Use only when the prompt explicitly asks to remove a user, and use user.block to stop somebody signing in.",
		aliases:        []string{"delete user", "remove user account", "destroy user"},
		relatedActions: []string{actionUserGet, actionUserBlock, actionUserAssociations},
		description:    "Delete a user account, and with hard_delete also what the user contributed and the groups they alone own. Returns: confirmation with the deleted user ID. Requires admin token. See also: gitlab_get_user, gitlab_block_user, gitlab_get_user_associations_count.",
	},
	"gitlab_block_user": {
		usage:          "Block a user from signing in by user_id (admin only). Reversible via unblock. Use when the prompt asks to suspend a user's access.",
		aliases:        []string{"block user", "suspend user", "disable user sign-in"},
		relatedActions: []string{actionUserUnblock, "user.ban", actionUserGet},
		description:    "Block a user from signing in. Returns: confirmation with the user ID and action. Reversible via user.unblock. See also: gitlab_unblock_user, gitlab_ban_user, gitlab_get_user.",
	},
	"gitlab_unblock_user": {
		usage:          "Unblock a previously blocked user by user_id (admin only). Use when the prompt asks to restore a blocked user's access.",
		aliases:        []string{"unblock user", "restore user access", "re-enable user"},
		relatedActions: []string{actionUserBlock, "user.activate", actionUserGet},
		description:    "Unblock a previously blocked user. Returns: confirmation with the user ID and action. See also: gitlab_block_user, gitlab_activate_user, gitlab_get_user.",
	},
	"gitlab_ban_user": {
		usage:          "Ban a user by user_id (admin only). Reversible via unban. Use when the prompt asks to ban a user, hiding their content.",
		aliases:        []string{"ban user", "block and hide user", "ban account"},
		relatedActions: []string{"user.unban", actionUserBlock, actionUserGet},
		description:    "Ban a user. Returns: confirmation with the user ID and action. Reversible via user.unban. See also: gitlab_unban_user, gitlab_block_user, gitlab_get_user.",
	},
	"gitlab_unban_user": {
		usage:          "Unban a previously banned user by user_id (admin only). Use when the prompt asks to lift a ban.",
		aliases:        []string{"unban user", "lift user ban", "restore banned user"},
		relatedActions: []string{"user.ban", actionUserUnblock, actionUserGet},
		description:    "Unban a previously banned user. Returns: confirmation with the user ID and action. See also: gitlab_ban_user, gitlab_unblock_user, gitlab_get_user.",
	},
	"gitlab_activate_user": {
		usage:          "Activate a deactivated user account by user_id (admin only). Use when the prompt asks to reactivate a dormant user.",
		aliases:        []string{"activate user", "reactivate user", "enable user account"},
		relatedActions: []string{"user.deactivate", actionUserUnblock, actionUserGet},
		description:    "Activate a deactivated user. Returns: confirmation with the user ID and action. See also: gitlab_deactivate_user, gitlab_unblock_user, gitlab_get_user.",
	},
	"gitlab_deactivate_user": {
		usage:          "Deactivate an inactive user account by user_id (admin only). Reversible via activate. Use when the prompt asks to deactivate a dormant user.",
		aliases:        []string{"deactivate user", "make user dormant", "disable inactive user"},
		relatedActions: []string{"user.activate", actionUserBlock, actionUserGet},
		description:    "Deactivate an active user. Returns: confirmation with the user ID and action. Reversible via user.activate. See also: gitlab_activate_user, gitlab_block_user, gitlab_get_user.",
	},
	"gitlab_approve_user": {
		usage:          "Approve a pending user sign-up by user_id (admin only). Use when the prompt asks to approve a user awaiting admin approval.",
		aliases:        []string{"approve user", "approve pending signup", "accept user registration"},
		relatedActions: []string{"user.reject", actionUserGet, actionUserList},
		description:    "Approve a pending user sign-up. Returns: confirmation with the user ID and action. See also: gitlab_reject_user, gitlab_get_user, gitlab_list_users.",
	},
	"gitlab_reject_user": {
		usage:          "Reject a pending user sign-up by user_id (admin only). This permanently deletes the pending user. Use only when the prompt asks to reject a registration.",
		aliases:        []string{"reject user", "deny pending signup", "decline user registration"},
		relatedActions: []string{"user.approve", actionUserGet, actionUserList},
		description:    "Reject a pending user sign-up. Returns: confirmation with the user ID and action. Permanently deletes the pending user. See also: gitlab_approve_user, gitlab_get_user, gitlab_list_users.",
	},
	"gitlab_disable_two_factor": {
		usage:          "Disable two-factor authentication for a user by user_id (admin only). Use when the prompt asks to clear a user's locked-out 2FA.",
		aliases:        []string{"disable two factor", "disable 2fa", "reset user 2fa"},
		relatedActions: []string{actionUserGet, actionUserModify},
		description:    "Disable 2FA for a user. Returns: confirmation with the user ID and action. See also: gitlab_get_user, gitlab_modify_user.",
	},
	"gitlab_create_service_account": {
		usage:          "Create an instance-level service account with optional name, username, and email. Admin-only. Use when the prompt asks to provision a service account.",
		aliases:        []string{"create service account", "new service account", "provision service account"},
		relatedActions: []string{"user.list_service_accounts", "user.update_service_account"},
		description:    "Create an instance-level service account. Returns: the created service account with ID, username, name, and email. Requires admin token. See also: gitlab_list_service_accounts, gitlab_update_instance_service_account.",
	},
	"gitlab_list_service_accounts": {
		usage:          "List instance-level service accounts with order_by/sort and pagination. Admin-only. Use when the prompt asks which service accounts exist.",
		aliases:        []string{"list service accounts", "show service accounts", "service account inventory"},
		relatedActions: []string{"user.create_service_account", "user.update_service_account"},
		description:    "List instance-level service accounts. Returns: service account summaries with ID, username, name, and email, with pagination metadata. Requires admin token. See also: gitlab_create_service_account, gitlab_update_instance_service_account.",
	},
	"gitlab_update_instance_service_account": {
		usage:          "Update an instance-level service account. Allows updating name, username, and email. Returns: updated service account with id, username, name, email, and unconfirmed_email. Admin-only.",
		aliases:        []string{"update instance service account", "modify service account", "edit instance service account", "change instance service account"},
		relatedActions: []string{"user.create_service_account", "user.list_service_accounts"},
		description:    "Update an instance-level service account. Returns: updated service account object including email and unconfirmed_email. Requires admin token. See also: gitlab_create_service_account, gitlab_list_service_accounts.",
	},
}

func userOptionsForAction(actionName, individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute users domain action.", Tags: []string{"user"},
		OpenWorld:      true,
		OwnerPackage:   "users",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
		// nil for a tool declaring no enum constraints, which is the field's
		// zero value, so no guard is needed around it.
		InputSchemaOverrides: append(userInputSchemaOverrides(individualTool), accountInputSchemaOverrides(individualTool)...),
	}

	switch individualTool {
	case toolUserCurrent:
		options.Usage = "Get the authenticated user profile for the current token. Use this when the prompt asks who the caller is, what permissions they have, or what user identity is currently active."
		if actionName == roleMe {
			options.Aliases = []string{"whoami", "my account", "current user identity"}
		} else {
			options.Aliases = []string{"who am i", "current user", "show my profile"}
		}
		options.RelatedActions = []string{actionUserList, actionUserCurrentStatus, "user.emails"}
		options.IndividualTool.Description = "Get the current authenticated user. Returns: account ID, username, name, state, avatar URL, and profile metadata. See also: gitlab_list_users, gitlab_current_user_status, gitlab_list_emails."
	case "gitlab_list_users":
		options.Usage = "List users visible to the authenticated caller. Use filters like search, username, active, blocked, and pagination when the task asks for matching users or account inventories."
		options.Aliases = []string{"list users", "find users", "search users"}
		options.RelatedActions = []string{actionUserGet, actionUserCurrent, "user.create"}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"search": {
				ValueSource:      "Name, username, or email fragment from the user's request.",
				ExampleBinding:   `params.search:"alice"`,
				CommonConfusions: []string{"search narrows users globally. It is not a project/group membership filter."},
			},
		}
		options.IndividualTool.Description = "List users with filtering and pagination support. Returns: user summaries including ID, username, name, state, and profile URLs. See also: gitlab_get_user, gitlab_user_current, gitlab_create_user."
	case "gitlab_get_user":
		options.Usage = "Get a single user by numeric user_id. Use this when the prompt already references a concrete user account and needs detailed profile fields."
		options.Aliases = []string{"get user by id", "show user details", "lookup user"}
		options.RelatedActions = []string{actionUserList, actionUserModify, actionUserDelete}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"user_id": {
				SemanticRole:     "scope_user",
				ValueSource:      "Numeric GitLab user ID from prior list/get output or explicit task input.",
				ExampleBinding:   "params.user_id:42",
				CommonConfusions: []string{"Use numeric user_id. Do not pass username where an ID is required."},
			},
		}
		options.IndividualTool.Description = "Get one user by ID. Returns: detailed account profile metadata and status fields. See also: gitlab_list_users, gitlab_modify_user, gitlab_delete_user."
	case "gitlab_create_user":
		options.Usage = "Create a new user account with required fields email, name, and username. Add optional admin/external flags only when explicitly requested."
		options.Aliases = []string{"create user", "provision user", "new user account"}
		options.RelatedActions = []string{actionUserGet, actionUserModify, actionUserBlock}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"email": {
				SemanticRole:     "email_address",
				ValueSource:      "New account email address from task requirements.",
				ExampleBinding:   `params.email:"new.user@example.com"`,
				CommonConfusions: []string{"Provide a real email address. Do not pass usernames in the email field."},
			},
			"username": {
				SemanticRole:     "username",
				ValueSource:      "GitLab username slug for the new account.",
				ExampleBinding:   `params.username:"newuser"`,
				CommonConfusions: []string{"Use username without spaces. It is different from display name."},
			},
		}
		options.IndividualTool.Description = "Create a user account. Returns: created user identity and profile summary fields. See also: gitlab_get_user, gitlab_modify_user, gitlab_block_user."
	default:
		meta, ok := userToolMetadata[individualTool]
		if !ok {
			meta, ok = accountToolMetadata[individualTool]
		}
		if ok {
			options.Usage = meta.usage
			options.Aliases = meta.aliases
			options.RelatedActions = meta.relatedActions
			options.IndividualTool.Description = meta.description
		}
	}

	return options
}

// userInputSchemaOverrides returns GitLab-verified JSON Schema enum constraints
// for fields whose valid values are a closed, documented set. Only fields
// confirmed against both the client-go SDK constants and the GitLab REST API
// docs are included here; free-text or ID fields are excluded.
func userInputSchemaOverrides(individualTool string) []toolutil.InputSchemaOverride {
	switch individualTool {
	case "gitlab_list_users":
		// Docs: https://docs.gitlab.com/ee/api/users.html#list-all-users
		// SDK: ListUsersOptions.OrderBy *string, ListUsersOptions.TwoFactor *string
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("order_by", map[string]any{
				"enum":        []any{"id", "name", "username", "created_at", "updated_at"},
				"description": "Order users by: id, name, username, created_at, or updated_at.",
			}),
			toolutil.SchemaPropertyOverride("two_factor", map[string]any{
				"enum":        []any{"enabled", "disabled"},
				"description": "Filter by two-factor authentication status: enabled or disabled.",
			}),
		}
	case "gitlab_set_user_status":
		// Docs: https://docs.gitlab.com/ee/api/users.html#set-user-status
		// SDK: AvailabilityValue consts: not_set, busy (types.go);
		// ClearStatusAfterValue consts: 30_minutes, 3_hours, 8_hours, 1_day,
		// 3_days, 7_days, 30_days (types.go)
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("availability", map[string]any{
				"enum":        []any{"not_set", "busy"},
				"description": "User availability: not_set (clear busy state) or busy.",
			}),
			toolutil.SchemaPropertyOverride("clear_status_after", map[string]any{
				"enum":        []any{"30_minutes", "3_hours", "8_hours", "1_day", "3_days", "7_days", "30_days"},
				"description": "Duration after which the status auto-clears: 30_minutes, 3_hours, 8_hours, 1_day, 3_days, 7_days, or 30_days.",
			}),
		}
	case "gitlab_add_ssh_key", "gitlab_add_ssh_key_for_user":
		// Docs: https://docs.gitlab.com/ee/api/user_keys.html#add-an-ssh-key
		// SDK: AddSSHKeyOptions.UsageType *string (no consts, string param)
		// expires_at is a DateTime at GitLab and the handler sends the
		// instant it is given, unlike the date-only canonical default.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("usage_type", map[string]any{
				"enum":        []any{"auth", "signing", "auth_and_signing"},
				"description": "SSH key usage scope: auth (authentication), signing (commit signing), or auth_and_signing (both). Default: auth_and_signing.",
			}),
			toolutil.SchemaFormatOverride("expires_at", formatDateTime),
		}
	case "gitlab_create_user_runner":
		// Docs: https://docs.gitlab.com/ee/api/users.html#create-a-runner-linked-to-a-user
		// SDK: CreateUserRunnerOptions.RunnerType *string (no consts, string param)
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("runner_type", map[string]any{
				"enum":        []any{"instance_type", "group_type", "project_type"},
				"description": "Runner scope: instance_type (shared), group_type (requires group_id), or project_type (requires project_id).",
			}),
			toolutil.SchemaEnumOverride("access_level", "not_protected", "ref_protected"),
			toolutil.SchemaFormatOverride("token_expires_at", formatDateTime),
			toolutil.SchemaFormatOverride("token_rotation_deadline", formatDateTime),
		}
	case "gitlab_modify_user":
		// The ids of Gitlab::ColorSchemes.available_schemes
		// (lib/gitlab/color_schemes.rb), which User validates color_scheme_id
		// against. An enum of integers is not served to every client, so the
		// served copy states the values in the description and the handler's
		// enum guard refuses the others.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("color_scheme_id", map[string]any{"enum": []any{1, 2, 3, 4, 5, 6, 7}}),
		}
	case "gitlab_list_user_contribution_events":
		// Docs: https://docs.gitlab.com/api/events/#list-a-users-contribution-events
		// SDK: ListContributionEventsOptions.Action *EventTypeValue,
		// ListContributionEventsOptions.TargetType *EventTargetTypeValue (types.go).
		// GET /users/:id/events declares the same event_filter_params as the
		// two listings of the events package, so it serves their value sets:
		// the keys of Event.actions and Event.target_types, which is not the
		// doc's list (no epic, with wiki, design and transferred). The filter
		// takes those lower-case names; the CamelCase forms are how the
		// RESPONSE spells target_type, and GitLab refuses a filter written
		// that way. approved, transferred, wiki and design have no client-go
		// constant yet.
		return events.FilterSchemaOverrides()
	case "gitlab_list_service_accounts":
		// Docs: https://docs.gitlab.com/api/service_accounts/#list-all-instance-service-accounts
		// SDK: ListServiceAccountsOptions.OrderBy *string (no consts, string param);
		// the API enforces values %w[id username], so the "name" the tag once
		// offered was never accepted.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("order_by", "id", "username"),
		}
	case "gitlab_create_current_user_pat":
		// Docs: https://docs.gitlab.com/api/user_tokens/#create-a-personal-access-token
		// GitLab declares exactly_one_of :scopes, :granular_scopes on this
		// route and holds scopes to k8s_proxy and self_rotate.
		return append(tokengrantdata.SchemaOverrides(),
			toolutil.SchemaItemsOverride("scopes", map[string]any{"enum": []any{"k8s_proxy", "self_rotate"}}))
	case "gitlab_get_user_memberships":
		// Docs: https://docs.gitlab.com/ee/api/users.html#list-user-memberships
		// SDK: GetUserMembershipOptions.Type *string (no consts, string param)
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("type", map[string]any{
				"enum":        []any{"Project", "Namespace"},
				"description": "Membership type filter: Project (project memberships) or Namespace (group memberships).",
			}),
		}
	}
	return nil
}
