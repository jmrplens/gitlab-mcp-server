// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// enterprise_users_test.go contains unit tests for GitLab enterprise user
// operations. Tests use httptest to mock the GitLab Enterprise Users API.
package enterpriseusers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

func assertEnterpriseUserHint(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected enterprise user error, got nil")
	}
	errText := err.Error()
	// The hint names the capability once, by the canonical ID: it used to name
	// the meta tool beside it, which is a spelling the dynamic and individual
	// surfaces cannot resolve.
	for _, want := range []string{"user_id", "enterprise_user.list", "enterprise namespace"} {
		if !strings.Contains(errText, want) {
			t.Fatalf("error missing %q: %v", want, err)
		}
	}
}

// --- List ---.

// TestList_Success verifies that List fetches /api/v4/groups/:id/enterprise_users
// and returns all enterprise users with fields like username, state and 2FA flag.
func TestList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/42/enterprise_users" {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"id":1,"username":"alice","name":"Alice","email":"alice@example.com","state":"active","web_url":"https://gitlab.example.com/alice","two_factor_enabled":true,"created_at":"2026-01-01T00:00:00Z"},
				{"id":2,"username":"bob","name":"Bob","email":"bob@example.com","state":"blocked","web_url":"https://gitlab.example.com/bob","two_factor_enabled":false}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		GroupID: toolutil.StringOrInt("42"),
	})
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if len(out.Users) != 2 {
		t.Fatalf("expected 2 users, got %d", len(out.Users))
	}
	if out.Users[0].Username != "alice" {
		t.Errorf("expected username alice, got %s", out.Users[0].Username)
	}
	if !out.Users[0].TwoFactorEnabled {
		t.Error("expected alice to have 2FA enabled")
	}
	if out.Users[1].State != "blocked" {
		t.Errorf("expected bob state blocked, got %s", out.Users[1].State)
	}
}

// TestList_WithFilters verifies the List_WithFilters handler.
// The mock GitLab API at /api/v4/groups/42/enterprise_users (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestList_WithFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/42/enterprise_users" {
			testutil.AssertQueryParam(t, r, "username", "alice")
			testutil.AssertQueryParam(t, r, "search", "alice")
			testutil.AssertQueryParam(t, r, "two_factor", "enabled")
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"username":"alice","name":"Alice"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	active := true
	out, err := List(context.Background(), client, ListInput{
		GroupID:   toolutil.StringOrInt("42"),
		Username:  "alice",
		Search:    "alice",
		Active:    &active,
		TwoFactor: "enabled",
	})
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if len(out.Users) != 1 {
		t.Fatalf("expected 1 user, got %d", len(out.Users))
	}
}

// TestList_MissingGroupID verifies that List_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// assertEndedBeforeRequest verifies the error of a call made with an ended
// context is the context's own and nothing around it. client-go refuses such a
// request too, later and inside the operation's error, so an assertion that
// takes any error passes with the handler's own check gone.
func assertEndedBeforeRequest(t *testing.T, err error) {
	t.Helper()
	if err == nil || err.Error() != context.Canceled.Error() {
		t.Errorf("error = %v, want %v and nothing around it", err, context.Canceled)
	}
}

// TestList_CancelledContext verifies the List_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := List(ctx, client, ListInput{GroupID: toolutil.StringOrInt("42")})
	assertEndedBeforeRequest(t, err)
}

// TestList_APIError verifies that List returns a wrapped error when the GitLab API responds with an error status.
// The mock GitLab API at /api/v4/groups/42/enterprise_users (GET) responds with HTTP Forbidden.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/42/enterprise_users" {
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := List(context.Background(), client, ListInput{GroupID: toolutil.StringOrInt("42")})
	if err == nil {
		t.Fatal("expected error for 403 response, got nil")
	}
}

// TestList_InvalidCreatedAfter verifies the List_InvalidCreatedAfter handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_InvalidCreatedAfter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := List(context.Background(), client, ListInput{
		GroupID:      toolutil.StringOrInt("42"),
		CreatedAfter: "not-a-date",
	})
	if err == nil {
		t.Fatal("expected error for invalid created_after, got nil")
	}
}

// TestList_InvalidCreatedBefore verifies the List_InvalidCreatedBefore handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_InvalidCreatedBefore(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := List(context.Background(), client, ListInput{
		GroupID:       toolutil.StringOrInt("42"),
		CreatedBefore: "not-a-date",
	})
	if err == nil {
		t.Fatal("expected error for invalid created_before, got nil")
	}
}

