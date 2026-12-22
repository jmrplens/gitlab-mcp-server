// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// mr_changes_test.go contains unit tests for merge request diff/changes
// retrieval and diff version operations. Tests use httptest to mock the
// GitLab Merge Request Diffs API and verify success, not-found, and
// empty-diff scenarios.
package mrchanges

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestMRChangesGet_Success verifies that mrChangesGet returns the correct file
// diffs for a merge request. The mock returns two diffs (one modified file and
// one new file) and the test asserts paths and the new-file flag.
func TestMRChangesGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/merge_requests/1/diffs" {
			testutil.RespondJSON(w, http.StatusOK, `[{"old_path":"internal/tools/repositories.go","new_path":"internal/tools/repositories.go","diff":"@@ -1,5 +1,10 @@\n package mrchanges\n","new_file":false,"renamed_file":false,"deleted_file":false,"a_mode":"100644","b_mode":"100644"},{"old_path":"/dev/null","new_path":"internal/tools/branches.go","diff":"@@ -0,0 +1,20 @@\n+package mrchanges\n","new_file":true,"renamed_file":false,"deleted_file":false,"a_mode":"0","b_mode":"100644"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", MRIID: 1})
	if err != nil {
		t.Fatalf("mrChangesGet() unexpected error: %v", err)
	}
	if len(out.Changes) != 2 {
		t.Errorf("len(out.Changes) = %d, want 2", len(out.Changes))
	}
	if out.Changes[0].NewPath != "internal/tools/repositories.go" {
		t.Errorf("out.Changes[0].NewPath = %q, want %q", out.Changes[0].NewPath, "internal/tools/repositories.go")
	}
	if !out.Changes[1].NewFile {
		t.Error("out.Changes[1].NewFile = false, want true")
	}
}

// TestMRChangesGet_Pagination retains GitLab's page headers without fetching
// more files than the caller requested.
func TestMRChangesGet_Pagination(t *testing.T) {
	cases := []struct {
		name, page, next, previous string
		hasMore                    bool
	}{
		{"First", "1", "2", "", true},
		{"Middle", "2", "3", "1", true},
		{"Last", "3", "", "2", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				testutil.AssertQueryParam(t, r, "page", tc.page)
				testutil.AssertQueryParam(t, r, "per_page", "100")
				testutil.AssertQueryParam(t, r, "unidiff", "true")
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"new_path":"a.go","diff":"+a"}]`,
					testutil.PaginationHeaders{Page: tc.page, PerPage: "100", Total: "201", TotalPages: "3", NextPage: tc.next, PrevPage: tc.previous})
			}))
			page, err := strconv.Atoi(tc.page)
			if err != nil {
				t.Fatal(err)
			}

			out, err := Get(t.Context(), client, GetInput{
				ProjectID: "42", MRIID: 1, Unidiff: true,
				Page: page, PerPage: 100,
			})
			if err != nil {
				t.Fatal(err)
			}
			next, _ := strconv.ParseInt(tc.next, 10, 64)
			previous, _ := strconv.ParseInt(tc.previous, 10, 64)
			want := toolutil.PaginationOutput{
				Page: int64(page), PerPage: 100, TotalItems: 201, TotalPages: 3,
				NextPage: next, PrevPage: previous, HasMore: tc.hasMore,
			}
			if out.Pagination != want {
				t.Errorf("Pagination = %+v, want %+v", out.Pagination, want)
			}
			if calls != 1 || len(out.Changes) != 1 {
				t.Errorf("calls = %d, files = %d, want 1 each", calls, len(out.Changes))
			}
		})
	}
}

// changesRoutes are the two merge request diff lists as the catalog routes
// them, so a case reads the schema a caller is served and calls the handler
// the way every surface does.
func changesRoutes(client *gitlabclient.Client) map[string]toolutil.ActionRoute {
	return map[string]toolutil.ActionRoute{
		"changes_get":        toolutil.RouteAction(client, Get),
		"diff_versions_list": toolutil.RouteAction(client, ListDiffVersions),
	}
}

// TestDiffLists_OrderingAndKeysetArguments_AreNotOffered verifies that neither
// merge request diff list publishes order_by, sort, pagination or page_token
// (issue 1530). GET /projects/:id/merge_requests/:merge_request_iid/diffs
// declares page, per_page and unidiff, and pages the latest diff's files with
// paginated_diffs(params[:page], params[:per_page]) (lib/api/merge_requests.rb
// :716-722 at v19.5.0-ee); GET .../versions declares page and per_page and
// presents paginate(merge_request.merge_request_diffs.order_id_desc)
// (lib/api/merge_request_diffs.rb:32-35). Neither reads an order, and both
// page by offset alone (gitlab-api-live.json, 19.5.0-ee).
func TestDiffLists_OrderingAndKeysetArguments_AreNotOffered(t *testing.T) {
	routes := changesRoutes(testutil.NewTestClient(t, testutil.ForbiddenHandler(t)))
	for _, action := range []string{"changes_get", "diff_versions_list"} {
		for _, param := range []string{"order_by", "sort", "pagination", "page_token"} {
			t.Run(action+"/"+param, func(t *testing.T) {
				props, _ := routes[action].InputSchema["properties"].(map[string]any)
				if _, offered := props[param]; offered {
					t.Errorf("%s schema offers %s, which its route never reads", action, param)
				}
			})
		}
		for _, param := range []string{"page", "per_page"} {
			t.Run(action+"/"+param+" offered", func(t *testing.T) {
				props, _ := routes[action].InputSchema["properties"].(map[string]any)
				if _, offered := props[param]; !offered {
					t.Errorf("%s schema does not offer %s", action, param)
				}
			})
		}
	}
}

// TestDiffLists_OrderingAndKeysetArguments_AreRefusedBeforeAnyRequest verifies
// that each of the four fields [TestDiffLists_OrderingAndKeysetArguments_AreNotOffered]
// holds out of the schemas is refused as a field the input does not have,
// before the request the mock forbids.
func TestDiffLists_OrderingAndKeysetArguments_AreRefusedBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		param string
		value any
	}{
		{param: "order_by", value: "id"},
		{param: "sort", value: "asc"},
		{param: "pagination", value: "keyset"},
		{param: "page_token", value: "abc"},
	}
	for _, action := range []string{"changes_get", "diff_versions_list"} {
		for _, tc := range cases {
			t.Run(action+"/"+tc.param, func(t *testing.T) {
				route := changesRoutes(testutil.NewTestClient(t, testutil.ForbiddenHandler(t)))[action]
				_, err := route.Handler(t.Context(), map[string]any{"project_id": "42", "merge_request_iid": 1, tc.param: tc.value})
				if err == nil || !strings.Contains(err.Error(), `unknown field "`+tc.param+`"`) {
					t.Errorf("%s Handler() error = %v, want %s refused as an unknown field", action, err, tc.param)
				}
			})
		}
	}
}

// TestFormatOutputMarkdown_Pagination keeps page state visible in both empty
// and populated results, including instances that send no total counts.
func TestFormatOutputMarkdown_Pagination(t *testing.T) {
	cases := []struct {
		name       string
		changes    []FileDiffOutput
		pagination toolutil.PaginationOutput
		want       string
	}{
		{
			"WithTotals",
			[]FileDiffOutput{{NewPath: "a.go", Diff: "+a"}},
			toolutil.PaginationOutput{Page: 2, PerPage: 100, TotalItems: 201, TotalPages: 3, NextPage: 3, HasMore: true},
			"Page 2 of 3 | 201 items total | 100 per page",
		},
		{
			"WithoutTotals",
			[]FileDiffOutput{{NewPath: "a.go", Diff: "+a"}},
			toolutil.PaginationOutput{Page: 2, PerPage: 100, NextPage: 3, HasMore: true},
			"Page 2 | 100 per page | more pages available",
		},
		{
			"EmptyLastPage", nil,
			toolutil.PaginationOutput{Page: 3, PerPage: 100},
			"Page 3 | 100 per page | no more pages",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatOutputMarkdown(Output{MRIID: 1, Changes: tc.changes, Pagination: tc.pagination})

			if !strings.Contains(got, tc.want) {
				t.Errorf("rendered = %q, want pagination %q", got, tc.want)
			}
		})
	}
}

