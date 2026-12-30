// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// discussion_notes_test.go covers the two reads of a merge request
// discussion's notes: the list and the single note of GET
// /projects/:id/merge_requests/:noteable_id/discussions/:discussion_id/notes
// and its /:note_id, the paths they build, the fields they publish (the
// suggestions of a diff note among them), the refusals before any request
// and the hints a GitLab refusal carries, the context each request carries,
// and the Markdown the list renders.
package mrdiscussions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// The route the list sends for discussion abc123 of merge request 1 in
// project 42; the single read sends pathMR1Discussion1Note.
const pathMR1Discussion1Notes = pathMR1Discussion1 + "/notes"

// discussionNotesJSON is a thread of two notes: a diff note carrying one
// suggestion, and a resolved reply whose author GitLab sent with a field
// client-go's NoteAuthor does not model.
const discussionNotesJSON = `[
	{"id":300,"body":"use this","author":{"id":1,"username":"alice"},"created_at":"2026-01-01T00:00:00Z","resolvable":true,
	 "suggestions":[{"id":9,"from_line":3,"to_line":3,"appliable":true,"applied":false,"from_content":"old\n","to_content":"new\n"}]},
	{"id":301,"body":"reply","author":{"id":2,"username":"bob","public_email":"bob@example.com"},"created_at":"2026-01-02T00:00:00Z","resolvable":true,"resolved":true,"resolved_by":{"id":1,"username":"alice"}}
]`

// validListNotes is a list input every identifier of which is set.
var validListNotes = ListNotesInput{ProjectID: testProjectID, MRIID: 1, DiscussionID: testDiscussionID}

// validGetNote is a single-read input every identifier of which is set.
var validGetNote = GetNoteInput{ProjectID: testProjectID, MRIID: 1, DiscussionID: testDiscussionID, NoteID: 300}

// TestListNotes_Success_PublishesEveryNoteOfTheThread holds the list to the
// route GitLab mounts and to every note it answers, in order, the suggestion
// of the diff note included.
func TestListNotes_Success_PublishesEveryNoteOfTheThread(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+pathMR1Discussion1Notes, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, discussionNotesJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListNotes(t.Context(), client, validListNotes)
	if err != nil {
		t.Fatalf("ListNotes() error: %v", err)
	}
	if len(out.Notes) != 2 {
		t.Fatalf("len(Notes) = %d, want 2", len(out.Notes))
	}
	first, reply := out.Notes[0], out.Notes[1]
	if first.ID != 300 || first.Author == nil || first.Author.Username != "alice" || !first.Resolvable {
		t.Errorf("Notes[0] = %+v, want note 300 by alice, resolvable", first)
	}
	if len(first.Suggestions) != 1 || first.Suggestions[0].ID != 9 || !first.Suggestions[0].Appliable {
		t.Errorf("Notes[0].Suggestions = %+v, want suggestion 9, appliable", first.Suggestions)
	}
	if reply.ID != 301 || !reply.Resolved || reply.ResolvedBy == nil || reply.ResolvedBy.Username != "alice" {
		t.Errorf("Notes[1] = %+v, want note 301 resolved by alice", reply)
	}
}

// TestListNotes_EscapesEachPathSegment holds a project named by its path and
// a discussion ID with a slash to the one segment each takes, and an empty
// thread to an empty list rather than null.
func TestListNotes_EscapesEachPathSegment(t *testing.T) {
	var gotPath atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath.Store(r.URL.EscapedPath())
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	out, err := ListNotes(t.Context(), client, ListNotesInput{ProjectID: "group/project", MRIID: 7, DiscussionID: "a/b"})
	if err != nil {
		t.Fatalf("ListNotes() error: %v", err)
	}
	if want := "/api/v4/projects/group%2Fproject/merge_requests/7/discussions/a%2Fb/notes"; gotPath.Load() != want {
		t.Errorf("path = %v, want %q", gotPath.Load(), want)
	}
	if out.Notes == nil || len(out.Notes) != 0 {
		t.Errorf("Notes = %#v, want an empty list rather than null", out.Notes)
	}
}

// TestListNotes_Errors covers the refusals of the list: each missing
// identifier before any request, and GitLab's refusals with the hint the
// 404 carries.
func TestListNotes_Errors(t *testing.T) {
	tests := []struct {
		name     string
		input    ListNotesInput
		status   int
		wantText string
	}{
		{name: "missing project_id", input: ListNotesInput{MRIID: 1, DiscussionID: testDiscussionID}, wantText: "project_id"},
		{name: "missing merge_request_iid", input: ListNotesInput{ProjectID: testProjectID, DiscussionID: testDiscussionID}, wantText: "merge_request_iid"},
		{name: "missing discussion_id", input: ListNotesInput{ProjectID: testProjectID, MRIID: 1}, wantText: "discussion_id"},
		{name: "not found", input: validListNotes, status: http.StatusNotFound, wantText: "mr_review.discussion_list"},
		{name: "bad request", input: validListNotes, status: http.StatusBadRequest, wantText: "mrDiscussionNoteList"},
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
	const note = `{"id":300,"body":"first","imported":"yes"}`
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+pathMR1Discussion1Notes, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "["+note+"]")
	})
	mux.HandleFunc("GET "+pathMR1Discussion1Note, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, note)
	})
	client := testutil.NewTestClient(t, mux)
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error {
			_, err := ListNotes(t.Context(), client, validListNotes)
			return err
		}},
		{Name: "get", Call: func() error {
			_, err := GetNote(t.Context(), client, validGetNote)
			return err
		}},
	})
}

