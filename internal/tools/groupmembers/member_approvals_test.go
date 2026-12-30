// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// member_approvals_test.go covers the member routes of GitLab's Enterprise
// Edition: the LDAP override, the approval of members awaiting it, the
// pending members, a user's membership state and a billable member's
// indirect memberships. Each is held to its route and body, to what it
// decodes, to the refusals before any request, to the hints GitLab's
// refusals carry and to the caller's context.
package groupmembers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// overrideMemberJSON is the member the override answers, LDAP-synced.
const overrideMemberJSON = `{"id":5,"username":"ldapuser","access_level":40,"override":true,"locked":false}`

// TestMemberApprovals_Routes holds every action to its method, its path with
// the group escaped, the body it sends and what it answers.
func TestMemberApprovals_Routes(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		body   string
		status int
		answer string
		call   func(context.Context, *gitlabclient.Client) (any, error)
	}{
		{
			name: "override set", method: http.MethodPost, path: "/api/v4/groups/my%2Fgroup/members/5/override", status: http.StatusCreated, answer: overrideMemberJSON,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return SetOverride(ctx, c, OverrideInput{GroupID: "my/group", UserID: 5})
			},
		},
		{
			name: "override remove", method: http.MethodDelete, path: "/api/v4/groups/my%2Fgroup/members/5/override", status: http.StatusOK, answer: overrideMemberJSON,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return RemoveOverride(ctx, c, OverrideInput{GroupID: "my/group", UserID: 5})
			},
		},
		{
			name: "approve", method: http.MethodPut, path: "/api/v4/groups/my%2Fgroup/members/9/approve", status: http.StatusNoContent,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return Approve(ctx, c, ApproveInput{GroupID: "my/group", MemberID: 9})
			},
		},
		{
			name: "approve all", method: http.MethodPost, path: "/api/v4/groups/my%2Fgroup/members/approve_all", status: http.StatusNoContent,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return ApproveAll(ctx, c, ApproveAllInput{GroupID: "my/group"})
			},
		},
		{
			name: "state", method: http.MethodPut, path: "/api/v4/groups/my%2Fgroup/members/5/state", body: `"state":"awaiting"`, status: http.StatusOK, answer: `{"success":true}`,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return UpdateState(ctx, c, StateUpdateInput{GroupID: "my/group", UserID: 5, State: "awaiting"})
			},
		},
		{
			name: "pending", method: http.MethodGet, path: "/api/v4/groups/my%2Fgroup/pending_members", status: http.StatusOK,
			answer: `[{"id":9,"name":"Jane","username":"jane","web_url":"https://gitlab.example.com/jane","invited":false,"approved":false},{"id":10,"email":"x@example.com","invited":true},null]`,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return ListPending(ctx, c, PendingListInput{GroupID: "my/group"})
			},
		},
		{
			name: "billable indirect", method: http.MethodGet, path: "/api/v4/groups/my%2Fgroup/billable_members/5/indirect", status: http.StatusOK,
			answer: `[{"id":2,"source_id":8,"source_full_name":"Other / Group","source_members_url":"https://gitlab.example.com/groups/other/-/group_members","access_level":{"string_value":"Developer","integer_value":30}},null]`,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return ListBillableIndirect(ctx, c, BillableIndirectInput{GroupID: "my/group", UserID: 5})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var seen atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seen.Add(1)
				body, _ := io.ReadAll(r.Body)
				if r.Method != tt.method || r.URL.EscapedPath() != tt.path || (tt.body != "" && !strings.Contains(string(body), tt.body)) {
					t.Errorf("request = %s %s %s, want %s %s carrying %s", r.Method, r.URL.EscapedPath(), body, tt.method, tt.path, tt.body)
				}
				if tt.answer == "" {
					w.WriteHeader(tt.status)
					return
				}
				testutil.RespondJSON(w, tt.status, tt.answer)
			}))
			out, err := tt.call(t.Context(), client)
			if err != nil || seen.Load() != 1 {
				t.Fatalf("error = %v after %d requests, want one answered request", err, seen.Load())
			}
			assertMemberApprovalAnswer(t, out)
		})
	}
}

// assertMemberApprovalAnswer holds each answer to the fields its route
// decodes.
func assertMemberApprovalAnswer(t *testing.T, out any) {
	t.Helper()
	switch got := out.(type) {
	case Output:
		if got.ID != 5 || got.Override == nil || !*got.Override {
			t.Errorf("member = %+v, want member 5 with its override", got)
		}
	case PendingMembersOutput:
		if len(got.Members) != 2 || got.Members[0].Username != "jane" || !got.Members[1].Invited {
			t.Errorf("pending = %+v, want jane and one invitation", got)
		}
		md := FormatPendingMembersMarkdown(got)
		if !strings.Contains(md, "Jane (@jane)") || !strings.Contains(md, "group.group_member_approve") {
			t.Errorf("Markdown = %s, want the member and the approval hint", md)
		}
	case BillableMembershipsOutput:
		if len(got.Memberships) != 1 || got.Memberships[0].SourceID != 8 || got.Memberships[0].AccessLevel == nil {
			t.Errorf("memberships = %+v, want the one held through group 8", got)
		}
	case toolutil.VoidOutput:
		if got.Status != "success" || got.Message == "" {
			t.Errorf("answer = %+v, want a success naming what changed", got)
		}
	default:
		t.Errorf("answer = %T, want a type this test holds", out)
	}
}

