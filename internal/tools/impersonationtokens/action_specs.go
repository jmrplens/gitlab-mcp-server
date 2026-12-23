// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package impersonationtokens

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/tokengrantdata"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The canonical catalog action IDs this package publishes, as related actions
// on its specs and as hints on its Markdown. These actions are aggregated into
// the user group (internal/tools/action_specs.go), so their IDs read user.*;
// the impersonationtokens.* spelling published here before was this package's
// own name used as a domain, which the catalog has none of, so every one of
// them answered a model "unknown action". One block, read by action_specs.go
// and markdown.go alike, so the two cannot drift apart again.
const (
	actionImpersonationTokenList   = "user.list_impersonation_tokens"
	actionImpersonationTokenGet    = "user.get_impersonation_token"
	actionImpersonationTokenCreate = "user.create_impersonation_token"
	actionImpersonationTokenRevoke = "user.revoke_impersonation_token"
	actionUserPATCreate            = "user.create_personal_access_token"

	// The personal access token actions live in the access group, and are what
	// a model reaches for after minting a PAT for a user: the impersonation
	// token list does not carry the token just created.
	actionPersonalTokenList   = "access.token_personal_list"
	actionPersonalTokenRevoke = "access.token_personal_revoke"
)

// ActionSpecs returns canonical specs for impersonation and user PAT actions exposed through gitlab_user.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		userTokenReadSpec("list_impersonation_tokens", toolutil.RouteAction(client, List), "gitlab_list_impersonation_tokens"),
		userTokenReadSpec("get_impersonation_token", toolutil.RouteAction(client, Get), "gitlab_get_impersonation_token"),
		userTokenCreateSpec("create_impersonation_token", toolutil.RouteAction(client, Create), "gitlab_create_impersonation_token"),
		userTokenDeleteSpec("revoke_impersonation_token", toolutil.DestructiveAction(client, Revoke), "gitlab_revoke_impersonation_token"),
		userTokenCreateSpec("create_personal_access_token", toolutil.RouteAction(client, CreatePAT), "gitlab_create_personal_access_token"),
	}
}

func userTokenReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, userTokenOptions(individualTool))
}

func userTokenCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, userTokenOptions(individualTool))
}

func userTokenDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, userTokenOptions(individualTool))
}

func userTokenOptions(individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute impersonationtokens domain action.", Tags: []string{"user", "token"},
		OpenWorld:      true,
		OwnerPackage:   "impersonationtokens",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	if meta, ok := userTokenActionMeta[individualTool]; ok {
		applyActionMeta(&options, meta)
	}
	switch individualTool {
	case "gitlab_list_impersonation_tokens":
		// The route takes access_token_params, whose sort is a field and a
		// direction in one value, never asc or desc
		// (lib/api/helpers/personal_access_tokens_helpers.rb:32 at
		// v19.6.1-ee, issue 1670). Without this override the central sort
		// enum would publish asc and desc, which GitLab's finder ignores.
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("state", "all", "active", "inactive"),
			toolutil.SchemaEnumOverride("sort",
				"created_asc", "created_desc", "expires_asc", "expires_desc",
				"last_used_asc", "last_used_desc", "name_asc", "name_desc"),
		}
	case "gitlab_create_impersonation_token", "gitlab_create_personal_access_token":
		// POST /users/:user_id/personal_access_tokens holds scopes to
		// Gitlab::Auth.all_available_scopes, and the impersonation route
		// declares no values and refuses anything else with the model's own
		// validation (app/models/personal_access_token.rb:257 at
		// v19.7.0-ee), so both publish the same set.
		options.InputSchemaOverrides = append(tokengrantdata.SchemaOverrides(),
			toolutil.SchemaItemsEnumOverride("scopes", toolutil.PersonalAccessTokenScopes()...))
	}
	return options
}

// applyActionMeta overwrites the option fields the entry names and leaves the
// rest as the caller built them. The contract is per field rather than all or
// nothing: an entry that fills only some of them keeps the generic usage, the
// tool's own alias and whatever related actions the caller already set, so a
// half-filled entry degrades to the generic surface instead of publishing an
// empty one, which is what a blanket assignment would do.
func applyActionMeta(options *toolutil.ActionSpecOptions, meta userTokenActionMetaEntry) {
	if meta.usage != "" {
		options.Usage = meta.usage
	}
	if len(meta.aliases) > 0 {
		options.Aliases = append([]string(nil), meta.aliases...)
	}
	if len(meta.related) > 0 {
		options.RelatedActions = append([]string(nil), meta.related...)
	}
	if meta.description != "" {
		options.IndividualTool.Description = meta.description
	}
}

