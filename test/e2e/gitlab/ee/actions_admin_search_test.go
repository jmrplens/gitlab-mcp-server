// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_admin_search_test.go names the admin actions of search and
// indexing (issue 1947), which only a licensed instance serves, once each,
// for the reason actions_test.go gives.

package ee

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// ActiveContext, the index GitLab Duo's semantic code search reads.
const (
	actionAdminACConnectionList       harness.ActionID = "admin.active_context_connection_list"
	actionAdminACConnectionActivate   harness.ActionID = "admin.active_context_connection_activate"
	actionAdminACConnectionDeactivate harness.ActionID = "admin.active_context_connection_deactivate"
	actionAdminACCollectionUpdate     harness.ActionID = "admin.active_context_collection_update"
	actionAdminACNamespaceUpdate      harness.ActionID = "admin.active_context_namespace_update"
	actionAdminACDeadQueueClear       harness.ActionID = "admin.active_context_dead_queue_clear"
	actionAdminACDeadQueueReplay      harness.ActionID = "admin.active_context_dead_queue_replay"
)

// Zoekt, the exact code search. The read of a node's namespaces runs on the
// offline node the Docker setup seeds.
const (
	actionAdminZoektNodeList        harness.ActionID = "admin.zoekt_node_list"
	actionAdminZoektNamespaceList   harness.ActionID = "admin.zoekt_node_namespace_list"
	actionAdminZoektNamespaceAssign harness.ActionID = "admin.zoekt_node_namespace_assign"
	actionAdminZoektNamespaceRemove harness.ActionID = "admin.zoekt_node_namespace_remove"
	actionAdminZoektNamespaceUpdate harness.ActionID = "admin.zoekt_namespace_update"
	actionAdminZoektProjectIndex    harness.ActionID = "admin.zoekt_project_index"
)

// Advanced search and the Knowledge Graph.
const (
	actionAdminSearchMigrationList harness.ActionID = "admin.search_migration_list"
	actionAdminSearchMigrationGet  harness.ActionID = "admin.search_migration_get"
	actionAdminESRollout           harness.ActionID = "admin.elasticsearch_namespace_rollout"
	actionAdminESRollback          harness.ActionID = "admin.elasticsearch_namespace_rollback"
	actionAdminKGNamespaceList     harness.ActionID = "admin.knowledge_graph_namespace_list"
	actionAdminKGNamespaceEnable   harness.ActionID = "admin.knowledge_graph_namespace_enable"
	actionAdminKGNamespaceDisable  harness.ActionID = "admin.knowledge_graph_namespace_disable"
)