// TestFormatOutputMarkdown_FileCount distinguishes a page size from a known
// total and from an unfinished listing without totals.
func TestFormatOutputMarkdown_FileCount(t *testing.T) {
	cases := []struct {
		name       string
		pagination toolutil.PaginationOutput
		want       string
	}{
		{"KnownTotal", toolutil.PaginationOutput{TotalItems: 201, HasMore: true}, "1 of 201"},
		{"UnknownTotal", toolutil.PaginationOutput{HasMore: true}, "1 shown, more available"},
		{"Complete", toolutil.PaginationOutput{TotalItems: 1}, "1"},
		{"CompleteWithoutTotal", toolutil.PaginationOutput{}, "1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatOutputMarkdown(Output{
				MRIID:      1,
				Changes:    []FileDiffOutput{{NewPath: "a.go", Diff: "+a"}},
				Pagination: tc.pagination,
			})

			if !strings.Contains(got, "**Files**: "+tc.want+"\n") {
				t.Errorf("rendered = %q, want file count %q", got, tc.want)
			}
		})
	}
}

// TestMRChangesGet_NotFound verifies that mrChangesGet returns an error when
// the GitLab API responds with 404 for a non-existent merge request.
func TestMRChangesGet_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))

	_, err := Get(context.Background(), client, GetInput{ProjectID: "42", MRIID: 9999})
	if err == nil {
		t.Fatal("mrChangesGet() expected error for non-existent MR, got nil")
	}
}

// TestMRChangesGet_EmptyDiff verifies that mrChangesGet handles an empty diff
// response gracefully, returning zero changes without error.
func TestMRChangesGet_EmptyDiff(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/merge_requests/1/diffs" {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", MRIID: 1})
	if err != nil {
		t.Fatalf("mrChangesGet() unexpected error for empty diff: %v", err)
	}
	if len(out.Changes) != 0 {
		t.Errorf("len(out.Changes) = %d, want 0", len(out.Changes))
	}
}

// TestMRChangesGet_TruncatedFiles verifies that Get populates TruncatedFiles
// for non-deleted files with empty diffs (GitLab truncation behavior).
func TestMRChangesGet_TruncatedFiles(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/merge_requests/1/diffs" {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"old_path":"small.go","new_path":"small.go","diff":"@@ -1 +1 @@\n-a\n+b","new_file":false,"renamed_file":false,"deleted_file":false},
				{"old_path":"big_test.c","new_path":"big_test.c","diff":"","new_file":false,"renamed_file":false,"deleted_file":false},
				{"old_path":"huge_test.c","new_path":"huge_test.c","diff":"","new_file":false,"renamed_file":false,"deleted_file":false},
				{"old_path":"removed.go","new_path":"removed.go","diff":"","new_file":false,"renamed_file":false,"deleted_file":true}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", MRIID: 1})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Changes) != 4 {
		t.Fatalf("len(out.Changes) = %d, want 4", len(out.Changes))
	}
	if len(out.TruncatedFiles) != 2 {
		t.Fatalf("len(out.TruncatedFiles) = %d, want 2", len(out.TruncatedFiles))
	}
	if out.TruncatedFiles[0] != "big_test.c" || out.TruncatedFiles[1] != "huge_test.c" {
		t.Errorf("TruncatedFiles = %v, want [big_test.c huge_test.c]", out.TruncatedFiles)
	}
}

// ---------------------------------------------------------------------------
// Diff Versions — Tests
// ---------------------------------------------------------------------------.

// diffVersionsListResponse identifies the diff versions list response constant used by this package.
const diffVersionsListResponse = `[
  {"id":1,"head_commit_sha":"abc123","base_commit_sha":"def456","start_commit_sha":"ghi789","created_at":"2026-01-15T10:00:00Z","merge_request_id":1,"state":"collected","real_size":"3"},
  {"id":2,"head_commit_sha":"jkl012","base_commit_sha":"mno345","start_commit_sha":"pqr678","created_at":"2026-01-16T10:00:00Z","merge_request_id":1,"state":"collected","real_size":"5"}
]`

// diffVersionGetResponse identifies the diff version get response constant used by this package.
const diffVersionGetResponse = `{
  "id":2,
  "head_commit_sha":"jkl012",
  "base_commit_sha":"mno345",
  "start_commit_sha":"pqr678",
  "created_at":"2026-01-16T10:00:00Z",
  "merge_request_id":1,
  "state":"collected",
  "real_size":"5",
  "patch_id_sha":"9f2c1d0",
  "commits":[
    {"id":"jkl012abc","short_id":"jkl012a","title":"Fix bug","author_name":"Dev","created_at":"2026-01-16T09:00:00Z"}
  ],
  "diffs":[
    {"diff":"@@ -1 +1 @@\n-old\n+new","new_path":"main.go","old_path":"main.go","a_mode":"100644","b_mode":"100644","new_file":false,"renamed_file":false,"deleted_file":false}
  ]
}`

// TestListDiffVersions_Success verifies ListDiffVersions when success.
func TestListDiffVersions_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/merge_requests/1/versions" {
			testutil.RespondJSON(w, http.StatusOK, diffVersionsListResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListDiffVersions(context.Background(), client, DiffVersionsListInput{
		ProjectID: "42", MRIID: 1,
	})
	if err != nil {
		t.Fatalf("ListDiffVersions() unexpected error: %v", err)
	}
	if len(out.DiffVersions) != 2 {
		t.Fatalf("len(DiffVersions) = %d, want 2", len(out.DiffVersions))
	}
	if out.DiffVersions[0].ID != 1 {
		t.Errorf("DiffVersions[0].ID = %d, want 1", out.DiffVersions[0].ID)
	}
	if out.DiffVersions[1].HeadCommitSHA != "jkl012" {
		t.Errorf("DiffVersions[1].HeadCommitSHA = %q, want %q", out.DiffVersions[1].HeadCommitSHA, "jkl012")
	}
	if out.DiffVersions[0].State != "collected" {
		t.Errorf("DiffVersions[0].State = %q, want %q", out.DiffVersions[0].State, "collected")
	}
}

// TestListDiffVersions_MissingProject verifies ListDiffVersions when missing project.
func TestListDiffVersions_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := ListDiffVersions(context.Background(), client, DiffVersionsListInput{
		MRIID: 1,
	})
	if err == nil {
		t.Fatal("ListDiffVersions() expected error for missing project_id, got nil")
	}
}

// TestListDiffVersions_Error verifies ListDiffVersions when error.
func TestListDiffVersions_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))

	_, err := ListDiffVersions(context.Background(), client, DiffVersionsListInput{
		ProjectID: "42", MRIID: 9999,
	})
	if err == nil {
		t.Fatal("ListDiffVersions() expected error for 404, got nil")
	}
}

