// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// settings_test.go covers the two feature flag settings actions: the read and
// the update of GET and PUT /projects/:id/feature_flags_settings, the body the
// update sends, the refusals and their hints, and the context each request
// carries.
package featureflags

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// settingsRoute is the path both settings actions send for project 42.
const settingsRoute = "/api/v4/projects/42/feature_flags_settings"

// TestGetFeatureFlagSettings_Success_ReadsTheMinimumRole holds the read to
// the route and the method GitLab mounts and to the minimum role it answers.
func TestGetFeatureFlagSettings_Success_ReadsTheMinimumRole(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+settingsRoute, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"minimum_role":"developer"}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetFeatureFlagSettings(t.Context(), client, GetSettingsInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf("GetFeatureFlagSettings() error: %v", err)
	}
	if out.MinimumRole != "developer" {
		t.Errorf("MinimumRole = %q, want developer", out.MinimumRole)
	}
}

// TestGetFeatureFlagSettings_ProjectPath_IsOneEscapedSegment holds a project
// named by its path to the one segment the route takes.
func TestGetFeatureFlagSettings_ProjectPath_IsOneEscapedSegment(t *testing.T) {
	var gotPath string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		testutil.RespondJSON(w, http.StatusOK, `{"minimum_role":"owner"}`)
	}))

	if _, err := GetFeatureFlagSettings(t.Context(), client, GetSettingsInput{ProjectID: "group/project"}); err != nil {
		t.Fatalf("GetFeatureFlagSettings() error: %v", err)
	}
	if want := "/api/v4/projects/group%2Fproject/feature_flags_settings"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
}

// TestGetFeatureFlagSettings_Errors covers the refusals of the read: a missing
// project before any request, and a 404 answered with the hint that names
// both of its causes.
func TestGetFeatureFlagSettings_Errors(t *testing.T) {
	tests := []struct {
		name     string
		input    GetSettingsInput
		status   int
		wantText string
	}{
		{name: "missing project_id", input: GetSettingsInput{}, wantText: "project_id"},
		{name: "not found", input: GetSettingsInput{ProjectID: "42"}, status: http.StatusNotFound, wantText: "19.4"},
		{name: "server error", input: GetSettingsInput{ProjectID: "42"}, status: http.StatusInternalServerError, wantText: "feature_flag_settings_get"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := GetFeatureFlagSettings(t.Context(), client, tt.input)
			if err == nil {
				t.Fatal("GetFeatureFlagSettings() error = nil, want a refusal")
			}
			if !strings.Contains(err.Error(), tt.wantText) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantText)
			}
			if n := requests.Load(); tt.status == 0 && n != 0 {
				t.Errorf("requests = %d, want none before the input is valid", n)
			}
		})
	}
}

// TestUpdateFeatureFlagSettings_Success_SendsTheMinimumRole holds the update
// to a PUT carrying minimum_role in its JSON body and to the settings GitLab
// answers.
func TestUpdateFeatureFlagSettings_Success_SendsTheMinimumRole(t *testing.T) {
	client, recorder := testutil.RecordWrites(t, `{}`, `{"minimum_role":"maintainer"}`)

	out, err := UpdateFeatureFlagSettings(t.Context(), client, UpdateSettingsInput{ProjectID: "42", MinimumRole: "maintainer"})
	if err != nil {
		t.Fatalf("UpdateFeatureFlagSettings() error: %v", err)
	}
	if out.MinimumRole != "maintainer" {
		t.Errorf("MinimumRole = %q, want maintainer", out.MinimumRole)
	}
	recorder.AssertMembers(t, map[string]string{"minimum_role": `"maintainer"`})
}

// TestUpdateFeatureFlagSettings_Route_IsThePutGitLabMounts holds the update to
// the method and path of the route.
func TestUpdateFeatureFlagSettings_Route_IsThePutGitLabMounts(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT "+settingsRoute, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"minimum_role":"owner"}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := UpdateFeatureFlagSettings(t.Context(), client, UpdateSettingsInput{ProjectID: "42", MinimumRole: "owner"})
	if err != nil {
		t.Fatalf("UpdateFeatureFlagSettings() error: %v", err)
	}
	if out.MinimumRole != "owner" {
		t.Errorf("MinimumRole = %q, want owner", out.MinimumRole)
	}
}

// TestUpdateFeatureFlagSettings_Errors covers the refusals of the update: the
// two required fields before any request, a permission refusal naming the
// roles, a 400 naming the values GitLab accepts, and a 404 naming both of its
// causes.
func TestUpdateFeatureFlagSettings_Errors(t *testing.T) {
	tests := []struct {
		name     string
		input    UpdateSettingsInput
		status   int
		wantText string
	}{
		{name: "missing project_id", input: UpdateSettingsInput{MinimumRole: "owner"}, wantText: "project_id"},
		{name: "missing minimum_role", input: UpdateSettingsInput{ProjectID: "42"}, wantText: "minimum_role"},
		{name: "forbidden", input: UpdateSettingsInput{ProjectID: "42", MinimumRole: "developer"}, status: http.StatusForbidden, wantText: "Owner role"},
		{name: "bad request", input: UpdateSettingsInput{ProjectID: "42", MinimumRole: "guest"}, status: http.StatusBadRequest, wantText: "no_one_allowed, developer, maintainer, owner"},
		{name: "not found", input: UpdateSettingsInput{ProjectID: "42", MinimumRole: "owner"}, status: http.StatusNotFound, wantText: "19.4"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := UpdateFeatureFlagSettings(t.Context(), client, tt.input)
			if err == nil {
				t.Fatal("UpdateFeatureFlagSettings() error = nil, want a refusal")
			}
			if !strings.Contains(err.Error(), tt.wantText) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantText)
			}
			if n := requests.Load(); tt.status == 0 && n != 0 {
				t.Errorf("requests = %d, want none before the input is valid", n)
			}
		})
	}
}

// TestFeatureFlagSettings_RequestNotBuilt_EndsTheAction verifies a request the
// client refuses to build ends each action with that error under its own
// operation, the action's one request being the refused one.
func TestFeatureFlagSettings_RequestNotBuilt_EndsTheAction(t *testing.T) {
	tests := []struct {
		op, method string
		call       func(context.Context, *gitlabclient.Client) error
	}{
		{op: "feature_flag_settings_get", method: http.MethodGet, call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := GetFeatureFlagSettings(ctx, client, GetSettingsInput{ProjectID: "42"})
			return err
		}},
		{op: "feature_flag_settings_update", method: http.MethodPut, call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := UpdateFeatureFlagSettings(ctx, client, UpdateSettingsInput{ProjectID: "42", MinimumRole: "owner"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.op, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, tt.method, "/api/v4/projects/42/feature_flags_settings")
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want it under %q", err, tt.op)
			}
		})
	}
}

// TestFeatureFlagSettings_Requests_CarryTheHandlersContext proves each
// settings request carries the caller's context: the context ends when the
// request reaches the mock, so the handler returns context.Canceled only if
// the request was sent with it.
func TestFeatureFlagSettings_Requests_CarryTheHandlersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "get", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := GetFeatureFlagSettings(ctx, client, GetSettingsInput{ProjectID: "42"})
			return err
		}},
		{name: "update", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := UpdateFeatureFlagSettings(ctx, client, UpdateSettingsInput{ProjectID: "42", MinimumRole: "owner"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"minimum_role":"owner"}`)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
			}
		})
	}
}
