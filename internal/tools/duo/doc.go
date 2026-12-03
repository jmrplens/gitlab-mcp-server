// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package duo implements MCP tools for GitLab Duo: the flows of the GitLab
// Duo Agent Platform a caller starts, restarts, resumes and reads, Duo Chat,
// Code Suggestions, the natural-language Git helper, and the sessions an
// external coding agent reports on a project.
//
// client-go models none of these routes, so every request is built here with
// NewRequest. The Duo Agent Platform's own plumbing (checkpoints, events, the
// WebSocket and the gRPC stream Workhorse opens, the tokens its clients mint)
// is not exposed: the route table of the 1:1 audit declares it the protocol
// of those clients.
//
//   - https://docs.gitlab.com/api/duo_agent_platform_flows/
//   - https://docs.gitlab.com/api/chat/
//   - https://docs.gitlab.com/api/code_suggestions/
package duo
