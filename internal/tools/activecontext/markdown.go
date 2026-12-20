// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package activecontext

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The action IDs the cards and tables below point to.
const (
	actionConnectionList     = "admin.active_context_connection_list"
	actionConnectionActivate = "admin.active_context_connection_activate"
	actionDeadQueueReplay    = "admin.active_context_dead_queue_replay"
)

// The timestamp labels the connection, collection and namespace cards share.
const (
	labelCreatedAt = "Created At"
	labelUpdatedAt = "Updated At"
)

// FormatConnectionListMarkdown renders the ActiveContext connections as a
// table.
func FormatConnectionListMarkdown(out ConnectionListOutput) string {
	if len(out.Connections) == 0 {
		return toolutil.EmptyMessage("ActiveContext connections")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "ActiveContext Connections", len(out.Connections), toolutil.PaginationOutput{})
	sb.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Adapter", "Prefix", "Active", "Created"))
	for _, c := range out.Connections {
		sb.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(c.ID, 10),
			toolutil.EscapeMdTableCell(c.Name),
			toolutil.EscapeMdTableCell(c.AdapterClass),
			toolutil.EscapeMdTableCell(c.Prefix),
			toolutil.BoolEmoji(c.Active),
			toolutil.FormatTime(c.CreatedAt),
		))
	}
	toolutil.WriteListFooter(&sb, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionConnectionActivate, "make another connection the active one"))
	return sb.String()
}

// FormatConnectionMarkdown renders one connection as the card of one object.
func FormatConnectionMarkdown(c Connection) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "ActiveContext Connection "+c.Name)
	card.Int("ID", c.ID)
	card.Field("Name", c.Name)
	card.Code("Adapter", c.AdapterClass)
	card.Code("Prefix", c.Prefix)
	card.Bool("Active", c.Active)
	card.Time(labelCreatedAt, c.CreatedAt)
	card.Time(labelUpdatedAt, c.UpdatedAt)
	card.End(toolutil.HintAction(actionConnectionList, "see every connection and which one is active"))
	return b.String()
}

// FormatCollectionMarkdown renders one collection as the card of one object,
// with its options sorted by name.
func FormatCollectionMarkdown(c Collection) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "ActiveContext Collection "+c.Name)
	card.Int("ID", c.ID)
	card.Code("Name", c.Name)
	card.Int("Connection ID", c.ConnectionID)
	if len(c.Options) > 0 {
		options := card.Sub("Options")
		names := make([]string, 0, len(c.Options))
		for name := range c.Options {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			options.Field(name, fmt.Sprint(c.Options[name]))
		}
	}
	card.Time(labelCreatedAt, c.CreatedAt)
	card.Time(labelUpdatedAt, c.UpdatedAt)
	card.End(toolutil.HintAction(actionConnectionList, "see the connection the collection belongs to"))
	return b.String()
}

// FormatEnabledNamespaceMarkdown renders one namespace enabled for semantic
// code search as the card of one object.
func FormatEnabledNamespaceMarkdown(n EnabledNamespace) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "ActiveContext Enabled Namespace "+strconv.FormatInt(n.NamespaceID, 10))
	card.Int("ID", n.ID)
	card.Int("Namespace ID", n.NamespaceID)
	card.Int("Connection ID", n.ConnectionID)
	card.Field("State", n.State)
	card.Time(labelCreatedAt, n.CreatedAt)
	card.Time(labelUpdatedAt, n.UpdatedAt)
	card.End(toolutil.HintAction(actionConnectionList, "see the connection the namespace is indexed on"))
	return b.String()
}

// FormatDeadQueueClearMarkdown renders how many items the dead queue lost as
// the card of one object.
func FormatDeadQueueClearMarkdown(out DeadQueueClearOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "ActiveContext Dead Queue Cleared")
	card.Int("Cleared", out.Cleared)
	card.End()
	return b.String()
}

// FormatDeadQueueReplayMarkdown renders GitLab's answer to a replay as the
// card of one object.
func FormatDeadQueueReplayMarkdown(out DeadQueueReplayOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "ActiveContext Dead Queue Replay")
	card.Code("Target queue", out.TargetQueue)
	card.Bool("Enqueued", out.Enqueued)
	card.Count("Task ID", out.TaskID)
	if !out.Enqueued {
		card.Note("The dead queue held nothing to replay, so no task was enqueued.")
	}
	card.End(toolutil.HintAction(actionDeadQueueReplay, "replay into another queue"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatConnectionListMarkdown)
	toolutil.RegisterMarkdown(FormatConnectionMarkdown)
	toolutil.RegisterMarkdown(FormatCollectionMarkdown)
	toolutil.RegisterMarkdown(FormatEnabledNamespaceMarkdown)
	toolutil.RegisterMarkdown(FormatDeadQueueClearMarkdown)
	toolutil.RegisterMarkdown(FormatDeadQueueReplayMarkdown)
}
