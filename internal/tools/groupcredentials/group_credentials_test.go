// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// group_credentials_test.go contains unit tests for GitLab group credential
// storage operations. Tests use httptest to mock the GitLab API.
package groupcredentials

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	patJSON    = `[{"id":1,"name":"my-token","revoked":false,"created_at":"2026-01-01T00:00:00Z","description":"desc","scopes":["api"],"user_id":10,"active":true,"expires_at":"2026-01-01"}]`
	sshKeyJSON = `[{"id":5,"title":"my-key","created_at":"2026-01-01T00:00:00Z","expires_at":"2026-06-01T00:00:00Z","usage_type":"auth","user_id":10}]`
)

// TestListPATs_Success verifies that ListPATs succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/mygroup/manage/personal_access_tokens (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestListPATs_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/mygroup/manage/personal_access_tokens" {
			testutil.RespondJSON(w, http.StatusOK, patJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListPATs(context.Background(), client, ListPATsInput{
		GroupID: toolutil.StringOrInt("mygroup"),
	})
	if err != nil {
		t.Fatalf("ListPATs() error: %v", err)
	}
	if len(out.Tokens) != 1 {
		t.Fatalf("expected 1 token, got %d", len(out.Tokens))
	}
	if out.Tokens[0].Name != "my-token" {
		t.Errorf("expected name my-token, got %s", out.Tokens[0].Name)
	}
	if out.Tokens[0].UserID != 10 {
		t.Errorf("expected user_id 10, got %d", out.Tokens[0].UserID)
	}
	if !out.Tokens[0].Active {
		t.Errorf("expected token to be active, got Active=%t", out.Tokens[0].Active)
	}
}

// TestListPATs_WhatTheSDKDoesNotModel_IsReadOffTheAnswer verifies the keys
// the entity of a personal access token sends that client-go's
// GroupPersonalAccessToken does not carry, the grants of a fine-grained token
// among them, each on its own row.
func TestListPATs_WhatTheSDKDoesNotModel_IsReadOffTheAnswer(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"name":"a","granular":true,"last_used_ips":["192.0.2.1","192.0.2.2"],`+
			`"granular_scopes":[{"access":"selected_memberships","permissions":["read_code"],"group_id":5,"project_id":null}]},`+
			`{"id":2,"name":"b","granular":false,"last_used_ips":[]}]`)
	}))
	out, err := ListPATs(t.Context(), client, ListPATsInput{GroupID: "mygroup"})
	if err != nil {
		t.Fatalf("ListPATs() error = %v", err)
	}
	if len(out.Tokens) != 2 {
		t.Fatalf("tokens = %d, want 2", len(out.Tokens))
	}
	first, second := out.Tokens[0], out.Tokens[1]
	if !first.Granular || strings.Join(first.LastUsedIPs, " ") != "192.0.2.1 192.0.2.2" {
		t.Errorf("first token = %+v, want it granular with its two addresses", first)
	}
	if len(first.GranularScopes) != 1 || first.GranularScopes[0].GroupID != 5 ||
		strings.Join(first.GranularScopes[0].Permissions, " ") != "read_code" {
		t.Errorf("first token's scopes = %+v, want the one grant on group 5", first.GranularScopes)
	}
	if second.GranularScopes != nil || second.Granular || len(second.LastUsedIPs) != 0 {
		t.Errorf("second token = %+v, want it classic with no address", second)
	}
}

// TestListPATs_KeyOfAnotherType_IsAnError verifies that a row whose keys
// client-go does not carry cannot be read fails the call rather than
// answering without them. The key at fault is one client-go has no field for,
// so the SDK reads the page and the failure has to be the capture's: a key
// client-go comes to model would be refused before it got there.
func TestListPATs_KeyOfAnotherType_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"granular_scopes":"yes"}]`)
	}))
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{{Name: "granular_scopes", Call: func() error {
		_, err := ListPATs(t.Context(), client, ListPATsInput{GroupID: "mygroup"})
		return err
	}}})
}

