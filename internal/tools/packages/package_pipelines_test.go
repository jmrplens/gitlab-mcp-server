// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// package_pipelines_test.go covers the list of the pipelines that built a
// package: the route it sends, the entity it publishes, the per_page and
// cursor it writes, the refusals before any request and the hints GitLab's
// refusals carry, the context the request carries, and the table it renders.
package packages

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// pipelineListBody is one page of API::Entities::Package::Pipeline.
const pipelineListBody = `[{"id":31,"iid":4,"project_id":42,"sha":"0123456789abcdef0123","ref":"main","status":"success","source":"push",` +
	`"created_at":"2026-11-01T10:00:00Z","updated_at":"2026-11-01T10:05:00Z","web_url":"https://gitlab.example.com/g/p/-/pipelines/31",` +
	`"user":{"id":7,"username":"alice","name":"Alice","state":"active","locked":false,"avatar_url":"","web_url":"https://gitlab.example.com/alice"}}]`

// TestPipelineList_Success_PublishesTheEntity holds the list to the route
// GitLab mounts and to every key of the pipeline entity, the user who ran it
// included, with the cursor GitLab names the next page by.
func TestPipelineList_Success_PublishesTheEntity(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/projects/42/packages/9/pipelines", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", `<https://gitlab.example.com/api/v4/projects/42/packages/9/pipelines?cursor=abc&per_page=1>; rel="next"`)
		testutil.RespondJSON(w, http.StatusOK, pipelineListBody)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := PipelineList(t.Context(), client, PipelineListInput{ProjectID: "42", PackageID: 9})
	if err != nil {
		t.Fatalf("PipelineList() error: %v", err)
	}
	if out.ProjectID != "42" || out.PackageID != 9 || len(out.Pipelines) != 1 {
		t.Fatalf("PipelineList() = %+v, want one pipeline of package 9", out)
	}
	p := out.Pipelines[0]
	if p.ID != 31 || p.IID != 4 || p.ProjectID != 42 || p.Status != "success" || p.Source != "push" || p.Ref != "main" ||
		p.CreatedAt != "2026-11-01T10:00:00Z" || p.User == nil || p.User.Username != "alice" {
		t.Errorf("pipeline = %+v, want every key of the entity", p)
	}
	if !out.Pagination.HasMore || !strings.Contains(out.Pagination.NextPageToken, "cursor=abc") {
		t.Errorf("pagination = %+v, want the next link as next_page_token", out.Pagination)
	}
}

// TestPipelineList_Query covers what the list writes into its query: the
// per_page and a bare cursor, nothing for a zero value, and a published next
// link applied whole.
func TestPipelineList_Query(t *testing.T) {
	tests := []struct {
		name  string
		input PipelineListInput
		want  string
	}{
		{name: "defaults", input: PipelineListInput{ProjectID: "42", PackageID: 9}, want: ""},
		{name: "per_page and a bare cursor", input: PipelineListInput{ProjectID: "42", PackageID: 9, PerPage: 5, PageToken: "eyJpZCI6MX0"}, want: "cursor=eyJpZCI6MX0&per_page=5"},
		{name: "published next link", input: PipelineListInput{ProjectID: "group/project", PackageID: 9, PageToken: "https://gitlab.example.com/api/v4/projects/42/packages/9/pipelines?cursor=xyz&per_page=2"}, want: "cursor=xyz&per_page=2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotQuery atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotQuery.Store(r.URL.RawQuery)
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))
			if _, err := PipelineList(t.Context(), client, tt.input); err != nil {
				t.Fatalf("PipelineList() error: %v", err)
			}
			if gotQuery.Load() != tt.want {
				t.Errorf("query = %q, want %q", gotQuery.Load(), tt.want)
			}
		})
	}
}

