// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package vulnerabilities

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The states GitLab's VulnerabilityState enum takes. They decide which
// transitions a reader can still make, which is why the hints read them: a
// dismissed vulnerability cannot be dismissed again, and a detected one has
// nothing to revert to.
const (
	stateDetected  = "DETECTED"
	stateConfirmed = "CONFIRMED"
	stateDismissed = "DISMISSED"
	stateResolved  = "RESOLVED"
)

// The labels more than one card and table write.
const (
	labelReportType = "Report Type"
	labelLinkType   = "Link Type"
	labelProjectID  = "Project ID"
	labelState      = "State"
	labelStatus     = "Status"
	labelBy         = "By"
	labelWhen       = "When"
)

// FormatListMarkdown renders a page of vulnerabilities as a Markdown table: a
// collection of objects that share columns. The ID is a column because it is
// what every other vulnerability action takes, and the list used to be a page
// a model could read and not act on. A page that can mix projects names each
// row's, without which two rows of one title could not be told apart, and what
// the call asked to include is under the table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Vulnerabilities) == 0 {
		return toolutil.EmptyMessage("vulnerabilities")
	}
	var b strings.Builder
	// A cursor-paginated connection sends no total, so the heading counts what
	// is shown and says whether more follows, which is all the response knows.
	toolutil.WriteListHeading(&b, "Vulnerabilities", len(out.Vulnerabilities),
		toolutil.PaginationOutput{HasMore: out.Pagination.HasNextPage})
	columns := []string{"ID", "Severity", "Title", labelState, "Scanner", labelReportType, "Detected"}
	if out.acrossProjects {
		columns = slices.Insert(columns, 1, "Project")
	}
	b.WriteString(toolutil.MarkdownTableHeader(columns...))
	// Whether the footer asks for links to be kept is read off the rows that
	// were written, not decided in advance. The schema types webUrl non-null,
	// so in practice every row carries one; a response that sent none would
	// otherwise be answered with an instruction about links the table does not
	// have, which is what the table was written without a link to avoid.
	linked := false
	for _, v := range out.Vulnerabilities {
		linked = linked || toolutil.LinkableDestination(v.WebURL)
		cells := []string{
			toolutil.MdCodeSpanCell(v.ID),
			toolutil.SeverityBadge(v.Severity),
			// The title carries the vulnerability's own page, which is what a
			// reader of a triage list reaches for first. MdTitleLink answers
			// with the escaped title alone when GitLab sent no address, so a
			// row is never worse off than it was before the link existed.
			toolutil.MdTitleLink(listTitle(v), v.WebURL),
			toolutil.EscapeMdTableCell(v.State),
			toolutil.EscapeMdTableCell(scannerName(v.Scanner)),
			toolutil.EscapeMdTableCell(v.ReportType),
			toolutil.FormatTime(v.DetectedAt),
		}
		if out.acrossProjects {
			cells = slices.Insert(cells, 1, toolutil.EscapeMdTableCell(projectPath(v.Project)))
		}
		b.WriteString(toolutil.MarkdownTableRow(cells...))
	}
	writeIncluded(&b, out.Vulnerabilities)
	toolutil.WriteGraphQLPagination(&b, out.Pagination, len(out.Vulnerabilities))
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, linked,
		toolutil.HintPreserveLinks,
		toolutil.PartialPageHint(out.partial),
		toolutil.HintAction(actionVulnGet, "read one vulnerability in full, naming the ID above"),
		toolutil.HintAction(actionVulnSeverityCount, "see how many vulnerabilities the project has at each severity"),
		toolutil.HintAction(actionSecurityFindingList, "read the findings one pipeline's scanners reported"),
	)
	return b.String()
}

// listTitle names a vulnerability in a list row: its title, and the primary
// identifier beside it when GitLab sent one that is not the title itself.
func listTitle(v Item) string {
	if v.PrimaryID == nil || v.PrimaryID.Name == "" || v.PrimaryID.Name == v.Title {
		return v.Title
	}
	return fmt.Sprintf("%s (%s)", v.Title, v.PrimaryID.Name)
}

// projectPath is the project's full path, or "" when GitLab sent no project.
func projectPath(p *ProjectItem) string {
	if p == nil {
		return ""
	}
	return p.FullPath
}

// scannerName is the scanner's name, or "" when GitLab sent no scanner.
func scannerName(s *ScannerItem) string {
	if s == nil {
		return ""
	}
	return s.Name
}

