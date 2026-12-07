// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_rroute_s2_test.go names the catalog actions the second layer of
// R-ROUTE's final stack added on a licensed instance, the epic routes of the
// Epics REST API and the group hierarchy and membership routes (issue 1605),
// as typed constants the static gate reads. A constant actions_test.go
// already declares is used here by its existing name.

package ee

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// The epic routes of the Epics REST API (issue 1955).
const (
	actionEpicEmojiList         harness.ActionID = "group.emoji_epic_list"
	actionEpicEmojiGet          harness.ActionID = "group.emoji_epic_get"
	actionEpicEmojiCreate       harness.ActionID = "group.emoji_epic_create"
	actionEpicEmojiDelete       harness.ActionID = "group.emoji_epic_delete"
	actionEpicNoteEmojiList     harness.ActionID = "group.emoji_epic_note_list"
	actionEpicNoteEmojiGet      harness.ActionID = "group.emoji_epic_note_get"
	actionEpicNoteEmojiCreate   harness.ActionID = "group.emoji_epic_note_create"
	actionEpicNoteEmojiDelete   harness.ActionID = "group.emoji_epic_note_delete"
	actionEpicRelatedList       harness.ActionID = "group.epic_related_list"
	actionEpicRelatedCreate     harness.ActionID = "group.epic_related_create"
	actionEpicRelatedDelete     harness.ActionID = "group.epic_related_delete"
	actionEpicRelatedLinkList   harness.ActionID = "group.epic_related_link_list"
	actionEpicTodoCreate        harness.ActionID = "group.epic_todo_create"
	actionEpicStateEventList    harness.ActionID = "group.event_epic_state_list"
	actionEpicStateEventGet     harness.ActionID = "group.event_epic_state_get"
	actionEpicDiscussionResolve harness.ActionID = "group.epic_discussion_resolve"
	actionEpicBoardListList     harness.ActionID = "group.epic_board_list_list"
	actionEpicBoardListGet      harness.ActionID = "group.epic_board_list_get"
)

// The group membership routes of the Enterprise Edition and a group hook's
// delivered events (issue 1943).
const (
	actionGroupHookEventList          harness.ActionID = "group.hook_event_list"
	actionGroupBillableMemberIndirect harness.ActionID = "group.group_billable_member_indirect_list"
	actionGroupMemberOverrideSet      harness.ActionID = "group.group_member_override_set"
	actionGroupMemberOverrideRemove   harness.ActionID = "group.group_member_override_remove"
	actionGroupMemberApprove          harness.ActionID = "group.group_member_approve"
	actionGroupMemberApproveAll       harness.ActionID = "group.group_member_approve_all"
	actionGroupPendingMemberList      harness.ActionID = "group.group_pending_member_list"
	actionGroupMemberStateUpdate      harness.ActionID = "group.group_member_state_update"
)
