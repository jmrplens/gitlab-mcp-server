// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// mr_discussions_test.go contains unit tests for merge request discussion
// operations (create general, create inline, resolve, reply, list). Tests use
// httptest to mock the GitLab Discussions API and verify success paths and
// pagination behavior.
package mrdiscussions

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Test constants for discussion endpoint paths and reusable body values.
const (
	pathMR1Discussions     = "/api/v4/projects/42/merge_requests/1/discussions"
	testRefactoringComment = "This needs refactoring"
	testHelperReply        = "Done, extracted to helper function"
	testDiscussionID       = "abc123"
	testProjectID          = "42"
	testUpdatedComment     = "Updated comment"
	fmtIDWant              = "out.ID = %q, want %q"
)

// TestMRDiscussion_CreateGeneral verifies that mrDiscussionCreate creates a
// general (non-inline) discussion. The mock returns a 201 response and the
// test asserts the discussion ID and note body.
func TestMRDiscussion_CreateGeneral(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1Discussions {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":"abc123","individual_note":false,"notes":[{"id":300,"body":"This needs refactoring","author":{"id":2,"username":"reviewer"},"created_at":"2026-03-02T12:00:00Z","resolved":false}]}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		MRIID:     1,
		Body:      testRefactoringComment,
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.ID != testDiscussionID {
		t.Errorf(fmtIDWant, out.ID, testDiscussionID)
	}
	if len(out.Notes) != 1 {
		t.Errorf("len(out.Notes) = %d, want 1", len(out.Notes))
	}
	if out.Notes[0].Body != testRefactoringComment {
		t.Errorf("out.Notes[0].Body = %q, want %q", out.Notes[0].Body, testRefactoringComment)
	}
}

// TestMRDiscussion_CreateInline verifies that mrDiscussionCreate creates an
// inline diff comment when a DiffPosition is provided. The mock returns a 201
// response and the test asserts the discussion ID.
func TestMRDiscussion_CreateInline(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1Discussions {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":"def456","individual_note":false,"notes":[{"id":301,"body":"Consider extracting this method","author":{"id":2,"username":"reviewer"},"created_at":"2026-03-02T12:00:00Z","resolved":false}]}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		MRIID:     1,
		Body:      "Consider extracting this method",
		Position: &DiffPosition{
			BaseSHA:  "base000",
			StartSHA: "start111",
			HeadSHA:  "head222",
			NewPath:  "internal/tools/repositories.go",
			NewLine:  42,
		},
	})
	if err != nil {
		t.Fatalf("Create() (inline) unexpected error: %v", err)
	}
	if out.ID != "def456" {
		t.Errorf(fmtIDWant, out.ID, "def456")
	}
}

// TestMRDiscussionResolve_Success verifies that mrDiscussionResolve marks a
// discussion as resolved. The mock returns the discussion with resolved=true
// and the test asserts the first note's resolved flag.
func TestMRDiscussionResolve_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/42/merge_requests/1/discussions/abc123" {
			testutil.RespondJSON(w, http.StatusOK, `{"id":"abc123","individual_note":false,"notes":[{"id":300,"body":"This needs refactoring","author":{"id":2,"username":"reviewer"},"created_at":"2026-03-02T12:00:00Z","resolved":true}]}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Resolve(context.Background(), client, ResolveInput{
		ProjectID:    testProjectID,
		MRIID:        1,
		DiscussionID: testDiscussionID,
		Resolved:     true,
	})
	if err != nil {
		t.Fatalf("Resolve() unexpected error: %v", err)
	}
	if len(out.Notes) == 0 || !out.Notes[0].Resolved {
		t.Error("expected discussion to be resolved")
	}
}

// TestMRDiscussionReply_Success verifies that mrDiscussionReply adds a reply
// note to an existing discussion. The mock returns a 201 response and the test
// asserts the reply body matches the expected value.
func TestMRDiscussionReply_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/merge_requests/1/discussions/abc123/notes" {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":302,"body":"Done, extracted to helper function","author":{"id":1,"username":"jmrplens"},"created_at":"2026-03-02T15:00:00Z","resolved":false}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Reply(context.Background(), client, ReplyInput{
		ProjectID:    testProjectID,
		MRIID:        1,
		DiscussionID: testDiscussionID,
		Body:         testHelperReply,
	})
	if err != nil {
		t.Fatalf("Reply() unexpected error: %v", err)
	}
	if out.Body != testHelperReply {
		t.Errorf("out.Body = %q, want %q", out.Body, testHelperReply)
	}
}

// TestMRDiscussionReply_CreatedAt_ReachesTheBody verifies that a reply the
// caller backdates reaches GitLab with created_at beside its body.
func TestMRDiscussionReply_CreatedAt_ReachesTheBody(t *testing.T) {
	var (
		mu   sync.Mutex
		sent map[string]any
	)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != pathMR1Discussions+"/"+testDiscussionID+"/notes" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode reply body: %v", err)
		}
		mu.Lock()
		sent = body
		mu.Unlock()
		testutil.RespondJSON(w, http.StatusCreated, `{"id":302,"body":"Done, extracted to helper function","author":{"id":1,"username":"jmrplens"},"created_at":"2025-01-01T00:00:00Z","resolved":false}`)
	}))

	if _, err := Reply(t.Context(), client, ReplyInput{
		ProjectID: testProjectID, MRIID: 1, DiscussionID: testDiscussionID,
		Body: testHelperReply, CreatedAt: "2025-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("Reply() unexpected error: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if sent["body"] != testHelperReply || sent["created_at"] != "2025-01-01T00:00:00Z" {
		t.Errorf("reply body = %v, want body %q and created_at 2025-01-01T00:00:00Z", sent, testHelperReply)
	}
}

// TestMRDiscussionList_Success verifies that mrDiscussionList returns all
// discussion threads for a merge request. The mock returns two discussions
// and the test asserts the correct count.
func TestMRDiscussionList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathMR1Discussions {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":"abc123","individual_note":false,"notes":[{"id":300,"body":"Comment","author":{"id":2,"username":"reviewer"},"created_at":"2026-03-02T12:00:00Z","resolved":false}]},{"id":"def456","individual_note":true,"notes":[{"id":301,"body":"Another","author":{"id":2,"username":"reviewer"},"created_at":"2026-03-02T13:00:00Z","resolved":true}]}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID, MRIID: 1})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Discussions) != 2 {
		t.Errorf("len(out.Discussions) = %d, want 2", len(out.Discussions))
	}
}

// TestMRDiscussionList_PaginationQueryParamsAndMetadata verifies that
// mrDiscussionList forwards page and per_page query parameters to the GitLab
// API and correctly parses pagination metadata from response headers.
func TestMRDiscussionList_PaginationQueryParamsAndMetadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathMR1Discussions {
			if got := r.URL.Query().Get("page"); got != "1" {
				t.Errorf("query param page = %q, want %q", got, "1")
			}
			if got := r.URL.Query().Get("per_page"); got != "3" {
				t.Errorf("query param per_page = %q, want %q", got, "3")
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK,
				`[{"id":"abc123","individual_note":false,"notes":[{"id":300,"body":"Comment","author":{"id":2,"username":"reviewer"},"created_at":"2026-03-02T12:00:00Z","resolved":false}]}]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "3", Total: "8", TotalPages: "3", NextPage: "2"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID, MRIID: 1, Page: 1, PerPage: 3})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if out.Pagination.Page != 1 {
		t.Errorf("Pagination.Page = %d, want 1", out.Pagination.Page)
	}
	if out.Pagination.TotalItems != 8 {
		t.Errorf("Pagination.TotalItems = %d, want 8", out.Pagination.TotalItems)
	}
	if out.Pagination.NextPage != 2 {
		t.Errorf("Pagination.NextPage = %d, want 2", out.Pagination.NextPage)
	}
}

// Tests for Get, UpdateNote, DeleteNote.

const (
	// pathMR1Discussion1 identifies the path MR 1 discussion 1 constant used by this package.
	pathMR1Discussion1 = "/api/v4/projects/42/merge_requests/1/discussions/abc123"
	// pathMR1Discussion1Note identifies the path MR 1 discussion 1 note constant used by this package.
	pathMR1Discussion1Note = "/api/v4/projects/42/merge_requests/1/discussions/abc123/notes/300"
)

// TestGet_Success verifies Get when success.
func TestGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathMR1Discussion1 {
			testutil.RespondJSON(w, http.StatusOK, `{"id":"abc123","individual_note":false,"notes":[{"id":300,"body":"This needs refactoring","author":{"id":2,"username":"reviewer"},"created_at":"2026-03-02T12:00:00Z","resolved":false},{"id":301,"body":"Agreed","author":{"id":1,"username":"jmrplens"},"created_at":"2026-03-02T13:00:00Z","resolved":false}]}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{
		ProjectID:    testProjectID,
		MRIID:        1,
		DiscussionID: testDiscussionID,
	})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.ID != testDiscussionID {
		t.Errorf(fmtIDWant, out.ID, testDiscussionID)
	}
	if len(out.Notes) != 2 {
		t.Errorf("len(out.Notes) = %d, want 2", len(out.Notes))
	}
}

// TestGet_MissingProjectID verifies Get when missing project ID.
func TestGet_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := Get(context.Background(), client, GetInput{
		MRIID:        1,
		DiscussionID: testDiscussionID,
	})
	if err == nil {
		t.Fatal("Get() expected error for missing project_id, got nil")
	}
}

// TestUpdateNote_Body verifies UpdateNote when body.
func TestUpdateNote_Body(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathMR1Discussion1Note {
			testutil.RespondJSON(w, http.StatusOK, `{"id":300,"body":"Updated comment","author":{"id":2,"username":"reviewer"},"created_at":"2026-03-02T12:00:00Z","updated_at":"2026-03-02T14:00:00Z","resolved":false}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := UpdateNote(context.Background(), client, UpdateNoteInput{
		ProjectID:    testProjectID,
		MRIID:        1,
		DiscussionID: testDiscussionID,
		NoteID:       300,
		Body:         testUpdatedComment,
	})
	if err != nil {
		t.Fatalf("UpdateNote() unexpected error: %v", err)
	}
	if out.Body != testUpdatedComment {
		t.Errorf("out.Body = %q, want %q", out.Body, testUpdatedComment)
	}
	if out.ID != 300 {
		t.Errorf("out.ID = %d, want 300", out.ID)
	}
}

// TestUpdateNote_Resolved verifies UpdateNote when resolved.
func TestUpdateNote_Resolved(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathMR1Discussion1Note {
			testutil.RespondJSON(w, http.StatusOK, `{"id":300,"body":"This needs refactoring","author":{"id":2,"username":"reviewer"},"created_at":"2026-03-02T12:00:00Z","resolved":true,"resolvable":true}`)
			return
		}
		http.NotFound(w, r)
	}))

	resolved := true
	out, err := UpdateNote(context.Background(), client, UpdateNoteInput{
		ProjectID:    testProjectID,
		MRIID:        1,
		DiscussionID: testDiscussionID,
		NoteID:       300,
		Resolved:     &resolved,
	})
	if err != nil {
		t.Fatalf("UpdateNote() unexpected error: %v", err)
	}
	if !out.Resolved {
		t.Error("expected note to be resolved")
	}
}

// TestUpdateNote_MissingProjectID verifies UpdateNote when missing project ID.
func TestUpdateNote_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := UpdateNote(context.Background(), client, UpdateNoteInput{
		MRIID:        1,
		DiscussionID: testDiscussionID,
		NoteID:       300,
		Body:         "test",
	})
	if err == nil {
		t.Fatal("UpdateNote() expected error for missing project_id, got nil")
	}
}

// TestDeleteNote_Success verifies DeleteNote when success.
func TestDeleteNote_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathMR1Discussion1Note {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := DeleteNote(context.Background(), client, DeleteNoteInput{
		ProjectID:    testProjectID,
		MRIID:        1,
		DiscussionID: testDiscussionID,
		NoteID:       300,
	})
	if err != nil {
		t.Fatalf("DeleteNote() unexpected error: %v", err)
	}
}

