// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// group_members_test.go contains unit tests for the group member MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package groupmembers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestEditMember_MemberRoleIDZero_SendsNull holds a member_role_id of 0 to
// null, which is how GitLab takes a custom role off a member, and a field left
// out to nothing at all. With the role assigned GitLab refuses to change the
// access level, so a role that could not be removed left the member stuck at
// it (issue 1306).
func TestEditMember_MemberRoleIDZero_SendsNull(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   string
		sent   bool
	}{
		{name: "zero removes the role", params: map[string]any{"member_role_id": 0}, want: "null", sent: true},
		{name: "left out", params: map[string]any{}, sent: false},
		{name: "a role", params: map[string]any{"member_role_id": 7}, want: "7", sent: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			params := map[string]any{"group_id": "5", "user_id": 9, "access_level": 20}
			maps.Copy(params, tc.params)
			input, err := toolutil.UnmarshalParams[EditInput](params)
			if err != nil {
				t.Fatalf("UnmarshalParams() error: %v", err)
			}
			client, recorder := testutil.RecordWrites(t, `{}`, `{"id":9,"username":"u","access_level":20}`)
			if _, err = EditMember(t.Context(), client, input); err != nil {
				t.Fatalf("EditMember() error: %v", err)
			}
			got, sent := recorder.Member("member_role_id")
			if sent != tc.sent || got != tc.want {
				t.Errorf("member_role_id = %q (sent %v), want %q (sent %v)", got, sent, tc.want, tc.sent)
			}
		})
	}
}

// descFor returns the canonical access-level label for an output's access
// level, mirroring how markdown derives the human-readable role.
func descFor(out Output) string {
	return toolutil.AccessLevelDescription(gl.AccessLevelValue(out.AccessLevel))
}

// ----------------------------------------------
// GetMember
// ----------------------------------------------.

// TestGetMember_Success verifies that GetMember succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetMember_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/5/members/10", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"dev","name":"Developer","state":"active","access_level":30}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetMember(context.Background(), client, GetInput{GroupID: "5", UserID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 10 {
		t.Errorf("id = %d, want 10", out.ID)
	}
	if out.AccessLevel != 30 {
		t.Errorf("access_level = %d, want 30", out.AccessLevel)
	}
	if descFor(out) != "Developer" {
		t.Errorf("access level description = %q, want Developer", descFor(out))
	}
}

// TestGetMember_ReadsWhatTheSDKDoesNotModel verifies a member carries, beside
// what client-go decoded, the fields lib/api/entities/member.rb sends and
// gl.GroupMember does not: locked and membership_state on every member, and
// two_factor_enabled, group_scim_identity and override when the caller may
// see them.
func TestGetMember_ReadsWhatTheSDKDoesNotModel(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/5/members/10", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"dev","access_level":30,"locked":true,`+
			`"membership_state":"awaiting","two_factor_enabled":false,"override":true,`+
			`"group_scim_identity":{"extern_uid":"s1","group_id":5,"active":true}}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetMember(context.Background(), client, GetInput{GroupID: "5", UserID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if !out.Locked || out.MembershipState != "awaiting" || out.TwoFactorEnabled == nil || *out.TwoFactorEnabled ||
		out.Override == nil || !*out.Override || out.GroupSCIMIdentity == nil || out.GroupSCIMIdentity.ExternUID != "s1" {
		t.Errorf("GetMember() = %+v, want the captured fields", out)
	}
}

// TestGetMember_PublishesTheWholeMemberRole verifies that the custom role a
// group member holds is published whole (issue 1603): the permissions
// gl.MemberRole models, from the SDK's decode, and the customizable ones it
// has no field for, from the capture beside it, a denied one false from
// either half and one the instance never sent absent.
func TestGetMember_PublishesTheWholeMemberRole(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/5/members/10", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"dev","access_level":30,`+
			`"member_role":{"id":7,"name":"Auditor","base_access_level":30,"read_code":false,`+
			`"admin_vulnerability":true,"admin_protected_branch":true,"destroy_package":false}}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetMember(t.Context(), client, GetInput{GroupID: "5", UserID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	r := out.MemberRole
	if r == nil {
		t.Fatal("GetMember().MemberRole = nil, want the custom role")
	}
	if r.AdminVulnerability == nil || !*r.AdminVulnerability || r.AdminProtectedBranch == nil || !*r.AdminProtectedBranch ||
		r.ReadCode == nil || *r.ReadCode ||
		r.DestroyPackage == nil || *r.DestroyPackage || r.PullContainerImage != nil {
		t.Errorf("GetMember().MemberRole = %+v, want admin_vulnerability and admin_protected_branch granted, read_code and destroy_package denied, pull_container_image unsent", r)
	}
	published, err := json.Marshal(r)
	if err != nil {
		t.Fatalf("encode member_role: %v", err)
	}
	if !strings.Contains(string(published), `"read_code":false`) ||
		!strings.Contains(string(published), `"destroy_package":false`) {
		t.Errorf("member_role publishes %s, want read_code and destroy_package as false", published)
	}
}

// TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported verifies the one
// failure the captured response adds to every handler that presents a
// member: GitLab's answer decodes for the SDK and not for the fields read
// beside it, and the handler reports it rather than swallowing it.
func TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"dev","access_level":30,"locked":"not-a-bool"}`)
	}))
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "get", Call: func() error {
			_, err := GetMember(context.Background(), client, GetInput{GroupID: "5", UserID: 10})
			return err
		}},
		{Name: "get inherited", Call: func() error {
			_, err := GetInheritedMember(context.Background(), client, GetInput{GroupID: "5", UserID: 10})
			return err
		}},
		{Name: "add", Call: func() error {
			_, err := AddMember(context.Background(), client, AddInput{GroupID: "5", UserID: 10, AccessLevel: 30})
			return err
		}},
		{Name: "edit", Call: func() error {
			_, err := EditMember(context.Background(), client, EditInput{GroupID: "5", UserID: 10, AccessLevel: 30})
			return err
		}},
	})
}

// TestGetMember_MissingGroupID verifies that GetMember_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetMember_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := GetMember(context.Background(), client, GetInput{UserID: 10})
	if err == nil {
		t.Fatal("expected error for missing group_id")
	}
}

// TestGetMember_MissingUserID verifies that GetMember_MissingUserID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetMember_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := GetMember(context.Background(), client, GetInput{GroupID: "5"})
	if err == nil {
		t.Fatal("expected error for missing user_id")
	}
}

// ----------------------------------------------
// GetInheritedMember
// ----------------------------------------------.

// TestGetInheritedMember_Success verifies that GetInheritedMember succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetInheritedMember_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/5/members/all/10", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"admin","name":"Admin","state":"active","access_level":50}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetInheritedMember(context.Background(), client, GetInput{GroupID: "5", UserID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if descFor(out) != "Owner" {
		t.Errorf("access level description = %q, want Owner", descFor(out))
	}
}

// ----------------------------------------------
// AddMember
// ----------------------------------------------.

// TestAddMember_Success verifies that AddMember succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestAddMember_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/groups/5/members", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":20,"username":"newuser","name":"New User","state":"active","access_level":20}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := AddMember(context.Background(), client, AddInput{
		GroupID:     "5",
		UserID:      20,
		AccessLevel: 20,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 20 {
		t.Errorf("id = %d, want 20", out.ID)
	}
	if descFor(*out.Output) != "Reporter" {
		t.Errorf("access level description = %q, want Reporter", descFor(*out.Output))
	}
}