// TestGetDiffVersion_Success verifies GetDiffVersion when success.
func TestGetDiffVersion_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/merge_requests/1/versions/2" {
			testutil.RespondJSON(w, http.StatusOK, diffVersionGetResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetDiffVersion(context.Background(), client, DiffVersionGetInput{
		ProjectID: "42", MRIID: 1, VersionID: 2,
	})
	if err != nil {
		t.Fatalf("GetDiffVersion() unexpected error: %v", err)
	}
	if out.ID != 2 {
		t.Errorf("ID = %d, want 2", out.ID)
	}
	if out.HeadCommitSHA != "jkl012" {
		t.Errorf("HeadCommitSHA = %q, want %q", out.HeadCommitSHA, "jkl012")
	}
	if out.PatchIDSHA != "9f2c1d0" {
		t.Errorf("PatchIDSHA = %q, want %q", out.PatchIDSHA, "9f2c1d0")
	}
	if len(out.Commits) != 1 {
		t.Fatalf("len(Commits) = %d, want 1", len(out.Commits))
	}
	if out.Commits[0].Title != "Fix bug" {
		t.Errorf("Commits[0].Title = %q, want %q", out.Commits[0].Title, "Fix bug")
	}
	if len(out.Diffs) != 1 {
		t.Fatalf("len(Diffs) = %d, want 1", len(out.Diffs))
	}
	if out.Diffs[0].NewPath != "main.go" {
		t.Errorf("Diffs[0].NewPath = %q, want %q", out.Diffs[0].NewPath, "main.go")
	}
}

// TestGetDiffVersion_MissingProject verifies GetDiffVersion when missing project.
func TestGetDiffVersion_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := GetDiffVersion(context.Background(), client, DiffVersionGetInput{
		MRIID: 1, VersionID: 2,
	})
	if err == nil {
		t.Fatal("GetDiffVersion() expected error for missing project_id, got nil")
	}
}

// TestGetDiffVersion_Error verifies GetDiffVersion when error.
func TestGetDiffVersion_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))

	_, err := GetDiffVersion(context.Background(), client, DiffVersionGetInput{
		ProjectID: "42", MRIID: 1, VersionID: 999,
	})
	if err == nil {
		t.Fatal("GetDiffVersion() expected error for 404, got nil")
	}
}

// TestGetDiffVersion_CreatedAt_SurfacedWhenSentAndEmptyWhenAbsent verifies that
// the version's own created_at and its commits' reach the output as RFC3339,
// and that a payload carrying neither renders neither. Both are pointers GitLab
// leaves out on a version it is still collecting, so the guard that reads them
// decides between an empty field and a dereference of nothing.
func TestGetDiffVersion_CreatedAt_SurfacedWhenSentAndEmptyWhenAbsent(t *testing.T) {
	const withDates = `{"id":3,"created_at":"2026-01-16T10:00:00Z","commits":[{"id":"abc","created_at":"2026-01-16T09:00:00Z"}]}`
	const withoutDates = `{"id":3,"commits":[{"id":"abc"}]}`

	get := func(t *testing.T, body string) DiffVersionOutput {
		t.Helper()
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
		out, err := GetDiffVersion(context.Background(), client, DiffVersionGetInput{
			ProjectID: "42", MRIID: 1, VersionID: 3,
		})
		if err != nil {
			t.Fatalf("GetDiffVersion() unexpected error: %v", err)
		}
		return out
	}

	t.Run("sent", func(t *testing.T) {
		out := get(t, withDates)
		if out.CreatedAt != "2026-01-16T10:00:00Z" {
			t.Errorf("CreatedAt = %q, want 2026-01-16T10:00:00Z", out.CreatedAt)
		}
		if len(out.Commits) != 1 || out.Commits[0].CreatedAt != "2026-01-16T09:00:00Z" {
			t.Errorf("Commits = %+v, want one created 2026-01-16T09:00:00Z", out.Commits)
		}
	})

	t.Run("absent", func(t *testing.T) {
		out := get(t, withoutDates)
		if out.CreatedAt != "" {
			t.Errorf("CreatedAt = %q, want empty", out.CreatedAt)
		}
		if len(out.Commits) != 1 || out.Commits[0].CreatedAt != "" {
			t.Errorf("Commits = %+v, want one with no created_at", out.Commits)
		}
	})
}

// ---------------------------------------------------------------------------
// MRIID & VersionID required-field validation
// ---------------------------------------------------------------------------.

// assertContains checks contains invariants for tests.
func assertContains(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", substr)
	}
	if !strings.Contains(err.Error(), substr) {
		t.Fatalf("expected error containing %q, got: %v", substr, err)
	}
}

// TestMRIIDRequired_Validation covers MRIIDRequired with table-driven subtests for validation.
func TestMRIIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	tests := []struct {
		name string
		fn   func() error
	}{
		{"Get", func() error {
			_, err := Get(context.Background(), client, GetInput{ProjectID: "42"})
			return err
		}},
		{"ListDiffVersions", func() error {
			_, err := ListDiffVersions(context.Background(), client, DiffVersionsListInput{ProjectID: "42"})
			return err
		}},
		{"GetDiffVersion", func() error {
			_, err := GetDiffVersion(context.Background(), client, DiffVersionGetInput{ProjectID: "42"})
			return err
		}},
		{"RawDiffs", func() error {
			_, err := RawDiffs(context.Background(), client, RawDiffsInput{ProjectID: "42"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertContains(t, tt.fn(), "merge_request_iid")
		})
	}
}

// TestVersionIDRequired_Validation verifies VersionIDRequired when validation.
func TestVersionIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	t.Run("GetDiffVersion", func(t *testing.T) {
		_, err := GetDiffVersion(context.Background(), client, DiffVersionGetInput{ProjectID: "42", MRIID: 1})
		assertContains(t, err, "version_id")
	})
}

// ---------- Tests consolidated from coverage_test.go ----------.

// ---------------------------------------------------------------------------
// FormatOutputMarkdown
// ---------------------------------------------------------------------------.

// fileTableHead is the header and delimiter of the file table the changes
// result and the diff version card share.
const fileTableHead = "| File | Status |\n| --- | --- |\n"

