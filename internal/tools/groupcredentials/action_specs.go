// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupcredentials

import (
	"context"
	"fmt"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const actionGroupGet = "group.get"

// ActionSpecs returns canonical specs for group credential inventory actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		groupCredentialReadSpec("credential_list_pats", toolutil.RouteAction(client, ListPATs), "gitlab_list_group_personal_access_tokens",
			"List the enterprise personal access tokens under a GitLab.com group's credentials inventory (Ultimate). Returns: tokens with name, scopes, owner user ID, active/revoked flags, created and last-used dates, expiry, and pagination metadata. See also: gitlab_revoke_group_personal_access_token, gitlab_list_group_ssh_keys, gitlab_group_get."),
		groupCredentialReadSpec("credential_list_ssh_keys", toolutil.RouteAction(client, ListSSHKeys), "gitlab_list_group_ssh_keys",
			"List the enterprise SSH keys under a GitLab.com group's credentials inventory (Ultimate). Returns: keys with title, owner user ID, usage type, created/expiry/last-used dates, and pagination metadata. See also: gitlab_delete_group_ssh_key, gitlab_list_group_personal_access_tokens, gitlab_group_get."),
		groupCredentialDeleteSpec("credential_revoke_pat", toolutil.DestructiveAction(client, revokePATOutput), "gitlab_revoke_group_personal_access_token",
			"Revoke an enterprise personal access token under a GitLab.com group's credentials inventory (Ultimate). Returns: a success confirmation naming the token and group. See also: gitlab_list_group_personal_access_tokens, gitlab_group_get."),
		groupCredentialDeleteSpec("credential_delete_ssh_key", toolutil.DestructiveAction(client, deleteSSHKeyOutput), "gitlab_delete_group_ssh_key",
			"Delete an enterprise SSH key under a GitLab.com group's credentials inventory (Ultimate). Returns: a success confirmation naming the key and group. See also: gitlab_list_group_ssh_keys, gitlab_group_get."),
		groupCredentialReadSpec("credential_list_resource_tokens", toolutil.RouteAction(client, ListResourceTokens), "gitlab_group_credential_list_resource_tokens",
			"List the group and project access tokens under a GitLab.com group's credentials inventory (Ultimate). Returns: tokens with name, scopes, access level, resource type and ID, active/revoked flags, created, last-used and expiry dates, and pagination metadata. See also: gitlab_group_credential_revoke_resource_token, gitlab_group_credential_rotate_resource_token."),
		groupCredentialDeleteSpec("credential_revoke_resource_token", toolutil.DestructiveVoidAction(client, RevokeResourceToken), "gitlab_group_credential_revoke_resource_token",
			"Revoke a group or project access token under a GitLab.com group's credentials inventory (Ultimate). Returns: a revocation confirmation. See also: gitlab_group_credential_list_resource_tokens."),
		groupCredentialRotateSpec("credential_rotate_resource_token", toolutil.RouteAction(client, RotateResourceToken), "gitlab_group_credential_rotate_resource_token",
			"Rotate a group or project access token under a GitLab.com group's credentials inventory (Ultimate). Returns: the new token, shown once, with its name, scopes and expiry. See also: gitlab_group_credential_list_resource_tokens, gitlab_group_credential_revoke_resource_token."),
		groupCredentialRotateSpec("credential_rotate_pat", toolutil.RouteAction(client, RotatePersonalToken), "gitlab_group_credential_rotate_pat",
			"Rotate an enterprise user's personal access token through a GitLab.com group's credentials inventory (Ultimate). Returns: the new token, shown once, with its name, scopes and expiry. See also: gitlab_list_group_personal_access_tokens, gitlab_revoke_group_personal_access_token."),
	}
}

// groupCredentialRotateSpec builds the spec of a rotation: a write that
// revokes the token it is given, so destructive, and answers the new one.
func groupCredentialRotateSpec(name string, route toolutil.ActionRoute, individualTool, description string) toolutil.ActionSpec {
	options := groupCredentialOptions(individualTool, description)
	options.Destructive = true
	return toolutil.NewCreateActionSpec(name, route, options)
}

