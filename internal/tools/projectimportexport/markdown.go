// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projectimportexport

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatScheduleExportMarkdown renders the one sentence a scheduled export
// answers with. The sentence is this package's own literal; the cell escaper
// is idempotent over it and is what keeps the line one line whatever a later
// GitLab-authored message holds.
func FormatScheduleExportMarkdown(out ScheduleExportOutput) *mcp.CallToolResult {
	if out.Message == "" {
		return nil
	}
	return toolutil.ToolResultWithMarkdown(toolutil.EscapeMdTableCell(out.Message) + "\n")
}

// FormatExportStatusMarkdown renders an export's status as a card: the
// project's identity, the status GitLab reports and the two addresses the
// archive is reachable at when the export has finished.
func FormatExportStatusMarkdown(out ExportStatusOutput) *mcp.CallToolResult {
	if out.ID == 0 {
		return nil
	}
	var b strings.Builder
	c := statusCard(&b, "Export Status", out.Name, out.ID, out.PathWithNamespace)
	c.Field("Status", out.ExportStatus)
	c.Link("API URL", "", out.APIURL)
	c.Link("Web URL", "", out.WebURL)
	c.End(toolutil.HintAction(actionExportDownload, "download the archive once the export status is 'finished'"))
	return toolutil.ToolResultWithMarkdown(b.String())
}

// FormatImportStatusMarkdown renders an import's status as a card, with
// GitLab's own failure text when the import failed.
func FormatImportStatusMarkdown(out ImportStatusOutput) *mcp.CallToolResult {
	if out.ID == 0 {
		return nil
	}
	var b strings.Builder
	c := statusCard(&b, "Import Status", out.Name, out.ID, out.PathWithNamespace)
	c.Field("Status", out.ImportStatus)
	c.Field("Type", out.ImportType)
	c.Code("Correlation ID", out.CorrelationID)
	c.Text("Error", out.ImportError)
	if len(out.FailedRelations) > 0 {
		t := c.Table("Failed Relations", "Relation", "Line", "Exception", "Source", "Failed At")
		for _, r := range out.FailedRelations {
			t.Row(
				toolutil.EscapeMdTableCell(r.RelationName),
				strconv.FormatInt(r.LineNumber, 10),
				toolutil.EscapeMdTableCell(r.ExceptionClass),
				toolutil.EscapeMdTableCell(r.Source),
				toolutil.FormatTime(r.CreatedAt),
			)
		}
	}
	// A GitHub import counts what it has fetched and what it has imported, per
	// object type, and has counted nothing at its start.
	if len(out.Stats.Fetched)+len(out.Stats.Imported) > 0 {
		t := c.Table("Import Statistics", "Stage", "Object", "Count")
		importStatsRows(t, "fetched", out.Stats.Fetched)
		importStatsRows(t, "imported", out.Stats.Imported)
	}
	c.End("Monitor import progress by checking status periodically")
	return toolutil.ToolResultWithMarkdown(b.String())
}

// importStatsRows writes one stage's counts, sorted so the table reads the same
// on every call.
func importStatsRows(t *toolutil.CardTable, stage string, counts map[string]int64) {
	for _, object := range slices.Sorted(maps.Keys(counts)) {
		t.Row(stage, toolutil.EscapeMdTableCell(object), strconv.FormatInt(counts[object], 10))
	}
}

// statusCard opens the card both status answers share: the title names which
// of the two it is, and the project's name, id and path identify what the
// status is about.
func statusCard(b *strings.Builder, title, name string, id int64, path string) *toolutil.Card {
	// The title is a literal at both call sites; the project's name and path
	// are what whoever created it chose.
	c := toolutil.NewCard(b, title+": "+name)
	c.Int("ID", id)
	c.Field("Path", path)
	return c
}

