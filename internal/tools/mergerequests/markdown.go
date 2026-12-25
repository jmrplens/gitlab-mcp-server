// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergerequests

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issues"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrapprovals"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The hints below name canonical action IDs, which is the one form every
// surface resolves: the dynamic surface executes the ID, and the meta and
// individual surfaces resolve it to their own tool names, so a hint written
// this way is never a name the serving surface does not register. The IDs
// themselves are declared once in action_specs.go, beside the related-action
// metadata that names the same actions. A second block here is what let the
// two drift apart, one spelling the diff action "mr_review.changes_get" and
// the other "merge_request.changes_get".

type mergeRequestNotFoundOutput struct {
	Identifier string
}

func formatMergeRequestNotFound(out mergeRequestNotFoundOutput) *mcp.CallToolResult {
	return toolutil.NotFoundResult(
		"Merge Request", out.Identifier,
		"Use merge_request.list with project_id to list available merge requests",
		"Verify the merge request IID is correct for this project",
		"The merge request may have been deleted",
	)
}

// FormatMarkdown renders a single merge request as the card of one object: its
// own fields, the conditions that hold, then the description as quoted prose.
func FormatMarkdown(mr Output) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, mergeRequestHeading(mr))
	c.Field("Project", mrProjectPath(mr))
	c.Markdown("State", mrStateCell(mr.State))
	c.Flag(toolutil.EmojiDraft, "Draft merge request", mr.Draft)
	// A branch name is not an identifier: git check-ref-format forbids a space
	// and the control bytes and permits '|', '<' and '>', so a pushable branch
	// can end a row or open a tag in it.
	c.Field("Source", mr.SourceBranch)
	c.Field("Target", mr.TargetBranch)
	c.Field("Merge Status", mr.DetailedMergeStatus)
	c.Warn("Has conflicts", mr.HasConflicts)
	c.Markdown("Author", toolutil.MdUserHandle(authorName(mr.Author)))
	c.Markdown("Assignees", handleList(userNames(mr.Assignees)))
	c.Markdown("Reviewers", handleList(userNames(mr.Reviewers)))
	if mr.Milestone != nil {
		c.Field("Milestone", mr.Milestone.Title)
	}
	// A label title is free text: GitLab's only rule on one is that it carries
	// no comma.
	c.Field("Labels", strings.Join(mr.Labels, ", "))
	c.Markdown("Pipeline", mrPipelineCell(mr))
	c.Field("Changes", changesText(mr.ChangesCount))
	c.Time("Created", mr.CreatedAt)
	writeTerminalActor(c, mr)
	c.Count("Comments", mr.UserNotesCount)
	// The four conditions that decide whether a merge request can be worked on
	// at all, and none of which the card used to show: a locked discussion
	// refuses every comment, an auto-merge is already scheduled, a rebase is
	// running, and a merge error is why the last attempt failed.
	c.Warn("Discussion locked", mr.DiscussionLocked)
	c.Flag(toolutil.EmojiRefresh, "Auto-merge set (merges when the pipeline succeeds)", mr.MergeWhenPipelineSucceeds)
	c.Flag(toolutil.EmojiRefresh, "Rebase in progress", mr.RebaseInProgress)
	c.Field("Merge Error", mr.MergeError)
	c.URL(mr.WebURL)
	c.Text("Description", mr.Description)
	c.Note(toolutil.RichContentHint(toolutil.DetectRichContent(mr.Description), mr.WebURL))
	c.End(
		toolutil.HintAction(actionChangesGet, "see the diff of this merge request"),
		toolutil.HintAction(actionDiscussionList, "see its review threads"),
		toolutil.HintAction(actionMRPipelines, "check its CI status"),
		toolutil.HintAction(actionMRApprove, "approve it"),
		toolutil.HintAction(actionMRMerge, "merge it"),
	)
	return b.String()
}