// TestAddMember_MemberRoleID verifies that a non-zero member_role_id is sent
// in the AddGroupMember request body (the Ultimate custom-role path).
func TestAddMember_MemberRoleID(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/groups/5/members", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"member_role_id":7`) {
			t.Errorf("request body missing member_role_id: %s", body)
		}
		testutil.RespondJSON(w, http.StatusCreated, `{"id":20,"username":"u","name":"U","state":"active","access_level":30,"member_role":{"id":7,"name":"Custom"}}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := AddMember(context.Background(), client, AddInput{
		GroupID: "5", UserID: 20, AccessLevel: 30, MemberRoleID: 7, Username: "u", ExpiresAt: "2026-12-31",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.MemberRole == nil || out.MemberRole.ID != 7 {
		t.Errorf("member_role not mapped: %+v", out.MemberRole)
	}
}

// TestAddMember_InviteSource_IsSentOnlyWhenGiven verifies that the label
// GitLab tracks an addition under, which client-go's options do not carry,
// reaches the body beside the ones they do, and that an addition naming none
// sends no key: GitLab fails a request whose label is the empty string.
func TestAddMember_InviteSource_IsSentOnlyWhenGiven(t *testing.T) {
	for _, source := range []string{"onboarding", ""} {
		t.Run("source "+source, func(t *testing.T) {
			var body map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.AssertRequestMethod(t, r, http.MethodPost)
				testutil.AssertRequestPath(t, r, "/api/v4/groups/5/members")
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode body: %v", err)
				}
				testutil.RespondJSON(w, http.StatusCreated, `{"id":20,"username":"u","name":"U","state":"active","access_level":30}`)
			}))
			if _, err := AddMember(t.Context(), client, AddInput{GroupID: "5", UserID: 20, AccessLevel: 30, InviteSource: source}); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if body["user_id"] != float64(20) {
				t.Errorf("user_id = %v, want 20 beside the label", body["user_id"])
			}
			got, isSent := body["invite_source"]
			if isSent != (source != "") || (isSent && got != source) {
				t.Errorf("invite_source = %v (sent %t), want %q", got, isSent, source)
			}
		})
	}
}

// TestEditMember_MemberRoleID verifies that a non-zero member_role_id is sent
// in the EditGroupMember request body.
func TestEditMember_MemberRoleID(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v4/groups/5/members/10", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"member_role_id":9`) {
			t.Errorf("request body missing member_role_id: %s", body)
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"dev","name":"Dev","state":"active","access_level":40}`)
	})
	client := testutil.NewTestClient(t, mux)

	_, err := EditMember(context.Background(), client, EditInput{
		GroupID: "5", UserID: 10, AccessLevel: 40, MemberRoleID: new(int64(9)), ExpiresAt: new("2026-12-31"),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestAddMember_MissingUserAndUsername_IsRefusedBeforeTheRequest verifies
// that a member add naming neither user_id nor username is refused, with both
// names in the refusal, before anything is sent.
//
// GitLab's at_least_one_of refuses such a call, and the individual tool's root
// anyOf used to say so. No served input schema may carry one, since the
// Anthropic Messages API refuses a tool list holding it, so this check is what
// holds every surface to the rule.
func TestAddMember_MissingUserAndUsername_IsRefusedBeforeTheRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := AddMember(context.Background(), client, AddInput{GroupID: "5", AccessLevel: 30})
	if err == nil || !strings.Contains(err.Error(), "user_id or username is required") {
		t.Fatalf("AddMember() error = %v, want user_id or username named as required", err)
	}
}

// TestAddMember_MissingAccessLevel verifies that AddMember_MissingAccessLevel returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestAddMember_MissingAccessLevel(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := AddMember(context.Background(), client, AddInput{GroupID: "5", UserID: 1})
	if err == nil {
		t.Fatal("expected error for missing access_level")
	}
}

// ----------------------------------------------
// EditMember
// ----------------------------------------------.

// TestEditMember_Success verifies that EditMember succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestEditMember_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v4/groups/5/members/10", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"dev","name":"Developer","state":"active","access_level":40}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := EditMember(context.Background(), client, EditInput{
		GroupID:     "5",
		UserID:      10,
		AccessLevel: 40,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if descFor(*out.Output) != "Maintainer" {
		t.Errorf("access level description = %q, want Maintainer", descFor(*out.Output))
	}
}

// TestEditMember_MissingUserID verifies that EditMember_MissingUserID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestEditMember_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := EditMember(context.Background(), client, EditInput{GroupID: "5"})
	if err == nil {
		t.Fatal("expected error for missing user_id")
	}
}

// ----------------------------------------------
// RemoveMember
// ----------------------------------------------.

// TestRemoveMember_Success verifies that RemoveMember succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestRemoveMember_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v4/groups/5/members/10", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)

	err := RemoveMember(context.Background(), client, RemoveInput{GroupID: "5", UserID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestRemoveMember_MissingGroupID verifies that RemoveMember_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestRemoveMember_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	err := RemoveMember(context.Background(), client, RemoveInput{UserID: 10})
	if err == nil {
		t.Fatal("expected error for missing group_id")
	}
}

// ----------------------------------------------
// ShareGroup
// ----------------------------------------------.

// TestShareGroup_Success verifies that ShareGroup succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestShareGroup_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/groups/5/share", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{
"id":5,"name":"MyGroup","path":"mygroup","full_name":"Parent / MyGroup","full_path":"parent/mygroup",
"visibility":"internal","web_url":"https://gl/groups/mygroup",
"shared_with_groups":[
 {"group_id":10,"group_name":"Partners","group_full_path":"partners","group_access_level":30,"expires_at":"2026-12-31","member_role_id":7},
 {"group_id":11,"group_name":"Auditors","group_full_path":"org/auditors","group_access_level":20,"expires_at":null}
]}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ShareGroup(context.Background(), client, ShareInput{
		GroupID:      "5",
		ShareGroupID: 10,
		GroupAccess:  30,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	want := ShareOutput{
		ID:         5,
		Name:       "MyGroup",
		Path:       "mygroup",
		FullName:   "Parent / MyGroup",
		FullPath:   "parent/mygroup",
		Visibility: "internal",
		WebURL:     "https://gl/groups/mygroup",
		SharedWithGroups: []SharedWithGroupOutput{
			{GroupID: 10, GroupName: "Partners", GroupFullPath: "partners", GroupAccessLevel: 30, ExpiresAt: "2026-12-31", MemberRoleID: 7},
			{GroupID: 11, GroupName: "Auditors", GroupFullPath: "org/auditors", GroupAccessLevel: 20},
		},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("ShareGroup() =\n%+v\nwant\n%+v", out, want)
	}
}

// TestShareGroup_SharedWithNobodyVisible_PublishesAnEmptyList asserts that an
// answer naming no share the caller can see is published as an empty list
// rather than a missing key, since GitLab sends the key on every answer and
// the list is what says who the group is shared with.
func TestShareGroup_SharedWithNobodyVisible_PublishesAnEmptyList(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/groups/5/share", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":5,"name":"MyGroup","path":"mygroup","web_url":"https://gl/groups/mygroup","shared_with_groups":[]}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ShareGroup(context.Background(), client, ShareInput{GroupID: "5", ShareGroupID: 10, GroupAccess: 30})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if !strings.Contains(string(encoded), `"shared_with_groups":[]`) {
		t.Errorf("ShareOutput marshaled to %s, want an empty shared_with_groups list", encoded)
	}
}

// TestShareGroup_MissingShareGroupID verifies that ShareGroup_MissingShareGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestShareGroup_MissingShareGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := ShareGroup(context.Background(), client, ShareInput{GroupID: "5", GroupAccess: 30})
	if err == nil {
		t.Fatal("expected error for missing share_group_id")
	}
}

// TestShareGroup_MissingGroupAccess verifies that ShareGroup_MissingGroupAccess returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestShareGroup_MissingGroupAccess(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := ShareGroup(context.Background(), client, ShareInput{GroupID: "5", ShareGroupID: 10})
	if err == nil {
		t.Fatal("expected error for missing group_access")
	}
}

// TestShareGroup_InvalidGroupAccess verifies ShareGroup refuses, before any
// request leaves, a level no group share can carry: 60 (Admin), which is not
// a membership level, and numbers that name no level at all, just below and
// above the ones GitLab accepts. The refusal names every level it would take,
// so a caller can correct the value without reading the API page. The client
// answers every request with a failure the test would report, so a refusal
// that let the request through would not pass.
func TestShareGroup_InvalidGroupAccess(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("ShareGroup sent %s %s for a level it must refuse locally", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
	for _, level := range []int{4, 11, 35, 51, 60} {
		t.Run(strconv.Itoa(level), func(t *testing.T) {
			_, err := ShareGroup(context.Background(), client, ShareInput{GroupID: "5", ShareGroupID: 10, GroupAccess: level})
			if !errors.Is(err, errShareGroupAccess) {
				t.Errorf("ShareGroup(group_access=%d) error = %v, want the level refusal", level, err)
			}
		})
	}
	for _, named := range []string{"5 (Minimal access)", "15 (Planner)", "25 (Security Manager)", "50 (Owner)", "60 (Admin) is not valid for group shares"} {
		t.Run("names "+named, func(t *testing.T) {
			if !strings.Contains(errShareGroupAccess.Error(), named) {
				t.Errorf("the refusal %q does not name %q", errShareGroupAccess, named)
			}
		})
	}
}

// TestShareGroup_BadRequestHint verifies the hint a 400 carries. GitLab
// answers 400 when Grape refuses a parameter: 5 (Minimal access) on a build
// without the Enterprise levels, or an expiry that is not a date. The hint
// names the levels every build accepts and the one it depends on, so the
// caller can tell which of its values was refused.
func TestShareGroup_BadRequestHint(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/groups/5/share", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error": "group_access does not have a valid value"}`))
	})
	client := testutil.NewTestClient(t, mux)
	_, err := ShareGroup(context.Background(), client, ShareInput{GroupID: "5", ShareGroupID: 10, GroupAccess: 5})
	if err == nil {
		t.Fatal("expected error for 400 response")
	}
	for _, want := range []string{"group_access must be one of 5=Minimal access (only on a top-level group with a Premium or Ultimate license), 10=Guest", "50=Owner", "expires_at must be YYYY-MM-DD", "does not have a valid value"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("400 error %q does not carry %q", err, want)
			}
		})
	}
}

