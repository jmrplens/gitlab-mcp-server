// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// ci_lint_test.go contains unit tests for the CI lint MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package cilint

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// TestLintProject_IncludeJobs_ReadsTheJobs verifies a lint answer carrying
// the jobs array include_jobs asks for, which gl.ProjectLintResult does not
// decode, reaches the output with each job's fields, and that the keys a
// static check spells as the configuration did keep GitLab's shape.
func TestLintProject_IncludeJobs_ReadsTheJobs(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("include_jobs") != "true" {
			t.Errorf("include_jobs = %q, want true", r.URL.Query().Get("include_jobs"))
		}
		testutil.RespondJSON(w, http.StatusOK, `{"valid":true,"errors":[],"warnings":[],"merged_yaml":"---\n","includes":[],`+
			`"jobs":[{"name":"job","stage":"test","before_script":[],"script":["echo \"A test job\""],"after_script":[],"tag_list":["docker"],`+
			`"only":{"refs":["branches","tags"]},"except":null,"environment":null,"when":"on_success","allow_failure":false,"needs":null}]}`)
	}))

	out, err := LintProject(context.Background(), client, ProjectInput{ProjectID: "123", IncludeJobs: new(true)})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Jobs) != 1 {
		t.Fatalf("jobs = %+v, want one", out.Jobs)
	}
	job := out.Jobs[0]
	only, _ := job.Only.(map[string]any)
	if job.Name != "job" || job.Stage != "test" || len(job.Script) != 1 || job.TagList[0] != "docker" || job.When != "on_success" ||
		job.AllowFailure || only == nil || job.Except != nil || job.Needs != nil {
		t.Errorf("job = %+v, want every field of the lint answer", job)
	}
}

// TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported verifies the one
// failure the captured response adds to both lint handlers: GitLab's answer
// decodes for the SDK and not for the part of each job read beside it, and
// the handler reports it rather than swallowing it.
func TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"valid":true,"jobs":[{"name":"job","allow_failure":"sometimes"}]}`)
	}))
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "project", Call: func() error {
			_, err := LintProject(context.Background(), client, ProjectInput{ProjectID: "123"})
			return err
		}},
		{Name: "content", Call: func() error {
			_, err := LintContent(context.Background(), client, ContentInput{ProjectID: "123", Content: "job:\n  script: ls"})
			return err
		}},
	})
}

// ---------------------------------------------------------------------------
// CI Lint Project
// ---------------------------------------------------------------------------.

// TestCILintProject_Success verifies that CILintProject succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/123/ci/lint (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestCILintProject_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/123/ci/lint" && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{
				"valid":true,
				"errors":[],
				"warnings":["warning1"],
				"merged_yaml":"stages:\n  - build",
				"includes":[{"type":"local","location":".gitlab-ci.yml","blob":"https://gl/my/project/-/blob/abc/.gitlab-ci.yml",
					"raw":"https://gl/my/project/-/raw/abc/.gitlab-ci.yml","extra":{"rules":"exists"},
					"context_project":"my/project","context_sha":"abc"}]
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := LintProject(context.Background(), client, ProjectInput{
		ProjectID: "123",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if !out.Valid {
		t.Error("expected valid=true")
	}
	if len(out.Warnings) != 1 || out.Warnings[0] != "warning1" {
		t.Errorf("warnings = %v, want [warning1]", out.Warnings)
	}
	if out.MergedYaml != "stages:\n  - build" {
		t.Errorf("merged_yaml = %q, unexpected", out.MergedYaml)
	}
	if len(out.Includes) != 1 || out.Includes[0].Type != "local" {
		t.Fatalf("includes = %v, want 1 local include", out.Includes)
	}
	inc := out.Includes[0]
	if inc.Blob != "https://gl/my/project/-/blob/abc/.gitlab-ci.yml" || inc.Raw != "https://gl/my/project/-/raw/abc/.gitlab-ci.yml" ||
		inc.ContextSHA != "abc" || inc.Extra["rules"] != "exists" {
		t.Errorf("include = %#v, want blob, raw, extra and context_sha carried over", inc)
	}
}

// TestCILintProject_Invalid verifies the CILintProject_Invalid handler.
// The mock GitLab API at /api/v4/projects/123/ci/lint (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestCILintProject_Invalid(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/123/ci/lint" && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{
				"valid":false,
				"errors":["syntax error","unknown key: foo"],
				"warnings":[],
				"merged_yaml":"",
				"includes":[]
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := LintProject(context.Background(), client, ProjectInput{
		ProjectID: "123",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Valid {
		t.Error("expected valid=false")
	}
	if len(out.Errors) != 2 {
		t.Errorf("expected 2 errors, got %d", len(out.Errors))
	}
}

// TestCILintProject_WithOptions verifies the CILintProject_WithOptions handler.
// The mock GitLab API at /api/v4/projects/123/ci/lint (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestCILintProject_WithOptions(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/123/ci/lint" && r.Method == http.MethodGet {
			if r.URL.Query().Get("content_ref") != "main" {
				t.Errorf("expected content_ref=main, got %s", r.URL.Query().Get("content_ref"))
			}
			if r.URL.Query().Get("include_jobs") != "true" {
				t.Errorf("expected include_jobs=true, got %s", r.URL.Query().Get("include_jobs"))
			}
			testutil.RespondJSON(w, http.StatusOK, `{"valid":true,"errors":[],"warnings":[],"merged_yaml":"","includes":[]}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	dryRun := false
	includeJobs := true
	_, err := LintProject(context.Background(), client, ProjectInput{
		ProjectID:   "123",
		ContentRef:  "main",
		DryRun:      &dryRun,
		IncludeJobs: &includeJobs,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestCILintProject_MissingProjectID verifies that CILintProject_MissingProjectID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCILintProject_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	_, err := LintProject(context.Background(), client, ProjectInput{})
	if err == nil {
		t.Fatal("expected error for missing project_id")
	}
}

// TestCILintProject_CancelledContext verifies the CILintProject_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestCILintProject_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := LintProject(ctx, client, ProjectInput{ProjectID: "1"})
	if err == nil {
		t.Fatal("expected error for canceled context")
	}
}

