// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the table and cards of the ActiveContext actions:
// what each shows, the empty list, a replay that enqueued nothing, and the
// escaping of the values GitLab authored.
package activecontext

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestFormatConnectionListMarkdown_RowsAndEmptyList holds the table to a row
// per connection, with GitLab's values escaped, and to the empty message.
func TestFormatConnectionListMarkdown_RowsAndEmptyList(t *testing.T) {
	md := FormatConnectionListMarkdown(ConnectionListOutput{Connections: []Connection{
		{ID: 3, Name: "elastic|x", AdapterClass: "Adapter", Prefix: "gitlab", Active: true},
	}})
	if missing := missingFrom(md, "| 3 | elastic&#124;x | Adapter | gitlab |", toolutil.EmojiSuccess, actionConnectionActivate); len(missing) > 0 {
		t.Errorf("table lacks %q:\n%s", missing, md)
	}
	if empty := FormatConnectionListMarkdown(ConnectionListOutput{}); empty != toolutil.EmptyMessage("ActiveContext connections") {
		t.Errorf("empty = %q", empty)
	}
}

// TestFormatCards_ShowWhatGitLabAnswered holds each card to the values of
// the object it renders and to the next step it names.
func TestFormatCards_ShowWhatGitLabAnswered(t *testing.T) {
	tests := []struct {
		name string
		md   string
		want []string
	}{
		{
			name: "connection", md: FormatConnectionMarkdown(Connection{ID: 3, Name: "elastic", AdapterClass: "Adapter", Prefix: "gitlab", Active: true}),
			want: []string{"elastic", "`Adapter`", "`gitlab`", toolutil.EmojiSuccess, actionConnectionList},
		},
		{
			name: "collection", md: FormatCollectionMarkdown(Collection{ID: 1, Name: "code", ConnectionID: 3, Options: map[string]any{"queue_shard_limit": 1000, "queue_shard_count": 24}}),
			want: []string{"`code`", "Connection ID", "queue_shard_count", "24", "1000", actionConnectionList},
		},
		{
			name: "enabled namespace", md: FormatEnabledNamespaceMarkdown(EnabledNamespace{ID: 5, NamespaceID: 9970, ConnectionID: 3, State: "ready"}),
			want: []string{"9970", "ready", actionConnectionList},
		},
		{
			name: "dead queue clear", md: FormatDeadQueueClearMarkdown(DeadQueueClearOutput{Cleared: 0}),
			want: []string{"Cleared", "0"},
		},
		{
			name: "replay enqueued", md: FormatDeadQueueReplayMarkdown(DeadQueueReplayOutput{Enqueued: true, TargetQueue: "retry_queue", TaskID: 12}),
			want: []string{"`retry_queue`", "12", actionDeadQueueReplay},
		},
		{
			name: "replay of nothing", md: FormatDeadQueueReplayMarkdown(DeadQueueReplayOutput{TargetQueue: "code"}),
			want: []string{"`code`", toolutil.EmojiCross, "held nothing"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.want {
				if !strings.Contains(tt.md, want) {
					t.Errorf("card lacks %q:\n%s", want, tt.md)
				}
			}
		})
	}
}

// missingFrom returns the wanted fragments text does not contain.
func missingFrom(text string, wants ...string) []string {
	var missing []string
	for _, want := range wants {
		if !strings.Contains(text, want) {
			missing = append(missing, want)
		}
	}
	return missing
}

// TestFormatCollectionMarkdown_NoOptions_WritesNoSection holds the card of a
// collection with no options to the collection alone.
func TestFormatCollectionMarkdown_NoOptions_WritesNoSection(t *testing.T) {
	if md := FormatCollectionMarkdown(Collection{ID: 1, Name: "code"}); strings.Contains(md, "Options") || !strings.Contains(md, "`code`") {
		t.Errorf("card = %s, want the collection with no options section", md)
	}
}

// TestFormatCollectionMarkdown_OptionsInNameOrder holds the options to the
// order of their names, so the card reads the same on every call.
func TestFormatCollectionMarkdown_OptionsInNameOrder(t *testing.T) {
	md := FormatCollectionMarkdown(Collection{Name: "code", Options: map[string]any{"b": 2, "a": 1}})
	if first, second := strings.Index(md, "**a**"), strings.Index(md, "**b**"); first < 0 || second < first {
		t.Errorf("options out of order:\n%s", md)
	}
}
