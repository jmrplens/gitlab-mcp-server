// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// work_item_discussions_test.go covers the nine thread handlers of a
// project, a namespace and a group: the route, method, query and body each
// sends, the thread and the page they publish with the thread's own
// resolution state, the refusals before any request, the hints GitLab's
// refusals carry, and the context each request carries.
package workitemdiscussions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// threadID is a discussion's hexadecimal ID.
const threadID = "6a9c1750b37d513a43987b574953fceb50b03ce7"

// noteBody is one API::Entities::Note of a thread.
const noteBody = `{"id":21,"type":"DiscussionNote","body":"first","author":{"id":1,"username":"root"},` +
	`"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T10:00:00Z","system":false,"internal":false,` +
	`"noteable_id":5,"noteable_type":"Issue","noteable_iid":3,"resolvable":true,"resolved":true,` +
	`"resolved_by":{"id":1,"username":"root"},"confidential":false,"imported":false}`

// threadBody is one API::Entities::Discussion, resolved.
const threadBody = `{"id":"` + threadID + `","individual_note":false,"resolvable":true,"resolved":true,"notes":[` + noteBody + `]}`

// recorded is what one request carried.
type recorded struct {
	method, path, query, body string
}

// recordingClient answers every request with status and body, a next link
// for a list when link is set, and stores what the last request carried.
func recordingClient(t *testing.T, status int, body, link string, got *atomic.Value) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		got.Store(recorded{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: string(sent)})
		if link != "" {
			w.Header().Set("Link", "<"+link+">; rel=\"next\"")
		}
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// threadResult is what a thread handler answered, whichever type it is.
type threadResult struct {
	id                   string
	resolvable, resolved bool
	notes                int
}

