// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package runners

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

// runnerProjectsPath is the route runner.projects sends, for runner 10.
const runnerProjectsPath = "/api/v4/runners/10/projects"

// runnerProjectsAnswer is a page GitLab answers the route with: one project
// as Entities::BasicProjectDetails renders it, with a name a Markdown table
// would break on.
const runnerProjectsAnswer = `[{
	"id":42,"description":"the app","name":"app | prod","name_with_namespace":"Team / app | prod",
	"path":"app-prod","path_with_namespace":"team/app-prod","created_at":"2026-01-02T03:04:05.000Z",
	"default_branch":"main","tag_list":[],"topics":["go"],"ssh_url_to_repo":"git@gitlab.example.com:team/app-prod.git",
	"http_url_to_repo":"https://gitlab.example.com/team/app-prod.git","web_url":"https://gitlab.example.com/team/app-prod",
	"readme_url":null,"forks_count":2,"avatar_url":null,"star_count":3,"last_activity_at":"2026-01-04T03:04:05.000Z",
	"visibility":"internal","namespace":{"id":7,"name":"Team","path":"team","kind":"group","full_path":"team"}
}]`

// TestListProjects_SendsTheRouteAndDecodesThePage asserts that the read
// sends GET /runners/:id/projects with the page params the caller gave and
// none it did not, and that each row reaches the output as the basic
// project, its times in RFC 3339, with the pagination GitLab's headers carry.
func TestListProjects_SendsTheRouteAndDecodesThePage(t *testing.T) {
	cases := []struct {
		name  string
		input ListProjectsInput
		want  url.Values
	}{
		{name: "no page given", input: ListProjectsInput{RunnerID: 10}, want: url.Values{}},
		{name: "page and per_page", input: ListProjectsInput{RunnerID: 10, PaginationInput: toolutil.PaginationInput{Page: 2, PerPage: 50}}, want: url.Values{"page": {"2"}, "per_page": {"50"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotMethod string
			var gotQuery url.Values
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != runnerProjectsPath {
					testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
					return
				}
				gotMethod = r.Method
				gotQuery = r.URL.Query()
				testutil.RespondJSONWithPagination(w, http.StatusOK, runnerProjectsAnswer,
					testutil.PaginationHeaders{Page: "2", PerPage: "50", Total: "51", TotalPages: "2", PrevPage: "1"})
			}))
			out, err := ListProjects(context.Background(), client, tc.input)
			if err != nil {
				t.Fatalf("ListProjects() unexpected error: %v", err)
			}
			if gotMethod != http.MethodGet {
				t.Errorf("method = %s, want GET", gotMethod)
			}
			assertQuery(t, gotQuery, tc.want)
			assertRunnerProjectsPage(t, out)
		})
	}
}

// assertQuery holds the query a request carried to exactly the params want
// names, each with its value.
func assertQuery(t *testing.T, got, want url.Values) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("query = %v, want %v", got, want)
	}
	for key, values := range want {
		if value := got.Get(key); value != values[0] {
			t.Errorf("query %s = %q, want %q", key, value, values[0])
		}
	}
}

// assertRunnerProjectsPage holds a decoded page to the one row
// runnerProjectsAnswer carries and the pagination its headers set.
func assertRunnerProjectsPage(t *testing.T, out ProjectListOutput) {
	t.Helper()
	if len(out.Projects) != 1 {
		t.Fatalf("Projects = %+v, want one", out.Projects)
	}
	p := out.Projects[0]
	if p.ID != 42 || p.Name != "app | prod" || p.PathWithNamespace != "team/app-prod" || p.Visibility != "internal" ||
		p.DefaultBranch != "main" || p.WebURL != "https://gitlab.example.com/team/app-prod" ||
		p.CreatedAt != "2026-01-02T03:04:05Z" || p.LastActivityAt != "2026-01-04T03:04:05Z" ||
		p.ForksCount != 2 || p.StarCount != 3 || len(p.Topics) != 1 || p.Namespace == nil || p.Namespace.FullPath != "team" {
		t.Errorf("project = %+v, want the row GitLab sent", p)
	}
	if out.Pagination.Page != 2 || out.Pagination.TotalItems != 51 || out.Pagination.TotalPages != 2 || out.Pagination.HasMore {
		t.Errorf("Pagination = %+v, want page 2 of 2, 51 items, no more", out.Pagination)
	}
}

// TestListProjects_EmptyPage_IsAnEmptyList asserts that an instance runner,
// assigned to no project, answers an empty list rather than nil, so the
// structured output carries [] and not null.
func TestListProjects_EmptyPage_IsAnEmptyList(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	out, err := ListProjects(context.Background(), client, ListProjectsInput{RunnerID: 10})
	if err != nil {
		t.Fatalf("ListProjects() unexpected error: %v", err)
	}
	if out.Projects == nil || len(out.Projects) != 0 {
		t.Errorf("Projects = %#v, want an empty list", out.Projects)
	}
}

