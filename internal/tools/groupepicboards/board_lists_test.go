// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// board_lists_test.go covers the label lists of an epic board: the routes
// they send, the lists they decode with their type and collapsed flag, the
// refusals before any request, the hint a 404 carries, the caller's context
// and the Markdown they render.
package groupepicboards

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// boardListJSON is one label list of an epic board as GitLab answers it.
const boardListJSON = `{"id":3,"label":{"id":10,"name":"Doing | now"},"position":0,"list_type":"label","collapsed":false}`

// TestBoardLists_Success_DecodeTheLabelLists holds both actions to their
// routes and to the lists they decode.
func TestBoardLists_Success_DecodeTheLabelLists(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/my%2Fgroup/epic_boards/7/lists", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+boardListJSON+`,null]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	})
	mux.HandleFunc("GET /api/v4/groups/my%2Fgroup/epic_boards/7/lists/3", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, boardListJSON)
	})
	client := testutil.NewTestClient(t, mux)

	lists, err := ListLists(t.Context(), client, ListListsInput{GroupID: "my/group", BoardID: 7})
	if err != nil {
		t.Fatalf("ListLists() error: %v", err)
	}
	if lists.BoardID != 7 || len(lists.Lists) != 1 || lists.Lists[0].ListType != "label" || lists.Lists[0].Collapsed == nil || lists.Pagination.TotalItems != 1 {
		t.Fatalf("ListLists() = %+v, want the one label list of board 7", lists)
	}
	md := FormatListsMarkdown(lists)
	if !strings.Contains(md, "Doing &#124; now") || !strings.Contains(md, "group.epic_board_list_get") {
		t.Errorf("Markdown = %s, want the escaped label and the get hint", md)
	}

	one, err := GetList(t.Context(), client, GetListInput{GroupID: "my/group", BoardID: 7, ListID: 3})
	if err != nil {
		t.Fatalf("GetList() error: %v", err)
	}
	if one.ID != 3 || one.BoardID != 7 || one.Label == nil || one.Label.Name != "Doing | now" {
		t.Fatalf("GetList() = %+v, want list 3 of board 7", one)
	}
	card := FormatListItemMarkdown(one)
	if !strings.Contains(card, "Epic board 7 list 3") || !strings.Contains(card, "group.epic_board_list_list") {
		t.Errorf("Markdown = %s, want the card and the list hint", card)
	}
	empty := FormatListsMarkdown(ListsOutput{BoardID: 7})
	if !strings.Contains(empty, "label lists on epic board 7") || !strings.Contains(empty, "group.epic_board_get") {
		t.Errorf("empty Markdown = %s, want the board read hint", empty)
	}
}

// TestListLists_Pagination_ReachesTheQuery holds the list of an epic board's
// lists to the page and per_page its input offers.
func TestListLists_Pagination_ReachesTheQuery(t *testing.T) {
	var query url.Values
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+boardListJSON+`]`, testutil.PaginationHeaders{Page: "2", PerPage: "5", Total: "6", TotalPages: "2"})
	}))
	in := ListListsInput{GroupID: "my/group", BoardID: 7, Page: 2, PerPage: 5}
	if _, err := ListLists(t.Context(), client, in); err != nil {
		t.Fatalf("ListLists() error: %v", err)
	}
	if query.Get("page") != "2" || query.Get("per_page") != "5" {
		t.Errorf("query = %v, want page=2 and per_page=5", query)
	}
}

// TestBoardLists_Refusals holds both actions to refusing an incomplete input
// before any request, and to the hint a 404 carries.
func TestBoardLists_Refusals(t *testing.T) {
	tests := []struct {
		name   string
		status int
		want   string
		call   func(context.Context, *gitlabclient.Client) error
	}{
		{name: "list without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListLists(ctx, c, ListListsInput{BoardID: 7})
			return err
		}},
		{name: "list without board", want: "board_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListLists(ctx, c, ListListsInput{GroupID: "g"})
			return err
		}},
		{name: "get without list", want: "list_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetList(ctx, c, GetListInput{GroupID: "g", BoardID: 7})
			return err
		}},
		{name: "list of a missing board", status: http.StatusNotFound, want: "group.epic_board_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListLists(ctx, c, ListListsInput{GroupID: "g", BoardID: 7})
			return err
		}},
		{name: "get of the backlog list", status: http.StatusNotFound, want: "not its open and closed lists", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetList(ctx, c, GetListInput{GroupID: "g", BoardID: 7, ListID: 1})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := testutil.ForbiddenHandler(t)
			if tt.status != 0 {
				handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					testutil.RespondJSON(w, tt.status, `{"message":"404 Not found"}`)
				})
			}
			client := testutil.NewTestClient(t, handler)
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestBoardLists_CarriesTheCallersContext holds both actions to sending their
// request with the caller's context.
func TestBoardLists_CarriesTheCallersContext(t *testing.T) {
	calls := map[string]func(context.Context, *gitlabclient.Client) error{
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListLists(ctx, c, ListListsInput{GroupID: "g", BoardID: 7})
			return err
		},
		"get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetList(ctx, c, GetListInput{GroupID: "g", BoardID: 7, ListID: 3})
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

// TestBoardLists_RequestNotBuilt_EndsTheAction verifies a request client-go
// does not build ends the action with that error under the action's name, and
// is the only one asked for.
func TestBoardLists_RequestNotBuilt_EndsTheAction(t *testing.T) {
	tests := []struct {
		op, path string
		call     func(context.Context, *gitlabclient.Client) error
	}{
		{op: "groupEpicBoardListList", path: "/api/v4/groups/g/epic_boards/7/lists", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListLists(ctx, c, ListListsInput{GroupID: "g", BoardID: 7})
			return err
		}},
		{op: "groupEpicBoardListGet", path: "/api/v4/groups/g/epic_boards/7/lists/3", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetList(ctx, c, GetListInput{GroupID: "g", BoardID: 7, ListID: 3})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.op, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, http.MethodGet, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want it under %q", err, tt.op)
			}
		})
	}
}

// TestFormatListItemMarkdown_AbsentFields_AreLeftOut holds the card of a list
// GitLab sent without a label or a collapsed flag to neither line, and one
// that carries them to both.
func TestFormatListItemMarkdown_AbsentFields_AreLeftOut(t *testing.T) {
	bare := FormatListItemMarkdown(ListOutputItem{BoardID: 7, ID: 3, ListType: "label"})
	full := FormatListItemMarkdown(ListOutputItem{BoardID: 7, ID: 3, ListType: "label", Label: &ListLabelOutput{Name: "Doing"}, Collapsed: new(false)})
	for _, line := range []string{"**Label**", "**Collapsed**"} {
		t.Run(line, func(t *testing.T) {
			if strings.Contains(bare, line) {
				t.Errorf("card without the field holds %s:\n%s", line, bare)
			}
			if !strings.Contains(full, line) {
				t.Errorf("card with the field lacks %s:\n%s", line, full)
			}
		})
	}
}
