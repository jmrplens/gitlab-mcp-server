// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// notes_test.go covers a vulnerability's notes: the five routes, the query
// and bodies they send, the page they publish, the refusals before any
// request, the hints GitLab's refusals carry, the caller's context, and the
// Markdown they render.
package vulnerabilities

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// vulnerabilityNoteJSON is one Note GitLab answers on a vulnerability.
const vulnerabilityNoteJSON = `{"id":100,"body":"Looks real","author":{"username":"alice"},"system":false,"internal":true,` +
	`"noteable_id":42,"noteable_type":"Vulnerability","created_at":"2026-01-02T03:04:05Z","confidential":true}`

// TestListNotes_Success_SendsTheQueryAndPublishesThePage holds the listing to
// its route, the filter, order and page it sends, and the page it answers.
func TestListNotes_Success_SendsTheQueryAndPublishesThePage(t *testing.T) {
	var query, path atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query.Store(map[string][]string(r.URL.Query()))
		path.Store(r.Method + " " + r.URL.EscapedPath())
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+vulnerabilityNoteJSON+`]`, testutil.PaginationHeaders{Page: "2", PerPage: "1", NextPage: "3"})
	}))

	out, err := ListNotes(t.Context(), client, NoteListInput{
		ProjectID: "g/p", VulnerabilityID: "gid://gitlab/Vulnerability/42",
		ActivityFilter: "only_comments", OrderBy: "updated_at", Sort: "asc",
		Page: 2, PerPage: 1,
	})
	if err != nil {
		t.Fatalf("ListNotes() error: %v", err)
	}
	if want := "GET /api/v4/projects/g%2Fp/vulnerabilities/42/notes"; path.Load() != want {
		t.Errorf("request = %v, want %q", path.Load(), want)
	}
	got := query.Load().(map[string][]string)
	want := map[string]string{"activity_filter": "only_comments", "order_by": "updated_at", "sort": "asc", "page": "2", "per_page": "1"}
	for param, value := range want {
		t.Run(param, func(t *testing.T) {
			if values := got[param]; len(values) != 1 || values[0] != value {
				t.Errorf("query %s = %v, want %q", param, values, value)
			}
		})
	}
	if len(out.Notes) != 1 || out.Notes[0].ID != 100 || !out.Notes[0].Internal || out.Pagination.NextPage != 3 {
		t.Errorf("ListNotes() = %+v, want note 100 and a next page", out)
	}
}

// TestNotes_Success covers the read, the create, the update and the delete
// of one note, each on its route with its body.
func TestNotes_Success(t *testing.T) {
	var createBody, updateBody atomic.Value
	var deleted atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/projects/42/vulnerabilities/7/notes/100", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, vulnerabilityNoteJSON)
	})
	mux.HandleFunc("POST /api/v4/projects/42/vulnerabilities/7/notes", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		createBody.Store(string(raw))
		testutil.RespondJSON(w, http.StatusCreated, vulnerabilityNoteJSON)
	})
	mux.HandleFunc("PUT /api/v4/projects/42/vulnerabilities/7/notes/100", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		updateBody.Store(string(raw))
		testutil.RespondJSON(w, http.StatusOK, vulnerabilityNoteJSON)
	})
	mux.HandleFunc("DELETE /api/v4/projects/42/vulnerabilities/7/notes/100", func(w http.ResponseWriter, _ *http.Request) {
		deleted.Store(true)
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)

	got, err := GetNote(t.Context(), client, NoteGetInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 100})
	if err != nil || got.ID != 100 || got.Body != "Looks real" {
		t.Fatalf("GetNote() = %+v, %v; want note 100", got, err)
	}
	if _, err = CreateNote(t.Context(), client, NoteCreateInput{ProjectID: "42", VulnerabilityID: "7", Body: "Looks real", CreatedAt: "2026-01-02T03:04:05Z"}); err != nil {
		t.Fatalf("CreateNote() error: %v", err)
	}
	var sent map[string]any
	if err = json.Unmarshal([]byte(createBody.Load().(string)), &sent); err != nil {
		t.Fatalf("create body: %v", err)
	}
	// A vulnerability cannot hold an internal note, so the create sends no
	// internal flag and no deprecated confidential one.
	if len(sent) != 2 || sent["body"] != "Looks real" || sent["created_at"] != "2026-01-02T03:04:05Z" {
		t.Errorf("create body = %v, want the body and the date alone", sent)
	}
	if _, err = UpdateNote(t.Context(), client, NoteUpdateInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 100, Body: "Edited"}); err != nil {
		t.Fatalf("UpdateNote() error: %v", err)
	}
	if got := updateBody.Load().(string); got != `{"body":"Edited"}` {
		t.Errorf("update body = %s, want the new body alone", got)
	}
	if err = DeleteNote(t.Context(), client, NoteDeleteInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 100}); err != nil || !deleted.Load() {
		t.Fatalf("DeleteNote() error = %v, deleted = %v", err, deleted.Load())
	}
}

