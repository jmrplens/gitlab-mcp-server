// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// work_item_notes_test.go covers the ten work item note handlers: the route,
// method, query and body each sends for a project and for a namespace, the
// note and the page they publish, the cursor a page names its successor by,
// the refusals before any request, the hints GitLab's refusals carry, and
// the context each request carries.
package workitemnotes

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

// noteBody is one API::Entities::Note as the work item routes render it.
const noteBody = `{"id":11,"body":"hello","author":{"id":1,"username":"root"},"created_at":"2026-12-01T10:00:00Z",` +
	`"updated_at":"2026-12-01T10:00:00Z","system":false,"internal":false,"noteable_id":5,"noteable_type":"Issue",` +
	`"noteable_iid":3,"resolvable":false,"confidential":false,"imported":false}`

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

// TestNotes_Requests_SendTheRouteAndPublishTheNote holds every handler but
// the lists to its route, method and body, and to the note it answers.
func TestNotes_Requests_SendTheRouteAndPublishTheNote(t *testing.T) {
	internal := true
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) (int64, error)
		want recorded
	}{
		{name: "project get", call: func(ctx context.Context, c *gitlabclient.Client) (int64, error) {
			out, err := GetProject(ctx, c, GetInput{ProjectID: "group/project", WorkItemIID: 3, NoteID: 11})
			return out.ID, err
		}, want: recorded{method: http.MethodGet, path: "/api/v4/projects/group%2Fproject/-/work_items/3/notes/11"}},
		{name: "namespace get", call: func(ctx context.Context, c *gitlabclient.Client) (int64, error) {
			out, err := GetNamespace(ctx, c, NamespaceGetInput{NamespaceID: "9", WorkItemIID: 3, NoteID: 11})
			return out.ID, err
		}, want: recorded{method: http.MethodGet, path: "/api/v4/namespaces/9/-/work_items/3/notes/11"}},
		{name: "project create", call: func(ctx context.Context, c *gitlabclient.Client) (int64, error) {
			out, err := CreateProject(ctx, c, CreateInput{ProjectID: "42", WorkItemIID: 3, Body: "hello", Internal: &internal, CreatedAt: "2026-01-15T10:00:00Z"})
			return out.ID, err
		}, want: recorded{method: http.MethodPost, path: "/api/v4/projects/42/-/work_items/3/notes", body: `{"body":"hello","internal":true,"created_at":"2026-01-15T10:00:00Z"}`}},
		{name: "namespace create", call: func(ctx context.Context, c *gitlabclient.Client) (int64, error) {
			out, err := CreateNamespace(ctx, c, NamespaceCreateInput{NamespaceID: "my/group", WorkItemIID: 2, Body: "hello"})
			return out.ID, err
		}, want: recorded{method: http.MethodPost, path: "/api/v4/namespaces/my%2Fgroup/-/work_items/2/notes", body: `{"body":"hello"}`}},
		{name: "namespace create with every field", call: func(ctx context.Context, c *gitlabclient.Client) (int64, error) {
			out, err := CreateNamespace(ctx, c, NamespaceCreateInput{NamespaceID: "my/group", WorkItemIID: 2, Body: "hello", Internal: &internal, CreatedAt: "2026-01-15T10:00:00Z"})
			return out.ID, err
		}, want: recorded{method: http.MethodPost, path: "/api/v4/namespaces/my%2Fgroup/-/work_items/2/notes", body: `{"body":"hello","internal":true,"created_at":"2026-01-15T10:00:00Z"}`}},
		{name: "project update", call: func(ctx context.Context, c *gitlabclient.Client) (int64, error) {
			out, err := UpdateProject(ctx, c, UpdateInput{ProjectID: "42", WorkItemIID: 3, NoteID: 11, Body: "edited"})
			return out.ID, err
		}, want: recorded{method: http.MethodPut, path: "/api/v4/projects/42/-/work_items/3/notes/11", body: `{"body":"edited"}`}},
		{name: "namespace update", call: func(ctx context.Context, c *gitlabclient.Client) (int64, error) {
			out, err := UpdateNamespace(ctx, c, NamespaceUpdateInput{NamespaceID: "9", WorkItemIID: 3, NoteID: 11, Body: "edited"})
			return out.ID, err
		}, want: recorded{method: http.MethodPut, path: "/api/v4/namespaces/9/-/work_items/3/notes/11", body: `{"body":"edited"}`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			id, err := tt.call(t.Context(), recordingClient(t, http.StatusOK, noteBody, "", &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			sent := got.Load().(recorded)
			if sent.method != tt.want.method || sent.path != tt.want.path || strings.TrimSpace(sent.body) != tt.want.body {
				t.Errorf("request = %+v, want %+v", sent, tt.want)
			}
			if id != 11 {
				t.Errorf("note ID = %d, want 11", id)
			}
		})
	}
}

// TestNotes_Deletes_SendTheRoute holds both deletes to their route.
func TestNotes_Deletes_SendTheRoute(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
		want string
	}{
		{name: "project", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteProject(ctx, c, DeleteInput{ProjectID: "42", WorkItemIID: 3, NoteID: 11})
		}, want: "/api/v4/projects/42/-/work_items/3/notes/11"},
		{name: "namespace", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteNamespace(ctx, c, NamespaceDeleteInput{NamespaceID: "a/b", WorkItemIID: 3, NoteID: 11})
		}, want: "/api/v4/namespaces/a%2Fb/-/work_items/3/notes/11"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			if err := tt.call(t.Context(), recordingClient(t, http.StatusNoContent, "", "", &got)); err != nil {
				t.Fatalf("error: %v", err)
			}
			if sent := got.Load().(recorded); sent.method != http.MethodDelete || sent.path != tt.want {
				t.Errorf("request = %+v, want DELETE %s", sent, tt.want)
			}
		})
	}
}

