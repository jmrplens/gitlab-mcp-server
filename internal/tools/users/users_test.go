// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// users_test.go contains unit tests for GitLab user operations.
package users

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/events"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// errExpAPIFailure identifies the err exp API failure constant used by this package.
	errExpAPIFailure = "expected error for API failure, got nil"
	// pathCurrentUser identifies the path current user constant used by this package.
	pathCurrentUser = "/api/v4/user"
	// pathListUsers identifies the path list users constant used by this package.
	pathListUsers = "/api/v4/users"
	// pathGetUser identifies the path get user constant used by this package.
	pathGetUser = "/api/v4/users/42"
	// pathGetUserStatus identifies the path get user status constant used by this package.
	pathGetUserStatus = "/api/v4/users/42/status"
	// pathSetUserStatus identifies the path set user status constant used by this package.
	pathSetUserStatus = "/api/v4/user/status"
	// pathListSSHKeys identifies the path list SSH keys constant used by this package.
	pathListSSHKeys = "/api/v4/user/keys"
	// pathListEmails identifies the path list emails constant used by this package.
	pathListEmails = "/api/v4/user/emails"
	// pathContribEvents identifies the path contrib events constant used by this package.
	pathContribEvents = "/api/v4/users/42/events"
	// pathAssociationsCount identifies the path associations count constant used by this package.
	pathAssociationsCount = "/api/v4/users/42/associations_count"
)

// TestCurrent_Success verifies Current when success.
func TestCurrent_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathCurrentUser {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":1,
				"username":"testuser",
				"email":"test@example.com",
				"name":"Test User",
				"state":"active",
				"web_url":"https://gitlab.example.com/testuser",
				"avatar_url":"https://gitlab.example.com/uploads/-/system/user/avatar/1/avatar.png",
				"is_admin":false,
				"bio":"Go developer"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Current(context.Background(), client, CurrentInput{})
	if err != nil {
		t.Fatalf("Current() unexpected error: %v", err)
	}
	if out.ID != 1 {
		t.Errorf("out.ID = %d, want 1", out.ID)
	}
	if out.Username != "testuser" {
		t.Errorf("out.Username = %q, want %q", out.Username, "testuser")
	}
	if out.Email != "test@example.com" {
		t.Errorf("out.Email = %q, want %q", out.Email, "test@example.com")
	}
	if out.State != "active" {
		t.Errorf("out.State = %q, want %q", out.State, "active")
	}
	if out.IsAdmin {
		t.Error("out.IsAdmin = true, want false")
	}
	if out.Bio != "Go developer" {
		t.Errorf("out.Bio = %q, want %q", out.Bio, "Go developer")
	}
}

// TestCurrent_APIError verifies Current when API error.
func TestCurrent_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnauthorized, `{"message":"401 Unauthorized"}`)
	}))

	_, err := Current(context.Background(), client, CurrentInput{})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// TestCurrent_CancelledContext verifies Current when cancelled context.
func TestCurrent_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := Current(ctx, client, CurrentInput{})
	assertEndedBeforeRequest(t, err)
}

// List Users.

// TestList_UsersSuccess verifies List when users success.
func TestList_UsersSuccess(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathListUsers {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"id":1,"username":"alice","name":"Alice","email":"alice@example.com","state":"active"},
				{"id":2,"username":"bob","name":"Bob","email":"bob@example.com","state":"active"}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{Search: "a"})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Users) != 2 {
		t.Fatalf("got %d users, want 2", len(out.Users))
	}
	if out.Users[0].Username != "alice" {
		t.Errorf("Users[0].Username = %q, want %q", out.Users[0].Username, "alice")
	}
}

// TestList_UsersPairsTheCapturedKeysByPosition verifies a page of users takes
// one captured extra per row in order, so the second user's profile keys are
// not read onto the first. GET /users presents UserBasic, which carries none of
// them, but the reader is the same one every route here uses and the pairing is
// what a list can get wrong.
func TestList_UsersPairsTheCapturedKeysByPosition(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathListUsers {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"id":1,"username":"alice","pronouns":"she/her","followers":5},
				{"id":2,"username":"bob"}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{})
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

// TestList_UsersACapturedFieldTheTypeCannotHold_IsReported verifies a list body
// that decodes for the SDK and not for the keys read beside it is the
// operation's error rather than a page of users with those keys empty.
func TestList_UsersACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"username":"alice","following":"not-a-number"}]`)
	}))

	_, err := List(context.Background(), client, ListInput{})
	if err == nil || !strings.Contains(err.Error(), "decode the captured response") {
		t.Errorf("List() error = %v, want the capture's decode failure", err)
	}
}

// TestGet_UserReadsTheProfileKeysAndTheFollowCounts verifies GET /users/:id,
// which presents UserProfile, carries the profile keys client-go's User models
// since v3.47.0, and the rendered bio and the three follow counts, none of
// which it models, to a caller allowed to read the profile.
func TestGet_UserReadsTheProfileKeysAndTheFollowCounts(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGetUser {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":42,"username":"testuser","bio_html":"<p>Developer</p>","discord":"jdoe#1",
				"github":"jdoe","work_information":"Org","pronouns":"she/her","local_time":"2:30 PM",
				"commit_email":"c@example.com","preferred_language":"en",
				"followers":12,"following":34,"is_followed":true
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{UserID: 42})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.BioHTML != "<p>Developer</p>" || out.Discord != "jdoe#1" || out.GitHub != "jdoe" {
		t.Errorf("out = %+v, want the rendered bio and the two account names", out)
	}
	if out.WorkInformation != "Org" || out.Pronouns != "she/her" || out.LocalTime != "2:30 PM" ||
		out.CommitEmail != "c@example.com" || out.PreferredLanguage != "en" {
		t.Errorf("out = %+v, want the five profile keys", out)
	}
	if out.Followers == nil || *out.Followers != 12 || out.Following == nil || *out.Following != 34 {
		t.Errorf("counts = %v/%v, want 12 and 34", out.Followers, out.Following)
	}
	if out.IsFollowed == nil || !*out.IsFollowed {
		t.Errorf("IsFollowed = %v, want true", out.IsFollowed)
	}
}

// TestGet_UserOnAProfileTheCallerMayNotReadSendsNoCounts is the other side of
// the Ability.allowed?(:read_user_profile) condition: GitLab exposes none of
// the three, and the output must leave them absent rather than report a user
// with no followers.
func TestGet_UserOnAProfileTheCallerMayNotReadSendsNoCounts(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGetUser {
			testutil.RespondJSON(w, http.StatusOK, `{"id":42,"username":"testuser","pronouns":"she/her"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{UserID: 42})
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

// TestGet_UserReadsWhatOnlyAnAdministratorIsSent verifies the four keys
// UserDetailsWithAdmin adds to GET /users/:id for an administrator or an
// auditor, none of which client-go's User models: the highest role and the
// sign-in count of any build, and the plan and the trial flag of the personal
// namespace, which an Enterprise Edition alone sends. A zero or a false GitLab
// sent is published, and a key it did not send, or sent as null, is absent:
// a role of 0 is no access, and no role at all is a caller who may not see it.
func TestGet_UserReadsWhatOnlyAnAdministratorIsSent(t *testing.T) {
	cases := []struct {
		name string
		sent string
		want map[string]any
	}{
		{
			name: "a user of an Enterprise Edition", sent: `,"highest_role":50,"sign_in_count":12,"plan":"ultimate","trial":true`,
			want: map[string]any{"highest_role": float64(50), "sign_in_count": float64(12), "plan": "ultimate", "trial": true},
		},
		{
			name: "zeros GitLab sent", sent: `,"highest_role":0,"sign_in_count":0,"plan":null,"trial":false`,
			want: map[string]any{"highest_role": float64(0), "sign_in_count": float64(0), "trial": false},
		},
		{name: "Community Edition", sent: `,"highest_role":30,"sign_in_count":1`, want: map[string]any{"highest_role": float64(30), "sign_in_count": float64(1)}},
		{name: "a caller who is no administrator", want: map[string]any{}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == pathGetUser {
					testutil.RespondJSON(w, http.StatusOK, `{"id":42,"username":"testuser"`+testCase.sent+`}`)
					return
				}
				http.NotFound(w, r)
			}))

			out, err := Get(t.Context(), client, GetInput{UserID: 42})
			if err != nil {
				t.Fatalf("Get() unexpected error: %v", err)
			}
			encoded, err := json.Marshal(out)
			if err != nil {
				t.Fatalf("encoding the output: %v", err)
			}
			var published map[string]any
			if err = json.Unmarshal(encoded, &published); err != nil {
				t.Fatalf("decoding the published output: %v", err)
			}
			for _, key := range []string{"highest_role", "sign_in_count", "plan", "trial"} {
				got, sent := published[key]
				want, wanted := testCase.want[key]
				if sent != wanted || got != want {
					t.Errorf("%s = %v (published %t), want %v (published %t)", key, got, sent, want, wanted)
				}
			}
		})
	}
}

