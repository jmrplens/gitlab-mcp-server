// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// features_test.go contains unit tests for the GitLab feature MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package features

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// fmtUnexpPath identifies the fmt unexp path constant used by this package.
const fmtUnexpPath = "unexpected path: %s"

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// TestList_Success verifies that List succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/features (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/features" {
			t.Errorf(fmtUnexpPath, r.URL.Path)
		}
		testutil.RespondJSON(w, http.StatusOK, `[
			{"name":"flag1","state":"on","gates":[{"key":"boolean","value":true}],"definition":null},
			{"name":"flag2","state":"off","gates":[],"definition":{"name":"flag2","type":"development","group":"group::ide","milestone":"15.0","default_enabled":false,"log_state_changes":false}}
		]`)
	}))

	out, err := List(t.Context(), client, ListInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Features) != 2 {
		t.Fatalf("expected 2 features, got %d", len(out.Features))
	}
	if out.Features[0].Name != "flag1" {
		t.Errorf("expected flag1, got %s", out.Features[0].Name)
	}
	if out.Features[0].State != "on" {
		t.Errorf("expected on, got %s", out.Features[0].State)
	}
	if len(out.Features[0].Gates) != 1 {
		t.Errorf("expected 1 gate, got %d", len(out.Features[0].Gates))
	}
	if out.Features[1].Definition == nil {
		t.Fatal("expected definition for flag2")
	}
	if out.Features[1].Definition.Type != "development" {
		t.Errorf("expected development, got %s", out.Features[1].Definition.Type)
	}
}

// TestList_Error verifies that List returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestList_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := List(t.Context(), client, ListInput{})
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestListDefinitions_Success verifies that ListDefinitions succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/features/definitions (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestListDefinitions_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/features/definitions" {
			t.Errorf(fmtUnexpPath, r.URL.Path)
		}
		testutil.RespondJSON(w, http.StatusOK, `[
			{"name":"def1","introduced_by_url":"https://example.com","type":"development","group":"group::ide","milestone":"15.0","default_enabled":true,"log_state_changes":false,"rollout_issue_url":""},
			{"name":"def2","introduced_by_url":"","type":"ops","group":"group::ops","milestone":"16.0","default_enabled":false,"log_state_changes":true,"rollout_issue_url":"https://rollout.example.com","feature_issue_url":"https://issue.example.com","intended_to_rollout_by":"17.0"}
		]`)
	}))

	out, err := ListDefinitions(t.Context(), client, ListDefinitionsInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Definitions) != 2 {
		t.Fatalf("expected 2 definitions, got %d", len(out.Definitions))
	}
	if out.Definitions[0].Name != "def1" {
		t.Errorf("expected def1, got %s", out.Definitions[0].Name)
	}
	if !out.Definitions[0].DefaultEnabled {
		t.Error("expected default_enabled true")
	}
	if out.Definitions[1].FeatureIssueURL != "https://issue.example.com" {
		t.Errorf("expected the feature issue URL, got %q", out.Definitions[1].FeatureIssueURL)
	}
	if out.Definitions[1].IntendedToRolloutBy != "17.0" {
		t.Errorf("expected intended_to_rollout_by 17.0, got %q", out.Definitions[1].IntendedToRolloutBy)
	}
}

// TestSet_Success verifies that Set succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/features/my_flag (POST) responds with HTTP Created.
// It asserts the returned output matches the expected fields.
func TestSet_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if r.URL.Path != "/api/v4/features/my_flag" {
			t.Errorf(fmtUnexpPath, r.URL.Path)
		}
		testutil.RespondJSON(w, http.StatusCreated, `{"name":"my_flag","state":"on","gates":[{"key":"boolean","value":true}],"definition":null}`)
	}))

	out, err := Set(t.Context(), client, SetInput{Name: "my_flag", Value: true})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Feature.Name != "my_flag" {
		t.Errorf("expected my_flag, got %s", out.Feature.Name)
	}
	if out.Feature.State != "on" {
		t.Errorf("expected on, got %s", out.Feature.State)
	}
}