// TestThreads_Requests_SendTheRouteAndPublishTheThread holds the reads, the
// creates and the resolves of every scope to their route, method and body,
// and to the thread they answer with its own resolution state.
func TestThreads_Requests_SendTheRouteAndPublishTheThread(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) (threadResult, error)
		want recorded
	}{
		{name: "project get", call: func(ctx context.Context, c *gitlabclient.Client) (threadResult, error) {
			out, err := GetProject(ctx, c, GetInput{ProjectID: "group/project", WorkItemIID: 3, DiscussionID: threadID})
			return threadResult{out.ID, out.Resolvable, out.Resolved, len(out.Notes)}, err
		}, want: recorded{method: http.MethodGet, path: "/api/v4/projects/group%2Fproject/-/work_items/3/discussions/" + threadID}},
		{name: "namespace get", call: func(ctx context.Context, c *gitlabclient.Client) (threadResult, error) {
			out, err := GetNamespace(ctx, c, NamespaceGetInput{NamespaceID: "9", WorkItemIID: 3, DiscussionID: threadID})
			return threadResult{out.ID, out.Resolvable, out.Resolved, len(out.Notes)}, err
		}, want: recorded{method: http.MethodGet, path: "/api/v4/namespaces/9/-/work_items/3/discussions/" + threadID}},
		{name: "project create", call: func(ctx context.Context, c *gitlabclient.Client) (threadResult, error) {
			internal := false
			out, err := CreateProject(ctx, c, CreateInput{ProjectID: "42", WorkItemIID: 3, Body: "first", Internal: &internal})
			return threadResult{out.ID, out.Resolvable, out.Resolved, len(out.Notes)}, err
		}, want: recorded{method: http.MethodPost, path: "/api/v4/projects/42/-/work_items/3/discussions", body: `{"body":"first","internal":false}`}},
		{name: "project create with every field", call: func(ctx context.Context, c *gitlabclient.Client) (threadResult, error) {
			internal := true
			out, err := CreateProject(ctx, c, CreateInput{ProjectID: "42", WorkItemIID: 3, Body: "first", Internal: &internal, CreatedAt: "2026-01-15T10:00:00Z"})
			return threadResult{out.ID, out.Resolvable, out.Resolved, len(out.Notes)}, err
		}, want: recorded{method: http.MethodPost, path: "/api/v4/projects/42/-/work_items/3/discussions", body: `{"body":"first","internal":true,"created_at":"2026-01-15T10:00:00Z"}`}},
		{name: "namespace create", call: func(ctx context.Context, c *gitlabclient.Client) (threadResult, error) {
			out, err := CreateNamespace(ctx, c, NamespaceCreateInput{NamespaceID: "a/b", WorkItemIID: 3, Body: "first", CreatedAt: "2026-01-15T10:00:00Z"})
			return threadResult{out.ID, out.Resolvable, out.Resolved, len(out.Notes)}, err
		}, want: recorded{method: http.MethodPost, path: "/api/v4/namespaces/a%2Fb/-/work_items/3/discussions", body: `{"body":"first","created_at":"2026-01-15T10:00:00Z"}`}},
		{name: "namespace create with every field", call: func(ctx context.Context, c *gitlabclient.Client) (threadResult, error) {
			internal := true
			out, err := CreateNamespace(ctx, c, NamespaceCreateInput{NamespaceID: "a/b", WorkItemIID: 3, Body: "first", Internal: &internal, CreatedAt: "2026-01-15T10:00:00Z"})
			return threadResult{out.ID, out.Resolvable, out.Resolved, len(out.Notes)}, err
		}, want: recorded{method: http.MethodPost, path: "/api/v4/namespaces/a%2Fb/-/work_items/3/discussions", body: `{"body":"first","internal":true,"created_at":"2026-01-15T10:00:00Z"}`}},
		{name: "project resolve", call: func(ctx context.Context, c *gitlabclient.Client) (threadResult, error) {
			out, err := ResolveProject(ctx, c, ResolveInput{ProjectID: "42", WorkItemIID: 3, DiscussionID: threadID, Resolved: true})
			return threadResult{out.ID, out.Resolvable, out.Resolved, len(out.Notes)}, err
		}, want: recorded{method: http.MethodPut, path: "/api/v4/projects/42/-/work_items/3/discussions/" + threadID, body: `{"resolved":true}`}},
		{name: "namespace reopen", call: func(ctx context.Context, c *gitlabclient.Client) (threadResult, error) {
			out, err := ResolveNamespace(ctx, c, NamespaceResolveInput{NamespaceID: "9", WorkItemIID: 3, DiscussionID: threadID})
			return threadResult{out.ID, out.Resolvable, out.Resolved, len(out.Notes)}, err
		}, want: recorded{method: http.MethodPut, path: "/api/v4/namespaces/9/-/work_items/3/discussions/" + threadID, body: `{"resolved":false}`}},
		{name: "group resolve", call: func(ctx context.Context, c *gitlabclient.Client) (threadResult, error) {
			out, err := ResolveGroup(ctx, c, GroupResolveInput{GroupID: "my/group", WorkItemIID: 2, DiscussionID: threadID, Resolved: true})
			return threadResult{out.ID, out.Resolvable, out.Resolved, len(out.Notes)}, err
		}, want: recorded{method: http.MethodPut, path: "/api/v4/groups/my%2Fgroup/-/work_items/2/discussions/" + threadID, body: `{"resolved":true}`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			out, err := tt.call(t.Context(), recordingClient(t, http.StatusOK, threadBody, "", &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			sent := got.Load().(recorded)
			if sent.method != tt.want.method || sent.path != tt.want.path || strings.TrimSpace(sent.body) != tt.want.body {
				t.Errorf("request = %+v, want %+v", sent, tt.want)
			}
			if out != (threadResult{id: threadID, resolvable: true, resolved: true, notes: 1}) {
				t.Errorf("thread = %+v, want %s resolvable and resolved with its one note", out, threadID)
			}
		})
	}
}

// TestThreads_Lists_SendTheFiltersAndPublishTheCursor holds both thread
// lists to their route and query and to the next link GitLab writes.
func TestThreads_Lists_SendTheFiltersAndPublishTheCursor(t *testing.T) {
	next := "http://gitlab.example.com/api/v4/projects/42/-/work_items/3/discussions?cursor=eyJpZCI6MjF9&per_page=1"
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) (int, string, error)
		want recorded
	}{
		{name: "project", call: func(ctx context.Context, c *gitlabclient.Client) (int, string, error) {
			out, err := ListProject(ctx, c, ListInput{ProjectID: "42", WorkItemIID: 3, ActivityFilter: "only_comments", Sort: "desc", PerPage: 1})
			return len(out.Discussions), out.Pagination.NextPageToken, err
		}, want: recorded{path: "/api/v4/projects/42/-/work_items/3/discussions", query: "activity_filter=only_comments&per_page=1&sort=desc"}},
		{name: "project next page", call: func(ctx context.Context, c *gitlabclient.Client) (int, string, error) {
			previous := "http://gitlab.example.com/api/v4/projects/42/-/work_items/3/discussions?cursor=eyJpZCI6MjB9&per_page=1"
			out, err := ListProject(ctx, c, ListInput{ProjectID: "42", WorkItemIID: 3, PageToken: previous})
			return len(out.Discussions), out.Pagination.NextPageToken, err
		}, want: recorded{path: "/api/v4/projects/42/-/work_items/3/discussions", query: "cursor=eyJpZCI6MjB9&per_page=1"}},
		{name: "namespace with every filter", call: func(ctx context.Context, c *gitlabclient.Client) (int, string, error) {
			out, err := ListNamespace(ctx, c, NamespaceListInput{NamespaceID: "g/p", WorkItemIID: 3, ActivityFilter: "only_activity", Sort: "asc", PerPage: 5})
			return len(out.Discussions), out.Pagination.NextPageToken, err
		}, want: recorded{path: "/api/v4/namespaces/g%2Fp/-/work_items/3/discussions", query: "activity_filter=only_activity&per_page=5&sort=asc"}},
		{name: "namespace", call: func(ctx context.Context, c *gitlabclient.Client) (int, string, error) {
			out, err := ListNamespace(ctx, c, NamespaceListInput{NamespaceID: "g/p", WorkItemIID: 3, PageToken: "abc"})
			return len(out.Discussions), out.Pagination.NextPageToken, err
		}, want: recorded{path: "/api/v4/namespaces/g%2Fp/-/work_items/3/discussions", query: "cursor=abc"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			count, token, err := tt.call(t.Context(), recordingClient(t, http.StatusOK, "["+threadBody+"]", next, &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if sent := got.Load().(recorded); sent.method != http.MethodGet || sent.path != tt.want.path || sent.query != tt.want.query {
				t.Errorf("request = %+v, want GET %s?%s", sent, tt.want.path, tt.want.query)
			}
			if count != 1 || token != next {
				t.Errorf("page = %d threads, next_page_token %q; want 1 and %q", count, token, next)
			}
		})
	}
}

// TestThreads_Inputs_AreRefusedBeforeAnyRequest holds each thread handler to
// refusing a call that names no scope, work item, discussion or body, an
// invalid created_at and a per_page out of range, before anything is sent.
func TestThreads_Inputs_AreRefusedBeforeAnyRequest(t *testing.T) {
	var requests atomic.Int64
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusOK, threadBody)
	}))
	tests := []struct {
		name string
		call func(context.Context) error
		want string
	}{
		{name: "list without project", want: "project_id", call: func(ctx context.Context) error {
			_, err := ListProject(ctx, client, ListInput{WorkItemIID: 1})
			return err
		}},
		{name: "list with per_page -1", want: "per_page", call: func(ctx context.Context) error {
			_, err := ListProject(ctx, client, ListInput{ProjectID: "1", WorkItemIID: 1, PerPage: -1})
			return err
		}},
		{name: "namespace list without iid", want: "work_item_iid", call: func(ctx context.Context) error {
			_, err := ListNamespace(ctx, client, NamespaceListInput{NamespaceID: "1"})
			return err
		}},
		{name: "namespace list with per_page 101", want: "per_page", call: func(ctx context.Context) error {
			_, err := ListNamespace(ctx, client, NamespaceListInput{NamespaceID: "1", WorkItemIID: 1, PerPage: 101})
			return err
		}},
		{name: "get without discussion", want: "discussion_id", call: func(ctx context.Context) error {
			_, err := GetProject(ctx, client, GetInput{ProjectID: "1", WorkItemIID: 1})
			return err
		}},
		{name: "get without project", want: "project_id", call: func(ctx context.Context) error {
			_, err := GetProject(ctx, client, GetInput{WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "namespace get without discussion", want: "discussion_id", call: func(ctx context.Context) error {
			_, err := GetNamespace(ctx, client, NamespaceGetInput{NamespaceID: "1", WorkItemIID: 1})
			return err
		}},
		{name: "namespace get without namespace", want: "namespace_id", call: func(ctx context.Context) error {
			_, err := GetNamespace(ctx, client, NamespaceGetInput{WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "create without body", want: "body", call: func(ctx context.Context) error {
			_, err := CreateProject(ctx, client, CreateInput{ProjectID: "1", WorkItemIID: 1})
			return err
		}},
		{name: "create without project", want: "project_id", call: func(ctx context.Context) error {
			_, err := CreateProject(ctx, client, CreateInput{WorkItemIID: 1, Body: "x"})
			return err
		}},
		{name: "create with a bad created_at", want: "created_at", call: func(ctx context.Context) error {
			_, err := CreateNamespace(ctx, client, NamespaceCreateInput{NamespaceID: "1", WorkItemIID: 1, Body: "x", CreatedAt: "soon"})
			return err
		}},
		{name: "create with an unconfirmed quick action", want: "confirm=true", call: func(ctx context.Context) error {
			_, err := CreateProject(ctx, client, CreateInput{ProjectID: "1", WorkItemIID: 1, Body: "/unassign @root"})
			return err
		}},
		{name: "namespace create without namespace", want: "namespace_id", call: func(ctx context.Context) error {
			_, err := CreateNamespace(ctx, client, NamespaceCreateInput{WorkItemIID: 1, Body: "x"})
			return err
		}},
		{name: "resolve without discussion", want: "discussion_id", call: func(ctx context.Context) error {
			_, err := ResolveProject(ctx, client, ResolveInput{ProjectID: "1", WorkItemIID: 1})
			return err
		}},
		{name: "resolve without project", want: "project_id", call: func(ctx context.Context) error {
			_, err := ResolveProject(ctx, client, ResolveInput{WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "namespace resolve without discussion", want: "discussion_id", call: func(ctx context.Context) error {
			_, err := ResolveNamespace(ctx, client, NamespaceResolveInput{NamespaceID: "1", WorkItemIID: 1})
			return err
		}},
		{name: "namespace resolve without namespace", want: "namespace_id", call: func(ctx context.Context) error {
			_, err := ResolveNamespace(ctx, client, NamespaceResolveInput{WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "group resolve without group", want: "group_id", call: func(ctx context.Context) error {
			_, err := ResolveGroup(ctx, client, GroupResolveInput{WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "group resolve without discussion", want: "discussion_id", call: func(ctx context.Context) error {
			_, err := ResolveGroup(ctx, client, GroupResolveInput{GroupID: "1", WorkItemIID: 1})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(t.Context())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("sent %d requests for calls refused before any, want none", got)
	}
}

// TestThreads_Refusals_CarryTheirHints holds a 404 to the hint naming the
// flag, a 403 on a resolve to the role it takes and on a create to the
// note rule, and any other refusal of a resolve to GitLab's own message.
func TestThreads_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		name   string
		status int
		call   func(context.Context, *gitlabclient.Client) error
		want   string
	}{
		{name: "list 404", status: http.StatusNotFound, want: "work_item_rest_api", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListProject(ctx, c, ListInput{ProjectID: "1", WorkItemIID: 1})
			return err
		}},
		{name: "namespace list 404", status: http.StatusNotFound, want: "namespace_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListNamespace(ctx, c, NamespaceListInput{NamespaceID: "1", WorkItemIID: 1})
			return err
		}},
		{name: "get 404", status: http.StatusNotFound, want: actionDiscussionList, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetProject(ctx, c, GetInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "namespace get 404", status: http.StatusNotFound, want: actionNamespaceDiscussionList, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetNamespace(ctx, c, NamespaceGetInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "create 403", status: http.StatusForbidden, want: "quick actions", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateProject(ctx, c, CreateInput{ProjectID: "1", WorkItemIID: 1, Body: "x"})
			return err
		}},
		{name: "namespace create 404", status: http.StatusNotFound, want: "work_item_rest_api", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateNamespace(ctx, c, NamespaceCreateInput{NamespaceID: "1", WorkItemIID: 1, Body: "x"})
			return err
		}},
		{name: "resolve 403", status: http.StatusForbidden, want: "resolvable", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ResolveProject(ctx, c, ResolveInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, Resolved: true})
			return err
		}},
		{name: "namespace resolve 404", status: http.StatusNotFound, want: actionNamespaceDiscussionList, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ResolveNamespace(ctx, c, NamespaceResolveInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "group resolve 404", status: http.StatusNotFound, want: "group.epic_discussion_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ResolveGroup(ctx, c, GroupResolveInput{GroupID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "group resolve 422", status: http.StatusUnprocessableEntity, want: "Unprocessable", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ResolveGroup(ctx, c, GroupResolveInput{GroupID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			err := tt.call(t.Context(), recordingClient(t, tt.status, `{"message":"`+http.StatusText(tt.status)+`"}`, "", &got))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one containing %q", err, tt.want)
			}
		})
	}
}

// TestThreads_Requests_CarryTheCallersContext holds every thread handler to
// sending its request with the caller's context.
func TestThreads_Requests_CarryTheCallersContext(t *testing.T) {
	calls := map[string]func(context.Context, *gitlabclient.Client) error{
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListProject(ctx, c, ListInput{ProjectID: "1", WorkItemIID: 1})
			return err
		},
		"namespace list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListNamespace(ctx, c, NamespaceListInput{NamespaceID: "1", WorkItemIID: 1})
			return err
		},
		"get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetProject(ctx, c, GetInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		},
		"namespace get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetNamespace(ctx, c, NamespaceGetInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		},
		"create": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateProject(ctx, c, CreateInput{ProjectID: "1", WorkItemIID: 1, Body: "x"})
			return err
		},
		"namespace create": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateNamespace(ctx, c, NamespaceCreateInput{NamespaceID: "1", WorkItemIID: 1, Body: "x"})
			return err
		},
		"resolve": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ResolveProject(ctx, c, ResolveInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		},
		"namespace resolve": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ResolveNamespace(ctx, c, NamespaceResolveInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		},
		"group resolve": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ResolveGroup(ctx, c, GroupResolveInput{GroupID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, threadBody)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestThreadsAndNotes_RequestThatCannotBeBuilt_ReturnsTheError holds each
// kind of request, the two lists, one answered with a thread, one answered
// with a note and the delete, to the failure that refuses it before it is
// sent.
func TestThreadsAndNotes_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	const threadsPath = "/api/v4/projects/1/-/work_items/3/discussions"
	const notesPath = threadsPath + "/" + threadID + "/notes"
	tests := []struct {
		name         string
		method, path string
		call         func(context.Context, *gitlabclient.Client) error
	}{
		{name: "thread list", method: http.MethodGet, path: threadsPath, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListProject(ctx, c, ListInput{ProjectID: "1", WorkItemIID: 3})
			return err
		}},
		{name: "thread create", method: http.MethodPost, path: threadsPath, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateProject(ctx, c, CreateInput{ProjectID: "1", WorkItemIID: 3, Body: "x"})
			return err
		}},
		{name: "note list", method: http.MethodGet, path: notesPath, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteListProject(ctx, c, NoteListInput{ProjectID: "1", WorkItemIID: 3, DiscussionID: threadID})
			return err
		}},
		{name: "note get", method: http.MethodGet, path: notesPath + "/21", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteGetProject(ctx, c, NoteGetInput{ProjectID: "1", WorkItemIID: 3, DiscussionID: threadID, NoteID: 21})
			return err
		}},
		{name: "note delete", method: http.MethodDelete, path: notesPath + "/21", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return NoteDeleteProject(ctx, c, NoteDeleteInput{ProjectID: "1", WorkItemIID: 3, DiscussionID: threadID, NoteID: 21})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			refused.AssertOnly(t, tt.call(t.Context(), client), tt.method, tt.path)
		})
	}
}

// TestThreadsAndNotes_UndecodableCapture_IsReported holds a page of threads,
// a thread, a page of a thread's notes and a note to reporting a note the
// captured body cannot hold, a string where `imported` is a bool, which
// client-go's Note does not model.
func TestThreadsAndNotes_UndecodableCapture_IsReported(t *testing.T) {
	const (
		note   = `{"id":21,"body":"first","imported":"yes"}`
		thread = `{"id":"` + threadID + `","notes":[` + note + `]}`
	)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := note
		switch {
		case strings.HasSuffix(r.URL.Path, "/discussions"):
			body = "[" + thread + "]"
		case strings.HasSuffix(r.URL.Path, "/discussions/"+threadID):
			body = thread
		case strings.HasSuffix(r.URL.Path, "/notes"):
			body = "[" + note + "]"
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "thread list", Call: func() error {
			_, err := ListProject(t.Context(), client, ListInput{ProjectID: "1", WorkItemIID: 3})
			return err
		}},
		{Name: "thread get", Call: func() error {
			_, err := GetProject(t.Context(), client, GetInput{ProjectID: "1", WorkItemIID: 3, DiscussionID: threadID})
			return err
		}},
		{Name: "note list", Call: func() error {
			_, err := NoteListProject(t.Context(), client, NoteListInput{ProjectID: "1", WorkItemIID: 3, DiscussionID: threadID})
			return err
		}},
		{Name: "note get", Call: func() error {
			_, err := NoteGetProject(t.Context(), client, NoteGetInput{ProjectID: "1", WorkItemIID: 3, DiscussionID: threadID, NoteID: 21})
			return err
		}},
	})
}