// TestGet_UserReadsTheProvisioningProject verifies provisioned_by_project_id,
// which lib/api/entities/user_with_admin.rb exposes to an administrator with
// no license and client-go's User does not model, reaches the output when
// GitLab sends a project, and stays absent both when it sends null (no project
// provisioned the user) and when it sends no key (a caller who is not an
// administrator, or a release before the key).
func TestGet_UserReadsTheProvisioningProject(t *testing.T) {
	provisioned := int64(55)
	cases := []struct {
		name string
		body string
		want *int64
	}{
		{name: "a project provisioned the user", body: `{"id":42,"username":"testuser","provisioned_by_project_id":55}`, want: &provisioned},
		{name: "no project provisioned the user", body: `{"id":42,"username":"testuser","provisioned_by_project_id":null}`},
		{name: "the key was not sent", body: `{"id":42,"username":"testuser"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == pathGetUser {
					testutil.RespondJSON(w, http.StatusOK, tc.body)
					return
				}
				http.NotFound(w, r)
			}))

			out, err := Get(context.Background(), client, GetInput{UserID: 42})
			if err != nil {
				t.Fatalf("Get() unexpected error: %v", err)
			}
			switch {
			case tc.want == nil && out.ProvisionedByProjectID != nil:
				t.Errorf("ProvisionedByProjectID = %d, want absent", *out.ProvisionedByProjectID)
			case tc.want != nil && (out.ProvisionedByProjectID == nil || *out.ProvisionedByProjectID != *tc.want):
				t.Errorf("ProvisionedByProjectID = %v, want %d", out.ProvisionedByProjectID, *tc.want)
			}
		})
	}
}

// TestList_UsersPairsTheProvisioningProjectByPosition verifies an
// administrator's list, where every row is a UserWithAdmin, carries each
// user's own provisioning project rather than the first row's.
func TestList_UsersPairsTheProvisioningProjectByPosition(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathListUsers {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"id":1,"username":"alice","provisioned_by_project_id":null},
				{"id":2,"username":"bot","provisioned_by_project_id":77}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Users) != 2 {
		t.Fatalf("got %d users, want 2", len(out.Users))
	}
	if out.Users[0].ProvisionedByProjectID != nil {
		t.Errorf("Users[0].ProvisionedByProjectID = %d, want absent", *out.Users[0].ProvisionedByProjectID)
	}
	if got := out.Users[1].ProvisionedByProjectID; got == nil || *got != 77 {
		t.Errorf("Users[1].ProvisionedByProjectID = %v, want 77", got)
	}
}

// TestList_UsersAPIError verifies List when users API error.
func TestList_UsersAPIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// Get User.

// TestGet_UserSuccess verifies Get when user success.
func TestGet_UserSuccess(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGetUser {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":42,
				"username":"testuser",
				"name":"Test User",
				"email":"test@example.com",
				"state":"active",
				"bio":"Developer",
				"scim_identities":[{"extern_uid":"scim-user-42","group_id":7,"active":true}]
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{UserID: 42})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.ID != 42 {
		t.Errorf("out.ID = %d, want 42", out.ID)
	}
	if out.Bio != "Developer" {
		t.Errorf("out.Bio = %q, want %q", out.Bio, "Developer")
	}
	if len(out.SCIMIdentities) != 1 {
		t.Fatalf("got %d SCIM identities, want 1", len(out.SCIMIdentities))
	}
	if out.SCIMIdentities[0].ExternUID != "scim-user-42" {
		t.Errorf("SCIMIdentities[0].ExternUID = %q, want %q", out.SCIMIdentities[0].ExternUID, "scim-user-42")
	}
	if out.SCIMIdentities[0].GroupID != 7 {
		t.Errorf("SCIMIdentities[0].GroupID = %d, want 7", out.SCIMIdentities[0].GroupID)
	}
	if !out.SCIMIdentities[0].Active {
		t.Error("SCIMIdentities[0].Active = false, want true")
	}
}

// TestGet_UserValidation verifies Get when user validation.
func TestGet_UserValidation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := Get(context.Background(), client, GetInput{})
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
}

// TestGet_UserAPIError verifies Get when user API error.
func TestGet_UserAPIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := Get(context.Background(), client, GetInput{UserID: 999})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// TestGet_UserWithCustomAttributesReachesTheQuery verifies that the optional
// admin flag is asked of GitLab and that an unset one is not invented. The
// response is the fixture's own either way, so the query the handler built is
// the only place the answer can be read.
func TestGet_UserWithCustomAttributesReachesTheQuery(t *testing.T) {
	yes := true

	tests := []struct {
		name  string
		input GetInput
		want  url.Values
	}{
		{"asked", GetInput{UserID: 42, WithCustomAttributes: &yes}, url.Values{"with_custom_attributes": {"true"}}},
		{"not asked", GetInput{UserID: 42}, url.Values{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got capturedRequest
			client := testutil.NewTestClient(t, recordRequest(t, pathGetUser, &got, http.StatusOK, userJSON))

			if _, err := Get(context.Background(), client, tt.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			assertSent(t, "get query", got.query, tt.want)
		})
	}
}

// userFlags is the block of ten booleans the user converter copies across
// in a row. A flag has only two values, so a fixture that sets more than one
// cannot tell them apart and a converter reading the wrong neighbor looks
// correct: measured here, swapping can_create_project with can_create_group
// left the whole suite green. Reading the block into one comparable value is
// what lets a case drive one flag and assert the other nine stayed false.
type userFlags struct {
	IsAdmin          bool
	IsAuditor        bool
	Bot              bool
	TwoFactorEnabled bool
	External         bool
	Locked           bool
	PrivateProfile   bool
	CanCreateProject bool
	CanCreateGroup   bool
	UsingLicenseSeat bool
}

func flagsOf(out Output) userFlags {
	return userFlags{
		IsAdmin:          out.IsAdmin,
		IsAuditor:        out.IsAuditor != nil && *out.IsAuditor,
		Bot:              out.Bot,
		TwoFactorEnabled: out.TwoFactorEnabled,
		External:         out.External,
		Locked:           out.Locked,
		PrivateProfile:   out.PrivateProfile,
		CanCreateProject: out.CanCreateProject,
		CanCreateGroup:   out.CanCreateGroup,
		UsingLicenseSeat: out.UsingLicenseSeat != nil && *out.UsingLicenseSeat,
	}
}

// TestGet_UserKeysOnlyAnEnterpriseEditionSends_AreAbsentUnlessSent verifies
// the auditor flag, which GitLab sends where the license carries auditor users,
// and the license seat flag, which it sends on an Enterprise Edition, both to an
// administrator alone: each says what GitLab answered, a false one included,
// and an answer without it states nothing, since false would claim a fact about
// the user nobody gave.
func TestGet_UserKeysOnlyAnEnterpriseEditionSends_AreAbsentUnlessSent(t *testing.T) {
	cases := []struct {
		name string
		body string
		want map[string]any
	}{
		{name: "neither sent", body: `{"id":42}`, want: map[string]any{}},
		{name: "both sent false", body: `{"id":42,"is_auditor":false,"using_license_seat":false}`, want: map[string]any{"is_auditor": false, "using_license_seat": false}},
		{name: "no license, administrator", body: `{"id":42,"using_license_seat":true}`, want: map[string]any{"using_license_seat": true}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, testCase.body)
			}))

			out, err := Get(context.Background(), client, GetInput{UserID: 42})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			encoded, err := json.Marshal(out)
			if err != nil {
				t.Fatalf("encoding the output: %v", err)
			}
			var published map[string]any
			if err = json.Unmarshal(encoded, &published); err != nil {
				t.Fatalf("decoding the output: %v", err)
			}
			for _, key := range []string{"is_auditor", "using_license_seat"} {
				got, present := published[key]
				want, sent := testCase.want[key]
				if present != sent || got != want {
					t.Errorf("published %s = %v (present: %t), want %v (present: %t)", key, got, present, want, sent)
				}
			}
		})
	}
}

// TestGet_UserEachFlagIsReadFromItsOwnKey drives one flag at a time, which is
// also what GitLab really answers for most users, and compares the whole block
// against one with only that field set. Every other flag staying false is the
// assertion that matters: it is what distinguishes ten fields that all carry
// the same two values. can_create_organization is driven too and sets none of
// them: client-go models it and no user entity sends it, so it is not
// published, and a converter reading it into a neighbor would show here.
func TestGet_UserEachFlagIsReadFromItsOwnKey(t *testing.T) {
	tests := []struct {
		key  string
		want userFlags
	}{
		{"is_admin", userFlags{IsAdmin: true}},
		{"is_auditor", userFlags{IsAuditor: true}},
		{"bot", userFlags{Bot: true}},
		{"two_factor_enabled", userFlags{TwoFactorEnabled: true}},
		{"external", userFlags{External: true}},
		{"locked", userFlags{Locked: true}},
		{"private_profile", userFlags{PrivateProfile: true}},
		{"can_create_project", userFlags{CanCreateProject: true}},
		{"can_create_group", userFlags{CanCreateGroup: true}},
		{"can_create_organization", userFlags{}},
		{"using_license_seat", userFlags{UsingLicenseSeat: true}},
	}

	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			body := fmt.Sprintf(`{"id":42,"username":"testuser",%q:true}`, tt.key)
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == pathGetUser {
					testutil.RespondJSON(w, http.StatusOK, body)
					return
				}
				http.NotFound(w, r)
			}))

			out, err := Get(context.Background(), client, GetInput{UserID: 42})
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if got := flagsOf(out); got != tt.want {
				t.Errorf("flags = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestList_UsersEachFilterReachesTheQuery drives one filter at a time and
// compares the whole query. The list builder assigns two dozen fields in a
// row with no branch in it, so no mutation gate can see a filter assigned from
// the wrong input; a case per filter, each with a value of its own, can.
func TestList_UsersEachFilterReachesTheQuery(t *testing.T) {
	yes := true

	tests := []struct {
		name  string
		input ListInput
		want  url.Values
	}{
		{"search", ListInput{Search: "alice"}, url.Values{"search": {"alice"}}},
		{"username", ListInput{Username: "bob"}, url.Values{"username": {"bob"}}},
		{"active", ListInput{Active: &yes}, url.Values{"active": {"true"}}},
		{"blocked", ListInput{Blocked: &yes}, url.Values{"blocked": {"true"}}},
		{"external", ListInput{External: &yes}, url.Values{"external": {"true"}}},
		{"admins", ListInput{Admins: &yes}, url.Values{"admins": {"true"}}},
		{"humans", ListInput{Humans: &yes}, url.Values{"humans": {"true"}}},
		{"exclude_active", ListInput{ExcludeActive: &yes}, url.Values{"exclude_active": {"true"}}},
		{"exclude_external", ListInput{ExcludeExternal: &yes}, url.Values{"exclude_external": {"true"}}},
		{"exclude_humans", ListInput{ExcludeHumans: &yes}, url.Values{"exclude_humans": {"true"}}},
		{"exclude_internal", ListInput{ExcludeInternal: &yes}, url.Values{"exclude_internal": {"true"}}},
		{"skip_ldap", ListInput{SkipLDAP: &yes}, url.Values{"skip_ldap": {"true"}}},
		{"auditors", ListInput{Auditors: &yes}, url.Values{"auditors": {"true"}}},
		{"without_projects", ListInput{WithoutProjects: &yes}, url.Values{"without_projects": {"true"}}},
		{"without_project_bots", ListInput{WithoutProjectBots: &yes}, url.Values{"without_project_bots": {"true"}}},
		{"with_custom_attributes", ListInput{WithCustomAttributes: &yes}, url.Values{"with_custom_attributes": {"true"}}},
		{"custom_attributes", ListInput{CustomAttributes: map[string]string{"team": "core"}}, url.Values{"custom_attributes[team]": {"core"}}},
		{"two_factor", ListInput{TwoFactor: "enabled"}, url.Values{"two_factor": {"enabled"}}},
		{"extern_uid", ListInput{ExternUID: "extern-uid"}, url.Values{"extern_uid": {"extern-uid"}}},
		{"provider", ListInput{Provider: "ldapmain"}, url.Values{"provider": {"ldapmain"}}},
		{"public_email", ListInput{PublicEmail: "public@x.test"}, url.Values{"public_email": {"public@x.test"}}},
		{"created_after", ListInput{CreatedAfter: "2026-01-02T03:04:05Z"}, url.Values{"created_after": {"2026-01-02T03:04:05Z"}}},
		{"created_before", ListInput{CreatedBefore: "2026-02-03T04:05:06Z"}, url.Values{"created_before": {"2026-02-03T04:05:06Z"}}},
		{"order_by", ListInput{OrderBy: "created_at"}, url.Values{"order_by": {"created_at"}}},
		{"sort", ListInput{Sort: "desc"}, url.Values{"sort": {"desc"}}},
		{"nothing", ListInput{}, url.Values{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got capturedRequest
			client := testutil.NewTestClient(t, recordRequest(t, pathListUsers, &got, http.StatusOK, `[`+userJSON+`]`))

			if _, err := List(context.Background(), client, tt.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			assertSent(t, "list query", got.query, tt.want)
		})
	}
}

// TestList_UsersAnUnparsableDate_IsRefused verifies that a created_after the
// handler cannot read refuses the call, naming it, before any request. It
// used to be dropped and the list answered every user the range was meant to
// leave out (issue 1308).
func TestList_UsersAnUnparsableDate_IsRefused(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := List(context.Background(), client, ListInput{CreatedAfter: "not-a-date"})
	if err == nil || !strings.Contains(err.Error(), "created_after must be") {
		t.Fatalf("List() error = %v, want the refusal of created_after", err)
	}
}

// TestSetUserStatus_EachOptionReachesTheRequest drives one status field at a
// time and compares the whole body. An update sends only what the caller asked
// to change, so the body is exactly that key: a builder that wrote the message
// into the emoji is visible here and is not when all four are set at once.
func TestSetUserStatus_EachOptionReachesTheRequest(t *testing.T) {
	tests := []struct {
		name  string
		input SetStatusInput
		want  map[string]any
	}{
		{"emoji", SetStatusInput{Emoji: new("coffee")}, map[string]any{"emoji": "coffee"}},
		{"message", SetStatusInput{Message: new("reviewing")}, map[string]any{"message": "reviewing"}},
		// An empty emoji or message is the caller setting none, sent as such
		// rather than left to PUT /user/status replacing what is missing.
		{"emoji emptied", SetStatusInput{Emoji: new("")}, map[string]any{"emoji": ""}},
		{"message emptied", SetStatusInput{Message: new("")}, map[string]any{"message": ""}},
		{"availability", SetStatusInput{Availability: "busy"}, map[string]any{"availability": "busy"}},
		{"clear_status_after", SetStatusInput{ClearStatusAfter: "3_hours"}, map[string]any{"clear_status_after": "3_hours"}},
		{"nothing", SetStatusInput{}, map[string]any{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got capturedRequest
			client := testutil.NewTestClient(t, recordRequest(t, pathSetUserStatus, &got, http.StatusOK,
				`{"emoji":"coffee","message":"reviewing","availability":"busy"}`))

			if _, err := SetStatus(context.Background(), client, tt.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			assertSent(t, "set status body", got.body, tt.want)
		})
	}
}

// TestToSCIMIdentityOutputs_MixedInputs_ReturnsExpectedSlices verifies SCIM
// identity conversion handles valid, empty, and nil-only slices consistently
// for omitempty output.
func TestToSCIMIdentityOutputs_MixedInputs_ReturnsExpectedSlices(t *testing.T) {
	tests := []struct {
		name       string
		identities []*gl.SCIMIdentity
		want       []SCIMIdentityOutput
	}{
		{
			name:       "nil slice",
			identities: nil,
			want:       nil,
		},
		{
			name:       "empty slice",
			identities: []*gl.SCIMIdentity{},
			want:       nil,
		},
		{
			name:       "nil only",
			identities: []*gl.SCIMIdentity{nil},
			want:       nil,
		},
		{
			name: "filters nil identities",
			identities: []*gl.SCIMIdentity{
				nil,
				{ExternUID: "scim-user-42", GroupID: 7, Active: true},
			},
			want: []SCIMIdentityOutput{{ExternUID: "scim-user-42", GroupID: 7, Active: true}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toSCIMIdentityOutputs(tt.identities)
			if tt.want == nil {
				if got != nil {
					t.Fatalf("got non-nil identities %+v, want nil", got)
				}
				return
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %d identities, want %d", len(got), len(tt.want))
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("identity[%d] = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// Get User Status.

// TestGet_UserStatusSuccess verifies Get when user status success.
func TestGet_UserStatusSuccess(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGetUserStatus {
			testutil.RespondJSON(w, http.StatusOK, `{
				"emoji":"coffee","message":"Working","availability":"busy"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetStatus(context.Background(), client, GetStatusInput{UserID: "42"})
	if err != nil {
		t.Fatalf("GetStatus() unexpected error: %v", err)
	}
	if out.Emoji != "coffee" {
		t.Errorf("out.Emoji = %q, want %q", out.Emoji, "coffee")
	}
	if out.Message != "Working" {
		t.Errorf("out.Message = %q, want %q", out.Message, "Working")
	}
	if out.Availability != "busy" {
		t.Errorf("out.Availability = %q, want %q", out.Availability, "busy")
	}
}

// TestGet_UserStatusValidation verifies that GetStatus refuses an empty
// user_id before any request.
func TestGet_UserStatusValidation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := GetStatus(context.Background(), client, GetStatusInput{})
	if err == nil || !strings.Contains(err.Error(), "user_id is required") {
		t.Fatalf("error = %v, want the refusal of a missing user_id", err)
	}
}

// userIdentifierCases are the spellings of one user that user_id takes on the
// three routes GitLab resolves by the ID or the username of a user (GET
// /users/:id/events, /users/:user_id/status and /users/:user_id/keys), each
// with the path segment GitLab receives for it: a JSON number decodes to the
// ID, client-go's UserID drops the @ GitLab shows before a username, and a dot
// client-go escapes as %2E arrives as a dot, which the client's transport
// restores because some proxies refuse the escaped form.
var userIdentifierCases = []struct {
	name    string
	userID  any
	segment string
}{
	{name: "a JSON number", userID: 42, segment: "42"},
	{name: "an ID as a string", userID: "42", segment: "42"},
	{name: "a username", userID: "jdoe", segment: "jdoe"},
	{name: "a username after an @", userID: "@jdoe", segment: "jdoe"},
	{name: "a username with a dot", userID: "jane.doe", segment: "jane.doe"},
}

// assertUserIdentifierReachesThePath decodes each of userIdentifierCases as a
// call's arguments are decoded, hands it to handler, and compares the escaped
// path the mock received with the user's route ending in suffix. user_id was
// an integer alone on all three routes, so a caller who knew only the username
// had to look the ID up first (issue 1602); a handler that reads it as a
// number again fails the decode of the username, and one that hands client-go
// anything but what the caller wrote names another user.
func assertUserIdentifierReachesThePath[In, Out any](t *testing.T, handler func(context.Context, *gitlabclient.Client, In) (Out, error), suffix, answer string) {
	t.Helper()
	for _, tc := range userIdentifierCases {
		t.Run(tc.name, func(t *testing.T) {
			var path string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path = r.URL.EscapedPath()
				testutil.RespondJSON(w, http.StatusOK, answer)
			}))
			input, err := toolutil.UnmarshalParams[In](map[string]any{"user_id": tc.userID})
			if err != nil {
				t.Fatalf("decode user_id %v: %v", tc.userID, err)
			}
			if _, err = handler(t.Context(), client, input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if want := "/api/v4/users/" + tc.segment + suffix; path != want {
				t.Errorf("user_id %#v reached path %q, want %q", tc.userID, path, want)
			}
		})
	}
}

