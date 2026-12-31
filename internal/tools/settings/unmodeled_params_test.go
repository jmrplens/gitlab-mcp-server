// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package settings

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// sampleValue is a value the setting takes, and the zero of its kind wherever
// the kind has one, since a zero is what an option struct would leave out.
func sampleValue(spec settingSpec) any {
	switch {
	case spec.nullable:
		return nil
	case len(spec.values) > 0:
		return spec.values[0]
	}
	switch spec.kind {
	case kindFlag:
		return false
	case kindText:
		return ""
	case kindObject:
		return map[string]any{}
	case kindTexts, kindObjects:
		return []any{}
	default:
		return float64(0)
	}
}

// updateBody runs an update of patch against a GitLab that answers settings,
// and returns the body it was sent.
func updateBody(t *testing.T, patch map[string]any) map[string]any {
	t.Helper()
	var raw atomic.Pointer[[]byte]
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/api/v4/application/settings" {
			t.Errorf("GitLab was asked %s %s, want PUT /api/v4/application/settings", r.Method, r.URL.Path)
		}
		sent, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read the body: %v", err)
		}
		raw.Store(&sent)
		testutil.RespondJSON(w, http.StatusOK, settingsJSON)
	}))
	if _, err := Update(t.Context(), client, UpdateInput{Settings: patch}); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(*raw.Load(), &body); err != nil {
		t.Fatalf("the body GitLab was sent is no object: %v", err)
	}
	return body
}

// TestDescribedSettings_AreTheSettingsTheRequestCarries verifies that each
// described setting has one way of being sent, client-go's options struct or
// the params this server adds beside it, so one cannot be accepted and then
// never sent, nor be written twice, and that every param added is described.
func TestDescribedSettings_AreTheSettingsTheRequestCarries(t *testing.T) {
	// Each setting is given its own name as its value, which a row that reads
	// another setting's value under this one's name does not hand back.
	patch := make(map[string]any, len(describedSettings))
	for name := range describedSettings {
		patch[name] = name
	}
	params := unmodeledSettingParams(patch)
	modeled := modeledSettingKeys()
	for _, name := range slices.Sorted(maps.Keys(describedSettings)) {
		t.Run(name, func(t *testing.T) {
			value, added := params[name].(*any)
			if added && *value != any(name) {
				t.Errorf("%s is sent as %v, want the value the patch gives it", name, *value)
			}
			switch _, ok := modeled[name]; {
			case ok && added:
				t.Errorf("client-go models %s: take it out of unmodeledSettingParams and the wait, and, if null clears it, into clearableSettings", name)
			case !ok && !added:
				t.Errorf("client-go does not model %s and unmodeledSettingParams does not send it", name)
			}
		})
	}
	for _, name := range slices.Sorted(maps.Keys(params)) {
		if _, ok := describedSettings[name]; !ok {
			t.Errorf("unmodeledSettingParams sends %s, which describedSettings does not describe", name)
		}
	}
}

// TestUpdate_EveryDescribedSetting_IsSentAsWritten verifies that each setting
// the server describes reaches GitLab under its own name with the value the
// caller wrote, the zeros and null included, whether client-go's options
// struct carries it or the params added beside it do, and nothing the caller
// did not write goes with them. One request carries them all: the table
// decides which there are.
func TestUpdate_EveryDescribedSetting_IsSentAsWritten(t *testing.T) {
	patch := map[string]any{"signup_enabled": false}
	for name, spec := range describedSettings {
		patch[name] = sampleValue(spec)
	}
	body := updateBody(t, patch)
	for name, want := range patch {
		t.Run(name, func(t *testing.T) {
			got, sent := body[name]
			if !sent || !reflect.DeepEqual(got, want) {
				t.Errorf("GitLab was sent %s = %#v (sent %t), want %#v", name, got, sent, want)
			}
		})
	}
	if len(body) != len(patch) {
		t.Errorf("GitLab was sent %d settings, want the %d of the patch", len(body), len(patch))
	}
}