// TestFormatOutputMarkdown_WithChanges verifies the whole rendering of a merge
// request's changes: the counts, the file table, then each patch as a fenced
// block under the file it belongs to. The patches used to be dropped entirely,
// so the result named the files and never showed a line of what changed.
func TestFormatOutputMarkdown_WithChanges(t *testing.T) {
	out := Output{
		MRIID: 42,
		Changes: []FileDiffOutput{
			{NewPath: "main.go", OldPath: "main.go", Diff: "some diff", NewFile: false, DeletedFile: false, RenamedFile: false},
			{NewPath: "new_file.go", OldPath: "/dev/null", Diff: "+new", NewFile: true},
			{NewPath: "removed.go", OldPath: "removed.go", DeletedFile: true},
			{NewPath: "new_name.go", OldPath: "old_name.go", Diff: "rename diff", RenamedFile: true},
		},
	}
	want := "## MR !42 Changes\n\n" +
		"- **Files**: 4\n\n" +
		"### Files\n\n" + fileTableHead +
		"| main.go | modified |\n" +
		"| new_file.go | added |\n" +
		"| removed.go | deleted |\n" +
		"| new_name.go | renamed from old_name.go |\n\n" +
		"### main.go\n\n```diff\nsome diff\n```\n\n" +
		"### new_file.go\n\n```diff\n+new\n```\n\n" +
		"### new_name.go\n\n```diff\nrename diff\n```\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'mr_review.diff_versions_list' to list every diff version of this merge request\n"
	if got := FormatOutputMarkdown(out); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatOutputMarkdown_TruncatedFiles verifies that GitLab's own truncation
// is counted and pointed at truncated_files, and that a deleted file — which
// carries no patch because there is nothing left of it — is not counted as
// truncated.
func TestFormatOutputMarkdown_TruncatedFiles(t *testing.T) {
	out := Output{
		MRIID: 99,
		Changes: []FileDiffOutput{
			{NewPath: "small.go", OldPath: "small.go", Diff: "some diff"},
			{NewPath: "big_test.c", OldPath: "big_test.c", Diff: ""},
			{NewPath: "huge_test.c", OldPath: "huge_test.c", Diff: ""},
			{NewPath: "removed.go", OldPath: "removed.go", Diff: "", DeletedFile: true},
		},
		TruncatedFiles: []string{"big_test.c", "huge_test.c"},
	}
	want := "## MR !99 Changes\n\n" +
		"- **Files**: 4\n" +
		"- **Truncated by GitLab**: 2\n\n" +
		"### Files\n\n" + fileTableHead +
		"| small.go | modified |\n" +
		"| big_test.c | modified |\n" +
		"| huge_test.c | modified |\n" +
		"| removed.go | deleted |\n\n" +
		"### small.go\n\n```diff\nsome diff\n```\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'mr_review.diff_versions_list' to list every diff version of this merge request\n" +
		"- GitLab truncated 2 file diff(s); truncated_files names them. Use action 'mr_review.diff_version_get' with a version_id for the full patch\n"
	if got := FormatOutputMarkdown(out); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatOutputMarkdown_Empty verifies that a merge request with no file
// change renders the one-sentence empty message and no table header.
func TestFormatOutputMarkdown_Empty(t *testing.T) {
	want := "No file changes found.\n"
	if got := FormatOutputMarkdown(Output{MRIID: 7}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatOutputMarkdown_PatchFillsTheBudget_ShownAndTheNextElided pins both
// sides of the diff budget: a patch that reaches it exactly is still shown, and
// the one that no longer fits is named in the note instead of disappearing.
// The note is the only thing telling a reader the rest is reachable through the
// raw diff rather than absent, and nothing drove it.
func TestFormatOutputMarkdown_PatchFillsTheBudget_ShownAndTheNextElided(t *testing.T) {
	full := strings.Repeat("x", diffBudgetBytes)
	got := FormatOutputMarkdown(Output{
		MRIID: 12,
		Changes: []FileDiffOutput{
			{NewPath: "full.go", OldPath: "full.go", Diff: full},
			{NewPath: "next.go", OldPath: "next.go", Diff: "+one more line"},
		},
	})

	if !strings.Contains(got, "### full.go\n\n```diff\n"+full+"\n```\n") {
		t.Error("the patch that exactly fills the budget was not shown")
	}
	if strings.Contains(got, "### next.go") {
		t.Error("the patch past the budget was fenced anyway")
	}
	wantNote := "1 of 2 patches are not shown here: the response would be too large. Read them with action 'mr_review.raw_diffs'.\n"
	if !strings.Contains(got, wantNote) {
		t.Errorf("rendered =\n%q\nwant a note reading\n%q", got, wantNote)
	}
}

// ---------------------------------------------------------------------------
// FormatDiffVersionsListMarkdown
// ---------------------------------------------------------------------------.

// TestFormatDiffVersionsListMarkdown_WithVersions verifies FormatDiffVersionsListMarkdown when with versions.
func TestFormatDiffVersionsListMarkdown_WithVersions(t *testing.T) {
	out := DiffVersionsListOutput{
		DiffVersions: []DiffVersionOutput{
			{ID: 1, State: "collected", HeadCommitSHA: "abcdef1234567890", BaseCommitSHA: "1234567890abcdef", CreatedAt: "2026-01-15T10:00:00Z"},
			{ID: 2, State: "overflow", HeadCommitSHA: "short", BaseCommitSHA: "short2", CreatedAt: "2026-01-16T10:00:00Z"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}
	want := "## MR Diff Versions (2)\n\n" +
		"| ID | State | Head SHA | Base SHA | Created |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| 1 | collected | `abcdef12` | `12345678` | 15 Jan 2026 10:00 UTC |\n" +
		"| 2 | overflow | `short` | `short2` | 16 Jan 2026 10:00 UTC |\n" +
		"\nPage 1 of 1 | 2 items total | 20 per page\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'mr_review.diff_version_get' to read one version's commits and file diffs\n"
	if got := FormatDiffVersionsListMarkdown(out); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatDiffVersionsListMarkdown_Empty verifies that a merge request with
// no diff version renders the one-sentence empty message.
func TestFormatDiffVersionsListMarkdown_Empty(t *testing.T) {
	want := "No diff versions found.\n"
	if got := FormatDiffVersionsListMarkdown(DiffVersionsListOutput{}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatDiffVersionGetMarkdown
// ---------------------------------------------------------------------------.

// TestFormatDiffVersionGetMarkdown_Full verifies FormatDiffVersionGetMarkdown when full.
func TestFormatDiffVersionGetMarkdown_Full(t *testing.T) {
	out := DiffVersionOutput{
		ID:             5,
		State:          "collected",
		HeadCommitSHA:  "abc123",
		BaseCommitSHA:  "def456",
		StartCommitSHA: "ghi789",
		CreatedAt:      "2026-01-16T10:00:00Z",
		RealSize:       "3",
		Commits: []DiffVersionCommitOutput{
			{ID: "fullhashvalue", ShortID: "shrt123", Title: "Fix bug", AuthorName: "Dev"},
			{ID: "anotherhash1234", ShortID: "", Title: "Second commit", AuthorName: "Dev2"},
		},
		Diffs: []FileDiffOutput{
			{NewPath: "main.go", OldPath: "main.go"},
			{NewPath: "added.go", OldPath: "/dev/null", NewFile: true},
			{NewPath: "deleted.go", OldPath: "deleted.go", DeletedFile: true},
			{NewPath: "renamed.go", OldPath: "original.go", RenamedFile: true},
		},
	}
	want := "## Diff Version 5\n\n" +
		"- **ID**: 5\n" +
		"- **State**: collected\n" +
		"- **Head SHA**: `abc123`\n" +
		"- **Base SHA**: `def456`\n" +
		"- **Start SHA**: `ghi789`\n" +
		"- **Created**: 16 Jan 2026 10:00 UTC\n" +
		"- **Real Size**: 3\n\n" +
		"### Commits (2)\n\n" +
		"| SHA | Author | Title |\n| --- | --- | --- |\n" +
		"| `shrt123` | Dev | Fix bug |\n" +
		"| `anotherh` | Dev2 | Second commit |\n\n" +
		"### File Changes (4)\n\n" + fileTableHead +
		"| main.go | modified |\n" +
		"| added.go | added |\n" +
		"| deleted.go | deleted |\n" +
		"| renamed.go | renamed from original.go |\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'mr_review.diff_versions_list' to list every diff version of this merge request\n"
	if got := FormatDiffVersionGetMarkdown(out); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatDiffVersionGetMarkdown_Minimal verifies that a diff version GitLab
// sent nothing optional for shows no label with nothing after it and opens no
// empty section.
func TestFormatDiffVersionGetMarkdown_Minimal(t *testing.T) {
	out := DiffVersionOutput{
		ID:            1,
		State:         "empty",
		HeadCommitSHA: "abc",
		BaseCommitSHA: "def",
	}
	want := "## Diff Version 1\n\n" +
		"- **ID**: 1\n" +
		"- **State**: empty\n" +
		"- **Head SHA**: `abc`\n" +
		"- **Base SHA**: `def`\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'mr_review.diff_versions_list' to list every diff version of this merge request\n"
	if got := FormatDiffVersionGetMarkdown(out); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// ---------------------------------------------------------------------------
// RawDiffs handler
// ---------------------------------------------------------------------------.

// TestRawDiffs_Success verifies RawDiffs when success.
func TestRawDiffs_Success(t *testing.T) {
	const rawDiff = "diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -1 +1 @@\n-old\n+new\n"
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/merge_requests/1/raw_diffs" {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(rawDiff))
			return
		}
		http.NotFound(w, r)
	}))

	out, err := RawDiffs(context.Background(), client, RawDiffsInput{ProjectID: "42", MRIID: 1})
	if err != nil {
		t.Fatalf("RawDiffs() unexpected error: %v", err)
	}
	if out.MRIID != 1 {
		t.Errorf("MRIID = %d, want 1", out.MRIID)
	}
	if out.RawDiff != rawDiff {
		t.Errorf("RawDiff = %q, want %q", out.RawDiff, rawDiff)
	}
}

// TestRawDiffs_MissingProjectID verifies RawDiffs when missing project ID.
func TestRawDiffs_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := RawDiffs(context.Background(), client, RawDiffsInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestRawDiffs_APIError verifies RawDiffs when API error.
func TestRawDiffs_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))
	_, err := RawDiffs(context.Background(), client, RawDiffsInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal("expected API error, got nil")
	}
}

// TestRawDiffs_CancelledContext verifies RawDiffs when cancelled context.
func TestRawDiffs_CancelledContext(t *testing.T) {
	ctx := testutil.CancelledCtx(t)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	_, err := RawDiffs(ctx, client, RawDiffsInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal("expected context.Canceled error, got nil")
	}
}

// ---------------------------------------------------------------------------
// FormatRawDiffsMarkdown
// ---------------------------------------------------------------------------.

// rawDiffsHints is the guidance section the raw diff card closes with.
const rawDiffsHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'mr_review.changes_get' to see the file-by-file change summary\n"

// TestFormatRawDiffsMarkdown_WithDiff verifies the whole rendering of a raw
// patch: the heading, then the patch inside one fenced block.
func TestFormatRawDiffsMarkdown_WithDiff(t *testing.T) {
	const diff = "diff --git a/f.go b/f.go\n--- a/f.go\n+++ b/f.go\n@@ -1 +1 @@\n-old\n+new\n"
	want := "## MR !3 Raw Diffs\n\n```diff\n" + diff + "```\n" + rawDiffsHints
	if got := FormatRawDiffsMarkdown(RawDiffsOutput{MRIID: 3, RawDiff: diff}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatRawDiffsMarkdown_Empty verifies that a merge request with no patch
// renders the one-sentence empty message and opens no fence.
func TestFormatRawDiffsMarkdown_Empty(t *testing.T) {
	want := "No diffs found.\n"
	if got := FormatRawDiffsMarkdown(RawDiffsOutput{MRIID: 4}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatRawDiffsMarkdown_NoTrailingNewline verifies that a patch GitLab
// sent without a trailing newline still gets one before the closing fence,
// which is what keeps the fence on a line of its own.
func TestFormatRawDiffsMarkdown_NoTrailingNewline(t *testing.T) {
	want := "## MR !5 Raw Diffs\n\n```diff\nsome diff without trailing newline\n```\n" + rawDiffsHints
	if got := FormatRawDiffsMarkdown(RawDiffsOutput{MRIID: 5, RawDiff: "some diff without trailing newline"}); got != want {
		t.Errorf("rendered =\n%q\nwant\n%q", got, want)
	}
}

// ---------------------------------------------------------------------------
// Canceled-context paths for existing handlers
// ---------------------------------------------------------------------------.

// TestGet_CancelledContext verifies Get when cancelled context.
func TestGet_CancelledContext(t *testing.T) {
	ctx := testutil.CancelledCtx(t)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	_, err := Get(ctx, client, GetInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal("expected context.Canceled error, got nil")
	}
}

// TestGet_MissingProjectID verifies Get when missing project ID.
func TestGet_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Get(context.Background(), client, GetInput{MRIID: 1})
	if err == nil {
		t.Fatal(testutil.MsgErrEmptyProjectID)
	}
}

// TestListDiffVersions_CancelledContext verifies ListDiffVersions when cancelled context.
func TestListDiffVersions_CancelledContext(t *testing.T) {
	ctx := testutil.CancelledCtx(t)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	_, err := ListDiffVersions(ctx, client, DiffVersionsListInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal("expected context.Canceled error, got nil")
	}
}

// TestGetDiffVersion_CancelledContext verifies GetDiffVersion when cancelled context.
func TestGetDiffVersion_CancelledContext(t *testing.T) {
	ctx := testutil.CancelledCtx(t)

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	_, err := GetDiffVersion(ctx, client, DiffVersionGetInput{ProjectID: "42", MRIID: 1, VersionID: 2})
	if err == nil {
		t.Fatal("expected context.Canceled error, got nil")
	}
}

// TestGetDiffVersion_Unidiff verifies GetDiffVersion when unidiff.
func TestGetDiffVersion_Unidiff(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/merge_requests/1/versions/2" {
			if r.URL.Query().Get("unidiff") != "true" {
				t.Error("expected unidiff=true query parameter")
			}
			testutil.RespondJSON(w, http.StatusOK, diffVersionGetResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetDiffVersion(context.Background(), client, DiffVersionGetInput{
		ProjectID: "42", MRIID: 1, VersionID: 2, Unidiff: true,
	})
	if err != nil {
		t.Fatalf("GetDiffVersion(unidiff) unexpected error: %v", err)
	}
	if out.ID != 2 {
		t.Errorf("ID = %d, want 2", out.ID)
	}
}

// ---------------------------------------------------------------------------
// TestActionSpecs_CallAllRoutes — canonical route execution for all 4 tools
// ---------------------------------------------------------------------------.

// TestActionSpecs_CallAllRoutes validates all MR change actions through their canonical ActionSpecs routes.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	specs := newMRChangesActionSpecs(t)
	specByTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		specByTool[spec.IndividualTool.Name] = spec
	}

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_mr_changes_get", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_mr_diff_versions_list", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_mr_diff_version_get", map[string]any{"project_id": "42", "merge_request_iid": 1, "version_id": 2}},
		{"gitlab_mr_raw_diffs", map[string]any{"project_id": "42", "merge_request_iid": 1}},
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			spec, ok := specByTool[tt.name]
			if !ok {
				t.Fatalf("missing ActionSpec for %s", tt.name)
			}
			if !spec.ReadOnly || !spec.Idempotent || spec.OwnerPackage != "mrchanges" {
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

// TestMRChangesGet_PaginationAndOptions verifies that Get forwards offset
// pagination and unidiff as query parameters to the GitLab Merge Request
// Diffs API, sends no ordering or keyset parameter, and that the
// collapsed/too_large diff flags are surfaced in the output.
func TestMRChangesGet_PaginationAndOptions(t *testing.T) {
	var gotQuery string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/diffs") {
			gotQuery = r.URL.RawQuery
			testutil.RespondJSON(w, http.StatusOK, `[{"old_path":"big.go","new_path":"big.go","diff":"","new_file":false,"deleted_file":false,"collapsed":true,"too_large":true}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{
		ProjectID: "42",
		MRIID:     1,
		Unidiff:   true,
		Page:      2, PerPage: 50,
	})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	for _, want := range []string{"unidiff=true", "page=2", "per_page=50"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(gotQuery, want) {
				t.Errorf("query %q missing %q", gotQuery, want)
			}
		})
	}
	for _, absent := range []string{"order_by", "sort", "pagination", "page_token"} {
		t.Run("no "+absent, func(t *testing.T) {
			if strings.Contains(gotQuery, absent+"=") {
				t.Errorf("query %q carries %s", gotQuery, absent)
			}
		})
	}
	if len(out.Changes) != 1 {
		t.Fatalf("len(Changes) = %d, want 1", len(out.Changes))
	}
	if !out.Changes[0].Collapsed || !out.Changes[0].TooLarge {
		t.Errorf("Collapsed=%v TooLarge=%v, want both true", out.Changes[0].Collapsed, out.Changes[0].TooLarge)
	}
}

// TestListDiffVersions_PaginationAndOptions verifies ListDiffVersions forwards
// the offset parameters to the diff versions endpoint and no ordering or keyset
// parameter.
func TestListDiffVersions_PaginationAndOptions(t *testing.T) {
	var gotQuery string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/versions") {
			gotQuery = r.URL.RawQuery
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := ListDiffVersions(context.Background(), client, DiffVersionsListInput{
		ProjectID: "42",
		MRIID:     1,
		Page:      3, PerPage: 25,
	})
	if err != nil {
		t.Fatalf("ListDiffVersions() unexpected error: %v", err)
	}
	for _, want := range []string{"page=3", "per_page=25"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(gotQuery, want) {
				t.Errorf("query %q missing %q", gotQuery, want)
			}
		})
	}
	for _, absent := range []string{"order_by", "sort", "pagination", "page_token"} {
		t.Run("no "+absent, func(t *testing.T) {
			if strings.Contains(gotQuery, absent+"=") {
				t.Errorf("query %q carries %s", gotQuery, absent)
			}
		})
	}
}

// TestGetDiffVersion_FullCommitFields verifies that diffVersionToOutput surfaces
// every key Entities::Commit sends, authored and committed dates included, and
// none of the CommitDetail keys (status, project_id, stats) even when a body
// carries them.
func TestGetDiffVersion_FullCommitFields(t *testing.T) {
	const body = `{
      "id":2,"head_commit_sha":"jkl012","base_commit_sha":"mno345","start_commit_sha":"pqr678",
      "created_at":"2026-01-16T10:00:00Z","merge_request_id":1,"state":"collected","real_size":"5",
      "commits":[
        {"id":"jkl012abc","short_id":"jkl012a","title":"Fix bug","author_name":"Dev","author_email":"dev@example.com",
         "authored_date":"2026-01-16T08:00:00Z","committer_name":"Comm","committer_email":"comm@example.com",
         "committed_date":"2026-01-16T08:30:00Z","created_at":"2026-01-16T09:00:00Z","message":"Fix bug\n",
         "parent_ids":["p1","p2"],"status":"success","project_id":42,"web_url":"https://gitlab.example.com/c/jkl012abc",
         "trailers":{"Signed-off-by":"Dev"},"extended_trailers":{"Signed-off-by":["Ops","Dev"]},
         "stats":{"additions":10,"deletions":2,"total":12}}
      ],
      "diffs":[]
    }`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/versions/2") {
			testutil.RespondJSON(w, http.StatusOK, body)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetDiffVersion(context.Background(), client, DiffVersionGetInput{ProjectID: "42", MRIID: 1, VersionID: 2})
	if err != nil {
		t.Fatalf("GetDiffVersion() unexpected error: %v", err)
	}
	if len(out.Commits) != 1 {
		t.Fatalf("len(Commits) = %d, want 1", len(out.Commits))
	}
	c := out.Commits[0]
	if c.AuthorEmail != "dev@example.com" {
		t.Errorf("AuthorEmail = %q, want dev@example.com", c.AuthorEmail)
	}
	if c.CommitterName != "Comm" || c.CommitterEmail != "comm@example.com" {
		t.Errorf("Committer = %q/%q", c.CommitterName, c.CommitterEmail)
	}
	if c.AuthoredDate == "" || c.CommittedDate == "" {
		t.Errorf("dates empty: authored=%q committed=%q", c.AuthoredDate, c.CommittedDate)
	}
	if len(c.ParentIDs) != 2 {
		t.Errorf("ParentIDs = %v, want 2 entries", c.ParentIDs)
	}
	if c.WebURL == "" {
		t.Error("WebURL empty")
	}
	if c.Trailers["Signed-off-by"] != "Dev" {
		t.Errorf("Trailers = %v", c.Trailers)
	}
	// GitLab sends every value of a trailer as a list, and both values survive.
	if len(c.ExtendedTrailers) != 1 || !slices.Equal(c.ExtendedTrailers["Signed-off-by"], []string{"Ops", "Dev"}) {
		t.Errorf("ExtendedTrailers = %v, want Signed-off-by from Ops and from Dev", c.ExtendedTrailers)
	}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal commit: %v", err)
	}
	for _, key := range []string{`"status"`, `"project_id"`, `"stats"`} {
		t.Run(key, func(t *testing.T) {
			if strings.Contains(string(data), key+":") {
				t.Errorf("commit publishes %s, which Entities::Commit never sends: %s", key, data)
			}
		})
	}
}

// TestShortSHA_KeepsEightCharactersAndLeavesAShorterOneAlone pins the
// abbreviation the version list shows: a full SHA is cut to GitLab's eight
// characters, and one of eight or fewer is printed as it came.
func TestShortSHA_KeepsEightCharactersAndLeavesAShorterOneAlone(t *testing.T) {
	for _, tc := range []struct {
		name, sha, want string
	}{
		{name: "full sha", sha: "0123456789abcdef", want: "01234567"},
		{name: "exactly eight", sha: "01234567", want: "01234567"},
		{name: "shorter", sha: "abc", want: "abc"},
		{name: "empty", sha: "", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shortSHA(tc.sha); got != tc.want {
				t.Errorf("shortSHA(%q) = %q, want %q", tc.sha, got, tc.want)
			}
		})
	}
}

// TestGetDiffVersion_AnswerNoVersionTypeHolds_ReportsTheDecodeFailure pins that
// an answer client-go's version cannot hold (a commit id that is a number) is
// not published as an empty version.
func TestGetDiffVersion_AnswerNoVersionTypeHolds_ReportsTheDecodeFailure(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":2,"commits":[{"id":5}]}`)
	}))

	_, err := GetDiffVersion(context.Background(), client, DiffVersionGetInput{ProjectID: "42", MRIID: 1, VersionID: 2})
	if _, ok := errors.AsType[*json.UnmarshalTypeError](err); !ok {
		t.Fatalf("error = %v, want client-go's decode failure", err)
	}
}

// TestMRChangeActionSpecs_Metadata verifies the R-META discovery metadata:
// each MR-changes action has non-generic Usage, natural-language aliases beyond
// the tool name, canonical RelatedActions, and a "Returns: … See also: …"
// individual-tool description.
func TestMRChangeActionSpecs_Metadata(t *testing.T) {
	specs := ActionSpecs(nil)
	if len(specs) != 4 {
		t.Fatalf("len(specs) = %d, want 4", len(specs))
	}
	for _, spec := range specs {
		name := spec.IndividualTool.Name
		if strings.HasPrefix(strings.ToLower(spec.Usage), "use to execute") {
			t.Errorf("%s: generic Usage %q", name, spec.Usage)
		}
		if len(spec.RelatedActions) == 0 {
			t.Errorf("%s: empty RelatedActions", name)
		}
		nlAliases := 0
		for _, a := range spec.Aliases {
			if a != name && !strings.HasPrefix(a, "gitlab_") {
				nlAliases++
			}
		}
		if nlAliases == 0 {
			t.Errorf("%s: no natural-language aliases (aliases=%v)", name, spec.Aliases)
		}
		desc := spec.IndividualTool.Description
		if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, "See also:") {
			t.Errorf("%s: weak description %q", name, desc)
		}
		if len(spec.ParameterGuidance) == 0 {
			t.Errorf("%s: empty ParameterGuidance", name)
		}
	}
}

// TestDecorateMRChangeMeta_UnknownTool verifies decorateMRChangeMeta leaves the
// base options untouched for an unrecognized individual tool name.
func TestDecorateMRChangeMeta_UnknownTool(t *testing.T) {
	opts := mrChangeOptions("gitlab_unknown_tool")
	decorateMRChangeMeta(&opts, "gitlab_unknown_tool")
	if !strings.HasPrefix(opts.Usage, "Use to execute") {
		t.Errorf("Usage changed for unknown tool: %q", opts.Usage)
	}
	if opts.IndividualTool.Description != "" {
		t.Errorf("Description set for unknown tool: %q", opts.IndividualTool.Description)
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------.

// TestDiffVersions_UnreadableCapturedPatchIDSHA verifies that both diff version
// handlers return an error rather than a half-filled version when GitLab sends
// patch_id_sha as something that is not a string. The SDK ignores the key its
// own MergeRequestDiffVersion does not model, so the read of the captured
// response is the only thing that can notice.
func TestDiffVersions_UnreadableCapturedPatchIDSHA(t *testing.T) {
	// A list answers with an array and a get with an object, so each case
	// drives a client of its own rather than one shared handler.
	poisoned := func(body string) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
	}
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error {
			client := poisoned(`[{"id":1,"head_commit_sha":"abc","patch_id_sha":42}]`)
			_, err := ListDiffVersions(context.Background(), client, DiffVersionsListInput{ProjectID: "42", MRIID: 7})
			return err
		}},
		{Name: "get", Call: func() error {
			client := poisoned(`{"id":1,"head_commit_sha":"abc","patch_id_sha":42}`)
			_, err := GetDiffVersion(context.Background(), client, DiffVersionGetInput{ProjectID: "42", MRIID: 7, VersionID: 1})
			return err
		}},
	})
}

// newMRChangesActionSpecs builds canonical action specs backed by a mock GitLab API.
func newMRChangesActionSpecs(t *testing.T) []toolutil.ActionSpec {
	t.Helper()

	const diffsJSON = `[{"old_path":"main.go","new_path":"main.go","diff":"@@ -1 +1 @@\n-old\n+new","new_file":false,"renamed_file":false,"deleted_file":false,"a_mode":"100644","b_mode":"100644"}]`
	const versionsJSON = `[{"id":1,"head_commit_sha":"abc123","base_commit_sha":"def456","start_commit_sha":"ghi789","created_at":"2026-01-15T10:00:00Z","merge_request_id":1,"state":"collected","real_size":"3"}]`
	const rawDiffBody = "diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -1 +1 @@\n-old\n+new\n"

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path

		switch {
		// GET .../diffs → list changes
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/diffs"):
			testutil.RespondJSON(w, http.StatusOK, diffsJSON)

		// GET .../raw_diffs → raw diff
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/raw_diffs"):
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(rawDiffBody))

		// GET .../versions/{id} → single version
		case r.Method == http.MethodGet && strings.Contains(path, "/versions/"):
			testutil.RespondJSON(w, http.StatusOK, diffVersionGetResponse)

		// GET .../versions → list versions
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/versions"):
			testutil.RespondJSON(w, http.StatusOK, versionsJSON)

		default:
			http.NotFound(w, r)
		}
	}))

	return ActionSpecs(client)
}

