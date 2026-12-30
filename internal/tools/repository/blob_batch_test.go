// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// blob_batch_test.go covers the batch file read, POST
// /projects/:id/repository/blobs/batch: the body it sends, the blobs it
// answers with and the files it reports missing, the refusals before any
// request, the hints its refusals carry, the context the request carries,
// and the table it renders.
package repository

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestBlobBatch_Success_SendsTheFilesAndNamesTheMissing holds the read to a
// POST of the route with each file's path as given, spaces included, since
// GitLab does not strip them, and its ref when one that is not blank was
// given, and to the blobs GitLab answers, naming the asked file it left out
// by the path that was sent.
func TestBlobBatch_Success_SendsTheFilesAndNamesTheMissing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.EscapedPath() != "/api/v4/projects/group%2Fproject/repository/blobs/batch" {
			t.Errorf("request = %s %s, want POST blobs/batch", r.Method, r.URL.EscapedPath())
		}
		raw, _ := io.ReadAll(r.Body)
		if want := `{"files":[{"path":"README.md"},{"path":"src/a.go","ref":"main"},{"path":" gone.txt"}]}`; strings.TrimSpace(string(raw)) != want {
			t.Errorf("body = %s, want %s", raw, want)
		}
		testutil.RespondJSON(w, http.StatusOK, `[
			{"path":"README.md","ref":"abc","size":5,"truncated":false,"encoding":"base64","content":"aGVsbG8="},
			{"path":"src/a.go","ref":"abc","size":2000000,"truncated":true,"encoding":"base64","content":"eA=="}
		]`)
	}))
	out, err := BlobBatch(t.Context(), client, BlobBatchInput{ProjectID: "group/project", Files: []BlobBatchFileInput{
		{Path: "README.md", Ref: " "}, {Path: "src/a.go", Ref: "main"}, {Path: " gone.txt"},
	}})
	if err != nil {
		t.Fatalf("BlobBatch() error: %v", err)
	}
	if len(out.Blobs) != 2 || out.Blobs[0].Content != "aGVsbG8=" || !out.Blobs[1].Truncated || out.Blobs[1].Size != 2000000 {
		t.Errorf("Blobs = %+v, want the two blobs GitLab answered", out.Blobs)
	}
	if !slices.Equal(out.Missing, []string{" gone.txt"}) {
		t.Errorf("Missing = %q, want [\" gone.txt\"]", out.Missing)
	}
}

// TestBlobBatch_InvalidArguments_AreRefusedBeforeAnyRequest holds a missing
// project, no files, more than GitLab reads at once and a blank path to a
// refusal naming the parameter.
func TestBlobBatch_InvalidArguments_AreRefusedBeforeAnyRequest(t *testing.T) {
	tooMany := make([]BlobBatchFileInput, maxBatchBlobFiles+1)
	for i := range tooMany {
		tooMany[i] = BlobBatchFileInput{Path: fmt.Sprintf("f%d", i)}
	}
	for _, tc := range []struct {
		name  string
		input BlobBatchInput
		want  string
	}{
		{"no project", BlobBatchInput{Files: []BlobBatchFileInput{{Path: "a"}}}, "project_id"},
		{"no files", BlobBatchInput{ProjectID: "42"}, "files is required"},
		{"too many files", BlobBatchInput{ProjectID: "42", Files: tooMany}, "at most 20"},
		{"blank path", BlobBatchInput{ProjectID: "42", Files: []BlobBatchFileInput{{Path: "a"}, {Path: " "}}}, "files[1].path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if _, err := BlobBatch(t.Context(), client, tc.input); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("BlobBatch() error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

// TestBlobBatch_Refusals holds each refusal to its hint: the feature flag a
// 404 can mean, the rate limit, a refused ref, and the context.
func TestBlobBatch_Refusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		want   string
	}{
		{"not found", http.StatusNotFound, "repository_blobs_batch_api"},
		{"rate limited", http.StatusTooManyRequests, "5 a minute"},
		{"bad ref", http.StatusBadRequest, "valid branch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, `{"message":"refused"}`)
			}))
			if _, err := BlobBatch(t.Context(), client, BlobBatchInput{ProjectID: "42", Files: []BlobBatchFileInput{{Path: "a"}}}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("BlobBatch() error = %v, want one naming %q", err, tc.want)
			}
		})
	}
	t.Run("request not built", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := BlobBatch(t.Context(), client, BlobBatchInput{ProjectID: "42", Files: []BlobBatchFileInput{{Path: "a"}}})
		refused.AssertOnly(t, err, http.MethodPost, "/api/v4/projects/42/repository/blobs/batch")
		if err == nil || !strings.HasPrefix(err.Error(), opBlobBatch+":") {
			t.Errorf("BlobBatch() error = %v, want it under %q", err, opBlobBatch)
		}
	})
	t.Run("null answer", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, `null`)
		}))
		out, err := BlobBatch(t.Context(), client, BlobBatchInput{ProjectID: "42", Files: []BlobBatchFileInput{{Path: "a"}}})
		if err != nil || out.Blobs == nil || !slices.Equal(out.Missing, []string{"a"}) {
			t.Fatalf("BlobBatch() = %+v, %v, want no blobs and a missing", out, err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := BlobBatch(ctx, client, BlobBatchInput{ProjectID: "42", Files: []BlobBatchFileInput{{Path: "a"}}}); !errors.Is(err, context.Canceled) {
			t.Fatalf("BlobBatch() error = %v, want context.Canceled", err)
		}
	})
	t.Run("carries the context", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
		})
		if _, err := BlobBatch(ctx, client, BlobBatchInput{ProjectID: "42", Files: []BlobBatchFileInput{{Path: "a"}}}); !errors.Is(err, context.Canceled) {
			t.Fatalf("BlobBatch() error = %v, want context.Canceled", err)
		}
	})
}

// TestMissingBlobs_NamesEachPathOnce asserts a path asked twice and found
// neither time is named once, in the order asked.
func TestMissingBlobs_NamesEachPathOnce(t *testing.T) {
	got := missingBlobs([]blobBatchFile{{Path: "b"}, {Path: "a"}, {Path: "b", Ref: "v1"}}, []BlobBatchBlobOutput{{Path: "a"}})
	if !slices.Equal(got, []string{"b"}) {
		t.Errorf("missingBlobs() = %v, want [b]", got)
	}
}

// TestFormatBlobBatchMarkdown asserts the table escapes what it echoes, says
// where the contents are without carrying them, and names a missing file.
func TestFormatBlobBatchMarkdown(t *testing.T) {
	md := FormatBlobBatchMarkdown(BlobBatchOutput{ProjectID: "42", Blobs: []BlobBatchBlobOutput{{Path: "a|b.md", Ref: "abc", Size: 5, Content: "aGVsbG8="}}, Missing: []string{"gone|x"}})
	for _, want := range []string{"## Files (1)", "a&#124;b.md", "blobs[].content", "Not found: gone&#124;x", actionFileGet} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown lacks %q:\n%s", want, md)
			}
		})
	}
	if strings.Contains(md, "aGVsbG8=") {
		t.Errorf("markdown carries the content:\n%s", md)
	}
	if empty := FormatBlobBatchMarkdown(BlobBatchOutput{}); !strings.Contains(empty, "No files") {
		t.Errorf("empty batch rendered %q", empty)
	}
}