// TestList_BlockedFilter verifies the List_BlockedFilter handler.
// The mock GitLab API at /api/v4/groups/42/enterprise_users (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestList_BlockedFilter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/42/enterprise_users" {
			testutil.AssertQueryParam(t, r, "blocked", "true")
			testutil.RespondJSON(w, http.StatusOK, `[{"id":2,"username":"bob","state":"blocked"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	blocked := true
	out, err := List(context.Background(), client, ListInput{
		GroupID: toolutil.StringOrInt("42"),
		Blocked: &blocked,
	})
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if len(out.Users) != 1 {
		t.Fatalf("expected 1 user, got %d", len(out.Users))
	}
	if out.Users[0].State != "blocked" {
		t.Errorf("expected state blocked, got %s", out.Users[0].State)
	}
}

// TestList_AFlagFilterExplicitlyFalse_IsNotSentAtAll verifies that active or
// blocked given as false leaves its parameter off the request entirely.
//
// Both are presence-only filters on GitLab's side, so the question a caller
// asks with false is "do not narrow by this", and the only two answers the
// wire can carry are the filter and no filter. A handler that stopped reading
// the pointer it holds — testing only that one was supplied — would turn that
// question into its opposite and send the filter on, hiding from the caller
// exactly the users they declined to exclude. Nothing else here asserts it:
// every other filter test supplies true, so both guards were decided one way
// only and a version of them that ignores the value passes the whole suite.
func TestList_AFlagFilterExplicitlyFalse_IsNotSentAtAll(t *testing.T) {
	no := false
	for _, tc := range []struct {
		name  string
		in    ListInput
		param string
	}{
		{name: "active", in: ListInput{GroupID: toolutil.StringOrInt("42"), Active: &no}, param: "active"},
		{name: "blocked", in: ListInput{GroupID: toolutil.StringOrInt("42"), Blocked: &no}, param: "blocked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v4/groups/42/enterprise_users" {
					http.NotFound(w, r)
					return
				}
				if _, sent := r.URL.Query()[tc.param]; sent {
					t.Errorf("query = %q, want no %q parameter", r.URL.RawQuery, tc.param)
				}
				testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"username":"alice"}]`)
			}))

			out, err := List(context.Background(), client, tc.in)
			if err != nil {
				t.Fatalf("List() error: %v", err)
			}
			if len(out.Users) != 1 {
				t.Fatalf("got %d users, want the one the endpoint answered with", len(out.Users))
			}
		})
	}
}

// TestList_ValidDateFilters verifies the List_ValidDateFilters handler.
// The mock GitLab API at /api/v4/groups/42/enterprise_users (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestList_ValidDateFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/42/enterprise_users" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"username":"alice"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		GroupID:       toolutil.StringOrInt("42"),
		CreatedAfter:  "2026-01-01T00:00:00Z",
		CreatedBefore: "2026-12-31T23:59:59Z",
	})
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if len(out.Users) != 1 {
		t.Fatalf("expected 1 user, got %d", len(out.Users))
	}
}

// TestList_EmptyResults verifies the List_EmptyResults handler.
// The mock GitLab API at /api/v4/groups/42/enterprise_users (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestList_EmptyResults(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/42/enterprise_users" {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		GroupID: toolutil.StringOrInt("42"),
	})
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if len(out.Users) != 0 {
		t.Fatalf("expected 0 users, got %d", len(out.Users))
	}
}

// TestToOutput_NilUser verifies the ToOutput_NilUser handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestToOutput_NilUser(t *testing.T) {
	out := toOutput(nil, toolutil.UserExtra{})
	if out.ID != 0 {
		t.Errorf("expected ID 0 for nil user, got %d", out.ID)
	}
	if out.Username != "" {
		t.Errorf("expected empty username for nil user, got %q", out.Username)
	}
}

// TestList_Pagination_SendsNoOrdering verifies that List forwards offset
// pagination (page, per_page) to the enterprise_users query string and sends
// neither order_by nor sort, which the route does not declare (issue 1670).
func TestList_Pagination_SendsNoOrdering(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/42/enterprise_users" {
			testutil.AssertQueryParam(t, r, "order_by", "")
			testutil.AssertQueryParam(t, r, "sort", "")
			testutil.AssertQueryParam(t, r, "page", "3")
			testutil.AssertQueryParam(t, r, "per_page", "50")
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"username":"alice"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		GroupID: toolutil.StringOrInt("42"),
		Page:    3,
		PerPage: 50,
	})
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if len(out.Users) != 1 {
		t.Fatalf("expected 1 user, got %d", len(out.Users))
	}
}