// TestGetStatus_IDOrUsername_NamesTheUserInThePath verifies that user_id
// takes the ID or the username of the user, as GET /users/:user_id/status
// does, and reaches the path as the caller wrote it.
func TestGetStatus_IDOrUsername_NamesTheUserInThePath(t *testing.T) {
	assertUserIdentifierReachesThePath(t, GetStatus, "/status", `{"emoji":"coffee"}`)
}

// Set User Status.

// TestSetUserStatus_Success verifies SetUserStatus when success.
func TestSetUserStatus_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathSetUserStatus {
			testutil.RespondJSON(w, http.StatusOK, `{
				"emoji":"coffee","message":"On break","availability":"busy"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := SetStatus(context.Background(), client, SetStatusInput{
		Emoji:        new("coffee"),
		Message:      new("On break"),
		Availability: "busy",
	})
	if err != nil {
		t.Fatalf("SetStatus() unexpected error: %v", err)
	}
	if out.Emoji != "coffee" {
		t.Errorf("out.Emoji = %q, want %q", out.Emoji, "coffee")
	}
	if out.Message != "On break" {
		t.Errorf("out.Message = %q, want %q", out.Message, "On break")
	}
}

// TestSetUserStatus_APIError verifies SetUserStatus when API error.
func TestSetUserStatus_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := SetStatus(context.Background(), client, SetStatusInput{Emoji: new("x")})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// List SSH Keys.

// TestListSSHKeys_Success verifies ListSSHKeys when success.
func TestListSSHKeys_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathListSSHKeys {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"id":1,"title":"Work Laptop","key":"ssh-ed25519 AAAA...","usage_type":"auth_and_signing","created_at":"2026-01-01T00:00:00Z"},
				{"id":2,"title":"Personal","key":"ssh-rsa AAAA...","usage_type":"auth","created_at":"2026-06-01T00:00:00Z"}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{})
	if err != nil {
		t.Fatalf("ListSSHKeys() unexpected error: %v", err)
	}
	if len(out.Keys) != 2 {
		t.Fatalf("got %d keys, want 2", len(out.Keys))
	}
	if out.Keys[0].Title != "Work Laptop" {
		t.Errorf("Keys[0].Title = %q, want %q", out.Keys[0].Title, "Work Laptop")
	}
}

// TestListSSHKeys_APIError verifies ListSSHKeys when API error.
func TestListSSHKeys_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnauthorized, `{"message":"401 Unauthorized"}`)
	}))

	_, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// List Emails.

// TestListEmails_Success verifies ListEmails when success.
func TestListEmails_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathListEmails {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"id":1,"email":"primary@example.com","confirmed_at":"2026-01-01T00:00:00Z"},
				{"id":2,"email":"secondary@example.com"}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListEmails(context.Background(), client, ListEmailsInput{})
	if err != nil {
		t.Fatalf("ListEmails() unexpected error: %v", err)
	}
	if len(out.Emails) != 2 {
		t.Fatalf("got %d emails, want 2", len(out.Emails))
	}
	if out.Emails[0].Email != "primary@example.com" {
		t.Errorf("Emails[0].Email = %q, want %q", out.Emails[0].Email, "primary@example.com")
	}
	if out.Emails[1].ConfirmedAt != "" {
		t.Errorf("Emails[1].ConfirmedAt = %q, want empty", out.Emails[1].ConfirmedAt)
	}
}

// TestListEmails_PageAndPerPage_ReachTheRequest holds that the page a caller
// asks for is the page GitLab is asked for. client-go's ListEmails takes no
// options struct, so until the input carried page and per_page this action
// could only ever read GitLab's first page.
func TestListEmails_PageAndPerPage_ReachTheRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestMethod(t, r, http.MethodGet)
		testutil.AssertRequestPath(t, r, pathListEmails)
		testutil.AssertQueryParam(t, r, "page", "2")
		testutil.AssertQueryParam(t, r, "per_page", "1")
		testutil.RespondJSON(w, http.StatusOK, `[{"id":2,"email":"secondary@example.com"}]`)
	}))

	out, err := ListEmails(context.Background(), client, ListEmailsInput{Page: 2, PerPage: 1})
	if err != nil {
		t.Fatalf("ListEmails() unexpected error: %v", err)
	}
	if len(out.Emails) != 1 || out.Emails[0].ID != 2 {
		t.Errorf("emails = %+v, want the one address of page 2", out.Emails)
	}
}

// TestListEmails_NextPageHeader_PublishesThePaginationBlock holds that the
// page GitLab answers is published as a page, so a caller holding the first
// page can tell a second exists and which to ask for.
func TestListEmails_NextPageHeader_PublishesThePaginationBlock(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestPath(t, r, pathListEmails)
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"email":"primary@example.com"}]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "1", Total: "2", TotalPages: "2", NextPage: "2"})
	}))

	out, err := ListEmails(context.Background(), client, ListEmailsInput{})
	if err != nil {
		t.Fatalf("ListEmails() unexpected error: %v", err)
	}
	want := toolutil.PaginationOutput{Page: 1, PerPage: 1, TotalItems: 2, TotalPages: 2, NextPage: 2, HasMore: true}
	if out.Pagination != want {
		t.Errorf("pagination = %+v, want %+v", out.Pagination, want)
	}
}

// TestListEmails_APIError verifies ListEmails when API error.
func TestListEmails_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnauthorized, `{"message":"401 Unauthorized"}`)
	}))

	_, err := ListEmails(context.Background(), client, ListEmailsInput{})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// Contribution Events.

// TestListContributionEvents_Success verifies ListContributionEvents when success.
func TestListContributionEvents_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathContribEvents {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"id":100,"project_id":10,"action_name":"pushed","target_type":"Project","target_title":"main","created_at":"2026-06-01T12:00:00Z"},
				{"id":101,"project_id":10,"action_name":"commented","target_type":"Issue","target_title":"Fix bug","created_at":"2026-06-02T14:00:00Z"}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListContributionEvents(context.Background(), client, ListContributionEventsInput{UserID: "42"})
	if err != nil {
		t.Fatalf("ListContributionEvents() unexpected error: %v", err)
	}
	if len(out.Events) != 2 {
		t.Fatalf("got %d events, want 2", len(out.Events))
	}
	if out.Events[0].ActionName != "pushed" {
		t.Errorf("Events[0].ActionName = %q, want %q", out.Events[0].ActionName, "pushed")
	}
}

// TestListContributionEvents_Validation verifies that ListContributionEvents
// refuses an empty user_id before any request.
func TestListContributionEvents_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := ListContributionEvents(context.Background(), client, ListContributionEventsInput{})
	if err == nil || !strings.Contains(err.Error(), "user_id is required") {
		t.Fatalf("error = %v, want the refusal of a missing user_id", err)
	}
}

// TestListContributionEvents_IDOrUsername_NamesTheUserInThePath verifies that
// user_id takes the ID or the username of the user, as GET /users/:id/events
// does, and reaches the path as the caller wrote it.
func TestListContributionEvents_IDOrUsername_NamesTheUserInThePath(t *testing.T) {
	assertUserIdentifierReachesThePath(t, ListContributionEvents, "/events", `[]`)
}

// TestListContributionEvents_UnknownAction_RefusedBeforeTheRequest verifies
// that an action outside the set GitLab filters on is refused before any
// request, as the two listings of the events package refuse it: GitLab would
// ignore the filter and answer with every event of the user. The mock fails
// the test if a request reaches it.
func TestListContributionEvents_UnknownAction_RefusedBeforeTheRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := ListContributionEvents(t.Context(), client, ListContributionEventsInput{UserID: "42", Action: "approve"})
	if err == nil {
		t.Fatal("error = nil, want the refusal of action approve")
	}
	for _, want := range []string{"list_contribution_events:", `invalid action "approve"`, "transferred"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want it to contain %q", err, want)
			}
		})
	}
}

// TestListContributionEvents_APIError verifies ListContributionEvents when API error.
func TestListContributionEvents_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := ListContributionEvents(context.Background(), client, ListContributionEventsInput{UserID: "999"})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// TestListContributionEvents_UndecodableCapture_IsAnError verifies an answer
// client-go decodes and the captured read of the keys it does not model
// cannot (a ref_count that is no number) is refused with the operation's
// name, rather than published with the keys silently left out.
func TestListContributionEvents_UndecodableCapture_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"project_id":5,"action_name":"pushed to","push_data":{"commit_count":1,"ref_count":"three"}}]`)
	}))

	_, err := ListContributionEvents(t.Context(), client, ListContributionEventsInput{UserID: "7"})
	if err == nil || !strings.Contains(err.Error(), "list_contribution_events") {
		t.Fatalf("ListContributionEvents() error = %v, want the undecodable answer refused as list_contribution_events", err)
	}
}

