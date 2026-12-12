// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// children_test.go covers the four child handlers: the route, query and
// body each sends at its scope, the cursor and the next link a list follows,
// the child each decodes, the refusals before any request, the hints
// GitLab's refusals carry and the context each request carries.
package workitemchildren

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemrest"
)

// cursor is a cursor as GitLab writes one.
const cursor = "eyJpZCI6IjE0In0"

// childJSON is one API::Entities::WorkItemBasic with the fields a caller
// asked for beside the four GitLab always sends.
const childJSON = `{"id":101,"global_id":"gid://gitlab/WorkItem/101","iid":5,"title":"First task","state":"opened",` +
	`"work_item_type":{"id":5,"name":"Task","icon_name":"work-item-task"},"web_url":"https://gitlab.example.com/g/p/-/work_items/5",` +
	`"has_children":false,"features":{"labels":{"labels":[]}}}`

// The two containers the cases name.
var (
	project   = ProjectWorkItem{ProjectID: "g/p", WorkItemIID: 2}
	namespace = NamespaceWorkItem{NamespaceID: "g/p", WorkItemIID: 2}
)

// listCall calls one of the two lists with a filter.
type listCall func(context.Context, *gitlab.Client, ListFilter) (ListOutput, error)

// listCases are the two lists and the route each sends.
var listCases = []struct {
	name string
	call listCall
	path string
}{
	{name: "project", call: func(ctx context.Context, c *gitlab.Client, f ListFilter) (ListOutput, error) {
		return ListProject(ctx, c, ProjectListInput{ProjectWorkItem: project, ListFilter: f})
	}, path: "/api/v4/projects/g%2Fp/-/work_items/2/children"},
	{name: "namespace", call: func(ctx context.Context, c *gitlab.Client, f ListFilter) (ListOutput, error) {
		return ListNamespace(ctx, c, NamespaceListInput{NamespaceWorkItem: namespace, ListFilter: f})
	}, path: "/api/v4/namespaces/g%2Fp/-/work_items/2/children"},
}

// TestList_FiltersAndCursor_AreSentAsGitLabNamesThem holds each list to its
// route and to the filters, fields, features, page size and bare cursor it
// was given, and to the child the mock answers with.
func TestList_FiltersAndCursor_AreSentAsGitLabNamesThem(t *testing.T) {
	for _, tc := range listCases {
		t.Run(tc.name, func(t *testing.T) {
			var path atomic.Value
			var query atomic.Pointer[url.Values]
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path.Store(r.Method + " " + r.URL.EscapedPath())
				q := r.URL.Query()
				query.Store(&q)
				testutil.RespondJSON(w, http.StatusOK, "["+childJSON+"]")
			}))
			out, err := tc.call(t.Context(), client, ListFilter{
				State: "opened", Fields: []string{"state", "web_url"}, Features: []string{"labels"}, PerPage: 10, PageToken: cursor,
			})
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if path.Load() != http.MethodGet+" "+tc.path {
				t.Errorf("request = %v, want GET %s", path.Load(), tc.path)
			}
			want := url.Values{"state": {"opened"}, "fields": {"state,web_url"}, "features": {"labels"}, "per_page": {"10"}, "cursor": {cursor}}
			if got := *query.Load(); !maps.EqualFunc(got, want, slices.Equal) {
				t.Errorf("query = %v, want %v", got, want)
			}
			if len(out.Children) != 1 {
				t.Fatalf("children = %+v, want one", out.Children)
			}
			child := out.Children[0]
			if child.ID != 101 || child.IID != 5 || child.WorkItemType == nil || child.WorkItemType.Name != "Task" ||
				child.HasChildren == nil || *child.HasChildren || child.Features["labels"] == nil {
				t.Errorf("child = %+v, want every key of the entity", child)
			}
		})
	}
}

