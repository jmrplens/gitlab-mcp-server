// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// mr_notes_test.go contains unit tests for merge request note (comment)
// operations (create, list, update, delete). Tests use httptest to mock the
// GitLab Notes API and verify success, error, and pagination paths.
package mrnotes

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Test constants for note endpoint paths and reusable body values.
const (
	pathMR1Notes       = "/api/v4/projects/42/merge_requests/1/notes"
	testUpdatedComment = "Updated comment"
	testNoteBody       = "LGTM!"
	testProjectID      = "42"
	fmtBodyWant        = "out.Body = %q, want %q"
)

// TestMRNoteCreate_Success verifies that mrNoteCreate adds a comment to a merge
// request. The mock returns a 201 response and the test asserts the note ID,
// body, and system flag.
func TestMRNoteCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1Notes {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":200,"body":"LGTM!","author":{"id":1,"username":"jmrplens"},"created_at":"2026-03-02T12:00:00Z","updated_at":"2026-03-02T12:00:00Z","system":false}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		MRIID:     1,
		Body:      testNoteBody,
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.ID != 200 {
		t.Errorf("out.ID = %d, want 200", out.ID)
	}
	if out.Body != testNoteBody {
		t.Errorf(fmtBodyWant, out.Body, testNoteBody)
	}
	if out.System {
		t.Error("out.System = true, want false")
	}
}

// TestMRNoteCreate_EmptyBody verifies that mrNoteCreate returns an error when
// the GitLab API rejects an empty body with a 400 response.
func TestMRNoteCreate_EmptyBody(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":{"note":["can't be blank"]}}`)
	}))

	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		MRIID:     1,
		Body:      "",
	})
	if err == nil {
		t.Fatal("Create() expected error for empty body, got nil")
	}
}

// TestMRNotesList_Success verifies that mrNotesList returns all notes for a
// merge request. The mock returns two notes and the test asserts the correct
// count.
func TestMRNotesList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathMR1Notes {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":200,"body":"LGTM!","author":{"id":1,"username":"jmrplens"},"created_at":"2026-03-02T12:00:00Z","updated_at":"2026-03-02T12:00:00Z","system":false},{"id":201,"body":"Please address the comment above.","author":{"id":2,"username":"reviewer"},"created_at":"2026-03-02T13:00:00Z","updated_at":"2026-03-02T13:00:00Z","system":false}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Notes) != 2 {
		t.Errorf("len(out.Notes) = %d, want 2", len(out.Notes))
	}
}