// TestNoteReads_RequestThatCannotBeBuilt_ReturnsTheError holds both reads to
// the failure that refuses their request before it is sent.
func TestNoteReads_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := ListNotes(t.Context(), client, validListNotes)
		refused.AssertOnly(t, err, http.MethodGet, pathMR1Discussion1Notes)
	})
	t.Run("get", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := GetNote(t.Context(), client, validGetNote)
		refused.AssertOnly(t, err, http.MethodGet, pathMR1Discussion1Note)
	})
}

// TestListNotes_CancelledContext_SendsNothing holds a call whose context has
// already ended to returning at once.
func TestListNotes_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ListNotes(ctx, client, validListNotes); !errors.Is(err, context.Canceled) {
		t.Fatalf("ListNotes() error = %v, want context.Canceled", err)
	}
}

// TestListNotes_CarriesTheCallersContext holds the request to the handler's
// context: a context that ends when the request arrives ends the call.
func TestListNotes_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
	if _, err := ListNotes(ctx, client, validListNotes); !errors.Is(err, context.Canceled) {
		t.Fatalf("ListNotes() error = %v, want context.Canceled", err)
	}
}

// TestGetNote_Success_ReadsTheNote holds the read of one note to its route
// and to the note GitLab answers, with the suggestion it carries.
func TestGetNote_Success_ReadsTheNote(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+pathMR1Discussion1Note, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":300,"body":"use this","author":{"id":1,"username":"alice"},"created_at":"2026-01-01T00:00:00Z","system":false,`+
			`"suggestions":[{"id":9,"from_line":3,"to_line":4,"appliable":false,"applied":true,"from_content":"a\nb\n","to_content":"c\n"}]}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetNote(t.Context(), client, validGetNote)
	if err != nil {
		t.Fatalf("GetNote() error: %v", err)
	}
	if out.ID != 300 || out.Body != "use this" || out.Author == nil || out.Author.Username != "alice" {
		t.Errorf("GetNote() = %+v, want note 300 by alice", out)
	}
	if len(out.Suggestions) != 1 || !out.Suggestions[0].Applied || out.Suggestions[0].ToLine != 4 {
		t.Errorf("GetNote().Suggestions = %+v, want suggestion 9 applied, ending on line 4", out.Suggestions)
	}
}

// TestGetNote_Errors covers the refusals of the single read: each missing
// identifier before any request, an answer client-go cannot decode, and
// GitLab's refusals with the hint the 404 carries.
func TestGetNote_Errors(t *testing.T) {
	tests := []struct {
		name     string
		input    GetNoteInput
		status   int
		body     string
		wantText string
	}{
		{name: "missing project_id", input: GetNoteInput{MRIID: 1, DiscussionID: testDiscussionID, NoteID: 300}, wantText: "project_id"},
		{name: "missing merge_request_iid", input: GetNoteInput{ProjectID: testProjectID, DiscussionID: testDiscussionID, NoteID: 300}, wantText: "merge_request_iid"},
		{name: "missing discussion_id", input: GetNoteInput{ProjectID: testProjectID, MRIID: 1, NoteID: 300}, wantText: "discussion_id"},
		{name: "missing note_id", input: GetNoteInput{ProjectID: testProjectID, MRIID: 1, DiscussionID: testDiscussionID}, wantText: "note_id"},
		{name: "not found", input: validGetNote, status: http.StatusNotFound, body: `{"message":"refused"}`, wantText: "mr_review.discussion_note_list"},
		{name: "bad request", input: validGetNote, status: http.StatusBadRequest, body: `{"message":"refused"}`, wantText: "mrDiscussionNoteGet"},
		{name: "a body client-go cannot decode", input: validGetNote, status: http.StatusOK, body: `{"id":7,"author":{"username":["x"]}}`, wantText: "mrDiscussionNoteGet"},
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

// TestGetNote_CancelledContext_SendsNothing holds a call whose context has
// already ended to returning at once.
func TestGetNote_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := GetNote(ctx, client, validGetNote); !errors.Is(err, context.Canceled) {
		t.Fatalf("GetNote() error = %v, want context.Canceled", err)
	}
}

// TestGetNote_CarriesTheCallersContext holds the request to the handler's
// context.
func TestGetNote_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":300}`)
	})
	if _, err := GetNote(ctx, client, validGetNote); !errors.Is(err, context.Canceled) {
		t.Fatalf("GetNote() error = %v, want context.Canceled", err)
	}
}

// TestFormatNoteListMarkdown covers the rendered list: the empty thread, and
// a thread whose author is escaped in its table cell and whose next steps
// name the canonical action IDs.
func TestFormatNoteListMarkdown(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		got := FormatNoteListMarkdown(NoteListOutput{})
		if !strings.Contains(got, "No notes found in this merge request discussion.") {
			t.Errorf("empty list rendered %q", got)
		}
	})
	t.Run("notes", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":7,"body":"x","author":{"username":"a|b"},"created_at":"2026-01-01T00:00:00Z"}]`)
		}))
		out, err := ListNotes(t.Context(), client, validListNotes)
		if err != nil {
			t.Fatalf("ListNotes() error: %v", err)
		}
		got := FormatNoteListMarkdown(out)
		for _, want := range []string{"MR Discussion Notes", "| 7 |", "a&#124;b", actionDiscussionNoteGet, actionDiscussionReply} {
			t.Run(want, func(t *testing.T) {
				if !strings.Contains(got, want) {
					t.Errorf("rendered list lacks %q:\n%s", want, got)
				}
			})
		}
	})
}
