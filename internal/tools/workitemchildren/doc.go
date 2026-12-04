// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package workitemchildren implements MCP tools for the children of a work
// item through the work item REST API: listing them a page at a time and
// moving one of them before or after a sibling.
//
// Each is served for a project's work item (/projects/:id/-/work_items/...)
// and for a namespace's named by its ID or full path (/namespaces/:id/...),
// which reaches a project's as well as a group's, so the four actions join the
// issue catalog group as issue.work_item_child_* and
// issue.namespace_work_item_child_*. A group's are reached through
// group.epic_issue_list and group.epic_issue_update over GraphQL.
//
// GitLab serves the API only while the work_item_rest_api feature flag is on
// for the caller, which it is not by default, and answers 404 while it is
// off, as it does for a work item that does not exist. The list pages by an
// opaque cursor. client-go models none of these routes, so every request is
// built through NewRequest with the caller's context.
package workitemchildren
