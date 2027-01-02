// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// with_user_test.go covers the list of a project's pipelines with the user of
// each (Project.pipelines over GraphQL): the variables every filter and cursor
// becomes, the conversion of every field the SDK answers, the pages in both
// directions, the refusals before and after a request, the context the
// request carries, and the Markdown of a page.
package pipelines

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// withUserPage is one page of Project.pipelines as GitLab answers client-go's
// document: a pipeline that a user triggered and that still runs, and one with
// no name and no user that finished.
const withUserPage = `{"project":{"pipelines":{
	"nodes":[
		{"id":"gid://gitlab/Ci::Pipeline/47","iid":"12","status":"WAITING_FOR_RESOURCE","source":"merge_request_event",
		 "ref":"refs/merge-requests/14/merge","name":"Build pipeline","sha":"a91957a858320c0e17f3a0eca7cfacbff50ea29a",
		 "user":{"id":"gid://gitlab/User/1","username":"jsmith","name":"J Smith","state":"active","createdAt":"2012-05-23T08:00:58Z",
			"avatarUrl":"https://gitlab.example.com/avatar.png","webUrl":"https://gitlab.example.com/jsmith"},
		 "updatedAt":"2026-08-11T11:32:35Z","createdAt":"2026-08-11T11:28:34Z","startedAt":"2026-08-11T11:28:54Z","finishedAt":null},
		{"id":"gid://gitlab/Ci::Pipeline/46","iid":"11","status":"SUCCESS","source":"schedule","ref":"main","name":null,
		 "sha":"b83d6e391c22777fca1ed3012fce84f633d7fed0","user":null,
		 "updatedAt":"2026-08-10T09:15:02Z","createdAt":"2026-08-10T09:00:00Z","startedAt":"2026-08-10T09:00:20Z","finishedAt":"2026-08-10T09:15:02Z"}
	],
	"pageInfo":{"endCursor":"end46","hasNextPage":true,"startCursor":"start47","hasPreviousPage":true}}}}`

// emptyWithUserPage is a project with no pipeline the filters keep.
const emptyWithUserPage = `{"project":{"pipelines":{"nodes":[],"pageInfo":{"endCursor":null,"hasNextPage":false,"startCursor":null,"hasPreviousPage":false}}}}`

// answerWithUser answers the list's document with data and hands the
// variables of the request to vars.
func answerWithUser(t *testing.T, data string, vars *map[string]any) http.Handler {
	t.Helper()
	return testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"ListProjectPipelinesWithUser": func(w http.ResponseWriter, r *http.Request) {
			got, err := testutil.ParseGraphQLVariables(r)
			if err != nil {
				t.Errorf("reading the variables: %v", err)
			}
			*vars = got
			testutil.RespondGraphQL(w, http.StatusOK, data)
		},
	})
}

// sentVariables drops the variables client-go sends as null, which are the
// filters the caller did not give.
func sentVariables(vars map[string]any) map[string]any {
	sent := map[string]any{}
	for name, value := range vars {
		if value != nil {
			sent[name] = value
		}
	}
	return sent
}

// refuseAnyRequest fails the test on any request a refusal should have
// stopped.
func refuseAnyRequest(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	})
}

// TestListWithUser_Filters_ReachTheQueryAndEveryFieldIsKept sends every filter
// and holds the variables to them, the two enums in GitLab's upper case, then
// holds the output to every field of both pipelines, the absent user and name
// left out, and to both cursors.
func TestListWithUser_Filters_ReachTheQueryAndEveryFieldIsKept(t *testing.T) {
	var vars map[string]any
	client := testutil.NewTestClient(t, answerWithUser(t, withUserPage, &vars))

	out, err := ListWithUser(t.Context(), client, ListWithUserInput{
		ProjectPath: " g/p ", Scope: "finished", Status: "waiting_for_resource", Source: "merge_request_event",
		Ref: "main", SHA: "a91957a8", Username: "jsmith",
		UpdatedAfter: "2026-08-01T00:00:00Z", UpdatedBefore: "2026-09-01T00:00:00Z",
		First: new(2), After: "prev",
	})
	if err != nil {
		t.Fatalf("ListWithUser() error: %v", err)
	}
	wantVars := map[string]any{
		"projectPath": "g/p", "scope": "FINISHED", "status": "WAITING_FOR_RESOURCE", "source": "merge_request_event",
		"ref": "main", "sha": "a91957a8", "username": "jsmith",
		"updatedAfter": "2026-08-01T00:00:00Z", "updatedBefore": "2026-09-01T00:00:00Z",
		"first": float64(2), "after": "prev",
	}
	if got := sentVariables(vars); !reflect.DeepEqual(got, wantVars) {
		t.Errorf("variables = %v, want %v", got, wantVars)
	}
	want := ListWithUserOutput{
		Pipelines: []WithUserOutput{
			{
				ID: 47, IID: 12, Status: "waiting_for_resource", Source: "merge_request_event",
				Ref: "refs/merge-requests/14/merge", SHA: "a91957a858320c0e17f3a0eca7cfacbff50ea29a", Name: "Build pipeline",
				User: &toolutil.UserCoreOutput{
					ID: 1, Username: "jsmith", Name: "J Smith", State: "active", CreatedAt: "2012-05-23T08:00:58Z",
					AvatarURL: "https://gitlab.example.com/avatar.png", WebURL: "https://gitlab.example.com/jsmith",
				},
				CreatedAt: "2026-08-11T11:28:34Z", UpdatedAt: "2026-08-11T11:32:35Z", StartedAt: "2026-08-11T11:28:54Z",
			},
			{
				ID: 46, IID: 11, Status: "success", Source: "schedule", Ref: "main", SHA: "b83d6e391c22777fca1ed3012fce84f633d7fed0",
				CreatedAt: "2026-08-10T09:00:00Z", UpdatedAt: "2026-08-10T09:15:02Z",
				StartedAt: "2026-08-10T09:00:20Z", FinishedAt: "2026-08-10T09:15:02Z",
			},
		},
		Pagination: toolutil.GraphQLPaginationOutput{HasNextPage: true, HasPreviousPage: true, EndCursor: "end46", StartCursor: "start47"},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("output = %+v, want %+v", out, want)
	}
}