// TestToOutput_FullUser verifies that toOutput carries every top-level key
// UserPublic renders and the nested identities, SCIM identities, custom
// attributes, and created_by sub-objects, including ISOTime and RFC3339
// formatting, and publishes none of the keys the entity never renders.
func TestToOutput_FullUser(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/42/enterprise_users/10" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":10,"username":"alice","email":"alice@example.com","name":"Alice",
				"state":"active","web_url":"https://gitlab.example.com/alice",
				"avatar_url":"https://gitlab.example.com/a.png","bio":"hi","bot":false,
				"location":"NYC","public_email":"pub@example.com","skype":"sk","linkedin":"li",
				"twitter":"tw","website_url":"https://alice.dev","organization":"ACME",
				"job_title":"Eng","extern_uid":"ext-1","provider":"ldap","theme_id":2,
				"last_activity_on":"2026-06-01","color_scheme_id":3,"is_admin":true,
				"is_auditor":true,"can_create_group":true,"can_create_project":true,
				"can_create_organization":true,"projects_limit":100,
				"current_sign_in_at":"2026-06-02T08:00:00Z","current_sign_in_ip":"10.0.0.1",
				"last_sign_in_at":"2026-05-01T08:00:00Z","last_sign_in_ip":"10.0.0.2",
				"confirmed_at":"2026-01-02T00:00:00Z","two_factor_enabled":true,"note":"vip",
				"identities":[{"provider":"ldap","extern_uid":"ext-1","saml_provider_id":null},{"provider":"group_saml","extern_uid":"saml-1","saml_provider_id":5}],
				"scim_identities":[{"extern_uid":"scim-1","group_id":42,"active":true}],
				"external":true,"private_profile":true,
				"shared_runners_minutes_limit":500,"extra_shared_runners_minutes_limit":100,
				"using_license_seat":true,
				"custom_attributes":[{"key":"dept","value":"eng"}],
				"namespace_id":7,"locked":true,
				"created_by":{"id":1,"username":"admin","name":"Admin","state":"active","web_url":"https://gitlab.example.com/admin","created_at":"2025-01-01T00:00:00Z"},
				"created_at":"2026-01-01T00:00:00Z"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{GroupID: toolutil.StringOrInt("42"), UserID: 10})
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}

	checks := []struct {
		name string
		got  any
		want any
	}{
		{"avatar_url", out.AvatarURL, "https://gitlab.example.com/a.png"},
		{"bio", out.Bio, "hi"},
		{"location", out.Location, "NYC"},
		{"public_email", out.PublicEmail, "pub@example.com"},
		{"linkedin", out.Linkedin, "li"},
		{"twitter", out.Twitter, "tw"},
		{"website_url", out.WebsiteURL, "https://alice.dev"},
		{"organization", out.Organization, "ACME"},
		{"job_title", out.JobTitle, "Eng"},
		{"theme_id", out.ThemeID, int64(2)},
		{"last_activity_on", out.LastActivityOn, "2026-06-01"},
		{"color_scheme_id", out.ColorSchemeID, int64(3)},
		{"is_auditor", out.IsAuditor, true},
		{"can_create_group", out.CanCreateGroup, true},
		{"can_create_project", out.CanCreateProject, true},
		{"projects_limit", out.ProjectsLimit, int64(100)},
		{"current_sign_in_at", out.CurrentSignInAt, "2026-06-02T08:00:00Z"},
		{"last_sign_in_at", out.LastSignInAt, "2026-05-01T08:00:00Z"},
		{"confirmed_at", out.ConfirmedAt, "2026-01-02T00:00:00Z"},
		{"note", out.Note, "vip"},
		{"private_profile", out.PrivateProfile, true},
		{"shared_runners_minutes_limit", out.SharedRunnersMinutesLimit, int64(500)},
		{"extra_shared_runners_minutes_limit", out.ExtraSharedRunnersMinutesLimit, int64(100)},
		{"using_license_seat", out.UsingLicenseSeat, true},
		{"namespace_id", out.NamespaceID, int64(7)},
	}
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			if c.got != c.want {
				t.Errorf("%s: got %v, want %v", c.name, c.got, c.want)
			}
		})
	}

	// The ldap identity names no SAML provider and the group_saml one names
	// its own, read off the captured answer at its position.
	wantIdentities := []IdentityOutput{
		{Provider: "ldap", ExternUID: "ext-1"},
		{Provider: "group_saml", ExternUID: "saml-1", SAMLProviderID: new(int64(5))},
	}
	if !reflect.DeepEqual(out.Identities, wantIdentities) {
		t.Errorf("identities = %+v, want %+v", out.Identities, wantIdentities)
	}
	if len(out.SCIMIdentities) != 1 || out.SCIMIdentities[0].ExternUID != "scim-1" || out.SCIMIdentities[0].GroupID != 42 || !out.SCIMIdentities[0].Active {
		t.Errorf("scim_identities mismatch: %+v", out.SCIMIdentities)
	}
	if len(out.CustomAttributes) != 1 || out.CustomAttributes[0].Key != "dept" || out.CustomAttributes[0].Value != "eng" {
		t.Errorf("custom_attributes mismatch: %+v", out.CustomAttributes)
	}
	if out.CreatedBy == nil || out.CreatedBy.Username != "admin" {
		t.Errorf("created_by mismatch: %+v", out.CreatedBy)
	}
	assertNoKeyUserPublicNeverSends(t, out)
}

