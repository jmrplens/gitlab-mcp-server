// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// search_test.go contains unit tests for GitLab search operations
// (code search and merge request search). Tests use httptest to mock
// the GitLab Search API and verify both success and error paths.
package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/commits"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issues"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/milestones"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projects"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// errExpCancelledNil identifies the err exp cancelled nil constant used by this package.
	errExpCancelledNil = "expected error for canceled context, got nil"
	// errExpEmptyQuery identifies the err exp empty query constant used by this package.
	errExpEmptyQuery = "expected error for empty query, got nil"
	// errExpAPIFailure identifies the err exp API failure constant used by this package.
	errExpAPIFailure = "expected error for API failure, got nil"
	// fmtLenBlobsWant1 identifies the fmt len blobs want 1 constant used by this package.
	fmtLenBlobsWant1 = "len(Blobs) = %d, want 1"
	// pathSearchProject identifies the path search project constant used by this package.
	pathSearchProject = "/api/v4/projects/42/-/search"
	// pathSearchGroup identifies the path search group constant used by this package.
	pathSearchGroup = "/api/v4/groups/7/-/search"
	// pathSearchGlobal identifies the path search global constant used by this package.
	pathSearchGlobal = "/api/v4/search"
	// queryScope identifies the query scope constant used by this package.
	queryScope = "scope"
	// scopeBlobs identifies the scope blobs constant used by this package.
	scopeBlobs = "blobs"
	// testMRFixBugTitle identifies the test MR fix bug title constant used by this package.
	testMRFixBugTitle = "Fix bug"
	// testProjectSlug identifies the test project slug constant used by this package.
	testProjectSlug = "my-project"
	// fmtTitleWant identifies the fmt title want constant used by this package.
	fmtTitleWant = "Title = %q, want %q"
)

// defaultPagination stores the package-level default pagination state.
var defaultPagination = testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"}

// unsupportedSearchSchemaInput defines parameters for the unsupported search schema operation.
type unsupportedSearchSchemaInput struct {
	Values map[int]string `json:"values"`
}

// TestSearchCode_ProjectScope verifies SearchCode when project scope.
func TestSearchCode_ProjectScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchProject {
			testutil.AssertQueryParam(t, r, queryScope, scopeBlobs)
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"basename":"main","data":"func main()","path":"cmd/main.go",
				"filename":"main.go","ref":"main","startline":1,"project_id":42
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Code(context.Background(), client, CodeInput{ProjectID: "42", Query: "func main"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Blobs) != 1 {
		t.Fatalf(fmtLenBlobsWant1, len(out.Blobs))
	}
	if out.Blobs[0].Filename != "main.go" {
		t.Errorf("Filename = %q, want %q", out.Blobs[0].Filename, "main.go")
	}
}

// TestSearchCode_PathAndContentMatch_PublishTheBlobIDGitLabSends verifies
// that a result carries the blob id GitLab sends and that the structured
// result tells the two kinds of basic-search result apart: GitLab sets the id
// only on a file that matched by its path, whose data is the start of the
// file, and answers null for a match on the file's content, which the result
// leaves out rather than publishing an empty string.
func TestSearchCode_PathAndContentMatch_PublishTheBlobIDGitLabSends(t *testing.T) {
	const blobID = "dad0c4fb7b1d70e47a702cf8d2577c32290dd330"
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchProject {
			testutil.AssertQueryParam(t, r, queryScope, scopeBlobs)
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"basename":"wikis_test","data":"//\n// Copyright\n","path":"wikis_test.go",
				 "filename":"wikis_test.go","id":"`+blobID+`","ref":"main","startline":1,"project_id":42},
				{"basename":"wikis","data":"// Copyright\n","path":"wikis.go",
				 "filename":"wikis.go","id":null,"ref":"main","startline":1,"project_id":42}
			]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Code(context.Background(), client, CodeInput{ProjectID: "42", Query: "wikis_test", SearchType: "basic"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Blobs) != 2 {
		t.Fatalf("len(Blobs) = %d, want 2", len(out.Blobs))
	}
	if got := out.Blobs[0].ID; got != blobID {
		t.Errorf("path match ID = %q, want %q", got, blobID)
	}
	if got := out.Blobs[1].ID; got != "" {
		t.Errorf("content match ID = %q, want none", got)
	}
	raw, err := json.Marshal(out.Blobs)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var rows []map[string]any
	if err = json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := rows[0]["id"]; got != blobID {
		t.Errorf("path match publishes id %v, want %q", got, blobID)
	}
	if got, ok := rows[1]["id"]; ok {
		t.Errorf("content match publishes id %v, want the key left out", got)
	}
}

// TestSearchCode_SearchType verifies that the optional search_type parameter
// is forwarded to GitLab Search API requests.
func TestSearchCode_SearchType(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchGlobal && r.URL.Query().Get(queryScope) == scopeBlobs {
			testutil.AssertQueryParam(t, r, "search_type", "zoekt")
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"basename":"main","data":"func main()","path":"main.go",
				"filename":"main.go","ref":"main","startline":1,"project_id":1
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Code(context.Background(), client, CodeInput{Query: "func main", SearchType: "zoekt"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Blobs) != 1 {
		t.Fatalf(fmtLenBlobsWant1, len(out.Blobs))
	}
}

// TestSearchCode_GlobalScope verifies SearchCode when global scope.
func TestSearchCode_GlobalScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchGlobal && r.URL.Query().Get(queryScope) == scopeBlobs {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"basename":"main","data":"func main()","path":"main.go",
				"filename":"main.go","ref":"main","startline":1,"project_id":1
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Code(context.Background(), client, CodeInput{Query: "func main"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Blobs) != 1 {
		t.Fatalf(fmtLenBlobsWant1, len(out.Blobs))
	}
}

// TestSearchCode_GroupScope verifies SearchCode when group scope.
func TestSearchCode_GroupScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchGroup && r.URL.Query().Get(queryScope) == scopeBlobs {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"basename":"util","data":"func helper()","path":"util.go",
				"filename":"util.go","ref":"main","startline":5,"project_id":99
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Code(context.Background(), client, CodeInput{GroupID: "7", Query: "helper"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Blobs) != 1 {
		t.Fatalf(fmtLenBlobsWant1, len(out.Blobs))
	}
}

// TestSearchCode_EmptyQuery verifies SearchCode when empty query.
func TestSearchCode_EmptyQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	_, err := Code(context.Background(), client, CodeInput{})
	if err == nil {
		t.Fatal(errExpEmptyQuery)
	}
}

// TestSearchCode_APIError verifies SearchCode when API error.
func TestSearchCode_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"500"}`)
	}))
	_, err := Code(context.Background(), client, CodeInput{ProjectID: "42", Query: "test"})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// TestSearchMerge_RequestsProjectScope verifies SearchMerge when requests project scope.
func TestSearchMerge_RequestsProjectScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchProject && r.URL.Query().Get(queryScope) == "merge_requests" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":1,"iid":10,"title":"Fix bug","state":"merged",
				"source_branch":"fix/bug","target_branch":"main",
				"web_url":"https://gitlab.example.com/-/merge_requests/10",
				"author":{"username":"dev1"}
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := MergeRequests(context.Background(), client, MergeRequestsInput{ProjectID: "42", Query: testMRFixBugTitle})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.MergeRequests) != 1 {
		t.Fatalf("len(MergeRequests) = %d, want 1", len(out.MergeRequests))
	}
	if out.MergeRequests[0].Title != testMRFixBugTitle {
		t.Errorf(fmtTitleWant, out.MergeRequests[0].Title, testMRFixBugTitle)
	}
}

// TestSearchMerge_RequestsGlobalScope verifies SearchMerge when requests global scope.
func TestSearchMerge_RequestsGlobalScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchGlobal && r.URL.Query().Get(queryScope) == "merge_requests" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":2,"iid":20,"title":"Feature","state":"opened",
				"source_branch":"feat","target_branch":"main",
				"web_url":"https://gitlab.example.com/-/merge_requests/20",
				"author":{"username":"dev2"}
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := MergeRequests(context.Background(), client, MergeRequestsInput{Query: "Feature"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.MergeRequests) != 1 {
		t.Fatalf("len(MergeRequests) = %d, want 1", len(out.MergeRequests))
	}
}

// TestSearchMergeRequests_EmptyQuery verifies SearchMergeRequests when empty query.
func TestSearchMergeRequests_EmptyQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	_, err := MergeRequests(context.Background(), client, MergeRequestsInput{})
	if err == nil {
		t.Fatal(errExpEmptyQuery)
	}
}

// TestSearchCode_CancelledContext verifies SearchCode when cancelled context.
func TestSearchCode_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Code(ctx, client, CodeInput{ProjectID: "42", Query: "test"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestSearchIssuesGlobal_Success verifies SearchIssuesGlobal when success.
func TestSearchIssuesGlobal_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchGlobal && r.URL.Query().Get(queryScope) == "issues" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":101,"iid":5,"title":"Fix critical bug","state":"opened",
				"labels":["bug"],"web_url":"https://gitlab.example.com/project/-/issues/5",
				"author":{"username":"dev1"},"project_id":42
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Issues(context.Background(), client, IssuesInput{Query: "bug"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf("len(Issues) = %d, want 1", len(out.Issues))
	}
	if out.Issues[0].Title != "Fix critical bug" {
		t.Errorf(fmtTitleWant, out.Issues[0].Title, "Fix critical bug")
	}
}

// TestSearchIssuesByProject_Success verifies SearchIssuesByProject when success.
func TestSearchIssuesByProject_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchProject && r.URL.Query().Get(queryScope) == "issues" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":101,"iid":5,"title":"Fix critical bug","state":"opened",
				"labels":["bug"],"web_url":"https://gitlab.example.com/project/-/issues/5",
				"author":{"username":"dev1"},"project_id":42
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Issues(context.Background(), client, IssuesInput{ProjectID: "42", Query: "bug"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf("len(Issues) = %d, want 1", len(out.Issues))
	}
}

// TestSearchIssues_EveryScope_SendsThePageAndItsSize verifies that the page
// and the page size a caller asks for reach each of the three search routes,
// which declare both through use :pagination (lib/api/search.rb).
func TestSearchIssues_EveryScope_SendsThePageAndItsSize(t *testing.T) {
	cases := []struct {
		name  string
		path  string
		input IssuesInput
	}{
		{name: "global", path: pathSearchGlobal, input: IssuesInput{}},
		{name: "group", path: pathSearchGroup, input: IssuesInput{GroupID: "7"}},
		{name: "project", path: pathSearchProject, input: IssuesInput{ProjectID: "42"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var page, perPage string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					http.NotFound(w, r)
					return
				}
				page, perPage = r.URL.Query().Get("page"), r.URL.Query().Get("per_page")
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`, testutil.PaginationHeaders{Page: "3", PerPage: "5", Total: "0", TotalPages: "0"})
			}))
			tc.input.Query = "bug"
			tc.input.PaginationInput = toolutil.PaginationInput{Page: 3, PerPage: 5}
			if _, err := Issues(t.Context(), client, tc.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if page != "3" || perPage != "5" {
				t.Errorf("page = %q, per_page = %q, want 3 and 5", page, perPage)
			}
		})
	}
}

// TestSearchIssues_EmptyQuery verifies SearchIssues when empty query.
func TestSearchIssues_EmptyQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	_, err := Issues(context.Background(), client, IssuesInput{})
	if err == nil {
		t.Fatal(errExpEmptyQuery)
	}
}

