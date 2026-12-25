// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package issuenotes

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Test endpoint paths and JSON response fixtures for issue note operation tests.
const (
	pathIssueNotes        = "/api/v4/projects/42/issues/10/notes"
	noteJSONSimple        = `{"id":100,"body":"Looks good to me","author":{"username":"alice"},"system":false,"internal":false,"created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-15T10:00:00Z"}`
	noteJSONInternal      = `{"id":101,"body":"Internal note","author":{"username":"bob"},"system":false,"internal":true,"created_at":"2026-01-15T11:00:00Z","updated_at":"2026-01-15T11:00:00Z"}`
	noteJSONSystem        = `{"id":102,"body":"changed the description","author":{"username":"admin"},"system":true,"internal":false,"created_at":"2026-01-15T12:00:00Z","updated_at":"2026-01-15T12:00:00Z"}`
	testNoteLGTM          = "Looks good to me"
	fmtIssueNoteListErr   = "List() unexpected error: %v"
	fmtIssueNoteCreateErr = "Create() unexpected error: %v"
	testProjectID         = "42"
	fmtBodyWant           = "out.Body = %q, want %q"
	testUpdatedText       = "Updated text"
)

// TestIssueNoteCreate_Success verifies IssueNoteCreate when success.
func TestIssueNoteCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssueNotes {
			testutil.RespondJSON(w, http.StatusCreated, noteJSONSimple)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		IssueIID:  10,
		Body:      testNoteLGTM,
	})
	if err != nil {
		t.Fatalf(fmtIssueNoteCreateErr, err)
	}
	if out.ID != 100 {
		t.Errorf("out.ID = %d, want 100", out.ID)
	}
	if out.Body != testNoteLGTM {
		t.Errorf(fmtBodyWant, out.Body, testNoteLGTM)
	}
	if out.Author == nil || out.Author.Username != "alice" {
		t.Errorf("out.Author = %+v, want username alice", out.Author)
	}
	if out.Internal {
		t.Error("out.Internal = true, want false")
	}
	if out.System {
		t.Error("out.System = true, want false")
	}
}

// TestIssueNote_CreateInternal verifies IssueNote when create internal.
func TestIssueNote_CreateInternal(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssueNotes {
			testutil.RespondJSON(w, http.StatusCreated, noteJSONInternal)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		IssueIID:  10,
		Body:      "Internal note",
		Internal:  new(true),
	})
	if err != nil {
		t.Fatalf(fmtIssueNoteCreateErr, err)
	}
	if !out.Internal {
		t.Error("out.Internal = false, want true")
	}
}

// TestCreate_InternalFlag_ReachesTheRequestBody holds what the handler sends
// GitLab, rather than what the fixture answers back. TestIssueNote_CreateInternal
// above asserts out.Internal, which is read from a canned response that says
// internal:true however the request was built, so the guard copying
// input.Internal onto the options can be inverted and nothing fails — and an
// inverted guard posts a note the caller asked to keep internal as a public
// comment on the issue, which cannot be taken back. An explicit false is
// asserted for the mirror-image reason: it is a pointer to false rather than an
// absent value, so GitLab must be told false and not left to its own default.
func TestCreate_InternalFlag_ReachesTheRequestBody(t *testing.T) {
	tests := []struct {
		name     string
		internal *bool
		fragment string
		wantIn   bool
	}{
		{name: "True", internal: new(true), fragment: `"internal":true`, wantIn: true},
		{name: "ExplicitFalse", internal: new(false), fragment: `"internal":false`, wantIn: true},
		{name: "Unset", internal: nil, fragment: "internal", wantIn: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != pathIssueNotes {
					http.NotFound(w, r)
					return
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read body: %v", err)
					http.Error(w, "read body", http.StatusInternalServerError)
					return
				}
				if got := strings.Contains(string(body), tt.fragment); got != tt.wantIn {
					t.Errorf("body = %s, contains %q = %v, want %v", body, tt.fragment, got, tt.wantIn)
				}
				testutil.RespondJSON(w, http.StatusCreated, noteJSONInternal)
			}))

			if _, err := Create(context.Background(), client, CreateInput{
				ProjectID: testProjectID,
				IssueIID:  10,
				Body:      "Internal note",
				Internal:  tt.internal,
			}); err != nil {
				t.Fatalf(fmtIssueNoteCreateErr, err)
			}
		})
	}
}

// TestIssueNoteCreate_APIError verifies IssueNoteCreate when API error.
func TestIssueNoteCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		IssueIID:  10,
		Body:      "test",
	})
	if err == nil {
		t.Fatal("Create() expected error for 403, got nil")
	}
}

// TestIssueNoteCreate_CancelledContext verifies IssueNoteCreate when cancelled context.
func TestIssueNoteCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := Create(ctx, client, CreateInput{
		ProjectID: testProjectID,
		IssueIID:  10,
		Body:      "test",
	})
	if err == nil {
		t.Fatal("Create() expected error for canceled context, got nil")
	}
}

// TestIssueNoteList_Success verifies IssueNoteList when success.
func TestIssueNoteList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssueNotes {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+noteJSONSimple+`,`+noteJSONSystem+`]`, testutil.PaginationHeaders{
				Page: "1", PerPage: "20", Total: "2", TotalPages: "1",
			})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: testProjectID,
		IssueIID:  10,
	})
	if err != nil {
		t.Fatalf(fmtIssueNoteListErr, err)
	}
	if len(out.Notes) != 2 {
		t.Fatalf("len(out.Notes) = %d, want 2", len(out.Notes))
	}
	if out.Notes[0].ID != 100 {
		t.Errorf("out.Notes[0].ID = %d, want 100", out.Notes[0].ID)
	}
	if out.Notes[1].System != true {
		t.Error("out.Notes[1].System = false, want true")
	}
}

