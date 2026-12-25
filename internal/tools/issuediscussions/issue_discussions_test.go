// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// issue_discussions_test.go contains unit tests for the issue discussion MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package issuediscussions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// testDiscussionID identifies the test discussion ID constant used by this package.
	testDiscussionID = "abc123"
	// testProjectID identifies the test project ID constant used by this package.
	testProjectID = "1"
	// testProjectPath identifies the test project path constant used by this package.
	testProjectPath = "my/project"
	// fmtIDWant identifies the fmt ID want constant used by this package.
	fmtIDWant = "ID = %q, want %q"
)

// The operation each handler signs its errors with. They are spelled out here
// rather than exported from the handler file so a test compares the message a
// caller reads against a name written down independently: sharing one
// constant with the code would make every crossing agree with itself.
const (
	opList       = "issue_discussion_list"
	opGet        = "issue_discussion_get"
	opCreate     = "issue_discussion_create"
	opAddNote    = "issue_discussion_add_note"
	opUpdateNote = "issue_discussion_update_note"
	opDeleteNote = "issue_discussion_delete_note"
)

// assertRoute holds the request a handler built to the method and the path
// GitLab has to receive.
//
// The note handlers pass their identifiers positionally into client-go calls
// whose parameters are pairwise interchangeable: the project is typed `any`
// beside a `string` discussion id, and the issue iid sits beside the note id
// as two `int64`s. Exchanging either pair still compiles and still reaches a
// mock that answers whatever it is asked, so only the path names the note the
// call went to. It runs on the mock's goroutine, so it reports and never
// aborts.
func assertRoute(t *testing.T, r *http.Request, method, path string) {
	t.Helper()
	testutil.AssertRequestMethod(t, r, method)
	testutil.AssertRequestPath(t, r, path)
}

// TestList_Success verifies that List succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/1/issues/10/discussions (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestList_Success(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/1/issues/10/discussions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK,
			`[{"id":"abc123","individual_note":false,"notes":[{"id":1,"body":"Hello","author":{"username":"admin"},"created_at":"2026-01-01T00:00:00Z"}]}]`,
			testutil.PaginationHeaders{Page: "1", TotalPages: "1", Total: "1", PerPage: "20"})
	})
	client := testutil.NewTestClient(t, handler)

	out, err := List(t.Context(), client, ListInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Discussions) != 1 {
		t.Fatalf("got %d discussions, want 1", len(out.Discussions))
	}
	if out.Discussions[0].ID != testDiscussionID {
		t.Errorf(fmtIDWant, out.Discussions[0].ID, testDiscussionID)
	}
}

// TestGet_Success verifies that Get succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/1/issues/10/discussions/abc123 (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestGet_Success(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/1/issues/10/discussions/abc123" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		testutil.RespondJSON(w, http.StatusOK,
			`{"id":"abc123","individual_note":false,"notes":[{"id":1,"body":"test","author":{"username":"user1"},"created_at":"2026-01-01T00:00:00Z"}]}`)
	})
	client := testutil.NewTestClient(t, handler)

	out, err := Get(t.Context(), client, GetInput{ProjectID: testProjectID, IssueIID: 10, DiscussionID: testDiscussionID})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != testDiscussionID {
		t.Errorf(fmtIDWant, out.ID, testDiscussionID)
	}
}

// TestCreate_Success verifies that Create succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_Success(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		testutil.RespondJSON(w, http.StatusCreated,
			`{"id":"new123","individual_note":false,"notes":[{"id":5,"body":"New thread","author":{"username":"admin"},"created_at":"2026-01-01T00:00:00Z"}]}`)
	})
	client := testutil.NewTestClient(t, handler)

	out, err := Create(t.Context(), client, CreateInput{ProjectID: testProjectID, IssueIID: 10, Body: "New thread"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != "new123" {
		t.Errorf(fmtIDWant, out.ID, "new123")
	}
}

// TestAddNote_Success verifies that AddNote succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/1/issues/10/discussions/abc123/notes
// (POST) responds with HTTP Created.
// It asserts the returned output matches the expected fields, and that the
// project and the discussion id reached their own path segments: client-go
// takes the project as `any`, so passing the discussion id as the project
// compiles and still finds this mock.
func TestAddNote_Success(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertRoute(t, r, http.MethodPost, "/api/v4/projects/1/issues/10/discussions/abc123/notes")
		testutil.RespondJSON(w, http.StatusCreated,
			`{"id":99,"body":"Reply","author":{"username":"admin"},"created_at":"2026-01-01T00:00:00Z"}`)
	})
	client := testutil.NewTestClient(t, handler)

	out, err := AddNote(t.Context(), client, AddNoteInput{ProjectID: testProjectID, IssueIID: 10, DiscussionID: testDiscussionID, Body: "Reply"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 99 {
		t.Errorf("ID = %d, want 99", out.ID)
	}
}

// TestUpdateNote_Success verifies that UpdateNote succeeds when the GitLab API returns a valid response.
// The mock GitLab API at
// /api/v4/projects/1/issues/10/discussions/abc123/notes/99 (PUT) responds with
// HTTP OK.
// It asserts the returned output matches the expected fields, and that all four
// identifiers reached their own path segments: the issue iid and the note id
// are both int64 and the project is taken as `any` beside a string discussion
// id, so either pair could be handed over exchanged and still edit a note.
func TestUpdateNote_Success(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertRoute(t, r, http.MethodPut, "/api/v4/projects/1/issues/10/discussions/abc123/notes/99")
		testutil.RespondJSON(w, http.StatusOK,
			`{"id":99,"body":"Updated","author":{"username":"admin"},"created_at":"2026-01-01T00:00:00Z"}`)
	})
	client := testutil.NewTestClient(t, handler)

	out, err := UpdateNote(t.Context(), client, UpdateNoteInput{ProjectID: testProjectID, IssueIID: 10, DiscussionID: testDiscussionID, NoteID: 99, Body: "Updated"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Body != "Updated" {
		t.Errorf("body = %q, want %q", out.Body, "Updated")
	}
}

// TestUpdateNote_Resolved_IsSentAlone verifies that resolving and reopening a
// note send resolved, false included, and no body, which GitLab refuses beside
// it, and that editing the text sends no resolved.
func TestUpdateNote_Resolved_IsSentAlone(t *testing.T) {
	cases := []struct {
		name  string
		input UpdateNoteInput
		want  map[string]string
		gone  string
	}{
		{name: "resolve", input: UpdateNoteInput{Resolved: new(true)}, want: map[string]string{"resolved": "true"}, gone: "body"},
		{name: "reopen", input: UpdateNoteInput{Resolved: new(false)}, want: map[string]string{"resolved": "false"}, gone: "body"},
		{name: "edit", input: UpdateNoteInput{Body: "Updated"}, want: map[string]string{"body": `"Updated"`}, gone: "resolved"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordWrites(t, `{}`, `{"id":99,"body":"b","resolvable":true,"resolved":true,"author":{"username":"admin"}}`)
			tc.input.ProjectID, tc.input.IssueIID, tc.input.DiscussionID, tc.input.NoteID = testProjectID, 10, testDiscussionID, 99

			if _, err := UpdateNote(t.Context(), client, tc.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			recorder.AssertMembers(t, tc.want)
			if value, sent := recorder.Member(tc.gone); sent {
				t.Errorf("the request carries %s = %s beside what was asked", tc.gone, value)
			}
		})
	}
}

// TestUpdateNote_NeitherOrBothOfBodyAndResolved_IsRefused verifies that an
// edit naming neither of the two, or both, is refused before any request in
// words that name them.
func TestUpdateNote_NeitherOrBothOfBodyAndResolved_IsRefused(t *testing.T) {
	cases := []struct {
		name  string
		input UpdateNoteInput
		want  string
	}{
		{name: "neither", want: "pass body to replace the note's text, or resolved"},
		{name: "both", input: UpdateNoteInput{Body: "b", Resolved: new(true)}, want: "body and resolved are mutually exclusive"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.input.ProjectID, tc.input.IssueIID, tc.input.DiscussionID, tc.input.NoteID = testProjectID, 10, testDiscussionID, 99

			_, err := UpdateNote(t.Context(), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("UpdateNote() error = %v, want one saying %q", err, tc.want)
			}
		})
	}
}