// TestNotes_Errors covers the refusals of the five actions.
func TestNotes_Errors(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	tests := []struct {
		name   string
		call   func(context.Context, *gitlabclient.Client) error
		status int
		want   string
	}{
		{name: "list without project", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListNotes(ctx, c, NoteListInput{VulnerabilityID: "7"})
			return err
		}, want: "project_id"},
		{name: "list without vulnerability", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListNotes(ctx, c, NoteListInput{ProjectID: "42"})
			return err
		}, want: "vulnerability_id"},
		{name: "list not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListNotes(ctx, c, NoteListInput{ProjectID: "42", VulnerabilityID: "7"})
			return err
		}, status: http.StatusNotFound, want: "must belong to the project"},
		{name: "list broken page", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListNotes(ctx, c, NoteListInput{ProjectID: "42", VulnerabilityID: "7"})
			return err
		}, status: http.StatusOK, want: "vulnerability_note_list"},
		{name: "get without project", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetNote(ctx, c, NoteGetInput{VulnerabilityID: "7", NoteID: 1})
			return err
		}, want: "project_id"},
		{name: "create with a quick action that asks", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{ProjectID: "42", VulnerabilityID: "7", Body: "x\n/merge"})
			return err
		}, want: "confirm=true"},
		{name: "update with a quick action that asks", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 1, Body: "x\n/merge"})
			return err
		}, want: "confirm=true"},
		{name: "get without note", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetNote(ctx, c, NoteGetInput{ProjectID: "42", VulnerabilityID: "7"})
			return err
		}, want: "note_id"},
		{name: "get not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetNote(ctx, c, NoteGetInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 1})
			return err
		}, status: http.StatusNotFound, want: "vulnerability.note_list"},
		{name: "create without body", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{ProjectID: "42", VulnerabilityID: "7"})
			return err
		}, want: "body"},
		{name: "create bad date", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{ProjectID: "42", VulnerabilityID: "7", Body: "x", CreatedAt: "yesterday"})
			return err
		}, want: "created_at"},
		{name: "create without vulnerability", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{ProjectID: "42", Body: "x"})
			return err
		}, want: "vulnerability_id"},
		{name: "create not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{ProjectID: "42", VulnerabilityID: "7", Body: "x"})
			return err
		}, status: http.StatusNotFound, want: "vulnerability.list"},
		{name: "update without body", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 1})
			return err
		}, want: "body"},
		{name: "update without note", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{ProjectID: "42", VulnerabilityID: "7", Body: "x"})
			return err
		}, want: "note_id"},
		{name: "update forbidden", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 1, Body: "x"})
			return err
		}, status: http.StatusForbidden, want: "only the note's author"},
		{name: "update not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 1, Body: "x"})
			return err
		}, status: http.StatusNotFound, want: noteWriteHint},
		{name: "update server error", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 1, Body: "x"})
			return err
		}, status: http.StatusInternalServerError, want: "vulnerability_note_update"},
		{name: "delete without note", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteNote(ctx, c, NoteDeleteInput{ProjectID: "42", VulnerabilityID: "7"})
		}, want: "note_id"},
		{name: "delete not found", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteNote(ctx, c, NoteDeleteInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 1})
		}, status: http.StatusNotFound, want: "only the note's author"},
		{name: "delete forbidden", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteNote(ctx, c, NoteDeleteInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 1})
		}, status: http.StatusForbidden, want: noteWriteHint},
		{name: "delete server error", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteNote(ctx, c, NoteDeleteInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 1})
		}, status: http.StatusInternalServerError, want: "vulnerability_note_delete"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"message":"refused"}`
			if tt.status == http.StatusOK {
				body = `[{"id":1}, "not a note"]`
			}
			client, requests := countingClient(t, tt.status, body)
			assertRefused(t, tt.call(t.Context(), client), tt.want, tt.status, requests)
		})
	}
}

// TestNotes_CarryTheCallersContext holds each request to the handler's
// context.
func TestNotes_CarryTheCallersContext(t *testing.T) {
	calls := map[string]func(context.Context, *gitlabclient.Client) error{
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListNotes(ctx, c, NoteListInput{ProjectID: "42", VulnerabilityID: "7"})
			return err
		},
		"get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetNote(ctx, c, NoteGetInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 1})
			return err
		},
		"create": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{ProjectID: "42", VulnerabilityID: "7", Body: "x"})
			return err
		},
		"update": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 1, Body: "x"})
			return err
		},
		"delete": func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteNote(ctx, c, NoteDeleteInput{ProjectID: "42", VulnerabilityID: "7", NoteID: 1})
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestNotes_EndedContext_SendsNothing holds a note action to sending nothing
// under a context that already ended.
func TestNotes_EndedContext_SendsNothing(t *testing.T) {
	client, requests := countingClient(t, http.StatusOK, `{}`)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ListNotes(ctx, client, NoteListInput{ProjectID: "42", VulnerabilityID: "7"}); !errors.Is(err, context.Canceled) {
		t.Errorf("ListNotes() error = %v, want context.Canceled", err)
	}
	if requests.Load() != 0 {
		t.Errorf("sent %d requests under an ended context", requests.Load())
	}
}

// TestFormatNoteMarkdown covers the note card and the list.
func TestFormatNoteMarkdown(t *testing.T) {
	note := NoteOutput{ID: 100, Body: "Looks real", Internal: true}
	card := FormatNoteMarkdown(note)
	list := FormatNoteListMarkdown(NoteListOutput{Notes: []NoteOutput{note}})
	empty := FormatNoteListMarkdown(NoteListOutput{})
	for name, check := range map[string]struct{ got, want string }{
		"card title":  {card, "Vulnerability Note #100"},
		"card body":   {card, "Looks real"},
		"card hint":   {card, actionVulnNoteUpdate},
		"list title":  {list, "Vulnerability Notes"},
		"list hint":   {list, actionVulnNoteGet},
		"empty notes": {empty, "No vulnerability notes found."},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(check.got, check.want) {
				t.Errorf("Markdown lacks %q:\n%s", check.want, check.got)
			}
		})
	}
}