// FormatExportDownloadMarkdown renders the one line a downloaded archive
// answers with: the size, and where the bytes are.
func FormatExportDownloadMarkdown(out ExportDownloadOutput) *mcp.CallToolResult {
	if out.SizeBytes == 0 {
		return nil
	}
	return toolutil.ToolResultWithMarkdown(fmt.Sprintf("Export archive downloaded: %d bytes (base64-encoded in content_base64 field)", out.SizeBytes))
}

// FormatMessageMarkdown renders the message GitLab acknowledged an
// asynchronous request with.
func FormatMessageMarkdown(out MessageOutput) *mcp.CallToolResult {
	if out.Message == "" {
		return nil
	}
	var b strings.Builder
	c := toolutil.NewCard(&b, "Relations Export")
	c.Field("Message", out.Message)
	c.End(toolutil.HintAction(actionRelationsExportStatus, "read each relation's export status until it is finished"))
	return toolutil.ToolResultWithMarkdown(b.String())
}

// FormatRelationsExportStatusMarkdown renders the export status of each
// relation as one table.
func FormatRelationsExportStatusMarkdown(out RelationsExportStatusOutput) *mcp.CallToolResult {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Relations Export Status")
	if len(out.Relations) == 0 {
		c.Note("No relation has been exported by the caller.")
	} else {
		t := c.Table("", "Relation", "Status", "Batches", "Objects", "Updated", "Error")
		for _, r := range out.Relations {
			t.Row(
				toolutil.EscapeMdTableCell(r.Relation),
				toolutil.EscapeMdTableCell(r.Status),
				strconv.FormatInt(r.BatchesCount, 10),
				strconv.FormatInt(r.TotalObjectsCount, 10),
				toolutil.FormatTime(r.UpdatedAt),
				toolutil.EscapeMdTableCell(r.Error),
			)
		}
	}
	c.End(toolutil.HintAction(actionRelationsExportDownload, "download a relation whose status is finished"))
	return toolutil.ToolResultWithMarkdown(b.String())
}

// FormatRelationImportMarkdown renders the relation import a request
// started.
func FormatRelationImportMarkdown(out RelationImportOutput) *mcp.CallToolResult {
	if out.ID == 0 {
		return nil
	}
	var b strings.Builder
	c := toolutil.NewCard(&b, "Relation Import "+strconv.FormatInt(out.ID, 10))
	c.Field("Project", out.ProjectPath)
	c.Field("Relation", out.Relation)
	c.Field("Status", out.Status)
	c.Time("Created", out.CreatedAt)
	c.End(toolutil.HintAction(actionRelationImportStatus, "read the import's progress"))
	return toolutil.ToolResultWithMarkdown(b.String())
}

// FormatRelationImportListMarkdown renders a project's relation imports as
// one table.
func FormatRelationImportListMarkdown(out RelationImportListOutput) *mcp.CallToolResult {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Relation Imports")
	if len(out.Imports) == 0 {
		c.Note("The project has no relation import.")
	} else {
		t := c.Table("", "ID", "Relation", "Status", "Updated")
		for _, i := range out.Imports {
			t.Row(strconv.FormatInt(i.ID, 10), toolutil.EscapeMdTableCell(i.Relation), toolutil.EscapeMdTableCell(i.Status), toolutil.FormatTime(i.UpdatedAt))
		}
	}
	c.End()
	return toolutil.ToolResultWithMarkdown(b.String())
}

func init() {
	toolutil.RegisterMarkdownResult(FormatMessageMarkdown)
	toolutil.RegisterMarkdownResult(FormatRelationsExportStatusMarkdown)
	toolutil.RegisterMarkdownResult(FormatRelationImportMarkdown)
	toolutil.RegisterMarkdownResult(FormatRelationImportListMarkdown)
	toolutil.RegisterMarkdownResult(FormatScheduleExportMarkdown)
	toolutil.RegisterMarkdownResult(FormatExportStatusMarkdown)
	toolutil.RegisterMarkdownResult(FormatExportDownloadMarkdown)
	toolutil.RegisterMarkdownResult(FormatImportStatusMarkdown)
}
