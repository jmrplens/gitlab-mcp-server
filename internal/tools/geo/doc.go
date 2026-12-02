// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package geo implements MCP tools for GitLab Geo site management.
//
// The package wraps the GitLab Geo nodes API:
//
//   - https://docs.gitlab.com/api/geo_nodes/
//
// It also reaches the GraphQL proxy GitLab mounts for its own Geo admin pages,
// POST /geo/node_proxy/:id/graphql, which no page under doc/api describes and
// the fine-grained token reference lists under read_geo_node.
package geo
