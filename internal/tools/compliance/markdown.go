// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// frameworkHeading opens the card of one framework, before its name.
const frameworkHeading = "Compliance Framework: "

// FormatFrameworkListMarkdown renders a page of compliance frameworks.
func FormatFrameworkListMarkdown(out ListFrameworksOutput) string {
	if len(out.Frameworks) == 0 {
		return toolutil.EmptyMessage("compliance frameworks")
	}
	heading := toolutil.PaginationOutput{HasMore: out.Pagination.HasNextPage}
	total := ""
	if out.TotalCount != nil {
		heading.TotalItems = *out.TotalCount
	} else if out.Pagination.HasNextPage || out.Pagination.HasPreviousPage {
		total = "GitLab counts the frameworks from release 18.6, so how many match in all is unknown until every page is read"
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Compliance Frameworks", len(out.Frameworks), heading)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Default", "Description", "Updated"))
	for _, framework := range out.Frameworks {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(framework.ID, 10),
			toolutil.EscapeMdTableCell(framework.Name),
			toolutil.BoolEmoji(framework.Default),
			toolutil.EscapeMdTableCell(framework.Description),
			toolutil.EscapeMdTableCell(toolutil.FormatTime(framework.UpdatedAt)),
		))
	}
	toolutil.WriteGraphQLPagination(&b, out.Pagination, len(out.Frameworks))
	toolutil.WriteHints(&b,
		toolutil.PartialPageHint(out.partial),
		total,
		toolutil.HintAction(actionFrameworkGet, "read what a framework is made of and which projects carry it"),
		toolutil.HintAction(actionProjectFrameworkSet, "choose the frameworks of a project"))
	return b.String()
}

// FormatFrameworkMarkdown renders one framework with what it is made of.
func FormatFrameworkMarkdown(out GetFrameworkOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, frameworkHeading+out.Name)
	writeFramework(c, out.Framework)
	c.Int("Projects", out.ProjectsCount)
	if out.SecurityPoliciesUnknown {
		c.Field("Security policies", "unknown before GitLab 19.0")
	}
	writeRequirements(c, out.Requirements)
	if len(out.SecurityPolicies) > 0 {
		table := c.Table("Security Policies", "Name", "Type", "Source", "Inherited", "Active projects")
		for _, policy := range out.SecurityPolicies {
			active := ""
			if policy.HasActiveProjects != nil {
				active = toolutil.BoolEmoji(*policy.HasActiveProjects)
			}
			table.Row(toolutil.EscapeMdTableCell(policy.Name), toolutil.EscapeMdTableCell(policy.Type),
				toolutil.EscapeMdTableCell(policy.Source), toolutil.BoolEmoji(policy.Inherited), active)
		}
	}
	if len(out.Projects) > 0 {
		table := c.Table("Projects", "ID", "Project")
		for _, project := range out.Projects {
			table.Row(strconv.FormatInt(project.ID, 10), toolutil.MdTitleLink(project.FullPath, project.WebURL))
		}
		toolutil.WriteGraphQLPagination(&b, out.ProjectsPagination, len(out.Projects))
	}
	more := ""
	if out.MoreSecurityPolicies {
		more = "GitLab answers the first 20 security policies of a framework and this one has more, so do not read the table as all of them"
	}
	c.End(
		linksHint(len(out.Projects) > 0),
		toolutil.PartialPageHint(out.partial),
		more,
		toolutil.HintAction(actionFrameworkUpdate, "change the framework or the projects that carry it"),
		toolutil.HintAction(actionFrameworkDelete, "delete it"),
	)
	return b.String()
}

// FormatFrameworkWriteMarkdown renders a framework after a write.
func FormatFrameworkWriteMarkdown(out FrameworkWriteOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, frameworkHeading+out.Name)
	writeFramework(c, out.Framework)
	writeWarnings(c, out.Warnings)
	c.End(
		toolutil.HintAction(actionFrameworkGet, "read what the framework is made of and which projects carry it"),
		toolutil.HintAction(actionFrameworkUpdate, "change it"),
	)
	return b.String()
}

// FormatFrameworkFromTemplateMarkdown renders a framework made from a
// template.
func FormatFrameworkFromTemplateMarkdown(out CreateFromTemplateOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, frameworkHeading+out.Name)
	writeFramework(c, out.Framework)
	writeWarnings(c, out.Warnings)
	writeRequirements(c, out.Requirements)
	c.End(
		toolutil.HintAction(actionProjectFrameworkSet, "give the framework to a project"),
		toolutil.HintAction(actionFrameworkUpdate, "change it or give it to several projects"),
	)
	return b.String()
}