// TestIssueNoteList_Empty verifies IssueNoteList when empty.
func TestIssueNoteList_Empty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssueNotes {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: testProjectID,
		IssueIID:  10,
	})
	if err != nil {
		t.Fatalf(fmtIssueNoteListErr, err)
	}
	if len(out.Notes) != 0 {
		t.Errorf("len(out.Notes) = %d, want 0", len(out.Notes))
	}
}

// TestIssueNoteList_Pagination verifies IssueNoteList when pagination.
func TestIssueNoteList_Pagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssueNotes {
			q := r.URL.Query()
			if q.Get("page") != "2" {
				t.Errorf("expected page=2, got %q", q.Get("page"))
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+noteJSONSimple+`]`, testutil.PaginationHeaders{
				Page: "2", PerPage: "10", Total: "11", TotalPages: "2", PrevPage: "1",
			})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: testProjectID,
		IssueIID:  10,
		Page:      2, PerPage: 10,
	})
	if err != nil {
		t.Fatalf(fmtIssueNoteListErr, err)
	}
	if out.Pagination.Page != 2 {
		t.Errorf("out.Pagination.Page = %d, want 2", out.Pagination.Page)
	}
	if out.Pagination.TotalPages != 2 {
		t.Errorf("out.Pagination.TotalPages = %d, want 2", out.Pagination.TotalPages)
	}
}

// TestIssueNoteCreate_SuccessEnrichedFields verifies IssueNoteCreate when success enriched fields.
func TestIssueNoteCreate_SuccessEnrichedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssueNotes {
			testutil.RespondJSON(w, http.StatusCreated, `{
"id":150,"body":"Threaded comment",
"author":{"username":"charlie"},
"system":false,"internal":false,
"created_at":"2026-02-01T10:00:00Z","updated_at":"2026-02-01T10:00:00Z",
"resolvable":true,"resolved":false,
"noteable_type":"Issue",
"type":"DiscussionNote"
}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		IssueIID:  10,
		Body:      "Threaded comment",
	})
	if err != nil {
		t.Fatalf(fmtIssueNoteCreateErr, err)
	}
	if !out.Resolvable {
		t.Error("out.Resolvable = false, want true")
	}
	if out.Resolved {
		t.Error("out.Resolved = true, want false")
	}
	if out.NoteableType != "Issue" {
		t.Errorf("out.NoteableType = %q, want %q", out.NoteableType, "Issue")
	}
	if out.Type != "DiscussionNote" {
		t.Errorf("out.Type = %q, want %q", out.Type, "DiscussionNote")
	}
}

// TestIssueNoteList_APIError verifies IssueNoteList when API error.
func TestIssueNoteList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := List(context.Background(), client, ListInput{
		ProjectID: testProjectID,
		IssueIID:  10,
	})
	if err == nil {
		t.Fatal("List() expected error for API error, got nil")
	}
}

// Tests for GetNote, Update, Delete.

// pathIssueNote100 identifies the path issue note 100 constant used by this package.
const pathIssueNote100 = "/api/v4/projects/42/issues/10/notes/100"

// TestGetNote_Success verifies GetNote when success.
func TestGetNote_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathIssueNote100 {
			testutil.RespondJSON(w, http.StatusOK, noteJSONSimple)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetNote(context.Background(), client, GetInput{
		ProjectID: testProjectID,
		IssueIID:  10,
		NoteID:    100,
	})
	if err != nil {
		t.Fatalf("GetNote() unexpected error: %v", err)
	}
	if out.ID != 100 {
		t.Errorf("out.ID = %d, want 100", out.ID)
	}
	if out.Body != testNoteLGTM {
		t.Errorf(fmtBodyWant, out.Body, testNoteLGTM)
	}
}

// TestGetNote_MissingProjectID verifies GetNote refuses an absent project_id
// itself, before the request is built: the mock is ForbiddenHandler, which
// fails the test if anything reaches GitLab, so a passing run says the handler
// refused rather than that some 404 came back.
func TestGetNote_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := GetNote(context.Background(), client, GetInput{IssueIID: 10, NoteID: 100})
	assertContains(t, err, "project_id")
}

// TestUpdate_Success verifies Update when success.
func TestUpdate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathIssueNote100 {
			testutil.RespondJSON(w, http.StatusOK, `{"id":100,"body":"Updated text","author":{"username":"alice"},"system":false,"internal":false,"created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-15T14:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID: testProjectID,
		IssueIID:  10,
		NoteID:    100,
		Body:      testUpdatedText,
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if out.Body != testUpdatedText {
		t.Errorf(fmtBodyWant, out.Body, testUpdatedText)
	}
	if out.UpdatedAt != "2026-01-15T14:00:00Z" {
		t.Errorf("out.UpdatedAt = %q, want %q", out.UpdatedAt, "2026-01-15T14:00:00Z")
	}
}

// TestUpdate_MissingProjectID verifies Update refuses an absent project_id
// itself, before the request is built, held by ForbiddenHandler.
func TestUpdate_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := Update(context.Background(), client, UpdateInput{IssueIID: 10, NoteID: 100, Body: "test"})
	assertContains(t, err, "project_id")
}

// TestDelete_Success verifies Delete when success.
func TestDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathIssueNote100 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		ProjectID: testProjectID,
		IssueIID:  10,
		NoteID:    100,
	})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
}

// TestDelete_MissingProjectID verifies Delete refuses an absent project_id
// itself, before the request is built, held by ForbiddenHandler. It is the one
// of the five where reaching GitLab would not merely be wrong but
// irreversible.
func TestDelete_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	err := Delete(context.Background(), client, DeleteInput{IssueIID: 10, NoteID: 100})
	assertContains(t, err, "project_id")
}

// ---------------------------------------------------------------------------
// assertContains verifies that err is non-nil and its message contains substr.
// ---------------------------------------------------------------------------.
func assertContains(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", substr)
	}
	if !strings.Contains(err.Error(), substr) {
		t.Errorf("error %q does not contain %q", err.Error(), substr)
	}
}

