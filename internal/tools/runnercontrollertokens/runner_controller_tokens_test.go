// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// runner_controller_tokens_test.go contains unit tests for the runner controller token MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package runnercontrollertokens

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// sampleTokenJSON is the one runner controller token the handler tests answer
// with. No two of its values agree, timestamps included: while last_used_at
// and updated_at carried the same instant, the converter could read either
// from the other's key and every assertion about both still passed.
const (
	sampleTokenJSON = `{"id":10,"runner_controller_id":1,"description":"my-token","token":"glrt-abc123","last_used_at":"2026-01-15T10:00:00Z","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-02-20T18:30:00Z"}`
	errUnexpected   = "unexpected error: %v"
	errExpValid     = "expected validation error, got nil"
	errExpAPIErr    = "expected API error, got nil"
	errExpCtxCancel = "expected context error, got nil"
)

func nopHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})
}

// TestList_Success verifies that List returns tokens with pagination.
func TestList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK,
			`[`+sampleTokenJSON+`]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := List(context.Background(), client, ListInput{ControllerID: 1})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
	if len(out.Tokens) != 1 {
		t.Fatalf("expected 1 token, got %d", len(out.Tokens))
	}
	if out.Tokens[0].ID != 10 || out.Tokens[0].Token != "glrt-abc123" {
		t.Errorf("token mismatch: %+v", out.Tokens[0])
	}
}

// TestList_WithPagination verifies List passes pagination parameters.
func TestList_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "2" {
			t.Errorf("expected page=2, got %s", r.URL.Query().Get("page"))
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{Page: "2", PerPage: "10", Total: "0", TotalPages: "0"})
	}))

	_, err := List(context.Background(), client, ListInput{
		ControllerID: 1,
		Page:         2, PerPage: 10,
	})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
}

// TestList_Pagination_ReadFromGitLabsHeaders pins every field of the block a
// caller pages with, from headers whose values all differ. Nothing asserted it
// before: List could have returned an empty pagination block and the suite
// stayed green, leaving a model holding one page with no way to learn there
// are more, which is the whole reason the field is published.
func TestList_Pagination_ReadFromGitLabsHeaders(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+sampleTokenJSON+`]`,
			testutil.PaginationHeaders{Page: "2", PerPage: "20", Total: "41", TotalPages: "3", NextPage: "3", PrevPage: "1"})
	}))

	out, err := List(context.Background(), client, ListInput{ControllerID: 1})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
	want := toolutil.PaginationOutput{
		Page: 2, PerPage: 20, TotalItems: 41, TotalPages: 3,
		NextPage: 3, PrevPage: 1, HasMore: true,
	}
	if out.Pagination != want {
		t.Errorf("pagination = %+v, want %+v", out.Pagination, want)
	}
}

// TestList_Empty verifies that List handles empty results.
func TestList_Empty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
	}))

	out, err := List(context.Background(), client, ListInput{ControllerID: 1})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
	if len(out.Tokens) != 0 {
		t.Errorf("expected 0 tokens, got %d", len(out.Tokens))
	}
}

// TestList_MissingControllerID verifies that List rejects missing controller_id.
func TestList_MissingControllerID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "controller_id") {
		t.Errorf("error should mention controller_id: %v", err)
	}
}

// TestList_APIError verifies that List propagates API errors.
func TestList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := List(context.Background(), client, ListInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
}

// TestList_NotFound verifies non-forbidden list errors use the controller lookup hint.
func TestList_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
	}))
	_, err := List(context.Background(), client, ListInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
	if !strings.Contains(err.Error(), "runner.controller_list") {
		t.Fatalf("error = %v, want controller list hint", err)
	}
}

// TestList_ContextCancelled verifies that List respects context cancellation.
func TestList_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())
	ctx := testutil.CancelledCtx(t)

	_, err := List(ctx, client, ListInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpCtxCancel)
	}
}

// TestGet_Success verifies that Get returns token details.
//
// Every published field is compared at once, against a fixture in which no two
// values agree, so a converter reading a neighbour's key is a failure rather
// than a coincidence. The three timestamps are the reason: they are the only
// fields the converter formats, and until this compared them nothing in the
// package asserted that any of the three arrived at all.
func TestGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, sampleTokenJSON)
	}))

	out, err := Get(context.Background(), client, GetInput{ControllerID: 1, TokenID: 10})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
	want := Output{
		ID: 10, RunnerControllerID: 1, Description: "my-token", Token: "glrt-abc123",
		LastUsedAt: "2026-01-15T10:00:00Z",
		CreatedAt:  "2026-01-01T00:00:00Z",
		UpdatedAt:  "2026-02-20T18:30:00Z",
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("token = %+v, want %+v", out, want)
	}
}

// TestGet_TimestampsGitLabDidNotSend_StayEmpty drives a token whose three
// timestamps GitLab left null, which is what a freshly minted token answers
// for last_used_at. Every timestamp in the converter is behind a nil check,
// and no test had ever taken the other side of one: an inverted check would
// have dereferenced the nil pointer in production and nothing would have said
// so here.
func TestGet_TimestampsGitLabDidNotSend_StayEmpty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK,
			`{"id":11,"runner_controller_id":2,"description":"fresh","token":"glrt-zzz","last_used_at":null,"created_at":null,"updated_at":null}`)
	}))

	out, err := Get(context.Background(), client, GetInput{ControllerID: 2, TokenID: 11})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
	want := Output{ID: 11, RunnerControllerID: 2, Description: "fresh", Token: "glrt-zzz"}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("token = %+v, want %+v", out, want)
	}
}

// TestGet_MissingControllerID verifies that Get rejects missing controller_id.
func TestGet_MissingControllerID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	_, err := Get(context.Background(), client, GetInput{TokenID: 10})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "controller_id") {
		t.Errorf("error should mention controller_id: %v", err)
	}
}

// TestGet_MissingTokenID verifies that Get rejects missing token_id.
func TestGet_MissingTokenID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	_, err := Get(context.Background(), client, GetInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "token_id") {
		t.Errorf("error should mention token_id: %v", err)
	}
}

// TestGet_APIError verifies that Get propagates API errors.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := Get(context.Background(), client, GetInput{ControllerID: 1, TokenID: 999})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
}

// TestGet_ContextCancelled verifies that Get respects context cancellation.
func TestGet_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())
	ctx := testutil.CancelledCtx(t)

	_, err := Get(ctx, client, GetInput{ControllerID: 1, TokenID: 10})
	if err == nil {
		t.Fatal(errExpCtxCancel)
	}
}

// TestCreate_Success verifies that Create returns the new token.
func TestCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		testutil.RespondJSON(w, http.StatusCreated, sampleTokenJSON)
	}))

	out, err := Create(context.Background(), client, CreateInput{ControllerID: 1, Description: "my-token"})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
	if out.ID != 10 || out.Description != "my-token" {
		t.Errorf("output mismatch: %+v", out)
	}
}

// TestCreate_DefaultDescription verifies Create with empty description.
func TestCreate_DefaultDescription(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, sampleTokenJSON)
	}))

	out, err := Create(context.Background(), client, CreateInput{ControllerID: 1})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
	if out.ID != 10 {
		t.Errorf("expected ID 10, got %d", out.ID)
	}
}

// TestCreate_DescriptionReachesGitLabOnlyWhenGiven reads the request body the
// handler actually sent, in both states of the guard around the optional
// description. Nothing looked at that body before, so the guard could have
// been inverted, the caller's description dropped and an empty one sent in
// its place, with every existing Create test still passing, because the mock
// answers the same fixture whatever it is asked.
func TestCreate_DescriptionReachesGitLabOnlyWhenGiven(t *testing.T) {
	tests := []struct {
		name  string
		input CreateInput
		want  map[string]any
	}{
		{"description given", CreateInput{ControllerID: 1, Description: "my-token"}, map[string]any{"description": "my-token"}},
		{"description omitted", CreateInput{ControllerID: 1}, map[string]any{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, readErr := io.ReadAll(r.Body)
				if readErr != nil {
					t.Errorf("read request body: %v", readErr)
					testutil.RespondJSON(w, http.StatusCreated, sampleTokenJSON)
					return
				}
				if decodeErr := json.Unmarshal(raw, &body); decodeErr != nil {
					t.Errorf("decode request body %q: %v", raw, decodeErr)
				}
				testutil.RespondJSON(w, http.StatusCreated, sampleTokenJSON)
			}))

			if _, err := Create(context.Background(), client, tt.input); err != nil {
				t.Fatalf(errUnexpected, err)
			}
			if !reflect.DeepEqual(body, tt.want) {
				t.Errorf("request body = %v, want %v", body, tt.want)
			}
		})
	}
}

// TestCreate_MissingControllerID verifies Create rejects missing controller_id.
func TestCreate_MissingControllerID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	_, err := Create(context.Background(), client, CreateInput{})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "controller_id") {
		t.Errorf("error should mention controller_id: %v", err)
	}
}

// TestCreate_APIError verifies that Create propagates API errors.
func TestCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := Create(context.Background(), client, CreateInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
}

// TestCreate_NotFound verifies non-forbidden create errors use the controller lookup hint.
func TestCreate_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
	if !strings.Contains(err.Error(), "runner.controller_list") {
		t.Fatalf("error = %v, want controller list hint", err)
	}
}

// TestCreate_ContextCancelled verifies that Create respects context cancellation.
func TestCreate_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())
	ctx := testutil.CancelledCtx(t)

	_, err := Create(ctx, client, CreateInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpCtxCancel)
	}
}

// TestRotate_Success verifies that Rotate returns the rotated token.
func TestRotate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, sampleTokenJSON)
	}))

	out, err := Rotate(context.Background(), client, RotateInput{ControllerID: 1, TokenID: 10})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
	if out.ID != 10 {
		t.Errorf("expected ID 10, got %d", out.ID)
	}
}

// TestRotate_MissingControllerID verifies Rotate rejects missing controller_id.
func TestRotate_MissingControllerID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	_, err := Rotate(context.Background(), client, RotateInput{TokenID: 10})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "controller_id") {
		t.Errorf("error should mention controller_id: %v", err)
	}
}

// TestRotate_MissingTokenID verifies Rotate rejects missing token_id.
func TestRotate_MissingTokenID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	_, err := Rotate(context.Background(), client, RotateInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "token_id") {
		t.Errorf("error should mention token_id: %v", err)
	}
}

// TestRotate_APIError verifies that Rotate propagates API errors.
func TestRotate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := Rotate(context.Background(), client, RotateInput{ControllerID: 1, TokenID: 10})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
}

// TestRotate_Refusals_CarryTheHintOfTheirStatus holds each refusal of a
// rotation to what GitLab answers it for: 404 for a token already revoked,
// since the route looks among the active ones, 403 for a caller who is no
// administrator, and 401 for the caller's own token, which says nothing of the
// one to rotate.
func TestRotate_Refusals_CarryTheHintOfTheirStatus(t *testing.T) {
	const revoked = "may already be revoked"
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{name: "revoked or unknown token", status: http.StatusNotFound, body: `{"message":"404 Runner Controller Token Not Found"}`, want: revoked},
		{name: "not an administrator", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, want: "requires admin privileges"},
		{name: "the calling token refused", status: http.StatusUnauthorized, body: `{"message":"401 Unauthorized"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := Rotate(t.Context(), client, RotateInput{ControllerID: 1, TokenID: 10})
			if err == nil {
				t.Fatal(errExpAPIErr)
			}
			_, suggestion, hinted := strings.Cut(err.Error(), "Suggestion: ")
			if hinted != (tt.want != "") || !strings.Contains(suggestion, tt.want) {
				t.Errorf("error = %v, want a suggestion naming %q, or none for an empty one", err, tt.want)
			}
		})
	}
}

