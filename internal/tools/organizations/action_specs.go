// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package organizations

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ownerPackage is this package, the owner every spec names.
const ownerPackage = "organizations"

// The action names the specs declare and the individual tools they project
// to, named domain first as every new action is.
const (
	nameCreate             = "organization_create"
	nameDelete             = "organization_delete"
	nameUserList           = "organization_user_list"
	nameUserAdd            = "organization_user_add"
	nameUserUpdate         = "organization_user_update"
	nameUserRemove         = "organization_user_remove"
	nameRestore            = "organization_restore"
	nameTransferUsers      = "organization_transfer_users"
	nameArtifactCentralGet = "organization_artifact_central_get"

	toolCreate             = "gitlab_group_organization_create"
	toolDelete             = "gitlab_group_organization_delete"
	toolUserList           = "gitlab_group_organization_user_list"
	toolUserAdd            = "gitlab_group_organization_user_add"
	toolUserUpdate         = "gitlab_group_organization_user_update"
	toolUserRemove         = "gitlab_group_organization_user_remove"
	toolRestore            = "gitlab_admin_organization_restore"
	toolTransferUsers      = "gitlab_admin_organization_transfer_users"
	toolArtifactCentralGet = "gitlab_group_organization_artifact_central_get"
)

// The canonical IDs of the actions, which the hints and the related actions
// name: the two an administrator calls in gitlab_admin, and the others in the
// gitlab_group catalog group.
const (
	groupDomain              = "group."
	actionCreate             = groupDomain + nameCreate
	actionDelete             = groupDomain + nameDelete
	actionUserList           = groupDomain + nameUserList
	actionUserAdd            = groupDomain + nameUserAdd
	actionUserUpdate         = groupDomain + nameUserUpdate
	actionUserRemove         = groupDomain + nameUserRemove
	actionArtifactCentralGet = groupDomain + nameArtifactCentralGet
	actionRestore            = "admin." + nameRestore
	actionTransferUsers      = "admin." + nameTransferUsers
)

// artifactCentralSpec is the spec of the Artifact Central read, the one
// organization action that needs a paid tier.
func artifactCentralSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	spec := toolutil.NewReadActionSpec(nameArtifactCentralGet, toolutil.RouteAction(client, GetArtifactCentral), options(nameArtifactCentralGet, toolArtifactCentralGet))
	spec.Edition = "premium"
	return spec
}

// ActionSpecs returns the canonical specs of the organization actions any
// caller can make, which join the gitlab_group catalog group. All are Free
// but the Artifact Central read, which is Premium.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		artifactCentralSpec(client),
		toolutil.NewCreateActionSpec(nameCreate, toolutil.RouteAction(client, Create), options(nameCreate, toolCreate)),
		toolutil.NewDeleteActionSpec(nameDelete, toolutil.DestructiveVoidAction(client, Delete), options(nameDelete, toolDelete)),
		toolutil.NewReadActionSpec(nameUserList, toolutil.RouteAction(client, ListUsers), options(nameUserList, toolUserList)),
		toolutil.NewCreateActionSpec(nameUserAdd, toolutil.RouteAction(client, AddUser), options(nameUserAdd, toolUserAdd)),
		toolutil.NewUpdateActionSpec(nameUserUpdate, toolutil.RouteAction(client, UpdateUser), options(nameUserUpdate, toolUserUpdate)),
		toolutil.NewDeleteActionSpec(nameUserRemove, toolutil.DestructiveVoidAction(client, RemoveUser), options(nameUserRemove, toolUserRemove)),
	}
}

// AdminActionSpecs returns the canonical specs of the two organization
// actions only an administrator can make, which join the gitlab_admin
// catalog group. Both are Free.
func AdminActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		toolutil.NewUpdateActionSpec(nameRestore, toolutil.RouteAction(client, Restore), options(nameRestore, toolRestore)),
		toolutil.NewDeleteActionSpec(nameTransferUsers, toolutil.DestructiveVoidAction(client, TransferUsers), options(nameTransferUsers, toolTransferUsers)),
	}
}

// specMeta is the discovery metadata of one action.
type specMeta struct {
	usage       string
	aliases     []string
	related     []string
	description string
	overrides   []toolutil.InputSchemaOverride
}

// options builds the spec options of one action from its metadata.
func options(name, tool string) toolutil.ActionSpecOptions {
	m := metadata[name]
	return toolutil.ActionSpecOptions{
		Aliases:              append([]string{tool}, m.aliases...),
		Tags:                 []string{"organization"},
		Usage:                m.usage,
		RelatedActions:       m.related,
		InputSchemaOverrides: m.overrides,
		OpenWorld:            true,
		OwnerPackage:         ownerPackage,
		IndividualTool:       toolutil.IndividualToolSpec{Name: tool, Title: toolutil.TitleFromName(tool), Description: m.description},
	}
}

// accessLevelOverride constrains an access_level param to the two levels an
// organization user holds.
func accessLevelOverride() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("access_level", userAccessLevels...)}
}

// experimentNote is the sentence the user actions end with: GitLab marks
// the organization user routes an experiment.
const experimentNote = " GitLab marks the organization user API an experiment, added in 19.6."

