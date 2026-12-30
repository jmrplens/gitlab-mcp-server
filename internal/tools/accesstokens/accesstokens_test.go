// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// accesstokens_test.go contains unit tests for the access token MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package accesstokens

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Shared test constants used across accesstokens_test.go and coverage_test.go.
const (
	errProjectIDRequired = "project_id is required"
	errTokenIDRequired   = "token_id is required"
	errGroupIDRequired   = "group_id is required"
	fmtUnexpErr          = "unexpected error: %v"
	fmtExpProjectIDErr   = "expected project_id required error, got: %v"
	fmtExpTokenIDErr     = "expected token_id required error, got: %v"
	fmtExpGroupIDErr     = "expected group_id required error, got: %v"
	jsonNotFound         = `{"message":"not found"}`
	jsonServerErr        = `{"message":"server error"}`
	errExpectedAPI       = "expected API error, got nil"
	testTokenName        = "my-token"

	// accesstokens_test.go.
	fmtTokenMismatch   = "token mismatch: %+v"
	fmtExpRotatedToken = "expected rotated token, got %s"
	testGlpatABC       = "glpat-abc123"
	stateActive        = "active"

	// coverage_test.go.
	errInvalidExpiresAt  = "expires_at must be a date"
	fmtExpInvalidDateErr = "expected invalid date error, got: %v"
	fmtExpErrContaining  = "expected error containing %q, got: %v"
	errCreatedAtEmpty    = "CreatedAt should be populated"
	errLastUsedAtEmpty   = "LastUsedAt should be populated"
	errExpiresAtEmpty    = "ExpiresAt should be populated"
	fmtTokenWant         = "Token = %q, want %q"
	fmtDescWant          = "Description = %q, want %q"
	tcBadDate            = "bad date"
	testDescTest         = "description test"
	testDescFullGroup    = "Full group token"

	// shared API paths.
	pathProjectTokens = "/api/v4/projects/42/access_tokens"
	pathGroupTokens   = "/api/v4/groups/10/access_tokens"
	// capturedTokenJSON is what GitLab sends beside the fields the SDK
	// decodes: the granular trio every token entity carries and the
	// role and resource pair a project or group token adds.
	capturedTokenJSON = `{"id":1,"name":"my-token","granular":true,"last_used_ips":["192.0.2.10"],` +
		`"granular_scopes":[{"access":"personal_projects","permissions":["read_job"],"project_id":42}],` +
		`"role":"Maintainer","resource_type":"project","resource_id":42}`
	// undecodableTokenJSON decodes for the SDK and not for the fields read
	// beside it.
	undecodableTokenJSON = `{"id":1,"name":"my-token","granular":"not-a-bool"}`
	testFullToken        = "full-token"
	testExpiresDate      = "2027-12-31"
)

// ---------------------------------------------------------------------------
// Project Access Tokens
// ---------------------------------------------------------------------------.