// TestDeleteNote_MissingProjectID verifies DeleteNote when missing project ID.
func TestDeleteNote_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	err := DeleteNote(context.Background(), client, DeleteNoteInput{
		MRIID:        1,
		DiscussionID: testDiscussionID,
		NoteID:       300,
	})
	if err == nil {
		t.Fatal("DeleteNote() expected error for missing project_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// int64 validation tests
// ---------------------------------------------------------------------------.

// assertContains checks contains invariants for tests.
func assertContains(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), substr) {
		t.Errorf("error %q should contain %q", err.Error(), substr)
	}
}

// TestMRIIDRequired_Validation verifies MRIIDRequired when validation.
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
	t.Run("Resolve", func(t *testing.T) {
		_, err := Resolve(ctx, client, ResolveInput{ProjectID: pid, MRIID: 0, DiscussionID: "d1", Resolved: true})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Reply", func(t *testing.T) {
		_, err := Reply(ctx, client, ReplyInput{ProjectID: pid, MRIID: 0, DiscussionID: "d1", Body: "test"})
		assertContains(t, err, wantSubstr)
	})
	t.Run("List", func(t *testing.T) {
		_, err := List(ctx, client, ListInput{ProjectID: pid, MRIID: 0})
		assertContains(t, err, wantSubstr)
	})
	t.Run("Get", func(t *testing.T) {
		_, err := Get(ctx, client, GetInput{ProjectID: pid, MRIID: 0, DiscussionID: "d1"})
		assertContains(t, err, wantSubstr)
	})
	t.Run("UpdateNote", func(t *testing.T) {
		_, err := UpdateNote(ctx, client, UpdateNoteInput{ProjectID: pid, MRIID: 0, DiscussionID: "d1", NoteID: 1, Body: "test"})
		assertContains(t, err, wantSubstr)
	})
	t.Run("DeleteNote", func(t *testing.T) {
		err := DeleteNote(ctx, client, DeleteNoteInput{ProjectID: pid, MRIID: 0, DiscussionID: "d1", NoteID: 1})
		assertContains(t, err, wantSubstr)
	})
}

// TestNoteIDRequired_Validation verifies NoteIDRequired when validation.
func TestNoteIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("API should not be called when NoteID is 0")
		http.NotFound(w, nil)
	}))

	ctx := context.Background()
	pid := toolutil.StringOrInt(testProjectID)
	const wantSubstr = "note_id"

	t.Run("UpdateNote", func(t *testing.T) {
		_, err := UpdateNote(ctx, client, UpdateNoteInput{ProjectID: pid, MRIID: 1, DiscussionID: "d1", NoteID: 0, Body: "test"})
		assertContains(t, err, wantSubstr)
	})
	t.Run("DeleteNote", func(t *testing.T) {
		err := DeleteNote(ctx, client, DeleteNoteInput{ProjectID: pid, MRIID: 1, DiscussionID: "d1", NoteID: 0})
		assertContains(t, err, wantSubstr)
	})
}

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpectedAPI identifies the err expected API constant used by this package.
const errExpectedAPI = "expected API error, got nil"

// ---------------------------------------------------------------------------
// Create — missing project_id, canceled context, OldPath/OldLine branches, API error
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

// TestCreate_InlineWithOldPathAndOldLine verifies Create when inline with old path and old line.
func TestCreate_InlineWithOldPathAndOldLine(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1Discussions {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":"pos789",
				"individual_note":false,
				"notes":[{"id":310,"body":"old path comment","author":{"id":2,"username":"reviewer"},"created_at":"2026-03-02T12:00:00Z","resolved":false}]
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: "42",
		MRIID:     1,
		Body:      "old path comment",
		Position: &DiffPosition{
			BaseSHA:  "base000",
			StartSHA: "start111",
			HeadSHA:  "head222",
			OldPath:  "old/file.go",
			NewPath:  "new/file.go",
			OldLine:  10,
			NewLine:  15,
		},
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.ID != "pos789" {
		t.Errorf("out.ID = %q, want %q", out.ID, "pos789")
	}
}

// TestCreate_APIError verifies Create when API error.
func TestCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{ProjectID: "42", MRIID: 1, Body: "x"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCreate_BadRequest_HintSaysWhichPositionsNeedBothPaths holds the hint a
// 400 from the create is answered with to the path rule the position guidance
// and the check before the write follow: every position needs the file's path
// and is sent both, a file position needs both (FileFormatter#complete?), and
// so does a text position on a file the diff renames, which GitLab pairs only
// by both, while a text or image position on any other file is taken with one
// (Position#file_path is new_path.presence || old_path). The hint used to ask
// every text position for both paths.
func TestCreate_BadRequest_HintSaysWhichPositionsNeedBothPaths(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v4/projects/42/merge_requests/1/discussions" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"400 Bad Request"}`)
	}))

	_, err := Create(t.Context(), client, CreateInput{ProjectID: "42", MRIID: 1, Body: "x"})

	if err == nil {
		t.Fatal("Create() error = nil, want the 400 with its hint")
	}
	for _, want := range []string{
		"head_sha and the file's path (send old_path and new_path)",
		"and both paths on a renamed file",
		"file both paths",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want the 400 hint to say %q", err, want)
			}
		})
	}
	if stale := "text both old_path and new_path"; strings.Contains(err.Error(), stale) {
		t.Errorf("error = %v, still asks every text position for both paths (%q)", err, stale)
	}
}

// lineRule is the rule the position guidance and the 400 hint give a text
// position's line by: GitLab finds the line only where both of its numbers
// match the diff line (Gitlab::Diff::File#line_for_position), so an unchanged
// line needs both, and the check before the write refuses it with one when
// it can read the diff (toolutil.ValidateDiffPosition).
const lineRule = "new_line for an added line, old_line for a removed one, both for an unchanged one"

// noLineRefusal opens the refusal of a text position that names no line
// (toolutil.ValidateTextPosition), which gives the line by [lineRule]. It
// used to ask for new_line or old_line.
const noLineRefusal = "a text position needs its line (" + lineRule + ")"