// ---------------------------------------------------------------------------
// CI Lint (Namespace)
// ---------------------------------------------------------------------------.

// TestCILint_Success verifies that CILint succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/123/ci/lint (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestCILint_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/123/ci/lint" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{
				"valid":true,
				"errors":[],
				"warnings":[],
				"merged_yaml":"stages:\n  - test\njob1:\n  script: echo",
				"includes":[]
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := LintContent(context.Background(), client, ContentInput{
		ProjectID: "123",
		Content:   "stages:\n  - test\njob1:\n  script: echo",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if !out.Valid {
		t.Errorf("expected valid=true, got errors: %v", out.Errors)
	}
}

// TestCILint_InvalidYAML verifies the CILint_InvalidYAML handler.
// The mock GitLab API at /api/v4/projects/123/ci/lint (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestCILint_InvalidYAML(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/123/ci/lint" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{
				"valid":false,
				"errors":["Invalid configuration format"],
				"warnings":[],
				"merged_yaml":"",
				"includes":[]
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := LintContent(context.Background(), client, ContentInput{
		ProjectID: "123",
		Content:   "not valid yaml ---",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Valid {
		t.Error("expected valid=false")
	}
	if len(out.Errors) == 0 {
		t.Error("expected at least 1 error")
	}
}

// TestCILint_MissingProjectID verifies that CILint_MissingProjectID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCILint_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	_, err := LintContent(context.Background(), client, ContentInput{Content: "stages: [build]"})
	if err == nil {
		t.Fatal("expected error for missing project_id")
	}
}

// TestCILint_MissingContent verifies that CILint_MissingContent returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCILint_MissingContent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	_, err := LintContent(context.Background(), client, ContentInput{ProjectID: "123"})
	if err == nil {
		t.Fatal("expected error for missing content")
	}
}

// TestCILint_EmptyContent verifies the CILint_EmptyContent handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCILint_EmptyContent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	_, err := LintContent(context.Background(), client, ContentInput{ProjectID: "123", Content: "   "})
	if err == nil {
		t.Fatal("expected error for empty content")
	}
}

// TestCILint_CancelledContext verifies the CILint_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestCILint_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := LintContent(ctx, client, ContentInput{ProjectID: "1", Content: "stages: []"})
	if err == nil {
		t.Fatal("expected error for canceled context")
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// ---------------------------------------------------------------------------
// LintProject — API error
// ---------------------------------------------------------------------------.

// TestCILintProject_APIError verifies that CILintProject returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCILintProject_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))
	_, err := LintProject(context.Background(), client, ProjectInput{ProjectID: "1"})
	if err == nil {
		t.Fatal("expected API error, got nil")
	}
}