// FormatGetMarkdown renders one vulnerability as the card of one object: what
// it is, where it was found, what has happened to it, its identifiers as a
// nested collection, and the scanner's own prose as quoted text.
func FormatGetMarkdown(out GetOutput) string {
	v := out.Vulnerability
	var b strings.Builder
	// The title comes out of the security report artifact, which a repository's
	// own CI job writes.
	c := toolutil.NewCard(&b, vulnerabilityHeading(v.Title))
	writeVulnerabilityRows(c, v.BaseItem)
	writeOptionalRows(c, v.OptionalItem)
	writeVulnerabilityIdentifiers(c, v.Identifiers)
	writeVulnerabilityCollections(c, v.BaseItem)
	writeOptionalCollections(c, v)
	c.End(append(
		append([]string{partialVulnerabilityHint(out.partial)}, stateTransitionHints(v.State)...),
		toolutil.HintAction(actionVulnList, "see the project's other vulnerabilities"),
	)...)
	return b.String()
}

// partialVulnerabilityHint is what the card says of a vulnerability GitLab
// answered with a field it could not resolve, and empty for one answered
// whole. The account carries GitLab's own messages.
func partialVulnerabilityHint(account string) string {
	if account == "" {
		return ""
	}
	return "GitLab answered this vulnerability in part (" + toolutil.EscapeMdTableCell(account) +
		"), so a field missing from it is unknown rather than empty"
}

// writeVulnerabilityRows writes the rows one vulnerability renders with, so
// the detail view and the mutation confirmation cannot drift apart.
func writeVulnerabilityRows(c *toolutil.Card, v BaseItem) {
	c.Code("ID", v.ID)
	c.Code("UUID", v.UUID)
	c.Field("Title", v.Title)
	c.Field("Severity", toolutil.SeverityBadge(v.Severity))
	c.Field("State", v.State)
	c.Field(labelReportType, v.ReportType)
	c.Field("Scanner", scannerLabel(v.Scanner))
	if v.PrimaryID != nil {
		// Both halves come out of the report's identifier object, so the name
		// can close the label and the URL can close the destination.
		c.Link("Primary Identifier", v.PrimaryID.Name, v.PrimaryID.URL)
	}
	writeLocationRows(c, v.Location)
	c.Time("Detected", v.DetectedAt)
	c.Time("Updated", v.UpdatedAt)
	c.Time("Confirmed", v.ConfirmedAt)
	writeUser(c, "Confirmed By", v.ConfirmedBy)
	c.Time("Dismissed", v.DismissedAt)
	writeUser(c, "Dismissed By", v.DismissedBy)
	c.Time("Resolved", v.ResolvedAt)
	writeUser(c, "Resolved By", v.ResolvedBy)
	c.Field("Dismissal Reason", v.DismissalReason)
	c.Bool("Present On Default Branch", v.PresentOnDefaultBranch)
	// The two signals that the code no longer carries the vulnerability are
	// stated only when they hold, the way GitLab's report badges them.
	c.Flag("", "No longer detected on the default branch", v.ResolvedOnDefaultBranch)
	c.Flag("", "Removed from the code", v.RemovedFromCode)
	c.BoolPtr("False Positive", v.FalsePositive)
	c.Bool("Has Issues", v.HasIssues)
	c.Bool("Has Merge Request", v.HasMR)
	if mr := v.MergeRequest; mr != nil {
		c.Link("Merge Request", mr.Label("!"), mr.WebURL)
	}
	c.Bool("Has Remediations", v.HasRemediations)
	c.Count("User Notes", int64(v.UserNotesCount))
	writeRiskRows(c, v)
	// The nested label is opened only when something goes under it: a Sub
	// writes its row whatever its card writes, and a label with nothing after
	// it is what the card rule exists to prevent.
	if p := v.Project; p != nil && (p.ID != "" || p.Name != "" || p.FullPath != "") {
		project := c.Sub("Project")
		project.Code("ID", p.ID)
		project.Field("Name", p.Name)
		project.Field("Full Path", p.FullPath)
	}
	c.URL(v.WebURL)
	// The state comment is what a person typed when they changed the state,
	// and the solution and the description are the scanner's own prose, which
	// a repository's CI job produced: quoted under their labels, none of them
	// can open a heading, a list item or a guidance section of the response.
	c.Text("State Comment", v.StateComment)
	c.Text("Solution", v.Solution)
	c.Text("Description", v.Description)
	if v.Location != nil {
		c.Text("Location Description", v.Location.Description)
	}
}