// FormatProjectFrameworksMarkdown renders the frameworks of a project after a
// write.
func FormatProjectFrameworksMarkdown(out SetProjectFrameworksOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Compliance Frameworks of "+out.Project.FullPath)
	c.Int("Project ID", out.Project.ID)
	c.Link("Project", out.Project.Name, out.Project.WebURL)
	names := make([]string, 0, len(out.Frameworks))
	for _, framework := range out.Frameworks {
		names = append(names, framework.Name+" ("+strconv.FormatInt(framework.ID, 10)+")")
	}
	c.FieldOr("Frameworks", strings.Join(names, ", "), "none")
	writeWarnings(c, out.Warnings)
	c.End(
		linksHint(out.Project.WebURL != ""),
		toolutil.HintAction(actionFrameworkGet, "read what a framework requires"),
	)
	return b.String()
}

// FormatTemplateListMarkdown renders the framework templates, or one of them
// with what it creates.
func FormatTemplateListMarkdown(out ListTemplatesOutput) string {
	if len(out.Templates) == 0 {
		return toolutil.EmptyMessage("compliance framework templates")
	}
	create := toolutil.HintAction(actionFrameworkFromTemplate, "create a framework from a template")
	var b strings.Builder
	if len(out.Templates) == 1 {
		writeTemplate(&b, out.Templates[0], create)
		return b.String()
	}
	toolutil.WriteListHeading(&b, "Compliance Framework Templates", len(out.Templates), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Version", "Description"))
	for _, template := range out.Templates {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdCodeSpanCell(template.ID),
			toolutil.EscapeMdTableCell(template.Name),
			strconv.FormatInt(template.Version, 10),
			toolutil.EscapeMdTableCell(template.Description),
		))
	}
	toolutil.WriteHints(&b, toolutil.HintAction(actionTemplateList, "read what one template requires, with its template_id"), create)
	return b.String()
}

// writeTemplate renders one template as a card.
func writeTemplate(b *strings.Builder, template Template, hint string) {
	c := toolutil.NewCard(b, "Compliance Framework Template: "+template.Name)
	c.Code("ID", template.ID)
	c.Int("Version", template.Version)
	c.Text("Description", template.Description)
	c.Code("Color", template.Color)
	if len(template.Requirements) > 0 {
		table := c.Table("Requirements", "Requirement", "Description", "Controls")
		for _, requirement := range template.Requirements {
			names := make([]string, 0, len(requirement.Controls))
			for _, control := range requirement.Controls {
				names = append(names, control.Name)
			}
			table.Row(toolutil.EscapeMdTableCell(requirement.Name), toolutil.EscapeMdTableCell(requirement.Description),
				toolutil.EscapeMdTableCell(strings.Join(names, ", ")))
		}
	}
	c.End(hint)
}

// FormatRequirementWriteMarkdown renders a requirement after a write.
func FormatRequirementWriteMarkdown(out RequirementWriteOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Compliance Requirement: "+out.Name)
	c.Int("ID", out.ID)
	c.Text("Description", out.Description)
	writeWarnings(c, out.Warnings)
	if len(out.Controls) > 0 {
		table := c.Table("Controls", "ID", "Control", "Type", "Checks", "Pinged")
		for _, control := range out.Controls {
			checks, pinged := control.Expression, ""
			if control.ControlType == controlExternal {
				checks, pinged = control.ExternalURL, toolutil.BoolEmoji(control.PingEnabled)
			}
			table.Row(strconv.FormatInt(control.ID, 10), toolutil.EscapeMdTableCell(controlName(control)),
				toolutil.EscapeMdTableCell(control.ControlType), toolutil.MdCodeSpanCell(checks), pinged)
		}
	}
	c.End(
		toolutil.HintAction(actionControlCreate, "add a control and keep the ones it has"),
		toolutil.HintAction(actionRequirementUpdate, "change the requirement or replace its controls"),
	)
	return b.String()
}

