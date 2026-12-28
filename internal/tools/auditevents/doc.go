// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package auditevents implements MCP tools for GitLab audit event operations.
//
// The package wraps the GitLab Audit events API and, over GraphQL, the
// streaming of those events to the destinations of a group or of the
// instance, the filters of each destination and the event types there are:
//
//   - https://docs.gitlab.com/api/audit_events/
//   - https://docs.gitlab.com/user/compliance/audit_event_types/
//   - https://docs.gitlab.com/api/graphql/audit_event_streaming_groups/
//   - https://docs.gitlab.com/api/graphql/audit_event_streaming_instances/
//
// A destination holds credentials: its token, the values of its custom
// headers and whatever its address carries. No answer, error or question of
// this package shows one, except the token GitLab generates for a new HTTP
// destination, which the create answers once.
package auditevents
