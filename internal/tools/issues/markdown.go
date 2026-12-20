// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package issues

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The hints below name the canonical action IDs declared in action_specs.go.
// A hint names the ID every surface resolves: the dynamic surface executes it,
// and the meta and individual surfaces resolve it to their own tool names, so
// a hint written this way is never a name the serving surface does not
// register, which is what the mix of tool names and bare action words in these
// hints used to be. They were a second block of constants here until the two
// files disagreed about how an issue's notes are listed.

// FormatTodoMarkdown renders a to-do item as the card of one object.
func FormatTodoMarkdown(t TodoOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Todo #%d", t.ID))
	c.Field("Action", t.ActionName)
	c.Field("Target Type", t.TargetType)
	c.Field("Target", t.TargetTitle)
	if t.Author != nil {
		c.Markdown("Author", toolutil.MdUserLink(t.Author.Username, t.Author.WebURL))
	}
	c.Field("Body", t.Body)
	c.Field("State", t.State)
	c.Time("Created", t.CreatedAt)
	c.Time("Updated", t.UpdatedAt)
	c.URL(t.TargetURL)
	c.End(
		toolutil.HintAction(actionTodoMarkDone, "mark this todo as completed"),
		toolutil.HintAction(actionIssueGet, "view the referenced issue"),
	)
	return b.String()
}

// formatIssueList renders an issue list under the given heading, closing with
// the caller's hints.
//
// The three list surfaces differ only in those two things; the table between
// them is the same. Rendering it once is what keeps them that way: the row
// format carries the issue link, the state emoji, the confidential marker and
// the escaping, and a change applied to one copy and not the others would
// silently leave the project, group and global listings rendering differently.
func formatIssueList(out ListOutput, heading string, hints ...string) string {
	if len(out.Issues) == 0 {
		return toolutil.EmptyMessage("issues")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, heading, len(out.Issues), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("IID", "Title", "State", "Author", "Labels"))
	for _, i := range out.Issues {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink(issueReference(i), i.WebURL),
			issueTitleCell(i),
			issueStateCell(i.State),
			toolutil.MdUserHandle(AuthorName(i.BasicOutput)),
			toolutil.EscapeMdTableCell(strings.Join(i.Labels, ", ")),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true, hints...)
	return b.String()
}

// issueReference is the text an issue row is linked by: the full reference
// GitLab renders the issue with when the response carried one, and the #IID
// otherwise.
func issueReference(i Output) string {
	if i.References != nil && i.References.Full != "" {
		return i.References.Full
	}
	return fmt.Sprintf("#%d", i.IID)
}

// issueTitleCell renders an issue's title with the confidential marker a
// restricted issue carries: without it a reader cannot tell a confidential
// issue from an open one, and every row of these tables looked alike.
func issueTitleCell(i Output) string {
	cell := toolutil.EscapeMdTableCell(i.Title)
	if i.Confidential {
		cell += " " + toolutil.EmojiConfidential
	}
	return cell
}

// issueStateCell renders an issue state with its emoji, and nothing when
// GitLab sent no state.
func issueStateCell(state string) string {
	if strings.TrimSpace(state) == "" {
		return ""
	}
	return toolutil.IssueStateEmoji(state) + " " + toolutil.EscapeMdTableCell(state)
}

// FormatListAllMarkdown renders a page of globally-scoped issues as a Markdown
// table. It is registered for [ListAllOutput], the type the global action
// answers with, so this heading and these hints are what a reader of that
// action sees: while both list actions shared one output type, the registry
// had one key for the two of them and this formatter was never reached.
func FormatListAllMarkdown(out ListAllOutput) string {
	return formatIssueList(ListOutput(out), "All Issues",
		toolutil.HintAction(actionIssueGet, "view one issue in full"),
		toolutil.HintAction(actionIssueUpdate, "change state or labels"),
	)
}

// AuthorName returns the issue author's display username for Markdown, read from
// the full author object. It is exported so sibling packages (e.g.
// mergerequests, search) that render issue rows of their own can show the
// author without reaching into the object. It takes [BasicOutput] because the
// author is what every entity that renders an issue carries, the basic one
// included.
func AuthorName(i BasicOutput) string {
	if i.Author != nil {
		return i.Author.Username
	}
	return ""
}

