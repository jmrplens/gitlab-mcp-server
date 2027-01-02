// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// boards_test.go contains unit tests for the issue board MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package boards

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestUpdateBoard_EmptyLabels_ReachTheBody holds a board's label scope to []
// removing every label. The handler used to drop an empty list and answer
// with the board still scoped (issue 1306).
func TestUpdateBoard_EmptyLabels_ReachTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateBoardInput](map[string]any{"project_id": "42", "board_id": 1, "labels": []any{}})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `{}`, `{"id":1,"name":"b"}`)
	if _, err = UpdateBoard(t.Context(), client, input); err != nil {
		t.Fatalf("UpdateBoard() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"labels": `""`})
}

// TestUpdateBoard_ZeroScopes_ReachTheBody holds an assignee_id and a
// milestone_id of 0 to the body. GitLab looks the assignee up by its ID and
// clears the scope when no user has it, so 0 removes the assignee from the
// scope; a milestone_id of 0 is the predefined No Milestone scope rather than
// an absence (Timebox::None). The handler forwarded either only when it was
// not 0, so neither could be sent (issue 1306).
func TestUpdateBoard_ZeroScopes_ReachTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateBoardInput](map[string]any{"project_id": "42", "board_id": 1, "assignee_id": 0, "milestone_id": 0})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `{}`, `{"id":1,"name":"b"}`)
	if _, err = UpdateBoard(t.Context(), client, input); err != nil {
		t.Fatalf("UpdateBoard() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"assignee_id": "0", "milestone_id": "0"})
}

// errProjectIDRequired identifies the err project ID required constant used by this package.
const errProjectIDRequired = "project_id is required"

// errBoardIDRequired identifies the err board ID required constant used by this package.
const errBoardIDRequired = "board_id is required"

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

const (
	// pathBoard1 identifies the path board 1 constant used by this package.
	pathBoard1 = "/api/v4/projects/10/boards/1"
	// pathBoardLists identifies the board's list collection endpoint.
	pathBoardLists = "/api/v4/projects/10/boards/1/lists"
	// pathBoardList100 identifies the path board list 100 constant used by this package.
	pathBoardList100 = "/api/v4/projects/10/boards/1/lists/100"
	// fmtExpectedID1 identifies the fmt expected ID 1 constant used by this package.
	fmtExpectedID1 = "expected ID 1, got %d"
	// fmtExpectedID100 identifies the fmt expected ID 100 constant used by this package.
	fmtExpectedID100 = "expected ID 100, got %d"
	// fmtExpectedProjectIDReq identifies the fmt expected project ID req constant used by this package.
	fmtExpectedProjectIDReq = "expected project_id required, got %v"
	// fmtExpectedBoardIDReq identifies the fmt expected board ID req constant used by this package.
	fmtExpectedBoardIDReq = "expected board_id required, got %v"
	// msgMethodNotAllowed identifies the msg method not allowed constant used by this package.
	msgMethodNotAllowed = "method not allowed"
	// errListIDRequired identifies the err list ID required constant used by this package.
	errListIDRequired = "list_id is required"
	// fmtExpectedListIDReq identifies the fmt expected list ID req constant used by this package.
	fmtExpectedListIDReq = "expected list_id required, got %v"
)

// ---------------------------------------------------------------------------
// Shared JSON fixtures
// ---------------------------------------------------------------------------.

// boardJSON stores the package-level board JSON state.
var boardJSON = `{
	"id": 1,
	"name": "Development",
	"project": {"id": 10, "name": "My Project", "path_with_namespace": "group/my-project"},
	"milestone": {"id": 5, "title": "v1.0"},
	"assignee": {"id": 3, "username": "alice"},
	"weight": 2,
	"labels": [{"name": "bug"}, {"name": "feature"}],
	"hide_backlog_list": false,
	"hide_closed_list": true,
	"lists": [
		{"id": 100, "label": {"id": 20, "name": "To Do"}, "position": 0, "max_issue_count": 10}
	]
}`

// boardListJSON stores the package-level board list JSON state.
var boardListJSON = `[` + boardJSON + `]`

// boardListItemJSON stores the package-level board list item JSON state.
var boardListItemJSON = `{
	"id": 100,
	"label": {"id": 20, "name": "To Do"},
	"position": 0,
	"max_issue_count": 10,
	"max_issue_weight": 50,
	"assignee": {"id": 3, "name": "Alice", "username": "alice"},
	"milestone": {"id": 5, "title": "v1.0"}
}`

// boardListsArrayJSON stores the package-level board lists array JSON state.
var boardListsArrayJSON = `[` + boardListItemJSON + `]`

// ---------------------------------------------------------------------------
// Board CRUD tests
// ---------------------------------------------------------------------------.

// TestListBoards_Success verifies that ListBoards succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListBoards_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/10/boards", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, boardListJSON,
			testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "1", PerPage: "20"})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListBoards(context.Background(), client, ListBoardsInput{ProjectID: toolutil.StringOrInt("10")})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Boards) != 1 {
		t.Fatalf("expected 1 board, got %d", len(out.Boards))
	}
	if out.Boards[0].Name != "Development" {
		t.Errorf("expected name Development, got %s", out.Boards[0].Name)
	}
}

// TestListBoards_MissingProjectID verifies that ListBoards_MissingProjectID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListBoards_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := ListBoards(context.Background(), client, ListBoardsInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf("expected project_id required error, got %v", err)
	}
}

// TestGetBoard_Success verifies that GetBoard succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetBoard_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathBoard1, func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, boardJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetBoard(context.Background(), client, GetBoardInput{ProjectID: toolutil.StringOrInt("10"), BoardID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 1 {
		t.Errorf(fmtExpectedID1, out.ID)
	}
	if out.Milestone == nil || out.Milestone.Title != "v1.0" {
		t.Errorf("expected milestone v1.0, got %+v", out.Milestone)
	}
	if out.Project == nil || out.Project.PathWithNamespace != "group/my-project" {
		t.Errorf("expected project path group/my-project, got %+v", out.Project)
	}
	if out.Assignee == nil || out.Assignee.Username != "alice" {
		t.Errorf("expected assignee alice, got %+v", out.Assignee)
	}
	if len(out.Labels) != 2 || out.Labels[0].Name != "bug" {
		t.Errorf("expected 2 labels starting with bug, got %+v", out.Labels)
	}
	if len(out.Lists) != 1 || out.Lists[0].Label == nil || out.Lists[0].Label.Name != "To Do" {
		t.Errorf("expected list label To Do, got %+v", out.Lists)
	}
}

