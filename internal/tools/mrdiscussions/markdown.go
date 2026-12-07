// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mrdiscussions

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// toMarkdownNote builds the shared note view model for a thread note.
//
// A confidential note is internal as far as a reader is concerned — GitLab
// spells the same restriction both ways depending on the entity — so the two
// flags are folded into the one the card shows.
func toMarkdownNote(n NoteOutput) toolutil.NoteMarkdown {
	flags := toolutil.NoteMarkdownFlags{
		System:     n.System,
		Internal:   n.Internal || n.Confidential,
		Resolvable: n.Resolvable,
		Resolved:   n.Resolved,
	}
	note := toolutil.DiscussionThreadNoteOutput(n)
	return toolutil.NewNoteMarkdown(n.ID, n.Body, note.AuthorUsername(), n.CreatedAt, flags, note.ResolvedByUsername())
}

// quickActionsOnlyHints are the next steps of a write whose body held only
// quick actions: there is no thread or note to act on, only the merge request
// the commands changed.
var quickActionsOnlyHints = []string{
	toolutil.HintAction(actionMRGet, "see what the quick actions changed on the merge request"),
	toolutil.HintAction(actionDiscussionList, "read the merge request's discussions"),
}

// toMarkdownDiscussion builds the shared thread view model, every note through
// [toMarkdownNote].
func toMarkdownDiscussion(d Output) toolutil.DiscussionMarkdown {
	notes := make([]toolutil.NoteMarkdown, 0, len(d.Notes))
	for _, n := range d.Notes {
		if n != nil {
			notes = append(notes, toMarkdownNote(NoteOutput(*n)))
		}
	}
	return toolutil.NewDiscussionMarkdown(d.ID, notes)
}

// FormatNoteMarkdown renders one discussion note as the note card every note
// tool in the tree renders: the author as a handle, the time, the flags that
// hold, the resolution state, and the body as quoted prose.
//
// It used to print "- **Resolved**: %v" on every note, resolvable or not, and
// showed neither the internal flag nor who resolved the thread.
//
// A reply or an edit whose body held only quick actions renders what the
// commands did instead, since GitLab kept no note to show, and for an edit
// the note it deleted.
func FormatNoteMarkdown(n NoteOutput) string {
	if toolutil.QuickActionsOnly(n.QuickActionsStatus) {
		return toolutil.FormatNoteCommandsOnlyMarkdown("Discussion Note", n.DeletedNoteID, *n.QuickActionsStatus, quickActionsOnlyHints...)
	}
	return toolutil.FormatNoteMarkdown(toMarkdownNote(n), toolutil.NoteMarkdownOptions{
		Title:             "Discussion Note",
		IncludeInternal:   true,
		IncludeResolvable: true,
		Hints: []string{
			toolutil.HintAction(actionDiscussionNoteUpdate, "edit this note"),
			toolutil.HintAction(actionDiscussionNoteDelete, "remove this note"),
			toolutil.HintAction(actionDiscussionResolve, "resolve or unresolve the thread it belongs to"),
		},
	})
}

// FormatOutputMarkdown renders one discussion thread through the renderer every
// discussion family shares: the thread's heading, then each note as a list item
// naming its author, time and ID, with the body quoted underneath. A create
// whose body held only quick actions renders what the commands did instead,
// since GitLab opened no thread.
func FormatOutputMarkdown(d Output) string {
	if toolutil.QuickActionsOnly(d.QuickActionsStatus) {
		return toolutil.FormatQuickActionsOnlyMarkdown("MR Discussion", *d.QuickActionsStatus, quickActionsOnlyHints...)
	}
	return toolutil.FormatDiscussionMarkdown(toMarkdownDiscussion(d),
		toolutil.HintAction(actionDiscussionReply, "reply to this discussion"),
		toolutil.HintAction(actionDiscussionResolve, "resolve or unresolve it"),
		toolutil.HintAction(actionDiscussionNoteUpdate, "edit one of its notes"),
	)
}

