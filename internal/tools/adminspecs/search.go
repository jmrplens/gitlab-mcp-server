// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package adminspecs

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/activecontext"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/searchadmin"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/zoekt"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// searchEdition is the tier every search and indexing action needs: GitLab
// serves the routes from its EE code only, and mounts the advanced search
// migrations and the Knowledge Graph with route_setting :tier, :premium
// (ee/lib/api/admin/search/migrations.rb, ee/lib/api/admin/knowledge_graph.rb).
const searchEdition = "premium"

// The actions of search and indexing the specs below cross-link.
const (
	actionACConnectionList         = "admin.active_context_connection_list"
	actionACConnectionActivate     = "admin.active_context_connection_activate"
	actionACConnectionDeactivate   = "admin.active_context_connection_deactivate"
	actionACCollectionUpdate       = "admin.active_context_collection_update"
	actionACNamespaceUpdate        = "admin.active_context_namespace_update"
	actionACDeadQueueClear         = "admin.active_context_dead_queue_clear"
	actionACDeadQueueReplay        = "admin.active_context_dead_queue_replay"
	actionZoektNodeList            = "admin.zoekt_node_list"
	actionZoektNodeNamespaceList   = "admin.zoekt_node_namespace_list"
	actionZoektNodeNamespaceAssign = "admin.zoekt_node_namespace_assign"
	actionZoektNodeNamespaceDrop   = "admin.zoekt_node_namespace_remove"
	actionZoektNamespaceUpdate     = "admin.zoekt_namespace_update"
	actionZoektProjectIndex        = "admin.zoekt_project_index"
	actionSearchMigrationList      = "admin.search_migration_list"
	actionSearchMigrationGet       = "admin.search_migration_get"
	actionESRollout                = "admin.elasticsearch_namespace_rollout"
	actionESRollback               = "admin.elasticsearch_namespace_rollback"
	actionKGNamespaceList          = "admin.knowledge_graph_namespace_list"
	actionKGNamespaceEnable        = "admin.knowledge_graph_namespace_enable"
	actionKGNamespaceDisable       = "admin.knowledge_graph_namespace_disable"
)

// The individual tools of search and indexing, which key the metadata below.
const (
	toolACConnectionList         = "gitlab_admin_active_context_connection_list"
	toolACConnectionActivate     = "gitlab_admin_active_context_connection_activate"
	toolACConnectionDeactivate   = "gitlab_admin_active_context_connection_deactivate"
	toolACCollectionUpdate       = "gitlab_admin_active_context_collection_update"
	toolACNamespaceUpdate        = "gitlab_admin_active_context_namespace_update"
	toolACDeadQueueClear         = "gitlab_admin_active_context_dead_queue_clear"
	toolACDeadQueueReplay        = "gitlab_admin_active_context_dead_queue_replay"
	toolZoektNodeList            = "gitlab_admin_zoekt_node_list"
	toolZoektNodeNamespaceList   = "gitlab_admin_zoekt_node_namespace_list"
	toolZoektNodeNamespaceAssign = "gitlab_admin_zoekt_node_namespace_assign"
	toolZoektNodeNamespaceDrop   = "gitlab_admin_zoekt_node_namespace_remove"
	toolZoektNamespaceUpdate     = "gitlab_admin_zoekt_namespace_update"
	toolZoektProjectIndex        = "gitlab_admin_zoekt_project_index"
	toolSearchMigrationList      = "gitlab_admin_search_migration_list"
	toolSearchMigrationGet       = "gitlab_admin_search_migration_get"
	toolESRollout                = "gitlab_admin_elasticsearch_namespace_rollout"
	toolESRollback               = "gitlab_admin_elasticsearch_namespace_rollback"
	toolKGNamespaceList          = "gitlab_admin_knowledge_graph_namespace_list"
	toolKGNamespaceEnable        = "gitlab_admin_knowledge_graph_namespace_enable"
	toolKGNamespaceDisable       = "gitlab_admin_knowledge_graph_namespace_disable"
)