// Associations Count.

// TestGetAssociationsCount_Success verifies GetAssociationsCount when success.
func TestGetAssociationsCount_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathAssociationsCount {
			testutil.RespondJSON(w, http.StatusOK, `{
				"groups_count":5,"projects_count":12,"issues_count":45,"merge_requests_count":30
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetAssociationsCount(context.Background(), client, GetAssociationsCountInput{UserID: 42})
	if err != nil {
		t.Fatalf("GetAssociationsCount() unexpected error: %v", err)
	}
	if out.GroupsCount != 5 {
		t.Errorf("out.GroupsCount = %d, want 5", out.GroupsCount)
	}
	if out.ProjectsCount != 12 {
		t.Errorf("out.ProjectsCount = %d, want 12", out.ProjectsCount)
	}
	if out.IssuesCount != 45 {
		t.Errorf("out.IssuesCount = %d, want 45", out.IssuesCount)
	}
	if out.MergeRequestsCount != 30 {
		t.Errorf("out.MergeRequestsCount = %d, want 30", out.MergeRequestsCount)
	}
}

// TestGetAssociationsCount_Validation verifies GetAssociationsCount when validation.
func TestGetAssociationsCount_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := GetAssociationsCount(context.Background(), client, GetAssociationsCountInput{})
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
}

// TestGetAssociationsCount_APIError verifies GetAssociationsCount when API error.
func TestGetAssociationsCount_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := GetAssociationsCount(context.Background(), client, GetAssociationsCountInput{UserID: 42})
	if err == nil {
		t.Fatal(errExpAPIFailure)
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpNonNilResult identifies the err exp non nil result constant used by this package.
const errExpNonNilResult = "expected non-nil result"

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// ---------------------------------------------------------------------------
// Current — canceled context (already in users_test.go), extra field coverage
// ---------------------------------------------------------------------------.

// TestCurrent_FullFields verifies Current when full fields.
func TestCurrent_FullFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/user" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":1,
				"username":"admin",
				"email":"admin@example.com",
				"name":"Admin User",
				"state":"active",
				"web_url":"https://gitlab.example.com/admin",
				"avatar_url":"https://gitlab.example.com/avatar.png",
				"is_admin":true,
				"bot":false,
				"bio":"Site admin",
				"location":"NYC",
				"job_title":"SRE",
				"organization":"ACME",
				"public_email":"pub@example.com",
				"website_url":"https://example.com",
				"two_factor_enabled":true,
				"external":false,
				"locked":false,
				"private_profile":true,
				"projects_limit":100,
				"can_create_project":true,
				"can_create_group":true,
				"note":"VIP",
				"using_license_seat":true,
				"theme_id":2,
				"color_scheme_id":3,
				"created_at":"2026-01-01T00:00:00Z",
				"last_activity_on":"2026-06-15",
				"current_sign_in_at":"2026-06-15T10:00:00Z"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Current(context.Background(), client, CurrentInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	assertCurrentUserProfileFields(t, out)
	assertCurrentUserAccessFields(t, out)
	assertCurrentUserAuditFields(t, out)
}

func assertCurrentUserProfileFields(t *testing.T, out Output) {
	t.Helper()
	if !out.IsAdmin {
		t.Error("expected IsAdmin = true")
	}
	if out.Location != "NYC" {
		t.Errorf("Location = %q, want %q", out.Location, "NYC")
	}
	if out.JobTitle != "SRE" {
		t.Errorf("JobTitle = %q, want %q", out.JobTitle, "SRE")
	}
	if out.Organization != "ACME" {
		t.Errorf("Organization = %q, want %q", out.Organization, "ACME")
	}
	if out.PublicEmail != "pub@example.com" {
		t.Errorf("PublicEmail = %q, want %q", out.PublicEmail, "pub@example.com")
	}
	if out.Note != "VIP" {
		t.Errorf("Note = %q, want %q", out.Note, "VIP")
	}
}

func assertCurrentUserAccessFields(t *testing.T, out Output) {
	t.Helper()
	if !out.TwoFactorEnabled {
		t.Error("expected TwoFactorEnabled = true")
	}
	if !out.PrivateProfile {
		t.Error("expected PrivateProfile = true")
	}
	if out.ProjectsLimit != 100 {
		t.Errorf("ProjectsLimit = %d, want 100", out.ProjectsLimit)
	}
	if !out.CanCreateProject {
		t.Error("expected CanCreateProject = true")
	}
	if !out.CanCreateGroup {
		t.Error("expected CanCreateGroup = true")
	}
	if out.UsingLicenseSeat == nil || !*out.UsingLicenseSeat {
		t.Error("expected UsingLicenseSeat = true")
	}
}

func assertCurrentUserAuditFields(t *testing.T, out Output) {
	t.Helper()
	if out.ThemeID != 2 {
		t.Errorf("ThemeID = %d, want 2", out.ThemeID)
	}
	if out.ColorSchemeID != 3 {
		t.Errorf("ColorSchemeID = %d, want 3", out.ColorSchemeID)
	}
	if out.CreatedAt == "" {
		t.Error("expected non-empty CreatedAt")
	}
	if out.LastActivityOn == "" {
		t.Error("expected non-empty LastActivityOn")
	}
	if out.CurrentSignInAt == "" {
		t.Error("expected non-empty CurrentSignInAt")
	}
}

// ---------------------------------------------------------------------------
// List — canceled context, pagination, all optional filters
// ---------------------------------------------------------------------------.

// TestList_UsersCancelledContext verifies List when users cancelled context.
func TestList_UsersCancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := List(ctx, client, ListInput{})
	assertCancelled(t, err)
}

// TestList_UsersWithPagination verifies List when users with pagination.
func TestList_UsersWithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/users" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":1,"username":"alice","name":"Alice","email":"alice@example.com","state":"active"}
			]`, testutil.PaginationHeaders{
				Page: "1", PerPage: "20", Total: "50", TotalPages: "3", NextPage: "2",
			})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Users) != 1 {
		t.Fatalf("got %d users, want 1", len(out.Users))
	}
	if out.Pagination.TotalItems != 50 {
		t.Errorf("Pagination.TotalItems = %d, want 50", out.Pagination.TotalItems)
	}
	if out.Pagination.TotalPages != 3 {
		t.Errorf("Pagination.TotalPages = %d, want 3", out.Pagination.TotalPages)
	}
	if out.Pagination.NextPage != 2 {
		t.Errorf("Pagination.NextPage = %d, want 2", out.Pagination.NextPage)
	}
}

// TestList_UsersAllOptionalFilters verifies that a request carrying several
// filters is accepted and its page decoded, asserting three of them in the
// query. Which input each filter is read from is held one filter at a time by
// TestList_UsersEachFilterReachesTheQuery; the name here promises more than
// the body does.
func TestList_UsersAllOptionalFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/users" {
			q := r.URL.Query()
			if q.Get("username") != "bob" {
				t.Errorf("username filter = %q, want %q", q.Get("username"), "bob")
			}
			if q.Get("order_by") != "created_at" {
				t.Errorf("order_by filter = %q, want %q", q.Get("order_by"), "created_at")
			}
			if q.Get("sort") != "desc" {
				t.Errorf("sort filter = %q, want %q", q.Get("sort"), "desc")
			}
			testutil.RespondJSON(w, http.StatusOK, `[{"id":2,"username":"bob","name":"Bob","email":"bob@example.com","state":"active"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	active := true
	blocked := false
	external := false
	out, err := List(context.Background(), client, ListInput{
		Username: "bob",
		Active:   &active,
		Blocked:  &blocked,
		External: &external,
		OrderBy:  "created_at",
		Sort:     "desc",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Users) != 1 {
		t.Fatalf("got %d users, want 1", len(out.Users))
	}
	if out.Users[0].Username != "bob" {
		t.Errorf("Username = %q, want %q", out.Users[0].Username, "bob")
	}
}

// TestList_UsersEmptyResult verifies List when users empty result.
func TestList_UsersEmptyResult(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/users" {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{Search: "nonexistent"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Users) != 0 {
		t.Fatalf("got %d users, want 0", len(out.Users))
	}
}

// ---------------------------------------------------------------------------
// Get — canceled context
// ---------------------------------------------------------------------------.

// TestGet_UserCancelledContext verifies Get when user cancelled context.
func TestGet_UserCancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := Get(ctx, client, GetInput{UserID: 42})
	assertCancelled(t, err)
}

// ---------------------------------------------------------------------------
// GetStatus — API error, canceled context
// ---------------------------------------------------------------------------.

// TestGet_UserStatusAPIError verifies Get when user status API error.
func TestGet_UserStatusAPIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := GetStatus(context.Background(), client, GetStatusInput{UserID: "42"})
	if err == nil {
		t.Fatal("expected error for API failure, got nil")
	}
}

// TestGet_UserStatusCancelledContext verifies Get when user status cancelled context.
func TestGet_UserStatusCancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := GetStatus(ctx, client, GetStatusInput{UserID: "42"})
	assertCancelled(t, err)
}

// TestGet_UserStatusWithClearAt verifies Get when user status with clear at.
func TestGet_UserStatusWithClearAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/users/42/status" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"emoji":"palm_tree",
				"message":"On vacation",
				"availability":"not_set",
				"message_html":"<p>On vacation</p>",
				"clear_status_at":"2026-12-31T23:59:59Z"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetStatus(context.Background(), client, GetStatusInput{UserID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ClearStatusAt == "" {
		t.Error("expected non-empty ClearStatusAt")
	}
	if out.MessageHTML != "<p>On vacation</p>" {
		t.Errorf("MessageHTML = %q, want %q", out.MessageHTML, "<p>On vacation</p>")
	}
}

// ---------------------------------------------------------------------------
// SetStatus — canceled context, with ClearStatusAfter
// ---------------------------------------------------------------------------.

// TestSetUserStatus_CancelledContext verifies SetUserStatus when cancelled context.
func TestSetUserStatus_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := SetStatus(ctx, client, SetStatusInput{Emoji: new("coffee")})
	assertCancelled(t, err)
}

// TestSetUserStatus_WithClearAfter verifies SetUserStatus when with clear after.
func TestSetUserStatus_WithClearAfter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/user/status" {
			testutil.RespondJSON(w, http.StatusOK, `{
				"emoji":"coffee",
				"message":"BRB",
				"availability":"busy",
				"clear_status_at":"2026-06-15T18:00:00Z"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := SetStatus(context.Background(), client, SetStatusInput{
		Emoji:            new("coffee"),
		Message:          new("BRB"),
		Availability:     "busy",
		ClearStatusAfter: "3_hours",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ClearStatusAt == "" {
		t.Error("expected non-empty ClearStatusAt")
	}
}

// TestSetUserStatus_EmptyInput verifies SetUserStatus when empty input.
func TestSetUserStatus_EmptyInput(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/user/status" {
			testutil.RespondJSON(w, http.StatusOK, `{"emoji":"","message":"","availability":"not_set"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := SetStatus(context.Background(), client, SetStatusInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Emoji != "" {
		t.Errorf("Emoji = %q, want empty", out.Emoji)
	}
}

// ---------------------------------------------------------------------------
// ListSSHKeys — canceled context, pagination, empty result
// ---------------------------------------------------------------------------.

// TestListSSHKeys_CancelledContext verifies ListSSHKeys when cancelled context.
func TestListSSHKeys_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := ListSSHKeys(ctx, client, ListSSHKeysInput{})
	assertCancelled(t, err)
}

// TestListSSHKeys_WithPagination verifies ListSSHKeys when with pagination.
func TestListSSHKeys_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/user/keys" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":1,"title":"Key1","key":"ssh-ed25519 AAAA...","usage_type":"auth","created_at":"2026-01-01T00:00:00Z","expires_at":"2026-01-01T00:00:00Z"}
			]`, testutil.PaginationHeaders{
				Page: "1", PerPage: "20", Total: "5", TotalPages: "1",
			})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Keys) != 1 {
		t.Fatalf("got %d keys, want 1", len(out.Keys))
	}
	if out.Keys[0].ExpiresAt == "" {
		t.Error("expected non-empty ExpiresAt")
	}
	if out.Pagination.TotalItems != 5 {
		t.Errorf("TotalItems = %d, want 5", out.Pagination.TotalItems)
	}
}

// TestListSSHKeys_Empty verifies ListSSHKeys when empty.
func TestListSSHKeys_Empty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/user/keys" {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Keys) != 0 {
		t.Fatalf("got %d keys, want 0", len(out.Keys))
	}
}