// TestNotes_Lists_SendTheFiltersAndPublishTheCursor holds both lists to their
// route and query, and to the next link GitLab writes, published as the
// next_page_token.
func TestNotes_Lists_SendTheFiltersAndPublishTheCursor(t *testing.T) {
	next := "http://gitlab.example.com/api/v4/projects/42/-/work_items/3/notes?cursor=eyJpZCI6MTF9&per_page=1"
	filters := ListFilters{ActivityFilter: "only_comments", OrderBy: "updated_at", Sort: "desc"}
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) (int, string, error)
		want recorded
	}{
		{name: "project", call: func(ctx context.Context, c *gitlabclient.Client) (int, string, error) {
			out, err := ListProject(ctx, c, ListInput{ProjectID: "42", WorkItemIID: 3, ListFilters: filters, PerPage: 1})
			return len(out.Notes), out.Pagination.NextPageToken, err
		}, want: recorded{path: "/api/v4/projects/42/-/work_items/3/notes", query: "activity_filter=only_comments&order_by=updated_at&per_page=1&sort=desc"}},
		{name: "namespace", call: func(ctx context.Context, c *gitlabclient.Client) (int, string, error) {
			out, err := ListNamespace(ctx, c, NamespaceListInput{NamespaceID: "g/p", WorkItemIID: 3, ListFilters: filters, PerPage: 1})
			return len(out.Notes), out.Pagination.NextPageToken, err
		}, want: recorded{path: "/api/v4/namespaces/g%2Fp/-/work_items/3/notes", query: "activity_filter=only_comments&order_by=updated_at&per_page=1&sort=desc"}},
		{name: "namespace with a bare cursor", call: func(ctx context.Context, c *gitlabclient.Client) (int, string, error) {
			out, err := ListNamespace(ctx, c, NamespaceListInput{NamespaceID: "g/p", WorkItemIID: 3, PageToken: "abc"})
			return len(out.Notes), out.Pagination.NextPageToken, err
		}, want: recorded{path: "/api/v4/namespaces/g%2Fp/-/work_items/3/notes", query: "cursor=abc"}},
		{name: "project following a next link", call: func(ctx context.Context, c *gitlabclient.Client) (int, string, error) {
			out, err := ListProject(ctx, c, ListInput{ProjectID: "42", WorkItemIID: 3, ListFilters: filters, PageToken: next})
			return len(out.Notes), out.Pagination.NextPageToken, err
		}, want: recorded{path: "/api/v4/projects/42/-/work_items/3/notes", query: "cursor=eyJpZCI6MTF9&per_page=1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			link := next
			if strings.Contains(tt.name, "following") {
				link = ""
			}
			count, token, err := tt.call(t.Context(), recordingClient(t, http.StatusOK, "["+noteBody+"]", link, &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if sent := got.Load().(recorded); sent.method != http.MethodGet || sent.path != tt.want.path || sent.query != tt.want.query {
				t.Errorf("request = %+v, want GET %s?%s", sent, tt.want.path, tt.want.query)
			}
			if count != 1 || token != link {
				t.Errorf("page = %d notes, next_page_token %q; want 1 and %q", count, token, link)
			}
		})
	}
}

// TestNotes_Inputs_AreRefusedBeforeAnyRequest holds each handler to refusing
// a call that names no scope, work item, note or body, an invalid
// created_at, an edit without both note and body, and a per_page out of
// range, all before anything is sent.
func TestNotes_Inputs_AreRefusedBeforeAnyRequest(t *testing.T) {
	var requests atomic.Int64
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusOK, noteBody)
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
		{name: "list with per_page 101", want: "per_page", call: func(ctx context.Context) error {
			_, err := ListNamespace(ctx, client, NamespaceListInput{NamespaceID: "1", WorkItemIID: 1, PerPage: 101})
			return err
		}},
		{name: "namespace list without iid", want: "work_item_iid", call: func(ctx context.Context) error {
			_, err := ListNamespace(ctx, client, NamespaceListInput{NamespaceID: "1"})
			return err
		}},
		{name: "project list with per_page 101", want: "per_page", call: func(ctx context.Context) error {
			_, err := ListProject(ctx, client, ListInput{ProjectID: "1", WorkItemIID: 1, PerPage: 101})
			return err
		}},
		{name: "get without note", want: "note_id", call: func(ctx context.Context) error {
			_, err := GetProject(ctx, client, GetInput{ProjectID: "1", WorkItemIID: 1})
			return err
		}},
		{name: "get without project", want: "project_id", call: func(ctx context.Context) error {
			_, err := GetProject(ctx, client, GetInput{WorkItemIID: 1, NoteID: 1})
			return err
		}},
		{name: "create with an unconfirmed quick action", want: "confirm=true", call: func(ctx context.Context) error {
			_, err := CreateProject(ctx, client, CreateInput{ProjectID: "1", WorkItemIID: 1, Body: "/unassign @root"})
			return err
		}},
		{name: "update with an unconfirmed quick action", want: "confirm=true", call: func(ctx context.Context) error {
			_, err := UpdateNamespace(ctx, client, NamespaceUpdateInput{NamespaceID: "1", WorkItemIID: 1, NoteID: 1, Body: "/unassign @root"})
			return err
		}},
		{name: "namespace get without namespace", want: "namespace_id", call: func(ctx context.Context) error {
			_, err := GetNamespace(ctx, client, NamespaceGetInput{WorkItemIID: 1, NoteID: 1})
			return err
		}},
		{name: "namespace get without note", want: "note_id", call: func(ctx context.Context) error {
			_, err := GetNamespace(ctx, client, NamespaceGetInput{NamespaceID: "1", WorkItemIID: 1})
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
			_, err := CreateNamespace(ctx, client, NamespaceCreateInput{NamespaceID: "1", WorkItemIID: 1, Body: "x", CreatedAt: "yesterday"})
			return err
		}},
		{name: "namespace create without namespace", want: "namespace_id", call: func(ctx context.Context) error {
			_, err := CreateNamespace(ctx, client, NamespaceCreateInput{WorkItemIID: 1, Body: "x"})
			return err
		}},
		{name: "update without body", want: "body", call: func(ctx context.Context) error {
			_, err := UpdateProject(ctx, client, UpdateInput{ProjectID: "1", WorkItemIID: 1, NoteID: 1})
			return err
		}},
		{name: "update without project", want: "project_id", call: func(ctx context.Context) error {
			_, err := UpdateProject(ctx, client, UpdateInput{WorkItemIID: 1, NoteID: 1, Body: "x"})
			return err
		}},
		{name: "namespace update without note", want: "note_id", call: func(ctx context.Context) error {
			_, err := UpdateNamespace(ctx, client, NamespaceUpdateInput{NamespaceID: "1", WorkItemIID: 1, Body: "x"})
			return err
		}},
		{name: "namespace update without namespace", want: "namespace_id", call: func(ctx context.Context) error {
			_, err := UpdateNamespace(ctx, client, NamespaceUpdateInput{WorkItemIID: 1, NoteID: 1, Body: "x"})
			return err
		}},
		{name: "delete without note", want: "note_id", call: func(ctx context.Context) error {
			return DeleteProject(ctx, client, DeleteInput{ProjectID: "1", WorkItemIID: 1})
		}},
		{name: "delete without project", want: "project_id", call: func(ctx context.Context) error {
			return DeleteProject(ctx, client, DeleteInput{WorkItemIID: 1, NoteID: 1})
		}},
		{name: "namespace delete without note", want: "note_id", call: func(ctx context.Context) error {
			return DeleteNamespace(ctx, client, NamespaceDeleteInput{NamespaceID: "1", WorkItemIID: 1})
		}},
		{name: "namespace delete without namespace", want: "namespace_id", call: func(ctx context.Context) error {
			return DeleteNamespace(ctx, client, NamespaceDeleteInput{WorkItemIID: 1, NoteID: 1})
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

// TestNotes_Refusals_CarryTheirHints holds a 404 to the hint naming the
// flag, a 403 on a write to the author rule and on a create to the role, and
// any other refusal of a write to GitLab's own message.
func TestNotes_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		name   string
		status int
		// message is GitLab's message; the status text when empty.
		message string
		call    func(context.Context, *gitlabclient.Client) error
		want    string
	}{
		{name: "list 404", status: http.StatusNotFound, want: "work_item_rest_api", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListProject(ctx, c, ListInput{ProjectID: "1", WorkItemIID: 1})
			return err
		}},
		{name: "namespace list 404", status: http.StatusNotFound, want: "namespace_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListNamespace(ctx, c, NamespaceListInput{NamespaceID: "1", WorkItemIID: 1})
			return err
		}},
		{name: "get 404", status: http.StatusNotFound, want: actionNoteList, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetProject(ctx, c, GetInput{ProjectID: "1", WorkItemIID: 1, NoteID: 1})
			return err
		}},
		{name: "namespace get 404", status: http.StatusNotFound, want: actionNamespaceNoteList, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetNamespace(ctx, c, NamespaceGetInput{NamespaceID: "1", WorkItemIID: 1, NoteID: 1})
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
		{name: "update 403", status: http.StatusForbidden, want: "author", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateProject(ctx, c, UpdateInput{ProjectID: "1", WorkItemIID: 1, NoteID: 1, Body: "x"})
			return err
		}},
		{name: "namespace update 404", status: http.StatusNotFound, want: "work_item_rest_api", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNamespace(ctx, c, NamespaceUpdateInput{NamespaceID: "1", WorkItemIID: 1, NoteID: 1, Body: "x"})
			return err
		}},
		{name: "delete 412", status: http.StatusPreconditionFailed, message: "the note changed since it was read", want: "the note changed since it was read", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteProject(ctx, c, DeleteInput{ProjectID: "1", WorkItemIID: 1, NoteID: 1})
		}},
		{name: "namespace delete 403", status: http.StatusForbidden, want: "author", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteNamespace(ctx, c, NamespaceDeleteInput{NamespaceID: "1", WorkItemIID: 1, NoteID: 1})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			message := tt.message
			if message == "" {
				message = http.StatusText(tt.status)
			}
			err := tt.call(t.Context(), recordingClient(t, tt.status, `{"message":"`+message+`"}`, "", &got))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one containing %q", err, tt.want)
			}
		})
	}
}

