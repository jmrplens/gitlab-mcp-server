// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// exists_test.go covers branch.exists, HEAD
// /projects/:id/repository/branches/:branch: the 204 and 404 GitLab answers
// read as exists true and false, the branch name escaped into its one
// segment, the refusals before any request, a permission refusal and any
// other error, the context the request carries, and the card it renders.
package branches

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestExists_Answers_ReadsTheStatus holds the check to the HEAD it sends and
// to the answer each status means: 204 is a branch that exists, 404 one that
// does not, and the slashed branch name and project path travel escaped.
func TestExists_Answers_ReadsTheStatus(t *testing.T) {
	tests := []struct {
		name   string
		status int
		want   bool
	}{
		{name: "no content means it exists", status: http.StatusNoContent, want: true},
		{name: "not found means it does not", status: http.StatusNotFound, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotMethod, gotPath string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod, gotPath = r.Method, r.URL.EscapedPath()
				w.WriteHeader(tt.status)
			}))

			out, err := Exists(t.Context(), client, ExistsInput{ProjectID: "group/project", BranchName: testBranchAuth})
			if err != nil {
				t.Fatalf("Exists() unexpected error: %v", err)
			}
			if gotMethod != http.MethodHead {
				t.Errorf("method = %q, want HEAD", gotMethod)
			}
			if want := "/api/v4/projects/group%2Fproject/repository/branches/feature%2Fauth"; gotPath != want {
				t.Errorf("path = %q, want %q", gotPath, want)
			}
			want := ExistsOutput{ProjectID: "group/project", BranchName: testBranchAuth, Exists: tt.want}
			if !reflect.DeepEqual(out, want) {
				t.Errorf("Exists() = %+v, want %+v", out, want)
			}
		})
	}
}

// TestExists_Errors covers the refusals: each missing parameter before any
// request, a permission refusal answered with the access hint, and any other
// status under the check's own name.
func TestExists_Errors(t *testing.T) {
	tests := []struct {
		name     string
		input    ExistsInput
		status   int
		wantText string
	}{
		{name: "missing project_id", input: ExistsInput{BranchName: "main"}, wantText: "project_id"},
		{name: "missing branch_name", input: ExistsInput{ProjectID: "42"}, wantText: "branch_name"},
		{name: "forbidden", input: ExistsInput{ProjectID: "42", BranchName: "main"}, status: http.StatusForbidden, wantText: "read access"},
		{name: "server error", input: ExistsInput{ProjectID: "42", BranchName: "main"}, status: http.StatusInternalServerError, wantText: "branchExists"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.WriteHeader(tt.status)
			}))
			_, err := Exists(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("sent %d requests for an input the check refuses", requests.Load())
			}
		})
	}
}

// TestExists_RequestNotBuilt_ReturnsTheErrorAndSendsNothing holds the check to
// the error client-go reports when it cannot build the request, rather than
// answering that the branch is not there.
func TestExists_RequestNotBuilt_ReturnsTheErrorAndSendsNothing(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := Exists(t.Context(), client, ExistsInput{ProjectID: "42", BranchName: "main"})
	refused.AssertOnly(t, err, http.MethodHead, "/api/v4/projects/42/repository/branches/main")
}

// TestExists_CancelledContext_SendsNothing holds the check to a context that
// already ended: it returns the context's error before building a request.
func TestExists_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("a request was sent under a cancelled context")
		w.WriteHeader(http.StatusNoContent)
	}))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Exists(ctx, client, ExistsInput{ProjectID: "42", BranchName: "main"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestExists_CarriesTheCallersContext holds the request to the handler's
// context: a context that ends when the request arrives ends the call.
func TestExists_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	if _, err := Exists(ctx, client, ExistsInput{ProjectID: "42", BranchName: "main"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
	}
}

// TestFormatExistsMarkdown verifies both cards: the branch name escaped in
// the heading, the flag, and the hints each answer leads to, with the note
// on a hidden project only when GitLab found nothing.
func TestFormatExistsMarkdown(t *testing.T) {
	tests := []struct {
		name    string
		out     ExistsOutput
		want    []string
		notWant []string
	}{
		{
			name:    "exists",
			out:     ExistsOutput{ProjectID: "group/project", BranchName: "feature/a", Exists: true},
			want:    []string{"Branch: feature/a", "group/project", "Exists", actionBranchGet, actionMergeRequestCreate},
			notWant: []string{"cannot see", actionBranchCreate},
		},
		{
			name:    "missing",
			out:     ExistsOutput{ProjectID: "42", BranchName: "evil[x](y)\n## injected", Exists: false},
			want:    []string{"evil&#91;x](y) ## injected", "cannot see", actionBranchCreate, actionBranchList},
			notWant: []string{"\n## injected", actionMergeRequestCreate},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatExistsMarkdown(tt.out)
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("card lacks %q:\n%s", want, got)
				}
			}
			for _, notWant := range tt.notWant {
				if strings.Contains(got, notWant) {
					t.Errorf("card holds %q:\n%s", notWant, got)
				}
			}
		})
	}
}
