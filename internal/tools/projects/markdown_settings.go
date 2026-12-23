// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projects

import (
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The actions the hints of the formatters below name.
const (
	actionApprovalSettingGet = "project.approval_setting_get"
	actionHookEventList      = "project.hook_event_list"
	actionHookEventResend    = "project.hook_event_resend"
)

// FormatApprovalSettingsMarkdown renders a project's approval settings: the
// fallback and one row per rule.
func FormatApprovalSettingsMarkdown(out ApprovalSettingsOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Approval Settings")
	c.Int("Fallback approvals required", out.FallbackApprovalsRequired)
	var groups []*ApprovalGroupOutput
	if len(out.Rules) == 0 {
		c.Note("The project has no approval rule.")
	} else {
		t := c.Table("Rules", "ID", "Name", "Type", "Approvals", "All Protected", "Users", "Groups")
		for _, r := range out.Rules {
			groups = append(groups, r.Groups...)
			t.Row(
				strconv.FormatInt(r.ID, 10),
				toolutil.EscapeMdTableCell(r.Name),
				toolutil.EscapeMdTableCell(r.RuleType),
				strconv.FormatInt(r.ApprovalsRequired, 10),
				toolutil.BoolEmoji(r.AppliesToAllProtectedBranches),
				toolutil.EscapeMdTableCell(strings.Join(userNames(r.Users), ", ")),
				toolutil.EscapeMdTableCell(strings.Join(groupNames(r.Groups), ", ")),
			)
		}
	}
	c.End(append([]string{
		toolutil.HintAction("project.approval_setting_rule_create", "add a rule"),
	}, approverGroupHints(groups)...)...)
	return b.String()
}

// FormatApprovalSettingRuleMarkdown renders one approval settings rule.
func FormatApprovalSettingRuleMarkdown(out ApprovalSettingRuleOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Approval Rule: "+out.Name)
	c.Int("ID", out.ID)
	c.Int("Approvals Required", out.ApprovalsRequired)
	c.Field("Rule Type", out.RuleType)
	c.Field("Report Type", out.ReportType)
	c.Bool("Applies to all protected branches", out.AppliesToAllProtectedBranches)
	c.Field("Users", strings.Join(userNames(out.Users), ", "))
	c.Field("Groups", strings.Join(groupNames(out.Groups), ", "))
	c.Field("Approvers", strings.Join(userNames(out.Approvers), ", "))
	c.Field("Scanners", strings.Join(out.Scanners, ", "))
	c.Field("Severity levels", strings.Join(out.SeverityLevels, ", "))
	c.End(append([]string{
		toolutil.HintAction(actionApprovalSettingGet, "read every rule of the project"),
	}, approverGroupHints(out.Groups)...)...)
	return b.String()
}

// FormatHookEventListMarkdown renders one page of a webhook's delivered
// events.
func FormatHookEventListMarkdown(out HookEventListOutput) string {
	if len(out.Events) == 0 {
		return toolutil.EmptyMessage("webhook events")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Webhook Events", len(out.Events), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Trigger", "Status", "Duration (s)", "Created"))
	for _, e := range out.Events {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(e.ID, 10),
			toolutil.EscapeMdTableCell(e.Trigger),
			toolutil.EscapeMdTableCell(e.ResponseStatus),
			strconv.FormatFloat(e.ExecutionDuration, 'f', 2, 64),
			toolutil.FormatTime(e.CreatedAt),
		))
	}
	toolutil.WriteHints(&b, toolutil.HintAction(actionHookEventResend, "deliver one of these events again"))
	return b.String()
}

// FormatHookEventResendMarkdown renders the status a resent event was
// answered with.
func FormatHookEventResendMarkdown(out HookEventResendOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Webhook Event "+strconv.FormatInt(out.HookEventID, 10)+" Resent")
	c.Int("Hook ID", out.HookID)
	c.Field("Response status", out.ResponseStatus)
	c.End(toolutil.HintAction(actionHookEventList, "read the new delivery among the hook's events"))
	return b.String()
}

// FormatLocationListMarkdown renders the groups a project can be shared with
// or transferred to.
func FormatLocationListMarkdown(out LocationListOutput) string {
	if len(out.Locations) == 0 {
		if out.emptyHint == "" {
			return toolutil.EmptyMessage("locations")
		}
		var b strings.Builder
		b.WriteString(toolutil.EmptyMessage("locations"))
		toolutil.WriteHints(&b, out.emptyHint)
		return b.String()
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Locations", len(out.Locations), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Full Path"))
	for _, l := range out.Locations {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(l.ID, 10),
			toolutil.MdTitleLink(l.FullName, l.WebURL),
			toolutil.EscapeMdTableCell(l.FullPath),
		))
	}
	toolutil.WriteHints(&b, toolutil.HintPreserveLinks)
	return b.String()
}

// FormatMemberImportMarkdown renders what a member import answered.
func FormatMemberImportMarkdown(out MemberImportOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Member Import")
	c.Field("Status", out.Status)
	c.Field("Message", out.Message)
	c.Count("Members considered", out.TotalMembersCount)
	if len(out.MemberErrors) > 0 {
		names := make([]string, 0, len(out.MemberErrors))
		for name := range out.MemberErrors {
			names = append(names, name)
		}
		slices.Sort(names)
		t := c.Table("Members not imported", "Username", "Reason")
		for _, name := range names {
			t.Row(toolutil.EscapeMdTableCell(name), toolutil.EscapeMdTableCell(out.MemberErrors[name]))
		}
	}
	c.End(toolutil.HintAction(actionProjectMembers, "list the project's members"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatApprovalSettingsMarkdown)
	toolutil.RegisterMarkdown(FormatApprovalSettingRuleMarkdown)
	toolutil.RegisterMarkdown(FormatHookEventListMarkdown)
	toolutil.RegisterMarkdown(FormatHookEventResendMarkdown)
	toolutil.RegisterMarkdown(FormatLocationListMarkdown)
	toolutil.RegisterMarkdown(FormatMemberImportMarkdown)
}
