// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// page_notes_test.go covers the five handlers of the comments on a group
// wiki page: the route, verb, query and body each sends, the note it
// publishes, the refusals before any request, the hints GitLab's refusals
// carry, the context each request carries, and the two renderings.
package groupwikis

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// noteBody is one API::Entities::Note on a wiki page.
const noteBody = `{"id":100,"body":"Looks good","author":{"id":7,"username":"jdoe"},"system":false,"internal":false,` +
	`"noteable_type":"WikiPage::Meta","noteable_id":12,"created_at":"2026-12-01T10:00:00Z"}`

// noteRequest is what one request carried.
type noteRequest struct {
	method, path, query, body string
}

// noteClient answers every request with status and body and stores what the
// request carried.
func noteClient(t *testing.T, status int, body string, got *atomic.Value) *gitlab.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		got.Store(noteRequest{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: string(sent)})
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// TestNotes_Routes_SendTheVerbPathAndBody holds each handler to its route,
// query or body.
func TestNotes_Routes_SendTheVerbPathAndBody(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		response string
		call     func(context.Context, *gitlab.Client) error
		want     noteRequest
	}{
		{name: "list", status: http.StatusOK, response: "[" + noteBody + "]", call: func(ctx context.Context, c *gitlab.Client) error {
			out, err := ListNotes(ctx, c, NoteListInput{GroupID: "acme/sub", WikiPageMetaID: 12, ActivityFilter: "only_comments", Sort: "asc"})
			if err == nil && (len(out.Notes) != 1 || out.Notes[0].ID != 100) {
				err = errors.New("unexpected notes")
			}
			return err
		}, want: noteRequest{method: http.MethodGet, path: "/api/v4/groups/acme%2Fsub/wiki_pages/12/notes", query: "activity_filter=only_comments&sort=asc"}},
		{name: "list with every field", status: http.StatusOK, response: "[" + noteBody + "]", call: func(ctx context.Context, c *gitlab.Client) error {
			input := NoteListInput{GroupID: "7", WikiPageMetaID: 12, ActivityFilter: "all_notes", OrderBy: "updated_at", Sort: "desc"}
			input.Page, input.PerPage = 2, 50
			_, err := ListNotes(ctx, c, input)
			return err
		}, want: noteRequest{method: http.MethodGet, path: "/api/v4/groups/7/wiki_pages/12/notes", query: "activity_filter=all_notes&order_by=updated_at&page=2&per_page=50&sort=desc"}},
		{name: "get", status: http.StatusOK, response: noteBody, call: func(ctx context.Context, c *gitlab.Client) error {
			out, err := GetNote(ctx, c, NoteGetInput{GroupID: "7", WikiPageMetaID: 12, NoteID: 100})
			if err == nil && out.Body != "Looks good" {
				err = errors.New("unexpected note")
			}
			return err
		}, want: noteRequest{method: http.MethodGet, path: "/api/v4/groups/7/wiki_pages/12/notes/100"}},
		{name: "create", status: http.StatusCreated, response: noteBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{GroupID: "7", WikiPageMetaID: 12, Body: "Looks good"})
			return err
		}, want: noteRequest{method: http.MethodPost, path: "/api/v4/groups/7/wiki_pages/12/notes", body: `{"body":"Looks good"}`}},
		{name: "create internal and backdated", status: http.StatusCreated, response: noteBody, call: func(ctx context.Context, c *gitlab.Client) error {
			internal := true
			_, err := CreateNote(ctx, c, NoteCreateInput{GroupID: "7", WikiPageMetaID: 12, Body: "Looks good", Internal: &internal, CreatedAt: "2026-12-01T10:00:00Z"})
			return err
		}, want: noteRequest{method: http.MethodPost, path: "/api/v4/groups/7/wiki_pages/12/notes", body: `{"body":"Looks good","internal":true,"created_at":"2026-12-01T10:00:00Z"}`}},
		{name: "update", status: http.StatusOK, response: noteBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{GroupID: "7", WikiPageMetaID: 12, NoteID: 100, Body: "Edited"})
			return err
		}, want: noteRequest{method: http.MethodPut, path: "/api/v4/groups/7/wiki_pages/12/notes/100", body: `{"body":"Edited"}`}},
		{name: "delete", status: http.StatusNoContent, call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteNote(ctx, c, NoteDeleteInput{GroupID: "7", WikiPageMetaID: 12, NoteID: 100})
		}, want: noteRequest{method: http.MethodDelete, path: "/api/v4/groups/7/wiki_pages/12/notes/100"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			if err := tt.call(t.Context(), noteClient(t, tt.status, tt.response, &got)); err != nil {
				t.Fatalf("error: %v", err)
			}
			if sent := got.Load().(noteRequest); sent.method != tt.want.method || sent.path != tt.want.path || sent.query != tt.want.query || strings.TrimSpace(sent.body) != tt.want.body {
				t.Errorf("request = %+v, want %+v", sent, tt.want)
			}
		})
	}
}