// TestWrites_CommandsOnlyBody_PublishTheCommandsAndNoNote verifies that a
// thread create, a reply and an edit, at project and at namespace scope,
// that GitLab answers with its commands-only 202, a body of quick actions
// alone that it ran and kept as no note, publish what the commands did
// rather than a thread or note with no ID, that each edit names note 21 as
// the note GitLab deleted, and that a 202 whose body is not GitLab's entity
// is an error under the write's operation rather than a zero note.
func TestWrites_CommandsOnlyBody_PublishTheCommandsAndNoNote(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.NoteCommandsOnlyHandler())
	reply := ReplyFields{DiscussionID: threadID, Body: "/label ~bug"}
	edit := NoteUpdateFields{DiscussionID: threadID, NoteID: 21, Body: "/label ~bug"}
	writes := []struct {
		name    string
		write   func() (any, string, error)
		deleted int64
	}{
		{name: "create", write: func() (any, string, error) {
			out, err := CreateProject(t.Context(), client, CreateInput{ProjectID: "1", WorkItemIID: 1, Body: "/label ~bug"})
			return out, FormatMarkdown(out), err
		}},
		{name: "namespace create", write: func() (any, string, error) {
			out, err := CreateNamespace(t.Context(), client, NamespaceCreateInput{NamespaceID: "1", WorkItemIID: 1, Body: "/label ~bug"})
			return out, FormatNamespaceMarkdown(out), err
		}},
		{name: "reply", write: func() (any, string, error) {
			out, err := NoteCreateProject(t.Context(), client, NoteCreateInput{ProjectID: "1", WorkItemIID: 1, ReplyFields: reply})
			return out, FormatNoteMarkdown(out), err
		}},
		{name: "namespace reply", write: func() (any, string, error) {
			out, err := NoteCreateNamespace(t.Context(), client, NamespaceNoteCreateInput{NamespaceID: "1", WorkItemIID: 1, ReplyFields: reply})
			return out, FormatNamespaceNoteMarkdown(out), err
		}},
		{name: "update", deleted: 21, write: func() (any, string, error) {
			out, err := NoteUpdateProject(t.Context(), client, NoteUpdateInput{ProjectID: "1", WorkItemIID: 1, NoteUpdateFields: edit})
			return out, FormatNoteMarkdown(out), err
		}},
		{name: "namespace update", deleted: 21, write: func() (any, string, error) {
			out, err := NoteUpdateNamespace(t.Context(), client, NamespaceNoteUpdateInput{NamespaceID: "1", WorkItemIID: 1, NoteUpdateFields: edit})
			return out, FormatNamespaceNoteMarkdown(out), err
		}},
	}
	for _, tc := range writes {
		t.Run(tc.name, func(t *testing.T) {
			out, md, err := tc.write()
			if err != nil {
				t.Fatalf("%s() error = %v", tc.name, err)
			}
			testutil.AssertNoteCommandsOnly(t, out, md, tc.deleted)
		})
	}

	// A 202 that is not GitLab's entity: `{}`, which client-go decodes as a
	// zero thread or note and the capture reader refuses, and the bodies
	// client-go cannot decode at all, which fail the call before any reader
	// runs. Either is said once, under the write's operation.
	bodies := map[string]string{"an empty object": `{}`}
	maps.Copy(bodies, testutil.UnreadableCommandsOnlyBodies)
	for bodyName, body := range bodies {
		malformed := testutil.NewTestClient(t, testutil.NoteAcceptedHandler(body))
		refusals := []struct {
			name    string
			op      string
			deleted int64
			write   func() error
		}{
			{name: "create", op: "work_item_discussion_create", write: func() error {
				_, err := CreateProject(t.Context(), malformed, CreateInput{ProjectID: "1", WorkItemIID: 1, Body: "/label ~bug"})
				return err
			}},
			{name: "namespace create", op: "namespace_work_item_discussion_create", write: func() error {
				_, err := CreateNamespace(t.Context(), malformed, NamespaceCreateInput{NamespaceID: "1", WorkItemIID: 1, Body: "/label ~bug"})
				return err
			}},
			{name: "reply", op: "work_item_discussion_note_create", write: func() error {
				_, err := NoteCreateProject(t.Context(), malformed, NoteCreateInput{ProjectID: "1", WorkItemIID: 1, ReplyFields: reply})
				return err
			}},
			{name: "namespace reply", op: "namespace_work_item_discussion_note_create", write: func() error {
				_, err := NoteCreateNamespace(t.Context(), malformed, NamespaceNoteCreateInput{NamespaceID: "1", WorkItemIID: 1, ReplyFields: reply})
				return err
			}},
			{name: "update", op: "work_item_discussion_note_update", deleted: 21, write: func() error {
				_, err := NoteUpdateProject(t.Context(), malformed, NoteUpdateInput{ProjectID: "1", WorkItemIID: 1, NoteUpdateFields: edit})
				return err
			}},
			{name: "namespace update", op: "namespace_work_item_discussion_note_update", deleted: 21, write: func() error {
				_, err := NoteUpdateNamespace(t.Context(), malformed, NamespaceNoteUpdateInput{NamespaceID: "1", WorkItemIID: 1, NoteUpdateFields: edit})
				return err
			}},
		}
		for _, tc := range refusals {
			t.Run("202 with "+bodyName+" "+tc.name, func(t *testing.T) {
				err := tc.write()
				testutil.AssertCommandsOnlyUnreadable(t, err, tc.deleted)
				if err != nil && !strings.HasPrefix(err.Error(), tc.op+": ") {
					t.Errorf("%s() error = %v, want it under %s", tc.name, err, tc.op)
				}
			})
		}
	}
}