// TestNotes_Requests_CarryTheCallersContext holds every handler to sending
// its request with the caller's context.
func TestNotes_Requests_CarryTheCallersContext(t *testing.T) {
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
			_, err := GetProject(ctx, c, GetInput{ProjectID: "1", WorkItemIID: 1, NoteID: 1})
			return err
		},
		"namespace get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetNamespace(ctx, c, NamespaceGetInput{NamespaceID: "1", WorkItemIID: 1, NoteID: 1})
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
		"update": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateProject(ctx, c, UpdateInput{ProjectID: "1", WorkItemIID: 1, NoteID: 1, Body: "x"})
			return err
		},
		"namespace update": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateNamespace(ctx, c, NamespaceUpdateInput{NamespaceID: "1", WorkItemIID: 1, NoteID: 1, Body: "x"})
			return err
		},
		"delete": func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteProject(ctx, c, DeleteInput{ProjectID: "1", WorkItemIID: 1, NoteID: 1})
		},
		"namespace delete": func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteNamespace(ctx, c, NamespaceDeleteInput{NamespaceID: "1", WorkItemIID: 1, NoteID: 1})
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, noteBody)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestNotes_RequestThatCannotBeBuilt_ReturnsTheError holds each kind of
// request, the list, one answered with a note and the delete, to the failure
// that refuses it before it is sent.
func TestNotes_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	const notesPath = "/api/v4/projects/1/-/work_items/3/notes"
	tests := []struct {
		name         string
		method, path string
		call         func(context.Context, *gitlabclient.Client) error
	}{
		{name: "list", method: http.MethodGet, path: notesPath, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListProject(ctx, c, ListInput{ProjectID: "1", WorkItemIID: 3})
			return err
		}},
		{name: "create", method: http.MethodPost, path: notesPath, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateProject(ctx, c, CreateInput{ProjectID: "1", WorkItemIID: 3, Body: "x"})
			return err
		}},
		{name: "delete", method: http.MethodDelete, path: notesPath + "/11", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteProject(ctx, c, DeleteInput{ProjectID: "1", WorkItemIID: 3, NoteID: 11})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			refused.AssertOnly(t, tt.call(t.Context(), client), tt.method, tt.path)
		})
	}
}

