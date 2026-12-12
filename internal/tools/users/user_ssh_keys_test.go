// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// user_ssh_keys_test.go contains unit tests for GitLab user SSH key
// management operations. Tests use httptest to mock the GitLab Users API.
package users

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestListSSHKeysForUser_Success verifies ListSSHKeysForUser returns the key
// list when GET /users/:id/keys responds 200 with one key.
func TestListSSHKeysForUser_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/users/42/keys" {
			testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"title":"my-key","key":"ssh-rsa AAA","created_at":"2026-01-15T10:00:00Z"}]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := ListSSHKeysForUser(context.Background(), client, ListSSHKeysForUserInput{UserID: "42"})
	if err != nil {
		t.Fatalf("ListSSHKeysForUser() unexpected error: %v", err)
	}
	if len(out.Keys) != 1 {
		t.Fatalf("len(out.Keys) = %d, want 1", len(out.Keys))
	}
}

// TestListSSHKeysForUser_PageAndOrder_ReachTheQuery verifies that the page,
// its size and the ordering a caller gives are asked of GitLab, and that a
// call that gives none sends no query: the fixture answers the same list
// either way, so the query is the only place the answer can be read.
func TestListSSHKeysForUser_PageAndOrder_ReachTheQuery(t *testing.T) {
	tests := []struct {
		name  string
		input ListSSHKeysForUserInput
		want  url.Values
	}{
		{"page and per_page", ListSSHKeysForUserInput{Page: 2, PerPage: 30}, url.Values{"page": {"2"}, "per_page": {"30"}}},
		{"order_by and sort", ListSSHKeysForUserInput{OrderBy: "id", Sort: "desc"}, url.Values{"order_by": {"id"}, "sort": {"desc"}}},
		{"nothing", ListSSHKeysForUserInput{}, url.Values{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got capturedRequest
			client := testutil.NewTestClient(t, recordRequest(t, "/api/v4/users/42/keys", &got, http.StatusOK,
				`[{"id":1,"title":"my-key","key":"ssh-rsa AAA"}]`))
			input := tt.input
			input.UserID = "42"
			out, err := ListSSHKeysForUser(context.Background(), client, input)
			if err != nil {
				t.Fatalf("ListSSHKeysForUser() unexpected error: %v", err)
			}
			if len(out.Keys) != 1 {
				t.Errorf("keys = %+v, want the one fixture entry", out.Keys)
			}
			assertSent(t, "keys query", got.query, tt.want)
		})
	}
}