// assigneeUsernames returns the assignee usernames for Markdown rendering,
// read from the full assignee objects.
func assigneeUsernames(i Output) []string {
	names := make([]string, 0, len(i.Assignees))
	for _, a := range i.Assignees {
		if a != nil {
			names = append(names, a.Username)
		}
	}
	return names
}

// handleList renders usernames as the "@handle" list a card row shows, each
// escaped, and nothing at all when there are none, so a card never shows a
// bare "@".
func handleList(names []string) string {
	handles := make([]string, 0, len(names))
	for _, name := range names {
		if handle := toolutil.MdUserHandle(name); handle != "" {
			handles = append(handles, handle)
		}
	}
	return strings.Join(handles, ", ")
}

// closerName returns the username of the user that closed the issue for
// Markdown, read from the full closer object.
func closerName(i Output) string {
	if i.ClosedBy != nil {
		return i.ClosedBy.Username
	}
	return ""
}

// FormatTimeStatsMarkdown renders an issue's time tracking as the card of one
// object: the two durations GitLab renders for a reader and the two counts of
// seconds they are computed from.
func FormatTimeStatsMarkdown(ts TimeStatsOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Time Tracking")
	c.Field("Estimate", ts.HumanTimeEstimate)
	c.Field("Spent", ts.HumanTotalTimeSpent)
	c.Int("Estimate (seconds)", ts.TimeEstimate)
	c.Int("Spent (seconds)", ts.TotalTimeSpent)
	c.End(toolutil.HintAction(actionIssueUpdate, "adjust time tracking"))
	return b.String()
}

// FormatParticipantsMarkdown renders an issue's participants as a Markdown
// table: a collection of objects that share columns.
func FormatParticipantsMarkdown(out ParticipantsOutput) string {
	if len(out.Participants) == 0 {
		return toolutil.EmptyMessage("participants")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Participants", len(out.Participants), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Username", "Name", "State", "Locked"))
	// The username links to the profile GitLab sent, and the instruction to
	// keep links is written only when a row carries one.
	linked := false
	for _, p := range out.Participants {
		linked = linked || p.WebURL != ""
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdUserLink(p.Username, p.WebURL),
			toolutil.EscapeMdTableCell(p.Name),
			toolutil.EscapeMdTableCell(p.State),
			toolutil.BoolEmoji(p.Locked),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, linked,
		toolutil.HintAction(actionIssueGet, "view the issue details"),
		toolutil.HintAction(actionIssueNoteCreate, "notify participants"),
	)
	return b.String()
}

// FormatRelatedMRsMarkdown renders the merge requests tied to an issue as a
// Markdown table.
func FormatRelatedMRsMarkdown(out RelatedMRsOutput, heading string) string {
	if len(out.MergeRequests) == 0 {
		return toolutil.EmptyMessage("merge requests")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, heading, len(out.MergeRequests), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("IID", "Title", "State", "Author", "Source -> Target"))
	for _, mr := range out.MergeRequests {
		author := ""
		if mr.Author != nil {
			author = mr.Author.Username
		}
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink(fmt.Sprintf("!%d", mr.IID), mr.WebURL),
			toolutil.EscapeMdTableCell(mr.Title),
			mrStateCell(mr.State),
			toolutil.MdUserHandle(author),
			toolutil.EscapeMdTableCell(mr.SourceBranch)+" -> "+toolutil.EscapeMdTableCell(mr.TargetBranch),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionMRGet, "view one merge request in full"),
		toolutil.HintAction(actionMRChangesGet, "see its diff"),
	)
	return b.String()
}

// FormatRelatedMRsDetailMarkdown renders the merge requests related to an
// issue as the same table, whose columns every related merge request has.
func FormatRelatedMRsDetailMarkdown(out RelatedMRsDetailOutput) string {
	rows := make([]RelatedMROutput, len(out.MergeRequests))
	for i := range out.MergeRequests {
		rows[i] = out.MergeRequests[i].RelatedMROutput
	}
	return FormatRelatedMRsMarkdown(RelatedMRsOutput{MergeRequests: rows, Pagination: out.Pagination}, "Related MRs")
}