// mergeRequestHeading composes the card's heading: the state as a glyph, the
// draft marker a draft carries, the reference and the title. The whole
// composition is escaped by the card.
func mergeRequestHeading(mr Output) string {
	prefix := toolutil.MRStateEmoji(mr.State)
	if mr.Draft {
		prefix += " " + toolutil.EmojiDraft
	}
	heading := fmt.Sprintf("%s MR !%d", prefix, mr.IID)
	if strings.TrimSpace(mr.Title) == "" {
		return heading
	}
	return heading + ": " + mr.Title
}

// mrStateCell renders a merge request state with its emoji, and nothing when
// GitLab sent no state.
func mrStateCell(state string) string {
	if strings.TrimSpace(state) == "" {
		return ""
	}
	return toolutil.MRStateEmoji(state) + " " + toolutil.EscapeMdTableCell(state)
}

// changesText renders GitLab's own count of changed files, which it sends as a
// string because it caps it ("1000+").
func changesText(count string) string {
	if strings.TrimSpace(count) == "" {
		return ""
	}
	return count + " files"
}

// mrPipelineCell renders the merge request's pipeline as its number linked to
// the pipeline, with the status glyph and word when GitLab sent one.
func mrPipelineCell(mr Output) string {
	if mr.Pipeline == nil || mr.Pipeline.ID <= 0 {
		return ""
	}
	cell := toolutil.MdTitleLink(fmt.Sprintf("#%d", mr.Pipeline.ID), mr.Pipeline.WebURL)
	if mr.Pipeline.Status != "" {
		cell += " " + toolutil.PipelineStatusEmoji(mr.Pipeline.Status) + " " + toolutil.EscapeMdTableCell(mr.Pipeline.Status)
	}
	return cell
}

// writeTerminalActor writes who ended the merge request and when, for the two
// states that have an ending.
func writeTerminalActor(c *toolutil.Card, mr Output) {
	switch mr.State {
	case "merged":
		c.Markdown("Merged By", toolutil.MdUserHandle(userName(mr.MergeUser)))
		c.Time("Merged", mr.MergedAt)
	case "closed":
		c.Markdown("Closed By", toolutil.MdUserHandle(userName(mr.ClosedBy)))
		c.Time("Closed", mr.ClosedAt)
	}
}

// AuthorName returns the username of the merge request author, or "" when the
// author object is absent. Exported for downstream consumers (e.g. search)
// that render the author after the 1:1 object migration.
func AuthorName(mr Output) string {
	return authorName(mr.Author)
}

// ProjectPath returns the "group/project" path derived from the MR references
// object, or "" when unavailable. Exported for downstream consumers (e.g.
// search) that previously read the flattened project_path scalar.
func ProjectPath(mr Output) string {
	return mrProjectPath(mr)
}

// mrProjectPath derives the "group/project" path from the MR references object
// (the part before the "!IID" suffix in the full reference), or "" when the
// references object is absent or malformed.
func mrProjectPath(mr Output) string {
	if mr.References == nil {
		return ""
	}
	// A reference with no "!" (LastIndex -1) and one that starts with it (0)
	// both carry no path before the suffix, so both slice to nothing.
	full := mr.References.Full
	return full[:max(strings.LastIndex(full, "!"), 0)]
}

// authorName returns the username of a merge request's author, or "" when nil.
func authorName(u *toolutil.MergeRequestAuthorOutput) string {
	if u == nil {
		return ""
	}
	return u.Username
}

// userName returns the username of a basic-user object, or "" when nil.
func userName(u *toolutil.BasicUserOutput) string {
	if u == nil {
		return ""
	}
	return u.Username
}

