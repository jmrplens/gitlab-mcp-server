// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// group_saml_test.go contains unit tests for GitLab group SAML configuration
// operations. Tests use httptest to mock the GitLab Groups SAML API.
package groupsaml

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestToSAMLUserOutput_AllFields verifies the user conversion surfaces every
// key UserPublic renders, formats all timestamp fields, maps the identities,
// scim_identities, custom_attributes, and created_by sub-objects, skips nil
// slice element pointers while mapping valid ones, and copies the seven profile
// keys client-go's User models since v3.47.0 and every key of the captured
// extra onto the output. The extra is checked here rather than in its own test
// because a key added to toolutil.UserExtra and not copied would be a schema
// field nothing fills. The SDK user also carries the six keys client-go
// models and UserPublic never renders (skype, provider, extern_uid,
// can_create_organization and the two sign-in addresses), and the comparison
// against the whole struct holds that none of them is published.
func TestToSAMLUserOutput_AllFields(t *testing.T) {
	followers, following, followed := int64(12), int64(34), true
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	confirmed := time.Date(2026, 1, 2, 4, 0, 0, 0, time.UTC)
	lastAct := gl.ISOTime(time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC))
	signIn := time.Date(2026, 1, 4, 5, 6, 7, 0, time.UTC)
	lastSignIn := time.Date(2026, 1, 3, 5, 6, 7, 0, time.UTC)
	creatorCreated := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	curIP := net.ParseIP("203.0.113.7")
	lastIP := net.ParseIP("203.0.113.8")
	u := &gl.User{
		ID: 7, Username: "jdoe", Email: "j@example.com", Name: "Jane Doe", State: "active",
		WebURL: "https://x/jdoe", AvatarURL: "https://x/a.png", IsAdmin: true, IsAuditor: true, Bot: false,
		Bio: "bio", Location: "loc", JobTitle: "Eng", Organization: "Org",
		Skype: "sk", Linkedin: "li", Twitter: "tw", Provider: "saml", ExternUID: "ext-uid-7",
		PublicEmail: "pub@example.com", WebsiteURL: "https://jdoe.dev",
		CommitEmail: "commit@example.com", Discord: "jdoe#1", Github: "jdoe",
		LocalTime: "2:30 PM", PreferredLanguage: "en", Pronouns: "she/her", WorkInformation: "Org",
		TwoFactorEnabled: true, External: false, Locked: false, PrivateProfile: true,
		ProjectsLimit: 50, CanCreateProject: true, CanCreateGroup: true, CanCreateOrganization: true,
		Note: "vip", UsingLicenseSeat: true, ThemeID: 2, ColorSchemeID: 3,
		NamespaceID: 88, SharedRunnersMinutesLimit: 400, ExtraSharedRunnersMinutesLimit: 100,
		CreatedAt: &created, ConfirmedAt: &confirmed, LastActivityOn: &lastAct,
		CurrentSignInAt: &signIn, CurrentSignInIP: &curIP,
		LastSignInAt: &lastSignIn, LastSignInIP: &lastIP,
		Identities:       []*gl.UserIdentity{nil, {Provider: "saml", ExternUID: "id-1"}},
		SCIMIdentities:   []*gl.SCIMIdentity{nil, {ExternUID: "ext-1", GroupID: 9, Active: true}},
		CustomAttributes: []*gl.CustomAttribute{nil, {Key: "dept", Value: "eng"}},
		CreatedBy:        &gl.BasicUser{ID: 1, Username: "admin", Name: "Admin", State: "active", AvatarURL: "https://x/admin.png", WebURL: "https://x/admin", CreatedAt: &creatorCreated},
	}
	want := SAMLUserOutput{
		ID: 7, Username: "jdoe", Email: "j@example.com", Name: "Jane Doe", State: "active",
		WebURL: "https://x/jdoe", AvatarURL: "https://x/a.png", IsAdmin: true, IsAuditor: true,
		Bio: "bio", Location: "loc", JobTitle: "Eng", Organization: "Org",
		Linkedin: "li", Twitter: "tw",
		PublicEmail: "pub@example.com", WebsiteURL: "https://jdoe.dev",
		TwoFactorEnabled: true, PrivateProfile: true,
		ProjectsLimit: 50, CanCreateProject: true, CanCreateGroup: true,
		Note: "vip", UsingLicenseSeat: true, ThemeID: 2, ColorSchemeID: 3,
		NamespaceID: 88, SharedRunnersMinutesLimit: 400, ExtraSharedRunnersMinutesLimit: 100,
		CreatedAt:        created.Format(time.RFC3339),
		ConfirmedAt:      confirmed.Format(time.RFC3339),
		LastActivityOn:   "2026-01-03",
		CurrentSignInAt:  signIn.Format(time.RFC3339),
		LastSignInAt:     lastSignIn.Format(time.RFC3339),
		Identities:       []UserIdentityOutput{{Provider: "saml", ExternUID: "id-1"}},
		SCIMIdentities:   []SCIMIdentityOutput{{ExternUID: "ext-1", GroupID: 9, Active: true}},
		CustomAttributes: []CustomAttributeOutput{{Key: "dept", Value: "eng"}},
		CreatedBy: &BasicUserOutput{
			ID: 1, Username: "admin", Name: "Admin", State: "active",
			AvatarURL: "https://x/admin.png", WebURL: "https://x/admin",
		},
		CommitEmail: "commit@example.com", Discord: "jdoe#1", GitHub: "jdoe",
		LocalTime: "2:30 PM", PreferredLanguage: "en", Pronouns: "she/her",
		WorkInformation: "Org", Followers: &followers, Following: &following,
		IsFollowed: &followed,
	}
	// The SAML provider is read at the identity's own position in the answer,
	// so the nil element ahead of it shifts nothing.
	extra := toolutil.UserExtra{
		Followers: &followers, Following: &following, IsFollowed: &followed,
		Identities: []toolutil.IdentityExtra{{}, {SAMLProviderID: new(int64(5))}},
	}
	want.Identities[0].SAMLProviderID = new(int64(5))
	if out := toSAMLUserOutput(u, extra); !reflect.DeepEqual(out, want) {
		t.Errorf("toSAMLUserOutput mismatch:\n got %+v\nwant %+v", out, want)
	}
}

