// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_s6_streaming_test.go names the audit event streaming actions, once
// each, for the same reason actions_test.go does: the static gate reads typed
// constants and a literal would be invisible to it.

package ee

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// The destinations of a top-level group and of the instance.
const (
	actionAuditStreamListGroup      harness.ActionID = "audit_event.stream_list_group"
	actionAuditStreamCreateGroup    harness.ActionID = "audit_event.stream_create_group"
	actionAuditStreamUpdateGroup    harness.ActionID = "audit_event.stream_update_group"
	actionAuditStreamDeleteGroup    harness.ActionID = "audit_event.stream_delete_group"
	actionAuditStreamListInstance   harness.ActionID = "audit_event.stream_list_instance"
	actionAuditStreamCreateInstance harness.ActionID = "audit_event.stream_create_instance"
	actionAuditStreamUpdateInstance harness.ActionID = "audit_event.stream_update_instance"
	actionAuditStreamDeleteInstance harness.ActionID = "audit_event.stream_delete_instance"
)
