// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergerequests

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// legacyChangesPath is the route merge_request.legacy_changes sends for !7 of
// project 42.
const legacyChangesPath = "/api/v4/projects/42/merge_requests/7/changes"

// legacyChangesAnswer is API::Entities::MergeRequestChanges trimmed to what
// the test reads: the merge request, two changed files, one of them renamed,
// and the overflow flag.
const legacyChangesAnswer = `{
	"id":700,"iid":7,"project_id":42,"title":"Change things","state":"opened",
	"source_branch":"feature","target_branch":"main","web_url":"https://gitlab.example.com/g/p/-/merge_requests/7",
	"changes":[
		{"old_path":"a.go","new_path":"a.go","a_mode":"100644","b_mode":"100644","diff":"@@ -1 +1 @@\n-old\n+new\n","new_file":false,"renamed_file":false,"deleted_file":false},
		{"old_path":"old.md","new_path":"new.md","a_mode":"100644","b_mode":"100644","diff":"","new_file":false,"renamed_file":true,"deleted_file":false}
	],
	"overflow":true
}`

// TestLegacyChanges_SendsTheRouteAndDecodesTheChanges asserts that the read
// sends GET .../changes with the two flags only when the caller set them,
// and publishes the merge request, each changed file and the overflow flag,
// the two keys client-go's MergeRequest does not model.
func TestLegacyChanges_SendsTheRouteAndDecodesTheChanges(t *testing.T) {
	yes := true
	cases := []struct {
		name  string
		input LegacyChangesInput
		want  url.Values
	}{
		{name: "no flag", input: LegacyChangesInput{ProjectID: "42", MRIID: 7}, want: url.Values{}},
		{name: "both flags", input: LegacyChangesInput{ProjectID: "42", MRIID: 7, AccessRawDiffs: &yes, Unidiff: &yes}, want: url.Values{"access_raw_diffs": {"true"}, "unidiff": {"true"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotQuery url.Values
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != legacyChangesPath {
					testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
					return
				}
				gotQuery = r.URL.Query()
				testutil.RespondJSON(w, http.StatusOK, legacyChangesAnswer)
			}))
			out, err := LegacyChanges(context.Background(), client, tc.input)
			if err != nil {
				t.Fatalf("LegacyChanges() unexpected error: %v", err)
			}
			assertExactQuery(t, gotQuery, tc.want)
			if out.MergeRequest.IID != 7 || out.MergeRequest.Title != "Change things" {
				t.Errorf("MergeRequest = %+v, want !7", out.MergeRequest)
			}
			if !out.Overflow || len(out.Changes) != 2 || out.Changes[0].Diff == "" || !out.Changes[1].RenamedFile || out.Changes[1].OldPath != "old.md" {
				t.Errorf("changes = %+v overflow=%t, want the two files GitLab sent and overflow", out.Changes, out.Overflow)
			}
		})
	}
}

// TestLegacyChanges_NoChanges_IsAnEmptyList asserts that a merge request
// with no changes publishes [] rather than null.
func TestLegacyChanges_NoChanges_IsAnEmptyList(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":700,"iid":7,"project_id":42,"title":"t","state":"opened","changes":[],"overflow":false}`)
	}))
	out, err := LegacyChanges(context.Background(), client, LegacyChangesInput{ProjectID: "42", MRIID: 7})
	if err != nil {
		t.Fatalf("LegacyChanges() unexpected error: %v", err)
	}
	if out.Changes == nil || len(out.Changes) != 0 {
		t.Errorf("Changes = %#v, want an empty list", out.Changes)
	}
	if md := FormatLegacyChangesMarkdown(out); !strings.Contains(md, "**Files**: 0") || strings.Contains(md, "| Path |") {
		t.Errorf("markdown = %s, want no file counted and no table of files", md)
	}
}

// TestLegacyChanges_ANullChange_IsSkipped asserts that a null among the
// changes publishes the files around it and no empty one.
func TestLegacyChanges_ANullChange_IsSkipped(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":700,"iid":7,"project_id":42,"title":"t","state":"opened","changes":[null,{"old_path":"a.go","new_path":"a.go","diff":""}],"overflow":false}`)
	}))
	out, err := LegacyChanges(context.Background(), client, LegacyChangesInput{ProjectID: "42", MRIID: 7})
	if err != nil {
		t.Fatalf("LegacyChanges() unexpected error: %v", err)
	}
	if len(out.Changes) != 1 || out.Changes[0].NewPath != "a.go" {
		t.Errorf("Changes = %+v, want a.go alone", out.Changes)
	}
}

// TestLegacyChanges_RefusedBeforeAnyRequest asserts that a call missing the
// merge request, or with a context already canceled, is refused before
// anything reaches GitLab.
func TestLegacyChanges_RefusedBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		name  string
		ctx   func(*testing.T) context.Context
		input LegacyChangesInput
		want  string
	}{
		{name: "no project", input: LegacyChangesInput{MRIID: 7}, want: "project_id is required"},
		{name: "no merge request", input: LegacyChangesInput{ProjectID: "42"}, want: "merge_request_iid"},
		{name: "canceled", ctx: testutil.CancelledCtx, input: LegacyChangesInput{ProjectID: "42", MRIID: 7}, want: context.Canceled.Error()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.ctx != nil {
				ctx = tc.ctx(t)
			}
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if _, err := LegacyChanges(ctx, client, tc.input); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

// TestLegacyChanges_NotFound_NamesTheMergeRequest asserts that a 404 sends
// the caller to verify the merge request.
func TestLegacyChanges_NotFound_NamesTheMergeRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))
	_, err := LegacyChanges(context.Background(), client, LegacyChangesInput{ProjectID: "42", MRIID: 7})
	if err == nil || !strings.Contains(err.Error(), hintVerifyMR) {
		t.Errorf("error = %v, want one carrying %q", err, hintVerifyMR)
	}
}

