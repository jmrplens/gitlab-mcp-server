// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// discussion_notes_test.go covers the ten thread note handlers of a project
// and a namespace: the route, method, query and body each sends, the rule
// that an edit names a body or a resolution and never both, the refusals
// before any request, the hints GitLab's refusals carry, and the context
// each request carries.
package workitemdiscussions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestThreadNotes_Requests_SendTheRouteAndPublishTheNote holds the reads,
// the replies and the edits of both scopes to their route, method and body,
// and to the note they answer.
func TestThreadNotes_Requests_SendTheRouteAndPublishTheNote(t *testing.T) {
	resolved := true
	notePath := "/-/work_items/3/discussions/" + threadID + "/notes"
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) (int64, bool, error)
		want recorded
	}{
		{name: "project get", call: func(ctx context.Context, c *gitlabclient.Client) (int64, bool, error) {
			out, err := NoteGetProject(ctx, c, NoteGetInput{ProjectID: "a/b", WorkItemIID: 3, DiscussionID: threadID, NoteID: 21})
			return out.ID, out.Resolved, err
		}, want: recorded{method: http.MethodGet, path: "/api/v4/projects/a%2Fb" + notePath + "/21"}},
		{name: "namespace get", call: func(ctx context.Context, c *gitlabclient.Client) (int64, bool, error) {
			out, err := NoteGetNamespace(ctx, c, NamespaceNoteGetInput{NamespaceID: "9", WorkItemIID: 3, DiscussionID: threadID, NoteID: 21})
			return out.ID, out.Resolved, err
		}, want: recorded{method: http.MethodGet, path: "/api/v4/namespaces/9" + notePath + "/21"}},
		{name: "project reply", call: func(ctx context.Context, c *gitlabclient.Client) (int64, bool, error) {
			out, err := NoteCreateProject(ctx, c, NoteCreateInput{ProjectID: "42", WorkItemIID: 3, DiscussionID: threadID, Body: "reply"})
			return out.ID, out.Resolved, err
		}, want: recorded{method: http.MethodPost, path: "/api/v4/projects/42" + notePath, body: `{"body":"reply"}`}},
		{name: "project reply with every field", call: func(ctx context.Context, c *gitlabclient.Client) (int64, bool, error) {
			out, err := NoteCreateProject(ctx, c, NoteCreateInput{ProjectID: "42", WorkItemIID: 3, DiscussionID: threadID, Body: "reply", CreatedAt: "2026-01-15T10:00:00Z"})
			return out.ID, out.Resolved, err
		}, want: recorded{method: http.MethodPost, path: "/api/v4/projects/42" + notePath, body: `{"body":"reply","created_at":"2026-01-15T10:00:00Z"}`}},
		{name: "namespace reply", call: func(ctx context.Context, c *gitlabclient.Client) (int64, bool, error) {
			out, err := NoteCreateNamespace(ctx, c, NamespaceNoteCreateInput{NamespaceID: "9", WorkItemIID: 3, DiscussionID: threadID, Body: "reply", CreatedAt: "2026-01-15T10:00:00Z"})
			return out.ID, out.Resolved, err
		}, want: recorded{method: http.MethodPost, path: "/api/v4/namespaces/9" + notePath, body: `{"body":"reply","created_at":"2026-01-15T10:00:00Z"}`}},
		{name: "project edit", call: func(ctx context.Context, c *gitlabclient.Client) (int64, bool, error) {
			out, err := NoteUpdateProject(ctx, c, NoteUpdateInput{ProjectID: "42", WorkItemIID: 3, DiscussionID: threadID, NoteID: 21, Body: "edited"})
			return out.ID, out.Resolved, err
		}, want: recorded{method: http.MethodPut, path: "/api/v4/projects/42" + notePath + "/21", body: `{"body":"edited"}`}},
		{name: "namespace resolve", call: func(ctx context.Context, c *gitlabclient.Client) (int64, bool, error) {
			out, err := NoteUpdateNamespace(ctx, c, NamespaceNoteUpdateInput{NamespaceID: "9", WorkItemIID: 3, DiscussionID: threadID, NoteID: 21, Resolved: &resolved})
			return out.ID, out.Resolved, err
		}, want: recorded{method: http.MethodPut, path: "/api/v4/namespaces/9" + notePath + "/21", body: `{"resolved":true}`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			id, isResolved, err := tt.call(t.Context(), recordingClient(t, http.StatusOK, noteBody, "", &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			sent := got.Load().(recorded)
			if sent.method != tt.want.method || sent.path != tt.want.path || strings.TrimSpace(sent.body) != tt.want.body {
				t.Errorf("request = %+v, want %+v", sent, tt.want)
			}
			if id != 21 || !isResolved {
				t.Errorf("note = %d resolved %t, want 21 resolved", id, isResolved)
			}
		})
	}
}

// TestThreadNotes_ListsAndDeletes_SendTheRoute holds both note lists to
// their route, query and next link, and both deletes to their route.
func TestThreadNotes_ListsAndDeletes_SendTheRoute(t *testing.T) {
	next := "http://gitlab.example.com/api/v4/projects/42/-/work_items/3/discussions/" + threadID + "/notes?cursor=eyJpZCI6MjF9&per_page=1"
	lists := []struct {
		name      string
		link      string
		call      func(context.Context, *gitlabclient.Client) (int, string, error)
		wantPath  string
		wantQuery string
	}{
		{name: "project list", link: next, call: func(ctx context.Context, c *gitlabclient.Client) (int, string, error) {
			out, err := NoteListProject(ctx, c, NoteListInput{ProjectID: "42", WorkItemIID: 3, DiscussionID: threadID, PerPage: 1})
			return len(out.Notes), out.Pagination.NextPageToken, err
		}, wantPath: "/api/v4/projects/42/-/work_items/3/discussions/" + threadID + "/notes", wantQuery: "per_page=1"},
		{name: "project next page", call: func(ctx context.Context, c *gitlabclient.Client) (int, string, error) {
			out, err := NoteListProject(ctx, c, NoteListInput{ProjectID: "42", WorkItemIID: 3, DiscussionID: threadID, PageToken: next})
			return len(out.Notes), out.Pagination.NextPageToken, err
		}, wantPath: "/api/v4/projects/42/-/work_items/3/discussions/" + threadID + "/notes", wantQuery: "cursor=eyJpZCI6MjF9&per_page=1"},
		{name: "namespace list", call: func(ctx context.Context, c *gitlabclient.Client) (int, string, error) {
			out, err := NoteListNamespace(ctx, c, NamespaceNoteListInput{NamespaceID: "9", WorkItemIID: 3, DiscussionID: threadID, PageToken: next})
			return len(out.Notes), out.Pagination.NextPageToken, err
		}, wantPath: "/api/v4/namespaces/9/-/work_items/3/discussions/" + threadID + "/notes", wantQuery: "cursor=eyJpZCI6MjF9&per_page=1"},
	}
	for _, tt := range lists {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			count, token, err := tt.call(t.Context(), recordingClient(t, http.StatusOK, "["+noteBody+"]", tt.link, &got))
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if sent := got.Load().(recorded); sent.path != tt.wantPath || sent.query != tt.wantQuery {
				t.Errorf("request = %+v, want %s?%s", sent, tt.wantPath, tt.wantQuery)
			}
			if count != 1 || token != tt.link {
				t.Errorf("page = %d notes, next %q, want one note and next %q", count, token, tt.link)
			}
		})
	}
	deletes := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
		want string
	}{
		{name: "project delete", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return NoteDeleteProject(ctx, c, NoteDeleteInput{ProjectID: "42", WorkItemIID: 3, DiscussionID: threadID, NoteID: 21})
		}, want: "/api/v4/projects/42/-/work_items/3/discussions/" + threadID + "/notes/21"},
		{name: "namespace delete", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return NoteDeleteNamespace(ctx, c, NamespaceNoteDeleteInput{NamespaceID: "a/b", WorkItemIID: 3, DiscussionID: threadID, NoteID: 21})
		}, want: "/api/v4/namespaces/a%2Fb/-/work_items/3/discussions/" + threadID + "/notes/21"},
	}
	for _, tt := range deletes {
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

// TestThreadNotes_Inputs_AreRefusedBeforeAnyRequest holds each thread note
// handler to refusing a call that names no scope, discussion, note or body,
// an edit naming neither a body nor a resolution or both, an invalid
// created_at and a per_page out of range, all before anything is sent.
func TestThreadNotes_Inputs_AreRefusedBeforeAnyRequest(t *testing.T) {
	var requests atomic.Int64
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusOK, noteBody)
	}))
	resolved := false
	tests := []struct {
		name string
		call func(context.Context) error
		want []string
	}{
		{name: "list without discussion", want: []string{"discussion_id"}, call: func(ctx context.Context) error {
			_, err := NoteListProject(ctx, client, NoteListInput{ProjectID: "1", WorkItemIID: 1})
			return err
		}},
		{name: "list without project", want: []string{"project_id"}, call: func(ctx context.Context) error {
			_, err := NoteListProject(ctx, client, NoteListInput{WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "list with per_page 101", want: []string{"per_page"}, call: func(ctx context.Context) error {
			_, err := NoteListProject(ctx, client, NoteListInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, PerPage: 101})
			return err
		}},
		{name: "namespace list without discussion", want: []string{"discussion_id"}, call: func(ctx context.Context) error {
			_, err := NoteListNamespace(ctx, client, NamespaceNoteListInput{NamespaceID: "1", WorkItemIID: 1})
			return err
		}},
		{name: "namespace list without namespace", want: []string{"namespace_id"}, call: func(ctx context.Context) error {
			_, err := NoteListNamespace(ctx, client, NamespaceNoteListInput{WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "namespace list with per_page 101", want: []string{"per_page"}, call: func(ctx context.Context) error {
			_, err := NoteListNamespace(ctx, client, NamespaceNoteListInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID, PerPage: 101})
			return err
		}},
		{name: "get without note", want: []string{"note_id"}, call: func(ctx context.Context) error {
			_, err := NoteGetProject(ctx, client, NoteGetInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "get without discussion", want: []string{"discussion_id"}, call: func(ctx context.Context) error {
			_, err := NoteGetProject(ctx, client, NoteGetInput{ProjectID: "1", WorkItemIID: 1, NoteID: 1})
			return err
		}},
		{name: "get without project", want: []string{"project_id"}, call: func(ctx context.Context) error {
			_, err := NoteGetProject(ctx, client, NoteGetInput{WorkItemIID: 1, DiscussionID: threadID, NoteID: 1})
			return err
		}},
		{name: "namespace get without note", want: []string{"note_id"}, call: func(ctx context.Context) error {
			_, err := NoteGetNamespace(ctx, client, NamespaceNoteGetInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "namespace get without discussion", want: []string{"discussion_id"}, call: func(ctx context.Context) error {
			_, err := NoteGetNamespace(ctx, client, NamespaceNoteGetInput{NamespaceID: "1", WorkItemIID: 1, NoteID: 1})
			return err
		}},
		{name: "namespace get without namespace", want: []string{"namespace_id"}, call: func(ctx context.Context) error {
			_, err := NoteGetNamespace(ctx, client, NamespaceNoteGetInput{WorkItemIID: 1, DiscussionID: threadID, NoteID: 1})
			return err
		}},
		{name: "reply without body", want: []string{"body"}, call: func(ctx context.Context) error {
			_, err := NoteCreateProject(ctx, client, NoteCreateInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "reply without discussion", want: []string{"discussion_id"}, call: func(ctx context.Context) error {
			_, err := NoteCreateProject(ctx, client, NoteCreateInput{ProjectID: "1", WorkItemIID: 1, Body: "x"})
			return err
		}},
		{name: "reply without project", want: []string{"project_id"}, call: func(ctx context.Context) error {
			_, err := NoteCreateProject(ctx, client, NoteCreateInput{WorkItemIID: 1, DiscussionID: threadID, Body: "x"})
			return err
		}},
		{name: "reply with a bad created_at", want: []string{"created_at"}, call: func(ctx context.Context) error {
			_, err := NoteCreateNamespace(ctx, client, NamespaceNoteCreateInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID, Body: "x", CreatedAt: "later"})
			return err
		}},
		{name: "reply with an unconfirmed quick action", want: []string{"confirm=true"}, call: func(ctx context.Context) error {
			_, err := NoteCreateProject(ctx, client, NoteCreateInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, Body: "/unassign @root"})
			return err
		}},
		{name: "edit with an unconfirmed quick action", want: []string{"confirm=true"}, call: func(ctx context.Context) error {
			_, err := NoteUpdateProject(ctx, client, NoteUpdateInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1, Body: "/unassign @root"})
			return err
		}},
		{name: "namespace reply without namespace", want: []string{"namespace_id"}, call: func(ctx context.Context) error {
			_, err := NoteCreateNamespace(ctx, client, NamespaceNoteCreateInput{WorkItemIID: 1, DiscussionID: threadID, Body: "x"})
			return err
		}},
		{name: "edit naming neither", want: []string{"body", "resolved"}, call: func(ctx context.Context) error {
			_, err := NoteUpdateProject(ctx, client, NoteUpdateInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1})
			return err
		}},
		{name: "edit naming both", want: []string{"body", "resolved"}, call: func(ctx context.Context) error {
			_, err := NoteUpdateNamespace(ctx, client, NamespaceNoteUpdateInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1, Body: "x", Resolved: &resolved})
			return err
		}},
		{name: "edit without note", want: []string{"note_id"}, call: func(ctx context.Context) error {
			_, err := NoteUpdateProject(ctx, client, NoteUpdateInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, Body: "x"})
			return err
		}},
		{name: "edit without discussion", want: []string{"discussion_id"}, call: func(ctx context.Context) error {
			_, err := NoteUpdateProject(ctx, client, NoteUpdateInput{ProjectID: "1", WorkItemIID: 1, NoteID: 1, Body: "x"})
			return err
		}},
		{name: "edit without project", want: []string{"project_id"}, call: func(ctx context.Context) error {
			_, err := NoteUpdateProject(ctx, client, NoteUpdateInput{WorkItemIID: 1, DiscussionID: threadID, NoteID: 1, Body: "x"})
			return err
		}},
		{name: "namespace edit without namespace", want: []string{"namespace_id"}, call: func(ctx context.Context) error {
			_, err := NoteUpdateNamespace(ctx, client, NamespaceNoteUpdateInput{WorkItemIID: 1, DiscussionID: threadID, NoteID: 1, Body: "x"})
			return err
		}},
		{name: "delete without note", want: []string{"note_id"}, call: func(ctx context.Context) error {
			return NoteDeleteProject(ctx, client, NoteDeleteInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID})
		}},
		{name: "delete without discussion", want: []string{"discussion_id"}, call: func(ctx context.Context) error {
			return NoteDeleteProject(ctx, client, NoteDeleteInput{ProjectID: "1", WorkItemIID: 1, NoteID: 1})
		}},
		{name: "delete without project", want: []string{"project_id"}, call: func(ctx context.Context) error {
			return NoteDeleteProject(ctx, client, NoteDeleteInput{WorkItemIID: 1, DiscussionID: threadID, NoteID: 1})
		}},
		{name: "namespace delete without note", want: []string{"note_id"}, call: func(ctx context.Context) error {
			return NoteDeleteNamespace(ctx, client, NamespaceNoteDeleteInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID})
		}},
		{name: "namespace delete without discussion", want: []string{"discussion_id"}, call: func(ctx context.Context) error {
			return NoteDeleteNamespace(ctx, client, NamespaceNoteDeleteInput{NamespaceID: "1", WorkItemIID: 1, NoteID: 1})
		}},
		{name: "namespace delete without namespace", want: []string{"namespace_id"}, call: func(ctx context.Context) error {
			return NoteDeleteNamespace(ctx, client, NamespaceNoteDeleteInput{WorkItemIID: 1, DiscussionID: threadID, NoteID: 1})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(t.Context())
			if err == nil {
				t.Fatalf("error = nil, want one naming %q", tt.want)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want one naming %q", err, want)
				}
			}
		})
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("sent %d requests for calls refused before any, want none", got)
	}
}

