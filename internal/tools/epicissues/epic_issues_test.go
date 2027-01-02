// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// epic_issues_test.go validates all epic-issue tool handlers via the Work Items
// GraphQL API: List, Assign, Remove, and UpdateOrder. Covers success paths,
// input validation, API errors, mutation errors, context cancellation,
// pagination, empty results, dual GID resolution, and markdown formatters.
package epicissues

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	testFullPath     = "my-group"
	testChildProject = "my-group/my-project"
)

// wantEpicIIDRequired and wantChildIIDRequired are the refusals the handlers
// owe a caller who sent no IID, quoted far enough to be about the parameter.
// The bare word "iid" would not be: every GID-resolution hint in this package
// spells it too ("verify full_path with gitlab_group_get and iid with
// gitlab_epic_list"), so an IID that slipped past its guard and failed one
// request later would satisfy an assertion meant for the guard.
const (
	wantEpicIIDRequired  = "epic_iid is required (must be > 0)"
	wantChildIIDRequired = "child_iid is required (must be > 0)"
)

// --- GraphQL response fixtures ---

const gqlChildrenData = `{
  "namespace": {
    "workItem": {
      "id": "gid://gitlab/WorkItem/1",
      "widgets": [{
        "children": {
          "pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "abc", "startCursor": "xyz"},
          "nodes": [{
            "id": "gid://gitlab/WorkItem/10",
            "iid": "10",
            "reference": "my-group/my-project#10",
            "workItemType": {"name": "Issue"},
            "title": "Fix login bug",
            "description": "Users cannot sign in",
            "state": "OPEN",
            "confidential": true,
            "hidden": true,
            "archived": true,
            "imported": true,
            "externalAuthor": "reporter@example.com",
            "userDiscussionsCount": 3,
            "lockVersion": 0,
            "webUrl": "https://gitlab.example.com/my-group/my-project/-/issues/10",
            "createdAt": "2026-01-15T10:00:00Z",
            "updatedAt": "2026-01-16T10:00:00Z",
            "closedAt": "2026-01-17T10:00:00Z",
            "movedToWorkItemUrl": "https://gitlab.example.com/my-group/other/-/issues/1",
            "duplicatedToWorkItemUrl": "https://gitlab.example.com/my-group/other/-/issues/2",
            "promotedToEpicUrl": "https://gitlab.example.com/groups/my-group/-/epics/3",
            "author": {"username": "alice"},
            "widgets": [{"labels": {"nodes": [
              {"id": "gid://gitlab/ProjectLabel/51", "title": "bug", "color": "#ff0000", "description": "A defect", "descriptionHtml": "<p>A defect</p>", "textColor": "#FFFFFF"},
              {"id": "not-a-global-id", "title": "critical", "color": "#00ff00", "description": null, "descriptionHtml": null, "textColor": "#000000"}
            ]}}]
          }]
        }
      }]
    }
  }
}`

const gqlChildrenMultiple = `{
  "namespace": {
    "workItem": {
      "id": "gid://gitlab/WorkItem/1",
      "widgets": [{
        "children": {
          "pageInfo": {"hasNextPage": true, "hasPreviousPage": false, "endCursor": "cursor2", "startCursor": "cursor1"},
          "nodes": [
            {
              "id": "gid://gitlab/WorkItem/10",
              "iid": "10",
              "title": "Fix login bug",
              "state": "OPEN",
              "webUrl": "https://gitlab.example.com/my-group/my-project/-/issues/10",
              "createdAt": "2026-01-15T10:00:00Z",
              "updatedAt": "2026-01-16T10:00:00Z",
              "author": {"username": "alice"},
              "widgets": [{"labels": {"nodes": [{"title": "bug"}]}}]
            },
            {
              "id": "gid://gitlab/WorkItem/20",
              "iid": "20",
              "title": "Add feature",
              "state": "CLOSED",
              "webUrl": "https://gitlab.example.com/my-group/my-project/-/issues/20",
              "createdAt": "2026-02-01T12:00:00Z",
              "updatedAt": "2026-02-02T12:00:00Z",
              "author": {"username": "bob"},
              "widgets": [{"labels": {"nodes": []}}]
            }
          ]
        }
      }]
    }
  }
}`

const gqlChildrenEmpty = `{
  "namespace": {
    "workItem": {
      "id": "gid://gitlab/WorkItem/1",
      "widgets": [{
        "children": {
          "pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""},
          "nodes": []
        }
      }]
    }
  }
}`

const gqlNamespaceNull = `{"namespace": null}`

// gqlWorkItemNull is what GitLab answers when the group resolves but carries no
// epic with that IID: the namespace is an object and the work item under it is
// null. It is a different shape from gqlNamespaceNull, and the difference is
// load-bearing — the second half of the nil guard is the only thing standing
// between this response and a dereference of a nil work item.
const gqlWorkItemNull = `{"namespace": {"workItem": null}}`

const gqlWorkItemGIDData = `{
  "namespace": {
    "workItem": {"id": "gid://gitlab/WorkItem/1"}
  }
}`

const gqlChildWorkItemGIDData = `{
  "namespace": {
    "workItem": {"id": "gid://gitlab/WorkItem/10"}
  }
}`

const gqlAddChildData = `{
  "workItemUpdate": {
    "workItem": {"id": "gid://gitlab/WorkItem/1"},
    "errors": []
  }
}`

const gqlRemoveParentData = `{
  "workItemUpdate": {
    "workItem": {"id": "gid://gitlab/WorkItem/10"},
    "errors": []
  }
}`

// gqlReorderAck is what the reorder mutation answers with: the child that
// moved, and nothing about its siblings. The epic's children are read back
// with the list query afterwards.
const gqlReorderAck = `{
  "workItemUpdate": {
    "workItem": {"id": "gid://gitlab/WorkItem/10"},
    "errors": []
  }
}`

// gqlChildrenReordered is the epic's children as the list query answers them
// after 10 was moved before 20.
const gqlChildrenReordered = `{
  "namespace": {
    "workItem": {
      "id": "gid://gitlab/WorkItem/1",
      "widgets": [{
        "children": {
          "pageInfo": {"hasNextPage": false, "hasPreviousPage": false, "endCursor": "", "startCursor": ""},
          "nodes": [
            {
              "id": "gid://gitlab/WorkItem/20",
              "iid": "20",
              "title": "Add feature",
              "state": "CLOSED",
              "webUrl": "https://gitlab.example.com/my-group/my-project/-/issues/20",
              "createdAt": "2026-02-01T12:00:00Z",
              "updatedAt": "2026-02-02T12:00:00Z",
              "author": {"username": "bob"},
              "widgets": [{"labels": {"nodes": []}}]
            },
            {
              "id": "gid://gitlab/WorkItem/10",
              "iid": "10",
              "title": "Fix login bug",
              "state": "OPEN",
              "webUrl": "https://gitlab.example.com/my-group/my-project/-/issues/10",
              "createdAt": "2026-01-15T10:00:00Z",
              "updatedAt": "2026-01-16T10:00:00Z",
              "author": {"username": "alice"},
              "widgets": [{"labels": {"nodes": [{"title": "bug"}]}}]
            }
          ]
        }
      }]
    }
  }
}`

const gqlMutationErrors = `{
  "workItemUpdate": {
    "workItem": null,
    "errors": ["Something went wrong"]
  }
}`

// graphqlMux creates an http.Handler that routes GraphQL requests by query content.
//
// It answers the remove and reorder guards' parent read as parentMux does with
// no parents named: every item is a child of the epic gid://gitlab/WorkItem/1,
// which is the epic resolveHandler resolves, so a test about something else
// passes the guard the way a caller naming the right epic does.
func graphqlMux(handlers map[string]http.HandlerFunc) http.Handler {
	return parentMux(nil, handlers)
}

// resolveHandler returns an http.HandlerFunc that resolves work item GIDs.
// When the query variables contain childPath, it returns the child GID;
// otherwise it returns the epic GID.
func resolveHandler(childPath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars, _ := testutil.ParseGraphQLVariables(r)
		if fp, ok := vars["fullPath"].(string); ok && fp == childPath {
			testutil.RespondGraphQL(w, http.StatusOK, gqlChildWorkItemGIDData)
		} else {
			testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
		}
	}
}

// reorderAck answers the reorder mutation with the moved child when the
// variables carry the values in want and no childrenIds, and with a mutation
// error otherwise, so a document that drifts back to naming the children
// beside relativePosition fails here the way GitLab fails it.
func reorderAck(want map[string]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars, _ := testutil.ParseGraphQLVariables(r)
		if _, forbidden := vars["childrenIds"]; forbidden {
			testutil.RespondGraphQL(w, http.StatusOK, gqlMutationErrors)
			return
		}
		for name, value := range want {
			if vars[name] != value {
				testutil.RespondGraphQL(w, http.StatusOK, gqlMutationErrors)
				return
			}
		}
		testutil.RespondGraphQL(w, http.StatusOK, gqlReorderAck)
	}
}

