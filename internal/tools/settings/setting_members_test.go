// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package settings

import (
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// refusedUpdate runs an update of patch that has to be refused before GitLab
// is asked, and returns the refusal.
func refusedUpdate(t *testing.T, patch map[string]any) string {
	t.Helper()
	var asked atomic.Bool
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Store(true)
		testutil.RespondJSON(w, http.StatusOK, settingsJSON)
	}))
	_, err := Update(t.Context(), client, UpdateInput{Settings: patch})
	if err == nil || asked.Load() {
		t.Fatalf("Update() error = %v with GitLab asked %t, want a refusal before the request", err, asked.Load())
	}
	return err.Error()
}

// TestUpdate_MemberAnObjectSettingDoesNotHave_IsRefused verifies that a
// misspelled member beside one the setting has is refused before anything is
// sent, by its path and with the members there are. GitLab answers it 200 and
// applies the rest, which for a rule with a misspelled through_namespace is
// one that covers everybody.
func TestUpdate_MemberAnObjectSettingDoesNotHave_IsRefused(t *testing.T) {
	tests := []struct {
		name    string
		setting string
		value   string
		want    []string
	}{
		{
			name: "a scheduler limit", setting: "dependency_management_settings",
			value: `{"security_update_scheduler_project_period_in_seconds":600,"security_update_scheduler_max_concurency":5}`,
			want:  []string{"dependency_management_settings has no member security_update_scheduler_max_concurency (it takes security_update_scheduler_max_concurrency, security_update_scheduler_project_period_in_seconds)"},
		},
		{
			name: "the group of an access rule", setting: "duo_namespace_access_rules",
			value: `[{"features":["duo_classic"]},{"features":["duo_agent_platform"],"trough_namespace":{"id":7}}]`,
			want:  []string{"duo_namespace_access_rules[1] has no member trough_namespace (it takes features, through_namespace)"},
		},
		{
			name: "a member of that group", setting: "duo_namespace_access_rules",
			value: `[{"features":[],"through_namespace":{"id":7,"path":"g"}}]`,
			want:  []string{"duo_namespace_access_rules[0].through_namespace has no member path (it takes full_path, id, name)"},
		},
		{
			name: "a client of the Code menu", setting: "code_dropdown_custom_clients",
			value: `[{"name":"Zed","ssh_url":"zed://{url}"}]`,
			want:  []string{"code_dropdown_custom_clients[0] has no member ssh_url (it takes http_url_template, name, ssh_url_template)"},
		},
		{
			name: "an agent", setting: "foundational_agents_statuses",
			value: `[{"reference":"security_analyst","enable":true}]`,
			want:  []string{"foundational_agents_statuses[0] has no member enable (it takes description, enabled, name, reference)"},
		},
		{
			name: "the extension marketplace", setting: "vscode_extension_marketplace",
			value: `{"enabled":true,"presets":"custom"}`,
			want:  []string{"vscode_extension_marketplace has no member presets (it takes custom_values, enabled, preset)"},
		},
		{
			name: "members of it that are settings of their own", setting: "vscode_extension_marketplace",
			value: `{"enabled":true,"extension_host_domain":"ext.example.com","single_origin_fallback_enabled":false}`,
			want: []string{
				"no member extension_host_domain: send the setting vscode_extension_marketplace_extension_host_domain, and ",
				"no member single_origin_fallback_enabled: send the setting vscode_extension_marketplace_single_origin_fallback_enabled.",
			},
		},
		{
			name: "a setting client-go models", setting: "default_branch_protection_defaults",
			value: `{"allow_force_push":false,"developers_can_initial_push":true}`,
			want:  []string{"default_branch_protection_defaults has no member developers_can_initial_push (it takes allow_force_push, allowed_to_merge, allowed_to_push, code_owner_approval_required, developer_can_initial_push)"},
		},
		{
			name: "a level inside it", setting: "default_branch_protection_defaults",
			value: `{"allowed_to_push":[{"access_level":40},{"acces_level":30}]}`,
			want:  []string{"default_branch_protection_defaults.allowed_to_push[1] has no member acces_level (it takes access_level)"},
		},
		{
			name: "a null inside it", setting: "default_branch_protection_defaults",
			value: `{"allow_force_push":null,"allowed_to_merge":[{"access_level":null}]}`,
			want: []string{
				"default_branch_protection_defaults.allow_force_push takes no null",
				"default_branch_protection_defaults.allowed_to_merge[0].access_level takes no null",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			refusal := refusedUpdate(t, map[string]any{"signup_enabled": false, tt.setting: decodedValue(t, tt.value)})
			for _, want := range append(tt.want, "1 of the 2 keys", "dropped without an error", "nothing was sent") {
				if !strings.Contains(refusal, want) {
					t.Errorf("Update() error = %q, want it to contain %q", refusal, want)
				}
			}
		})
	}
}