func revokePATOutput(ctx context.Context, client *gitlabclient.Client, input RevokePATInput) (toolutil.DeleteOutput, error) {
	if err := RevokePAT(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{
		Status:  "success",
		Message: fmt.Sprintf("Successfully deleted personal access token %d from group %s.", input.TokenID, input.GroupID),
	}, nil
}

func deleteSSHKeyOutput(ctx context.Context, client *gitlabclient.Client, input DeleteSSHKeyInput) (toolutil.DeleteOutput, error) {
	if err := DeleteSSHKey(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{
		Status:  "success",
		Message: fmt.Sprintf("Successfully deleted SSH key %d from group %s.", input.KeyID, input.GroupID),
	}, nil
}

func groupCredentialReadSpec(name string, route toolutil.ActionRoute, individualTool, description string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, groupCredentialOptions(individualTool, description))
}

func groupCredentialDeleteSpec(name string, route toolutil.ActionRoute, individualTool, description string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, groupCredentialOptions(individualTool, description))
}

// groupCredentialOptions builds the options every credentials inventory
// action shares. Each one is GitLab.com only: ee/lib/api/manage/groups.rb
// answers not_found! for every route under /groups/:id/manage, before it
// authenticates, unless the GitLab.com SaaS feature
// group_credentials_inventory is available, which it never is on a
// self-managed instance. The catalog withholds the actions from such an
// instance, which would answer every call with 404.
func groupCredentialOptions(individualTool, description string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute groupcredentials domain action.", Tags: []string{"group", "credential"},
		RelatedActions:   []string{actionGroupGet},
		Edition:          "ultimate",
		GitLabDotComOnly: true,
		OpenWorld:        true,
		OwnerPackage:     "groupcredentials",
		IndividualTool:   toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool), Description: description},
	}
	decorateGroupCredentialMeta(&options, individualTool)
	if individualTool == "gitlab_list_group_personal_access_tokens" || individualTool == "gitlab_group_credential_list_resource_tokens" {
		// Both inventories take access_token_params
		// (lib/api/helpers/personal_access_tokens_helpers.rb:12), whose
		// state declares all, active and inactive and whose sort documents
		// eight orders, each a field and a direction in one value, not asc
		// or desc alone (issue 1670).
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("state", "all", "active", "inactive"),
			toolutil.SchemaEnumOverride("sort",
				"created_asc", "created_desc", "expires_asc", "expires_desc", "last_used_asc", "last_used_desc", "name_asc", "name_desc"),
		}
	}
	return options
}

// decorateGroupCredentialMeta fills non-generic action-specific Usage,
// distinctive natural-language Aliases, and canonical RelatedActions for each
// group-credential tool from groupCredentialActionMeta. Aliases use group
// credential inventory phrasing distinct from the accesstokens and groupsshcerts
// domains, and always retain the tool name so discovery by exact name still
// works (1:1 audit R-META).
func decorateGroupCredentialMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	meta, ok := groupCredentialActionMeta[individualTool]
	if !ok {
		return
	}
	if meta.usage != "" {
		options.Usage = meta.usage
	}
	if len(meta.aliases) > 0 {
		options.Aliases = append([]string{individualTool}, meta.aliases...)
	}
	if len(meta.related) > 0 {
		options.RelatedActions = append([]string(nil), meta.related...)
	}
}

// groupCredentialActionMetaEntry is the discovery metadata for one
// group-credential action.
type groupCredentialActionMetaEntry struct {
	usage   string
	aliases []string
	related []string
}

