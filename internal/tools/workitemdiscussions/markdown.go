// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemdiscussions

import "github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"

// The next steps the cards and pages write, each naming its own scope's
// action, so a step continues where the call was made.
const (
	hintStepSee        = "see a full thread, given its discussion_id"
	hintStepReplyTo    = "reply to a thread"
	hintStepStart      = "start a new thread"
	hintStepReply      = "reply to this thread"
	hintStepResolve    = "resolve or reopen this thread"
	hintStepEditNote   = "edit a note, given its note_id"
	hintStepPage       = "page through the notes of a long thread"
	hintStepEditThis   = "edit or resolve this note, given its note_id"
	hintStepRemoveThis = "remove this note, given its note_id"
	hintStepReadOne    = "read one note, given its note_id"
	hintStepThreads    = "read the work item's threads"
)

// FormatListMarkdown renders a page of a project work item's threads.
func FormatListMarkdown(out ListOutput) string {
	return formatThreadList(out.Discussions, out.Pagination,
		toolutil.HintAction(actionDiscussionGet, hintStepSee),
		toolutil.HintAction(actionDiscussionNoteCreate, hintStepReplyTo),
		toolutil.HintAction(actionDiscussionCreate, hintStepStart),
	)
}

// FormatNamespaceListMarkdown renders a page of a namespace work item's
// threads.
func FormatNamespaceListMarkdown(out NamespaceListOutput) string {
	return formatThreadList(out.Discussions, out.Pagination,
		toolutil.HintAction(actionNamespaceDiscussionGet, hintStepSee),
		toolutil.HintAction(actionNamespaceDiscussionNoteCreate, hintStepReplyTo),
		toolutil.HintAction(actionNamespaceDiscussionCreate, hintStepStart),
	)
}

// formatQuickActionsOnly renders the answer to a create, a reply or an edit
// whose body held only quick actions: GitLab ran them and kept no note or
// thread, so the card says what the commands did, and for an edit names
// deletedNoteID, the note GitLab deleted (0 otherwise), with next steps
// toward the work item and listHint, the step toward its scope's thread list.
func formatQuickActionsOnly(title string, deletedNoteID int64, status toolutil.QuickActionsStatusOutput, listHint string) string {
	return toolutil.FormatNoteCommandsOnlyMarkdown(title, deletedNoteID, status,
		toolutil.HintAction(actionWorkItemGet, "see what the quick actions changed on the work item"),
		listHint,
	)
}

// FormatMarkdown renders a thread of a project's work item with its notes,
// or, for a create whose body held only quick actions, what the commands
// did, since GitLab opened no thread.
func FormatMarkdown(out Output) string {
	if toolutil.QuickActionsOnly(out.QuickActionsStatus) {
		return formatQuickActionsOnly("Work Item Discussion", 0, *out.QuickActionsStatus, toolutil.HintAction(actionDiscussionList, hintStepThreads))
	}
	return toolutil.FormatDiscussionMarkdown(toolutil.DiscussionThreadOutput(out).MarkdownDiscussion(),
		toolutil.HintAction(actionDiscussionNoteCreate, hintStepReply),
		toolutil.HintAction(actionDiscussionResolve, hintStepResolve),
		toolutil.HintAction(actionDiscussionNoteUpdate, hintStepEditNote),
		toolutil.HintAction(actionDiscussionNoteList, hintStepPage),
	)
}

// FormatNamespaceMarkdown renders a thread of a namespace's work item, or
// the commands a create whose body held only quick actions ran.
func FormatNamespaceMarkdown(out NamespaceOutput) string {
	if toolutil.QuickActionsOnly(out.QuickActionsStatus) {
		return formatQuickActionsOnly("Work Item Discussion", 0, *out.QuickActionsStatus, toolutil.HintAction(actionNamespaceDiscussionList, hintStepThreads))
	}
	return toolutil.FormatDiscussionMarkdown(toolutil.DiscussionThreadOutput(out).MarkdownDiscussion(),
		toolutil.HintAction(actionNamespaceDiscussionNoteCreate, hintStepReply),
		toolutil.HintAction(actionNamespaceDiscussionResolve, hintStepResolve),
		toolutil.HintAction(actionNamespaceDiscussionNoteUpdate, hintStepEditNote),
		toolutil.HintAction(actionNamespaceDiscussionNoteList, hintStepPage),
	)
}

// FormatGroupMarkdown renders a thread of a group's work item as the group
// resolve answers it; the group's threads are read and replied to through
// the epic discussion actions.
func FormatGroupMarkdown(out GroupOutput) string {
	return toolutil.FormatDiscussionMarkdown(toolutil.DiscussionThreadOutput(out).MarkdownDiscussion(),
		toolutil.HintAction(actionGroupDiscussionResolve, "resolve or reopen this thread again"),
		toolutil.HintAction(actionEpicDiscussionGet, "read this thread of the epic"),
	)
}