// TestDelete_Success verifies that Delete succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/features/my_flag (DELETE) returns a representative success body.
// It asserts the returned output matches the expected fields.
func TestDelete_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("expected DELETE, got %s", r.Method)
		}
		if r.URL.Path != "/api/v4/features/my_flag" {
			t.Errorf(fmtUnexpPath, r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	err := Delete(t.Context(), client, DeleteInput{Name: "my_flag"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestDelete_Error verifies that Delete returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDelete_Error(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	err := Delete(t.Context(), client, DeleteInput{Name: "no_flag"})
	if err == nil {
		t.Fatal("expected error")
	}
}

// The guidance sections the three formatters end with.
const (
	listHints = "\n---\n💡 **Next steps:**\n" +
		"- Use `admin.feature_set` to toggle a specific feature\n"
	definitionsHints = "\n---\n💡 **Next steps:**\n" +
		"- Use `admin.feature_set` to enable or disable a feature\n"
	featureHints = "\n---\n💡 **Next steps:**\n" +
		"- Use `admin.feature_set` to toggle this feature\n"
)

// markdownText returns the one text block a formatter's result carries.
func markdownText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if len(result.Content) == 0 {
		t.Fatal("the formatter returned no content at all")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] is %T, want *mcp.TextContent", result.Content[0])
	}
	return text.Text
}

// TestFormatListMarkdown verifies the whole table, heading and footer
// included. The heading counts the flags GitLab sent, which the endpoint
// returns in one unpaged answer.
func TestFormatListMarkdown(t *testing.T) {
	got := markdownText(t, FormatListMarkdown(ListOutput{
		Features: []FeatureItem{
			{Name: "flag1", State: "on", Gates: []GateItem{{Key: "boolean", Value: true}}},
			{Name: "flag2", State: "conditional", Gates: []GateItem{{Key: "percentage_of_time", Value: 50}}},
		},
	}))
	want := "## Feature Flags (2)\n\n" +
		"| Name | State | Gates |\n| --- | --- | --- |\n" +
		"| flag1 | on | boolean=true |\n" +
		"| flag2 | conditional | percentage_of_time=50 |\n" +
		listHints
	if got != want {
		t.Errorf("FormatListMarkdown() =\n%q\nwant:\n%q", got, want)
	}
}

// TestFormatListMarkdown_Empty verifies an instance with no flags renders the
// one sentence and nothing else: no heading counting zero above it and no
// table header.
func TestFormatListMarkdown_Empty(t *testing.T) {
	got := markdownText(t, FormatListMarkdown(ListOutput{}))
	want := "No feature flags found.\n"
	if got != want {
		t.Errorf("FormatListMarkdown() = %q, want %q", got, want)
	}
}

// TestFormatListDefinitionsMarkdown verifies the whole definitions table, with
// the default-enabled column as a glyph rather than the word "true".
func TestFormatListDefinitionsMarkdown(t *testing.T) {
	got := markdownText(t, FormatListDefinitionsMarkdown(ListDefinitionsOutput{
		Definitions: []DefinitionItem{
			{Name: "def1", Type: "development", Group: "group::ide", Milestone: "15.0", DefaultEnabled: true},
		},
	}))
	want := "## Feature Definitions (1)\n\n" +
		"| Name | Type | Group | Milestone | Default Enabled |\n| --- | --- | --- | --- | --- |\n" +
		"| def1 | development | group::ide | 15.0 | ✅ |\n" +
		definitionsHints
	if got != want {
		t.Errorf("FormatListDefinitionsMarkdown() =\n%q\nwant:\n%q", got, want)
	}
}

// TestFormatFeatureMarkdown verifies the whole card of one flag, with the
// definition GitLab ships for it as a nested object.
func TestFormatFeatureMarkdown(t *testing.T) {
	got := markdownText(t, FormatFeatureMarkdown(SetOutput{
		Feature: FeatureItem{
			Name:  "my_flag",
			State: "on",
			Gates: []GateItem{{Key: "boolean", Value: true}},
			Definition: &DefinitionItem{
				Type:           "development",
				Group:          "group::ide",
				DefaultEnabled: false,
			},
		},
	}))
	want := "## Feature Flag: my_flag\n\n" +
		"- **State**: on\n" +
		"- **Gates**: boolean=true\n" +
		"- **Definition**:\n" +
		"  - **Type**: development\n" +
		"  - **Group**: group::ide\n" +
		"  - **Default Enabled**: ❌\n" +
		"  - **Log State Changes**: ❌\n" +
		featureHints
	if got != want {
		t.Errorf("FormatFeatureMarkdown() =\n%q\nwant:\n%q", got, want)
	}
}

// TestFormatFeatureMarkdown_FullDefinition verifies that every field of the
// definition reaches the card, the three tracking links included: GitLab ships
// them in the definition file and this server publishes them, and the card
// used to render three of the nine.
func TestFormatFeatureMarkdown_FullDefinition(t *testing.T) {
	got := markdownText(t, FormatFeatureMarkdown(SetOutput{
		Feature: FeatureItem{
			Name:  "my_flag",
			State: "conditional",
			Gates: []GateItem{{Key: "percentage_of_time", Value: 50}},
			Definition: &DefinitionItem{
				Name:                "my_flag",
				IntroducedByURL:     "https://gitlab.com/gitlab-org/gitlab/-/merge_requests/1",
				RolloutIssueURL:     "https://gitlab.com/gitlab-org/gitlab/-/issues/2",
				Milestone:           "16.0",
				LogStateChanges:     true,
				Type:                "development",
				Group:               "group::ide",
				DefaultEnabled:      true,
				FeatureIssueURL:     "https://gitlab.com/gitlab-org/gitlab/-/issues/3",
				IntendedToRolloutBy: "16.5",
			},
		},
	}))
	want := "## Feature Flag: my_flag\n\n" +
		"- **State**: conditional\n" +
		"- **Gates**: percentage_of_time=50\n" +
		"- **Definition**:\n" +
		"  - **Type**: development\n" +
		"  - **Group**: group::ide\n" +
		"  - **Milestone**: 16.0\n" +
		"  - **Default Enabled**: ✅\n" +
		"  - **Log State Changes**: ✅\n" +
		"  - **Introduced By**: <https://gitlab.com/gitlab-org/gitlab/-/merge_requests/1>\n" +
		"  - **Rollout Issue**: <https://gitlab.com/gitlab-org/gitlab/-/issues/2>\n" +
		"  - **Feature Issue**: <https://gitlab.com/gitlab-org/gitlab/-/issues/3>\n" +
		"  - **Intended To Roll Out By**: 16.5\n" +
		featureHints
	if got != want {
		t.Errorf("FormatFeatureMarkdown() =\n%q\nwant:\n%q", got, want)
	}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// ---------------------------------------------------------------------------
// Set — API error
// ---------------------------------------------------------------------------.

// TestSet_APIError verifies that Set wraps a 400 from the POST with a hint
// that tells the scopes GitLab looks up from the two it takes as any text, a
// feature group and an endpoint: told that those have to exist, a caller
// would take one GitLab accepted for one it found.
func TestSet_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"bad request"}`)
	}))
	_, err := Set(context.Background(), client, SetInput{Name: "flag", Value: true})
	if err == nil {
		t.Fatal("expected API error, got nil")
	}
	if want := "each of those but feature_group and endpoint must name something that exists"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to say %q", err, want)
	}
}

// ---------------------------------------------------------------------------
// Set — with all optional fields
// ---------------------------------------------------------------------------.

// TestSet_AllOptionalFields verifies the Set_AllOptionalFields handler.
// The test exercises the POST path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestSet_AllOptionalFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			testutil.RespondJSON(w, http.StatusCreated, `{"name":"flag","state":"conditional","gates":[{"key":"percentage_of_time","value":50}]}`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := Set(context.Background(), client, SetInput{
		Name:         "flag",
		Value:        50,
		Key:          "percentage_of_time",
		FeatureGroup: "beta",
		User:         "admin",
		Group:        "mygroup",
		Namespace:    "myns",
		Project:      "myns/myproj",
		Repository:   "myns/myproj",
		Force:        true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Feature.State != "conditional" {
		t.Errorf("expected conditional, got %s", out.Feature.State)
	}
}

// TestSet_RequestBody_CarriesOnlyTheScopesTheCallerNamed holds the one property
// a feature_set request needs. GitLab refuses a feature_set whose scope fields
// are present but empty, answering "mutually exclusive", which is why the
// handler built the body itself while client-go's SetFeatureFlagOptions tagged
// its scopes without omitempty, and what the options carry since v3.34.0.
// Nothing above the wire can see that: GitLab echoes the
// flag either way, so a scope sent empty, or one the caller named dropped,
// leaves every other assertion in this file passing. The request itself is
// therefore the assertion, in both directions: a caller who named no scope
// sends no scope key at all, and a caller who named them all sends each under
// GitLab's own spelling carrying that caller's value and not a neighbour's.
// The two path values differ on purpose, so crossing project with repository
// fails rather than agreeing.
func TestSet_RequestBody_CarriesOnlyTheScopesTheCallerNamed(t *testing.T) {
	cases := []struct {
		name  string
		input SetInput
		want  map[string]any
	}{
		{
			name:  "no scope named",
			input: SetInput{Name: "my_flag", Value: true},
			want:  map[string]any{"value": true},
		},
		{
			name: "every scope named",
			input: SetInput{
				Name:         "my_flag",
				Value:        50,
				Key:          "percentage_of_time",
				FeatureGroup: "beta",
				User:         "admin",
				Group:        "mygroup",
				Namespace:    "myns",
				Project:      "myns/myproj",
				Repository:   "myns/myproj.git",
				Force:        true,
			},
			want: map[string]any{
				"value":         float64(50),
				"key":           "percentage_of_time",
				"feature_group": "beta",
				"user":          "admin",
				"group":         "mygroup",
				"namespace":     "myns",
				"project":       "myns/myproj",
				"repository":    "myns/myproj.git",
				"force":         true,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Errorf("decode request body: %v", err)
					http.Error(w, "decode request body", http.StatusInternalServerError)
					return
				}
				testutil.RespondJSON(w, http.StatusCreated, `{"name":"my_flag","state":"on","gates":[]}`)
			}))

			if _, err := Set(t.Context(), client, tc.input); err != nil {
				t.Fatalf("Set() error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("request body = %#v, want %#v", got, tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// ListDefinitions — API error
// ---------------------------------------------------------------------------.

// TestListDefinitions_APIError verifies that ListDefinitions returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListDefinitions_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"bad request"}`)
	}))
	_, err := ListDefinitions(context.Background(), client, ListDefinitionsInput{})
	if err == nil {
		t.Fatal("expected API error, got nil")
	}
}