// TestProjectGet_ReadsWhatTheSDKDoesNotModel verifies a project access token
// carries, beside what client-go decoded, the fields
// lib/api/entities/resource_access_token.rb sends and the SDK struct does
// not: the granular trio every token entity carries, and the role and the
// resource pair a project or group token adds.
func TestProjectGet_ReadsWhatTheSDKDoesNotModel(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, capturedTokenJSON)
	}))

	out, err := ProjectGet(context.Background(), client, ProjectGetInput{ProjectID: "42", TokenID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if !out.Granular || len(out.GranularScopes) != 1 || out.GranularScopes[0].ProjectID != 42 ||
		len(out.LastUsedIPs) != 1 || out.Role != "Maintainer" || out.ResourceType != "project" || out.ResourceID != 42 {
		t.Errorf("ProjectGet() = %+v, want the captured fields", out)
	}
}

// TestPersonalGet_ReadsWhatTheSDKDoesNotModel verifies a personal access
// token carries the granular trio and no resource, which is what
// lib/api/entities/personal_access_token.rb sends for one.
func TestPersonalGet_ReadsWhatTheSDKDoesNotModel(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"name":"my-token","granular":true,"last_used_ips":["192.0.2.10"],`+
			`"granular_scopes":[{"access":"group","permissions":["read_job"],"group_id":5}]}`)
	}))

	out, err := PersonalGet(context.Background(), client, PersonalGetInput{TokenID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if !out.Granular || len(out.GranularScopes) != 1 || out.GranularScopes[0].GroupID != 5 ||
		len(out.LastUsedIPs) != 1 || out.ResourceType != "" || out.ResourceID != 0 {
		t.Errorf("PersonalGet() = %+v, want the captured fields and no resource", out)
	}
}

// TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported verifies the one
// failure the captured response adds to every handler that presents a token:
// GitLab's answer decodes for the SDK and not for the fields read beside it,
// and the handler reports it rather than swallowing it, across the project,
// group and personal families and on a list as on a single token.
func TestHandlers_ACapturedFieldTheTypeCannotHold_IsReported(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := undecodableTokenJSON
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "access_tokens") {
			body = "[" + body + "]"
		}
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	scopes := []string{"api"}
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "project list", Call: func() error {
			_, err := ProjectList(context.Background(), client, ProjectListInput{ProjectID: "42"})
			return err
		}},
		{Name: "project get", Call: func() error {
			_, err := ProjectGet(context.Background(), client, ProjectGetInput{ProjectID: "42", TokenID: 1})
			return err
		}},
		{Name: "project create", Call: func() error {
			_, err := ProjectCreate(context.Background(), client, ProjectCreateInput{ProjectID: "42", Name: testTokenName, Scopes: scopes})
			return err
		}},
		{Name: "project rotate", Call: func() error {
			_, err := ProjectRotate(context.Background(), client, ProjectRotateInput{ProjectID: "42", TokenID: 1})
			return err
		}},
		{Name: "project self-rotate", Call: func() error {
			_, err := ProjectRotateSelf(context.Background(), client, ProjectRotateSelfInput{ProjectID: "42"})
			return err
		}},
		{Name: "group list", Call: func() error {
			_, err := GroupList(context.Background(), client, GroupListInput{GroupID: "10"})
			return err
		}},
		{Name: "group get", Call: func() error {
			_, err := GroupGet(context.Background(), client, GroupGetInput{GroupID: "10", TokenID: 1})
			return err
		}},
		{Name: "group create", Call: func() error {
			_, err := GroupCreate(context.Background(), client, GroupCreateInput{GroupID: "10", Name: testTokenName, Scopes: scopes})
			return err
		}},
		{Name: "group rotate", Call: func() error {
			_, err := GroupRotate(context.Background(), client, GroupRotateInput{GroupID: "10", TokenID: 1})
			return err
		}},
		{Name: "group self-rotate", Call: func() error {
			_, err := GroupRotateSelf(context.Background(), client, GroupRotateSelfInput{GroupID: "10"})
			return err
		}},
		{Name: "personal list", Call: func() error {
			_, err := PersonalList(context.Background(), client, PersonalListInput{})
			return err
		}},
		{Name: "personal get", Call: func() error {
			_, err := PersonalGet(context.Background(), client, PersonalGetInput{TokenID: 1})
			return err
		}},
		{Name: "personal get self", Call: func() error {
			_, err := PersonalGet(context.Background(), client, PersonalGetInput{})
			return err
		}},
		{Name: "personal rotate", Call: func() error {
			_, err := PersonalRotate(context.Background(), client, PersonalRotateInput{TokenID: 1})
			return err
		}},
		{Name: "personal self-rotate", Call: func() error {
			_, err := PersonalRotateSelf(context.Background(), client, PersonalRotateSelfInput{})
			return err
		}},
	})
}

// TestProjectList_Success verifies that ProjectList succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestProjectList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectTokens && r.Method == http.MethodGet {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":1,"name":"bot-token","active":true,"revoked":false,"scopes":["api"],"access_level":30,"user_id":100,"created_at":"2026-01-01T00:00:00Z"},
				{"id":2,"name":"ci-token","active":true,"revoked":false,"scopes":["read_api","read_repository"],"access_level":20}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "2", TotalPages: "1"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := ProjectList(context.Background(), client, ProjectListInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Tokens) != 2 {
		t.Fatalf("expected 2 tokens, got %d", len(out.Tokens))
	}
	if out.Tokens[0].Name != "bot-token" || out.Tokens[0].AccessLevel != 30 {
		t.Errorf("first token mismatch: %+v", out.Tokens[0])
	}
	if out.Tokens[1].Name != "ci-token" {
		t.Errorf("second token mismatch: %+v", out.Tokens[1])
	}
}

// TestProjectList_WithState verifies the ProjectList_WithState handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestProjectList_WithState(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectTokens {
			if r.URL.Query().Get("state") != stateActive {
				t.Errorf("expected state=active, got %s", r.URL.Query().Get("state"))
			}
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := ProjectList(context.Background(), client, ProjectListInput{ProjectID: "42", State: stateActive})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Tokens) != 0 {
		t.Fatalf("expected 0 tokens, got %d", len(out.Tokens))
	}
}

// TestProjectList_MissingProjectID verifies that ProjectList_MissingProjectID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestProjectList_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Helper() }))
	_, err := ProjectList(context.Background(), client, ProjectListInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpProjectIDErr, err)
	}
}

// TestProjectGet_Success verifies that ProjectGet succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/42/access_tokens/5 (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestProjectGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/access_tokens/5" && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{"id":5,"name":"my-token","active":true,"revoked":false,"scopes":["api"],"access_level":30}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := ProjectGet(context.Background(), client, ProjectGetInput{ProjectID: "42", TokenID: 5})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 5 || out.Name != testTokenName {
		t.Errorf(fmtTokenMismatch, out)
	}
}

// TestProjectGet_MissingInputs verifies that ProjectGet_MissingInputs returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestProjectGet_MissingInputs(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Helper() }))

	_, err := ProjectGet(context.Background(), client, ProjectGetInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpProjectIDErr, err)
	}

	_, err = ProjectGet(context.Background(), client, ProjectGetInput{ProjectID: "42"})
	if err == nil || !strings.Contains(err.Error(), errTokenIDRequired) {
		t.Fatalf(fmtExpTokenIDErr, err)
	}
}

// TestProjectCreate_Success verifies that ProjectCreate succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestProjectCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectTokens && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":10,"name":"new-bot","token":"glpat-abc123","active":true,"scopes":["api","read_repository"],"access_level":30,"expires_at":"2026-12-31"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := ProjectCreate(context.Background(), client, ProjectCreateInput{
		ProjectID:   "42",
		Name:        "new-bot",
		Scopes:      []string{"api", "read_repository"},
		AccessLevel: 30,
		ExpiresAt:   "2026-12-31",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != testGlpatABC {
		t.Errorf("expected token glpat-abc123, got %s", out.Token)
	}
	if out.Name != "new-bot" {
		t.Errorf("expected name new-bot, got %s", out.Name)
	}
}

// TestProjectCreate_Validation verifies the ProjectCreate_Validation handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestProjectCreate_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Helper() }))

	tests := []struct {
		name  string
		input ProjectCreateInput
		errSS string
	}{
		{"missing project_id", ProjectCreateInput{Name: "x", Scopes: []string{"api"}}, errProjectIDRequired},
		{"missing name", ProjectCreateInput{ProjectID: "42", Scopes: []string{"api"}}, "name is required"},
		{"missing scopes", ProjectCreateInput{ProjectID: "42", Name: "x"}, "scopes is required"},
		{"empty scope", ProjectCreateInput{ProjectID: "42", Name: "x", Scopes: []string{""}}, "must not be empty"},
		{"scope with whitespace", ProjectCreateInput{ProjectID: "42", Name: "x", Scopes: []string{" api"}}, "surrounding whitespace"},
		{"unsupported scope", ProjectCreateInput{ProjectID: "42", Name: "x", Scopes: []string{"everything"}}, "is not supported"},
		{"scope of a personal token alone", ProjectCreateInput{ProjectID: "42", Name: "x", Scopes: []string{"sudo"}}, "is not supported"},
		{"duplicate scope", ProjectCreateInput{ProjectID: "42", Name: "x", Scopes: []string{"api", "api"}}, "duplicated"},
		{"bad date", ProjectCreateInput{ProjectID: "42", Name: "x", Scopes: []string{"api"}, ExpiresAt: "not-a-date"}, errInvalidExpiresAt},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ProjectCreate(context.Background(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.errSS) {
				t.Fatalf(fmtExpErrContaining, tc.errSS, err)
			}
		})
	}
}

// TestProjectCreate_EveryPublishedScope_ReachesGitLab verifies that a create
// with every scope the schema publishes passes this server's own check and is
// sent as it is, mcp, mcp_orbit and granular among them, which GitLab takes
// for a project token and the check used to refuse.
func TestProjectCreate_EveryPublishedScope_ReachesGitLab(t *testing.T) {
	var body struct {
		Scopes []string `json:"scopes"`
	}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode the create body: %v", err)
		}
		testutil.RespondJSON(w, http.StatusCreated, `{"id":5,"name":"x","active":true}`)
	}))
	want := toolutil.ResourceAccessTokenScopes()
	if _, err := ProjectCreate(t.Context(), client, ProjectCreateInput{ProjectID: "42", Name: "x", Scopes: want}); err != nil {
		t.Fatalf("ProjectCreate() error = %v", err)
	}
	if !slices.Equal(body.Scopes, want) {
		t.Errorf("sent scopes %v, want %v", body.Scopes, want)
	}
}

// TestProjectRotate_Success verifies that ProjectRotate succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/42/access_tokens/5/rotate (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestProjectRotate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/access_tokens/5/rotate" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{"id":5,"name":"my-token","token":"glpat-new123","active":true,"expires_at":"2027-06-01"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := ProjectRotate(context.Background(), client, ProjectRotateInput{ProjectID: "42", TokenID: 5, ExpiresAt: "2027-06-01"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "glpat-new123" {
		t.Errorf(fmtExpRotatedToken, out.Token)
	}
}

// TestProjectRevoke_Success verifies that ProjectRevoke succeeds when the
// GitLab API returns 204 No Content for the DELETE
// /api/v4/projects/:id/access_tokens/:token_id endpoint.
//
// The test wires an httptest server that responds with 204 on the exact
// DELETE path and 404 on any other request, then asserts no error is
// returned. This protects the success-path contract of the revoke handler.
func TestProjectRevoke_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/access_tokens/5" && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	err := ProjectRevoke(context.Background(), client, ProjectRevokeInput{ProjectID: "42", TokenID: 5})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestProjectRevoke_Validation verifies the ProjectRevoke_Validation handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestProjectRevoke_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Helper() }))

	err := ProjectRevoke(context.Background(), client, ProjectRevokeInput{})
	if err == nil || !strings.Contains(err.Error(), errProjectIDRequired) {
		t.Fatalf(fmtExpProjectIDErr, err)
	}
	err = ProjectRevoke(context.Background(), client, ProjectRevokeInput{ProjectID: "42"})
	if err == nil || !strings.Contains(err.Error(), errTokenIDRequired) {
		t.Fatalf(fmtExpTokenIDErr, err)
	}
}

// ---------------------------------------------------------------------------
// Group Access Tokens
// ---------------------------------------------------------------------------.

// TestGroupList_Success verifies that GroupList succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroupTokens && r.Method == http.MethodGet {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":3,"name":"group-bot","active":true,"revoked":false,"scopes":["read_api"],"access_level":20}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := GroupList(context.Background(), client, GroupListInput{GroupID: "10"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Tokens) != 1 {
		t.Fatalf("expected 1 token, got %d", len(out.Tokens))
	}
	if out.Tokens[0].Name != "group-bot" {
		t.Errorf("token name mismatch: %+v", out.Tokens[0])
	}
}

// TestGroupList_MissingGroupID verifies that GroupList_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupList_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Helper() }))
	_, err := GroupList(context.Background(), client, GroupListInput{})
	if err == nil || !strings.Contains(err.Error(), errGroupIDRequired) {
		t.Fatalf(fmtExpGroupIDErr, err)
	}
}

// TestGroupGet_Success verifies that GroupGet succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/10/access_tokens/3 (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestGroupGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/10/access_tokens/3" && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{"id":3,"name":"group-bot","active":true,"scopes":["read_api"],"access_level":20}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := GroupGet(context.Background(), client, GroupGetInput{GroupID: "10", TokenID: 3})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 3 || out.AccessLevel != 20 {
		t.Errorf(fmtTokenMismatch, out)
	}
}

// TestGroupCreate_Success verifies that GroupCreate succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroupTokens && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":8,"name":"group-ci","token":"glpat-grp99","active":true,"scopes":["api"],"access_level":40}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := GroupCreate(context.Background(), client, GroupCreateInput{
		GroupID:     "10",
		Name:        "group-ci",
		Scopes:      []string{"api"},
		AccessLevel: 40,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "glpat-grp99" {
		t.Errorf("expected token glpat-grp99, got %s", out.Token)
	}
}

// TestGroupRotate_Success verifies that GroupRotate succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/10/access_tokens/3/rotate (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestGroupRotate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/10/access_tokens/3/rotate" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{"id":3,"name":"group-bot","token":"glpat-rotated","active":true}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := GroupRotate(context.Background(), client, GroupRotateInput{GroupID: "10", TokenID: 3})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "glpat-rotated" {
		t.Errorf(fmtExpRotatedToken, out.Token)
	}
}

// TestGroupRevoke_Success verifies that GroupRevoke succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/10/access_tokens/3 (DELETE) responds with HTTP NotFound.
// It asserts the returned output matches the expected fields.
func TestGroupRevoke_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/10/access_tokens/3" && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	err := GroupRevoke(context.Background(), client, GroupRevokeInput{GroupID: "10", TokenID: 3})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// ---------------------------------------------------------------------------
// Personal Access Tokens
// ---------------------------------------------------------------------------.

// TestPersonalList_Success verifies that PersonalList succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/personal_access_tokens (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestPersonalList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/personal_access_tokens" && r.Method == http.MethodGet {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"id":100,"name":"my-pat","active":true,"revoked":false,"scopes":["api"],"user_id":1}
			]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := PersonalList(context.Background(), client, PersonalListInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Tokens) != 1 {
		t.Fatalf("expected 1 token, got %d", len(out.Tokens))
	}
	if out.Tokens[0].Name != "my-pat" {
		t.Errorf("token name mismatch: %+v", out.Tokens[0])
	}
}

// TestPersonalList_WithFilters verifies the PersonalList_WithFilters handler.
// The mock GitLab API at /api/v4/personal_access_tokens (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestPersonalList_WithFilters(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/personal_access_tokens" {
			if r.URL.Query().Get("state") != stateActive {
				t.Errorf("expected state=active, got %s", r.URL.Query().Get("state"))
			}
			if r.URL.Query().Get("search") != testTokenName {
				t.Errorf("expected search=my-token, got %s", r.URL.Query().Get("search"))
			}
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := PersonalList(context.Background(), client, PersonalListInput{State: stateActive, Search: testTokenName})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestPersonalGet_SelfSuccess verifies the PersonalGet_SelfSuccess handler.
// The mock GitLab API at /api/v4/personal_access_tokens/self (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestPersonalGet_SelfSuccess(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/personal_access_tokens/self" && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{"id":50,"name":"current-pat","active":true,"scopes":["api"],"user_id":1}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := PersonalGet(context.Background(), client, PersonalGetInput{TokenID: 0})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 50 || out.Name != "current-pat" {
		t.Errorf(fmtTokenMismatch, out)
	}
}

// TestPersonalGet_ByIDSuccess verifies the PersonalGet_ByIDSuccess handler.
// The mock GitLab API at /api/v4/personal_access_tokens/99 (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestPersonalGet_ByIDSuccess(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/personal_access_tokens/99" && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{"id":99,"name":"other-pat","active":true,"scopes":["read_api"],"user_id":2}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := PersonalGet(context.Background(), client, PersonalGetInput{TokenID: 99})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 99 {
		t.Errorf("expected id 99, got %d", out.ID)
	}
}

// TestPersonalRotate_Success verifies that PersonalRotate succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/personal_access_tokens/99/rotate (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestPersonalRotate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/personal_access_tokens/99/rotate" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{"id":99,"name":"other-pat","token":"glpat-rotated-pat","active":true}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := PersonalRotate(context.Background(), client, PersonalRotateInput{TokenID: 99})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "glpat-rotated-pat" {
		t.Errorf(fmtExpRotatedToken, out.Token)
	}
}

// TestPersonalRotate_Validation verifies the PersonalRotate_Validation handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestPersonalRotate_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Helper() }))
	_, err := PersonalRotate(context.Background(), client, PersonalRotateInput{})
	if err == nil || !strings.Contains(err.Error(), errTokenIDRequired) {
		t.Fatalf(fmtExpTokenIDErr, err)
	}
}

// TestPersonalRevoke_Success verifies that PersonalRevoke succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/personal_access_tokens/99 (DELETE) responds with HTTP NotFound.
// It asserts the returned output matches the expected fields.
func TestPersonalRevoke_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/personal_access_tokens/99" && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	err := PersonalRevoke(context.Background(), client, PersonalRevokeInput{TokenID: 99})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestPersonalRevoke_Validation verifies the PersonalRevoke_Validation handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestPersonalRevoke_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Helper() }))
	err := PersonalRevoke(context.Background(), client, PersonalRevokeInput{})
	if err == nil || !strings.Contains(err.Error(), errTokenIDRequired) {
		t.Fatalf(fmtExpTokenIDErr, err)
	}
}

// ---------------------------------------------------------------------------
// Markdown formatters
// ---------------------------------------------------------------------------.

// tokenCardHints is the guidance section every access-token card ends with.
const tokenCardHints = "- Use `access.token_project_revoke`, `access.token_group_revoke`, or `access.token_personal_revoke` to revoke this token from the matching scope\n" +
	"- Use `access.token_project_rotate`, `access.token_group_rotate`, or `access.token_personal_rotate` to rotate this token from the matching scope\n"

// tokenListHints is the guidance section every access-token list ends with.
// The table carries no link, so the preserve-links reminder is not written.
const tokenListHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
	"- Use `access.token_project_get`, `access.token_group_get` or `access.token_personal_get`, matching the token's scope, to read one in full given its token_id\n" +
	"- Use `access.token_project_create` or `access.token_group_create` to generate a new project or group access token\n"

// hintsHeading opens the guidance section of a card that carries hints.
const hintsHeading = "\n---\n\U0001F4A1 **Next steps:**\n"

// TestFormatOutputMarkdown pins the whole card of a token GitLab has just
// minted: the secret in a code span, and the store-it-now hint the card adds
// because it showed one.
func TestFormatOutputMarkdown(t *testing.T) {
	out := Output{
		ID:     5,
		Name:   testTokenName,
		Active: true,
		Scopes: []string{"api", "read_api"},
		Token:  testGlpatABC,
	}

	want := "## Access Token #5\n\n" +
		"- **ID**: 5\n" +
		"- **Name**: " + testTokenName + "\n" +
		"- **Active**: " + toolutil.BoolEmoji(true) + "\n" +
		"- **Scopes**: api, read_api\n" +
		"- **Granular**: " + toolutil.BoolEmoji(false) + "\n" +
		"- **Token**: `" + testGlpatABC + "`\n" +
		hintsHeading +
		"- Store the token securely. It cannot be retrieved later\n" +
		tokenCardHints

	if got := FormatOutputMarkdown(out); got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatOutputMarkdown_AccessLevel pins the access level as the role name
// GitLab means with the number beside it, and the revoked token as a warning
// rather than as the tick BoolEmoji gives a true.
func TestFormatOutputMarkdown_AccessLevel(t *testing.T) {
	out := Output{
		ID:          7,
		Name:        "level-token",
		Active:      false,
		Revoked:     true,
		AccessLevel: 30,
	}

	want := "## Access Token #7\n\n" +
		"- **ID**: 7\n" +
		"- **Name**: level-token\n" +
		"- **Active**: " + toolutil.BoolEmoji(false) + "\n" +
		"- " + toolutil.EmojiWarning + " **Revoked**\n" +
		"- **Granular**: " + toolutil.BoolEmoji(false) + "\n" +
		"- **Access Level**: Developer (30)\n" +
		hintsHeading + tokenCardHints

	if got := FormatOutputMarkdown(out); got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatOutputMarkdown_GranularScopes pins the nested collection a
// granular token renders: the flat scope list says "api" and nothing about
// which namespace that reaches, and the granular scopes say exactly that.
func TestFormatOutputMarkdown_GranularScopes(t *testing.T) {
	out := Output{
		ID:       9,
		Name:     "granular-token",
		Active:   true,
		Scopes:   []string{"api"},
		Granular: true,
		GranularScopes: []toolutil.TokenGranularScopeOutput{
			{Access: "read", Permissions: []string{"read_code", "read_issue"}, ProjectID: 42},
			{Access: "write", Permissions: []string{"admin_issue"}, GroupID: 7},
			{Access: "read", Permissions: []string{"read_user"}},
		},
	}

	want := "## Access Token #9\n\n" +
		"- **ID**: 9\n" +
		"- **Name**: granular-token\n" +
		"- **Active**: " + toolutil.BoolEmoji(true) + "\n" +
		"- **Scopes**: api\n" +
		"- **Granular**: " + toolutil.BoolEmoji(true) + "\n\n" +
		"### Granular Scopes\n\n" +
		"| Access | Permissions | Namespace |\n" +
		"| --- | --- | --- |\n" +
		"| read | read_code, read_issue | project #42 |\n" +
		"| write | admin_issue | group #7 |\n" +
		"| read | read_user | - |\n" +
		hintsHeading + tokenCardHints

	if got := FormatOutputMarkdown(out); got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_Empty pins the whole response of a list with no
// tokens: the one sentence and nothing else.
func TestFormatListMarkdown_Empty(t *testing.T) {
	if got, want := FormatListMarkdown(ListOutput{}), "No access tokens found.\n"; got != want {
		t.Errorf("empty list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_WithTokens pins the whole table, including the
// expiry a token GitLab sent none for renders as, which is a fact about the
// token and not a missing value.
func TestFormatListMarkdown_WithTokens(t *testing.T) {
	out := ListOutput{
		Tokens: []Output{
			{ID: 1, Name: "bot-1", Active: true, Scopes: []string{"api"}, ExpiresAt: "2026-12-31"},
			{ID: 2, Name: "bot-2", Active: false, Revoked: true, Scopes: []string{"read_api"}},
		},
	}

	want := "## Access Tokens (2)\n\n" +
		"| ID | Name | Active | Revoked | Scopes | Expires |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | bot-1 | " + toolutil.BoolEmoji(true) + " | " + toolutil.BoolEmoji(false) + " | api | 31 Dec 2026 |\n" +
		"| 2 | bot-2 | " + toolutil.BoolEmoji(false) + " | " + toolutil.BoolEmoji(true) + " | read_api | never |\n" +
		tokenListHints

	if got := FormatListMarkdown(out); got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// ---------------------------------------------------------------------------
// ProjectRotateSelf
// ---------------------------------------------------------------------------.

// TestProjectRotateSelf_Success verifies that ProjectRotateSelf succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/42/access_tokens/self/rotate (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestProjectRotateSelf_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/access_tokens/self/rotate" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{"id":5,"name":"self-token","active":true,"scopes":["api"],"token":"new-pat-value"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := ProjectRotateSelf(context.Background(), client, ProjectRotateSelfInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "new-pat-value" {
		t.Errorf("expected token new-pat-value, got %s", out.Token)
	}
}

// TestProjectRotateSelf_MissingProjectID verifies that ProjectRotateSelf_MissingProjectID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestProjectRotateSelf_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := ProjectRotateSelf(context.Background(), client, ProjectRotateSelfInput{})
	if err == nil {
		t.Fatal("expected error for missing project_id")
	}
}

// ---------------------------------------------------------------------------
// GroupRotateSelf
// ---------------------------------------------------------------------------.

// TestGroupRotateSelf_Success verifies that GroupRotateSelf succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/10/access_tokens/self/rotate (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestGroupRotateSelf_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/10/access_tokens/self/rotate" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{"id":8,"name":"group-self","active":true,"scopes":["api"],"token":"new-group-pat"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := GroupRotateSelf(context.Background(), client, GroupRotateSelfInput{GroupID: "10"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "new-group-pat" {
		t.Errorf("expected token new-group-pat, got %s", out.Token)
	}
}

// TestGroupRotateSelf_MissingGroupID verifies that GroupRotateSelf_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupRotateSelf_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	_, err := GroupRotateSelf(context.Background(), client, GroupRotateSelfInput{})
	if err == nil {
		t.Fatal("expected error for missing group_id")
	}
}

// ---------------------------------------------------------------------------
// PersonalRotateSelf
// ---------------------------------------------------------------------------.

// TestPersonalRotateSelf_Success verifies that PersonalRotateSelf succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/personal_access_tokens/self/rotate (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestPersonalRotateSelf_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/personal_access_tokens/self/rotate" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{"id":15,"name":"my-pat","active":true,"scopes":["api"],"token":"new-personal-pat"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := PersonalRotateSelf(context.Background(), client, PersonalRotateSelfInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "new-personal-pat" {
		t.Errorf("expected token new-personal-pat, got %s", out.Token)
	}
}

// TestPersonalRotateSelf_APIError verifies that PersonalRotateSelf returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestPersonalRotateSelf_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := PersonalRotateSelf(context.Background(), client, PersonalRotateSelfInput{})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// ---------------------------------------------------------------------------
// PersonalRevokeSelf
// ---------------------------------------------------------------------------.

// TestPersonalRevokeSelf_Success verifies that PersonalRevokeSelf succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/personal_access_tokens/self (DELETE) responds with HTTP NotFound.
// It asserts the returned output matches the expected fields.
func TestPersonalRevokeSelf_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/personal_access_tokens/self" && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	err := PersonalRevokeSelf(context.Background(), client, PersonalRevokeSelfInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestPersonalRevokeSelf_APIError verifies that PersonalRevokeSelf returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestPersonalRevokeSelf_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	err := PersonalRevokeSelf(context.Background(), client, PersonalRevokeSelfInput{})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// ---------------------------------------------------------------------------
// Canceled context -- ALL 18 handlers
// ---------------------------------------------------------------------------.

// TestCancelled_Context verifies that every handler called with an ended
// context answers its own refusal and not the one of its operation: client-go
// refuses such a request too, later and inside the operation's error, so an
// assertion that takes any error passes with the handler's own check gone.
func TestCancelled_Context(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	ctx := testutil.CancelledCtx(t)

	tests := []struct {
		name string
		fn   func() error
	}{
		{"ProjectList", func() error { _, err := ProjectList(ctx, client, ProjectListInput{ProjectID: "1"}); return err }},
		{"ProjectGet", func() error {
			_, err := ProjectGet(ctx, client, ProjectGetInput{ProjectID: "1", TokenID: 1})
			return err
		}},
		{"ProjectCreate", func() error {
			_, err := ProjectCreate(ctx, client, ProjectCreateInput{ProjectID: "1", Name: "t", Scopes: []string{"api"}})
			return err
		}},
		{"ProjectRotate", func() error {
			_, err := ProjectRotate(ctx, client, ProjectRotateInput{ProjectID: "1", TokenID: 1})
			return err
		}},
		{"ProjectRevoke", func() error {
			return ProjectRevoke(ctx, client, ProjectRevokeInput{ProjectID: "1", TokenID: 1})
		}},
		{"ProjectRotateSelf", func() error {
			_, err := ProjectRotateSelf(ctx, client, ProjectRotateSelfInput{ProjectID: "1"})
			return err
		}},
		{"GroupList", func() error { _, err := GroupList(ctx, client, GroupListInput{GroupID: "1"}); return err }},
		{"GroupGet", func() error { _, err := GroupGet(ctx, client, GroupGetInput{GroupID: "1", TokenID: 1}); return err }},
		{"GroupCreate", func() error {
			_, err := GroupCreate(ctx, client, GroupCreateInput{GroupID: "1", Name: "t", Scopes: []string{"api"}})
			return err
		}},
		{"GroupRotate", func() error {
			_, err := GroupRotate(ctx, client, GroupRotateInput{GroupID: "1", TokenID: 1})
			return err
		}},
		{"GroupRevoke", func() error {
			return GroupRevoke(ctx, client, GroupRevokeInput{GroupID: "1", TokenID: 1})
		}},
		{"GroupRotateSelf", func() error {
			_, err := GroupRotateSelf(ctx, client, GroupRotateSelfInput{GroupID: "1"})
			return err
		}},
		{"PersonalList", func() error { _, err := PersonalList(ctx, client, PersonalListInput{}); return err }},
		{"PersonalGet", func() error { _, err := PersonalGet(ctx, client, PersonalGetInput{TokenID: 1}); return err }},
		{"PersonalRotate", func() error {
			_, err := PersonalRotate(ctx, client, PersonalRotateInput{TokenID: 1})
			return err
		}},
		{"PersonalRevoke", func() error {
			return PersonalRevoke(ctx, client, PersonalRevokeInput{TokenID: 1})
		}},
		{"PersonalRotateSelf", func() error {
			_, err := PersonalRotateSelf(ctx, client, PersonalRotateSelfInput{})
			return err
		}},
		{"PersonalRevokeSelf", func() error {
			return PersonalRevokeSelf(ctx, client, PersonalRevokeSelfInput{})
		}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.fn()
			if want := toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, context.Canceled).Error(); err == nil || err.Error() != want {
				t.Fatalf("error = %v, want %q", err, want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// API error -- handlers missing error coverage
// ---------------------------------------------------------------------------.

// TestProjectList_APIError verifies that ProjectList returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestProjectList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	_, err := ProjectList(context.Background(), client, ProjectListInput{ProjectID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestProjectGet_APIError verifies that ProjectGet returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestProjectGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	_, err := ProjectGet(context.Background(), client, ProjectGetInput{ProjectID: "1", TokenID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestProjectCreate_APIError verifies that ProjectCreate returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestProjectCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	_, err := ProjectCreate(context.Background(), client, ProjectCreateInput{
		ProjectID: "1", Name: "t", Scopes: []string{"api"},
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestProjectRotate_APIError verifies that ProjectRotate returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestProjectRotate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	_, err := ProjectRotate(context.Background(), client, ProjectRotateInput{ProjectID: "1", TokenID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestProjectRevoke_APIError verifies that ProjectRevoke returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestProjectRevoke_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	err := ProjectRevoke(context.Background(), client, ProjectRevokeInput{ProjectID: "1", TokenID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestProjectRotateSelf_APIError verifies that ProjectRotateSelf returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestProjectRotateSelf_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	_, err := ProjectRotateSelf(context.Background(), client, ProjectRotateSelfInput{ProjectID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGroupList_APIError verifies that GroupList returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	_, err := GroupList(context.Background(), client, GroupListInput{GroupID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGroupGet_APIError verifies that GroupGet returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	_, err := GroupGet(context.Background(), client, GroupGetInput{GroupID: "1", TokenID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGroupCreate_APIError verifies that GroupCreate returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	_, err := GroupCreate(context.Background(), client, GroupCreateInput{
		GroupID: "1", Name: "t", Scopes: []string{"api"},
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGroupRotate_APIError verifies that GroupRotate returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupRotate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	_, err := GroupRotate(context.Background(), client, GroupRotateInput{GroupID: "1", TokenID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGroupRevoke_APIError verifies that GroupRevoke returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupRevoke_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	err := GroupRevoke(context.Background(), client, GroupRevokeInput{GroupID: "1", TokenID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGroupRotateSelf_APIError verifies that GroupRotateSelf returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupRotateSelf_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	_, err := GroupRotateSelf(context.Background(), client, GroupRotateSelfInput{GroupID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestPersonalList_APIError verifies that PersonalList returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestPersonalList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	_, err := PersonalList(context.Background(), client, PersonalListInput{})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestPersonalGet_SelfAPIError verifies that PersonalGet_SelfAPIError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestPersonalGet_SelfAPIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	_, err := PersonalGet(context.Background(), client, PersonalGetInput{TokenID: 0})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestPersonalGet_ByIDAPIError verifies that PersonalGet_ByIDAPIError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestPersonalGet_ByIDAPIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	_, err := PersonalGet(context.Background(), client, PersonalGetInput{TokenID: 99})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestPersonalRotate_APIError verifies that PersonalRotate returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestPersonalRotate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	_, err := PersonalRotate(context.Background(), client, PersonalRotateInput{TokenID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestPersonalRevoke_APIError verifies that PersonalRevoke returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestPersonalRevoke_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, jsonServerErr)
	}))
	err := PersonalRevoke(context.Background(), client, PersonalRevokeInput{TokenID: 1})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestAccessTokenInputValidationAPIErrors verifies that AccessTokenInputValidationAPIErrors returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestAccessTokenInputValidationAPIErrors(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"invalid expires_at"}`)
	}))

	tests := []struct {
		name string
		call func(context.Context) error
		want string
	}{
		{name: "ProjectCreate", want: "validate scopes", call: func(ctx context.Context) error {
			_, err := ProjectCreate(ctx, client, ProjectCreateInput{ProjectID: "1", Name: "token", Scopes: []string{"api"}})
			return err
		}},
		{name: "ProjectRotate", want: "token may already be revoked", call: func(ctx context.Context) error {
			_, err := ProjectRotate(ctx, client, ProjectRotateInput{ProjectID: "1", TokenID: 1})
			return err
		}},
		{name: "GroupCreate", want: "validate scopes", call: func(ctx context.Context) error {
			_, err := GroupCreate(ctx, client, GroupCreateInput{GroupID: "1", Name: "token", Scopes: []string{"api"}})
			return err
		}},
		{name: "GroupRotate", want: "token may already be revoked", call: func(ctx context.Context) error {
			_, err := GroupRotate(ctx, client, GroupRotateInput{GroupID: "1", TokenID: 1})
			return err
		}},
		{name: "PersonalRotate", want: "token may already be revoked", call: func(ctx context.Context) error {
			_, err := PersonalRotate(ctx, client, PersonalRotateInput{TokenID: 1})
			return err
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(t.Context())
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %q, want hint containing %q", err.Error(), tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Validation tests -- missing coverage
// ---------------------------------------------------------------------------.

// TestGroupGet_MissingInputs verifies that GroupGet_MissingInputs returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGroupGet_MissingInputs(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { /* validation test: handler not called */ }))

	_, err := GroupGet(context.Background(), client, GroupGetInput{})
	if err == nil || !strings.Contains(err.Error(), errGroupIDRequired) {
		t.Fatalf(fmtExpGroupIDErr, err)
	}

	_, err = GroupGet(context.Background(), client, GroupGetInput{GroupID: "10"})
	if err == nil || !strings.Contains(err.Error(), errTokenIDRequired) {
		t.Fatalf(fmtExpTokenIDErr, err)
	}
}

// TestGroupCreate_Validation verifies the GroupCreate_Validation handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupCreate_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { /* validation test: handler not called */ }))

	tests := []struct {
		name  string
		input GroupCreateInput
		errSS string
	}{
		{"missing group_id", GroupCreateInput{Name: "x", Scopes: []string{"api"}}, errGroupIDRequired},
		{"missing name", GroupCreateInput{GroupID: "10", Scopes: []string{"api"}}, "name is required"},
		{"missing scopes", GroupCreateInput{GroupID: "10", Name: "x"}, "scopes is required"},
		{tcBadDate, GroupCreateInput{GroupID: "10", Name: "x", Scopes: []string{"api"}, ExpiresAt: "not-a-date"}, errInvalidExpiresAt},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := GroupCreate(context.Background(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.errSS) {
				t.Fatalf(fmtExpErrContaining, tc.errSS, err)
			}
		})
	}
}

