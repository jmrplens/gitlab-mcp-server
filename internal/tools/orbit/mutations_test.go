// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package orbit

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// orbitGroupAnswer is the group the group-scoped mutation payloads answer with,
// under the aliases the documents select.
const orbitGroupAnswer = `"group":{"full_path":"jmrp-oss","name":"jmrp-oss","web_url":"https://gitlab.com/groups/jmrp-oss"}`

// TestUpdate_TurnsOrbitOn asks GitLab's GraphQL API to turn Orbit on for a
// group and carries the answer, with the state it set echoed.
func TestUpdate_TurnsOrbitOn(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := readGraphQL(t, r)
		if req.Query != mutationOrbitUpdate {
			t.Errorf("query = %q, want mutationOrbitUpdate", req.Query)
		}
		if req.Variables["groupPath"] != "jmrp-oss" || req.Variables["enabled"] != true {
			t.Errorf("variables = %v, want groupPath jmrp-oss and enabled true", req.Variables)
		}
		testutil.RespondGraphQL(w, http.StatusOK, `{"orbitUpdate":{"errors":[],`+orbitGroupAnswer+`}}`)
	}))

	out, err := Update(context.Background(), client, UpdateInput{GroupPath: "jmrp-oss", Enabled: new(true)})
	if err != nil {
		t.Fatalf("Update() error: %v", err)
	}
	if !out.Enabled {
		t.Errorf("Enabled = %t, want true", out.Enabled)
	}
	if got := out.Group; got == nil || got.FullPath != "jmrp-oss" {
		t.Errorf("Group = %+v, want jmrp-oss", got)
	}
}

// TestUpdate_RefusesMissingInput refuses a request with no group path or no
// enabled value before any request is sent.
func TestUpdate_RefusesMissingInput(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("Update sent a request for an input it should have refused")
	}))
	cases := []struct {
		name  string
		input UpdateInput
	}{
		{"no group path", UpdateInput{Enabled: new(true)}},
		{"blank group path", UpdateInput{GroupPath: "  ", Enabled: new(false)}},
		{"no enabled", UpdateInput{GroupPath: "jmrp-oss"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Update(context.Background(), client, tc.input); err == nil {
				t.Fatal("Update() error = nil, want a refusal")
			}
		})
	}
}

// TestUpdate_MutationError returns the payload errors GitLab answered a refused
// write with.
func TestUpdate_MutationError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		readGraphQL(t, r)
		testutil.RespondGraphQL(w, http.StatusOK, `{"orbitUpdate":{"errors":["Orbit is not available for this group"],"group":null}}`)
	}))
	_, err := Update(context.Background(), client, UpdateInput{GroupPath: "jmrp-oss", Enabled: new(true)})
	if err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("Update() error = %v, want the payload error", err)
	}
}

// TestStartTrial_StartsTrial asks GitLab's GraphQL API to start a group's Orbit
// trial and carries the group.
func TestStartTrial_StartsTrial(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := readGraphQL(t, r)
		if req.Query != mutationOrbitStartTrial {
			t.Errorf("query = %q, want mutationOrbitStartTrial", req.Query)
		}
		if req.Variables["groupPath"] != "jmrp-oss" {
			t.Errorf("variables = %v, want groupPath jmrp-oss", req.Variables)
		}
		testutil.RespondGraphQL(w, http.StatusOK, `{"orbitStartTrial":{"errors":[],`+orbitGroupAnswer+`}}`)
	}))
	out, err := StartTrial(context.Background(), client, StartTrialInput{GroupPath: "jmrp-oss"})
	if err != nil {
		t.Fatalf("StartTrial() error: %v", err)
	}
	if got := out.Group; got == nil || got.FullPath != "jmrp-oss" {
		t.Errorf("Group = %+v, want jmrp-oss", got)
	}
}

// TestStartTrial_RefusesBlankGroup refuses a blank group path before any
// request.
func TestStartTrial_RefusesBlankGroup(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("StartTrial sent a request for a blank group path")
	}))
	if _, err := StartTrial(context.Background(), client, StartTrialInput{GroupPath: " "}); err == nil {
		t.Fatal("StartTrial() error = nil, want a refusal")
	}
}

// TestInstanceStartTrial_StartsTrial asks GitLab's GraphQL API to start the
// instance trial and carries the access answered.
func TestInstanceStartTrial_StartsTrial(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := readGraphQL(t, r)
		if req.Query != mutationOrbitInstanceStartTrial {
			t.Errorf("query = %q, want mutationOrbitInstanceStartTrial", req.Query)
		}
		testutil.RespondGraphQL(w, http.StatusOK,
			`{"orbitInstanceStartTrial":{"errors":[],"access":{"state":"TRIAL_ACTIVE","reason":null,"turn_on_denial_reason":null}}}`)
	}))
	out, err := InstanceStartTrial(context.Background(), client, InstanceStartTrialInput{})
	if err != nil {
		t.Fatalf("InstanceStartTrial() error: %v", err)
	}
	if out.Access == nil || out.Access.State != "TRIAL_ACTIVE" {
		t.Errorf("Access = %+v, want state TRIAL_ACTIVE", out.Access)
	}
}

// TestExcludeGroup_Excludes asks GitLab's GraphQL API to exclude a group and
// carries the group.
func TestExcludeGroup_Excludes(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := readGraphQL(t, r)
		if req.Query != mutationOrbitExcludedGroupCreate {
			t.Errorf("query = %q, want mutationOrbitExcludedGroupCreate", req.Query)
		}
		testutil.RespondGraphQL(w, http.StatusOK, `{"orbitExcludedGroupCreate":{"errors":[],`+orbitGroupAnswer+`}}`)
	}))
	out, err := ExcludeGroup(context.Background(), client, ExcludeGroupInput{GroupPath: "jmrp-oss"})
	if err != nil {
		t.Fatalf("ExcludeGroup() error: %v", err)
	}
	if got := out.Group; got == nil || got.FullPath != "jmrp-oss" {
		t.Errorf("Group = %+v, want jmrp-oss", got)
	}
}