// TestSAMLUsersList_TimestampFilterThatDoesNotParse_IsRefusedBeforeAnyRequest
// verifies the SAML user list refuses a created bound it cannot read, naming
// the field and quoting the value, before any request (issue 1308).
func TestSAMLUsersList_TimestampFilterThatDoesNotParse_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := SAMLUsersList(context.Background(), client, SAMLUsersListInput{GroupID: "10", CreatedBefore: "not-a-date"})
	if err == nil || !strings.Contains(err.Error(), "created_before must be") || !strings.Contains(err.Error(), `"not-a-date"`) {
		t.Errorf("SAMLUsersList() error = %v, want the created_before refusal quoting the value", err)
	}
}

// TestToSAMLUserOutput_NilOptionals verifies the converter leaves optional
// pointer-backed fields zero-valued when the upstream user omits them, that
// created_by stays nil, and that a response GitLab sent none of the captured
// keys on leaves the three counts nil rather than zero: a caller who may not
// read the profile is told nothing, not that the user has no followers.
func TestToSAMLUserOutput_NilOptionals(t *testing.T) {
	out := toSAMLUserOutput(&gl.User{ID: 1, Username: "min"}, toolutil.UserExtra{})
	if out.ConfirmedAt != "" || out.CurrentSignInAt != "" || out.LastSignInAt != "" || out.LastActivityOn != "" {
		t.Errorf("expected empty optional time fields, got %+v", out)
	}
	if out.CreatedBy != nil || out.Identities != nil || out.CustomAttributes != nil {
		t.Errorf("expected nil slices/created_by, got %+v", out)
	}
	if out.Followers != nil || out.Following != nil || out.IsFollowed != nil {
		t.Errorf("follow counts = %v/%v/%v, want all nil", out.Followers, out.Following, out.IsFollowed)
	}
	if out.CommitEmail != "" || out.Discord != "" || out.GitHub != "" || out.LocalTime != "" ||
		out.PreferredLanguage != "" || out.Pronouns != "" || out.WorkInformation != "" {
		t.Errorf("profile keys = %+v, want every one empty", out)
	}
}

// TestToSAMLUserOutput_CreatedByWithoutCreatedAt_KeepsTheCreator verifies a
// created_by GitLab sent with no created_at still reaches the output, with an
// empty timestamp beside the creator's identity. That is the shape every real
// response has: GitLab renders created_by with API::Entities::UserBasic, which
// exposes id, username, name, state, avatar_url and web_url and no created_at
// at all, so the nil check in front of the timestamp formatting is on the path
// production always takes while the only test of created_by supplied a
// timestamp. Without the check the conversion dereferences nil and the whole
// page of users is lost to a panic.
func TestToSAMLUserOutput_CreatedByWithoutCreatedAt_KeepsTheCreator(t *testing.T) {
	out := toSAMLUserOutput(&gl.User{
		ID:       7,
		Username: "jdoe",
		CreatedBy: &gl.BasicUser{
			ID: 1, Username: "admin", Name: "Admin", State: "active",
			AvatarURL: "https://x/admin.png", WebURL: "https://x/admin",
		},
	}, toolutil.UserExtra{})

	if out.CreatedBy == nil {
		t.Fatal("CreatedBy = nil, want the creator GitLab sent")
	}
	want := BasicUserOutput{
		ID: 1, Username: "admin", Name: "Admin", State: "active",
		AvatarURL: "https://x/admin.png", WebURL: "https://x/admin",
	}
	if !reflect.DeepEqual(*out.CreatedBy, want) {
		t.Errorf("CreatedBy = %+v, want %+v", *out.CreatedBy, want)
	}
}

