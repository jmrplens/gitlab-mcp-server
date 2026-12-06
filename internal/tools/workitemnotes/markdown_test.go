// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the note card and the page of notes of both
// scopes: each names its own scope's actions in its next steps, the page
// names its successor's page_token, and a body that carries Markdown of its
// own does not write structure into the card.
package workitemnotes

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestFormatMarkdown_EachScope_NamesItsOwnActions holds the four formatters
// to their titles and to next steps naming their own scope's actions and
// not the other's.
func TestFormatMarkdown_EachScope_NamesItsOwnActions(t *testing.T) {
	note := toolutil.NoteOutput{ID: 11, Body: "hello", Author: &toolutil.NoteUserOutput{Username: "root"}, Internal: true}
	page := toolutil.PaginationOutput{NextPageToken: "https://gitlab.example.com/api/v4/x?cursor=abc", HasMore: true}
	tests := []struct {
		name          string
		got           string
		want, wantNot []string
	}{
		{
			name: "project card", got: FormatNoteMarkdown(NoteOutput(note)),
			want: []string{"Work Item Note #11", "hello", actionNoteUpdate, actionNoteDelete}, wantNot: []string{actionNamespaceNoteUpdate},
		},
		{
			name: "namespace card", got: FormatNamespaceNoteMarkdown(NamespaceNoteOutput(note)),
			want: []string{"Work Item Note #11", actionNamespaceNoteUpdate, actionNamespaceNoteDelete}, wantNot: []string{actionNoteUpdate},
		},
		{
			name: "project page", got: FormatListMarkdown(ListOutput{Notes: []NoteOutput{NoteOutput(note)}, Pagination: page}),
			want: []string{"Work Item Notes", "root", actionNoteGet, actionNoteCreate, "cursor=abc"}, wantNot: []string{actionNamespaceNoteGet},
		},
		{
			name: "namespace page", got: FormatNamespaceListMarkdown(NamespaceListOutput{Notes: []NoteOutput{NoteOutput(note)}}),
			want: []string{"Work Item Notes", actionNamespaceNoteGet, actionNamespaceNoteCreate},
		},
		{name: "empty page", got: FormatListMarkdown(ListOutput{}), want: []string{"No notes found on this work item."}},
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
					t.Errorf("Markdown names %q, the other scope's action:\n%s", unwanted, tt.got)
				}
			}
		})
	}
}

// TestFormatListMarkdown_AuthorWithPipes_StaysInItsCell holds an author
// name that carries a table pipe and a line break to one row of the table.
// The table renders the author and not the body, so the value goes where the
// escaping is applied: a body would pass because the table never shows it.
func TestFormatListMarkdown_AuthorWithPipes_StaysInItsCell(t *testing.T) {
	note := NoteOutput{ID: 1, Body: "plain", Author: &toolutil.NoteUserOutput{Username: "a | b\n| c | d |"}}
	got := FormatListMarkdown(ListOutput{Notes: []NoteOutput{note}})
	if !strings.Contains(got, "a &#124; b") {
		t.Fatalf("the author's pipe is not escaped in its cell:\n%s", got)
	}
	for line := range strings.SplitSeq(got, "\n") {
		if strings.HasPrefix(line, "| c |") {
			t.Fatalf("the author wrote a table row of its own:\n%s", got)
		}
	}
}