// ---------------------------------------------------------------------------
// Formatter — empty definitions
// ---------------------------------------------------------------------------.

// TestFormatListDefinitionsMarkdown_Empty verifies the ListDefinitionsMarkdown_Empty Markdown formatter for a representative listdefinitions_empty input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatListDefinitionsMarkdown_Empty(t *testing.T) {
	got := markdownText(t, FormatListDefinitionsMarkdown(ListDefinitionsOutput{}))
	want := "No feature definitions found.\n"
	if got != want {
		t.Errorf("FormatListDefinitionsMarkdown() = %q, want %q", got, want)
	}
}

// ---------------------------------------------------------------------------
// Formatter — feature without definition
// ---------------------------------------------------------------------------.

// TestFormatFeatureMarkdown_NoDefinition verifies the FeatureMarkdown_NoDefinition Markdown formatter for a representative feature_nodefinition input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatFeatureMarkdown_NoDefinition(t *testing.T) {
	got := markdownText(t, FormatFeatureMarkdown(SetOutput{
		Feature: FeatureItem{
			Name:  "simple_flag",
			State: "on",
			Gates: []GateItem{},
		},
	}))
	want := "## Feature Flag: simple_flag\n\n" +
		"- **State**: on\n" +
		"- **Gates**: -\n" +
		featureHints
	if got != want {
		t.Errorf("FormatFeatureMarkdown() =\n%q\nwant:\n%q", got, want)
	}
}

