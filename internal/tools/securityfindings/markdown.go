// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securityfindings

import (
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The states GitLab's VulnerabilityState enum takes, which decide the changes
// a finding's card offers next.
const (
	stateDetected  = "DETECTED"
	stateConfirmed = "CONFIRMED"
	stateDismissed = "DISMISSED"
	stateResolved  = "RESOLVED"
)

// FormatListMarkdown renders a page of pipeline security findings as a
// Markdown table: a collection of objects that share columns. The severity is
// the badge every security domain here shares, so a finding and the
// vulnerability it becomes read the same way. The UUID is a column because it
// is what every other action of the domain takes.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Findings) == 0 {
		return toolutil.EmptyMessage("security findings")
	}
	var b strings.Builder
	// A cursor-paginated connection sends no total, so the heading counts what
	// is shown and says whether more follows, which is all the response knows.
	toolutil.WriteListHeading(&b, "Security Report Findings", len(out.Findings),
		toolutil.PaginationOutput{HasMore: out.Pagination.HasNextPage})
	b.WriteString(toolutil.MarkdownTableHeader("UUID", "Severity", "Title", "Report Type", "Scanner", "Location", "State"))
	for _, f := range out.Findings {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdCodeSpanCell(f.UUID),
			toolutil.SeverityBadge(f.Severity),
			toolutil.EscapeMdTableCell(f.Title),
			toolutil.EscapeMdTableCell(f.ReportType),
			toolutil.EscapeMdTableCell(f.Scanner.name()),
			toolutil.EscapeMdTableCell(f.Location.Label()),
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
		toolutil.HintAction(actionFindingGet, "read one finding in full, naming the UUID above"),
		toolutil.HintAction(actionVulnList, "read the project's vulnerabilities, which is what a confirmed finding becomes"),
		toolutil.HintAction(actionVulnPipelineSummary, "see how many findings each scanner reported in this pipeline"),
	)
	return b.String()
}

// name is the scanner's name, or "" when GitLab sent no scanner.
func (s *ScannerItem) name() string {
	if s == nil {
		return ""
	}
	return s.Name
}

// label is the scanner's name and, when GitLab sent one, its vendor.
func (s *ScannerItem) label() string {
	if s == nil || s.Vendor == "" {
		return s.name()
	}
	return s.Name + " (" + s.Vendor + ")"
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
		writeOptionalRows(section, v)
		writeOptionalTables(section, v)
	}
	return linked
}

// writeOptionalRows writes the optional fields that are one row each.
func writeOptionalRows(c *toolutil.Card, v OptionalItem) {
	c.BoolPtr("Unverified", v.Unverified)
	c.Field("Validity", v.ValidityDisplayState)
	if r := v.AIResolution; r != nil {
		c.BoolPtr("AI Resolution Available", r.Available)
		c.BoolPtr("AI Resolution Enabled", r.Enabled)
	}
	if mr := v.MergeRequest; mr != nil {
		c.Link("Merge Request", mr.Label("!"), mr.WebURL)
	}
}

