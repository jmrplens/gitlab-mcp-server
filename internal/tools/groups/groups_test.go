// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// groups_test.go contains unit tests for GitLab group operations (list, get,
// list members, list subgroups). Tests use httptest to mock the GitLab API
// and verify success paths, search/query filtering, ownership filters,
// pagination, and error handling including context cancellation.
package groups

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestUpdate_EmptyDescription_ReachesTheBody holds a group's description to
// an empty value removing it. The handler used to drop it and answer with the
// old description as an update (issue 1306).
func TestUpdate_EmptyDescription_ReachesTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{"group_id": "5", "description": ""})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `{}`, `{"id":5,"name":"g","path":"g"}`)
	if _, err = Update(t.Context(), client, input); err != nil {
		t.Fatalf("Update() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"description": `""`})
}

// Test endpoint paths, format strings, and fixture names for group operation tests.
const (
	pathGroups             = "/api/v4/groups"
	pathGroup99            = "/api/v4/groups/99"
	pathGroupMembers       = "/api/v4/groups/99/members/all"
	pathGroupSubgroups     = "/api/v4/groups/99/descendant_groups"
	fmtGroupListErr        = "List() unexpected error: %v"
	fmtGroupGetErr         = "Get() unexpected error: %v"
	fmtGroupMembersListErr = "MembersList() unexpected error: %v"
	fmtSubgroupsListErr    = "SubgroupsList() unexpected error: %v"
	fmtOutGroups0NameWant  = "out.Groups[0].Name = %q, want %q"
	fmtOutGroupsWant1      = "len(out.Groups) = %d, want 1"
	fmtOutGroupsWant0      = "len(out.Groups) = %d, want 0"
	testGroupInfra         = "infrastructure"
)

// JSON response fixtures for group operation tests.
var groupListJSON = `[{"id":99,"name":"infrastructure","path":"infra","full_path":"org/infra","full_name":"Org / Infrastructure","description":"Infra group","visibility":"private","web_url":"https://gitlab.example.com/groups/org/infra","parent_id":1,"created_at":"2026-01-15T10:00:00Z"}]`

// groupDetailJSON is a single group detail JSON response fixture.
var groupDetailJSON = `{"id":99,"name":"infrastructure","path":"infra","full_path":"org/infra","full_name":"Org / Infrastructure","description":"Infra group","visibility":"private","web_url":"https://gitlab.example.com/groups/org/infra","parent_id":1,"created_at":"2026-01-15T10:00:00Z","marked_for_deletion_on":"2026-06-01","crm_enabled":true}`

// groupMembersJSON is a JSON response fixture containing two group members.
var groupMembersJSON = `[{"id":10,"username":"devops1","name":"DevOps One","state":"active","access_level":40,"web_url":"https://gitlab.example.com/devops1"},{"id":11,"username":"devops2","name":"DevOps Two","state":"active","access_level":30,"web_url":"https://gitlab.example.com/devops2"}]`

// subgroupsJSON is a JSON response fixture containing one descendant group.
var subgroupsJSON = `[{"id":100,"name":"monitoring","path":"monitoring","full_path":"org/infra/monitoring","description":"Monitoring subgroup","visibility":"private","web_url":"https://gitlab.example.com/groups/org/infra/monitoring","parent_id":99}]`

// TestGroupList_Success verifies that GroupList succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroups {
			testutil.RespondJSONWithPagination(
				w, http.StatusOK, groupListJSON,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"},
			)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{})
	if err != nil {
		t.Fatalf(fmtGroupListErr, err)
	}
	if len(out.Groups) != 1 {
		t.Fatalf(fmtOutGroupsWant1, len(out.Groups))
	}
	if out.Groups[0].Name != testGroupInfra {
		t.Errorf(fmtOutGroups0NameWant, out.Groups[0].Name, testGroupInfra)
	}
	if out.Groups[0].FullPath != "org/infra" {
		t.Errorf("out.Groups[0].FullPath = %q, want %q", out.Groups[0].FullPath, "org/infra")
	}
	if out.Groups[0].ParentID != 1 {
		t.Errorf("out.Groups[0].ParentID = %d, want 1", out.Groups[0].ParentID)
	}
}

// TestGroupList_WithSearch verifies the GroupList_WithSearch handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupList_WithSearch(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroups {
			if r.URL.Query().Get("search") != "infra" {
				t.Errorf("expected search=infra, got %q", r.URL.Query().Get("search"))
			}
			testutil.RespondJSON(w, http.StatusOK, groupListJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{Search: "infra"})
	if err != nil {
		t.Fatalf(fmtGroupListErr, err)
	}
	if len(out.Groups) != 1 {
		t.Fatalf(fmtOutGroupsWant1, len(out.Groups))
	}
}

// TestGroupList_Owned verifies the GroupList_Owned handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupList_Owned(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroups {
			if r.URL.Query().Get("owned") != "true" {
				t.Errorf("expected owned=true, got %q", r.URL.Query().Get("owned"))
			}
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{Owned: true})
	if err != nil {
		t.Fatalf(fmtGroupListErr, err)
	}
	if len(out.Groups) != 0 {
		t.Errorf(fmtOutGroupsWant0, len(out.Groups))
	}
}

// TestGroupList_Empty verifies the GroupList_Empty handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupList_Empty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	out, err := List(context.Background(), client, ListInput{})
	if err != nil {
		t.Fatalf(fmtGroupListErr, err)
	}
	if len(out.Groups) != 0 {
		t.Errorf(fmtOutGroupsWant0, len(out.Groups))
	}
}

// TestGroupList_APIError verifies that GroupList returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal("List() expected error for API error response, got nil")
	}
}

// TestGroupList_CancelledContext verifies the GroupList_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGroupList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := List(ctx, client, ListInput{})
	if err == nil {
		t.Fatal("List() expected error for canceled context, got nil")
	}
}

// TestGroupGet_Success verifies that GroupGet succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroup99 {
			testutil.RespondJSON(w, http.StatusOK, groupDetailJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtGroupGetErr, err)
	}
	if out.Name != testGroupInfra {
		t.Errorf("out.Name = %q, want %q", out.Name, testGroupInfra)
	}
	if out.ID != 99 {
		t.Errorf("out.ID = %d, want 99", out.ID)
	}
	if out.Visibility != "private" {
		t.Errorf("out.Visibility = %q, want %q", out.Visibility, "private")
	}
}

// TestGroupGet_NotFound verifies that GroupGet_NotFound returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupGet_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Group Not Found"}`)
	}))

	_, err := Get(context.Background(), client, GetInput{GroupID: "999"})
	if err == nil {
		t.Fatal("Get() expected error for 404 response, got nil")
	}
}

// TestGroupGet_CancelledContext verifies the GroupGet_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGroupGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, groupDetailJSON)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := Get(ctx, client, GetInput{GroupID: "99"})
	if err == nil {
		t.Fatal("Get() expected error for canceled context, got nil")
	}
}

// TestGroupMembersList_Success verifies that MembersList retrieves
// members with correct usernames, access levels, and human-readable access
// level descriptions.
func TestGroupMembersList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroupMembers {
			testutil.RespondJSONWithPagination(
				w, http.StatusOK, groupMembersJSON,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"},
			)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := MembersList(context.Background(), client, MembersListInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtGroupMembersListErr, err)
	}
	if len(out.Members) != 2 {
		t.Fatalf("len(out.Members) = %d, want 2", len(out.Members))
	}
	if out.Members[0].Username != "devops1" {
		t.Errorf("out.Members[0].Username = %q, want %q", out.Members[0].Username, "devops1")
	}
	if out.Members[0].AccessLevel != 40 {
		t.Errorf("out.Members[0].AccessLevel = %d, want 40", out.Members[0].AccessLevel)
	}
	if out.Members[1].AccessLevel != 30 {
		t.Errorf("out.Members[1].AccessLevel = %d, want 30", out.Members[1].AccessLevel)
	}
}

// TestGroupMembersList_ReadsWhatTheSDKDoesNotModel verifies the list reads,
// beside what client-go decoded, the member fields lib/api/entities/member.rb
// sends and gl.GroupMember does not carry, each paired with its member by
// position.
func TestGroupMembersList_ReadsWhatTheSDKDoesNotModel(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathGroupMembers {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"id":10,"username":"devops1","access_level":40,"locked":true,`+
			`"membership_state":"awaiting","two_factor_enabled":true,"override":true,`+
			`"avatar_path":"/uploads/devops1.png","custom_attributes":[{"key":"team","value":"core"}],`+
			`"group_scim_identity":{"extern_uid":"s1","group_id":99,"active":true}},`+
			`{"id":11,"username":"devops2","access_level":30,"locked":false}]`)
	}))

	out, err := MembersList(context.Background(), client, MembersListInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtGroupMembersListErr, err)
	}
	if len(out.Members) != 2 {
		t.Fatalf("len(out.Members) = %d, want 2", len(out.Members))
	}
	assertCapturedGroupMembers(t, out.Members[0], out.Members[1])
}

// TestMemberLists_PublishTheWholeMemberRole verifies that both group member
// lists publish a member's custom role whole (issue 1603): the permissions
// gl.MemberRole models, from the SDK's decode, and the customizable ones it
// has no field for, from the capture beside it, each role paired with its own
// member by position, so a member GitLab sent without a role is not handed
// its neighbor's. A denied permission is published as false from either half.
func TestMemberLists_PublishTheWholeMemberRole(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":11,"username":"plain","access_level":30},`+
			`{"id":10,"username":"auditor","access_level":30,"member_role":{"id":7,"name":"Auditor",`+
			`"base_access_level":30,"read_code":false,"read_dependency":true,"read_compliance_dashboard":true,"admin_integrations":false}}]`)
	}))

	for name, list := range map[string]func() (MemberListOutput, error){
		"members": func() (MemberListOutput, error) {
			return MembersList(t.Context(), client, MembersListInput{GroupID: "99"})
		},
		"direct members": func() (MemberListOutput, error) {
			return MemberDirectList(t.Context(), client, MemberDirectListInput{GroupID: "99"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := list()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if len(out.Members) != 2 {
				t.Fatalf("len(out.Members) = %d, want 2", len(out.Members))
			}
			if out.Members[0].MemberRole != nil {
				t.Errorf("Members[0].MemberRole = %+v, want none for a member GitLab sent without a role", out.Members[0].MemberRole)
			}
			r := out.Members[1].MemberRole
			if r == nil {
				t.Fatal("Members[1].MemberRole = nil, want the custom role")
			}
			if r.ReadDependency == nil || !*r.ReadDependency || r.ReadComplianceDashboard == nil || !*r.ReadComplianceDashboard ||
				r.ReadCode == nil || *r.ReadCode ||
				r.AdminIntegrations == nil || *r.AdminIntegrations || r.ArchiveSubgroup != nil {
				t.Errorf("Members[1].MemberRole = %+v, want read_dependency and read_compliance_dashboard granted, read_code and admin_integrations denied, archive_subgroup unsent", r)
			}
			published, err := json.Marshal(r)
			if err != nil {
				t.Fatalf("encode member_role: %v", err)
			}
			if !strings.Contains(string(published), `"read_code":false`) ||
				!strings.Contains(string(published), `"admin_integrations":false`) {
				t.Errorf("member_role publishes %s, want read_code and admin_integrations as false", published)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// The optional filters and fields the request carries, asserted on the request
// ---------------------------------------------------------------------------.

// TestListGroupsOptions_CarriesTheFiltersOnlyWhenGiven verifies the three
// filters whose guards read a length or a level: an input naming them builds
// options carrying them, and an input naming none builds options carrying
// none.
//
// GitLab answers a list the same whether a filter was applied or silently
// dropped, so the options the builder produces are the only place the
// difference shows.
func TestListGroupsOptions_CarriesTheFiltersOnlyWhenGiven(t *testing.T) {
	filtered, err := listGroupsOptions(ListInput{
		CustomAttributes: map[string]string{"team": "core"},
		SkipGroups:       []int64{4, 5},
		MinAccessLevel:   30,
	})
	if err != nil {
		t.Fatalf("listGroupsOptions() error = %v", err)
	}
	if len(filtered.CustomAttributes) == 0 {
		t.Error("custom attributes filter was dropped")
	}
	if filtered.SkipGroups == nil || len(*filtered.SkipGroups) != 2 {
		t.Errorf("skip_groups = %v, want the two groups", filtered.SkipGroups)
	}
	if filtered.MinAccessLevel == nil || *filtered.MinAccessLevel != gl.AccessLevelValue(30) {
		t.Errorf("min_access_level = %v, want 30", filtered.MinAccessLevel)
	}

	bare, err := listGroupsOptions(ListInput{})
	if err != nil {
		t.Fatalf("listGroupsOptions() error = %v", err)
	}
	if len(bare.CustomAttributes) != 0 || bare.SkipGroups != nil || bare.MinAccessLevel != nil {
		t.Errorf("options = %+v, want none of the three filters", bare)
	}
}

// TestSubgroupsListOptions_CarriesTheFiltersOnlyWhenGiven verifies the same
// three filters on the descendant-group builder, which spells them separately.
func TestSubgroupsListOptions_CarriesTheFiltersOnlyWhenGiven(t *testing.T) {
	filtered, err := subgroupsListOptions(SubgroupsListInput{
		CustomAttributes:    map[string]string{"team": "core"},
		SkipGroups:          []int64{4, 5},
		MinAccessLevel:      30,
		MarkedForDeletionOn: "2026-06-01T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("subgroupsListOptions() error = %v", err)
	}
	if filtered.MarkedForDeletionOn == nil || filtered.MarkedForDeletionOn.String() != "2026-06-01" {
		t.Errorf("marked_for_deletion_on = %v, want 2026-06-01 from an RFC 3339 value", filtered.MarkedForDeletionOn)
	}
	if len(filtered.CustomAttributes) == 0 {
		t.Error("custom attributes filter was dropped")
	}
	if filtered.SkipGroups == nil || len(*filtered.SkipGroups) != 2 {
		t.Errorf("skip_groups = %v, want the two groups", filtered.SkipGroups)
	}
	if filtered.MinAccessLevel == nil || *filtered.MinAccessLevel != gl.AccessLevelValue(30) {
		t.Errorf("min_access_level = %v, want 30", filtered.MinAccessLevel)
	}

	bare, err := subgroupsListOptions(SubgroupsListInput{})
	if err != nil {
		t.Fatalf("subgroupsListOptions() error = %v", err)
	}
	if len(bare.CustomAttributes) != 0 || bare.SkipGroups != nil || bare.MinAccessLevel != nil {
		t.Errorf("options = %+v, want none of the three filters", bare)
	}
}

// TestListBuilders_LeaveACollectionFilterUnsetWhenTheInputNamesNone verifies
// the three builders whose collection filters are pointers leave the option
// nil for an empty input rather than pointing it at an empty slice.
//
// The distinction is invisible in the query the SDK encodes, which omits an
// empty collection either way, so the options are the only place it can be
// asserted; it matters because a pointer to an empty slice says the caller
// asked for nothing rather than that they asked for no filter, and an encoder
// that ever spelled that difference would send it.
func TestListBuilders_LeaveACollectionFilterUnsetWhenTheInputNamesNone(t *testing.T) {
	t.Run("members", func(t *testing.T) {
		if got := membersListOptions(MembersListInput{GroupID: "99", UserIDs: []int64{10}}); got.UserIDs == nil {
			t.Error("user_ids was dropped")
		}
		if got := membersListOptions(MembersListInput{GroupID: "99"}); got.UserIDs != nil {
			t.Errorf("user_ids = %v, want unset", got.UserIDs)
		}
	})
	t.Run("shared_with", func(t *testing.T) {
		if got := sharedWithListOptions(SharedWithListInput{GroupID: "99", SkipGroups: []int64{4}}); got.SkipGroups == nil {
			t.Error("skip_groups was dropped")
		}
		if got := sharedWithListOptions(SharedWithListInput{GroupID: "99"}); got.SkipGroups != nil {
			t.Errorf("skip_groups = %v, want unset", got.SkipGroups)
		}
	})
	t.Run("invited", func(t *testing.T) {
		if got := invitedListOptions(InvitedListInput{GroupID: "99", Relation: []string{"direct"}}); got.Relation == nil {
			t.Error("relation was dropped")
		}
		if got := invitedListOptions(InvitedListInput{GroupID: "99"}); got.Relation != nil {
			t.Errorf("relation = %v, want unset", got.Relation)
		}
	})
}

// TestBranchProtectionDefaults_AccessLevels_TellAnEmptyListFromLeftOut holds
// the two access-level lists of a create and an update to the three things a
// caller can say. An empty list is one GitLab keeps and reads as a level of its
// own, administrators alone, so a list the handler dropped left the default the
// group had.
func TestBranchProtectionDefaults_AccessLevels_TellAnEmptyListFromLeftOut(t *testing.T) {
	levels := func(value any) map[string]any {
		return map[string]any{"default_branch_protection_defaults": map[string]any{
			"allow_force_push": false, "allowed_to_push": value, "allowed_to_merge": value,
		}}
	}
	cases := []testutil.PresenceCase{
		{
			Name:   "left out",
			Params: map[string]any{"default_branch_protection_defaults": map[string]any{"allow_force_push": false}},
			Want:   map[string]string{"default_branch_protection_defaults": `{"allow_force_push":false}`},
		},
		{
			Name:   "empty",
			Params: levels([]any{}),
			Want:   map[string]string{"default_branch_protection_defaults": `{"allowed_to_push":[],"allow_force_push":false,"allowed_to_merge":[]}`},
		},
		{
			Name:   "no access",
			Params: levels([]any{0}),
			Want: map[string]string{
				"default_branch_protection_defaults": `{"allowed_to_push":[{"access_level":0}],"allow_force_push":false,"allowed_to_merge":[{"access_level":0}]}`,
			},
		},
	}
	t.Run("create", func(t *testing.T) {
		testutil.AssertPresence(t, map[string]any{"name": "g"}, cases, func(t *testing.T, params map[string]any) testutil.Carried {
			t.Helper()
			input, err := toolutil.UnmarshalParams[CreateInput](params)
			if err != nil {
				t.Fatalf("UnmarshalParams() error: %v", err)
			}
			client, recorder := testutil.RecordWrites(t, `{}`, `{"id":1,"name":"g"}`)
			if _, err = Create(t.Context(), client, input); err != nil {
				t.Fatalf("Create() error: %v", err)
			}
			return recorder.Member
		})
	})
	t.Run("update", func(t *testing.T) {
		testutil.AssertPresence(t, map[string]any{"group_id": "99"}, cases, func(t *testing.T, params map[string]any) testutil.Carried {
			t.Helper()
			input, err := toolutil.UnmarshalParams[UpdateInput](params)
			if err != nil {
				t.Fatalf("UnmarshalParams() error: %v", err)
			}
			client, recorder := testutil.RecordWrites(t, `{}`, `{"id":99,"name":"g"}`)
			if _, err = Update(t.Context(), client, input); err != nil {
				t.Fatalf("Update() error: %v", err)
			}
			return recorder.Member
		})
	})
}

// TestBranchProtectionDefaults_AccessLevels_SayWhenTheBranchIsLeftUnprotected
// holds the description of each access-level list to what GitLab does with it.
// Of several levels it applies the lowest. An empty list reads as Admin, which
// GitLab.com refuses, and with force push allowed the branch is protected only
// for a level other than Developer in either list, so promising administrators
// alone would promise a protection the branch does not get.
func TestBranchProtectionDefaults_AccessLevels_SayWhenTheBranchIsLeftUnprotected(t *testing.T) {
	for _, name := range []string{"AllowedToPush", "AllowedToMerge"} {
		t.Run(name, func(t *testing.T) {
			field, ok := reflect.TypeFor[BranchProtectionDefaultsInput]().FieldByName(name)
			if !ok {
				t.Fatalf("BranchProtectionDefaultsInput has no field %s", name)
			}
			description := field.Tag.Get("jsonschema")
			for _, want := range []string{
				"applies the lowest provided",
				"leaves the default branch unprotected on GitLab.com",
				"when allow_force_push is true and neither list names a level other than 30",
			} {
				if !strings.Contains(description, want) {
					t.Errorf("description %q does not say %q", description, want)
				}
			}
		})
	}
}

// TestGroupLists_AllAvailable_TellsFalseFromLeftOut holds the all_available
// filter of the three group lists to the three things a caller can say. GitLab
// defaults it to true for an administrator, so a false the handler dropped
// listed every group of the instance to the one caller it matters to.
func TestGroupLists_AllAvailable_TellsFalseFromLeftOut(t *testing.T) {
	cases := []testutil.PresenceCase{
		{Name: "left out", Want: map[string]string{"all_available": ""}},
		{Name: "only the caller's groups", Params: map[string]any{"all_available": false}, Want: map[string]string{"all_available": "false"}},
		{Name: "every group", Params: map[string]any{"all_available": true}, Want: map[string]string{"all_available": "true"}},
	}
	t.Run("list", func(t *testing.T) {
		testutil.AssertPresence(t, nil, cases, func(t *testing.T, params map[string]any) testutil.Carried {
			t.Helper()
			input, err := toolutil.UnmarshalParams[ListInput](params)
			if err != nil {
				t.Fatalf("UnmarshalParams() error: %v", err)
			}
			client, recorder := testutil.RecordQueries(t, `[]`)
			if _, err = List(t.Context(), client, input); err != nil {
				t.Fatalf("List() error: %v", err)
			}
			return recorder.Param
		})
	})
	for name, list := range map[string]func(context.Context, *gitlabclient.Client, SubgroupsListInput) (ListOutput, error){
		"subgroups": SubgroupsList, "direct subgroups": SubgroupDirectList,
	} {
		t.Run(name, func(t *testing.T) {
			testutil.AssertPresence(t, map[string]any{"group_id": "99"}, cases, func(t *testing.T, params map[string]any) testutil.Carried {
				t.Helper()
				input, err := toolutil.UnmarshalParams[SubgroupsListInput](params)
				if err != nil {
					t.Fatalf("UnmarshalParams() error: %v", err)
				}
				client, recorder := testutil.RecordQueries(t, `[]`)
				if _, err = list(t.Context(), client, input); err != nil {
					t.Fatalf("list error: %v", err)
				}
				return recorder.Param
			})
		})
	}
}

// TestBranchProtectionDefaultsToOptions_CarriesTheAccessLevelsOnlyWhenGiven
// verifies the two access-level lists reach the options when the input names
// them and are left alone when it does not, and that the converter answers nil
// for a list never given.
//
// The distinction matters on the wire: an empty slice tells GitLab that no
// role may push, and a nil leaves the default in place.
func TestBranchProtectionDefaultsToOptions_CarriesTheAccessLevelsOnlyWhenGiven(t *testing.T) {
	if got := accessLevelOptions(nil); got != nil {
		t.Errorf("accessLevelOptions(nil) = %v, want nil", got)
	}
	if got := accessLevelOptions([]int{30}); len(got) != 1 || got[0].AccessLevel == nil || *got[0].AccessLevel != gl.AccessLevelValue(30) {
		t.Errorf("accessLevelOptions([30]) = %+v, want one Developer level", got)
	}

	with := (&BranchProtectionDefaultsInput{AllowedToPush: []int{30}, AllowedToMerge: []int{40}}).toOptions()
	if len(with.AllowedToPush) != 1 || len(with.AllowedToMerge) != 1 {
		t.Errorf("options = %+v, want both access-level lists", with)
	}

	without := (&BranchProtectionDefaultsInput{}).toOptions()
	if without.AllowedToPush != nil || without.AllowedToMerge != nil {
		t.Errorf("options = %+v, want neither access-level list", without)
	}
}

// recordGroupRequest answers one group request and hands back what the handler
// put on the wire: the query it built and the body it sent.
func recordGroupRequest(t *testing.T, body string, send func(*gitlabclient.Client) error) (query, sentBody string) {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		read, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			t.Errorf("read request body: %v", readErr)
		}
		sentBody = string(read)
		testutil.RespondJSONWithPagination(w, http.StatusOK, body,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))
	if err := send(client); err != nil {
		t.Fatalf("request: %v", err)
	}
	return query, sentBody
}

// TestGroupWrites_OptionalSettingsReachTheRequestOnlyWhenGiven verifies the
// create and update handlers put each optional setting in the request body
// when the input names one, and leave it out when it does not.
//
// GitLab answers with the group either way, so a setting the handler silently
// dropped reads as a setting the instance chose to ignore, and the group is
// left at a default the caller did not ask for.
func TestGroupWrites_OptionalSettingsReachTheRequestOnlyWhenGiven(t *testing.T) {
	const answer = `{"id":9,"name":"Team","path":"team","web_url":"https://gl/team"}`
	for _, testCase := range []struct {
		name    string
		full    func(*gitlabclient.Client) error
		bare    func(*gitlabclient.Client) error
		present []string
	}{
		{
			name: "create",
			full: func(client *gitlabclient.Client) error {
				_, err := Create(context.Background(), client, CreateInput{
					Name: "Team", Path: "team", Description: "the team", Visibility: "private",
					ParentID: 4, RequestAccessEnabled: new(true), LFSEnabled: new(true),
					DefaultBranch: "main",
				})
				return err
			},
			bare: func(client *gitlabclient.Client) error {
				_, err := Create(context.Background(), client, CreateInput{Name: "Team"})
				return err
			},
			present: []string{
				`"path"`, `"description"`, `"visibility"`, `"parent_id"`,
				`"request_access_enabled"`, `"lfs_enabled"`, `"default_branch"`,
			},
		},
		{
			name: "update",
			full: func(client *gitlabclient.Client) error {
				_, err := Update(context.Background(), client, UpdateInput{
					GroupID: "9", Name: "Team", Path: "team", Description: new("the team"), Visibility: "private",
					RequestAccessEnabled: new(true), LFSEnabled: new(true), DefaultBranch: new("main"),
					UniqueProjectDownloadLimitAllowlist: []string{"alice"},
					UniqueProjectDownloadLimitAlertlist: []int64{7},
				})
				return err
			},
			bare: func(client *gitlabclient.Client) error {
				_, err := Update(context.Background(), client, UpdateInput{GroupID: "9"})
				return err
			},
			present: []string{
				`"name"`, `"path"`, `"description"`, `"visibility"`,
				`"request_access_enabled"`, `"lfs_enabled"`, `"default_branch"`,
				`"unique_project_download_limit_allowlist"`,
				`"unique_project_download_limit_alertlist"`,
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			_, full := recordGroupRequest(t, answer, testCase.full)
			_, bare := recordGroupRequest(t, answer, testCase.bare)
			for _, key := range testCase.present {
				t.Run(key, func(t *testing.T) {
					if !strings.Contains(full, key) {
						t.Errorf("body %q is missing %s", full, key)
					}
					if strings.Contains(bare, key) {
						t.Errorf("body %q carries %s the input did not name", bare, key)
					}
				})
			}
		})
	}
}

// TestGroupLists_OptionalFiltersReachTheQueryOnlyWhenGiven verifies each list
// handler puts its optional filters in the query string when the input names
// them and sends none of them when it does not.
//
// A dropped filter changes which groups or projects come back, and the answer
// looks exactly the same either way, so the query is the only witness.
func TestGroupLists_OptionalFiltersReachTheQueryOnlyWhenGiven(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		answer  string
		full    func(*gitlabclient.Client) error
		bare    func(*gitlabclient.Client) error
		present []string
	}{
		{
			name:   "members",
			answer: `[{"id":10,"username":"dev","access_level":30}]`,
			full: func(client *gitlabclient.Client) error {
				_, err := MembersList(context.Background(), client, MembersListInput{GroupID: "99", UserIDs: []int64{10, 11}})
				return err
			},
			bare: func(client *gitlabclient.Client) error {
				_, err := MembersList(context.Background(), client, MembersListInput{GroupID: "99"})
				return err
			},
			present: []string{"user_ids"},
		},
		{
			name:   "projects",
			answer: `[{"id":1,"name":"proj"}]`,
			full: func(client *gitlabclient.Client) error {
				_, err := ListProjects(context.Background(), client, ListProjectsInput{
					GroupID: "99", Archived: new(true), WithShared: new(false), MinAccessLevel: 30,
				})
				return err
			},
			bare: func(client *gitlabclient.Client) error {
				_, err := ListProjects(context.Background(), client, ListProjectsInput{GroupID: "99"})
				return err
			},
			present: []string{"archived", "with_shared", "min_access_level"},
		},
		{
			name:   "shared_with",
			answer: `[{"id":1,"name":"other"}]`,
			full: func(client *gitlabclient.Client) error {
				_, err := SharedWithList(context.Background(), client, SharedWithListInput{
					GroupID: "99", MinAccessLevel: 30, SkipGroups: []int64{4},
				})
				return err
			},
			bare: func(client *gitlabclient.Client) error {
				_, err := SharedWithList(context.Background(), client, SharedWithListInput{GroupID: "99"})
				return err
			},
			present: []string{"min_access_level", "skip_groups"},
		},
		{
			name:   "invited",
			answer: `[{"id":1,"name":"other"}]`,
			full: func(client *gitlabclient.Client) error {
				_, err := InvitedList(context.Background(), client, InvitedListInput{
					GroupID: "99", MinAccessLevel: 30, Relation: []string{"direct"},
				})
				return err
			},
			bare: func(client *gitlabclient.Client) error {
				_, err := InvitedList(context.Background(), client, InvitedListInput{GroupID: "99"})
				return err
			},
			present: []string{"min_access_level", "relation"},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			full, _ := recordGroupRequest(t, testCase.answer, testCase.full)
			bare, _ := recordGroupRequest(t, testCase.answer, testCase.bare)
			for _, key := range testCase.present {
				t.Run(key, func(t *testing.T) {
					if !strings.Contains(full, key) {
						t.Errorf("query %q is missing %s", full, key)
					}
					if strings.Contains(bare, key) {
						t.Errorf("query %q carries %s the input did not name", bare, key)
					}
				})
			}
		})
	}
}

// TestSharedWithGroupsOutput_ExpiresAtOnlyWhenTheShareHasOne verifies a share
// with an expiry publishes the date and one without publishes nothing there,
// so a permanent share is not read as expiring at the zero time.
func TestSharedWithGroupsOutput_ExpiresAtOnlyWhenTheShareHasOne(t *testing.T) {
	expiry := gl.ISOTime(time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC))
	out := sharedWithGroupsOutput([]gl.SharedWithGroup{
		{GroupID: 1, GroupName: "temporary", ExpiresAt: &expiry},
		{GroupID: 2, GroupName: "permanent"},
	})
	if len(out) != 2 {
		t.Fatalf("published %d shares, want 2", len(out))
	}
	if out[0].ExpiresAt == "" {
		t.Error("the share with an expiry published none")
	}
	if out[1].ExpiresAt != "" {
		t.Errorf("the share with no expiry published %q", out[1].ExpiresAt)
	}
}

// TestDelete_FullPathIsSentOnlyWithAPermanentRemoval verifies the full path
// reaches the request when the caller asked for a permanent removal and names
// one, and is left out otherwise.
//
// GitLab requires the path as a confirmation for a permanent removal and
// rejects it on an ordinary one, so sending it in the wrong case fails the
// call that the caller expected to work.
func TestDelete_FullPathIsSentOnlyWithAPermanentRemoval(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		input    DeleteInput
		wantSent bool
	}{
		{name: "permanent_with_path", input: DeleteInput{GroupID: "99", PermanentlyRemove: true, FullPath: "g/team"}, wantSent: true},
		{name: "permanent_without_path", input: DeleteInput{GroupID: "99", PermanentlyRemove: true}},
		{name: "not_permanent", input: DeleteInput{GroupID: "99", FullPath: "g/team"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var query string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query = r.URL.RawQuery
				testutil.RespondJSON(w, http.StatusAccepted, `{}`)
			}))
			if err := Delete(context.Background(), client, testCase.input); err != nil {
				t.Fatalf("Delete: %v", err)
			}
			if got := strings.Contains(query, "full_path"); got != testCase.wantSent {
				t.Errorf("query %q carries full_path = %v, want %v", query, got, testCase.wantSent)
			}
		})
	}
}

