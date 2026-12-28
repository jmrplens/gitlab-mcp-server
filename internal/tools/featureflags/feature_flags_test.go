// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// feature_flags_test.go contains unit tests for the feature flag MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package featureflags

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestUpdateFeatureFlag_EmptyDescription_ReachesTheBody holds a flag's
// description to an empty value removing it. The handler used to drop it and
// report success while GitLab kept the old one (issue 1306).
func TestUpdateFeatureFlag_EmptyDescription_ReachesTheBody(t *testing.T) {
	input, err := toolutil.UnmarshalParams[UpdateInput](map[string]any{"project_id": "42", "name": "ff", "description": ""})
	if err != nil {
		t.Fatalf("UnmarshalParams() error: %v", err)
	}
	client, recorder := testutil.RecordWrites(t, `{}`, `{"name":"ff"}`)
	if _, err = UpdateFeatureFlag(t.Context(), client, input); err != nil {
		t.Fatalf("UpdateFeatureFlag() error: %v", err)
	}
	recorder.AssertMembers(t, map[string]string{"description": `""`})
}

// featureFlagJSON identifies the feature flag JSON constant used by this package.
const featureFlagJSON = `{
	"name": "my-flag",
	"description": "Test feature flag",
	"active": true,
	"version": "new_version_flag",
	"created_at": "2026-01-01T00:00:00Z",
	"updated_at": "2026-01-02T00:00:00Z",
	"scopes": [],
	"strategies": [
		{
			"id": 1,
			"name": "gradualRolloutUserId",
			"parameters": {"percentage": "50", "groupId": "default", "stickiness": "default"},
			"scopes": [{"id": 10, "environment_scope": "production"}]
		}
	]
}`

// featureFlagListJSON identifies the feature flag list JSON constant used by this package.
const featureFlagListJSON = `[` + featureFlagJSON + `]`

// scopedFeatureFlagJSON is a feature flag with top-level scopes populated,
// exercising the Output.Scopes mapping (including a null entry that must be
// skipped) in convertFeatureFlag.
const scopedFeatureFlagJSON = `{
	"name": "scoped-flag",
	"description": "",
	"active": true,
	"version": "new_version_flag",
	"scopes": [{"id": 7, "environment_scope": "production"}, null],
	"strategies": []
}`

// -- List --.

// TestListFeatureFlags_Success verifies that ListFeatureFlags succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListFeatureFlags_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/projects/1/feature_flags", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, featureFlagListJSON, testutil.PaginationHeaders{
			Page: "1", NextPage: "", TotalPages: "1", PerPage: "20", Total: "1",
		})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListFeatureFlags(context.Background(), client, ListInput{
		ProjectID: "1",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.FeatureFlags) != 1 {
		t.Errorf("expected 1 flag, got %d", len(out.FeatureFlags))
	}
	if out.FeatureFlags[0].Name != "my-flag" {
		t.Errorf("expected name 'my-flag', got %q", out.FeatureFlags[0].Name)
	}
	if len(out.FeatureFlags[0].Strategies) != 1 {
		t.Errorf("expected 1 strategy, got %d", len(out.FeatureFlags[0].Strategies))
	}
}

// TestListFeatureFlags_SendsNoOrdering verifies that ListFeatureFlags sends
// neither order_by nor sort, which its route does not declare (issue 1670),
// and that top-level flag scopes are mapped onto the output with a null
// scope skipped.
func TestListFeatureFlags_SendsNoOrdering(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/projects/1/feature_flags", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("order_by") != "" || q.Get("sort") != "" {
			t.Errorf("order_by/sort = %q/%q, want neither: the route declares no ordering", q.Get("order_by"), q.Get("sort"))
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+scopedFeatureFlagJSON+`]`, testutil.PaginationHeaders{
			Page: "1", NextPage: "", TotalPages: "1", PerPage: "20", Total: "1",
		})
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListFeatureFlags(context.Background(), client, ListInput{
		ProjectID: "1",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.FeatureFlags) != 1 {
		t.Fatalf("expected 1 flag, got %d", len(out.FeatureFlags))
	}
	scopes := out.FeatureFlags[0].Scopes
	if len(scopes) != 1 {
		t.Fatalf("expected 1 scope (null skipped), got %d", len(scopes))
	}
	if scopes[0].ID != 7 || scopes[0].EnvironmentScope != "production" {
		t.Errorf("scope = %+v, want id=7 production", scopes[0])
	}
}

// TestListFeatureFlags_MissingProjectID verifies that ListFeatureFlags_MissingProjectID returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListFeatureFlags_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := ListFeatureFlags(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal("expected error for missing project_id")
	}
}

// -- Get --.

// TestGetFeatureFlag_Success verifies that GetFeatureFlag succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetFeatureFlag_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/projects/1/feature_flags/my-flag", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, featureFlagJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetFeatureFlag(context.Background(), client, GetInput{
		ProjectID: "1",
		Name:      "my-flag",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Name != "my-flag" {
		t.Errorf("expected name 'my-flag', got %q", out.Name)
	}
	if !out.Active {
		t.Error("expected active=true")
	}
	if out.Strategies[0].Parameters.Percentage != "50" {
		t.Errorf("expected percentage '50', got %q", out.Strategies[0].Parameters.Percentage)
	}
}

// TestGetFeatureFlag_MissingParams verifies that GetFeatureFlag_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetFeatureFlag_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := GetFeatureFlag(context.Background(), client, GetInput{})
	if err == nil {
		t.Fatal("expected error for missing params")
	}
	_, err = GetFeatureFlag(context.Background(), client, GetInput{ProjectID: "1"})
	if err == nil {
		t.Fatal("expected error for missing name")
	}
}

// -- Create --.

