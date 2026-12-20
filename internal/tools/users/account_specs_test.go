// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// account_specs_test.go covers the specs of the account actions: every route
// they project runs against a mock answering as GitLab does, each carries its
// own discovery metadata, the destructive ones are classified so, and the
// value sets GitLab validates reach the input schemas.
package users

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// The bodies the account mock answers with, each the entity GitLab presents.
const (
	accountPreferencesJSON = `{"id":1,"user_id":42,"view_diffs_file_by_file":true,"show_whitespace_in_diffs":false,` +
		`"pass_user_identities_to_ci_jwt":false,"policy_advanced_editor":false,"emoji_skin_tone":"medium",` +
		`"mobile_push_working_hours_enabled":true,"mobile_push_working_hours_start":540,"mobile_push_working_hours_end":1020,` +
		`"mobile_push_working_days":["monday","tuesday"],"mobile_push_working_hours_time_zone":"Europe/Madrid"}`
	accountStatusJSON      = `{"emoji":"coffee","message":"Working","availability":"busy","message_html":"Working","clear_status_at":null}`
	accountCountsJSON      = `{"merge_requests":2,"assigned_issues":3,"assigned_merge_requests":4,"review_requested_merge_requests":5,"todos":6}`
	accountSupportPinJSON  = `{"pin":"123456","expires_at":"2026-12-10T00:00:00Z"}`
	accountUserBasicJSON   = `{"id":7,"username":"alice","public_email":"","name":"Alice | A","state":"active","locked":false,"avatar_url":"https://gitlab.example.com/a.png","web_url":"https://gitlab.example.com/alice"}`
	accountApplicationJSON = `{"id":9,"application_id":"abc123","application_name":"CLI","callback_url":"https://example.com/cb","confidential":true,"scopes":["api","read_user"]}`
	accountAppSecretJSON   = `{"id":9,"application_id":"abc123","application_name":"CLI","callback_url":"https://example.com/cb","confidential":true,"scopes":["api"],"secret":"gloas-secret"}`
	accountPushJSON        = `{"id":11,"created_at":"2026-12-01T10:00:00Z","content_key":"missing"}`
	accountManifestJSON    = `{"latest":{"machines":"3aa16b0f-652e-4850-8429-a00190dac6aa","settings":"uuid-1"},"session":"1"}`
	accountReferencesJSON  = `[{"url":"/api/v4/vscode/settings_sync/v1/resource/settings/uuid-1","created":1764583200}]`
	accountSettingJSON     = `{"content":"{\"editor.fontSize\":14}","version":2,"machineId":"3aa16b0f-652e-4850-8429-a00190dac6aa"}`
)

// newAccountClient answers every account route the way GitLab does.
func newAccountClient(t *testing.T) *gitlabclient.Client {
	t.Helper()
	mux := http.NewServeMux()
	respond := func(pattern string, status int, body string) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) {
			if body == "" {
				w.WriteHeader(status)
				return
			}
			testutil.RespondJSON(w, status, body)
		})
	}
	respond("GET /api/v4/user/preferences", http.StatusOK, accountPreferencesJSON)
	respond("PUT /api/v4/user/preferences", http.StatusOK, accountPreferencesJSON)
	respond("PATCH /api/v4/user/status", http.StatusOK, accountStatusJSON)
	respond("GET /api/v4/user_counts", http.StatusOK, accountCountsJSON)
	respond("GET /api/v4/user/support_pin", http.StatusOK, accountSupportPinJSON)
	respond("POST /api/v4/user/support_pin", http.StatusCreated, accountSupportPinJSON)
	respond("GET /api/v4/users/42/support_pin", http.StatusOK, accountSupportPinJSON)
	respond("POST /api/v4/users/42/support_pin/revoke", http.StatusAccepted, "")
	respond("DELETE /api/v4/users/42/phone_number", http.StatusNoContent, "")
	respond("POST /api/v4/users/7/follow", http.StatusCreated, accountUserBasicJSON)
	respond("POST /api/v4/users/7/unfollow", http.StatusCreated, accountUserBasicJSON)
	respond("GET /api/v4/users/7/followers", http.StatusOK, `[`+accountUserBasicJSON+`]`)
	respond("GET /api/v4/users/7/following", http.StatusOK, `[`+accountUserBasicJSON+`]`)
	respond("GET /api/v4/user/applications", http.StatusOK, `[`+accountApplicationJSON+`]`)
	respond("GET /api/v4/user/applications/9", http.StatusOK, accountApplicationJSON)
	respond("POST /api/v4/user/applications", http.StatusCreated, accountAppSecretJSON)
	respond("PUT /api/v4/user/applications/9", http.StatusOK, accountApplicationJSON)
	respond("DELETE /api/v4/user/applications/9", http.StatusNoContent, "")
	respond("POST /api/v4/user/push_subscriptions", http.StatusCreated, accountPushJSON)
	respond("DELETE /api/v4/user/push_subscriptions", http.StatusNoContent, "")
	respond("GET /api/v4/vscode/settings_sync/v1/manifest", http.StatusOK, accountManifestJSON)
	respond("GET /api/v4/vscode/settings_sync/v1/resource/settings", http.StatusOK, accountReferencesJSON)
	respond("GET /api/v4/vscode/settings_sync/v1/resource/settings/uuid-1", http.StatusOK, accountSettingJSON)
	respond("POST /api/v4/vscode/settings_sync/v1/resource/settings", http.StatusOK, `"OK"`)
	respond("DELETE /api/v4/vscode/settings_sync/v1/collection", http.StatusOK, `"OK"`)
	return testutil.NewTestClient(t, mux)
}