// ---------------------------------------------------------------------------
// Generated files (issue 1713)
// ---------------------------------------------------------------------------.

// generatedChangesAnswer is a page of the diffs route holding a code file and
// a lock file GitLab marks generated, in the order GitLab sends them.
const generatedChangesAnswer = `[
  {"old_path":"main.go","new_path":"main.go","diff":"@@ -1 +1 @@\n-old\n+new","new_file":false,"renamed_file":false,"deleted_file":false,"generated_file":false,"a_mode":"100644","b_mode":"100644"},
  {"old_path":"package-lock.json","new_path":"package-lock.json","diff":"@@ -1,2 +1,3 @@\n-\"a\": 1\n+\"a\": 2\n+\"b\": 3\n \"c\": 4","new_file":false,"renamed_file":false,"deleted_file":false,"generated_file":true,"a_mode":"100644","b_mode":"100644"}
]`

// TestMRChangesGet_GeneratedFile_PatchListedOutOfTheTextUnlessAsked drives
// mr_review.changes_get with and without include_generated over a page whose
// lock file GitLab marks generated. Without the input the Markdown marks the
// file generated, lists it with its line counts and leaves its patch out, while
// the structured changes keep its diff whole; with it the patch is fenced like
// any other. The input reaches no request either way.
func TestMRChangesGet_GeneratedFile_PatchListedOutOfTheTextUnlessAsked(t *testing.T) {
	for _, include := range []bool{false, true} {
		t.Run(fmt.Sprintf("include_generated=%v", include), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Has("include_generated") {
					t.Errorf("include_generated reached GitLab: %s", r.URL.RawQuery)
				}
				testutil.RespondJSON(w, http.StatusOK, generatedChangesAnswer)
			}))
			out, err := Get(context.Background(), client, GetInput{ProjectID: "42", MRIID: 3, IncludeGenerated: include})
			if err != nil {
				t.Fatalf("Get() unexpected error: %v", err)
			}
			assertGeneratedStructured(t, out, include)
			assertGeneratedMarkdown(t, FormatOutputMarkdown(out), include)
		})
	}
}

