// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package searchadmin

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The action IDs the cards and tables below point to.
const (
	actionMigrationGet  = "admin.search_migration_get"
	actionMigrationList = "admin.search_migration_list"
	actionKGList        = "admin.knowledge_graph_namespace_list"
	actionKGDisable     = "admin.knowledge_graph_namespace_disable"
)

// FormatMigrationListMarkdown renders the advanced search migrations as a
// table.
func FormatMigrationListMarkdown(out MigrationListOutput) string {
	if len(out.Migrations) == 0 {
		return toolutil.EmptyMessage("advanced search migrations")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Advanced Search Migrations", len(out.Migrations), toolutil.PaginationOutput{})
	sb.WriteString(toolutil.MarkdownTableHeader("Version", "Name", "Completed", "Obsolete", "Started", "Completed At"))
	for _, m := range out.Migrations {
		sb.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(m.Version, 10),
			toolutil.EscapeMdTableCell(m.Name),
			toolutil.BoolEmoji(m.Completed),
			toolutil.BoolEmoji(m.Obsolete),
			toolutil.FormatTime(m.StartedAt),
			toolutil.FormatTime(m.CompletedAt),
		))
	}
	toolutil.WriteListFooter(&sb, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionMigrationGet, "read one migration with its stored state"))
	return sb.String()
}

// FormatMigrationMarkdown renders one advanced search migration as the card
// of one object, with its stored state sorted by key.
func FormatMigrationMarkdown(m Migration) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Advanced Search Migration "+m.Name)
	c.Int("Version", m.Version)
	c.Field("Name", m.Name)
	c.Bool("Completed", m.Completed)
	c.Bool("Obsolete", m.Obsolete)
	c.Time("Started At", m.StartedAt)
	c.Time("Completed At", m.CompletedAt)
	if len(m.MigrationState) > 0 {
		state := c.Sub("Migration State")
		keys := make([]string, 0, len(m.MigrationState))
		for key := range m.MigrationState {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			state.Field(key, fmt.Sprint(m.MigrationState[key]))
		}
	}
	c.End(toolutil.HintAction(actionMigrationList, "see every advanced search migration"))
	return b.String()
}

// FormatRolloutMarkdown renders the job GitLab queued for a rollout or a
// rollback as the card of one object. Both directions answer the same
// output, so the heading names neither. Without a job the card says that
// nothing changed, which is what GitLab 19.7 and newer answer.
func FormatRolloutMarkdown(out RolloutOutput) string {
	var b strings.Builder
	if out.JobID == "" {
		c := toolutil.NewCard(&b, "Elasticsearch Namespace Indexing Unchanged")
		c.Note("GitLab accepted the request and queued no job: from 19.7 this deprecated route does nothing.")
		c.End()
		return b.String()
	}
	c := toolutil.NewCard(&b, "Elasticsearch Namespace Indexing Job Queued")
	c.Code("Job ID", out.JobID)
	c.End()
	return b.String()
}

// FormatKGNamespaceListMarkdown renders the namespaces the Knowledge Graph
// indexes as a table.
func FormatKGNamespaceListMarkdown(out KGNamespaceListOutput) string {
	if len(out.Namespaces) == 0 {
		return toolutil.EmptyMessage("Knowledge Graph namespaces")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Knowledge Graph Namespaces", len(out.Namespaces), toolutil.PaginationOutput{})
	sb.WriteString(toolutil.MarkdownTableHeader("ID", "Root Namespace ID", "Enabled"))
	for _, n := range out.Namespaces {
		sb.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(n.ID, 10),
			strconv.FormatInt(n.RootNamespaceID, 10),
			toolutil.FormatTime(n.CreatedAt),
		))
	}
	toolutil.WriteListFooter(&sb, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionKGDisable, "stop indexing one of them"))
	return sb.String()
}

// FormatKGNamespaceMarkdown renders one namespace the Knowledge Graph
// indexes as the card of one object.
func FormatKGNamespaceMarkdown(n KGNamespace) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Knowledge Graph Namespace "+strconv.FormatInt(n.RootNamespaceID, 10))
	c.Int("ID", n.ID)
	c.Int("Root Namespace ID", n.RootNamespaceID)
	c.Time("Enabled At", n.CreatedAt)
	c.End(toolutil.HintAction(actionKGList, "see every namespace the Knowledge Graph indexes"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatMigrationListMarkdown)
	toolutil.RegisterMarkdown(FormatMigrationMarkdown)
	toolutil.RegisterMarkdown(FormatRolloutMarkdown)
	toolutil.RegisterMarkdown(FormatKGNamespaceListMarkdown)
	toolutil.RegisterMarkdown(FormatKGNamespaceMarkdown)
}