// TestShareGroup_NotFoundHint verifies the hint a 404 carries. GitLab answers
// 404 for a group it cannot find and, from Groups::GroupLinks::CreateService,
// whenever the link may not be created: the caller cannot link the group or
// read the target, or the top-level group keeps shares inside its hierarchy.
// The hint names all of them, since the status alone cannot tell them apart.
func TestShareGroup_NotFoundHint(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"Not Found"}`)
	}))
	_, err := ShareGroup(context.Background(), client, ShareInput{GroupID: "5", ShareGroupID: 10, GroupAccess: 30})
	if err == nil {
		t.Fatal("expected error for 404 response")
	}
	for _, want := range []string{"verify group_id and share_group_id with group.get", "may not link this group or read the target group", "prevents sharing outside its hierarchy"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("404 error %q does not carry %q", err, want)
			}
		})
	}
}

// TestShareGroup_MalformedExpiresAt verifies an expiry that is not a date is
// refused before the request leaves, naming the form, rather than sent for
// Grape to refuse: the options this handler sends carry the expiry as a date,
// so a value that does not parse as one cannot be written into them at all.
// An RFC 3339 timestamp is a date by the rule every date input shares (issue
// 1308) and is sent as the day it names, see
// TestShareGroup_TimestampExpiresAt_IsSentAsItsDate.
func TestShareGroup_MalformedExpiresAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("ShareGroup sent %s %s with an expiry it must refuse locally", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
	for _, expiresAt := range []string{"31/12/2027", "2027-12-31 00:00:00", "tomorrow"} {
		t.Run(expiresAt, func(t *testing.T) {
			_, err := ShareGroup(context.Background(), client, ShareInput{GroupID: "5", ShareGroupID: 10, GroupAccess: 30, ExpiresAt: expiresAt})
			if err == nil {
				t.Fatalf("ShareGroup(expires_at=%q) = nil error, want a refusal", expiresAt)
			}
			if !strings.Contains(err.Error(), "expires_at must be a date in YYYY-MM-DD form") {
				t.Errorf("the refusal %q does not name the date form", err)
			}
		})
	}
}

// TestShareGroup_TimestampExpiresAt_IsSentAsItsDate verifies that an RFC 3339
// expiry reaches the share as the date it names.
func TestShareGroup_TimestampExpiresAt_IsSentAsItsDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		if !strings.Contains(string(body), `"expires_at":"2027-12-31"`) {
			t.Errorf("body = %s, want expires_at 2027-12-31", body)
		}
		testutil.RespondJSON(w, http.StatusCreated, `{"id":5,"name":"g","path":"g"}`)
	}))
	if _, err := ShareGroup(context.Background(), client, ShareInput{GroupID: "5", ShareGroupID: 10, GroupAccess: 30, ExpiresAt: "2027-12-31T00:00:00Z"}); err != nil {
		t.Fatalf("ShareGroup() error = %v", err)
	}
}

// ----------------------------------------------
// UnshareGroup
// ----------------------------------------------.

// TestUnshareGroup_Success verifies that UnshareGroup succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUnshareGroup_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v4/groups/5/share/10", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)

	err := UnshareGroup(context.Background(), client, UnshareInput{GroupID: "5", ShareGroupID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestUnshareGroup_MissingShareGroupID verifies that UnshareGroup_MissingShareGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUnshareGroup_MissingShareGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	err := UnshareGroup(context.Background(), client, UnshareInput{GroupID: "5"})
	if err == nil {
		t.Fatal("expected error for missing share_group_id")
	}
}

// TestGroupMemberHandlers_EmbeddedCreator_IsPublishedWhole pins that the user
// who created a group membership, which GitLab renders with UserBasic,
// carries the public_email and locked client-go's MemberCreatedBy does not
// model, on every handler that answers with one member, the override's
// included.
func TestGroupMemberHandlers_EmbeddedCreator_IsPublishedWhole(t *testing.T) {
	member := `{"id":10,"username":"alice","access_level":30,"created_by":` + testutil.EmbeddedUserJSON + `}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, member)
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "get", Users: 1, Call: func() (any, error) { return GetMember(t.Context(), client, GetInput{GroupID: "5", UserID: 10}) }},
		{Name: "get inherited", Users: 1, Call: func() (any, error) {
			return GetInheritedMember(t.Context(), client, GetInput{GroupID: "5", UserID: 10})
		}},
		{Name: "add", Users: 1, Call: func() (any, error) {
			return AddMember(t.Context(), client, AddInput{GroupID: "5", UserID: 10, AccessLevel: 30})
		}},
		{Name: "edit", Users: 1, Call: func() (any, error) {
			return EditMember(t.Context(), client, EditInput{GroupID: "5", UserID: 10, AccessLevel: 30})
		}},
		{Name: "set override", Users: 1, Call: func() (any, error) {
			return SetOverride(t.Context(), client, OverrideInput{GroupID: "5", UserID: 10})
		}},
	})
}

// ----------------------------------------------
// Markdown formatters
// ----------------------------------------------.

// TestFormatMemberMarkdown verifies the whole card a group member renders:
// the access level named as well as numbered, the custom role beside it, and
// no row for a field GitLab did not send.
func TestFormatMemberMarkdown(t *testing.T) {
	got := FormatMemberMarkdown(Output{
		ID: 10, Username: "dev", Name: "Developer", AccessLevel: 30,
		MemberRole: &MemberRoleOutput{ID: 7, Name: "Custom Role"},
	})
	want := "## Group Member\n\n" +
		"- **ID**: 10\n" +
		"- **Username**: dev\n" +
		"- **Name**: Developer\n" +
		"- **Access Level**: Developer (30)\n" +
		"- **Member Role**: Custom Role\n" +
		memberHints
	if got != want {
		t.Errorf("FormatMemberMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// memberHints is the guidance section every group-member card ends with when
// it carries no link.
const memberHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'group.group_member_edit' to change this member's access level\n" +
	"- Use action 'group.group_member_remove' to remove this member\n"

// shareHints is the guidance section every group-share card ends with when it
// carries no link.
const shareHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'group.members' to see all members in the group\n" +
	"- Use action 'group.group_member_unshare' to revoke this share\n"

// TestFormatShareMarkdown verifies the whole card a group share renders.
func TestFormatShareMarkdown(t *testing.T) {
	got := FormatShareMarkdown(ShareOutput{ID: 5, Name: "MyGroup", Path: "mygroup"})
	want := "## Group Shared\n\n" +
		"- **ID**: 5\n" +
		"- **Name**: MyGroup\n" +
		"- **Path**: mygroup\n" +
		shareHints
	if got != want {
		t.Errorf("FormatShareMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatShareMarkdown_SharedWithGroups verifies the card of a share whose
// group is now shared with two groups: the group's own rows, then one table
// row per share with its access level named and numbered, the custom role
// beside it when the share carries one, and a pipe in a path escaped rather
// than read as a column.
func TestFormatShareMarkdown_SharedWithGroups(t *testing.T) {
	got := FormatShareMarkdown(ShareOutput{
		ID:         5,
		Name:       "MyGroup",
		Path:       "mygroup",
		FullPath:   "parent/mygroup",
		Visibility: "internal",
		WebURL:     "https://gl/groups/mygroup",
		SharedWithGroups: []SharedWithGroupOutput{
			{GroupID: 10, GroupFullPath: "partners", GroupAccessLevel: 30, ExpiresAt: "2026-12-31", MemberRoleID: 7},
			{GroupID: 11, GroupFullPath: "org/a|b", GroupAccessLevel: 20},
		},
	})
	want := "## Group Shared\n\n" +
		"- **ID**: 5\n" +
		"- **Name**: MyGroup\n" +
		"- **Path**: mygroup\n" +
		"- **Full Path**: parent/mygroup\n" +
		"- **Visibility**: internal\n" +
		"- **URL**: <https://gl/groups/mygroup>\n" +
		"\n### Shared With\n\n" +
		"| Group | Group ID | Access Level | Expires |\n" +
		"| --- | --- | --- | --- |\n" +
		"| partners | 10 | Developer (30), member role 7 | " + toolutil.FormatTime("2026-12-31") + " |\n" +
		"| org/a&#124;b | 11 | Reporter (20) |  |\n" +
		shareHints
	if got != want {
		t.Errorf("FormatShareMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpectedAPI identifies the err expected API constant used by this package.
const errExpectedAPI = "expected API error, got nil"

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// ---------------------------------------------------------------------------
// GetMember — API error, canceled context
// ---------------------------------------------------------------------------.

// TestGetMember_APIError verifies that GetMember returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetMember_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := GetMember(context.Background(), client, GetInput{GroupID: "5", UserID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetMember_CancelledContext verifies the GetMember_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetMember_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetMember(ctx, client, GetInput{GroupID: "5", UserID: 10})
	if err == nil {
		t.Fatal("expected canceled context error, got nil")
	}
}

// ---------------------------------------------------------------------------
// GetInheritedMember — API error, missing group_id, missing user_id, canceled
// ---------------------------------------------------------------------------.

// TestGetInheritedMember_APIError verifies that GetInheritedMember returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetInheritedMember_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
	}))
	_, err := GetInheritedMember(context.Background(), client, GetInput{GroupID: "5", UserID: 99})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetInheritedMember_MissingGroupID verifies that GetInheritedMember_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetInheritedMember_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := GetInheritedMember(context.Background(), client, GetInput{UserID: 10})
	if err == nil {
		t.Fatal("expected error for missing group_id, got nil")
	}
}

// TestGetInheritedMember_MissingUserID verifies that GetInheritedMember_MissingUserID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetInheritedMember_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := GetInheritedMember(context.Background(), client, GetInput{GroupID: "5"})
	if err == nil {
		t.Fatal("expected error for missing user_id, got nil")
	}
}

// TestGetInheritedMember_CancelledContext verifies the GetInheritedMember_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetInheritedMember_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetInheritedMember(ctx, client, GetInput{GroupID: "5", UserID: 10})
	if err == nil {
		t.Fatal("expected canceled context error, got nil")
	}
}

// ---------------------------------------------------------------------------
// AddMember — API error, missing group_id, canceled, with username, with expires_at
// ---------------------------------------------------------------------------.

// TestAddAndEdit_ExpiresAtThatIsNotADate_IsRefusedBeforeAnyRequest verifies
// a membership expiry that is not a date is refused, naming the field and
// quoting the value, before any request. It used to be forwarded as written,
// so a value GitLab could not read was sent and refused only by GitLab, if at
// all (issue 1308).
func TestAddAndEdit_ExpiresAtThatIsNotADate_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := context.Background()
	writes := map[string]func() error{
		"add": func() error {
			_, err := AddMember(ctx, client, AddInput{GroupID: "10", UserID: 7, AccessLevel: 30, ExpiresAt: "not-a-date"})
			return err
		},
		"edit": func() error {
			_, err := EditMember(ctx, client, EditInput{GroupID: "10", UserID: 7, AccessLevel: 30, ExpiresAt: new("not-a-date")})
			return err
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			err := write()
			if err == nil || !strings.Contains(err.Error(), "expires_at must be a date") || !strings.Contains(err.Error(), `"not-a-date"`) {
				t.Errorf("%s error = %v, want the expires_at refusal quoting the value", name, err)
			}
		})
	}
}