// FormatNoteMarkdown renders a note of a project work item's thread, or, for
// a reply or an edit whose body held only quick actions, what the commands
// did, since GitLab kept no note to show.
func FormatNoteMarkdown(out NoteOutput) string {
	if toolutil.QuickActionsOnly(out.QuickActionsStatus) {
		return formatQuickActionsOnly("Work Item Discussion Note", out.DeletedNoteID, *out.QuickActionsStatus, toolutil.HintAction(actionDiscussionList, hintStepThreads))
	}
	return formatThreadNote(toolutil.DiscussionThreadNoteOutput(out),
		toolutil.HintAction(actionDiscussionNoteUpdate, hintStepEditThis),
		toolutil.HintAction(actionDiscussionNoteDelete, hintStepRemoveThis),
	)
}

// FormatNamespaceNoteMarkdown renders a note of a namespace work item's
// thread, or the commands a reply or an edit whose body held only quick
// actions ran.
func FormatNamespaceNoteMarkdown(out NamespaceNoteOutput) string {
	if toolutil.QuickActionsOnly(out.QuickActionsStatus) {
		return formatQuickActionsOnly("Work Item Discussion Note", out.DeletedNoteID, *out.QuickActionsStatus, toolutil.HintAction(actionNamespaceDiscussionList, hintStepThreads))
	}
	return formatThreadNote(toolutil.DiscussionThreadNoteOutput(out),
		toolutil.HintAction(actionNamespaceDiscussionNoteUpdate, hintStepEditThis),
		toolutil.HintAction(actionNamespaceDiscussionNoteDelete, hintStepRemoveThis),
	)
}

// FormatNoteListMarkdown renders a page of the notes of a project work
// item's thread.
func FormatNoteListMarkdown(out NoteListOutput) string {
	return formatThreadNoteList(out.Notes, out.Pagination,
		toolutil.HintAction(actionDiscussionNoteGet, hintStepReadOne),
		toolutil.HintAction(actionDiscussionNoteCreate, hintStepReply),
		toolutil.HintAction(actionDiscussionResolve, hintStepResolve),
	)
}

// FormatNamespaceNoteListMarkdown renders a page of the notes of a namespace
// work item's thread.
func FormatNamespaceNoteListMarkdown(out NamespaceNoteListOutput) string {
	return formatThreadNoteList(out.Notes, out.Pagination,
		toolutil.HintAction(actionNamespaceDiscussionNoteGet, hintStepReadOne),
		toolutil.HintAction(actionNamespaceDiscussionNoteCreate, hintStepReply),
		toolutil.HintAction(actionNamespaceDiscussionResolve, hintStepResolve),
	)
}

// formatThreadList renders a page of threads with the next steps given.
func formatThreadList(threads []Output, pagination toolutil.PaginationOutput, hints ...string) string {
	convert := func(d Output) toolutil.DiscussionMarkdown {
		return toolutil.DiscussionThreadOutput(d).MarkdownDiscussion()
	}
	return toolutil.FormatRESTDiscussionListMarkdown(threads, pagination, convert, "Work Item Discussions", "No discussions found on this work item.\n", hints...)
}

// formatThreadNote renders one thread note with the next steps given.
func formatThreadNote(n toolutil.DiscussionThreadNoteOutput, hints ...string) string {
	return toolutil.FormatNoteMarkdown(n.MarkdownNote(), toolutil.NoteMarkdownOptions{
		Title:             "Work Item Discussion Note",
		IncludeInternal:   true,
		IncludeResolvable: true,
		Hints:             hints,
	})
}

// formatThreadNoteList renders a page of a thread's notes with the next
// steps given.
func formatThreadNoteList(notes []NoteOutput, pagination toolutil.PaginationOutput, hints ...string) string {
	convert := func(n NoteOutput) toolutil.NoteMarkdown { return toolutil.DiscussionThreadNoteOutput(n).MarkdownNote() }
	return toolutil.FormatNoteListMarkdown(toolutil.NoteMarkdowns(notes, convert), pagination, toolutil.NoteListMarkdownOptions{
		Title:           "Work Item Discussion Notes",
		EmptyMessage:    "No notes found in this work item discussion.\n",
		IncludeInternal: true,
		Hints:           hints,
	})
}

func init() {
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatNamespaceListMarkdown)
	toolutil.RegisterMarkdown(FormatMarkdown)
	toolutil.RegisterMarkdown(FormatNamespaceMarkdown)
	toolutil.RegisterMarkdown(FormatGroupMarkdown)
	toolutil.RegisterMarkdown(FormatNoteMarkdown)
	toolutil.RegisterMarkdown(FormatNamespaceNoteMarkdown)
	toolutil.RegisterMarkdown(FormatNoteListMarkdown)
	toolutil.RegisterMarkdown(FormatNamespaceNoteListMarkdown)
}
