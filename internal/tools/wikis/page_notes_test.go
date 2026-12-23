// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// page_notes_test.go covers the five actions on the comments of a project
// wiki page: the route each sends, with the page's metadata ID in the path,
// the query and body they carry, what they answer, the refusals and their
// hints, the context each request carries, and the two Markdown cards.
package wikis

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// pathPageNotes is the list and create route for page meta 7 of project 42.
	pathPageNotes = "/api/v4/projects/42/wiki_pages/7/notes"
	// pathPageNote is the route of note 9 on that page.
	pathPageNote = pathPageNotes + "/9"
	// pageNoteJSON is one note as GitLab's Note entity sends it, with the two
	// keys client-go's Note does not model.
	pageNoteJSON = `{"id":9,"body":"Nice page","author":{"id":1,"username":"alice"},"created_at":"2026-01-15T10:00:00Z",` +
		`"system":false,"internal":true,"noteable_type":"WikiPage::Meta","noteable_id":7,"imported":true,"imported_from":"github"}`
)

// TestListNotes_Success_SendsTheQueryAndReadsTheNotes holds the list to the
// route GitLab mounts, every param it declares, the notes it answers with what
// the capture adds, and the pagination the headers carry.
func TestListNotes_Success_SendsTheQueryAndReadsTheNotes(t *testing.T) {
	var query map[string]string
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+pathPageNotes, func(w http.ResponseWriter, r *http.Request) {
		query = map[string]string{}
		for key := range r.URL.Query() {
			query[key] = r.URL.Query().Get(key)
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, "["+pageNoteJSON+"]",
			testutil.PaginationHeaders{Page: "2", PerPage: "1", Total: "3", TotalPages: "3", NextPage: "3", PrevPage: "1"})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListNotes(t.Context(), client, NoteListInput{
		ProjectID: "42", WikiPageMetaID: 7, ActivityFilter: "only_comments", OrderBy: "updated_at", Sort: "asc",
		Page: 2, PerPage: 1,
	})
	if err != nil {
		t.Fatalf("ListNotes() error: %v", err)
	}
	want := map[string]string{"activity_filter": "only_comments", "order_by": "updated_at", "sort": "asc", "page": "2", "per_page": "1"}
	if !maps.Equal(query, want) {
		t.Errorf("query = %v, want exactly %v", query, want)
	}
	if len(out.Notes) != 1 {
		t.Fatalf("len(Notes) = %d, want 1", len(out.Notes))
	}
	note := out.Notes[0]
	if note.ID != 9 || note.Body != "Nice page" || !note.Internal || note.NoteableType != "WikiPage::Meta" || note.NoteableID != 7 {
		t.Errorf("note = %+v, want note 9 on WikiPage::Meta 7, internal", note)
	}
	if !note.Imported || note.ImportedFrom != "github" {
		t.Errorf("Imported = %v, ImportedFrom = %q, want the captured true and github", note.Imported, note.ImportedFrom)
	}
	if out.Pagination.Page != 2 || out.Pagination.NextPage != 3 || out.Pagination.TotalItems != 3 {
		t.Errorf("Pagination = %+v, want page 2 of 3 with 3 next", out.Pagination)
	}
}

// TestListNotes_NoOptions_SendsNoQuery holds the list to leaving every
// optional param to GitLab's default when the caller names none.
func TestListNotes_NoOptions_SendsNoQuery(t *testing.T) {
	var rawQuery string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawQuery = r.URL.RawQuery
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	out, err := ListNotes(t.Context(), client, NoteListInput{ProjectID: "42", WikiPageMetaID: 7})
	if err != nil {
		t.Fatalf("ListNotes() error: %v", err)
	}
	if rawQuery != "" {
		t.Errorf("query = %q, want none", rawQuery)
	}
	if len(out.Notes) != 0 {
		t.Errorf("Notes = %v, want none", out.Notes)
	}
}

// TestGetNote_Success_ReadsTheNote holds the read of one comment to its
// route, with the project path as one escaped segment.
func TestGetNote_Success_ReadsTheNote(t *testing.T) {
	var gotPath string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		testutil.RespondJSON(w, http.StatusOK, pageNoteJSON)
	}))
	out, err := GetNote(t.Context(), client, NoteGetInput{ProjectID: "group/project", WikiPageMetaID: 7, NoteID: 9})
	if err != nil {
		t.Fatalf("GetNote() error: %v", err)
	}
	if want := "/api/v4/projects/group%2Fproject/wiki_pages/7/notes/9"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	if out.ID != 9 || toolutil.NoteOutput(out).AuthorUsername() != "alice" || !out.Imported {
		t.Errorf("note = %+v, want note 9 by alice, imported", out)
	}
}