// TestCreateFeatureFlag_Success verifies that CreateFeatureFlag succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreateFeatureFlag_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/projects/1/feature_flags", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, featureFlagJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := CreateFeatureFlag(context.Background(), client, CreateInput{
		ProjectID:   "1",
		Name:        "my-flag",
		Description: "Test feature flag",
		Version:     "new_version_flag",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Name != "my-flag" {
		t.Errorf("expected name 'my-flag', got %q", out.Name)
	}
}

// TestCreateFeatureFlag_WithStrategies verifies the CreateFeatureFlag_WithStrategies handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreateFeatureFlag_WithStrategies(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/projects/1/feature_flags", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, featureFlagJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := CreateFeatureFlag(context.Background(), client, CreateInput{
		ProjectID: "1",
		Name:      "my-flag",
		Strategies: []CreateStrategyInput{
			{
				Name:       "gradualRolloutUserId",
				Parameters: &StrategyParameterInput{Percentage: "50"},
				Scopes:     []CreateScopeInput{{EnvironmentScope: "production"}},
			},
		},
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Name != "my-flag" {
		t.Errorf("expected name 'my-flag', got %q", out.Name)
	}
}

// TestCreateFeatureFlag_MissingParams verifies that CreateFeatureFlag_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreateFeatureFlag_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := CreateFeatureFlag(context.Background(), client, CreateInput{})
	if err == nil {
		t.Fatal("expected error for missing params")
	}
	_, err = CreateFeatureFlag(context.Background(), client, CreateInput{ProjectID: "1"})
	if err == nil {
		t.Fatal("expected error for missing name")
	}
}

// TestCreateFeatureFlag_InvalidStrategyRejected verifies that CreateFeatureFlag
// rejects a strategy that is neither a valid removal (_destroy with an id)
// nor a valid addition (a name) before any HTTP request is sent. This
// exercises the validateCreateStrategies error-propagation branch in
// CreateFeatureFlag; if that branch regressed to swallow the validation
// error, a malformed strategy would reach the GitLab API and either fail
// with a confusing 400 or, worse, silently create a flag with unexpected
// strategy data.
func TestCreateFeatureFlag_InvalidStrategyRejected(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("request sent despite an invalid strategy")
		testutil.RespondJSON(w, http.StatusCreated, featureFlagJSON)
	})
	client := testutil.NewTestClient(t, handler)

	_, err := CreateFeatureFlag(context.Background(), client, CreateInput{
		ProjectID:  "1",
		Name:       "my-flag",
		Strategies: []CreateStrategyInput{{}}, // no name
	})
	if err == nil {
		t.Fatal("expected error for invalid strategy, got nil")
	}
	if !strings.Contains(err.Error(), "name is required") {
		t.Errorf("error = %v, want it to mention 'name is required'", err)
	}
}

// -- Update --.

// TestUpdateFeatureFlag_Success verifies that UpdateFeatureFlag succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdateFeatureFlag_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v4/projects/1/feature_flags/my-flag", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, featureFlagJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := UpdateFeatureFlag(context.Background(), client, UpdateInput{
		ProjectID:   "1",
		Name:        "my-flag",
		Description: new("Updated desc"),
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Name != "my-flag" {
		t.Errorf("expected name 'my-flag', got %q", out.Name)
	}
}

// TestUpdateFeatureFlag_MissingParams verifies that UpdateFeatureFlag_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdateFeatureFlag_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	_, err := UpdateFeatureFlag(context.Background(), client, UpdateInput{})
	if err == nil {
		t.Fatal("expected error for missing params")
	}
	_, err = UpdateFeatureFlag(context.Background(), client, UpdateInput{ProjectID: "1"})
	if err == nil {
		t.Fatal("expected error for missing name")
	}
}

// -- Delete --.

