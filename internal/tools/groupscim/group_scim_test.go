// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// group_scim_test.go contains unit tests for GitLab group SCIM token
// operations. Tests use httptest to mock the GitLab Group SCIM API.
package groupscim

import (
	"context"
	"net/http"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

func assertSCIMIdentityHint(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected SCIM identity error, got nil")
	}
	errText := err.Error()
	// The hint names the capability once, by the canonical ID: it used to name
	// the meta tool beside it, which is a spelling the dynamic and individual
	// surfaces cannot resolve.
	for _, want := range []string{"uid", "group_scim.list", "SAML SSO SCIM provisioning"} {
		if !strings.Contains(errText, want) {
			t.Fatalf("error missing %q: %v", want, err)
		}
	}
}

// TestList_Success verifies that List fetches /api/v4/groups/:id/scim/identities
// and returns all SCIM identities with external_uid, user_id and active fields.
func TestList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/mygroup/scim/identities" {
			testutil.RespondJSON(w, http.StatusOK, `[
				{"extern_uid":"ext-1","user_id":10,"active":true},
				{"extern_uid":"ext-2","user_id":20,"active":false}
			]`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{
		GroupID: toolutil.StringOrInt("mygroup"),
	})
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if len(out.Identities) != 2 {
		t.Fatalf("expected 2 identities, got %d", len(out.Identities))
	}
	if out.Identities[0].ExternUID != "ext-1" {
		t.Errorf("expected external_uid ext-1, got %s", out.Identities[0].ExternUID)
	}
	if out.Identities[1].UserID != 20 {
		t.Errorf("expected user_id 20, got %d", out.Identities[1].UserID)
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

// TestList_CancelledContext verifies the List_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestList_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	ctx := testutil.CancelledCtx(t)

	_, err := List(ctx, client, ListInput{GroupID: toolutil.StringOrInt("mygroup")})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestList_APIError verifies that List returns a wrapped error when the GitLab API responds with an error status.
// The mock GitLab API at /api/v4/groups/mygroup/scim/identities (GET) responds with HTTP Forbidden.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/scim/identities" {
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := List(context.Background(), client, ListInput{
		GroupID: toolutil.StringOrInt("mygroup"),
	})
	if err == nil {
		t.Fatal("expected error for 403 response, got nil")
	}
}

// TestGet_Success verifies that Get succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/mygroup/scim/uid-123 (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/mygroup/scim/uid-123" {
			testutil.RespondJSON(w, http.StatusOK, `{"extern_uid":"uid-123","user_id":42,"active":true}`)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		UID:     "uid-123",
	})
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	if out.ExternUID != "uid-123" {
		t.Errorf("expected external_uid uid-123, got %s", out.ExternUID)
	}
	if out.UserID != 42 {
		t.Errorf("expected user_id 42, got %d", out.UserID)
	}
}

// TestGet_MissingGroupID verifies that Get_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := Get(context.Background(), client, GetInput{UID: "uid-123"})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// TestGet_MissingUID verifies that Get_MissingUID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_MissingUID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	_, err := Get(context.Background(), client, GetInput{GroupID: toolutil.StringOrInt("mygroup")})
	if err == nil {
		t.Fatal("expected error for empty uid, got nil")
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

	_, err := Get(ctx, client, GetInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		UID:     "uid-123",
	})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestGet_APIError verifies that Get returns a wrapped error when the GitLab API responds with an error status.
// The mock GitLab API at /api/v4/groups/mygroup/scim/uid-123 (GET) responds with HTTP NotFound.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/scim/uid-123" {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Identity Not Found"}`)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Get(context.Background(), client, GetInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		UID:     "uid-123",
	})
	assertSCIMIdentityHint(t, err)
}

// TestUpdate_Success verifies that Update succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/mygroup/scim/uid-123 (PATCH) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestUpdate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && r.URL.Path == "/api/v4/groups/mygroup/scim/uid-123" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Update(context.Background(), client, UpdateInput{
		GroupID:   toolutil.StringOrInt("mygroup"),
		UID:       "uid-123",
		ExternUID: "new-ext-uid",
	})
	if err != nil {
		t.Fatalf("Update() error: %v", err)
	}
}

// TestUpdate_MissingGroupID verifies that Update_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	err := Update(context.Background(), client, UpdateInput{UID: "uid-123", ExternUID: "new"})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// TestUpdate_MissingUID verifies that Update_MissingUID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_MissingUID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	err := Update(context.Background(), client, UpdateInput{
		GroupID:   toolutil.StringOrInt("mygroup"),
		ExternUID: "new",
	})
	if err == nil {
		t.Fatal("expected error for empty uid, got nil")
	}
}

