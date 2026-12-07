// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemnotes

import "github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"

// The next steps a card and a page write, each naming its own scope's
// action, so a step continues where the call was made.
const (
	hintStepEdit   = "edit this note, given its note_id"
	hintStepRemove = "remove this note, given its note_id"
	hintStepRead   = "read one note, given its note_id"
	hintStepAdd    = "add a note to this work item"
	hintStepNotes  = "read the work item's notes"
)

// FormatNoteMarkdown renders a note of a project's work item as the shared
// note card.
func FormatNoteMarkdown(n NoteOutput) string {
	return formatNote(toolutil.NoteOutput(n), toolutil.HintAction(actionNoteList, hintStepNotes),
		toolutil.HintAction(actionNoteUpdate, hintStepEdit),
		toolutil.HintAction(actionNoteDelete, hintStepRemove),
	)
}

// FormatNamespaceNoteMarkdown renders a note of a namespace's work item.
func FormatNamespaceNoteMarkdown(n NamespaceNoteOutput) string {
	return formatNote(toolutil.NoteOutput(n), toolutil.HintAction(actionNamespaceNoteList, hintStepNotes),
		toolutil.HintAction(actionNamespaceNoteUpdate, hintStepEdit),
		toolutil.HintAction(actionNamespaceNoteDelete, hintStepRemove),
	)
}

// FormatListMarkdown renders a page of a project work item's notes.
func FormatListMarkdown(out ListOutput) string {
	return formatList(out.Notes, out.Pagination,
		toolutil.HintAction(actionNoteGet, hintStepRead),
		toolutil.HintAction(actionNoteCreate, hintStepAdd),
	)
}

// FormatNamespaceListMarkdown renders a page of a namespace work item's
// notes.
func FormatNamespaceListMarkdown(out NamespaceListOutput) string {
	return formatList(out.Notes, out.Pagination,
		toolutil.HintAction(actionNamespaceNoteGet, hintStepRead),
		toolutil.HintAction(actionNamespaceNoteCreate, hintStepAdd),
	)
}

// formatNote renders one note with the next steps given. A create or an edit
// whose body held only quick actions renders what the commands did instead,
// since GitLab kept no note to show (and an edit names the note GitLab
// deleted), with next steps toward the work item and listHint, the step
// toward its scope's note list.
func formatNote(n toolutil.NoteOutput, listHint string, hints ...string) string {
	if toolutil.QuickActionsOnly(n.QuickActionsStatus) {
		return toolutil.FormatNoteCommandsOnlyMarkdown("Work Item Note", n.DeletedNoteID, *n.QuickActionsStatus,
			toolutil.HintAction(actionWorkItemGet, "see what the quick actions changed on the work item"),
			listHint,
		)
	}
	return toolutil.FormatNoteMarkdown(toNoteMarkdown(n), toolutil.NoteMarkdownOptions{
		Title:             "Work Item Note",
		IncludeInternal:   true,
		IncludeResolvable: true,
		Hints:             hints,
	})
}

// formatList renders a page of notes with the next steps given and, when
// GitLab wrote one, the page_token of the next page.
func formatList(notes []NoteOutput, pagination toolutil.PaginationOutput, hints ...string) string {
	convert := func(n NoteOutput) toolutil.NoteMarkdown { return toNoteMarkdown(toolutil.NoteOutput(n)) }
	return toolutil.FormatNoteListMarkdown(toolutil.NoteMarkdowns(notes, convert), pagination, toolutil.NoteListMarkdownOptions{
		Title:           "Work Item Notes",
		EmptyMessage:    "No notes found on this work item.\n",
		IncludeInternal: true,
		Hints:           hints,
	})
}

// toNoteMarkdown is the shared view model of a note.
func toNoteMarkdown(n toolutil.NoteOutput) toolutil.NoteMarkdown {
	flags := toolutil.NoteMarkdownFlags{System: n.System, Internal: n.Internal, Resolvable: n.Resolvable, Resolved: n.Resolved}
	return toolutil.NewNoteMarkdown(n.ID, n.Body, n.AuthorUsername(), n.CreatedAt, flags, n.ResolvedByUsername())
}

func init() {
	toolutil.RegisterMarkdown(FormatNoteMarkdown)
	toolutil.RegisterMarkdown(FormatNamespaceNoteMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatNamespaceListMarkdown)
}