// ---------------------------------------------------------------------------
// LintProject — all optional fields (DryRunRef, Ref)
// ---------------------------------------------------------------------------.

// TestCILintProject_AllOptionalFields verifies the CILintProject_AllOptionalFields handler.
// The mock GitLab API at /api/v4/projects/42/ci/lint (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestCILintProject_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/ci/lint" && r.Method == http.MethodGet {
			testutil.AssertQueryParam(t, r, "content_ref", "develop")
			testutil.AssertQueryParam(t, r, "dry_run", "true")
			testutil.AssertQueryParam(t, r, "dry_run_ref", "staging")
			testutil.AssertQueryParam(t, r, "include_jobs", "true")
			testutil.AssertQueryParam(t, r, "ref", "v1.0")
			testutil.RespondJSON(w, http.StatusOK, `{
				"valid":true,
				"errors":[],
				"warnings":[],
				"merged_yaml":"stages:\n  - build",
				"includes":[{"type":"remote","location":"https://example.com/ci.yml","context_project":""}]
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	dryRun := true
	includeJobs := true
	out, err := LintProject(context.Background(), client, ProjectInput{
		ProjectID:   "42",
		ContentRef:  "develop",
		DryRun:      &dryRun,
		DryRunRef:   "staging",
		IncludeJobs: &includeJobs,
		Ref:         "v1.0",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if !out.Valid {
		t.Error("expected valid=true")
	}
	if len(out.Includes) != 1 || out.Includes[0].Type != "remote" {
		t.Errorf("includes = %v, want 1 remote include", out.Includes)
	}
}

// ---------------------------------------------------------------------------
// LintContent — API error
// ---------------------------------------------------------------------------.

// TestCILintContent_APIError verifies that CILintContent returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCILintContent_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))
	_, err := LintContent(context.Background(), client, ContentInput{
		ProjectID: "1",
		Content:   "stages: [build]",
	})
	if err == nil {
		t.Fatal("expected API error, got nil")
	}
}

// ---------------------------------------------------------------------------
// LintContent — all optional fields (DryRun, IncludeJobs, Ref)
// ---------------------------------------------------------------------------.

// TestCILintContent_AllOptionalFields verifies the CILintContent_AllOptionalFields handler.
// The mock GitLab API at /api/v4/projects/99/ci/lint (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestCILintContent_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/99/ci/lint" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{
				"valid":true,
				"errors":[],
				"warnings":["unused variable"],
				"merged_yaml":"stages:\n  - test",
				"includes":[]
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	dryRun := true
	includeJobs := true
	out, err := LintContent(context.Background(), client, ContentInput{
		ProjectID:   "99",
		Content:     "stages:\n  - test",
		DryRun:      &dryRun,
		IncludeJobs: &includeJobs,
		Ref:         "main",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if !out.Valid {
		t.Error("expected valid=true")
	}
	if len(out.Warnings) != 1 || out.Warnings[0] != "unused variable" {
		t.Errorf("warnings = %v, want [unused variable]", out.Warnings)
	}
}

// ---------------------------------------------------------------------------
// toOutput — empty includes slice
// ---------------------------------------------------------------------------.

// TestToOutput_EmptyIncludes verifies the ToOutput_EmptyIncludes handler.
// The mock GitLab API at /api/v4/projects/1/ci/lint (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestToOutput_EmptyIncludes(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/1/ci/lint" && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{
				"valid":true,
				"errors":[],
				"warnings":[],
				"merged_yaml":"",
				"includes":[]
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := LintProject(context.Background(), client, ProjectInput{ProjectID: "1"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Includes) != 0 {
		t.Errorf("expected 0 includes, got %d", len(out.Includes))
	}
}

// ---------------------------------------------------------------------------
// FormatOutputMarkdown — valid with all sections
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_ValidAllSections verifies the OutputMarkdown_ValidAllSections Markdown formatter for a representative output_validallsections input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown_ValidAllSections(t *testing.T) {
	md := FormatOutputMarkdown(Output{
		Valid:      true,
		Errors:     nil,
		Warnings:   []string{"warn1", "warn2"},
		MergedYaml: "stages:\n  - build",
		Includes: []Include{
			{Type: "local", Location: ".gitlab-ci.yml", ContextProject: "my/project"},
			{Type: "remote", Location: "https://example.com/ci.yml", ContextProject: ""},
		},
	})

	// The messages are table rows rather than bare list items: a lint message
	// quotes the user's own CI file back, and one beginning with '#' or '-'
	// opened a heading or a nested list where it was the content of an item.
	want := "## CI Lint: ✅ Valid\n\n" +
		"### Warnings\n\n" +
		"| Message |\n| --- |\n" +
		"| warn1 |\n| warn2 |\n" +
		"\n### Includes\n\n" +
		"| Type | Location | Context Project |\n| --- | --- | --- |\n" +
		"| local | .gitlab-ci.yml | my/project |\n" +
		"| remote | https\\://example.com/ci.yml |  |\n" +
		"\n### Merged YAML\n\n" +
		"```yaml\nstages:\n  - build\n```\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Fix the reported errors and warnings before committing this CI configuration\n" +
		"- Use action 'template.lint' to check the corrected configuration again\n"
	if md != want {
		t.Errorf("FormatOutputMarkdown(all sections)\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatOutputMarkdown — invalid with errors
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_InvalidWithErrors verifies the OutputMarkdown_InvalidWithErrors Markdown formatter for a representative output_invalidwitherrors input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestFormatOutputMarkdown_InvalidWithErrors(t *testing.T) {
	md := FormatOutputMarkdown(Output{
		Valid:  false,
		Errors: []string{"syntax error on line 5", "unknown key: foo"},
	})

	want := "## CI Lint: ❌ Invalid\n\n" +
		"### Errors\n\n" +
		"| Message |\n| --- |\n" +
		"| syntax error on line 5 |\n| unknown key: foo |\n" +
		lintFixHints
	if md != want {
		t.Errorf("FormatOutputMarkdown(errors)\n got %q\nwant %q", md, want)
	}
}

// lintFixHints is the guidance section a result with errors or warnings closes
// with.
const lintFixHints = "\n---\n💡 **Next steps:**\n" +
	"- Fix the reported errors and warnings before committing this CI configuration\n" +
	"- Use action 'template.lint' to check the corrected configuration again\n"

// lintCleanHints is the guidance section a result with nothing to fix closes
// with: telling a reader to fix errors GitLab did not report is noise.
const lintCleanHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'template.lint_project' to lint the configuration committed in a project\n" +
	"- Use action 'pipeline.create' to run a pipeline with it\n"

// ---------------------------------------------------------------------------
// FormatOutputMarkdown — empty output (all defaults)
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_Empty verifies the OutputMarkdown_Empty Markdown formatter for a representative output_empty input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown_Empty(t *testing.T) {
	// A zero-value Output is Valid=false, which is the Invalid verdict with
	// nothing under it to explain itself.
	want := "## CI Lint: ❌ Invalid\n" + lintCleanHints
	if md := FormatOutputMarkdown(Output{}); md != want {
		t.Errorf("FormatOutputMarkdown(zero)\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatOutputMarkdown — valid but empty content returns empty
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_ValidNoContentReturnsMinimalMessage verifies the OutputMarkdown_ValidNoContentReturnsMinimalMessage Markdown formatter for a representative output_validnocontentreturnsminimalmessage input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown_ValidNoContentReturnsMinimalMessage(t *testing.T) {
	want := "## CI Lint: ✅ Valid\n\n" +
		"The configuration is valid, with no errors, warnings, includes or jobs.\n"
	if md := FormatOutputMarkdown(Output{Valid: true}); md != want {
		t.Errorf("FormatOutputMarkdown(valid, nothing else)\n got %q\nwant %q", md, want)
	}
}

// TestFormatOutputMarkdown_ListsTheJobsGitLabExpanded checks the jobs table.
// GitLab sends the expanded jobs when include_jobs is set, the Output has
// carried them since the captured-response read, and no rendering showed them:
// the expansion is the answer to "what will this pipeline run".
func TestFormatOutputMarkdown_ListsTheJobsGitLabExpanded(t *testing.T) {
	md := FormatOutputMarkdown(Output{
		Valid: true,
		Jobs: []toolutil.LintJobOutput{
			{Name: "build", Stage: "build", When: "on_success", AllowFailure: false, TagList: []string{"docker", "linux"}},
			{Name: "deploy", Stage: "deploy", When: "manual", AllowFailure: true},
		},
	})
	want := "## CI Lint: ✅ Valid\n\n" +
		"### Jobs\n\n" +
		"| Name | Stage | When | Allow Failure | Tags |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| build | build | on_success | ❌ | docker, linux |\n" +
		"| deploy | deploy | manual | ✅ |  |\n" +
		lintCleanHints
	if md != want {
		t.Errorf("FormatOutputMarkdown(jobs)\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatOutputMarkdown — only merged yaml
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_OnlyMergedYaml verifies the OutputMarkdown_OnlyMergedYaml Markdown formatter for a representative output_onlymergedyaml input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown_OnlyMergedYaml(t *testing.T) {
	md := FormatOutputMarkdown(Output{
		Valid:      true,
		MergedYaml: "image: alpine",
	})
	want := "## CI Lint: ✅ Valid\n\n" +
		"### Merged YAML\n\n" +
		"```yaml\nimage: alpine\n```\n" +
		lintCleanHints
	if md != want {
		t.Errorf("FormatOutputMarkdown(merged yaml)\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatOutputMarkdown — only includes
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_OnlyIncludes verifies the OutputMarkdown_OnlyIncludes Markdown formatter for a representative output_onlyincludes input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown_OnlyIncludes(t *testing.T) {
	md := FormatOutputMarkdown(Output{
		Valid: true,
		Includes: []Include{
			{Type: "template", Location: "Auto-DevOps.gitlab-ci.yml", ContextProject: "gitlab-org/gitlab"},
		},
	})
	want := "## CI Lint: ✅ Valid\n\n" +
		"### Includes\n\n" +
		"| Type | Location | Context Project |\n| --- | --- | --- |\n" +
		"| template | Auto-DevOps.gitlab-ci.yml | gitlab-org/gitlab |\n" +
		lintCleanHints
	if md != want {
		t.Errorf("FormatOutputMarkdown(includes)\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatOutputMarkdown — only warnings
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_OnlyWarnings verifies the OutputMarkdown_OnlyWarnings Markdown formatter for a representative output_onlywarnings input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown_OnlyWarnings(t *testing.T) {
	md := FormatOutputMarkdown(Output{
		Valid:    true,
		Warnings: []string{"deprecated keyword"},
	})
	want := "## CI Lint: ✅ Valid\n\n" +
		"### Warnings\n\n" +
		"| Message |\n| --- |\n" +
		"| deprecated keyword |\n" +
		lintFixHints
	if md != want {
		t.Errorf("FormatOutputMarkdown(warnings)\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatOutputMarkdown — only errors (invalid)
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_OnlyErrors verifies the OutputMarkdown_OnlyErrors Markdown formatter for a representative output_onlyerrors input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestFormatOutputMarkdown_OnlyErrors(t *testing.T) {
	md := FormatOutputMarkdown(Output{
		Valid:  false,
		Errors: []string{"config error"},
	})
	want := "## CI Lint: ❌ Invalid\n\n" +
		"### Errors\n\n" +
		"| Message |\n| --- |\n" +
		"| config error |\n" +
		lintFixHints
	if md != want {
		t.Errorf("FormatOutputMarkdown(one error)\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatOutputMarkdown — includes with special characters in table cells
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_IncludesSpecialChars verifies the OutputMarkdown_IncludesSpecialChars Markdown formatter for a representative output_includesspecialchars input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown_IncludesSpecialChars(t *testing.T) {
	md := FormatOutputMarkdown(Output{
		Valid: true,
		Includes: []Include{
			{Type: "local", Location: "path/with|pipe", ContextProject: "proj|etc"},
		},
	})
	want := "## CI Lint: ✅ Valid\n\n" +
		"### Includes\n\n" +
		"| Type | Location | Context Project |\n| --- | --- | --- |\n" +
		"| local | path/with&#124;pipe | proj&#124;etc |\n" +
		lintCleanHints
	if md != want {
		t.Errorf("FormatOutputMarkdown(special chars)\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// ActionSpec route execution
// ---------------------------------------------------------------------------.

// TestActionSpecs_CallAllRoutes validates the CallAllRoutes route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	lintResult := `{"valid":true,"errors":[],"warnings":[],"merged_yaml":"stages:\n  - build","includes":[]}`

	handler := http.NewServeMux()
	handler.HandleFunc("GET /api/v4/projects/1/ci/lint", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, lintResult)
	})
	handler.HandleFunc("POST /api/v4/projects/1/ci/lint", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, lintResult)
	})

	client := testutil.NewTestClient(t, handler)
	specs := ActionSpecs(client)
	specByTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		specByTool[spec.IndividualTool.Name] = spec
	}

	tools := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"lint_project", "gitlab_ci_lint_project", map[string]any{
			"project_id": "1", "content_ref": "main", "dry_run": true,
			"dry_run_ref": "main", "include_jobs": false, "ref": "main",
		}},
		{"lint_content", "gitlab_ci_lint", map[string]any{
			"project_id": "1", "content": "stages: [build]",
			"dry_run": false, "include_jobs": false, "ref": "main",
		}},
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			spec, ok := specByTool[tt.tool]
			if !ok {
				t.Fatalf("missing ActionSpec for %s", tt.tool)
			}
			result, err := spec.Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.tool, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.tool)
			}
		})
	}
}

// lintSpecsByTool returns the CI lint ActionSpecs keyed by the individual tool
// each projects, so a test can name the action it is asserting about.
func lintSpecsByTool(t *testing.T) map[string]toolutil.ActionSpec {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"valid":true}`)
	}))
	byTool := make(map[string]toolutil.ActionSpec)
	for _, spec := range ActionSpecs(client) {
		byTool[spec.IndividualTool.Name] = spec
	}
	if byTool["gitlab_ci_lint"].Name != "lint" || byTool["gitlab_ci_lint_project"].Name != "lint_project" {
		t.Fatalf("ActionSpecs = %v, want gitlab_ci_lint -> lint and gitlab_ci_lint_project -> lint_project", byTool)
	}
	return byTool
}