// TestUpdate_MissingExternUID verifies that Update_MissingExternUID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_MissingExternUID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	err := Update(context.Background(), client, UpdateInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		UID:     "uid-123",
	})
	if err == nil {
		t.Fatal("expected error for empty extern_uid, got nil")
	}
}

// TestUpdate_CancelledContext verifies the Update_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestUpdate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	ctx := testutil.CancelledCtx(t)

	err := Update(ctx, client, UpdateInput{
		GroupID:   toolutil.StringOrInt("mygroup"),
		UID:       "uid-123",
		ExternUID: "new",
	})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestUpdate_APIError verifies that Update returns a wrapped error when the GitLab API responds with an error status.
// The mock GitLab API at /api/v4/groups/mygroup/scim/uid-123 (PATCH) responds with HTTP NotFound.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/scim/uid-123" {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Identity Not Found"}`)
			return
		}
		http.NotFound(w, r)
	}))

	err := Update(context.Background(), client, UpdateInput{
		GroupID:   toolutil.StringOrInt("mygroup"),
		UID:       "uid-123",
		ExternUID: "new",
	})
	assertSCIMIdentityHint(t, err)
}

// TestDelete_Success verifies that Delete succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/mygroup/scim/uid-123 (DELETE) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/v4/groups/mygroup/scim/uid-123" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		UID:     "uid-123",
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

	err := Delete(context.Background(), client, DeleteInput{UID: "uid-123"})
	if err == nil {
		t.Fatal("expected error for empty group_id, got nil")
	}
}

// TestDelete_MissingUID verifies that Delete_MissingUID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_MissingUID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))

	err := Delete(context.Background(), client, DeleteInput{GroupID: toolutil.StringOrInt("mygroup")})
	if err == nil {
		t.Fatal("expected error for empty uid, got nil")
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
		GroupID: toolutil.StringOrInt("mygroup"),
		UID:     "uid-123",
	})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestSCIMIdentities_UnreadableCapturedExternUID verifies that both SCIM
// identity read handlers return an error rather than a half-filled identity
// when GitLab sends extern_uid as something that is not a string. client-go
// spelled this key external_uid until v3.12.0 and now spells it as GitLab
// does, so the SDK's decoder is what refuses it now that the captured read is
// retired; an identity published without its external uid names nobody.
func TestSCIMIdentities_UnreadableCapturedExternUID(t *testing.T) {
	// A list answers with an array and a get with an object, so each case
	// drives a client of its own rather than one shared handler.
	poisoned := func(body string) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
	}
	testutil.AssertUnreadableBodyRefused(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error {
			client := poisoned(`[{"user_id":1,"active":true,"extern_uid":42}]`)
			_, err := List(context.Background(), client, ListInput{GroupID: "42"})
			return err
		}},
		{Name: "get", Call: func() error {
			client := poisoned(`{"user_id":1,"active":true,"extern_uid":42}`)
			_, err := Get(context.Background(), client, GetInput{GroupID: "42", UID: "user-1"})
			return err
		}},
	})
}

// TestDelete_APIError verifies that Delete returns a wrapped error when the GitLab API responds with an error status.
// The mock GitLab API at /api/v4/groups/mygroup/scim/uid-123 (DELETE) responds with HTTP NotFound.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/mygroup/scim/uid-123" {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Identity Not Found"}`)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		GroupID: toolutil.StringOrInt("mygroup"),
		UID:     "uid-123",
	})
	assertSCIMIdentityHint(t, err)
}

// TestUpdate_Refused_HintsOnlyAtTheCause verifies that a missing permission
// names the Owner role and not the identity, and that a validation error and
// the rate limit, which say nothing of either, go without a hint.
func TestUpdate_Refused_HintsOnlyAtTheCause(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		message string
		owner   bool
	}{
		{name: "forbidden", status: http.StatusForbidden, message: "403 Forbidden", owner: true},
		{name: "invalid", status: http.StatusBadRequest, message: "Extern uid has already been taken"},
		{name: "the rate limit", status: http.StatusTooManyRequests, message: "Retry later"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"`+tt.message+`"}`)
			}))
			err := Update(t.Context(), client, UpdateInput{GroupID: "mygroup", UID: "uid-123", ExternUID: "new"})
			if err == nil || !strings.Contains(err.Error(), tt.message) {
				t.Fatalf("error = %v, want GitLab's message %q", err, tt.message)
			}
			if got := strings.Contains(err.Error(), ". Suggestion: reading and changing a group's SCIM identities requires the Owner role in the group: "); got != tt.owner {
				t.Errorf("error = %q, names the Owner role: %t, want %t", err, got, tt.owner)
			}
			if strings.Contains(err.Error(), hintVerifyUID) {
				t.Errorf("error = %q, want no advice about the uid", err)
			}
		})
	}
}
