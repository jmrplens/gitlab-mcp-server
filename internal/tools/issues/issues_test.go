// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// issues_test.go contains unit tests for GitLab issue operations (create,
// get, list, update, delete). Tests use httptest to mock the GitLab API
// and verify success paths, error handling, filtering, pagination, and
// context cancellation.
package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// listWithParams adapts a list handler to the params a meta or dynamic route
// hands it, decoded by toolutil.UnmarshalParams as those routes decode them.
func listWithParams[I, O any](list func(context.Context, *gitlabclient.Client, I) (O, error)) func(context.Context, *gitlabclient.Client, map[string]any) error {
	return func(ctx context.Context, client *gitlabclient.Client, params map[string]any) error {
		input, err := toolutil.UnmarshalParams[I](params)
		if err != nil {
			return err
		}
		_, err = list(ctx, client, input)
		return err
	}
}

// TestListFilters_AssigneeID_TakesAUserIDNoneOrAny holds assignee_id on the
// three issue lists to what GitLab's filter takes: a user ID, None for issues
// nobody is assigned, and Any for issues somebody is. The filter used to be an
// integer, so None and Any were refused before a request and the 0 a caller
// reached for was sent as an ID no user has, which GitLab answers with an empty
// list (issue 1354).
func TestListFilters_AssigneeID_TakesAUserIDNoneOrAny(t *testing.T) {
	lists := []struct {
		name   string
		call   func(context.Context, *gitlabclient.Client, map[string]any) error
		params map[string]any
	}{
		{name: "issue.list", call: listWithParams(List), params: map[string]any{"project_id": "42"}},
		{name: "issue.list_group", call: listWithParams(ListGroup), params: map[string]any{"group_id": "7"}},
		{name: "issue.list_all", call: listWithParams(ListAll)},
	}
	for _, list := range lists {
		for _, c := range testutil.UserIDFilterCases() {
			t.Run(list.name+"/"+c.Name, func(t *testing.T) {
				client, recorder := testutil.RecordQueries(t, `[]`)
				err := list.call(t.Context(), client, c.Params(list.params, "assignee_id"))
				recorder.AssertUserIDFilter(t, "assignee_id", c, err)
			})
		}
	}
}

// Test endpoint paths and JSON response fixtures for issue operation tests.
const (
	errExpMissingProjectID = "expected error for missing project_id"
	pathIssues             = "/api/v4/projects/42/issues"
	issueJSONMinimal       = `{"id":1,"iid":10,"title":"Test issue","description":"","state":"opened","labels":[],"assignees":[],"author":{"username":"alice"},"web_url":"https://gitlab.example.com/project/issues/10","created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-15T10:00:00Z"}`
	issueJSONFull          = `{"id":1,"iid":10,"title":"Bug: login fails","description":"Login page returns an error","state":"opened","labels":["bug","critical"],"assignees":[{"username":"alice"},{"username":"bob"}],"milestone":{"title":"v1.0"},"author":{"username":"charlie"},"web_url":"https://gitlab.example.com/project/issues/10","created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-16T12:00:00Z","due_date":"2026-02-01"}`
	issueJSONClosed        = `{"id":1,"iid":10,"title":"Bug: login fails","description":"Login page returns an error","state":"closed","labels":["bug"],"assignees":[],"author":{"username":"charlie"},"web_url":"https://gitlab.example.com/project/issues/10","created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-20T09:00:00Z","closed_at":"2026-01-20T09:00:00Z"}`
	fmtIssueStateWant      = "out.State = %q, want %q"
	pathIssue10            = "/api/v4/projects/42/issues/10"
	testDueDate            = "2026-02-01"
	fmtIssueListErr        = "List() unexpected error: %v"
	fmtIssueGetErr         = "Get() unexpected error: %v"
	fmtIssueUpdateErr      = "Update() unexpected error: %v"
	msgConfidentialWant    = "out.Confidential = false, want true"
	fmtTaskTotalWant       = "out.TaskCompletionStatus.Count = %d, want 5"
	testIssueTitle         = "Test issue"
	fmtCreateErr           = "Create() unexpected error: %v"
	fmtIIDWant10           = "out.IID = %d, want 10"
	fmtIssueCountWant1     = "len(out.Issues) = %d, want 1"

	// issueJSONEnriched includes all enriched fields: confidential, task_completion_status, user_notes_count.
	issueJSONEnriched = `{
		"id":1,"iid":10,
		"title":"Secure login implementation",
		"description":"Implement OAuth2 login with PKCE",
		"state":"opened",
		"labels":["security","feature"],
		"assignees":[{"username":"alice"},{"username":"bob"}],
		"milestone":{"title":"v2.0"},
		"author":{"username":"charlie"},
		"web_url":"https://gitlab.example.com/project/issues/10",
		"created_at":"2026-02-01T10:00:00Z",
		"updated_at":"2026-02-15T14:30:00Z",
		"due_date":"2026-03-01",
		"confidential":true,
		"user_notes_count":8,
		"task_completion_status":{"count":5,"completed_count":3}
	}`

	// issueJSONNoTasks has no task_completion_status and confidential=false.
	issueJSONNoTasks = `{
		"id":2,"iid":20,
		"title":"Simple bug",
		"description":"A minor issue",
		"state":"opened",
		"labels":[],
		"assignees":[],
		"author":{"username":"dave"},
		"web_url":"https://gitlab.example.com/project/issues/20",
		"created_at":"2026-02-10T08:00:00Z",
		"updated_at":"2026-02-10T08:00:00Z",
		"confidential":false,
		"user_notes_count":0
	}`

	// issueJSONClosedEnriched includes task completion in a closed issue.
	issueJSONClosedEnriched = `{
		"id":3,"iid":30,
		"title":"Completed task",
		"description":"All subtasks done",
		"state":"closed",
		"labels":["done"],
		"assignees":[{"username":"eve"}],
		"author":{"username":"frank"},
		"web_url":"https://gitlab.example.com/project/issues/30",
		"created_at":"2026-01-01T10:00:00Z",
		"updated_at":"2026-02-20T16:00:00Z",
		"closed_at":"2026-02-20T16:00:00Z",
		"confidential":false,
		"user_notes_count":15,
		"task_completion_status":{"count":3,"completed_count":3}
	}`
)

// taskTotal returns the issue's task completion total (Count) from the
// task_completion_status object, or 0 when the object is absent.
func taskTotal(o Output) int64 {
	if o.TaskCompletionStatus == nil {
		return 0
	}
	return o.TaskCompletionStatus.Count
}

// taskCompleted returns the issue's completed task count from the
// task_completion_status object, or 0 when the object is absent.
func taskCompleted(o Output) int64 {
	if o.TaskCompletionStatus == nil {
		return 0
	}
	return o.TaskCompletionStatus.CompletedCount
}

// TestCreate_Success verifies that Create correctly creates an issue
// with all optional fields (labels, assignees, due date, milestone). The mock
// returns a full issue JSON and the test asserts all output fields match.
func TestCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssues {
			testutil.RespondJSON(w, http.StatusCreated, issueJSONFull)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:   testProjectID,
		Title:       "Bug: login fails",
		Description: "Login page returns an error",
		Labels:      []string{"bug", "critical"},
		AssigneeIDs: []int64{1, 2},
		DueDate:     testDueDate,
	})
	if err != nil {
		t.Fatalf(fmtCreateErr, err)
	}
	if out.IID != 10 {
		t.Errorf(fmtIIDWant10, out.IID)
	}
	if out.State != "opened" {
		t.Errorf(fmtIssueStateWant, out.State, "opened")
	}
	if len(out.Labels) != 2 {
		t.Errorf("len(out.Labels) = %d, want 2", len(out.Labels))
	}
	if len(out.Assignees) != 2 {
		t.Errorf("len(out.Assignees) = %d, want 2", len(out.Assignees))
	}
	if out.Milestone == nil || out.Milestone.Title != "v1.0" {
		t.Errorf("out.Milestone.Title = %v, want %q", out.Milestone, "v1.0")
	}
	if out.DueDate != testDueDate {
		t.Errorf("out.DueDate = %q, want %q", out.DueDate, testDueDate)
	}
}

// TestCreate_InvalidDueDate verifies that Create returns an error
// when the due_date field has an invalid format. The mock should never be
// called because validation occurs before the API request.
func TestCreate_InvalidDueDate(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		Title:     "test",
		DueDate:   "not-a-date",
	})
	if err == nil {
		t.Fatal("Create() expected error for invalid due_date, got nil")
	}
	if !strings.Contains(err.Error(), "due_date must be a date") {
		t.Errorf("error = %q, want it to contain 'due_date must be a date'", err.Error())
	}
}

// TestCreate_APIError verifies that Create propagates a 403 Forbidden
// error returned by the GitLab API.
func TestCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID,
		Title:     "test",
	})
	if err == nil {
		t.Fatal("Create() expected error for 403, got nil")
	}
}

// TestCreate_CancelledContext verifies that Create returns an error
// immediately when called with an already-canceled context.
func TestCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := Create(ctx, client, CreateInput{ProjectID: testProjectID, Title: "test"})
	if err == nil {
		t.Fatal("Create() expected error for canceled context, got nil")
	}
}

// TestGet_Success verifies that Get retrieves a single issue by IID
// and correctly maps author, web URL, and other fields to the output struct.
func TestGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssue10 {
			testutil.RespondJSON(w, http.StatusOK, issueJSONFull)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf(fmtIssueGetErr, err)
	}
	if out.IID != 10 {
		t.Errorf(fmtIIDWant10, out.IID)
	}
	if out.Author == nil || out.Author.Username != "charlie" {
		t.Errorf("out.Author.Username = %v, want %q", out.Author, "charlie")
	}
	if out.WebURL != "https://gitlab.example.com/project/issues/10" {
		t.Errorf("out.WebURL = %q, want expected URL", out.WebURL)
	}
}

// TestGet_NotFound verifies that Get returns an error when the
// GitLab API responds with 404 for a non-existent issue.
func TestGet_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))

	_, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 9999})
	if err == nil {
		t.Fatal("Get() expected error for non-existent issue, got nil")
	}
}

// TestGet_APIError verifies that non-404 Get errors use the generic wrapper.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))

	_, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
	if err == nil {
		t.Fatal("Get() expected API error, got nil")
	}
}

// TestList_WithFilters verifies that List correctly passes state and
// search query parameters to the GitLab API and returns matching issues with
// pagination metadata.
func TestList_WithFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssues {
			q := r.URL.Query()
			if q.Get("state") != "opened" {
				t.Errorf("expected state=opened, got %q", q.Get("state"))
			}
			if q.Get("search") != "login" {
				t.Errorf("expected search=login, got %q", q.Get("search"))
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+issueJSONMinimal+`]`, testutil.PaginationHeaders{
				Page: "1", PerPage: "20", Total: "1", TotalPages: "1",
			})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: testProjectID,
		State:     "opened",
		Search:    "login",
	})
	if err != nil {
		t.Fatalf(fmtIssueListErr, err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf(fmtIssueCountWant1, len(out.Issues))
	}
	if out.Issues[0].IID != 10 {
		t.Errorf("out.Issues[0].IID = %d, want 10", out.Issues[0].IID)
	}
	if out.Pagination.TotalItems != 1 {
		t.Errorf("out.Pagination.TotalItems = %d, want 1", out.Pagination.TotalItems)
	}
}

// TestList_ByLabels verifies that List forwards comma-separated
// label filters to the GitLab API query parameters.
func TestList_ByLabels(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssues {
			q := r.URL.Query()
			if q.Get("labels") != "bug,critical" {
				t.Errorf("expected labels=bug,critical, got %q", q.Get("labels"))
			}
			testutil.RespondJSON(w, http.StatusOK, `[`+issueJSONFull+`]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: testProjectID,
		Labels:    []string{"bug", "critical"},
	})
	if err != nil {
		t.Fatalf(fmtIssueListErr, err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf(fmtIssueCountWant1, len(out.Issues))
	}
}

// TestList_Empty verifies that List returns an empty slice when
// the GitLab API returns no issues.
func TestList_Empty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssues {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
	if err != nil {
		t.Fatalf(fmtIssueListErr, err)
	}
	if len(out.Issues) != 0 {
		t.Errorf("len(out.Issues) = %d, want 0", len(out.Issues))
	}
}

// TestList_Pagination verifies that List correctly forwards page
// and per_page parameters to the API and parses pagination response headers.
func TestList_Pagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssues {
			q := r.URL.Query()
			if q.Get("page") != "2" {
				t.Errorf("expected page=2, got %q", q.Get("page"))
			}
			if q.Get("per_page") != "5" {
				t.Errorf("expected per_page=5, got %q", q.Get("per_page"))
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+issueJSONMinimal+`]`, testutil.PaginationHeaders{
				Page: "2", PerPage: "5", Total: "6", TotalPages: "2", PrevPage: "1",
			})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: testProjectID,
		Page:      2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtIssueListErr, err)
	}
	if out.Pagination.Page != 2 {
		t.Errorf("out.Pagination.Page = %d, want 2", out.Pagination.Page)
	}
	if out.Pagination.TotalPages != 2 {
		t.Errorf("out.Pagination.TotalPages = %d, want 2", out.Pagination.TotalPages)
	}
}

// TestUpdate_StateClose verifies that Update transitions an issue
// to the closed state and that the ClosedAt timestamp is populated.
func TestUpdate_StateClose(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathIssue10 {
			testutil.RespondJSON(w, http.StatusOK, issueJSONClosed)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID:  testProjectID,
		IssueIID:   10,
		StateEvent: "close",
	})
	if err != nil {
		t.Fatalf(fmtIssueUpdateErr, err)
	}
	if out.State != "closed" {
		t.Errorf(fmtIssueStateWant, out.State, "closed")
	}
	if out.ClosedAt == "" {
		t.Error("out.ClosedAt should not be empty for closed issue")
	}
}

// TestUpdate_Labels verifies that Update returns the label set GitLab answers
// with after an add_labels call. Which body key the caller's labels reach
// GitLab under is the subject of TestUpdate_LabelInputs_EachReachesItsOwnBodyKey:
// this mock discards the body, so it cannot tell add_labels from remove_labels.
func TestUpdate_Labels(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathIssue10 {
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"iid":10,"title":"Bug: login fails","description":"","state":"opened","labels":["bug","critical","urgent"],"assignees":[],"author":{"username":"charlie"},"web_url":"https://gitlab.example.com/project/issues/10","created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-16T12:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID: testProjectID,
		IssueIID:  10,
		AddLabels: []string{"urgent"},
	})
	if err != nil {
		t.Fatalf(fmtIssueUpdateErr, err)
	}
	if len(out.Labels) != 3 {
		t.Errorf("len(out.Labels) = %d, want 3", len(out.Labels))
	}
}

// TestUpdate_MilestoneID_ReachesTheBody verifies that the milestone the
// caller names by its ID reaches GitLab as milestone_id in the PUT body.
func TestUpdate_MilestoneID_ReachesTheBody(t *testing.T) {
	client, body := captureBody(t, http.MethodPut, pathIssue10, http.StatusOK, issueJSONMinimal)
	milestoneID := int64(5)
	if _, err := Update(t.Context(), client, UpdateInput{ProjectID: testProjectID, IssueIID: 10, MilestoneID: &milestoneID}); err != nil {
		t.Fatalf(fmtIssueUpdateErr, err)
	}
	if got := encodedBodyValue(t, body, "milestone_id"); got != "5" {
		t.Errorf("update body milestone_id = %s, want 5", got)
	}
}

// TestUpdate_APIError verifies that Update propagates a 403 Forbidden
// error returned by the GitLab API.
func TestUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID:  testProjectID,
		IssueIID:   10,
		StateEvent: "close",
	})
	if err == nil {
		t.Fatal("Update() expected error for 403, got nil")
	}
}

// TestDelete_Success verifies that Delete completes without error
// when the GitLab API responds with 204 No Content.
func TestDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathIssue10 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
}

// TestDelete_NotFound verifies that Delete returns an error when
// the GitLab API responds with 404 for a non-existent issue.
func TestDelete_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	}))

	err := Delete(context.Background(), client, DeleteInput{ProjectID: testProjectID, IssueIID: 9999})
	if err == nil {
		t.Fatal("Delete() expected error for non-existent issue, got nil")
	}
}

// TestDelete_CancelledContext verifies that Delete returns an error
// immediately when called with an already-canceled context.
func TestDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	ctx := testutil.CancelledCtx(t)

	err := Delete(ctx, client, DeleteInput{ProjectID: testProjectID, IssueIID: 10})
	if err == nil {
		t.Fatal("Delete() expected error for canceled context, got nil")
	}
}

// TestToOutput_EmptyLabels verifies that ToOutput normalizes null
// labels from the API response to an empty slice instead of nil.
func TestToOutput_EmptyLabels(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssue10 {
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"iid":10,"title":"no labels","description":"","state":"opened","labels":null,"assignees":[],"author":{"username":"alice"},"web_url":"https://gitlab.example.com/project/issues/10","created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-15T10:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf(fmtIssueGetErr, err)
	}
	if out.Labels == nil {
		t.Error("out.Labels should be empty slice, not nil")
	}
	if len(out.Labels) != 0 {
		t.Errorf("len(out.Labels) = %d, want 0", len(out.Labels))
	}
}

// TestListGroup_Success verifies that ListGroup returns issues for a group.
func TestListGroup_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/10/issues" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":1,"iid":5,"title":"group issue","description":"desc","state":"opened","labels":["bug"],"assignees":[],"author":{"username":"alice"},"web_url":"https://gitlab.example.com/group/project/issues/5","created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-15T10:00:00Z"}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListGroup(context.Background(), client, ListGroupInput{
		GroupID: "10",
	})
	if err != nil {
		t.Fatalf("ListGroup() unexpected error: %v", err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf("len(Issues) = %d, want 1", len(out.Issues))
	}
	if out.Issues[0].Title != "group issue" {
		t.Errorf("Issues[0].Title = %q, want %q", out.Issues[0].Title, "group issue")
	}
}

// TestListGroup_EmptyGroupID verifies ListGroup returns error for empty group_id.
func TestListGroup_EmptyGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))

	_, err := ListGroup(context.Background(), client, ListGroupInput{})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// TestListGroup_CancelledContext verifies ListGroup handles canceled context.
func TestListGroup_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := ListGroup(ctx, client, ListGroupInput{GroupID: "10"})
	if err == nil {
		t.Fatal("expected error for canceled context, got nil")
	}
}

// TestGet_EnrichedFields verifies that Get populates all enriched
// fields: confidential, task_completion_status, and user_notes_count.
func TestGet_EnrichedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssue10 {
			testutil.RespondJSON(w, http.StatusOK, issueJSONEnriched)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf(fmtIssueGetErr, err)
	}

	if !out.Confidential {
		t.Error(msgConfidentialWant)
	}
	if taskTotal(out) != 5 {
		t.Errorf(fmtTaskTotalWant, taskTotal(out))
	}
	if taskCompleted(out) != 3 {
		t.Errorf("out.TaskCompletionStatus.CompletedCount = %d, want 3", taskCompleted(out))
	}
	if out.UserNotesCount != 8 {
		t.Errorf("out.UserNotesCount = %d, want 8", out.UserNotesCount)
	}
	if len(out.Labels) != 2 {
		t.Errorf("len(out.Labels) = %d, want 2", len(out.Labels))
	}
	if len(out.Assignees) != 2 {
		t.Errorf("len(out.Assignees) = %d, want 2", len(out.Assignees))
	}
	if out.Milestone == nil || out.Milestone.Title != "v2.0" {
		t.Errorf("out.Milestone.Title = %v, want %q", out.Milestone, "v2.0")
	}
	if out.DueDate != "2026-03-01" {
		t.Errorf("out.DueDate = %q, want %q", out.DueDate, "2026-03-01")
	}
}

// TestGet_NoTaskCompletion verifies that task completion fields default to
// zero when the API does not return task_completion_status.
func TestGet_NoTaskCompletion(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/issues/20" {
			testutil.RespondJSON(w, http.StatusOK, issueJSONNoTasks)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 20})
	if err != nil {
		t.Fatalf(fmtIssueGetErr, err)
	}
	if out.Confidential {
		t.Error("out.Confidential = true, want false")
	}
	if taskTotal(out) != 0 {
		t.Errorf("out.TaskCompletionStatus.Count = %d, want 0", taskTotal(out))
	}
	if taskCompleted(out) != 0 {
		t.Errorf("out.TaskCompletionStatus.CompletedCount = %d, want 0", taskCompleted(out))
	}
	if out.UserNotesCount != 0 {
		t.Errorf("out.UserNotesCount = %d, want 0", out.UserNotesCount)
	}
}

// TestGet_ClosedWithTasks verifies enriched fields on a closed issue with
// completed tasks.
func TestGet_ClosedWithTasks(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/issues/30" {
			testutil.RespondJSON(w, http.StatusOK, issueJSONClosedEnriched)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 30})
	if err != nil {
		t.Fatalf(fmtIssueGetErr, err)
	}
	if out.State != "closed" {
		t.Errorf(fmtIssueStateWant, out.State, "closed")
	}
	if out.ClosedAt == "" {
		t.Error("out.ClosedAt should not be empty for closed issue")
	}
	if taskTotal(out) != 3 {
		t.Errorf("out.TaskCompletionStatus.Count = %d, want 3", taskTotal(out))
	}
	if taskCompleted(out) != 3 {
		t.Errorf("out.TaskCompletionStatus.CompletedCount = %d, want 3 (all completed)", taskCompleted(out))
	}
	if out.UserNotesCount != 15 {
		t.Errorf("out.UserNotesCount = %d, want 15", out.UserNotesCount)
	}
}

// TestCreate_EnrichedFields verifies that Create returns enriched
// fields from the API response including confidential and notes count.
func TestCreate_EnrichedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssues {
			testutil.RespondJSON(w, http.StatusCreated, issueJSONEnriched)
			return
		}
		http.NotFound(w, r)
	}))

	conf := true
	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:    testProjectID,
		Title:        "Secure login implementation",
		Confidential: &conf,
	})
	if err != nil {
		t.Fatalf(fmtCreateErr, err)
	}
	if !out.Confidential {
		t.Error(msgConfidentialWant)
	}
	if out.Author == nil || out.Author.Username != "charlie" {
		t.Errorf("out.Author.Username = %v, want %q", out.Author, "charlie")
	}
	if taskTotal(out) != 5 {
		t.Errorf(fmtTaskTotalWant, taskTotal(out))
	}
	if out.UserNotesCount != 8 {
		t.Errorf("out.UserNotesCount = %d, want 8", out.UserNotesCount)
	}
}

// TestList_EnrichedFields verifies that List populates enriched fields
// across multiple issues, including mixed confidential and task states.
func TestList_EnrichedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssues {
			testutil.RespondJSON(w, http.StatusOK, `[`+issueJSONEnriched+`,`+issueJSONNoTasks+`,`+issueJSONClosedEnriched+`]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
	if err != nil {
		t.Fatalf(fmtIssueListErr, err)
	}
	if len(out.Issues) != 3 {
		t.Fatalf("len(out.Issues) = %d, want 3", len(out.Issues))
	}

	if !out.Issues[0].Confidential {
		t.Error("Issues[0].Confidential = false, want true")
	}
	if taskTotal(out.Issues[0]) != 5 {
		t.Errorf("Issues[0].TaskCompletionStatus.Count = %d, want 5", taskTotal(out.Issues[0]))
	}

	if out.Issues[1].Confidential {
		t.Error("Issues[1].Confidential = true, want false")
	}
	if taskTotal(out.Issues[1]) != 0 {
		t.Errorf("Issues[1].TaskCompletionStatus.Count = %d, want 0", taskTotal(out.Issues[1]))
	}

	if out.Issues[2].State != "closed" {
		t.Errorf("Issues[2].State = %q, want %q", out.Issues[2].State, "closed")
	}
	if taskCompleted(out.Issues[2]) != 3 {
		t.Errorf("Issues[2].TaskCompletionStatus.CompletedCount = %d, want 3", taskCompleted(out.Issues[2]))
	}
	if out.Issues[2].UserNotesCount != 15 {
		t.Errorf("Issues[2].UserNotesCount = %d, want 15", out.Issues[2].UserNotesCount)
	}
}

// TestUpdate_EnrichedFields verifies that Update returns enriched
// fields in the response after updating an issue.
func TestUpdate_EnrichedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathIssue10 {
			testutil.RespondJSON(w, http.StatusOK, issueJSONEnriched)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID:    testProjectID,
		IssueIID:     10,
		Confidential: new(true),
	})
	if err != nil {
		t.Fatalf(fmtIssueUpdateErr, err)
	}
	if !out.Confidential {
		t.Error(msgConfidentialWant)
	}
	if taskTotal(out) != 5 {
		t.Errorf(fmtTaskTotalWant, taskTotal(out))
	}
}

// assertEnrichedInputBody decodes the request body and verifies the enriched
// input fields (created_at, merge_request_to_resolve_discussions_of,
// discussion_to_resolve) are correctly passed to the GitLab API. It runs on
// the httptest goroutine, so a body that does not decode is reported and
// returned from rather than aborted on.
func assertEnrichedInputBody(t *testing.T, r *http.Request) {
	t.Helper()
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Errorf("failed to decode request body: %v", err)
		return
	}
	if v, ok := body["created_at"].(string); !ok || !strings.Contains(v, "2026") {
		t.Errorf("created_at = %v, want value containing '2026'", body["created_at"])
	}
	if v, ok := body["merge_request_to_resolve_discussions_of"].(float64); !ok || int64(v) != 5 {
		t.Errorf("merge_request_to_resolve_discussions_of = %v, want 5", body["merge_request_to_resolve_discussions_of"])
	}
	if v, ok := body["discussion_to_resolve"].(string); !ok || v != "abc123" {
		t.Errorf("discussion_to_resolve = %v, want %q", body["discussion_to_resolve"], "abc123")
	}
}

// TestCreate_EnrichedInputFields verifies that Create passes the new
// input fields (CreatedAt, MergeRequestToResolveDiscussionsOf, DiscussionToResolve)
// to the GitLab API request body.
func TestCreate_EnrichedInputFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssues {
			assertEnrichedInputBody(t, r)
			testutil.RespondJSON(w, http.StatusCreated, issueJSONMinimal)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{
		ProjectID:                          testProjectID,
		Title:                              "Resolve discussion issue",
		CreatedAt:                          "2026-03-01T10:00:00Z",
		MergeRequestToResolveDiscussionsOf: 5,
		DiscussionToResolve:                "abc123",
	})
	if err != nil {
		t.Fatalf(fmtCreateErr, err)
	}
}

// TestGet_EpicIssueID verifies that Get maps the epic_issue_id field.
func TestGet_EpicIssueID(t *testing.T) {
	issueWithEpic := `{
		"id":1,"iid":10,
		"title":"Epic linked issue",
		"description":"","state":"opened",
		"labels":[],"assignees":[],
		"author":{"username":"alice"},
		"web_url":"https://gitlab.example.com/project/issues/10",
		"created_at":"2026-01-15T10:00:00Z",
		"updated_at":"2026-01-15T10:00:00Z",
		"epic_issue_id":42
	}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssue10 {
			testutil.RespondJSON(w, http.StatusOK, issueWithEpic)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf(fmtIssueGetErr, err)
	}
	if out.EpicIssueID != 42 {
		t.Errorf("out.EpicIssueID = %d, want 42", out.EpicIssueID)
	}
}

// TASK-021: ListAll, GetByID, Reorder, Move, Subscribe, Unsubscribe, CreateTodo.

const (
	// pathGlobalIssues identifies the path global issues constant used by this package.
	pathGlobalIssues = "/api/v4/issues"
	// pathIssueByID identifies the path issue by ID constant used by this package.
	pathIssueByID = "/api/v4/issues/99"
	// pathReorder identifies the path reorder constant used by this package.
	pathReorder = "/api/v4/projects/42/issues/10/reorder"
	// pathMove identifies the path move constant used by this package.
	pathMove = "/api/v4/projects/42/issues/10/move"
	// pathSubscribe identifies the path subscribe constant used by this package.
	pathSubscribe = "/api/v4/projects/42/issues/10/subscribe"
	// pathUnsubscribe identifies the path unsubscribe constant used by this package.
	pathUnsubscribe = "/api/v4/projects/42/issues/10/unsubscribe"
	// pathCreateTodo identifies the path create todo constant used by this package.
	pathCreateTodo = "/api/v4/projects/42/issues/10/todo"

	// todoJSON identifies the todo JSON constant used by this package.
	todoJSON = `{"id":501,"action_name":"marked","target_type":"Issue","target":{"title":"Test issue","web_url":"https://gitlab.example.com/project/issues/10"},"body":"marked todo","state":"pending","created_at":"2026-03-01T10:00:00Z"}`
)

// TestListAll_Success verifies ListAll when success.
func TestListAll_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGlobalIssues && r.Method == http.MethodGet {
			testutil.AssertQueryParam(t, r, "state", "opened")
			testutil.RespondJSON(w, http.StatusOK, "["+issueJSONMinimal+"]")
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListAll(context.Background(), client, ListAllInput{State: "opened"})
	if err != nil {
		t.Fatalf("ListAll() unexpected error: %v", err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf(fmtIssueCountWant1, len(out.Issues))
	}
	if out.Issues[0].Title != testIssueTitle {
		t.Errorf("out.Issues[0].Title = %q, want %q", out.Issues[0].Title, testIssueTitle)
	}
}

// TestListAll_CancelledContext verifies ListAll when cancelled context.
func TestListAll_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := ListAll(ctx, client, ListAllInput{})
	if err == nil {
		t.Fatal("expected error for canceled context")
	}
}

// TestGetByID_Success verifies GetByID when success.
func TestGetByID_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssueByID && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, issueJSONMinimal)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetByID(context.Background(), client, GetByIDInput{IssueID: 99})
	if err != nil {
		t.Fatalf("GetByID() unexpected error: %v", err)
	}
	if out.Title != testIssueTitle {
		t.Errorf("out.Title = %q, want %q", out.Title, testIssueTitle)
	}
}

// TestGetByID_MissingID verifies GetByID when missing ID.
func TestGetByID_MissingID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetByID(context.Background(), client, GetByIDInput{})
	if err == nil {
		t.Fatal("expected error for missing issue_id")
	}
	if !strings.Contains(err.Error(), "issue_id is required") {
		t.Errorf("error = %q, want issue_id is required", err.Error())
	}
}

// TestReorder_Success verifies Reorder when success.
func TestReorder_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathReorder && r.Method == http.MethodPut {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			testutil.RespondJSON(w, http.StatusOK, issueJSONMinimal)
			return
		}
		http.NotFound(w, r)
	}))

	afterID := int64(5)
	out, err := Reorder(context.Background(), client, ReorderInput{ProjectID: testProjectID, IssueIID: 10, MoveAfterID: &afterID})
	if err != nil {
		t.Fatalf("Reorder() unexpected error: %v", err)
	}
	if out.IID != 10 {
		t.Errorf(fmtIIDWant10, out.IID)
	}
}

// TestReorder_MissingProjectID verifies Reorder when missing project ID.
func TestReorder_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Reorder(context.Background(), client, ReorderInput{IssueIID: 10})
	if err == nil {
		t.Fatal(errExpMissingProjectID)
	}
}

// TestMove_Success verifies Move when success.
func TestMove_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathMove && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, issueJSONMinimal)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Move(context.Background(), client, MoveInput{ProjectID: testProjectID, IssueIID: 10, ToProjectID: 99})
	if err != nil {
		t.Fatalf("Move() unexpected error: %v", err)
	}
	if out.IID != 10 {
		t.Errorf(fmtIIDWant10, out.IID)
	}
}

// TestMove_MissingToProject verifies Move when missing to project.
func TestMove_MissingToProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Move(context.Background(), client, MoveInput{ProjectID: testProjectID, IssueIID: 10})
	if err == nil {
		t.Fatal("expected error for missing to_project_id")
	}
	if !strings.Contains(err.Error(), "to_project_id is required") {
		t.Errorf("error = %q, want to_project_id is required", err.Error())
	}
}

// TestSubscribe_Success verifies Subscribe when success.
func TestSubscribe_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathSubscribe && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"iid":10,"title":"Test issue","state":"opened","labels":[],"assignees":[],"author":{"username":"alice"},"web_url":"https://gitlab.example.com/project/issues/10","created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-15T10:00:00Z","subscribed":true}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Subscribe(context.Background(), client, SubscribeInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("Subscribe() unexpected error: %v", err)
	}
	if !out.Subscribed {
		t.Error("out.Subscribed = false, want true")
	}
}

// TestSubscribe_MissingProjectID verifies Subscribe when missing project ID.
func TestSubscribe_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Subscribe(context.Background(), client, SubscribeInput{IssueIID: 10})
	if err == nil {
		t.Fatal(errExpMissingProjectID)
	}
}

// TestUnsubscribe_Success verifies Unsubscribe when success.
func TestUnsubscribe_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathUnsubscribe && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"iid":10,"title":"Test issue","state":"opened","labels":[],"assignees":[],"author":{"username":"alice"},"web_url":"https://gitlab.example.com/project/issues/10","created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-15T10:00:00Z","subscribed":false}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Unsubscribe(context.Background(), client, UnsubscribeInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("Unsubscribe() unexpected error: %v", err)
	}
	if out.Subscribed {
		t.Error("out.Subscribed = true, want false")
	}
}

// TestUnsubscribe_MissingProjectID verifies Unsubscribe when missing project ID.
func TestUnsubscribe_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Unsubscribe(context.Background(), client, UnsubscribeInput{IssueIID: 10})
	if err == nil {
		t.Fatal(errExpMissingProjectID)
	}
}

// TestCreateTodo_Success verifies CreateTodo when success.
func TestCreateTodo_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathCreateTodo && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, todoJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("CreateTodo() unexpected error: %v", err)
	}
	if out.ID != 501 {
		t.Errorf("out.ID = %d, want 501", out.ID)
	}
	if out.ActionName != "marked" {
		t.Errorf("out.ActionName = %q, want %q", out.ActionName, "marked")
	}
	if out.TargetTitle != testIssueTitle {
		t.Errorf("out.TargetTitle = %q, want %q", out.TargetTitle, testIssueTitle)
	}
	if out.State != "pending" {
		t.Errorf("out.State = %q, want %q", out.State, "pending")
	}
}

// TestCreateTodo_MissingProjectID verifies CreateTodo when missing project ID.
func TestCreateTodo_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := CreateTodo(context.Background(), client, CreateTodoInput{IssueIID: 10})
	if err == nil {
		t.Fatal(errExpMissingProjectID)
	}
}

// TASK-022: Time Tracking, Participants, Closing/Related MRs tests.

const (
	// timeStatsIssueResponse identifies the time stats issue response constant used by this package.
	timeStatsIssueResponse = `{"human_time_estimate":"3h","human_total_time_spent":"1h30m","time_estimate":10800,"total_time_spent":5400}`
	// participantsResponse identifies the participants response constant used by this package.
	participantsResponse = `[{"id":1,"username":"alice","name":"Alice Dev","web_url":"https://gitlab.example.com/alice"},{"id":2,"username":"bob","name":"Bob QA","web_url":"https://gitlab.example.com/bob"}]`
	// closingMRsResponse identifies the closing MRs response constant used by this package.
	closingMRsResponse = `[{"id":100,"iid":5,"title":"Fix login","state":"merged","source_branch":"fix-login","target_branch":"main","author":{"username":"alice"},"web_url":"https://gitlab.example.com/project/-/merge_requests/5"}]`
	// relatedMRsResponse identifies the related MRs response constant used by this package.
	relatedMRsResponse = `[{"id":200,"iid":8,"title":"Refactor auth","state":"opened","source_branch":"refactor-auth","target_branch":"main","author":{"username":"bob"},"web_url":"https://gitlab.example.com/project/-/merge_requests/8"}]`
)

// TestSetTimeEstimate_Success verifies SetTimeEstimate when success.
func TestSetTimeEstimate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssue10+"/time_estimate" {
			testutil.RespondJSON(w, http.StatusOK, timeStatsIssueResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := SetTimeEstimate(context.Background(), client, SetTimeEstimateInput{ProjectID: testProjectID, IssueIID: 10, Duration: "3h"})
	if err != nil {
		t.Fatalf("SetTimeEstimate() unexpected error: %v", err)
	}
	if out.TimeEstimate != 10800 {
		t.Errorf("TimeEstimate = %d, want 10800", out.TimeEstimate)
	}
	if out.HumanTimeEstimate != "3h" {
		t.Errorf("HumanTimeEstimate = %q, want %q", out.HumanTimeEstimate, "3h")
	}
}

// TestSetTimeEstimate_MissingDuration verifies SetTimeEstimate when missing duration.
func TestSetTimeEstimate_MissingDuration(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := SetTimeEstimate(context.Background(), client, SetTimeEstimateInput{ProjectID: testProjectID, IssueIID: 10})
	if err == nil {
		t.Fatal("SetTimeEstimate() expected error for missing duration")
	}
}

// TestResetTimeEstimate_Success verifies ResetTimeEstimate when success.
func TestResetTimeEstimate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssue10+"/reset_time_estimate" {
			testutil.RespondJSON(w, http.StatusOK, `{"human_time_estimate":"","human_total_time_spent":"1h30m","time_estimate":0,"total_time_spent":5400}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ResetTimeEstimate(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("ResetTimeEstimate() unexpected error: %v", err)
	}
	if out.TimeEstimate != 0 {
		t.Errorf("TimeEstimate = %d, want 0", out.TimeEstimate)
	}
}