// TestGetSSHKey_Success verifies GetSSHKey returns the key payload when
// GET /user/keys/:id responds 200 OK.
func TestGetSSHKey_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/user/keys/1" {
			testutil.RespondJSON(w, http.StatusOK, `{"id":1,"title":"my-key","key":"ssh-rsa AAA","created_at":"2026-01-15T10:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetSSHKey(context.Background(), client, GetSSHKeyInput{KeyID: 1})
	if err != nil {
		t.Fatalf("GetSSHKey() unexpected error: %v", err)
	}
	if out.ID != 1 {
		t.Errorf("out.ID = %d, want 1", out.ID)
	}
}

// TestAddSSHKey_Success verifies AddSSHKey returns the created key when
// POST /user/keys responds 201 Created.
func TestAddSSHKey_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/user/keys" {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"title":"my-key","key":"ssh-rsa AAA","created_at":"2026-01-15T10:00:00Z"}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := AddSSHKey(context.Background(), client, AddSSHKeyInput{Title: "my-key", Key: "ssh-rsa AAA"})
	if err != nil {
		t.Fatalf("AddSSHKey() unexpected error: %v", err)
	}
	if out.ID != 1 {
		t.Errorf("out.ID = %d, want 1", out.ID)
	}
}

// TestAddSSHKey_MissingTitle verifies AddSSHKey returns a validation error when
// the title field is empty, without hitting the API.
func TestAddSSHKey_MissingTitle(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := AddSSHKey(context.Background(), client, AddSSHKeyInput{Key: "ssh-rsa AAA"})
	if err == nil {
		t.Fatal("expected error for missing title, got nil")
	}
}

// TestDeleteSSHKey_Success verifies DeleteSSHKey reports Deleted=true when
// DELETE /user/keys/:id responds 204 No Content.
func TestDeleteSSHKey_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v4/user/keys/1" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := DeleteSSHKey(context.Background(), client, DeleteSSHKeyInput{KeyID: 1})
	if err != nil {
		t.Fatalf("DeleteSSHKey() unexpected error: %v", err)
	}
	if !out.Deleted {
		t.Error("out.Deleted = false, want true")
	}
}

const sshKeyJSON = `{"id":1,"title":"my-key","key":"ssh-rsa AAAA...BBBB","usage_type":"auth","created_at":"2026-01-15T10:00:00Z","expires_at":"2026-01-15T00:00:00Z"}`

// TestGetSSHKeyForUser_Success verifies retrieving an SSH key for a specific user.
func TestGetSSHKeyForUser_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/users/42/keys/1" {
			testutil.RespondJSON(w, http.StatusOK, sshKeyJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := GetSSHKeyForUser(context.Background(), client, GetSSHKeyForUserInput{UserID: 42, KeyID: 1})
	if err != nil {
		t.Fatalf("GetSSHKeyForUser() unexpected error: %v", err)
	}
	if out.ID != 1 {
		t.Errorf("ID = %d, want 1", out.ID)
	}
	if out.Title != "my-key" {
		t.Errorf("Title = %q, want %q", out.Title, "my-key")
	}
	if out.UsageType != "auth" {
		t.Errorf("UsageType = %q, want %q", out.UsageType, "auth")
	}
}

// TestGetSSHKeyForUser_MissingUserID verifies validation error for zero user_id.
func TestGetSSHKeyForUser_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := GetSSHKeyForUser(context.Background(), client, GetSSHKeyForUserInput{KeyID: 1})
	if err == nil {
		t.Fatal("expected error for missing user_id, got nil")
	}
}

// TestGetSSHKeyForUser_MissingKeyID verifies validation error for zero key_id.
func TestGetSSHKeyForUser_MissingKeyID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := GetSSHKeyForUser(context.Background(), client, GetSSHKeyForUserInput{UserID: 42})
	if err == nil {
		t.Fatal("expected error for missing key_id, got nil")
	}
}

// TestGetSSHKeyForUser_APIError verifies error handling on API failure.
func TestGetSSHKeyForUser_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := GetSSHKeyForUser(context.Background(), client, GetSSHKeyForUserInput{UserID: 42, KeyID: 999})
	if err == nil {
		t.Fatal("expected error for API failure, got nil")
	}
}

// TestGetSSHKeyForUser_CancelledContext verifies context cancellation.
func TestGetSSHKeyForUser_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := GetSSHKeyForUser(ctx, client, GetSSHKeyForUserInput{UserID: 42, KeyID: 1})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestAddSSHKeyForUser_Success verifies adding an SSH key to a specific user.
func TestAddSSHKeyForUser_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/users/42/keys" {
			testutil.RespondJSON(w, http.StatusCreated, sshKeyJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := AddSSHKeyForUser(context.Background(), client, AddSSHKeyForUserInput{
		UserID:    42,
		Title:     "my-key",
		Key:       "ssh-rsa AAAA...BBBB",
		ExpiresAt: "2026-01-15",
		UsageType: "auth",
	})
	if err != nil {
		t.Fatalf("AddSSHKeyForUser() unexpected error: %v", err)
	}
	if out.ID != 1 {
		t.Errorf("ID = %d, want 1", out.ID)
	}
}

// TestAddSSHKeyForUser_MissingUserID verifies validation for zero user_id.
func TestAddSSHKeyForUser_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := AddSSHKeyForUser(context.Background(), client, AddSSHKeyForUserInput{Title: "k", Key: "ssh-rsa X"})
	if err == nil {
		t.Fatal("expected error for missing user_id, got nil")
	}
}

// TestAddSSHKeyForUser_MissingTitle verifies validation for empty title.
func TestAddSSHKeyForUser_MissingTitle(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := AddSSHKeyForUser(context.Background(), client, AddSSHKeyForUserInput{UserID: 42, Key: "ssh-rsa X"})
	if err == nil {
		t.Fatal("expected error for missing title, got nil")
	}
}

// TestAddSSHKeyForUser_MissingKey verifies validation for empty key.
func TestAddSSHKeyForUser_MissingKey(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := AddSSHKeyForUser(context.Background(), client, AddSSHKeyForUserInput{UserID: 42, Title: "k"})
	if err == nil {
		t.Fatal("expected error for missing key, got nil")
	}
}

// TestAddSSHKeyForUser_APIError verifies error handling on API failure.
func TestAddSSHKeyForUser_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnprocessableEntity, `{"message":"key already exists"}`)
	}))

	_, err := AddSSHKeyForUser(context.Background(), client, AddSSHKeyForUserInput{
		UserID: 42, Title: "dup", Key: "ssh-rsa AAAA",
	})
	if err == nil {
		t.Fatal("expected error for API failure, got nil")
	}
}

// TestAddSSHKeyForUser_CancelledContext verifies context cancellation.
func TestAddSSHKeyForUser_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{}`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := AddSSHKeyForUser(ctx, client, AddSSHKeyForUserInput{
		UserID: 42, Title: "k", Key: "ssh-rsa X",
	})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestDeleteSSHKeyForUser_Success verifies deleting an SSH key for a specific user.
func TestDeleteSSHKeyForUser_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v4/users/42/keys/1" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := DeleteSSHKeyForUser(context.Background(), client, DeleteSSHKeyForUserInput{UserID: 42, KeyID: 1})
	if err != nil {
		t.Fatalf("DeleteSSHKeyForUser() unexpected error: %v", err)
	}
	if !out.Deleted {
		t.Error("Deleted = false, want true")
	}
	if out.KeyID != 1 {
		t.Errorf("KeyID = %d, want 1", out.KeyID)
	}
}