// TestDeleteFeatureFlag_Success verifies that DeleteFeatureFlag succeeds when the GitLab API returns a valid response.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestDeleteFeatureFlag_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v4/projects/1/feature_flags/my-flag", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)

	err := DeleteFeatureFlag(context.Background(), client, DeleteInput{
		ProjectID: "1",
		Name:      "my-flag",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestDeleteFeatureFlag_MissingParams verifies that DeleteFeatureFlag_MissingParams returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteFeatureFlag_MissingParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	err := DeleteFeatureFlag(context.Background(), client, DeleteInput{})
	if err == nil {
		t.Fatal("expected error for missing params")
	}
	err = DeleteFeatureFlag(context.Background(), client, DeleteInput{ProjectID: "1"})
	if err == nil {
		t.Fatal("expected error for missing name")
	}
}

// -- Formatters --.

// The Markdown formatters are asserted whole in markdown_test.go.

// ---------- Tests consolidated from coverage_test.go ----------.

// errExpectedAPI identifies the err expected API constant used by this package.
const errExpectedAPI = "expected API error, got nil"

// fmtUnexpErr identifies the fmt unexp err constant used by this package.
const fmtUnexpErr = "unexpected error: %v"

// covFeatureFlagJSON is a minimal feature flag JSON for coverage tests.
const covFeatureFlagJSON = `{
	"name": "cov-flag",
	"description": "coverage flag",
	"active": true,
	"version": "new_version_flag",
	"created_at": "2026-01-01T00:00:00Z",
	"updated_at": "2026-01-02T00:00:00Z",
	"strategies": [
		{
			"id": 1,
			"name": "default",
			"parameters": {"percentage": "100"},
			"scopes": [{"id": 10, "environment_scope": "production"}]
		}
	]
}`

// ---------------------------------------------------------------------------
// ListFeatureFlags — API error, scope param
// ---------------------------------------------------------------------------.

// TestListFeatureFlags_APIError verifies that ListFeatureFlags returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListFeatureFlags_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := ListFeatureFlags(context.Background(), client, ListInput{ProjectID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestListFeatureFlags_Forbidden verifies the ListFeatureFlags_Forbidden handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListFeatureFlags_Forbidden(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"forbidden"}`)
	}))
	_, err := ListFeatureFlags(context.Background(), client, ListInput{ProjectID: "1"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if !strings.Contains(err.Error(), "requires the Developer role or higher and feature flags turned on for the project") {
		t.Fatalf("error = %v, want the role and the project's switch", err)
	}
}

// TestFeatureFlagHandlers_Forbidden_NameTheDeveloperRoleAndNoTier holds every
// refused feature flag call to one role and no license: GitLab grants reading,
// creating, updating and deleting a flag to the Developer role on every tier.
func TestFeatureFlagHandlers_Forbidden_NameTheDeveloperRoleAndNoTier(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	tests := map[string]func() error{
		"list": func() error {
			_, err := ListFeatureFlags(t.Context(), client, ListInput{ProjectID: "1"})
			return err
		},
		"create": func() error {
			_, err := CreateFeatureFlag(t.Context(), client, CreateInput{ProjectID: "1", Name: "x"})
			return err
		},
		"update": func() error {
			_, err := UpdateFeatureFlag(t.Context(), client, UpdateInput{ProjectID: "1", Name: "x"})
			return err
		},
		"delete": func() error {
			return DeleteFeatureFlag(t.Context(), client, DeleteInput{ProjectID: "1", Name: "x"})
		},
	}
	for name, call := range tests {
		t.Run(name, func(t *testing.T) {
			err := call()
			if err == nil {
				t.Fatal("error = nil, want the refusal")
			}
			// What comes before the suggestion is the shared reading of a 403,
			// which names Maintainer and Owner for every action.
			_, hint, _ := strings.Cut(err.Error(), "Suggestion: ")
			if !strings.Contains(hint, "the Developer role or higher") {
				t.Fatalf("hint = %q, want one naming the Developer role", hint)
			}
			for _, wrong := range []string{"Premium", "Ultimate", "Maintainer"} {
				if strings.Contains(hint, wrong) {
					t.Errorf("hint = %q, want it not to name %s", hint, wrong)
				}
			}
		})
	}
}

// TestListFeatureFlags_WithScope verifies the ListFeatureFlags_WithScope handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListFeatureFlags_WithScope(t *testing.T) {
	handler := http.NewServeMux()
	handler.HandleFunc("GET /api/v4/projects/1/feature_flags", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("scope") != "enabled" {
			t.Errorf("expected scope=enabled, got %q", r.URL.Query().Get("scope"))
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[`+covFeatureFlagJSON+`]`, testutil.PaginationHeaders{
			Page: "1", NextPage: "", TotalPages: "1", PerPage: "20", Total: "1",
		})
	})
	client := testutil.NewTestClient(t, handler)

	out, err := ListFeatureFlags(context.Background(), client, ListInput{
		ProjectID: "1",
		Scope:     "enabled",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.FeatureFlags) != 1 {
		t.Errorf("expected 1 flag, got %d", len(out.FeatureFlags))
	}
}

// ---------------------------------------------------------------------------
// GetFeatureFlag — API error
// ---------------------------------------------------------------------------.

// TestGetFeatureFlag_APIError verifies that GetFeatureFlag returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetFeatureFlag_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := GetFeatureFlag(context.Background(), client, GetInput{ProjectID: "1", Name: "x"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// CreateFeatureFlag — API error, Active param
// ---------------------------------------------------------------------------.

// TestCreateFeatureFlag_APIError verifies that CreateFeatureFlag returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreateFeatureFlag_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := CreateFeatureFlag(context.Background(), client, CreateInput{ProjectID: "1", Name: "x"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCreateFeatureFlag_ErrorBranches verifies that CreateFeatureFlagBranches returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestCreateFeatureFlag_ErrorBranches(t *testing.T) {
	testCases := []struct {
		name       string
		statusCode int
		wantText   string
	}{
		{name: "forbidden", statusCode: http.StatusForbidden, wantText: "creating feature flags requires the Developer role or higher"},
		{name: "generic", statusCode: http.StatusUnprocessableEntity, wantText: "feature_flag_create"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, testCase.statusCode, `{"message":"failed"}`)
			}))
			_, err := CreateFeatureFlag(context.Background(), client, CreateInput{ProjectID: "1", Name: "x"})
			if err == nil {
				t.Fatal(errExpectedAPI)
			}
			if !strings.Contains(err.Error(), testCase.wantText) {
				t.Fatalf("error = %v, want %q", err, testCase.wantText)
			}
		})
	}
}

// TestCreateFeatureFlag_WithActive verifies the CreateFeatureFlag_WithActive handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCreateFeatureFlag_WithActive(t *testing.T) {
	handler := http.NewServeMux()
	handler.HandleFunc("POST /api/v4/projects/1/feature_flags", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, covFeatureFlagJSON)
	})
	client := testutil.NewTestClient(t, handler)

	active := true
	out, err := CreateFeatureFlag(context.Background(), client, CreateInput{
		ProjectID: "1",
		Name:      "cov-flag",
		Active:    &active,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Name != "cov-flag" {
		t.Errorf("expected name 'cov-flag', got %q", out.Name)
	}
}

// ---------------------------------------------------------------------------
// UpdateFeatureFlag — API error, NewName, Active, Strategies, invalid strategies
// ---------------------------------------------------------------------------.

// TestUpdateFeatureFlag_APIError verifies that UpdateFeatureFlag returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestUpdateFeatureFlag_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	_, err := UpdateFeatureFlag(context.Background(), client, UpdateInput{ProjectID: "1", Name: "x"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestUpdateFeatureFlag_Forbidden verifies the UpdateFeatureFlag_Forbidden handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdateFeatureFlag_Forbidden(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"forbidden"}`)
	}))
	_, err := UpdateFeatureFlag(context.Background(), client, UpdateInput{ProjectID: "1", Name: "x"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
	if !strings.Contains(err.Error(), "updating feature flags requires the Developer role or higher") {
		t.Fatalf("error = %v, want role hint", err)
	}
}

// TestUpdateFeatureFlag_AllOptionalFields verifies the UpdateFeatureFlag_AllOptionalFields handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestUpdateFeatureFlag_AllOptionalFields(t *testing.T) {
	handler := http.NewServeMux()
	handler.HandleFunc("PUT /api/v4/projects/1/feature_flags/cov-flag", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covFeatureFlagJSON)
	})
	client := testutil.NewTestClient(t, handler)

	active := false
	out, err := UpdateFeatureFlag(context.Background(), client, UpdateInput{
		ProjectID:   "1",
		Name:        "cov-flag",
		NewName:     "cov-flag-renamed",
		Description: new("updated desc"),
		Active:      &active,
		Strategies: []UpdateStrategyInput{
			{
				ID:         1,
				Name:       "default",
				Parameters: &StrategyParameterInput{Percentage: "100"},
				Scopes:     []UpdateScopeInput{{EnvironmentScope: "staging"}},
			},
		},
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Name != "cov-flag" {
		t.Errorf("expected name 'cov-flag', got %q", out.Name)
	}
}

// ---------------------------------------------------------------------------
// DeleteFeatureFlag — API error
// ---------------------------------------------------------------------------.

// TestDeleteFeatureFlag_APIError verifies that DeleteFeatureFlag returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestDeleteFeatureFlag_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":msgBadRequest}`)
	}))
	err := DeleteFeatureFlag(context.Background(), client, DeleteInput{ProjectID: "1", Name: "x"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// ---------------------------------------------------------------------------
// formatParameters — all parameter branches
// ---------------------------------------------------------------------------.

// TestFormatParameters_AllFields verifies the Parameters_AllFields Markdown formatter for a representative parameters_allfields input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatParameters_AllFields(t *testing.T) {
	p := &StrategyParameterOutput{
		Percentage: "50",
		GroupID:    "g1",
		UserIDs:    "1,2,3",
		Rollout:    "random",
		Stickiness: "default",
	}
	result := formatParameters(p)
	for _, want := range []string{"percentage=50", "groupId=g1", "userIds=1,2,3", "rollout=random", "stickiness=default"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(result, want) {
				t.Errorf("formatParameters missing %q in %q", want, result)
			}
		})
	}
}