// TestNotes_InvalidInput_IsRefusedBeforeAnyRequest holds every refusal the
// handlers make themselves to sending nothing.
func TestNotes_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
		want string
	}{
		{name: "list without a group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListNotes(ctx, c, NoteListInput{WikiPageMetaID: 12})
			return err
		}, want: "group_id"},
		{name: "get without a page", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetNote(ctx, c, NoteGetInput{GroupID: "7", NoteID: 100})
			return err
		}, want: "wiki_page_meta_id"},
		{name: "get without a note", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetNote(ctx, c, NoteGetInput{GroupID: "7", WikiPageMetaID: 12})
			return err
		}, want: "note_id"},
		{name: "create without a body", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{GroupID: "7", WikiPageMetaID: 12})
			return err
		}, want: "body"},
		{name: "create with a bad time", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{GroupID: "7", WikiPageMetaID: 12, Body: "x", CreatedAt: "yesterday"})
			return err
		}, want: "created_at"},
		{name: "update without a body", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{GroupID: "7", WikiPageMetaID: 12, NoteID: 100})
			return err
		}, want: "body"},
		{name: "update without a note", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{GroupID: "7", WikiPageMetaID: 12, Body: "x"})
			return err
		}, want: "note_id"},
		{name: "delete without a note", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteNote(ctx, c, NoteDeleteInput{GroupID: "7", WikiPageMetaID: 12})
		}, want: "note_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, noteBody)
			}))
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
			if requests.Load() != 0 {
				t.Errorf("sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestNotes_Refusals_CarryTheHint holds each refusal status to the hint
// naming its way out.
func TestNotes_Refusals_CarryTheHint(t *testing.T) {
	tests := []struct {
		name   string
		status int
		call   func(context.Context, *gitlab.Client) error
		want   string
	}{
		{name: "a slug for the page", status: http.StatusNotFound, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListNotes(ctx, c, NoteListInput{GroupID: "7", WikiPageMetaID: 12})
			return err
		}, want: "not its slug"},
		{name: "not the author", status: http.StatusForbidden, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{GroupID: "7", WikiPageMetaID: 12, NoteID: 100, Body: "x"})
			return err
		}, want: "note's author"},
		{name: "a bad body", status: http.StatusBadRequest, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{GroupID: "7", WikiPageMetaID: 12, Body: "x"})
			return err
		}, want: "1,000,000 characters"},
		{name: "a missing note on delete", status: http.StatusNotFound, call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteNote(ctx, c, NoteDeleteInput{GroupID: "7", WikiPageMetaID: 12, NoteID: 100})
		}, want: "group.wiki_note_list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			err := tt.call(t.Context(), noteClient(t, tt.status, `{"message":"refused"}`, &got))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one carrying %q", err, tt.want)
			}
		})
	}
}

// TestNotes_CarryTheCallersContext holds each kind of request to the
// handler's context.
func TestNotes_CarryTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{name: "list", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListNotes(ctx, c, NoteListInput{GroupID: "7", WikiPageMetaID: 12})
			return err
		}},
		{name: "create", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{GroupID: "7", WikiPageMetaID: 12, Body: "x"})
			return err
		}},
		{name: "delete", call: func(ctx context.Context, c *gitlab.Client) error {
			return DeleteNote(ctx, c, NoteDeleteInput{GroupID: "7", WikiPageMetaID: 12, NoteID: 100})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, noteBody)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestFormatNoteMarkdown covers the card, the table and the empty page.
func TestFormatNoteMarkdown(t *testing.T) {
	note := NoteOutput{ID: 100, Body: "Looks | good"}
	system := NoteOutput{ID: 101, Body: "changed the page", System: true}
	cases := map[string]struct {
		text    string
		want    []string
		notWant []string
	}{
		"card":        {text: FormatNoteMarkdown(note), want: []string{"Group Wiki Page Note", "Looks", actionGroupWikiNoteUpdate, actionGroupWikiNoteDelete}},
		"system card": {text: FormatNoteMarkdown(system), want: []string{"System note", "changed the page"}, notWant: []string{actionGroupWikiNoteUpdate, actionGroupWikiNoteDelete}},
		"table":       {text: FormatNoteListMarkdown(NoteListOutput{Notes: []NoteOutput{note}}), want: []string{"Group Wiki Page Notes", "100", actionGroupWikiNoteGet}},
		"empty":       {text: FormatNoteListMarkdown(NoteListOutput{}), want: []string{"No group wiki page notes found."}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			for _, want := range tc.want {
				t.Run(want, func(t *testing.T) {
					if !strings.Contains(tc.text, want) {
						t.Errorf("%s lacks %q:\n%s", name, want, tc.text)
					}
				})
			}
			for _, notWant := range tc.notWant {
				t.Run("no "+notWant, func(t *testing.T) {
					if strings.Contains(tc.text, notWant) {
						t.Errorf("%s carries %q:\n%s", name, notWant, tc.text)
					}
				})
			}
		})
	}
}