// TestCreate_BadRequest_HintAsksAnUnchangedLineForBothNumbers holds the hint
// a 400 from the create is answered with to [lineRule]. An unchanged line
// given one number is not found and the thread is refused for its line code,
// and the hint used to ask for new_line or old_line, the mistake that answer
// follows.
func TestCreate_BadRequest_HintAsksAnUnchangedLineForBothNumbers(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"400 Bad Request"}`)
	}))

	_, err := Create(t.Context(), client, CreateInput{ProjectID: "42", MRIID: 1, Body: "x"})

	if err == nil || !strings.Contains(err.Error(), lineRule) {
		t.Fatalf("error = %v, want the 400 hint to say %q", err, lineRule)
	}
}

// TestCreate_PositionValidationError verifies Create returns the validation
// error when a text position targets a file outside the MR diff.
func TestCreate_PositionValidationError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1" {
			testutil.RespondJSON(w, http.StatusOK, `{"diff_refs":{"base_sha":"aaa","start_sha":"ccc","head_sha":"bbb"}}`)
			return
		}
		if strings.Contains(r.URL.Path, "/diffs") {
			testutil.RespondJSON(w, http.StatusOK, `[{"old_path":"other.go","new_path":"other.go","diff":"@@ -1,1 +1,1 @@\n-old\n+new\n"}]`)
			return
		}
		t.Errorf("unexpected API call: %s %s", r.Method, r.URL.Path)
		http.Error(w, "unexpected API call", http.StatusInternalServerError)
	}))

	_, err := Create(t.Context(), client, CreateInput{
		ProjectID: "42",
		MRIID:     1,
		Body:      "missing file",
		Position: &DiffPosition{
			BaseSHA: "aaa", StartSHA: "ccc", HeadSHA: "bbb",
			NewPath: "missing.go",
			NewLine: 1,
		},
	})
	if err == nil {
		t.Fatal("expected position validation error")
	}
	checkOutsideTheDiffRefusal(t, err)
}

// checkOutsideTheDiffRefusal holds the refusal of a text position on a file
// outside the merge request's diff to what such a file can still take. GitLab
// reads a line, and so the diff, only for a text position (DiffNote), so an
// image or a file position on that file is accepted, and the file, which is
// unchanged, has the one path repository.tree lists at head_sha for both of
// its sides. The refusal used to say that inline comments can only be placed
// on changed files.
func checkOutsideTheDiffRefusal(t *testing.T, err error) {
	t.Helper()
	for _, want := range []string{
		"not in the merge request diff",
		"A text position can only be placed on a line of a file in the diff",
		"send position_type file with the path repository.tree lists at head_sha as both old_path and new_path",
		"or omit the position parameter",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want it to say %q", err.Error(), want)
			}
		})
	}
	if stale := "only be placed on changed files"; strings.Contains(err.Error(), stale) {
		t.Errorf("error = %q, still says %q, while an image or file position may name a file outside the diff", err.Error(), stale)
	}
}

// ---------------------------------------------------------------------------
// Resolve — missing project_id, canceled context, API error
// ---------------------------------------------------------------------------.

// TestResolve_MissingProjectID verifies Resolve when missing project ID.
func TestResolve_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Resolve(context.Background(), client, ResolveInput{MRIID: 1, DiscussionID: "abc123", Resolved: true})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestResolve_CancelledContext verifies Resolve when cancelled context.
func TestResolve_CancelledContext(t *testing.T) {
	ctx := testutil.CancelledCtx(t)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Resolve(ctx, client, ResolveInput{ProjectID: "42", MRIID: 1, DiscussionID: "abc123", Resolved: true})
	if err == nil {
		t.Fatal("expected context.Canceled error, got nil")
	}
}

// TestResolve_APIError verifies Resolve when API error.
func TestResolve_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))
	_, err := Resolve(context.Background(), client, ResolveInput{ProjectID: "42", MRIID: 1, DiscussionID: "abc123", Resolved: true})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// Reply — missing project_id, canceled context, API error
// ---------------------------------------------------------------------------.

// TestReply_MissingProjectID verifies Reply when missing project ID.
func TestReply_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Reply(context.Background(), client, ReplyInput{MRIID: 1, DiscussionID: "abc123", Body: "x"})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestReply_CancelledContext verifies Reply when cancelled context.
func TestReply_CancelledContext(t *testing.T) {
	ctx := testutil.CancelledCtx(t)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Reply(ctx, client, ReplyInput{ProjectID: "42", MRIID: 1, DiscussionID: "abc123", Body: "x"})
	if err == nil {
		t.Fatal("expected context.Canceled error, got nil")
	}
}

// TestReply_APIError verifies Reply when API error.
func TestReply_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	_, err := Reply(context.Background(), client, ReplyInput{ProjectID: "42", MRIID: 1, DiscussionID: "abc123", Body: "x"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// List — missing project_id, canceled context, API error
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
// Get — canceled context, API error
// ---------------------------------------------------------------------------.

// TestGet_CancelledContext verifies Get when cancelled context.
func TestGet_CancelledContext(t *testing.T) {
	ctx := testutil.CancelledCtx(t)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Get(ctx, client, GetInput{ProjectID: "42", MRIID: 1, DiscussionID: "abc123"})
	if err == nil {
		t.Fatal("expected context.Canceled error, got nil")
	}
}

// TestGet_APIError verifies Get when API error.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	_, err := Get(context.Background(), client, GetInput{ProjectID: "42", MRIID: 1, DiscussionID: "notfound"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// UpdateNote — canceled context, API error
// ---------------------------------------------------------------------------.

// TestUpdateNote_CancelledContext verifies UpdateNote when cancelled context.
func TestUpdateNote_CancelledContext(t *testing.T) {
	ctx := testutil.CancelledCtx(t)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := UpdateNote(ctx, client, UpdateNoteInput{ProjectID: "42", MRIID: 1, DiscussionID: "abc123", NoteID: 300, Body: "x"})
	if err == nil {
		t.Fatal("expected context.Canceled error, got nil")
	}
}

// TestUpdateNote_APIError verifies UpdateNote when API error.
func TestUpdateNote_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	_, err := UpdateNote(context.Background(), client, UpdateNoteInput{ProjectID: "42", MRIID: 1, DiscussionID: "abc123", NoteID: 300, Body: "x"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUpdateNote_NotFoundAPIError verifies UpdateNote uses the note lookup
// hint for non-403 API failures such as 404.
func TestUpdateNote_NotFoundAPIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Note Not Found"}`)
	}))

	_, err := UpdateNote(context.Background(), client, UpdateNoteInput{ProjectID: "42", MRIID: 1, DiscussionID: "abc123", NoteID: 300, Body: "x"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if !strings.Contains(err.Error(), "mr_review.discussion_get") {
		t.Fatalf("error = %q, want discussion get hint", err.Error())
	}
}

// ---------------------------------------------------------------------------
// DeleteNote — canceled context, API error
// ---------------------------------------------------------------------------.

// TestDeleteNote_CancelledContext verifies DeleteNote when cancelled context.
func TestDeleteNote_CancelledContext(t *testing.T) {
	ctx := testutil.CancelledCtx(t)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	err := DeleteNote(ctx, client, DeleteNoteInput{ProjectID: "42", MRIID: 1, DiscussionID: "abc123", NoteID: 300})
	if err == nil {
		t.Fatal("expected context.Canceled error, got nil")
	}
}

// TestDeleteNote_APIError verifies DeleteNote when API error.
func TestDeleteNote_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	err := DeleteNote(context.Background(), client, DeleteNoteInput{ProjectID: "42", MRIID: 1, DiscussionID: "abc123", NoteID: 300})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// FormatNoteMarkdown
// ---------------------------------------------------------------------------.

// noteHints is the guidance section a discussion note card closes with, and
// threadHints the one a thread closes with.
const (
	noteHints = "\n---\n💡 **Next steps:**\n" +
		"- Use action 'mr_review.discussion_note_update' to edit this note\n" +
		"- Use action 'mr_review.discussion_note_delete' to remove this note\n" +
		"- Use action 'mr_review.discussion_resolve' to resolve or unresolve the thread it belongs to\n"
	threadHints = "\n---\n💡 **Next steps:**\n" +
		"- Use action 'mr_review.discussion_reply' to reply to this discussion\n" +
		"- Use action 'mr_review.discussion_resolve' to resolve or unresolve it\n" +
		"- Use action 'mr_review.discussion_note_update' to edit one of its notes\n"
)

// TestFormatNoteMarkdown_Full verifies the whole rendering of one discussion
// note, through the note card every note tool in the tree shares: the
// resolution state is a word rather than a bare true, it is shown only for a
// note that can be resolved, and the resolver is named.
func TestFormatNoteMarkdown_Full(t *testing.T) {
	n := NoteOutput{
		ID:         500,
		Body:       "Looks good!",
		Author:     &toolutil.NoteUserOutput{Username: "reviewer"},
		CreatedAt:  "2026-03-02T12:00:00Z",
		Resolvable: true,
		Resolved:   true,
		ResolvedBy: &toolutil.NoteUserOutput{Username: "maintainer"},
	}
	want := "## Discussion Note #500\n\n" +
		"- **Author**: @reviewer\n" +
		"- **Created**: 2 Mar 2026 12:00 UTC\n" +
		"- **Resolvable**: resolved\n" +
		"- **Resolved By**: @maintainer\n" +
		"- **Body**: Looks good!\n" + noteHints
	if got := FormatNoteMarkdown(n); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatNoteMarkdown_Minimal verifies that a note nothing can resolve shows
// no resolution row at all: the "**Resolved**: false" this replaced was printed
// on every note, resolvable or not.
func TestFormatNoteMarkdown_Minimal(t *testing.T) {
	n := NoteOutput{ID: 1, Body: "hi", Author: &toolutil.NoteUserOutput{Username: "u"}, CreatedAt: "2026-01-01T00:00:00Z"}
	want := "## Discussion Note #1\n\n" +
		"- **Author**: @u\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **Body**: hi\n" + noteHints
	if got := FormatNoteMarkdown(n); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatNoteMarkdown_ConfidentialIsInternal verifies that a note GitLab
// marked confidential is shown as internal, which is the same restriction under
// the other entity's spelling.
func TestFormatNoteMarkdown_ConfidentialIsInternal(t *testing.T) {
	n := NoteOutput{ID: 2, Body: "secret", Author: &toolutil.NoteUserOutput{Username: "u"}, CreatedAt: "2026-01-01T00:00:00Z", Confidential: true}
	want := "## Discussion Note #2\n\n" +
		"- **Author**: @u\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **Internal note**\n" +
		"- **Body**: secret\n" + noteHints
	if got := FormatNoteMarkdown(n); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatOutputMarkdown
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_Full verifies the whole rendering of a discussion
// thread through the renderer every discussion family shares: each note is a
// list item naming its author, time and ID, with the body quoted underneath.
//
// A note body is written by anybody who can comment, so it is quoted rather
// than interpolated: the "### Note N (by author)" heading this replaced put the
// author in a heading and the body at column zero.
func TestFormatOutputMarkdown_Full(t *testing.T) {
	d := Output{
		ID:             "disc-abc",
		IndividualNote: false,
		Notes: []*toolutil.DiscussionThreadNoteOutput{
			{ID: 1, Body: "First", Author: &toolutil.NoteUserOutput{Username: "alice"}, CreatedAt: "2026-01-01T00:00:00Z"},
			{ID: 2, Body: "Reply", Author: &toolutil.NoteUserOutput{Username: "bob"}, CreatedAt: "2026-01-02T00:00:00Z"},
		},
	}
	want := "## Discussion disc-abc\n\n" +
		"- **@alice** (1 Jan 2026 00:00 UTC, note 1):\n  > First\n" +
		"- **@bob** (2 Jan 2026 00:00 UTC, note 2):\n  > Reply\n" + threadHints
	if got := FormatOutputMarkdown(d); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatOutputMarkdown_Empty verifies that a thread GitLab sent no note for
// renders its heading and the guidance, and nothing in between.
func TestFormatOutputMarkdown_Empty(t *testing.T) {
	want := "## Discussion empty-disc\n" + threadHints
	if got := FormatOutputMarkdown(Output{ID: "empty-disc", IndividualNote: true}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdown
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_WithDiscussions verifies the whole rendering of a
// page of threads, through the same shared renderer a single thread goes
// through, so a thread reads the same whether it was listed or fetched. The
// ID/Notes/Individual table this replaced showed the thread ids and none of
// what anybody said in them.
func TestFormatListMarkdown_WithDiscussions(t *testing.T) {
	out := ListOutput{
		Discussions: []Output{
			{ID: "d1", IndividualNote: false, Notes: []*toolutil.DiscussionThreadNoteOutput{
				{ID: 1, Body: "First", Author: &toolutil.NoteUserOutput{Username: "alice"}, CreatedAt: "2026-01-01T00:00:00Z"},
				{ID: 2, Body: "Reply", Author: &toolutil.NoteUserOutput{Username: "bob"}, CreatedAt: "2026-01-02T00:00:00Z"},
			}},
			{ID: "d2", IndividualNote: true, Notes: []*toolutil.DiscussionThreadNoteOutput{
				{ID: 3, Body: "Standalone", Author: &toolutil.NoteUserOutput{Username: "carol"}, CreatedAt: "2026-01-03T00:00:00Z"},
			}},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 5, Page: 1, PerPage: 20, TotalPages: 1},
	}
	want := "## MR Discussions (5)\n\n" +
		"### Discussion d1\n" +
		"- **@alice** (1 Jan 2026 00:00 UTC, note 1):\n  > First\n" +
		"- **@bob** (2 Jan 2026 00:00 UTC, note 2):\n  > Reply\n\n" +
		"### Discussion d2\n" +
		"- **@carol** (3 Jan 2026 00:00 UTC, note 3):\n  > Standalone\n\n" +
		"Page 1 of 1 | 5 items total | 20 per page\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'mr_review.discussion_get' to read one thread in full\n" +
		"- Use action 'mr_review.discussion_create' to start a new discussion on this merge request\n"
	if got := FormatListMarkdown(out); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatListMarkdown_Empty verifies that a merge request with no discussion
// renders the one-sentence empty message and no heading counting zero.
func TestFormatListMarkdown_Empty(t *testing.T) {
	want := "No merge request discussions found.\n"
	if got := FormatListMarkdown(ListOutput{Discussions: []Output{}}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// ---------------------------------------------------------------------------
// NoteToOutput — verify UpdatedAt formatting
// ---------------------------------------------------------------------------.

// TestNoteToOutput_NilTimestamps verifies NoteToOutput when nil timestamps.
func TestNoteToOutput_NilTimestamps(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1Discussions {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":"ts001",
				"individual_note":false,
				"notes":[{
					"id":400,
					"body":"no timestamps",
					"author":{"id":1,"username":"tester"},
					"resolved":false,
					"resolvable":true,
					"system":true,
					"internal":true,
					"noteable_type":"MergeRequest",
					"noteable_id":99,
					"noteable_iid":10,
					"commit_id":"sha123",
					"project_id":42
				}]
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{ProjectID: "42", MRIID: 1, Body: "no timestamps"})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	n := out.Notes[0]
	if n.CreatedAt != "" {
		t.Errorf("CreatedAt = %q, want empty for nil timestamp", n.CreatedAt)
	}
	if n.UpdatedAt != "" {
		t.Errorf("UpdatedAt = %q, want empty for nil timestamp", n.UpdatedAt)
	}
	if !n.System {
		t.Error("expected System = true")
	}
	if !n.Internal {
		t.Error("expected Internal = true")
	}
	if n.NoteableType != "MergeRequest" {
		t.Errorf("NoteableType = %q, want %q", n.NoteableType, "MergeRequest")
	}
	if n.NoteableID != 99 {
		t.Errorf("NoteableID = %d, want 99", n.NoteableID)
	}
	if n.NoteableIID != 10 {
		t.Errorf("NoteableIID = %d, want 10", n.NoteableIID)
	}
	if n.CommitID != "sha123" {
		t.Errorf("CommitID = %q, want %q", n.CommitID, "sha123")
	}
	if n.ProjectID != 42 {
		t.Errorf("ProjectID = %d, want 42", n.ProjectID)
	}
}

// ---------------------------------------------------------------------------
// TestActionSpecs_CallAllRoutes — canonical route execution for all 7 tools
// ---------------------------------------------------------------------------.

// TestActionSpecs_CallAllRoutes validates all MR discussion actions through their canonical ActionSpecs routes.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	specs := newMRDiscussionsActionSpecs(t)
	specByTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		specByTool[spec.IndividualTool.Name] = spec
	}

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_mr_discussion_create", map[string]any{"project_id": "42", "merge_request_iid": 1, "body": "new discussion"}},
		{"gitlab_mr_discussion_resolve", map[string]any{"project_id": "42", "merge_request_iid": 1, "discussion_id": "abc123", "resolved": true}},
		{"gitlab_mr_discussion_reply", map[string]any{"project_id": "42", "merge_request_iid": 1, "discussion_id": "abc123", "body": "reply"}},
		{"gitlab_mr_discussion_list", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_mr_discussion_get", map[string]any{"project_id": "42", "merge_request_iid": 1, "discussion_id": "abc123"}},
		{"gitlab_mr_discussion_note_update", map[string]any{"project_id": "42", "merge_request_iid": 1, "discussion_id": "abc123", "note_id": 300, "body": "updated"}},
		{"gitlab_mr_discussion_note_delete", map[string]any{"project_id": "42", "merge_request_iid": 1, "discussion_id": "abc123", "note_id": 300}},
		{noteListTool, map[string]any{"project_id": "42", "merge_request_iid": 1, "discussion_id": "abc123"}},
		{noteGetTool, map[string]any{"project_id": "42", "merge_request_iid": 1, "discussion_id": "abc123", "note_id": 300}},
		{suggestionApplyTool, map[string]any{"suggestion_id": 9}},
		{suggestionBatchApplyTool, map[string]any{"suggestion_ids": []any{9}}},
	}
	if len(tools) != len(specs) {
		t.Fatalf("the table calls %d routes and ActionSpecs builds %d", len(tools), len(specs))
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			spec, ok := specByTool[tt.name]
			if !ok {
				t.Fatalf("missing ActionSpec for %s", tt.name)
			}
			if spec.OwnerPackage != "mrdiscussions" || !spec.OpenWorld {
				t.Fatalf("unexpected ActionSpec semantics for %s: %+v", tt.name, spec)
			}
			result, err := spec.Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.name, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.name)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------.

// respondNotesAndSuggestions answers, for the mock of
// [newMRDiscussionsActionSpecs], the reads of a thread's notes and the two
// suggestion applies, and reports whether r was one of them.
func respondNotesAndSuggestions(w http.ResponseWriter, r *http.Request, noteJSON, suggestionJSON string) bool {
	path := r.URL.Path
	switch {
	case r.Method == http.MethodPut && path == "/api/v4/suggestions/batch_apply":
		testutil.RespondJSON(w, http.StatusOK, "["+suggestionJSON+"]")
	case r.Method == http.MethodPut && strings.HasPrefix(path, "/api/v4/suggestions/"):
		testutil.RespondJSON(w, http.StatusOK, suggestionJSON)
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/notes"):
		testutil.RespondJSON(w, http.StatusOK, "["+noteJSON+"]")
	case r.Method == http.MethodGet && strings.Contains(path, "/notes/"):
		testutil.RespondJSON(w, http.StatusOK, noteJSON)
	default:
		return false
	}
	return true
}

// newMRDiscussionsActionSpecs builds canonical action specs backed by a mock GitLab API.
func newMRDiscussionsActionSpecs(t *testing.T) []toolutil.ActionSpec {
	t.Helper()

	discussionJSON := `{
		"id":"abc123",
		"individual_note":false,
		"notes":[{
			"id":300,
			"body":"comment",
			"author":{"id":1,"username":"jmrplens"},
			"created_at":"2026-03-02T12:00:00Z",
			"updated_at":"2026-03-02T12:00:00Z",
			"resolved":false
		}]
	}`

	noteJSON := `{
		"id":300,
		"body":"reply",
		"author":{"id":1,"username":"jmrplens"},
		"created_at":"2026-03-02T12:00:00Z",
		"updated_at":"2026-03-02T12:00:00Z",
		"resolved":false
	}`

	suggestionJSON := `{"id":9,"from_line":1,"to_line":1,"appliable":false,"applied":true,"from_content":"old\n","to_content":"new\n"}`

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if respondNotesAndSuggestions(w, r, noteJSON, suggestionJSON) {
			return
		}
		switch {
		// POST .../discussions → create discussion
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/discussions"):
			testutil.RespondJSON(w, http.StatusCreated, discussionJSON)

		// POST .../discussions/{id}/notes → reply to discussion
		case r.Method == http.MethodPost && strings.Contains(path, "/discussions/") && strings.HasSuffix(path, "/notes"):
			testutil.RespondJSON(w, http.StatusCreated, noteJSON)

		// PUT .../discussions/{id}/notes/{noteID} → update note
		case r.Method == http.MethodPut && strings.Contains(path, "/notes/"):
			testutil.RespondJSON(w, http.StatusOK, noteJSON)

		// DELETE .../discussions/{id}/notes/{noteID} → delete note
		case r.Method == http.MethodDelete && strings.Contains(path, "/notes/"):
			w.WriteHeader(http.StatusNoContent)

		// PUT .../discussions/{id} → resolve/unresolve
		case r.Method == http.MethodPut && strings.Contains(path, "/discussions/"):
			testutil.RespondJSON(w, http.StatusOK, discussionJSON)

		// GET .../discussions/{id} → get single discussion
		case r.Method == http.MethodGet && strings.Contains(path, "/discussions/"):
			testutil.RespondJSON(w, http.StatusOK, discussionJSON)

		// GET .../discussions → list discussions
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/discussions"):
			testutil.RespondJSON(w, http.StatusOK, "["+discussionJSON+"]")

		default:
			http.NotFound(w, r)
		}
	}))

	return ActionSpecs(client)
}

// TestValidatePosition_FileNotInDiff verifies that validatePosition refuses a
// text position on a file that is not part of the MR diff, and offers a file
// position on it or a general discussion instead.
func TestValidatePosition_FileNotInDiff(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1" {
			testutil.RespondJSON(w, http.StatusOK, `{"diff_refs":{"base_sha":"base","start_sha":"start","head_sha":"head"}}`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"old_path":"a.go","new_path":"a.go","diff":"@@ -1,3 +1,3 @@\n-old\n+new\n ctx\n"}]`)
	}))
	err := validatePosition(t.Context(), client, "42", 1, &DiffPosition{
		BaseSHA: "base", StartSHA: "start", HeadSHA: "head",
		NewPath: "not_in_diff.go",
		NewLine: 1,
	})
	if err == nil {
		t.Fatal("expected error for file not in diff")
	}
	checkOutsideTheDiffRefusal(t, err)
}

// TestValidatePosition_ValidFile verifies that validatePosition succeeds
// when the file is found in the MR diff and the line is valid.
func TestValidatePosition_ValidFile(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1" {
			testutil.RespondJSON(w, http.StatusOK, `{"diff_refs":{"base_sha":"base","start_sha":"start","head_sha":"head"}}`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"old_path":"a.go","new_path":"a.go","diff":"@@ -1,3 +1,3 @@\n-old\n+new\n ctx\n"}]`)
	}))
	err := validatePosition(t.Context(), client, "42", 1, &DiffPosition{
		BaseSHA: "base", StartSHA: "start", HeadSHA: "head",
		NewPath: "a.go",
		NewLine: 1,
	})
	if err != nil {
		t.Errorf("file should have been found in diff, got: %v", err)
	}
}

// TestValidatePosition_FileWithEmptyDiff_SkipsTheLineCheck verifies that a
// file GitLab lists with an empty diff, as it does for a binary file or one
// whose diff is too large to show, passes whatever line the position names:
// there are no lines to hold it to, so GitLab judges the write.
func TestValidatePosition_FileWithEmptyDiff_SkipsTheLineCheck(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1" {
			testutil.RespondJSON(w, http.StatusOK, `{"diff_refs":{"base_sha":"base","start_sha":"start","head_sha":"head"}}`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"old_path":"logo.png","new_path":"logo.png","diff":""}]`)
	}))
	err := validatePosition(t.Context(), client, "42", 1, &DiffPosition{
		BaseSHA: "base", StartSHA: "start", HeadSHA: "head",
		NewPath: "logo.png",
		NewLine: 99,
	})
	if err != nil {
		t.Errorf("validatePosition() error = %v, want nil for a file with no diff lines", err)
	}
}

// TestValidatePosition_OldPathFallback verifies that validatePosition
// looks the file up by OldPath when NewPath is empty or only blanks, as
// GitLab reads new_path.presence || old_path. Before the blank case was
// handled, a new_path of " " passed the anchor check and was then looked up
// as the path " ", which no diff holds, so a position GitLab would place on
// old_path's file was refused as not in the diff. The out-of-range cases hold
// the fallback to reading the old file's diff: a lookup skipped with a nil
// return would pass the in-range cases and fail these. The file is one the
// diff does not rename, the only kind one path finds at GitLab
// (TestValidatePosition_RenamedFile_NeedsBothPaths).
func TestValidatePosition_OldPathFallback(t *testing.T) {
	tests := []struct {
		name    string
		newPath string
		oldLine int
		wantErr string
	}{
		{name: "new_path empty", newPath: "", oldLine: 1},
		{name: "new_path of blanks", newPath: "  ", oldLine: 1},
		{name: "new_path empty, old_line outside the diff", newPath: "", oldLine: 5, wantErr: "old_line 5"},
		{name: "new_path of blanks, old_line outside the diff", newPath: "  ", oldLine: 5, wantErr: "old_line 5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1" {
					testutil.RespondJSON(w, http.StatusOK, `{"diff_refs":{"base_sha":"base","start_sha":"start","head_sha":"head"}}`)
					return
				}
				testutil.RespondJSON(w, http.StatusOK, `[{"old_path":"old.go","new_path":"old.go","diff":"@@ -1,2 +1,2 @@\n-x\n+y\n"}]`)
			}))
			err := validatePosition(t.Context(), client, "42", 1, &DiffPosition{
				BaseSHA: "base", StartSHA: "start", HeadSHA: "head",
				OldPath: "old.go",
				NewPath: tt.newPath,
				OldLine: tt.oldLine,
			})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("old_path fallback should match, got: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("validatePosition() error = %v, want one naming %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidatePosition_RenamedFile_NeedsBothPaths verifies that a text
// position on a file the merge request renames is refused before the write
// unless it names both of the file's paths. GitLab looks the file's diff up
// by the paths the position carries (Position#diff_options), and git pairs a
// rename only when both paths are among them, so with one path GitLab reads
// the file as deleted or as added and computes the line on that diff, not on
// the rename the merge request shows. Before the check, the line was judged
// against the rename and a position naming one path passed.
func TestValidatePosition_RenamedFile_NeedsBothPaths(t *testing.T) {
	for _, tc := range []struct {
		name             string
		oldPath, newPath string
		wantErr          bool
	}{
		{name: "both paths", oldPath: "old.go", newPath: "renamed.go"},
		{name: "the new path alone", newPath: "renamed.go", wantErr: true},
		{name: "the old path alone", oldPath: "old.go", wantErr: true},
		{name: "the old path and a blank new path", oldPath: "old.go", newPath: "  ", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1" {
					testutil.RespondJSON(w, http.StatusOK, `{"diff_refs":{"base_sha":"base","start_sha":"start","head_sha":"head"}}`)
					return
				}
				testutil.RespondJSON(w, http.StatusOK, `[{"old_path":"old.go","new_path":"renamed.go","renamed_file":true,"diff":"@@ -1,2 +1,2 @@\n x\n-y\n+z\n"}]`)
			}))
			err := validatePosition(t.Context(), client, "42", 1, &DiffPosition{
				BaseSHA: "base", StartSHA: "start", HeadSHA: "head",
				OldPath: tc.oldPath, NewPath: tc.newPath,
				OldLine: 1, NewLine: 1,
			})
			if !tc.wantErr {
				if err != nil {
					t.Errorf("validatePosition() error = %v, want nil for both paths of the rename", err)
				}
				return
			}
			const want = `send old_path "old.go" and new_path "renamed.go"`
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("validatePosition() error = %v, want one saying %q", err, want)
			}
		})
	}
}

// TestValidatePosition_APIError verifies that validatePosition returns nil
// (best-effort) when the diff API call fails.
func TestValidatePosition_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1" {
			testutil.RespondJSON(w, http.StatusOK, `{"diff_refs":{"base_sha":"base","start_sha":"start","head_sha":"head"}}`)
			return
		}
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"500"}`)
	}))
	err := validatePosition(t.Context(), client, "42", 1, &DiffPosition{
		BaseSHA: "base", StartSHA: "start", HeadSHA: "head",
		NewPath: "a.go",
		NewLine: 1,
	})
	if err != nil {
		t.Errorf("expected nil (best-effort skip), got: %v", err)
	}
}

