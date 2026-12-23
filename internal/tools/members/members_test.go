// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// members_test.go contains unit tests for GitLab project member operations.
// Tests use httptest to mock the GitLab API and verify member listing with
// query filters, pagination, access level description mapping, and error
// handling including context cancellation.
package members

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestEdit_MemberRoleIDZero_SendsNull holds a project member's member_role_id
// of 0 to null, which is how GitLab takes a custom role off a member, and a
// field left out to nothing at all (issue 1306).
func TestEdit_MemberRoleIDZero_SendsNull(t *testing.T) {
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
			params := map[string]any{"project_id": "42", "user_id": 9, "access_level": 20}
			maps.Copy(params, tc.params)
			input, err := toolutil.UnmarshalParams[EditInput](params)
			if err != nil {
				t.Fatalf("UnmarshalParams() error: %v", err)
			}
			client, recorder := testutil.RecordWrites(t, `{}`, `{"id":9,"username":"u","access_level":20}`)
			if _, err = Edit(t.Context(), client, input); err != nil {
				t.Fatalf("Edit() error: %v", err)
			}
			got, sent := recorder.Member("member_role_id")
			if sent != tc.sent || got != tc.want {
				t.Errorf("member_role_id = %q (sent %v), want %q (sent %v)", got, sent, tc.want, tc.sent)
			}
		})
	}
}

// Test endpoint paths and format strings for project member operation tests.
const (
	pathProjectMembers         = "/api/v4/projects/42/members/all"
	fmtMembersListErr          = "List() unexpected error: %v"
	fmtOutMembers0UsernameWant = "out.Members[0].Username = %q, want %q"
	testProjectID              = "42"
	testFieldUserID            = "user_id"
	testUsername               = "alice"
	fmtErrShouldContain        = "error %q should contain %q"
	fmtOutUsernameWant         = "out.Username = %q, want %q"
	// The member fields GitLab is sent, as the write endpoints spell them on
	// the wire; the body assertions below name keys, not Go fields.
	fieldUsername     = "username"
	fieldExpiresAt    = "expires_at"
	fieldMemberRoleID = "member_role_id"
	pathAddMember     = "/api/v4/projects/42/members"
)

// TestProjectMembersList_Success verifies that projectMembersList returns all
// members with correct usernames, access levels, and human-readable access
// level descriptions. The mock returns two members with Developer and
// Maintainer permissions.
func TestProjectMembersList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectMembers {
			testutil.RespondJSONWithPagination(
				w, http.StatusOK,
				`[{"id":1,"username":"jdoe","name":"John Doe","state":"active","access_level":30,"web_url":"https://gitlab.example.com/jdoe"},{"id":2,"username":"asmith","name":"Alice Smith","state":"active","access_level":40,"web_url":"https://gitlab.example.com/asmith"}]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"},
			)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
	if err != nil {
		t.Fatalf(fmtMembersListErr, err)
	}
	if len(out.Members) != 2 {
		t.Fatalf("len(out.Members) = %d, want 2", len(out.Members))
	}
	if out.Members[0].Username != "jdoe" {
		t.Errorf(fmtOutMembers0UsernameWant, out.Members[0].Username, "jdoe")
	}
	if out.Members[0].AccessLevel != 30 {
		t.Errorf("out.Members[0].AccessLevel = %d, want 30", out.Members[0].AccessLevel)
	}
	if out.Members[1].AccessLevel != 40 {
		t.Errorf("out.Members[1].AccessLevel = %d, want 40", out.Members[1].AccessLevel)
	}
	if out.Pagination.TotalItems != 2 {
		t.Errorf("out.Pagination.TotalItems = %d, want 2", out.Pagination.TotalItems)
	}
}

// TestProjectMembersList_WithQuery verifies that projectMembersList forwards
// the query filter parameter to the GitLab API to search members by name
// or username.
func TestProjectMembersList_WithQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectMembers {
			if r.URL.Query().Get("query") != "alice" {
				t.Errorf("expected query param 'alice', got %q", r.URL.Query().Get("query"))
			}
			testutil.RespondJSON(
				w, http.StatusOK,
				`[{"id":2,"username":"asmith","name":"Alice Smith","state":"active","access_level":40,"web_url":"https://gitlab.example.com/asmith"}]`,
			)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: testProjectID,
		Query:     "alice",
	})
	if err != nil {
		t.Fatalf(fmtMembersListErr, err)
	}
	if len(out.Members) != 1 {
		t.Fatalf("len(out.Members) = %d, want 1", len(out.Members))
	}
	if out.Members[0].Username != "asmith" {
		t.Errorf(fmtOutMembers0UsernameWant, out.Members[0].Username, "asmith")
	}
}

// TestProjectMembersList_Empty verifies that projectMembersList returns an
// empty member slice when the GitLab API returns no members.
func TestProjectMembersList_Empty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
	if err != nil {
		t.Fatalf(fmtMembersListErr, err)
	}
	if len(out.Members) != 0 {
		t.Errorf("len(out.Members) = %d, want 0", len(out.Members))
	}
}

// TestProjectMembersList_APIError verifies that projectMembersList propagates
// a 403 Forbidden error returned by the GitLab API.
func TestProjectMembersList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
	if err == nil {
		t.Fatal("List() expected error for 403 response, got nil")
	}
}

// TestProjectMembersList_CancelledContext verifies that projectMembersList
// returns an error immediately when called with an already-canceled context.
func TestProjectMembersList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := List(ctx, client, ListInput{ProjectID: testProjectID})
	if err == nil {
		t.Fatal("List() expected error for canceled context, got nil")
	}
}

// TestAccessLevelDescription_Mapping uses table-driven subtests to verify
// that the numeric access_level returned by List is preserved 1:1 and that
// the access-level Markdown rendering derives the human-readable label
// (10=Guest through 50=Owner) from that numeric value via the shared
// toolutil helper.
func TestAccessLevelDescription_Mapping(t *testing.T) {
	tests := []struct {
		name        string
		json        string
		accessLevel int
		want        string
	}{
		{"Guest", `[{"id":1,"username":"u","name":"n","state":"active","access_level":10,"web_url":"https://gitlab.example.com/u"}]`, 10, "Guest (10)"},
		{"Reporter", `[{"id":1,"username":"u","name":"n","state":"active","access_level":20,"web_url":"https://gitlab.example.com/u"}]`, 20, "Reporter (20)"},
		{"Developer", `[{"id":1,"username":"u","name":"n","state":"active","access_level":30,"web_url":"https://gitlab.example.com/u"}]`, 30, "Developer (30)"},
		{"Maintainer", `[{"id":1,"username":"u","name":"n","state":"active","access_level":40,"web_url":"https://gitlab.example.com/u"}]`, 40, "Maintainer (40)"},
		{"Owner", `[{"id":1,"username":"u","name":"n","state":"active","access_level":50,"web_url":"https://gitlab.example.com/u"}]`, 50, "Owner (50)"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tc.json)
			}))

			out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
			if err != nil {
				t.Fatalf(fmtMembersListErr, err)
			}
			if out.Members[0].AccessLevel != tc.accessLevel {
				t.Errorf("AccessLevel = %d, want %d", out.Members[0].AccessLevel, tc.accessLevel)
			}
			want := "## Member: u\n\n" +
				"- **ID**: 1\n" +
				"- **Name**: n\n" +
				"- **Username**: u\n" +
				"- **State**: active\n" +
				"- **Access Level**: " + tc.want + "\n" +
				"- **URL**: <https://gitlab.example.com/u>\n" +
				memberCardHints
			if got := FormatMarkdown(out.Members[0]); got != want {
				t.Errorf("FormatMarkdown =\n%q\nwant\n%q", got, want)
			}
		})
	}
}

// TestProjectMembersList_WithPagination verifies that projectMembersList
// correctly forwards page and per_page parameters to the API and parses
// the pagination response headers.
func TestProjectMembersList_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectMembers {
			if r.URL.Query().Get("page") != "2" {
				t.Errorf("expected page=2, got %q", r.URL.Query().Get("page"))
			}
			if r.URL.Query().Get("per_page") != "5" {
				t.Errorf("expected per_page=5, got %q", r.URL.Query().Get("per_page"))
			}
			testutil.RespondJSONWithPagination(
				w, http.StatusOK,
				`[{"id":6,"username":"user6","name":"User Six","state":"active","access_level":30,"web_url":"https://gitlab.example.com/user6"}]`,
				testutil.PaginationHeaders{Page: "2", PerPage: "5", Total: "6", TotalPages: "2", PrevPage: "1"},
			)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID: testProjectID,
		Page:      2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtMembersListErr, err)
	}
	if out.Pagination.Page != 2 {
		t.Errorf("out.Pagination.Page = %d, want 2", out.Pagination.Page)
	}
	if out.Pagination.PerPage != 5 {
		t.Errorf("out.Pagination.PerPage = %d, want 5", out.Pagination.PerPage)
	}
}

// assertQueryParam reports a query parameter GitLab was not sent as expected.
// It reports with t.Errorf and never t.Fatalf because its callers run on the
// httptest handler's goroutine, where an abort would kill the server's
// goroutine instead of failing the test. The parameters are asserted one by
// one for the same reason: a subtest cannot be opened off the test goroutine.
func assertQueryParam(t *testing.T, q url.Values, key, want string) {
	t.Helper()
	if got := q.Get(key); got != want {
		t.Errorf("query %s = %q, want %q", key, got, want)
	}
}

// TestProjectMembersList_AllListOptions verifies that projectMembersList
// forwards show_seat_info and user_ids[] query parameters to the GitLab API,
// and no order_by or sort, which GET /projects/:id/members does not declare
// (issue 1670).
func TestProjectMembersList_AllListOptions(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathProjectMembers {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Has("order_by") || q.Has("sort") {
			t.Errorf("query carries order_by or sort: %s", r.URL.RawQuery)
		}
		assertQueryParam(t, q, "show_seat_info", "true")
		if got := q["user_ids[]"]; len(got) != 2 || got[0] != "10" || got[1] != "20" {
			t.Errorf("query user_ids[] = %v, want [10 20]", got)
		}
		testutil.RespondJSON(
			w, http.StatusOK,
			`[{"id":10,"username":"u","name":"n","state":"active","access_level":30,"web_url":"https://gitlab.example.com/u"}]`,
		)
	}))

	out, err := List(context.Background(), client, ListInput{
		ProjectID:    testProjectID,
		ShowSeatInfo: true,
		UserIDs:      []int{10, 20},
	})
	if err != nil {
		t.Fatalf(fmtMembersListErr, err)
	}
	if len(out.Members) != 1 {
		t.Fatalf("len(out.Members) = %d, want 1", len(out.Members))
	}
}

// TestMembersList_RoleAndSeatFields verifies that projectMembersList maps the
// full member_role and created_by sub-objects and IsUsingSeat 1:1 from the API
// response.
func TestMembersList_RoleAndSeatFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectMembers {
			testutil.RespondJSON(w, http.StatusOK, `[{
				"id":1,"username":"jdoe","name":"John Doe","state":"active",
				"access_level":40,"web_url":"https://gitlab.example.com/jdoe",
				"member_role":{"id":7,"name":"Security Lead","base_access_level":40,"read_vulnerability":true},
				"created_by":{"id":99,"username":"admin","name":"Admin User","state":"active"},
				"is_using_seat":true
			}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
	if err != nil {
		t.Fatalf(fmtMembersListErr, err)
	}
	if len(out.Members) != 1 {
		t.Fatalf("len(out.Members) = %d, want 1", len(out.Members))
	}
	if out.Members[0].MemberRole == nil {
		t.Fatal("out.Members[0].MemberRole = nil, want non-nil")
	}
	if out.Members[0].MemberRole.Name != "Security Lead" {
		t.Errorf("out.Members[0].MemberRole.Name = %q, want %q", out.Members[0].MemberRole.Name, "Security Lead")
	}
	if out.Members[0].MemberRole.ID != 7 {
		t.Errorf("out.Members[0].MemberRole.ID = %d, want 7", out.Members[0].MemberRole.ID)
	}
	if out.Members[0].MemberRole.BaseAccessLevel != 40 {
		t.Errorf("out.Members[0].MemberRole.BaseAccessLevel = %d, want 40", out.Members[0].MemberRole.BaseAccessLevel)
	}
	if rv := out.Members[0].MemberRole.ReadVulnerability; rv == nil || !*rv {
		t.Error("out.Members[0].MemberRole.ReadVulnerability = false, want true")
	}
	if out.Members[0].CreatedBy == nil {
		t.Fatal("out.Members[0].CreatedBy = nil, want non-nil")
	}
	if out.Members[0].CreatedBy.Username != "admin" {
		t.Errorf("out.Members[0].CreatedBy.Username = %q, want %q", out.Members[0].CreatedBy.Username, "admin")
	}
	if !out.Members[0].IsUsingSeat {
		t.Error("out.Members[0].IsUsingSeat = false, want true")
	}
}

// ---------------------------------------------------------------------------
// Get tests
// ---------------------------------------------------------------------------.

const (
	// pathProjectMember10 identifies the path project member 10 constant used by this package.
	pathProjectMember10 = "/api/v4/projects/42/members/10"
	// memberJSON identifies the member JSON constant used by this package.
	memberJSON = `{"id":10,"username":"alice","name":"Alice","state":"active","access_level":30,"web_url":"https://gitlab.example.com/alice"}`
)

// TestMemberGet_Success verifies MemberGet when success.
func TestMemberGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectMember10 {
			testutil.RespondJSON(w, http.StatusOK, memberJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, UserID: 10})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.Username != testUsername {
		t.Errorf(fmtOutUsernameWant, out.Username, testUsername)
	}
	if out.AccessLevel != 30 {
		t.Errorf("out.AccessLevel = %d, want 30", out.AccessLevel)
	}
}

// TestMemberGet_ReadsWhatTheSDKDoesNotModel verifies a project member
// carries, beside what client-go decoded, the fields lib/api/entities/member.rb
// sends and gl.ProjectMember does not: locked and public_email on every
// member, membership_state on an Enterprise one, and group_saml_identity,
// group_scim_identity and override when the caller may see them.
func TestMemberGet_ReadsWhatTheSDKDoesNotModel(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathProjectMember10 {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"alice","access_level":30,"locked":true,`+
			`"public_email":"alice@public.example","membership_state":"active","override":false,`+
			`"group_saml_identity":{"extern_uid":"u1","provider":"group_saml","saml_provider_id":3},`+
			`"group_scim_identity":{"extern_uid":"s1","group_id":9,"active":true}}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, UserID: 10})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if !out.Locked || out.PublicEmail != "alice@public.example" || out.MembershipState != "active" ||
		out.Override == nil || *out.Override ||
		out.GroupSAMLIdentity == nil || out.GroupSAMLIdentity.SAMLProviderID != 3 ||
		out.GroupSCIMIdentity == nil || out.GroupSCIMIdentity.GroupID != 9 {
		t.Errorf("Get() = %+v, want the captured fields", out)
	}
}