// --------------------------------------------------------------------------
// List
// --------------------------------------------------------------------------

// backwardCursorHandler answers a children page and asserts the variables a
// backward request put on the wire: before and last, and no first.
//
// The children connection is array-backed, so it answers first beside last with
// the intersection of the two, which is the head of the list: the page the
// caller was already on, returned silently.
func backwardCursorHandler(t *testing.T) http.Handler {
	t.Helper()
	return graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, r *http.Request) {
		vars, _ := testutil.ParseGraphQLVariables(r)
		if last, ok := vars["last"].(float64); !ok || int(last) != 5 {
			t.Errorf("last = %v, want 5", vars["last"])
		}
		if before, ok := vars["before"].(string); !ok || before != "abc" {
			t.Errorf("before = %v, want abc", vars["before"])
		}
		if first, ok := vars["first"]; ok {
			t.Errorf("first = %v, want it unset when the caller paged backwards", first)
		}
		testutil.RespondGraphQL(w, http.StatusOK, gqlChildrenData)
	}})
}

// forwardCursorHandler answers a children read and reports a request that is
// not the page of 5 after abc, or that narrows by a state nobody asked for.
func forwardCursorHandler(t *testing.T) http.Handler {
	t.Helper()
	return graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, r *http.Request) {
		vars, _ := testutil.ParseGraphQLVariables(r)
		if state, set := vars["state"]; set {
			t.Errorf("state = %v, want none sent", state)
		}
		if first, ok := vars["first"].(float64); !ok || int(first) != 5 {
			t.Errorf("first = %v, want 5", vars["first"])
		}
		if after, ok := vars["after"].(string); !ok || after != "abc" {
			t.Errorf("after = %v, want abc", vars["after"])
		}
		testutil.RespondGraphQL(w, http.StatusOK, gqlChildrenData)
	}})
}

// stateHandler answers a children read and reports a request that does not
// ask for the children in state want.
func stateHandler(t *testing.T, want string) http.Handler {
	t.Helper()
	return graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, r *http.Request) {
		if vars, _ := testutil.ParseGraphQLVariables(r); vars["state"] != want {
			t.Errorf("state = %v, want %s", vars["state"], want)
		}
		testutil.RespondGraphQL(w, http.StatusOK, gqlChildrenData)
	}})
}

// TestList verifies the List handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList(t *testing.T) {
	tests := []listCase{
		{
			name:  "returns child issues with correct fields",
			input: ListInput{FullPath: testFullPath, IID: 1},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlChildrenData)
			}}),
			check: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Issues) != 1 {
					t.Fatalf("got %d issues, want 1", len(out.Issues))
				}
				assertChildIssueFields(t, out.Issues[0])
			},
		},
		{
			name:  "returns multiple issues with pagination",
			input: ListInput{FullPath: testFullPath, IID: 1},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlChildrenMultiple)
			}}),
			check: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Issues) != 2 {
					t.Fatalf("got %d issues, want 2", len(out.Issues))
				}
				if out.Issues[1].State != "closed" {
					t.Errorf("Issues[1].State = %q, want closed", out.Issues[1].State)
				}
				if !out.Pagination.HasNextPage {
					t.Error("HasNextPage = false, want true")
				}
				if out.Pagination.EndCursor != "cursor2" {
					t.Errorf("EndCursor = %q, want cursor2", out.Pagination.EndCursor)
				}
			},
		},
		{
			name:    "sends the state asked for",
			input:   ListInput{FullPath: testFullPath, IID: 1, State: "CLOSED"},
			handler: stateHandler(t, "CLOSED"),
			check: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Issues) != 1 {
					t.Fatalf("got %d issues, want 1", len(out.Issues))
				}
			},
		},
		{
			name:    "passes pagination parameters",
			input:   ListInput{FullPath: testFullPath, IID: 1, GraphQLPaginationInput: toolutil.GraphQLPaginationInput{First: new(5), After: "abc"}},
			handler: forwardCursorHandler(t),
			check: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Issues) != 1 {
					t.Fatalf("got %d issues, want 1", len(out.Issues))
				}
			},
		},
		{
			name:    "pages backward without first",
			input:   ListInput{FullPath: testFullPath, IID: 1, Last: new(5), Before: "abc"},
			handler: backwardCursorHandler(t),
			check: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Issues) != 1 {
					t.Fatalf("got %d issues, want 1", len(out.Issues))
				}
			},
		},
		{
			name:  "refuses first and last together",
			input: ListInput{FullPath: testFullPath, IID: 1, First: new(10), Last: new(5)},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
				t.Error("List() reached GitLab with a contradictory page request")
				testutil.RespondGraphQL(w, http.StatusOK, gqlChildrenData)
			}}),
			wantErr: "first and last cannot be combined",
		},
		{
			name:  "returns empty list when no children",
			input: ListInput{FullPath: testFullPath, IID: 1},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlChildrenEmpty)
			}}),
			check: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Issues) != 0 {
					t.Fatalf("got %d issues, want 0", len(out.Issues))
				}
			},
		},
		{
			name:  "returns error when epic not found",
			input: ListInput{FullPath: testFullPath, IID: 999},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
			}}),
			wantErr: "epic not found",
		},
		{
			// The group resolved and the epic under it did not. Nothing above
			// the widget loop re-checks the work item, so reaching the loop
			// with this response dereferences nil and takes the process with
			// it; the answer owed is the same not-found the null namespace gets.
			name:  "returns error when the group resolves but the epic does not",
			input: ListInput{FullPath: testFullPath, IID: 999},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemNull)
			}}),
			wantErr: `epic not found in group "my-group" with IID 999`,
		},
		{
			name:    "returns error when full_path is empty",
			input:   ListInput{IID: 1},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "full_path is required",
		},
		{
			// The wanted text is the required-parameter message and not the bare
			// word "iid", which every GID-resolution hint in this package also
			// carries: asserted loosely, a zero IID that slipped past the guard
			// and failed at the transport instead would read as a pass.
			name:    "returns error when iid is zero",
			input:   ListInput{FullPath: testFullPath, IID: 0},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantEpicIIDRequired,
		},
		{
			name:    "returns error when iid is negative",
			input:   ListInput{FullPath: testFullPath, IID: -1},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantEpicIIDRequired,
		},
		{
			name:  "returns error on API server error",
			input: ListInput{FullPath: testFullPath, IID: 1},
			handler: graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "server error", http.StatusForbidden)
			}}),
			wantErr: "epicIssueList",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runListCase(t, tt)
		})
	}
}

type listCase struct {
	name    string
	input   ListInput
	handler http.Handler
	wantErr string
	check   func(t *testing.T, out ListOutput)
}

func runListCase(t *testing.T, tt listCase) {
	t.Helper()
	client := testutil.NewTestClient(t, tt.handler)
	out, err := List(context.Background(), client, tt.input)
	assertListCaseResult(t, out, err, tt)
}

func assertListCaseResult(t *testing.T, out ListOutput, err error, tt listCase) {
	t.Helper()
	if tt.wantErr != "" {
		if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
			t.Fatalf("List() error = %v, want containing %q", err, tt.wantErr)
		}
		return
	}
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if tt.check != nil {
		tt.check(t, out)
	}
}

// assertChildIssueFields compares the child gqlChildrenData converts to with
// the whole value it should be. The fixture sets every field the children
// query selects to a value no other field holds, so a key read into the wrong
// field, or two assignments swapped, fails here; its second label carries an
// id that is not a global ID, which is the other side of the parse.
func assertChildIssueFields(t *testing.T, issue ChildOutput) {
	t.Helper()
	want := ChildOutput{
		ID:                      "gid://gitlab/WorkItem/10",
		IID:                     10,
		Reference:               "my-group/my-project#10",
		Type:                    "Issue",
		Title:                   "Fix login bug",
		Description:             "Users cannot sign in",
		State:                   "opened",
		Confidential:            true,
		Hidden:                  true,
		Archived:                true,
		Imported:                true,
		ExternalAuthor:          "reporter@example.com",
		UserDiscussionsCount:    3,
		LockVersion:             new(int64(0)),
		WebURL:                  "https://gitlab.example.com/my-group/my-project/-/issues/10",
		Author:                  "alice",
		Labels:                  []string{"bug", "critical"},
		CreatedAt:               "2026-01-15T10:00:00Z",
		UpdatedAt:               "2026-01-16T10:00:00Z",
		ClosedAt:                "2026-01-17T10:00:00Z",
		MovedToWorkItemURL:      "https://gitlab.example.com/my-group/other/-/issues/1",
		DuplicatedToWorkItemURL: "https://gitlab.example.com/my-group/other/-/issues/2",
		PromotedToEpicURL:       "https://gitlab.example.com/groups/my-group/-/epics/3",
		LabelDetails: []*toolutil.LabelDetailsOutput{
			{ID: 51, Name: "bug", Color: "#ff0000", Description: "A defect", DescriptionHTML: "<p>A defect</p>", TextColor: "#FFFFFF"},
			{Name: "critical", Color: "#00ff00", TextColor: "#000000"},
		},
	}
	if !reflect.DeepEqual(issue, want) {
		t.Errorf("child issue =\n %s\nwant\n %s", jsonText(t, issue), jsonText(t, want))
	}
}

