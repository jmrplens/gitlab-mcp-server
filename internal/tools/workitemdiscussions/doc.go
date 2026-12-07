// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package workitemdiscussions implements MCP tools for the discussion threads
// of a work item through GitLab's work item REST API: listing, starting,
// reading and resolving the threads of a project's work item and of a work
// item of a namespace named by its ID or full path, listing, replying to,
// reading, editing, resolving and deleting the notes of a thread, and
// resolving a thread of a group's work item (an epic).
//
// The issue discussions API (issue.discussion_*) reaches the same threads of
// an issue; these routes reach them for any work item type, under
// /-/work_items/ of the project, the namespace or the group. GitLab serves
// them behind the work_item_rest_api feature flag, off by default, and
// answers 404 while it is off. client-go models none of the nineteen routes,
// so every request is built through NewRequest with the caller's context,
// and the Discussion and Note entities decode into client-go's types with
// what the captured answer adds.
//
// A group's work item threads are read, started and replied to over GraphQL
// by group.epic_discussion_*, which R-ROUTE records as those routes' covering
// actions; the one group route no GraphQL action covers, the resolve, is
// issue.group_work_item_discussion_resolve, a Premium action since a group's
// work items are epics.
package workitemdiscussions