// TestSearchIssues_APIError verifies SearchIssues when API error.
func TestSearchIssues_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"500"}`)
	}))
	_, err := Issues(context.Background(), client, IssuesInput{Query: "bug"})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// TestSearchIssues_CancelledContext verifies SearchIssues when cancelled context.
func TestSearchIssues_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Issues(ctx, client, IssuesInput{Query: "bug"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// ---------------------------------------------------------------------------
// Commits
// ---------------------------------------------------------------------------.

// TestSearchCommits_GlobalScope verifies SearchCommits when global scope.
func TestSearchCommits_GlobalScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchGlobal && r.URL.Query().Get(queryScope) == "commits" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":"abc123","short_id":"abc","title":"Initial commit",
				"author_name":"Dev","author_email":"dev@example.com",
				"committer_name":"Dev","committer_email":"dev@example.com",
				"web_url":"https://gitlab.example.com/commit/abc123"
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Commits(context.Background(), client, CommitsInput{Query: "Initial"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Commits) != 1 {
		t.Fatalf("len(Commits) = %d, want 1", len(out.Commits))
	}
	if out.Commits[0].Title != "Initial commit" {
		t.Errorf(fmtTitleWant, out.Commits[0].Title, "Initial commit")
	}
}

// TestSearchCommits_ProjectScope verifies SearchCommits when project scope.
func TestSearchCommits_ProjectScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchProject && r.URL.Query().Get(queryScope) == "commits" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":"def456","short_id":"def","title":"Fix it",
				"author_name":"Dev","author_email":"dev@example.com",
				"committer_name":"Dev","committer_email":"dev@example.com",
				"web_url":"https://gitlab.example.com/commit/def456"
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Commits(context.Background(), client, CommitsInput{ProjectID: "42", Query: "Fix"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Commits) != 1 {
		t.Fatalf("len(Commits) = %d, want 1", len(out.Commits))
	}
}

// TestSearchCommits_EmptyQuery verifies SearchCommits when empty query.
func TestSearchCommits_EmptyQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	_, err := Commits(context.Background(), client, CommitsInput{})
	if err == nil {
		t.Fatal(errExpEmptyQuery)
	}
}

// TestSearchCommits_CancelledContext verifies SearchCommits when cancelled context.
func TestSearchCommits_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Commits(ctx, client, CommitsInput{Query: "x"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// searchTrailedCommitJSON is a commit as GitLab answers it once its trailers
// were parsed: trailers keeps the last value of each trailer, and
// extended_trailers maps each trailer to the list of all of its values.
const searchTrailedCommitJSON = `{"id":"a1b2c3","short_id":"a1b2c3","title":"feat: signed twice","web_url":"https://gitlab.example.com/-/commit/a1b2c3",` +
	`"trailers":{"Signed-off-by":"Bob <bob@example.com>","Reviewed-by":"Carol <carol@example.com>"},` +
	`"extended_trailers":{"Signed-off-by":["Alice <alice@example.com>","Bob <bob@example.com>"],"Reviewed-by":["Carol <carol@example.com>"]}}`

// TestSearchCommits_TrailersOnAPage_ReadsEveryValueOfEachTrailer holds
// search.commits, at each of its three scopes, to the reading issue 1026 gave
// the commit list: on a page carrying a commit whose extended_trailers are
// lists, the trailed commit keeps both of its Signed-off-by values, the commit
// beside it keeps its empty map, and the pagination headers reach the output.
func TestSearchCommits_TrailersOnAPage_ReadsEveryValueOfEachTrailer(t *testing.T) {
	for _, tc := range []struct {
		name  string
		path  string
		input CommitsInput
	}{
		{name: "project", path: pathSearchProject, input: CommitsInput{ProjectID: "42", Query: "signed"}},
		{name: "group", path: pathSearchGroup, input: CommitsInput{GroupID: "7", Query: "signed"}},
		{name: "global", path: pathSearchGlobal, input: CommitsInput{Query: "signed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != tc.path {
					http.NotFound(w, r)
					return
				}
				testutil.AssertQueryParam(t, r, queryScope, "commits")
				testutil.RespondJSONWithPagination(w, http.StatusOK,
					`[`+searchTrailedCommitJSON+`,{"id":"d4e5f6","short_id":"d4e5f6","title":"chore: plain","web_url":"u","trailers":{},"extended_trailers":{}}]`,
					testutil.PaginationHeaders{Page: "1", PerPage: "2", NextPage: "2"})
			}))

			out, err := Commits(context.Background(), client, tc.input)
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			assertTrailedCommitPage(t, out)
		})
	}
}

// assertTrailedCommitPage holds a search.commits answer to the page
// [TestSearchCommits_TrailersOnAPage_ReadsEveryValueOfEachTrailer] serves:
// the trailed commit with every value of each trailer, the plain commit with
// none, and the pagination headers of the answer.
func assertTrailedCommitPage(t *testing.T, out CommitsOutput) {
	t.Helper()
	if len(out.Commits) != 2 {
		t.Fatalf("len(Commits) = %d, want 2", len(out.Commits))
	}
	want := map[string][]string{
		"Signed-off-by": {"Alice <alice@example.com>", "Bob <bob@example.com>"},
		"Reviewed-by":   {"Carol <carol@example.com>"},
	}
	trailed, plain := out.Commits[0], out.Commits[1]
	if trailed.ID != "a1b2c3" || trailed.Title != "feat: signed twice" {
		t.Errorf("first commit = %+v, want a1b2c3 titled feat: signed twice", trailed)
	}
	if !reflect.DeepEqual(trailed.ExtendedTrailers, want) {
		t.Errorf("ExtendedTrailers = %v, want %v", trailed.ExtendedTrailers, want)
	}
	if trailed.Trailers["Signed-off-by"] != "Bob <bob@example.com>" {
		t.Errorf("Trailers = %v, want the last Signed-off-by value", trailed.Trailers)
	}
	if plain.ID != "d4e5f6" || len(plain.ExtendedTrailers) != 0 {
		t.Errorf("second commit = %+v, want d4e5f6 with no trailers", plain)
	}
	if out.Pagination.NextPage != 2 || out.Pagination.PerPage != 2 || !out.Pagination.HasMore {
		t.Errorf("Pagination = %+v, want the headers of the answer", out.Pagination)
	}
}

// TestSearchCommits_Refused_ReportsTheRefusal holds the error client-go returns
// for a refusal: a 403 is reported as GitLab's refusal.
func TestSearchCommits_Refused_ReportsTheRefusal(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := Commits(context.Background(), client, CommitsInput{ProjectID: "42", Query: "x"})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
	if !toolutil.IsHTTPStatus(err, http.StatusForbidden) {
		t.Errorf("error = %v, want GitLab's 403", err)
	}
}

// TestScopedSearches_AnswerClientGoCannotDecode_ReportClientGosDecodeFailure
// holds the scope of what search.wiki passes over: client-go failing to decode
// GitLab's answer is dropped only for that search, which reads its page from
// the captured response. Every other search sent at a project, a group or the
// whole instance, fed an answer with a key of the wrong JSON type, still fails
// with client-go's own decode error, never with the capture's and never as an
// empty page. The issue case names iid rather than id because client-go's Issue
// reads a string id as an external tracker's.
func TestScopedSearches_AnswerClientGoCannotDecode_ReportClientGosDecodeFailure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		search func(context.Context, *gitlabclient.Client) (any, error)
	}{
		{name: "commits", body: `[{"id":5}]`, search: func(ctx context.Context, client *gitlabclient.Client) (any, error) {
			return Commits(ctx, client, CommitsInput{ProjectID: "42", Query: "x"})
		}},
		{name: "code", body: `[{"startline":"x"}]`, search: func(ctx context.Context, client *gitlabclient.Client) (any, error) {
			return Code(ctx, client, CodeInput{ProjectID: "42", Query: "x"})
		}},
		{name: "merge_requests", body: `[{"id":"x"}]`, search: func(ctx context.Context, client *gitlabclient.Client) (any, error) {
			return MergeRequests(ctx, client, MergeRequestsInput{ProjectID: "42", Query: "x"})
		}},
		{name: "issues", body: `[{"iid":"x"}]`, search: func(ctx context.Context, client *gitlabclient.Client) (any, error) {
			return Issues(ctx, client, IssuesInput{ProjectID: "42", Query: "x"})
		}},
		{name: "milestones", body: `[{"id":"x"}]`, search: func(ctx context.Context, client *gitlabclient.Client) (any, error) {
			return Milestones(ctx, client, MilestonesInput{ProjectID: "42", Query: "x"})
		}},
		{name: "users", body: `[{"id":"x"}]`, search: func(ctx context.Context, client *gitlabclient.Client) (any, error) {
			return Users(ctx, client, UsersInput{ProjectID: "42", Query: "x"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tc.body)
			}))

			out, err := tc.search(context.Background(), client)
			if _, ok := errors.AsType[*json.UnmarshalTypeError](err); !ok {
				t.Fatalf("error = %v, want client-go's decode failure", err)
			}
			if strings.Contains(err.Error(), "decode the captured response") {
				t.Errorf("error = %v, want client-go's decode failure rather than the capture's", err)
			}
			if !reflect.ValueOf(out).IsZero() {
				t.Errorf("output = %+v, want none", out)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Milestones
// ---------------------------------------------------------------------------.

// TestSearchMilestones_GlobalScope verifies SearchMilestones when global scope.
func TestSearchMilestones_GlobalScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchGlobal && r.URL.Query().Get(queryScope) == "milestones" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":10,"iid":1,"title":"v1.0","state":"active",
				"web_url":"https://gitlab.example.com/-/milestones/1"
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Milestones(context.Background(), client, MilestonesInput{Query: "v1"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Milestones) != 1 {
		t.Fatalf("len(Milestones) = %d, want 1", len(out.Milestones))
	}
	if out.Milestones[0].Title != "v1.0" {
		t.Errorf(fmtTitleWant, out.Milestones[0].Title, "v1.0")
	}
}

// TestSearchMilestones_ProjectScope verifies SearchMilestones when project scope.
func TestSearchMilestones_ProjectScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchProject && r.URL.Query().Get(queryScope) == "milestones" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":11,"iid":2,"title":"v2.0","state":"active",
				"web_url":"https://gitlab.example.com/-/milestones/2","project_id":42
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Milestones(context.Background(), client, MilestonesInput{ProjectID: "42", Query: "v2"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Milestones) != 1 {
		t.Fatalf("len(Milestones) = %d, want 1", len(out.Milestones))
	}
}

// TestSearchMilestones_EmptyQuery verifies SearchMilestones when empty query.
func TestSearchMilestones_EmptyQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	_, err := Milestones(context.Background(), client, MilestonesInput{})
	if err == nil {
		t.Fatal(errExpEmptyQuery)
	}
}

// ---------------------------------------------------------------------------
// Notes (project-scoped only)
// ---------------------------------------------------------------------------.

// TestSearchNotes_ProjectScope verifies SearchNotes when project scope.
func TestSearchNotes_ProjectScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchProject && r.URL.Query().Get(queryScope) == "notes" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":55,"body":"Looks good to me","author":{"username":"reviewer"},
				"noteable_type":"Issue","noteable_id":101,"noteable_iid":5,
				"system":false,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Notes(context.Background(), client, NotesInput{ProjectID: "42", Query: "good"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Notes) != 1 {
		t.Fatalf("len(Notes) = %d, want 1", len(out.Notes))
	}
	if out.Notes[0].Author != "reviewer" {
		t.Errorf("Author = %q, want %q", out.Notes[0].Author, "reviewer")
	}
}

// TestSearchNotes_MissingProjectID verifies SearchNotes when missing project ID.
func TestSearchNotes_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	_, err := Notes(context.Background(), client, NotesInput{Query: "test"})
	if err == nil {
		t.Fatal("expected error for missing project_id, got nil")
	}
}

// TestSearchNotes_EmptyQuery verifies SearchNotes when empty query.
func TestSearchNotes_EmptyQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	_, err := Notes(context.Background(), client, NotesInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpEmptyQuery)
	}
}

// ---------------------------------------------------------------------------
// Projects
// ---------------------------------------------------------------------------.

// TestSearchProjects_GlobalScope verifies SearchProjects when global scope.
func TestSearchProjects_GlobalScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchGlobal && r.URL.Query().Get(queryScope) == "projects" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":42,"name":"my-project","path":"my-project",
				"path_with_namespace":"user/my-project","visibility":"private",
				"default_branch":"main","web_url":"https://gitlab.example.com/user/my-project"
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Projects(context.Background(), client, ProjectsInput{Query: testProjectSlug})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Projects) != 1 {
		t.Fatalf("len(Projects) = %d, want 1", len(out.Projects))
	}
	if out.Projects[0].Name != "my-project" {
		t.Errorf("Name = %q, want %q", out.Projects[0].Name, testProjectSlug)
	}
}

// TestSearchProjects_GroupScope verifies SearchProjects when group scope.
func TestSearchProjects_GroupScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchGroup && r.URL.Query().Get(queryScope) == "projects" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":99,"name":"group-proj","path":"group-proj",
				"path_with_namespace":"g/group-proj","visibility":"internal",
				"default_branch":"main","web_url":"https://gitlab.example.com/g/group-proj"
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Projects(context.Background(), client, ProjectsInput{GroupID: "7", Query: "group"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Projects) != 1 {
		t.Fatalf("len(Projects) = %d, want 1", len(out.Projects))
	}
}

// TestSearchProjects_EmptyQuery verifies SearchProjects when empty query.
func TestSearchProjects_EmptyQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	_, err := Projects(context.Background(), client, ProjectsInput{})
	if err == nil {
		t.Fatal(errExpEmptyQuery)
	}
}

// ---------------------------------------------------------------------------
// Snippets (global only)
// ---------------------------------------------------------------------------.

// TestSearchSnippets_GlobalScope verifies SearchSnippets when global scope.
func TestSearchSnippets_GlobalScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchGlobal && r.URL.Query().Get(queryScope) == "snippet_titles" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":301,"title":"My snippet","file_name":"notes.md",
				"description":"A note","visibility":"private",
				"author":{"username":"dev1"},
				"web_url":"https://gitlab.example.com/-/snippets/301",
				"raw_url":"https://gitlab.example.com/-/snippets/301/raw",
				"created_at":"2026-06-01T12:00:00Z","updated_at":"2026-06-01T12:00:00Z"
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Snippets(context.Background(), client, SnippetsInput{Query: "snippet"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Snippets) != 1 {
		t.Fatalf("len(Snippets) = %d, want 1", len(out.Snippets))
	}
	if out.Snippets[0].Title != "My snippet" {
		t.Errorf(fmtTitleWant, out.Snippets[0].Title, "My snippet")
	}
}

// TestSearchSnippets_EmptyQuery verifies SearchSnippets when empty query.
func TestSearchSnippets_EmptyQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	_, err := Snippets(context.Background(), client, SnippetsInput{})
	if err == nil {
		t.Fatal(errExpEmptyQuery)
	}
}

// ---------------------------------------------------------------------------
// Users
// ---------------------------------------------------------------------------.

// TestSearchUsers_GlobalScope verifies SearchUsers when global scope.
func TestSearchUsers_GlobalScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchGlobal && r.URL.Query().Get(queryScope) == "users" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":1,"username":"admin","name":"Admin User","state":"active",
				"avatar_url":"https://gitlab.example.com/avatar","web_url":"https://gitlab.example.com/admin"
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Users(context.Background(), client, UsersInput{Query: "admin"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Users) != 1 {
		t.Fatalf("len(Users) = %d, want 1", len(out.Users))
	}
	if out.Users[0].Username != "admin" {
		t.Errorf("Username = %q, want %q", out.Users[0].Username, "admin")
	}
}

// TestSearchUsers_ProjectScope verifies SearchUsers when project scope.
func TestSearchUsers_ProjectScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchProject && r.URL.Query().Get(queryScope) == "users" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":2,"username":"dev1","name":"Developer","state":"active",
				"avatar_url":"","web_url":"https://gitlab.example.com/dev1"
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Users(context.Background(), client, UsersInput{ProjectID: "42", Query: "dev"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Users) != 1 {
		t.Fatalf("len(Users) = %d, want 1", len(out.Users))
	}
}

// TestSearchUsers_EmptyQuery verifies SearchUsers when empty query.
func TestSearchUsers_EmptyQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	_, err := Users(context.Background(), client, UsersInput{})
	if err == nil {
		t.Fatal(errExpEmptyQuery)
	}
}

// ---------------------------------------------------------------------------
// Wiki Blobs
// ---------------------------------------------------------------------------.

// TestSearchWiki_EveryScope_PublishesTheBlobsGitLabSends holds search.wiki to
// the entity GitLab answers the wiki_blobs scope with, which is the blob code
// search answers with plus group_id (lib/api/search.rb SCOPE_ENTITY,
// lib/api/entities/blob.rb). Project scope is served by basic search, whose
// rows carry no group (group_id null) and a blob id only for a page whose file
// matched by its path; group and global scope are served by advanced search,
// which sends no id, names the group of the wiki, and answers a page of a
// group wiki with no project. client-go decodes this scope into its Wiki
// struct, which holds none of those keys, so every field used to be empty;
// the rows are read off the captured response, and the pagination headers
// still reach the output.
func TestSearchWiki_EveryScope_PublishesTheBlobsGitLabSends(t *testing.T) {
	const blobID = "dad0c4fb6e1bbbcd01e2d2b2a3c3b54e49ba8c1c"
	for _, tc := range []struct {
		name  string
		path  string
		input WikiInput
		body  string
		want  []WikiBlobOutput
	}{
		{
			name:  "project",
			path:  pathSearchProject,
			input: WikiInput{ProjectID: "42", Query: "runbook"},
			body: `[
				{"basename":"runbook","data":"# Runbook\n","path":"runbook.md","filename":"runbook.md",
				 "id":"` + blobID + `","ref":"main","startline":1,"project_id":42,"group_id":null},
				{"basename":"on-call","data":"See the runbook.\n","path":"on-call.md","filename":"on-call.md",
				 "id":null,"ref":"main","startline":3,"project_id":42,"group_id":null}
			]`,
			want: []WikiBlobOutput{
				{Basename: "runbook", Data: "# Runbook\n", Path: "runbook.md", Filename: "runbook.md", ID: blobID, Ref: "main", Startline: 1, ProjectID: 42},
				{Basename: "on-call", Data: "See the runbook.\n", Path: "on-call.md", Filename: "on-call.md", Ref: "main", Startline: 3, ProjectID: 42},
			},
		},
		{
			name:  "group",
			path:  pathSearchGroup,
			input: WikiInput{GroupID: "7", Query: "runbook"},
			body: `[
				{"basename":"./runbook","data":"# Runbook\n","path":"runbook.md","filename":"runbook.md",
				 "id":null,"ref":"4f0e1c2","startline":1,"project_id":null,"group_id":7},
				{"basename":"ops/on-call","data":"See the runbook.\n","path":"ops/on-call.md","filename":"ops/on-call.md",
				 "id":null,"ref":"9a8b7c6","startline":2,"project_id":42,"group_id":7}
			]`,
			want: []WikiBlobOutput{
				{Basename: "./runbook", Data: "# Runbook\n", Path: "runbook.md", Filename: "runbook.md", Ref: "4f0e1c2", Startline: 1, GroupID: 7},
				{Basename: "ops/on-call", Data: "See the runbook.\n", Path: "ops/on-call.md", Filename: "ops/on-call.md", Ref: "9a8b7c6", Startline: 2, ProjectID: 42, GroupID: 7},
			},
		},
		{
			name:  "global",
			path:  pathSearchGlobal,
			input: WikiInput{Query: "runbook"},
			body: `[{"basename":"./home","data":"runbook\n","path":"home.md","filename":"home.md",
				 "id":null,"ref":"1d2e3f4","startline":4,"project_id":9,"group_id":null}]`,
			want: []WikiBlobOutput{
				{Basename: "./home", Data: "runbook\n", Path: "home.md", Filename: "home.md", Ref: "1d2e3f4", Startline: 4, ProjectID: 9},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != tc.path {
					http.NotFound(w, r)
					return
				}
				testutil.AssertQueryParam(t, r, queryScope, "wiki_blobs")
				testutil.RespondJSONWithPagination(w, http.StatusOK, tc.body,
					testutil.PaginationHeaders{Page: "1", PerPage: "2", NextPage: "2"})
			}))

			out, err := Wiki(context.Background(), client, tc.input)
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if !reflect.DeepEqual(out.WikiBlobs, tc.want) {
				t.Errorf("WikiBlobs = %+v\nwant %+v", out.WikiBlobs, tc.want)
			}
			if out.Pagination.NextPage != 2 || out.Pagination.PerPage != 2 || !out.Pagination.HasMore {
				t.Errorf("Pagination = %+v, want the headers of the answer", out.Pagination)
			}
		})
	}
}

// TestSearchWiki_AnswerClientGoCannotDecode_ReadsThePageFromTheCapture holds
// that search.wiki does not depend on what client-go decoded: its Wiki struct
// is not the entity GitLab sends, and a key it declares with another type
// (title, which GitLab does not send for this scope) makes client-go fail
// the page. The page is read from the captured response all the same.
func TestSearchWiki_AnswerClientGoCannotDecode_ReadsThePageFromTheCapture(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"basename":"home","path":"home.md","title":5}]`)
	}))

	out, err := Wiki(context.Background(), client, WikiInput{ProjectID: "42", Query: "home"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if want := []WikiBlobOutput{{Basename: "home", Path: "home.md"}}; !reflect.DeepEqual(out.WikiBlobs, want) {
		t.Errorf("WikiBlobs = %+v, want %+v", out.WikiBlobs, want)
	}
}

// TestSearchWiki_AnswerNoBlobTypeHolds_ReportsTheDecodeFailure pins the other
// side: an answer client-go's Wiki struct holds and this server's blob type
// does not (a startline that is a string) is not published as an empty page.
// Decoding the capture fails, and the handler reports that failure.
func TestSearchWiki_AnswerNoBlobTypeHolds_ReportsTheDecodeFailure(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"startline":"x"}]`)
	}))

	out, err := Wiki(context.Background(), client, WikiInput{ProjectID: "42", Query: "x"})
	if err == nil {
		t.Fatal("expected the decode failure, got nil")
	}
	if !strings.Contains(err.Error(), "decode the captured response") {
		t.Errorf("error = %v, want the capture's decode failure", err)
	}
	if !reflect.ValueOf(out).IsZero() {
		t.Errorf("output = %+v, want none", out)
	}
}

// TestSearchWiki_EmptyQuery verifies SearchWiki when empty query.
func TestSearchWiki_EmptyQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	_, err := Wiki(context.Background(), client, WikiInput{})
	if err == nil {
		t.Fatal(errExpEmptyQuery)
	}
}

// TestSearchWiki_CancelledContext verifies SearchWiki when cancelled context.
func TestSearchWiki_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Wiki(ctx, client, WikiInput{Query: "test"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

const (
	// errExpected identifies the err expected constant used by this package.
	errExpected = "expected error"
	// fmtUnexpErr identifies the fmt unexp err constant used by this package.
	fmtUnexpErr = "unexpected error: %v"
	// fmtLenWant1 identifies the fmt len want 1 constant used by this package.
	fmtLenWant1 = "len=%d, want 1"
)

// ---------------------------------------------------------------------------
// searchOpts helper
// ---------------------------------------------------------------------------.

// TestSearchOpts_Defaults verifies SearchOpts when defaults.
func TestSearchOpts_Defaults(t *testing.T) {
	opts, err := searchOpts(gl.SearchOptions{}, 0, 0, "", "")
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if opts.Ref != nil {
		t.Errorf("expected nil Ref")
	}
	if opts.SearchType != nil {
		t.Errorf("expected nil SearchType")
	}
	if opts.Page != 0 {
		t.Errorf("expected Page 0, got %d", opts.Page)
	}
}

// TestSearchOpts_AllParams verifies SearchOpts when all params.
func TestSearchOpts_AllParams(t *testing.T) {
	opts, err := searchOpts(gl.SearchOptions{State: new("opened")}, 3, 50, "develop", "advanced")
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if opts.State == nil || *opts.State != "opened" {
		t.Error("expected the filters to be kept, State=opened")
	}
	if opts.Ref == nil || *opts.Ref != "develop" {
		t.Error("expected Ref=develop")
	}
	if opts.SearchType == nil || string(*opts.SearchType) != "advanced" {
		t.Error("expected SearchType=advanced")
	}
	if opts.Page != 3 {
		t.Errorf("expected Page=3, got %d", opts.Page)
	}
	if opts.PerPage != 50 {
		t.Errorf("expected PerPage=50, got %d", opts.PerPage)
	}
}

// TestSearchOpts_InvalidSearchType verifies that invalid search_type values
// fail locally with an actionable message before calling GitLab.
func TestSearchOpts_InvalidSearchType(t *testing.T) {
	opts, err := searchOpts(gl.SearchOptions{}, 0, 0, "", "semantic")
	if err == nil {
		t.Fatal("expected invalid search_type error, got nil")
	}
	if opts != nil {
		t.Fatalf("expected nil opts for invalid search_type, got %#v", opts)
	}
	if !strings.Contains(err.Error(), "invalid search_type") || !strings.Contains(err.Error(), "basic") {
		t.Fatalf("expected actionable search_type error, got: %v", err)
	}
}

// TestSearchHandlers_InvalidSearchType_ReturnValidationError verifies that every
// search handler rejects unsupported search_type values before calling GitLab.
func TestSearchHandlers_InvalidSearchType_ReturnValidationError(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{
			name: "code",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := Code(ctx, client, CodeInput{Query: "alpha", SearchType: "semantic"})
				return err
			},
		},
		{
			name: "merge requests",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := MergeRequests(ctx, client, MergeRequestsInput{Query: "alpha", SearchType: "semantic"})
				return err
			},
		},
		{
			name: "issues",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := Issues(ctx, client, IssuesInput{Query: "alpha", SearchType: "semantic"})
				return err
			},
		},
		{
			name: "commits",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := Commits(ctx, client, CommitsInput{Query: "alpha", SearchType: "semantic"})
				return err
			},
		},
		{
			name: "milestones",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := Milestones(ctx, client, MilestonesInput{Query: "alpha", SearchType: "semantic"})
				return err
			},
		},
		{
			name: "notes",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := Notes(ctx, client, NotesInput{ProjectID: "42", Query: "alpha", SearchType: "semantic"})
				return err
			},
		},
		{
			name: "projects",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := Projects(ctx, client, ProjectsInput{Query: "alpha", SearchType: "semantic"})
				return err
			},
		},
		{
			name: "snippets",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := Snippets(ctx, client, SnippetsInput{Query: "alpha", SearchType: "semantic"})
				return err
			},
		},
		{
			name: "users",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := Users(ctx, client, UsersInput{Query: "alpha", SearchType: "semantic"})
				return err
			},
		},
		{
			name: "wiki",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := Wiki(ctx, client, WikiInput{Query: "alpha", SearchType: "semantic"})
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(context.Background(), client)
			if err == nil || !strings.Contains(err.Error(), "invalid search_type") {
				t.Fatalf("handler error = %v, want invalid search_type validation error", err)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Group-scope tests (missing from search_test.go)
// ---------------------------------------------------------------------------.

// TestSearchMerge_RequestsGroupScope verifies SearchMerge when requests group scope.
func TestSearchMerge_RequestsGroupScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchGroup && r.URL.Query().Get("scope") == "merge_requests" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":5,"iid":15,"title":"Group MR","state":"opened","source_branch":"f","target_branch":"main","author":{"username":"u"}}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := MergeRequests(context.Background(), client, MergeRequestsInput{GroupID: "7", Query: "Group"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.MergeRequests) != 1 {
		t.Fatalf(fmtLenWant1, len(out.MergeRequests))
	}
}

// TestSearchIssues_GroupScope verifies SearchIssues when group scope.
func TestSearchIssues_GroupScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchGroup && r.URL.Query().Get("scope") == "issues" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"iid":1,"title":"Group Issue","state":"opened","author":{"username":"u"}}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Issues(context.Background(), client, IssuesInput{GroupID: "7", Query: "grp"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf(fmtLenWant1, len(out.Issues))
	}
}

// TestSearchCommits_GroupScope verifies SearchCommits when group scope.
func TestSearchCommits_GroupScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchGroup && r.URL.Query().Get("scope") == "commits" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":"aaa","short_id":"aaa","title":"Grp commit","author_name":"A","author_email":"a@a.com","committer_name":"A","committer_email":"a@a.com"}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Commits(context.Background(), client, CommitsInput{GroupID: "7", Query: "grp"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Commits) != 1 {
		t.Fatalf(fmtLenWant1, len(out.Commits))
	}
}

// TestSearchMilestones_GroupScope verifies SearchMilestones when group scope.
func TestSearchMilestones_GroupScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchGroup && r.URL.Query().Get("scope") == "milestones" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":20,"iid":2,"title":"v3.0","state":"active"}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Milestones(context.Background(), client, MilestonesInput{GroupID: "7", Query: "v3"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Milestones) != 1 {
		t.Fatalf(fmtLenWant1, len(out.Milestones))
	}
}

// TestSearchUsers_GroupScope verifies SearchUsers when group scope.
func TestSearchUsers_GroupScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchGroup && r.URL.Query().Get("scope") == "users" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":3,"username":"grpuser","name":"G","state":"active","avatar_url":"","web_url":"https://x/grpuser"}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Users(context.Background(), client, UsersInput{GroupID: "7", Query: "grp"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Users) != 1 {
		t.Fatalf(fmtLenWant1, len(out.Users))
	}
}

// ---------------------------------------------------------------------------
// API error tests
// ---------------------------------------------------------------------------.

// TestSearchMergeRequests_APIError verifies SearchMergeRequests when API error.
func TestSearchMergeRequests_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"500"}`)
	}))
	_, err := MergeRequests(context.Background(), client, MergeRequestsInput{ProjectID: "42", Query: "x"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestSearchCommits_APIError verifies SearchCommits when API error.
func TestSearchCommits_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"500"}`)
	}))
	_, err := Commits(context.Background(), client, CommitsInput{ProjectID: "42", Query: "x"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestSearchMilestones_APIError verifies SearchMilestones when API error.
func TestSearchMilestones_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"500"}`)
	}))
	_, err := Milestones(context.Background(), client, MilestonesInput{ProjectID: "42", Query: "x"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestSearchNotes_APIError verifies SearchNotes when API error.
func TestSearchNotes_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"500"}`)
	}))
	_, err := Notes(context.Background(), client, NotesInput{ProjectID: "42", Query: "x"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestSearchProjects_APIError verifies SearchProjects when API error.
func TestSearchProjects_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"500"}`)
	}))
	_, err := Projects(context.Background(), client, ProjectsInput{Query: "x"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestSearchSnippets_APIError verifies SearchSnippets when API error.
func TestSearchSnippets_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"500"}`)
	}))
	_, err := Snippets(context.Background(), client, SnippetsInput{Query: "x"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestSearchUsers_APIError verifies SearchUsers when API error.
func TestSearchUsers_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"500"}`)
	}))
	_, err := Users(context.Background(), client, UsersInput{Query: "x"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestSearchWiki_APIError verifies SearchWiki when API error.
func TestSearchWiki_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"500"}`)
	}))
	_, err := Wiki(context.Background(), client, WikiInput{ProjectID: "42", Query: "x"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// ---------------------------------------------------------------------------
// Canceled context tests
// ---------------------------------------------------------------------------.

// TestSearchMergeRequests_CancelledCtx verifies SearchMergeRequests when cancelled ctx.
func TestSearchMergeRequests_CancelledCtx(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := MergeRequests(ctx, client, MergeRequestsInput{Query: "x"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestSearchMilestones_CancelledCtx verifies SearchMilestones when cancelled ctx.
func TestSearchMilestones_CancelledCtx(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Milestones(ctx, client, MilestonesInput{Query: "x"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestSearchNotes_CancelledCtx verifies SearchNotes when cancelled ctx.
func TestSearchNotes_CancelledCtx(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Notes(ctx, client, NotesInput{ProjectID: "42", Query: "x"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestSearchProjects_CancelledCtx verifies SearchProjects when cancelled ctx.
func TestSearchProjects_CancelledCtx(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Projects(ctx, client, ProjectsInput{Query: "x"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestSearchSnippets_CancelledCtx verifies SearchSnippets when cancelled ctx.
func TestSearchSnippets_CancelledCtx(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Snippets(ctx, client, SnippetsInput{Query: "x"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// TestSearchUsers_CancelledCtx verifies SearchUsers when cancelled ctx.
func TestSearchUsers_CancelledCtx(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Users(ctx, client, UsersInput{Query: "x"})
	if err == nil {
		t.Fatal(errExpected)
	}
}

// ---------------------------------------------------------------------------
// Code search with Ref parameter
// ---------------------------------------------------------------------------.

// TestSearchCode_WithRef verifies SearchCode when with ref.
func TestSearchCode_WithRef(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertQueryParam(t, r, "ref", "develop")
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"basename":"f","data":"d","path":"f.go","filename":"f.go","ref":"develop","startline":1,"project_id":42}]`, defaultPagination)
	}))
	out, err := Code(context.Background(), client, CodeInput{ProjectID: "42", Query: "test", Ref: "develop"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Blobs[0].Ref != "develop" {
		t.Errorf("Ref=%q, want develop", out.Blobs[0].Ref)
	}
}

// TestSearchCommitsWikiAndCode_WithRef_SendItToAProjectSearchAlone verifies
// the ref GET /projects/:id/search declares for the commits, wiki_blobs and
// blobs scopes: a project search sends the branch or tag it was given, and
// sends no ref when none is given, so GitLab searches the default branch. The
// group and instance searches declare no ref, so one given to them is not
// sent.
func TestSearchCommitsWikiAndCode_WithRef_SendItToAProjectSearchAlone(t *testing.T) {
	cases := []struct {
		name  string
		path  string
		scope string
		ref   string
		want  string
		run   func(*gitlabclient.Client, string) error
	}{
		{name: "commits on a branch", path: pathSearchProject, scope: "commits", ref: "develop", want: "develop", run: func(client *gitlabclient.Client, ref string) error {
			_, err := Commits(context.Background(), client, CommitsInput{ProjectID: "42", Query: "fix", Ref: ref})
			return err
		}},
		{name: "commits on the default branch", path: pathSearchProject, scope: "commits", run: func(client *gitlabclient.Client, ref string) error {
			_, err := Commits(context.Background(), client, CommitsInput{ProjectID: "42", Query: "fix", Ref: ref})
			return err
		}},
		{name: "wiki on a branch", path: pathSearchProject, scope: "wiki_blobs", ref: "wiki-main", want: "wiki-main", run: func(client *gitlabclient.Client, ref string) error {
			_, err := Wiki(context.Background(), client, WikiInput{ProjectID: "42", Query: "home", Ref: ref})
			return err
		}},
		{name: "wiki on the default branch", path: pathSearchProject, scope: "wiki_blobs", run: func(client *gitlabclient.Client, ref string) error {
			_, err := Wiki(context.Background(), client, WikiInput{ProjectID: "42", Query: "home", Ref: ref})
			return err
		}},
		{name: "commits of a group", path: pathSearchGroup, scope: "commits", ref: "develop", run: func(client *gitlabclient.Client, ref string) error {
			_, err := Commits(context.Background(), client, CommitsInput{GroupID: "7", Query: "fix", Ref: ref})
			return err
		}},
		{name: "wiki of the instance", path: pathSearchGlobal, scope: "wiki_blobs", ref: "wiki-main", run: func(client *gitlabclient.Client, ref string) error {
			_, err := Wiki(context.Background(), client, WikiInput{Query: "home", Ref: ref})
			return err
		}},
		{name: "code of a group", path: pathSearchGroup, scope: scopeBlobs, ref: "feature", run: func(client *gitlabclient.Client, ref string) error {
			_, err := Code(context.Background(), client, CodeInput{GroupID: "7", Query: "main", Ref: ref})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			var sent bool
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != tc.path || r.URL.Query().Get(queryScope) != tc.scope {
					http.NotFound(w, r)
					return
				}
				got, sent = r.URL.Query().Get("ref"), r.URL.Query().Has("ref")
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`, defaultPagination)
			}))

			if err := tc.run(client, tc.ref); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if sent != (tc.want != "") || got != tc.want {
				t.Errorf("ref sent = %v as %q, want %q", sent, got, tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Notes with nil fields
// ---------------------------------------------------------------------------.

// TestSearchNotes_NilAuthorAndDates verifies SearchNotes when nil author and dates.
func TestSearchNotes_NilAuthorAndDates(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchProject && r.URL.Query().Get("scope") == "notes" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"body":"note","noteable_type":"Issue","noteable_id":10,"system":false}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Notes(context.Background(), client, NotesInput{ProjectID: "42", Query: "note"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Notes[0].Author != "" {
		t.Errorf("expected empty Author, got %q", out.Notes[0].Author)
	}
	if out.Notes[0].CreatedAt != "" {
		t.Errorf("expected empty CreatedAt, got %q", out.Notes[0].CreatedAt)
	}
}

// ---------------------------------------------------------------------------
// Snippets with nil fields and ProjectID
// ---------------------------------------------------------------------------.

// TestSearchSnippets_NilAuthorAndDates verifies SearchSnippets when nil author and dates.
func TestSearchSnippets_NilAuthorAndDates(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchGlobal && r.URL.Query().Get("scope") == "snippet_titles" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"title":"S","file_name":"f.md","description":"d","visibility":"private","web_url":"u","raw_url":"r","project_id":99}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Snippets(context.Background(), client, SnippetsInput{Query: "S"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Snippets[0].ProjectID != 99 {
		t.Errorf("ProjectID=%d, want 99", out.Snippets[0].ProjectID)
	}
	if out.Snippets[0].Author != "" {
		t.Errorf("expected empty Author")
	}
}

// ---------------------------------------------------------------------------
// Markdown formatter tests
// ---------------------------------------------------------------------------.

// onePage is the pagination of a single full page, the shape every formatter
// test below renders under.
var onePage = toolutil.PaginationOutput{TotalItems: 1, Page: 1, PerPage: 20, TotalPages: 1}

// onePageFooter is what a single-page list closes with: the pagination line
// and the guidance section carrying hints.
func onePageFooter(hints ...string) string {
	var b strings.Builder
	b.WriteString("\nPage 1 of 1 | 1 items total | 20 per page\n\n---\n\U0001F4A1 **Next steps:**\n")
	for _, hint := range hints {
		b.WriteString("- " + hint + "\n")
	}
	return b.String()
}

// TestFormatCodeMarkdown_Empty verifies that an empty code search is the one
// sentence and nothing else.
func TestFormatCodeMarkdown_Empty(t *testing.T) {
	if got, want := FormatCodeMarkdown(CodeOutput{}), "No code search results found.\n"; got != want {
		t.Errorf("empty code search:\n got %q\nwant %q", got, want)
	}
}

// TestFormatCodeMarkdown_WithResults verifies the whole render of a page of
// code search results.
func TestFormatCodeMarkdown_WithResults(t *testing.T) {
	got := FormatCodeMarkdown(CodeOutput{
		Blobs:      []BlobOutput{{Filename: "main.go", Path: "cmd/main.go", Ref: "main", Startline: 10, Data: "x := 1\n"}},
		Pagination: onePage,
	})
	want := "## Code Search Results (1)\n\n" +
		"| Project | File | Path | Ref | Start line |\n| --- | --- | --- | --- | --- |\n" +
		"| 0 | main.go | cmd/main.go | main | 10 |\n" +
		"\n### Result 1: cmd/main.go (project 0, start line 10)\n\n```\nx := 1\n```\n" +
		onePageFooter("Use action 'repository.file_get' to read a found file by its path")
	if got != want {
		t.Errorf("code search:\n got %q\nwant %q", got, want)
	}
}

// TestFormatMRsMarkdown_Empty verifies that an empty merge request search is
// the one sentence and nothing else.
func TestFormatMRsMarkdown_Empty(t *testing.T) {
	if got, want := FormatMRsMarkdown(MergeRequestsOutput{}), "No merge requests found.\n"; got != want {
		t.Errorf("empty MR search:\n got %q\nwant %q", got, want)
	}
}

// TestFormatMRsMarkdown_WithResults verifies the whole render of a page of
// merge request search results.
func TestFormatMRsMarkdown_WithResults(t *testing.T) {
	got := FormatMRsMarkdown(MergeRequestsOutput{
		MergeRequests: []mergerequests.Output{{IID: 5, Title: "Fix", State: "merged", SourceBranch: "fix", TargetBranch: "main"}},
		Pagination:    onePage,
	})
	want := "## MR Search Results (1)\n\n" +
		"| IID | Title | State | Author | Project | Source -> Target |\n| --- | --- | --- | --- | --- | --- |\n" +
		"| !5 | Fix | " + toolutil.MRStateEmoji("merged") + " merged |  |  | fix -> main |\n" +
		onePageFooter(toolutil.HintPreserveLinks,
			"Use action 'merge_request.get' to see full details, with project_id and merge_request_iid")
	if got != want {
		t.Errorf("MR search:\n got %q\nwant %q", got, want)
	}
}

// TestFormatMRsMarkdown_DraftMarked verifies that a draft merge request is
// marked as one in the title column. A draft cannot be merged, and the row
// used to read exactly like a mergeable one.
func TestFormatMRsMarkdown_DraftMarked(t *testing.T) {
	got := FormatMRsMarkdown(MergeRequestsOutput{
		MergeRequests: []mergerequests.Output{{IID: 5, Title: "Fix", State: "opened", Draft: true, SourceBranch: "fix", TargetBranch: "main"}},
		Pagination:    onePage,
	})
	want := "## MR Search Results (1)\n\n" +
		"| IID | Title | State | Author | Project | Source -> Target |\n| --- | --- | --- | --- | --- | --- |\n" +
		"| !5 | Fix " + toolutil.EmojiDraft + " | " + toolutil.MRStateEmoji("opened") + " opened |  |  | fix -> main |\n" +
		onePageFooter(toolutil.HintPreserveLinks,
			"Use action 'merge_request.get' to see full details, with project_id and merge_request_iid")
	if got != want {
		t.Errorf("draft MR search:\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// markdownForResult dispatch
// ---------------------------------------------------------------------------.

// TestMarkdownForResult_CodeOutput verifies MarkdownForResult when code output.
func TestMarkdownForResult_CodeOutput(t *testing.T) {
	result := markdownForResult(CodeOutput{})
	if result == nil {
		t.Error("expected non-nil result for CodeOutput")
	}
}

// TestMarkdownForResult_MROutput verifies MarkdownForResult when MR output.
func TestMarkdownForResult_MROutput(t *testing.T) {
	result := markdownForResult(MergeRequestsOutput{})
	if result == nil {
		t.Error("expected non-nil result for MergeRequestsOutput")
	}
}

// TestMarkdownForResult_Unknown verifies MarkdownForResult when unknown.
func TestMarkdownForResult_Unknown(t *testing.T) {
	result := markdownForResult("unknown")
	if result != nil {
		t.Error("expected nil for unknown type")
	}
}

// ---------------------------------------------------------------------------
// New formatter tests: Issues
// ---------------------------------------------------------------------------.

// TestFormatIssuesMarkdown_Empty verifies that an empty issue search is the
// one sentence and nothing else.
func TestFormatIssuesMarkdown_Empty(t *testing.T) {
	if got, want := FormatIssuesMarkdown(IssuesOutput{}), "No issues found.\n"; got != want {
		t.Errorf("empty issue search:\n got %q\nwant %q", got, want)
	}
}

// TestFormatIssuesMarkdown_WithResults verifies the whole render of a page of
// issue search results.
func TestFormatIssuesMarkdown_WithResults(t *testing.T) {
	got := FormatIssuesMarkdown(IssuesOutput{
		Issues:     []issues.BasicOutput{{IID: 3, Title: "Fix login", State: "opened", Author: &toolutil.IssueUserOutput{Username: "dev1"}, Labels: []string{"bug", "critical"}}},
		Pagination: onePage,
	})
	want := "## Issue Search Results (1)\n\n" +
		"| IID | Title | State | Author | Labels |\n| --- | --- | --- | --- | --- |\n" +
		"| #3 | Fix login | " + toolutil.IssueStateEmoji("opened") + " opened | dev1 | bug, critical |\n" +
		onePageFooter(toolutil.HintPreserveLinks,
			"Use action 'issue.get' to see full details, with project_id and issue_iid")
	if got != want {
		t.Errorf("issue search:\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// New formatter tests: Commits
// ---------------------------------------------------------------------------.

// TestFormatCommitsMarkdown_Empty verifies that an empty commit search is the
// one sentence and nothing else.
func TestFormatCommitsMarkdown_Empty(t *testing.T) {
	if got, want := FormatCommitsMarkdown(CommitsOutput{}), "No commits found.\n"; got != want {
		t.Errorf("empty commit search:\n got %q\nwant %q", got, want)
	}
}

// TestFormatCommitsMarkdown_WithResults verifies the whole render of a page of
// commit search results, with the commit date in the display form rather than
// the wire form GitLab sent.
func TestFormatCommitsMarkdown_WithResults(t *testing.T) {
	got := FormatCommitsMarkdown(CommitsOutput{
		Commits:    []commits.Output{{ShortID: "abc123", Title: "Initial commit", AuthorName: "Dev", CommittedDate: "2026-01-01T09:30:00Z"}},
		Pagination: onePage,
	})
	want := "## Commit Search Results (1)\n\n" +
		"| Short ID | Title | Author | Date |\n| --- | --- | --- | --- |\n" +
		"| abc123 | Initial commit | Dev | 1 Jan 2026 09:30 UTC |\n" +
		onePageFooter(toolutil.HintPreserveLinks,
			"Use action 'repository.commit_get' to see full commit details, with short_id")
	if got != want {
		t.Errorf("commit search:\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// New formatter tests: Milestones
// ---------------------------------------------------------------------------.

// TestFormatMilestonesMarkdown_Empty verifies that an empty milestone search
// is the one sentence and nothing else.
func TestFormatMilestonesMarkdown_Empty(t *testing.T) {
	if got, want := FormatMilestonesMarkdown(MilestonesOutput{}), "No milestones found.\n"; got != want {
		t.Errorf("empty milestone search:\n got %q\nwant %q", got, want)
	}
}

// TestFormatMilestonesMarkdown_WithResults verifies the whole render of a page
// of milestone search results, with the due date in the display form.
func TestFormatMilestonesMarkdown_WithResults(t *testing.T) {
	got := FormatMilestonesMarkdown(MilestonesOutput{
		Milestones: []milestones.Output{{IID: 1, Title: "v1.0", State: "active", DueDate: "2026-06-01"}},
		Pagination: onePage,
	})
	want := "## Milestone Search Results (1)\n\n" +
		"| IID | Title | State | Due Date |\n| --- | --- | --- | --- |\n" +
		"| 1 | v1.0 | active | 1 Jun 2026 |\n" +
		onePageFooter(toolutil.HintPreserveLinks,
			"Use action 'project.milestone_get' to see full details, with project_id and milestone_iid (the IID column)")
	if got != want {
		t.Errorf("milestone search:\n got %q\nwant %q", got, want)
	}
}

// TestFormatMilestonesMarkdown_NoDueDate verifies that a milestone with no due
// date renders the em dash rather than an empty cell.
func TestFormatMilestonesMarkdown_NoDueDate(t *testing.T) {
	got := FormatMilestonesMarkdown(MilestonesOutput{
		Milestones: []milestones.Output{{IID: 2, Title: "v2.0", State: "active"}},
		Pagination: onePage,
	})
	want := "## Milestone Search Results (1)\n\n" +
		"| IID | Title | State | Due Date |\n| --- | --- | --- | --- |\n" +
		"| 2 | v2.0 | active | \u2014 |\n" +
		onePageFooter(toolutil.HintPreserveLinks,
			"Use action 'project.milestone_get' to see full details, with project_id and milestone_iid (the IID column)")
	if got != want {
		t.Errorf("milestone search without a due date:\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// New formatter tests: Notes
// ---------------------------------------------------------------------------.

// TestFormatNotesMarkdown_Empty verifies that an empty note search is the one
// sentence and nothing else.
func TestFormatNotesMarkdown_Empty(t *testing.T) {
	if got, want := FormatNotesMarkdown(NotesOutput{}), "No note search results found.\n"; got != want {
		t.Errorf("empty note search:\n got %q\nwant %q", got, want)
	}
}

// TestFormatNotesMarkdown_WithResults verifies the whole render of a page of
// note search results. The table carries no link, so the guidance section
// carries no instruction to keep links.
func TestFormatNotesMarkdown_WithResults(t *testing.T) {
	got := FormatNotesMarkdown(NotesOutput{
		Notes:      []NoteOutput{{Author: "reviewer", NoteableType: "Issue", NoteableIID: 5, Body: "Looks good"}},
		Pagination: onePage,
	})
	want := "## Note Search Results (1)\n\n" +
		"| Author | Type | Ref | Body |\n| --- | --- | --- | --- |\n" +
		"| reviewer | Issue | #5 | Looks good |\n" +
		onePageFooter("Use `issue.note_get` or `mr_review.note_get`, whichever the note's parent is, to see the full note")
	if got != want {
		t.Errorf("note search:\n got %q\nwant %q", got, want)
	}
}

// TestFormatNotesMarkdown_AnInternalNote_SaysSoBesideItsType verifies that a
// note only project members can read is marked in the table as well as in the
// structured result. The body of a hit is quoted in the row, so a caller
// reading the table alone would otherwise repeat an internal note as if anyone
// could read it.
func TestFormatNotesMarkdown_AnInternalNote_SaysSoBesideItsType(t *testing.T) {
	got := FormatNotesMarkdown(NotesOutput{
		Notes: []NoteOutput{
			{Author: "reviewer", NoteableType: "Issue", NoteableIID: 5, Body: "Looks good", Internal: true},
			{Author: "author", NoteableType: "Issue", NoteableIID: 6, Body: "Thanks"},
		},
		Pagination: onePage,
	})
	if !strings.Contains(got, "| reviewer | Issue (internal) | #5 | Looks good |\n") {
		t.Errorf("internal note row missing its marker:\n%s", got)
	}
	if !strings.Contains(got, "| author | Issue | #6 | Thanks |\n") {
		t.Errorf("a note anyone can read is marked:\n%s", got)
	}
}

// ---------------------------------------------------------------------------
// New formatter tests: Projects
// ---------------------------------------------------------------------------.

// TestFormatProjectsMarkdown_Empty verifies that an empty project search is
// the one sentence and nothing else.
func TestFormatProjectsMarkdown_Empty(t *testing.T) {
	if got, want := FormatProjectsMarkdown(ProjectsOutput{}), "No projects found.\n"; got != want {
		t.Errorf("empty project search:\n got %q\nwant %q", got, want)
	}
}

// TestFormatProjectsMarkdown_WithResults verifies the whole render of a page
// of project search results.
func TestFormatProjectsMarkdown_WithResults(t *testing.T) {
	got := FormatProjectsMarkdown(ProjectsOutput{
		Projects:   []projects.BasicOutput{{Name: "my-project", PathWithNamespace: "user/my-project", Visibility: "private", DefaultBranch: "main"}},
		Pagination: onePage,
	})
	want := "## Project Search Results (1)\n\n" +
		"| Name | Path | Visibility | Default Branch |\n| --- | --- | --- | --- |\n" +
		"| my-project | user/my-project | private | main |\n" +
		onePageFooter(toolutil.HintPreserveLinks,
			"Use action 'project.get' to see full details, with the project path")
	if got != want {
		t.Errorf("project search:\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// New formatter tests: Snippets
// ---------------------------------------------------------------------------.

// TestFormatSnippetsMarkdown_Empty verifies that an empty snippet search is
// the one sentence and nothing else.
func TestFormatSnippetsMarkdown_Empty(t *testing.T) {
	if got, want := FormatSnippetsMarkdown(SnippetsOutput{}), "No snippets found.\n"; got != want {
		t.Errorf("empty snippet search:\n got %q\nwant %q", got, want)
	}
}

// TestFormatSnippetsMarkdown_WithResults verifies the whole render of a page
// of snippet search results.
func TestFormatSnippetsMarkdown_WithResults(t *testing.T) {
	got := FormatSnippetsMarkdown(SnippetsOutput{
		Snippets:   []SnippetOutput{{Title: "My snippet", FileName: "notes.md", Visibility: "private", Author: "dev1"}},
		Pagination: onePage,
	})
	want := "## Snippet Search Results (1)\n\n" +
		"| Title | File | Visibility | Author |\n| --- | --- | --- | --- |\n" +
		"| My snippet | notes.md | private | dev1 |\n" +
		onePageFooter(toolutil.HintPreserveLinks,
			"Use action 'snippet.get' to see full content, with snippet_id")
	if got != want {
		t.Errorf("snippet search:\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// New formatter tests: Users
// ---------------------------------------------------------------------------.

// TestFormatUsersMarkdown_Empty verifies that an empty user search is the one
// sentence and nothing else.
func TestFormatUsersMarkdown_Empty(t *testing.T) {
	if got, want := FormatUsersMarkdown(UsersOutput{}), "No users found.\n"; got != want {
		t.Errorf("empty user search:\n got %q\nwant %q", got, want)
	}
}

// TestFormatUsersMarkdown_WithResults verifies the whole render of a page of
// user search results.
func TestFormatUsersMarkdown_WithResults(t *testing.T) {
	got := FormatUsersMarkdown(UsersOutput{
		Users:      []UserOutput{{Username: "admin", Name: "Admin User", State: "active"}},
		Pagination: onePage,
	})
	want := "## User Search Results (1)\n\n" +
		"| Username | Name | State |\n| --- | --- | --- |\n" +
		"| @admin | Admin User | active |\n" +
		onePageFooter(toolutil.HintPreserveLinks,
			"Use action 'user.get' to see full profile, with user_id")
	if got != want {
		t.Errorf("user search:\n got %q\nwant %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// New formatter tests: Wiki
// ---------------------------------------------------------------------------.

// ---------------------------------------------------------------------------
// Helper tests
// ---------------------------------------------------------------------------.

// TestTruncateBody covers TruncateBody with table-driven subtests.
func TestTruncateBody(t *testing.T) {
	tests := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{"short", "hello", 10, "hello"},
		{"exact", "hello", 5, "hello"},
		{"long", "hello world", 5, "hello\u2026"},
		{"newlines", "line1\nline2", 20, "line1 line2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateBody(tt.in, tt.max)
			if got != tt.want {
				t.Errorf("truncateBody(%q, %d) = %q, want %q", tt.in, tt.max, got, tt.want)
			}
		})
	}
}

// TestNoteableRef covers NoteableRef with table-driven subtests.
func TestNoteableRef(t *testing.T) {
	tests := []struct {
		nType string
		iid   int64
		want  string
	}{
		{"Issue", 5, "#5"},
		{"MergeRequest", 10, "!10"},
		{"Commit", 0, "Commit"},
		{"Snippet", 3, "Snippet #3"},
	}
	for _, tt := range tests {
		t.Run(tt.nType, func(t *testing.T) {
			got := noteableRef(tt.nType, tt.iid)
			if got != tt.want {
				t.Errorf("noteableRef(%q, %d) = %q, want %q", tt.nType, tt.iid, got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// markdownForResult dispatch — new output types
// ---------------------------------------------------------------------------.

// TestMarkdownForResult_IssuesOutput verifies MarkdownForResult when issues output.
func TestMarkdownForResult_IssuesOutput(t *testing.T) {
	result := markdownForResult(IssuesOutput{})
	if result == nil {
		t.Error("expected non-nil result for IssuesOutput")
	}
}

// TestMarkdownForResult_CommitsOutput verifies MarkdownForResult when commits output.
func TestMarkdownForResult_CommitsOutput(t *testing.T) {
	result := markdownForResult(CommitsOutput{})
	if result == nil {
		t.Error("expected non-nil result for CommitsOutput")
	}
}

// TestMarkdownForResult_MilestonesOutput verifies MarkdownForResult when milestones output.
func TestMarkdownForResult_MilestonesOutput(t *testing.T) {
	result := markdownForResult(MilestonesOutput{})
	if result == nil {
		t.Error("expected non-nil result for MilestonesOutput")
	}
}

// TestMarkdownForResult_NotesOutput verifies MarkdownForResult when notes output.
func TestMarkdownForResult_NotesOutput(t *testing.T) {
	result := markdownForResult(NotesOutput{})
	if result == nil {
		t.Error("expected non-nil result for NotesOutput")
	}
}

// TestMarkdownForResult_ProjectsOutput verifies MarkdownForResult projects output.
func TestMarkdownForResult_ProjectsOutput(t *testing.T) {
	result := markdownForResult(ProjectsOutput{})
	if result == nil {
		t.Error("expected non-nil result for ProjectsOutput")
	}
}

// TestMarkdownForResult_SnippetsOutput verifies MarkdownForResult when snippets output.
func TestMarkdownForResult_SnippetsOutput(t *testing.T) {
	result := markdownForResult(SnippetsOutput{})
	if result == nil {
		t.Error("expected non-nil result for SnippetsOutput")
	}
}

// TestMarkdownForResult_UsersOutput verifies MarkdownForResult when users output.
func TestMarkdownForResult_UsersOutput(t *testing.T) {
	result := markdownForResult(UsersOutput{})
	if result == nil {
		t.Error("expected non-nil result for UsersOutput")
	}
}

// TestMarkdownForResult_WikiOutput verifies MarkdownForResult when wiki output.
func TestMarkdownForResult_WikiOutput(t *testing.T) {
	result := markdownForResult(WikiOutput{})
	if result == nil {
		t.Error("expected non-nil result for WikiOutput")
	}
}

// ---------------------------------------------------------------------------
// ActionSpecs tests
// ---------------------------------------------------------------------------.

// TestActionSpecs_Metadata verifies canonical metadata for search actions.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	byTool := searchSpecsByTool(t, ActionSpecs(client))

	// The ten search scopes, the GLQL query and schema, and the semantic code
	// search.
	if len(byTool) != 13 {
		t.Fatalf("len(ActionSpecs) = %d, want 13", len(byTool))
	}
	for _, spec := range byTool {
		if spec.OwnerPackage != "search" {
			t.Errorf("OwnerPackage for %s = %q, want search", spec.Name, spec.OwnerPackage)
		}
		if !spec.ReadOnly || !spec.Idempotent {
			t.Errorf("%s should be read-only and idempotent", spec.Name)
		}
	}
}

// TestRegisterMeta_NoPanic verifies RegisterMeta when no panic.
func TestRegisterMeta_NoPanic(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	registerSearchMetaForTest(t, server, client)
}

// TestActionSpecs_SearchTypeSchemaEnum verifies that every search route exposes
// search_type as a constrained enum in its input schema.
func TestActionSpecs_SearchTypeSchemaEnum(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	byTool := searchSpecsByTool(t, ActionSpecs(client))

	for _, name := range []string{
		"gitlab_search_code",
		"gitlab_search_merge_requests",
		"gitlab_search_issues",
		"gitlab_search_commits",
		"gitlab_search_milestones",
		"gitlab_search_notes",
		"gitlab_search_projects",
		"gitlab_search_snippets",
		"gitlab_search_users",
		"gitlab_search_wiki",
	} {
		t.Run(name, func(t *testing.T) {
			requireSearchTypeEnum(t, schemaMapFromAny(t, byTool[name].Route.InputSchema))
		})
	}
}

// TestActionSpecs_SearchDisambiguationUsage verifies confusing search scopes
// expose selection hints for meta and dynamic tool descriptions.
func TestActionSpecs_SearchDisambiguationUsage(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	byTool := searchSpecsByTool(t, ActionSpecs(client))

	code := byTool["gitlab_search_code"]
	if !strings.Contains(code.Usage, "file contents") || !strings.Contains(code.Usage, "Do not use for project") {
		t.Fatalf("code Usage = %q, want file-content/project distinction", code.Usage)
	}

	projects := byTool["gitlab_search_projects"]
	if !strings.Contains(projects.Usage, "fuzzy project name") || !strings.Contains(projects.Usage, "use project.get instead") || !strings.Contains(projects.Usage, "Do not use for code") {
		t.Fatalf("projects Usage = %q, want project/code distinction", projects.Usage)
	}
}

// TestActionSpecs_DiscoveryMetadata verifies every search tool carries
// non-generic discovery metadata: an action-specific Usage (not the generic
// placeholder), natural-language Aliases beyond the individual tool name,
// canonical RelatedActions, and an IndividualTool.Description in the
// "Returns: … See also: …" form (1:1 audit R-META).
func TestActionSpecs_DiscoveryMetadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	byTool := searchSpecsByTool(t, ActionSpecs(client))

	for tool, spec := range byTool {
		t.Run(tool, func(t *testing.T) {
			if spec.Usage == "" || strings.Contains(spec.Usage, "Use to execute search domain action") {
				t.Errorf("%s Usage = %q, want action-specific usage", tool, spec.Usage)
			}
			naturalAliases := 0
			for _, alias := range spec.Aliases {
				if alias != tool {
					naturalAliases++
				}
			}
			if naturalAliases == 0 {
				t.Errorf("%s Aliases = %v, want natural-language aliases", tool, spec.Aliases)
			}
			if len(spec.RelatedActions) == 0 {
				t.Errorf("%s RelatedActions empty, want canonical related actions", tool)
			}
			desc := spec.IndividualTool.Description
			if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, "See also:") {
				t.Errorf("%s Description = %q, want Returns:/See also: form", tool, desc)
			}
		})
	}
}

// TestDecorateSearchMeta_UnknownToolNoOp verifies decorateSearchMeta leaves
// options untouched when the individual tool has no entry in searchActionMeta.
func TestDecorateSearchMeta_UnknownToolNoOp(t *testing.T) {
	options := searchReadOptions("gitlab_search_unknown")
	before := options
	decorateSearchMeta(&options, "gitlab_search_unknown")

	if options.Usage != before.Usage {
		t.Errorf("Usage changed for unknown tool: %q", options.Usage)
	}
	if options.IndividualTool.Description != "" {
		t.Errorf("Description set for unknown tool: %q", options.IndividualTool.Description)
	}
	if len(options.RelatedActions) != 0 {
		t.Errorf("RelatedActions set for unknown tool: %v", options.RelatedActions)
	}
}

// TestRegisterMeta_SearchTypeActionSchemaEnum verifies that gitlab_search
// action schemas expose the same search_type enum as the individual tools.
func TestRegisterMeta_SearchTypeActionSchemaEnum(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	routes := searchActionSpecRoutes(t, client)

	for _, action := range []string{"code", "merge_requests", "issues", "commits", "milestones", "notes", "projects", "snippets", "users", "wiki"} {
		t.Run(action, func(t *testing.T) {
			schema, ok := toolutil.LookupMetaActionSchema(map[string]toolutil.ActionMap{"gitlab_search": routes}, "gitlab_search", action)
			if !ok {
				t.Fatalf("missing gitlab_search/%s schema", action)
			}
			requireSearchTypeEnum(t, schema)
		})
	}
}

// TestRegisterMeta_UsesActionSpecs verifies that gitlab_search meta routes are
// projected from the canonical ActionSpec definitions.
func TestRegisterMeta_UsesActionSpecs(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	got := searchActionSpecRoutes(t, client)
	want := ActionSpecs(client)

	if len(got) != len(want) {
		t.Fatalf("search route count = %d, want %d", len(got), len(want))
	}
	for _, spec := range want {
		t.Run(spec.Name, func(t *testing.T) {
			gotRoute, ok := got[spec.Name]
			if !ok {
				t.Fatalf("search routes missing %q", spec.Name)
			}
			if gotRoute.Destructive != spec.Route.Destructive {
				t.Fatalf("destructive = %t, want %t", gotRoute.Destructive, spec.Route.Destructive)
			}
			if !reflect.DeepEqual(gotRoute.InputSchema, spec.Route.InputSchema) {
				t.Fatal("input schema differs from ActionSpec projection")
			}
			if !reflect.DeepEqual(gotRoute.OutputSchema, spec.Route.OutputSchema) {
				t.Fatal("output schema differs from ActionSpec projection")
			}
		})
	}
}

// searchActionSpecRoutes supports search action spec routes assertions in search tests.
func searchActionSpecRoutes(t *testing.T, client *gitlabclient.Client) toolutil.ActionMap {
	t.Helper()
	routes, err := toolutil.ActionSpecsToMapWithError(ActionSpecs(client))
	if err != nil {
		t.Fatalf("ActionSpecsToMapWithError() error = %v", err)
	}
	return routes
}

// TestSearchInputSchema_UnsupportedTypePanics verifies that unsupported schema
// shapes panic with search input schema context during registration.
func TestSearchInputSchema_UnsupportedTypePanics(t *testing.T) {
	defer func() {
		recovered := recover()
		if recovered == nil {
			t.Fatal("searchInputSchema() did not panic for unsupported map key type")
		}
		if !strings.Contains(fmt.Sprint(recovered), "search input schema") {
			t.Fatalf("panic = %v, want search input schema context", recovered)
		}
	}()

	_ = searchInputSchema[unsupportedSearchSchemaInput]()
}

// TestSearchSchemaPanic_ErrorPanics verifies that searchSchemaPanic ignores nil
// errors and panics with operation context for non-nil errors.
func TestSearchSchemaPanic_ErrorPanics(t *testing.T) {
	searchSchemaPanic("noop", nil)

	defer func() {
		recovered := recover()
		if recovered == nil {
			t.Fatal("searchSchemaPanic() did not panic for non-nil error")
		}
		if !strings.Contains(fmt.Sprint(recovered), "search input schema marshal") {
			t.Fatalf("panic = %v, want operation context", recovered)
		}
	}()

	searchSchemaPanic("marshal", errors.New("boom"))
}

// schemaMapFromAny extracts schema map from any details for schema assertions.
func schemaMapFromAny(t *testing.T, raw any) map[string]any {
	t.Helper()
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	var schema map[string]any
	if unmarshalErr := json.Unmarshal(data, &schema); unmarshalErr != nil {
		t.Fatalf("unmarshal schema: %v", unmarshalErr)
	}
	return schema
}

// requireSearchTypeEnum returns search type enum test data or fails the test.
func requireSearchTypeEnum(t *testing.T, schema map[string]any) {
	t.Helper()
	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema properties missing or invalid: %#v", schema["properties"])
	}
	searchType, ok := properties["search_type"].(map[string]any)
	if !ok {
		t.Fatalf("search_type property missing or invalid: %#v", properties["search_type"])
	}
	got, ok := searchType["enum"].([]any)
	if !ok {
		t.Fatalf("search_type enum missing or invalid: %#v", searchType["enum"])
	}
	want := []any{"basic", "advanced", "zoekt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("search_type enum = %#v, want %#v", got, want)
	}
	if description := fmt.Sprint(searchType["description"]); !strings.Contains(description, "The instance must have enabled") || !strings.Contains(description, "on Free with registration features turned on. 'zoekt' is exact code search, with Premium or Ultimate") {
		t.Fatalf("search_type description lacks what the paid backends need: %q", description)
	}
}

// ---------------------------------------------------------------------------
// MCP round-trip
// ---------------------------------------------------------------------------.

// TestActionSpecs_AllSearchRoutes validates all search routes across multiple scenarios.
func TestActionSpecs_AllSearchRoutes(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scope := r.URL.Query().Get("scope")
		switch scope {
		case "blobs":
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"basename":"f","data":"d","path":"f.go","filename":"f.go","ref":"main","startline":1,"project_id":1}]`, defaultPagination)
		case "merge_requests":
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"iid":1,"title":"MR","state":"opened","source_branch":"f","target_branch":"main","author":{"username":"u"}}]`, defaultPagination)
		case "issues":
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"iid":1,"title":"Issue","state":"opened","author":{"username":"u"}}]`, defaultPagination)
		case "commits":
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":"abc","short_id":"abc","title":"Commit","author_name":"A","author_email":"a@a.com","committer_name":"A","committer_email":"a@a.com"}]`, defaultPagination)
		case "milestones":
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"iid":1,"title":"v1","state":"active"}]`, defaultPagination)
		case "notes":
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"body":"note","noteable_type":"Issue","noteable_id":10}]`, defaultPagination)
		case "projects":
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"name":"proj","path":"proj","path_with_namespace":"u/proj","visibility":"private","default_branch":"main","web_url":"https://x"}]`, defaultPagination)
		case "snippet_titles":
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"title":"Snip","file_name":"f.md","visibility":"private","web_url":"u","raw_url":"r"}]`, defaultPagination)
		case "users":
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"username":"u","name":"U","state":"active","web_url":"https://x"}]`, defaultPagination)
		case "wiki_blobs":
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"basename":"home","data":"c","path":"home.md","filename":"home.md","id":null,"ref":"main","startline":1,"project_id":1}]`, defaultPagination)
		default:
			http.NotFound(w, r)
		}
	}))
	byTool := searchSpecsByTool(t, ActionSpecs(client))

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_search_code", map[string]any{"query": "test", "project_id": "42"}},
		{"gitlab_search_merge_requests", map[string]any{"query": "test"}},
		{"gitlab_search_issues", map[string]any{"query": "test"}},
		{"gitlab_search_commits", map[string]any{"query": "test"}},
		{"gitlab_search_milestones", map[string]any{"query": "test"}},
		{"gitlab_search_notes", map[string]any{"query": "test", "project_id": "42"}},
		{"gitlab_search_projects", map[string]any{"query": "test"}},
		{"gitlab_search_snippets", map[string]any{"query": "test"}},
		{"gitlab_search_users", map[string]any{"query": "test"}},
		{"gitlab_search_wiki", map[string]any{"query": "test"}},
	}

	for _, tc := range tools {
		t.Run(tc.name, func(t *testing.T) {
			result, err := byTool[tc.name].Route.Handler(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("Route.Handler %s: %v", tc.name, err)
			}
			if result == nil {
				t.Fatalf("nil result for %s", tc.name)
			}
		})
	}
}