// TestIssueIIDRequired_Validation ensures all handlers that accept issue_iid
// reject zero/negative values before making any API call.
func TestIssueIIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	const pid = "my/project"

	tests := []struct {
		name string
		fn   func() error
	}{
		{"Create", func() error {
			_, e := Create(ctx, client, CreateInput{ProjectID: pid, IssueIID: 0, Body: "x"})
			return e
		}},
		{"List", func() error { _, e := List(ctx, client, ListInput{ProjectID: pid, IssueIID: 0}); return e }},
		{"GetNote", func() error { _, e := GetNote(ctx, client, GetInput{ProjectID: pid, IssueIID: 0, NoteID: 1}); return e }},
		{"Update", func() error {
			_, e := Update(ctx, client, UpdateInput{ProjectID: pid, IssueIID: 0, NoteID: 1, Body: "x"})
			return e
		}},
		{"Delete", func() error { return Delete(ctx, client, DeleteInput{ProjectID: pid, IssueIID: 0, NoteID: 1}) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertContains(t, tt.fn(), "issue_iid")
		})
	}
}

// TestNoteIDRequired_Validation ensures GetNote, Update, Delete reject
// zero/negative note_id before making any API call.
//
// Each handler is put to both values because zero is the boundary that a
// caller actually reaches and a negative one is not: note IDs start at 1, so
// an omitted note_id arrives here as the zero value, and a guard written as
// "< 0" instead of "<= 0" would let that through to GitLab as a request for
// note 0 — a 404 the caller has to interpret instead of the parameter name it
// forgot. Asserting only the negative value leaves that boundary unstated,
// which is what it was for Update.
func TestNoteIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	const pid = "my/project"

	handlers := []struct {
		name string
		fn   func(noteID int64) error
	}{
		{"GetNote", func(noteID int64) error {
			_, e := GetNote(ctx, client, GetInput{ProjectID: pid, IssueIID: 10, NoteID: noteID})
			return e
		}},
		{"Update", func(noteID int64) error {
			_, e := Update(ctx, client, UpdateInput{ProjectID: pid, IssueIID: 10, NoteID: noteID, Body: "x"})
			return e
		}},
		{"Delete", func(noteID int64) error {
			return Delete(ctx, client, DeleteInput{ProjectID: pid, IssueIID: 10, NoteID: noteID})
		}},
	}
	noteIDs := []struct {
		name string
		id   int64
	}{
		{"Zero", 0},
		{"Negative", -1},
	}

	for _, h := range handlers {
		for _, n := range noteIDs {
			t.Run(h.name+"_"+n.name, func(t *testing.T) {
				assertContains(t, h.fn(n.id), "note_id")
			})
		}
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// ---------------------------------------------------------------------------
// FormatOutputMarkdown
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_Populated covers FormatOutputMarkdown with table-driven subtests for populated.
func TestFormatOutputMarkdown_Populated(t *testing.T) {
	out := Output{
		ID:         200,
		Body:       "Full note body",
		Author:     &toolutil.NoteUserOutput{Username: "fulluser"},
		CreatedAt:  "2026-03-01T09:00:00Z",
		System:     true,
		Internal:   true,
		Resolvable: true,
		Resolved:   true,
	}
	md := FormatOutputMarkdown(out)

	want := "## Issue Note #200\n\n" +
		"- **Author**: @fulluser\n" +
		"- **Created**: 1 Mar 2026 09:00 UTC\n" +
		"- **System note**\n" +
		"- **Internal note**\n" +
		"- **Resolvable**: resolved\n" +
		"- **Body**: Full note body\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use the selected tool surface's issue-note update action with the same project_id, issue_iid, and this note_id to edit this note\n" +
		"- Use the selected tool surface's issue-note delete action with the same project_id, issue_iid, this note_id, and explicit confirm=true to remove this note\n"
	if md != want {
		t.Errorf("note card:\n got %q\nwant %q", md, want)
	}
}

// TestFormatOutputMarkdown_ResolvableUnresolved verifies FormatOutputMarkdown when resolvable unresolved.
func TestFormatOutputMarkdown_ResolvableUnresolved(t *testing.T) {
	out := Output{
		ID:         201,
		Body:       "Unresolved note",
		Author:     &toolutil.NoteUserOutput{Username: "reviewer"},
		CreatedAt:  "2026-03-02T09:00:00Z",
		Resolvable: true,
		Resolved:   false,
	}
	md := FormatOutputMarkdown(out)

	if !strings.Contains(md, "**Resolvable**: unresolved") {
		t.Errorf("expected unresolved, got:\n%s", md)
	}
	if strings.Contains(md, "**System note**") {
		t.Error("should not contain System note")
	}
	if strings.Contains(md, "**Internal note**") {
		t.Error("should not contain Internal note")
	}
}

// TestFormatOutputMarkdown_EachFlagAloneRendersItsOwnLine drives one note flag
// at a time, because a struct of booleans has no fixture in which no two values
// agree: TestFormatOutputMarkdown_Populated sets all four true and the two
// tests beside it set System and Internal both false, so until this test
// crossing them in toNoteMarkdown passed the whole suite while every system
// note rendered as an internal one and every internal note as a system note.
// Neither gate can see it: the crossing is a straight-line assignment with no
// branch to flip.
// Reading a public comment as internal is the half that misleads a user about
// who can see what they wrote.
func TestFormatOutputMarkdown_EachFlagAloneRendersItsOwnLine(t *testing.T) {
	const (
		systemLine     = "- **System note**"
		internalLine   = "- **Internal note**"
		resolvableLine = "- **Resolvable**: unresolved"
	)

	tests := []struct {
		name string
		out  Output
		want string
	}{
		{name: "SystemOnly", out: Output{ID: 1, System: true}, want: systemLine},
		{name: "InternalOnly", out: Output{ID: 2, Internal: true}, want: internalLine},
		{name: "ResolvableOnly", out: Output{ID: 3, Resolvable: true}, want: resolvableLine},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := FormatOutputMarkdown(tt.out)
			for _, line := range []string{systemLine, internalLine, resolvableLine} {
				if got, want := strings.Contains(md, line), line == tt.want; got != want {
					t.Errorf("contains(%q) = %v, want %v, in:\n%s", line, got, want, md)
				}
			}
		})
	}
}