// TestCreateNote_Success_SendsTheBody holds the create to the POST of the
// list route and the body it carries: the text, internal when given and the
// timestamp it backdates to.
func TestCreateNote_Success_SendsTheBody(t *testing.T) {
	tests := []struct {
		name  string
		input NoteCreateInput
		want  map[string]any
	}{
		{
			name:  "body only",
			input: NoteCreateInput{ProjectID: "42", WikiPageMetaID: 7, Body: "Nice page"},
			want:  map[string]any{"body": "Nice page"},
		},
		{
			name:  "internal and backdated",
			input: NoteCreateInput{ProjectID: "42", WikiPageMetaID: 7, Body: "Nice page", Internal: new(true), CreatedAt: "2026-01-15T10:00:00Z"},
			want:  map[string]any{"body": "Nice page", "internal": true, "created_at": "2026-01-15T10:00:00Z"},
		},
		{
			name:  "internal false is sent",
			input: NoteCreateInput{ProjectID: "42", WikiPageMetaID: 7, Body: "Nice page", Internal: new(false)},
			want:  map[string]any{"body": "Nice page", "internal": false},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got map[string]any
			mux := http.NewServeMux()
			mux.HandleFunc("POST "+pathPageNotes, func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				if err := json.Unmarshal(raw, &got); err != nil {
					t.Errorf("body %q is not JSON: %v", raw, err)
				}
				testutil.RespondJSON(w, http.StatusCreated, pageNoteJSON)
			})
			client := testutil.NewTestClient(t, mux)
			out, err := CreateNote(t.Context(), client, tt.input)
			if err != nil {
				t.Fatalf("CreateNote() error: %v", err)
			}
			if out.ID != 9 {
				t.Errorf("ID = %d, want 9", out.ID)
			}
			if len(got) != len(tt.want) {
				t.Errorf("body = %v, want %v", got, tt.want)
			}
			for key, value := range tt.want {
				if got[key] != value {
					t.Errorf("body %s = %v, want %v", key, got[key], value)
				}
			}
		})
	}
}

// TestUpdateNote_Success_SendsTheBody holds the update to the PUT of the
// note's route and the one key it sends.
func TestUpdateNote_Success_SendsTheBody(t *testing.T) {
	var got map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("PUT "+pathPageNote, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Errorf("body %q is not JSON: %v", raw, err)
		}
		testutil.RespondJSON(w, http.StatusOK, pageNoteJSON)
	})
	client := testutil.NewTestClient(t, mux)
	out, err := UpdateNote(t.Context(), client, NoteUpdateInput{ProjectID: "42", WikiPageMetaID: 7, NoteID: 9, Body: "Edited"})
	if err != nil {
		t.Fatalf("UpdateNote() error: %v", err)
	}
	if len(got) != 1 || got["body"] != "Edited" {
		t.Errorf("body = %v, want only the edited text", got)
	}
	if out.ID != 9 {
		t.Errorf("ID = %d, want 9", out.ID)
	}
}

// TestDeleteNote_Success_SendsTheDelete holds the delete to the DELETE of the
// note's route.
func TestDeleteNote_Success_SendsTheDelete(t *testing.T) {
	var requests atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE "+pathPageNote, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)
	if err := DeleteNote(t.Context(), client, NoteDeleteInput{ProjectID: "42", WikiPageMetaID: 7, NoteID: 9}); err != nil {
		t.Fatalf("DeleteNote() error: %v", err)
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
}

// pageNoteCall runs one of the five actions and returns its error.
type pageNoteCall func(context.Context, *gitlabclient.Client) error

// pageNoteCalls returns one valid call of each action, keyed by its name.
func pageNoteCalls() map[string]pageNoteCall {
	return map[string]pageNoteCall{
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListNotes(ctx, c, NoteListInput{ProjectID: "42", WikiPageMetaID: 7})
			return err
		},
		"get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetNote(ctx, c, NoteGetInput{ProjectID: "42", WikiPageMetaID: 7, NoteID: 9})
			return err
		},
		"create": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{ProjectID: "42", WikiPageMetaID: 7, Body: "b"})
			return err
		},
		"update": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{ProjectID: "42", WikiPageMetaID: 7, NoteID: 9, Body: "b"})
			return err
		},
		"delete": func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteNote(ctx, c, NoteDeleteInput{ProjectID: "42", WikiPageMetaID: 7, NoteID: 9})
		},
	}
}