// mrStateCell renders a merge request state with its emoji, the way every
// merge request row in the tree shows it.
func mrStateCell(state string) string {
	if strings.TrimSpace(state) == "" {
		return ""
	}
	return toolutil.MRStateEmoji(state) + " " + toolutil.EscapeMdTableCell(state)
}

// FormatMarkdown renders a single issue as the card of one object: its own
// fields, then the description as quoted prose under its label.
func FormatMarkdown(i Output) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, issueHeading(i))
	if i.References != nil {
		c.Field("Reference", i.References.Full)
	}
	c.Markdown("State", issueStateCell(i.State))
	if i.IssueType != "" && i.IssueType != "issue" {
		c.Field("Type", i.IssueType)
	}
	c.Flag(toolutil.EmojiConfidential, "Confidential", i.Confidential)
	c.Markdown("Author", toolutil.MdUserHandle(AuthorName(i.BasicOutput)))
	// A label title is free text: GitLab's only rule on one is that it carries
	// no comma.
	c.Field("Labels", strings.Join(i.Labels, ", "))
	c.Markdown("Assignees", handleList(assigneeUsernames(i)))
	if i.Milestone != nil {
		c.Field("Milestone", i.Milestone.Title)
	}
	// A weight of 0 is one GitLab stores, so it is shown; an issue without
	// a weight has none to show.
	if i.Weight != nil {
		c.Int("Weight", *i.Weight)
	}
	c.Time("Due Date", i.DueDate)
	c.Time("Created", i.CreatedAt)
	c.Markdown("Closed By", toolutil.MdUserHandle(closerName(i)))
	c.Time("Closed", i.ClosedAt)
	c.Count("Linked MRs", i.MergeRequestCount)
	if i.TaskCompletionStatus != nil && i.TaskCompletionStatus.Count > 0 {
		c.Field("Tasks", fmt.Sprintf("%d/%d completed", i.TaskCompletionStatus.CompletedCount, i.TaskCompletionStatus.Count))
	}
	c.Count("Comments", i.UserNotesCount)
	c.URL(i.WebURL)
	c.Text("Description", i.Description)
	c.Note(toolutil.RichContentHint(toolutil.DetectRichContent(i.Description), i.WebURL))
	c.End(
		toolutil.HintAction(actionIssueNoteList, "see comments on this issue"),
		toolutil.HintAction(actionIssueUpdate, "change title, labels, assignees, or milestone"),
		toolutil.HintAction(actionIssueMRsRelated, "find linked MRs"),
	)
	return b.String()
}

// issueHeading composes the card's heading: the state as a glyph, the issue's
// reference and its title, with the confidential marker a restricted issue
// carries. The whole composition is escaped by the card.
func issueHeading(i Output) string {
	heading := fmt.Sprintf("%s Issue #%d: %s", toolutil.IssueStateEmoji(i.State), i.IID, i.Title)
	if i.Confidential {
		heading += " " + toolutil.EmojiConfidential
	}
	return heading
}

// formatGetMarkdownResult renders a single issue. The canonical resource is
// not embedded here: the issue.get spec declares it and the dispatchers embed
// it, the same way as for every other get action.
func formatGetMarkdownResult(out getOutput) *mcp.CallToolResult {
	return toolutil.ToolResultAnnotated(FormatMarkdown(out.Output), toolutil.ContentDetail)
}

// FormatListMarkdown renders a page of a project's issues as a Markdown table.
func FormatListMarkdown(out ListOutput) string {
	return formatIssueList(out, "Issues",
		toolutil.HintAction(actionIssueGet, "see one issue's full details and description"),
		toolutil.HintAction(actionIssueCreate, "create a new issue"),
		toolutil.HintAction(actionIssueNoteCreate, "add a comment"),
	)
}

