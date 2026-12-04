// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupapprovalrules

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// approverNames joins the usernames of a rule's users and the full paths of
// its groups, the approvers a reader recognizes.
func approverNames(rule Output) string {
	names := make([]string, 0, len(rule.Users)+len(rule.Groups))
	for _, u := range rule.Users {
		names = append(names, u.Username)
	}
	for _, g := range rule.Groups {
		name := g.FullPath
		if name == "" {
			name = g.Name
		}
		names = append(names, name)
	}
	return strings.Join(names, ", ")
}

// FormatOutputMarkdown renders one group approval rule as a card. The rule's
// name and its approvers' names are typed by people, so they are escaped.
func FormatOutputMarkdown(out Output) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Group Approval Rule: "+toolutil.EscapeMdHeading(out.Name))
	c.Int("ID", out.ID)
	c.Field("Type", out.RuleType)
	c.Field("Report Type", out.ReportType)
	c.Int("Approvals Required", out.ApprovalsRequired)
	c.Field("Approvers", approverNames(out))
	c.Bool("Contains Hidden Groups", out.ContainsHiddenGroups)
	c.Bool("Applies To All Protected Branches", out.AppliesToAllProtectedBranches)
	c.End(
		toolutil.HintAction(actionUpdate, "change this rule, given its ID as approval_rule_id"),
		toolutil.HintAction(actionList, "see the group's other approval rules"),
	)
	return b.String()
}

// FormatListMarkdown renders a page of a group's approval rules as a table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Rules) == 0 {
		return toolutil.EmptyMessage("group approval rules")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Group Approval Rules", len(out.Rules), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Type", "Approvals Required", "Approvers"))
	for _, rule := range out.Rules {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(rule.ID, 10),
			toolutil.EscapeMdTableCell(rule.Name),
			toolutil.EscapeMdTableCell(rule.RuleType),
			strconv.FormatInt(rule.ApprovalsRequired, 10),
			toolutil.EscapeMdTableCell(approverNames(rule)),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionUpdate, "change a rule, given its ID as approval_rule_id"),
		toolutil.HintAction(actionCreate, "add another approval rule to the group"),
	)
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatOutputMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
}