// TestUpdate_NullInsideAModeledSetting_IsRefused verifies that a null inside a
// map or a list client-go holds as plain values is refused by its path: the
// client would send false, 0 or an empty text in its place.
func TestUpdate_NullInsideAModeledSetting_IsRefused(t *testing.T) {
	tests := []struct{ name, setting, value, want string }{
		{"a Kroki format", "kroki_formats", `{"bpmn":true,"mermaid":null}`, "kroki_formats takes no null inside it (kroki_formats.mermaid)"},
		{"the weights of two storages", "repository_storages_weighted", `{"default":100,"nfs1":null,"nfs2":null}`, "(repository_storages_weighted.nfs1, repository_storages_weighted.nfs2)"},
		{"an entry of a list", "domain_allowlist", `["example.com",null]`, "(domain_allowlist[1])"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			refusal := refusedUpdate(t, map[string]any{"signup_enabled": false, tt.setting: decodedValue(t, tt.value)})
			for _, want := range []string{tt.want, "1 of the 2 keys", "Values that cannot be sent", "nothing was sent"} {
				if !strings.Contains(refusal, want) {
					t.Errorf("Update() error = %q, want it to contain %q", refusal, want)
				}
			}
		})
	}
}

// TestUpdate_MembersAnObjectSettingHas_AreSent verifies that the check takes
// every member there is: a list of agents as GitLab answers it, a member of
// default_branch_protection_defaults in the case client-go reads it in, and
// what the server leaves to GitLab, the members of custom_values and an
// unknown restriction on signing in, which GitLab refuses by name.
func TestUpdate_MembersAnObjectSettingHas_AreSent(t *testing.T) {
	tests := []struct {
		name    string
		setting string
		value   string
		sent    string
	}{
		{
			name: "agents as they were read", setting: "foundational_agents_statuses",
			value: `[{"reference":"security_analyst","name":"Security Analyst","description":"Triages.","enabled":null}]`,
		},
		{
			name: "every member of the default protection", setting: "default_branch_protection_defaults",
			value: `{"allow_force_push":false,"allowed_to_merge":[{"access_level":40}],"allowed_to_push":[],"code_owner_approval_required":true,"developer_can_initial_push":false}`,
		},
		{
			name: "a member in another case", setting: "default_branch_protection_defaults",
			value: `{"Allow_Force_Push":true}`, sent: `{"allow_force_push":true}`,
		},
		{
			name: "the values of a custom marketplace", setting: "vscode_extension_marketplace",
			value: `{"preset":"custom","custom_values":{"service_url":"https://ext.example.com/api","another":"x"}}`,
		},
		{name: "the formats Kroki draws", setting: "kroki_formats", value: `{"bpmn":true,"mermaid":false}`},
		{name: "a restriction this server does not list", setting: "sign_in_restrictions", value: `{"another":true}`},
		{name: "the limits of the workers", setting: "resource_usage_limits", value: `{"rules":[]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := decodedValue(t, tt.value)
			if tt.sent != "" {
				want = decodedValue(t, tt.sent)
			}
			if body := updateBody(t, map[string]any{tt.setting: decodedValue(t, tt.value)}); !reflect.DeepEqual(body[tt.setting], want) {
				t.Errorf("GitLab was sent %v, want %v", body[tt.setting], want)
			}
		})
	}
}

// memberParams adds the params the live record would spell the members of a
// setting with, setting[member] and setting[member][member], to params.
func memberParams(param string, spec settingSpec, params map[string]struct{}) {
	for name, member := range spec.members {
		nested := param + "[" + name + "]"
		params[nested] = struct{}{}
		memberParams(nested, member, params)
	}
}

// TestSettingMembers_AreTheOnesTheUpdateRouteDeclares holds the members this
// server refuses any other than to the nested params the pinned live record
// says PUT /application/settings declares, in both directions: a member GitLab
// adds is refused by this server until the table has it.
//
// Two settings are left out because the route declares them as a bare object,
// so the record says nothing of their members: the agents' statuses, and the
// restrictions on signing in, whose unknown members GitLab refuses itself.
func TestSettingMembers_AreTheOnesTheUpdateRouteDeclares(t *testing.T) {
	bare := []string{"foundational_agents_statuses", "sign_in_restrictions"}
	declared := map[string]struct{}{}
	for param := range declaredUpdateParams(t) {
		if setting, _, nested := strings.Cut(param, "["); nested {
			declared[param] = struct{}{}
			if slices.Contains(bare, setting) {
				t.Errorf("the route declares %s, so hold the members of %s to the record", param, setting)
			}
		}
	}

	listed := map[string]struct{}{}
	for _, table := range []map[string]settingSpec{unmodeledSettings, modeledObjects} {
		for name, spec := range table {
			if !slices.Contains(bare, name) {
				memberParams(name, spec, listed)
			}
		}
	}
	if len(declared) == 0 || !maps.Equal(declared, listed) {
		t.Errorf("the members this server takes are %v\nwant the ones the route declares: %v", slices.Sorted(maps.Keys(listed)), slices.Sorted(maps.Keys(declared)))
	}
}

// openObjects returns the paths of the objects a schema property describes
// with neither the members they have nor leave to have any other.
func openObjects(path string, property map[string]any) []string {
	var found []string
	members, named := property["properties"].(map[string]any)
	_, open := property["additionalProperties"]
	if property["type"] == "object" && !named && !open {
		found = append(found, path)
	}
	for _, name := range slices.Sorted(maps.Keys(members)) {
		member, _ := members[name].(map[string]any)
		found = append(found, openObjects(path+"."+name, member)...)
	}
	if element, isList := property["items"].(map[string]any); isList {
		found = append(found, openObjects(path+"[]", element)...)
	}
	return found
}

// TestSettingSpecSchema_AnObjectOfUnknownMembers_ClaimsNoProperties verifies
// that an object whose members this server does not know is described with no
// properties at all, rather than with an empty set that would say it has none.
func TestSettingSpecSchema_AnObjectOfUnknownMembers_ClaimsNoProperties(t *testing.T) {
	if schema := (settingSpec{kind: kindObject}).schema(); !reflect.DeepEqual(schema, map[string]any{"type": "object"}) {
		t.Errorf("schema() = %v, want an object and nothing more", schema)
	}
}

// TestUpdateSettingsProperties_AnObject_NamesItsMembers verifies that no
// setting is served as an object that says nothing of its members. The
// individual surface closes every object to the members it names, so such a
// setting took nothing but an empty object there.
func TestUpdateSettingsProperties_AnObject_NamesItsMembers(t *testing.T) {
	properties := UpdateSettingsProperties()
	for name := range properties {
		t.Run(name, func(t *testing.T) {
			property, _ := properties[name].(map[string]any)
			if found := openObjects(name, property); len(found) > 0 {
				t.Errorf("the schema describes %v as an object and names no member of it", found)
			}
		})
	}
	restrictions, _ := properties["sign_in_restrictions"].(map[string]any)
	members, _ := restrictions["properties"].(map[string]any)
	if len(members) != 5 || !reflect.DeepEqual(members["email_otp_enabled"], map[string]any{"type": "boolean"}) {
		t.Errorf("the schema gives sign_in_restrictions the members %v, want its five, each true or false", members)
	}
}