// TestFormatParameters_Nil verifies the Parameters_Nil Markdown formatter for a representative parameters_nil input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatParameters_Nil(t *testing.T) {
	if got := formatParameters(nil); got != "-" {
		t.Errorf("expected '-', got %q", got)
	}
}

// TestFormatParameters_Empty verifies the Parameters_Empty Markdown formatter for a representative parameters_empty input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatParameters_Empty(t *testing.T) {
	if got := formatParameters(&StrategyParameterOutput{}); got != "-" {
		t.Errorf("expected '-' for empty params, got %q", got)
	}
}

// ---------------------------------------------------------------------------
// formatScopes — empty and multiple scopes
// ---------------------------------------------------------------------------.

// TestFormatScopes_Empty verifies the Scopes_Empty Markdown formatter for a representative scopes_empty input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatScopes_Empty(t *testing.T) {
	if got := formatScopes(nil); got != "-" {
		t.Errorf("expected '-', got %q", got)
	}
}

// TestFormatScopes_Multiple verifies the Scopes_Multiple Markdown formatter for a representative scopes_multiple input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the rendered Markdown contains the expected section headings and content.
func TestFormatScopes_Multiple(t *testing.T) {
	scopes := []ScopeOutput{
		{ID: 1, EnvironmentScope: "production"},
		{ID: 2, EnvironmentScope: "staging"},
	}
	got := formatScopes(scopes)
	if !strings.Contains(got, "production") || !strings.Contains(got, "staging") {
		t.Errorf("expected both scopes, got %q", got)
	}
}

// ---------------------------------------------------------------------------
// FormatFeatureFlagMarkdown — no strategies, no dates
// ---------------------------------------------------------------------------.

// ---------------------------------------------------------------------------
// ActionSpecs metadata
// ---------------------------------------------------------------------------.

// TestActionSpecs_Metadata validates the Metadata route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	specs := ActionSpecs(client)
	byTool := featureFlagSpecsByTool(t, specs)

	if len(specs) != 7 {
		t.Fatalf("len(ActionSpecs) = %d, want 7", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "featureflags" {
			t.Fatalf("OwnerPackage for %s = %q, want featureflags", spec.Name, spec.OwnerPackage)
		}
	}
}

// ---------------------------------------------------------------------------
// ---------------------------------------------------------------------------.

// ---------------------------------------------------------------------------
// ActionSpecs route coverage for all 5 tools
// ---------------------------------------------------------------------------.

// TestActionSpecs_CallAllRoutes validates the CallAllRoutes route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	byTool := covNewFeatureFlagSpecsByTool(t)

	tools := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"list", "gitlab_feature_flag_list", map[string]any{"project_id": "1"}},
		{"get", "gitlab_feature_flag_get", map[string]any{"project_id": "1", "name": "cov-flag"}},
		{"create", "gitlab_feature_flag_create", map[string]any{"project_id": "1", "name": "new-flag"}},
		{"update", "gitlab_feature_flag_update", map[string]any{"project_id": "1", "name": "cov-flag", "description": "upd"}},
		{"delete", "gitlab_feature_flag_delete", map[string]any{"project_id": "1", "name": "cov-flag"}},
		{"settings get", "gitlab_feature_flag_settings_get", map[string]any{"project_id": "1"}},
		{"settings update", "gitlab_feature_flag_settings_update", map[string]any{"project_id": "1", "minimum_role": "maintainer"}},
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			result, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.tool, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.tool)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Helper: ActionSpec route factory
// ---------------------------------------------------------------------------.