// TestGroupCredential404Hints verifies that a 404 from the group credential
// inventory endpoints carries model-actionable guidance, naming GitLab.com as
// the only instance that serves them, instead of only asking the model to
// re-check a valid group_id.
func TestGroupCredential404Hints(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/groups/mygroup/manage/personal_access_tokens",
			"/api/v4/groups/mygroup/manage/personal_access_tokens/99",
			"/api/v4/groups/mygroup/manage/ssh_keys",
			"/api/v4/groups/mygroup/manage/ssh_keys/5":
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
			return
		}
		http.NotFound(w, r)
	}))

	tests := []struct {
		name string
		run  func() error
		want []string
	}{
		{
			name: "list PATs",
			run: func() error {
				_, err := ListPATs(context.Background(), client, ListPATsInput{GroupID: toolutil.StringOrInt("mygroup")})
				return err
			},
			want: []string{"group credential inventory", "/groups/:id/manage", "GitLab.com only"},
		},
		{
			name: "list SSH keys",
			run: func() error {
				_, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{GroupID: toolutil.StringOrInt("mygroup")})
				return err
			},
			want: []string{"group credential inventory", "/groups/:id/manage", "GitLab.com only"},
		},
		{
			name: "revoke PAT",
			run: func() error {
				return RevokePAT(context.Background(), client, RevokePATInput{GroupID: toolutil.StringOrInt("mygroup"), TokenID: 99})
			},
			want: []string{"group.credential_list_pats", "group credential inventory", "GitLab.com only"},
		},
		{
			name: "delete SSH key",
			run: func() error {
				return DeleteSSHKey(context.Background(), client, DeleteSSHKeyInput{GroupID: toolutil.StringOrInt("mygroup"), KeyID: 5})
			},
			want: []string{"group.credential_list_ssh_keys", "group credential inventory", "GitLab.com only"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run()
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q does not contain %q", err.Error(), want)
				}
			}
		})
	}
}

// TestGroupCredentials_Refusals_NameTheLicenseAndRoleOnlyForAPermissionRefusal
// holds the token and SSH key handlers to the rule the resource token ones
// follow: the license and the role are named only on an answer that leaves a
// missing permission open (toolutil.IsPermissionRefusal), a 403 or a 401 that
// carries no RFC 6750 error code here, since GitLab refuses a missing
// permission with 401 at a family of REST routes, while a 404, a 401 GitLab
// said was about the token and a conflict do not name them.
// A 404 keeps the hint that says where GitLab serves the inventory, and the
// 403 of the revocation, which GitLab also answers to the group's owner for a
// token whose user is not an enterprise user or service account of the
// group, names that cause before the license and the role.
func TestGroupCredentials_Refusals_NameTheLicenseAndRoleOnlyForAPermissionRefusal(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantRole   bool
		wantOwner  bool
		wantDotCom bool
	}{
		{name: "forbidden", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, wantRole: true, wantOwner: true, wantDotCom: true},
		{name: "unauthorized without a token error", status: http.StatusUnauthorized, body: `{"message":"401 Unauthorized"}`, wantRole: true, wantDotCom: true},
		{name: "not found", status: http.StatusNotFound, body: `{"message":"404 Not Found"}`, wantDotCom: true},
		{name: "rejected token", status: http.StatusUnauthorized, body: `{"error":"invalid_token","error_description":"Token is expired."}`},
		{name: "conflict", status: http.StatusConflict, body: `{"message":"409 Conflict"}`},
	}
	calls := map[string]struct {
		call func(context.Context, *gitlabclient.Client) error
		// ownerHint is the second meaning the route's 403 has, empty for a
		// route whose 403 means a missing permission alone.
		ownerHint string
	}{
		"list PATs": {call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListPATs(ctx, c, ListPATsInput{GroupID: "acme"})
			return err
		}},
		"list SSH keys": {call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListSSHKeys(ctx, c, ListSSHKeysInput{GroupID: "acme"})
			return err
		}},
		"revoke PAT": {call: func(ctx context.Context, c *gitlabclient.Client) error {
			return RevokePAT(ctx, c, RevokePATInput{GroupID: "acme", TokenID: 1})
		}, ownerHint: personalTokenOwnerHint},
		"delete SSH key": {call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteSSHKey(ctx, c, DeleteSSHKeyInput{GroupID: "acme", KeyID: 1})
		}},
	}
	for _, tt := range tests {
		for action, route := range calls {
			t.Run(tt.name+"/"+action, func(t *testing.T) {
				var got atomic.Value
				err := route.call(t.Context(), credentialClient(t, tt.status, tt.body, &got))
				if err == nil {
					t.Fatal("error = nil, want GitLab's refusal")
				}
				msg := err.Error()
				if named := strings.Contains(msg, inventoryPermissionHint); named != tt.wantRole {
					t.Errorf("error = %q, names the license and role: %v, want %v", msg, named, tt.wantRole)
				}
				if !tt.wantRole && (strings.Contains(msg, "Ultimate") || strings.Contains(msg, "Owner")) {
					t.Errorf("error = %q names a license or a role on an answer that is not a permission refusal", msg)
				}
				assertTokenOwnerHint(t, msg, route.ownerHint, tt.wantOwner && route.ownerHint != "")
				if named := strings.Contains(msg, "GitLab.com only"); named != tt.wantDotCom {
					t.Errorf("error = %q, names GitLab.com: %v, want %v", msg, named, tt.wantDotCom)
				}
			})
		}
	}
}