// userNames maps a slice of basic-user objects to their usernames, skipping nil.
func userNames(users []*toolutil.BasicUserOutput) []string {
	out := make([]string, 0, len(users))
	for _, u := range users {
		if u == nil {
			continue
		}
		out = append(out, u.Username)
	}
	return out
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

// approverList renders the approvals of a merge request as the card row lists
// them: each approver as a link to their profile, with the time they approved,
// and nothing when nobody has.
func approverList(approvers []ApproverOutput) string {
	cells := make([]string, 0, len(approvers))
	for _, approver := range approvers {
		if approver.User == nil {
			continue
		}
		cell := toolutil.MdUserLink(approver.User.Username, approver.User.WebURL)
		if at := toolutil.FormatTime(approver.ApprovedAt); at != "" {
			cell += " (" + at + ")"
		}
		cells = append(cells, cell)
	}
	return strings.Join(cells, ", ")
}

// FormatListMarkdown renders a page of merge requests as a Markdown table: a
// collection of objects that share columns.
func FormatListMarkdown(out ListOutput) string {
	if len(out.MergeRequests) == 0 {
		return toolutil.EmptyMessage("merge requests")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Merge Requests", len(out.MergeRequests), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("IID", "Title", "State", "Author", "Project", "Source -> Target"))
	for _, mr := range out.MergeRequests {
		title := toolutil.EscapeMdTableCell(mr.Title)
		if mr.Draft {
			title += " " + toolutil.EmojiDraft
		}
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink(fmt.Sprintf("!%d", mr.IID), mr.WebURL),
			title,
			mrStateCell(mr.State),
			toolutil.MdUserHandle(authorName(mr.Author)),
			toolutil.EscapeMdTableCell(mrProjectPath(mr)),
			toolutil.EscapeMdTableCell(mr.SourceBranch)+" -> "+toolutil.EscapeMdTableCell(mr.TargetBranch),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionMRGet, "see one merge request in full"),
		toolutil.HintAction(actionMRCreate, "open a new merge request"),
		toolutil.HintAction(actionChangesGet, "review a merge request's diff"),
	)
	return b.String()
}

// FormatApproveMarkdown renders the approval state after an approve or
// unapprove as the card of one object: the rows every edition answers with,
// then the approval state an Enterprise Edition instance adds, each row only
// when GitLab sent its key.
func FormatApproveMarkdown(a ApproveOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "MR Approval Status")
	c.Bool("Approved", a.Approved)
	c.Int("Approvals Given", int64(a.ApprovedBy))
	c.Bool("You Approved", a.UserHasApproved)
	c.Bool("You Can Approve", a.UserCanApprove)
	c.Markdown("Approved By", approverList(a.ApprovedByUsers))
	mrapprovals.WriteEnterpriseRows(c, a.EnterpriseApprovalState)
	c.End(approveHints(a)...)
	return b.String()
}

// approveHints chooses the next steps the approval state leaves open. The
// card answers an unapprove as well as an approve, so a merge is offered only
// while the merge request reads approved: an unapprove can leave it approved
// by nobody, and an approve can leave an Enterprise build's rules wanting
// more. Otherwise the hint points at the rules still to satisfy. An approval
// is offered to a caller who may give one and has not, which is where an
// unapprove leaves the caller who withdrew theirs.
func approveHints(a ApproveOutput) []string {
	hints := make([]string, 0, 3)
	if a.Approved {
		hints = append(hints, toolutil.HintAction(actionMRMerge, "merge this merge request"))
	} else {
		hints = append(hints, toolutil.HintAction(actionApprovalState, "see each approval rule and whether it is satisfied"))
	}
	if a.UserCanApprove && !a.UserHasApproved {
		hints = append(hints, toolutil.HintAction(actionMRApprove, "approve this merge request"))
	}
	return append(hints, toolutil.HintAction(actionMRGet, "see its full details"))
}

// FormatCommitsMarkdown renders the commits of a merge request as a Markdown
// table.
func FormatCommitsMarkdown(out CommitsOutput) string {
	if len(out.Commits) == 0 {
		return toolutil.EmptyMessage("commits")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "MR Commits", len(out.Commits), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Short ID", "Title", "Author", "Date"))
	for _, commit := range out.Commits {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink(commit.ShortID, commit.WebURL),
			toolutil.EscapeMdTableCell(commit.Title),
			toolutil.EscapeMdTableCell(commit.AuthorName),
			toolutil.FormatTime(commit.CommittedDate),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionCommitGet, "view one of these commits"),
		toolutil.HintAction(actionChangesGet, "review the combined diff"),
	)
	return b.String()
}

