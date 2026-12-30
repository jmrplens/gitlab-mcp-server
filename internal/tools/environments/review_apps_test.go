// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package environments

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

// reviewAppsPath is the route the review app deletion sends, for project 42.
const reviewAppsPath = "/api/v4/projects/42/environments/review_apps"

// reviewAppsAnswer is what GitLab answers a review app deletion with: one
// scheduled review app carrying every field of EnvironmentBasic and none the
// caller may not delete.
const reviewAppsAnswer = `{
	"scheduled_entries":[{"id":387,"name":"review/023f1bce01229c686a73","slug":"review-023f1bce01-3uxznk","external_url":"https://review.example.com","created_at":"2026-01-02T03:04:05.000Z","updated_at":"2026-01-03T03:04:05.000Z"}],
	"unprocessable_entries":[]
}`

// TestDeleteReviewApps_SendsOnlyTheParamsGiven asserts that the deletion
// sends DELETE to the project's review_apps route, puts each param the
// caller gave in the query under GitLab's name, and leaves out each one the
// caller did not, so GitLab's defaults apply to it.
func TestDeleteReviewApps_SendsOnlyTheParamsGiven(t *testing.T) {
	limit := int64(5)
	dryRun := false
	cases := []struct {
		name  string
		input DeleteReviewAppsInput
		want  url.Values
	}{
		{name: "nothing given", input: DeleteReviewAppsInput{ProjectID: "42"}, want: url.Values{}},
		{
			name:  "every param",
			input: DeleteReviewAppsInput{ProjectID: "42", Before: "2026-01-01T01:00:00+01:00", Limit: &limit, DryRun: &dryRun},
			want:  url.Values{"before": {"2026-01-01T01:00:00+01:00"}, "limit": {"5"}, "dry_run": {"false"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotMethod string
			var gotQuery url.Values
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != reviewAppsPath {
					testutil.RespondJSON(w, http.StatusNotFound, msgNotFoundBody)
					return
				}
				gotMethod = r.Method
				gotQuery = r.URL.Query()
				testutil.RespondJSON(w, http.StatusOK, reviewAppsAnswer)
			}))
			if _, err := DeleteReviewApps(context.Background(), client, tc.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if gotMethod != http.MethodDelete {
				t.Errorf("method = %s, want DELETE", gotMethod)
			}
			if len(gotQuery) != len(tc.want) {
				t.Errorf("query = %v, want %v", gotQuery, tc.want)
			}
			for key, want := range tc.want {
				if got := gotQuery.Get(key); got != want[0] {
					t.Errorf("query %s = %q, want %q", key, got, want[0])
				}
			}
		})
	}
}

// TestDeleteReviewApps_DecodesTheAnswer asserts that every field of a
// scheduled review app reaches the output, the times in RFC 3339, that an
// empty list stays an empty list, and that dry_run reports what GitLab ran:
// a dry run when the caller left it unset or set it, a scheduling only when
// the caller set it to false.
func TestDeleteReviewApps_DecodesTheAnswer(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name   string
		dryRun *bool
		want   bool
	}{
		{name: "unset", dryRun: nil, want: true},
		{name: "true", dryRun: &yes, want: true},
		{name: "false", dryRun: &no, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, reviewAppsAnswer)
			}))
			out, err := DeleteReviewApps(context.Background(), client, DeleteReviewAppsInput{ProjectID: "42", DryRun: tc.dryRun})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if out.DryRun != tc.want {
				t.Errorf("DryRun = %v, want %v", out.DryRun, tc.want)
			}
			if len(out.ScheduledEntries) != 1 {
				t.Fatalf("ScheduledEntries = %+v, want one", out.ScheduledEntries)
			}
			want := ReviewAppOutput{
				ID: 387, Name: "review/023f1bce01229c686a73", Slug: "review-023f1bce01-3uxznk",
				ExternalURL: "https://review.example.com", CreatedAt: "2026-01-02T03:04:05Z", UpdatedAt: "2026-01-03T03:04:05Z",
			}
			if got := out.ScheduledEntries[0]; got != want {
				t.Errorf("scheduled entry = %+v, want %+v", got, want)
			}
			if out.UnprocessableEntries == nil || len(out.UnprocessableEntries) != 0 {
				t.Errorf("UnprocessableEntries = %#v, want an empty list", out.UnprocessableEntries)
			}
		})
	}
}

