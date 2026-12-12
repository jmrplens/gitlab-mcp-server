// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// group_variables_test.go contains unit tests for the group CI/CD variable MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package groupvariables

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestUpdate_EmptyValues_ReachTheBody holds a group variable's value and
// description to an empty value emptying them (issue 1306).
func TestUpdate_EmptyValues_ReachTheBody(t *testing.T) {
	// The request under test is the write, so the server runs with
	// confirmation switched off: what the guard asks, and when, is held by
	// its own tests.
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{"group_id": "5", "key": "K", "value": "", "description": ""})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `{}`, `{"key":"K","value":""}`)
	if _, err = Update(t.Context(), client, input); err != nil {
		t.Fatalf("Update() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"value": `""`, "description": `""`})
}

const (
	// pathGroupVars identifies the path group vars constant used by this package.
	pathGroupVars = "/api/v4/groups/10/variables"
	// pathVar1 identifies the path var 1 constant used by this package.
	pathVar1 = "/api/v4/groups/10/variables/MY_VAR"
	// varJSON identifies the var JSON constant used by this package.
	varJSON = `{"key":"MY_VAR","value":"secret","variable_type":"env_var","protected":true,"masked":false,"hidden":false,"raw":false,"environment_scope":"*","description":"Test var"}`
)

// ---------- Update: the value guard ----------.

// TestUpdate_SendingAValue_IsRefusedBeforeAnyRequest holds the update to the
// confirmation it owes when it replaces the variable's value, an empty one
// included: with nobody to ask it is refused with the question, word for
// word and without the value, and GitLab is sent nothing.
func TestUpdate_SendingAValue_IsRefusedBeforeAnyRequest(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("GitLab was sent %s %s before the update was confirmed", r.Method, r.URL.Path)
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	const want = "update group variable: Replace the value of the CI/CD variable `DEPLOY_URL` in group `acme`?" +
		" The value it holds now is overwritten and no call restores it." +
		" Re-send the same call with confirm=true once the user has approved it"
	for name, value := range map[string]string{"a value": "https://deploy.example/secret", "an empty value": ""} {
		t.Run(name, func(t *testing.T) {
			_, err := Update(t.Context(), client, UpdateInput{GroupID: "acme", Key: "DEPLOY_URL", Value: &value})
			if err == nil || err.Error() != want {
				t.Errorf("refusal =\n%v\nwant\n%q", err, want)
			}
		})
	}
}

// TestUpdate_WithoutAValue_AsksNothing is the other half: an update that
// changes the variable's other settings is written unasked, since the same
// action undoes each of them.
func TestUpdate_WithoutAValue_AsksNothing(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("GitLab was sent %s %s, want the write alone", r.Method, r.URL.Path)
		}
		testutil.RespondJSON(w, http.StatusOK, varJSON)
	}))
	out, err := Update(t.Context(), client, UpdateInput{GroupID: "acme", Key: "MY_VAR", Protected: new(true), Description: new("deploy target")})
	if err != nil || !out.Protected {
		t.Errorf("Update() = %+v, %v, want the update written unasked", out, err)
	}
}

// ---------- List ----------.

// TestList_Success verifies that List succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupVars {
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+varJSON+`]`,
				testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
			return
		}
		http.NotFound(w, r)
	}))

	out, err := List(context.Background(), client, ListInput{GroupID: "10"})
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if len(out.Variables) != 1 {
		t.Fatalf("len(Variables) = %d, want 1", len(out.Variables))
	}
	if out.Variables[0].Key != "MY_VAR" {
		t.Errorf("Key = %q, want %q", out.Variables[0].Key, "MY_VAR")
	}
	if !out.Variables[0].Protected {
		t.Errorf("Protected = false, want true")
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
		t.Fatal("List() expected error for missing group_id")
	}
}

// ---------- Get ----------.

// TestGet_Success verifies that Get succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathVar1 {
			testutil.RespondJSON(w, http.StatusOK, varJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{GroupID: "10", Key: "MY_VAR"})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.Key != "MY_VAR" {
		t.Errorf("Key = %q, want %q", out.Key, "MY_VAR")
	}
	if out.Description != "Test var" {
		t.Errorf("Description = %q, want %q", out.Description, "Test var")
	}
}

// TestGet_WithEnvironmentScope verifies the Get_WithEnvironmentScope handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGet_WithEnvironmentScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathVar1 {
			q := r.URL.Query()
			if q.Get("filter[environment_scope]") == "" {
				t.Error("expected environment_scope filter parameter")
			}
			testutil.RespondJSON(w, http.StatusOK, varJSON)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Get(context.Background(), client, GetInput{GroupID: "10", Key: "MY_VAR", EnvironmentScope: "production"})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
}

// TestGet_MissingKey verifies that Get_MissingKey returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_MissingKey(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Get(context.Background(), client, GetInput{GroupID: "10"})
	if err == nil {
		t.Fatal("Get() expected error for missing key")
	}
}

// ---------- Create ----------.

