// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package admintokens implements the admin actions of GitLab's token
// information API (lib/api/admin/token.rb): an administrator hands GitLab any
// token it issued (a personal, project, group or deploy token, a runner or
// cluster agent token, a feed token and others) and reads the record GitLab
// keeps of it, or revokes it.
//
// The token travels in the request body, never in a URL, and is never
// copied into an output, an error or a log: the record GitLab answers is
// decoded into a type that names the fields of a token's record and no field
// that could carry its value. client-go models neither route, so both
// requests are built here through NewRequest.
package admintokens