// TestUnexcludeGroup_Unexcludes asks GitLab's GraphQL API to lift a group's
// exclusion and carries the group.
func TestUnexcludeGroup_Unexcludes(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := readGraphQL(t, r)
		if req.Query != mutationOrbitExcludedGroupDestroy {
			t.Errorf("query = %q, want mutationOrbitExcludedGroupDestroy", req.Query)
		}
		testutil.RespondGraphQL(w, http.StatusOK, `{"orbitExcludedGroupDestroy":{"errors":[],`+orbitGroupAnswer+`}}`)
	}))
	out, err := UnexcludeGroup(context.Background(), client, UnexcludeGroupInput{GroupPath: "jmrp-oss"})
	if err != nil {
		t.Fatalf("UnexcludeGroup() error: %v", err)
	}
	if got := out.Group; got == nil || got.FullPath != "jmrp-oss" {
		t.Errorf("Group = %+v, want jmrp-oss", got)
	}
}

// TestUpdateSettings_SetsSettings sends only the settings given and decodes the
// settings GitLab answered.
func TestUpdateSettings_SetsSettings(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := readGraphQL(t, r)
		if req.Query != mutationUserPreferencesUpdate {
			t.Errorf("query = %q, want mutationUserPreferencesUpdate", req.Query)
		}
		settings, ok := req.Variables["orbitSettings"].(map[string]any)
		if !ok {
			t.Fatalf("orbitSettings = %v, want an object", req.Variables["orbitSettings"])
		}
		if settings["enabled"] != true || settings["orbit_agent_enabled"] != false {
			t.Errorf("orbitSettings = %v, want only enabled and orbit_agent_enabled", settings)
		}
		if _, set := settings["orbit_custom_agents_enabled"]; set {
			t.Errorf("orbitSettings = %v, want no custom agents key", settings)
		}
		testutil.RespondGraphQL(w, http.StatusOK,
			`{"userPreferencesUpdate":{"errors":[],"userPreferences":{"orbitSettings":{"enabled":true,"orbit_agent_enabled":false}}}}`)
	}))
	out, err := UpdateSettings(context.Background(), client, UpdateSettingsInput{Enabled: new(true), OrbitAgentEnabled: new(false)})
	if err != nil {
		t.Fatalf("UpdateSettings() error: %v", err)
	}
	if out.Settings == nil || out.Settings.Enabled == nil || !*out.Settings.Enabled {
		t.Fatalf("Settings = %+v, want enabled true", out.Settings)
	}
	if out.Settings.OrbitAgentEnabled == nil || *out.Settings.OrbitAgentEnabled {
		t.Errorf("OrbitAgentEnabled = %v, want false", out.Settings.OrbitAgentEnabled)
	}
}

// TestUpdateSettings_RefusesEmpty refuses a request that sets no setting before
// any request.
func TestUpdateSettings_RefusesEmpty(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("UpdateSettings sent a request for an empty input")
	}))
	if _, err := UpdateSettings(context.Background(), client, UpdateSettingsInput{}); err == nil {
		t.Fatal("UpdateSettings() error = nil, want a refusal")
	}
}

// TestUpdate_NullGroup_ClassicSessionSucceeds verifies that a group answered
// null (a write GitLab ran but would not read back) is not an error for a
// classic session, which carries no authority: the output carries no group and
// no error (issue 1103). A fine-grained session is told the write probably
// committed by the shared authority path.
func TestUpdate_NullGroup_ClassicSessionSucceeds(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		readGraphQL(t, r)
		testutil.RespondGraphQL(w, http.StatusOK, `{"orbitUpdate":{"errors":[],"group":null}}`)
	}))
	out, err := Update(context.Background(), client, UpdateInput{GroupPath: "jmrp-oss", Enabled: new(true)})
	if err != nil {
		t.Fatalf("Update() error = %v, want success for a classic session", err)
	}
	if out.Group != nil {
		t.Errorf("Group = %+v, want nil when GitLab answered the group null", out.Group)
	}
	if !out.Enabled {
		t.Errorf("Enabled = %t, want true", out.Enabled)
	}
}

// TestUpdateSettings_NullPreferences_ClassicSessionSucceeds verifies the same
// for the user preferences a settings write returns null.
func TestUpdateSettings_NullPreferences_ClassicSessionSucceeds(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		readGraphQL(t, r)
		testutil.RespondGraphQL(w, http.StatusOK, `{"userPreferencesUpdate":{"errors":[],"userPreferences":null}}`)
	}))
	out, err := UpdateSettings(context.Background(), client, UpdateSettingsInput{Enabled: new(true)})
	if err != nil {
		t.Fatalf("UpdateSettings() error = %v, want success for a classic session", err)
	}
	if out.Settings != nil {
		t.Errorf("Settings = %+v, want nil when GitLab answered the preferences null", out.Settings)
	}
}

// TestMutations_TopLevelError returns the top-level GraphQL error a refused
// mutation carries, which is how GitLab answers a fine-grained token without
// the permission.
func TestMutations_TopLevelError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		readGraphQL(t, r)
		testutil.RespondGraphQLError(w, http.StatusOK, "The resource that you are attempting to access does not exist")
	}))
	if _, err := StartTrial(context.Background(), client, StartTrialInput{GroupPath: "jmrp-oss"}); err == nil {
		t.Fatal("StartTrial() error = nil, want the top-level GraphQL error")
	}
}
