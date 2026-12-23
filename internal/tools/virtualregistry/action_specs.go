// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ActionSpecs returns the canonical specs of the virtual registry actions.
// Every one is Premium (doc/api/container_virtual_registries.md,
// maven_virtual_registries.md and virtual_registries_cleanup_policies.md;
// the npm routes are the packages_virtual_registry feature's, the Maven
// ones' license), which the catalog group's tier states as well.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		readSpec("container_registry_list", toolutil.RouteAction(client, ListContainerRegistries), toolContainerRegistryList),
		createSpec("container_registry_create", toolutil.RouteAction(client, CreateContainerRegistry), toolContainerRegistryCreate),
		readSpec("container_registry_get", toolutil.RouteAction(client, GetContainerRegistry), toolContainerRegistryGet),
		updateSpec("container_registry_update", toolutil.RouteVoidAction(client, UpdateContainerRegistry), toolContainerRegistryUpdate),
		deleteSpec("container_registry_delete", toolutil.DestructiveVoidAction(client, DeleteContainerRegistry), toolContainerRegistryDelete),
		deleteSpec("container_registry_purge_cache", toolutil.DestructiveVoidAction(client, PurgeContainerRegistryCache), toolContainerRegistryPurgeCache),
		readSpec("container_registry_upstream_list", toolutil.RouteAction(client, ListContainerRegistryUpstreams), toolContainerRegistryUpstreamList),
		createSpec("container_registry_upstream_add", toolutil.RouteAction(client, AssociateContainerUpstream), toolContainerRegistryUpstreamAdd),
		updateSpec("container_registry_upstream_move", toolutil.RouteVoidAction(client, MoveContainerUpstream), toolContainerRegistryUpstreamMove),
		deleteSpec("container_registry_upstream_remove", toolutil.DestructiveVoidAction(client, DisassociateContainerUpstream), toolContainerRegistryUpstreamRemove),
		readSpec("container_upstream_list", toolutil.RouteAction(client, ListContainerUpstreams), toolContainerUpstreamList),
		createSpec("container_upstream_create", toolutil.RouteAction(client, CreateContainerUpstream), toolContainerUpstreamCreate),
		readSpec("container_upstream_get", toolutil.RouteAction(client, GetContainerUpstream), toolContainerUpstreamGet),
		updateSpec("container_upstream_update", toolutil.RouteVoidAction(client, UpdateContainerUpstream), toolContainerUpstreamUpdate),
		deleteSpec("container_upstream_delete", toolutil.DestructiveVoidAction(client, DeleteContainerUpstream), toolContainerUpstreamDelete),
		deleteSpec("container_upstream_purge_cache", toolutil.DestructiveVoidAction(client, PurgeContainerUpstreamCache), toolContainerUpstreamPurgeCache),
		testSpec("container_upstream_test", toolutil.RouteAction(client, TestContainerUpstream), toolContainerUpstreamTest),
		testSpec("container_upstream_test_url", toolutil.RouteAction(client, TestContainerUpstreamURL), toolContainerUpstreamTestURL),
		readSpec("container_cache_entry_list", toolutil.RouteAction(client, ListContainerCacheEntries), toolContainerCacheEntryList),
		deleteSpec("container_cache_entry_delete", toolutil.DestructiveVoidAction(client, DeleteContainerCacheEntry), toolContainerCacheEntryDelete),

		readSpec("maven_registry_list", toolutil.RouteAction(client, ListMavenRegistries), toolMavenRegistryList),
		createSpec("maven_registry_create", toolutil.RouteAction(client, CreateMavenRegistry), toolMavenRegistryCreate),
		readSpec("maven_registry_get", toolutil.RouteAction(client, GetMavenRegistry), toolMavenRegistryGet),
		updateSpec("maven_registry_update", toolutil.RouteVoidAction(client, UpdateMavenRegistry), toolMavenRegistryUpdate),
		deleteSpec("maven_registry_delete", toolutil.DestructiveVoidAction(client, DeleteMavenRegistry), toolMavenRegistryDelete),
		deleteSpec("maven_registry_purge_cache", toolutil.DestructiveVoidAction(client, PurgeMavenRegistryCache), toolMavenRegistryPurgeCache),
		readSpec("maven_registry_upstream_list", toolutil.RouteAction(client, ListMavenRegistryUpstreams), toolMavenRegistryUpstreamList),
		createSpec("maven_registry_upstream_add", toolutil.RouteAction(client, AssociateMavenUpstream), toolMavenRegistryUpstreamAdd),
		updateSpec("maven_registry_upstream_move", toolutil.RouteVoidAction(client, MoveMavenUpstream), toolMavenRegistryUpstreamMove),
		deleteSpec("maven_registry_upstream_remove", toolutil.DestructiveVoidAction(client, DisassociateMavenUpstream), toolMavenRegistryUpstreamRemove),
		readSpec("maven_upstream_list", toolutil.RouteAction(client, ListMavenUpstreams), toolMavenUpstreamList),
		createSpec("maven_upstream_create", toolutil.RouteAction(client, CreateMavenUpstream), toolMavenUpstreamCreate),
		readSpec("maven_upstream_get", toolutil.RouteAction(client, GetMavenUpstream), toolMavenUpstreamGet),
		updateSpec("maven_upstream_update", toolutil.RouteVoidAction(client, UpdateMavenUpstream), toolMavenUpstreamUpdate),
		deleteSpec("maven_upstream_delete", toolutil.DestructiveVoidAction(client, DeleteMavenUpstream), toolMavenUpstreamDelete),
		deleteSpec("maven_upstream_purge_cache", toolutil.DestructiveVoidAction(client, PurgeMavenUpstreamCache), toolMavenUpstreamPurgeCache),
		testSpec("maven_upstream_test", toolutil.RouteAction(client, TestMavenUpstream), toolMavenUpstreamTest),
		readSpec("maven_upstream_test_stored", toolutil.RouteAction(client, TestMavenUpstreamStored), toolMavenUpstreamTestStored),
		testSpec("maven_upstream_test_url", toolutil.RouteAction(client, TestMavenUpstreamURL), toolMavenUpstreamTestURL),
		createSpec("maven_local_upstream_create", toolutil.RouteAction(client, CreateMavenLocalUpstream), toolMavenLocalUpstreamCreate),
		readSpec("maven_local_upstream_get", toolutil.RouteAction(client, GetMavenLocalUpstream), toolMavenLocalUpstreamGet),
		updateSpec("maven_local_upstream_update", toolutil.RouteVoidAction(client, UpdateMavenLocalUpstream), toolMavenLocalUpstreamUpdate),
		deleteSpec("maven_local_upstream_delete", toolutil.DestructiveVoidAction(client, DeleteMavenLocalUpstream), toolMavenLocalUpstreamDelete),
		readSpec("maven_cache_entry_list", toolutil.RouteAction(client, ListMavenCacheEntries), toolMavenCacheEntryList),
		deleteSpec("maven_cache_entry_delete", toolutil.DestructiveVoidAction(client, DeleteMavenCacheEntry), toolMavenCacheEntryDelete),
		readSpec("maven_download", toolutil.RouteAction(client, DownloadMavenFile), toolMavenDownload),

		readSpec("npm_registry_list", toolutil.RouteAction(client, ListNpmRegistries), toolNpmRegistryList),
		createSpec("npm_registry_create", toolutil.RouteAction(client, CreateNpmRegistry), toolNpmRegistryCreate),
		readSpec("npm_registry_get", toolutil.RouteAction(client, GetNpmRegistry), toolNpmRegistryGet),
		updateSpec("npm_registry_update", toolutil.RouteVoidAction(client, UpdateNpmRegistry), toolNpmRegistryUpdate),
		deleteSpec("npm_registry_delete", toolutil.DestructiveVoidAction(client, DeleteNpmRegistry), toolNpmRegistryDelete),
		deleteSpec("npm_registry_purge_cache", toolutil.DestructiveVoidAction(client, PurgeNpmRegistryCache), toolNpmRegistryPurgeCache),
		createSpec("npm_registry_upstream_add", toolutil.RouteAction(client, AssociateNpmUpstream), toolNpmRegistryUpstreamAdd),
		updateSpec("npm_registry_upstream_move", toolutil.RouteVoidAction(client, MoveNpmUpstream), toolNpmRegistryUpstreamMove),
		deleteSpec("npm_registry_upstream_remove", toolutil.DestructiveVoidAction(client, DisassociateNpmUpstream), toolNpmRegistryUpstreamRemove),
		readSpec("npm_cache_entry_list", toolutil.RouteAction(client, ListNpmCacheEntries), toolNpmCacheEntryList),
		deleteSpec("npm_cache_entry_delete", toolutil.DestructiveVoidAction(client, DeleteNpmCacheEntry), toolNpmCacheEntryDelete),

		readSpec("cleanup_policy_get", toolutil.RouteAction(client, GetCleanupPolicy), toolCleanupPolicyGet),
		createSpec("cleanup_policy_create", toolutil.RouteAction(client, CreateCleanupPolicy), toolCleanupPolicyCreate),
		updateSpec("cleanup_policy_update", toolutil.RouteAction(client, UpdateCleanupPolicy), toolCleanupPolicyUpdate),
		deleteSpec("cleanup_policy_delete", toolutil.DestructiveVoidAction(client, DeleteCleanupPolicy), toolCleanupPolicyDelete),
	}
}