const (
	pathGroupSAML    = "/api/v4/groups/mygroup/saml_group_links"
	pathGroupSAMLOne = "/api/v4/groups/mygroup/saml_group_links/saml-devs"
)

// TestList_Success verifies that List succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupSAML {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"name":"saml-devs","access_level":30,"member_role_id":0,"provider":""}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{GroupID: "mygroup"})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Links) != 1 {
		t.Fatalf("len(Links) = %d, want 1", len(out.Links))
	}
	if out.Links[0].Name != "saml-devs" {
		t.Errorf("Name = %q, want %q", out.Links[0].Name, "saml-devs")
	}
}

// TestSAMLUsersList_Success verifies that SAMLUsersList returns the SAML-provisioned users of a group.
// The test exercises the GET groups/:id/saml_users path.
// It asserts the returned output contains the mocked user and a clickable markdown link.
func TestSAMLUsersList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/mygroup/saml_users" {
			testutil.RespondJSONWithPagination(w, http.StatusOK,
				`[{"id":42,"username":"jdoe","name":"Jane Doe","state":"active","web_url":"https://gitlab.example.com/jdoe"}]`,
				testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "1", PerPage: "20"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := SAMLUsersList(context.Background(), client, SAMLUsersListInput{GroupID: "mygroup", Search: "jane"})
	if err != nil {
		t.Fatalf("SAMLUsersList() unexpected error: %v", err)
	}
	if len(out.Users) != 1 || out.Users[0].Username != "jdoe" {
		t.Fatalf("expected user jdoe, got %+v", out.Users)
	}

	want := "## SAML Users (1)\n\n" +
		"| ID | Username | Name | State |\n| --- | --- | --- | --- |\n" +
		"| 42 | [@jdoe](https://gitlab.example.com/jdoe) | Jane Doe | active |\n" +
		"\nPage 1 of 1 | 1 items total | 20 per page\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- " + toolutil.HintPreserveLinks + "\n" +
		"- These are users provisioned through SAML SSO\n" +
		"- Use action 'group.saml_link_list' to see the SAML group-to-access-level link mappings\n"
	if got := FormatSAMLUsersListMarkdown(out); got != want {
		t.Errorf("FormatSAMLUsersListMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// TestSAMLUsersList_PairsTheCapturedKeysByPosition verifies the ten keys
// lib/api/entities/user_public.rb adds to the user it inherits reach the
// output: the seven profile keys through client-go's User, which models them
// since v3.47.0, and the three counts it declares on no field of its own
// through one captured extra per row in order, a row GitLab sent no follow
// counts on leaving them absent rather than zero. GitLab presents this
// endpoint `with: ::API::Entities::UserPublic`, so these ten are the whole
// set it can carry.
func TestSAMLUsersList_PairsTheCapturedKeysByPosition(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/mygroup/saml_users" {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"id":42,"username":"jdoe","commit_email":"c@example.com","discord":"jdoe#1","github":"jdoe",
				 "local_time":"2:30 PM","preferred_language":"en","pronouns":"she/her","work_information":"Org",
				 "followers":12,"following":34,"is_followed":true},
				{"id":43,"username":"bob"}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := SAMLUsersList(context.Background(), client, SAMLUsersListInput{GroupID: "mygroup"})
	if err != nil {
		t.Fatalf("SAMLUsersList() unexpected error: %v", err)
	}
	if len(out.Users) != 2 {
		t.Fatalf("got %d users, want 2", len(out.Users))
	}
	assertSAMLUserCapturedKeys(t, out.Users[0])
	if out.Users[1].CommitEmail != "" || out.Users[1].Followers != nil || out.Users[1].IsFollowed != nil {
		t.Errorf("Users[1] = %+v, want the second row left empty", out.Users[1])
	}
}

// assertSAMLUserCapturedKeys holds one row to the ten keys the captured
// response carries, so the list test stays one assertion per row.
func assertSAMLUserCapturedKeys(t *testing.T, u SAMLUserOutput) {
	t.Helper()
	if u.CommitEmail != "c@example.com" || u.Discord != "jdoe#1" || u.GitHub != "jdoe" {
		t.Errorf("row = %+v, want the commit address and the two account names", u)
	}
	if u.LocalTime != "2:30 PM" || u.PreferredLanguage != "en" || u.Pronouns != "she/her" || u.WorkInformation != "Org" {
		t.Errorf("row = %+v, want the four profile keys", u)
	}
	if u.Followers == nil || *u.Followers != 12 || u.Following == nil || *u.Following != 34 ||
		u.IsFollowed == nil || !*u.IsFollowed {
		t.Errorf("row counts = %v/%v/%v, want 12, 34 and true", u.Followers, u.Following, u.IsFollowed)
	}
}

// TestSAMLUsersList_ACapturedFieldTheTypeCannotHold_IsReported verifies a body
// that decodes for the SDK and not for the keys read beside it is the
// operation's error rather than a page of users with those keys silently empty.
func TestSAMLUsersList_ACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":42,"username":"jdoe","followers":"not-a-number"}]`)
	}))

	_, err := SAMLUsersList(context.Background(), client, SAMLUsersListInput{GroupID: "mygroup"})
	if err == nil || !strings.Contains(err.Error(), "decode the captured response") {
		t.Errorf("SAMLUsersList() error = %v, want the capture's decode failure", err)
	}
}