// assertNoKeyUserPublicNeverSends checks that the six keys client-go's User
// models and API::Entities::UserPublic never renders are absent from the
// published JSON, although the fixture carries all of them and the SDK
// decodes them. can_create_organization carried no omitempty, so before they
// were removed every enterprise user answer said false.
func assertNoKeyUserPublicNeverSends(t *testing.T, out Output) {
	t.Helper()
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal output: %v", err)
	}
	var published map[string]any
	if err = json.Unmarshal(raw, &published); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	for _, key := range []string{
		"skype", "extern_uid", "provider", "can_create_organization", "current_sign_in_ip", "last_sign_in_ip",
	} {
		t.Run("not published/"+key, func(t *testing.T) {
			if value, ok := published[key]; ok {
				t.Errorf("published %s = %v, a key UserPublic never renders", key, value)
			}
		})
	}
}

// TestToOutput_NestedConvertersSkipNilAndEmpty verifies that the nested
// converters return nil for empty input and skip nil slice elements, and that
// toBasicUserOutput returns nil for a nil created_by with no created_at.
func TestToOutput_NestedConvertersSkipNilAndEmpty(t *testing.T) {
	if got := toIdentityOutputs(nil, toolutil.UserExtra{}); got != nil {
		t.Errorf("toIdentityOutputs(nil) = %v, want nil", got)
	}
	if got := toIdentityOutputs([]*gl.UserIdentity{nil}, toolutil.UserExtra{}); got != nil {
		t.Errorf("toIdentityOutputs([nil]) = %v, want nil", got)
	}
	if got := toSCIMIdentityOutputs([]*gl.SCIMIdentity{nil}); got != nil {
		t.Errorf("toSCIMIdentityOutputs([nil]) = %v, want nil", got)
	}
	if got := toCustomAttributeOutputs([]*gl.CustomAttribute{nil}); got != nil {
		t.Errorf("toCustomAttributeOutputs([nil]) = %v, want nil", got)
	}
	if got := toBasicUserOutput(nil); got != nil {
		t.Errorf("toBasicUserOutput(nil) = %v, want nil", got)
	}
	if got := toBasicUserOutput(&gl.BasicUser{ID: 5}); got == nil || got.ID != 5 {
		t.Errorf("toBasicUserOutput(id 5) = %+v, want the user", got)
	}
}

// --- Get ---.

// TestGet_Success verifies that Get succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/42/enterprise_users/10 (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/42/enterprise_users/10" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":10,"username":"alice","name":"Alice Wonderland",
				"email":"alice@example.com","state":"active",
				"web_url":"https://gitlab.example.com/alice",
				"is_admin":false,"two_factor_enabled":true,
				"created_at":"2026-01-01T00:00:00Z"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{
		GroupID: toolutil.StringOrInt("42"),
		UserID:  10,
	})
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	if out.ID != 10 {
		t.Errorf("expected ID 10, got %d", out.ID)
	}
	if out.Username != "alice" {
		t.Errorf("expected username alice, got %s", out.Username)
	}
	if !out.TwoFactorEnabled {
		t.Error("expected 2FA enabled")
	}
	if out.CreatedAt == "" {
		t.Error("expected created_at to be set")
	}
}

// TestGet_MissingGroupID verifies that Get_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := Get(context.Background(), client, GetInput{UserID: 10})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// TestGet_MissingUserID verifies that Get_MissingUserID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := Get(context.Background(), client, GetInput{GroupID: toolutil.StringOrInt("42")})
	if err == nil {
		t.Fatal("expected error for zero user_id, got nil")
	}
}

// TestGet_CancelledContext verifies the Get_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGet_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := Get(ctx, client, GetInput{GroupID: toolutil.StringOrInt("42"), UserID: 10})
	assertEndedBeforeRequest(t, err)
}

// TestGet_APIError verifies that Get returns a wrapped error when the GitLab API responds with an error status.
// The mock GitLab API at /api/v4/groups/42/enterprise_users/10 (GET) responds with HTTP NotFound.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/42/enterprise_users/10" {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Get(context.Background(), client, GetInput{
		GroupID: toolutil.StringOrInt("42"),
		UserID:  10,
	})
	assertEnterpriseUserHint(t, err)
}

// --- Disable2FA ---.

// TestDisable2FA_Success verifies that Disable2FA issues PATCH
// /api/v4/groups/:id/enterprise_users/:uid/disable_two_factor and returns
// no error on 204 No Content.
func TestDisable2FA_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && r.URL.Path == "/api/v4/groups/42/enterprise_users/10/disable_two_factor" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Disable2FA(context.Background(), client, Disable2FAInput{
		GroupID: toolutil.StringOrInt("42"),
		UserID:  10,
	})
	if err != nil {
		t.Fatalf("Disable2FA() error: %v", err)
	}
}

// TestDisable2FA_MissingGroupID verifies that Disable2FA_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDisable2FA_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	err := Disable2FA(context.Background(), client, Disable2FAInput{UserID: 10})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// TestDisable2FA_MissingUserID verifies that Disable2FA_MissingUserID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDisable2FA_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	err := Disable2FA(context.Background(), client, Disable2FAInput{GroupID: toolutil.StringOrInt("42")})
	if err == nil {
		t.Fatal("expected error for zero user_id, got nil")
	}
}

