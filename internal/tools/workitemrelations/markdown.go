// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemrelations

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The actions the next steps of every list name, which take a namespace's
// full path or a project's whatever the scope the list was read at.
const (
	actionWorkItemGet   = "issue.work_item_get"
	actionMergeRequest  = "merge_request.get"
	actionTodoMarkDone  = "user.todo_mark_done"
	actionFeatureFlag   = "feature_flags.feature_flag_get"
	actionBranchGet     = "branch.get"
	hintReadTheWorkItem = "read the work item itself, given its namespace's full path and its work_item_iid"
)

// userCell names a user by username, or nothing when GitLab sent none.
func userCell(u *UserOutput) string {
	if u == nil {
		return ""
	}
	return toolutil.EscapeMdTableCell(u.Username)
}

// FormatAwardEmojiListMarkdown renders a page of a work item's emoji
// reactions as a Markdown table.
func FormatAwardEmojiListMarkdown(out AwardEmojiListOutput) string {
	if len(out.AwardEmoji) == 0 {
		return toolutil.EmptyMessage("emoji reactions")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Work Item Emoji Reactions", len(out.AwardEmoji), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Emoji", "User", "Awarded"))
	for _, a := range out.AwardEmoji {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(a.ID, 10),
			toolutil.EscapeMdTableCell(":"+a.Name+":"),
			userCell(a.User),
			toolutil.EscapeMdTableCell(toolutil.FormatTime(a.CreatedAt)),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false, toolutil.HintAction(actionWorkItemGet, hintReadTheWorkItem))
	return b.String()
}

// mergeRequestCell links a merge request by its reference within its
// project, with its title.
func mergeRequestCell(mr *MergeRequestOutput) string {
	if mr == nil {
		return ""
	}
	return toolutil.MdTitleLink("!"+strconv.FormatInt(mr.IID, 10)+" "+mr.Title, mr.WebURL)
}

// FormatClosingMergeRequestListMarkdown renders a page of the merge requests
// that close a work item as a Markdown table.
func FormatClosingMergeRequestListMarkdown(out ClosingMergeRequestListOutput) string {
	if len(out.ClosingMergeRequests) == 0 {
		return toolutil.EmptyMessage("merge requests that close this work item")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Merge Requests Closing the Work Item", len(out.ClosingMergeRequests), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Merge Request", "Project", "State", "From Description"))
	for _, c := range out.ClosingMergeRequests {
		state, project := "", ""
		if c.MergeRequest != nil {
			state = toolutil.EscapeMdTableCell(c.MergeRequest.State)
			project = strconv.FormatInt(c.MergeRequest.ProjectID, 10)
		}
		b.WriteString(toolutil.MarkdownTableRow(
			mergeRequestCell(c.MergeRequest),
			project,
			state,
			toolutil.BoolEmoji(c.FromMRDescription),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionMergeRequest, "read one merge request in full, given its project and merge_request_iid"))
	return b.String()
}

// FormatRelatedMergeRequestListMarkdown renders a page of the merge requests
// that mention a work item as a Markdown table.
func FormatRelatedMergeRequestListMarkdown(out RelatedMergeRequestListOutput) string {
	if len(out.MergeRequests) == 0 {
		return toolutil.EmptyMessage("merge requests related to this work item")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Merge Requests Related to the Work Item", len(out.MergeRequests), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Merge Request", "Project", "State", "Author", "Source Branch"))
	for i := range out.MergeRequests {
		mr := &out.MergeRequests[i]
		b.WriteString(toolutil.MarkdownTableRow(
			mergeRequestCell(mr),
			strconv.FormatInt(mr.ProjectID, 10),
			toolutil.EscapeMdTableCell(mr.State),
			userCell(mr.Author),
			toolutil.EscapeMdTableCell(mr.SourceBranch),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionMergeRequest, "read one merge request in full, given its project and merge_request_iid"))
	return b.String()
}

// FormatTodoListMarkdown renders a page of the caller's to-do items on a
// work item as a Markdown table.
func FormatTodoListMarkdown(out TodoListOutput) string {
	if len(out.Todos) == 0 {
		return toolutil.EmptyMessage("to-do items on this work item")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Your To-Do Items on the Work Item", len(out.Todos), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Action", "State", "Author", "Target", "Created"))
	for _, t := range out.Todos {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(t.ID, 10),
			toolutil.EscapeMdTableCell(t.ActionName),
			toolutil.EscapeMdTableCell(t.State),
			userCell(t.Author),
			toolutil.MdTitleLink(t.TargetType, t.TargetURL),
			toolutil.EscapeMdTableCell(toolutil.FormatTime(t.CreatedAt)),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionTodoMarkDone, "mark one of these to-do items done, given its id"))
	return b.String()
}

