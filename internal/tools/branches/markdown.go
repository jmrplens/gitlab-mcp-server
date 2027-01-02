// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package branches

import (
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs the hints name that the action specs do not already
// spell, the one form every surface resolves: the dynamic surface executes
// them, and the meta and individual surfaces resolve them to their own tool
// names.
const (
	actionBranchGet          = "branch.get"
	actionBranchCreate       = "branch.create"
	actionBranchDelete       = "branch.delete"
	actionCommitList         = "repository.commit_list"
	actionMergeRequestCreate = "merge_request.create"
)

type branchNotFoundOutput struct {
	Identifier string
}

func formatBranchNotFound(out branchNotFoundOutput) *mcp.CallToolResult {
	return toolutil.NotFoundResult(
		"Branch", out.Identifier,
		toolutil.HintAction("branch.list", "list the project's branches"),
		"Verify the branch name is spelled correctly (case-sensitive)",
	)
}

// FormatOutputMarkdown renders one branch as a card: its flags, what the
// caller may do with it, and the head commit as a nested object.
//
// The three permission flags GitLab sends on every branch — whether the caller
// can push, and whether developers may push or merge — used to be dropped, so
// a reader could not tell a branch they may write from one they may not.
func FormatOutputMarkdown(br Output) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Branch: "+br.Name)
	c.Bool("Protected", br.Protected)
	c.Bool("Default", br.Default)
	c.Bool("Merged", br.Merged)
	c.Bool("You Can Push", br.CanPush)
	c.Bool("Developers Can Push", br.DevelopersCanPush)
	c.Bool("Developers Can Merge", br.DevelopersCanMerge)
	if br.Commit != nil {
		commit := c.Sub("Commit")
		commit.Code("SHA", br.Commit.ID)
		commit.Field("Title", br.Commit.Title)
		commit.Field("Author", br.Commit.AuthorName)
		commit.Time("Committed", br.Commit.CommittedDate)
	}
	c.URL(br.WebURL)
	c.End(
		toolutil.HintAction(actionMergeRequestCreate, "open a merge request from this branch"),
		toolutil.HintAction(actionCommitList, "see recent commits on this branch"),
		toolutil.HintAction(actionBranchDelete, "remove the branch after merging"),
	)
	return b.String()
}

// FormatListMarkdown renders a page of branches as a Markdown table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Branches) == 0 {
		return toolutil.EmptyMessage("branches")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Branches", len(out.Branches), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Name", "Protected", "Default", "Merged"))
	for _, br := range out.Branches {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink(br.Name, br.WebURL),
			toolutil.BoolEmoji(br.Protected),
			toolutil.BoolEmoji(br.Default),
			toolutil.BoolEmoji(br.Merged),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, true,
		toolutil.HintAction(actionBranchGet, "see one branch in full"),
		toolutil.HintAction(actionBranchCreate, "create a new branch"),
		toolutil.HintAction(actionBranchProtect, "protect a branch"),
	)
	return b.String()
}

// accessLevelsSummary renders the access levels of a protected branch rule as
// the role names GitLab gives them ("Maintainers, Developers"), or none when
// the array is empty. The numbers alone, which this used to print, are a
// lookup table a reader does not have.
func accessLevelsSummary(levels []BranchAccessDescriptionOutput, none string) string {
	if len(levels) == 0 {
		return none
	}
	parts := make([]string, 0, len(levels))
	for _, l := range levels {
		parts = append(parts, accessLevelLabel(l))
	}
	return strings.Join(parts, ", ")
}

// accessLevelLabel names one access-level entry: the role the level stands
// for, and the principal the entry names when it grants one user, group,
// custom member role or deploy key rather than a role. A custom role is named
// by GitLab's name for it when the answer carried one. The label is escaped
// where it is written: the card's field and the listing's cell both escape it.
func accessLevelLabel(l BranchAccessDescriptionOutput) string {
	label := toolutil.AccessLevelDescription(gl.AccessLevelValue(l.AccessLevel))
	if l.UserID != 0 {
		return fmt.Sprintf("%s (User #%d)", label, l.UserID)
	}
	if l.GroupID != 0 {
		return fmt.Sprintf("%s (Group #%d)", label, l.GroupID)
	}
	if l.MemberRoleID != 0 && l.MemberRoleName != "" {
		return fmt.Sprintf("%s (Custom Role %s #%d)", label, l.MemberRoleName, l.MemberRoleID)
	}
	if l.MemberRoleID != 0 {
		return fmt.Sprintf("%s (Custom Role #%d)", label, l.MemberRoleID)
	}
	if l.DeployKeyID != 0 {
		return fmt.Sprintf("%s (Deploy Key #%d)", label, l.DeployKeyID)
	}
	return label
}