// searchSpecs returns the admin actions of search and indexing issue 1947
// reaches: ActiveContext, the index GitLab Duo's semantic code search reads,
// Zoekt, the exact code search, the advanced search migrations and the
// Elasticsearch namespace rollout, and the namespaces the Knowledge Graph
// indexes.
func searchSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		searchPremium(adminReadSpec("active_context_connection_list", ownerActiveContext, toolutil.RouteAction(client, activecontext.ListConnections), toolACConnectionList)),
		searchPremium(searchConfirmedUpdateSpec("active_context_connection_activate", ownerActiveContext, toolutil.RouteAction(client, activecontext.ActivateConnection), toolACConnectionActivate)),
		searchPremium(searchConfirmedUpdateSpec("active_context_connection_deactivate", ownerActiveContext, toolutil.RouteAction(client, activecontext.DeactivateConnection), toolACConnectionDeactivate)),
		searchPremium(adminUpdateSpec("active_context_collection_update", ownerActiveContext, toolutil.RouteAction(client, activecontext.UpdateCollection), toolACCollectionUpdate)),
		searchPremium(searchEnums(adminUpdateSpec("active_context_namespace_update", ownerActiveContext, toolutil.RouteAction(client, activecontext.UpdateNamespace), toolACNamespaceUpdate),
			toolutil.SchemaEnumOverride("state", "pending", "ready"))),
		searchPremium(adminDeleteSpec("active_context_dead_queue_clear", ownerActiveContext, toolutil.DestructiveAction(client, activecontext.ClearDeadQueue), toolACDeadQueueClear)),
		searchPremium(searchEnums(adminCreateSpec("active_context_dead_queue_replay", ownerActiveContext, toolutil.RouteAction(client, activecontext.ReplayDeadQueue), toolACDeadQueueReplay),
			toolutil.SchemaEnumOverride("source_queue", "dead_queue", "retry_queue", "code_retry"))),
		searchPremium(adminReadSpec("zoekt_node_list", ownerZoekt, toolutil.RouteAction(client, zoekt.ListNodes), toolZoektNodeList)),
		searchPremium(adminReadSpec("zoekt_node_namespace_list", ownerZoekt, toolutil.RouteAction(client, zoekt.ListNodeNamespaces), toolZoektNodeNamespaceList)),
		searchPremium(adminUpdateSpec("zoekt_node_namespace_assign", ownerZoekt, toolutil.RouteAction(client, zoekt.AssignNodeNamespace), toolZoektNodeNamespaceAssign)),
		searchPremium(adminDeleteSpec("zoekt_node_namespace_remove", ownerZoekt, toolutil.DestructiveVoidAction(client, zoekt.RemoveNodeNamespace), toolZoektNodeNamespaceDrop)),
		searchPremium(adminUpdateSpec("zoekt_namespace_update", ownerZoekt, toolutil.RouteAction(client, zoekt.UpdateNamespace), toolZoektNamespaceUpdate)),
		searchPremium(adminUpdateSpec("zoekt_project_index", ownerZoekt, toolutil.RouteAction(client, zoekt.IndexProject), toolZoektProjectIndex)),
		searchPremium(adminReadSpec("search_migration_list", ownerSearchAdmin, toolutil.RouteAction(client, searchadmin.ListMigrations), toolSearchMigrationList)),
		searchPremium(adminReadSpec("search_migration_get", ownerSearchAdmin, toolutil.RouteAction(client, searchadmin.GetMigration).WrapNamedNotFound("Advanced Search Migration",
			[]string{"list the migrations with admin.search_migration_list and name one by its version or its name"}, "migration_id"), toolSearchMigrationGet)),
		searchPremium(searchEnums(adminUpdateSpec("elasticsearch_namespace_rollout", ownerSearchAdmin, toolutil.RouteAction(client, searchadmin.RolloutNamespaces), toolESRollout),
			searchPlanEnum)),
		searchPremium(searchEnums(searchConfirmedUpdateSpec("elasticsearch_namespace_rollback", ownerSearchAdmin, toolutil.RouteAction(client, searchadmin.RollbackNamespaces), toolESRollback),
			searchPlanEnum)),
		searchPremium(adminReadSpec("knowledge_graph_namespace_list", ownerSearchAdmin, toolutil.RouteAction(client, searchadmin.ListKGNamespaces), toolKGNamespaceList)),
		searchPremium(adminUpdateSpec("knowledge_graph_namespace_enable", ownerSearchAdmin, toolutil.RouteAction(client, searchadmin.EnableKGNamespace), toolKGNamespaceEnable)),
		searchPremium(adminDeleteSpec("knowledge_graph_namespace_disable", ownerSearchAdmin, toolutil.DestructiveVoidAction(client, searchadmin.DisableKGNamespace), toolKGNamespaceDisable)),
	}
}