// jsonText renders a value the way the tool publishes it, which is the form a
// whole-value mismatch reads best in: every pointer shows what it points at.
func jsonText(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Errorf("marshal %T: %v", value, err)
		return ""
	}
	return string(data)
}

// TestList_GraphQLErrorsAreReported verifies that a document GitLab refused is
// answered with its errors rather than as a missing epic.
//
// GitLab returns HTTP 200 with a top-level errors array and a null namespace,
// which client-go leaves for the caller to notice, so the nil check would
// otherwise blame the group path and IID for a fault in the query.
func TestList_GraphQLErrorsAreReported(t *testing.T) {
	handler := graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQLError(w, http.StatusOK, "Field 'children' doesn't accept argument 'state'")
	}})

	out, err := List(context.Background(), testutil.NewTestClient(t, handler), ListInput{FullPath: testFullPath, IID: 1})
	if err == nil {
		t.Fatalf("List() = %+v, want the GraphQL errors reported", out)
	}
	if !strings.Contains(err.Error(), "doesn't accept argument") {
		t.Errorf("List() error = %v, want it to carry the GitLab message", err)
	}
	if strings.Contains(err.Error(), "not found") {
		t.Errorf("List() error = %v, want it not to blame the epic", err)
	}
}

// TestHandlers_EpicOrItemNotThere_CarryTheWholeHint holds what each handler
// suggests to its whole text when GitLab answers with no epic, or with no item
// for the guard that reads where an item sits.
func TestHandlers_EpicOrItemNotThere_CarryTheWholeHint(t *testing.T) {
	const epicHint = "could not resolve epic GID; verify full_path with group.get and iid with group.epic_list"
	noEpic := func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
	}
	remove := func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := Remove(ctx, c, RemoveInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10})
		return err
	}
	tests := []struct {
		name     string
		handlers map[string]http.HandlerFunc
		call     func(context.Context, *gitlabclient.Client) error
		want     string
	}{
		{
			name: "list", handlers: map[string]http.HandlerFunc{"workItem(iid": noEpic},
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := List(ctx, c, ListInput{FullPath: testFullPath, IID: 1})
				return err
			},
			want: "verify full_path (group path) with group.get and iid with group.epic_list; epics require GitLab Premium or Ultimate",
		},
		{
			name: "assign", handlers: map[string]http.HandlerFunc{"workItem(iid": noEpic},
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := Assign(ctx, c, AssignInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10})
				return err
			},
			want: epicHint,
		},
		{name: "remove", handlers: map[string]http.HandlerFunc{"workItem(iid": noEpic}, call: remove, want: epicHint},
		{
			name: "update order", handlers: map[string]http.HandlerFunc{"workItem(iid": noEpic},
			call: func(ctx context.Context, c *gitlabclient.Client) error {
				_, err := UpdateOrder(ctx, c, UpdateInput{FullPath: testFullPath, IID: 1, ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20", RelativePosition: "BEFORE"})
				return err
			},
			want: epicHint,
		},
		{
			name: "remove, no child",
			handlers: map[string]http.HandlerFunc{"workItem(iid": func(w http.ResponseWriter, r *http.Request) {
				if vars, _ := testutil.ParseGraphQLVariables(r); vars["fullPath"] == testChildProject {
					noEpic(w, r)
					return
				}
				testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
			}},
			call: remove, want: "could not resolve child issue GID; verify child_project_path with project.get and child_iid with issue.list",
		},
		{
			name: "remove, no item",
			handlers: map[string]http.HandlerFunc{
				"workItem(iid": resolveHandler(testChildProject),
				"workItem(id:": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, `{"workItem": null}`)
				},
			},
			call: remove, want: "verify the item with group.epic_issue_list",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(t.Context(), testutil.NewTestClient(t, testutil.GraphQLHandler(tt.handlers)))
			if err == nil || !strings.HasSuffix(err.Error(), ". Suggestion: "+tt.want) {
				t.Errorf("error = %v, want it to end with the suggestion %q", err, tt.want)
			}
		})
	}
}

// TestList_CancelledContext verifies the List_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{}))
	ctx := testutil.CancelledCtx(t)
	_, err := List(ctx, client, ListInput{FullPath: testFullPath, IID: 1})
	if err == nil {
		t.Fatal("List() expected context error, got nil")
	}
}

// TestList_SkipsWidgetsWithoutChildren verifies List ignores Work Item widgets
// that do not contain hierarchy children.
//
// The mocked GraphQL response includes one unrelated widget before the children
// widget. The expected output is an empty issue list, proving the parser selects
// the hierarchy payload without treating other widgets as errors.
func TestList_SkipsWidgetsWithoutChildren(t *testing.T) {
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, `{
  "namespace": {
    "workItem": {
      "widgets": [
        {},
        {"children": {"pageInfo": {"hasNextPage": false, "hasPreviousPage": false}, "nodes": []}}
      ]
    }
  }
}`)
	}}))

	out, err := List(context.Background(), client, ListInput{FullPath: testFullPath, IID: 1})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Issues) != 0 {
		t.Fatalf("List() issues = %d, want 0", len(out.Issues))
	}
}

// TestList_NoHierarchyWidget_IsAnEmptyLastPage verifies that a work item whose
// answer carries no hierarchy widget lists no children and no further page.
func TestList_NoHierarchyWidget_IsAnEmptyLastPage(t *testing.T) {
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, `{"namespace": {"workItem": {"widgets": [{}]}}}`)
	}}))
	out, err := List(t.Context(), client, ListInput{FullPath: testFullPath, IID: 1})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Issues) != 0 || out.Pagination.HasNextPage {
		t.Errorf("List() = %+v, want no children and no further page", out)
	}
}

// TestList_ChildCarriesWidgetsOtherThanLabels_PublishesOnlyTheLabelWidget
// verifies that the widgets a child carries which are not the labels widget
// contribute nothing, while the labels widget among them still arrives.
//
// This is the shape of every real answer rather than an edge case: the query
// selects `... on WorkItemWidgetLabels` alone, so GitLab sends each of a work
// item's other widgets — assignees, dates, hierarchy — as an empty object,
// which decodes to a widget whose Labels is nil. Every fixture in this file
// until now sent the labels widget by itself, so the nil side of that guard
// was never taken and a guard inverted to `== nil` would publish no labels at
// all for a response that carries them and dereference the ones that do not.
func TestList_ChildCarriesWidgetsOtherThanLabels_PublishesOnlyTheLabelWidget(t *testing.T) {
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, `{
  "namespace": {
    "workItem": {
      "widgets": [{
        "children": {
          "pageInfo": {"hasNextPage": false, "hasPreviousPage": false},
          "nodes": [{
            "id": "gid://gitlab/WorkItem/10",
            "iid": "10",
            "title": "Fix login bug",
            "state": "OPEN",
            "widgets": [{}, {"labels": {"nodes": [{"title": "bug"}]}}, {}]
          }]
        }
      }]
    }
  }
}`)
	}}))

	out, err := List(context.Background(), client, ListInput{FullPath: testFullPath, IID: 1})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf("List() issues = %d, want 1", len(out.Issues))
	}
	if got := out.Issues[0].Labels; len(got) != 1 || got[0] != "bug" {
		t.Errorf("Labels = %v, want exactly [bug] from the one labels widget", got)
	}
}

