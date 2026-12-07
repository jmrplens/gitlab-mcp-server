// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package workitemnotes implements MCP tools for the notes of a work item
// through GitLab's work item REST API: listing, reading, creating, updating
// and deleting a note of a project's work item and of a work item of a
// namespace named by its ID or full path (a project's namespace, a group's or
// a user's).
//
// The issue notes API (issue.note_*) reaches the same notes of an issue; these
// routes reach them for any work item type, under /-/work_items/ of the
// project or the namespace. GitLab serves them behind the work_item_rest_api
// feature flag, off by default, and answers 404 while it is off. client-go
// models none of the ten routes, so every request is built through
// NewRequest with the caller's context, and the Note entity decodes into
// client-go's Note with what the captured answer adds.
//
// A group's work item notes are reached over GraphQL by group.epic_note_*,
// which R-ROUTE records as the routes' covering actions.
package workitemnotes
