// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemchildren

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// actionWorkItemGet reads one work item in full, which the next steps of
// both formatters name.
const actionWorkItemGet = "issue.work_item_get"

// FormatListMarkdown renders a page of a work item's children as a Markdown
// table, each row naming the ID a reorder takes beside the IID.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Children) == 0 {
		return toolutil.EmptyMessage("child work items")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Child Work Items", len(out.Children), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "IID", "Title", "State", "Type"))
	for _, child := range out.Children {
		kind := ""
		if child.WorkItemType != nil {
			kind = toolutil.EscapeMdTableCell(child.WorkItemType.Name)
		}
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(child.ID, 10),
			strconv.FormatInt(child.IID, 10),
			toolutil.MdTitleLink(child.Title, child.WebURL),
			toolutil.EscapeMdTableCell(child.State),
			kind,
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionWorkItemGet, "read one child in full, given its namespace's full path and its iid"),
		"move a child before or after a sibling with the reorder action of the same scope, given the two IDs (not IIDs) this table shows",
	)
	return b.String()
}

// FormatMarkdown renders the child a reorder moved as the card of one
// object.
func FormatMarkdown(out Output) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Child Work Item: "+out.Title)
	c.Int("ID", out.ID)
	c.Int("IID", out.IID)
	c.Field("Global ID", out.GlobalID)
	c.Field("State", out.State)
	if out.WorkItemType != nil {
		c.Field("Type", out.WorkItemType.Name)
	}
	c.Field("Reference", out.Reference)
	c.URL(out.WebURL)
	c.End(toolutil.HintAction(actionWorkItemGet, "read the moved child in full, given its namespace's full path and its iid"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatMarkdown)
}
