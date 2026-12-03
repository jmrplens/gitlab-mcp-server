// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// user_test.go pins the key generation and the user deletion's tolerance.

package fixture

import (
	"context"
	"net/http"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"
	"golang.org/x/crypto/ssh"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestNewUser_Administrator_CreatesItConfirmedAndRegistersHardDeletion drives
// the user builder against the stub as an administrator's run, with both
// options: one create of a confirmed run-scoped user carrying the flags they
// set and a password, and the user's hard deletion at cleanup.
func TestNewUser_Administrator_CreatesItConfirmedAndRegistersHardDeletion(t *testing.T) {
	stub, e := adminStub(t)
	stub.addUser(7, "u7")
	stub.answers(http.MethodPost, "/api/v4/users", stubCreated(map[string]any{
		"id": 7, "username": "u7", "email": "u7" + userEmailDomain,
	}))
	stub.expectDeletes("user 7")

	got := NewUser(e, "member", AsAdmin(), AsExternal())

	if got.ID != 7 || got.Username != "u7" || got.Email != "u7"+userEmailDomain || !strings.HasPrefix(got.Password, "Pw-") {
		t.Errorf("NewUser() = %+v, want user 7 with the password it was created with", got)
	}
	requireSent(t, stub, "POST /api/v4/users")
	body := stub.recordedRequests()[0].Body
	username, _ := body["username"].(string)
	if !isScopedName(username, "member", e) || body["skip_confirmation"] != true || body["admin"] != true || body["external"] != true {
		t.Errorf("the user was asked for with %v, want a run-scoped confirmed admin and external user", body)
	}
	if body["password"] != got.Password {
		t.Errorf("the user was created with password %v and the builder returned %q", body["password"], got.Password)
	}
}

// TestUserCredentialWrappers_Created_ReturnTheCredentialAndRegisterItsRevocation
// drives the three credential builders against the stub as an administrator's
// run: each sends its one create, returns what a case addresses the
// credential by, and revokes or removes it at cleanup.
func TestUserCredentialWrappers_Created_ReturnTheCredentialAndRegisterItsRevocation(t *testing.T) {
	user := User{ID: 7, Username: "u7"}
	cases := []struct {
		name    string
		create  string
		created map[string]any
		remove  string
		run     func(e *harness.Env) any
		check   func(t *testing.T, got any)
	}{
		{
			name: "personal token", create: "/api/v4/users/7/personal_access_tokens",
			created: map[string]any{"id": 90, "token": "glpat-x", "name": "tok"}, remove: "/api/v4/personal_access_tokens/90",
			run: func(e *harness.Env) any { return NewToken(e, user) },
			check: func(t *testing.T, got any) {
				t.Helper()
				if got != (Token{ID: 90, Value: "glpat-x", UserID: 7, Name: "tok"}) {
					t.Errorf("NewToken() = %+v, want token 90 of user 7", got)
				}
			},
		},
		{
			name: "group token", create: "/api/v4/groups/5/access_tokens",
			created: map[string]any{"id": 91, "token": "glpat-g", "user_id": 33}, remove: "/api/v4/groups/5/access_tokens/91",
			run: func(e *harness.Env) any { return NewGroupToken(e, Group{ID: 5}, gl.MaintainerPermissions, "read_api") },
			check: func(t *testing.T, got any) {
				t.Helper()
				if got != (GroupToken{ID: 91, Value: "glpat-g", UserID: 33, GroupID: 5}) {
					t.Errorf("NewGroupToken() = %+v, want token 91 held by bot 33", got)
				}
			},
		},
		{
			name: "ssh key", create: "/api/v4/users/7/keys",
			created: map[string]any{"id": 12, "title": "key"}, remove: "/api/v4/users/7/keys/12",
			run: func(e *harness.Env) any { return NewSSHKey(e, user) },
			check: func(t *testing.T, got any) {
				t.Helper()
				key, _ := got.(SSHKey)
				if key.ID != 12 || key.Title != "key" || !strings.HasPrefix(key.PublicKey, "ssh-ed25519 ") {
					t.Errorf("NewSSHKey() = %+v, want key 12 with the public half it generated", got)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub, e := adminStub(t)
			stub.answers(http.MethodPost, tc.create, stubCreated(tc.created))
			stub.answers(http.MethodDelete, tc.remove, stubNoContent())

			tc.check(t, tc.run(e))
			requireSent(t, stub, "POST "+tc.create)
		})
	}
}

// TestSSHPublicKey_Generated_ParsesAsAnEd25519AuthorizedKey checks the key
// is in the form GitLab accepts, and that two calls give two keys, since an
// instance refuses a fingerprint it already holds.
func TestSSHPublicKey_Generated_ParsesAsAnEd25519AuthorizedKey(t *testing.T) {
	first, err := SSHPublicKey()
	if err != nil {
		t.Fatalf("SSHPublicKey() error = %v", err)
	}
	parsed, _, _, _, err := ssh.ParseAuthorizedKey([]byte(first))
	if err != nil {
		t.Fatalf("the key does not parse as an authorized key: %v", err)
	}
	if got := parsed.Type(); got != ssh.KeyAlgoED25519 {
		t.Errorf("key type = %q, want %q", got, ssh.KeyAlgoED25519)
	}
	if !strings.HasSuffix(first, "\n") {
		t.Errorf("key %q does not end with the newline authorized_keys carries", first)
	}

	second, err := SSHPublicKey()
	if err != nil {
		t.Fatalf("second SSHPublicKey() error = %v", err)
	}
	if first == second {
		t.Errorf("two generated keys are identical")
	}
}

// TestDeleteUser_States_DeletesAndToleratesGone checks that a user is hard
// deleted and that one already gone is not an error, which is the state a
// rejected or deleted user is left in.
func TestDeleteUser_States_DeletesAndToleratesGone(t *testing.T) {
	stub, client := newStubGitLab(t)
	stub.addUser(30, "disposable")

	if err := DeleteUser(context.Background(), client, 30); err != nil {
		t.Fatalf("DeleteUser() error = %v, want nil", err)
	}
	if err := DeleteUser(context.Background(), client, 30); err != nil {
		t.Errorf("DeleteUser(gone) error = %v, want nil", err)
	}
	if got := stub.recordedDeletes(); len(got) != 1 || got[0] != "user 30" {
		t.Errorf("deletes = %q, want one deletion of user 30", got)
	}
}

// TestUserEmailDomain_Reserved_DeliversNowhere pins the address domain to
// one RFC 2606 reserves, so a confirmation mail can never reach anyone.
func TestUserEmailDomain_Reserved_DeliversNowhere(t *testing.T) {
	if !strings.HasSuffix(userEmailDomain, ".invalid") {
		t.Errorf("userEmailDomain = %q, want a .invalid domain", userEmailDomain)
	}
}