// TestThreadNotes_Refusals_CarryTheirHints holds a 404 to the hint naming the
// flag, a 400 on a reply to the system note rule, a 400 or a 403 on an edit
// to the author rule, and any other refusal of a write to GitLab's message.
func TestThreadNotes_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		name   string
		status int
		call   func(context.Context, *gitlabclient.Client) error
		want   string
	}{
		{name: "list 404", status: http.StatusNotFound, want: "work_item_rest_api", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteListProject(ctx, c, NoteListInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "namespace list 404", status: http.StatusNotFound, want: actionNamespaceDiscussionList, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteListNamespace(ctx, c, NamespaceNoteListInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		}},
		{name: "get 404", status: http.StatusNotFound, want: actionDiscussionNoteList, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteGetProject(ctx, c, NoteGetInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1})
			return err
		}},
		{name: "namespace get 404", status: http.StatusNotFound, want: actionNamespaceDiscussionNoteList, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteGetNamespace(ctx, c, NamespaceNoteGetInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1})
			return err
		}},
		{name: "reply 400", status: http.StatusBadRequest, want: "system note", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteCreateProject(ctx, c, NoteCreateInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, Body: "x"})
			return err
		}},
		{name: "namespace reply 403", status: http.StatusForbidden, want: "quick actions", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteCreateNamespace(ctx, c, NamespaceNoteCreateInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID, Body: "x"})
			return err
		}},
		{name: "edit 400", status: http.StatusBadRequest, want: "author", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteUpdateProject(ctx, c, NoteUpdateInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1, Body: "x"})
			return err
		}},
		{name: "namespace edit 404", status: http.StatusNotFound, want: "work_item_rest_api", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteUpdateNamespace(ctx, c, NamespaceNoteUpdateInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1, Body: "x"})
			return err
		}},
		{name: "delete 412", status: http.StatusPreconditionFailed, want: "Precondition", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return NoteDeleteProject(ctx, c, NoteDeleteInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1})
		}},
		{name: "namespace delete 403", status: http.StatusForbidden, want: "author", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return NoteDeleteNamespace(ctx, c, NamespaceNoteDeleteInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1})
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

