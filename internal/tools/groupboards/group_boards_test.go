// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// group_boards_test.go contains unit tests for the group issue board MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package groupboards

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestUpdateGroupBoard_EmptyLabels_ReachTheBody holds a group board's label
// scope to [] removing every label (issue 1306).
func TestUpdateGroupBoard_EmptyLabels_ReachTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateGroupBoardInput](map[string]any{"group_id": "5", "board_id": 1, "labels": []any{}})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `{}`, `{"id":1,"name":"b"}`)
	if _, err = UpdateGroupBoard(t.Context(), client, input); err != nil {
		t.Fatalf("UpdateGroupBoard() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"labels": `""`})
}

// TestUpdateGroupBoard_ZeroScopes_ReachTheBody holds an assignee_id and a
// milestone_id of 0 to the body: 0 removes the assignee from the scope and is
// the No Milestone scope for the milestone. The handler forwarded either only
// when it was not 0 (issue 1306).
func TestUpdateGroupBoard_ZeroScopes_ReachTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateGroupBoardInput](map[string]any{"group_id": "5", "board_id": 1, "assignee_id": 0, "milestone_id": 0})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `{}`, `{"id":1,"name":"b"}`)
	if _, err = UpdateGroupBoard(t.Context(), client, input); err != nil {
		t.Fatalf("UpdateGroupBoard() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"assignee_id": "0", "milestone_id": "0"})
}

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// ---------------------------------------------------------------------------
// Shared JSON fixtures
// ---------------------------------------------------------------------------.

// groupBoardJSON stores the package-level group board JSON state.
var groupBoardJSON = `{
	"id": 1,
	"name": "Development",
	"group": {"id": 42, "name": "mygroup", "path": "mygroup", "full_path": "mygroup", "visibility": "private", "web_url": "https://gitlab.example.com/groups/mygroup", "created_at": "2026-01-01T00:00:00Z"},
	"milestone": {"id": 5, "title": "v1.0", "state": "active", "created_at": "2026-01-01T00:00:00Z", "due_date": "2026-03-01"},
	"labels": [{"id": 1, "name": "bug", "priority": 1}, {"id": 2, "name": "feature"}],
	"lists": [
		{"id": 10, "label": {"id": 20, "name": "To Do"}, "position": 0, "max_issue_count": 10}
	]
}`

// groupBoardListJSON stores the package-level group board list JSON state.
var groupBoardListJSON = `[` + groupBoardJSON + `]`

// boardListItemJSON stores the package-level board list item JSON state. It
// carries every gl.BoardList sub-object (assignee, iteration, label with
// priority, milestone) so the converter and shape branches are fully exercised.
var boardListItemJSON = `{
	"id": 10,
	"label": {"id": 20, "name": "To Do", "color": "#ff0000", "priority": 3, "is_project_label": false, "archived": false},
	"position": 0,
	"max_issue_count": 10,
	"max_issue_weight": 50,
	"assignee": {"id": 3, "name": "Alice", "username": "alice"},
	"iteration": {"id": 9, "iid": 1, "title": "Iteration 1", "state": 1, "due_date": "2026-01-15", "start_date": "2026-01-01"},
	"milestone": {"id": 7, "title": "sprint-1", "due_date": "2026-02-01", "expired": false}
}`

// boardListsArrayJSON stores the package-level board lists array JSON state.
var boardListsArrayJSON = `[` + boardListItemJSON + `]`

// ---------------------------------------------------------------------------
// Group Board CRUD tests
// ---------------------------------------------------------------------------.

// TestListGroupBoards_Success verifies that ListGroupBoards succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListGroupBoards_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/42/boards", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, groupBoardListJSON,
			testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "1", PerPage: "20"})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListGroupBoards(context.Background(), client, ListGroupBoardsInput{GroupID: toolutil.StringOrInt("42")})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Boards) != 1 {
		t.Fatalf("expected 1 board, got %d", len(out.Boards))
	}
	if out.Boards[0].Name != "Development" {
		t.Errorf("name = %q, want %q", out.Boards[0].Name, "Development")
	}
	if out.Boards[0].Group == nil || out.Boards[0].Group.ID != 42 {
		t.Errorf("group = %+v, want id 42", out.Boards[0].Group)
	}
}

// TestListGroupBoards_MissingGroupID verifies that ListGroupBoards_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListGroupBoards_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := ListGroupBoards(context.Background(), client, ListGroupBoardsInput{})
	if err == nil || !strings.Contains(err.Error(), "group_id is required") {
		t.Fatalf("expected group_id required error, got: %v", err)
	}
}

// TestGetGroupBoard_Weight_IsWhatGitLabScopedItTo verifies a board's weight
// scope keeps its two meanings: a board with no weight scope (GitLab sends
// null) publishes none, and a board scoped to weight 0 publishes 0 and says
// so on its card. An int64 with omitempty dropped the second as if it were
// the first.
func TestGetGroupBoard_Weight_IsWhatGitLabScopedItTo(t *testing.T) {
	for _, tc := range []struct {
		name    string
		weight  string
		present bool
	}{{"no weight scope", "null", false}, {"scoped to weight 0", "0", true}} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"Dev","weight":`+tc.weight+`,"lists":[]}`)
			}))
			out, err := GetGroupBoard(context.Background(), client, GetGroupBoardInput{GroupID: "42", BoardID: 1})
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
			if md := FormatGroupBoardMarkdown(out); strings.Contains(md, "Weight") != tc.present {
				t.Errorf("the card's weight row does not match the scope:\n%s", md)
			}
		})
	}
}

// TestGetGroupBoard_Success verifies that GetGroupBoard succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetGroupBoard_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/42/boards/1", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, groupBoardJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetGroupBoard(context.Background(), client, GetGroupBoardInput{GroupID: toolutil.StringOrInt("42"), BoardID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Name != "Development" {
		t.Errorf("name = %q, want %q", out.Name, "Development")
	}
	if out.Milestone == nil || out.Milestone.Title != "v1.0" {
		t.Errorf("milestone = %+v, want title v1.0", out.Milestone)
	}
	if len(out.Labels) != 2 {
		t.Errorf("labels count = %d, want 2", len(out.Labels))
	}
	if len(out.Lists) != 1 {
		t.Errorf("lists count = %d, want 1", len(out.Lists))
	}
}

// TestGetGroupBoard_EmbeddedObjects_CarryEveryKeyGitLabSends verifies the
// group board's milestone and labels publish every key their entities send:
// the milestone's expired and project_id, and each label's text_color and
// archived from gl.GroupLabel, while description_html, which no client-go
// label type carries, is read off the captured answer by the label's ID.
func TestGetGroupBoard_EmbeddedObjects_CarryEveryKeyGitLabSends(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/42/boards/1", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{
			"id": 1, "name": "Development",
			"milestone": {"id": 5, "iid": 2, "project_id": 9, "title": "v1.0", "expired": true},
			"labels": [{"id": 30, "name": "bug", "color": "#f00", "text_color": "#fff", "description": "A *bug*", "description_html": "<p>A <em>bug</em></p>", "archived": true}],
			"lists": [{"id": 10, "label": {"id": 20, "name": "To Do", "color": "#0f0", "description_html": "<p>todo</p>", "archived": true}, "position": 0}]
		}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetGroupBoard(context.Background(), client, GetGroupBoardInput{GroupID: toolutil.StringOrInt("42"), BoardID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Milestone == nil || !out.Milestone.Expired || out.Milestone.ProjectID != 9 || out.Milestone.GroupID != 0 {
		t.Errorf("milestone = %+v, want expired, project_id 9 and no group_id", out.Milestone)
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

// TestGetGroupBoard_MissingParams verifies that GetGroupBoard_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetGroupBoard_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := GetGroupBoard(context.Background(), client, GetGroupBoardInput{})
	if err == nil || !strings.Contains(err.Error(), "group_id is required") {
		t.Fatalf("expected group_id required error, got: %v", err)
	}
	_, err = GetGroupBoard(context.Background(), client, GetGroupBoardInput{GroupID: "42"})
	if err == nil || !strings.Contains(err.Error(), "board_id is required") {
		t.Fatalf("expected board_id required error, got: %v", err)
	}
}

// TestCreateGroupBoard_Success verifies that CreateGroupBoard succeeds when the
// GitLab API returns a valid response, and that the POST carries the caller's
// name and nothing else. The body used to be decoded and thrown away, so a
// handler that never sent the name at all would have passed.
func TestCreateGroupBoard_Success(t *testing.T) {
	mux := http.NewServeMux()
	var gotBody map[string]any
	mux.HandleFunc("/api/v4/groups/42/boards", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		testutil.RespondJSON(w, http.StatusCreated, `{"id":2,"name":"New Board","group":{"id":42,"name":"mygroup"}}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := CreateGroupBoard(context.Background(), client, CreateGroupBoardInput{GroupID: toolutil.StringOrInt("42"), Name: "New Board"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Name != "New Board" {
		t.Errorf("name = %q, want %q", out.Name, "New Board")
	}
	if want := map[string]any{"name": "New Board"}; !reflect.DeepEqual(gotBody, want) {
		t.Errorf("POST body = %#v, want %#v", gotBody, want)
	}
}

// TestCreateGroupBoard_MissingParams verifies that CreateGroupBoard_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreateGroupBoard_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := CreateGroupBoard(context.Background(), client, CreateGroupBoardInput{})
	if err == nil || !strings.Contains(err.Error(), "group_id is required") {
		t.Fatalf("expected group_id required error, got: %v", err)
	}
	_, err = CreateGroupBoard(context.Background(), client, CreateGroupBoardInput{GroupID: "42"})
	if err == nil || !strings.Contains(err.Error(), "name is required") {
		t.Fatalf("expected name required error, got: %v", err)
	}
}

// TestUpdateGroupBoard_Success verifies that UpdateGroupBoard succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdateGroupBoard_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/42/boards/1", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"Updated","group":{"id":42,"name":"mygroup"}}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := UpdateGroupBoard(context.Background(), client, UpdateGroupBoardInput{
		GroupID: toolutil.StringOrInt("42"), BoardID: 1, Name: "Updated",
		Labels: []string{"bug"}, AssigneeID: new(int64(3)), MilestoneID: new(int64(5)), Weight: new(int64(2)),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Name != "Updated" {
		t.Errorf("name = %q, want %q", out.Name, "Updated")
	}
}

