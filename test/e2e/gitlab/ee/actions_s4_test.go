// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_s4_test.go names the work item REST actions the epic thread
// scenario calls, once each, for the reason actions_test.go does. The thread
// is started through the namespace route, a Free action the common package
// drives on a project too, because only that route opens a thread an epic
// can resolve; the group route resolves it.

package ee

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// A group work item's thread, started through its namespace and resolved
// through its group.
const (
	actionNamespaceWorkItemDiscussionCreate harness.ActionID = "issue.namespace_work_item_discussion_create"
	actionGroupWorkItemDiscussionResolve    harness.ActionID = "issue.group_work_item_discussion_resolve"
)