// FormatListMarkdown renders a page of merge request discussion threads through
// the same shared renderer, so a thread reads the same whether it was listed or
// fetched.
func FormatListMarkdown(out ListOutput) string {
	return toolutil.FormatRESTDiscussionListMarkdown(
		out.Discussions, out.Pagination, toMarkdownDiscussion,
		"MR Discussions", toolutil.EmptyMessage("merge request discussions"),
		toolutil.HintAction(actionDiscussionGet, "read one thread in full"),
		toolutil.HintAction(actionDiscussionCreate, "start a new discussion on this merge request"),
	)
}

// FormatNoteListMarkdown renders the notes of one merge request discussion
// as a Markdown table. GitLab pages none of them, so the table carries no
// pagination footer.
func FormatNoteListMarkdown(out NoteListOutput) string {
	return toolutil.FormatNoteListMarkdown(toolutil.NoteMarkdowns(out.Notes, toMarkdownNote), toolutil.PaginationOutput{}, toolutil.NoteListMarkdownOptions{
		Title:           "MR Discussion Notes",
		EmptyMessage:    "No notes found in this merge request discussion.\n",
		IncludeInternal: true,
		Hints: []string{
			toolutil.HintAction(actionDiscussionNoteGet, "read one note, with its suggestions, given its note_id"),
			toolutil.HintAction(actionDiscussionReply, "reply to this discussion"),
		},
	})
}

// suggestionLines spells the line range a suggestion replaces, a single line
// when it starts and ends on the same one.
func suggestionLines(from, to int64) string {
	if from == to {
		return strconv.FormatInt(from, 10)
	}
	return strconv.FormatInt(from, 10) + "-" + strconv.FormatInt(to, 10)
}

// FormatSuggestionMarkdown renders one applied suggestion as a card: its ID,
// the lines it replaces, its flags, and the content before and after in
// fenced blocks sized to what they hold.
func FormatSuggestionMarkdown(s SuggestionOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "Suggestion "+strconv.FormatInt(s.ID, 10))
	card.Field("Lines", suggestionLines(s.FromLine, s.ToLine))
	card.Bool("Applied", s.Applied)
	card.Bool("Appliable", s.Appliable)
	card.Section("From")
	b.WriteString(toolutil.MarkdownFencedBlock("", s.FromContent))
	card.Section("To")
	b.WriteString(toolutil.MarkdownFencedBlock("", s.ToContent))
	card.End(
		toolutil.HintAction(actionDiscussionNoteGet, "read the diff note the suggestion belongs to"),
		toolutil.HintAction(actionMRChangesGet, "read the merge request's diff with the suggestion committed"),
	)
	return b.String()
}

// FormatSuggestionListMarkdown renders the suggestions a batch apply
// committed as a table of their IDs, lines and flags.
func FormatSuggestionListMarkdown(out SuggestionListOutput) string {
	if len(out.Suggestions) == 0 {
		return toolutil.EmptyMessage("applied suggestions")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Applied Suggestions", len(out.Suggestions), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Lines", "Applied", "Appliable"))
	for _, s := range out.Suggestions {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(s.ID, 10),
			suggestionLines(s.FromLine, s.ToLine),
			toolutil.BoolEmoji(s.Applied),
			toolutil.BoolEmoji(s.Appliable),
		))
	}
	toolutil.WriteHints(&b,
		toolutil.HintAction(actionDiscussionList, "read the merge request's threads with the suggestions committed"),
		toolutil.HintAction(actionMRChangesGet, "read the merge request's diff with the suggestions committed"),
	)
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatOutputMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatNoteMarkdown)
	toolutil.RegisterMarkdown(FormatNoteListMarkdown)
	toolutil.RegisterMarkdown(FormatSuggestionMarkdown)
	toolutil.RegisterMarkdown(FormatSuggestionListMarkdown)
}