// TestAddSpentTime_Success verifies AddSpentTime when success.
func TestAddSpentTime_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssue10+"/add_spent_time" {
			testutil.RespondJSON(w, http.StatusCreated, timeStatsIssueResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := AddSpentTime(context.Background(), client, AddSpentTimeInput{ProjectID: testProjectID, IssueIID: 10, Duration: "1h30m", Summary: "code review"})
	if err != nil {
		t.Fatalf("AddSpentTime() unexpected error: %v", err)
	}
	if out.TotalTimeSpent != 5400 {
		t.Errorf("TotalTimeSpent = %d, want 5400", out.TotalTimeSpent)
	}
}

// TestAddSpentTime_MissingDuration verifies AddSpentTime when missing duration.
func TestAddSpentTime_MissingDuration(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := AddSpentTime(context.Background(), client, AddSpentTimeInput{ProjectID: testProjectID, IssueIID: 10})
	if err == nil {
		t.Fatal("AddSpentTime() expected error for missing duration")
	}
}

// TestResetSpentTime_Success verifies ResetSpentTime when success.
func TestResetSpentTime_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssue10+"/reset_spent_time" {
			testutil.RespondJSON(w, http.StatusOK, `{"human_time_estimate":"3h","human_total_time_spent":"","time_estimate":10800,"total_time_spent":0}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ResetSpentTime(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("ResetSpentTime() unexpected error: %v", err)
	}
	if out.TotalTimeSpent != 0 {
		t.Errorf("TotalTimeSpent = %d, want 0", out.TotalTimeSpent)
	}
}

// TestGetTimeStats_Success verifies GetTimeStats when success.
func TestGetTimeStats_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathIssue10+"/time_stats" {
			testutil.RespondJSON(w, http.StatusOK, timeStatsIssueResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetTimeStats(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("GetTimeStats() unexpected error: %v", err)
	}
	if out.TimeEstimate != 10800 {
		t.Errorf("TimeEstimate = %d, want 10800", out.TimeEstimate)
	}
	if out.TotalTimeSpent != 5400 {
		t.Errorf("TotalTimeSpent = %d, want 5400", out.TotalTimeSpent)
	}
}

// TestGetTimeStats_MissingProject verifies GetTimeStats when missing project.
func TestGetTimeStats_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetTimeStats(context.Background(), client, GetInput{IssueIID: 10})
	if err == nil {
		t.Fatal("GetTimeStats() expected error for missing project_id")
	}
}

// TestGetParticipants_Success verifies GetParticipants when success.
func TestGetParticipants_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathIssue10+"/participants" {
			testutil.RespondJSON(w, http.StatusOK, participantsResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetParticipants(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("GetParticipants() unexpected error: %v", err)
	}
	if len(out.Participants) != 2 {
		t.Fatalf("len(Participants) = %d, want 2", len(out.Participants))
	}
	if out.Participants[0].Username != "alice" {
		t.Errorf("Participants[0].Username = %q, want %q", out.Participants[0].Username, "alice")
	}
	if out.Participants[1].Username != "bob" {
		t.Errorf("Participants[1].Username = %q, want %q", out.Participants[1].Username, "bob")
	}
}

// TestGetParticipants_PageAndPerPage_ReachTheRequest holds that the page a
// caller asks for is the page GitLab is asked for. GitLab pages an issue's
// participants although the route declares neither page nor per_page, and
// client-go's GetParticipants takes no options struct, so until the input
// carried the two this action could only ever read the first twenty.
func TestGetParticipants_PageAndPerPage_ReachTheRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestPath(t, r, pathIssue10+"/participants")
		testutil.AssertQueryParam(t, r, "page", "2")
		testutil.AssertQueryParam(t, r, "per_page", "1")
		testutil.RespondJSON(w, http.StatusOK, `[{"id":2,"username":"bob","locked":false,"public_email":""}]`)
	}))

	out, err := GetParticipants(context.Background(), client, ParticipantsInput{
		ProjectID: testProjectID, IssueIID: 10,
		Page: 2, PerPage: 1,
	})
	if err != nil {
		t.Fatalf("GetParticipants() unexpected error: %v", err)
	}
	if len(out.Participants) != 1 || out.Participants[0].Username != "bob" {
		t.Errorf("participants = %+v, want the one of page 2", out.Participants)
	}
}

// TestGetParticipants_NoPageAsked_SendsNeither holds that a caller who asks
// for no page leaves the choice to GitLab rather than sending a zero.
func TestGetParticipants_NoPageAsked_SendsNeither(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("page") || r.URL.Query().Has("per_page") {
			t.Errorf("query = %q, want neither page nor per_page", r.URL.RawQuery)
		}
		testutil.RespondJSON(w, http.StatusOK, participantsResponse)
	}))

	if _, err := GetParticipants(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, IssueIID: 10}); err != nil {
		t.Fatalf("GetParticipants() unexpected error: %v", err)
	}
}

// TestGetParticipants_NextPageHeader_PublishesThePaginationBlock holds that
// the page GitLab answers is published as a page, so a caller holding the
// first page of participants can tell more exist and which page to ask for.
func TestGetParticipants_NextPageHeader_PublishesThePaginationBlock(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestPath(t, r, pathIssue10+"/participants")
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"username":"alice","locked":false,"public_email":""}]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "1", Total: "2", TotalPages: "2", NextPage: "2"})
	}))

	out, err := GetParticipants(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("GetParticipants() unexpected error: %v", err)
	}
	want := toolutil.PaginationOutput{Page: 1, PerPage: 1, TotalItems: 2, TotalPages: 2, NextPage: 2, HasMore: true}
	if out.Pagination != want {
		t.Errorf("pagination = %+v, want %+v", out.Pagination, want)
	}
}

// TestGetParticipants_MissingProject verifies GetParticipants when missing project.
func TestGetParticipants_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetParticipants(context.Background(), client, ParticipantsInput{IssueIID: 10})
	if err == nil {
		t.Fatal("GetParticipants() expected error for missing project_id")
	}
}

// TestGetParticipants_EveryUserBasicKey_LandsOnItsOwnField verifies that a
// participant carries the whole of the UserBasic the route presents, each key
// from its own fixture value, and that the two client-go's BasicUser does not
// model, locked and public_email, are read off the captured answer for the
// participant they belong to rather than for whichever came first.
func TestGetParticipants_EveryUserBasicKey_LandsOnItsOwnField(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != pathIssue10+"/participants" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[
			{"id":11,"username":"u12","public_email":"","name":"N13","state":"active","locked":false,
				"avatar_url":"https://gitlab.example.com/a/14","web_url":"https://gitlab.example.com/u/15"},
			{"id":21,"username":"u22","public_email":"p23@example.com","name":"N24","state":"blocked","locked":true,
				"avatar_url":"https://gitlab.example.com/a/25","web_url":"https://gitlab.example.com/u/26"}]`)
	}))

	out, err := GetParticipants(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("GetParticipants() unexpected error: %v", err)
	}
	want := []ParticipantOutput{
		{ID: 11, Username: "u12", Name: "N13", State: "active", AvatarURL: "https://gitlab.example.com/a/14", WebURL: "https://gitlab.example.com/u/15"},
		{
			ID: 21, Username: "u22", Name: "N24", State: "blocked", Locked: true, PublicEmail: "p23@example.com",
			AvatarURL: "https://gitlab.example.com/a/25", WebURL: "https://gitlab.example.com/u/26",
		},
	}
	if !reflect.DeepEqual(out.Participants, want) {
		t.Errorf("Participants = %+v, want %+v", out.Participants, want)
	}
}

// TestGetParticipants_AnAnswerTheCaptureCannotHold_IsAnError verifies that a
// participant whose locked flag is not a boolean fails the call rather than
// being read as unlocked: client-go decodes the page, since BasicUser has no
// field for the key, and the captured read of the same bytes is what refuses.
func TestGetParticipants_AnAnswerTheCaptureCannotHold_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"username":"alice","locked":"yes"}]`)
	}))

	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{{Name: "issueGetParticipants", Call: func() error {
		_, err := GetParticipants(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, IssueIID: 10})
		return err
	}}})
}

// TestCreateTodo_APendingTodo_IsReportedAsOne verifies the 304 GitLab answers
// when the caller already has a pending to-do on the issue. The answer has no
// body, which client-go fails to decode after treating the status as a
// success, and the caller is told what the status means and where the to-do
// already is instead of reading an end-of-input error.
func TestCreateTodo_APendingTodo_IsReportedAsOne(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotModified)
	}))

	_, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, IssueIID: 10})
	if err == nil {
		t.Fatal("CreateTodo() error = nil, want the pending to-do reported")
	}
	if !strings.Contains(err.Error(), "a pending todo for this issue already exists") {
		t.Errorf("CreateTodo() error = %q, want it to say the to-do already exists", err)
	}
	if !strings.Contains(err.Error(), "user.todo_list") {
		t.Errorf("CreateTodo() error = %q, want it to name user.todo_list", err)
	}
}

// TestCreateTodo_AnErrorThatIsNotA304_IsNotAPendingTodo verifies that only the
// 304 is read as an existing to-do: a refusal carrying any other status keeps
// its own remedy, the issue check for a 404 and GitLab's message otherwise,
// and never says a to-do is pending.
func TestCreateTodo_AnErrorThatIsNotA304_IsNotAPendingTodo(t *testing.T) {
	cases := []struct {
		name   string
		status int
		want   string
	}{
		{name: "not found", status: http.StatusNotFound, want: hintConfirmIssueExists},
		{name: "a server error", status: http.StatusInternalServerError, want: "issueCreateTodo"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, testCase.status, `{"message":"refused"}`)
			}))

			_, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, IssueIID: 10})
			if err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("CreateTodo() error = %v, want it to contain %q", err, testCase.want)
			}
			if strings.Contains(err.Error(), "pending todo") {
				t.Errorf("CreateTodo() error = %q, want no pending to-do for a %d", err, testCase.status)
			}
		})
	}
}

// TestCreateTodo_ARequestThatGotNoAnswer_IsTheCancellation verifies the one
// failure that arrives with no response at all. The pending to-do check reads
// the status off the response, so it has to ask whether there is one first; a
// call abandoned before GitLab answered is reported as the cancellation it is,
// and the check is never what fails.
func TestCreateTodo_ARequestThatGotNoAnswer_IsTheCancellation(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":1}`)
	})

	_, err := CreateTodo(ctx, client, CreateTodoInput{ProjectID: testProjectID, IssueIID: 10})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("CreateTodo() error = %v, want the cancellation", err)
	}
}

// stubbedIssues answers CreateTodo from a function and hands every other call
// to the real service, for the one answer client-go never builds and a guard
// is still written for.
type stubbedIssues struct {
	gl.IssuesServiceInterface
	createTodo func() (*gl.Todo, *gl.Response, error)
}

// CreateTodo returns what the test's function returns.
func (s stubbedIssues) CreateTodo(any, int64, ...gl.RequestOptionFunc) (*gl.Todo, *gl.Response, error) {
	return s.createTodo()
}

// TestCreateTodo_ResponseWithoutHTTPResponse_IsTheOperationError verifies the
// pending to-do check survives a response with no HTTP response inside it,
// which client-go never builds but the guard is written for: the status is a
// field promoted through that pointer, so reading it first would crash, and
// the failure has to fall through to the operation's own error. The merge
// request handler holds the same guard to the same test.
func TestCreateTodo_ResponseWithoutHTTPResponse_IsTheOperationError(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	client.GL().Issues = stubbedIssues{
		IssuesServiceInterface: client.GL().Issues,
		createTodo: func() (*gl.Todo, *gl.Response, error) {
			return nil, &gl.Response{}, errors.New("answered without an HTTP response")
		},
	}

	_, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, IssueIID: 10})
	if err == nil {
		t.Fatal("CreateTodo() error = nil, want the SDK's error reported")
	}
	if !strings.Contains(err.Error(), "answered without an HTTP response") || strings.Contains(err.Error(), "pending todo") {
		t.Errorf("CreateTodo() error = %q, want the SDK's error and no pending to-do hint", err)
	}
}

// TestCreateTodo_AnAnswerTheCaptureCannotHold_IsAnError verifies that a to-do
// whose author's locked flag is not a boolean fails the call rather than
// losing the key: client-go's BasicUser has no field for it, so only the
// captured read refuses.
func TestCreateTodo_AnAnswerTheCaptureCannotHold_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"author":{"id":2,"locked":"yes"}}`)
	}))

	_, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, IssueIID: 10})
	if err == nil || !strings.Contains(err.Error(), "issueCreateTodo") || !strings.Contains(err.Error(), "decode the captured response") {
		t.Fatalf("CreateTodo() error = %v, want the operation's error for the capture's decode failure", err)
	}
}

// TestCreateTodo_WithoutAnAuthor_PublishesNone verifies that a to-do whose
// answer names no author publishes none, rather than a user with every key
// zero.
func TestCreateTodo_WithoutAnAuthor_PublishesNone(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"author":null}`)
	}))

	out, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("CreateTodo() unexpected error: %v", err)
	}
	if out.Author != nil {
		t.Errorf("Author = %+v, want none", out.Author)
	}
}

// TestListMRsClosing_Success verifies ListMRsClosing when success.
func TestListMRsClosing_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathIssue10+"/closed_by" {
			testutil.RespondJSON(w, http.StatusOK, closingMRsResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListMRsClosing(context.Background(), client, ListMRsClosingInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("ListMRsClosing() unexpected error: %v", err)
	}
	if len(out.MergeRequests) != 1 {
		t.Fatalf("len(MergeRequests) = %d, want 1", len(out.MergeRequests))
	}
	if out.MergeRequests[0].Title != "Fix login" {
		t.Errorf("MergeRequests[0].Title = %q, want %q", out.MergeRequests[0].Title, "Fix login")
	}
	if out.MergeRequests[0].State != "merged" {
		t.Errorf("MergeRequests[0].State = %q, want %q", out.MergeRequests[0].State, "merged")
	}
}

// TestListMRsClosing_UndecodableCapture_EndsTheListing verifies an answer
// client-go decodes, whose keys it does not model hold another type, is
// reported rather than published without them.
func TestListMRsClosing_UndecodableCapture_EndsTheListing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":100,"iid":5,"work_in_progress":"yes"}]`)
	}))
	_, err := ListMRsClosing(t.Context(), client, ListMRsClosingInput{ProjectID: testProjectID, IssueIID: 10})
	if err == nil || !strings.HasPrefix(err.Error(), "issueListMRsClosing:") || !strings.Contains(err.Error(), "work_in_progress") {
		t.Errorf("ListMRsClosing() error = %v, want one naming work_in_progress under issueListMRsClosing", err)
	}
}

// TestListMRsClosing_MissingProject verifies ListMRsClosing when missing project.
func TestListMRsClosing_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := ListMRsClosing(context.Background(), client, ListMRsClosingInput{IssueIID: 10})
	if err == nil {
		t.Fatal("ListMRsClosing() expected error for missing project_id")
	}
}

// TestListMRsRelated_Success verifies ListMRsRelated when success.
func TestListMRsRelated_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathIssue10+"/related_merge_requests" {
			testutil.RespondJSON(w, http.StatusOK, relatedMRsResponse)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListMRsRelated(context.Background(), client, ListMRsRelatedInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("ListMRsRelated() unexpected error: %v", err)
	}
	if len(out.MergeRequests) != 1 {
		t.Fatalf("len(MergeRequests) = %d, want 1", len(out.MergeRequests))
	}
	if out.MergeRequests[0].Title != "Refactor auth" {
		t.Errorf("MergeRequests[0].Title = %q, want %q", out.MergeRequests[0].Title, "Refactor auth")
	}
	if out.MergeRequests[0].SourceBranch != "refactor-auth" {
		t.Errorf("MergeRequests[0].SourceBranch = %q, want %q", out.MergeRequests[0].SourceBranch, "refactor-auth")
	}
}

// TestListMRsRelated_MissingProject verifies ListMRsRelated when missing project.
func TestListMRsRelated_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := ListMRsRelated(context.Background(), client, ListMRsRelatedInput{IssueIID: 10})
	if err == nil {
		t.Fatal("ListMRsRelated() expected error for missing project_id")
	}
}

// ---------------------------------------------------------------------------
// assertContains verifies that err is non-nil and its message contains substr.
// ---------------------------------------------------------------------------.
func assertContains(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", substr)
	}
	if !strings.Contains(err.Error(), substr) {
		t.Errorf("error %q does not contain %q", err.Error(), substr)
	}
}

// TestIssueIIDRequired_Validation ensures all handlers that accept issue_iid
// reject zero/negative values with ErrRequiredInt64 before making any API call.
func TestIssueIIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	const pid = "my/project"

	tests := []struct {
		name string
		fn   func() error
	}{
		{"Get", func() error { _, e := Get(ctx, client, GetInput{ProjectID: pid, IssueIID: 0}); return e }},
		{"Update", func() error { _, e := Update(ctx, client, UpdateInput{ProjectID: pid, IssueIID: 0}); return e }},
		{"Delete", func() error { return Delete(ctx, client, DeleteInput{ProjectID: pid, IssueIID: 0}) }},
		{"Reorder", func() error { _, e := Reorder(ctx, client, ReorderInput{ProjectID: pid, IssueIID: 0}); return e }},
		{"Move", func() error {
			_, e := Move(ctx, client, MoveInput{ProjectID: pid, IssueIID: 0, ToProjectID: 99})
			return e
		}},
		{"Subscribe", func() error { _, e := Subscribe(ctx, client, SubscribeInput{ProjectID: pid, IssueIID: 0}); return e }},
		{"Unsubscribe", func() error {
			_, e := Unsubscribe(ctx, client, UnsubscribeInput{ProjectID: pid, IssueIID: 0})
			return e
		}},
		{"CreateTodo", func() error { _, e := CreateTodo(ctx, client, CreateTodoInput{ProjectID: pid, IssueIID: 0}); return e }},
		{"SetTimeEstimate", func() error {
			_, e := SetTimeEstimate(ctx, client, SetTimeEstimateInput{ProjectID: pid, IssueIID: 0, Duration: "1h"})
			return e
		}},
		{"ResetTimeEstimate", func() error { _, e := ResetTimeEstimate(ctx, client, GetInput{ProjectID: pid, IssueIID: 0}); return e }},
		{"AddSpentTime", func() error {
			_, e := AddSpentTime(ctx, client, AddSpentTimeInput{ProjectID: pid, IssueIID: 0, Duration: "1h"})
			return e
		}},
		{"ResetSpentTime", func() error { _, e := ResetSpentTime(ctx, client, GetInput{ProjectID: pid, IssueIID: 0}); return e }},
		{"GetTimeStats", func() error { _, e := GetTimeStats(ctx, client, GetInput{ProjectID: pid, IssueIID: 0}); return e }},
		{"GetParticipants", func() error {
			_, e := GetParticipants(ctx, client, ParticipantsInput{ProjectID: pid, IssueIID: 0})
			return e
		}},
		{"ListMRsClosing", func() error {
			_, e := ListMRsClosing(ctx, client, ListMRsClosingInput{ProjectID: pid, IssueIID: 0})
			return e
		}},
		{"ListMRsRelated", func() error {
			_, e := ListMRsRelated(ctx, client, ListMRsRelatedInput{ProjectID: pid, IssueIID: 0})
			return e
		}},
		{"Get_negative", func() error { _, e := Get(ctx, client, GetInput{ProjectID: pid, IssueIID: -1}); return e }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertContains(t, tt.fn(), "issue_iid")
		})
	}
}

// TestIssueIDRequired_Validation ensures GetByID rejects zero/negative issue_id.
func TestIssueIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	tests := []struct {
		name string
		id   int64
	}{
		{"zero", 0},
		{"negative", -5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := GetByID(context.Background(), client, GetByIDInput{IssueID: tt.id})
			assertContains(t, err, "issue_id")
		})
	}
}

// TestIssueInputSchemas_DoNotRequireOptionalMilestone verifies that the
// generated create and update schemas keep milestone_id optional.
//
// The test inspects the route schema required fields directly instead of
// making an API request. This protects issue creation and update workflows
// where callers may intentionally omit a milestone.
func TestIssueInputSchemas_DoNotRequireOptionalMilestone(t *testing.T) {
	for name, route := range map[string]toolutil.ActionRoute{
		"create": toolutil.RouteAction[CreateInput, Output]((*gitlabclient.Client)(nil), Create),
		"update": toolutil.RouteAction[UpdateInput, Output]((*gitlabclient.Client)(nil), Update),
	} {
		t.Run(name, func(t *testing.T) {
			schema := route.InputSchema
			for _, field := range schemaRequiredFields(schema) {
				if field == "milestone_id" {
					t.Fatalf("%s schema required fields = %v, want milestone_id optional", name, schema["required"])
				}
			}
		})
	}
}

// schemaRequiredFields extracts the required field names from a generated
// JSON Schema map while accepting both []any and []string representations.
func schemaRequiredFields(schema map[string]any) []string {
	switch required := schema["required"].(type) {
	case []any:
		fields := make([]string, 0, len(required))
		for _, field := range required {
			if fieldName, ok := field.(string); ok {
				fields = append(fields, fieldName)
			}
		}
		return fields
	case []string:
		return required
	default:
		return nil
	}
}

// TestToProjectIDRequired_Validation ensures Move rejects zero/negative to_project_id.
func TestToProjectIDRequired_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	tests := []struct {
		name string
		id   int64
	}{
		{"zero", 0},
		{"negative", -3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Move(context.Background(), client, MoveInput{ProjectID: "my/project", IssueIID: 10, ToProjectID: tt.id})
			assertContains(t, err, "to_project_id")
		})
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// testProjectID identifies the test project ID constant used by this package.
const testProjectID = "42"

const (
	// testDueDateCov identifies the test due date cov constant used by this package.
	testDueDateCov = "2026-06-01"
	// testCreatedAtCov identifies the test created at cov constant used by this package.
	testCreatedAtCov = "2026-01-01T00:00:00Z"
	// testCreatedAfterCov identifies the test created after cov constant used by this package.
	testCreatedAfterCov = "2026-01-01T00:00:00Z"
	// testCreatedBeforeCov identifies the test created before cov constant used by this package.
	testCreatedBeforeCov = "2026-12-31T23:59:59Z"
)

// ---------------------------------------------------------------------------
// Format*Markdown tests
// ---------------------------------------------------------------------------.

// issueCardHints is the guidance section every issue card closes with, named
// once so the whole-output expectations below stay readable.
const issueCardHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'issue.note_list' to see comments on this issue\n" +
	"- Use action 'issue.update' to change title, labels, assignees, or milestone\n" +
	"- Use action 'issue.mrs_related' to find linked MRs\n"