// TestDeleteReviewApps_RefusedBeforeAnyRequest asserts that a call with no
// project, a limit outside the bounds GitLab declares, a time that does not
// parse or a canceled context is refused by name without anything reaching
// GitLab, which the forbidding mock is what checks.
func TestDeleteReviewApps_RefusedBeforeAnyRequest(t *testing.T) {
	zero, over := int64(0), int64(1001)
	cases := []struct {
		name  string
		ctx   func(*testing.T) context.Context
		input DeleteReviewAppsInput
		want  string
	}{
		{name: "no project", input: DeleteReviewAppsInput{}, want: "project_id is required"},
		{name: "limit below one", input: DeleteReviewAppsInput{ProjectID: "42", Limit: &zero}, want: "limit must be between 1 and 1000"},
		{name: "limit above 1000", input: DeleteReviewAppsInput{ProjectID: "42", Limit: &over}, want: "limit must be between 1 and 1000"},
		{name: "unparseable time", input: DeleteReviewAppsInput{ProjectID: "42", Before: "last month"}, want: "before"},
		{name: "canceled", ctx: testutil.CancelledCtx, input: DeleteReviewAppsInput{ProjectID: "42"}, want: context.Canceled.Error()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			ctx := context.Background()
			if tc.ctx != nil {
				ctx = tc.ctx(t)
			}
			_, err := DeleteReviewApps(ctx, client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("DeleteReviewApps error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

// TestDeleteReviewApps_Refusals_CarryTheirHint asserts that each refusal
// opens by naming the operation and carries the hint for its cause: GitLab's
// 400 for nothing to schedule names the review/ folder and the default time,
// its 401 for a caller who may not delete names the role, and a 409 for a
// request already running carries neither.
func TestDeleteReviewApps_Refusals_CarryTheirHint(t *testing.T) {
	const (
		noneHint = "review/ folder"
		roleHint = "Developer role"
	)
	cases := []struct {
		name   string
		status int
		body   string
		want   string
		absent []string
	}{
		{
			name: "nothing to schedule", status: http.StatusBadRequest,
			body: `{"message":{"scheduled_entries":[],"unprocessable_entries":[],"message":"No environments found for scheduled deletion."}}`,
			want: noneHint, absent: []string{roleHint},
		},
		{
			name: "may not delete", status: http.StatusUnauthorized,
			body: `{"message":{"scheduled_entries":[],"unprocessable_entries":[],"message":"You do not have permission to destroy environments in this project"}}`,
			want: roleHint, absent: []string{noneHint},
		},
		{
			name: "already running", status: http.StatusConflict,
			body: `{"message":{"scheduled_entries":[],"unprocessable_entries":[],"message":"Another process is already processing a delete request. Please retry later."}}`,
			want: "environmentDeleteReviewApps", absent: []string{noneHint, roleHint},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, tc.body)
			}))
			_, err := DeleteReviewApps(context.Background(), client, DeleteReviewAppsInput{ProjectID: "42"})
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if !strings.HasPrefix(err.Error(), "environmentDeleteReviewApps: ") {
				t.Errorf("error %q does not open by naming the operation", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not name %q", err, tc.want)
			}
			for _, absent := range tc.absent {
				if strings.Contains(err.Error(), absent) {
					t.Errorf("error %q names %q, which belongs to another refusal", err, absent)
				}
			}
		})
	}
}

// TestDeleteReviewApps_BadRequest_NamesTheUnprocessableReviewApps asserts
// that GitLab's 400 names, after the operation, the review apps it lists
// under message.unprocessable_entries as ones the token may not delete, each
// flattened onto one line and at most twenty with a count of the rest, and
// keeps the hint about what GitLab schedules; a 400 that lists none, or whose
// body is not that shape, carries the hint alone.
func TestDeleteReviewApps_BadRequest_NamesTheUnprocessableReviewApps(t *testing.T) {
	const (
		noneHint  = "review/ folder"
		refused   = "the token may not delete these review apps"
		gitlabMsg = "No environments found for scheduled deletion."
	)
	entries := make([]string, 0, 22)
	for i := range 22 {
		entries = append(entries, fmt.Sprintf(`{"id":%d,"name":"review/app-%02d","slug":"review-app-%02d"}`, i+1, i, i))
	}
	cases := []struct {
		name   string
		body   string
		want   []string
		absent []string
	}{
		{
			name:   "two protected review apps",
			body:   `{"message":{"scheduled_entries":[],"unprocessable_entries":[{"id":3,"name":"review/fix","slug":"review-fix"},{"id":4,"name":"review/line\nbreak","slug":"review-line"}],"message":"` + gitlabMsg + `"}}`,
			want:   []string{refused + ": review/fix, review/line break;", noneHint},
			absent: []string{"more"},
		},
		{
			name:   "more than twenty",
			body:   `{"message":{"scheduled_entries":[],"unprocessable_entries":[` + strings.Join(entries, ",") + `],"message":"` + gitlabMsg + `"}}`,
			want:   []string{"review/app-00", "review/app-19 and 2 more", noneHint},
			absent: []string{"review/app-20", "review/app-21"},
		},
		{
			name:   "only nameless entries",
			body:   `{"message":{"scheduled_entries":[],"unprocessable_entries":[{"id":5,"name":"","slug":""}],"message":"` + gitlabMsg + `"}}`,
			want:   []string{noneHint},
			absent: []string{refused},
		},
		{
			name:   "none listed",
			body:   `{"message":{"scheduled_entries":[],"unprocessable_entries":[],"message":"` + gitlabMsg + `"}}`,
			want:   []string{noneHint},
			absent: []string{refused},
		},
		{
			name:   "not the route's shape",
			body:   `{"message":"limit does not have a valid value"}`,
			want:   []string{noneHint},
			absent: []string{refused},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusBadRequest, tc.body)
			}))
			_, err := DeleteReviewApps(context.Background(), client, DeleteReviewAppsInput{ProjectID: "42"})
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if !strings.HasPrefix(err.Error(), "environmentDeleteReviewApps: ") {
				t.Errorf("error %q does not open by naming the operation", err)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not carry %q", err, want)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(err.Error(), absent) {
					t.Errorf("error %q carries %q", err, absent)
				}
			}
		})
	}
}