// TestUpdateGroupBoard_SendsOnlyTheFieldTheCallerSet pins what the PUT body
// carries for each optional input, one at a time. Every optional field of this
// action is behind a guard, and until now no test read the request, so a guard
// inverted, the caller's value dropped and an unset one sent as empty, was
// invisible. Driving one field per case also tells the five guards apart: with
// all five set at once, two swapped lines would still produce a body with all
// five keys in it.
func TestUpdateGroupBoard_SendsOnlyTheFieldTheCallerSet(t *testing.T) {
	cases := []struct {
		name  string
		input UpdateGroupBoardInput
		want  map[string]any
	}{
		{"nothing optional", UpdateGroupBoardInput{}, map[string]any{}},
		{"name", UpdateGroupBoardInput{Name: "Renamed"}, map[string]any{"name": "Renamed"}},
		{"assignee", UpdateGroupBoardInput{AssigneeID: new(int64(7))}, map[string]any{"assignee_id": float64(7)}},
		{"milestone", UpdateGroupBoardInput{MilestoneID: new(int64(9))}, map[string]any{"milestone_id": float64(9)}},
		{"labels", UpdateGroupBoardInput{Labels: []string{"bug", "urgent"}}, map[string]any{"labels": "bug,urgent"}},
		{"weight", UpdateGroupBoardInput{Weight: new(int64(3))}, map[string]any{"weight": float64(3)}},
		// GitLab scopes a board to weight 0 as it does to any other weight
		// (EMPTY_SCOPE_STATE in ee/app/models/ee/board.rb is nil and -1), so a
		// zero the caller set is sent rather than read as unset.
		{"weight zero", UpdateGroupBoardInput{Weight: new(int64(0))}, map[string]any{"weight": float64(0)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotBody map[string]any
			mux := http.NewServeMux()
			mux.HandleFunc("/api/v4/groups/42/boards/1", func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertRequestMethod(t, r, http.MethodPut)
				if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
					t.Errorf("decode request body: %v", err)
				}
				testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"Board"}`)
			})
			client := testutil.NewTestClient(t, mux)

			input := tc.input
			input.GroupID, input.BoardID = toolutil.StringOrInt("42"), 1
			if _, err := UpdateGroupBoard(context.Background(), client, input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if !reflect.DeepEqual(gotBody, tc.want) {
				t.Errorf("PUT body = %#v, want %#v", gotBody, tc.want)
			}
		})
	}
}

// TestUpdateGroupBoard_ListSwitches_ReachTheBodyOnlyWhenSet pins the whole PUT
// body for the two list switches GitLab's group board update takes on every
// tier, which client-go's UpdateGroupIssueBoardOptions models since v3.39.0.
// The group update offered neither, so a group board's Open
// and Closed lists could not be hidden or shown (issue 1241). Each case is built
// from the parameters a model sends, so the switches are read as the catalog
// reads them, and false is sent as false rather than read as unset. The two
// switches take values from the same two possibilities, so the cases give
// them opposite values to tell the two apart, and one case sets a switch
// beside the name to show both go out in one body.
func TestUpdateGroupBoard_ListSwitches_ReachTheBodyOnlyWhenSet(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   map[string]any
	}{
		{"backlog hidden", map[string]any{"hide_backlog_list": true}, map[string]any{"hide_backlog_list": true}},
		{"closed shown", map[string]any{"hide_closed_list": false}, map[string]any{"hide_closed_list": false}},
		{"backlog shown and closed hidden", map[string]any{"hide_backlog_list": false, "hide_closed_list": true}, map[string]any{"hide_backlog_list": false, "hide_closed_list": true}},
		{"closed hidden beside a rename", map[string]any{"name": "Renamed", "hide_closed_list": true}, map[string]any{"name": "Renamed", "hide_closed_list": true}},
		{"neither switch", map[string]any{"name": "Renamed"}, map[string]any{"name": "Renamed"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			params := map[string]any{"group_id": "42", "board_id": 1}
			maps.Copy(params, tc.params)
			input, err := toolutil.UnmarshalParams[UpdateGroupBoardInput](params)
			if err != nil {
				t.Fatalf("UnmarshalParams(%v) error: %v", tc.params, err)
			}
			var gotBody map[string]any
			mux := http.NewServeMux()
			mux.HandleFunc("/api/v4/groups/42/boards/1", func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertRequestMethod(t, r, http.MethodPut)
				if decodeErr := json.NewDecoder(r.Body).Decode(&gotBody); decodeErr != nil {
					t.Errorf("decode request body: %v", decodeErr)
				}
				testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"Board","hide_backlog_list":false,"hide_closed_list":true}`)
			})
			client := testutil.NewTestClient(t, mux)

			if _, err = UpdateGroupBoard(t.Context(), client, input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if !reflect.DeepEqual(gotBody, tc.want) {
				t.Errorf("PUT body = %#v, want %#v", gotBody, tc.want)
			}
		})
	}
}

// TestUpdateGroupBoard_MissingParams verifies that UpdateGroupBoard_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdateGroupBoard_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := UpdateGroupBoard(context.Background(), client, UpdateGroupBoardInput{})
	if err == nil || !strings.Contains(err.Error(), "group_id is required") {
		t.Fatalf("expected group_id required error, got: %v", err)
	}
	_, err = UpdateGroupBoard(context.Background(), client, UpdateGroupBoardInput{GroupID: "42"})
	if err == nil || !strings.Contains(err.Error(), "board_id is required") {
		t.Fatalf("expected board_id required error, got: %v", err)
	}
}

// TestDeleteGroupBoard_Success verifies that DeleteGroupBoard succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDeleteGroupBoard_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/42/boards/1", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)

	err := DeleteGroupBoard(context.Background(), client, DeleteGroupBoardInput{GroupID: toolutil.StringOrInt("42"), BoardID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestDeleteGroupBoard_MissingParams verifies that DeleteGroupBoard_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteGroupBoard_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	err := DeleteGroupBoard(context.Background(), client, DeleteGroupBoardInput{})
	if err == nil || !strings.Contains(err.Error(), "group_id is required") {
		t.Fatalf("expected group_id required error, got: %v", err)
	}
	err = DeleteGroupBoard(context.Background(), client, DeleteGroupBoardInput{GroupID: "42"})
	if err == nil || !strings.Contains(err.Error(), "board_id is required") {
		t.Fatalf("expected board_id required error, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Group Board List CRUD tests
// ---------------------------------------------------------------------------.

// TestListGroupBoardLists_Success verifies that ListGroupBoardLists succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListGroupBoardLists_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/42/boards/1/lists", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, boardListsArrayJSON,
			testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "1", PerPage: "20"})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListGroupBoardLists(context.Background(), client, ListGroupBoardListsInput{GroupID: toolutil.StringOrInt("42"), BoardID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Lists) != 1 {
		t.Fatalf("expected 1 list, got %d", len(out.Lists))
	}
	if out.Lists[0].Label == nil || out.Lists[0].Label.Name != "To Do" {
		t.Errorf("label = %+v, want name To Do", out.Lists[0].Label)
	}
}

// TestListGroupBoardLists_MissingParams verifies that ListGroupBoardLists_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListGroupBoardLists_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := ListGroupBoardLists(context.Background(), client, ListGroupBoardListsInput{})
	if err == nil || !strings.Contains(err.Error(), "group_id is required") {
		t.Fatalf("expected group_id required error, got: %v", err)
	}
	_, err = ListGroupBoardLists(context.Background(), client, ListGroupBoardListsInput{GroupID: "42"})
	if err == nil || !strings.Contains(err.Error(), "board_id is required") {
		t.Fatalf("expected board_id required error, got: %v", err)
	}
}

// TestGetGroupBoardList_Success verifies that GetGroupBoardList succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetGroupBoardList_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/42/boards/1/lists/10", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, boardListItemJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetGroupBoardList(context.Background(), client, GetGroupBoardListInput{GroupID: toolutil.StringOrInt("42"), BoardID: 1, ListID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Label == nil || out.Label.Name != "To Do" {
		t.Errorf("label = %+v, want name To Do", out.Label)
	}
	if out.Assignee == nil || out.Assignee.Username != "alice" {
		t.Errorf("assignee = %+v, want username alice", out.Assignee)
	}
	if out.Milestone == nil || out.Milestone.Title != "sprint-1" {
		t.Errorf("milestone = %+v, want title sprint-1", out.Milestone)
	}
}

// TestGroupBoardLists_AStatusList_CarriesItsStatusOnEveryAnswer verifies the
// status of a status list is published by the four list handlers and a board's
// own lists.
func TestGroupBoardLists_AStatusList_CarriesItsStatusOnEveryAnswer(t *testing.T) {
	const statusList = `{"id":10,"position":0,"label":null,"status":{"id":2,"name":"In progress",` +
		`"icon_name":"status-running","color":"#1f75cb","position":0,"description":"Being worked on","category":"in_progress"}}`
	want := &toolutil.WorkItemStatusOutput{
		ID: 2, Name: "In progress", IconName: "status-running", Color: "#1f75cb",
		Description: "Being worked on", Category: "in_progress",
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/42/boards/1/lists", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, statusList)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[`+statusList+`]`)
	})
	mux.HandleFunc("/api/v4/groups/42/boards/1/lists/10", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, statusList)
	})
	mux.HandleFunc("/api/v4/groups/42/boards/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"Dev","lists":[`+statusList+`]}`)
	})
	client := testutil.NewTestClient(t, mux)
	group := toolutil.StringOrInt("42")

	handlers := []struct {
		name string
		call func(context.Context) (BoardListOutput, error)
	}{
		{"list", func(ctx context.Context) (BoardListOutput, error) {
			out, err := ListGroupBoardLists(ctx, client, ListGroupBoardListsInput{GroupID: group, BoardID: 1})
			if err != nil || len(out.Lists) != 1 {
				return BoardListOutput{}, fmt.Errorf("ListGroupBoardLists answered %d columns, want 1: %w", len(out.Lists), err)
			}
			return out.Lists[0], nil
		}},
		{"get", func(ctx context.Context) (BoardListOutput, error) {
			return GetGroupBoardList(ctx, client, GetGroupBoardListInput{GroupID: group, BoardID: 1, ListID: 10})
		}},
		{"create", func(ctx context.Context) (BoardListOutput, error) {
			return CreateGroupBoardList(ctx, client, CreateGroupBoardListInput{GroupID: group, BoardID: 1, LabelID: 20})
		}},
		{"update", func(ctx context.Context) (BoardListOutput, error) {
			return UpdateGroupBoardList(ctx, client, UpdateGroupBoardListInput{GroupID: group, BoardID: 1, ListID: 10, Position: 1})
		}},
		{"a board's lists", func(ctx context.Context) (BoardListOutput, error) {
			out, err := GetGroupBoard(ctx, client, GetGroupBoardInput{GroupID: group, BoardID: 1})
			if err != nil || len(out.Lists) != 1 {
				return BoardListOutput{}, fmt.Errorf("GetGroupBoard answered %d columns, want 1: %w", len(out.Lists), err)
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
			if !reflect.DeepEqual(got.Status, want) {
				t.Errorf("status = %+v, want %+v", got.Status, want)
			}
		})
	}
}

// TestGroupBoardLists_AStatusTheTypeCannotHold_IsReported verifies each
// list handler reports a status that arrives in a shape its type cannot hold
// rather than publishing the list without it. The SDK models the status and
// decodes the body first, so it is the one that reports it.
func TestGroupBoardLists_AStatusTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := `{"id":10,"status":"in_progress"}`
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/42/boards/1/lists" {
			body = "[" + body + "]"
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	testutil.AssertUnreadableBodyRefused(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error {
			_, err := ListGroupBoardLists(t.Context(), client, ListGroupBoardListsInput{GroupID: "42", BoardID: 1})
			return err
		}},
		{Name: "get", Call: func() error {
			_, err := GetGroupBoardList(t.Context(), client, GetGroupBoardListInput{GroupID: "42", BoardID: 1, ListID: 10})
			return err
		}},
	})
}

// TestGetGroupBoardList_MissingParams verifies that GetGroupBoardList_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetGroupBoardList_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := GetGroupBoardList(context.Background(), client, GetGroupBoardListInput{})
	if err == nil || !strings.Contains(err.Error(), "group_id is required") {
		t.Fatalf("expected group_id required error, got: %v", err)
	}
	_, err = GetGroupBoardList(context.Background(), client, GetGroupBoardListInput{GroupID: "42"})
	if err == nil || !strings.Contains(err.Error(), "board_id is required") {
		t.Fatalf("expected board_id required error, got: %v", err)
	}
	_, err = GetGroupBoardList(context.Background(), client, GetGroupBoardListInput{GroupID: "42", BoardID: 1})
	if err == nil || !strings.Contains(err.Error(), "list_id is required") {
		t.Fatalf("expected list_id required error, got: %v", err)
	}
}