// TestFormatMarkdown_Populated checks the whole card of a populated issue: the
// heading with the state glyph and the confidential marker, the rows in order,
// every handle with its "@", and the guidance section naming canonical actions.
func TestFormatMarkdown_Populated(t *testing.T) {
	md := FormatMarkdown(Output{
		IID: 10, Title: "Big Bug", State: "opened",
		Author:    &toolutil.IssueUserOutput{Username: "alice"},
		Assignees: []*toolutil.IssueUserOutput{{Username: "bob"}, {Username: "carol"}},
		Labels:    []string{"bug", "critical"}, Milestone: &toolutil.MRMilestoneOutput{Title: "v1.0"},
		DueDate: testDueDateCov, Confidential: true,
		CreatedAt: testCreatedAtCov, Description: "Details here",
		WebURL:               "https://gitlab.example.com/issue/10",
		TaskCompletionStatus: &toolutil.TaskCompletionStatusOutput{CompletedCount: 3, Count: 5},
		UserNotesCount:       7,
	})
	want := "## 🟢 Issue #10: Big Bug 🔒\n\n" +
		"- **State**: 🟢 opened\n" +
		"- 🔒 **Confidential**\n" +
		"- **Author**: @alice\n" +
		"- **Labels**: bug, critical\n" +
		"- **Assignees**: @bob, @carol\n" +
		"- **Milestone**: v1.0\n" +
		"- **Due Date**: 1 Jun 2026\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **Tasks**: 3/5 completed\n" +
		"- **Comments**: 7\n" +
		"- **URL**: <https://gitlab.example.com/issue/10>\n" +
		"- **Description**: Details here\n" +
		issueCardHints
	if md != want {
		t.Errorf("FormatMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatMarkdown_LinkedMRCount checks the whole card of an issue whose only
// extra value is its linked merge request count.
func TestFormatMarkdown_LinkedMRCount(t *testing.T) {
	want := "## ❓ Issue #10: Linked\n\n" +
		"- **Linked MRs**: 2\n" +
		issueCardHints
	if got := FormatMarkdown(Output{IID: 10, Title: "Linked", MergeRequestCount: 2}); got != want {
		t.Errorf("FormatMarkdown(linked MRs)\n got %q\nwant %q", got, want)
	}
}

// TestFormatMarkdown_Weight_ShowsAZeroWeight checks the card shows the weight
// GitLab sent, 0 included, since 0 is a weight of its own, and shows no weight
// row for an issue without one (issue 1390).
func TestFormatMarkdown_Weight_ShowsAZeroWeight(t *testing.T) {
	for _, tt := range []struct {
		name   string
		weight *int64
		want   string
	}{
		{"zero", new(int64(0)), "- **Weight**: 0\n"},
		{"three", new(int64(3)), "- **Weight**: 3\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := "## ❓ Issue #10: Weighed\n\n" + tt.want + issueCardHints
			if got := FormatMarkdown(Output{IID: 10, Title: "Weighed", Weight: tt.weight}); got != want {
				t.Errorf("FormatMarkdown(weight %d)\n got %q\nwant %q", *tt.weight, got, want)
			}
		})
	}
}

// TestFormatMarkdown_Empty checks that an issue with nothing in it renders the
// heading and the guidance section alone: an absent value writes nothing, so no
// label stands with nothing after it and no "@" stands with no handle.
func TestFormatMarkdown_Empty(t *testing.T) {
	// The heading keeps the space before the empty title; the trailing space is
	// trimmed on the way out by NormalizeResultMarkdown, which the registered
	// result formatter passes through and this raw string does not.
	want := "## ❓ Issue #0: \n" + issueCardHints
	if got := FormatMarkdown(Output{}); got != want {
		t.Errorf("FormatMarkdown(zero)\n got %q\nwant %q", got, want)
	}
}

// issueListHints is the guidance section the project issue list closes with.
const issueListHints = "\n---\n💡 **Next steps:**\n" +
	"- " + toolutil.HintPreserveLinks + "\n" +
	"- Use action 'issue.get' to see one issue's full details and description\n" +
	"- Use action 'issue.create' to create a new issue\n" +
	"- Use action 'issue.note_create' to add a comment\n"

// issueListTableHeader is the header every issue table opens with.
const issueListTableHeader = "| IID | Title | State | Author | Labels |\n" +
	"| --- | --- | --- | --- | --- |\n"

// TestFormatListMarkdown_Populated checks the whole rendering of a page of
// issues: the heading counting the total GitLab sent, one row per issue with
// the state emoji and the handle, and one guidance section.
func TestFormatListMarkdown_Populated(t *testing.T) {
	md := FormatListMarkdown(ListOutput{
		Issues: []Output{
			{IID: 1, Title: "Issue1", State: "opened", Author: &toolutil.IssueUserOutput{Username: "alice"}, Labels: []string{"bug"}},
			{IID: 2, Title: "Issue2", State: "closed", Author: &toolutil.IssueUserOutput{Username: "bob"}, Labels: []string{}},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2},
	})
	want := "## Issues (2)\n\n" +
		issueListTableHeader +
		"| #1 | Issue1 | 🟢 opened | @alice | bug |\n" +
		"| #2 | Issue2 | 🔴 closed | @bob |  |\n" +
		"\n2 items total\n" +
		issueListHints
	if md != want {
		t.Errorf("FormatListMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatListMarkdown_ClickableIssueLinks checks the whole row of an issue
// carrying a web address and a confidential flag: the reference is linked, and
// the marker sits on the title, without which a reader cannot tell a restricted
// issue from an open one.
func TestFormatListMarkdown_ClickableIssueLinks(t *testing.T) {
	md := FormatListMarkdown(ListOutput{
		Issues: []Output{
			{
				IID: 42, Title: "Bug", State: "opened", Author: &toolutil.IssueUserOutput{Username: "alice"},
				WebURL: "https://gitlab.example.com/issues/42", Confidential: true,
			},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	})
	want := "## Issues (1)\n\n" +
		issueListTableHeader +
		"| [#42](https://gitlab.example.com/issues/42) | Bug 🔒 | 🟢 opened | @alice |  |\n" +
		"\n1 items total\n" +
		issueListHints
	if md != want {
		t.Errorf("FormatListMarkdown(linked)\n got %q\nwant %q", md, want)
	}
}

// TestFormatListMarkdown_ReferenceLabelsTheLink checks that the link carries
// the full reference GitLab renders the issue with when the response sent one,
// which names the project a cross-project result came from.
func TestFormatListMarkdown_ReferenceLabelsTheLink(t *testing.T) {
	md := FormatListMarkdown(ListOutput{
		Issues: []Output{{
			IID: 7, Title: "Ref", State: "opened", WebURL: "https://gitlab.example.com/issues/7",
			References: &toolutil.ReferencesOutput{Full: "group/project#7"},
		}},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	})
	if !strings.Contains(md, "| [group/project#7](https://gitlab.example.com/issues/7) | Ref |") {
		t.Errorf("the row does not label the link with the full reference:\n%s", md)
	}
}

// TestFormatListMarkdown_ReferencesWithoutAFullOne_LabelTheLinkByIID checks
// the other half of the reference rule: a references object that carries no
// full reference is as good as none, and the link falls back to the #IID
// rather than being labeled with an empty string nobody could click.
func TestFormatListMarkdown_ReferencesWithoutAFullOne_LabelTheLinkByIID(t *testing.T) {
	md := FormatListMarkdown(ListOutput{
		Issues: []Output{{
			IID: 7, Title: "Ref", State: "opened", WebURL: "https://gitlab.example.com/issues/7",
			References: &toolutil.ReferencesOutput{Short: "#7"},
		}},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	})
	if !strings.Contains(md, "| [#7](https://gitlab.example.com/issues/7) | Ref |") {
		t.Errorf("the row does not fall back to the IID:\n%s", md)
	}
}

// TestFormatListMarkdown_HostileReference_ClosesNoLink checks what a reference
// carrying the closing half of a link renders as: the bracket is backslash
// escaped inside the label, so CommonMark reads the label on to the next
// unescaped bracket and the destination stays the one this row wrote. The
// runtime gate's line model counts the inner pair as a link of its own and
// reports it; the escape is what makes it text.
func TestFormatListMarkdown_HostileReference_ClosesNoLink(t *testing.T) {
	md := FormatListMarkdown(ListOutput{
		Issues: []Output{{
			IID: 42, Title: "Bug", State: "opened", WebURL: "https://gitlab.example.com/issues/42",
			References: &toolutil.ReferencesOutput{Full: "x](http://attacker.invalid/y)"},
		}},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	})
	want := `| [x\](http://attacker.invalid/y)](https://gitlab.example.com/issues/42) | Bug |`
	if !strings.Contains(md, want) {
		t.Errorf("the reference is not escaped inside the link label:\n%s", md)
	}
}

// TestFormatListMarkdown_KeysetHeadingCountsWhatIsShown checks the heading of a
// keyset page, where GitLab sends no total: it counts the rows and says more
// are available, rather than printing the zero total as the count.
func TestFormatListMarkdown_KeysetHeadingCountsWhatIsShown(t *testing.T) {
	md := FormatListMarkdown(ListOutput{
		Issues:     []Output{{IID: 1, Title: "Issue1", State: "opened"}},
		Pagination: toolutil.PaginationOutput{PerPage: 20, HasMore: true},
	})
	if first, _, _ := strings.Cut(md, "\n"); first != "## Issues (1 shown, more available)" {
		t.Errorf("heading = %q, want the count shown with more available", first)
	}
}

// TestFormatListMarkdown_Empty checks that an empty page is the one sentence
// and nothing else: no heading counting zero above it.
func TestFormatListMarkdown_Empty(t *testing.T) {
	want := "No issues found.\n"
	if got := FormatListMarkdown(ListOutput{}); got != want {
		t.Errorf("FormatListMarkdown(empty) = %q, want %q", got, want)
	}
}

// TestFormatListGroupMarkdown_Populated checks the whole rendering of a group's
// issues: the same table as the project listing under the group's heading and
// hints, since one renderer writes all three issue listings.
func TestFormatListGroupMarkdown_Populated(t *testing.T) {
	md := FormatListGroupMarkdown(ListGroupOutput{
		Issues: []Output{
			{IID: 5, Title: "GroupIssue", State: "opened", Author: &toolutil.IssueUserOutput{Username: "carol"}, Labels: []string{"feat"}},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	})
	want := "## Group Issues (1)\n\n" +
		issueListTableHeader +
		"| #5 | GroupIssue | 🟢 opened | @carol | feat |\n" +
		"\n1 items total\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'issue.get' to view one issue in full\n" +
		"- Use action 'issue.create' to open a new issue\n"
	if md != want {
		t.Errorf("FormatListGroupMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatListGroupMarkdown_ClickableLinks verifies that the group issue list
// renders the reference as a clickable link.
func TestFormatListGroupMarkdown_ClickableLinks(t *testing.T) {
	md := FormatListGroupMarkdown(ListGroupOutput{
		Issues: []Output{
			{
				IID: 5, Title: "GroupIssue", State: "opened", Author: &toolutil.IssueUserOutput{Username: "carol"},
				WebURL: "https://gitlab.example.com/issues/5",
			},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	})
	if !strings.Contains(md, "| [#5](https://gitlab.example.com/issues/5) |") {
		t.Errorf("expected clickable issue link in group list, got:\n%s", md)
	}
}

// TestFormatListGroupMarkdown_Empty verifies FormatListGroupMarkdown when empty.
func TestFormatListGroupMarkdown_Empty(t *testing.T) {
	want := "No issues found.\n"
	if got := FormatListGroupMarkdown(ListGroupOutput{}); got != want {
		t.Errorf("FormatListGroupMarkdown(empty) = %q, want %q", got, want)
	}
}

// TestFormatListAllMarkdown_Populated checks the whole rendering of the global
// listing: its own heading and hints, which no reader saw while this formatter
// shared the project listing's registry key.
func TestFormatListAllMarkdown_Populated(t *testing.T) {
	md := FormatListAllMarkdown(ListAllOutput{
		Issues: []Output{
			{IID: 100, Title: "AllIssue", State: "closed", Author: &toolutil.IssueUserOutput{Username: "dave"}, Labels: []string{"doc"}},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	})
	want := "## All Issues (1)\n\n" +
		issueListTableHeader +
		"| #100 | AllIssue | 🔴 closed | @dave | doc |\n" +
		"\n1 items total\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'issue.get' to view one issue in full\n" +
		"- Use action 'issue.update' to change state or labels\n"
	if md != want {
		t.Errorf("FormatListAllMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestListAllOutput_CarriesTheHintSetter checks that the type the global
// listing answers with still takes the next_steps the meta surface sets: it is
// defined from ListOutput, so it keeps the embedded hints field and the method
// promoted from it, and a split that lost either would drop the hints from the
// structured half of every global listing without failing anything else.
func TestListAllOutput_CarriesTheHintSetter(t *testing.T) {
	var out ListAllOutput
	setter, ok := any(&out).(toolutil.HintSetter)
	if !ok {
		t.Fatalf("*ListAllOutput does not implement toolutil.HintSetter")
	}
	setter.SetNextSteps([]string{"a hint"})
	if got := out.NextSteps; len(got) != 1 || got[0] != "a hint" {
		t.Errorf("NextSteps = %v, want the hint that was set", got)
	}
}

// TestFormatListAllMarkdown_ReachesTheRegistry checks that the global listing
// resolves to its own formatter: the two list actions shared one output type
// until ListAllOutput, so the registry had one key for the two of them and the
// global listing rendered under the project listing's heading and hints.
func TestFormatListAllMarkdown_ReachesTheRegistry(t *testing.T) {
	result := toolutil.MarkdownForResult(ListAllOutput{
		Issues:     []Output{{IID: 100, Title: "AllIssue", State: "closed"}},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	})
	if result == nil {
		t.Fatal("MarkdownForResult(ListAllOutput) = nil, want the global listing's formatter")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T, want TextContent", result.Content[0])
	}
	if first, _, _ := strings.Cut(text.Text, "\n"); first != "## All Issues (1)" {
		t.Errorf("heading = %q, want the global listing's own heading", first)
	}
}

// TestFormatListAllMarkdown_Empty verifies FormatListAllMarkdown when empty.
func TestFormatListAllMarkdown_Empty(t *testing.T) {
	want := "No issues found.\n"
	if got := FormatListAllMarkdown(ListAllOutput{}); got != want {
		t.Errorf("FormatListAllMarkdown(empty) = %q, want %q", got, want)
	}
}

// TestFormatListAllMarkdown_ClickableLinks verifies that all-issues list
// renders IIDs as clickable Markdown links.
func TestFormatListAllMarkdown_ClickableLinks(t *testing.T) {
	md := FormatListAllMarkdown(ListAllOutput{
		Issues: []Output{
			{
				IID: 100, Title: "AllIssue", State: "closed", Author: &toolutil.IssueUserOutput{Username: "dave"},
				WebURL: "https://gitlab.example.com/issues/100",
			},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	})
	if !strings.Contains(md, "| [#100](https://gitlab.example.com/issues/100) |") {
		t.Errorf("expected clickable issue link in all-issues list, got:\n%s", md)
	}
}

// TestFormatTodoMarkdown_Populated checks the whole card of a to-do item.
func TestFormatTodoMarkdown_Populated(t *testing.T) {
	md := FormatTodoMarkdown(TodoOutput{
		ID: 1, ActionName: "marked", TargetType: "Issue",
		TargetTitle: "Bug fix", TargetURL: "https://gitlab.example.com/todo/1",
		Author: &toolutil.UserBasicOutput{Username: "alice", WebURL: "https://gitlab.example.com/alice"},
		Body:   "Review the fix", State: "pending", CreatedAt: testCreatedAtCov, UpdatedAt: "2026-01-02T03:04:05Z",
	})
	want := "## Todo #1\n\n" +
		"- **Action**: marked\n" +
		"- **Target Type**: Issue\n" +
		"- **Target**: Bug fix\n" +
		"- **Author**: [@alice](https://gitlab.example.com/alice)\n" +
		"- **Body**: Review the fix\n" +
		"- **State**: pending\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		"- **Updated**: 2 Jan 2026 03:04 UTC\n" +
		"- **URL**: <https://gitlab.example.com/todo/1>\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'user.todo_mark_done' to mark this todo as completed\n" +
		"- Use action 'issue.get' to view the referenced issue\n"
	if md != want {
		t.Errorf("FormatTodoMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatTodoMarkdown_Empty checks that a to-do with nothing in it renders
// the heading and the guidance section alone.
func TestFormatTodoMarkdown_Empty(t *testing.T) {
	want := "## Todo #0\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'user.todo_mark_done' to mark this todo as completed\n" +
		"- Use action 'issue.get' to view the referenced issue\n"
	if got := FormatTodoMarkdown(TodoOutput{}); got != want {
		t.Errorf("FormatTodoMarkdown(zero)\n got %q\nwant %q", got, want)
	}
}

// TestFormatTimeStatsMarkdown_Populated checks the whole time-tracking card:
// the two durations GitLab renders and the two counts of seconds behind them.
func TestFormatTimeStatsMarkdown_Populated(t *testing.T) {
	md := FormatTimeStatsMarkdown(TimeStatsOutput{
		HumanTimeEstimate:   "3h",
		HumanTotalTimeSpent: "1h",
		TimeEstimate:        10800,
		TotalTimeSpent:      3600,
	})
	want := "## Time Tracking\n\n" +
		"- **Estimate**: 3h\n" +
		"- **Spent**: 1h\n" +
		"- **Estimate (seconds)**: 10800\n" +
		"- **Spent (seconds)**: 3600\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'issue.update' to adjust time tracking\n"
	if md != want {
		t.Errorf("FormatTimeStatsMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatTimeStatsMarkdown_Empty checks the card of an issue nobody tracked
// time on: the two seconds counts are answers at zero and stay, while the two
// durations GitLab did not render are absent.
func TestFormatTimeStatsMarkdown_Empty(t *testing.T) {
	want := "## Time Tracking\n\n" +
		"- **Estimate (seconds)**: 0\n" +
		"- **Spent (seconds)**: 0\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'issue.update' to adjust time tracking\n"
	if got := FormatTimeStatsMarkdown(TimeStatsOutput{}); got != want {
		t.Errorf("FormatTimeStatsMarkdown(zero)\n got %q\nwant %q", got, want)
	}
}

// TestFormatParticipantsMarkdown_Populated checks the whole participants table.
func TestFormatParticipantsMarkdown_Populated(t *testing.T) {
	md := FormatParticipantsMarkdown(ParticipantsOutput{
		Participants: []ParticipantOutput{
			{ID: 1, Username: "alice", Name: "Alice A", State: "active", WebURL: "https://gitlab.example.com/alice"},
			{ID: 2, Username: "bob", Name: "Bob B", State: "blocked", Locked: true},
		},
	})
	want := "## Participants (2)\n\n" +
		"| Username | Name | State | Locked |\n" +
		"| --- | --- | --- | --- |\n" +
		"| [@alice](https://gitlab.example.com/alice) | Alice A | active | ❌ |\n" +
		"| @bob | Bob B | blocked | ✅ |\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'issue.get' to view the issue details\n" +
		"- Use action 'issue.note_create' to notify participants\n"
	if md != want {
		t.Errorf("FormatParticipantsMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatParticipantsMarkdown_NoProfileLinks_NoPreserveHint verifies that
// the instruction to keep links is left out when no participant carries a
// profile URL, since no username in the table is then a link.
func TestFormatParticipantsMarkdown_NoProfileLinks_NoPreserveHint(t *testing.T) {
	md := FormatParticipantsMarkdown(ParticipantsOutput{
		Participants: []ParticipantOutput{{ID: 2, Username: "bob", Name: "Bob B", State: "active"}},
	})
	want := "## Participants (1)\n\n" +
		"| Username | Name | State | Locked |\n" +
		"| --- | --- | --- | --- |\n" +
		"| @bob | Bob B | active | ❌ |\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'issue.get' to view the issue details\n" +
		"- Use action 'issue.note_create' to notify participants\n"
	if md != want {
		t.Errorf("FormatParticipantsMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatParticipantsMarkdown_APageOfALongerList verifies that a page of
// participants which is not the whole list says so: the total in the heading,
// the page between the heading and the table, and the pagination line before
// the next steps.
func TestFormatParticipantsMarkdown_APageOfALongerList(t *testing.T) {
	md := FormatParticipantsMarkdown(ParticipantsOutput{
		Participants: []ParticipantOutput{{ID: 2, Username: "bob", Name: "Bob B", State: "active"}},
		Pagination:   toolutil.PaginationOutput{Page: 1, PerPage: 1, TotalItems: 2, TotalPages: 2, NextPage: 2, HasMore: true},
	})
	want := "## Participants (2)\n\n" +
		"Showing 1 of 2 results (page 1 of 2)\n\n" +
		"| Username | Name | State | Locked |\n" +
		"| --- | --- | --- | --- |\n" +
		"| @bob | Bob B | active | ❌ |\n" +
		"\nPage 1 of 2 | 2 items total | 1 per page\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'issue.get' to view the issue details\n" +
		"- Use action 'issue.note_create' to notify participants\n"
	if md != want {
		t.Errorf("FormatParticipantsMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatParticipantsMarkdown_Empty verifies FormatParticipantsMarkdown when empty.
func TestFormatParticipantsMarkdown_Empty(t *testing.T) {
	want := "No participants found.\n"
	if got := FormatParticipantsMarkdown(ParticipantsOutput{}); got != want {
		t.Errorf("FormatParticipantsMarkdown(empty) = %q, want %q", got, want)
	}
}

// TestFormatRelatedMRsMarkdown_Populated checks the whole table of the merge
// requests tied to an issue: the reference linked, the state with the merge
// request emoji, and the branches in the one column that names both.
func TestFormatRelatedMRsMarkdown_Populated(t *testing.T) {
	md := FormatRelatedMRsMarkdown(RelatedMRsOutput{
		MergeRequests: []RelatedMROutput{
			{
				IID: 3, Title: "Fix MR", State: "merged", Author: &toolutil.MergeRequestAuthorOutput{Username: "carol"},
				SourceBranch: "fix", TargetBranch: "main", WebURL: "https://gitlab.example.com/mr/3",
			},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 1},
	}, "Related MRs")
	want := "## Related MRs (1)\n\n" +
		"| IID | Title | State | Author | Source -> Target |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| [!3](https://gitlab.example.com/mr/3) | Fix MR | 🟣 merged | @carol | fix -> main |\n" +
		"\n1 items total\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'merge_request.get' to view one merge request in full\n" +
		// The diff is a route on the mr_review catalog group, not on
		// merge_request. This wanted merge_request.changes_get, which is not
		// an action, so it was holding the formatter to a hint a model could
		// not follow.
		"- Use action 'mr_review.changes_get' to see its diff\n"
	if md != want {
		t.Errorf("FormatRelatedMRsMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatRelatedMRsMarkdown_HeadingCountsTheTotal checks that the heading
// counts what the response reports in all rather than the length of the page,
// which is what a reader deciding whether to page again reads.
func TestFormatRelatedMRsMarkdown_HeadingCountsTheTotal(t *testing.T) {
	md := FormatRelatedMRsMarkdown(RelatedMRsOutput{
		MergeRequests: []RelatedMROutput{{IID: 1, Title: "A", State: "opened"}, {IID: 2, Title: "B", State: "opened"}},
		Pagination:    toolutil.PaginationOutput{Page: 1, PerPage: 2, TotalItems: 45, TotalPages: 23, HasMore: true},
	}, "Related MRs")
	if first, _, _ := strings.Cut(md, "\n"); first != "## Related MRs (45)" {
		t.Errorf("heading = %q, want the total the response reports", first)
	}
}

// TestRelatedMRsMarkdownRegistry verifies that each of the two list outputs is
// registered under the heading of its own route, with the same row.
func TestRelatedMRsMarkdownRegistry(t *testing.T) {
	row := RelatedMROutput{IID: 7, Title: "Fix", State: "opened"}
	for _, tt := range []struct {
		heading string
		output  any
	}{
		{"Closing MRs", RelatedMRsOutput{MergeRequests: []RelatedMROutput{row}}},
		{"Related MRs", RelatedMRsDetailOutput{MergeRequests: []RelatedMRDetailOutput{{RelatedMROutput: row}}}},
	} {
		t.Run(tt.heading, func(t *testing.T) {
			result := toolutil.MarkdownForResult(tt.output)
			if result == nil {
				t.Fatalf("MarkdownForResult(%T) returned nil", tt.output)
			}
			text, ok := result.Content[0].(*mcp.TextContent)
			if !ok {
				t.Fatalf("content[0] = %T, want TextContent", result.Content[0])
			}
			if want := FormatRelatedMRsMarkdown(RelatedMRsOutput{MergeRequests: []RelatedMROutput{row}}, tt.heading); text.Text != want {
				t.Errorf("markdown = %q, want %q", text.Text, want)
			}
		})
	}
}

// TestFormatRelatedMRsMarkdown_NoState checks the row of a merge request the
// response sent no state for: the cell is empty rather than an emoji with
// nothing beside it, and a whitespace-only state counts as none.
func TestFormatRelatedMRsMarkdown_NoState(t *testing.T) {
	md := FormatRelatedMRsMarkdown(RelatedMRsOutput{
		MergeRequests: []RelatedMROutput{{IID: 4, Title: "Stateless", State: " ", SourceBranch: "a", TargetBranch: "b"}},
	}, "Related MRs")
	if !strings.Contains(md, "| !4 | Stateless |  |  | a -> b |\n") {
		t.Errorf("FormatRelatedMRsMarkdown(no state) = %q, want an empty state cell", md)
	}
}

// TestFormatRelatedMRsMarkdown_Empty verifies FormatRelatedMRsMarkdown when empty.
func TestFormatRelatedMRsMarkdown_Empty(t *testing.T) {
	want := "No merge requests found.\n"
	if got := FormatRelatedMRsMarkdown(RelatedMRsOutput{}, "Closing MRs"); got != want {
		t.Errorf("FormatRelatedMRsMarkdown(empty) = %q, want %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// handleList helper
// ---------------------------------------------------------------------------.

// TestHandleList checks the "@handle" list a card row shows: each name escaped
// for the line it lands on, and nothing at all for no names, so a card never
// shows a bare "@".
func TestHandleList(t *testing.T) {
	if got := handleList([]string{"alice", "bob"}); got != "@alice, @bob" {
		t.Errorf("handleList = %q, want %q", got, "@alice, @bob")
	}
	if got := handleList([]string{}); got != "" {
		t.Errorf("handleList(empty) = %q, want the empty string", got)
	}
	if got := handleList([]string{"", "a|b"}); got != "@a&#124;b" {
		t.Errorf("handleList(hostile) = %q, want the blank dropped and the pipe escaped", got)
	}
}

// TestListers_DueDateThatIsNotAKeyword_IsRefusedBeforeAnyRequest verifies the
// three issue listings refuse a due_date filter GitLab's finder matches no
// keyword for, naming the keywords and quoting the value, before any request.
// A date is what a model sends to a filter named due_date, and GitLab answers
// it with the list unfiltered rather than an error (issue 1308).
func TestListers_DueDateThatIsNotAKeyword_IsRefusedBeforeAnyRequest(t *testing.T) {
	const notAKeyword = "2026-01-01"
	listers := map[string]func(*gitlabclient.Client) error{
		"list": func(client *gitlabclient.Client) error {
			_, err := List(context.Background(), client, ListInput{ProjectID: testProjectID, DueDate: notAKeyword})
			return err
		},
		"list_all": func(client *gitlabclient.Client) error {
			_, err := ListAll(context.Background(), client, ListAllInput{DueDate: notAKeyword})
			return err
		},
		"list_group": func(client *gitlabclient.Client) error {
			_, err := ListGroup(context.Background(), client, ListGroupInput{GroupID: "10", DueDate: notAKeyword})
			return err
		},
	}
	for name, list := range listers {
		t.Run(name, func(t *testing.T) {
			err := list(testutil.NewTestClient(t, testutil.ForbiddenHandler(t)))
			if err == nil {
				t.Fatalf("%s with due_date=%q returned no error, want a refusal", name, notAKeyword)
			}
			for _, fragment := range []string{"due_date must be one of", "overdue", "next_month_and_previous_two_weeks", strconv.Quote(notAKeyword)} {
				if !strings.Contains(err.Error(), fragment) {
					t.Errorf("%s error = %q, want it to carry %q", name, err, fragment)
				}
			}
		})
	}
}

// TestListers_DueDateKeyword_ReachesTheQuery verifies every keyword GitLab's
// finder matches is forwarded to the query as written.
func TestListers_DueDateKeyword_ReachesTheQuery(t *testing.T) {
	for _, keyword := range dueDateFilterKeywords {
		t.Run(keyword, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertQueryParam(t, r, "due_date", keyword)
				testutil.RespondJSON(w, http.StatusOK, "[]")
			}))
			if _, err := List(context.Background(), client, ListInput{ProjectID: testProjectID, DueDate: keyword}); err != nil {
				t.Fatalf("List(due_date=%q) unexpected error: %v", keyword, err)
			}
		})
	}
}

// TestList_TimestampFilterThatDoesNotParse_IsRefusedBeforeAnyRequest verifies
// the project issue list refuses a created or updated bound it cannot read,
// naming the field and quoting the value, before any request (issue 1308).
func TestList_TimestampFilterThatDoesNotParse_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := List(context.Background(), client, ListInput{ProjectID: testProjectID, UpdatedBefore: "not-a-date"})
	if err == nil || !strings.Contains(err.Error(), "updated_before must be") || !strings.Contains(err.Error(), `"not-a-date"`) {
		t.Errorf("List() error = %v, want the updated_before refusal quoting the value", err)
	}
}

// ---------------------------------------------------------------------------
// parseDueDate
// ---------------------------------------------------------------------------.

// TestParseDueDate_Valid verifies ParseDueDate when valid.
func TestParseDueDate_Valid(t *testing.T) {
	d, err := parseDueDate("2026-06-15")
	if err != nil {
		t.Fatalf("parseDueDate valid: unexpected error: %v", err)
	}
	if d == nil {
		t.Fatal("parseDueDate valid: got nil")
	}
}

// TestParseDueDate_Invalid verifies ParseDueDate when invalid.
func TestParseDueDate_Invalid(t *testing.T) {
	_, err := parseDueDate("not-a-date")
	if err == nil {
		t.Fatal("parseDueDate invalid: expected error, got nil")
	}
	if !strings.Contains(err.Error(), "due_date must be a date") {
		t.Errorf("parseDueDate error = %q, want 'due_date must be a date' substring", err.Error())
	}
}

// TestParseDueDate_OtherSpellings verifies the spellings around YYYY-MM-DD.
// An RFC 3339 timestamp is read for the day it names, which is what GitLab's
// Date parameter does with it and what the date inputs across the catalog now
// share (issue 1308); a locale-ordered or space-separated value is still
// refused, since nothing in it says which field is the month.
func TestParseDueDate_OtherSpellings(t *testing.T) {
	accepted := map[string]string{
		"2026-01-15T10:00:00Z":      "2026-01-15",
		"2026-01-15T23:00:00-05:00": "2026-01-15",
	}
	for in, want := range accepted {
		t.Run(in, func(t *testing.T) {
			got, err := parseDueDate(in)
			if err != nil || got == nil || got.String() != want {
				t.Errorf("parseDueDate(%q) = %v, %v, want %s", in, got, err, want)
			}
		})
	}
	for _, tc := range []string{"2026-01-15 10:00:00", "01/15/2026", "15-01-2026"} {
		t.Run(tc, func(t *testing.T) {
			_, err := parseDueDate(tc)
			if err == nil {
				t.Errorf("parseDueDate(%q): expected error for a value that is not a date", tc)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// buildUpdateOpts
// ---------------------------------------------------------------------------.

// TestBuildUpdateOpts_AllFields verifies BuildUpdateOpts when all fields.
func TestBuildUpdateOpts_AllFields(t *testing.T) {
	conf := true
	locked := false
	milestoneID := int64(5)
	opts, err := buildUpdateOpts(UpdateInput{
		Title:            "New Title",
		Description:      new("New Description"),
		StateEvent:       "close",
		AssigneeIDs:      []int64{1, 2},
		Labels:           []string{"a"},
		AddLabels:        []string{"b"},
		RemoveLabels:     []string{"c"},
		MilestoneID:      &milestoneID,
		DueDate:          new("2026-12-31"),
		Confidential:     &conf,
		IssueType:        "incident",
		Weight:           toolutil.NullableOf[int64](3),
		EpicID:           new(int64(4)),
		DiscussionLocked: &locked,
	})
	if err != nil {
		t.Fatalf("buildUpdateOpts: unexpected error: %v", err)
	}
	assertUpdateOptsFields(t, opts)
	assertUpdateOptsMetadata(t, opts, &conf, &locked)
}

// TestBuildUpdateOpts_MilestoneZeroUnsets verifies milestone_id 0 is forwarded
// instead of being treated as an omitted field.
func TestBuildUpdateOpts_MilestoneZeroUnsets(t *testing.T) {
	zero := int64(0)
	opts, err := buildUpdateOpts(UpdateInput{MilestoneID: &zero})
	if err != nil {
		t.Fatalf("buildUpdateOpts() error = %v", err)
	}
	if opts.MilestoneID == nil || *opts.MilestoneID != 0 {
		t.Fatalf("MilestoneID = %#v, want pointer to 0", opts.MilestoneID)
	}
}

// assertUpdateOptsFields checks update opts fields invariants for tests.
func assertUpdateOptsFields(t *testing.T, opts *gl.UpdateIssueOptions) {
	t.Helper()
	if opts.Title == nil || *opts.Title != "New Title" {
		t.Error("buildUpdateOpts: Title not set")
	}
	if opts.Description == nil {
		t.Error("buildUpdateOpts: Description not set")
	}
	if opts.StateEvent == nil || *opts.StateEvent != "close" {
		t.Error("buildUpdateOpts: StateEvent not set")
	}
	if opts.AssigneeIDs == nil || len(*opts.AssigneeIDs) != 2 {
		t.Error("buildUpdateOpts: AssigneeIDs not set")
	}
	if opts.Labels == nil {
		t.Error("buildUpdateOpts: Labels not set")
	}
	if opts.AddLabels == nil {
		t.Error("buildUpdateOpts: AddLabels not set")
	}
	if opts.RemoveLabels == nil {
		t.Error("buildUpdateOpts: RemoveLabels not set")
	}
}

// assertUpdateOptsMetadata checks update opts metadata invariants for tests.
func assertUpdateOptsMetadata(t *testing.T, opts *gl.UpdateIssueOptions, wantConf, wantLocked *bool) {
	t.Helper()
	if opts.MilestoneID == nil || *opts.MilestoneID != 5 {
		t.Error("buildUpdateOpts: MilestoneID not set")
	}
	if opts.DueDate == nil {
		t.Error("buildUpdateOpts: DueDate not set")
	}
	if opts.Confidential == nil || *opts.Confidential != *wantConf {
		t.Error("buildUpdateOpts: Confidential not set")
	}
	if opts.IssueType == nil || *opts.IssueType != "incident" {
		t.Error("buildUpdateOpts: IssueType not set")
	}
	if opts.Weight == nil || *opts.Weight != 3 {
		t.Error("buildUpdateOpts: Weight not set")
	}
	if opts.EpicID == nil || *opts.EpicID != 4 {
		t.Error("buildUpdateOpts: EpicID not set")
	}
	if opts.DiscussionLocked == nil || *opts.DiscussionLocked != *wantLocked {
		t.Error("buildUpdateOpts: DiscussionLocked not set")
	}
}

// TestBuildUpdateOpts_InvalidDueDate verifies BuildUpdateOpts when invalid due date.
func TestBuildUpdateOpts_InvalidDueDate(t *testing.T) {
	_, err := buildUpdateOpts(UpdateInput{DueDate: new("bad-date")})
	if err == nil {
		t.Fatal("buildUpdateOpts: expected error for invalid due date, got nil")
	}
}

// TestBuildUpdateOpts_EmptyInput_LeavesEveryOptionUnset checks that an input
// setting nothing produces options setting nothing, so a caller changing one
// field never clears the rest.
//
// It used to assert only that the options were non-nil, which is true of every
// mistake this can make: a guard widened from "> 0" to ">= 0" sends a weight of
// zero and an epic of zero, and one widened on the assignee slice sends
// assignee_ids as null on every update that names no assignee.
func TestBuildUpdateOpts_EmptyInput_LeavesEveryOptionUnset(t *testing.T) {
	opts, err := buildUpdateOpts(UpdateInput{})
	if err != nil {
		t.Fatalf("buildUpdateOpts empty: %v", err)
	}
	if opts == nil {
		t.Fatal("buildUpdateOpts empty: got nil opts")
	}
	for _, tt := range []struct {
		name string
		set  bool
	}{
		{"Title", opts.Title != nil},
		{"Description", opts.Description != nil},
		{"StateEvent", opts.StateEvent != nil},
		{"AssigneeID", opts.AssigneeID != nil},
		{"AssigneeIDs", opts.AssigneeIDs != nil},
		{"Labels", opts.Labels != nil},
		{"AddLabels", opts.AddLabels != nil},
		{"RemoveLabels", opts.RemoveLabels != nil},
		{"MilestoneID", opts.MilestoneID != nil},
		{"DueDate", opts.DueDate != nil},
		{"Confidential", opts.Confidential != nil},
		{"IssueType", opts.IssueType != nil},
		{"Weight", opts.Weight != nil},
		{"EpicID", opts.EpicID != nil},
		{"DiscussionLocked", opts.DiscussionLocked != nil},
		{"UpdatedAt", opts.UpdatedAt != nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.set {
				t.Errorf("buildUpdateOpts(empty) set %s, want it left alone", tt.name)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// ToOutput edge cases
// ---------------------------------------------------------------------------.

// assertPopulatedObjects verifies the strict object fields and their additive
// convenience scalars produced by [ToOutput] for a fully-populated issue. It is
// extracted from TestToOutput_Populated to keep that test below the cognitive
// complexity threshold.
func assertPopulatedObjects(t *testing.T, out Output) {
	t.Helper()
	assertPopulatedPeople(t, out)
	if out.References == nil || out.References.Full != "proj#10" || out.References.Short != "#10" {
		t.Errorf("References = %v, want full proj#10 short #10", out.References)
	}
	if out.Epic == nil || out.Epic.Title != "Big Epic" || out.Epic.Author == nil || out.Epic.Author.Username != "eve" {
		t.Errorf("Epic = %v, want title Big Epic author eve", out.Epic)
	}
	if out.Milestone == nil || out.Milestone.Title != "v1" {
		t.Errorf("Milestone = %v, want title v1", out.Milestone)
	}
}

// assertPopulatedPeople verifies the author/assignee/closer object fields and
// their convenience scalars produced by [ToOutput].
func assertPopulatedPeople(t *testing.T, out Output) {
	t.Helper()
	if out.Author == nil || out.Author.Username != "alice" {
		t.Errorf("Author = %v, want username alice", out.Author)
	}
	if len(out.Assignees) != 2 || out.Assignees[0].Username != "bob" || out.Assignees[1].Username != "carol" {
		t.Errorf("Assignees = %v, want bob, carol", out.Assignees)
	}
	if out.Assignee == nil || out.Assignee.Username != "bob" {
		t.Errorf("Assignee = %v, want username bob", out.Assignee)
	}
	if out.ClosedBy == nil || out.ClosedBy.Username != "dave" {
		t.Errorf("ClosedBy = %v, want username dave", out.ClosedBy)
	}
}

// TestToOutput_Populated verifies that ToOutput carries the nested objects of a
// fully specified gl.Issue (author, assignees, closer, milestone, epic,
// references, task completion, time stats) onto the output, along with the
// subscribed, confidential, discussion-locked, weight and epic-issue values.
// It used to claim to map every field without mistranslation while setting
// health_status, upvotes and downvotes and reading none of them back; the
// scalars are held one distinct value each by
// TestGet_EveryScalar_LandsOnItsOwnField.
func TestToOutput_Populated(t *testing.T) {
	now := new(gl.ISOTime)
	issue := &gl.Issue{
		ID: 1, IID: 10, Title: "Test", Description: "Desc", State: "opened",
		Labels:               gl.Labels{"a", "b"},
		Author:               &gl.IssueAuthor{ID: 1, Username: "alice", Name: "Alice"},
		Milestone:            &gl.Milestone{ID: 7, Title: "v1"},
		Assignees:            []*gl.IssueAssignee{{Username: "bob"}, {Username: "carol"}},
		Assignee:             &gl.IssueAssignee{Username: "bob"}, //nolint:staticcheck // deprecated SDK field/API is exposed deliberately: the 1:1 parity policy mirrors the full surface while upstream keeps it
		WebURL:               "https://example.com",
		Confidential:         true,
		DiscussionLocked:     true,
		ProjectID:            42,
		Weight:               5,
		HealthStatus:         "on_track",
		MergeRequestCount:    2,
		UserNotesCount:       10,
		Upvotes:              3,
		Downvotes:            1,
		MovedToID:            99,
		EpicIssueID:          7,
		DueDate:              now,
		ClosedBy:             &gl.IssueCloser{Username: "dave"},
		References:           &gl.IssueReferences{Short: "#10", Relative: "proj#10", Full: "proj#10"},
		Epic:                 &gl.Epic{ID: 3, Title: "Big Epic", Author: &gl.EpicAuthor{Username: "eve"}, Labels: []string{"x"}},
		TaskCompletionStatus: &gl.TasksCompletionStatus{CompletedCount: 2, Count: 5},
		Subscribed:           true,
		TimeStats:            &gl.TimeStats{TimeEstimate: 3600, TotalTimeSpent: 1800},
	}
	// The weight is the captured one, not the SDK's: the SDK's int64 reads
	// GitLab's null as 0, so a different value here shows which is read.
	out := ToOutput(issue, toolutil.IssueExtra{Weight: new(int64(6))})
	assertPopulatedObjects(t, out)
	if out.TaskCompletionStatus == nil || out.TaskCompletionStatus.CompletedCount != 2 || out.TaskCompletionStatus.Count != 5 {
		t.Errorf("TaskCompletionStatus = %+v, want 2/5", out.TaskCompletionStatus)
	}
	if !out.Subscribed {
		t.Error("Subscribed = false, want true")
	}
	if out.TimeStats == nil || out.TimeStats.TimeEstimate != 3600 || out.TimeStats.TotalTimeSpent != 1800 {
		t.Errorf("TimeStats = %+v, want 3600/1800", out.TimeStats)
	}
	if out.EpicIssueID != 7 {
		t.Errorf("EpicIssueID = %d, want 7", out.EpicIssueID)
	}
	if !out.Confidential {
		t.Error("Confidential = false, want true")
	}
	if !out.DiscussionLocked {
		t.Error("DiscussionLocked = false, want true")
	}
	if out.Weight == nil || *out.Weight != 6 {
		t.Errorf("Weight = %v, want the captured 6", out.Weight)
	}
}

// TestToOutput_NilOptionalFields verifies ToOutput when nil optional fields.
func TestToOutput_NilOptionalFields(t *testing.T) {
	issue := &gl.Issue{
		ID: 2, IID: 20, Title: "Minimal", State: "opened",
	}
	out := ToOutput(issue, toolutil.IssueExtra{})
	if out.Author != nil {
		t.Errorf("Author = %v, want nil for nil author", out.Author)
	}
	if out.Milestone != nil {
		t.Errorf("Milestone = %v, want nil for nil milestone", out.Milestone)
	}
	if out.ClosedBy != nil {
		t.Errorf("ClosedBy = %v, want nil for nil ClosedBy", out.ClosedBy)
	}
	if out.References != nil {
		t.Errorf("References = %v, want nil for nil references", out.References)
	}
	if out.Epic != nil {
		t.Errorf("Epic = %v, want nil for nil epic", out.Epic)
	}
	if out.Assignee != nil {
		t.Errorf("Assignee = %v, want nil for nil assignee", out.Assignee)
	}
	if len(out.Labels) != 0 {
		t.Errorf("Labels = %v, want empty slice", out.Labels)
	}
	if out.Assignees == nil || len(out.Assignees) != 0 {
		t.Errorf("Assignees = %v, want empty (non-nil) slice", out.Assignees)
	}
}

// TestToOutput_ConverterBranches exercises the nil-element and full-field
// branches of the strict object converters added in the 1:1 object migration:
// an assignees slice containing a nil element, a full milestone object, and an
// epic whose own author is nil.
func TestToOutput_ConverterBranches(t *testing.T) {
	now := new(gl.ISOTime)
	ts := time.Now()
	issue := &gl.Issue{
		ID: 9, IID: 90, Title: "Branches", State: "opened",
		// Slice carrying a nil element: the converter must skip it but keep the
		// real assignee, and the convenience-scalar list must do the same.
		Assignees: []*gl.IssueAssignee{nil, {Username: "real"}},
		// LabelDetails slice with a nil element exercises that skip branch.
		LabelDetails: []*gl.LabelDetails{nil, {ID: 1, Name: "bug"}},
		Milestone: &gl.Milestone{
			ID: 1, IID: 2, GroupID: 3, ProjectID: 4, Title: "M", Description: "D",
			State: "active", WebURL: "https://example.com/m",
			StartDate: now, DueDate: now, Expired: new(true),
			// Non-nil time pointers exercise the formatTimePtr format branch.
			CreatedAt: &ts, UpdatedAt: &ts,
		},
		// Epic with a nil author exercises the epicAuthorOutput nil branch.
		Epic: &gl.Epic{ID: 5, Title: "E", StartDate: now, DueDate: now},
	}
	out := ToOutput(issue, toolutil.IssueExtra{})
	if len(out.Assignees) != 1 || out.Assignees[0].Username != "real" {
		t.Fatalf("Assignees = %v, want one entry 'real' (nil skipped)", out.Assignees)
	}
	if out.Milestone == nil || out.Milestone.WebURL != "https://example.com/m" || out.Milestone.Expired == nil || !*out.Milestone.Expired {
		t.Fatalf("Milestone = %v, want full object with expired=true", out.Milestone)
	}
	if out.Milestone.Title != "M" {
		t.Fatalf("Milestone.Title = %q, want M", out.Milestone.Title)
	}
	if out.Epic == nil || out.Epic.Author != nil {
		t.Fatalf("Epic = %v, want non-nil epic with nil author", out.Epic)
	}
	if out.Milestone.CreatedAt == "" {
		t.Fatalf("Milestone.CreatedAt = empty, want formatted timestamp")
	}
	if len(out.LabelDetails) != 1 || out.LabelDetails[0].Name != "bug" {
		t.Fatalf("LabelDetails = %v, want one entry 'bug' (nil skipped)", out.LabelDetails)
	}
}

// TestFormatMarkdown_ObjectDerivedFields verifies the Markdown helpers derive
// author, assignee, and closer names from the full SDK objects.
func TestFormatMarkdown_ObjectDerivedFields(t *testing.T) {
	md := FormatMarkdown(Output{
		IID: 7, Title: "Objects", State: "closed",
		Author:    &toolutil.IssueUserOutput{Username: "obj-author"},
		Assignees: []*toolutil.IssueUserOutput{{Username: "obj-assignee"}},
		ClosedBy:  &toolutil.IssueUserOutput{Username: "obj-closer"},
		WebURL:    "https://example.com/7",
	})
	want := "## 🔴 Issue #7: Objects\n\n" +
		"- **State**: 🔴 closed\n" +
		"- **Author**: @obj-author\n" +
		"- **Assignees**: @obj-assignee\n" +
		"- **Closed By**: @obj-closer\n" +
		"- **URL**: <https://example.com/7>\n" +
		issueCardHints
	if md != want {
		t.Errorf("FormatMarkdown(objects)\n got %q\nwant %q", md, want)
	}
}

// TestFormatMarkdown_ClosedNoCloser checks the whole card of a closed issue
// whose closer object the response omitted: no "Closed By" row at all, rather
// than a label with an empty handle after it.
func TestFormatMarkdown_ClosedNoCloser(t *testing.T) {
	want := "## 🔴 Issue #8: Closed\n\n" +
		"- **State**: 🔴 closed\n" +
		"- **URL**: <https://example.com/8>\n" +
		issueCardHints
	if got := FormatMarkdown(Output{IID: 8, Title: "Closed", State: "closed", WebURL: "https://example.com/8"}); got != want {
		t.Errorf("FormatMarkdown(no closer)\n got %q\nwant %q", got, want)
	}
}

// TestToOutput_IssueType verifies ToOutput when issue type.
func TestToOutput_IssueType(t *testing.T) {
	issue := &gl.Issue{ID: 3, IssueType: new("task")}
	out := ToOutput(issue, toolutil.IssueExtra{})
	if out.IssueType != "task" {
		t.Errorf("IssueType = %q, want task", out.IssueType)
	}
}

// ---------------------------------------------------------------------------
// timeStatsToOutput
// ---------------------------------------------------------------------------.

// TestTimeStatsToOutput_Nil verifies TimeStatsToOutput when nil.
func TestTimeStatsToOutput_Nil(t *testing.T) {
	out := timeStatsToOutput(nil)
	if out.TimeEstimate != 0 || out.TotalTimeSpent != 0 {
		t.Errorf("timeStatsToOutput(nil) = %+v, want zero", out)
	}
}

// TestTimeStatsToOutput_Populated verifies TimeStatsToOutput when populated.
func TestTimeStatsToOutput_Populated(t *testing.T) {
	ts := &gl.TimeStats{
		HumanTimeEstimate:   "2h",
		HumanTotalTimeSpent: "30m",
		TimeEstimate:        7200,
		TotalTimeSpent:      1800,
	}
	out := timeStatsToOutput(ts)
	if out.HumanTimeEstimate != "2h" {
		t.Errorf("HumanTimeEstimate = %q, want 2h", out.HumanTimeEstimate)
	}
	if out.TotalTimeSpent != 1800 {
		t.Errorf("TotalTimeSpent = %d, want 1800", out.TotalTimeSpent)
	}
}

// ---------------------------------------------------------------------------
// basicMRToOutput
// ---------------------------------------------------------------------------.

// TestBasicMRToOutput verifies basicMRToOutput surfaces the full
// BasicMergeRequest fidelity: nested user objects, milestone, references,
// time-stats, task-completion, label details, labels, scalar flags, and
// timestamps.
func TestBasicMRToOutput(t *testing.T) {
	created := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	updated := time.Date(2024, 2, 3, 4, 5, 6, 0, time.UTC)
	merged := time.Date(2024, 3, 4, 5, 6, 7, 0, time.UTC)
	mergeAfter := time.Date(2024, 4, 5, 6, 7, 8, 0, time.UTC)
	prepared := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	closed := time.Date(2024, 6, 7, 8, 9, 10, 0, time.UTC)
	mr := &gl.BasicMergeRequest{
		ID: 1, IID: 2, ProjectID: 7, Title: "MR1", State: "merged",
		Description:  "body",
		SourceBranch: "feat", TargetBranch: "main",
		// Three distinct project ids: a fork's source project differs from
		// the project the merge request lives in, and while the fixture gave
		// both the same value a converter reading one for the other passed.
		SourceProjectID: 6, TargetProjectID: 8,
		Author:    &gl.BasicUser{ID: 11, Username: "alice", Name: "Alice", State: "active", AvatarURL: "a.png", WebURL: "u", CreatedAt: &created},
		Assignee:  &gl.BasicUser{Username: "bob"},
		Assignees: []*gl.BasicUser{{Username: "bob"}, nil, {Username: "carol"}},
		Reviewers: []*gl.BasicUser{{Username: "dave"}},
		MergeUser: &gl.BasicUser{Username: "merger"},
		MergedBy:  &gl.BasicUser{Username: "mergedby"}, //nolint:staticcheck // deprecated SDK field/API is exposed deliberately: the 1:1 parity policy mirrors the full surface while upstream keeps it
		ClosedBy:  &gl.BasicUser{Username: "closer"},
		Milestone: &gl.Milestone{ID: 5, Title: "v1"},
		Labels:    gl.Labels{"l1", "l2"},
		LabelDetails: []*gl.LabelDetails{
			{ID: 3, Name: "bug", Color: "#fff"}, nil,
		},
		References:                  &gl.IssueReferences{Short: "!2", Relative: "p!2", Full: "g/p!2"},
		TimeStats:                   &gl.TimeStats{TimeEstimate: 3600},
		TaskCompletionStatus:        &gl.TasksCompletionStatus{Count: 4, CompletedCount: 1},
		Draft:                       true,
		Imported:                    true,
		ImportedFrom:                "github",
		DetailedMergeStatus:         "mergeable",
		MergeWhenPipelineSucceeds:   true,
		SHA:                         "abc",
		MergeCommitSHA:              "def",
		SquashCommitSHA:             "ghi",
		Squash:                      true,
		SquashOnMerge:               true,
		ShouldRemoveSourceBranch:    true,
		ForceRemoveSourceBranch:     true,
		AllowCollaboration:          true,
		AllowMaintainerToPush:       true,
		DiscussionLocked:            true,
		HasConflicts:                true,
		BlockingDiscussionsResolved: true,
		Upvotes:                     9, Downvotes: 2, UserNotesCount: 3,
		// Six distinct instants, one per timestamp, so a pair swapped in the
		// converter cannot pass: the fixture used to carry two values across
		// the six fields and the assertion only asked that each be non-empty.
		CreatedAt: &created, UpdatedAt: &updated, MergedAt: &merged,
		MergeAfter: &mergeAfter, PreparedAt: &prepared, ClosedAt: &closed,
		WebURL: "https://gitlab.example.com/mr/1",
	}
	approvals := int64(2)
	out := basicMRToOutput(mr, toolutil.MergeRequestExtra{
		ApprovalsBeforeMerge: &approvals,
		MergeStatus:          "can_be_merged",
		Reference:            "!2",
		WorkInProgress:       true,
	})

	assertRelatedMRCapturedKeys(t, out)
	if out.Author == nil || out.Author.Username != "alice" || out.Author.ID != 11 {
		t.Errorf("Author = %+v, want the alice user", out.Author)
	}
	if out.IID != 2 {
		t.Errorf("IID = %d, want 2", out.IID)
	}
	if out.ProjectID != 7 || out.SourceProjectID != 6 || out.TargetProjectID != 8 {
		t.Errorf("project ids = %d/%d/%d, want 7/6/8", out.ProjectID, out.SourceProjectID, out.TargetProjectID)
	}
	assertRelatedMRNested(t, out)
	assertRelatedMRFlags(t, out)
	if out.ImportedFrom != "github" || out.DetailedMergeStatus != "mergeable" {
		t.Errorf("ImportedFrom/DetailedMergeStatus = %q/%q", out.ImportedFrom, out.DetailedMergeStatus)
	}
	if out.SHA != "abc" || out.MergeCommitSHA != "def" || out.SquashCommitSHA != "ghi" {
		t.Errorf("shas = %q/%q/%q", out.SHA, out.MergeCommitSHA, out.SquashCommitSHA)
	}
	if out.Upvotes != 9 || out.Downvotes != 2 || out.UserNotesCount != 3 {
		t.Errorf("counts = %d/%d/%d", out.Upvotes, out.Downvotes, out.UserNotesCount)
	}
	assertRelatedMRTimestamps(t, out, map[string]time.Time{
		"CreatedAt": created, "UpdatedAt": updated, "MergedAt": merged,
		"MergeAfter": mergeAfter, "PreparedAt": prepared, "ClosedAt": closed,
	})
	if out.WebURL != "https://gitlab.example.com/mr/1" {
		t.Errorf("WebURL = %q, want correct URL", out.WebURL)
	}
}

// assertRelatedMRCapturedKeys asserts the four keys the converter takes from
// the captured response rather than from gl.BasicMergeRequest, which declares
// none of them (ADR-0021).
func assertRelatedMRCapturedKeys(t *testing.T, out RelatedMROutput) {
	t.Helper()
	if out.ApprovalsBeforeMerge == nil || *out.ApprovalsBeforeMerge != 2 {
		t.Errorf("ApprovalsBeforeMerge = %v, want 2", out.ApprovalsBeforeMerge)
	}
	if out.MergeStatus != "can_be_merged" || out.Reference != "!2" || !out.WorkInProgress {
		t.Errorf("captured keys = %q/%q/%t, want can_be_merged/!2/true", out.MergeStatus, out.Reference, out.WorkInProgress)
	}
}

// assertRelatedMRNested asserts the nested user, milestone, label, reference,
// time-stats, and task-completion objects produced from the populated fixture,
// including the nil-element-skipping behavior of the slice converters.
func assertRelatedMRNested(t *testing.T, out RelatedMROutput) {
	t.Helper()
	if out.Assignee == nil || out.Assignee.Username != "bob" {
		t.Errorf("Assignee = %+v, want bob", out.Assignee)
	}
	if len(out.Assignees) != 2 { // nil element skipped
		t.Errorf("len(Assignees) = %d, want 2 (nil skipped)", len(out.Assignees))
	}
	if len(out.Reviewers) != 1 || out.Reviewers[0].Username != "dave" {
		t.Errorf("Reviewers = %+v", out.Reviewers)
	}
	// Three users of one type, so each is held to its own name: asking only
	// that all three be present let a converter reading merged_by into
	// merge_user pass.
	for _, tt := range []struct {
		name string
		got  *toolutil.BasicUserOutput
		want string
	}{
		{"MergeUser", out.MergeUser, "merger"},
		{"MergedBy", out.MergedBy, "mergedby"},
		{"ClosedBy", out.ClosedBy, "closer"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got == nil || tt.got.Username != tt.want {
				t.Errorf("%s = %+v, want username %q", tt.name, tt.got, tt.want)
			}
		})
	}
	if out.Milestone == nil || out.Milestone.Title != "v1" {
		t.Errorf("Milestone = %+v, want v1", out.Milestone)
	}
	if len(out.Labels) != 2 {
		t.Errorf("Labels = %v, want 2", out.Labels)
	}
	if out.References == nil || out.References.Full != "g/p!2" {
		t.Errorf("References = %+v", out.References)
	}
	if out.TimeStats == nil || out.TimeStats.TimeEstimate != 3600 {
		t.Errorf("TimeStats = %+v", out.TimeStats)
	}
	if out.TaskCompletionStatus == nil || out.TaskCompletionStatus.Count != 4 {
		t.Errorf("TaskCompletionStatus = %+v", out.TaskCompletionStatus)
	}
}

// assertRelatedMRFlags asserts that every boolean flag on the converted MR is
// true, mirroring the all-true fixture used by TestBasicMRToOutput.
func assertRelatedMRFlags(t *testing.T, out RelatedMROutput) {
	t.Helper()
	for name, got := range map[string]bool{
		"Draft": out.Draft, "Imported": out.Imported, "Squash": out.Squash,
		"SquashOnMerge": out.SquashOnMerge, "DiscussionLocked": out.DiscussionLocked,
		"HasConflicts": out.HasConflicts, "BlockingDiscussionsResolved": out.BlockingDiscussionsResolved,
		"AllowCollaboration": out.AllowCollaboration, "AllowMaintainerToPush": out.AllowMaintainerToPush,
		"ShouldRemoveSourceBranch": out.ShouldRemoveSourceBranch, "ForceRemoveSourceBranch": out.ForceRemoveSourceBranch,
		"MergeWhenPipelineSucceeds": out.MergeWhenPipelineSucceeds,
	} {
		if !got {
			t.Errorf("flag %s = false, want true", name)
		}
	}
}

// assertRelatedMRTimestamps asserts that each timestamp field carries the
// instant the fixture gave that field, rather than merely being non-empty:
// each want is distinct, so a converter that reads a neighboring timestamp is
// named here instead of passing.
func assertRelatedMRTimestamps(t *testing.T, out RelatedMROutput, want map[string]time.Time) {
	t.Helper()
	for name, ts := range map[string]string{
		"CreatedAt": out.CreatedAt, "UpdatedAt": out.UpdatedAt, "MergedAt": out.MergedAt,
		"MergeAfter": out.MergeAfter, "PreparedAt": out.PreparedAt, "ClosedAt": out.ClosedAt,
	} {
		if expected := want[name].Format(time.RFC3339); ts != expected {
			t.Errorf("timestamp %s = %q, want %q", name, ts, expected)
		}
	}
}

// TestBasicMRToOutput_NilAuthor verifies basicMRToOutput leaves every optional
// nested object nil when the SDK MR has no author, users, milestone,
// references, time-stats, or task status.
func TestBasicMRToOutput_NilAuthor(t *testing.T) {
	mr := &gl.BasicMergeRequest{ID: 1, IID: 2}
	out := basicMRToOutput(mr, toolutil.MergeRequestExtra{})
	if out.ApprovalsBeforeMerge != nil {
		t.Errorf("ApprovalsBeforeMerge = %v, want nil when the response carried none", out.ApprovalsBeforeMerge)
	}
	if out.MergeStatus != "" || out.Reference != "" || out.WorkInProgress {
		t.Errorf("captured keys must stay empty when the response carried none")
	}
	if out.Author != nil {
		t.Errorf("Author = %+v, want nil for nil author", out.Author)
	}
	if out.Assignee != nil || out.Assignees != nil || out.Reviewers != nil {
		t.Errorf("user objects must be nil when absent")
	}
	if out.MergeUser != nil || out.MergedBy != nil || out.ClosedBy != nil {
		t.Errorf("merge/merged/closed users must be nil when absent")
	}
	if out.Milestone != nil || out.References != nil || out.TimeStats != nil {
		t.Errorf("milestone/references/time_stats must be nil when absent")
	}
	if out.TaskCompletionStatus != nil || out.Labels != nil {
		t.Errorf("task status/labels must be nil when absent")
	}
	if out.CreatedAt != "" || out.MergedAt != "" {
		t.Errorf("timestamps must be empty when absent")
	}
}

// ---------------------------------------------------------------------------
// Context cancellation tests for ALL 21 handlers
// ---------------------------------------------------------------------------.

// nopClient supports nop client assertions in issues tests.
func nopClient(t *testing.T) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
}

// TestGet_CancelledContext verifies Get when cancelled context.
func TestGet_CancelledContext(t *testing.T) {
	if _, err := Get(testutil.CancelledCtx(t), nopClient(t), GetInput{ProjectID: testProjectID, IssueIID: 10}); err == nil {
		t.Fatal("Get: expected error for canceled context")
	}
}

// TestList_CancelledContext verifies List when cancelled context.
func TestList_CancelledContext(t *testing.T) {
	if _, err := List(testutil.CancelledCtx(t), nopClient(t), ListInput{ProjectID: testProjectID}); err == nil {
		t.Fatal("List: expected error for canceled context")
	}
}

// TestUpdate_CancelledContext verifies Update when cancelled context.
func TestUpdate_CancelledContext(t *testing.T) {
	if _, err := Update(testutil.CancelledCtx(t), nopClient(t), UpdateInput{ProjectID: testProjectID, IssueIID: 10}); err == nil {
		t.Fatal("Update: expected error for canceled context")
	}
}

// TestGetByID_CancelledContext verifies GetByID when cancelled context.
func TestGetByID_CancelledContext(t *testing.T) {
	if _, err := GetByID(testutil.CancelledCtx(t), nopClient(t), GetByIDInput{IssueID: 10}); err == nil {
		t.Fatal("GetByID: expected error for canceled context")
	}
}

// TestReorder_CancelledContext verifies Reorder when cancelled context.
func TestReorder_CancelledContext(t *testing.T) {
	if _, err := Reorder(testutil.CancelledCtx(t), nopClient(t), ReorderInput{ProjectID: testProjectID, IssueIID: 10}); err == nil {
		t.Fatal("Reorder: expected error for canceled context")
	}
}

// TestMove_CancelledContext verifies Move when cancelled context.
func TestMove_CancelledContext(t *testing.T) {
	if _, err := Move(testutil.CancelledCtx(t), nopClient(t), MoveInput{ProjectID: testProjectID, IssueIID: 10, ToProjectID: 99}); err == nil {
		t.Fatal("Move: expected error for canceled context")
	}
}

// TestSubscribe_CancelledContext verifies Subscribe when cancelled context.
func TestSubscribe_CancelledContext(t *testing.T) {
	if _, err := Subscribe(testutil.CancelledCtx(t), nopClient(t), SubscribeInput{ProjectID: testProjectID, IssueIID: 10}); err == nil {
		t.Fatal("Subscribe: expected error for canceled context")
	}
}

// TestUnsubscribe_CancelledContext verifies Unsubscribe when cancelled context.
func TestUnsubscribe_CancelledContext(t *testing.T) {
	if _, err := Unsubscribe(testutil.CancelledCtx(t), nopClient(t), UnsubscribeInput{ProjectID: testProjectID, IssueIID: 10}); err == nil {
		t.Fatal("Unsubscribe: expected error for canceled context")
	}
}

// TestCreateTodo_CancelledContext verifies CreateTodo when cancelled context.
func TestCreateTodo_CancelledContext(t *testing.T) {
	if _, err := CreateTodo(testutil.CancelledCtx(t), nopClient(t), CreateTodoInput{ProjectID: testProjectID, IssueIID: 10}); err == nil {
		t.Fatal("CreateTodo: expected error for canceled context")
	}
}

// TestSetTimeEstimate_CancelledContext verifies SetTimeEstimate when cancelled context.
func TestSetTimeEstimate_CancelledContext(t *testing.T) {
	if _, err := SetTimeEstimate(testutil.CancelledCtx(t), nopClient(t), SetTimeEstimateInput{ProjectID: testProjectID, IssueIID: 10, Duration: "3h"}); err == nil {
		t.Fatal("SetTimeEstimate: expected error for canceled context")
	}
}

// TestResetTimeEstimate_CancelledContext verifies ResetTimeEstimate when cancelled context.
func TestResetTimeEstimate_CancelledContext(t *testing.T) {
	if _, err := ResetTimeEstimate(testutil.CancelledCtx(t), nopClient(t), GetInput{ProjectID: testProjectID, IssueIID: 10}); err == nil {
		t.Fatal("ResetTimeEstimate: expected error for canceled context")
	}
}

// TestAddSpentTime_CancelledContext verifies AddSpentTime when cancelled context.
func TestAddSpentTime_CancelledContext(t *testing.T) {
	if _, err := AddSpentTime(testutil.CancelledCtx(t), nopClient(t), AddSpentTimeInput{ProjectID: testProjectID, IssueIID: 10, Duration: "1h"}); err == nil {
		t.Fatal("AddSpentTime: expected error for canceled context")
	}
}

// TestResetSpentTime_CancelledContext verifies ResetSpentTime when cancelled context.
func TestResetSpentTime_CancelledContext(t *testing.T) {
	if _, err := ResetSpentTime(testutil.CancelledCtx(t), nopClient(t), GetInput{ProjectID: testProjectID, IssueIID: 10}); err == nil {
		t.Fatal("ResetSpentTime: expected error for canceled context")
	}
}

// TestGetTimeStats_CancelledContext verifies GetTimeStats when cancelled context.
func TestGetTimeStats_CancelledContext(t *testing.T) {
	if _, err := GetTimeStats(testutil.CancelledCtx(t), nopClient(t), GetInput{ProjectID: testProjectID, IssueIID: 10}); err == nil {
		t.Fatal("GetTimeStats: expected error for canceled context")
	}
}

// TestGetParticipants_CancelledContext verifies GetParticipants when cancelled context.
func TestGetParticipants_CancelledContext(t *testing.T) {
	if _, err := GetParticipants(testutil.CancelledCtx(t), nopClient(t), ParticipantsInput{ProjectID: testProjectID, IssueIID: 10}); err == nil {
		t.Fatal("GetParticipants: expected error for canceled context")
	}
}

// TestListMRsClosing_CancelledContext verifies ListMRsClosing when cancelled context.
func TestListMRsClosing_CancelledContext(t *testing.T) {
	if _, err := ListMRsClosing(testutil.CancelledCtx(t), nopClient(t), ListMRsClosingInput{ProjectID: testProjectID, IssueIID: 10}); err == nil {
		t.Fatal("ListMRsClosing: expected error for canceled context")
	}
}

// TestListMRsRelated_CancelledContext verifies ListMRsRelated when cancelled context.
func TestListMRsRelated_CancelledContext(t *testing.T) {
	if _, err := ListMRsRelated(testutil.CancelledCtx(t), nopClient(t), ListMRsRelatedInput{ProjectID: testProjectID, IssueIID: 10}); err == nil {
		t.Fatal("ListMRsRelated: expected error for canceled context")
	}
}

// ---------------------------------------------------------------------------
// Missing project_id validation tests
// ---------------------------------------------------------------------------.

// TestMove_MissingProjectID verifies Move when missing project ID.
func TestMove_MissingProjectID(t *testing.T) {
	client := nopClient(t)
	_, err := Move(context.Background(), client, MoveInput{IssueIID: 10, ToProjectID: 99})
	if err == nil {
		t.Fatal("Move: expected error for empty project_id")
	}
}

// TestSetTimeEstimate_MissingProject verifies SetTimeEstimate when missing project.
func TestSetTimeEstimate_MissingProject(t *testing.T) {
	_, err := SetTimeEstimate(context.Background(), nopClient(t), SetTimeEstimateInput{IssueIID: 10, Duration: "3h"})
	if err == nil {
		t.Fatal("SetTimeEstimate: expected error for empty project_id")
	}
}

// TestSetTimeEstimate_MissingDuration2 verifies SetTimeEstimate when missing duration 2.
func TestSetTimeEstimate_MissingDuration2(t *testing.T) {
	_, err := SetTimeEstimate(context.Background(), nopClient(t), SetTimeEstimateInput{ProjectID: testProjectID, IssueIID: 10})
	if err == nil {
		t.Fatal("SetTimeEstimate: expected error for empty duration")
	}
}

// TestResetTimeEstimate_MissingProject verifies ResetTimeEstimate when missing project.
func TestResetTimeEstimate_MissingProject(t *testing.T) {
	_, err := ResetTimeEstimate(context.Background(), nopClient(t), GetInput{IssueIID: 10})
	if err == nil {
		t.Fatal("ResetTimeEstimate: expected error for empty project_id")
	}
}

// TestAddSpentTime_MissingProject verifies AddSpentTime when missing project.
func TestAddSpentTime_MissingProject(t *testing.T) {
	_, err := AddSpentTime(context.Background(), nopClient(t), AddSpentTimeInput{IssueIID: 10, Duration: "1h"})
	if err == nil {
		t.Fatal("AddSpentTime: expected error for empty project_id")
	}
}

// TestAddSpentTime_MissingDuration2 verifies AddSpentTime when missing duration 2.
func TestAddSpentTime_MissingDuration2(t *testing.T) {
	_, err := AddSpentTime(context.Background(), nopClient(t), AddSpentTimeInput{ProjectID: testProjectID, IssueIID: 10})
	if err == nil {
		t.Fatal("AddSpentTime: expected error for empty duration")
	}
}

// TestResetSpentTime_MissingProject verifies ResetSpentTime when missing project.
func TestResetSpentTime_MissingProject(t *testing.T) {
	_, err := ResetSpentTime(context.Background(), nopClient(t), GetInput{IssueIID: 10})
	if err == nil {
		t.Fatal("ResetSpentTime: expected error for empty project_id")
	}
}

// TestGetParticipants_MissingProject2 verifies GetParticipants when missing project 2.
func TestGetParticipants_MissingProject2(t *testing.T) {
	_, err := GetParticipants(context.Background(), nopClient(t), ParticipantsInput{IssueIID: 10})
	if err == nil {
		t.Fatal("GetParticipants: expected error for empty project_id")
	}
}

// TestListMRsClosing_MissingProject2 verifies ListMRsClosing when missing project 2.
func TestListMRsClosing_MissingProject2(t *testing.T) {
	_, err := ListMRsClosing(context.Background(), nopClient(t), ListMRsClosingInput{IssueIID: 10})
	if err == nil {
		t.Fatal("ListMRsClosing: expected error for empty project_id")
	}
}

// TestListMRsRelated_MissingProject2 verifies ListMRsRelated when missing project 2.
func TestListMRsRelated_MissingProject2(t *testing.T) {
	_, err := ListMRsRelated(context.Background(), nopClient(t), ListMRsRelatedInput{IssueIID: 10})
	if err == nil {
		t.Fatal("ListMRsRelated: expected error for empty project_id")
	}
}

// TestCreate_MissingProject verifies Create when missing project.
func TestCreate_MissingProject(t *testing.T) {
	_, err := Create(context.Background(), nopClient(t), CreateInput{Title: "t"})
	if err == nil {
		t.Fatal("Create: expected error for empty project_id")
	}
}

// TestGet_MissingProject verifies Get when missing project.
func TestGet_MissingProject(t *testing.T) {
	_, err := Get(context.Background(), nopClient(t), GetInput{IssueIID: 10})
	if err == nil {
		t.Fatal("Get: expected error for empty project_id")
	}
}

// TestList_MissingProject verifies List when missing project.
func TestList_MissingProject(t *testing.T) {
	_, err := List(context.Background(), nopClient(t), ListInput{})
	if err == nil {
		t.Fatal("List: expected error for empty project_id")
	}
}

// TestUpdate_MissingProject verifies Update when missing project.
func TestUpdate_MissingProject(t *testing.T) {
	_, err := Update(context.Background(), nopClient(t), UpdateInput{IssueIID: 10})
	if err == nil {
		t.Fatal("Update: expected error for empty project_id")
	}
}

// TestDelete_MissingProject verifies Delete when missing project.
func TestDelete_MissingProject(t *testing.T) {
	err := Delete(context.Background(), nopClient(t), DeleteInput{IssueIID: 10})
	if err == nil {
		t.Fatal("Delete: expected error for empty project_id")
	}
}

// TestListGroup_MissingGroupID verifies ListGroup when missing group ID.
func TestListGroup_MissingGroupID(t *testing.T) {
	_, err := ListGroup(context.Background(), nopClient(t), ListGroupInput{})
	if err == nil {
		t.Fatal("ListGroup: expected error for empty group_id")
	}
}

// TestGetByID_MissingIssueID verifies GetByID when missing issue ID.
func TestGetByID_MissingIssueID(t *testing.T) {
	_, err := GetByID(context.Background(), nopClient(t), GetByIDInput{})
	if err == nil {
		t.Fatal("GetByID: expected error for zero issue_id")
	}
}

// TestReorder_MissingProject verifies Reorder when missing project.
func TestReorder_MissingProject(t *testing.T) {
	_, err := Reorder(context.Background(), nopClient(t), ReorderInput{IssueIID: 10})
	if err == nil {
		t.Fatal("Reorder: expected error for empty project_id")
	}
}

// TestSubscribe_MissingProject verifies Subscribe when missing project.
func TestSubscribe_MissingProject(t *testing.T) {
	_, err := Subscribe(context.Background(), nopClient(t), SubscribeInput{IssueIID: 10})
	if err == nil {
		t.Fatal("Subscribe: expected error for empty project_id")
	}
}

// TestUnsubscribe_MissingProject verifies Unsubscribe when missing project.
func TestUnsubscribe_MissingProject(t *testing.T) {
	_, err := Unsubscribe(context.Background(), nopClient(t), UnsubscribeInput{IssueIID: 10})
	if err == nil {
		t.Fatal("Unsubscribe: expected error for empty project_id")
	}
}

// TestCreateTodo_MissingProject verifies CreateTodo when missing project.
func TestCreateTodo_MissingProject(t *testing.T) {
	_, err := CreateTodo(context.Background(), nopClient(t), CreateTodoInput{IssueIID: 10})
	if err == nil {
		t.Fatal("CreateTodo: expected error for empty project_id")
	}
}

// TestMove_MissingToProjectCov verifies Move when missing to project cov.
func TestMove_MissingToProjectCov(t *testing.T) {
	_, err := Move(context.Background(), nopClient(t), MoveInput{ProjectID: testProjectID, IssueIID: 10})
	if err == nil {
		t.Fatal("Move: expected error for zero to_project_id")
	}
}

// ---------------------------------------------------------------------------
// Success paths for all handlers via mock API
// ---------------------------------------------------------------------------.

const (
	// issueJSONCov identifies the issue JSON cov constant used by this package.
	issueJSONCov = `{"id":1,"iid":10,"title":"Test Issue","state":"opened","labels":["bug"],"author":{"username":"alice"},"web_url":"https://gitlab.example.com/issue/10","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z","project_id":42}`
	// issueListJSONCov identifies the issue list JSON cov constant used by this package.
	issueListJSONCov = `[` + issueJSONCov + `]`
	// timeStatsJSONCov identifies the time stats JSON cov constant used by this package.
	timeStatsJSONCov = `{"human_time_estimate":"3h","human_total_time_spent":"1h","time_estimate":10800,"total_time_spent":3600}`
	// participantJSONCov identifies the participant JSON cov constant used by this package.
	participantJSONCov = `[{"id":1,"username":"alice","name":"Alice","web_url":"https://example.com/alice"}]`
	// todoJSONCov identifies the todo JSON cov constant used by this package.
	todoJSONCov = `{"id":1,"action_name":"marked","target_type":"Issue","target":{"title":"Test","web_url":"https://example.com"},"state":"pending","created_at":"2026-01-01T00:00:00Z"}`
	// closingMRJSONCov identifies the closing mrjson cov constant used by this package.
	closingMRJSONCov = `[{"id":1,"iid":5,"title":"Fix","state":"merged","source_branch":"fix","target_branch":"main","author":{"username":"bob"},"web_url":"https://example.com/mr/5"}]`
)

// issueMockResp holds a canned response for a mock issue endpoint.
type issueMockResp struct {
	status int
	body   string
	pgHdr  *testutil.PaginationHeaders
}

// issueMockHandler serves the shared coverage routes for issue handler tests.
func issueMockHandler(w http.ResponseWriter, r *http.Request) {
	pgDefault := &testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"}
	issue10 := "/api/v4/projects/42/issues/10"

	routes := map[string]issueMockResp{
		"POST /api/v4/projects/42/issues":            {http.StatusCreated, issueJSONCov, nil},
		"GET " + issue10:                             {http.StatusOK, issueJSONCov, nil},
		"PUT " + issue10:                             {http.StatusOK, issueJSONCov, nil},
		"DELETE " + issue10:                          {http.StatusNoContent, "", nil},
		"GET /api/v4/projects/42/issues":             {http.StatusOK, issueListJSONCov, pgDefault},
		"GET /api/v4/groups/99/issues":               {http.StatusOK, issueListJSONCov, pgDefault},
		"GET /api/v4/issues":                         {http.StatusOK, issueListJSONCov, pgDefault},
		"GET /api/v4/issues/10":                      {http.StatusOK, issueJSONCov, nil},
		"PUT " + issue10 + "/reorder":                {http.StatusOK, issueJSONCov, nil},
		"POST " + issue10 + "/move":                  {http.StatusOK, issueJSONCov, nil},
		"POST " + issue10 + "/subscribe":             {http.StatusOK, issueJSONCov, nil},
		"POST " + issue10 + "/unsubscribe":           {http.StatusOK, issueJSONCov, nil},
		"POST " + issue10 + "/todo":                  {http.StatusCreated, todoJSONCov, nil},
		"POST " + issue10 + "/time_estimate":         {http.StatusOK, timeStatsJSONCov, nil},
		"POST " + issue10 + "/reset_time_estimate":   {http.StatusOK, timeStatsJSONCov, nil},
		"POST " + issue10 + "/add_spent_time":        {http.StatusCreated, timeStatsJSONCov, nil},
		"POST " + issue10 + "/reset_spent_time":      {http.StatusOK, timeStatsJSONCov, nil},
		"GET " + issue10 + "/time_stats":             {http.StatusOK, timeStatsJSONCov, nil},
		"GET " + issue10 + "/participants":           {http.StatusOK, participantJSONCov, nil},
		"GET " + issue10 + "/closed_by":              {http.StatusOK, closingMRJSONCov, pgDefault},
		"GET " + issue10 + "/related_merge_requests": {http.StatusOK, closingMRJSONCov, pgDefault},
		"POST " + issue10 + "/clone":                 {http.StatusCreated, issueJSONCov, nil},
		"GET " + issue10 + "/user_agent_detail":      {http.StatusOK, `{"user_agent":"curl/8","ip_address":"127.0.0.1","akismet_submitted":false}`, nil},
		"GET " + issue10 + "/metric_images":          {http.StatusOK, `[` + metricImageJSON + `]`, nil},
		"POST " + issue10 + "/metric_images":         {http.StatusCreated, metricImageJSON, nil},
		"PUT " + issue10 + "/metric_images/23":       {http.StatusOK, metricImageJSON, nil},
		"DELETE " + issue10 + "/metric_images/23":    {http.StatusNoContent, "", nil},
	}

	key := r.Method + " " + r.URL.Path
	resp, ok := routes[key]
	if !ok {
		http.NotFound(w, r)
		return
	}

	if resp.pgHdr != nil {
		testutil.RespondJSONWithPagination(w, resp.status, resp.body, *resp.pgHdr)
	} else if resp.body != "" {
		testutil.RespondJSON(w, resp.status, resp.body)
	} else {
		w.WriteHeader(resp.status)
	}
}

// TestCreate_SuccessCov verifies Create when success cov.
func TestCreate_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	conf := true
	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID, Title: "Test Issue",
		Description: "desc", Labels: []string{"bug"},
		AssigneeIDs: []int64{1}, MilestoneID: 5,
		DueDate: testDueDateCov, Confidential: &conf,
		IssueType: "issue", Weight: new(int64(3)), EpicID: 10,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if out.IID != 10 {
		t.Errorf("Create IID = %d, want 10", out.IID)
	}
}

// TestCreate_ParamsClientGoDoesNotModel_AreSent verifies that the labels to
// add and to leave off and the discussion lock reach the body, a false lock
// included, and that an input naming none sends none.
func TestCreate_ParamsClientGoDoesNotModel_AreSent(t *testing.T) {
	cases := []struct {
		name  string
		input CreateInput
		want  map[string]string
	}{
		{
			name:  "all",
			input: CreateInput{Labels: []string{"bug"}, AddLabels: []string{"triage", "ux"}, RemoveLabels: []string{"stale"}, DiscussionLocked: new(true)},
			want:  map[string]string{"labels": `"bug"`, "add_labels": `"triage,ux"`, "remove_labels": `"stale"`, "discussion_locked": "true"},
		},
		{name: "false lock", input: CreateInput{DiscussionLocked: new(false)}, want: map[string]string{"discussion_locked": "false"}},
		{name: "none", want: map[string]string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, recorder := testutil.RecordWrites(t, `{}`, issueJSONNoTasks)
			tc.input.ProjectID, tc.input.Title = testProjectID, "Test"

			if _, err := Create(t.Context(), client, tc.input); err != nil {
				t.Fatalf("Create() error = %v", err)
			}
			for _, param := range []string{"labels", "add_labels", "remove_labels", "discussion_locked"} {
				got, sent := recorder.Member(param)
				if want, given := tc.want[param]; sent != given || got != want {
					t.Errorf("%s = %s (sent %v), want %s (sent %v)", param, got, sent, want, given)
				}
			}
		})
	}
}

// TestCreate_WithCreatedAt verifies Create when with created at.
func TestCreate_WithCreatedAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID, Title: "Test", CreatedAt: testCreatedAtCov,
	})
	if err != nil {
		t.Fatalf("Create with created_at: %v", err)
	}
	if out.IID != 10 {
		t.Errorf("IID = %d, want 10", out.IID)
	}
}

// TestCreate_InvalidCreatedAt verifies Create when invalid created at.
func TestCreate_InvalidCreatedAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID, Title: "Test", CreatedAt: "not-a-time",
	})
	if err == nil {
		t.Fatal("Create: expected error for invalid created_at, got nil")
	}
}

// TestCreate_WithMRResolve verifies Create when with MR resolve.
func TestCreate_WithMRResolve(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID, Title: "Test",
		MergeRequestToResolveDiscussionsOf: 99,
		DiscussionToResolve:                "abc123",
	})
	if err != nil {
		t.Fatalf("Create with MR resolve: %v", err)
	}
	if out.IID != 10 {
		t.Errorf("IID = %d, want 10", out.IID)
	}
}

// TestGet_SuccessCov verifies Get when success cov.
func TestGet_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if out.Title != "Test Issue" {
		t.Errorf("Get Title = %q, want Test Issue", out.Title)
	}
}

// TestList_SuccessCov verifies List when success cov.
func TestList_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(out.Issues) != 1 {
		t.Errorf("List len = %d, want 1", len(out.Issues))
	}
}

// TestUpdate_SuccessCov verifies Update when success cov.
func TestUpdate_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := Update(context.Background(), client, UpdateInput{ProjectID: testProjectID, IssueIID: 10, Title: "Updated"})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if out.IID != 10 {
		t.Errorf("Update IID = %d, want 10", out.IID)
	}
}

// TestUpdate_InvalidDueDateCov verifies Update when invalid due date cov.
func TestUpdate_InvalidDueDateCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	_, err := Update(context.Background(), client, UpdateInput{ProjectID: testProjectID, IssueIID: 10, DueDate: new("bad")})
	if err == nil {
		t.Fatal("Update: expected error for invalid due_date")
	}
}

// TestDelete_SuccessCov verifies Delete when success cov.
func TestDelete_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	err := Delete(context.Background(), client, DeleteInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
}

// TestListGroup_SuccessCov verifies ListGroup when success cov.
func TestListGroup_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := ListGroup(context.Background(), client, ListGroupInput{GroupID: "99"})
	if err != nil {
		t.Fatalf("ListGroup: %v", err)
	}
	if len(out.Issues) != 1 {
		t.Errorf("ListGroup len = %d, want 1", len(out.Issues))
	}
}

// TestListAll_SuccessCov verifies ListAll when success cov.
func TestListAll_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := ListAll(context.Background(), client, ListAllInput{})
	if err != nil {
		t.Fatalf("ListAll: %v", err)
	}
	if len(out.Issues) != 1 {
		t.Errorf("ListAll len = %d, want 1", len(out.Issues))
	}
}

// TestGetByID_SuccessCov verifies GetByID when success cov.
func TestGetByID_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := GetByID(context.Background(), client, GetByIDInput{IssueID: 10})
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if out.IID != 10 {
		t.Errorf("GetByID IID = %d, want 10", out.IID)
	}
}

// TestReorder_SuccessCov verifies Reorder when success cov.
func TestReorder_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	afterID := int64(5)
	out, err := Reorder(context.Background(), client, ReorderInput{ProjectID: testProjectID, IssueIID: 10, MoveAfterID: &afterID})
	if err != nil {
		t.Fatalf("Reorder: %v", err)
	}
	if out.IID != 10 {
		t.Errorf("Reorder IID = %d, want 10", out.IID)
	}
}

// TestMove_SuccessCov verifies Move when success cov.
func TestMove_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := Move(context.Background(), client, MoveInput{ProjectID: testProjectID, IssueIID: 10, ToProjectID: 99})
	if err != nil {
		t.Fatalf("Move: %v", err)
	}
	if out.IID != 10 {
		t.Errorf("Move IID = %d, want 10", out.IID)
	}
}

// TestSubscribe_SuccessCov verifies Subscribe when success cov.
func TestSubscribe_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := Subscribe(context.Background(), client, SubscribeInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if out.IID != 10 {
		t.Errorf("Subscribe IID = %d, want 10", out.IID)
	}
}

// TestUnsubscribe_SuccessCov verifies Unsubscribe when success cov.
func TestUnsubscribe_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := Unsubscribe(context.Background(), client, UnsubscribeInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("Unsubscribe: %v", err)
	}
	if out.IID != 10 {
		t.Errorf("Unsubscribe IID = %d, want 10", out.IID)
	}
}

// TestCreateTodo_SuccessCov verifies CreateTodo when success cov.
func TestCreateTodo_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("CreateTodo: %v", err)
	}
	if out.ID != 1 {
		t.Errorf("CreateTodo ID = %d, want 1", out.ID)
	}
	if out.TargetTitle != "Test" {
		t.Errorf("CreateTodo TargetTitle = %q, want Test", out.TargetTitle)
	}
}

// TestSetTimeEstimate_SuccessCov verifies SetTimeEstimate when success cov.
func TestSetTimeEstimate_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := SetTimeEstimate(context.Background(), client, SetTimeEstimateInput{ProjectID: testProjectID, IssueIID: 10, Duration: "3h"})
	if err != nil {
		t.Fatalf("SetTimeEstimate: %v", err)
	}
	if out.TimeEstimate != 10800 {
		t.Errorf("SetTimeEstimate TimeEstimate = %d, want 10800", out.TimeEstimate)
	}
}

// TestResetTimeEstimate_SuccessCov verifies ResetTimeEstimate when success cov.
func TestResetTimeEstimate_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := ResetTimeEstimate(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("ResetTimeEstimate: %v", err)
	}
	if out.TimeEstimate != 10800 {
		t.Errorf("ResetTimeEstimate TimeEstimate = %d, want 10800", out.TimeEstimate)
	}
}

// TestAddSpentTime_SuccessCov verifies AddSpentTime when success cov.
func TestAddSpentTime_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := AddSpentTime(context.Background(), client, AddSpentTimeInput{ProjectID: testProjectID, IssueIID: 10, Duration: "1h"})
	if err != nil {
		t.Fatalf("AddSpentTime: %v", err)
	}
	if out.TotalTimeSpent != 3600 {
		t.Errorf("AddSpentTime TotalTimeSpent = %d, want 3600", out.TotalTimeSpent)
	}
}

// TestAddSpentTime_WithSummaryCov verifies AddSpentTime returns the time stats
// GitLab answered with when a summary is supplied. What the summary does to the
// request is the subject of
// TestAddSpentTime_Summary_ReachesTheRequestBody: this mock discards the body.
func TestAddSpentTime_WithSummaryCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := AddSpentTime(context.Background(), client, AddSpentTimeInput{ProjectID: testProjectID, IssueIID: 10, Duration: "1h", Summary: "debugging"})
	if err != nil {
		t.Fatalf("AddSpentTime with summary: %v", err)
	}
	if out.TotalTimeSpent != 3600 {
		t.Errorf("TotalTimeSpent = %d, want 3600", out.TotalTimeSpent)
	}
}

// TestResetSpentTime_SuccessCov verifies ResetSpentTime when success cov.
func TestResetSpentTime_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := ResetSpentTime(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("ResetSpentTime: %v", err)
	}
	if out.TimeEstimate != 10800 {
		t.Errorf("ResetSpentTime TimeEstimate = %d, want 10800", out.TimeEstimate)
	}
}

// TestGetTimeStats_SuccessCov verifies GetTimeStats when success cov.
func TestGetTimeStats_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := GetTimeStats(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("GetTimeStats: %v", err)
	}
	if out.HumanTimeEstimate != "3h" {
		t.Errorf("GetTimeStats HumanTimeEstimate = %q, want 3h", out.HumanTimeEstimate)
	}
}

// TestGetParticipants_SuccessCov verifies GetParticipants when success cov.
func TestGetParticipants_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := GetParticipants(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("GetParticipants: %v", err)
	}
	if len(out.Participants) != 1 {
		t.Fatalf("GetParticipants len = %d, want 1", len(out.Participants))
	}
	if out.Participants[0].Username != "alice" {
		t.Errorf("Participant username = %q, want alice", out.Participants[0].Username)
	}
}

// TestListMRsClosing_SuccessCov verifies ListMRsClosing when success cov.
func TestListMRsClosing_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := ListMRsClosing(context.Background(), client, ListMRsClosingInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("ListMRsClosing: %v", err)
	}
	if len(out.MergeRequests) != 1 {
		t.Fatalf("ListMRsClosing len = %d, want 1", len(out.MergeRequests))
	}
	if a := out.MergeRequests[0].Author; a == nil || a.Username != "bob" {
		t.Errorf("MR author = %+v, want bob", out.MergeRequests[0].Author)
	}
}

// TestListMRsRelated_SuccessCov verifies ListMRsRelated when success cov.
func TestListMRsRelated_SuccessCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := ListMRsRelated(context.Background(), client, ListMRsRelatedInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("ListMRsRelated: %v", err)
	}
	if len(out.MergeRequests) != 1 {
		t.Fatalf("ListMRsRelated len = %d, want 1", len(out.MergeRequests))
	}
}

// ---------------------------------------------------------------------------
// List with all filter fields (to cover filter branches)
// ---------------------------------------------------------------------------.

// TestListAll_FilterFieldsCov verifies ListAll when filter fields cov.
func TestListAll_FilterFieldsCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	conf := true
	out, err := ListAll(context.Background(), client, ListAllInput{
		State: "opened", Labels: []string{"bug", "feat"}, Milestone: "v1",
		Scope: "assigned_to_me", Search: "test",
		AssigneeUsername: "alice", AuthorUsername: "bob",
		OrderBy: "created_at", Sort: "desc",
		CreatedAfter: testCreatedAfterCov, CreatedBefore: testCreatedBeforeCov,
		UpdatedAfter: testCreatedAfterCov, UpdatedBefore: testCreatedBeforeCov,
		Confidential: &conf,
	})
	if err != nil {
		t.Fatalf("ListAll with filters: %v", err)
	}
	if len(out.Issues) != 1 {
		t.Errorf("ListAll with filters len = %d, want 1", len(out.Issues))
	}
}

// TestListAll_WithPagination verifies ListAll when with pagination.
func TestListAll_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := ListAll(context.Background(), client, ListAllInput{
		Page: 1, PerPage: 10,
	})
	if err != nil {
		t.Fatalf("ListAll with pagination: %v", err)
	}
	if len(out.Issues) != 1 {
		t.Errorf("ListAll with pagination len = %d, want 1", len(out.Issues))
	}
}

// TestListGroup_AllFilterFieldsCov verifies ListGroup when all filter fields cov.
func TestListGroup_AllFilterFieldsCov(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := ListGroup(context.Background(), client, ListGroupInput{
		GroupID: "99", State: "opened", Labels: []string{"bug"},
		Milestone: "v1", Search: "test", Scope: "all",
		AuthorUsername: "bob",
		CreatedAfter:   testCreatedAfterCov, CreatedBefore: testCreatedBeforeCov,
		UpdatedAfter: testCreatedAfterCov, UpdatedBefore: testCreatedBeforeCov,
	})
	if err != nil {
		t.Fatalf("ListGroup with filters: %v", err)
	}
	if len(out.Issues) != 1 {
		t.Errorf("ListGroup with filters len = %d, want 1", len(out.Issues))
	}
}

// TestListGroup_WithPagination verifies ListGroup when with pagination.
func TestListGroup_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := ListGroup(context.Background(), client, ListGroupInput{
		GroupID: "99",
		Page:    1, PerPage: 10,
	})
	if err != nil {
		t.Fatalf("ListGroup with pagination: %v", err)
	}
	if len(out.Issues) != 1 {
		t.Errorf("ListGroup with pagination len = %d, want 1", len(out.Issues))
	}
}

// TestListMRsClosing_WithPagination verifies ListMRsClosing when with pagination.
func TestListMRsClosing_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := ListMRsClosing(context.Background(), client, ListMRsClosingInput{
		ProjectID: testProjectID, IssueIID: 10,
		Page: 1, PerPage: 10,
	})
	if err != nil {
		t.Fatalf("ListMRsClosing with pagination: %v", err)
	}
	if len(out.MergeRequests) != 1 {
		t.Errorf("len = %d, want 1", len(out.MergeRequests))
	}
}

// TestListMRsRelated_WithPagination verifies ListMRsRelated when with pagination.
func TestListMRsRelated_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(issueMockHandler))
	out, err := ListMRsRelated(context.Background(), client, ListMRsRelatedInput{
		ProjectID: testProjectID, IssueIID: 10,
		Page: 1, PerPage: 10,
	})
	if err != nil {
		t.Fatalf("ListMRsRelated with pagination: %v", err)
	}
	if len(out.MergeRequests) != 1 {
		t.Errorf("len = %d, want 1", len(out.MergeRequests))
	}
}

// TestListMRsClosing_SendsNoOrdering verifies that no order_by or sort reaches
// the GitLab query string, since the closed_by route declares neither
// (issue 1670).
func TestListMRsClosing_SendsNoOrdering(t *testing.T) {
	var gotQuery string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssue10+"/closed_by" {
			gotQuery = r.URL.RawQuery
			testutil.RespondJSON(w, http.StatusOK, closingMRsResponse)
			return
		}
		http.NotFound(w, r)
	}))
	_, err := ListMRsClosing(context.Background(), client, ListMRsClosingInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err != nil {
		t.Fatalf("ListMRsClosing: %v", err)
	}
	for _, unwanted := range []string{"order_by=", "sort="} {
		t.Run(unwanted, func(t *testing.T) {
			if strings.Contains(gotQuery, unwanted) {
				t.Errorf("query %q carries %q, want it absent", gotQuery, unwanted)
			}
		})
	}
}

