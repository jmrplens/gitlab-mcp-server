// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dependencies

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatListMarkdown renders a paginated list of dependencies as a Markdown
// table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Dependencies) == 0 {
		return toolutil.EmptyMessage("dependencies")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Project Dependencies", len(out.Dependencies), out.Pagination)
	sb.WriteString(toolutil.MarkdownTableHeader("Name", "Version", "Package Manager", "Vulns", "Licenses", "Malware"))
	for _, d := range out.Dependencies {
		sb.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(d.Name),
			toolutil.EscapeMdTableCell(d.Version),
			toolutil.EscapeMdTableCell(d.PackageManager),
			strconv.Itoa(len(d.Vulnerabilities)),
			strconv.Itoa(len(d.Licenses)),
			malwareCell(d.Malware),
		))
	}
	// The table carries no link, so the footer carries no instruction to keep
	// the links of a table that has none.
	toolutil.WriteListFooter(&sb, out.Pagination, false,
		"Use `dependency.export_create` to export the whole list as a CycloneDX SBOM")
	return sb.String()
}

// malwareCell renders the three answers GitLab gives about malware, and never
// as a bare tick: [toolutil.BoolEmoji] maps true to a tick, which under the
// heading "Malware" reads as "this package is fine". A detection therefore
// carries the warning sign, a cleared package the tick, and a package no scan
// covered a dash, since an absent flag means the scan did not run rather than
// that the package is clean.
//
// The three answers are if statements rather than the cases of a tagless
// switch, because a mutation run cannot credit a test with the expression of
// such a case and reports it as never reached.
func malwareCell(malware *bool) string {
	if malware == nil {
		return "-"
	}
	if *malware {
		return toolutil.EmojiWarning + " detected"
	}
	return toolutil.EmojiSuccess + " clear"
}

// FormatExportMarkdown renders a dependency list export status as the card of
// one object.
func FormatExportMarkdown(e ExportOutput) string {
	var sb strings.Builder
	c := toolutil.NewCard(&sb, "Dependency List Export")
	c.Int("ID", e.ID)
	c.Field("Status", e.Status)
	c.Bool("Finished", e.HasFinished)
	c.Field("Export Type", e.ExportType)
	c.Time("Expires", e.ExpiresAt)
	c.Field("Self", e.Self)
	c.Field("Download", e.Download)
	c.End("Use `dependency.export_download` once it has finished. A failed export has nothing to download")
	return sb.String()
}

// FormatDownloadMarkdown renders the downloaded export content as Markdown.
//
// The content is in whichever format the export was created in: a CycloneDX
// SBOM for a pipeline's export or a project's cyclonedx_1_6_json, a JSON
// object for a project's dependency_list, a JSON array for a group's
// json_array, or CSV for either namespace. The download answers with the bytes
// alone, so the fence is labeled by what the content is: JSON when it opens as
// a JSON object or array, CSV otherwise, since CSV is the one format of the
// five that opens with neither.
func FormatDownloadMarkdown(d DownloadOutput) string {
	var sb strings.Builder
	c := toolutil.NewCard(&sb, "Dependency List Export")
	// The export names every component of the project, and those names come
	// out of the project's own dependency files. Neither JSON escaping nor CSV
	// quoting touches a backtick, so a dependency named with a run of three
	// would close a three-backtick fence and put the rest of the document at
	// the top level of the response; the card sizes the fence to the body.
	content := strings.TrimSpace(d.Content)
	if content == "" {
		c.Note("GitLab returned no content for this export.")
		return sb.String()
	}
	language := "csv"
	if strings.HasPrefix(content, "{") || strings.HasPrefix(content, "[") {
		language = "json"
	}
	c.Fence("", language, d.Content)
	return sb.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatExportMarkdown)
	toolutil.RegisterMarkdown(FormatDownloadMarkdown)
}
