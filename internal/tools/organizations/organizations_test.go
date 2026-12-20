// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// organizations_test.go covers the nine organization handlers: the route,
// method, query and body each sends, the entity it publishes, the refusals
// before any request, the hints GitLab's refusals carry, and the context
// each request carries.
package organizations

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// organizationBody is one API::Entities::Organizations::Organization.
const organizationBody = `{"id":2,"uuid":"0b5c","name":"Acme","path":"acme","description":"desc","visibility":"private",` +
	`"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-02T10:00:00Z","web_url":"https://gitlab.example/-/organizations/acme","avatar_url":""}`

// userBody is one API::Entities::Organizations::OrganizationUser.
const userBody = `{"user_id":7,"username":"jdoe","bot":false,"access_level":"owner"}`

// recorded is what one request carried.
type recorded struct {
	method, path, query, body, contentType string
}

// recordingClient answers every request with status and body and stores
// what the request carried.
func recordingClient(t *testing.T, status int, body string, got *atomic.Value) *gitlab.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		got.Store(recorded{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: string(sent), contentType: r.Header.Get("Content-Type")})
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
}

// TestOrganization_Writes_SendTheRouteAndBody holds each write to its verb,
// route and body.
func TestOrganization_Writes_SendTheRouteAndBody(t *testing.T) {
	tests := []struct {
		name     string
		response string
		call     func(context.Context, *gitlab.Client) error
		want     recorded
		inBody   []string
	}{
		{name: "create", response: organizationBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{Name: "Acme", Path: "acme", Description: "Acme's teams", Visibility: "private"})
			return err
		}, want: recorded{method: http.MethodPost, path: "/api/v4/organizations"}, inBody: []string{`"name":"Acme"`, `"path":"acme"`, `"description":"Acme's teams"`, `"visibility":"private"`}},
		{name: "restore", response: organizationBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Restore(ctx, c, OrganizationInput{OrganizationID: 2})
			return err
		}, want: recorded{method: http.MethodPost, path: "/api/v4/organizations/2/restore"}},
		{name: "delete", call: func(ctx context.Context, c *gitlab.Client) error {
			return Delete(ctx, c, OrganizationInput{OrganizationID: 2})
		}, want: recorded{method: http.MethodDelete, path: "/api/v4/organizations/2"}},
		{name: "transfer users", call: func(ctx context.Context, c *gitlab.Client) error {
			return TransferUsers(ctx, c, TransferUsersInput{OrganizationID: 2, UserIDs: []int64{7, 8}})
		}, want: recorded{method: http.MethodPost, path: "/api/v4/organizations/2/transfer_users"}, inBody: []string{`"user_ids":[7,8]`}},
		{name: "user add", response: userBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := AddUser(ctx, c, UserAddInput{OrganizationID: 1, Username: "jdoe", AccessLevel: "owner"})
			return err
		}, want: recorded{method: http.MethodPost, path: "/api/v4/organizations/1/users"}, inBody: []string{`"username":"jdoe"`, `"access_level":"owner"`}},
		{name: "user add by ID", response: userBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := AddUser(ctx, c, UserAddInput{OrganizationID: 1, UserID: 7, Username: " "})
			return err
		}, want: recorded{method: http.MethodPost, path: "/api/v4/organizations/1/users"}, inBody: []string{`{"user_id":7}`}},
		{name: "user get by username", response: userBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetUser(ctx, c, UserGetInput{OrganizationID: 1, UserID: "j/doe"})
			return err
		}, want: recorded{method: http.MethodGet, path: "/api/v4/organizations/1/users/j%2Fdoe"}},
		{name: "user update", response: userBody, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateUser(ctx, c, UserUpdateInput{OrganizationID: 1, UserID: "7", AccessLevel: "default"})
			return err
		}, want: recorded{method: http.MethodPut, path: "/api/v4/organizations/1/users/7"}, inBody: []string{`"access_level":"default"`}},
		{name: "user remove", call: func(ctx context.Context, c *gitlab.Client) error {
			return RemoveUser(ctx, c, UserRemoveInput{OrganizationID: 1, UserID: "7"})
		}, want: recorded{method: http.MethodDelete, path: "/api/v4/organizations/1/users/7"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			status := http.StatusOK
			if tt.response == "" {
				status = http.StatusNoContent
			}
			if err := tt.call(t.Context(), recordingClient(t, status, tt.response, &got)); err != nil {
				t.Fatalf("error: %v", err)
			}
			sent := got.Load().(recorded)
			if sent.method != tt.want.method || sent.path != tt.want.path {
				t.Errorf("request = %s %s, want %s %s", sent.method, sent.path, tt.want.method, tt.want.path)
			}
			for _, want := range tt.inBody {
				t.Run(want, func(t *testing.T) {
					if !strings.Contains(sent.body, want) {
						t.Errorf("body %s lacks %s", sent.body, want)
					}
				})
			}
		})
	}
}