// TestFormatListMarkdown_FlagColumnsFollowTheirOwnField pins the same crossing
// one column over. The table prints System and Internal as two emoji in fixed
// positions, and the populated list test above asserts only the ID and author
// cells, so a row whose flags had traded places read as valid Markdown and
// nothing failed. One note per subtest with a single flag set is what separates
// the columns.
func TestFormatListMarkdown_FlagColumnsFollowTheirOwnField(t *testing.T) {
	tests := []struct {
		name string
		note Output
		want string
	}{
		{
			name: "SystemOnly",
			note: Output{ID: 1, Author: &toolutil.NoteUserOutput{Username: "alice"}, System: true},
			want: "| 1 | alice |  | " + toolutil.EmojiSuccess + " | " + toolutil.EmojiCross + " |",
		},
		{
			name: "InternalOnly",
			note: Output{ID: 2, Author: &toolutil.NoteUserOutput{Username: "bob"}, Internal: true},
			want: "| 2 | bob |  | " + toolutil.EmojiCross + " | " + toolutil.EmojiSuccess + " |",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := FormatListMarkdown(ListOutput{Notes: []Output{tt.note}})
			if !strings.Contains(md, tt.want) {
				t.Errorf("missing row %q in:\n%s", tt.want, md)
			}
		})
	}
}

// TestFormatOutputMarkdown_Minimal verifies FormatOutputMarkdown when minimal.
func TestFormatOutputMarkdown_Minimal(t *testing.T) {
	md := FormatOutputMarkdown(Output{})
	if !strings.HasPrefix(md, "## Issue Note\n") || strings.Contains(md, "#0") {
		t.Error("missing header for empty output, or one naming a note #0")
	}
	if strings.Contains(md, "**System note**") {
		t.Error("should not contain System note for default")
	}
	if strings.Contains(md, "**Internal note**") {
		t.Error("should not contain Internal note for default")
	}
	if strings.Contains(md, "**Resolvable**") {
		t.Error("should not contain Resolvable for default")
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdown
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_Populated covers FormatListMarkdown with table-driven subtests for populated.
func TestFormatListMarkdown_Populated(t *testing.T) {
	out := ListOutput{
		Notes: []Output{
			{ID: 1, Author: &toolutil.NoteUserOutput{Username: "alice"}, CreatedAt: "2026-01-01T00:00:00Z", System: false, Internal: false},
			{ID: 2, Author: &toolutil.NoteUserOutput{Username: "bob"}, CreatedAt: "2026-01-02T00:00:00Z", System: true, Internal: true},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}
	md := FormatListMarkdown(out)

	checks := []struct {
		label string
		want  string
	}{
		{"header", "## Issue Notes (2)"},
		{"table header", "| ID | Author | Created | System | Internal |"},
		{"alice row", "| 1 | alice |"},
		{"bob row", "| 2 | bob |"},
	}
	for _, c := range checks {
		t.Run(c.label, func(t *testing.T) {
			if !strings.Contains(md, c.want) {
				t.Errorf("%s: missing %q in:\n%s", c.label, c.want, md)
			}
		})
	}
}

// TestFormatListMarkdown_Empty verifies FormatListMarkdown when empty.
func TestFormatListMarkdown_Empty(t *testing.T) {
	md := FormatListMarkdown(ListOutput{})
	if !strings.Contains(md, "No issue notes found.") {
		t.Error("missing empty-state message")
	}
}

// ---------------------------------------------------------------------------
// ToOutput - full fields
// ---------------------------------------------------------------------------.

// TestToOutput_AllFields verifies ToOutput when all fields.
func TestToOutput_AllFields(t *testing.T) {
	ts1 := mustParseTime(t, "2026-03-01T09:00:00Z")
	ts2 := mustParseTime(t, "2026-03-01T10:00:00Z")

	n := &gl.Note{
		ID:           200,
		Body:         "Full note body",
		Author:       gl.NoteAuthor{Username: "fulluser"},
		System:       true,
		Internal:     true,
		Resolvable:   true,
		Resolved:     true,
		NoteableType: "Issue",
		NoteableID:   10,
		CommitID:     "abc123",
		Type:         "DiffNote",
		NoteableIID:  5,
		ProjectID:    42,
		CreatedAt:    ts1,
		UpdatedAt:    ts2,
	}

	out := ToOutput(n, toolutil.NoteExtra{Confidential: true})

	if out.ID != 200 {
		t.Errorf("ID = %d, want 200", out.ID)
	}
	if out.Body != "Full note body" {
		t.Errorf("Body = %q", out.Body)
	}
	if out.Author == nil || out.Author.Username != "fulluser" {
		t.Errorf("Author = %+v, want username fulluser", out.Author)
	}
	if !out.System {
		t.Error("System = false, want true")
	}
	if !out.Internal {
		t.Error("Internal = false, want true")
	}
	if !out.Resolvable {
		t.Error("Resolvable = false, want true")
	}
	if !out.Resolved {
		t.Error("Resolved = false, want true")
	}
	if out.NoteableType != "Issue" {
		t.Errorf("NoteableType = %q", out.NoteableType)
	}
	if out.NoteableID != 10 {
		t.Errorf("NoteableID = %d", out.NoteableID)
	}
	if out.CommitID != "abc123" {
		t.Errorf("CommitID = %q", out.CommitID)
	}
	if out.Type != "DiffNote" {
		t.Errorf("Type = %q", out.Type)
	}
	if out.NoteableIID != 5 {
		t.Errorf("NoteableIID = %d", out.NoteableIID)
	}
	if out.ProjectID != 42 {
		t.Errorf("ProjectID = %d", out.ProjectID)
	}
	if !out.Confidential {
		t.Error("Confidential = false, want true (GitLab's own value, from the captured response)")
	}
	if out.CreatedAt != "2026-03-01T09:00:00Z" {
		t.Errorf("CreatedAt = %q", out.CreatedAt)
	}
	if out.UpdatedAt != "2026-03-01T10:00:00Z" {
		t.Errorf("UpdatedAt = %q", out.UpdatedAt)
	}
}

// TestToOutput_NilTimestamps verifies ToOutput when nil timestamps.
func TestToOutput_NilTimestamps(t *testing.T) {
	n := &gl.Note{
		ID:     300,
		Body:   "body",
		Author: gl.NoteAuthor{Username: "user"},
	}
	out := ToOutput(n, toolutil.NoteExtra{})
	if out.CreatedAt != "" {
		t.Errorf("CreatedAt = %q, want empty", out.CreatedAt)
	}
	if out.UpdatedAt != "" {
		t.Errorf("UpdatedAt = %q, want empty", out.UpdatedAt)
	}
}

// ---------------------------------------------------------------------------
// Context cancellation - handlers not yet covered
// ---------------------------------------------------------------------------.

// TestList_CancelledContext verifies List when cancelled context.
func TestList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := List(ctx, client, ListInput{ProjectID: "42", IssueIID: 10})
	if err == nil {
		t.Fatal("List() expected error for canceled context, got nil")
	}
}

// TestGetNote_CancelledContext verifies GetNote when cancelled context.
func TestGetNote_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, noteJSONSimple)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetNote(ctx, client, GetInput{ProjectID: "42", IssueIID: 10, NoteID: 100})
	if err == nil {
		t.Fatal("GetNote() expected error for canceled context, got nil")
	}
}