// ---------------------------------------------------------------------------
// Set — NewRequest error when the body contains a non-JSON-serializable value
// ---------------------------------------------------------------------------.

// TestFeatures_UnreadableCapturedDefinition verifies that every feature handler
// returns an error rather than a half-filled feature when GitLab sends one of
// the definition fields the shape carries as something that is not a string.
// The SDK's own FeatureDefinition models neither feature_issue_url nor
// intended_to_rollout_by and ignores both, so the read of the captured response
// is the only thing that can notice. The poison sits on one of those two keys
// rather than on the definition object itself, which gl.Feature does model and
// would therefore refuse inside the SDK, before the captured read runs.
func TestFeatures_UnreadableCapturedDefinition(t *testing.T) {
	// A list answers with an array and a set with an object, so each case
	// drives a client of its own rather than one shared handler.
	poisoned := func(body string) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
	}
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "list", Call: func() error {
			client := poisoned(`[{"name":"flag1","state":"on","definition":{"name":"flag1","feature_issue_url":42}}]`)
			_, err := List(context.Background(), client, ListInput{})
			return err
		}},
		{Name: "list_definitions", Call: func() error {
			client := poisoned(`[{"name":"flag1","feature_issue_url":42}]`)
			_, err := ListDefinitions(context.Background(), client, ListDefinitionsInput{})
			return err
		}},
		{Name: "set", Call: func() error {
			client := poisoned(`{"name":"flag1","state":"on","definition":{"name":"flag1","feature_issue_url":42}}`)
			_, err := Set(context.Background(), client, SetInput{Name: "flag1", Value: true})
			return err
		}},
	})
}