// TestMemberApprovals_Lists_Page_ReachesTheQuery holds the pending members
// and a billable member's indirect memberships to the page and page size
// they were asked for.
func TestMemberApprovals_Lists_Page_ReachesTheQuery(t *testing.T) {
	page := toolutil.PaginationInput{Page: 3, PerPage: 40}
	tests := []struct {
		name string
		path string
		call func(*gitlabclient.Client) error
	}{
		{name: "pending members", path: "/api/v4/groups/g/pending_members", call: func(c *gitlabclient.Client) error {
			_, err := ListPending(t.Context(), c, PendingListInput{GroupID: "g", PaginationInput: page})
			return err
		}},
		{name: "billable indirect memberships", path: "/api/v4/groups/g/billable_members/5/indirect", call: func(c *gitlabclient.Client) error {
			_, err := ListBillableIndirect(t.Context(), c, BillableIndirectInput{GroupID: "g", UserID: 5, PaginationInput: page})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var path, gotPage, gotPerPage string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path, gotPage, gotPerPage = r.URL.Path, r.URL.Query().Get("page"), r.URL.Query().Get("per_page")
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))
			if err := tt.call(client); err != nil {
				t.Fatalf("list error: %v", err)
			}
			if path != tt.path || gotPage != "3" || gotPerPage != "40" {
				t.Errorf("request = %s page %q per_page %q, want %s page 3 of 40", path, gotPage, gotPerPage, tt.path)
			}
		})
	}
}

// TestMemberApprovals_Refusals holds every action to refusing an incomplete
// input before any request.
func TestMemberApprovals_Refusals(t *testing.T) {
	tests := []struct {
		name string
		want string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "override without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SetOverride(ctx, c, OverrideInput{UserID: 5})
			return err
		}},
		{name: "override without user", want: "user_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := RemoveOverride(ctx, c, OverrideInput{GroupID: "g"})
			return err
		}},
		{name: "approve without member", want: "member_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Approve(ctx, c, ApproveInput{GroupID: "g"})
			return err
		}},
		{name: "approve all without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ApproveAll(ctx, c, ApproveAllInput{})
			return err
		}},
		{name: "state without user", want: "user_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateState(ctx, c, StateUpdateInput{GroupID: "g", State: "active"})
			return err
		}},
		{name: "state of another value", want: "awaiting or active", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateState(ctx, c, StateUpdateInput{GroupID: "g", UserID: 5, State: "blocked"})
			return err
		}},
		{name: "pending without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListPending(ctx, c, PendingListInput{})
			return err
		}},
		{name: "indirect without user", want: "user_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListBillableIndirect(ctx, c, BillableIndirectInput{GroupID: "g"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestMemberApprovals_GitLabRefusals holds each refusal GitLab answers to the
// hint that names its usual cause.
func TestMemberApprovals_GitLabRefusals(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
		call   func(context.Context, *gitlabclient.Client) error
	}{
		{name: "override of a member not synced", status: http.StatusForbidden, want: "LDAP group link", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SetOverride(ctx, c, OverrideInput{GroupID: "g", UserID: 5})
			return err
		}},
		{name: "override of a user who is no member", status: http.StatusNotFound, want: "LDAP group link", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := RemoveOverride(ctx, c, OverrideInput{GroupID: "g", UserID: 5})
			return err
		}},
		{name: "override refused otherwise", status: http.StatusInternalServerError, want: "group_member_override_remove", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := RemoveOverride(ctx, c, OverrideInput{GroupID: "g", UserID: 5})
			return err
		}},
		{name: "override with an undecodable capture", status: http.StatusOK, body: `{"id":5,"override":"yes"}`, want: "group_member_override_set", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SetOverride(ctx, c, OverrideInput{GroupID: "g", UserID: 5})
			return err
		}},
		{name: "approve in a subgroup", status: http.StatusBadRequest, want: "top-level group", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Approve(ctx, c, ApproveInput{GroupID: "g/sub", MemberID: 9})
			return err
		}},
		{name: "approve a membership not awaiting", status: http.StatusBadRequest, body: `{"message":"400 Bad request - No memberships found"}`, want: "nothing was changed; list those awaiting approval with group.group_pending_member_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Approve(ctx, c, ApproveInput{GroupID: "g", MemberID: 9})
			return err
		}},
		{name: "approve in a missing group", status: http.StatusNotFound, want: "top-level group", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Approve(ctx, c, ApproveInput{GroupID: "g", MemberID: 9})
			return err
		}},
		{name: "approve all without the role", status: http.StatusForbidden, want: "needs the Owner role", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ApproveAll(ctx, c, ApproveAllInput{GroupID: "g"})
			return err
		}},
		{name: "approve all refused otherwise", status: http.StatusInternalServerError, want: "group_member_approve_all", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ApproveAll(ctx, c, ApproveAllInput{GroupID: "g"})
			return err
		}},
		{name: "state refused", status: http.StatusUnprocessableEntity, want: "top-level group", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateState(ctx, c, StateUpdateInput{GroupID: "g", UserID: 5, State: "active"})
			return err
		}},
		{name: "pending in a subgroup", status: http.StatusBadRequest, want: "top-level group", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListPending(ctx, c, PendingListInput{GroupID: "g/sub"})
			return err
		}},
		{name: "pending without the role", status: http.StatusForbidden, want: "needs the Owner role", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListPending(ctx, c, PendingListInput{GroupID: "g"})
			return err
		}},
		{name: "indirect in a subgroup", status: http.StatusBadRequest, want: "top-level group", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListBillableIndirect(ctx, c, BillableIndirectInput{GroupID: "g/sub", UserID: 5})
			return err
		}},
		{name: "indirect without the role", status: http.StatusForbidden, want: "needs the Owner role", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListBillableIndirect(ctx, c, BillableIndirectInput{GroupID: "g", UserID: 5})
			return err
		}},
		{name: "pending of a missing group", status: http.StatusNotFound, want: "group.get", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListPending(ctx, c, PendingListInput{GroupID: "g"})
			return err
		}},
		{name: "indirect of a user not billable", status: http.StatusNotFound, want: "group.group_billable_members_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListBillableIndirect(ctx, c, BillableIndirectInput{GroupID: "g", UserID: 5})
			return err
		}},
		{name: "indirect refused otherwise", status: http.StatusInternalServerError, want: "group_billable_member_indirect_list", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListBillableIndirect(ctx, c, BillableIndirectInput{GroupID: "g", UserID: 5})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := tt.body
			if body == "" {
				body = `{"message":"refused"}`
			}
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, body)
			}))
			if err := tt.call(t.Context(), client); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// TestMemberApprovals_PathThatCannotBeBuilt_ReturnsTheError verifies the one
