// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package users

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/tokengrantdata"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// gitLabDotComSpec marks an action whose route GitLab answers on GitLab.com
// alone, so no other instance is offered it.
func gitLabDotComSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.GitLabDotComOnly = true
	return spec
}

// The canonical IDs of the account actions this file declares, which their
// Markdown hints and related actions name.
const (
	actionUserPreferencesGet      = "user.preferences_get"
	actionUserPreferencesUpdate   = "user.preferences_update"
	actionUserSupportPinGet       = "user.support_pin_get"
	actionUserSupportPinCreate    = "user.support_pin_create"
	actionUserSupportPinGetFor    = "user.support_pin_get_for_user"
	actionUserSupportPinRevokeFor = "user.support_pin_revoke_for_user"
	actionUserFollow              = "user.follow"
	actionUserUnfollow            = "user.unfollow"
	actionUserFollowers           = "user.followers"
	actionUserFollowing           = "user.following"
	actionUserApplicationList     = "user.application_list"
	actionUserApplicationGet      = "user.application_get"
	actionUserApplicationCreate   = "user.application_create"
	actionUserApplicationUpdate   = "user.application_update"
	actionUserApplicationDelete   = "user.application_delete"
	actionUserPushRegister        = "user.push_subscription_register"
	actionUserPushUnregister      = "user.push_subscription_unregister"
	actionUserVSCodeManifest      = "user.vscode_settings_manifest"
	actionUserVSCodeList          = "user.vscode_settings_list"
	actionUserVSCodeGet           = "user.vscode_settings_get"
	actionUserVSCodeUpdate        = "user.vscode_settings_update"
	actionUserVSCodeDeleteAll     = "user.vscode_settings_delete_all"
)

// accountActionSpecs returns the specs of the account routes R-ROUTE found no
// action sending (issue 1612): the caller's preferences, the PATCH of its
// status, its counts and Support PIN with an administrator's read and revoke
// of another user's, following, the caller's OAuth applications, its mobile
// push subscriptions and its VS Code Settings Sync. Every one is Free.
func accountActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		userReadSpec("preferences_get", toolutil.RouteAction(client, PreferencesGet), "gitlab_user_preferences_get"),
		userUpdateSpec("preferences_update", toolutil.RouteAction(client, PreferencesUpdate), "gitlab_user_preferences_update"),
		userUpdateSpec("update_status", toolutil.RouteAction(client, UpdateStatus), "gitlab_user_update_status"),
		userReadSpec("counts", toolutil.RouteAction(client, Counts), "gitlab_user_counts"),
		userReadSpec("support_pin_get", toolutil.RouteAction(client, SupportPinGet), "gitlab_user_support_pin_get"),
		userCreateSpec("support_pin_create", toolutil.RouteAction(client, SupportPinCreate), "gitlab_user_support_pin_create"),
		userReadSpec("support_pin_get_for_user", toolutil.RouteAction(client, SupportPinGetForUser), "gitlab_user_support_pin_get_for_user"),
		// gitlab_user_support_pin_revoke_for_user: expire a user's Support PIN at once (admin-only, destructive).
		userDeleteSpec("support_pin_revoke_for_user", toolutil.DestructiveAction(client, SupportPinRevokeForUser), "gitlab_user_support_pin_revoke_for_user"),
		// gitlab_user_delete_phone_number: make a user verify a phone number again (admin-only, GitLab.com, destructive).
		gitLabDotComSpec(userDeleteSpec("delete_phone_number", toolutil.DestructiveAction(client, DeletePhoneNumber), "gitlab_user_delete_phone_number")),
		userUpdateSpec("follow", toolutil.RouteAction(client, Follow), "gitlab_user_follow"),
		userUpdateSpec("unfollow", toolutil.RouteAction(client, Unfollow), "gitlab_user_unfollow"),
		userReadSpec("followers", toolutil.RouteAction(client, Followers), "gitlab_user_followers"),
		userReadSpec("following", toolutil.RouteAction(client, Following), "gitlab_user_following"),
		userReadSpec("application_list", toolutil.RouteAction(client, UserApplicationList), "gitlab_user_application_list"),
		userReadSpec("application_get", toolutil.RouteAction(client, UserApplicationGet), "gitlab_user_application_get"),
		userCreateSpec("application_create", toolutil.RouteAction(client, UserApplicationCreate), "gitlab_user_application_create"),
		userUpdateSpec("application_update", toolutil.RouteAction(client, UserApplicationUpdate), "gitlab_user_application_update"),
		// gitlab_user_application_delete: delete an OAuth application the caller owns, revoking its tokens (destructive).
		userDeleteSpec("application_delete", toolutil.DestructiveAction(client, UserApplicationDelete), "gitlab_user_application_delete"),
		userCreateSpec("push_subscription_register", toolutil.RouteAction(client, PushSubscriptionRegister), "gitlab_user_push_subscription_register"),
		// gitlab_user_push_subscription_unregister: remove every subscription of a device token (destructive).
		userDeleteSpec("push_subscription_unregister", toolutil.DestructiveAction(client, PushSubscriptionUnregister), "gitlab_user_push_subscription_unregister"),
		userReadSpec("vscode_settings_manifest", toolutil.RouteAction(client, VSCodeSettingsManifest), "gitlab_user_vscode_settings_manifest"),
		userReadSpec("vscode_settings_list", toolutil.RouteAction(client, VSCodeSettingsList), "gitlab_user_vscode_settings_list"),
		userReadSpec("vscode_settings_get", toolutil.RouteAction(client, VSCodeSettingsGet), "gitlab_user_vscode_settings_get"),
		userUpdateSpec("vscode_settings_update", toolutil.RouteAction(client, VSCodeSettingsUpdate), "gitlab_user_vscode_settings_update"),
		// gitlab_user_vscode_settings_delete_all: delete every synced VS Code setting of the caller (destructive).
		userDeleteSpec("vscode_settings_delete_all", toolutil.DestructiveAction(client, VSCodeSettingsDeleteAll), "gitlab_user_vscode_settings_delete_all"),
	}
}

