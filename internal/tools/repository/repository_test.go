// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// repository_test.go contains unit tests for GitLab repository operations
// (tree listing and branch/tag comparison). Tests use httptest to mock the
// GitLab API and verify both success and error paths.
package repository

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/commits"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// errExpAPIFailure identifies the err exp API failure constant used by this package.
	errExpAPIFailure = "expected error for API failure, got nil"
	// errExpEmptyProjectID identifies the err exp empty project ID constant used by this package.
	errExpEmptyProjectID = "expected error for empty project_id, got nil"
	// errExpCancelledNil identifies the err exp cancelled nil constant used by this package.
	errExpCancelledNil = "expected error for canceled context, got nil"
	// pathRepoTree identifies the path repo tree constant used by this package.
	pathRepoTree = "/api/v4/projects/42/repository/tree"
	// pathRepoCompare identifies the path repo compare constant used by this package.
	pathRepoCompare = "/api/v4/projects/42/repository/compare"
	// testReadmeName identifies the test readme name constant used by this package.
	testReadmeName = "README.md"
)

// TestRepositoryTree_Success verifies RepositoryTree when success.
func TestRepositoryTree_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathRepoTree {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":"abc1","name":"README.md","type":"blob","path":"README.md","mode":"100644"},
				{"id":"abc2","name":"src","type":"tree","path":"src","mode":"040000"}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Tree(context.Background(), client, TreeInput{
		ProjectID: "42",
	})
	if err != nil {
		t.Fatalf("Tree() unexpected error: %v", err)
	}
	if len(out.Tree) != 2 {
		t.Fatalf("len(Tree) = %d, want 2", len(out.Tree))
	}
	if out.Tree[0].Name != testReadmeName {
		t.Errorf("Tree[0].Name = %q, want %q", out.Tree[0].Name, testReadmeName)
	}
	if out.Tree[0].Type != "blob" {
		t.Errorf("Tree[0].Type = %q, want %q", out.Tree[0].Type, "blob")
	}
	if out.Tree[1].Type != "tree" {
		t.Errorf("Tree[1].Type = %q, want %q", out.Tree[1].Type, "tree")
	}
}

// TestRepositoryTree_WithOptions verifies RepositoryTree when with options.
// assertQueryParams fails the test for each key whose request query value does
// not match the expected value in want.
func assertQueryParams(t *testing.T, q url.Values, want map[string]string) {
	t.Helper()
	for key, exp := range want {
		if got := q.Get(key); got != exp {
			t.Errorf("expected %s=%s, got %q", key, exp, got)
		}
	}
}

// TestRepositoryTree_WithOptions verifies that Tree forwards every optional
// parameter (path, ref, recursive, order_by, sort, and keyset pagination with a
// page token) as the expected query string and returns the decoded tree entries.
func TestRepositoryTree_WithOptions(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathRepoTree {
			assertQueryParams(t, r.URL.Query(), map[string]string{
				"path":       "src",
				"ref":        "develop",
				"recursive":  "true",
				"pagination": "keyset",
				"page_token": "cursor-1",
			})
			testutil.RespondJSON(w, http.StatusOK, `[{"id":"abc3","name":"main.go","type":"blob","path":"src/main.go","mode":"100644"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Tree(context.Background(), client, TreeInput{
		ProjectID:  "42",
		Path:       "src",
		Ref:        "develop",
		Recursive:  true,
		Pagination: "keyset", PageToken: "cursor-1",
	})
	if err != nil {
		t.Fatalf("Tree() unexpected error: %v", err)
	}
	if len(out.Tree) != 1 {
		t.Fatalf("len(Tree) = %d, want 1", len(out.Tree))
	}
	if out.Tree[0].Path != "src/main.go" {
		t.Errorf("Tree[0].Path = %q, want %q", out.Tree[0].Path, "src/main.go")
	}
}

// TestRepositoryTree_OffsetPagination_IsSentAsLegacy verifies that offset, the
// name this server gave the default method before it published the route's
// values, reaches GitLab as legacy, since GitLab answers offset with 400.
func TestRepositoryTree_OffsetPagination_IsSentAsLegacy(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertQueryParams(t, r.URL.Query(), map[string]string{"pagination": "legacy"})
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	if _, err := Tree(t.Context(), client, TreeInput{ProjectID: "42", Pagination: "offset"}); err != nil {
		t.Fatalf("Tree() unexpected error: %v", err)
	}
}

// TestRepositoryTree_EmptyProjectID verifies RepositoryTree when empty project ID.
func TestRepositoryTree_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	_, err := Tree(context.Background(), client, TreeInput{})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// TestRepositoryTree_APIError verifies RepositoryTree when API error.
func TestRepositoryTree_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Project Not Found"}`)
	}))

	_, err := Tree(context.Background(), client, TreeInput{
		ProjectID: "999",
	})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// TestRepositoryCompare_TheFlagsClientGoDrops_AreReadOffTheAnswer verifies
// the three flags Entities::Diff sends on each file of a comparison that
// client-go's Diff does not model, each on a diff of its own, and that a
// comparison whose flags cannot be read is an error rather than diffs claiming
// GitLab sent their whole text.
func TestRepositoryCompare_TheFlagsClientGoDrops_AreReadOffTheAnswer(t *testing.T) {
	diffs := `[{"new_path":"a.go","collapsed":true},{"new_path":"b.go","too_large":true},{"new_path":"c.pb.go","generated_file":true}]`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"commits":[],"diffs":`+diffs+`}`)
	}))

	out, err := Compare(t.Context(), client, CompareInput{ProjectID: "42", From: "main", To: "develop"})
	if err != nil {
		t.Fatalf("Compare() unexpected error: %v", err)
	}
	want := []DiffOutput{
		{NewPath: "a.go", Collapsed: true},
		{NewPath: "b.go", TooLarge: true},
		{NewPath: "c.pb.go", GeneratedFile: true},
	}
	if !slices.Equal(out.Diffs, want) {
		t.Errorf("Diffs = %+v, want %+v", out.Diffs, want)
	}

	diffs = `[{"new_path":"a.go","too_large":"yes"}]`
	if _, err = Compare(t.Context(), client, CompareInput{ProjectID: "42", From: "main", To: "develop"}); err == nil {
		t.Error("Compare() = nil error on flags that do not decode, want one")
	}
}

// TestRepositoryCompare_Success verifies RepositoryCompare when success.
func TestRepositoryCompare_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathRepoCompare {
			testutil.RespondJSON(w, http.StatusOK, `{
				"commit":{"id":"abc123","short_id":"abc123d","title":"feat: add file"},
				"commits":[
					{"id":"abc123","short_id":"abc123d","title":"feat: add file","author_name":"Test","committed_date":"2026-03-01T10:00:00Z","web_url":"https://gitlab.example.com/-/commit/abc123"}
				],
				"diffs":[
					{"old_path":"README.md","new_path":"README.md","diff":"@@ -1 +1,2 @@\n+hello","new_file":false,"renamed_file":false,"deleted_file":false}
				],
				"compare_timeout":false,
				"compare_same_ref":false,
				"web_url":"https://gitlab.example.com/-/compare/main...develop"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Compare(context.Background(), client, CompareInput{
		ProjectID: "42",
		From:      "main",
		To:        "develop",
	})
	if err != nil {
		t.Fatalf("Compare() unexpected error: %v", err)
	}
	if out.Commit == nil {
		t.Fatal("Compare() base Commit is nil, want populated")
	}
	if out.Commit.ID != "abc123" {
		t.Errorf("Commit.ID = %q, want %q", out.Commit.ID, "abc123")
	}
	if len(out.Commits) != 1 {
		t.Fatalf("len(Commits) = %d, want 1", len(out.Commits))
	}
	if out.Commits[0].Title != "feat: add file" {
		t.Errorf("Commits[0].Title = %q, want %q", out.Commits[0].Title, "feat: add file")
	}
	if len(out.Diffs) != 1 {
		t.Fatalf("len(Diffs) = %d, want 1", len(out.Diffs))
	}
	if out.Diffs[0].NewPath != testReadmeName {
		t.Errorf("Diffs[0].NewPath = %q, want %q", out.Diffs[0].NewPath, testReadmeName)
	}
	if out.WebURL == "" {
		t.Error("WebURL is empty")
	}
}

// TestRepositoryCompare_FromProjectID verifies Compare sets from_project_id
// when a non-zero FromProjectID is supplied and the API returns a valid result.
func TestRepositoryCompare_FromProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathRepoCompare {
			q := r.URL.Query()
			if q.Get("from_project_id") != "99" {
				t.Errorf("expected from_project_id=99, got %q", q.Get("from_project_id"))
			}
			testutil.RespondJSON(w, http.StatusOK, `{
				"commits":[],
				"diffs":[],
				"compare_timeout":false,
				"compare_same_ref":false,
				"web_url":"https://gitlab.example.com/-/compare/main...develop"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Compare(context.Background(), client, CompareInput{
		ProjectID:     "42",
		From:          "main",
		To:            "develop",
		FromProjectID: 99,
	})
	if err != nil {
		t.Fatalf("Compare(FromProjectID=99) unexpected error: %v", err)
	}
	if out.WebURL == "" {
		t.Error("WebURL is empty")
	}
}

// TestRepositoryCompare_FromProjectIDZero verifies Compare omits from_project_id
// when FromProjectID is zero (default/unset).
func TestRepositoryCompare_FromProjectIDZero(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathRepoCompare {
			if got := r.URL.Query().Get("from_project_id"); got != "" {
				t.Errorf("from_project_id should be absent, got %q", got)
			}
			testutil.RespondJSON(w, http.StatusOK, `{
				"commits":[],"diffs":[],"compare_timeout":false,"compare_same_ref":false,
				"web_url":"https://gitlab.example.com/-/compare/main...develop"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Compare(context.Background(), client, CompareInput{
		ProjectID: "42",
		From:      "main",
		To:        "develop",
	})
	if err != nil {
		t.Fatalf("Compare(FromProjectID=0) unexpected error: %v", err)
	}
}

// TestRepositoryCompare_EmptyProjectID verifies RepositoryCompare when empty project ID.
func TestRepositoryCompare_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := Compare(context.Background(), client, CompareInput{
		From: "main",
		To:   "develop",
	})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// TestRepositoryCompare_APIError verifies RepositoryCompare when API error.
func TestRepositoryCompare_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Project Not Found"}`)
	}))

	_, err := Compare(context.Background(), client, CompareInput{
		ProjectID: "999",
		From:      "main",
		To:        "develop",
	})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// TestRepositoryTree_CancelledContext verifies RepositoryTree when cancelled context.
