// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatViolationListMarkdown renders a page of compliance violations.
func FormatViolationListMarkdown(out ListViolationsOutput) string {
	if len(out.Violations) == 0 {
		return toolutil.EmptyMessage("compliance violations")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Compliance Violations", len(out.Violations), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("Violation", "Status", "Project", "Control", "Author", "Target", "Detected"))
	for _, violation := range out.Violations {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink(strconv.FormatInt(violation.ID, 10), violation.WebURL),
			toolutil.EscapeMdTableCell(violation.Status),
			toolutil.MdTitleLink(violation.Project.FullPath, violation.Project.WebURL),
			toolutil.EscapeMdTableCell(controlRefName(violation.Control)),
			toolutil.EscapeMdTableCell(violation.AuditEvent.AuthorUsername),
			toolutil.EscapeMdTableCell(strings.TrimSpace(violation.AuditEvent.TargetType+" "+violation.AuditEvent.TargetDetails)),
			toolutil.EscapeMdTableCell(toolutil.FormatTime(violation.CreatedAt)),
		))
	}
	toolutil.WriteGraphQLPagination(&b, out.Pagination, len(out.Violations))
	toolutil.WriteHints(&b,
		toolutil.HintPreserveLinks,
		toolutil.PartialPageHint(out.partial),
		cappedHint(true, out.Pagination, len(out.Violations)),
		toolutil.HintAction(actionViolationGet, "read what a violation changed, its issues and its notes"),
		toolutil.HintAction(actionViolationUpdate, "change the status of one"))
	return b.String()
}

// FormatViolationMarkdown renders one violation with its issues and a page of
// its notes.
func FormatViolationMarkdown(out GetViolationOutput) string {
	var b strings.Builder
	c := violationCard(&b, out.Violation)
	writeEvent(c, out.AuditEvent)
	writeIssues(c, out.LinkedIssues)
	c.Fence("Event Details", "json", out.AuditEvent.Details)
	if len(out.Notes) > 0 {
		notes := c.Section("Notes")
		for _, note := range out.Notes {
			notes.Text(noteLabel(note), note.Body)
		}
		toolutil.WriteGraphQLPagination(&b, out.NotesPagination, len(out.Notes))
	}
	c.End(
		linksHint(violationLinked(out.Violation, out.LinkedIssues)),
		toolutil.PartialPageHint(out.partial),
		moreIssuesHint(out.LinkedIssues),
		toolutil.HintAction(actionViolationUpdate, "change its status"),
		toolutil.HintAction(actionViolationIssueLink, "link an issue to it"),
	)
	return b.String()
}

// FormatViolationWriteMarkdown renders a violation after a write.
func FormatViolationWriteMarkdown(out ViolationWriteOutput) string {
	var b strings.Builder
	c := violationCard(&b, out.Violation)
	writeEvent(c, out.AuditEvent)
	writeWarnings(c, out.Warnings)
	writeIssues(c, out.LinkedIssues)
	c.End(
		linksHint(violationLinked(out.Violation, out.LinkedIssues)),
		moreIssuesHint(out.LinkedIssues),
		toolutil.HintAction(actionViolationGet, "read its notes and what it changed"),
		toolutil.HintAction(actionViolationUpdate, "change its status"),
	)
	return b.String()
}

// FormatStatusListMarkdown renders a page of the statuses of requirements.
func FormatStatusListMarkdown(out ListStatusesOutput) string {
	if len(out.Statuses) == 0 {
		return toolutil.EmptyMessage("compliance statuses")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Compliance Statuses", len(out.Statuses), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("Project", "Framework", "Requirement", "Passed", "Failed", "Pending", "Not applicable", "Updated"))
	for _, status := range out.Statuses {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink(status.Project.FullPath, status.Project.WebURL),
			toolutil.EscapeMdTableCell(named(status.Framework.Name, status.Framework.ID)),
			toolutil.EscapeMdTableCell(named(status.Requirement.Name, status.Requirement.ID)),
			strconv.FormatInt(status.Passed, 10),
			strconv.FormatInt(status.Failed, 10),
			strconv.FormatInt(status.Pending, 10),
			optional(status.NotApplicable),
			toolutil.EscapeMdTableCell(toolutil.FormatTime(status.UpdatedAt)),
		))
	}
	toolutil.WriteGraphQLPagination(&b, out.Pagination, len(out.Statuses))
	toolutil.WriteHints(&b,
		toolutil.HintPreserveLinks,
		toolutil.PartialPageHint(out.partial),
		cappedHint(out.capped, out.Pagination, len(out.Statuses)),
		toolutil.HintAction(actionControlStatusList, "see which control of a requirement fails in a project"),
		toolutil.HintAction(actionFrameworkGet, "read what a framework requires"))
	return b.String()
}

