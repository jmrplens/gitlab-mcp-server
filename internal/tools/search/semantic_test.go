// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// semantic_test.go covers a project's semantic code search, GET
// /projects/:id/search/semantic: the query it sends, what it publishes, the
// inputs it refuses before any request, the correction each refusal points
// at, its Markdown and its spec.
package search

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// semanticCodePath is the route a project addressed by its path is sent to.
const semanticCodePath = "/api/v4/projects/group%2Fapp/search/semantic"

// semanticCodeAnswer is a semantic search answer as GitLab writes it: one
// file with two ranges.
const semanticCodeAnswer = `{
	"confidence": "high",
	"results": [{
		"path": "app/services/auth.rb", "blob_id": "abc123", "file_url": "https://gitlab.example.com/group/app/-/blob/main/app/services/auth.rb",
		"score": 0.92,
		"snippet_ranges": [
			{"start_line": 42, "end_line": 44, "content": "def authenticate\n  check\nend", "score": 0.85},
			{"start_line": 50, "end_line": 51, "content": "def logout\nend\n", "score": 0.4}
		]
	}]
}`

// TestSemanticCode_SendsEveryParam_PublishesTheFiles asserts the handler
// escapes the project into the path, sends the query as q with each of the
// optional params the caller gave, and publishes the files GitLab answered.
func TestSemanticCode_SendsEveryParam_PublishesTheFiles(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestMethod(t, r, http.MethodGet)
		if r.URL.EscapedPath() != semanticCodePath {
			t.Errorf("path = %q, want %q", r.URL.EscapedPath(), semanticCodePath)
		}
		want := url.Values{"q": {"authentication middleware"}, "directory_path": {"app/services/"}, "knn": {"32"}, "limit": {"5"}}
		if got := r.URL.Query(); !reflect.DeepEqual(got, want) {
			t.Errorf("query = %v, want %v", got, want)
		}
		testutil.RespondJSON(w, http.StatusOK, semanticCodeAnswer)
	}))

	out, err := SemanticCode(t.Context(), client, SemanticCodeInput{
		ProjectID: "group/app", Query: "authentication middleware", DirectoryPath: "app/services/",
		KNN: new(int64(32)), Limit: new(int64(5)),
	})
	if err != nil {
		t.Fatalf("SemanticCode() error: %v", err)
	}
	if out.Confidence != "high" || len(out.Results) != 1 || len(out.Results[0].SnippetRanges) != 2 {
		t.Fatalf("out = %+v, want high confidence and one file with two ranges", out)
	}
	if got := out.Results[0]; got.BlobID != "abc123" || got.Score != 0.92 || got.SnippetRanges[0].StartLine != 42 {
		t.Errorf("result = %+v, want the file GitLab sent", got)
	}
}

// TestSemanticCode_OptionalParamsLeftOut_AreNotSent asserts a call naming
// only the query sends q alone, so GitLab applies its own defaults.
func TestSemanticCode_OptionalParamsLeftOut_AreNotSent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got, want := r.URL.Query(), (url.Values{"q": {"rate limiting"}}); !reflect.DeepEqual(got, want) {
			t.Errorf("query = %v, want %v", got, want)
		}
		testutil.RespondJSON(w, http.StatusOK, `{"confidence":"unknown","results":null}`)
	}))

	out, err := SemanticCode(t.Context(), client, SemanticCodeInput{ProjectID: "42", Query: "rate limiting"})
	if err != nil {
		t.Fatalf("SemanticCode() error: %v", err)
	}
	if out.Results == nil || len(out.Results) != 0 {
		t.Errorf("results = %#v, want an empty non-nil list for null", out.Results)
	}
}