// metadata is the discovery metadata of each action.
var metadata = map[string]specMeta{
	nameCreate: {
		usage:       "Create an organization, the level above top-level groups, with a name, a unique path and optionally a description, a visibility and an avatar. GitLab creates organizations only on GitLab.com: a self-managed instance refuses every caller with 403.",
		aliases:     []string{"create organization", "new gitlab organization", "add organization", "set up organization"},
		related:     []string{actionUserList, actionUserAdd, actionDelete},
		description: "Create a GitLab organization (GitLab.com only). Returns: the organization's id, uuid, name, path, description, visibility, web URL and timestamps. See also: gitlab_group_organization_user_list, gitlab_group_organization_delete.",
		// POST /organizations declares private and public for visibility
		// (lib/api/organizations.rb:29 at v19.6.1-ee) and refuses internal,
		// which the central visibility enum offers (issue 1670).
		overrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("visibility", "private", "public"),
		},
	},
	nameDelete: {
		usage:       "Soft-delete an organization by its ID. Destructive: an administrator can restore it with admin.organization_restore. Only an owner of the organization can delete it, and the default organization (ID 1) cannot be deleted.",
		aliases:     []string{"delete organization", "remove organization", "soft delete organization", "drop organization"},
		related:     []string{actionRestore, actionCreate},
		description: "Soft-delete a GitLab organization. Returns: a deletion confirmation. See also: gitlab_admin_organization_restore, gitlab_group_organization_create.",
	},
	nameUserList: {
		usage:       "List the users of an organization with their username, whether each is a bot, and the access level each holds (default or owner), ordered by order_by and sort, a page at a time by cursor. On a self-managed instance every user belongs to the default organization, ID 1." + experimentNote,
		aliases:     []string{"list organization users", "organization members", "who is in the organization", "organization owners"},
		related:     []string{actionUserUpdate, actionUserAdd, actionUserRemove, actionArtifactCentralGet},
		description: "List the users of a GitLab organization. Returns: each user's id, username, bot flag and access level, with pagination by next_page_token. See also: gitlab_group_organization_user_update, gitlab_group_organization_user_add.",
		overrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("order_by", "id"),
			toolutil.SchemaEnumOverride("sort", "asc", "desc"),
		},
	},
	nameUserAdd: {
		usage:       "Add a user, by username, to an organization with an access level (default or owner). A user belongs to one organization, so on a self-managed instance, where every user is in the default organization, GitLab refuses with 400. Requires the organization's owner role." + experimentNote,
		aliases:     []string{"add user to organization", "invite user to organization", "organization add member", "grant organization access"},
		related:     []string{actionUserList, actionUserUpdate, actionTransferUsers},
		description: "Add a user to a GitLab organization. Returns: the user's id, username, bot flag and access level. See also: gitlab_group_organization_user_list, gitlab_admin_organization_transfer_users.",
		overrides:   accessLevelOverride(),
	},
	nameUserUpdate: {
		usage:       "Change the access level (default or owner) a user holds in an organization, naming the user by the ID group.organization_user_list answers. Requires the organization's owner role or administrator access." + experimentNote,
		aliases:     []string{"update organization user", "make organization owner", "change organization access level", "demote organization owner"},
		related:     []string{actionUserList, actionUserRemove},
		description: "Update a user's access level in a GitLab organization. Returns: the user's id, username, bot flag and new access level. See also: gitlab_group_organization_user_list, gitlab_group_organization_user_remove.",
		overrides:   accessLevelOverride(),
	},
	nameUserRemove: {
		usage:       "Remove a user from an organization by user ID. Destructive. GitLab refuses to remove a user from their home organization, which on a self-managed instance is the default one for every user. Requires the organization's owner role." + experimentNote,
		aliases:     []string{"remove user from organization", "delete organization user", "organization remove member", "revoke organization access"},
		related:     []string{actionUserList, actionUserAdd},
		description: "Remove a user from a GitLab organization. Returns: a removal confirmation. See also: gitlab_group_organization_user_list, gitlab_group_organization_user_add.",
	},
	nameArtifactCentralGet: {
		usage:       "Get the Artifact Central of an organization: its UUID, slug, status and when it was provisioned. Artifact Central is GitLab's organization-level store of packages and images, named Artifact Registry before 19.7, and not the container or package registry of a project. Needs GitLab 19.7 or later, where it is a beta an instance has to enable and GitLab marks its API an experiment.",
		aliases:     []string{"artifact central", "artifact registry of an organization", "organization artifact central status", "is artifact central activated"},
		related:     []string{actionUserList},
		description: "Get the Artifact Central of a GitLab organization (Premium, GitLab 19.7 or later). Returns: its id, slug, status and creation time. See also: gitlab_group_organization_user_list.",
	},
	nameRestore: {
		usage:       "Restore an organization that group.organization_delete soft-deleted, by its ID. Administrator only. GitLab answers 400 for an organization that is not soft-deleted.",
		aliases:     []string{"restore organization", "undelete organization", "recover deleted organization", "bring back organization"},
		related:     []string{actionDelete, actionUserList},
		description: "Restore a soft-deleted GitLab organization (administrator). Returns: the restored organization's id, name, path and visibility. See also: gitlab_group_organization_delete.",
	},
	nameTransferUsers: {
		usage:       "Move up to 50 users, by ID, into an organization, out of the one they are in. Destructive. Administrator only. GitLab answers 400 when the users are already in the target organization, which on a self-managed instance is the default one for everybody.",
		aliases:     []string{"transfer users to organization", "move users between organizations", "bulk move organization users", "migrate users organization"},
		related:     []string{actionUserList, actionUserAdd},
		description: "Transfer users into a GitLab organization (administrator). Returns: a transfer confirmation. See also: gitlab_group_organization_user_list.",
	},
}
