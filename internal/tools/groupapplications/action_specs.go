// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupapplications

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ownerPackage is this package, the owner every spec names.
const ownerPackage = "groupapplications"

// The action names the specs declare, the individual tools they project to,
// and the canonical IDs the hints and related actions name.
const (
	nameList   = "application_list"
	nameGet    = "application_get"
	nameCreate = "application_create"
	nameUpdate = "application_update"
	nameDelete = "application_delete"

	toolList   = "gitlab_group_application_list"
	toolGet    = "gitlab_group_application_get"
	toolCreate = "gitlab_group_application_create"
	toolUpdate = "gitlab_group_application_update"
	toolDelete = "gitlab_group_application_delete"

	// groupDomain prefixes the action IDs, which the catalog aggregates into
	// the group group.
	groupDomain = "group."

	actionList   = groupDomain + nameList
	actionGet    = groupDomain + nameGet
	actionCreate = groupDomain + nameCreate
	actionUpdate = groupDomain + nameUpdate
	actionDelete = groupDomain + nameDelete
)

// ActionSpecs returns the canonical specs of a group's OAuth application
// actions, which join the gitlab_group catalog group. All five are Free.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		toolutil.NewReadActionSpec(nameList, toolutil.RouteAction(client, List), options(nameList, toolList)),
		toolutil.NewReadActionSpec(nameGet, toolutil.RouteAction(client, Get).WrapNamedNotFound("Group Application", []string{hintApplication}, paramGroupID, paramAppID), options(nameGet, toolGet)),
		toolutil.NewCreateActionSpec(nameCreate, toolutil.RouteAction(client, Create), options(nameCreate, toolCreate)),
		toolutil.NewUpdateActionSpec(nameUpdate, toolutil.RouteAction(client, Update), options(nameUpdate, toolUpdate)),
		toolutil.NewDeleteActionSpec(nameDelete, toolutil.DestructiveVoidAction(client, Delete), options(nameDelete, toolDelete)),
	}
}

// specMeta is the discovery metadata of one action.
type specMeta struct {
	usage       string
	aliases     []string
	related     []string
	description string
}

// options builds the spec options of one action from its metadata.
func options(name, tool string) toolutil.ActionSpecOptions {
	m := metadata[name]
	return toolutil.ActionSpecOptions{
		Aliases:        append([]string{tool}, m.aliases...),
		Tags:           []string{"group", "application", "oauth"},
		Usage:          m.usage,
		RelatedActions: m.related,
		OpenWorld:      true,
		OwnerPackage:   ownerPackage,
		IndividualTool: toolutil.IndividualToolSpec{Name: tool, Title: toolutil.TitleFromName(tool), Description: m.description},
	}
}

// ownerNote is the sentence every usage ends with.
const ownerNote = " Requires the group's Owner role and GitLab 19.6 or later."

// metadata is the discovery metadata of each action.
var metadata = map[string]specMeta{
	nameList: {
		usage:       "List the OAuth applications a group owns, a page at a time: each one's numeric id, OAuth client application_id, name, callback URL, scopes and whether it is confidential. The secret is never listed." + ownerNote,
		aliases:     []string{"list group oauth applications", "group oauth apps", "show group applications", "group owned oauth clients"},
		related:     []string{actionGet, actionCreate, "admin.application_list"},
		description: "List the OAuth applications a GitLab group owns. Returns: each application's id, OAuth application_id, name, callback URL, confidential flag and scopes, with pagination. See also: gitlab_group_application_get, gitlab_group_application_create.",
	},
	nameGet: {
		usage:       "Get one OAuth application a group owns by its numeric id, the id group.application_list answers, not its OAuth client application_id string." + ownerNote,
		aliases:     []string{"get group oauth application", "show group application", "read group oauth client"},
		related:     []string{actionList, actionUpdate, actionDelete},
		description: "Get one OAuth application a GitLab group owns. Returns: the application's id, OAuth application_id, name, callback URL, confidential flag and scopes. See also: gitlab_group_application_list, gitlab_group_application_update.",
	},
	nameCreate: {
		usage:       "Create an OAuth application owned by a group, with a name, a redirect URI and space-separated scopes, optionally not confidential. The answer shows the application's secret once: store it, since no other action returns it." + ownerNote,
		aliases:     []string{"create group oauth application", "register group oauth client", "new group application", "add oauth app to group"},
		related:     []string{actionList, actionUpdate},
		description: "Create an OAuth application owned by a GitLab group. Returns: the application's id, OAuth application_id, name, callback URL, scopes and its secret, shown once. See also: gitlab_group_application_list, gitlab_group_application_update.",
	},
	nameUpdate: {
		usage:       "Rename an OAuth application a group owns or replace its scopes, named by its numeric id. GitLab changes only the name and the scopes." + ownerNote,
		aliases:     []string{"update group oauth application", "rename group application", "change group application scopes"},
		related:     []string{actionGet, actionList, actionDelete},
		description: "Update the name or scopes of an OAuth application a GitLab group owns. Returns: the updated application's id, name, callback URL and scopes. See also: gitlab_group_application_get, gitlab_group_application_delete.",
	},
	nameDelete: {
		usage:       "Delete an OAuth application a group owns, named by its numeric id. Destructive: every token the application issued stops working." + ownerNote,
		aliases:     []string{"delete group oauth application", "remove group application", "revoke group oauth client"},
		related:     []string{actionList, actionGet},
		description: "Delete an OAuth application a GitLab group owns. Returns: a deletion confirmation. See also: gitlab_group_application_list.",
	},
}