// TestDeleteSSHKeyForUser_MissingUserID verifies validation for zero user_id.
func TestDeleteSSHKeyForUser_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := DeleteSSHKeyForUser(context.Background(), client, DeleteSSHKeyForUserInput{KeyID: 1})
	if err == nil {
		t.Fatal("expected error for missing user_id, got nil")
	}
}

// TestDeleteSSHKeyForUser_MissingKeyID verifies validation for zero key_id.
func TestDeleteSSHKeyForUser_MissingKeyID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := DeleteSSHKeyForUser(context.Background(), client, DeleteSSHKeyForUserInput{UserID: 42})
	if err == nil {
		t.Fatal("expected error for missing key_id, got nil")
	}
}

// TestDeleteSSHKeyForUser_APIError verifies error handling on API failure.
func TestDeleteSSHKeyForUser_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := DeleteSSHKeyForUser(context.Background(), client, DeleteSSHKeyForUserInput{UserID: 42, KeyID: 999})
	if err == nil {
		t.Fatal("expected error for API failure, got nil")
	}
}

// TestDeleteSSHKeyForUser_CancelledContext verifies context cancellation.
func TestDeleteSSHKeyForUser_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := DeleteSSHKeyForUser(ctx, client, DeleteSSHKeyForUserInput{UserID: 42, KeyID: 1})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestListSSHKeysForUser_MissingUserID verifies validation for an empty
// user_id, refused before any request.
func TestListSSHKeysForUser_MissingUserID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := ListSSHKeysForUser(context.Background(), client, ListSSHKeysForUserInput{})
	if err == nil || !strings.Contains(err.Error(), "user_id is required") {
		t.Fatalf("error = %v, want the refusal of a missing user_id", err)
	}
}

// TestListSSHKeysForUser_IDOrUsername_NamesTheUserInThePath verifies that
// user_id takes the ID or the username of the user, as GET
// /users/:user_id/keys does, and reaches the path as the caller wrote it.
func TestListSSHKeysForUser_IDOrUsername_NamesTheUserInThePath(t *testing.T) {
	assertUserIdentifierReachesThePath(t, ListSSHKeysForUser, "/keys", `[]`)
}

// TestListSSHKeysForUser_APIError verifies error handling on API failure.
func TestListSSHKeysForUser_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := ListSSHKeysForUser(context.Background(), client, ListSSHKeysForUserInput{UserID: "42"})
	if err == nil {
		t.Fatal("expected error for API failure, got nil")
	}
}