func TestRepositoryTree_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := Tree(ctx, client, TreeInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestRepositoryCompare_CancelledContext verifies RepositoryCompare when cancelled context.
func TestRepositoryCompare_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := Compare(ctx, client, CompareInput{
		ProjectID: "42",
		From:      "main",
		To:        "develop",
	})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// ---------------------------------------------------------------------------
// Contributors
// ---------------------------------------------------------------------------.

// TestRepositoryContributors_Success verifies RepositoryContributors when success.
func TestRepositoryContributors_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/contributors" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"name":"Alice","email":"alice@example.com","commits":10,"additions":500,"deletions":100},
				{"name":"Bob","email":"bob@example.com","commits":5,"additions":200,"deletions":50}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Contributors(context.Background(), client, ContributorsInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf("Contributors() unexpected error: %v", err)
	}
	if len(out.Contributors) != 2 {
		t.Fatalf("len(Contributors) = %d, want 2", len(out.Contributors))
	}
	if out.Contributors[0].Name != "Alice" {
		t.Errorf("Contributors[0].Name = %q, want %q", out.Contributors[0].Name, "Alice")
	}
	if out.Contributors[0].Commits != 10 {
		t.Errorf("Contributors[0].Commits = %d, want 10", out.Contributors[0].Commits)
	}
}

// TestRepositoryContributors_EmptyProjectID verifies RepositoryContributors when empty project ID.
func TestRepositoryContributors_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	_, err := Contributors(context.Background(), client, ContributorsInput{})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// ---------------------------------------------------------------------------
// MergeBase
// ---------------------------------------------------------------------------.

// TestRepositoryMergeBase_Success verifies RepositoryMergeBase when success.
func TestRepositoryMergeBase_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/merge_base" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":"abc123def456","short_id":"abc123d","title":"Initial commit",
				"author_name":"Test","committed_date":"2026-01-01T00:00:00Z",
				"web_url":"https://gitlab.example.com/-/commit/abc123def456"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := MergeBase(context.Background(), client, MergeBaseInput{
		ProjectID: "42",
		Refs:      []string{"main", "develop"},
	})
	if err != nil {
		t.Fatalf("MergeBase() unexpected error: %v", err)
	}
	if out.ID != "abc123def456" {
		t.Errorf("MergeBase ID = %q, want %q", out.ID, "abc123def456")
	}
	if out.Title != "Initial commit" {
		t.Errorf("MergeBase Title = %q, want %q", out.Title, "Initial commit")
	}
}

// TestRepositoryMergeBase_EmptyProjectID verifies RepositoryMergeBase when empty project ID.
func TestRepositoryMergeBase_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := MergeBase(context.Background(), client, MergeBaseInput{Refs: []string{"main", "develop"}})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// TestRepositoryMerge_BaseTooFewRefs verifies RepositoryMerge when base too few refs.
func TestRepositoryMerge_BaseTooFewRefs(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := MergeBase(context.Background(), client, MergeBaseInput{ProjectID: "42", Refs: []string{"main"}})
	if err == nil {
		t.Fatal("expected error for < 2 refs, got nil")
	}
}

// ---------------------------------------------------------------------------
// Blob
// ---------------------------------------------------------------------------.

// TestRepositoryBlob_Success verifies RepositoryBlob when success.
func TestRepositoryBlob_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/blobs/abc123" {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("hello world"))
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Blob(context.Background(), client, BlobInput{ProjectID: "42", SHA: "abc123"})
	if err != nil {
		t.Fatalf("Blob() unexpected error: %v", err)
	}
	if out.SHA != "abc123" {
		t.Errorf("Blob SHA = %q, want %q", out.SHA, "abc123")
	}
	if out.Size != 11 {
		t.Errorf("Blob Size = %d, want 11", out.Size)
	}
	if out.Content == "" {
		t.Error("Blob Content is empty")
	}
}

// TestRepositoryBlob_EmptyProjectID verifies RepositoryBlob when empty project ID.
func TestRepositoryBlob_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := Blob(context.Background(), client, BlobInput{SHA: "abc123"})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// ---------------------------------------------------------------------------
// RawBlobContent
// ---------------------------------------------------------------------------.

// TestRepositoryRawBlobContent_Success verifies RepositoryRawBlobContent when success.
func TestRepositoryRawBlobContent_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/blobs/abc123/raw" {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("raw content here"))
			return
		}
		http.NotFound(w, r)
	}))

	out, err := RawBlobContent(context.Background(), client, BlobInput{ProjectID: "42", SHA: "abc123"})
	if err != nil {
		t.Fatalf("RawBlobContent() unexpected error: %v", err)
	}
	if out.SHA != "abc123" {
		t.Errorf("RawBlob SHA = %q, want %q", out.SHA, "abc123")
	}
	if out.Content != "raw content here" {
		t.Errorf("RawBlob Content = %q, want %q", out.Content, "raw content here")
	}
	if out.Size != 16 {
		t.Errorf("RawBlob Size = %d, want 16", out.Size)
	}
}

// TestRepositoryRawBlobContent_EmptyProjectID verifies RepositoryRawBlobContent when empty project ID.
func TestRepositoryRawBlobContent_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := RawBlobContent(context.Background(), client, BlobInput{SHA: "abc123"})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// ---------------------------------------------------------------------------
// Archive
// ---------------------------------------------------------------------------.

// TestRepositoryArchive_Success verifies RepositoryArchive when success.
func TestRepositoryArchive_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	out, err := Archive(context.Background(), client, ArchiveInput{ProjectID: "42", SHA: "main", Format: "zip"})
	if err != nil {
		t.Fatalf("Archive() unexpected error: %v", err)
	}
	if out.Format != "zip" {
		t.Errorf("Archive Format = %q, want %q", out.Format, "zip")
	}
	if out.URL == "" {
		t.Error("Archive URL is empty")
	}
	if out.SHA != "main" {
		t.Errorf("Archive SHA = %q, want %q", out.SHA, "main")
	}
}

// TestRepositoryArchive_DefaultFormat pins the whole address of the plainest
// request: no format asked for means tar.gz, and neither a ref nor a
// subdirectory means no query string at all, not an empty one. A bare "?" is
// what an unguarded join leaves behind, and the address is handed to a caller
// to fetch rather than used here, so nothing downstream would report it.
func TestRepositoryArchive_DefaultFormat(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	out, err := Archive(context.Background(), client, ArchiveInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf("Archive() unexpected error: %v", err)
	}
	if out.Format != "tar.gz" {
		t.Errorf("Archive Format = %q, want %q", out.Format, "tar.gz")
	}
	want := client.GL().BaseURL().String() + "projects/42/repository/archive.tar.gz"
	if out.URL != want {
		t.Errorf("Archive URL = %q, want %q", out.URL, want)
	}
}

// TestRepositoryArchive_EscapesPathAndQuery pins that the address this action
// hands back is built by escaping every caller-supplied part: a full project
// path carries the separators that would end the segment early, and a ref or a
// subdirectory may carry any of "?", "#", "&" or a space, each of which built a
// different address than the one asked for.
func TestRepositoryArchive_EscapesPathAndQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	out, err := Archive(context.Background(), client, ArchiveInput{
		ProjectID: "group/sub/project",
		SHA:       "feature/a b?c",
		Format:    "zip",
		Path:      "dir/a&b",
	})
	if err != nil {
		t.Fatalf("Archive() unexpected error: %v", err)
	}

	base := client.GL().BaseURL().String()
	want := base + "projects/group%2Fsub%2Fproject/repository/archive.zip?path=dir%2Fa%26b&sha=feature%2Fa+b%3Fc"
	if out.URL != want {
		t.Errorf("Archive URL = %q, want %q", out.URL, want)
	}
}

// TestRepositoryArchive_EmptyProjectID verifies RepositoryArchive when empty project ID.
func TestRepositoryArchive_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := Archive(context.Background(), client, ArchiveInput{})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// ---------------------------------------------------------------------------
// AddChangelog
// ---------------------------------------------------------------------------.

// TestRepositoryAddChangelog_Success verifies RepositoryAddChangelog when success.
func TestRepositoryAddChangelog_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/repository/changelog" {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := AddChangelog(context.Background(), client, AddChangelogInput{
		ProjectID: "42",
		Version:   "1.0.0",
	})
	if err != nil {
		t.Fatalf("AddChangelog() unexpected error: %v", err)
	}
	if !out.Success {
		t.Error("AddChangelog Success = false, want true")
	}
	if out.Version != "1.0.0" {
		t.Errorf("AddChangelog Version = %q, want %q", out.Version, "1.0.0")
	}
}

// TestRepository_RefsClientGoLacks_AreSentOnlyWhenGiven verifies the ref the
// contributors are counted at and the ref the changelog config is read from
// reach GitLab where each verb carries them, and that a call naming none sends
// neither.
func TestRepository_RefsClientGoLacks_AreSentOnlyWhenGiven(t *testing.T) {
	for _, ref := range []string{"release/2", ""} {
		t.Run("ref="+ref, func(t *testing.T) {
			assertRef := func(got string, sent bool) {
				t.Helper()
				if got != ref || sent != (ref != "") {
					t.Errorf("ref = %q (sent %v), want %q", got, sent, ref)
				}
			}
			client, queries := testutil.RecordQueries(t, `[]`)
			if _, err := Contributors(t.Context(), client, ContributorsInput{ProjectID: "42", Ref: ref}); err != nil {
				t.Fatalf("Contributors() error: %v", err)
			}
			assertRef(queries.Param("ref"))

			client, queries = testutil.RecordQueries(t, `{"notes":"n"}`)
			if _, err := GenerateChangelogData(t.Context(), client, GenerateChangelogInput{ProjectID: "42", Version: "1.0.0", ConfigFileRef: ref}); err != nil {
				t.Fatalf("GenerateChangelogData() error: %v", err)
			}
			assertRef(queries.Param("config_file_ref"))

			client, writes := testutil.RecordWrites(t, `{}`, `{}`)
			if _, err := AddChangelog(t.Context(), client, AddChangelogInput{ProjectID: "42", Version: "1.0.0", ConfigFileRef: ref}); err != nil {
				t.Fatalf("AddChangelog() error: %v", err)
			}
			got, sent := writes.Member("config_file_ref")
			assertRef(strings.Trim(got, `"`), sent)
		})
	}
}