// searchSpecsByTool supports search specs by tool assertions in search tests.
func searchSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}

// TestMCPRound_TripMetaTool verifies MCPRound when trip meta tool.
func TestMCPRound_TripMetaTool(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"basename":"f","data":"d","path":"f.go","filename":"f.go","ref":"main","startline":1,"project_id":1}]`, defaultPagination)
	}))
	registerSearchMetaForTest(t, server, client)

	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	go server.Connect(ctx, st, nil)

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer session.Close()

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "gitlab_search",
		Arguments: map[string]any{
			"action": "code",
			"params": map[string]any{"query": "test", "project_id": "42"},
		},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if result.IsError {
		t.Error("expected no error")
	}
}

// registerSearchMetaForTest supports register search meta for test assertions in search tests.
func registerSearchMetaForTest(t *testing.T, server *mcp.Server, client *gitlabclient.Client) {
	t.Helper()
	toolutil.AddReadOnlyMetaTool(server, "gitlab_search", "Search GitLab by scope.", searchActionSpecRoutes(t, client), toolutil.IconSearch, markdownForResult)
}

// ---------------------------------------------------------------------------
// Pagination adjustment — Search API missing totals
// ---------------------------------------------------------------------------.

// noPagination simulates the GitLab Search API which returns X-Page and
// X-Per-Page but NOT X-Total or X-Total-Pages.
var noPagination = testutil.PaginationHeaders{Page: "1", PerPage: "20"}

// TestSearchProjects_PaginationAdjusted verifies that when the GitLab Search
// API does not return X-Total/X-Total-Pages headers, the handler infers
// correct TotalItems and TotalPages from the actual result count.
func TestSearchProjects_PaginationAdjusted(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchGlobal && r.URL.Query().Get("scope") == "projects" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":1,"name":"P1","path":"p1","path_with_namespace":"u/p1","visibility":"private","default_branch":"main","web_url":"https://x/p1"},
				{"id":2,"name":"P2","path":"p2","path_with_namespace":"u/p2","visibility":"public","default_branch":"main","web_url":"https://x/p2"},
				{"id":3,"name":"P3","path":"p3","path_with_namespace":"u/p3","visibility":"internal","default_branch":"develop","web_url":"https://x/p3"}
			]`, noPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Projects(context.Background(), client, ProjectsInput{Query: "P"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Projects) != 3 {
		t.Fatalf("len(Projects) = %d, want 3", len(out.Projects))
	}
	if out.Pagination.TotalItems != 3 {
		t.Errorf("TotalItems = %d, want 3", out.Pagination.TotalItems)
	}
	if out.Pagination.TotalPages != 1 {
		t.Errorf("TotalPages = %d, want 1", out.Pagination.TotalPages)
	}

	md := FormatProjectsMarkdown(out)
	if !strings.Contains(md, "Project Search Results (3)") {
		t.Errorf("expected header with count 3, got %q", md)
	}
	if strings.Contains(md, "Page 1 of 0") {
		t.Error("pagination footer should not show 'Page 1 of 0'")
	}
}