// TestListSSHKeysForUser_NotFound_HintNamesTheActionForEachSpelling verifies
// the 404 hint of the listing names an action that can verify each spelling
// user_id takes: user.get for an ID, since user.list has no filter by ID, and
// user.list by its exact username filter for a username, since user.get
// takes an ID alone. A hint naming one of them would send a model that wrote
// the other spelling to an action that cannot check it. The hint is advice
// about a missing user, so a 403 does not carry it.
func TestListSSHKeysForUser_NotFound_HintNamesTheActionForEachSpelling(t *testing.T) {
	const want = "Suggestion: verify user_id with user.get when it is an ID, " +
		"or with user.list (username filter) when it is a username"

	for _, tt := range []struct {
		name     string
		status   int
		wantHint bool
	}{
		{"not found", http.StatusNotFound, true},
		{"forbidden", http.StatusForbidden, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"nope"}`)
			}))

			_, err := ListSSHKeysForUser(context.Background(), client, ListSSHKeysForUserInput{UserID: "42"})
			if err == nil {
				t.Fatal("expected error for API failure, got nil")
			}
			if got := strings.Contains(err.Error(), want); got != tt.wantHint {
				t.Errorf("error %q carries the hint = %t, want %t (%q)", err, got, tt.wantHint, want)
			}
		})
	}
}

// TestListSSHKeysForUser_CancelledContext verifies context cancellation.
func TestListSSHKeysForUser_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := ListSSHKeysForUser(ctx, client, ListSSHKeysForUserInput{UserID: "42"})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestGetSSHKey_MissingKeyID verifies validation for zero key_id.
func TestGetSSHKey_MissingKeyID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := GetSSHKey(context.Background(), client, GetSSHKeyInput{})
	if err == nil {
		t.Fatal("expected error for missing key_id, got nil")
	}
}

// TestGetSSHKey_APIError verifies error handling on API failure.
func TestGetSSHKey_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := GetSSHKey(context.Background(), client, GetSSHKeyInput{KeyID: 999})
	if err == nil {
		t.Fatal("expected error for API failure, got nil")
	}
}

// TestGetSSHKey_CancelledContext verifies context cancellation.
func TestGetSSHKey_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := GetSSHKey(ctx, client, GetSSHKeyInput{KeyID: 1})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestAddSSHKey_WithExpiresAtAndUsageType verifies AddSSHKey with all optional fields.
func TestAddSSHKey_WithExpiresAtAndUsageType(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v4/user/keys" {
			testutil.RespondJSON(w, http.StatusCreated, sshKeyJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := AddSSHKey(context.Background(), client, AddSSHKeyInput{
		Title:     "my-key",
		Key:       "ssh-rsa AAAA...BBBB",
		ExpiresAt: "2026-01-15",
		UsageType: "auth",
	})
	if err != nil {
		t.Fatalf("AddSSHKey() unexpected error: %v", err)
	}
	if out.ID != 1 {
		t.Errorf("ID = %d, want 1", out.ID)
	}
	if out.ExpiresAt == "" {
		t.Error("expected non-empty ExpiresAt")
	}
}

// TestAddSSHKey_EachOptionReachesTheRequest drives one optional field at a time
// and compares the whole body against the two required keys plus that one. The
// expiry is the reason to compare rather than read the response: the fixture
// answers with an expiry whether or not one was asked for, so the test above
// passes with the option dropped. An RFC 3339 expiry is the case issue 1308
// found dropped, which created a key that never expired. GitLab takes a
// timestamp here, so the instant is sent as given, offset included, rather
// than the date client-go's option struct would write, which GitLab reads as
// midnight UTC; a bare date is that midnight. A value that
// is no timestamp at all is refused, see
// [TestAddSSHKey_UnparsableExpiresAt_IsRefused].
func TestAddSSHKey_EachOptionReachesTheRequest(t *testing.T) {
	tests := []struct {
		name  string
		input AddSSHKeyInput
		want  map[string]any
	}{
		{"expires_at", AddSSHKeyInput{ExpiresAt: "2026-01-15"}, map[string]any{"expires_at": "2026-01-15T00:00:00Z"}},
		{"rfc3339 expires_at", AddSSHKeyInput{ExpiresAt: "2026-12-31T23:00:00Z"}, map[string]any{"expires_at": "2026-12-31T23:00:00Z"}},
		{"expires_at with an offset", AddSSHKeyInput{ExpiresAt: "2026-12-31T23:00:00-05:00"}, map[string]any{"expires_at": "2026-12-31T23:00:00-05:00"}},
		{"usage_type", AddSSHKeyInput{UsageType: "signing"}, map[string]any{"usage_type": "signing"}},
		{"nothing", AddSSHKeyInput{}, map[string]any{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got capturedRequest
			client := testutil.NewTestClient(t, recordRequest(t, "/api/v4/user/keys", &got, http.StatusCreated, sshKeyJSON))

			input := tt.input
			input.Title, input.Key = "my-key", "ssh-rsa AAAA"
			if _, err := AddSSHKey(context.Background(), client, input); err != nil {
				t.Fatalf("AddSSHKey() unexpected error: %v", err)
			}

			want := map[string]any{"title": "my-key", "key": "ssh-rsa AAAA"}
			maps.Copy(want, tt.want)
			assertSent(t, "add key body", got.body, want)
		})
	}
}

// TestAddSSHKeyForUser_ExpiresAt_ReachesTheRequestAsTheInstant verifies the
// administrator's key creation sends the expiry as the instant it was given,
// as [TestAddSSHKey_EachOptionReachesTheRequest] holds for the caller's own:
// both share one option builder, and this holds the second call site to it.
func TestAddSSHKeyForUser_ExpiresAt_ReachesTheRequestAsTheInstant(t *testing.T) {
	var got capturedRequest
	client := testutil.NewTestClient(t, recordRequest(t, "/api/v4/users/42/keys", &got, http.StatusCreated, sshKeyJSON))
	if _, err := AddSSHKeyForUser(context.Background(), client, AddSSHKeyForUserInput{
		UserID: 42, Title: "my-key", Key: "ssh-rsa AAAA", ExpiresAt: "2026-12-31T23:00:00Z",
	}); err != nil {
		t.Fatalf("AddSSHKeyForUser() unexpected error: %v", err)
	}
	assertSent(t, "add key for user body", got.body, map[string]any{
		"title": "my-key", "key": "ssh-rsa AAAA", "expires_at": "2026-12-31T23:00:00Z",
	})
}

// TestAddSSHKey_UnparsableExpiresAt_IsRefused verifies that both key
// creations refuse an expiry they cannot read, naming it, before any request,
// rather than create a key that never expires.
func TestAddSSHKey_UnparsableExpiresAt_IsRefused(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := AddSSHKey(context.Background(), client, AddSSHKeyInput{Title: "k", Key: "ssh-rsa AAAA", ExpiresAt: "not-a-date"})
	if err == nil || !strings.Contains(err.Error(), "expires_at must be an ISO 8601 timestamp") {
		t.Errorf("AddSSHKey() error = %v, want the refusal of expires_at", err)
	}
	_, err = AddSSHKeyForUser(context.Background(), client, AddSSHKeyForUserInput{UserID: 7, Title: "k", Key: "ssh-rsa AAAA", ExpiresAt: "31/12/2026"})
	if err == nil || !strings.Contains(err.Error(), "expires_at must be an ISO 8601 timestamp") {
		t.Errorf("AddSSHKeyForUser() error = %v, want the refusal of expires_at", err)
	}
}

// TestSSHKeyHandlers_PublishTheLastUse verifies that every key handler,
// ListSSHKeys included, publishes the last use lib/api/entities/ssh_key.rb
// sends on every key, which client-go's SSHKey decodes as of v3.19.0. One
// case per handler, because each converts on a line of its own.
func TestSSHKeyHandlers_PublishTheLastUse(t *testing.T) {
	const (
		object = `{"id":1,"title":"my-key","last_used_at":"2026-04-07T08:09:10.000Z"}`
		want   = "2026-04-07T08:09:10Z"
	)

	tests := []struct {
		name     string
		response string
		call     func(client *gitlabclient.Client) (SSHKeyOutput, error)
	}{
		{"list", `[` + object + `]`, func(c *gitlabclient.Client) (SSHKeyOutput, error) {
			out, err := ListSSHKeys(context.Background(), c, ListSSHKeysInput{})
			return firstKey(out), err
		}},
		{"list for user", `[` + object + `]`, func(c *gitlabclient.Client) (SSHKeyOutput, error) {
			out, err := ListSSHKeysForUser(context.Background(), c, ListSSHKeysForUserInput{UserID: "42"})
			return firstKey(out), err
		}},
		{"get", object, func(c *gitlabclient.Client) (SSHKeyOutput, error) {
			return GetSSHKey(context.Background(), c, GetSSHKeyInput{KeyID: 1})
		}},
		{"get for user", object, func(c *gitlabclient.Client) (SSHKeyOutput, error) {
			return GetSSHKeyForUser(context.Background(), c, GetSSHKeyForUserInput{UserID: 42, KeyID: 1})
		}},
		{"add", object, func(c *gitlabclient.Client) (SSHKeyOutput, error) {
			return AddSSHKey(context.Background(), c, AddSSHKeyInput{Title: "my-key", Key: "ssh-rsa AAAA"})
		}},
		{"add for user", object, func(c *gitlabclient.Client) (SSHKeyOutput, error) {
			return AddSSHKeyForUser(context.Background(), c, AddSSHKeyForUserInput{UserID: 42, Title: "my-key", Key: "ssh-rsa AAAA"})
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.response)
			}))

			out, err := tt.call(client)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if out.LastUsedAt != want {
				t.Errorf("last_used_at = %q, want %q", out.LastUsedAt, want)
			}
		})
	}
}

// firstKey returns the first key of a list, or the zero key when the list is
// empty, so a list handler fits the same table as the single-key ones.
func firstKey(out SSHKeyListOutput) SSHKeyOutput {
	if len(out.Keys) == 0 {
		return SSHKeyOutput{}
	}
	return out.Keys[0]
}

// TestSSHKeyHandlers_AnUnreadableKey_IsRefused verifies that every key
// handler refuses a key whose usage_type is not a string rather than
// returning a half-filled one. client-go models every field of the key the
// handlers publish as of v3.19.0, so its decoder is the one that refuses it.
// One case per handler, because each decodes on a line of its own and a
// handler that swallowed the failure would look identical from outside.
func TestSSHKeyHandlers_AnUnreadableKey_IsRefused(t *testing.T) {
	const object = `{"id":1,"title":"my-key","usage_type":7}`

	tests := []struct {
		name     string
		response string
		call     func(client *gitlabclient.Client) error
	}{
		{"list for user", `[` + object + `]`, func(c *gitlabclient.Client) error {
			_, err := ListSSHKeysForUser(context.Background(), c, ListSSHKeysForUserInput{UserID: "42"})
			return err
		}},
		{"get", object, func(c *gitlabclient.Client) error {
			_, err := GetSSHKey(context.Background(), c, GetSSHKeyInput{KeyID: 1})
			return err
		}},
		{"get for user", object, func(c *gitlabclient.Client) error {
			_, err := GetSSHKeyForUser(context.Background(), c, GetSSHKeyForUserInput{UserID: 42, KeyID: 1})
			return err
		}},
		{"add", object, func(c *gitlabclient.Client) error {
			_, err := AddSSHKey(context.Background(), c, AddSSHKeyInput{Title: "my-key", Key: "ssh-rsa AAAA"})
			return err
		}},
		{"add for user", object, func(c *gitlabclient.Client) error {
			_, err := AddSSHKeyForUser(context.Background(), c, AddSSHKeyForUserInput{UserID: 42, Title: "my-key", Key: "ssh-rsa AAAA"})
			return err
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.response)
			}))

			err := tt.call(client)
			if err == nil || !strings.Contains(err.Error(), "cannot unmarshal") {
				t.Errorf("error = %v, want the decode failure", err)
			}
		})
	}
}

// TestAddSSHKey_MissingKey verifies validation for empty key.
func TestAddSSHKey_MissingKey(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := AddSSHKey(context.Background(), client, AddSSHKeyInput{Title: "test"})
	if err == nil {
		t.Fatal("expected error for missing key, got nil")
	}
}

// TestAddSSHKey_APIError verifies error handling on API failure.
func TestAddSSHKey_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnprocessableEntity, `{"message":"key is invalid"}`)
	}))

	_, err := AddSSHKey(context.Background(), client, AddSSHKeyInput{Title: "k", Key: "invalid"})
	if err == nil {
		t.Fatal("expected error for API failure, got nil")
	}
}

// TestAddSSHKey_CancelledContext verifies context cancellation.
func TestAddSSHKey_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{}`)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := AddSSHKey(ctx, client, AddSSHKeyInput{Title: "k", Key: "ssh-rsa X"})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestDeleteSSHKey_MissingKeyID verifies validation for zero key_id.
func TestDeleteSSHKey_MissingKeyID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := DeleteSSHKey(context.Background(), client, DeleteSSHKeyInput{})
	if err == nil {
		t.Fatal("expected error for missing key_id, got nil")
	}
}