// TestUpdateNote_ResolveRefused_NamesTheCause verifies that a refused
// resolution names the role it takes on 403 and what can be resolved on 400,
// not the authorship an edit of the text takes.
func TestUpdateNote_ResolveRefused_NamesTheCause(t *testing.T) {
	cases := []struct {
		name   string
		status int
		want   string
	}{
		{name: "role", status: http.StatusForbidden, want: "at least the Reporter role"},
		{name: "not resolvable", status: http.StatusBadRequest, want: "only a note of a discussion thread can be resolved"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, `{"message":"refused"}`)
			}))

			_, err := UpdateNote(t.Context(), client, UpdateNoteInput{ProjectID: testProjectID, IssueIID: 10, DiscussionID: testDiscussionID, NoteID: 99, Resolved: new(true)})
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "only the note author") {
				t.Errorf("UpdateNote() error = %v, want one saying %q", err, tc.want)
			}
		})
	}
}

// TestDeleteNote_Success verifies that DeleteNote succeeds when the GitLab API returns a valid response.
// The mock GitLab API at
// /api/v4/projects/1/issues/10/discussions/abc123/notes/99 (DELETE) responds
// with HTTP No Content.
// It asserts that a 204 is reported as success; the handler publishes no
// output, so the path is the only record of which note was deleted, and the
// identifiers are pairwise interchangeable at the call site (issue iid beside
// note id as int64s, project taken as `any` beside a string discussion id).
func TestDeleteNote_Success(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertRoute(t, r, http.MethodDelete, "/api/v4/projects/1/issues/10/discussions/abc123/notes/99")
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, handler)

	err := DeleteNote(t.Context(), client, DeleteNoteInput{ProjectID: testProjectID, IssueIID: 10, DiscussionID: testDiscussionID, NoteID: 99})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestList_AppliesListOptions verifies that List wires page/per_page into the
// outbound request query through toolutil.ApplyListOptions and sends no
// order_by or sort, which the route does not declare (issue 1670).
func TestList_AppliesListOptions(t *testing.T) {
	var gotQuery url.Values
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
	client := testutil.NewTestClient(t, handler)

	_, err := List(t.Context(), client, ListInput{
		ProjectID: "42",
		IssueIID:  10,
		Page:      3, PerPage: 25,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	wants := map[string]string{
		"page":     "3",
		"per_page": "25",
	}
	for key, want := range wants {
		t.Run(key, func(t *testing.T) {
			if got := gotQuery.Get(key); got != want {
				t.Errorf("query %q = %q, want %q", key, got, want)
			}
		})
	}
	for _, key := range []string{"order_by", "sort"} {
		t.Run("no_"+key, func(t *testing.T) {
			if gotQuery.Has(key) {
				t.Errorf("query carries %q = %q, want it absent", key, gotQuery.Get(key))
			}
		})
	}
}

// sentBody runs call against a client whose GitLab records the request body
// and answers with response, and returns that body decoded.
func sentBody(t *testing.T, response string, call func(*gitlabclient.Client) error) map[string]any {
	t.Helper()
	var raw []byte
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "unreadable request body", http.StatusInternalServerError)
			return
		}
		raw = b
		testutil.RespondJSON(w, http.StatusOK, response)
	}))
	if err := call(client); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	var sent map[string]any
	if err := json.Unmarshal(raw, &sent); err != nil {
		t.Fatalf("request body %q is not a JSON object: %v", raw, err)
	}
	return sent
}

// TestHandlers_SendTheBodyAndTheBackdateApart asserts that each writing
// handler puts the caller's Markdown under body and, for the two that create
// a note, the backdate under created_at, in their own keys. The edit sends no
// created_at, since its route neither declares nor reads one (issue 1670).
//
// The tests this replaced looked for the timestamp anywhere in the request,
// which the two fields trading places satisfies just as well: both are
// optional strings on the input, so a handler sending the timestamp as the
// note's text and the text as the backdate passed: the note would read
// "2025-01-01T00:00:00Z" and the backdate would be dropped as unparseable.
// Neither gate can see it, because swapping two assignments changes no branch.
func TestHandlers_SendTheBodyAndTheBackdateApart(t *testing.T) {
	const (
		backdate = "2025-01-01T00:00:00Z"
		text     = "the note a caller wrote"
	)

	tests := []struct {
		name      string
		response  string
		backdated bool
		call      func(*gitlabclient.Client) error
	}{
		{"Create", discussionJSONCoverage, true, func(c *gitlabclient.Client) error {
			_, err := Create(context.Background(), c, CreateInput{
				ProjectID: testProjectID, IssueIID: 10, Body: text, CreatedAt: backdate,
			})
			return err
		}},
		{"AddNote", noteJSONCoverage, true, func(c *gitlabclient.Client) error {
			_, err := AddNote(context.Background(), c, AddNoteInput{
				ProjectID: testProjectID, IssueIID: 10, DiscussionID: testDiscussionID, Body: text, CreatedAt: backdate,
			})
			return err
		}},
		{"UpdateNote", noteJSONCoverage, false, func(c *gitlabclient.Client) error {
			_, err := UpdateNote(context.Background(), c, UpdateNoteInput{
				ProjectID: testProjectID, IssueIID: 10, DiscussionID: testDiscussionID, NoteID: 99, Body: text,
			})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sent := sentBody(t, tt.response, tt.call)
			if sent["body"] != text {
				t.Errorf("body = %v, want %q", sent["body"], text)
			}
			createdAt, carried := sent["created_at"]
			switch {
			case tt.backdated && createdAt != backdate:
				t.Errorf("created_at = %v, want %q", createdAt, backdate)
			case !tt.backdated && carried:
				t.Errorf("created_at = %v, want none sent", createdAt)
			}
		})
	}
}