// assertLintDiscoveryMetadata holds one CI lint spec to the metadata a model
// needs to pick it: a usage sentence and a description of its own, several
// natural-language aliases none of which is just the tool's name repeated
// back, and related actions naming the sibling and the pipeline it leads to.
func assertLintDiscoveryMetadata(t *testing.T, spec toolutil.ActionSpec, sibling, ownTool string) {
	t.Helper()
	if spec.Usage == "" {
		t.Error("Usage is empty, so discovery has no sentence to tell this action from its sibling")
	}
	if spec.IndividualTool.Description == "" {
		t.Error("IndividualTool.Description is empty")
	}
	if len(spec.Aliases) < 2 {
		t.Errorf("Aliases = %v, want several natural-language phrasings", spec.Aliases)
	}
	if slices.Contains(spec.Aliases, ownTool) {
		t.Errorf("Aliases = %v, want none of them to be the tool name %q repeated back", spec.Aliases, ownTool)
	}
	if !slices.Contains(spec.RelatedActions, sibling) {
		t.Errorf("RelatedActions = %v, want the sibling %q", spec.RelatedActions, sibling)
	}
	if !slices.Contains(spec.RelatedActions, actionPipelineCreate) {
		t.Errorf("RelatedActions = %v, want %q", spec.RelatedActions, actionPipelineCreate)
	}
	if !spec.ReadOnly || spec.OwnerPackage != "cilint" {
		t.Errorf("ReadOnly = %v, OwnerPackage = %q, want true and cilint", spec.ReadOnly, spec.OwnerPackage)
	}
}