// writeLocationRows writes where the scanner found the vulnerability: the file
// and line range every scan type that names a file has, then whatever the
// scan type adds, which for DAST is the request and for dependency and
// container scanning the package.
func writeLocationRows(c *toolutil.Card, location *LocationItem) {
	if location == nil {
		return
	}
	c.Code("Location", formatVulnerabilityLocation(location))
	c.Code("Vulnerable Class", location.VulnerableClass)
	c.Code("Vulnerable Method", location.VulnerableMethod)
	c.Field("Request Method", location.RequestMethod)
	c.Field("Hostname", location.Hostname)
	c.Code("Parameter", location.Param)
	if d := location.Dependency; d != nil {
		c.Code("Dependency", dependencyLabel(d))
		c.Code("Dependency Path", d.PackagePath)
	}
	c.Field("Operating System", location.OperatingSystem)
	c.Code("Container Repository", location.ContainerRepositoryURL)
	if k := location.KubernetesResource; k != nil {
		workload := c.Sub("Kubernetes Resource")
		workload.Field("Kind", k.Kind)
		workload.Field("Namespace", k.Namespace)
		workload.Field("Name", k.Name)
		workload.Field("Container", k.ContainerName)
		workload.Field("Agent", k.AgentName)
		workload.Code("Cluster ID", k.ClusterID)
	}
	c.Field("Crash Type", location.CrashType)
	c.Code("Crash Address", location.CrashAddress)
}

// writeRiskRows writes what GitLab knows about how dangerous the vulnerability
// is beyond its severity: the CVE's exploitation data, and whether a leaked
// secret still works.
func writeRiskRows(c *toolutil.Card, v BaseItem) {
	if e := v.CVEEnrichment; e != nil {
		enrichment := c.Sub("CVE Enrichment")
		enrichment.Code("CVE", e.CVE)
		enrichment.Field("EPSS Score", strconv.FormatFloat(e.EPSSScore, 'f', -1, 64))
		enrichment.Warn("Known exploited (CISA KEV)", e.IsKnownExploit)
	}
	if s := v.TokenStatus; s != nil {
		token := c.Sub("Token Status")
		token.Field("Status", s.Status)
		token.Time("Last Verified", s.LastVerifiedAt)
	}
}

// writeUser writes a person GitLab recorded against a state change, linked to
// their profile, and nothing when GitLab recorded nobody.
func writeUser(c *toolutil.Card, label string, user *toolutil.UserCoreRefOutput) {
	if user == nil {
		return
	}
	text := "@" + user.Username
	if user.Name != "" {
		text = user.Name + " (@" + user.Username + ")"
	}
	c.Link(label, text, user.WebURL)
}

// dependencyLabel names a vulnerable package the way a lockfile does, with the
// version after an at sign when the report named one.
func dependencyLabel(d *toolutil.VulnerableDependencyOutput) string {
	if d.Version == "" {
		return d.PackageName
	}
	return d.PackageName + "@" + d.Version
}

// writeVulnerabilityCollections writes the nested collections of the detail
// view after its rows and its identifiers: the CVSS assessments, the report's
// links, the linked issues, and the fuzzer's stack trace.
func writeVulnerabilityCollections(c *toolutil.Card, v BaseItem) {
	if len(v.CVSS) > 0 {
		table := c.Table("CVSS", "Vendor", "Version", "Base Score", "Overall Score", "Severity", "Vector")
		for _, cvss := range v.CVSS {
			// CVSS writes its versions and scores with one decimal, 4.0 and 9.8,
			// and a version printed as 4 names no version CVSS has.
			table.Row(
				toolutil.EscapeMdTableCell(cvss.Vendor),
				strconv.FormatFloat(cvss.Version, 'f', 1, 64),
				strconv.FormatFloat(cvss.BaseScore, 'f', 1, 64),
				strconv.FormatFloat(cvss.OverallScore, 'f', 1, 64),
				toolutil.EscapeMdTableCell(cvss.Severity),
				toolutil.MdCodeSpanCell(cvss.Vector),
			)
		}
	}
	if len(v.Links) > 0 {
		table := c.Table("Links", "Name", "URL")
		for _, link := range v.Links {
			table.Row(toolutil.MdTitleLink(linkName(link), link.URL), toolutil.EscapeMdTableCell(link.URL))
		}
	}
	toolutil.WriteVulnerabilityIssueLinks(c, v.IssueLinks)
	if v.Location != nil {
		c.Fence("Stack Trace", "", v.Location.StacktraceSnippet)
	}
}