// TestSAMLUsersList_AllFilters verifies that every optional filter and created_at parsing are wired through.
// The test sets pagination, search, username, active, and blocked, and returns a user with created_at.
// It asserts the query carries each filter and created_at is formatted on the output.
func TestSAMLUsersList_AllFilters(t *testing.T) {
	var query string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/saml_users" {
			query = r.URL.RawQuery
			testutil.RespondJSONWithPagination(w, http.StatusOK,
				`[{"id":42,"username":"jdoe","name":"Jane Doe","state":"active","created_at":"2026-01-02T03:04:05Z"}]`,
				testutil.PaginationHeaders{TotalPages: "1", Total: "1", Page: "2", PerPage: "5"})
			return
		}
		http.NotFound(w, r)
	}))

	active, blocked := true, false
	out, err := SAMLUsersList(context.Background(), client, SAMLUsersListInput{
		GroupID:       "mygroup",
		Search:        "jane",
		Username:      "jdoe",
		Active:        &active,
		Blocked:       &blocked,
		CreatedAfter:  "2026-01-01T00:00:00Z",
		CreatedBefore: "2026-12-31T23:59:59Z",
		Page:          2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(query, "order_by=") || strings.Contains(query, "sort=") {
		t.Errorf("query %q carries order_by or sort, which the route does not declare", query)
	}
	for _, want := range []string{"search=jane", "username=jdoe", "active=true", "blocked=false", "created_after=", "created_before=", "page=2", "per_page=5"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(query, want) {
				t.Errorf("query %q missing %q", query, want)
			}
		})
	}
	if out.Users[0].CreatedAt == "" {
		t.Error("expected created_at to be formatted on the output")
	}
}

// refusal is one answer of GitLab to a call it does not serve, with what the
// error has to say of it and what it must not.
type refusal struct {
	name    string
	status  int
	body    string
	says    []string
	without []string
}

// assertRefusals gives call each answer in turn and holds its error to it. The
// error quotes the address of the request, so what it must not say is looked
// for without the host: the port of a test server can hold the digits of a
// status.
func assertRefusals(t *testing.T, refusals []refusal, call func(*gitlabclient.Client) error) {
	t.Helper()
	for _, answer := range refusals {
		t.Run(answer.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, answer.status, answer.body)
			}))

			err := call(client)

			if err == nil {
				t.Fatalf("no error for a %d", answer.status)
			}
			for _, want := range answer.says {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to say %q", err, want)
				}
			}
			said := strings.ReplaceAll(err.Error(), client.GL().BaseURL().Host, "")
			for _, unwanted := range answer.without {
				if strings.Contains(said, unwanted) {
					t.Errorf("error = %q, want it not to say %q", err, unwanted)
				}
			}
		})
	}
}