// readSpec builds a read: a listing, one object, a stored upstream's test
// or a download.
func readSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, specOptions(individualTool))
}

// createSpec builds a creation.
func createSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, specOptions(individualTool))
}

// updateSpec builds a change GitLab answers without the object.
func updateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, specOptions(individualTool))
}

// deleteSpec builds a deletion, destructive because nothing brings back what
// it removes: a registry, an upstream, a cache, a cache entry, a link or a
// cleanup policy.
func deleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, specOptions(individualTool))
}

// testSpec builds a connection test sent as a POST. It stores nothing, so a
// repetition is harmless, but it stays a write rather than a read: GitLab
// authorizes each of the four with update_virtual_registry, the permission
// of a registry's writes, refuses it to a read_api token, and makes the
// instance connect to a URL, with credentials, the caller names (in place of
// the stored ones for an upstream's own test). Read-only mode and safe mode
// keep that outbound request from the instance off a session that asked for
// no side effect; the stored upstream's GET test stays a read.
func testSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := specOptions(individualTool)
	options.Idempotent = true
	return toolutil.NewActionSpec(name, route, options)
}

// specOptions fills the metadata of one action from actionMetadata, and the
// choice of parameters it requires from requiredChoices.
func specOptions(individualTool string) toolutil.ActionSpecOptions {
	meta := actionMetadata[individualTool]
	return toolutil.ActionSpecOptions{
		Aliases:              append([]string{individualTool}, meta.aliases...),
		Tags:                 []string{"virtual_registry", "packages", meta.kind},
		Usage:                meta.usage,
		RelatedActions:       meta.related,
		ParameterGuidance:    guidanceFor(meta.params...),
		InputSchemaOverrides: requiredChoices[individualTool],
		OpenWorld:            true,
		Edition:              "premium",
		OwnerPackage:         "virtualregistry",
		IndividualTool: toolutil.IndividualToolSpec{
			Name:        individualTool,
			Title:       toolutil.TitleFromName(individualTool),
			Description: meta.description,
		},
	}
}

// requiredChoices are the parameters an action requires one or more of
// rather than each, as catalog data that find's example and the tool
// reference read. GitLab answers a body that names none of an update's
// fields with 400 (at_least_one_of) and one that names both or neither of a
// pair with 400 (exactly_one_of), and each handler refuses such a call
// first, naming the parameters.
var requiredChoices = map[string][]toolutil.InputSchemaOverride{
	toolContainerRegistryUpdate: {toolutil.SchemaAnyOfRequired("name", "description")},
	toolMavenRegistryUpdate:     {toolutil.SchemaAnyOfRequired("name", "description")},
	toolNpmRegistryUpdate:       {toolutil.SchemaAnyOfRequired("name", "description")},
	toolContainerUpstreamUpdate: {
		toolutil.SchemaAnyOfRequired("name", "description", "url", "username", "password", "cache_validity_hours"),
	},
	toolMavenUpstreamUpdate: {
		toolutil.SchemaAnyOfRequired("name", "description", "url", "username", "password", "cache_validity_hours", "metadata_cache_validity_hours"),
	},
	toolMavenLocalUpstreamUpdate: {
		toolutil.SchemaAnyOfRequired("name", "description", "cache_validity_hours", "metadata_cache_validity_hours"),
	},
	toolMavenRegistryUpstreamAdd: {toolutil.SchemaOneOfRequired("upstream_id", "local_upstream_id")},
	toolMavenLocalUpstreamCreate: {toolutil.SchemaOneOfRequired("local_group_id", "local_project_id")},
	toolCleanupPolicyCreate:      {cleanupCadenceEnum},
	toolCleanupPolicyUpdate: {
		cleanupCadenceEnum,
		toolutil.SchemaAnyOfRequired("enabled", "keep_n_days_after_download", "cadence", "notify_on_success", "notify_on_failure"),
	},
}

// cleanupCadenceEnum is the days between two runs the cleanup policy's
// create and update declare.
var cleanupCadenceEnum = toolutil.SchemaPropertyOverride("cadence", map[string]any{"enum": []any{1, 7, 14, 30, 90}})

// actionMeta is the discovery metadata of one action.
type actionMeta struct {
	kind        string
	usage       string
	aliases     []string
	related     []string
	description string
	params      []string
}

// guidanceFor returns the guidance of the identifiers an action takes.
func guidanceFor(params ...string) map[string]toolutil.ParameterGuidance {
	out := make(map[string]toolutil.ParameterGuidance, len(params))
	for _, param := range params {
		if guidance, ok := identifierGuidance[param]; ok {
			out[param] = guidance
		}
	}
	return out
}

// identifierGuidance is the guidance of every identifier the actions take.
var identifierGuidance = map[string]toolutil.ParameterGuidance{
	"group_id": {
		SemanticRole:     "group_id",
		ValueSource:      "ID or full path of a top-level group: virtual registries live on top-level groups only.",
		ExampleBinding:   `params.group_id:"my-group"`,
		CommonConfusions: []string{"A subgroup is refused. Pass the top-level group's ID or path, not a project's."},
	},
	"registry_id": {
		SemanticRole:     "virtual_registry_id",
		ValueSource:      "The id of a registry from the group's registry listing of the same kind.",
		ExampleBinding:   "params.registry_id:3",
		CommonConfusions: []string{"Container, Maven and npm registries are numbered apart: a Maven registry's ID does not name a container one."},
	},
	"upstream_id": {
		SemanticRole:     "virtual_registry_upstream_id",
		ValueSource:      "The id of an upstream from the group's upstream listing or a registry's upstream listing of the same kind.",
		ExampleBinding:   "params.upstream_id:5",
		CommonConfusions: []string{"An upstream is not the link that places it in a registry: the link's id is registry_upstream_id. A local Maven upstream has its own ID space."},
	},
	"registry_upstream_id": {
		SemanticRole:     "virtual_registry_upstream_link_id",
		ValueSource:      "The id of an entry of a registry's registry_upstreams, as the registry read or an upstream read returns them.",
		ExampleBinding:   "params.registry_upstream_id:8",
		CommonConfusions: []string{"Not the upstream's ID: removing the link keeps the upstream in the group."},
	},
	"local_upstream_id": {
		SemanticRole:     "virtual_registry_local_upstream_id",
		ValueSource:      "The id of a local Maven upstream, as the local upstream creation or the group's Maven upstream listing returns it.",
		ExampleBinding:   "params.local_upstream_id:2",
		CommonConfusions: []string{"Name a local upstream here and leave upstream_id out: exactly one of the two."},
	},
	"cache_entry_id": {
		SemanticRole:     "virtual_registry_cache_entry_id",
		ValueSource:      "The id of an entry of the upstream's cache entry listing, a base64 string.",
		ExampleBinding:   `params.cache_entry_id:"MjMgNTAw"`,
		CommonConfusions: []string{"Pass the id exactly as listed. It is not the relative path of the cached file."},
	},
}

// Notes every usage of a kind ends with: what the feature depends on.
const (
	noteContainer = " Container virtual registries are a Premium beta behind the container_virtual_registries feature flag (on by default) and need the instance's dependency proxy and a top-level group."
	noteMaven     = " Maven virtual registries are a Premium beta behind the maven_virtual_registry feature flag (on by default) and need the instance's dependency proxy and a top-level group."
	noteNpm       = " npm virtual registries are a Premium feature still in development, behind the npm_virtual_registry feature flag, which is off by default."
	noteCleanup   = " The cleanup policy needs the Owner role of a top-level group and the maven_virtual_registry feature flag, and applies to the group's container and Maven caches alike."
	noteDestroy   = " Destructive: confirm with the user first."
)

// The kinds the tags name.
const (
	kindContainer = "container"
	kindMaven     = "maven"
	kindNpm       = "npm"
	kindCleanup   = "cleanup"
)