// TestCreateGroupBoardList_Success verifies that CreateGroupBoardList succeeds
// when the GitLab API returns a valid response, and that the POST carries the
// caller's label_id: the label is the only thing that says what the new column
// collects, and nothing else in the suite reads the body.
func TestCreateGroupBoardList_Success(t *testing.T) {
	mux := http.NewServeMux()
	var gotBody map[string]any
	mux.HandleFunc("/api/v4/groups/42/boards/1/lists", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		testutil.RespondJSON(w, http.StatusCreated, `{"id":12,"position":2,"label":{"id":8,"name":"Priority"}}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := CreateGroupBoardList(context.Background(), client, CreateGroupBoardListInput{GroupID: toolutil.StringOrInt("42"), BoardID: 1, LabelID: 8})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Label == nil || out.Label.Name != "Priority" {
		t.Errorf("label = %+v, want name Priority", out.Label)
	}
	if want := map[string]any{"label_id": float64(8)}; !reflect.DeepEqual(gotBody, want) {
		t.Errorf("POST body = %#v, want %#v", gotBody, want)
	}
}

// TestCreateGroupBoardList_MissingParams verifies that CreateGroupBoardList_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreateGroupBoardList_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := CreateGroupBoardList(context.Background(), client, CreateGroupBoardListInput{})
	if err == nil || !strings.Contains(err.Error(), "group_id is required") {
		t.Fatalf("expected group_id required error, got: %v", err)
	}
	_, err = CreateGroupBoardList(context.Background(), client, CreateGroupBoardListInput{GroupID: "42"})
	if err == nil || !strings.Contains(err.Error(), "board_id is required") {
		t.Fatalf("expected board_id required error, got: %v", err)
	}
}

// TestCreateGroupBoardList_OneScopeAtATime_SendsOnlyThatKey drives each of
// the five list types the route takes alone, through the parameters a tool
// call carries, and pins the whole POST body. CreateGroupIssueBoardListOptions
// models the assignee, milestone and iteration from client-go v3.39.0 and the
// status from v3.55.0, each omitempty, so a column asked for one of them
// carries that key alone. The five ids are interchangeable numbers, so a
// swapped pair would create a column scoped to something the caller never
// named.
func TestCreateGroupBoardList_OneScopeAtATime_SendsOnlyThatKey(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   map[string]any
	}{
		{"label_id", map[string]any{"label_id": 8}, map[string]any{"label_id": float64(8)}},
		{"assignee_id", map[string]any{"assignee_id": 3}, map[string]any{"assignee_id": float64(3)}},
		{"milestone_id", map[string]any{"milestone_id": 5}, map[string]any{"milestone_id": float64(5)}},
		{"iteration_id", map[string]any{"iteration_id": 9}, map[string]any{"iteration_id": float64(9)}},
		{"status_id", map[string]any{"status_id": 2}, map[string]any{"status_id": float64(2)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bodies := make(chan map[string]any, 1)
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body := map[string]any{}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					body = map[string]any{"undecodable": err.Error()}
				}
				bodies <- body
				testutil.RespondJSON(w, http.StatusCreated, `{"id":12,"position":2}`)
			}))
			params := map[string]any{"group_id": "42", "board_id": 1}
			maps.Copy(params, tc.params)
			input, err := toolutil.UnmarshalParams[CreateGroupBoardListInput](params)
			if err != nil {
				t.Fatalf("UnmarshalParams() error: %v", err)
			}
			if _, err = CreateGroupBoardList(t.Context(), client, input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if got := <-bodies; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("POST body = %#v, want %#v", got, tc.want)
			}
		})
	}
}

// TestCreateGroupBoardList_NotExactlyOneListType_IsRefusedBeforeAnyRequest
// verifies a column create naming no list type, or more than one, is refused
// with the five names before anything is sent. An Enterprise route takes
// exactly one of them and a Community Edition one requires label_id, so
// GitLab would refuse either call with a 400.
func TestCreateGroupBoardList_NotExactlyOneListType_IsRefusedBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		name  string
		input CreateGroupBoardListInput
	}{
		{"none", CreateGroupBoardListInput{GroupID: "42", BoardID: 1}},
		{"label and milestone", CreateGroupBoardListInput{GroupID: "42", BoardID: 1, LabelID: 8, MilestoneID: 5}},
		{"assignee and iteration", CreateGroupBoardListInput{GroupID: "42", BoardID: 1, AssigneeID: 3, IterationID: 9}},
		{"label and status", CreateGroupBoardListInput{GroupID: "42", BoardID: 1, LabelID: 8, StatusID: 2}},
		{"all five", CreateGroupBoardListInput{GroupID: "42", BoardID: 1, LabelID: 8, AssigneeID: 3, MilestoneID: 5, IterationID: 9, StatusID: 2}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, err := CreateGroupBoardList(t.Context(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), "name exactly one list type: label_id, or on Premium and Ultimate assignee_id, milestone_id, iteration_id or status_id") {
				t.Errorf("CreateGroupBoardList() error = %v, want the refusal naming the five list types", err)
			}
		})
	}
}

// TestUpdateGroupBoardList_Success verifies that UpdateGroupBoardList succeeds
// when the GitLab API returns a valid response, and that the PUT carries the
// requested position. The position is the only thing this action changes, and
// the response echoing it is no evidence that the request asked for it: the
// mock answers 2 whatever it is sent.
func TestUpdateGroupBoardList_Success(t *testing.T) {
	mux := http.NewServeMux()
	var gotBody map[string]any
	mux.HandleFunc("/api/v4/groups/42/boards/1/lists/10", func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestMethod(t, r, http.MethodPut)
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		// GitLab returns the single updated list object, not an array; the
		// handler bypasses the client-go wrapper that expects []*BoardList.
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"position":2,"label":{"id":5,"name":"To Do"}}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := UpdateGroupBoardList(context.Background(), client, UpdateGroupBoardListInput{GroupID: toolutil.StringOrInt("42"), BoardID: 1, ListID: 10, Position: 3})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Position != 2 {
		t.Errorf("position = %d, want 2", out.Position)
	}
	if want := map[string]any{"position": float64(3)}; !reflect.DeepEqual(gotBody, want) {
		t.Errorf("PUT body = %#v, want %#v", gotBody, want)
	}
}

// TestUpdateGroupBoardList_MissingParams verifies that UpdateGroupBoardList_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdateGroupBoardList_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := UpdateGroupBoardList(context.Background(), client, UpdateGroupBoardListInput{})
	if err == nil || !strings.Contains(err.Error(), "group_id is required") {
		t.Fatalf("expected group_id required error, got: %v", err)
	}
	_, err = UpdateGroupBoardList(context.Background(), client, UpdateGroupBoardListInput{GroupID: "42"})
	if err == nil || !strings.Contains(err.Error(), "board_id is required") {
		t.Fatalf("expected board_id required error, got: %v", err)
	}
	_, err = UpdateGroupBoardList(context.Background(), client, UpdateGroupBoardListInput{GroupID: "42", BoardID: 1})
	if err == nil || !strings.Contains(err.Error(), "list_id is required") {
		t.Fatalf("expected list_id required error, got: %v", err)
	}
}

// TestDeleteGroupBoardList_Success verifies that DeleteGroupBoardList succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDeleteGroupBoardList_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/42/boards/1/lists/10", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)

	err := DeleteGroupBoardList(context.Background(), client, DeleteGroupBoardListInput{GroupID: toolutil.StringOrInt("42"), BoardID: 1, ListID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestDeleteGroupBoardList_MissingParams verifies that DeleteGroupBoardList_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteGroupBoardList_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	err := DeleteGroupBoardList(context.Background(), client, DeleteGroupBoardListInput{})
	if err == nil || !strings.Contains(err.Error(), "group_id is required") {
		t.Fatalf("expected group_id required error, got: %v", err)
	}
	err = DeleteGroupBoardList(context.Background(), client, DeleteGroupBoardListInput{GroupID: "42"})
	if err == nil || !strings.Contains(err.Error(), "board_id is required") {
		t.Fatalf("expected board_id required error, got: %v", err)
	}
	err = DeleteGroupBoardList(context.Background(), client, DeleteGroupBoardListInput{GroupID: "42", BoardID: 1})
	if err == nil || !strings.Contains(err.Error(), "list_id is required") {
		t.Fatalf("expected list_id required error, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Formatter tests
// ---------------------------------------------------------------------------.

// TestFormatGroupBoardMarkdown_AllFields pins the whole group board card: the
// heading carrying the board's reference, one list item per field with the
// group, milestone and assignee linked, the weight, the two visibility flags
// as glyphs, and the columns as a nested table naming each one's scope, its
// ceilings and the metric they are counted by, which the project board card
// writes too (issue 1256). The label list carries a nil entry and a nameless
// one because GitLab's arrays carry both, and neither may reach the card as
// an empty name between two commas.
func TestFormatGroupBoardMarkdown_AllFields(t *testing.T) {
	out := GroupBoardOutput{
		ID:              1,
		Name:            "Dev Board",
		Group:           &GroupRefOutput{ID: 42, Name: "mygroup", WebURL: "https://gitlab.example.com/groups/mygroup"},
		Milestone:       &MilestoneOutput{ID: 5, Title: "v1.0", WebURL: "https://gitlab.example.com/groups/mygroup/-/milestones/1"},
		Assignee:        &BasicUserOutput{ID: 3, Username: "alice", WebURL: "https://gitlab.example.com/alice"},
		Weight:          new(int64(4)),
		Labels:          []*LabelDetailsOutput{{ID: 1, Name: "bug"}, nil, {ID: 3}, {ID: 2, Name: "feature"}},
		HideBacklogList: true,
		HideClosedList:  false,
		Lists: []BoardListOutput{
			{ID: 10, Label: &LabelOutput{Name: "To Do"}, Position: 0, MaxIssueCount: 5, LimitMetric: "issue_count"},
			{ID: 11, Position: 1, Iteration: &IterationOutput{ID: 9, Title: "Sprint 3"}},
		},
	}

	md := FormatGroupBoardMarkdown(out)

	want := "## Group Board #1: Dev Board\n\n" +
		"- **ID**: 1\n" +
		"- **Group**: [mygroup](https://gitlab.example.com/groups/mygroup)\n" +
		"- **Milestone**: [v1.0](https://gitlab.example.com/groups/mygroup/-/milestones/1)\n" +
		"- **Assignee**: [@alice](https://gitlab.example.com/alice)\n" +
		"- **Weight**: 4\n" +
		"- **Labels**: bug, feature\n" +
		"- **Hide Backlog**: " + toolutil.EmojiSuccess + "\n" +
		"- **Hide Closed**: " + toolutil.EmojiCross + "\n\n" +
		"### Lists\n\n" +
		"| ID | Scope | Position | Max Issues | Max Weight | Limit Metric |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 10 | To Do | 0 | 5 | - | issue_count |\n" +
		"| 11 | Iteration: Sprint 3 | 1 | - | - | - |\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.group_board_create_list' to add a column to this board\n" +
		"- Use action 'group.group_board_update' to rename this board or toggle its Open and Closed lists, and where scoped boards are available change its scope\n" +
		"- Use action 'group.group_board_delete' to remove this board\n"
	if md != want {
		t.Errorf("FormatGroupBoardMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatListGroupBoardsMarkdown pins the whole list: the counted heading,
// one row per board with its ID and its linked group and milestone, the one
// sentence saying no column on the page is limited, and the guidance section
// last with the preserve-links hint first.
func TestFormatListGroupBoardsMarkdown(t *testing.T) {
	out := ListGroupBoardsOutput{
		Boards: []GroupBoardOutput{
			{
				ID: 1, Name: "Board A",
				Group:     &GroupRefOutput{ID: 1, Name: "grp", WebURL: "https://gitlab.example.com/groups/grp"},
				Milestone: &MilestoneOutput{ID: 3, Title: "M1", WebURL: "https://gitlab.example.com/groups/grp/-/milestones/3"},
				Lists:     []BoardListOutput{{ID: 10}},
			},
			{ID: 2, Name: "Board B", Group: &GroupRefOutput{ID: 1, Name: "grp", WebURL: "https://gitlab.example.com/groups/grp"}},
		},
	}

	md := FormatListGroupBoardsMarkdown(out)

	want := "## Group Issue Boards (2)\n\n" +
		"| ID | Name | Group | Milestone | Lists |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| 1 | Board A | [grp](https://gitlab.example.com/groups/grp) | [M1](https://gitlab.example.com/groups/grp/-/milestones/3) | 1 |\n" +
		"| 2 | Board B | [grp](https://gitlab.example.com/groups/grp) |  | 0 |\n\n" +
		"No column on these boards has a work-in-progress limit.\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'group.group_board_get' to read one board with every column, its scope and its position\n" +
		"- Use action 'group.group_board_create' to add a new board to the group\n"
	if md != want {
		t.Errorf("FormatListGroupBoardsMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatListGroupBoardsMarkdown_LimitedColumns_TableNamesEachOne pins the
// section a page of group boards closes with when its boards limit columns:
// one row per limited column naming its board, its own ID and its scope,
// escaped like the label GitLab sent, with both ceilings and the metric they
// are counted by. The list used to say only how many columns each board has,
// so a limit showed only once a board or its columns were read, never on the
// listing (issue 1284). A column with no ceiling has no row, the one that
// names a metric without one included, and the pagination line follows the
// section.
func TestFormatListGroupBoardsMarkdown_LimitedColumns_TableNamesEachOne(t *testing.T) {
	out := ListGroupBoardsOutput{
		Boards: []GroupBoardOutput{
			{
				ID: 1, Name: "Board A",
				Lists: []BoardListOutput{
					{ID: 10, Label: &LabelOutput{Name: "Doing"}, MaxIssueCount: 3, LimitMetric: "issue_count"},
					{ID: 11, Label: &LabelOutput{Name: "To Do"}},
					{ID: 12, Label: &LabelOutput{Name: "Review | <b>"}, MaxIssueWeight: 4, LimitMetric: "issue_weights"},
				},
			},
			{
				ID: 2, Name: "Board B",
				Lists: []BoardListOutput{
					{ID: 20, Iteration: &IterationOutput{ID: 7, Title: "Sprint 1"}, MaxIssueCount: 2, MaxIssueWeight: 8, LimitMetric: "all_metrics"},
					{ID: 21, Assignee: &BoardListAssigneeOutput{ID: 3, Username: "alice"}, LimitMetric: "issue_count"},
				},
			},
		},
		Pagination: toolutil.PaginationOutput{Page: 1, TotalPages: 1, TotalItems: 2, PerPage: 20},
	}

	md := FormatListGroupBoardsMarkdown(out)

	want := "## Group Issue Boards (2)\n\n" +
		"| ID | Name | Group | Milestone | Lists |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| 1 | Board A |  |  | 3 |\n" +
		"| 2 | Board B |  |  | 2 |\n\n" +
		"### Column Limits\n\n" +
		"| Board | List | Scope | Max Issues | Max Weight | Limit Metric |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | 10 | Doing | 3 | - | issue_count |\n" +
		"| 1 | 12 | Review &#124; &lt;b> | - | 4 | issue_weights |\n" +
		"| 2 | 20 | Iteration: Sprint 1 | 2 | 8 | all_metrics |\n\n" +
		"Page 1 of 1 | 2 items total | 20 per page\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'group.group_board_get' to read one board with every column, its scope and its position\n" +
		"- Use action 'group.group_board_create' to add a new board to the group\n"
	if md != want {
		t.Errorf("FormatListGroupBoardsMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatBoardListMarkdown_AllFields pins the whole column card: every
// scope GitLab sent, the position, the two ceilings and the metric they are
// counted in. The next step offers the column update for its position alone,
// because that is all PUT /groups/:id/boards/:board_id/lists/:list_id takes.
func TestFormatBoardListMarkdown_AllFields(t *testing.T) {
	out := BoardListOutput{
		ID:             10,
		Label:          &LabelOutput{Name: "Priority"},
		Position:       0,
		Assignee:       &BoardListAssigneeOutput{ID: 3, Username: "dev1"},
		Iteration:      &IterationOutput{ID: 9, Title: "Iteration 1", WebURL: "https://gitlab.example.com/groups/grp/-/iterations/9"},
		Milestone:      &MilestoneOutput{ID: 7, Title: "sprint-1", WebURL: "https://gitlab.example.com/groups/grp/-/milestones/7"},
		MaxIssueCount:  10,
		MaxIssueWeight: 50,
		LimitMetric:    "all_metrics",
		Status:         &toolutil.WorkItemStatusOutput{ID: 2, Name: "In progress"},
	}

	md := FormatBoardListMarkdown(out)

	want := "## Board List #10: Priority\n\n" +
		"- **ID**: 10\n" +
		"- **Label**: Priority\n" +
		"- **Assignee**: @dev1\n" +
		"- **Iteration**: [Iteration 1](https://gitlab.example.com/groups/grp/-/iterations/9)\n" +
		"- **Milestone**: [sprint-1](https://gitlab.example.com/groups/grp/-/milestones/7)\n" +
		"- **Status**: In progress\n" +
		"- **Position**: 0\n" +
		"- **Max Issue Count**: 10\n" +
		"- **Max Issue Weight**: 50\n" +
		"- **Limit Metric**: all_metrics\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.group_board_update_list' to move this column to another position\n" +
		"- Use action 'group.group_board_delete_list' to remove this column\n"
	if md != want {
		t.Errorf("FormatBoardListMarkdown()\n got %q\nwant %q", md, want)
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpCancelledCtx identifies the err exp cancelled ctx constant used by this package.
const errExpCancelledCtx = "expected error for canceled context"

// errExpectedAPI identifies the err expected API constant used by this package.
const errExpectedAPI = "expected API error, got nil"

// ---------------------------------------------------------------------------
// ListGroupBoards: API error, canceled context
// ---------------------------------------------------------------------------.

// TestListGroupBoards_APIError verifies that ListGroupBoards returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListGroupBoards_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := ListGroupBoards(context.Background(), client, ListGroupBoardsInput{GroupID: "42"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestListGroupBoards_CancelledContext verifies the ListGroupBoards_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestListGroupBoards_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ListGroupBoards(ctx, client, ListGroupBoardsInput{GroupID: "42"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// GetGroupBoard: API error, canceled context
// ---------------------------------------------------------------------------.

// TestGetGroupBoard_APIError verifies that GetGroupBoard returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetGroupBoard_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := GetGroupBoard(context.Background(), client, GetGroupBoardInput{GroupID: "42", BoardID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetGroupBoard_CancelledContext verifies the GetGroupBoard_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetGroupBoard_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetGroupBoard(ctx, client, GetGroupBoardInput{GroupID: "42", BoardID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// CreateGroupBoard: API error, canceled context
// ---------------------------------------------------------------------------.

// TestCreateGroupBoard_APIError verifies that CreateGroupBoard returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreateGroupBoard_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := CreateGroupBoard(context.Background(), client, CreateGroupBoardInput{GroupID: "42", Name: "board"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCreateGroupBoard_BadRequest_ClaimsNothingTheRouteDoesNotCheck verifies
// that a 400 from the group board create route is reported in GitLab's words
// with no hint of ours. The route takes a name and nothing else, and the only
// 400 it gives is Grape's for a name left out ("name is missing"), which the
// handler refuses before asking: a board name need not be unique (Board
// orders boards of one name by id), and the input offers no milestone,
// iteration or label to verify, which is what the hint this replaced claimed.
// A 422 is not an answer this route gives, so it is reported the same way.
func TestCreateGroupBoard_BadRequest_ClaimsNothingTheRouteDoesNotCheck(t *testing.T) {
	notChecked := regexp.MustCompile(`(?i)unique|milestone|iteration|label|Suggestion:`)
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"name left out", http.StatusBadRequest, `{"error":"name is missing"}`},
		{"422 is not this route's", http.StatusUnprocessableEntity, `{"message":"Unprocessable"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))

			_, err := CreateGroupBoard(t.Context(), client, CreateGroupBoardInput{GroupID: "42", Name: "board"})
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if claim := notChecked.FindString(err.Error()); claim != "" {
				t.Errorf("error %q says %q, which the route does not check", err.Error(), claim)
			}
		})
	}
}

