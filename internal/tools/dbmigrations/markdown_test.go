// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the cards and tables of the database maintenance
// actions: what each shows, the empty answers, and the escaping of the values
// GitLab authored.
package dbmigrations

import (
	"strings"
	"testing"
)

// TestFormatPendingMarkdown_TableOrCurrentSchema holds the pending view to a
// row per migration, and to a card saying every migration has run when none is
// pending.
func TestFormatPendingMarkdown_TableOrCurrentSchema(t *testing.T) {
	md := FormatPendingMarkdown(PendingOutput{Database: "main", TotalPending: 1, PendingMigrations: []PendingMigration{
		{Version: 20261201000000, Name: "Add|Thing", Filename: "x.rb", Status: "pending"},
	}})
	if !strings.Contains(md, "| 20261201000000 | Add&#124;Thing | x.rb | pending |") || !strings.Contains(md, actionMigrationMark) {
		t.Errorf("markdown = %s", md)
	}
	current := FormatPendingMarkdown(PendingOutput{Database: "main", PendingMigrations: []PendingMigration{}})
	if !strings.Contains(current, "Every migration of the database has run") || !strings.Contains(current, "**Total Pending**: 0") {
		t.Errorf("current schema markdown = %s", current)
	}
}

// TestFormatDictionaryMarkdown_ListAndCard holds the dictionary table and
// card to the fields they show, and the list to its empty message.
func TestFormatDictionaryMarkdown_ListAndCard(t *testing.T) {
	table := DictionaryTable{TableName: "projects", TableSize: "large", FeatureCategories: []string{"groups_and_projects", "source_code"}}
	list := FormatDictionaryListMarkdown(DictionaryListOutput{Tables: []DictionaryTable{table}})
	if !strings.Contains(list, "| projects | large | groups_and_projects, source_code |") {
		t.Errorf("list = %s", list)
	}
	card := FormatDictionaryTableMarkdown(table)
	if !strings.Contains(card, "`projects`") || !strings.Contains(card, "large") || !strings.Contains(card, actionDictionaryTable) {
		t.Errorf("card = %s", card)
	}
	if empty := FormatDictionaryListMarkdown(DictionaryListOutput{}); !strings.Contains(empty, "No dictionary tables found") {
		t.Errorf("empty = %s", empty)
	}
}

// TestFormatBatchedMarkdown_MigrationsAndOperations holds the four batched
// views to their fields, a migration GitLab cannot estimate to a dash, and
// the lists to their empty messages.
func TestFormatBatchedMarkdown_MigrationsAndOperations(t *testing.T) {
	progress := 42.25
	migration := BatchedMigration{ID: 12, JobClassName: "Copy", TableName: "events", ColumnName: "id", Status: "active", Progress: &progress, EstimatedTimeRemaining: "1 day"}
	if md := FormatBatchedMigrationListMarkdown(BatchedMigrationListOutput{Migrations: []BatchedMigration{migration, {ID: 13, Status: "finished"}}}); !strings.Contains(md, "| 12 | Copy | events | active | 42.25% |") || !strings.Contains(md, "| 13 |  |  | finished | - |") {
		t.Errorf("migration list = %s", md)
	}
	if md := FormatBatchedMigrationMarkdown(migration); !strings.Contains(md, "#12") || !strings.Contains(md, "1 day") || !strings.Contains(md, actionMigrationList) {
		t.Errorf("migration card = %s", md)
	}
	operation := BatchedOperation{ID: "cell_local:1:1", Partition: 1, JobClassName: "Users", TableName: "emails", ColumnName: "id", Status: "finished", FinishedAt: "2026-12-04T10:00:12Z"}
	if md := FormatBatchedOperationListMarkdown(BatchedOperationListOutput{Operations: []BatchedOperation{operation}}); !strings.Contains(md, "| cell_local:1:1 | Users | emails | finished |") || !strings.Contains(md, actionOperationGet) {
		t.Errorf("operation list = %s", md)
	}
	if md := FormatBatchedOperationMarkdown(operation); !strings.Contains(md, "`cell_local:1:1`") || !strings.Contains(md, "**Partition**: 1") || !strings.Contains(md, actionOperationList) {
		t.Errorf("operation card = %s", md)
	}
	if md := FormatBatchedMigrationListMarkdown(BatchedMigrationListOutput{}); !strings.Contains(md, "No batched background migrations found") {
		t.Errorf("empty migrations = %s", md)
	}
	if md := FormatBatchedOperationListMarkdown(BatchedOperationListOutput{}); !strings.Contains(md, "No batched background operations found") {
		t.Errorf("empty operations = %s", md)
	}
}
