// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_s5_test.go names the Premium catalog actions of the work item
// relations, once each, for the same reason actions_test.go does: the static
// gate reads typed constants and a literal would be invisible to it.

package ee

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// The nine relation lists of a group's work item, an epic (issue 1942).
const (
	actionGroupWorkItemAwardEmojiList       harness.ActionID = "issue.group_work_item_award_emoji_list"
	actionGroupWorkItemClosingMRList        harness.ActionID = "issue.group_work_item_closing_mr_list"
	actionGroupWorkItemTodoList             harness.ActionID = "issue.group_work_item_todo_list"
	actionGroupWorkItemEmailParticipantList harness.ActionID = "issue.group_work_item_email_participant_list"
	actionGroupWorkItemFeatureFlagList      harness.ActionID = "issue.group_work_item_feature_flag_list"
	actionGroupWorkItemLinkedItemList       harness.ActionID = "issue.group_work_item_linked_item_list"
	actionGroupWorkItemLinkedResourceList   harness.ActionID = "issue.group_work_item_linked_resource_list"
	actionGroupWorkItemRelatedBranchList    harness.ActionID = "issue.group_work_item_related_branch_list"
	actionGroupWorkItemRelatedMRList        harness.ActionID = "issue.group_work_item_related_mr_list"
)

// The feature flag lists of a project's and a namespace's work item, which
// only GitLab's EE codebase mounts (issue 1942).
const (
	actionWorkItemFeatureFlagList          harness.ActionID = "issue.work_item_feature_flag_list"
	actionNamespaceWorkItemFeatureFlagList harness.ActionID = "issue.namespace_work_item_feature_flag_list"
)