// TestPageNotes_InvalidInput_RefusedBeforeAnyRequest covers every check the
// five actions make before they send anything.
func TestPageNotes_InvalidInput_RefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name     string
		call     pageNoteCall
		wantText string
	}{
		{"list without project", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListNotes(ctx, c, NoteListInput{WikiPageMetaID: 7})
			return err
		}, "project_id"},
		{"list without page", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListNotes(ctx, c, NoteListInput{ProjectID: "42"})
			return err
		}, "wiki_page_meta_id"},
		{"get without project", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetNote(ctx, c, NoteGetInput{WikiPageMetaID: 7, NoteID: 9})
			return err
		}, "project_id"},
		{"get without note", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetNote(ctx, c, NoteGetInput{ProjectID: "42", WikiPageMetaID: 7})
			return err
		}, "note_id"},
		{"create without page", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{ProjectID: "42", Body: "b"})
			return err
		}, "wiki_page_meta_id"},
		{"create without body", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{ProjectID: "42", WikiPageMetaID: 7})
			return err
		}, "body"},
		{"create with a bad timestamp", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateNote(ctx, c, NoteCreateInput{ProjectID: "42", WikiPageMetaID: 7, Body: "b", CreatedAt: "yesterday"})
			return err
		}, "created_at"},
		{"update without page", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{ProjectID: "42", NoteID: 9, Body: "b"})
			return err
		}, "wiki_page_meta_id"},
		{"update without note", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{ProjectID: "42", WikiPageMetaID: 7, Body: "b"})
			return err
		}, "note_id"},
		{"update without body", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNote(ctx, c, NoteUpdateInput{ProjectID: "42", WikiPageMetaID: 7, NoteID: 9})
			return err
		}, "body"},
		{"delete without project", func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteNote(ctx, c, NoteDeleteInput{WikiPageMetaID: 7, NoteID: 9})
		}, "project_id"},
		{"delete without note", func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteNote(ctx, c, NoteDeleteInput{ProjectID: "42", WikiPageMetaID: 7})
		}, "note_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			}))
			err := tt.call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Errorf("error = %v, want one naming %s", err, tt.wantText)
			}
			if n := requests.Load(); n != 0 {
				t.Errorf("requests = %d, want none before the input is valid", n)
			}
		})
	}
}

// TestPageNotes_Refusals_CarryTheirHints holds each action's refusals to the
// hint that names what to check: a 404 the page's metadata ID, a permission
// refusal of a write who may make it, and a create's 400 the body's limits.
func TestPageNotes_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		action   string
		status   int
		wantText string
	}{
		{"list", http.StatusNotFound, "wiki_page_meta_id"},
		{"get", http.StatusNotFound, "wiki_page_meta_id"},
		{"create", http.StatusNotFound, "wiki_page_meta_id"},
		{"update", http.StatusNotFound, "wiki_page_meta_id"},
		{"delete", http.StatusNotFound, "wiki_page_meta_id"},
		{"create", http.StatusForbidden, "permission to comment"},
		{"update", http.StatusForbidden, "author or a Maintainer"},
		{"delete", http.StatusForbidden, "author or a Maintainer"},
		{"create", http.StatusBadRequest, "1,000,000 characters"},
		{"list", http.StatusInternalServerError, "wikiNoteList"},
	}
	calls := pageNoteCalls()
	for _, tt := range tests {
		t.Run(tt.action+"/"+http.StatusText(tt.status), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			err := calls[tt.action](t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Errorf("error = %v, want one containing %q", err, tt.wantText)
			}
		})
	}
}