// TestPipelineList_Errors covers the refusals: each missing identifier and a
// per_page outside GitLab's range before any request, and the hint on GitLab's
// 404 and 400.
func TestPipelineList_Errors(t *testing.T) {
	valid := PipelineListInput{ProjectID: "42", PackageID: 9}
	tests := []struct {
		name     string
		input    PipelineListInput
		status   int
		wantText string
	}{
		{name: "missing project_id", input: PipelineListInput{PackageID: 9}, wantText: "project_id"},
		{name: "missing package_id", input: PipelineListInput{ProjectID: "42"}, wantText: "package_id"},
		{name: "per_page above twenty", input: PipelineListInput{ProjectID: "42", PackageID: 9, PerPage: 21}, wantText: "between 1 and 20"},
		{name: "per_page below zero", input: PipelineListInput{ProjectID: "42", PackageID: 9, PerPage: -1}, wantText: "between 1 and 20"},
		{name: "not found", input: valid, status: http.StatusNotFound, wantText: "build information"},
		{name: "bad request", input: valid, status: http.StatusBadRequest, wantText: "per_page from 1 to 20"},
		{name: "server error", input: valid, status: http.StatusInternalServerError, wantText: opPipelineList},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := PipelineList(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("PipelineList() error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("PipelineList() sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestPipelineList_RequestThatCannotBeBuilt_ReturnsTheError holds the list to
// the failure that refuses its request before it is sent.
func TestPipelineList_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := PipelineList(t.Context(), client, PipelineListInput{ProjectID: "42", PackageID: 9})
	refused.AssertOnly(t, err, http.MethodGet, "/api/v4/projects/42/packages/9/pipelines")
}

// TestPipelineList_CarriesTheCallersContext holds the request to the
// handler's context.
func TestPipelineList_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
	if _, err := PipelineList(ctx, client, PipelineListInput{ProjectID: "42", PackageID: 9}); !errors.Is(err, context.Canceled) {
		t.Fatalf("PipelineList() error = %v, want context.Canceled", err)
	}
}

// TestFormatPipelineListMarkdown covers the table and the empty answer.
func TestFormatPipelineListMarkdown(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		if got := FormatPipelineListMarkdown(PipelineListOutput{PackageID: 9}); !strings.Contains(got, "No pipelines") {
			t.Errorf("empty list = %q, want the empty message", got)
		}
	})
	t.Run("rows", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, pipelineListBody)
		}))
		out, err := PipelineList(t.Context(), client, PipelineListInput{ProjectID: "42", PackageID: 9})
		if err != nil {
			t.Fatalf("PipelineList() error: %v", err)
		}
		got := FormatPipelineListMarkdown(out)
		for _, want := range []string{"Package 9 Pipelines", "[#31](https://gitlab.example.com/g/p/-/pipelines/31)", "alice", "success", "package.get"} {
			t.Run(want, func(t *testing.T) {
				if !strings.Contains(got, want) {
					t.Errorf("table lacks %q:\n%s", want, got)
				}
			})
		}
	})
	t.Run("a pipeline with no page and no user", func(t *testing.T) {
		bare := toolutil.PackagePipelineOutput{ID: 32, Status: "failed", Ref: "main"}
		linked := toolutil.PackagePipelineOutput{ID: 31, Status: "success", Ref: "main", WebURL: "https://gitlab.example.com/g/p/-/pipelines/31"}
		alone := FormatPipelineListMarkdown(PipelineListOutput{PackageID: 9, Pipelines: []toolutil.PackagePipelineOutput{bare}})
		if !strings.Contains(alone, "| #32 |") || strings.Contains(alone, toolutil.HintPreserveLinks) {
			t.Errorf("a list with no link = %s, want the bare id and no hint about links", alone)
		}
		mixed := FormatPipelineListMarkdown(PipelineListOutput{PackageID: 9, Pipelines: []toolutil.PackagePipelineOutput{linked, bare}})
		if !strings.Contains(mixed, "| #32 |") || !strings.Contains(mixed, toolutil.HintPreserveLinks) {
			t.Errorf("a list with one link = %s, want the hint about links kept past the row without one", mixed)
		}
	})
}