// TestCreate_FullImagePosition verifies that Create maps the full image
// (coordinate) DiffPosition onto the SDK PositionOptions, exercising the
// width/height/x/y branches of buildPositionOptions. An image position is
// judged by those four fields and reads no diff, so the mock answers only
// the write.
func TestCreate_FullImagePosition(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1Discussions {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":"img1","individual_note":false,"notes":[{"id":700,"body":"see here","author":{"id":2,"username":"reviewer"}}]}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		MRIID:     1,
		Body:      "see here",
		CommitID:  "commit-abc",
		CreatedAt: "2026-01-01T00:00:00Z",
		Position: &DiffPosition{
			BaseSHA:      "base000",
			StartSHA:     "start111",
			HeadSHA:      "head222",
			NewPath:      "design.png",
			OldPath:      "design.png",
			PositionType: "image",
			Width:        new(int64(100)),
			Height:       new(int64(200)),
			X:            new(int64(10)),
			Y:            new(int64(20)),
		},
	})
	if err != nil {
		t.Fatalf("Create() image position unexpected error: %v", err)
	}
	if out.ID != "img1" {
		t.Errorf(fmtIDWant, out.ID, "img1")
	}
}

// TestBuildPositionOptions_TextLineRange verifies that buildPositionOptions
// maps a multi-line text DiffPosition (with old_line and a line_range) onto the
// SDK PositionOptions, covering the line-range builder branches.
func TestBuildPositionOptions_TextLineRange(t *testing.T) {
	pos := buildPositionOptions(&DiffPosition{
		BaseSHA:  "base",
		StartSHA: "start",
		HeadSHA:  "head",
		NewPath:  "main.go",
		OldPath:  "main.go",
		OldLine:  5,
		NewLine:  6,
		LineRange: &DiffLineRangeInput{
			Start: &DiffLinePositionInput{LineCode: "code-a", Type: "old", OldLine: 5},
			End:   &DiffLinePositionInput{LineCode: "code-b", Type: "new", NewLine: 6},
		},
	})
	if pos.PositionType == nil || *pos.PositionType != "text" {
		t.Fatalf("PositionType = %v, want text", pos.PositionType)
	}
	if pos.OldLine == nil || *pos.OldLine != 5 {
		t.Errorf("OldLine = %v, want 5", pos.OldLine)
	}
	if pos.LineRange == nil || pos.LineRange.Start == nil || pos.LineRange.End == nil {
		t.Fatal("expected populated line_range start and end")
	}
	if pos.LineRange.Start.LineCode == nil || *pos.LineRange.Start.LineCode != "code-a" {
		t.Errorf("Start.LineCode = %v, want code-a", pos.LineRange.Start.LineCode)
	}
	if pos.LineRange.End.NewLine == nil || *pos.LineRange.End.NewLine != 6 {
		t.Errorf("End.NewLine = %v, want 6", pos.LineRange.End.NewLine)
	}
}