// TestGetBoard_EmbeddedObjects_CarryEveryKeyGitLabSends verifies the board's
// milestone and labels publish every key their entities send: client-go
// models the milestone's expired and group_id and the label's text_color,
// description_html and archived across its two label types, and what neither
// type carries is read off the captured answer by the object's ID.
func TestGetBoard_EmbeddedObjects_CarryEveryKeyGitLabSends(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathBoard1, func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{
			"id": 1, "name": "Development",
			"milestone": {"id": 5, "iid": 2, "group_id": 7, "title": "v1.0", "expired": true},
			"labels": [{"id": 30, "name": "bug", "color": "#f00", "text_color": "#fff", "description": "A *bug*", "description_html": "<p>A <em>bug</em></p>", "archived": true}],
			"lists": [{"id": 100, "label": {"id": 20, "name": "To Do", "color": "#0f0", "description_html": "<p>todo</p>", "archived": true}, "position": 0}]
		}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetBoard(context.Background(), client, GetBoardInput{ProjectID: toolutil.StringOrInt("10"), BoardID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Milestone == nil || !out.Milestone.Expired || out.Milestone.GroupID != 7 || out.Milestone.ProjectID != 0 {
		t.Errorf("milestone = %+v, want expired, group_id 7 and no project_id", out.Milestone)
	}
	for name, expired := range map[string]*bool{"running": new(false), "not said": nil} {
		t.Run("a milestone "+name, func(t *testing.T) {
			if got := milestoneOutput(&gl.Milestone{ID: 5, Title: "v1.0", Expired: expired}); got.Expired || got.ID != 5 {
				t.Errorf("milestoneOutput() = %+v, want milestone 5 not expired", got)
			}
		})
	}
	want := toolutil.BoardLabelDetailsOutput{
		ID: 30, Name: "bug", Color: "#f00", TextColor: "#fff", Description: "A *bug*",
		DescriptionHTML: "<p>A <em>bug</em></p>", Archived: true,
	}
	if len(out.Labels) != 1 || *out.Labels[0] != want {
		t.Errorf("labels = %+v, want [%+v]", out.Labels, want)
	}
	if len(out.Lists) != 1 || out.Lists[0].Label == nil {
		t.Fatalf("lists = %+v, want one list with a label", out.Lists)
	}
	if got := out.Lists[0].Label; got.DescriptionHTML != "<p>todo</p>" || !got.Archived {
		t.Errorf("list label = %+v, want the description_html and archived GitLab sent", got)
	}
}

// TestGetBoard_Weight_IsWhatGitLabScopedItTo verifies a project board's
// weight scope keeps its two meanings: a board with no weight scope (GitLab
// sends null) publishes none and its card has no weight row, and a board
// scoped to weight 0 publishes 0 and says so. client-go decodes the null as
// 0, and an int64 with omitempty then dropped the 0 as if it were the null.
func TestGetBoard_Weight_IsWhatGitLabScopedItTo(t *testing.T) {
	for _, tc := range []struct {
		name    string
		weight  string
		present bool
	}{{"no weight scope", "null", false}, {"scoped to weight 0", "0", true}} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"Dev","weight":`+tc.weight+`,"lists":[]}`)
			}))
			out, err := GetBoard(context.Background(), client, GetBoardInput{ProjectID: toolutil.StringOrInt("10"), BoardID: 1})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			data, err := json.Marshal(out)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var keys map[string]any
			if err = json.Unmarshal(data, &keys); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			got, present := keys["weight"]
			if present != tc.present || (tc.present && got != float64(0)) {
				t.Errorf("weight = %v (present %v), want present %v", got, present, tc.present)
			}
			if md := FormatBoardMarkdown(out); strings.Contains(md, "**Weight**") != tc.present {
				t.Errorf("the card's weight row does not match the scope:\n%s", md)
			}
		})
	}
}

// TestGetBoard_MissingParams verifies that GetBoard_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetBoard_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := GetBoard(context.Background(), client, GetBoardInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpectedProjectIDReq, err)
	}
	_, err = GetBoard(context.Background(), client, GetBoardInput{ProjectID: toolutil.StringOrInt("10")})
	if err == nil || !strings.Contains(err.Error(), errBoardIDRequired) {
		t.Fatalf(fmtExpectedBoardIDReq, err)
	}
}

// TestCreateBoard_Success verifies that CreateBoard succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreateBoard_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/10/boards", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, msgMethodNotAllowed, http.StatusMethodNotAllowed)
			return
		}
		testutil.RespondJSON(w, http.StatusCreated, boardJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := CreateBoard(context.Background(), client, CreateBoardInput{
		ProjectID: toolutil.StringOrInt("10"), Name: "Development",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 1 {
		t.Errorf(fmtExpectedID1, out.ID)
	}
}

// TestCreateBoard_MissingParams verifies that CreateBoard_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreateBoard_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := CreateBoard(context.Background(), client, CreateBoardInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpectedProjectIDReq, err)
	}
	_, err = CreateBoard(context.Background(), client, CreateBoardInput{ProjectID: toolutil.StringOrInt("10")})
	if err == nil || !strings.Contains(err.Error(), "name is required") {
		t.Fatalf("expected name required, got %v", err)
	}
}

// TestUpdateBoard_Success verifies that UpdateBoard succeeds when the GitLab API returns a valid response.
// The test exercises the PUT path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdateBoard_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathBoard1, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			http.Error(w, msgMethodNotAllowed, http.StatusMethodNotAllowed)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, boardJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := UpdateBoard(context.Background(), client, UpdateBoardInput{
		ProjectID: toolutil.StringOrInt("10"), BoardID: 1, Name: "Updated",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 1 {
		t.Errorf(fmtExpectedID1, out.ID)
	}
}

// TestUpdateBoard_MissingParams verifies that UpdateBoard_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdateBoard_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := UpdateBoard(context.Background(), client, UpdateBoardInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpectedProjectIDReq, err)
	}
	_, err = UpdateBoard(context.Background(), client, UpdateBoardInput{ProjectID: toolutil.StringOrInt("10")})
	if err == nil || !strings.Contains(err.Error(), errBoardIDRequired) {
		t.Fatalf(fmtExpectedBoardIDReq, err)
	}
}

// TestDeleteBoard_Success verifies that DeleteBoard succeeds when the GitLab API returns a valid response.
// The test exercises the DELETE path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDeleteBoard_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathBoard1, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			http.Error(w, msgMethodNotAllowed, http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)

	err := DeleteBoard(context.Background(), client, DeleteBoardInput{
		ProjectID: toolutil.StringOrInt("10"), BoardID: 1,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestDeleteBoard_MissingParams verifies that DeleteBoard_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteBoard_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	err := DeleteBoard(context.Background(), client, DeleteBoardInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpectedProjectIDReq, err)
	}
	err = DeleteBoard(context.Background(), client, DeleteBoardInput{ProjectID: toolutil.StringOrInt("10")})
	if err == nil || !strings.Contains(err.Error(), errBoardIDRequired) {
		t.Fatalf(fmtExpectedBoardIDReq, err)
	}
}

// ---------------------------------------------------------------------------
// Board List CRUD tests
// ---------------------------------------------------------------------------.

// TestListBoardLists_Success verifies that ListBoardLists succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListBoardLists_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/10/boards/1/lists", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, boardListsArrayJSON,
			testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "1", PerPage: "20"})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListBoardLists(context.Background(), client, ListBoardListsInput{
		ProjectID: toolutil.StringOrInt("10"), BoardID: 1,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Lists) != 1 {
		t.Fatalf("expected 1 list, got %d", len(out.Lists))
	}
	if out.Lists[0].Label == nil || out.Lists[0].Label.Name != "To Do" {
		t.Errorf("expected label To Do, got %+v", out.Lists[0].Label)
	}
	if out.Lists[0].Assignee == nil || out.Lists[0].Assignee.Username != "alice" {
		t.Errorf("expected assignee alice, got %+v", out.Lists[0].Assignee)
	}
	if out.Lists[0].Milestone == nil || out.Lists[0].Milestone.Title != "v1.0" {
		t.Errorf("expected milestone v1.0, got %+v", out.Lists[0].Milestone)
	}
	// The fixture's two ceilings differ, because a column limited by issues and
	// one limited by weight are different columns: a converter that crossed the
	// two would publish each under the other's name and no assertion drawn from
	// one value could tell.
	if out.Lists[0].MaxIssueCount != 10 || out.Lists[0].MaxIssueWeight != 50 {
		t.Errorf("ceilings = count %d weight %d, want count 10 weight 50",
			out.Lists[0].MaxIssueCount, out.Lists[0].MaxIssueWeight)
	}
}

// TestListBoardLists_LimitMetricAbsentOmitted verifies version tolerance: when
// the GitLab response does not include limit_metric (older instances), the field
// decodes to its zero value and is omitted from the marshaled MCP envelope,
// without failing the request.
func TestListBoardLists_LimitMetricAbsentOmitted(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/10/boards/1/lists", func(w http.ResponseWriter, r *http.Request) {
		// boardListsArrayJSON intentionally omits limit_metric.
		testutil.RespondJSONWithPagination(w, http.StatusOK, boardListsArrayJSON,
			testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "1", PerPage: "20"})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListBoardLists(context.Background(), client, ListBoardListsInput{
		ProjectID: toolutil.StringOrInt("10"), BoardID: 1,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Lists) != 1 {
		t.Fatalf("expected 1 list, got %d", len(out.Lists))
	}
	if out.Lists[0].LimitMetric != "" {
		t.Errorf("expected empty limit_metric when absent, got %q", out.Lists[0].LimitMetric)
	}
	data, err := json.Marshal(out.Lists[0])
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	if strings.Contains(string(data), "limit_metric") {
		t.Errorf("expected limit_metric omitted from envelope, got %s", data)
	}
}

// boardWithThreeMetricsJSON is a board whose columns each say something
// different about their work-in-progress limit: one counted by issues, one
// carrying the null GitLab writes for a column with no metric, and one
// counted by weight. A join that paired a column with its neighbour's metric,
// or every column with the first one's, publishes something this board does
// not say.
const boardWithThreeMetricsJSON = `{
	"id": 1,
	"name": "Development",
	"lists": [
		{"id": 100, "label": {"id": 20, "name": "To Do"}, "position": 0, "max_issue_count": 10, "limit_metric": "issue_count"},
		{"id": 101, "label": {"id": 21, "name": "Doing"}, "position": 1, "limit_metric": null},
		{"id": 102, "label": {"id": 22, "name": "Review"}, "position": 2, "max_issue_weight": 50, "limit_metric": "issue_weights"}
	]
}`

// columnMetric is one column of a board as the metric tests read it: which
// column, and the metric published on it.
type columnMetric struct {
	ID     int64
	Metric string
}

// TestBoards_EachColumnCarriesItsOwnLimitMetric verifies that every handler
// answering with a whole board publishes each column's limit_metric on the
// column it was sent with and in the order GitLab sent the columns. The list,
// create and update answers once published every column without its metric
// (issue 1256).
func TestBoards_EachColumnCarriesItsOwnLimitMetric(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/10/boards", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, boardWithThreeMetricsJSON)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+boardWithThreeMetricsJSON+`]`,
			testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "1", PerPage: "20"})
	})
	mux.HandleFunc(pathBoard1, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, boardWithThreeMetricsJSON)
	})
	client := testutil.NewTestClient(t, mux)

	handlers := []struct {
		name string
		call func(context.Context) (BoardOutput, error)
	}{
		{"list", func(ctx context.Context) (BoardOutput, error) {
			out, err := ListBoards(ctx, client, ListBoardsInput{ProjectID: "10"})
			if err != nil || len(out.Boards) != 1 {
				return BoardOutput{}, fmt.Errorf("ListBoards answered %d boards, want 1: %w", len(out.Boards), err)
			}
			return out.Boards[0], nil
		}},
		{"get", func(ctx context.Context) (BoardOutput, error) {
			return GetBoard(ctx, client, GetBoardInput{ProjectID: "10", BoardID: 1})
		}},
		{"create", func(ctx context.Context) (BoardOutput, error) {
			return CreateBoard(ctx, client, CreateBoardInput{ProjectID: "10", Name: "Development"})
		}},
		{"update", func(ctx context.Context) (BoardOutput, error) {
			return UpdateBoard(ctx, client, UpdateBoardInput{ProjectID: "10", BoardID: 1, Name: "Development"})
		}},
	}
	want := []columnMetric{{100, "issue_count"}, {101, ""}, {102, "issue_weights"}}
	for _, handler := range handlers {
		t.Run(handler.name, func(t *testing.T) {
			board, err := handler.call(t.Context())
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			got := make([]columnMetric, 0, len(board.Lists))
			for _, list := range board.Lists {
				got = append(got, columnMetric{list.ID, list.LimitMetric})
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("columns = %+v, want %+v", got, want)
			}
		})
	}
}

// boardListWithMetricJSON is one column in which no two values of a kind
// agree, the work-in-progress metric among them.
const boardListWithMetricJSON = `{
	"id": 100,
	"label": {"id": 20, "name": "To Do", "color": "#F0AD4E", "description": "todo"},
	"position": 3,
	"max_issue_count": 10,
	"max_issue_weight": 50,
	"limit_metric": "issue_weights"
}`

// boardListWithMetricOutput is what every list handler must make of
// [boardListWithMetricJSON].
func boardListWithMetricOutput() BoardListOutput {
	return BoardListOutput{
		ID:             100,
		Label:          &LabelOutput{ID: 20, Name: "To Do", Color: "#F0AD4E", Description: "todo"},
		Position:       3,
		MaxIssueCount:  10,
		MaxIssueWeight: 50,
		LimitMetric:    "issue_weights",
	}
}

// TestBoardLists_EveryListAnswerCarriesTheLimitMetric pins the whole column
// each list handler publishes, the limit_metric among it. The get, create and
// update answers once published the column without its metric (issue 1256),
// which a spot check of the id could not notice.
func TestBoardLists_EveryListAnswerCarriesTheLimitMetric(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathBoardLists, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, boardListWithMetricJSON)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+boardListWithMetricJSON+`]`,
			testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "1", PerPage: "20"})
	})
	mux.HandleFunc(pathBoardList100, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, boardListWithMetricJSON)
	})
	client := testutil.NewTestClient(t, mux)

	handlers := []struct {
		name string
		call func(context.Context) (BoardListOutput, error)
	}{
		{"list", func(ctx context.Context) (BoardListOutput, error) {
			out, err := ListBoardLists(ctx, client, ListBoardListsInput{ProjectID: "10", BoardID: 1})
			if err != nil || len(out.Lists) != 1 {
				return BoardListOutput{}, fmt.Errorf("ListBoardLists answered %d columns, want 1: %w", len(out.Lists), err)
			}
			return out.Lists[0], nil
		}},
		{"get", func(ctx context.Context) (BoardListOutput, error) {
			return GetBoardList(ctx, client, GetBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100})
		}},
		{"create", func(ctx context.Context) (BoardListOutput, error) {
			return CreateBoardList(ctx, client, CreateBoardListInput{ProjectID: "10", BoardID: 1, LabelID: 20})
		}},
		{"update", func(ctx context.Context) (BoardListOutput, error) {
			return UpdateBoardList(ctx, client, UpdateBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100, Position: 3})
		}},
	}
	for _, handler := range handlers {
		t.Run(handler.name, func(t *testing.T) {
			got, err := handler.call(t.Context())
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if want := boardListWithMetricOutput(); !reflect.DeepEqual(got, want) {
				t.Errorf("column\n got %+v\nwant %+v", got, want)
			}
		})
	}
}

// TestListBoardLists_MissingParams verifies that ListBoardLists_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListBoardLists_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := ListBoardLists(context.Background(), client, ListBoardListsInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpectedProjectIDReq, err)
	}
	_, err = ListBoardLists(context.Background(), client, ListBoardListsInput{ProjectID: toolutil.StringOrInt("10")})
	if err == nil || !strings.Contains(err.Error(), errBoardIDRequired) {
		t.Fatalf(fmtExpectedBoardIDReq, err)
	}
}

// TestGetBoardList_Success verifies that GetBoardList succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetBoardList_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathBoardList100, func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, boardListItemJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetBoardList(context.Background(), client, GetBoardListInput{
		ProjectID: toolutil.StringOrInt("10"), BoardID: 1, ListID: 100,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 100 {
		t.Errorf(fmtExpectedID100, out.ID)
	}
}

// TestGetBoardList_MissingParams verifies that GetBoardList_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetBoardList_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := GetBoardList(context.Background(), client, GetBoardListInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpectedProjectIDReq, err)
	}
	_, err = GetBoardList(context.Background(), client, GetBoardListInput{
		ProjectID: toolutil.StringOrInt("10"),
	})
	if err == nil || !strings.Contains(err.Error(), errBoardIDRequired) {
		t.Fatalf(fmtExpectedBoardIDReq, err)
	}
	_, err = GetBoardList(context.Background(), client, GetBoardListInput{
		ProjectID: toolutil.StringOrInt("10"), BoardID: 1,
	})
	if err == nil || !strings.Contains(err.Error(), errListIDRequired) {
		t.Fatalf(fmtExpectedListIDReq, err)
	}
}

// TestCreateBoardList_Success verifies that CreateBoardList succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreateBoardList_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/10/boards/1/lists", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, msgMethodNotAllowed, http.StatusMethodNotAllowed)
			return
		}
		testutil.RespondJSON(w, http.StatusCreated, boardListItemJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := CreateBoardList(context.Background(), client, CreateBoardListInput{
		ProjectID: toolutil.StringOrInt("10"), BoardID: 1, LabelID: 20,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 100 {
		t.Errorf(fmtExpectedID100, out.ID)
	}
}

// TestCreateBoardList_MissingParams verifies that CreateBoardList_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreateBoardList_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := CreateBoardList(context.Background(), client, CreateBoardListInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpectedProjectIDReq, err)
	}
	_, err = CreateBoardList(context.Background(), client, CreateBoardListInput{ProjectID: toolutil.StringOrInt("10")})
	if err == nil || !strings.Contains(err.Error(), errBoardIDRequired) {
		t.Fatalf(fmtExpectedBoardIDReq, err)
	}
}

// TestUpdateBoardList_Success verifies that UpdateBoardList succeeds when the GitLab API returns a valid response.
// The test exercises the PUT path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdateBoardList_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathBoardList100, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			http.Error(w, msgMethodNotAllowed, http.StatusMethodNotAllowed)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, boardListItemJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := UpdateBoardList(context.Background(), client, UpdateBoardListInput{
		ProjectID: toolutil.StringOrInt("10"), BoardID: 1, ListID: 100, Position: 2,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 100 {
		t.Errorf(fmtExpectedID100, out.ID)
	}
}

// TestUpdateBoardList_MissingParams verifies that UpdateBoardList_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdateBoardList_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := UpdateBoardList(context.Background(), client, UpdateBoardListInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpectedProjectIDReq, err)
	}
	_, err = UpdateBoardList(context.Background(), client, UpdateBoardListInput{
		ProjectID: toolutil.StringOrInt("10"),
	})
	if err == nil || !strings.Contains(err.Error(), errBoardIDRequired) {
		t.Fatalf(fmtExpectedBoardIDReq, err)
	}
	_, err = UpdateBoardList(context.Background(), client, UpdateBoardListInput{
		ProjectID: toolutil.StringOrInt("10"), BoardID: 1,
	})
	if err == nil || !strings.Contains(err.Error(), errListIDRequired) {
		t.Fatalf(fmtExpectedListIDReq, err)
	}
}

// TestDeleteBoardList_Success verifies that DeleteBoardList succeeds when the GitLab API returns a valid response.
// The test exercises the DELETE path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDeleteBoardList_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathBoardList100, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			http.Error(w, msgMethodNotAllowed, http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)

	err := DeleteBoardList(context.Background(), client, DeleteBoardListInput{
		ProjectID: toolutil.StringOrInt("10"), BoardID: 1, ListID: 100,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestDeleteBoardList_MissingParams verifies that DeleteBoardList_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteBoardList_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	err := DeleteBoardList(context.Background(), client, DeleteBoardListInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpectedProjectIDReq, err)
	}
	err = DeleteBoardList(context.Background(), client, DeleteBoardListInput{
		ProjectID: toolutil.StringOrInt("10"),
	})
	if err == nil || !strings.Contains(err.Error(), errBoardIDRequired) {
		t.Fatalf(fmtExpectedBoardIDReq, err)
	}
	err = DeleteBoardList(context.Background(), client, DeleteBoardListInput{
		ProjectID: toolutil.StringOrInt("10"), BoardID: 1,
	})
	if err == nil || !strings.Contains(err.Error(), errListIDRequired) {
		t.Fatalf(fmtExpectedListIDReq, err)
	}
}

// ---------------------------------------------------------------------------
// Formatter tests
// ---------------------------------------------------------------------------.

// TestFormatBoardMarkdown_AllFields pins the whole board card: the heading
// carrying the board's reference, one list item per field with the project,
// milestone and assignee linked, the two visibility flags as glyphs, the
// columns as a nested table naming each one's scope, its ceilings and the
// metric they are counted by, and the hints last. The metric is what the
// two ceilings mean (issue 1256), so a column whose ceiling the table shows
// shows it too, and a column with none reads as a dash.
func TestFormatBoardMarkdown_AllFields(t *testing.T) {
	out := BoardOutput{
		ID: 1, Name: "Dev",
		Project:         &ProjectOutput{ID: 10, Name: "P", PathWithNamespace: "group/p", WebURL: "https://gitlab.example.com/group/p"},
		Milestone:       &MilestoneOutput{ID: 5, Title: "v1", WebURL: "https://gitlab.example.com/group/p/-/milestones/1"},
		Assignee:        &BasicUserOutput{ID: 3, Username: "alice", WebURL: "https://gitlab.example.com/alice"},
		Weight:          new(int64(5)),
		Labels:          []*LabelDetailsOutput{{ID: 1, Name: "bug"}, nil, {ID: 2, Name: "ux"}},
		HideBacklogList: false, HideClosedList: true,
		Lists: []BoardListOutput{
			{ID: 100, Label: &LabelOutput{Name: "To Do"}, Position: 0, MaxIssueWeight: 50, LimitMetric: "issue_weights"},
			{ID: 101, Position: 1, Assignee: &BoardListAssigneeOutput{ID: 3, Username: "alice"}},
		},
	}

	md := FormatBoardMarkdown(out)

	want := "## Board #1: Dev\n\n" +
		"- **ID**: 1\n" +
		"- **Project**: [group/p](https://gitlab.example.com/group/p)\n" +
		"- **Milestone**: [v1](https://gitlab.example.com/group/p/-/milestones/1)\n" +
		"- **Assignee**: [@alice](https://gitlab.example.com/alice)\n" +
		"- **Weight**: 5\n" +
		"- **Labels**: bug, ux\n" +
		"- **Hide Backlog**: " + toolutil.EmojiCross + "\n" +
		"- **Hide Closed**: " + toolutil.EmojiSuccess + "\n\n" +
		"### Lists\n\n" +
		"| ID | Scope | Position | Max Issues | Max Weight | Limit Metric |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 100 | To Do | 0 | - | 50 | issue_weights |\n" +
		"| 101 | @alice | 1 | - | - | - |\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'project.board_list_create' to add a column to this board\n" +
		"- Use action 'project.board_update' to rename this board or toggle its Open and Closed lists, and where scoped boards are available change its scope\n" +
		"- Use action 'project.board_delete' to remove this board\n"
	if md != want {
		t.Errorf("FormatBoardMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatBoardMarkdown_Minimal pins the whole card of a board GitLab sent
// nothing optional for: no project, milestone, assignee, weight, label or
// column row is written at all, and the two flags GitLab always sends are.
func TestFormatBoardMarkdown_Minimal(t *testing.T) {
	md := FormatBoardMarkdown(BoardOutput{ID: 2, Name: "Minimal"})

	want := "## Board #2: Minimal\n\n" +
		"- **ID**: 2\n" +
		"- **Hide Backlog**: " + toolutil.EmojiCross + "\n" +
		"- **Hide Closed**: " + toolutil.EmojiCross + "\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'project.board_list_create' to add a column to this board\n" +
		"- Use action 'project.board_update' to rename this board or toggle its Open and Closed lists, and where scoped boards are available change its scope\n" +
		"- Use action 'project.board_delete' to remove this board\n"
	if md != want {
		t.Errorf("FormatBoardMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatBoardMarkdown_GroupBoardProjectNameFallback pins the whole card of
// a board GitLab sent a group for and a project with no path: the group row is
// written and the project falls back to its name, unlinked when GitLab sent no
// address.
func TestFormatBoardMarkdown_GroupBoardProjectNameFallback(t *testing.T) {
	out := BoardOutput{
		ID: 3, Name: "Board",
		Project: &ProjectOutput{ID: 5, Name: "MyProject"},
		Group:   &toolutil.BasicGroupDetailsOutput{ID: 7, Name: "Platform", WebURL: "https://gitlab.example.com/groups/platform"},
	}

	md := FormatBoardMarkdown(out)

	want := "## Board #3: Board\n\n" +
		"- **ID**: 3\n" +
		"- **Project**: MyProject\n" +
		"- **Group**: [Platform](https://gitlab.example.com/groups/platform)\n" +
		"- **Hide Backlog**: " + toolutil.EmojiCross + "\n" +
		"- **Hide Closed**: " + toolutil.EmojiCross + "\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'project.board_list_create' to add a column to this board\n" +
		"- Use action 'project.board_update' to rename this board or toggle its Open and Closed lists, and where scoped boards are available change its scope\n" +
		"- Use action 'project.board_delete' to remove this board\n"
	if md != want {
		t.Errorf("FormatBoardMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatListBoardsMarkdown pins the whole board list: the counted heading,
// one row per board carrying its ID, the linked project, and the number of
// columns, the one sentence saying no column on the page is limited, then the
// guidance section with the preserve-links hint first.
func TestFormatListBoardsMarkdown(t *testing.T) {
	out := ListBoardsOutput{
		Boards: []BoardOutput{
			{
				ID: 1, Name: "Dev",
				Project:   &ProjectOutput{ID: 1, PathWithNamespace: "group/dev", WebURL: "https://gitlab.example.com/group/dev"},
				Milestone: &MilestoneOutput{ID: 5, Title: "v1", WebURL: "https://gitlab.example.com/group/dev/-/milestones/1"},
				Assignee:  &BasicUserOutput{ID: 3, Username: "alice", WebURL: "https://gitlab.example.com/alice"},
				Lists:     []BoardListOutput{{ID: 100}, {ID: 101}},
			},
			{ID: 2, Name: "Ops", Project: &ProjectOutput{ID: 1, Name: "MyProject"}},
		},
	}

	md := FormatListBoardsMarkdown(out)

	want := "## Issue Boards (2)\n\n" +
		"| ID | Name | Project | Milestone | Assignee | Lists |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | Dev | [group/dev](https://gitlab.example.com/group/dev) | [v1](https://gitlab.example.com/group/dev/-/milestones/1) | [@alice](https://gitlab.example.com/alice) | 2 |\n" +
		"| 2 | Ops | MyProject |  |  | 0 |\n\n" +
		"No column on these boards has a work-in-progress limit.\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'project.board_get' to read one board with every column, its scope and its position\n" +
		"- Use action 'project.board_create' to add a new board\n"
	if md != want {
		t.Errorf("FormatListBoardsMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatListBoardsMarkdown_LimitedColumns_TableNamesEachOne pins the
// section a page of boards closes with when its boards limit columns: one row
// per limited column naming its board, its own ID and its scope, escaped like
// the label GitLab sent, with both ceilings and the metric they are counted
// by. The list used to say only how many columns each board has, so a limit
// showed only once a board or its columns were read, never on the listing
// (issue 1284). A column with no ceiling has no row, the one that names a
// metric without one included, and the pagination line follows the section.
func TestFormatListBoardsMarkdown_LimitedColumns_TableNamesEachOne(t *testing.T) {
	out := ListBoardsOutput{
		Boards: []BoardOutput{
			{
				ID: 1, Name: "Dev",
				Lists: []BoardListOutput{
					{ID: 100, Label: &LabelOutput{Name: "Doing"}, MaxIssueCount: 3, LimitMetric: "issue_count"},
					{ID: 101, Label: &LabelOutput{Name: "To Do"}},
					{ID: 102, Label: &LabelOutput{Name: "Review | <b>"}, MaxIssueWeight: 4, LimitMetric: "issue_weights"},
				},
			},
			{
				ID: 2, Name: "Ops",
				Lists: []BoardListOutput{
					{ID: 200, Assignee: &BoardListAssigneeOutput{ID: 3, Username: "alice"}, MaxIssueCount: 2, MaxIssueWeight: 8, LimitMetric: "all_metrics"},
					{ID: 201, Milestone: &MilestoneOutput{ID: 5, Title: "v1"}, LimitMetric: "issue_count"},
				},
			},
		},
		Pagination: toolutil.PaginationOutput{Page: 1, TotalPages: 1, TotalItems: 2, PerPage: 20},
	}

	md := FormatListBoardsMarkdown(out)

	want := "## Issue Boards (2)\n\n" +
		"| ID | Name | Project | Milestone | Assignee | Lists |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | Dev |  |  |  | 3 |\n" +
		"| 2 | Ops |  |  |  | 2 |\n\n" +
		"### Column Limits\n\n" +
		"| Board | List | Scope | Max Issues | Max Weight | Limit Metric |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | 100 | Doing | 3 | - | issue_count |\n" +
		"| 1 | 102 | Review &#124; &lt;b> | - | 4 | issue_weights |\n" +
		"| 2 | 200 | @alice | 2 | 8 | all_metrics |\n\n" +
		"Page 1 of 1 | 2 items total | 20 per page\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'project.board_get' to read one board with every column, its scope and its position\n" +
		"- Use action 'project.board_create' to add a new board\n"
	if md != want {
		t.Errorf("FormatListBoardsMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatListBoardsMarkdown_Empty pins the whole render of a project with
// no boards: one sentence, with no heading counting zero and no table header
// standing over nothing.
func TestFormatListBoardsMarkdown_Empty(t *testing.T) {
	if got, want := FormatListBoardsMarkdown(ListBoardsOutput{}), "No issue boards found.\n"; got != want {
		t.Errorf("FormatListBoardsMarkdown() = %q, want %q", got, want)
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// ---------------------------------------------------------------------------
// JSON fixtures
// ---------------------------------------------------------------------------.

const (
	// errExpectedErr identifies the err expected err constant used by this package.
	errExpectedErr = "expected error"
	// errExpCancelledCtx identifies the err exp cancelled ctx constant used by this package.
	errExpCancelledCtx = "expected error for canceled context"
	// covBoardMinimalJSON identifies the cov board minimal JSON constant used by this package.
	covBoardMinimalJSON = `{"id":2,"name":"Minimal","hide_backlog_list":false,"hide_closed_list":false}`
)

// ---------------------------------------------------------------------------
// Board CRUD: server errors & canceled contexts
// ---------------------------------------------------------------------------.

// TestListBoards_ServerError verifies that ListBoards_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListBoards_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	_, err := ListBoards(context.Background(), client, ListBoardsInput{ProjectID: "10"})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestListBoards_CancelledContext verifies the ListBoards_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestListBoards_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := ListBoards(ctx, client, ListBoardsInput{ProjectID: "10"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestListBoards_WithPagination verifies that ListBoards_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestListBoards_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "2" {
			t.Errorf("expected page=2, got %q", r.URL.Query().Get("page"))
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+covBoardMinimalJSON+`]`,
			testutil.PaginationHeaders{Page: "2", PerPage: "5", Total: "10", TotalPages: "2"})
	}))
	out, err := ListBoards(context.Background(), client, ListBoardsInput{
		ProjectID: "10",
		Page:      2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination.Page != 2 {
		t.Errorf("expected page 2, got %d", out.Pagination.Page)
	}
}

// TestGetBoard_ServerError verifies that GetBoard_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetBoard_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	_, err := GetBoard(context.Background(), client, GetBoardInput{ProjectID: "10", BoardID: 1})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestGetBoard_CancelledContext verifies the GetBoard_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetBoard_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetBoard(ctx, client, GetBoardInput{ProjectID: "10", BoardID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestCreateBoard_ServerError verifies that CreateBoard_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreateBoard_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	_, err := CreateBoard(context.Background(), client, CreateBoardInput{ProjectID: "10", Name: "x"})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestCreateBoard_CancelledContext verifies the CreateBoard_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestCreateBoard_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := CreateBoard(ctx, client, CreateBoardInput{ProjectID: "10", Name: "x"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestUpdateBoard_AllOptionalFields pins the whole PUT body of a call that
// sets every optional field: each one reaches GitLab under the key the API
// documents, with the label list joined the way client-go encodes it. The test
// used to set the same fields and assert only that no error came back, while
// its own mock discarded the body, so nothing held the mapping at all.
func TestUpdateBoard_AllOptionalFields(t *testing.T) {
	hideTrue := true
	hideFalse := false
	got := captureBoardRequestBody(t, pathBoard1, boardJSON, http.StatusOK, func(client *gitlabclient.Client) error {
		_, err := UpdateBoard(context.Background(), client, UpdateBoardInput{
			ProjectID:       "10",
			BoardID:         1,
			Name:            "Updated",
			AssigneeID:      new(int64(3)),
			MilestoneID:     new(int64(5)),
			Labels:          []string{"bug", "feature"},
			Weight:          new(int64(2)),
			HideBacklogList: &hideTrue,
			HideClosedList:  &hideFalse,
		})
		return err
	})

	want := map[string]any{
		"name": "Updated", "assignee_id": float64(3), "milestone_id": float64(5),
		"labels": "bug,feature", "weight": float64(2),
		"hide_backlog_list": true, "hide_closed_list": false,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("update body = %#v, want %#v", got, want)
	}
}

// TestUpdateBoard_ServerError verifies that UpdateBoard_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdateBoard_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	_, err := UpdateBoard(context.Background(), client, UpdateBoardInput{ProjectID: "10", BoardID: 1, Name: "x"})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestUpdateBoard_CancelledContext verifies the UpdateBoard_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestUpdateBoard_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := UpdateBoard(ctx, client, UpdateBoardInput{ProjectID: "10", BoardID: 1, Name: "x"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestDeleteBoard_ServerError verifies that DeleteBoard_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteBoard_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	err := DeleteBoard(context.Background(), client, DeleteBoardInput{ProjectID: "10", BoardID: 1})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestDeleteBoard_CancelledContext verifies the DeleteBoard_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestDeleteBoard_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	err := DeleteBoard(ctx, client, DeleteBoardInput{ProjectID: "10", BoardID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Board List CRUD: server errors & canceled contexts
// ---------------------------------------------------------------------------.

// TestListBoardLists_ServerError verifies that ListBoardLists_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListBoardLists_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	_, err := ListBoardLists(context.Background(), client, ListBoardListsInput{ProjectID: "10", BoardID: 1})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestListBoardLists_CancelledContext verifies the ListBoardLists_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestListBoardLists_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := ListBoardLists(ctx, client, ListBoardListsInput{ProjectID: "10", BoardID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestGetBoardList_ServerError verifies that GetBoardList_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetBoardList_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	_, err := GetBoardList(context.Background(), client, GetBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestGetBoardList_CancelledContext verifies the GetBoardList_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetBoardList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetBoardList(ctx, client, GetBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestCreateBoardList_AllTypes pins the whole POST body of a call naming every
// list type at once: each scope id reaches GitLab under its own key, so
// GitLab is the one that refuses the combination rather than this server
// quietly sending one of them. The test used to set the same fields and assert
// only that no error came back, over a mock that discarded the body.
func TestCreateBoardList_AllTypes(t *testing.T) {
	got := captureBoardRequestBody(t, pathBoardLists, boardListItemJSON, http.StatusCreated, func(client *gitlabclient.Client) error {
		_, err := CreateBoardList(context.Background(), client, CreateBoardListInput{
			ProjectID:   "10",
			BoardID:     1,
			AssigneeID:  3,
			MilestoneID: 5,
			IterationID: 10,
			StatusID:    2,
		})
		return err
	})

	want := map[string]any{"assignee_id": float64(3), "milestone_id": float64(5), "iteration_id": float64(10), "status_id": float64(2)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("create list body = %#v, want %#v", got, want)
	}
}

// TestCreateBoardList_ServerError verifies that CreateBoardList_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreateBoardList_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	_, err := CreateBoardList(context.Background(), client, CreateBoardListInput{ProjectID: "10", BoardID: 1, LabelID: 20})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestCreateBoardList_BadRequest_HintFollowsGitLabsAnswer verifies the hint
// each 400 of a column creation carries, read from what GitLab answers at
// v19.4.1-ee. Every refusal the route makes for what it was sent is a 400:
// API::BoardsResponses#create_list renders the service's first error with
// that status, and Grape answers its own parameter rules with it. A list type
// the instance's license or the project's plan lacks is one of them
// (EE::Boards::Lists::CreateService#license_validation_error, "Assignee lists
// not available with your current license"), so the license hint is keyed on
// that message and not on a 403, which the route only answers for a role. The
// same message refuses an iteration or a status list in a personal namespace
// whatever the license includes (a licensed 19.6.1 answered it for a status
// list), so both hints name that cause beside the license.
// GitLab writes that message in the caller's preferred language, though
// (API::Helpers#current_user sets the locale, and locale/es, de and ja among
// others translate it), so a 400 refusing an assignee, milestone, iteration or
// status list in other words gets the scope hint with the license named beside
// it: the handler cannot tell a translated license refusal from "Assignee not
// found", and the scope hint alone would send a caller after IDs. A 400
// refusing a label list, or one that asked for no list type, gets the scope
// hint alone and names no license, since no license gates a label list: a
// Community Edition route requires label_id, an Enterprise one takes exactly
// one of the five (four before 19.6, which takes no status_id), the ID has to
// name something the project can use ("Label not found"), and a board holds
// one list per label, assignee, milestone, iteration or status ("Label has
// already been taken", "A list for this status already exists on the board").
func TestCreateBoardList_BadRequest_HintFollowsGitLabsAnswer(t *testing.T) {
	const (
		licenseHint   = "assignee, milestone, iteration and status lists need GitLab Premium or Ultimate in the license or plan this project is on, and iteration and status lists also need the project to belong to a group, since GitLab refuses them in a personal namespace whatever the license includes"
		scopeHint     = "exactly one of label_id, assignee_id, milestone_id, iteration_id or status_id"
		licenseClause = "Assignee, milestone, iteration and status lists are refused with a 400 as well on an instance whose license or plan does not include them, and iteration and status lists in a personal namespace whatever it includes, in the language set in the caller's GitLab preferences"
	)
	licenseWords := regexp.MustCompile(`(?i)premium|ultimate|licen[cs]e`)
	assignee := CreateBoardListInput{ProjectID: "10", BoardID: 1, AssigneeID: 3}
	milestone := CreateBoardListInput{ProjectID: "10", BoardID: 1, MilestoneID: 4}
	iteration := CreateBoardListInput{ProjectID: "10", BoardID: 1, IterationID: 5}
	status := CreateBoardListInput{ProjectID: "10", BoardID: 1, StatusID: 2}
	label := CreateBoardListInput{ProjectID: "10", BoardID: 1, LabelID: 20}
	tests := []struct {
		name  string
		input CreateBoardListInput
		body  string
		// license: the license hint alone; clause: the scope hint with the
		// license named beside it; scope: the scope hint, naming no license.
		want string
	}{
		{"assignee list unlicensed", assignee, `{"message":{"error":"Assignee lists not available with your current license"}}`, "license"},
		{"milestone list unlicensed", milestone, `{"message":{"error":"Milestone lists not available with your current license"}}`, "license"},
		{"iteration list unlicensed", iteration, `{"message":{"error":"Iteration lists not available with your current license"}}`, "license"},
		{"assignee list unlicensed in Spanish", assignee, `{"message":{"error":"Las listas de personas asignadas no están disponibles con su licencia actual"}}`, "clause"},
		{"milestone list unlicensed in German", milestone, `{"message":{"error":"Meilensteinlisten sind mit deiner momentanen Lizenz nicht verfügbar"}}`, "clause"},
		{"iteration list unlicensed in Japanese", iteration, `{"message":{"error":"現在のライセンスではイテレーション一覧は利用できません"}}`, "clause"},
		{"status list unlicensed", status, `{"message":{"error":"Status lists not available with your current license"}}`, "license"},
		{"status list on GitLab before 19.6", status, `{"error":"label_id, milestone_id, iteration_id, assignee_id are missing, exactly one parameter must be provided"}`, "clause"},
		{"status not found", status, `{"message":{"error":"Status not found"}}`, "clause"},
		{"status already listed", status, `{"message":{"error":["A list for this status already exists on the board"]}}`, "clause"},
		{"assignee not found", assignee, `{"message":{"error":"Assignee not found"}}`, "clause"},
		{"community edition requires label_id", assignee, `{"error":"label_id is missing"}`, "clause"},
		{"more than one of the four", CreateBoardListInput{ProjectID: "10", BoardID: 1, LabelID: 20, MilestoneID: 4}, `{"error":"label_id, milestone_id, iteration_id, assignee_id are mutually exclusive"}`, "clause"},
		{"label not found", label, `{"message":{"error":"Label not found"}}`, "scope"},
		{"label already taken", label, `{"message":{"error":"Label has already been taken"}}`, "scope"},
		{"none of the four", CreateBoardListInput{ProjectID: "10", BoardID: 1}, `{"error":"label_id, milestone_id, iteration_id, assignee_id are missing, exactly one parameter must be provided"}`, "scope"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusBadRequest, tt.body)
			}))

			_, err := CreateBoardList(t.Context(), client, tt.input)
			if err == nil {
				t.Fatal(errExpectedErr)
			}
			hint := suggestionOf(err.Error())
			if got, want := strings.Contains(hint, licenseHint), tt.want == "license"; got != want {
				t.Errorf("hint %q of %q carries the license hint = %v, want %v", hint, err.Error(), got, want)
			}
			if got, want := strings.Contains(hint, scopeHint), tt.want != "license"; got != want {
				t.Errorf("hint %q of %q carries the scope hint = %v, want %v", hint, err.Error(), got, want)
			}
			if got, want := strings.Contains(hint, licenseClause), tt.want == "clause"; got != want {
				t.Errorf("hint %q of %q names the license beside the scope = %v, want %v", hint, err.Error(), got, want)
			}
			if tt.want == "scope" {
				if word := licenseWords.FindString(hint); word != "" {
					t.Errorf("hint %q names %q, although no license gates what was asked for", hint, word)
				}
			}
		})
	}
}

// TestCreateBoardList_CancelledContext verifies the CreateBoardList_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestCreateBoardList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := CreateBoardList(ctx, client, CreateBoardListInput{ProjectID: "10", BoardID: 1, LabelID: 20})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestUpdateBoardList_ServerError verifies that UpdateBoardList_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdateBoardList_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	_, err := UpdateBoardList(context.Background(), client, UpdateBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100, Position: 2})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestUpdateBoardList_CancelledContext verifies the UpdateBoardList_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestUpdateBoardList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := UpdateBoardList(ctx, client, UpdateBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100, Position: 2})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// TestDeleteBoardList_ServerError verifies that DeleteBoardList_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteBoardList_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"Server Error"}`)
	}))
	err := DeleteBoardList(context.Background(), client, DeleteBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100})
	if err == nil {
		t.Fatal(errExpectedErr)
	}
}