// TestOneTokenActions_NotFound_SayToCheckBothIDs holds the suggestion for a 404
// to the two things it can mean on a route that names a token: GitLab answers
// the same bare 404 for a controller that does not exist and for a token the
// controller does not have active.
func TestOneTokenActions_NotFound_SayToCheckBothIDs(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	actions := map[string]func() error{
		"get": func() error {
			_, err := Get(t.Context(), client, GetInput{ControllerID: 1, TokenID: 10})
			return err
		},
		"rotate": func() error {
			_, err := Rotate(t.Context(), client, RotateInput{ControllerID: 1, TokenID: 10})
			return err
		},
		"revoke": func() error {
			return Revoke(t.Context(), client, RevokeInput{ControllerID: 1, TokenID: 10})
		},
	}
	for name, call := range actions {
		t.Run(name, func(t *testing.T) {
			err := call()
			if err == nil {
				t.Fatal(errExpAPIErr)
			}
			for _, want := range []string{"controller_id with runner.controller_list", "token_id with runner.controller_token_list"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to say %q", err, want)
				}
			}
		})
	}
}

// TestRotate_ContextCancelled verifies that Rotate respects context cancellation.
func TestRotate_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())
	ctx := testutil.CancelledCtx(t)

	_, err := Rotate(ctx, client, RotateInput{ControllerID: 1, TokenID: 10})
	if err == nil {
		t.Fatal(errExpCtxCancel)
	}
}