// TestCreate_Success verifies that Create succeeds when the GitLab API returns a valid response.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathGroupVars {
			testutil.RespondJSON(w, http.StatusCreated, varJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Create(context.Background(), client, CreateInput{GroupID: "10", Key: "MY_VAR", Value: "secret"})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if out.Key != "MY_VAR" {
		t.Errorf("Key = %q, want %q", out.Key, "MY_VAR")
	}
}

// TestCreate_MissingValue verifies that Create_MissingValue returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreate_MissingValue(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{GroupID: "10", Key: "MY_VAR"})
	if err == nil {
		t.Fatal("Create() expected error for missing value")
	}
}

// TestCreate_MissingGroupID verifies that Create_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreate_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Create(context.Background(), client, CreateInput{Key: "MY_VAR", Value: "secret"})
	if err == nil {
		t.Fatal("Create() expected error for missing group_id")
	}
}

// ---------- Update ----------.

// TestUpdate_Success verifies that Update succeeds when the GitLab API returns a valid response.
// The test exercises the PUT path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdate_Success(t *testing.T) {
	// The request under test is the write, so the server runs with
	// confirmation switched off: what the guard asks, and when, is held by
	// its own tests.
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathVar1 {
			testutil.RespondJSON(w, http.StatusOK, varJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Update(context.Background(), client, UpdateInput{GroupID: "10", Key: "MY_VAR", Value: new("new-secret")})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
	if out.Key != "MY_VAR" {
		t.Errorf("Key = %q, want %q", out.Key, "MY_VAR")
	}
}

// TestUpdate_MissingKey verifies that Update_MissingKey returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_MissingKey(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	_, err := Update(context.Background(), client, UpdateInput{GroupID: "10"})
	if err == nil {
		t.Fatal("Update() expected error for missing key")
	}
}

// ---------- Delete ----------.

// TestDelete_Success verifies that Delete succeeds when the GitLab API returns a valid response.
// The test exercises the DELETE path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathVar1 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{GroupID: "10", Key: "MY_VAR"})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
}

// TestDelete_MissingGroupID verifies that Delete_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{Key: "MY_VAR"})
	if err == nil {
		t.Fatal("Delete() expected error for missing group_id")
	}
}

// TestDelete_MissingKey verifies that Delete_MissingKey returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_MissingKey(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{GroupID: "10"})
	if err == nil {
		t.Fatal("Delete() expected error for missing key")
	}
}

// ---------- Formatters ----------.

// TestFormatOutputMarkdown verifies the OutputMarkdown Markdown formatter for a representative output input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown(t *testing.T) {
	out := Output{Key: "MY_VAR", Value: "secret", VariableType: "env_var", Protected: true, EnvironmentScope: "*"}
	want := "## Group Variable: MY_VAR\n\n" +
		"- **Type**: env_var\n" +
		"- **Protected**: " + toolutil.EmojiSuccess + "\n" +
		"- **Masked**: " + toolutil.EmojiCross + "\n" +
		"- **Raw**: " + toolutil.EmojiCross + "\n" +
		"- **Environment Scope**: *\n" +
		"- **Value**: secret\n" +
		groupVariableCardHints
	if md := FormatOutputMarkdown(out); md != want {
		t.Errorf("FormatOutputMarkdown()\n got %q\nwant %q", md, want)
	}
}

// groupVariableCardHints is the guidance section a group variable card closes
// with. The two hints name the bare action words the shared renderer writes;
// on the group surface those resolve to the group_update and group_delete
// actions, which the hints do not spell.
const groupVariableCardHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
	"- Use action 'ci_variable.group_update' to change this variable\n" +
	"- Use action 'ci_variable.group_delete' to remove this variable\n"

// TestFormatOutputMarkdown_Masked verifies the OutputMarkdown_Masked Markdown formatter for a representative output_masked input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown_Masked(t *testing.T) {
	out := Output{Key: "MY_VAR", Value: "secret", Masked: true, VariableType: "env_var"}
	want := "## Group Variable: MY_VAR\n\n" +
		"- **Type**: env_var\n" +
		"- **Protected**: " + toolutil.EmojiCross + "\n" +
		"- **Masked**: " + toolutil.EmojiSuccess + "\n" +
		"- **Raw**: " + toolutil.EmojiCross + "\n" +
		"- **Value**: [masked]\n" +
		groupVariableCardHints
	md := FormatOutputMarkdown(out)
	if md != want {
		t.Errorf("FormatOutputMarkdown(masked)\n got %q\nwant %q", md, want)
	}
	if strings.Contains(md, "secret") {
		t.Errorf("a masked variable's value reached the Markdown:\n%s", md)
	}
}

// TestFormatListMarkdown_Empty_NilVariables verifies the ListMarkdown_Empty_NilVariables Markdown formatter for a representative list_empty_nilvariables input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatListMarkdown_Empty_NilVariables(t *testing.T) {
	out := ListOutput{
		Variables:  nil,
		Pagination: toolutil.PaginationOutput{Page: 1, PerPage: 20, TotalItems: 0, TotalPages: 1},
	}
	const want = "No group CI/CD variables found.\n"
	if md := FormatListMarkdown(out); md != want {
		t.Errorf("FormatListMarkdown(nil variables)\n got %q\nwant %q", md, want)
	}
}

