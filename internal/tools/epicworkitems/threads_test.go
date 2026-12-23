// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epicworkitems

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// notesPage is one page of a thread's notes: the notes, and the cursor to the
// next page when one follows.
func notesPage(next string, notes ...int) *NoteConnection[int] {
	return &NoteConnection[int]{
		PageInfo: toolutil.GraphQLRawForwardPageInfo{HasNextPage: next != "", EndCursor: next},
		Nodes:    notes,
	}
}

// TestCompleteThreads_FollowsEveryThreadToItsLastNote verifies that the
// threads whose notes go past a page are read to their end, that threads
// waiting on one cursor share the request, and that a thread that ended is
// left as it was, although GitLab answers it again, empty, in every later page.
func TestCompleteThreads_FollowsEveryThreadToItsLastNote(t *testing.T) {
	threads := []ThreadNotes[int]{
		{ID: "short", Notes: notesPage("", 1)},
		{ID: "long", Notes: notesPage("2", 10, 11)},
		{ID: "longer", Notes: notesPage("2", 20, 21)},
		{ID: "elsewhere", Notes: notesPage("other", 30)},
	}
	answers := map[string][]ThreadNotes[int]{
		"2": {
			{ID: "short", Notes: notesPage("", 99)},
			{ID: "long", Notes: notesPage("", 12)},
			{ID: "longer", Notes: notesPage("4", 22, 23)},
			{ID: "elsewhere", Notes: notesPage("", 99)},
		},
		"4":     {{ID: "longer", Notes: notesPage("", 24)}},
		"other": {{ID: "elsewhere", Notes: notesPage("")}},
	}
	var asked []string
	err := CompleteThreads("op", threads, func(notesAfter string) ([]ThreadNotes[int], error) {
		asked = append(asked, notesAfter)
		return answers[notesAfter], nil
	})
	if err != nil {
		t.Fatalf("CompleteThreads() error = %v", err)
	}
	if want := []string{"2", "4", "other"}; !reflect.DeepEqual(asked, want) {
		t.Errorf("cursors asked for = %q, want %q", asked, want)
	}
	want := map[string][]int{"short": {1}, "long": {10, 11, 12}, "longer": {20, 21, 22, 23, 24}, "elsewhere": {30}}
	for _, thread := range threads {
		t.Run(thread.ID, func(t *testing.T) {
			if !reflect.DeepEqual(thread.Notes.Nodes, want[thread.ID]) {
				t.Errorf("the thread holds %v, want %v", thread.Notes.Nodes, want[thread.ID])
			}
			if thread.Notes.PageInfo.HasNextPage {
				t.Error("the thread still says more notes follow")
			}
		})
	}
}

// TestCompleteThreads_ThreadThatCannotBeFinished_IsAnError verifies that a
// thread is never handed back short without a word: a request that fails is
// reported as it came, and an answer that leaves the thread out, or names no
// new place to go on from, says so instead of asking for the same page again.
func TestCompleteThreads_ThreadThatCannotBeFinished_IsAnError(t *testing.T) {
	refused := errors.New("refused")
	for _, tt := range []struct {
		name    string
		first   *NoteConnection[int]
		answer  []ThreadNotes[int]
		err     error
		want    string
		noReads bool
	}{
		{name: "the request fails", first: notesPage("2", 1), err: refused, want: "refused"},
		{name: "the thread is gone", first: notesPage("2", 1), answer: []ThreadNotes[int]{{ID: "another", Notes: notesPage("", 5)}}, want: "op: thread gid://gitlab/Discussion/abc is no longer on the epic"},
		{name: "the cursor does not move", first: notesPage("2", 1), answer: []ThreadNotes[int]{{ID: "gid://gitlab/Discussion/abc", Notes: notesPage("2", 1)}}, want: "op: GitLab says more follows on this epic and gives no new cursor to it"},
		{name: "no cursor at all", first: &NoteConnection[int]{PageInfo: toolutil.GraphQLRawForwardPageInfo{HasNextPage: true}}, want: "op: GitLab says more follows on this epic and gives no new cursor to it", noReads: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reads := 0
			err := CompleteThreads("op", []ThreadNotes[int]{{ID: "gid://gitlab/Discussion/abc", Notes: tt.first}}, func(string) ([]ThreadNotes[int], error) {
				reads++
				return tt.answer, tt.err
			})
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Errorf("error = %v, want one opening %q", err, tt.want)
			}
			if want := map[bool]int{true: 0, false: 1}[tt.noReads]; reads != want {
				t.Errorf("the page was read again %d times, want %d", reads, want)
			}
		})
	}
}

// TestNextCursor_OnlyAnAdvancingCursorIsFollowed verifies the cursor a walk
// goes on from: the page's own, and an error when it has none or repeats the
// one the page was asked for with.
func TestNextCursor_OnlyAnAdvancingCursorIsFollowed(t *testing.T) {
	for _, tt := range []struct {
		name, end, after string
		wantErr          bool
	}{
		{name: "the first page", end: "a"},
		{name: "a later page", end: "b", after: "a"},
		{name: "the same cursor", end: "a", after: "a", wantErr: true},
		{name: "no cursor", after: "a", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NextCursor("op", toolutil.GraphQLRawForwardPageInfo{HasNextPage: true, EndCursor: tt.end}, tt.after)
			if (err != nil) != tt.wantErr {
				t.Fatalf("NextCursor() error = %v, want an error: %v", err, tt.wantErr)
			}
			if err == nil && got != tt.end {
				t.Errorf("NextCursor() = %q, want %q", got, tt.end)
			}
		})
	}
}