// FormatPipelinesMarkdown renders the pipelines of a merge request as a
// Markdown table.
func FormatPipelinesMarkdown(out PipelinesOutput) string {
	if len(out.Pipelines) == 0 {
		return toolutil.EmptyMessage("pipelines")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "MR Pipelines", len(out.Pipelines), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Status", "Source", "Ref"))
	for _, p := range out.Pipelines {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink(fmt.Sprintf("#%d", p.ID), p.WebURL),
			pipelineStatusCell(p.Status),
			toolutil.EscapeMdTableCell(p.Source),
			toolutil.EscapeMdTableCell(p.Ref),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(pipelineGetAction, "view one pipeline's details"),
		toolutil.HintAction(actionJobList, "see its job statuses"),
	)
	return b.String()
}

// pipelineStatusCell renders a pipeline status with its glyph, and nothing when
// GitLab sent no status.
func pipelineStatusCell(status string) string {
	if strings.TrimSpace(status) == "" {
		return ""
	}
	return toolutil.PipelineStatusEmoji(status) + " " + toolutil.EscapeMdTableCell(status)
}

// FormatRebaseMarkdown renders the outcome of a rebase.
func FormatRebaseMarkdown(r RebaseOutput) string {
	var b strings.Builder
	heading := toolutil.EmojiSuccess + " Rebase completed"
	note := "The rebase has finished successfully."
	if r.RebaseInProgress {
		heading = toolutil.EmojiRefresh + " Rebase in progress"
		note = "The rebase has been initiated and is currently running."
	}
	c := toolutil.NewCard(&b, heading)
	c.Bool("Rebase in progress", r.RebaseInProgress)
	c.Note(note)
	c.End(
		toolutil.HintAction(actionMRGet, "check whether the rebase has finished"),
		toolutil.HintAction(actionMRMerge, "merge once it has"),
	)
	return b.String()
}

// FormatParticipantsMarkdown renders the participants of a merge request as a
// Markdown table.
func FormatParticipantsMarkdown(out ParticipantsOutput) string {
	if len(out.Participants) == 0 {
		return toolutil.EmptyMessage("participants")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "MR Participants", len(out.Participants), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Username", "Name", "State", "Locked"))
	for _, p := range out.Participants {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(p.ID, 10),
			toolutil.MdUserLink(p.Username, p.WebURL),
			toolutil.EscapeMdTableCell(p.Name),
			toolutil.EscapeMdTableCell(p.State),
			toolutil.BoolEmoji(p.Locked),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionMRGet, "view the merge request"),
		toolutil.HintAction(actionNoteCreate, "notify these participants"),
	)
	return b.String()
}

// FormatReviewersMarkdown renders the reviewers of a merge request as a
// Markdown table.
func FormatReviewersMarkdown(out ReviewersOutput) string {
	if len(out.Reviewers) == 0 {
		return toolutil.EmptyMessage("reviewers")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "MR Reviewers", len(out.Reviewers), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Username", "Name", "Review State", "Assigned At"))
	for _, r := range out.Reviewers {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(r.ID, 10),
			toolutil.MdUserLink(r.Username, r.WebURL),
			toolutil.EscapeMdTableCell(r.Name),
			toolutil.EscapeMdTableCell(r.Review),
			toolutil.FormatTime(r.CreatedAt),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionMRUpdate, "add or change reviewers"),
		toolutil.HintAction(actionMRApprove, "approve the merge request"),
	)
	return b.String()
}

// FormatIssuesClosedMarkdown renders the issues a merge would close as a
// Markdown table.
func FormatIssuesClosedMarkdown(out IssuesClosedOutput) string {
	count := len(out.Issues) + len(out.ExternalIssues)
	if count == 0 {
		return toolutil.EmptyMessage("issues that would be closed on merge")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Issues Closed on Merge", count, out.Pagination)
	writeIssueRows(&b, out.Issues, out.ExternalIssues)
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionIssueGet, "view one of these issues"),
		toolutil.HintAction(actionMRMerge, "merge and close them"),
	)
	return b.String()
}