// linkName is what a report link is shown as: its name, or its address when
// the report gave it none.
func linkName(link toolutil.VulnerabilityLinkOutput) string {
	if link.Name == "" {
		return link.URL
	}
	return link.Name
}

// scannerLabel names the scanner and, when GitLab sent one, its vendor.
func scannerLabel(s *ScannerItem) string {
	if s == nil {
		return ""
	}
	if s.Vendor == "" {
		return s.Name
	}
	return s.Name + " (" + s.Vendor + ")"
}

// vulnerabilityHeading names the vulnerability in the card's heading, or opens
// the generic one when the report carried no title.
func vulnerabilityHeading(title string) string {
	if strings.TrimSpace(title) == "" {
		return "Vulnerability"
	}
	return "Vulnerability: " + title
}

// formatVulnerabilityLocation renders where the scanner found the finding, as
// the file and the line range the report named.
func formatVulnerabilityLocation(location *LocationItem) string {
	loc := location.File
	if location.StartLine > 0 {
		loc += fmt.Sprintf(":%d", location.StartLine)
		if location.EndLine > 0 && location.EndLine != location.StartLine {
			loc += fmt.Sprintf("-%d", location.EndLine)
		}
	}
	return loc
}

// writeVulnerabilityIdentifiers renders the report's identifiers as the nested
// collection they are, and nothing when it carried none.
func writeVulnerabilityIdentifiers(c *toolutil.Card, identifiers []IdentifierItem) {
	if len(identifiers) == 0 {
		return
	}
	table := c.Table("Identifiers", "Name", "Type", "External ID", "URL")
	for _, id := range identifiers {
		// The cell escaper neutralizes the pipe and the angle bracket and leaves
		// ']' alone, so an identifier named "CWE-89](http://attacker.invalid/x)"
		// closed the label and retargeted the link. MdTitleLink escapes both halves.
		table.Row(
			toolutil.MdTitleLink(id.Name, id.URL),
			toolutil.EscapeMdTableCell(id.ExternalType),
			toolutil.EscapeMdTableCell(id.ExternalID),
			toolutil.EscapeMdTableCell(id.URL),
		)
	}
}

// stateTransitionHints returns the transitions the vulnerability's current
// state still allows. Offering to dismiss a dismissed vulnerability, or to
// revert a detected one, names a call GitLab refuses; a state this server has
// not heard of offers all four and lets GitLab answer.
func stateTransitionHints(state string) []string {
	current := strings.ToUpper(strings.TrimSpace(state))
	var hints []string
	if current != stateDismissed {
		hints = append(hints, toolutil.HintAction(actionVulnDismiss, "dismiss it as an acceptable risk or a false positive"))
	}
	if current != stateConfirmed {
		hints = append(hints, toolutil.HintAction(actionVulnConfirm, "confirm it as a real vulnerability"))
	}
	if current != stateResolved {
		hints = append(hints, toolutil.HintAction(actionVulnResolve, "mark it resolved"))
	}
	if current != stateDetected {
		hints = append(hints, toolutil.HintAction(actionVulnRevert, "revert it to detected"))
	}
	return hints
}

// FormatMutationMarkdown renders the vulnerability a state change answered
// with, as the card of one object. The action names what GitLab did, and the
// hints name what its new state still allows.
func FormatMutationMarkdown(out MutationOutput, action string) string {
	v := out.Vulnerability
	var b strings.Builder
	c := toolutil.NewCard(&b, "Vulnerability "+action)
	writeVulnerabilityRows(c, v)
	c.End(append(
		append([]string{partialVulnerabilityHint(out.partial)}, stateTransitionHints(v.State)...),
		toolutil.HintAction(actionVulnList, "see the project's other vulnerabilities"),
	)...)
	return b.String()
}

// FormatSeverityCountMarkdown renders the project's vulnerability counts as
// the card of one object: one row per severity, each labeled with the badge
// the security domains share, and the total last. Every count is written, zero
// included: "no criticals" is the answer a reader came for. One GitLab
// stopped counting is written as the lower bound it is, and so is the total.
func FormatSeverityCountMarkdown(out SeverityCountOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Vulnerability Severity Counts")
	for _, severity := range []struct {
		name  string
		count int
	}{
		{"critical", out.Critical},
		{"high", out.High},
		{"medium", out.Medium},
		{"low", out.Low},
		{"info", out.Info},
		{"unknown", out.Unknown},
	} {
		c.Field(toolutil.SeverityBadge(strings.ToUpper(severity.name)), countText(severity.count, slices.Contains(out.CappedSeverities, severity.name)))
	}
	c.Field("Total", countText(out.Total, len(out.CappedSeverities) > 0))
	c.End(
		toolutil.HintAction(actionVulnList, "read the vulnerabilities behind these counts"),
		toolutil.HintAction(actionVulnPipelineSummary, "see what one pipeline's scanners reported"),
	)
	return b.String()
}

