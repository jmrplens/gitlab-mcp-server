// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_s5_test.go names the catalog actions the work item relations and
// children call on any instance, once each, for the same reason
// actions_test.go does: the static gate reads typed constants and a literal
// would be invisible to it.

package common

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// The children of a project's and a namespace's work item through the work
// item REST API (issue 1942).
const (
	actionWorkItemChildList             harness.ActionID = "issue.work_item_child_list"
	actionWorkItemChildReorder          harness.ActionID = "issue.work_item_child_reorder"
	actionNamespaceWorkItemChildList    harness.ActionID = "issue.namespace_work_item_child_list"
	actionNamespaceWorkItemChildReorder harness.ActionID = "issue.namespace_work_item_child_reorder"
)

// The eight Free relation lists of a project's work item (issue 1942).
const (
	actionWorkItemAwardEmojiList       harness.ActionID = "issue.work_item_award_emoji_list"
	actionWorkItemClosingMRList        harness.ActionID = "issue.work_item_closing_mr_list"
	actionWorkItemTodoList             harness.ActionID = "issue.work_item_todo_list"
	actionWorkItemEmailParticipantList harness.ActionID = "issue.work_item_email_participant_list"
	actionWorkItemLinkedItemList       harness.ActionID = "issue.work_item_linked_item_list"
	actionWorkItemLinkedResourceList   harness.ActionID = "issue.work_item_linked_resource_list"
	actionWorkItemRelatedBranchList    harness.ActionID = "issue.work_item_related_branch_list"
	actionWorkItemRelatedMRList        harness.ActionID = "issue.work_item_related_mr_list"
)

// The same eight lists of a namespace's work item, which a project's full
// path names (issue 1942).
const (
	actionNamespaceWorkItemAwardEmojiList       harness.ActionID = "issue.namespace_work_item_award_emoji_list"
	actionNamespaceWorkItemClosingMRList        harness.ActionID = "issue.namespace_work_item_closing_mr_list"
	actionNamespaceWorkItemTodoList             harness.ActionID = "issue.namespace_work_item_todo_list"
	actionNamespaceWorkItemEmailParticipantList harness.ActionID = "issue.namespace_work_item_email_participant_list"
	actionNamespaceWorkItemLinkedItemList       harness.ActionID = "issue.namespace_work_item_linked_item_list"
	actionNamespaceWorkItemLinkedResourceList   harness.ActionID = "issue.namespace_work_item_linked_resource_list"
	actionNamespaceWorkItemRelatedBranchList    harness.ActionID = "issue.namespace_work_item_related_branch_list"
	actionNamespaceWorkItemRelatedMRList        harness.ActionID = "issue.namespace_work_item_related_mr_list"
)
