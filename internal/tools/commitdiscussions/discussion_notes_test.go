// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// discussion_notes_test.go covers the two reads of a commit discussion's
// notes: the list and the single note of GET
// /projects/:id/repository/commits/:noteable_id/discussions/:discussion_id/notes
// and its /:note_id, the paths they build, the fields they publish, the
// refusals before any request and the hints a GitLab refusal carries, the
// context each request carries, and the Markdown the list renders.
package commitdiscussions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// The two routes the reads send for discussion d1 of commit abc in project 42.
const (
	notesRoute = "/api/v4/projects/42/repository/commits/abc/discussions/d1/notes"
	noteRoute  = "/api/v4/projects/42/repository/commits/abc/discussions/d1/notes/7"
)

// discussionNotesJSON is a thread of two notes, the second a resolved reply
// whose author GitLab sent with a field client-go's NoteAuthor does not model.
const discussionNotesJSON = `[
	{"id":7,"body":"first","author":{"id":1,"username":"alice"},"created_at":"2026-01-01T00:00:00Z","resolvable":true},
	{"id":8,"body":"reply","author":{"id":2,"username":"bob","public_email":"bob@example.com"},"created_at":"2026-01-02T00:00:00Z","resolvable":true,"resolved":true,"resolved_by":{"id":1,"username":"alice"}}
]`

// TestListNotes_Success_PublishesEveryNoteOfTheThread holds the list to the
// route GitLab mounts and to every note it answers, in order.
func TestListNotes_Success_PublishesEveryNoteOfTheThread(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+notesRoute, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, discussionNotesJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListNotes(t.Context(), client, ListNotesInput{ProjectID: "42", CommitSHA: "abc", DiscussionID: "d1"})
	if err != nil {
		t.Fatalf("ListNotes() error: %v", err)
	}
	if len(out.Notes) != 2 {
		t.Fatalf("len(Notes) = %d, want 2", len(out.Notes))
	}
	first, reply := out.Notes[0], out.Notes[1]
	if first.ID != 7 || first.Body != "first" || first.Author == nil || first.Author.Username != "alice" || !first.Resolvable {
		t.Errorf("Notes[0] = %+v, want note 7 by alice, resolvable", first)
	}
	if reply.ID != 8 || !reply.Resolved || reply.ResolvedBy == nil || reply.ResolvedBy.Username != "alice" {
		t.Errorf("Notes[1] = %+v, want note 8 resolved by alice", reply)
	}
}

// TestListNotes_EscapesEachPathSegment holds a project named by its path, a
// commit named by a branch with a slash and a discussion ID to the one
// segment each takes.
func TestListNotes_EscapesEachPathSegment(t *testing.T) {
	var gotPath string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	out, err := ListNotes(t.Context(), client, ListNotesInput{ProjectID: "group/project", CommitSHA: "feature/x", DiscussionID: "a/b"})
	if err != nil {
		t.Fatalf("ListNotes() error: %v", err)
	}
	if want := "/api/v4/projects/group%2Fproject/repository/commits/feature%2Fx/discussions/a%2Fb/notes"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	if out.Notes == nil || len(out.Notes) != 0 {
		t.Errorf("Notes = %#v, want an empty list rather than null", out.Notes)
	}
}

// TestListNotes_Errors covers the refusals of the list: each missing
// identifier before any request, and GitLab's refusals with the hint the
// 404 carries.
func TestListNotes_Errors(t *testing.T) {
	valid := ListNotesInput{ProjectID: "42", CommitSHA: "abc", DiscussionID: "d1"}
	tests := []struct {
		name     string
		input    ListNotesInput
		status   int
		wantText string
	}{
		{name: "missing project_id", input: ListNotesInput{CommitSHA: "abc", DiscussionID: "d1"}, wantText: "project_id"},
		{name: "missing commit_sha", input: ListNotesInput{ProjectID: "42", DiscussionID: "d1"}, wantText: "commit_sha"},
		{name: "missing discussion_id", input: ListNotesInput{ProjectID: "42", CommitSHA: "abc"}, wantText: "discussion_id"},
		{name: "not found", input: valid, status: http.StatusNotFound, wantText: "repository.commit_discussion_list"},
		{name: "bad request", input: valid, status: http.StatusBadRequest, wantText: "commit_discussion_note_list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := ListNotes(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("ListNotes() error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("ListNotes() sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestNoteReads_UndecodableCapture_IsReported holds both reads to reporting a
// note the captured body cannot hold, rather than publishing it without what
// client-go does not model. A string where `imported` is a bool is the shape:
// client-go's Note has no such field, so its own decode passes.
func TestNoteReads_UndecodableCapture_IsReported(t *testing.T) {
	const note = `{"id":7,"body":"first","imported":"yes"}`
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+notesRoute, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "["+note+"]")
	})
	mux.HandleFunc("GET "+noteRoute, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, note)
	})
	client := testutil.NewTestClient(t, mux)
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error {
			_, err := ListNotes(t.Context(), client, ListNotesInput{ProjectID: "42", CommitSHA: "abc", DiscussionID: "d1"})
			return err
		}},
		{Name: "get", Call: func() error {
			_, err := GetNote(t.Context(), client, GetNoteInput{ProjectID: "42", CommitSHA: "abc", DiscussionID: "d1", NoteID: 7})
			return err
		}},
	})
}

