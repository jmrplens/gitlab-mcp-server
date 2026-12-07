// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the thread and note formatters of the three
// scopes: each names its own scope's actions in its next steps, and a page
// names its successor's page_token.
package workitemdiscussions

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestFormatMarkdown_EachScope_NamesItsOwnActions holds the nine formatters
// to their content and to next steps naming their own scope's actions.
func TestFormatMarkdown_EachScope_NamesItsOwnActions(t *testing.T) {
	note := toolutil.DiscussionThreadNoteOutput{ID: 21, Body: "first", Author: &toolutil.NoteUserOutput{Username: "root"}, Resolvable: true}
	thread := toolutil.DiscussionThreadOutput{ID: threadID, Resolvable: true, Notes: []*toolutil.DiscussionThreadNoteOutput{&note}}
	page := toolutil.PaginationOutput{NextPageToken: "https://gitlab.example.com/api/v4/x?cursor=abc", HasMore: true}
	tests := []struct {
		name          string
		got           string
		want, wantNot []string
	}{
		{
			name: "project thread", got: FormatMarkdown(Output(thread)),
			want: []string{threadID, "first", actionDiscussionNoteCreate, actionDiscussionResolve, actionDiscussionNoteList}, wantNot: []string{actionNamespaceDiscussionResolve},
		},
		{
			name: "namespace thread", got: FormatNamespaceMarkdown(NamespaceOutput(thread)),
			want: []string{threadID, actionNamespaceDiscussionNoteCreate, actionNamespaceDiscussionResolve}, wantNot: []string{actionDiscussionResolve},
		},
		{
			name: "group thread", got: FormatGroupMarkdown(GroupOutput(thread)),
			want: []string{threadID, actionGroupDiscussionResolve, actionEpicDiscussionGet},
		},
		{
			name: "project page", got: FormatListMarkdown(ListOutput{Discussions: []Output{Output(thread)}, Pagination: page}),
			want: []string{"Work Item Discussions", actionDiscussionGet, actionDiscussionCreate, "cursor=abc"}, wantNot: []string{actionNamespaceDiscussionGet},
		},
		{
			name: "namespace page", got: FormatNamespaceListMarkdown(NamespaceListOutput{Discussions: []Output{Output(thread)}}),
			want: []string{"Work Item Discussions", actionNamespaceDiscussionGet, actionNamespaceDiscussionCreate},
		},
		{name: "empty page", got: FormatListMarkdown(ListOutput{}), want: []string{"No discussions found on this work item."}},
		{
			name: "project note", got: FormatNoteMarkdown(NoteOutput(note)),
			want: []string{"Work Item Discussion Note #21", actionDiscussionNoteUpdate, actionDiscussionNoteDelete}, wantNot: []string{actionNamespaceDiscussionNoteUpdate},
		},
		{
			name: "namespace note", got: FormatNamespaceNoteMarkdown(NamespaceNoteOutput(note)),
			want: []string{"Work Item Discussion Note #21", actionNamespaceDiscussionNoteUpdate, actionNamespaceDiscussionNoteDelete}, wantNot: []string{actionDiscussionNoteUpdate},
		},
		{
			name: "project note page", got: FormatNoteListMarkdown(NoteListOutput{Notes: []NoteOutput{NoteOutput(note)}, Pagination: page}),
			want: []string{"Work Item Discussion Notes", actionDiscussionNoteGet, actionDiscussionNoteCreate, "cursor=abc"},
		},
		{
			name: "namespace note page", got: FormatNamespaceNoteListMarkdown(NamespaceNoteListOutput{Notes: []NoteOutput{NoteOutput(note)}}),
			want: []string{"Work Item Discussion Notes", actionNamespaceDiscussionNoteGet, actionNamespaceDiscussionResolve},
		},
		{name: "empty note page", got: FormatNoteListMarkdown(NoteListOutput{}), want: []string{"No notes found in this work item discussion."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.want {
				if !strings.Contains(tt.got, want) {
					t.Errorf("Markdown lacks %q:\n%s", want, tt.got)
				}
			}
			for _, unwanted := range tt.wantNot {
				if strings.Contains(tt.got, unwanted) {
					t.Errorf("Markdown names %q, another scope's action:\n%s", unwanted, tt.got)
				}
			}
		})
	}
}