// TestListMRsRelated_SendsNoOrdering verifies that no order_by or sort reaches
// the related-MR list query, since the route declares neither (issue 1670).
func TestListMRsRelated_SendsNoOrdering(t *testing.T) {
	var gotQuery string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssue10+"/related_merge_requests" {
			gotQuery = r.URL.RawQuery
			testutil.RespondJSON(w, http.StatusOK, relatedMRsResponse)
			return
		}
		http.NotFound(w, r)
	}))
	_, err := ListMRsRelated(context.Background(), client, ListMRsRelatedInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err != nil {
		t.Fatalf("ListMRsRelated: %v", err)
	}
	for _, unwanted := range []string{"order_by=", "sort="} {
		t.Run(unwanted, func(t *testing.T) {
			if strings.Contains(gotQuery, unwanted) {
				t.Errorf("query %q carries %q, want it absent", gotQuery, unwanted)
			}
		})
	}
}

// TestMRListOptionsApplyTo_EmptyKeepsZero verifies that applyTo leaves the
// ordering and keyset fields untouched for an empty input.
func TestMRListOptionsApplyTo_EmptyKeepsZero(t *testing.T) {
	var opts gl.ListOptions
	mrListOptions{}.applyTo(&opts)
	if opts.OrderBy != "" || opts.Sort != "" || opts.Pagination != "" || opts.PageToken != "" {
		t.Errorf("applyTo(zero) mutated opts = %+v", opts)
	}
}