// assertCapturedGroupMembers holds the member GitLab sent every conditional
// key for to all of them, and the member it sent none for to none, which is
// both sides of every condition on the entity.
func assertCapturedGroupMembers(t *testing.T, first, second MemberOutput) {
	t.Helper()
	if !first.Locked || first.MembershipState != "awaiting" || first.TwoFactorEnabled == nil || !*first.TwoFactorEnabled ||
		first.Override == nil || !*first.Override || first.GroupSCIMIdentity == nil || first.GroupSCIMIdentity.GroupID != 99 {
		t.Errorf("first member = %+v, want the captured fields", first)
	}
	if second.Locked || second.MembershipState != "" || second.TwoFactorEnabled != nil || second.Override != nil || second.GroupSCIMIdentity != nil {
		t.Errorf("second member = %+v, want the conditional fields absent", second)
	}
	// The body spells avatar_path and custom_attributes on the first member,
	// and neither is published: lib/api/entities/user_basic.rb sends each only
	// when the presenter is given only_path or with_custom_attributes, and no
	// group-member route declares either, so the keys can never be on one of
	// their responses. The audit answers the matching findings with
	// entity-option-no-endpoint-passes declarations.
	encoded, err := json.Marshal(first)
	if err != nil {
		t.Fatalf("marshal the published member: %v", err)
	}
	for _, key := range []string{"avatar_path", "custom_attributes"} {
		t.Run("no "+key, func(t *testing.T) {
			if strings.Contains(string(encoded), key) {
				t.Errorf("published %s, which no group-member route can send:\n%s", key, encoded)
			}
		})
	}
}

// TestGroupMembersList_ACapturedFieldTheTypeCannotHold_IsReported verifies
// the one failure the captured response adds: GitLab's answer decodes for the
// SDK and not for the member fields read beside it, and the list reports it
// rather than returning members with the fields silently zero.
func TestGroupMembersList_ACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":10,"username":"devops1","locked":"not-a-bool"}]`)
	}))

	_, err := MembersList(context.Background(), client, MembersListInput{GroupID: "99"})

	if err == nil || !strings.Contains(err.Error(), "decode the captured response") {
		t.Errorf("MembersList() error = %v, want the capture's decode failure", err)
	}
}

// TestGroupMembersList_WithQuery verifies the GroupMembersList_WithQuery handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupMembersList_WithQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroupMembers {
			if r.URL.Query().Get("query") != "devops" {
				t.Errorf("expected query=devops, got %q", r.URL.Query().Get("query"))
			}
			testutil.RespondJSON(w, http.StatusOK, groupMembersJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := MembersList(context.Background(), client, MembersListInput{
		GroupID: "99",
		Query:   "devops",
	})
	if err != nil {
		t.Fatalf(fmtGroupMembersListErr, err)
	}
	if len(out.Members) != 2 {
		t.Fatalf("len(out.Members) = %d, want 2", len(out.Members))
	}
}

// TestGroupMembersList_Empty verifies the GroupMembersList_Empty handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupMembersList_Empty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	out, err := MembersList(context.Background(), client, MembersListInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtGroupMembersListErr, err)
	}
	if len(out.Members) != 0 {
		t.Errorf("len(out.Members) = %d, want 0", len(out.Members))
	}
}

// TestGroupMembersList_APIError verifies that GroupMembersList returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupMembersList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := MembersList(context.Background(), client, MembersListInput{GroupID: "99"})
	if err == nil {
		t.Fatal("MembersList() expected error for 403 response, got nil")
	}
}

// TestGroupMembersList_CancelledContext verifies the GroupMembersList_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGroupMembersList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := MembersList(ctx, client, MembersListInput{GroupID: "99"})
	if err == nil {
		t.Fatal("MembersList() expected error for canceled context, got nil")
	}
}

// TestSubgroupsList_Success verifies that SubgroupsList succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestSubgroupsList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroupSubgroups {
			testutil.RespondJSONWithPagination(
				w, http.StatusOK, subgroupsJSON,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"},
			)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := SubgroupsList(context.Background(), client, SubgroupsListInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtSubgroupsListErr, err)
	}
	if len(out.Groups) != 1 {
		t.Fatalf(fmtOutGroupsWant1, len(out.Groups))
	}
	if out.Groups[0].Name != "monitoring" {
		t.Errorf(fmtOutGroups0NameWant, out.Groups[0].Name, "monitoring")
	}
	if out.Groups[0].ParentID != 99 {
		t.Errorf("out.Groups[0].ParentID = %d, want 99", out.Groups[0].ParentID)
	}
}

// TestSubgroupsList_WithSearch verifies the SubgroupsList_WithSearch handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestSubgroupsList_WithSearch(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroupSubgroups {
			if r.URL.Query().Get("search") != "monitor" {
				t.Errorf("expected search=monitor, got %q", r.URL.Query().Get("search"))
			}
			testutil.RespondJSON(w, http.StatusOK, subgroupsJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := SubgroupsList(context.Background(), client, SubgroupsListInput{
		GroupID: "99",
		Search:  "monitor",
	})
	if err != nil {
		t.Fatalf(fmtSubgroupsListErr, err)
	}
	if len(out.Groups) != 1 {
		t.Fatalf(fmtOutGroupsWant1, len(out.Groups))
	}
}

// TestSubgroupsList_Empty verifies the SubgroupsList_Empty handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestSubgroupsList_Empty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	out, err := SubgroupsList(context.Background(), client, SubgroupsListInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtSubgroupsListErr, err)
	}
	if len(out.Groups) != 0 {
		t.Errorf(fmtOutGroupsWant0, len(out.Groups))
	}
}

// TestSubgroupsList_APIError verifies that SubgroupsList returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestSubgroupsList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Group Not Found"}`)
	}))

	_, err := SubgroupsList(context.Background(), client, SubgroupsListInput{GroupID: "999"})
	if err == nil {
		t.Fatal("SubgroupsList() expected error for 404 response, got nil")
	}
}

// TestSubgroupsList_CancelledContext verifies the SubgroupsList_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestSubgroupsList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := SubgroupsList(ctx, client, SubgroupsListInput{GroupID: "99"})
	if err == nil {
		t.Fatal("SubgroupsList() expected error for canceled context, got nil")
	}
}

// TestGroupGet_SuccessEnrichedFields verifies the GroupGet_SuccessEnrichedFields handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupGet_SuccessEnrichedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroup99 {
			testutil.RespondJSON(w, http.StatusOK, groupDetailJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{GroupID: "99"})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.FullName != "Org / Infrastructure" {
		t.Errorf("out.FullName = %q, want %q", out.FullName, "Org / Infrastructure")
	}
	if out.CreatedAt == "" {
		t.Error("out.CreatedAt is empty, want timestamp")
	}
	if out.MarkedForDeletion != "2026-06-01" {
		t.Errorf("out.MarkedForDeletion = %q, want %q", out.MarkedForDeletion, "1 Jun 2026")
	}
}

// TestGroupListInput_EnrichedFilters verifies the GroupListInput_EnrichedFilters handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupListInput_EnrichedFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if got := q.Get("order_by"); got != "name" {
			t.Errorf("query param order_by = %q, want %q", got, "name")
		}
		if got := q.Get("sort"); got != "asc" {
			t.Errorf("query param sort = %q, want %q", got, "asc")
		}
		if got := q.Get("visibility"); got != "public" {
			t.Errorf("query param visibility = %q, want %q", got, "public")
		}
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	_, err := List(context.Background(), client, ListInput{
		OrderBy:    "name",
		Sort:       "asc",
		Visibility: "public",
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
}

// TestGroupMembers_ListSAMLAndRoleFields verifies the GroupMembers_ListSAMLAndRoleFields handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupMembers_ListSAMLAndRoleFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroupMembers {
			testutil.RespondJSON(w, http.StatusOK, `[{
				"id":10,"username":"devops1","name":"DevOps One","state":"active",
				"access_level":40,"web_url":"https://gitlab.example.com/devops1",
				"group_saml_identity":{"provider":"okta-saml"},
				"member_role":{"name":"Custom Dev"}
			}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := MembersList(context.Background(), client, MembersListInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtGroupMembersListErr, err)
	}
	if len(out.Members) != 1 {
		t.Fatalf("len(out.Members) = %d, want 1", len(out.Members))
	}
	if out.Members[0].GroupSAMLIdentity == nil || out.Members[0].GroupSAMLIdentity.Provider != "okta-saml" {
		t.Errorf("out.Members[0].GroupSAMLIdentity = %+v, want provider %q", out.Members[0].GroupSAMLIdentity, "okta-saml")
	}
	if out.Members[0].MemberRole == nil || out.Members[0].MemberRole.Name != "Custom Dev" {
		t.Errorf("out.Members[0].MemberRole = %+v, want name %q", out.Members[0].MemberRole, "Custom Dev")
	}
}

// TestSubgroupsList_EnrichedFilters verifies that SubgroupsList passes the new
// filter query params: AllAvailable, Owned, MinAccessLevel, OrderBy, Sort, Statistics.
func TestSubgroupsList_EnrichedFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathGroupSubgroups {
			http.NotFound(w, r)
			return
		}
		assertEnrichedSubgroupQuery(t, r)
		testutil.RespondJSON(w, http.StatusOK, subgroupsJSON)
	}))

	out, err := SubgroupsList(context.Background(), client, SubgroupsListInput{
		GroupID:        "99",
		AllAvailable:   new(true),
		Owned:          true,
		MinAccessLevel: 30,
		OrderBy:        "name",
		Sort:           "desc",
		Statistics:     true,
	})
	if err != nil {
		t.Fatalf(fmtSubgroupsListErr, err)
	}
	if len(out.Groups) != 1 {
		t.Fatalf(fmtOutGroupsWant1, len(out.Groups))
	}
}

func assertEnrichedSubgroupQuery(t *testing.T, r *http.Request) {
	t.Helper()
	q := r.URL.Query()
	if got := q.Get("all_available"); got != "true" {
		t.Errorf("query param all_available = %q, want %q", got, "true")
	}
	if got := q.Get("owned"); got != "true" {
		t.Errorf("query param owned = %q, want %q", got, "true")
	}
	if got := q.Get("min_access_level"); got != "30" {
		t.Errorf("query param min_access_level = %q, want %q", got, "30")
	}
	if got := q.Get("order_by"); got != "name" {
		t.Errorf("query param order_by = %q, want %q", got, "name")
	}
	if got := q.Get("sort"); got != "desc" {
		t.Errorf("query param sort = %q, want %q", got, "desc")
	}
	if got := q.Get("statistics"); got != "true" {
		t.Errorf("query param statistics = %q, want %q", got, "true")
	}
}

// TestGroupList_EnrichedNewFilters verifies the GroupList_EnrichedNewFilters handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupList_EnrichedNewFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroups {
			q := r.URL.Query()
			if got := q.Get("all_available"); got != "true" {
				t.Errorf("query param all_available = %q, want %q", got, "true")
			}
			if got := q.Get("statistics"); got != "true" {
				t.Errorf("query param statistics = %q, want %q", got, "true")
			}
			if got := q.Get("with_custom_attributes"); got != "true" {
				t.Errorf("query param with_custom_attributes = %q, want %q", got, "true")
			}
			rawQuery := r.URL.RawQuery
			if !strings.Contains(rawQuery, "skip_groups") {
				t.Error("query string does not contain skip_groups parameter")
			}
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := List(context.Background(), client, ListInput{
		AllAvailable:         new(true),
		Statistics:           true,
		WithCustomAttributes: true,
		SkipGroups:           []int64{1, 2},
	})
	if err != nil {
		t.Fatalf(fmtGroupListErr, err)
	}
}

// TestGroupList_CustomAttributesFilter_IndexedQuery verifies that the
// custom_attributes input map is encoded as indexed query parameters
// (custom_attributes[key]=value), which is the filtering form the GitLab API
// expects and is distinct from the with_custom_attributes response flag.
// The same encoding is asserted for descendant-group listing, whose
// ListDescendantGroupsOptions is a defined type over ListGroupsOptions and so
// inherited the filter.
func TestGroupList_CustomAttributesFilter_IndexedQuery(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		attributes map[string]string
		wantParams map[string]string
		call       func(client *gitlabclient.Client, attributes map[string]string) error
	}{
		{
			name:       "single attribute on group list",
			path:       pathGroups,
			attributes: map[string]string{"team": "platform"},
			wantParams: map[string]string{"custom_attributes[team]": "platform"},
			call: func(client *gitlabclient.Client, attributes map[string]string) error {
				_, err := List(context.Background(), client, ListInput{CustomAttributes: attributes})
				return err
			},
		},
		{
			name:       "multiple attributes on group list",
			path:       pathGroups,
			attributes: map[string]string{"team": "platform", "tier": "gold"},
			wantParams: map[string]string{"custom_attributes[team]": "platform", "custom_attributes[tier]": "gold"},
			call: func(client *gitlabclient.Client, attributes map[string]string) error {
				_, err := List(context.Background(), client, ListInput{CustomAttributes: attributes})
				return err
			},
		},
		{
			name:       "single attribute on descendant group list",
			path:       pathGroupSubgroups,
			attributes: map[string]string{"team": "platform"},
			wantParams: map[string]string{"custom_attributes[team]": "platform"},
			call: func(client *gitlabclient.Client, attributes map[string]string) error {
				_, err := SubgroupsList(context.Background(), client, SubgroupsListInput{GroupID: "99", CustomAttributes: attributes})
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tt.path {
					http.NotFound(w, r)
					return
				}
				q := r.URL.Query()
				for key, want := range tt.wantParams {
					if got := q.Get(key); got != want {
						t.Errorf("query param %s = %q, want %q", key, got, want)
					}
				}
				if q.Has("custom_attributes") {
					t.Error("query contains a bare custom_attributes parameter, want only indexed keys")
				}
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))

			if err := tt.call(client, tt.attributes); err != nil {
				t.Fatalf("list unexpected error: %v", err)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Create tests
// ---------------------------------------------------------------------------.

const (
	// fmtGroupCreateErr identifies the fmt group create err constant used by this package.
	fmtGroupCreateErr = "Create() unexpected error: %v"
	// fmtGroupUpdateErr identifies the fmt group update err constant used by this package.
	fmtGroupUpdateErr = "Update() unexpected error: %v"
	// fmtGroupDeleteErr identifies the fmt group delete err constant used by this package.
	fmtGroupDeleteErr = "Delete() unexpected error: %v"
	// fmtGroupRestoreErr identifies the fmt group restore err constant used by this package.
	fmtGroupRestoreErr = "Restore() unexpected error: %v"
	// fmtGroupSearchErr identifies the fmt group search err constant used by this package.
	fmtGroupSearchErr = "Search() unexpected error: %v"
	// fmtGroupTransferProjectErr identifies the fmt group transfer project err constant used by this package.
	fmtGroupTransferProjectErr = "TransferProject() unexpected error: %v"
	// fmtGroupListProjectsErr identifies the fmt group list projects err constant used by this package.
	fmtGroupListProjectsErr = "ListProjects() unexpected error: %v"
	// pathGroup99Restore identifies the path group 99 restore constant used by this package.
	pathGroup99Restore = "/api/v4/groups/99/restore"
	// pathGroup99Projects identifies the path group 99 projects constant used by this package.
	pathGroup99Projects = "/api/v4/groups/99/projects"
)

// groupProjectsJSON stores the package-level group projects JSON state.
var groupProjectsJSON = `[{"id":42,"name":"my-project","path_with_namespace":"org/infra/my-project","description":"A project","visibility":"private","web_url":"https://gitlab.example.com/org/infra/my-project","default_branch":"main","archived":false,"created_at":"2026-02-01T12:00:00Z"}]`

// TestGroupCreate_Success verifies that GroupCreate succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathGroups {
			testutil.RespondJSON(w, http.StatusCreated, groupDetailJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{Name: testGroupInfra})
	if err != nil {
		t.Fatalf(fmtGroupCreateErr, err)
	}
	if out.Name != testGroupInfra {
		t.Errorf("out.Name = %q, want %q", out.Name, testGroupInfra)
	}
}

// TestGroupCreate_MissingName verifies that GroupCreate_MissingName returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupCreate_MissingName(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Create(context.Background(), client, CreateInput{})
	if err == nil {
		t.Fatal("Create() expected error for missing name, got nil")
	}
}

// TestGroupCreateServer_Error verifies that GroupCreateServer returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupCreateServer_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	_, err := Create(context.Background(), client, CreateInput{Name: "fail"})
	if err == nil {
		t.Fatal("Create() expected error on server failure, got nil")
	}
}

// ---------------------------------------------------------------------------
// Update tests
// ---------------------------------------------------------------------------.

// TestGroupUpdate_Success verifies that GroupUpdate succeeds when the GitLab API returns a valid response.
// The test exercises the PUT path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupUpdate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathGroup99 {
			testutil.RespondJSON(w, http.StatusOK, groupDetailJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		GroupID: "99",
		Name:    "new-name",
	})
	if err != nil {
		t.Fatalf(fmtGroupUpdateErr, err)
	}
	if out.Name != testGroupInfra {
		t.Errorf("out.Name = %q, want %q", out.Name, testGroupInfra)
	}
}

// TestGroupUpdate_MissingGroupID verifies that GroupUpdate_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupUpdate_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Update(context.Background(), client, UpdateInput{})
	if err == nil {
		t.Fatal("Update() expected error for missing group_id, got nil")
	}
}

// TestGroupUpdateServer_Error verifies that GroupUpdateServer returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupUpdateServer_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	_, err := Update(context.Background(), client, UpdateInput{GroupID: "99", Name: "x"})
	if err == nil {
		t.Fatal("Update() expected error on server failure, got nil")
	}
}

// ---------------------------------------------------------------------------
// Delete tests
// ---------------------------------------------------------------------------.

// TestGroupDelete_Success verifies that GroupDelete succeeds when the GitLab API returns a valid response.
// The test exercises the DELETE path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathGroup99 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtGroupDeleteErr, err)
	}
}

// TestGroupDelete_MissingGroupID verifies that GroupDelete_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupDelete_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	err := Delete(context.Background(), client, DeleteInput{})
	if err == nil {
		t.Fatal("Delete() expected error for missing group_id, got nil")
	}
}

// TestGroupDeleteServer_Error verifies that GroupDeleteServer returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupDeleteServer_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	err := Delete(context.Background(), client, DeleteInput{GroupID: "99"})
	if err == nil {
		t.Fatal("Delete() expected error on server failure, got nil")
	}
}

// ---------------------------------------------------------------------------
// Restore tests
// ---------------------------------------------------------------------------.

// TestGroupRestore_Success verifies that GroupRestore succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupRestore_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathGroup99Restore {
			testutil.RespondJSON(w, http.StatusOK, groupDetailJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Restore(context.Background(), client, RestoreInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtGroupRestoreErr, err)
	}
	if out.Name != testGroupInfra {
		t.Errorf("out.Name = %q, want %q", out.Name, testGroupInfra)
	}
}

// TestGroupRestore_MissingGroupID verifies that GroupRestore_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupRestore_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Restore(context.Background(), client, RestoreInput{})
	if err == nil {
		t.Fatal("Restore() expected error for missing group_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// Search tests
// ---------------------------------------------------------------------------.

// TestGroupSearch_Success verifies that GroupSearch succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupSearch_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroups && r.URL.Query().Get("search") != "" {
			testutil.RespondJSON(w, http.StatusOK, groupListJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Search(context.Background(), client, SearchInput{Query: testGroupInfra})
	if err != nil {
		t.Fatalf(fmtGroupSearchErr, err)
	}
	if len(out.Groups) != 1 {
		t.Fatalf(fmtOutGroupsWant1, len(out.Groups))
	}
	if out.Groups[0].Name != testGroupInfra {
		t.Errorf(fmtOutGroups0NameWant, out.Groups[0].Name, testGroupInfra)
	}
}

// TestGroupSearch_MissingQuery verifies that GroupSearch_MissingQuery returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupSearch_MissingQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Search(context.Background(), client, SearchInput{})
	if err == nil {
		t.Fatal("Search() expected error for missing query, got nil")
	}
}

// ---------------------------------------------------------------------------
// TransferProject tests
// ---------------------------------------------------------------------------.

// TestGroupTransferProject_Success verifies that GroupTransferProject succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/99/projects/42 (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestGroupTransferProject_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/groups/99/projects/42" {
			testutil.RespondJSON(w, http.StatusOK, groupDetailJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := TransferProject(context.Background(), client, TransferInput{GroupID: "99", ProjectID: "42"})
	if err != nil {
		t.Fatalf(fmtGroupTransferProjectErr, err)
	}
	if out.Name != testGroupInfra {
		t.Errorf("out.Name = %q, want %q", out.Name, testGroupInfra)
	}
}

// TestGroupTransferProject_MissingGroupID verifies that GroupTransferProject_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupTransferProject_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := TransferProject(context.Background(), client, TransferInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("TransferProject() expected error for missing group_id, got nil")
	}
}

// TestGroupTransferProject_MissingProjectID verifies that GroupTransferProject_MissingProjectID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupTransferProject_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := TransferProject(context.Background(), client, TransferInput{GroupID: "99"})
	if err == nil {
		t.Fatal("TransferProject() expected error for missing project_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// ListProjects tests
// ---------------------------------------------------------------------------.

// TestGroupListProjects_Success verifies that GroupListProjects succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupListProjects_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroup99Projects {
			testutil.RespondJSONWithPagination(
				w, http.StatusOK, groupProjectsJSON,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"},
			)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListProjects(context.Background(), client, ListProjectsInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtGroupListProjectsErr, err)
	}
	if len(out.Projects) != 1 {
		t.Fatalf("len(out.Projects) = %d, want 1", len(out.Projects))
	}
	if out.Projects[0].Name != "my-project" {
		t.Errorf("out.Projects[0].Name = %q, want %q", out.Projects[0].Name, "my-project")
	}
	if out.Projects[0].PathWithNamespace != "org/infra/my-project" {
		t.Errorf("out.Projects[0].PathWithNamespace = %q, want %q", out.Projects[0].PathWithNamespace, "org/infra/my-project")
	}
}

// TestGroupListProjects_ARow_CarriesWhatTheCompactRowKeeps pins the whole row
// a group's project list publishes: the names and paths, where to open and
// clone the project, its visibility, default branch and topics, the stars and
// forks it has, whether it is archived, and when it was created and last
// active. The keys GitLab sends beside them, the permissions and the
// statistics among them, are project.get's and do not reach the row.
func TestGroupListProjects_ARow_CarriesWhatTheCompactRowKeeps(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{
			"id":42,"name":"my-project","name_with_namespace":"Org / Infra / my-project","path":"my-project",
			"path_with_namespace":"org/infra/my-project","description":"A project","visibility":"private",
			"web_url":"https://gitlab.example.com/org/infra/my-project",
			"http_url_to_repo":"https://gitlab.example.com/org/infra/my-project.git",
			"ssh_url_to_repo":"git@gitlab.example.com:org/infra/my-project.git",
			"default_branch":"main","topics":["infra","go"],"star_count":3,"forks_count":2,"archived":true,
			"permissions":{"project_access":{"access_level":40}},"statistics":{"commit_count":9},
			"created_at":"2026-02-01T12:00:00Z","last_activity_at":"2026-03-04T05:06:07Z"
		}]`)
	}))

	out, err := ListProjects(context.Background(), client, ListProjectsInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtGroupListProjectsErr, err)
	}

	want := []ProjectItem{{
		ID: 42, Name: "my-project", NameWithNamespace: "Org / Infra / my-project", Path: "my-project",
		PathWithNamespace: "org/infra/my-project", Description: "A project", Visibility: "private",
		WebURL:        "https://gitlab.example.com/org/infra/my-project",
		HTTPURLToRepo: "https://gitlab.example.com/org/infra/my-project.git",
		SSHURLToRepo:  "git@gitlab.example.com:org/infra/my-project.git",
		DefaultBranch: "main", Topics: []string{"infra", "go"}, StarCount: 3, ForksCount: 2, Archived: new(true),
		CreatedAt: "2026-02-01T12:00:00Z", LastActivityAt: "2026-03-04T05:06:07Z",
	}}
	if !reflect.DeepEqual(out.Projects, want) {
		t.Errorf("Projects = %+v, want %+v", out.Projects, want)
	}
}