// countText is a count as a card shows it, saying so when it is only the
// least there are.
func countText(count int, stopped bool) string {
	if stopped {
		return strconv.Itoa(count) + " or more"
	}
	return strconv.Itoa(count)
}

// FormatPipelineSecuritySummaryMarkdown renders one pipeline's security report
// summary as a table of the scanners that ran: a collection of objects that
// share columns.
func FormatPipelineSecuritySummaryMarkdown(out PipelineSecuritySummaryOutput) string {
	var b strings.Builder
	b.WriteString("## Pipeline Security Report Summary\n\n")

	// The names are this server's own, and are still escaped where they land
	// in a cell: the escaping gate cannot follow one through a range over this
	// table, and the escaper leaves every one of them as it is.
	scanners := []scannerSection{
		{name: "SAST", summary: out.Sast},
		{name: "DAST", summary: out.Dast},
		{name: "Dependency Scanning", summary: out.DependencyScanning},
		{name: "Container Scanning", summary: out.ContainerScanning},
		{name: "Secret Detection", summary: out.SecretDetection},
		{name: "Coverage Fuzzing", summary: out.CoverageFuzzing},
		{name: "API Fuzzing", summary: out.APIFuzzing},
		{name: "Cluster Image Scanning", summary: out.ClusterImageScanning},
	}

	ran := slices.ContainsFunc(scanners, func(s scannerSection) bool { return s.summary != nil })
	if !ran && out.TotalVulnerabilities == 0 {
		b.WriteString("No security scans ran in this pipeline.\n")
		return b.String()
	}

	b.WriteString(toolutil.MarkdownTableHeader("Scanner", "Vulnerabilities", "Scanned Resources", "Scans"))
	for _, s := range scanners {
		if s.summary == nil {
			continue
		}
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(s.name),
			strconv.Itoa(s.summary.VulnerabilitiesCount),
			strconv.Itoa(s.summary.ScannedResourcesCount),
			toolutil.EscapeMdTableCell(scanStatuses(s.summary.Scans)),
		))
	}

	fmt.Fprintf(&b, "\n**Total Vulnerabilities: %d**\n", out.TotalVulnerabilities)
	writeScanMessages(&b, scanners)
	writeScannedResources(&b, scanners)
	// The table carries no link, so the footer carries no instruction to keep
	// the links of a table that has none.
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		incompleteReportHint(out),
		toolutil.HintAction(actionSecurityFindingList, "read the findings these scanners reported"),
		toolutil.HintAction(actionVulnSeverityCount, "see the project's counts by severity"),
	)
	return b.String()
}

// incompleteReportHint is what the card says of a report GitLab answered in
// part, by its own reason when it gave one and otherwise by the entries it
// answered null, and empty for a report answered whole. The counts are named
// because one GitLab could not resolve is shown as 0, and the total adds up
// only the scan types it answered.
func incompleteReportHint(out PipelineSecuritySummaryOutput) string {
	if out.partial != "" {
		return "GitLab answered this report in part (" + toolutil.EscapeMdTableCell(out.partial) +
			"), so a scan type missing from it, a count of 0 and the total may leave out what it could not resolve"
	}
	return toolutil.NullEntriesHint(toolutil.GraphQLNullEntries("pipeline_security_summary", "the report's scans and scanned resources", out.nulledEntries))
}

// scannerSection is one scan type's section of the summary, under the name the
// table shows it by.
type scannerSection struct {
	name    string
	summary *ScannerSummaryItem
}

// scanStatuses names the scans that ran for a scan type and how each ended.
func scanStatuses(scans []ScanItem) string {
	parts := make([]string, 0, len(scans))
	for _, scan := range scans {
		parts = append(parts, scan.Name+" ("+scan.Status+")")
	}
	return strings.Join(parts, ", ")
}

