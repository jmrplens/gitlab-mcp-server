// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the tables and cards of the advanced search and
// Knowledge Graph actions: what each shows, the empty lists, and the escaping
// of the values GitLab authored.
package searchadmin

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestFormatMigrationListMarkdown_RowsAndEmptyList holds the migration table
// to a row per migration, its name escaped, and to the empty message.
func TestFormatMigrationListMarkdown_RowsAndEmptyList(t *testing.T) {
	md := FormatMigrationListMarkdown(MigrationListOutput{Migrations: []Migration{{Version: 20230427555555, Name: "Backfill|X", Completed: true}}})
	row := "| 20230427555555 | Backfill&#124;X | " + toolutil.EmojiSuccess + " | " + toolutil.EmojiCross + " |"
	if !strings.Contains(md, row) || !strings.Contains(md, actionMigrationGet) {
		t.Errorf("table lacks %q or %q:\n%s", row, actionMigrationGet, md)
	}
	if empty := FormatMigrationListMarkdown(MigrationListOutput{}); empty != toolutil.EmptyMessage("advanced search migrations") {
		t.Errorf("empty = %q", empty)
	}
}

// TestFormatMigrationMarkdown_StateInKeyOrder holds the migration card to
// its stored state, sorted by key, and leaves the section out when nothing
// is stored.
func TestFormatMigrationMarkdown_StateInKeyOrder(t *testing.T) {
	md := FormatMigrationMarkdown(Migration{Version: 1, Name: "Backfill", MigrationState: map[string]any{"z": 2, "a": "task"}})
	if first, second := strings.Index(md, "**a**"), strings.Index(md, "**z**"); first < 0 || second < first {
		t.Errorf("state out of order:\n%s", md)
	}
	if !strings.Contains(md, actionMigrationList) {
		t.Errorf("card lacks its next step:\n%s", md)
	}
	if plain := FormatMigrationMarkdown(Migration{Version: 1, Name: "Backfill"}); strings.Contains(plain, "Migration State") {
		t.Errorf("card without state shows the section:\n%s", plain)
	}
}

// TestFormatKGMarkdown_TableCardAndEmptyList holds the Knowledge Graph table
// and card to the namespace GitLab answered, and the table to the empty
// message.
func TestFormatKGMarkdown_TableCardAndEmptyList(t *testing.T) {
	list := FormatKGNamespaceListMarkdown(KGNamespaceListOutput{Namespaces: []KGNamespace{{ID: 1, RootNamespaceID: 8}}})
	if !strings.Contains(list, "| 1 | 8 |") || !strings.Contains(list, actionKGDisable) {
		t.Errorf("table:\n%s", list)
	}
	if empty := FormatKGNamespaceListMarkdown(KGNamespaceListOutput{}); empty != toolutil.EmptyMessage("Knowledge Graph namespaces") {
		t.Errorf("empty = %q", empty)
	}
	card := FormatKGNamespaceMarkdown(KGNamespace{ID: 1, RootNamespaceID: 8})
	if !strings.Contains(card, "Root Namespace ID") || !strings.Contains(card, actionKGList) {
		t.Errorf("card:\n%s", card)
	}
}

// TestFormatRolloutMarkdown_JobOrNone_SaysWhichItWas holds the card to the
// job ID, and to saying that nothing changed when GitLab queued no job.
func TestFormatRolloutMarkdown_JobOrNone_SaysWhichItWas(t *testing.T) {
	if md := FormatRolloutMarkdown(RolloutOutput{JobID: "abc"}); !strings.Contains(md, "`abc`") || !strings.Contains(md, "Job Queued") {
		t.Errorf("markdown = %s", md)
	}
	if md := FormatRolloutMarkdown(RolloutOutput{}); !strings.Contains(md, "queued no job") || strings.Contains(md, "Job Queued") {
		t.Errorf("markdown without a job = %s", md)
	}
}