// TestFormatListMarkdownString_Empty verifies that a list with no discussions
// renders the empty message alone: no heading, no pagination line and no
// guidance section, since there is nothing for a reader to act on.
func TestFormatListMarkdownString_Empty(t *testing.T) {
	md := FormatListMarkdownString(ListOutput{})
	if md != "No issue discussions found.\n" {
		t.Errorf("got %q, want empty message", md)
	}
}

// ---------------------------------------------------------------------------
// assertRequiredField verifies that err is the refusal a handler writes for a
// missing required field: it opens with the operation that declined and the
// field it wanted, in that order.
//
// The operation is asserted, not just the field, because it is the only part
// of the message that says which of the six handlers refused. Every handler
// here writes the same four field names, so a message carrying a sibling's
// operation tells the caller its call went somewhere it never went, and no
// gate sees it: an operation label is a string literal, not a branch.
// ---------------------------------------------------------------------------.
func assertRequiredField(t *testing.T, err error, operation, field string) {
	t.Helper()
	want := operation + ": " + field + " is required"
	if err == nil {
		t.Fatalf("expected error starting with %q, got nil", want)
	}
	if !strings.HasPrefix(err.Error(), want) {
		t.Errorf("error %q does not start with %q", err.Error(), want)
	}
}

// TestIssueIIDRequired_Validation asserts that every handler refuses an
// omitted issue_iid itself, naming its own operation and the field, and that
// none of them reaches GitLab: the mock is a [testutil.ForbiddenHandler], so
// a guard that let the zero through would fail the subtest twice over.
func TestIssueIIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	const pid = testProjectPath

	tests := []struct {
		name string
		op   string
		fn   func() error
	}{
		{"List", opList, func() error { _, e := List(ctx, client, ListInput{ProjectID: pid, IssueIID: 0}); return e }},
		{"Get", opGet, func() error {
			_, e := Get(ctx, client, GetInput{ProjectID: pid, IssueIID: 0, DiscussionID: testDiscussionID})
			return e
		}},
		{"Create", opCreate, func() error {
			_, e := Create(ctx, client, CreateInput{ProjectID: pid, IssueIID: 0, Body: "x"})
			return e
		}},
		{"AddNote", opAddNote, func() error {
			_, e := AddNote(ctx, client, AddNoteInput{ProjectID: pid, IssueIID: 0, DiscussionID: testDiscussionID, Body: "x"})
			return e
		}},
		{"UpdateNote", opUpdateNote, func() error {
			_, e := UpdateNote(ctx, client, UpdateNoteInput{ProjectID: pid, IssueIID: 0, DiscussionID: testDiscussionID, NoteID: 1, Body: "x"})
			return e
		}},
		{"DeleteNote", opDeleteNote, func() error {
			return DeleteNote(ctx, client, DeleteNoteInput{ProjectID: pid, IssueIID: 0, DiscussionID: testDiscussionID, NoteID: 1})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertRequiredField(t, tt.fn(), tt.op, "issue_iid")
		})
	}
}

// TestNoteIDRequired_Validation asserts that both handlers taking a note_id
// name themselves and the missing field, for the value an omitted field
// decodes to (zero) as well as for a negative one, and that neither reaches
// GitLab: the mock is a [testutil.ForbiddenHandler], so a guard that let
// either value through would fail the subtest and the no-request assertion
// alike.
//
// Each handler is held at both values because the guard is a boundary, and a
// test that pins only one side of it leaves the other free to move. An MCP
// caller who leaves note_id out sends the zero, never a negative, so a guard
// narrowed to "< 0" would send GitLab a request against note 0 and answer the
// model with a remote 404 about permissions instead of naming the field it
// forgot — while a suite checking DeleteNote at -1 alone stayed green.
func TestNoteIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	const pid = testProjectPath

	updateNote := func(noteID int64) error {
		_, e := UpdateNote(ctx, client, UpdateNoteInput{ProjectID: pid, IssueIID: 10, DiscussionID: testDiscussionID, NoteID: noteID, Body: "x"})
		return e
	}
	deleteNote := func(noteID int64) error {
		return DeleteNote(ctx, client, DeleteNoteInput{ProjectID: pid, IssueIID: 10, DiscussionID: testDiscussionID, NoteID: noteID})
	}

	tests := []struct {
		name   string
		op     string
		fn     func(int64) error
		noteID int64
	}{
		{"UpdateNote_Omitted", opUpdateNote, updateNote, 0},
		{"UpdateNote_Negative", opUpdateNote, updateNote, -1},
		{"DeleteNote_Omitted", opDeleteNote, deleteNote, 0},
		{"DeleteNote_Negative", opDeleteNote, deleteNote, -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertRequiredField(t, tt.fn(tt.noteID), tt.op, "note_id")
		})
	}
}

// TestProjectIDRequired_Validation asserts that every handler refuses an
// omitted project_id itself, naming its own operation and the field, without
// reaching GitLab.
func TestProjectIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()

	tests := []struct {
		name string
		op   string
		fn   func() error
	}{
		{"List", opList, func() error { _, e := List(ctx, client, ListInput{IssueIID: 10}); return e }},
		{"Get", opGet, func() error {
			_, e := Get(ctx, client, GetInput{IssueIID: 10, DiscussionID: testDiscussionID})
			return e
		}},
		{"Create", opCreate, func() error { _, e := Create(ctx, client, CreateInput{IssueIID: 10, Body: "x"}); return e }},
		{"AddNote", opAddNote, func() error {
			_, e := AddNote(ctx, client, AddNoteInput{IssueIID: 10, DiscussionID: testDiscussionID, Body: "x"})
			return e
		}},
		{"UpdateNote", opUpdateNote, func() error {
			_, e := UpdateNote(ctx, client, UpdateNoteInput{IssueIID: 10, DiscussionID: testDiscussionID, NoteID: 1, Body: "x"})
			return e
		}},
		{"DeleteNote", opDeleteNote, func() error {
			return DeleteNote(ctx, client, DeleteNoteInput{IssueIID: 10, DiscussionID: testDiscussionID, NoteID: 1})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertRequiredField(t, tt.fn(), tt.op, "project_id")
		})
	}
}