// TestBuildLineRangeOptions_Empty verifies that buildLineRangeOptions returns
// nil when both endpoints are nil.
func TestBuildLineRangeOptions_Empty(t *testing.T) {
	if lr := buildLineRangeOptions(&DiffLineRangeInput{}); lr != nil {
		t.Errorf("expected nil line range for empty endpoints, got %+v", lr)
	}
}

// TestNoteToOutput_PositionAndResolvedBy verifies that NoteToOutput surfaces the
// full position sub-object (including line_range) and the resolved_by object
// from a fully populated note, exercising the output-side converters.
func TestNoteToOutput_PositionAndResolvedBy(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathMR1Discussions {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":"pos1",
				"individual_note":false,
				"notes":[{
					"id":800,
					"body":"inline",
					"author":{"id":2,"username":"reviewer","name":"Rev"},
					"created_at":"2026-03-02T12:00:00Z",
					"updated_at":"2026-03-02T12:05:00Z",
					"expires_at":"2026-04-02T12:00:00Z",
					"resolved":true,
					"resolvable":true,
					"resolved_at":"2026-03-03T09:00:00Z",
					"resolved_by":{"id":7,"username":"maintainer"},
					"attachment":"file.png",
					"title":"a title",
					"file_name":"snippet.go",
					"position":{
						"base_sha":"b","start_sha":"s","head_sha":"h",
						"position_type":"text","new_path":"main.go","new_line":12,
						"old_path":"main.go","old_line":11,
						"line_range":{
							"start":{"line_code":"lc1","type":"old","old_line":11},
							"end":{"line_code":"lc2","type":"new","new_line":12}
						}
					}
				}]
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{ProjectID: testProjectID, MRIID: 1, Body: "inline"})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	n := out.Notes[0]
	assertNoteScalars(t, n)
	assertNotePosition(t, n.Position)
}

// assertNoteScalars verifies the additive scalar / user sub-object fields mapped
// by NoteToOutput from a fully populated note.
func assertNoteScalars(t *testing.T, n *toolutil.DiscussionThreadNoteOutput) {
	t.Helper()
	if n.Author == nil || n.Author.Name != "Rev" {
		t.Fatalf("Author = %+v, want name Rev", n.Author)
	}
	if n.ResolvedBy == nil || n.ResolvedBy.Username != "maintainer" {
		t.Fatalf("ResolvedBy = %+v, want maintainer", n.ResolvedBy)
	}
	if n.ResolvedAt == "" {
		t.Errorf("expected resolved_at populated, got %q", n.ResolvedAt)
	}
}

// assertNotePosition verifies the position sub-object (including its multi-line
// line_range) mapped by NoteToOutput.
func assertNotePosition(t *testing.T, pos *toolutil.NotePositionOutput) {
	t.Helper()
	if pos == nil {
		t.Fatal("expected position object")
	}
	if pos.NewLine != 12 || pos.OldLine != 11 {
		t.Errorf("position lines = %d/%d, want 12/11", pos.NewLine, pos.OldLine)
	}
	if pos.LineRange == nil || pos.LineRange.Start == nil || pos.LineRange.End == nil {
		t.Fatal("expected populated line_range start/end on output position")
	}
	if pos.LineRange.Start.LineCode != "lc1" || pos.LineRange.End.NewLine != 12 {
		t.Errorf("line_range endpoints not mapped: %+v", pos.LineRange)
	}
}

// TestNoteAuthorUsername_NilAuthor verifies the nil guard the shared
// AuthorUsername method carries, which this package's formatters rely on,
// returns an empty string when the author object is absent.
func TestNoteAuthorUsername_NilAuthor(t *testing.T) {
	if got := toolutil.DiscussionThreadNoteOutput(NoteOutput{ID: 1}).AuthorUsername(); got != "" {
		t.Errorf("AuthorUsername() with a nil author = %q, want empty", got)
	}
}

// TestNoteResolvedByOutput_Empty verifies noteResolvedByOutput returns nil when
// no user has resolved the note.
func TestNoteResolvedByOutput_Empty(t *testing.T) {
	if got := toolutil.NewNoteUserOutputFromResolvedBy(gl.NoteResolvedBy{}, toolutil.NoteUserExtra{}); got != nil {
		t.Errorf("expected nil resolved_by for zero user, got %+v", got)
	}
}

// TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported verifies the one
// failure the captured response adds to every handler here: GitLab's answer
// decodes for the SDK and not for the fields this package reads beside it,
// which is a fault in the type naming them and is reported rather than
// swallowed. A string where a note's `imported` is a bool is the shape, on
// a note alone, inside a thread, and inside a list of threads.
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
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "create", Call: func() error {
			_, err := Create(t.Context(), client, CreateInput{ProjectID: testProjectID, MRIID: 1, Body: "x"})
			return err
		}},
		{Name: "resolve", Call: func() error {
			_, err := Resolve(t.Context(), client, ResolveInput{ProjectID: testProjectID, MRIID: 1, DiscussionID: "d1", Resolved: true})
			return err
		}},
		{Name: "reply", Call: func() error {
			_, err := Reply(t.Context(), client, ReplyInput{ProjectID: testProjectID, MRIID: 1, DiscussionID: "d1", Body: "x"})
			return err
		}},
		{Name: "list", Call: func() error {
			_, err := List(t.Context(), client, ListInput{ProjectID: testProjectID, MRIID: 1})
			return err
		}},
		{Name: "get", Call: func() error {
			_, err := Get(t.Context(), client, GetInput{ProjectID: testProjectID, MRIID: 1, DiscussionID: "d1"})
			return err
		}},
		{Name: "update note", Call: func() error {
			_, err := UpdateNote(t.Context(), client, UpdateNoteInput{ProjectID: testProjectID, MRIID: 1, DiscussionID: "d1", NoteID: 1, Body: "x"})
			return err
		}},
	})
}

// TestDecorateMRDiscussionMeta_DefaultFallback covers the defensive default
// branch of decorateMRDiscussionMeta for an unknown individual tool name.
func TestDecorateMRDiscussionMeta_DefaultFallback(t *testing.T) {
	var options toolutil.ActionSpecOptions
	decorateMRDiscussionMeta(&options, "gitlab_unknown_tool")
	if options.Usage == "" {
		t.Error("expected fallback Usage to be set")
	}
	if len(options.RelatedActions) == 0 {
		t.Error("expected fallback RelatedActions to be set")
	}
}

// TestActionSpecs_DiscoveryMetadata guards the 1:1-audit R-META requirements:
// every MR discussion action must carry action-specific Usage (not the generic
// placeholder), natural-language aliases, canonical mr_review.* RelatedActions,
// parameter guidance, and an IndividualTool.Description with "Returns:" and
// "See also:" sections.
func TestActionSpecs_DiscoveryMetadata(t *testing.T) {
	specs := newMRDiscussionsActionSpecs(t)
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}

	tools := []string{
		"gitlab_mr_discussion_create",
		"gitlab_mr_discussion_list",
		"gitlab_mr_discussion_get",
		"gitlab_mr_discussion_reply",
		"gitlab_mr_discussion_resolve",
		"gitlab_mr_discussion_note_update",
		"gitlab_mr_discussion_note_delete",
		noteListTool,
		noteGetTool,
		suggestionApplyTool,
		suggestionBatchApplyTool,
	}

	for _, tool := range tools {
		t.Run(tool, func(t *testing.T) {
			assertDiscoveryMetadata(t, tool, byTool[tool])
		})
	}
}

// TestActionSpecs_PositionGuidance_NamesWhereEachPartComesFrom verifies that
// mr_review.discussion_create sends a caller for the three SHAs of a position
// to merge_request.get, whose output carries them as diff_refs, for the file
// and the line to mr_review.changes_get, and for a file outside the diff,
// which an image or file position may name, to repository.tree. The guidance
// used to send a caller to mr_review.changes_get for the SHAs too, which
// lists the diff's files and none of its SHAs. It gives a text position's
// line by [lineRule], where it used to ask for new_line or old_line. And the
// action's Usage names the three things a position anchors a comment to, a
// line of the diff, a point of an image or a whole file, where it used to
// offer only a file and a line.
func TestActionSpecs_PositionGuidance_NamesWhereEachPartComesFrom(t *testing.T) {
	diffRefs, ok := reflect.TypeFor[toolutil.MergeRequestOutput]().FieldByName("DiffRefs")
	if !ok || !strings.HasPrefix(diffRefs.Tag.Get("json"), "diff_refs") {
		t.Fatalf("merge_request.get's output has no diff_refs for the guidance to point at")
	}
	for _, spec := range newMRDiscussionsActionSpecs(t) {
		if spec.IndividualTool.Name != "gitlab_mr_discussion_create" {
			continue
		}
		assertUsageNamesEveryPositionType(t, spec.Usage)
		guidance := spec.ParameterGuidance["position"]
		source := guidance.ValueSource
		for _, want := range []string{
			"base_sha, start_sha and head_sha are the diff_refs of merge_request.get,",
			"the file's old_path and new_path and the line come from mr_review.changes_get.",
			"whose path repository.tree lists at head_sha.",
		} {
			t.Run(want, func(t *testing.T) {
				if !strings.Contains(source, want) {
					t.Errorf("position guidance = %q, want it to say %q", source, want)
				}
			})
		}
		assertBothPathsGuidance(t, guidance)
		if confusions, want := strings.Join(guidance.CommonConfusions, " "), "text (the default) also needs a line of the MR diff ("+lineRule+")"; !strings.Contains(confusions, want) {
			t.Errorf("position guidance confusions = %q, want them to say %q", confusions, want)
		}
		for name, otherPath := range map[string]string{"OldPath": "Send it with new_path", "NewPath": "Send it with old_path"} {
			t.Run(name, func(t *testing.T) {
				field, _ := reflect.TypeFor[DiffPosition]().FieldByName(name)
				description := field.Tag.Get("jsonschema")
				for _, want := range []string{
					otherPath,
					"or from repository.tree for a file outside the diff.",
					"Required for position_type=file and for a text position on a renamed file.",
				} {
					if !strings.Contains(description, want) {
						t.Errorf("%s description = %q, want it to say %q", name, description, want)
					}
				}
			})
		}
		return
	}
	t.Fatal("no ActionSpec projects gitlab_mr_discussion_create")
}

// TestDiffPosition_ImageMeasures_AreDescribedInWholePixels verifies that every
// field of a position that carries an image measure, and the position_type
// that lists them, says the measures are whole pixels. The input takes
// integers, as GitLab declares width, height, x and y
// (lib/api/discussions.rb), and a fraction is refused when the arguments are
// read, but a reference that prints a field's description and not its type
// gave no hint of it for the width, the height or the position_type.
func TestDiffPosition_ImageMeasures_AreDescribedInWholePixels(t *testing.T) {
	for _, name := range []string{"PositionType", "Width", "Height", "X", "Y"} {
		t.Run(name, func(t *testing.T) {
			field, _ := reflect.TypeFor[DiffPosition]().FieldByName(name)
			if description := field.Tag.Get("jsonschema"); !strings.Contains(description, "whole pixels") {
				t.Errorf("%s description = %q, want it to say the measures are whole pixels", name, description)
			}
		})
	}
}