// FormatControlWriteMarkdown renders a control after a write.
func FormatControlWriteMarkdown(out ControlWriteOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Compliance Control: "+controlName(out.Control))
	c.Int("ID", out.ID)
	c.Code("Name", out.Name)
	c.Field("Type", out.ControlType)
	c.Code("Expression", out.Expression)
	if out.ControlType == controlExternal {
		c.Code("Address", out.ExternalURL)
		c.Bool("Pinged", out.PingEnabled)
	}
	writeWarnings(c, out.Warnings)
	c.End(
		toolutil.HintAction(actionControlUpdate, "change the control"),
		toolutil.HintAction(actionControlDelete, "delete it"),
	)
	return b.String()
}

// FormatControlLibraryMarkdown renders the checks GitLab can run.
func FormatControlLibraryMarkdown(out ControlLibraryOutput) string {
	if len(out.Controls) == 0 {
		return toolutil.EmptyMessage("compliance controls")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Compliance Control Library", len(out.Controls), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Checks", "Expression"))
	for _, control := range out.Controls {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdCodeSpanCell(control.ID),
			toolutil.EscapeMdTableCell(control.Name),
			toolutil.MdCodeSpanCell(control.Expression),
		))
	}
	toolutil.WriteHints(&b,
		toolutil.HintAction(actionControlCreate, "add a check to a requirement, with its ID as the name"),
		toolutil.HintAction(actionRequirementCreate, "create a requirement with its controls"))
	return b.String()
}

// linksHint asks for the links of a card to be kept, on one that has any.
func linksHint(linked bool) string {
	if !linked {
		return ""
	}
	return toolutil.HintPreserveLinks
}

// writeFramework writes the fields of a framework.
func writeFramework(c *toolutil.Card, framework Framework) {
	c.Int("ID", framework.ID)
	c.Text("Description", framework.Description)
	c.Code("Color", framework.Color)
	c.Bool("Default", framework.Default)
	c.Time("Updated", framework.UpdatedAt)
	c.Code("Page", framework.EditPath)
}

// writeWarnings writes what a write left undone, each on its own line.
func writeWarnings(c *toolutil.Card, warnings []string) {
	for _, warning := range warnings {
		c.Field("Warning", warning)
	}
}

// writeRequirements writes the requirements of a framework with their
// controls.
func writeRequirements(c *toolutil.Card, requirements []FrameworkRequirement) {
	if len(requirements) == 0 {
		return
	}
	table := c.Table("Requirements", "ID", "Requirement", "Description", "Controls")
	for _, requirement := range requirements {
		names := make([]string, 0, len(requirement.Controls))
		for _, control := range requirement.Controls {
			names = append(names, controlLabel(control))
		}
		table.Row(strconv.FormatInt(requirement.ID, 10), toolutil.EscapeMdTableCell(requirement.Name),
			toolutil.EscapeMdTableCell(requirement.Description), toolutil.EscapeMdTableCell(strings.Join(names, ", ")))
	}
}

// controlName names a control by the name an external one was given, or by the
// predefined one it is.
func controlName(control Control) string {
	if control.ExternalControlName != "" {
		return control.ExternalControlName
	}
	return control.Name
}

// controlLabel names a control with its ID.
func controlLabel(control Control) string {
	return controlName(control) + " (" + strconv.FormatInt(control.ID, 10) + ")"
}

func init() {
	toolutil.RegisterMarkdown(FormatFrameworkListMarkdown)
	toolutil.RegisterMarkdown(FormatFrameworkMarkdown)
	toolutil.RegisterMarkdown(FormatFrameworkWriteMarkdown)
	toolutil.RegisterMarkdown(FormatFrameworkFromTemplateMarkdown)
	toolutil.RegisterMarkdown(FormatProjectFrameworksMarkdown)
	toolutil.RegisterMarkdown(FormatTemplateListMarkdown)
	toolutil.RegisterMarkdown(FormatRequirementWriteMarkdown)
	toolutil.RegisterMarkdown(FormatControlWriteMarkdown)
	toolutil.RegisterMarkdown(FormatControlLibraryMarkdown)
	toolutil.RegisterMarkdown(FormatViolationListMarkdown)
	toolutil.RegisterMarkdown(FormatViolationMarkdown)
	toolutil.RegisterMarkdown(FormatViolationWriteMarkdown)
	toolutil.RegisterMarkdown(FormatStatusListMarkdown)
	toolutil.RegisterMarkdown(FormatControlStatusListMarkdown)
	toolutil.RegisterMarkdown(FormatCoverageMarkdown)
}