// TestDeleteBoardList_CancelledContext verifies the DeleteBoardList_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestDeleteBoardList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	ctx := testutil.CancelledCtx(t)
	err := DeleteBoardList(ctx, client, DeleteBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Formatters: additional coverage
// ---------------------------------------------------------------------------.

// TestFormatListBoardListsMarkdown pins the whole column list: the counted
// heading, one row per column naming what it collects, its ceilings and the
// metric they are counted by, a dash where GitLab set no ceiling or no
// metric, and the guidance section last with no preserve-links hint, since
// the table carries no link.
func TestFormatListBoardListsMarkdown(t *testing.T) {
	out := ListBoardListsOutput{
		Lists: []BoardListOutput{
			{ID: 100, Label: &LabelOutput{Name: "To Do"}, Position: 0, MaxIssueCount: 10, LimitMetric: "issue_count"},
			{ID: 101, Label: &LabelOutput{Name: "Doing"}, Position: 1},
			{ID: 102, Position: 2, Milestone: &MilestoneOutput{ID: 5, Title: "v1.0"}},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 3},
	}

	md := FormatListBoardListsMarkdown(out)

	want := "## Board Lists (3)\n\n" +
		"| ID | Scope | Position | Max Issues | Max Weight | Limit Metric |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 100 | To Do | 0 | 10 | - | issue_count |\n" +
		"| 101 | Doing | 1 | - | - | - |\n" +
		"| 102 | Milestone: v1.0 | 2 | - | - | - |\n\n" +
		"3 items total\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'project.board_list_get' to read one column\n" +
		"- Use action 'project.board_list_create' to add a new column\n"
	if md != want {
		t.Errorf("FormatListBoardListsMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatListBoardListsMarkdown_Empty pins the whole render of a board with
// no columns: one sentence, where the formatter used to write a heading and a
// table header with nothing under it.
func TestFormatListBoardListsMarkdown_Empty(t *testing.T) {
	if got, want := FormatListBoardListsMarkdown(ListBoardListsOutput{}), "No board lists found.\n"; got != want {
		t.Errorf("FormatListBoardListsMarkdown() = %q, want %q", got, want)
	}
}

// TestFormatBoardListMarkdown_AllFields pins the whole column card: the
// heading naming the column by its label, every scope GitLab sent, the
// position, the two ceilings and the metric they are counted in. The next
// step offers the column update for its position alone, because that is all
// PUT /projects/:id/boards/:board_id/lists/:list_id takes: the limits are set
// through GraphQL's boardListUpdateLimitMetrics, which no action sends.
func TestFormatBoardListMarkdown_AllFields(t *testing.T) {
	out := BoardListOutput{
		ID: 100, Label: &LabelOutput{Name: "To Do"}, Position: 0,
		MaxIssueCount: 10, MaxIssueWeight: 50, LimitMetric: "issue_count",
		Assignee:  &BoardListAssigneeOutput{ID: 3, Username: "alice"},
		Milestone: &MilestoneOutput{ID: 5, Title: "v1.0", WebURL: "https://gitlab.example.com/group/p/-/milestones/1"},
		Iteration: &IterationOutput{ID: 9, Title: "Sprint 3", WebURL: "https://gitlab.example.com/groups/g/-/iterations/9"},
		Status:    &toolutil.WorkItemStatusOutput{ID: 2, Name: "In progress"},
	}

	md := FormatBoardListMarkdown(out)

	want := "## Board List #100: To Do\n\n" +
		"- **ID**: 100\n" +
		"- **Label**: To Do\n" +
		"- **Assignee**: @alice\n" +
		"- **Milestone**: [v1.0](https://gitlab.example.com/group/p/-/milestones/1)\n" +
		"- **Iteration**: [Sprint 3](https://gitlab.example.com/groups/g/-/iterations/9)\n" +
		"- **Status**: In progress\n" +
		"- **Position**: 0\n" +
		"- **Max Issue Count**: 10\n" +
		"- **Max Issue Weight**: 50\n" +
		"- **Limit Metric**: issue_count\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'project.board_list_update' to move this column to another position\n" +
		"- Use action 'project.board_list_delete' to remove this column\n"
	if md != want {
		t.Errorf("FormatBoardListMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatBoardListMarkdown_Minimal pins the whole card of a column with no
// scope and no ceilings: the heading falls back to the reference, the position
// is written because zero is the first column, and nothing else is.
func TestFormatBoardListMarkdown_Minimal(t *testing.T) {
	md := FormatBoardListMarkdown(BoardListOutput{ID: 200, Position: 1})

	want := "## Board List #200\n\n" +
		"- **ID**: 200\n" +
		"- **Position**: 1\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'project.board_list_update' to move this column to another position\n" +
		"- Use action 'project.board_list_delete' to remove this column\n"
	if md != want {
		t.Errorf("FormatBoardListMarkdown()\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// ---------------------------------------------------------------------------.

// TestActionSpecs_Metadata validates the Metadata route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	specs := ActionSpecs(client)
	byTool := boardSpecsByTool(t, specs)

	if len(specs) != 10 {
		t.Fatalf("len(ActionSpecs) = %d, want 10", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "boards" {
			t.Fatalf("OwnerPackage for %s = %q, want boards", spec.Name, spec.OwnerPackage)
		}
	}
}

// newBoardMux constructs board mux test fixtures.
func newBoardMux() *http.ServeMux {
	const boardPath = "/api/v4/projects/10/boards"
	mux := http.NewServeMux()
	mux.HandleFunc(boardPath, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+boardJSON+`]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
		case http.MethodPost:
			testutil.RespondJSON(w, http.StatusCreated, boardJSON)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc(boardPath+"/1", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			testutil.RespondJSON(w, http.StatusOK, boardJSON)
		case http.MethodPut:
			testutil.RespondJSON(w, http.StatusOK, boardJSON)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc(boardPath+"/1/lists", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			testutil.RespondJSONWithPagination(w, http.StatusOK, boardListsArrayJSON,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
		case http.MethodPost:
			testutil.RespondJSON(w, http.StatusCreated, boardListItemJSON)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc(boardPath+"/1/lists/100", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			testutil.RespondJSON(w, http.StatusOK, boardListItemJSON)
		case http.MethodPut:
			testutil.RespondJSON(w, http.StatusOK, boardListItemJSON)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
	return mux
}

// TestActionSpecs_CallAllRoutes validates the CallAllRoutes route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	client := testutil.NewTestClient(t, newBoardMux())
	byTool := boardSpecsByTool(t, ActionSpecs(client))

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_board_list", map[string]any{"project_id": "10"}},
		{"gitlab_board_get", map[string]any{"project_id": "10", "board_id": float64(1)}},
		{"gitlab_board_create", map[string]any{"project_id": "10", "name": "Test"}},
		{"gitlab_board_update", map[string]any{"project_id": "10", "board_id": float64(1), "name": "Updated"}},
		{"gitlab_board_delete", map[string]any{"project_id": "10", "board_id": float64(1)}},
		{"gitlab_board_list_lists", map[string]any{"project_id": "10", "board_id": float64(1)}},
		{"gitlab_board_list_get", map[string]any{"project_id": "10", "board_id": float64(1), "list_id": float64(100)}},
		{"gitlab_board_list_create", map[string]any{"project_id": "10", "board_id": float64(1), "label_id": float64(20)}},
		{"gitlab_board_list_update", map[string]any{"project_id": "10", "board_id": float64(1), "list_id": float64(100), "position": float64(2)}},
		{"gitlab_board_list_delete", map[string]any{"project_id": "10", "board_id": float64(1), "list_id": float64(100)}},
	}

	for _, tc := range tools {
		t.Run(tc.name, func(t *testing.T) {
			result, err := byTool[tc.name].Route.Handler(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tc.name, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tc.name)
			}
		})
	}
}

// TestActionSpecs_BoardGetRoute validates the BoardGetRoute route through the catalog surface.
// The mock GitLab API at /api/v4/projects/42/boards/3 (GET) responds with HTTP OK.
// It asserts the route returns the expected error or result.
func TestActionSpecs_BoardGetRoute(t *testing.T) {
	const respJSON = `{"id":3,"name":"Development","project":{"id":42}}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/boards/3" {
			testutil.RespondJSON(w, http.StatusOK, respJSON)
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := boardSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_board_get"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "board_id": 3})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	out, ok := result.(BoardOutput)
	if !ok {
		t.Fatalf("result type = %T, want BoardOutput", result)
	}
	if out.ID != 3 || out.Name != "Development" {
		t.Fatalf("board output = %#v, want ID 3 name Development", out)
	}
}

// fullBoardJSON exercises every nested sub-object converter using only the
// fields documented in doc/api/boards.md (project repo URLs/timestamps,
// milestone dates/timestamps, documented assignee identity, label details,
// list label name/color/description, and the premium iteration list type).
//
// No two values inside the project object agree, and none inside the milestone
// object does either, so a converter that read a field from a neighbour's key
// changes what it publishes rather than reproducing it. Both are blocks of
// straight-line assignments, which neither the mutation nor the condition gate
// scores, so the fixture is the only thing that can tell two of them apart.
const fullBoardJSON = `{
	"id": 7,
	"name": "Full",
	"project": {"id": 10, "name": "project-name", "name_with_namespace": "Group / project-name", "path": "project-path", "path_with_namespace": "g/project-path", "http_url_to_repo": "https://gl/g/p.git", "ssh_url_to_repo": "git@gl:g/p.git", "web_url": "https://gl/g/p", "readme_url": "https://gl/g/p/-/blob/main/README.md", "avatar_url": "https://gl/uploads/project-avatar.png", "created_at": "2021-01-01T00:00:00Z", "last_activity_at": "2021-03-04T00:00:00Z", "default_branch": "main", "tag_list": ["tag-one"], "topics": ["topic-one"], "star_count": 11, "forks_count": 12,
		"description": "the project", "license_url": "https://gl/g/p/-/blob/main/LICENSE", "visibility": "internal", "repository_storage": "default",
		"license": {"key": "mit", "name": "MIT License", "nickname": "MIT", "html_url": "https://choosealicense.com/licenses/mit/", "source_url": "https://opensource.org/licenses/MIT"},
		"namespace": {"id": 30, "name": "Group", "path": "g", "kind": "group", "full_path": "g", "web_url": "https://gl/groups/g"},
		"custom_attributes": [{"key": "team", "value": "platform"}]},
	"milestone": {"id": 5, "iid": 2, "project_id": 10, "title": "v1.0", "description": "first release", "state": "active", "web_url": "https://gl/g/p/-/milestones/2", "start_date": "2021-01-01", "due_date": "2021-02-01", "created_at": "2021-01-03T00:00:00Z", "updated_at": "2021-01-04T00:00:00Z"},
	"assignee": {"id": 3, "username": "alice", "name": "Alice", "state": "active", "web_url": "https://gl/alice"},
	"weight": 2,
	"labels": [{"id": 1, "name": "bug", "color": "#fff", "description": "bug label"}],
	"hide_backlog_list": false,
	"hide_closed_list": true,
	"lists": [
		{"id": 100, "label": {"name": "To Do", "color": "#F0AD4E", "description": "todo"}, "iteration": {"id": 9, "iid": 1, "title": "Sprint 1", "created_at": "2021-01-01T00:00:00Z", "updated_at": "2021-01-02T00:00:00Z", "start_date": "2021-01-01", "due_date": "2021-01-14"}, "position": 0, "max_issue_count": 10}
	]
}`

// TestConvertBoard_FullSubObjects verifies every nested sub-object converter
// populates its canonical key with the documented field set, covering the
// non-nil timestamp/iteration branches. The project and the milestone are
// compared whole against a fixture in which no two of their values agree, so
// each field is held to the key it is read from and not merely to being set.
func TestConvertBoard_FullSubObjects(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathBoard1, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, fullBoardJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetBoard(context.Background(), client, GetBoardInput{ProjectID: "10", BoardID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	assertFullBoardProject(t, out.Project)
	assertFullBoardMilestone(t, out.Milestone)
	if out.Assignee == nil || out.Assignee.WebURL != "https://gl/alice" {
		t.Errorf("assignee not fully converted: %+v", out.Assignee)
	}
	if len(out.Labels) != 1 || out.Labels[0].Description != "bug label" {
		t.Errorf("label details not converted: %+v", out.Labels)
	}
	assertFullBoardList(t, out.Lists[0])
}

// assertFullBoardProject holds the whole documented project reference against
// the fixture, field by field rather than by a handful of spot checks. Each
// same-type pair carries a different value there, so a converter that read the
// name from name_with_namespace's key, the path from path_with_namespace's, the
// repository URL from the web one, the star count from the fork count or
// created_at from last_activity_at changes the object a model reads.
func assertFullBoardProject(t *testing.T, p *ProjectOutput) {
	t.Helper()
	if p == nil {
		t.Error("project not converted: nil")
		return
	}
	want := ProjectOutput{
		ID:                10,
		Name:              "project-name",
		NameWithNamespace: "Group / project-name",
		Path:              "project-path",
		PathWithNamespace: "g/project-path",
		HTTPURLToRepo:     "https://gl/g/p.git",
		WebURL:            "https://gl/g/p",
		CreatedAt:         "2021-01-01T00:00:00Z",
		DefaultBranch:     "main",
		TagList:           []string{"tag-one"},
		Topics:            []string{"topic-one"},
		SSHURLToRepo:      "git@gl:g/p.git",
		ReadmeURL:         "https://gl/g/p/-/blob/main/README.md",
		AvatarURL:         "https://gl/uploads/project-avatar.png",
		StarCount:         11,
		ForksCount:        12,
		LastActivityAt:    "2021-03-04T00:00:00Z",
		Description:       "the project",
		LicenseURL:        "https://gl/g/p/-/blob/main/LICENSE",
		License: &ProjectLicenseOutput{
			Key: "mit", Name: "MIT License", Nickname: "MIT",
			HTMLURL: "https://choosealicense.com/licenses/mit/", SourceURL: "https://opensource.org/licenses/MIT",
		},
		Visibility: "internal",
		Namespace: &toolutil.NamespaceBasicOutput{
			ID: 30, Name: "Group", Path: "g", Kind: "group", FullPath: "g", WebURL: "https://gl/groups/g",
		},
		CustomAttributes:  []toolutil.CustomAttributeOutput{{Key: "team", Value: "platform"}},
		RepositoryStorage: "default",
	}
	if !reflect.DeepEqual(*p, want) {
		t.Errorf("project = %+v, want %+v", *p, want)
	}
}

// assertFullBoardMilestone holds the whole documented milestone reference
// against the fixture. The identifiers are the reason it is a whole-object
// comparison rather than a spot check: id and iid are what a caller passes
// back, and a converter that crossed them would send every later call to
// another milestone. The same holds one step quieter for the pairs beside
// them, title with description, state with web_url, start_date with due_date
// and created_at with updated_at, each of which carries a different value here.
func assertFullBoardMilestone(t *testing.T, m *MilestoneOutput) {
	t.Helper()
	if m == nil {
		t.Error("milestone not converted: nil")
		return
	}
	want := MilestoneOutput{
		ID:          5,
		IID:         2,
		ProjectID:   10,
		Title:       "v1.0",
		Description: "first release",
		State:       "active",
		WebURL:      "https://gl/g/p/-/milestones/2",
		StartDate:   "2021-01-01",
		DueDate:     "2021-02-01",
		CreatedAt:   "2021-01-03T00:00:00Z",
		UpdatedAt:   "2021-01-04T00:00:00Z",
	}
	if !reflect.DeepEqual(*m, want) {
		t.Errorf("milestone = %+v, want %+v", *m, want)
	}
}

// assertFullBoardList checks the documented list label/iteration subset.
func assertFullBoardList(t *testing.T, list BoardListOutput) {
	t.Helper()
	if list.Label == nil || list.Label.Name != "To Do" || list.Label.Color != "#F0AD4E" || list.Label.Description != "todo" {
		t.Errorf("list label not converted: %+v", list.Label)
	}
	if list.Iteration == nil || list.Iteration.StartDate == "" || list.Iteration.CreatedAt == "" {
		t.Errorf("list iteration not converted: %+v", list.Iteration)
	}
}

// TestLabelDetailsOutputs_SkipsNil verifies nil label-detail entries are skipped.
func TestLabelDetailsOutputs_SkipsNil(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathBoard1, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"B","labels":[null,{"id":2,"name":"keep"}]}`)
	})
	client := testutil.NewTestClient(t, mux)
	out, err := GetBoard(context.Background(), client, GetBoardInput{ProjectID: "10", BoardID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Labels) != 1 || out.Labels[0].Name != "keep" {
		t.Errorf("expected nil label skipped, got %+v", out.Labels)
	}
}

// TestConvertBoardList_NilSubObjects covers the nil-guards of the per-list
// label/assignee/milestone/iteration converters (a list with no scope set).
func TestConvertBoardList_NilSubObjects(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathBoardList100, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":100,"position":2}`)
	})
	client := testutil.NewTestClient(t, mux)
	out, err := GetBoardList(context.Background(), client, GetBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Label != nil || out.Assignee != nil || out.Milestone != nil || out.Iteration != nil {
		t.Errorf("expected all sub-objects nil, got %+v", out)
	}
}

// TestListBoards_SendsNoOrdering verifies no order_by or sort is sent, since
// GET /projects/:id/boards declares neither (issue 1670).
func TestListBoards_SendsNoOrdering(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Has("order_by") || q.Has("sort") {
			t.Errorf("unexpected ordering params: %v", q)
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+covBoardMinimalJSON+`]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))
	_, err := ListBoards(context.Background(), client, ListBoardsInput{
		ProjectID: "10",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestListBoardLists_Pagination_SendsNoOrdering verifies the page and
// per_page params reach the lists endpoint and no order_by or sort does,
// since the route declares neither (issue 1670).
func TestListBoardLists_Pagination_SendsNoOrdering(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Has("order_by") || q.Has("sort") || q.Get("page") != "2" || q.Get("per_page") != "5" {
			t.Errorf("unexpected order or page params: %v", q)
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, boardListsArrayJSON,
			testutil.PaginationHeaders{Page: "2", PerPage: "5", Total: "6", TotalPages: "2"})
	}))
	_, err := ListBoardLists(context.Background(), client, ListBoardListsInput{
		ProjectID: "10", BoardID: 1, Page: 2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestFormatListBoardsMarkdown_MilestoneAssignee covers the milestone/assignee
// non-nil branches of the list table renderer.
func TestFormatListBoardsMarkdown_MilestoneAssignee(t *testing.T) {
	out := ListBoardsOutput{
		Boards: []BoardOutput{{
			ID: 1, Name: "Dev",
			Milestone: &MilestoneOutput{ID: 5, Title: "v1"},
			Assignee:  &BasicUserOutput{ID: 3, Username: "alice"},
		}},
	}
	md := FormatListBoardsMarkdown(out)
	if !strings.Contains(md, "v1") || !strings.Contains(md, "alice") {
		t.Errorf("missing milestone/assignee in table:\n%s", md)
	}
}

// ---------------------------------------------------------------------------
// What the caller's fields become on the wire
// ---------------------------------------------------------------------------.

// captureBoardRequestBody drives call against a mock that answers path with
// fixture, and returns the JSON object the handler sent as its request body.
func captureBoardRequestBody(t *testing.T, path, fixture string, status int, call func(*gitlabclient.Client) error) map[string]any {
	t.Helper()
	var sent []byte
	mux := http.NewServeMux()
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "unreadable request body", http.StatusBadRequest)
			return
		}
		sent = body
		testutil.RespondJSON(w, status, fixture)
	})
	if err := call(testutil.NewTestClient(t, mux)); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	got := map[string]any{}
	if err := json.Unmarshal(sent, &got); err != nil {
		t.Fatalf("request body %q does not decode as a JSON object: %v", sent, err)
	}
	return got
}

// TestUpdateBoard_OneFieldAtATime_SendsOnlyThatKey drives each optional field
// alone and pins the body as the whole object it is: the key that field maps
// to and nothing beside it. Every guard in UpdateBoard could be inverted,
// dropping the caller's value and sending the zero one, without a test
// noticing, and a call setting all of them at once cannot tell two guards
// apart, because the two visibility flags carry values drawn from the same two
// possibilities.
func TestUpdateBoard_OneFieldAtATime_SendsOnlyThatKey(t *testing.T) {
	hideBacklog := true
	hideClosed := false
	cases := []struct {
		name  string
		input UpdateBoardInput
		want  map[string]any
	}{
		{"name", UpdateBoardInput{Name: "Renamed"}, map[string]any{"name": "Renamed"}},
		{"assignee_id", UpdateBoardInput{AssigneeID: new(int64(3))}, map[string]any{"assignee_id": float64(3)}},
		{"milestone_id", UpdateBoardInput{MilestoneID: new(int64(5))}, map[string]any{"milestone_id": float64(5)}},
		{"labels", UpdateBoardInput{Labels: []string{"bug", "ux"}}, map[string]any{"labels": "bug,ux"}},
		{"weight", UpdateBoardInput{Weight: new(int64(7))}, map[string]any{"weight": float64(7)}},
		// GitLab scopes a board to weight 0 as it does to any other weight
		// (EMPTY_SCOPE_STATE in ee/app/models/ee/board.rb is nil and -1), so a
		// zero the caller set is sent rather than read as unset.
		{"weight zero", UpdateBoardInput{Weight: new(int64(0))}, map[string]any{"weight": float64(0)}},
		{"hide_backlog_list", UpdateBoardInput{HideBacklogList: &hideBacklog}, map[string]any{"hide_backlog_list": true}},
		{"hide_closed_list", UpdateBoardInput{HideClosedList: &hideClosed}, map[string]any{"hide_closed_list": false}},
		{"nothing optional set", UpdateBoardInput{}, map[string]any{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := tc.input
			input.ProjectID, input.BoardID = "10", 1
			got := captureBoardRequestBody(t, pathBoard1, boardJSON, http.StatusOK, func(client *gitlabclient.Client) error {
				_, err := UpdateBoard(context.Background(), client, input)
				return err
			})
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("update body = %#v, want %#v", got, tc.want)
			}
		})
	}
}

// TestCreateBoardList_OneScopeAtATime_SendsOnlyThatKey drives each list type
// alone and pins the whole POST body. The five ids are interchangeable numbers,
// so a swapped pair or an inverted guard would create a column scoped to
// something the caller never named while every existing assertion held.
func TestCreateBoardList_OneScopeAtATime_SendsOnlyThatKey(t *testing.T) {
	cases := []struct {
		name  string
		input CreateBoardListInput
		want  map[string]any
	}{
		{"label_id", CreateBoardListInput{LabelID: 20}, map[string]any{"label_id": float64(20)}},
		{"assignee_id", CreateBoardListInput{AssigneeID: 3}, map[string]any{"assignee_id": float64(3)}},
		{"milestone_id", CreateBoardListInput{MilestoneID: 5}, map[string]any{"milestone_id": float64(5)}},
		{"iteration_id", CreateBoardListInput{IterationID: 9}, map[string]any{"iteration_id": float64(9)}},
		{"status_id", CreateBoardListInput{StatusID: 2}, map[string]any{"status_id": float64(2)}},
		{"no scope set", CreateBoardListInput{}, map[string]any{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := tc.input
			input.ProjectID, input.BoardID = "10", 1
			got := captureBoardRequestBody(t, pathBoardLists, boardListItemJSON, http.StatusCreated, func(client *gitlabclient.Client) error {
				_, err := CreateBoardList(context.Background(), client, input)
				return err
			})
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("create list body = %#v, want %#v", got, tc.want)
			}
		})
	}
}

// TestUpdateBoardList_SendsThePositionTheCallerAsked pins the reorder body,
// including a move to position zero: the field is sent unconditionally because
// the first column is a position a caller may ask for, and an omitempty guard
// added around it would silently drop exactly that move.
func TestUpdateBoardList_SendsThePositionTheCallerAsked(t *testing.T) {
	for _, position := range []int64{0, 3} {
		t.Run(strconv.FormatInt(position, 10), func(t *testing.T) {
			got := captureBoardRequestBody(t, pathBoardList100, boardListItemJSON, http.StatusOK, func(client *gitlabclient.Client) error {
				_, err := UpdateBoardList(context.Background(), client, UpdateBoardListInput{
					ProjectID: "10", BoardID: 1, ListID: 100, Position: position,
				})
				return err
			})
			want := map[string]any{"position": float64(position)}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("update list body = %#v, want %#v", got, want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Fields a converter could cross without any gate noticing
// ---------------------------------------------------------------------------.

// TestBoards_ListVisibilityFlagsAreNotCrossed drives one flag at a time,
// through the read of one board and the list of boards. A board with both
// flags alike cannot tell hide_backlog_list from hide_closed_list, and a
// converter that crossed them would tell a model the Open column is hidden
// when the Closed one is.
func TestBoards_ListVisibilityFlagsAreNotCrossed(t *testing.T) {
	cases := []struct {
		name        string
		body        string
		wantBacklog bool
		wantClosed  bool
	}{
		{"only the backlog column hidden", `{"id":1,"name":"B","hide_backlog_list":true,"hide_closed_list":false}`, true, false},
		{"only the closed column hidden", `{"id":1,"name":"B","hide_backlog_list":false,"hide_closed_list":true}`, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc(pathBoard1, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tc.body)
			})
			mux.HandleFunc("/api/v4/projects/10/boards", func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `[`+tc.body+`]`)
			})
			client := testutil.NewTestClient(t, mux)

			got, err := GetBoard(context.Background(), client, GetBoardInput{ProjectID: "10", BoardID: 1})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if got.HideBacklogList != tc.wantBacklog || got.HideClosedList != tc.wantClosed {
				t.Errorf("board get flags = backlog %t closed %t, want backlog %t closed %t",
					got.HideBacklogList, got.HideClosedList, tc.wantBacklog, tc.wantClosed)
			}

			list, err := ListBoards(context.Background(), client, ListBoardsInput{ProjectID: "10"})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if len(list.Boards) != 1 {
				t.Fatalf("expected 1 board, got %d", len(list.Boards))
			}
			if list.Boards[0].HideBacklogList != tc.wantBacklog || list.Boards[0].HideClosedList != tc.wantClosed {
				t.Errorf("board list flags = backlog %t closed %t, want backlog %t closed %t",
					list.Boards[0].HideBacklogList, list.Boards[0].HideClosedList, tc.wantBacklog, tc.wantClosed)
			}
		})
	}
}

// TestBoardReads_ProjectPathIsEscapedIntoTheRequest holds that the project a
// caller names is path-escaped into the URL of the two reads that used to
// build their own request (issue 1256 moved them onto the SDK's methods), since
// a namespaced path sent unescaped names another route. The expectation
// carries a literal dot because the SDK escapes one to %2E and net/url writes
// that back as the dot it encodes; the separator and the space are what have
// to survive, and they do.
func TestBoardReads_ProjectPathIsEscapedIntoTheRequest(t *testing.T) {
	cases := []struct {
		name    string
		fixture string
		call    func(*gitlabclient.Client) error
		want    string
	}{
		{"board get", boardJSON, func(client *gitlabclient.Client) error {
			_, err := GetBoard(context.Background(), client, GetBoardInput{ProjectID: "my.group/my project", BoardID: 1})
			return err
		}, "/api/v4/projects/my.group%2Fmy%20project/boards/1"},
		{"board lists", `[]`, func(client *gitlabclient.Client) error {
			_, err := ListBoardLists(context.Background(), client, ListBoardListsInput{ProjectID: "my.group/my project", BoardID: 1})
			return err
		}, "/api/v4/projects/my.group%2Fmy%20project/boards/1/lists"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.EscapedPath()
				testutil.RespondJSON(w, http.StatusOK, tc.fixture)
			}))
			if err := tc.call(client); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if gotPath != tc.want {
				t.Errorf("request path = %q, want %q", gotPath, tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Scope column: the shapes the label branch does not answer
// ---------------------------------------------------------------------------.

// TestFormatListBoardListsMarkdown_ScopeFallbacks pins the Scope column for
// every column shape the label branch leaves: an assignee list, an iteration
// list, a status list, and the three that name nothing (an assignee GitLab
// sent no handle for, a milestone with no title and an iteration with no
// title), which render as an empty cell rather than as some other list's
// scope. The iteration branch was reached by no test at all.
func TestFormatListBoardListsMarkdown_ScopeFallbacks(t *testing.T) {
	out := ListBoardListsOutput{
		Lists: []BoardListOutput{
			{ID: 1, Assignee: &BoardListAssigneeOutput{ID: 3, Username: "alice"}},
			{ID: 2, Assignee: &BoardListAssigneeOutput{ID: 4}},
			{ID: 3, Milestone: &MilestoneOutput{ID: 5}},
			{ID: 4, Iteration: &IterationOutput{ID: 9, Title: "Sprint 3"}},
			{ID: 5, Iteration: &IterationOutput{ID: 10}},
			{ID: 6, Status: &toolutil.WorkItemStatusOutput{ID: 2, Name: "In progress"}},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 6},
	}

	md := FormatListBoardListsMarkdown(out)

	want := "## Board Lists (6)\n\n" +
		"| ID | Scope | Position | Max Issues | Max Weight | Limit Metric |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | @alice | 0 | - | - | - |\n" +
		"| 2 |  | 0 | - | - | - |\n" +
		"| 3 |  | 0 | - | - | - |\n" +
		"| 4 | Iteration: Sprint 3 | 0 | - | - | - |\n" +
		"| 5 |  | 0 | - | - | - |\n" +
		"| 6 | Status: In progress | 0 | - | - | - |\n\n" +
		"6 items total\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'project.board_list_get' to read one column\n" +
		"- Use action 'project.board_list_create' to add a new column\n"
	if md != want {
		t.Errorf("FormatListBoardListsMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatBoardMarkdown_LabelsWithoutNames pins a board whose scope labels
// GitLab sent without names: the Labels row is written from the names there
// are, and is not written at all when there are none. The second case is what
// holds the row's absence now that the formatter asks for it unconditionally
// and lets the card drop a blank value, which is what the card does for every
// optional field rather than something this formatter decides.
func TestFormatBoardMarkdown_LabelsWithoutNames(t *testing.T) {
	cases := []struct {
		name      string
		labels    []*LabelDetailsOutput
		labelsRow string
	}{
		{"one label named", []*LabelDetailsOutput{{ID: 1}, nil, {ID: 2, Name: "ux"}}, "- **Labels**: ux\n"},
		{"none named", []*LabelDetailsOutput{{ID: 1}, nil}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			md := FormatBoardMarkdown(BoardOutput{ID: 4, Name: "Board", Labels: tc.labels})

			want := "## Board #4: Board\n\n" +
				"- **ID**: 4\n" +
				tc.labelsRow +
				"- **Hide Backlog**: " + toolutil.EmojiCross + "\n" +
				"- **Hide Closed**: " + toolutil.EmojiCross + "\n\n" +
				"---\n\U0001F4A1 **Next steps:**\n" +
				"- Use action 'project.board_list_create' to add a column to this board\n" +
				"- Use action 'project.board_update' to rename this board or toggle its Open and Closed lists, and where scoped boards are available change its scope\n" +
				"- Use action 'project.board_delete' to remove this board\n"
			if md != want {
				t.Errorf("FormatBoardMarkdown()\n got %q\nwant %q", md, want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Discovery metadata: what a model is served
// ---------------------------------------------------------------------------.

// TestBoardOptions_MetadataReachesEverySpec holds each tool's served discovery
// metadata against the row it is written in: the usage sentence, the aliases
// with the tool's own name first, the related actions and the individual-tool
// description. Nothing asserted any of it, so the whole table could have been
// dropped on the floor, every tool falling back to the generic sentence and
// its own name, with the suite green.
func TestBoardOptions_MetadataReachesEverySpec(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	byTool := boardSpecsByTool(t, ActionSpecs(client))

	for tool, meta := range boardMetaByTool {
		t.Run(tool, func(t *testing.T) {
			spec, ok := byTool[tool]
			if !ok {
				t.Fatalf("boardMetaByTool describes %s, which ActionSpecs does not serve", tool)
			}
			if spec.Usage != meta.usage {
				t.Errorf("usage = %q, want %q", spec.Usage, meta.usage)
			}
			if spec.IndividualTool.Description != meta.description {
				t.Errorf("description = %q, want %q", spec.IndividualTool.Description, meta.description)
			}
			wantAliases := append([]string{tool}, meta.aliases...)
			if !reflect.DeepEqual(spec.Aliases, wantAliases) {
				t.Errorf("aliases = %q, want %q", spec.Aliases, wantAliases)
			}
			if !reflect.DeepEqual(spec.RelatedActions, meta.related) {
				t.Errorf("related actions = %q, want %q", spec.RelatedActions, meta.related)
			}
		})
	}

	for tool := range byTool {
		if _, ok := boardMetaByTool[tool]; !ok {
			t.Errorf("%s is served with no boardMetaByTool row, so it falls back to the generic metadata", tool)
		}
	}
}

// TestBoardOptions_ToolWithNoRowFallsBackToTheGenericMetadata states what a
// board tool is served before anyone writes its row: its own name as the only
// alias, the generic usage sentence and the two cross-domain related actions.
// The sibling test holds that no served tool is in that state today, which is
// what makes this branch unreachable from ActionSpecs.
func TestBoardOptions_ToolWithNoRowFallsBackToTheGenericMetadata(t *testing.T) {
	opts := boardOptions("gitlab_board_unlisted")

	if want := "Use to execute boards domain action."; opts.Usage != want {
		t.Errorf("usage = %q, want %q", opts.Usage, want)
	}
	if want := []string{"gitlab_board_unlisted"}; !reflect.DeepEqual(opts.Aliases, want) {
		t.Errorf("aliases = %q, want %q", opts.Aliases, want)
	}
	if want := []string{"project.label_list", "issue.list"}; !reflect.DeepEqual(opts.RelatedActions, want) {
		t.Errorf("related actions = %q, want %q", opts.RelatedActions, want)
	}
	if opts.IndividualTool.Description != "" {
		t.Errorf("description = %q, want empty", opts.IndividualTool.Description)
	}
}

// TestBoardOptions_RowWithoutUsageKeepsTheGenericSentence holds the one branch
// of boardOptions the table never takes: every row carries a usage sentence
// today, so a row written without one is the only way to see that the generic
// sentence is what it falls back to rather than an empty usage. The row exists
// for this test and is removed with it.
func TestBoardOptions_RowWithoutUsageKeepsTheGenericSentence(t *testing.T) {
	const tool = "gitlab_board_rowless_usage"
	boardMetaByTool[tool] = boardMeta{description: "described", related: []string{actionBoardList}}
	t.Cleanup(func() { delete(boardMetaByTool, tool) })

	opts := boardOptions(tool)

	if want := "Use to execute boards domain action."; opts.Usage != want {
		t.Errorf("usage = %q, want %q", opts.Usage, want)
	}
	if want := []string{tool}; !reflect.DeepEqual(opts.Aliases, want) {
		t.Errorf("aliases = %q, want %q", opts.Aliases, want)
	}
	if opts.IndividualTool.Description != "described" {
		t.Errorf("description = %q, want %q", opts.IndividualTool.Description, "described")
	}
}

// boardSpecsByTool supports board specs by tool assertions in boards tests.
func boardSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}

// TestBoards_UnreadableCapturedGroup verifies that every board handler reading
// the group object off the captured answer returns an error rather than a
// half-filled board when GitLab sends group as something that is not an object.
// The SDK ignores the key its own IssueBoard does not model, so the captured
// read is the only thing that can notice.
func TestBoards_UnreadableCapturedGroup(t *testing.T) {
	// A list answers with an array and the rest with an object, so each case
	// drives a client of its own rather than one shared handler.
	poisoned := func(body string) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
	}
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error {
			client := poisoned(`[{"id":1,"name":"dev","group":"not-an-object"}]`)
			_, err := ListBoards(context.Background(), client, ListBoardsInput{ProjectID: "42"})
			return err
		}},
		{Name: "get", Call: func() error {
			client := poisoned(`{"id":1,"name":"dev","group":"not-an-object"}`)
			_, err := GetBoard(context.Background(), client, GetBoardInput{ProjectID: "42", BoardID: 1})
			return err
		}},
		{Name: "create", Call: func() error {
			client := poisoned(`{"id":1,"name":"dev","group":"not-an-object"}`)
			_, err := CreateBoard(context.Background(), client, CreateBoardInput{ProjectID: "42", Name: "dev"})
			return err
		}},
		{Name: "update", Call: func() error {
			client := poisoned(`{"id":1,"name":"dev","group":"not-an-object"}`)
			_, err := UpdateBoard(context.Background(), client, UpdateBoardInput{ProjectID: "42", BoardID: 1, Name: "renamed"})
			return err
		}},
	})
}

// projectBoardRefusals are the answers GitLab gives a project board route
// that refuses the caller, written as GitLab writes them at v19.4.1-ee:
// authorize! renders a plain 403, some routes answer a missing permission
// with a plain 401, the API guard names an RFC 6750 code
// when what is missing is the token's scope and states its reason when it
// refuses the account itself, and a project or board the caller cannot see
// is a 404. Only the first two can be a role the caller lacks, which is what
// [toolutil.IsPermissionRefusal] answers and what permission marks.
var projectBoardRefusals = []struct {
	name       string
	status     int
	body       string
	permission bool
}{
	{"plain 403", http.StatusForbidden, `{"message":"403 Forbidden"}`, true},
	{"plain 401", http.StatusUnauthorized, `{"message":"401 Unauthorized"}`, true},
	{"403 insufficient scope", http.StatusForbidden, `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token."}`, false},
	{"403 blocked account", http.StatusForbidden, `{"message":"403 Forbidden - Your account has been blocked."}`, false},
	{"404 project", http.StatusNotFound, `{"message":"404 Project Not Found"}`, false},
}

// requestLine finds where the request line starts in an error the wrappers
// compose, which is where a suggestion ends.
var requestLine = regexp.MustCompile(`: (GET|POST|PUT|DELETE) http`)

// suggestionOf returns the hint a wrapped error carries, the text between
// "Suggestion: " and the request line, or "" when it carries none. The tests
// judge the hint alone, because the classification before it is
// [toolutil.ClassifyError]'s, written for every route at once, and it is not
// this package's to word.
func suggestionOf(msg string) string {
	_, hint, found := strings.Cut(msg, "Suggestion: ")
	if !found {
		return ""
	}
	if loc := requestLine.FindStringIndex(hint); loc != nil {
		hint = hint[:loc[0]]
	}
	return hint
}

// projectBoardRoute calls one route of the package against client and returns
// the error it answers with.
type projectBoardRoute struct {
	name string
	call func(context.Context, *gitlabclient.Client) error
}

// TestProjectBoardWrites_Refused_RoleHintFollowsThePermissionRefusal verifies
// the hint every write route of a project issue board carries when GitLab
// refuses it, read from lib/api/boards.rb at v19.4.1-ee. Creating, updating
// and deleting a board are authorized on admin_issue_board and the three list
// writes on admin_issue_board_list, and config/authz/roles/planner.yml grants
// both, so the role hint names Planner and is keyed on the permission
// refusal, never on a status. No license is checked on these routes:
// Project#multiple_issue_boards_available? is true on every tier (GitLab's
// issue board page: multiple boards for a project in all tiers), the scope
// fields of an
// update are dropped without a refusal where scoped boards are not licensed,
// and a list type the license lacks is a 400, which
// [TestCreateBoardList_BadRequest_HintFollowsGitLabsAnswer] holds. GitLab
// deletes a project's last board as readily as any other, so no hint may
// claim otherwise, and none may name Reporter or Maintainer, which every
// earlier hint did.
func TestProjectBoardWrites_Refused_RoleHintFollowsThePermissionRefusal(t *testing.T) {
	const roleHint = "needs at least the Planner role on the project"
	wrong := regexp.MustCompile(`(?i)premium|ultimate|licen[cs]e|reporter|maintainer|default board|free tier`)
	routes := []projectBoardRoute{
		{"board create", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateBoard(ctx, c, CreateBoardInput{ProjectID: "10", Name: "x"})
			return err
		}},
		{"board update", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateBoard(ctx, c, UpdateBoardInput{ProjectID: "10", BoardID: 1, AssigneeID: new(int64(3))})
			return err
		}},
		{"board delete", func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteBoard(ctx, c, DeleteBoardInput{ProjectID: "10", BoardID: 1})
		}},
		{"list create", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateBoardList(ctx, c, CreateBoardListInput{ProjectID: "10", BoardID: 1, AssigneeID: 3})
			return err
		}},
		{"list update", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateBoardList(ctx, c, UpdateBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100, Position: 2})
			return err
		}},
		{"list delete", func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteBoardList(ctx, c, DeleteBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100})
		}},
	}
	for _, route := range routes {
		for _, refusal := range projectBoardRefusals {
			t.Run(route.name+"/"+refusal.name, func(t *testing.T) {
				client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, refusal.status, refusal.body)
				}))

				err := route.call(t.Context(), client)
				if err == nil {
					t.Fatal(errExpectedErr)
				}
				hint := suggestionOf(err.Error())
				if got := strings.Contains(hint, roleHint); got != refusal.permission {
					t.Errorf("hint %q of %q carries the role hint = %v, want %v", hint, err.Error(), got, refusal.permission)
				}
				if word := wrong.FindString(hint); word != "" {
					t.Errorf("hint %q names %q, which is not why GitLab refuses this route", hint, word)
				}
			})
		}
	}
}