// TestSemanticCode_FileWithoutRanges_PublishesAnEmptyList asserts a file
// GitLab answered with null ranges is published with an empty list.
func TestSemanticCode_FileWithoutRanges_PublishesAnEmptyList(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"confidence":"low","results":[{"path":"a.go","snippet_ranges":null}]}`)
	}))
	out, err := SemanticCode(t.Context(), client, SemanticCodeInput{ProjectID: "42", Query: "x"})
	if err != nil {
		t.Fatalf("SemanticCode() error: %v", err)
	}
	if out.Results[0].SnippetRanges == nil {
		t.Error("snippet_ranges = nil, want an empty list")
	}
}

// TestSemanticCode_InvalidInput_IsRefusedBeforeAnyRequest asserts every
// input GitLab would refuse with 400 is refused naming the parameter, with no
// request sent.
func TestSemanticCode_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	valid := SemanticCodeInput{ProjectID: "42", Query: "auth"}
	cases := []struct {
		name   string
		mutate func(*SemanticCodeInput)
		want   string
	}{
		{"missing project_id", func(in *SemanticCodeInput) { in.ProjectID = "" }, "project_id is required"},
		{"missing query", func(in *SemanticCodeInput) { in.Query = "  " }, "query is required"},
		{"query too long", func(in *SemanticCodeInput) { in.Query = strings.Repeat("é", maxSemanticQueryRunes+1) }, "1000 characters"},
		{"directory too long", func(in *SemanticCodeInput) { in.DirectoryPath = strings.Repeat("d", maxDirectoryPathRunes+1) }, "100 characters"},
		{"absolute directory", func(in *SemanticCodeInput) { in.DirectoryPath = "/app" }, "no leading slash"},
		{"climbing directory", func(in *SemanticCodeInput) { in.DirectoryPath = "app/../etc" }, "no .. segment"},
		{"knn too small", func(in *SemanticCodeInput) { in.KNN = new(int64(0)) }, "knn must be between 1 and 100"},
		{"limit too large", func(in *SemanticCodeInput) { in.Limit = new(int64(101)) }, "limit must be between 1 and 100"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			in := valid
			tc.mutate(&in)
			_, err := SemanticCode(t.Context(), client, in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestSemanticCode_BoundaryInput_IsSent asserts the inputs at GitLab's bounds
// are sent: the longest query and directory, knn and limit at both ends, and
// a directory whose segment only starts with two dots.
func TestSemanticCode_BoundaryInput_IsSent(t *testing.T) {
	cases := []struct {
		name  string
		input SemanticCodeInput
	}{
		{"longest", SemanticCodeInput{ProjectID: "42", Query: strings.Repeat("é", maxSemanticQueryRunes), DirectoryPath: strings.Repeat("d", maxDirectoryPathRunes)}},
		{"lowest counts", SemanticCodeInput{ProjectID: "42", Query: "q", KNN: new(int64(1)), Limit: new(int64(1))}},
		{"highest counts", SemanticCodeInput{ProjectID: "42", Query: "q", KNN: new(int64(100)), Limit: new(int64(100))}},
		{"dotted name", SemanticCodeInput{ProjectID: "42", Query: "q", DirectoryPath: "..config/app"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"confidence":"unknown","results":[]}`)
			}))
			if _, err := SemanticCode(t.Context(), client, tc.input); err != nil {
				t.Fatalf("SemanticCode() error = %v, want the input sent", err)
			}
		})
	}
}

