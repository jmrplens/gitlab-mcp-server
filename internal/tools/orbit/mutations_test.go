// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package orbit

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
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
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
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
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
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
			`{"orbitInstanceStartTrial":{"errors":[],"access":{"state":"TRIAL_ACTIVE","reason":null,"turn_on_denial_reason":null,
				"trial":{"state":"ACTIVE","expires_on":"2027-01-22","credits":{"remaining":100,"total":100},"offer":null}}}}`)
	}))
	out, err := InstanceStartTrial(context.Background(), client, InstanceStartTrialInput{})
	if err != nil {
		t.Fatalf("InstanceStartTrial() error: %v", err)
	}
	if out.Access == nil || out.Access.State != "TRIAL_ACTIVE" {
		t.Errorf("Access = %+v, want state TRIAL_ACTIVE", out.Access)
	}
	hundred := 100.0
	want := &GraphStatusTrial{State: "ACTIVE", ExpiresOn: "2027-01-22", Credits: &GraphStatusTrialCredits{Remaining: &hundred, Total: &hundred}}
	if !reflect.DeepEqual(out.Trial, want) {
		t.Errorf("Trial = %+v, want %+v", out.Trial, want)
	}
}

// TestInstanceStartTrial_AnswerWithoutAccess_CarriesNeither carries no access
// and no trial when GitLab answers the started trial without the access.
func TestInstanceStartTrial_AnswerWithoutAccess_CarriesNeither(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondGraphQL(w, http.StatusOK, `{"orbitInstanceStartTrial":{"errors":[],"access":null}}`)
	}))
	out, err := InstanceStartTrial(context.Background(), client, InstanceStartTrialInput{})
	if err != nil {
		t.Fatalf("InstanceStartTrial() error: %v", err)
	}
	if out.Access != nil || out.Trial != nil {
		t.Errorf("output = %+v, want no access and no trial", out)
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
			t.Errorf("orbitSettings = %v, want an object", req.Variables["orbitSettings"])
			testutil.RespondGraphQL(w, http.StatusOK,
				`{"userPreferencesUpdate":{"errors":[],"userPreferences":{"orbitSettings":{}}}}`)
			return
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
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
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

// adminWriteCall runs one of the administrator writes a self-managed instance
// serves (issue 2083) against client and returns its error.
type adminWriteCall struct {
	name string
	hint string
	run  func(client *gitlabclient.Client) error
}

// adminWriteCalls are the three administrator writes, each with the hint a
// refusal of it is answered with.
var adminWriteCalls = []adminWriteCall{
	{name: "instance_start_trial", hint: orbitInstanceTrialHint, run: func(client *gitlabclient.Client) error {
		_, err := InstanceStartTrial(context.Background(), client, InstanceStartTrialInput{})
		return err
	}},
	{name: "exclude_group", hint: orbitExclusionHint, run: func(client *gitlabclient.Client) error {
		_, err := ExcludeGroup(context.Background(), client, ExcludeGroupInput{GroupPath: "jmrp-oss"})
		return err
	}},
	{name: "unexclude_group", hint: orbitExclusionHint, run: func(client *gitlabclient.Client) error {
		_, err := UnexcludeGroup(context.Background(), client, UnexcludeGroupInput{GroupPath: "jmrp-oss"})
		return err
	}},
}

// TestAdminWrites_ResourceUnavailable_NameTheConditions answers each
// administrator write with the refusal GitLab's authorize! raises for a caller
// without the permission (a non-administrator, GitLab.com, or an instance
// whose Orbit service is not configured or whose license is not eligible) and
// expects GitLab's sentence followed by the conditions GitLab offers the write
// under, never the availability hint that names GitLab.com.
func TestAdminWrites_ResourceUnavailable_NameTheConditions(t *testing.T) {
	for _, call := range adminWriteCalls {
		t.Run(call.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				readGraphQL(t, r)
				testutil.RespondGraphQLError(w, http.StatusOK, resourceUnavailableMessage)
			}))
			err := call.run(client)
			if err == nil {
				t.Fatal("error = nil, want GitLab's refusal")
			}
			if !strings.Contains(err.Error(), resourceUnavailableMessage) {
				t.Errorf("error = %q, want GitLab's sentence %q", err, resourceUnavailableMessage)
			}
			if !strings.Contains(err.Error(), "Suggestion: "+call.hint) {
				t.Errorf("error = %q, want the suggestion %q", err, call.hint)
			}
			if strings.Contains(err.Error(), orbitUnavailableHint) {
				t.Errorf("error = %q, want no GitLab.com availability hint", err)
			}
		})
	}
}

