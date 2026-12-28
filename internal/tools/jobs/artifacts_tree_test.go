// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// artifacts_tree_test.go covers job.artifacts_tree: the route it sends with
// the project path as one escaped segment, the query it carries and leaves
// out, the entries it answers with a directory's absent size, the pagination
// the headers carry, the refusals and their hint, the context its request
// carries, and the table its Markdown formatter writes.
package jobs

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// pathArtifactsTree is the listing of job 100's archive in project 42.
	pathArtifactsTree = "/api/v4/projects/42/jobs/100/artifacts/tree"
	// artifactsTreeJSON is a page as GitLab's JobArtifactEntry entity sends
	// it: a directory, with no size, and a file.
	artifactsTreeJSON = `[` +
		`{"name":"reports","path":"coverage/reports/","type":"directory","mode":"040755"},` +
		`{"name":"index.html","path":"coverage/index.html","type":"file","size":12345,"mode":"100644"}` +
		`]`
)

// TestArtifactsTree_Success_SendsTheQueryAndReadsTheEntries holds the listing
// to every param the route declares that the caller set, the two entry kinds
// it answers, and the pagination the headers carry.
func TestArtifactsTree_Success_SendsTheQueryAndReadsTheEntries(t *testing.T) {
	var query map[string]string
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+pathArtifactsTree, func(w http.ResponseWriter, r *http.Request) {
		query = map[string]string{}
		for key := range r.URL.Query() {
			query[key] = r.URL.Query().Get(key)
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, artifactsTreeJSON,
			testutil.PaginationHeaders{Page: "2", PerPage: "2", Total: "5", TotalPages: "3", NextPage: "3", PrevPage: "1"})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ArtifactsTree(t.Context(), client, ArtifactsTreeInput{
		ProjectID: "42", JobID: 100, Path: "coverage", Recursive: true,
		Page: 2, PerPage: 2,
	})
	if err != nil {
		t.Fatalf("ArtifactsTree() error: %v", err)
	}
	want := map[string]string{"path": "coverage", "recursive": "true", "page": "2", "per_page": "2"}
	if !maps.Equal(query, want) {
		t.Errorf("query = %v, want exactly %v", query, want)
	}
	if out.JobID != 100 || len(out.Entries) != 2 {
		t.Fatalf("out = %+v, want job 100 with two entries", out)
	}
	dir, file := out.Entries[0], out.Entries[1]
	if dir.Name != "reports" || dir.Path != "coverage/reports/" || dir.Type != "directory" || dir.Size != nil || dir.Mode != "040755" {
		t.Errorf("directory entry = %+v, want coverage/reports/ with no size", dir)
	}
	if file.Name != "index.html" || file.Path != "coverage/index.html" || file.Type != "file" || file.Size == nil || *file.Size != 12345 || file.Mode != "100644" {
		t.Errorf("file entry = %+v, want coverage/index.html of 12345 bytes", file)
	}
	if out.Pagination.Page != 2 || out.Pagination.NextPage != 3 || out.Pagination.TotalItems != 5 {
		t.Errorf("Pagination = %+v, want page 2 of 3 with 3 next and 5 in all", out.Pagination)
	}
}

// TestArtifactsTree_NoOptions_SendsNoQuery holds the listing to leaving every
// optional param to GitLab's default, recursive included, when the caller
// names none, and to answering an empty archive with an empty list rather
// than null.
func TestArtifactsTree_NoOptions_SendsNoQuery(t *testing.T) {
	var rawQuery, gotPath string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawQuery = r.URL.RawQuery
		gotPath = r.URL.EscapedPath()
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	out, err := ArtifactsTree(t.Context(), client, ArtifactsTreeInput{ProjectID: "group/project", JobID: 100})
	if err != nil {
		t.Fatalf("ArtifactsTree() error: %v", err)
	}
	if rawQuery != "" {
		t.Errorf("query = %q, want none", rawQuery)
	}
	if want := "/api/v4/projects/group%2Fproject/jobs/100/artifacts/tree"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	if out.Entries == nil || len(out.Entries) != 0 {
		t.Errorf("Entries = %#v, want an empty, non-nil list", out.Entries)
	}
}

// TestArtifactsTree_InvalidInput_SendsNothing holds the listing to refusing
// an input without its project or job before any request is made.
func TestArtifactsTree_InvalidInput_SendsNothing(t *testing.T) {
	tests := []struct {
		name     string
		input    ArtifactsTreeInput
		wantText string
	}{
		{"without project", ArtifactsTreeInput{JobID: 100}, "project_id"},
		{"without job", ArtifactsTreeInput{ProjectID: "42"}, "job_id"},
		{"with a negative job", ArtifactsTreeInput{ProjectID: "42", JobID: -1}, "job_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))
			_, err := ArtifactsTree(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Errorf("error = %v, want one naming %s", err, tt.wantText)
			}
			if n := requests.Load(); n != 0 {
				t.Errorf("requests = %d, want none before the input is valid", n)
			}
		})
	}
}