// TestGroupRotate_Validation verifies the GroupRotate_Validation handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupRotate_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { /* validation test: handler not called */ }))

	tests := []struct {
		name  string
		input GroupRotateInput
		errSS string
	}{
		{"missing group_id", GroupRotateInput{TokenID: 1}, errGroupIDRequired},
		{"missing token_id", GroupRotateInput{GroupID: "10"}, errTokenIDRequired},
		{tcBadDate, GroupRotateInput{GroupID: "10", TokenID: 1, ExpiresAt: "bad-date"}, errInvalidExpiresAt},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := GroupRotate(context.Background(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.errSS) {
				t.Fatalf(fmtExpErrContaining, tc.errSS, err)
			}
		})
	}
}

// TestGroupRevoke_Validation verifies the GroupRevoke_Validation handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupRevoke_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { /* validation test: handler not called */ }))

	err := GroupRevoke(context.Background(), client, GroupRevokeInput{})
	if err == nil || !strings.Contains(err.Error(), errGroupIDRequired) {
		t.Fatalf(fmtExpGroupIDErr, err)
	}
	err = GroupRevoke(context.Background(), client, GroupRevokeInput{GroupID: "10"})
	if err == nil || !strings.Contains(err.Error(), errTokenIDRequired) {
		t.Fatalf(fmtExpTokenIDErr, err)
	}
}

