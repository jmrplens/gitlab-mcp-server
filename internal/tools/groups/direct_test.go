// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// direct_test.go covers the direct members and direct subgroups of a group:
// the route each sends, which is not the one group.members and
// group.subgroups send, the filters they carry, the refusals before any
// request and the caller's context.
package groups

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

// TestMemberDirectList_Success_SendsTheDirectRoute holds the direct members
// to GET /groups/:id/members, not /members/all, with the filters it was
// given, and to no order_by or sort, which that route does not read.
func TestMemberDirectList_Success_SendsTheDirectRoute(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.EscapedPath() != "/api/v4/groups/my%2Fgroup/members" || q.Get("query") != "jane" ||
			q.Get("user_ids[]") != "3" || q.Get("show_seat_info") != "true" || q.Has("order_by") || q.Has("sort") {
			t.Errorf("request = %s?%s, want the direct members filtered by jane, user 3 and seat info, unordered", r.URL.EscapedPath(), r.URL.RawQuery)
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":3,"username":"jane","access_level":30,"locked":true}]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))
	seatInfo := true
	out, err := MemberDirectList(t.Context(), client, MemberDirectListInput{GroupID: "my/group", Query: "jane", UserIDs: []int64{3}, ShowSeatInfo: &seatInfo})
	if err != nil {
		t.Fatalf("MemberDirectList() error: %v", err)
	}
	if len(out.Members) != 1 || out.Members[0].Username != "jane" || !out.Members[0].Locked || out.Pagination.TotalItems != 1 {
		t.Fatalf("MemberDirectList() = %+v, want jane, locked, on a page of one", out)
	}
}

// TestSubgroupDirectList_Success_SendsTheDirectRoute holds the direct
// subgroups to GET /groups/:id/subgroups, not /descendant_groups.
func TestSubgroupDirectList_Success_SendsTheDirectRoute(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/api/v4/groups/7/subgroups" || r.URL.Query().Get("search") != "api" {
			t.Errorf("request = %s?%s, want the direct subgroups searched for api", r.URL.EscapedPath(), r.URL.RawQuery)
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"id":8,"name":"api","full_path":"g/api"}]`)
	}))
	out, err := SubgroupDirectList(t.Context(), client, SubgroupsListInput{GroupID: "7", Search: "api"})
	if err != nil {
		t.Fatalf("SubgroupDirectList() error: %v", err)
	}
	if len(out.Groups) != 1 || out.Groups[0].FullPath != "g/api" {
		t.Fatalf("SubgroupDirectList() = %+v, want the one subgroup", out)
	}
}

// TestMemberDirectList_Page_ReachesTheQuery holds the direct members to the
// page and page size they were asked for.
func TestMemberDirectList_Page_ReachesTheQuery(t *testing.T) {
	var query url.Values
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	if _, err := MemberDirectList(t.Context(), client, MemberDirectListInput{GroupID: "7", Page: 3, PerPage: 50}); err != nil {
		t.Fatalf("MemberDirectList() error: %v", err)
	}
	if query.Get("page") != "3" || query.Get("per_page") != "50" {
		t.Errorf("query = %v, want page 3 of 50", query)
	}
}

// TestSubgroupDirectList_EveryFilter_ReachesTheQuery holds the direct
// subgroups to every filter, the page and the custom attribute filter
// included, which GET /groups/:id/subgroups reads as group.subgroups' route
// does.
func TestSubgroupDirectList_EveryFilter_ReachesTheQuery(t *testing.T) {
	var query url.Values
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/api/v4/groups/7/subgroups" {
			t.Errorf("path = %s, want the direct subgroups of group 7", r.URL.EscapedPath())
		}
		query = r.URL.Query()
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	active, archived := true, false
	_, err := SubgroupDirectList(t.Context(), client, SubgroupsListInput{
		GroupID: "7", Search: "api", AllAvailable: new(true), Owned: true, MinAccessLevel: 30,
		OrderBy: "path", Sort: "desc", Statistics: true, Visibility: "internal", TopLevelOnly: true,
		WithCustomAttributes: true, CustomAttributes: map[string]string{"team": "platform"},
		SkipGroups: []int64{4, 5}, RepositoryStorage: "nfs-02", Active: &active, Archived: &archived,
		MarkedForDeletionOn: "2026-06-02", Page: 2, PerPage: 40,
	})
	if err != nil {
		t.Fatalf("SubgroupDirectList() error: %v", err)
	}
	want := map[string]string{
		"search": "api", "all_available": "true", "owned": "true", "min_access_level": "30",
		"order_by": "path", "sort": "desc", "statistics": "true", "visibility": "internal",
		"top_level_only": "true", "with_custom_attributes": "true", "custom_attributes[team]": "platform",
		"skip_groups": "4,5", "repository_storage": "nfs-02", "active": "true", "archived": "false",
		"marked_for_deletion_on": "2026-06-02", "page": "2", "per_page": "40",
	}
	for key, value := range want {
		t.Run(key, func(t *testing.T) {
			if got := query.Get(key); got != value {
				t.Errorf("query %s = %q, want %q", key, got, value)
			}
		})
	}
}

// TestDirectLists_Refusals holds both actions to refusing an incomplete or
// unreadable input before any request, and to the hint a 404 carries.
func TestDirectLists_Refusals(t *testing.T) {
	tests := []struct {
		name   string
		status int
		want   string
		call   func(context.Context, *gitlabclient.Client) error
	}{
		{name: "members without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := MemberDirectList(ctx, c, MemberDirectListInput{})
			return err
		}},
		{name: "subgroups without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SubgroupDirectList(ctx, c, SubgroupsListInput{})
			return err
		}},
		{name: "subgroups with an unreadable date", want: "marked_for_deletion_on", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SubgroupDirectList(ctx, c, SubgroupsListInput{GroupID: "7", MarkedForDeletionOn: "soon"})
			return err
		}},
		{name: "members of a missing group", status: http.StatusNotFound, want: "group.get", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := MemberDirectList(ctx, c, MemberDirectListInput{GroupID: "7"})
			return err
		}},
		{name: "subgroups of a missing group", status: http.StatusNotFound, want: "group.subgroups", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SubgroupDirectList(ctx, c, SubgroupsListInput{GroupID: "7"})
			return err
		}},
		{name: "members with an undecodable capture", status: http.StatusOK, want: "group_member_direct_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := MemberDirectList(ctx, c, MemberDirectListInput{GroupID: "7"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := testutil.ForbiddenHandler(t)
			if tt.status != 0 {
				handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					body := `{"message":"404 Group Not Found"}`
					if tt.status == http.StatusOK {
						body = `[{"id":3,"locked":"yes"}]`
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

// TestDirectLists_CarriesTheCallersContext holds both actions to sending
// their request with the caller's context.
func TestDirectLists_CarriesTheCallersContext(t *testing.T) {
	calls := map[string]func(context.Context, *gitlabclient.Client) error{
		"members": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := MemberDirectList(ctx, c, MemberDirectListInput{GroupID: "7"})
			return err
		},
		"subgroups": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SubgroupDirectList(ctx, c, SubgroupsListInput{GroupID: "7"})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `[]`)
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
