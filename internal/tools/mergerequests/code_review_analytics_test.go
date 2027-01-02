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
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// codeReviewPath is the route merge_request.code_review_analytics sends.
const codeReviewPath = "/api/v4/analytics/code_review"

// codeReviewAnswer is one row as
// API::Entities::Analytics::CodeReview::MergeRequest renders it: a merge
// request in review for 5 hours with one approver and a title a Markdown
// table would break on.
const codeReviewAnswer = `[{
	"id":700,"iid":7,"project_id":42,"title":"Fix | parser","description":"d","state":"opened",
	"created_at":"2026-01-02T03:04:05.000Z","updated_at":"2026-01-03T03:04:05.000Z",
	"web_url":"https://gitlab.example.com/g/p/-/merge_requests/7",
	"milestone":{"id":3,"iid":1,"project_id":42,"title":"v1","state":"active"},
	"author":{"id":1,"username":"ann","name":"Ann","state":"active","locked":false,"web_url":"https://gitlab.example.com/ann"},
	"approved_by":[{"id":2,"username":"bob","name":"Bob","state":"active","locked":false}],
	"notes_count":4,"review_time":5,"diff_stats":{"additions":10,"deletions":3,"commits_count":2}
}]`

// TestCodeReviewAnalytics_SendsTheQueryAndDecodesThePage asserts that the
// list sends the project, the filters and their negations, and the page,
// each only when given, labels as arrays, and that a row reaches the output
// with its metrics and its times in RFC 3339.
func TestCodeReviewAnalytics_SendsTheQueryAndDecodesThePage(t *testing.T) {
	cases := []struct {
		name  string
		input CodeReviewAnalyticsInput
		want  url.Values
	}{
		{name: "project only", input: CodeReviewAnalyticsInput{ProjectID: 42}, want: url.Values{"project_id": {"42"}}},
		{
			name: "every filter",
			input: CodeReviewAnalyticsInput{
				ProjectID: 42, LabelName: []string{"bug", "ui"}, MilestoneTitle: "v1",
				NotLabelName: []string{"wip"}, NotMilestoneTitle: "v0",
				PaginationInput: toolutil.PaginationInput{Page: 2, PerPage: 5},
			},
			want: url.Values{
				"project_id": {"42"}, "label_name[]": {"bug", "ui"}, "milestone_title": {"v1"},
				"not[label_name][]": {"wip"}, "not[milestone_title]": {"v0"}, "page": {"2"}, "per_page": {"5"},
			},
		},
		{
			name:  "one milestone left out",
			input: CodeReviewAnalyticsInput{ProjectID: 42, NotMilestoneTitle: "v0"},
			want:  url.Values{"project_id": {"42"}, "not[milestone_title]": {"v0"}},
		},
		{
			name:  "one label left out",
			input: CodeReviewAnalyticsInput{ProjectID: 42, NotLabelName: []string{"wip"}},
			want:  url.Values{"project_id": {"42"}, "not[label_name][]": {"wip"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotQuery url.Values
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != codeReviewPath {
					testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
					return
				}
				gotQuery = r.URL.Query()
				testutil.RespondJSONWithPagination(w, http.StatusOK, codeReviewAnswer,
					testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			}))
			out, err := CodeReviewAnalytics(context.Background(), client, tc.input)
			if err != nil {
				t.Fatalf("CodeReviewAnalytics() unexpected error: %v", err)
			}
			assertExactQuery(t, gotQuery, tc.want)
			if len(out.MergeRequests) != 1 {
				t.Fatalf("MergeRequests = %+v, want one", out.MergeRequests)
			}
			mr := out.MergeRequests[0]
			if mr.IID != 7 || mr.NotesCount != 4 || mr.ReviewTime == nil || *mr.ReviewTime != 5 || len(mr.ApprovedBy) != 1 ||
				mr.Author == nil || mr.Author.Username != "ann" || mr.Milestone == nil || mr.Milestone.Title != "v1" ||
				mr.DiffStats == nil || mr.DiffStats.Additions == nil || *mr.DiffStats.Additions != 10 ||
				mr.CreatedAt != "2026-01-02T03:04:05Z" {
				t.Errorf("row = %+v, want the metrics GitLab sent", mr)
			}
		})
	}
}