// TestSemanticCode_Refusals_NameTheirCorrection asserts each refusal GitLab
// answers with carries the correction it points at.
func TestSemanticCode_Refusals_NameTheirCorrection(t *testing.T) {
	cases := []struct {
		name   string
		status int
		want   string
	}{
		{"not available", http.StatusNotFound, "GitLab Duo add-on"},
		{"no embeddings", http.StatusUnprocessableEntity, "no embeddings yet"},
		{"rate limited", http.StatusTooManyRequests, "retry later"},
		{"backend timed out", http.StatusServiceUnavailable, "retry later"},
		{"forbidden", http.StatusForbidden, "read the project's code"},
		{"server error", http.StatusInternalServerError, opSemanticCode},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, `{"message":"refused"}`)
			}))
			_, err := SemanticCode(t.Context(), client, SemanticCodeInput{ProjectID: "42", Query: "auth"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestSemanticCode_ContextCancelled_SendsNothing asserts a context already
// ended stops the call before any request.
func TestSemanticCode_ContextCancelled_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := SemanticCode(testutil.CancelledCtx(t), client, SemanticCodeInput{ProjectID: "42", Query: "auth"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestSemanticCode_RequestCarriesTheCallersContext asserts the request
// carries the caller's context.
func TestSemanticCode_RequestCarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	if _, err := SemanticCode(ctx, client, SemanticCodeInput{ProjectID: "42", Query: "auth"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestFormatSemanticCodeMarkdown asserts the table links each file and lists
// its ranges, each range is fenced under its own heading, a long range is cut
// with a note, and an empty answer renders the empty sentence.
func TestFormatSemanticCodeMarkdown(t *testing.T) {
	var out SemanticCodeOutput
	if err := json.Unmarshal([]byte(semanticCodeAnswer), &out); err != nil {
		t.Fatalf("decoding the fixture: %v", err)
	}
	t.Run("files", func(t *testing.T) {
		md := FormatSemanticCodeMarkdown(out)
		assertMarkdownContains(t, md,
			"## Semantic Code Search Results (1)",
			"Confidence: high",
			"| [app/services/auth.rb](https://gitlab.example.com/group/app/-/blob/main/app/services/auth.rb) | 0.92 | 42-44, 50-51 |",
			"### app/services/auth.rb, lines 42-44 (score 0.85)",
			"```\ndef authenticate\n  check\nend\n```",
			"### app/services/auth.rb, lines 50-51 (score 0.40)",
			"repository.file_get",
			actionSearchCode,
			toolutil.HintPreserveLinks,
		)
		if strings.Contains(md, "longer than") {
			t.Errorf("a short range is reported cut:\n%s", md)
		}
	})
	t.Run("long range", func(t *testing.T) {
		long := SemanticCodeOutput{Results: []SemanticCodeResult{{Path: "big.go", SnippetRanges: []SemanticSnippetRange{
			{StartLine: 1, EndLine: 40, Content: strings.Repeat("line\n", maxSemanticRangeLines+5)},
		}}}}
		md := FormatSemanticCodeMarkdown(long)
		if !strings.Contains(md, "longer than 30 lines") || strings.Count(md, "line\n") != maxSemanticRangeLines {
			t.Errorf("a long range is not cut to %d lines with a note:\n%s", maxSemanticRangeLines, md)
		}
		if strings.Contains(md, "Confidence:") {
			t.Errorf("an answer without confidence prints one:\n%s", md)
		}
	})
	t.Run("range of the most lines shown", func(t *testing.T) {
		whole := SemanticCodeOutput{Results: []SemanticCodeResult{{Path: "big.go", SnippetRanges: []SemanticSnippetRange{
			{StartLine: 1, EndLine: maxSemanticRangeLines, Content: strings.Repeat("line\n", maxSemanticRangeLines)},
		}}}}
		if md := FormatSemanticCodeMarkdown(whole); strings.Contains(md, "longer than") || strings.Count(md, "line\n") != maxSemanticRangeLines {
			t.Errorf("a range of exactly %d lines is not shown whole:\n%s", maxSemanticRangeLines, md)
		}
	})
	t.Run("empty", func(t *testing.T) {
		if md := FormatSemanticCodeMarkdown(SemanticCodeOutput{Confidence: "unknown"}); md != toolutil.EmptyMessage("semantic code matches") {
			t.Errorf("markdown = %q, want the empty-list sentence", md)
		}
	})
	t.Run("registry", func(t *testing.T) {
		assertRegisteredFormatter(t, out, FormatSemanticCodeMarkdown(out))
	})
}

// TestSemanticCodeSpec_Metadata pins what the catalog serves for the action:
// its name, individual tool, Premium edition, read-only route, the bounds its
// schema publishes, and the prose forms the audits read.
func TestSemanticCodeSpec_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, semanticCodeAnswer)
	}))
	var spec toolutil.ActionSpec
	for _, candidate := range ActionSpecs(client) {
		if candidate.Name == specSemanticCode {
			spec = candidate
		}
	}
	if !spec.ReadOnly || spec.Edition != "premium" || spec.OwnerPackage != "search" || spec.IndividualTool.Name != semanticCodeTool {
		t.Errorf("spec = name %q, read-only %v, edition %q, owner %q, tool %q; want semantic_code, true, premium, search, %s",
			spec.Name, spec.ReadOnly, spec.Edition, spec.OwnerPackage, spec.IndividualTool.Name, semanticCodeTool)
	}
	desc := spec.IndividualTool.Description
	if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, "See also: gitlab_search_code") {
		t.Errorf("description is not in the Returns:/See also: form: %q", desc)
	}
	overrides := map[string]map[string]any{}
	for _, override := range spec.InputSchemaOverrides {
		overrides[override.PropertyPath] = override.Values
	}
	want := map[string]map[string]any{
		"query":          {"maxLength": maxSemanticQueryRunes},
		"directory_path": {"maxLength": maxDirectoryPathRunes},
		"knn":            {"minimum": minSemanticCount, "maximum": maxSemanticCount},
		"limit":          {"minimum": minSemanticCount, "maximum": maxSemanticCount},
	}
	if !reflect.DeepEqual(overrides, want) {
		t.Errorf("input schema overrides = %v, want %v", overrides, want)
	}
	result, err := spec.Route.Handler(t.Context(), map[string]any{"project_id": "42", "query": "auth"})
	if err != nil || result == nil {
		t.Fatalf("Route.Handler() = %v, %v; want a result", result, err)
	}
}