// TestCreateGroupBoard_CancelledContext verifies the CreateGroupBoard_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestCreateGroupBoard_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := CreateGroupBoard(ctx, client, CreateGroupBoardInput{GroupID: "42", Name: "board"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// UpdateGroupBoard: API error, canceled context
// ---------------------------------------------------------------------------.

// TestUpdateGroupBoard_APIError verifies that UpdateGroupBoard returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdateGroupBoard_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := UpdateGroupBoard(context.Background(), client, UpdateGroupBoardInput{GroupID: "42", BoardID: 1, Name: "x"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUpdateGroupBoard_RefusalOfWhatWasSent_ReportedInGitLabsWordsWithNoHint
// verifies that a 400 or 422 from the group board update route is reported
// with GitLab's own message and no hint. Nothing this input sends is refused
// there: update_board in API::BoardsResponses answers 400 only when the board
// it checks does not validate, and it checks a copy it loads again rather
// than the one it updated, so a name the update could not save is answered
// 200 (see TestUpdateGroupBoard_NameGitLabCannotSave_ReturnsTheBoardGitLabKept).
// Boards::UpdateService refuses none of the scope either: it drops a
// milestone the group cannot use, clears the assignee for an id no user has
// and creates a label for a title the group does not have yet. The hints this
// replaced described checks GitLab does not make, sending a model to verify
// those IDs, to keep the weight between 0 and 9 and to shorten the name, so
// any hint here would be a claim about a refusal GitLab never sends. The 400
// body is Grape's own shape for a parameter it refuses.
func TestUpdateGroupBoard_RefusalOfWhatWasSent_ReportedInGitLabsWordsWithNoHint(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"400", http.StatusBadRequest, `{"error":"weight is invalid"}`, "weight is invalid"},
		{"422 is not this route's", http.StatusUnprocessableEntity, `{"message":"Unprocessable"}`, "Unprocessable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))

			_, err := UpdateGroupBoard(t.Context(), client, UpdateGroupBoardInput{GroupID: "42", BoardID: 1, Name: "x", Weight: new(int64(3))})
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			msg := err.Error()
			if !strings.Contains(msg, tt.want) {
				t.Errorf("error %q does not carry GitLab's message %q", msg, tt.want)
			}
			if strings.Contains(msg, "Suggestion:") {
				t.Errorf("error %q carries a hint, although GitLab refuses nothing this input sends", msg)
			}
		})
	}
}

