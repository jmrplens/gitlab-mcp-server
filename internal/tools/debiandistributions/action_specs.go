// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package debiandistributions

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ownerPackage is this package, the owner every spec names.
const ownerPackage = "debiandistributions"

// The action names the specs declare and the individual tools they project
// to, named domain first as every new action is.
const (
	nameList        = "debian_distribution_list"
	nameGet         = "debian_distribution_get"
	nameKeyGet      = "debian_distribution_key_get"
	nameCreate      = "debian_distribution_create"
	nameUpdate      = "debian_distribution_update"
	nameDelete      = "debian_distribution_delete"
	nameGroupList   = "group_debian_distribution_list"
	nameGroupGet    = "group_debian_distribution_get"
	nameGroupKeyGet = "group_debian_distribution_key_get"
	nameGroupCreate = "group_debian_distribution_create"
	nameGroupUpdate = "group_debian_distribution_update"
	nameGroupDelete = "group_debian_distribution_delete"

	toolList        = "gitlab_package_debian_distribution_list"
	toolGet         = "gitlab_package_debian_distribution_get"
	toolKeyGet      = "gitlab_package_debian_distribution_key_get"
	toolCreate      = "gitlab_package_debian_distribution_create"
	toolUpdate      = "gitlab_package_debian_distribution_update"
	toolDelete      = "gitlab_package_debian_distribution_delete"
	toolGroupList   = "gitlab_package_group_debian_distribution_list"
	toolGroupGet    = "gitlab_package_group_debian_distribution_get"
	toolGroupKeyGet = "gitlab_package_group_debian_distribution_key_get"
	toolGroupCreate = "gitlab_package_group_debian_distribution_create"
	toolGroupUpdate = "gitlab_package_group_debian_distribution_update"
	toolGroupDelete = "gitlab_package_group_debian_distribution_delete"
)

// packageDomain is the catalog domain the twelve actions join, the prefix of
// their canonical IDs.
const packageDomain = "package."

// The canonical IDs of the twelve actions, which the hints and the related
// actions name.
const (
	actionList        = packageDomain + nameList
	actionGet         = packageDomain + nameGet
	actionKeyGet      = packageDomain + nameKeyGet
	actionCreate      = packageDomain + nameCreate
	actionUpdate      = packageDomain + nameUpdate
	actionDelete      = packageDomain + nameDelete
	actionGroupList   = packageDomain + nameGroupList
	actionGroupGet    = packageDomain + nameGroupGet
	actionGroupKeyGet = packageDomain + nameGroupKeyGet
	actionGroupCreate = packageDomain + nameGroupCreate
	actionGroupUpdate = packageDomain + nameGroupUpdate
	actionGroupDelete = packageDomain + nameGroupDelete
)

// ActionSpecs returns the canonical specs of the Debian distribution
// actions of a project and of a group, projected into every surface by the
// action catalog (ADR-0004). All twelve are Free.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		toolutil.NewReadActionSpec(nameList, toolutil.RouteAction(client, ListProject), options(nameList, toolList)),
		toolutil.NewReadActionSpec(nameGet, toolutil.RouteAction(client, GetProject), options(nameGet, toolGet)),
		toolutil.NewReadActionSpec(nameKeyGet, toolutil.RouteAction(client, KeyProject), options(nameKeyGet, toolKeyGet)),
		toolutil.NewCreateActionSpec(nameCreate, toolutil.RouteAction(client, CreateProject), options(nameCreate, toolCreate)),
		toolutil.NewUpdateActionSpec(nameUpdate, toolutil.RouteAction(client, UpdateProject), options(nameUpdate, toolUpdate)),
		toolutil.NewDeleteActionSpec(nameDelete, toolutil.DestructiveVoidAction(client, DeleteProject), options(nameDelete, toolDelete)),
		toolutil.NewReadActionSpec(nameGroupList, toolutil.RouteAction(client, ListGroup), options(nameGroupList, toolGroupList)),
		toolutil.NewReadActionSpec(nameGroupGet, toolutil.RouteAction(client, GetGroup), options(nameGroupGet, toolGroupGet)),
		toolutil.NewReadActionSpec(nameGroupKeyGet, toolutil.RouteAction(client, KeyGroup), options(nameGroupKeyGet, toolGroupKeyGet)),
		toolutil.NewCreateActionSpec(nameGroupCreate, toolutil.RouteAction(client, CreateGroup), options(nameGroupCreate, toolGroupCreate)),
		toolutil.NewUpdateActionSpec(nameGroupUpdate, toolutil.RouteAction(client, UpdateGroup), options(nameGroupUpdate, toolGroupUpdate)),
		toolutil.NewDeleteActionSpec(nameGroupDelete, toolutil.DestructiveVoidAction(client, DeleteGroup), options(nameGroupDelete, toolGroupDelete)),
	}
}