// TestOrganization_Answers_PublishTheEntity holds the create, the restore
// and a user write to the entity GitLab answered, and the user to the
// organization the call named.
func TestOrganization_Answers_PublishTheEntity(t *testing.T) {
	var got atomic.Value
	created, err := Create(t.Context(), recordingClient(t, http.StatusCreated, organizationBody, &got), CreateInput{Name: "Acme", Path: "acme"})
	if err != nil || created.ID != 2 || created.Path != "acme" || created.UUID != "0b5c" || created.CreatedAt == "" || created.WebURL == "" {
		t.Errorf("create answered %+v, %v", created, err)
	}
	restored, err := Restore(t.Context(), recordingClient(t, http.StatusOK, organizationBody, &got), OrganizationInput{OrganizationID: 2})
	if err != nil || restored.Name != "Acme" || restored.Visibility != "private" {
		t.Errorf("restore answered %+v, %v", restored, err)
	}
	added, err := AddUser(t.Context(), recordingClient(t, http.StatusCreated, userBody, &got), UserAddInput{OrganizationID: 1, Username: "jdoe"})
	if err != nil || added.UserID != 7 || added.Username != "jdoe" || added.OrganizationID != 1 || added.AccessLevel != "owner" {
		t.Errorf("add answered %+v, %v", added, err)
	}
}

// TestGetUser_ReadsTheUserIDUnderEitherKey holds a user to the ID GitLab
// sends as user_id from 19.7 and sent as id in 19.6, and to no access level
// for a caller GitLab does not send one to.
func TestGetUser_ReadsTheUserIDUnderEitherKey(t *testing.T) {
	tests := []struct {
		name, body, wantLevel string
	}{
		{name: "19.7, access level withheld", body: `{"user_id":7,"username":"jdoe","bot":false}`},
		{name: "19.6", body: `{"id":7,"username":"jdoe","bot":false,"access_level":"default"}`, wantLevel: "default"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			user, err := GetUser(t.Context(), recordingClient(t, http.StatusOK, tt.body, &got), UserGetInput{OrganizationID: 1, UserID: "jdoe"})
			if err != nil || user.UserID != 7 || user.Username != "jdoe" || user.OrganizationID != 1 || user.AccessLevel != tt.wantLevel {
				t.Errorf("user = %+v, %v, want user 7 with access level %q", user, err, tt.wantLevel)
			}
		})
	}
}

// TestCreate_WithAvatar_SendsAMultipartForm holds a create that carries an
// avatar to a multipart form whose file field is the avatar and whose
// other fields are the create's.
func TestCreate_WithAvatar_SendsAMultipartForm(t *testing.T) {
	var got atomic.Value
	client := recordingClient(t, http.StatusCreated, organizationBody, &got)
	_, err := Create(t.Context(), client, CreateInput{Name: "Acme", Path: "acme", Avatar: &AvatarInput{Filename: "logo.png", ContentBase64: "aGVsbG8="}})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	sent := got.Load().(recorded)
	if !strings.HasPrefix(sent.contentType, "multipart/form-data") {
		t.Fatalf("content type = %q, want a multipart form", sent.contentType)
	}
	for _, want := range []string{`name="avatar"; filename="logo.png"`, "hello", `name="name"`, "Acme", `name="path"`} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(sent.body, want) {
				t.Errorf("form lacks %q:\n%s", want, sent.body)
			}
		})
	}
}