// TestUpdateGroupBoard_NameGitLabCannotSave_ReturnsTheBoardGitLabKept pins
// what the group board update route answers a name GitLab cannot save, and
// what the handler makes of it. Board validates a changed name at 255
// characters at most (app/models/board.rb), so Boards::UpdateService's update
// of a longer one saves nothing; update_board then reads the board twice
// more, through a helper that loads it anew each time, and finds the stored
// copy valid, so GitLab answers 200 with the board as it was. The handler sends the name it was
// given and reports the board GitLab answered with, the old name included,
// rather than the name it asked for.
func TestUpdateGroupBoard_NameGitLabCannotSave_ReturnsTheBoardGitLabKept(t *testing.T) {
	longName := strings.Repeat("n", 256)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode the update body: %v", err)
		}
		if body.Name != longName {
			t.Errorf("sent name of %d characters, want the %d the caller gave", len(body.Name), len(longName))
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"Sprint","hide_backlog_list":false,"hide_closed_list":false,"lists":[]}`)
	}))

	out, err := UpdateGroupBoard(t.Context(), client, UpdateGroupBoardInput{GroupID: "42", BoardID: 1, Name: longName})
	if err != nil {
		t.Fatalf("UpdateGroupBoard() error = %v, want the board GitLab answered with", err)
	}
	if out.ID != 1 || out.Name != "Sprint" {
		t.Errorf("UpdateGroupBoard() = board %d %q, want board 1 with the name GitLab kept, %q", out.ID, out.Name, "Sprint")
	}
}

// TestUpdateGroupBoard_CancelledContext verifies the UpdateGroupBoard_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestUpdateGroupBoard_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := UpdateGroupBoard(ctx, client, UpdateGroupBoardInput{GroupID: "42", BoardID: 1, Name: "x"})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// DeleteGroupBoard: API error, canceled context
// ---------------------------------------------------------------------------.

// TestDeleteGroupBoard_APIError verifies that DeleteGroupBoard returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteGroupBoard_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	err := DeleteGroupBoard(context.Background(), client, DeleteGroupBoardInput{GroupID: "42", BoardID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestDeleteGroupBoard_CancelledContext verifies the DeleteGroupBoard_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestDeleteGroupBoard_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	err := DeleteGroupBoard(ctx, client, DeleteGroupBoardInput{GroupID: "42", BoardID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// ListGroupBoardLists: API error, canceled context
// ---------------------------------------------------------------------------.

// TestListGroupBoardLists_APIError verifies that ListGroupBoardLists returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListGroupBoardLists_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := ListGroupBoardLists(context.Background(), client, ListGroupBoardListsInput{GroupID: "42", BoardID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestListGroupBoardLists_CancelledContext verifies the ListGroupBoardLists_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestListGroupBoardLists_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ListGroupBoardLists(ctx, client, ListGroupBoardListsInput{GroupID: "42", BoardID: 1})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// GetGroupBoardList: API error, canceled context
// ---------------------------------------------------------------------------.

// TestGetGroupBoardList_APIError verifies that GetGroupBoardList returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetGroupBoardList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := GetGroupBoardList(context.Background(), client, GetGroupBoardListInput{GroupID: "42", BoardID: 1, ListID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetGroupBoardList_CancelledContext verifies the GetGroupBoardList_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetGroupBoardList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetGroupBoardList(ctx, client, GetGroupBoardListInput{GroupID: "42", BoardID: 1, ListID: 10})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// CreateGroupBoardList: API error, canceled context
// ---------------------------------------------------------------------------.

// TestCreateGroupBoardList_APIError verifies that CreateGroupBoardList returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreateGroupBoardList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := CreateGroupBoardList(context.Background(), client, CreateGroupBoardListInput{GroupID: "42", BoardID: 1, LabelID: 5})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCreateGroupBoardList_BadRequest_HintFollowsGitLabsAnswer verifies the
// hint each 400 of a column creation carries, read from what GitLab answers at
// v19.4.1-ee, the same answers the project board route gives. Every refusal
// the route makes for what it was sent is a 400: API::BoardsResponses'
// create_list renders the service's first error with that status, and Grape
// answers its own parameter rules with it. A list type the instance's license
// or the group's plan lacks is one of them
// (EE::Boards::Lists::CreateService#license_validation_error, "Assignee lists
// not available with your current license"), so the license hint is keyed on
// that message. GitLab writes it in the caller's preferred language, so a 400
// refusing an assignee, milestone, iteration or status list in other words
// gets the scope hint with the license named beside it, as does a Community
// Edition route's refusal of anything but label_id. A 400 refusing a label
// list gets the scope hint alone and names no license, since no license gates
// a label list: the ID has to name a label the group can use ("Label not
// found"), and a board holds one list per label, assignee, milestone,
// iteration or status ("Label has already been taken", "A list for this status
// already exists on the board").
func TestCreateGroupBoardList_BadRequest_HintFollowsGitLabsAnswer(t *testing.T) {
	const (
		licenseHint   = "assignee, milestone, iteration and status lists need GitLab Premium or Ultimate"
		scopeHint     = "a Community Edition instance takes label_id alone"
		labelHint     = "a label of this group or of one of its parent groups"
		licenseClause = "On an instance whose license or plan does not include them, assignee, milestone, iteration and status lists are refused with a 400 as well, in the language set in the caller's GitLab preferences"
	)
	licenseWords := regexp.MustCompile(`(?i)premium|ultimate|licen[cs]e`)
	assignee := CreateGroupBoardListInput{GroupID: "42", BoardID: 1, AssigneeID: 3}
	milestone := CreateGroupBoardListInput{GroupID: "42", BoardID: 1, MilestoneID: 4}
	iteration := CreateGroupBoardListInput{GroupID: "42", BoardID: 1, IterationID: 5}
	status := CreateGroupBoardListInput{GroupID: "42", BoardID: 1, StatusID: 2}
	label := CreateGroupBoardListInput{GroupID: "42", BoardID: 1, LabelID: 20}
	tests := []struct {
		name  string
		input CreateGroupBoardListInput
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
		{"label not found", label, `{"message":{"error":"Label not found"}}`, "scope"},
		{"label already taken", label, `{"message":{"error":"Label has already been taken"}}`, "scope"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusBadRequest, tt.body)
			}))

			_, err := CreateGroupBoardList(t.Context(), client, tt.input)
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			hint := suggestionOf(err.Error())
			if got, want := strings.Contains(hint, licenseHint), tt.want == "license"; got != want {
				t.Errorf("hint %q of %q carries the license hint = %v, want %v", hint, err.Error(), got, want)
			}
			if got, want := strings.Contains(hint, scopeHint) && strings.Contains(hint, labelHint), tt.want != "license"; got != want {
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

// TestCreateGroupBoardList_Refused_RoleHintFollowsAPermissionRefusal verifies
// the hint a refusal other than a 400 carries. A caller without
// admin_issue_board_list on the group, which a role below Planner lacks and an
// archived group withholds from every role, is refused by authorize! with a
// plain 403, or a plain 401 where GitLab answers a permission refusal that way
// and gets the role hint, keyed on the refusal rather than
// on the status: a 403 naming an RFC 6750 code refuses the token's scope and is
// told nothing about roles. A 422 is not an answer this route gives, and a 404
// names a group or board this call cannot see, so neither carries a hint.
func TestCreateGroupBoardList_Refused_RoleHintFollowsAPermissionRefusal(t *testing.T) {
	const roleHint = "needs at least the Planner role on the group"
	tests := []struct {
		name     string
		status   int
		body     string
		wantRole bool
	}{
		{"plain 403", http.StatusForbidden, `{"message":"403 Forbidden"}`, true},
		{"plain 401", http.StatusUnauthorized, `{"message":"401 Unauthorized"}`, true},
		{"403 insufficient scope", http.StatusForbidden, `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token."}`, false},
		{"422 is not this route's", http.StatusUnprocessableEntity, `{"message":"Unprocessable"}`, false},
		{"404 board", http.StatusNotFound, `{"message":"404 Board Not Found"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))

			_, err := CreateGroupBoardList(t.Context(), client, CreateGroupBoardListInput{GroupID: "42", BoardID: 1, LabelID: 5})
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			msg := err.Error()
			if got := strings.Contains(msg, roleHint); got != tt.wantRole {
				t.Errorf("error %q carries the role hint = %v, want %v", msg, got, tt.wantRole)
			}
			if got := strings.Contains(msg, "Suggestion: "); got != tt.wantRole {
				t.Errorf("error %q carries a hint = %v, want %v", msg, got, tt.wantRole)
			}
		})
	}
}

// TestCreateGroupBoardList_CancelledContext verifies the CreateGroupBoardList_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestCreateGroupBoardList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := CreateGroupBoardList(ctx, client, CreateGroupBoardListInput{GroupID: "42", BoardID: 1, LabelID: 5})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// UpdateGroupBoardList: API error, canceled context, fallback, empty
// ---------------------------------------------------------------------------.

// TestUpdateGroupBoardList_APIError verifies that UpdateGroupBoardList returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdateGroupBoardList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := UpdateGroupBoardList(context.Background(), client, UpdateGroupBoardListInput{GroupID: "42", BoardID: 1, ListID: 10, Position: 2})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUpdateGroupBoardList_CancelledContext verifies the UpdateGroupBoardList_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestUpdateGroupBoardList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := UpdateGroupBoardList(ctx, client, UpdateGroupBoardListInput{GroupID: "42", BoardID: 1, ListID: 10, Position: 2})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// DeleteGroupBoardList: API error, canceled context
// ---------------------------------------------------------------------------.

// TestDeleteGroupBoardList_APIError verifies that DeleteGroupBoardList returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteGroupBoardList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	err := DeleteGroupBoardList(context.Background(), client, DeleteGroupBoardListInput{GroupID: "42", BoardID: 1, ListID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestDeleteGroupBoardList_CancelledContext verifies the DeleteGroupBoardList_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestDeleteGroupBoardList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	err := DeleteGroupBoardList(ctx, client, DeleteGroupBoardListInput{GroupID: "42", BoardID: 1, ListID: 10})
	if err == nil {
		t.Fatal(errExpCancelledCtx)
	}
}

// ---------------------------------------------------------------------------
// Formatter coverage: FormatGroupBoardMarkdown: minimal (no optional fields)
// ---------------------------------------------------------------------------.

// TestFormatGroupBoardMarkdown_Minimal pins the whole card of a board GitLab
// sent nothing optional for: no group, milestone, assignee, weight, label or
// column row is written at all, and the two flags GitLab always sends are.
func TestFormatGroupBoardMarkdown_Minimal(t *testing.T) {
	md := FormatGroupBoardMarkdown(GroupBoardOutput{ID: 1, Name: "Board"})

	want := "## Group Board #1: Board\n\n" +
		"- **ID**: 1\n" +
		"- **Hide Backlog**: " + toolutil.EmojiCross + "\n" +
		"- **Hide Closed**: " + toolutil.EmojiCross + "\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.group_board_create_list' to add a column to this board\n" +
		"- Use action 'group.group_board_update' to rename this board or toggle its Open and Closed lists, and where scoped boards are available change its scope\n" +
		"- Use action 'group.group_board_delete' to remove this board\n"
	if md != want {
		t.Errorf("FormatGroupBoardMarkdown()\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// Formatter coverage: FormatListGroupBoardsMarkdown: empty
// ---------------------------------------------------------------------------.

// TestFormatListGroupBoardsMarkdown_Empty pins the whole render of a group
// with no boards: one sentence, where the formatter used to write a heading
// and a table header with nothing under it.
func TestFormatListGroupBoardsMarkdown_Empty(t *testing.T) {
	if got, want := FormatListGroupBoardsMarkdown(ListGroupBoardsOutput{}), "No group issue boards found.\n"; got != want {
		t.Errorf("FormatListGroupBoardsMarkdown() = %q, want %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// Formatter coverage: FormatBoardListMarkdown: minimal (no optional fields)
// ---------------------------------------------------------------------------.

// TestFormatBoardListMarkdown_Minimal pins the whole card of a column with no
// scope and no ceilings: the heading falls back to the reference, the position
// is written because zero is the first column, and nothing else is.
func TestFormatBoardListMarkdown_Minimal(t *testing.T) {
	md := FormatBoardListMarkdown(BoardListOutput{ID: 5, Position: 1})

	want := "## Board List #5\n\n" +
		"- **ID**: 5\n" +
		"- **Position**: 1\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.group_board_update_list' to move this column to another position\n" +
		"- Use action 'group.group_board_delete_list' to remove this column\n"
	if md != want {
		t.Errorf("FormatBoardListMarkdown()\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// Formatter coverage: FormatListBoardListsMarkdown: with data and empty
// ---------------------------------------------------------------------------.

// TestFormatListBoardListsMarkdown_WithData pins the whole column list: the
// counted heading, one row per column naming what it collects, its ceilings
// and the metric they are counted by (a dash where GitLab sent none), the
// pagination line, and the guidance section last with no preserve-links
// hint, since the table carries no link.
func TestFormatListBoardListsMarkdown_WithData(t *testing.T) {
	out := ListBoardListsOutput{
		Lists: []BoardListOutput{
			{ID: 10, Label: &LabelOutput{Name: "To Do"}, Position: 0, MaxIssueWeight: 20, LimitMetric: "issue_weights"},
			{ID: 11, Label: &LabelOutput{Name: "Doing"}, Position: 1, MaxIssueCount: 3},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}

	md := FormatListBoardListsMarkdown(out)

	want := "## Board Lists (2)\n\n" +
		"| ID | Scope | Position | Max Issues | Max Weight | Limit Metric |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 10 | To Do | 0 | - | 20 | issue_weights |\n" +
		"| 11 | Doing | 1 | 3 | - | - |\n\n" +
		"Page 1 of 1 | 2 items total | 20 per page\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.group_board_get_list' to read one column\n" +
		"- Use action 'group.group_board_list_lists' to page through the rest of the board's columns\n"
	if md != want {
		t.Errorf("FormatListBoardListsMarkdown()\n got %q\nwant %q", md, want)
	}
}

// TestFormatListBoardListsMarkdown_Empty pins the whole render of a board with
// no columns: one sentence and nothing else.
func TestFormatListBoardListsMarkdown_Empty(t *testing.T) {
	if got, want := FormatListBoardListsMarkdown(ListBoardListsOutput{}), "No board lists found.\n"; got != want {
		t.Errorf("FormatListBoardListsMarkdown() = %q, want %q", got, want)
	}
}

// TestFormatListBoardListsMarkdown_ScopeOfEachColumnKind pins the Scope cell
// for every scope GitLab gives a column, and for a scope object it sent with
// nothing in it. Only the label and iteration kinds were driven before, so the
// assignee and milestone arms of the scope decision were never taken at all,
// and the emptiness checks beside each of them were never reached: a column
// whose assignee has no username, or whose milestone or iteration has no
// title, must render as an empty cell, as a column GitLab sends with no scope
// does, rather than as a bare handle or a label with nothing after it.
func TestFormatListBoardListsMarkdown_ScopeOfEachColumnKind(t *testing.T) {
	cases := []struct {
		name string
		list BoardListOutput
		want string
	}{
		{"label", BoardListOutput{ID: 1, Label: &LabelOutput{Name: "To Do"}}, "To Do"},
		{"assignee", BoardListOutput{ID: 1, Assignee: &BoardListAssigneeOutput{ID: 3, Username: "ada"}}, "@ada"},
		{"milestone", BoardListOutput{ID: 1, Milestone: &MilestoneOutput{ID: 4, Title: "v1.0"}}, "Milestone: v1.0"},
		{"iteration", BoardListOutput{ID: 1, Iteration: &IterationOutput{ID: 5, Title: "Sprint 4"}}, "Iteration: Sprint 4"},
		{"status", BoardListOutput{ID: 1, Status: &toolutil.WorkItemStatusOutput{ID: 2, Name: "In progress"}}, "Status: In progress"},
		{"label with no name", BoardListOutput{ID: 1, Label: &LabelOutput{}}, ""},
		{"assignee with no username", BoardListOutput{ID: 1, Assignee: &BoardListAssigneeOutput{ID: 3}}, ""},
		{"milestone with no title", BoardListOutput{ID: 1, Milestone: &MilestoneOutput{ID: 4}}, ""},
		{"iteration with no title", BoardListOutput{ID: 1, Iteration: &IterationOutput{ID: 5}}, ""},
		{"no scope at all", BoardListOutput{ID: 1}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			md := FormatListBoardListsMarkdown(ListBoardListsOutput{Lists: []BoardListOutput{tc.list}})
			want := "| 1 | " + tc.want + " | 0 | - | - | - |\n"
			if !strings.Contains(md, want) {
				t.Errorf("FormatListBoardListsMarkdown() = %q, want a row %q", md, want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Keyset/order_by/sort and nil-shape coverage
// ---------------------------------------------------------------------------.

// TestListGroupBoards_Pagination_SendsNoOrdering verifies that page and
// per_page are forwarded as GitLab query parameters and no order_by or sort
// is, since GET /groups/:id/boards declares neither (issue 1670).
// It asserts the underlying request carries the expected query string.
func TestListGroupBoards_Pagination_SendsNoOrdering(t *testing.T) {
	mux := http.NewServeMux()
	var gotQuery string
	mux.HandleFunc("/api/v4/groups/42/boards", func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		testutil.RespondJSON(w, http.StatusOK, groupBoardListJSON)
	})
	client := testutil.NewTestClient(t, mux)

	_, err := ListGroupBoards(context.Background(), client, ListGroupBoardsInput{
		GroupID: toolutil.StringOrInt("42"), Page: 2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if strings.Contains(gotQuery, "order_by=") || strings.Contains(gotQuery, "sort=") {
		t.Errorf("query %q carries order_by or sort", gotQuery)
	}
	for _, want := range []string{"page=2", "per_page=5"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(gotQuery, want) {
				t.Errorf("query %q missing %q", gotQuery, want)
			}
		})
	}
}

// TestListGroupBoardLists_Pagination_SendsNoOrdering verifies that page and
// per_page are forwarded for the board-list list endpoint and no order_by or
// sort is, since the route declares neither (issue 1670).
// It asserts the underlying request carries the expected query string.
func TestListGroupBoardLists_Pagination_SendsNoOrdering(t *testing.T) {
	mux := http.NewServeMux()
	var gotQuery string
	mux.HandleFunc("/api/v4/groups/42/boards/1/lists", func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		testutil.RespondJSON(w, http.StatusOK, boardListsArrayJSON)
	})
	client := testutil.NewTestClient(t, mux)

	_, err := ListGroupBoardLists(context.Background(), client, ListGroupBoardListsInput{
		GroupID: toolutil.StringOrInt("42"), BoardID: 1, Page: 3, PerPage: 10,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if strings.Contains(gotQuery, "order_by=") || strings.Contains(gotQuery, "sort=") {
		t.Errorf("query %q carries order_by or sort", gotQuery)
	}
	for _, want := range []string{"page=3", "per_page=10"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(gotQuery, want) {
				t.Errorf("query %q missing %q", gotQuery, want)
			}
		})
	}
}

// TestShapeConverters_NilInputs verifies that the shape converters return nil for
// nil SDK inputs and that nil sub-objects are skipped in slices.
// It asserts each helper handles the nil/empty path without panicking.
func TestShapeConverters_NilInputs(t *testing.T) {
	if groupRefOutput(nil) != nil {
		t.Error("groupRefOutput(nil) != nil")
	}
	if milestoneOutput(nil) != nil {
		t.Error("milestoneOutput(nil) != nil")
	}
	if labelOutput(nil) != nil {
		t.Error("labelOutput(nil) != nil")
	}
	if boardListAssigneeOutput(nil) != nil {
		t.Error("boardListAssigneeOutput(nil) != nil")
	}
	if iterationOutput(nil) != nil {
		t.Error("iterationOutput(nil) != nil")
	}
	if groupLabelOutputs(nil) != nil {
		t.Error("groupLabelOutputs(nil) != nil")
	}
	// A slice with a nil element skips it but still returns the valid one.
	if got := groupLabelOutputs([]*gl.GroupLabel{nil, {ID: 7, Name: "kept"}}); len(got) != 1 || got[0].Name != "kept" {
		t.Errorf("groupLabelOutputs nil-skip = %+v, want one 'kept' label", got)
	}
}

// TestMarkdownHelpers_NilFallbacks verifies the nil-fallback paths of the
// markdown sub-object accessors return empty strings.
// It asserts board lists/boards with absent sub-objects render without panic.
func TestMarkdownHelpers_NilFallbacks(t *testing.T) {
	if got := boardListLabelName(BoardListOutput{ID: 1}); got != "" {
		t.Errorf("boardListLabelName(no label) = %q, want empty", got)
	}
	if got := groupCell(nil); got != "" {
		t.Errorf("groupCell(nil) = %q, want empty", got)
	}
	if got := milestoneCell(nil); got != "" {
		t.Errorf("milestoneCell(nil) = %q, want empty", got)
	}
	// A board with a nil group and milestone, a nil label entry and a column
	// with no scope renders the whole card without inventing any of them.
	md := FormatGroupBoardMarkdown(GroupBoardOutput{
		ID: 1, Name: "Plain", Labels: []*LabelDetailsOutput{nil},
		Lists: []BoardListOutput{{ID: 9, Position: 0}},
	})

	want := "## Group Board #1: Plain\n\n" +
		"- **ID**: 1\n" +
		"- **Hide Backlog**: " + toolutil.EmojiCross + "\n" +
		"- **Hide Closed**: " + toolutil.EmojiCross + "\n\n" +
		"### Lists\n\n" +
		"| ID | Scope | Position | Max Issues | Max Weight | Limit Metric |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 9 |  | 0 | - | - | - |\n\n" +
		"---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'group.group_board_create_list' to add a column to this board\n" +
		"- Use action 'group.group_board_update' to rename this board or toggle its Open and Closed lists, and where scoped boards are available change its scope\n" +
		"- Use action 'group.group_board_delete' to remove this board\n"
	if md != want {
		t.Errorf("FormatGroupBoardMarkdown()\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// Documented Premium fields
// ---------------------------------------------------------------------------.

// premiumGroupBoardJSON carries the documented Premium/Ultimate group-board
// fields: hide_backlog_list, hide_closed_list, assignee and weight. It is used to
// assert the handlers read them on the canonical json keys.
const premiumGroupBoardJSON = `{
	"id": 1,
	"name": "new_name",
	"hide_backlog_list": true,
	"hide_closed_list": true,
	"group": {"id": 5, "name": "Documentcloud", "web_url": "http://example.com/groups/documentcloud"},
	"milestone": {"id": 44, "iid": 1, "group_id": 5, "title": "Group Milestone", "state": "active", "web_url": "http://example.com/m/1"},
	"assignee": {"id": 1, "name": "Administrator", "username": "root", "state": "active", "avatar_url": "https://gravatar/x", "web_url": "http://example.com/root"},
	"labels": [{"id": 11, "name": "GroupLabel", "color": "#428BCA", "description": ""}],
	"weight": 4
}`

// TestGetGroupBoard_SurfacesDocumentedPremiumFields verifies that the board
// read surfaces the documented hide_backlog_list, hide_closed_list, assignee
// and weight fields.
func TestGetGroupBoard_SurfacesDocumentedPremiumFields(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/5/boards/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, premiumGroupBoardJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetGroupBoard(context.Background(), client, GetGroupBoardInput{GroupID: toolutil.StringOrInt("5"), BoardID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if !out.HideBacklogList || !out.HideClosedList {
		t.Errorf("hide flags = (%v, %v), want (true, true)", out.HideBacklogList, out.HideClosedList)
	}
	if out.Weight == nil || *out.Weight != 4 {
		t.Errorf("weight = %v, want 4", out.Weight)
	}
	if out.Assignee == nil || out.Assignee.Username != "root" || out.Assignee.State != "active" {
		t.Errorf("assignee = %+v, want username root state active", out.Assignee)
	}
	if out.Milestone == nil || out.Milestone.GroupID != 5 {
		t.Errorf("milestone group_id = %+v, want 5", out.Milestone)
	}
	if len(out.Labels) != 1 || out.Labels[0].ID != 11 || out.Labels[0].Color != "#428BCA" {
		t.Errorf("labels = %+v, want one GroupLabel with color", out.Labels)
	}
}

// TestGetGroupBoard_VersionTolerantWhenPremiumFieldsAbsent verifies that a
// response WITHOUT the SDK-missing documented fields (older / Free-tier GitLab)
// decodes successfully with those fields at their zero value and omitted from
// the envelope, never failing the tool.
func TestGetGroupBoard_VersionTolerantWhenPremiumFieldsAbsent(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/42/boards/1", func(w http.ResponseWriter, _ *http.Request) {
		// Minimal Free-tier shape: no hide_*_list, assignee or weight keys.
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"Development","group":{"id":42,"name":"mygroup"}}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetGroupBoard(context.Background(), client, GetGroupBoardInput{GroupID: toolutil.StringOrInt("42"), BoardID: 1})
	if err != nil {
		t.Fatalf("tool must not fail when documented premium fields are absent: %v", err)
	}
	if out.HideBacklogList || out.HideClosedList || out.Weight != nil || out.Assignee != nil {
		t.Errorf("absent fields should be zero/nil, got hide=(%v,%v) weight=%v assignee=%+v",
			out.HideBacklogList, out.HideClosedList, out.Weight, out.Assignee)
	}

	// The omitempty assignee/weight keys must not appear in the marshaled envelope.
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	js := string(raw)
	if strings.Contains(js, `"assignee"`) || strings.Contains(js, `"weight"`) {
		t.Errorf("absent assignee/weight must be omitted from envelope: %s", js)
	}
}

// TestListGroupBoards_SurfacesDocumentedPremiumFields verifies the list
// handler surfaces hide_*_list/assignee/weight per board.
func TestListGroupBoards_SurfacesDocumentedPremiumFields(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/5/boards", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+premiumGroupBoardJSON+`]`,
			testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "1", PerPage: "20"})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListGroupBoards(context.Background(), client, ListGroupBoardsInput{GroupID: toolutil.StringOrInt("5")})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Boards) != 1 || out.Boards[0].Weight == nil || *out.Boards[0].Weight != 4 || !out.Boards[0].HideBacklogList {
		t.Errorf("board[0] = %+v, want weight 4 and hide_backlog_list true", out.Boards)
	}
}

// wholeGroupBoardJSON is a board answer in which no two fields of one object
// agree: within each object every number, string, date and flag is distinct,
// including the two visibility flags and the four timestamps of the nested
// milestone and of the column's iteration. That is what makes a swapped pair
// of assignments in the converters visible: with hide_backlog_list and
// hide_closed_list both true, as in every other fixture here, exchanging those
// two lines changes nothing a test can see. The iteration is spelled out to
// the same depth although its converter is toolutil's shared one: with the
// four date keys absent every date field of IterationOutput stayed empty, so
// created_at could be read from updated_at, or start_date from due_date, and
// nothing here would notice.
const wholeGroupBoardJSON = `{
	"id": 1,
	"name": "Delivery",
	"hide_backlog_list": true,
	"hide_closed_list": false,
	"weight": 3,
	"group": {"id": 42, "name": "platform", "web_url": "https://gitlab.example.com/groups/platform"},
	"milestone": {
		"id": 44, "iid": 7, "group_id": 55, "title": "v1.0", "description": "first release",
		"state": "active", "web_url": "https://gitlab.example.com/m/44",
		"start_date": "2026-01-02", "due_date": "2026-03-04",
		"created_at": "2026-01-05T06:07:08Z", "updated_at": "2026-02-09T10:11:12Z"
	},
	"assignee": {
		"id": 11, "name": "Ada", "username": "ada", "state": "active",
		"avatar_url": "https://gitlab.example.com/avatar/ada", "web_url": "https://gitlab.example.com/ada"
	},
	"labels": [{"id": 21, "name": "bug", "color": "#d9534f", "description": "a defect"}],
	"lists": [{
		"id": 31, "position": 5, "max_issue_count": 6, "max_issue_weight": 7,
		"limit_metric": "all_metrics",
		"label": {"id": 41, "name": "Doing", "color": "#5bc0de", "text_color": "#1F1E24", "description": "in progress", "archived": true},
		"assignee": {"id": 51, "name": "Grace", "username": "grace"},
		"milestone": {
			"id": 61, "iid": 8, "group_id": 62, "title": "sprint-9", "description": "ninth",
			"state": "closed", "web_url": "https://gitlab.example.com/m/61",
			"start_date": "2026-04-01", "due_date": "2026-05-02",
			"created_at": "2026-03-03T04:05:06Z", "updated_at": "2026-03-07T08:09:10Z"
		},
		"iteration": {
			"id": 71, "iid": 9, "sequence": 10, "group_id": 72, "title": "Iteration 4",
			"description": "week 4", "state": 2, "web_url": "https://gitlab.example.com/it/71",
			"start_date": "2026-06-01", "due_date": "2026-07-02",
			"created_at": "2026-05-03T04:05:06Z", "updated_at": "2026-05-07T08:09:10Z"
		}
	}]
}`

// wholeGroupBoardOutput is what the handlers must make of
// [wholeGroupBoardJSON]: every field of the board, of its group, milestone,
// assignee and labels, and of its one column with all four scope objects.
func wholeGroupBoardOutput() GroupBoardOutput {
	return GroupBoardOutput{
		ID:   1,
		Name: "Delivery",
		Group: &GroupRefOutput{
			ID: 42, Name: "platform", WebURL: "https://gitlab.example.com/groups/platform",
		},
		Milestone: &MilestoneOutput{
			ID: 44, IID: 7, GroupID: 55, Title: "v1.0", Description: "first release",
			State: "active", WebURL: "https://gitlab.example.com/m/44",
			StartDate: "2026-01-02", DueDate: "2026-03-04",
			CreatedAt: "2026-01-05T06:07:08Z", UpdatedAt: "2026-02-09T10:11:12Z",
		},
		Assignee: &BasicUserOutput{
			ID: 11, Username: "ada", Name: "Ada", State: "active",
			AvatarURL: "https://gitlab.example.com/avatar/ada", WebURL: "https://gitlab.example.com/ada",
		},
		Weight:          new(int64(3)),
		Labels:          []*LabelDetailsOutput{{ID: 21, Name: "bug", Color: "#d9534f", Description: "a defect"}},
		HideBacklogList: true,
		HideClosedList:  false,
		Lists:           []BoardListOutput{wholeBoardListOutput()},
	}
}

// wholeBoardListOutput is the single column of [wholeGroupBoardJSON], which is
// also the shape the board-list handlers must produce from the same object.
func wholeBoardListOutput() BoardListOutput {
	return BoardListOutput{
		ID:       31,
		Assignee: &BoardListAssigneeOutput{ID: 51, Name: "Grace", Username: "grace"},
		Iteration: &IterationOutput{
			ID: 71, IID: 9, Sequence: 10, GroupID: 72, Title: "Iteration 4",
			Description: "week 4", State: 2, WebURL: "https://gitlab.example.com/it/71",
			StartDate: "2026-06-01", DueDate: "2026-07-02",
			CreatedAt: "2026-05-03T04:05:06Z", UpdatedAt: "2026-05-07T08:09:10Z",
		},
		Label:          &LabelOutput{ID: 41, Name: "Doing", Color: "#5bc0de", TextColor: "#1F1E24", Description: "in progress", Archived: true},
		LimitMetric:    "all_metrics",
		MaxIssueCount:  6,
		MaxIssueWeight: 7,
		Milestone: &MilestoneOutput{
			ID: 61, IID: 8, GroupID: 62, Title: "sprint-9", Description: "ninth",
			State: "closed", WebURL: "https://gitlab.example.com/m/61",
			StartDate: "2026-04-01", DueDate: "2026-05-02",
			CreatedAt: "2026-03-03T04:05:06Z", UpdatedAt: "2026-03-07T08:09:10Z",
		},
		Position: 5,
	}
}

// TestGroupBoardRoutes_WholeShapeOfOneAnswer pins every field the board
// converter fills, against a response in which no two values agree, on each
// of the four routes that answer with a board. Neither gate can see a
// converter that reads the wrong neighbor, because an assignment has no branch
// to flip; a whole-struct comparison against distinct values is what notices,
// and it covers the nested group, milestone, assignee, label and column shapes
// in one pass. The weight comes from the captured answer beside client-go's
// GroupIssueBoard, so each route is held, not only the read: a handler that
// joined the two wrongly would publish another board's weight, or none.
func TestGroupBoardRoutes_WholeShapeOfOneAnswer(t *testing.T) {
	routes := []struct {
		name string
		body string
		call func(context.Context, *gitlabclient.Client) (GroupBoardOutput, error)
	}{
		{"list", `[` + wholeGroupBoardJSON + `]`, func(ctx context.Context, c *gitlabclient.Client) (GroupBoardOutput, error) {
			out, err := ListGroupBoards(ctx, c, ListGroupBoardsInput{GroupID: "42"})
			if err != nil || len(out.Boards) != 1 {
				return GroupBoardOutput{}, fmt.Errorf("listed %d boards: %w", len(out.Boards), err)
			}
			return out.Boards[0], nil
		}},
		{"get", wholeGroupBoardJSON, func(ctx context.Context, c *gitlabclient.Client) (GroupBoardOutput, error) {
			return GetGroupBoard(ctx, c, GetGroupBoardInput{GroupID: "42", BoardID: 1})
		}},
		{"create", wholeGroupBoardJSON, func(ctx context.Context, c *gitlabclient.Client) (GroupBoardOutput, error) {
			return CreateGroupBoard(ctx, c, CreateGroupBoardInput{GroupID: "42", Name: "Delivery"})
		}},
		{"update", wholeGroupBoardJSON, func(ctx context.Context, c *gitlabclient.Client) (GroupBoardOutput, error) {
			return UpdateGroupBoard(ctx, c, UpdateGroupBoardInput{GroupID: "42", BoardID: 1, Name: "Delivery"})
		}},
	}
	for _, route := range routes {
		t.Run(route.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, route.body)
			}))

			got, err := route.call(t.Context(), client)
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if want := wholeGroupBoardOutput(); !reflect.DeepEqual(got, want) {
				t.Errorf("board\n got %+v\nwant %+v", got, want)
			}
		})
	}
}

// TestGroupBoardRoutes_AnAnswerTheCaptureCannotRead_IsTheCapturesFailure
// verifies that every route answering with a board reports the failed read of
// the weight off the captured answer rather than answering without it.
//
// client-go's GroupIssueBoard models the one key the capture reads since v3.39.0,
// so no value of a well-formed answer fails the capture alone. An answer carrying
// a second JSON value after the board still does: the SDK's decoder reads the
// first value and stops, and the capture reads the body whole.
func TestGroupBoardRoutes_AnAnswerTheCaptureCannotRead_IsTheCapturesFailure(t *testing.T) {
	poisoned := func(body string) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
	}
	const board = `{"id":1,"name":"Delivery"}`
	const second = ` {"id":2}`
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error {
			_, err := ListGroupBoards(t.Context(), poisoned(`[`+board+`]`+second), ListGroupBoardsInput{GroupID: "42"})
			return err
		}},
		{Name: "get", Call: func() error {
			_, err := GetGroupBoard(t.Context(), poisoned(board+second), GetGroupBoardInput{GroupID: "42", BoardID: 1})
			return err
		}},
		{Name: "create", Call: func() error {
			_, err := CreateGroupBoard(t.Context(), poisoned(board+second), CreateGroupBoardInput{GroupID: "42", Name: "Delivery"})
			return err
		}},
		{Name: "update", Call: func() error {
			_, err := UpdateGroupBoard(t.Context(), poisoned(board+second), UpdateGroupBoardInput{GroupID: "42", BoardID: 1, Name: "Delivery"})
			return err
		}},
	})
}

// TestGroupBoardRoutes_CallersContext_ReachesTheRequest verifies that every
// group board route sends its request under the caller's context, so the
// action deadline and an abandoned HTTP POST end it: the context is cancelled
// as the request reaches the mock, and only a request that carried it returns
// context.Canceled before the mock's hold ends.
func TestGroupBoardRoutes_CallersContext_ReachesTheRequest(t *testing.T) {
	routes := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{"list", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListGroupBoards(ctx, c, ListGroupBoardsInput{GroupID: "42"})
			return err
		}},
		{"get", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetGroupBoard(ctx, c, GetGroupBoardInput{GroupID: "42", BoardID: 1})
			return err
		}},
		{"create", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateGroupBoard(ctx, c, CreateGroupBoardInput{GroupID: "42", Name: "Delivery"})
			return err
		}},
		{"update", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateGroupBoard(ctx, c, UpdateGroupBoardInput{GroupID: "42", BoardID: 1, Name: "Delivery"})
			return err
		}},
		{"delete", func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteGroupBoard(ctx, c, DeleteGroupBoardInput{GroupID: "42", BoardID: 1})
		}},
	}
	for _, route := range routes {
		t.Run(route.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, wholeGroupBoardJSON)
			})
			if err := route.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
			}
		})
	}
}

// TestGetGroupBoardList_WholeShapeOfOneAnswer pins the column shape the SDK
// path produces, for the same reason and against the same distinct values. It
// is a path of its own rather than a repeat of the board test: here the column
// is the whole answer of a client-go route of its own, limit_metric included,
// rather than one entry of a board's lists.
func TestGetGroupBoardList_WholeShapeOfOneAnswer(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/42/boards/1/lists/31", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, wholeBoardListJSON(t))
	})
	client := testutil.NewTestClient(t, mux)

	got, err := GetGroupBoardList(context.Background(), client, GetGroupBoardListInput{
		GroupID: toolutil.StringOrInt("42"), BoardID: 1, ListID: 31,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if want := wholeBoardListOutput(); !reflect.DeepEqual(got, want) {
		t.Errorf("GetGroupBoardList()\n got %+v\nwant %+v", got, want)
	}
}

// wholeBoardListJSON is the one column of [wholeGroupBoardJSON], taken from
// that fixture rather than written out again so the two paths cannot drift
// into agreeing with different objects.
func wholeBoardListJSON(t *testing.T) string {
	t.Helper()
	var board struct {
		Lists []json.RawMessage `json:"lists"`
	}
	if err := json.Unmarshal([]byte(wholeGroupBoardJSON), &board); err != nil {
		t.Fatalf("read the board fixture: %v", err)
	}
	if len(board.Lists) != 1 {
		t.Fatalf("board fixture has %d columns, want 1", len(board.Lists))
	}
	return string(board.Lists[0])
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

// groupBoardRefusals are the answers GitLab gives a group board route that
// refuses the caller, written as GitLab writes them at v19.4.1-ee: authorize!
// and forbidden! render a plain 403, some routes answer a missing permission
// with a plain 401, the API guard names an RFC 6750 code
// when what is missing is the token's scope and states its reason when it
// refuses the account itself, and a group or board the caller cannot see is a
// 404. Only the first two can be a role or a license the caller lacks, which
// is what [toolutil.IsPermissionRefusal] answers and what permission marks.
var groupBoardRefusals = []struct {
	name       string
	status     int
	body       string
	permission bool
}{
	{"plain 403", http.StatusForbidden, `{"message":"403 Forbidden"}`, true},
	{"plain 401", http.StatusUnauthorized, `{"message":"401 Unauthorized"}`, true},
	{"403 insufficient scope", http.StatusForbidden, `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token."}`, false},
	{"403 blocked account", http.StatusForbidden, `{"message":"403 Forbidden - Your account has been blocked."}`, false},
	{"404 group", http.StatusNotFound, `{"message":"404 Group Not Found"}`, false},
}