// TestDiscussionIDRequired_Validation asserts that every discussion-scoped
// handler refuses an omitted discussion_id itself, naming its own operation
// and the field, without reaching GitLab.
func TestDiscussionIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	const pid = testProjectPath

	tests := []struct {
		name string
		op   string
		fn   func() error
	}{
		{"Get", opGet, func() error { _, e := Get(ctx, client, GetInput{ProjectID: pid, IssueIID: 10}); return e }},
		{"AddNote", opAddNote, func() error {
			_, e := AddNote(ctx, client, AddNoteInput{ProjectID: pid, IssueIID: 10, Body: "x"})
			return e
		}},
		{"UpdateNote", opUpdateNote, func() error {
			_, e := UpdateNote(ctx, client, UpdateNoteInput{ProjectID: pid, IssueIID: 10, NoteID: 1, Body: "x"})
			return e
		}},
		{"DeleteNote", opDeleteNote, func() error {
			return DeleteNote(ctx, client, DeleteNoteInput{ProjectID: pid, IssueIID: 10, NoteID: 1})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertRequiredField(t, tt.fn(), tt.op, "discussion_id")
		})
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// ---------------------------------------------------------------------------
// Format*Markdown tests — populated + empty
// ---------------------------------------------------------------------------.

// TestFormatListMarkdownString_Populated renders two threads of three notes
// between them and asserts the heading, every thread id, every author, every
// body and every timestamp reach the page, and that it closes with this
// formatter's own guidance.
func TestFormatListMarkdownString_Populated(t *testing.T) {
	out := ListOutput{
		Discussions: []Output{
			{
				ID:             "disc1",
				IndividualNote: false,
				Notes: []*toolutil.DiscussionThreadNoteOutput{
					{ID: 1, Body: "First note", Author: &toolutil.NoteUserOutput{Username: "alice"}, CreatedAt: "2026-01-01T00:00:00Z"},
					{ID: 2, Body: "Second note", Author: &toolutil.NoteUserOutput{Username: "bob"}, CreatedAt: "2026-01-02T00:00:00Z"},
				},
			},
			{
				ID:             "disc2",
				IndividualNote: true,
				Notes: []*toolutil.DiscussionThreadNoteOutput{
					{ID: 3, Body: "Solo note", Author: &toolutil.NoteUserOutput{Username: "carol"}, CreatedAt: "2026-01-03T00:00:00Z"},
				},
			},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}
	md := FormatListMarkdownString(out)
	for _, want := range []string{
		"Issue Discussions (2)",
		"disc1", "disc2",
		"@alice", "@bob", "@carol",
		"First note", "Second note", "Solo note",
		"1 Jan 2026 00:00 UTC", "2 Jan 2026 00:00 UTC", "3 Jan 2026 00:00 UTC",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("FormatListMarkdownString missing %q", want)
			}
		})
	}
	t.Run("hints", func(t *testing.T) {
		if !strings.HasSuffix(md, discussionListHints) {
			t.Errorf("list guidance:\n got %q\nwant suffix %q", md, discussionListHints)
		}
	})
}

// discussionListHints is the guidance section the issue discussion list ends
// with, in the order the formatter passes it. It is asserted whole because a
// hint is a string literal no gate reads: the two could trade places, or one
// could be the thread card's, and every mutant would still die.
const discussionListHints = "\n\n---\n\U0001F4A1 **Next steps:**\n" +
	"- Use action 'issue.discussion_get' to see a full discussion, given its discussion_id\n" +
	"- Use action 'issue.discussion_add_note' to reply to a discussion\n"

// discussionCardHints is the same for the single-thread card, whose two hints
// are deliberately not the list's: a reader holding one thread is told how to
// reply to it and how to edit a note in it, not how to fetch it again.
const discussionCardHints = "\n\n---\n\U0001F4A1 **Next steps:**\n" +
	"- Use action 'issue.discussion_add_note' to reply to this discussion\n" +
	"- Use action 'issue.discussion_update_note' to edit a note, given its note_id\n"

// TestFormatMarkdownString_Populated renders one thread and asserts its
// heading, both authors, both bodies and both timestamps reach the card, and
// that it closes with the thread card's own guidance rather than the list's.
func TestFormatMarkdownString_Populated(t *testing.T) {
	out := Output{
		ID:             "disc-abc",
		IndividualNote: false,
		Notes: []*toolutil.DiscussionThreadNoteOutput{
			{ID: 10, Body: "Hello world", Author: &toolutil.NoteUserOutput{Username: "alice"}, CreatedAt: "2026-01-01T00:00:00Z"},
			{ID: 11, Body: "Reply here", Author: &toolutil.NoteUserOutput{Username: "bob"}, CreatedAt: "2026-01-02T00:00:00Z"},
		},
	}
	md := FormatMarkdownString(out)
	for _, want := range []string{
		"Discussion disc-abc",
		"@alice", "@bob",
		"Hello world", "Reply here",
		"1 Jan 2026 00:00 UTC", "2 Jan 2026 00:00 UTC",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("FormatMarkdownString missing %q", want)
			}
		})
	}
	t.Run("hints", func(t *testing.T) {
		if !strings.HasSuffix(md, discussionCardHints) {
			t.Errorf("thread card guidance:\n got %q\nwant suffix %q", md, discussionCardHints)
		}
	})
}

// TestFormatMarkdownString_Empty verifies that a zero thread still renders the
// card's heading, so a caller reading the result sees what it is looking at
// rather than an empty response.
func TestFormatMarkdownString_Empty(t *testing.T) {
	md := FormatMarkdownString(Output{})
	if !strings.Contains(md, "Discussion") {
		t.Error("FormatMarkdownString should contain Discussion header for empty output")
	}
}

// TestFormatNoteMarkdownString_Populated renders one note and asserts the card
// whole (heading, author, time, body and the two hints in order) because a
// card assembled from the right pieces in the wrong places passes every
// substring check.
func TestFormatNoteMarkdownString_Populated(t *testing.T) {
	out := NoteOutput{
		ID:        42,
		Body:      "Great work!",
		Author:    &toolutil.NoteUserOutput{Username: "reviewer"},
		CreatedAt: "2026-03-01T10:00:00Z",
	}
	md := FormatNoteMarkdownString(out)
	want := "## Discussion Note #42\n\n" +
		"- **Author**: @reviewer\n" +
		"- **Created**: 1 Mar 2026 10:00 UTC\n" +
		"- **Body**: Great work!\n" +
		discussionNoteCardHints
	if md != want {
		t.Errorf("note card:\n got %q\nwant %q", md, want)
	}
}

