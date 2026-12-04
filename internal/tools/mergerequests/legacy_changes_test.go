// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergerequests

import (
	"context"
	"errors"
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
	})
}
