// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupldap

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	actionGroupGet          = "group.get"
	actionGroupLDAPLinkAdd  = "group.ldap_link_add"
	actionGroupLDAPLinkList = "group.ldap_link_list"
	actionGroupLDAPSync     = "group.ldap_sync"
	actionGroupLDAPLinkDel  = "group.ldap_link_delete"
)

// ActionSpecs returns canonical specs for group LDAP link actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		groupLDAPReadSpec("ldap_link_list", toolutil.RouteAction(client, List), "gitlab_group_ldap_link_list"),
		groupLDAPCreateSpec("ldap_link_add", toolutil.RouteAction(client, Add), "gitlab_group_ldap_link_add"),
		groupLDAPCreateSpec("ldap_sync", toolutil.RouteAction(client, Sync), "gitlab_group_ldap_sync"),
		groupLDAPDeleteSpec("ldap_link_delete", toolutil.DestructiveVoidAction(client, DeleteWithCNOrFilter), "gitlab_group_ldap_link_delete"),
		groupLDAPDeleteSpec("ldap_link_delete_for_provider", toolutil.DestructiveVoidAction(client, DeleteForProvider), "gitlab_group_ldap_link_delete_for_provider"),
		groupLDAPDeleteSpec("ldap_link_delete_by_cn", toolutil.DestructiveVoidAction(client, DeleteByCN), "gitlab_group_ldap_link_delete_by_cn"),
		groupLDAPReadSpec("ldap_group_list", toolutil.RouteAction(client, ListLDAPGroups), "gitlab_group_ldap_group_list"),
		groupLDAPReadSpec("ldap_group_list_for_provider", toolutil.RouteAction(client, ListLDAPGroupsForProvider), "gitlab_group_ldap_group_list_for_provider"),
	}
}

func groupLDAPReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, groupLDAPOptions(individualTool))
}

func groupLDAPCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, groupLDAPOptions(individualTool))
}

func groupLDAPDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, groupLDAPOptions(individualTool))
}