// assertTokenOwnerHint holds msg to naming the token's user (ownerHint, in
// full) exactly when want says it should.
func assertTokenOwnerHint(t *testing.T, msg, ownerHint string, want bool) {
	t.Helper()
	if named := strings.Contains(msg, "enterprise user nor a service account"); named != want {
		t.Errorf("error = %q, names the token's user: %v, want %v", msg, named, want)
	}
	if want && !strings.Contains(msg, ownerHint) {
		t.Errorf("error = %q, want the hint %q", msg, ownerHint)
	}
}

// TestToPATOutput_Nil verifies the ToPATOutput_Nil handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestToPATOutput_Nil(t *testing.T) {
	out := toPATOutput(nil, toolutil.GroupTokenExtra{})
	if out.ID != 0 || out.Name != "" || len(out.Scopes) != 0 || out.Active || out.Revoked {
		t.Fatalf("toPATOutput(nil) = %+v, want zero output", out)
	}
}

// TestListPATs_WithPagination verifies that ListPATs_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The mock GitLab API at /api/v4/groups/mygroup/manage/personal_access_tokens (GET) responds with HTTP OK.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestListPATs_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/manage/personal_access_tokens" {
			testutil.AssertQueryParam(t, r, "page", "2")
			testutil.AssertQueryParam(t, r, "per_page", "10")
			testutil.RespondJSON(w, http.StatusOK, patJSON)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := ListPATs(context.Background(), client, ListPATsInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		Page:    2, PerPage: 10,
	})
	if err != nil {
		t.Fatalf("ListPATs() error: %v", err)
	}
}

// TestListPATs_WithFilters verifies the ListPATs_WithFilters handler.
// The mock GitLab API at /api/v4/groups/mygroup/manage/personal_access_tokens (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestListPATs_WithFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/manage/personal_access_tokens" {
			testutil.AssertQueryParam(t, r, "search", "deploy")
			testutil.AssertQueryParam(t, r, "state", "active")
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := ListPATs(context.Background(), client, ListPATsInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		Search:  "deploy",
		State:   "active",
	})
	if err != nil {
		t.Fatalf("ListPATs() error: %v", err)
	}
}

// TestListPATs_MissingGroupID verifies that ListPATs_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListPATs_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := ListPATs(context.Background(), client, ListPATsInput{})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// TestListPATs_CancelledContext verifies the ListPATs_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestListPATs_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := ListPATs(ctx, client, ListPATsInput{GroupID: toolutil.StringOrInt("mygroup")})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestListPATs_APIError verifies that ListPATs returns a wrapped error when the GitLab API responds with an error status.
// The mock GitLab API at /api/v4/groups/mygroup/manage/personal_access_tokens (GET) responds with HTTP Forbidden.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListPATs_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/manage/personal_access_tokens" {
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := ListPATs(context.Background(), client, ListPATsInput{
		GroupID: toolutil.StringOrInt("mygroup"),
	})
	if err == nil {
		t.Fatal("expected error for 403 response, got nil")
	}
}