// TestListProjects_RefusedBeforeAnyRequest asserts that a call without a
// positive runner_id, or with a context already canceled, is refused without
// anything reaching GitLab, which the forbidding mock is what checks.
func TestListProjects_RefusedBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		name  string
		ctx   func(*testing.T) context.Context
		input ListProjectsInput
		want  string
	}{
		{name: "no runner", input: ListProjectsInput{}, want: errRunnerIDRequired},
		{name: "negative runner", input: ListProjectsInput{RunnerID: -1}, want: errRunnerIDRequired},
		{name: "canceled", ctx: testutil.CancelledCtx, input: ListProjectsInput{RunnerID: 10}, want: context.Canceled.Error()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			ctx := context.Background()
			if tc.ctx != nil {
				ctx = tc.ctx(t)
			}
			_, err := ListProjects(ctx, client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("ListProjects error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

// TestListProjects_Refusals_CarryTheirHint asserts that each refusal opens
// by naming the operation and carries the hint for its cause: a runner
// GitLab does not know names runner.list, a runner the user may not read
// names who may, and a server error carries neither.
func TestListProjects_Refusals_CarryTheirHint(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
		absent []string
	}{
		{name: "unknown runner", status: http.StatusNotFound, body: `{"message":"404 Runner Not Found"}`, want: hintRunnerNotFound, absent: []string{hintRunnerProjectsForbidden}},
		{name: "may not read", status: http.StatusForbidden, body: `{"message":"403 Forbidden - No access granted"}`, want: hintRunnerProjectsForbidden, absent: []string{hintRunnerNotFound}},
		{name: "server error", status: http.StatusInternalServerError, body: `{"message":"500 Internal Server Error"}`, want: opListRunnerProjects, absent: []string{hintRunnerNotFound, hintRunnerProjectsForbidden}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, tc.body)
			}))
			_, err := ListProjects(context.Background(), client, ListProjectsInput{RunnerID: 10})
			if err == nil {
				t.Fatal("ListProjects() error = nil, want the refusal")
			}
			if !strings.HasPrefix(err.Error(), opListRunnerProjects+": ") {
				t.Errorf("error %q does not open by naming the operation", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not carry %q", err, tc.want)
			}
			for _, hint := range tc.absent {
				if strings.Contains(err.Error(), hint) {
					t.Errorf("error %q carries %q, which does not apply", err, hint)
				}
			}
		})
	}
}

// TestListProjects_PassesTheCallersContext asserts that the request built
// for the route carries the caller's context: the mock cancels it on
// arrival, so only a request that carried it returns promptly with the
// cancellation.
func TestListProjects_PassesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
	_, err := ListProjects(ctx, client, ListProjectsInput{RunnerID: 10})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("ListProjects error = %v, want context.Canceled", err)
	}
}

// TestListProjects_RequestNotBuilt_EndsTheListing asserts that a request the
// client refuses to build ends the listing with that error under its
// operation, the listing's one request being the refused one.
func TestListProjects_RequestNotBuilt_EndsTheListing(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := ListProjects(t.Context(), client, ListProjectsInput{RunnerID: 10})
	refused.AssertOnly(t, err, http.MethodGet, "/api/v4/runners/10/projects")
	if err == nil || !strings.HasPrefix(err.Error(), opListRunnerProjects+":") {
		t.Errorf("error = %v, want it under %q", err, opListRunnerProjects)
	}
}

// TestFormatProjectListMarkdown_RendersTheTable asserts that a page of
// projects renders as a table whose name links to the project and escapes
// the pipe it carries, that the footer names the action that goes the other
// way, and that an empty page says so.
func TestFormatProjectListMarkdown_RendersTheTable(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, runnerProjectsAnswer)
	}))
	out, err := ListProjects(context.Background(), client, ListProjectsInput{RunnerID: 10})
	if err != nil {
		t.Fatalf("ListProjects() unexpected error: %v", err)
	}
	md := FormatProjectListMarkdown(out)
	for _, want := range []string{"Runner Projects", "[app &#124; prod](https://gitlab.example.com/team/app-prod)", "team/app-prod", "internal", actionRunnerListProject} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown does not hold %q:\n%s", want, md)
			}
		})
	}
	if got := FormatProjectListMarkdown(ProjectListOutput{}); got != "No projects assigned to this runner found.\n" {
		t.Errorf("empty markdown = %q", got)
	}
}