// ---------------------------------------------------------------------------
// Confidential workflow edge cases
// ---------------------------------------------------------------------------.

// TestCreate_ConfidentialTrue verifies that Create passes the confidential=true
// flag to the API and the output reflects it.
func TestCreate_ConfidentialTrue(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssues {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("failed to decode body: %v", err)
				http.Error(w, "failed to decode body", http.StatusInternalServerError)
				return
			}
			if v, ok := body["confidential"].(bool); !ok || !v {
				t.Errorf("confidential = %v, want true", body["confidential"])
			}
			testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"iid":10,"title":"Secret","description":"","state":"opened","labels":[],"assignees":[],"author":{"username":"alice"},"web_url":"https://gitlab.example.com/project/issues/10","created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-15T10:00:00Z","confidential":true}`)
			return
		}
		http.NotFound(w, r)
	}))

	confidential := true
	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:    testProjectID,
		Title:        "Secret",
		Confidential: &confidential,
	})
	if err != nil {
		t.Fatalf(fmtCreateErr, err)
	}
	if !out.Confidential {
		t.Error(msgConfidentialWant)
	}
}

// TestCreate_ConfidentialFalse verifies that Create passes confidential=false
// explicitly when the caller sets it to false.
func TestCreate_ConfidentialFalse(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssues {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("failed to decode body: %v", err)
				http.Error(w, "failed to decode body", http.StatusInternalServerError)
				return
			}
			if v, ok := body["confidential"].(bool); !ok || v {
				t.Errorf("confidential = %v, want false", body["confidential"])
			}
			testutil.RespondJSON(w, http.StatusCreated, issueJSONMinimal)
			return
		}
		http.NotFound(w, r)
	}))

	confidential := false
	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:    testProjectID,
		Title:        testIssueTitle,
		Confidential: &confidential,
	})
	if err != nil {
		t.Fatalf(fmtCreateErr, err)
	}
	if out.Confidential {
		t.Error("out.Confidential = true, want false")
	}
}

// TestUpdate_ConfidentialToggle verifies that Update can toggle the
// confidential flag from true to false.
func TestUpdate_ConfidentialToggle(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathIssue10 {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("failed to decode body: %v", err)
				http.Error(w, "failed to decode body", http.StatusInternalServerError)
				return
			}
			if v, ok := body["confidential"].(bool); !ok || v {
				t.Errorf("confidential = %v, want false", body["confidential"])
			}
			testutil.RespondJSON(w, http.StatusOK, issueJSONMinimal)
			return
		}
		http.NotFound(w, r)
	}))

	confidential := false
	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID:    testProjectID,
		IssueIID:     10,
		Confidential: &confidential,
	})
	if err != nil {
		t.Fatalf(fmtIssueUpdateErr, err)
	}
	if out.Confidential {
		t.Error("out.Confidential = true, want false")
	}
}

// TestList_ConfidentialFilter verifies that List passes the confidential
// filter query parameter to the API.
func TestList_ConfidentialFilter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssues {
			testutil.AssertQueryParam(t, r, "confidential", "true")
			testutil.RespondJSON(w, http.StatusOK, "["+issueJSONEnriched+"]")
			return
		}
		http.NotFound(w, r)
	}))

	confidential := true
	out, err := List(context.Background(), client, ListInput{
		ProjectID:    testProjectID,
		Confidential: &confidential,
	})
	if err != nil {
		t.Fatalf(fmtIssueListErr, err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf(fmtIssueCountWant1, len(out.Issues))
	}
	if !out.Issues[0].Confidential {
		t.Error(msgConfidentialWant)
	}
}

// TestCreate_AssigneeIDSingular verifies that assignee_id (singular) is sent
// in the HTTP request body when creating an issue.
func TestCreate_AssigneeIDSingular(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssues {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("failed to decode request body: %v", err)
				http.Error(w, "failed to decode request body", http.StatusInternalServerError)
				return
			}
			if _, ok := body["assignee_id"]; !ok {
				t.Errorf("request body missing assignee_id field: %v", body)
			}
			if v, _ := body["assignee_id"].(float64); int64(v) != 28 {
				t.Errorf("assignee_id = %v, want 28", body["assignee_id"])
			}
			testutil.RespondJSON(w, http.StatusCreated, issueJSONMinimal)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{
		ProjectID:  "42",
		Title:      "Issue with single assignee",
		AssigneeID: 28,
	})
	if err != nil {
		t.Fatalf(fmtCreateErr, err)
	}
	if out.IID != 10 {
		t.Errorf(fmtIIDWant10, out.IID)
	}
}

// TestUpdate_AssigneeIDSingular verifies that assignee_id (singular) is sent
// in the HTTP request body when updating an issue.
func TestUpdate_AssigneeIDSingular(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathIssue10 {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("failed to decode request body: %v", err)
				http.Error(w, "failed to decode request body", http.StatusInternalServerError)
				return
			}
			if _, ok := body["assignee_id"]; !ok {
				t.Errorf("request body missing assignee_id field: %v", body)
			}
			if v, _ := body["assignee_id"].(float64); int64(v) != 28 {
				t.Errorf("assignee_id = %v, want 28", body["assignee_id"])
			}
			testutil.RespondJSON(w, http.StatusOK, issueJSONMinimal)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID:  "42",
		IssueIID:   10,
		AssigneeID: new(int64(28)),
	})
	if err != nil {
		t.Fatalf(fmtIssueUpdateErr, err)
	}
	if out.IID != 10 {
		t.Errorf(fmtIIDWant10, out.IID)
	}
}

// TestList_AllFilterFields verifies that List forwards Milestone, Scope,
// AssigneeUsername, AuthorUsername, OrderBy and Sort to the API.
func TestList_AllFilterFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("milestone") != "v1.0" {
			t.Errorf("milestone = %q, want v1.0", q.Get("milestone"))
		}
		if q.Get("scope") != "created_by_me" {
			t.Errorf("scope = %q, want created_by_me", q.Get("scope"))
		}
		if q.Get("assignee_username") != "alice" {
			t.Errorf("assignee_username = %q, want alice", q.Get("assignee_username"))
		}
		if q.Get("author_username") != "bob" {
			t.Errorf("author_username = %q, want bob", q.Get("author_username"))
		}
		if q.Get("order_by") != "updated_at" {
			t.Errorf("order_by = %q, want updated_at", q.Get("order_by"))
		}
		if q.Get("sort") != "desc" {
			t.Errorf("sort = %q, want desc", q.Get("sort"))
		}
		testutil.RespondJSON(w, http.StatusOK, `[`+issueJSONMinimal+`]`)
	}))
	out, err := List(context.Background(), client, ListInput{
		ProjectID:        testProjectID,
		Milestone:        "v1.0",
		Scope:            "created_by_me",
		AssigneeUsername: "alice",
		AuthorUsername:   "bob",
		OrderBy:          "updated_at",
		Sort:             "desc",
	})
	if err != nil {
		t.Fatalf(fmtIssueListErr, err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf(fmtIssueCountWant1, len(out.Issues))
	}
}

// TestMove_NotFound verifies the 404 hint path in Move.
func TestMove_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	_, err := Move(context.Background(), client, MoveInput{
		ProjectID: testProjectID, IssueIID: 10, ToProjectID: 999,
	})
	if err == nil {
		t.Fatal("expected error for 404, got nil")
	}
	if !strings.Contains(err.Error(), "target project") {
		t.Errorf("error = %q, want hint about target project", err.Error())
	}
}

// TestMove_BadRequest verifies that Move surfaces a 400 from GitLab as an
// error. Which remedy that error carries is held by
// TestStatusHints_EachStatusPicksItsOwnRemedy; this test used to claim the
// hint path while asserting only that an error came back.
func TestMove_BadRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"bad request"}`)
	}))
	_, err := Move(context.Background(), client, MoveInput{
		ProjectID: testProjectID, IssueIID: 10, ToProjectID: 2,
	})
	if err == nil {
		t.Fatal("expected error for 400, got nil")
	}
}

// TestMove_GenericError verifies the generic error path in Move.
func TestMove_GenericError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Move(context.Background(), client, MoveInput{
		ProjectID: testProjectID, IssueIID: 10, ToProjectID: 2,
	})
	if err == nil {
		t.Fatal("expected error for 403, got nil")
	}
}

// TestSubscribe_EOF verifies the EOF fallback in Subscribe (304 Not Modified).
func TestSubscribe_EOF(t *testing.T) {
	handler := http.NewServeMux()
	handler.HandleFunc("POST /api/v4/projects/42/issues/10/subscribe", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotModified)
	})
	handler.HandleFunc("GET /api/v4/projects/42/issues/10", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, issueJSONMinimal)
	})
	client := testutil.NewTestClient(t, handler)
	out, err := Subscribe(context.Background(), client, SubscribeInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.IID != 10 {
		t.Errorf("IID = %d, want 10", out.IID)
	}
}

// TestSubscribe_APIError verifies the generic error path in Subscribe.
func TestSubscribe_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Subscribe(context.Background(), client, SubscribeInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err == nil {
		t.Fatal("expected error for 403, got nil")
	}
}

// TestUnsubscribe_EOF verifies the EOF fallback in Unsubscribe.
func TestUnsubscribe_EOF(t *testing.T) {
	handler := http.NewServeMux()
	handler.HandleFunc("POST /api/v4/projects/42/issues/10/unsubscribe", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotModified)
	})
	handler.HandleFunc("GET /api/v4/projects/42/issues/10", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, issueJSONMinimal)
	})
	client := testutil.NewTestClient(t, handler)
	out, err := Unsubscribe(context.Background(), client, UnsubscribeInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.IID != 10 {
		t.Errorf("IID = %d, want 10", out.IID)
	}
}

// TestUnsubscribe_APIError verifies the generic error path in Unsubscribe.
func TestUnsubscribe_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Unsubscribe(context.Background(), client, UnsubscribeInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err == nil {
		t.Fatal("expected error for 403, got nil")
	}
}

// TestFormatGetMarkdown_EdgeCases checks the whole card of a closed incident:
// the full reference, the type row an ordinary issue omits, the closer's handle
// and the closing time, each on its own row.
func TestFormatGetMarkdown_EdgeCases(t *testing.T) {
	out := Output{
		IID: 1, Title: "Test", State: "closed",
		References: &toolutil.ReferencesOutput{Full: "test/project#1"}, IssueType: "incident",
		ClosedBy: &toolutil.IssueUserOutput{Username: "admin"}, ClosedAt: "2025-01-01T00:00:00Z",
	}
	want := "## 🔴 Issue #1: Test\n\n" +
		"- **Reference**: test/project#1\n" +
		"- **State**: 🔴 closed\n" +
		"- **Type**: incident\n" +
		"- **Closed By**: @admin\n" +
		"- **Closed**: 1 Jan 2025 00:00 UTC\n" +
		issueCardHints
	if got := FormatMarkdown(out); got != want {
		t.Errorf("FormatMarkdown(edge cases)\n got %q\nwant %q", got, want)
	}
}