// FormatControlStatusListMarkdown renders a page of the statuses of controls.
func FormatControlStatusListMarkdown(out ListControlStatusesOutput) string {
	if len(out.Statuses) == 0 {
		return toolutil.EmptyMessage("compliance control statuses")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Compliance Control Statuses", len(out.Statuses), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("Control", "Status", "Type", "Requirement", "Framework", "Updated"))
	for _, status := range out.Statuses {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(controlRefName(status.Control)),
			toolutil.EscapeMdTableCell(status.Status),
			toolutil.EscapeMdTableCell(status.Control.ControlType),
			toolutil.EscapeMdTableCell(requirementName(status.Control)),
			toolutil.EscapeMdTableCell(frameworkName(status.Control)),
			toolutil.EscapeMdTableCell(toolutil.FormatTime(status.UpdatedAt)),
		))
	}
	toolutil.WriteGraphQLPagination(&b, out.Pagination, len(out.Statuses))
	toolutil.WriteHints(&b,
		toolutil.PartialPageHint(out.partial),
		toolutil.HintAction(actionControlLibrary, "read what a predefined control looks at"),
		toolutil.HintAction(actionFrameworkGet, "read the requirement a control is part of"))
	return b.String()
}

// FormatCoverageMarkdown renders the compliance overview of a group.
func FormatCoverageMarkdown(out GetCoverageOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Compliance Coverage")
	c.Int("Active projects", out.ActiveProjects)
	c.Int("Projects with a framework", out.CoveredProjects)
	if out.Requirements != nil || out.Controls != nil {
		table := c.Table("States", "Of", "Passed", "Failed", "Pending", "Not applicable")
		writeCounts(table, "Requirements", out.Requirements)
		writeCounts(table, "Controls", out.Controls)
	}
	if len(out.Frameworks) > 0 {
		table := c.Table("Frameworks", "ID", "Framework", "Projects")
		for _, framework := range out.Frameworks {
			table.Row(strconv.FormatInt(framework.ID, 10), toolutil.EscapeMdTableCell(framework.Name), strconv.FormatInt(framework.CoveredProjects, 10))
		}
	}
	if len(out.NeedingAttention) > 0 {
		table := c.Table("Needing Attention", "ID", "Framework", "Projects", "Requirements", "Requirements without controls")
		for _, framework := range out.NeedingAttention {
			names := make([]string, 0, len(framework.RequirementsWithoutControls))
			for _, requirement := range framework.RequirementsWithoutControls {
				names = append(names, named(requirement.Name, requirement.ID))
			}
			table.Row(strconv.FormatInt(framework.ID, 10), toolutil.EscapeMdTableCell(framework.Name),
				strconv.FormatInt(framework.ProjectsCount, 10), strconv.FormatInt(framework.RequirementsCount, 10),
				toolutil.EscapeMdTableCell(strings.Join(names, ", ")))
		}
	}
	more := ""
	if out.MoreFrameworks || out.MoreNeedingAttention {
		more = "GitLab answers the first 100 frameworks of each table and there are more, so do not read a table as all of them"
	}
	c.End(
		toolutil.PartialPageHint(out.partial),
		more,
		toolutil.HintAction(actionStatusList, "see which projects fail which requirement"),
		toolutil.HintAction(actionFrameworkUpdate, "give a framework to projects"),
	)
	return b.String()
}