// TestMRNoteUpdate_Success verifies that mrNoteUpdate modifies a note's body.
// The mock returns the updated note and the test asserts the body matches the
// expected value.
func TestMRNoteUpdate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/42/merge_requests/1/notes/200" {
			testutil.RespondJSON(w, http.StatusOK, `{"id":200,"body":"Updated comment","author":{"id":1,"username":"jmrplens"},"created_at":"2026-03-02T12:00:00Z","updated_at":"2026-03-02T14:00:00Z","system":false}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID: testProjectID,
		MRIID:     1,
		NoteID:    200,
		Body:      testUpdatedComment,
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if out.Body != testUpdatedComment {
		t.Errorf(fmtBodyWant, out.Body, testUpdatedComment)
	}
}

// TestMRNoteDelete_Success verifies that mrNoteDelete removes a note from a
// merge request. The mock returns 204 No Content and the test asserts no error.
func TestMRNoteDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v4/projects/42/merge_requests/1/notes/200" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	if err := Delete(context.Background(), client, DeleteInput{
		ProjectID: testProjectID,
		MRIID:     1,
		NoteID:    200,
	}); err != nil {
		t.Errorf("Delete() unexpected error: %v", err)
	}
}

// TestMRNoteCreate_SuccessEnrichedFields verifies that mrNoteCreate maps
// enriched fields: Resolvable, Resolved, ResolvedBy, Internal, NoteableType, Type.
func TestMRNoteCreate_SuccessEnrichedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1Notes {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":300,"body":"Please fix this",
				"author":{"id":5,"username":"reviewer"},
				"created_at":"2026-03-10T12:00:00Z","updated_at":"2026-03-10T12:00:00Z",
				"system":false,
				"resolvable":true,"resolved":true,
				"resolved_by":{"username":"author"},
				"internal":true,
				"noteable_type":"MergeRequest",
				"type":"DiffNote"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		MRIID:     1,
		Body:      "Please fix this",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if !out.Resolvable {
		t.Error("out.Resolvable = false, want true")
	}
	if !out.Resolved {
		t.Error("out.Resolved = false, want true")
	}
	if out.ResolvedBy == nil || out.ResolvedBy.Username != "author" {
		t.Errorf("out.ResolvedBy = %+v, want username %q", out.ResolvedBy, "author")
	}
	if !out.Internal {
		t.Error("out.Internal = false, want true")
	}
	if out.NoteableType != "MergeRequest" {
		t.Errorf("out.NoteableType = %q, want %q", out.NoteableType, "MergeRequest")
	}
	if out.Type != "DiffNote" {
		t.Errorf("out.Type = %q, want %q", out.Type, "DiffNote")
	}
}

// TestMRNotesList_PaginationQueryParamsAndMetadata verifies that mrNotesList
// forwards page and per_page query parameters to the GitLab API and correctly
// parses pagination metadata (page, total, prev_page) from response headers.
func TestMRNotesList_PaginationQueryParamsAndMetadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathMR1Notes {
			if got := r.URL.Query().Get("page"); got != "2" {
				t.Errorf("query param page = %q, want %q", got, "2")
			}
			if got := r.URL.Query().Get("per_page"); got != "5" {
				t.Errorf("query param per_page = %q, want %q", got, "5")
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK,
				`[{"id":300,"body":"Note on page 2","author":{"id":1,"username":"jmrplens"},"created_at":"2026-03-02T12:00:00Z","updated_at":"2026-03-02T12:00:00Z","system":false}]`,
				testutil.PaginationHeaders{Page: "2", PerPage: "5", Total: "12", TotalPages: "3", NextPage: "3", PrevPage: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID, MRIID: 1, Page: 2, PerPage: 5})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if out.Pagination.Page != 2 {
		t.Errorf("Pagination.Page = %d, want 2", out.Pagination.Page)
	}
	if out.Pagination.TotalItems != 12 {
		t.Errorf("Pagination.TotalItems = %d, want 12", out.Pagination.TotalItems)
	}
	if out.Pagination.PrevPage != 1 {
		t.Errorf("Pagination.PrevPage = %d, want 1", out.Pagination.PrevPage)
	}
}

// Tests for GetNote.

// TestGetNote_Success verifies GetNote when success.
func TestGetNote_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1/notes/300" {
			testutil.RespondJSON(w, http.StatusOK, `{"id":300,"body":"This needs review","author":{"id":5,"username":"reviewer"},"created_at":"2026-03-10T12:00:00Z","updated_at":"2026-03-10T12:30:00Z","system":false,"resolvable":true,"resolved":false}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetNote(context.Background(), client, GetInput{
		ProjectID: testProjectID,
		MRIID:     1,
		NoteID:    300,
	})
	if err != nil {
		t.Fatalf("GetNote() unexpected error: %v", err)
	}
	if out.ID != 300 {
		t.Errorf("out.ID = %d, want 300", out.ID)
	}
	if out.Body != "This needs review" {
		t.Errorf(fmtBodyWant, out.Body, "This needs review")
	}
	if out.Author == nil || out.Author.Username != "reviewer" {
		t.Errorf("out.Author = %+v, want username %q", out.Author, "reviewer")
	}
}

// TestGetNote_MissingProjectID verifies GetNote when missing project ID.
func TestGetNote_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := GetNote(context.Background(), client, GetInput{
		MRIID:  1,
		NoteID: 300,
	})
	if err == nil {
		t.Fatal("GetNote() expected error for missing project_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// int64 validation tests
// ---------------------------------------------------------------------------.

// assertContains is a test helper that verifies err is non-nil and its
// message contains the expected substring.
func assertContains(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), substr) {
		t.Errorf("error %q should contain %q", err.Error(), substr)
	}
}