// writeScanMessages writes the errors and warnings the analyzers wrote into
// their reports, one row per message, and nothing when no scan reported any:
// a scan type that found nothing because its scan failed is told apart here
// from one that found nothing to report.
func writeScanMessages(b *strings.Builder, scanners []scannerSection) {
	var rows []string
	for _, s := range scanners {
		if s.summary == nil {
			continue
		}
		for _, scan := range s.summary.Scans {
			for _, message := range scan.Errors {
				rows = append(rows, toolutil.MarkdownTableRow(toolutil.EscapeMdTableCell(s.name), toolutil.EscapeMdTableCell(scan.Name), "error", toolutil.EscapeMdTableCell(message)))
			}
			for _, message := range scan.Warnings {
				rows = append(rows, toolutil.MarkdownTableRow(toolutil.EscapeMdTableCell(s.name), toolutil.EscapeMdTableCell(scan.Name), "warning", toolutil.EscapeMdTableCell(message)))
			}
		}
	}
	writeSummaryTable(b, "Scan Errors and Warnings", []string{"Scanner", "Scan", "Kind", "Message"}, rows)
}

// writeScannedResources writes the resources the DAST and API fuzzing scans
// requested, as many as GitLab sends, and nothing when no scan listed any.
func writeScannedResources(b *strings.Builder, scanners []scannerSection) {
	var rows []string
	for _, s := range scanners {
		if s.summary == nil {
			continue
		}
		for _, resource := range s.summary.ScannedResources {
			rows = append(rows, toolutil.MarkdownTableRow(toolutil.EscapeMdTableCell(s.name), toolutil.EscapeMdTableCell(resource.RequestMethod), toolutil.EscapeMdTableCell(resource.URL)))
		}
	}
	writeSummaryTable(b, "Scanned Resources", []string{"Scanner", "Method", "URL"}, rows)
}

// writeSummaryTable writes one of the summary's nested collections under its
// heading, and nothing at all when it has no rows.
func writeSummaryTable(b *strings.Builder, title string, columns, rows []string) {
	if len(rows) == 0 {
		return
	}
	fmt.Fprintf(b, "\n### %s\n\n", toolutil.EscapeMdHeading(title))
	b.WriteString(toolutil.MarkdownTableHeader(columns...))
	for _, row := range rows {
		b.WriteString(row)
	}
}

// FormatIssueLinkListMarkdown renders the issues related to a vulnerability as
// a table, the link ID beside each, which is what the link's removal takes.
func FormatIssueLinkListMarkdown(out IssueLinkListOutput) string {
	if len(out.Issues) == 0 {
		var b strings.Builder
		b.WriteString(toolutil.EmptyMessage("issues related to vulnerability " + strconv.FormatInt(out.VulnerabilityID, 10)))
		toolutil.WriteHints(&b, toolutil.HintAction(actionVulnIssueLinkCreate, "relate an issue to the vulnerability"))
		return b.String()
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Issues related to vulnerability "+strconv.FormatInt(out.VulnerabilityID, 10), len(out.Issues), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("Issue", "Title", "State", "Project", "Link ID", labelLinkType))
	linked := false
	for _, issue := range out.Issues {
		linked = linked || toolutil.LinkableDestination(issue.WebURL)
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdTitleLink("#"+strconv.FormatInt(issue.IID, 10), issue.WebURL),
			toolutil.EscapeMdTableCell(issue.Title),
			toolutil.EscapeMdTableCell(issue.State),
			strconv.FormatInt(issue.ProjectID, 10),
			strconv.FormatInt(issue.VulnerabilityLinkID, 10),
			toolutil.EscapeMdTableCell(issue.VulnerabilityLinkType),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, linked,
		toolutil.HintPreserveLinks,
		toolutil.HintAction(actionVulnIssueLinkDelete, "remove a link, naming its link ID"),
		toolutil.HintAction(actionVulnIssueLinkCreate, "relate another issue to the vulnerability"),
	)
	return b.String()
}

// FormatIssueLinkMarkdown renders one vulnerability-issue link with both of
// its ends.
func FormatIssueLinkMarkdown(out IssueLinkOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "Vulnerability Issue Link "+strconv.FormatInt(out.ID, 10))
	card.Field(labelLinkType, out.LinkType)
	if v := out.Vulnerability; v != nil {
		sub := card.Section("Vulnerability")
		sub.Int("ID", v.ID)
		sub.Field("Title", v.Title)
		sub.Field("Severity", v.Severity)
		sub.Field("State", v.State)
		sub.Field(labelReportType, v.ReportType)
	}
	if i := out.Issue; i != nil {
		sub := card.Section("Issue")
		sub.Link("Issue", "#"+strconv.FormatInt(i.IID, 10)+" "+i.Title, i.WebURL)
		sub.Int(labelProjectID, i.ProjectID)
		sub.Field("State", i.State)
	}
	card.End(
		toolutil.HintAction(actionVulnIssueLinkList, "list every issue related to the vulnerability"),
	)
	return b.String()
}