// TestPageNotes_Requests_CarryTheHandlersContext proves each action's request
// carries the caller's context: the context ends when the request reaches the
// mock, so the handler returns context.Canceled only if the request was sent
// with it.
func TestPageNotes_Requests_CarryTheHandlersContext(t *testing.T) {
	for name, call := range pageNoteCalls() {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, pageNoteJSON)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
			}
		})
	}
}

// TestPageNotes_CancelledContext_SendsNothing holds each action to returning
// the caller's cancellation before it builds a request.
func TestPageNotes_CancelledContext_SendsNothing(t *testing.T) {
	for name, call := range pageNoteCalls() {
		t.Run(name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, pageNoteJSON)
			}))
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
			if n := requests.Load(); n != 0 {
				t.Errorf("requests = %d, want none", n)
			}
		})
	}
}

// TestPageNotes_RequestNotBuilt_ReturnsTheErrorAndSendsNothing holds each
// action to the error client-go reports when it cannot build the request,
// under the operation the caller asked for, and to sending nothing after it.
// The path is formatted from an escaped project and two integers and the
// bodies are plain structs, so no input makes the build fail.
func TestPageNotes_RequestNotBuilt_ReturnsTheErrorAndSendsNothing(t *testing.T) {
	calls := pageNoteCalls()
	for name, want := range map[string]struct{ op, method, path string }{
		"list":   {"wikiNoteList", http.MethodGet, pathPageNotes},
		"get":    {"wikiNoteGet", http.MethodGet, pathPageNote},
		"create": {"wikiNoteCreate", http.MethodPost, pathPageNotes},
		"update": {"wikiNoteUpdate", http.MethodPut, pathPageNote},
		"delete": {"wikiNoteDelete", http.MethodDelete, pathPageNote},
	} {
		t.Run(name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := calls[name](t.Context(), client)
			refused.AssertOnly(t, err, want.method, want.path)
			if err != nil && !strings.HasPrefix(err.Error(), want.op+": ") {
				t.Errorf("error = %v, want it reported under %s", err, want.op)
			}
		})
	}
}

// TestPageNotes_UndecodableAnswer_IsAnError holds the reads of a body the
// note shape cannot hold to an error rather than an empty note.
func TestPageNotes_UndecodableAnswer_IsAnError(t *testing.T) {
	for name, call := range pageNoteCalls() {
		if name == "delete" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `"not a note"`)
			}))
			if err := call(t.Context(), client); err == nil {
				t.Error("error = nil for an answer that is no note, want the decode failure")
			}
		})
	}
}

// TestPageNotes_CapturedKeyOfAnotherType_IsAnError holds the reads to the
// capture that reads what client-go's Note does not model: a body whose
// imported key is not the boolean GitLab sends decodes into the SDK's note,
// which has no such field, and fails the capture, which is reported rather
// than answered as a note without it.
func TestPageNotes_CapturedKeyOfAnotherType_IsAnError(t *testing.T) {
	for name, call := range pageNoteCalls() {
		if name == "delete" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				note := `{"id":9,"body":"b","imported":"yes"}`
				if name == "list" {
					note = "[" + note + "]"
				}
				testutil.RespondJSON(w, http.StatusOK, note)
			}))
			if err := call(t.Context(), client); err == nil {
				t.Error("error = nil for a note whose imported key is a string, want the capture's decode failure")
			}
		})
	}
}

// TestFormatNoteMarkdown_RendersTheNoteCard verifies the card of one wiki
// page note: its heading, author, internal flag, body and the next steps
// naming the canonical note actions.
func TestFormatNoteMarkdown_RendersTheNoteCard(t *testing.T) {
	var note NoteOutput
	if err := json.Unmarshal([]byte(pageNoteJSON), &note); err != nil {
		t.Fatal(err)
	}
	got := FormatNoteMarkdown(note)
	if missing := missingFrom(got, "## Wiki Page Note #9", "@alice", "Internal note", "Nice page", "wiki.note_update", "wiki.note_delete"); len(missing) != 0 {
		t.Errorf("card is missing %q:\n%s", missing, got)
	}
}

// missingFrom lists the wanted texts a rendered card does not contain.
func missingFrom(rendered string, wanted ...string) []string {
	var missing []string
	for _, want := range wanted {
		if !strings.Contains(rendered, want) {
			missing = append(missing, want)
		}
	}
	return missing
}