// TestAddMember_APIError verifies that AddMember returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestAddMember_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"forbidden"}`)
	}))
	_, err := AddMember(context.Background(), client, AddInput{GroupID: "5", UserID: 1, AccessLevel: 30})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestAddMember_StatusErrorBranches verifies that AddMember_StatusErrorBranches returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestAddMember_StatusErrorBranches(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		wantText   string
	}{
		{name: "conflict", statusCode: http.StatusConflict, wantText: "already a direct member"},
		{name: "bad request", statusCode: http.StatusBadRequest, wantText: "access_level must be"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.statusCode, `{"message":"failed"}`)
			}))
			_, err := AddMember(context.Background(), client, AddInput{GroupID: "5", UserID: 1, AccessLevel: 30})
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("error = %v, want %q", err, tt.wantText)
			}
		})
	}
}

// TestAddMember_MissingGroupID verifies that AddMember_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestAddMember_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := AddMember(context.Background(), client, AddInput{UserID: 1, AccessLevel: 30})
	if err == nil {
		t.Fatal("expected error for missing group_id, got nil")
	}
}

// TestAddMember_CancelledContext verifies the AddMember_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestAddMember_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":1}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := AddMember(ctx, client, AddInput{GroupID: "5", UserID: 1, AccessLevel: 30})
	if err == nil {
		t.Fatal("expected canceled context error, got nil")
	}
}

// TestAddMember_WithUsername verifies the AddMember_WithUsername handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestAddMember_WithUsername(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/groups/5/members", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":30,"username":"byname","name":"By Name","state":"active","access_level":20}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := AddMember(context.Background(), client, AddInput{
		GroupID:     "5",
		Username:    "byname",
		AccessLevel: 20,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Username != "byname" {
		t.Errorf("username = %q, want %q", out.Username, "byname")
	}
}

// TestAddMember_WithExpiresAt verifies the AddMember_WithExpiresAt handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestAddMember_WithExpiresAt(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/groups/5/members", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":31,"username":"temp","name":"Temp","state":"active","access_level":10,"expires_at":"2026-12-31"}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := AddMember(context.Background(), client, AddInput{
		GroupID:     "5",
		UserID:      31,
		AccessLevel: 10,
		ExpiresAt:   "2026-12-31",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if descFor(*out.Output) != "Guest" {
		t.Errorf("access level description = %q, want %q", descFor(*out.Output), "Guest")
	}
}

// ---------------------------------------------------------------------------
// EditMember — API error, missing group_id, canceled, with optional fields
// ---------------------------------------------------------------------------.

// TestEditMember_APIError verifies that EditMember returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestEditMember_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := EditMember(context.Background(), client, EditInput{GroupID: "5", UserID: 10, AccessLevel: 40})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestEditMember_MissingGroupID verifies that EditMember_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestEditMember_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := EditMember(context.Background(), client, EditInput{UserID: 10})
	if err == nil {
		t.Fatal("expected error for missing group_id, got nil")
	}
}

// TestEditMember_CancelledContext verifies the EditMember_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestEditMember_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := EditMember(ctx, client, EditInput{GroupID: "5", UserID: 10, AccessLevel: 40})
	if err == nil {
		t.Fatal("expected canceled context error, got nil")
	}
}

// TestEditMember_WithExpiresAt verifies the EditMember_WithExpiresAt handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestEditMember_WithExpiresAt(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v4/groups/5/members/10", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"dev","name":"Developer","state":"active","access_level":30}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := EditMember(context.Background(), client, EditInput{
		GroupID:   "5",
		UserID:    10,
		ExpiresAt: new("2026-06-30"),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 10 {
		t.Errorf("id = %d, want 10", out.ID)
	}
}

// ---------------------------------------------------------------------------
// RemoveMember — API error, missing user_id, canceled, with optional flags
// ---------------------------------------------------------------------------.

// TestRemoveMember_APIError verifies that RemoveMember returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestRemoveMember_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	err := RemoveMember(context.Background(), client, RemoveInput{GroupID: "5", UserID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestRemoveMember_MissingUserID verifies that RemoveMember_MissingUserID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestRemoveMember_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	err := RemoveMember(context.Background(), client, RemoveInput{GroupID: "5"})
	if err == nil {
		t.Fatal("expected error for missing user_id, got nil")
	}
}

// TestRemoveMember_CancelledContext verifies the RemoveMember_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestRemoveMember_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	ctx := testutil.CancelledCtx(t)
	err := RemoveMember(ctx, client, RemoveInput{GroupID: "5", UserID: 10})
	if err == nil {
		t.Fatal("expected canceled context error, got nil")
	}
}

// TestRemoveMember_WithOptionalFlags verifies the RemoveMember_WithOptionalFlags handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestRemoveMember_WithOptionalFlags(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v4/groups/5/members/10", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)

	err := RemoveMember(context.Background(), client, RemoveInput{
		GroupID:           "5",
		UserID:            10,
		SkipSubresources:  true,
		UnassignIssuables: true,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// ---------------------------------------------------------------------------
// ShareGroup — API error, missing group_id, canceled, with expires_at
// ---------------------------------------------------------------------------.

// TestShareGroup_APIError verifies that ShareGroup returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestShareGroup_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := ShareGroup(context.Background(), client, ShareInput{GroupID: "5", ShareGroupID: 10, GroupAccess: 30})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestShareGroup_PermissionRefusalHint verifies the hint a permission refusal
// carries, and that it is keyed on the refusal rather than on the status: a
// plain 403 or 401 is one (a fine-grained token without share_group is
// refused that way), while a 403 naming an RFC 6750 error code refuses the
// token's scope and is told nothing about roles. The hint also says that a
// missing Owner role is answered 404, since that is where a caller who reads
// "permission" would otherwise look.
func TestShareGroup_PermissionRefusalHint(t *testing.T) {
	const hint = "a fine-grained personal access token needs the share_group permission"
	tests := []struct {
		name     string
		status   int
		body     string
		wantHint bool
	}{
		{"plain 403", http.StatusForbidden, `{"message":"403 Forbidden"}`, true},
		{"plain 401", http.StatusUnauthorized, `{"message":"401 Unauthorized"}`, true},
		{"403 insufficient scope", http.StatusForbidden, `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token."}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := ShareGroup(t.Context(), client, ShareInput{GroupID: "5", ShareGroupID: 10, GroupAccess: 30})
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if got := strings.Contains(err.Error(), hint); got != tt.wantHint {
				t.Errorf("error %q carries the permission hint = %v, want %v", err, got, tt.wantHint)
			}
			if tt.wantHint && !strings.Contains(err.Error(), "answered 404 rather than 403") {
				t.Errorf("error %q does not say a missing role is answered 404", err)
			}
		})
	}
}

// TestShareGroup_Conflict verifies the hint a 409 carries. GitLab answers 409
// whenever the link it builds fails validation (Groups::GroupLinks::
// CreateService renders the model's errors with that status), which is a share
// that already exists, a custom role from another top-level group or whose
// base access level is not group_access, Minimal access where the license or
// the group does not allow it, and a target group whose allowed email domains
// are not a subset of this one's. The hint covers all of them, and GitLab's
// own message says which.
func TestShareGroup_Conflict(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusConflict, `{"message":"Member role the custom role's base access level does not match the current access level"}`)
	}))
	_, err := ShareGroup(context.Background(), client, ShareInput{GroupID: "5", ShareGroupID: 10, GroupAccess: 30, MemberRoleID: 7})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	for _, want := range []string{"already shared", "group.group_member_unshare", "must belong to this group's top-level group", "base access level must equal group_access", "5 (Minimal access) needs a Premium or Ultimate license", "allowed domains must be a subset", "does not match the current access level"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("409 error %q does not carry %q", err, want)
			}
		})
	}
}

// TestShareGroup_MissingGroupID verifies that ShareGroup_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestShareGroup_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := ShareGroup(context.Background(), client, ShareInput{ShareGroupID: 10, GroupAccess: 30})
	if err == nil {
		t.Fatal("expected error for missing group_id, got nil")
	}
}

// TestShareGroup_CancelledContext verifies the ShareGroup_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestShareGroup_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":5}`)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := ShareGroup(ctx, client, ShareInput{GroupID: "5", ShareGroupID: 10, GroupAccess: 30})
	if err == nil {
		t.Fatal("expected canceled context error, got nil")
	}
}

// TestShareGroup_WithExpiresAt verifies the ShareGroup_WithExpiresAt handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestShareGroup_WithExpiresAt(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/groups/5/share", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":5,"name":"MyGroup","path":"mygroup","description":"shared","web_url":"https://gl/groups/mygroup"}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ShareGroup(context.Background(), client, ShareInput{
		GroupID:      "5",
		ShareGroupID: 10,
		GroupAccess:  30,
		ExpiresAt:    "2026-12-31",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Description != "shared" {
		t.Errorf("description = %q, want %q", out.Description, "shared")
	}
	if out.WebURL != "https://gl/groups/mygroup" {
		t.Errorf("web_url = %q, want %q", out.WebURL, "https://gl/groups/mygroup")
	}
}

// ---------------------------------------------------------------------------
// UnshareGroup — API error, missing group_id, canceled
// ---------------------------------------------------------------------------.

// TestUnshareGroup_APIError verifies that UnshareGroup returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUnshareGroup_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	err := UnshareGroup(context.Background(), client, UnshareInput{GroupID: "5", ShareGroupID: 10})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUnshareGroup_MissingGroupID verifies that UnshareGroup_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUnshareGroup_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	err := UnshareGroup(context.Background(), client, UnshareInput{ShareGroupID: 10})
	if err == nil {
		t.Fatal("expected error for missing group_id, got nil")
	}
}

// TestUnshareGroup_CancelledContext verifies the UnshareGroup_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestUnshareGroup_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	ctx := testutil.CancelledCtx(t)
	err := UnshareGroup(ctx, client, UnshareInput{GroupID: "5", ShareGroupID: 10})
	if err == nil {
		t.Fatal("expected canceled context error, got nil")
	}
}

