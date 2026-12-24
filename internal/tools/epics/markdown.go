// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epics

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// labelLinkType heads the link type in the related epic table and card and in
// the link table.
const labelLinkType = "Link type"

// userName returns the username of a nested user object, or "" when nil.
func userName(u *BasicUserOutput) string {
	if u == nil {
		return ""
	}
	return u.Username
}

// userNames maps a slice of nested user objects to their usernames, skipping
// nil entries.
func userNames(users []*BasicUserOutput) []string {
	if len(users) == 0 {
		return nil
	}
	names := make([]string, 0, len(users))
	for _, u := range users {
		if u != nil {
			names = append(names, u.Username)
		}
	}
	return names
}

// handleList renders usernames as the "@handle" list a card row shows, each
// escaped, and nothing at all when there are none.
func handleList(names []string) string {
	handles := make([]string, 0, len(names))
	for _, name := range names {
		if handle := toolutil.MdUserHandle(name); handle != "" {
			handles = append(handles, handle)
		}
	}
	return strings.Join(handles, ", ")
}

// stateCell renders an epic state with the emoji every issue row in the tree
// shows.
//
// One epic reaches this formatter under two spellings: the REST epics endpoint
// sends opened and closed, the Work Items query OPEN and CLOSED, and the shared
// emoji table is keyed by the REST one. The lookup is made on the normalized
// spelling and the value is shown as GitLab sent it, so nothing here rewrites
// what the output struct carries.
func stateCell(state string) string {
	if strings.TrimSpace(state) == "" {
		return ""
	}
	return toolutil.IssueStateEmoji(normalizedState(state)) + " " + toolutil.EscapeMdTableCell(state)
}

// normalizedState maps either spelling of an epic state onto the REST one the
// emoji table is keyed by, and leaves anything else alone.
func normalizedState(state string) string {
	switch strings.ToUpper(strings.TrimSpace(state)) {
	case "OPEN", "OPENED":
		return "opened"
	case "CLOSED":
		return "closed"
	default:
		return state
	}
}

// FormatOutputMarkdown renders a single epic as a card: its own fields, then
// the description as quoted prose, then the hierarchy it carries as nested
// collections.
func FormatOutputMarkdown(e Output) string {
	return FormatReadMarkdown(ReadOutput{Output: e})
}

// FormatReadMarkdown renders a single epic as [FormatOutputMarkdown] does,
// with the widgets the read named after it.
func FormatReadMarkdown(e ReadOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Epic &%d: %s", e.IID, e.Title))
	c.Markdown("State", stateCell(e.State))
	c.Field("Status", e.Status)
	c.Markdown("Author", toolutil.MdUserHandle(userName(e.Author)))
	c.Markdown("Assignees", handleList(userNames(e.Assignees)))
	c.Flag(toolutil.EmojiConfidential, "Confidential", e.Confidential)
	// A label title is free text: GitLab's only rule on one is that it carries
	// no comma.
	c.Field("Labels", strings.Join(e.Labels, ", "))
	c.Field("Health", e.HealthStatus)
	if e.Weight != nil {
		c.Int("Weight", *e.Weight)
	}
	if e.MilestoneID != nil {
		c.Int("Milestone ID", *e.MilestoneID)
	}
	c.Time("Start date", e.StartDate)
	c.Time("Due date", e.DueDate)
	c.Field("Color", e.Color)
	if e.ParentIID > 0 {
		parent := c.Sub("Parent")
		parent.Int("IID", e.ParentIID)
		parent.Field("Path", e.ParentPath)
	}
	c.Time("Created", e.CreatedAt)
	c.Time("Closed", e.ClosedAt)
	c.URL(e.WebURL)
	c.Text("Description", e.Description)
	writeLinkedItems(c, e.LinkedItems)
	writeChildren(c, e.Children)
	toolutil.WriteWorkItemFeatures(c, e.Features)
	c.End(
		toolutil.HintAction(actionEpicUpdate, "modify this epic"),
		toolutil.HintAction(actionEpicGetLinks, "see child epics"),
		toolutil.HintAction(actionEpicNoteList, "see comments on this epic"),
	)
	return b.String()
}

