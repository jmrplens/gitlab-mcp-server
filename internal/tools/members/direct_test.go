// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// direct_test.go covers the direct member listing: the route and query it
// sends, the refusals before any request, the hint a missing project carries
// and the context its request carries.
package members

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestListDirect_SendsTheDirectRouteWithItsFilters holds the listing to
// GET /projects/:id/members, never the /all route, with every filter it was
// given, and to the members and page it was answered.
func TestListDirect_SendsTheDirectRouteWithItsFilters(t *testing.T) {
	var path, query atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path.Store(r.URL.EscapedPath())
		query.Store(r.URL.RawQuery)
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+actionSpecDirectMemberJSON+`]`,
			testutil.PaginationHeaders{Page: "2", PerPage: "1", Total: "3", TotalPages: "3", NextPage: "3", PrevPage: "1"})
	}))
	out, err := ListDirect(t.Context(), client, DirectListInput{
		ProjectID: "g/p", Query: "fio", UserIDs: []int64{15, 16}, ShowSeatInfo: true,
		Page: 2, PerPage: 1,
	})
	if err != nil {
		t.Fatalf("ListDirect() error: %v", err)
	}
	if got := path.Load(); got != "/api/v4/projects/g%2Fp/members" {
		t.Errorf("path = %v, want the direct members route", got)
	}
	q, _ := query.Load().(string)
	for _, want := range []string{"query=fio", "user_ids%5B%5D=15", "user_ids%5B%5D=16", "show_seat_info=true", "page=2", "per_page=1"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(q, want) {
				t.Errorf("query %q lacks %s", q, want)
			}
		})
	}
	if len(out.Members) != 1 || out.Members[0].Username != "fiona" || out.Pagination.TotalItems != 3 {
		t.Errorf("output = %+v, want fiona on a page of three", out)
	}
}

// TestListDirect_SendsNoFilterItWasNotGiven holds an unfiltered listing to a
// query that names no filter.
func TestListDirect_SendsNoFilterItWasNotGiven(t *testing.T) {
	var query atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query.Store(r.URL.RawQuery)
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	out, err := ListDirect(t.Context(), client, DirectListInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf("ListDirect() error: %v", err)
	}
	q, _ := query.Load().(string)
	for _, absent := range []string{"query=", "user_ids", "show_seat_info"} {
		t.Run(absent, func(t *testing.T) {
			if strings.Contains(q, absent) {
				t.Errorf("query %q carries %s, which was not asked for", q, absent)
			}
		})
	}
	if len(out.Members) != 0 {
		t.Errorf("members = %+v, want none", out.Members)
	}
}

// TestListDirect_Refusals covers the input refused before any request, the
// hint a missing project carries and an answer the capture cannot read.
func TestListDirect_Refusals(t *testing.T) {
	t.Run("no project", func(t *testing.T) {
		var hits atomic.Int32
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			testutil.RespondJSON(w, http.StatusOK, `[]`)
		}))
		if _, err := ListDirect(t.Context(), client, DirectListInput{ProjectID: " "}); err == nil {
			t.Fatal("error = nil, want project_id required")
		}
		if hits.Load() != 0 {
			t.Errorf("%d requests sent, want none", hits.Load())
		}
	})
	t.Run("not found carries the hint", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Project Not Found"}`)
		}))
		_, err := ListDirect(t.Context(), client, DirectListInput{ProjectID: "42"})
		if err == nil || !strings.Contains(err.Error(), "project.members") {
			t.Fatalf("error = %v, want the hint naming project.members", err)
		}
	})
	t.Run("cancelled before the request", func(t *testing.T) {
		var hits atomic.Int32
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			testutil.RespondJSON(w, http.StatusOK, `[]`)
		}))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := ListDirect(ctx, client, DirectListInput{ProjectID: "42"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
		if hits.Load() != 0 {
			t.Errorf("%d requests sent, want none", hits.Load())
		}
	})
}

// TestListDirect_CarriesTheCallersContext holds the request to the handler's
// context.
func TestListDirect_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
	if _, err := ListDirect(ctx, client, DirectListInput{ProjectID: "42"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