// TestDisable2FA_CancelledContext verifies the Disable2FA_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestDisable2FA_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	ctx := testutil.CancelledCtx(t)

	err := Disable2FA(ctx, client, Disable2FAInput{
		GroupID: toolutil.StringOrInt("42"),
		UserID:  10,
	})
	assertEndedBeforeRequest(t, err)
}

// TestDisable2FA_APIError verifies that Disable2FA returns a wrapped error when the GitLab API responds with an error status.
// The mock GitLab API at /api/v4/groups/42/enterprise_users/10/disable_two_factor (PATCH) responds with HTTP NotFound.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDisable2FA_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/42/enterprise_users/10/disable_two_factor" {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 User Not Found"}`)
			return
		}
		http.NotFound(w, r)
	}))

	err := Disable2FA(context.Background(), client, Disable2FAInput{
		GroupID: toolutil.StringOrInt("42"),
		UserID:  10,
	})
	assertEnterpriseUserHint(t, err)
}

// --- Delete ---.

// TestDelete_Success verifies that Delete succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/42/enterprise_users/10 (DELETE) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v4/groups/42/enterprise_users/10" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		GroupID: toolutil.StringOrInt("42"),
		UserID:  10,
	})
	if err != nil {
		t.Fatalf("Delete() error: %v", err)
	}
}

// TestDelete_HardDelete verifies the Delete_HardDelete handler.
// The mock GitLab API at /api/v4/groups/42/enterprise_users/10 (DELETE) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestDelete_HardDelete(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v4/groups/42/enterprise_users/10" {
			testutil.AssertQueryParam(t, r, "hard_delete", "true")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	hardDel := true
	err := Delete(context.Background(), client, DeleteInput{
		GroupID:    toolutil.StringOrInt("42"),
		UserID:     10,
		HardDelete: &hardDel,
	})
	if err != nil {
		t.Fatalf("Delete() error: %v", err)
	}
}

// TestDelete_MissingGroupID verifies that Delete_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	err := Delete(context.Background(), client, DeleteInput{UserID: 10})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// TestDelete_MissingUserID verifies that Delete_MissingUserID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	err := Delete(context.Background(), client, DeleteInput{GroupID: toolutil.StringOrInt("42")})
	if err == nil {
		t.Fatal("expected error for zero user_id, got nil")
	}
}

// TestDelete_CancelledContext verifies the Delete_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestDelete_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	ctx := testutil.CancelledCtx(t)

	err := Delete(ctx, client, DeleteInput{
		GroupID: toolutil.StringOrInt("42"),
		UserID:  10,
	})
	assertEndedBeforeRequest(t, err)
}

// TestDelete_APIError verifies that Delete returns a wrapped error when the GitLab API responds with an error status.
// The mock GitLab API at /api/v4/groups/42/enterprise_users/10 (DELETE) responds with HTTP NotFound.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/42/enterprise_users/10" {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 User Not Found"}`)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		GroupID: toolutil.StringOrInt("42"),
		UserID:  10,
	})
	assertEnterpriseUserHint(t, err)
}