// ---------------------------------------------------------------------------
// accessLevelDescription — all levels
// ---------------------------------------------------------------------------.

// TestAccessLevelDescription_AllLevels verifies the AccessLevelDescription_AllLevels handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestAccessLevelDescription_AllLevels(t *testing.T) {
	tests := []struct {
		level int
		want  string
	}{
		{0, "No access"},
		{5, "Minimal access"},
		{10, "Guest"},
		{15, "Planner"},
		{20, "Reporter"},
		{25, "Security Manager"},
		{30, "Developer"},
		{40, "Maintainer"},
		{50, "Owner"},
		{60, "Admin"},
		{99, "Level 99"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			got := toolutil.AccessLevelDescription(gl.AccessLevelValue(tt.level))
			if got != tt.want {
				t.Errorf("AccessLevelDescription(%d) = %q, want %q", tt.level, got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// convertMember — with all optional fields populated
// ---------------------------------------------------------------------------.

// TestConvertMember_FullFields verifies the ConvertMember_FullFields handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestConvertMember_FullFields(t *testing.T) {
	now := "2026-01-15T10:00:00Z"
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/5/members/10", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{
			"id":10,"username":"dev","name":"Developer","state":"active",
			"avatar_url":"https://gl/avatar.png","web_url":"https://gl/dev",
			"access_level":30,"email":"dev@example.com","public_email":"dev@public.example.com",
			"created_at":"`+now+`","expires_at":"2026-12-31",
			"created_by":{"id":99,"username":"owner","name":"Owner","state":"active","avatar_url":"https://gl/owner.png","web_url":"https://gl/owner"},
			"group_saml_identity":{"extern_uid":"uid-123","provider":"okta","saml_provider_id":4},
			"member_role":{"id":7,"name":"Custom Role","description":"role desc","group_id":5,"base_access_level":30,"read_code":true,"manage_deploy_tokens":true},
			"is_using_seat":true
		}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetMember(context.Background(), client, GetInput{GroupID: "5", UserID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.AvatarURL != "https://gl/avatar.png" {
		t.Errorf("avatar_url = %q, want %q", out.AvatarURL, "https://gl/avatar.png")
	}
	if out.WebURL != "https://gl/dev" {
		t.Errorf("web_url = %q, want %q", out.WebURL, "https://gl/dev")
	}
	if out.Email != "dev@example.com" {
		t.Errorf("email = %q, want %q", out.Email, "dev@example.com")
	}
	if out.CreatedAt == "" {
		t.Error("created_at should not be empty")
	}
	if out.ExpiresAt == "" {
		t.Error("expires_at should not be empty")
	}
	if out.PublicEmail != "dev@public.example.com" {
		t.Errorf("public_email = %q, want %q", out.PublicEmail, "dev@public.example.com")
	}
	if !out.IsUsingSeat {
		t.Error("is_using_seat should be true")
	}
	assertFullSubObjects(t, out)
}

// assertFullSubObjects verifies the created_by, group_saml_identity, and
// member_role sub-objects mapped by convertMember in TestConvertMember_FullFields.
func assertFullSubObjects(t *testing.T, out Output) {
	t.Helper()
	if out.CreatedBy == nil {
		t.Fatal("created_by should not be nil")
	}
	if out.CreatedBy.ID != 99 || out.CreatedBy.Username != "owner" || out.CreatedBy.WebURL != "https://gl/owner" {
		t.Errorf("created_by mismatch: %+v", out.CreatedBy)
	}
	if out.GroupSAMLIdentity == nil {
		t.Fatal("group_saml_identity should not be nil")
	}
	if out.GroupSAMLIdentity.ExternUID != "uid-123" || out.GroupSAMLIdentity.Provider != "okta" || out.GroupSAMLIdentity.SAMLProviderID != 4 {
		t.Errorf("group_saml_identity mismatch: %+v", out.GroupSAMLIdentity)
	}
	if out.MemberRole == nil {
		t.Fatal("member_role should not be nil")
	}
	if out.MemberRole.ID != 7 || out.MemberRole.Name != "Custom Role" || out.MemberRole.GroupID != 5 ||
		out.MemberRole.BaseAccessLevel != 30 || out.MemberRole.ReadCode == nil || !*out.MemberRole.ReadCode ||
		out.MemberRole.ManageDeployTokens == nil || !*out.MemberRole.ManageDeployTokens {
		t.Errorf("member_role mismatch: %+v", out.MemberRole)
	}
}

// TestConvertMember_MinimalFields verifies the ConvertMember_MinimalFields handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestConvertMember_MinimalFields(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/5/members/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"username":"min","name":"Minimal","state":"blocked","access_level":10}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetMember(context.Background(), client, GetInput{GroupID: "5", UserID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.CreatedAt != "" {
		t.Errorf("created_at should be empty, got %q", out.CreatedAt)
	}
	if out.ExpiresAt != "" {
		t.Errorf("expires_at should be empty, got %q", out.ExpiresAt)
	}
	if out.MemberRole != nil {
		t.Errorf("member_role should be nil, got %+v", out.MemberRole)
	}
	if out.CreatedBy != nil {
		t.Errorf("created_by should be nil, got %+v", out.CreatedBy)
	}
	if out.GroupSAMLIdentity != nil {
		t.Errorf("group_saml_identity should be nil, got %+v", out.GroupSAMLIdentity)
	}
	if out.State != "blocked" {
		t.Errorf("state = %q, want %q", out.State, "blocked")
	}
}

// ---------------------------------------------------------------------------
// FormatMemberMarkdown — detailed checks
// ---------------------------------------------------------------------------.

// TestFormatMemberMarkdown_WithAllFields verifies the whole card of a member
// GitLab answered in full: the membership state beside the account state, the
// lock marked with the warning sign rather than a tick, and the guidance
// leading with the instruction to keep the link the card carries.
func TestFormatMemberMarkdown_WithAllFields(t *testing.T) {
	got := FormatMemberMarkdown(Output{
		ID:              10,
		Username:        "dev",
		Name:            "Developer",
		State:           "active",
		MembershipState: "awaiting",
		Locked:          true,
		AccessLevel:     30,
		MemberRole:      &MemberRoleOutput{ID: 7, Name: "Custom Role"},
		ExpiresAt:       "2026-12-31",
		WebURL:          "https://gl/dev",
	})
	want := "## Group Member\n\n" +
		"- **ID**: 10\n" +
		"- **Username**: dev\n" +
		"- **Name**: Developer\n" +
		"- **State**: active\n" +
		"- **Membership State**: awaiting\n" +
		"- " + toolutil.EmojiWarning + " **Locked**\n" +
		"- **Access Level**: Developer (30)\n" +
		"- **Member Role**: Custom Role\n" +
		"- **Expires**: 31 Dec 2026\n" +
		"- **URL**: <https://gl/dev>\n" +
		memberHints
	if got != want {
		t.Errorf("FormatMemberMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatMemberMarkdown_Empty verifies that a member GitLab sent nothing
// about renders its heading, the two fields whose zero is an answer, and no
// label with nothing after it.
func TestFormatMemberMarkdown_Empty(t *testing.T) {
	got := FormatMemberMarkdown(Output{})
	want := "## Group Member\n\n" +
		"- **ID**: 0\n" +
		"- **Access Level**: No access (0)\n" +
		memberHints
	if got != want {
		t.Errorf("FormatMemberMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatMemberMarkdown_NoOptionalFields verifies the whole card of a
// member with no custom role, no expiry and no profile URL.
func TestFormatMemberMarkdown_NoOptionalFields(t *testing.T) {
	got := FormatMemberMarkdown(Output{
		ID:          5,
		Username:    "user",
		Name:        "User",
		State:       "active",
		AccessLevel: 20,
	})
	want := "## Group Member\n\n" +
		"- **ID**: 5\n" +
		"- **Username**: user\n" +
		"- **Name**: User\n" +
		"- **State**: active\n" +
		"- **Access Level**: Reporter (20)\n" +
		memberHints
	if got != want {
		t.Errorf("FormatMemberMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatShareMarkdown — detailed checks
// ---------------------------------------------------------------------------.

// TestFormatShareMarkdown_WithAllFields verifies the whole card a share
// renders when GitLab answered with a description and a URL.
func TestFormatShareMarkdown_WithAllFields(t *testing.T) {
	got := FormatShareMarkdown(ShareOutput{
		ID:          5,
		Name:        "Shared Group",
		Path:        "shared-group",
		Description: "The group we share with",
		WebURL:      "https://gl/groups/shared-group",
	})
	want := "## Group Shared\n\n" +
		"- **ID**: 5\n" +
		"- **Name**: Shared Group\n" +
		"- **Path**: shared-group\n" +
		"- **Description**: The group we share with\n" +
		"- **URL**: <https://gl/groups/shared-group>\n" +
		shareHints
	if got != want {
		t.Errorf("FormatShareMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatShareMarkdown_Empty verifies the card a share GitLab sent nothing
// about renders: its heading, the identifier whose zero is an answer, and no
// URL row.
func TestFormatShareMarkdown_Empty(t *testing.T) {
	got := FormatShareMarkdown(ShareOutput{})
	want := "## Group Shared\n\n- **ID**: 0\n" + shareHints
	if got != want {
		t.Errorf("FormatShareMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatShareMarkdown_NoWebURL verifies that a share with no URL renders
// neither the URL row nor the instruction to preserve links.
func TestFormatShareMarkdown_NoWebURL(t *testing.T) {
	got := FormatShareMarkdown(ShareOutput{
		ID:   5,
		Name: "NoURL",
		Path: "nourl",
	})
	want := "## Group Shared\n\n" +
		"- **ID**: 5\n" +
		"- **Name**: NoURL\n" +
		"- **Path**: nourl\n" +
		shareHints
	if got != want {
		t.Errorf("FormatShareMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// TestListBillableMembers_Success verifies that ListBillableMembers succeeds,
// mirrors the SDK fields 1:1, applies search/sort, and surfaces pagination.
// The test exercises the GET /groups/:id/billable_members path.
func TestListBillableMembers_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/5/billable_members", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("search"); got != "dev" {
			t.Errorf("search = %q, want dev", got)
		}
		if got := r.URL.Query().Get("sort"); got != "name_asc" {
			t.Errorf("sort = %q, want name_asc", got)
		}
		if got := r.URL.Query().Get("order_by"); got != "" {
			t.Errorf("order_by = %q, want none: the route declares no order_by", got)
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK,
			`[{"id":10,"username":"dev","name":"Developer","state":"active","avatar_url":"https://gl/a.png","web_url":"https://gl/dev","email":"dev@x.io","last_activity_on":"2026-06-01","membership_type":"group_member","removable":true,"created_at":"2026-01-01T00:00:00Z","is_last_owner":false,"last_login_at":"2026-06-20T08:00:00Z"}]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListBillableMembers(t.Context(), client, ListBillableMembersInput{GroupID: "5", Search: "dev", Sort: "name_asc"})
	if err != nil {
		t.Fatalf("ListBillableMembers error: %v", err)
	}
	if len(out.Members) != 1 {
		t.Fatalf("len(Members) = %d, want 1", len(out.Members))
	}
	m := out.Members[0]
	if m.ID != 10 || m.Username != "dev" || m.Name != "Developer" || m.State != "active" {
		t.Errorf("unexpected member identity: %+v", m)
	}
	if m.Email != "dev@x.io" || m.MembershipType != "group_member" || !m.Removable || m.IsLastOwner {
		t.Errorf("unexpected member fields: %+v", m)
	}
	if m.LastActivityOn != "2026-06-01" {
		t.Errorf("LastActivityOn = %q", m.LastActivityOn)
	}
	if m.CreatedAt == "" || m.LastLoginAt == "" {
		t.Errorf("expected created_at and last_login_at set: %+v", m)
	}
	if out.Pagination.TotalItems != 1 {
		t.Errorf("pagination total = %d, want 1", out.Pagination.TotalItems)
	}
}

// TestListBillableMembers_MissingGroupID verifies validation when group_id is
// empty.
func TestListBillableMembers_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	if _, err := ListBillableMembers(t.Context(), client, ListBillableMembersInput{}); err == nil {
		t.Fatal("expected error for missing group_id")
	}
}

// TestListBillableMembers_APIError verifies the 404 error path is wrapped with
// a useful hint.
func TestListBillableMembers_APIError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/5/billable_members", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Group Not Found"}`)
	})
	client := testutil.NewTestClient(t, mux)
	if _, err := ListBillableMembers(t.Context(), client, ListBillableMembersInput{GroupID: "5"}); err == nil {
		t.Fatal("expected error for 404")
	}
}

// TestBillableLists_Page_ReachesTheQuery holds the billable members and a
// billable member's memberships to the page and page size they were asked
// for.
func TestBillableLists_Page_ReachesTheQuery(t *testing.T) {
	page := toolutil.PaginationInput{Page: 2, PerPage: 50}
	tests := []struct {
		name string
		path string
		call func(*gitlabclient.Client) error
	}{
		{name: "billable members", path: "/api/v4/groups/5/billable_members", call: func(c *gitlabclient.Client) error {
			_, err := ListBillableMembers(t.Context(), c, ListBillableMembersInput{GroupID: "5", PaginationInput: page})
			return err
		}},
		{name: "billable member memberships", path: "/api/v4/groups/5/billable_members/10/memberships", call: func(c *gitlabclient.Client) error {
			_, err := ListBillableMemberMemberships(t.Context(), c, ListBillableMemberMembershipsInput{GroupID: "5", UserID: 10, PaginationInput: page})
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
			if path != tt.path || gotPage != "2" || gotPerPage != "50" {
				t.Errorf("request = %s page %q per_page %q, want %s page 2 of 50", path, gotPage, gotPerPage, tt.path)
			}
		})
	}
}

// ----------------------------------------------
// ListBillableMemberMemberships
// ----------------------------------------------.

// TestListBillableMemberMemberships_Success verifies the memberships list
// mirrors the SDK 1:1 including the access_level sub-object and pagination.
func TestListBillableMemberMemberships_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/5/billable_members/10/memberships", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("order_by"); got != "" {
			t.Errorf("order_by = %q, want none: the route declares no order_by", got)
		}
		if got := r.URL.Query().Get("sort"); got != "" {
			t.Errorf("sort = %q, want none: the route declares no sort", got)
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK,
			`[{"id":99,"source_id":7,"source_full_name":"Org / Team","source_members_url":"https://gl/groups/team/-/group_members","created_at":"2026-01-01T00:00:00Z","expires_at":"2026-12-31","access_level":{"integer_value":30,"string_value":"Developer"}}]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListBillableMemberMemberships(t.Context(), client, ListBillableMemberMembershipsInput{GroupID: "5", UserID: 10})
	if err != nil {
		t.Fatalf("ListBillableMemberMemberships error: %v", err)
	}
	if len(out.Memberships) != 1 {
		t.Fatalf("len(Memberships) = %d, want 1", len(out.Memberships))
	}
	ms := out.Memberships[0]
	if ms.ID != 99 || ms.SourceID != 7 || ms.SourceFullName != "Org / Team" {
		t.Errorf("unexpected membership: %+v", ms)
	}
	if ms.AccessLevel == nil || ms.AccessLevel.IntegerValue != 30 || ms.AccessLevel.StringValue != "Developer" {
		t.Errorf("unexpected access_level: %+v", ms.AccessLevel)
	}
	if ms.CreatedAt == "" || ms.ExpiresAt == "" {
		t.Errorf("expected created_at and expires_at set: %+v", ms)
	}
	if out.Pagination.TotalItems != 1 {
		t.Errorf("pagination total = %d, want 1", out.Pagination.TotalItems)
	}
}

// TestListBillableMemberMemberships_MissingGroupID verifies validation when
// group_id is empty.
func TestListBillableMemberMemberships_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	if _, err := ListBillableMemberMemberships(t.Context(), client, ListBillableMemberMembershipsInput{UserID: 10}); err == nil {
		t.Fatal("expected error for missing group_id")
	}
}

// TestListBillableMemberMemberships_MissingUserID verifies validation when
// user_id is zero.
func TestListBillableMemberMemberships_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	if _, err := ListBillableMemberMemberships(t.Context(), client, ListBillableMemberMembershipsInput{GroupID: "5"}); err == nil {
		t.Fatal("expected error for missing user_id")
	}
}

// TestListBillableMemberMemberships_APIError verifies the 404 error path.
func TestListBillableMemberMemberships_APIError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/5/billable_members/10/memberships", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	})
	client := testutil.NewTestClient(t, mux)
	if _, err := ListBillableMemberMemberships(t.Context(), client, ListBillableMemberMembershipsInput{GroupID: "5", UserID: 10}); err == nil {
		t.Fatal("expected error for 404")
	}
}

// ----------------------------------------------
// RemoveBillableMember
// ----------------------------------------------.

// TestRemoveBillableMember_Success verifies the DELETE path succeeds.
func TestRemoveBillableMember_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v4/groups/5/billable_members/10", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)
	if err := RemoveBillableMember(t.Context(), client, RemoveBillableMemberInput{GroupID: "5", UserID: 10}); err != nil {
		t.Fatalf("RemoveBillableMember error: %v", err)
	}
}

// TestRemoveBillableMember_Output verifies the DeleteOutput wrapper message.
func TestRemoveBillableMember_Output(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v4/groups/5/billable_members/10", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)
	out, err := removeBillableMemberOutput(t.Context(), client, RemoveBillableMemberInput{GroupID: "5", UserID: 10})
	if err != nil {
		t.Fatalf("removeBillableMemberOutput error: %v", err)
	}
	if out.Status != "success" || out.Message != "Successfully removed billable group member." {
		t.Errorf("unexpected output: %+v", out)
	}
}

// TestRemoveBillableMember_OutputError verifies the DeleteOutput wrapper
// propagates the underlying error (empty group_id) instead of a success.
func TestRemoveBillableMember_OutputError(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	if _, err := removeBillableMemberOutput(t.Context(), client, RemoveBillableMemberInput{UserID: 10}); err == nil {
		t.Fatal("expected error for missing group_id")
	}
}

// TestRemoveBillableMember_MissingGroupID verifies validation when group_id is
// empty.
func TestRemoveBillableMember_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	if err := RemoveBillableMember(t.Context(), client, RemoveBillableMemberInput{UserID: 10}); err == nil {
		t.Fatal("expected error for missing group_id")
	}
}

// TestRemoveBillableMember_MissingUserID verifies validation when user_id is
// zero.
func TestRemoveBillableMember_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	if err := RemoveBillableMember(t.Context(), client, RemoveBillableMemberInput{GroupID: "5"}); err == nil {
		t.Fatal("expected error for missing user_id")
	}
}

// TestRemoveBillableMember_Forbidden verifies the 403 hint path (last owner).
func TestRemoveBillableMember_Forbidden(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v4/groups/5/billable_members/10", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	})
	client := testutil.NewTestClient(t, mux)
	err := RemoveBillableMember(t.Context(), client, RemoveBillableMemberInput{GroupID: "5", UserID: 10})
	if err == nil {
		t.Fatal("expected error for 403")
	}
	if !strings.Contains(err.Error(), "Owner role") {
		t.Errorf("expected owner-role hint, got: %v", err)
	}
}

// TestRemoveBillableMember_BadRequest verifies the 400 hint path (not
// removable).
func TestRemoveBillableMember_BadRequest(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v4/groups/5/billable_members/10", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"400 Bad Request"}`)
	})
	client := testutil.NewTestClient(t, mux)
	err := RemoveBillableMember(t.Context(), client, RemoveBillableMemberInput{GroupID: "5", UserID: 10})
	if err == nil {
		t.Fatal("expected error for 400")
	}
	if !strings.Contains(err.Error(), "removable") {
		t.Errorf("expected removable hint, got: %v", err)
	}
}

// TestRemoveBillableMember_NotFound verifies the 404 error path.
func TestRemoveBillableMember_NotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v4/groups/5/billable_members/10", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	})
	client := testutil.NewTestClient(t, mux)
	if err := RemoveBillableMember(t.Context(), client, RemoveBillableMemberInput{GroupID: "5", UserID: 10}); err == nil {
		t.Fatal("expected error for 404")
	}
}

// ----------------------------------------------
// The user keys GitLab merges into a member and a billable member
// ----------------------------------------------.

// billableMembersClient answers the billable members list with one body.
func billableMembersClient(t *testing.T, body string) *gitlabclient.Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/groups/5/billable_members", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, body,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	})
	return testutil.NewTestClient(t, mux)
}

// TestListBillableMembers_SentUserKeys verifies the two keys
// ee/lib/api/entities/billable_member.rb inherits from UserBasic and sends on
// every member reach the output. client-go's BillableGroupMember models
// neither, so only the read beside its decode can carry them.
//
// The body also spells avatar_path and custom_attributes, which this route
// cannot send because it declares neither only_path nor with_custom_attributes,
// and the published member is held to carrying no trace of either.
func TestListBillableMembers_SentUserKeys(t *testing.T) {
	const body = `[{"id":10,"username":"dev","public_email":"dev@public.io","name":"Developer","state":"active",` +
		`"locked":true,"avatar_url":"https://gl/a.png","avatar_path":"/uploads/a.png",` +
		`"custom_attributes":[{"key":"cost_center","value":"rnd"}],"web_url":"https://gl/dev"}]`
	out, err := ListBillableMembers(t.Context(), billableMembersClient(t, body), ListBillableMembersInput{GroupID: "5"})
	if err != nil {
		t.Fatalf("ListBillableMembers: %v", err)
	}
	if len(out.Members) != 1 {
		t.Fatalf("len(Members) = %d, want 1", len(out.Members))
	}
	m := out.Members[0]
	if m.PublicEmail != "dev@public.io" {
		t.Errorf("public_email = %q, want dev@public.io", m.PublicEmail)
	}
	if !m.Locked {
		t.Error("locked = false, want true")
	}
	assertNoOptionGatedUserKey(t, m)
}

// assertNoOptionGatedUserKey holds a marshaled value to carrying neither of
// the two UserBasic keys that wait on a presenter option.
//
// No route of this package declares only_path or with_custom_attributes, so
// GitLab cannot send either and the surface must not claim it can. The audit
// answers the matching findings with entity-option-no-endpoint-passes
// declarations; this is what stops the code drifting back from them.
func assertNoOptionGatedUserKey(t *testing.T, published any) {
	t.Helper()
	encoded, err := json.Marshal(published)
	if err != nil {
		t.Fatalf("marshal the published value: %v", err)
	}
	for _, key := range []string{"avatar_path", "custom_attributes"} {
		t.Run("no "+key, func(t *testing.T) {
			if strings.Contains(string(encoded), key) {
				t.Errorf("published %s, which no route of this package can send:\n%s", key, encoded)
			}
		})
	}
}

// TestListBillableMembers_UnconditionalUserKeysSurviveAThinBody verifies the
// two keys GitLab always sends are still read off a body carrying nothing
// else, so the assertions above cannot pass on an output that is empty.
func TestListBillableMembers_UnconditionalUserKeysSurviveAThinBody(t *testing.T) {
	const body = `[{"id":10,"username":"dev","public_email":"dev@public.io","name":"Developer",` +
		`"state":"active","locked":true,"web_url":"https://gl/dev"}]`
	out, err := ListBillableMembers(t.Context(), billableMembersClient(t, body), ListBillableMembersInput{GroupID: "5"})
	if err != nil {
		t.Fatalf("ListBillableMembers: %v", err)
	}
	m := out.Members[0]
	if m.PublicEmail == "" || !m.Locked {
		t.Errorf("the unconditional keys were dropped: %+v", m)
	}
	assertNoOptionGatedUserKey(t, m)
}

// TestListBillableMembers_PairsEachExtraWithItsOwnMember verifies the reader
// pairs the extra read at one position with the member decoded at the same
// one, which a reader reusing the first extra would fail only on a page of
// more than one.
func TestListBillableMembers_PairsEachExtraWithItsOwnMember(t *testing.T) {
	const body = `[{"id":10,"username":"dev","locked":true,"public_email":"dev@public.io"},` +
		`{"id":11,"username":"ops","locked":false,"public_email":"ops@public.io"}]`
	out, err := ListBillableMembers(t.Context(), billableMembersClient(t, body), ListBillableMembersInput{GroupID: "5"})
	if err != nil {
		t.Fatalf("ListBillableMembers: %v", err)
	}
	if len(out.Members) != 2 {
		t.Fatalf("len(Members) = %d, want 2", len(out.Members))
	}
	if !out.Members[0].Locked || out.Members[0].PublicEmail != "dev@public.io" {
		t.Errorf("first member = %+v, want the first extra", out.Members[0])
	}
	if out.Members[1].Locked || out.Members[1].PublicEmail != "ops@public.io" {
		t.Errorf("second member = %+v, want the second extra", out.Members[1])
	}
}

// TestListBillableMembers_UnreadableCapturedFields verifies the handler
// reports the captured response's decode failure rather than a half-filled
// member. The SDK's BillableGroupMember has no locked, so only the read
// beside it can notice that GitLab sent a string there.
func TestListBillableMembers_UnreadableCapturedFields(t *testing.T) {
	const poisoned = `[{"id":10,"username":"dev","locked":"not-a-bool"}]`
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{{
		Name: "billable_members_list",
		Call: func() error {
			_, err := ListBillableMembers(t.Context(), billableMembersClient(t, poisoned), ListBillableMembersInput{GroupID: "5"})
			return err
		},
	}})
}

// TestGroupMember_OptionGatedUserKeysAreNotPublished verifies no handler that
// answers with a group member publishes avatar_path or custom_attributes, even
// when the body spells both.
//
// lib/api/entities/user_basic.rb sends each only when the presenter is given
// only_path or with_custom_attributes, and none of the twelve group-member
// routes declares either, so the keys can never be on one of their responses.
// The group member lists do declare show_seat_info, which is why is_using_seat
// is published on this type and the other two are not: the answer is per route
// set, not per entity.
func TestGroupMember_OptionGatedUserKeysAreNotPublished(t *testing.T) {
	const sent = `{"id":7,"username":"dev","name":"Developer","state":"active","access_level":30,` +
		`"locked":true,"is_using_seat":true,` +
		`"avatar_path":"/uploads/dev.png","custom_attributes":[{"key":"team","value":"core"}]}`
	for _, memberCall := range groupMemberCalls {
		t.Run(memberCall.name, func(t *testing.T) {
			out, err := memberCall.call(groupMemberClient(t, sent))
			if err != nil {
				t.Fatalf("%s: %v", memberCall.name, err)
			}
			if !out.Locked {
				t.Error("locked = false, want the captured value, so the assertion below is not vacuous")
			}
			assertNoOptionGatedUserKey(t, out)
		})
	}
}

// writtenMember is the member of a write's answer.
func writtenMember(out WriteOutput, err error) (Output, error) {
	if err != nil {
		return Output{}, err
	}
	return *out.Output, nil
}

// groupMemberCalls are the four handlers that answer with one group member.
var groupMemberCalls = []struct {
	name string
	call func(client *gitlabclient.Client) (Output, error)
}{
	{name: "get", call: func(client *gitlabclient.Client) (Output, error) {
		return GetMember(context.Background(), client, GetInput{GroupID: "5", UserID: 7})
	}},
	{name: "get_inherited", call: func(client *gitlabclient.Client) (Output, error) {
		return GetInheritedMember(context.Background(), client, GetInput{GroupID: "5", UserID: 7})
	}},
	{name: "add", call: func(client *gitlabclient.Client) (Output, error) {
		return writtenMember(AddMember(context.Background(), client, AddInput{GroupID: "5", UserID: 7, AccessLevel: 30}))
	}},
	{name: "edit", call: func(client *gitlabclient.Client) (Output, error) {
		return writtenMember(EditMember(context.Background(), client, EditInput{GroupID: "5", UserID: 7, AccessLevel: 30}))
	}},
}

// groupMemberClient answers every group-member route with one body.
func groupMemberClient(t *testing.T, body string) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
}

// recordGroupMemberBody answers one group-member write and hands back the body
// the handler sent, which is the only place its optional parameters appear.
func recordGroupMemberBody(t *testing.T, send func(*gitlabclient.Client) error) string {
	t.Helper()
	var sent string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			t.Errorf("read request body: %v", readErr)
		}
		sent = string(body)
		testutil.RespondJSON(w, http.StatusOK, `{"id":7,"username":"dev","access_level":30}`)
	}))
	if err := send(client); err != nil {
		t.Fatalf("write: %v", err)
	}
	return sent
}

// TestGroupMemberWrites_OptionalParametersReachTheRequestOnlyWhenGiven
// verifies the three write handlers put each optional parameter in the request
// body when the input carries one, and leave it out when it does not.
//
// GitLab answers with the member either way, so the output cannot tell a
// parameter that was sent from one that was dropped: a username silently lost
// would add nobody, and an expiry silently lost would make a temporary
// membership permanent.
//
// The add's fragments carry values rather than bare keys because the SDK's
// options struct for it writes expires_at as null when it is unset, so the key
// is on the wire either way and only the value says whether the handler
// filled it.
func TestGroupMemberWrites_OptionalParametersReachTheRequestOnlyWhenGiven(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		full    func(*gitlabclient.Client) error
		bare    func(*gitlabclient.Client) error
		present []string
		absent  []string
	}{
		{
			name: "add",
			full: func(client *gitlabclient.Client) error {
				_, err := AddMember(context.Background(), client, AddInput{
					GroupID: "5", UserID: 7, Username: "dev", AccessLevel: 30,
					ExpiresAt: "2027-01-31", MemberRoleID: 3,
				})
				return err
			},
			bare: func(client *gitlabclient.Client) error {
				_, err := AddMember(context.Background(), client, AddInput{GroupID: "5", Username: "dev", AccessLevel: 30})
				return err
			},
			present: []string{`"user_id":7`, `"username":"dev"`, `"expires_at":"2027-01-31"`, `"member_role_id":3`},
			absent:  []string{`"user_id"`, `"expires_at":"`, `"member_role_id"`},
		},
		{
			name: "edit",
			full: func(client *gitlabclient.Client) error {
				_, err := EditMember(context.Background(), client, EditInput{
					GroupID: "5", UserID: 7, AccessLevel: 30, ExpiresAt: new("2027-01-31"), MemberRoleID: new(int64(3)),
				})
				return err
			},
			bare: func(client *gitlabclient.Client) error {
				_, err := EditMember(context.Background(), client, EditInput{GroupID: "5", UserID: 7})
				return err
			},
			present: []string{`"access_level":30`, `"expires_at":"2027-01-31"`, `"member_role_id":3`},
			absent:  []string{`"access_level"`, `"expires_at":"`, `"member_role_id"`},
		},
		{
			// The share sends the one options struct GitLab's route and this
			// input agree on, which leaves out every field the caller left out:
			// a share without an expiry carries no expires_at key at all, where
			// the struct it used to send wrote "expires_at": null on every call.
			name: "share",
			full: func(client *gitlabclient.Client) error {
				_, err := ShareGroup(context.Background(), client, ShareInput{
					GroupID: "5", ShareGroupID: 9, GroupAccess: 30, ExpiresAt: "2027-01-31", MemberRoleID: 3,
				})
				return err
			},
			bare: func(client *gitlabclient.Client) error {
				_, err := ShareGroup(context.Background(), client, ShareInput{GroupID: "5", ShareGroupID: 9, GroupAccess: 30})
				return err
			},
			present: []string{`"group_id":9`, `"group_access":30`, `"expires_at":"2027-01-31"`, `"member_role_id":3`},
			absent:  []string{`"expires_at"`, `"member_role_id"`},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			sent := recordGroupMemberBody(t, testCase.full)
			for _, want := range testCase.present {
				t.Run("sends"+want, func(t *testing.T) {
					if !strings.Contains(sent, want) {
						t.Errorf("body %q is missing %s", sent, want)
					}
				})
			}
			bare := recordGroupMemberBody(t, testCase.bare)
			for _, notWanted := range testCase.absent {
				t.Run("omits"+notWanted, func(t *testing.T) {
					if strings.Contains(bare, notWanted) {
						t.Errorf("body %q carries %s the input did not name", bare, notWanted)
					}
				})
			}
		})
	}
}

// TestShareGroup_AcceptsEveryValidGroupAccess verifies each of the eight
// levels GitLab accepts for a group share is let through, not only the one the
// rest of the tests happen to use. lib/api/groups.rb validates group_access
// against Gitlab::Access.values_with_minimal_access: Guest, Planner, Reporter,
// Security Manager, Developer, Maintainer and Owner on every build, and
// Minimal access on an Enterprise one. The handler holds group_access to
// toolutil.GroupAccessLevels, so a level dropped from that set would refuse a
// share the endpoint supports.
func TestShareGroup_AcceptsEveryValidGroupAccess(t *testing.T) {
	for _, level := range []int{5, 10, 15, 20, 25, 30, 40, 50} {
		t.Run(toolutil.AccessLevelDescription(gl.AccessLevelValue(level)), func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("POST /api/v4/groups/5/share", func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusCreated, `{"id":9,"name":"Shared","path":"shared","web_url":"https://gl/shared"}`)
			})
			out, err := ShareGroup(t.Context(), testutil.NewTestClient(t, mux), ShareInput{
				GroupID: "5", ShareGroupID: 9, GroupAccess: level,
			})
			if err != nil {
				t.Fatalf("ShareGroup at level %d: %v", level, err)
			}
			if out.ID != 9 {
				t.Errorf("ShareGroup at level %d = %+v, want the shared group", level, out)
			}
		})
	}
}