// TestExclusionWrites_MissingGroup_NameThePathFirst answers the two
// excluded-group writes the way GitLab answers a group_path that names no
// group, the same sentence its refusal uses (excluded_group_create.rb and
// excluded_group_destroy.rb raise it after Group.find_by_full_path at
// v19.6.1-ee), and expects the hint to send the caller to the path before the
// role and the license.
func TestExclusionWrites_MissingGroup_NameThePathFirst(t *testing.T) {
	for _, call := range adminWriteCalls {
		if call.hint != orbitExclusionHint {
			continue
		}
		t.Run(call.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				readGraphQL(t, r)
				testutil.RespondGraphQLError(w, http.StatusOK, resourceUnavailableMessage)
			}))
			err := call.run(client)
			if err == nil {
				t.Fatal("error = nil, want GitLab's answer")
			}
			message := err.Error()
			path := strings.Index(message, "check that group_path is the full path of an existing top-level group")
			role := strings.Index(message, "that the token's user is an administrator")
			if !strings.Contains(message, "when group_path names no group on the instance") || path < 0 || role < path {
				t.Errorf("error = %q, want the missing group named as a cause and checked before the role", message)
			}
		})
	}
}

// TestAdminWrites_FineGrainedRefusal_PassedOnAsIs answers each administrator
// write with the refusal GitLab words for a fine-grained token without the
// permission, which names what the grant lacks, and expects it passed on
// without the conditions, which would read as a second thing missing.
func TestAdminWrites_FineGrainedRefusal_PassedOnAsIs(t *testing.T) {
	const refusal = "Access denied: This operation requires a fine-grained personal access token with the following instance permissions: [Knowledge Graph Setting: Update]."
	for _, call := range adminWriteCalls {
		t.Run(call.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				readGraphQL(t, r)
				testutil.RespondGraphQLError(w, http.StatusOK, refusal)
			}))
			err := call.run(client)
			if err == nil {
				t.Fatal("error = nil, want GitLab's refusal")
			}
			if !strings.Contains(err.Error(), refusal) || strings.Contains(err.Error(), "Suggestion:") {
				t.Errorf("error = %q, want the refusal alone", err)
			}
		})
	}
}

// TestAdminWrites_NullPayload_NameTheConditions answers each administrator
// write with its payload null and no error, and expects the unavailable error
// to name the conditions GitLab offers the write under.
func TestAdminWrites_NullPayload_NameTheConditions(t *testing.T) {
	roots := map[string]string{
		"instance_start_trial": "orbitInstanceStartTrial",
		"exclude_group":        "orbitExcludedGroupCreate",
		"unexclude_group":      "orbitExcludedGroupDestroy",
	}
	for _, call := range adminWriteCalls {
		t.Run(call.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				readGraphQL(t, r)
				testutil.RespondGraphQL(w, http.StatusOK, `{"`+roots[call.name]+`":null}`)
			}))
			err := call.run(client)
			if !errors.Is(err, ErrOrbitUnavailable) || !strings.Contains(err.Error(), call.hint) {
				t.Errorf("error = %v, want ErrOrbitUnavailable with %q", err, call.hint)
			}
		})
	}
}

// TestAdminWrites_NotFound_NameTheConditions answers each administrator write
// with a 404, and expects the conditions as its hint rather than the
// availability hint that names GitLab.com.
func TestAdminWrites_NotFound_NameTheConditions(t *testing.T) {
	for _, call := range adminWriteCalls {
		t.Run(call.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				readGraphQL(t, r)
				testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
			}))
			err := call.run(client)
			if err == nil || !strings.Contains(err.Error(), call.hint) || strings.Contains(err.Error(), orbitUnavailableHint) {
				t.Errorf("error = %v, want the hint %q alone", err, call.hint)
			}
		})
	}
}