// covNewFeatureFlagSpecsByTool supports cov new feature flag specs by tool assertions in featureflags tests.
func covNewFeatureFlagSpecsByTool(t *testing.T) map[string]toolutil.ActionSpec {
	t.Helper()

	handler := http.NewServeMux()

	handler.HandleFunc("GET /api/v4/projects/1/feature_flags", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+covFeatureFlagJSON+`]`)
	})
	handler.HandleFunc("GET /api/v4/projects/1/feature_flags/cov-flag", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covFeatureFlagJSON)
	})
	handler.HandleFunc("POST /api/v4/projects/1/feature_flags", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, covFeatureFlagJSON)
	})
	handler.HandleFunc("PUT /api/v4/projects/1/feature_flags/cov-flag", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covFeatureFlagJSON)
	})
	handler.HandleFunc("DELETE /api/v4/projects/1/feature_flags/cov-flag", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("GET /api/v4/projects/1/feature_flags_settings", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"minimum_role":"developer"}`)
	})
	handler.HandleFunc("PUT /api/v4/projects/1/feature_flags_settings", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"minimum_role":"maintainer"}`)
	})

	client := testutil.NewTestClient(t, handler)
	return featureFlagSpecsByTool(t, ActionSpecs(client))
}

// TestActionSpecs_FeatureFlagGetRoute validates the FeatureFlagGetRoute route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_FeatureFlagGetRoute(t *testing.T) {
	const respJSON = `{"name":"experimental_ui","description":"","active":true,"version":"new_version_flag"}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v4/projects/42/feature_flags/experimental_ui") {
			testutil.RespondJSON(w, http.StatusOK, respJSON)
			return
		}
		http.NotFound(w, r)
	})
	client := testutil.NewTestClient(t, handler)
	byTool := featureFlagSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_feature_flag_get"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "name": "experimental_ui"})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	out, ok := result.(Output)
	if !ok {
		t.Fatalf("result type = %T, want Output", result)
	}
	if out.Name != "experimental_ui" || !out.Active {
		t.Fatalf("feature flag output = %#v, want active experimental_ui", out)
	}
}

// TestFeatureFlagActionSpecs_Metadata verifies that every feature-flag action
// spec carries non-generic R-META discovery metadata: a specific Usage (not the
// generic placeholder), at least two natural-language aliases distinct from the
// individual tool name, RelatedActions, and a "Returns: … See also: …"
// individual-tool description.
// It asserts these fields on all five projected specs.
func TestFeatureFlagActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	byTool := featureFlagSpecsByTool(t, ActionSpecs(client))

	wantTools := []string{
		"gitlab_feature_flag_list",
		"gitlab_feature_flag_get",
		"gitlab_feature_flag_create",
		"gitlab_feature_flag_update",
		"gitlab_feature_flag_delete",
		"gitlab_feature_flag_settings_get",
		"gitlab_feature_flag_settings_update",
	}
	for _, tool := range wantTools {
		t.Run(tool, func(t *testing.T) {
			spec, ok := byTool[tool]
			if !ok {
				t.Fatalf("missing spec for %s", tool)
			}
			if spec.Usage == "" || strings.Contains(spec.Usage, "Use to execute featureflags domain action") {
				t.Errorf("%s: generic or empty Usage: %q", tool, spec.Usage)
			}
			nlAliases := 0
			for _, a := range spec.Aliases {
				if a != tool {
					nlAliases++
				}
			}
			if nlAliases < 2 {
				t.Errorf("%s: expected >=2 natural-language aliases, got %v", tool, spec.Aliases)
			}
			if len(spec.RelatedActions) == 0 {
				t.Errorf("%s: missing RelatedActions", tool)
			}
			desc := spec.IndividualTool.Description
			if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, "See also:") {
				t.Errorf("%s: description missing Returns:/See also:: %q", tool, desc)
			}
		})
	}
}

// TestDecorateFeatureFlagMeta_UnknownTool verifies that decorateFeatureFlagMeta
// leaves options untouched for a tool name absent from featureFlagActionMeta.
// It asserts the generic placeholder Usage survives the no-op path.
func TestDecorateFeatureFlagMeta_UnknownTool(t *testing.T) {
	options := featureFlagOptions("gitlab_feature_flag_unknown")
	decorateFeatureFlagMeta(&options, "gitlab_feature_flag_unknown")
	if options.Usage != "Use to execute featureflags domain action." {
		t.Errorf("expected generic Usage to survive, got %q", options.Usage)
	}
}

// featureFlagSpecsByTool supports feature flag specs by tool assertions in featureflags tests.
func featureFlagSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}

// TestUpdate_StrategyUserListAndDestroy verifies the strategy fields added in
// client-go v2.55.1: user_list_id targets a feature flag user list, _destroy
// removes an existing strategy during an update, and the returned user_list is
// surfaced in the output.
func TestUpdateFeatureFlag_StrategyUserListAndDestroy_RoundTrip(t *testing.T) {
	var gotBody string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("method = %s, want PUT", r.Method)
		}
		if !strings.HasSuffix(r.URL.Path, "/projects/1/feature_flags/flag") {
			t.Errorf("path = %s, want the feature flag update endpoint", r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
			http.Error(w, "read body", http.StatusInternalServerError)
			return
		}
		gotBody = string(body)
		testutil.RespondJSON(w, http.StatusOK, `{"name":"flag","description":"","active":true,"version":"new_version_flag","strategies":[{"id":7,"name":"gitlabUserList","user_list":{"id":3,"iid":1,"project_id":9,"name":"beta testers","user_xids":"u1,u2"},"scopes":[]}]}`)
	})
	client := testutil.NewTestClient(t, handler)

	userListID := int64(3)
	destroy := true
	out, err := UpdateFeatureFlag(t.Context(), client, UpdateInput{
		ProjectID: "1",
		Name:      "flag",
		Strategies: []UpdateStrategyInput{
			{Name: "gitlabUserList", UserListID: &userListID},
			{ID: 42, Destroy: &destroy},
		},
	})
	if err != nil {
		t.Fatalf("UpdateFeatureFlag() error = %v", err)
	}
	if !strings.Contains(gotBody, `"user_list_id":3`) {
		t.Errorf("request body missing user_list_id: %s", gotBody)
	}
	if !strings.Contains(gotBody, `"_destroy":true`) {
		t.Errorf("request body missing _destroy: %s", gotBody)
	}
	if len(out.Strategies) != 1 || out.Strategies[0].UserList == nil {
		t.Fatalf("output strategy user_list not surfaced: %+v", out.Strategies)
	}
	if out.Strategies[0].UserList.Name != "beta testers" {
		t.Errorf("user list name = %q, want 'beta testers'", out.Strategies[0].UserList.Name)
	}
}

// TestUpdateFeatureFlag_DestroyOnlyStrategyOmitsName verifies that removing a
// strategy sends only its id and _destroy. Sending "name":"" alongside them
// fails the GitLab update schema, so the name must be omitted rather than
// serialized empty.
func TestUpdateFeatureFlag_DestroyOnlyStrategyOmitsName(t *testing.T) {
	var gotBody string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
			http.Error(w, "read body", http.StatusInternalServerError)
			return
		}
		gotBody = string(body)
		testutil.RespondJSON(w, http.StatusOK, `{"name":"flag","description":"","active":true,"version":"new_version_flag","strategies":[]}`)
	})
	client := testutil.NewTestClient(t, handler)

	destroy := true
	if _, err := UpdateFeatureFlag(t.Context(), client, UpdateInput{
		ProjectID:  "1",
		Name:       "flag",
		Strategies: []UpdateStrategyInput{{ID: 42, Destroy: &destroy}},
	}); err != nil {
		t.Fatalf("UpdateFeatureFlag() error = %v", err)
	}
	if strings.Contains(gotBody, `"name"`) && strings.Contains(gotBody, `"name":""`) {
		t.Errorf("destroy-only strategy serialized an empty name: %s", gotBody)
	}
	if !strings.Contains(gotBody, `"id":42`) || !strings.Contains(gotBody, `"_destroy":true`) {
		t.Errorf("destroy-only strategy lost its id or _destroy: %s", gotBody)
	}
}

// TestUpdateFeatureFlag_ScopeRemoval_SendsScopeIDAndDestroy verifies that a
// scope addressed by id travels as GitLab's documented strategies:scopes:id
// and strategies:scopes:_destroy pair, and that a scope carrying no
// environment name does not serialize an empty one. Those two fields are
// reachable only through the update shape: the create shape has no scope
// identity, so a converter that reused it would silently drop the removal.
func TestUpdateFeatureFlag_ScopeRemoval_SendsScopeIDAndDestroy(t *testing.T) {
	var gotBody string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading request body: %v", err)
		}
		gotBody = string(body)
		testutil.RespondJSON(w, http.StatusOK, `{"name":"flag","description":"","active":true,"version":"new_version_flag","strategies":[]}`)
	})
	client := testutil.NewTestClient(t, handler)

	scopeID := int64(40)
	destroy := true
	if _, err := UpdateFeatureFlag(t.Context(), client, UpdateInput{
		ProjectID: "1",
		Name:      "flag",
		Strategies: []UpdateStrategyInput{
			{ID: 7, Name: "default", Scopes: []UpdateScopeInput{{ID: &scopeID, Destroy: &destroy}}},
		},
	}); err != nil {
		t.Fatalf("UpdateFeatureFlag() error = %v", err)
	}
	for _, want := range []string{`"id":40`, `"_destroy":true`} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(gotBody, want) {
				t.Errorf("request body missing %s: %s", want, gotBody)
			}
		})
	}
	if strings.Contains(gotBody, `"environment_scope":""`) {
		t.Errorf("scope removal serialized an empty environment_scope: %s", gotBody)
	}
}

// TestUpdateFeatureFlag_InvalidStrategyCombinationsRejected verifies the two
// combinations GitLab cannot act on are caught before the request: a removal
// without the strategy id, and a non-removal without a name.
func TestUpdateFeatureFlag_InvalidStrategyCombinationsRejected(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("request sent despite an invalid strategy")
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	client := testutil.NewTestClient(t, handler)
	destroy := true

	zero := int64(0)
	tests := []struct {
		name     string
		strategy UpdateStrategyInput
		want     string
	}{
		{"destroy without id", UpdateStrategyInput{Destroy: &destroy}, "_destroy requires the id"},
		{"no name and no destroy", UpdateStrategyInput{}, "name is required"},
		{
			"scope destroy without id",
			UpdateStrategyInput{Name: "default", Scopes: []UpdateScopeInput{{Destroy: &destroy}}},
			"scopes[0]: _destroy requires the id",
		},
		{
			"scope destroy with a zero id",
			UpdateStrategyInput{Name: "default", Scopes: []UpdateScopeInput{{ID: &zero, Destroy: &destroy}}},
			"scopes[0]: _destroy requires the id",
		},
		{
			"scope with neither id nor environment",
			UpdateStrategyInput{Name: "default", Scopes: []UpdateScopeInput{{}}},
			"scopes[0]: environment_scope is required",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := UpdateFeatureFlag(t.Context(), client, UpdateInput{
				ProjectID:  "1",
				Name:       "flag",
				Strategies: []UpdateStrategyInput{tt.strategy},
			})
			if err == nil {
				t.Fatal("invalid strategy was accepted")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

// captureFeatureFlagBody answers one feature flag request with resp and hands
// back the body the handler put on the wire. Every assertion below is about
// the request rather than the response, because the response is the mock's own
// fixture: a handler that dropped a field, or invented one, returns exactly
// the same output either way.
func captureFeatureFlagBody(t *testing.T, status int, resp string, got *string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(w, "read body", http.StatusInternalServerError)
			return
		}
		*got = string(body)
		testutil.RespondJSON(w, status, resp)
	})
}

// assertFeatureFlagBody holds one captured request body to the fragments it
// must carry and the ones it must not.
func assertFeatureFlagBody(t *testing.T, body string, want, absent []string) {
	t.Helper()
	for _, fragment := range want {
		if !strings.Contains(body, fragment) {
			t.Errorf("request body missing %s: %s", fragment, body)
		}
	}
	for _, fragment := range absent {
		if strings.Contains(body, fragment) {
			t.Errorf("request body carries %s the caller never asked for: %s", fragment, body)
		}
	}
}

// TestCreateFeatureFlag_OptionalFields_TravelAsGiven verifies that each
// optional create field reaches GitLab exactly when the caller supplied it.
// Every one of those fields sits behind a presence guard, and nothing else in
// this package reads the create body, so each guard could be inverted — a
// description sent only when none was given, an `active` dropped whenever it
// was set — and the handler would still return the fixture the mock answers
// with. The absent cases are the other half of the same property: an empty
// `strategies` or `scopes` array is not the same request as one that names
// neither, since GitLab reads an array that is present as the full replacement
// set.
func TestCreateFeatureFlag_OptionalFields_TravelAsGiven(t *testing.T) {
	active := true
	tests := []struct {
		name   string
		input  CreateInput
		want   []string
		absent []string
	}{
		{
			name: "description version and active",
			input: CreateInput{
				ProjectID:   "1",
				Name:        "my-flag",
				Description: "Test feature flag",
				Version:     "new_version_flag",
				Active:      &active,
			},
			want: []string{`"description":"Test feature flag"`, `"version":"new_version_flag"`, `"active":true`},
		},
		{
			name:   "no optional field is invented",
			input:  CreateInput{ProjectID: "1", Name: "my-flag"},
			want:   []string{`"name":"my-flag"`},
			absent: []string{`"description"`, `"version"`, `"active"`, `"strategies"`},
		},
		{
			name: "a strategy scope travels",
			input: CreateInput{ProjectID: "1", Name: "my-flag", Strategies: []CreateStrategyInput{
				{Name: "default", Scopes: []CreateScopeInput{{EnvironmentScope: "production"}}},
			}},
			want: []string{`"environment_scope":"production"`},
		},
		{
			name: "a strategy without scopes sends no scopes array",
			input: CreateInput{ProjectID: "1", Name: "my-flag", Strategies: []CreateStrategyInput{
				{Name: "default"},
			}},
			want:   []string{`"name":"default"`},
			absent: []string{`"scopes"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotBody string
			client := testutil.NewTestClient(t, captureFeatureFlagBody(t, http.StatusCreated, featureFlagJSON, &gotBody))
			if _, err := CreateFeatureFlag(t.Context(), client, tt.input); err != nil {
				t.Fatalf("CreateFeatureFlag() error = %v", err)
			}
			assertFeatureFlagBody(t, gotBody, tt.want, tt.absent)
		})
	}
}