// ---------------------------------------------------------------------------
// ListEmails — canceled context, empty result
// ---------------------------------------------------------------------------.

// TestListEmails_CancelledContext verifies ListEmails when cancelled context.
func TestListEmails_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := ListEmails(ctx, client, ListEmailsInput{})
	assertCancelled(t, err)
}

// TestListEmails_Empty verifies ListEmails when empty.
func TestListEmails_Empty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/user/emails" {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListEmails(context.Background(), client, ListEmailsInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Emails) != 0 {
		t.Fatalf("got %d emails, want 0", len(out.Emails))
	}
}

// ---------------------------------------------------------------------------
// ListContributionEvents — canceled context, all optional filters
// ---------------------------------------------------------------------------.

// TestListContributionEvents_CancelledContext verifies ListContributionEvents when cancelled context.
func TestListContributionEvents_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := ListContributionEvents(ctx, client, ListContributionEventsInput{UserID: "42"})
	assertCancelled(t, err)
}

// TestListContributionEvents_AllFilters verifies that a request carrying every
// filter is accepted and its page decoded. It asserts nothing about the query,
// which TestListContributionEvents_EachFilterReachesTheQuery holds one filter
// at a time.
func TestListContributionEvents_AllFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/users/42/events" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":200,"project_id":5,"action_name":"created","target_type":"Issue","target_title":"New feature","target_id":10,"target_iid":1,"created_at":"2026-03-15T09:00:00Z"}
			]`, testutil.PaginationHeaders{
				Page: "1", PerPage: "20", Total: "1", TotalPages: "1",
			})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListContributionEvents(context.Background(), client, ListContributionEventsInput{
		UserID:     "42",
		Action:     "created",
		TargetType: "Issue",
		Before:     "2026-12-31",
		After:      "2026-01-01",
		Sort:       "desc",
		Page:       1, PerPage: 20,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(out.Events))
	}
	if out.Events[0].ActionName != "created" {
		t.Errorf("ActionName = %q, want %q", out.Events[0].ActionName, "created")
	}
	if out.Events[0].TargetID != 10 {
		t.Errorf("TargetID = %d, want 10", out.Events[0].TargetID)
	}
	if out.Events[0].TargetIID != 1 {
		t.Errorf("TargetIID = %d, want 1", out.Events[0].TargetIID)
	}
}

// TestListContributionEvents_InvalidDate_IsRefused verifies that a date the
// handler cannot read refuses the call, naming it, before any request. It
// used to be dropped, and the events answered unfiltered (issue 1308).
func TestListContributionEvents_InvalidDate_IsRefused(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListContributionEvents(context.Background(), client, ListContributionEventsInput{
		UserID: "42",
		After:  "also-invalid",
	})
	if err == nil || !strings.Contains(err.Error(), "after must be a date") {
		t.Fatalf("ListContributionEvents() error = %v, want the refusal of after", err)
	}
}

// TestListContributionEvents_EachFilterReachesTheQuery drives one filter at a
// time and compares the whole query, so a filter assigned from the wrong input
// shows up. The two dates are the reason to compare rather than check
// presence: both encode to the same shape, and a builder that read After into
// Before would still send a plausible-looking pair.
func TestListContributionEvents_EachFilterReachesTheQuery(t *testing.T) {
	tests := []struct {
		name  string
		input ListContributionEventsInput
		want  url.Values
	}{
		{"action", ListContributionEventsInput{Action: "pushed"}, url.Values{"action": {"pushed"}}},
		{"target_type", ListContributionEventsInput{TargetType: "issue"}, url.Values{"target_type": {"issue"}}},
		{"before", ListContributionEventsInput{Before: "2026-12-31"}, url.Values{"before": {"2026-12-31"}}},
		{"after", ListContributionEventsInput{After: "2026-01-01"}, url.Values{"after": {"2026-01-01"}}},
		{"scope", ListContributionEventsInput{Scope: "all"}, url.Values{"scope": {"all"}}},
		{"sort", ListContributionEventsInput{Sort: "desc"}, url.Values{"sort": {"desc"}}},
		{"nothing", ListContributionEventsInput{}, url.Values{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got capturedRequest
			client := testutil.NewTestClient(t, recordRequest(t, pathContribEvents, &got, http.StatusOK, `[]`))

			input := tt.input
			input.UserID = "42"
			if _, err := ListContributionEvents(context.Background(), client, input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			assertSent(t, "events query", got.query, tt.want)
		})
	}
}

// TestListContributionEvents_EveryFieldIsReadFromItsOwnKey compares the whole
// decoded event against one built by hand, with a value no other field shares.
// The converter assigns nine fields in a row and nothing branches, so no
// mutation gate can see one read from its neighbor: measured here, swapping
// target_type with target_title left the whole suite green while it turned
// every event's type into its title.
func TestListContributionEvents_EveryFieldIsReadFromItsOwnKey(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case pathContribEvents:
			testutil.RespondJSON(w, http.StatusOK, `[{
				"id":200,"project_id":5,"action_name":"pushed",
				"target_id":10,"target_iid":11,"target_type":"Issue",
				"target_title":"target title","created_at":"2026-03-15T09:00:00Z",
				"author_id":9,"author_username":"ann","imported":true,"imported_from":"github",
				"author":{"id":9,"username":"ann","name":"Ann","state":"active"},
				"push_data":{"commit_count":2,"action":"pushed","ref_type":"branch","ref":"main","commit_title":"Fix it","ref_count":3},
				"wiki_page":{"format":"markdown","slug":"home","title":"Home","wiki_page_meta_id":4}
			}]`)
		case "/api/v4/projects/5":
			testutil.RespondJSON(w, http.StatusOK, `{"id":5,"web_url":"https://gitlab.example.com/g/p"}`)
		default:
			http.NotFound(w, r)
		}
	}))

	out, err := ListContributionEvents(context.Background(), client, ListContributionEventsInput{UserID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(out.Events))
	}
	// The event is the whole of the entity, the same one the current user's
	// contribution listing publishes: this package used to keep nine keys of
	// it and drop the author, the push, the wiki page and the import origin.
	want := ContributionEventOutput{
		ID:             200,
		ProjectID:      5,
		ActionName:     "pushed",
		TargetID:       10,
		TargetIID:      11,
		TargetType:     "Issue",
		TargetTitle:    "target title",
		TargetURL:      "https://gitlab.example.com/g/p/-/issues/11",
		CreatedAt:      "2026-03-15T09:00:00Z",
		AuthorID:       9,
		AuthorUsername: "ann",
		Imported:       true,
		ImportedFrom:   "github",
		Author:         &events.UserOutput{ID: 9, Username: "ann", Name: "Ann", State: "active"},
		PushData: &events.ContributionEventPushDataOutput{
			CommitCount: 2, Action: "pushed", RefType: "branch", Ref: "main", CommitTitle: "Fix it", RefCount: new(int64(3)),
		},
		WikiPage: &events.WikiPageOutput{Format: "markdown", Slug: "home", Title: "Home", WikiPageMetaID: 4},
	}
	if !reflect.DeepEqual(out.Events[0], want) {
		t.Errorf("event = %+v, want %+v", out.Events[0], want)
	}
}

// TestListContributionEvents_AnEventWithoutACreatedAtLeavesItEmpty verifies
// the absent side of the timestamp guard: GitLab's event entity carries
// created_at, and an answer that omits it must leave the field empty rather
// than publish the zero instant as a date the event happened on.
func TestListContributionEvents_AnEventWithoutACreatedAtLeavesItEmpty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathContribEvents {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":200,"project_id":5,"action_name":"pushed"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListContributionEvents(context.Background(), client, ListContributionEventsInput{UserID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(out.Events))
	}
	if out.Events[0].CreatedAt != "" {
		t.Errorf("CreatedAt = %q, want empty when GitLab sent none", out.Events[0].CreatedAt)
	}
}

// TestListSSHKeys_AKeyWithoutTimestampsLeavesThemEmpty verifies the absent
// side of the same guards on a key: created_at and expires_at are both
// optional on GitLab's SSH key entity, and a key that carries neither must
// publish neither rather than the zero instant twice.
func TestListSSHKeys_AKeyWithoutTimestampsLeavesThemEmpty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathListSSHKeys {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"title":"laptop","key":"ssh-ed25519 AAA"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Keys) != 1 {
		t.Fatalf("got %d keys, want 1", len(out.Keys))
	}
	if out.Keys[0].CreatedAt != "" || out.Keys[0].ExpiresAt != "" {
		t.Errorf("key = %+v, want both timestamps empty", out.Keys[0])
	}
}

// TestListSSHKeys_AnUnreadableKey_IsRefused verifies that a key list refuses a
// key whose usage_type is not a string rather than returning a half-filled
// one. client-go models every field of the key the handler publishes as of
// v3.19.0, so its decoder is the one that refuses it.
func TestListSSHKeys_AnUnreadableKey_IsRefused(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"title":"laptop","usage_type":7}]`)
	}))

	_, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{})
	if err == nil || !strings.Contains(err.Error(), "cannot unmarshal") {
		t.Errorf("ListSSHKeys() error = %v, want the decode failure", err)
	}
}

// TestListContributionEvents_Empty verifies ListContributionEvents when empty.
func TestListContributionEvents_Empty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/users/42/events" {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListContributionEvents(context.Background(), client, ListContributionEventsInput{UserID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 0 {
		t.Fatalf("got %d events, want 0", len(out.Events))
	}
}

// ---------------------------------------------------------------------------
// GetAssociationsCount — canceled context
// ---------------------------------------------------------------------------.

// TestGetAssociationsCount_CancelledContext verifies GetAssociationsCount when cancelled context.
func TestGetAssociationsCount_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := GetAssociationsCount(ctx, client, GetAssociationsCountInput{UserID: 42})
	assertCancelled(t, err)
}

// ---------------------------------------------------------------------------
// FormatMarkdownString — with data, with bio/avatar
// ---------------------------------------------------------------------------.

// assertMarkdown compares a rendered result with the whole document it is
// meant to be. A substring assertion is what let a card open a table and then
// write list rows into it in two packages of this tree: every row the test
// named was present in the string and none of them rendered as a row, so the
// rule here is the whole document or nothing.
func assertMarkdown(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("markdown mismatch\n--- got ---\n%s\n--- want ---\n%s\n--- got (quoted) ---\n%q", got, want, got)
	}
}

// userCardHints is the guidance section the user card closes with.
const userCardHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'user.get_status' to check the user's current status\n" +
	"- Use action 'user.ssh_keys' to list the account's SSH keys\n"

// TestFormatMarkdownString_WithData verifies the whole user card: the identity
// rows, the three flags the card used to omit entirely (bot, external and the
// lock), the avatar as a link rather than escaped text, and the SCIM
// identities as the nested collection they are.
func TestFormatMarkdownString_WithData(t *testing.T) {
	out := Output{
		ID:        1,
		Username:  "alice",
		Email:     "alice@example.com",
		Name:      "Alice Smith",
		State:     "active",
		WebURL:    "https://gitlab.example.com/alice",
		AvatarURL: "https://gitlab.example.com/alice/avatar.png",
		IsAdmin:   true,
		Bio:       "Go developer",
		SCIMIdentities: []SCIMIdentityOutput{{
			ExternUID: "scim-alice",
			GroupID:   9,
			Active:    true,
		}},
	}

	assertMarkdown(t, FormatMarkdownString(out),
		"## GitLab User: Alice Smith\n\n"+
			"- **ID**: 1\n"+
			"- **Username**: alice\n"+
			"- **Email**: alice\\@example.com\n"+
			"- **State**: active\n"+
			"- **Bio**: Go developer\n"+
			"- **Admin**: ✅\n"+
			"- **Bot**: ❌\n"+
			"- **External**: ❌\n"+
			"- **URL**: <https://gitlab.example.com/alice>\n"+
			"\n### SCIM Identities\n\n"+
			"| Extern UID | Group ID | Active |\n"+
			"| --- | --- | --- |\n"+
			"| scim-alice | 9 | ✅ |\n"+
			userCardHints)
}