// FormatEmailParticipantListMarkdown renders a page of a work item's email
// participants as a Markdown table.
func FormatEmailParticipantListMarkdown(out EmailParticipantListOutput) string {
	if len(out.EmailParticipants) == 0 {
		return toolutil.EmptyMessage("email participants")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Work Item Email Participants", len(out.EmailParticipants), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Email", "Added"))
	for _, p := range out.EmailParticipants {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(p.ID, 10),
			toolutil.EscapeMdTableCell(p.Email),
			toolutil.EscapeMdTableCell(toolutil.FormatTime(p.CreatedAt)),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false, toolutil.HintAction(actionWorkItemGet, hintReadTheWorkItem))
	return b.String()
}

// FormatFeatureFlagListMarkdown renders a page of the feature flags linked
// to a work item as a Markdown table.
func FormatFeatureFlagListMarkdown(out FeatureFlagListOutput) string {
	if len(out.FeatureFlags) == 0 {
		return toolutil.EmptyMessage("feature flags linked to this work item")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Feature Flags Linked to the Work Item", len(out.FeatureFlags), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Active", "Reference"))
	for _, f := range out.FeatureFlags {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(f.ID, 10),
			toolutil.EscapeMdTableCell(f.Name),
			toolutil.BoolEmoji(f.Active),
			toolutil.EscapeMdTableCell(f.Reference),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionFeatureFlag, "read one feature flag, given its project and name"))
	return b.String()
}

// FormatLinkedItemListMarkdown renders a page of the items linked to a work
// item as a Markdown table.
func FormatLinkedItemListMarkdown(out LinkedItemListOutput) string {
	if len(out.LinkedItems) == 0 {
		return toolutil.EmptyMessage("linked items")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Items Linked to the Work Item", len(out.LinkedItems), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("IID", "Title", "Link Type", "State", "Reference"))
	for _, item := range out.LinkedItems {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(item.IID, 10),
			toolutil.MdTitleLink(item.Title, item.WebURL),
			toolutil.EscapeMdTableCell(item.LinkType),
			toolutil.EscapeMdTableCell(item.State),
			toolutil.EscapeMdTableCell(item.Reference),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionWorkItemGet, "read one linked item in full, given its namespace's full path and its iid"))
	return b.String()
}

// FormatLinkedResourceListMarkdown renders a page of the resources linked to
// a work item as a Markdown list of their addresses.
func FormatLinkedResourceListMarkdown(out LinkedResourceListOutput) string {
	if len(out.LinkedResources) == 0 {
		return toolutil.EmptyMessage("linked resources")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Resources Linked to the Work Item", len(out.LinkedResources), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("URL"))
	for _, r := range out.LinkedResources {
		b.WriteString(toolutil.MarkdownTableRow(toolutil.MdAutolink(r.URL)))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true, toolutil.HintAction(actionWorkItemGet, hintReadTheWorkItem))
	return b.String()
}

// FormatRelatedBranchListMarkdown renders a page of the branches named after
// a work item as a Markdown table.
func FormatRelatedBranchListMarkdown(out RelatedBranchListOutput) string {
	if len(out.Branches) == 0 {
		return toolutil.EmptyMessage("branches related to this work item")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Branches Related to the Work Item", len(out.Branches), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Branch", "Pipeline", "Compare"))
	for _, branch := range out.Branches {
		pipeline := ""
		if branch.PipelineStatus != nil {
			pipeline = toolutil.EscapeMdTableCell(branch.PipelineStatus.Text)
		}
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(branch.Name),
			pipeline,
			toolutil.EscapeMdTableCell(branch.ComparePath),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionBranchGet, "read one branch, given its project and name"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatAwardEmojiListMarkdown)
	toolutil.RegisterMarkdown(FormatClosingMergeRequestListMarkdown)
	toolutil.RegisterMarkdown(FormatRelatedMergeRequestListMarkdown)
	toolutil.RegisterMarkdown(FormatTodoListMarkdown)
	toolutil.RegisterMarkdown(FormatEmailParticipantListMarkdown)
	toolutil.RegisterMarkdown(FormatFeatureFlagListMarkdown)
	toolutil.RegisterMarkdown(FormatLinkedItemListMarkdown)
	toolutil.RegisterMarkdown(FormatLinkedResourceListMarkdown)
	toolutil.RegisterMarkdown(FormatRelatedBranchListMarkdown)
}