// TestFormatNoteListMarkdown_RendersTheTableAndTheEmptyList verifies the list
// card, with its Internal column and next steps, and the message an empty
// page reads.
func TestFormatNoteListMarkdown_RendersTheTableAndTheEmptyList(t *testing.T) {
	var note NoteOutput
	if err := json.Unmarshal([]byte(pageNoteJSON), &note); err != nil {
		t.Fatal(err)
	}
	got := FormatNoteListMarkdown(NoteListOutput{Notes: []NoteOutput{note}})
	if missing := missingFrom(got, "Wiki Page Notes", "Internal", "alice", "wiki.note_get", "wiki.note_create"); len(missing) != 0 {
		t.Errorf("list is missing %q:\n%s", missing, got)
	}
	if empty := FormatNoteListMarkdown(NoteListOutput{}); !strings.Contains(empty, "No wiki page notes found.") {
		t.Errorf("empty list = %q, want the empty message", empty)
	}
}

// TestPageNoteFormatters_AreRegistered verifies both output types resolve
// through the shared Markdown registry, which is how a tool result reaches
// its formatter at runtime.
func TestPageNoteFormatters_AreRegistered(t *testing.T) {
	note := NoteOutput{ID: 9, Body: "b"}
	list := NoteListOutput{Notes: []NoteOutput{note}}
	cases := []struct {
		name     string
		output   any
		rendered string
	}{
		{name: "NoteOutput", output: note, rendered: FormatNoteMarkdown(note)},
		{name: "NoteListOutput", output: list, rendered: FormatNoteListMarkdown(list)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolutil.MarkdownForResult(tc.output); got == nil || len(got.Content) == 0 {
				t.Fatalf("MarkdownForResult(%T) = %#v, want the registered card", tc.output, got)
			}
			if tc.rendered == "" {
				t.Error("formatter rendered nothing")
			}
		})
	}
}

// TestActionSpecs_PageNoteGuidance holds each page comment action to the
// guidance it publishes: the page's metadata ID on all five, the note ID on
// the three that name one comment, and the extra entries of the list, the
// create and the update.
func TestActionSpecs_PageNoteGuidance(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	byTool := wikiSpecsByTool(t, ActionSpecs(client))
	tests := []struct {
		tool string
		want []string
	}{
		{"gitlab_wiki_note_list", []string{"wiki_page_meta_id", "activity_filter"}},
		{"gitlab_wiki_note_get", []string{"wiki_page_meta_id", "note_id"}},
		{"gitlab_wiki_note_create", []string{"wiki_page_meta_id", "body", "created_at"}},
		{"gitlab_wiki_note_update", []string{"wiki_page_meta_id", "note_id", "body"}},
		{"gitlab_wiki_note_delete", []string{"wiki_page_meta_id", "note_id"}},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			spec, ok := byTool[tt.tool]
			if !ok {
				t.Fatalf("missing spec for %s", tt.tool)
			}
			for _, name := range tt.want {
				if _, has := spec.ParameterGuidance[name]; !has {
					t.Errorf("ParameterGuidance lacks %s: %v", name, spec.ParameterGuidance)
				}
			}
			if _, has := spec.ParameterGuidance["note_id"]; has != strings.Contains(strings.Join(tt.want, ","), "note_id") {
				t.Errorf("note_id guidance present = %v, want it only on the actions that name one note", has)
			}
		})
	}
	if _, has := byTool["gitlab_wiki_get"].ParameterGuidance["wiki_page_meta_id"]; has {
		t.Error("wiki.get carries the page comments' guidance, want it on the note actions alone")
	}
}

// TestActionSpecs_PageNoteListEnums holds the list to the values GitLab
// accepts for its three enumerated params.
func TestActionSpecs_PageNoteListEnums(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	spec := wikiSpecsByTool(t, ActionSpecs(client))["gitlab_wiki_note_list"]
	want := map[string]int{"activity_filter": 3, "order_by": 2, "sort": 2}
	got := map[string]int{}
	for _, override := range spec.InputSchemaOverrides {
		if enum, ok := override.Values["enum"].([]any); ok {
			got[override.PropertyPath] = len(enum)
		}
	}
	if !maps.Equal(got, want) {
		t.Errorf("enum sizes = %v, want %v", got, want)
	}
}