// TestList_NullChildrenAndLabels_AreLeftOutAndNamed verifies that a child or a
// label GitLab answered null is left out rather than published as one of empty
// values, that the card says how many are missing or why, and that a page of
// nothing but nulls is an error rather than an epic with no children.
func TestList_NullChildrenAndLabels_AreLeftOutAndNamed(t *testing.T) {
	const child = `{"id":"gid://gitlab/WorkItem/10","iid":"10","title":"Fix login bug","state":"OPEN","widgets":[{"labels":{"nodes":[%s{"title":"bug"}]}}]}`
	whole, unlabeled := fmt.Sprintf(child, ""), fmt.Sprintf(child, "null,")
	tests := []struct {
		name, nodes, errs string
		want              []string
	}{
		{"a child", "null," + whole, "", []string{"answered 1 of the page's items null"}},
		{"a child, with GitLab's reason", "null," + whole, `,"errors":[{"message":"Internal server error"}]`, []string{"Internal server error"}},
		{"a label", unlabeled, "", []string{"answered 1 of the children's labels null"}},
		{"a child and a label", "null," + unlabeled, "", []string{"1 of the page's items null", "1 of the children's labels null"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := listChildren(t, "["+tt.nodes+"]", tt.errs)
			if err != nil {
				t.Fatalf("List() unexpected error: %v", err)
			}
			if len(out.Issues) != 1 || out.Issues[0].IID != 10 || !slices.Equal(out.Issues[0].Labels, []string{"bug"}) || len(out.Issues[0].LabelDetails) != 1 {
				t.Errorf("Issues = %+v, want the one child GitLab answered with its one label", out.Issues)
			}
			card := FormatListMarkdown(out)
			for _, want := range tt.want {
				if !strings.Contains(card, want) {
					t.Errorf("the card does not carry %q:\n%s", want, card)
				}
			}
		})
	}
	t.Run("nothing else", func(t *testing.T) {
		if out, err := listChildren(t, "[null]", ""); err == nil || !strings.Contains(err.Error(), "answered 1 of the page's items null") {
			t.Errorf("List() = %+v, %v, want an error saying the child is unknown", out, err)
		}
	})
}

// listChildren lists the children of an epic whose hierarchy widget answers
// nodes for its list of them, with errs, an errors member, beside it.
func listChildren(t *testing.T, nodes, errs string) (ListOutput, error) {
	t.Helper()
	return listChildrenOf(t, `{"pageInfo":{"hasNextPage":false},"nodes":`+nodes+`}`, errs)
}