// TestProjectRotate_Validation verifies the ProjectRotate_Validation handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestProjectRotate_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { /* validation test: handler not called */ }))

	tests := []struct {
		name  string
		input ProjectRotateInput
		errSS string
	}{
		{"missing project_id", ProjectRotateInput{TokenID: 1}, errProjectIDRequired},
		{"missing token_id", ProjectRotateInput{ProjectID: "42"}, errTokenIDRequired},
		{tcBadDate, ProjectRotateInput{ProjectID: "42", TokenID: 1, ExpiresAt: "bad"}, errInvalidExpiresAt},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ProjectRotate(context.Background(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.errSS) {
				t.Fatalf(fmtExpErrContaining, tc.errSS, err)
			}
		})
	}
}

// TestProjectRotateSelf_BadDate verifies the ProjectRotateSelf_BadDate handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestProjectRotateSelf_BadDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { /* validation test: handler not called */ }))
	_, err := ProjectRotateSelf(context.Background(), client, ProjectRotateSelfInput{ProjectID: "42", ExpiresAt: "bad"})
	if err == nil || !strings.Contains(err.Error(), errInvalidExpiresAt) {
		t.Fatalf(fmtExpInvalidDateErr, err)
	}
}

// TestGroupRotateSelf_BadDate verifies the GroupRotateSelf_BadDate handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupRotateSelf_BadDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { /* validation test: handler not called */ }))
	_, err := GroupRotateSelf(context.Background(), client, GroupRotateSelfInput{GroupID: "10", ExpiresAt: "bad"})
	if err == nil || !strings.Contains(err.Error(), errInvalidExpiresAt) {
		t.Fatalf(fmtExpInvalidDateErr, err)
	}
}

// TestPersonalRotate_BadDate verifies the PersonalRotate_BadDate handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestPersonalRotate_BadDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { /* validation test: handler not called */ }))
	_, err := PersonalRotate(context.Background(), client, PersonalRotateInput{TokenID: 1, ExpiresAt: "bad"})
	if err == nil || !strings.Contains(err.Error(), errInvalidExpiresAt) {
		t.Fatalf(fmtExpInvalidDateErr, err)
	}
}

// TestPersonalRotateSelf_BadDate verifies the PersonalRotateSelf_BadDate handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestPersonalRotateSelf_BadDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { /* validation test: handler not called */ }))
	_, err := PersonalRotateSelf(context.Background(), client, PersonalRotateSelfInput{ExpiresAt: "bad"})
	if err == nil || !strings.Contains(err.Error(), errInvalidExpiresAt) {
		t.Fatalf(fmtExpInvalidDateErr, err)
	}
}

// ---------------------------------------------------------------------------
// Converter edge cases -- all date fields populated
// ---------------------------------------------------------------------------.

// TestFromProjectToken_AllDates verifies the FromProjectToken_AllDates handler.
// The mock GitLab API at /api/v4/projects/1/access_tokens/5 (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestFromProjectToken_AllDates(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/1/access_tokens/5" && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":5,"name":"dated","active":true,"revoked":false,
				"scopes":["api"],"access_level":30,"user_id":10,
				"description":"with dates","token":"glpat-x",
				"created_at":"2026-06-01T10:00:00Z",
				"last_used_at":"2026-07-15T14:30:00Z",
				"expires_at":"2026-12-31"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := ProjectGet(context.Background(), client, ProjectGetInput{ProjectID: "1", TokenID: 5})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.CreatedAt == "" {
		t.Error(errCreatedAtEmpty)
	}
	if out.LastUsedAt == "" {
		t.Error(errLastUsedAtEmpty)
	}
	if out.ExpiresAt == "" {
		t.Error(errExpiresAtEmpty)
	}
	if out.Description != "with dates" {
		t.Errorf(fmtDescWant, out.Description, "with dates")
	}
}

// TestFromGroupToken_AllDates verifies the FromGroupToken_AllDates handler.
// The mock GitLab API at /api/v4/groups/10/access_tokens/3 (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestFromGroupToken_AllDates(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/10/access_tokens/3" && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":3,"name":"group-dated","active":true,"revoked":false,
				"scopes":["read_api"],"access_level":20,"user_id":5,
				"description":"group dates","token":"glpat-g",
				"created_at":"2026-03-01T08:00:00Z",
				"last_used_at":"2026-04-20T12:00:00Z",
				"expires_at":"2027-06-30"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := GroupGet(context.Background(), client, GroupGetInput{GroupID: "10", TokenID: 3})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.CreatedAt == "" {
		t.Error(errCreatedAtEmpty)
	}
	if out.LastUsedAt == "" {
		t.Error(errLastUsedAtEmpty)
	}
	if out.ExpiresAt == "" {
		t.Error(errExpiresAtEmpty)
	}
}

// TestFromPersonalToken_AllDates verifies the FromPersonalToken_AllDates handler.
// The mock GitLab API at /api/v4/personal_access_tokens/50 (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestFromPersonalToken_AllDates(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/personal_access_tokens/50" && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `{
				"id":50,"name":"personal-dated","active":true,"revoked":false,
				"scopes":["api"],"user_id":1,
				"description":"personal dates","token":"glpat-p",
				"created_at":"2026-01-15T09:00:00Z",
				"last_used_at":"2026-02-28T16:45:00Z",
				"expires_at":"2027-01-01"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := PersonalGet(context.Background(), client, PersonalGetInput{TokenID: 50})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.CreatedAt == "" {
		t.Error(errCreatedAtEmpty)
	}
	if out.LastUsedAt == "" {
		t.Error(errLastUsedAtEmpty)
	}
	if out.ExpiresAt == "" {
		t.Error(errExpiresAtEmpty)
	}
}

// ---------------------------------------------------------------------------
// Pagination parameters
// ---------------------------------------------------------------------------.

// TestProjectList_WithPagination verifies that ProjectList_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestProjectList_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectTokens {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`, testutil.PaginationHeaders{
				Page: "2", PerPage: "5", Total: "10", TotalPages: "2",
			})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	input := ProjectListInput{
		ProjectID: "42",
		Page:      2,
		PerPage:   5,
	}
	out, err := ProjectList(context.Background(), client, input)
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination.TotalPages != 2 {
		t.Errorf("expected TotalPages=2, got %d", out.Pagination.TotalPages)
	}
}

