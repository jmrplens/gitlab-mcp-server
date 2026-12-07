// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// epic_state_events_test.go covers an epic's state events: the routes they
// send by the epic's ID, the events they decode, the refusals before any
// request, the hint a 404 carries and the caller's context.
package resourceevents

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// epicStateEventJSON is one state event of an epic as GitLab answers it.
const epicStateEventJSON = `{"id":5,"state":"closed","user":{"id":1,"username":"alice"},"resource_type":"Epic","resource_id":4,"created_at":"2026-01-02T03:04:05Z"}`

// TestEpicStateEvents_Success_ReadTheEpicByItsID holds both actions to the
// route that takes the epic's ID and to the events they decode.
func TestEpicStateEvents_Success_ReadTheEpicByItsID(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/my%2Fgroup/epics/4/resource_state_events", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+epicStateEventJSON+`]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	})
	mux.HandleFunc("GET /api/v4/groups/my%2Fgroup/epics/4/resource_state_events/5", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, epicStateEventJSON)
	})
	client := testutil.NewTestClient(t, mux)

	list, err := ListGroupEpicStateEvents(t.Context(), client, ListGroupEpicStateEventsInput{GroupID: "my/group", EpicID: 4})
	if err != nil {
		t.Fatalf("ListGroupEpicStateEvents() error: %v", err)
	}
	if len(list.Events) != 1 || list.Events[0].State != "closed" || list.Events[0].ResourceType != "Epic" || list.Pagination.TotalItems != 1 {
		t.Fatalf("list = %+v, want the one closed event", list)
	}
	got, err := GetGroupEpicStateEvent(t.Context(), client, GetGroupEpicStateEventInput{GroupID: "my/group", EpicID: 4, StateEventID: 5})
	if err != nil {
		t.Fatalf("GetGroupEpicStateEvent() error: %v", err)
	}
	if got.ID != 5 || got.User == nil || got.User.Username != "alice" || got.ResourceID != 4 {
		t.Fatalf("event = %+v, want event 5 by alice on epic 4", got)
	}
}

// TestEpicStateEvents_Refusals holds both actions to refusing an incomplete
// input before any request, and to the hint naming the ID a 404 carries.
func TestEpicStateEvents_Refusals(t *testing.T) {
	tests := []struct {
		name   string
		status int
		want   string
		call   func(context.Context, *gitlabclient.Client) error
	}{
		{name: "list without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListGroupEpicStateEvents(ctx, c, ListGroupEpicStateEventsInput{EpicID: 4})
			return err
		}},
		{name: "list without epic", want: "epic_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListGroupEpicStateEvents(ctx, c, ListGroupEpicStateEventsInput{GroupID: "g"})
			return err
		}},
		{name: "get without event", want: "state_event_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetGroupEpicStateEvent(ctx, c, GetGroupEpicStateEventInput{GroupID: "g", EpicID: 4})
			return err
		}},
		{name: "get without epic", want: "epic_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetGroupEpicStateEvent(ctx, c, GetGroupEpicStateEventInput{GroupID: "g", StateEventID: 5})
			return err
		}},
		{name: "list of an iid", status: http.StatusNotFound, want: "not its iid", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListGroupEpicStateEvents(ctx, c, ListGroupEpicStateEventsInput{GroupID: "g", EpicID: 2})
			return err
		}},
		{name: "get of a missing event", status: http.StatusNotFound, want: "group.event_epic_state_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetGroupEpicStateEvent(ctx, c, GetGroupEpicStateEventInput{GroupID: "g", EpicID: 4, StateEventID: 5})
			return err
		}},
		{name: "list with an undecodable capture", status: http.StatusOK, want: "gitlab_epic_state_event_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListGroupEpicStateEvents(ctx, c, ListGroupEpicStateEventsInput{GroupID: "g", EpicID: 4})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := testutil.ForbiddenHandler(t)
			if tt.status != 0 {
				handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					body := `{"message":"404 Not found"}`
					if tt.status == http.StatusOK {
						body = `[{"id":1,"source_commit":7}]`
					}
					testutil.RespondJSON(w, tt.status, body)
				})
			}
			client := testutil.NewTestClient(t, handler)
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestEpicStateEvents_CarriesTheCallersContext holds both actions to sending
// their request with the caller's context.
func TestEpicStateEvents_CarriesTheCallersContext(t *testing.T) {
	calls := map[string]func(context.Context, *gitlabclient.Client) error{
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListGroupEpicStateEvents(ctx, c, ListGroupEpicStateEventsInput{GroupID: "g", EpicID: 4})
			return err
		},
		"get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetGroupEpicStateEvent(ctx, c, GetGroupEpicStateEventInput{GroupID: "g", EpicID: 4, StateEventID: 5})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
		t.Run(name+" after the context ended", func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := call(testutil.CancelledCtx(t), client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}