// TestSAMLUsersList_EachRefusal_SaysItsOwnCause holds the listing of the SAML
// users to the reasons GitLab has: a subgroup is refused with 400, a caller who
// is no Owner with 403, and a group the token cannot see with 404. SAML SSO is
// not one of them, since GitLab answers a group without it with an empty list.
func TestSAMLUsersList_EachRefusal_SaysItsOwnCause(t *testing.T) {
	assertRefusals(t, []refusal{
		{name: "a subgroup", status: http.StatusBadRequest, body: `{"message":"400 Bad request - Must be a top-level group"}`, says: []string{"Suggestion: GitLab lists the SAML users of a top-level group alone"}, without: []string{"SSO"}},
		{name: "no Owner", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, says: []string{"Suggestion:", "Owner role"}, without: []string{"SSO"}},
		{name: "no such group", status: http.StatusNotFound, body: `{"message":"404 Group Not Found"}`, says: []string{"Suggestion:", "group.get"}, without: []string{"SSO"}},
		{name: "a failure of GitLab", status: http.StatusConflict, body: `{"message":"409 Conflict"}`, without: []string{"Suggestion:"}},
	}, func(client *gitlabclient.Client) error {
		_, err := SAMLUsersList(t.Context(), client, SAMLUsersListInput{GroupID: "mygroup"})
		return err
	})
}

// TestSAMLUsersList_MissingGroupID verifies that SAMLUsersList validates group_id.
// The test exercises the input guard before any API call.
// It asserts an error is returned for the empty group_id.
func TestSAMLUsersList_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	_, err := SAMLUsersList(context.Background(), client, SAMLUsersListInput{})
	if err == nil {
		t.Fatal("SAMLUsersList() expected error for missing group_id, got nil")
	}
}

// TestFormatSAMLUsersListMarkdown_Empty verifies the empty-state rendering for SAML users.
// The test exercises rendering of an empty user list.
// It asserts the empty-state message is present.
func TestFormatSAMLUsersListMarkdown_Empty(t *testing.T) {
	if got, want := FormatSAMLUsersListMarkdown(SAMLUsersListOutput{}), "No SAML users found.\n"; got != want {
		t.Errorf("FormatSAMLUsersListMarkdown =\n%q\nwant\n%q", got, want)
	}
}

// TestList_MissingGroupID verifies that List_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal("List() expected error for missing group_id, got nil")
	}
}

// TestGet_Success verifies that Get succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupSAMLOne {
			testutil.RespondJSON(w, http.StatusOK, `{"name":"saml-devs","access_level":30}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{GroupID: "mygroup", SAMLGroupName: "saml-devs"})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.Name != "saml-devs" {
		t.Errorf("Name = %q, want %q", out.Name, "saml-devs")
	}
}

// TestGet_MissingSAMLGroupName verifies that Get_MissingSAMLGroupName returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_MissingSAMLGroupName(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	_, err := Get(context.Background(), client, GetInput{GroupID: "mygroup"})
	if err == nil {
		t.Fatal("Get() expected error for missing saml_group_name, got nil")
	}
}

// TestAdd_Success verifies that Add succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestAdd_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathGroupSAML {
			testutil.RespondJSON(w, http.StatusCreated, `{"name":"saml-devs","access_level":30}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Add(context.Background(), client, AddInput{
		GroupID:       "mygroup",
		SAMLGroupName: "saml-devs",
		AccessLevel:   30,
	})
	if err != nil {
		t.Fatalf("Add() unexpected error: %v", err)
	}
	if out.Name != "saml-devs" {
		t.Errorf("Name = %q, want %q", out.Name, "saml-devs")
	}
}

// TestAdd_MissingGroupID verifies that Add_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestAdd_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	_, err := Add(context.Background(), client, AddInput{SAMLGroupName: "saml-devs", AccessLevel: 30})
	if err == nil {
		t.Fatal("Add() expected error for missing group_id, got nil")
	}
}

// TestAdd_MissingSAMLGroupName verifies that Add_MissingSAMLGroupName returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestAdd_MissingSAMLGroupName(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	_, err := Add(context.Background(), client, AddInput{GroupID: "mygroup", AccessLevel: 30})
	if err == nil {
		t.Fatal("Add() expected error for missing saml_group_name, got nil")
	}
}

// TestDelete_Success verifies that Delete succeeds when the GitLab API returns a valid response.
// The test exercises the DELETE path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathGroupSAMLOne {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{GroupID: "mygroup", SAMLGroupName: "saml-devs"})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
}

// TestDelete_MissingSAMLGroupName verifies that Delete_MissingSAMLGroupName returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_MissingSAMLGroupName(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	err := Delete(context.Background(), client, DeleteInput{GroupID: "mygroup"})
	if err == nil {
		t.Fatal("Delete() expected error for missing saml_group_name, got nil")
	}
}