// TestListUsers_Query_SendsTheCursorAndPublishesTheNextToken holds the list
// to its query, every field the input offers and the keyset pagination it
// always names, a bare page_token sent as the cursor, and the page token the
// Link header names.
func TestListUsers_Query_SendsTheCursorAndPublishesTheNextToken(t *testing.T) {
	var got atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store(recorded{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery})
		w.Header().Set("Link", `<https://gitlab.example/api/v4/organizations/1/users?cursor=abc&per_page=2>; rel="next"`)
		testutil.RespondJSON(w, http.StatusOK, `[`+userBody+`,{"user_id":8,"username":"bot","bot":true,"access_level":"default"}]`)
	}))
	out, err := ListUsers(t.Context(), client, UserListInput{OrganizationID: 1, OrderBy: "user_id", PerPage: 2, Sort: "desc", PageToken: "xyz"})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	sent := got.Load().(recorded)
	if sent.path != "/api/v4/organizations/1/users" {
		t.Errorf("path = %s", sent.path)
	}
	for _, want := range []string{"pagination=keyset", "cursor=xyz", "order_by=user_id", "per_page=2", "sort=desc"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(sent.query, want) {
				t.Errorf("query %q lacks %q", sent.query, want)
			}
		})
	}
	if len(out.Users) != 2 || !out.Users[1].Bot || out.Users[0].OrganizationID != 1 {
		t.Errorf("users = %+v", out.Users)
	}
	if !strings.Contains(out.Pagination.NextPageToken, "cursor=abc") {
		t.Errorf("next page token = %q, want the Link header's next link", out.Pagination.NextPageToken)
	}
}