// accountToolMetadata is the discovery metadata of the account actions,
// keyed by individual tool name, which userOptionsForAction reads beside
// userToolMetadata.
var accountToolMetadata = map[string]userToolMeta{
	"gitlab_user_preferences_get": {
		usage:          "Read the authenticated user's preferences: diffs file by file, whitespace in diffs, identities passed to CI JWTs, the policy advanced editor, the emoji skin tone and the mobile push working hours. Takes no parameters.",
		aliases:        []string{"my preferences", "get user preferences", "show my settings", "diff preferences"},
		relatedActions: []string{actionUserPreferencesUpdate, actionUserCurrent},
		description:    "Read the current user's preferences. Returns: each preference with the mobile push working hours. See also: gitlab_user_preferences_update, gitlab_user_current.",
	},
	"gitlab_user_preferences_update": {
		usage:          "Update the authenticated user's preferences. Send at least one of view_diffs_file_by_file, show_whitespace_in_diffs, pass_user_identities_to_ci_jwt, policy_advanced_editor, emoji_skin_tone or the mobile_push_working_* fields. What is left out keeps its value. Enabling the mobile push working hours needs a start, a different end, a time zone and a working day.",
		aliases:        []string{"update my preferences", "change user preferences", "set diff preferences", "set emoji skin tone"},
		relatedActions: []string{actionUserPreferencesGet, actionUserPushRegister},
		description:    "Update the current user's preferences. Returns: every preference after the update. See also: gitlab_user_preferences_get, gitlab_user_push_subscription_register.",
	},
	"gitlab_user_update_status": {
		usage:          "Change some fields of the authenticated user's status and keep the rest: send only emoji, message, availability or clear_status_after. GitLab keeps the message and clear time left out, but sets the speech_balloon emoji and the not_set availability when either is left out, so send them again to keep them. Use user.set_status to replace the whole status instead.",
		aliases:        []string{"patch my status", "change my availability", "update status message", "set busy"},
		relatedActions: []string{"user.set_status", actionUserCurrentStatus, "user.get_status"},
		description:    "Update part of the current user's status. Returns: the emoji, message, availability and clear-status time after the update. See also: gitlab_set_user_status, gitlab_current_user_status, gitlab_get_user_status.",
	},
	"gitlab_user_counts": {
		usage:          "Read the authenticated user's counts: open merge requests and issues assigned, every merge request assigned, open merge requests awaiting the user's review, and pending to-do items. Takes no parameters.",
		aliases:        []string{"my counts", "how many todos do i have", "my review requests count", "assigned issues count"},
		relatedActions: []string{"user.todo_list", actionUserCurrent},
		description:    "Read the current user's counts. Returns: assigned merge requests and issues, review requests and pending to-do items. See also: gitlab_user_current.",
	},
	"gitlab_user_support_pin_get": {
		usage:          "Read the authenticated user's Support PIN, which GitLab Support asks for to verify the account. GitLab answers not found when the user has none or it expired. Takes no parameters.",
		aliases:        []string{"my support pin", "get support pin", "show gitlab support pin"},
		relatedActions: []string{actionUserSupportPinCreate},
		description:    "Read the current user's Support PIN. Returns: the PIN and when it expires. See also: gitlab_user_support_pin_create.",
	},
	"gitlab_user_support_pin_create": {
		usage:          "Create a Support PIN for the authenticated user, replacing one it had. The PIN lasts seven days and is what GitLab Support asks for to verify the account. Takes no parameters.",
		aliases:        []string{"create support pin", "new support pin", "generate gitlab support pin"},
		relatedActions: []string{actionUserSupportPinGet},
		description:    "Create a Support PIN for the current user. Returns: the PIN and when it expires. See also: gitlab_user_support_pin_get.",
	},
	"gitlab_user_support_pin_get_for_user": {
		usage:          "Read a user's Support PIN by user_id (admin only), to check the PIN a user gave GitLab Support. GitLab answers not found when the user has none or it expired.",
		aliases:        []string{"get support pin for user", "read user's support pin", "verify user support pin"},
		relatedActions: []string{actionUserSupportPinRevokeFor, actionUserGet},
		description:    "Read a user's Support PIN (admin only). Returns: the PIN and when it expires. See also: gitlab_user_support_pin_revoke_for_user, gitlab_get_user.",
	},
	"gitlab_user_support_pin_revoke_for_user": {
		usage:          "Revoke a user's Support PIN by user_id before it expires (admin only). Destructive: the PIN stops working at once and the user has to create another.",
		aliases:        []string{"revoke support pin", "expire user's support pin", "invalidate support pin"},
		relatedActions: []string{actionUserSupportPinGetFor, actionUserGet},
		description:    "Revoke a user's Support PIN (admin only). Returns: a confirmation naming the user. See also: gitlab_user_support_pin_get_for_user, gitlab_get_user.",
	},
	"gitlab_user_delete_phone_number": {
		usage:          "Delete the phone number a user gave for identity verification, by user_id (GitLab.com administrators only, GitLab 19.7 and later). Destructive: when verification is required the user has to verify a phone number again, and GitLab records an audit event.",
		aliases:        []string{"delete user phone number", "remove phone verification", "reset identity verification phone"},
		relatedActions: []string{actionUserGet},
		description:    "Delete a user's verified phone number (GitLab.com administrators only). Returns: a confirmation naming the user. See also: gitlab_get_user.",
	},
	"gitlab_user_follow": {
		usage:          "Follow a user by user_id as the authenticated user, so their activity shows in the followed users' activity feed. Following a user already followed changes nothing and says so.",
		aliases:        []string{"follow user", "follow someone", "subscribe to user activity"},
		relatedActions: []string{actionUserUnfollow, actionUserFollowing, actionUserGet},
		description:    "Follow a user. Returns: the user and whether the call changed anything. See also: gitlab_user_unfollow, gitlab_user_following, gitlab_get_user.",
	},
	"gitlab_user_unfollow": {
		usage:          "Unfollow a user by user_id as the authenticated user. Unfollowing a user not followed changes nothing and says so.",
		aliases:        []string{"unfollow user", "stop following someone"},
		relatedActions: []string{actionUserFollow, actionUserFollowing},
		description:    "Unfollow a user. Returns: the user and whether the call changed anything. See also: gitlab_user_follow, gitlab_user_following.",
	},
	"gitlab_user_followers": {
		usage:          "List the accounts that follow a user, by user_id, one page at a time with page and per_page. A user whose profile is private is answered as not found.",
		aliases:        []string{"list followers", "who follows user", "user followers"},
		relatedActions: []string{actionUserFollowing, actionUserFollow, actionUserGet},
		description:    "List a user's followers. Returns: each follower's ID, username, name and state, with pagination. See also: gitlab_user_following, gitlab_user_follow, gitlab_get_user.",
	},
	"gitlab_user_following": {
		usage:          "List the accounts a user follows, by user_id, one page at a time with page and per_page. A user whose profile is private is answered as not found.",
		aliases:        []string{"list following", "who does user follow", "followed accounts"},
		relatedActions: []string{actionUserFollowers, actionUserUnfollow, actionUserGet},
		description:    "List the accounts a user follows. Returns: each account's ID, username, name and state, with pagination. See also: gitlab_user_followers, gitlab_user_unfollow, gitlab_get_user.",
	},
	"gitlab_user_application_list": {
		usage:          "List the OAuth applications the authenticated user owns, one page at a time with page and per_page. Use admin.application_list for the instance's applications.",
		aliases:        []string{"my oauth applications", "list my applications", "list user oauth apps"},
		relatedActions: []string{actionUserApplicationGet, actionUserApplicationCreate, "admin.application_list"},
		description:    "List the current user's OAuth applications. Returns: each application's ID, OAuth client ID, name, callback URL, confidentiality and scopes, with pagination. See also: gitlab_user_application_get, gitlab_user_application_create.",
	},
	"gitlab_user_application_get": {
		usage:          "Read one OAuth application the authenticated user owns by id, the numeric ID user.application_list answers, not the application_id (the OAuth client ID).",
		aliases:        []string{"get my oauth application", "show oauth app", "read user application"},
		relatedActions: []string{actionUserApplicationList, actionUserApplicationUpdate, actionUserApplicationDelete},
		description:    "Read one of the current user's OAuth applications. Returns: its ID, OAuth client ID, name, callback URL, confidentiality and scopes. See also: gitlab_user_application_list, gitlab_user_application_update, gitlab_user_application_delete.",
	},
	"gitlab_user_application_create": {
		usage:          "Create an OAuth application owned by the authenticated user with a name, a redirect_uri and space-separated scopes. The confidential flag defaults to true. granular_scopes declares the fine-grained permissions of the application, behind the granular_oauth_tokens feature flag. The answer carries the client secret, which GitLab shows only this once.",
		aliases:        []string{"create oauth application", "register oauth app", "new user application"},
		relatedActions: []string{actionUserApplicationList, actionUserApplicationUpdate, "admin.application_create"},
		description:    "Create an OAuth application for the current user. Returns: its ID, OAuth client ID, client secret, name, callback URL, scopes and, when declared, its granular scopes and any warning about them. See also: gitlab_user_application_list, gitlab_user_application_update.",
	},
	"gitlab_user_application_update": {
		usage:          "Rename an OAuth application the authenticated user owns or replace its scopes or its granular scopes, by id. Send at least one of name, scopes and granular_scopes. What is left out keeps its value. A change of granular_scopes revokes each authorization of the application and the tokens issued with it, so confirm with the user first.",
		aliases:        []string{"update oauth application", "rename oauth app", "change oauth app scopes"},
		relatedActions: []string{actionUserApplicationGet, actionUserApplicationList},
		description:    "Update one of the current user's OAuth applications. Returns: the application after the update. See also: gitlab_user_application_get, gitlab_user_application_list.",
	},
	"gitlab_user_application_delete": {
		usage:          "Delete an OAuth application the authenticated user owns, by id. Destructive and irreversible: every token issued through the application stops working.",
		aliases:        []string{"delete oauth application", "remove oauth app", "delete user application"},
		relatedActions: []string{actionUserApplicationList, actionUserApplicationGet},
		description:    "Delete one of the current user's OAuth applications. Returns: a confirmation naming the deleted application. See also: gitlab_user_application_list, gitlab_user_application_get.",
	},
	"gitlab_user_push_subscription_register": {
		usage:          "Register an Apple device for push notifications of the authenticated user's to-do items, by its hexadecimal APNs device_token. Registering a token again refreshes it. When the answer reports content_key as missing, register again with a content_key the device generated to have the notification content encrypted. GitLab serves this only while the mobile_push_registration_api feature flag is on.",
		aliases:        []string{"register push notifications", "register mobile device", "subscribe device to push"},
		relatedActions: []string{actionUserPushUnregister, actionUserPreferencesUpdate},
		description:    "Register a mobile device for push notifications. Returns: the subscription's ID, its creation time and whether GitLab holds a content key for the device. See also: gitlab_user_push_subscription_unregister, gitlab_user_preferences_update.",
	},
	"gitlab_user_push_subscription_unregister": {
		usage:          "Unregister a device token from push notifications, removing every subscription of the token, another user's included. Destructive. GitLab serves this only while the mobile_push_registration_api feature flag is on.",
		aliases:        []string{"unregister push notifications", "unregister mobile device", "stop push notifications"},
		relatedActions: []string{actionUserPushRegister},
		description:    "Unregister a mobile device from push notifications. Returns: a confirmation. See also: gitlab_user_push_subscription_register.",
	},
	"gitlab_user_vscode_settings_manifest": {
		usage:          "Read the manifest of the VS Code settings the authenticated user syncs through GitLab: the latest stored version of each resource. settings_context_hash scopes the extensions resource to one Web IDE context.",
		aliases:        []string{"vscode settings sync manifest", "web ide settings manifest", "synced vscode settings"},
		relatedActions: []string{actionUserVSCodeList, actionUserVSCodeGet},
		description:    "Read the VS Code Settings Sync manifest. Returns: the session and the latest version ID of each stored resource. See also: gitlab_user_vscode_settings_list, gitlab_user_vscode_settings_get.",
	},
	"gitlab_user_vscode_settings_list": {
		usage:          "List the references to the stored versions of one synced VS Code resource by resource_name: settings, extensions, globalState, machines, keybindings, snippets, tasks or profiles.",
		aliases:        []string{"list vscode setting versions", "vscode settings references", "web ide settings history"},
		relatedActions: []string{actionUserVSCodeGet, actionUserVSCodeManifest},
		description:    "List the stored versions of a VS Code resource. Returns: each version's URL and when it was stored. See also: gitlab_user_vscode_settings_get, gitlab_user_vscode_settings_manifest.",
	},
	"gitlab_user_vscode_settings_get": {
		usage:          "Read one synced VS Code resource by resource_name and id. GitLab keeps one version of each resource and answers it whatever the id. A resource never stored is answered as not found.",
		aliases:        []string{"get vscode setting", "read synced vscode settings", "web ide settings content"},
		relatedActions: []string{actionUserVSCodeList, actionUserVSCodeUpdate},
		description:    "Read a synced VS Code resource. Returns: its content, format version and machine ID, or the machines for the machines resource. See also: gitlab_user_vscode_settings_list, gitlab_user_vscode_settings_update.",
	},
	"gitlab_user_vscode_settings_update": {
		usage:          "Store one synced VS Code resource by resource_name, with its content (usually a JSON document as a string) and format version, creating it or replacing its content. The extensions resource needs a settings_context_hash.",
		aliases:        []string{"update vscode setting", "store vscode settings", "sync web ide settings"},
		relatedActions: []string{actionUserVSCodeGet, actionUserVSCodeManifest, actionUserVSCodeDeleteAll},
		description:    "Store a synced VS Code resource. Returns: a confirmation and the stored version's ID. See also: gitlab_user_vscode_settings_get, gitlab_user_vscode_settings_manifest.",
	},
	"gitlab_user_vscode_settings_delete_all": {
		usage:          "Delete every VS Code setting the authenticated user synced through GitLab, in every context, in one call. Destructive and irreversible: to change one resource, store it with user.vscode_settings_update instead of deleting them all.",
		aliases:        []string{"delete vscode settings", "clear synced vscode settings", "reset web ide settings sync"},
		relatedActions: []string{actionUserVSCodeManifest, actionUserVSCodeUpdate},
		description:    "Delete every synced VS Code setting of the current user. Returns: a confirmation. See also: gitlab_user_vscode_settings_manifest, gitlab_user_vscode_settings_update.",
	},
}