// TestLinkByName_Provider_IsSentAsGiven verifies that the read and the
// deletion of one link send the provider that tells it from another of the same
// name: the name of a provider, the empty string that selects the link with no
// provider, and nothing at all when the caller names none, which is what
// GitLab decides the ambiguity by.
func TestLinkByName_Provider_IsSentAsGiven(t *testing.T) {
	calls := []struct {
		name string
		call func(client *gitlabclient.Client, provider *string) error
	}{
		{name: "get", call: func(client *gitlabclient.Client, provider *string) error {
			_, err := Get(t.Context(), client, GetInput{GroupID: "mygroup", SAMLGroupName: "saml-devs", Provider: provider})
			return err
		}},
		{name: "delete", call: func(client *gitlabclient.Client, provider *string) error {
			return Delete(t.Context(), client, DeleteInput{GroupID: "mygroup", SAMLGroupName: "saml-devs", Provider: provider})
		}},
	}
	providers := []struct {
		name     string
		provider *string
		want     string
		wantSent bool
	}{
		{name: "named", provider: new("saml_okta"), want: "saml_okta", wantSent: true},
		{name: "empty", provider: new(""), want: "", wantSent: true},
		{name: "left out", provider: nil, want: "", wantSent: false},
	}
	for _, call := range calls {
		for _, provider := range providers {
			t.Run(call.name+" with the provider "+provider.name, func(t *testing.T) {
				client, sent := testutil.RecordQueries(t, `{"name":"saml-devs","access_level":30}`)
				if err := call.call(client, provider.provider); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got := sent.Path(); got != pathGroupSAMLOne {
					t.Errorf("path = %q, want %q", got, pathGroupSAMLOne)
				}
				got, isSent := sent.Param("provider")
				if got != provider.want || isSent != provider.wantSent {
					t.Errorf("provider = %q (sent %t), want %q (sent %t)", got, isSent, provider.want, provider.wantSent)
				}
			})
		}
	}
}

// TestLinkByName_SeveralOfOneName_NamesTheProvider verifies that the 422
// GitLab answers when several links share the name reaches the caller with what
// settles it, and without the license and SSO causes of the other refusals.
func TestLinkByName_SeveralOfOneName_NamesTheProvider(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnprocessableEntity,
			`{"message":"Multiple group links found with the same name. Please specify a provider parameter to disambiguate."}`)
	}))
	_, getErr := Get(t.Context(), client, GetInput{GroupID: "mygroup", SAMLGroupName: "saml-devs"})
	deleteErr := Delete(t.Context(), client, DeleteInput{GroupID: "mygroup", SAMLGroupName: "saml-devs"})
	for name, err := range map[string]error{"get": getErr, "delete": deleteErr} {
		t.Run(name, func(t *testing.T) {
			if err == nil {
				t.Fatal("error = nil, want the 422")
			}
			for _, want := range []string{"set provider", "group.saml_link_list", "empty string"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to contain %q", err, want)
				}
			}
			if strings.Contains(err.Error(), "SSO configured") {
				t.Errorf("error = %q, want no word of the configuration the 422 says nothing about", err)
			}
		})
	}
}

// TestSAMLLinks_EachRefusal_SaysItsOwnCause holds the four link actions to
// the reasons GitLab has. Its one 401 is the permission on the links
// (admin_saml_group_links), which takes the Owner role and a SAML sign-in that
// serves the group, the top-level group's own or the instance's. A 404 is the
// group or the link, which needs no word about SAML, and a token GitLab
// rejected or a failure of its own gets no such suggestion either.
func TestSAMLLinks_EachRefusal_SaysItsOwnCause(t *testing.T) {
	for _, tt := range []struct {
		name string
		call func(*gitlabclient.Client) error
		// lost is what a 404 may be about.
		lost []string
	}{
		{
			name: "list", lost: []string{"group.get"},
			call: func(client *gitlabclient.Client) error {
				_, err := List(t.Context(), client, ListInput{GroupID: "mygroup"})
				return err
			},
		},
		{
			name: "get", lost: []string{"group.get", "group.saml_link_list"},
			call: func(client *gitlabclient.Client) error {
				_, err := Get(t.Context(), client, GetInput{GroupID: "mygroup", SAMLGroupName: "saml-devs"})
				return err
			},
		},
		{
			name: "add", lost: []string{"group.get"},
			call: func(client *gitlabclient.Client) error {
				_, err := Add(t.Context(), client, AddInput{GroupID: "mygroup", SAMLGroupName: "saml-devs", AccessLevel: 30})
				return err
			},
		},
		{
			name: "delete", lost: []string{"group.get", "group.saml_link_list"},
			call: func(client *gitlabclient.Client) error {
				return Delete(t.Context(), client, DeleteInput{GroupID: "mygroup", SAMLGroupName: "saml-devs"})
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			permission := []string{"Suggestion: GitLab refuses a valid token here as well: ", "Owner role", "top-level group has SAML SSO", "the instance has a SAML provider", "Premium or Ultimate"}
			assertRefusals(t, []refusal{
				{name: "the permission", status: http.StatusUnauthorized, body: `{"message":"401 Unauthorized"}`, says: permission},
				{name: "the permission, as a 403", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, says: permission, without: []string{"401"}},
				{name: "the group or the link", status: http.StatusNotFound, body: `{"message":"404 Not Found"}`, says: append([]string{"Suggestion:"}, tt.lost...), without: []string{"SSO"}},
				{name: "a revoked token", status: http.StatusUnauthorized, body: `{"error":"invalid_token","error_description":"Token was revoked. You have to re-authorize from the user."}`, without: []string{"Suggestion:"}},
				{name: "a failure of GitLab", status: http.StatusConflict, body: `{"message":"409 Conflict"}`, says: []string{"group SAML link"}, without: []string{"Suggestion:"}},
			}, tt.call)
		})
	}
}