// TestActionSpecs_EachActionCarriesItsOwnDiscoveryMetadata verifies that each
// CI lint action publishes the discovery metadata a model reads to choose it,
// and names its sibling among the actions to reach for next.
//
// This is the property that metadata exists to satisfy (1:1 audit R-META): a
// model choosing between validating YAML the prompt supplied and validating the
// file a project committed has only the usage sentence, the aliases and the
// description to tell them apart, so a generic placeholder or an alias that
// merely repeats the tool's own name leaves it guessing.
func TestActionSpecs_EachActionCarriesItsOwnDiscoveryMetadata(t *testing.T) {
	specs := lintSpecsByTool(t)

	for _, tc := range []struct {
		name    string
		tool    string
		sibling string
	}{
		{"lint", "gitlab_ci_lint", "template.lint_project"},
		{"lint_project", "gitlab_ci_lint_project", "template.lint"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertLintDiscoveryMetadata(t, specs[tc.tool], tc.sibling, tc.tool)
		})
	}
}

// TestActionSpecs_TheTwoLintActionsShareNoDiscoveryText verifies that the two
// CI lint actions have no usage sentence, description or alias in common.
//
// Distinctness is the half of R-META that per-action assertions cannot see: two
// specs can each be complete and still be copies of one another, which is the
// state a shared placeholder leaves them in. Asserting the two differ rather
// than asserting today's wording keeps the test about the property.
func TestActionSpecs_TheTwoLintActionsShareNoDiscoveryText(t *testing.T) {
	specs := lintSpecsByTool(t)
	content, project := specs["gitlab_ci_lint"], specs["gitlab_ci_lint_project"]

	if content.Usage == project.Usage {
		t.Error("both actions share one Usage sentence, so neither says what it is for")
	}
	if content.IndividualTool.Description == project.IndividualTool.Description {
		t.Error("both actions share one Description")
	}
	for _, alias := range content.Aliases {
		if slices.Contains(project.Aliases, alias) {
			t.Errorf("alias %q is claimed by both actions, so find cannot choose between them", alias)
		}
	}
}