// TestUpdateFeatureFlag_OptionalFields_TravelAsGiven asks the same question of
// the update body. It matters more here than on create: an update replaces
// what it names, so a `strategies` array that appears because the caller named
// none would ask GitLab to remove every strategy the flag has, and an `active`
// that vanishes because the caller did set it leaves the flag switched the way
// it was.
func TestUpdateFeatureFlag_OptionalFields_TravelAsGiven(t *testing.T) {
	inactive := false
	tests := []struct {
		name   string
		input  UpdateInput
		want   []string
		absent []string
	}{
		{
			name: "description and active",
			input: UpdateInput{
				ProjectID:   "1",
				Name:        "my-flag",
				Description: new("updated desc"),
				Active:      &inactive,
			},
			want: []string{`"description":"updated desc"`, `"active":false`},
		},
		{
			name:   "no optional field is invented",
			input:  UpdateInput{ProjectID: "1", Name: "my-flag", NewName: "renamed"},
			want:   []string{`"name":"renamed"`},
			absent: []string{`"description"`, `"active"`, `"strategies"`},
		},
		{
			name: "a strategy without scopes sends no scopes array",
			input: UpdateInput{ProjectID: "1", Name: "my-flag", Strategies: []UpdateStrategyInput{
				{ID: 7, Name: "default"},
			}},
			want:   []string{`"id":7`, `"name":"default"`},
			absent: []string{`"scopes"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotBody string
			client := testutil.NewTestClient(t, captureFeatureFlagBody(t, http.StatusOK, featureFlagJSON, &gotBody))
			if _, err := UpdateFeatureFlag(t.Context(), client, tt.input); err != nil {
				t.Fatalf("UpdateFeatureFlag() error = %v", err)
			}
			assertFeatureFlagBody(t, gotBody, tt.want, tt.absent)
		})
	}
}

// TestUpdateFeatureFlag_ExplicitDestroyFalse_IsNotARemoval verifies that
// `_destroy: false` is read as "keep this" rather than as a removal. Neither
// the strategy nor the scope here carries an id, so were the flag read as a
// removal both would be refused for not naming what they remove — which is
// what makes this the sharp test of the two `*Destroy` dereferences, the only
// place either is ever evaluated false.
func TestUpdateFeatureFlag_ExplicitDestroyFalse_IsNotARemoval(t *testing.T) {
	keep := false
	var gotBody string
	client := testutil.NewTestClient(t, captureFeatureFlagBody(t, http.StatusOK, featureFlagJSON, &gotBody))

	if _, err := UpdateFeatureFlag(t.Context(), client, UpdateInput{
		ProjectID: "1",
		Name:      "my-flag",
		Strategies: []UpdateStrategyInput{{
			Name:    "default",
			Destroy: &keep,
			Scopes:  []UpdateScopeInput{{EnvironmentScope: "staging", Destroy: &keep}},
		}},
	}); err != nil {
		t.Fatalf("UpdateFeatureFlag() rejected an explicit _destroy:false: %v", err)
	}
	assertFeatureFlagBody(t, gotBody, []string{`"name":"default"`, `"environment_scope":"staging"`}, nil)
}

// TestUpdateFeatureFlag_ScopeAddressedByIDAlone_IsAccepted verifies that a
// scope naming only its id is a valid entry. GitLab addresses an existing
// scope that way when the strategy around it is being rewritten, so refusing
// it would make the caller re-state an environment name it never meant to
// change — and the empty name must not be serialized in its place.
func TestUpdateFeatureFlag_ScopeAddressedByIDAlone_IsAccepted(t *testing.T) {
	scopeID := int64(40)
	var gotBody string
	client := testutil.NewTestClient(t, captureFeatureFlagBody(t, http.StatusOK, featureFlagJSON, &gotBody))

	if _, err := UpdateFeatureFlag(t.Context(), client, UpdateInput{
		ProjectID: "1",
		Name:      "my-flag",
		Strategies: []UpdateStrategyInput{
			{ID: 7, Name: "default", Scopes: []UpdateScopeInput{{ID: &scopeID}}},
		},
	}); err != nil {
		t.Fatalf("UpdateFeatureFlag() rejected a scope addressed by id alone: %v", err)
	}
	assertFeatureFlagBody(t, gotBody, []string{`"id":40`}, []string{`"environment_scope"`})
}

// TestGetFeatureFlag_NullArrayElements_AreSkippedRatherThanDereferenced
// verifies that a null inside any of the three arrays GitLab sends is skipped.
// All three decode into slices of pointers, so a null is a nil the converters
// walk straight into: until this was fixed only the flag's own scopes were
// guarded, and a null strategy — or a null scope inside one — took the process
// down on a response the handler does no more than read. The flag around it
// still has to arrive, which is the half a recover would not give.
func TestGetFeatureFlag_NullArrayElements_AreSkippedRatherThanDereferenced(t *testing.T) {
	tests := []struct {
		name string
		resp string
	}{
		{
			name: "a null strategy",
			resp: `{"name":"my-flag","description":"","active":true,"version":"new_version_flag",` +
				`"scopes":[],"strategies":[null,{"id":1,"name":"default","scopes":[]}]}`,
		},
		{
			name: "a null scope inside a strategy",
			resp: `{"name":"my-flag","description":"","active":true,"version":"new_version_flag",` +
				`"scopes":[],"strategies":[{"id":1,"name":"default","scopes":[null,{"id":10,"environment_scope":"production"}]}]}`,
		},
		{
			name: "a null scope on the flag",
			resp: `{"name":"my-flag","description":"","active":true,"version":"new_version_flag",` +
				`"scopes":[null,{"id":7,"environment_scope":"production"}],"strategies":[]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v4/projects/1/feature_flags/my-flag", func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.resp)
			})
			client := testutil.NewTestClient(t, mux)

			out, err := GetFeatureFlag(t.Context(), client, GetInput{ProjectID: "1", Name: "my-flag"})
			if err != nil {
				t.Fatalf("GetFeatureFlag() error = %v", err)
			}
			if out.Name != "my-flag" {
				t.Fatalf("Name = %q, want the flag to survive the null: %#v", out.Name, out)
			}
			assertNoZeroScopes(t, "the flag", out.Scopes)
			for _, s := range out.Strategies {
				if s.ID == 0 {
					t.Errorf("a null strategy was published as a zero one: %#v", out.Strategies)
				}
				assertNoZeroScopes(t, "a strategy", s.Scopes)
			}
		})
	}
}