// violationCard starts the card of a violation with its own fields.
func violationCard(b *strings.Builder, violation Violation) *toolutil.Card {
	c := toolutil.NewCard(b, "Compliance Violation "+strconv.FormatInt(violation.ID, 10))
	c.Field("Status", violation.Status)
	c.Link("Project", violation.Project.FullPath, violation.Project.WebURL)
	c.Int("Project ID", violation.Project.ID)
	c.Field("Control", named(controlRefName(violation.Control), violation.Control.ID))
	c.Field("Requirement", requirementName(violation.Control))
	c.Field("Framework", frameworkName(violation.Control))
	c.Time("Detected", violation.CreatedAt)
	c.URL(violation.WebURL)
	return c
}

// writeEvent writes the audit event of a violation. Its details are a block of
// their own, which only the read of one violation has.
func writeEvent(c *toolutil.Card, event ViolationEvent) {
	sub := c.Sub("Audit event")
	sub.Code("Type", event.Name)
	sub.Code("ID", event.GID)
	sub.Field("Author", event.AuthorUsername)
	sub.Field("Target", strings.TrimSpace(event.TargetType+" "+event.TargetDetails))
	sub.Code("Target ID", event.TargetID)
	sub.Field("Recorded in", strings.TrimSpace(event.EntityType+" "+event.EntityPath))
	sub.Code("Recorded in ID", event.EntityID)
	sub.Code("IP address", event.IPAddress)
	sub.Time("Created", event.CreatedAt)
}

// writeIssues writes the issues of a violation.
func writeIssues(c *toolutil.Card, linked LinkedIssues) {
	if len(linked.Issues) == 0 {
		return
	}
	table := c.Table("Linked Issues", "Issue", "Title", "State")
	for _, issue := range linked.Issues {
		table.Row(toolutil.MdTitleLink(issue.Reference, issue.WebURL), toolutil.EscapeMdTableCell(issue.Title), toolutil.EscapeMdTableCell(issue.State))
	}
}

// writeCounts writes the counts GitLab answered of requirements or controls.
func writeCounts(table *toolutil.CardTable, of string, counts *CoverageCounts) {
	if counts == nil {
		return
	}
	table.Row(toolutil.EscapeMdTableCell(of), strconv.FormatInt(counts.Passed, 10), strconv.FormatInt(counts.Failed, 10), strconv.FormatInt(counts.Pending, 10), optional(counts.NotApplicable))
}

// violationLinked says whether the card of a violation has a link.
func violationLinked(violation Violation, linked LinkedIssues) bool {
	return violation.WebURL != "" || violation.Project.WebURL != "" || len(linked.Issues) > 0
}

// moreIssuesHint says that the issues shown are not all of them.
func moreIssuesHint(linked LinkedIssues) string {
	if !linked.MoreIssues {
		return ""
	}
	return "GitLab answers the first 100 issues of a violation and this one has more, so do not read the table as all of them"
}

// noteLabel says who wrote a note and when, and whether it is internal or its
// thread is resolved.
func noteLabel(note ViolationNote) string {
	author := "Unknown author"
	if note.AuthorUsername != "" {
		author = "@" + note.AuthorUsername
	}
	if note.System {
		author = "Change by " + author
	}
	label := author + ", " + toolutil.FormatTime(note.CreatedAt)
	if note.Internal {
		label += ", internal"
	}
	if note.Resolved {
		label += ", resolved"
	}
	return label
}

// controlRefName names a control by the name an external one was given, or by
// the predefined one it is.
func controlRefName(control ControlRef) string {
	return controlName(Control{Name: control.Name, ExternalControlName: control.ExternalControlName})
}

// requirementName names the requirement of a control, if GitLab answered it.
func requirementName(control ControlRef) string {
	if control.Requirement == nil {
		return ""
	}
	return named(control.Requirement.Name, control.Requirement.ID)
}

// frameworkName names the framework of a control, if GitLab answered it.
func frameworkName(control ControlRef) string {
	if control.Framework == nil {
		return ""
	}
	return named(control.Framework.Name, control.Framework.ID)
}

// named writes a name with the ID an action takes.
func named(name string, id int64) string {
	return name + " (" + strconv.FormatInt(id, 10) + ")"
}

// optional writes a count a release may lack, and nothing for one it does.
func optional(count *int64) string {
	if count == nil {
		return ""
	}
	return strconv.FormatInt(*count, 10)
}
