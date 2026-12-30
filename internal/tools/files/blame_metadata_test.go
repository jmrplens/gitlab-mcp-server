// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// blame_metadata_test.go covers a file's blame metadata, HEAD
// /projects/:id/repository/files/:file_path/blame: the route, method and
// query it sends, the headers it reads, the refusals before any request, the
// hint a 404 carries, an unreadable size header, and the context the request
// carries.
package files

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestGetBlameMetaData_Success_ReadsTheHeaders holds the read to a HEAD of
// the blame route with the file path as one escaped segment and the ref in
// the query, and to every header GitLab answers with.
func TestGetBlameMetaData_Success_ReadsTheHeaders(t *testing.T) {
	var requests atomic.Int32
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		const want = "/api/v4/projects/group%2Fproject/repository/files/src%2Fmain.go/blame"
		if r.Method != http.MethodHead || r.URL.EscapedPath() != want || r.URL.Query().Get("ref") != "feature/x" {
			t.Errorf("request = %s %s?%s, want HEAD %s?ref=feature/x", r.Method, r.URL.EscapedPath(), r.URL.RawQuery, want)
		}
		writeFileMetadataHeaders(w, fileMetadataHeaders{name: "main.go", path: "src/main.go", size: "13", blobID: "b1", commitID: "c1", sha: "sha", encoding: "base64", executable: "true"})
	}))

	out, err := GetBlameMetaData(t.Context(), client, BlameMetaDataInput{ProjectID: "group/project", FilePath: "src/main.go", Ref: "feature/x"})
	if err != nil {
		t.Fatalf("GetBlameMetaData() error: %v", err)
	}
	if requests.Load() != 1 {
		t.Errorf("requests = %d, want 1", requests.Load())
	}
	if out.FileName != "main.go" || out.FilePath != "src/main.go" || out.Size != 13 || out.BlobID != "b1" ||
		out.CommitID != "c1" || out.LastCommitID != "c1" || out.SHA256 != "sha" || out.Encoding != "base64" ||
		out.Ref != "main" || !out.ExecuteFilemode {
		t.Errorf("GetBlameMetaData() = %+v, want every header read", out)
	}
}

// TestGetBlameMetaData_Errors covers the refusals: each missing parameter
// before any request, a 404 with the hint naming the tree, another refusal
// without it, and a size header that is not a number.
func TestGetBlameMetaData_Errors(t *testing.T) {
	valid := BlameMetaDataInput{ProjectID: "42", FilePath: "main.go", Ref: "main"}
	for _, tc := range []struct {
		name     string
		input    BlameMetaDataInput
		status   int
		size     string
		wantText string
		notText  string
	}{
		{name: "missing project_id", input: BlameMetaDataInput{FilePath: "main.go", Ref: "main"}, wantText: "project_id"},
		{name: "missing file_path", input: BlameMetaDataInput{ProjectID: "42", Ref: "main"}, wantText: "file_path"},
		{name: "missing ref", input: BlameMetaDataInput{ProjectID: "42", FilePath: "main.go"}, wantText: "ref"},
		{name: "not found", input: valid, status: http.StatusNotFound, wantText: "repository.tree"},
		{name: "server error", input: valid, status: http.StatusInternalServerError, wantText: opBlameMetadata, notText: "repository.tree"},
		{name: "unreadable size", input: valid, status: http.StatusOK, size: "many", wantText: "X-Gitlab-Size"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				if tc.size != "" {
					w.Header().Set("X-Gitlab-Size", tc.size)
				}
				w.WriteHeader(tc.status)
			}))
			_, err := GetBlameMetaData(t.Context(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.wantText) {
				t.Fatalf("GetBlameMetaData() error = %v, want one naming %q", err, tc.wantText)
			}
			if tc.notText != "" && strings.Contains(err.Error(), tc.notText) {
				t.Errorf("GetBlameMetaData() error = %v, want no %q", err, tc.notText)
			}
			if tc.status == 0 && requests.Load() != 0 {
				t.Errorf("GetBlameMetaData() sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestGetBlameMetaData_NoSizeHeader_LeavesTheSizeZero holds an answer without
// a size to the headers it carries rather than to an error.
func TestGetBlameMetaData_NoSizeHeader_LeavesTheSizeZero(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Gitlab-File-Name", "main.go")
	}))
	out, err := GetBlameMetaData(t.Context(), client, BlameMetaDataInput{ProjectID: "42", FilePath: "main.go", Ref: "main"})
	if err != nil {
		t.Fatalf("GetBlameMetaData() error: %v", err)
	}
	if out.FileName != "main.go" || out.Size != 0 {
		t.Errorf("GetBlameMetaData() = %+v, want the file name and no size", out)
	}
}

// TestGetBlameMetaData_RequestNotBuilt_EndsTheRead verifies a request the
// client refuses to build ends the read with that error under its operation,
// the read's one request being the refused one.
func TestGetBlameMetaData_RequestNotBuilt_EndsTheRead(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := GetBlameMetaData(t.Context(), client, BlameMetaDataInput{ProjectID: "42", FilePath: "a", Ref: "main"})
	refused.AssertOnly(t, err, http.MethodHead, "/api/v4/projects/42/repository/files/a/blame")
	if err == nil || !strings.HasPrefix(err.Error(), opBlameMetadata+":") {
		t.Errorf("GetBlameMetaData() error = %v, want it under %q", err, opBlameMetadata)
	}
}

// TestGetBlameMetaData_CancelledContext_SendsNothing holds a call whose
// context has already ended to returning at once.
func TestGetBlameMetaData_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := GetBlameMetaData(ctx, client, BlameMetaDataInput{ProjectID: "42", FilePath: "a", Ref: "main"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("GetBlameMetaData() error = %v, want context.Canceled", err)
	}
}

// TestGetBlameMetaData_CarriesTheCallersContext holds the request to the
// handler's context.
func TestGetBlameMetaData_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	if _, err := GetBlameMetaData(ctx, client, BlameMetaDataInput{ProjectID: "42", FilePath: "a", Ref: "main"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("GetBlameMetaData() error = %v, want context.Canceled", err)
	}
}