// generatedLockPatch is the lock file's patch in generatedChangesAnswer: it
// adds two lines and removes one.
const generatedLockPatch = "@@ -1,2 +1,3 @@\n-\"a\": 1\n+\"a\": 2\n+\"b\": 3\n \"c\": 4"

// assertGeneratedStructured checks that the structured changes keep the lock
// file generated with its whole diff, and carry no trace of the caller's
// include_generated, which only the Markdown reads.
func assertGeneratedStructured(t *testing.T, out Output, include bool) {
	t.Helper()
	if len(out.Changes) != 2 || !out.Changes[1].GeneratedFile || out.Changes[1].Diff != generatedLockPatch {
		t.Fatalf("structured changes = %+v, want the lock file generated with its whole diff", out.Changes)
	}
	if out.IncludeGenerated != include {
		t.Errorf("IncludeGenerated = %v, want %v", out.IncludeGenerated, include)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("json.Marshal() unexpected error: %v", err)
	}
	if strings.Contains(string(raw), "include_generated") || strings.Contains(string(raw), "IncludeGenerated") {
		t.Errorf("structured output carries the caller's input: %s", raw)
	}
}

// assertGeneratedMarkdown checks the Markdown of generatedChangesAnswer: the
// lock file marked generated and the code file's patch fenced either way, and
// then either the lock file's patch fenced (include) or the generated table
// with its line counts and the note in its place.
func assertGeneratedMarkdown(t *testing.T, md string, include bool) {
	t.Helper()
	if !strings.Contains(md, "| package-lock.json | modified (generated) |\n") {
		t.Errorf("file table does not mark the lock file generated:\n%s", md)
	}
	if !strings.Contains(md, "### main.go\n\n```diff\n@@ -1 +1 @@\n-old\n+new\n```\n") {
		t.Errorf("the code file's patch is not fenced:\n%s", md)
	}
	fenced := strings.Contains(md, "### package-lock.json\n\n```diff\n"+generatedLockPatch+"\n```\n")
	if fenced != include {
		t.Errorf("lock file patch fenced = %v, want %v:\n%s", fenced, include, md)
	}
	listed := strings.Contains(md, "### Generated Files (patches not shown)\n\n"+
		"| File | Added | Removed |\n| --- | --- | --- |\n"+
		"| package-lock.json | 2 | 1 |\n\n"+
		"GitLab marks these files generated, so their patches are left out here. Pass include_generated=true to show them.\n")
	if listed == include {
		t.Errorf("generated table and note present = %v, want %v:\n%s", listed, !include, md)
	}
}