// writeOptionalTables writes the optional fields that are collections, after
// the rows of the card they belong to.
func writeOptionalTables(c *toolutil.Card, v OptionalItem) {
	toolutil.WriteVulnerabilitySeverityOverrides(c, v.SeverityOverrides)
	toolutil.WriteVulnerabilityIssueLinks(c, v.IssueLinks)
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

// FormatGetMarkdown renders one finding as the card of one object: what the
// scanner found and where, what has happened to it, and then what it proves
// and proposes, each as its own section.
func FormatGetMarkdown(out GetOutput) string {
	return findingCard("Security Finding: ", out.FindingDetail, out.partial)
}

// FormatStateChangeMarkdown renders the finding a state or severity change
// answered with, as the same card the get writes, so the two cannot drift
// apart. The hints name what the new state still allows.
func FormatStateChangeMarkdown(out StateChangeOutput) string {
	return findingCard("Security Finding Updated: ", out.FindingDetail, out.partial)
}

// findingCard writes the card both are.
func findingCard(heading string, detail FindingDetail, partial string) string {
	f := detail.Finding
	var b strings.Builder
	c := toolutil.NewCard(&b, heading+f.Title)
	writeFindingRows(c, f)
	writeFindingSections(c, f)
	c.End(append([]string{partialHint("finding", partial), moreEntriesHint(detail)}, nextFindingHints(f)...)...)
	return b.String()
}

// moreEntriesHint names the tables of the card that do not hold every entry,
// and is empty when each does.
func moreEntriesHint(detail FindingDetail) string {
	var cut []string
	if detail.MoreSeverityOverrides {
		cut = append(cut, "severity changes")
	}
	if detail.MoreIssueLinks {
		cut = append(cut, "linked issues")
	}
	if len(cut) == 0 {
		return ""
	}
	return "GitLab answers the first 100 " + strings.Join(cut, " and the first 100 ") +
		" of a finding and this one has more, so do not read what is shown as all of them"
}

// partialHint is what a card says of an object GitLab answered with a field it
// could not resolve, and empty for one answered whole. The account carries
// GitLab's own messages.
func partialHint(object, account string) string {
	if account == "" {
		return ""
	}
	return "GitLab answered this " + object + " in part (" + toolutil.EscapeMdTableCell(account) +
		"), so a field missing from it is unknown rather than empty"
}

// writeFindingRows writes the rows of a finding, and after them the prose: the
// comment a person typed, and the scanner's own words, which a repository's CI
// job produced. Quoted under their labels, none of them can open a heading, a
// list item or a guidance section of the response.
func writeFindingRows(c *toolutil.Card, f FindingItem) {
	c.Code("UUID", f.UUID)
	c.Field("Severity", toolutil.SeverityBadge(f.Severity))
	if f.OriginalSeverity != "" && f.OriginalSeverity != f.Severity {
		c.Field("Original Severity", toolutil.SeverityBadge(f.OriginalSeverity))
	}
	c.Field("State", f.State)
	c.Field("Report Type", f.ReportType)
	c.Field("Scanner", f.Scanner.label())
	toolutil.WriteVulnerabilityLocation(c, f.Location)
	c.Time("Dismissed", f.DismissedAt)
	toolutil.WriteUserCoreRef(c, "Dismissed By", f.DismissedBy)
	c.Field("Dismissal Reason", f.DismissalReason)
	c.BoolPtr("False Positive", f.FalsePositive)
	writeOptionalRows(c, f.OptionalItem)
	toolutil.WriteVulnerabilityTokenStatus(c, f.TokenStatus)
	c.Code("Vulnerability", f.VulnID)
	c.Field("Vulnerability State", f.VulnState)
	c.Text("State Comment", f.StateComment)
	c.Text("Description", f.Description)
	c.Text("Solution", f.Solution)
	if f.Location != nil {
		c.Text("Location Description", f.Location.Description)
	}
}

// writeFindingSections writes what a finding holds besides its rows.
func writeFindingSections(c *toolutil.Card, f FindingItem) {
	if len(f.Identifiers) > 0 {
		table := c.Table("Identifiers", "Name", "Type", "External ID")
		for _, id := range f.Identifiers {
			table.Row(toolutil.MdTitleLink(id.Name, id.URL), toolutil.EscapeMdTableCell(id.ExternalType), toolutil.EscapeMdTableCell(id.ExternalID))
		}
	}
	writeOptionalTables(c, f.OptionalItem)
	writeEvidence(c, f.Evidence)
	for i, remediation := range f.Remediations {
		section := c.Section("Remediation " + strconv.Itoa(i+1))
		section.Text("Summary", remediation.Summary)
		section.Fence("", "diff", remediation.Diff)
	}
	toolutil.WriteVulnerabilityLinks(c, f.Links)
	if len(f.Assets) > 0 {
		table := c.Table("Assets", "Asset", "Type")
		for _, asset := range f.Assets {
			table.Row(toolutil.MdTitleLink(asset.Name, asset.URL), toolutil.EscapeMdTableCell(asset.Type))
		}
	}
	if f.Location != nil {
		c.Fence("Stack Trace", "", f.Location.StacktraceSnippet)
	}
}

// writeEvidence writes what the scan recorded as proof: its summary and where
// it came from, then each exchange as the HTTP it was.
func writeEvidence(c *toolutil.Card, e *EvidenceItem) {
	if e == nil {
		return
	}
	section := c.Section("Evidence")
	section.Text("Summary", e.Summary)
	section.Link("Source", strings.TrimSpace(e.Source+" "+e.SourceID), e.SourceURL)
	writeExchange(section, "", e.Request, e.Response)
	for _, message := range e.SupportingMessages {
		writeExchange(section, message.Name+": ", message.Request, message.Response)
	}
}

// writeExchange writes a recorded request and what answered it.
func writeExchange(c *toolutil.Card, name string, request *HTTPRequestItem, response *HTTPResponseItem) {
	if request != nil {
		c.Fence(name+"Request", "http", httpText(request.Method+" "+request.URL, request.Headers, request.Body))
	}
	if response != nil {
		c.Fence(name+"Response", "http", httpText(strconv.Itoa(response.StatusCode)+" "+response.ReasonPhrase, response.Headers, response.Body))
	}
}

// httpText writes one side of an exchange as it reads on the wire: the first
// line, the headers, and the body after a blank line.
func httpText(first string, headers []HTTPHeaderItem, body string) string {
	lines := []string{strings.TrimSpace(first)}
	for _, header := range headers {
		lines = append(lines, header.Name+": "+header.Value)
	}
	if body != "" {
		lines = append(lines, "", body)
	}
	return strings.Join(lines, "\n")
}

// nextFindingHints offers the changes the finding's state still allows, and
// the vulnerability it became. A state this server has not heard of offers all
// four and lets GitLab answer.
func nextFindingHints(f FindingItem) []string {
	var hints []string
	for _, change := range []struct{ to, hint string }{
		{stateDismissed, toolutil.HintAction(actionFindingStateDismiss, "dismiss it as an acceptable risk or a false positive")},
		{stateConfirmed, toolutil.HintAction(actionFindingStateConfirm, "confirm it as a real vulnerability")},
		{stateResolved, toolutil.HintAction(actionFindingStateResolve, "mark it resolved")},
		{stateDetected, toolutil.HintAction(actionFindingStateRevert, "take it back to detected")},
	} {
		if f.State != change.to {
			hints = append(hints, change.hint)
		}
	}
	if f.VulnID != "" {
		hints = append(hints, toolutil.HintAction(actionVulnGet, "read the vulnerability it became, with the comments of its state changes"))
	}
	return hints
}

// FormatCreateIssueMarkdown renders the issue opened from a finding.
func FormatCreateIssueMarkdown(out CreateIssueOutput) string {
	return openedCard("Issue Opened From a Security Finding", out.UUID, "Issue", "#", out.Issue,
		partialHint("issue", out.partial),
		toolutil.HintAction(actionIssueGet, "read the issue, which GitLab makes confidential"))
}

// FormatCreateMergeRequestMarkdown renders the merge request opened from a
// finding.
func FormatCreateMergeRequestMarkdown(out CreateMergeRequestOutput) string {
	return openedCard("Merge Request Opened From a Security Finding", out.UUID, "Merge Request", "!", out.MergeRequest,
		partialHint("merge request", out.partial),
		toolutil.HintAction(actionMergeRequestGet, "read the merge request before anyone merges the proposed patch"))
}

// openedCard is the card of an issue or a merge request GitLab opened from a
// finding. sigil is what GitLab writes before its IID.
func openedCard(title, uuid, label, sigil string, opened toolutil.VulnerabilityReferenceOutput, hints ...string) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, title)
	c.Code("Finding", uuid)
	c.Link(label, opened.Label(sigil), opened.WebURL)
	c.Field("State", opened.State)
	c.End(hints...)
	return b.String()
}