// listChildrenOf is [listChildren] with the whole connection of the hierarchy
// widget, which comes after one of another type.
func listChildrenOf(t *testing.T, connection, errs string) (ListOutput, error) {
	t.Helper()
	return List(t.Context(), testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"data":{"namespace":{"workItem":{"widgets":[{},{"children":`+connection+`}]}}}`+errs+`}`)
	}})), ListInput{FullPath: testFullPath, IID: 1})
}

// TestList_NullList_IsUnknownRatherThanEmpty verifies that a list of children
// GitLab answered null, or the connection that holds it, is not read as an epic
// with none, nor a list of labels or its connection as a child with none, and
// that an epic with no hierarchy widget still answers a page with nothing on
// it, and a child with no labels widget one that says nothing of its labels.
func TestList_NullList_IsUnknownRatherThanEmpty(t *testing.T) {
	for errs, want := range map[string]string{"": "unknown rather than none", `,"errors":[{"message":"Internal server error"}]`: "Internal server error"} {
		for name, connection := range map[string]string{"the list of children": `{"pageInfo":{"hasNextPage":false},"nodes":null}`, "their connection": "null"} {
			t.Run(name+", saying "+want, func(t *testing.T) {
				if out, err := listChildrenOf(t, connection, errs); err == nil || !strings.HasPrefix(err.Error(), "epicIssueList") || !strings.Contains(err.Error(), want) {
					t.Errorf("List() = %+v, %v, want an error saying %q", out, err, want)
				}
			})
		}
	}
	for name, tt := range map[string]struct {
		widgets string
		counted bool
	}{
		"the list of labels":    {`{},{"labels":{"nodes":null}}`, true},
		"the labels themselves": {`{},{"labels":null}`, true},
		"no labels widget":      {`{}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := listChildren(t, `[{"id":"gid://gitlab/WorkItem/10","iid":"10","widgets":[`+tt.widgets+`]}]`, "")
			if err != nil {
				t.Fatalf("List() unexpected error: %v", err)
			}
			if card := FormatListMarkdown(out); strings.Contains(card, "answered 1 of the children's labels null") != tt.counted {
				t.Errorf("the card counts the null list = %t, want %t:\n%s", !tt.counted, tt.counted, card)
			}
		})
	}
	t.Run("no hierarchy widget", func(t *testing.T) {
		client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"namespace":{"workItem":{"widgets":[{}]}}}`)
		}}))
		if out, err := List(t.Context(), client, ListInput{FullPath: testFullPath, IID: 1}); err != nil || len(out.Issues) != 0 {
			t.Errorf("List() = %+v, %v, want an empty page", out, err)
		}
	})
}

// TestList_ChildIIDNotANumber_PublishesTheRowWithZeroIID verifies that a child
// whose iid does not parse is still published, with the numeric field left at
// zero rather than the row dropped or the listing failed.
//
// GitLab types a work item's iid as an ID, which arrives as a string, so the
// conversion can fail on any answer that omits it or spells it otherwise. The
// row is the caller's only way to reach the issue — its id is what assign and
// remove take — so losing the whole of it over one unreadable field would cost
// more than the field does.
func TestList_ChildIIDNotANumber_PublishesTheRowWithZeroIID(t *testing.T) {
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, `{
  "namespace": {
    "workItem": {
      "widgets": [{
        "children": {
          "pageInfo": {"hasNextPage": false, "hasPreviousPage": false},
          "nodes": [{
            "id": "gid://gitlab/WorkItem/10",
            "iid": "",
            "title": "Fix login bug",
            "state": "OPEN",
            "widgets": [{"labels": {"nodes": [{"title": "bug"}]}}]
          }]
        }
      }]
    }
  }
}`)
	}}))

	out, err := List(context.Background(), client, ListInput{FullPath: testFullPath, IID: 1})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Issues) != 1 {
		t.Fatalf("List() issues = %d, want the row published anyway", len(out.Issues))
	}
	got := out.Issues[0]
	if got.IID != 0 {
		t.Errorf("IID = %d, want 0 for an iid that does not parse", got.IID)
	}
	if got.ID != "gid://gitlab/WorkItem/10" || got.Title != "Fix login bug" || got.State != "opened" {
		t.Errorf("child issue = %+v, want the rest of the row intact", got)
	}
}

// TestAssign verifies the Assign handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestAssign(t *testing.T) {
	tests := []struct {
		name    string
		input   AssignInput
		handler http.Handler
		wantErr string
		check   func(t *testing.T, out AssignOutput)
	}{
		{
			name:  "assigns issue to epic successfully",
			input: AssignInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": resolveHandler(testChildProject),
				"workItemUpdate(": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlAddChildData)
				},
			}),
			check: func(t *testing.T, out AssignOutput) {
				t.Helper()
				if out.EpicGID != "gid://gitlab/WorkItem/1" {
					t.Errorf("EpicGID = %q, want gid://gitlab/WorkItem/1", out.EpicGID)
				}
				if out.ChildGID != "gid://gitlab/WorkItem/10" {
					t.Errorf("ChildGID = %q, want gid://gitlab/WorkItem/10", out.ChildGID)
				}
			},
		},
		{
			name:    "returns error when full_path is empty",
			input:   AssignInput{IID: 1, ChildProjectPath: testChildProject, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "full_path is required",
		},
		{
			name:    "returns error when iid is zero",
			input:   AssignInput{FullPath: testFullPath, ChildProjectPath: testChildProject, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantEpicIIDRequired,
		},
		{
			name:    "returns error when iid is negative",
			input:   AssignInput{FullPath: testFullPath, IID: -5, ChildProjectPath: testChildProject, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantEpicIIDRequired,
		},
		{
			name:    "returns error when child_project_path is empty",
			input:   AssignInput{FullPath: testFullPath, IID: 1, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "child_project_path is required",
		},
		{
			name:    "returns error when child_iid is zero",
			input:   AssignInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantChildIIDRequired,
		},
		{
			name:  "returns error when epic GID resolution fails",
			input: AssignInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
				},
			}),
			wantErr: "work item not found",
		},
		{
			name:  "returns error on mutation GraphQL errors",
			input: AssignInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": resolveHandler(testChildProject),
				"workItemUpdate(": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlMutationErrors)
				},
			}),
			wantErr: "Something went wrong",
		},
		{
			name:  "returns error on API server error",
			input: AssignInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "bad", http.StatusForbidden) },
			}),
			wantErr: "epicIssueAssign",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			out, err := Assign(context.Background(), client, tt.input)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Assign() error = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Assign() unexpected error: %v", err)
			}
			if tt.check != nil {
				tt.check(t, out)
			}
		})
	}
}

// TestAssign_CancelledContext verifies the Assign_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestAssign_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{}))
	ctx := testutil.CancelledCtx(t)
	_, err := Assign(ctx, client, AssignInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10})
	if err == nil {
		t.Fatal("Assign() expected context error, got nil")
	}
}

// TestAssign_ChildResolutionAndMutationErrors verifies Assign reports failures
// after the parent epic resolves but child resolution or mutation execution
// fails.
//
// The table covers a missing child work item GID and an HTTP error from the
// workItemUpdate mutation. Each case expects the operation-specific error text
// so callers can distinguish resolution failures from mutation failures.
func TestAssign_ChildResolutionAndMutationErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler http.Handler
		wantErr string
	}{
		{
			name: "child GID resolution fails",
			handler: graphqlMux(map[string]http.HandlerFunc{"workItem(iid": func(w http.ResponseWriter, r *http.Request) {
				vars, _ := testutil.ParseGraphQLVariables(r)
				if fp, ok := vars["fullPath"].(string); ok && fp == testChildProject {
					testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
					return
				}
				testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
			}}),
			wantErr: "child issue GID",
		},
		{
			name: "mutation API fails",
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid":    resolveHandler(testChildProject),
				"workItemUpdate(": func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "bad", http.StatusForbidden) },
			}),
			wantErr: "epicIssueAssign",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			_, err := Assign(context.Background(), client, AssignInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Assign() error = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

// --------------------------------------------------------------------------
// Remove
// --------------------------------------------------------------------------

// TestRemove verifies the Remove handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestRemove(t *testing.T) {
	tests := []struct {
		name    string
		input   RemoveInput
		handler http.Handler
		wantErr string
		check   func(t *testing.T, out RemoveOutput)
	}{
		{
			name:  "removes issue from epic successfully",
			input: RemoveInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": resolveHandler(testChildProject),
				"workItemUpdate(": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlRemoveParentData)
				},
			}),
			check: func(t *testing.T, out RemoveOutput) {
				t.Helper()
				if out.EpicGID != "gid://gitlab/WorkItem/1" {
					t.Errorf("EpicGID = %q, want gid://gitlab/WorkItem/1", out.EpicGID)
				}
				if out.ChildGID != "gid://gitlab/WorkItem/10" {
					t.Errorf("ChildGID = %q, want gid://gitlab/WorkItem/10", out.ChildGID)
				}
			},
		},
		{
			name:    "returns error when full_path is empty",
			input:   RemoveInput{IID: 1, ChildProjectPath: testChildProject, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "full_path is required",
		},
		{
			name:    "returns error when iid is zero",
			input:   RemoveInput{FullPath: testFullPath, ChildProjectPath: testChildProject, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantEpicIIDRequired,
		},
		{
			name:    "returns error when iid is negative",
			input:   RemoveInput{FullPath: testFullPath, IID: -3, ChildProjectPath: testChildProject, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantEpicIIDRequired,
		},
		{
			name:    "returns error when child_project_path is empty",
			input:   RemoveInput{FullPath: testFullPath, IID: 1, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "child_project_path is required",
		},
		{
			name:    "returns error when child_iid is zero",
			input:   RemoveInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantChildIIDRequired,
		},
		{
			name:  "returns error when child GID resolution fails",
			input: RemoveInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, r *http.Request) {
					vars, _ := testutil.ParseGraphQLVariables(r)
					if fp, ok := vars["fullPath"].(string); ok && fp == testChildProject {
						testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
					} else {
						testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
					}
				},
			}),
			wantErr: "work item not found",
		},
		{
			name:  "returns error on mutation GraphQL errors",
			input: RemoveInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": resolveHandler(testChildProject),
				"workItemUpdate(": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlMutationErrors)
				},
			}),
			wantErr: "Something went wrong",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			out, err := Remove(context.Background(), client, tt.input)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Remove() error = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Remove() unexpected error: %v", err)
			}
			if tt.check != nil {
				tt.check(t, out)
			}
		})
	}
}

// TestRemove_CancelledContext verifies the Remove_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestRemove_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{}))
	ctx := testutil.CancelledCtx(t)
	_, err := Remove(ctx, client, RemoveInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10})
	if err == nil {
		t.Fatal("Remove() expected context error, got nil")
	}
}

// TestRemove_EpicResolutionAndMutationErrors verifies Remove reports failures
// from parent epic resolution and mutation execution.
//
// The first case returns a null namespace while resolving the epic GID; the
// second resolves IDs but makes workItemUpdate return HTTP 403. Both paths should
// surface actionable operation-specific errors.
func TestRemove_EpicResolutionAndMutationErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler http.Handler
		wantErr string
	}{
		{
			name: "epic GID resolution fails",
			handler: graphqlMux(map[string]http.HandlerFunc{"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
			}}),
			wantErr: "work item not found",
		},
		{
			name: "mutation API fails",
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid":    resolveHandler(testChildProject),
				"workItemUpdate(": func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "bad", http.StatusForbidden) },
			}),
			wantErr: "epicIssueRemove",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			_, err := Remove(context.Background(), client, RemoveInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Remove() error = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

// --------------------------------------------------------------------------
// UpdateOrder
// --------------------------------------------------------------------------

// TestUpdateOrder verifies the UpdateOrder handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdateOrder(t *testing.T) {
	tests := []struct {
		name    string
		input   UpdateInput
		handler http.Handler
		wantErr string
		check   func(t *testing.T, out ListOutput)
	}{
		{
			name: "reorders child issue BEFORE another",
			input: UpdateInput{
				FullPath: testFullPath, IID: 1,
				ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20",
				RelativePosition: "BEFORE",
			},
			// Three documents reach the mock: the GID resolution, the mutation,
			// and the listing that reads the order back. The list query also
			// says "workItem(iid", so its own, longer key has to be present or
			// it would be answered as a resolution.
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				// The child is the item updated and the epic its parent; a
				// document that named childrenIds beside relativePosition is
				// what GitLab refused.
				"workItemUpdate(": reorderAck(map[string]string{
					"id": "gid://gitlab/WorkItem/10", "parentId": "gid://gitlab/WorkItem/1", "relativePosition": "BEFORE",
				}),
				"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlChildrenReordered)
				},
			}),
			check: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Issues) != 2 {
					t.Fatalf("got %d issues, want 2", len(out.Issues))
				}
				if out.Issues[0].IID != 20 {
					t.Errorf("Issues[0].IID = %d, want 20 (reordered first)", out.Issues[0].IID)
				}
				if out.Issues[1].IID != 10 {
					t.Errorf("Issues[1].IID = %d, want 10 (reordered second)", out.Issues[1].IID)
				}
			},
		},
		{
			name: "reorders child issue AFTER another",
			input: UpdateInput{
				FullPath: testFullPath, IID: 1,
				ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20",
				RelativePosition: "AFTER",
			},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"workItemUpdate(": reorderAck(map[string]string{"relativePosition": "AFTER"}),
				"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlChildrenMultiple)
				},
			}),
			check: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Issues) != 2 {
					t.Fatalf("got %d issues, want 2", len(out.Issues))
				}
			},
		},
		{
			name: "accepts lowercase relative position",
			input: UpdateInput{
				FullPath: testFullPath, IID: 1,
				ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20",
				RelativePosition: "before",
			},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"workItemUpdate(": reorderAck(map[string]string{"relativePosition": "BEFORE"}),
				"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlChildrenMultiple)
				},
			}),
			check: func(t *testing.T, out ListOutput) {
				t.Helper()
				if len(out.Issues) != 2 {
					t.Fatalf("got %d issues, want 2", len(out.Issues))
				}
			},
		},
		{
			// The move is done and GitLab acknowledged it; what fails is reading
			// the order back, which is reported as the listing's own error so a
			// caller does not retry a reorder that already happened.
			name: "reports the listing's error when reading the order back fails",
			input: UpdateInput{
				FullPath: testFullPath, IID: 1,
				ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20",
				RelativePosition: "BEFORE",
			},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"workItemUpdate(": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlReorderAck)
				},
				"WorkItemWidgetHierarchy": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusInternalServerError, `{"message":"boom"}`)
				},
			}),
			wantErr: "epicIssueList",
		},
		{
			name:    "returns error when full_path is empty",
			input:   UpdateInput{IID: 1, ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20", RelativePosition: "BEFORE"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "full_path is required",
		},
		{
			name:    "returns error when iid is zero",
			input:   UpdateInput{FullPath: testFullPath, ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20", RelativePosition: "BEFORE"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: wantEpicIIDRequired,
		},
		{
			name:    "returns error when child_id is empty",
			input:   UpdateInput{FullPath: testFullPath, IID: 1, AdjacentID: "gid://gitlab/WorkItem/20", RelativePosition: "BEFORE"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "child_id is required",
		},
		{
			name:    "returns error when adjacent_id is empty",
			input:   UpdateInput{FullPath: testFullPath, IID: 1, ChildID: "gid://gitlab/WorkItem/10", RelativePosition: "BEFORE"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "adjacent_id is required",
		},
		{
			name:    "returns error when relative_position is empty",
			input:   UpdateInput{FullPath: testFullPath, IID: 1, ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "relative_position is required",
		},
		{
			name:    "returns error for invalid relative_position",
			input:   UpdateInput{FullPath: testFullPath, IID: 1, ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20", RelativePosition: "ABOVE"},
			handler: graphqlMux(map[string]http.HandlerFunc{}),
			wantErr: "BEFORE or AFTER",
		},
		{
			name: "returns error on mutation GraphQL errors",
			input: UpdateInput{
				FullPath: testFullPath, IID: 1,
				ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20",
				RelativePosition: "BEFORE",
			},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
				},
				"workItemUpdate(": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondGraphQL(w, http.StatusOK, gqlMutationErrors)
				},
			}),
			wantErr: "Something went wrong",
		},
		{
			name: "returns error on API server error",
			input: UpdateInput{
				FullPath: testFullPath, IID: 1,
				ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20",
				RelativePosition: "BEFORE",
			},
			handler: graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "bad", http.StatusForbidden) },
			}),
			wantErr: "epicIssueUpdate",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, tt.handler)
			out, err := UpdateOrder(context.Background(), client, tt.input)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("UpdateOrder() error = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("UpdateOrder() unexpected error: %v", err)
			}
			if tt.check != nil {
				tt.check(t, out)
			}
		})
	}
}

// TestUpdateOrder_CancelledContext verifies the UpdateOrder_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestUpdateOrder_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{}))
	ctx := testutil.CancelledCtx(t)
	_, err := UpdateOrder(ctx, client, UpdateInput{
		FullPath: testFullPath, IID: 1,
		ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20",
		RelativePosition: "BEFORE",
	})
	if err == nil {
		t.Fatal("UpdateOrder() expected context error, got nil")
	}
}

// TestUpdateOrder_MutationAPIError verifies UpdateOrder wraps HTTP errors from
// the reorder mutation endpoint.
//
// The parent work item resolves successfully, then workItemUpdate returns HTTP
// 403. The expected error contains epicIssueUpdate so callers can identify the
// failing reorder operation.
func TestUpdateOrder_MutationAPIError(t *testing.T) {
	client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{
		"workItem(iid": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQL(w, http.StatusOK, gqlWorkItemGIDData)
		},
		"workItemUpdate(": func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "bad", http.StatusForbidden) },
	}))

	_, err := UpdateOrder(context.Background(), client, UpdateInput{
		FullPath: testFullPath, IID: 1,
		ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20",
		RelativePosition: "BEFORE",
	})
	if err == nil || !strings.Contains(err.Error(), "epicIssueUpdate") {
		t.Fatalf("UpdateOrder() error = %v, want epicIssueUpdate", err)
	}
}

// assertSuggestion requires err to carry hint when it is hinted, and no
// suggestion of any kind when it is not.
func assertSuggestion(t *testing.T, err error, hint string, hinted bool) {
	t.Helper()
	if hinted && !strings.Contains(err.Error(), hint) {
		t.Errorf("error = %q, want it to contain %q", err, hint)
	}
	if !hinted && strings.Contains(err.Error(), "Suggestion:") {
		t.Errorf("error = %q, want no suggestion", err)
	}
}

// TestEpicIssueMutations_Refused_IsAnErrorNamingGitLabsReason verifies the
// three handlers that send workItemUpdate against a mutation GitLab refused.
// GitLab answers it with HTTP 200, the workItemUpdate field null and the
// reason in the top-level errors, which client-go does not turn into an error;
// each handler used to read the null payload as a link, an unlink or a
// reorder that had happened. Seven answers are held for each: a fine-grained
// token not granted Work Item: Update, whose sentence the errors layer then
// describes as the missing permission it is, GitLab's generic refusal, the two
// sentences GitLab puts in the payload when the role is what is missing, an
// error of the payload that says what is wrong, a null payload with no reason
// at all, which is an error rather than a success too, and a status GitLab
// gives to nothing, as a rate limit or an outage would answer. Only the
// generic refusal and the two sentences, which name no cause, are followed by
// the role the call takes, and the others by no suggestion at all. The mutation is
// held to having been sent once, so the error is the refusal of the request
// that reached GitLab and not a failure before it.
func TestEpicIssueMutations_Refused_IsAnErrorNamingGitLabsReason(t *testing.T) {
	const fineGrained = "Access denied: This operation requires a fine-grained personal access token with the following project permissions: [Work Item: Update]."
	answers := []struct {
		name   string
		status int
		body   string
		want   string
		hinted bool
	}{
		{
			name:   "a fine-grained token without the permission",
			status: http.StatusOK,
			body:   `{"data":{"workItemUpdate":null},"errors":[{"message":"` + fineGrained + `","path":["workItemUpdate"]}]}`,
			want:   "GraphQL errors: " + fineGrained,
		},
		{
			name:   "GitLab's generic refusal",
			status: http.StatusOK,
			body:   `{"data":{"workItemUpdate":null},"errors":[{"message":"` + toolutil.GraphQLResourceUnavailable + `"}]}`,
			want:   toolutil.GraphQLResourceUnavailable,
			hinted: true,
		},
		{
			name:   "a link or a move the role does not allow",
			status: http.StatusOK,
			body:   `{"data":{"workItemUpdate":{"errors":["No matching work item found. Make sure that you are adding a valid work item ID."]}}}`,
			want:   ": No matching work item found. Make sure that you are adding a valid work item ID. Suggestion: ",
			hinted: true,
		},
		{
			name:   "an unlink the role does not allow",
			status: http.StatusOK,
			body:   `{"data":{"workItemUpdate":{"errors":["No Work Item Link found"]}}}`,
			want:   ": No Work Item Link found. Suggestion: ",
			hinted: true,
		},
		{
			name:   "an error of the payload that says what is wrong",
			status: http.StatusOK,
			body:   `{"data":{"workItemUpdate":{"errors":["#10 cannot be added: it belongs to a different organization"]}}}`,
			want:   ": #10 cannot be added: it belongs to a different organization",
		},
		{
			name:   "no payload and no reason",
			status: http.StatusOK,
			body:   `{"data":{"workItemUpdate":null}}`,
			want:   ": GitLab answered with no workItemUpdate payload",
		},
		{
			name:   "a status no hint is for",
			status: http.StatusTeapot,
			body:   `{"message":"418 I'm a teapot"}`,
			want:   "418",
		},
	}
	handlers := []struct {
		name string
		op   string
		hint string
		call func(ctx context.Context, client *gitlabclient.Client) error
	}{
		{
			name: "Assign",
			op:   "epicIssueAssign",
			hint: ". Suggestion: linking takes at least the Guest role in the issue's project, and an epic you can read",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := Assign(ctx, client, AssignInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10})
				return err
			},
		},
		{
			name: "Remove",
			op:   "epicIssueRemove",
			hint: ". Suggestion: removing takes at least the Guest role in both the issue's project and the epic's group",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := Remove(ctx, client, RemoveInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10})
				return err
			},
		},
		{
			name: "UpdateOrder",
			op:   "epicIssueUpdate",
			hint: ". Suggestion: reordering takes at least the Guest role in both the issue's project and the epic's group",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := UpdateOrder(ctx, client, UpdateInput{
					FullPath: testFullPath, IID: 1,
					ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20",
					RelativePosition: "BEFORE",
				})
				return err
			},
		},
	}
	for _, h := range handlers {
		for _, answer := range answers {
			t.Run(h.name+"/"+answer.name, func(t *testing.T) {
				var mutations atomic.Int32
				client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{
					"workItem(iid": resolveHandler(testChildProject),
					"workItemUpdate(": func(w http.ResponseWriter, _ *http.Request) {
						mutations.Add(1)
						testutil.RespondJSON(w, answer.status, answer.body)
					},
				}))
				err := h.call(context.Background(), client)
				if err == nil {
					t.Fatalf("%s() = nil, want the refusal reported as an error", h.name)
				}
				if !strings.HasPrefix(err.Error(), h.op) || !strings.Contains(err.Error(), answer.want) {
					t.Errorf("%s() error = %q, want it to begin %q and contain %q", h.name, err, h.op, answer.want)
				}
				assertSuggestion(t, err, h.hint, answer.hinted)
				if got := mutations.Load(); got != 1 {
					t.Errorf("workItemUpdate sent %d times, want once", got)
				}
			})
		}
		t.Run(h.name+"/the errors layer names the missing permission", func(t *testing.T) {
			client := testutil.NewTestClient(t, graphqlMux(map[string]http.HandlerFunc{
				"workItem(iid": resolveHandler(testChildProject),
				"workItemUpdate(": func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, http.StatusOK, `{"data":{"workItemUpdate":null},"errors":[{"message":"`+fineGrained+`"}]}`)
				},
			}))
			err := h.call(context.Background(), client)
			if got := toolutil.SanitizeError(err).Error(); !strings.HasPrefix(got, "access denied: this call needs the fine-grained project permission [Work Item: Update]") {
				t.Errorf("SanitizeError(%s()) = %q, want it to lead with the missing permission", h.name, got)
			}
		})
	}
}

// --------------------------------------------------------------------------
// Input guards
// --------------------------------------------------------------------------

// TestEpicIssueHandlers_ZeroEpicIID_RefusedWithoutReachingGitLab holds all four
// handlers to refusing an absent epic_iid before they build a request, and to
// naming the parameter when they do.
//
// Both halves matter, and the refusal text alone states neither. A guard
// written `< 0` rather than `<= 0` lets a zero through, and what follows is
// not a harmless no-op: List asks GitLab for the hierarchy of the work item
// with iid "0", and the other three resolve a GID for epic 0 and fail a round
// trip later carrying a hint that itself contains the word "iid". An assertion
// on that word would therefore pass on the wrong error entirely. So this
// counts the requests that reached the instance, which must be none, and
// quotes the refusal far enough to be about the parameter.
func TestEpicIssueHandlers_ZeroEpicIID_RefusedWithoutReachingGitLab(t *testing.T) {
	tests := []struct {
		name string
		call func(ctx context.Context, client *gitlabclient.Client) error
	}{
		{
			name: "List",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := List(ctx, client, ListInput{FullPath: testFullPath, IID: 0})
				return err
			},
		},
		{
			name: "Assign",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := Assign(ctx, client, AssignInput{
					FullPath: testFullPath, IID: 0,
					ChildProjectPath: testChildProject, ChildIID: 10,
				})
				return err
			},
		},
		{
			name: "Remove",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := Remove(ctx, client, RemoveInput{
					FullPath: testFullPath, IID: 0,
					ChildProjectPath: testChildProject, ChildIID: 10,
				})
				return err
			},
		},
		{
			name: "UpdateOrder",
			call: func(ctx context.Context, client *gitlabclient.Client) error {
				_, err := UpdateOrder(ctx, client, UpdateInput{
					FullPath: testFullPath, IID: 0,
					ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20",
					RelativePosition: "BEFORE",
				})
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The handler counts rather than aborting: it runs on the
			// httptest server's own goroutine, where FailNow would take the
			// server down instead of failing the test.
			var reached atomic.Int64
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				reached.Add(1)
				testutil.RespondGraphQL(w, http.StatusOK, gqlNamespaceNull)
			}))

			err := tt.call(context.Background(), client)
			if err == nil || !strings.Contains(err.Error(), wantEpicIIDRequired) {
				t.Errorf("%s() error = %v, want containing %q", tt.name, err, wantEpicIIDRequired)
			}
			if got := reached.Load(); got != 0 {
				t.Errorf("%s() made %d request(s) to GitLab for a zero epic_iid, want none", tt.name, got)
			}
		})
	}
}

// --------------------------------------------------------------------------
// normalizeState
// --------------------------------------------------------------------------

// parentMux answers the parent read the remove and reorder guards send, from
// parents (a work item's global ID to its parent's, "" for none) or, for an
// item parents does not name, with the epic gid://gitlab/WorkItem/1, and hands
// every other request to testutil.GraphQLHandler(handlers).
//
// It reads the request itself rather than adding a key, because the guard's
// document selects the hierarchy widget and the listing's key in these tests
// is that widget's name, so a key would route one to the other.
func parentMux(parents map[string]string, handlers map[string]http.HandlerFunc) http.Handler {
	rest := testutil.GraphQLHandler(handlers)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		if json.Unmarshal(body, &req) != nil || !strings.Contains(req.Query, "workItem(id:") {
			rest.ServeHTTP(w, r)
			return
		}
		id, _ := req.Variables["id"].(string)
		parent, named := parents[id]
		if !named {
			parent = "gid://gitlab/WorkItem/1"
		}
		parentJSON := "null"
		if parent != "" {
			parentJSON = `{"id": "` + parent + `", "reference": "my-group#` + strings.TrimPrefix(parent, "gid://gitlab/WorkItem/") + `"}`
		}
		testutil.RespondGraphQL(w, http.StatusOK, `{"workItem": {"id": "`+id+`", "reference": "my-group/my-project#`+
			strings.TrimPrefix(id, "gid://gitlab/WorkItem/")+`", "widgets": [{}, {"parent": `+parentJSON+`}]}}`)
	})
}

