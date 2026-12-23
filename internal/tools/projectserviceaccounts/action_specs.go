// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projectserviceaccounts

import (
	"fmt"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ActionSpecs returns canonical specs for project service account actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		projectServiceAccountReadSpec("service_account_list", toolutil.RouteAction(client, List), "gitlab_project_service_account_list"),
		projectServiceAccountReadSpec("service_account_get", projectServiceAccountGetRoute(client), "gitlab_project_service_account_get"),
		projectServiceAccountCreateSpec("service_account_create", toolutil.RouteAction(client, Create), "gitlab_project_service_account_create"),
		projectServiceAccountUpdateSpec("service_account_update", toolutil.RouteAction(client, Update), "gitlab_project_service_account_update"),
		projectServiceAccountDeleteSpec("service_account_delete", toolutil.DestructiveVoidAction(client, Delete), "gitlab_project_service_account_delete"),
		projectServiceAccountReadSpec("service_account_pat_list", toolutil.RouteAction(client, ListPATs), "gitlab_project_service_account_pat_list"),
		projectServiceAccountCreateSpec("service_account_pat_create", toolutil.RouteAction(client, CreatePAT), "gitlab_project_service_account_pat_create"),
		projectServiceAccountRotateSpec("service_account_pat_rotate", toolutil.RouteAction(client, RotatePAT), "gitlab_project_service_account_pat_rotate"),
		projectServiceAccountDeleteSpec("service_account_pat_revoke", toolutil.DestructiveVoidAction(client, RevokePAT), "gitlab_project_service_account_pat_revoke"),
	}
}

// projectServiceAccountGetRoute answers GitLab's 404 with a not-found result
// naming the account and the project, rather than with an error.
func projectServiceAccountGetRoute(client *gitlabclient.Client) toolutil.ActionRoute {
	return toolutil.RouteAction(client, Get).WrapNotFound(func(params map[string]any) any {
		return serviceAccountNotFoundOutput{Identifier: fmt.Sprintf("ID %s in project %s",
			toolutil.ParamText(params["service_account_id"]), toolutil.ParamText(params["project_id"]))}
	})
}

func projectServiceAccountReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, projectServiceAccountOptions(name, individualTool))
}

func projectServiceAccountCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, projectServiceAccountOptions(name, individualTool))
}

// projectServiceAccountRotateSpec is a create that asks for confirmation.
// GitLab revokes the rotated token in the same request and no call brings it
// back, which is what service_account_pat_revoke does and why that one is
// destructive: whatever runs as the service account with the old value stops
// authenticating at once. Only the destructive bit is added. The constructor
// stays the create's, since a rotation repeated issues another token.
func projectServiceAccountRotateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := projectServiceAccountOptions(name, individualTool)
	options.Destructive = true
	return toolutil.NewCreateActionSpec(name, route, options)
}

func projectServiceAccountUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, projectServiceAccountOptions(name, individualTool))
}

func projectServiceAccountDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, projectServiceAccountOptions(name, individualTool))
}

func projectServiceAccountOptions(actionName, individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases:        projectServiceAccountAliases(actionName),
		Tags:           projectServiceAccountTags(actionName),
		Usage:          "Use for GitLab project service accounts and their personal access tokens. Available on all tiers (Free, Premium, Ultimate). Requires sufficient project permissions.",
		RelatedActions: []string{"project.get", "project.members"},
		OpenWorld:      true,
		OwnerPackage:   "projectserviceaccounts",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool), Description: projectServiceAccountDescription(actionName)},
	}
	if actionName == "service_account_pat_rotate" || actionName == "service_account_pat_revoke" {
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"token_id": {
				SemanticRole:     "access_token",
				ValueSource:      "Project service account personal access token ID returned by service_account_pat_list or service_account_pat_create.",
				CommonConfusions: []string{"Do not use service_account_id as token_id. token_id identifies the personal access token itself."},
			},
		}
	}
	if actionName == "service_account_create" || actionName == "service_account_update" {
		options.Usage += " Omit email unless the task gives an explicit valid email address."
	}
	if actionName == "service_account_get" {
		options.Usage = "Get one project service account by its user ID. Needs GitLab 19.4 or later, which is where GitLab mounts the route. On an older instance, read the account from project.service_account_list. " + options.Usage
	}
	if actionName == "service_account_list" {
		// GET /projects/:id/service_accounts orders by id or username
		// (lib/api/project_service_accounts.rb:92 at v19.6.1-ee, issue 1670).
		options.InputSchemaOverrides = append(options.InputSchemaOverrides,
			toolutil.SchemaEnumOverride("order_by", "id", "username"))
	}
	if actionName == "service_account_pat_create" {
		options.InputSchemaOverrides = append(options.InputSchemaOverrides,
			toolutil.SchemaItemsEnumOverride("scopes", toolutil.PersonalAccessTokenScopes()...))
	}
	if actionName == "service_account_pat_list" {
		// https://docs.gitlab.com/api/service_accounts/#list-all-personal-access-tokens-for-a-project-service-account
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("state", "all", "active", "inactive"),
			// The route sorts by a named order rather than a direction, so
			// the central sort enum, asc and desc, would refuse every order
			// it takes and admit two it ignores. The enum is the eight
			// orders the route documents (access_token_params in
			// lib/api/helpers/personal_access_tokens_helpers.rb), as on the
			// access token lists. The finder applies any key of
			// PersonalAccessToken.simple_sorts, which also holds nine orders
			// it inherits from Sortable and GitLab does not document
			// (id_asc, id_desc, created_at_asc, created_at_desc,
			// created_date, updated_asc, updated_desc, updated_at_asc and
			// updated_at_desc), although the documentation's own example
			// sends id_desc.
			toolutil.SchemaEnumOverride("sort",
				"created_asc", "created_desc", "expires_asc", "expires_desc",
				"last_used_asc", "last_used_desc", "name_asc", "name_desc"),
		}
	}
	if actionName == "service_account_pat_rotate" {
		options.Usage += " Destructive: the current token stops working at once and only the new value returned here works from then on, so confirm with the user first."
	}
	if actionName == "service_account_pat_create" || actionName == "service_account_pat_rotate" {
		options.Usage += " Omit expires_at unless the task gives an explicit expiry date. If provided, use YYYY-MM-DD within the instance maximum token lifetime."
	}
	return options
}