// discussionNoteCardHints is the guidance section every issue discussion
// note card ends with.
const discussionNoteCardHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
	"- Use action 'issue.discussion_update_note' to edit this note, given its note_id\n" +
	"- Use action 'issue.discussion_delete_note' to remove this note, given its note_id\n"

// TestFormatNoteMarkdownString_Empty verifies that a zero note renders the
// heading and the hints alone: no author, time or body row is written for a
// value GitLab did not send, and the heading names no note #0.
func TestFormatNoteMarkdownString_Empty(t *testing.T) {
	md := FormatNoteMarkdownString(NoteOutput{})
	want := "## Discussion Note\n\n" + strings.TrimPrefix(discussionNoteCardHints, "\n")
	if md != want {
		t.Errorf("empty note card:\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// Converter tests — noteToOutput, toOutput, toListOutput
// ---------------------------------------------------------------------------.

// TestNoteToOutput_AllFields drives Create against a thread whose single note
// carries every field GitLab sends, and asserts each one arrives on the
// published note: id, body, author, the system flag and both timestamps.
func TestNoteToOutput_AllFields(t *testing.T) {
	// Exercise noteToOutput via Create which returns noteToOutput(note).
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{
"id":"d1",
"individual_note":false,
"notes":[{
"id":500,
"body":"Full note",
"author":{"username":"alice"},
"system":true,
"created_at":"2026-01-15T10:30:00Z",
"updated_at":"2026-01-16T11:00:00Z"
}]
}`)
	})
	client := testutil.NewTestClient(t, handler)

	out, err := Create(t.Context(), client, CreateInput{ProjectID: "42", IssueIID: 10, Body: "x"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Notes) != 1 {
		t.Fatalf("got %d notes, want 1", len(out.Notes))
	}
	n := out.Notes[0]
	if n.ID != 500 {
		t.Errorf("ID = %d, want 500", n.ID)
	}
	if n.Body != "Full note" {
		t.Errorf("Body = %q, want %q", n.Body, "Full note")
	}
	if n.Author == nil || n.Author.Username != "alice" {
		t.Errorf("Author = %+v, want username %q", n.Author, "alice")
	}
	if !n.System {
		t.Error("System = false, want true")
	}
	if n.CreatedAt != "2026-01-15T10:30:00Z" {
		t.Errorf("CreatedAt = %q, want %q", n.CreatedAt, "2026-01-15T10:30:00Z")
	}
	if n.UpdatedAt != "2026-01-16T11:00:00Z" {
		t.Errorf("UpdatedAt = %q, want %q", n.UpdatedAt, "2026-01-16T11:00:00Z")
	}
}

// TestNoteToOutput_NoUpdatedAt asserts that a note GitLab sends without
// updated_at publishes an empty one rather than borrowing created_at, and
// that the fields beside it still arrive.
func TestNoteToOutput_NoUpdatedAt(t *testing.T) {
	// GitLab always returns created_at; updated_at may be absent.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{
			"id":"ts001",
			"individual_note":false,
			"notes":[{
				"id":400,
				"body":"no updated_at",
				"author":{"id":1,"username":"tester"},
				"system":false,
				"created_at":"2026-01-15T10:30:00Z"
			}]
		}`)
	})
	client := testutil.NewTestClient(t, handler)

	out, err := Create(t.Context(), client, CreateInput{ProjectID: "42", IssueIID: 10, Body: "no updated_at"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	n := out.Notes[0]
	if n.UpdatedAt != "" {
		t.Errorf("UpdatedAt = %q, want empty when not provided", n.UpdatedAt)
	}
	if n.Author == nil || n.Author.Username != "tester" {
		t.Errorf("Author = %+v, want username %q", n.Author, "tester")
	}
	if n.CreatedAt != "2026-01-15T10:30:00Z" {
		t.Errorf("CreatedAt = %q, want %q", n.CreatedAt, "2026-01-15T10:30:00Z")
	}
}

// TestNoteToOutput_EmptyAuthor asserts that the author object GitLab sends
// empty on a system note is published as an empty object rather than dropped,
// so a reader dereferencing it does not meet a nil.
func TestNoteToOutput_EmptyAuthor(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{
"id":"ea001",
"individual_note":false,
"notes":[{
"id":401,
"body":"system note",
"author":{},
"system":true,
"created_at":"2026-01-01T00:00:00Z"
}]
}`)
	})
	client := testutil.NewTestClient(t, handler)

	out, err := Create(t.Context(), client, CreateInput{ProjectID: "42", IssueIID: 10, Body: "system note"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	n := out.Notes[0]
	// The author object is always present on a note; an empty one has no
	// username.
	if n.Author == nil || n.Author.Username != "" {
		t.Errorf("Author = %+v, want an empty author object", n.Author)
	}
}

// TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported verifies the one
// failure the captured response adds to every handler here: GitLab's answer
// decodes for the SDK and not for the fields this package reads beside it,
// which is a fault in the type naming them and is reported rather than
// swallowed. A string where a note's `imported` is a bool is the shape, on
// a note alone, inside a thread, and inside a list of threads.
//
// Each refusal is then held to naming the handler that made the call. The
// operation reaches [toolutil.CapturedThread] and its two siblings as an
// argument, so it is an assignment rather than a branch and no gate can be
// wrong about it, while a caller reading "issue_discussion_get" after asking
// for a list is told about a call it never made.
func TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		note := `{"id":1,"body":"x","author":{"id":1,"username":"u"},"imported":"not-a-bool"}`
		thread := `{"id":"d1","individual_note":false,"notes":[` + note + `]}`
		body := thread
		switch {
		case strings.Contains(r.URL.Path, "/notes"):
			body = note
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/discussions"):
			body = "[" + thread + "]"
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	calls := []struct {
		name string
		op   string
		call func() error
	}{
		{"list", opList, func() error {
			_, err := List(t.Context(), client, ListInput{ProjectID: "42", IssueIID: 10})
			return err
		}},
		{"get", opGet, func() error {
			_, err := Get(t.Context(), client, GetInput{ProjectID: "42", IssueIID: 10, DiscussionID: "d1"})
			return err
		}},
		{"create", opCreate, func() error {
			_, err := Create(t.Context(), client, CreateInput{ProjectID: "42", IssueIID: 10, Body: "x"})
			return err
		}},
		{"add note", opAddNote, func() error {
			_, err := AddNote(t.Context(), client, AddNoteInput{ProjectID: "42", IssueIID: 10, DiscussionID: "d1", Body: "x"})
			return err
		}},
		{"update note", opUpdateNote, func() error {
			_, err := UpdateNote(t.Context(), client, UpdateNoteInput{ProjectID: "42", IssueIID: 10, DiscussionID: "d1", NoteID: 1, Body: "x"})
			return err
		}},
	}

	cases := make([]testutil.CapturedCase, 0, len(calls))
	for _, c := range calls {
		cases = append(cases, testutil.CapturedCase{Name: c.name, Call: c.call})
	}
	testutil.AssertCapturedDecodeFailures(t, cases)

	for _, c := range calls {
		t.Run(c.name+" names its operation", func(t *testing.T) {
			err := c.call()
			if err == nil {
				t.Fatalf("expected the capture's decode failure from %s, got nil", c.op)
			}
			if !strings.HasPrefix(err.Error(), c.op+": ") {
				t.Errorf("error %q does not name the operation %q", err.Error(), c.op)
			}
		})
	}
}

// TestToOutput_MultipleNotes asserts that a thread of three notes reaches the
// caller whole and in order: the thread's id and individual_note flag, the
// note count, and the authors at both ends of the slice.
func TestToOutput_MultipleNotes(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{
"id":"multi001",
"individual_note":true,
"notes":[
{"id":1,"body":"First","author":{"username":"alice"},"created_at":"2026-01-01T00:00:00Z"},
{"id":2,"body":"Second","author":{"username":"bob"},"created_at":"2026-01-02T00:00:00Z"},
{"id":3,"body":"Third","author":{"username":"carol"},"created_at":"2026-01-03T00:00:00Z"}
]
}`)
	})
	client := testutil.NewTestClient(t, handler)

	out, err := Get(t.Context(), client, GetInput{ProjectID: "42", IssueIID: 10, DiscussionID: "multi001"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != "multi001" {
		t.Errorf("ID = %q, want %q", out.ID, "multi001")
	}
	if !out.IndividualNote {
		t.Error("IndividualNote = false, want true")
	}
	if len(out.Notes) != 3 {
		t.Fatalf("got %d notes, want 3", len(out.Notes))
	}
	if out.Notes[0].Author == nil || out.Notes[0].Author.Username != "alice" {
		t.Errorf("Notes[0].Author = %+v, want username %q", out.Notes[0].Author, "alice")
	}
	if out.Notes[2].Author == nil || out.Notes[2].Author.Username != "carol" {
		t.Errorf("Notes[2].Author = %+v, want username %q", out.Notes[2].Author, "carol")
	}
}

// TestToListOutput_MultipleDiscussions asserts that a page of two threads
// keeps its order and that the pagination block is filled from GitLab's own
// headers rather than from the page's length.
func TestToListOutput_MultipleDiscussions(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK,
			`[
{"id":"d1","individual_note":false,"notes":[{"id":1,"body":"A","author":{"username":"alice"},"created_at":"2026-01-01T00:00:00Z"}]},
{"id":"d2","individual_note":true,"notes":[{"id":2,"body":"B","author":{"username":"bob"},"created_at":"2026-01-02T00:00:00Z"}]}
]`,
			testutil.PaginationHeaders{Page: "1", TotalPages: "2", Total: "5", PerPage: "2", NextPage: "2"})
	})
	client := testutil.NewTestClient(t, handler)

	out, err := List(t.Context(), client, ListInput{
		ProjectID: "42",
		IssueIID:  10,
		Page:      1, PerPage: 2,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Discussions) != 2 {
		t.Fatalf("got %d discussions, want 2", len(out.Discussions))
	}
	if out.Discussions[0].ID != "d1" {
		t.Errorf("Discussions[0].ID = %q, want %q", out.Discussions[0].ID, "d1")
	}
	if out.Discussions[1].ID != "d2" {
		t.Errorf("Discussions[1].ID = %q, want %q", out.Discussions[1].ID, "d2")
	}
	if out.Pagination.TotalItems != 5 {
		t.Errorf("Pagination.TotalItems = %d, want 5", out.Pagination.TotalItems)
	}
}