// TestMRIIDRequired_Validation verifies that all functions requiring merge_request_iid
// return an error when MRIID is 0.
func TestMRIIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("API should not be called when MRIID is 0")
		http.NotFound(w, nil)
	}))

	ctx := context.Background()
	pid := toolutil.StringOrInt(testProjectID)
	const wantSubstr = "merge_request_iid"

	t.Run("Create", func(t *testing.T) {
		_, err := Create(ctx, client, CreateInput{ProjectID: pid, MRIID: 0, Body: "test"})
		assertContains(t, err, wantSubstr)
	})
	t.Run("List", func(t *testing.T) {
		_, err := List(ctx, client, ListInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Update", func(t *testing.T) {
		_, err := Update(ctx, client, UpdateInput{ProjectID: pid, MRIID: 0, NoteID: 1, Body: "test"})
		assertContains(t, err, wantSubstr)
	})
	t.Run("GetNote", func(t *testing.T) {
		_, err := GetNote(ctx, client, GetInput{ProjectID: pid, MRIID: 0, NoteID: 1})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Delete", func(t *testing.T) {
		err := Delete(ctx, client, DeleteInput{ProjectID: pid, MRIID: 0, NoteID: 1})
		assertContains(t, err, wantSubstr)
	})
}

// TestNoteIDRequired_Validation verifies that functions requiring note_id
// return an error when NoteID is 0.
func TestNoteIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("API should not be called when NoteID is 0")
		http.NotFound(w, nil)
	}))

	ctx := context.Background()
	pid := toolutil.StringOrInt(testProjectID)
	const wantSubstr = "note_id"

	t.Run("Update", func(t *testing.T) {
		_, err := Update(ctx, client, UpdateInput{ProjectID: pid, MRIID: 1, NoteID: 0, Body: "test"})
		assertContains(t, err, wantSubstr)
	})
	t.Run("GetNote", func(t *testing.T) {
		_, err := GetNote(ctx, client, GetInput{ProjectID: pid, MRIID: 1, NoteID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Delete", func(t *testing.T) {
		err := Delete(ctx, client, DeleteInput{ProjectID: pid, MRIID: 1, NoteID: 0})
		assertContains(t, err, wantSubstr)
	})
}

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpectedAPI identifies the err expected API constant used by this package.
const errExpectedAPI = "expected API error, got nil"

// ---------------------------------------------------------------------------
// ToOutput — cover remaining branches (ExpiresAt)
// ---------------------------------------------------------------------------.

// TestToOutput_ExpiresAtSet verifies ToOutput when expires at set.
func TestToOutput_ExpiresAtSet(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{
			"id":400,"body":"expiring note",
			"author":{"id":1,"username":"jmrplens"},
			"created_at":"2026-03-02T12:00:00Z",
			"updated_at":"2026-03-02T12:00:00Z",
			"system":false,
			"expires_at":"2026-06-01T00:00:00Z",
			"attachment":"file.txt",
			"file_name":"file.txt",
			"noteable_id":99,
			"noteable_iid":10,
			"commit_id":"abc123",
			"project_id":42
		}`)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42", MRIID: 1, Body: "expiring note",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.NoteableID != 99 {
		t.Errorf("NoteableID = %d, want 99", out.NoteableID)
	}
	if out.NoteableIID != 10 {
		t.Errorf("NoteableIID = %d, want 10", out.NoteableIID)
	}
	if out.CommitID != "abc123" {
		t.Errorf("CommitID = %q, want %q", out.CommitID, "abc123")
	}
	if out.ProjectID != 42 {
		t.Errorf("ProjectID = %d, want 42", out.ProjectID)
	}
}

// ---------------------------------------------------------------------------
// Create — missing project_id + canceled context
// ---------------------------------------------------------------------------.

// TestCreate_MissingProjectID verifies Create when missing project ID.
func TestCreate_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Create(context.Background(), client, CreateInput{MRIID: 1, Body: "x"})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestCreate_CancelledContext verifies Create when cancelled context.
func TestCreate_CancelledContext(t *testing.T) {
	ctx := testutil.CancelledCtx(t)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Create(ctx, client, CreateInput{ProjectID: "42", MRIID: 1, Body: "x"})
	if err == nil {
		t.Fatal("expected context.Canceled error, got nil")
	}
}

// ---------------------------------------------------------------------------
// List — missing project_id, canceled context, sort/order_by forwarding
// ---------------------------------------------------------------------------.

// TestList_MissingProjectID verifies List when missing project ID.
func TestList_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := List(context.Background(), client, ListInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestList_CancelledContext verifies List when cancelled context.
func TestList_CancelledContext(t *testing.T) {
	ctx := testutil.CancelledCtx(t)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := List(ctx, client, ListInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal("expected context.Canceled error, got nil")
	}
}

// TestList_SortAndOrderByForwarded verifies List when sort and order by forwarded.
func TestList_SortAndOrderByForwarded(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("order_by"); got != "updated_at" {
			t.Errorf("order_by = %q, want %q", got, "updated_at")
		}
		if got := r.URL.Query().Get("sort"); got != "desc" {
			t.Errorf("sort = %q, want %q", got, "desc")
		}
		if got := r.URL.Query().Get("activity_filter"); got != "only_activity" {
			t.Errorf("activity_filter = %q, want %q", got, "only_activity")
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"body":"b","author":{"username":"u"},"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z","system":false}]`)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: "42", MRIID: 1, OrderBy: "updated_at", Sort: "desc", ActivityFilter: "only_activity",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Notes) != 1 {
		t.Errorf("len(Notes) = %d, want 1", len(out.Notes))
	}
}