// TestOrganization_InvalidInput_IsRefusedBeforeAnyRequest holds every
// refusal the handlers make themselves to sending nothing.
func TestOrganization_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	tooMany := make([]int64, maxTransferredUsersPerRun+1)
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
		want string
	}{
		{name: "create without a name", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{Path: "acme"})
			return err
		}, want: "name"},
		{name: "create without a path", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{Name: "Acme"})
			return err
		}, want: "path"},
		{name: "create with an unnamed avatar", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{Name: "Acme", Path: "acme", Avatar: &AvatarInput{ContentBase64: "aGVsbG8="}})
			return err
		}, want: "avatar.filename"},
		{name: "create with an avatar that is not base64", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{Name: "Acme", Path: "acme", Avatar: &AvatarInput{Filename: "logo.png", ContentBase64: "!!!"}})
			return err
		}, want: "invalid base64 content"},
		{name: "delete without an organization", call: func(ctx context.Context, c *gitlab.Client) error {
			return Delete(ctx, c, OrganizationInput{})
		}, want: paramOrganizationID},
		{name: "restore without an organization", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Restore(ctx, c, OrganizationInput{})
			return err
		}, want: paramOrganizationID},
		{name: "transfer without an organization", call: func(ctx context.Context, c *gitlab.Client) error {
			return TransferUsers(ctx, c, TransferUsersInput{UserIDs: []int64{7}})
		}, want: paramOrganizationID},
		{name: "transfer without users", call: func(ctx context.Context, c *gitlab.Client) error {
			return TransferUsers(ctx, c, TransferUsersInput{OrganizationID: 1})
		}, want: "user_ids"},
		{name: "transfer of too many users", call: func(ctx context.Context, c *gitlab.Client) error {
			return TransferUsers(ctx, c, TransferUsersInput{OrganizationID: 1, UserIDs: tooMany})
		}, want: "at most 50"},
		{name: "transfer of a zero ID", call: func(ctx context.Context, c *gitlab.Client) error {
			return TransferUsers(ctx, c, TransferUsersInput{OrganizationID: 1, UserIDs: []int64{7, 0}})
		}, want: "user_ids[1] is 0"},
		{name: "transfer of a negative ID", call: func(ctx context.Context, c *gitlab.Client) error {
			return TransferUsers(ctx, c, TransferUsersInput{OrganizationID: 1, UserIDs: []int64{-3}})
		}, want: "user_ids[0] is -3"},
		{name: "list without an organization", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListUsers(ctx, c, UserListInput{})
			return err
		}, want: paramOrganizationID},
		{name: "list with a page_token that carries a credential", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListUsers(ctx, c, UserListInput{OrganizationID: 1, PageToken: "https://gitlab.example/api/v4/organizations/1/users?cursor=abc&private_token=secret"})
			return err
		}, want: "page_token carries private_token"},
		{name: "add without an organization", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := AddUser(ctx, c, UserAddInput{Username: "jdoe"})
			return err
		}, want: paramOrganizationID},
		{name: "add of nobody", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := AddUser(ctx, c, UserAddInput{OrganizationID: 1})
			return err
		}, want: "exactly one of user_id and username"},
		{name: "add of a user named twice", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := AddUser(ctx, c, UserAddInput{OrganizationID: 1, UserID: 7, Username: "jdoe"})
			return err
		}, want: "exactly one of user_id and username"},
		{name: "add of a negative user id", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := AddUser(ctx, c, UserAddInput{OrganizationID: 1, UserID: -7})
			return err
		}, want: "must be > 0"},
		{name: "get without a user", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetUser(ctx, c, UserGetInput{OrganizationID: 1})
			return err
		}, want: paramUserID},
		{name: "get without an organization", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetUser(ctx, c, UserGetInput{UserID: "7"})
			return err
		}, want: paramOrganizationID},
		{name: "update without a user", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateUser(ctx, c, UserUpdateInput{OrganizationID: 1, AccessLevel: "owner"})
			return err
		}, want: paramUserID},
		{name: "update without an access level", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateUser(ctx, c, UserUpdateInput{OrganizationID: 1, UserID: "7"})
			return err
		}, want: "access_level"},
		{name: "remove without a user", call: func(ctx context.Context, c *gitlab.Client) error {
			return RemoveUser(ctx, c, UserRemoveInput{OrganizationID: 1})
		}, want: paramUserID},
		{name: "get of user ID zero", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetUser(ctx, c, UserGetInput{OrganizationID: 1, UserID: "0"})
			return err
		}, want: "an ID above 0 or a username"},
		{name: "update of a negative user ID", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateUser(ctx, c, UserUpdateInput{OrganizationID: 1, UserID: "-7", AccessLevel: "owner"})
			return err
		}, want: "an ID above 0 or a username"},
		{name: "remove of a negative user ID with spaces", call: func(ctx context.Context, c *gitlab.Client) error {
			return RemoveUser(ctx, c, UserRemoveInput{OrganizationID: 1, UserID: " -1 "})
		}, want: "an ID above 0 or a username"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			}))
			err := tt.call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
			if requests.Load() != 0 {
				t.Errorf("sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestOrganization_Refusals_CarryTheRoutesHint holds each refusal GitLab
// answers on a self-managed instance to the hint that says why.
func TestOrganization_Refusals_CarryTheRoutesHint(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		call   func(context.Context, *gitlab.Client) error
		want   string
	}{
		{name: "create off GitLab.com", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{Name: "Acme", Path: "acme"})
			return err
		}, want: "only on GitLab.com"},
		{name: "delete the default organization", status: http.StatusForbidden, body: `{"message":"Insufficient permissions"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			return Delete(ctx, c, OrganizationInput{OrganizationID: 1})
		}, want: "default organization (ID 1) cannot be deleted"},
		{name: "restore one not deleted", status: http.StatusBadRequest, body: `{"message":"Organization is not soft-deleted"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Restore(ctx, c, OrganizationInput{OrganizationID: 1})
			return err
		}, want: "soft-deleted with group.organization_delete"},
		{name: "transfer users already there", status: http.StatusBadRequest, body: `{"message":"Users are already in the target organization."}`, call: func(ctx context.Context, c *gitlab.Client) error {
			return TransferUsers(ctx, c, TransferUsersInput{OrganizationID: 1, UserIDs: []int64{7}})
		}, want: "already in the target organization"},
		{name: "add a member", status: http.StatusBadRequest, body: `{"message":"The user is already a member of the organization"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := AddUser(ctx, c, UserAddInput{OrganizationID: 1, Username: "jdoe"})
			return err
		}, want: "belongs to one organization"},
		{name: "update with a bad level", status: http.StatusBadRequest, body: `{"message":"access_level does not have a valid value"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateUser(ctx, c, UserUpdateInput{OrganizationID: 1, UserID: "7", AccessLevel: "x"})
			return err
		}, want: "default or owner"},
		{name: "remove from the home organization", status: http.StatusBadRequest, body: `{"message":"You cannot delete a user from their home organization"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			return RemoveUser(ctx, c, UserRemoveInput{OrganizationID: 1, UserID: "7"})
		}, want: "home organization"},
		{name: "an unknown organization", status: http.StatusNotFound, body: `{"message":"404 Organization Not Found"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListUsers(ctx, c, UserListInput{OrganizationID: 999})
			return err
		}, want: "verify organization_id"},
		{name: "a list with a bad cursor", status: http.StatusBadRequest, body: `{"message":"cursor is invalid"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListUsers(ctx, c, UserListInput{OrganizationID: 1, PageToken: "bogus"})
			return err
		}, want: "passed back unchanged"},
		{name: "an unknown user to update", status: http.StatusNotFound, body: `{"message":"404 User Not Found"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateUser(ctx, c, UserUpdateInput{OrganizationID: 1, UserID: "999", AccessLevel: "owner"})
			return err
		}, want: "and user_id"},
		{name: "an unknown user to read", status: http.StatusNotFound, body: `{"message":"404 User Not Found"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetUser(ctx, c, UserGetInput{OrganizationID: 1, UserID: "ghost"})
			return err
		}, want: "and user_id"},
		{name: "a read by a plain member", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetUser(ctx, c, UserGetInput{OrganizationID: 1, UserID: "7"})
			return err
		}, want: readUsersNote},
		{name: "an unknown user to remove", status: http.StatusNotFound, body: `{"message":"404 User Not Found"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			return RemoveUser(ctx, c, UserRemoveInput{OrganizationID: 1, UserID: "999"})
		}, want: "and user_id"},
		{name: "an unknown username to add", status: http.StatusNotFound, body: `{"message":"404 User Not Found"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := AddUser(ctx, c, UserAddInput{OrganizationID: 1, Username: "ghost"})
			return err
		}, want: "and the username or user ID given"},
		{name: "a create GitLab does not mount", status: http.StatusNotFound, body: `{"error":"404 Not Found"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{Name: "Acme", Path: "acme"})
			return err
		}, want: "only on GitLab.com"},
		{name: "a conflict", status: http.StatusConflict, body: `{"message":"boom"}`, call: func(ctx context.Context, c *gitlab.Client) error {
			return Delete(ctx, c, OrganizationInput{OrganizationID: 2})
		}, want: "organization_delete"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			err := tt.call(t.Context(), recordingClient(t, tt.status, tt.body, &got))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one carrying %q", err, tt.want)
			}
		})
	}
}