// TestFormatMarkdownString_Locked verifies that a locked account carries the
// warning sign rather than the tick BoolEmoji would give a true, which on
// "Locked" reads as success.
func TestFormatMarkdownString_Locked(t *testing.T) {
	assertMarkdown(t, FormatMarkdownString(Output{ID: 3, Username: "carol", Name: "Carol", Locked: true}),
		"## GitLab User: Carol\n\n"+
			"- **ID**: 3\n"+
			"- **Username**: carol\n"+
			"- **Admin**: ❌\n"+
			"- **Bot**: ❌\n"+
			"- **External**: ❌\n"+
			"- ⚠️ **Locked**\n"+
			userCardHints)
}

// TestFormatMarkdownString_AvatarOnly verifies the narrow answer the avatar
// upload gives on GitLab 19: an avatar URL and no identity at all. The user
// card used to print an ID of zero and an empty email for it, which reads as a
// user whose profile GitLab lost.
func TestFormatMarkdownString_AvatarOnly(t *testing.T) {
	out := Output{
		NextSteps: []string{"The avatar was updated; use gitlab_user_current to fetch the profile"},
		AvatarURL: "https://gitlab.example.com/uploads/avatar.png",
	}

	assertMarkdown(t, FormatMarkdownString(out),
		"## Avatar Updated\n\n"+
			"- **Avatar**: <https://gitlab.example.com/uploads/avatar.png>\n"+
			"\n---\n💡 **Next steps:**\n"+
			"- The avatar was updated; use gitlab_user_current to fetch the profile\n")
}

// TestFormatMarkdownString_NamedWithoutAnID verifies the other side of the
// avatar condition: a user GitLab named is rendered as a user even when its ID
// arrives at zero, because the avatar card is the answer to an upload and not
// to any response that happens to lack an identifier. The user card leaves
// the avatar out, as every user card does (issue 1396).
func TestFormatMarkdownString_NamedWithoutAnID(t *testing.T) {
	out := Output{
		Username:  "dana",
		Name:      "Dana",
		AvatarURL: "https://gitlab.example.com/uploads/avatar.png",
	}

	assertMarkdown(t, FormatMarkdownString(out),
		"## GitLab User: Dana\n\n"+
			"- **ID**: 0\n"+
			"- **Username**: dana\n"+
			"- **Admin**: ❌\n"+
			"- **Bot**: ❌\n"+
			"- **External**: ❌\n"+
			userCardHints)
}

// TestFormatMarkdownString_Empty verifies that an empty user writes no row
// that has no value: only the ID, which is an answer at zero, and the three
// flags GitLab always sends.
func TestFormatMarkdownString_Empty(t *testing.T) {
	assertMarkdown(t, FormatMarkdownString(Output{}),
		"## GitLab User: \n\n"+
			"- **ID**: 0\n"+
			"- **Admin**: ❌\n"+
			"- **Bot**: ❌\n"+
			"- **External**: ❌\n"+
			userCardHints)
}