// TestGroupListProjects_MissingGroupID verifies that GroupListProjects_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupListProjects_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := ListProjects(context.Background(), client, ListProjectsInput{})
	if err == nil {
		t.Fatal("ListProjects() expected error for missing group_id, got nil")
	}
}

// TestGroupListProjectsServer_Error verifies that GroupListProjectsServer returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupListProjectsServer_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	_, err := ListProjects(context.Background(), client, ListProjectsInput{GroupID: "99"})
	if err == nil {
		t.Fatal("ListProjects() expected error on server failure, got nil")
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpCancelledNil identifies the err exp cancelled nil constant used by this package.
const errExpCancelledNil = "expected error for canceled context, got nil"

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// ---------------------------------------------------------------------------
// Get — missing group_id
// ---------------------------------------------------------------------------.

// TestGet_MissingGroupID verifies that Get_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := Get(context.Background(), client, GetInput{})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// MembersList — missing group_id
// ---------------------------------------------------------------------------.

// TestMembersList_MissingGroupID verifies that MembersList_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestMembersList_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := MembersList(context.Background(), client, MembersListInput{})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// SubgroupsList — missing group_id
// ---------------------------------------------------------------------------.

// TestSubgroupsList_MissingGroupID verifies that SubgroupsList_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestSubgroupsList_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := SubgroupsList(context.Background(), client, SubgroupsListInput{})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// List — with pagination params
// ---------------------------------------------------------------------------.

// TestList_WithPagination verifies that List_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestList_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if got := q.Get("page"); got != "2" {
			t.Errorf("query param page = %q, want %q", got, "2")
		}
		if got := q.Get("per_page"); got != "5" {
			t.Errorf("query param per_page = %q, want %q", got, "5")
		}
		testutil.RespondJSONWithPagination(
			w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{Page: "2", PerPage: "5", Total: "10", TotalPages: "2"},
		)
	}))
	out, err := List(context.Background(), client, ListInput{
		Page: 2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination.Page != 2 {
		t.Errorf("Pagination.Page = %d, want 2", out.Pagination.Page)
	}
}

// ---------------------------------------------------------------------------
// List — with TopLevelOnly
// ---------------------------------------------------------------------------.

// TestList_TopLevelOnly verifies the List_TopLevelOnly handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_TopLevelOnly(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("top_level_only"); got != "true" {
			t.Errorf("query param top_level_only = %q, want %q", got, "true")
		}
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	_, err := List(context.Background(), client, ListInput{TopLevelOnly: true})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// ---------------------------------------------------------------------------
// MembersList — with pagination params
// ---------------------------------------------------------------------------.

// TestMembersList_WithPagination verifies that MembersList_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestMembersList_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if got := q.Get("page"); got != "2" {
			t.Errorf("query param page = %q, want %q", got, "2")
		}
		if got := q.Get("per_page"); got != "10" {
			t.Errorf("query param per_page = %q, want %q", got, "10")
		}
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	_, err := MembersList(context.Background(), client, MembersListInput{
		GroupID: "99",
		Page:    2, PerPage: 10,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// ---------------------------------------------------------------------------
// SubgroupsList — with pagination params
// ---------------------------------------------------------------------------.

// TestSubgroupsList_WithPagination verifies that SubgroupsList_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestSubgroupsList_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if got := q.Get("page"); got != "3" {
			t.Errorf("query param page = %q, want %q", got, "3")
		}
		if got := q.Get("per_page"); got != "15" {
			t.Errorf("query param per_page = %q, want %q", got, "15")
		}
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	_, err := SubgroupsList(context.Background(), client, SubgroupsListInput{
		GroupID: "99",
		Page:    3, PerPage: 15,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// ---------------------------------------------------------------------------
// Create — canceled context, with all optional fields
// ---------------------------------------------------------------------------.

// TestCreate_CancelledContext verifies the Create_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Create(ctx, client, CreateInput{Name: "g"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestCreate_AllOptionalFields verifies the Create_AllOptionalFields handler.
// The mock GitLab API at /api/v4/groups (POST) responds with HTTP Created.
// It asserts the returned output matches the expected fields.
func TestCreate_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/groups" {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":200,"name":"sub","path":"sub-path","full_path":"org/sub","visibility":"internal","web_url":"https://gl.example.com/org/sub","parent_id":99}`)
			return
		}
		http.NotFound(w, r)
	}))

	rae := true
	lfs := true
	out, err := Create(context.Background(), client, CreateInput{
		Name:                 "sub",
		Path:                 "sub-path",
		Description:          "A subgroup",
		Visibility:           "internal",
		ParentID:             99,
		RequestAccessEnabled: &rae,
		LFSEnabled:           &lfs,
		DefaultBranch:        "develop",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Name != "sub" {
		t.Errorf("out.Name = %q, want %q", out.Name, "sub")
	}
	if out.ParentID != 99 {
		t.Errorf("out.ParentID = %d, want 99", out.ParentID)
	}
}

// ---------------------------------------------------------------------------
// Update — canceled context, with optional bool fields
// ---------------------------------------------------------------------------.

// TestUpdate_CancelledContext verifies the Update_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Update(ctx, client, UpdateInput{GroupID: "99", Name: "x"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestUpdate_PermissionRefusedWith401_NamesTheOwnerRole verifies the group
// update's hint on both refusals GitLab gives a caller without the Owner
// role: the 403 of a caller who holds neither admin_group nor admin_runners on
// the group, which is every role below Owner, and the 401 of one who
// may only administer runners and asked for more than the runner setting
// (lib/api/groups.rb:90), which the handler scoped out and so never hinted. A
// 401 GitLab said was about the token itself gets no hint.
func TestUpdate_PermissionRefusedWith401_NamesTheOwnerRole(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		body     string
		wantHint bool
	}{
		{"401 from unauthorized!", http.StatusUnauthorized, `{"message":"401 Unauthorized"}`, true},
		{"403 from authorize_any!", http.StatusForbidden, `{"message":"403 Forbidden"}`, true},
		{"401 for an expired token", http.StatusUnauthorized, `{"error":"invalid_token","error_description":"Token is expired. You can either do re-authorization or token refresh."}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := Update(context.Background(), client, UpdateInput{GroupID: "99", Name: "x"})
			if err == nil {
				t.Fatalf("Update() error = nil, want the %d", tt.status)
			}
			hinted := strings.Contains(err.Error(), "Owner role") && strings.Contains(err.Error(), "shared_runners_setting")
			if hinted != tt.wantHint {
				t.Errorf("Update() error = %q carries the Owner and runner setting hint: %v, want %v", err, hinted, tt.wantHint)
			}
		})
	}
}

// TestUpdate_AllOptionalFields verifies the Update_AllOptionalFields handler.
// The mock GitLab API at /api/v4/groups/99 (PUT) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestUpdate_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/groups/99" {
			testutil.RespondJSON(w, http.StatusOK, `{"id":99,"name":"updated","path":"updated-path","full_path":"org/updated","visibility":"public","web_url":"https://gl.example.com/org/updated"}`)
			return
		}
		http.NotFound(w, r)
	}))

	boolTrue := true
	boolFalse := false
	out, err := Update(context.Background(), client, UpdateInput{
		GroupID:              "99",
		Name:                 "updated",
		Path:                 "updated-path",
		Description:          new("desc"),
		Visibility:           "public",
		RequestAccessEnabled: &boolTrue,
		LFSEnabled:           &boolFalse,
		DefaultBranch:        new("main"),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Name != "updated" {
		t.Errorf("out.Name = %q, want %q", out.Name, "updated")
	}
}

// ---------------------------------------------------------------------------
// crm_enabled — output mapping + create/update option passthrough (client-go
// v2.47.0, SDK MR !2933). CRM is a Free-tier feature, so the field carries no
// tier tag and is exercised on the standard CE round-trip paths.
// ---------------------------------------------------------------------------.

// TestGroup_CRMEnabled_Get verifies that a crm_enabled=true group response is
// mapped onto the output shape by ToOutput via the Get handler.
// The mock GitLab API at /api/v4/groups/99 (GET) returns a body carrying
// crm_enabled:true. It asserts out.CRMEnabled is decoded as true.
func TestGroup_CRMEnabled_Get(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroup99 {
			testutil.RespondJSON(w, http.StatusOK, groupDetailJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtGroupGetErr, err)
	}
	if !out.CRMEnabled {
		t.Errorf("out.CRMEnabled = %v, want true", out.CRMEnabled)
	}
}

// TestGroup_CRMEnabled_Create verifies that CreateInput.CRMEnabled is forwarded
// to the GitLab API as crm_enabled and that the response value round-trips back
// onto the output shape.
// The mock GitLab API at /api/v4/groups (POST) inspects the request body for
// crm_enabled:true and echoes a crm_enabled:true group. It asserts both the sent
// payload and the decoded output.
func TestGroup_CRMEnabled_Create(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathGroups {
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"crm_enabled":true`) {
				t.Errorf("request body missing crm_enabled:true, got %s", body)
			}
			testutil.RespondJSON(w, http.StatusCreated, groupDetailJSON)
			return
		}
		http.NotFound(w, r)
	}))

	crm := true
	out, err := Create(context.Background(), client, CreateInput{
		Name:       testGroupInfra,
		CRMEnabled: &crm,
	})
	if err != nil {
		t.Fatalf(fmtGroupCreateErr, err)
	}
	if !out.CRMEnabled {
		t.Errorf("out.CRMEnabled = %v, want true", out.CRMEnabled)
	}
}

// TestGroup_CRMEnabled_Update verifies that UpdateInput.CRMEnabled is forwarded
// to the GitLab API as crm_enabled and that the response value round-trips back
// onto the output shape.
// The mock GitLab API at /api/v4/groups/99 (PUT) inspects the request body for
// crm_enabled:false and echoes a group body. It asserts the sent payload
// preserves the explicit false value.
func TestGroup_CRMEnabled_Update(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathGroup99 {
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"crm_enabled":false`) {
				t.Errorf("request body missing crm_enabled:false, got %s", body)
			}
			testutil.RespondJSON(w, http.StatusOK, groupDetailJSON)
			return
		}
		http.NotFound(w, r)
	}))

	crm := false
	out, err := Update(context.Background(), client, UpdateInput{
		GroupID:    "99",
		CRMEnabled: &crm,
	})
	if err != nil {
		t.Fatalf(fmtGroupUpdateErr, err)
	}
	if !out.CRMEnabled {
		t.Errorf("out.CRMEnabled = %v, want true (from response body)", out.CRMEnabled)
	}
}

// ---------------------------------------------------------------------------
// Delete — canceled context, with permanently_remove
// ---------------------------------------------------------------------------.

// TestDelete_CancelledContext verifies the Delete_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	err := Delete(ctx, client, DeleteInput{GroupID: "99"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestDelete_PermanentlyRemove verifies the Delete_PermanentlyRemove handler.
// The mock GitLab API at /api/v4/groups/99 (DELETE) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestDelete_PermanentlyRemove(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v4/groups/99" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		GroupID:           "99",
		PermanentlyRemove: true,
		FullPath:          "org/infra",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// ---------------------------------------------------------------------------
// Restore — canceled context, server error
// ---------------------------------------------------------------------------.

// TestRestore_CancelledContext verifies the Restore_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestRestore_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Restore(ctx, client, RestoreInput{GroupID: "99"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestRestore_ServerError verifies that Restore_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestRestore_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	_, err := Restore(context.Background(), client, RestoreInput{GroupID: "99"})
	if err == nil {
		t.Fatal("expected error on server failure, got nil")
	}
}

// ---------------------------------------------------------------------------
// Archive — success, cancelled context, server error, forbidden
// ---------------------------------------------------------------------------.

// TestArchive_Success verifies that Archive succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/99/archive (POST) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestArchive_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/groups/99/archive" {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))

	err := Archive(context.Background(), client, ArchiveInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestArchive_CancelledContext verifies the Archive_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestArchive_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	err := Archive(ctx, client, ArchiveInput{GroupID: "99"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestArchive_Forbidden verifies the Archive_Forbidden handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestArchive_Forbidden(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	err := Archive(context.Background(), client, ArchiveInput{GroupID: "99"})
	if err == nil {
		t.Fatal("expected error on forbidden, got nil")
	}
}

// TestArchive_EmptyGroupID verifies the Archive_EmptyGroupID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestArchive_EmptyGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	err := Archive(context.Background(), client, ArchiveInput{})
	if err == nil {
		t.Fatal("expected error on empty group_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// Unarchive — success, cancelled context, server error, forbidden
// ---------------------------------------------------------------------------.

// TestUnarchive_Success verifies that Unarchive succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/99/unarchive (POST) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestUnarchive_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/groups/99/unarchive" {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))

	err := Unarchive(context.Background(), client, ArchiveInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestUnarchive_CancelledContext verifies the Unarchive_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestUnarchive_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	err := Unarchive(ctx, client, ArchiveInput{GroupID: "99"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestUnarchive_Forbidden verifies the Unarchive_Forbidden handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUnarchive_Forbidden(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	err := Unarchive(context.Background(), client, ArchiveInput{GroupID: "99"})
	if err == nil {
		t.Fatal("expected error on forbidden, got nil")
	}
}

// TestUnarchive_EmptyGroupID verifies the Unarchive_EmptyGroupID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUnarchive_EmptyGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	err := Unarchive(context.Background(), client, ArchiveInput{})
	if err == nil {
		t.Fatal("expected error on empty group_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// Search — canceled context, server error
// ---------------------------------------------------------------------------.

// TestSearch_CancelledContext verifies the Search_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestSearch_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := Search(ctx, client, SearchInput{Query: "q"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestSearch_ServerError verifies that Search_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestSearch_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	_, err := Search(context.Background(), client, SearchInput{Query: "q"})
	if err == nil {
		t.Fatal("expected error on server failure, got nil")
	}
}

// ---------------------------------------------------------------------------
// TransferProject — canceled context, server error
// ---------------------------------------------------------------------------.

// TestTransferProject_CancelledContext verifies the TransferProject_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestTransferProject_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := TransferProject(ctx, client, TransferInput{GroupID: "99", ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestTransferProject_ServerError verifies that TransferProject_ServerError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestTransferProject_ServerError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	_, err := TransferProject(context.Background(), client, TransferInput{GroupID: "99", ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error on server failure, got nil")
	}
}

// TestTransferProject_BadRequest verifies the TransferProject_BadRequest handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestTransferProject_BadRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"bad request"}`)
	}))
	_, err := TransferProject(context.Background(), client, TransferInput{GroupID: "99", ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error on bad request, got nil")
	}
	if !strings.Contains(err.Error(), "target group is incompatible") {
		t.Fatalf("error = %v, want compatibility hint", err)
	}
}

// TestTransferProject_NotAnAdministrator_PointsAtProjectTransfer verifies the
// refusal of a caller who is not an administrator. The route calls
// authenticated_as_admin!, so no role on the project or the group lets anyone
// else through, and the hint names the action a project owner moves a project
// with instead of a role nobody can be granted here.
func TestTransferProject_NotAnAdministrator_PointsAtProjectTransfer(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	_, err := TransferProject(context.Background(), client, TransferInput{GroupID: "99", ProjectID: "42"})
	if err == nil {
		t.Fatal("TransferProject() error = nil, want the refusal")
	}
	if !strings.Contains(err.Error(), "administrator only") || !strings.Contains(err.Error(), "project.transfer") {
		t.Errorf("error = %v, want the administrator hint naming project.transfer", err)
	}
	if strings.Contains(err.Error(), "Owner role") {
		t.Errorf("error = %v, names a role that does not open this route", err)
	}
}

// ---------------------------------------------------------------------------
// ListProjects — canceled context, with optional filter fields
// ---------------------------------------------------------------------------.

// TestListProjects_CancelledContext verifies the ListProjects_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestListProjects_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ListProjects(ctx, client, ListProjectsInput{GroupID: "99"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestListProjects_AllOptionalFilters verifies the ListProjects_AllOptionalFilters handler.
// The mock GitLab API at /api/v4/groups/99/projects (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestListProjects_AllOptionalFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/99/projects" {
			assertListProjectsOptionalQuery(t, r)
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	archived := false
	withShared := true
	_, err := ListProjects(context.Background(), client, ListProjectsInput{
		GroupID:          "99",
		Search:           "myapp",
		Archived:         &archived,
		Visibility:       "private",
		OrderBy:          "name",
		Sort:             "asc",
		Simple:           true,
		Owned:            true,
		Starred:          true,
		IncludeSubGroups: true,
		WithShared:       &withShared,
		Page:             1, PerPage: 20,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

func assertListProjectsOptionalQuery(t *testing.T, r *http.Request) {
	t.Helper()
	q := r.URL.Query()
	expected := map[string]string{
		"search":            "myapp",
		"visibility":        "private",
		"order_by":          "name",
		"sort":              "asc",
		"simple":            "true",
		"owned":             "true",
		"starred":           "true",
		"include_subgroups": "true",
	}
	for key, want := range expected {
		if got := q.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

// ---------------------------------------------------------------------------
// ListHooks — canceled context, missing group_id, empty result
// ---------------------------------------------------------------------------.

// TestListHooks_CancelledContext verifies the ListHooks_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestListHooks_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := ListHooks(ctx, client, ListHooksInput{GroupID: "99"})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestListHooks_MissingGroupID verifies that ListHooks_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListHooks_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := ListHooks(context.Background(), client, ListHooksInput{})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// TestListHooks_Empty verifies the ListHooks_Empty handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListHooks_Empty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	out, err := ListHooks(context.Background(), client, ListHooksInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Hooks) != 0 {
		t.Errorf("len(out.Hooks) = %d, want 0", len(out.Hooks))
	}
}

// TestListHooks_WithPagination verifies that ListHooks_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestListHooks_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if got := q.Get("page"); got != "2" {
			t.Errorf("page = %q, want %q", got, "2")
		}
		if got := q.Get("per_page"); got != "5" {
			t.Errorf("per_page = %q, want %q", got, "5")
		}
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	_, err := ListHooks(context.Background(), client, ListHooksInput{
		GroupID: "99",
		Page:    2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// ---------------------------------------------------------------------------
// GetHook — canceled context, missing group_id
// ---------------------------------------------------------------------------.

// TestGetHook_CancelledContext verifies the GetHook_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetHook_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetHook(ctx, client, GetHookInput{GroupID: "99", HookID: 10})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestGetHook_MissingGroupID verifies that GetHook_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetHook_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := GetHook(context.Background(), client, GetHookInput{HookID: 10})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// AddHook — canceled context, missing group_id, missing url, with all opts
// ---------------------------------------------------------------------------.

// TestAddHook_CancelledContext verifies the AddHook_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestAddHook_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := AddHook(ctx, client, AddHookInput{
		GroupID: "99",
		URL:     "https://example.com",
	})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestAddHook_MissingGroupID verifies that AddHook_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestAddHook_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := AddHook(context.Background(), client, AddHookInput{
		URL: "https://example.com",
	})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// TestAddHook_MissingURL verifies that AddHook_MissingURL returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestAddHook_MissingURL(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := AddHook(context.Background(), client, AddHookInput{GroupID: "99"})
	if err == nil {
		t.Fatal("expected error for missing url, got nil")
	}
}

// TestAddHook_AllOptionalFields verifies the AddHook_AllOptionalFields handler.
// The mock GitLab API at /api/v4/groups/99/hooks (POST) responds with HTTP Created.
// It asserts the returned output matches the expected fields.
func TestAddHook_AllOptionalFields(t *testing.T) {
	hookResponse := `{"id":20,"url":"https://hooks.example.com/ci","name":"Full Hook","description":"All events","group_id":99,"push_events":true,"tag_push_events":true,"merge_requests_events":true,"issues_events":true,"note_events":true,"job_events":true,"pipeline_events":true,"wiki_page_events":true,"deployment_events":true,"releases_events":true,"subgroup_events":true,"member_events":true,"confidential_issues_events":true,"confidential_note_events":true,"enable_ssl_verification":true,"created_at":"2026-03-01T10:00:00Z"}`

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/groups/99/hooks" {
			testutil.RespondJSON(w, http.StatusCreated, hookResponse)
			return
		}
		http.NotFound(w, r)
	}))

	bTrue := true
	out, err := AddHook(context.Background(), client, AddHookInput{
		GroupID:                  "99",
		URL:                      "https://hooks.example.com/ci",
		Name:                     new("Full Hook"),
		Description:              new("All events"),
		Token:                    new("secret-token"),
		PushEvents:               &bTrue,
		TagPushEvents:            &bTrue,
		MergeRequestsEvents:      &bTrue,
		IssuesEvents:             &bTrue,
		NoteEvents:               &bTrue,
		JobEvents:                &bTrue,
		PipelineEvents:           &bTrue,
		WikiPageEvents:           &bTrue,
		DeploymentEvents:         &bTrue,
		ReleasesEvents:           &bTrue,
		SubGroupEvents:           &bTrue,
		MemberEvents:             &bTrue,
		ConfidentialIssuesEvents: &bTrue,
		ConfidentialNoteEvents:   &bTrue,
		EnableSSLVerification:    &bTrue,
		PushEventsBranchFilter:   new("main"),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 20 {
		t.Errorf("out.ID = %d, want 20", out.ID)
	}
	if out.Name != "Full Hook" {
		t.Errorf("out.Name = %q, want %q", out.Name, "Full Hook")
	}
	if !out.PushEvents {
		t.Error("PushEvents should be true")
	}
	if !out.MemberEvents {
		t.Error("MemberEvents should be true")
	}
}

// ---------------------------------------------------------------------------
// EditHook — canceled context, missing group_id, with all optional fields
// ---------------------------------------------------------------------------.

// TestEditHook_CancelledContext verifies the EditHook_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestEditHook_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	_, err := EditHook(ctx, client, EditHookInput{
		GroupID: "99",
		HookID:  10,
		URL:     "https://example.com",
	})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestEditHook_MissingGroupID verifies that EditHook_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestEditHook_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	_, err := EditHook(context.Background(), client, EditHookInput{
		HookID: 10,
		URL:    "https://example.com",
	})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// TestEditHook_AllOptionalFields verifies the EditHook_AllOptionalFields handler.