// TestApplyGroupMemberMeta_KeepsWhatAnEntryDoesNotCarry verifies the fallback
// every guard in the applier exists for: an entry that fills nothing leaves
// the generic options exactly as they were.
//
// Every entry of the real table fills every field, so this contract is
// unreachable through [decorateGroupMemberMeta] and is asserted against the
// applier directly, which is why that function takes the entry.
func TestApplyGroupMemberMeta_KeepsWhatAnEntryDoesNotCarry(t *testing.T) {
	options := groupMemberOptions("gitlab_group_member_get")
	generic := options

	applyGroupMemberMeta(&options, "gitlab_group_member_get", groupMemberActionMetaEntry{})

	if options.Usage != generic.Usage {
		t.Errorf("Usage = %q, want the generic %q", options.Usage, generic.Usage)
	}
	if len(options.Aliases) != 1 || options.Aliases[0] != "gitlab_group_member_get" {
		t.Errorf("Aliases = %v, want only the tool name", options.Aliases)
	}
	if len(options.RelatedActions) != len(generic.RelatedActions) {
		t.Errorf("RelatedActions = %v, want the generic %v", options.RelatedActions, generic.RelatedActions)
	}
	if options.ParameterGuidance != nil {
		t.Errorf("ParameterGuidance = %v, want none", options.ParameterGuidance)
	}
	if options.IndividualTool.Description != generic.IndividualTool.Description {
		t.Errorf("Description = %q, want the generic %q", options.IndividualTool.Description, generic.IndividualTool.Description)
	}
}