// TestAdminWrites_ServiceUnavailable_AreToldToRetry answers each administrator
// write with a 503, which says nothing about who may run it, and expects the
// advice to retry rather than the conditions GitLab offers the write under.
func TestAdminWrites_ServiceUnavailable_AreToldToRetry(t *testing.T) {
	for _, call := range adminWriteCalls {
		t.Run(call.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				readGraphQL(t, r)
				testutil.RespondJSON(w, http.StatusServiceUnavailable, `{"message":"503"}`)
			}))
			err := call.run(client)
			if err == nil || !strings.Contains(err.Error(), "temporarily unavailable") || strings.Contains(err.Error(), call.hint) {
				t.Errorf("error = %v, want the advice to retry and not %q", err, call.hint)
			}
		})
	}
}

// orbitWriteCall runs one Orbit write with a complete input and returns its
// error, naming the root field its document sends.
type orbitWriteCall struct {
	name string
	root string
	run  func(ctx context.Context, client *gitlabclient.Client) error
}

// orbitWriteCalls are the six Orbit writes.
var orbitWriteCalls = []orbitWriteCall{
	{name: "update", root: "orbitUpdate", run: func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := Update(ctx, client, UpdateInput{GroupPath: "jmrp-oss", Enabled: new(true)})
		return err
	}},
	{name: "start_trial", root: "orbitStartTrial", run: func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := StartTrial(ctx, client, StartTrialInput{GroupPath: "jmrp-oss"})
		return err
	}},
	{name: "instance_start_trial", root: "orbitInstanceStartTrial", run: func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := InstanceStartTrial(ctx, client, InstanceStartTrialInput{})
		return err
	}},
	{name: "exclude_group", root: "orbitExcludedGroupCreate", run: func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := ExcludeGroup(ctx, client, ExcludeGroupInput{GroupPath: "jmrp-oss"})
		return err
	}},
	{name: "unexclude_group", root: "orbitExcludedGroupDestroy", run: func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := UnexcludeGroup(ctx, client, UnexcludeGroupInput{GroupPath: "jmrp-oss"})
		return err
	}},
	{name: "update_settings", root: "userPreferencesUpdate", run: func(ctx context.Context, client *gitlabclient.Client) error {
		_, err := UpdateSettings(ctx, client, UpdateSettingsInput{Enabled: new(true)})
		return err
	}},
}

// TestOrbitWrites_CanceledContext_SendNothing runs every write under a context
// that has already ended and expects its error and no request.
func TestOrbitWrites_CanceledContext_SendNothing(t *testing.T) {
	for _, call := range orbitWriteCalls {
		t.Run(call.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if err := call.run(ctx, testutil.NewTestClient(t, testutil.ForbiddenHandler(t))); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestOrbitWrites_PayloadErrors_AreReturned answers every write with a reason
// in its payload, which is how a mutation GitLab ran and refused says so.
func TestOrbitWrites_PayloadErrors_AreReturned(t *testing.T) {
	const reason = "Orbit is busy"
	for _, call := range orbitWriteCalls {
		t.Run(call.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				readGraphQL(t, r)
				testutil.RespondGraphQL(w, http.StatusOK, `{"`+call.root+`":{"errors":["`+reason+`"]}}`)
			}))
			if err := call.run(context.Background(), client); err == nil || !strings.Contains(err.Error(), reason) {
				t.Errorf("error = %v, want the reason %q", err, reason)
			}
		})
	}
}