// TestUpdate_CancelledContext verifies Update when cancelled context.
func TestUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, noteJSONSimple)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Update(ctx, client, UpdateInput{ProjectID: "42", IssueIID: 10, NoteID: 100, Body: "test"})
	if err == nil {
		t.Fatal("Update() expected error for canceled context, got nil")
	}
}

// TestDelete_CancelledContext verifies Delete when cancelled context.
func TestDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	ctx := testutil.CancelledCtx(t)
	err := Delete(ctx, client, DeleteInput{ProjectID: "42", IssueIID: 10, NoteID: 100})
	if err == nil {
		t.Fatal("Delete() expected error for canceled context, got nil")
	}
}

// ---------------------------------------------------------------------------
// API error - handlers not yet covered
// ---------------------------------------------------------------------------.

// TestGetNote_APIError verifies GetNote when API error.
func TestGetNote_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, "{\"message\":\"500 Internal Server Error\"}")
	}))
	_, err := GetNote(context.Background(), client, GetInput{ProjectID: "42", IssueIID: 10, NoteID: 100})
	if err == nil {
		t.Fatal("GetNote() expected error for API error, got nil")
	}
}

// TestUpdate_APIError verifies Update when API error.
func TestUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, "{\"message\":\"500 Internal Server Error\"}")
	}))
	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "42", IssueIID: 10, NoteID: 100, Body: "x"})
	if err == nil {
		t.Fatal("Update() expected error for API error, got nil")
	}
}

// TestDelete_APIError verifies Delete when API error.
func TestDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, "{\"message\":\"500 Internal Server Error\"}")
	}))
	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", IssueIID: 10, NoteID: 100})
	if err == nil {
		t.Fatal("Delete() expected error for API error, got nil")
	}
}

// ---------------------------------------------------------------------------
// List with all optional parameters
// ---------------------------------------------------------------------------.

// TestList_AllOptionalParams verifies List when all optional params.
func TestList_AllOptionalParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("order_by") != "updated_at" {
			t.Errorf("order_by = %q, want updated_at", q.Get("order_by"))
		}
		if q.Get("sort") != "desc" {
			t.Errorf("sort = %q, want desc", q.Get("sort"))
		}
		if q.Get("activity_filter") != "only_comments" {
			t.Errorf("activity_filter = %q, want only_comments", q.Get("activity_filter"))
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, "["+noteJSONSimple+"]",
			testutil.PaginationHeaders{Page: "2", PerPage: "5", Total: "10", TotalPages: "2"})
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID:      "42",
		IssueIID:       10,
		OrderBy:        "updated_at",
		Sort:           "desc",
		ActivityFilter: "only_comments",
		Page:           2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Notes) != 1 {
		t.Errorf("len(Notes) = %d, want 1", len(out.Notes))
	}
}

// ---------------------------------------------------------------------------
// Missing project_id for Create and List
// ---------------------------------------------------------------------------.

// TestCreate_MissingProjectID verifies Create refuses an absent project_id
// itself, before the request is built, held by ForbiddenHandler.
func TestCreate_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Create(context.Background(), client, CreateInput{IssueIID: 10, Body: "test"})
	assertContains(t, err, "project_id")
}

// TestList_MissingProjectID verifies List refuses an absent project_id itself,
// before the request is built, held by ForbiddenHandler.
func TestList_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := List(context.Background(), client, ListInput{IssueIID: 10})
	assertContains(t, err, "project_id")
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------.

