// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dbmigrations

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatMarkMarkdown renders the result of marking a migration as the card of
// one object.
//
// It used to write "**Status**: %s | **Version**: %d" as a bare paragraph,
// which put the status into a line the card escaped nothing in: a status
// carrying a tag reached the page as markup, and one carrying a line break
// added a heading or a list item of its own.
func FormatMarkMarkdown(out MarkOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Mark Migration")
	c.Field("Status", out.Status)
	c.Int("Version", out.Version)
	c.End("Verify overall migration state in the GitLab admin area (no list action is exposed here)")
	return b.String()
}

// The action IDs the cards and tables below point to.
const (
	actionMigrationGet    = "admin.batched_background_migration_get"
	actionMigrationList   = "admin.batched_background_migration_list"
	actionOperationGet    = "admin.batched_background_operation_get"
	actionOperationList   = "admin.batched_background_operation_list"
	actionDictionaryGet   = "admin.db_dictionary_table_get"
	actionMigrationMark   = "admin.db_migration_mark"
	actionDictionaryTable = "admin.db_dictionary_table_list"
)

// labelJobClass heads the job class in the migration and operation tables
// and cards.
const labelJobClass = "Job Class"

// FormatPendingMarkdown renders a database's pending migrations as a table,
// and as a card saying every migration has run when none is pending.
func FormatPendingMarkdown(out PendingOutput) string {
	if len(out.PendingMigrations) == 0 {
		var b strings.Builder
		c := toolutil.NewCard(&b, "Pending Migrations")
		c.Field("Database", out.Database)
		c.Int("Total Pending", int64(out.TotalPending))
		c.Note("Every migration of the database has run.")
		c.End()
		return b.String()
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Pending Migrations", len(out.PendingMigrations), toolutil.PaginationOutput{})
	sb.WriteString(toolutil.MarkdownTableHeader("Version", "Name", "Filename", "Status"))
	for _, m := range out.PendingMigrations {
		sb.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(m.Version, 10),
			toolutil.EscapeMdTableCell(m.Name),
			toolutil.EscapeMdTableCell(m.Filename),
			toolutil.EscapeMdTableCell(m.Status),
		))
	}
	toolutil.WriteListFooter(&sb, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionMigrationMark, "mark a failing migration judged safe to skip as run"))
	return sb.String()
}

// FormatDictionaryListMarkdown renders a database's dictionary tables as a
// table.
func FormatDictionaryListMarkdown(out DictionaryListOutput) string {
	if len(out.Tables) == 0 {
		return toolutil.EmptyMessage("dictionary tables")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Dictionary Tables", len(out.Tables), toolutil.PaginationOutput{})
	sb.WriteString(toolutil.MarkdownTableHeader("Table", "Size", "Feature Categories"))
	for _, table := range out.Tables {
		sb.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(table.TableName),
			toolutil.EscapeMdTableCell(table.TableSize),
			toolutil.EscapeMdTableCell(strings.Join(table.FeatureCategories, ", ")),
		))
	}
	toolutil.WriteListFooter(&sb, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionDictionaryGet, "read one table's entry"))
	return sb.String()
}

// FormatDictionaryTableMarkdown renders one dictionary table as the card of
// one object.
func FormatDictionaryTableMarkdown(table DictionaryTable) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Dictionary Table "+table.TableName)
	c.Code("Table", table.TableName)
	c.Field("Size", table.TableSize)
	c.Field("Feature Categories", strings.Join(table.FeatureCategories, ", "))
	c.End(toolutil.HintAction(actionDictionaryTable, "see the other tables of the database"))
	return b.String()
}