// FormatRelatedIssuesMarkdown renders the issues a merge request references as
// a Markdown table.
func FormatRelatedIssuesMarkdown(out RelatedIssuesOutput) string {
	count := len(out.Issues) + len(out.ExternalIssues)
	if count == 0 {
		return toolutil.EmptyMessage("related issues")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Related Issues", count, out.Pagination)
	writeIssueRows(&b, out.Issues, out.ExternalIssues)
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionIssueGet, "view one issue's details"),
		toolutil.HintAction(actionMRRelatedIssues, "list them again after the merge request changes"),
	)
	return b.String()
}

// writeIssueRows writes the issue table the two issue listings share: the same
// columns, the same escaping and the same state glyph, so the two cannot drift.
// An external tracker's issue follows the issues of this instance, in the
// order GitLab sends them, named by the tracker's identifier: GitLab sends
// such a row no IID, and a title is all it carries besides.
func writeIssueRows(b *strings.Builder, list []issues.BasicOutput, external []ExternalIssueOutput) {
	b.WriteString(toolutil.MarkdownTableHeader("IID", "Title", "State", "Author", "Labels"))
	for _, issue := range list {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink(fmt.Sprintf("#%d", issue.IID), issue.WebURL),
			toolutil.EscapeMdTableCell(issue.Title),
			issueStateCell(issue.State),
			toolutil.MdUserHandle(issues.AuthorName(issue)),
			toolutil.EscapeMdTableCell(strings.Join(issue.Labels, ", ")),
		))
	}
	for _, issue := range external {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(issue.ID),
			toolutil.EscapeMdTableCell(issue.Title),
			"", "", "",
		))
	}
}

// issueStateCell renders an issue state with its emoji, and nothing when GitLab
// sent no state.
func issueStateCell(state string) string {
	if strings.TrimSpace(state) == "" {
		return ""
	}
	return toolutil.IssueStateEmoji(state) + " " + toolutil.EscapeMdTableCell(state)
}

// FormatCreatePipelineMarkdown renders the pipeline a merge request just
// created as the card of one object, and a creation GitLab only queued as the
// word that it did.
func FormatCreatePipelineMarkdown(p CreatePipelineOutput) string {
	var b strings.Builder
	if p.CreationQueued {
		c := toolutil.NewCard(&b, "Pipeline Creation Queued")
		c.Markdown("Result", "GitLab accepted the request and creates the pipeline in the background. The creation can still fail")
		c.End(toolutil.HintAction(actionMRPipelines, "find the pipeline once GitLab has created it"))
		return b.String()
	}
	c := toolutil.NewCard(&b, fmt.Sprintf("%s Pipeline #%d Created", toolutil.PipelineStatusEmoji(p.Status), p.ID))
	c.Int("ID", p.ID)
	c.Markdown("Status", pipelineStatusCell(p.Status))
	c.Field("Source", p.Source)
	c.Field("Ref", p.Ref)
	c.Code("SHA", p.SHA)
	c.URL(p.WebURL)
	c.End(
		toolutil.HintAction(pipelineGetAction, "check the pipeline's progress"),
		toolutil.HintAction(actionJobList, "monitor its job statuses"),
	)
	return b.String()
}

// FormatTimeStatsMarkdown renders a merge request's time tracking as the card
// of one object: the two durations GitLab renders for a reader and the two
// counts of seconds they are computed from.
func FormatTimeStatsMarkdown(ts TimeStatsOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Time Tracking Stats")
	c.FieldOr("Estimate", ts.HumanTimeEstimate, "not set")
	c.FieldOr("Spent", ts.HumanTotalTimeSpent, "none")
	c.Int("Estimate (seconds)", ts.TimeEstimate)
	c.Int("Spent (seconds)", ts.TotalTimeSpent)
	c.End(
		toolutil.HintAction(actionMRTimeEstimateSet, "set the estimate"),
		toolutil.HintAction(actionMRSpentTimeAdd, "log time spent"),
	)
	return b.String()
}