// TestLegacyChanges_PassesTheCallersContext asserts that the SDK call
// carries the caller's context.
func TestLegacyChanges_PassesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, legacyChangesAnswer)
	})
	if _, err := LegacyChanges(ctx, client, LegacyChangesInput{ProjectID: "42", MRIID: 7}); !errors.Is(err, context.Canceled) {
		t.Errorf("LegacyChanges error = %v, want context.Canceled", err)
	}
}

// TestFormatLegacyChangesMarkdown_RendersTheFilesAndDiffs asserts that the
// Markdown holds the merge request, a row per file with its status, the
// diff of the modified file, the overflow warning and the hint to the paged
// diffs.
func TestFormatLegacyChangesMarkdown_RendersTheFilesAndDiffs(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, legacyChangesAnswer)
	}))
	out, err := LegacyChanges(context.Background(), client, LegacyChangesInput{ProjectID: "42", MRIID: 7})
	if err != nil {
		t.Fatalf("LegacyChanges() unexpected error: %v", err)
	}
	md := FormatLegacyChangesMarkdown(out)
	for _, want := range []string{"Changes of !7", "a.go", "modified", "renamed from old.md", "+new", "access_raw_diffs", actionChangesGet} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown does not hold %q:\n%s", want, md)
			}
		})
	}
	t.Run("statuses", func(t *testing.T) {
		if got := legacyChangeStatus(LegacyChangeOutput{NewFile: true}); got != "added" {
			t.Errorf("new file status = %q", got)
		}
		if got := legacyChangeStatus(LegacyChangeOutput{DeletedFile: true}); got != "deleted" {
			t.Errorf("deleted file status = %q", got)
		}
		if got := legacyChangeStatus(LegacyChangeOutput{DeletedFile: true, GeneratedFile: true}); got != "deleted (generated)" {
			t.Errorf("deleted generated file status = %q", got)
		}
	})
}

// TestFormatLegacyChangesMarkdown_GeneratedFile_PatchListedOutOfTheTextUnlessAsked
// drives merge_request.legacy_changes with and without include_generated over
// an answer whose lock file GitLab marks generated, and one generated file that
// came with no patch. Without the input the lock file is marked generated,
// listed with its line counts and its patch left out, while the structured
// changes keep it whole; with it the patch is fenced. The input reaches no
// request, and the file with no patch is never listed as one left out.
func TestFormatLegacyChangesMarkdown_GeneratedFile_PatchListedOutOfTheTextUnlessAsked(t *testing.T) {
	const lockPatch = "@@ -1 +1,2 @@\n-a\n+b\n+c"
	answer := `{"id":1,"iid":7,"title":"Bump","changes":[` +
		`{"old_path":"a.go","new_path":"a.go","diff":"+code","generated_file":false},` +
		`{"old_path":"package-lock.json","new_path":"package-lock.json","diff":"@@ -1 +1,2 @@\n-a\n+b\n+c","generated_file":true},` +
		`{"old_path":"dist/app.js","new_path":"dist/app.js","diff":"","generated_file":true,"collapsed":true}` +
		`],"overflow":false}`
	for _, include := range []bool{false, true} {
		t.Run(fmt.Sprintf("include_generated=%v", include), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Has("include_generated") {
					t.Errorf("include_generated reached GitLab: %s", r.URL.RawQuery)
				}
				testutil.RespondJSON(w, http.StatusOK, answer)
			}))
			out, err := LegacyChanges(context.Background(), client, LegacyChangesInput{ProjectID: "42", MRIID: 7, IncludeGenerated: include})
			if err != nil {
				t.Fatalf("LegacyChanges() unexpected error: %v", err)
			}
			if len(out.Changes) != 3 || out.Changes[1].Diff != lockPatch || !out.Changes[1].GeneratedFile {
				t.Fatalf("structured changes = %+v, want the lock file generated with its whole diff", out.Changes)
			}
			assertLegacyGeneratedMarkdown(t, FormatLegacyChangesMarkdown(out), lockPatch, include)
		})
	}
}

// assertLegacyGeneratedMarkdown checks the Markdown of the answer above: the
// lock file marked generated and the code file's patch fenced either way, the
// lock file's patch fenced only when included and listed with its line counts
// otherwise, and the generated file with no patch never listed as left out.
func assertLegacyGeneratedMarkdown(t *testing.T, md, lockPatch string, include bool) {
	t.Helper()
	if !strings.Contains(md, "| package-lock.json | modified (generated) |\n") {
		t.Errorf("file table does not mark the lock file generated:\n%s", md)
	}
	if !strings.Contains(md, "```diff\n+code\n```") {
		t.Errorf("the code file's patch is not fenced:\n%s", md)
	}
	fenced := strings.Contains(md, "```diff\n"+lockPatch+"\n```")
	if fenced != include {
		t.Errorf("lock file patch fenced = %v, want %v:\n%s", fenced, include, md)
	}
	listed := strings.Contains(md, "| package-lock.json | 2 | 1 |\n") &&
		strings.Contains(md, "Pass include_generated=true to show them.")
	if listed == include {
		t.Errorf("generated list present = %v, want %v:\n%s", listed, !include, md)
	}
	if strings.Contains(md, "| dist/app.js | 0 | 0 |") {
		t.Errorf("a generated file with no patch was listed as one left out:\n%s", md)
	}
}