// assertBothPathsGuidance checks that the position guidance asks for both of
// the file's paths, in its example as well, and says why one is not always
// enough. GitLab documents both for a text position, takes one on a file the
// diff does not rename, and finds a renamed file's lines only by both, where
// the guidance used to offer either path as sufficient. Asking for both is a
// recommendation, so it also names the positions the check before the write
// refuses with one path, a file position and a text position on a file the
// diff renames, and says a text or image position on any other file passes
// with one. A file outside the diff has no entry in mr_review.changes_get,
// so the guidance says it takes the path repository.tree lists as both,
// where it used to send the caller to that entry for every file.
func assertBothPathsGuidance(t *testing.T, guidance toolutil.ParameterGuidance) {
	t.Helper()
	confusions := strings.Join(guidance.CommonConfusions, " ")
	for _, want := range []string{
		"Send old_path and new_path, both from the file's entry in mr_review.changes_get, which repeats the path for a file that was not renamed.",
		"A file outside the diff has no entry there, so the path repository.tree lists at head_sha goes in both.",
		"A file position needs both, and so does a text position on a file the diff renames, since GitLab finds a renamed file's lines only by both.",
		"A text or image position on a file that was not renamed is taken with one, although GitLab documents both for a text position.",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(confusions, want) {
				t.Errorf("position guidance confusions = %q, want them to say %q", confusions, want)
			}
		})
	}
	if !strings.Contains(guidance.ExampleBinding, `"old_path":"main.go","new_path":"main.go"`) {
		t.Errorf("position example = %q, want it to send both paths", guidance.ExampleBinding)
	}
}

// assertUsageNamesEveryPositionType checks that mr_review.discussion_create's
// Usage names what each position_type anchors a comment to: a text position
// a line of the diff, an image position a point of an image and a file
// position a whole file. It is the first sentence a model reads of the
// action, and it used to offer a position only for a file and a line.
func assertUsageNamesEveryPositionType(t *testing.T, usage string) {
	t.Helper()
	if want := "Provide a position to attach an inline comment to a line of the diff, a point of an image or a whole file, or omit it for a general MR discussion."; !strings.Contains(usage, want) {
		t.Errorf("Usage = %q, want it to say %q", usage, want)
	}
}

// assertDiscoveryMetadata checks one MR discussion spec against the R-META
// requirements: action-specific Usage, natural-language aliases, canonical
// RelatedActions, parameter guidance, and a Returns:/See also: description.
func assertDiscoveryMetadata(t *testing.T, tool string, spec toolutil.ActionSpec) {
	t.Helper()
	if spec.Usage == "" || strings.Contains(spec.Usage, "Use to execute mrdiscussions domain action.") {
		t.Errorf("%s: Usage must be action-specific, got %q", tool, spec.Usage)
	}
	if len(spec.Aliases) < 2 {
		t.Errorf("%s: expected natural-language aliases, got %v", tool, spec.Aliases)
	}
	if len(spec.RelatedActions) == 0 {
		t.Errorf("%s: expected RelatedActions, got none", tool)
	}
	for _, ra := range spec.RelatedActions {
		if !strings.HasPrefix(ra, "mr_review.") && !strings.HasPrefix(ra, "merge_request.") {
			t.Errorf("%s: RelatedAction %q is not a canonical mr_review.*/merge_request.* id", tool, ra)
		}
	}
	if len(spec.ParameterGuidance) == 0 {
		t.Errorf("%s: expected ParameterGuidance, got none", tool)
	}
	desc := spec.IndividualTool.Description
	if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, "See also:") {
		t.Errorf("%s: IndividualTool.Description must contain Returns:/See also:, got %q", tool, desc)
	}
}

// TestLinePositionOutput_Nil verifies linePositionOutput returns nil for a nil
// SDK line position.
func TestLinePositionOutput_Nil(t *testing.T) {
	if got := toolutil.NewLinePositionOutput(nil); got != nil {
		t.Errorf("toolutil.NewLinePositionOutput(nil) = %+v, want nil", got)
	}
}

// TestLineRangeOutput_NilAndEmpty verifies lineRangeOutput returns nil for a nil
// range and for a range whose endpoints are both nil.
func TestLineRangeOutput_NilAndEmpty(t *testing.T) {
	if got := toolutil.NewLineRangeOutput(nil); got != nil {
		t.Errorf("toolutil.NewLineRangeOutput(nil) = %+v, want nil", got)
	}
	if got := toolutil.NewLineRangeOutput(&gl.LineRange{}); got != nil {
		t.Errorf("toolutil.NewLineRangeOutput(empty) = %+v, want nil", got)
	}
}

// ---------------------------------------------------------------------------
// What an optional input does to the request GitLab receives
//
// Every assertion above this line reads the response, and the response is the
// mock's own fixture: a guard around an optional field can be inverted, the
// caller's value dropped and an empty one sent in its place, without any of
// them noticing. These read the body the handler actually sent.
// ---------------------------------------------------------------------------.

// discussionCreatedBody is the smallest 201 the create endpoint can answer
// with, for the tests whose assertions are all about the request.
const discussionCreatedBody = `{"id":"req-1","individual_note":false,"notes":[]}`

// decodedBody reads the JSON body of a mocked request. It reports rather than
// aborting, because it runs on the httptest server's goroutine.
func decodedBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Errorf("decoding the request body: %v", err)
	}
	return body
}

// assertJSONField asserts what a JSON object says about one key: a nil want
// means the key must be absent, which is the half that catches an unset input
// being sent as an empty value.
func assertJSONField(t *testing.T, obj map[string]any, key string, want any) {
	t.Helper()
	got, present := obj[key]
	switch {
	case want == nil && present:
		t.Errorf("%q = %v, want it absent from %v", key, got, obj)
	case want == nil:
	case !present:
		t.Errorf("%q missing from %v, want %v", key, obj, want)
	case got != want:
		t.Errorf("%q = %v, want %v", key, got, want)
	}
}

// createWithAssertions drives Create against a mock that hands the decoded
// request body to check. The diff listing answers 404 so the position
// pre-check skips and the position reaching GitLab is the one the caller
// spelled.
func createWithAssertions(t *testing.T, in CreateInput, check func(body map[string]any)) {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != pathMR1Discussions {
			http.NotFound(w, r)
			return
		}
		check(decodedBody(t, r))
		testutil.RespondJSON(w, http.StatusCreated, discussionCreatedBody)
	}))
	if _, err := Create(context.Background(), client, in); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
}

// TestCreate_CommitID_SentOnlyWhenTheCallerSetIt asserts that an anchored
// discussion carries the SHA it was given and an unanchored one carries no
// commit_id at all. Inverting that guard swaps the two, which anchors every
// discussion to nothing and leaves the anchor the caller asked for unsent.
func TestCreate_CommitID_SentOnlyWhenTheCallerSetIt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		commitID string
		want     any
	}{
		{name: "anchored to a commit", commitID: "c0ffee1234", want: "c0ffee1234"},
		{name: "not anchored", commitID: "", want: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			createWithAssertions(t, CreateInput{
				ProjectID: testProjectID,
				MRIID:     1,
				Body:      testRefactoringComment,
				CommitID:  tc.commitID,
			}, func(body map[string]any) {
				assertJSONField(t, body, "commit_id", tc.want)
			})
		})
	}
}

// TestUpdateNote_OptionalFields_SentOnlyWhenTheCallerSetThem asserts that a
// note edit carries exactly the fields the caller asked to change. Both guards
// are invisible from the response: inverted, an edit sends an empty body and a
// resolution request sends nothing, and GitLab's answer still parses.
//
// The unresolving case is here because false is the value an omitempty tag is
// most likely to swallow, and losing it turns "unresolve this" into a no-op.
func TestUpdateNote_OptionalFields_SentOnlyWhenTheCallerSetThem(t *testing.T) {
	resolve, unresolve := true, false
	for _, tc := range []struct {
		name         string
		body         string
		resolved     *bool
		wantBody     any
		wantResolved any
	}{
		{name: "body only", body: testUpdatedComment, wantBody: testUpdatedComment},
		{name: "resolving only", resolved: &resolve, wantResolved: true},
		{name: "unresolving only", resolved: &unresolve, wantResolved: false},
		{name: "both", body: testUpdatedComment, resolved: &resolve, wantBody: testUpdatedComment, wantResolved: true},
		{name: "neither"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPut || r.URL.Path != pathMR1Discussion1Note {
					http.NotFound(w, r)
					return
				}
				body := decodedBody(t, r)
				assertJSONField(t, body, "body", tc.wantBody)
				assertJSONField(t, body, "resolved", tc.wantResolved)
				testutil.RespondJSON(w, http.StatusOK, `{"id":300,"body":"Updated comment"}`)
			}))
			if _, err := UpdateNote(context.Background(), client, UpdateNoteInput{
				ProjectID:    testProjectID,
				MRIID:        1,
				DiscussionID: testDiscussionID,
				NoteID:       300,
				Body:         tc.body,
				Resolved:     tc.resolved,
			}); err != nil {
				t.Fatalf("UpdateNote() unexpected error: %v", err)
			}
		})
	}
}

// TestCreate_PositionFields_SentOnlyWhenTheCallerSetThem asserts that every
// optional field of a diff position reaches GitLab exactly when it was given.
// GitLab reads a position as a whole and refuses the ones it cannot resolve,
// so a coordinate silently replaced by an unset one is the difference between
// a comment landing where it was meant to and a 400 nobody can explain. The
// fewest a position can carry is the line of a text position, since GitLab
// completes none without one.
func TestCreate_PositionFields_SentOnlyWhenTheCallerSetThem(t *testing.T) {
	base := DiffPosition{BaseSHA: "base000", StartSHA: "start111", HeadSHA: "head222", NewPath: "design.png"}
	lineOnly := base
	lineOnly.NewLine = 42
	full := base
	full.OldPath, full.OldLine, full.NewLine = "old.png", 7, 42
	full.PositionType, full.Width, full.Height, full.X, full.Y = "image", new(int64(100)), new(int64(200)), new(int64(10)), new(int64(20))

	for _, tc := range []struct {
		name     string
		position DiffPosition
		want     map[string]any
	}{
		{
			name:     "every optional field set",
			position: full,
			want: map[string]any{
				"old_path": "old.png", "old_line": float64(7), "new_line": float64(42),
				"width": float64(100), "height": float64(200), "x": float64(10), "y": float64(20),
			},
		},
		{
			name:     "only the line a text position needs",
			position: lineOnly,
			want: map[string]any{
				"old_path": nil, "old_line": nil, "new_line": float64(42),
				"width": nil, "height": nil, "x": nil, "y": nil,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			createWithAssertions(t, CreateInput{
				ProjectID: testProjectID,
				MRIID:     1,
				Body:      testRefactoringComment,
				Position:  &tc.position,
			}, func(body map[string]any) {
				pos, ok := body["position"].(map[string]any)
				if !ok {
					t.Errorf("position missing from the request body %v", body)
					return
				}
				assertJSONField(t, pos, "new_path", "design.png")
				for key, want := range tc.want {
					assertJSONField(t, pos, key, want)
				}
			})
		})
	}
}

// TestCreate_PositionWithoutNewPath_SendsNone asserts that a position whose
// new_path is left out or blank reaches GitLab without the key. GitLab
// completes such a position with old_path (Position#file_path is
// new_path.presence || old_path), but it looks the file's diff up by the
// paths the position names, [old_path, new_path].compact.uniq, which keeps an
// empty string, and Gitaly hands each to git diff as a pathspec, which git
// refuses for an empty one ("empty string is not a valid pathspec"). On the
// parent the request carried "new_path":"".
func TestCreate_PositionWithoutNewPath_SendsNone(t *testing.T) {
	for _, tc := range []struct {
		name    string
		newPath string
	}{
		{name: "new_path left out", newPath: ""},
		{name: "new_path of blanks", newPath: "  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			createWithAssertions(t, CreateInput{
				ProjectID: testProjectID,
				MRIID:     1,
				Body:      testRefactoringComment,
				Position: &DiffPosition{
					BaseSHA: "base000", StartSHA: "start111", HeadSHA: "head222",
					OldPath: "main.go", NewPath: tc.newPath, OldLine: 7,
				},
			}, func(body map[string]any) {
				pos, ok := body["position"].(map[string]any)
				if !ok {
					t.Errorf("position missing from the request body %v", body)
					return
				}
				assertJSONField(t, pos, "new_path", nil)
				assertJSONField(t, pos, "old_path", "main.go")
			})
		})
	}
}