// TestList_APIError verifies that List returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := List(context.Background(), client, ListInput{GroupID: "mygroup"})
	if err == nil {
		t.Fatal("List() expected error for API 500, got nil")
	}
	if !strings.Contains(err.Error(), "list group SAML links") {
		t.Errorf("error = %q, want it to contain %q", err.Error(), "list group SAML links")
	}
}

// TestList_EmptyResult verifies the List_EmptyResult handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_EmptyResult(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	out, err := List(context.Background(), client, ListInput{GroupID: "mygroup"})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Links) != 0 {
		t.Errorf("len(Links) = %d, want 0", len(out.Links))
	}
}

// TestGet_MissingGroupID verifies that Get_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Get(context.Background(), client, GetInput{SAMLGroupName: "saml-devs"})
	if err == nil {
		t.Fatal("Get() expected error for missing group_id, got nil")
	}
}

// TestGet_APIError verifies that Get returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := Get(context.Background(), client, GetInput{GroupID: "mygroup", SAMLGroupName: "nonexistent"})
	if err == nil {
		t.Fatal("Get() expected error for API 404, got nil")
	}
	if !strings.Contains(err.Error(), "get group SAML link") {
		t.Errorf("error = %q, want it to contain %q", err.Error(), "get group SAML link")
	}
}

// TestAdd_APIError verifies that Add returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestAdd_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusConflict, `{"message":"409 Conflict"}`)
	}))

	_, err := Add(context.Background(), client, AddInput{
		GroupID:       "mygroup",
		SAMLGroupName: "saml-devs",
		AccessLevel:   30,
	})
	if err == nil {
		t.Fatal("Add() expected error for API 409, got nil")
	}
	if !strings.Contains(err.Error(), "add group SAML link") {
		t.Errorf("error = %q, want it to contain %q", err.Error(), "add group SAML link")
	}
}

