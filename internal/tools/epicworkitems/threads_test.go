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
	page := &NoteConnection[int]{PageInfo: toolutil.GraphQLRawForwardPageInfo{HasNextPage: next != "", EndCursor: next}, Nodes: make([]*int, 0, len(notes))}
	for _, note := range notes {
		page.Nodes = append(page.Nodes, new(note))
	}
	return page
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
	err := CompleteThreads("op", threads, func(notesAfter string) (ThreadsPage[int], error) {
		asked = append(asked, notesAfter)
		return ThreadsPage[int]{Threads: answers[notesAfter]}, nil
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
			if held := toolutil.NestedNodes(thread.Notes.Nodes, func(note int) int { return note }); !reflect.DeepEqual(held, want[thread.ID]) {
				t.Errorf("the thread holds %v, want %v", held, want[thread.ID])
			}
			if thread.Notes.PageInfo.HasNextPage {
				t.Error("the thread still says more notes follow")
			}
		})
	}
}

// TestCompleteThreads_NullListOfNotes_StaysCounted verifies that a page of
// notes GitLab answered null leaves one null among the notes of the thread it
// is joined to, since the thread would otherwise read as whole.
func TestCompleteThreads_NullListOfNotes_StaysCounted(t *testing.T) {
	nullPage := func(next string) *NoteConnection[int] {
		page := notesPage(next)
		page.Nodes = nil
		return page
	}
	for _, tt := range []struct {
		name        string
		first, rest *NoteConnection[int]
		want        []int
		nulled      int
	}{
		{"the first page", nullPage("2"), notesPage("", 2), []int{2}, 1},
		{"the next page", notesPage("2", 1), nullPage(""), []int{1}, 1},
		{"neither", notesPage("2", 1), notesPage(""), []int{1}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			thread := ThreadNotes[int]{ID: "abc", Notes: tt.first}
			err := CompleteThreads("op", []ThreadNotes[int]{thread}, func(string) (ThreadsPage[int], error) {
				return ThreadsPage[int]{Threads: []ThreadNotes[int]{{ID: "abc", Notes: tt.rest}}}, nil
			})
			if err != nil {
				t.Fatalf("CompleteThreads() error = %v", err)
			}
			held, nulled := toolutil.NodesAnswered(thread.Notes.Nodes, func(note int) int { return note })
			if !reflect.DeepEqual(held, tt.want) || nulled != tt.nulled {
				t.Errorf("the thread holds %v and %d null, want %v and %d", held, nulled, tt.want, tt.nulled)
			}
		})
	}
}

// TestCompleteThreads_ThreadThatCannotBeFinished_IsAnError verifies that a
// thread is never handed back short without a word: a request that fails is
// reported as it came, and an answer that leaves the thread out, or names no
// new place to go on from, says so instead of asking for the same page again.
// The thread is said to be gone only by a page GitLab answered whole.
func TestCompleteThreads_ThreadThatCannotBeFinished_IsAnError(t *testing.T) {
	refused := errors.New("refused")
	another := []ThreadNotes[int]{{ID: "another", Notes: notesPage("", 5)}}
	timeout := []toolutil.GraphQLError{{Message: "Timeout on Discussion.notes"}}
	for _, tt := range []struct {
		name    string
		first   *NoteConnection[int]
		answer  ThreadsPage[int]
		err     error
		want    string
		noReads bool
	}{
		{name: "the request fails", first: notesPage("2", 1), err: refused, want: "refused"},
		{name: "the thread is gone", first: notesPage("2", 1), answer: ThreadsPage[int]{Threads: another}, want: "op: thread gid://gitlab/Discussion/abc is no longer on the epic"},
		{name: "a thread is null", first: notesPage("2", 1), answer: ThreadsPage[int]{Threads: another, Nulled: 1}, want: "op: GitLab answered 1 of the epic's threads null with no error when asked for the rest of thread gid://gitlab/Discussion/abc"},
		{name: "a thread is null beside an error", first: notesPage("2", 1), answer: ThreadsPage[int]{Threads: another, Nulled: 1, Errors: timeout}, want: "op GraphQL errors: Timeout on Discussion.notes; the rest of thread gid://gitlab/Discussion/abc could not be read"},
		{name: "the threads are missing beside an error", first: notesPage("2", 1), answer: ThreadsPage[int]{Errors: timeout}, want: "op GraphQL errors: Timeout on Discussion.notes; the rest of thread"},
		{name: "the cursor does not move", first: notesPage("2", 1), answer: ThreadsPage[int]{Threads: []ThreadNotes[int]{{ID: "gid://gitlab/Discussion/abc", Notes: notesPage("2", 1)}}}, want: "op: GitLab says more follows on this epic and gives no new cursor to it"},
		{name: "no cursor at all", first: &NoteConnection[int]{PageInfo: toolutil.GraphQLRawForwardPageInfo{HasNextPage: true}}, want: "op: GitLab says more follows on this epic and gives no new cursor to it", noReads: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reads := 0
			err := CompleteThreads("op", []ThreadNotes[int]{{ID: "gid://gitlab/Discussion/abc", Notes: tt.first}}, func(string) (ThreadsPage[int], error) {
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

// TestNotRead_SaysNotFoundOnlyOfAWholeWalk verifies that a get that did not
// find what it looks for gives GitLab's reason when there is one, says that it
// may be among the entries GitLab answered null, and says that it is not there
// only when neither is so.
func TestNotRead_SaysNotFoundOnlyOfAWholeWalk(t *testing.T) {
	missing := errors.New("op: note 9 not found")
	timeout := []toolutil.GraphQLError{{Message: "Timeout on Discussion.notes"}}
	for _, tt := range []struct {
		name   string
		said   []toolutil.GraphQLError
		nulled int
		want   string
	}{
		{name: "a whole walk", want: "op: note 9 not found"},
		{name: "a null", nulled: 1, want: "op: note 9 not found, but GitLab answered 1 of the epic's threads null with no error, so it may be one of those: ask again"},
		{name: "a null beside an error", said: timeout, nulled: 1, want: "op GraphQL errors: Timeout on Discussion.notes"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := NotRead("op", tt.said, missing, "the epic's threads", tt.nulled); err == nil || err.Error() != tt.want {
				t.Errorf("NotRead() = %v, want %q", err, tt.want)
			}
		})
	}
}

// TestReadInPartHint_BlamesTheReadNotTheObject verifies that the hint names
// GitLab's reason, escaped, without saying that the object it is about was
// answered in part, and is empty when GitLab gave none.
func TestReadInPartHint_BlamesTheReadNotTheObject(t *testing.T) {
	if hint := ReadInPartHint("this note", ""); hint != "" {
		t.Errorf("ReadInPartHint() with nothing said = %q, want none", hint)
	}
	want := `GitLab could not resolve part of what was read to find this note (Timeout &#124; retry), so a field missing from it may be unknown rather than empty`
	if hint := ReadInPartHint("this note", "Timeout | retry"); hint != want {
		t.Errorf("ReadInPartHint() = %q, want %q", hint, want)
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