// FormatProtectedMarkdown renders one protected branch rule as a card. The
// answer to a write that found the rule to miss a part of what was asked, or
// that found it there already, says so ahead of the rule.
func FormatProtectedMarkdown(pb ProtectedOutput) string {
	var b strings.Builder
	c := toolutil.ProtectedRefCard(&b, "Protected Branch: "+pb.Name, pb.report)
	c.Int("ID", pb.ID)
	c.Field("Push Access Levels", accessLevelsSummary(pb.PushAccessLevels, toolutil.ProtectedRefNobody))
	c.Field("Merge Access Levels", accessLevelsSummary(pb.MergeAccessLevels, toolutil.ProtectedRefNobody))
	// Without an entry here every Maintainer may unprotect the branch.
	c.Field("Unprotect Access Levels", accessLevelsSummary(pb.UnprotectAccessLevels, "-"))
	c.Bool("Allow Force Push", pb.AllowForcePush)
	// Said only where it holds: a Community Edition sends no such key, and a
	// "no" here would state a setting its GitLab does not have.
	c.Flag("", "Code owner approval required", pb.CodeOwnerApprovalRequired)
	c.Flag("", "Inherited from the group, not set on the project", pb.Inherited)
	c.End(pb.report.Hints(
		toolutil.HintAction(actionBranchGetProtected, "check the entry this answer does not confirm, with a token that can read it"),
		toolutil.HintAction(actionBranchGetProtected, "fetch this protection again before updating it"),
		toolutil.HintAction(actionBranchUpdateProtected, "change protection settings"),
		toolutil.HintAction(actionBranchUnprotect, "remove branch protection"),
	)...)
	return b.String()
}

// formatProtectedResult is the result of one protected branch rule, marked as
// an error when the rule misses a part of what the call asked for.
func formatProtectedResult(pb ProtectedOutput) *mcp.CallToolResult {
	return toolutil.ProtectedRefResult(FormatProtectedMarkdown(pb), pb.report)
}

// FormatProtectedListMarkdown renders a page of protected branch rules as a
// Markdown table. The column of the code owner approval is there when a rule of
// the page requires it, for the reason the card gives.
func FormatProtectedListMarkdown(out ProtectedListOutput) string {
	if len(out.Branches) == 0 {
		return toolutil.EmptyMessage("protected branches")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Protected Branches", len(out.Branches), out.Pagination)
	columns := []string{"Name", "Push Levels", "Merge Levels", "Force Push"}
	codeOwners := slices.ContainsFunc(out.Branches, func(pb ProtectedOutput) bool { return pb.CodeOwnerApprovalRequired })
	if codeOwners {
		columns = append(columns, "Code Owner Approval")
	}
	b.WriteString(toolutil.MarkdownTableHeader(columns...))
	for _, pb := range out.Branches {
		cells := []string{
			toolutil.EscapeMdTableCell(pb.Name),
			toolutil.EscapeMdTableCell(accessLevelsSummary(pb.PushAccessLevels, toolutil.ProtectedRefNobody)),
			toolutil.EscapeMdTableCell(accessLevelsSummary(pb.MergeAccessLevels, toolutil.ProtectedRefNobody)),
			toolutil.BoolEmoji(pb.AllowForcePush),
		}
		if codeOwners {
			cells = append(cells, toolutil.BoolEmoji(pb.CodeOwnerApprovalRequired))
		}
		b.WriteString(toolutil.MarkdownTableRow(cells...))
	}
	// The table carries no link, so the instruction to preserve one is dropped.
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionBranchGetProtected, "see one rule in full before updating or unprotecting"),
		toolutil.HintAction(actionBranchProtect, "add branch protection"),
		toolutil.HintAction(actionBranchList, "list the branches these rules match"),
	)
	return b.String()
}

// FormatExistsMarkdown renders the answer to an existence check as a card:
// the branch, the project and whether GitLab found the branch, with the next
// step each answer leads to.
func FormatExistsMarkdown(out ExistsOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Branch: "+out.BranchName)
	c.Field("Project", out.ProjectID)
	c.Bool("Exists", out.Exists)
	if out.Exists {
		c.End(
			toolutil.HintAction(actionBranchGet, "read the branch with its head commit"),
			toolutil.HintAction(actionMergeRequestCreate, "open a merge request from this branch"),
		)
		return b.String()
	}
	c.Note("GitLab answers a project the token cannot see as not found too.")
	c.End(
		toolutil.HintAction(actionBranchCreate, "create the branch from a ref"),
		toolutil.HintAction(actionBranchList, "list the project's branches"),
	)
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatExistsMarkdown)
	toolutil.RegisterMarkdownResult(formatBranchNotFound)
	toolutil.RegisterMarkdown(FormatOutputMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdownResult(formatProtectedResult)
	toolutil.RegisterMarkdown(FormatProtectedListMarkdown)
}