// TestRepositoryAddChangelog_EmptyProjectIDverifies RepositoryAddChangelog when empty project ID.
func TestRepositoryAddChangelog_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := AddChangelog(context.Background(), client, AddChangelogInput{Version: "1.0.0"})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// TestRepositoryAddChangelog_EmptyVersion verifies RepositoryAddChangelog when empty version.
func TestRepositoryAddChangelog_EmptyVersion(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := AddChangelog(context.Background(), client, AddChangelogInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error for empty version, got nil")
	}
}

// ---------------------------------------------------------------------------
// GenerateChangelogData
// ---------------------------------------------------------------------------.

// TestRepositoryGenerateChangelogData_Success verifies RepositoryGenerateChangelogData when success.
func TestRepositoryGenerateChangelogData_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/changelog" {
			testutil.RespondJSON(w, http.StatusOK, `{"notes":"## 1.0.0\n\n- feat: initial release\n"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GenerateChangelogData(context.Background(), client, GenerateChangelogInput{
		ProjectID: "42",
		Version:   "1.0.0",
	})
	if err != nil {
		t.Fatalf("GenerateChangelogData() unexpected error: %v", err)
	}
	if out.Notes == "" {
		t.Error("GenerateChangelogData Notes is empty")
	}
}

// TestRepositoryGenerateChangelogData_EmptyProjectID verifies RepositoryGenerateChangelogData when empty project ID.
func TestRepositoryGenerateChangelogData_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := GenerateChangelogData(context.Background(), client, GenerateChangelogInput{Version: "1.0.0"})
	if err == nil {
		t.Fatal(errExpEmptyProjectID)
	}
}

// TestRepositoryGenerateChangelogData_EmptyVersion verifies RepositoryGenerateChangelogData when empty version.
func TestRepositoryGenerateChangelogData_EmptyVersion(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := GenerateChangelogData(context.Background(), client, GenerateChangelogInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error for empty version, got nil")
	}
}

// ---------------------------------------------------------------------------
// Canceled Context Tests
// ---------------------------------------------------------------------------.

// TestRepositoryContributors_CancelledContext verifies RepositoryContributors when cancelled context.
func TestRepositoryContributors_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Contributors(ctx, client, ContributorsInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestRepositoryMergeBase_CancelledContext verifies RepositoryMergeBase when cancelled context.
func TestRepositoryMergeBase_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := MergeBase(ctx, client, MergeBaseInput{ProjectID: "42", Refs: []string{"main", "dev"}})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestRepositoryBlob_CancelledContext verifies RepositoryBlob when cancelled context.
func TestRepositoryBlob_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Blob(ctx, client, BlobInput{ProjectID: "42", SHA: "abc"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestRepositoryRawBlobContent_CancelledContext verifies RepositoryRawBlobContent when cancelled context.
func TestRepositoryRawBlobContent_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := RawBlobContent(ctx, client, BlobInput{ProjectID: "42", SHA: "abc"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestRepositoryArchive_CancelledContext verifies RepositoryArchive when cancelled context.
func TestRepositoryArchive_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Archive(ctx, client, ArchiveInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestRepositoryAddChangelog_CancelledContext verifies RepositoryAddChangelog when cancelled context.
func TestRepositoryAddChangelog_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := AddChangelog(ctx, client, AddChangelogInput{ProjectID: "42", Version: "1.0.0"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestRepositoryGenerateChangelogData_CancelledContext verifies RepositoryGenerateChangelogData when cancelled context.
func TestRepositoryGenerateChangelogData_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"notes":""}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := GenerateChangelogData(ctx, client, GenerateChangelogInput{ProjectID: "42", Version: "1.0.0"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// ---------------------------------------------------------------------------
// API Error Tests
// ---------------------------------------------------------------------------.

// TestRepositoryContributors_APIError verifies RepositoryContributors when API error.
func TestRepositoryContributors_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))
	_, err := Contributors(context.Background(), client, ContributorsInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// TestRepositoryMergeBase_APIError verifies RepositoryMergeBase when API error.
func TestRepositoryMergeBase_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	_, err := MergeBase(context.Background(), client, MergeBaseInput{ProjectID: "42", Refs: []string{"main", "dev"}})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// TestRepositoryBlob_APIError verifies RepositoryBlob when API error.
func TestRepositoryBlob_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Blob Not Found"}`)
	}))
	_, err := Blob(context.Background(), client, BlobInput{ProjectID: "42", SHA: "bad"})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// TestRepositoryRawBlobContent_APIError verifies RepositoryRawBlobContent when API error.
func TestRepositoryRawBlobContent_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Blob Not Found"}`)
	}))
	_, err := RawBlobContent(context.Background(), client, BlobInput{ProjectID: "42", SHA: "bad"})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// TestRepositoryAddChangelog_APIError verifies RepositoryAddChangelog when API error.
func TestRepositoryAddChangelog_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnprocessableEntity, `{"message":"422 Unprocessable"}`)
	}))
	_, err := AddChangelog(context.Background(), client, AddChangelogInput{ProjectID: "42", Version: "1.0.0"})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// TestRepositoryGenerateChangelogData_APIError verifies RepositoryGenerateChangelogData when API error.
func TestRepositoryGenerateChangelogData_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnprocessableEntity, `{"message":"422 Unprocessable"}`)
	}))
	_, err := GenerateChangelogData(context.Background(), client, GenerateChangelogInput{ProjectID: "42", Version: "1.0.0"})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// ---------------------------------------------------------------------------
// Handler Edge Cases (optional fields, query parameters)
// ---------------------------------------------------------------------------.

// TestRepositoryCompare_WithOptions verifies RepositoryCompare when with options.
func TestRepositoryCompare_WithOptions(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathRepoCompare {
			q := r.URL.Query()
			if q.Get("straight") != "true" {
				t.Errorf("expected straight=true, got %q", q.Get("straight"))
			}
			if q.Get("unidiff") != "true" {
				t.Errorf("expected unidiff=true, got %q", q.Get("unidiff"))
			}
			testutil.RespondJSON(w, http.StatusOK, `{
				"commits":[],"diffs":[],
				"compare_timeout":false,"compare_same_ref":false,
				"web_url":"https://example.com"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Compare(context.Background(), client, CompareInput{
		ProjectID: "42",
		From:      "main",
		To:        "develop",
		Straight:  true,
		Unidiff:   true,
	})
	if err != nil {
		t.Fatalf("Compare() unexpected error: %v", err)
	}
	if out.WebURL != "https://example.com" {
		t.Errorf("WebURL = %q, want %q", out.WebURL, "https://example.com")
	}
}

// TestRepositoryContributors_WithOptions verifies RepositoryContributors when with options.
func TestRepositoryContributors_WithOptions(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/repository/contributors" {
			assertQueryParams(t, r.URL.Query(), map[string]string{
				"order_by": "name",
				"sort":     "desc",
			})
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"name":"Z","email":"z@test.com","commits":1,"additions":0,"deletions":0}
			]`, testutil.PaginationHeaders{Page: "2", PerPage: "10", Total: "11", TotalPages: "2"})
			return
		}
		http.NotFound(w, r)
	}))

	input := ContributorsInput{
		ProjectID: "42",
		OrderBy:   "name",
		Sort:      "desc",
		Page:      2, PerPage: 10,
	}

	out, err := Contributors(context.Background(), client, input)
	if err != nil {
		t.Fatalf("Contributors() unexpected error: %v", err)
	}
	if len(out.Contributors) != 1 {
		t.Fatalf("len(Contributors) = %d, want 1", len(out.Contributors))
	}
	if out.Pagination.Page != 2 {
		t.Errorf("Pagination.Page = %d, want 2", out.Pagination.Page)
	}
}

// TestRepositoryAddChangelog_WithOptions pins that every optional field the
// caller supplied reaches GitLab's request body under its own key, with a
// distinct value per field so a key read from a neighbor would show. Each one
// is behind its own `!= ""` guard, and a guard read the wrong way round drops
// the caller's branch, range or commit message while leaving the call
// successful: GitLab then writes the changelog to the default branch over the
// whole history, and the answer this action returns is still `success`.
func TestRepositoryAddChangelog_WithOptions(t *testing.T) {
	var body map[string]any
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/repository/changelog" {
			raw, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				t.Errorf("reading changelog request body: %v", readErr)
				w.WriteHeader(http.StatusOK)
				return
			}
			if decodeErr := json.Unmarshal(raw, &body); decodeErr != nil {
				t.Errorf("changelog request body %q is not JSON: %v", raw, decodeErr)
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := AddChangelog(context.Background(), client, AddChangelogInput{
		ProjectID:  "42",
		Version:    "2.0.0",
		Branch:     "develop",
		ConfigFile: ".changelog.yml",
		Date:       "2026-03-01T10:00:00Z",
		File:       "NOTES.md",
		From:       "v1.0.0",
		To:         "v1.9.9",
		Message:    "Update changelog",
		Trailer:    "Changes",
	})
	if err != nil {
		t.Fatalf("AddChangelog() unexpected error: %v", err)
	}

	want := map[string]string{
		"version":     "2.0.0",
		"branch":      "develop",
		"config_file": ".changelog.yml",
		"date":        "2026-03-01T10:00:00Z",
		"file":        "NOTES.md",
		"from":        "v1.0.0",
		"to":          "v1.9.9",
		"message":     "Update changelog",
		"trailer":     "Changes",
	}
	for key, exp := range want {
		t.Run(key, func(t *testing.T) {
			if got, _ := body[key].(string); got != exp {
				t.Errorf("request body %s = %q, want %q (body %v)", key, got, exp, body)
			}
		})
	}
	if !out.Success {
		t.Error("AddChangelog Success = false, want true")
	}
	if out.Version != "2.0.0" {
		t.Errorf("Version = %q, want %q", out.Version, "2.0.0")
	}
}

// TestRepositoryAddChangelog_WithoutOptions is the other side of those guards:
// with only the two required fields supplied, no optional key is sent at all.
// An empty `branch` or `file` is not the same request as an absent one:
// GitLab reads it as a branch or path named "" rather than as its default.
func TestRepositoryAddChangelog_WithoutOptions(t *testing.T) {
	var body map[string]any
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			t.Errorf("reading changelog request body: %v", readErr)
			w.WriteHeader(http.StatusOK)
			return
		}
		if decodeErr := json.Unmarshal(raw, &body); decodeErr != nil {
			t.Errorf("changelog request body %q is not JSON: %v", raw, decodeErr)
		}
		w.WriteHeader(http.StatusOK)
	}))

	if _, err := AddChangelog(context.Background(), client, AddChangelogInput{
		ProjectID: "42",
		Version:   "2.0.0",
	}); err != nil {
		t.Fatalf("AddChangelog() unexpected error: %v", err)
	}

	for _, key := range []string{"branch", "config_file", "date", "file", "from", "to", "message", "trailer"} {
		t.Run(key, func(t *testing.T) {
			if _, ok := body[key]; ok {
				t.Errorf("request body carries %s = %v, want it absent (body %v)", key, body[key], body)
			}
		})
	}
}