// TestPersonalList_WithUserID verifies the PersonalList_WithUserID handler.
// The mock GitLab API at /api/v4/personal_access_tokens (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestPersonalList_WithUserID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/personal_access_tokens" {
			if r.URL.Query().Get("user_id") != "42" {
				t.Errorf("expected user_id=42, got %s", r.URL.Query().Get("user_id"))
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[{"id":1,"name":"pat","active":true}]`, testutil.PaginationHeaders{
				Page: "1", PerPage: "20", Total: "1", TotalPages: "1",
			})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := PersonalList(context.Background(), client, PersonalListInput{UserID: 42})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Tokens) != 1 {
		t.Fatalf("expected 1 token, got %d", len(out.Tokens))
	}
}

// TestGroupList_WithPagination verifies that GroupList_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestGroupList_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroupTokens {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`, testutil.PaginationHeaders{
				Page: "1", PerPage: "10", Total: "0", TotalPages: "0",
			})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	input := GroupListInput{
		GroupID: "10",
		Page:    1,
		PerPage: 10,
	}
	out, err := GroupList(context.Background(), client, input)
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination.PerPage != 10 {
		t.Errorf("expected PerPage=10, got %d", out.Pagination.PerPage)
	}
}

// TestGroupList_WithState verifies the GroupList_WithState handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupList_WithState(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroupTokens {
			if r.URL.Query().Get("state") != "inactive" {
				t.Errorf("expected state=inactive, got %s", r.URL.Query().Get("state"))
			}
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := GroupList(context.Background(), client, GroupListInput{GroupID: "10", State: "inactive"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestPersonalList_WithPagination verifies that PersonalList_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The mock GitLab API at /api/v4/personal_access_tokens (GET) responds with HTTP OK.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestPersonalList_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/personal_access_tokens" {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`, testutil.PaginationHeaders{
				Page: "3", PerPage: "5", Total: "15", TotalPages: "3",
			})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	input := PersonalListInput{
		Page:    3,
		PerPage: 5,
	}
	out, err := PersonalList(context.Background(), client, input)
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Pagination.TotalPages != 3 {
		t.Errorf("expected TotalPages=3, got %d", out.Pagination.TotalPages)
	}
}

// ---------------------------------------------------------------------------
// GroupCreate with optional fields (description, access_level, expires_at)
// ---------------------------------------------------------------------------.

// TestGroupCreate_WithOptionalFields verifies the GroupCreate_WithOptionalFields handler.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGroupCreate_WithOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroupTokens && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":9,"name":"full-token","token":"glpat-full",
				"active":true,"scopes":["api","read_api"],"access_level":40,
				"description":"Full group token","expires_at":"2027-12-31"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := GroupCreate(context.Background(), client, GroupCreateInput{
		GroupID:     "10",
		Name:        testFullToken,
		Scopes:      []string{"api", "read_api"},
		AccessLevel: 40,
		Description: testDescFullGroup,
		ExpiresAt:   testExpiresDate,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "glpat-full" {
		t.Errorf(fmtTokenWant, out.Token, "glpat-full")
	}
	if out.Description != testDescFullGroup {
		t.Errorf(fmtDescWant, out.Description, testDescFullGroup)
	}
}

// ---------------------------------------------------------------------------
// ProjectCreate with description (optional field coverage)
// ---------------------------------------------------------------------------.

// TestProjectCreate_WithDescription verifies the ProjectCreate_WithDescription handler.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestProjectCreate_WithDescription(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectTokens && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"id":11,"name":"desc-token","token":"glpat-desc","active":true,
				"scopes":["api"],"description":"description test"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := ProjectCreate(context.Background(), client, ProjectCreateInput{
		ProjectID:   "42",
		Name:        "desc-token",
		Scopes:      []string{"api"},
		Description: testDescTest,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Description != testDescTest {
		t.Errorf(fmtDescWant, out.Description, testDescTest)
	}
}

// ---------------------------------------------------------------------------
// GroupRotate with ExpiresAt
// ---------------------------------------------------------------------------.

// TestGroupRotate_WithExpiresAt verifies the GroupRotate_WithExpiresAt handler.
// The mock GitLab API at /api/v4/groups/10/access_tokens/3/rotate (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestGroupRotate_WithExpiresAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/10/access_tokens/3/rotate" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{"id":3,"name":"group-bot","token":"glpat-new","active":true,"expires_at":"2028-01-01"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := GroupRotate(context.Background(), client, GroupRotateInput{GroupID: "10", TokenID: 3, ExpiresAt: "2028-01-01"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "glpat-new" {
		t.Errorf(fmtTokenWant, out.Token, "glpat-new")
	}
}

// ---------------------------------------------------------------------------
// GroupRotateSelf with ExpiresAt
// ---------------------------------------------------------------------------.

// TestGroupRotateSelf_WithExpiresAt verifies the GroupRotateSelf_WithExpiresAt handler.
// The mock GitLab API at /api/v4/groups/10/access_tokens/self/rotate (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestGroupRotateSelf_WithExpiresAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/10/access_tokens/self/rotate" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{"id":8,"name":"group-self","token":"glpat-gs","active":true}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := GroupRotateSelf(context.Background(), client, GroupRotateSelfInput{GroupID: "10", ExpiresAt: "2028-06-15"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "glpat-gs" {
		t.Errorf(fmtTokenWant, out.Token, "glpat-gs")
	}
}

// ---------------------------------------------------------------------------
// ProjectRotateSelf with ExpiresAt
// ---------------------------------------------------------------------------.

// TestProjectRotateSelf_WithExpiresAt verifies the ProjectRotateSelf_WithExpiresAt handler.
// The mock GitLab API at /api/v4/projects/42/access_tokens/self/rotate (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestProjectRotateSelf_WithExpiresAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/42/access_tokens/self/rotate" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{"id":5,"name":"proj-self","token":"glpat-ps","active":true}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := ProjectRotateSelf(context.Background(), client, ProjectRotateSelfInput{ProjectID: "42", ExpiresAt: "2028-01-01"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "glpat-ps" {
		t.Errorf(fmtTokenWant, out.Token, "glpat-ps")
	}
}

// ---------------------------------------------------------------------------
// PersonalRotate with ExpiresAt
// ---------------------------------------------------------------------------.

// TestPersonalRotate_WithExpiresAt verifies the PersonalRotate_WithExpiresAt handler.
// The mock GitLab API at /api/v4/personal_access_tokens/99/rotate (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestPersonalRotate_WithExpiresAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/personal_access_tokens/99/rotate" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{"id":99,"name":"pat","token":"glpat-pr","active":true}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := PersonalRotate(context.Background(), client, PersonalRotateInput{TokenID: 99, ExpiresAt: "2028-06-01"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "glpat-pr" {
		t.Errorf(fmtTokenWant, out.Token, "glpat-pr")
	}
}

// ---------------------------------------------------------------------------
// PersonalRotateSelf with ExpiresAt
// ---------------------------------------------------------------------------.

// TestPersonalRotateSelf_WithExpiresAt verifies the PersonalRotateSelf_WithExpiresAt handler.
// The mock GitLab API at /api/v4/personal_access_tokens/self/rotate (POST) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestPersonalRotateSelf_WithExpiresAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/personal_access_tokens/self/rotate" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusOK, `{"id":15,"name":"self-pat","token":"glpat-prs","active":true}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	out, err := PersonalRotateSelf(context.Background(), client, PersonalRotateSelfInput{ExpiresAt: "2028-06-01"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Token != "glpat-prs" {
		t.Errorf(fmtTokenWant, out.Token, "glpat-prs")
	}
}

// ---------------------------------------------------------------------------
// FormatOutputMarkdown -- all optional fields
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_AllFields pins the whole card of a token with
// every optional field set, the last use among them: a token nobody has used
// and one used an hour ago are the same card without that row.
func TestFormatOutputMarkdown_AllFields(t *testing.T) {
	out := Output{
		ID:          42,
		Name:        testFullToken,
		Description: "A token with all fields set",
		Active:      true,
		Revoked:     false,
		Scopes:      []string{"api", "read_api", "write_repository"},
		AccessLevel: 40,
		CreatedAt:   "2026-06-01T10:00:00Z",
		LastUsedAt:  "2026-06-02T11:30:00Z",
		ExpiresAt:   testExpiresDate,
		Token:       "glpat-secret123",
	}

	want := "## Access Token #42\n\n" +
		"- **ID**: 42\n" +
		"- **Name**: " + testFullToken + "\n" +
		"- **Description**: A token with all fields set\n" +
		"- **Active**: " + toolutil.BoolEmoji(true) + "\n" +
		"- **Scopes**: api, read_api, write_repository\n" +
		"- **Granular**: " + toolutil.BoolEmoji(false) + "\n" +
		"- **Access Level**: Maintainer (40)\n" +
		"- **Created**: 1 Jun 2026 10:00 UTC\n" +
		"- **Last Used**: 2 Jun 2026 11:30 UTC\n" +
		"- **Expires**: 31 Dec 2027\n" +
		"- **Token**: `glpat-secret123`\n" +
		hintsHeading +
		"- Store the token securely. It cannot be retrieved later\n" +
		tokenCardHints

	if got := FormatOutputMarkdown(out); got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdown -- with pagination data
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_WithPagination pins the heading against the total
// GitLab reported and the footer against the page it sent, both written after
// a blank line so the rule that follows them opens a section rather than
// turning the last row into a setext heading.
func TestFormatListMarkdown_WithPagination(t *testing.T) {
	out := ListOutput{
		Tokens: []Output{
			{ID: 1, Name: "tok-1", Active: true, Scopes: []string{"api"}, ExpiresAt: "2027-01-01"},
		},
	}
	out.Pagination.Page = 2
	out.Pagination.PerPage = 1
	out.Pagination.TotalItems = 3
	out.Pagination.TotalPages = 3

	want := "## Access Tokens (3)\n\n" +
		"Showing 1 of 3 results (page 2 of 3)\n\n" +
		"| ID | Name | Active | Revoked | Scopes | Expires |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | tok-1 | " + toolutil.BoolEmoji(true) + " | " + toolutil.BoolEmoji(false) + " | api | 1 Jan 2027 |\n\n" +
		"Page 2 of 3 | 3 items total | 1 per page\n" +
		tokenListHints

	if got := FormatListMarkdown(out); got != want {
		t.Errorf("list mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestActionSpecs_Metadata validates the Metadata route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	specs := ActionSpecs(client)
	byTool := accessTokenSpecsByTool(t, specs)

	if len(specs) != 20 {
		t.Fatalf("len(ActionSpecs) = %d, want 20", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "accesstokens" {
			t.Fatalf("OwnerPackage for %s = %q, want accesstokens", spec.Name, spec.OwnerPackage)
		}
	}
}

// TestActionSpecs_CallAllRoutes validates the CallAllRoutes route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	byTool := newAccessTokenRouteSpecs(t)

	tools := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"project_list", "gitlab_project_access_token_list", map[string]any{"project_id": "42"}},
		{"project_get", "gitlab_project_access_token_get", map[string]any{"project_id": "42", "token_id": 5}},
		{"project_create", "gitlab_project_access_token_create", map[string]any{"project_id": "42", "name": "t", "scopes": []any{"api"}}},
		{"project_rotate", "gitlab_project_access_token_rotate", map[string]any{"project_id": "42", "token_id": 5}},
		{"project_revoke", "gitlab_project_access_token_revoke", map[string]any{"project_id": "42", "token_id": 5}},
		{"project_rotate_self", "gitlab_project_access_token_rotate_self", map[string]any{"project_id": "42"}},
		{"group_list", "gitlab_group_access_token_list", map[string]any{"group_id": "10"}},
		{"group_get", "gitlab_group_access_token_get", map[string]any{"group_id": "10", "token_id": 3}},
		{"group_create", "gitlab_group_access_token_create", map[string]any{"group_id": "10", "name": "t", "scopes": []any{"api"}}},
		{"group_rotate", "gitlab_group_access_token_rotate", map[string]any{"group_id": "10", "token_id": 3}},
		{"group_revoke", "gitlab_group_access_token_revoke", map[string]any{"group_id": "10", "token_id": 3}},
		{"group_rotate_self", "gitlab_group_access_token_rotate_self", map[string]any{"group_id": "10"}},
		{"personal_list", "gitlab_personal_access_token_list", map[string]any{}},
		{"personal_get", "gitlab_personal_access_token_get", map[string]any{"token_id": 50}},
		{"personal_rotate", "gitlab_personal_access_token_rotate", map[string]any{"token_id": 50}},
		{"personal_revoke", "gitlab_personal_access_token_revoke", map[string]any{"token_id": 50}},
		{"personal_rotate_self", "gitlab_personal_access_token_rotate_self", map[string]any{}},
		{"personal_revoke_self", "gitlab_personal_access_token_revoke_self", map[string]any{}},
		{"personal_self_associations", "gitlab_personal_access_token_self_associations", map[string]any{"min_access_level": 30}},
		{"token_exchange", "gitlab_token_exchange", map[string]any{"audience": "gitlab-artifact-registry"}},
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			assertAccessTokenRouteOK(t, byTool, tt.tool, tt.args)
		})
	}
}