// TestDeleteSSHKey_APIError verifies error handling on API failure.
func TestDeleteSSHKey_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := DeleteSSHKey(context.Background(), client, DeleteSSHKeyInput{KeyID: 999})
	if err == nil {
		t.Fatal("expected error for API failure, got nil")
	}
}

// TestDeleteSSHKey_CancelledContext verifies context cancellation.
func TestDeleteSSHKey_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := DeleteSSHKey(ctx, client, DeleteSSHKeyInput{KeyID: 1})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestFormatSSHKeyMarkdownString_WithData verifies the whole SSH key card.
func TestFormatSSHKeyMarkdownString_WithData(t *testing.T) {
	out := SSHKeyOutput{
		ID:        1,
		Title:     "Work Laptop",
		Key:       "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIBig",
		UsageType: "auth",
		CreatedAt: "2026-01-01T00:00:00Z",
		ExpiresAt: "2026-01-01T00:00:00Z",
	}

	assertMarkdown(t, FormatSSHKeyMarkdownString(out),
		"## SSH Key: Work Laptop\n\n"+
			"- **ID**: 1\n"+
			"- **Title**: Work Laptop\n"+
			"- **Key**: `ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIBig`\n"+
			"- **Usage Type**: auth\n"+
			"- **Created**: 1 Jan 2026 00:00 UTC\n"+
			"- **Expires At**: 1 Jan 2026 00:00 UTC\n")
}