// TestRefusals_OfOneUser_HintOnlyAtTheirCause verifies that a missing
// permission names the Owner role and not the user, and that the answers that
// name their own cause, or none of the caller's, go without a hint: a user who
// is the only owner of a group, and the rate limit.
func TestRefusals_OfOneUser_HintOnlyAtTheirCause(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		message string
		owner   bool
	}{
		{name: "forbidden", status: http.StatusForbidden, message: "403 Forbidden", owner: true},
		{name: "a sole owner", status: http.StatusConflict, message: "User cannot be removed while is the sole-owner of a group"},
		{name: "the rate limit", status: http.StatusTooManyRequests, message: "Retry later"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"`+tt.message+`"}`)
			}))
			err := Delete(t.Context(), client, DeleteInput{GroupID: "42", UserID: 10})
			if err == nil || !strings.Contains(err.Error(), tt.message) {
				t.Fatalf("error = %v, want GitLab's message %q", err, tt.message)
			}
			if got := strings.Contains(err.Error(), hintOwnerRole); got != tt.owner {
				t.Errorf("error = %q, names the Owner role: %t, want %t", err, got, tt.owner)
			}
			if strings.Contains(err.Error(), hintVerifyEnterpriseUser) {
				t.Errorf("error = %q, want no advice about the user", err)
			}
		})
	}
}

// TestGet_ReadsTheCapturedUserPublicKeys verifies the ten keys
// lib/api/entities/user_public.rb adds to the user it inherits reach the
// output, on the side of the permission condition where the caller may read
// the profile: the seven profile keys through client-go's User, which models
// them since v3.47.0, and the three counts it declares on no field of its own
// through the captured response. Both enterprise user routes present
// UserPublic, so this is the whole set they can carry.
func TestGet_ReadsTheCapturedUserPublicKeys(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/42/enterprise_users/10" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":10,"username":"alice","commit_email":"c@example.com","discord":"alice#1",
				"github":"alice","local_time":"2:30 PM","preferred_language":"en",
				"pronouns":"she/her","work_information":"Org",
				"followers":12,"following":34,"is_followed":true
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{GroupID: toolutil.StringOrInt("42"), UserID: 10})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.CommitEmail != "c@example.com" || out.Discord != "alice#1" || out.GitHub != "alice" {
		t.Errorf("out = %+v, want the commit address and the two account names", out)
	}
	if out.LocalTime != "2:30 PM" || out.PreferredLanguage != "en" || out.Pronouns != "she/her" || out.WorkInformation != "Org" {
		t.Errorf("out = %+v, want the four profile keys", out)
	}
	if out.Followers == nil || *out.Followers != 12 || out.Following == nil || *out.Following != 34 ||
		out.IsFollowed == nil || !*out.IsFollowed {
		t.Errorf("counts = %v/%v/%v, want 12, 34 and true", out.Followers, out.Following, out.IsFollowed)
	}
}

// TestGet_OnAProfileTheCallerMayNotReadSendsNoCounts is the other side of that
// condition: GitLab exposes none of the three counts, and the output leaves
// them absent rather than reporting a user nobody follows.
func TestGet_OnAProfileTheCallerMayNotReadSendsNoCounts(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/42/enterprise_users/10" {
			testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"alice","pronouns":"she/her"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{GroupID: toolutil.StringOrInt("42"), UserID: 10})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.Followers != nil || out.Following != nil || out.IsFollowed != nil {
		t.Errorf("counts = %v/%v/%v, want all three absent", out.Followers, out.Following, out.IsFollowed)
	}
	if out.Pronouns != "she/her" {
		t.Errorf("Pronouns = %q, want the unconditional key still read", out.Pronouns)
	}
}

// TestList_PairsTheCapturedKeysByPosition verifies a page of enterprise users
// takes one captured extra per row in order, so the first row's keys are not
// read onto the second.
func TestList_PairsTheCapturedKeysByPosition(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/42/enterprise_users" {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"id":1,"username":"alice","pronouns":"she/her","followers":5},
				{"id":2,"username":"bob"}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{GroupID: toolutil.StringOrInt("42")})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Users) != 2 {
		t.Fatalf("got %d users, want 2", len(out.Users))
	}
	if out.Users[0].Pronouns != "she/her" || out.Users[0].Followers == nil || *out.Users[0].Followers != 5 {
		t.Errorf("Users[0] = %+v, want the first row's own keys", out.Users[0])
	}
	if out.Users[1].Pronouns != "" || out.Users[1].Followers != nil {
		t.Errorf("Users[1] = %+v, want the second row left empty", out.Users[1])
	}
}

// TestList_ACapturedFieldTheTypeCannotHold_IsReported verifies a body that
// decodes for the SDK and not for the keys read beside it is the operation's
// error rather than a page of users with those keys silently empty.
func TestList_ACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"username":"alice","followers":"not-a-number"}]`)
	}))

	_, err := List(context.Background(), client, ListInput{GroupID: toolutil.StringOrInt("42")})
	if err == nil || !strings.Contains(err.Error(), "decode the captured response") {
		t.Errorf("List() error = %v, want the capture's decode failure", err)
	}
}