// TestList_APIError verifies List when API error.
func TestList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))
	_, err := List(context.Background(), client, ListInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// Update — missing project_id, canceled context, API error
// ---------------------------------------------------------------------------.

// TestUpdate_MissingProjectID verifies Update when missing project ID.
func TestUpdate_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Update(context.Background(), client, UpdateInput{MRIID: 1, NoteID: 200, Body: "x"})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestUpdate_CancelledContext verifies Update when cancelled context.
func TestUpdate_CancelledContext(t *testing.T) {
	ctx := testutil.CancelledCtx(t)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Update(ctx, client, UpdateInput{ProjectID: "42", MRIID: 1, NoteID: 200, Body: "x"})
	if err == nil {
		t.Fatal("expected context.Canceled error, got nil")
	}
}

// TestUpdate_APIError verifies Update when API error.
func TestUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{ProjectID: "42", MRIID: 1, NoteID: 200, Body: "x"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// GetNote — canceled context, API error
// ---------------------------------------------------------------------------.

// TestGetNote_CancelledContext verifies GetNote when cancelled context.
func TestGetNote_CancelledContext(t *testing.T) {
	ctx := testutil.CancelledCtx(t)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetNote(ctx, client, GetInput{ProjectID: "42", MRIID: 1, NoteID: 300})
	if err == nil {
		t.Fatal("expected context.Canceled error, got nil")
	}
}

// TestGetNote_APIError verifies GetNote when API error.
func TestGetNote_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	_, err := GetNote(context.Background(), client, GetInput{ProjectID: "42", MRIID: 1, NoteID: 999})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// Delete — missing project_id, canceled context, API error
// ---------------------------------------------------------------------------.

// TestDelete_MissingProjectID verifies Delete when missing project ID.
func TestDelete_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	err := Delete(context.Background(), client, DeleteInput{MRIID: 1, NoteID: 200})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestDelete_CancelledContext verifies Delete when cancelled context.
func TestDelete_CancelledContext(t *testing.T) {
	ctx := testutil.CancelledCtx(t)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	err := Delete(ctx, client, DeleteInput{ProjectID: "42", MRIID: 1, NoteID: 200})
	if err == nil {
		t.Fatal("expected context.Canceled error, got nil")
	}
}

// TestDelete_APIError verifies Delete when API error.
func TestDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	err := Delete(context.Background(), client, DeleteInput{ProjectID: "42", MRIID: 1, NoteID: 200})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// FormatOutputMarkdown
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_Full verifies FormatOutputMarkdown when full.
func TestFormatOutputMarkdown_Full(t *testing.T) {
	out := Output{
		ID:         500,
		Body:       "Looks good!",
		Author:     &toolutil.NoteUserOutput{Username: "reviewer"},
		CreatedAt:  "2026-03-02T12:00:00Z",
		System:     true,
		Internal:   true,
		Resolvable: true,
		Resolved:   true,
		ResolvedBy: &toolutil.NoteUserOutput{Username: "author"},
	}
	md := FormatOutputMarkdown(out)

	for _, want := range []string{
		"## MR Note #500",
		"reviewer",
		"2 Mar 2026 12:00 UTC",
		"System note",
		"Internal note",
		"resolved",
		"@author",
		"Looks good!",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown missing %q:\n%s", want, md)
			}
		})
	}
}