// TestRepositoryGenerateChangelogData_WithOptions pins that every optional
// field reaches the query under its own name, each with a distinct value. The
// range is the whole point of this preview: with `from` or `to` silently
// dropped GitLab renders the notes for a different range, and the caller reads
// a plausible changelog for commits they never asked about.
func TestRepositoryGenerateChangelogData_WithOptions(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/changelog" {
			assertQueryParams(t, r.URL.Query(), map[string]string{
				"version":     "2.0.0",
				"config_file": ".changelog.yml",
				"date":        "2026-03-01T10:00:00Z",
				"from":        "v1.0.0",
				"to":          "v1.9.9",
				"trailer":     "Changes",
			})
			testutil.RespondJSON(w, http.StatusOK, `{"notes":"## 2.0.0\n\n- feat: stuff\n"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GenerateChangelogData(context.Background(), client, GenerateChangelogInput{
		ProjectID:  "42",
		Version:    "2.0.0",
		ConfigFile: ".changelog.yml",
		Date:       "2026-03-01T10:00:00Z",
		From:       "v1.0.0",
		To:         "v1.9.9",
		Trailer:    "Changes",
	})
	if err != nil {
		t.Fatalf("GenerateChangelogData() unexpected error: %v", err)
	}
	if out.Notes == "" {
		t.Error("Notes is empty")
	}
}

// TestRepositoryGenerateChangelogData_WithoutOptions is the other side of those
// guards: with only the required fields supplied, no optional name appears in
// the query, since an empty `from` asks GitLab for a range starting at a ref
// named "" rather than for its own default.
func TestRepositoryGenerateChangelogData_WithoutOptions(t *testing.T) {
	var query url.Values
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		testutil.RespondJSON(w, http.StatusOK, `{"notes":"notes"}`)
	}))

	if _, err := GenerateChangelogData(context.Background(), client, GenerateChangelogInput{
		ProjectID: "42",
		Version:   "2.0.0",
	}); err != nil {
		t.Fatalf("GenerateChangelogData() unexpected error: %v", err)
	}

	for _, key := range []string{"config_file", "date", "from", "to", "trailer"} {
		t.Run(key, func(t *testing.T) {
			if _, ok := query[key]; ok {
				t.Errorf("query carries %s=%q, want it absent", key, query.Get(key))
			}
		})
	}
}

// TestRepositoryArchive_WithPath pins that the subdirectory the caller names
// reaches the address, beside the ref. GitLab archives the subdirectory
// "path" names and the whole repository without it, so while this action
// dropped the input it published, a caller asking for one directory was handed
// the address of the entire repository. That is a wrong answer that downloads,
// so nothing downstream could report it.
func TestRepositoryArchive_WithPath(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	out, err := Archive(context.Background(), client, ArchiveInput{
		ProjectID: "42",
		SHA:       "main",
		Format:    "zip",
		Path:      "src",
	})
	if err != nil {
		t.Fatalf("Archive() unexpected error: %v", err)
	}
	query, err := url.ParseQuery(strings.TrimPrefix(out.URL[strings.Index(out.URL, "?"):], "?"))
	if err != nil {
		t.Fatalf("Archive URL %q has no parseable query: %v", out.URL, err)
	}
	if got := query.Get("path"); got != "src" {
		t.Errorf("archive query path = %q, want %q (URL %q)", got, "src", out.URL)
	}
	if got := query.Get("sha"); got != "main" {
		t.Errorf("archive query sha = %q, want %q (URL %q)", got, "main", out.URL)
	}
	if out.Format != "zip" {
		t.Errorf("Format = %q, want %q", out.Format, "zip")
	}
	// The output echoes the subdirectory back, so a caller learns whether its
	// path was honored without parsing the query string of the address.
	if out.Path != "src" {
		t.Errorf("Path = %q, want %q", out.Path, "src")
	}
}

// TestRepositoryArchive_NoPath pins the other side of that guard: with no
// subdirectory asked for, no "path" is sent, because an empty one would ask
// GitLab for a directory named "" rather than for the whole repository.
func TestRepositoryArchive_NoPath(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	out, err := Archive(context.Background(), client, ArchiveInput{ProjectID: "42", SHA: "main", Format: "zip"})
	if err != nil {
		t.Fatalf("Archive() unexpected error: %v", err)
	}
	if strings.Contains(out.URL, "path=") {
		t.Errorf("archive URL should carry no path, got %q", out.URL)
	}
	if out.Path != "" {
		t.Errorf("Path = %q, want empty", out.Path)
	}
}

// TestRepositoryTree_WithPagination verifies RepositoryTree when with pagination.
func TestRepositoryTree_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathRepoTree {
			q := r.URL.Query()
			if q.Get("page") != "3" {
				t.Errorf("expected page=3, got %q", q.Get("page"))
			}
			if q.Get("per_page") != "5" {
				t.Errorf("expected per_page=5, got %q", q.Get("per_page"))
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":"x","name":"a.go","type":"blob","path":"a.go","mode":"100644"}
			]`, testutil.PaginationHeaders{Page: "3", PerPage: "5", Total: "15", TotalPages: "3"})
			return
		}
		http.NotFound(w, r)
	}))

	input := TreeInput{
		ProjectID: "42",
		Page:      3,
		PerPage:   5,
	}

	out, err := Tree(context.Background(), client, input)
	if err != nil {
		t.Fatalf("Tree() unexpected error: %v", err)
	}
	if len(out.Tree) != 1 {
		t.Fatalf("len(Tree) = %d, want 1", len(out.Tree))
	}
	if out.Pagination.Page != 3 {
		t.Errorf("Pagination.Page = %d, want 3", out.Pagination.Page)
	}
}

// ---------------------------------------------------------------------------
// Format*Markdown Tests
// ---------------------------------------------------------------------------.

// The guidance sections the repository formatters close with, pinned once so
// each whole-output expectation names them rather than restating them.
const (
	treeHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.file_get' to read one file's content\n" +
		"- Use action 'repository.compare' to see differences between branches or commits\n"

	compareHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.commit_get' to view one of these commits\n" +
		"- Use action 'repository.file_get' to read a changed file\n"

	compareAgainHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.compare' to compare two different refs\n"

	contributorsHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.commit_list' to view commits by one contributor\n"

	blobHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.raw_blob' to read the decoded text content\n"

	rawBlobHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.file_get' to view the file with its metadata\n"

	archiveHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.tree' to browse the repository instead of downloading it\n"

	changelogGenerateHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.changelog_generate' to generate the notes for another range\n"

	changelogDataHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.changelog_add' to commit this changelog to the repository\n" +
		"- Use action 'release.create' to create a release with these notes\n"
)