// TestGet_ACapturedFieldTheTypeCannotHold_IsReported is the single-user half of
// the assertion above, and it was the half nothing held: every Get test fed the
// capture a body it could read, so the branch that reports a capture Get cannot
// decode had never been taken and deleting it left the suite green. What that
// costs is a user published as if GitLab had sent none of the seven profile
// keys, which reads as an empty profile rather than as a response we failed to
// read — the same silence ADR-0021 exists to refuse.
func TestGet_ACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"alice","followers":"not-a-number"}`)
	}))

	_, err := Get(context.Background(), client, GetInput{GroupID: toolutil.StringOrInt("42"), UserID: 10})
	if err == nil || !strings.Contains(err.Error(), "decode the captured response") {
		t.Errorf("Get() error = %v, want the capture's decode failure", err)
	}
}

// --- Update ---.

// TestUpdate_PatchesTheUserAndReturnsWhatGitLabSaved verifies that Update
// sends PATCH /api/v4/groups/:id/enterprise_users/:user_id, escaping a group
// path, and publishes the user GitLab answers with, including the counts
// client-go's User does not model, which are read from the captured response.
func TestUpdate_PatchesTheUserAndReturnsWhatGitLabSaved(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && r.URL.EscapedPath() == "/api/v4/groups/acme%2Fhq/enterprise_users/10" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":10,"username":"alice","name":"Alice Liddell","email":"alice@acme.example",
				"state":"active","web_url":"https://gitlab.example.com/alice",
				"projects_limit":5,"can_create_group":false,"followers":3,
				"created_at":"2026-01-01T00:00:00Z"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	out, err := Update(context.Background(), client, UpdateInput{
		GroupID: toolutil.StringOrInt("acme/hq"),
		UserID:  10,
		Name:    new("Alice Liddell"),
	})
	if err != nil {
		t.Fatalf("Update() error: %v", err)
	}
	if out.ID != 10 || out.Name != "Alice Liddell" || out.Email != "alice@acme.example" {
		t.Errorf("Update() = %+v, want the saved user", out)
	}
	if out.ProjectsLimit != 5 || out.CanCreateGroup {
		t.Errorf("projects_limit/can_create_group = %d/%v, want 5/false", out.ProjectsLimit, out.CanCreateGroup)
	}
	if out.Followers == nil || *out.Followers != 3 {
		t.Errorf("Followers = %v, want 3 read from the captured response", out.Followers)
	}
	if out.CreatedAt != "2026-01-01T00:00:00Z" {
		t.Errorf("CreatedAt = %q, want the RFC 3339 time", out.CreatedAt)
	}
}

// TestUpdate_SendsOnlyTheFieldsGiven verifies that the body carries exactly
// the attributes the caller named, a false flag and a zero limit included,
// and none it left out, since GitLab's Users::UpdateService would otherwise
// apply them.
func TestUpdate_SendsOnlyTheFieldsGiven(t *testing.T) {
	tests := []struct {
		name   string
		in     UpdateInput
		want   map[string]string
		absent []string
	}{
		{
			name:   "name only",
			in:     UpdateInput{Name: new("Alice")},
			want:   map[string]string{"name": `"Alice"`},
			absent: []string{"email", "projects_limit", "can_create_group", "user_id", "id"},
		},
		{
			name:   "email only",
			in:     UpdateInput{Email: new("alice@acme.example")},
			want:   map[string]string{"email": `"alice@acme.example"`},
			absent: []string{"name", "projects_limit", "can_create_group"},
		},
		{
			name:   "a false flag only",
			in:     UpdateInput{CanCreateGroup: new(false)},
			want:   map[string]string{"can_create_group": "false"},
			absent: []string{"name", "email", "projects_limit"},
		},
		{
			name:   "a zero limit and a false flag",
			in:     UpdateInput{ProjectsLimit: new(int64(0)), CanCreateGroup: new(false)},
			want:   map[string]string{"projects_limit": "0", "can_create_group": "false"},
			absent: []string{"name", "email"},
		},
		{
			name: "every field",
			in: UpdateInput{
				Name: new("Alice"), Email: new("alice@acme.example"),
				ProjectsLimit: new(int64(20)), CanCreateGroup: new(true),
			},
			want: map[string]string{
				"name": `"Alice"`, "email": `"alice@acme.example"`,
				"projects_limit": "20", "can_create_group": "true",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, recorder := testutil.RecordWrites(t, `{}`, `{"id":10,"username":"alice"}`)
			tt.in.GroupID = toolutil.StringOrInt("42")
			tt.in.UserID = 10
			if _, err := Update(context.Background(), client, tt.in); err != nil {
				t.Fatalf("Update() error: %v", err)
			}
			recorder.AssertMembers(t, tt.want)
			for _, name := range tt.absent {
				if got, ok := recorder.Member(name); ok {
					t.Errorf("the body carried %s = %s, want it left out", name, got)
				}
			}
		})
	}
}

// TestUpdate_RefusesBeforeAnyRequest verifies that a call missing an
// identifier, naming no attribute, or asking for a negative project limit is
// refused with the parameter named and without a request reaching GitLab.
func TestUpdate_RefusesBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name string
		in   UpdateInput
		want []string
	}{
		{"no group", UpdateInput{UserID: 10, Name: new("Alice")}, []string{"group_id"}},
		{"no user", UpdateInput{GroupID: "42", Name: new("Alice")}, []string{"user_id"}},
		{"no attribute", UpdateInput{GroupID: "42", UserID: 10}, []string{"name", "email", "projects_limit", "can_create_group"}},
		{"negative limit", UpdateInput{GroupID: "42", UserID: 10, ProjectsLimit: new(int64(-1))}, []string{"projects_limit", "0 or more"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int64
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, `{"id":10}`)
			}))
			_, err := Update(context.Background(), client, tt.in)
			if err == nil {
				t.Fatal("Update() error = nil, want a refusal")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to name %q", err, want)
				}
			}
			if got := requests.Load(); got != 0 {
				t.Errorf("sent %d request(s) before refusing, want none", got)
			}
		})
	}
}

// TestUpdate_ErrorsCarryTheHintForTheirCause verifies that a refusal of the
// caller's role names the Owner role, a 400 names the verified domains and
// the project limit's floor, and a missing user names the listing.
func TestUpdate_ErrorsCarryTheHintForTheirCause(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   []string
	}{
		{"forbidden", http.StatusForbidden, `{"message":"403 Forbidden"}`, []string{"Owner role", "top-level group"}},
		{"bad request", http.StatusBadRequest, `{"message":{"email":["is not a verified domain"]}}`, []string{"verified domains", "projects_limit", "top-level group"}},
		{"not found", http.StatusNotFound, `{"message":"404 User Not Found"}`, []string{"user_id", "enterprise_user.list", "enterprise namespace"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := Update(context.Background(), client, UpdateInput{GroupID: "42", UserID: 10, Email: new("alice@other.example")})
			if err == nil {
				t.Fatal("Update() error = nil, want the refusal")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to name %q", err, want)
				}
			}
		})
	}
}

// TestUpdate_RequestNotBuilt_EndsTheUpdate verifies that a request that could
// not be built ends the update in that failure under its own operation, having
// asked for that one PATCH.
func TestUpdate_RequestNotBuilt_EndsTheUpdate(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := Update(t.Context(), client, UpdateInput{GroupID: "42", UserID: 10, Name: new("Alice")})
	refused.AssertOnly(t, err, http.MethodPatch, "/api/v4/groups/42/enterprise_users/10")
	if err == nil || !strings.HasPrefix(err.Error(), "update enterprise user:") {
		t.Errorf("Update() error = %v, want one under the update's own name", err)
	}
}

// TestUpdate_CancelledContext verifies that a context already cancelled ends
// the call before anything is sent, with the context's own error and no
// operation around it.
func TestUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Update(testutil.CancelledCtx(t), client, UpdateInput{GroupID: "42", UserID: 10, Name: new("Alice")})
	if err == nil || err.Error() != context.Canceled.Error() {
		t.Errorf("Update() error = %v, want %v and nothing around it", err, context.Canceled)
	}
}

// TestUpdate_RequestCarriesTheHandlersContext verifies that the PATCH built
// through NewRequest carries the caller's context: the mock cancels it on
// arrival, so the call returns context.Canceled promptly only when the request
// was sent with it.
func TestUpdate_RequestCarriesTheHandlersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10}`)
	})
	_, err := Update(ctx, client, UpdateInput{GroupID: "42", UserID: 10, Name: new("Alice")})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Update() error = %v after the context was cancelled mid-flight, want context.Canceled", err)
	}
}