// accountToolArgs are valid arguments for every account action, keyed by its
// individual tool name.
var accountToolArgs = map[string]map[string]any{
	"gitlab_user_preferences_get":              {},
	"gitlab_user_preferences_update":           {"view_diffs_file_by_file": true},
	"gitlab_user_update_status":                {"message": "Working"},
	"gitlab_user_counts":                       {},
	"gitlab_user_support_pin_get":              {},
	"gitlab_user_support_pin_create":           {},
	"gitlab_user_support_pin_get_for_user":     {"user_id": 42},
	"gitlab_user_support_pin_revoke_for_user":  {"user_id": 42},
	"gitlab_user_delete_phone_number":          {"user_id": 42},
	"gitlab_user_follow":                       {"user_id": 7},
	"gitlab_user_unfollow":                     {"user_id": 7},
	"gitlab_user_followers":                    {"user_id": 7},
	"gitlab_user_following":                    {"user_id": 7},
	"gitlab_user_application_list":             {},
	"gitlab_user_application_get":              {"id": 9},
	"gitlab_user_application_create":           {"name": "CLI", "redirect_uri": "https://example.com/cb", "scopes": "api"},
	"gitlab_user_application_update":           {"id": 9, "name": "CLI 2"},
	"gitlab_user_application_delete":           {"id": 9},
	"gitlab_user_push_subscription_register":   {"device_token": "abcdef0123"},
	"gitlab_user_push_subscription_unregister": {"device_token": "abcdef0123"},
	"gitlab_user_vscode_settings_manifest":     {},
	"gitlab_user_vscode_settings_list":         {"resource_name": "settings"},
	"gitlab_user_vscode_settings_get":          {"resource_name": "settings", "id": "uuid-1"},
	"gitlab_user_vscode_settings_update":       {"resource_name": "settings", "content": "{}", "version": 2},
	"gitlab_user_vscode_settings_delete_all":   {},
}

// TestAccountActionSpecs_CallRoutes runs every account action through its
// canonical route against the mock.
func TestAccountActionSpecs_CallRoutes(t *testing.T) {
	specs := accountActionSpecs(newAccountClient(t))
	if len(specs) != len(accountToolArgs) {
		t.Fatalf("accountActionSpecs has %d specs, the argument table %d", len(specs), len(accountToolArgs))
	}
	for _, spec := range specs {
		t.Run(spec.IndividualTool.Name, func(t *testing.T) {
			args, ok := accountToolArgs[spec.IndividualTool.Name]
			if !ok {
				t.Fatalf("no arguments for %s", spec.IndividualTool.Name)
			}
			result, err := spec.Route.Handler(t.Context(), args)
			if err != nil {
				t.Fatalf("Route.Handler error: %v", err)
			}
			if result == nil {
				t.Fatal("Route.Handler returned nil")
			}
		})
	}
}

// TestAccountActionSpecs_ReachTheCatalog verifies ActionSpecs projects every
// account action, so the catalog serves each.
func TestAccountActionSpecs_ReachTheCatalog(t *testing.T) {
	byTool := userSpecsByTool(t, ActionSpecs(newUserActionSpecClient(t)))
	for tool := range accountToolArgs {
		t.Run(tool, func(t *testing.T) {
			if _, ok := byTool[tool]; !ok {
				t.Errorf("ActionSpecs does not project %s", tool)
			}
		})
	}
}