// FormatListGroupMarkdown renders a page of a group's issues as a Markdown
// table, through the same renderer the project and global listings use.
func FormatListGroupMarkdown(out ListGroupOutput) string {
	return formatIssueList(ListOutput{Issues: out.Issues, Pagination: out.Pagination}, "Group Issues",
		toolutil.HintAction(actionIssueGet, "view one issue in full"),
		toolutil.HintAction(actionIssueCreate, "open a new issue"),
	)
}

// FormatUserAgentDetailMarkdown renders the user agent detail of an issue as
// the card of one object.
func FormatUserAgentDetailMarkdown(out UserAgentDetailOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Issue #%d User Agent Detail", out.IssueIID))
	c.Int("Issue IID", out.IssueIID)
	c.Code("User Agent", out.UserAgent)
	c.Code("IP Address", out.IPAddress)
	c.Bool("Submitted to Akismet", out.AkismetSubmitted)
	c.End(toolutil.HintAction(actionIssueGet, "read the issue itself"))
	return b.String()
}

// metricImageLinkCell renders a metric image's link as the link a reader
// follows, labeled with the caption whoever uploaded it typed, or with the
// address itself when they typed none.
func metricImageLinkCell(img MetricImageOutput) string {
	if img.URL == "" {
		return ""
	}
	label := img.URLText
	if label == "" {
		label = img.URL
	}
	return toolutil.MdTitleLink(label, img.URL)
}

// FormatMetricImageListMarkdown renders the metric images of an incident as a
// Markdown table. GitLab pages none of them, so the table carries no
// pagination footer.
func FormatMetricImageListMarkdown(out MetricImageListOutput) string {
	if len(out.Images) == 0 {
		return toolutil.EmptyMessage("metric images")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, fmt.Sprintf("Incident #%d Metric Images", out.IssueIID), len(out.Images), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Filename", "File Path", "Metric Link", "Created"))
	linked := false
	for _, img := range out.Images {
		linked = linked || img.URL != ""
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(img.ID, 10),
			// The file name, the path and the caption are chosen by
			// whoever uploaded the image.
			toolutil.EscapeMdTableCell(img.Filename),
			toolutil.EscapeMdTableCell(img.FilePath),
			metricImageLinkCell(img),
			toolutil.FormatTime(img.CreatedAt),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, linked,
		toolutil.HintAction(actionIssueMetricImageUpload, "add another metric image to the incident"),
		toolutil.HintAction(actionIssueMetricImageUpdate, "change an image's link or caption, given its metric_image_id"),
	)
	return b.String()
}

// FormatMetricImageMarkdown renders one metric image of an incident as the
// card of one object.
func FormatMetricImageMarkdown(img MetricImageOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Metric Image #%d", img.ID))
	c.Int("ID", img.ID)
	// The file name, the path and the caption are chosen by whoever uploaded
	// the image.
	c.Field("Filename", img.Filename)
	c.Field("File Path", img.FilePath)
	c.Markdown("Metric Link", metricImageLinkCell(img))
	c.Field("URL Text", img.URLText)
	c.Time("Created", img.CreatedAt)
	c.End(
		toolutil.HintAction(actionIssueMetricImageList, "see every metric image on this incident"),
		toolutil.HintAction(actionIssueMetricImageUpdate, "change this image's link or caption"),
	)
	return b.String()
}

func init() {
	toolutil.RegisterMarkdownResult(formatGetMarkdownResult)
	toolutil.RegisterMarkdown(FormatUserAgentDetailMarkdown)
	toolutil.RegisterMarkdown(FormatMetricImageListMarkdown)
	toolutil.RegisterMarkdown(FormatMetricImageMarkdown)
	toolutil.RegisterMarkdown(FormatMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatListAllMarkdown)
	toolutil.RegisterMarkdown(FormatTodoMarkdown)
	toolutil.RegisterMarkdown(FormatTimeStatsMarkdown)
	toolutil.RegisterMarkdown(FormatParticipantsMarkdown)
	toolutil.RegisterMarkdown(func(v RelatedMRsOutput) string { return FormatRelatedMRsMarkdown(v, "Closing MRs") })
	toolutil.RegisterMarkdown(FormatRelatedMRsDetailMarkdown)
	toolutil.RegisterMarkdown(FormatListGroupMarkdown)
}