// FormatCreateTodoMarkdown renders the to-do item a merge request just created
// as the card of one object.
func FormatCreateTodoMarkdown(t CreateTodoOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Todo #%d", t.ID))
	c.Int("ID", t.ID)
	c.Field("Action", t.ActionName)
	c.Field("Target Type", t.TargetType)
	c.Field("Target", t.TargetTitle)
	c.Field("Project", t.ProjectName)
	if t.Author != nil {
		c.Markdown("Author", toolutil.MdUserLink(t.Author.Username, t.Author.WebURL))
	}
	c.Field("Body", t.Body)
	c.Field("State", t.State)
	c.Time("Created", t.CreatedAt)
	c.Time("Updated", t.UpdatedAt)
	c.URL(t.TargetURL)
	c.End(
		toolutil.HintAction(actionMRGet, "view the merge request this is about"),
		toolutil.HintAction(actionTodoMarkDone, "mark this todo as completed"),
	)
	return b.String()
}

// FormatDependencyMarkdown renders one merge request dependency as the card of
// one object, with the merge requests at both ends as nested objects.
func FormatDependencyMarkdown(d DependencyOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("MR Dependency #%d", d.ID))
	c.Int("ID", d.ID)
	c.Count("Project ID", d.ProjectID)
	writeBlockingMR(c, "Blocking MR", d.BlockingMergeRequest)
	writeBlockingMR(c, "Blocked MR", d.BlockedMergeRequest)
	c.End(
		toolutil.HintAction(actionMRGet, "view either merge request in full"),
		toolutil.HintAction(actionMRDependencies, "list the dependencies of this merge request"),
	)
	return b.String()
}

// writeBlockingMR writes one end of a dependency as a nested object under its
// label, or nothing when GitLab did not send it.
func writeBlockingMR(c *toolutil.Card, label string, mr *BlockingMergeRequestOutput) {
	if mr == nil {
		return
	}
	sub := c.Sub(label)
	sub.Markdown("Reference", toolutil.MdTitleLink(fmt.Sprintf("!%d", mr.IID), mr.WebURL))
	sub.Int("ID", mr.ID)
	sub.Field("Title", mr.Title)
	sub.Markdown("State", mrStateCell(mr.State))
	sub.Field("Source", mr.SourceBranch)
	sub.Field("Target", mr.TargetBranch)
}

// FormatDependenciesMarkdown renders the dependencies of a merge request as a
// Markdown table.
func FormatDependenciesMarkdown(out DependenciesOutput) string {
	if len(out.Dependencies) == 0 {
		return toolutil.EmptyMessage("dependencies")
	}
	return dependencyTable("MR Dependencies", "Blocking MR", out.Dependencies, out.Pagination,
		func(d DependencyOutput) *BlockingMergeRequestOutput { return d.BlockingMergeRequest },
		toolutil.HintAction(actionMRGet, "view a blocking merge request"),
		toolutil.HintAction(actionMRMerge, "merge a blocker to clear the dependency"),
	)
}

// FormatBlockeesMarkdown renders the merge requests a merge request blocks as
// a Markdown table, each row naming the blocked end of the dependency.
func FormatBlockeesMarkdown(out BlockeesOutput) string {
	if len(out.Blockees) == 0 {
		return toolutil.EmptyMessage("merge requests blocked by this one")
	}
	return dependencyTable("Blocked MRs", "Blocked MR", out.Blockees, out.Pagination,
		func(d DependencyOutput) *BlockingMergeRequestOutput { return d.BlockedMergeRequest },
		toolutil.HintAction(actionMRDependencyGet, "read one of these dependencies in full"),
		toolutil.HintAction(actionMRMerge, "merge this merge request to unblock them"),
	)
}