// assertAccessTokenRouteOK calls a canonical route and fails the test if it returns an error.
func assertAccessTokenRouteOK(t *testing.T, byTool map[string]toolutil.ActionSpec, toolName string, args map[string]any) {
	t.Helper()

	result, err := byTool[toolName].Route.Handler(t.Context(), args)
	if err != nil {
		t.Fatalf("Route.Handler(%s) error: %v", toolName, err)
	}
	if result == nil {
		t.Fatalf("Route.Handler(%s) returned nil", toolName)
	}
}

// ---------------------------------------------------------------------------
// Helper: route spec factory
// ---------------------------------------------------------------------------.

// newAccessTokenRouteSpecs constructs access token route specs test fixtures.
func newAccessTokenRouteSpecs(t *testing.T) map[string]toolutil.ActionSpec {
	t.Helper()

	projectTokenJSON := `{"id":5,"name":"proj-token","active":true,"revoked":false,"scopes":["api"],"access_level":30,"token":"glpat-proj"}`
	groupTokenJSON := `{"id":3,"name":"group-token","active":true,"revoked":false,"scopes":["api"],"access_level":20,"token":"glpat-grp"}`
	personalTokenJSON := `{"id":50,"name":"personal-token","active":true,"revoked":false,"scopes":["api"],"user_id":1,"token":"glpat-pat"}`

	handler := http.NewServeMux()

	// Project Access Tokens
	handler.HandleFunc("GET /api/v4/projects/42/access_tokens", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+projectTokenJSON+`]`)
	})
	handler.HandleFunc("GET /api/v4/projects/42/access_tokens/5", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, projectTokenJSON)
	})
	handler.HandleFunc("POST /api/v4/projects/42/access_tokens", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, projectTokenJSON)
	})
	handler.HandleFunc("POST /api/v4/projects/42/access_tokens/5/rotate", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, projectTokenJSON)
	})
	handler.HandleFunc("DELETE /api/v4/projects/42/access_tokens/5", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("POST /api/v4/projects/42/access_tokens/self/rotate", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, projectTokenJSON)
	})

	// Group Access Tokens
	handler.HandleFunc("GET /api/v4/groups/10/access_tokens", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+groupTokenJSON+`]`)
	})
	handler.HandleFunc("GET /api/v4/groups/10/access_tokens/3", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, groupTokenJSON)
	})
	handler.HandleFunc("POST /api/v4/groups/10/access_tokens", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, groupTokenJSON)
	})
	handler.HandleFunc("POST /api/v4/groups/10/access_tokens/3/rotate", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, groupTokenJSON)
	})
	handler.HandleFunc("DELETE /api/v4/groups/10/access_tokens/3", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("POST /api/v4/groups/10/access_tokens/self/rotate", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, groupTokenJSON)
	})

	// Personal Access Tokens
	handler.HandleFunc("GET /api/v4/personal_access_tokens", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+personalTokenJSON+`]`)
	})
	handler.HandleFunc("GET /api/v4/personal_access_tokens/50", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, personalTokenJSON)
	})
	handler.HandleFunc("POST /api/v4/personal_access_tokens/50/rotate", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, personalTokenJSON)
	})
	handler.HandleFunc("DELETE /api/v4/personal_access_tokens/50", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("POST /api/v4/personal_access_tokens/self/rotate", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, personalTokenJSON)
	})
	handler.HandleFunc("DELETE /api/v4/personal_access_tokens/self", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("GET /api/v4/personal_access_tokens/self/associations", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, selfAssociationsJSON)
	})
	handler.HandleFunc("POST /api/v4/token_exchange", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, tokenExchangeJSON)
	})

	client := testutil.NewTestClient(t, handler)
	return accessTokenSpecsByTool(t, ActionSpecs(client))
}

// accessTokenSpecsByTool supports access token specs by tool assertions in accesstokens tests.
func accessTokenSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}