// TestFormatMarkdown_ReturnsMCPResult verifies FormatMarkdown returns MCP result.
func TestFormatMarkdown_ReturnsMCPResult(t *testing.T) {
	result := FormatMarkdown(Output{ID: 1, Name: "Test"})
	if result == nil {
		t.Fatal(errExpNonNilResult)
	}
	if len(result.Content) == 0 {
		t.Error("expected non-empty content")
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdownString — with data, empty
// ---------------------------------------------------------------------------.

// TestFormatListMarkdownString_WithData verifies the whole list render.
func TestFormatListMarkdownString_WithData(t *testing.T) {
	out := ListOutput{
		Users: []Output{
			{ID: 1, Username: "alice", Name: "Alice", Email: "alice@example.com", State: "active", WebURL: "https://gitlab.example.com/alice"},
			{ID: 2, Username: "bob", Name: "Bob", Email: "bob@example.com", State: "blocked", WebURL: "https://gitlab.example.com/bob"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}

	assertMarkdown(t, FormatListMarkdownString(out),
		"## GitLab Users (2)\n\n"+
			"| ID | Username | Name | Email | State |\n"+
			"| --- | --- | --- | --- | --- |\n"+
			"| 1 | [@alice](https://gitlab.example.com/alice) | Alice | alice\\@example.com | active |\n"+
			"| 2 | [@bob](https://gitlab.example.com/bob) | Bob | bob\\@example.com | blocked |\n"+
			"\nPage 1 of 1 | 2 items total | 20 per page\n"+
			"\n---\n💡 **Next steps:**\n"+
			"- When presenting these results, always include the clickable links from the table so the user can navigate to GitLab\n"+
			"- Use action 'user.get' to see full user details\n")
}

// TestFormatListMarkdownString_HeadingCountsTheTotal verifies that the heading
// counts what GitLab reported rather than what this page holds: a heading
// counting two above a response reporting forty-five was the commonest way a
// list misled its reader.
func TestFormatListMarkdownString_HeadingCountsTheTotal(t *testing.T) {
	out := ListOutput{
		Users:      []Output{{ID: 1, Username: "alice", Name: "Alice", WebURL: "https://gitlab.example.com/alice"}},
		Pagination: toolutil.PaginationOutput{TotalItems: 45, Page: 1, PerPage: 1, TotalPages: 45},
	}

	assertMarkdown(t, FormatListMarkdownString(out),
		"## GitLab Users (45)\n\n"+
			"Showing 1 of 45 results (page 1 of 45)\n\n"+
			"| ID | Username | Name | Email | State |\n"+
			"| --- | --- | --- | --- | --- |\n"+
			"| 1 | [@alice](https://gitlab.example.com/alice) | Alice |  |  |\n"+
			"\nPage 1 of 45 | 45 items total | 1 per page\n"+
			"\n---\n💡 **Next steps:**\n"+
			"- When presenting these results, always include the clickable links from the table so the user can navigate to GitLab\n"+
			"- Use action 'user.get' to see full user details\n")
}

// TestFormatListMarkdownString_Empty verifies that a list with nothing in it
// is the one sentence and nothing else: no heading counting zero above it, and
// no instruction to keep links a render with no table cannot have.
func TestFormatListMarkdownString_Empty(t *testing.T) {
	assertMarkdown(t, FormatListMarkdownString(ListOutput{}), "No users found.\n")
}

// TestFormatListMarkdown_ReturnsMCPResult verifies FormatListMarkdown returns MCP result.
func TestFormatListMarkdown_ReturnsMCPResult(t *testing.T) {
	result := FormatListMarkdown(ListOutput{Users: []Output{{ID: 1}}})
	if result == nil {
		t.Fatal(errExpNonNilResult)
	}
	if len(result.Content) == 0 {
		t.Error("expected non-empty content")
	}
}

// ---------------------------------------------------------------------------
// FormatStatusMarkdownString — with data, empty, partial
// ---------------------------------------------------------------------------.

// statusHints is the guidance section the status card closes with.
const statusHints = "\n---\n💡 **Next steps:**\n- Use action 'user.set_status' to update your status\n"

// TestFormatStatusMarkdownString_WithData verifies the whole status card.
func TestFormatStatusMarkdownString_WithData(t *testing.T) {
	out := StatusOutput{
		Emoji:         "coffee",
		Message:       "Taking a break",
		Availability:  "busy",
		ClearStatusAt: "2026-12-31T23:59:59Z",
	}

	assertMarkdown(t, FormatStatusMarkdownString(out),
		"## User Status\n\n"+
			"- **Emoji**: coffee\n"+
			"- **Message**: Taking a break\n"+
			"- **Availability**: busy\n"+
			"- **Clear At**: 31 Dec 2026 23:59 UTC\n"+
			statusHints)
}

// TestFormatStatusMarkdownString_Empty verifies that a status GitLab sent
// nothing for is the heading and the guidance, with no label carrying nothing.
func TestFormatStatusMarkdownString_Empty(t *testing.T) {
	assertMarkdown(t, FormatStatusMarkdownString(StatusOutput{}), "## User Status\n"+statusHints)
}

// TestFormatStatusMarkdownString_Partial verifies that the rows GitLab sent
// are written and the rest write nothing.
func TestFormatStatusMarkdownString_Partial(t *testing.T) {
	assertMarkdown(t, FormatStatusMarkdownString(StatusOutput{Emoji: "fire"}),
		"## User Status\n\n- **Emoji**: fire\n"+statusHints)
}

// TestFormatStatusMarkdown_ReturnsMCPResult verifies FormatStatusMarkdown returns MCP result.
func TestFormatStatusMarkdown_ReturnsMCPResult(t *testing.T) {
	result := FormatStatusMarkdown(StatusOutput{Emoji: "wave"})
	if result == nil {
		t.Fatal(errExpNonNilResult)
	}
}

// ---------------------------------------------------------------------------
// FormatSSHKeyListMarkdownString — with data, empty
// ---------------------------------------------------------------------------.

// TestFormatSSHKeyListMarkdownString_WithData verifies the whole list render.
// The two timestamps go through the display form rather than reaching the
// reader as the RFC 3339 strings GitLab sent.
func TestFormatSSHKeyListMarkdownString_WithData(t *testing.T) {
	out := SSHKeyListOutput{
		Keys: []SSHKeyOutput{
			{ID: 1, Title: "Work Laptop", UsageType: "auth", CreatedAt: "2026-01-01T00:00:00Z", ExpiresAt: "2026-01-01T00:00:00Z"},
			{ID: 2, Title: "Personal", UsageType: "auth_and_signing", CreatedAt: "2026-06-01T00:00:00Z"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}

	assertMarkdown(t, FormatSSHKeyListMarkdownString(out),
		"## SSH Keys (2)\n\n"+
			"| ID | Title | Usage Type | Created At | Expires At |\n"+
			"| --- | --- | --- | --- | --- |\n"+
			"| 1 | Work Laptop | auth | 1 Jan 2026 00:00 UTC | 1 Jan 2026 00:00 UTC |\n"+
			"| 2 | Personal | auth_and_signing | 1 Jun 2026 00:00 UTC |  |\n"+
			"\nPage 1 of 1 | 2 items total | 20 per page\n"+
			"\n---\n💡 **Next steps:**\n"+
			"- Use action 'user.get_ssh_key' to view one key in full\n")
}

// TestFormatSSHKeyListMarkdownString_Empty verifies that a list with nothing
// in it is the one sentence and nothing else.
func TestFormatSSHKeyListMarkdownString_Empty(t *testing.T) {
	assertMarkdown(t, FormatSSHKeyListMarkdownString(SSHKeyListOutput{}), "No SSH keys found.\n")
}

// TestFormatSSHKeyListMarkdown_ReturnsMCPResult verifies FormatSSHKeyListMarkdown returns MCP result.
func TestFormatSSHKeyListMarkdown_ReturnsMCPResult(t *testing.T) {
	result := FormatSSHKeyListMarkdown(SSHKeyListOutput{Keys: []SSHKeyOutput{{ID: 1, Title: "k"}}})
	if result == nil {
		t.Fatal(errExpNonNilResult)
	}
}

// ---------------------------------------------------------------------------
// FormatEmailListMarkdownString — with data, empty
// ---------------------------------------------------------------------------.

// TestFormatEmailListMarkdownString_WithData verifies the whole list render.
// An address GitLab has not confirmed says so rather than leaving the column
// empty, which reads as a state GitLab did not report.
func TestFormatEmailListMarkdownString_WithData(t *testing.T) {
	out := EmailListOutput{
		Emails: []EmailOutput{
			{ID: 1, Email: "primary@example.com", ConfirmedAt: "2026-01-01T00:00:00Z"},
			{ID: 2, Email: "alias@example.com"},
		},
	}

	assertMarkdown(t, FormatEmailListMarkdownString(out),
		"## Email Addresses (2)\n\n"+
			"| ID | Email | Confirmed |\n"+
			"| --- | --- | --- |\n"+
			"| 1 | primary\\@example.com | ✅ 1 Jan 2026 00:00 UTC |\n"+
			"| 2 | alias\\@example.com | ❌ awaiting confirmation |\n"+
			"\n---\n💡 **Next steps:**\n"+
			"- Use action 'user.current' to view your full profile\n")
}

// TestFormatEmailListMarkdownString_APageOfALongerList verifies that a page
// which is not the whole list says so: the total in the heading, the page
// between the heading and the table, and the pagination line before the next
// steps.
func TestFormatEmailListMarkdownString_APageOfALongerList(t *testing.T) {
	out := EmailListOutput{
		Emails:     []EmailOutput{{ID: 1, Email: "primary@example.com", ConfirmedAt: "2026-01-01T00:00:00Z"}},
		Pagination: toolutil.PaginationOutput{Page: 1, PerPage: 1, TotalItems: 2, TotalPages: 2, NextPage: 2, HasMore: true},
	}

	assertMarkdown(t, FormatEmailListMarkdownString(out),
		"## Email Addresses (2)\n\n"+
			"Showing 1 of 2 results (page 1 of 2)\n\n"+
			"| ID | Email | Confirmed |\n"+
			"| --- | --- | --- |\n"+
			"| 1 | primary\\@example.com | ✅ 1 Jan 2026 00:00 UTC |\n"+
			"\nPage 1 of 2 | 2 items total | 1 per page\n"+
			"\n---\n💡 **Next steps:**\n"+
			"- Use action 'user.current' to view your full profile\n")
}

// TestFormatEmailListMarkdownString_Empty verifies that a list with nothing in
// it is the one sentence and nothing else.
func TestFormatEmailListMarkdownString_Empty(t *testing.T) {
	assertMarkdown(t, FormatEmailListMarkdownString(EmailListOutput{}), "No email addresses found.\n")
}

// TestFormatEmailListMarkdown_ReturnsMCPResult verifies FormatEmailListMarkdown returns MCP result.
func TestFormatEmailListMarkdown_ReturnsMCPResult(t *testing.T) {
	result := FormatEmailListMarkdown(EmailListOutput{Emails: []EmailOutput{{ID: 1, Email: "a@b.com"}}})
	if result == nil {
		t.Fatal(errExpNonNilResult)
	}
}

// ---------------------------------------------------------------------------
// FormatContributionEventsMarkdownString — with data, empty
// ---------------------------------------------------------------------------.

// TestFormatContributionEventsMarkdownString_WithData verifies the whole list
// render for events that carry no target address: the target column is plain
// text, so the footer carries no instruction to keep links the table has none
// of.
func TestFormatContributionEventsMarkdownString_WithData(t *testing.T) {
	out := ContributionEventsOutput{
		Events: []ContributionEventOutput{
			{ID: 100, ActionName: "pushed", TargetType: "Project", TargetTitle: "main", CreatedAt: "2026-06-01T12:00:00Z"},
			{ID: 101, ActionName: "commented", TargetType: "Issue", TargetTitle: "Fix bug", CreatedAt: "2026-06-02T14:00:00Z"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}

	assertMarkdown(t, FormatContributionEventsMarkdownString(out),
		"## Contribution Events (2)\n\n"+
			"| ID | Action | Target Type | Target | Created At |\n"+
			"| --- | --- | --- | --- | --- |\n"+
			"| 100 | pushed | Project | main | 1 Jun 2026 12:00 UTC |\n"+
			"| 101 | commented | Issue | Fix bug | 2 Jun 2026 14:00 UTC |\n"+
			"\nPage 1 of 1 | 2 items total | 20 per page\n"+
			"\n---\n💡 **Next steps:**\n"+
			"- Use action 'user.get' to view the user's profile\n")
}

// TestFormatContributionEventsMarkdownString_Linked verifies that an event
// carrying a target address renders a link, and that the footer then names the
// preserve-links instruction the link is there for.
func TestFormatContributionEventsMarkdownString_Linked(t *testing.T) {
	out := ContributionEventsOutput{
		Events: []ContributionEventOutput{{
			ID:          100,
			ActionName:  "opened",
			TargetType:  "Issue",
			TargetIID:   7,
			TargetTitle: "Fix bug",
			TargetURL:   "https://gitlab.example.com/g/p/-/issues/7",
			CreatedAt:   "2026-06-01T12:00:00Z",
		}},
		Pagination: toolutil.PaginationOutput{TotalItems: 1, Page: 1, PerPage: 20, TotalPages: 1},
	}

	assertMarkdown(t, FormatContributionEventsMarkdownString(out),
		"## Contribution Events (1)\n\n"+
			"| ID | Action | Target Type | Target | Created At |\n"+
			"| --- | --- | --- | --- | --- |\n"+
			"| 100 | opened | Issue | [Fix bug](https://gitlab.example.com/g/p/-/issues/7) | 1 Jun 2026 12:00 UTC |\n"+
			"\nPage 1 of 1 | 1 items total | 20 per page\n"+
			"\n---\n💡 **Next steps:**\n"+
			"- When presenting these results, always include the clickable links from the table so the user can navigate to GitLab\n"+
			"- Use action 'user.get' to view the user's profile\n")
}

// TestFormatContributionEventsMarkdownString_Empty verifies that a list with
// nothing in it is the one sentence and nothing else.
func TestFormatContributionEventsMarkdownString_Empty(t *testing.T) {
	assertMarkdown(t, FormatContributionEventsMarkdownString(ContributionEventsOutput{}), "No contribution events found.\n")
}

// TestFormatContributionEventsMarkdown_ReturnsMCPResult verifies FormatContributionEventsMarkdown returns MCP result.
func TestFormatContributionEventsMarkdown_ReturnsMCPResult(t *testing.T) {
	result := FormatContributionEventsMarkdown(ContributionEventsOutput{
		Events: []ContributionEventOutput{{ID: 1, ActionName: "pushed"}},
	})
	if result == nil {
		t.Fatal(errExpNonNilResult)
	}
}

// ---------------------------------------------------------------------------
// FormatAssociationsCountMarkdownString — with data, zero values
// ---------------------------------------------------------------------------.

// associationsHints is the guidance section the associations card closes with.
const associationsHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'user.get' to view the user's profile\n" +
	"- Use action 'user.contribution_events' to see recent activity\n"

// TestFormatAssociationsCountMarkdownString_WithData verifies the whole card.
func TestFormatAssociationsCountMarkdownString_WithData(t *testing.T) {
	out := AssociationsCountOutput{
		GroupsCount:        5,
		ProjectsCount:      12,
		IssuesCount:        45,
		MergeRequestsCount: 30,
	}

	assertMarkdown(t, FormatAssociationsCountMarkdownString(out),
		"## User Associations Count\n\n"+
			"- **Groups**: 5\n"+
			"- **Projects**: 12\n"+
			"- **Issues**: 45\n"+
			"- **Merge Requests**: 30\n"+
			associationsHints)
}

// TestFormatAssociationsCountMarkdownString_Zero verifies that a zero count is
// written: here the zero is GitLab's answer rather than an absence.
func TestFormatAssociationsCountMarkdownString_Zero(t *testing.T) {
	assertMarkdown(t, FormatAssociationsCountMarkdownString(AssociationsCountOutput{}),
		"## User Associations Count\n\n"+
			"- **Groups**: 0\n"+
			"- **Projects**: 0\n"+
			"- **Issues**: 0\n"+
			"- **Merge Requests**: 0\n"+
			associationsHints)
}

// TestFormatAssociationsCountMarkdown_ReturnsMCPResult verifies FormatAssociationsCountMarkdown returns MCP result.
func TestFormatAssociationsCountMarkdown_ReturnsMCPResult(t *testing.T) {
	result := FormatAssociationsCountMarkdown(AssociationsCountOutput{GroupsCount: 1})
	if result == nil {
		t.Fatal(errExpNonNilResult)
	}
}

// TestGetStatus_NilResponse verifies that GetStatus handles a null JSON body
// from the GitLab API, covering the if-s==nil branch.
func TestGetStatus_NilResponse(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGetUserStatus {
			testutil.RespondJSON(w, http.StatusOK, `null`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetStatus(context.Background(), client, GetStatusInput{UserID: "42"})
	if err != nil {
		t.Fatalf("expected no error for null, got: %v", err)
	}
	if out.Emoji != "" || out.Message != "" {
		t.Errorf("expected empty status for null response, got emoji=%q message=%q", out.Emoji, out.Message)
	}
}

// TestSetStatus_NilResponse verifies that SetStatus handles a null JSON body
// from the GitLab API, covering the if-s==nil branch.
func TestSetStatus_NilResponse(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v4/user/status" {
			testutil.RespondJSON(w, http.StatusOK, `null`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := SetStatus(context.Background(), client, SetStatusInput{Emoji: new("coffee")})
	if err != nil {
		t.Fatalf("expected no error for null, got: %v", err)
	}
	if out.Emoji != "" || out.Message != "" {
		t.Errorf("expected empty status for null response, got emoji=%q message=%q", out.Emoji, out.Message)
	}
}

// TestResolveProjectWebURLs_Success verifies that resolveProjectWebURLs populates
// the map with project WebURLs for valid IDs, covering the success branch.
func TestResolveProjectWebURLs_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/10" {
			testutil.RespondJSON(w, http.StatusOK, `{"id":10,"web_url":"https://gitlab.example.com/group/project"}`)
			return
		}
		http.NotFound(w, r)
	}))

	urls := toolutil.ResolveProjectWebURLs(context.Background(), client.GL().Projects, []int64{10})
	if got := urls[10]; got != "https://gitlab.example.com/group/project" {
		t.Errorf("urls[10] = %q, want %q", got, "https://gitlab.example.com/group/project")
	}
}

// TestList_CustomAttributesFilterReachesQuery verifies the user list encodes
// the custom attribute filter as custom_attributes[key]=value, distinct from
// with_custom_attributes which only controls whether attributes are returned.
func TestList_CustomAttributesFilterReachesQuery(t *testing.T) {
	var gotQuery string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
	client := testutil.NewTestClient(t, handler)

	if _, err := List(t.Context(), client, ListInput{
		CustomAttributes: map[string]string{"role": "maintainer"},
	}); err != nil {
		t.Fatalf("List() error = %v", err)
	}
	decoded, err := url.QueryUnescape(gotQuery)
	if err != nil {
		t.Fatalf("unescape query: %v", err)
	}
	if !strings.Contains(decoded, "custom_attributes[role]=maintainer") {
		t.Errorf("query = %q, want custom_attributes[role]=maintainer", decoded)
	}
}

// fullUserJSON is a User payload populated with every top-level scalar plus the
// nested sub-objects (identities, scim_identities, custom_attributes,
// created_by) and the IP/timestamp fields, so toOutput's branches are all hit.
const fullUserJSON = `{
	"id":42,"username":"testuser","email":"test@example.com","name":"Test User",
	"state":"active","web_url":"https://gitlab.example.com/testuser","avatar_url":"https://gitlab.example.com/a.png",
	"is_admin":true,"is_auditor":true,"bot":false,"bio":"Dev","location":"Earth","job_title":"Eng",
	"organization":"ACME","created_at":"2026-01-01T00:00:00Z","confirmed_at":"2026-01-02T00:00:00Z",
	"public_email":"pub@example.com","skype":"sk","linkedin":"li","twitter":"tw","website_url":"https://x.test",
	"extern_uid":"euid","provider":"ldap","last_activity_on":"2026-06-01",
	"two_factor_enabled":true,"external":true,"locked":true,"private_profile":true,
	"current_sign_in_at":"2026-05-01T00:00:00Z","current_sign_in_ip":"10.0.0.1",
	"last_sign_in_at":"2026-04-01T00:00:00Z","last_sign_in_ip":"10.0.0.2",
	"projects_limit":50,"can_create_project":true,"can_create_group":true,"can_create_organization":true,
	"note":"admin note","using_license_seat":true,"theme_id":2,"color_scheme_id":3,
	"shared_runners_minutes_limit":100,"extra_shared_runners_minutes_limit":200,"namespace_id":7,
	"identities":[{"provider":"ldap","extern_uid":"u1","saml_provider_id":5}],
	"scim_identities":[{"extern_uid":"s1","group_id":9,"active":true}],
	"custom_attributes":[{"key":"team","value":"core"}],
	"created_by":{"id":1,"username":"root","name":"Root","state":"active","created_at":"2025-01-01T00:00:00Z"}
}`

// TestGet_FullUserShape verifies toOutput maps every nested sub-object and the
// sign-in IP/timestamp fields from a fully populated User payload.
func TestGet_FullUserShape(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/users/42" {
			testutil.RespondJSON(w, http.StatusOK, fullUserJSON)
			return
		}
		http.NotFound(w, r)
	}))

	wca := true
	out, err := Get(context.Background(), client, GetInput{UserID: 42, WithCustomAttributes: &wca})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	assertFullUserScalars(t, out)
	assertFullUserSubObjects(t, out)
}

// TestGet_PublishesNoKeyAUserEntityNeverSends feeds the handler a user
// carrying the four keys client-go's User models and no user entity renders
// (skype, extern_uid and provider at the top level, can_create_organization),
// which the SDK decodes when they are present, and checks that none of them
// reaches the published JSON. can_create_organization carried no omitempty,
// so before this every user answer said false.
func TestGet_PublishesNoKeyAUserEntityNeverSends(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, fullUserJSON)
	}))
	out, err := Get(context.Background(), client, GetInput{UserID: 42})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal Get() output: %v", err)
	}
	var published map[string]any
	if err = json.Unmarshal(raw, &published); err != nil {
		t.Fatalf("unmarshal Get() output: %v", err)
	}
	for _, key := range []string{"skype", "extern_uid", "provider", "can_create_organization"} {
		t.Run(key, func(t *testing.T) {
			if value, ok := published[key]; ok {
				t.Errorf("Get() published %s = %v, a key no user entity sends", key, value)
			}
		})
	}
}

