// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securityfindings

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatListMarkdown renders a page of pipeline security findings as a
// Markdown table: a collection of objects that share columns. The severity is
// the badge every security domain here shares, so a finding and the
// vulnerability it becomes read the same way.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Findings) == 0 {
		return toolutil.EmptyMessage("security findings")
	}
	var b strings.Builder
	// A cursor-paginated connection sends no total, so the heading counts what
	// is shown and says whether more follows, which is all the response knows.
	toolutil.WriteListHeading(&b, "Security Report Findings", len(out.Findings),
		toolutil.PaginationOutput{HasMore: out.Pagination.HasNextPage})
	b.WriteString(toolutil.MarkdownTableHeader("Severity", "Title", "Report Type", "Scanner", "Location", "State"))
	for _, f := range out.Findings {
		scanner := ""
		if f.Scanner != nil {
			scanner = f.Scanner.Name
		}
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.SeverityBadge(f.Severity),
			toolutil.EscapeMdTableCell(f.Title),
			toolutil.EscapeMdTableCell(f.ReportType),
			toolutil.EscapeMdTableCell(scanner),
			toolutil.EscapeMdTableCell(formatLocation(f.Location)),
			toolutil.EscapeMdTableCell(f.State),
		))
	}
	linked := writeIncluded(&b, out.Findings)
	toolutil.WriteGraphQLPagination(&b, out.Pagination, len(out.Findings))
	// The table carries no link, so the footer asks for links to be kept only
	// when what the call asked to include brought one.
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, linked,
		toolutil.HintPreserveLinks,
		toolutil.PartialPageHint(out.partial),
		toolutil.HintAction(actionVulnList, "read the project's vulnerabilities, which is what a confirmed finding becomes"),
		toolutil.HintAction(actionVulnPipelineSummary, "see how many findings each scanner reported in this pipeline"),
	)
	return b.String()
}

// writeIncluded writes what the call asked to include, which the table has no
// columns for: a section for each finding GitLab answered any of it for,
// naming the finding by its title and by the UUID its record carries. It
// reports whether any of it is a link.
func writeIncluded(b *strings.Builder, findings []FindingItem) (linked bool) {
	page := toolutil.NewCard(b, "")
	for _, f := range findings {
		v := f.OptionalItem
		if reflect.ValueOf(v).IsZero() {
			continue
		}
		linked = linked || v.linked()
		section := page.Section("Finding: " + f.Title)
		section.Code("UUID", f.UUID)
		section.BoolPtr("Unverified", v.Unverified)
		section.Field("Validity", v.ValidityDisplayState)
		if r := v.AIResolution; r != nil {
			section.BoolPtr("AI Resolution Available", r.Available)
			section.BoolPtr("AI Resolution Enabled", r.Enabled)
		}
		if mr := v.MergeRequest; mr != nil {
			section.Link("Merge Request", mr.Label("!"), mr.WebURL)
		}
		toolutil.WriteVulnerabilitySeverityOverrides(section, v.SeverityOverrides)
		toolutil.WriteVulnerabilityIssueLinks(section, v.IssueLinks)
	}
	return linked
}

// linked reports whether any of the fields is written as a link.
func (v OptionalItem) linked() bool {
	return v.MergeRequest != nil && toolutil.LinkableDestination(v.MergeRequest.WebURL) ||
		slices.ContainsFunc(v.SeverityOverrides, func(o toolutil.VulnerabilitySeverityOverrideOutput) bool {
			return o.Author != nil && toolutil.LinkableDestination(o.Author.WebURL)
		}) ||
		slices.ContainsFunc(v.IssueLinks, func(l toolutil.VulnerabilityIssueLinkOutput) bool {
			return l.Issue != nil && toolutil.LinkableDestination(l.Issue.WebURL)
		})
}

// formatLocation renders a security finding's file location as a
// human-readable string in the form "file:startLine-endLine".
func formatLocation(loc *LocationItem) string {
	if loc == nil {
		return ""
	}
	s := loc.File
	if loc.StartLine > 0 {
		s += fmt.Sprintf(":%d", loc.StartLine)
		if loc.EndLine > 0 && loc.EndLine != loc.StartLine {
			s += fmt.Sprintf("-%d", loc.EndLine)
		}
	}
	return s
}

func init() {
	toolutil.RegisterMarkdown(FormatListMarkdown)
}