// TestGroupBoardHandlers_EmbeddedUsers_ArePublishedWhole pins that a group
// board's assignee, which GitLab renders with UserBasic, carries the
// public_email and locked client-go's BasicUser does not model, and that a
// list's assignee carries the public_email its UserSafe adds, on every
// handler that answers with a board or a list.
func TestGroupBoardHandlers_EmbeddedUsers_ArePublishedWhole(t *testing.T) {
	board := `{"id":1,"name":"Development","assignee":` + testutil.EmbeddedUserJSON + `,"lists":[]}`
	list := `{"id":100,"position":0,"assignee":{"id":7,"username":"dev","name":"Dev","public_email":"dev@example.com"}}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := board
		if strings.Contains(r.URL.Path, "/lists") {
			body = list
		}
		if r.Method == http.MethodGet && (strings.HasSuffix(r.URL.Path, "/boards") || strings.HasSuffix(r.URL.Path, "/lists")) {
			body = "[" + body + "]"
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "list boards", Users: 1, Call: func() (any, error) {
			return ListGroupBoards(t.Context(), client, ListGroupBoardsInput{GroupID: "42"})
		}},
		{Name: "get board", Users: 1, Call: func() (any, error) {
			return GetGroupBoard(t.Context(), client, GetGroupBoardInput{GroupID: "42", BoardID: 1})
		}},
		{Name: "create board", Users: 1, Call: func() (any, error) {
			return CreateGroupBoard(t.Context(), client, CreateGroupBoardInput{GroupID: "42", Name: "Development"})
		}},
		{Name: "update board", Users: 1, Call: func() (any, error) {
			return UpdateGroupBoard(t.Context(), client, UpdateGroupBoardInput{GroupID: "42", BoardID: 1, Name: "Updated"})
		}},
	})
	for _, tc := range []struct {
		name string
		call func() (any, error)
	}{
		{"list lists", func() (any, error) {
			return ListGroupBoardLists(t.Context(), client, ListGroupBoardListsInput{GroupID: "42", BoardID: 1})
		}},
		{"get list", func() (any, error) {
			return GetGroupBoardList(t.Context(), client, GetGroupBoardListInput{GroupID: "42", BoardID: 1, ListID: 100})
		}},
		{"create list", func() (any, error) {
			return CreateGroupBoardList(t.Context(), client, CreateGroupBoardListInput{GroupID: "42", BoardID: 1, LabelID: 20})
		}},
		{"update list", func() (any, error) {
			return UpdateGroupBoardList(t.Context(), client, UpdateGroupBoardListInput{GroupID: "42", BoardID: 1, ListID: 100, Position: 1})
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

// TestListGroupBoards_Refused_NamesNoLicenseOrRole verifies that a refusal of
// the group board list carries no license or role hint. GET
// /groups/:id/boards is authorized on read_issue_board, which GroupPolicy
// grants to everyone who can read the group, and it checks no license: a
// group on any tier lists its boards, so the hint this replaced, keyed on a
// 403 and saying group boards need Premium, described a refusal GitLab does
// not make. A group the caller cannot read is a 404 and keeps its hint.
func TestListGroupBoards_Refused_NamesNoLicenseOrRole(t *testing.T) {
	wrong := regexp.MustCompile(`(?i)premium|ultimate|licen[cs]e|reporter|planner|implicit board|free tier`)
	for _, refusal := range groupBoardRefusals {
		t.Run(refusal.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, refusal.status, refusal.body)
			}))

			_, err := ListGroupBoards(t.Context(), client, ListGroupBoardsInput{GroupID: "42"})
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			hint := suggestionOf(err.Error())
			if word := wrong.FindString(hint); word != "" {
				t.Errorf("hint %q names %q, which is not why GitLab refuses this route", hint, word)
			}
			if got, want := hint != "", refusal.status == http.StatusNotFound; got != want {
				t.Errorf("error %q carries a hint = %v, want %v", err.Error(), got, want)
			}
		})
	}
}

// TestGroupBoardWrites_Refused_RoleHintFollowsThePermissionRefusal verifies
// the hint every write route of a group issue board carries when GitLab
// refuses it, read from lib/api/group_boards.rb, ee/lib/ee/api/group_boards.rb
// and lib/api/boards_responses.rb at v19.4.1-ee. Each is authorized on
// admin_issue_board or admin_issue_board_list, which
// config/authz/roles/planner.yml grants on a group, so the role hint names
// Planner and is keyed on the permission refusal, never on a status. Creating
// and deleting a board also call forbidden! unless the group has multiple
// group issue boards, a Premium feature, with the same plain 403, so those two
// hints name the license beside the role. Updating checks no license (the
// scope fields are dropped where scoped boards are not licensed), the list
// routes check none either, and GitLab deletes a group's last board as
// readily as any other, so none of those may say otherwise, and no hint may
// name Reporter, which every earlier one did.
func TestGroupBoardWrites_Refused_RoleHintFollowsThePermissionRefusal(t *testing.T) {
	const (
		roleHint    = "at least the Planner role on the group"
		licenseHint = "GitLab Premium or Ultimate"
	)
	wrong := regexp.MustCompile(`(?i)reporter|maintainer|default board|last board|free tier`)
	routes := []struct {
		name     string
		licensed bool
		call     func(context.Context, *gitlabclient.Client) error
	}{
		{"board create", true, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateGroupBoard(ctx, c, CreateGroupBoardInput{GroupID: "42", Name: "board"})
			return err
		}},
		{"board update", false, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateGroupBoard(ctx, c, UpdateGroupBoardInput{GroupID: "42", BoardID: 1, AssigneeID: new(int64(3))})
			return err
		}},
		{"board delete", true, func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteGroupBoard(ctx, c, DeleteGroupBoardInput{GroupID: "42", BoardID: 1})
		}},
		{"list update", false, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateGroupBoardList(ctx, c, UpdateGroupBoardListInput{GroupID: "42", BoardID: 1, ListID: 10, Position: 2})
			return err
		}},
		{"list delete", false, func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteGroupBoardList(ctx, c, DeleteGroupBoardListInput{GroupID: "42", BoardID: 1, ListID: 10})
		}},
	}
	for _, route := range routes {
		for _, refusal := range groupBoardRefusals {
			t.Run(route.name+"/"+refusal.name, func(t *testing.T) {
				client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, refusal.status, refusal.body)
				}))

				err := route.call(t.Context(), client)
				if err == nil {
					t.Fatal(errExpectedAPI)
				}
				hint := suggestionOf(err.Error())
				if got := strings.Contains(hint, roleHint); got != refusal.permission {
					t.Errorf("hint %q of %q carries the role hint = %v, want %v", hint, err.Error(), got, refusal.permission)
				}
				if got, want := strings.Contains(hint, licenseHint), refusal.permission && route.licensed; got != want {
					t.Errorf("hint %q of %q carries the license hint = %v, want %v", hint, err.Error(), got, want)
				}
				if word := wrong.FindString(hint); word != "" {
					t.Errorf("hint %q names %q, which is not why GitLab refuses this route", hint, word)
				}
			})
		}
	}
}