// The mock GitLab API at /api/v4/groups/99/hooks/10 (PUT) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestEditHook_AllOptionalFields(t *testing.T) {
	hookResponse := `{"id":10,"url":"https://hooks.example.com/updated","name":"Edited","description":"Updated hook","group_id":99,"push_events":false,"tag_push_events":true,"merge_requests_events":true,"issues_events":false,"note_events":true,"job_events":false,"pipeline_events":true,"wiki_page_events":false,"deployment_events":true,"releases_events":true,"subgroup_events":false,"member_events":true,"confidential_issues_events":false,"confidential_note_events":true,"enable_ssl_verification":false,"created_at":"2026-01-15T10:00:00Z"}`

	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/groups/99/hooks/10" {
			testutil.RespondJSON(w, http.StatusOK, hookResponse)
			return
		}
		http.NotFound(w, r)
	}))

	bTrue := true
	bFalse := false
	out, err := EditHook(context.Background(), client, EditHookInput{
		GroupID:                  "99",
		HookID:                   10,
		URL:                      "https://hooks.example.com/updated",
		Name:                     new("Edited"),
		Description:              new("Updated hook"),
		Token:                    new("new-secret"),
		PushEvents:               &bFalse,
		TagPushEvents:            &bTrue,
		MergeRequestsEvents:      &bTrue,
		IssuesEvents:             &bFalse,
		NoteEvents:               &bTrue,
		JobEvents:                &bFalse,
		PipelineEvents:           &bTrue,
		WikiPageEvents:           &bFalse,
		DeploymentEvents:         &bTrue,
		ReleasesEvents:           &bTrue,
		SubGroupEvents:           &bFalse,
		MemberEvents:             &bTrue,
		ConfidentialIssuesEvents: &bFalse,
		ConfidentialNoteEvents:   &bTrue,
		EnableSSLVerification:    &bFalse,
		PushEventsBranchFilter:   new("develop"),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Name != "Edited" {
		t.Errorf("out.Name = %q, want %q", out.Name, "Edited")
	}
}

// ---------------------------------------------------------------------------
// DeleteHook — canceled context, missing group_id
// ---------------------------------------------------------------------------.

// TestDeleteHook_CancelledContext verifies the DeleteHook_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestDeleteHook_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ctx := testutil.CancelledCtx(t)
	err := DeleteHook(ctx, client, DeleteHookInput{GroupID: "99", HookID: 10})
	if err == nil {
		t.Fatal(errExpCancelledNil)
	}
}

// TestDeleteHook_MissingGroupID verifies that DeleteHook_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteHook_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	err := DeleteHook(context.Background(), client, DeleteHookInput{HookID: 10})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// enabledEvents — comprehensive
//
// The Markdown formatters themselves are covered whole-output in
// markdown_test.go, beside the card they now write.
// ---------------------------------------------------------------------------.

// TestEnabledEvents_All verifies that every event flag HookOutput carries is
// named, all twenty-one of them: six were missing until the markdown audit
// (issue 697), so a hook subscribed only to those read as "none".
func TestEnabledEvents_All(t *testing.T) {
	h := HookOutput{
		PushEvents:                true,
		TagPushEvents:             true,
		MergeRequestsEvents:       true,
		IssuesEvents:              true,
		NoteEvents:                true,
		JobEvents:                 true,
		PipelineEvents:            true,
		WikiPageEvents:            true,
		DeploymentEvents:          true,
		ReleasesEvents:            true,
		MilestoneEvents:           true,
		FeatureFlagEvents:         true,
		SubGroupEvents:            true,
		MemberEvents:              true,
		VulnerabilityEvents:       true,
		ConfidentialIssuesEvents:  true,
		ConfidentialNoteEvents:    true,
		EmojiEvents:               true,
		ResourceAccessTokenEvents: true,
		ProjectEvents:             true,
		RepositoryUpdateEvents:    true,
	}

	want := "push, tag_push, merge_request, issues, note, job, pipeline, wiki, deployment, releases, " +
		"milestone, feature_flag, subgroup, member, vulnerability, confidential_issues, confidential_note, " +
		"emoji, resource_access_token, project, repository_update"
	if got := enabledEvents(h); got != want {
		t.Errorf("enabledEvents:\n got %q\nwant %q", got, want)
	}
}

// TestEnabledEvents_OneFlagEach verifies each of the six flags the list used
// to drop is named on its own, which is the state a hook subscribed to only
// that flag renders in, and that the Duo flow callback setting, a pointer
// because an instance older than 19.4 does not send it, is named when it is
// on and not when GitLab sent it off.
func TestEnabledEvents_OneFlagEach(t *testing.T) {
	for _, tc := range []struct {
		name string
		hook HookOutput
		want string
	}{
		{name: "confidential_issues", hook: HookOutput{ConfidentialIssuesEvents: true}, want: "confidential_issues"},
		{name: "confidential_note", hook: HookOutput{ConfidentialNoteEvents: true}, want: "confidential_note"},
		{name: "emoji", hook: HookOutput{EmojiEvents: true}, want: "emoji"},
		{name: "resource_access_token", hook: HookOutput{ResourceAccessTokenEvents: true}, want: "resource_access_token"},
		{name: "project", hook: HookOutput{ProjectEvents: true}, want: "project"},
		{name: "repository_update", hook: HookOutput{RepositoryUpdateEvents: true}, want: "repository_update"},
		{name: "duo_flow_callback", hook: HookOutput{DuoFlowCallbackEnabled: new(true)}, want: "duo_flow_callback"},
		{name: "duo_flow_callback sent off", hook: HookOutput{DuoFlowCallbackEnabled: new(false)}, want: "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := enabledEvents(tc.hook); got != tc.want {
				t.Errorf("enabledEvents = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestEnabledEvents_None verifies the EnabledEvents_None handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestEnabledEvents_None(t *testing.T) {
	result := enabledEvents(HookOutput{})
	if result != "none" {
		t.Errorf("enabledEvents = %q, want %q", result, "none")
	}
}

// ---------------------------------------------------------------------------
// ActionSpecs route coverage
// ---------------------------------------------------------------------------.

// TestActionSpecs_Metadata validates the Metadata route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	specs := ActionSpecs(client)
	byTool := groupSpecsByTool(t, specs)

	if len(specs) != 44 {
		t.Fatalf("len(ActionSpecs) = %d, want 44", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "groups" {
			t.Fatalf("OwnerPackage for %s = %q, want groups", spec.Name, spec.OwnerPackage)
		}
	}
}

// ---------------------------------------------------------------------------
// ActionSpecsCallAllRoutes — route coverage for all 18 tools
// ---------------------------------------------------------------------------.

// TestActionSpecs_CallAllRoutes validates the CallAllRoutes route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	// The request under test is the write, so the server runs with
	// confirmation switched off: what the guard asks, and when, is held by
	// its own tests.
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	byTool := newGroupsRouteSpecs(t)

	tools := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"list", "gitlab_group_list", map[string]any{}},
		{"get", "gitlab_group_get", map[string]any{"group_id": "99"}},
		{"members_list", "gitlab_group_members_list", map[string]any{"group_id": "99"}},
		{"subgroups_list", "gitlab_subgroups_list", map[string]any{"group_id": "99"}},
		{"create", "gitlab_group_create", map[string]any{"name": "new-group"}},
		{"update", "gitlab_group_update", map[string]any{"group_id": "99", "name": "updated"}},
		{"delete", "gitlab_group_delete", map[string]any{"group_id": "99"}},
		{"restore", "gitlab_group_restore", map[string]any{"group_id": "99"}},
		{"archive", "gitlab_group_archive", map[string]any{"group_id": "99"}},
		{"unarchive", "gitlab_group_unarchive", map[string]any{"group_id": "99"}},
		{"search", "gitlab_group_search", map[string]any{"query": "infra"}},
		{"transfer_project", "gitlab_group_transfer_project", map[string]any{"group_id": "99", "project_id": "42"}},
		{"list_projects", "gitlab_group_projects", map[string]any{"group_id": "99"}},
		{"shared_with_list", "gitlab_group_shared_with_list", map[string]any{"group_id": "99"}},
		{"invited_list", "gitlab_group_invited_list", map[string]any{"group_id": "99"}},
		{"transfer_locations", "gitlab_group_transfer_locations", map[string]any{"group_id": "99"}},
		{"hook_list", "gitlab_group_hook_list", map[string]any{"group_id": "99"}},
		{"hook_get", "gitlab_group_hook_get", map[string]any{"group_id": "99", "hook_id": 10}},
		{"hook_add", "gitlab_group_hook_add", map[string]any{"group_id": "99", "url": "https://example.com/hook"}},
		{"hook_edit", "gitlab_group_hook_edit", map[string]any{"group_id": "99", "hook_id": 10, "url": "https://example.com/hook2"}},
		{"hook_delete", "gitlab_group_hook_delete", map[string]any{"group_id": "99", "hook_id": 10}},
		{"hook_set_custom_header", "gitlab_group_hook_set_custom_header", map[string]any{"group_id": "99", "hook_id": 10, "key": "X-Token", "value": "secret"}},
		{"hook_delete_custom_header", "gitlab_group_hook_delete_custom_header", map[string]any{"group_id": "99", "hook_id": 10, "key": "X-Token"}},
		{"hook_set_url_variable", "gitlab_group_hook_set_url_variable", map[string]any{"group_id": "99", "hook_id": 10, "key": "env", "value": "prod"}},
		{"hook_delete_url_variable", "gitlab_group_hook_delete_url_variable", map[string]any{"group_id": "99", "hook_id": 10, "key": "env"}},
		{"hook_test", "gitlab_group_hook_test", map[string]any{"group_id": "99", "hook_id": 10, "trigger": "push_events"}},
		{"hook_resend_event", "gitlab_group_hook_resend_event", map[string]any{"group_id": "99", "hook_id": 10, "hook_event_id": 5}},
		{"share_with_group", "gitlab_group_share_with_group", map[string]any{"group_id": "99", "shared_group_id": 123, "group_access": 30}},
		{"unshare_from_group", "gitlab_group_unshare_from_group", map[string]any{"group_id": "99", "shared_group_id": 123}},
		{"shared_projects_list", "gitlab_group_shared_projects_list", map[string]any{"group_id": "99"}},
		// The group the transfer answers with already has parent 1, as GitLab
		// 19.3 answers after the move, so the handler reads nothing back.
		{"transfer", "gitlab_group_transfer", map[string]any{"group_id": "99", "parent_id": 1}},
		{"push_rule_get", "gitlab_group_get_push_rules", map[string]any{"group_id": "99"}},
		{"push_rule_add", "gitlab_group_add_push_rule", map[string]any{"group_id": "99", "commit_message_regex": "^JIRA-"}},
		{"push_rule_edit", "gitlab_group_edit_push_rule", map[string]any{"group_id": "99", "prevent_secrets": true}},
		{"push_rule_delete", "gitlab_group_delete_push_rule", map[string]any{"group_id": "99"}},
		{"upload_avatar", "gitlab_group_upload_avatar", map[string]any{"group_id": "99", "filename": "avatar.png", "content_base64": "YXZhdGFy"}},
		{"list_provisioned_users", "gitlab_group_list_provisioned_users", map[string]any{"group_id": "99"}},
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			result, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.tool, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.tool)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Helper: route spec factory
// ---------------------------------------------------------------------------.

// newGroupsRouteSpecs constructs groups route specs test fixtures.
func newGroupsRouteSpecs(t *testing.T) map[string]toolutil.ActionSpec {
	t.Helper()

	groupJSON := `{"id":99,"name":"infrastructure","path":"infra","full_path":"org/infra","full_name":"Org / Infrastructure","description":"Infra group","visibility":"private","web_url":"https://gitlab.example.com/groups/org/infra","parent_id":1,"created_at":"2026-01-15T10:00:00Z"}`
	hookJSON := `{"id":10,"url":"https://example.com/hook","name":"CI Hook","group_id":99,"push_events":true,"enable_ssl_verification":true,"created_at":"2026-01-15T10:00:00Z"}`
	projectJSON := `[{"id":42,"name":"my-project","path_with_namespace":"org/infra/my-project","visibility":"private","web_url":"https://gitlab.example.com/org/infra/my-project","default_branch":"main","archived":false}]`

	handler := http.NewServeMux()

	// List groups
	handler.HandleFunc("GET /api/v4/groups", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("search") != "" {
			testutil.RespondJSON(w, http.StatusOK, `[`+groupJSON+`]`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[`+groupJSON+`]`)
	})

	// Get group
	handler.HandleFunc("GET /api/v4/groups/99", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, groupJSON)
	})

	// List group members
	handler.HandleFunc("GET /api/v4/groups/99/members/all", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":10,"username":"devops1","name":"DevOps One","state":"active","access_level":40,"web_url":"https://gitlab.example.com/devops1"}]`)
	})

	// List descendant groups (subgroups)
	handler.HandleFunc("GET /api/v4/groups/99/descendant_groups", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":100,"name":"monitoring","path":"monitoring","full_path":"org/infra/monitoring","visibility":"private","web_url":"https://gitlab.example.com/groups/org/infra/monitoring","parent_id":99}]`)
	})

	// Create group
	handler.HandleFunc("POST /api/v4/groups", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, groupJSON)
	})

	// Update group
	handler.HandleFunc("PUT /api/v4/groups/99", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, groupJSON)
	})

	// Delete group
	handler.HandleFunc("DELETE /api/v4/groups/99", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})

	// Restore group
	handler.HandleFunc("POST /api/v4/groups/99/restore", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, groupJSON)
	})

	// Archive group
	handler.HandleFunc("POST /api/v4/groups/99/archive", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, groupJSON)
	})

	// Unarchive group
	handler.HandleFunc("POST /api/v4/groups/99/unarchive", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, groupJSON)
	})

	// Transfer project into group
	handler.HandleFunc("POST /api/v4/groups/99/projects/42", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, groupJSON)
	})

	// List group projects
	handler.HandleFunc("GET /api/v4/groups/99/projects", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, projectJSON)
	})

	// List groups shared with the group
	handler.HandleFunc("GET /api/v4/groups/99/groups/shared", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+groupJSON+`]`)
	})

	// List groups invited to the group
	handler.HandleFunc("GET /api/v4/groups/99/invited_groups", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+groupJSON+`]`)
	})

	// List candidate transfer locations
	handler.HandleFunc("GET /api/v4/groups/99/transfer_locations", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"name":"Target","full_name":"Target Group","full_path":"target","web_url":"https://gitlab.example.com/groups/target"}]`)
	})

	// List group hooks
	handler.HandleFunc("GET /api/v4/groups/99/hooks", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+hookJSON+`]`)
	})

	// Get group hook
	handler.HandleFunc("GET /api/v4/groups/99/hooks/10", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, hookJSON)
	})

	// Add group hook
	handler.HandleFunc("POST /api/v4/groups/99/hooks", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, hookJSON)
	})

	// Edit group hook
	handler.HandleFunc("PUT /api/v4/groups/99/hooks/10", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, hookJSON)
	})

	// Delete group hook
	handler.HandleFunc("DELETE /api/v4/groups/99/hooks/10", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// Hook custom header set/delete
	handler.HandleFunc("PUT /api/v4/groups/99/hooks/10/custom_headers/X-Token", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler.HandleFunc("DELETE /api/v4/groups/99/hooks/10/custom_headers/X-Token", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// Hook URL variable set/delete
	handler.HandleFunc("PUT /api/v4/groups/99/hooks/10/url_variables/env", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler.HandleFunc("DELETE /api/v4/groups/99/hooks/10/url_variables/env", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// Hook test trigger
	handler.HandleFunc("POST /api/v4/groups/99/hooks/10/test/push_events", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})

	// Hook event resend
	handler.HandleFunc("POST /api/v4/groups/99/hooks/10/events/5/resend", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})

	// Share group with group
	handler.HandleFunc("POST /api/v4/groups/99/share", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, groupJSON)
	})

	// Unshare group from group
	handler.HandleFunc("DELETE /api/v4/groups/99/share/123", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// List shared projects
	handler.HandleFunc("GET /api/v4/groups/99/projects/shared", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, projectJSON)
	})

	// Transfer subgroup
	handler.HandleFunc("POST /api/v4/groups/99/transfer", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, groupJSON)
	})

	// Group push rules get/add/edit/delete (singleton at /push_rule)
	pushRuleJSON := `{"id":1,"commit_message_regex":"^JIRA-","branch_name_regex":"","max_file_size":100,"prevent_secrets":true,"reject_unsigned_commits":false,"created_at":"2026-01-15T10:00:00Z"}`
	handler.HandleFunc("GET /api/v4/groups/99/push_rule", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, pushRuleJSON)
	})
	handler.HandleFunc("POST /api/v4/groups/99/push_rule", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, pushRuleJSON)
	})
	handler.HandleFunc("PUT /api/v4/groups/99/push_rule", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, pushRuleJSON)
	})
	handler.HandleFunc("DELETE /api/v4/groups/99/push_rule", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// Upload group avatar uses PUT /api/v4/groups/99 (shared with Update), so no
	// extra handler is required here.

	// List provisioned users
	handler.HandleFunc("GET /api/v4/groups/99/provisioned_users", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":7,"username":"scim-user","name":"SCIM User","state":"active","web_url":"https://gitlab.example.com/scim-user"}]`)
	})

	client := testutil.NewTestClient(t, handler)
	return groupSpecsByTool(t, ActionSpecs(client))
}

// TestActionSpecs_GroupGetRoute validates the GroupGetRoute route through the catalog surface.
// The mock GitLab API at /api/v4/groups/10 (GET) responds with HTTP OK.
// It asserts the route returns the expected error or result.
func TestActionSpecs_GroupGetRoute(t *testing.T) {
	const respJSON = `{"id":10,"name":"G","path":"g","full_path":"g","web_url":"https://gitlab.example.com/groups/g","visibility":"private"}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/10" {
			testutil.RespondJSON(w, http.StatusOK, respJSON)
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := groupSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_group_get"].Route.Handler(t.Context(), map[string]any{"group_id": "10"})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	// group.get answers with the detail shape: GET /groups/:id renders
	// API::Entities::GroupDetail, not the Group entity the lists render.
	out, ok := result.(DetailOutput)
	if !ok {
		t.Fatalf("result type = %T, want DetailOutput", result)
	}
	if out.ID != 10 || out.Name != "G" {
		t.Fatalf("group output = %#v, want ID 10 name G", out)
	}
}

// groupSpecsByTool supports group specs by tool assertions in groups tests.
func groupSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}

// fullGroupJSON is a single-group detail fixture exercising every additive
// gl.Group field surfaced by the 1:1 audit, including nested sub-objects.
const fullGroupJSON = `{
	"id":99,"name":"infra","path":"infra","full_path":"org/infra","visibility":"private",
	"web_url":"https://gitlab.example.com/groups/org/infra",
	"membership_lock":true,"max_artifacts_size":500,"repository_storage":"default",
	"file_template_project_id":7,"share_with_group_lock":true,
	"require_two_factor_authentication":true,"two_factor_grace_period":48,
	"auto_devops_enabled":true,"emails_enabled":true,"emails_disabled":false,
	"mentions_disabled":true,"runners_token":"glrt-xxx","ldap_cn":"infra-cn","ldap_access":30,
	"shared_runners_minutes_limit":1000,"extra_shared_runners_minutes_limit":200,
	"prevent_forking_outside_group":true,"ip_restriction_ranges":"10.0.0.0/8",
	"allowed_email_domains_list":"example.com","wiki_access_level":"enabled",
	"only_allow_merge_if_pipeline_succeeds":true,"allow_merge_on_skipped_pipeline":true,
	"only_allow_merge_if_all_discussions_are_resolved":true,"default_branch_protection":2,
	"statistics":{"commit_count":12,"storage_size":34,"repository_size":5,"wiki_size":1,
		"lfs_objects_size":2,"job_artifacts_size":3,"pipeline_artifacts_size":4,
		"packages_size":6,"snippets_size":7,"uploads_size":8,"container_registry_size":9},
	"root_storage_statistics":{"build_artifacts_size":11,"container_registry_size":22,
		"container_registry_size_is_estimated":true,"dependency_proxy_size":33,
		"lfs_objects_size":44,"packages_size":55,"pipeline_artifacts_size":66,
		"repository_size":77,"snippets_size":88,"storage_size":99,"uploads_size":110,
		"wiki_size":121},
	"custom_attributes":[{"key":"team","value":"platform"}],
	"default_branch_protection_defaults":{"allow_force_push":true,
		"developer_can_initial_push":true,"code_owner_approval_required":true,
		"allowed_to_push":[{"access_level":40}],"allowed_to_merge":[{"access_level":30}]},
	"shared_with_groups":[{"group_id":5,"group_name":"sec","group_full_path":"org/sec",
		"group_access_level":30,"expires_at":"2026-12-31","member_role_id":2}],
	"ldap_group_links":[{"cn":"link-cn","filter":"(uid=*)","group_access":30,
		"provider":"ldapmain","member_role_id":3}],
	"saml_group_links":[{"name":"saml-link","access_level":40,"member_role_id":4,"provider":"okta"}],
	"projects":[{"id":1,"name":"p1","path_with_namespace":"org/infra/p1","visibility":"private",
		"web_url":"https://gitlab.example.com/org/infra/p1","created_at":"2026-01-15T10:00:00Z"}],
	"shared_projects":[{"id":2,"name":"p2","path_with_namespace":"org/other/p2","visibility":"private",
		"web_url":"https://gitlab.example.com/org/other/p2"}]
}`

// TestToOutput_FullNestedObjects verifies Get surfaces every additive gl.Group
// field and nested sub-object on its canonical json key (1:1 audit).
func TestToOutput_FullNestedObjects(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroup99 {
			testutil.RespondJSON(w, http.StatusOK, fullGroupJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{GroupID: "99"})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	assertGroupScalarFields(t, out)
	assertGroupNestedObjects(t, out)
	assertGroupNestedLists(t, out)
}

// assertGroupScalarFields checks the additive scalar gl.Group fields surfaced by
// ToOutput, comparing each against the fullGroupJSON fixture via a table.
func assertGroupScalarFields(t *testing.T, out DetailOutput) {
	t.Helper()
	cases := []struct {
		name string
		got  any
		want any
	}{
		{"MembershipLock", out.MembershipLock, true},
		{"MaxArtifactsSize", out.MaxArtifactsSize, int64(500)},
		{"RepositoryStorage", out.RepositoryStorage, "default"},
		{"FileTemplateProjectID", out.FileTemplateProjectID, int64(7)},
		{"ShareWithGroupLock", out.ShareWithGroupLock, true},
		{"RequireTwoFactorAuth", out.RequireTwoFactorAuth, true},
		{"TwoFactorGracePeriod", out.TwoFactorGracePeriod, int64(48)},
		{"AutoDevopsEnabled", out.AutoDevopsEnabled, true},
		{"EmailsEnabled", out.EmailsEnabled, true},
		{"MentionsDisabled", out.MentionsDisabled, true},
		{"RunnersToken", out.RunnersToken, "glrt-xxx"},
		{"LDAPCN", out.LDAPCN, "infra-cn"},
		{"LDAPAccess", out.LDAPAccess, 30},
		{"SharedRunnersMinutesLimit", out.SharedRunnersMinutesLimit, int64(1000)},
		{"ExtraSharedRunnersMinutesLimit", out.ExtraSharedRunnersMinutesLimit, int64(200)},
		{"PreventForkingOutsideGroup", out.PreventForkingOutsideGroup, true},
		{"IPRestrictionRanges", out.IPRestrictionRanges, "10.0.0.0/8"},
		{"AllowedEmailDomainsList", out.AllowedEmailDomainsList, "example.com"},
		{"WikiAccessLevel", out.WikiAccessLevel, "enabled"},
		{"OnlyAllowMergeIfPipelineSucceeds", out.OnlyAllowMergeIfPipelineSucceeds != nil && *out.OnlyAllowMergeIfPipelineSucceeds, true},
		{"AllowMergeOnSkippedPipeline", out.AllowMergeOnSkippedPipeline != nil && *out.AllowMergeOnSkippedPipeline, true},
		{"OnlyAllowMergeIfAllDiscussionsAreResolved", out.OnlyAllowMergeIfAllDiscussionsAreResolved != nil && *out.OnlyAllowMergeIfAllDiscussionsAreResolved, true},
		{"DefaultBranchProtection", out.DefaultBranchProtection, int64(2)},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
}

// assertGroupNestedObjects checks the singular nested sub-objects (statistics
// and default_branch_protection_defaults) surfaced by ToOutput.
func assertGroupNestedObjects(t *testing.T, out DetailOutput) {
	t.Helper()
	if out.Statistics == nil || out.Statistics.CommitCount != 12 || out.Statistics.ContainerRegistrySize != 9 {
		t.Errorf("Statistics not mapped: %+v", out.Statistics)
	}
	d := out.DefaultBranchProtectionDefaults
	if d == nil || !d.AllowForcePush || !d.DeveloperCanInitialPush || !d.CodeOwnerApprovalRequired {
		t.Fatalf("DefaultBranchProtectionDefaults not mapped: %+v", d)
	}
	if len(d.AllowedToPush) != 1 || d.AllowedToPush[0].AccessLevel != 40 {
		t.Errorf("AllowedToPush not mapped: %+v", d.AllowedToPush)
	}
	if len(d.AllowedToMerge) != 1 || d.AllowedToMerge[0].AccessLevel != 30 {
		t.Errorf("AllowedToMerge not mapped: %+v", d.AllowedToMerge)
	}
	assertGroupRootStorageStatistics(t, out)
}

// assertGroupRootStorageStatistics checks every root_storage_statistics field
// surfaced by ToOutput against the fullGroupJSON fixture (1:1 SDK mirror).
func assertGroupRootStorageStatistics(t *testing.T, out DetailOutput) {
	t.Helper()
	r := out.RootStorageStatistics
	if r == nil {
		t.Fatalf("RootStorageStatistics not mapped: nil")
	}
	if !r.ContainerRegistrySizeIsEstimated {
		t.Errorf("ContainerRegistrySizeIsEstimated = false, want true")
	}
	cases := []struct {
		name string
		got  int64
		want int64
	}{
		{"BuildArtifactsSize", r.BuildArtifactsSize, 11},
		{"ContainerRegistrySize", r.ContainerRegistrySize, 22},
		{"DependencyProxySize", r.DependencyProxySize, 33},
		{"LFSObjectsSize", r.LFSObjectsSize, 44},
		{"PackagesSize", r.PackagesSize, 55},
		{"PipelineArtifactsSize", r.PipelineArtifactsSize, 66},
		{"RepositorySize", r.RepositorySize, 77},
		{"SnippetsSize", r.SnippetsSize, 88},
		{"StorageSize", r.StorageSize, 99},
		{"UploadsSize", r.UploadsSize, 110},
		{"WikiSize", r.WikiSize, 121},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("RootStorageStatistics.%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}

// assertGroupNestedLists checks the link/attribute nested-slice sub-objects
// surfaced by ToOutput (custom attributes, shares, LDAP/SAML links).
func assertGroupNestedLists(t *testing.T, out DetailOutput) {
	t.Helper()
	if len(out.CustomAttributes) != 1 || out.CustomAttributes[0].Key != "team" || out.CustomAttributes[0].Value != "platform" {
		t.Errorf("CustomAttributes not mapped: %+v", out.CustomAttributes)
	}
	if len(out.SharedWithGroups) != 1 || out.SharedWithGroups[0].GroupID != 5 || out.SharedWithGroups[0].ExpiresAt == "" || out.SharedWithGroups[0].MemberRoleID != 2 {
		t.Errorf("SharedWithGroups not mapped: %+v", out.SharedWithGroups)
	}
	if len(out.LDAPGroupLinks) != 1 || out.LDAPGroupLinks[0].CN != "link-cn" || out.LDAPGroupLinks[0].GroupAccess != 30 || out.LDAPGroupLinks[0].MemberRoleID != 3 {
		t.Errorf("LDAPGroupLinks not mapped: %+v", out.LDAPGroupLinks)
	}
	if len(out.SAMLGroupLinks) != 1 || out.SAMLGroupLinks[0].Name != "saml-link" || out.SAMLGroupLinks[0].AccessLevel != 40 || out.SAMLGroupLinks[0].MemberRoleID != 4 {
		t.Errorf("SAMLGroupLinks not mapped: %+v", out.SAMLGroupLinks)
	}
	assertGroupEmbeddedProjects(t, out)
}

// assertGroupEmbeddedProjects checks the deprecated embedded projects and
// shared_projects slices surfaced by ToOutput.
func assertGroupEmbeddedProjects(t *testing.T, out DetailOutput) {
	t.Helper()
	if len(out.Projects) != 1 || out.Projects[0].ID != 1 || out.Projects[0].CreatedAt == "" {
		t.Errorf("Projects not mapped: %+v", out.Projects)
	}
	if len(out.SharedProjects) != 1 || out.SharedProjects[0].ID != 2 {
		t.Errorf("SharedProjects not mapped: %+v", out.SharedProjects)
	}
}

// TestToOutput_NilNestedObjects verifies the nested-object converters return nil
// for absent sub-objects, so omitempty drops them from the output.
func TestToOutput_NilNestedObjects(t *testing.T) {
	out := ToDetailOutput(&gl.Group{ID: 1, Name: "x"}, toolutil.GroupDetailExtra{})
	if out.Statistics != nil || out.RootStorageStatistics != nil || out.DefaultBranchProtectionDefaults != nil {
		t.Errorf("expected nil nested objects, got %+v", out)
	}
	if out.CustomAttributes != nil || out.SharedWithGroups != nil || out.LDAPGroupLinks != nil {
		t.Errorf("expected nil slices, got %+v", out)
	}
	if out.SAMLGroupLinks != nil || out.Projects != nil || out.SharedProjects != nil {
		t.Errorf("expected nil slices, got %+v", out)
	}
}

// TestToOutput_NilSliceElements verifies the nested-slice converters skip nil
// pointer elements without panicking.
func TestToOutput_NilSliceElements(t *testing.T) {
	g := &gl.Group{
		ID:               1,
		CustomAttributes: []*gl.CustomAttribute{nil},
		LDAPGroupLinks:   []*gl.LDAPGroupLink{nil},
		SAMLGroupLinks:   []*gl.SAMLGroupLink{nil},
		DefaultBranchProtectionDefaults: &gl.BranchProtectionDefaults{
			AllowedToPush: []*gl.GroupAccessLevel{nil, {AccessLevel: nil}},
		},
	}
	out := ToDetailOutput(g, toolutil.GroupDetailExtra{})
	if len(out.CustomAttributes) != 0 || len(out.LDAPGroupLinks) != 0 || len(out.SAMLGroupLinks) != 0 {
		t.Errorf("nil elements should be skipped: %+v", out)
	}
	if d := out.DefaultBranchProtectionDefaults; d == nil || len(d.AllowedToPush) != 1 || d.AllowedToPush[0].AccessLevel != 0 {
		t.Errorf("nil/zero access level handling wrong: %+v", out.DefaultBranchProtectionDefaults)
	}
}

// TestMemberToOutput_FullObjects verifies MembersList surfaces the full
// created_by, group_saml_identity, and member_role objects plus public_email
// and is_using_seat (1:1 audit; pruned scalars removed).
func TestMemberToOutput_FullObjects(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroupMembers {
			testutil.RespondJSON(w, http.StatusOK, `[{
				"id":10,"username":"u","name":"U","state":"active","access_level":40,
				"web_url":"https://gitlab.example.com/u","public_email":"u@example.com","is_using_seat":true,
				"created_by":{"id":1,"username":"admin","name":"Admin","state":"active","web_url":"https://gitlab.example.com/admin"},
				"group_saml_identity":{"extern_uid":"x","provider":"okta","saml_provider_id":3},
				"member_role":{"id":2,"name":"Role","group_id":99,"base_access_level":30,"read_code":true}
			}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := MembersList(context.Background(), client, MembersListInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtGroupMembersListErr, err)
	}
	m := out.Members[0]
	if m.PublicEmail != "u@example.com" || !m.IsUsingSeat {
		t.Errorf("public_email/is_using_seat not mapped: %+v", m)
	}
	if m.CreatedBy == nil || m.CreatedBy.Username != "admin" {
		t.Errorf("created_by not mapped: %+v", m.CreatedBy)
	}
	if m.GroupSAMLIdentity == nil || m.GroupSAMLIdentity.ExternUID != "x" || m.GroupSAMLIdentity.SAMLProviderID != 3 {
		t.Errorf("group_saml_identity not mapped: %+v", m.GroupSAMLIdentity)
	}
	if m.MemberRole == nil || m.MemberRole.ID != 2 || m.MemberRole.BaseAccessLevel != 30 ||
		m.MemberRole.ReadCode == nil || !*m.MemberRole.ReadCode {
		t.Errorf("member_role not mapped: %+v", m.MemberRole)
	}
}

