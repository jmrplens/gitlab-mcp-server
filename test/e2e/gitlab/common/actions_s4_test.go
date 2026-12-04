// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_s4_test.go names the work item REST note and discussion actions
// the common scenarios call, once each, for the reason actions_test.go does:
// the static gate reads typed constants and a literal would be invisible to
// it. The group thread's resolve is the ee package's, since a group's work
// items are epics.

package common

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// The notes of a work item, through a project and through a namespace.
const (
	actionWorkItemNoteList            harness.ActionID = "issue.work_item_note_list"
	actionWorkItemNoteGet             harness.ActionID = "issue.work_item_note_get"
	actionWorkItemNoteCreate          harness.ActionID = "issue.work_item_note_create"
	actionWorkItemNoteUpdate          harness.ActionID = "issue.work_item_note_update"
	actionWorkItemNoteDelete          harness.ActionID = "issue.work_item_note_delete"
	actionNamespaceWorkItemNoteList   harness.ActionID = "issue.namespace_work_item_note_list"
	actionNamespaceWorkItemNoteGet    harness.ActionID = "issue.namespace_work_item_note_get"
	actionNamespaceWorkItemNoteCreate harness.ActionID = "issue.namespace_work_item_note_create"
	actionNamespaceWorkItemNoteUpdate harness.ActionID = "issue.namespace_work_item_note_update"
	actionNamespaceWorkItemNoteDelete harness.ActionID = "issue.namespace_work_item_note_delete"
)

// The discussion threads of a work item and their notes, through a project
// and through a namespace.
const (
	actionWorkItemDiscussionList                harness.ActionID = "issue.work_item_discussion_list"
	actionWorkItemDiscussionGet                 harness.ActionID = "issue.work_item_discussion_get"
	actionWorkItemDiscussionCreate              harness.ActionID = "issue.work_item_discussion_create"
	actionWorkItemDiscussionResolve             harness.ActionID = "issue.work_item_discussion_resolve"
	actionWorkItemDiscussionNoteList            harness.ActionID = "issue.work_item_discussion_note_list"
	actionWorkItemDiscussionNoteGet             harness.ActionID = "issue.work_item_discussion_note_get"
	actionWorkItemDiscussionNoteCreate          harness.ActionID = "issue.work_item_discussion_note_create"
	actionWorkItemDiscussionNoteUpdate          harness.ActionID = "issue.work_item_discussion_note_update"
	actionWorkItemDiscussionNoteDelete          harness.ActionID = "issue.work_item_discussion_note_delete"
	actionNamespaceWorkItemDiscussionList       harness.ActionID = "issue.namespace_work_item_discussion_list"
	actionNamespaceWorkItemDiscussionGet        harness.ActionID = "issue.namespace_work_item_discussion_get"
	actionNamespaceWorkItemDiscussionCreate     harness.ActionID = "issue.namespace_work_item_discussion_create"
	actionNamespaceWorkItemDiscussionResolve    harness.ActionID = "issue.namespace_work_item_discussion_resolve"
	actionNamespaceWorkItemDiscussionNoteList   harness.ActionID = "issue.namespace_work_item_discussion_note_list"
	actionNamespaceWorkItemDiscussionNoteGet    harness.ActionID = "issue.namespace_work_item_discussion_note_get"
	actionNamespaceWorkItemDiscussionNoteCreate harness.ActionID = "issue.namespace_work_item_discussion_note_create"
	actionNamespaceWorkItemDiscussionNoteUpdate harness.ActionID = "issue.namespace_work_item_discussion_note_update"
	actionNamespaceWorkItemDiscussionNoteDelete harness.ActionID = "issue.namespace_work_item_discussion_note_delete"
)