// searchPlanEnum is the plans GitLab rolls Elasticsearch indexing out to:
// GitlabSubscriptions::SystemDefined::Plan::PAID_HOSTED_PLANS, the values:
// list of the rollout and rollback routes
// (ee/lib/api/elasticsearch_indexed_namespaces.rb).
var searchPlanEnum = toolutil.SchemaEnumOverride("plan",
	"bronze", "silver", "premium", "gold", "ultimate", "ultimate_trial", "ultimate_trial_paid_customer", "premium_trial", "opensource")

// searchPremium marks spec as one GitLab serves on Premium and above.
func searchPremium(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.Edition = searchEdition
	return spec
}

// searchEnums publishes the value lists GitLab enforces on spec's
// parameters, each taken from the route's values: declaration.
func searchEnums(spec toolutil.ActionSpec, overrides ...toolutil.InputSchemaOverride) toolutil.ActionSpec {
	spec.InputSchemaOverrides = append(spec.InputSchemaOverrides, overrides...)
	return spec
}

// searchConfirmedUpdateSpec is an update that asks for confirmation. Three
// actions take it:
//
//   - active_context_connection_activate: GitLab deactivates the connection
//     that was active before (Connection#activate!,
//     ee/app/models/ai/active_context/connection.rb), which has the same
//     effect as deactivating it by hand: its indexed data is dropped and the
//     connection deleted in the background.
//   - active_context_connection_deactivate: GitLab drops the connection's
//     indexed data and deletes the connection in the background, so semantic
//     code search has nothing to read until another connection is activated
//     and indexes again.
//   - elasticsearch_namespace_rollback: the namespaces above the percentage
//     leave the Elasticsearch index, and advanced search stops finding their
//     content until they are rolled out and indexed again.
func searchConfirmedUpdateSpec(name, owner string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := adminOptions(owner, individualTool)
	options.Destructive = true
	return toolutil.NewUpdateActionSpec(name, route, options)
}

// Parameter guidance the search and indexing actions share.
var (
	guidanceACConnectionID = toolutil.ParameterGuidance{
		SemanticRole:   "active_context_connection_id",
		ValueSource:    "Connection numeric ID from admin.active_context_connection_list output. Leave it out to use the active connection.",
		ExampleBinding: "params.connection_id:1",
	}
	guidanceZoektNodeID = toolutil.ParameterGuidance{
		SemanticRole:   "zoekt_node_id",
		ValueSource:    "Node numeric ID from admin.zoekt_node_list output. GitLab's routes call a node a shard.",
		ExampleBinding: "params.node_id:1",
	}
	guidanceZoektAssignNodeID = toolutil.ParameterGuidance{
		SemanticRole:     "zoekt_node_id",
		ValueSource:      "Node numeric ID from admin.zoekt_node_list output, or 0 to enable the namespace for exact code search without assigning it a node. GitLab's routes call a node a shard.",
		ExampleBinding:   "params.node_id:0",
		CommonConfusions: []string{"0 is not a missing value here: GitLab reads it as no node and answers zoekt_node_id null."},
	}
	guidanceZoektRemoveNodeID = toolutil.ParameterGuidance{
		SemanticRole:     "zoekt_node_id",
		ValueSource:      "Node numeric ID from admin.zoekt_node_list output, or 0 to remove the namespace's index from every node. GitLab's routes call a node a shard.",
		ExampleBinding:   "params.node_id:0",
		CommonConfusions: []string{"0 is not a missing value here: GitLab skips the node lookup and deletes the namespace's index on every node."},
	}
	guidanceZoektNamespaceID = toolutil.ParameterGuidance{
		SemanticRole:     "namespace_id",
		ValueSource:      "Numeric ID of a group or user namespace. GitLab indexes the namespace's root namespace.",
		ExampleBinding:   "params.namespace_id:42",
		CommonConfusions: []string{"A path is refused here. Pass the namespace's numeric ID."},
	}
	guidanceZoektRemoveNamespaceID = toolutil.ParameterGuidance{
		SemanticRole:   "root_namespace_id",
		ValueSource:    "Numeric ID of the top-level group or user namespace that was enabled for exact code search.",
		ExampleBinding: "params.namespace_id:42",
		CommonConfusions: []string{
			"GitLab looks the enabled namespace up by the root namespace only, so a subgroup's ID removes nothing and is still answered as a success. Pass its top-level group.",
			"A path is refused here. Pass the namespace's numeric ID.",
		},
	}
	guidanceRootNamespace = toolutil.ParameterGuidance{
		SemanticRole:     "root_namespace",
		ValueSource:      "Numeric ID or full path of a top-level group.",
		ExampleBinding:   `params.namespace_id:"my-group"`,
		CommonConfusions: []string{"GitLab refuses a subgroup with 400. Pass its top-level group."},
	}
	guidanceRolloutPercentage = toolutil.ParameterGuidance{
		SemanticRole:   "rollout_percentage",
		ValueSource:    "A percentage from 0 to 100 of the plan's namespaces. A rollout never lowers the share already indexed and a rollback never raises it.",
		ExampleBinding: "params.percentage:10",
	}
)