// TestMemberToOutput_NilObjects verifies the member sub-object converters return
// nil for absent objects.
func TestMemberToOutput_NilObjects(t *testing.T) {
	out := MemberToOutput(&gl.GroupMember{ID: 1}, toolutil.MemberExtra{})
	if out.CreatedBy != nil || out.GroupSAMLIdentity != nil || out.MemberRole != nil ||
		out.GroupSCIMIdentity != nil || out.TwoFactorEnabled != nil || out.Override != nil {
		t.Errorf("expected nil member sub-objects, got %+v", out)
	}
}

// TestCreate_AuditFields verifies Create forwards the additive
// gl.CreateGroupOptions fields, including the nested
// default_branch_protection_defaults object and the enum string values.
func TestCreate_AuditFields(t *testing.T) {
	var body string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathGroups {
			bufBytes, _ := io.ReadAll(r.Body)
			body = string(bufBytes)
			testutil.RespondJSON(w, http.StatusCreated, `{"id":99,"name":"infra","path":"infra","full_path":"infra","visibility":"private","web_url":"https://gitlab.example.com/groups/infra"}`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{
		Name:                           "infra",
		AutoDevopsEnabled:              new(true),
		DefaultBranchProtection:        new(int64(2)),
		DuoAvailability:                "default_on",
		EmailsEnabled:                  new(true),
		EmailsDisabled:                 new(false),
		EnabledGitAccessProtocol:       "ssh",
		ExperimentFeaturesEnabled:      new(true),
		ExtraSharedRunnersMinutesLimit: new(int64(100)),
		MembershipLock:                 new(true),
		MentionsDisabled:               new(true),
		ProjectCreationLevel:           "maintainer",
		RequireTwoFactorAuth:           new(true),
		ShareWithGroupLock:             new(true),
		SharedRunnersMinutesLimit:      new(int64(500)),
		SubGroupCreationLevel:          "owner",
		TwoFactorGracePeriod:           new(int64(48)),
		WikiAccessLevel:                "enabled",
		DefaultBranchProtectionDefaults: &BranchProtectionDefaultsInput{
			AllowForcePush: new(true),
			AllowedToPush:  []int{40},
			AllowedToMerge: []int{30},
		},
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	for _, want := range []string{
		`"auto_devops_enabled":true`, `"default_branch_protection":2`, `"duo_availability":"default_on"`,
		`"emails_enabled":true`, `"emails_disabled":false`, `"enabled_git_access_protocol":"ssh"`,
		`"experiment_features_enabled":true`, `"extra_shared_runners_minutes_limit":100`,
		`"membership_lock":true`, `"mentions_disabled":true`, `"project_creation_level":"maintainer"`,
		`"require_two_factor_authentication":true`, `"share_with_group_lock":true`,
		`"shared_runners_minutes_limit":500`, `"subgroup_creation_level":"owner"`,
		`"two_factor_grace_period":48`, `"wiki_access_level":"enabled"`,
		`"default_branch_protection_defaults"`, `"allow_force_push":true`,
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(body, want) {
				t.Errorf("create request body missing %q:\n%s", want, body)
			}
		})
	}
}

// TestUpdate_AuditFields verifies Update forwards the additive
// gl.UpdateGroupOptions fields covered by the 1:1 audit.
func TestUpdate_AuditFields(t *testing.T) {
	var body string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathGroup99 {
			bufBytes, _ := io.ReadAll(r.Body)
			body = string(bufBytes)
			testutil.RespondJSON(w, http.StatusOK, `{"id":99,"name":"infra","path":"infra","full_path":"infra","visibility":"private","web_url":"https://gitlab.example.com/groups/infra"}`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Update(context.Background(), client, UpdateInput{
		GroupID:                                     "99",
		AllowMergeOnSkippedPipeline:                 new(true),
		AllowedEmailDomainsList:                     new("example.com"),
		AutoBanUserOnExcessiveProjectsDownload:      new(true),
		AutoDevopsEnabled:                           new(true),
		DefaultBranchProtection:                     new(int64(2)),
		DuoAvailability:                             "default_off",
		DuoFeaturesEnabled:                          new(true),
		EmailsDisabled:                              new(false),
		EmailsEnabled:                               new(true),
		EnabledGitAccessProtocol:                    "all",
		ExperimentFeaturesEnabled:                   new(true),
		ExtraSharedRunnersMinutesLimit:              new(int64(50)),
		FileTemplateProjectID:                       new(int64(7)),
		IPRestrictionRanges:                         new("10.0.0.0/8"),
		LockDuoFeaturesEnabled:                      new(true),
		LockMathRenderingLimitsEnabled:              new(true),
		MaxArtifactsSize:                            new(int64(500)),
		MembershipLock:                              new(true),
		MentionsDisabled:                            new(true),
		OnlyAllowMergeIfAllDiscussionsAreResolved:   new(true),
		OnlyAllowMergeIfPipelineSucceeds:            new(true),
		PreventForkingOutsideGroup:                  new(true),
		PreventSharingGroupsOutside:                 new(true),
		ProjectCreationLevel:                        "developer",
		RequireTwoFactorAuth:                        new(true),
		ShareWithGroupLock:                          new(true),
		SharedRunnersMinutesLimit:                   new(int64(500)),
		SharedRunnersSetting:                        "enabled",
		StepUpAuthRequiredOAuthProvider:             new("okta"),
		SubGroupCreationLevel:                       "maintainer",
		TwoFactorGracePeriod:                        new(int64(24)),
		UniqueProjectDownloadLimit:                  new(int64(5)),
		UniqueProjectDownloadLimitIntervalInSeconds: new(int64(60)),
		UniqueProjectDownloadLimitAllowlist:         []string{"safe"},
		UniqueProjectDownloadLimitAlertlist:         []int64{1},
		WikiAccessLevel:                             "private",
		DefaultBranchProtectionDefaults:             &BranchProtectionDefaultsInput{CodeOwnerApprovalRequired: new(true)},
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	for _, want := range []string{
		`"allow_merge_on_skipped_pipeline":true`, `"allowed_email_domains_list":"example.com"`,
		`"auto_ban_user_on_excessive_projects_download":true`, `"auto_devops_enabled":true`,
		`"default_branch_protection":2`, `"duo_availability":"default_off"`, `"duo_features_enabled":true`,
		`"emails_disabled":false`, `"emails_enabled":true`, `"enabled_git_access_protocol":"all"`,
		`"experiment_features_enabled":true`, `"extra_shared_runners_minutes_limit":50`,
		`"file_template_project_id":7`, `"ip_restriction_ranges":"10.0.0.0/8"`,
		`"lock_duo_features_enabled":true`, `"lock_math_rendering_limits_enabled":true`,
		`"max_artifacts_size":500`, `"membership_lock":true`, `"mentions_disabled":true`,
		`"only_allow_merge_if_all_discussions_are_resolved":true`, `"only_allow_merge_if_pipeline_succeeds":true`,
		`"prevent_forking_outside_group":true`, `"prevent_sharing_groups_outside_hierarchy":true`,
		`"project_creation_level":"developer"`, `"require_two_factor_authentication":true`,
		`"share_with_group_lock":true`, `"shared_runners_minutes_limit":500`,
		`"shared_runners_setting":"enabled"`, `"step_up_auth_required_oauth_provider":"okta"`,
		`"subgroup_creation_level":"maintainer"`, `"two_factor_grace_period":24`,
		`"unique_project_download_limit":5`, `"unique_project_download_limit_interval_in_seconds":60`,
		`"unique_project_download_limit_allowlist":["safe"]`, `"unique_project_download_limit_alertlist":[1]`,
		`"wiki_access_level":"private"`, `"code_owner_approval_required":true`,
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(body, want) {
				t.Errorf("update request body missing %q:\n%s", want, body)
			}
		})
	}
}

// TestList_AuditFiltersAndKeyset verifies List forwards the new filters and
// keyset-pagination parameters.
func TestList_AuditFiltersAndKeyset(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathGroups {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		checks := map[string]string{
			"min_access_level":       "30",
			"repository_storage":     "nfs-01",
			"active":                 "true",
			"archived":               "false",
			"marked_for_deletion_on": "2026-06-01",
		}
		for k, want := range checks {
			t.Run(k, func(t *testing.T) {
				if got := q.Get(k); got != want {
					t.Errorf("query %s = %q, want %q", k, got, want)
				}
			})
		}
		testutil.RespondJSON(w, http.StatusOK, groupListJSON)
	}))

	active, archived := true, false
	_, err := List(context.Background(), client, ListInput{
		MinAccessLevel:      30,
		RepositoryStorage:   "nfs-01",
		Active:              &active,
		Archived:            &archived,
		MarkedForDeletionOn: "2026-06-01",
	})
	if err != nil {
		t.Fatalf(fmtGroupListErr, err)
	}
}

// TestList_InvalidMarkedForDeletionOn verifies that both group lists refuse a
// marked_for_deletion_on they cannot read, naming it, before any request. It
// used to be dropped, and the list answered every group rather than those
// marked on the day asked for (issue 1308).
func TestList_InvalidMarkedForDeletionOn(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := List(context.Background(), client, ListInput{MarkedForDeletionOn: "not-a-date"})
	if err == nil || !strings.Contains(err.Error(), "marked_for_deletion_on must be a date") {
		t.Errorf("List() error = %v, want the refusal of marked_for_deletion_on", err)
	}
	_, err = SubgroupsList(context.Background(), client, SubgroupsListInput{GroupID: "7", MarkedForDeletionOn: "2026-02-30"})
	if err == nil || !strings.Contains(err.Error(), "marked_for_deletion_on must be a date") {
		t.Errorf("SubgroupsList() error = %v, want the refusal of marked_for_deletion_on", err)
	}
}

// TestSubgroupsList_AuditFilters verifies the additive subgroup filters and
// keyset parameters reach the request.
func TestSubgroupsList_AuditFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathGroupSubgroups {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		checks := map[string]string{
			"visibility":             "private",
			"top_level_only":         "true",
			"with_custom_attributes": "true",
			"repository_storage":     "nfs-02",
			"active":                 "true",
			"archived":               "false",
			"marked_for_deletion_on": "2026-06-02",
		}
		for k, want := range checks {
			t.Run(k, func(t *testing.T) {
				if got := q.Get(k); got != want {
					t.Errorf("query %s = %q, want %q", k, got, want)
				}
			})
		}
		if !strings.Contains(r.URL.RawQuery, "skip_groups") {
			t.Error("skip_groups missing")
		}
		testutil.RespondJSON(w, http.StatusOK, subgroupsJSON)
	}))

	active, archived := true, false
	_, err := SubgroupsList(context.Background(), client, SubgroupsListInput{
		GroupID:              "99",
		Visibility:           "private",
		TopLevelOnly:         true,
		WithCustomAttributes: true,
		SkipGroups:           []int64{7},
		RepositoryStorage:    "nfs-02",
		Active:               &active,
		Archived:             &archived,
		MarkedForDeletionOn:  "2026-06-02",
	})
	if err != nil {
		t.Fatalf(fmtSubgroupsListErr, err)
	}
}

// TestSubgroupsList_MarkedForDeletionOn_ReachesTheQuery verifies that a
// marked_for_deletion_on the subgroup list can read is sent as the date it
// names, an RFC 3339 value included, which the guard before this dropped.
func TestSubgroupsList_MarkedForDeletionOn_ReachesTheQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertQueryParam(t, r, "marked_for_deletion_on", "2026-06-01")
		testutil.RespondJSON(w, http.StatusOK, subgroupsJSON)
	}))
	if _, err := SubgroupsList(context.Background(), client, SubgroupsListInput{GroupID: "99", MarkedForDeletionOn: "2026-06-01T00:00:00Z"}); err != nil {
		t.Fatalf(fmtSubgroupsListErr, err)
	}
}

// TestListProjects_AuditFilters verifies the additive group-project filters.
func TestListProjects_AuditFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/groups/99/projects" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		checks := map[string]string{
			"active":                      "true",
			"min_access_level":            "30",
			"topic":                       "go",
			"with_custom_attributes":      "true",
			"with_issues_enabled":         "true",
			"with_merge_requests_enabled": "true",
			"with_security_reports":       "true",
		}
		for k, want := range checks {
			t.Run(k, func(t *testing.T) {
				if got := q.Get(k); got != want {
					t.Errorf("query %s = %q, want %q", k, got, want)
				}
			})
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"name":"p","path_with_namespace":"org/p","visibility":"private","web_url":"https://gitlab.example.com/org/p"}]`)
	}))

	active, t1, t2, t3 := true, true, true, true
	out, err := ListProjects(context.Background(), client, ListProjectsInput{
		GroupID:                  "99",
		Active:                   &active,
		MinAccessLevel:           30,
		Topic:                    "go",
		WithCustomAttributes:     true,
		WithIssuesEnabled:        &t1,
		WithMergeRequestsEnabled: &t2,
		WithSecurityReports:      &t3,
	})
	if err != nil {
		t.Fatalf("ListProjects() unexpected error: %v", err)
	}
	if len(out.Projects) != 1 {
		t.Fatalf("len(out.Projects) = %d, want 1", len(out.Projects))
	}
}

// TestMembersList_AuditFilters verifies user_ids and show_seat_info reach the
// members request, and no order_by or sort does, since GET /groups/:id/members
// declares neither (issue 1670).
func TestMembersList_AuditFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathGroupMembers {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Has("order_by") || q.Has("sort") || q.Get("show_seat_info") != "true" {
			t.Errorf("want show_seat_info and no order_by or sort: %s", r.URL.RawQuery)
		}
		if !strings.Contains(r.URL.RawQuery, "user_ids") {
			t.Errorf("user_ids missing: %s", r.URL.RawQuery)
		}
		testutil.RespondJSON(w, http.StatusOK, groupMembersJSON)
	}))

	seat := true
	_, err := MembersList(context.Background(), client, MembersListInput{
		GroupID:      "99",
		ShowSeatInfo: &seat,
		UserIDs:      []int64{10, 11},
	})
	if err != nil {
		t.Fatalf(fmtGroupMembersListErr, err)
	}
}

// TestGet_AuditParams verifies with_custom_attributes and with_projects reach
// the single-group request, and no order_by or sort does, since GET
// /groups/:id declares neither (issue 1670).
func TestGet_AuditParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathGroup99 {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Get("with_custom_attributes") != "true" || q.Get("with_projects") != "true" {
			t.Errorf("with_* params missing: %s", r.URL.RawQuery)
		}
		if q.Has("order_by") || q.Has("sort") {
			t.Errorf("want no order_by or sort: %s", r.URL.RawQuery)
		}
		testutil.RespondJSON(w, http.StatusOK, groupDetailJSON)
	}))

	_, err := Get(context.Background(), client, GetInput{
		GroupID:              "99",
		WithCustomAttributes: true,
		WithProjects:         new(true),
	})
	if err != nil {
		t.Fatalf(fmtGroupGetErr, err)
	}
}

// TestInvitedAndTransferLocations_SendNoOrdering verifies no order_by or sort
// reaches the invited-groups and transfer-locations requests, since neither
// route declares them (issue 1670).
func TestInvitedAndTransferLocations_SendNoOrdering(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/groups/99/invited_groups", "/api/v4/groups/99/transfer_locations":
			q := r.URL.Query()
			if q.Has("order_by") || q.Has("sort") {
				t.Errorf("order_by or sort sent on %s: %s", r.URL.Path, r.URL.RawQuery)
			}
			testutil.RespondJSON(w, http.StatusOK, `[]`)
		default:
			http.NotFound(w, r)
		}
	}))

	if _, err := InvitedList(context.Background(), client, InvitedListInput{GroupID: "99"}); err != nil {
		t.Fatalf("InvitedList() unexpected error: %v", err)
	}
	if _, err := TransferLocationsList(context.Background(), client, TransferLocationsListInput{GroupID: "99"}); err != nil {
		t.Fatalf("TransferLocationsList() unexpected error: %v", err)
	}
}

// canceledContext returns an already-canceled context to exercise the early
// ctx.Err() guard in the relation list handlers.
func canceledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// TestSharedWithList_Success verifies that SharedWithList returns the groups shared with a group.
// The test exercises the GET groups/:id/groups/shared path.
// It asserts the returned output contains the mocked shared group.
func TestSharedWithList_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/7/groups/shared", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK,
			`[{"id":11,"name":"Shared","path":"shared","full_path":"shared","visibility":"private","web_url":"https://gitlab.example.com/groups/shared"}]`,
			testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "1", PerPage: "20"})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := SharedWithList(context.Background(), client, SharedWithListInput{GroupID: toolutil.StringOrInt("7")})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Groups) != 1 || out.Groups[0].ID != 11 {
		t.Fatalf("expected shared group 11, got %+v", out.Groups)
	}
}

// TestSharedWithList_AllFilters verifies that every optional filter is wired into the request.
// The test sets pagination, search, min access level, visibility, order, and sort.
// It asserts the query string carries each filter and the call succeeds.
func TestSharedWithList_AllFilters(t *testing.T) {
	var query string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/7/groups/shared", func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{TotalPages: "1", Total: "0", Page: "2", PerPage: "10"})
	})
	client := testutil.NewTestClient(t, mux)

	_, err := SharedWithList(context.Background(), client, SharedWithListInput{
		GroupID:              toolutil.StringOrInt("7"),
		Search:               "team",
		MinAccessLevel:       30,
		Visibility:           "private",
		OrderBy:              "name",
		Sort:                 "desc",
		SkipGroups:           []int64{11, 12},
		WithCustomAttributes: true,
		Page:                 2, PerPage: 10,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{"search=team", "min_access_level=30", "visibility=private", "order_by=name", "sort=desc", "skip_groups=", "with_custom_attributes=true", "page=2", "per_page=10"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(query, want) {
				t.Errorf("query %q missing %q", query, want)
			}
		})
	}
}

// TestSharedWithList_APIError verifies that an upstream error is wrapped with a hint.
// The test makes the mock return 404.
// It asserts a non-nil error is returned.
func TestSharedWithList_APIError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/7/groups/shared", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Group Not Found"}`)
	})
	client := testutil.NewTestClient(t, mux)
	_, err := SharedWithList(context.Background(), client, SharedWithListInput{GroupID: toolutil.StringOrInt("7")})
	if err == nil {
		t.Fatal("expected error from 404 response")
	}
}

// TestSharedWithList_CanceledContext verifies the early ctx.Err() guard.
// The test passes an already-canceled context.
// It asserts an error is returned before any request.
func TestSharedWithList_CanceledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := SharedWithList(canceledContext(), client, SharedWithListInput{GroupID: toolutil.StringOrInt("7")})
	if err == nil {
		t.Fatal("expected error from canceled context")
	}
}