// writeLinkedItems writes the work items linked to an epic as a nested
// collection.
func writeLinkedItems(c *toolutil.Card, items []LinkedItem) {
	if len(items) == 0 {
		return
	}
	t := c.Table("Linked Items", "IID", "Link Type", "Path")
	for _, li := range items {
		t.Row(
			strconv.FormatInt(li.IID, 10),
			toolutil.EscapeMdTableCell(li.LinkType),
			toolutil.EscapeMdTableCell(li.Path),
		)
	}
}

// writeChildren writes the epics under one epic as a nested collection.
func writeChildren(c *toolutil.Card, children []ChildItem) {
	if len(children) == 0 {
		return
	}
	t := c.Table("Child Epics", "IID", "Path")
	for _, child := range children {
		t.Row(fmt.Sprintf("&%d", child.IID), toolutil.EscapeMdTableCell(child.Path))
	}
}

// FormatListMarkdown renders a group's epics as a Markdown table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Epics) == 0 {
		return toolutil.EmptyMessage("epics")
	}
	var b strings.Builder
	offset := toolutil.PaginationOutput{}
	if out.OffsetPagination != nil {
		offset = *out.OffsetPagination
	}
	toolutil.WriteListHeading(&b, "Group Epics", len(out.Epics), offset)
	b.WriteString(toolutil.MarkdownTableHeader("IID", "Title", "State", "Author", "Labels", "Created"))
	for _, e := range out.Epics {
		b.WriteString(toolutil.MarkdownTableRow(
			epicReferenceCell(e.IID, e.WebURL, e.Confidential),
			toolutil.MdTitleLink(e.Title, e.WebURL),
			stateCell(e.State),
			toolutil.MdUserHandle(userName(e.Author)),
			toolutil.EscapeMdTableCell(strings.Join(e.Labels, ", ")),
			toolutil.FormatTime(e.CreatedAt),
		))
	}
	// Exactly one block is ever set, and which one says which API answered:
	// the cursor pair belongs to the Work Items query, the page numbers to the
	// REST epics endpoint.
	if out.Pagination != nil {
		toolutil.WriteGraphQLPagination(&b, *out.Pagination, len(out.Epics))
	}
	toolutil.WriteListFooter(&b, offset, true,
		toolutil.HintAction(actionEpicGet, "see full details of one epic"),
		toolutil.HintAction(actionEpicCreate, "add a new epic"),
	)
	return b.String()
}