// specMeta is the discovery metadata of one action: what it is for, the
// phrases a caller asks for it with, the actions beside it, and the
// individual tool's description.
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
		Tags:           []string{"package", "debian"},
		Usage:          m.usage,
		RelatedActions: m.related,
		OpenWorld:      true,
		OwnerPackage:   ownerPackage,
		IndividualTool: toolutil.IndividualToolSpec{Name: tool, Title: toolutil.TitleFromName(tool), Description: m.description},
	}
}

// flagNote is the sentence every usage ends with: both halves of the API sit
// behind a feature flag that is off by default.
const flagNote = " GitLab serves it only while the debian_packages feature flag is on (debian_group_packages for a group), which it is not by default, and answers 404 otherwise."

// metadata is the discovery metadata of each action, the project's six and
// the group's six.
var metadata = map[string]specMeta{
	nameList: {
		usage:       "List the Debian distributions of a project, the repositories apt reads its packages from, filtered by codename or any other attribute given, a page at a time." + flagNote,
		aliases:     []string{"list debian distributions", "project apt distributions", "debian repository codenames", "show debian suites of project"},
		related:     []string{actionGet, actionCreate, actionGroupList},
		description: "List the Debian distributions of a project. Returns: each distribution's id, codename, suite, origin, label, version, description, validity, components and architectures, with pagination. See also: gitlab_package_debian_distribution_get, gitlab_package_debian_distribution_create.",
	},
	nameGet: {
		usage:       "Read one Debian distribution of a project by its codename." + flagNote,
		aliases:     []string{"get debian distribution", "show debian distribution", "read apt distribution", "debian codename details"},
		related:     []string{actionList, actionKeyGet, actionUpdate},
		description: "Get one Debian distribution of a project by codename. Returns: its id, codename, suite, origin, label, version, description, validity, components and architectures. See also: gitlab_package_debian_distribution_list, gitlab_package_debian_distribution_key_get.",
	},
	nameKeyGet: {
		usage:       "Read the ASCII-armored public key GitLab signs a project distribution's Release file with, which apt needs to trust the repository. GitLab answers 404 for a distribution it holds no key for." + flagNote,
		aliases:     []string{"debian distribution signing key", "get apt repository key", "debian release gpg key", "download distribution key.asc"},
		related:     []string{actionGet, actionList},
		description: "Get the public signing key of a project's Debian distribution. Returns: the codename and the ASCII-armored public key. See also: gitlab_package_debian_distribution_get.",
	},
	nameCreate: {
		usage:       "Create a Debian distribution in a project, given its codename and optionally its suite, origin, label, version, description, validity in seconds (at least 86400), components and architectures. GitLab generates its signing key. Requires the Developer role." + flagNote,
		aliases:     []string{"create debian distribution", "add apt distribution", "new debian codename", "set up debian repository"},
		related:     []string{actionList, actionUpdate, actionKeyGet},
		description: "Create a Debian distribution in a project. Returns: the created distribution with its components and architectures. See also: gitlab_package_debian_distribution_update, gitlab_package_debian_distribution_list.",
	},
	nameUpdate: {
		usage:       "Change the attributes of a project's Debian distribution named by its codename, which itself cannot change. A field left out stays as it is, and components and architectures given replace the lists." + flagNote,
		aliases:     []string{"update debian distribution", "edit apt distribution", "change debian suite", "set debian distribution components"},
		related:     []string{actionGet, actionCreate, actionDelete},
		description: "Update a project's Debian distribution. Returns: the updated distribution. See also: gitlab_package_debian_distribution_get, gitlab_package_debian_distribution_delete.",
	},
	nameDelete: {
		usage:       "Permanently delete a project's Debian distribution named by its codename, with its signing key and the indexes apt reads. Destructive. Requires the Maintainer role." + flagNote,
		aliases:     []string{"delete debian distribution", "remove apt distribution", "drop debian codename", "destroy debian repository distribution"},
		related:     []string{actionList, actionCreate},
		description: "Delete a project's Debian distribution. Returns: a deletion confirmation. See also: gitlab_package_debian_distribution_list, gitlab_package_debian_distribution_create.",
	},
	nameGroupList: {
		usage:       "List the Debian distributions of a group, which serve the packages of its projects to apt, filtered by codename or any other attribute given, a page at a time." + flagNote,
		aliases:     []string{"list group debian distributions", "group apt distributions", "group debian repository codenames", "show debian suites of group"},
		related:     []string{actionGroupGet, actionGroupCreate, actionList},
		description: "List the Debian distributions of a group. Returns: each distribution's id, codename, suite, origin, label, version, description, validity, components and architectures, with pagination. See also: gitlab_package_group_debian_distribution_get, gitlab_package_debian_distribution_list.",
	},
	nameGroupGet: {
		usage:       "Read one Debian distribution of a group by its codename." + flagNote,
		aliases:     []string{"get group debian distribution", "show group debian distribution", "read group apt distribution", "group debian codename details"},
		related:     []string{actionGroupList, actionGroupKeyGet, actionGroupUpdate},
		description: "Get one Debian distribution of a group by codename. Returns: its id, codename, suite, origin, label, version, description, validity, components and architectures. See also: gitlab_package_group_debian_distribution_list, gitlab_package_group_debian_distribution_key_get.",
	},
	nameGroupKeyGet: {
		usage:       "Read the ASCII-armored public key GitLab signs a group distribution's Release file with, which apt needs to trust the repository. GitLab answers 404 for a distribution it holds no key for." + flagNote,
		aliases:     []string{"group debian distribution signing key", "get group apt repository key", "group debian release gpg key", "download group distribution key.asc"},
		related:     []string{actionGroupGet, actionGroupList},
		description: "Get the public signing key of a group's Debian distribution. Returns: the codename and the ASCII-armored public key. See also: gitlab_package_group_debian_distribution_get.",
	},
	nameGroupCreate: {
		usage:       "Create a Debian distribution in a group, given its codename and optionally its suite, origin, label, version, description, validity in seconds (at least 86400), components and architectures. GitLab generates its signing key. Requires the Developer role." + flagNote,
		aliases:     []string{"create group debian distribution", "add group apt distribution", "new group debian codename", "set up group debian repository"},
		related:     []string{actionGroupList, actionGroupUpdate, actionGroupKeyGet},
		description: "Create a Debian distribution in a group. Returns: the created distribution with its components and architectures. See also: gitlab_package_group_debian_distribution_update, gitlab_package_group_debian_distribution_list.",
	},
	nameGroupUpdate: {
		usage:       "Change the attributes of a group's Debian distribution named by its codename, which itself cannot change. A field left out stays as it is, and components and architectures given replace the lists." + flagNote,
		aliases:     []string{"update group debian distribution", "edit group apt distribution", "change group debian suite", "set group debian distribution components"},
		related:     []string{actionGroupGet, actionGroupCreate, actionGroupDelete},
		description: "Update a group's Debian distribution. Returns: the updated distribution. See also: gitlab_package_group_debian_distribution_get, gitlab_package_group_debian_distribution_delete.",
	},
	nameGroupDelete: {
		usage:       "Permanently delete a group's Debian distribution named by its codename, with its signing key and the indexes apt reads. Destructive. Requires the Maintainer role." + flagNote,
		aliases:     []string{"delete group debian distribution", "remove group apt distribution", "drop group debian codename", "destroy group debian repository distribution"},
		related:     []string{actionGroupList, actionGroupCreate},
		description: "Delete a group's Debian distribution. Returns: a deletion confirmation. See also: gitlab_package_group_debian_distribution_list, gitlab_package_group_debian_distribution_create.",
	},
}