// TestFormatOutputMarkdown_GeneratedPatch_SpendsNoBudget pins that a generated
// patch left out of the text takes none of the diff budget: one as large as
// the whole budget, sent first, still leaves room for the code file after it,
// and the budget note counts nothing it did not leave out.
func TestFormatOutputMarkdown_GeneratedPatch_SpendsNoBudget(t *testing.T) {
	full := strings.Repeat("+x\n", diffBudgetBytes/3)
	got := FormatOutputMarkdown(Output{
		MRIID: 8,
		Changes: []FileDiffOutput{
			{NewPath: "pnpm-lock.yaml", OldPath: "pnpm-lock.yaml", Diff: full, GeneratedFile: true},
			{NewPath: "next.go", OldPath: "next.go", Diff: "+one more line"},
		},
	})
	if !strings.Contains(got, "### next.go\n\n```diff\n+one more line\n```\n") {
		t.Errorf("the code file's patch was not shown:\n%s", got)
	}
	if strings.Contains(got, "patches are not shown here") {
		t.Errorf("the budget note counted the generated patch:\n%s", got)
	}
	if !strings.Contains(got, "| pnpm-lock.yaml | "+strconv.Itoa(diffBudgetBytes/3)+" | 0 |\n") {
		t.Errorf("the generated file is not listed with its line counts:\n%s", got)
	}
}