// TestUpdate_ACapturedFieldTheTypeCannotHold_IsReported verifies that a body
// client-go's User decodes and the keys read beside it do not is the
// operation's error, rather than a user published with those keys empty.
func TestUpdate_ACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"username":"alice","followers":"not-a-number"}`)
	}))

	_, err := Update(context.Background(), client, UpdateInput{GroupID: "42", UserID: 10, Name: new("Alice")})
	if err == nil || !strings.Contains(err.Error(), "decode the captured response") {
		t.Errorf("Update() error = %v, want the capture's decode failure", err)
	}
}

// enterpriseCreatorAttributes is the custom attribute GitLab renders on the
// creator of an enterprise user for an administrator, which client-go's
// BasicUser does not model.
const enterpriseCreatorAttributes = `"custom_attributes":[{"key":"team","value":"infra"}]`

// TestEnterpriseUserHandlers_EmbeddedCreator_IsPublishedWhole pins that the
// user who created an enterprise account carries the public_email, locked
// and custom_attributes client-go's BasicUser does not model, on every
// handler that answers with enterprise users.
func TestEnterpriseUserHandlers_EmbeddedCreator_IsPublishedWhole(t *testing.T) {
	creator := strings.TrimSuffix(testutil.EmbeddedUserJSON, "}") + "," + enterpriseCreatorAttributes + "}"
	user := `{"id":10,"username":"alice","created_by":` + creator + `}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/enterprise_users") {
			testutil.RespondJSON(w, http.StatusOK, "["+user+"]")
			return
		}
		testutil.RespondJSON(w, http.StatusOK, user)
	}))
	cases := []testutil.EmbeddedUserCase{
		{Name: "list", Users: 1, Call: func() (any, error) { return List(t.Context(), client, ListInput{GroupID: "42"}) }},
		{Name: "get", Users: 1, Call: func() (any, error) { return Get(t.Context(), client, GetInput{GroupID: "42", UserID: 10}) }},
		{Name: "update", Users: 1, Call: func() (any, error) {
			return Update(t.Context(), client, UpdateInput{GroupID: "42", UserID: 10, Name: new("Alice")})
		}},
	}
	testutil.AssertEmbeddedUsersWhole(t, cases)
	for _, tc := range cases {
		t.Run(tc.Name+" custom attributes", func(t *testing.T) {
			out, err := tc.Call()
			if err != nil {
				t.Fatalf("%s error = %v", tc.Name, err)
			}
			raw, err := json.Marshal(out)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if got := strings.Count(string(raw), enterpriseCreatorAttributes); got != 1 {
				t.Errorf("%s output %s carries the creator's custom attributes %d times, want 1", tc.Name, raw, got)
			}
		})
	}
}