// TestRevoke_Success verifies that Revoke succeeds.
func TestRevoke_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	err := Revoke(context.Background(), client, RevokeInput{ControllerID: 1, TokenID: 10})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
}

// TestRevoke_MissingControllerID verifies Revoke rejects missing controller_id.
func TestRevoke_MissingControllerID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	err := Revoke(context.Background(), client, RevokeInput{TokenID: 10})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "controller_id") {
		t.Errorf("error should mention controller_id: %v", err)
	}
}

// TestRevoke_MissingTokenID verifies Revoke rejects missing token_id.
func TestRevoke_MissingTokenID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	err := Revoke(context.Background(), client, RevokeInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "token_id") {
		t.Errorf("error should mention token_id: %v", err)
	}
}

// TestRevoke_APIError verifies that Revoke propagates API errors.
func TestRevoke_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	err := Revoke(context.Background(), client, RevokeInput{ControllerID: 1, TokenID: 10})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
}

// TestRevoke_NotFound verifies non-forbidden revoke errors use the token lookup hint.
func TestRevoke_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
	}))
	err := Revoke(context.Background(), client, RevokeInput{ControllerID: 1, TokenID: 10})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
	if !strings.Contains(err.Error(), "runner.controller_token_list") {
		t.Fatalf("error = %v, want token list hint", err)
	}
}