// TestCreateTodo_APIError verifies the error path in CreateTodo.
func TestCreateTodo_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := CreateTodo(context.Background(), client, CreateTodoInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestSetTimeEstimate_APIError verifies the error path in SetTimeEstimate.
func TestSetTimeEstimate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := SetTimeEstimate(context.Background(), client, SetTimeEstimateInput{
		ProjectID: testProjectID, IssueIID: 10, Duration: "1h",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestResetTimeEstimate_APIError verifies the error path.
func TestResetTimeEstimate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := ResetTimeEstimate(context.Background(), client, GetInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestAddSpentTime_APIError verifies the error path.
func TestAddSpentTime_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := AddSpentTime(context.Background(), client, AddSpentTimeInput{
		ProjectID: testProjectID, IssueIID: 10, Duration: "2h",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestIssueNotFoundHintErrors verifies that each of these actions surfaces a
// 404 from GitLab as an error rather than an empty answer. It asserts nothing
// about the remedy that error carries: which hint each status picks is held by
// TestStatusHints_EachStatusPicksItsOwnRemedy, and this test used to claim to
// cover the hints while asserting only that an error came back.
func TestIssueNotFoundHintErrors(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404"}`)
	}))

	tests := []struct {
		name string
		call func(context.Context) error
	}{
		{name: "Create", call: func(ctx context.Context) error {
			_, err := Create(ctx, client, CreateInput{ProjectID: testProjectID, Title: "New issue"})
			return err
		}},
		{name: "Get", call: func(ctx context.Context) error {
			_, err := Get(ctx, client, GetInput{ProjectID: testProjectID, IssueIID: 10})
			return err
		}},
		{name: "List", call: func(ctx context.Context) error {
			_, err := List(ctx, client, ListInput{ProjectID: testProjectID})
			return err
		}},
		{name: "Update", call: func(ctx context.Context) error {
			_, err := Update(ctx, client, UpdateInput{ProjectID: testProjectID, IssueIID: 10, Title: "Updated"})
			return err
		}},
		{name: "Subscribe", call: func(ctx context.Context) error {
			_, err := Subscribe(ctx, client, SubscribeInput{ProjectID: testProjectID, IssueIID: 10})
			return err
		}},
		{name: "Unsubscribe", call: func(ctx context.Context) error {
			_, err := Unsubscribe(ctx, client, UnsubscribeInput{ProjectID: testProjectID, IssueIID: 10})
			return err
		}},
		{name: "CreateTodo", call: func(ctx context.Context) error {
			_, err := CreateTodo(ctx, client, CreateTodoInput{ProjectID: testProjectID, IssueIID: 10})
			return err
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(t.Context()); err == nil {
				t.Fatal("expected not-found error")
			}
		})
	}
}

// TestIssueValidationStatusHintErrors covers 400/422-specific validation hints.
func TestIssueValidationStatusHintErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		call   func(context.Context, *gitlabclient.Client) error
		want   string
	}{
		{name: "CreateUnprocessable", status: http.StatusUnprocessableEntity, want: "referenced labels", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := Create(ctx, client, CreateInput{ProjectID: testProjectID, Title: "New issue"})
			return err
		}},
		{name: "ReorderBadRequest", status: http.StatusBadRequest, want: "exactly one", call: func(ctx context.Context, client *gitlabclient.Client) error {
			afterID := int64(1)
			_, err := Reorder(ctx, client, ReorderInput{ProjectID: testProjectID, IssueIID: 10, MoveAfterID: &afterID})
			return err
		}},
		{name: "SetTimeEstimateBadRequest", status: http.StatusBadRequest, want: "human-readable", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := SetTimeEstimate(ctx, client, SetTimeEstimateInput{ProjectID: testProjectID, IssueIID: 10, Duration: "1"})
			return err
		}},
		{name: "AddSpentTimeBadRequest", status: http.StatusBadRequest, want: "human-readable", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := AddSpentTime(ctx, client, AddSpentTimeInput{ProjectID: testProjectID, IssueIID: 10, Duration: "1"})
			return err
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"bad input"}`)
			}))
			err := tt.call(t.Context(), client)
			if err == nil {
				t.Fatal("expected validation error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %q, want hint containing %q", err.Error(), tt.want)
			}
		})
	}
}

// TestResetSpentTime_APIError verifies the error path.
func TestResetSpentTime_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := ResetSpentTime(context.Background(), client, GetInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestGetTimeStats_APIError verifies the error path.
func TestGetTimeStats_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := GetTimeStats(context.Background(), client, GetInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestGetByID_APIError verifies the error path.
func TestGetByID_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := GetByID(context.Background(), client, GetByIDInput{IssueID: 1})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestReorder_APIError verifies the error path.
func TestReorder_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := Reorder(context.Background(), client, ReorderInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestListAll_APIError verifies the error path.
func TestListAll_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := ListAll(context.Background(), client, ListAllInput{})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestListGroup_APIError verifies the error path.
func TestListGroup_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := ListGroup(context.Background(), client, ListGroupInput{GroupID: "g"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestGetParticipants_APIError verifies the error path.
func TestGetParticipants_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := GetParticipants(context.Background(), client, ParticipantsInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestListMRsClosing_APIError verifies the error path.
func TestListMRsClosing_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := ListMRsClosing(context.Background(), client, ListMRsClosingInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestListMRsRelated_APIError verifies the error path.
func TestListMRsRelated_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	_, err := ListMRsRelated(context.Background(), client, ListMRsRelatedInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestUpdate_ExtraBranches covers AddLabels, RemoveLabels, Confidential, IssueType,
// Weight, EpicID, and DiscussionLocked branches in buildUpdateOpts.
func TestUpdate_ExtraBranches(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, issueJSONMinimal)
	}))
	conf := true
	locked := true
	out, err := Update(context.Background(), client, UpdateInput{
		ProjectID: testProjectID, IssueIID: 10,
		AddLabels: []string{"new-label"}, RemoveLabels: []string{"old-label"},
		Confidential: &conf, IssueType: "incident", Weight: toolutil.NullableOf[int64](5),
		EpicID: new(int64(42)), DiscussionLocked: &locked,
	})
	if err != nil {
		t.Fatalf(fmtIssueUpdateErr, err)
	}
	if out.IID != 10 {
		t.Errorf(fmtIIDWant10, out.IID)
	}
}

// TestDelete_Forbidden verifies Delete error path.
func TestDelete_Forbidden(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403"}`)
	}))
	err := Delete(context.Background(), client, DeleteInput{
		ProjectID: testProjectID, IssueIID: 10,
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestList_AdvancedFilters verifies that List forwards the full filter set
// (negation filters, assignee/author IDs, iteration, reaction, search scope,
// keyset pagination) to the GitLab project issues query.
func TestList_AdvancedFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathIssues {
			q := r.URL.Query()
			checks := map[string]string{
				"not[labels]":            "wontfix",
				"with_labels_details":    "true",
				"not[milestone]":         "v2",
				"in":                     "title",
				"assignee_id":            "5",
				"not[assignee_id]":       "6",
				"not[assignee_username]": "mallory",
				"author_id":              "7",
				"not[author_id]":         "8",
				"not[author_username]":   "carol",
				"my_reaction_emoji":      "thumbsup",
				"issue_type":             "incident",
				"iteration_id":           "3",
				"due_date":               "week",
				"order_by":               "due_date",
				"sort":                   "asc",
				"pagination":             "keyset",
				"page_token":             "tok123",
			}
			for k, want := range checks {
				t.Run(k, func(t *testing.T) {
					if got := q.Get(k); got != want {
						t.Errorf("query %q = %q, want %q", k, got, want)
					}
				})
			}
			if got := q["iids[]"]; len(got) != 2 || got[0] != "10" || got[1] != "11" {
				t.Errorf("iids[] = %v, want [10 11]", got)
			}
			testutil.RespondJSON(w, http.StatusOK, "["+issueJSONMinimal+"]")
			return
		}
		http.NotFound(w, r)
	}))

	six, seven, eight, iter := int64(6), int64(7), int64(8), int64(3)
	yes := true
	_, err := List(context.Background(), client, ListInput{
		ProjectID:           testProjectID,
		NotLabels:           []string{"wontfix"},
		WithLabelsDetails:   &yes,
		NotMilestone:        "v2",
		In:                  "title",
		AssigneeID:          "5",
		NotAssigneeID:       &six,
		NotAssigneeUsername: "mallory",
		AuthorID:            &seven,
		NotAuthorID:         &eight,
		NotAuthorUsername:   "carol",
		MyReactionEmoji:     "thumbsup",
		IssueType:           "incident",
		IterationID:         &iter,
		DueDate:             "week",
		IIDs:                []int64{10, 11},
		OrderBy:             "due_date",
		Sort:                "asc",
		Pagination:          "keyset", PageToken: "tok123",
	})
	if err != nil {
		t.Fatalf(fmtIssueListErr, err)
	}
}

// TestListGroup_AdvancedFilters verifies the group issue list forwards the
// assignee and iteration filters.
func TestListGroup_AdvancedFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/10/issues" {
			q := r.URL.Query()
			if q.Get("assignee_username") != "alice" {
				t.Errorf("assignee_username = %q, want alice", q.Get("assignee_username"))
			}
			if q.Get("iteration_id") != "4" {
				t.Errorf("iteration_id = %q, want 4", q.Get("iteration_id"))
			}
			testutil.RespondJSON(w, http.StatusOK, "["+issueJSONMinimal+"]")
			return
		}
		http.NotFound(w, r)
	}))

	iter := int64(4)
	_, err := ListGroup(context.Background(), client, ListGroupInput{
		GroupID:          "10",
		AssigneeUsername: "alice",
		IterationID:      &iter,
	})
	if err != nil {
		t.Fatalf("ListGroup() unexpected error: %v", err)
	}
}

// TestListAll_NegatedIDs_GoOutAsOneID holds the two negated ID filters of the
// global list to one value under each key: client-go types both as lists there,
// and GitLab declares each as one integer and reads the last of several, so a
// second ID would drop the first exclusion. The zero is a value the caller
// gave and goes out as one, as the project and group lists send it.
func TestListAll_NegatedIDs_GoOutAsOneID(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   map[string]string
	}{
		{name: "left out", params: map[string]any{}, want: map[string]string{}},
		{name: "null", params: map[string]any{"not_assignee_id": nil, "not_author_id": nil}, want: map[string]string{}},
		{name: "zero", params: map[string]any{"not_assignee_id": 0, "not_author_id": 0}, want: map[string]string{"not[assignee_id]": "0", "not[author_id]": "0"}},
		{name: "one ID each", params: map[string]any{"not_assignee_id": 7, "not_author_id": 9}, want: map[string]string{"not[assignee_id]": "7", "not[author_id]": "9"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, query := listQueryFixture(t, pathGlobalIssues)
			input, err := toolutil.UnmarshalParams[ListAllInput](tc.params)
			if err != nil {
				t.Fatalf("read the params: %v", err)
			}
			if _, err = ListAll(t.Context(), client, input); err != nil {
				t.Fatalf("ListAll() unexpected error: %v", err)
			}
			assertQuery(t, query, tc.want)
		})
	}
}

// TestListAll_FiltersGitLabDoesNotApply_AreRefusedBeforeAnyRequest holds a
// list of negated IDs, of which GitLab would apply the last, and the negated
// filters it ignores to a refusal that names the parameter.
func TestListAll_FiltersGitLabDoesNotApply_AreRefusedBeforeAnyRequest(t *testing.T) {
	for field, value := range map[string]any{
		"not_assignee_id":       []int{7, 9},
		"not_author_id":         []int{7, 9},
		"not_search":            "crash",
		"not_in":                "title",
		"not_my_reaction_emoji": "thumbsup",
	} {
		t.Run(field, func(t *testing.T) {
			spec := issueSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))))["gitlab_issue_list_all"]
			_, err := spec.Route.Handler(t.Context(), map[string]any{field: value})
			if err == nil || !strings.Contains(err.Error(), field) {
				t.Errorf("error = %v, want one naming %s", err, field)
			}
		})
	}
}

// TestCreate_WithIID verifies that an explicit issue IID is sent in the create
// request body.
func TestCreate_WithIID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssues {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode body: %v", err)
				http.Error(w, "decode body", http.StatusInternalServerError)
				return
			}
			if body["iid"] != float64(900) {
				t.Errorf("body iid = %v, want 900", body["iid"])
			}
			testutil.RespondJSON(w, http.StatusCreated, issueJSONMinimal)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{ProjectID: testProjectID, Title: "X", IID: 900})
	if err != nil {
		t.Fatalf(fmtCreateErr, err)
	}
}

// TestUpdate_WithUpdatedAt verifies the updated_at override is sent in the
// update request body.
func TestUpdate_WithUpdatedAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathIssue10 {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode body: %v", err)
				http.Error(w, "decode body", http.StatusInternalServerError)
				return
			}
			if _, ok := body["updated_at"]; !ok {
				t.Error("expected updated_at in update body")
			}
			testutil.RespondJSON(w, http.StatusOK, issueJSONMinimal)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID: testProjectID, IssueIID: 10, UpdatedAt: "2026-03-01T10:00:00Z",
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
}

// TestUpdate_InvalidUpdatedAt verifies a malformed updated_at is rejected before
// any API call.
func TestUpdate_InvalidUpdatedAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("API should not be called when updated_at is invalid")
		w.WriteHeader(http.StatusOK)
	}))

	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID: testProjectID, IssueIID: 10, UpdatedAt: "not-a-timestamp",
	})
	if err == nil {
		t.Fatal("expected error for invalid updated_at, got nil")
	}
}

// TestToOutput_AdditiveSubObjects verifies that ToOutput surfaces the additive
// 1:1 sub-objects (label_details, iteration, _links, time_stats,
// task_completion_status) and the service_desk_reply_to scalar from the SDK
// issue.
func TestToOutput_AdditiveSubObjects(t *testing.T) {
	issue := &gl.Issue{
		ID:                   1,
		IID:                  10,
		ServiceDeskReplyTo:   "sd@example.com",
		LabelDetails:         []*gl.LabelDetails{{ID: 3, Name: "bug", Color: "#ff0000", TextColor: "#ffffff"}},
		Iteration:            &gl.GroupIteration{ID: 8, IID: 2, Title: "Sprint 1", State: 1, WebURL: "https://gl/iter/2"},
		Links:                &gl.IssueLinks{Self: "https://gl/self", Notes: "https://gl/notes", AwardEmoji: "https://gl/awards", Project: "https://gl/project"},
		TimeStats:            &gl.TimeStats{TimeEstimate: 3600, TotalTimeSpent: 1800, HumanTimeEstimate: "1h", HumanTotalTimeSpent: "30m"},
		TaskCompletionStatus: &gl.TasksCompletionStatus{Count: 5, CompletedCount: 2},
	}

	out := ToOutput(issue, toolutil.IssueExtra{})
	if out.ServiceDeskReplyTo != "sd@example.com" {
		t.Errorf("service_desk_reply_to = %q", out.ServiceDeskReplyTo)
	}
	if len(out.LabelDetails) != 1 || out.LabelDetails[0].Name != "bug" || out.LabelDetails[0].Color != "#ff0000" {
		t.Errorf("label_details = %+v", out.LabelDetails)
	}
	if out.Iteration == nil || out.Iteration.Title != "Sprint 1" || out.Iteration.WebURL != "https://gl/iter/2" {
		t.Errorf("iteration = %+v", out.Iteration)
	}
	if out.Links == nil || out.Links.Self != "https://gl/self" || out.Links.AwardEmoji != "https://gl/awards" {
		t.Errorf("_links = %+v", out.Links)
	}
	if out.TimeStats == nil || out.TimeStats.TimeEstimate != 3600 || out.TimeStats.HumanTotalTimeSpent != "30m" {
		t.Errorf("time_stats = %+v", out.TimeStats)
	}
	if out.TaskCompletionStatus == nil || out.TaskCompletionStatus.Count != 5 || out.TaskCompletionStatus.CompletedCount != 2 {
		t.Errorf("task_completion_status = %+v", out.TaskCompletionStatus)
	}
}

// TestToOutput_AdditiveSubObjects_NilSafe verifies the additive sub-objects are
// nil/empty when absent on the SDK issue.
func TestToOutput_AdditiveSubObjects_NilSafe(t *testing.T) {
	out := ToOutput(&gl.Issue{ID: 1, IID: 10}, toolutil.IssueExtra{})
	if out.LabelDetails != nil || out.Iteration != nil || out.Links != nil || out.TimeStats != nil || out.TaskCompletionStatus != nil {
		t.Errorf("expected nil additive sub-objects, got %+v", out)
	}
	if out.ServiceDeskReplyTo != "" {
		t.Errorf("expected zero additive scalars")
	}
}

// ---------------------------------------------------------------------------
// Keys GitLab sends on a related merge request that client-go does not model
// (ADR-0021)
// ---------------------------------------------------------------------------.

// relatedMRSentKeysResponse is what the closed-by and related-merge-requests
// routes really answer with: a merge request carrying the four keys
// lib/api/entities/merge_request_basic.rb sends unconditionally and
// gl.BasicMergeRequest does not declare, plus the two rendered ones neither
// route can ask for and that a response would therefore never carry.
const relatedMRSentKeysResponse = `[{
	"id":200,"iid":20,"project_id":42,"title":"Refactor auth","state":"opened",
	"source_branch":"refactor-auth","target_branch":"main",
	"approvals_before_merge":2,"merge_status":"can_be_merged",
	"reference":"!20","work_in_progress":true
}]`

// TestListIssueMergeRequests_SentKeys_ReachEveryRow verifies both issue-to-MR
// list handlers fill the four keys the SDK leaves behind. Both go through one
// shared helper, so both are driven rather than one: the helper is where the
// capture lives and a regression would take both with it.
func TestListIssueMergeRequests_SentKeys_ReachEveryRow(t *testing.T) {
	tests := []struct {
		name    string
		segment string
		call    func(*gitlabclient.Client) ([]RelatedMROutput, error)
	}{
		{"closing", "/closed_by", func(c *gitlabclient.Client) ([]RelatedMROutput, error) {
			out, err := ListMRsClosing(context.Background(), c, ListMRsClosingInput{ProjectID: testProjectID, IssueIID: 10})
			return out.MergeRequests, err
		}},
		{"related", "/related_merge_requests", func(c *gitlabclient.Client) ([]RelatedMROutput, error) {
			out, err := ListMRsRelated(context.Background(), c, ListMRsRelatedInput{ProjectID: testProjectID, IssueIID: 10})
			rows := make([]RelatedMROutput, len(out.MergeRequests))
			for i := range out.MergeRequests {
				rows[i] = out.MergeRequests[i].RelatedMROutput
			}
			return rows, err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == pathIssue10+tt.segment {
					testutil.RespondJSON(w, http.StatusOK, relatedMRSentKeysResponse)
					return
				}
				http.NotFound(w, r)
			}))
			rows, err := tt.call(client)
			if err != nil {
				t.Fatalf("%s unexpected error: %v", tt.name, err)
			}
			if len(rows) != 1 {
				t.Fatalf("%s returned %d rows, want 1", tt.name, len(rows))
			}
			row := rows[0]
			if row.ApprovalsBeforeMerge == nil || *row.ApprovalsBeforeMerge != 2 {
				t.Errorf("ApprovalsBeforeMerge = %v, want 2", row.ApprovalsBeforeMerge)
			}
			if row.MergeStatus != "can_be_merged" || row.Reference != "!20" || !row.WorkInProgress {
				t.Errorf("captured keys = %q/%q/%t, want can_be_merged/!20/true", row.MergeStatus, row.Reference, row.WorkInProgress)
			}
		})
	}
}

// TestListMRsRelated_SingleMergeRequestKeys_ReachTheOutput verifies that a
// related merge request carries what GitLab's entity of a single merge request
// adds to a listed one, which client-go's BasicMergeRequest drops, and that a
// row without those keys, the answer of a project whose builds the caller
// cannot read, publishes none of them.
func TestListMRsRelated_SingleMergeRequestKeys_ReachTheOutput(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != pathIssue10+"/related_merge_requests" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{
			"id":200,"iid":20,"changes_count":"1000+","merge_error":"squash failed","lock_version":0,
			"diff_refs":{"base_sha":"b1","head_sha":"h1","start_sha":"s1"},"user":{"can_merge":true},
			"pipeline":{"id":31,"status":"success"},
			"head_pipeline":{"id":32,"status":"running","duration":0,"queued_duration":4},
			"latest_build_started_at":"2026-12-01T10:00:00Z","latest_build_finished_at":"2026-12-01T11:00:00Z",
			"first_deployed_to_production_at":"2026-12-01T12:00:00Z"
		},{"id":201,"iid":21,"diff_refs":null}]`)
	}))
	out, err := ListMRsRelated(t.Context(), client, ListMRsRelatedInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil || len(out.MergeRequests) != 2 {
		t.Fatalf("ListMRsRelated() = %d rows, %v; want 2", len(out.MergeRequests), err)
	}
	row := out.MergeRequests[0]
	if row.HeadPipeline == nil || row.Pipeline == nil || row.DiffRefs == nil || row.User == nil || row.LockVersion == nil {
		t.Fatalf("row = %+v, want its pipelines, diff refs, user and lock version", row)
	}
	for _, tt := range []struct{ name, got, want string }{
		{"changes_count", row.ChangesCount, "1000+"},
		{"merge_error", row.MergeError, "squash failed"},
		{"latest_build_started_at", row.LatestBuildStartedAt, "2026-12-01T10:00:00Z"},
		{"latest_build_finished_at", row.LatestBuildFinishedAt, "2026-12-01T11:00:00Z"},
		{"first_deployed_to_production_at", row.FirstDeployedToProductionAt, "2026-12-01T12:00:00Z"},
		{"diff_refs", fmt.Sprint(*row.DiffRefs), fmt.Sprint(toolutil.DiffRefsOutput{BaseSHA: "b1", HeadSHA: "h1", StartSHA: "s1"})},
		{"pipeline", fmt.Sprintf("%d %s", row.Pipeline.ID, row.Pipeline.Status), "31 success"},
		{"head_pipeline", fmt.Sprintf("%d %s", row.HeadPipeline.ID, row.HeadPipeline.Status), "32 running"},
		{"user", strconv.FormatBool(row.User.CanMerge), "true"},
		{"lock_version", strconv.FormatInt(*row.LockVersion, 10), "0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("%s = %q, want %q", tt.name, tt.got, tt.want)
			}
		})
	}
	t.Run("a row without them", func(t *testing.T) {
		if bare := out.MergeRequests[1]; !reflect.DeepEqual(bare, RelatedMRDetailOutput{RelatedMROutput: bare.RelatedMROutput}) {
			t.Errorf("row = %+v, want none of the keys", bare)
		}
	})
}

// TestListMRsRelated_UnreadableDetail_IsTheOperationsError verifies that a key
// only the single merge request's entity sends, in a type it never has, fails
// the list rather than being dropped from it. client-go does not model the key
// on a listed merge request, so its own decode accepts the same body.
func TestListMRsRelated_UnreadableDetail_IsTheOperationsError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":200,"iid":20,"changes_count":{}}]`)
	}))
	out, err := ListMRsRelated(t.Context(), client, ListMRsRelatedInput{ProjectID: testProjectID, IssueIID: 10})
	if err == nil || !strings.Contains(err.Error(), "issueListMRsRelated") || len(out.MergeRequests) != 0 {
		t.Errorf("ListMRsRelated() = %+v, %v; want the decode error of the operation", out, err)
	}
}

// TestLockVersion_IsPublishedAndSent verifies both halves of the optimistic
// lock GitLab 19.7 added to issues: the version a read answers with is
// published, 0 included and absent when GitLab did not send one, and the one
// an update is given reaches the body.
func TestLockVersion_IsPublishedAndSent(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		want       *int64
	}{
		{"version 0", `{"id":1,"iid":10,"lock_version":0}`, new(int64(0))},
		{"a later version", `{"id":1,"iid":10,"lock_version":3}`, new(int64(3))},
		{"not sent", `{"id":1,"iid":10}`, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.body)
			}))
			out, err := Get(t.Context(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
			if err != nil || !reflect.DeepEqual(out.LockVersion, tt.want) {
				t.Errorf("Get() lock_version = %v, %v; want %v", out.LockVersion, err, tt.want)
			}
		})
	}
	for name, version := range map[string]*int64{"sends 0": new(int64(0)), "sends nothing": nil} {
		t.Run("an update "+name, func(t *testing.T) {
			client, body := captureBody(t, http.MethodPut, pathIssue10, http.StatusOK, issueJSONMinimal)
			if _, err := Update(t.Context(), client, UpdateInput{ProjectID: testProjectID, IssueIID: 10, Title: "New", LockVersion: version}); err != nil {
				t.Fatalf("Update() error = %v", err)
			}
			sent, present := body["lock_version"]
			if present != (version != nil) || (present && fmt.Sprint(sent) != "0") {
				t.Errorf("body lock_version = %v (present %t), want it only as given", sent, present)
			}
		})
	}
}

// TestUpdate_StaleLockVersion_SaysHowToRetry verifies that the 409 GitLab
// answers a stale lock_version with tells the caller to read the issue again,
// and that another refusal does not.
func TestUpdate_StaleLockVersion_SaysHowToRetry(t *testing.T) {
	for _, tt := range []struct {
		status int
		hinted bool
	}{{http.StatusConflict, true}, {http.StatusBadRequest, false}} {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := Update(t.Context(), client, UpdateInput{ProjectID: testProjectID, IssueIID: 10, Title: "New", LockVersion: new(int64(1))})
			if err == nil || strings.Contains(err.Error(), "retry with the lock_version it returns") != tt.hinted {
				t.Errorf("Update() error = %v, want the retry hint: %t", err, tt.hinted)
			}
		})
	}
}

// TestListMRsRelated_RenderedKeys_DoNotReachTheOutput guards the two
// declarations this package carries in
// cmd/audit_1to1/internal/paths/sent_declarations.go: title_html and
// description_html wait on the render_html option, and neither of the two
// routes this type serves declares that parameter, so the shape does not read
// them and a response carrying them still surfaces neither.
func TestListMRsRelated_RenderedKeys_DoNotReachTheOutput(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathIssue10+"/related_merge_requests" {
			testutil.RespondJSON(w, http.StatusOK, `[{
				"id":200,"iid":20,"project_id":42,"title":"Refactor auth","state":"opened",
				"merge_status":"can_be_merged","reference":"!20",
				"title_html":"<h1>Refactor auth</h1>","description_html":"<p>body</p>"
			}]`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := ListMRsRelated(context.Background(), client, ListMRsRelatedInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("ListMRsRelated() unexpected error: %v", err)
	}
	if len(out.MergeRequests) != 1 {
		t.Fatalf("ListMRsRelated() returned %d rows, want 1", len(out.MergeRequests))
	}
	encoded, marshalErr := json.Marshal(out.MergeRequests[0])
	if marshalErr != nil {
		t.Fatalf("marshal the row: %v", marshalErr)
	}
	for _, key := range []string{"title_html", "description_html"} {
		t.Run(key, func(t *testing.T) {
			if strings.Contains(string(encoded), `"`+key+`"`) {
				t.Errorf("%q reached the related merge request output; neither route this type serves declares render_html", key)
			}
		})
	}
	if out.MergeRequests[0].MergeStatus != "can_be_merged" {
		t.Errorf("MergeStatus = %q, want the response's own value", out.MergeRequests[0].MergeStatus)
	}
}

// TestListIssueMergeRequests_UndecodableBody_IsTheOperationError verifies a
// captured body the extra shape cannot decode is returned as the handler's
// error rather than dropped. client-go has no field for either key, so it
// takes the page and only the capture refuses: merge_status in the read every
// merge request list makes, changes_count in the one of this list alone.
func TestListIssueMergeRequests_UndecodableBody_IsTheOperationError(t *testing.T) {
	wrongType := func(key string) testutil.CapturedCase {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == pathIssue10+"/related_merge_requests" {
				testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"`+key+`":7}]`)
				return
			}
			http.NotFound(w, r)
		}))
		return testutil.CapturedCase{Name: key, Call: func() error {
			_, err := ListMRsRelated(context.Background(), client, ListMRsRelatedInput{ProjectID: testProjectID, IssueIID: 10})
			return err
		}}
	}
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{wrongType("merge_status"), wrongType("changes_count")})
}

// ---------------------------------------------------------------------------
// The branches only a partial response or a partial spec can reach
// ---------------------------------------------------------------------------.

// TestDecorateIssueMeta_EmptyEntry_LeavesEveryOptionAlone verifies each of the
// four metadata fields is copied only when the entry supplies it. Every entry
// in the real table fills all four, so nothing else reaches the other side of
// those guards, and an action added with partial metadata would otherwise lose
// whatever the generic options already carried.
func TestDecorateIssueMeta_EmptyEntry_LeavesEveryOptionAlone(t *testing.T) {
	const probe = "gitlab_issue_meta_probe"
	issueActionMeta[probe] = issueActionMetaEntry{}
	t.Cleanup(func() { delete(issueActionMeta, probe) })

	options := toolutil.ActionSpecOptions{
		Usage:          "generic usage",
		Aliases:        []string{"generic alias"},
		RelatedActions: []string{"generic.related"},
	}
	options.IndividualTool.Description = "generic description"
	decorateIssueMeta(&options, probe)

	if options.Usage != "generic usage" || options.IndividualTool.Description != "generic description" {
		t.Errorf("usage/description = %q/%q, want the generic ones untouched", options.Usage, options.IndividualTool.Description)
	}
	if len(options.Aliases) != 1 || len(options.RelatedActions) != 1 {
		t.Errorf("aliases/related = %v/%v, want each left as it was", options.Aliases, options.RelatedActions)
	}
}

// TestGroupIssueReadSpec_OtherTool_KeepsTheGenericOptions verifies the group
// spec builder enriches only gitlab_issue_list_group. It is the sole group
// action today, so the guard's false side is reachable from nothing else, and a
// second group action added later must not silently inherit the first one's
// usage, aliases and parameter guidance.
func TestGroupIssueReadSpec_OtherTool_KeepsTheGenericOptions(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, "[]")
	}))
	spec := groupIssueReadSpec("probe", toolutil.RouteAction(client, ListGroup), "gitlab_issue_group_probe")
	if spec.Usage != "Use to execute issues domain action." {
		t.Errorf("Usage = %q, want the generic group option", spec.Usage)
	}
	if len(spec.ParameterGuidance) != 0 {
		t.Errorf("ParameterGuidance = %v, want none for a tool the builder does not enrich", spec.ParameterGuidance)
	}
}

// TestSubscribe_NotModified_FallsBackToGet verifies the 304 GitLab answers when
// the caller is already subscribed is read as "no change" rather than as a
// failure. io.EOF covers the same case when the empty body reaches the decoder
// first, and only one of the two can be exercised per response.
func TestSubscribe_NotModified_FallsBackToGet(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == pathIssue10+"/subscribe":
			testutil.RespondJSON(w, http.StatusNotModified, `{"message":"already subscribed"}`)
		case r.Method == http.MethodGet && r.URL.Path == pathIssue10:
			testutil.RespondJSON(w, http.StatusOK, issueJSONMinimal)
		default:
			http.NotFound(w, r)
		}
	}))
	out, err := Subscribe(context.Background(), client, SubscribeInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("Subscribe() unexpected error: %v", err)
	}
	if out.IID != 10 {
		t.Errorf("IID = %d, want the issue the fall-back Get fetched", out.IID)
	}
}

// TestCreateTodo_WithoutTargetOrTimestamp_LeavesThemEmpty verifies the todo
// converter reads the target and the creation time only when GitLab sent them.
// A todo raised on an object the caller may not read carries no target, and one
// answered from a cache carries no timestamp.
func TestCreateTodo_WithoutTargetOrTimestamp_LeavesThemEmpty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathIssue10+"/todo" {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":7,"action_name":"marked","target_type":"Issue","state":"pending"}`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("CreateTodo() unexpected error: %v", err)
	}
	if out.TargetTitle != "" || out.TargetURL != "" {
		t.Errorf("target = %q/%q, want both empty when GitLab sent no target", out.TargetTitle, out.TargetURL)
	}
	if out.CreatedAt != "" {
		t.Errorf("CreatedAt = %q, want empty when GitLab sent no timestamp", out.CreatedAt)
	}
	if out.ID != 7 || out.State != "pending" {
		t.Errorf("out = %+v, want the todo's own id and state", out)
	}
}

// TestAssigneeUsernames_NilEntry_IsSkipped verifies a nil assignee in the array
// is passed over rather than dereferenced. The slice converter drops nil
// entries, so only a hand-built output can carry one, and the guard is what
// keeps a future converter change from panicking here.
func TestAssigneeUsernames_NilEntry_IsSkipped(t *testing.T) {
	names := assigneeUsernames(Output{Assignees: []*toolutil.IssueUserOutput{
		nil,
		{Username: "alice"},
	}})
	if len(names) != 1 || names[0] != "alice" {
		t.Errorf("assigneeUsernames() = %v, want only the non-nil assignee", names)
	}
}

// TestFormatMarkdown_EmptyOptionalValues_OmitsEveryRow verifies the four
// detail rows whose object is present but whose value is empty are left out:
// an empty full reference, the default issue type, a milestone with no title
// and a task status counting no task. Each is the false side of a guard whose
// object half every other test already satisfies.
func TestFormatMarkdown_EmptyOptionalValues_OmitsEveryRow(t *testing.T) {
	rendered := FormatMarkdown(Output{
		IID: 10, Title: "Test issue", State: "opened", IssueType: "issue",
		References:           &toolutil.ReferencesOutput{Short: "#10"},
		Milestone:            &toolutil.MRMilestoneOutput{ID: 1},
		TaskCompletionStatus: &toolutil.TaskCompletionStatusOutput{},
	})
	want := "## 🟢 Issue #10: Test issue\n\n" +
		"- **State**: 🟢 opened\n" +
		issueCardHints
	if rendered != want {
		t.Errorf("FormatMarkdown(empty optional values)\n got %q\nwant %q", rendered, want)
	}
}

// TestChangeIssueSubscription_NotModifiedError_FallsBackToGet verifies the
// 304 half of the fall-back guard, which no response reaching this server can
// produce: client-go's CheckResponse returns nil for 304, so a real
// already-subscribed answer arrives as the decoder's io.EOF on the empty body
// and the second operand is never evaluated true. The SDK call is stubbed
// because it is the only way to hand the guard the error it was written for,
// and a client-go release that starts reporting the status must keep working.
func TestChangeIssueSubscription_NotModifiedError_FallsBackToGet(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathIssue10 {
			testutil.RespondJSON(w, http.StatusOK, issueJSONMinimal)
			return
		}
		http.NotFound(w, r)
	}))
	notModified := &gl.ErrorResponse{
		StatusCode: http.StatusNotModified,
		Response:   &http.Response{StatusCode: http.StatusNotModified},
	}
	out, err := changeIssueSubscription(context.Background(), client, testProjectID, 10, "issueSubscribe",
		func(context.Context, string, int64) (*gl.Issue, *gl.Response, error) { return nil, nil, notModified })
	if err != nil {
		t.Fatalf("changeIssueSubscription() unexpected error: %v", err)
	}
	if out.IID != 10 {
		t.Errorf("IID = %d, want the issue the fall-back Get fetched", out.IID)
	}
}