// userTokenActionMetaEntry is the discovery metadata for one user-token action.
type userTokenActionMetaEntry struct {
	usage       string
	aliases     []string
	related     []string
	description string
}

// userTokenActionMeta maps each individual user-token tool to non-generic
// discovery metadata, including the "Returns: … See also: …" description form
// (R-META; 1:1 audit).
var userTokenActionMeta = map[string]userTokenActionMetaEntry{
	"gitlab_list_impersonation_tokens": {
		usage:       "List the impersonation tokens of a user (admin token required). Use to audit a user's impersonation tokens, optionally filtering by state, revoked, name (search) and created, expiry or last-used dates, and paginating with page and per_page.",
		aliases:     []string{"list impersonation tokens", "show user impersonation tokens", "audit impersonation tokens"},
		related:     []string{actionImpersonationTokenGet, actionImpersonationTokenCreate, actionImpersonationTokenRevoke},
		description: "List the impersonation tokens of a user. Returns: each token's id, name, active flag, scopes, revoked flag, created_at, expires_at, and last_used_at, with pagination metadata. See also: gitlab_get_impersonation_token, gitlab_create_impersonation_token, gitlab_revoke_impersonation_token.",
	},
	"gitlab_get_impersonation_token": {
		usage:       "Retrieve one impersonation token for a user by token id (admin token required). Use after listing to inspect a single token's state and scopes.",
		aliases:     []string{"get impersonation token", "show impersonation token", "fetch impersonation token"},
		related:     []string{actionImpersonationTokenList, actionImpersonationTokenRevoke},
		description: "Get a single impersonation token for a user by token id. Returns: the token's id, name, active flag, scopes, revoked flag, created_at, expires_at, and last_used_at. See also: gitlab_list_impersonation_tokens, gitlab_revoke_impersonation_token.",
	},
	"gitlab_create_impersonation_token": {
		usage:       "Create an impersonation token for a user (admin token required). Use to mint a token that can act on behalf of the target user: a classic one with scopes or a fine-grained one with granular_scopes (exactly one of the two), with an optional description and expiry.",
		aliases:     []string{"create impersonation token", "mint impersonation token", "add impersonation token", "create fine-grained impersonation token"},
		related:     []string{actionImpersonationTokenList, actionImpersonationTokenRevoke, actionUserPATCreate},
		description: "Create an impersonation token for a user with classic scopes or a fine-grained granular_scopes grant, an optional description and an optional expiry. Returns: the new token's id, name, active flag, scopes or granular scopes, description, revoked flag, created_at, expires_at, and the secret token value (shown once). See also: gitlab_list_impersonation_tokens, gitlab_revoke_impersonation_token, gitlab_create_personal_access_token.",
	},
	"gitlab_revoke_impersonation_token": {
		usage:       "Revoke (delete) an impersonation token for a user by token id (admin token required, destructive). Use to invalidate a token that should no longer be usable.",
		aliases:     []string{"revoke impersonation token", "delete impersonation token", "invalidate impersonation token"},
		related:     []string{actionImpersonationTokenList, actionImpersonationTokenGet},
		description: "Revoke an impersonation token for a user by token id. Returns: a confirmation naming the user_id and token_id with the revoked flag set. See also: gitlab_list_impersonation_tokens, gitlab_get_impersonation_token.",
	},
	"gitlab_create_personal_access_token": {
		usage:       "Create a personal access token for another user (admin token required). Use to provision a PAT on behalf of the target user: a classic one with scopes or, from GitLab 19.6, a fine-grained one with granular_scopes (exactly one of the two), with an optional description and expiry.",
		aliases:     []string{"create personal access token for user", "create user PAT", "mint user personal access token", "create fine-grained personal access token for user"},
		related:     []string{actionPersonalTokenList, actionPersonalTokenRevoke, actionImpersonationTokenCreate},
		description: "Create a personal access token for a user with classic scopes or, from GitLab 19.6, a fine-grained granular_scopes grant, an optional description, and an optional expiry. Returns: the new token's id, name, active flag, scopes or granular scopes, revoked flag, description, user_id, created_at, expires_at, and the secret token value (shown once). See also: gitlab_personal_access_token_list, gitlab_personal_access_token_revoke, gitlab_create_impersonation_token.",
	},
}