// TestList_NextLink_IsFollowedWhole reads each list past its first page
// through the next_page_token it publishes.
func TestList_NextLink_IsFollowedWhole(t *testing.T) {
	for _, tc := range listCases {
		t.Run(tc.name, func(t *testing.T) {
			// The listing compares the path as the mock reads it, unescaped.
			unescaped, err := url.PathUnescape(tc.path)
			if err != nil {
				t.Fatalf("unescape %s: %v", tc.path, err)
			}
			listing := &testutil.KeysetListing{Path: unescaped, Param: "cursor", Value: cursor, First: "[" + childJSON + "]", Second: `[]`}
			client := testutil.NewTestClient(t, listing)
			first, err := tc.call(t.Context(), client, ListFilter{State: "opened", PerPage: 1})
			if err != nil {
				t.Fatalf("first page: %v", err)
			}
			if !first.Pagination.HasMore || first.Pagination.NextPageToken != listing.NextLink() {
				t.Fatalf("first page pagination = %+v, want the next link %s", first.Pagination, listing.NextLink())
			}
			second, err := tc.call(t.Context(), client, ListFilter{PageToken: first.Pagination.NextPageToken})
			if err != nil {
				t.Fatalf("second page: %v", err)
			}
			if second.Children == nil || len(second.Children) != 0 || second.Pagination.HasMore {
				t.Errorf("second page = %+v, want an empty page with no successor", second)
			}
			queries := listing.Queries()
			want := url.Values{"state": {"opened"}, "per_page": {"1"}, "cursor": {cursor}}
			if len(queries) != 2 || !maps.EqualFunc(queries[1], want, slices.Equal) {
				t.Errorf("queries = %v, want the second to be exactly %v", queries, want)
			}
		})
	}
}

// TestList_TokenThatIsNoLink_IsSentAsTheCursor holds a page_token that holds
// a '?' but does not parse as a link with a query to the cursor it is: sent
// as one, so GitLab refuses it, rather than dropped, which would bring back
// the first page as if it were the page asked for.
func TestList_TokenThatIsNoLink_IsSentAsTheCursor(t *testing.T) {
	for _, token := range []string{"abc?", "%zz?cursor=x"} {
		for _, tc := range listCases {
			t.Run(tc.name+" "+token, func(t *testing.T) {
				var query atomic.Pointer[url.Values]
				client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					q := r.URL.Query()
					query.Store(&q)
					testutil.RespondJSON(w, http.StatusOK, `[]`)
				}))
				if _, err := tc.call(t.Context(), client, ListFilter{PageToken: token}); err != nil {
					t.Fatalf("error: %v", err)
				}
				want := url.Values{"cursor": {token}}
				if got := query.Load(); got == nil || !maps.EqualFunc(*got, want, slices.Equal) {
					t.Errorf("query = %v, want exactly %v", got, want)
				}
			})
		}
	}
}

