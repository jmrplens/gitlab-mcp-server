// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package workitemrelations implements MCP tools for what the work item REST
// API lists around one work item: its emoji reactions, the merge requests
// that close it and those that mention it, the caller's to-do items on it,
// its email participants, the feature flags and the items linked to it, the
// resources linked to it and the branches named after it.
//
// Each list is served at three scopes, a project's work item
// (/projects/:id/-/work_items/:work_item_iid), a namespace's named by its ID
// or full path (/namespaces/:id/...), which reaches a project's as well as a
// group's, and a group's (/groups/:id/...), whose work items are epics. One
// action answers each route, so the twenty-seven actions join the issue
// catalog group as issue.work_item_*, issue.namespace_work_item_* and
// issue.group_work_item_*.
//
// GitLab serves the API only while the work_item_rest_api feature flag is on
// for the caller, which it is not by default, and answers 404 while it is
// off, as it does for a work item that does not exist. Every list pages by an
// opaque cursor: the next page is named by the next link GitLab writes, which
// the output publishes as next_page_token. client-go models none of these
// routes, so every request is built through NewRequest with the caller's
// context.
package workitemrelations
