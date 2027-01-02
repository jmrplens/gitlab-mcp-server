// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package enterpriseusers

import (
	"context"
	"fmt"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	actionEnterpriseUserDelete     = "enterprise_user.delete"
	actionEnterpriseUserDisable2FA = "enterprise_user.disable_2fa"
	actionEnterpriseUserGet        = "enterprise_user.get"
	actionEnterpriseUserList       = "enterprise_user.list"
	actionEnterpriseUserUpdate     = "enterprise_user.update"
)

// ActionSpecs returns canonical specs for enterprise user actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		enterpriseUserListSpec(client),
		enterpriseUserGetSpec(client),
		enterpriseUserUpdateSpec(client),
		enterpriseUserDisable2FASpec(client),
		enterpriseUserDestructiveSpec("delete", toolutil.DestructiveAction(client, DeleteOutput), "gitlab_delete_enterprise_user"),
	}
}

// Disable2FAOutput disables two-factor authentication and returns the canonical success message shape.
func Disable2FAOutput(ctx context.Context, client *gitlabclient.Client, input Disable2FAInput) (toolutil.VoidOutput, error) {
	if err := Disable2FA(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: "success", Message: fmt.Sprintf("Disabled 2FA for enterprise user %d in group %s.", input.UserID, input.GroupID)}, nil
}

// DeleteOutput deletes an enterprise user and returns the canonical success message shape.
func DeleteOutput(ctx context.Context, client *gitlabclient.Client, input DeleteInput) (toolutil.DeleteOutput, error) {
	if err := Delete(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: "success", Message: fmt.Sprintf("Successfully deleted enterprise user %d from group %s.", input.UserID, input.GroupID)}, nil
}

func enterpriseUserListSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	const individualTool = "gitlab_list_enterprise_users"
	options := enterpriseUserOptions(individualTool)
	options.Usage = "List the enterprise users managed by a top-level group's enterprise namespace. Use filters such as username, search, active, blocked, two_factor, created_after/created_before, plus offset pagination."
	options.Aliases = []string{individualTool, "list enterprise users", "show enterprise users", "browse enterprise users"}
	options.RelatedActions = []string{actionEnterpriseUserGet, actionEnterpriseUserUpdate, actionEnterpriseUserDisable2FA, actionEnterpriseUserDelete}
	options.IndividualTool.Description = "List enterprise users for a top-level group with filtering and pagination. Returns: enterprise users with full profile fields (identities, SCIM identities, custom attributes, sign-in metadata, license seat usage) and pagination metadata. See also: gitlab_get_enterprise_user, gitlab_disable_2fa_enterprise_user, gitlab_delete_enterprise_user."
	options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		toolutil.SchemaEnumOverride("two_factor", "enabled", "disabled"),
	}
	return toolutil.NewReadActionSpec("list", toolutil.RouteAction(client, List), options)
}

func enterpriseUserGetSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	const individualTool = "gitlab_get_enterprise_user"
	options := enterpriseUserOptions(individualTool)
	options.Usage = "Get one enterprise user by group_id plus user_id. Use after a list result or when the prompt already names a concrete enterprise user."
	options.Aliases = []string{individualTool, "get enterprise user", "show enterprise user details", "fetch enterprise user"}
	options.RelatedActions = []string{actionEnterpriseUserList, actionEnterpriseUserUpdate, actionEnterpriseUserDisable2FA, actionEnterpriseUserDelete}
	options.IndividualTool.Description = "Get a single enterprise user by group_id and user_id. Returns: the full user profile (identities, SCIM identities, custom attributes, sign-in metadata, admin/auditor flags, license seat usage, and web URL). See also: gitlab_list_enterprise_users, gitlab_disable_2fa_enterprise_user, gitlab_delete_enterprise_user."
	return toolutil.NewReadActionSpec("get", toolutil.RouteAction(client, Get), options)
}

func enterpriseUserDestructiveSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := enterpriseUserOptions(individualTool)
	options.Usage = "Delete an enterprise user from the group's enterprise namespace. Use hard_delete to permanently remove the user instead of soft-deleting. This action is irreversible."
	options.Aliases = []string{individualTool, "delete enterprise user", "remove enterprise user", "destroy enterprise user", "drop enterprise user"}
	options.RelatedActions = []string{actionEnterpriseUserGet, actionEnterpriseUserList, actionEnterpriseUserDisable2FA}
	options.IndividualTool.Description = "Delete an enterprise user, optionally with hard_delete. Returns: a success confirmation naming the user and group. See also: gitlab_get_enterprise_user, gitlab_list_enterprise_users, gitlab_disable_2fa_enterprise_user."
	return toolutil.NewDeleteActionSpec(name, route, options)
}

// enterpriseUserUpdateSpec builds the update of an enterprise user's
// attributes. GitLab accepts a request naming none of them and changes
// nothing, so the schema asks for at least one and the handler refuses a call
// naming none before it sends anything.
func enterpriseUserUpdateSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	const individualTool = "gitlab_enterprise_user_update"
	options := enterpriseUserOptions(individualTool)
	options.Usage = "Update an enterprise user's name, email, projects_limit or can_create_group by group_id plus user_id. Provide at least one of them. The email must belong to one of the top-level group's verified domains, and GitLab applies it without asking the user to confirm it."
	options.Aliases = []string{individualTool, "update enterprise user", "edit enterprise user", "rename enterprise user", "change enterprise user email", "set enterprise user project limit"}
	options.RelatedActions = []string{actionEnterpriseUserGet, actionEnterpriseUserList, actionEnterpriseUserDisable2FA}
	options.IndividualTool.Description = "Update an enterprise user's name, email, project limit or group creation permission. Returns: the updated user profile. See also: gitlab_get_enterprise_user, gitlab_list_enterprise_users."
	options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		toolutil.SchemaAnyOfRequired("name", "email", "projects_limit", "can_create_group"),
		toolutil.SchemaPropertyOverride("projects_limit", map[string]any{"minimum": 0}),
	}
	return toolutil.NewUpdateActionSpec("update", toolutil.RouteAction(client, Update), options)
}

func enterpriseUserDisable2FASpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := enterpriseUserOptions("gitlab_disable_2fa_enterprise_user")
	options.Usage = "Disable two-factor authentication for an enterprise user by group_id plus user_id. Use when a user is locked out of 2FA and the group administrator must reset it."
	options.Aliases = []string{"gitlab_disable_2fa_enterprise_user", "disable 2fa enterprise user", "reset enterprise user two-factor", "reset enterprise user 2fa", "unlock enterprise user"}
	options.RelatedActions = []string{actionEnterpriseUserGet, actionEnterpriseUserList, actionEnterpriseUserDelete}
	options.IndividualTool.Description = "Disable two-factor authentication for an enterprise user. Returns: a success confirmation naming the user and group. See also: gitlab_get_enterprise_user, gitlab_list_enterprise_users, gitlab_delete_enterprise_user."
	return toolutil.NewDeleteActionSpec("disable_2fa", toolutil.DestructiveAction(client, Disable2FAOutput), options)
}

func enterpriseUserOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute enterpriseusers domain action.", Tags: []string{"enterprise_user"},
		OpenWorld:      true,
		Edition:        "premium",
		OwnerPackage:   "enterpriseusers",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
}