// TestIssueHandlers_ACaptureThatDoesNotDecode_IsAnError verifies the issue
// handlers that read keys client-go does not model off the captured answer
// fail when one of those keys arrives in a shape the extra cannot hold,
// instead of answering with the SDK's half alone.
func TestIssueHandlers_ACaptureThatDoesNotDecode_IsAnError(t *testing.T) {
	answering := func(body string) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
	}
	one := answering(`{"id":1,"iid":2,"epic_iid":"first"}`)
	page := answering(`[{"id":1,"iid":2,"type":5}]`)
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "get", Call: func() error {
			_, err := Get(t.Context(), one, GetInput{ProjectID: "1", IssueIID: 2})
			return err
		}},
		{Name: "list", Call: func() error {
			_, err := List(t.Context(), page, ListInput{ProjectID: "1"})
			return err
		}},
		{Name: "list group", Call: func() error {
			_, err := ListGroup(t.Context(), page, ListGroupInput{GroupID: "1"})
			return err
		}},
	})
}

// TestToBasicOutputs_PairsEachIssueWithItsCapturedRow verifies the converter
// the packages outside this one call for the basic issue entity: each issue
// gets the keys of its own row, and a page that does not decode into the
// basic extra is an error rather than rows with those keys dropped.
func TestToBasicOutputs_PairsEachIssueWithItsCapturedRow(t *testing.T) {
	out, err := ToBasicOutputs(
		[]*gl.Issue{{ID: 1, IID: 10}, {ID: 2, IID: 20}},
		gitlabclient.CapturedBody([]byte(`[{"type":"ISSUE","blocking_issues_count":0},{"type":"INCIDENT","start_date":"2026-02-01"}]`)),
	)
	if err != nil {
		t.Fatalf("ToBasicOutputs() error = %v", err)
	}
	if len(out) != 2 || out[0].Type != "ISSUE" || out[1].Type != "INCIDENT" || out[1].StartDate != "2026-02-01" {
		t.Errorf("rows = %+v, want each issue paired with its own captured row", out)
	}
	if out[0].BlockingIssuesCount == nil || *out[0].BlockingIssuesCount != 0 {
		t.Errorf("BlockingIssuesCount = %v, want a sent zero kept as zero rather than absent", out[0].BlockingIssuesCount)
	}
	if _, err = ToBasicOutputs([]*gl.Issue{{ID: 1}}, gitlabclient.CapturedBody([]byte(`[{"type":7}]`))); err == nil {
		t.Error("ToBasicOutputs() succeeded on a row whose type is not a string")
	}
}

// TestList_CapturedKeys_PairEachIssueWithItsOwnRow drives a two-issue page
// through the project listing and holds each row's captured keys to the issue
// they arrived with. The loop pairing them has no branch, so a page reading
// every issue's keys off the first row passes every one-row test here; the
// group and global listings share this helper, so one listing drives it.
func TestList_CapturedKeys_PairEachIssueWithItsOwnRow(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != pathIssues {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[
			{"id":1,"iid":10,"labels":[],"assignees":[],"severity":"HIGH","blocking_issues_count":3},
			{"id":2,"iid":20,"labels":[],"assignees":[],"severity":"LOW","blocking_issues_count":4}
		]`)
	}))
	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
	if err != nil {
		t.Fatalf(fmtIssueListErr, err)
	}
	if len(out.Issues) != 2 {
		t.Fatalf("List() returned %d issues, want 2", len(out.Issues))
	}
	for _, tt := range []struct {
		iid      int64
		severity string
		blocking int64
	}{
		{10, "HIGH", 3},
		{20, "LOW", 4},
	} {
		t.Run(tt.severity, func(t *testing.T) {
			var row *Output
			for i := range out.Issues {
				if out.Issues[i].IID == tt.iid {
					row = &out.Issues[i]
				}
			}
			if row == nil {
				t.Fatalf("no row carries iid %d", tt.iid)
			}
			blocking := int64(-1)
			if row.BlockingIssuesCount != nil {
				blocking = *row.BlockingIssuesCount
			}
			if row.Severity != tt.severity || blocking != tt.blocking {
				t.Errorf("issue %d = severity %q blocking %d, want %q and %d", tt.iid, row.Severity, blocking, tt.severity, tt.blocking)
			}
		})
	}
}

// TestListMRsRelated_CapturedKeys_PairEachRowWithItsOwnMergeRequest is the
// same check for the merge request lists, whose converter pairs a captured row
// with a merge request in a loop of its own.
func TestListMRsRelated_CapturedKeys_PairEachRowWithItsOwnMergeRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != pathIssue10+"/related_merge_requests" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[
			{"id":200,"iid":20,"reference":"!20","merge_status":"can_be_merged"},
			{"id":201,"iid":21,"reference":"!21","merge_status":"cannot_be_merged"}
		]`)
	}))
	out, err := ListMRsRelated(context.Background(), client, ListMRsRelatedInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("ListMRsRelated() unexpected error: %v", err)
	}
	if len(out.MergeRequests) != 2 {
		t.Fatalf("ListMRsRelated() returned %d rows, want 2", len(out.MergeRequests))
	}
	for _, tt := range []struct {
		iid         int64
		reference   string
		mergeStatus string
	}{
		{20, "!20", "can_be_merged"},
		{21, "!21", "cannot_be_merged"},
	} {
		t.Run(tt.reference, func(t *testing.T) {
			var row *RelatedMRDetailOutput
			for i := range out.MergeRequests {
				if out.MergeRequests[i].IID == tt.iid {
					row = &out.MergeRequests[i]
				}
			}
			if row == nil {
				t.Fatalf("no row carries iid %d", tt.iid)
			}
			if row.Reference != tt.reference || row.MergeStatus != tt.mergeStatus {
				t.Errorf("merge request %d = reference %q status %q, want %q and %q", tt.iid, row.Reference, row.MergeStatus, tt.reference, tt.mergeStatus)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// The request an optional input builds
// ---------------------------------------------------------------------------.

// captureBody answers one method and path with the given status and body and
// hands the decoded request body back through the returned map, so a test can
// ask which keys the caller's inputs reached GitLab under.
func captureBody(t *testing.T, method, path string, status int, answer string) (*gitlabclient.Client, map[string]any) {
	t.Helper()
	body := map[string]any{}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode %s %s body: %v", method, path, err)
			http.Error(w, "decode body", http.StatusInternalServerError)
			return
		}
		testutil.RespondJSON(w, status, answer)
	}))
	return client, body
}

// captureCreateBody is [captureBody] for an issue create answered with
// issueJSONMinimal.
func captureCreateBody(t *testing.T) (*gitlabclient.Client, map[string]any) {
	t.Helper()
	return captureBody(t, http.MethodPost, pathIssues, http.StatusCreated, issueJSONMinimal)
}

// encodedBodyValue renders one decoded body value back as JSON so a number, a
// string and an array can be compared against one written expectation, and
// returns the empty string when the body carries no such key.
func encodedBodyValue(t *testing.T, body map[string]any, key string) string {
	t.Helper()
	raw, ok := body[key]
	if !ok {
		return ""
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal body key %q: %v", key, err)
	}
	return string(encoded)
}

// TestCreate_OptionalInputs_EachReachesItsOwnBodyKey checks that every optional
// create input the caller sets arrives at GitLab under its own key, each
// carrying a value no other key carries.
//
// Each of these fields sits behind a guard of its own, and a guard read the
// wrong way round drops the caller's value while reporting success. The tests
// here asserted the output, which the mock's canned answer decides, so the
// request body was never read and seven of these guards, with four more in the
// update and spent-time builders, could be inverted or widened without failing
// anything.
func TestCreate_OptionalInputs_EachReachesItsOwnBodyKey(t *testing.T) {
	client, body := captureCreateBody(t)
	confidential := true
	_, err := Create(context.Background(), client, CreateInput{
		ProjectID:                          testProjectID,
		Title:                              testIssueTitle,
		IID:                                70,
		Description:                        "what the reporter wrote",
		AssigneeID:                         71,
		AssigneeIDs:                        []int64{72, 73},
		MilestoneID:                        74,
		IssueType:                          "incident",
		Weight:                             new(int64(75)),
		EpicID:                             76,
		MergeRequestToResolveDiscussionsOf: 77,
		DiscussionToResolve:                "d78",
		Labels:                             []string{"bug", "regression"},
		DueDate:                            "2026-02-03",
		StartDate:                          "2026-01-30",
		Severity:                           "high",
		CreatedAt:                          "2026-01-04T05:06:07Z",
		Confidential:                       &confidential,
	})
	if err != nil {
		t.Fatalf(fmtCreateErr, err)
	}
	for _, tt := range []struct{ key, want string }{
		{"title", `"` + testIssueTitle + `"`},
		{"iid", "70"},
		{"description", `"what the reporter wrote"`},
		{"assignee_id", "71"},
		{"assignee_ids", "[72,73]"},
		{"milestone_id", "74"},
		{"issue_type", `"incident"`},
		{"weight", "75"},
		{"epic_id", "76"},
		{"merge_request_to_resolve_discussions_of", "77"},
		{"discussion_to_resolve", `"d78"`},
		{"labels", `"bug,regression"`},
		{"due_date", `"2026-02-03"`},
		{"start_date", `"2026-01-30"`},
		{"severity", `"high"`},
		{"created_at", `"2026-01-04T05:06:07Z"`},
		{"confidential", "true"},
	} {
		t.Run(tt.key, func(t *testing.T) {
			if got := encodedBodyValue(t, body, tt.key); got != tt.want {
				t.Errorf("create body %q = %s, want %s", tt.key, got, tt.want)
			}
		})
	}
}

// TestCreate_UnsetOptionalInputs_SendNoKeyAtAll checks the other side of those
// guards: a caller who set only project_id and title sends no optional key at
// all, rather than a zero GitLab would store.
//
// A guard widened from "> 0" to ">= 0" keeps working for a caller who set the
// field and starts sending a zero for one who did not, which is a weight of
// zero, an epic of zero and a null assignee list on every issue opened.
func TestCreate_UnsetOptionalInputs_SendNoKeyAtAll(t *testing.T) {
	client, body := captureCreateBody(t)
	if _, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID, Title: testIssueTitle,
	}); err != nil {
		t.Fatalf(fmtCreateErr, err)
	}
	for _, key := range []string{
		"iid", "description", "assignee_id", "assignee_ids", "milestone_id", "milestone",
		"issue_type", "weight", "epic_id", "merge_request_to_resolve_discussions_of",
		"discussion_to_resolve", "labels", "due_date", "start_date", "severity",
		"created_at", "confidential",
	} {
		t.Run(key, func(t *testing.T) {
			if _, present := body[key]; present {
				t.Errorf("create body carries %q = %v for an input that set none", key, body[key])
			}
		})
	}
	if body["title"] != testIssueTitle {
		t.Errorf("create body title = %v, want %q", body["title"], testIssueTitle)
	}
}

// TestCreate_MilestoneTitle_ReachesTheBodyAlone checks that a milestone named
// by title is sent as milestone, the param lib/api/issues.rb resolves to a
// project or ancestor-group milestone, and that no milestone_id goes with it.
func TestCreate_MilestoneTitle_ReachesTheBodyAlone(t *testing.T) {
	client, body := captureCreateBody(t)
	if _, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID, Title: testIssueTitle, Milestone: "v1.0",
	}); err != nil {
		t.Fatalf(fmtCreateErr, err)
	}
	if got := encodedBodyValue(t, body, "milestone"); got != `"v1.0"` {
		t.Errorf("create body milestone = %s, want \"v1.0\"", got)
	}
	if _, present := body["milestone_id"]; present {
		t.Errorf("create body carries milestone_id = %v beside a milestone title", body["milestone_id"])
	}
}

// TestCreateAndUpdate_MilestoneAndMilestoneID_AreRefusedTogether checks that
// a milestone named both by title and by ID is refused before any request,
// naming both fields: GitLab declares the two mutually exclusive on both
// routes and answers 400 for the pair, so the refusal says which to drop
// instead of spending a request on it.
func TestCreateAndUpdate_MilestoneAndMilestoneID_AreRefusedTogether(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	tests := []struct {
		name string
		call func() error
	}{
		{"create", func() error {
			_, err := Create(context.Background(), client, CreateInput{
				ProjectID: testProjectID, Title: testIssueTitle, Milestone: "v1.0", MilestoneID: 7,
			})
			return err
		}},
		{"update", func() error {
			_, err := Update(context.Background(), client, UpdateInput{
				ProjectID: testProjectID, IssueIID: 10, Milestone: "v1.0", MilestoneID: new(int64(0)),
			})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			if err == nil || !strings.Contains(err.Error(), "milestone and milestone_id are mutually exclusive") {
				t.Errorf("error = %v, want the refusal naming milestone and milestone_id", err)
			}
		})
	}
}

// TestCreateAndUpdate_UnparsableStartDate_IsRefused checks that a start date
// that is not YYYY-MM-DD is refused before any request, naming the field.
func TestCreateAndUpdate_UnparsableStartDate_IsRefused(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := Create(context.Background(), client, CreateInput{
		ProjectID: testProjectID, Title: testIssueTitle, StartDate: "next week",
	}); err == nil || !strings.Contains(err.Error(), "start_date") {
		t.Errorf("Create() error = %v, want the refusal of start_date", err)
	}
	if _, err := Update(context.Background(), client, UpdateInput{
		ProjectID: testProjectID, IssueIID: 10, StartDate: new("31/12/2026"),
	}); err == nil || !strings.Contains(err.Error(), "start_date") {
		t.Errorf("Update() error = %v, want the refusal of start_date", err)
	}
}

// TestAddSpentTime_Summary_ReachesTheRequestBody checks that the optional
// summary lands in the add-spent-time body, and that an unset one sends no
// summary key at all. The guard around it was invertible without failing
// anything: the only test that set a summary asserted the canned time stats
// coming back.
func TestAddSpentTime_Summary_ReachesTheRequestBody(t *testing.T) {
	for _, tt := range []struct {
		name    string
		summary string
		want    string
	}{
		{"set", "chasing the redirect loop", `"chasing the redirect loop"`},
		{"unset", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body := map[string]any{}
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != pathIssue10+"/add_spent_time" {
					http.NotFound(w, r)
					return
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode add_spent_time body: %v", err)
					http.Error(w, "decode body", http.StatusInternalServerError)
					return
				}
				testutil.RespondJSON(w, http.StatusCreated, timeStatsJSONCov)
			}))
			if _, err := AddSpentTime(context.Background(), client, AddSpentTimeInput{
				ProjectID: testProjectID, IssueIID: 10, Duration: "1h", Summary: tt.summary,
			}); err != nil {
				t.Fatalf("AddSpentTime() unexpected error: %v", err)
			}
			if got := encodedBodyValue(t, body, "summary"); got != tt.want {
				t.Errorf("add_spent_time body summary = %s, want %s", got, tt.want)
			}
			if body["duration"] != "1h" {
				t.Errorf("add_spent_time body duration = %v, want 1h", body["duration"])
			}
		})
	}
}

// ---------------------------------------------------------------------------
// The assignments no branch guards
// ---------------------------------------------------------------------------.

// TestGet_CapturedKeys_EachLandsOnItsOwnField checks the nine keys the issue
// entity sends that client-go does not model (ADR-0021), each carrying a value
// no other key carries, so the output says which key it was read from.
//
// They are a block of straight-line assignments with no branch in it, which is
// what makes a mistake there invisible to both gates: swapping severity with
// task_status leaves the whole suite green. Every other test here passes a zero
// [toolutil.IssueExtra], so none of the six the full entity adds to the basic
// one had ever carried a value.
func TestGet_CapturedKeys_EachLandsOnItsOwnField(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathIssue10 {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{
			"id":1,"iid":10,"title":"Captured","state":"opened","labels":[],"assignees":[],
			"author":{"username":"alice"},"web_url":"https://gitlab.example.com/project/issues/10",
			"blocking_issues_count":81,"start_date":"2026-08-02","type":"INCIDENT",
			"epic_iid":83,"has_tasks":true,"imported":false,"imported_from":"jira",
			"severity":"CRITICAL","task_status":"2 of 7 checklist items completed"
		}`)
	}))
	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf(fmtIssueGetErr, err)
	}
	if out.BlockingIssuesCount == nil || *out.BlockingIssuesCount != 81 {
		t.Errorf("BlockingIssuesCount = %v, want 81", out.BlockingIssuesCount)
	}
	if out.EpicIID == nil || *out.EpicIID != 83 {
		t.Errorf("EpicIID = %v, want 83", out.EpicIID)
	}
	if out.HasTasks == nil || !*out.HasTasks {
		t.Errorf("HasTasks = %v, want true", out.HasTasks)
	}
	if out.Imported == nil || *out.Imported {
		t.Errorf("Imported = %v, want a sent false kept as false", out.Imported)
	}
	for _, tt := range []struct{ name, got, want string }{
		{"start_date", out.StartDate, "2026-08-02"},
		{"type", out.Type, "INCIDENT"},
		{"imported_from", out.ImportedFrom, "jira"},
		{"severity", out.Severity, "CRITICAL"},
		{"task_status", out.TaskStatus, "2 of 7 checklist items completed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("%s = %q, want %q", tt.name, tt.got, tt.want)
			}
		})
	}
}

// relatedMRFlags names every boolean gl.BasicMergeRequest carries beside the
// json key basicMRToOutput has to put it on.
var relatedMRFlags = []struct {
	name string
	set  func(*gl.BasicMergeRequest)
	key  string
}{
	{"Draft", func(mr *gl.BasicMergeRequest) { mr.Draft = true }, "draft"},
	{"Imported", func(mr *gl.BasicMergeRequest) { mr.Imported = true }, "imported"},
	{"MergeWhenPipelineSucceeds", func(mr *gl.BasicMergeRequest) { mr.MergeWhenPipelineSucceeds = true }, "merge_when_pipeline_succeeds"},
	{"Squash", func(mr *gl.BasicMergeRequest) { mr.Squash = true }, "squash"},
	{"SquashOnMerge", func(mr *gl.BasicMergeRequest) { mr.SquashOnMerge = true }, "squash_on_merge"},
	{"ShouldRemoveSourceBranch", func(mr *gl.BasicMergeRequest) { mr.ShouldRemoveSourceBranch = true }, "should_remove_source_branch"},
	{"ForceRemoveSourceBranch", func(mr *gl.BasicMergeRequest) { mr.ForceRemoveSourceBranch = true }, "force_remove_source_branch"},
	{"AllowCollaboration", func(mr *gl.BasicMergeRequest) { mr.AllowCollaboration = true }, "allow_collaboration"},
	{"AllowMaintainerToPush", func(mr *gl.BasicMergeRequest) { mr.AllowMaintainerToPush = true }, "allow_maintainer_to_push"},
	{"DiscussionLocked", func(mr *gl.BasicMergeRequest) { mr.DiscussionLocked = true }, "discussion_locked"},
	{"HasConflicts", func(mr *gl.BasicMergeRequest) { mr.HasConflicts = true }, "has_conflicts"},
	{"BlockingDiscussionsResolved", func(mr *gl.BasicMergeRequest) { mr.BlockingDiscussionsResolved = true }, "blocking_discussions_resolved"},
}

// encodedRow renders a converted merge request row as JSON so a whole row can
// be compared in one string.
func encodedRow(t *testing.T, row RelatedMROutput) string {
	t.Helper()
	encoded, err := json.Marshal(row)
	if err != nil {
		t.Fatalf("marshal the converted row: %v", err)
	}
	return string(encoded)
}

// TestBasicMRToOutput_OneFlagAtATime_MovesOnlyItsOwnKey drives each of the
// twelve booleans on its own and holds the whole converted row to the all-false
// row with that one key flipped.
//
// A fixture that sets every flag true, which is what the populated test uses,
// cannot tell two of them apart: swapping draft with squash in the converter
// leaves it green. One flag at a time is also what GitLab really answers, and
// comparing the whole row rather than the one field is what catches a value
// arriving somewhere else as well.
func TestBasicMRToOutput_OneFlagAtATime_MovesOnlyItsOwnKey(t *testing.T) {
	allFalse := encodedRow(t, basicMRToOutput(&gl.BasicMergeRequest{}, toolutil.MergeRequestExtra{}))
	for _, tt := range relatedMRFlags {
		t.Run(tt.name, func(t *testing.T) {
			want := strings.Replace(allFalse, `"`+tt.key+`":false`, `"`+tt.key+`":true`, 1)
			if want == allFalse {
				t.Fatalf("the all-false row carries no %q key, so this case asserts nothing", tt.key)
			}
			mr := &gl.BasicMergeRequest{}
			tt.set(mr)
			if got := encodedRow(t, basicMRToOutput(mr, toolutil.MergeRequestExtra{})); got != want {
				t.Errorf("setting %s produced\n got %s\nwant %s", tt.name, got, want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// The query a list filter builds
// ---------------------------------------------------------------------------.

// listQueryFixture answers a GET at path with one minimal issue and hands the
// query it arrived with back through the returned map, so a test can ask
// which parameter each filter reached GitLab under.
func listQueryFixture(t *testing.T, path string) (*gitlabclient.Client, map[string][]string) {
	t.Helper()
	query := map[string][]string{}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		maps.Copy(query, r.URL.Query())
		testutil.RespondJSON(w, http.StatusOK, "["+issueJSONMinimal+"]")
	}))
	return client, query
}

// assertQuery holds each parameter of a captured query to the one value the
// caller set, a repeated parameter joined by commas, and names any parameter
// that arrived which the expectation does not list, so a filter sent under a
// second key is reported as well as one that never arrived.
func assertQuery(t *testing.T, got map[string][]string, want map[string]string) {
	t.Helper()
	for key, value := range want {
		t.Run(key, func(t *testing.T) {
			if v := strings.Join(got[key], ","); v != value {
				t.Errorf("query %q = %q, want %q", key, v, value)
			}
		})
	}
	var unasked []string
	for key := range got {
		if _, listed := want[key]; !listed {
			unasked = append(unasked, key+"="+strings.Join(got[key], ","))
		}
	}
	if len(unasked) > 0 {
		t.Errorf("query carries %v, which no input asked for", unasked)
	}
}

// TestListGroup_EveryFilter_ReachesItsOwnQueryParameter checks that each filter
// of the group listing arrives at GitLab under its own parameter, each carrying
// a value no other filter carries, and that nothing else is sent.
//
// The options are twenty-nine straight-line assignments with no branch in them,
// so neither gate can see a filter read from its neighbor: swapping milestone
// with not[milestone] and dropping created_after both left the suite green,
// because the one test that set them read nothing back from the request.
func TestListGroup_EveryFilter_ReachesItsOwnQueryParameter(t *testing.T) {
	client, query := listQueryFixture(t, "/api/v4/groups/99/issues")
	assignee, notAssignee, author, notAuthor, iteration := int64(31), int64(32), int64(33), int64(34), int64(37)
	details, confidential := true, false
	_, err := ListGroup(context.Background(), client, ListGroupInput{
		GroupID: "99",
		State:   "closed", Labels: []string{"l1", "l2"}, NotLabels: []string{"l3"},
		WithLabelsDetails: &details,
		Milestone:         "m1", NotMilestone: "m2",
		Scope: "all", Search: "s1", In: "title",
		AssigneeID: toolutil.StringOrInt(strconv.FormatInt(assignee, 10)), NotAssigneeID: &notAssignee,
		AssigneeUsername: "u1", NotAssigneeUsername: "u2",
		AuthorID: &author, NotAuthorID: &notAuthor,
		AuthorUsername: "u3", NotAuthorUsername: "u4",
		MyReactionEmoji: "e1",
		IIDs:            []int64{35, 36}, IssueType: "incident", IterationID: &iteration,
		Confidential: &confidential, DueDate: "week", OrderBy: "weight", Sort: "asc",
		CreatedAfter: "2026-01-01T00:00:00Z", CreatedBefore: "2026-02-02T00:00:00Z",
		UpdatedAfter: "2026-03-03T00:00:00Z", UpdatedBefore: "2026-04-04T00:00:00Z",
		Page: 3, PerPage: 7,
	})
	if err != nil {
		t.Fatalf("ListGroup() unexpected error: %v", err)
	}
	assertQuery(t, query, map[string]string{
		"state": "closed", "labels": "l1,l2", "not[labels]": "l3", "with_labels_details": "true",
		"milestone": "m1", "not[milestone]": "m2",
		"scope": "all", "search": "s1", "in": "title",
		"assignee_id": "31", "not[assignee_id]": "32", "assignee_username": "u1", "not[assignee_username]": "u2",
		"author_id": "33", "not[author_id]": "34", "author_username": "u3", "not[author_username]": "u4",
		"my_reaction_emoji": "e1",
		"iids[]":            "35,36", "issue_type": "incident", "iteration_id": "37",
		"confidential": "false", "due_date": "week", "order_by": "weight", "sort": "asc",
		"created_after": "2026-01-01T00:00:00Z", "created_before": "2026-02-02T00:00:00Z",
		"updated_after": "2026-03-03T00:00:00Z", "updated_before": "2026-04-04T00:00:00Z",
		"page": "3", "per_page": "7",
	})
}

// TestListAll_EveryFilter_ReachesItsOwnQueryParameter is the same check for
// the global listing. Swapping assignee_username with author_username and
// dropping updated_before both survived the suite.
func TestListAll_EveryFilter_ReachesItsOwnQueryParameter(t *testing.T) {
	client, query := listQueryFixture(t, pathGlobalIssues)
	assignee, notAssignee, author, notAuthor, iteration := int64(31), int64(32), int64(33), int64(34), int64(37)
	details, confidential := true, false
	_, err := ListAll(context.Background(), client, ListAllInput{
		State: "closed", Labels: []string{"l1", "l2"}, NotLabels: []string{"l3"},
		WithLabelsDetails: &details,
		Milestone:         "m1", NotMilestone: "m2",
		Scope: "all", Search: "s1", In: "title",
		AssigneeID: toolutil.StringOrInt(strconv.FormatInt(assignee, 10)), NotAssigneeID: &notAssignee,
		AssigneeUsername: "u1", NotAssigneeUsername: "u2",
		AuthorID: &author, NotAuthorID: &notAuthor,
		AuthorUsername: "u3", NotAuthorUsername: "u4",
		MyReactionEmoji: "e1",
		IIDs:            []int64{35, 36}, IssueType: "incident", IterationID: &iteration,
		Confidential: &confidential, DueDate: "week", OrderBy: "weight", Sort: "asc",
		CreatedAfter: "2026-01-01T00:00:00Z", CreatedBefore: "2026-02-02T00:00:00Z",
		UpdatedAfter: "2026-03-03T00:00:00Z", UpdatedBefore: "2026-04-04T00:00:00Z",
		Page: 3, PerPage: 7,
	})
	if err != nil {
		t.Fatalf("ListAll() unexpected error: %v", err)
	}
	assertQuery(t, query, map[string]string{
		"state": "closed", "labels": "l1,l2", "not[labels]": "l3", "with_labels_details": "true",
		"milestone": "m1", "not[milestone]": "m2",
		"scope": "all", "search": "s1", "in": "title",
		"assignee_id": "31", "not[assignee_id]": "32", "assignee_username": "u1", "not[assignee_username]": "u2",
		"author_id": "33", "not[author_id]": "34", "author_username": "u3", "not[author_username]": "u4",
		"my_reaction_emoji": "e1",
		"iids[]":            "35,36", "issue_type": "incident", "iteration_id": "37",
		"confidential": "false", "due_date": "week", "order_by": "weight", "sort": "asc",
		"created_after": "2026-01-01T00:00:00Z", "created_before": "2026-02-02T00:00:00Z",
		"updated_after": "2026-03-03T00:00:00Z", "updated_before": "2026-04-04T00:00:00Z",
		"page": "3", "per_page": "7",
	})
}

// TestList_DateFilters_EachReachesItsOwnQueryParameter checks the four date
// windows of the project listing, the one part of its query no other test
// read: every other filter is asserted by TestList_AdvancedFilters and its
// siblings, and these four were set by a test that discarded the request.
func TestList_DateFilters_EachReachesItsOwnQueryParameter(t *testing.T) {
	client, query := listQueryFixture(t, pathIssues)
	_, err := List(context.Background(), client, ListInput{
		ProjectID:    testProjectID,
		CreatedAfter: "2026-01-01T00:00:00Z", CreatedBefore: "2026-02-02T00:00:00Z",
		UpdatedAfter: "2026-03-03T00:00:00Z", UpdatedBefore: "2026-04-04T00:00:00Z",
	})
	if err != nil {
		t.Fatalf(fmtIssueListErr, err)
	}
	assertQuery(t, query, map[string]string{
		"created_after": "2026-01-01T00:00:00Z", "created_before": "2026-02-02T00:00:00Z",
		"updated_after": "2026-03-03T00:00:00Z", "updated_before": "2026-04-04T00:00:00Z",
	})
}

// ---------------------------------------------------------------------------
// The body a mutation builds
// ---------------------------------------------------------------------------.

// TestUpdate_LabelInputs_EachReachesItsOwnBodyKey checks that the three label
// inputs of an update, and the description and due date beside them, each
// arrive under their own key with the value the caller set.
//
// The only assertion on buildUpdateOpts' label options was that each was
// non-nil, which a swap of add_labels with remove_labels satisfies: the labels
// a caller asked to add would be removed and the ones to remove added.
func TestUpdate_LabelInputs_EachReachesItsOwnBodyKey(t *testing.T) {
	client, body := captureBody(t, http.MethodPut, pathIssue10, http.StatusOK, issueJSONMinimal)
	_, err := Update(context.Background(), client, UpdateInput{
		ProjectID: testProjectID, IssueIID: 10,
		Labels: []string{"keep", "also"}, AddLabels: []string{"added"}, RemoveLabels: []string{"gone"},
		Description: new("what changed"), DueDate: new("2026-05-06"),
	})
	if err != nil {
		t.Fatalf(fmtIssueUpdateErr, err)
	}
	for _, tt := range []struct{ key, want string }{
		{"labels", `"keep,also"`},
		{"add_labels", `"added"`},
		{"remove_labels", `"gone"`},
		{"description", `"what changed"`},
		{"due_date", `"2026-05-06"`},
	} {
		t.Run(tt.key, func(t *testing.T) {
			if got := encodedBodyValue(t, body, tt.key); got != tt.want {
				t.Errorf("update body %q = %s, want %s", tt.key, got, tt.want)
			}
		})
	}
}

// TestUpdate_ClearingValues_ReachTheBody holds each value that removes or
// zeroes a field of an issue to the request body, alone, so the body carries
// that key and no other. Each used to sit behind a guard that read "set" as
// "non-empty" or "positive": a weight of 0 sent nothing, which GitLab answers
// with "at least one parameter must be provided" when it is the only change,
// and an empty description, due date, assignee list or label list could not
// be sent at all, so the update reported success with the issue unchanged
// (issue 1297). YOLO mode stands for the confirmation an empty assignee list
// asks for, which TestUpdate_Removals_Ask holds.
func TestUpdate_ClearingValues_ReachTheBody(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	tests := []struct {
		name  string
		input UpdateInput
		want  map[string]string
	}{
		{"weight 0", UpdateInput{Weight: toolutil.NullableOf[int64](0)}, map[string]string{"weight": "0"}},
		{"weight 3", UpdateInput{Weight: toolutil.NullableOf[int64](3)}, map[string]string{"weight": "3"}},
		{"weight null", UpdateInput{Weight: toolutil.NullableNull[int64]()}, map[string]string{"weight": "null"}},
		{"description empty", UpdateInput{Description: new("")}, map[string]string{"description": `""`}},
		{"due_date empty", UpdateInput{DueDate: new("")}, map[string]string{"due_date": "null"}},
		{"start_date empty", UpdateInput{StartDate: new("")}, map[string]string{"start_date": "null"}},
		{"start_date set", UpdateInput{StartDate: new("2026-05-01")}, map[string]string{"start_date": `"2026-05-01"`}},
		{"severity", UpdateInput{Severity: "critical"}, map[string]string{"severity": `"critical"`}},
		{"milestone title", UpdateInput{Milestone: "v2.0"}, map[string]string{"milestone": `"v2.0"`}},
		{"assignee_ids empty", UpdateInput{AssigneeIDs: []int64{}}, map[string]string{"assignee_ids": "[]"}},
		{"labels empty", UpdateInput{Labels: []string{}}, map[string]string{"labels": `""`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, body := captureBody(t, http.MethodPut, pathIssue10, http.StatusOK, issueJSONMinimal)
			tt.input.ProjectID, tt.input.IssueIID = testProjectID, 10
			if _, err := Update(context.Background(), client, tt.input); err != nil {
				t.Fatalf(fmtIssueUpdateErr, err)
			}
			if len(body) != len(tt.want) {
				t.Errorf("update body = %v, want exactly the keys %v", body, tt.want)
			}
			for key, want := range tt.want {
				if got := encodedBodyValue(t, body, key); got != want {
					t.Errorf("update body %q = %s, want %s", key, got, want)
				}
			}
		})
	}
}

// TestUpdate_ClearingValuesThroughTheMetaDecoder_ReachTheBody drives the
// clearing values through toolutil.UnmarshalParams, the decoder the meta and
// dynamic routes use, so what a model writes reaches the body as well as what
// a Go caller builds.
func TestUpdate_ClearingValuesThroughTheMetaDecoder_ReachTheBody(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{
		"project_id": testProjectID, "issue_iid": 10,
		"weight": 0, "description": "", "due_date": "", "assignee_ids": []any{}, "labels": []any{},
	})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, body := captureBody(t, http.MethodPut, pathIssue10, http.StatusOK, issueJSONMinimal)
	if _, err = Update(context.Background(), client, input); err != nil {
		t.Fatalf(fmtIssueUpdateErr, err)
	}
	for key, want := range map[string]string{"weight": "0", "description": `""`, "due_date": "null", "assignee_ids": "[]", "labels": `""`} {
		t.Run(key, func(t *testing.T) {
			if got := encodedBodyValue(t, body, key); got != want {
				t.Errorf("update body %q = %s, want %s", key, got, want)
			}
		})
	}
}

// TestUpdate_ZeroReferences_ReachTheBody holds an assignee_id and an epic_id
// of 0 to the body, through toolutil.UnmarshalParams as every surface's
// arguments go. GitLab reads assignee_id 0 as unassigning everybody and an
// epic_id of 0 as taking the issue out of its epic, and the handler forwarded
// either only when it was not 0, so neither removal could be sent (issue
// 1306). YOLO mode stands for the confirmation both removals ask for.
func TestUpdate_ZeroReferences_ReachTheBody(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{
		"project_id": testProjectID, "issue_iid": 10, "assignee_id": 0, "epic_id": 0,
	})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, body := captureBody(t, http.MethodPut, pathIssue10, http.StatusOK, issueJSONMinimal)
	if _, err = Update(context.Background(), client, input); err != nil {
		t.Fatalf(fmtIssueUpdateErr, err)
	}
	if len(body) != 2 {
		t.Errorf("update body = %v, want exactly assignee_id and epic_id", body)
	}
	for _, key := range []string{"assignee_id", "epic_id"} {
		t.Run(key, func(t *testing.T) {
			if got := encodedBodyValue(t, body, key); got != "0" {
				t.Errorf("update body %q = %s, want 0", key, got)
			}
		})
	}
}

// TestUpdate_WeightNull_RemovesTheWeight holds the three answers a caller can
// give the weight to what reaches GitLab, through toolutil.UnmarshalParams as
// every surface's arguments go: null removes the weight and is sent as null,
// which is how GitLab removes one (client-go's ResetWeight writes it), 0 is a
// weight of its own and is sent as 0, and a weight left out sends no key. The
// schema has always offered null, and the handler read it as the field left
// out, so the update went out without it and the weight stayed (issue 1390).
func TestUpdate_WeightNull_RemovesTheWeight(t *testing.T) {
	tests := []struct {
		name   string
		params map[string]any
		want   map[string]string
	}{
		{"null alone", map[string]any{"weight": nil}, map[string]string{"weight": "null"}},
		{"null beside a title", map[string]any{"weight": nil, "title": "t"}, map[string]string{"weight": "null", "title": `"t"`}},
		{"zero", map[string]any{"weight": 0}, map[string]string{"weight": "0"}},
		{"a numeric string", map[string]any{"weight": "4"}, map[string]string{"weight": "4"}},
		{"left out", map[string]any{"title": "t"}, map[string]string{"title": `"t"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]any{"project_id": testProjectID, "issue_iid": 10}
			maps.Copy(params, tt.params)
			input, err := toolutil.UnmarshalParams[UpdateInput](params)
			if err != nil {
				t.Fatalf("UnmarshalParams() error: %v", err)
			}
			client, body := captureBody(t, http.MethodPut, pathIssue10, http.StatusOK, issueJSONMinimal)
			if _, err = Update(context.Background(), client, input); err != nil {
				t.Fatalf(fmtIssueUpdateErr, err)
			}
			if len(body) != len(tt.want) {
				t.Errorf("update body = %v, want exactly the keys %v", body, tt.want)
			}
			for key, want := range tt.want {
				if got := encodedBodyValue(t, body, key); got != want {
					t.Errorf("update body %q = %s, want %s", key, got, want)
				}
			}
		})
	}
}