// TestToListOutput_EmptyList asserts that an issue with no discussions is
// answered with an empty list rather than an error.
func TestToListOutput_EmptyList(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{Page: "1", TotalPages: "1", Total: "0", PerPage: "20"})
	})
	client := testutil.NewTestClient(t, handler)

	out, err := List(t.Context(), client, ListInput{ProjectID: "42", IssueIID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Discussions) != 0 {
		t.Errorf("got %d discussions, want 0", len(out.Discussions))
	}
}

// ---------------------------------------------------------------------------
// Context cancellation for all 6 handlers
// ---------------------------------------------------------------------------.

// TestHandlers_CancelledContext_RefuseBeforeTheCall asserts that every handler
// checks the context first and hands the caller the cancellation unchanged.
//
// The mock is a [testutil.ForbiddenHandler], so nothing may reach GitLab, and
// the error must be [context.Canceled] itself rather than an operation-signed
// wrap. The second half is what the tests this replaced were missing: they
// asserted only that some error came back, which a handler that skipped the
// guard would produce anyway: the transport refuses a canceled request on its
// own, and the handler would then report it as a GitLab failure, telling the
// caller its issue or thread could not be found when the call was simply
// abandoned.
func TestHandlers_CancelledContext_RefuseBeforeTheCall(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	tests := []struct {
		name string
		call func(context.Context) error
	}{
		{"List", func(ctx context.Context) error {
			_, err := List(ctx, client, ListInput{ProjectID: "42", IssueIID: 10})
			return err
		}},
		{"Get", func(ctx context.Context) error {
			_, err := Get(ctx, client, GetInput{ProjectID: "42", IssueIID: 10, DiscussionID: testDiscussionID})
			return err
		}},
		{"Create", func(ctx context.Context) error {
			_, err := Create(ctx, client, CreateInput{ProjectID: "42", IssueIID: 10, Body: "x"})
			return err
		}},
		{"AddNote", func(ctx context.Context) error {
			_, err := AddNote(ctx, client, AddNoteInput{ProjectID: "42", IssueIID: 10, DiscussionID: testDiscussionID, Body: "x"})
			return err
		}},
		{"UpdateNote", func(ctx context.Context) error {
			_, err := UpdateNote(ctx, client, UpdateNoteInput{ProjectID: "42", IssueIID: 10, DiscussionID: testDiscussionID, NoteID: 100, Body: "x"})
			return err
		}},
		{"DeleteNote", func(ctx context.Context) error {
			return DeleteNote(ctx, client, DeleteNoteInput{ProjectID: "42", IssueIID: 10, DiscussionID: testDiscussionID, NoteID: 100})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(testutil.CancelledCtx(t))
			if err == nil {
				t.Fatal("expected context.Canceled error, got nil")
			}
			if !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
			if err.Error() != context.Canceled.Error() {
				t.Errorf("error %q was reported as a GitLab failure; want the bare cancellation", err.Error())
			}
		})
	}
}