// TestActionSpecs_PositionSchema_RequiresWhatGitLabRequires asserts that the
// served schema of a position requires the three SHAs and no path. GitLab's
// route requires base_sha, start_sha, head_sha and position_type and declares
// new_path and old_path optional (lib/api/discussions.rb), and completes a
// position with either path. position_type is optional here because the
// handler sends text when it is left out. While new_path was required, a
// client validating against the schema refused a position naming only
// old_path, which the handler and GitLab both take.
func TestActionSpecs_PositionSchema_RequiresWhatGitLabRequires(t *testing.T) {
	for _, spec := range newMRDiscussionsActionSpecs(t) {
		if spec.IndividualTool.Name != "gitlab_mr_discussion_create" {
			continue
		}
		props, _ := spec.Route.InputSchema["properties"].(map[string]any)
		position, _ := props["position"].(map[string]any)
		got := fmt.Sprint(position["required"])
		if want := "[base_sha start_sha head_sha]"; got != want {
			t.Errorf("position required = %s, want %s", got, want)
		}
		return
	}
	t.Fatal("no ActionSpec projects gitlab_mr_discussion_create")
}

// discussionCreateRoute returns the handler every surface reaches
// mr_review.discussion_create through, bound to client, so a test can call
// it with the arguments a caller spells rather than with a typed input.
func discussionCreateRoute(t *testing.T, client *gitlabclient.Client) toolutil.ActionFunc {
	t.Helper()
	for _, spec := range ActionSpecs(client) {
		if spec.IndividualTool.Name == "gitlab_mr_discussion_create" {
			return spec.Route.Handler
		}
	}
	t.Fatal("no ActionSpec projects gitlab_mr_discussion_create")
	return nil
}