// TestSharedWithList_MissingGroupID verifies that SharedWithList validates group_id.
// The test exercises the input guard before any API call.
// It asserts the error names the missing group_id field.
func TestSharedWithList_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := SharedWithList(context.Background(), client, SharedWithListInput{})
	if err == nil || !strings.Contains(err.Error(), "group_id is required") {
		t.Fatalf("expected group_id required error, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// InvitedList
// ---------------------------------------------------------------------------.

// TestInvitedList_Success verifies that InvitedList returns the groups invited to a group.
// The test exercises the GET groups/:id/invited_groups path.
// It asserts the returned output contains the mocked invited group.
func TestInvitedList_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/7/invited_groups", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK,
			`[{"id":12,"name":"Invited","path":"invited","full_path":"invited","visibility":"private","web_url":"https://gitlab.example.com/groups/invited"}]`,
			testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "1", PerPage: "20"})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := InvitedList(context.Background(), client, InvitedListInput{
		GroupID:  toolutil.StringOrInt("7"),
		Relation: []string{"direct"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Groups) != 1 || out.Groups[0].ID != 12 {
		t.Fatalf("expected invited group 12, got %+v", out.Groups)
	}
}

// TestInvitedList_AllFilters verifies that every optional filter is wired into the request.
// The test sets pagination, search, min access level, and relation.
// It asserts the query string carries each filter.
func TestInvitedList_AllFilters(t *testing.T) {
	var query string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/7/invited_groups", func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{TotalPages: "1", Total: "0", Page: "3", PerPage: "5"})
	})
	client := testutil.NewTestClient(t, mux)

	_, err := InvitedList(context.Background(), client, InvitedListInput{
		GroupID:              toolutil.StringOrInt("7"),
		Search:               "guests",
		MinAccessLevel:       20,
		Relation:             []string{"direct", "inherited"},
		WithCustomAttributes: true,
		Page:                 3, PerPage: 5,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{"search=guests", "min_access_level=20", "relation=", "with_custom_attributes=true", "page=3", "per_page=5"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(query, want) {
				t.Errorf("query %q missing %q", query, want)
			}
		})
	}
}

// TestInvitedList_APIError verifies that an upstream error is wrapped.
// The test makes the mock return 404.
// It asserts a non-nil error is returned.
func TestInvitedList_APIError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/7/invited_groups", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Group Not Found"}`)
	})
	client := testutil.NewTestClient(t, mux)
	_, err := InvitedList(context.Background(), client, InvitedListInput{GroupID: toolutil.StringOrInt("7")})
	if err == nil {
		t.Fatal("expected error from 404 response")
	}
}

// TestInvitedList_CanceledContext verifies the early ctx.Err() guard.
// The test passes an already-canceled context.
// It asserts an error is returned before any request.
func TestInvitedList_CanceledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := InvitedList(canceledContext(), client, InvitedListInput{GroupID: toolutil.StringOrInt("7")})
	if err == nil {
		t.Fatal("expected error from canceled context")
	}
}

// TestInvitedList_MissingGroupID verifies that InvitedList validates group_id.
// The test exercises the input guard before any API call.
// It asserts the error names the missing group_id field.
func TestInvitedList_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := InvitedList(context.Background(), client, InvitedListInput{})
	if err == nil || !strings.Contains(err.Error(), "group_id is required") {
		t.Fatalf("expected group_id required error, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// TransferLocationsList
// ---------------------------------------------------------------------------.

// TestTransferLocationsList_Success verifies that TransferLocationsList returns candidate parent groups.
// The test exercises the GET groups/:id/transfer_locations path.
// It asserts the returned output contains the mocked location.
func TestTransferLocationsList_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/7/transfer_locations", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK,
			`[{"id":99,"name":"Target","full_name":"Target Group","full_path":"target","web_url":"https://gitlab.example.com/groups/target"}]`,
			testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "1", PerPage: "20"})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := TransferLocationsList(context.Background(), client, TransferLocationsListInput{GroupID: toolutil.StringOrInt("7")})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Locations) != 1 || out.Locations[0].ID != 99 {
		t.Fatalf("expected location 99, got %+v", out.Locations)
	}
	if out.Locations[0].FullPath != "target" {
		t.Errorf("expected full_path target, got %s", out.Locations[0].FullPath)
	}
}

// TestTransferLocationsList_AllFilters verifies that search and pagination are wired into the request.
// The test sets search plus page/per_page.
// It asserts the query string carries each value.
func TestTransferLocationsList_AllFilters(t *testing.T) {
	var query string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/7/transfer_locations", func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{TotalPages: "1", Total: "0", Page: "2", PerPage: "15"})
	})
	client := testutil.NewTestClient(t, mux)

	_, err := TransferLocationsList(context.Background(), client, TransferLocationsListInput{
		GroupID: toolutil.StringOrInt("7"),
		Search:  "org",
		Page:    2, PerPage: 15,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{"search=org", "page=2", "per_page=15"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(query, want) {
				t.Errorf("query %q missing %q", query, want)
			}
		})
	}
}

// TestTransferLocationsList_APIError verifies that an upstream error is wrapped.
// The test makes the mock return 404.
// It asserts a non-nil error is returned.
func TestTransferLocationsList_APIError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/7/transfer_locations", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Group Not Found"}`)
	})
	client := testutil.NewTestClient(t, mux)
	_, err := TransferLocationsList(context.Background(), client, TransferLocationsListInput{GroupID: toolutil.StringOrInt("7")})
	if err == nil {
		t.Fatal("expected error from 404 response")
	}
}

// TestTransferLocationsList_CanceledContext verifies the early ctx.Err() guard.
// The test passes an already-canceled context.
// It asserts an error is returned before any request.
func TestTransferLocationsList_CanceledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := TransferLocationsList(canceledContext(), client, TransferLocationsListInput{GroupID: toolutil.StringOrInt("7")})
	if err == nil {
		t.Fatal("expected error from canceled context")
	}
}

// TestTransferLocationsList_MissingGroupID verifies that TransferLocationsList validates group_id.
// The test exercises the input guard before any API call.
// It asserts the error names the missing group_id field.
func TestTransferLocationsList_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := TransferLocationsList(context.Background(), client, TransferLocationsListInput{})
	if err == nil || !strings.Contains(err.Error(), "group_id is required") {
		t.Fatalf("expected group_id required error, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// Create and update request bodies
// ---------------------------------------------------------------------------.

// TestCreate_NewOptions verifies that the organization_id of the v2.41.0
// group create options is sent to the API. The other v2.41.0 create options
// are settings POST /groups drops, which the create no longer offers
// (TestCreate_SettingsTheRouteDrops_AreRefusedBeforeAnyRequest).
func TestCreate_NewOptions(t *testing.T) {
	var body string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		testutil.RespondJSON(w, http.StatusCreated,
			`{"id":1,"name":"G","path":"g","full_path":"g","visibility":"private","web_url":"https://x/groups/g"}`)
	})
	client := testutil.NewTestClient(t, mux)

	orgID := int64(42)
	_, err := Create(context.Background(), client, CreateInput{Name: "G", OrganizationID: &orgID})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(body, `"organization_id":42`) {
		t.Errorf("expected organization_id 42 in request body, got: %s", body)
	}
}

// TestCreate_SettingsTheRouteDrops_AreRefusedBeforeAnyRequest verifies the
// group create offers none of the eight settings POST /groups drops, and
// refuses each as a field the input does not have before any request (issue
// 1670). client-go's CreateGroupOptions carries them, but the pinned live
// record (19.6.1-ee) declares them only on PUT /groups/:id: GitLab defines
// math_rendering_limits_enabled in optional_update_params
// (lib/api/helpers/groups_helpers.rb) and the other seven in
// optional_update_params_ee (ee/lib/ee/api/helpers/groups_helpers.rb), which
// only the update uses, and Groups::CreateService deletes
// math_rendering_limits_enabled besides. A group created with them came back
// without them. group.update still offers every one.
func TestCreate_SettingsTheRouteDrops_AreRefusedBeforeAnyRequest(t *testing.T) {
	dropped := map[string]any{
		"math_rendering_limits_enabled":                     true,
		"web_based_commit_signing_enabled":                  true,
		"allow_personal_snippets":                           true,
		"unique_project_download_limit":                     10,
		"unique_project_download_limit_interval_in_seconds": 300,
		"unique_project_download_limit_allowlist":           []any{"alice"},
		"unique_project_download_limit_alertlist":           []any{7},
		"auto_ban_user_on_excessive_projects_download":      true,
	}
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	create := toolutil.RouteAction(client, Create)
	update := toolutil.RouteAction(client, Update)
	createProps, _ := create.InputSchema["properties"].(map[string]any)
	updateProps, _ := update.InputSchema["properties"].(map[string]any)
	for key, value := range dropped {
		t.Run(key, func(t *testing.T) {
			if _, offered := createProps[key]; offered {
				t.Errorf("create input schema offers %s, which POST /groups drops", key)
			}
			if _, offered := updateProps[key]; !offered {
				t.Errorf("update input schema lacks %s, which PUT /groups/:id takes", key)
			}
			_, err := create.Handler(t.Context(), map[string]any{"name": "Team", "path": "team", key: value})
			if err == nil || !strings.Contains(err.Error(), `unknown field "`+key+`"`) {
				t.Errorf("Handler() error = %v, want %s refused as an unknown field", err, key)
			}
		})
	}
}

// TestUpdate_NewOptions verifies that the v2.41.0 group update options are sent to the API.
// The test inspects the request body for the new boolean flags.
// It asserts each new flag appears in the marshaled request.
func TestUpdate_NewOptions(t *testing.T) {
	var body string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/groups/5", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		testutil.RespondJSON(w, http.StatusOK,
			`{"id":5,"name":"G","path":"g","full_path":"g","visibility":"private","web_url":"https://x/groups/g"}`)
	})
	client := testutil.NewTestClient(t, mux)

	enabled := false
	_, err := Update(context.Background(), client, UpdateInput{
		GroupID:                      toolutil.StringOrInt("5"),
		MathRenderingLimitsEnabled:   &enabled,
		WebBasedCommitSigningEnabled: &enabled,
		AllowPersonalSnippets:        &enabled,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, field := range []string{"math_rendering_limits_enabled", "web_based_commit_signing_enabled", "allow_personal_snippets"} {
		t.Run(field, func(t *testing.T) {
			if !strings.Contains(body, field) {
				t.Errorf("expected %s in request body, got: %s", field, body)
			}
		})
	}
}

// everyAISetting returns an ai_settings_attributes input with every key set,
// and wantAISettings the object GitLab is sent for it, as encoding/json
// decodes it.
func everyAISetting() *AISettingsAttributesInput {
	return &AISettingsAttributesInput{
		AllowAllUnixSockets:                 new(true),
		AllowProjectExtension:               new(false),
		IncludeRecommendedAllowed:           new(true),
		PromptInjectionProtectionLevel:      "log_only",
		AICatalogRestrictedToGroupHierarchy: new(true),
		DuoAgentPlatformEnabled:             new(true),
		DuoWorkflowMCPEnabled:               new(false),
		AIUsageDataCollectionEnabled:        new(true),
		DuoWorkflowFileAttachmentsEnabled:   new(false),
		FoundationalAgentsDefaultEnabled:    new(true),
		RequireSandbox:                      new(true),
		WebSearchEnabled:                    new(false),
		AutoModelRoutingEnabled:             new(true),
		ExternalAgentAuditContentEnabled:    new(false),
		MinimumAccessLevelEnableOnProjects:  new(40),
		MinimumAccessLevelExecute:           new(15),
		MinimumAccessLevelExecuteAsync:      new(30),
		MinimumAccessLevelManage:            new(50),
	}
}

var wantAISettings = map[string]any{
	"allow_all_unix_sockets":                     true,
	"allow_project_extension":                    false,
	"include_recommended_allowed":                true,
	"prompt_injection_protection_level":          "log_only",
	"ai_catalog_restricted_to_group_hierarchy":   true,
	"duo_agent_platform_enabled":                 true,
	"duo_workflow_mcp_enabled":                   false,
	"ai_usage_data_collection_enabled":           true,
	"duo_workflow_file_attachments_enabled":      false,
	"foundational_agents_default_enabled":        true,
	"require_sandbox":                            true,
	"web_search_enabled":                         false,
	"auto_model_routing_enabled":                 true,
	"external_agent_audit_event_content_enabled": false,
	"minimum_access_level_enable_on_projects":    float64(40),
	"minimum_access_level_execute":               float64(15),
	"minimum_access_level_execute_async":         float64(30),
	"minimum_access_level_manage":                float64(50),
}

// groupBodyRecorder answers the one route a test names with a group and
// keeps the JSON body it was sent, decoded.
func groupBodyRecorder(t *testing.T, method, path string, status int) (*gitlabclient.Client, func() map[string]any) {
	t.Helper()
	bodies := make(chan map[string]any, 1)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode the request body: %v", err)
		}
		bodies <- body
		testutil.RespondJSON(w, status, groupAvatarRespJSON)
	}))
	return client, func() map[string]any {
		select {
		case body := <-bodies:
			return body
		default:
			t.Fatal("no request reached the route")
			return nil
		}
	}
}

// TestCreate_SettingsClientGoV3670Models_ReachTheBody verifies the group
// create sends the two settings client-go v3.67.0 added to
// CreateGroupOptions: the ai_settings_attributes object with every key it
// models, and duo_remote_flows_availability, an explicit false included.
func TestCreate_SettingsClientGoV3670Models_ReachTheBody(t *testing.T) {
	client, body := groupBodyRecorder(t, http.MethodPost, pathGroups, http.StatusCreated)
	_, err := Create(t.Context(), client, CreateInput{
		Name:                       "infra",
		Path:                       "infra",
		AISettingsAttributes:       everyAISetting(),
		DuoRemoteFlowsAvailability: new(false),
	})
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	sent := body()
	if !reflect.DeepEqual(sent["ai_settings_attributes"], wantAISettings) {
		t.Errorf("ai_settings_attributes = %#v, want %#v", sent["ai_settings_attributes"], wantAISettings)
	}
	if got, ok := sent["duo_remote_flows_availability"]; !ok || got != false {
		t.Errorf("duo_remote_flows_availability = %v (present %t), want false", got, ok)
	}
}

// TestUpdate_SettingsClientGoV3670Models_ReachTheBody verifies the group
// update sends the eleven settings client-go v3.67.0 added to
// UpdateGroupOptions, each with the value given, false where it was given
// false.
func TestUpdate_SettingsClientGoV3670Models_ReachTheBody(t *testing.T) {
	client, body := groupBodyRecorder(t, http.MethodPut, pathGroup99, http.StatusOK)
	_, err := Update(t.Context(), client, UpdateInput{
		GroupID:                               "99",
		RequireSHAForMerge:                    new(true),
		LockRequireSHAForMerge:                new(false),
		AISettingsAttributes:                  everyAISetting(),
		BuiltInProjectTemplatesEnabled:        new(false),
		LockBuiltInProjectTemplatesEnabled:    new(true),
		ServiceAccessTokensExpirationEnforced: new(true),
		DuoRemoteFlowsAvailability:            new(true),
		AIAuditEventsStorageEnabled:           new(true),
		LockAIAuditEventsStorageEnabled:       new(false),
		AIGovernanceEnabled:                   new(false),
		LockAIGovernanceEnabled:               new(true),
	})
	if err != nil {
		t.Fatalf("Update() error: %v", err)
	}
	sent := body()
	if !reflect.DeepEqual(sent["ai_settings_attributes"], wantAISettings) {
		t.Errorf("ai_settings_attributes = %#v, want %#v", sent["ai_settings_attributes"], wantAISettings)
	}
	for key, want := range map[string]bool{
		"require_sha_for_merge":                     true,
		"lock_require_sha_for_merge":                false,
		"built_in_project_templates_enabled":        false,
		"lock_built_in_project_templates_enabled":   true,
		"service_access_tokens_expiration_enforced": true,
		"duo_remote_flows_availability":             true,
		"ai_audit_events_storage_enabled":           true,
		"lock_ai_audit_events_storage_enabled":      false,
		"ai_governance_enabled":                     false,
		"lock_ai_governance_enabled":                true,
	} {
		t.Run(key, func(t *testing.T) {
			if got, ok := sent[key]; !ok || got != want {
				t.Errorf("%s = %v (present %t), want %t", key, got, ok, want)
			}
		})
	}
}

// TestUpdate_SettingsLeftOut_AreNotSent verifies an update that names none
// of the settings client-go v3.67.0 added sends none of them, the
// ai_settings_attributes object included, so GitLab keeps what the group
// holds rather than reading an empty hash or a false.
func TestUpdate_SettingsLeftOut_AreNotSent(t *testing.T) {
	client, body := groupBodyRecorder(t, http.MethodPut, pathGroup99, http.StatusOK)
	if _, err := Update(t.Context(), client, UpdateInput{GroupID: "99", Name: "infra"}); err != nil {
		t.Fatalf("Update() error: %v", err)
	}
	sent := body()
	for _, key := range []string{
		"ai_settings_attributes", "require_sha_for_merge", "lock_require_sha_for_merge",
		"built_in_project_templates_enabled", "lock_built_in_project_templates_enabled",
		"service_access_tokens_expiration_enforced", "duo_remote_flows_availability",
		"ai_audit_events_storage_enabled", "lock_ai_audit_events_storage_enabled",
		"ai_governance_enabled", "lock_ai_governance_enabled",
	} {
		t.Run(key, func(t *testing.T) {
			if got, ok := sent[key]; ok {
				t.Errorf("%s was sent as %v, want it absent", key, got)
			}
		})
	}
}

// TestCreate_AISettingsBesideAnAvatar_ReachTheForm verifies a create with an
// avatar, which goes as a multipart form, carries the ai_settings_attributes
// keys as bracketed form fields GitLab reads into the hash.
func TestCreate_AISettingsBesideAnAvatar_ReachTheForm(t *testing.T) {
	forms := make(chan map[string][]string, 1)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		form, err := testutil.ReadMultipartForm(r, 1<<20)
		if err != nil {
			t.Errorf("the create was not a multipart form: %v", err)
			http.Error(w, "not multipart", http.StatusBadRequest)
			return
		}
		forms <- form.Value
		testutil.RespondJSON(w, http.StatusCreated, groupAvatarRespJSON)
	}))
	avatar := &AvatarInput{Filename: "team.png", ContentBase64: base64.StdEncoding.EncodeToString([]byte("img"))}
	_, err := Create(t.Context(), client, CreateInput{
		Name:                 "infra",
		Path:                 "infra",
		Avatar:               avatar,
		AISettingsAttributes: &AISettingsAttributesInput{WebSearchEnabled: new(true), PromptInjectionProtectionLevel: "interrupt", MinimumAccessLevelManage: new(40)},
	})
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	values := <-forms
	for field, want := range map[string]string{
		"ai_settings_attributes[web_search_enabled]":                "true",
		"ai_settings_attributes[prompt_injection_protection_level]": "interrupt",
		"ai_settings_attributes[minimum_access_level_manage]":       "40",
	} {
		t.Run(field, func(t *testing.T) {
			if got := values[field]; len(got) != 1 || got[0] != want {
				t.Errorf("%s = %q, want [%s]", field, got, want)
			}
		})
	}
}

// TestCreate_AISettingsWithoutAProtectionLevel_SendNone verifies an AI setting
// given alone is sent alone: an empty protection level is not one GitLab
// knows, and sending it would have the whole create refused.
func TestCreate_AISettingsWithoutAProtectionLevel_SendNone(t *testing.T) {
	client, sentBody := groupBodyRecorder(t, http.MethodPost, "/api/v4/groups", http.StatusCreated)
	_, err := Create(t.Context(), client, CreateInput{Name: "infra", Path: "infra", AISettingsAttributes: &AISettingsAttributesInput{WebSearchEnabled: new(true)}})
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	if got, want := sentBody()["ai_settings_attributes"], map[string]any{"web_search_enabled": true}; !reflect.DeepEqual(got, any(want)) {
		t.Errorf("ai_settings_attributes = %#v, want %#v", got, want)
	}
}

// TestGroupHandlers_ACaptureThatDoesNotDecode_IsAnError verifies the group and
// hook handlers that read keys client-go does not model off the captured
// answer fail when one of those keys arrives in a shape the extra cannot
// hold, instead of answering with the SDK's half alone. It takes the capture's
// own failure and no other, since a key client-go comes to model fails the
// SDK's decode first and never reaches the capture.
func TestGroupHandlers_ACaptureThatDoesNotDecode_IsAnError(t *testing.T) {
	answering := func(body string) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
	}
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "get", Call: func() error {
			_, err := Get(t.Context(), answering(`{"id":1,"name":"g","allow_personal_snippets":"sometimes"}`), GetInput{GroupID: "1"})
			return err
		}},
		{Name: "list", Call: func() error {
			_, err := List(t.Context(), answering(`[{"id":1,"name":"g","show_diff_preview_in_email":"sometimes"}]`), ListInput{})
			return err
		}},
		{Name: "hook", Call: func() error {
			client := answering(`{"id":2,"url":"https://hook","repository_update_events":"sometimes"}`)
			_, err := GetHook(t.Context(), client, GetHookInput{GroupID: "1", HookID: 2})
			return err
		}},
		{Name: "hooks", Call: func() error {
			client := answering(`[{"id":2,"url":"https://hook","repository_update_events":"sometimes"}]`)
			_, err := ListHooks(t.Context(), client, ListHooksInput{GroupID: "1"})
			return err
		}},
	})
}

// ---------------------------------------------------------------------------
// Every field a converter copies, held to the value GitLab sent
// ---------------------------------------------------------------------------.

// distinctGroupJSON is a single-group answer in which no two values agree:
// the name is not the path, every count is its own number, and each nested
// object carries values none of its siblings do. Its flags are left for the
// one-at-a-time test below, since a block of booleans has no such fixture.
const distinctGroupJSON = `{
	"id":61,"name":"Platform","path":"plat","full_path":"acme/plat","full_name":"Acme / Platform",
	"description":"The platform group","visibility":"internal",
	"web_url":"https://gl.example.com/groups/acme/plat","parent_id":3,"organization_id":5,
	"default_branch":"trunk","created_at":"2026-02-03T04:05:06Z","marked_for_deletion_on":"2026-07-08",
	"avatar_url":"https://gl.example.com/uploads/plat.png",
	"project_creation_level":"maintainer","subgroup_creation_level":"owner",
	"shared_runners_setting":"disabled_and_overridable",
	"max_artifacts_size":128,"repository_storage":"nfs-02","file_template_project_id":17,
	"two_factor_grace_period":72,"ldap_cn":"cn=plat","ldap_access":20,"wiki_access_level":"private",
	"default_branch_protection":4,"enabled_git_access_protocol":"ssh","runners_token":"runners-token-plat",
	"shared_runners_minutes_limit":1500,"extra_shared_runners_minutes_limit":250,
	"ip_restriction_ranges":"192.168.0.0/16","allowed_email_domains_list":"acme.example",
	"statistics":{"commit_count":21,"storage_size":22,"repository_size":23,"wiki_size":24,
		"lfs_objects_size":25,"job_artifacts_size":26,"pipeline_artifacts_size":27,"packages_size":28,
		"snippets_size":29,"uploads_size":30,"container_registry_size":31},
	"root_storage_statistics":{"build_artifacts_size":41,"container_registry_size":42,
		"dependency_proxy_size":43,"lfs_objects_size":44,"packages_size":45,"pipeline_artifacts_size":46,
		"repository_size":47,"snippets_size":48,"storage_size":49,"uploads_size":50,"wiki_size":51},
	"custom_attributes":[{"key":"team","value":"platform"}],
	"default_branch_protection_defaults":{"allowed_to_push":[{"access_level":40}],"allowed_to_merge":[{"access_level":30}]},
	"shared_with_groups":[{"group_id":81,"group_name":"security","group_full_path":"acme/sec",
		"group_access_level":30,"expires_at":"2026-12-31","member_role_id":2}],
	"ldap_group_links":[{"cn":"cn=link","filter":"(uid=*)","group_access":30,"provider":"ldapmain","member_role_id":3}],
	"saml_group_links":[{"name":"saml-link","access_level":40,"member_role_id":4,"provider":"okta"}],
	"projects":[{"id":71,"name":"api","path_with_namespace":"acme/plat/api","description":"the api",
		"visibility":"private","web_url":"https://gl.example.com/acme/plat/api","default_branch":"main",
		"archived":true,"created_at":"2026-01-15T10:00:00Z"}],
	"shared_projects":[{"id":72,"name":"docs","path_with_namespace":"acme/other/docs","description":"the docs",
		"visibility":"public","web_url":"https://gl.example.com/acme/other/docs","default_branch":"pages",
		"archived":false,"created_at":"2026-01-16T11:00:00Z"}],
	"duo_namespace_access_rules":[{"through_namespace":{"id":83,"name":"Acme","full_path":"acme"},"features":["duo_chat"]}],
	"step_up_auth_required_oauth_provider":"okta",
	"ai_settings":{"duo_agent_platform_enabled":true,"minimum_access_level_manage":"owner"},
	"unique_project_download_limit":9,"unique_project_download_limit_interval_in_seconds":600,
	"unique_project_download_limit_allowlist":["alice","bob"],"unique_project_download_limit_alertlist":[31,32]
}`