// TestProjectMembersList_ReadsWhatTheSDKDoesNotModel verifies the list pairs
// each member with the captured fields by position, and leaves the
// conditional ones nil on a member GitLab sent without them.
func TestProjectMembersList_ReadsWhatTheSDKDoesNotModel(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathProjectMembers {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"username":"jdoe","access_level":30,"locked":true},`+
			`{"id":2,"username":"asmith","access_level":40,"locked":false}]`)
	}))

	out, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
	if err != nil {
		t.Fatalf(fmtMembersListErr, err)
	}
	if len(out.Members) != 2 || !out.Members[0].Locked || out.Members[1].Locked {
		t.Errorf("List() members = %+v, want each paired with its captured fields", out.Members)
	}
}

// TestHandlers_PublishTheWholeMemberRole verifies that the custom role a
// project member holds is published whole (issue 1603): the permissions
// gl.MemberRole models, from the SDK's decode, and the customizable ones it
// has no field for, from the capture beside it. A denied permission stays
// false rather than vanishing, from either half, one the instance never sent
// stays absent, and on a list each member is paired with its own role, so a
// member without one is not handed its neighbor's.
func TestHandlers_PublishTheWholeMemberRole(t *testing.T) {
	const role = `"member_role":{"id":7,"name":"Auditor","base_access_level":30,` +
		`"read_code":true,"read_runners":false,"admin_runners":true,"read_admin_users":false}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case pathProjectMember10:
			testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"alice","access_level":30,`+role+`}`)
		case pathProjectMembers:
			testutil.RespondJSON(w, http.StatusOK, `[{"id":10,"username":"alice","access_level":30,`+role+`},`+
				`{"id":11,"username":"bob","access_level":30}]`)
		default:
			http.NotFound(w, r)
		}
	}))

	get, err := Get(t.Context(), client, GetInput{ProjectID: testProjectID, UserID: 10})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	list, err := List(t.Context(), client, ListInput{ProjectID: testProjectID})
	if err != nil {
		t.Fatalf(fmtMembersListErr, err)
	}
	if len(list.Members) != 2 {
		t.Fatalf("len(List().Members) = %d, want 2", len(list.Members))
	}
	if list.Members[1].MemberRole != nil {
		t.Errorf("List().Members[1].MemberRole = %+v, want none for a member GitLab sent without a role", list.Members[1].MemberRole)
	}

	for name, out := range map[string]Output{"get": get, "list": list.Members[0]} {
		t.Run(name, func(t *testing.T) {
			assertWholeMemberRole(t, out.MemberRole)
		})
	}
}

// assertWholeMemberRole checks the role [TestHandlers_PublishTheWholeMemberRole]
// sends: read_code and admin_runners granted, read_runners (which
// gl.MemberRole models) and read_admin_users (which only the capture reads)
// denied and published as false, and archive_subgroup, never sent, absent.
func assertWholeMemberRole(t *testing.T, r *MemberRoleOutput) {
	t.Helper()
	if r == nil {
		t.Fatal("MemberRole = nil, want the custom role")
	}
	if r.ReadCode == nil || !*r.ReadCode || r.AdminRunners == nil || !*r.AdminRunners ||
		r.ReadRunners == nil || *r.ReadRunners ||
		r.ReadAdminUsers == nil || *r.ReadAdminUsers || r.ArchiveSubgroup != nil {
		t.Errorf("MemberRole = %+v, want read_code and admin_runners granted, read_runners and read_admin_users denied, archive_subgroup unsent", r)
	}
	published, err := json.Marshal(r)
	if err != nil {
		t.Fatalf("encode member_role: %v", err)
	}
	if !strings.Contains(string(published), `"read_runners":false`) ||
		!strings.Contains(string(published), `"read_admin_users":false`) {
		t.Errorf("member_role publishes %s, want read_runners and read_admin_users as false", published)
	}
}

// TestMemberGet_MapsEveryValueGitLabSent_ToItsOwnField verifies that a member
// GitLab answered in full reaches the caller as one whole object, every value
// under the field it belongs to.
//
// Why it matters: ToOutput is twenty straight-line assignments split between
// what the SDK decoded and what the capture read beside it, and no branch
// separates them, so neither gate can see a pair that trades places. Every
// value in the fixture is distinct for that reason: name against state, the
// avatar URL against the web URL, the avatar path against the membership
// state, and the member's own email against the public one. The whole struct
// is compared rather than a field or two, so a value that lands nowhere is
// caught beside one that lands in the wrong place.
func TestMemberGet_MapsEveryValueGitLabSent_ToItsOwnField(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != pathProjectMember10 {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"member-username","name":"Member Name",`+
			`"state":"active","access_level":30,"web_url":"https://gitlab.example.com/member-web",`+
			`"avatar_url":"https://gitlab.example.com/avatar-url.png","avatar_path":"/uploads/avatar-path.png",`+
			`"email":"member-email@example.com","public_email":"member-public@example.com",`+
			`"membership_state":"awaiting","created_at":"2026-01-15T10:00:00Z","expires_at":"2026-06-30",`+
			`"created_by":{"id":99,"username":"creator-username","name":"Creator Name","state":"blocked",`+
			`"avatar_url":"https://gitlab.example.com/creator-avatar.png","web_url":"https://gitlab.example.com/creator-web"},`+
			`"group_saml_identity":{"extern_uid":"saml-uid","provider":"group_saml","saml_provider_id":3},`+
			`"group_scim_identity":{"extern_uid":"scim-uid","group_id":9,"active":true},"override":false,`+
			`"custom_attributes":[{"key":"attribute-key","value":"attribute-value"}],`+
			`"member_role":{"id":7,"name":"Role Name","description":"Role description","group_id":11,`+
			`"base_access_level":40,"read_vulnerability":true}}`)
	}))

	got, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, UserID: 10})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	want := Output{
		ID:          10,
		Username:    "member-username",
		Name:        "Member Name",
		State:       "active",
		AvatarURL:   "https://gitlab.example.com/avatar-url.png",
		AccessLevel: 30,
		WebURL:      "https://gitlab.example.com/member-web",
		CreatedAt:   "2026-01-15T10:00:00Z",
		CreatedBy: &CreatedByOutput{
			ID: 99, Username: "creator-username", Name: "Creator Name", State: "blocked",
			AvatarURL: "https://gitlab.example.com/creator-avatar.png",
			WebURL:    "https://gitlab.example.com/creator-web",
		},
		ExpiresAt:         "2026-06-30",
		Email:             "member-email@example.com",
		PublicEmail:       "member-public@example.com",
		GroupSAMLIdentity: &SAMLIdentityOutput{ExternUID: "saml-uid", Provider: "group_saml", SAMLProviderID: 3},
		GroupSCIMIdentity: &SCIMIdentityOutput{ExternUID: "scim-uid", GroupID: 9, Active: true},
		Override:          new(false),
		MembershipState:   "awaiting",
		// The fixture sends one permission; every other one gl.MemberRole
		// models reads as denied, which GitLab never leaves out of a role.
		MemberRole: &MemberRoleOutput{
			ID: 7, Name: "Role Name", Description: "Role description",
			GroupID: 11, BaseAccessLevel: 40,
			AdminCICDVariables: new(false), AdminComplianceFramework: new(false),
			AdminGroupMembers: new(false), AdminMergeRequests: new(false),
			AdminPushRules: new(false), AdminTerraformState: new(false),
			AdminVulnerability: new(false), AdminWebHook: new(false),
			ArchiveProject: new(false), ManageDeployTokens: new(false),
			ManageGroupAccessTokens: new(false), ManageMergeRequestSettings: new(false),
			ManageProjectAccessTokens: new(false), ManageSecurityPolicyLink: new(false),
			ReadCode: new(false), ReadRunners: new(false), ReadDependency: new(false),
			ReadVulnerability: new(true), RemoveGroup: new(false), RemoveProject: new(false),
		},
		AvatarPath:       "/uploads/avatar-path.png",
		CustomAttributes: []toolutil.CustomAttributeOutput{{Key: "attribute-key", Value: "attribute-value"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Get() =\n%+v\nwant\n%+v", got, want)
	}
}

// TestMemberGet_EachFlagGitLabSet_LandsOnItsOwnField verifies that each of the
// three booleans a membership carries reaches the field it names, by sending
// one at a time and comparing the whole member against one carrying only that
// flag.
//
// Why it matters: locked is read from the captured response and is_using_seat
// from the SDK's own decode, so the pair can trade sources with no branch to
// flip and no fixture where both being true would show it. Driving one flag at
// a time is also what GitLab really answers, and is the only arrangement in
// which all three are told apart.
func TestMemberGet_EachFlagGitLabSet_LandsOnItsOwnField(t *testing.T) {
	tests := []struct {
		name string
		sent string
		want Output
	}{
		{
			name: "locked",
			sent: `,"locked":true`,
			want: Output{ID: 10, Username: testUsername, AccessLevel: 30, Locked: true},
		},
		{
			name: "is_using_seat",
			sent: `,"is_using_seat":true`,
			want: Output{ID: 10, Username: testUsername, AccessLevel: 30, IsUsingSeat: true},
		},
		{
			name: "override",
			sent: `,"override":true`,
			want: Output{ID: 10, Username: testUsername, AccessLevel: 30, Override: new(true)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != pathProjectMember10 {
					http.NotFound(w, r)
					return
				}
				testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"`+testUsername+`","access_level":30`+tt.sent+`}`)
			}))

			got, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, UserID: 10})
			if err != nil {
				t.Fatalf("Get() unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Get() =\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
}

// TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported verifies the one
// failure the captured response adds to every handler that presents a
// member: GitLab's answer decodes for the SDK and not for the fields read
// beside it, and the handler reports it rather than swallowing it, on a
// member alone and on a list of them.
//
// The shared assertion judges the decode failure and never the label in front
// of it, so the five operation names on this path were held by nothing and any
// two could have traded places: the direct get would report itself as the
// inherited one, which is the distinction a reader of the failure needs most.
// The second half holds each label to the handler that raised it.
func TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := `{"id":10,"username":"alice","access_level":30,"locked":"not-a-bool"}`
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/members/all") {
			body = "[" + body + "]"
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	cases := []struct {
		name      string
		operation string
		call      func() error
	}{
		{name: "list", operation: "projectMembersList", call: func() error {
			_, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
			return err
		}},
		{name: "get", operation: "memberGet", call: func() error {
			_, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, UserID: 10})
			return err
		}},
		{name: "get inherited", operation: "memberGetInherited", call: func() error {
			_, err := GetInherited(context.Background(), client, GetInput{ProjectID: testProjectID, UserID: 10})
			return err
		}},
		{name: "add", operation: "memberAdd", call: func() error {
			_, err := Add(context.Background(), client, AddInput{ProjectID: testProjectID, UserID: 10, AccessLevel: 30})
			return err
		}},
		{name: "edit", operation: "memberEdit", call: func() error {
			_, err := Edit(context.Background(), client, EditInput{ProjectID: testProjectID, UserID: 10, AccessLevel: 30})
			return err
		}},
	}

	// Each call's error is kept as the shared assertion drives it, so the label
	// can be read back without calling the handler a second time.
	reported := make([]error, len(cases))
	driven := make([]testutil.CapturedCase, len(cases))
	for i, c := range cases {
		driven[i] = testutil.CapturedCase{Name: c.name, Call: func() error {
			reported[i] = c.call()
			return reported[i]
		}}
	}
	testutil.AssertCapturedDecodeFailures(t, driven)

	for i, c := range cases {
		t.Run(c.name+" names its own operation", func(t *testing.T) {
			if reported[i] == nil {
				t.Fatalf("%s reported no error", c.name)
			}
			if want := c.operation + ": "; !strings.HasPrefix(reported[i].Error(), want) {
				t.Errorf("error %q is not labeled %q", reported[i].Error(), c.operation)
			}
		})
	}
}

// TestMemberGet_MissingProjectID verifies MemberGet when missing project ID.
func TestMemberGet_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Get(context.Background(), client, GetInput{UserID: 10})
	if err == nil {
		t.Fatal("Get() expected error for missing project_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// GetInherited tests
// ---------------------------------------------------------------------------.

// TestMemberGetInherited_Success verifies MemberGetInherited when success.
func TestMemberGetInherited_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/members/all/10" {
			testutil.RespondJSON(w, http.StatusOK, memberJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetInherited(context.Background(), client, GetInput{ProjectID: testProjectID, UserID: 10})
	if err != nil {
		t.Fatalf("GetInherited() unexpected error: %v", err)
	}
	if out.Username != testUsername {
		t.Errorf(fmtOutUsernameWant, out.Username, testUsername)
	}
}

// TestMemberGetInherited_MissingProjectID verifies MemberGetInherited when missing project ID.
func TestMemberGetInherited_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetInherited(context.Background(), client, GetInput{UserID: 10})
	if err == nil {
		t.Fatal("GetInherited() expected error for missing project_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// Add tests
// ---------------------------------------------------------------------------.

// TestMemberAdd_Success verifies MemberAdd when success.
func TestMemberAdd_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/members" {
			testutil.RespondJSON(w, http.StatusCreated, memberJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Add(context.Background(), client, AddInput{ProjectID: testProjectID, UserID: 10, AccessLevel: 30})
	if err != nil {
		t.Fatalf("Add() unexpected error: %v", err)
	}
	if out.Username != testUsername {
		t.Errorf(fmtOutUsernameWant, out.Username, testUsername)
	}
}

// TestMemberAdd_MissingProjectID verifies MemberAdd when missing project ID.
func TestMemberAdd_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Add(context.Background(), client, AddInput{UserID: 10, AccessLevel: 30})
	if err == nil {
		t.Fatal("Add() expected error for missing project_id, got nil")
	}
}

// TestMemberAdd_MissingUserAndUsername verifies MemberAdd when missing user and username.
func TestMemberAdd_MissingUserAndUsername(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Add(context.Background(), client, AddInput{ProjectID: testProjectID, AccessLevel: 30})
	if err == nil {
		t.Fatal("Add() expected error for missing user_id/username, got nil")
	}
}

// TestMemberAdd_MissingAccessLevel verifies MemberAdd when missing access level.
func TestMemberAdd_MissingAccessLevel(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Add(context.Background(), client, AddInput{ProjectID: testProjectID, UserID: 10})
	if err == nil {
		t.Fatal("Add() expected error for missing access_level, got nil")
	}
}

// ---------------------------------------------------------------------------
// Edit tests
// ---------------------------------------------------------------------------.

// TestMemberEdit_Success verifies MemberEdit when success.
func TestMemberEdit_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathProjectMember10 {
			testutil.RespondJSON(w, http.StatusOK, memberJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Edit(context.Background(), client, EditInput{ProjectID: testProjectID, UserID: 10, AccessLevel: 30})
	if err != nil {
		t.Fatalf("Edit() unexpected error: %v", err)
	}
	if out.Username != testUsername {
		t.Errorf(fmtOutUsernameWant, out.Username, testUsername)
	}
}

// TestMemberEdit_MissingProjectID verifies MemberEdit when missing project ID.
func TestMemberEdit_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Edit(context.Background(), client, EditInput{UserID: 10, AccessLevel: 30})
	if err == nil {
		t.Fatal("Edit() expected error for missing project_id, got nil")
	}
}

// TestMemberEdit_MissingAccessLevel verifies MemberEdit when missing access level.
func TestMemberEdit_MissingAccessLevel(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Edit(context.Background(), client, EditInput{ProjectID: testProjectID, UserID: 10})
	if err == nil {
		t.Fatal("Edit() expected error for missing access_level, got nil")
	}
}

// ---------------------------------------------------------------------------
// Delete tests
// ---------------------------------------------------------------------------.

// TestMemberDelete_Success verifies MemberDelete when success.
func TestMemberDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathProjectMember10 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{ProjectID: testProjectID, UserID: 10})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
}

// TestMemberDelete_MissingProjectID verifies MemberDelete when missing project ID.
func TestMemberDelete_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	err := Delete(context.Background(), client, DeleteInput{UserID: 10})
	if err == nil {
		t.Fatal("Delete() expected error for missing project_id, got nil")
	}
}

// TestMemberDeleteServer_Error verifies MemberDeleteServer when error.
func TestMemberDeleteServer_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	err := Delete(context.Background(), client, DeleteInput{ProjectID: testProjectID, UserID: 10})
	if err == nil {
		t.Fatal("Delete() expected error on server failure, got nil")
	}
}

// ---------------------------------------------------------------------------
// UserID validation tests
// ---------------------------------------------------------------------------.

// TestMemberGet_MissingUserID verifies MemberGet when missing user ID.
func TestMemberGet_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, UserID: 0})
	if err == nil {
		t.Fatal("Get() expected error for missing user_id, got nil")
	}
	if !strings.Contains(err.Error(), testFieldUserID) {
		t.Errorf(fmtErrShouldContain, err.Error(), testFieldUserID)
	}
}

// TestMemberGetInherited_MissingUserID verifies MemberGetInherited when missing user ID.
func TestMemberGetInherited_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetInherited(context.Background(), client, GetInput{ProjectID: testProjectID, UserID: 0})
	if err == nil {
		t.Fatal("GetInherited() expected error for missing user_id, got nil")
	}
	if !strings.Contains(err.Error(), testFieldUserID) {
		t.Errorf(fmtErrShouldContain, err.Error(), testFieldUserID)
	}
}

// TestMemberAdd_MissingUserID verifies MemberAdd when missing user ID.
func TestMemberAdd_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Add(context.Background(), client, AddInput{ProjectID: testProjectID, UserID: 0, AccessLevel: 30})
	if err == nil {
		t.Fatal("Add() expected error for missing user_id, got nil")
	}
	if !strings.Contains(err.Error(), testFieldUserID) {
		t.Errorf(fmtErrShouldContain, err.Error(), testFieldUserID)
	}
}

// TestMemberEdit_MissingUserID verifies MemberEdit when missing user ID.
func TestMemberEdit_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Edit(context.Background(), client, EditInput{ProjectID: testProjectID, UserID: 0, AccessLevel: 30})
	if err == nil {
		t.Fatal("Edit() expected error for missing user_id, got nil")
	}
	if !strings.Contains(err.Error(), testFieldUserID) {
		t.Errorf(fmtErrShouldContain, err.Error(), testFieldUserID)
	}
}

// TestMemberDelete_MissingUserID verifies MemberDelete when missing user ID.
func TestMemberDelete_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	err := Delete(context.Background(), client, DeleteInput{ProjectID: testProjectID, UserID: 0})
	if err == nil {
		t.Fatal("Delete() expected error for missing user_id, got nil")
	}
	if !strings.Contains(err.Error(), testFieldUserID) {
		t.Errorf(fmtErrShouldContain, err.Error(), testFieldUserID)
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// ---------------------------------------------------------------------------
// List — missing project_id validation
// ---------------------------------------------------------------------------.

// TestList_MissingProjectID verifies List when missing project ID.
func TestList_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal("expected error for missing project_id, got nil")
	}
	if !strings.Contains(err.Error(), "project_id is required") {
		t.Errorf("error = %q, want substring %q", err.Error(), "project_id is required")
	}
}

// ---------------------------------------------------------------------------
// AccessLevelDescription — edge cases
// ---------------------------------------------------------------------------.

// TestAccessLevelDescription_NoPermissions verifies AccessLevelDescription when no permissions.
func TestAccessLevelDescription_NoPermissions(t *testing.T) {
	got := AccessLevelDescription(gl.NoPermissions)
	if got != "No access" {
		t.Errorf("AccessLevelDescription(0) = %q, want %q", got, "No access")
	}
}

// TestAccessLevelDescription_MinimalAccess verifies AccessLevelDescription when minimal access.
func TestAccessLevelDescription_MinimalAccess(t *testing.T) {
	got := AccessLevelDescription(gl.MinimalAccessPermissions)
	if got != "Minimal access" {
		t.Errorf("AccessLevelDescription(5) = %q, want %q", got, "Minimal access")
	}
}

// TestAccessLevelDescription_Unknown verifies that a level the shared table
// does not name is rendered with its number rather than as "Unknown", so the
// reader still sees what GitLab sent.
func TestAccessLevelDescription_Unknown(t *testing.T) {
	got := AccessLevelDescription(gl.AccessLevelValue(999))
	if got != "Level 999" {
		t.Errorf("AccessLevelDescription(999) = %q, want %q", got, "Level 999")
	}
}

// ---------------------------------------------------------------------------
// Get — API error
// ---------------------------------------------------------------------------.

// TestMemberGet_APIError verifies MemberGet when API error.
func TestMemberGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	_, err := Get(context.Background(), client, GetInput{ProjectID: "42", UserID: 999})
	if err == nil {
		t.Fatal("expected API error for 404, got nil")
	}
}

// ---------------------------------------------------------------------------
// GetInherited — API error
// ---------------------------------------------------------------------------.

// TestMemberGetInherited_APIError verifies MemberGetInherited when API error.
func TestMemberGetInherited_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := GetInherited(context.Background(), client, GetInput{ProjectID: "42", UserID: 999})
	if err == nil {
		t.Fatal("expected API error for API error, got nil")
	}
}

// ---------------------------------------------------------------------------
// Add — username path, ExpiresAt, MemberRoleID, API error
// ---------------------------------------------------------------------------.

// TestMemberAdd_WithUsername verifies MemberAdd when with username.
func TestMemberAdd_WithUsername(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/members" {
			testutil.RespondJSON(w, http.StatusCreated,
				`{"id":20,"username":"bob","name":"Bob","state":"active","access_level":30,"web_url":"https://gitlab.example.com/bob"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Add(context.Background(), client, AddInput{
		ProjectID:   "42",
		Username:    "bob",
		AccessLevel: 30,
	})
	if err != nil {
		t.Fatalf("Add() unexpected error: %v", err)
	}
	if out.Username != "bob" {
		t.Errorf("out.Username = %q, want %q", out.Username, "bob")
	}
}

// TestMemberAdd_WithExpiresAt verifies MemberAdd when with expires at.
func TestMemberAdd_WithExpiresAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/members" {
			testutil.RespondJSON(w, http.StatusCreated,
				`{"id":10,"username":"alice","name":"Alice","state":"active","access_level":30,"web_url":"https://gitlab.example.com/alice","expires_at":"2026-06-30"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Add(context.Background(), client, AddInput{
		ProjectID:   "42",
		UserID:      10,
		AccessLevel: 30,
		ExpiresAt:   "2026-06-30",
	})
	if err != nil {
		t.Fatalf("Add() unexpected error: %v", err)
	}
	if out.ExpiresAt == "" {
		t.Error("out.ExpiresAt is empty, want non-empty")
	}
}

// TestMemberAdd_WithMemberRoleID verifies MemberAdd when with member role ID.
func TestMemberAdd_WithMemberRoleID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/42/members" {
			testutil.RespondJSON(w, http.StatusCreated,
				`{"id":10,"username":"alice","name":"Alice","state":"active","access_level":30,"web_url":"https://gitlab.example.com/alice","member_role":{"name":"Custom Role"}}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Add(context.Background(), client, AddInput{
		ProjectID:    "42",
		UserID:       10,
		AccessLevel:  30,
		MemberRoleID: 5,
	})
	if err != nil {
		t.Fatalf("Add() unexpected error: %v", err)
	}
	if out.MemberRole == nil || out.MemberRole.Name != "Custom Role" {
		t.Errorf("out.MemberRole = %+v, want Name %q", out.MemberRole, "Custom Role")
	}
}

// TestMemberAdd_APIError verifies MemberAdd when API error.
func TestMemberAdd_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Add(context.Background(), client, AddInput{ProjectID: "42", UserID: 10, AccessLevel: 30})
	if err == nil {
		t.Fatal("expected API error for API error, got nil")
	}
}

// ---------------------------------------------------------------------------
// Edit — ExpiresAt, MemberRoleID, API error
// ---------------------------------------------------------------------------.

// TestMemberEdit_WithExpiresAt verifies MemberEdit when with expires at.
func TestMemberEdit_WithExpiresAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/42/members/10" {
			testutil.RespondJSON(w, http.StatusOK,
				`{"id":10,"username":"alice","name":"Alice","state":"active","access_level":40,"web_url":"https://gitlab.example.com/alice","expires_at":"2026-12-31"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Edit(context.Background(), client, EditInput{
		ProjectID:   "42",
		UserID:      10,
		AccessLevel: 40,
		ExpiresAt:   new("2026-12-31"),
	})
	if err != nil {
		t.Fatalf("Edit() unexpected error: %v", err)
	}
	if out.ExpiresAt == "" {
		t.Error("out.ExpiresAt is empty, want non-empty")
	}
}

// TestMemberEdit_WithMemberRoleID verifies MemberEdit when with member role ID.
func TestMemberEdit_WithMemberRoleID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/42/members/10" {
			testutil.RespondJSON(w, http.StatusOK,
				`{"id":10,"username":"alice","name":"Alice","state":"active","access_level":40,"web_url":"https://gitlab.example.com/alice","member_role":{"name":"Lead Dev"}}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Edit(context.Background(), client, EditInput{
		ProjectID:    "42",
		UserID:       10,
		AccessLevel:  40,
		MemberRoleID: new(int64(7)),
	})
	if err != nil {
		t.Fatalf("Edit() unexpected error: %v", err)
	}
	if out.MemberRole == nil || out.MemberRole.Name != "Lead Dev" {
		t.Errorf("out.MemberRole = %+v, want Name %q", out.MemberRole, "Lead Dev")
	}
}

// TestMemberEdit_APIError verifies MemberEdit when API error.
func TestMemberEdit_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Edit(context.Background(), client, EditInput{ProjectID: "42", UserID: 10, AccessLevel: 30})
	if err == nil {
		t.Fatal("expected API error for API error, got nil")
	}
}

// ---------------------------------------------------------------------------
// ToOutput — CreatedAt, ExpiresAt paths
// ---------------------------------------------------------------------------.

// TestToOutput_WithCreatedAt verifies ToOutput when with created at.
func TestToOutput_WithCreatedAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/members/10" {
			testutil.RespondJSON(w, http.StatusOK,
				`{"id":10,"username":"alice","name":"Alice","state":"active","access_level":30,"web_url":"https://gitlab.example.com/alice","created_at":"2026-01-15T10:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", UserID: 10})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.CreatedAt == "" {
		t.Error("out.CreatedAt is empty, want non-empty")
	}
	if !strings.Contains(out.CreatedAt, "2026-01-15") {
		t.Errorf("out.CreatedAt = %q, want to contain %q", out.CreatedAt, "2026-01-15")
	}
}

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
			_, err := Add(ctx, client, AddInput{ProjectID: "42", UserID: 7, AccessLevel: 30, ExpiresAt: "not-a-date"})
			return err
		},
		"edit": func() error {
			_, err := Edit(ctx, client, EditInput{ProjectID: "42", UserID: 7, AccessLevel: 30, ExpiresAt: new("not-a-date")})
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

// TestToOutput_WithExpiresAt verifies ToOutput when with expires at.
func TestToOutput_WithExpiresAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/members/10" {
			testutil.RespondJSON(w, http.StatusOK,
				`{"id":10,"username":"alice","name":"Alice","state":"active","access_level":30,"web_url":"https://gitlab.example.com/alice","expires_at":"2026-06-30"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{ProjectID: "42", UserID: 10})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.ExpiresAt == "" {
		t.Error("out.ExpiresAt is empty, want non-empty")
	}
	if !strings.Contains(out.ExpiresAt, "2026-06-30") {
		t.Errorf("out.ExpiresAt = %q, want to contain %q", out.ExpiresAt, "2026-06-30")
	}
}

// ---------------------------------------------------------------------------
// FormatMarkdown — all optional fields populated
// ---------------------------------------------------------------------------.

// memberCardHints is the guidance section every project-member card ends
// with.
const memberCardHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'project.member_edit' to change this member's access level\n" +
	"- Use action 'project.member_delete' to remove this member from the project\n"

// memberListHints is the guidance section a page of project members ends with
// when no row carried a profile link.
const memberListHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'project.member_get' to see one member's details\n" +
	"- Use action 'project.member_add' to add a member to this project\n"

// memberListHeader is the header and delimiter of the members table.
const memberListHeader = "| Username | Name | Access Level | State | Membership | Expires |\n" +
	"| --- | --- | --- | --- | --- | --- |\n"

// TestFormatMarkdown_AllOptionalFields verifies the whole card a member
// GitLab answered in full renders: every field as one list item, the creator
// as a nested sub-list, the lock marked with the warning sign, and the
// guidance last.
func TestFormatMarkdown_AllOptionalFields(t *testing.T) {
	out := Output{
		ID:              10,
		Username:        "alice",
		Name:            "Alice Smith",
		State:           "active",
		MembershipState: "awaiting",
		Locked:          true,
		AccessLevel:     40,
		WebURL:          "https://gitlab.example.com/alice",
		Email:           "alice@example.com",
		MemberRole:      &MemberRoleOutput{ID: 3, Name: "Security Lead"},
		CreatedBy:       &CreatedByOutput{ID: 99, Username: "admin", Name: "Admin User"},
		ExpiresAt:       "2026-06-30",
		CreatedAt:       "2026-01-15T10:00:00Z",
	}
	want := "## Member: alice\n\n" +
		"- **ID**: 10\n" +
		"- **Name**: Alice Smith\n" +
		"- **Username**: alice\n" +
		"- **State**: active\n" +
		"- **Membership State**: awaiting\n" +
		"- " + toolutil.EmojiWarning + " **Locked**\n" +
		"- **Access Level**: Maintainer (40)\n" +
		"- **URL**: <https://gitlab.example.com/alice>\n" +
		"- **Email**: alice\\@example.com\n" +
		"- **Member Role**: Security Lead (3)\n" +
		"- **Created By**:\n" +
		"  - **Name**: Admin User\n" +
		"  - **Username**: @admin\n" +
		"- **Expires At**: 30 Jun 2026\n" +
		"- **Created**: 15 Jan 2026 10:00 UTC\n" +
		memberCardHints
	if got := FormatMarkdown(out); got != want {
		t.Errorf("FormatMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatMarkdown_NoOptionalFields verifies that a member GitLab sent no
// optional field for renders no label with nothing after it.
func TestFormatMarkdown_NoOptionalFields(t *testing.T) {
	out := Output{
		ID:          10,
		Username:    "alice",
		Name:        "Alice",
		State:       "active",
		AccessLevel: 30,
		WebURL:      "https://gitlab.example.com/alice",
	}
	want := "## Member: alice\n\n" +
		"- **ID**: 10\n" +
		"- **Name**: Alice\n" +
		"- **Username**: alice\n" +
		"- **State**: active\n" +
		"- **Access Level**: Developer (30)\n" +
		"- **URL**: <https://gitlab.example.com/alice>\n" +
		memberCardHints
	if got := FormatMarkdown(out); got != want {
		t.Errorf("FormatMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdownString — direct empty call
// ---------------------------------------------------------------------------.

// TestFormatListMarkdownString_Empty verifies FormatListMarkdownString when empty.
func TestFormatListMarkdownString_Empty(t *testing.T) {
	got := FormatListMarkdownString(ListOutput{Members: []Output{}})
	if got != "No members found.\n" {
		t.Errorf("FormatListMarkdownString(empty) = %q, want %q", got, "No members found.\n")
	}
}

// TestFormatListMarkdownString_WithMembers verifies the whole table a page of
// members renders, access levels named as well as numbered.
func TestFormatListMarkdownString_WithMembers(t *testing.T) {
	lo := ListOutput{
		Members: []Output{
			{Username: "alice", Name: "Alice", AccessLevel: 30, State: "active"},
			{Username: "bob", Name: "Bob", AccessLevel: 40, State: "active"},
		},
	}
	want := "## Project Members (2)\n\n" + memberListHeader +
		"| @alice | Alice | Developer (30) | active |  |  |\n" +
		"| @bob | Bob | Maintainer (40) | active |  |  |\n" +
		memberListHints
	if got := FormatListMarkdownString(lo); got != want {
		t.Errorf("FormatListMarkdownString =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatListMarkdownString_ClickableUsernameLinks verifies that a page
// whose members carry a profile URL links each handle and leads its guidance
// with the instruction to keep those links.
//
// The account state and the membership state are deliberately different words.
// Every other list test leaves the membership state empty, so this is the only
// row that renders both columns with content in them, and the two would be
// told apart by emptiness alone rather than by what each says.
func TestFormatListMarkdownString_ClickableUsernameLinks(t *testing.T) {
	lo := ListOutput{
		Members: []Output{
			{
				Username: "alice", Name: "Alice", AccessLevel: 30,
				State: "active", WebURL: "https://gitlab.example.com/alice",
				MembershipState: "awaiting", ExpiresAt: "2026-06-30",
			},
		},
	}
	want := "## Project Members (1)\n\n" + memberListHeader +
		"| [@alice](https://gitlab.example.com/alice) | Alice | Developer (30) | active | awaiting | 30 Jun 2026 |\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'project.member_get' to see one member's details\n" +
		"- Use action 'project.member_add' to add a member to this project\n"
	if got := FormatListMarkdownString(lo); got != want {
		t.Errorf("FormatListMarkdownString =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatListMarkdownString_NoLinkWithoutWebURL verifies that a page whose
// members carry no profile URL names each handle in plain text and drops the
// instruction to preserve links, which would be about links the page has not
// got.
func TestFormatListMarkdownString_NoLinkWithoutWebURL(t *testing.T) {
	lo := ListOutput{
		Members: []Output{
			{Username: "bob", Name: "Bob", AccessLevel: 40, State: "active"},
		},
	}
	want := "## Project Members (1)\n\n" + memberListHeader +
		"| @bob | Bob | Maintainer (40) | active |  |  |\n" +
		memberListHints
	if got := FormatListMarkdownString(lo); got != want {
		t.Errorf("FormatListMarkdownString =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatMarkdown_ClickableURL verifies that the card renders the member's
// address as a link to itself.
func TestFormatMarkdown_ClickableURL(t *testing.T) {
	want := "## Member: alice\n\n" +
		"- **ID**: 10\n" +
		"- **Name**: Alice\n" +
		"- **Username**: alice\n" +
		"- **State**: active\n" +
		"- **Access Level**: Maintainer (40)\n" +
		"- **URL**: <https://gitlab.example.com/alice>\n" +
		memberCardHints
	got := FormatMarkdown(Output{
		ID: 10, Username: "alice", Name: "Alice", State: "active",
		AccessLevel: 40,
		WebURL:      "https://gitlab.example.com/alice",
	})
	if got != want {
		t.Errorf("FormatMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatMarkdown_NoURLWhenEmpty verifies that a member with no address
// renders no URL row at all rather than a label with nothing after it.
func TestFormatMarkdown_NoURLWhenEmpty(t *testing.T) {
	want := "## Member: alice\n\n" +
		"- **ID**: 10\n" +
		"- **Name**: Alice\n" +
		"- **Username**: alice\n" +
		"- **State**: active\n" +
		"- **Access Level**: Developer (30)\n" +
		memberCardHints
	got := FormatMarkdown(Output{
		ID: 10, Username: "alice", Name: "Alice", State: "active",
		AccessLevel: 30,
	})
	if got != want {
		t.Errorf("FormatMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdown — returns *mcp.CallToolResult
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_ReturnsCallToolResult verifies FormatListMarkdown returns call tool result.
func TestFormatListMarkdown_ReturnsCallToolResult(t *testing.T) {
	lo := ListOutput{
		Members: []Output{
			{Username: "alice", Name: "Alice", AccessLevel: 30, State: "active"},
		},
	}
	result := FormatListMarkdown(lo)
	if result == nil {
		t.Fatal("FormatListMarkdown returned nil")
	}
	if len(result.Content) == 0 {
		t.Fatal("FormatListMarkdown returned empty content")
	}
}

// TestFormatListMarkdown_EmptyReturnsCallToolResult verifies FormatListMarkdown returns call tool result for empty.
func TestFormatListMarkdown_EmptyReturnsCallToolResult(t *testing.T) {
	result := FormatListMarkdown(ListOutput{Members: []Output{}})
	if result == nil {
		t.Fatal("FormatListMarkdown returned nil for empty list")
	}
}

// TestAdd_ConflictError verifies Add returns a hint when user is already a member (409).
func TestAdd_ConflictError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusConflict, `{"message":"Member already exists"}`)
	}))
	_, err := Add(context.Background(), client, AddInput{ProjectID: "42", UserID: 10, AccessLevel: 30})
	if err == nil {
		t.Fatal("expected error for 409 conflict, got nil")
	}
	if !strings.Contains(err.Error(), "already a member") {
		t.Errorf("expected hint about existing member, got: %v", err)
	}
}

// TestAdd_NotFoundError verifies Add returns a hint when user does not exist (404).
func TestAdd_NotFoundError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"error":"404 User Not Found"}`)
	}))
	_, err := Add(context.Background(), client, AddInput{ProjectID: "42", UserID: 999, AccessLevel: 30})
	if err == nil {
		t.Fatal("expected error for 404 not found, got nil")
	}
}

// TestMemberEdit_GenericAPIError verifies that Edit returns a generic
// wrapped error (without the access-level hint) when the GitLab API
// responds with a non-403 error status. This targets the
// WrapErrWithMessage branch that handles failures other than Forbidden.
func TestMemberEdit_GenericAPIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/42/members/7" {
			testutil.RespondJSON(w, http.StatusUnprocessableEntity, `{"message":"422 Unprocessable Entity"}`)
			return
		}
		http.NotFound(w, r)
	}))
	_, err := Edit(context.Background(), client, EditInput{
		ProjectID:   "42",
		UserID:      7,
		AccessLevel: 30,
	})
	if err == nil {
		t.Fatal("expected error for 422 response, got nil")
	}
	if strings.Contains(err.Error(), "higher access level") {
		t.Errorf("error must not contain 403 hint for non-403 status; got %q", err.Error())
	}
}

// ---------------------------------------------------------------------------
// The request the write handlers build
// ---------------------------------------------------------------------------.

// memberBodyRecorder answers method plus path with response and records the
// JSON body GitLab was sent into recorded, so a test can assert on the request
// the handler built. Every other write test here asserts the fixture the mock
// answers with, and the mock answers it whatever the handler sent.
func memberBodyRecorder(t *testing.T, method, path, response string, status int, recorded *map[string]any) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decoding the %s %s body: %v", method, path, err)
		}
		*recorded = body
		testutil.RespondJSON(w, status, response)
	})
}

// assertMemberRequestBody checks that body carries each key of present with
// that value, and none of the keys named in absent.
func assertMemberRequestBody(t *testing.T, body, present map[string]any, absent []string) {
	t.Helper()
	for key, want := range present {
		got, ok := body[key]
		if !ok {
			t.Errorf("request body has no %q; body = %v", key, body)
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("request body %q = %#v, want %#v", key, got, want)
		}
	}
	for _, key := range absent {
		if got, ok := body[key]; ok {
			t.Errorf("request body carries %q = %#v, want it left out", key, got)
		}
	}
}

// TestMemberAdd_SendsTheIdentityAndOptionsItWasGiven holds the POST body Add
// builds: the identity the caller named and not the other one, and expires_at
// and member_role_id carried only where they were set.
//
// Why it matters: each of those four is guarded by its own "is it set" check,
// and inverting any one of them changes only the request. A caller who named a
// username would have GitLab told the empty string, a caller who named a user
// id would have it dropped, and a custom member role would silently not be
// attached — while the mock still answers the same member and every
// response-shaped assertion in this file still passes.
func TestMemberAdd_SendsTheIdentityAndOptionsItWasGiven(t *testing.T) {
	tests := []struct {
		name    string
		input   AddInput
		present map[string]any
		absent  []string
	}{
		{
			name:  "user_id names the member",
			input: AddInput{ProjectID: testProjectID, UserID: 10, AccessLevel: 30},
			// expires_at has no omitempty on the SDK option, so GitLab is
			// always told about it; unset it must be null and never "".
			present: map[string]any{testFieldUserID: float64(10), paramAccessLevel: float64(30), fieldExpiresAt: nil},
			absent:  []string{fieldUsername, fieldMemberRoleID},
		},
		{
			name:    "username names the member",
			input:   AddInput{ProjectID: testProjectID, Username: "bob", AccessLevel: 30},
			present: map[string]any{fieldUsername: "bob"},
			absent:  []string{testFieldUserID, fieldMemberRoleID},
		},
		{
			name:    "expires_at is carried when set",
			input:   AddInput{ProjectID: testProjectID, UserID: 10, AccessLevel: 30, ExpiresAt: "2026-06-30"},
			present: map[string]any{fieldExpiresAt: "2026-06-30"},
		},
		{
			name:    "member_role_id is carried when set",
			input:   AddInput{ProjectID: testProjectID, UserID: 10, AccessLevel: 30, MemberRoleID: 5},
			present: map[string]any{fieldMemberRoleID: float64(5)},
			absent:  []string{"invite_source"},
		},
		{
			name:    "invite_source is carried when set",
			input:   AddInput{ProjectID: testProjectID, UserID: 10, AccessLevel: 30, InviteSource: "onboarding"},
			present: map[string]any{testFieldUserID: float64(10), "invite_source": "onboarding"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body map[string]any
			client := testutil.NewTestClient(t, memberBodyRecorder(t, http.MethodPost, pathAddMember, memberJSON, http.StatusCreated, &body))
			if _, err := Add(context.Background(), client, tt.input); err != nil {
				t.Fatalf("Add() unexpected error: %v", err)
			}
			assertMemberRequestBody(t, body, tt.present, tt.absent)
		})
	}
}

// TestDelete_OptionsOfTheRemoval_ReachTheQueryOnlyWhenAskedFor verifies that
// the two options of a removal, which client-go models on the group route
// alone, are sent when the caller sets them and never otherwise: a plain
// removal takes the member's pending invitations with it and leaves their
// issues assigned, as GitLab does by default.
func TestDelete_OptionsOfTheRemoval_ReachTheQueryOnlyWhenAskedFor(t *testing.T) {
	const skip, unassign = "skip_subresources", "unassign_issuables"
	tests := []struct {
		name  string
		input DeleteInput
		// want holds the options sent; one absent from it must not be.
		want map[string]string
	}{
		{name: "neither", input: DeleteInput{ProjectID: testProjectID, UserID: 10}},
		{name: "keep the invitations", input: DeleteInput{ProjectID: testProjectID, UserID: 10, SkipSubresources: true}, want: map[string]string{skip: "true"}},
		{name: "unassign", input: DeleteInput{ProjectID: testProjectID, UserID: 10, UnassignIssuables: true}, want: map[string]string{unassign: "true"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, sent := testutil.RecordQueries(t, ``)
			if err := Delete(t.Context(), client, tt.input); err != nil {
				t.Fatalf("Delete() unexpected error: %v", err)
			}
			if got := sent.Path(); got != pathProjectMember10 {
				t.Errorf("path = %q, want %q", got, pathProjectMember10)
			}
			for _, option := range []string{skip, unassign} {
				want, wantSent := tt.want[option]
				if got, isSent := sent.Param(option); got != want || isSent != wantSent {
					t.Errorf("%s = %q (sent %t), want %q (sent %t)", option, got, isSent, want, wantSent)
				}
			}
		})
	}
}

// TestList_State_IsSentWhenGiven verifies that the membership state filter,
// which client-go's options do not carry, reaches the query of the listing
// with the inherited members, and that a listing of every state sends none.
func TestList_State_IsSentWhenGiven(t *testing.T) {
	for _, state := range []string{"awaiting", ""} {
		t.Run("state "+state, func(t *testing.T) {
			client, sent := testutil.RecordQueries(t, `[]`)
			if _, err := List(t.Context(), client, ListInput{ProjectID: testProjectID, State: state}); err != nil {
				t.Fatalf("List() unexpected error: %v", err)
			}
			if got, isSent := sent.Param("state"); got != state || isSent != (state != "") {
				t.Errorf("state = %q (sent %t), want %q", got, isSent, state)
			}
		})
	}
}

// TestMemberEdit_SendsOnlyTheOptionsItWasGiven holds the PUT body Edit builds
// to the options the caller set and no others.
//
// Why it matters: an edit is a partial update, so a field GitLab is told about
// is a field GitLab changes. Inverting either guard sends expires_at as the
// empty string or drops a member_role_id the caller asked for, which clears an
// expiry or leaves a custom role unattached — and the mock answers the same
// member either way, so nothing that reads the response can notice.
func TestMemberEdit_SendsOnlyTheOptionsItWasGiven(t *testing.T) {
	tests := []struct {
		name    string
		input   EditInput
		present map[string]any
		absent  []string
	}{
		{
			name:    "access level alone leaves the rest untouched",
			input:   EditInput{ProjectID: testProjectID, UserID: 10, AccessLevel: 40},
			present: map[string]any{paramAccessLevel: float64(40)},
			absent:  []string{fieldExpiresAt, fieldMemberRoleID},
		},
		{
			name:    "expires_at is carried when set",
			input:   EditInput{ProjectID: testProjectID, UserID: 10, AccessLevel: 40, ExpiresAt: new("2026-12-31")},
			present: map[string]any{fieldExpiresAt: "2026-12-31"},
		},
		{
			name:    "member_role_id is carried when set",
			input:   EditInput{ProjectID: testProjectID, UserID: 10, AccessLevel: 40, MemberRoleID: new(int64(7))},
			present: map[string]any{fieldMemberRoleID: float64(7)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body map[string]any
			client := testutil.NewTestClient(t, memberBodyRecorder(t, http.MethodPut, pathProjectMember10, memberJSON, http.StatusOK, &body))
			if _, err := Edit(context.Background(), client, tt.input); err != nil {
				t.Fatalf("Edit() unexpected error: %v", err)
			}
			assertMemberRequestBody(t, body, tt.present, tt.absent)
		})
	}
}

// TestFormatListMarkdownString_OneLinkedMember_KeepsTheHintForTheWholePage
// verifies that a single member carrying a profile URL is enough for the page
// to keep the instruction to preserve links, even when a later member has
// none.
//
// Why it matters: the flag is accumulated across the rows, and every other
// list test here renders a page whose members either all carry a URL or none
// do, so the accumulation itself was never exercised. A page that stopped
// accumulating would drop the guidance for the links it does render, and the
// model would present them as plain text.
func TestFormatListMarkdownString_OneLinkedMember_KeepsTheHintForTheWholePage(t *testing.T) {
	lo := ListOutput{
		Members: []Output{
			{
				Username: testUsername, Name: "Alice", AccessLevel: 30,
				State: "active", WebURL: "https://gitlab.example.com/alice",
			},
			{Username: "bob", Name: "Bob", AccessLevel: 40, State: "active"},
		},
	}
	want := "## Project Members (2)\n\n" + memberListHeader +
		"| [@alice](https://gitlab.example.com/alice) | Alice | Developer (30) | active |  |  |\n" +
		"| @bob | Bob | Maintainer (40) | active |  |  |\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- Use action 'project.member_get' to see one member's details\n" +
		"- Use action 'project.member_add' to add a member to this project\n"
	if got := FormatListMarkdownString(lo); got != want {
		t.Errorf("FormatListMarkdownString =\n%q\nwant\n%q", got, want)
	}
}

// ---------------------------------------------------------------------------
// What each handler says when it refuses
// ---------------------------------------------------------------------------.

// memberRefusal is one refusal path of one handler: the status GitLab answers
// with, the operation the message must be labeled with, and the hint it must
// carry. An empty hint says the handler writes none for that status.
type memberRefusal struct {
	name      string
	status    int
	operation string
	hint      string
	call      func(client *gitlabclient.Client) error
}

// memberRefusalMessage drives one handler against a GitLab that refuses with
// status and returns the message the caller is left holding.
func memberRefusalMessage(t *testing.T, status int, call func(client *gitlabclient.Client) error) string {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, status, `{"message":"refused"}`)
	}))
	err := call(client)
	if err == nil {
		t.Fatalf("expected an error for status %d, got nil", status)
	}
	return err.Error()
}

// TestMembers_RefusalsCarryTheirOwnOperationAndHint pins what each handler says
// when GitLab refuses it. The operation label, the status a hint is written for
// and the hint text are three arguments nothing read back, so any two handlers
// could trade any of them: the direct get would answer with the inherited get's
// sentence, sending a model to verify a user id when what it needed was the
// inherited endpoint, and every assertion in this file would still have passed
// on err != nil alone. The rows carrying no hint are what keep each hint on the
// status it was written for rather than on every refusal.
func TestMembers_RefusalsCarryTheirOwnOperationAndHint(t *testing.T) {
	list := func(client *gitlabclient.Client) error {
		_, err := List(context.Background(), client, ListInput{ProjectID: testProjectID})
		return err
	}
	get := func(client *gitlabclient.Client) error {
		_, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID, UserID: 10})
		return err
	}
	getInherited := func(client *gitlabclient.Client) error {
		_, err := GetInherited(context.Background(), client, GetInput{ProjectID: testProjectID, UserID: 10})
		return err
	}
	add := func(client *gitlabclient.Client) error {
		_, err := Add(context.Background(), client, AddInput{ProjectID: testProjectID, UserID: 10, AccessLevel: 30})
		return err
	}
	edit := func(client *gitlabclient.Client) error {
		_, err := Edit(context.Background(), client, EditInput{ProjectID: testProjectID, UserID: 10, AccessLevel: 40})
		return err
	}
	remove := func(client *gitlabclient.Client) error {
		return Delete(context.Background(), client, DeleteInput{ProjectID: testProjectID, UserID: 10})
	}

	refusals := []memberRefusal{
		{
			name: "list not found", status: http.StatusNotFound, operation: "projectMembersList",
			hint: "verify project_id with project.get; lists direct + inherited members from parent groups",
			call: list,
		},
		{name: "list refused otherwise", status: http.StatusForbidden, operation: "projectMembersList", call: list},
		{
			name: "get not found", status: http.StatusNotFound, operation: "memberGet",
			hint: "user is not a direct member of this project; use project.member_inherited to include parent-group inheritance, " +
				"or project.members to enumerate members",
			call: get,
		},
		{name: "get refused otherwise", status: http.StatusForbidden, operation: "memberGet", call: get},
		{
			name: "inherited get not found", status: http.StatusNotFound, operation: "memberGetInherited",
			hint: "user is not a member of this project nor any parent group; verify user_id with user.list",
			call: getInherited,
		},
		{name: "inherited get refused otherwise", status: http.StatusForbidden, operation: "memberGetInherited", call: getInherited},
		{
			name: "add conflicts with an existing membership", status: http.StatusConflict, operation: "memberAdd",
			hint: "user is already a member of this project. Use project.member_edit to change their access level",
			call: add,
		},
		{
			name: "add names a user that is not there", status: http.StatusNotFound, operation: "memberAdd",
			hint: "user not found. Use user.list to search for the user",
			call: add,
		},
		{name: "add refused otherwise", status: http.StatusUnprocessableEntity, operation: "memberAdd", call: add},
		{
			name: "edit forbidden", status: http.StatusForbidden, operation: "memberEdit",
			hint: "you need at least the same or higher access level as the target member",
			call: edit,
		},
		{
			name: "edit rejected as a bad request", status: http.StatusBadRequest, operation: "memberEdit",
			hint: "access_level must be one of 10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner; " +
				"expires_at must be YYYY-MM-DD format; member_role_id (if provided) must exist for the namespace (Ultimate)",
			call: edit,
		},
		{name: "edit refused otherwise", status: http.StatusUnprocessableEntity, operation: "memberEdit", call: edit},
		{
			name: "delete forbidden", status: http.StatusForbidden, operation: "memberDelete",
			hint: "requires Maintainer role; you cannot remove members whose access level equals or exceeds yours; " +
				"the last Owner of a project cannot be removed",
			call: remove,
		},
		{name: "delete refused otherwise", status: http.StatusNotFound, operation: "memberDelete", call: remove},
	}

	for _, r := range refusals {
		t.Run(r.name, func(t *testing.T) {
			got := memberRefusalMessage(t, r.status, r.call)
			if !strings.HasPrefix(got, r.operation+": ") {
				t.Errorf("error %q is not labeled %q", got, r.operation)
			}
			if r.hint == "" {
				if strings.Contains(got, "Suggestion: ") {
					t.Errorf("error %q suggests something on a status the handler writes no hint for", got)
				}
				return
			}
			// The trailing colon is the boundary the wrapper writes before the
			// cause, so a hint that is a prefix of a sibling's cannot pass for it.
			if want := "Suggestion: " + r.hint + ":"; !strings.Contains(got, want) {
				t.Errorf("error %q does not carry %q", got, want)
			}
		})
	}
}

// TestMembers_GuardsNameTheirOwnOperationAndField holds every refusal written
// before a request is made to the handler that wrote it and to the field it is
// about. Each message opens with an operation label nothing read back, so
// memberGet and memberGetInherited could trade theirs and a model would be told
// the call it did not make is the one that refused; the field half is what
// keeps a guard from naming a sibling's parameter. ForbiddenHandler is the
// other half of each row: no request may reach GitLab at all.
func TestMembers_GuardsNameTheirOwnOperationAndField(t *testing.T) {
	cases := []struct {
		name      string
		operation string
		field     string
		call      func(client *gitlabclient.Client) error
	}{
		{name: "list without a project", operation: "projectMembersList", field: "project_id", call: func(client *gitlabclient.Client) error {
			_, err := List(context.Background(), client, ListInput{})
			return err
		}},
		{name: "get without a project", operation: "memberGet", field: "project_id", call: func(client *gitlabclient.Client) error {
			_, err := Get(context.Background(), client, GetInput{UserID: 10})
			return err
		}},
		{name: "get without a user", operation: "memberGet", field: testFieldUserID, call: func(client *gitlabclient.Client) error {
			_, err := Get(context.Background(), client, GetInput{ProjectID: testProjectID})
			return err
		}},
		{name: "inherited get without a project", operation: "memberGetInherited", field: "project_id", call: func(client *gitlabclient.Client) error {
			_, err := GetInherited(context.Background(), client, GetInput{UserID: 10})
			return err
		}},
		{name: "inherited get without a user", operation: "memberGetInherited", field: testFieldUserID, call: func(client *gitlabclient.Client) error {
			_, err := GetInherited(context.Background(), client, GetInput{ProjectID: testProjectID})
			return err
		}},
		{name: "add without a project", operation: "memberAdd", field: "project_id", call: func(client *gitlabclient.Client) error {
			_, err := Add(context.Background(), client, AddInput{UserID: 10, AccessLevel: 30})
			return err
		}},
		// The schema offers user_id or username with an anyOf, so the
		// refusal names both rather than the one a caller may not have.
		{name: "add without an identity", operation: "memberAdd", field: "user_id or username", call: func(client *gitlabclient.Client) error {
			_, err := Add(context.Background(), client, AddInput{ProjectID: testProjectID, AccessLevel: 30})
			return err
		}},
		{name: "add without an access level", operation: "memberAdd", field: "access_level", call: func(client *gitlabclient.Client) error {
			_, err := Add(context.Background(), client, AddInput{ProjectID: testProjectID, UserID: 10})
			return err
		}},
		{name: "edit without a project", operation: "memberEdit", field: "project_id", call: func(client *gitlabclient.Client) error {
			_, err := Edit(context.Background(), client, EditInput{UserID: 10, AccessLevel: 30})
			return err
		}},
		{name: "edit without a user", operation: "memberEdit", field: testFieldUserID, call: func(client *gitlabclient.Client) error {
			_, err := Edit(context.Background(), client, EditInput{ProjectID: testProjectID, AccessLevel: 30})
			return err
		}},
		{name: "edit without an access level", operation: "memberEdit", field: "access_level", call: func(client *gitlabclient.Client) error {
			_, err := Edit(context.Background(), client, EditInput{ProjectID: testProjectID, UserID: 10})
			return err
		}},
		{name: "delete without a project", operation: "memberDelete", field: "project_id", call: func(client *gitlabclient.Client) error {
			return Delete(context.Background(), client, DeleteInput{UserID: 10})
		}},
		{name: "delete without a user", operation: "memberDelete", field: testFieldUserID, call: func(client *gitlabclient.Client) error {
			return Delete(context.Background(), client, DeleteInput{ProjectID: testProjectID})
		}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			err := c.call(client)
			if err == nil {
				t.Fatalf("expected a refusal naming %q, got nil", c.field)
			}
			want := c.operation + ": " + c.field + " is required"
			if !strings.HasPrefix(err.Error(), want) {
				t.Errorf("error = %q, want it to open with %q", err.Error(), want)
			}
		})
	}
}

// TestMemberHandlers_EmbeddedCreator_IsPublishedWhole pins that the user who
// created a membership, which GitLab renders with UserBasic, carries the
// public_email and locked client-go's MemberCreatedBy does not model, on
// every handler that answers with a member.
func TestMemberHandlers_EmbeddedCreator_IsPublishedWhole(t *testing.T) {
	member := `{"id":10,"username":"alice","access_level":30,"created_by":` + testutil.EmbeddedUserJSON + `}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && (strings.HasSuffix(r.URL.Path, "/members") || strings.HasSuffix(r.URL.Path, "/members/all")) {
			testutil.RespondJSON(w, http.StatusOK, "["+member+"]")
			return
		}
		testutil.RespondJSON(w, http.StatusOK, member)
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "list", Users: 1, Call: func() (any, error) { return List(t.Context(), client, ListInput{ProjectID: "42"}) }},
		{Name: "list direct", Users: 1, Call: func() (any, error) { return ListDirect(t.Context(), client, DirectListInput{ProjectID: "42"}) }},
		{Name: "get", Users: 1, Call: func() (any, error) { return Get(t.Context(), client, GetInput{ProjectID: "42", UserID: 10}) }},
		{Name: "get inherited", Users: 1, Call: func() (any, error) {
			return GetInherited(t.Context(), client, GetInput{ProjectID: "42", UserID: 10})
		}},
		{Name: "add", Users: 1, Call: func() (any, error) {
			return Add(t.Context(), client, AddInput{ProjectID: "42", UserID: 10, AccessLevel: 30})
		}},
		{Name: "edit", Users: 1, Call: func() (any, error) {
			return Edit(t.Context(), client, EditInput{ProjectID: "42", UserID: 10, AccessLevel: 30})
		}},
	})
}