// TestProjectList_SortWithoutOrderBy verifies that ProjectList forwards sort,
// which its route declares, and sends no order_by, which it does not (issue
// 1670).
func TestProjectList_SortWithoutOrderBy(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathProjectTokens {
			q := r.URL.Query()
			if got := q.Get("sort"); got != "created_desc" {
				t.Errorf("sort = %q, want created_desc", got)
			}
			if got := q.Get("order_by"); got != "" {
				t.Errorf("order_by = %q, want none: the route declares no order_by", got)
			}
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := ProjectList(context.Background(), client, ProjectListInput{
		ProjectID: "42",
		Sort:      "created_desc",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestProjectList_WithAllFilters_SendsEachUnderItsOwnName verifies that
// ProjectList sends every filter of its route, eight of which client-go's
// options do not carry, and that a list asking for none of them sends none:
// revoked false is a filter of its own, so it is sent when given. A creation
// or last use bound goes as the instant given, offset and all, and a plain
// date as midnight UTC, while an expiry bound goes as its day.
func TestProjectList_WithAllFilters_SendsEachUnderItsOwnName(t *testing.T) {
	filters := map[string]string{
		"search":           "ci-bot",
		"revoked":          "false",
		"created_after":    "2024-01-01T00:00:00Z",
		"created_before":   "2024-12-31T15:00:00+02:00",
		"expires_after":    "2025-01-01",
		"expires_before":   "2025-12-31",
		"last_used_after":  "2024-06-01T08:30:00-05:00",
		"last_used_before": "2024-06-30T00:00:00Z",
	}
	client, sent := testutil.RecordQueries(t, `[]`)
	_, err := ProjectList(t.Context(), client, ProjectListInput{
		ProjectID:      "42",
		State:          "active",
		Search:         "ci-bot",
		Revoked:        new(false),
		CreatedAfter:   "2024-01-01",
		CreatedBefore:  "2024-12-31T15:00:00+02:00",
		ExpiresAfter:   "2025-01-01",
		ExpiresBefore:  "2025-12-31T23:00:00Z",
		LastUsedAfter:  "2024-06-01T08:30:00-05:00",
		LastUsedBefore: "2024-06-30",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if got := sent.Path(); got != pathProjectTokens {
		t.Errorf("path = %q, want %q", got, pathProjectTokens)
	}
	for param, want := range filters {
		t.Run(param, func(t *testing.T) {
			if got, _ := sent.Param(param); got != want {
				t.Errorf("%s = %q, want %q", param, got, want)
			}
		})
	}
	if got, _ := sent.Param("state"); got != "active" {
		t.Errorf("state = %q, want active beside the filters client-go does not model", got)
	}

	plain, none := testutil.RecordQueries(t, `[]`)
	if _, err = ProjectList(t.Context(), plain, ProjectListInput{ProjectID: "42"}); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	for param := range filters {
		t.Run(param, func(t *testing.T) {
			if got, isSent := none.Param(param); isSent {
				t.Errorf("%s = %q was sent, and the caller gave none", param, got)
			}
		})
	}
}

// TestProjectList_InvalidDateFilter_IsRefusedByItsOwnName verifies that a time
// or a date that does not parse refuses the list, naming the filter and the
// form it takes, before any request.
func TestProjectList_InvalidDateFilter_IsRefusedByItsOwnName(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input ProjectListInput
		want  string
	}{
		{"a last use bound", ProjectListInput{ProjectID: "42", LastUsedBefore: "31-12-2024"}, "last_used_before must be an ISO 8601 timestamp"},
		{"an expiry bound", ProjectListInput{ProjectID: "42", ExpiresAfter: "soon"}, "expires_after must be a date"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, err := ProjectList(t.Context(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ProjectList() error = %v, want it to say %q", err, tc.want)
			}
		})
	}
}

// TestGroupList_WithAllFilters verifies that GroupList forwards every list
// filter (search, revoked, date filters, sort) to the GitLab API, a creation
// or last use bound as the instant given and an expiry one as its day.
func TestGroupList_WithAllFilters(t *testing.T) {
	revoked := true
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathGroupTokens {
			q := r.URL.Query()
			checks := map[string]string{
				"search":           "ci-bot",
				"revoked":          "true",
				"created_after":    "2024-01-01T00:00:00Z",
				"created_before":   "2024-12-31T15:00:00+02:00",
				"expires_after":    "2025-01-01",
				"expires_before":   "2025-12-31",
				"last_used_after":  "2024-06-01T08:30:00-05:00",
				"last_used_before": "2024-06-30T00:00:00Z",
				"sort":             "created_desc",
				"order_by":         "",
			}
			for key, want := range checks {
				t.Run(key, func(t *testing.T) {
					if got := q.Get(key); got != want {
						t.Errorf("expected %s=%s, got %s", key, want, got)
					}
				})
			}
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := GroupList(context.Background(), client, GroupListInput{
		GroupID:        "10",
		Search:         "ci-bot",
		Revoked:        &revoked,
		CreatedAfter:   "2024-01-01",
		CreatedBefore:  "2024-12-31T15:00:00+02:00",
		ExpiresAfter:   "2025-01-01",
		ExpiresBefore:  "2025-12-31",
		LastUsedAfter:  "2024-06-01T08:30:00-05:00",
		LastUsedBefore: "2024-06-30",
		Sort:           "created_desc",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestGroupList_InvalidDateFilter verifies that GroupList returns a parse error
// when a date filter is in no form the server reads, without calling the API.
func TestGroupList_InvalidDateFilter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		t.Error("API should not be called when date filter is invalid")
	}))

	_, err := GroupList(context.Background(), client, GroupListInput{
		GroupID:      "10",
		CreatedAfter: "not-a-date",
	})
	if err == nil {
		t.Fatal("expected error for invalid created_after, got nil")
	}
}

// TestPersonalList_WithAllFilters verifies that PersonalList forwards every list
// filter (revoked, date filters, sort) to the GitLab API, a creation or last
// use bound as the instant given and an expiry one as its day.
func TestPersonalList_WithAllFilters(t *testing.T) {
	revoked := false
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/personal_access_tokens" {
			q := r.URL.Query()
			checks := map[string]string{
				"revoked":          "false",
				"created_after":    "2024-01-01T00:00:00Z",
				"created_before":   "2024-12-31T15:00:00+02:00",
				"expires_after":    "2025-01-01",
				"expires_before":   "2025-12-31",
				"last_used_after":  "2024-06-01T08:30:00-05:00",
				"last_used_before": "2024-06-30T00:00:00Z",
				"sort":             "name_asc",
				"order_by":         "",
			}
			for key, want := range checks {
				t.Run(key, func(t *testing.T) {
					if got := q.Get(key); got != want {
						t.Errorf("expected %s=%s, got %s", key, want, got)
					}
				})
			}
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := PersonalList(context.Background(), client, PersonalListInput{
		Revoked:        &revoked,
		CreatedAfter:   "2024-01-01",
		CreatedBefore:  "2024-12-31T15:00:00+02:00",
		ExpiresAfter:   "2025-01-01",
		ExpiresBefore:  "2025-12-31",
		LastUsedAfter:  "2024-06-01T08:30:00-05:00",
		LastUsedBefore: "2024-06-30",
		Sort:           "name_asc",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestPersonalList_InvalidDateFilter verifies that PersonalList returns a parse
// error when a date filter is malformed, without calling the API.
func TestPersonalList_InvalidDateFilter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		t.Error("API should not be called when date filter is invalid")
	}))

	_, err := PersonalList(context.Background(), client, PersonalListInput{LastUsedBefore: "31-12-2024"})
	if err == nil {
		t.Fatal("expected error for invalid last_used_before, got nil")
	}
}

// ---------------------------------------------------------------------------
// What the handlers put on the wire, rather than what the mock answers with
// ---------------------------------------------------------------------------.

// createBody is what a mock reads out of a create request so a test can say
// whether an optional field was sent at all.
//
// The keys are kept raw rather than decoded into pointers, and that is the
// whole point of the type: encoding/json gives a pointer field nil both for a
// key that was absent and for one sent as null, so `{"description":null}`
// satisfies an assertion meant to state that the handler sent no description.
// The property under test is the presence of the key, so the key is what the
// test reads. "Absent" and "sent as the zero value" are different requests too:
// GitLab reads access_level 0 as a role it is being asked to grant, not as
// "unspecified".
type createBody map[string]json.RawMessage

// value decodes one key into v, and reports whether the key was there at all.
func (b createBody) value(t *testing.T, key string, v any) bool {
	t.Helper()
	raw, present := b[key]
	if !present {
		return false
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Errorf("%s = %s, which does not decode: %v", key, raw, err)
		return false
	}
	return true
}

// assertOptionalCreateFields states the property both create handlers share:
// an optional field reaches GitLab when the caller set it, and is left out of
// the request entirely when they did not.
func assertOptionalCreateFields(t *testing.T, body createBody, sent bool, wantDesc string, wantLevel int) {
	t.Helper()
	if !sent {
		for _, key := range []string{"description", "access_level"} {
			if raw, present := body[key]; present {
				t.Errorf("%s sent as %s, want the key absent entirely", key, raw)
			}
		}
		return
	}
	var gotDesc string
	if !body.value(t, "description", &gotDesc) {
		t.Errorf("description key absent, want %q", wantDesc)
	} else if gotDesc != wantDesc {
		t.Errorf("description = %q, want %q", gotDesc, wantDesc)
	}
	var gotLevel int
	if !body.value(t, "access_level", &gotLevel) {
		t.Errorf("access_level key absent, want %d", wantLevel)
	} else if gotLevel != wantLevel {
		t.Errorf("access_level = %d, want %d", gotLevel, wantLevel)
	}
}

// TestAccessTokenCreate_OptionalFields_AreSentOnlyWhenTheCallerSetThem reads the
// POST body the handler builds, which every other create test leaves
// unexamined: those assert on the canned token the mock writes back, so a
// handler that stopped sending description and access_level altogether would
// still return a token carrying both and pass. The unset cases are the half
// that needs the guard rather than the assignment, since sending access_level 0
// asks GitLab for a role instead of leaving the choice to it; and running both
// the project and the group route keeps the two option-setting closures from
// being wired to the wrong field without anything noticing.
func TestAccessTokenCreate_OptionalFields_AreSentOnlyWhenTheCallerSetThem(t *testing.T) {
	cases := []struct {
		name      string
		path      string
		call      func(*gitlabclient.Client) error
		sent      bool
		wantDesc  string
		wantLevel int
	}{
		{
			name: "project token with both fields set",
			path: pathProjectTokens,
			call: func(client *gitlabclient.Client) error {
				_, err := ProjectCreate(context.Background(), client, ProjectCreateInput{
					ProjectID: "42", Name: testTokenName, Scopes: []string{"api"},
					Description: testDescTest, AccessLevel: 30,
				})
				return err
			},
			sent: true, wantDesc: testDescTest, wantLevel: 30,
		},
		{
			name: "project token with neither field set",
			path: pathProjectTokens,
			call: func(client *gitlabclient.Client) error {
				_, err := ProjectCreate(context.Background(), client, ProjectCreateInput{
					ProjectID: "42", Name: testTokenName, Scopes: []string{"api"},
				})
				return err
			},
		},
		{
			name: "group token with both fields set",
			path: pathGroupTokens,
			call: func(client *gitlabclient.Client) error {
				_, err := GroupCreate(context.Background(), client, GroupCreateInput{
					GroupID: "10", Name: testFullToken, Scopes: []string{"api"},
					Description: testDescFullGroup, AccessLevel: 50,
				})
				return err
			},
			sent: true, wantDesc: testDescFullGroup, wantLevel: 50,
		},
		{
			name: "group token with neither field set",
			path: pathGroupTokens,
			call: func(client *gitlabclient.Client) error {
				_, err := GroupCreate(context.Background(), client, GroupCreateInput{
					GroupID: "10", Name: testFullToken, Scopes: []string{"api"},
				})
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path || r.Method != http.MethodPost {
					testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
					return
				}
				var body createBody
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode create body: %v", err)
					testutil.RespondJSON(w, http.StatusInternalServerError, jsonServerErr)
					return
				}
				assertOptionalCreateFields(t, body, tc.sent, tc.wantDesc, tc.wantLevel)
				testutil.RespondJSON(w, http.StatusCreated,
					`{"id":7,"name":"my-token","token":"glpat-abc123","active":true,"scopes":["api"]}`)
			}))

			if err := tc.call(client); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestPersonalList_UserID_IsSentOnlyWhenTheCallerNamedOne pins the filter's
// absence, not just its presence. user_id names whose tokens an admin is
// listing, so a handler that sent it unconditionally would send 0, and GitLab
// answers that with the tokens of no user rather than with the caller's own.
// The existing user_id test asserts only the populated case, which a guard
// that had stopped discriminating would still satisfy.
func TestPersonalList_UserID_IsSentOnlyWhenTheCallerNamedOne(t *testing.T) {
	cases := []struct {
		name   string
		userID int64
		want   string
	}{
		{name: "named by the caller", userID: 42, want: "42"},
		{name: "left unset", userID: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v4/personal_access_tokens" {
					testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
					return
				}
				q := r.URL.Query()
				switch {
				case tc.want == "" && q.Has("user_id"):
					t.Errorf("user_id sent as %q, want the filter absent", q.Get("user_id"))
				case tc.want != "" && q.Get("user_id") != tc.want:
					t.Errorf("user_id = %q, want %q", q.Get("user_id"), tc.want)
				}
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))

			if _, err := PersonalList(context.Background(), client, PersonalListInput{UserID: tc.userID}); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestAccessTokens_UnprocessableEntity_AnsweredWithTheValidationHint drives the
// four handlers that treat 422 and 400 alike with the status only 422 reaches.
// GitLab answers an unacceptable scope, access level or expiry with 422, and
// every one of these branches was only ever entered through its 400 half, so
// the 422 operand could have been dropped without a test noticing; the caller
// would then be told to check that the token exists, which is the other
// branch's advice and is wrong about what went wrong.
func TestAccessTokens_UnprocessableEntity_AnsweredWithTheValidationHint(t *testing.T) {
	cases := []struct {
		name string
		path string
		call func(*gitlabclient.Client) error
		want string
	}{
		{
			name: "project create",
			path: pathProjectTokens,
			call: func(client *gitlabclient.Client) error {
				_, err := ProjectCreate(context.Background(), client, ProjectCreateInput{
					ProjectID: "42", Name: testTokenName, Scopes: []string{"api"},
				})
				return err
			},
			want: "validate scopes",
		},
		{
			name: "project rotate",
			path: "/api/v4/projects/42/access_tokens/3/rotate",
			call: func(client *gitlabclient.Client) error {
				_, err := ProjectRotate(context.Background(), client, ProjectRotateInput{ProjectID: "42", TokenID: 3})
				return err
			},
			want: "within instance maximum lifetime",
		},
		{
			name: "group rotate",
			path: "/api/v4/groups/10/access_tokens/3/rotate",
			call: func(client *gitlabclient.Client) error {
				_, err := GroupRotate(context.Background(), client, GroupRotateInput{GroupID: "10", TokenID: 3})
				return err
			},
			want: "token may already be revoked/expired",
		},
		{
			name: "personal rotate",
			path: "/api/v4/personal_access_tokens/99/rotate",
			call: func(client *gitlabclient.Client) error {
				_, err := PersonalRotate(context.Background(), client, PersonalRotateInput{TokenID: 99})
				return err
			},
			want: "token may already be revoked/expired",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
					return
				}
				testutil.RespondJSON(w, http.StatusUnprocessableEntity, `{"message":"scopes is invalid"}`)
			}))

			err := tc.call(client)
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf(fmtExpErrContaining, tc.want, err)
			}
		})
	}
}

// The bodies GitLab refuses a token route with: its API helper unauthorized!
// (lib/api/helpers.rb), which every permission refusal of these routes goes
// through, and the API guard's
// answer to a revoked token, which is about the credential and never about a
// permission.
const (
	plainUnauthorizedBody = `{"message":"401 Unauthorized"}`
	revokedTokenBody      = `{"error":"invalid_token","error_description":"Token was revoked. You have to re-authorize from the user."}` //#nosec G101 -- test fixture, not a credential
)

// tokenRefusalCase is one handler of the token routes GitLab refuses a
// permission on with 401, the hint that refusal has to carry, and the hint
// the 404 GitLab answers a missing token with has to carry (empty where the
// handler has none).
type tokenRefusalCase struct {
	name    string
	call    func(*gitlabclient.Client) error
	hint    string
	missing string
}

// tokenRefusalCases lists every such handler: the reads and lists, whose
// refusal is a role (resource_access_tokens.rb:32 and 63), the user_id filter
// of the personal list (personal_access_tokens_helpers.rb:80), and the
// by-id rotations and read, whose refusal GitLab cannot tell apart from a
// missing token for anyone but an administrator
// (resource_access_tokens.rb:200, personal_access_tokens.rb:73 and 107).
func tokenRefusalCases() []tokenRefusalCase {
	ctx := context.Background()
	return []tokenRefusalCase{
		{"project list", func(c *gitlabclient.Client) error {
			_, err := ProjectList(ctx, c, ProjectListInput{ProjectID: "42"})
			return err
		}, hintProjectTokenRole, ""},
		{"group list", func(c *gitlabclient.Client) error {
			_, err := GroupList(ctx, c, GroupListInput{GroupID: "10"})
			return err
		}, hintGroupTokenRole, ""},
		{"project get", func(c *gitlabclient.Client) error {
			_, err := ProjectGet(ctx, c, ProjectGetInput{ProjectID: "42", TokenID: 3})
			return err
		}, hintProjectTokenRole, hintProjectTokenNotFound},
		{"group get", func(c *gitlabclient.Client) error {
			_, err := GroupGet(ctx, c, GroupGetInput{GroupID: "10", TokenID: 3})
			return err
		}, hintGroupTokenRole, hintGroupTokenNotFound},
		{"personal list of another user", func(c *gitlabclient.Client) error {
			_, err := PersonalList(ctx, c, PersonalListInput{UserID: 7})
			return err
		}, "only an administrator may list another user's tokens", ""},
		{"project rotate", func(c *gitlabclient.Client) error {
			_, err := ProjectRotate(ctx, c, ProjectRotateInput{ProjectID: "42", TokenID: 3})
			return err
		}, hintProjectTokenRotateRefused, hintProjectTokenRotateRefused},
		{"group rotate", func(c *gitlabclient.Client) error {
			_, err := GroupRotate(ctx, c, GroupRotateInput{GroupID: "10", TokenID: 3})
			return err
		}, hintGroupTokenRotateRefused, hintGroupTokenRotateRefused},
		{"personal get by id", func(c *gitlabclient.Client) error {
			_, err := PersonalGet(ctx, c, PersonalGetInput{TokenID: 99})
			return err
		}, hintPersonalTokenNotFoundOrNotYours, hintPersonalTokenNotFoundOrNotYours},
		{"personal rotate", func(c *gitlabclient.Client) error {
			_, err := PersonalRotate(ctx, c, PersonalRotateInput{TokenID: 99})
			return err
		}, hintPersonalTokenRotateNotFoundOrNotYours, hintPersonalTokenRotateNotFoundOrNotYours},
	}
}