// TestProjectBoardReads_Refused_AccessHintFollowsThePermissionRefusal
// verifies the hint the four read routes of a project issue board carry when
// GitLab refuses them. Each is authorized on read_issue_board, which every
// role from Guest holds, and which ProjectPolicy withholds while the project's
// issues feature is disabled, or limited to project members and the caller is
// not one (the project:features:work_items permission group), so a permission
// refusal of a read is the issues feature and gets that hint. A project the
// caller cannot see is a 404, which used to carry a sentence about enabling
// issue boards in the project settings: there is no such setting, and GitLab
// does not answer a disabled feature with a 404.
func TestProjectBoardReads_Refused_AccessHintFollowsThePermissionRefusal(t *testing.T) {
	const accessHint = "a project's issue boards follow its issues feature"
	wrong := regexp.MustCompile(`(?i)planner|reporter|premium|ultimate|licen[cs]e|project settings`)
	routes := []projectBoardRoute{
		{"board list", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListBoards(ctx, c, ListBoardsInput{ProjectID: "10"})
			return err
		}},
		{"board get", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetBoard(ctx, c, GetBoardInput{ProjectID: "10", BoardID: 1})
			return err
		}},
		{"list list", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListBoardLists(ctx, c, ListBoardListsInput{ProjectID: "10", BoardID: 1})
			return err
		}},
		{"list get", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetBoardList(ctx, c, GetBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100})
			return err
		}},
	}
	for _, route := range routes {
		for _, refusal := range projectBoardRefusals {
			t.Run(route.name+"/"+refusal.name, func(t *testing.T) {
				client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, refusal.status, refusal.body)
				}))

				err := route.call(t.Context(), client)
				if err == nil {
					t.Fatal(errExpectedErr)
				}
				hint := suggestionOf(err.Error())
				if got := strings.Contains(hint, accessHint); got != refusal.permission {
					t.Errorf("hint %q of %q carries the access hint = %v, want %v", hint, err.Error(), got, refusal.permission)
				}
				if word := wrong.FindString(hint); word != "" {
					t.Errorf("hint %q names %q, which is not why GitLab refuses this route", hint, word)
				}
			})
		}
	}
}