// TestListWithUser_Page_SendsOneDirection verifies what each way of asking for
// a page sends: the default size alone when the caller names none, and a
// backward page as last and before with no first beside them, which GitLab
// would answer with the head of the list.
func TestListWithUser_Page_SendsOneDirection(t *testing.T) {
	tests := []struct {
		name string
		page toolutil.GraphQLCursorPaginationInput
		want map[string]any
	}{
		{
			name: "no page named", page: toolutil.GraphQLCursorPaginationInput{},
			want: map[string]any{"projectPath": "g/p", "first": float64(toolutil.GraphQLDefaultFirst)},
		},
		{
			name: "backward", page: toolutil.GraphQLCursorPaginationInput{Last: new(5), Before: "start47"},
			want: map[string]any{"projectPath": "g/p", "last": float64(5), "before": "start47"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var vars map[string]any
			client := testutil.NewTestClient(t, answerWithUser(t, emptyWithUserPage, &vars))
			out, err := ListWithUser(t.Context(), client, ListWithUserInput{ProjectPath: "g/p", GraphQLCursorPaginationInput: tt.page})
			if err != nil {
				t.Fatalf("ListWithUser() error: %v", err)
			}
			if got := sentVariables(vars); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("variables = %v, want %v", got, tt.want)
			}
			if out.Pipelines == nil || len(out.Pipelines) != 0 {
				t.Errorf("pipelines = %#v, want an empty, non-nil page", out.Pipelines)
			}
		})
	}
}

// TestListWithUser_InvalidInput_IsRefusedBeforeAnyRequest covers what the
// handler refuses itself, each in words that name the parameter: no path, a
// numeric ID where the path goes, a source GitLab would drop and answer
// unfiltered, a date that does not parse and both page sizes at once.
func TestListWithUser_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name  string
		input ListWithUserInput
		want  string
	}{
		{name: "no path", input: ListWithUserInput{ProjectPath: "  "}, want: "project_path is required"},
		{name: "numeric ID", input: ListWithUserInput{ProjectPath: "42"}, want: `project_path "42" is not a full path`},
		{name: "unknown source", input: ListWithUserInput{ProjectPath: "g/p", Source: "cron"}, want: `invalid source "cron"`},
		{name: "unparseable date", input: ListWithUserInput{ProjectPath: "g/p", UpdatedAfter: "yesterday"}, want: "updated_after"},
		{
			name: "first and last", input: ListWithUserInput{ProjectPath: "g/p", First: new(1), Last: new(1)},
			want: "first and last cannot be combined",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ListWithUser(t.Context(), testutil.NewTestClient(t, refuseAnyRequest(t)), tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), opListWithUser) {
				t.Errorf("error = %v, want %q under %s", err, tt.want, opListWithUser)
			}
		})
	}
}

// TestListWithUser_GitLabRefusal_IsReported covers the two ways GitLab
// refuses: a null project, reported as a 404 is with what to check, and
// top-level errors, reported in GitLab's words and without that hint.
func TestListWithUser_GitLabRefusal_IsReported(t *testing.T) {
	tests := []struct {
		name     string
		respond  http.HandlerFunc
		want     string
		wantHint bool
	}{
		{
			name: "project not found",
			respond: func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, `{"project":null}`)
			},
			want:     opListWithUser,
			wantHint: true,
		},
		{
			name: "top-level error",
			respond: func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQLError(w, http.StatusOK, "the query failed")
			},
			want: "the query failed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ListWithUser(t.Context(), testutil.NewTestClient(t, tt.respond), ListWithUserInput{ProjectPath: "g/p"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to say %q", err, tt.want)
			}
			if got := strings.Contains(err.Error(), listWithUserNotFoundHint); got != tt.wantHint {
				t.Errorf("error = %v, carries the path hint = %t, want %t", err, got, tt.wantHint)
			}
		})
	}
}