// The closed value sets of the account actions' inputs, each the one GitLab
// validates the param against.
var (
	clearStatusAfterValues = []any{"30_minutes", "3_hours", "8_hours", "1_day", "3_days", "7_days", "30_days"}
	weekdayValues          = []any{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}
)

// minutesOfDay is the range of a working hours bound, minutes after
// midnight (values: 0..1439 in lib/api/users.rb).
func minutesOfDay(path, description string) toolutil.InputSchemaOverride {
	return toolutil.SchemaPropertyOverride(path, map[string]any{"minimum": 0, "maximum": 1439, "description": description})
}

// accountInputSchemaOverrides returns the enum and range constraints of the
// account actions' inputs, and nil for a tool that has none.
func accountInputSchemaOverrides(individualTool string) []toolutil.InputSchemaOverride {
	switch individualTool {
	case "gitlab_user_preferences_update":
		// UserPreference.emoji_skin_tones, Gitlab::MobilePush::WorkingHours::DAYS
		// and the 0..1439 ranges the route declares.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("emoji_skin_tone", "default", "light", "medium_light", "medium", "medium_dark", "dark"),
			minutesOfDay("mobile_push_working_hours_start", "Start of the working hours as minutes after midnight, 0 to 1439 (540 is 09:00)"),
			minutesOfDay("mobile_push_working_hours_end", "End of the working hours as minutes after midnight, 0 to 1439. A value before the start means the window crosses midnight"),
			toolutil.SchemaItemsOverride("mobile_push_working_days", map[string]any{"enum": weekdayValues}),
		}
	case "gitlab_user_update_status":
		// UserStatus::CLEAR_STATUS_QUICK_OPTIONS and the two availabilities.
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("availability", "busy", "not_set"),
			toolutil.SchemaPropertyOverride("clear_status_after", map[string]any{"enum": clearStatusAfterValues}),
		}
	case "gitlab_user_application_create", "gitlab_user_application_update":
		return []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("granular_scopes.access", tokengrantdata.AccessValues...)}
	case "gitlab_user_push_subscription_register":
		return []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("platform", "ios", "macos"),
			toolutil.SchemaEnumOverride("apns_environment", "production", "sandbox"),
			toolutil.SchemaEnumOverride("payload_mode", "full", "id_only"),
		}
	case "gitlab_user_vscode_settings_list", "gitlab_user_vscode_settings_get", "gitlab_user_vscode_settings_update":
		return []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("resource_name", vscodeResourceNames...)}
	}
	return nil
}