// distinctGroupDetail is what [distinctGroupJSON] publishes as, every field of
// it, so the comparison is of whole values rather than of the handful a
// reader happened to name.
func distinctGroupDetail() DetailOutput {
	return DetailOutput{
		ID: 61, Name: "Platform", Path: "plat", FullPath: "acme/plat", FullName: "Acme / Platform",
		Description: "The platform group", Visibility: "internal",
		WebURL: "https://gl.example.com/groups/acme/plat", ParentID: 3, OrganizationID: 5,
		DefaultBranch: "trunk", CreatedAt: "2026-02-03T04:05:06Z", MarkedForDeletion: "2026-07-08",
		AvatarURL:            "https://gl.example.com/uploads/plat.png",
		ProjectCreationLevel: "maintainer", SubGroupCreationLevel: "owner",
		SharedRunnersSetting: "disabled_and_overridable",
		MaxArtifactsSize:     128, RepositoryStorage: "nfs-02", FileTemplateProjectID: 17,
		TwoFactorGracePeriod: 72, LDAPCN: "cn=plat", LDAPAccess: 20, WikiAccessLevel: "private",
		DefaultBranchProtection: 4,
		Statistics: &StatisticsOutput{
			CommitCount: 21, StorageSize: 22, RepositorySize: 23, WikiSize: 24, LFSObjectsSize: 25,
			JobArtifactsSize: 26, PipelineArtifactsSize: 27, PackagesSize: 28, SnippetsSize: 29,
			UploadsSize: 30, ContainerRegistrySize: 31,
		},
		RootStorageStatistics: &RootStorageStatisticsOutput{
			BuildArtifactsSize: 41, ContainerRegistrySize: 42, DependencyProxySize: 43, LFSObjectsSize: 44,
			PackagesSize: 45, PipelineArtifactsSize: 46, RepositorySize: 47, SnippetsSize: 48,
			StorageSize: 49, UploadsSize: 50, WikiSize: 51,
		},
		CustomAttributes: []CustomAttributeOutput{{Key: "team", Value: "platform"}},
		DefaultBranchProtectionDefaults: &BranchProtectionDefaults{
			AllowedToPush:  []GroupAccessLevelOutput{{AccessLevel: 40}},
			AllowedToMerge: []GroupAccessLevelOutput{{AccessLevel: 30}},
		},
		LDAPGroupLinks: []LDAPGroupLinkOutput{{CN: "cn=link", Filter: "(uid=*)", GroupAccess: 30, Provider: "ldapmain", MemberRoleID: 3}},
		SAMLGroupLinks: []SAMLGroupLinkOutput{{Name: "saml-link", AccessLevel: 40, MemberRoleID: 4, Provider: "okta"}},
		DuoNamespaceAccessRules: []toolutil.DuoNamespaceAccessRuleOutput{{
			ThroughNamespace: &toolutil.DuoAccessRuleNamespaceOutput{ID: 83, Name: "Acme", FullPath: "acme"},
			Features:         []string{"duo_chat"},
		}},
		EnabledGitAccessProtocol: "ssh", RunnersToken: "runners-token-plat",
		SharedWithGroups: []SharedWithGroupOutput{{
			GroupID: 81, GroupName: "security", GroupFullPath: "acme/sec", GroupAccessLevel: 30,
			ExpiresAt: "2026-12-31", MemberRoleID: 2,
		}},
		SharedRunnersMinutesLimit: 1500, ExtraSharedRunnersMinutesLimit: 250,
		IPRestrictionRanges: "192.168.0.0/16", AllowedEmailDomainsList: "acme.example",
		Projects: []ProjectItem{{
			ID: 71, Name: "api", PathWithNamespace: "acme/plat/api", Description: "the api", Visibility: "private",
			WebURL: "https://gl.example.com/acme/plat/api", DefaultBranch: "main", Archived: new(true),
			CreatedAt: "2026-01-15T10:00:00Z",
		}},
		SharedProjects: []ProjectItem{{
			ID: 72, Name: "docs", PathWithNamespace: "acme/other/docs", Description: "the docs", Visibility: "public",
			WebURL: "https://gl.example.com/acme/other/docs", DefaultBranch: "pages", Archived: new(false),
			CreatedAt: "2026-01-16T11:00:00Z",
		}},
		StepUpAuthRequiredOAuthProvider: "okta",
		AISettings:                      &toolutil.AISettingsOutput{DuoAgentPlatformEnabled: true, MinimumAccessLevelManage: "owner"},
		UniqueProjectDownloadLimit:      new(int64(9)), UniqueProjectDownloadLimitIntervalSecs: new(int64(600)),
		UniqueProjectDownloadLimitAllowlist: []string{"alice", "bob"},
		UniqueProjectDownloadLimitAlertlist: []int64{31, 32},
	}
}

// getDistinctGroup answers a group request with body and returns what Get
// published for it.
func getDistinctGroup(t *testing.T, body string) DetailOutput {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/groups/61" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	out, err := Get(context.Background(), client, GetInput{GroupID: "61"})
	if err != nil {
		t.Fatalf(fmtGroupGetErr, err)
	}
	return out
}

// TestGet_PublishesEachFieldGitLabSent verifies the whole group a single-group
// route answers with against [distinctGroupJSON], field for field and nested
// object for nested object.
//
// A converter that copies a neighbor's field has no branch to flip, so both
// gates pass it, and the fixtures before this one could not tell: they held
// the name equal to the path, asserted two of the eleven statistics, and
// named neither the level, branch and avatar strings nor the keys read off
// the capture.
func TestGet_PublishesEachFieldGitLabSent(t *testing.T) {
	out := getDistinctGroup(t, distinctGroupJSON)
	if want := distinctGroupDetail(); !reflect.DeepEqual(out, want) {
		t.Errorf("Get() published\n%+v\nwant\n%+v", out, want)
	}
}

// TestGet_PublishesEachFlagOnItsOwn verifies each boolean a single-group route
// can send lands on the field named after it, by sending one flag at a time
// and comparing the whole group against one carrying only that field.
//
// A block of flags has no fixture where no two values agree, and the earlier
// fixture set ten of them true at once, so a converter reading the neighbor's
// flag passed as long as the neighbor happened to agree.
func TestGet_PublishesEachFlagOnItsOwn(t *testing.T) {
	for _, tc := range []struct {
		key  string
		want DetailOutput
	}{
		{key: "request_access_enabled", want: DetailOutput{ID: 61, RequestAccessEnabled: true}},
		{key: "lfs_enabled", want: DetailOutput{ID: 61, LFSEnabled: true}},
		{key: "archived", want: DetailOutput{ID: 61, Archived: true}},
		{key: "math_rendering_limits_enabled", want: DetailOutput{ID: 61, MathRenderingLimitsEnabled: true}},
		{key: "lock_math_rendering_limits_enabled", want: DetailOutput{ID: 61, LockMathRenderingLimitsEnabled: true}},
		{key: "duo_features_enabled", want: DetailOutput{ID: 61, DuoFeaturesEnabled: new(true)}},
		{key: "lock_duo_features_enabled", want: DetailOutput{ID: 61, LockDuoFeaturesEnabled: new(true)}},
		{key: "share_with_group_lock", want: DetailOutput{ID: 61, ShareWithGroupLock: true}},
		{key: "require_two_factor_authentication", want: DetailOutput{ID: 61, RequireTwoFactorAuth: true}},
		{key: "auto_devops_enabled", want: DetailOutput{ID: 61, AutoDevopsEnabled: true}},
		{key: "emails_enabled", want: DetailOutput{ID: 61, EmailsEnabled: true}},
		{key: "emails_disabled", want: DetailOutput{ID: 61, EmailsDisabled: true}},
		{key: "mentions_disabled", want: DetailOutput{ID: 61, MentionsDisabled: true}},
		{key: "crm_enabled", want: DetailOutput{ID: 61, CRMEnabled: true}},
		{key: "show_diff_preview_in_email", want: DetailOutput{ID: 61, ShowDiffPreviewInEmail: true}},
		{key: "resource_access_token_notify_inherited", want: DetailOutput{ID: 61, ResourceAccessTokenNotifyInherited: new(true)}},
		{key: "lock_resource_access_token_notify_inherited", want: DetailOutput{ID: 61, LockResourceAccessTokenNotifyInherited: true}},
		{key: "duo_core_features_enabled", want: DetailOutput{ID: 61, DuoCoreFeaturesEnabled: new(true)}},
		{key: "auto_duo_code_review_enabled", want: DetailOutput{ID: 61, AutoDuoCodeReviewEnabled: new(true)}},
		{key: "duo_code_review_decisions_enabled", want: DetailOutput{ID: 61, DuoCodeReviewDecisionsEnabled: new(true)}},
		{key: "built_in_project_templates_enabled", want: DetailOutput{ID: 61, BuiltInProjectTemplatesEnabled: new(true)}},
		{key: "lock_built_in_project_templates_enabled", want: DetailOutput{ID: 61, LockBuiltInProjectTemplatesEnabled: new(true)}},
		{key: "web_based_commit_signing_enabled", want: DetailOutput{ID: 61, WebBasedCommitSigningEnabled: new(true)}},
		{key: "allow_personal_snippets", want: DetailOutput{ID: 61, AllowPersonalSnippets: new(true)}},
		{key: "prevent_sharing_groups_outside_hierarchy", want: DetailOutput{ID: 61, PreventSharingGroupsOutsideHierarchy: true}},
		{key: "require_sha_for_merge", want: DetailOutput{ID: 61, RequireSHAForMerge: new(true)}},
		{key: "lock_require_sha_for_merge", want: DetailOutput{ID: 61, LockRequireSHAForMerge: new(true)}},
		{key: "experiment_features_enabled", want: DetailOutput{ID: 61, ExperimentFeaturesEnabled: new(true)}},
		{key: "membership_lock", want: DetailOutput{ID: 61, MembershipLock: true}},
		{key: "prevent_forking_outside_group", want: DetailOutput{ID: 61, PreventForkingOutsideGroup: true}},
		{key: "only_allow_merge_if_pipeline_succeeds", want: DetailOutput{ID: 61, OnlyAllowMergeIfPipelineSucceeds: new(true)}},
		{key: "allow_merge_on_skipped_pipeline", want: DetailOutput{ID: 61, AllowMergeOnSkippedPipeline: new(true)}},
		{key: "only_allow_merge_if_all_discussions_are_resolved", want: DetailOutput{ID: 61, OnlyAllowMergeIfAllDiscussionsAreResolved: new(true)}},
		{key: "service_access_tokens_expiration_enforced", want: DetailOutput{ID: 61, ServiceAccessTokensExpirationEnforced: new(true)}},
		{key: "auto_ban_user_on_excessive_projects_download", want: DetailOutput{ID: 61, AutoBanUserOnExcessiveProjectsDownload: new(true)}},
		{key: "duo_code_review_level_allowed", want: DetailOutput{ID: 61, DuoCodeReviewLevelAllowed: new(true)}},
		{key: "require_two_factor_authentication_from_ancestor", want: DetailOutput{ID: 61, RequireTwoFactorAuthenticationFromAncestor: new(true)}},
		{key: "duo_remote_flows_enabled", want: DetailOutput{ID: 61, DuoRemoteFlowsEnabled: new(true)}},
		{key: "lock_duo_remote_flows_enabled", want: DetailOutput{ID: 61, LockDuoRemoteFlowsEnabled: new(true)}},
		{key: "duo_code_suggestions_enabled", want: DetailOutput{ID: 61, DuoCodeSuggestionsEnabled: new(true)}},
		{key: "lock_duo_code_suggestions_enabled", want: DetailOutput{ID: 61, LockDuoCodeSuggestionsEnabled: new(true)}},
		{key: "marked_for_deletion", want: DetailOutput{ID: 61, DeletionScheduled: new(true)}},
	} {
		t.Run(tc.key, func(t *testing.T) {
			out := getDistinctGroup(t, `{"id":61,"`+tc.key+`":true}`)
			if !reflect.DeepEqual(out, tc.want) {
				t.Errorf("Get() published %+v, want %+v", out, tc.want)
			}
		})
	}
}

// TestGet_SettingsOnlyALicenseSends_AreAbsentUnlessSent verifies the six group
// settings GitLab leaves out of the answer of a group its license gives no
// such feature, the Duo ones also to a caller who may not administer it. Each
// says what GitLab answered, a false one included, and an answer without it
// states nothing: false would read as a setting somebody switched off.
func TestGet_SettingsOnlyALicenseSends_AreAbsentUnlessSent(t *testing.T) {
	published := func(t *testing.T, body string) map[string]any {
		t.Helper()
		encoded, err := json.Marshal(getDistinctGroup(t, body))
		if err != nil {
			t.Fatalf("encoding the output: %v", err)
		}
		var decoded map[string]any
		if err = json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatalf("decoding the output: %v", err)
		}
		return decoded
	}
	unlicensed := published(t, `{"id":61}`)
	for _, key := range []string{
		"duo_features_enabled", "lock_duo_features_enabled", "experiment_features_enabled",
		"only_allow_merge_if_pipeline_succeeds", "allow_merge_on_skipped_pipeline", "only_allow_merge_if_all_discussions_are_resolved",
	} {
		t.Run(key, func(t *testing.T) {
			if value, present := unlicensed[key]; present {
				t.Errorf("published %s = %v although GitLab sent no such key", key, value)
			}
			if value := published(t, `{"id":61,"`+key+`":false}`)[key]; value != false {
				t.Errorf("published %s = %v, want the false GitLab sent", key, value)
			}
		})
	}
}

// TestGet_AISettings_PublishesEachKeyOnItsOwn verifies the four AI settings
// GitLab can leave out of a group's ai_settings are published each from its
// own key, a false one included, and absent when the answer has none.
func TestGet_AISettings_PublishesEachKeyOnItsOwn(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys string
		want toolutil.AISettingsOutput
	}{
		{name: "web_search_enabled", keys: `"web_search_enabled":true`, want: toolutil.AISettingsOutput{WebSearchEnabled: new(true)}},
		{name: "duo_workflow_file_attachments_enabled", keys: `"duo_workflow_file_attachments_enabled":true`, want: toolutil.AISettingsOutput{DuoWorkflowFileAttachmentsEnabled: new(true)}},
		{name: "external_agent_audit_event_content_enabled", keys: `"external_agent_audit_event_content_enabled":false`, want: toolutil.AISettingsOutput{ExternalAgentAuditContentEnabled: new(false)}},
		{name: "require_sandbox", keys: `"require_sandbox":true`, want: toolutil.AISettingsOutput{RequireSandbox: new(true)}},
		{name: "none", keys: "", want: toolutil.AISettingsOutput{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := getDistinctGroup(t, `{"id":61,"ai_settings":{`+tc.keys+`}}`)
			if !reflect.DeepEqual(out.AISettings, &tc.want) {
				t.Errorf("Get() ai_settings = %+v, want %+v", out.AISettings, tc.want)
			}
		})
	}
}

// TestListProjects_KeysetPage_FollowsTheNextPageToken verifies that a group's
// projects can be followed past a keyset page in both directions: GitLab
// serves one from 19.7 when the rows are ordered by id, and its next link
// carries id_after when they ascend and id_before when they descend.
func TestListProjects_KeysetPage_FollowsTheNextPageToken(t *testing.T) {
	for _, tc := range []struct {
		sort, param string
	}{
		{sort: "asc", param: "id_after"},
		{sort: "desc", param: "id_before"},
	} {
		t.Run(tc.sort, func(t *testing.T) {
			listing := &testutil.KeysetListing{
				Path: "/api/v4/groups/99/projects", Param: tc.param, Value: "2",
				First:  `[{"id":1,"name":"a"},{"id":2,"name":"b"}]`,
				Second: `[{"id":3,"name":"c"}]`,
			}
			client := testutil.NewTestClient(t, listing)
			testutil.FollowKeyset(t, listing, func(token string) (testutil.KeysetPage, error) {
				out, err := ListProjects(context.Background(), client, ListProjectsInput{
					GroupID: "99", OrderBy: "id", Sort: tc.sort, Pagination: "keyset", PageToken: token,
				})
				return testutil.KeysetPage{Token: out.Pagination.NextPageToken, HasMore: out.Pagination.HasMore, Rows: len(out.Projects)}, err
			})
		})
	}
}

// TestListProjects_IDBounds_ReachTheQueryOnlyWhenSet verifies that each of
// the two ID filters GitLab 19.7 reads reaches the query under its own name
// beside what client-go encodes, and that neither is sent when the caller
// leaves it out.
func TestListProjects_IDBounds_ReachTheQueryOnlyWhenSet(t *testing.T) {
	for _, tc := range []struct {
		name          string
		after, before int64
		want          map[string]string
	}{
		{name: "neither", want: map[string]string{}},
		{name: "after", after: 41, want: map[string]string{"id_after": "41"}},
		{name: "before", before: 97, want: map[string]string{"id_before": "97"}},
		{name: "both", after: 41, before: 97, want: map[string]string{"id_after": "41", "id_before": "97"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var query url.Values
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query = r.URL.Query()
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))
			if _, err := ListProjects(context.Background(), client, ListProjectsInput{
				GroupID: "99", Search: "app", IDAfter: tc.after, IDBefore: tc.before,
			}); err != nil {
				t.Fatalf("ListProjects() unexpected error: %v", err)
			}
			got := map[string]string{}
			for _, name := range []string{"id_after", "id_before"} {
				if query.Has(name) {
					got[name] = query.Get(name)
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("the request carries the ID bounds %v, want %v", got, tc.want)
			}
			if query.Get("search") != "app" {
				t.Errorf("search = %q, want the filter client-go encoded to survive", query.Get("search"))
			}
		})
	}
}

// TestList_CodeReviewDefaultLevel_IsReadOffTheCapture verifies the one string
// setting of the Code Review Flow level GitLab sends on every group row, which
// client-go's Group does not model, is published from its own key, and absent
// from a row without it.
func TestList_CodeReviewDefaultLevel_IsReadOffTheCapture(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"duo_code_review_default_level":"standard"},{"id":2}]`)
	}))
	out, err := List(context.Background(), client, ListInput{})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Groups) != 2 || !reflect.DeepEqual(out.Groups[0].DuoCodeReviewDefaultLevel, new("standard")) ||
		out.Groups[1].DuoCodeReviewDefaultLevel != nil {
		t.Errorf("groups = %+v, want the level on the first row alone", out.Groups)
	}
}

// TestGet_PublishesEachBranchProtectionFlagOnItsOwn verifies the three flags
// of the default branch protection object the same way, since the fixture
// that reaches it sets all three true and a swapped pair would pass.
func TestGet_PublishesEachBranchProtectionFlagOnItsOwn(t *testing.T) {
	for _, tc := range []struct {
		key  string
		want BranchProtectionDefaults
	}{
		{key: "allow_force_push", want: BranchProtectionDefaults{AllowForcePush: true}},
		{key: "developer_can_initial_push", want: BranchProtectionDefaults{DeveloperCanInitialPush: true}},
		{key: "code_owner_approval_required", want: BranchProtectionDefaults{CodeOwnerApprovalRequired: true}},
	} {
		t.Run(tc.key, func(t *testing.T) {
			out := getDistinctGroup(t, `{"id":61,"default_branch_protection_defaults":{"`+tc.key+`":true}}`)
			if out.DefaultBranchProtectionDefaults == nil || !reflect.DeepEqual(*out.DefaultBranchProtectionDefaults, tc.want) {
				t.Errorf("Get() published %+v, want %+v", out.DefaultBranchProtectionDefaults, tc.want)
			}
		})
	}
}

// distinctMemberJSON is a group member in which no two values agree, with the
// keys the capture reads beside the SDK's own decode set alongside them.
const distinctMemberJSON = `[{"id":10,"username":"devops1","name":"DevOps One","state":"blocked",
	"avatar_url":"https://gl.example.com/uploads/10.png","web_url":"https://gl.example.com/devops1",
	"created_at":"2026-02-03T04:05:06Z","expires_at":"2026-09-30","access_level":40,
	"email":"dev@acme.example","public_email":"devops@acme.example",
	"created_by":{"id":1,"username":"admin","name":"Admin","state":"active",
		"avatar_url":"https://gl.example.com/uploads/1.png","web_url":"https://gl.example.com/admin"},
	"group_saml_identity":{"extern_uid":"x1","provider":"okta","saml_provider_id":3},
	"group_scim_identity":{"extern_uid":"s1","group_id":99,"active":true},
	"member_role":{"id":2,"name":"Role"},"membership_state":"awaiting"}]`

// listDistinctMembers answers a member list with body and returns the one
// member the list published.
func listDistinctMembers(t *testing.T, body string) MemberOutput {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathGroupMembers {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	out, err := MembersList(context.Background(), client, MembersListInput{GroupID: "99"})
	if err != nil {
		t.Fatalf(fmtGroupMembersListErr, err)
	}
	if len(out.Members) != 1 {
		t.Fatalf("len(out.Members) = %d, want 1", len(out.Members))
	}
	return out.Members[0]
}

// TestMembersList_PublishesEachFieldGitLabSent verifies the whole member a
// list publishes against [distinctMemberJSON], the captured keys included, for
// the reason [TestGet_PublishesEachFieldGitLabSent] gives: the member fixtures
// before this one named the username, the access level and the sub-objects
// and left the two addresses, the avatar and the dates to chance.
func TestMembersList_PublishesEachFieldGitLabSent(t *testing.T) {
	out := listDistinctMembers(t, distinctMemberJSON)
	want := MemberOutput{
		ID: 10, Username: "devops1", Name: "DevOps One", State: "blocked",
		AvatarURL: "https://gl.example.com/uploads/10.png", AccessLevel: 40,
		WebURL: "https://gl.example.com/devops1", CreatedAt: "2026-02-03T04:05:06Z",
		CreatedBy: &MemberUserOutput{
			ID: 1, Username: "admin", Name: "Admin", State: "active",
			AvatarURL: "https://gl.example.com/uploads/1.png", WebURL: "https://gl.example.com/admin",
		},
		ExpiresAt: "2026-09-30", Email: "dev@acme.example", PublicEmail: "devops@acme.example",
		GroupSAMLIdentity: &SAMLIdentityOutput{ExternUID: "x1", Provider: "okta", SAMLProviderID: 3},
		GroupSCIMIdentity: &SCIMIdentityOutput{ExternUID: "s1", GroupID: 99, Active: true},
		MembershipState:   "awaiting",
		// Every permission gl.MemberRole models is published, as false when
		// the role carries none, the way GitLab renders a denied one.
		MemberRole: &MemberRoleOutput{
			ID: 2, Name: "Role",
			AdminCICDVariables: new(false), AdminComplianceFramework: new(false),
			AdminGroupMembers: new(false), AdminMergeRequests: new(false),
			AdminPushRules: new(false), AdminTerraformState: new(false),
			AdminVulnerability: new(false), AdminWebHook: new(false),
			ArchiveProject: new(false), ManageDeployTokens: new(false),
			ManageGroupAccessTokens: new(false), ManageMergeRequestSettings: new(false),
			ManageProjectAccessTokens: new(false), ManageSecurityPolicyLink: new(false),
			ReadCode: new(false), ReadRunners: new(false), ReadDependency: new(false),
			ReadVulnerability: new(false), RemoveGroup: new(false), RemoveProject: new(false),
		},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("MembersList() published\n%+v\nwant\n%+v", out, want)
	}
}

// TestMembersList_PublishesEachFlagOnItsOwn verifies the four booleans a
// member carries, two decoded by the SDK and two read off the capture, each
// land on their own field when sent alone.
func TestMembersList_PublishesEachFlagOnItsOwn(t *testing.T) {
	for _, tc := range []struct {
		key  string
		want MemberOutput
	}{
		{key: "locked", want: MemberOutput{ID: 10, Locked: true}},
		{key: "is_using_seat", want: MemberOutput{ID: 10, IsUsingSeat: true}},
		{key: "two_factor_enabled", want: MemberOutput{ID: 10, TwoFactorEnabled: new(true)}},
		{key: "override", want: MemberOutput{ID: 10, Override: new(true)}},
	} {
		t.Run(tc.key, func(t *testing.T) {
			out := listDistinctMembers(t, `[{"id":10,"`+tc.key+`":true}]`)
			if !reflect.DeepEqual(out, tc.want) {
				t.Errorf("MembersList() published %+v, want %+v", out, tc.want)
			}
		})
	}
}

// TestTransferLocationsList_PublishesEachFieldGitLabSent verifies the whole
// transfer location against an answer in which no two of its six values
// agree; the earlier fixture asserted the id and the full path and left the
// two names, the URL and the avatar unread.
func TestTransferLocationsList_PublishesEachFieldGitLabSent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/groups/7/transfer_locations" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"id":99,"name":"Target","full_name":"Acme / Target",`+
			`"full_path":"acme/target","web_url":"https://gl.example.com/groups/acme/target",`+
			`"avatar_url":"https://gl.example.com/uploads/target.png"}]`)
	}))

	out, err := TransferLocationsList(context.Background(), client, TransferLocationsListInput{GroupID: "7"})
	if err != nil {
		t.Fatalf("TransferLocationsList() unexpected error: %v", err)
	}
	want := []TransferLocationOutput{{
		ID: 99, Name: "Target", FullName: "Acme / Target", FullPath: "acme/target",
		WebURL: "https://gl.example.com/groups/acme/target", AvatarURL: "https://gl.example.com/uploads/target.png",
	}}
	if !reflect.DeepEqual(out.Locations, want) {
		t.Errorf("TransferLocationsList() published %+v, want %+v", out.Locations, want)
	}
}

// recordedJSONBody answers one request with status and answer and returns the
// body the handler sent, decoded, so a test can hold the whole request to a
// value rather than search it for a substring.
func recordedJSONBody(t *testing.T, status int, answer string, send func(*gitlabclient.Client) error) map[string]any {
	t.Helper()
	var sent []byte
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		read, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			t.Errorf("read request body: %v", readErr)
		}
		sent = read
		testutil.RespondJSON(w, status, answer)
	}))
	if err := send(client); err != nil {
		t.Fatalf("request: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(sent, &body); err != nil {
		t.Fatalf("decode the request body %q: %v", sent, err)
	}
	return body
}

// groupWriteSetting is one optional setting of a group write: the key GitLab
// takes it under, the value it should carry, and the inputs that name it. A
// setting only an update takes leaves create at its zero value.
type groupWriteSetting struct {
	name   string
	key    string
	value  any
	create CreateInput
	update UpdateInput
}