// ---------------------------------------------------------------------------
// API error paths for all 6 handlers
// ---------------------------------------------------------------------------.

// apiErrorCase is one handler's refusal contract: the operation it signs its
// errors with, the status it classifies with a hint of its own, the hint it
// attaches there, a status it does not classify, and the call that drives it
// against a client whose GitLab answers a given status.
type apiErrorCase struct {
	name     string
	op       string
	hint     string
	call     func(*gitlabclient.Client) error
	hinted   int
	unhinted int
}

// apiErrorCases returns that contract for each of the six handlers.
func apiErrorCases() []apiErrorCase {
	return []apiErrorCase{
		{
			name: "List", op: opList,
			hinted: http.StatusNotFound, unhinted: http.StatusForbidden,
			hint: "verify project_id and issue_iid with issue.get",
			call: func(c *gitlabclient.Client) error {
				_, err := List(context.Background(), c, ListInput{ProjectID: "42", IssueIID: 10})
				return err
			},
		},
		{
			name: "Get", op: opGet,
			hinted: http.StatusNotFound, unhinted: http.StatusForbidden,
			hint: "verify discussion_id with issue.discussion_list",
			call: func(c *gitlabclient.Client) error {
				_, err := Get(context.Background(), c, GetInput{ProjectID: "42", IssueIID: 10, DiscussionID: testDiscussionID})
				return err
			},
		},
		{
			name: "Create", op: opCreate,
			hinted: http.StatusNotFound, unhinted: http.StatusForbidden,
			hint: "verify project_id and issue_iid with issue.get; creating discussions requires Reporter role or higher",
			call: func(c *gitlabclient.Client) error {
				_, err := Create(context.Background(), c, CreateInput{ProjectID: "42", IssueIID: 10, Body: "x"})
				return err
			},
		},
		{
			name: "AddNote", op: opAddNote,
			hinted: http.StatusNotFound, unhinted: http.StatusForbidden,
			hint: "verify discussion_id with issue.discussion_list",
			call: func(c *gitlabclient.Client) error {
				_, err := AddNote(context.Background(), c, AddNoteInput{ProjectID: "42", IssueIID: 10, DiscussionID: testDiscussionID, Body: "x"})
				return err
			},
		},
		{
			name: "UpdateNote", op: opUpdateNote,
			hinted: http.StatusForbidden, unhinted: http.StatusNotFound,
			hint: "only the note author can edit a discussion note",
			call: func(c *gitlabclient.Client) error {
				_, err := UpdateNote(context.Background(), c, UpdateNoteInput{ProjectID: "42", IssueIID: 10, DiscussionID: testDiscussionID, NoteID: 100, Body: "x"})
				return err
			},
		},
		{
			name: "DeleteNote", op: opDeleteNote,
			hinted: http.StatusForbidden, unhinted: http.StatusNotFound,
			hint: "only the note author or a Maintainer can delete a discussion note",
			call: func(c *gitlabclient.Client) error {
				return DeleteNote(context.Background(), c, DeleteNoteInput{ProjectID: "42", IssueIID: 10, DiscussionID: testDiscussionID, NoteID: 100})
			},
		},
	}
}

// statusClient returns a client whose GitLab answers every request with code.
func statusClient(t *testing.T, code int) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, code, `{"message":"refused"}`)
	}))
}

// TestHandlers_APIError_CarryTheirOwnOperationAndHint asserts what a caller
// actually reads when GitLab refuses: the error opens with the operation that
// made the call, and it carries that handler's own suggestion at the status
// that handler classifies: 404 for the four reads and writes that can be
// pointed at the wrong project, issue or thread, 403 for the two note actions
// GitLab refuses on authorship.
//
// The second half of each case is what makes the first half mean something. A
// handler that classified any status would attach its hint to a refusal it
// knows nothing about, so the same call is driven at a status it does not
// classify and the hint must be absent there.
//
// Both halves are invisible to the mutation and condition gates, which see a
// branch taken and not the literal it hands the caller: the six hints could be
// dealt out to the wrong handlers, or the two status constants swapped, with
// every gate still green. The suite this replaced asserted only that an error
// came back.
func TestHandlers_APIError_CarryTheirOwnOperationAndHint(t *testing.T) {
	for _, tt := range apiErrorCases() {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(statusClient(t, tt.hinted))
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if !strings.HasPrefix(err.Error(), tt.op+": ") {
				t.Errorf("error %q does not name the operation %q", err.Error(), tt.op)
			}
			if !strings.Contains(err.Error(), "Suggestion: "+tt.hint) {
				t.Errorf("error %q missing its own hint %q", err.Error(), tt.hint)
			}

			other := tt.call(statusClient(t, tt.unhinted))
			if other == nil {
				t.Fatal(errExpectedAPI)
			}
			if !strings.HasPrefix(other.Error(), tt.op+": ") {
				t.Errorf("error %q does not name the operation %q", other.Error(), tt.op)
			}
			if strings.Contains(other.Error(), tt.hint) {
				t.Errorf("error %q carries the %d hint on a %d refusal", other.Error(), tt.hinted, tt.unhinted)
			}
		})
	}
}

const (
	// errExpectedAPI identifies the err expected API constant used by this package.
	errExpectedAPI = "expected API error, got nil"
	// fmtUnexpErr identifies the fmt unexp err constant used by this package.
	fmtUnexpErr = "unexpected error: %v"
	// discussionJSONCoverage identifies the discussion JSON coverage constant used by this package.
	discussionJSONCoverage = `{
"id":"abc123",
"individual_note":false,
"notes":[{
"id":300,
"body":"comment",
"author":{"id":1,"username":"jmrplens"},
"created_at":"2026-03-02T12:00:00Z",
"updated_at":"2026-03-02T12:00:00Z"
}]
}`

	// noteJSONCoverage identifies the note JSON coverage constant used by this package.
	noteJSONCoverage = `{
"id":300,
"body":"reply",
"author":{"id":1,"username":"jmrplens"},
"created_at":"2026-03-02T12:00:00Z",
"updated_at":"2026-03-02T12:00:00Z"
}`
)