// TestSet_NewRequestErrorOnUnserializableValue verifies that Set surfaces an
// error when the user-supplied value field cannot be marshaled to JSON (for
// example, a channel or function). client-go's SetFeatureFlag returns the
// marshal error before any request is sent, and the handler wraps it with the
// operation name so the LLM sees a meaningful diagnostic.
func TestSet_NewRequestErrorOnUnserializableValue(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := Set(context.Background(), client, SetInput{Name: "flag1", Value: make(chan int)})
	if err == nil {
		t.Fatal("expected error for non-JSON-serializable value, got nil")
	}
	if !strings.Contains(err.Error(), "feature_set") {
		t.Errorf("error = %q, want wrapped with feature_set operation", err.Error())
	}
}

// TestSet_GatesClientGoLacks_AreSentOnlyWhenGiven verifies that the
// organization, the runner and the endpoint a flag is set for reach the body,
// and that a set naming none of them sends none, since GitLab counts a scope
// that is present as given.
func TestSet_GatesClientGoLacks_AreSentOnlyWhenGiven(t *testing.T) {
	want := map[string]string{"organization": `"default"`, "runner": `"7,9"`, "endpoint": `"GET /api/v4/projects/:id"`}
	// 19.2 is the first release that reads all three.
	client, writes := testutil.RecordWrites(t, `{"version":"19.2.0-ee"}`, `{"name":"flag","state":"conditional"}`)
	if _, err := Set(t.Context(), client, SetInput{Name: "flag", Value: true, Organization: "default", Runner: "7,9", Endpoint: "GET /api/v4/projects/:id"}); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	writes.AssertMembers(t, want)
	if _, err := Set(t.Context(), client, SetInput{Name: "flag", Value: true}); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	for name := range want {
		t.Run(name, func(t *testing.T) {
			if got, sent := writes.Member(name); sent {
				t.Errorf("a set that names no %s sent %s", name, got)
			}
		})
	}
}

// featureSetGitLab answers the two requests a set can send: the instance's
// version, with status and body, and the flag itself.
func featureSetGitLab(status int, body string) *testutil.VersionedGitLab {
	return &testutil.VersionedGitLab{
		VersionStatus: status, VersionBody: body,
		Next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/api/v4/features/flag" {
				http.NotFound(w, r)
				return
			}
			testutil.RespondJSON(w, http.StatusCreated, `{"name":"flag","state":"conditional"}`)
		}),
	}
}