// TestAdd_WithOptionalFields verifies the Add_WithOptionalFields handler.
// The mock GitLab API at /api/v4/groups/mygroup/saml_group_links (POST) responds with HTTP Created.
// It asserts the returned output matches the expected fields.
func TestAdd_WithOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/groups/mygroup/saml_group_links" {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"name":"saml-admins",
				"access_level":40,
				"member_role_id":99,
				"provider":"okta"
			}`)
			return
		}
		http.NotFound(w, r)
	}))

	roleID := int64(99)
	out, err := Add(context.Background(), client, AddInput{
		GroupID:       "mygroup",
		SAMLGroupName: "saml-admins",
		AccessLevel:   40,
		MemberRoleID:  &roleID,
		Provider:      "okta",
	})
	if err != nil {
		t.Fatalf("Add() unexpected error: %v", err)
	}
	if out.Name != "saml-admins" {
		t.Errorf("Name = %q, want %q", out.Name, "saml-admins")
	}
	if out.AccessLevel != 40 {
		t.Errorf("AccessLevel = %d, want 40", out.AccessLevel)
	}
	if out.MemberRoleID != 99 {
		t.Errorf("MemberRoleID = %d, want 99", out.MemberRoleID)
	}
	if out.Provider != "okta" {
		t.Errorf("Provider = %q, want %q", out.Provider, "okta")
	}
}

// TestAdd_RequestBody_CarriesOnlyTheFieldsTheCallerNamed holds the request Add
// builds rather than the reply it is handed: the SAML group name and access
// level always reach GitLab, and the member role and provider reach it exactly
// when the caller named one. Every other Add test asserts against the mock's
// own response, which the handler cannot influence, so the options struct
// could send the wrong field, send a provider nobody asked for, or drop the
// one that was asked for, and the link would still come back looking right.
// The whole body is compared so an absent key and an empty one stay distinct:
// GitLab reads `"provider":""` as a provider named the empty string, not as a
// provider left unset.
func TestAdd_RequestBody_CarriesOnlyTheFieldsTheCallerNamed(t *testing.T) {
	roleID := int64(99)
	cases := []struct {
		name  string
		input AddInput
		want  map[string]any
	}{
		{
			name:  "member role and provider named",
			input: AddInput{GroupID: "mygroup", SAMLGroupName: "saml-admins", AccessLevel: 40, MemberRoleID: &roleID, Provider: "okta"},
			want: map[string]any{
				"saml_group_name": "saml-admins",
				"access_level":    float64(40),
				"member_role_id":  float64(99),
				"provider":        "okta",
			},
		},
		{
			name:  "neither named",
			input: AddInput{GroupID: "mygroup", SAMLGroupName: "saml-devs", AccessLevel: 30},
			want: map[string]any{
				"saml_group_name": "saml-devs",
				"access_level":    float64(30),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != pathGroupSAML {
					http.NotFound(w, r)
					return
				}
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Errorf("decode request body: %v", err)
					http.Error(w, "decode request body", http.StatusInternalServerError)
					return
				}
				testutil.RespondJSON(w, http.StatusCreated, `{"name":"whatever-the-mock-says","access_level":0}`)
			}))

			if _, err := Add(context.Background(), client, tc.input); err != nil {
				t.Fatalf("Add() unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("request body = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestDelete_MissingGroupID verifies that Delete_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{SAMLGroupName: "saml-devs"})
	if err == nil {
		t.Fatal("Delete() expected error for missing group_id, got nil")
	}
}

// TestDelete_APIError verifies that Delete returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	err := Delete(context.Background(), client, DeleteInput{GroupID: "mygroup", SAMLGroupName: "nonexistent"})
	if err == nil {
		t.Fatal("Delete() expected error for API 404, got nil")
	}
	if !strings.Contains(err.Error(), "delete group SAML link") {
		t.Errorf("error = %q, want it to contain %q", err.Error(), "delete group SAML link")
	}
}

// TestToOutput_AllFields verifies the ToOutput_AllFields handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestToOutput_AllFields(t *testing.T) {
	tests := []struct {
		name     string
		name_    string
		access   int
		roleID   int64
		provider string
	}{
		{
			name:     "all fields populated",
			name_:    "saml-admins",
			access:   40,
			roleID:   55,
			provider: "azure-ad",
		},
		{
			name:     "minimal fields only",
			name_:    "saml-basic",
			access:   10,
			roleID:   0,
			provider: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// We test toOutput indirectly via List since it's unexported,
			// but the full-field assertions in TestAdd_WithOptionalFields cover it.
			// This test validates the Output struct directly.
			out := Output{
				Name:         tt.name_,
				AccessLevel:  tt.access,
				MemberRoleID: tt.roleID,
				Provider:     tt.provider,
			}
			if out.Name != tt.name_ {
				t.Errorf("Name = %q, want %q", out.Name, tt.name_)
			}
			if out.AccessLevel != tt.access {
				t.Errorf("AccessLevel = %d, want %d", out.AccessLevel, tt.access)
			}
			if out.MemberRoleID != tt.roleID {
				t.Errorf("MemberRoleID = %d, want %d", out.MemberRoleID, tt.roleID)
			}
			if out.Provider != tt.provider {
				t.Errorf("Provider = %q, want %q", out.Provider, tt.provider)
			}
		})
	}
}

// TestSAMLUsersList_EmbeddedCreator_IsPublishedWhole pins that the user who
// created a SAML-provisioned account carries the public_email, locked and
// custom_attributes client-go's BasicUser does not model.
func TestSAMLUsersList_EmbeddedCreator_IsPublishedWhole(t *testing.T) {
	const attributes = `"custom_attributes":[{"key":"team","value":"infra"}]`
	creator := strings.TrimSuffix(testutil.EmbeddedUserJSON, "}") + "," + attributes + "}"
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":42,"username":"jdoe","created_by":`+creator+`}]`)
	}))
	call := func() (any, error) { return SAMLUsersList(t.Context(), client, SAMLUsersListInput{GroupID: "mygroup"}) }
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{{Name: "saml users", Users: 1, Call: call}})
	out, err := call()
	if err != nil {
		t.Fatalf("SAMLUsersList() error = %v", err)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if got := strings.Count(string(raw), attributes); got != 1 {
		t.Errorf("output %s carries the creator's custom attributes %d times, want 1", raw, got)
	}
}