// TestUpdateNote_CreatedAt_IsRefusedBeforeAnyRequest verifies the edit of an
// issue discussion note offers no created_at and refuses one as a field the
// input does not have, before any request (issue 1670). PUT
// .../issues/:noteable_id/discussions/:discussion_id/notes/:note_id declares
// only body and resolved in the pinned live record (19.6.1-ee), and
// update_note in lib/api/helpers/notes_helpers.rb reads body and confidential
// alone, so the creation time the field promised to override was never
// changed.
func TestUpdateNote_CreatedAt_IsRefusedBeforeAnyRequest(t *testing.T) {
	route := toolutil.RouteAction(testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), UpdateNote)
	props, _ := route.InputSchema["properties"].(map[string]any)
	if _, offered := props["created_at"]; offered {
		t.Errorf("input schema offers created_at, which the update route drops")
	}
	_, err := route.Handler(t.Context(), map[string]any{
		"project_id": "42", "issue_iid": 1, "discussion_id": "d1", "note_id": 7, "body": "b",
		"created_at": "2025-01-01T00:00:00Z",
	})
	if err == nil || !strings.Contains(err.Error(), `unknown field "created_at"`) {
		t.Errorf("Handler() error = %v, want created_at refused as an unknown field", err)
	}
}

// TestWrites_CreatedAtThatIsNotATimestamp_IsRefusedBeforeAnyRequest verifies
// the two writes that can backdate a note refuse a created_at they cannot
// read, naming the field and quoting the value, before any request. The
// parser before it answered nil for such a value and the note was dated now
// (issue 1308).
func TestWrites_CreatedAtThatIsNotATimestamp_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	writes := map[string]func() error{
		"create": func() error {
			_, err := Create(ctx, client, CreateInput{ProjectID: "42", IssueIID: 1, Body: "b", CreatedAt: "not-a-date"})
			return err
		},
		"add_note": func() error {
			_, err := AddNote(ctx, client, AddNoteInput{ProjectID: "42", IssueIID: 1, DiscussionID: "d1", Body: "b", CreatedAt: "not-a-date"})
			return err
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			err := write()
			if err == nil || !strings.Contains(err.Error(), "created_at must be an ISO 8601 timestamp") || !strings.Contains(err.Error(), `"not-a-date"`) {
				t.Errorf("%s error = %v, want the created_at refusal quoting the value", name, err)
			}
		})
	}
}

// TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest verifies
// that the three writes of an issue discussion refuse a body that carries a
// quick action the guard asks about, before any request, naming what the line
// does and how to proceed ([toolutil.ConfirmQuickActions]). GitLab runs such
// a line when it saves the note, so the note would move the issue unasked,
// which issue.move asks about.
func TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	const text = "Done.\n/move group/app"
	writes := map[string]func() error{
		"create": func() error {
			_, err := Create(ctx, client, CreateInput{ProjectID: "42", IssueIID: 1, Body: text})
			return err
		},
		"add_note": func() error {
			_, err := AddNote(ctx, client, AddNoteInput{ProjectID: "42", IssueIID: 1, DiscussionID: "d1", Body: text})
			return err
		},
		"update_note": func() error {
			_, err := UpdateNote(ctx, client, UpdateNoteInput{ProjectID: "42", IssueIID: 1, DiscussionID: "d1", NoteID: 7, Body: text})
			return err
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			err := write()
			if err == nil || !strings.Contains(err.Error(), "moves the item to another project or group (`/move group/app`)") || !strings.Contains(err.Error(), "confirm=true") {
				t.Errorf("%s error = %v, want the refusal that asks about the quick action", name, err)
			}
		})
	}
}

// TestWrites_CommandsOnlyBody_PublishTheCommandsAndNoNote verifies that a
// thread create, a reply and an edit GitLab answers with its commands-only
// 202, a body of quick actions alone that it ran and kept as no note,
// publish what the commands did rather than a thread or note with no ID, and
// that the edit names note 100 as the note GitLab deleted.
func TestWrites_CommandsOnlyBody_PublishTheCommandsAndNoNote(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.NoteCommandsOnlyHandler())
	writes := []struct {
		name    string
		write   func() (any, string, error)
		deleted int64
	}{
		{name: "create", write: func() (any, string, error) {
			out, err := Create(t.Context(), client, CreateInput{ProjectID: testProjectID, IssueIID: 10, Body: "/label ~bug"})
			return out, FormatMarkdownString(out), err
		}},
		{name: "reply", write: func() (any, string, error) {
			out, err := AddNote(t.Context(), client, AddNoteInput{ProjectID: testProjectID, IssueIID: 10, DiscussionID: testDiscussionID, Body: "/label ~bug"})
			return out, FormatNoteMarkdownString(out), err
		}},
		{name: "update", deleted: 100, write: func() (any, string, error) {
			out, err := UpdateNote(t.Context(), client, UpdateNoteInput{ProjectID: testProjectID, IssueIID: 10, DiscussionID: testDiscussionID, NoteID: 100, Body: "/label ~bug"})
			return out, FormatNoteMarkdownString(out), err
		}},
	}
	for _, tc := range writes {
		t.Run(tc.name, func(t *testing.T) {
			out, md, err := tc.write()
			if err != nil {
				t.Fatalf("%s() error = %v", tc.name, err)
			}
			testutil.AssertNoteCommandsOnly(t, out, md, tc.deleted)
		})
	}
}

// TestWrites_UnreadableCommandsOnlyAnswer_SayTheWriteRan verifies that a
// thread create, a reply and an edit GitLab answers with 202 and a body
// client-go cannot decode fail as a write that ran and must not be sent
// again, the edit naming note 100 as gone, rather than as a failed write a
// model would retry. client-go fails the call itself on such a body, so this
// is the handler's error branch, not the capture reader.
func TestWrites_UnreadableCommandsOnlyAnswer_SayTheWriteRan(t *testing.T) {
	for bodyName, body := range testutil.UnreadableCommandsOnlyBodies {
		t.Run(bodyName, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.NoteAcceptedHandler(body))
			_, err := Create(t.Context(), client, CreateInput{ProjectID: testProjectID, IssueIID: 10, Body: "/label ~bug"})
			testutil.AssertCommandsOnlyUnreadable(t, err, 0)
			_, err = AddNote(t.Context(), client, AddNoteInput{ProjectID: testProjectID, IssueIID: 10, DiscussionID: testDiscussionID, Body: "/label ~bug"})
			testutil.AssertCommandsOnlyUnreadable(t, err, 0)
			_, err = UpdateNote(t.Context(), client, UpdateNoteInput{ProjectID: testProjectID, IssueIID: 10, DiscussionID: testDiscussionID, NoteID: 100, Body: "/label ~bug"})
			testutil.AssertCommandsOnlyUnreadable(t, err, 100)
		})
	}
}