// TestNotes_UndecodableCapture_IsReported holds a page of notes and a single
// note to reporting one the captured body cannot hold, a string where
// `imported` is a bool, which client-go's Note does not model.
func TestNotes_UndecodableCapture_IsReported(t *testing.T) {
	const note = `{"id":11,"body":"hello","imported":"yes"}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/notes") {
			testutil.RespondJSON(w, http.StatusOK, "["+note+"]")
			return
		}
		testutil.RespondJSON(w, http.StatusOK, note)
	}))
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error {
			_, err := ListProject(t.Context(), client, ListInput{ProjectID: "1", WorkItemIID: 3})
			return err
		}},
		{Name: "get", Call: func() error {
			_, err := GetProject(t.Context(), client, GetInput{ProjectID: "1", WorkItemIID: 3, NoteID: 11})
			return err
		}},
	})
}

// TestWrites_CommandsOnlyBody_PublishTheCommandsAndNoNote verifies that a
// create and an edit, at project and at namespace scope, that GitLab answers
// with its commands-only 202, a body of quick actions alone that it ran and
// kept as no note, publish what the commands did rather than a note with ID
// 0 and a zero author, that each edit names note 7 as the note GitLab
// deleted, and that a 202 whose body is not GitLab's entity is an error
// under the write's operation rather than a zero note.
func TestWrites_CommandsOnlyBody_PublishTheCommandsAndNoNote(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.NoteCommandsOnlyHandler())
	writes := []struct {
		name    string
		write   func() (any, string, error)
		deleted int64
	}{
		{name: "create", write: func() (any, string, error) {
			out, err := CreateProject(t.Context(), client, CreateInput{ProjectID: "1", WorkItemIID: 1, Body: "/label ~bug"})
			return out, FormatNoteMarkdown(out), err
		}},
		{name: "namespace create", write: func() (any, string, error) {
			out, err := CreateNamespace(t.Context(), client, NamespaceCreateInput{NamespaceID: "1", WorkItemIID: 1, Body: "/label ~bug"})
			return out, FormatNamespaceNoteMarkdown(out), err
		}},
		{name: "update", deleted: 7, write: func() (any, string, error) {
			out, err := UpdateProject(t.Context(), client, UpdateInput{ProjectID: "1", WorkItemIID: 1, NoteID: 7, Body: "/label ~bug"})
			return out, FormatNoteMarkdown(out), err
		}},
		{name: "namespace update", deleted: 7, write: func() (any, string, error) {
			out, err := UpdateNamespace(t.Context(), client, NamespaceUpdateInput{NamespaceID: "1", WorkItemIID: 1, NoteID: 7, Body: "/label ~bug"})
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
	// zero note and the capture reader refuses, and the bodies client-go
	// cannot decode at all, which fail the call before any reader runs.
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
			{name: "create", op: "work_item_note_create", write: func() error {
				_, err := CreateProject(t.Context(), malformed, CreateInput{ProjectID: "1", WorkItemIID: 1, Body: "/label ~bug"})
				return err
			}},
			{name: "namespace create", op: "namespace_work_item_note_create", write: func() error {
				_, err := CreateNamespace(t.Context(), malformed, NamespaceCreateInput{NamespaceID: "1", WorkItemIID: 1, Body: "/label ~bug"})
				return err
			}},
			{name: "update", op: "work_item_note_update", deleted: 7, write: func() error {
				_, err := UpdateProject(t.Context(), malformed, UpdateInput{ProjectID: "1", WorkItemIID: 1, NoteID: 7, Body: "/label ~bug"})
				return err
			}},
			{name: "namespace update", op: "namespace_work_item_note_update", deleted: 7, write: func() error {
				_, err := UpdateNamespace(t.Context(), malformed, NamespaceUpdateInput{NamespaceID: "1", WorkItemIID: 1, NoteID: 7, Body: "/label ~bug"})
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

// TestGets_AcceptedAnswer_ReadTheNote verifies that a note read, at project
// and at namespace scope, reads its answer as the note even under a 202:
// only a write whose body held quick actions alone is answered with
// GitLab's commands-only entity, so a read is never published as quick
// actions that kept no note.
func TestGets_AcceptedAnswer_ReadTheNote(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusAccepted, noteBody)
	}))
	reads := []struct {
		name string
		read func() (any, error)
	}{
		{name: "get", read: func() (any, error) {
			return GetProject(t.Context(), client, GetInput{ProjectID: "1", WorkItemIID: 1, NoteID: 11})
		}},
		{name: "namespace get", read: func() (any, error) {
			return GetNamespace(t.Context(), client, NamespaceGetInput{NamespaceID: "1", WorkItemIID: 1, NoteID: 11})
		}},
	}
	for _, tc := range reads {
		t.Run(tc.name, func(t *testing.T) {
			out, err := tc.read()
			if err != nil {
				t.Fatalf("%s() error = %v", tc.name, err)
			}
			published, err := json.Marshal(out)
			if err != nil {
				t.Fatalf("json.Marshal(output) error = %v", err)
			}
			if !strings.Contains(string(published), `"id":11`) || strings.Contains(string(published), "quick_actions_status") {
				t.Errorf("%s() published %s, want note 11 and no quick actions status", tc.name, published)
			}
		})
	}
}