// TestCreate_ImageCoordinateOfZero_IsSent asserts that an image position on
// the image's edge reaches GitLab with its coordinate. GitLab takes 0 as a
// value of width, height, x and y, and keeps an image position only with all
// four, so the x and the y of 0 a plain number dropped turned a comment on
// the image's corner into a position GitLab answers as incomplete. The call
// goes through the action route with the arguments as a caller spells them,
// and on the parent the request carried neither x nor y.
func TestCreate_ImageCoordinateOfZero_IsSent(t *testing.T) {
	var mu sync.Mutex
	var sent map[string]any
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != pathMR1Discussions {
			http.NotFound(w, r)
			return
		}
		position, _ := decodedBody(t, r)["position"].(map[string]any)
		mu.Lock()
		sent = position
		mu.Unlock()
		testutil.RespondJSON(w, http.StatusCreated, discussionCreatedBody)
	}))

	_, err := discussionCreateRoute(t, client)(t.Context(), map[string]any{
		"project_id": testProjectID, "merge_request_iid": 1, "body": testRefactoringComment,
		"position": map[string]any{
			"base_sha": "base", "start_sha": "start", "head_sha": "head", "new_path": "assets/logo.png",
			"position_type": "image", "width": 64, "height": 32, "x": 0, "y": 0,
		},
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if sent == nil {
		t.Fatal("no position reached GitLab")
	}
	assertJSONField(t, sent, "width", float64(64))
	assertJSONField(t, sent, "height", float64(32))
	assertJSONField(t, sent, "x", float64(0))
	assertJSONField(t, sent, "y", float64(0))
}

// positionTypePath is the file of the merge request diff the position_type
// tests name, and positionTypeDiff is that diff: positionTypePath with a
// patch of lines, so a text position is judged against them and a pre-check
// that judged every position by line would refuse any position naming none,
// and positionTypeBinaryPath with no patch, as GitLab lists a binary file.
const (
	positionTypePath       = "assets/logo.svg"
	positionTypeBinaryPath = "assets/logo.png"
	positionTypeDiff       = `[{"old_path":"assets/logo.svg","new_path":"assets/logo.svg","diff":"@@ -1,2 +1,2 @@\n-<svg width=\"10\"/>\n+<svg width=\"20\"/>\n <!-- end -->\n"},` +
		`{"old_path":"assets/logo.png","new_path":"assets/logo.png","diff":""}]`
)

// positionTypeGitLab is the GitLab the position_type tests write to. It
// answers the merge request with the position's diff refs and its diff with
// positionTypeDiff, counts those reads, and keeps the position the write
// carried. A write whose position_type is none of the three GitLab declares
// is answered with the 400 Grape refuses it with. It records rather than
// asserts, because it runs on the httptest server's goroutine.
type positionTypeGitLab struct {
	mu    sync.Mutex
	reads int
	sent  map[string]any
}

// handler serves the merge request, its diff and the write named by method
// and path, which is answered with written.
func (g *positionTypeGitLab) handler(t *testing.T, method, path, written string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1":
			g.read()
			testutil.RespondJSON(w, http.StatusOK, `{"diff_refs":{"base_sha":"base","start_sha":"start","head_sha":"head"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1/diffs":
			g.read()
			testutil.RespondJSON(w, http.StatusOK, positionTypeDiff)
		case r.Method == method && r.URL.Path == path:
			position, _ := decodedBody(t, r)["position"].(map[string]any)
			g.mu.Lock()
			g.sent = position
			g.mu.Unlock()
			switch position["position_type"] {
			case "text", "image", "file":
				testutil.RespondJSON(w, http.StatusCreated, written)
			default:
				testutil.RespondJSON(w, http.StatusBadRequest, `{"error":"position[position_type] does not have a valid value"}`)
			}
		default:
			http.NotFound(w, r)
		}
	})
}

// read counts one read of the merge request or of its diff.
func (g *positionTypeGitLab) read() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.reads++
}

// positionTypeCase is one position of the position_type tests, as a caller
// spells it, and what the pre-check does with it: refuse it in words naming
// wantErr, or send it carrying the fields of wantSent (a nil value meaning
// absent), having read the merge request and its diff only when wantRead. A
// case with both is a write GitLab receives and refuses.
type positionTypeCase struct {
	name     string
	position map[string]any
	wantErr  string
	wantSent map[string]any
	wantRead bool
}

// positionTypeCases lists a position of each position_type GitLab declares,
// one it does not, and for each the fields GitLab requires of it present and
// missing. Every position names the SHAs the merge request answers with and
// positionTypePath, which the diff carries.
func positionTypeCases() []positionTypeCase {
	at := func(fields map[string]any) map[string]any {
		position := map[string]any{"base_sha": "base", "start_sha": "start", "head_sha": "head", "new_path": positionTypePath}
		maps.Copy(position, fields)
		return position
	}
	return []positionTypeCase{
		{
			name: "text on an added line", position: at(map[string]any{"position_type": "text", "new_line": 1}),
			wantSent: map[string]any{"position_type": "text", "new_line": float64(1)}, wantRead: true,
		},
		{
			name: "text by default on an added line", position: at(map[string]any{"new_line": 1}),
			wantSent: map[string]any{"position_type": "text", "new_line": float64(1)}, wantRead: true,
		},
		{
			name: "text on a line outside the diff", position: at(map[string]any{"position_type": "text", "new_line": 40}),
			wantErr: "outside the diff range", wantRead: true,
		},
		{
			name: "text by default on a line outside the diff", position: at(map[string]any{"new_line": 40}),
			wantErr: "outside the diff range", wantRead: true,
		},
		{
			name:     "text on a file the diff shows no patch for",
			position: at(map[string]any{"position_type": "text", "new_path": positionTypeBinaryPath, "new_line": 40}),
			wantSent: map[string]any{"position_type": "text", "new_line": float64(40)}, wantRead: true,
		},
		{
			name: "text naming no line", position: at(map[string]any{"position_type": "text"}),
			wantErr: noLineRefusal,
		},
		{
			name: "text by default naming no line", position: at(map[string]any{}),
			wantErr: noLineRefusal,
		},
		{
			name:     "text naming only a line range",
			position: at(map[string]any{"line_range": map[string]any{"start": map[string]any{"new_line": 1}, "end": map[string]any{"new_line": 1}}}),
			wantErr:  noLineRefusal,
		},
		{
			name:     "image with width, height, x and y",
			position: at(map[string]any{"position_type": "image", "width": 64, "height": 32, "x": 12, "y": 8}),
			wantSent: map[string]any{
				"position_type": "image", "width": float64(64), "height": float64(32), "x": float64(12), "y": float64(8),
				"new_line": nil, "old_line": nil,
			},
		},
		{
			name:     "image at a fraction of a pixel",
			position: at(map[string]any{"position_type": "image", "width": 64, "height": 32, "x": 12.5, "y": 8}),
			wantErr:  "position.x",
		},
		{
			name:     "image at its top left corner",
			position: at(map[string]any{"position_type": "image", "width": 64, "height": 32, "x": 0, "y": 0}),
			wantSent: map[string]any{"position_type": "image", "x": float64(0), "y": float64(0)},
		},
		{
			name: "image without x and y", position: at(map[string]any{"position_type": "image", "width": 64, "height": 32}),
			wantErr: "missing: x, y",
		},
		{
			name: "image without width and height", position: at(map[string]any{"position_type": "image", "x": 12, "y": 8}),
			wantErr: "missing: width, height",
		},
		{
			name: "file with both paths", position: at(map[string]any{"position_type": "file", "old_path": positionTypePath}),
			wantSent: map[string]any{
				"position_type": "file", "old_path": positionTypePath, "new_path": positionTypePath,
				"new_line": nil, "old_line": nil,
			},
		},
		{
			name: "file without its old path", position: at(map[string]any{"position_type": "file"}),
			wantErr: "missing: old_path",
		},
		{
			name:     "file with a blank new path",
			position: at(map[string]any{"position_type": "file", "old_path": positionTypePath, "new_path": " "}),
			wantErr:  "missing: new_path",
		},
		{
			name:     "a type GitLab does not declare",
			position: at(map[string]any{"position_type": "Image", "width": 64, "height": 32, "x": 12, "y": 8}),
			wantErr:  "does not have a valid value", wantSent: map[string]any{"position_type": "Image"},
		},
	}
}

// check asserts what the write did with the case's position, against what
// the GitLab it was sent to recorded.
func (c positionTypeCase) check(t *testing.T, g *positionTypeGitLab, err error) {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case c.wantErr == "" && err != nil:
		t.Errorf("error = %v, want the write sent", err)
	case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
		t.Errorf("error = %v, want one naming %q", err, c.wantErr)
	}
	if read := g.reads > 0; read != c.wantRead {
		t.Errorf("the merge request and its diff were read %d times, want them read: %v", g.reads, c.wantRead)
	}
	if c.wantSent == nil {
		if g.sent != nil {
			t.Errorf("position %v reached GitLab, want it refused before the write", g.sent)
		}
		return
	}
	if g.sent == nil {
		t.Fatalf("no position reached GitLab, want one carrying %v", c.wantSent)
	}
	for key, want := range c.wantSent {
		assertJSONField(t, g.sent, key, want)
	}
}

// TestCreate_EachPositionType_IsJudgedByTheFieldsGitLabRequiresForIt holds
// the position pre-check of mr_review.discussion_create to what GitLab reads
// for each position_type. A text position, named or by default, needs a line
// before anything is read, and is then judged against the lines of the merge
// request's diff. An image position is judged by its width, height, x and y,
// in whole pixels, and a file position by its old and new paths, before any
// request and without reading the diff, since GitLab places neither by a
// line. A position_type GitLab does not declare is left to GitLab, which
// refuses it by name.
//
// On the parent the three text positions naming no line are refused only
// after the merge request and its diff are read, and the image at a fraction
// of a pixel is sent as 12.5, which GitLab places at 12.
func TestCreate_EachPositionType_IsJudgedByTheFieldsGitLabRequiresForIt(t *testing.T) {
	for _, tc := range positionTypeCases() {
		t.Run(tc.name, func(t *testing.T) {
			gitlab := &positionTypeGitLab{}
			client := testutil.NewTestClient(t, gitlab.handler(t, http.MethodPost, pathMR1Discussions, discussionCreatedBody))

			_, err := discussionCreateRoute(t, client)(t.Context(), map[string]any{
				"project_id": testProjectID, "merge_request_iid": 1, "body": testRefactoringComment, "position": tc.position,
			})
			tc.check(t, gitlab, err)
		})
	}
}

// incompletePositionCase is a position, as a caller spells it, that GitLab
// cannot complete, and the words its refusal names.
type incompletePositionCase struct {
	name     string
	position map[string]any
	wantErr  string
}

// incompletePositionCases lists, for each position_type GitLab declares and
// for the text an unnamed type is sent as, a position complete in every
// other part with one part of the anchor every type shares taken away: an
// empty start_sha, a head_sha of blanks, or no path at all. It adds a text
// position with its anchor and no line, the one part a text position needs
// beyond it that is judged without the diff, and one on a negative line,
// which no diff has.
func incompletePositionCases() []incompletePositionCase {
	types := []struct {
		name   string
		fields map[string]any
	}{
		{name: "text", fields: map[string]any{"position_type": "text", "new_line": 1}},
		{name: "text by default", fields: map[string]any{"new_line": 1}},
		{name: "image", fields: map[string]any{"position_type": "image", "width": 64, "height": 32, "x": 12, "y": 8}},
		{name: "file", fields: map[string]any{"position_type": "file", "old_path": positionTypePath}},
	}
	breaks := []struct {
		name    string
		apply   func(position map[string]any)
		wantErr string
	}{
		{name: "an empty start_sha", apply: func(p map[string]any) { p["start_sha"] = "" }, wantErr: "(missing: start_sha)"},
		{name: "a head_sha of blanks", apply: func(p map[string]any) { p["head_sha"] = "  " }, wantErr: "(missing: head_sha)"},
		{
			name:    "no path",
			apply:   func(p map[string]any) { delete(p, "new_path"); delete(p, "old_path") },
			wantErr: "(missing: a path in new_path or old_path)",
		},
	}
	var cases []incompletePositionCase
	for _, typ := range types {
		for _, br := range breaks {
			position := map[string]any{"base_sha": "base", "start_sha": "start", "head_sha": "head", "new_path": positionTypePath}
			maps.Copy(position, typ.fields)
			br.apply(position)
			cases = append(cases, incompletePositionCase{name: typ.name + " with " + br.name, position: position, wantErr: br.wantErr})
		}
	}
	return append(cases, incompletePositionCase{
		name:     "text naming no line",
		position: map[string]any{"base_sha": "base", "start_sha": "start", "head_sha": "head", "new_path": positionTypePath},
		wantErr:  noLineRefusal,
	}, incompletePositionCase{
		name:     "text on a negative line",
		position: map[string]any{"base_sha": "base", "start_sha": "start", "head_sha": "head", "new_path": positionTypePath, "old_line": -2},
		wantErr:  "new_line and old_line are line numbers counted from 1 (got new_line 0, old_line -2)",
	})
}

// TestCreate_IncompletePosition_IsRefusedBeforeAnyRequest holds
// mr_review.discussion_create to the anchor GitLab completes every position
// by (Position#complete?): the start and head commits of the diff and the
// file's path, on every position type. A position missing one is refused in
// words naming it, and nothing is sent, not even the read of the merge
// request's diff, so the refusal holds where the diff cannot be read. GitLab
// would answer the write with a 400 naming no field.
//
// On the parent every case sends a request: the image and file positions go
// straight to the write, and a text position is judged only by the diff,
// which a blank SHA skips and an unreadable merge request leaves to GitLab.
func TestCreate_IncompletePosition_IsRefusedBeforeAnyRequest(t *testing.T) {
	for _, tc := range incompletePositionCases() {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

			_, err := discussionCreateRoute(t, client)(t.Context(), map[string]any{
				"project_id": testProjectID, "merge_request_iid": 1, "body": testRefactoringComment, "position": tc.position,
			})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %v, want a refusal naming %q", err, tc.wantErr)
			}
		})
	}
}

// TestCreate_LineRange_SentWheneverEitherEndpointIsGiven asserts that a
// multi-line range survives with one endpoint named and is dropped only when
// neither is. Requiring both would silently turn a range comment into a
// single-line one, and each endpoint's own fields are asserted here for the
// same reason the position fields are: nothing in the response mentions them.
func TestCreate_LineRange_SentWheneverEitherEndpointIsGiven(t *testing.T) {
	for _, tc := range []struct {
		name               string
		lineRange          DiffLineRangeInput
		wantRange          bool
		wantStart, wantEnd map[string]any
	}{
		{
			name:      "start alone",
			lineRange: DiffLineRangeInput{Start: &DiffLinePositionInput{LineCode: "code-a", Type: "old", OldLine: 5}},
			wantRange: true,
			wantStart: map[string]any{"line_code": "code-a", "type": "old", "old_line": float64(5), "new_line": nil},
		},
		{
			name:      "end alone, spelling only the line it names",
			lineRange: DiffLineRangeInput{End: &DiffLinePositionInput{NewLine: 6}},
			wantRange: true,
			wantEnd:   map[string]any{"new_line": float64(6), "line_code": nil, "type": nil, "old_line": nil},
		},
		{
			name:      "neither endpoint",
			lineRange: DiffLineRangeInput{},
			wantRange: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			createWithAssertions(t, CreateInput{
				ProjectID: testProjectID,
				MRIID:     1,
				Body:      testRefactoringComment,
				// GitLab places a text position by its own line, the range's
				// last, and a range does not stand in for it.
				Position: &DiffPosition{
					BaseSHA: "base000", StartSHA: "start111", HeadSHA: "head222",
					NewPath: "main.go", NewLine: 6, LineRange: &tc.lineRange,
				},
			}, func(body map[string]any) {
				pos, ok := body["position"].(map[string]any)
				if !ok {
					t.Errorf("position missing from the request body %v", body)
					return
				}
				lr, ok := pos["line_range"].(map[string]any)
				if ok != tc.wantRange {
					t.Errorf("line_range present = %t, want %t (position %v)", ok, tc.wantRange, pos)
					return
				}
				if !tc.wantRange {
					return
				}
				assertEndpoint(t, lr, "start", tc.wantStart)
				assertEndpoint(t, lr, "end", tc.wantEnd)
			})
		})
	}
}

// assertEndpoint asserts one endpoint of a line range: absent when want is
// nil, and carrying exactly the fields want names otherwise.
func assertEndpoint(t *testing.T, lineRange map[string]any, key string, want map[string]any) {
	t.Helper()
	endpoint, present := lineRange[key].(map[string]any)
	if want == nil {
		if present {
			t.Errorf("%q = %v, want it absent from %v", key, endpoint, lineRange)
		}
		return
	}
	if !present {
		t.Errorf("%q missing from %v", key, lineRange)
		return
	}
	for field, value := range want {
		assertJSONField(t, endpoint, field, value)
	}
}

// TestFormatNoteMarkdown_InternalFlag_ShownAsAnInternalNote asserts that
// GitLab's own internal flag reaches the card. The card folds internal and
// confidential into one row because they are the same restriction under two
// entity spellings, and only the confidential half was ever rendered here, so
// the internal one could have dropped out of the fold unnoticed.
func TestFormatNoteMarkdown_InternalFlag_ShownAsAnInternalNote(t *testing.T) {
	n := NoteOutput{ID: 3, Body: "team only", Author: &toolutil.NoteUserOutput{Username: "u"}, CreatedAt: "2026-01-01T00:00:00Z", Internal: true}
	want := "## Discussion Note #3\n\n" +
		"- **Author**: @u\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **Internal note**\n" +
		"- **Body**: team only\n" + noteHints
	if got := FormatNoteMarkdown(n); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatOutputMarkdown_NilNote_IsSkipped asserts that a hole in a thread's
// note slice is passed over and the notes around it still render. Notes is a
// slice of pointers, so the guard is the only thing between a formatter and a
// nil dereference that would take the whole tool call down.
func TestFormatOutputMarkdown_NilNote_IsSkipped(t *testing.T) {
	d := Output{ID: "holed", Notes: []*toolutil.DiscussionThreadNoteOutput{
		nil,
		{ID: 9, Body: "here", Author: &toolutil.NoteUserOutput{Username: "z"}, CreatedAt: "2026-01-01T00:00:00Z"},
	}}
	want := "## Discussion holed\n\n" +
		"- **@z** (1 Jan 2026 00:00 UTC, note 9):\n  > here\n" + threadHints
	if got := FormatOutputMarkdown(d); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestUpdateNote_CreatedAt_IsRefusedBeforeAnyRequest verifies the edit of a
// merge request discussion note offers no created_at and refuses one as a
// field the input does not have, before any request (issue 1670). PUT
// .../merge_requests/:noteable_id/discussions/:discussion_id/notes/:note_id
// declares only body and resolved in the pinned live record (19.6.1-ee), and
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
		"project_id": "42", "merge_request_iid": 1, "discussion_id": "d1", "note_id": 7, "body": "b",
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
			_, err := Create(ctx, client, CreateInput{ProjectID: "42", MRIID: 1, Body: "b", CreatedAt: "not-a-date"})
			return err
		},
		"reply": func() error {
			_, err := Reply(ctx, client, ReplyInput{ProjectID: "42", MRIID: 1, DiscussionID: "d1", Body: "b", CreatedAt: "not-a-date"})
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
// that the three writes of a merge request discussion refuse a body that
// carries a quick action the guard asks about, before any request, naming
// what the line does and how to proceed ([toolutil.ConfirmQuickActions]).
// GitLab runs such a line when it saves the note, so the note would merge the
// merge request unasked, which merge_request.merge asks about.
func TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	const text = "LGTM.\n/merge"
	writes := map[string]func() error{
		"create": func() error {
			_, err := Create(ctx, client, CreateInput{ProjectID: "42", MRIID: 1, Body: text})
			return err
		},
		"reply": func() error {
			_, err := Reply(ctx, client, ReplyInput{ProjectID: "42", MRIID: 1, DiscussionID: "d1", Body: text})
			return err
		},
		"update_note": func() error {
			_, err := UpdateNote(ctx, client, UpdateNoteInput{ProjectID: "42", MRIID: 1, DiscussionID: "d1", NoteID: 7, Body: text})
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
// thread create, a reply and an edit GitLab answers with its commands-only
// 202, a body of quick actions alone that it ran and kept as no note,
// publish what the commands did rather than a thread or note with no ID, and
// that the edit names note 1 as the note GitLab deleted.
func TestWrites_CommandsOnlyBody_PublishTheCommandsAndNoNote(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.NoteCommandsOnlyHandler())
	writes := []struct {
		name    string
		write   func() (any, string, error)
		deleted int64
	}{
		{name: "create", write: func() (any, string, error) {
			out, err := Create(t.Context(), client, CreateInput{ProjectID: testProjectID, MRIID: 1, Body: "/label ~bug"})
			return out, FormatOutputMarkdown(out), err
		}},
		{name: "reply", write: func() (any, string, error) {
			out, err := Reply(t.Context(), client, ReplyInput{ProjectID: testProjectID, MRIID: 1, DiscussionID: "d1", Body: "/label ~bug"})
			return out, FormatNoteMarkdown(out), err
		}},
		{name: "update", deleted: 1, write: func() (any, string, error) {
			out, err := UpdateNote(t.Context(), client, UpdateNoteInput{ProjectID: testProjectID, MRIID: 1, DiscussionID: "d1", NoteID: 1, Body: "/label ~bug"})
			return out, FormatNoteMarkdown(out), err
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
// again, the edit naming note 1 as gone, rather than as a failed write a
// model would retry. client-go fails the call itself on such a body, so this
// is the handler's error branch, not the capture reader.
func TestWrites_UnreadableCommandsOnlyAnswer_SayTheWriteRan(t *testing.T) {
	for bodyName, body := range testutil.UnreadableCommandsOnlyBodies {
		t.Run(bodyName, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.NoteAcceptedHandler(body))
			_, err := Create(t.Context(), client, CreateInput{ProjectID: testProjectID, MRIID: 1, Body: "/label ~bug"})
			testutil.AssertCommandsOnlyUnreadable(t, err, 0)
			_, err = Reply(t.Context(), client, ReplyInput{ProjectID: testProjectID, MRIID: 1, DiscussionID: "d1", Body: "/label ~bug"})
			testutil.AssertCommandsOnlyUnreadable(t, err, 0)
			_, err = UpdateNote(t.Context(), client, UpdateNoteInput{ProjectID: testProjectID, MRIID: 1, DiscussionID: "d1", NoteID: 1, Body: "/label ~bug"})
			testutil.AssertCommandsOnlyUnreadable(t, err, 1)
		})
	}
}