// The individual tools of the container virtual registries, domain-first as
// every tool of the package is.
const (
	toolContainerRegistryList           = "gitlab_virtual_registry_container_registry_list"
	toolContainerRegistryCreate         = "gitlab_virtual_registry_container_registry_create"
	toolContainerRegistryGet            = "gitlab_virtual_registry_container_registry_get"
	toolContainerRegistryUpdate         = "gitlab_virtual_registry_container_registry_update"
	toolContainerRegistryDelete         = "gitlab_virtual_registry_container_registry_delete"
	toolContainerRegistryPurgeCache     = "gitlab_virtual_registry_container_registry_purge_cache"
	toolContainerRegistryUpstreamList   = "gitlab_virtual_registry_container_registry_upstream_list"
	toolContainerRegistryUpstreamAdd    = "gitlab_virtual_registry_container_registry_upstream_add"
	toolContainerRegistryUpstreamMove   = "gitlab_virtual_registry_container_registry_upstream_move"
	toolContainerRegistryUpstreamRemove = "gitlab_virtual_registry_container_registry_upstream_remove"
	toolContainerUpstreamList           = "gitlab_virtual_registry_container_upstream_list"
	toolContainerUpstreamCreate         = "gitlab_virtual_registry_container_upstream_create"
	toolContainerUpstreamGet            = "gitlab_virtual_registry_container_upstream_get"
	toolContainerUpstreamUpdate         = "gitlab_virtual_registry_container_upstream_update"
	toolContainerUpstreamDelete         = "gitlab_virtual_registry_container_upstream_delete"
	toolContainerUpstreamPurgeCache     = "gitlab_virtual_registry_container_upstream_purge_cache"
	toolContainerUpstreamTest           = "gitlab_virtual_registry_container_upstream_test"
	toolContainerUpstreamTestURL        = "gitlab_virtual_registry_container_upstream_test_url"
	toolContainerCacheEntryList         = "gitlab_virtual_registry_container_cache_entry_list"
	toolContainerCacheEntryDelete       = "gitlab_virtual_registry_container_cache_entry_delete"
)

// The individual tools of the Maven virtual registries.
const (
	toolMavenRegistryList           = "gitlab_virtual_registry_maven_registry_list"
	toolMavenRegistryCreate         = "gitlab_virtual_registry_maven_registry_create"
	toolMavenRegistryGet            = "gitlab_virtual_registry_maven_registry_get"
	toolMavenRegistryUpdate         = "gitlab_virtual_registry_maven_registry_update"
	toolMavenRegistryDelete         = "gitlab_virtual_registry_maven_registry_delete"
	toolMavenRegistryPurgeCache     = "gitlab_virtual_registry_maven_registry_purge_cache"
	toolMavenRegistryUpstreamList   = "gitlab_virtual_registry_maven_registry_upstream_list"
	toolMavenRegistryUpstreamAdd    = "gitlab_virtual_registry_maven_registry_upstream_add"
	toolMavenRegistryUpstreamMove   = "gitlab_virtual_registry_maven_registry_upstream_move"
	toolMavenRegistryUpstreamRemove = "gitlab_virtual_registry_maven_registry_upstream_remove"
	toolMavenUpstreamList           = "gitlab_virtual_registry_maven_upstream_list"
	toolMavenUpstreamCreate         = "gitlab_virtual_registry_maven_upstream_create"
	toolMavenUpstreamGet            = "gitlab_virtual_registry_maven_upstream_get"
	toolMavenUpstreamUpdate         = "gitlab_virtual_registry_maven_upstream_update"
	toolMavenUpstreamDelete         = "gitlab_virtual_registry_maven_upstream_delete"
	toolMavenUpstreamPurgeCache     = "gitlab_virtual_registry_maven_upstream_purge_cache"
	toolMavenUpstreamTest           = "gitlab_virtual_registry_maven_upstream_test"
	toolMavenUpstreamTestStored     = "gitlab_virtual_registry_maven_upstream_test_stored"
	toolMavenUpstreamTestURL        = "gitlab_virtual_registry_maven_upstream_test_url"
	toolMavenLocalUpstreamCreate    = "gitlab_virtual_registry_maven_local_upstream_create"
	toolMavenLocalUpstreamGet       = "gitlab_virtual_registry_maven_local_upstream_get"
	toolMavenLocalUpstreamUpdate    = "gitlab_virtual_registry_maven_local_upstream_update"
	toolMavenLocalUpstreamDelete    = "gitlab_virtual_registry_maven_local_upstream_delete"
	toolMavenCacheEntryList         = "gitlab_virtual_registry_maven_cache_entry_list"
	toolMavenCacheEntryDelete       = "gitlab_virtual_registry_maven_cache_entry_delete"
	toolMavenDownload               = "gitlab_virtual_registry_maven_download"
)

// The individual tools of the npm virtual registries and of the cleanup
// policy.
const (
	toolNpmRegistryList           = "gitlab_virtual_registry_npm_registry_list"
	toolNpmRegistryCreate         = "gitlab_virtual_registry_npm_registry_create"
	toolNpmRegistryGet            = "gitlab_virtual_registry_npm_registry_get"
	toolNpmRegistryUpdate         = "gitlab_virtual_registry_npm_registry_update"
	toolNpmRegistryDelete         = "gitlab_virtual_registry_npm_registry_delete"
	toolNpmRegistryPurgeCache     = "gitlab_virtual_registry_npm_registry_purge_cache"
	toolNpmRegistryUpstreamAdd    = "gitlab_virtual_registry_npm_registry_upstream_add"
	toolNpmRegistryUpstreamMove   = "gitlab_virtual_registry_npm_registry_upstream_move"
	toolNpmRegistryUpstreamRemove = "gitlab_virtual_registry_npm_registry_upstream_remove"
	toolNpmCacheEntryList         = "gitlab_virtual_registry_npm_cache_entry_list"
	toolNpmCacheEntryDelete       = "gitlab_virtual_registry_npm_cache_entry_delete"
	toolCleanupPolicyGet          = "gitlab_virtual_registry_cleanup_policy_get"
	toolCleanupPolicyCreate       = "gitlab_virtual_registry_cleanup_policy_create"
	toolCleanupPolicyUpdate       = "gitlab_virtual_registry_cleanup_policy_update"
	toolCleanupPolicyDelete       = "gitlab_virtual_registry_cleanup_policy_delete"
)

// The canonical IDs the related lists and the hints name, the container
// actions' first.
const (
	actionContainerRegistryList           = "virtual_registry.container_registry_list"
	actionContainerRegistryCreate         = "virtual_registry.container_registry_create"
	actionContainerRegistryGet            = "virtual_registry.container_registry_get"
	actionContainerRegistryUpdate         = "virtual_registry.container_registry_update"
	actionContainerRegistryPurgeCache     = "virtual_registry.container_registry_purge_cache"
	actionContainerRegistryUpstreamList   = "virtual_registry.container_registry_upstream_list"
	actionContainerRegistryUpstreamAdd    = "virtual_registry.container_registry_upstream_add"
	actionContainerRegistryUpstreamMove   = "virtual_registry.container_registry_upstream_move"
	actionContainerRegistryUpstreamRemove = "virtual_registry.container_registry_upstream_remove"
	actionContainerUpstreamList           = "virtual_registry.container_upstream_list"
	actionContainerUpstreamCreate         = "virtual_registry.container_upstream_create"
	actionContainerUpstreamGet            = "virtual_registry.container_upstream_get"
	actionContainerUpstreamUpdate         = "virtual_registry.container_upstream_update"
	actionContainerUpstreamDelete         = "virtual_registry.container_upstream_delete"
	actionContainerUpstreamPurgeCache     = "virtual_registry.container_upstream_purge_cache"
	actionContainerUpstreamTest           = "virtual_registry.container_upstream_test"
	actionContainerUpstreamTestURL        = "virtual_registry.container_upstream_test_url"
	actionContainerCacheEntryList         = "virtual_registry.container_cache_entry_list"
	actionContainerCacheEntryDelete       = "virtual_registry.container_cache_entry_delete"
)

// The canonical IDs of the npm and cleanup policy actions.
const (
	actionNpmRegistryList           = "virtual_registry.npm_registry_list"
	actionNpmRegistryCreate         = "virtual_registry.npm_registry_create"
	actionNpmRegistryGet            = "virtual_registry.npm_registry_get"
	actionNpmRegistryUpdate         = "virtual_registry.npm_registry_update"
	actionNpmRegistryPurgeCache     = "virtual_registry.npm_registry_purge_cache"
	actionNpmRegistryUpstreamAdd    = "virtual_registry.npm_registry_upstream_add"
	actionNpmRegistryUpstreamMove   = "virtual_registry.npm_registry_upstream_move"
	actionNpmRegistryUpstreamRemove = "virtual_registry.npm_registry_upstream_remove"
	actionNpmCacheEntryList         = "virtual_registry.npm_cache_entry_list"
	actionNpmCacheEntryDelete       = "virtual_registry.npm_cache_entry_delete"
	actionCleanupPolicyGet          = "virtual_registry.cleanup_policy_get"
	actionCleanupPolicyCreate       = "virtual_registry.cleanup_policy_create"
	actionCleanupPolicyUpdate       = "virtual_registry.cleanup_policy_update"
	actionCleanupPolicyDelete       = "virtual_registry.cleanup_policy_delete"
)