// TestOrganization_NotFound_NamesOnlyWhatTheActionSent holds the 404 of
// every action that sends no user_id to a hint that does not ask for one.
func TestOrganization_NotFound_NamesOnlyWhatTheActionSent(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{name: "user list", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListUsers(ctx, c, UserListInput{OrganizationID: 999})
			return err
		}},
		{name: "delete", call: func(ctx context.Context, c *gitlab.Client) error {
			return Delete(ctx, c, OrganizationInput{OrganizationID: 999})
		}},
		{name: "restore", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Restore(ctx, c, OrganizationInput{OrganizationID: 999})
			return err
		}},
		{name: "transfer users", call: func(ctx context.Context, c *gitlab.Client) error {
			return TransferUsers(ctx, c, TransferUsersInput{OrganizationID: 999, UserIDs: []int64{7}})
		}},
		{name: "add user", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := AddUser(ctx, c, UserAddInput{OrganizationID: 999, Username: "jdoe"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got atomic.Value
			err := tt.call(t.Context(), recordingClient(t, http.StatusNotFound, `{"message":"404 Organization Not Found"}`, &got))
			if err == nil || !strings.Contains(err.Error(), "verify organization_id") || strings.Contains(err.Error(), "user_id") {
				t.Errorf("error = %v, want the organization named and no user_id", err)
			}
		})
	}
}