// TestCreate_CreatedAtBackdated verifies the created_at input is parsed and
// forwarded to the GitLab API as the backdated note timestamp.
func TestCreate_CreatedAtBackdated(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssueNotes {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read body: %v", err)
				http.Error(w, "read body", http.StatusInternalServerError)
				return
			}
			if !strings.Contains(string(body), `"created_at":"2026-01-15T10:00:00Z"`) {
				t.Errorf("body = %s, want created_at 2026-01-15T10:00:00Z", body)
			}
			testutil.RespondJSON(w, http.StatusCreated, noteJSONSimple)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		IssueIID:  10,
		Body:      testNoteLGTM,
		CreatedAt: "2026-01-15T10:00:00Z",
	})
	if err != nil {
		t.Fatalf(fmtIssueNoteCreateErr, err)
	}
}

// TestCreate_CreatedAtUnparseable_IsRefused verifies an unparseable
// created_at refuses the call, naming it, before any request. It used to be
// dropped, and the note was dated now rather than when it was asked to be,
// reported as a success (issue 1308).
func TestCreate_CreatedAtUnparseable_IsRefused(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		IssueIID:  10,
		Body:      testNoteLGTM,
		CreatedAt: "not-a-timestamp",
	})
	if err == nil || !strings.Contains(err.Error(), "created_at must be") {
		t.Fatalf("Create() error = %v, want the refusal of created_at", err)
	}
}

// TestCreate_CreatedAtBareDate_IsSentAsMidnightUTC verifies that a bare
// date, which the parser before this dropped, backdates the note to midnight
// UTC of that day.
func TestCreate_CreatedAtBareDate_IsSentAsMidnightUTC(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		if !strings.Contains(string(body), `"created_at":"2025-01-01T00:00:00Z"`) {
			t.Errorf("body = %s, want created_at 2025-01-01T00:00:00Z", body)
		}
		testutil.RespondJSON(w, http.StatusCreated, noteJSONSimple)
	}))
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		IssueIID:  10,
		Body:      testNoteLGTM,
		CreatedAt: "2025-01-01",
	})
	if err != nil {
		t.Fatalf(fmtIssueNoteCreateErr, err)
	}
}

// TestToOutput_NestedObjects verifies the additive author/resolved_by/position
// sub-objects mirror the full gl.Note nested structs.
func TestToOutput_NestedObjects(t *testing.T) {
	resolvedAt := mustParseTime(t, "2026-03-02T08:00:00Z")
	expiresAt := mustParseTime(t, "2026-04-01T00:00:00Z")
	n := &gl.Note{
		ID:   400,
		Body: "Diff comment",
		Author: gl.NoteAuthor{
			ID: 7, Username: "alice", Email: "alice@example.com", Name: "Alice",
			State: "active", AvatarURL: "https://a/av.png", WebURL: "https://a/alice",
		},
		Attachment: "attach.png",
		Title:      "note title",
		FileName:   "note.txt",
		ExpiresAt:  expiresAt,
		Resolvable: true,
		Resolved:   true,
		ResolvedAt: resolvedAt,
		ResolvedBy: gl.NoteResolvedBy{ID: 9, Username: "bob", Name: "Bob"},
		Position: &gl.NotePosition{
			BaseSHA: "base", StartSHA: "start", HeadSHA: "head", PositionType: "text",
			NewPath: "main.go", NewLine: 12, OldPath: "main.go", OldLine: 10,
			LineRange: &gl.LineRange{
				StartRange: &gl.LinePosition{LineCode: "abc_1_2", Type: "new", OldLine: 0, NewLine: 12},
				EndRange:   &gl.LinePosition{LineCode: "abc_3_4", Type: "new", OldLine: 0, NewLine: 14},
			},
		},
	}

	out := ToOutput(n, toolutil.NoteExtra{
		Imported: true, ImportedFrom: "github", CommandsChanges: map[string]any{"label": "bug"},
		Author: toolutil.NoteUserExtra{PublicEmail: "alice@public.example", Locked: true},
	})

	if out.Author == nil || out.Author.ID != 7 || out.Author.PublicEmail != "alice@public.example" || !out.Author.Locked {
		t.Fatalf("Author = %+v", out.Author)
	}
	if !out.Imported || out.ImportedFrom != "github" || out.CommandsChanges["label"] != "bug" {
		t.Errorf("captured fields = %v/%q/%v", out.Imported, out.ImportedFrom, out.CommandsChanges)
	}
	if out.ResolvedAt != "2026-03-02T08:00:00Z" {
		t.Errorf("ResolvedAt = %q", out.ResolvedAt)
	}
	if out.ResolvedBy == nil || out.ResolvedBy.Username != "bob" {
		t.Fatalf("ResolvedBy = %+v", out.ResolvedBy)
	}
	if out.Position == nil {
		t.Fatal("Position = nil, want populated")
	}
	if out.Position.NewPath != "main.go" || out.Position.NewLine != 12 {
		t.Errorf("Position = %+v", out.Position)
	}
	assertFullLineRange(t, out.Position.LineRange)
}

// assertFullLineRange checks the canonical start/end sub-objects of a fully
// populated line range.
func assertFullLineRange(t *testing.T, lr *toolutil.LineRangeOutput) {
	t.Helper()
	// Canonical-key start/end objects mirror gl.LineRange.StartRange/EndRange.
	if lr == nil || lr.Start == nil || lr.End == nil {
		t.Fatalf("canonical start/end = %+v", lr)
	}
	if lr.Start.LineCode != "abc_1_2" || lr.Start.NewLine != 12 {
		t.Errorf("Start = %+v", lr.Start)
	}
	if lr.End.LineCode != "abc_3_4" || lr.End.NewLine != 14 {
		t.Errorf("End = %+v", lr.End)
	}
}

// TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported verifies the one
// failure the captured response adds to every handler here: GitLab's answer
// decodes for the SDK and not for the fields this package reads beside it,
// which is a fault in the type naming them and is reported rather than
// swallowed. A string where `imported` is a bool is the shape.
func TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		note := `{"id":1,"body":"x","author":{"id":1,"username":"u"},"imported":"not-a-bool"}`
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/notes") {
			note = "[" + note + "]"
		}
		testutil.RespondJSON(w, http.StatusOK, note)
	}))
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "create", Call: func() error {
			_, err := Create(t.Context(), client, CreateInput{ProjectID: "42", IssueIID: 1, Body: "x"})
			return err
		}},
		{Name: "list", Call: func() error {
			_, err := List(t.Context(), client, ListInput{ProjectID: "42", IssueIID: 1})
			return err
		}},
		{Name: "get", Call: func() error {
			_, err := GetNote(t.Context(), client, GetInput{ProjectID: "42", IssueIID: 1, NoteID: 1})
			return err
		}},
		{Name: "update", Call: func() error {
			_, err := Update(t.Context(), client, UpdateInput{ProjectID: "42", IssueIID: 1, NoteID: 1, Body: "x"})
			return err
		}},
	})
}

// TestToOutput_EmptyNestedObjects verifies nil/empty nested sources produce nil
// sub-objects (resolved_by absent, position absent) while the always-present
// author object is still populated.
func TestToOutput_EmptyNestedObjects(t *testing.T) {
	out := ToOutput(&gl.Note{ID: 1, Author: gl.NoteAuthor{Username: "u"}}, toolutil.NoteExtra{})
	if out.Author == nil || out.Author.Username != "u" {
		t.Errorf("Author = %+v, want non-nil with username u", out.Author)
	}
	if out.ResolvedBy != nil {
		t.Errorf("ResolvedBy = %+v, want nil", out.ResolvedBy)
	}
	if out.Position != nil {
		t.Errorf("Position = %+v, want nil", out.Position)
	}
}

// TestNotePositionOutput_LineRangeNilSubRanges verifies a LineRange with both
// sub-ranges nil collapses to a nil line_range object.
func TestNotePositionOutput_LineRangeNilSubRanges(t *testing.T) {
	out := toolutil.NewNotePositionOutput(&gl.NotePosition{
		PositionType: "text",
		LineRange:    &gl.LineRange{},
	})
	if out == nil {
		t.Fatal("position = nil, want populated")
	}
	if out.LineRange != nil {
		t.Errorf("LineRange = %+v, want nil (both sub-ranges empty)", out.LineRange)
	}
}

// TestNotePositionOutput_LineRangeStartOnly verifies a LineRange carrying only a
// start sub-range is preserved with a nil end.
func TestNotePositionOutput_LineRangeStartOnly(t *testing.T) {
	out := toolutil.NewNotePositionOutput(&gl.NotePosition{
		LineRange: &gl.LineRange{StartRange: &gl.LinePosition{LineCode: "x", NewLine: 3}},
	})
	if out == nil || out.LineRange == nil || out.LineRange.Start == nil {
		t.Fatalf("position/line range = %+v", out)
	}
	// Canonical-key Start mirrors the present sub-range; End is nil (nil-pointer
	// branch of linePositionOutput).
	if out.LineRange.Start == nil || out.LineRange.Start.LineCode != "x" || out.LineRange.Start.NewLine != 3 {
		t.Errorf("Start = %+v", out.LineRange.Start)
	}
	if out.LineRange.End != nil {
		t.Errorf("End = %+v, want nil", out.LineRange.End)
	}
}

// TestNotePositionOutput_NoLineRange verifies a position with no line range
// produces a populated position object whose line_range is nil.
func TestNotePositionOutput_NoLineRange(t *testing.T) {
	out := toolutil.NewNotePositionOutput(&gl.NotePosition{PositionType: "text", NewPath: "f.go"})
	if out == nil {
		t.Fatal("position = nil, want populated")
	}
	if out.LineRange != nil {
		t.Errorf("LineRange = %+v, want nil", out.LineRange)
	}
}

// TestNotePositionOutput_LineRangeEndOnly verifies a LineRange carrying only an
// end sub-range is preserved with a nil start.
func TestNotePositionOutput_LineRangeEndOnly(t *testing.T) {
	out := toolutil.NewNotePositionOutput(&gl.NotePosition{
		LineRange: &gl.LineRange{EndRange: &gl.LinePosition{LineCode: "y", NewLine: 5}},
	})
	if out == nil || out.LineRange == nil || out.LineRange.End == nil {
		t.Fatalf("position/line range = %+v", out)
	}
	// Canonical-key End mirrors the present sub-range; Start is nil (nil-pointer
	// branch of linePositionOutput).
	if out.LineRange.End == nil || out.LineRange.End.LineCode != "y" || out.LineRange.End.NewLine != 5 {
		t.Errorf("End = %+v", out.LineRange.End)
	}
	if out.LineRange.Start != nil {
		t.Errorf("Start = %+v, want nil", out.LineRange.Start)
	}
}

// mustParseTime prepares parse time test fixtures and fails the test on error.
func mustParseTime(t *testing.T, s string) *time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("mustParseTime(%q): %v", s, err)
	}
	return &ts
}

// TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest verifies
// that the two writes of an issue note refuse a body that carries a quick
// action the guard asks about, before any request, naming what the line does
// and how to proceed ([toolutil.ConfirmQuickActions]). GitLab runs such a
// line when it saves the note, so the note would move the issue unasked,
// which issue.move asks about.
func TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	const text = "Done.\n/move group/app"
	writes := map[string]func() error{
		"create": func() error {
			_, err := Create(t.Context(), client, CreateInput{ProjectID: "42", IssueIID: 7, Body: text})
			return err
		},
		"update": func() error {
			_, err := Update(t.Context(), client, UpdateInput{ProjectID: "42", IssueIID: 7, NoteID: 9, Body: text})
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
// create and an edit GitLab answers with 202, a body of quick actions alone
// that it ran and kept as no note, publish what the commands did, and neither
// a note with ID 0 nor its zero author; the edit also names note 100 as the
// note GitLab deleted. A 201 still publishes the note, which
// TestIssueNoteCreate_Success holds.
func TestWrites_CommandsOnlyBody_PublishTheCommandsAndNoNote(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodPost && r.URL.Path == pathIssueNotes) || (r.Method == http.MethodPut && r.URL.Path == pathIssueNote100) {
			testutil.RespondJSON(w, http.StatusAccepted, testutil.NoteCommandsOnlyBody)
			return
		}
		http.NotFound(w, r)
	}))
	writes := []struct {
		name    string
		write   func() (Output, error)
		deleted int64
	}{
		{name: "create", write: func() (Output, error) {
			out, err := Create(t.Context(), client, CreateInput{ProjectID: testProjectID, IssueIID: 10, Body: "/label ~bug"})
			if len(out.Summary) != 0 {
				t.Errorf("summary = %q, want it in quick_actions_status alone", out.Summary)
			}
			return out.Output, err
		}},
		{name: "update", deleted: 100, write: func() (Output, error) {
			return Update(t.Context(), client, UpdateInput{ProjectID: testProjectID, IssueIID: 10, NoteID: 100, Body: "/label ~bug"})
		}},
	}
	for _, tc := range writes {
		t.Run(tc.name, func(t *testing.T) {
			out, err := tc.write()
			if err != nil {
				t.Fatalf("%s() error = %v", tc.name, err)
			}
			testutil.AssertNoteCommandsOnly(t, out, FormatOutputMarkdown(out), tc.deleted)
		})
	}
}

// TestCreate_QuickActionSummary_IsPublishedWithTheNote verifies that what
// GitLab 19.7 answers about the quick actions of a note it kept, a refusal
// included, is published beside the note and shown on its card, and that a
// note without any says nothing of them.
func TestCreate_QuickActionSummary_IsPublishedWithTheNote(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []string
		card       string
	}{
		{
			"with messages", `{"id":100,"body":"Done","summary":["Closed this issue.","Could not apply status command."]}`,
			[]string{"Closed this issue.", "Could not apply status command."},
			"- **Quick Actions**:\n  > Closed this issue.\n  > Could not apply status command.\n",
		},
		{"without", `{"id":100,"body":"Done"}`, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusCreated, tc.body)
			}))
			out, err := Create(t.Context(), client, CreateInput{ProjectID: testProjectID, IssueIID: 10, Body: "Done\n/status done"})
			if err != nil || out.ID != 100 || !slices.Equal(out.Summary, tc.want) {
				t.Fatalf("Create() = note %d, summary %q, %v; want note 100 and %q", out.ID, out.Summary, err, tc.want)
			}
			md := FormatCreateMarkdown(out)
			if strings.Contains(md, "Quick Actions") != (tc.card != "") || !strings.Contains(md, tc.card) {
				t.Errorf("card = %q, want %q in it", md, tc.card)
			}
		})
	}
}

// TestCreate_UnreadableSummary_IsTheOperationsError verifies that a summary in
// a type GitLab never sends is reported rather than dropped.
func TestCreate_UnreadableSummary_IsTheOperationsError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":100,"body":"Done","summary":{"0":"x"}}`)
	}))
	out, err := Create(t.Context(), client, CreateInput{ProjectID: testProjectID, IssueIID: 10, Body: "Done"})
	if err == nil || !strings.Contains(err.Error(), "issueNoteCreate") || out.ID != 0 {
		t.Errorf("Create() = %+v, %v; want the decode error of the operation", out, err)
	}
}

// TestWrites_UnreadableCommandsOnlyAnswer_SayTheWriteRan verifies that a
// create and an edit GitLab answers with 202 and a body client-go cannot
// decode (empty, not JSON, or a mistyped object) fail as a write that ran
// and must not be sent again, the edit naming note 100 as gone, rather than
// as a failed write a model would retry, running its quick actions twice.
// client-go fails the call itself on such a body, so this is the handler's
// error branch, not the capture reader.
func TestWrites_UnreadableCommandsOnlyAnswer_SayTheWriteRan(t *testing.T) {
	for bodyName, body := range testutil.UnreadableCommandsOnlyBodies {
		t.Run(bodyName, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.NoteAcceptedHandler(body))
			_, err := Create(t.Context(), client, CreateInput{ProjectID: testProjectID, IssueIID: 10, Body: "/label ~bug"})
			testutil.AssertCommandsOnlyUnreadable(t, err, 0)
			_, err = Update(t.Context(), client, UpdateInput{ProjectID: testProjectID, IssueIID: 10, NoteID: 100, Body: "/label ~bug"})
			testutil.AssertCommandsOnlyUnreadable(t, err, 100)
		})
	}
}

// TestWrites_A202CutShort_SayTheWriteRan verifies a create and an edit GitLab
// answered 202, its commands-only answer, whose body the connection closed
// before it arrived whole: the capture transport fails the read and the SDK
// gets no response, so the status travels in the transport's error, and the
// write still fails as one that ran and must not be sent again, the edit
// naming note 100 as gone, rather than as a network failure a model would
// retry, running the quick actions again.
func TestWrites_A202CutShort_SayTheWriteRan(t *testing.T) {
	cutShort := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.NotFound(w, r)
			return
		}
		conn, buffered, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Errorf("hijack the connection: %v", err)
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = buffered.WriteString("HTTP/1.1 202 Accepted\r\nContent-Type: application/json\r\nContent-Length: 200\r\n\r\n{\"commands_changes\":")
		_ = buffered.Flush()
	})
	client := testutil.NewTestClient(t, cutShort)
	_, err := Create(t.Context(), client, CreateInput{ProjectID: testProjectID, IssueIID: 10, Body: "/label ~bug"})
	testutil.AssertCommandsOnlyUnreadable(t, err, 0)
	_, err = Update(t.Context(), client, UpdateInput{ProjectID: testProjectID, IssueIID: 10, NoteID: 100, Body: "/label ~bug"})
	testutil.AssertCommandsOnlyUnreadable(t, err, 100)
}
