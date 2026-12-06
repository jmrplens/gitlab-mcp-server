// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupwikis

import (
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatOutputMarkdown renders one group wiki page as a card: the page's own
// fields, then its body under a label of its own.
func FormatOutputMarkdown(out Output) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, wikiHeading(out.Title))
	c.Field("Slug", out.Slug)
	c.Field("Format", out.Format)
	c.Field("Encoding", out.Encoding)
	c.Count("Page Metadata ID", out.WikiPageMetaID)
	writeWikiContent(c, out.Format, out.Content)
	c.End(
		toolutil.HintAction(actionGroupWikiEdit, "update this page"),
		toolutil.HintAction(actionGroupWikiDelete, "remove this page"),
	)
	return b.String()
}

// wikiHeading names the card: the page's title, and the bare word when GitLab
// sent none, so the heading never ends in a colon with nothing after it.
func wikiHeading(title string) string {
	if strings.TrimSpace(title) == "" {
		return "Wiki"
	}
	return "Wiki: " + title
}

// writeWikiContent writes the page body under its own label. A Markdown page
// is quoted, so nothing a page author wrote can add a heading, a row or a
// guidance section to the card; a page in any other format is fenced with that
// format as the info string, since quoting rdoc or asciidoc would render it as
// the Markdown it is not. The body used to be written raw, which let a page
// forge the whole response.
func writeWikiContent(c *toolutil.Card, format, content string) {
	if content == "" {
		return
	}
	if format == "" || strings.EqualFold(format, "markdown") {
		c.Text("Content", content)
		return
	}
	c.Fence("Content", format, content)
}

// FormatListMarkdown renders a page of group wiki pages as a Markdown table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.WikiPages) == 0 {
		return toolutil.EmptyMessage("group wiki pages")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Group Wiki Pages", len(out.WikiPages), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("Title", "Slug", "Format"))
	for _, w := range out.WikiPages {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(w.Title),
			toolutil.EscapeMdTableCell(w.Slug),
			toolutil.EscapeMdTableCell(w.Format),
		))
	}
	// The table carries no link, so the hints carry no instruction to preserve
	// one: the leading HintPreserveLinks this list used to open with put a
	// guidance section above its own table header, which stopped the table
	// rendering at all.
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionGroupWikiGet, "read one page's content"),
		toolutil.HintAction(actionGroupWikiCreate, "add a new page"),
	)
	return b.String()
}

// FormatNoteMarkdown renders one comment on a group wiki page as a card. A
// system note offers no edit or delete, since GitLab changes neither.
func FormatNoteMarkdown(n NoteOutput) string {
	var hints []string
	if !n.System {
		hints = []string{
			toolutil.HintAction(actionGroupWikiNoteUpdate, "edit this note, given its note_id"),
			toolutil.HintAction(actionGroupWikiNoteDelete, "remove this note, given its note_id"),
		}
	}
	return toolutil.FormatNoteMarkdown(toNoteMarkdown(n), toolutil.NoteMarkdownOptions{
		Title:           "Group Wiki Page Note",
		IncludeInternal: true,
		Hints:           hints,
	})
}

// FormatNoteListMarkdown renders a page of the comments on a group wiki page
// as a Markdown table.
func FormatNoteListMarkdown(out NoteListOutput) string {
	return toolutil.FormatNoteListMarkdown(toolutil.NoteMarkdowns(out.Notes, toNoteMarkdown), out.Pagination, toolutil.NoteListMarkdownOptions{
		Title:           "Group Wiki Page Notes",
		EmptyMessage:    "No group wiki page notes found.\n",
		IncludeInternal: true,
		Hints: toolutil.ListHints(
			toolutil.HintAction(actionGroupWikiNoteGet, "read a specific note, given its note_id"),
			toolutil.HintAction(actionGroupWikiNoteCreate, "add a new note to this wiki page"),
		),
	})
}

// toNoteMarkdown is the part of a group wiki page note the shared note
// renderers read.
func toNoteMarkdown(n NoteOutput) toolutil.NoteMarkdown {
	flags := toolutil.NoteMarkdownFlags{System: n.System, Internal: n.Internal}
	return toolutil.NewNoteMarkdown(n.ID, n.Body, toolutil.NoteOutput(n).AuthorUsername(), n.CreatedAt, flags, "")
}

// FormatAttachmentMarkdown renders a group wiki attachment upload as the
// card of the object it created.
func FormatAttachmentMarkdown(o AttachmentOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Group Wiki Attachment Uploaded")
	c.Field("File Name", o.FileName)
	c.Field("File Path", o.FilePath)
	c.Field("Branch", o.Branch)
	c.URL(o.URL)
	// GitLab builds this snippet around the file name whoever uploaded it
	// chose, and it is meant to be copied into a page verbatim, so it is a
	// code span.
	c.Code("Markdown", o.Markdown)
	c.End(
		toolutil.HintAction(actionGroupWikiEdit, "reference the attachment from a group wiki page"),
		toolutil.HintAction(actionGroupWikiList, "see the group's wiki pages"),
	)
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatOutputMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatNoteMarkdown)
	toolutil.RegisterMarkdown(FormatNoteListMarkdown)
	toolutil.RegisterMarkdown(FormatAttachmentMarkdown)
}