func projectServiceAccountDescription(actionName string) string {
	switch actionName {
	case "service_account_list":
		return "List GitLab project service accounts. Returns: paginated project service account records. See also: gitlab_project_get, gitlab_project_service_account_create, gitlab_project_service_account_pat_list."
	case "service_account_get":
		return "Get one GitLab project service account by its user ID (GitLab 19.4 or later). Returns: the project service account object. See also: gitlab_project_service_account_list, gitlab_project_service_account_update, gitlab_project_service_account_pat_list."
	case "service_account_create":
		return "Create a GitLab project service account. Returns: the created project service account object. See also: gitlab_project_service_account_list, gitlab_project_service_account_update, gitlab_project_service_account_pat_create."
	case "service_account_update":
		return "Update a GitLab project service account. Returns: the updated project service account object. See also: gitlab_project_service_account_list, gitlab_project_service_account_delete."
	case "service_account_delete":
		return "Delete a GitLab project service account. Returns: a success status confirming deletion. See also: gitlab_project_service_account_list, gitlab_project_service_account_update."
	case "service_account_pat_list":
		return "List personal access tokens for a GitLab project service account. Returns: paginated token records. See also: gitlab_project_service_account_list, gitlab_project_service_account_pat_create, gitlab_project_service_account_pat_revoke."
	case "service_account_pat_create":
		return "Create a personal access token for a GitLab project service account. Returns: the created token record and token value when GitLab returns it. See also: gitlab_project_service_account_pat_list, gitlab_project_service_account_pat_rotate."
	case "service_account_pat_rotate":
		return "Rotate a personal access token for a GitLab project service account. Requires confirmation. Returns: the rotated token record and token value when GitLab returns it. See also: gitlab_project_service_account_pat_list, gitlab_project_service_account_pat_revoke."
	case "service_account_pat_revoke":
		return "Revoke a personal access token for a GitLab project service account. Returns: a success status confirming revocation. See also: gitlab_project_service_account_pat_list, gitlab_project_service_account_pat_create."
	default:
		return "Manage GitLab project service accounts. Returns: project service account data or operation status. See also: gitlab_project_get."
	}
}

func projectServiceAccountTags(actionName string) []string {
	tags := []string{"project", "service-account"}
	switch actionName {
	case "service_account_pat_list", "service_account_pat_create", "service_account_pat_rotate", "service_account_pat_revoke":
		tags = append(tags, "service-account-pat")
	}
	return tags
}

func projectServiceAccountAliases(actionName string) []string {
	var aliases []string
	switch actionName {
	case "service_account_list":
		aliases = append(aliases, "project service account list", "list project service accounts", "show project service accounts", "browse project service accounts")
	case "service_account_get":
		aliases = append(aliases, "project service account get", "get project service account", "show project service account", "retrieve project service account")
	case "service_account_create":
		aliases = append(aliases, "project service account create", "create project service account", "new project service account", "provision project service account")
	case "service_account_update":
		aliases = append(aliases, "project service account update", "update project service account", "edit project service account", "modify project service account")
	case "service_account_delete":
		aliases = append(aliases, "project service account delete", "delete project service account", "remove project service account", "destroy project service account")
	case "service_account_pat_list":
		aliases = append(aliases, projectServiceAccountPATAliases("list")...)
	case "service_account_pat_create":
		aliases = append(aliases, projectServiceAccountPATAliases("create")...)
	case "service_account_pat_rotate":
		aliases = append(aliases, projectServiceAccountPATAliases("rotate")...)
	case "service_account_pat_revoke":
		aliases = append(aliases, projectServiceAccountPATAliases("revoke")...)
	}
	return aliases
}

func projectServiceAccountPATAliases(verb string) []string {
	return []string{
		"project service account personal access token " + verb,
		verb + " project service account personal access tokens",
		verb + " project service account personal access token",
		"project service account pat " + verb,
		verb + " token for project service account",
	}
}