// TestThreadNotes_Requests_CarryTheCallersContext holds every thread note
// handler to sending its request with the caller's context.
func TestThreadNotes_Requests_CarryTheCallersContext(t *testing.T) {
	calls := map[string]func(context.Context, *gitlabclient.Client) error{
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteListProject(ctx, c, NoteListInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		},
		"namespace list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteListNamespace(ctx, c, NamespaceNoteListInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID})
			return err
		},
		"get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteGetProject(ctx, c, NoteGetInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1})
			return err
		},
		"namespace get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteGetNamespace(ctx, c, NamespaceNoteGetInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1})
			return err
		},
		"reply": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteCreateProject(ctx, c, NoteCreateInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, Body: "x"})
			return err
		},
		"namespace reply": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteCreateNamespace(ctx, c, NamespaceNoteCreateInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID, Body: "x"})
			return err
		},
		"edit": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteUpdateProject(ctx, c, NoteUpdateInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1, Body: "x"})
			return err
		},
		"namespace edit": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := NoteUpdateNamespace(ctx, c, NamespaceNoteUpdateInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1, Body: "x"})
			return err
		},
		"delete": func(ctx context.Context, c *gitlabclient.Client) error {
			return NoteDeleteProject(ctx, c, NoteDeleteInput{ProjectID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1})
		},
		"namespace delete": func(ctx context.Context, c *gitlabclient.Client) error {
			return NoteDeleteNamespace(ctx, c, NamespaceNoteDeleteInput{NamespaceID: "1", WorkItemIID: 1, DiscussionID: threadID, NoteID: 1})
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