// TestNoteReads_RequestThatCannotBeBuilt_ReturnsTheError holds both reads to
// the failure that refuses their request before it is sent.
func TestNoteReads_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := ListNotes(t.Context(), client, ListNotesInput{ProjectID: "42", CommitSHA: "abc", DiscussionID: "d1"})
		refused.AssertOnly(t, err, http.MethodGet, notesRoute)
	})
	t.Run("get", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := GetNote(t.Context(), client, GetNoteInput{ProjectID: "42", CommitSHA: "abc", DiscussionID: "d1", NoteID: 7})
		refused.AssertOnly(t, err, http.MethodGet, noteRoute)
	})
}

// TestListNotes_CancelledContext_SendsNothing holds a call whose context has
// already ended to returning at once.
func TestListNotes_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ListNotes(ctx, client, ListNotesInput{ProjectID: "42", CommitSHA: "abc", DiscussionID: "d1"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ListNotes() error = %v, want context.Canceled", err)
	}
}

// TestListNotes_CarriesTheCallersContext holds the request to the handler's
// context: a context that ends when the request arrives ends the call.
func TestListNotes_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
	_, err := ListNotes(ctx, client, ListNotesInput{ProjectID: "42", CommitSHA: "abc", DiscussionID: "d1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ListNotes() error = %v, want context.Canceled", err)
	}
}

// TestGetNote_Success_ReadsTheNote holds the read of one note to its route
// and to the note GitLab answers.
func TestGetNote_Success_ReadsTheNote(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+noteRoute, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":7,"body":"first","author":{"id":1,"username":"alice"},"created_at":"2026-01-01T00:00:00Z","system":false}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetNote(t.Context(), client, GetNoteInput{ProjectID: "42", CommitSHA: "abc", DiscussionID: "d1", NoteID: 7})
	if err != nil {
		t.Fatalf("GetNote() error: %v", err)
	}
	if out.ID != 7 || out.Body != "first" || out.Author == nil || out.Author.Username != "alice" {
		t.Errorf("GetNote() = %+v, want note 7 by alice", out)
	}
}

// TestGetNote_Errors covers the refusals of the single read: each missing
// identifier before any request, an answer client-go cannot decode, and
// GitLab's refusals with the hint the 404 carries.
func TestGetNote_Errors(t *testing.T) {
	valid := GetNoteInput{ProjectID: "42", CommitSHA: "abc", DiscussionID: "d1", NoteID: 7}
	tests := []struct {
		name     string
		input    GetNoteInput
		status   int
		body     string
		wantText string
	}{
		{name: "missing project_id", input: GetNoteInput{CommitSHA: "abc", DiscussionID: "d1", NoteID: 7}, wantText: "project_id"},
		{name: "missing commit_sha", input: GetNoteInput{ProjectID: "42", DiscussionID: "d1", NoteID: 7}, wantText: "commit_sha"},
		{name: "missing discussion_id", input: GetNoteInput{ProjectID: "42", CommitSHA: "abc", NoteID: 7}, wantText: "discussion_id"},
		{name: "missing note_id", input: GetNoteInput{ProjectID: "42", CommitSHA: "abc", DiscussionID: "d1"}, wantText: "note_id"},
		{name: "not found", input: valid, status: http.StatusNotFound, body: `{"message":"refused"}`, wantText: "repository.commit_discussion_note_list"},
		{name: "bad request", input: valid, status: http.StatusBadRequest, body: `{"message":"refused"}`, wantText: "commit_discussion_note_get"},
		{name: "a body client-go cannot decode", input: valid, status: http.StatusOK, body: `{"id":7,"author":{"username":["x"]}}`, wantText: "commit_discussion_note_get"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := GetNote(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("GetNote() error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("GetNote() sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestGetNote_CarriesTheCallersContext holds the request to the handler's
// context.
func TestGetNote_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":7}`)
	})
	_, err := GetNote(ctx, client, GetNoteInput{ProjectID: "42", CommitSHA: "abc", DiscussionID: "d1", NoteID: 7})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("GetNote() error = %v, want context.Canceled", err)
	}
}

// TestFormatNoteListMarkdownString covers the rendered list: the empty
// thread, and a thread whose author is escaped in its table cell and whose
// next steps name the canonical action IDs.
func TestFormatNoteListMarkdownString(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		got := FormatNoteListMarkdownString(NoteListOutput{})
		if !strings.Contains(got, "No notes found in this commit discussion.") {
			t.Errorf("empty list rendered %q", got)
		}
	})
	t.Run("notes", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":7,"body":"x","author":{"username":"a|b"},"created_at":"2026-01-01T00:00:00Z"}]`)
		}))
		out, err := ListNotes(t.Context(), client, ListNotesInput{ProjectID: "42", CommitSHA: "abc", DiscussionID: "d1"})
		if err != nil {
			t.Fatalf("ListNotes() error: %v", err)
		}
		got := FormatNoteListMarkdownString(out)
		for _, want := range []string{"Commit Discussion Notes", "| 7 |", "a&#124;b", "repository.commit_discussion_note_get", "repository.commit_discussion_add_note"} {
			t.Run(want, func(t *testing.T) {
				if !strings.Contains(got, want) {
					t.Errorf("rendered list lacks %q:\n%s", want, got)
				}
			})
		}
	})
}