// TestFormatOutputMarkdown_Minimal verifies FormatOutputMarkdown when minimal.
func TestFormatOutputMarkdown_Minimal(t *testing.T) {
	out := Output{
		ID:        1,
		Body:      "hi",
		Author:    &toolutil.NoteUserOutput{Username: "u"},
		CreatedAt: "2026-01-01T00:00:00Z",
	}
	md := FormatOutputMarkdown(out)
	if !strings.Contains(md, "## MR Note #1") {
		t.Errorf("missing header:\n%s", md)
	}
	if strings.Contains(md, "System note") {
		t.Error("should not contain System note for non-system note")
	}
	if strings.Contains(md, "Internal note") {
		t.Error("should not contain Internal note for non-internal note")
	}
	if strings.Contains(md, "Resolvable") {
		t.Error("should not contain Resolvable for non-resolvable note")
	}
}

// TestFormatOutputMarkdown_ResolvableUnresolved verifies FormatOutputMarkdown when resolvable unresolved.
func TestFormatOutputMarkdown_ResolvableUnresolved(t *testing.T) {
	out := Output{
		ID:         2,
		Body:       "thread",
		Author:     &toolutil.NoteUserOutput{Username: "u"},
		CreatedAt:  "2026-01-01T00:00:00Z",
		Resolvable: true,
		Resolved:   false,
	}
	md := FormatOutputMarkdown(out)
	if !strings.Contains(md, "unresolved") {
		t.Errorf("expected 'unresolved' in markdown:\n%s", md)
	}
	if strings.Contains(md, "Resolved By") {
		t.Error("should not show Resolved By when no resolver set")
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdown
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_WithNotes verifies FormatListMarkdown when with notes.
func TestFormatListMarkdown_WithNotes(t *testing.T) {
	out := ListOutput{
		Notes: []Output{
			{ID: 1, Author: &toolutil.NoteUserOutput{Username: "a"}, CreatedAt: "2026-01-01T00:00:00Z", System: false},
			{ID: 2, Author: &toolutil.NoteUserOutput{Username: "b"}, CreatedAt: "2026-01-02T00:00:00Z", System: true},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}
	md := FormatListMarkdown(out)
	for _, want := range []string{"## MR Notes (2)", "| 1 |", "| 2 |", "| ID |"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown missing %q:\n%s", want, md)
			}
		})
	}
}

// TestFormatListMarkdown_Empty verifies FormatListMarkdown when empty.
func TestFormatListMarkdown_Empty(t *testing.T) {
	out := ListOutput{
		Notes:      []Output{},
		Pagination: toolutil.PaginationOutput{},
	}
	md := FormatListMarkdown(out)
	if !strings.Contains(md, "No merge request notes found.") {
		t.Errorf("expected 'No merge request notes found.' in markdown:\n%s", md)
	}
	if strings.Contains(md, "| ID |") {
		t.Error("should not contain table header when empty")
	}
}

// ---------------------------------------------------------------------------
// Create — backdating, internal flag, diff head SHA
// ---------------------------------------------------------------------------.