// TestRemoveAndReorder_ChildOfAnotherEpic_IsRefusedBeforeAnyWrite verifies
// that removal and reordering act only on children of the epic the caller
// named (issue 1301).
//
// Remove resolved the epic and then cleared the child's parent, whichever
// epic that was, and reorder sent the child with the named epic as its
// parent, which GitLab reads as a move into it. A caller naming the wrong or
// a stale epic therefore unlinked or moved an issue it never asked about,
// and was told the operation succeeded. Each now reads the child's parent,
// and the reorder the adjacent item's too, and refuses unless it is the epic
// named, saying where the item belongs; the mutation is never sent.
func TestRemoveAndReorder_ChildOfAnotherEpic_IsRefusedBeforeAnyWrite(t *testing.T) {
	remove := RemoveInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10}
	reorder := UpdateInput{FullPath: testFullPath, IID: 1, ChildID: "gid://gitlab/WorkItem/10", AdjacentID: "gid://gitlab/WorkItem/20", RelativePosition: "BEFORE"}
	tests := []struct {
		name    string
		parents map[string]string
		reorder bool
		wantErr string
	}{
		{name: "remove a child of another epic", parents: map[string]string{"gid://gitlab/WorkItem/10": "gid://gitlab/WorkItem/2"}, wantErr: "my-group#2"},
		{name: "remove an item in no epic", parents: map[string]string{"gid://gitlab/WorkItem/10": ""}, wantErr: "no parent"},
		{name: "reorder a child of another epic", parents: map[string]string{"gid://gitlab/WorkItem/10": "gid://gitlab/WorkItem/2"}, reorder: true, wantErr: "my-group#2"},
		{name: "reorder beside an item of another epic", parents: map[string]string{"gid://gitlab/WorkItem/20": "gid://gitlab/WorkItem/3"}, reorder: true, wantErr: "my-group#3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var writes atomic.Int32
			client := testutil.NewTestClient(t, parentMux(tt.parents, map[string]http.HandlerFunc{
				"workItem(iid": resolveHandler(testChildProject),
				"workItemUpdate(": func(w http.ResponseWriter, _ *http.Request) {
					writes.Add(1)
					testutil.RespondGraphQL(w, http.StatusOK, gqlRemoveParentData)
				},
			}))
			var err error
			if tt.reorder {
				_, err = UpdateOrder(context.Background(), client, reorder)
			} else {
				_, err = Remove(context.Background(), client, remove)
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want a refusal naming %q", err, tt.wantErr)
			}
			if writes.Load() != 0 {
				t.Errorf("the mutation was sent %d time(s) for an item the epic does not hold", writes.Load())
			}
		})
	}
}

