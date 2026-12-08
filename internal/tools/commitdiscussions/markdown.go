// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package commitdiscussions

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The thread and note cards below render a commit discussion and nothing
// else: [Output] and [NoteOutput] are types of this package, so the Markdown
// registry, which is keyed by type, serves these cards for them alone. They
// show every field the shared shape carries, the diff position included.

// firstNoteAuthor returns the author username of a discussion's first note, or
// "" when the thread has no notes.
func firstNoteAuthor(d Output) string {
	if len(d.Notes) == 0 || d.Notes[0] == nil {
		return ""
	}
	return d.Notes[0].AuthorUsername()
}

// noteResolution is the word a resolvable note or thread's state reads as, the
// spelling the shared note card ([toolutil.FormatNoteMarkdown]) uses.
func noteResolution(resolved bool) string {
	if resolved {
		return "resolved"
	}
	return "unresolved"
}

// notePosition renders the diff position of a note anchored to a line of a
// file: the path as a code span and the line it hangs on. A note on a removed
// line carries the old path and line and no new ones, so both are read in turn;
// a note on the thread itself carries no position and renders nothing.
func notePosition(p *toolutil.NotePositionOutput) string {
	if p == nil {
		return ""
	}
	path, line := p.NewPath, p.NewLine
	if path == "" {
		path, line = p.OldPath, p.OldLine
	}
	span := toolutil.MdCodeSpan(path)
	if span == "" {
		return ""
	}
	if line > 0 {
		return span + ":" + strconv.FormatInt(line, 10)
	}
	return span
}

// quickActionsOnlyHints are the next steps of a write whose body held only
// quick actions: there is no thread or note to act on, only the commit the
// commands ran against.
var quickActionsOnlyHints = []string{
	toolutil.HintAction(actionCommitGet, "see the commit the quick actions ran against"),
}

// FormatNoteMarkdownString renders a single discussion note as a card: the
// author as a handle, the time, the flags that hold, the resolution state of a
// note that can carry one, the diff position of a note on a line, and the body
// as the card's long text. A note that is not resolvable shows no resolution
// state, where the card used to print "Resolved: false" for every note in a
// domain whose notes cannot be resolved at all. A reply or an edit whose body
// held only quick actions renders what the commands did instead, since GitLab
// kept no note to show, and for an edit the note it deleted.
func FormatNoteMarkdownString(n NoteOutput) string {
	if toolutil.QuickActionsOnly(n.QuickActionsStatus) {
		return toolutil.FormatNoteCommandsOnlyMarkdown("Commit Discussion Note", n.DeletedNoteID, *n.QuickActionsStatus, quickActionsOnlyHints...)
	}
	var b strings.Builder
	note := toolutil.DiscussionThreadNoteOutput(n)
	heading := "Discussion Note"
	if n.ID != 0 {
		heading = fmt.Sprintf("Discussion Note #%d", n.ID)
	}
	c := toolutil.NewCard(&b, heading)
	c.Markdown("Author", toolutil.MdUserHandle(note.AuthorUsername()))
	c.Time("Created", n.CreatedAt)
	c.Flag("", "System note", n.System)
	c.Flag("", "Internal note", n.Internal)
	if n.Resolvable {
		c.Field("Resolvable", noteResolution(n.Resolved))
		c.Markdown("Resolved By", toolutil.MdUserHandle(note.ResolvedByUsername()))
	}
	c.Markdown("Position", notePosition(n.Position))
	c.Text("Body", n.Body)
	c.End(
		"Use `repository.commit_discussion_update_note` with note_id to edit this note",
		"Use `repository.commit_discussion_add_note` with discussion_id to reply to this discussion",
	)
	return b.String()
}

// FormatMarkdownString renders a discussion thread as a card: the thread's own
// fields first, then one section per note, each with the author, the time, the
// position of a diff note and the body quoted under its label. A create
// whose body held only quick actions renders what the commands did instead,
// since GitLab opened no thread.
func FormatMarkdownString(d Output) string {
	if toolutil.QuickActionsOnly(d.QuickActionsStatus) {
		return toolutil.FormatQuickActionsOnlyMarkdown("Commit Discussion", *d.QuickActionsStatus, quickActionsOnlyHints...)
	}
	var b strings.Builder
	c := toolutil.NewCard(&b, "Discussion "+d.ID)
	c.Count("Notes", int64(len(d.Notes)))
	c.Bool("Individual Note", d.IndividualNote)
	if d.Resolvable {
		c.Field("Resolvable", noteResolution(d.Resolved))
	}
	for _, n := range d.Notes {
		if n == nil {
			continue
		}
		s := c.Section(fmt.Sprintf("Note #%d", n.ID))
		s.Markdown("Author", toolutil.MdUserHandle(n.AuthorUsername()))
		s.Time("Created", n.CreatedAt)
		s.Flag("", "System note", n.System)
		s.Markdown("Position", notePosition(n.Position))
		s.Text("Body", n.Body)
	}
	c.End(
		"Use `repository.commit_discussion_add_note` to reply to this discussion",
		"Use `repository.commit_discussion_update_note` to edit a note",
	)
	return b.String()
}

// FormatListMarkdownString renders commit discussion threads as a Markdown
// table, the collection shape: one row per thread with the author of its first
// note and how many notes it holds. The heading counts what the response
// vouches for rather than the length of the page, and the pagination footer is
// written after the rows by the shared footer.
func FormatListMarkdownString(out ListOutput) string {
	if len(out.Discussions) == 0 {
		return toolutil.EmptyMessage("commit discussions")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Commit Discussions", len(out.Discussions), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Author", "Notes"))
	for _, d := range out.Discussions {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(d.ID),
			toolutil.EscapeMdTableCell(firstNoteAuthor(d)),
			strconv.Itoa(len(d.Notes)),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		"Use `repository.commit_discussion_get` with discussion_id to view full discussion details",
		"Use `repository.commit_discussion_create` to start a new discussion on this commit",
	)
	return b.String()
}

// FormatNoteListMarkdownString renders the notes of one commit discussion as
// a Markdown table. GitLab pages none of them, so the table carries no
// pagination footer.
func FormatNoteListMarkdownString(out NoteListOutput) string {
	notes := toolutil.NoteMarkdowns(out.Notes, func(n NoteOutput) toolutil.NoteMarkdown {
		return toolutil.DiscussionThreadNoteOutput(n).MarkdownNote()
	})
	return toolutil.FormatNoteListMarkdown(notes, toolutil.PaginationOutput{}, toolutil.NoteListMarkdownOptions{
		Title:        "Commit Discussion Notes",
		EmptyMessage: "No notes found in this commit discussion.\n",
		Hints: []string{
			toolutil.HintAction(canonicalID(specNoteGet), "read one note, given its note_id"),
			toolutil.HintAction(canonicalID(specAddNote), "reply to this discussion"),
		},
	})
}

func init() {
	toolutil.RegisterMarkdown(FormatMarkdownString)
	toolutil.RegisterMarkdown(FormatListMarkdownString)
	toolutil.RegisterMarkdown(FormatNoteMarkdownString)
	toolutil.RegisterMarkdown(FormatNoteListMarkdownString)
}