// FormatLinksMarkdown renders the child epics of one epic as a Markdown table.
func FormatLinksMarkdown(out LinksOutput) string {
	if len(out.ChildEpics) == 0 {
		return toolutil.EmptyMessage("child epics")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Child Epics", len(out.ChildEpics), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("IID", "Title", "State", "Author", "Created"))
	for _, e := range out.ChildEpics {
		b.WriteString(toolutil.MarkdownTableRow(
			epicReferenceCell(e.IID, e.WebURL, e.Confidential),
			toolutil.MdTitleLink(e.Title, e.WebURL),
			stateCell(e.State),
			toolutil.MdUserHandle(userName(e.Author)),
			toolutil.FormatTime(e.CreatedAt),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, true,
		toolutil.HintAction(actionEpicGet, "see one child epic in full"),
		toolutil.HintAction(actionEpicList, "list the group's epics"),
	)
	return b.String()
}

// epicReferenceCell renders an epic's reference in GitLab's own &N spelling,
// linked to the epic, with the confidential marker a restricted epic carries:
// without it a reader cannot tell a restricted epic from an open one.
func epicReferenceCell(iid int64, webURL string, confidential bool) string {
	cell := toolutil.MdTitleLink(fmt.Sprintf("&%d", iid), webURL)
	if confidential {
		cell += " " + toolutil.EmojiConfidential
	}
	return cell
}

// FormatRelatedListMarkdown renders the epics related to one epic as a table,
// the link ID beside each, which is what the link's removal takes.
func FormatRelatedListMarkdown(out RelatedListOutput) string {
	if len(out.Epics) == 0 {
		var b strings.Builder
		b.WriteString(toolutil.EmptyMessage(fmt.Sprintf("epics related to &%d", out.EpicIID)))
		toolutil.WriteHints(&b, toolutil.HintAction(actionEpicRelatedCreate, "relate another epic to this one"))
		return b.String()
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Epics related to &"+strconv.FormatInt(out.EpicIID, 10), len(out.Epics), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("IID", "Title", "State", "Link ID", labelLinkType))
	for _, e := range out.Epics {
		b.WriteString(toolutil.MarkdownTableRow(
			epicReferenceCell(e.IID, e.WebURL, e.Confidential),
			toolutil.MdTitleLink(e.Title, e.WebURL),
			stateCell(e.State),
			strconv.FormatInt(e.RelatedEpicLinkID, 10),
			toolutil.EscapeMdTableCell(e.LinkType),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, true,
		toolutil.HintPreserveLinks,
		toolutil.HintAction(actionEpicRelatedDelete, "remove a link, naming its link ID"),
		toolutil.HintAction(actionEpicRelatedCreate, "relate another epic"),
	)
	return b.String()
}

// relatedEndCell renders one end of a related epic link: its reference
// linked to it and its title, and nothing for an end GitLab did not send.
func relatedEndCell(e *LinksItem) string {
	if e == nil {
		return ""
	}
	return epicReferenceCell(e.IID, e.WebURL, e.Confidential) + " " + toolutil.EscapeMdTableCell(e.Title)
}

// FormatRelatedLinkMarkdown renders one related epic link with both of its
// epics.
func FormatRelatedLinkMarkdown(out RelatedEpicLinkOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "Related Epic Link "+strconv.FormatInt(out.ID, 10))
	card.Field(labelLinkType, out.LinkType)
	if e := out.SourceEpic; e != nil {
		card.Link("Source epic", fmt.Sprintf("&%d %s", e.IID, e.Title), e.WebURL)
	}
	if e := out.TargetEpic; e != nil {
		card.Link("Target epic", fmt.Sprintf("&%d %s", e.IID, e.Title), e.WebURL)
	}
	card.Time("Created", out.CreatedAt)
	card.Time("Updated", out.UpdatedAt)
	card.End(toolutil.HintAction(actionEpicRelatedList, "list every epic related to the source epic"))
	return b.String()
}

// FormatRelatedLinkListMarkdown renders a page of a group's related epic
// links as a table.
func FormatRelatedLinkListMarkdown(out RelatedLinkListOutput) string {
	if len(out.Links) == 0 {
		return toolutil.EmptyMessage("related epic links")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Related Epic Links", len(out.Links), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Source", "Target", labelLinkType, "Created"))
	for _, link := range out.Links {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(link.ID, 10),
			relatedEndCell(link.SourceEpic),
			relatedEndCell(link.TargetEpic),
			toolutil.EscapeMdTableCell(link.LinkType),
			toolutil.FormatTime(link.CreatedAt),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintPreserveLinks,
		toolutil.HintAction(actionEpicRelatedList, "list the related epics of one epic"),
	)
	return b.String()
}

// FormatTodoMarkdown renders the to-do raised on an epic, or that the caller
// already had one.
func FormatTodoMarkdown(out TodoOutput) string {
	var b strings.Builder
	if out.AlreadyPending {
		card := toolutil.NewCard(&b, fmt.Sprintf("To-do already pending on epic &%d", out.EpicIID))
		card.Field("Group", out.FullPath)
		card.Note("GitLab answered 304 Not Modified: the caller already has a pending to-do on this epic, so nothing changed.")
		card.End(toolutil.HintAction(actionUserTodoList, "list the caller's pending to-dos"))
		return b.String()
	}
	card := toolutil.NewCard(&b, "To-do "+strconv.FormatInt(out.ID, 10))
	card.Link("Epic", fmt.Sprintf("&%d %s", out.EpicIID, out.TargetTitle), out.TargetURL)
	if out.Group != nil {
		card.Field("Group", out.Group.FullPath)
	}
	card.Field("Action", out.ActionName)
	card.Field("State", out.State)
	if out.Author != nil {
		card.Markdown("Author", toolutil.MdUserHandle(out.Author.Username))
	}
	card.Time("Created", out.CreatedAt)
	card.End(toolutil.HintAction(actionUserTodoList, "list the caller's pending to-dos"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatOutputMarkdown)
	toolutil.RegisterMarkdown(FormatReadMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatLinksMarkdown)
	toolutil.RegisterMarkdown(FormatRelatedListMarkdown)
	toolutil.RegisterMarkdown(FormatRelatedLinkMarkdown)
	toolutil.RegisterMarkdown(FormatRelatedLinkListMarkdown)
	toolutil.RegisterMarkdown(FormatTodoMarkdown)
}