// The canonical IDs of the Maven actions.
const (
	actionMavenRegistryList           = "virtual_registry.maven_registry_list"
	actionMavenRegistryCreate         = "virtual_registry.maven_registry_create"
	actionMavenRegistryGet            = "virtual_registry.maven_registry_get"
	actionMavenRegistryUpdate         = "virtual_registry.maven_registry_update"
	actionMavenRegistryPurgeCache     = "virtual_registry.maven_registry_purge_cache"
	actionMavenRegistryUpstreamList   = "virtual_registry.maven_registry_upstream_list"
	actionMavenRegistryUpstreamAdd    = "virtual_registry.maven_registry_upstream_add"
	actionMavenRegistryUpstreamMove   = "virtual_registry.maven_registry_upstream_move"
	actionMavenRegistryUpstreamRemove = "virtual_registry.maven_registry_upstream_remove"
	actionMavenUpstreamList           = "virtual_registry.maven_upstream_list"
	actionMavenUpstreamCreate         = "virtual_registry.maven_upstream_create"
	actionMavenUpstreamGet            = "virtual_registry.maven_upstream_get"
	actionMavenUpstreamUpdate         = "virtual_registry.maven_upstream_update"
	actionMavenUpstreamDelete         = "virtual_registry.maven_upstream_delete"
	actionMavenUpstreamPurgeCache     = "virtual_registry.maven_upstream_purge_cache"
	actionMavenUpstreamTest           = "virtual_registry.maven_upstream_test"
	actionMavenUpstreamTestStored     = "virtual_registry.maven_upstream_test_stored"
	actionMavenUpstreamTestURL        = "virtual_registry.maven_upstream_test_url"
	actionMavenLocalUpstreamCreate    = "virtual_registry.maven_local_upstream_create"
	actionMavenLocalUpstreamGet       = "virtual_registry.maven_local_upstream_get"
	actionMavenLocalUpstreamUpdate    = "virtual_registry.maven_local_upstream_update"
	actionMavenLocalUpstreamDelete    = "virtual_registry.maven_local_upstream_delete"
	actionMavenCacheEntryList         = "virtual_registry.maven_cache_entry_list"
	actionMavenCacheEntryDelete       = "virtual_registry.maven_cache_entry_delete"
	actionMavenDownload               = "virtual_registry.maven_download"
)

// The parameter lists the guidance is attached to.
var (
	paramsGroup         = []string{"group_id"}
	paramsRegistry      = []string{"registry_id"}
	paramsUpstream      = []string{"upstream_id"}
	paramsLink          = []string{"registry_upstream_id"}
	paramsCacheEntry    = []string{"cache_entry_id"}
	paramsAssociate     = []string{"registry_id", "upstream_id"}
	paramsMavenAssocite = []string{"registry_id", "upstream_id", "local_upstream_id"}
)