// FormatAIDetectionMarkdown renders the confirmation of a recorded AI false
// positive detection result.
func FormatAIDetectionMarkdown(out AIDetectionOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "AI Detection Result on Vulnerability "+strconv.FormatInt(out.VulnerabilityID, 10))
	card.Field("Message", out.Message)
	card.Bool("Created a new flag", out.Created)
	card.End(toolutil.HintAction(actionVulnGet, "read the vulnerability the result was recorded on"))
	return b.String()
}

// FormatNoteMarkdown renders one vulnerability note.
func FormatNoteMarkdown(n NoteOutput) string {
	return toolutil.FormatNoteMarkdown(toVulnerabilityNoteMarkdown(n), toolutil.NoteMarkdownOptions{
		Title:           "Vulnerability Note",
		IncludeInternal: true,
		Hints: []string{
			toolutil.HintAction(actionVulnNoteUpdate, "edit this note with the same project_id, vulnerability_id and this note_id"),
			toolutil.HintAction(actionVulnNoteDelete, "remove this note, with confirm=true"),
		},
	})
}

// FormatNoteListMarkdown renders a page of a vulnerability's notes.
func FormatNoteListMarkdown(out NoteListOutput) string {
	return toolutil.FormatNoteListMarkdown(toolutil.NoteMarkdowns(out.Notes, toVulnerabilityNoteMarkdown), out.Pagination, toolutil.NoteListMarkdownOptions{
		Title:           "Vulnerability Notes",
		EmptyMessage:    "No vulnerability notes found.\n",
		IncludeInternal: true,
		Hints: toolutil.ListHints(
			toolutil.HintAction(actionVulnNoteGet, "read one note, naming its ID"),
			toolutil.HintAction(actionVulnNoteCreate, "comment on the vulnerability"),
		),
	})
}

// toVulnerabilityNoteMarkdown is the shared note renderer's view of a note.
func toVulnerabilityNoteMarkdown(n NoteOutput) toolutil.NoteMarkdown {
	flags := toolutil.NoteMarkdownFlags{System: n.System, Internal: n.Internal, Resolvable: n.Resolvable, Resolved: n.Resolved}
	return toolutil.NewNoteMarkdown(n.ID, n.Body, toolutil.NoteOutput(n).AuthorUsername(), n.CreatedAt, flags, "")
}

// FormatExportMarkdown renders a vulnerability export with what its status
// says to do next: poll while it runs, download once it finished.
func FormatExportMarkdown(out ExportOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "Vulnerability Export "+strconv.FormatInt(out.ID, 10))
	card.Field("Status", out.Status)
	card.Field("Format", out.Format)
	if out.ProjectID != nil {
		card.Int(labelProjectID, *out.ProjectID)
	}
	if out.GroupID != nil {
		card.Int("Group ID", *out.GroupID)
	}
	card.Bool("Send email", out.SendEmail)
	card.Time("Created", out.CreatedAt)
	card.Time("Started", out.StartedAt)
	card.Time("Finished", out.FinishedAt)
	card.Time("Expires", out.ExpiresAt)
	card.Code("Download link", out.Download)
	card.End(exportNextStep(out.Status,
		toolutil.HintAction(actionVulnExportGet, pollExportHint),
		toolutil.HintAction(actionVulnExportDownload, downloadExportHint)))
	return b.String()
}

// The purposes of an export's two next steps, shared by the export and the
// archive export cards.
const (
	pollExportHint     = "poll the export with this export_id until its status is finished"
	downloadExportHint = "download the export's file with this export_id"
)

// FormatArchiveExportMarkdown renders an archive export like an export.
func FormatArchiveExportMarkdown(out ArchiveExportOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "Vulnerability Archive Export "+strconv.FormatInt(out.ID, 10))
	card.Field("Status", out.Status)
	card.Field("Format", out.Format)
	card.Int(labelProjectID, out.ProjectID)
	card.Time("Created", out.CreatedAt)
	card.Time("Started", out.StartedAt)
	card.Time("Finished", out.FinishedAt)
	card.Code("Download link", out.Download)
	card.End(exportNextStep(out.Status,
		toolutil.HintAction(actionVulnArchiveExportGet, pollExportHint),
		toolutil.HintAction(actionVulnArchiveExportDownload, downloadExportHint)))
	return b.String()
}