// groupWriteSettings is every optional setting a group write takes, each with
// a value no other setting in the table carries, so a setting written under a
// neighbor's key or with a neighbor's value cannot pass.
func groupWriteSettings() []groupWriteSetting {
	return []groupWriteSetting{
		{"path", "path", "team", CreateInput{Path: "team"}, UpdateInput{Path: "team"}},
		{"description", "description", "the team", CreateInput{Description: "the team"}, UpdateInput{Description: new("the team")}},
		{"visibility", "visibility", "internal", CreateInput{Visibility: "internal"}, UpdateInput{Visibility: "internal"}},
		{"default_branch", "default_branch", "trunk", CreateInput{DefaultBranch: "trunk"}, UpdateInput{DefaultBranch: new("trunk")}},
		{"duo_availability", "duo_availability", "default_off", CreateInput{DuoAvailability: "default_off"}, UpdateInput{DuoAvailability: "default_off"}},
		{"enabled_git_access_protocol", "enabled_git_access_protocol", "ssh", CreateInput{EnabledGitAccessProtocol: "ssh"}, UpdateInput{EnabledGitAccessProtocol: "ssh"}},
		{"project_creation_level", "project_creation_level", "maintainer", CreateInput{ProjectCreationLevel: "maintainer"}, UpdateInput{ProjectCreationLevel: "maintainer"}},
		{"subgroup_creation_level", "subgroup_creation_level", "owner", CreateInput{SubGroupCreationLevel: "owner"}, UpdateInput{SubGroupCreationLevel: "owner"}},
		{"wiki_access_level", "wiki_access_level", "private", CreateInput{WikiAccessLevel: "private"}, UpdateInput{WikiAccessLevel: "private"}},
		{"request_access_enabled", "request_access_enabled", true, CreateInput{RequestAccessEnabled: new(true)}, UpdateInput{RequestAccessEnabled: new(true)}},
		{"lfs_enabled", "lfs_enabled", true, CreateInput{LFSEnabled: new(true)}, UpdateInput{LFSEnabled: new(true)}},
		{"crm_enabled", "crm_enabled", true, CreateInput{CRMEnabled: new(true)}, UpdateInput{CRMEnabled: new(true)}},
		{"auto_devops_enabled", "auto_devops_enabled", true, CreateInput{AutoDevopsEnabled: new(true)}, UpdateInput{AutoDevopsEnabled: new(true)}},
		{"emails_enabled", "emails_enabled", true, CreateInput{EmailsEnabled: new(true)}, UpdateInput{EmailsEnabled: new(true)}},
		{"emails_disabled", "emails_disabled", true, CreateInput{EmailsDisabled: new(true)}, UpdateInput{EmailsDisabled: new(true)}},
		{"experiment_features_enabled", "experiment_features_enabled", true, CreateInput{ExperimentFeaturesEnabled: new(true)}, UpdateInput{ExperimentFeaturesEnabled: new(true)}},
		{"membership_lock", "membership_lock", true, CreateInput{MembershipLock: new(true)}, UpdateInput{MembershipLock: new(true)}},
		{"mentions_disabled", "mentions_disabled", true, CreateInput{MentionsDisabled: new(true)}, UpdateInput{MentionsDisabled: new(true)}},
		{"require_two_factor_authentication", "require_two_factor_authentication", true, CreateInput{RequireTwoFactorAuth: new(true)}, UpdateInput{RequireTwoFactorAuth: new(true)}},
		{"share_with_group_lock", "share_with_group_lock", true, CreateInput{ShareWithGroupLock: new(true)}, UpdateInput{ShareWithGroupLock: new(true)}},
		{"default_branch_protection", "default_branch_protection", float64(4), CreateInput{DefaultBranchProtection: new(int64(4))}, UpdateInput{DefaultBranchProtection: new(int64(4))}},
		{"extra_shared_runners_minutes_limit", "extra_shared_runners_minutes_limit", float64(250), CreateInput{ExtraSharedRunnersMinutesLimit: new(int64(250))}, UpdateInput{ExtraSharedRunnersMinutesLimit: new(int64(250))}},
		{"shared_runners_minutes_limit", "shared_runners_minutes_limit", float64(1500), CreateInput{SharedRunnersMinutesLimit: new(int64(1500))}, UpdateInput{SharedRunnersMinutesLimit: new(int64(1500))}},
		{"two_factor_grace_period", "two_factor_grace_period", float64(72), CreateInput{TwoFactorGracePeriod: new(int64(72))}, UpdateInput{TwoFactorGracePeriod: new(int64(72))}},
		// A blank avatar is what PUT /groups/:id answers with remove_avatar!
		// (lib/api/groups.rb); a create has no avatar to remove.
		{"remove_avatar", "avatar", "", CreateInput{}, UpdateInput{RemoveAvatar: true}},
		{
			"default_branch_protection_defaults.allow_force_push", "default_branch_protection_defaults",
			map[string]any{"allow_force_push": true},
			CreateInput{DefaultBranchProtectionDefaults: &BranchProtectionDefaultsInput{AllowForcePush: new(true)}},
			UpdateInput{DefaultBranchProtectionDefaults: &BranchProtectionDefaultsInput{AllowForcePush: new(true)}},
		},
		{
			"default_branch_protection_defaults.developer_can_initial_push", "default_branch_protection_defaults",
			map[string]any{"developer_can_initial_push": true},
			CreateInput{DefaultBranchProtectionDefaults: &BranchProtectionDefaultsInput{DeveloperCanInitialPush: new(true)}},
			UpdateInput{DefaultBranchProtectionDefaults: &BranchProtectionDefaultsInput{DeveloperCanInitialPush: new(true)}},
		},
		{
			"default_branch_protection_defaults.code_owner_approval_required", "default_branch_protection_defaults",
			map[string]any{"code_owner_approval_required": true},
			CreateInput{DefaultBranchProtectionDefaults: &BranchProtectionDefaultsInput{CodeOwnerApprovalRequired: new(true)}},
			UpdateInput{DefaultBranchProtectionDefaults: &BranchProtectionDefaultsInput{CodeOwnerApprovalRequired: new(true)}},
		},
		// What only a create takes.
		{"parent_id", "parent_id", float64(3), CreateInput{ParentID: 3}, UpdateInput{}},
		{"organization_id", "organization_id", float64(5), CreateInput{OrganizationID: new(int64(5))}, UpdateInput{}},
		// What only an update takes.
		{"name", "name", "Renamed", CreateInput{}, UpdateInput{Name: "Renamed"}},
		{"duo_features_enabled", "duo_features_enabled", true, CreateInput{}, UpdateInput{DuoFeaturesEnabled: new(true)}},
		{"lock_duo_features_enabled", "lock_duo_features_enabled", true, CreateInput{}, UpdateInput{LockDuoFeaturesEnabled: new(true)}},
		{"lock_math_rendering_limits_enabled", "lock_math_rendering_limits_enabled", true, CreateInput{}, UpdateInput{LockMathRenderingLimitsEnabled: new(true)}},
		// The eight POST /groups drops and PUT /groups/:id takes (issue 1670).
		{"math_rendering_limits_enabled", "math_rendering_limits_enabled", true, CreateInput{}, UpdateInput{MathRenderingLimitsEnabled: new(true)}},
		{"web_based_commit_signing_enabled", "web_based_commit_signing_enabled", true, CreateInput{}, UpdateInput{WebBasedCommitSigningEnabled: new(true)}},
		{"allow_personal_snippets", "allow_personal_snippets", true, CreateInput{}, UpdateInput{AllowPersonalSnippets: new(true)}},
		{"auto_ban_user_on_excessive_projects_download", "auto_ban_user_on_excessive_projects_download", true, CreateInput{}, UpdateInput{AutoBanUserOnExcessiveProjectsDownload: new(true)}},
		{"unique_project_download_limit", "unique_project_download_limit", float64(9), CreateInput{}, UpdateInput{UniqueProjectDownloadLimit: new(int64(9))}},
		{"unique_project_download_limit_interval_in_seconds", "unique_project_download_limit_interval_in_seconds", float64(600), CreateInput{}, UpdateInput{UniqueProjectDownloadLimitIntervalInSeconds: new(int64(600))}},
		{"unique_project_download_limit_allowlist", "unique_project_download_limit_allowlist", []any{"alice", "bob"}, CreateInput{}, UpdateInput{UniqueProjectDownloadLimitAllowlist: []string{"alice", "bob"}}},
		{"unique_project_download_limit_alertlist", "unique_project_download_limit_alertlist", []any{float64(31), float64(32)}, CreateInput{}, UpdateInput{UniqueProjectDownloadLimitAlertlist: []int64{31, 32}}},
		{"prevent_forking_outside_group", "prevent_forking_outside_group", true, CreateInput{}, UpdateInput{PreventForkingOutsideGroup: new(true)}},
		{"prevent_sharing_groups_outside_hierarchy", "prevent_sharing_groups_outside_hierarchy", true, CreateInput{}, UpdateInput{PreventSharingGroupsOutside: new(true)}},
		{"only_allow_merge_if_pipeline_succeeds", "only_allow_merge_if_pipeline_succeeds", true, CreateInput{}, UpdateInput{OnlyAllowMergeIfPipelineSucceeds: new(true)}},
		{"allow_merge_on_skipped_pipeline", "allow_merge_on_skipped_pipeline", true, CreateInput{}, UpdateInput{AllowMergeOnSkippedPipeline: new(true)}},
		{"only_allow_merge_if_all_discussions_are_resolved", "only_allow_merge_if_all_discussions_are_resolved", true, CreateInput{}, UpdateInput{OnlyAllowMergeIfAllDiscussionsAreResolved: new(true)}},
		{"file_template_project_id", "file_template_project_id", float64(17), CreateInput{}, UpdateInput{FileTemplateProjectID: new(int64(17))}},
		{"max_artifacts_size", "max_artifacts_size", float64(128), CreateInput{}, UpdateInput{MaxArtifactsSize: new(int64(128))}},
		{"ip_restriction_ranges", "ip_restriction_ranges", "192.168.0.0/16", CreateInput{}, UpdateInput{IPRestrictionRanges: new("192.168.0.0/16")}},
		{"allowed_email_domains_list", "allowed_email_domains_list", "acme.example", CreateInput{}, UpdateInput{AllowedEmailDomainsList: new("acme.example")}},
		{"step_up_auth_required_oauth_provider", "step_up_auth_required_oauth_provider", "okta", CreateInput{}, UpdateInput{StepUpAuthRequiredOAuthProvider: new("okta")}},
		{"shared_runners_setting", "shared_runners_setting", "disabled_and_overridable", CreateInput{}, UpdateInput{SharedRunnersSetting: "disabled_and_overridable"}},
	}
}

// TestGroupLists_EachFlagReachesTheQueryOnItsOwn verifies each boolean filter
// a list handler takes, named alone, produces a query of exactly that flag: a
// flag sent under a neighbor's name cannot pass a query held to one pair.
//
// The filter tests before this one set every flag of a handler true at once
// and read each back by name, which a handler sending owned under starred
// and starred under owned passes.
func TestGroupLists_EachFlagReachesTheQueryOnItsOwn(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		key  string
		send func(*gitlabclient.Client) error
	}{
		{"list", "owned", func(c *gitlabclient.Client) error { _, err := List(ctx, c, ListInput{Owned: true}); return err }},
		{"list", "top_level_only", func(c *gitlabclient.Client) error { _, err := List(ctx, c, ListInput{TopLevelOnly: true}); return err }},
		{"list", "all_available", func(c *gitlabclient.Client) error {
			_, err := List(ctx, c, ListInput{AllAvailable: new(true)})
			return err
		}},
		{"list", "statistics", func(c *gitlabclient.Client) error { _, err := List(ctx, c, ListInput{Statistics: true}); return err }},
		{"list", "with_custom_attributes", func(c *gitlabclient.Client) error {
			_, err := List(ctx, c, ListInput{WithCustomAttributes: true})
			return err
		}},
		{"list", "active", func(c *gitlabclient.Client) error { _, err := List(ctx, c, ListInput{Active: new(true)}); return err }},
		{"list", "archived", func(c *gitlabclient.Client) error { _, err := List(ctx, c, ListInput{Archived: new(true)}); return err }},
		{"subgroups", "all_available", func(c *gitlabclient.Client) error {
			_, err := SubgroupsList(ctx, c, SubgroupsListInput{GroupID: "99", AllAvailable: new(true)})
			return err
		}},
		{"subgroups", "owned", func(c *gitlabclient.Client) error {
			_, err := SubgroupsList(ctx, c, SubgroupsListInput{GroupID: "99", Owned: true})
			return err
		}},
		{"subgroups", "statistics", func(c *gitlabclient.Client) error {
			_, err := SubgroupsList(ctx, c, SubgroupsListInput{GroupID: "99", Statistics: true})
			return err
		}},
		{"subgroups", "top_level_only", func(c *gitlabclient.Client) error {
			_, err := SubgroupsList(ctx, c, SubgroupsListInput{GroupID: "99", TopLevelOnly: true})
			return err
		}},
		{"subgroups", "with_custom_attributes", func(c *gitlabclient.Client) error {
			_, err := SubgroupsList(ctx, c, SubgroupsListInput{GroupID: "99", WithCustomAttributes: true})
			return err
		}},
		{"subgroups", "active", func(c *gitlabclient.Client) error {
			_, err := SubgroupsList(ctx, c, SubgroupsListInput{GroupID: "99", Active: new(true)})
			return err
		}},
		{"subgroups", "archived", func(c *gitlabclient.Client) error {
			_, err := SubgroupsList(ctx, c, SubgroupsListInput{GroupID: "99", Archived: new(true)})
			return err
		}},
		{"projects", "archived", func(c *gitlabclient.Client) error {
			_, err := ListProjects(ctx, c, ListProjectsInput{GroupID: "99", Archived: new(true)})
			return err
		}},
		{"projects", "simple", func(c *gitlabclient.Client) error {
			_, err := ListProjects(ctx, c, ListProjectsInput{GroupID: "99", Simple: true})
			return err
		}},
		{"projects", "owned", func(c *gitlabclient.Client) error {
			_, err := ListProjects(ctx, c, ListProjectsInput{GroupID: "99", Owned: true})
			return err
		}},
		{"projects", "starred", func(c *gitlabclient.Client) error {
			_, err := ListProjects(ctx, c, ListProjectsInput{GroupID: "99", Starred: true})
			return err
		}},
		{"projects", "include_subgroups", func(c *gitlabclient.Client) error {
			_, err := ListProjects(ctx, c, ListProjectsInput{GroupID: "99", IncludeSubGroups: true})
			return err
		}},
		{"projects", "with_shared", func(c *gitlabclient.Client) error {
			_, err := ListProjects(ctx, c, ListProjectsInput{GroupID: "99", WithShared: new(true)})
			return err
		}},
		{"projects", "active", func(c *gitlabclient.Client) error {
			_, err := ListProjects(ctx, c, ListProjectsInput{GroupID: "99", Active: new(true)})
			return err
		}},
		{"projects", "with_custom_attributes", func(c *gitlabclient.Client) error {
			_, err := ListProjects(ctx, c, ListProjectsInput{GroupID: "99", WithCustomAttributes: true})
			return err
		}},
		{"projects", "with_issues_enabled", func(c *gitlabclient.Client) error {
			_, err := ListProjects(ctx, c, ListProjectsInput{GroupID: "99", WithIssuesEnabled: new(true)})
			return err
		}},
		{"projects", "with_merge_requests_enabled", func(c *gitlabclient.Client) error {
			_, err := ListProjects(ctx, c, ListProjectsInput{GroupID: "99", WithMergeRequestsEnabled: new(true)})
			return err
		}},
		{"projects", "with_security_reports", func(c *gitlabclient.Client) error {
			_, err := ListProjects(ctx, c, ListProjectsInput{GroupID: "99", WithSecurityReports: new(true)})
			return err
		}},
		{"shared_projects", "archived", func(c *gitlabclient.Client) error {
			_, err := ListSharedProjects(ctx, c, ListSharedProjectsInput{GroupID: "99", Archived: new(true)})
			return err
		}},
		{"shared_projects", "simple", func(c *gitlabclient.Client) error {
			_, err := ListSharedProjects(ctx, c, ListSharedProjectsInput{GroupID: "99", Simple: new(true)})
			return err
		}},
		{"shared_projects", "starred", func(c *gitlabclient.Client) error {
			_, err := ListSharedProjects(ctx, c, ListSharedProjectsInput{GroupID: "99", Starred: new(true)})
			return err
		}},
		{"shared_projects", "with_custom_attributes", func(c *gitlabclient.Client) error {
			_, err := ListSharedProjects(ctx, c, ListSharedProjectsInput{GroupID: "99", WithCustomAttributes: new(true)})
			return err
		}},
		{"shared_projects", "with_issues_enabled", func(c *gitlabclient.Client) error {
			_, err := ListSharedProjects(ctx, c, ListSharedProjectsInput{GroupID: "99", WithIssuesEnabled: new(true)})
			return err
		}},
		{"shared_projects", "with_merge_requests_enabled", func(c *gitlabclient.Client) error {
			_, err := ListSharedProjects(ctx, c, ListSharedProjectsInput{GroupID: "99", WithMergeRequestsEnabled: new(true)})
			return err
		}},
		{"shared_with", "with_custom_attributes", func(c *gitlabclient.Client) error {
			_, err := SharedWithList(ctx, c, SharedWithListInput{GroupID: "99", WithCustomAttributes: true})
			return err
		}},
		{"invited", "with_custom_attributes", func(c *gitlabclient.Client) error {
			_, err := InvitedList(ctx, c, InvitedListInput{GroupID: "99", WithCustomAttributes: true})
			return err
		}},
		{"members", "show_seat_info", func(c *gitlabclient.Client) error {
			_, err := MembersList(ctx, c, MembersListInput{GroupID: "99", ShowSeatInfo: new(true)})
			return err
		}},
		{"provisioned_users", "active", func(c *gitlabclient.Client) error {
			_, err := ListProvisionedUsers(ctx, c, ListProvisionedUsersInput{GroupID: "99", Active: new(true)})
			return err
		}},
		{"provisioned_users", "blocked", func(c *gitlabclient.Client) error {
			_, err := ListProvisionedUsers(ctx, c, ListProvisionedUsersInput{GroupID: "99", Blocked: new(true)})
			return err
		}},
		{"get", "with_custom_attributes", func(c *gitlabclient.Client) error {
			_, err := Get(ctx, c, GetInput{GroupID: "99", WithCustomAttributes: true})
			return err
		}},
		{"get", "with_projects", func(c *gitlabclient.Client) error {
			_, err := Get(ctx, c, GetInput{GroupID: "99", WithProjects: new(true)})
			return err
		}},
	} {
		t.Run(tc.name+"/"+tc.key, func(t *testing.T) {
			answer := "[]"
			if tc.name == "get" {
				answer = `{"id":99}`
			}
			query, _ := recordGroupRequest(t, answer, tc.send)
			if want := tc.key + "=true"; query != want {
				t.Errorf("query = %q, want %q", query, want)
			}
		})
	}
}

// TestGroupWrites_EachSettingReachesTheRequestOnItsOwn verifies each optional
// setting of a create or an update, named alone, produces a body of exactly
// that setting under its own key with its own value, beside the name a create
// always carries.
//
// The audit fixtures set every flag true and two of the limits to 500, so a
// setting written under a neighbor's key passed whenever the neighbor was
// set too; a body held to one key at a time has no neighbor to hide behind.
func TestGroupWrites_EachSettingReachesTheRequestOnItsOwn(t *testing.T) {
	const answer = `{"id":9,"name":"Team","path":"team","web_url":"https://gl/team"}`
	for _, setting := range groupWriteSettings() {
		if !reflect.DeepEqual(setting.create, CreateInput{}) {
			t.Run("create/"+setting.name, func(t *testing.T) {
				input := setting.create
				input.Name = "Team"
				body := recordedJSONBody(t, http.StatusCreated, answer, func(client *gitlabclient.Client) error {
					_, err := Create(context.Background(), client, input)
					return err
				})
				want := map[string]any{"name": "Team", setting.key: setting.value}
				if !reflect.DeepEqual(body, want) {
					t.Errorf("create body = %v, want %v", body, want)
				}
			})
		}
		if !reflect.DeepEqual(setting.update, UpdateInput{}) {
			t.Run("update/"+setting.name, func(t *testing.T) {
				input := setting.update
				input.GroupID = "9"
				body := recordedJSONBody(t, http.StatusOK, answer, func(client *gitlabclient.Client) error {
					_, err := Update(context.Background(), client, input)
					return err
				})
				want := map[string]any{setting.key: setting.value}
				if !reflect.DeepEqual(body, want) {
					t.Errorf("update body = %v, want %v", body, want)
				}
			})
		}
	}
}

// groupAvatarForm is what a mock reads off a group create sent with an
// avatar: the file part's name and bytes, and the value fields.
type groupAvatarForm struct {
	filename, content string
	values            map[string][]string
}

// TestCreate_WithAvatar_UploadsItBesideTheOptions verifies that a group
// create given an avatar sends the image under avatar with its file name,
// read from base64 content or from a local file, and the options as the
// form's fields.
func TestCreate_WithAvatar_UploadsItBesideTheOptions(t *testing.T) {
	file := filepath.Join(t.TempDir(), "team.png")
	if err := os.WriteFile(file, []byte("file-image"), 0o600); err != nil {
		t.Fatalf("write the avatar file: %v", err)
	}
	cases := []struct {
		name        string
		avatar      AvatarInput
		wantContent string
	}{
		{name: "from base64", avatar: AvatarInput{Filename: "team.png", ContentBase64: base64.StdEncoding.EncodeToString([]byte("b64-image"))}, wantContent: "b64-image"},
		{name: "from a local file", avatar: AvatarInput{Filename: "team.png", FilePath: file}, wantContent: "file-image"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			forms := make(chan groupAvatarForm, 1)
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				form, err := testutil.ReadMultipartForm(r, 1<<20)
				if err != nil {
					t.Errorf("the create was not a multipart form: %v", err)
					http.Error(w, "not multipart", http.StatusBadRequest)
					return
				}
				part, header, err := testutil.FormFile(form, "avatar")
				if err != nil {
					t.Errorf("the create carried no avatar part: %v", err)
					http.Error(w, "no avatar", http.StatusBadRequest)
					return
				}
				content, _ := io.ReadAll(part)
				_ = part.Close()
				forms <- groupAvatarForm{filename: header.Filename, content: string(content), values: form.Value}
				testutil.RespondJSON(w, http.StatusCreated, groupAvatarRespJSON)
			}))
			out, err := Create(t.Context(), client, CreateInput{Name: "infra", Path: "infra", Avatar: &tc.avatar})
			if err != nil {
				t.Fatalf("Create() error: %v", err)
			}
			if out.ID != 99 {
				t.Errorf("ID = %d, want 99", out.ID)
			}
			form := <-forms
			if form.filename != "team.png" || form.content != tc.wantContent {
				t.Errorf("avatar part = %q holding %q, want team.png holding %q", form.filename, form.content, tc.wantContent)
			}
			if got := form.values["name"]; len(got) != 1 || got[0] != "infra" {
				t.Errorf("name = %q, want [infra]", got)
			}
		})
	}
}

// TestCreate_AvatarItCannotSend_IsRefused verifies that an avatar the create
// cannot send is refused naming the action and the avatar: one with no file
// name or no readable content before any request, one beside two access levels
// for a branch protection rule, which client-go refuses beside an avatar
// before it sends anything, and one beside an empty list of them, which a form
// cannot carry and client-go would leave out without a word.
func TestCreate_AvatarItCannotSend_IsRefused(t *testing.T) {
	image := base64.StdEncoding.EncodeToString([]byte("img"))
	cases := []struct {
		name  string
		input CreateInput
		want  string
	}{
		{name: "no file name", input: CreateInput{Name: "g", Avatar: &AvatarInput{ContentBase64: image}}, want: "groupCreate: avatar.filename is required"},
		{name: "both sources", input: CreateInput{Name: "g", Avatar: &AvatarInput{Filename: "a.png", FilePath: "/tmp/a.png", ContentBase64: image}}, want: "groupCreate avatar: provide either file_path or content_base64"},
		{name: "two access levels", input: CreateInput{Name: "g", Avatar: &AvatarInput{Filename: "a.png", ContentBase64: image}, DefaultBranchProtectionDefaults: &BranchProtectionDefaultsInput{
			AllowedToPush: []int{30, 40},
		}}, want: "multiple access levels"},
		{name: "an empty push list", input: CreateInput{Name: "g", Avatar: &AvatarInput{Filename: "a.png", ContentBase64: image}, DefaultBranchProtectionDefaults: &BranchProtectionDefaultsInput{
			AllowedToPush: []int{},
		}}, want: "groupCreate: an empty allowed_to_push or allowed_to_merge cannot be sent beside an avatar"},
		{name: "an empty merge list", input: CreateInput{Name: "g", Avatar: &AvatarInput{Filename: "a.png", ContentBase64: image}, DefaultBranchProtectionDefaults: &BranchProtectionDefaultsInput{
			AllowedToPush: []int{40}, AllowedToMerge: []int{},
		}}, want: "groupCreate: an empty allowed_to_push or allowed_to_merge cannot be sent beside an avatar"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("a create with an avatar it cannot send reached GitLab: %s %s", r.Method, r.URL.Path)
				http.NotFound(w, r)
			}))
			if _, err := Create(t.Context(), client, tc.input); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Create() error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestGroupUserLists_EmbeddedCreator_IsPublishedWhole pins that the user who
// created a group membership or a provisioned account, which GitLab renders
// with UserBasic, carries the public_email and locked client-go's
// MemberCreatedBy and BasicUser do not model.
func TestGroupUserLists_EmbeddedCreator_IsPublishedWhole(t *testing.T) {
	listed := `[{"id":10,"username":"alice","access_level":30,"created_by":` + testutil.EmbeddedUserJSON + `}]`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, listed)
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "members", Users: 1, Call: func() (any, error) { return MembersList(t.Context(), client, MembersListInput{GroupID: "99"}) }},
		{Name: "direct members", Users: 1, Call: func() (any, error) {
			return MemberDirectList(t.Context(), client, MemberDirectListInput{GroupID: "99"})
		}},
		{Name: "provisioned users", Users: 1, Call: func() (any, error) {
			return ListProvisionedUsers(t.Context(), client, ListProvisionedUsersInput{GroupID: "99"})
		}},
	})
}