// TestFormatTreeMarkdown pins the whole tree listing. A submodule is a commit
// object pinned inside the tree rather than a file, and it carries a marker of
// its own: marking it as a file told a reader it could be read with file_get.
func TestFormatTreeMarkdown(t *testing.T) {
	got := FormatTreeMarkdown(TreeOutput{
		Tree: []TreeNodeOutput{
			{ID: "a", Name: "README.md", Type: "blob", Path: "README.md", Mode: "100644"},
			{ID: "b", Name: "src", Type: "tree", Path: "src", Mode: "040000"},
			{ID: "c", Name: "core", Type: "commit", Path: "libs/core", Mode: "160000"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 3},
	})

	want := "## Repository Tree (3)\n\n" +
		"| Type | Name | Path |\n" +
		"| --- | --- | --- |\n" +
		"| \U0001F4C4 | README.md | `README.md` |\n" +
		"| \U0001F4C1 | src | `src` |\n" +
		"| \U0001F517 | core | `libs/core` |\n" +
		"\n3 items total\n" +
		treeHints

	if got != want {
		t.Errorf("tree mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatTreeMarkdown_Empty pins the whole response of an empty tree.
func TestFormatTreeMarkdown_Empty(t *testing.T) {
	got := FormatTreeMarkdown(TreeOutput{})

	want := "No files or directories found.\n"

	if got != want {
		t.Errorf("empty tree mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatCompareMarkdown pins the whole comparison: the two counts as rows
// of the card, then the commits and the changed files as the nested
// collections they are.
func TestFormatCompareMarkdown(t *testing.T) {
	got := FormatCompareMarkdown(CompareOutput{
		Commits: []commits.Output{
			{ShortID: "abc1", Title: "feat: init", AuthorName: "Alice"},
		},
		Diffs: []DiffOutput{
			{OldPath: "a.go", NewPath: "a.go"},
		},
		WebURL: "https://gitlab.example.com/-/compare/main...develop",
	})

	want := "## Repository Compare\n\n" +
		"- **Commits**: 1\n" +
		"- **Changed Files**: 1\n" +
		"- **URL**: <https://gitlab.example.com/-/compare/main...develop>\n" +
		"\n### Commits\n\n" +
		"| Short ID | Title | Author |\n" +
		"| --- | --- | --- |\n" +
		"| `abc1` | feat: init | Alice |\n" +
		"\n### Changed Files\n\n" +
		"| Status | Path |\n" +
		"| --- | --- |\n" +
		"| modified | `a.go` |\n" +
		compareHints

	if got != want {
		t.Errorf("compare mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatCompareMarkdown_CommitsWithoutDiffs pins that a comparison whose
// commits touched no file renders the commits and no Changed Files section at
// all. GitLab answers this shape for a merge commit and for a range already
// merged into the target, and every other fixture here carries a diff, so an
// empty table heading with nothing under it would have read as a rendering
// fault rather than as an empty result.
func TestFormatCompareMarkdown_CommitsWithoutDiffs(t *testing.T) {
	got := FormatCompareMarkdown(CompareOutput{
		Commits: []commits.Output{{ShortID: "abc1", Title: "chore: merge", AuthorName: "Alice"}},
		WebURL:  "https://gitlab.example.com/-/compare/main...develop",
	})

	want := "## Repository Compare\n\n" +
		"- **Commits**: 1\n" +
		"- **Changed Files**: 0\n" +
		"- **URL**: <https://gitlab.example.com/-/compare/main...develop>\n" +
		"\n### Commits\n\n" +
		"| Short ID | Title | Author |\n" +
		"| --- | --- | --- |\n" +
		"| `abc1` | chore: merge | Alice |\n" +
		compareHints

	if got != want {
		t.Errorf("compare-without-diffs mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatCompareMarkdown_NewDeletedRenamed pins the three statuses a diff
// carries beside "modified".
func TestFormatCompareMarkdown_NewDeletedRenamed(t *testing.T) {
	got := FormatCompareMarkdown(CompareOutput{
		Diffs: []DiffOutput{
			{NewPath: "new.go", NewFile: true},
			{NewPath: "old.go", DeletedFile: true},
			{NewPath: "moved.go", RenamedFile: true},
		},
	})

	want := "## Repository Compare\n\n" +
		"- **Commits**: 0\n" +
		"- **Changed Files**: 3\n" +
		"\n### Changed Files\n\n" +
		"| Status | Path |\n" +
		"| --- | --- |\n" +
		"| added | `new.go` |\n" +
		"| deleted | `old.go` |\n" +
		"| renamed | `moved.go` |\n" +
		compareHints

	if got != want {
		t.Errorf("compare mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatCompareMarkdown_SameRef pins the whole answer to a comparison of a
// ref with itself.
func TestFormatCompareMarkdown_SameRef(t *testing.T) {
	got := FormatCompareMarkdown(CompareOutput{CompareSameRef: true})

	want := "## Repository Compare: same ref\n\n" +
		"Both references point to the same commit.\n" +
		compareAgainHints

	if got != want {
		t.Errorf("compare mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatCompareMarkdown_Timeout pins the whole answer to a comparison
// GitLab gave up on.
func TestFormatCompareMarkdown_Timeout(t *testing.T) {
	got := FormatCompareMarkdown(CompareOutput{CompareTimeout: true})

	want := "## Repository Compare: timeout\n\n" +
		"The comparison timed out. Try again with a smaller range.\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.compare' to compare a smaller range\n"

	if got != want {
		t.Errorf("compare mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatContributorsMarkdown pins the whole contributor listing, the
// heading counting what the response vouches for.
func TestFormatContributorsMarkdown(t *testing.T) {
	got := FormatContributorsMarkdown(ContributorsOutput{
		Contributors: []ContributorOutput{
			{Name: "Alice", Email: "alice@test.com", Commits: 10, Additions: 500, Deletions: 100},
			{Name: "Bob", Email: "bob@test.com", Commits: 5, Additions: 200, Deletions: 50},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 45, TotalPages: 3, Page: 1, PerPage: 20},
	})

	want := "## Repository Contributors (45)\n\n" +
		"Showing 2 of 45 results (page 1 of 3)\n\n" +
		"| Name | Email | Commits | Additions | Deletions |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| Alice | alice\\@test.com | 10 | 500 | 100 |\n" +
		"| Bob | bob\\@test.com | 5 | 200 | 50 |\n" +
		"\nPage 1 of 3 | 45 items total | 20 per page\n" +
		contributorsHints

	if got != want {
		t.Errorf("contributors mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatContributorsMarkdown_Empty pins the whole response of a repository
// with no contributors.
func TestFormatContributorsMarkdown_Empty(t *testing.T) {
	got := FormatContributorsMarkdown(ContributorsOutput{})

	want := "No contributors found.\n"

	if got != want {
		t.Errorf("empty list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatBlobMarkdown pins the whole blob card, which carries the metadata
// and no body: raw_blob is the action that decodes the bytes.
func TestFormatBlobMarkdown(t *testing.T) {
	got := FormatBlobMarkdown(BlobOutput{SHA: "abc123", Size: 1024, Content: "base64data"})

	want := "## Repository Blob\n\n" +
		"- **SHA**: `abc123`\n" +
		"- **Size (bytes)**: 1024\n" +
		"- **Content Type**: text\n" +
		"- **Characters**: 10\n" +
		blobHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatRawBlobContentMarkdown pins the whole raw blob card, the body
// fenced: the blob is a file of the repository, so a fixed fence would be
// closed by the first run of three backticks whoever pushed it wrote.
func TestFormatRawBlobContentMarkdown(t *testing.T) {
	got := FormatRawBlobContentMarkdown(RawBlobContentOutput{SHA: "def456", Size: 42, Content: "hello world"})

	want := "## Repository Raw Blob Content\n\n" +
		"- **SHA**: `def456`\n" +
		"- **Size (bytes)**: 42\n" +
		"\n```\nhello world\n```\n" +
		rawBlobHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestMarkdownForResult_BlobContentCategories verifies blob result formatters
// preserve text metadata and attach image content for multimodal clients.
func TestMarkdownForResult_BlobContentCategories(t *testing.T) {
	tests := []struct {
		name          string
		result        any
		wantText      string
		wantImageMIME string
	}{
		{
			name:     "blob text",
			result:   BlobOutput{SHA: "textsha", Size: 4, Content: "text", ContentCategory: "text"},
			wantText: "Content Type**: text",
		},
		{
			name:     "blob binary",
			result:   BlobOutput{SHA: "binsha", Size: 4, ContentCategory: "binary"},
			wantText: "content omitted",
		},
		{
			name:          "blob image",
			result:        BlobOutput{SHA: "imgsha", Size: 4, ContentCategory: "image", ImageData: []byte{0x89, 0x50}, ImageMIMEType: "image/png"},
			wantText:      "image (image/png)",
			wantImageMIME: "image/png",
		},
		{
			name:     "raw text",
			result:   RawBlobContentOutput{SHA: "rawtext", Size: 4, Content: "text", ContentCategory: "text"},
			wantText: "text",
		},
		{
			name:     "raw binary",
			result:   RawBlobContentOutput{SHA: "rawbin", Size: 4, ContentCategory: "binary"},
			wantText: "content omitted",
		},
		{
			name:          "raw image",
			result:        RawBlobContentOutput{SHA: "rawimg", Size: 4, ContentCategory: "image", ImageData: []byte{0x89, 0x50}, ImageMIMEType: "image/png"},
			wantText:      "image (image/png)",
			wantImageMIME: "image/png",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertBlobMarkdownResult(t, tt.result, tt.wantText, tt.wantImageMIME)
		})
	}
}

func assertBlobMarkdownResult(t *testing.T, result any, wantText, wantImageMIME string) {
	t.Helper()
	callResult := toolutil.MarkdownForResult(result)
	if callResult == nil {
		t.Fatal("MarkdownForResult returned nil")
	}
	content, ok := callResult.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T, want *mcp.TextContent", callResult.Content[0])
	}
	if !strings.Contains(content.Text, wantText) {
		t.Fatalf("markdown missing %q:\n%s", wantText, content.Text)
	}
	assertBlobImageContent(t, callResult, wantImageMIME)
}

func assertBlobImageContent(t *testing.T, callResult *mcp.CallToolResult, wantImageMIME string) {
	t.Helper()
	if wantImageMIME == "" {
		if len(callResult.Content) != 1 {
			t.Fatalf("content items = %d, want 1", len(callResult.Content))
		}
		return
	}
	if len(callResult.Content) != 2 {
		t.Fatalf("content items = %d, want 2", len(callResult.Content))
	}
	image, ok := callResult.Content[1].(*mcp.ImageContent)
	if !ok {
		t.Fatalf("content[1] = %T, want *mcp.ImageContent", callResult.Content[1])
	}
	if image.MIMEType != wantImageMIME {
		t.Fatalf("image MIMEType = %q, want %q", image.MIMEType, wantImageMIME)
	}
}

// TestClassifyBlobContent verifies MIME sniffing maps blobs to the content
// categories consumed by Markdown and multimodal result formatters.
func TestClassifyBlobContent(t *testing.T) {
	tests := []struct {
		name          string
		data          []byte
		mime          string
		wantCategory  string
		wantContent   string
		wantImageMIME string
	}{
		{name: "image", data: []byte{0x89, 0x50}, mime: "image/png", wantCategory: "image", wantImageMIME: "image/png"},
		{name: "text", data: []byte("hello"), mime: "text/plain; charset=utf-8", wantCategory: "text", wantContent: "hello"},
		{name: "binary", data: []byte{0x00, 0x01}, mime: "application/octet-stream", wantCategory: "binary"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			category, content, imageData, imageMIME := classifyBlobContent(tt.data, tt.mime)
			if category != tt.wantCategory {
				t.Fatalf("category = %q, want %q", category, tt.wantCategory)
			}
			if content != tt.wantContent {
				t.Fatalf("content = %q, want %q", content, tt.wantContent)
			}
			if imageMIME != tt.wantImageMIME {
				t.Fatalf("image MIME = %q, want %q", imageMIME, tt.wantImageMIME)
			}
			if tt.wantCategory == "image" && string(imageData) != string(tt.data) {
				t.Fatalf("image data = %v, want %v", imageData, tt.data)
			}
		})
	}
}

// TestFormatArchiveMarkdown pins the whole archive card. All four values are
// the caller's own arguments echoed back, so all four are rows the card
// escapes. The subdirectory row is what tells a caller its path reached the
// address: without it the card reads the same whether the path was applied or
// dropped, and the only evidence left is the URL's query string.
func TestFormatArchiveMarkdown(t *testing.T) {
	got := FormatArchiveMarkdown(ArchiveOutput{
		ProjectID: "42", SHA: "main", Format: "zip", Path: "src",
		URL: "https://example.com/archive.zip?path=src",
	})

	want := "## Repository Archive\n\n" +
		"- **Project**: 42\n" +
		"- **Format**: zip\n" +
		"- **SHA/Ref**: main\n" +
		"- **Path**: src\n" +
		"- **URL**: <https://example.com/archive.zip?path=src>\n" +
		archiveHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatArchiveMarkdown_NoSHA pins that an archive of the whole default
// branch, which names neither a ref nor a subdirectory, writes neither row.
func TestFormatArchiveMarkdown_NoSHA(t *testing.T) {
	got := FormatArchiveMarkdown(ArchiveOutput{
		ProjectID: "42", Format: "tar.gz", URL: "https://example.com/archive.tar.gz",
	})

	want := "## Repository Archive\n\n" +
		"- **Project**: 42\n" +
		"- **Format**: tar.gz\n" +
		"- **URL**: <https://example.com/archive.tar.gz>\n" +
		archiveHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatAddChangelogMarkdown_Success pins the whole confirmation. The
// version is the caller's own argument, so it is a row the card escapes rather
// than bold text interpolated into a sentence.
func TestFormatAddChangelogMarkdown_Success(t *testing.T) {
	got := FormatAddChangelogMarkdown(AddChangelogOutput{Success: true, Version: "1.0.0"})

	want := "## Changelog Updated\n\n" +
		"- **Version**: 1.0.0\n\n" +
		"The changelog data was committed successfully.\n" +
		changelogGenerateHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatAddChangelogMarkdown_Failure pins the whole failure answer.
func TestFormatAddChangelogMarkdown_Failure(t *testing.T) {
	got := FormatAddChangelogMarkdown(AddChangelogOutput{Success: false})

	want := "## Changelog Update Failed\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.changelog_generate' to generate the notes without committing them\n"

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatChangelogDataMarkdown pins the whole generated-changelog render.
// The notes are release prose built out of commit messages, so they are fenced
// rather than written raw, where a commit title carrying a heading used to
// become part of this response.
func TestFormatChangelogDataMarkdown(t *testing.T) {
	got := FormatChangelogDataMarkdown(ChangelogDataOutput{Notes: "## 1.0.0\n\n- feat: initial release\n"})

	want := "## Generated Changelog Data\n\n" +
		"```markdown\n## 1.0.0\n\n- feat: initial release\n```\n" +
		changelogDataHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatChangelogDataMarkdown_Empty pins the whole answer for a range with
// no changelog entries.
func TestFormatChangelogDataMarkdown_Empty(t *testing.T) {
	got := FormatChangelogDataMarkdown(ChangelogDataOutput{})

	want := "## Generated Changelog Data\n\n" +
		"GitLab generated no changelog entries for this range.\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.changelog_generate' to widen the range with from and to\n"

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// ---------------------------------------------------------------------------
// ActionSpecs Tests
// ---------------------------------------------------------------------------.

// TestActionSpecs_Metadata verifies canonical metadata for repository actions.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	specs := ActionSpecs(client)
	byTool := repositorySpecsByTool(t, specs)

	if len(specs) != 16 {
		t.Fatalf("len(ActionSpecs) = %d, want 16", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "repository" {
			t.Errorf("OwnerPackage for %s = %q, want repository", spec.Name, spec.OwnerPackage)
		}
	}

	tree := byTool["gitlab_repository_tree"]
	if tree.Usage == "" || len(tree.Aliases) == 0 || len(tree.ParameterGuidance) == 0 {
		t.Fatalf("gitlab_repository_tree metadata incomplete: usage=%q aliases=%d guidance=%d", tree.Usage, len(tree.Aliases), len(tree.ParameterGuidance))
	}
	if tree.IndividualTool.Description == "" {
		t.Fatal("gitlab_repository_tree description is empty")
	}

	blob := byTool["gitlab_repository_blob"]
	if blob.Usage == "" || len(blob.Aliases) == 0 {
		t.Fatalf("gitlab_repository_blob metadata incomplete: usage=%q aliases=%d", blob.Usage, len(blob.Aliases))
	}

	changelogAdd := byTool["gitlab_repository_changelog_add"]
	if changelogAdd.Usage == "" || len(changelogAdd.Aliases) == 0 {
		t.Fatalf("gitlab_repository_changelog_add metadata incomplete: usage=%q aliases=%d", changelogAdd.Usage, len(changelogAdd.Aliases))
	}
}

// newRepositorySpecsByTool constructs repository specs by tool test fixtures.
func newRepositorySpecsByTool(t *testing.T) map[string]toolutil.ActionSpec {
	t.Helper()

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path

		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/repository/tree"):
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":"a","name":"f.go","type":"blob","path":"f.go","mode":"100644"}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})

		case r.Method == http.MethodGet && strings.HasSuffix(path, "/repository/compare"):
			testutil.RespondJSON(w, http.StatusOK, `{
				"commits":[{"id":"c1","short_id":"c1s","title":"t","author_name":"A","committed_date":"2026-01-01T00:00:00Z","web_url":"u"}],
				"diffs":[],"compare_timeout":false,"compare_same_ref":false,"web_url":"u"
			}`)

		case r.Method == http.MethodGet && strings.HasSuffix(path, "/repository/contributors"):
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"name":"A","email":"a@t.com","commits":1,"additions":0,"deletions":0}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})

		case r.Method == http.MethodGet && strings.HasSuffix(path, "/repository/merge_base"):
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":"mb1","short_id":"mb","title":"base","author_name":"A",
				"committed_date":"2026-01-01T00:00:00Z","web_url":"u"
			}`)

		case r.Method == http.MethodGet && strings.Contains(path, "/repository/blobs/") && strings.HasSuffix(path, "/raw"):
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("raw"))

		case r.Method == http.MethodGet && strings.Contains(path, "/repository/blobs/"):
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("blob"))

		case r.Method == http.MethodPost && strings.HasSuffix(path, "/repository/changelog"):
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodGet && strings.HasSuffix(path, "/repository/changelog"):
			testutil.RespondJSON(w, http.StatusOK, `{"notes":"## 1.0.0\n\n- feat: init\n"}`)

		default:
			http.NotFound(w, r)
		}
	}))
	return repositorySpecsByTool(t, ActionSpecs(client))
}

// TestActionSpecs_CallAllRoutes validates all repository routes across multiple scenarios.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	specs := newRepositorySpecsByTool(t)

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_repository_tree", map[string]any{"project_id": "42"}},
		{"gitlab_repository_compare", map[string]any{"project_id": "42", "from": "main", "to": "dev"}},
		{"gitlab_repository_contributors", map[string]any{"project_id": "42"}},
		{"gitlab_repository_merge_base", map[string]any{"project_id": "42", "refs": []any{"main", "dev"}}},
		{"gitlab_repository_blob", map[string]any{"project_id": "42", "sha": "abc"}},
		{"gitlab_repository_raw_blob", map[string]any{"project_id": "42", "sha": "abc"}},
		{"gitlab_repository_archive", map[string]any{"project_id": "42"}},
		{"gitlab_repository_changelog_add", map[string]any{"project_id": "42", "version": "1.0.0"}},
		{"gitlab_repository_changelog_generate", map[string]any{"project_id": "42", "version": "1.0.0"}},
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			result, err := specs[tt.name].Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.name, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.name)
			}
		})
	}
}

// repositorySpecsByTool supports repository specs by tool assertions in repository tests.
func repositorySpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}

// TestRepositoryBlob_DecodesBase64Envelope verifies Blob unwraps the JSON
// envelope returned by GET /repository/blobs/:sha and exposes the decoded
// blob bytes instead of the transport wrapper.
func TestRepositoryBlob_DecodesBase64Envelope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/blobs/abc123" {
			testutil.RespondJSON(w, http.StatusOK, `{"size":14,"encoding":"base64","content":"RTJFIGJsb2IgdGV4dAo=","sha":"abc123"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Blob(context.Background(), client, BlobInput{ProjectID: "42", SHA: "abc123"})
	if err != nil {
		t.Fatalf("Blob() unexpected error: %v", err)
	}
	if out.Content != "E2E blob text\n" {
		t.Errorf("Blob Content = %q, want decoded blob text", out.Content)
	}
	if out.Size != 14 {
		t.Errorf("Blob Size = %d, want 14 (decoded length)", out.Size)
	}
	if out.ContentCategory != "text" {
		t.Errorf("Blob ContentCategory = %q, want text", out.ContentCategory)
	}
}

// TestDecodeBlobEnvelope_InvalidBase64PassesThroughRaw verifies that
// decodeBlobEnvelope returns the original bytes unchanged when the JSON
// envelope parses and declares encoding "base64", but its content field is
// not valid base64. This matters because the GitLab blobs endpoint's
// envelope shape (JSON with a base64 content field) is indistinguishable
// from a raw, non-JSON blob body until the content is actually decoded;
// silently returning the mis-encoded string instead of the raw bytes would
// corrupt binary/text blobs whose bytes merely happen to parse as this
// envelope's JSON shape. Complements TestRepositoryBlob_DecodesBase64Envelope,
// which covers the successful-decode path.
func TestDecodeBlobEnvelope_InvalidBase64PassesThroughRaw(t *testing.T) {
	raw := []byte(`{"content":"not valid base64!!","encoding":"base64"}`)
	got := decodeBlobEnvelope(raw)
	if string(got) != string(raw) {
		t.Fatalf("decodeBlobEnvelope() = %q, want the original envelope bytes unchanged: %q", got, raw)
	}
}

// TestDecodeBlobEnvelope_OtherEncodingPassesThroughRaw pins the encoding half
// of that guard: a body that parses as the envelope but declares an encoding
// other than base64 is handed back untouched. A blob whose own bytes happen to
// be JSON naming a "content" and an "encoding" is the case, and decoding its
// content as base64 anyway would replace the file with a fragment of itself.
func TestDecodeBlobEnvelope_OtherEncodingPassesThroughRaw(t *testing.T) {
	for _, encoding := range []string{"text", "", "BASE64"} {
		t.Run("encoding="+encoding, func(t *testing.T) {
			raw := []byte(`{"content":"aGVsbG8=","encoding":"` + encoding + `"}`)
			if got := decodeBlobEnvelope(raw); string(got) != string(raw) {
				t.Errorf("decodeBlobEnvelope() = %q, want the original bytes unchanged: %q", got, raw)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Converters: each output field comes from its own response key
// ---------------------------------------------------------------------------.

// TestRepositoryTree_NodeFieldsComeFromTheirOwnKeys pins every tree-entry field
// to the response key it is named for. The fixtures elsewhere in this file give
// an entry the same string for "name" and "path" and assert neither "id" nor
// "mode", so a converter reading a neighbor's key was invisible to the whole
// suite as well as to both coverage gates, which score branches and see nothing
// of a straight-line assignment.
func TestRepositoryTree_NodeFieldsComeFromTheirOwnKeys(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathRepoTree {
			testutil.RespondJSON(w, http.StatusOK,
				`[{"id":"blob-sha-1","name":"entry-name","type":"blob","path":"dir/entry-path","mode":"100755"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Tree(context.Background(), client, TreeInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf("Tree() unexpected error: %v", err)
	}
	if len(out.Tree) != 1 {
		t.Fatalf("len(Tree) = %d, want 1", len(out.Tree))
	}
	want := TreeNodeOutput{ID: "blob-sha-1", Name: "entry-name", Type: "blob", Path: "dir/entry-path", Mode: "100755"}
	if out.Tree[0] != want {
		t.Errorf("Tree[0] = %+v, want %+v", out.Tree[0], want)
	}
}

// TestRepositoryTree_WithLastCommit_PublishesEachEntrysCommit verifies that
// with_last_commit reaches GitLab only when the caller set it, and that each
// entry's last commit is published whole when it did; an entry GitLab sent none
// for keeps none. The commit carries trailers in the shape GitLab sends them,
// extended_trailers mapping each to the list of its values, which client-go
// decodes from v3.40.3 and on v3.39.0 to v3.40.2 failed the whole page on.
func TestRepositoryTree_WithLastCommit_PublishesEachEntrysCommit(t *testing.T) {
	cases := []struct {
		name     string
		with     bool
		wantSent string
		// wantFirst is the last commit the first entry publishes; the second
		// entry, which GitLab sends none for, always publishes none.
		wantFirst *TreeCommitOutput
	}{
		{name: "asked", with: true, wantSent: "true", wantFirst: &TreeCommitOutput{
			ID: "c0ffee0000", ShortID: "c0ffee0", Title: "Touch the readme", Message: "Touch the readme",
			AuthorName: "Ann", AuthorEmail: "ann@example.com", AuthoredDate: "2026-05-01T09:00:00Z",
			CommitterName: "Cid", CommitterEmail: "cid@example.com", CommittedDate: "2026-05-02T08:00:00Z",
			CreatedAt: "2026-05-03T11:00:00Z", ParentIDs: []string{"p1"},
			Trailers:         map[string]string{"Signed-off-by": "Dee", "Changelog": "fixed"},
			ExtendedTrailers: map[string][]string{"Signed-off-by": {"Ann", "Dee"}, "Changelog": {"fixed"}},
			WebURL:           "https://gitlab.example.com/g/p/-/commit/c0ffee0000",
		}},
		{name: "not asked", with: false, wantSent: "", wantFirst: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sent, out := treeWithLastCommits(t, tc.with)
			if sent != tc.wantSent {
				t.Errorf("with_last_commit sent = %q, want %q", sent, tc.wantSent)
			}
			if len(out.Tree) != 2 {
				t.Fatalf("len(Tree) = %d, want 2", len(out.Tree))
			}
			if !reflect.DeepEqual(out.Tree[0].LastCommit, tc.wantFirst) {
				t.Errorf("Tree[0].LastCommit = %+v, want %+v", out.Tree[0].LastCommit, tc.wantFirst)
			}
			if out.Tree[1].LastCommit != nil {
				t.Errorf("Tree[1].LastCommit = %+v, want none: GitLab sent none for it", out.Tree[1].LastCommit)
			}
		})
	}
}

// treeWithLastCommits lists a tree whose first entry GitLab answers with a last
// commit when the request asked for one, as lib/api/entities/tree_object.rb does,
// and whose second it answers without one, and returns the with_last_commit value
// the request carried beside the listing.
func treeWithLastCommits(t *testing.T, with bool) (string, TreeOutput) {
	t.Helper()
	const lastCommit = `{"id":"c0ffee0000","short_id":"c0ffee0","title":"Touch the readme","message":"Touch the readme",` +
		`"author_name":"Ann","author_email":"ann@example.com","authored_date":"2026-05-01T09:00:00Z",` +
		`"committer_name":"Cid","committer_email":"cid@example.com","committed_date":"2026-05-02T10:00:00+02:00",` +
		`"created_at":"2026-05-03T11:00:00Z","parent_ids":["p1"],` +
		`"trailers":{"Signed-off-by":"Dee","Changelog":"fixed"},` +
		`"extended_trailers":{"Signed-off-by":["Ann","Dee"],"Changelog":["fixed"]},` +
		`"web_url":"https://gitlab.example.com/g/p/-/commit/c0ffee0000"}`
	var sent atomic.Pointer[string]
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked := r.URL.Query().Get("with_last_commit")
		sent.Store(&asked)
		first := `{"id":"a1","name":"README.md","type":"blob","path":"README.md","mode":"100644"}`
		if asked == "true" {
			first = `{"id":"a1","name":"README.md","type":"blob","path":"README.md","mode":"100644","last_commit":` + lastCommit + `}`
		}
		testutil.RespondJSON(w, http.StatusOK, `[`+first+`,{"id":"a2","name":"src","type":"tree","path":"src","mode":"040000"}]`)
	}))

	out, err := Tree(t.Context(), client, TreeInput{ProjectID: "42", WithLastCommit: with})
	if err != nil {
		t.Fatalf("Tree() unexpected error: %v", err)
	}
	if sent.Load() == nil {
		t.Fatal("the tree listing never reached GitLab")
	}
	return *sent.Load(), out
}

// TestRepositoryTree_WithLastCommitAndRecursive_IsRefused verifies that the
// pair GitLab refuses is refused before a request is made, with the way
// forward, rather than handed to GitLab for a bare 400.
func TestRepositoryTree_WithLastCommitAndRecursive_IsRefused(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Tree(t.Context(), client, TreeInput{ProjectID: "42", Recursive: true, WithLastCommit: true})
	if err == nil || !strings.Contains(err.Error(), "with_last_commit cannot be combined with recursive") {
		t.Fatalf("Tree() error = %v, want the pair refused", err)
	}
}

// TestRepositoryTree_UndecodableLastCommit_IsAnError verifies that a last
// commit that does not decode is reported rather than dropped.
func TestRepositoryTree_UndecodableLastCommit_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":"a1","name":"README.md","type":"blob","path":"README.md","mode":"100644","last_commit":"not a commit"}]`)
	}))
	_, err := Tree(t.Context(), client, TreeInput{ProjectID: "42", WithLastCommit: true})
	if err == nil || !strings.Contains(err.Error(), "repositoryTree") {
		t.Fatalf("Tree() error = %v, want the failed read of the tree", err)
	}
}

// TestFormatTreeMarkdown_WithLastCommit pins the two columns a listing asked
// with with_last_commit gains, filled for an entry GitLab sent a commit for and
// empty for one it did not, and the instruction to keep the links the commit
// column carries.
func TestFormatTreeMarkdown_WithLastCommit(t *testing.T) {
	got := FormatTreeMarkdown(TreeOutput{
		Tree: []TreeNodeOutput{
			{ID: "a", Name: "README.md", Type: "blob", Path: "README.md", Mode: "100644", LastCommit: &TreeCommitOutput{
				ShortID: "c0ffee0", Title: "Touch | the readme", CommittedDate: "2026-05-02T10:00:00Z",
				WebURL: "https://gitlab.example.com/g/p/-/commit/c0ffee0000",
			}},
			{ID: "b", Name: "src", Type: "tree", Path: "src", Mode: "040000"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2},
	})

	want := "## Repository Tree (2)\n\n" +
		"| Type | Name | Path | Last Commit | Committed |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| \U0001F4C4 | README.md | `README.md` | [c0ffee0](https://gitlab.example.com/g/p/-/commit/c0ffee0000) Touch &#124; the readme | 2 May 2026 10:00 UTC |\n" +
		"| \U0001F4C1 | src | `src` |  |  |\n" +
		"\n2 items total\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'repository.file_get' to read one file's content\n" +
		"- Use action 'repository.compare' to see differences between branches or commits\n"

	if got != want {
		t.Errorf("tree mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestRepositoryContributors_FieldsComeFromTheirOwnKeys pins every contributor
// field to its own response key. The existing fixtures assert only name and
// commits, and give both line counters values no assertion reads, so additions
// and deletions could be exchanged with each other or with the commit count
// and nothing in the suite would say so.
func TestRepositoryContributors_FieldsComeFromTheirOwnKeys(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/contributors" {
			testutil.RespondJSON(w, http.StatusOK,
				`[{"name":"Ada","email":"ada@example.com","commits":3,"additions":11,"deletions":7}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Contributors(context.Background(), client, ContributorsInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf("Contributors() unexpected error: %v", err)
	}
	if len(out.Contributors) != 1 {
		t.Fatalf("len(Contributors) = %d, want 1", len(out.Contributors))
	}
	want := ContributorOutput{Name: "Ada", Email: "ada@example.com", Commits: 3, Additions: 11, Deletions: 7}
	if out.Contributors[0] != want {
		t.Errorf("Contributors[0] = %+v, want %+v", out.Contributors[0], want)
	}
}

// TestRepositoryCompare_FlagsComeFromTheirOwnKeys drives the two comparison
// flags one at a time, because that is the only fixture that tells them apart:
// every other fixture in this file answers with both false, and setting both
// true would hide an exchange just as completely. It is also what GitLab really
// answers, since a comparison is either the same ref or a timeout, never both.
// The two render different cards, so reading one for the other tells a caller
// their refs are identical when the comparison merely gave up.
func TestRepositoryCompare_FlagsComeFromTheirOwnKeys(t *testing.T) {
	cases := []struct {
		name            string
		body            string
		wantTimeout     bool
		wantSameRefTrue bool
	}{
		{"timeout only", `{"commits":[],"diffs":[],"compare_timeout":true,"compare_same_ref":false,"web_url":"u"}`, true, false},
		{"same ref only", `{"commits":[],"diffs":[],"compare_timeout":false,"compare_same_ref":true,"web_url":"u"}`, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == pathRepoCompare {
					testutil.RespondJSON(w, http.StatusOK, tc.body)
					return
				}
				http.NotFound(w, r)
			}))

			out, err := Compare(context.Background(), client, CompareInput{ProjectID: "42", From: "main", To: "develop"})
			if err != nil {
				t.Fatalf("Compare() unexpected error: %v", err)
			}
			if out.CompareTimeout != tc.wantTimeout {
				t.Errorf("CompareTimeout = %t, want %t", out.CompareTimeout, tc.wantTimeout)
			}
			if out.CompareSameRef != tc.wantSameRefTrue {
				t.Errorf("CompareSameRef = %t, want %t", out.CompareSameRef, tc.wantSameRefTrue)
			}
		})
	}
}

// TestRepositoryMergeBase_RefsReachTheRequest pins that the refs the caller
// named are the refs GitLab is asked about. Nothing else in the suite reads the
// merge-base request, so a handler sending a fixed or empty ref list would keep
// answering with whatever commit the mock returned.
func TestRepositoryMergeBase_RefsReachTheRequest(t *testing.T) {
	var refs []string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/repository/merge_base" {
			refs = r.URL.Query()["refs[]"]
			testutil.RespondJSON(w, http.StatusOK, `{"id":"mb1","short_id":"mb","title":"base"}`)
			return
		}
		http.NotFound(w, r)
	}))

	if _, err := MergeBase(context.Background(), client, MergeBaseInput{
		ProjectID: "42",
		Refs:      []string{"release/9.1", "feature/x"},
	}); err != nil {
		t.Fatalf("MergeBase() unexpected error: %v", err)
	}
	if !slices.Equal(refs, []string{"release/9.1", "feature/x"}) {
		t.Errorf("refs[] sent = %v, want [release/9.1 feature/x]", refs)
	}
}

// trailedCommitJSON is a commit as GitLab answers it once its trailers were
// parsed: extended_trailers maps each trailer to the list of all of its
// values.
const trailedCommitJSON = `{"id":"abc123","short_id":"abc123d","title":"feat: signed twice",` +
	`"trailers":{"Signed-off-by":"Bob"},"extended_trailers":{"Signed-off-by":["Ada","Bob"]}}`

// TestRepositoryCompareAndMergeBase_CommitsWithTrailers_PublishTheListsGitLabSent
// holds the two repository actions that publish commits.Output to the
// reading issue 1026 asked for: a comparison's commits and a merge base carry
// extended_trailers as lists, and the action returns every commit with every
// value of each trailer, the comparison its diffs and flags too.
func TestRepositoryCompareAndMergeBase_CommitsWithTrailers_PublishTheListsGitLabSent(t *testing.T) {
	want := map[string][]string{"Signed-off-by": {"Ada", "Bob"}}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case pathRepoCompare:
			testutil.RespondJSON(w, http.StatusOK, `{"commit":`+trailedCommitJSON+`,"commits":[`+trailedCommitJSON+`],`+
				`"diffs":[{"old_path":"README.md","new_path":"README.md","diff":"@@ -1 +1 @@\n-a\n+b"}],`+
				`"compare_timeout":false,"compare_same_ref":true,"web_url":"https://gitlab.example.com/-/compare/a...b"}`)
		case "/api/v4/projects/42/repository/merge_base":
			testutil.RespondJSON(w, http.StatusOK, trailedCommitJSON)
		default:
			http.NotFound(w, r)
		}
	}))

	cmp, err := Compare(context.Background(), client, CompareInput{ProjectID: "42", From: "a", To: "b"})
	if err != nil {
		t.Fatalf("Compare() unexpected error: %v", err)
	}
	if cmp.Commit == nil || cmp.Commit.ID != "abc123" || !reflect.DeepEqual(cmp.Commit.ExtendedTrailers, want) {
		t.Errorf("Compare() base commit = %+v, want abc123 with %v", cmp.Commit, want)
	}
	if len(cmp.Commits) != 1 || !reflect.DeepEqual(cmp.Commits[0].ExtendedTrailers, want) {
		t.Errorf("Compare() commits = %+v, want one commit with %v", cmp.Commits, want)
	}
	if len(cmp.Diffs) != 1 || cmp.Diffs[0].NewPath != testReadmeName || !cmp.CompareSameRef || cmp.WebURL == "" {
		t.Errorf("Compare() = %+v, want the diff, the same-ref flag and the web URL of the answer", cmp)
	}

	base, err := MergeBase(context.Background(), client, MergeBaseInput{ProjectID: "42", Refs: []string{"a", "b"}})
	if err != nil {
		t.Fatalf("MergeBase() unexpected error: %v", err)
	}
	if base.ID != "abc123" || !reflect.DeepEqual(base.ExtendedTrailers, want) {
		t.Errorf("MergeBase() = %+v, want abc123 with %v", base, want)
	}
}

// TestRepositoryCompareAndMergeBase_AnswerNoTypeHolds_ReportTheDecodeFailure
// pins that an answer client-go's struct cannot hold (a commit id that is a
// number) is not published as an empty comparison or commit.
func TestRepositoryCompareAndMergeBase_AnswerNoTypeHolds_ReportTheDecodeFailure(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathRepoCompare {
			testutil.RespondJSON(w, http.StatusOK, `{"commits":[{"id":5}]}`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":5}`)
	}))

	for _, tc := range []struct {
		name string
		call func() error
	}{
		{name: "compare", call: func() error {
			_, err := Compare(context.Background(), client, CompareInput{ProjectID: "42", From: "a", To: "b"})
			return err
		}},
		{name: "merge base", call: func() error {
			_, err := MergeBase(context.Background(), client, MergeBaseInput{ProjectID: "42", Refs: []string{"a", "b"}})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			if _, ok := errors.AsType[*json.UnmarshalTypeError](err); !ok {
				t.Fatalf("error = %v, want client-go's decode failure", err)
			}
		})
	}
}

// TestActionSpecs_RelatedActionsAreCanonicalIDs holds every related-action this
// package publishes to the one constant block markdown.go declares, and pins
// each constant's literal spelling. Nothing in the repository compares such an
// ID with the catalog (audit_discovery_completeness only counts an empty
// related list), so a misspelling ships and answers a model "unknown action"
// the moment it follows the hint. The specs already carried one: "commit.list"
// for the listing the catalog calls repository.commit_list.
func TestActionSpecs_RelatedActionsAreCanonicalIDs(t *testing.T) {
	// Verified against `gitlab-mcp-server --tool-search --tier ultimate`: each
	// of these is an action the catalog really holds.
	canonical := map[string]string{
		"actionTree":              "repository.tree",
		"actionCompare":           "repository.compare",
		"actionBlob":              "repository.blob",
		"actionRawBlob":           "repository.raw_blob",
		"actionMergeBase":         "repository.merge_base",
		"actionChangelogAdd":      "repository.changelog_add",
		"actionChangelogGenerate": "repository.changelog_generate",
		"actionFileGet":           "repository.file_get",
		"actionCommitGet":         "repository.commit_get",
		"actionCommitList":        "repository.commit_list",
		"actionBranchList":        "branch.list",
		"actionTagList":           "tag.list",
		"actionTagCreate":         "tag.create",
		"actionReleaseCreate":     "release.create",
		"actionReleaseList":       "release.list",
		"actionArchive":           "repository.archive",
		"actionArchiveDownload":   "repository.archive_download",
		"actionSnapshotDownload":  "repository.snapshot_download",
		"actionChangedPaths":      "repository.changed_paths",
		"actionDiffStats":         "repository.diff_stats",
		"actionDivergingCommits":  "repository.diverging_commits",
		"actionHealth":            "repository.health",
		"actionBlobBatch":         "repository.blob_batch",
		"actionProjectGet":        "project.get",
	}
	declared := map[string]string{
		"actionTree": actionTree, "actionCompare": actionCompare, "actionBlob": actionBlob,
		"actionRawBlob": actionRawBlob, "actionMergeBase": actionMergeBase,
		"actionChangelogAdd": actionChangelogAdd, "actionChangelogGenerate": actionChangelogGenerate,
		"actionFileGet": actionFileGet, "actionCommitGet": actionCommitGet, "actionCommitList": actionCommitList,
		"actionBranchList": actionBranchList, "actionTagList": actionTagList, "actionTagCreate": actionTagCreate,
		"actionReleaseCreate": actionReleaseCreate, "actionReleaseList": actionReleaseList,
		"actionArchive": actionArchive, "actionArchiveDownload": actionArchiveDownload,
		"actionSnapshotDownload": actionSnapshotDownload, "actionChangedPaths": actionChangedPaths,
		"actionDiffStats": actionDiffStats, "actionDivergingCommits": actionDivergingCommits,
		"actionHealth": actionHealth, "actionBlobBatch": actionBlobBatch, "actionProjectGet": actionProjectGet,
	}
	known := make(map[string]bool, len(canonical))
	for name, want := range canonical {
		t.Run(name, func(t *testing.T) {
			if declared[name] != want {
				t.Errorf("%s = %q, want %q", name, declared[name], want)
			}
		})
		known[want] = true
	}

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for _, spec := range ActionSpecs(client) {
		t.Run(spec.IndividualTool.Name, func(t *testing.T) {
			if len(spec.RelatedActions) == 0 {
				t.Fatal("RelatedActions is empty")
			}
			for _, id := range spec.RelatedActions {
				if !known[id] {
					t.Errorf("RelatedActions names %q, which is not one of this package's canonical IDs", id)
				}
			}
		})
	}
}

// TestRepositoryTree_KeysetPage_FollowsTheNextPageToken verifies that the
// repository tree, which GitLab pages by a Gitaly page_token under keyset
// pagination, can be followed past the first page through the
// next_page_token it publishes, and that the token reaches GitLab as the
// page_token its link names rather than as the link itself (issue 1165).
func TestRepositoryTree_KeysetPage_FollowsTheNextPageToken(t *testing.T) {
	listing := &testutil.KeysetListing{
		Path: "/api/v4/projects/42/repository/tree", Param: "page_token", Value: "tree-page-2",
		First:  `[{"id":"a1","name":"a","type":"blob","path":"a","mode":"100644"},{"id":"a2","name":"b","type":"blob","path":"b","mode":"100644"}]`,
		Second: `[{"id":"a3","name":"c","type":"blob","path":"c","mode":"100644"}]`,
	}
	client := testutil.NewTestClient(t, listing)
	testutil.FollowKeyset(t, listing, func(token string) (testutil.KeysetPage, error) {
		out, err := Tree(t.Context(), client, TreeInput{
			ProjectID:  "42",
			Pagination: "keyset",
			PageToken:  token,
		})
		return testutil.KeysetPage{Token: out.Pagination.NextPageToken, HasMore: out.Pagination.HasMore, Rows: len(out.Tree)}, err
	})
}

// TestChangelog_Date_ServesATimestampFormat verifies both changelog actions
// publish date as a date-time: GitLab declares it a DateTime and the handlers
// send the instant they are given, so the schema says a time of day is read.
func TestChangelog_Date_ServesATimestampFormat(t *testing.T) {
	byTool := newRepositorySpecsByTool(t)
	for _, tool := range []string{"gitlab_repository_changelog_add", "gitlab_repository_changelog_generate"} {
		t.Run(tool, func(t *testing.T) {
			properties, _ := byTool[tool].Route.InputSchema["properties"].(map[string]any)
			date, _ := properties["date"].(map[string]any)
			if format := date["format"]; format != "date-time" {
				t.Errorf("date format = %v, want date-time", format)
			}
		})
	}
}

// TestChangelog_DateThatDoesNotParse_IsRefusedBeforeAnyRequest verifies both
// changelog actions refuse a release date they cannot read, naming the field
// and quoting the value, before any request (issue 1308).
func TestChangelog_DateThatDoesNotParse_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	calls := map[string]func() error{
		"add": func() error {
			_, err := AddChangelog(ctx, client, AddChangelogInput{ProjectID: "42", Version: "1.0.0", Date: "not-a-date"})
			return err
		},
		"generate": func() error {
			_, err := GenerateChangelogData(ctx, client, GenerateChangelogInput{ProjectID: "42", Version: "1.0.0", Date: "not-a-date"})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			err := call()
			if err == nil || !strings.Contains(err.Error(), "date must be an ISO 8601 timestamp") || !strings.Contains(err.Error(), `"not-a-date"`) {
				t.Errorf("%s error = %v, want the date refusal quoting the value", name, err)
			}
		})
	}
}