// actionMetadata holds the discovery metadata of every action, keyed by its
// individual tool.
var actionMetadata = map[string]actionMeta{
	toolContainerRegistryList: {
		kind:        kindContainer,
		usage:       "List every container virtual registry of a top-level group: one pull address that asks its upstream registries in priority order and caches what they answer. GitLab answers the whole list, without pages." + noteContainer,
		aliases:     []string{"list container virtual registries", "docker virtual registries of a group", "show container registry proxies"},
		related:     []string{actionContainerRegistryGet, actionContainerRegistryCreate, actionContainerUpstreamList},
		description: "List the container virtual registries of a top-level group. Returns: each registry's ID, name, description and dates. See also: gitlab_virtual_registry_container_registry_get, gitlab_virtual_registry_container_registry_create.",
		params:      paramsGroup,
	},
	toolContainerRegistryCreate: {
		kind:        kindContainer,
		usage:       "Create a container virtual registry in a top-level group, with a name unique among the group's container registries and an optional description. Add upstreams to it afterwards. Requires the Maintainer or Owner role." + noteContainer,
		aliases:     []string{"create container virtual registry", "new docker virtual registry", "add container registry proxy"},
		related:     []string{actionContainerUpstreamCreate, actionContainerRegistryList, actionContainerRegistryGet},
		description: "Create a container virtual registry in a top-level group. Returns: the created registry with its ID. See also: gitlab_virtual_registry_container_upstream_create, gitlab_virtual_registry_container_registry_list.",
		params:      paramsGroup,
	},
	toolContainerRegistryGet: {
		kind:        kindContainer,
		usage:       "Read one container virtual registry by registry_id, with the place each of its upstreams holds, first asked first. Each place's id is the registry_upstream_id the move and remove actions take." + noteContainer,
		aliases:     []string{"get container virtual registry", "show docker virtual registry", "container registry proxy details"},
		related:     []string{actionContainerRegistryUpstreamList, actionContainerRegistryUpdate, actionContainerRegistryUpstreamMove},
		description: "Get one container virtual registry. Returns: the registry with its upstreams' places in priority order. See also: gitlab_virtual_registry_container_registry_upstream_list, gitlab_virtual_registry_container_registry_update.",
		params:      paramsRegistry,
	},
	toolContainerRegistryUpdate: {
		kind:        kindContainer,
		usage:       "Rename a container virtual registry or change its description, by registry_id. Name at least one of name and description, neither blank. GitLab answers without the registry, so read it again to see the change. Requires the Maintainer or Owner role." + noteContainer,
		aliases:     []string{"update container virtual registry", "rename docker virtual registry", "change container registry proxy description"},
		related:     []string{actionContainerRegistryGet, actionContainerRegistryList},
		description: "Update a container virtual registry's name or description. Returns: a success confirmation. See also: gitlab_virtual_registry_container_registry_get.",
		params:      paramsRegistry,
	},
	toolContainerRegistryDelete: {
		kind:        kindContainer,
		usage:       "Delete a container virtual registry by registry_id, with its places for upstreams. The upstreams stay in the group." + noteDestroy + noteContainer,
		aliases:     []string{"delete container virtual registry", "remove docker virtual registry", "drop container registry proxy"},
		related:     []string{actionContainerRegistryList, actionContainerUpstreamDelete},
		description: "Delete a container virtual registry. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_container_registry_list.",
		params:      paramsRegistry,
	},
	toolContainerRegistryPurgeCache: {
		kind:        kindContainer,
		usage:       "Empty the cache of every upstream of a container virtual registry, by registry_id, so the next pulls ask the upstreams again. The registry and its upstreams stay." + noteDestroy + noteContainer,
		aliases:     []string{"purge container virtual registry cache", "clear docker virtual registry cache", "flush container registry proxy cache"},
		related:     []string{actionContainerUpstreamPurgeCache, actionContainerCacheEntryList},
		description: "Purge the cache of every upstream of a container virtual registry. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_container_upstream_purge_cache.",
		params:      paramsRegistry,
	},
	toolContainerRegistryUpstreamList: {
		kind:        kindContainer,
		usage:       "List the upstreams of one container virtual registry by registry_id, first asked first, each with the place it holds there (registry_upstream). GitLab answers the whole list, without pages." + noteContainer,
		aliases:     []string{"list upstreams of a container virtual registry", "docker virtual registry upstream order", "container registry proxy sources"},
		related:     []string{actionContainerRegistryUpstreamMove, actionContainerRegistryUpstreamAdd, actionContainerUpstreamGet},
		description: "List the upstreams of a container virtual registry in priority order. Returns: each upstream with its place in the registry. See also: gitlab_virtual_registry_container_registry_upstream_move, gitlab_virtual_registry_container_upstream_get.",
		params:      paramsRegistry,
	},
	toolContainerRegistryUpstreamAdd: {
		kind:        kindContainer,
		usage:       "Place an existing container upstream of the group last in a container virtual registry, by registry_id and upstream_id. One upstream can serve several registries. Requires the Maintainer or Owner role." + noteContainer,
		aliases:     []string{"add upstream to container virtual registry", "associate docker upstream with registry", "attach container upstream"},
		related:     []string{actionContainerRegistryUpstreamMove, actionContainerRegistryUpstreamRemove, actionContainerUpstreamList},
		description: "Place a container upstream in a container virtual registry. Returns: the link with its ID and position. See also: gitlab_virtual_registry_container_registry_upstream_move, gitlab_virtual_registry_container_upstream_list.",
		params:      paramsAssociate,
	},
	toolContainerRegistryUpstreamMove: {
		kind:        kindContainer,
		usage:       "Move a container upstream to another place in its registry, by registry_upstream_id and position (1, asked first, to 20). GitLab shifts the others and answers without the link." + noteContainer,
		aliases:     []string{"reorder container virtual registry upstreams", "change docker upstream priority", "move container upstream position"},
		related:     []string{actionContainerRegistryGet, actionContainerRegistryUpstreamList},
		description: "Move a container upstream to another position in its registry. Returns: a success confirmation. See also: gitlab_virtual_registry_container_registry_get.",
		params:      paramsLink,
	},
	toolContainerRegistryUpstreamRemove: {
		kind:        kindContainer,
		usage:       "Take a container upstream out of a registry, by registry_upstream_id. The upstream stays in the group, and virtual_registry.container_upstream_delete deletes it." + noteDestroy + noteContainer,
		aliases:     []string{"remove upstream from container virtual registry", "disassociate docker upstream", "detach container upstream"},
		related:     []string{actionContainerRegistryUpstreamAdd, actionContainerUpstreamDelete},
		description: "Remove a container upstream from a registry, keeping the upstream. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_container_registry_upstream_add.",
		params:      paramsLink,
	},
	toolContainerUpstreamList: {
		kind:        kindContainer,
		usage:       "List a page of a top-level group's container upstreams, the remote registries its virtual registries can ask, optionally only those named upstream_name." + noteContainer,
		aliases:     []string{"list container upstreams of a group", "docker upstream registries", "container registry proxy sources of a group"},
		related:     []string{actionContainerUpstreamGet, actionContainerRegistryUpstreamAdd, actionContainerUpstreamTestURL},
		description: "List the container upstreams of a top-level group. Returns: each upstream's ID, name, URL and cache validity, with pagination. See also: gitlab_virtual_registry_container_upstream_get, gitlab_virtual_registry_container_registry_upstream_add.",
		params:      paramsGroup,
	},
	toolContainerUpstreamCreate: {
		kind:        kindContainer,
		usage:       "Create a container upstream and place it last in a container virtual registry, by registry_id: a name, the remote registry's url, optionally a username and password together, a description and cache_validity_hours (24 by default). Test the URL first with virtual_registry.container_upstream_test_url. Requires the Maintainer or Owner role." + noteContainer,
		aliases:     []string{"create container upstream", "add docker hub upstream", "new container registry proxy source"},
		related:     []string{actionContainerUpstreamTestURL, actionContainerRegistryUpstreamList, actionContainerUpstreamGet},
		description: "Create a container upstream in a container virtual registry. Returns: the upstream with its place in the registry. See also: gitlab_virtual_registry_container_upstream_test_url, gitlab_virtual_registry_container_registry_upstream_list.",
		params:      paramsRegistry,
	},
	toolContainerUpstreamGet: {
		kind:        kindContainer,
		usage:       "Read one container upstream by upstream_id, with every place it holds in the group's registries. GitLab never returns its password." + noteContainer,
		aliases:     []string{"get container upstream", "show docker upstream", "container registry proxy source details"},
		related:     []string{actionContainerUpstreamUpdate, actionContainerUpstreamTest, actionContainerCacheEntryList},
		description: "Get one container upstream. Returns: the upstream with its URL, username, cache validity and places. See also: gitlab_virtual_registry_container_upstream_update, gitlab_virtual_registry_container_upstream_test.",
		params:      paramsUpstream,
	},
	toolContainerUpstreamUpdate: {
		kind:        kindContainer,
		usage:       "Change a container upstream by upstream_id: name at least one of name, description, url, username, password and cache_validity_hours. GitLab answers without the upstream." + noteContainer,
		aliases:     []string{"update container upstream", "change docker upstream credentials", "edit container registry proxy source"},
		related:     []string{actionContainerUpstreamGet, actionContainerUpstreamTest},
		description: "Update a container upstream. Returns: a success confirmation. See also: gitlab_virtual_registry_container_upstream_get, gitlab_virtual_registry_container_upstream_test.",
		params:      paramsUpstream,
	},
	toolContainerUpstreamDelete: {
		kind:        kindContainer,
		usage:       "Delete a container upstream by upstream_id, with its cache, from every registry that holds it. The upstreams after it move up one place." + noteDestroy + noteContainer,
		aliases:     []string{"delete container upstream", "remove docker upstream", "drop container registry proxy source"},
		related:     []string{actionContainerUpstreamList, actionContainerRegistryUpstreamRemove},
		description: "Delete a container upstream. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_container_upstream_list.",
		params:      paramsUpstream,
	},
	toolContainerUpstreamPurgeCache: {
		kind:        kindContainer,
		usage:       "Empty a container upstream's cache by upstream_id, so the next pulls through it ask the remote registry again." + noteDestroy + noteContainer,
		aliases:     []string{"purge container upstream cache", "clear docker upstream cache", "flush container proxy source cache"},
		related:     []string{actionContainerCacheEntryList, actionContainerRegistryPurgeCache},
		description: "Purge a container upstream's cache. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_container_cache_entry_list.",
		params:      paramsUpstream,
	},
	toolContainerUpstreamTest: {
		kind:        kindContainer,
		usage:       "Test a container upstream's connection by upstream_id, with its stored URL and credentials or a url, username and password given in their place. GitLab asks the upstream and answers success, or the status or network error it met, and stores nothing." + noteContainer,
		aliases:     []string{"test container upstream", "check docker upstream connection", "verify container registry proxy source"},
		related:     []string{actionContainerUpstreamUpdate, actionContainerUpstreamTestURL},
		description: "Test a container upstream's connection. Returns: success, or the error GitLab met. See also: gitlab_virtual_registry_container_upstream_update, gitlab_virtual_registry_container_upstream_test_url.",
		params:      paramsUpstream,
	},
	toolContainerUpstreamTestURL: {
		kind:        kindContainer,
		usage:       "Test a remote container registry URL for a top-level group before creating an upstream for it, with an optional username and password together. GitLab asks the URL and answers success, or the status or network error it met, and stores nothing." + noteContainer,
		aliases:     []string{"test container registry url", "check docker registry before adding upstream", "validate container upstream url"},
		related:     []string{actionContainerUpstreamCreate, actionContainerUpstreamTest},
		description: "Test a container registry URL before creating an upstream. Returns: success, or the error GitLab met. See also: gitlab_virtual_registry_container_upstream_create.",
		params:      paramsGroup,
	},
	toolContainerCacheEntryList: {
		kind:        kindContainer,
		usage:       "List a page of the files a container upstream's cache holds, by upstream_id, optionally only those whose relative path matches search: each with its size, digest, download count and when GitLab last checked it upstream." + noteContainer,
		aliases:     []string{"list container upstream cache entries", "cached docker layers of an upstream", "container proxy cache contents"},
		related:     []string{actionContainerCacheEntryDelete, actionContainerUpstreamPurgeCache},
		description: "List the cache entries of a container upstream. Returns: each entry's ID, relative path, size and downloads, with pagination. See also: gitlab_virtual_registry_container_cache_entry_delete.",
		params:      paramsUpstream,
	},
	toolContainerCacheEntryDelete: {
		kind:        kindContainer,
		usage:       "Delete one cached file of a container upstream by cache_entry_id, the id its cache entry listing gives, so the next pull of it asks the upstream again." + noteDestroy + noteContainer,
		aliases:     []string{"delete container cache entry", "evict cached docker layer", "remove container proxy cache file"},
		related:     []string{actionContainerCacheEntryList, actionContainerUpstreamPurgeCache},
		description: "Delete one cache entry of a container upstream. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_container_cache_entry_list.",
		params:      paramsCacheEntry,
	},
	toolMavenRegistryList: {
		kind:        kindMaven,
		usage:       "List every Maven virtual registry of a top-level group: one repository URL that asks its upstreams (remote repositories, or local groups and projects) in priority order and caches what they answer. GitLab answers the whole list, without pages." + noteMaven,
		aliases:     []string{"list maven virtual registries", "maven repository proxies of a group", "show maven virtual repositories"},
		related:     []string{actionMavenRegistryGet, actionMavenRegistryCreate, actionMavenUpstreamList},
		description: "List the Maven virtual registries of a top-level group. Returns: each registry's ID, name, description and dates. See also: gitlab_virtual_registry_maven_registry_get, gitlab_virtual_registry_maven_registry_create.",
		params:      paramsGroup,
	},
	toolMavenRegistryCreate: {
		kind:        kindMaven,
		usage:       "Create a Maven virtual registry in a top-level group, with a name unique among the group's Maven registries and an optional description. Add remote or local upstreams to it afterwards. Requires the Maintainer or Owner role." + noteMaven,
		aliases:     []string{"create maven virtual registry", "new maven repository proxy", "add maven virtual repository"},
		related:     []string{actionMavenUpstreamCreate, actionMavenLocalUpstreamCreate, actionMavenRegistryList},
		description: "Create a Maven virtual registry in a top-level group. Returns: the created registry with its ID. See also: gitlab_virtual_registry_maven_upstream_create, gitlab_virtual_registry_maven_local_upstream_create.",
		params:      paramsGroup,
	},
	toolMavenRegistryGet: {
		kind:        kindMaven,
		usage:       "Read one Maven virtual registry by registry_id, with the place each of its upstreams holds, first asked first. A local upstream's place names local_upstream_id. Each place's id is the registry_upstream_id the move and remove actions take." + noteMaven,
		aliases:     []string{"get maven virtual registry", "show maven repository proxy", "maven virtual registry details"},
		related:     []string{actionMavenRegistryUpstreamList, actionMavenRegistryUpdate, actionMavenDownload},
		description: "Get one Maven virtual registry. Returns: the registry with its upstreams' places in priority order. See also: gitlab_virtual_registry_maven_registry_upstream_list, gitlab_virtual_registry_maven_download.",
		params:      paramsRegistry,
	},
	toolMavenRegistryUpdate: {
		kind:        kindMaven,
		usage:       "Rename a Maven virtual registry or change its description, by registry_id. Name at least one of name and description, neither blank. GitLab answers without the registry. Requires the Maintainer or Owner role." + noteMaven,
		aliases:     []string{"update maven virtual registry", "rename maven repository proxy", "change maven virtual registry description"},
		related:     []string{actionMavenRegistryGet, actionMavenRegistryList},
		description: "Update a Maven virtual registry's name or description. Returns: a success confirmation. See also: gitlab_virtual_registry_maven_registry_get.",
		params:      paramsRegistry,
	},
	toolMavenRegistryDelete: {
		kind:        kindMaven,
		usage:       "Delete a Maven virtual registry by registry_id, with its places for upstreams. The upstreams stay in the group." + noteDestroy + noteMaven,
		aliases:     []string{"delete maven virtual registry", "remove maven repository proxy", "drop maven virtual repository"},
		related:     []string{actionMavenRegistryList, actionMavenUpstreamDelete},
		description: "Delete a Maven virtual registry. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_maven_registry_list.",
		params:      paramsRegistry,
	},
	toolMavenRegistryPurgeCache: {
		kind:        kindMaven,
		usage:       "Empty the cache of every upstream of a Maven virtual registry, by registry_id, so the next downloads ask the upstreams again. The registry and its upstreams stay." + noteDestroy + noteMaven,
		aliases:     []string{"purge maven virtual registry cache", "clear maven repository proxy cache", "flush maven virtual registry cache"},
		related:     []string{actionMavenUpstreamPurgeCache, actionMavenCacheEntryList},
		description: "Purge the cache of every upstream of a Maven virtual registry. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_maven_upstream_purge_cache.",
		params:      paramsRegistry,
	},
	toolMavenRegistryUpstreamList: {
		kind:        kindMaven,
		usage:       "List the upstreams of one Maven virtual registry by registry_id, remote and local, first asked first, each with the place it holds there. GitLab answers the whole list, without pages." + noteMaven,
		aliases:     []string{"list upstreams of a maven virtual registry", "maven repository proxy upstream order", "maven virtual registry sources"},
		related:     []string{actionMavenRegistryUpstreamMove, actionMavenRegistryUpstreamAdd, actionMavenUpstreamGet},
		description: "List the upstreams of a Maven virtual registry in priority order. Returns: each upstream with its place in the registry. See also: gitlab_virtual_registry_maven_registry_upstream_move, gitlab_virtual_registry_maven_upstream_get.",
		params:      paramsRegistry,
	},
	toolMavenRegistryUpstreamAdd: {
		kind:        kindMaven,
		usage:       "Place an existing Maven upstream of the group last in a Maven virtual registry, by registry_id and exactly one of upstream_id (remote) and local_upstream_id (local). One upstream can serve several registries. Requires the Maintainer or Owner role." + noteMaven,
		aliases:     []string{"add upstream to maven virtual registry", "associate maven upstream with registry", "attach local maven upstream"},
		related:     []string{actionMavenRegistryUpstreamMove, actionMavenRegistryUpstreamRemove, actionMavenUpstreamList},
		description: "Place a remote or local Maven upstream in a Maven virtual registry. Returns: the link with its ID and position. See also: gitlab_virtual_registry_maven_registry_upstream_move, gitlab_virtual_registry_maven_upstream_list.",
		params:      paramsMavenAssocite,
	},
	toolMavenRegistryUpstreamMove: {
		kind:        kindMaven,
		usage:       "Move a Maven upstream to another place in its registry, by registry_upstream_id and position (1, asked first, to 20). GitLab shifts the others and answers without the link." + noteMaven,
		aliases:     []string{"reorder maven virtual registry upstreams", "change maven upstream priority", "move maven upstream position"},
		related:     []string{actionMavenRegistryGet, actionMavenRegistryUpstreamList},
		description: "Move a Maven upstream to another position in its registry. Returns: a success confirmation. See also: gitlab_virtual_registry_maven_registry_get.",
		params:      paramsLink,
	},
	toolMavenRegistryUpstreamRemove: {
		kind:        kindMaven,
		usage:       "Take a Maven upstream out of a registry, by registry_upstream_id. The upstream stays in the group, and virtual_registry.maven_upstream_delete or virtual_registry.maven_local_upstream_delete deletes it." + noteDestroy + noteMaven,
		aliases:     []string{"remove upstream from maven virtual registry", "disassociate maven upstream", "detach maven upstream"},
		related:     []string{actionMavenRegistryUpstreamAdd, actionMavenUpstreamDelete},
		description: "Remove a Maven upstream from a registry, keeping the upstream. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_maven_registry_upstream_add.",
		params:      paramsLink,
	},
	toolMavenUpstreamList: {
		kind:        kindMaven,
		usage:       "List a page of a top-level group's Maven upstreams, remote repositories and local groups or projects alike (upstream_type says which), optionally only those named upstream_name." + noteMaven,
		aliases:     []string{"list maven upstreams of a group", "maven remote repositories", "maven virtual registry sources of a group"},
		related:     []string{actionMavenUpstreamGet, actionMavenLocalUpstreamGet, actionMavenRegistryUpstreamAdd},
		description: "List the Maven upstreams of a top-level group, remote and local. Returns: each upstream's ID, name, type, URL or target and cache validities, with pagination. See also: gitlab_virtual_registry_maven_upstream_get, gitlab_virtual_registry_maven_registry_upstream_add.",
		params:      paramsGroup,
	},
	toolMavenUpstreamCreate: {
		kind:        kindMaven,
		usage:       "Create a remote Maven upstream and place it last in a Maven virtual registry, by registry_id: a name, the repository's url, optionally a username and password together, a description, cache_validity_hours (24 by default, forced to 0 for Maven Central) and metadata_cache_validity_hours (24 by default). Test the URL first with virtual_registry.maven_upstream_test_url. Requires the Maintainer or Owner role." + noteMaven,
		aliases:     []string{"create maven upstream", "add maven central upstream", "new maven remote repository source"},
		related:     []string{actionMavenUpstreamTestURL, actionMavenLocalUpstreamCreate, actionMavenRegistryUpstreamList},
		description: "Create a remote Maven upstream in a Maven virtual registry. Returns: the upstream with its place in the registry. See also: gitlab_virtual_registry_maven_upstream_test_url, gitlab_virtual_registry_maven_local_upstream_create.",
		params:      paramsRegistry,
	},
	toolMavenUpstreamGet: {
		kind:        kindMaven,
		usage:       "Read one remote Maven upstream by upstream_id, with every place it holds in the group's registries. GitLab never returns its password. A local upstream is read with virtual_registry.maven_local_upstream_get." + noteMaven,
		aliases:     []string{"get maven upstream", "show maven remote upstream", "maven repository proxy source details"},
		related:     []string{actionMavenUpstreamUpdate, actionMavenUpstreamTest, actionMavenCacheEntryList},
		description: "Get one remote Maven upstream. Returns: the upstream with its URL, username, cache validities and places. See also: gitlab_virtual_registry_maven_upstream_update, gitlab_virtual_registry_maven_upstream_test.",
		params:      paramsUpstream,
	},
	toolMavenUpstreamUpdate: {
		kind:        kindMaven,
		usage:       "Change a remote Maven upstream by upstream_id: name at least one of name, description, url, username, password, cache_validity_hours and metadata_cache_validity_hours. GitLab answers without the upstream." + noteMaven,
		aliases:     []string{"update maven upstream", "change maven upstream credentials", "edit maven remote repository source"},
		related:     []string{actionMavenUpstreamGet, actionMavenUpstreamTest},
		description: "Update a remote Maven upstream. Returns: a success confirmation. See also: gitlab_virtual_registry_maven_upstream_get, gitlab_virtual_registry_maven_upstream_test.",
		params:      paramsUpstream,
	},
	toolMavenUpstreamDelete: {
		kind:        kindMaven,
		usage:       "Delete a remote Maven upstream by upstream_id, with its cache, from every registry that holds it. The upstreams after it move up one place." + noteDestroy + noteMaven,
		aliases:     []string{"delete maven upstream", "remove maven remote upstream", "drop maven repository proxy source"},
		related:     []string{actionMavenUpstreamList, actionMavenRegistryUpstreamRemove},
		description: "Delete a remote Maven upstream. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_maven_upstream_list.",
		params:      paramsUpstream,
	},
	toolMavenUpstreamPurgeCache: {
		kind:        kindMaven,
		usage:       "Empty a remote Maven upstream's cache by upstream_id, so the next downloads through it ask the repository again." + noteDestroy + noteMaven,
		aliases:     []string{"purge maven upstream cache", "clear maven remote upstream cache", "flush maven proxy source cache"},
		related:     []string{actionMavenCacheEntryList, actionMavenRegistryPurgeCache},
		description: "Purge a remote Maven upstream's cache. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_maven_cache_entry_list.",
		params:      paramsUpstream,
	},
	toolMavenUpstreamTest: {
		kind:        kindMaven,
		usage:       "Test a remote Maven upstream's connection by upstream_id with a url, username or password given in place of the stored ones, where virtual_registry.maven_upstream_test_stored tests it as stored. GitLab asks the repository and answers success, or the status or network error it met, and stores nothing." + noteMaven,
		aliases:     []string{"test maven upstream with new credentials", "check maven upstream connection override", "verify maven repository proxy source"},
		related:     []string{actionMavenUpstreamTestStored, actionMavenUpstreamUpdate, actionMavenUpstreamTestURL},
		description: "Test a remote Maven upstream's connection with overrides. Returns: success, or the error GitLab met. See also: gitlab_virtual_registry_maven_upstream_test_stored, gitlab_virtual_registry_maven_upstream_update.",
		params:      paramsUpstream,
	},
	toolMavenUpstreamTestStored: {
		kind:        kindMaven,
		usage:       "Test a remote Maven upstream's connection by upstream_id with its stored URL and credentials, where virtual_registry.maven_upstream_test tests other ones in their place. GitLab asks the repository and answers success, or the status or network error it met." + noteMaven,
		aliases:     []string{"test maven upstream", "check maven upstream connection", "is the maven upstream reachable"},
		related:     []string{actionMavenUpstreamTest, actionMavenUpstreamGet},
		description: "Test a remote Maven upstream's connection as stored. Returns: success, or the error GitLab met. See also: gitlab_virtual_registry_maven_upstream_test, gitlab_virtual_registry_maven_upstream_get.",
		params:      paramsUpstream,
	},
	toolMavenUpstreamTestURL: {
		kind:        kindMaven,
		usage:       "Test a remote Maven repository URL for a top-level group before creating an upstream for it, with an optional username and password together. GitLab asks the URL and answers success, or the status or network error it met, and stores nothing." + noteMaven,
		aliases:     []string{"test maven repository url", "check maven repository before adding upstream", "validate maven upstream url"},
		related:     []string{actionMavenUpstreamCreate, actionMavenUpstreamTestStored},
		description: "Test a Maven repository URL before creating an upstream. Returns: success, or the error GitLab met. See also: gitlab_virtual_registry_maven_upstream_create.",
		params:      paramsGroup,
	},
	toolMavenLocalUpstreamCreate: {
		kind:        kindMaven,
		usage:       "Create a local Maven upstream, which serves the Maven packages of a group or a project of the instance, and place it last in a Maven virtual registry, by registry_id: a name, exactly one of local_group_id and local_project_id, and optionally a description, cache_validity_hours (24 by default) and metadata_cache_validity_hours (1 by default). Requires the Maintainer or Owner role." + noteMaven,
		aliases:     []string{"create local maven upstream", "serve a group's maven packages through a virtual registry", "add project as maven upstream"},
		related:     []string{actionMavenUpstreamCreate, actionMavenLocalUpstreamGet, actionMavenRegistryUpstreamList},
		description: "Create a local Maven upstream for a group or project in a Maven virtual registry. Returns: the upstream with its target and place. See also: gitlab_virtual_registry_maven_local_upstream_get, gitlab_virtual_registry_maven_upstream_create.",
		params:      paramsRegistry,
	},
	toolMavenLocalUpstreamGet: {
		kind:        kindMaven,
		usage:       "Read one local Maven upstream by upstream_id: the group or project it serves, its cache validities and every place it holds in the group's registries." + noteMaven,
		aliases:     []string{"get local maven upstream", "show local maven upstream", "which project does the local upstream serve"},
		related:     []string{actionMavenLocalUpstreamUpdate, actionMavenLocalUpstreamDelete},
		description: "Get one local Maven upstream. Returns: the upstream with its target group or project and places. See also: gitlab_virtual_registry_maven_local_upstream_update.",
		params:      paramsUpstream,
	},
	toolMavenLocalUpstreamUpdate: {
		kind:        kindMaven,
		usage:       "Change a local Maven upstream by upstream_id: name at least one of name, description, cache_validity_hours and metadata_cache_validity_hours. Its target group or project does not change. GitLab answers without the upstream." + noteMaven,
		aliases:     []string{"update local maven upstream", "rename local maven upstream", "change local maven upstream cache validity"},
		related:     []string{actionMavenLocalUpstreamGet},
		description: "Update a local Maven upstream. Returns: a success confirmation. See also: gitlab_virtual_registry_maven_local_upstream_get.",
		params:      paramsUpstream,
	},
	toolMavenLocalUpstreamDelete: {
		kind:        kindMaven,
		usage:       "Delete a local Maven upstream by upstream_id from every registry that holds it. The group's or project's packages are not touched." + noteDestroy + noteMaven,
		aliases:     []string{"delete local maven upstream", "remove local maven upstream", "drop project maven upstream"},
		related:     []string{actionMavenUpstreamList, actionMavenRegistryUpstreamRemove},
		description: "Delete a local Maven upstream. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_maven_upstream_list.",
		params:      paramsUpstream,
	},
	toolMavenCacheEntryList: {
		kind:        kindMaven,
		usage:       "List a page of the files a remote Maven upstream's cache holds, by upstream_id, optionally only those whose relative path matches search: each with its size, checksums, download count and when GitLab last checked it upstream." + noteMaven,
		aliases:     []string{"list maven upstream cache entries", "cached maven artifacts of an upstream", "maven proxy cache contents"},
		related:     []string{actionMavenCacheEntryDelete, actionMavenUpstreamPurgeCache},
		description: "List the cache entries of a remote Maven upstream. Returns: each entry's ID, relative path, size, checksums and downloads, with pagination. See also: gitlab_virtual_registry_maven_cache_entry_delete.",
		params:      paramsUpstream,
	},
	toolMavenCacheEntryDelete: {
		kind:        kindMaven,
		usage:       "Delete one cached file of a remote Maven upstream by cache_entry_id, the id its cache entry listing gives, so the next download of it asks the repository again." + noteDestroy + noteMaven,
		aliases:     []string{"delete maven cache entry", "evict cached maven artifact", "remove maven proxy cache file"},
		related:     []string{actionMavenCacheEntryList, actionMavenUpstreamPurgeCache},
		description: "Delete one cache entry of a remote Maven upstream. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_maven_cache_entry_list.",
		params:      paramsCacheEntry,
	},
	toolMavenDownload: {
		kind:        kindMaven,
		usage:       "Download a file through a Maven virtual registry, by registry_id and its path in the Maven repository layout (group path, artifact, version, file name): the registry answers from its cache or from the first upstream that has the file. Returns the content as base64, up to the size one response carries." + noteMaven,
		aliases:     []string{"download through maven virtual registry", "fetch maven artifact from virtual registry", "get pom or jar through maven proxy"},
		related:     []string{actionMavenRegistryGet, actionMavenCacheEntryList},
		description: "Download a Maven package file through a Maven virtual registry. Returns: the file as base64 with its content type and size. See also: gitlab_virtual_registry_maven_registry_get, gitlab_virtual_registry_maven_cache_entry_list.",
		params:      paramsRegistry,
	},
	toolNpmRegistryList: {
		kind:        kindNpm,
		usage:       "List every npm virtual registry of a top-level group: one registry URL that asks its upstreams in priority order and caches what they answer. GitLab answers the whole list, without pages." + noteNpm,
		aliases:     []string{"list npm virtual registries", "npm registry proxies of a group", "show npm virtual registries"},
		related:     []string{actionNpmRegistryGet, actionNpmRegistryCreate},
		description: "List the npm virtual registries of a top-level group. Returns: each registry's ID, name, description and dates. See also: gitlab_virtual_registry_npm_registry_get, gitlab_virtual_registry_npm_registry_create.",
		params:      paramsGroup,
	},
	toolNpmRegistryCreate: {
		kind:        kindNpm,
		usage:       "Create an npm virtual registry in a top-level group, with a name unique among the group's npm registries and an optional description. Requires the Maintainer or Owner role." + noteNpm,
		aliases:     []string{"create npm virtual registry", "new npm registry proxy", "add npm virtual registry"},
		related:     []string{actionNpmRegistryList, actionNpmRegistryGet, actionNpmRegistryUpstreamAdd},
		description: "Create an npm virtual registry in a top-level group. Returns: the created registry with its ID. See also: gitlab_virtual_registry_npm_registry_list, gitlab_virtual_registry_npm_registry_upstream_add.",
		params:      paramsGroup,
	},
	toolNpmRegistryGet: {
		kind:        kindNpm,
		usage:       "Read one npm virtual registry by registry_id, with the place each of its upstreams holds, first asked first. Each place's id is the registry_upstream_id the move and remove actions take." + noteNpm,
		aliases:     []string{"get npm virtual registry", "show npm registry proxy", "npm virtual registry details"},
		related:     []string{actionNpmRegistryUpdate, actionNpmRegistryUpstreamMove, actionNpmCacheEntryList},
		description: "Get one npm virtual registry. Returns: the registry with its upstreams' places in priority order. See also: gitlab_virtual_registry_npm_registry_update, gitlab_virtual_registry_npm_registry_upstream_move.",
		params:      paramsRegistry,
	},
	toolNpmRegistryUpdate: {
		kind:        kindNpm,
		usage:       "Rename an npm virtual registry or change its description, by registry_id. Name at least one of name and description, neither blank. GitLab answers without the registry. Requires the Maintainer or Owner role." + noteNpm,
		aliases:     []string{"update npm virtual registry", "rename npm registry proxy", "change npm virtual registry description"},
		related:     []string{actionNpmRegistryGet, actionNpmRegistryList},
		description: "Update an npm virtual registry's name or description. Returns: a success confirmation. See also: gitlab_virtual_registry_npm_registry_get.",
		params:      paramsRegistry,
	},
	toolNpmRegistryDelete: {
		kind:        kindNpm,
		usage:       "Delete an npm virtual registry by registry_id, with its places for upstreams. The upstreams stay in the group." + noteDestroy + noteNpm,
		aliases:     []string{"delete npm virtual registry", "remove npm registry proxy", "drop npm virtual registry"},
		related:     []string{actionNpmRegistryList},
		description: "Delete an npm virtual registry. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_npm_registry_list.",
		params:      paramsRegistry,
	},
	toolNpmRegistryPurgeCache: {
		kind:        kindNpm,
		usage:       "Empty the cache of every upstream of an npm virtual registry, by registry_id, so the next installs ask the upstreams again. The registry and its upstreams stay." + noteDestroy + noteNpm,
		aliases:     []string{"purge npm virtual registry cache", "clear npm registry proxy cache", "flush npm virtual registry cache"},
		related:     []string{actionNpmCacheEntryList, actionNpmRegistryGet},
		description: "Purge the cache of every upstream of an npm virtual registry. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_npm_cache_entry_list.",
		params:      paramsRegistry,
	},
	toolNpmRegistryUpstreamAdd: {
		kind:        kindNpm,
		usage:       "Place an existing npm upstream of the group last in an npm virtual registry, by registry_id and upstream_id. Requires the Maintainer or Owner role." + noteNpm,
		aliases:     []string{"add upstream to npm virtual registry", "associate npm upstream with registry", "attach npm upstream"},
		related:     []string{actionNpmRegistryUpstreamMove, actionNpmRegistryUpstreamRemove, actionNpmRegistryGet},
		description: "Place an npm upstream in an npm virtual registry. Returns: the link with its ID and position. See also: gitlab_virtual_registry_npm_registry_upstream_move, gitlab_virtual_registry_npm_registry_get.",
		params:      paramsAssociate,
	},
	toolNpmRegistryUpstreamMove: {
		kind:        kindNpm,
		usage:       "Move an npm upstream to another place in its registry, by registry_upstream_id and position (1, asked first, to 20). GitLab shifts the others and answers without the link." + noteNpm,
		aliases:     []string{"reorder npm virtual registry upstreams", "change npm upstream priority", "move npm upstream position"},
		related:     []string{actionNpmRegistryGet},
		description: "Move an npm upstream to another position in its registry. Returns: a success confirmation. See also: gitlab_virtual_registry_npm_registry_get.",
		params:      paramsLink,
	},
	toolNpmRegistryUpstreamRemove: {
		kind:        kindNpm,
		usage:       "Take an npm upstream out of a registry, by registry_upstream_id. The upstream stays in the group." + noteDestroy + noteNpm,
		aliases:     []string{"remove upstream from npm virtual registry", "disassociate npm upstream", "detach npm upstream"},
		related:     []string{actionNpmRegistryUpstreamAdd, actionNpmRegistryGet},
		description: "Remove an npm upstream from a registry, keeping the upstream. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_npm_registry_upstream_add.",
		params:      paramsLink,
	},
	toolNpmCacheEntryList: {
		kind:        kindNpm,
		usage:       "List a page of the files a remote npm upstream's cache holds, by upstream_id, optionally only those whose relative path matches search: each with its size, checksums, download count and when GitLab last checked it upstream." + noteNpm,
		aliases:     []string{"list npm upstream cache entries", "cached npm tarballs of an upstream", "npm proxy cache contents"},
		related:     []string{actionNpmCacheEntryDelete, actionNpmRegistryPurgeCache},
		description: "List the cache entries of a remote npm upstream. Returns: each entry's ID, relative path, size, checksums and downloads, with pagination. See also: gitlab_virtual_registry_npm_cache_entry_delete.",
		params:      paramsUpstream,
	},
	toolNpmCacheEntryDelete: {
		kind:        kindNpm,
		usage:       "Delete one cached file of a remote npm upstream by cache_entry_id, the id its cache entry listing gives, so the next install of it asks the upstream again." + noteDestroy + noteNpm,
		aliases:     []string{"delete npm cache entry", "evict cached npm tarball", "remove npm proxy cache file"},
		related:     []string{actionNpmCacheEntryList, actionNpmRegistryPurgeCache},
		description: "Delete one cache entry of a remote npm upstream. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_npm_cache_entry_list.",
		params:      paramsCacheEntry,
	},
	toolCleanupPolicyGet: {
		kind:        kindCleanup,
		usage:       "Read a top-level group's virtual registry cleanup policy: whether it runs, every how many days, how long a cache entry is kept after its last download, who is notified, and what its last run deleted or why it failed. GitLab answers 404 when the group has none." + noteCleanup,
		aliases:     []string{"get virtual registry cleanup policy", "show virtual registry cache cleanup", "when does the virtual registry cleanup run"},
		related:     []string{actionCleanupPolicyCreate, actionCleanupPolicyUpdate},
		description: "Get a group's virtual registry cleanup policy. Returns: its settings, next and last run, and the last run's results. See also: gitlab_virtual_registry_cleanup_policy_update, gitlab_virtual_registry_cleanup_policy_create.",
		params:      paramsGroup,
	},
	toolCleanupPolicyCreate: {
		kind:        kindCleanup,
		usage:       "Create a top-level group's virtual registry cleanup policy, one per group: enabled, cadence (1, 7, 14, 30 or 90 days), keep_n_days_after_download (1 to 365) and the two notifications, each taking GitLab's default when left out." + noteCleanup,
		aliases:     []string{"create virtual registry cleanup policy", "schedule virtual registry cache cleanup", "enable virtual registry cleanup"},
		related:     []string{actionCleanupPolicyGet, actionCleanupPolicyUpdate},
		description: "Create a group's virtual registry cleanup policy. Returns: the created policy with its next run. See also: gitlab_virtual_registry_cleanup_policy_get, gitlab_virtual_registry_cleanup_policy_update.",
		params:      paramsGroup,
	},
	toolCleanupPolicyUpdate: {
		kind:        kindCleanup,
		usage:       "Change a top-level group's virtual registry cleanup policy: name at least one of enabled, cadence (1, 7, 14, 30 or 90 days), keep_n_days_after_download (1 to 365), notify_on_success and notify_on_failure. What is left out stays." + noteCleanup,
		aliases:     []string{"update virtual registry cleanup policy", "change virtual registry cleanup cadence", "disable virtual registry cleanup"},
		related:     []string{actionCleanupPolicyGet, actionCleanupPolicyDelete},
		description: "Update a group's virtual registry cleanup policy. Returns: the policy as stored after the change. See also: gitlab_virtual_registry_cleanup_policy_get.",
		params:      paramsGroup,
	},
	toolCleanupPolicyDelete: {
		kind:        kindCleanup,
		usage:       "Delete a top-level group's virtual registry cleanup policy, so no scheduled cleanup runs. Updating it with enabled false keeps its settings instead." + noteDestroy + noteCleanup,
		aliases:     []string{"delete virtual registry cleanup policy", "remove virtual registry cleanup schedule", "stop virtual registry cleanup"},
		related:     []string{actionCleanupPolicyUpdate, actionCleanupPolicyCreate},
		description: "Delete a group's virtual registry cleanup policy. Requires confirmation. Returns: a success confirmation. See also: gitlab_virtual_registry_cleanup_policy_update.",
		params:      paramsGroup,
	},
}
