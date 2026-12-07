// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package zoekt implements the admin actions of GitLab's Zoekt API
// (ee/lib/api/admin/search/zoekt.rb), the exact code search GitLab Premium
// serves on self-managed instances: the Zoekt nodes and the namespaces each
// indexes, the assignment of a namespace to a node and its removal, the
// replica count of an enabled namespace, and the indexing of one project.
//
// GitLab still spells a node "shard" in the routes, which this package keeps
// in the paths and nowhere else. client-go models none of these routes, so
// every request is built here through NewRequest.
package zoekt
