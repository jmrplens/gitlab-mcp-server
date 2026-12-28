// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epicissues

import (
	"fmt"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatListMarkdown renders the issues of one epic as a Markdown table: a
// collection of objects that share columns.
//
// The ID column carries the GraphQL global id, which is what the reorder
// action takes; the reference is linked to the issue, which is what the
// preserve-links hint is for and what the table used to promise without
// carrying a single link. The full reference names the project the child
// lives in, which is what the assign and remove actions take as
// child_project_path; a row GitLab sent without one falls back to #iid.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Issues) == 0 {
		return toolutil.EmptyMessage("issues in this epic")
	}
	var b strings.Builder
	// A cursor connection counts nothing it has not walked, so the heading
	// carries the count shown and the cursor line at the bottom says whether
	// more follow.
	toolutil.WriteListHeading(&b, "Epic Issues", len(out.Issues), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Reference", "Type", "Title", "State", "Author", "Labels", "Created"))
	for _, issue := range out.Issues {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdCodeSpanCell(issue.ID),
			toolutil.MdTitleLink(childReference(issue), issue.WebURL),
			toolutil.EscapeMdTableCell(issue.Type),
			toolutil.EscapeMdTableCell(issue.Title),
			issueStateCell(issue.State),
			toolutil.MdUserHandle(issue.Author),
			toolutil.EscapeMdTableCell(strings.Join(issue.Labels, ", ")),
			toolutil.FormatTime(issue.CreatedAt),
		))
	}
	toolutil.WriteGraphQLPagination(&b, out.Pagination, len(out.Issues))
	toolutil.WriteHints(&b, toolutil.ListHints(
		toolutil.PartialPageHint(out.partial),
		toolutil.HintAction(actionEpicIssueAssign, "add an issue to this epic"),
		toolutil.HintAction(actionEpicIssueRemove, "unlink an issue from this epic"),
	)...)
	return b.String()
}

// childReference is the text a child's row links: its full reference, or
// #iid when GitLab sent none.
func childReference(issue ChildOutput) string {
	if issue.Reference != "" {
		return issue.Reference
	}
	return fmt.Sprintf("#%d", issue.IID)
}

// issueStateCell renders an issue state with the emoji every issue row in the
// tree shows, and nothing when the query did not select one.
func issueStateCell(state string) string {
	if strings.TrimSpace(state) == "" {
		return ""
	}
	return toolutil.IssueStateEmoji(state) + " " + toolutil.EscapeMdTableCell(state)
}

// FormatAssignMarkdown renders an epic-issue assignment as the card of the
// link it made: the two global ids the mutation echoed, which are what every
// later call on this pair takes.
func FormatAssignMarkdown(out AssignOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Epic Issue assigned")
	c.Code("Epic", out.EpicGID)
	c.Code("Issue", out.ChildGID)
	c.End(
		toolutil.HintAction(actionEpicIssueList, "view all issues in the epic"),
		toolutil.HintAction(actionEpicIssueRemove, "unlink an issue from the epic"),
	)
	return b.String()
}

// FormatRemoveMarkdown renders an epic-issue removal as the card of the link
// it removed: the epic the issue was checked to belong to and the issue now
// outside it. Its next steps are the epic's list and assigning the issue
// back, since removing it again has nothing left to remove.
func FormatRemoveMarkdown(out RemoveOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Epic Issue removed")
	c.Code("Epic", out.EpicGID)
	c.Code("Issue", out.ChildGID)
	c.End(
		toolutil.HintAction(actionEpicIssueList, "view the issues left in the epic"),
		toolutil.HintAction(actionEpicIssueAssign, "assign the issue to an epic again"),
	)
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatAssignMarkdown)
	toolutil.RegisterMarkdown(FormatRemoveMarkdown)
}
