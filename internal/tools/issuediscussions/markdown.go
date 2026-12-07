// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package issuediscussions

import "github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"

// The next steps below name the canonical action IDs every surface resolves.
// The thread and note cards were never served while this package's types were
// aliases of the shared thread shapes, the commit discussion cards answering
// in their place, so their bare meta action names had reached no reader.

// FormatListMarkdownString renders discussions list as Markdown.
func FormatListMarkdownString(out ListOutput) string {
	return toolutil.FormatRESTDiscussionListMarkdown(
		out.Discussions, out.Pagination, toMarkdownDiscussion, "Issue Discussions", "No issue discussions found.\n",
		toolutil.HintAction(actionDiscussionGet, "see a full discussion, given its discussion_id"),
		toolutil.HintAction(actionDiscussionAddNote, "reply to a discussion"),
	)
}

// FormatMarkdownString renders a discussion as Markdown, or, for a create
// whose body held only quick actions, what the commands did, since GitLab
// opened no thread.
func FormatMarkdownString(out Output) string {
	if toolutil.QuickActionsOnly(out.QuickActionsStatus) {
		return toolutil.FormatQuickActionsOnlyMarkdown("Issue Discussion", *out.QuickActionsStatus, quickActionsOnlyHints...)
	}
	return toolutil.FormatDiscussionMarkdown(
		toMarkdownDiscussion(out),
		toolutil.HintAction(actionDiscussionAddNote, "reply to this discussion"),
		toolutil.HintAction(actionDiscussionUpdateNote, "edit a note, given its note_id"),
	)
}

// FormatNoteMarkdownString renders a note as the shared note card, or, for a
// reply or an edit whose body held only quick actions, what the commands
// did, since GitLab kept no note to show, and for an edit the note it
// deleted.
func FormatNoteMarkdownString(out NoteOutput) string {
	if toolutil.QuickActionsOnly(out.QuickActionsStatus) {
		return toolutil.FormatNoteCommandsOnlyMarkdown("Discussion Note", out.DeletedNoteID, *out.QuickActionsStatus, quickActionsOnlyHints...)
	}
	return toolutil.FormatNoteMarkdown(toMarkdownNote(out), toolutil.NoteMarkdownOptions{
		Title:             "Discussion Note",
		IncludeResolvable: true,
		Hints: []string{
			toolutil.HintAction(actionDiscussionUpdateNote, "edit this note, given its note_id"),
			toolutil.HintAction(actionDiscussionDeleteNote, "remove this note, given its note_id"),
		},
	})
}

// FormatNoteListMarkdownString renders the notes of one issue discussion as a
// Markdown table. GitLab pages none of them, so the table carries no
// pagination footer.
func FormatNoteListMarkdownString(out NoteListOutput) string {
	notes := toolutil.NoteMarkdowns(out.Notes, func(n NoteOutput) toolutil.NoteMarkdown {
		return toolutil.DiscussionThreadNoteOutput(n).MarkdownNote()
	})
	return toolutil.FormatNoteListMarkdown(notes, toolutil.PaginationOutput{}, toolutil.NoteListMarkdownOptions{
		Title:        "Issue Discussion Notes",
		EmptyMessage: "No notes found in this issue discussion.\n",
		Hints: []string{
			toolutil.HintAction(actionDiscussionNoteGet, "read one note, given its note_id"),
			toolutil.HintAction(actionDiscussionAddNote, "reply to this discussion"),
			toolutil.HintAction(actionDiscussionResolve, "resolve or reopen this discussion"),
		},
	})
}

// quickActionsOnlyHints are the next steps of a write whose body held only
// quick actions: there is no thread or note to act on, only the issue the
// commands changed.
var quickActionsOnlyHints = []string{
	toolutil.HintAction(actionIssueGet, "see what the quick actions changed on the issue"),
	toolutil.HintAction(actionDiscussionList, "read the issue's discussions"),
}

func toMarkdownDiscussion(out Output) toolutil.DiscussionMarkdown {
	return toolutil.DiscussionThreadOutput(out).MarkdownDiscussion()
}

func toMarkdownNote(out NoteOutput) toolutil.DiscussionNoteMarkdown {
	return toolutil.DiscussionThreadNoteOutput(out).MarkdownNote()
}

func init() {
	toolutil.RegisterMarkdown(FormatListMarkdownString)
	toolutil.RegisterMarkdown(FormatMarkdownString)
	toolutil.RegisterMarkdown(FormatNoteMarkdownString)
	toolutil.RegisterMarkdown(FormatNoteListMarkdownString)
}