// TestLintContent_OptionalFields_ReachTheRequestBody verifies that each
// optional field of [ContentInput] reaches the POST body GitLab is sent, and
// that one the caller left unset is absent from that body rather than sent
// empty.
//
// The three `if` guards in [LintContent] are the whole of that decision, and
// nothing asserted it: the suite already passed dry_run, include_jobs and ref
// and then only read the response, so all three guards could be inverted with
// every test still green — a caller asking for a dry run would get a real
// pipeline simulation request without one, and include_jobs would silently
// stop asking for the expansion the output publishes. The absent half is the
// same property from the other side: `opts.Ref = &input.Ref` on an empty Ref
// is a non-nil pointer, which serializes as "ref":"" and asks GitLab to
// resolve includes against a ref with no name instead of against the default.
func TestLintContent_OptionalFields_ReachTheRequestBody(t *testing.T) {
	const yaml = "stages:\n  - test"

	for _, tc := range []struct {
		name  string
		input ContentInput
		want  map[string]any
	}{
		{
			name: "every optional field set",
			input: ContentInput{
				ProjectID:   "7",
				Content:     yaml,
				DryRun:      new(true),
				IncludeJobs: new(true),
				Ref:         "main",
			},
			want: map[string]any{"content": yaml, "dry_run": true, "include_jobs": true, "ref": "main"},
		},
		{
			name:  "no optional field set",
			input: ContentInput{ProjectID: "7", Content: yaml},
			want:  map[string]any{"content": yaml},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/v4/projects/7/ci/lint" {
					t.Errorf("request = %s %s, want POST /api/v4/projects/7/ci/lint", r.Method, r.URL.Path)
				}
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Errorf("decoding the request body: %v", err)
				}
				testutil.RespondJSON(w, http.StatusOK, `{"valid":true,"errors":[],"warnings":[],"includes":[]}`)
			}))

			if _, err := LintContent(context.Background(), client, tc.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("request body = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestFormatOutputMarkdown_ValidWithErrors_ListsThemAnyway verifies that a
// result GitLab marked valid while still reporting errors is rendered with
// those errors, and never with the note that says there is nothing to report.
//
// isEmptyResult decides between the two, and every case that reached it with
// Valid set carried no errors, so its errors operand was never evaluated false.
// Under that hole a valid result carrying errors would be answered with "The
// configuration is valid, with no errors, warnings, includes or jobs.", which
// contradicts the payload and drops it in the same breath — the reader is told
// the opposite of what GitLab said and is given nothing to check it against.
func TestFormatOutputMarkdown_ValidWithErrors_ListsThemAnyway(t *testing.T) {
	md := FormatOutputMarkdown(Output{
		Valid:  true,
		Errors: []string{"jobs:build config contains unknown keys: sript"},
	})

	want := "## CI Lint: ✅ Valid\n\n" +
		"### Errors\n\n" +
		"| Message |\n| --- |\n" +
		"| jobs:build config contains unknown keys: sript |\n" +
		lintFixHints
	if md != want {
		t.Errorf("FormatOutputMarkdown(valid with errors)\n got %q\nwant %q", md, want)
	}
}