// TestFormatOutputMarkdown_BudgetNote_CountsOnlyThePatchesItWeighed pins the
// budget note's denominator: a generated patch left out is listed in its own
// table and never weighed against the budget, so with one generated file and
// two code files, one of which does not fit, the note says one of two patches
// is not shown rather than one of three.
func TestFormatOutputMarkdown_BudgetNote_CountsOnlyThePatchesItWeighed(t *testing.T) {
	got := FormatOutputMarkdown(Output{
		MRIID: 10,
		Changes: []FileDiffOutput{
			{NewPath: "pnpm-lock.yaml", OldPath: "pnpm-lock.yaml", Diff: "+lock\n", GeneratedFile: true},
			{NewPath: "small.go", OldPath: "small.go", Diff: "+fits\n"},
			{NewPath: "huge.go", OldPath: "huge.go", Diff: strings.Repeat("+", diffBudgetBytes)},
		},
	})
	if !strings.Contains(got, "1 of 2 patches are not shown here") {
		t.Errorf("the budget note does not count only the patches it weighed:\n%s", got)
	}
}

// TestFormatOutputMarkdown_GeneratedFileWithoutPatch_OnlyMarkedInTheTable
// pins that a generated file GitLab sent no patch for, collapsed or too large,
// is marked in the file table and listed nowhere else: there is no patch to
// leave out, so no note says one was.
func TestFormatOutputMarkdown_GeneratedFileWithoutPatch_OnlyMarkedInTheTable(t *testing.T) {
	got := FormatOutputMarkdown(Output{
		MRIID: 9,
		Changes: []FileDiffOutput{
			{NewPath: "dist/app.min.js", OldPath: "/dev/null", NewFile: true, GeneratedFile: true, Collapsed: true},
		},
		TruncatedFiles: []string{"dist/app.min.js"},
	})
	if !strings.Contains(got, "| dist/app.min.js | added (generated) |\n") {
		t.Errorf("file table does not mark the file generated:\n%s", got)
	}
	if strings.Contains(got, "Generated Files") || strings.Contains(got, "include_generated") {
		t.Errorf("a file with no patch was listed as one left out:\n%s", got)
	}
}

// TestChangeStatus_Generated_FollowsEveryChangeKind covers the "(generated)"
// suffix after each change kind, a rename's old path included.
func TestChangeStatus_Generated_FollowsEveryChangeKind(t *testing.T) {
	cases := []struct {
		name string
		in   FileDiffOutput
		want string
	}{
		{"modified", FileDiffOutput{GeneratedFile: true}, "modified (generated)"},
		{"added", FileDiffOutput{NewFile: true, GeneratedFile: true}, "added (generated)"},
		{"deleted", FileDiffOutput{DeletedFile: true, GeneratedFile: true}, "deleted (generated)"},
		{"renamed", FileDiffOutput{RenamedFile: true, OldPath: "old.lock", GeneratedFile: true}, "renamed from old.lock (generated)"},
		{"not generated", FileDiffOutput{}, "modified"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := changeStatus(tc.in); got != tc.want {
				t.Errorf("changeStatus() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestGetDiffVersion_GeneratedFile_ReadFromTheCaptureAndMarkedInTheTable drives
// mr_review.diff_version_get over a version whose diffs carry generated_file,
// collapsed and too_large, which client-go's Diff does not model. Each flag
// lands on its own file in order, and the file table marks the generated one.
func TestGetDiffVersion_GeneratedFile_ReadFromTheCaptureAndMarkedInTheTable(t *testing.T) {
	const answer = `{"id":4,"head_commit_sha":"abc","diffs":[
	  {"diff":"@@ -1 +1 @@\n-a\n+b","new_path":"main.go","old_path":"main.go","generated_file":false,"collapsed":false,"too_large":false},
	  {"diff":"","new_path":"yarn.lock","old_path":"yarn.lock","generated_file":true,"collapsed":true,"too_large":false},
	  {"diff":"","new_path":"big.bin","old_path":"big.bin","generated_file":false,"collapsed":false,"too_large":true}
	]}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, answer)
	}))
	out, err := GetDiffVersion(context.Background(), client, DiffVersionGetInput{ProjectID: "42", MRIID: 1, VersionID: 4})
	if err != nil {
		t.Fatalf("GetDiffVersion() unexpected error: %v", err)
	}
	want := []struct{ generated, collapsed, tooLarge bool }{{false, false, false}, {true, true, false}, {false, false, true}}
	if len(out.Diffs) != len(want) {
		t.Fatalf("len(Diffs) = %d, want %d", len(out.Diffs), len(want))
	}
	for i, w := range want {
		t.Run(out.Diffs[i].NewPath, func(t *testing.T) {
			d := out.Diffs[i]
			if d.GeneratedFile != w.generated || d.Collapsed != w.collapsed || d.TooLarge != w.tooLarge {
				t.Errorf("flags = generated %v collapsed %v too_large %v, want %+v", d.GeneratedFile, d.Collapsed, d.TooLarge, w)
			}
		})
	}
	md := FormatDiffVersionGetMarkdown(out)
	if !strings.Contains(md, "| yarn.lock | modified (generated) |\n") || !strings.Contains(md, "| main.go | modified |\n") {
		t.Errorf("file table does not mark only the generated file:\n%s", md)
	}
}

// TestDiffVersionToOutput_FlagsThatCannotBePaired_LandOnNoFile pins that
// flags are never shifted onto another file: an extra holding a different
// number of diffs than the version is not paired at all, so the generated
// flag it carries first lands on neither diff. The single-version reader
// refuses such an answer before it gets here, which
// TestCapturedDiffs_AnAnswerTheFlagsCannotBePairedWith_IsAnError holds.
func TestDiffVersionToOutput_FlagsThatCannotBePaired_LandOnNoFile(t *testing.T) {
	v := &gl.MergeRequestDiffVersion{ID: 1, Diffs: []*gl.Diff{{NewPath: "main.go"}, {NewPath: "yarn.lock"}}}
	out := diffVersionToOutput(v, toolutil.MergeRequestDiffExtra{Diffs: []toolutil.DiffExtra{{GeneratedFile: true, Collapsed: true, TooLarge: true}}})
	for i, d := range out.Diffs {
		if d.GeneratedFile || d.Collapsed || d.TooLarge {
			t.Errorf("Diffs[%d] = %+v, want every flag false", i, d)
		}
	}
}