// TestFormatSSHKeyMarkdownString_LongKey verifies that a key longer than the
// preview is ellipsized, and that one shorter than it is not: the line used to
// append the ellipsis to every key, including one it had not cut.
func TestFormatSSHKeyMarkdownString_LongKey(t *testing.T) {
	long := "ssh-rsa " + strings.Repeat("A", 60)

	assertMarkdown(t, FormatSSHKeyMarkdownString(SSHKeyOutput{ID: 2, Title: "big", Key: long}),
		"## SSH Key: big\n\n"+
			"- **ID**: 2\n"+
			"- **Title**: big\n"+
			"- **Key**: `ssh-rsa "+strings.Repeat("A", 32)+"...`\n")
}

// TestFormatSSHKeyMarkdownString_MinimalFields verifies that the optional rows
// write nothing when GitLab sent nothing for them.
func TestFormatSSHKeyMarkdownString_MinimalFields(t *testing.T) {
	assertMarkdown(t, FormatSSHKeyMarkdownString(SSHKeyOutput{
		ID: 1, Title: "k", Key: "ssh-rsa AAAA...........BBBBCCCC",
	}),
		"## SSH Key: k\n\n"+
			"- **ID**: 1\n"+
			"- **Title**: k\n"+
			"- **Key**: `ssh-rsa AAAA...........BBBBCCCC`\n")
}

// TestFormatSSHKeyMarkdown_ReturnsMCPResult verifies the MCP result wrapper.
func TestFormatSSHKeyMarkdown_ReturnsMCPResult(t *testing.T) {
	result := FormatSSHKeyMarkdown(SSHKeyOutput{ID: 1, Title: "k", Key: "ssh-rsa X"})
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if len(result.Content) == 0 {
		t.Error("expected non-empty content")
	}
}