// TestCreate_CreatedAtBackdated verifies the created_at input is parsed and
// forwarded to the GitLab API as the backdated note timestamp.
func TestCreate_CreatedAtBackdated(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1Notes {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read body: %v", err)
				http.Error(w, "read body", http.StatusInternalServerError)
				return
			}
			if !strings.Contains(string(body), `"created_at":"2026-01-15T10:00:00Z"`) {
				t.Errorf("body = %s, want created_at 2026-01-15T10:00:00Z", body)
			}
			testutil.RespondJSON(w, http.StatusCreated, mrNoteJSON)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		MRIID:     1,
		Body:      testNoteBody,
		CreatedAt: "2026-01-15T10:00:00Z",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
}

// TestCreate_CreatedAtUnparseable_IsRefused verifies an unparseable
// created_at refuses the call, naming it, before any request. It used to be
// dropped and the note dated now (issue 1308).
func TestCreate_CreatedAtUnparseable_IsRefused(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		MRIID:     1,
		Body:      testNoteBody,
		CreatedAt: "not-a-timestamp",
	})
	if err == nil || !strings.Contains(err.Error(), "created_at must be") {
		t.Fatalf("Create() error = %v, want the refusal of created_at", err)
	}
}

// TestCreate_InternalAndDiffHeadSHA verifies the internal flag and
// merge_request_diff_head_sha input are forwarded to the GitLab API.
func TestCreate_InternalAndDiffHeadSHA(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1Notes {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read body: %v", err)
				http.Error(w, "read body", http.StatusInternalServerError)
				return
			}
			s := string(body)
			if !strings.Contains(s, `"internal":true`) {
				t.Errorf("body = %s, want internal true", s)
			}
			if !strings.Contains(s, `"merge_request_diff_head_sha":"deadbeef"`) {
				t.Errorf("body = %s, want diff head sha deadbeef", s)
			}
			testutil.RespondJSON(w, http.StatusCreated, mrNoteJSON)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{
		ProjectID:               testProjectID,
		MRIID:                   1,
		Body:                    testNoteBody,
		Internal:                new(true),
		MergeRequestDiffHeadSHA: "deadbeef",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
}

// ---------------------------------------------------------------------------
// ToOutput — full nested objects (author/resolved_by/position/line_range)
// ---------------------------------------------------------------------------.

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
		Imported: true, ImportedFrom: "github", Suggestions: []toolutil.SuggestionOutput{{ID: 5, ToContent: "fixed"}},
		Author: toolutil.NoteUserExtra{PublicEmail: "alice@public.example", Locked: true},
	})

	if out.Author == nil || out.Author.ID != 7 || out.Author.PublicEmail != "alice@public.example" || !out.Author.Locked {
		t.Fatalf("Author = %+v", out.Author)
	}
	if !out.Imported || out.ImportedFrom != "github" || len(out.Suggestions) != 1 || out.Suggestions[0].ToContent != "fixed" {
		t.Errorf("captured fields = %v/%q/%+v", out.Imported, out.ImportedFrom, out.Suggestions)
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
			_, err := Create(t.Context(), client, CreateInput{ProjectID: "42", MRIID: 1, Body: "x"})
			return err
		}},
		{Name: "list", Call: func() error {
			_, err := List(t.Context(), client, ListInput{ProjectID: "42", MRIID: 1})
			return err
		}},
		{Name: "get", Call: func() error {
			_, err := GetNote(t.Context(), client, GetInput{ProjectID: "42", MRIID: 1, NoteID: 1})
			return err
		}},
		{Name: "update", Call: func() error {
			_, err := Update(t.Context(), client, UpdateInput{ProjectID: "42", MRIID: 1, NoteID: 1, Body: "x"})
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
	if out.LineRange.Start.LineCode != "x" || out.LineRange.Start.NewLine != 3 {
		t.Errorf("Start = %+v", out.LineRange.Start)
	}
	if out.LineRange.End != nil {
		t.Errorf("End = %+v, want nil", out.LineRange.End)
	}
}

// TestNotePositionOutput_NoLineRange verifies a position with no line range
// (nil LineRange) yields a populated position whose line_range is nil.
func TestNotePositionOutput_NoLineRange(t *testing.T) {
	out := toolutil.NewNotePositionOutput(&gl.NotePosition{PositionType: "text", NewPath: "f.go", NewLine: 1})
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
	if out.LineRange.Start != nil {
		t.Errorf("Start = %+v, want nil", out.LineRange.Start)
	}
	if out.LineRange.End.LineCode != "y" || out.LineRange.End.NewLine != 5 {
		t.Errorf("End = %+v", out.LineRange.End)
	}
}

// TestFormatOutputMarkdown_NilAuthor verifies the nil-author guard renders an
// empty author without panicking.
func TestFormatOutputMarkdown_NilAuthor(t *testing.T) {
	md := FormatOutputMarkdown(Output{ID: 9, Body: "anon", CreatedAt: "2026-01-01T00:00:00Z"})
	if !strings.Contains(md, "## MR Note #9") {
		t.Errorf("missing header:\n%s", md)
	}
}

// mustParseTime parses an RFC 3339 timestamp for test fixtures, failing the
// test on a parse error.
func mustParseTime(t *testing.T, s string) *time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse time %q: %v", s, err)
	}
	return &parsed
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------.

// TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest verifies
// that the two writes of a merge request note refuse a body that carries a
// quick action the guard asks about, before any request, naming what the line
// does and how to proceed ([toolutil.ConfirmQuickActions]). GitLab runs such
// a line when it saves the note, so the note would merge the merge request
// unasked, which merge_request.merge asks about.
func TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	const text = "LGTM.\n/merge"
	writes := map[string]func() error{
		"create": func() error {
			_, err := Create(t.Context(), client, CreateInput{ProjectID: "42", MRIID: 7, Body: text})
			return err
		},
		"update": func() error {
			_, err := Update(t.Context(), client, UpdateInput{ProjectID: "42", MRIID: 7, NoteID: 9, Body: text})
			return err
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			err := write()
			if err == nil || !strings.Contains(err.Error(), "merges the merge request, at once or when its checks pass (`/merge`)") || !strings.Contains(err.Error(), "confirm=true") {
				t.Errorf("%s error = %v, want the refusal that asks about the quick action", name, err)
			}
		})
	}
}

// TestWrites_CommandsOnlyBody_PublishTheCommandsAndNoNote verifies that a
// create and an edit GitLab answers with its commands-only 202, a body of
// quick actions alone that it ran and kept as no note, publish what the
// commands did rather than a note with ID 0 and a zero author, and that the
// edit names note 9 as the note GitLab deleted.
func TestWrites_CommandsOnlyBody_PublishTheCommandsAndNoNote(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.NoteCommandsOnlyHandler())
	writes := []struct {
		name    string
		write   func() (Output, error)
		deleted int64
	}{
		{name: "create", write: func() (Output, error) {
			return Create(t.Context(), client, CreateInput{ProjectID: testProjectID, MRIID: 1, Body: "/label ~bug"})
		}},
		{name: "update", deleted: 9, write: func() (Output, error) {
			return Update(t.Context(), client, UpdateInput{ProjectID: testProjectID, MRIID: 1, NoteID: 9, Body: "/label ~bug"})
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

// TestWrites_UnreadableCommandsOnlyAnswer_SayTheWriteRan verifies that a
// create and an edit GitLab answers with 202 and a body client-go cannot
// decode fail as a write that ran and must not be sent again, the edit
// naming note 9 as gone, rather than as a failed write a model would retry.
// client-go fails the call itself on such a body, so this is the handler's
// error branch, not the capture reader.
func TestWrites_UnreadableCommandsOnlyAnswer_SayTheWriteRan(t *testing.T) {
	for bodyName, body := range testutil.UnreadableCommandsOnlyBodies {
		t.Run(bodyName, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.NoteAcceptedHandler(body))
			_, err := Create(t.Context(), client, CreateInput{ProjectID: testProjectID, MRIID: 1, Body: "/label ~bug"})
			testutil.AssertCommandsOnlyUnreadable(t, err, 0)
			_, err = Update(t.Context(), client, UpdateInput{ProjectID: testProjectID, MRIID: 1, NoteID: 9, Body: "/label ~bug"})
			testutil.AssertCommandsOnlyUnreadable(t, err, 9)
		})
	}
}