// dependencyTable renders a page of dependencies as a table of the end each
// row is about, which end picks: the blocking merge request of a
// dependencies list, the blocked one of a blockees list.
func dependencyTable(heading, column string, deps []DependencyOutput, page toolutil.PaginationOutput, end func(DependencyOutput) *BlockingMergeRequestOutput, hints ...string) string {
	var b strings.Builder
	toolutil.WriteListHeading(&b, heading, len(deps), page)
	b.WriteString(toolutil.MarkdownTableHeader("ID", column, "Title", "State"))
	for _, d := range deps {
		reference, title, state := "", "", ""
		if mr := end(d); mr != nil {
			reference = toolutil.MdTitleLink(fmt.Sprintf("!%d", mr.IID), mr.WebURL)
			title, state = toolutil.EscapeMdTableCell(mr.Title), mrStateCell(mr.State)
		}
		b.WriteString(toolutil.MarkdownTableRow(strconv.FormatInt(d.ID, 10), reference, title, state))
	}
	toolutil.WriteListFooter(&b, page, true, hints...)
	return b.String()
}

// FormatLegacyChangesMarkdown renders a merge request with its changes: the
// merge request's own card, then the changed files as a table, then each
// diff in a fence sized to its content. The patch of a file GitLab marks
// generated is left out unless the caller asked for it, and the file is
// listed with the lines it adds and removes instead, as mr_review.changes_get
// does (issue 1713).
func FormatLegacyChangesMarkdown(out LegacyChangesOutput) string {
	var b strings.Builder
	b.WriteString(FormatMarkdown(out.MergeRequest))
	c := toolutil.NewCard(&b, fmt.Sprintf("Changes of !%d", out.MergeRequest.IID))
	c.Int("Files", int64(len(out.Changes)))
	c.Warn("Diff limits cut the list short (pass access_raw_diffs)", out.Overflow)
	if len(out.Changes) > 0 {
		t := c.Table("Files", "Path", "Status")
		for _, d := range out.Changes {
			t.Row(toolutil.EscapeMdTableCell(d.NewPath), legacyChangeStatus(d))
		}
		writeLegacyGeneratedTable(c, out.Changes, out.IncludeGenerated)
		for _, d := range out.Changes {
			if d.GeneratedFile && !out.IncludeGenerated {
				continue
			}
			c.Fence(d.NewPath, "diff", d.Diff)
		}
	}
	c.End(
		toolutil.HintAction(actionChangesGet, "page through the diffs with the current diffs list"),
		toolutil.HintAction(actionMRGet, "read the merge request alone"),
	)
	return b.String()
}

// legacyChangeStatus names what happened to a file, with "(generated)" after
// it when GitLab marks the file generated.
func legacyChangeStatus(d LegacyChangeOutput) string {
	var status string
	switch {
	case d.NewFile:
		status = "added"
	case d.DeletedFile:
		status = "deleted"
	case d.RenamedFile:
		status = "renamed from " + toolutil.EscapeMdTableCell(d.OldPath)
	default:
		status = "modified"
	}
	if d.GeneratedFile {
		status += " (generated)"
	}
	return status
}

// writeLegacyGeneratedTable lists the generated files whose patch is left
// out, each with the lines it adds and removes, and says how to see the
// patches. A generated file that arrived with no patch is not listed: there
// is nothing to leave out, and the file table already marks it.
func writeLegacyGeneratedTable(c *toolutil.Card, changes []LegacyChangeOutput, include bool) {
	if include {
		return
	}
	var withheld []LegacyChangeOutput
	for _, d := range changes {
		if d.GeneratedFile && d.Diff != "" {
			withheld = append(withheld, d)
		}
	}
	if len(withheld) == 0 {
		return
	}
	t := c.Table("Generated Files (patches not shown)", "Path", "Added", "Removed")
	for _, d := range withheld {
		added, removed := toolutil.DiffLineCounts(d.Diff)
		t.Row(toolutil.EscapeMdTableCell(d.NewPath), strconv.Itoa(added), strconv.Itoa(removed))
	}
	c.Note("GitLab marks these files generated, so their patches are left out here. Pass include_generated=true to show them.")
}