// TestRemove_ItemTheGuardCannotRead_IsRefusedBeforeAnyWrite holds the parent
// read to the same rule as the ownership it checks: an item GitLab will not
// describe (the read refused, answered null with a reason, or answered null
// with none) is not shown to belong to the epic, so the removal is refused
// and the mutation never sent. Only an item GitLab gives no reason about is
// followed by where to look it up.
func TestRemove_ItemTheGuardCannotRead_IsRefusedBeforeAnyWrite(t *testing.T) {
	const hint = ". Suggestion: verify the item with group.epic_issue_list"
	tests := []struct {
		name    string
		guard   http.HandlerFunc
		wantErr string
		hinted  bool
	}{
		{
			name:    "the read fails",
			guard:   func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", http.StatusInternalServerError) },
			wantErr: "the server encountered an unexpected condition: failed",
		},
		{
			name: "a refusal that names no cause",
			guard: func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"data": {"workItem": null}, "errors": [{"message": "`+toolutil.GraphQLResourceUnavailable+`"}]}`)
			},
			wantErr: toolutil.GraphQLResourceUnavailable,
			hinted:  true,
		},
		{
			name: "null with a reason",
			guard: func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"data": {"workItem": null}, "errors": [{"message": "The resource that you are attempting to access does not exist"}]}`)
			},
			wantErr: "does not exist",
		},
		{
			name: "null with no reason",
			guard: func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondGraphQL(w, http.StatusOK, `{"workItem": null}`)
			},
			wantErr: "the issue gid://gitlab/WorkItem/10 not found, or not one this token can read",
			hinted:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var writes atomic.Int32
			client := testutil.NewTestClient(t, testutil.GraphQLHandler(map[string]http.HandlerFunc{
				"workItem(iid": resolveHandler(testChildProject),
				"workItem(id:": tt.guard,
				"workItemUpdate(": func(w http.ResponseWriter, _ *http.Request) {
					writes.Add(1)
					testutil.RespondGraphQL(w, http.StatusOK, gqlRemoveParentData)
				},
			}))
			_, err := Remove(context.Background(), client, RemoveInput{FullPath: testFullPath, IID: 1, ChildProjectPath: testChildProject, ChildIID: 10})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Remove() error = %v, want containing %q", err, tt.wantErr)
			}
			assertSuggestion(t, err, hint, tt.hinted)
			if writes.Load() != 0 {
				t.Errorf("the mutation was sent %d time(s) for an item the guard could not read", writes.Load())
			}
		})
	}
}