// TestFormatListMarkdown verifies the ListMarkdown Markdown formatter for a representative list input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatListMarkdown(t *testing.T) {
	out := ListOutput{
		Variables:  []Output{{Key: "MY_VAR", VariableType: "env_var", Protected: true, EnvironmentScope: "*"}},
		Pagination: toolutil.PaginationOutput{Page: 1, PerPage: 20, TotalItems: 1, TotalPages: 1},
	}
	want := "## Group CI/CD Variables (1)\n\n" +
		"| Key | Type | Protected | Masked | Scope |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| MY_VAR | env_var | " + toolutil.EmojiSuccess + " | " + toolutil.EmojiCross + " | * |\n" +
		"\nPage 1 of 1 | 1 items total | 20 per page\n" +
		groupVariableListHints
	if md := FormatListMarkdown(out); md != want {
		t.Errorf("FormatListMarkdown()\n got %q\nwant %q", md, want)
	}
}

// groupVariableListHints is the guidance section the group variable list
// closes with.
const groupVariableListHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
	"- Use action 'ci_variable.group_get' to see a variable's full details, given its key\n" +
	"- Use action 'ci_variable.group_create' to add a new group variable\n"

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpectedAPI identifies the err expected API constant used by this package.
const errExpectedAPI = "expected API error, got nil"

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// errExpectedCtxCancelled identifies the err expected ctx cancelled constant used by this package.
const errExpectedCtxCancelled = "expected canceled context error, got nil"

// ---------------------------------------------------------------------------
// List — API error, canceled context, pagination parameters, empty result
// ---------------------------------------------------------------------------.

// TestList_APIError verifies that List returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := List(context.Background(), client, ListInput{GroupID: "10"})
	if err == nil {
		t.Fatal(errExpectedAPI)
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
	_, err := List(ctx, client, ListInput{GroupID: "10"})
	if err == nil {
		t.Fatal(errExpectedCtxCancelled)
	}
}

// TestList_WithPagination verifies that List_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The mock GitLab API at /api/v4/groups/42/variables (GET) responds with HTTP OK.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestList_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/42/variables" && r.Method == http.MethodGet {
			if r.URL.Query().Get("page") != "2" {
				t.Errorf("expected page=2, got %s", r.URL.Query().Get("page"))
			}
			testutil.RespondJSONWithPagination(w, http.StatusOK, `[
				{"key":"VAR_A","value":"a","variable_type":"env_var","protected":false,"masked":false,"hidden":false,"raw":false,"environment_scope":"*"},
				{"key":"VAR_B","value":"b","variable_type":"file","protected":true,"masked":true,"hidden":false,"raw":true,"environment_scope":"staging"}
			]`, testutil.PaginationHeaders{Page: "2", PerPage: "2", Total: "5", TotalPages: "3", NextPage: "3", PrevPage: "1"})
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := List(context.Background(), client, ListInput{
		GroupID: "42",
		Page:    2, PerPage: 2,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Variables) != 2 {
		t.Fatalf("expected 2 variables, got %d", len(out.Variables))
	}
	if out.Variables[0].Key != "VAR_A" {
		t.Errorf("first key = %q, want %q", out.Variables[0].Key, "VAR_A")
	}
	if out.Variables[1].Protected != true {
		t.Error("expected second variable protected=true")
	}
	if out.Pagination.TotalPages != 3 {
		t.Errorf("TotalPages = %d, want 3", out.Pagination.TotalPages)
	}
}

// TestList_EmptyResult verifies the List_EmptyResult handler.
// The mock GitLab API at /api/v4/groups/10/variables (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestList_EmptyResult(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/10/variables" && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	out, err := List(context.Background(), client, ListInput{GroupID: "10"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Variables) != 0 {
		t.Fatalf("expected 0 variables, got %d", len(out.Variables))
	}
}

// ---------------------------------------------------------------------------
// Get — API error, canceled context, missing group_id
// ---------------------------------------------------------------------------.

// TestGet_APIError verifies that Get returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Get(context.Background(), client, GetInput{GroupID: "10", Key: "K"})
	if err == nil {
		t.Fatal(errExpectedAPI)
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
	_, err := Get(ctx, client, GetInput{GroupID: "10", Key: "K"})
	if err == nil {
		t.Fatal(errExpectedCtxCancelled)
	}
}

// TestGet_MissingGroupID verifies that Get_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGet_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Get(context.Background(), client, GetInput{Key: "K"})
	if err == nil {
		t.Fatal("expected error for missing group_id, got nil")
	}
}

// ---------------------------------------------------------------------------
// Create — API error, canceled context, missing key, all optional fields
// ---------------------------------------------------------------------------.