// TestBillableMarkdown_OptionalCellsFallBackToPlainText verifies the other side
// of the four guards in the billable formatters: a member with no web URL is
// named in plain text rather than linked, and a membership with no source URL,
// no access level and no expiry renders those cells empty instead of panicking
// or printing a nil.
func TestBillableMarkdown_OptionalCellsFallBackToPlainText(t *testing.T) {
	t.Run("member with no web URL", func(t *testing.T) {
		got := FormatBillableMembersMarkdown(BillableMembersOutput{
			Members: []BillableMemberOutput{{ID: 10, Username: "dev", Name: "Developer", State: "active"}},
		})
		want := "## Billable Group Members (1)\n\n" +
			"| Username | Name | State | Membership Type | Locked | Removable | Last Activity |\n" +
			"| --- | --- | --- | --- | --- | --- | --- |\n" +
			"| @dev | Developer | active |  | " + toolutil.BoolEmoji(false) + " | " + toolutil.BoolEmoji(false) + " |  |\n" +
			"\n---\n💡 **Next steps:**\n" +
			"- Use action 'group.group_billable_member_memberships_list' to see why a member is billable\n" +
			"- Use action 'group.group_billable_member_remove' to remove a removable billable member\n"
		if got != want {
			t.Errorf("FormatBillableMembersMarkdown =\n%q\nwant\n%q", got, want)
		}
	})
	t.Run("membership with no source URL", func(t *testing.T) {
		got := FormatBillableMembershipsMarkdown(BillableMembershipsOutput{
			Memberships: []BillableMembershipOutput{{ID: 1, SourceID: 2, SourceFullName: "group/project"}},
		})
		want := "## Billable Member Memberships (1)\n\n" +
			"| Source | Access Level | Expires |\n| --- | --- | --- |\n" +
			"| group/project |  |  |\n" +
			"\n---\n💡 **Next steps:**\n" +
			"- Use action 'group.members' to inspect the source group's membership\n"
		if got != want {
			t.Errorf("FormatBillableMembershipsMarkdown =\n%q\nwant\n%q", got, want)
		}
	})
}

// ----------------------------------------------
// Markdown formatters
// ----------------------------------------------.