// exportNextStep is the one next step an export's status leaves: download a
// finished one, create another after a failure, and poll any other.
func exportNextStep(status, poll, download string) string {
	switch status {
	case "finished":
		return download
	case "failed":
		return "The export failed, so create another one"
	default:
		return poll
	}
}

// FormatExportDownloadMarkdown renders a downloaded export: its text in a
// fence sized to what it holds, or the size of a binary file returned
// base64-encoded in the structured output.
func FormatExportDownloadMarkdown(out ExportDownloadOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "Vulnerability Export "+strconv.FormatInt(out.ExportID, 10)+" File")
	card.Field("Content type", out.ContentType)
	card.Count("Size (bytes)", int64(out.SizeBytes))
	if out.ContentBase64 != "" {
		card.Note("The file is binary; its bytes are in content_base64 of the structured output.")
	}
	card.Fence("Content", "", out.Content)
	card.End()
	return b.String()
}

// FormatOccurrenceVulnerabilityListMarkdown renders the vulnerabilities of a
// dependency occurrence.
func FormatOccurrenceVulnerabilityListMarkdown(out OccurrenceVulnerabilityListOutput) string {
	if len(out.Vulnerabilities) == 0 {
		return toolutil.EmptyMessage("vulnerabilities for dependency occurrence " + strconv.FormatInt(out.OccurrenceID, 10))
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Vulnerabilities of dependency occurrence "+strconv.FormatInt(out.OccurrenceID, 10), len(out.Vulnerabilities), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Severity"))
	linked := false
	for _, v := range out.Vulnerabilities {
		linked = linked || toolutil.LinkableDestination(v.URL)
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(v.ID, 10),
			toolutil.MdTitleLink(v.Name, v.URL),
			toolutil.SeverityBadge(v.Severity),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, linked,
		toolutil.HintPreserveLinks,
		toolutil.HintAction(actionVulnGet, "read one vulnerability in full, naming gid://gitlab/Vulnerability/ and its ID"),
	)
	return b.String()
}

// FormatSASTScanMarkdown renders what the SAST scanner service answered.
func FormatSASTScanMarkdown(out SASTScanOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "SAST Scan of "+out.FilePath)
	card.Field("Content type", out.ContentType)
	lang := ""
	if strings.Contains(out.ContentType, "json") {
		lang = "json"
	}
	card.Fence("Result", lang, out.Result)
	card.End()
	return b.String()
}

// FormatCreateFromFindingMarkdown renders the vulnerability created from a
// finding.
func FormatCreateFromFindingMarkdown(out CreateFromFindingOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "Vulnerability "+strconv.FormatInt(out.ID, 10)+" Created")
	card.Link("Title", out.Title, out.WebURL)
	card.Field("State", out.State)
	card.Field("Severity", out.Severity)
	card.Field(labelReportType, out.ReportType)
	card.Field("Project", out.ProjectPath)
	card.Field("Default branch", out.ProjectDefaultBranch)
	card.Time("Created", out.CreatedAt)
	card.Text("Description", out.Description)
	if f := out.Finding; f != nil {
		sub := card.Section("Finding")
		sub.Int("ID", f.ID)
		sub.Code("UUID", f.UUID)
		sub.Field("Name", f.Name)
		sub.Field(labelReportType, f.ReportType)
	}
	card.End(
		toolutil.HintAction(actionVulnList, "list the project's vulnerabilities, this one among them"),
	)
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatGetMarkdown)
	toolutil.RegisterMarkdown(func(v MutationOutput) string { return FormatMutationMarkdown(v, "updated") })
	toolutil.RegisterMarkdown(FormatSeverityCountMarkdown)
	toolutil.RegisterMarkdown(FormatPipelineSecuritySummaryMarkdown)
	toolutil.RegisterMarkdown(FormatIssueLinkListMarkdown)
	toolutil.RegisterMarkdown(FormatIssueLinkMarkdown)
	toolutil.RegisterMarkdown(FormatAIDetectionMarkdown)
	toolutil.RegisterMarkdown(FormatNoteMarkdown)
	toolutil.RegisterMarkdown(FormatNoteListMarkdown)
	toolutil.RegisterMarkdown(FormatExportMarkdown)
	toolutil.RegisterMarkdown(FormatArchiveExportMarkdown)
	toolutil.RegisterMarkdown(FormatExportDownloadMarkdown)
	toolutil.RegisterMarkdown(FormatOccurrenceVulnerabilityListMarkdown)
	toolutil.RegisterMarkdown(FormatSASTScanMarkdown)
	toolutil.RegisterMarkdown(FormatCreateFromFindingMarkdown)
}