// TestUnprocessableReviewApps_ErrorNotFromGitLab_NamesNone asserts that an
// error that is not GitLab's answer names no review app.
func TestUnprocessableReviewApps_ErrorNotFromGitLab_NamesNone(t *testing.T) {
	if got := unprocessableReviewApps(errors.New("connection reset")); got != "" {
		t.Errorf("unprocessableReviewApps() = %q, want nothing", got)
	}
}

// TestDeleteReviewApps_RequestNotBuilt_EndsTheDeletion asserts that a request
// the client refuses to build ends the deletion with that error under its
// operation, the deletion's one request being the refused one.
func TestDeleteReviewApps_RequestNotBuilt_EndsTheDeletion(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := DeleteReviewApps(t.Context(), client, DeleteReviewAppsInput{ProjectID: "42"})
	refused.AssertOnly(t, err, http.MethodDelete, reviewAppsPath)
	if err == nil || !strings.HasPrefix(err.Error(), "environmentDeleteReviewApps: ") {
		t.Errorf("error = %v, want it under the operation", err)
	}
}

// TestDeleteReviewApps_PassesTheContext asserts that the request carries the
// caller's context: cancelled when the request arrives, the call ends in
// context.Canceled rather than with GitLab's answer.
func TestDeleteReviewApps_PassesTheContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, reviewAppsAnswer)
	})
	if _, err := DeleteReviewApps(ctx, client, DeleteReviewAppsInput{ProjectID: "42"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
	}
}

// TestFormatDeleteReviewAppsMarkdown pins the card of a review app deletion:
// a dry run says nothing was scheduled and offers the scheduling, a real one
// says when GitLab deletes, both list the review apps with their names
// escaped, and an empty list writes no table.
func TestFormatDeleteReviewAppsMarkdown(t *testing.T) {
	entry := ReviewAppOutput{ID: 387, Name: "review/a|b", Slug: "review-a-b", CreatedAt: "2026-01-02T03:04:05Z"}
	cases := []struct {
		name   string
		out    DeleteReviewAppsOutput
		want   []string
		absent []string
	}{
		{
			name:   "dry run",
			out:    DeleteReviewAppsOutput{DryRun: true, ScheduledEntries: []ReviewAppOutput{entry}, UnprocessableEntries: []ReviewAppOutput{}},
			want:   []string{"Review Apps: Dry Run", "Nothing was scheduled", "review/a&#124;b", "387", actionEnvironmentDeleteReviewApps, "### Scheduled"},
			absent: []string{"### Unprocessable", "a week after this request"},
		},
		{
			name:   "scheduled",
			out:    DeleteReviewAppsOutput{DryRun: false, ScheduledEntries: []ReviewAppOutput{entry}, UnprocessableEntries: []ReviewAppOutput{entry}},
			want:   []string{"Review Apps: Scheduled for Deletion", "a week after this request", "### Scheduled", "### Unprocessable", actionEnvironmentList},
			absent: []string{"Nothing was scheduled"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatDeleteReviewAppsMarkdown(tc.out)
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("card lacks %q:\n%s", want, got)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(got, absent) {
					t.Errorf("card carries %q:\n%s", absent, got)
				}
			}
		})
	}
}