// TestReorder_SendsTheChildAndTheSibling holds each reorder to its route,
// to the body naming the sibling and to the child it answers.
func TestReorder_SendsTheChildAndTheSibling(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) (Output, error)
		path string
		body string
	}{
		{name: "project before", call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
			return ReorderProject(ctx, c, ProjectReorderInput{ProjectWorkItem: project, ChildID: 101, MoveBeforeID: 102})
		}, path: "/api/v4/projects/g%2Fp/-/work_items/2/children/101", body: `{"move_before_id":102}`},
		{name: "project after", call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
			return ReorderProject(ctx, c, ProjectReorderInput{ProjectWorkItem: project, ChildID: 101, MoveAfterID: 103})
		}, path: "/api/v4/projects/g%2Fp/-/work_items/2/children/101", body: `{"move_after_id":103}`},
		{name: "namespace after", call: func(ctx context.Context, c *gitlab.Client) (Output, error) {
			return ReorderNamespace(ctx, c, NamespaceReorderInput{NamespaceWorkItem: namespace, ChildID: 101, MoveAfterID: 103})
		}, path: "/api/v4/namespaces/g%2Fp/-/work_items/2/children/101", body: `{"move_after_id":103}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var request, body atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent, _ := io.ReadAll(r.Body)
				request.Store(r.Method + " " + r.URL.EscapedPath())
				body.Store(strings.TrimSpace(string(sent)))
				testutil.RespondJSON(w, http.StatusOK, childJSON)
			}))
			out, err := tt.call(t.Context(), client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if request.Load() != http.MethodPut+" "+tt.path || body.Load() != tt.body {
				t.Errorf("request = %v %v, want PUT %s %s", request.Load(), body.Load(), tt.path, tt.body)
			}
			if out.ID != 101 || out.Title != "First task" {
				t.Errorf("output = %+v, want the moved child", out)
			}
		})
	}
}

// TestHandlers_CreateNoteEmail_IsNotPublished holds a child whose answer
// carries create_note_email, which GitLab sends when fields names it, to an
// output that does not repeat it, on the list and on the reorder: the
// address is minted for the token's own user and lets whoever holds it
// comment as that user.
func TestHandlers_CreateNoteEmail_IsNotPublished(t *testing.T) {
	const address = "incoming+g-p-5-reply-token-issue-5@gitlab.example.com"
	child := `{"id":101,"iid":5,"title":"First task","create_note_email":"` + address + `"}`
	tests := []struct {
		name string
		body string
		call func(context.Context, *gitlab.Client) (any, error)
	}{
		{name: "list", body: "[" + child + "]", call: func(ctx context.Context, c *gitlab.Client) (any, error) {
			return ListProject(ctx, c, ProjectListInput{ProjectWorkItem: project, Fields: []string{"create_note_email"}})
		}},
		{name: "reorder", body: child, call: func(ctx context.Context, c *gitlab.Client) (any, error) {
			return ReorderNamespace(ctx, c, NamespaceReorderInput{NamespaceWorkItem: namespace, ChildID: 101, MoveBeforeID: 102})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.body)
			}))
			out, err := tt.call(t.Context(), client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			published, err := json.Marshal(out)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if !strings.Contains(string(published), "First task") {
				t.Fatalf("output = %s, want the child", published)
			}
			if strings.Contains(string(published), "create_note_email") || strings.Contains(string(published), address) {
				t.Errorf("output = %s, want no create_note_email", published)
			}
		})
	}
}

// TestHandlers_MissingArguments_AreRefusedBeforeAnyRequest holds every
// handler to the parameter its refusal names, with nothing sent.
func TestHandlers_MissingArguments_AreRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
		want string
	}{
		{name: "list without project", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListProject(ctx, c, ProjectListInput{WorkItemIID: 2})
			return err
		}, want: "project_id"},
		{name: "list without namespace", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListNamespace(ctx, c, NamespaceListInput{WorkItemIID: 2})
			return err
		}, want: workitemrest.ParamNamespaceID},
		{name: "list without namespace work item", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListNamespace(ctx, c, NamespaceListInput{NamespaceID: "g"})
			return err
		}, want: workitemrest.ParamWorkItemIID},
		{name: "list with per_page above the maximum", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListProject(ctx, c, ProjectListInput{ProjectWorkItem: project, PerPage: 500})
			return err
		}, want: "per_page must be between 1 and 100, got 500"},
		{name: "list with a negative per_page", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListNamespace(ctx, c, NamespaceListInput{NamespaceWorkItem: namespace, PerPage: -1})
			return err
		}, want: "per_page must be between 1 and 100, got -1"},
		{name: "reorder without child", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ReorderProject(ctx, c, ProjectReorderInput{ProjectWorkItem: project, MoveBeforeID: 3})
			return err
		}, want: paramChildID},
		{name: "reorder without sibling", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ReorderNamespace(ctx, c, NamespaceReorderInput{NamespaceWorkItem: namespace, ChildID: 101})
			return err
		}, want: "move_before_id, the ID of the sibling the child goes after, or move_after_id, the ID of the sibling the child goes before"},
		{name: "reorder with a negative move_before_id beside a valid move_after_id", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ReorderProject(ctx, c, ProjectReorderInput{ProjectWorkItem: project, ChildID: 101, MoveBeforeID: -1, MoveAfterID: 5})
			return err
		}, want: "move_before_id must be the positive ID of a sibling, got -1"},
		{name: "reorder with a negative move_after_id beside a valid move_before_id", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ReorderNamespace(ctx, c, NamespaceReorderInput{NamespaceWorkItem: namespace, ChildID: 101, MoveBeforeID: 5, MoveAfterID: -3})
			return err
		}, want: "move_after_id must be the positive ID of a sibling, got -3"},
		{name: "reorder without project work item", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ReorderProject(ctx, c, ProjectReorderInput{ProjectID: "5", ChildID: 1, MoveAfterID: 2})
			return err
		}, want: workitemrest.ParamWorkItemIID},
		{name: "reorder without namespace", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ReorderNamespace(ctx, c, NamespaceReorderInput{ChildID: 1, MoveAfterID: 2})
			return err
		}, want: workitemrest.ParamNamespaceID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want a refusal naming %s", err, tt.want)
			}
		})
	}
}

// TestHandlers_Refusals_CarryTheWayOut holds the hint each status GitLab
// refuses a list or a reorder with carries. A reorder's 404 names the
// sibling as well as the child, since GitLab answers 404 for a sibling that is
// not a child of the parent or that the caller cannot read; a list's does
// not, and a reorder's 422 does not send the caller to the sibling, which a
// 422 is never about.
func TestHandlers_Refusals_CarryTheWayOut(t *testing.T) {
	tests := []struct {
		name   string
		status int
		call   func(context.Context, *gitlab.Client) error
		hints  []string
		absent []string
	}{
		{name: "list flag off", status: http.StatusNotFound, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListProject(ctx, c, ProjectListInput{ProjectWorkItem: project})
			return err
		}, hints: []string{"work_item_iid", "work_item_rest_api"}, absent: []string{"move_before_id", "move_after_id"}},
		{name: "list unreadable cursor", status: http.StatusBadRequest, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListNamespace(ctx, c, NamespaceListInput{NamespaceWorkItem: namespace})
			return err
		}, hints: []string{"page_token"}},
		{name: "reorder not saved", status: http.StatusUnprocessableEntity, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ReorderProject(ctx, c, ProjectReorderInput{ProjectWorkItem: project, ChildID: 1, MoveBeforeID: 2})
			return err
		}, hints: []string{"could not save the child at its new position", "Couldn't re-order due to an internal error."}, absent: []string{"move_before_id", "move_after_id"}},
		{name: "reorder child or sibling not found", status: http.StatusNotFound, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ReorderNamespace(ctx, c, NamespaceReorderInput{NamespaceWorkItem: namespace, ChildID: 1, MoveBeforeID: 2})
			return err
		}, hints: []string{"child_id", "move_before_id", "move_after_id", "the ID (not the IID) of a child of this parent that the caller can read", "work_item_rest_api"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			err := tt.call(t.Context(), client)
			if err == nil {
				t.Fatal("error = nil, want the refusal")
			}
			for _, hint := range tt.hints {
				if !strings.Contains(err.Error(), hint) {
					t.Errorf("error = %v, want the hint naming %q", err, hint)
				}
			}
			for _, word := range tt.absent {
				if strings.Contains(err.Error(), word) {
					t.Errorf("error = %v, want no mention of %q", err, word)
				}
			}
		})
	}
}

// TestHandlers_Context_IsCarriedByTheRequest proves every handler sends its
// request with the caller's context.
func TestHandlers_Context_IsCarriedByTheRequest(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{name: "project list", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListProject(ctx, c, ProjectListInput{ProjectWorkItem: project})
			return err
		}},
		{name: "namespace list", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListNamespace(ctx, c, NamespaceListInput{NamespaceWorkItem: namespace})
			return err
		}},
		{name: "project reorder", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ReorderProject(ctx, c, ProjectReorderInput{ProjectWorkItem: project, ChildID: 1, MoveBeforeID: 2})
			return err
		}},
		{name: "namespace reorder", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ReorderNamespace(ctx, c, NamespaceReorderInput{NamespaceWorkItem: namespace, ChildID: 1, MoveAfterID: 2})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestList_CredentialInPageToken_IsRefusedBeforeAnyRequest holds a
// page_token that is a link carrying a credential to a refusal, so a token
// smuggled into the continuation never authenticates a request.
func TestList_CredentialInPageToken_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListProject(t.Context(), client, ProjectListInput{
		ProjectWorkItem: project, PageToken: "https://gitlab.example.com/api/v4/x?cursor=y&access_token=secret",
	})
	if err == nil || !strings.Contains(err.Error(), "access_token") || !strings.Contains(err.Error(), opList) {
		t.Errorf("error = %v, want the refusal of the credential under %s", err, opList)
	}
}

// TestReorder_RequestError_IsReportedAndSendsNothing holds a reorder whose
// request could not be built to that error under its operation. client-go's
// NewRequest has no input it refuses for the fixed PUT, so the refusal is
// planted through the seam, and the mock fails the test if anything reaches
// it.
func TestReorder_RequestError_IsReportedAndSendsNothing(t *testing.T) {
	original := newRequest
	t.Cleanup(func() { newRequest = original })
	refused := errors.New("request refused")
	newRequest = func(*gl.Client, string, string, any, []gl.RequestOptionFunc) (*retryablehttp.Request, error) {
		return nil, refused
	}
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ReorderProject(t.Context(), client, ProjectReorderInput{ProjectWorkItem: project, ChildID: 1, MoveBeforeID: 2})
	if !errors.Is(err, refused) || !strings.Contains(err.Error(), opReorder) {
		t.Errorf("error = %v, want the refused request under %s", err, opReorder)
	}
}

// TestHandlers_EndedContext_SendsNothing holds a call whose context has
// ended to the cancellation, before any request.
func TestHandlers_EndedContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListNamespace(testutil.CancelledCtx(t), client, NamespaceListInput{NamespaceWorkItem: namespace})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}