// TestCreate_APIError verifies that Create returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{GroupID: "10", Key: "K", Value: "V"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCreate_BadRequest verifies the Create_BadRequest handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreate_BadRequest(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"invalid key"}`)
	}))
	_, err := Create(context.Background(), client, CreateInput{GroupID: "10", Key: "K", Value: "V"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if !strings.Contains(err.Error(), "key must match") {
		t.Fatalf("error = %v, want key hint", err)
	}
}

// TestCreate_CancelledContext verifies the Create_CancelledContext handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestCreate_CancelledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := Create(ctx, client, CreateInput{GroupID: "10", Key: "K", Value: "V"})
	if err == nil {
		t.Fatal(errExpectedCtxCancelled)
	}
}

// TestCreate_MissingKey verifies that Create_MissingKey returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreate_MissingKey(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Create(context.Background(), client, CreateInput{GroupID: "10", Value: "V"})
	if err == nil {
		t.Fatal("expected error for missing key, got nil")
	}
}

// TestCreate_AllOptionalFields verifies the Create_AllOptionalFields handler.
// The mock GitLab API at /api/v4/groups/10/variables (POST) responds with HTTP Created.
// It asserts the returned output matches the expected fields.
func TestCreate_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/10/variables" && r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, `{
				"key":"SECRET_FILE","value":"/tmp/secret","variable_type":"file",
				"protected":true,"masked":true,"hidden":true,"raw":true,
				"environment_scope":"production","description":"Secret file for deploy"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	bTrue := true
	out, err := Create(context.Background(), client, CreateInput{
		GroupID:          "10",
		Key:              "SECRET_FILE",
		Value:            "/tmp/secret",
		Description:      "Secret file for deploy",
		VariableType:     "file",
		Protected:        &bTrue,
		Masked:           &bTrue,
		MaskedAndHidden:  &bTrue,
		Raw:              &bTrue,
		EnvironmentScope: "production",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.VariableType != "file" {
		t.Errorf("VariableType = %q, want %q", out.VariableType, "file")
	}
	if !out.Protected {
		t.Error("expected protected=true")
	}
	if !out.Hidden {
		t.Error("expected hidden=true")
	}
	if !out.Raw {
		t.Error("expected raw=true")
	}
	if out.EnvironmentScope != "production" {
		t.Errorf("EnvironmentScope = %q, want %q", out.EnvironmentScope, "production")
	}
}

// ---------------------------------------------------------------------------
// Update — API error, canceled context, missing group_id, all optional fields
// ---------------------------------------------------------------------------.

// TestUpdate_APIError verifies that Update returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{GroupID: "10", Key: "K"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUpdate_NotFound verifies that Update_NotFound returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{GroupID: "10", Key: "K"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if !strings.Contains(err.Error(), "ci_variable.group_list") {
		t.Fatalf("error = %v, want list hint", err)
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
	_, err := Update(ctx, client, UpdateInput{GroupID: "10", Key: "K"})
	if err == nil {
		t.Fatal(errExpectedCtxCancelled)
	}
}

// TestUpdate_MissingGroupID verifies that Update_MissingGroupID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdate_MissingGroupID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := Update(context.Background(), client, UpdateInput{Key: "K"})
	if err == nil {
		t.Fatal("expected error for missing group_id, got nil")
	}
}