func groupLDAPOptions(individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Manage a group's LDAP group links (Premium/Ultimate).", Tags: []string{"group", "ldap"},
		RelatedActions: []string{actionGroupGet, actionGroupLDAPLinkList, actionGroupLDAPSync},
		Edition:        "premium",
		OpenWorld:      true,
		OwnerPackage:   "groupldap",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}

	switch individualTool {
	case "gitlab_group_ldap_link_list":
		options.Usage = "List the LDAP group links configured on a group (Premium/Ultimate). Use to see which LDAP CNs/filters and providers map to the group before adding, deleting, or syncing links."
		options.Aliases = []string{"list ldap links", "show group ldap links", "ldap group mappings"}
		options.RelatedActions = []string{actionGroupGet, actionGroupLDAPLinkAdd, actionGroupLDAPSync}
		options.IndividualTool.Description = "List a GitLab group's LDAP group links. Returns: each link's CN/filter, provider, and access level. See also: gitlab_group_ldap_link_add, gitlab_group_ldap_sync, gitlab_group_get."
	case "gitlab_group_ldap_link_add":
		options.Usage = "Add an LDAP group link to a group by CN or filter (Premium/Ultimate). Send exactly one of cn or filter, not both: GitLab refuses a link that names both or neither. After adding links you can trigger group.ldap_sync to apply membership immediately."
		options.Aliases = []string{"add ldap link", "create group ldap mapping", "link ldap group"}
		options.RelatedActions = []string{actionGroupLDAPLinkList, actionGroupLDAPSync, actionGroupLDAPLinkDel}
		// group_access is numeric only here (the handler passes the integer
		// through unchanged), and the route declares
		// values_with_minimal_access, so a closed integer enum is accurate.
		// It offered 0 as well, which the route refuses (issue 1280).
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.LDAPGroupLinkAccessLevels.SchemaOverride("group_access"),
			// GitLab declares exactly_one_of :cn, :filter on this route.
			toolutil.SchemaOneOfRequired("cn", "filter"),
		}
		options.IndividualTool.Description = "Add an LDAP group link to a GitLab group by CN or filter (Premium/Ultimate). Send exactly one of cn or filter, not both. Returns: the created link with its CN/filter, provider, access level, and member role ID. See also: gitlab_group_ldap_link_list, gitlab_group_ldap_sync, gitlab_group_ldap_link_delete."
	case "gitlab_group_ldap_sync":
		options.Usage = "Trigger an LDAP synchronization for a group's LDAP group links (Premium/Ultimate). Use after adding or editing LDAP links, or when group membership looks stale, to reconcile members against LDAP now. The API accepts the request and runs the sync asynchronously in the background."
		options.Aliases = []string{"sync ldap", "synchronize group ldap", "trigger ldap sync", "refresh ldap membership", "reconcile ldap members"}
		options.RelatedActions = []string{actionGroupLDAPLinkList, actionGroupLDAPLinkAdd, actionGroupGet}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"group_id": {
				SemanticRole:     "scope_group",
				ValueSource:      "Group numeric ID or full path whose LDAP links are synced.",
				ExampleBinding:   `params.group_id:"my-org/platform"`,
				CommonConfusions: []string{"Sync is asynchronous: a success response means the job was queued, not that membership is already updated."},
			},
		}
		options.IndividualTool.Description = "Trigger an asynchronous LDAP sync for a GitLab group's LDAP links. Returns: a confirmation that the sync was queued. See also: gitlab_group_ldap_link_list, gitlab_group_ldap_link_add, gitlab_group_get."
	case "gitlab_group_ldap_link_delete":
		options.Usage = "Delete an LDAP group link from a group by CN or filter and the LDAP provider (Premium/Ultimate). Send exactly one of cn or filter, not both, with the provider: the same ones used to create the link. Trigger group.ldap_sync afterwards to reconcile membership."
		options.Aliases = []string{"delete ldap link", "remove group ldap mapping", "unlink ldap group"}
		options.RelatedActions = []string{actionGroupLDAPLinkList, actionGroupLDAPLinkAdd, actionGroupLDAPSync}
		// GitLab declares exactly_one_of :cn, :filter on this route too.
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.SchemaOneOfRequired("cn", "filter")}
		options.IndividualTool.Description = "Delete a GitLab group's LDAP link by CN or filter (Premium/Ultimate). Send exactly one of cn or filter, not both. Returns: a success confirmation. See also: gitlab_group_ldap_link_list, gitlab_group_ldap_link_add, gitlab_group_ldap_sync."
	case "gitlab_group_ldap_link_delete_for_provider":
		options.Usage = "Delete an LDAP group link for a specific provider by CN (Premium/Ultimate). Use when the same CN is linked through more than one LDAP provider and only one provider's link should be removed."
		options.Aliases = []string{"delete ldap link for provider", "remove ldap mapping for provider", "unlink ldap group for provider"}
		options.RelatedActions = []string{actionGroupLDAPLinkList, actionGroupLDAPLinkDel, actionGroupLDAPSync}
		options.IndividualTool.Description = "Delete a GitLab group's LDAP link for a specific provider by CN (Premium/Ultimate). Returns: a success confirmation. See also: gitlab_group_ldap_link_list, gitlab_group_ldap_link_delete, gitlab_group_ldap_sync."
	case "gitlab_group_ldap_link_delete_by_cn":
		options.Usage = "Delete a group's LDAP group link named by its common name alone, whatever its provider (Premium/Ultimate). GitLab keeps this route for older clients. A link created with a filter has no cn: delete it with group.ldap_link_delete. Trigger group.ldap_sync afterwards to reconcile membership."
		options.Aliases = []string{"delete ldap link by cn", "remove ldap link by common name", "unlink ldap cn"}
		options.RelatedActions = []string{actionGroupLDAPLinkList, actionGroupLDAPLinkDel, actionGroupLDAPSync}
		options.IndividualTool.Description = "Delete a GitLab group's LDAP link by its common name alone (Premium/Ultimate). Returns: a success confirmation. See also: gitlab_group_ldap_link_list, gitlab_group_ldap_link_delete, gitlab_group_ldap_sync."
	case "gitlab_group_ldap_group_list":
		options.Usage = "List up to 20 groups of the LDAP directory of the first LDAP server the instance configures, the only provider this route searches (use group.ldap_group_list_for_provider for another), optionally filtered by a common-name prefix in search, to find the cn a group LDAP link names (Premium/Ultimate). Requires administrator access, or any signed-in user while the instance setting allow_group_owners_to_manage_ldap is on, and an LDAP server configured on the instance: without one GitLab fails with 500."
		options.Aliases = []string{"list ldap groups", "search ldap directory groups", "find ldap group cn", "ldap directory groups"}
		options.RelatedActions = []string{actionGroupLDAPLinkAdd, "group.ldap_group_list_for_provider", actionGroupLDAPLinkList}
		options.IndividualTool.Description = "List up to 20 groups of the first configured LDAP provider's directory (Premium/Ultimate, administrator). Returns: each LDAP group's cn. See also: gitlab_group_ldap_group_list_for_provider, gitlab_group_ldap_link_add."
	case "gitlab_group_ldap_group_list_for_provider":
		options.Usage = "List up to 20 groups of one LDAP provider's directory, named as the instance configures it (such as ldapmain), optionally filtered by a common-name prefix in search, to find the cn a group LDAP link names (Premium/Ultimate). Requires administrator access, or any signed-in user while the instance setting allow_group_owners_to_manage_ldap is on: a provider the instance does not configure makes GitLab fail with 500."
		options.Aliases = []string{"list ldap groups for provider", "search one ldap provider groups", "ldap provider directory groups"}
		options.RelatedActions = []string{actionGroupLDAPLinkAdd, "group.ldap_group_list", actionGroupLDAPLinkList}
		options.IndividualTool.Description = "List up to 20 groups of one LDAP provider's directory (Premium/Ultimate, administrator). Returns: the provider and each LDAP group's cn. See also: gitlab_group_ldap_group_list, gitlab_group_ldap_link_add."
	}

	return options
}
