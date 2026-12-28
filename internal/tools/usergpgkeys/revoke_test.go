// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// revoke_test.go covers the two GPG key revokes: the routes they post to, the
// identifiers they refuse before sending, the refusals and their hints, the
// context each request carries, and the Markdown of the confirmation.
package usergpgkeys

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestRevoke_Success_PostsToTheRevokeRoute holds the revoke of the caller's
// own key to POST /user/gpg_keys/:key_id/revoke, which GitLab answers 202
// with no body.
func TestRevoke_Success_PostsToTheRevokeRoute(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/user/gpg_keys/7/revoke", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := Revoke(t.Context(), client, RevokeInput{KeyID: 7})
	if err != nil {
		t.Fatalf("Revoke() error: %v", err)
	}
	if out.KeyID != 7 || out.UserID != 0 || !out.Revoked {
		t.Errorf("output = %+v, want key 7 revoked with no owner named", out)
	}
}

// TestRevokeForUser_Success_PostsToTheUsersRevokeRoute holds the
// administrator's revoke to POST /users/:id/gpg_keys/:key_id/revoke.
func TestRevokeForUser_Success_PostsToTheUsersRevokeRoute(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/users/3/gpg_keys/7/revoke", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := RevokeForUser(t.Context(), client, RevokeForUserInput{UserID: 3, KeyID: 7})
	if err != nil {
		t.Fatalf("RevokeForUser() error: %v", err)
	}
	if out.KeyID != 7 || out.UserID != 3 || !out.Revoked {
		t.Errorf("output = %+v, want key 7 of user 3 revoked", out)
	}
}

// TestRevoke_MissingIdentifiers_SendNothing verifies each revoke refuses a
// missing identifier, naming it, before any request.
func TestRevoke_MissingIdentifiers_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	tests := []struct {
		name string
		call func() error
		want string
	}{
		{name: "own key without key_id", call: func() error {
			_, err := Revoke(t.Context(), client, RevokeInput{})
			return err
		}, want: "key_id"},
		{name: "user's key without user_id", call: func() error {
			_, err := RevokeForUser(t.Context(), client, RevokeForUserInput{KeyID: 7})
			return err
		}, want: "user_id"},
		{name: "user's key without key_id", call: func() error {
			_, err := RevokeForUser(t.Context(), client, RevokeForUserInput{UserID: 3})
			return err
		}, want: "key_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %s", err, tt.want)
			}
		})
	}
}

// TestRevoke_Refusals_CarryTheirHints drives each revoke against the
// refusals it names a hint for, and holds the error to the hint's words.
func TestRevoke_Refusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		name   string
		call   func(context.Context, *gitlabclient.Client) error
		status int
		want   string
	}{
		{name: "own key not found", call: revokeOwn, status: http.StatusNotFound, want: "user.gpg_keys"},
		{name: "own key server error", call: revokeOwn, status: http.StatusInternalServerError, want: opRevokeGPGKey},
		{name: "user's key forbidden", call: revokeUsers, status: http.StatusForbidden, want: "administrator token"},
		{name: "user's key not found", call: revokeUsers, status: http.StatusNotFound, want: "user.gpg_keys_for_user"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			err := tt.call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to say %q", err, tt.want)
			}
		})
	}
}

// TestRevoke_Requests_CarryTheHandlersContext proves each revoke sends its
// request with the caller's context.
func TestRevoke_Requests_CarryTheHandlersContext(t *testing.T) {
	for name, call := range map[string]func(context.Context, *gitlabclient.Client) error{"own": revokeOwn, "user's": revokeUsers} {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusAccepted)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
			}
		})
	}
}

// TestRevoke_RequestNotBuilt_EndsTheRevoke holds each revoke to a request that
// could not be built: it ends in that failure under its own operation, having
// asked for that one request.
func TestRevoke_RequestNotBuilt_EndsTheRevoke(t *testing.T) {
	tests := []struct {
		name, op, path string
		call           func(context.Context, *gitlabclient.Client) error
	}{
		{name: "own", op: opRevokeGPGKey, path: "/api/v4/user/gpg_keys/7/revoke", call: revokeOwn},
		{name: "user's", op: opRevokeGPGKeyForUser, path: "/api/v4/users/3/gpg_keys/7/revoke", call: revokeUsers},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, http.MethodPost, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want one under %s", err, tt.op)
			}
		})
	}
}

// TestRevoke_CancelledContext_SendsNothing verifies each revoke returns the
// context's error, with no operation around it, when called with a context
// already cancelled.
func TestRevoke_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	ctx := testutil.CancelledCtx(t)
	for name, call := range map[string]func(context.Context, *gitlabclient.Client) error{"own": revokeOwn, "user's": revokeUsers} {
		t.Run(name, func(t *testing.T) {
			if err := call(ctx, client); err == nil || err.Error() != context.Canceled.Error() {
				t.Errorf("error = %v, want %v and nothing around it", err, context.Canceled)
			}
		})
	}
}

// TestFormatRevokeMarkdownString_NamesTheKeyAndWhatItUnverified verifies the
// confirmation names the key, says the signed commits are no longer
// verified, and points at the listing of the account the key was on.
func TestFormatRevokeMarkdownString_NamesTheKeyAndWhatItUnverified(t *testing.T) {
	tests := []struct {
		name  string
		out   RevokeOutput
		wants []string
	}{
		{name: "own", out: RevokeOutput{KeyID: 7, Revoked: true}, wants: []string{"GPG Key Revoked", "7", "no longer show as verified", actionUserGPGKeys}},
		{name: "user's", out: RevokeOutput{KeyID: 7, UserID: 3, Revoked: true}, wants: []string{"User ID", "3", actionUserGPGKeysForUser}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := FormatRevokeMarkdownString(tt.out)
			for _, want := range tt.wants {
				if !strings.Contains(md, want) {
					t.Errorf("markdown lacks %q:\n%s", want, md)
				}
			}
		})
	}
}

// revokeOwn revokes key 7 of the caller.
func revokeOwn(ctx context.Context, c *gitlabclient.Client) error {
	_, err := Revoke(ctx, c, RevokeInput{KeyID: 7})
	return err
}

// revokeUsers revokes key 7 of user 3.
func revokeUsers(ctx context.Context, c *gitlabclient.Client) error {
	_, err := RevokeForUser(ctx, c, RevokeForUserInput{UserID: 3, KeyID: 7})
	return err
}