// assertNoZeroScopes holds a published scope list to carrying no zero-valued
// entry, which is what a skipped null must not turn into: publishing an empty
// scope is the same loss of information as the panic, only quieter.
func assertNoZeroScopes(t *testing.T, where string, scopes []ScopeOutput) {
	t.Helper()
	for _, sc := range scopes {
		if sc.ID == 0 {
			t.Errorf("%s published a null element as a zero scope: %#v", where, scopes)
		}
	}
}

// TestListFeatureFlags_PageAndPerPage_ReachTheQuery sends the page and the page size
// feature_flags.feature_flag_list offers and asserts that both reach the query under the keys GitLab
// declares, so the request record carries every pagination param the input
// offers.
func TestListFeatureFlags_PageAndPerPage_ReachTheQuery(t *testing.T) {
	client, recorder := testutil.RecordQueries(t, `[]`)
	if _, err := ListFeatureFlags(t.Context(), client, ListInput{ProjectID: "42", Page: 3, PerPage: 25}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for key, want := range map[string]string{"page": "3", "per_page": "25"} {
		t.Run(key, func(t *testing.T) {
			if got, sent := recorder.Param(key); !sent || got != want {
				t.Errorf("query %s = %q (sent %t), want %q", key, got, sent, want)
			}
		})
	}
}