// TestAccountActionSpecs_Metadata holds every account action to metadata of
// its own: a usage line, natural-language aliases that are not the tool
// name, related actions, and the "Returns: … See also: …" description.
func TestAccountActionSpecs_Metadata(t *testing.T) {
	for _, spec := range accountActionSpecs(newAccountClient(t)) {
		tool := spec.IndividualTool.Name
		t.Run(tool, func(t *testing.T) {
			if spec.OwnerPackage != "users" {
				t.Errorf("OwnerPackage = %q, want users", spec.OwnerPackage)
			}
			if spec.Usage == "" || spec.Usage == "Use to execute users domain action." {
				t.Errorf("Usage = %q, want usage written for this action", spec.Usage)
			}
			if len(spec.Aliases) < 2 || slices.Contains(spec.Aliases, tool) {
				t.Errorf("Aliases = %v, want several phrases none of which is the tool name", spec.Aliases)
			}
			if len(spec.RelatedActions) == 0 {
				t.Error("RelatedActions is empty")
			}
			desc := spec.IndividualTool.Description
			if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, "See also:") {
				t.Errorf("Description = %q, want the 'Returns: … See also: …' form", desc)
			}
		})
	}
}

// TestAccountActionSpecs_Destructive verifies exactly the actions that
// remove something or revoke it ask for confirmation.
func TestAccountActionSpecs_Destructive(t *testing.T) {
	destructive := []string{
		"gitlab_user_support_pin_revoke_for_user", "gitlab_user_application_delete", "gitlab_user_delete_phone_number",
		"gitlab_user_push_subscription_unregister", "gitlab_user_vscode_settings_delete_all",
	}
	for _, spec := range accountActionSpecs(newAccountClient(t)) {
		t.Run(spec.IndividualTool.Name, func(t *testing.T) {
			want := slices.Contains(destructive, spec.IndividualTool.Name)
			if spec.Destructive != want {
				t.Errorf("Destructive = %t, want %t", spec.Destructive, want)
			}
		})
	}
}

// TestAccountInputSchemaOverrides_ReachTheSpec verifies the value sets GitLab
// validates reach the served input schema.
func TestAccountInputSchemaOverrides_ReachTheSpec(t *testing.T) {
	byTool := userSpecsByTool(t, accountActionSpecs(newAccountClient(t)))
	tests := []struct {
		tool, property string
		want           []string
	}{
		{"gitlab_user_preferences_update", "emoji_skin_tone", []string{"default", "light", "medium_light", "medium", "medium_dark", "dark"}},
		{"gitlab_user_update_status", "availability", []string{"busy", "not_set"}},
		{"gitlab_user_update_status", "clear_status_after", []string{"30_minutes", "3_hours", "8_hours", "1_day", "3_days", "7_days", "30_days"}},
		{"gitlab_user_push_subscription_register", "platform", []string{"ios", "macos"}},
		{"gitlab_user_push_subscription_register", "apns_environment", []string{"production", "sandbox"}},
		{"gitlab_user_push_subscription_register", "payload_mode", []string{"full", "id_only"}},
		{"gitlab_user_vscode_settings_get", "resource_name", vscodeResourceNames},
	}
	for _, tt := range tests {
		t.Run(tt.tool+" "+tt.property, func(t *testing.T) {
			props, _ := byTool[tt.tool].Route.InputSchema["properties"].(map[string]any)
			prop, _ := props[tt.property].(map[string]any)
			if got := schemaStrings(prop["enum"]); !slices.Equal(got, tt.want) {
				t.Errorf("enum = %v, want %v", prop["enum"], tt.want)
			}
		})
	}
	props, _ := byTool["gitlab_user_preferences_update"].Route.InputSchema["properties"].(map[string]any)
	start, _ := props["mobile_push_working_hours_start"].(map[string]any)
	if start["minimum"] == nil || start["maximum"] == nil {
		t.Errorf("mobile_push_working_hours_start = %v, want a 0 to 1439 range", start)
	}
	days, _ := props["mobile_push_working_days"].(map[string]any)
	items, _ := days["items"].(map[string]any)
	if got := schemaStrings(items["enum"]); len(got) != 7 || got[0] != "monday" {
		t.Errorf("mobile_push_working_days items = %v, want the seven weekdays", items)
	}
}
