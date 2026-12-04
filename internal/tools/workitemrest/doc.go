// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package workitemrest holds what the packages of GitLab's work item REST
// API share: the refusal of a call that names no namespace or no work item,
// the cursor page every list of the API takes and publishes, and the hint a
// 404 carries.
//
// GitLab mounts the API under /-/work_items/ of a project, a group and a
// namespace named by its ID or full path (lib/api/work_items/), all of it
// behind the work_item_rest_api feature flag, which is off by default and is
// checked for the caller: while it is off every route answers 404, exactly as
// it does for a work item that does not exist, so the hint names both. Every
// list pages by an opaque cursor GitLab writes into the next link of its Link
// header and never by page number, which [CursorPage] offers as page_token
// and [toolutil.KeysetContinuation] sends back.
//
// client-go keeps its work item REST service unexported (WorkItemsREST is
// commented out of the client), so the packages built on this one send every
// request through NewRequest. Each handler spells its own path format, since
// the fine-grained derivation reads a path only from a format and the pieces
// the handler escapes itself; nothing here builds a path.
package workitemrest