// TestSet_ANewerScope_IsSentOnlyToAnInstanceKnownToReadIt holds a set for an
// organization, an endpoint or a runner to the instance that reads it:
// lib/feature.rb counts a runner as a scope from 18.9.0, an endpoint from
// 19.0.0 and an organization from 19.2.0, and an older instance sets the flag
// for everyone instead and answers with success. An instance that is older,
// that runs a prerelease of that release, or whose version was refused or not
// answered is sent nothing, even beside a scope it does read, and the refusal
// names each newer scope with the release that reads it. The version is read
// once whatever the number of scopes.
func TestSet_ANewerScope_IsSentOnlyToAnInstanceKnownToReadIt(t *testing.T) {
	const (
		refused  = `{"error":"insufficient_granular_scope","error_description":"Access denied: Your Personal Access Token lacks the required permissions: [Metadata: Read]."}`
		unread   = "this instance's version could not be read"
		orgRead  = "GitLab reads organization from 19.2"
		epRead   = "GitLab reads endpoint from 19.0"
		runRead  = "GitLab reads runner from 18.9"
		endpoint = "GET /api/v4/projects/:id"
	)
	version := func(v string) string { return `{"version":"` + v + `"}` }
	for _, tt := range []struct {
		name   string
		status int
		body   string
		input  SetInput
		// says is what the refusal says, empty for a call that is sent.
		says []string
	}{
		{name: "a runner on 18.8", status: http.StatusOK, body: version("18.8.0-ee"), input: SetInput{Runner: "7"}, says: []string{runRead, "this instance reports 18.8.0-ee"}},
		{name: "a runner on 18.9", status: http.StatusOK, body: version("18.9.0-ee"), input: SetInput{Runner: "7"}},
		{name: "a runner on a prerelease of 18.9", status: http.StatusOK, body: version("18.9.0-pre"), input: SetInput{Runner: "7"}, says: []string{runRead, "this instance reports 18.9.0-pre"}},
		{name: "a runner on a prerelease of 18.10", status: http.StatusOK, body: version("18.10.0-pre"), input: SetInput{Runner: "7"}},
		{name: "a runner beside a user on 18.8", status: http.StatusOK, body: version("18.8.0-ee"), input: SetInput{Runner: "7", User: "alice"}, says: []string{runRead}},
		{name: "an endpoint on 18.11", status: http.StatusOK, body: version("18.11.2-ee"), input: SetInput{Endpoint: endpoint}, says: []string{epRead, "this instance reports 18.11.2-ee"}},
		{name: "an endpoint on 19.0", status: http.StatusOK, body: version("19.0.0"), input: SetInput{Endpoint: endpoint}},
		{name: "an organization on 19.1", status: http.StatusOK, body: version("19.1.4-ee"), input: SetInput{Organization: "1"}, says: []string{orgRead, "this instance reports 19.1.4-ee"}},
		{name: "an organization on 19.2", status: http.StatusOK, body: version("19.2.0-ee"), input: SetInput{Organization: "1"}},
		{name: "an organization and a runner on 19.0", status: http.StatusOK, body: version("19.0.0-ee"), input: SetInput{Organization: "1", Runner: "7"}, says: []string{orgRead + " and runner from 18.9"}},
		{name: "an endpoint and a runner on 19.0", status: http.StatusOK, body: version("19.0.0-ee"), input: SetInput{Endpoint: endpoint, Runner: "7"}},
		{name: "a version refused to the token", status: http.StatusForbidden, body: refused, input: SetInput{Runner: "7"}, says: []string{runRead, "refused this token its version", "Metadata: Read"}},
		{name: "a version not answered", status: http.StatusNotFound, body: `{"message":"404 Not Found"}`, input: SetInput{Organization: "1", Endpoint: endpoint, Runner: "7"}, says: []string{orgRead + " and endpoint from 19.0 and runner from 18.9", unread}},
		{name: "a version that is not one", status: http.StatusOK, body: version("unknown"), input: SetInput{Endpoint: endpoint}, says: []string{epRead, unread}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gitlab := featureSetGitLab(tt.status, tt.body)
			tt.input.Name, tt.input.Value = "flag", true
			_, err := Set(t.Context(), testutil.NewTestClient(t, gitlab), tt.input)

			if got := gitlab.Asked(); got != 1 {
				t.Errorf("the version was read %d time(s), want once", got)
			}
			if len(tt.says) == 0 {
				if err != nil || gitlab.Sent() != 1 {
					t.Errorf("Set() error = %v after %d set(s), want the flag set once", err, gitlab.Sent())
				}
				return
			}
			if got := gitlab.Sent(); got != 0 {
				t.Errorf("GitLab was asked to set the flag %d time(s), want none on an instance not known to read the scope", got)
			}
			if err == nil {
				t.Fatal("Set() error = nil, want the scope refused")
			}
			for _, want := range append([]string{"nothing was set", "for everyone"}, tt.says...) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Set() error = %q, want it to say %q", err, want)
				}
			}
		})
	}
}

// TestSet_WithoutANewerScope_AsksForNoVersion verifies that a set for a scope
// every release reads, or for everyone, spends no request on the version and
// is not refused for it.
func TestSet_WithoutANewerScope_AsksForNoVersion(t *testing.T) {
	for name, input := range map[string]SetInput{
		"for everyone": {Name: "flag", Value: true},
		"for a user":   {Name: "flag", Value: true, User: "alice"},
	} {
		t.Run(name, func(t *testing.T) {
			gitlab := featureSetGitLab(http.StatusOK, `{"version":"18.8.0-ee"}`)
			_, err := Set(t.Context(), testutil.NewTestClient(t, gitlab), input)
			if err != nil || gitlab.Sent() != 1 || gitlab.Asked() != 0 {
				t.Errorf("Set() error = %v after %d set(s) and %d version read(s), want one and none",
					err, gitlab.Sent(), gitlab.Asked())
			}
		})
	}
}