// TestOrganization_CarriesTheCallersContext holds each kind of request to
// the handler's context: the list, a JSON answer, a multipart create and a
// request whose answer is not read.
func TestOrganization_CarriesTheCallersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) error
	}{
		{name: "list", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ListUsers(ctx, c, UserListInput{OrganizationID: 1})
			return err
		}},
		{name: "update", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := UpdateUser(ctx, c, UserUpdateInput{OrganizationID: 1, UserID: "7", AccessLevel: "owner"})
			return err
		}},
		{name: "create with an avatar", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{Name: "Acme", Path: "acme", Avatar: &AvatarInput{Filename: "a.png", ContentBase64: "aGVsbG8="}})
			return err
		}},
		{name: "restore", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Restore(ctx, c, OrganizationInput{OrganizationID: 1})
			return err
		}},
		{name: "remove", call: func(ctx context.Context, c *gitlab.Client) error {
			return RemoveUser(ctx, c, UserRemoveInput{OrganizationID: 1, UserID: "7"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestOrganization_EndedContext_IsRefusedBeforeAnyRequest holds a handler
// called with a context already ended to the context's error.
func TestOrganization_EndedContext_IsRefusedBeforeAnyRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Create(ctx, nil, CreateInput{Name: "Acme", Path: "acme"}); !errors.Is(err, context.Canceled) {
		t.Errorf("create error = %v, want context.Canceled", err)
	}
	if err := Delete(ctx, nil, OrganizationInput{OrganizationID: 1}); !errors.Is(err, context.Canceled) {
		t.Errorf("delete error = %v, want context.Canceled", err)
	}
}

// TestOrganization_RequestNotBuilt_ReturnsTheErrorAndSendsNothing holds
// every way a handler builds its request (the JSON create, the multipart
// create, the restore, a user read and a request whose answer is not read)
// to the error client-go reports when it cannot build one. Each path is
// formatted from integers or an escaped segment and each body is a plain
// struct, so no input makes the build fail; a default request option of the
// client can, since client-go applies those to every request it builds and
// stops at the first that refuses.
func TestOrganization_RequestNotBuilt_ReturnsTheErrorAndSendsNothing(t *testing.T) {
	tests := []struct {
		name       string
		call       func(context.Context, *gitlab.Client) error
		wantMethod string
		wantPath   string
	}{
		{name: "create", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{Name: "Acme", Path: "acme"})
			return err
		}, wantMethod: http.MethodPost, wantPath: "/api/v4/organizations"},
		{name: "create with an avatar", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Create(ctx, c, CreateInput{Name: "Acme", Path: "acme", Avatar: &AvatarInput{Filename: "logo.png", ContentBase64: "aGVsbG8="}})
			return err
		}, wantMethod: http.MethodPost, wantPath: "/api/v4/organizations"},
		{name: "restore", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := Restore(ctx, c, OrganizationInput{OrganizationID: 2})
			return err
		}, wantMethod: http.MethodPost, wantPath: "/api/v4/organizations/2/restore"},
		{name: "user get", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GetUser(ctx, c, UserGetInput{OrganizationID: 1, UserID: "7"})
			return err
		}, wantMethod: http.MethodGet, wantPath: "/api/v4/organizations/1/users/7"},
		{name: "delete", call: func(ctx context.Context, c *gitlab.Client) error {
			return Delete(ctx, c, OrganizationInput{OrganizationID: 2})
		}, wantMethod: http.MethodDelete, wantPath: "/api/v4/organizations/2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			errRefused := errors.New("request option refused")
			var method, path string
			refuse := func(req *retryablehttp.Request) error {
				method, path = req.Method, req.URL.EscapedPath()
				return errRefused
			}
			if err := gl.WithRequestOptions(refuse)(client.GL()); err != nil {
				t.Fatalf("installing the refusing request option: %v", err)
			}

			err := tt.call(t.Context(), client)
			if !errors.Is(err, errRefused) {
				t.Fatalf("error = %v, want it to wrap %v", err, errRefused)
			}
			if method != tt.wantMethod || path != tt.wantPath {
				t.Errorf("request built = %s %s, want %s %s", method, path, tt.wantMethod, tt.wantPath)
			}
		})
	}
}