// TestRevoke_ContextCancelled verifies that Revoke respects context cancellation.
func TestRevoke_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())
	ctx := testutil.CancelledCtx(t)

	err := Revoke(ctx, client, RevokeInput{ControllerID: 1, TokenID: 10})
	if err == nil {
		t.Fatal(errExpCtxCancel)
	}
}

// rctStoreHints is the guidance section a card that showed a token ends with.
const rctStoreHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
	"- Store the token securely. It cannot be retrieved later\n"

// rctListHints is the guidance a list ends with, written out as a model reads
// it rather than built from the constant the formatter uses, so the action ID
// quoted here is an independent claim about what the catalog holds. It is the
// one thing in the document a model acts on, and a misspelled domain answers
// "unknown action": the ID used to name this package instead of the
// gitlab_runner group these actions are registered in.
const rctListHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
	"- Use action 'runner.controller_token_get' to read one of these tokens in full\n"

// TestFormatOutputMarkdown pins the whole card in both states: the minted
// token with its storage advice, and the same type answering a get with
// neither the token nor the timestamps GitLab did not send.
func TestFormatOutputMarkdown(t *testing.T) {
	out := Output{
		ID: 10, RunnerControllerID: 1, Description: "my-token",
		Token: "glrt-abc123", LastUsedAt: "2026-01-15T10:00:00Z",
		CreatedAt: "2026-01-01T00:00:00Z",
	}

	withToken := "## Runner Controller Token #10\n\n" +
		"- **ID**: 10\n" +
		"- **Controller ID**: 1\n" +
		"- **Description**: my-token\n" +
		"- **Token**: `glrt-abc123`\n" +
		"- **Last Used At**: 15 Jan 2026 10:00 UTC\n" +
		"- **Created At**: 1 Jan 2026 00:00 UTC\n" +
		rctStoreHints
	if got := FormatOutputMarkdown(out); got != withToken {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, withToken)
	}

	out.Token = ""
	out.LastUsedAt = ""
	out.CreatedAt = ""
	bare := "## Runner Controller Token #10\n\n" +
		"- **ID**: 10\n" +
		"- **Controller ID**: 1\n" +
		"- **Description**: my-token\n"
	if got := FormatOutputMarkdown(out); got != bare {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, bare)
	}
}