// assertFullUserScalars verifies the additive scalar fields toOutput maps.
func assertFullUserScalars(t *testing.T, out Output) {
	t.Helper()
	if out.IsAuditor == nil || !*out.IsAuditor {
		t.Errorf("auditor not mapped: %+v", out)
	}
	if out.CurrentSignInIP != "10.0.0.1" || out.LastSignInIP != "10.0.0.2" {
		t.Errorf("sign-in IPs = %q/%q", out.CurrentSignInIP, out.LastSignInIP)
	}
	if out.ConfirmedAt == "" || out.LastSignInAt == "" || out.CurrentSignInAt == "" {
		t.Errorf("timestamps not mapped: %+v", out)
	}
	if out.Linkedin != "li" || out.Twitter != "tw" {
		t.Errorf("social scalars not mapped: %+v", out)
	}
	if out.SharedRunnersMinutesLimit != 100 || out.ExtraSharedRunnersMinutesLimit != 200 || out.NamespaceID != 7 {
		t.Errorf("runner/namespace fields not mapped: %+v", out)
	}
}

// assertFullUserSubObjects verifies the nested sub-objects toOutput maps.
func assertFullUserSubObjects(t *testing.T, out Output) {
	t.Helper()
	if len(out.Identities) != 1 || out.Identities[0].ExternUID != "u1" ||
		out.Identities[0].SAMLProviderID == nil || *out.Identities[0].SAMLProviderID != 5 {
		t.Errorf("identities = %+v, want u1 with the SAML provider 5 read off the capture", out.Identities)
	}
	if len(out.SCIMIdentities) != 1 || out.SCIMIdentities[0].GroupID != 9 {
		t.Errorf("scim identities = %+v", out.SCIMIdentities)
	}
	if len(out.CustomAttributes) != 1 || out.CustomAttributes[0].Key != "team" {
		t.Errorf("custom attributes = %+v", out.CustomAttributes)
	}
	if out.CreatedBy == nil || out.CreatedBy.Username != "root" {
		t.Errorf("created_by = %+v", out.CreatedBy)
	}
}

// TestToOutput_NilAndEmptySubObjects covers the nil-User short-circuit and the
// empty-slice / nil-element paths of the sub-object converters.
func TestToOutput_NilAndEmptySubObjects(t *testing.T) {
	if got := toOutput(nil, toolutil.InstanceUserExtra{}); got.ID != 0 {
		t.Errorf("toOutput(nil) = %+v, want zero", got)
	}
	if got := toIdentityOutputs([]*gl.UserIdentity{}, toolutil.UserExtra{}); got != nil {
		t.Errorf("toIdentityOutputs(empty) = %+v, want nil", got)
	}
	if got := toIdentityOutputs([]*gl.UserIdentity{nil}, toolutil.UserExtra{}); got != nil {
		t.Errorf("toIdentityOutputs([nil]) = %+v, want nil", got)
	}
	if got := toCustomAttributeOutputs([]*gl.CustomAttribute{}); got != nil {
		t.Errorf("toCustomAttributeOutputs(empty) = %+v, want nil", got)
	}
	if got := toCustomAttributeOutputs([]*gl.CustomAttribute{nil}); got != nil {
		t.Errorf("toCustomAttributeOutputs([nil]) = %+v, want nil", got)
	}
	if got := toBasicUserOutput(nil); got != nil {
		t.Errorf("toBasicUserOutput(nil) = %+v, want nil", got)
	}
}

// TestList_AllFilters exercises every new ListUsers filter and keyset option so
// the option-wiring branches are covered, asserting the resulting query string.
func TestList_AllFilters(t *testing.T) {
	var query url.Values
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/users" {
			query = r.URL.Query()
			testutil.RespondJSON(w, http.StatusOK, `[`+fullUserJSON+`]`)
			return
		}
		http.NotFound(w, r)
	}))

	bt := true
	_, err := List(context.Background(), client, ListInput{
		Search: "alice", Username: "alice", Active: &bt, Blocked: &bt, External: &bt,
		Admins: &bt, Humans: &bt, ExcludeActive: &bt, ExcludeExternal: &bt, ExcludeHumans: &bt,
		ExcludeInternal: &bt, WithoutProjects: &bt, WithoutProjectBots: &bt, WithCustomAttributes: &bt,
		TwoFactor: "enabled", ExternUID: "uid", Provider: "ldap", PublicEmail: "p@x.test",
		CreatedAfter: "2026-01-01T00:00:00Z", CreatedBefore: "2026-12-31T00:00:00Z",
		OrderBy: "id", Sort: "desc",
		Page: 1, PerPage: 20,
		Pagination: "keyset", PageToken: "100",
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	for _, key := range []string{
		"admins", "humans", "exclude_active", "exclude_external", "exclude_humans",
		"exclude_internal", "without_projects", "without_project_bots", "with_custom_attributes",
		"two_factor", "extern_uid", "provider", "public_email", "created_after", "created_before",
		"pagination", "page_token",
	} {
		t.Run(key, func(t *testing.T) {
			if query.Get(key) == "" {
				t.Errorf("query missing %q: %v", key, query.Encode())
			}
		})
	}
}

// TestListContributionEvents_Scope_SendsNoOrderBy covers the scope filter on
// the contribution events list and holds it to sending no order_by, which the
// route does not declare (issue 1670).
func TestListContributionEvents_Scope_SendsNoOrderBy(t *testing.T) {
	var query url.Values
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/users/42/events" {
			query = r.URL.Query()
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := ListContributionEvents(context.Background(), client, ListContributionEventsInput{
		UserID: "42",
		Scope:  "all",
	})
	if err != nil {
		t.Fatalf("ListContributionEvents() unexpected error: %v", err)
	}
	if query.Get("scope") != "all" {
		t.Errorf("query = %v, want scope=all", query.Encode())
	}
	if query.Has("order_by") {
		t.Errorf("order_by = %q, want it absent", query.Get("order_by"))
	}
}

// TestListSSHKeys_SendsNoOrdering verifies that the current user's SSH key
// list sends no order_by or sort, which the route does not declare
// (issue 1670).
func TestListSSHKeys_SendsNoOrdering(t *testing.T) {
	var query url.Values
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/user/keys" {
			query = r.URL.Query()
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{})
	if err != nil {
		t.Fatalf("ListSSHKeys() unexpected error: %v", err)
	}
	if query.Has("order_by") || query.Has("sort") {
		t.Errorf("query = %v, want no order_by or sort", query.Encode())
	}
}

// TestList_KeysetPage_FollowsTheNextPageToken verifies that the instance's
// user list, which GitLab pages by cursor under keyset pagination, can be
// followed past its first page through the next_page_token it publishes
// (issue 1165).
func TestList_KeysetPage_FollowsTheNextPageToken(t *testing.T) {
	listing := &testutil.KeysetListing{
		Path: "/api/v4/users", Param: "cursor", Value: "eyJpZCI6IjIifQ",
		First:  `[{"id":1,"username":"a"},{"id":2,"username":"b"}]`,
		Second: `[{"id":3,"username":"c"}]`,
	}
	client := testutil.NewTestClient(t, listing)
	testutil.FollowKeyset(t, listing, func(token string) (testutil.KeysetPage, error) {
		out, err := List(t.Context(), client, ListInput{
			Pagination: "keyset",
			PageToken:  token,
		})
		return testutil.KeysetPage{Token: out.Pagination.NextPageToken, HasMore: out.Pagination.HasMore, Rows: len(out.Users)}, err
	})
}

// TestList_KeysetPageWithOtherFilters_SendsTheLinkAlone verifies that a page
// read through a next_page_token is asked for exactly as GitLab's link writes
// it: a filter the caller changed or added on the way is not sent, since it
// would move the cursor's own listing under it.
func TestList_KeysetPageWithOtherFilters_SendsTheLinkAlone(t *testing.T) {
	client, sent := testutil.RecordQueries(t, `[]`)
	_, err := List(t.Context(), client, ListInput{
		SkipLDAP:   new(false),
		Auditors:   new(true),
		Pagination: "keyset",
		PageToken:  "https://gitlab.example.com/api/v4/users?cursor=eyJpZCI6IjIifQ&pagination=keyset&skip_ldap=true",
	})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if got, _ := sent.Param("skip_ldap"); got != "true" {
		t.Errorf("skip_ldap = %q, want the true of the link", got)
	}
	if got, isSent := sent.Param("auditors"); isSent {
		t.Errorf("auditors = %q was sent, and the link does not carry it", got)
	}
	if got, _ := sent.Param("cursor"); got != "eyJpZCI6IjIifQ" {
		t.Errorf("cursor = %q, want the one of the link", got)
	}
}

// TestListContributionEvents_EmbeddedAuthor_IsPublishedWhole pins that the
// author of a user's contribution event, which GitLab renders with UserBasic,
// carries the public_email and locked client-go's BasicUser does not model.
func TestListContributionEvents_EmbeddedAuthor_IsPublishedWhole(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/users/7/events" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"action_name":"pushed to","author_id":7,"author":`+testutil.EmbeddedUserJSON+`}]`)
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "list", Users: 1, Call: func() (any, error) {
			return ListContributionEvents(t.Context(), client, ListContributionEventsInput{UserID: "7"})
		}},
	})
}

// TestUserHandlers_EmbeddedCreator_IsPublishedWhole pins that the user who
// created an account, which GitLab renders with UserBasic, carries the
// public_email, locked and custom_attributes client-go's BasicUser does not
// model, on the handlers that answer with one user and on the list.
func TestUserHandlers_EmbeddedCreator_IsPublishedWhole(t *testing.T) {
	const attributes = `"custom_attributes":[{"key":"team","value":"infra"}]`
	creator := strings.TrimSuffix(testutil.EmbeddedUserJSON, "}") + "," + attributes + "}"
	user := `{"id":10,"username":"alice","created_by":` + creator + `}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/users" {
			testutil.RespondJSON(w, http.StatusOK, "["+user+"]")
			return
		}
		testutil.RespondJSON(w, http.StatusOK, user)
	}))
	cases := []testutil.EmbeddedUserCase{
		{Name: "current", Users: 1, Call: func() (any, error) { return Current(t.Context(), client, CurrentInput{}) }},
		{Name: "get", Users: 1, Call: func() (any, error) { return Get(t.Context(), client, GetInput{UserID: 10}) }},
		{Name: "list", Users: 1, Call: func() (any, error) { return List(t.Context(), client, ListInput{}) }},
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
			if got := strings.Count(string(raw), attributes); got != 1 {
				t.Errorf("%s output %s carries the creator's custom attributes %d times, want 1", tc.Name, raw, got)
			}
		})
	}
}