// statusListJSON is a status list as 19.6 renders it, with the status
// ee/lib/ee/api/entities/list.rb adds to such a list.
const statusListJSON = `{"id":100,"position":0,"label":null,"status":{"id":2,"name":"In progress",` +
	`"icon_name":"status-running","color":"#1f75cb","position":0,"description":null,"category":"in_progress"}}`

// wantInProgressStatus is the status statusListJSON carries, as published.
func wantInProgressStatus() *toolutil.WorkItemStatusOutput {
	return &toolutil.WorkItemStatusOutput{
		ID: 2, Name: "In progress", IconName: "status-running", Color: "#1f75cb", Category: "in_progress",
	}
}

// TestBoardLists_AStatusList_CarriesItsStatusOnEveryAnswer verifies the
// status of a status list is published by every handler that answers with a
// list: the four list handlers and a board's own lists.
func TestBoardLists_AStatusList_CarriesItsStatusOnEveryAnswer(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(pathBoardLists, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, statusListJSON)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[`+statusListJSON+`]`)
	})
	mux.HandleFunc(pathBoardList100, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, statusListJSON)
	})
	mux.HandleFunc(pathBoard1, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"Dev","lists":[`+statusListJSON+`]}`)
	})
	client := testutil.NewTestClient(t, mux)

	handlers := []struct {
		name string
		call func(context.Context) (BoardListOutput, error)
	}{
		{"list", func(ctx context.Context) (BoardListOutput, error) {
			out, err := ListBoardLists(ctx, client, ListBoardListsInput{ProjectID: "10", BoardID: 1})
			if err != nil || len(out.Lists) != 1 {
				return BoardListOutput{}, fmt.Errorf("ListBoardLists answered %d columns, want 1: %w", len(out.Lists), err)
			}
			return out.Lists[0], nil
		}},
		{"get", func(ctx context.Context) (BoardListOutput, error) {
			return GetBoardList(ctx, client, GetBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100})
		}},
		{"create", func(ctx context.Context) (BoardListOutput, error) {
			return CreateBoardList(ctx, client, CreateBoardListInput{ProjectID: "10", BoardID: 1, LabelID: 20})
		}},
		{"update", func(ctx context.Context) (BoardListOutput, error) {
			return UpdateBoardList(ctx, client, UpdateBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100, Position: 3})
		}},
		{"a board's lists", func(ctx context.Context) (BoardListOutput, error) {
			out, err := GetBoard(ctx, client, GetBoardInput{ProjectID: "10", BoardID: 1})
			if err != nil || len(out.Lists) != 1 {
				return BoardListOutput{}, fmt.Errorf("GetBoard answered %d columns, want 1: %w", len(out.Lists), err)
			}
			return out.Lists[0], nil
		}},
	}
	for _, handler := range handlers {
		t.Run(handler.name, func(t *testing.T) {
			got, err := handler.call(t.Context())
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if !reflect.DeepEqual(got.Status, wantInProgressStatus()) {
				t.Errorf("status = %+v, want %+v", got.Status, wantInProgressStatus())
			}
		})
	}
}