// TestListWithUser_Request_CarriesTheHandlersContext proves the list sends its
// request with the caller's context, and that a context already cancelled
// sends nothing.
func TestListWithUser_Request_CarriesTheHandlersContext(t *testing.T) {
	t.Run("cancelled in flight", func(t *testing.T) {
		ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, emptyWithUserPage)
		})
		if _, err := ListWithUser(ctx, client, ListWithUserInput{ProjectPath: "g/p"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
		}
	})
	t.Run("cancelled before", func(t *testing.T) {
		client := testutil.NewTestClient(t, refuseAnyRequest(t))
		if _, err := ListWithUser(testutil.CancelledCtx(t), client, ListWithUserInput{ProjectPath: "g/p"}); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	})
}

// TestFormatListWithUserMarkdown_Page_NamesEachUser verifies the table names
// and links the user of each pipeline, leaves the cell empty for a pipeline
// with none, escapes what GitLab authored, and closes with the page's cursor.
func TestFormatListWithUserMarkdown_Page_NamesEachUser(t *testing.T) {
	got := FormatListWithUserMarkdown(ListWithUserOutput{
		Pipelines: []WithUserOutput{
			{
				ID: 47, Status: "success", Source: "push", Ref: "fix|pipe", SHA: "0123456789abcdef", CreatedAt: "2026-11-01T10:00:00Z",
				User: &toolutil.UserCoreOutput{Username: "jsmith", WebURL: "https://gitlab.example.com/jsmith"},
			},
			{ID: 46, Status: "failed", Source: "schedule", Ref: "main", SHA: "abc"},
		},
		Pagination: toolutil.GraphQLPaginationOutput{HasNextPage: true, EndCursor: "end46"},
	})
	want := "## Pipelines (2 shown, more available)\n\n" +
		"| ID | Triggered By | Status | Source | Ref | SHA | Created |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" +
		"| #47 | [@jsmith](https://gitlab.example.com/jsmith) | " + pipelineStatusCell("success") + " | push | fix&#124;pipe | 01234567 | 1 Nov 2026 10:00 UTC |\n" +
		"| #46 |  | " + pipelineStatusCell("failed") + " | schedule | main | abc |  |\n" +
		"\nShowing 2 items | next page cursor: `end46`\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'pipeline.get' to see one pipeline in full, its URL included\n" +
		"- Use action 'job.list' to see the jobs of a pipeline\n"
	if got != want {
		t.Errorf("FormatListWithUserMarkdown()\n got %q\nwant %q", got, want)
	}
}

// TestFormatListWithUserMarkdown_NoLink_LeavesTheLinkHintOut verifies an empty
// page renders its one sentence, and a page whose users carry no profile URL
// asks nobody to keep the links of a table that has none.
func TestFormatListWithUserMarkdown_NoLink_LeavesTheLinkHintOut(t *testing.T) {
	if got := FormatListWithUserMarkdown(ListWithUserOutput{}); got != "No pipelines found.\n" {
		t.Errorf("empty page rendered %q, want the empty message", got)
	}
	got := FormatListWithUserMarkdown(ListWithUserOutput{Pipelines: []WithUserOutput{
		{ID: 1, User: &toolutil.UserCoreOutput{Username: "jsmith"}},
	}})
	if strings.Contains(got, toolutil.HintPreserveLinks) || !strings.Contains(got, "@jsmith") {
		t.Errorf("markdown = %q, want the handle and no instruction to keep links", got)
	}
}

// TestFormatListWithUserMarkdown_UnlinkedRowAfterALinkedOne_KeepsTheLinkHint
// verifies that a user with no profile URL, rendered after one with a URL,
// does not take back the instruction to keep the links the table has.
func TestFormatListWithUserMarkdown_UnlinkedRowAfterALinkedOne_KeepsTheLinkHint(t *testing.T) {
	got := FormatListWithUserMarkdown(ListWithUserOutput{Pipelines: []WithUserOutput{
		{ID: 2, User: &toolutil.UserCoreOutput{Username: "linked", WebURL: "https://gitlab.example.com/linked"}},
		{ID: 1, User: &toolutil.UserCoreOutput{Username: "jsmith"}},
	}})
	for _, want := range []string{"| [@linked](https://gitlab.example.com/linked) |", "| @jsmith |", toolutil.HintPreserveLinks} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("markdown does not contain %q:\n%s", want, got)
			}
		})
	}
}