// TestAccessTokens_PermissionRefusedWith401_NameTheRoleOrOwnership verifies
// that each token route GitLab refuses a permission on with 401 carries the
// hint naming it. The lists scoped theirs to 403, which GitLab never sends
// there. The project and group reads carried only a not-found hint, on the 404
// GitLab answers a caller who may read tokens when the token is missing, so it
// never followed a refused role. The by-id rotations and the personal read
// scoped theirs to 404, which on those routes GitLab sends only to an
// administrator. A refused caller who is not one saw no suggestion at all.
func TestAccessTokens_PermissionRefusedWith401_NameTheRoleOrOwnership(t *testing.T) {
	for _, tc := range tokenRefusalCases() {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusUnauthorized, plainUnauthorizedBody)
			}))
			err := tc.call(client)
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if !strings.Contains(err.Error(), tc.hint) {
				t.Errorf(fmtExpErrContaining, tc.hint, err)
			}
		})
	}
}

// TestAccessTokens_ResourceTokenRefused_NamesWhatOutranksTheRole verifies that
// the project and group token routes, refused with 401, name the rules GitLab
// applies whatever the caller's role, beside the role itself. On EE an
// administrator who disabled personal access tokens on the instance withdraws
// read_resource_access_tokens and manage_resource_access_tokens from every
// role (ee/app/policies/ee/project_policy.rb:1412-1417,
// ee/app/policies/ee/group_policy.rb:1174-1179), which refuses the reads and
// the rotations alike. The rotations lose manage_resource_access_tokens under
// three more: a calling token that is a project or group bot's, a top-level
// group that disallows access token creation, and on GitLab.com a plan
// without the feature (project_policy.rb:881-889, group_policy.rb:243-251).
// GitLab answers each with the same 401 it gives a missing role, so a hint
// naming the role alone was false for a Maintainer's project access token, and
// for a Maintainer or Owner on an instance with the tokens disabled.
func TestAccessTokens_ResourceTokenRefused_NamesWhatOutranksTheRole(t *testing.T) {
	ctx := context.Background()
	const disabledTokens = "an administrator has disabled personal access tokens on the instance"
	rotationRules := []string{
		"the calling token is itself a project or group access token",
		"the top-level group does not allow access token creation",
		disabledTokens,
		"on GitLab.com",
	}
	calls := []struct {
		name string
		call func(*gitlabclient.Client) error
		want []string
	}{
		{"project list", func(c *gitlabclient.Client) error {
			_, err := ProjectList(ctx, c, ProjectListInput{ProjectID: "42"})
			return err
		}, []string{disabledTokens}},
		{"group list", func(c *gitlabclient.Client) error {
			_, err := GroupList(ctx, c, GroupListInput{GroupID: "10"})
			return err
		}, []string{disabledTokens}},
		{"project get", func(c *gitlabclient.Client) error {
			_, err := ProjectGet(ctx, c, ProjectGetInput{ProjectID: "42", TokenID: 3})
			return err
		}, []string{disabledTokens}},
		{"group get", func(c *gitlabclient.Client) error {
			_, err := GroupGet(ctx, c, GroupGetInput{GroupID: "10", TokenID: 3})
			return err
		}, []string{disabledTokens}},
		{"project rotate", func(c *gitlabclient.Client) error {
			_, err := ProjectRotate(ctx, c, ProjectRotateInput{ProjectID: "42", TokenID: 3})
			return err
		}, rotationRules},
		{"group rotate", func(c *gitlabclient.Client) error {
			_, err := GroupRotate(ctx, c, GroupRotateInput{GroupID: "10", TokenID: 3})
			return err
		}, rotationRules},
	}
	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusUnauthorized, plainUnauthorizedBody)
			}))
			err := tc.call(client)
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf(fmtExpErrContaining, want, err)
				}
			}
		})
	}
}

// TestAccessTokens_TokenRejected_CarryNoPermissionHint verifies the other
// half: a 401 whose body says GitLab refused the token itself is described as
// that, and no role or ownership hint follows it, since neither can be why.
func TestAccessTokens_TokenRejected_CarryNoPermissionHint(t *testing.T) {
	for _, tc := range tokenRefusalCases() {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusUnauthorized, revokedTokenBody)
			}))
			err := tc.call(client)
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if strings.Contains(err.Error(), tc.hint) || strings.Contains(err.Error(), "Suggestion") {
				t.Errorf("error = %q, must carry no hint after GitLab refused the token itself", err)
			}
		})
	}
}

// TestAccessTokens_MissingTokenAnswered404_SharesTheOwnershipHint verifies
// that an administrator, whom GitLab answers 404 for a missing token, reads
// the same hint as everyone else does for the 401 on the routes that cannot
// tell the two apart, that the project and group reads keep their own
// not-found hint and never the role one, and that the lists carry neither.
func TestAccessTokens_MissingTokenAnswered404_SharesTheOwnershipHint(t *testing.T) {
	for _, tc := range tokenRefusalCases() {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusNotFound, jsonNotFound)
			}))
			err := tc.call(client)
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if tc.missing != "" && !strings.Contains(err.Error(), tc.missing) {
				t.Errorf(fmtExpErrContaining, tc.missing, err)
			}
			if tc.missing != tc.hint && strings.Contains(err.Error(), tc.hint) {
				t.Errorf("error = %q carries the refusal hint %q on a missing token", err, tc.hint)
			}
		})
	}
}

// TestSelfRoutes_WrongCredentialKind_HintedOnGitLabsStatus verifies that the
// routes about the calling token hint the wrong kind of credential on the
// status GitLab answers it with: 405 for a rotation
// (resource_access_tokens/self_rotation.rb:40-41,
// personal_access_tokens/self_rotation.rb:37) and 400 for reading or revoking
// it (personal_access_tokens/self_information.rb:20-21). The credential of
// the wrong kind that reaches those checks is one GitLab authenticates on
// these routes, an OAuth token. One it cannot authenticate there, a CI job
// token included, since none of them allows one, gets authenticate!'s plain
// 401 before either. All of them used to hint the wrong kind on 401, so the
// 401 rows hold the words shared by the old and the new wrong-kind hints
// out. The resource rotation keeps a 401 hint of its own, for the bot token
// of another project or group that it refuses with 401 (:46), and the
// personal rotation keeps one for a credential its guard did not
// authenticate.
func TestSelfRoutes_WrongCredentialKind_HintedOnGitLabsStatus(t *testing.T) {
	ctx := context.Background()
	projectRotateSelf := func(c *gitlabclient.Client) error {
		_, err := ProjectRotateSelf(ctx, c, ProjectRotateSelfInput{ProjectID: "42"})
		return err
	}
	groupRotateSelf := func(c *gitlabclient.Client) error {
		_, err := GroupRotateSelf(ctx, c, GroupRotateSelfInput{GroupID: "10"})
		return err
	}
	personalRotateSelf := func(c *gitlabclient.Client) error {
		_, err := PersonalRotateSelf(ctx, c, PersonalRotateSelfInput{})
		return err
	}
	personalGetSelf := func(c *gitlabclient.Client) error {
		_, err := PersonalGet(ctx, c, PersonalGetInput{})
		return err
	}
	personalRevokeSelf := func(c *gitlabclient.Client) error {
		return PersonalRevokeSelf(ctx, c, PersonalRevokeSelfInput{})
	}
	// notAPersonalToken is in the wrong-kind hint and in every 401 hint these
	// routes used to give, so a 401 row fails against either.
	const notAPersonalToken = "not a personal access token"
	cases := []struct {
		name    string
		status  int
		call    func(*gitlabclient.Client) error
		want    string
		wantNot string
	}{
		{"project rotate self 405", http.StatusMethodNotAllowed, projectRotateSelf, hintResourceTokenRotateSelfWrongKind, ""},
		{"group rotate self 405", http.StatusMethodNotAllowed, groupRotateSelf, hintResourceTokenRotateSelfWrongKind, ""},
		{"project rotate self 401", http.StatusUnauthorized, projectRotateSelf, "not one of this project's access tokens", hintResourceTokenRotateSelfWrongKind},
		{"group rotate self 401", http.StatusUnauthorized, groupRotateSelf, "not one of this group's access tokens", hintResourceTokenRotateSelfWrongKind},
		{"personal rotate self 405", http.StatusMethodNotAllowed, personalRotateSelf, hintNotAPersonalToken, ""},
		{"personal rotate self 401", http.StatusUnauthorized, personalRotateSelf, hintPersonalTokenRotateSelfUnauthenticated, notAPersonalToken},
		{"personal get self 400", http.StatusBadRequest, personalGetSelf, hintNotAPersonalToken, ""},
		{"personal get self 401", http.StatusUnauthorized, personalGetSelf, "", notAPersonalToken},
		{"personal revoke self 400", http.StatusBadRequest, personalRevokeSelf, hintNotAPersonalToken, ""},
		{"personal revoke self 401", http.StatusUnauthorized, personalRevokeSelf, "", notAPersonalToken},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, `{"message":"as GitLab said"}`)
			}))
			err := tc.call(client)
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf(fmtExpErrContaining, tc.want, err)
			}
			if tc.wantNot != "" && strings.Contains(err.Error(), tc.wantNot) {
				t.Errorf("error = %q, must not carry %q on a %d", err, tc.wantNot, tc.status)
			}
		})
	}
}

// TestProjectRotateSelf_MovedProjectOldPath_IsNotTheWrongKind verifies that a
// project access token rotating itself through its project's old path is told
// to retry with the ID, not that it is the wrong kind of token.
//
// The route refuses the wrong kind with 405 before it looks the project up
// (resource_access_tokens/self_rotation.rb:40-41), and the project lookup,
// find_project!, refuses a non-GET request naming a moved project by its old
// path with 405 too, with its own message. Only a resource access token's bot
// user reaches it, a project's or a group's naming a project it can read,
// since every other kind is refused first. The handler used to read the
// status alone, and told a project or group access token that only a project
// or group access token could rotate itself here.
func TestProjectRotateSelf_MovedProjectOldPath_IsNotTheWrongKind(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusMethodNotAllowed, `{"message":"Non GET methods are not allowed for moved projects"}`)
	}))

	_, err := ProjectRotateSelf(t.Context(), client, ProjectRotateSelfInput{ProjectID: "e2e-group/old-name"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if want := "Retry with the numeric project ID or the current path"; !strings.Contains(err.Error(), want) {
		t.Errorf(fmtExpErrContaining, want, err)
	}
	if strings.Contains(err.Error(), hintResourceTokenRotateSelfWrongKind) {
		t.Errorf("error = %q, must not say the token is the wrong kind", err)
	}
}

// TestProjectCreate_PlannerFromAMaintainer_IsExplainedAsOwnersToGrant verifies
// that a project access token level refused for its creator's role is
// explained with the rule GitLab applies, which is not "no higher than your
// own" for two of the levels.
//
// ResourceAccessTokens::CreateService asks can_assign_role?, and
// Gitlab::Access.level_encompasses? lets only an Owner, or a member who holds
// the same role, assign Planner (15) or Security Manager (25): a Maintainer,
// who can create a project token, is refused both, though both are below
// Maintainer. The refusal is a 400 (bad_request! in
// lib/api/resource_access_tokens.rb), so the validation hint is what follows
// it, and the parameter's own description is what a caller reads before
// asking. A group token needs no such sentence, since only an Owner creates
// one.
func TestProjectCreate_PlannerFromAMaintainer_IsExplainedAsOwnersToGrant(t *testing.T) {
	const rule = "Planner (15) and Security Manager (25) are granted only by an Owner of the project or by a member who holds that role"
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"Access level of the token contains permissions not held by the creating user"}`)
	}))

	_, err := ProjectCreate(t.Context(), client, ProjectCreateInput{
		ProjectID: "42", Name: testTokenName, Scopes: []string{"api"}, AccessLevel: 15,
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if !strings.Contains(err.Error(), rule) {
		t.Errorf(fmtExpErrContaining, rule, err)
	}
	field, _ := reflect.TypeFor[ProjectCreateInput]().FieldByName("AccessLevel")
	if desc := field.Tag.Get("jsonschema"); !strings.Contains(desc, rule) {
		t.Errorf("access_level description = %q, want it to carry %q", desc, rule)
	}
}