// failure before anything is sent: a request client-go cannot build.
func TestMemberApprovals_PathThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	const path = "groups/%zz/members"
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := doOverride(t.Context(), client, http.MethodPost, path); err == nil {
		t.Error("doOverride() error = nil, want the error of the request that cannot be built")
	}
	if err := sendNoContent(t.Context(), client, "group_member_approve", http.MethodPut, path, nil); err == nil || !strings.Contains(err.Error(), "group_member_approve") {
		t.Errorf("sendNoContent() error = %v, want one naming the operation", err)
	}
}

// TestMemberApprovals_ListRequestNotBuilt_EndsTheListing verifies a request
// the client refuses to build ends each listing with that error under its own
// operation, the listing's one request being the refused one.
func TestMemberApprovals_ListRequestNotBuilt_EndsTheListing(t *testing.T) {
	tests := []struct {
		op, path string
		call     func(context.Context, *gitlabclient.Client) error
	}{
		{op: "group_pending_member_list", path: "/api/v4/groups/g/pending_members", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListPending(ctx, c, PendingListInput{GroupID: "g"})
			return err
		}},
		{op: "group_billable_member_indirect_list", path: "/api/v4/groups/g/billable_members/5/indirect", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListBillableIndirect(ctx, c, BillableIndirectInput{GroupID: "g", UserID: 5})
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

// TestMemberApprovals_CarriesTheCallersContext holds every action to sending
// its request with the caller's context, and nothing under one that ended.
func TestMemberApprovals_CarriesTheCallersContext(t *testing.T) {
	calls := map[string]func(context.Context, *gitlabclient.Client) error{
		"override set": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := SetOverride(ctx, c, OverrideInput{GroupID: "g", UserID: 5})
			return err
		},
		"approve": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := Approve(ctx, c, ApproveInput{GroupID: "g", MemberID: 9})
			return err
		},
		"approve all": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ApproveAll(ctx, c, ApproveAllInput{GroupID: "g"})
			return err
		},
		"state": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := UpdateState(ctx, c, StateUpdateInput{GroupID: "g", UserID: 5, State: "active"})
			return err
		},
		"pending": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListPending(ctx, c, PendingListInput{GroupID: "g"})
			return err
		},
		"indirect": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListBillableIndirect(ctx, c, BillableIndirectInput{GroupID: "g", UserID: 5})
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
	if md := FormatPendingMembersMarkdown(PendingMembersOutput{}); !strings.Contains(md, "No pending members") {
		t.Errorf("empty Markdown = %s, want it to say there are none", md)
	}
}