// FormatCreateExternalIssueMarkdown renders the Jira issue opened from a
// finding, or the link alone when Jira did not answer what the issue is.
func FormatCreateExternalIssueMarkdown(out CreateExternalIssueOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Jira Issue Opened From a Security Finding")
	c.Code("Finding", out.UUID)
	if issue := out.ExternalIssueLink.Issue; issue != nil {
		c.Link("Issue", issue.Label(), issue.WebURL)
		c.Field("Status", issue.Status)
		c.Time("Created", issue.CreatedAt)
	}
	c.Code("Link", out.ExternalIssueLink.ID)
	c.End(partialHint("link", out.partial),
		toolutil.HintAction(actionFindingGet, "read the finding, whose state GitLab sets to detected when it opens an issue"))
	return b.String()
}

// FormatRefreshTokenStatusMarkdown renders whether the token a finding exposed
// still works.
func FormatRefreshTokenStatusMarkdown(out RefreshTokenStatusOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Token Status of a Security Finding")
	c.Code("Finding", out.UUID)
	toolutil.WriteVulnerabilityTokenStatus(c, &out.TokenStatus)
	c.End(partialHint("token status", out.partial),
		toolutil.HintAction(actionFindingGet, "read the finding, which says where the token is"))
	return b.String()
}

// FormatSetDueDatesMarkdown renders what GitLab did with the due dates, and
// the findings it did not change under a warning: the call is no failure when
// some of it was done.
func FormatSetDueDatesMarkdown(out SetDueDatesOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Due Dates of Security Findings")
	c.Warn("GitLab did not change every finding", len(out.Errors) > 0)
	c.Int("Set", out.Assigned)
	c.Int("Removed", out.Removed)
	c.Int("Skipped", out.Skipped)
	if len(out.Errors) > 0 {
		table := c.Table("Not Changed", "Finding", "Code", "Message")
		for _, e := range out.Errors {
			table.Row(toolutil.MdCodeSpanCell(e.FindingUUID), toolutil.EscapeMdTableCell(e.Code), toolutil.EscapeMdTableCell(e.Message))
		}
	}
	c.End(partialHint("answer", out.partial),
		toolutil.HintAction(actionVulnGet, "read the due date of a finding's vulnerability, naming due_date in include"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdownTriple(FormatListMarkdown, FormatGetMarkdown, FormatStateChangeMarkdown)
	toolutil.RegisterMarkdownTriple(FormatCreateIssueMarkdown, FormatCreateMergeRequestMarkdown, FormatCreateExternalIssueMarkdown)
	toolutil.RegisterMarkdownPair(FormatRefreshTokenStatusMarkdown, FormatSetDueDatesMarkdown)
}