// TestFormatOutputMarkdown_TokenShapes_CodeSpannedAndHintedOnlyWhenPresent
// verifies that the token is written inside a code span, and that the advice
// to store it securely is written only on a card that carries one.
//
// Both halves matter. A token written as bare Markdown is read as Markdown, so
// an underscore pair in it is eaten as emphasis and what the reader copies
// back is not what GitLab minted. And the same Go type answers a get, which
// carries no token: telling that reader to store a value the card does not
// hold sends them hunting for a credential that was never shown.
func TestFormatOutputMarkdown_TokenShapes_CodeSpannedAndHintedOnlyWhenPresent(t *testing.T) {
	t.Run("token is code spanned and hinted", func(t *testing.T) {
		want := "## Runner Controller Token #10\n\n" +
			"- **ID**: 10\n" +
			"- **Controller ID**: 1\n" +
			"- **Token**: `glrt-a_b_c`\n" +
			rctStoreHints
		if got := FormatOutputMarkdown(Output{ID: 10, RunnerControllerID: 1, Token: "glrt-a_b_c"}); got != want {
			t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("no token means no storage hint", func(t *testing.T) {
		want := "## Runner Controller Token #10\n\n" +
			"- **ID**: 10\n" +
			"- **Controller ID**: 1\n" +
			"- **Description**: my-token\n"
		if got := FormatOutputMarkdown(Output{ID: 10, RunnerControllerID: 1, Description: "my-token"}); got != want {
			t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})
}

// TestFormatListMarkdown pins the whole list document. The heading counts the
// total GitLab reported, and falls back to the rows shown when it reported
// none, where it used to print a zero above a table of rows.
func TestFormatListMarkdown(t *testing.T) {
	out := ListOutput{
		Tokens: []Output{
			{ID: 10, RunnerControllerID: 1, Description: "tok-1", CreatedAt: "2026-01-01T00:00:00Z"},
			{ID: 11, RunnerControllerID: 1, Description: "tok-2"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2},
	}

	want := "## Runner Controller Tokens (2)\n\n" +
		"| ID | Controller | Description | Last Used | Created At |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| 10 | 1 | tok-1 |  | 1 Jan 2026 00:00 UTC |\n" +
		"| 11 | 1 | tok-2 |  |  |\n\n" +
		"2 items total\n" +
		rctListHints
	if got := FormatListMarkdown(out); got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}

	wantEmpty := "No runner controller tokens found.\n"
	if got := FormatListMarkdown(ListOutput{}); got != wantEmpty {
		t.Errorf("empty list mismatch:\ngot:\n%s\nwant:\n%s", got, wantEmpty)
	}
}

// TestFormatListMarkdown_Keyset pins the heading of a keyset page, where
// GitLab sends no total at all: the count is what the page shows with "more
// available" beside it, never a zero above two rows.
func TestFormatListMarkdown_Keyset(t *testing.T) {
	out := ListOutput{
		Tokens:     []Output{{ID: 10, RunnerControllerID: 1, Description: "tok-1"}},
		Pagination: toolutil.PaginationOutput{HasMore: true},
	}

	want := "## Runner Controller Tokens (1 shown, more available)\n\n" +
		"| ID | Controller | Description | Last Used | Created At |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| 10 | 1 | tok-1 |  |  |\n" +
		rctListHints
	if got := FormatListMarkdown(out); got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatGetMarkdown verifies FormatGetMarkdown returns a non-nil result.
func TestFormatGetMarkdown(t *testing.T) {
	out := Output{ID: 10, RunnerControllerID: 1, Description: "my-token"}
	result := FormatGetMarkdown(out)
	if result == nil {
		t.Fatal("expected non-nil result")
	}
}