// TestArtifactsTree_Refusals_CarryTheirHint holds a 404, which GitLab answers
// for a job with no artifacts, an archive without metadata and a path that is
// no directory, to the hint naming the three, and any other refusal to the
// operation's own error without it.
func TestArtifactsTree_Refusals_CarryTheirHint(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		message  string
		wantHint bool
	}{
		{"artifacts gone", http.StatusNotFound, `{"message":"404 Artifacts Not Found"}`, true},
		{"no metadata", http.StatusNotFound, `{"message":"404 Artifacts metadata Not Found"}`, true},
		{"no such directory", http.StatusNotFound, `{"message":"404 Path Not Found"}`, true},
		{"forbidden", http.StatusForbidden, `{"message":"403 Forbidden"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.message)
			}))
			_, err := ArtifactsTree(t.Context(), client, ArtifactsTreeInput{ProjectID: "42", JobID: 100})
			if err == nil || !strings.Contains(err.Error(), "jobArtifactsTree") {
				t.Fatalf("error = %v, want the jobArtifactsTree refusal", err)
			}
			if got := strings.Contains(err.Error(), "metadata GitLab browses it by"); got != tt.wantHint {
				t.Errorf("error = %v, carries the 404 hint = %v, want %v", err, got, tt.wantHint)
			}
		})
	}
}

// TestArtifactsTree_UndecodableAnswer_IsAnError holds a body that is no list
// of entries to an error rather than an empty listing.
func TestArtifactsTree_UndecodableAnswer_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"message":"not a list"}`)
	}))
	if _, err := ArtifactsTree(t.Context(), client, ArtifactsTreeInput{ProjectID: "42", JobID: 100}); err == nil {
		t.Error("error = nil for an answer that is no list of entries, want the decode failure")
	}
}

// TestArtifactsTree_NullAnswer_IsAnEmptyListing holds a null body to the empty
// list an archive with nothing under the path answers with.
func TestArtifactsTree_NullAnswer_IsAnEmptyListing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `null`)
	}))
	out, err := ArtifactsTree(t.Context(), client, ArtifactsTreeInput{ProjectID: "42", JobID: 100})
	if err != nil || out.Entries == nil || len(out.Entries) != 0 {
		t.Errorf("entries = %#v (error %v), want an empty list", out.Entries, err)
	}
}

// TestArtifactsTree_Request_CarriesTheHandlersContext proves the request
// carries the caller's context: the context ends when the request reaches the
// mock, so the handler returns context.Canceled only if it was sent with it.
func TestArtifactsTree_Request_CarriesTheHandlersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, artifactsTreeJSON)
	})
	if _, err := ArtifactsTree(ctx, client, ArtifactsTreeInput{ProjectID: "42", JobID: 100}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
	}
}

// TestArtifactsTree_RequestNotBuilt_IsReportedAndSendsNothing holds a listing
// whose request could not be built to that error. No input makes it fail: the
// path is a number and an escaped segment, and the query two plain values.
func TestArtifactsTree_RequestNotBuilt_IsReportedAndSendsNothing(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := ArtifactsTree(t.Context(), client, ArtifactsTreeInput{ProjectID: "g/p", JobID: 100})
	refused.AssertOnly(t, err, http.MethodGet, "/api/v4/projects/g%2Fp/jobs/100/artifacts/tree")
}

// TestArtifactsTree_CancelledContext_SendsNothing holds the listing to
// returning the caller's cancellation before it builds a request.
func TestArtifactsTree_CancelledContext_SendsNothing(t *testing.T) {
	var requests atomic.Int32
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ArtifactsTree(ctx, client, ArtifactsTreeInput{ProjectID: "42", JobID: 100}); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("requests = %d, want none", n)
	}
}

// TestFormatArtifactsTreeMarkdown_Table holds the table to one row per entry
// with a directory's size cell empty, every archive-authored cell escaped so
// a pipe in a file name cannot split its row, and the two next steps.
func TestFormatArtifactsTreeMarkdown_Table(t *testing.T) {
	size := int64(7)
	got := FormatArtifactsTreeMarkdown(ArtifactsTreeOutput{
		JobID: 100,
		Entries: []ArtifactEntryOutput{
			{Name: "out", Path: "out/", Type: "directory", Mode: "040755"},
			{Name: "a|b.txt", Path: "out/a|b.txt", Type: "file", Size: &size, Mode: "100644"},
		},
		Pagination: toolutil.PaginationOutput{Page: 1, PerPage: 20, TotalItems: 2, TotalPages: 1},
	})
	var missing []string
	for _, want := range []string{
		"Job #100 Artifact Entries",
		"| Path | Type | Size (bytes) | Mode |",
		"| out/ | directory |  | 040755 |",
		"| 7 | 100644 |",
		"job.download_single_artifact",
		"job.artifacts_tree",
	} {
		if !strings.Contains(got, want) {
			missing = append(missing, want)
		}
	}
	if len(missing) > 0 {
		t.Errorf("FormatArtifactsTreeMarkdown() missing %q in:\n%s", missing, got)
	}
	if strings.Contains(got, "out/a|b.txt") {
		t.Errorf("FormatArtifactsTreeMarkdown() wrote the pipe of a file name unescaped:\n%s", got)
	}
}

// TestFormatArtifactsTreeMarkdown_Empty holds an empty page to the empty
// message alone.
func TestFormatArtifactsTreeMarkdown_Empty(t *testing.T) {
	if got, want := FormatArtifactsTreeMarkdown(ArtifactsTreeOutput{JobID: 100, Entries: []ArtifactEntryOutput{}}), "No artifact entries found.\n"; got != want {
		t.Errorf("FormatArtifactsTreeMarkdown(empty) = %q, want %q", got, want)
	}
}