// searchMeta is the discovery metadata of the actions searchSpecs returns,
// keyed by individual tool name as adminActionMeta is.
var searchMeta = map[string]adminActionMetaEntry{
	toolACConnectionList: {
		usage:       "List the ActiveContext connections, the vector stores GitLab Duo's semantic code search indexes code into, and which one is active. Premium, administrators only.",
		aliases:     []string{"list active context connections", "semantic code search connections", "vector store connections"},
		related:     []string{actionACConnectionActivate, actionACConnectionDeactivate, actionACCollectionUpdate},
		description: "List ActiveContext connections. Returns: every connection with its name, adapter, prefix and whether it is active. See also: gitlab_admin_active_context_connection_activate, gitlab_admin_active_context_connection_deactivate.",
	},
	toolACConnectionActivate: {
		usage:       "Make an ActiveContext connection the active one by connection_id. GitLab deactivates the connection active before it, then drops that connection's indexed data and deletes it in the background. Requires confirmation.",
		aliases:     []string{"activate active context connection", "switch semantic search connection", "enable vector store connection"},
		related:     []string{actionACConnectionList, actionACConnectionDeactivate},
		description: "Activate an ActiveContext connection. GitLab drops the previously active connection's indexed data and deletes it. Requires confirmation. Returns: the connection, now active. See also: gitlab_admin_active_context_connection_list, gitlab_admin_active_context_connection_deactivate.",
		guidance:    map[string]toolutil.ParameterGuidance{"connection_id": guidanceACConnectionID},
	},
	toolACConnectionDeactivate: {
		usage:       "Deactivate an ActiveContext connection, the active one when connection_id is left out. GitLab then drops its indexed data and deletes the connection in the background. Requires confirmation.",
		aliases:     []string{"deactivate active context connection", "disable semantic search connection", "remove vector store connection"},
		related:     []string{actionACConnectionList, actionACConnectionActivate},
		description: "Deactivate an ActiveContext connection. Requires confirmation. Returns: the connection as it was deactivated. See also: gitlab_admin_active_context_connection_list, gitlab_admin_active_context_connection_activate.",
		guidance:    map[string]toolutil.ParameterGuidance{"connection_id": guidanceACConnectionID},
	},
	toolACCollectionUpdate: {
		usage:       "Change how many shards the code queues or the retry queue of an ActiveContext collection have, the shard limit of the code queues, or a count and the limit. The collection is named by its name or ID, on the active connection unless connection_id names another. At least one of the three is required, and the two shard counts cannot change in one call.",
		aliases:     []string{"update active context collection", "active context queue shards", "semantic search collection options"},
		related:     []string{actionACConnectionList, actionACNamespaceUpdate},
		description: "Update an ActiveContext collection's queue options. Returns: the collection with its options. See also: gitlab_admin_active_context_connection_list.",
		guidance: map[string]toolutil.ParameterGuidance{
			"collection_id": {
				SemanticRole:   "active_context_collection",
				ValueSource:    "Name or numeric ID of a collection of the connection. GitLab's code collection is the one semantic code search reads.",
				ExampleBinding: "params.collection_id:1",
			},
			"connection_id": guidanceACConnectionID,
		},
	},
	toolACNamespaceUpdate: {
		usage:       "Move a namespace enabled for semantic code search to the pending indexing state, so it is indexed again, or to ready.",
		aliases:     []string{"reindex namespace semantic search", "active context namespace state", "set enabled namespace state"},
		related:     []string{actionACConnectionList, actionACCollectionUpdate},
		description: "Update an ActiveContext enabled namespace's state. Returns: the enabled namespace with its new state. See also: gitlab_admin_active_context_connection_list.",
		guidance: map[string]toolutil.ParameterGuidance{
			"namespace_id": {
				SemanticRole:   "namespace",
				ValueSource:    "Numeric ID or full path of a namespace enabled for semantic code search.",
				ExampleBinding: `params.namespace_id:"my-group"`,
			},
			"connection_id": guidanceACConnectionID,
		},
	},
	toolACDeadQueueClear: {
		usage:       "Remove every item from the ActiveContext dead queue, where items that failed to index end up, and get how many were removed. Requires confirmation.",
		aliases:     []string{"clear active context dead queue", "purge failed indexing items", "empty semantic search dead queue"},
		related:     []string{actionACDeadQueueReplay, actionACConnectionList},
		description: "Clear the ActiveContext dead queue. Requires confirmation. Returns: how many items were cleared. See also: gitlab_admin_active_context_dead_queue_replay.",
	},
	toolACDeadQueueReplay: {
		usage:       "Enqueue the background task that replays the items of the ActiveContext dead queue, or of one of the two retry queues, into another queue, such as retry_queue or code, on the active connection. Nothing is enqueued while the source is the dead queue and it is empty. Needs GitLab 19.7 or later, which named the two queues apart.",
		aliases:     []string{"replay active context dead queue", "retry failed indexing items", "requeue semantic search items"},
		related:     []string{actionACDeadQueueClear, actionACConnectionList},
		description: "Replay the ActiveContext dead queue. Returns: whether a task was enqueued, the target queue and the task ID. See also: gitlab_admin_active_context_dead_queue_clear.",
		guidance: map[string]toolutil.ParameterGuidance{
			"source_queue": {
				SemanticRole:   "active_context_queue",
				ValueSource:    "dead_queue, for the items that failed to index, or the retry_queue or code_retry queue.",
				ExampleBinding: `params.source_queue:"dead_queue"`,
			},
			"target_queue": {
				SemanticRole:   "active_context_queue",
				ValueSource:    "Name of an ActiveContext queue, such as retry_queue, code_retry, second_retry_queue, code or code_backfill. GitLab's refusal lists the valid ones.",
				ExampleBinding: `params.target_queue:"retry_queue"`,
			},
		},
	},
	toolZoektNodeList: {
		usage:       "List the Zoekt nodes that serve exact code search, with their index and search base URLs. Premium, administrators only.",
		aliases:     []string{"list zoekt nodes", "list zoekt shards", "exact code search nodes"},
		related:     []string{actionZoektNodeNamespaceList, actionZoektNodeNamespaceAssign, actionZoektProjectIndex},
		description: "List Zoekt nodes. Returns: every node with its ID and base URLs. See also: gitlab_admin_zoekt_node_namespace_list, gitlab_admin_zoekt_node_namespace_assign.",
	},
	toolZoektNodeNamespaceList: {
		usage:       "List the namespaces a Zoekt node indexes, the twenty enabled most recently at most.",
		aliases:     []string{"zoekt node namespaces", "zoekt indexed namespaces", "namespaces on zoekt shard"},
		related:     []string{actionZoektNodeList, actionZoektNodeNamespaceAssign, actionZoektNodeNamespaceDrop},
		description: "List a Zoekt node's indexed namespaces. Returns: the namespaces with their node and replica override. See also: gitlab_admin_zoekt_node_list, gitlab_admin_zoekt_node_namespace_remove.",
		guidance:    map[string]toolutil.ParameterGuidance{"node_id": guidanceZoektNodeID},
	},
	toolZoektNodeNamespaceAssign: {
		usage:       "Enable a namespace's root namespace for exact code search and assign its index to a Zoekt node, or to no node when node_id is 0, optionally enabling it for searching. GitLab serves it only while the zoekt_indexing_enabled setting is on.",
		aliases:     []string{"add namespace to zoekt node", "enable zoekt indexing for namespace", "assign namespace to zoekt shard"},
		related:     []string{actionZoektNodeNamespaceList, actionZoektNodeNamespaceDrop, actionZoektNamespaceUpdate},
		description: "Add a namespace to a Zoekt node, or enable it with no node. Returns: the enabled namespace with its node. See also: gitlab_admin_zoekt_node_namespace_list, gitlab_admin_zoekt_node_namespace_remove.",
		guidance:    map[string]toolutil.ParameterGuidance{"node_id": guidanceZoektAssignNodeID, "namespace_id": guidanceZoektNamespaceID},
	},
	toolZoektNodeNamespaceDrop: {
		usage:       "Remove a top-level namespace from exact code search: GitLab deletes its index on the node named, or on every node when node_id is 0, and disables the namespace. Requires confirmation.",
		aliases:     []string{"remove namespace from zoekt node", "disable zoekt indexing for namespace", "drop zoekt index"},
		related:     []string{actionZoektNodeNamespaceList, actionZoektNodeNamespaceAssign},
		description: "Remove a namespace from a Zoekt node, or from every node. Requires confirmation. Returns: a confirmation that the namespace was removed. See also: gitlab_admin_zoekt_node_namespace_assign, gitlab_admin_zoekt_node_namespace_list.",
		guidance:    map[string]toolutil.ParameterGuidance{"node_id": guidanceZoektRemoveNodeID, "namespace_id": guidanceZoektRemoveNamespaceID},
	},
	toolZoektNamespaceUpdate: {
		usage:       "Override the number of replicas Zoekt keeps of an enabled namespace's index, or leave the number out to remove the override. GitLab serves it only while the zoekt_indexing_enabled setting is on.",
		aliases:     []string{"zoekt replica override", "set zoekt namespace replicas", "update zoekt enabled namespace"},
		related:     []string{actionZoektNodeNamespaceList, actionZoektNodeNamespaceAssign},
		description: "Update a Zoekt enabled namespace's replica override. Returns: the enabled namespace with its override. See also: gitlab_admin_zoekt_node_namespace_list.",
		guidance: map[string]toolutil.ParameterGuidance{
			"namespace_id": {
				SemanticRole:   "namespace",
				ValueSource:    "Numeric ID or full path of a namespace enabled for exact code search. GitLab reads its root namespace.",
				ExampleBinding: `params.namespace_id:"my-group"`,
			},
		},
	},
	toolZoektProjectIndex: {
		usage:       "Queue the indexing of one project's repository in Zoekt by project_id. GitLab serves it only while the zoekt_indexing_enabled setting is on.",
		aliases:     []string{"zoekt index project", "reindex project exact code search", "trigger zoekt indexing"},
		related:     []string{actionZoektNodeList, actionZoektNodeNamespaceAssign},
		description: "Index a project in Zoekt. Returns: the ID of the queued job. See also: gitlab_admin_zoekt_node_list.",
		guidance: map[string]toolutil.ParameterGuidance{
			"project_id": {
				SemanticRole:     "project_id",
				ValueSource:      "Numeric project ID from project.get or project.list output.",
				ExampleBinding:   "params.project_id:42",
				CommonConfusions: []string{"A project path is refused here. Pass the numeric ID."},
			},
		},
	},
	toolSearchMigrationList: {
		usage:       "List the advanced search migrations GitLab ships, with whether each completed or is obsolete. GitLab serves it only while Elasticsearch indexing is on.",
		aliases:     []string{"list advanced search migrations", "elasticsearch migrations", "search migration status"},
		related:     []string{actionSearchMigrationGet, actionESRollout},
		description: "List advanced search migrations. Returns: every migration with version, name, times and completion. See also: gitlab_admin_search_migration_get.",
	},
	toolSearchMigrationGet: {
		usage:       "Get one advanced search migration by its version or name, with the state it stored. GitLab serves it only while Elasticsearch indexing is on.",
		aliases:     []string{"get advanced search migration", "elasticsearch migration details", "search migration state"},
		related:     []string{actionSearchMigrationList},
		description: "Get an advanced search migration. Returns: the migration with its times, completion and stored state. See also: gitlab_admin_search_migration_list.",
		guidance: map[string]toolutil.ParameterGuidance{
			"migration_id": {
				SemanticRole:   "search_migration",
				ValueSource:    "Version or name of a migration from admin.search_migration_list output.",
				ExampleBinding: `params.migration_id:"BackfillHiddenOnMergeRequests"`,
			},
		},
	},
	toolESRollout: {
		usage:       "Queue the rollout of Elasticsearch indexing to a percentage of one plan's namespaces on GitLab 19.6 and older, where a percentage below the share already rolled out changes nothing. From 19.7 GitLab accepts the request, does nothing and answers no job. The route is deprecated and meant for GitLab.com.",
		aliases:     []string{"elasticsearch namespace rollout", "roll out advanced search indexing", "index namespaces percentage"},
		related:     []string{actionESRollback, actionSearchMigrationList},
		description: "Roll out Elasticsearch indexing to a share of namespaces. Returns: the ID of the queued job, left out from GitLab 19.7, which queues none. See also: gitlab_admin_elasticsearch_namespace_rollback.",
		guidance:    map[string]toolutil.ParameterGuidance{"percentage": guidanceRolloutPercentage},
	},
	toolESRollback: {
		usage:       "Queue the rollback of Elasticsearch indexing to a percentage of one plan's namespaces on GitLab 19.6 and older, removing the rest from the index. From 19.7 GitLab accepts the request, does nothing and answers no job. The route is deprecated and meant for GitLab.com. Requires confirmation.",
		aliases:     []string{"elasticsearch namespace rollback", "roll back advanced search indexing", "unindex namespaces percentage"},
		related:     []string{actionESRollout, actionSearchMigrationList},
		description: "Roll back Elasticsearch indexing to a share of namespaces. Requires confirmation. Returns: the ID of the queued job, left out from GitLab 19.7, which queues none. See also: gitlab_admin_elasticsearch_namespace_rollout.",
		guidance:    map[string]toolutil.ParameterGuidance{"percentage": guidanceRolloutPercentage},
	},
	toolKGNamespaceList: {
		usage:       "List the namespaces the Knowledge Graph indexes, the twenty enabled most recently at most. Premium with the Knowledge Graph licensed, administrators only.",
		aliases:     []string{"list knowledge graph namespaces", "orbit enabled namespaces", "knowledge graph indexing"},
		related:     []string{actionKGNamespaceEnable, actionKGNamespaceDisable},
		description: "List Knowledge Graph namespaces. Returns: the enabled namespaces with their root namespace and time. See also: gitlab_admin_knowledge_graph_namespace_enable, gitlab_admin_knowledge_graph_namespace_disable.",
	},
	toolKGNamespaceEnable: {
		usage:       "Enable the Knowledge Graph for a top-level group, so GitLab indexes it.",
		aliases:     []string{"enable knowledge graph", "index group in knowledge graph", "orbit enable namespace"},
		related:     []string{actionKGNamespaceList, actionKGNamespaceDisable},
		description: "Enable the Knowledge Graph for a namespace. Returns: the enabled namespace. See also: gitlab_admin_knowledge_graph_namespace_list, gitlab_admin_knowledge_graph_namespace_disable.",
		guidance:    map[string]toolutil.ParameterGuidance{"namespace_id": guidanceRootNamespace},
	},
	toolKGNamespaceDisable: {
		usage:       "Disable the Knowledge Graph for a top-level group, so GitLab stops indexing it. Requires confirmation.",
		aliases:     []string{"disable knowledge graph", "stop knowledge graph indexing", "orbit disable namespace"},
		related:     []string{actionKGNamespaceList, actionKGNamespaceEnable},
		description: "Disable the Knowledge Graph for a namespace. Requires confirmation. Returns: a confirmation that it was disabled. See also: gitlab_admin_knowledge_graph_namespace_enable, gitlab_admin_knowledge_graph_namespace_list.",
		guidance:    map[string]toolutil.ParameterGuidance{"namespace_id": guidanceRootNamespace},
	},
}