// FormatBatchedMigrationListMarkdown renders batched background migrations
// as a table.
func FormatBatchedMigrationListMarkdown(out BatchedMigrationListOutput) string {
	if len(out.Migrations) == 0 {
		return toolutil.EmptyMessage("batched background migrations")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Batched Background Migrations", len(out.Migrations), toolutil.PaginationOutput{})
	sb.WriteString(toolutil.MarkdownTableHeader("ID", labelJobClass, "Table", "Status", "Progress"))
	for _, m := range out.Migrations {
		sb.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(m.ID, 10),
			toolutil.EscapeMdTableCell(m.JobClassName),
			toolutil.EscapeMdTableCell(m.TableName),
			toolutil.EscapeMdTableCell(m.Status),
			progressCell(m.Progress),
		))
	}
	toolutil.WriteListFooter(&sb, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionMigrationGet, "read one migration with its estimate"))
	return sb.String()
}

// FormatBatchedMigrationMarkdown renders one batched background migration as
// the card of one object.
func FormatBatchedMigrationMarkdown(m BatchedMigration) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Batched Background Migration #%d", m.ID))
	c.Int("ID", m.ID)
	c.Code(labelJobClass, m.JobClassName)
	c.Code("Table", m.TableName)
	c.Code("Column", m.ColumnName)
	c.Field("Status", m.Status)
	c.Field("Progress", progressCell(m.Progress))
	c.Field("Estimated Time Remaining", m.EstimatedTimeRemaining)
	c.Time("Created At", m.CreatedAt)
	c.End(toolutil.HintAction(actionMigrationList, "see the database's other batched background migrations"))
	return b.String()
}

// progressCell renders a migration's completion percentage, and a dash for
// one GitLab cannot estimate.
func progressCell(progress *float64) string {
	if progress == nil {
		return "-"
	}
	return strconv.FormatFloat(*progress, 'f', -1, 64) + "%"
}

// FormatBatchedOperationListMarkdown renders batched background operations
// as a table.
func FormatBatchedOperationListMarkdown(out BatchedOperationListOutput) string {
	if len(out.Operations) == 0 {
		return toolutil.EmptyMessage("batched background operations")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Batched Background Operations", len(out.Operations), toolutil.PaginationOutput{})
	sb.WriteString(toolutil.MarkdownTableHeader("ID", labelJobClass, "Table", "Status", "Finished At"))
	for _, op := range out.Operations {
		sb.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(op.ID),
			toolutil.EscapeMdTableCell(op.JobClassName),
			toolutil.EscapeMdTableCell(op.TableName),
			toolutil.EscapeMdTableCell(op.Status),
			toolutil.FormatTime(op.FinishedAt),
		))
	}
	toolutil.WriteListFooter(&sb, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionOperationGet, "read one operation, passing the trailing number of its ID"))
	return sb.String()
}

// FormatBatchedOperationMarkdown renders one batched background operation
// as the card of one object.
func FormatBatchedOperationMarkdown(op BatchedOperation) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Batched Background Operation "+op.ID)
	c.Code("ID", op.ID)
	c.Int("Partition", op.Partition)
	c.Code(labelJobClass, op.JobClassName)
	c.Code("Table", op.TableName)
	c.Code("Column", op.ColumnName)
	c.Field("Status", op.Status)
	c.Time("Created At", op.CreatedAt)
	c.Time("Started At", op.StartedAt)
	c.Time("Finished At", op.FinishedAt)
	c.Time("On Hold Until", op.OnHoldUntil)
	c.End(toolutil.HintAction(actionOperationList, "see the database's other batched background operations"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatMarkMarkdown)
	toolutil.RegisterMarkdown(FormatPendingMarkdown)
	toolutil.RegisterMarkdown(FormatDictionaryListMarkdown)
	toolutil.RegisterMarkdown(FormatDictionaryTableMarkdown)
	toolutil.RegisterMarkdown(FormatBatchedMigrationListMarkdown)
	toolutil.RegisterMarkdown(FormatBatchedMigrationMarkdown)
	toolutil.RegisterMarkdown(FormatBatchedOperationListMarkdown)
	toolutil.RegisterMarkdown(FormatBatchedOperationMarkdown)
}