// ---------------------------------------------------------------------------
// Special character query edge cases
// ---------------------------------------------------------------------------.

// TestSearchCode_QueryWithDoubleQuotes verifies that queries containing double
// quotes (exact match syntax) are passed through correctly.
func TestSearchCode_QueryWithDoubleQuotes(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchGlobal && r.URL.Query().Get(queryScope) == scopeBlobs {
			got := r.URL.Query().Get("search")
			if got != `"func main"` {
				t.Errorf("search query = %q, want %q", got, `"func main"`)
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"basename":"main","data":"func main()","path":"main.go",
				"filename":"main.go","ref":"main","startline":1,"project_id":1
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Code(context.Background(), client, CodeInput{Query: `"func main"`})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Blobs) != 1 {
		t.Fatalf(fmtLenBlobsWant1, len(out.Blobs))
	}
}

// TestSearchCode_QueryWithSpecialSymbols verifies that queries with symbols
// like @, #, and & are handled without error.
func TestSearchCode_QueryWithSpecialSymbols(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchGlobal && r.URL.Query().Get(queryScope) == scopeBlobs {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Code(context.Background(), client, CodeInput{Query: "user@example.com #tag &ref"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Blobs) != 0 {
		t.Errorf("len(Blobs) = %d, want 0", len(out.Blobs))
	}
}

// TestSearchCode_QueryWithParenthesesAndBrackets verifies that queries with
// parentheses and brackets are handled correctly.
func TestSearchCode_QueryWithParenthesesAndBrackets(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchProject && r.URL.Query().Get(queryScope) == scopeBlobs {
			if got := r.URL.Query().Get("search"); got != "map[string]int{}" {
				t.Errorf("search query = %q, want %q", got, "map[string]int{}")
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"basename":"util","data":"map[string]int{}","path":"util.go",
				"filename":"util.go","ref":"main","startline":1,"project_id":42
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Code(context.Background(), client, CodeInput{ProjectID: "42", Query: "map[string]int{}"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Blobs) != 1 {
		t.Fatalf(fmtLenBlobsWant1, len(out.Blobs))
	}
}

// TestSearchIssues_QueryWithUnicode verifies that issue search handles
// Unicode characters in the query string.
func TestSearchIssues_QueryWithUnicode(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchGlobal && r.URL.Query().Get(queryScope) == "issues" {
			if got := r.URL.Query().Get("search"); got != "\u00e9l\u00e8ve" {
				t.Errorf("search query = %q, want the unicode query unchanged", got)
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
				"id":1,"iid":5,"title":"\u00e9l\u00e8ve probl\u00e8me","state":"opened",
				"web_url":"https://gitlab.example.com/issues/5",
				"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z",
				"labels":[],"assignees":[],"author":{"username":"alice"}
			}]`, defaultPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Issues(context.Background(), client, IssuesInput{Query: "\u00e9l\u00e8ve"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf("len(Issues) = %d, want 1", len(out.Issues))
	}
}

// TestSearchProjects_PageTwoOfSeveral_ReportsNoTotal verifies that a search
// page with a successor and a predecessor publishes no total, and that its
// Markdown says more results exist rather than counting the page as the
// whole. GitLab's search API sends neither X-Total nor X-Total-Pages, and it
// redacts rows the caller may not read after paginating, so nothing on a page
// that is not the only one measures the result: the page used to report its
// own row count as total_items and its next page as total_pages, which a
// model read as "1 of 1, page 2 of 3".
func TestSearchProjects_PageTwoOfSeveral_ReportsNoTotal(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchGlobal && r.URL.Query().Get("scope") == "projects" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":2,"name":"P2","path":"p2","path_with_namespace":"u/p2","visibility":"public","default_branch":"main","web_url":"https://x/p2"}
			]`, testutil.PaginationHeaders{Page: "2", PerPage: "1", NextPage: "3", PrevPage: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Projects(context.Background(), client, ProjectsInput{Query: "P"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination.TotalItems != 0 || out.Pagination.TotalPages != 0 {
		t.Errorf("totals = (%d items, %d pages), want (0, 0): GitLab sent none", out.Pagination.TotalItems, out.Pagination.TotalPages)
	}
	if out.Pagination.Page != 2 || !out.Pagination.HasMore {
		t.Errorf("page = %d, has_more = %v, want 2 and true", out.Pagination.Page, out.Pagination.HasMore)
	}

	md := FormatProjectsMarkdown(out)
	for _, want := range []string{"## Project Search Results (1 shown, more available)", "Page 2 | 1 per page | more pages available"} {
		t.Run("says "+want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown lacks %q:\n%s", want, md)
			}
		})
	}
	for _, unwanted := range []string{"items total", "Showing ", " of 3"} {
		t.Run("leaves out "+unwanted, func(t *testing.T) {
			if strings.Contains(md, unwanted) {
				t.Errorf("markdown states a total GitLab never sent (%q):\n%s", unwanted, md)
			}
		})
	}
}

// TestSearchProjects_LastPageOfSeveral_HeadingNamesThePage verifies that the
// last page of a longer search, which has a predecessor and no successor,
// publishes no total and that its heading does not read as one: a bare
// "(5)" over the five rows of page 2 says the search found five.
func TestSearchProjects_LastPageOfSeveral_HeadingNamesThePage(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchGlobal && r.URL.Query().Get("scope") == "projects" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":3,"name":"P3","path":"p3","path_with_namespace":"u/p3","visibility":"public","default_branch":"main","web_url":"https://x/p3"}
			]`, testutil.PaginationHeaders{Page: "2", PerPage: "1", PrevPage: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Projects(context.Background(), client, ProjectsInput{Query: "P"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination.TotalItems != 0 || out.Pagination.TotalPages != 0 || out.Pagination.HasMore {
		t.Errorf("pagination = %+v, want no totals and no more pages", out.Pagination)
	}

	md := FormatProjectsMarkdown(out)
	if !strings.Contains(md, "## Project Search Results (1 on page 2)") {
		t.Errorf("the last page's heading does not name its page:\n%s", md)
	}
	for _, unwanted := range []string{"(1)\n", "items total", "Showing "} {
		t.Run("leaves out "+unwanted, func(t *testing.T) {
			if strings.Contains(md, unwanted) {
				t.Errorf("markdown reads as a total GitLab never sent (%q):\n%s", unwanted, md)
			}
		})
	}
}

// TestFormatCodeMarkdown_MiddlePageOfSeveral verifies the whole render of a
// code search page that is neither the first nor the last: the heading counts
// the rows shown and says more are available, no summary line claims a total,
// and the footer names the page alone.
func TestFormatCodeMarkdown_MiddlePageOfSeveral(t *testing.T) {
	pag := toolutil.PaginationOutput{Page: 3, PerPage: 1, NextPage: 4, PrevPage: 2}
	toolutil.AdjustPagination(&pag, 1)
	got := FormatCodeMarkdown(CodeOutput{
		Blobs:      []BlobOutput{{Filename: "main.go", Path: "cmd/main.go", Ref: "main", Startline: 10, Data: "x := 1\n"}},
		Pagination: pag,
	})
	want := "## Code Search Results (1 shown, more available)\n\n" +
		"| Project | File | Path | Ref | Start line |\n| --- | --- | --- | --- | --- |\n" +
		"| 0 | main.go | cmd/main.go | main | 10 |\n" +
		"\n### Result 1: cmd/main.go (project 0, start line 10)\n\n```\nx := 1\n```\n" +
		"\nPage 3 | 1 per page | more pages available\n\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'repository.file_get' to read a found file by its path\n"
	if got != want {
		t.Errorf("middle code search page:\n got %q\nwant %q", got, want)
	}
}

// TestSearchCode_PaginationAdjusted verifies pagination adjustment for code
// search when the API does not return total headers.
func TestSearchCode_PaginationAdjusted(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSearchGlobal && r.URL.Query().Get("scope") == scopeBlobs {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"basename":"f","data":"d","path":"f.go","filename":"f.go","ref":"main","startline":1,"project_id":1}
			]`, noPagination)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Code(context.Background(), client, CodeInput{Query: "test"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination.TotalItems != 1 {
		t.Errorf("TotalItems = %d, want 1", out.Pagination.TotalItems)
	}
	if out.Pagination.TotalPages != 1 {
		t.Errorf("TotalPages = %d, want 1", out.Pagination.TotalPages)
	}
}

// TestWrapSearchErr_422 verifies that wrapSearchErr enriches 422 errors with
// a query-syntax hint instead of using the generic WrapErrWithMessage fallback.
func TestWrapSearchErr_422(t *testing.T) {
	glErr := &gl.ErrorResponse{
		Response: &http.Response{StatusCode: http.StatusUnprocessableEntity, Request: searchRequest()},
		Message:  "invalid query syntax",
	}
	err := wrapSearchErr("search_code", glErr)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "query format") {
		t.Errorf("expected 422 hint about query format, got: %v", err)
	}
}

// TestWrapSearchErr_400 verifies that bad request errors include guidance for
// unsupported or disabled search_type backends.
func TestWrapSearchErr_400(t *testing.T) {
	glErr := &gl.ErrorResponse{
		Response: &http.Response{StatusCode: http.StatusBadRequest, Request: searchRequest()},
		Message:  "search_type is not supported",
	}
	err := wrapSearchErr("search_code", glErr)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "search_type") || !strings.Contains(err.Error(), "backend") {
		t.Errorf("expected 400 hint about search_type backend availability, got: %v", err)
	}
}

// searchRequest is the request client-go records on a search's response
// error. A response without it is no shape client-go builds, and its Error()
// would dereference the missing request: on Windows that nil dereference is a
// hardware exception, which can kill the test binary (issue 467).
func searchRequest() *http.Request {
	return &http.Request{
		Method: http.MethodGet,
		URL:    &url.URL{Scheme: "https", Host: "gitlab.example.com", Path: pathSearchGlobal},
	}
}

// TestMergeRequests_SentKeys_ReachEveryResult verifies a merge request search
// result carries the keys lib/api/entities/merge_request_basic.rb sends and no
// client-go merge request struct declares. The result type is the one the merge
// request domain publishes, so leaving them empty here would put schema fields
// in front of a model that this handler alone never fills (ADR-0021).
func TestMergeRequests_SentKeys_ReachEveryResult(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchGlobal {
			testutil.RespondJSON(w, http.StatusOK, `[{
				"id":100,"iid":1,"project_id":42,"title":"Add login","state":"opened",
				"approvals_before_merge":3,"merge_status":"can_be_merged",
				"reference":"!1","work_in_progress":true
			}]`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := MergeRequests(context.Background(), client, MergeRequestsInput{Query: "login"})
	if err != nil {
		t.Fatalf("MergeRequests() unexpected error: %v", err)
	}
	if len(out.MergeRequests) != 1 {
		t.Fatalf("MergeRequests() returned %d results, want 1", len(out.MergeRequests))
	}
	row := out.MergeRequests[0]
	if row.ApprovalsBeforeMerge == nil || *row.ApprovalsBeforeMerge != 3 {
		t.Errorf("ApprovalsBeforeMerge = %v, want 3", row.ApprovalsBeforeMerge)
	}
	if row.MergeStatus != "can_be_merged" || row.Reference != "!1" || !row.WorkInProgress {
		t.Errorf("captured keys = %q/%q/%t, want can_be_merged/!1/true", row.MergeStatus, row.Reference, row.WorkInProgress)
	}
}

// TestMergeRequests_UndecodableBody_IsTheOperationError verifies a captured
// body the extra shape cannot decode is returned as the handler's error rather
// than dropped.
func TestMergeRequests_UndecodableBody_IsTheOperationError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathSearchGlobal {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"merge_status":7}]`)
			return
		}
		http.NotFound(w, r)
	}))
	if _, err := MergeRequests(context.Background(), client, MergeRequestsInput{Query: "login"}); err == nil {
		t.Fatal("error = nil, want the undecodable captured body reported")
	}
}

// TestDecorateSearchMeta_EmptyEntry_LeavesEveryOptionAlone verifies each of the
// five metadata fields is copied only when the entry supplies it. Every entry
// in the real table fills all five, so nothing else can reach the other side of
// those five guards, and a search action added with partial metadata would
// otherwise silently lose whatever the generic options already carried.
func TestDecorateSearchMeta_EmptyEntry_LeavesEveryOptionAlone(t *testing.T) {
	const probe = "gitlab_search_meta_probe"
	searchActionMeta[probe] = searchActionMetaEntry{}
	t.Cleanup(func() { delete(searchActionMeta, probe) })

	options := toolutil.ActionSpecOptions{
		Usage:          "generic usage",
		Aliases:        []string{"generic alias"},
		Tags:           []string{"generic tag"},
		RelatedActions: []string{"generic.related"},
	}
	options.IndividualTool.Description = "generic description"
	decorateSearchMeta(&options, probe)

	if options.Usage != "generic usage" || options.IndividualTool.Description != "generic description" {
		t.Errorf("usage/description = %q/%q, want the generic ones untouched", options.Usage, options.IndividualTool.Description)
	}
	if len(options.Aliases) != 1 || len(options.Tags) != 1 || len(options.RelatedActions) != 1 {
		t.Errorf("aliases/tags/related = %v/%v/%v, want each left as it was",
			options.Aliases, options.Tags, options.RelatedActions)
	}
}

// TestDecorateSearchMeta_UnknownTool_IsANoOp verifies a tool the table does not
// name keeps the generic options, which is the early return the five guards sit
// behind.
func TestDecorateSearchMeta_UnknownTool_IsANoOp(t *testing.T) {
	options := toolutil.ActionSpecOptions{Usage: "generic usage"}
	decorateSearchMeta(&options, "gitlab_search_not_in_the_table")
	if options.Usage != "generic usage" {
		t.Errorf("Usage = %q, want the generic one untouched", options.Usage)
	}
}

// TestSearchInputSchema_WithoutSearchType_LeavesTheSchemaAlone verifies the
// schema builder decorates search_type only where the input type has one. Every
// search input embeds TypeInput today, so this guard is what keeps one that
// does not from being handed a nil property to write through.
func TestSearchInputSchema_WithoutSearchType_LeavesTheSchemaAlone(t *testing.T) {
	type noSearchType struct {
		Query string `json:"query"`
	}
	schema := searchInputSchema[noSearchType]()
	if schema == nil {
		t.Fatal("searchInputSchema() = nil, want a schema")
	}
	if _, found := schema.Properties["search_type"]; found {
		t.Errorf("schema carries search_type for a type that has no such field")
	}
}

// TestUsersAndWiki_ScopedSearches_ReachTheScopedPath verifies the project and
// group branches of the two handlers that build their own scope switch rather
// than going through runScopedSearch. Nothing drove either branch before, so a
// scoped user or wiki search could have been sent to the global endpoint and no
// test would have said so.
func TestUsersAndWiki_ScopedSearches_ReachTheScopedPath(t *testing.T) {
	tests := []struct {
		name  string
		scope string
		path  string
		body  string
		call  func(*gitlabclient.Client) (int, error)
	}{
		{"users/project", "users", pathSearchProject, `[{"id":1,"username":"alice"}]`, func(c *gitlabclient.Client) (int, error) {
			out, err := Users(context.Background(), c, UsersInput{ProjectID: "42", Query: "alice"})
			return len(out.Users), err
		}},
		{"users/group", "users", pathSearchGroup, `[{"id":1,"username":"alice"}]`, func(c *gitlabclient.Client) (int, error) {
			out, err := Users(context.Background(), c, UsersInput{GroupID: "7", Query: "alice"})
			return len(out.Users), err
		}},
		{"wiki/project", "wiki_blobs", pathSearchProject, `[{"basename":"home","path":"home.md"}]`, func(c *gitlabclient.Client) (int, error) {
			out, err := Wiki(context.Background(), c, WikiInput{ProjectID: "42", Query: "home"})
			return len(out.WikiBlobs), err
		}},
		{"wiki/group", "wiki_blobs", pathSearchGroup, `[{"basename":"home","path":"home.md"}]`, func(c *gitlabclient.Client) (int, error) {
			out, err := Wiki(context.Background(), c, WikiInput{GroupID: "7", Query: "home"})
			return len(out.WikiBlobs), err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == tt.path && r.URL.Query().Get(queryScope) == tt.scope {
					testutil.RespondJSON(w, http.StatusOK, tt.body)
					return
				}
				t.Errorf("request went to %s (scope %q), want %s (scope %q)",
					r.URL.Path, r.URL.Query().Get(queryScope), tt.path, tt.scope)
				testutil.RespondJSON(w, http.StatusOK, "[]")
			}))
			got, err := tt.call(client)
			if err != nil {
				t.Fatalf("%s unexpected error: %v", tt.name, err)
			}
			if got != 1 {
				t.Errorf("%s returned %d results, want 1", tt.name, got)
			}
		})
	}
}

// TestSnippets_AuthorAndTimestamps_AreCopiedOnlyWhenSent verifies the snippet
// converter copies the author and the two timestamps only where GitLab sent
// them: a snippet whose author account is gone carries an empty username, and
// the guards are what keep that from reaching the surface as a blank
// attribution and a zero-valued date. Both sides are driven, since a guard that
// only ever sees one of them is a guard nothing has tested.
func TestSnippets_AuthorAndTimestamps_AreCopiedOnlyWhenSent(t *testing.T) {
	tests := []struct {
		name          string
		body          string
		wantAuthor    string
		wantTimestamp bool
	}{
		{
			name: "sent",
			body: `[{"id":9,"title":"scratch","file_name":"scratch.sh","author":{"username":"alice"},` +
				`"created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-16T10:00:00Z"}]`,
			wantAuthor: "alice", wantTimestamp: true,
		},
		{
			name: "absent",
			body: `[{"id":9,"title":"scratch","file_name":"scratch.sh"}]`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == pathSearchGlobal && r.URL.Query().Get(queryScope) == "snippet_titles" {
					testutil.RespondJSON(w, http.StatusOK, tt.body)
					return
				}
				http.NotFound(w, r)
			}))
			out, err := Snippets(context.Background(), client, SnippetsInput{Query: "scratch"})
			if err != nil {
				t.Fatalf("Snippets() unexpected error: %v", err)
			}
			if len(out.Snippets) != 1 {
				t.Fatalf("Snippets() returned %d snippets, want 1", len(out.Snippets))
			}
			snippet := out.Snippets[0]
			if snippet.Author != tt.wantAuthor {
				t.Errorf("Author = %q, want %q", snippet.Author, tt.wantAuthor)
			}
			if (snippet.CreatedAt != "" && snippet.UpdatedAt != "") != tt.wantTimestamp {
				t.Errorf("timestamps = %q/%q, want them set: %t", snippet.CreatedAt, snippet.UpdatedAt, tt.wantTimestamp)
			}
			if snippet.Title != "scratch" {
				t.Errorf("Title = %q, want the snippet's own title", snippet.Title)
			}
		})
	}
}

// TestSearchActionSpecs_MetaTags_ReachTheSpec verifies the tags half of
// decorateSearchMeta actually lands on the built spec. The five metadata copies
// sit behind five guards and only this one had nothing asserting the value on
// the far side, so a spec that silently lost its tags would still have passed.
func TestSearchActionSpecs_MetaTags_ReachTheSpec(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	const tool = "gitlab_search_users"
	want := searchActionMeta[tool].tags
	if len(want) == 0 {
		t.Fatalf("searchActionMeta[%q] declares no tags; pick a tool that does", tool)
	}
	var found *toolutil.ActionSpec
	for _, spec := range ActionSpecs(client) {
		if spec.IndividualTool.Name == tool {
			found = &spec
			break
		}
	}
	if found == nil {
		t.Fatalf("no action spec registers %q", tool)
	}
	for _, tag := range want {
		if !slices.Contains(found.Tags, tag) {
			t.Errorf("spec tags = %v, want them to carry %q from the metadata table", found.Tags, tag)
		}
	}
}

// TestMergeRequests_EmbeddedUsers_ArePublishedWhole pins that the users a
// merge request search result embeds, which GitLab renders with UserBasic and
// with MergeRequestAuthor for the author, carry the public_email and locked
// client-go's BasicUser does not model, and the author the bot it adds, at
// every scope the search runs at.
func TestMergeRequests_EmbeddedUsers_ArePublishedWhole(t *testing.T) {
	user := testutil.EmbeddedUserJSON
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":2,"project_id":42,"title":"Fix","author":`+user+`,"assignees":[`+user+`]}]`)
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "global", Users: 2, Bots: 1, Call: func() (any, error) {
			return MergeRequests(t.Context(), client, MergeRequestsInput{Query: "Fix"})
		}},
		{Name: "group", Users: 2, Bots: 1, Call: func() (any, error) {
			return MergeRequests(t.Context(), client, MergeRequestsInput{GroupID: "3", Query: "Fix"})
		}},
		{Name: "project", Users: 2, Bots: 1, Call: func() (any, error) {
			return MergeRequests(t.Context(), client, MergeRequestsInput{ProjectID: "42", Query: "Fix"})
		}},
	})
}

// TestIssues_EmbeddedUsers_ArePublishedWhole pins that the author and
// assignees of an issue search result, which GitLab renders with UserBasic,
// carry the public_email and locked client-go's IssueAuthor and IssueAssignee
// do not model.
func TestIssues_EmbeddedUsers_ArePublishedWhole(t *testing.T) {
	user := testutil.EmbeddedUserJSON
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":3,"project_id":42,"title":"t","author":`+user+`,"assignees":[`+user+`]}]`)
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "issues", Users: 2, Call: func() (any, error) { return Issues(t.Context(), client, IssuesInput{Query: "t"}) }},
	})
}

