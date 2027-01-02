// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupsaml

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	actionGroupGet           = "group.get"
	actionGroupSAMLLinkAdd   = "group.saml_link_add"
	actionGroupSAMLLinkList  = "group.saml_link_list"
	actionGroupSAMLUsersList = "group.saml_users_list"
	actionGroupSAMLIdentGet  = "group.saml_identity_get"
	actionGroupSAMLIdentList = "group.saml_identity_list"
)

// linkNeedsText is what each link action says it takes, which the license does
// not settle: GitLab refuses all four with 401 while no SAML sign-in serves the
// group (see linkRefusedHint).
const linkNeedsText = "Requires the Owner role, and SAML SSO on the top-level group or a SAML provider on the instance."

// ActionSpecs returns canonical specs for group SAML link actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		groupSAMLReadSpec("saml_link_list", toolutil.RouteAction(client, List), "gitlab_group_saml_link_list"),
		groupSAMLReadSpec("saml_link_get", toolutil.RouteAction(client, Get), "gitlab_group_saml_link_get"),
		groupSAMLReadSpec("saml_users_list", toolutil.RouteAction(client, SAMLUsersList), "gitlab_group_saml_users_list"),
		groupSAMLCreateSpec("saml_link_add", toolutil.RouteAction(client, Add), "gitlab_group_saml_link_add"),
		groupSAMLDeleteSpec("saml_link_delete", toolutil.DestructiveVoidAction(client, Delete), "gitlab_group_saml_link_delete"),
		groupSAMLReadSpec("saml_identity_list", toolutil.RouteAction(client, ListIdentities), "gitlab_group_saml_identity_list"),
		groupSAMLReadSpec("saml_identity_get", toolutil.RouteAction(client, GetIdentity).WrapNamedNotFound("SAML Identity", []string{samlIdentityHint}, "group_id", paramUID), "gitlab_group_saml_identity_get"),
		groupSAMLIdentityUpdateSpec(toolutil.DestructiveAction(client, UpdateIdentity)),
		groupSAMLDeleteSpec("saml_identity_delete", toolutil.DestructiveVoidAction(client, DeleteIdentity), "gitlab_group_saml_identity_delete"),
	}
}

func groupSAMLReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, groupSAMLOptions(individualTool))
}

func groupSAMLCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, groupSAMLOptions(individualTool))
}

func groupSAMLDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, groupSAMLOptions(individualTool))
}

// groupSAMLIdentityUpdateSpec is the update of a SAML identity's external
// UID, classified destructive so every call is confirmed first. It edits
// rather than deletes, but what it replaces is the external identity the
// account signs in with, the change the users package confirms before
// modify_user replaces provider or extern_uid: a call steered by a prompt
// injection could point a member's identity at an identity provider account
// the attacker controls, and the UID it replaced cannot be read back.
func groupSAMLIdentityUpdateSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	options := groupSAMLOptions("gitlab_group_saml_identity_update")
	options.Destructive = true
	return toolutil.NewUpdateActionSpec("saml_identity_update", route, options)
}