// TestQueryItemParent_Complexity_IsUnderGitLabsLimit holds the removal and
// reorder guard's read under the complexity GitLab refuses a query above. The
// figure is the estimate testutil computes from the pinned schema; no GitLab
// has reported one for this document, so it is held under the limit rather
// than pinned.
func TestQueryItemParent_Complexity_IsUnderGitLabsLimit(t *testing.T) {
	got, err := testutil.GitLabQueryComplexity(queryItemParent, map[string]any{"id": "gid://gitlab/WorkItem/10"})
	if err != nil {
		t.Fatalf("GitLabQueryComplexity() error = %v", err)
	}
	if got > testutil.GitLabAuthenticatedMaxComplexity {
		t.Errorf("queryItemParent costs %d, over the %d GitLab refuses a query above", got, testutil.GitLabAuthenticatedMaxComplexity)
	}
}

// TestNormalizeState uses table-driven subtests to verify that normalizeState maps GraphQL state strings to canonical lowercase forms and passes unknown values through unchanged.
func TestNormalizeState(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"OPEN", "opened"},
		{"CLOSED", "closed"},
		{"open", "opened"},
		{"closed", "closed"},
		{"UNKNOWN", "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			if got := normalizeState(tt.input); got != tt.want {
				t.Errorf("normalizeState(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// --------------------------------------------------------------------------
// Markdown formatters
// --------------------------------------------------------------------------

// TestFormatListMarkdown checks the whole rendering of an epic's issues and of
// an epic with none: the ID column the assign and remove actions take, the
// linked reference the preserve-links hint is about, the state emoji, and the
// cursor line separated from the last row by a blank line.
func TestFormatListMarkdown(t *testing.T) {
	tests := []struct {
		name  string
		input ListOutput
		want  string
	}{
		{
			name: "renders issues table with labels",
			input: ListOutput{
				Issues: []ChildOutput{
					{
						ID: "gid://gitlab/Issue/1", IID: 10, Reference: "g/p#10", Type: "Issue", Title: "Fix login bug", State: "opened",
						Author: "alice", Labels: []string{"bug", "critical"}, CreatedAt: "2026-01-15T10:00:00Z",
						WebURL: "https://gitlab.example.com/g/p/-/issues/10",
					},
					{
						// No reference: the row falls back to the IID.
						ID: "gid://gitlab/Issue/2", IID: 20, Type: "Task", Title: "Add feature", State: "closed",
						Author: "bob", CreatedAt: "2026-02-01T12:00:00Z",
					},
				},
				Pagination: toolutil.GraphQLPaginationOutput{HasNextPage: true, EndCursor: "cursor1"},
			},
			want: "## Epic Issues (2)\n\n" +
				"| ID | Reference | Type | Title | State | Author | Labels | Created |\n" +
				"| --- | --- | --- | --- | --- | --- | --- | --- |\n" +
				"| `gid://gitlab/Issue/1` | [g/p#10](https://gitlab.example.com/g/p/-/issues/10) | Issue | Fix login bug | 🟢 opened | @alice | bug, critical | 15 Jan 2026 10:00 UTC |\n" +
				"| `gid://gitlab/Issue/2` | #20 | Task | Add feature | 🔴 closed | @bob |  | 1 Feb 2026 12:00 UTC |\n" +
				"\n" + toolutil.FormatGraphQLPagination(toolutil.GraphQLPaginationOutput{HasNextPage: true, EndCursor: "cursor1"}, 2) + "\n" +
				"\n---\n💡 **Next steps:**\n" +
				"- " + toolutil.HintPreserveLinks + "\n" +
				"- Use action 'group.epic_issue_assign' to add an issue to this epic\n" +
				"- Use action 'group.epic_issue_remove' to unlink an issue from this epic\n",
		},
		{
			// A state the query did not select leaves the cell empty rather
			// than showing the fallback emoji, which would read as a state
			// GitLab has and this tree does not recognize instead of as the
			// absence it is.
			name: "leaves the state cell empty when there is no state",
			input: ListOutput{
				Issues: []ChildOutput{{
					ID: "gid://gitlab/Issue/3", IID: 30, Title: "No state", State: "",
					Author: "carol", CreatedAt: "2026-03-01T09:00:00Z",
				}},
			},
			want: "## Epic Issues (1)\n\n" +
				"| ID | Reference | Type | Title | State | Author | Labels | Created |\n" +
				"| --- | --- | --- | --- | --- | --- | --- | --- |\n" +
				"| `gid://gitlab/Issue/3` | #30 |  | No state |  | @carol |  | 1 Mar 2026 09:00 UTC |\n" +
				"\n" + toolutil.FormatGraphQLPagination(toolutil.GraphQLPaginationOutput{}, 1) + "\n" +
				"\n---\n💡 **Next steps:**\n" +
				"- " + toolutil.HintPreserveLinks + "\n" +
				"- Use action 'group.epic_issue_assign' to add an issue to this epic\n" +
				"- Use action 'group.epic_issue_remove' to unlink an issue from this epic\n",
		},
		{
			name:  "renders empty list message",
			input: ListOutput{Issues: nil},
			want:  "No issues in this epic found.\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatListMarkdown(tt.input); got != tt.want {
				t.Errorf("FormatListMarkdown()\n got %q\nwant %q", got, tt.want)
			}
		})
	}
}

// TestFormatAssignMarkdown verifies the AssignMarkdown Markdown formatter for a representative assign input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatAssignMarkdown(t *testing.T) {
	hints := "\n---\n💡 **Next steps:**\n" +
		"- Use action 'group.epic_issue_list' to view all issues in the epic\n" +
		"- Use action 'group.epic_issue_remove' to unlink an issue from the epic\n"
	tests := []struct {
		name string
		out  AssignOutput
		want string
	}{
		{
			name: "renders assigned action",
			out:  AssignOutput{EpicGID: "gid://gitlab/WorkItem/1", ChildGID: "gid://gitlab/WorkItem/10"},
			want: "## Epic Issue assigned\n\n" +
				"- **Epic**: `gid://gitlab/WorkItem/1`\n" +
				"- **Issue**: `gid://gitlab/WorkItem/10`\n" + hints,
		},
		{
			// An absent value writes nothing: the heading and the guidance
			// section stand alone rather than showing a label with an empty
			// code span after it.
			name: "handles empty GIDs",
			out:  AssignOutput{},
			want: "## Epic Issue assigned\n" + hints,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatAssignMarkdown(tt.out); got != tt.want {
				t.Errorf("FormatAssignMarkdown()\n got %q\nwant %q", got, tt.want)
			}
		})
	}
}

// TestFormatRemoveMarkdown_IsTheRemovalCard holds the removal to a card of its
// own: it used to be answered with the assignment's type, so every removal
// read "Epic Issue assigned" and offered to remove the issue it had just
// removed.
func TestFormatRemoveMarkdown_IsTheRemovalCard(t *testing.T) {
	want := "## Epic Issue removed\n\n" +
		"- **Epic**: `gid://gitlab/WorkItem/1`\n" +
		"- **Issue**: `gid://gitlab/WorkItem/10`\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'group.epic_issue_list' to view the issues left in the epic\n" +
		"- Use action 'group.epic_issue_assign' to assign the issue to an epic again\n"
	got := FormatRemoveMarkdown(RemoveOutput{EpicGID: "gid://gitlab/WorkItem/1", ChildGID: "gid://gitlab/WorkItem/10"})
	if got != want {
		t.Errorf("FormatRemoveMarkdown()\n got %q\nwant %q", got, want)
	}
	if name := toolutil.RegisteredMarkdownFormatterName(reflect.TypeFor[RemoveOutput]()); !strings.HasSuffix(name, ".FormatRemoveMarkdown") {
		t.Errorf("formatter registered for RemoveOutput = %q, want FormatRemoveMarkdown", name)
	}
}