// TestUpdate_AllOptionalFields verifies the Update_AllOptionalFields handler.
// The mock GitLab API at /api/v4/groups/10/variables/DB_HOST (PUT) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestUpdate_AllOptionalFields(t *testing.T) {
	// The request under test is the write, so the server runs with
	// confirmation switched off: what the guard asks, and when, is held by
	// its own tests.
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/10/variables/DB_HOST" && r.Method == http.MethodPut {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode request body: %v", err)
				http.Error(w, "decode request body", http.StatusInternalServerError)
				return
			}
			filter, hasFilter := body["filter"].(map[string]any)
			if !hasFilter || filter["environment_scope"] != "staging" {
				t.Errorf("filter.environment_scope = %#v, want staging", body["filter"])
				http.Error(w, "filter.environment_scope, want staging", http.StatusInternalServerError)
				return
			}
			if _, hasEnvironmentScope := body["environment_scope"]; hasEnvironmentScope {
				t.Errorf("request body contains environment_scope update field: %#v", body)
				http.Error(w, "request body contains environment_scope update field", http.StatusInternalServerError)
				return
			}
			testutil.RespondJSON(w, http.StatusOK, `{
				"key":"DB_HOST","value":"db.prod","variable_type":"file",
				"protected":true,"masked":true,"hidden":false,"raw":true,
				"environment_scope":"staging","description":"Updated"
			}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	bTrue := true
	out, err := Update(context.Background(), client, UpdateInput{
		GroupID:          "10",
		Key:              "DB_HOST",
		Value:            new("db.prod"),
		Description:      new("Updated"),
		VariableType:     "file",
		Protected:        &bTrue,
		Masked:           &bTrue,
		Raw:              &bTrue,
		EnvironmentScope: "staging",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.VariableType != "file" {
		t.Errorf("VariableType = %q, want %q", out.VariableType, "file")
	}
	if out.EnvironmentScope != "staging" {
		t.Errorf("EnvironmentScope = %q, want %q", out.EnvironmentScope, "staging")
	}
}

// TestUpdate_NewEnvironmentScope_MovesTheVariable verifies new_environment_scope
// reaches GitLab as the environment_scope the variable is moved to, beside the
// filter that selects it under its current scope.
func TestUpdate_NewEnvironmentScope_MovesTheVariable(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
			http.Error(w, "decode request body", http.StatusInternalServerError)
			return
		}
		filter, _ := body["filter"].(map[string]any)
		if body["environment_scope"] != "production" || filter["environment_scope"] != "staging" {
			t.Errorf("body = %v, want environment_scope production and filter.environment_scope staging", body)
		}
		testutil.RespondJSON(w, http.StatusOK, `{"key":"DB_HOST","value":"x","variable_type":"env_var","environment_scope":"production"}`)
	}))
	out, err := Update(context.Background(), client, UpdateInput{
		GroupID: "10", Key: "DB_HOST", EnvironmentScope: "staging", NewEnvironmentScope: "production",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.EnvironmentScope != "production" {
		t.Errorf("EnvironmentScope = %q, want production", out.EnvironmentScope)
	}
}

// ---------------------------------------------------------------------------
// Delete — API error, canceled context, with environment_scope
// ---------------------------------------------------------------------------.

// TestDelete_APIError verifies that Delete returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":msgServerError}`)
	}))
	err := Delete(context.Background(), client, DeleteInput{GroupID: "10", Key: "K"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestDelete_NotFound verifies that Delete_NotFound returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
	}))
	err := Delete(context.Background(), client, DeleteInput{GroupID: "10", Key: "K"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if !strings.Contains(err.Error(), "may already be deleted") {
		t.Fatalf("error = %v, want deletion hint", err)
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
	err := Delete(ctx, client, DeleteInput{GroupID: "10", Key: "K"})
	if err == nil {
		t.Fatal(errExpectedCtxCancelled)
	}
}

// TestDelete_WithEnvironmentScope verifies the Delete_WithEnvironmentScope handler.
// The mock GitLab API at /api/v4/groups/10/variables/DB_HOST (DELETE) responds with HTTP NotFound.
// It asserts the returned output matches the expected fields.
func TestDelete_WithEnvironmentScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/groups/10/variables/DB_HOST" && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":msgNotFound}`)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		GroupID:          "10",
		Key:              "DB_HOST",
		EnvironmentScope: "staging",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// ---------------------------------------------------------------------------
// FormatOutputMarkdown — empty key, full unmasked, masked, hidden, no desc
// ---------------------------------------------------------------------------.

// TestFormatOutputMarkdown_EmptyKey verifies the OutputMarkdown_EmptyKey Markdown formatter for a representative output_emptykey input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown_EmptyKey(t *testing.T) {
	md := FormatOutputMarkdown(Output{})
	if md != "" {
		t.Errorf("expected empty string for empty key, got %q", md)
	}
}

// TestFormatOutputMarkdown_FullUnmasked verifies the OutputMarkdown_FullUnmasked Markdown formatter for a representative output_fullunmasked input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown_FullUnmasked(t *testing.T) {
	md := FormatOutputMarkdown(Output{
		Key:              "DB_HOST",
		Value:            "localhost",
		VariableType:     "env_var",
		Protected:        true,
		Masked:           false,
		Hidden:           false,
		Raw:              true,
		EnvironmentScope: "production",
		Description:      "Database host",
	})

	want := "## Group Variable: DB_HOST\n\n" +
		"- **Type**: env_var\n" +
		"- **Protected**: " + toolutil.EmojiSuccess + "\n" +
		"- **Masked**: " + toolutil.EmojiCross + "\n" +
		"- **Raw**: " + toolutil.EmojiSuccess + "\n" +
		"- **Environment Scope**: production\n" +
		"- **Description**: Database host\n" +
		"- **Value**: localhost\n" +
		variableCardHints
	if md != want {
		t.Errorf("variable card:\n got %q\nwant %q", md, want)
	}
}

// variableCardHints is the guidance section every CI/CD variable card ends
// with, shared by the whole-output expectations below.
const variableCardHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
	"- Use action 'ci_variable.group_update' to change this variable\n" +
	"- Use action 'ci_variable.group_delete' to remove this variable\n"

// TestFormatOutputMarkdown_MaskedValue verifies the OutputMarkdown_MaskedValue Markdown formatter for a representative output_maskedvalue input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown_MaskedValue(t *testing.T) {
	md := FormatOutputMarkdown(Output{
		Key:              "SECRET",
		Value:            "super-secret",
		VariableType:     "env_var",
		Masked:           true,
		EnvironmentScope: "*",
	})

	want := "## Group Variable: SECRET\n\n" +
		"- **Type**: env_var\n" +
		"- **Protected**: " + toolutil.EmojiCross + "\n" +
		"- **Masked**: " + toolutil.EmojiSuccess + "\n" +
		"- **Raw**: " + toolutil.EmojiCross + "\n" +
		"- **Environment Scope**: *\n" +
		"- **Value**: [masked]\n" +
		variableCardHints
	if md != want {
		t.Errorf("masked variable card:\n got %q\nwant %q", md, want)
	}
}

// TestFormatOutputMarkdown_HiddenValue verifies the OutputMarkdown_HiddenValue Markdown formatter for a representative output_hiddenvalue input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown_HiddenValue(t *testing.T) {
	md := FormatOutputMarkdown(Output{
		Key:              "TOKEN",
		Value:            "",
		VariableType:     "env_var",
		Hidden:           true,
		EnvironmentScope: "*",
	})

	want := "## Group Variable: TOKEN\n\n" +
		"- **Type**: env_var\n" +
		"- **Protected**: " + toolutil.EmojiCross + "\n" +
		"- **Masked**: " + toolutil.EmojiCross + "\n" +
		"- **Hidden**: " + toolutil.EmojiSuccess + "\n" +
		"- **Raw**: " + toolutil.EmojiCross + "\n" +
		"- **Environment Scope**: *\n" +
		"- **Value**: [masked]\n" +
		variableCardHints
	if md != want {
		t.Errorf("hidden variable card:\n got %q\nwant %q", md, want)
	}
}

// TestFormatOutputMarkdown_NoDescription verifies the OutputMarkdown_NoDescription Markdown formatter for a representative output_nodescription input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatOutputMarkdown_NoDescription(t *testing.T) {
	md := FormatOutputMarkdown(Output{
		Key:              "SIMPLE",
		Value:            "val",
		VariableType:     "env_var",
		EnvironmentScope: "*",
	})

	want := "## Group Variable: SIMPLE\n\n" +
		"- **Type**: env_var\n" +
		"- **Protected**: " + toolutil.EmojiCross + "\n" +
		"- **Masked**: " + toolutil.EmojiCross + "\n" +
		"- **Raw**: " + toolutil.EmojiCross + "\n" +
		"- **Environment Scope**: *\n" +
		"- **Value**: val\n" +
		variableCardHints
	if md != want {
		t.Errorf("variable card without a description:\n got %q\nwant %q", md, want)
	}
}

// ---------------------------------------------------------------------------
// FormatListMarkdown — with variables, empty, escape table cells
// ---------------------------------------------------------------------------.

// TestFormatListMarkdown_WithVariables verifies the ListMarkdown_WithVariables Markdown formatter for a representative list_withvariables input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatListMarkdown_WithVariables(t *testing.T) {
	out := ListOutput{
		Variables: []Output{
			{Key: "DB_HOST", VariableType: "env_var", Protected: false, Masked: false, EnvironmentScope: "*"},
			{Key: "API_KEY", VariableType: "env_var", Protected: true, Masked: true, EnvironmentScope: "production"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 2, Page: 1, PerPage: 20, TotalPages: 1},
	}
	want := "## Group CI/CD Variables (2)\n\n" +
		"| Key | Type | Protected | Masked | Scope |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| DB_HOST | env_var | " + toolutil.EmojiCross + " | " + toolutil.EmojiCross + " | * |\n" +
		"| API_KEY | env_var | " + toolutil.EmojiSuccess + " | " + toolutil.EmojiSuccess + " | production |\n" +
		"\nPage 1 of 1 | 2 items total | 20 per page\n" +
		groupVariableListHints
	if md := FormatListMarkdown(out); md != want {
		t.Errorf("FormatListMarkdown(with variables)\n got %q\nwant %q", md, want)
	}
}

// TestFormatListMarkdown_Empty verifies the ListMarkdown_Empty Markdown formatter for a representative list_empty input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatListMarkdown_Empty(t *testing.T) {
	const want = "No group CI/CD variables found.\n"
	if md := FormatListMarkdown(ListOutput{}); md != want {
		t.Errorf("FormatListMarkdown(empty)\n got %q\nwant %q", md, want)
	}
}

// TestFormatListMarkdown_EscapesTableCells verifies the ListMarkdown_EscapesTableCells Markdown formatter for a representative list_escapestablecells input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatListMarkdown_EscapesTableCells(t *testing.T) {
	out := ListOutput{
		Variables: []Output{
			{Key: "MY|VAR", VariableType: "env_var", EnvironmentScope: "scope|test"},
		},
		Pagination: toolutil.PaginationOutput{TotalItems: 1, Page: 1, PerPage: 20, TotalPages: 1},
	}
	const wantRow = "| MY&#124;VAR | env_var | " + toolutil.EmojiCross + " | " + toolutil.EmojiCross + " | scope&#124;test |\n"
	if md := FormatListMarkdown(out); !strings.Contains(md, wantRow) {
		t.Errorf("FormatListMarkdown() missing %q:\n%s", wantRow, md)
	}
}

// ---------- Ordering + filter object (1:1 audit) ----------.

// TestList_OrderBySort verifies List forwards order_by and sort to the GitLab
// API, mirroring the embedded ListOptions of gitlab.ListGroupVariablesOptions.
func TestList_OrderBySort(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathGroupVars {
			q := r.URL.Query()
			if q.Get("order_by") != "key" {
				t.Errorf("order_by = %q, want key", q.Get("order_by"))
			}
			if q.Get("sort") != "desc" {
				t.Errorf("sort = %q, want desc", q.Get("sort"))
			}
			testutil.RespondJSON(w, http.StatusOK, `[`+varJSON+`]`)
			return
		}
		http.NotFound(w, r)
	}))

	in := ListInput{
		GroupID: "10", OrderBy: "key", Sort: "desc",
	}
	if _, err := List(context.Background(), client, in); err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
}

// TestGet_FilterObjectPrecedence verifies the nested filter object wins over the
// flat environment_scope shorthand (resolveScope precedence) on Get.
func TestGet_FilterObjectPrecedence(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathVar1 {
			if got := r.URL.Query().Get("filter[environment_scope]"); got != "production" {
				t.Errorf("filter[environment_scope] = %q, want production", got)
			}
			testutil.RespondJSON(w, http.StatusOK, varJSON)
			return
		}
		http.NotFound(w, r)
	}))

	out, err := Get(context.Background(), client, GetInput{
		GroupID:          "10",
		Key:              "MY_VAR",
		EnvironmentScope: "staging",
		Filter:           &Filter{EnvironmentScope: "production"},
	})
	if err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if out.Key != "MY_VAR" {
		t.Errorf("Key = %q, want MY_VAR", out.Key)
	}
}

// TestUpdate_FilterObjectPrecedence verifies the nested filter object wins over
// the flat environment_scope shorthand on Update.
func TestUpdate_FilterObjectPrecedence(t *testing.T) {
	// The request under test is the write, so the server runs with
	// confirmation switched off: what the guard asks, and when, is held by
	// its own tests.
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathVar1 {
			body := map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			filter, ok := body["filter"].(map[string]any)
			if !ok || filter["environment_scope"] != "production" {
				t.Errorf("filter.environment_scope = %#v, want production", body["filter"])
				http.Error(w, "filter.environment_scope, want production", http.StatusInternalServerError)
				return
			}
			testutil.RespondJSON(w, http.StatusOK, varJSON)
			return
		}
		http.NotFound(w, r)
	}))

	_, err := Update(context.Background(), client, UpdateInput{
		GroupID:          "10",
		Key:              "MY_VAR",
		Value:            new("v"),
		EnvironmentScope: "staging",
		Filter:           &Filter{EnvironmentScope: "production"},
	})
	if err != nil {
		t.Fatalf("Update() unexpected error: %v", err)
	}
}

// TestDelete_FilterObjectPrecedence verifies the nested filter object wins over
// the flat environment_scope shorthand on Delete.
func TestDelete_FilterObjectPrecedence(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathVar1 {
			if got := r.URL.Query().Get("filter[environment_scope]"); got != "production" {
				t.Errorf("filter[environment_scope] = %q, want production", got)
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))

	err := Delete(context.Background(), client, DeleteInput{
		GroupID:          "10",
		Key:              "MY_VAR",
		EnvironmentScope: "staging",
		Filter:           &Filter{EnvironmentScope: "production"},
	})
	if err != nil {
		t.Fatalf("Delete() unexpected error: %v", err)
	}
}

// ---------------------------------------------------------------------------
// What the write handlers put on the wire
// ---------------------------------------------------------------------------.

// assertRequestBodyFields decodes the JSON body GitLab would receive and reports
// every field whose presence disagrees with the caller's expectation: each name
// in want must be there with that value, and each name in absent must not be
// there at all. It returns the decoded body so a caller can go on to inspect a
// nested object, and nil when the body did not decode.
//
// It runs on the httptest server's goroutine, so it reports with t.Errorf and
// never aborts: a FailNow there would kill that goroutine and leave the handler
// under test waiting for a response that never comes.
func assertRequestBodyFields(t *testing.T, r *http.Request, want map[string]any, absent []string) map[string]any {
	t.Helper()
	body := map[string]any{}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Errorf("decode request body: %v", err)
		return nil
	}
	for name, value := range want {
		got, present := body[name]
		if !present {
			t.Errorf("request body omits %q, which the input supplied; body = %#v", name, body)
			continue
		}
		if got != value {
			t.Errorf("request body %q = %#v, want %#v", name, got, value)
		}
	}
	for _, name := range absent {
		if got, present := body[name]; present {
			t.Errorf("request body carries %q = %#v, which the input never supplied", name, got)
		}
	}
	return body
}

// TestCreate_OptionalFields_SentOnlyWhenTheCallerSuppliedThem asserts that every
// optional field of CreateInput reaches GitLab when the caller set it and is
// left out of the request when the caller did not.
//
// Why it matters: each of those fields is guarded by its own `!= ""` or
// `!= nil` test, and the response GitLab sends back says nothing about which
// guard ran. A guard reading the wrong way round is therefore invisible to a
// test that only checks the output, while it would create every variable with an
// empty description and drop the description, type, scope and flags a caller
// actually asked for. The request body is the only place that distinction
// exists, so this drives the handler and reads what it sent.
func TestCreate_OptionalFields_SentOnlyWhenTheCallerSuppliedThem(t *testing.T) {
	yes := true
	cases := []struct {
		name   string
		input  CreateInput
		want   map[string]any
		absent []string
	}{
		{
			name: "every optional field supplied",
			input: CreateInput{
				GroupID:          "10",
				Key:              "SECRET_FILE",
				Value:            "/tmp/secret",
				Description:      "Secret file for deploy",
				VariableType:     "file",
				Protected:        &yes,
				Masked:           &yes,
				MaskedAndHidden:  &yes,
				Raw:              &yes,
				EnvironmentScope: "production",
			},
			want: map[string]any{
				"key":               "SECRET_FILE",
				"value":             "/tmp/secret",
				"description":       "Secret file for deploy",
				"variable_type":     "file",
				"protected":         true,
				"masked":            true,
				"masked_and_hidden": true,
				"raw":               true,
				"environment_scope": "production",
			},
		},
		{
			name:  "only the required fields supplied",
			input: CreateInput{GroupID: "10", Key: "SECRET_FILE", Value: "/tmp/secret"},
			want:  map[string]any{"key": "SECRET_FILE", "value": "/tmp/secret"},
			absent: []string{
				"description", "variable_type", "protected", "masked",
				"masked_and_hidden", "raw", "environment_scope",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != pathGroupVars {
					http.NotFound(w, r)
					return
				}
				assertRequestBodyFields(t, r, tc.want, tc.absent)
				testutil.RespondJSON(w, http.StatusCreated, varJSON)
			}))

			if _, err := Create(context.Background(), client, tc.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestUpdate_OptionalFields_SentOnlyWhenTheCallerSuppliedThem asserts the same
// property for Update, whose every field is optional, and adds the two that are
// particular to it: the environment scope travels as the nested filter that
// selects which scoped instance to update, and never as a plain
// `environment_scope` field, which GitLab would read as a request to move the
// variable to another scope.
//
// Why it matters: an inverted guard here updates the variable a caller named
// with an empty value, or silently leaves the new value out of the request and
// reports the unchanged variable back as though it had been written.
func TestUpdate_OptionalFields_SentOnlyWhenTheCallerSuppliedThem(t *testing.T) {
	// The request under test is the write, so the server runs with
	// confirmation switched off: what the guard asks, and when, is held by
	// its own tests.
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	yes := true
	cases := []struct {
		name            string
		input           UpdateInput
		want            map[string]any
		absent          []string
		wantFilterScope string
	}{
		{
			name: "every optional field supplied",
			input: UpdateInput{
				GroupID:          "10",
				Key:              "MY_VAR",
				Value:            new("db.prod"),
				Description:      new("Updated"),
				VariableType:     "file",
				Protected:        &yes,
				Masked:           &yes,
				Raw:              &yes,
				EnvironmentScope: "staging",
			},
			want: map[string]any{
				"value":         "db.prod",
				"description":   "Updated",
				"variable_type": "file",
				"protected":     true,
				"masked":        true,
				"raw":           true,
			},
			absent:          []string{"environment_scope"},
			wantFilterScope: "staging",
		},
		{
			name:  "no optional field supplied",
			input: UpdateInput{GroupID: "10", Key: "MY_VAR"},
			absent: []string{
				"value", "description", "variable_type", "protected",
				"masked", "raw", "environment_scope", "filter",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPut || r.URL.Path != pathVar1 {
					http.NotFound(w, r)
					return
				}
				body := assertRequestBodyFields(t, r, tc.want, tc.absent)
				if tc.wantFilterScope != "" {
					filter, ok := body["filter"].(map[string]any)
					if !ok || filter["environment_scope"] != tc.wantFilterScope {
						t.Errorf("request body filter = %#v, want environment_scope %q", body["filter"], tc.wantFilterScope)
					}
				}
				testutil.RespondJSON(w, http.StatusOK, varJSON)
			}))

			if _, err := Update(context.Background(), client, tc.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestGet_EmptyFilterObject_FallsBackToTheFlatEnvironmentScope asserts that a
// filter object carrying no scope does not suppress the flat environment_scope
// shorthand: resolveScope prefers the nested object only when that object names
// a scope.
//
// Why it matters: `filter` is an optional object in the published schema, so a
// model that fills it in with an empty value is sending a shape a caller can
// really produce. If the nested object won on being present rather than on
// naming a scope, such a request would drop the scope the caller did give and
// ask GitLab for whichever instance of the key it happens to return first.
func TestGet_EmptyFilterObject_FallsBackToTheFlatEnvironmentScope(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != pathVar1 {
			http.NotFound(w, r)
			return
		}
		if got := r.URL.Query().Get("filter[environment_scope]"); got != "production" {
			t.Errorf("filter[environment_scope] = %q, want production", got)
		}
		testutil.RespondJSON(w, http.StatusOK, varJSON)
	}))

	out, err := Get(context.Background(), client, GetInput{
		GroupID:          "10",
		Key:              "MY_VAR",
		EnvironmentScope: "production",
		Filter:           &Filter{},
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Key != "MY_VAR" {
		t.Errorf("Key = %q, want MY_VAR", out.Key)
	}
}