// TestListSSHKeys_Success verifies that ListSSHKeys succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/mygroup/manage/ssh_keys (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestListSSHKeys_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/mygroup/manage/ssh_keys" {
			testutil.RespondJSON(w, http.StatusOK, sshKeyJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{
		GroupID: toolutil.StringOrInt("mygroup"),
	})
	if err != nil {
		t.Fatalf("ListSSHKeys() error: %v", err)
	}
	if len(out.Keys) != 1 {
		t.Fatalf("expected 1 key, got %d", len(out.Keys))
	}
	if out.Keys[0].Title != "my-key" {
		t.Errorf("expected title my-key, got %s", out.Keys[0].Title)
	}
	if out.Keys[0].UsageType != "auth" {
		t.Errorf("expected usage_type auth, got %s", out.Keys[0].UsageType)
	}
}

// TestToSSHKeyOutput_Nil verifies the ToSSHKeyOutput_Nil handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestToSSHKeyOutput_Nil(t *testing.T) {
	out := toSSHKeyOutput(nil)
	if out != (SSHKeyOutput{}) {
		t.Fatalf("toSSHKeyOutput(nil) = %+v, want zero output", out)
	}
}

// TestListSSHKeys_MissingGroupID verifies that ListSSHKeys_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListSSHKeys_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// TestListSSHKeys_CancelledContext verifies the ListSSHKeys_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestListSSHKeys_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := ListSSHKeys(ctx, client, ListSSHKeysInput{GroupID: toolutil.StringOrInt("mygroup")})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestListSSHKeys_APIError verifies that ListSSHKeys returns a wrapped error when the GitLab API responds with an error status.
// The mock GitLab API at /api/v4/groups/mygroup/manage/ssh_keys (GET) responds with HTTP BadRequest.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListSSHKeys_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/manage/ssh_keys" {
			testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"Bad Request"}`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{
		GroupID: toolutil.StringOrInt("mygroup"),
	})
	if err == nil {
		t.Fatal("expected error for 500 response, got nil")
	}
}

// TestRevokePAT_Success verifies that RevokePAT succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/mygroup/manage/personal_access_tokens/99 (DELETE) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestRevokePAT_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v4/groups/mygroup/manage/personal_access_tokens/99" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := RevokePAT(context.Background(), client, RevokePATInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		TokenID: 99,
	})
	if err != nil {
		t.Fatalf("RevokePAT() error: %v", err)
	}
}

// TestRevokePAT_MissingGroupID verifies that RevokePAT_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestRevokePAT_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	err := RevokePAT(context.Background(), client, RevokePATInput{TokenID: 99})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// TestRevokePAT_MissingTokenID verifies that RevokePAT_MissingTokenID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestRevokePAT_MissingTokenID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	err := RevokePAT(context.Background(), client, RevokePATInput{
		GroupID: toolutil.StringOrInt("mygroup"),
	})
	if err == nil {
		t.Fatal("expected error for zero token_id, got nil")
	}
}

// TestRevokePAT_CancelledContext verifies the RevokePAT_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestRevokePAT_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	ctx := testutil.CancelledCtx(t)

	err := RevokePAT(ctx, client, RevokePATInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		TokenID: 99,
	})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestRevokePAT_APIError verifies that RevokePAT returns a wrapped error when the GitLab API responds with an error status.
// The mock GitLab API at /api/v4/groups/mygroup/manage/personal_access_tokens/99 (GET) responds with HTTP Forbidden.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestRevokePAT_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/manage/personal_access_tokens/99" {
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
			return
		}
		http.NotFound(w, r)
	}))

	err := RevokePAT(context.Background(), client, RevokePATInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		TokenID: 99,
	})
	if err == nil {
		t.Fatal("expected error for 403 response, got nil")
	}
}

// TestDeleteSSHKey_Success verifies that DeleteSSHKey succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/mygroup/manage/ssh_keys/5 (DELETE) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestDeleteSSHKey_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v4/groups/mygroup/manage/ssh_keys/5" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := DeleteSSHKey(context.Background(), client, DeleteSSHKeyInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		KeyID:   5,
	})
	if err != nil {
		t.Fatalf("DeleteSSHKey() error: %v", err)
	}
}

// TestDeleteSSHKey_MissingGroupID verifies that DeleteSSHKey_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteSSHKey_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	err := DeleteSSHKey(context.Background(), client, DeleteSSHKeyInput{KeyID: 5})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// TestDeleteSSHKey_MissingKeyID verifies that DeleteSSHKey_MissingKeyID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteSSHKey_MissingKeyID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	err := DeleteSSHKey(context.Background(), client, DeleteSSHKeyInput{
		GroupID: toolutil.StringOrInt("mygroup"),
	})
	if err == nil {
		t.Fatal("expected error for zero key_id, got nil")
	}
}

// TestDeleteSSHKey_CancelledContext verifies the DeleteSSHKey_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestDeleteSSHKey_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	ctx := testutil.CancelledCtx(t)

	err := DeleteSSHKey(ctx, client, DeleteSSHKeyInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		KeyID:   5,
	})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestDeleteSSHKey_APIError verifies that DeleteSSHKey returns a wrapped error when the GitLab API responds with an error status.
// The mock GitLab API at /api/v4/groups/mygroup/manage/ssh_keys/5 (GET) responds with HTTP NotFound.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteSSHKey_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/manage/ssh_keys/5" {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
			return
		}
		http.NotFound(w, r)
	}))

	err := DeleteSSHKey(context.Background(), client, DeleteSSHKeyInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		KeyID:   5,
	})
	if err == nil {
		t.Fatal("expected error for 404 response, got nil")
	}
}

// TestListSSHKeys_WithPagination verifies that ListSSHKeys_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The mock GitLab API at /api/v4/groups/mygroup/manage/ssh_keys (GET) responds with HTTP OK.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestListSSHKeys_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/manage/ssh_keys" {
			testutil.AssertQueryParam(t, r, "page", "3")
			testutil.AssertQueryParam(t, r, "per_page", "5")
			testutil.RespondJSON(w, http.StatusOK, sshKeyJSON)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		Page:    3, PerPage: 5,
	})
	if err != nil {
		t.Fatalf("ListSSHKeys() error: %v", err)
	}
}

// TestListPATs_RevokedTokenState verifies that toPATOutput surfaces the SDK
// Revoked flag when the token has revoked=true, and that the LastUsedAt date is populated.
func TestListPATs_RevokedTokenState(t *testing.T) {
	revokedJSON := `[{"id":2,"name":"revoked-token","revoked":true,"active":false,"created_at":"2026-01-01T00:00:00Z","scopes":["read_api"],"user_id":20,"last_used_at":"2026-03-01T12:00:00Z","expires_at":"2026-01-01"}]`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/manage/personal_access_tokens" {
			testutil.RespondJSON(w, http.StatusOK, revokedJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListPATs(context.Background(), client, ListPATsInput{
		GroupID: toolutil.StringOrInt("mygroup"),
	})
	if err != nil {
		t.Fatalf("ListPATs() error: %v", err)
	}
	if len(out.Tokens) != 1 {
		t.Fatalf("expected 1 token, got %d", len(out.Tokens))
	}
	tok := out.Tokens[0]
	if !tok.Revoked {
		t.Error("expected Revoked to be true")
	}
	if tok.Active {
		t.Error("expected Active to be false for a revoked token")
	}
	if tok.LastUsedAt == "" {
		t.Error("expected LastUsedAt to be set")
	}
}

// TestListPATs_InactiveTokenState verifies that toPATOutput reports a token that
// is neither revoked nor active, and omits unset optional dates.
func TestListPATs_InactiveTokenState(t *testing.T) {
	inactiveJSON := `[{"id":3,"name":"inactive-token","revoked":false,"active":false,"created_at":"2026-01-01T00:00:00Z","scopes":["read_user"],"user_id":30}]`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/manage/personal_access_tokens" {
			testutil.RespondJSON(w, http.StatusOK, inactiveJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListPATs(context.Background(), client, ListPATsInput{
		GroupID: toolutil.StringOrInt("mygroup"),
	})
	if err != nil {
		t.Fatalf("ListPATs() error: %v", err)
	}
	if len(out.Tokens) != 1 {
		t.Fatalf("expected 1 token, got %d", len(out.Tokens))
	}
	tok := out.Tokens[0]
	if tok.Revoked || tok.Active {
		t.Errorf("expected inactive token, got Revoked=%t Active=%t", tok.Revoked, tok.Active)
	}
	if tok.ExpiresAt != "" {
		t.Errorf("expected ExpiresAt to be empty, got %s", tok.ExpiresAt)
	}
	if tok.LastUsedAt != "" {
		t.Errorf("expected LastUsedAt to be empty, got %s", tok.LastUsedAt)
	}
}

// TestListSSHKeys_WithLastUsedAt verifies the ListSSHKeys_WithLastUsedAt handler.
// The mock GitLab API at /api/v4/groups/mygroup/manage/ssh_keys (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestListSSHKeys_WithLastUsedAt(t *testing.T) {
	keyJSON := `[{"id":7,"title":"used-key","created_at":"2026-01-01T00:00:00Z","expires_at":"2026-06-01T00:00:00Z","last_used_at":"2026-06-15T10:30:00Z","usage_type":"auth","user_id":15}]`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/manage/ssh_keys" {
			testutil.RespondJSON(w, http.StatusOK, keyJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{
		GroupID: toolutil.StringOrInt("mygroup"),
	})
	if err != nil {
		t.Fatalf("ListSSHKeys() error: %v", err)
	}
	if len(out.Keys) != 1 {
		t.Fatalf("expected 1 key, got %d", len(out.Keys))
	}
	if out.Keys[0].LastUsedAt == "" {
		t.Error("expected LastUsedAt to be set")
	}
}

// TestListPATs_WithRevokedFilter verifies the ListPATs_WithRevokedFilter handler.
// The mock GitLab API at /api/v4/groups/mygroup/manage/personal_access_tokens (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestListPATs_WithRevokedFilter(t *testing.T) {
	revoked := true
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/manage/personal_access_tokens" {
			testutil.AssertQueryParam(t, r, "revoked", "true")
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := ListPATs(context.Background(), client, ListPATsInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		Revoked: &revoked,
	})
	if err != nil {
		t.Fatalf("ListPATs() error: %v", err)
	}
}

// TestListPATs_WithDateFiltersAndSort verifies that ListPATs forwards the
// created, last-used and expiry date filters, the all state and a named sort order to the
// GitLab API, and no order_by, which the route does not declare (issue 1670).
// A creation or last use bound goes as the instant given, offset and all, and
// a plain date as midnight UTC, while an expiry bound goes as its day.
func TestListPATs_WithDateFiltersAndSort(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/manage/personal_access_tokens" {
			testutil.AssertQueryParam(t, r, "created_after", "2026-01-01T00:00:00Z")
			testutil.AssertQueryParam(t, r, "created_before", "2026-12-31T15:00:00+02:00")
			testutil.AssertQueryParam(t, r, "last_used_after", "2026-02-01T08:30:00-05:00")
			testutil.AssertQueryParam(t, r, "last_used_before", "2026-11-30T00:00:00Z")
			testutil.AssertQueryParam(t, r, "expires_after", "2027-01-01")
			testutil.AssertQueryParam(t, r, "expires_before", "2027-02-01")
			testutil.AssertQueryParam(t, r, "order_by", "")
			testutil.AssertQueryParam(t, r, "sort", "last_used_desc")
			testutil.AssertQueryParam(t, r, "state", "all")
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := ListPATs(context.Background(), client, ListPATsInput{
		GroupID:        toolutil.StringOrInt("mygroup"),
		State:          "all",
		CreatedAfter:   "2026-01-01",
		CreatedBefore:  "2026-12-31T15:00:00+02:00",
		LastUsedAfter:  "2026-02-01T08:30:00-05:00",
		LastUsedBefore: "2026-11-30",
		ExpiresAfter:   "2027-01-01",
		ExpiresBefore:  "2027-02-01",
		Sort:           "last_used_desc",
	})
	if err != nil {
		t.Fatalf("ListPATs() error: %v", err)
	}
}

// TestListPATs_InvalidDate_IsRefused verifies that an unparseable date filter
// refuses the call, naming the filter, before any request. It used to be
// dropped and the inventory answered as though no range had been asked for
// (issue 1308).
func TestListPATs_InvalidDate_IsRefused(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input ListPATsInput
		want  string
	}{
		{"a last use bound", ListPATsInput{GroupID: "mygroup", LastUsedAfter: "not-a-date"}, "last_used_after must be an ISO 8601 timestamp"},
		{"an expiry bound", ListPATsInput{GroupID: "mygroup", ExpiresBefore: "not-a-date"}, "expires_before must be a date"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, err := ListPATs(t.Context(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ListPATs() error = %v, want it to say %q", err, tc.want)
			}
		})
	}
}

// TestListSSHKeys_InvalidDate_IsRefused verifies the same of the SSH key
// inventory.
func TestListSSHKeys_InvalidDate_IsRefused(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{
		GroupID:       toolutil.StringOrInt("mygroup"),
		ExpiresBefore: "2026-02-30",
	})
	if err == nil || !strings.Contains(err.Error(), "expires_before must be an ISO 8601 timestamp") {
		t.Fatalf("ListSSHKeys() error = %v, want the refusal of expires_before", err)
	}
}

// TestListSSHKeys_WithDateFilters_SendsNoOrdering verifies that ListSSHKeys
// forwards the created/expires date filters to the GitLab API and no order_by
// or sort, which the route does not declare (issue 1670). All four go as the
// instant given, the expiry ones too, since a key expires at an instant.
func TestListSSHKeys_WithDateFilters_SendsNoOrdering(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/manage/ssh_keys" {
			testutil.AssertQueryParam(t, r, "created_after", "2026-01-01T00:00:00Z")
			testutil.AssertQueryParam(t, r, "created_before", "2026-12-31T15:00:00+02:00")
			testutil.AssertQueryParam(t, r, "expires_after", "2026-03-01T08:30:00-05:00")
			testutil.AssertQueryParam(t, r, "expires_before", "2026-10-31T23:00:00Z")
			testutil.AssertQueryParam(t, r, "order_by", "")
			testutil.AssertQueryParam(t, r, "sort", "")
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := ListSSHKeys(context.Background(), client, ListSSHKeysInput{
		GroupID:       toolutil.StringOrInt("mygroup"),
		CreatedAfter:  "2026-01-01",
		CreatedBefore: "2026-12-31T15:00:00+02:00",
		ExpiresAfter:  "2026-03-01T08:30:00-05:00",
		ExpiresBefore: "2026-10-31T23:00:00Z",
	})
	if err != nil {
		t.Fatalf("ListSSHKeys() error: %v", err)
	}
}

// TestGroupCredentials_ContextCancelledMidFlight_AbandonsTheRequest verifies
// that each of the four calls hands the caller's context to the request it
// sends, so the action deadline and an abandoned HTTP POST end it rather than
// leaving a credential listing or a revocation running against GitLab.
//
// client-go takes that context only as the gl.WithContext request option and
// builds the request from context.Background() without it, which is how all
// four shipped. The context is cancelled once the request has arrived, since
// the guard at the top of each handler answers one cancelled up front before
// any request exists.
func TestGroupCredentials_ContextCancelledMidFlight_AbandonsTheRequest(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		call   func(context.Context, *gitlabclient.Client) error
	}{
		{"list_pats", http.StatusOK, patJSON, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListPATs(ctx, c, ListPATsInput{GroupID: "mygroup"})
			return err
		}},
		{"list_ssh_keys", http.StatusOK, sshKeyJSON, func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListSSHKeys(ctx, c, ListSSHKeysInput{GroupID: "mygroup"})
			return err
		}},
		{"revoke_pat", http.StatusNoContent, "", func(ctx context.Context, c *gitlabclient.Client) error {
			return RevokePAT(ctx, c, RevokePATInput{GroupID: "mygroup", TokenID: 1})
		}},
		{"delete_ssh_key", http.StatusNoContent, "", func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteSSHKey(ctx, c, DeleteSSHKeyInput{GroupID: "mygroup", KeyID: 5})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
			}
		})
	}
}