// groupCredentialActionMeta maps each individual group-credential tool to its
// discovery metadata. Aliases describe group-level credential inventory and
// revocation so they do not collide with the per-user accesstokens or
// groupsshcerts surfaces.
var groupCredentialActionMeta = map[string]groupCredentialActionMetaEntry{
	"gitlab_list_group_personal_access_tokens": {
		usage:   "Inventory the enterprise personal access tokens issued under a group. Use when auditing which group-owned PATs exist, their scopes, owners, expiry, and revocation state. Filter by search, state, revoked, created/last-used/expiry dates. GitLab serves the credentials inventory on GitLab.com only. Requires Ultimate and Owner or admin access.",
		aliases: []string{"audit group personal access tokens", "list enterprise group PATs", "group token inventory", "review group-owned access tokens"},
		related: []string{"group.credential_revoke_pat", "group.credential_list_ssh_keys", actionGroupGet},
	},
	"gitlab_list_group_ssh_keys": {
		usage:   "Inventory the enterprise SSH keys registered under a group. Use when auditing which group members' SSH keys exist, their titles, owners, usage type, and expiry. Filter by created/expiry dates. GitLab serves the credentials inventory on GitLab.com only. Requires Ultimate and Owner or admin access.",
		aliases: []string{"audit group SSH keys", "list enterprise group SSH keys", "group SSH key inventory", "review group member SSH keys"},
		related: []string{"group.credential_delete_ssh_key", actionListPATs, actionGroupGet},
	},
	"gitlab_revoke_group_personal_access_token": {
		usage:   "Revoke one enterprise personal access token belonging to a group, by token_id. Destructive and irreversible. Confirm group_id and token_id from group.credential_list_pats first. GitLab.com only. Requires Ultimate and Owner or admin access.",
		aliases: []string{"revoke group PAT from credentials inventory", "kill enterprise group PAT", "disable group-owned token", "revoke group member personal access token"},
		related: []string{actionListPATs, actionGroupGet},
	},
	"gitlab_delete_group_ssh_key": {
		usage:   "Delete one enterprise SSH key belonging to a group, by key_id. Destructive and irreversible. Confirm group_id and key_id from group.credential_list_ssh_keys first. GitLab.com only. Requires Ultimate and Owner or admin access.",
		aliases: []string{"delete group SSH key", "remove enterprise group SSH key", "revoke group member SSH key", "purge group-owned SSH key"},
		related: []string{"group.credential_list_ssh_keys", actionGroupGet},
	},
	"gitlab_group_credential_list_resource_tokens": {
		usage:   "Inventory the group and project access tokens under a top-level enterprise group, filtered by search, state, revoked, created, last-used and expiry dates. GitLab serves the credentials inventory on GitLab.com only: a self-managed instance answers 404. Requires Ultimate and the Owner role.",
		aliases: []string{"audit group access tokens", "list project access tokens in group", "group bot token inventory", "review resource access tokens"},
		related: []string{"group.credential_revoke_resource_token", "group.credential_rotate_resource_token", actionListPATs},
	},
	"gitlab_group_credential_revoke_resource_token": {
		usage:   "Revoke one group or project access token under a top-level enterprise group, by token_id from group.credential_list_resource_tokens. Destructive and irreversible. GitLab.com only: a self-managed instance answers 404. Requires Ultimate and the Owner role.",
		aliases: []string{"revoke group access token from inventory", "kill project access token in group", "disable group bot token"},
		related: []string{"group.credential_list_resource_tokens", "group.credential_rotate_resource_token"},
	},
	"gitlab_group_credential_rotate_resource_token": {
		usage:   "Rotate one group or project access token under a top-level enterprise group, by token_id: the old token stops working and the answer shows the new one once. Set expires_at for its expiry. GitLab.com only: a self-managed instance answers 404. Requires Ultimate and the Owner role.",
		aliases: []string{"rotate group access token from inventory", "regenerate project access token in group", "renew group bot token"},
		related: []string{"group.credential_list_resource_tokens", "group.credential_revoke_resource_token"},
	},
	"gitlab_group_credential_rotate_pat": {
		usage:   "Rotate an enterprise user's personal access token, by token_id from group.credential_list_pats: the old token stops working and the answer shows the new one once. Set expires_at for its expiry. GitLab.com only: a self-managed instance answers 404. Requires Ultimate and the Owner role.",
		aliases: []string{"rotate enterprise user personal access token", "regenerate group member PAT", "renew enterprise PAT"},
		related: []string{actionListPATs, "group.credential_revoke_pat"},
	},
}