// TestCreateAndUpdate_NegativeWeight_IsRefusedBeforeAnyRequest holds a weight
// below 0 to a refusal naming the field, on create and on update, before any
// request is made: GitLab refuses it as well, and saying so here costs no
// round trip.
func TestCreateAndUpdate_NegativeWeight_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, createErr := Create(context.Background(), client, CreateInput{ProjectID: testProjectID, Title: testIssueTitle, Weight: new(int64(-1))})
	_, updateErr := Update(context.Background(), client, UpdateInput{ProjectID: testProjectID, IssueIID: 10, Weight: toolutil.NullableOf[int64](-1)})
	for name, err := range map[string]error{"create": createErr, "update": updateErr} {
		t.Run(name, func(t *testing.T) {
			if err == nil || !strings.Contains(err.Error(), "weight") || !strings.Contains(err.Error(), "-1") {
				t.Errorf("%s error = %v, want a refusal naming weight and quoting -1", name, err)
			}
		})
	}
}

// TestCreate_WeightZero_ReachesTheBody holds a weight of 0 on create to the
// body, which a plain int64 behind a "> 0" guard could not send.
func TestCreate_WeightZero_ReachesTheBody(t *testing.T) {
	client, body := captureCreateBody(t)
	if _, err := Create(context.Background(), client, CreateInput{ProjectID: testProjectID, Title: testIssueTitle, Weight: new(int64(0))}); err != nil {
		t.Fatalf(fmtCreateErr, err)
	}
	if got := encodedBodyValue(t, body, "weight"); got != "0" {
		t.Errorf("create body weight = %s, want 0", got)
	}
}

// TestReorder_Anchor_ReachesTheBodyKeyItWasGivenUnder checks that the issue a
// reorder is anchored to arrives under the key the caller chose and under no
// other: the two are the same type and neither success test read the body
// (one decoded it and looked at nothing), so swapping them moved every issue
// to the wrong side unnoticed.
func TestReorder_Anchor_ReachesTheBodyKeyItWasGivenUnder(t *testing.T) {
	anchor := int64(57)
	for _, tt := range []struct {
		name    string
		input   ReorderInput
		want    string
		notSent string
	}{
		{"after", ReorderInput{ProjectID: testProjectID, IssueIID: 10, MoveAfterID: &anchor}, "move_after_id", "move_before_id"},
		{"before", ReorderInput{ProjectID: testProjectID, IssueIID: 10, MoveBeforeID: &anchor}, "move_before_id", "move_after_id"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client, body := captureBody(t, http.MethodPut, pathReorder, http.StatusOK, issueJSONMinimal)
			if _, err := Reorder(context.Background(), client, tt.input); err != nil {
				t.Fatalf("Reorder() unexpected error: %v", err)
			}
			if got := encodedBodyValue(t, body, tt.want); got != "57" {
				t.Errorf("reorder body %q = %s, want 57", tt.want, got)
			}
			if _, present := body[tt.notSent]; present {
				t.Errorf("reorder body carries %q = %v for an anchor given as %s", tt.notSent, body[tt.notSent], tt.want)
			}
		})
	}
}

// TestMove_TargetProject_ReachesTheBody checks that the project an issue is
// moved to is what the request names: the option struct has one field and
// dropping it left every move test green, since each asserted only the
// canned issue that came back.
func TestMove_TargetProject_ReachesTheBody(t *testing.T) {
	client, body := captureBody(t, http.MethodPost, pathMove, http.StatusOK, issueJSONMinimal)
	if _, err := Move(context.Background(), client, MoveInput{ProjectID: testProjectID, IssueIID: 10, ToProjectID: 314}); err != nil {
		t.Fatalf("Move() unexpected error: %v", err)
	}
	if got := encodedBodyValue(t, body, "to_project_id"); got != "314" {
		t.Errorf("move body to_project_id = %s, want 314", got)
	}
}

// TestSetTimeEstimate_Duration_ReachesTheBody checks that the estimate a
// caller sets is what GitLab is sent. Its add-spent-time sibling reads the
// body; this one asserted only the canned stats coming back, so an empty
// option struct passed.
func TestSetTimeEstimate_Duration_ReachesTheBody(t *testing.T) {
	client, body := captureBody(t, http.MethodPost, pathIssue10+"/time_estimate", http.StatusOK, timeStatsJSONCov)
	if _, err := SetTimeEstimate(context.Background(), client, SetTimeEstimateInput{ProjectID: testProjectID, IssueIID: 10, Duration: "3h30m"}); err != nil {
		t.Fatalf("SetTimeEstimate() unexpected error: %v", err)
	}
	if got := encodedBodyValue(t, body, "duration"); got != `"3h30m"` {
		t.Errorf("time_estimate body duration = %s, want \"3h30m\"", got)
	}
}

// TestGetAndList_Weight_IsPublishedAsGitLabSendsIt holds the weight an issue
// is answered with to the weight the output publishes, on a read of one issue
// and of a page: GitLab's 0 is a weight and publishes as 0, its null is an
// issue without one and publishes no key, and 3 publishes as 3. client-go
// decodes the weight into an int64, so 0 and null both read as 0, and the
// output tagged it omitempty, so a weight of 0 vanished from every answer and
// read as no weight at all (issue 1390). The weight is read off the captured
// answer instead, as a pointer.
func TestGetAndList_Weight_IsPublishedAsGitLabSendsIt(t *testing.T) {
	tests := []struct {
		name string
		sent string
		want string
	}{
		{"zero", `"weight":0,`, "0"},
		{"null", `"weight":null,`, ""},
		{"absent", ``, ""},
		{"three", `"weight":3,`, "3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issue := `{"id":1,"iid":10,"title":"t",` + tt.sent + `"labels":[],"assignees":[]}`
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case pathIssue10:
					testutil.RespondJSON(w, http.StatusOK, issue)
				case pathIssues:
					testutil.RespondJSON(w, http.StatusOK, "["+issue+"]")
				default:
					http.NotFound(w, r)
				}
			}))
			got, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
			if err != nil {
				t.Fatalf(fmtIssueGetErr, err)
			}
			if weight := publishedKey(t, got, "weight"); weight != tt.want {
				t.Errorf("get publishes weight %q, want %q", weight, tt.want)
			}
			page, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
			if err != nil {
				t.Fatalf("List() error: %v", err)
			}
			if len(page.Issues) != 1 {
				t.Fatalf("List() = %d issues, want 1", len(page.Issues))
			}
			if weight := publishedKey(t, page.Issues[0], "weight"); weight != tt.want {
				t.Errorf("list publishes weight %q, want %q", weight, tt.want)
			}
		})
	}
}

// publishedKey marshals an output as a client receives it and returns one
// key's JSON, or "" when the key is not published.
func publishedKey(t *testing.T, output any, key string) string {
	t.Helper()
	raw, err := json.Marshal(output)
	if err != nil {
		t.Fatalf("marshal the output: %v", err)
	}
	var published map[string]json.RawMessage
	if err = json.Unmarshal(raw, &published); err != nil {
		t.Fatalf("decode the published output: %v", err)
	}
	return string(published[key])
}

// ---------------------------------------------------------------------------
// The scalars a converter copies
// ---------------------------------------------------------------------------.

// TestGet_EveryScalar_LandsOnItsOwnField reads an issue whose every scalar
// carries a value no other key carries and holds each output field to the key
// it came from.
//
// The converter is a block of assignments with no branch in it, and the
// populated fixture used before shared values across fields or left them
// unasserted: swapping upvotes with downvotes, created_at with updated_at, and
// dropping health_status all left the suite green.
func TestGet_EveryScalar_LandsOnItsOwnField(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathIssue10 {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{
			"id":101,"iid":10,"title":"Title 103","description":"Body 104",
			"state":"closed","health_status":"at_risk","project_id":105,
			"created_at":"2026-01-06T00:00:00Z","updated_at":"2026-02-07T00:00:00Z","closed_at":"2026-03-08T00:00:00Z",
			"due_date":"2026-04-09","moved_to_id":106,"upvotes":107,"downvotes":108,
			"web_url":"https://gitlab.example.com/i/109","weight":110,"issue_type":"incident",
			"user_notes_count":111,"merge_requests_count":112,"epic_issue_id":113,
			"service_desk_reply_to":"reply-114@example.com","labels":[],"assignees":[]
		}`)
	}))
	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf(fmtIssueGetErr, err)
	}
	for _, tt := range []struct {
		name string
		got  any
		want any
	}{
		{"id", out.ID, int64(101)},
		{"iid", out.IID, int64(10)},
		{"title", out.Title, "Title 103"},
		{"description", out.Description, "Body 104"},
		{"state", out.State, "closed"},
		{"health_status", out.HealthStatus, "at_risk"},
		{"project_id", out.ProjectID, int64(105)},
		{"created_at", out.CreatedAt, "2026-01-06T00:00:00Z"},
		{"updated_at", out.UpdatedAt, "2026-02-07T00:00:00Z"},
		{"closed_at", out.ClosedAt, "2026-03-08T00:00:00Z"},
		{"due_date", out.DueDate, "2026-04-09"},
		{"moved_to_id", out.MovedToID, int64(106)},
		{"upvotes", out.Upvotes, int64(107)},
		{"downvotes", out.Downvotes, int64(108)},
		{"web_url", out.WebURL, "https://gitlab.example.com/i/109"},
		{"weight", *out.Weight, int64(110)},
		{"issue_type", out.IssueType, "incident"},
		{"user_notes_count", out.UserNotesCount, int64(111)},
		{"merge_requests_count", out.MergeRequestCount, int64(112)},
		{"epic_issue_id", out.EpicIssueID, int64(113)},
		{"service_desk_reply_to", out.ServiceDeskReplyTo, "reply-114@example.com"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("%s = %v, want %v", tt.name, tt.got, tt.want)
			}
		})
	}
}

// TestGet_OneFlagAtATime_MovesOnlyItsOwnKey reads an issue with one of its
// three flags set and holds the whole output row to the all-false row with
// that one key flipped, since a fixture setting all three cannot tell a swap
// of confidential and discussion_locked from the right answer.
func TestGet_OneFlagAtATime_MovesOnlyItsOwnKey(t *testing.T) {
	readIssue := func(t *testing.T, flags string) string {
		t.Helper()
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != pathIssue10 {
				http.NotFound(w, r)
				return
			}
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"iid":10,"labels":[],"assignees":[]`+flags+`}`)
		}))
		out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, IssueIID: 10})
		if err != nil {
			t.Fatalf(fmtIssueGetErr, err)
		}
		encoded, err := json.Marshal(out)
		if err != nil {
			t.Fatalf("marshal the issue: %v", err)
		}
		return string(encoded)
	}
	allFalse := readIssue(t, "")
	for _, key := range []string{"confidential", "discussion_locked", "subscribed"} {
		t.Run(key, func(t *testing.T) {
			want := strings.Replace(allFalse, `"`+key+`":false`, `"`+key+`":true`, 1)
			if want == allFalse {
				t.Fatalf("the all-false row carries no %q key, so this case asserts nothing", key)
			}
			if got := readIssue(t, `,"`+key+`":true`); got != want {
				t.Errorf("setting %s produced\n got %s\nwant %s", key, got, want)
			}
		})
	}
}

// TestGetParticipants_EveryField_LandsOnItsOwnField holds each field of a
// participant to the key it came from, with four distinct values, because the
// success test asserted the username alone and a converter reading web_url
// into name passed it.
func TestGetParticipants_EveryField_LandsOnItsOwnField(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathIssue10+"/participants" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"id":201,"username":"handle-202","name":"Name 203","web_url":"https://gitlab.example.com/u/204"}]`)
	}))
	out, err := GetParticipants(context.Background(), client, ParticipantsInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("GetParticipants() unexpected error: %v", err)
	}
	want := ParticipantOutput{ID: 201, Username: "handle-202", Name: "Name 203", WebURL: "https://gitlab.example.com/u/204"}
	if len(out.Participants) != 1 || out.Participants[0] != want {
		t.Errorf("Participants = %+v, want [%+v]", out.Participants, want)
	}
}

// TestCreateTodo_EveryField_LandsOnItsOwnField holds each field of the to-do a
// create answers with to the key it came from, all eight distinct. The success
// test asserted four of them, and target_type and body are both strings the
// converter could read from each other without failing it.
func TestCreateTodo_EveryField_LandsOnItsOwnField(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != pathCreateTodo {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusCreated, `{"id":301,"action_name":"assigned","target_type":"Issue",
			"target":{"title":"Target 302","web_url":"https://gitlab.example.com/t/target-web-url"},
			"target_url":"https://gitlab.example.com/t/303",
			"author":{"id":305,"username":"author306","public_email":"a307@example.com","name":"Author 308",
				"state":"blocked","locked":true,"avatar_url":"https://gitlab.example.com/a/309","web_url":"https://gitlab.example.com/u/310"},
			"body":"Body 304","state":"done","created_at":"2026-05-06T07:08:09Z","updated_at":"2026-06-07T08:09:10Z"}`)
	}))
	out, err := CreateTodo(context.Background(), client, CreateTodoInput{ProjectID: testProjectID, IssueIID: 10})
	if err != nil {
		t.Fatalf("CreateTodo() unexpected error: %v", err)
	}
	want := TodoOutput{
		ID: 301, ActionName: "assigned", TargetType: "Issue",
		TargetTitle: "Target 302", TargetURL: "https://gitlab.example.com/t/303",
		Author: &toolutil.UserBasicOutput{
			ID: 305, Username: "author306", PublicEmail: "a307@example.com", Name: "Author 308",
			State: "blocked", Locked: true, AvatarURL: "https://gitlab.example.com/a/309", WebURL: "https://gitlab.example.com/u/310",
		},
		Body: "Body 304", State: "done", CreatedAt: "2026-05-06T07:08:09Z", UpdatedAt: "2026-06-07T08:09:10Z",
	}
	got, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal the to-do: %v", err)
	}
	expected, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("marshal the expected to-do: %v", err)
	}
	if string(got) != string(expected) {
		t.Errorf("CreateTodo() = %s, want %s", got, expected)
	}
}

// ---------------------------------------------------------------------------
// The remedy each status picks
// ---------------------------------------------------------------------------.

// TestStatusHints_EachStatusPicksItsOwnRemedy drives every handler that keys a
// hint on an HTTP status through the status that picks it, and holds the error
// to a fragment only that hint carries; then through a status no branch names,
// and holds the error to carrying no suggestion at all.
//
// Neither gate can see these branches: an IsHTTPStatus call carries no operator
// gremlins mutates, and gobco cannot instrument this package. Five of the
// remedies were already held, Create at 422 and the three 400s by
// TestIssueValidationStatusHintErrors and Move at 404 by TestMove_NotFound;
// every other error-path test answered 403 to a handler whose one special case
// is 404, or asserted only that an error came back, which a handler with the
// branch deleted produces just the same.
//
// TestListAll_Unauthorized_PointsAtTheTokenAlone holds what the ListAll remedy
// must not say, which this table cannot.
func TestStatusHints_EachStatusPicksItsOwnRemedy(t *testing.T) {
	afterID := int64(1)
	get := GetInput{ProjectID: testProjectID, IssueIID: 10}
	for _, tt := range []struct {
		name   string
		status int
		hint   string
		call   func(context.Context, *gitlabclient.Client) error
	}{
		{"Create/404", http.StatusNotFound, "at least Reporter role", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Create(ctx, c, CreateInput{ProjectID: testProjectID, Title: testIssueTitle})
			return err
		}},
		{"Create/422", http.StatusUnprocessableEntity, "referenced labels, assignee_ids and milestone_id", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Create(ctx, c, CreateInput{ProjectID: testProjectID, Title: testIssueTitle})
			return err
		}},
		{"Get/404", http.StatusNotFound, "use issue.list to see existing issues", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Get(ctx, c, get)
			return err
		}},
		{"List/404", http.StatusNotFound, "Issues must be enabled", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := List(ctx, c, ListInput{ProjectID: testProjectID})
			return err
		}},
		{"Update/404", http.StatusNotFound, "Use issue.list to check available issues", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Update(ctx, c, UpdateInput{ProjectID: testProjectID, IssueIID: 10, Title: "x"})
			return err
		}},
		{"Delete/403", http.StatusForbidden, "only project owners or administrators", func(ctx context.Context, c *gitlabclient.Client) error {
			return Delete(ctx, c, DeleteInput{ProjectID: testProjectID, IssueIID: 10})
		}},
		{"ListGroup/404", http.StatusNotFound, "verify the group exists", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListGroup(ctx, c, ListGroupInput{GroupID: "99"})
			return err
		}},
		{"ListAll/401", http.StatusUnauthorized, "has not been revoked", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListAll(ctx, c, ListAllInput{})
			return err
		}},
		{"GetByID/404", http.StatusNotFound, "issue_id is the global database ID", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetByID(ctx, c, GetByIDInput{IssueID: 10})
			return err
		}},
		{"Reorder/400", http.StatusBadRequest, "exactly one of move_after_id or move_before_id", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Reorder(ctx, c, ReorderInput{ProjectID: testProjectID, IssueIID: 10, MoveAfterID: &afterID})
			return err
		}},
		{"Reorder/404", http.StatusNotFound, hintVerifyIssue, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Reorder(ctx, c, ReorderInput{ProjectID: testProjectID, IssueIID: 10, MoveAfterID: &afterID})
			return err
		}},
		{"Move/404", http.StatusNotFound, "target project not found", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Move(ctx, c, MoveInput{ProjectID: testProjectID, IssueIID: 10, ToProjectID: 99})
			return err
		}},
		{"Move/400", http.StatusBadRequest, "target project not found", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Move(ctx, c, MoveInput{ProjectID: testProjectID, IssueIID: 10, ToProjectID: 99})
			return err
		}},
		{"Subscribe/404", http.StatusNotFound, hintConfirmIssueExists, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Subscribe(ctx, c, SubscribeInput{ProjectID: testProjectID, IssueIID: 10})
			return err
		}},
		{"Unsubscribe/404", http.StatusNotFound, hintConfirmIssueExists, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Unsubscribe(ctx, c, UnsubscribeInput{ProjectID: testProjectID, IssueIID: 10})
			return err
		}},
		{"CreateTodo/404", http.StatusNotFound, hintConfirmIssueExists, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateTodo(ctx, c, CreateTodoInput{ProjectID: testProjectID, IssueIID: 10})
			return err
		}},
		{"SetTimeEstimate/400", http.StatusBadRequest, "'3h30m', '1w2d', or '45m'", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SetTimeEstimate(ctx, c, SetTimeEstimateInput{ProjectID: testProjectID, IssueIID: 10, Duration: "1"})
			return err
		}},
		{"ResetTimeEstimate/404", http.StatusNotFound, hintVerifyIssue, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ResetTimeEstimate(ctx, c, get)
			return err
		}},
		{"AddSpentTime/400", http.StatusBadRequest, "'1h', '30m', or '1w2d'", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := AddSpentTime(ctx, c, AddSpentTimeInput{ProjectID: testProjectID, IssueIID: 10, Duration: "1"})
			return err
		}},
		{"ResetSpentTime/404", http.StatusNotFound, hintVerifyIssue, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ResetSpentTime(ctx, c, get)
			return err
		}},
		{"GetTimeStats/404", http.StatusNotFound, hintVerifyIssue, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetTimeStats(ctx, c, get)
			return err
		}},
		{"GetParticipants/404", http.StatusNotFound, hintVerifyIssue, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetParticipants(ctx, c, ParticipantsInput{ProjectID: get.ProjectID, IssueIID: get.IssueIID})
			return err
		}},
		{"ListMRsClosing/404", http.StatusNotFound, "only MRs that include 'Closes #N'", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListMRsClosing(ctx, c, ListMRsClosingInput{ProjectID: testProjectID, IssueIID: 10})
			return err
		}},
		{"ListMRsRelated/404", http.StatusNotFound, "broader than 'closing'", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListMRsRelated(ctx, c, ListMRsRelatedInput{ProjectID: testProjectID, IssueIID: 10})
			return err
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			answer := func(status int) *gitlabclient.Client {
				return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, status, `{"message":"refused"}`)
				}))
			}
			err := tt.call(context.Background(), answer(tt.status))
			if err == nil {
				t.Fatalf("expected an error at %d, got nil", tt.status)
			}
			if !strings.Contains(err.Error(), "Suggestion: ") || !strings.Contains(err.Error(), tt.hint) {
				t.Errorf("at %d error = %q, want the remedy %q", tt.status, err.Error(), tt.hint)
			}
			err = tt.call(context.Background(), answer(http.StatusTeapot))
			if err == nil {
				t.Fatal("expected an error at 418, got nil")
			}
			if strings.Contains(err.Error(), "Suggestion: ") {
				t.Errorf("at 418 error = %q, want no remedy for a status no branch names", err.Error())
			}
		})
	}
}

// TestListAll_Unauthorized_PointsAtTheTokenAlone holds the remedy a refused
// global listing carries to what GitLab's route does. It offered
// scope=created_by_me "to narrow", which is the scope GET /issues already
// answers with when none is sent (issue 1172), and no scope is a remedy for a
// 401 there: the route demands a user only when scope is not all, and the API
// guard refuses a token it cannot use whatever the scope. So the hint names
// the token and offers neither a scope nor a narrowing.
func TestListAll_Unauthorized_PointsAtTheTokenAlone(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnauthorized, `{"message":"401 Unauthorized"}`)
	}))
	_, err := ListAll(t.Context(), client, ListAllInput{})
	if err == nil {
		t.Fatal("ListAll() error = nil, want the 401 reported")
	}
	if !strings.Contains(err.Error(), "has not been revoked") {
		t.Errorf("ListAll() error = %q, want it to send the reader to the token", err)
	}
	if strings.Contains(err.Error(), "scope=") {
		t.Errorf("ListAll() error = %q, offers a scope as the remedy for a refused token", err)
	}
	if strings.Contains(err.Error(), "narrow") {
		t.Errorf("ListAll() error = %q, offers a narrowing as the remedy for a refused token", err)
	}
}

// scopeAllRefusedJSON is the body GitLab.com answers GET /issues?scope=all
// with for a caller the feature flag restrict_global_issues_scope_all is
// enabled for, byte for byte as the issue 1779 report recorded it.
const scopeAllRefusedJSON = "{\"message\":\"400 Bad request - `scope=all` is not supported on this endpoint. Use `created_by_me` or `assigned_to_me`, or query a specific group or project.\"}"

// TestListAll_ScopeAllRefused_NamesWhatGitLabComAccepts holds the global
// listing's answer to GitLab.com's refusal of scope=all to the scopes and the
// lists that answer there (issue 1779). The usage recommended scope=all for a
// cross-project overview, so on GitLab.com that advice could lead to a 400
// whose only remedy was GitLab's own sentence. The hint is shown only once
// GitLab.com has refused, so it says that it refused, and that the restriction
// is one GitLab.com rolls out per user. It also says that the group list,
// like this one, leaves out the issues of archived projects, so a model does
// not read its answer as every issue the caller can see in the group.
//
// The hint is keyed on the sentence and not on the status, since GitLab answers
// 400 for any parameter it cannot read: a 400 that says something else carries
// no hint, and neither does any other status.
func TestListAll_ScopeAllRefused_NamesWhatGitLabComAccepts(t *testing.T) {
	remedies := []string{"GitLab.com refused scope=all", "rolling out per user", "scope=created_by_me", "scope=assigned_to_me", "issue.list_group", "issue.list,", "issues of archived projects"}
	for _, tt := range []struct {
		name     string
		status   int
		body     string
		wantHint bool
	}{
		{"GitLab.com's refusal", http.StatusBadRequest, scopeAllRefusedJSON, true},
		{"another 400", http.StatusBadRequest, `{"message":"400 Bad request - scope does not have a valid value"}`, false},
		{"the sentence under another status", http.StatusUnprocessableEntity, scopeAllRefusedJSON, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertQueryParam(t, r, "scope", "all")
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := ListAll(t.Context(), client, ListAllInput{Scope: "all"})
			if err == nil {
				t.Fatal("ListAll() error = nil, want the refusal reported")
			}
			msg := err.Error()
			if !strings.HasPrefix(msg, "issueListAll: ") {
				t.Errorf("ListAll() error = %q, want it to name the operation", msg)
			}
			if got := strings.Contains(msg, "Suggestion: "); got != tt.wantHint {
				t.Fatalf("ListAll() error = %q, carries a hint = %v, want %v", msg, got, tt.wantHint)
			}
			for _, remedy := range remedies {
				if got := strings.Contains(msg, remedy); got != tt.wantHint {
					t.Errorf("ListAll() error = %q, names %q = %v, want %v", msg, remedy, got, tt.wantHint)
				}
			}
		})
	}
}

// TestList_KeysetPage_FollowsTheNextPageToken verifies that a project's issue
// list, which GitLab pages by cursor under keyset pagination, can be followed
// past its first page: the first page publishes the next link as
// next_page_token, and the call that hands it back sends the cursor it names
// (issue 1165). Before, has_more read false on a page with a successor and
// the token reached GitLab as a page_token it does not read.
func TestList_KeysetPage_FollowsTheNextPageToken(t *testing.T) {
	listing := &testutil.KeysetListing{
		Path: "/api/v4/projects/42/issues", Param: "cursor", Value: "eyJpZCI6IjIifQ",
		First:  `[{"id":1,"iid":1,"title":"a"},{"id":2,"iid":2,"title":"b"}]`,
		Second: `[{"id":3,"iid":3,"title":"c"}]`,
	}
	client := testutil.NewTestClient(t, listing)
	testutil.FollowKeyset(t, listing, func(token string) (testutil.KeysetPage, error) {
		out, err := List(t.Context(), client, ListInput{
			ProjectID:  "42",
			Pagination: "keyset",
			PageToken:  token,
		})
		return testutil.KeysetPage{Token: out.Pagination.NextPageToken, HasMore: out.Pagination.HasMore, Rows: len(out.Issues)}, err
	})
}

// TestList_KeysetPage_FiltersSentAgain_ReachGitLabInOneForm verifies that a
// caller who sends a listing's label filters again beside the page_token, as
// the usual call does, still reaches the second page. GitLab writes an Array
// parameter into its next link in Rack's bracket form (labels[]=bug), while
// client-go sends the same filter comma-separated under the bare name; with
// the link applied over the request both forms went out, and Rack refuses
// such a query with 400 before the API runs. The link is now the whole query
// of the call that carries it back.
func TestList_KeysetPage_FiltersSentAgain_ReachGitLabInOneForm(t *testing.T) {
	listing := &testutil.KeysetListing{
		Path: "/api/v4/projects/42/issues", Param: "cursor", Value: "eyJpZCI6IjIifQ",
		First:  `[{"id":1,"iid":1,"title":"a"},{"id":2,"iid":2,"title":"b"}]`,
		Second: `[{"id":3,"iid":3,"title":"c"}]`,
		Arrays: []string{"labels", "not[labels]"},
	}
	client := testutil.NewTestClient(t, listing)
	testutil.FollowKeyset(t, listing, func(token string) (testutil.KeysetPage, error) {
		out, err := List(t.Context(), client, ListInput{
			ProjectID:  "42",
			Labels:     []string{"bug", "x"},
			NotLabels:  []string{"wontfix"},
			Pagination: "keyset",
			PageToken:  token,
		})
		return testutil.KeysetPage{Token: out.Pagination.NextPageToken, HasMore: out.Pagination.HasMore, Rows: len(out.Issues)}, err
	})
}

// TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest verifies
// that creating and updating an issue refuse a description that carries a
// quick action the guard asks about, before any request, naming what the line
// does and how to proceed ([toolutil.ConfirmQuickActions]). GitLab runs such
// a line when it saves the description, so the edit would move the issue
// unasked, which issue.move asks about.
func TestWrites_TextWithAQuickActionThatAsks_IsRefusedBeforeAnyRequest(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	text := "Steps to reproduce.\n/move group/app"
	writes := map[string]func() error{
		"create": func() error {
			_, err := Create(t.Context(), client, CreateInput{ProjectID: "42", Title: "t", Description: text})
			return err
		},
		"update": func() error {
			_, err := Update(t.Context(), client, UpdateInput{ProjectID: "42", IssueIID: 7, Description: &text})
			return err
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			err := write()
			if err == nil || !strings.Contains(err.Error(), "moves the item to another project or group (`/move group/app`)") || !strings.Contains(err.Error(), "confirm=true") {
				t.Errorf("%s error = %v, want the refusal that asks about the quick action", name, err)
			}
		})
	}
}

// TestIssue_EmbeddedUsers_ArePublishedWhole pins that the author and
// assignees of an issue, which GitLab renders with UserBasic, carry the
// public_email and locked client-go's BasicUser does not model, on the get,
// the list and a page converted by [ToBasicOutputs] alike, and that the users
// of a merge request closing or related to an issue carry them too, with the
// bot MergeRequestAuthor adds on the author alone.
func TestIssue_EmbeddedUsers_ArePublishedWhole(t *testing.T) {
	user := testutil.EmbeddedUserJSON
	issue := `{"id":1,"iid":1,"project_id":42,"author":` + user + `,"assignees":[` + user + `]}`
	mr := `[{"id":3,"iid":3,"project_id":42,"author":` + user + `,"assignees":[` + user + `],"reviewers":[` + user + `]}]`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects/42/issues/1":
			testutil.RespondJSON(w, http.StatusOK, issue)
		case "/api/v4/projects/42/issues":
			testutil.RespondJSON(w, http.StatusOK, "["+issue+"]")
		case "/api/v4/projects/42/issues/1/closed_by", "/api/v4/projects/42/issues/1/related_merge_requests":
			testutil.RespondJSON(w, http.StatusOK, mr)
		default:
			http.NotFound(w, r)
		}
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "get", Users: 2, Call: func() (any, error) { return Get(t.Context(), client, GetInput{ProjectID: "42", IssueIID: 1}) }},
		{Name: "list", Users: 2, Call: func() (any, error) { return List(t.Context(), client, ListInput{ProjectID: "42"}) }},
		{Name: "basic outputs", Users: 2, Call: func() (any, error) {
			ctx, captured := gitlabclient.WithResponseCapture(t.Context())
			list, _, err := client.GL().Issues.ListProjectIssues("42", nil, gl.WithContext(ctx))
			if err != nil {
				return nil, err
			}
			return ToBasicOutputs(list, captured)
		}},
		{Name: "merge requests closing", Users: 3, Bots: 1, Call: func() (any, error) {
			return ListMRsClosing(t.Context(), client, ListMRsClosingInput{ProjectID: "42", IssueIID: 1})
		}},
		{Name: "merge requests related", Users: 3, Bots: 1, Call: func() (any, error) {
			return ListMRsRelated(t.Context(), client, ListMRsRelatedInput{ProjectID: "42", IssueIID: 1})
		}},
	})
}