// TestReadsAndResolves_AcceptedAnswer_ReadTheThreadOrNote verifies that the
// requests that run no quick action, a thread or thread note read and a
// thread or thread note resolve, read their answer as the object even under
// a 202: only a write whose body held quick actions alone is answered with
// GitLab's commands-only entity, so a read or a resolve is never published
// as quick actions that kept no note.
func TestReadsAndResolves_AcceptedAnswer_ReadTheThreadOrNote(t *testing.T) {
	resolved := true
	cases := []struct {
		name string
		body string
		read func(*gitlabclient.Client) (any, error)
	}{
		{name: "thread get", body: threadBody, read: func(c *gitlabclient.Client) (any, error) {
			return GetProject(t.Context(), c, GetInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID})
		}},
		{name: "namespace thread get", body: threadBody, read: func(c *gitlabclient.Client) (any, error) {
			return GetNamespace(t.Context(), c, NamespaceGetInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID})
		}},
		{name: "thread resolve", body: threadBody, read: func(c *gitlabclient.Client) (any, error) {
			return ResolveProject(t.Context(), c, ResolveInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, Resolved: true})
		}},
		{name: "namespace thread resolve", body: threadBody, read: func(c *gitlabclient.Client) (any, error) {
			return ResolveNamespace(t.Context(), c, NamespaceResolveInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID, Resolved: true})
		}},
		{name: "group thread resolve", body: threadBody, read: func(c *gitlabclient.Client) (any, error) {
			return ResolveGroup(t.Context(), c, GroupResolveInput{GroupID: "1", WorkItemIID: 1, DiscussionID: threadID, Resolved: true})
		}},
		{name: "note get", body: noteBody, read: func(c *gitlabclient.Client) (any, error) {
			return NoteGetProject(t.Context(), c, NoteGetInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 21})
		}},
		{name: "namespace note get", body: noteBody, read: func(c *gitlabclient.Client) (any, error) {
			return NoteGetNamespace(t.Context(), c, NamespaceNoteGetInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 21})
		}},
		{name: "note resolve", body: noteBody, read: func(c *gitlabclient.Client) (any, error) {
			return NoteUpdateProject(t.Context(), c, NoteUpdateInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 21, Resolved: &resolved})
		}},
		{name: "namespace note resolve", body: noteBody, read: func(c *gitlabclient.Client) (any, error) {
			return NoteUpdateNamespace(t.Context(), c, NamespaceNoteUpdateInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 21, Resolved: &resolved})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusAccepted, tc.body)
			}))
			out, err := tc.read(client)
			if err != nil {
				t.Fatalf("%s() error = %v", tc.name, err)
			}
			published, err := json.Marshal(out)
			if err != nil {
				t.Fatalf("json.Marshal(output) error = %v", err)
			}
			if !strings.Contains(string(published), `"id":21`) || strings.Contains(string(published), "quick_actions_status") {
				t.Errorf("%s() published %s, want the note 21 and no quick actions status", tc.name, published)
			}
		})
	}
}