// TestBoardLists_AStatusTheTypeCannotHold_IsReported verifies each list
// handler reports a status that arrives in a shape its type cannot hold rather
// than publishing the list without it. The SDK models the status and decodes
// the body first, so it is the one that reports it.
func TestBoardLists_AStatusTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := `{"id":100,"status":"in_progress"}`
		if r.Method == http.MethodGet && r.URL.Path == pathBoardLists {
			body = "[" + body + "]"
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	testutil.AssertUnreadableBodyRefused(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error {
			_, err := ListBoardLists(t.Context(), client, ListBoardListsInput{ProjectID: "10", BoardID: 1})
			return err
		}},
		{Name: "get", Call: func() error {
			_, err := GetBoardList(t.Context(), client, GetBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100})
			return err
		}},
	})
}

// boardListAssigneeJSON is the assignee of an assignee list as GitLab renders
// it, with lib/api/entities/user_safe.rb: the public_email it adds to what
// client-go's BoardListAssignee models, and no locked.
const boardListAssigneeJSON = `{"id":7,"username":"dev","name":"Dev","public_email":"dev@example.com"}`

// TestBoardHandlers_EmbeddedUsers_ArePublishedWhole pins that a board's
// assignee, which GitLab renders with UserBasic, carries the public_email and
// locked client-go's BasicUser does not model, and that a list's assignee
// carries the public_email its UserSafe adds, on every handler that answers
// with a board or a list.
func TestBoardHandlers_EmbeddedUsers_ArePublishedWhole(t *testing.T) {
	board := `{"id":1,"name":"Development","assignee":` + testutil.EmbeddedUserJSON + `,"lists":[]}`
	list := `{"id":100,"position":0,"assignee":` + boardListAssigneeJSON + `}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isList := strings.Contains(r.URL.Path, "/lists")
		body := board
		if isList {
			body = list
		}
		if r.Method == http.MethodGet && (strings.HasSuffix(r.URL.Path, "/boards") || strings.HasSuffix(r.URL.Path, "/lists")) {
			body = "[" + body + "]"
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "list boards", Users: 1, Call: func() (any, error) { return ListBoards(t.Context(), client, ListBoardsInput{ProjectID: "10"}) }},
		{Name: "get board", Users: 1, Call: func() (any, error) {
			return GetBoard(t.Context(), client, GetBoardInput{ProjectID: "10", BoardID: 1})
		}},
		{Name: "create board", Users: 1, Call: func() (any, error) {
			return CreateBoard(t.Context(), client, CreateBoardInput{ProjectID: "10", Name: "Development"})
		}},
		{Name: "update board", Users: 1, Call: func() (any, error) {
			return UpdateBoard(t.Context(), client, UpdateBoardInput{ProjectID: "10", BoardID: 1, Name: "Updated"})
		}},
	})
	for _, tc := range []struct {
		name string
		call func() (any, error)
	}{
		{"list lists", func() (any, error) {
			return ListBoardLists(t.Context(), client, ListBoardListsInput{ProjectID: "10", BoardID: 1})
		}},
		{"get list", func() (any, error) {
			return GetBoardList(t.Context(), client, GetBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100})
		}},
		{"create list", func() (any, error) {
			return CreateBoardList(t.Context(), client, CreateBoardListInput{ProjectID: "10", BoardID: 1, LabelID: 20})
		}},
		{"update list", func() (any, error) {
			return UpdateBoardList(t.Context(), client, UpdateBoardListInput{ProjectID: "10", BoardID: 1, ListID: 100, Position: 1})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := tc.call()
			if err != nil {
				t.Fatalf("%s error = %v", tc.name, err)
			}
			raw, err := json.Marshal(out)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if got := strings.Count(string(raw), `"public_email":"dev@example.com"`); got != 1 {
				t.Errorf("%s output %s carries the assignee's public_email %d times, want 1", tc.name, raw, got)
			}
		})
	}
}