// TestIssues_ReadsTheBasicIssueKeysOffTheCapture verifies the issue search
// answers with the basic issue entity, its three keys client-go does not
// model read from the captured page, and that a page those keys do not decode
// from is an error rather than rows with the keys dropped.
func TestIssues_ReadsTheBasicIssueKeysOffTheCapture(t *testing.T) {
	serve := func(body string) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
	}
	out, err := Issues(context.Background(), serve(`[{"id":1,"iid":3,"title":"t","type":"INCIDENT"}]`), IssuesInput{Query: "t"})
	if err != nil {
		t.Fatalf("Issues() error = %v", err)
	}
	if len(out.Issues) != 1 || out.Issues[0].Type != "INCIDENT" {
		t.Errorf("issues = %+v, want the captured type on the row", out.Issues)
	}
	if _, err = Issues(context.Background(), serve(`[{"id":1,"iid":3,"type":9}]`), IssuesInput{Query: "t"}); err == nil {
		t.Error("Issues() succeeded on a page whose type is not a string")
	}
}

// TestSearchHandlers_EveryConvertedField_ComesFromItsOwnKey drives the five
// handlers whose result row this package converts by hand and compares the
// whole row with the one the fixture describes. No two values in a fixture
// agree, so a converter that reads a neighboring key produces a different row.
// Neither gate sees this class: a straight-line assignment has no branch to
// flip and no condition to evaluate, and each of these rows had exactly one
// field read back, so blanking any of the other fields left the suite green.
func TestSearchHandlers_EveryConvertedField_ComesFromItsOwnKey(t *testing.T) {
	tests := []struct {
		name  string
		scope string
		path  string
		body  string
		call  func(*gitlabclient.Client) (any, error)
		want  any
	}{
		{
			name:  "code",
			scope: scopeBlobs,
			path:  pathSearchGlobal,
			body: `[{"basename":"handler","data":"func Handler() {}","path":"internal/api/handler.go",` +
				`"filename":"handler.go","ref":"release-18-4","startline":12,"project_id":77}]`,
			call: func(c *gitlabclient.Client) (any, error) {
				out, err := Code(context.Background(), c, CodeInput{Query: "Handler"})
				return out.Blobs, err
			},
			want: []BlobOutput{{
				Basename: "handler", Data: "func Handler() {}", Path: "internal/api/handler.go",
				Filename: "handler.go", Ref: "release-18-4", Startline: 12, ProjectID: 77,
			}},
		},
		{
			name:  "notes",
			scope: "notes",
			path:  pathSearchProject,
			body: `[{"id":31,"body":"needs a changelog entry","noteable_type":"MergeRequest",` +
				`"noteable_id":44,"noteable_iid":8,"system":true,"internal":true,"author":{"username":"reviewer-a"},` +
				`"created_at":"2026-02-03T09:00:00Z","updated_at":"2026-02-04T11:30:00Z"}]`,
			call: func(c *gitlabclient.Client) (any, error) {
				out, err := Notes(context.Background(), c, NotesInput{ProjectID: "42", Query: "changelog"})
				return out.Notes, err
			},
			want: []NoteOutput{{
				ID: 31, Body: "needs a changelog entry", Author: "reviewer-a",
				CreatedAt: "2026-02-03T09:00:00Z", UpdatedAt: "2026-02-04T11:30:00Z",
				NoteableType: "MergeRequest", NoteableID: 44, NoteableIID: 8, System: true, Internal: true,
			}},
		},
		{
			name:  "snippets",
			scope: "snippet_titles",
			path:  pathSearchGlobal,
			body: `[{"id":52,"title":"deploy notes","file_name":"deploy.md",` +
				`"description":"how the tap is pushed","visibility":"internal",` +
				`"author":{"username":"maintainer-b"},"web_url":"https://gl.example/-/snippets/52",` +
				`"raw_url":"https://gl.example/-/snippets/52/raw","project_id":91,` +
				`"created_at":"2026-03-05T08:00:00Z","updated_at":"2026-03-06T12:45:00Z"}]`,
			call: func(c *gitlabclient.Client) (any, error) {
				out, err := Snippets(context.Background(), c, SnippetsInput{Query: "deploy"})
				return out.Snippets, err
			},
			want: []SnippetOutput{{
				ID: 52, Title: "deploy notes", FileName: "deploy.md",
				Description: "how the tap is pushed", Visibility: "internal", Author: "maintainer-b",
				WebURL:    "https://gl.example/-/snippets/52",
				RawURL:    "https://gl.example/-/snippets/52/raw",
				ProjectID: 91, CreatedAt: "2026-03-05T08:00:00Z", UpdatedAt: "2026-03-06T12:45:00Z",
			}},
		},
		{
			name:  "users",
			scope: "users",
			path:  pathSearchGlobal,
			body: `[{"id":63,"username":"octo","name":"Octo Cat","state":"blocked",` +
				`"avatar_url":"https://gl.example/uploads/avatar/63.png","web_url":"https://gl.example/octo"}]`,
			call: func(c *gitlabclient.Client) (any, error) {
				out, err := Users(context.Background(), c, UsersInput{Query: "octo"})
				return out.Users, err
			},
			want: []UserOutput{{
				ID: 63, Username: "octo", Name: "Octo Cat", State: "blocked",
				AvatarURL: "https://gl.example/uploads/avatar/63.png", WebURL: "https://gl.example/octo",
			}},
		},
		{
			name:  "wiki",
			scope: "wiki_blobs",
			path:  pathSearchGlobal,
			body: `[{"basename":"runbooks/./on-call","data":"page the duty engineer","path":"runbooks/on-call.adoc",` +
				`"filename":"runbooks/on-call.asciidoc","id":"0a1b2c3d","ref":"wiki-main","startline":7,` +
				`"project_id":31,"group_id":5}]`,
			call: func(c *gitlabclient.Client) (any, error) {
				out, err := Wiki(context.Background(), c, WikiInput{Query: "on-call"})
				return out.WikiBlobs, err
			},
			want: []WikiBlobOutput{{
				Basename: "runbooks/./on-call", Data: "page the duty engineer", Path: "runbooks/on-call.adoc",
				Filename: "runbooks/on-call.asciidoc", ID: "0a1b2c3d", Ref: "wiki-main", Startline: 7,
				ProjectID: 31, GroupID: 5,
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == tt.path && r.URL.Query().Get(queryScope) == tt.scope {
					testutil.RespondJSONWithPagination(w, http.StatusOK, tt.body, defaultPagination)
					return
				}
				t.Errorf("request went to %s (scope %q), want %s (scope %q)",
					r.URL.Path, r.URL.Query().Get(queryScope), tt.path, tt.scope)
				testutil.RespondJSON(w, http.StatusOK, "[]")
			}))
			got, err := tt.call(client)
			if err != nil {
				t.Fatalf("%s handler error = %v", tt.name, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s rows = %+v, want %+v", tt.name, got, tt.want)
			}
		})
	}
}
