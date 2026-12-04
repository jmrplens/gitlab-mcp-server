// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package placeholderreassignments implements MCP tools for the placeholder
// users a direct transfer import leaves behind in a top-level group: the
// download of the CSV file that lists the placeholders still to reassign,
// and the upload of that file filled in with the users each placeholder's
// contributions go to, which GitLab processes asynchronously.
//
// client-go models both routes through its GroupPlaceholderReassignmentsService,
// and each call carries the caller's context. The download is read under the
// shared download ceiling, toolutil.MaxDownloadBytes.
//
// # GitLab API References
//
//   - https://docs.gitlab.com/api/group_placeholder_reassignments/
package placeholderreassignments