// TestUpdate_NestedValues_ReachGitLabWhole verifies that the settings that
// take an object or a list of objects are sent with every member they were
// given.
func TestUpdate_NestedValues_ReachGitLabWhole(t *testing.T) {
	patch := map[string]any{
		"sign_in_restrictions": map[string]any{"email_otp_enabled": true, "session_expire_from_init": false},
		"code_dropdown_custom_clients": []any{
			map[string]any{
				"name":             "Zed",
				"ssh_url_template": "zed://git/clone?repo={url}", "http_url_template": "zed://git/clone?https={url}",
			},
		},
		"dependency_management_settings": map[string]any{
			"security_update_scheduler_max_concurrency":           float64(0),
			"security_update_scheduler_project_period_in_seconds": float64(600),
		},
		"vscode_extension_marketplace": map[string]any{
			"enabled": true, "preset": "custom",
			"custom_values": map[string]any{
				"item_url":              "https://ext.example.com/item",
				"service_url":           "https://ext.example.com/api",
				"resource_url_template": "https://ext.example.com/{path}",
			},
		},
		"duo_namespace_access_rules": []any{
			map[string]any{"features": []any{"duo_classic"}, "through_namespace": map[string]any{"id": float64(7)}},
		},
		"iframe_rendering_allowlist": []any{"youtube", "figma"},
	}
	if body := updateBody(t, patch); !reflect.DeepEqual(body, patch) {
		t.Errorf("GitLab was sent %v, want %v", body, patch)
	}
}

// TestUpdate_ValueASettingDoesNotTake_IsRefusedWithWhatItTakes verifies that
// a value of the wrong kind, or off a closed list, is refused before anything
// is sent, in words that say what the setting takes and does, and never with
// the value, which can be a credential.
//
// The closed lists are the reason to do it here: GitLab reads any
// duo_availability it does not know as never_on, which turns GitLab Duo off
// for the instance and answers 200.
func TestUpdate_ValueASettingDoesNotTake_IsRefusedWithWhatItTakes(t *testing.T) {
	const secret = "s3cr3t-value"
	tests := []struct {
		name    string
		setting string
		value   any
		want    string
	}{
		{name: "off a closed list", setting: "duo_availability", value: secret, want: "duo_availability takes one of always_on, default_on, default_off, never_on"},
		{name: "a flag in text", setting: "duo_custom_flows_availability", value: secret, want: "duo_custom_flows_availability takes true or false"},
		{name: "a credential that is no text", setting: "cube_api_key", value: []any{secret}, want: "cube_api_key takes text, or null to clear it"},
		{name: "a modeled setting in another case", setting: "Duo_Availability", value: secret, want: "Duo_Availability takes one of always_on, default_on, default_off, never_on"},
		{name: "a modeled number in text", setting: "security_scan_stale_after_days", value: secret, want: "security_scan_stale_after_days takes a whole number, or null for the default"},
		{name: "null of a modeled setting it clears nothing of", setting: "duo_code_review_level_allowed", want: "duo_code_review_level_allowed takes true or false"},
		{name: "null where it clears nothing", setting: "dynamic_client_registration_enabled", want: "deletes, in the background, every OAuth application registered that way"},
		{name: "null where the client would drop it", setting: "max_artifacts_size", want: "max_artifacts_size takes no null: send the value it has to hold"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var asked atomic.Bool
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				asked.Store(true)
				testutil.RespondJSON(w, http.StatusOK, settingsJSON)
			}))
			_, err := Update(t.Context(), client, UpdateInput{Settings: map[string]any{"signup_enabled": false, tt.setting: tt.value}})
			if err == nil || asked.Load() {
				t.Fatalf("Update() error = %v with GitLab asked %t, want a refusal before the request", err, asked.Load())
			}
			for _, want := range []string{tt.want, "1 of the 2 keys", "nothing was sent"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Update() error = %q, want it to contain %q", err, want)
				}
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("Update() error = %q, want it not to repeat the value", err)
			}
		})
	}
}

// TestUpdate_OldNameOfASetting_IsRefusedWithTheNameToSend verifies that a
// name GitLab keeps only for the clients that still send it, or declares and
// has no setting for, is refused with the name that works.
func TestUpdate_OldNameOfASetting_IsRefusedWithTheNameToSend(t *testing.T) {
	for old, present := range renamedSettings {
		t.Run(old, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.NotFoundHandler())
			_, err := Update(t.Context(), client, UpdateInput{Settings: map[string]any{old: false}})
			if want := old + ", send " + present; err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("Update() error = %v, want it to contain %q", err, want)
			}
			if _, modeled := modeledSettingKeys()[present]; !modeled {
				t.Errorf("%s is given as the name to send and client-go does not model it", present)
			}
		})
	}
}