func groupSAMLOptions(individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Manage a group's SAML group links and SAML-provisioned users (Premium/Ultimate).", Tags: []string{"group", "saml"},
		RelatedActions: []string{actionGroupGet, actionGroupSAMLLinkList, actionGroupSAMLUsersList},
		Edition:        "premium",
		OpenWorld:      true,
		OwnerPackage:   "groupsaml",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}

	switch individualTool {
	case "gitlab_group_saml_link_list":
		options.Usage = "List the SAML group links configured on a group (Premium/Ultimate). Use to see which SAML group names map to access levels. To list the actual users provisioned through SAML SSO, use group.saml_users_list instead. " + linkNeedsText
		options.Aliases = []string{"list saml links", "show group saml links", "saml group mappings"}
		options.RelatedActions = []string{actionGroupGet, actionGroupSAMLLinkAdd, actionGroupSAMLUsersList}
		options.IndividualTool.Description = "List a GitLab group's SAML group links. " + linkNeedsText + " Returns: each link's SAML group name, access level, and provider. See also: gitlab_group_saml_users_list, gitlab_group_saml_link_add, gitlab_group_get."
	case "gitlab_group_saml_users_list":
		options.Usage = "List the users provisioned via SAML SSO for a top-level group (Premium/Ultimate). Use when the user asks which accounts came in through the group's SAML SSO, distinct from group SAML *links* (which map SAML group names to access levels)."
		options.Aliases = []string{"saml users", "list saml provisioned users", "group saml sso users", "users from saml sso", "saml account list"}
		options.RelatedActions = []string{actionGroupSAMLLinkList, "group.members", actionGroupGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"group_id": {
				SemanticRole:     "scope_group",
				ValueSource:      "Top-level group numeric ID or full path with SAML SSO configured.",
				ExampleBinding:   `params.group_id:"my-org"`,
				CommonConfusions: []string{"Only top-level groups with SAML SSO have SAML users. One without it returns nothing, and GitLab refuses a subgroup.", "This lists users, not the SAML group links. Use group.saml_link_list for the link mappings."},
			},
			"username": {
				ValueSource:    "Exact username to filter to a single SAML user.",
				ExampleBinding: `params.username:"jdoe"`,
			},
		}
		options.IndividualTool.Description = "List SAML SSO-provisioned users of a top-level GitLab group, with offset pagination. Returns: matching users with full profile (id, username, name, state, email, identities, scim_identities, custom_attributes, created_by) plus pagination metadata. See also: gitlab_group_saml_link_list, gitlab_group_members_list, gitlab_group_get."
	case "gitlab_group_saml_link_get":
		options.Usage = "Get a single SAML group link on a group by its SAML group name (Premium/Ultimate). Use to inspect the access level and provider for one specific SAML SSO group mapping rather than listing them all. When several links share the name, set provider to say which. " + linkNeedsText
		options.Aliases = []string{"get saml link", "show one saml group mapping", "inspect saml group link", "fetch saml sso mapping"}
		options.RelatedActions = []string{actionGroupSAMLLinkList, actionGroupSAMLLinkAdd, "group.saml_link_delete"}
		options.IndividualTool.Description = "Get one SAML group link of a GitLab group by SAML group name. " + linkNeedsText + " Returns: the link's SAML group name, access level, and provider. See also: gitlab_group_saml_link_list, gitlab_group_saml_link_add, gitlab_group_saml_link_delete."
	case "gitlab_group_saml_link_add":
		options.Usage = "Add a SAML group link mapping a SAML group name to an access level (Premium/Ultimate). " + linkNeedsText
		options.Aliases = []string{"add saml link", "create group saml mapping", "link saml group"}
		options.RelatedActions = []string{actionGroupSAMLLinkList, actionGroupSAMLUsersList, "group.saml_link_delete"}
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.GroupAccessLevels.SchemaOverride("access_level")}
	case "gitlab_group_saml_link_delete":
		options.Usage = "Delete a SAML group link from a group by its SAML group name (Premium/Ultimate). Removes the mapping between a SAML SSO group and its access level. Existing members are not removed. When several links share the name, set provider to say which one goes. " + linkNeedsText
		options.Aliases = []string{"delete saml link", "remove group saml mapping", "unlink saml group", "drop saml sso mapping"}
		options.RelatedActions = []string{actionGroupSAMLLinkList, "group.saml_link_get", actionGroupSAMLLinkAdd}
		options.IndividualTool.Description = "Delete a SAML group link from a GitLab group by SAML group name. " + linkNeedsText + " Returns: a confirmation that the SAML group mapping was removed (members are not deleted). See also: gitlab_group_saml_link_list, gitlab_group_saml_link_get, gitlab_group_saml_link_add."
	case "gitlab_group_saml_identity_list":
		options.Usage = "List the SAML identities of a top-level group with SAML SSO (Premium/Ultimate): each member's user ID and the external UID the identity provider knows them by. Requires the Owner role. A group without SAML SSO answers with an error."
		options.Aliases = []string{"list saml identities", "group saml extern uids", "who is linked through saml", "saml identity mapping"}
		options.RelatedActions = []string{actionGroupSAMLIdentGet, "group.saml_identity_update", actionGroupSAMLUsersList}
		options.IndividualTool.Description = "List a top-level GitLab group's SAML identities (Premium/Ultimate). Returns: each identity's extern_uid, user_id and active flag. See also: gitlab_group_saml_identity_get, gitlab_group_saml_identity_update."
	case "gitlab_group_saml_identity_get":
		options.Usage = "Get one SAML identity of a top-level group by its external UID, the extern_uid group.saml_identity_list answers (Premium/Ultimate). Requires the Owner role."
		options.Aliases = []string{"get saml identity", "show saml extern uid", "find saml identity by uid"}
		options.RelatedActions = []string{actionGroupSAMLIdentList, "group.saml_identity_update", "group.saml_identity_delete"}
		options.IndividualTool.Description = "Get one SAML identity of a GitLab group by external UID (Premium/Ultimate). Returns: the identity's extern_uid, user_id and active flag. See also: gitlab_group_saml_identity_list, gitlab_group_saml_identity_update."
	case "gitlab_group_saml_identity_update":
		options.Usage = "Change the external UID of a top-level group's SAML identity, named by its current uid, to extern_uid, for example after the identity provider renamed the user (Premium/Ultimate). Requires the Owner role. Destructive: from then on the identity provider account with the new extern_uid signs in as the user, and the UID it replaces cannot be read back, so confirm the user and the new UID with the user first."
		options.Aliases = []string{"update saml identity", "change saml extern uid", "relink saml identity"}
		options.RelatedActions = []string{actionGroupSAMLIdentGet, actionGroupSAMLIdentList}
		options.IndividualTool.Description = "Update the external UID of a GitLab group's SAML identity (Premium/Ultimate). Returns: the identity with its new extern_uid and user_id. See also: gitlab_group_saml_identity_get, gitlab_group_saml_identity_list."
	case "gitlab_group_saml_identity_delete":
		options.Usage = "Delete a top-level group's SAML identity by its external UID, unlinking the user from the identity provider (Premium/Ultimate). Destructive: the user signs in through SSO again to relink. Requires the Owner role."
		options.Aliases = []string{"delete saml identity", "unlink saml user", "remove saml extern uid"}
		options.RelatedActions = []string{actionGroupSAMLIdentList, actionGroupSAMLIdentGet}
		options.IndividualTool.Description = "Delete a GitLab group's SAML identity by external UID (Premium/Ultimate). Returns: a deletion confirmation. See also: gitlab_group_saml_identity_list, gitlab_group_saml_identity_get."
	}

	return options
}
