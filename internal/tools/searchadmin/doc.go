// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package searchadmin implements the admin actions of GitLab's advanced
// search and Knowledge Graph indexing: the advanced search migrations
// (ee/lib/api/admin/search/migrations.rb), the rollout and rollback of the
// namespaces Elasticsearch indexes (ee/lib/api/elasticsearch_indexed_namespaces.rb,
// which GitLab marks deprecated and meant for GitLab.com), and the
// namespaces the Knowledge Graph indexes (ee/lib/api/admin/knowledge_graph.rb).
//
// client-go models none of these routes, so every request is built here
// through NewRequest.
package searchadmin