// FormatMergeRefMarkdown renders the merge ref's HEAD as the card of one
// object.
func FormatMergeRefMarkdown(out MergeRefOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Merge Ref of !%d", out.MergeRequestIID))
	c.Code("Commit", out.CommitID)
	c.Note("The source branch merges cleanly into the target: this commit is what the merge would produce.")
	c.End(
		toolutil.HintAction(actionCommitGet, "read the merge commit"),
		toolutil.HintAction(actionMRMerge, "merge the merge request"),
	)
	return b.String()
}

// FormatCodeReviewAnalyticsMarkdown renders a project's open merge requests
// with their review metrics as a Markdown table.
func FormatCodeReviewAnalyticsMarkdown(out CodeReviewAnalyticsOutput) string {
	if len(out.MergeRequests) == 0 {
		return toolutil.EmptyMessage("open merge requests with code review metrics")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Code Review Analytics", len(out.MergeRequests), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("MR", "Title", "Author", "Notes", "Approvals", "Review Hours", "Changes"))
	for _, mr := range out.MergeRequests {
		author := ""
		if mr.Author != nil {
			author = toolutil.MdUserLink(mr.Author.Username, mr.Author.WebURL)
		}
		review := "-"
		if mr.ReviewTime != nil {
			review = strconv.FormatInt(*mr.ReviewTime, 10)
		}
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink(fmt.Sprintf("!%d", mr.IID), mr.WebURL),
			toolutil.EscapeMdTableCell(mr.Title),
			author,
			strconv.FormatInt(mr.NotesCount, 10),
			strconv.Itoa(len(mr.ApprovedBy)),
			review,
			codeReviewDiffCell(mr.DiffStats),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionMRGet, "read one of these merge requests"),
	)
	return b.String()
}

// codeReviewDiffCell renders a change's size as +additions/-deletions, or a
// dash when GitLab sent no counts.
func codeReviewDiffCell(s *CodeReviewDiffStatsOutput) string {
	if s == nil || (s.Additions == nil && s.Deletions == nil) {
		return "-"
	}
	var additions, deletions int64
	if s.Additions != nil {
		additions = *s.Additions
	}
	if s.Deletions != nil {
		deletions = *s.Deletions
	}
	return fmt.Sprintf("+%d/-%d", additions, deletions)
}

func init() {
	toolutil.RegisterMarkdown(FormatBlockeesMarkdown)
	toolutil.RegisterMarkdown(FormatLegacyChangesMarkdown)
	toolutil.RegisterMarkdown(FormatMergeRefMarkdown)
	toolutil.RegisterMarkdown(FormatCodeReviewAnalyticsMarkdown)
	toolutil.RegisterMarkdownResult(formatMergeRequestNotFound)
	toolutil.RegisterMarkdown(FormatMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatApproveMarkdown)
	toolutil.RegisterMarkdown(FormatCommitsMarkdown)
	toolutil.RegisterMarkdown(FormatPipelinesMarkdown)
	toolutil.RegisterMarkdown(FormatRebaseMarkdown)
	toolutil.RegisterMarkdown(FormatParticipantsMarkdown)
	toolutil.RegisterMarkdown(FormatReviewersMarkdown)
	toolutil.RegisterMarkdown(FormatIssuesClosedMarkdown)
	toolutil.RegisterMarkdown(FormatTimeStatsMarkdown)
	toolutil.RegisterMarkdown(FormatRelatedIssuesMarkdown)
	toolutil.RegisterMarkdown(FormatCreateTodoMarkdown)
	toolutil.RegisterMarkdown(FormatDependencyMarkdown)
	toolutil.RegisterMarkdown(FormatDependenciesMarkdown)
	toolutil.RegisterMarkdown(FormatCreatePipelineMarkdown)
}