// TestCodeReviewAnalytics_RowWithoutReview_PublishesNoReviewTime asserts that
// a merge request no review started on keeps review_time absent and its
// approvers an empty list.
func TestCodeReviewAnalytics_RowWithoutReview_PublishesNoReviewTime(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"iid":2,"project_id":42,"title":"t","state":"opened","web_url":"u","approved_by":null,"notes_count":0,"review_time":null,"diff_stats":null}]`)
	}))
	out, err := CodeReviewAnalytics(context.Background(), client, CodeReviewAnalyticsInput{ProjectID: 42})
	if err != nil {
		t.Fatalf("CodeReviewAnalytics() unexpected error: %v", err)
	}
	mr := out.MergeRequests[0]
	if mr.ReviewTime != nil || mr.ApprovedBy == nil || len(mr.ApprovedBy) != 0 || mr.DiffStats != nil {
		t.Errorf("row = %+v, want no review time, an empty approver list and no diff stats", mr)
	}
	if cell := codeReviewDiffCell(mr.DiffStats); cell != "-" {
		t.Errorf("diff cell = %q, want -", cell)
	}
}

// TestCodeReviewAnalytics_RefusedBeforeAnyRequest asserts that a call without
// a numeric project, or with a context already canceled, is refused before
// anything reaches GitLab.
func TestCodeReviewAnalytics_RefusedBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		name string
		ctx  func(*testing.T) context.Context
		want string
	}{
		{name: "no project", want: "project_id is required"},
		{name: "canceled", ctx: testutil.CancelledCtx, want: context.Canceled.Error()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			input := CodeReviewAnalyticsInput{}
			if tc.ctx != nil {
				ctx, input.ProjectID = tc.ctx(t), 42
			}
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if _, err := CodeReviewAnalytics(ctx, client, input); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

// TestCodeReviewAnalytics_Refusals_CarryTheirHint asserts that a 404 or a
// refusal names the license and the role, and a server error does not.
func TestCodeReviewAnalytics_Refusals_CarryTheirHint(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		wantHint bool
	}{
		{name: "not found", status: http.StatusNotFound, wantHint: true},
		{name: "forbidden", status: http.StatusForbidden, wantHint: true},
		{name: "server error", status: http.StatusInternalServerError, wantHint: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, `{"message":"refused"}`)
			}))
			_, err := CodeReviewAnalytics(context.Background(), client, CodeReviewAnalyticsInput{ProjectID: 42})
			if err == nil || strings.Contains(err.Error(), hintCodeReviewAnalyticsRefused) != tc.wantHint {
				t.Errorf("error = %v, want the hint %t", err, tc.wantHint)
			}
		})
	}
}

// TestCodeReviewAnalytics_PassesTheCallersContext asserts that the request
// carries the caller's context.
func TestCodeReviewAnalytics_PassesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
	if _, err := CodeReviewAnalytics(ctx, client, CodeReviewAnalyticsInput{ProjectID: 42}); !errors.Is(err, context.Canceled) {
		t.Errorf("CodeReviewAnalytics error = %v, want context.Canceled", err)
	}
}

// TestFormatCodeReviewAnalyticsMarkdown_RendersTheTable asserts that the
// table links the merge request, escapes its title, links its author, shows
// the review hours and the change size, and that an empty page says so.
func TestFormatCodeReviewAnalyticsMarkdown_RendersTheTable(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, codeReviewAnswer)
	}))
	out, err := CodeReviewAnalytics(context.Background(), client, CodeReviewAnalyticsInput{ProjectID: 42})
	if err != nil {
		t.Fatalf("CodeReviewAnalytics() unexpected error: %v", err)
	}
	md := FormatCodeReviewAnalyticsMarkdown(out)
	for _, want := range []string{"Code Review Analytics", "[!7](https://gitlab.example.com/g/p/-/merge_requests/7)", "Fix &#124; parser", "@ann", "| 5 |", "+10/-3"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown does not hold %q:\n%s", want, md)
			}
		})
	}
	if got := FormatCodeReviewAnalyticsMarkdown(CodeReviewAnalyticsOutput{}); !strings.Contains(got, "No open merge requests") {
		t.Errorf("empty markdown = %q", got)
	}
}

// TestFormatCodeReviewAnalyticsMarkdown_RowWithoutAuthorOrReview_LeavesTheCells
// asserts that a merge request with no author and no review started keeps its
// row, with the author's cell empty and a dash for the hours and the size.
func TestFormatCodeReviewAnalyticsMarkdown_RowWithoutAuthorOrReview_LeavesTheCells(t *testing.T) {
	md := FormatCodeReviewAnalyticsMarkdown(CodeReviewAnalyticsOutput{MergeRequests: []CodeReviewMergeRequestOutput{{IID: 2, Title: "Parser"}}})
	if want := "| !2 | Parser |  | 0 | 0 | - | - |"; !strings.Contains(md, want) {
		t.Errorf("markdown does not hold the row %q:\n%s", want, md)
	}
}

// TestCodeReviewDiffCell_SaysWhatGitLabCounted asserts that the size of a
// change is a dash only when neither count came, and that a count that came
// alone is written beside a zero.
func TestCodeReviewDiffCell_SaysWhatGitLabCounted(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stats *CodeReviewDiffStatsOutput
		want  string
	}{
		{name: "no stats", want: "-"},
		{name: "no counts", stats: &CodeReviewDiffStatsOutput{}, want: "-"},
		{name: "additions alone", stats: &CodeReviewDiffStatsOutput{Additions: new(int64(10))}, want: "+10/-0"},
		{name: "deletions alone", stats: &CodeReviewDiffStatsOutput{Deletions: new(int64(3))}, want: "+0/-3"},
		{name: "both", stats: &CodeReviewDiffStatsOutput{Additions: new(int64(10)), Deletions: new(int64(3))}, want: "+10/-3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := codeReviewDiffCell(tc.stats); got != tc.want {
				t.Errorf("codeReviewDiffCell() = %q, want %q", got, tc.want)
			}
		})
	}
}