// TestGitLabComWrites_NullPayloadOrNotFound_NameWhereOrbitIsServed answers the
// three writes GitLab.com serves with a null payload and with a 404, and
// expects the availability hint, which the administrator writes never carry.
func TestGitLabComWrites_NullPayloadOrNotFound_NameWhereOrbitIsServed(t *testing.T) {
	answers := []struct {
		name    string
		respond func(w http.ResponseWriter, root string)
	}{
		{name: "null payload", respond: func(w http.ResponseWriter, root string) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"`+root+`":null}`)
		}},
		{name: "404", respond: func(w http.ResponseWriter, _ string) {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
		}},
	}
	for _, call := range orbitWriteCalls {
		if strings.HasPrefix(call.root, "orbitInstance") || strings.HasPrefix(call.root, "orbitExcluded") {
			continue
		}
		for _, answer := range answers {
			t.Run(call.name+", "+answer.name, func(t *testing.T) {
				client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					readGraphQL(t, r)
					answer.respond(w, call.root)
				}))
				if err := call.run(context.Background(), client); err == nil || !strings.Contains(err.Error(), orbitUnavailableHint) {
					t.Errorf("error = %v, want the hint %q", err, orbitUnavailableHint)
				}
			})
		}
	}
}

// TestOrbitWrites_FineGrainedSession_IsToldTheWriteProbablyCommitted answers a
// write that reads its target back with that target null, for a session whose
// token GitLab checks against the target only after the write ran (issue 1103).
func TestOrbitWrites_FineGrainedSession_IsToldTheWriteProbablyCommitted(t *testing.T) {
	targets := map[string]string{"update": "group", "update_settings": "userPreferences"}
	for _, call := range orbitWriteCalls {
		target, reads := targets[call.name]
		if !reads {
			continue
		}
		t.Run(call.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				readGraphQL(t, r)
				testutil.RespondGraphQL(w, http.StatusOK, `{"`+call.root+`":{"errors":[],"`+target+`":null}}`)
			}))
			client.SetAuthority(finegrained.Unevaluated(&finegrained.Table{Version: "19.7.0-ee"}, finegrained.FallbackNone, ""))
			if err := call.run(context.Background(), client); !errors.Is(err, finegrained.ErrUnconfirmedWrite) {
				t.Errorf("error = %v, want an unconfirmed write", err)
			}
		})
	}
}

// TestExclusionWrites_BlankGroup_SendNothing refuses a group_path of blanks
// before any request.
func TestExclusionWrites_BlankGroup_SendNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := ExcludeGroup(context.Background(), client, ExcludeGroupInput{GroupPath: "  "}); err == nil || !strings.Contains(err.Error(), "group_path") {
		t.Errorf("ExcludeGroup() error = %v, want it to name group_path", err)
	}
	if _, err := UnexcludeGroup(context.Background(), client, UnexcludeGroupInput{GroupPath: "  "}); err == nil || !strings.Contains(err.Error(), "group_path") {
		t.Errorf("UnexcludeGroup() error = %v, want it to name group_path", err)
	}
}

// TestUpdateSettings_EverySetting_IsSentUnderItsOwnKey sends the five settings
// at once and reads the object the mutation carries.
func TestUpdateSettings_EverySetting_IsSentUnderItsOwnKey(t *testing.T) {
	want := map[string]any{
		"enabled": true, "orbit_agent_enabled": false, "orbit_agentic_chat_enabled": true,
		"orbit_other_foundational_agents_enabled": false, "orbit_custom_agents_enabled": true,
	}
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := readGraphQL(t, r).Variables["orbitSettings"]; !reflect.DeepEqual(got, want) {
			t.Errorf("orbitSettings = %v, want %v", got, want)
		}
		testutil.RespondGraphQL(w, http.StatusOK, `{"userPreferencesUpdate":{"errors":[],"userPreferences":{"orbitSettings":{}}}}`)
	}))
	if _, err := UpdateSettings(context.Background(), client, UpdateSettingsInput{
		Enabled: new(true), OrbitAgentEnabled: new(false), OrbitAgenticChatEnabled: new(true),
		OrbitOtherFoundationalAgentsEnabled: new(false), OrbitCustomAgentsEnabled: new(true),
	}); err != nil {
		t.Fatalf("UpdateSettings() error: %v", err)
	}
}

// TestUpdateSettings_GoverningNamespace_IsSentAloneAndRead chooses the billing
// group with no other setting, so the agent settings are left out of the
// request, and reads back the group GitLab answered.
func TestUpdateSettings_GoverningNamespace_IsSentAloneAndRead(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got, want := readGraphQL(t, r).Variables, (map[string]any{"governingNamespaceId": float64(42)}); !reflect.DeepEqual(got, want) {
			t.Errorf("variables = %v, want %v", got, want)
		}
		testutil.RespondGraphQL(w, http.StatusOK, `{"userPreferencesUpdate":{"errors":[],"userPreferences":{"orbitSettings":{"enabled":true},`+
			`"knowledgeGraphGoverningNamespace":{"id":"gid://gitlab/Group/42","fullPath":"acme","name":"Acme"}}}}`)
	}))
	out, err := UpdateSettings(context.Background(), client, UpdateSettingsInput{GoverningNamespaceID: new(int64(42))})
	if err != nil {
		t.Fatalf("UpdateSettings() error: %v", err)
	}
	if want := (&GoverningNamespace{ID: 42, FullPath: "acme", Name: "Acme"}); !reflect.DeepEqual(out.GoverningNamespace, want) {
		t.Errorf("GoverningNamespace = %+v, want %+v", out.GoverningNamespace, want)
	}
	if card := FormatUpdateSettingsMarkdown(out); !strings.Contains(card, "- **Billing group**: acme (42)") {
		t.Errorf("card lacks the billing group:\n%s", card)
	}
}

// TestUpdateSettings_GoverningNamespaceThatIsNoID_SendsNothing refuses a group
// ID that names no group before any request.
func TestUpdateSettings_GoverningNamespaceThatIsNoID_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := UpdateSettings(context.Background(), client, UpdateSettingsInput{Enabled: new(true), GoverningNamespaceID: new(int64(0))})
	if err == nil || !strings.Contains(err.Error(), "governing_namespace_id") {
		t.Errorf("UpdateSettings() error = %v, want it to name governing_namespace_id", err)
	}
}

// TestUpdateSettings_RefusedOrUnreadableAnswer_IsAnError answers the settings
// write with a top-level refusal, a billing group GitLab does not accept,
// settings that are not an object and a billing group without a global ID.
func TestUpdateSettings_RefusedOrUnreadableAnswer_IsAnError(t *testing.T) {
	cases := []struct {
		name    string
		respond func(w http.ResponseWriter)
		want    string
	}{
		{name: "top-level error", respond: func(w http.ResponseWriter) {
			testutil.RespondGraphQLError(w, http.StatusOK, resourceUnavailableMessage)
		}, want: resourceUnavailableMessage},
		{name: "settings that are not an object", respond: func(w http.ResponseWriter) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"userPreferencesUpdate":{"errors":[],"userPreferences":{"orbitSettings":"on"}}}`)
		}, want: "decode the orbitSettings GitLab answered"},
		{name: "a billing group the user cannot choose", respond: func(w http.ResponseWriter) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"userPreferencesUpdate":{"errors":["Knowledge graph governing namespace is invalid"],"userPreferences":null}}`)
		}, want: "Knowledge graph governing namespace is invalid"},
		{name: "a billing group without a global ID", respond: func(w http.ResponseWriter) {
			testutil.RespondGraphQL(w, http.StatusOK, `{"userPreferencesUpdate":{"errors":[],"userPreferences":{"knowledgeGraphGoverningNamespace":{"id":"acme"}}}}`)
		}, want: "read the billing group GitLab answered"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				readGraphQL(t, r)
				tc.respond(w)
			}))
			_, err := UpdateSettings(context.Background(), client, UpdateSettingsInput{Enabled: new(true)})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("UpdateSettings() error = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestStartTrial_ResourceUnavailable_KeepsGitLabsSentence holds a GitLab.com
// write to what it answered before issue 2083: GitLab's sentence with no
// administrator conditions, since a group's Owner starts a group's trial.
func TestStartTrial_ResourceUnavailable_KeepsGitLabsSentence(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		readGraphQL(t, r)
		testutil.RespondGraphQLError(w, http.StatusOK, resourceUnavailableMessage)
	}))
	_, err := StartTrial(context.Background(), client, StartTrialInput{GroupPath: "jmrp-oss"})
	if err == nil || !strings.Contains(err.Error(), resourceUnavailableMessage) || strings.Contains(err.Error(), "Suggestion:") {
		t.Errorf("StartTrial() error = %v, want GitLab's sentence alone", err)
	}
}
