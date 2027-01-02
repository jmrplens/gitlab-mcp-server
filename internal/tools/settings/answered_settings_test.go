// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package settings

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// answering is a GitLab that answers the settings route with answer.
func answering(answer string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, answer)
	})
}

// TestSettings_CredentialsOfTheAnswer_AreHidden verifies that neither the read
// nor the update publishes a credential GitLab sends back, the ones inside an
// object and inside a URL included, whether or not the setting's name says it
// holds one, and that a setting only named after a credential keeps its value.
func TestSettings_CredentialsOfTheAnswer_AreHidden(t *testing.T) {
	const answer = `{
		"akismet_api_key": "s3cr3t",
		"cube_api_key": "s3cr3t",
		"runners_registration_token": "s3cr3t",
		"secret_detection_service_url": "https://u:s3cr3t@detect.example.com",
		"elasticsearch_url": ["https://u:s3cr3t@es.example.com"],
		"ci_telemetry_otel_endpoint": "https://u:s3cr3t@otel.example.com/x",
		"product_analytics_data_collector_host": "https://u:s3cr3t@collector.example.com",
		"vscode_extension_marketplace": {"custom_values": {"service_url": "https://u:s3cr3t@ext.example.com"}},
		"slack_app_secret": "",
		"eks_secret_access_key": null,
		"password_authentication_enabled_for_web": true,
		"minimum_password_length": 12,
		"personal_access_token_prefix": "glpat-",
		"instance_token_prefix": "gl",
		"granular_tokens_enforced_after": "2027-01-31",
		"sentry_clientside_dsn": "https://public@sentry.example.com/1",
		"home_page_url": "https://example.com/start"
	}`
	want := map[string]any{
		"akismet_api_key":                         "REDACTED",
		"cube_api_key":                            "REDACTED",
		"runners_registration_token":              "REDACTED",
		"secret_detection_service_url":            "https://REDACTED@detect.example.com",
		"elasticsearch_url":                       []any{"https://REDACTED@es.example.com"},
		"ci_telemetry_otel_endpoint":              "https://REDACTED@otel.example.com/x",
		"product_analytics_data_collector_host":   "https://REDACTED@collector.example.com",
		"vscode_extension_marketplace":            map[string]any{"custom_values": map[string]any{"service_url": "https://REDACTED@ext.example.com"}},
		"slack_app_secret":                        "",
		"eks_secret_access_key":                   nil,
		"password_authentication_enabled_for_web": true,
		"minimum_password_length":                 float64(12),
		"personal_access_token_prefix":            "glpat-",
		"instance_token_prefix":                   "gl",
		"granular_tokens_enforced_after":          "2027-01-31",
		"sentry_clientside_dsn":                   "https://public@sentry.example.com/1",
		"home_page_url":                           "https://example.com/start",
	}
	client := testutil.NewTestClient(t, answering(answer))

	read, err := Get(t.Context(), client, GetInput{})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	updated, err := Update(t.Context(), client, UpdateInput{Settings: map[string]any{"cube_api_key": "s3cr3t"}})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	for name, got := range map[string]map[string]any{"read": read.Settings, "update": updated.Settings} {
		t.Run(name, func(t *testing.T) {
			if !reflect.DeepEqual(got, want) {
				t.Errorf("settings =\n%v\nwant\n%v", got, want)
			}
		})
	}
	if len(updated.Unconfirmed) != 0 {
		t.Errorf("Unconfirmed = %v, want none: a hidden credential is one GitLab answered with", updated.Unconfirmed)
	}
}

// TestSettings_CodeMenuTemplates_AreReadAndSentBack verifies that the URL
// templates of the Code menu's clients are shown as the instance has them, the
// {url} placeholder in a query value included, and that the list read is one
// the update takes: a client is added or removed by sending the whole list.
func TestSettings_CodeMenuTemplates_AreReadAndSentBack(t *testing.T) {
	const clients = `[
		{"name": "Zed", "ssh_url_template": "zed://git/clone?repo={url}"},
		{"name": "VSCodium", "http_url_template": "vscodium://vscode.git/clone?url={url}&ref=main"}
	]`
	const key = "code_dropdown_custom_clients"
	client := testutil.NewTestClient(t, answering(`{"code_dropdown_custom_clients": `+clients+`}`))

	read, err := Get(t.Context(), client, GetInput{Names: []string{key}})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if want := decodedValue(t, clients); !reflect.DeepEqual(read.Settings[key], want) {
		t.Fatalf("%s = %v, want %v", key, read.Settings[key], want)
	}
	if body := updateBody(t, read.Settings); !reflect.DeepEqual(body[key], read.Settings[key]) {
		t.Errorf("GitLab was sent %v, want the list as it was read", body[key])
	}
}

// TestUpdate_ValueAnAnswerHid_IsRefused verifies that a value this server put
// in a credential's place is refused when it comes back in a patch, which
// would otherwise store the marker as the credential.
func TestUpdate_ValueAnAnswerHid_IsRefused(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value any
	}{
		{name: "a setting client-go models", key: "akismet_api_key", value: "REDACTED"},
		{name: "a setting client-go does not model", key: "cube_api_key", value: "REDACTED"},
		{name: "inside a URL", key: "external_pipeline_validation_service_url", value: "https://REDACTED@ci.example.com"},
		{name: "inside URLs in one text", key: "elasticsearch_url", value: "https://es.example.com, https://REDACTED@es2.example.com"},
		{name: "inside a list", key: "elasticsearch_url", value: []any{"https://REDACTED@es.example.com"}},
		{name: "inside an object", key: "vscode_extension_marketplace", value: map[string]any{"custom_values": map[string]any{"service_url": "https://REDACTED@ext.example.com"}}},
		{name: "as the password of a URL", key: "kroki_url", value: "https://user:REDACTED@kroki.example.com"},
		{name: "as a query value", key: "home_page_url", value: "https://example.com/?a=1&token=REDACTED"},
		{name: "as the fragment", key: "home_page_url", value: "https://example.com/#REDACTED"},
		{name: "inside a list with no spaces", key: "elasticsearch_url", value: "https://es.example.com,https://REDACTED@es2.example.com"},
		{name: "in a URL that does not parse", key: "home_page_url", value: "https://example.com:port/?token=REDACTED"},
		{name: "as the first address of a list", key: "elasticsearch_url", value: "REDACTED,https://es2.example.com:9200"},
		{name: "as the last address of a list", key: "elasticsearch_url", value: "https://es2.example.com:9200,REDACTED"},
		{name: "as an address of a list with spaces", key: "elasticsearch_url", value: publishedText("http://user:pa%ss@es1:9200, http://es2:9200")},
		{name: "as every address of a list", key: "elasticsearch_url", value: publishedText("http://user:pa%ss@es1:9200,http://user:pa%ss@es2:9200")},
		{name: "as a query value after one with a comma", key: "home_page_url", value: "https://h.example/?ids=1,2&token=REDACTED"},
		{name: "in an address with no scheme", key: "grafana_url", value: publishedSettings(map[string]any{"grafana_url": "/-/grafana?orgId=1"})["grafana_url"]},
		{name: "as the fragment of an address with no scheme", key: "grafana_url", value: publishedSettings(map[string]any{"grafana_url": "/-/grafana#a"})["grafana_url"]},
		{name: "as the user of an address with no scheme", key: "grafana_url", value: publishedSettings(map[string]any{"grafana_url": "//user:pw@grafana.example.com/x"})["grafana_url"]},
		{name: "as the password of an address with no scheme", key: "grafana_url", value: " //user:REDACTED@grafana.example.com "},
		{name: "as a query value of a Markdown link", key: "help_page_text", value: "See [the guide](https://docs.example/guide?token=REDACTED)"},
		{name: "as the user of a bracketed link", key: "help_page_text", value: "See <https://REDACTED@docs.example/guide>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var asked atomic.Bool
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				asked.Store(true)
				testutil.RespondJSON(w, http.StatusOK, settingsJSON)
			}))
			_, err := Update(t.Context(), client, UpdateInput{Settings: map[string]any{tt.key: tt.value}})
			if err == nil || asked.Load() {
				t.Fatalf("Update() error = %v with GitLab asked %t, want a refusal before the request", err, asked.Load())
			}
			if want := "send the value it stands for: " + tt.key; !strings.Contains(err.Error(), want) {
				t.Errorf("Update() error = %q, want it to contain %q", err, want)
			}
		})
	}
}

// publishedText is what an answer shows of a setting holding text.
func publishedText(text string) any {
	const key = "elasticsearch_url"
	return publishedSettings(map[string]any{key: text})[key]
}

// TestUpdate_TextThatMentionsTheMarker_IsSent verifies that prose holding the
// marker's word is a text like any other, and so is a link that holds it where
// no answer of this server puts it.
func TestUpdate_TextThatMentionsTheMarker_IsSent(t *testing.T) {
	for _, text := range []string{
		"Names in this report are REDACTED.",
		"See https://docs.example/REDACTED/guide",
		"See [the guide](https://docs.example/REDACTED/guide)",
		"See <https://docs.example/REDACTED/guide>",
		"See [https://REDACTED.example](https://docs.example/@REDACTED)",
		"See https://docs.example/a?b=1#c=REDACTED",
		"What is ?topic=REDACTED for",
		"See https://docs.example/guide#REDACTED-values",
		"See https://docs.example/guide?topic=REDACTED-values",
		"See https://REDACTED.example/guide,or ask",
		"See https://docs.example/guide, REDACTED, or ask",
		"INTERNAL,REDACTED,SECRET",
		"// REDACTED@example.com",
		"//REDACTED.example.com/guide",
	} {
		t.Run(text, func(t *testing.T) {
			if body := updateBody(t, map[string]any{"help_page_text": text}); body["help_page_text"] != text {
				t.Errorf("GitLab was sent %v, want the text as written", body)
			}
		})
	}
}

// TestUpdate_SettingsTheAnswerDoesNotShow_AreNamed verifies that an update
// names the settings GitLab's answer does not hold as they were sent, which is
// all GitLab says of a setting it dropped for want of a license, and that a
// value GitLab only writes in another form is not one of them.
func TestUpdate_SettingsTheAnswerDoesNotShow_AreNamed(t *testing.T) {
	const answer = `{
		"signup_enabled": false,
		"duo_chat_expiration_days": 30,
		"gitea_import_limit": "7",
		"bitbucket_server_import_limit": 9,
		"duo_availability": "default_on",
		"duo_chat_expiration_column": "created_at",
		"oauth_access_token_expires_in": 7200,
		"enabled_git_access_protocol": "",
		"commit_email_hostname": "users.noreply.gitlab.example.com",
		"security_scan_stale_after_days": 90,
		"jira_forge_app_id": "",
		"max_personal_access_token_lifetime": 90,
		"max_ssh_key_lifetime": null,
		"home_page_url": "https://example.com/",
		"default_branch_name": "main",
		"dependency_management_settings": null,
		"vscode_extension_marketplace": {"enabled": true, "preset": "open_vsx"},
		"iframe_rendering_allowlist": ["www.youtube.com"]
	}`
	client := testutil.NewTestClient(t, answering(answer))
	out, err := Update(t.Context(), client, UpdateInput{Settings: map[string]any{
		"Signup_Enabled":                     false,
		"auto_duo_code_review_enabled":       true,
		"duo_chat_expiration_days":           float64(60),
		"gitea_import_limit":                 float64(7),
		"bitbucket_server_import_limit":      float64(9),
		"duo_availability":                   "never_on",
		"duo_chat_expiration_column":         "created_at",
		"oauth_access_token_expires_in":      nil,
		"enabled_git_access_protocol":        "all",
		"commit_email_hostname":              "",
		"security_scan_stale_after_days":     nil,
		"jira_forge_app_id":                  nil,
		"max_personal_access_token_lifetime": nil,
		"max_ssh_key_lifetime":               nil,
		"home_page_url":                      "https://example.com",
		"dependency_management_settings":     map[string]any{},
		"vscode_extension_marketplace":       map[string]any{"enabled": true},
		"iframe_rendering_allowlist":         []any{"youtube"},
	}})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	want := []string{"auto_duo_code_review_enabled", "duo_availability", "duo_chat_expiration_days", "max_personal_access_token_lifetime", "oauth_access_token_expires_in"}
	if !slices.Equal(out.Unconfirmed, want) {
		t.Errorf("Unconfirmed = %v, want %v", out.Unconfirmed, want)
	}

	text := markdownText(t, FormatUpdateMarkdown(out))
	for _, part := range append(want, "does not show") {
		t.Run(part, func(t *testing.T) {
			if !strings.Contains(text, part) {
				t.Errorf("the card is %q, want it to contain %q", text, part)
			}
		})
	}
}

// TestUnconfirmedSettings_AnswersThatDiffer_AreNamedUnlessTheyCanBeTheSame
// verifies each way an answer can differ from what was sent: the three settings
// GitLab writes back as something else are excused only for the value it does
// that to, nothing where something was sent is a sign of a dropped setting, and
// a value answered in another kind says nothing.
func TestUnconfirmedSettings_AnswersThatDiffer_AreNamedUnlessTheyCanBeTheSame(t *testing.T) {
	for _, tt := range []struct {
		name, setting  string
		sent, answered any
		want           bool
	}{
		{"a default asked back by null", "security_scan_stale_after_days", nil, float64(90), false},
		{"a value on a setting null puts back", "security_scan_stale_after_days", float64(30), float64(90), true},
		{"an empty hostname answered with the default", "commit_email_hostname", "", "users.noreply.example.com", false},
		{"a hostname answered empty", "commit_email_hostname", "mail.example.com", "", true},
		{"every protocol answered empty", "enabled_git_access_protocol", "all", "", false},
		{"every protocol answered with one, a text on no closed list", "enabled_git_access_protocol", "all", "ssh", false},
		{"one protocol answered empty", "enabled_git_access_protocol", "ssh", "", true},
		{"a flag answered null", "auto_duo_code_review_enabled", true, nil, true},
		{"a flag answered in another kind", "auto_duo_code_review_enabled", true, "yes", false},
		{"megabytes answered in bytes", "repository_size_limit", float64(10), float64(10485760), false},
		{"no limit answered as none", "repository_size_limit", float64(0), float64(0), false},
		{"megabytes answered as the number that was sent", "repository_size_limit", float64(10), float64(10), true},
		{"a size nobody can read", "repository_size_limit", "10", float64(10485760), false},
		{"an empty list answered empty", "iframe_rendering_allowlist", []any{}, []any{}, false},
		{"an empty list answered with entries", "iframe_rendering_allowlist", []any{}, []any{"youtube"}, true},
		{"an empty list answered null", "iframe_rendering_allowlist", []any{}, nil, false},
		{"a list with entries answered null", "iframe_rendering_allowlist", []any{"youtube"}, nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := unconfirmedSettings(map[string]any{tt.setting: tt.sent}, map[string]any{tt.setting: tt.answered})
			if (len(got) == 1) != tt.want {
				t.Errorf("unconfirmedSettings(%v answered as %v) = %v, want it named: %t", tt.sent, tt.answered, got, tt.want)
			}
		})
	}
}

// TestGet_Names_NarrowsTheAnswerAndSaysWhatTheSettingsDo verifies that a read
// of named settings answers with the ones whose name holds one of the parts,
// and with what this server knows of them, a setting GitLab does not send back
// included.
func TestGet_Names_NarrowsTheAnswerAndSaysWhatTheSettingsDo(t *testing.T) {
	const answer = `{
		"signup_enabled": true,
		"password_authentication_enabled_for_web": true,
		"password_authentication_enabled_for_git": false,
		"disable_feed_token": false,
		"cube_api_key": "s3cr3t"
	}`
	client := testutil.NewTestClient(t, answering(answer))
	client.SetTier(edition.Ultimate)

	out, err := Get(t.Context(), client, GetInput{Names: []string{" Password_Authentication_Enabled_for ", "cube_api_key", "invite_members", ""}})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	wantSettings := map[string]any{
		"password_authentication_enabled_for_web": true,
		"password_authentication_enabled_for_git": false,
		"cube_api_key": "REDACTED",
	}
	if !reflect.DeepEqual(out.Settings, wantSettings) {
		t.Errorf("Settings = %v, want %v", out.Settings, wantSettings)
	}
	wantAbout := map[string]string{
		"password_authentication_enabled_for_web": guardedSettings["password_authentication_enabled_for_web"].describe(),
		"password_authentication_enabled_for_git": guardedSettings["password_authentication_enabled_for_git"].describe(),
		"cube_api_key":           unmodeledSettings["cube_api_key"].describe(),
		"disable_invite_members": unmodeledSettings["disable_invite_members"].describe(),
	}
	if !reflect.DeepEqual(out.About, wantAbout) {
		t.Errorf("About = %v, want %v", out.About, wantAbout)
	}

	text := markdownText(t, FormatGetMarkdown(out))
	for _, part := range []string{"- **password_authentication_enabled_for_git**: ❌", "- **cube_api_key**: REDACTED", "GitLab does not send this one back."} {
		t.Run(part, func(t *testing.T) {
			if !strings.Contains(text, part) {
				t.Errorf("the card is %q, want it to contain %q", text, part)
			}
		})
	}
	if strings.Contains(text, "remaining keys") {
		t.Errorf("the card is %q, want no count of settings it leaves out", text)
	}
}

// TestGet_NamesTheServerDoesNotDescribe_AreListed verifies that a read of
// named settings lists the ones it has no description of, one the update takes
// and GitLab does not send back included and one the update refuses left out,
// so a missing description never reads as a setting that does nothing.
func TestGet_NamesTheServerDoesNotDescribe_AreListed(t *testing.T) {
	client := testutil.NewTestClient(t, answering(`{
		"max_artifacts_size": 100,
		"enforce_terms": false,
		"performance_bar_allowed_group_id": 7
	}`))
	out, err := Get(t.Context(), client, GetInput{Names: []string{"max_artifacts_size", "enforce_terms", "performance_bar_allowed_group", "help_text"}})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	want := []string{"max_artifacts_size", "performance_bar_allowed_group_id", "performance_bar_allowed_group_path"}
	if !slices.Equal(out.Undescribed, want) {
		t.Errorf("Undescribed = %v, want %v", out.Undescribed, want)
	}
	if len(out.About) != 1 || out.About["enforce_terms"] == "" {
		t.Errorf("About = %v, want enforce_terms alone", out.About)
	}
	text := markdownText(t, FormatGetMarkdown(out))
	if said := "has no description of these: " + strings.Join(want, "; "); !strings.Contains(text, said) {
		t.Errorf("the card is %q, want it to contain %q", text, said)
	}
}

// TestGet_OneNamedSettingTheServerDoesNotDescribe_IsAnswered verifies that a
// read answered by one setting alone, which this server has no description of,
// is an answer: the setting is counted once among the values and once among
// the undescribed, and the two must not read as nothing found.
func TestGet_OneNamedSettingTheServerDoesNotDescribe_IsAnswered(t *testing.T) {
	client := testutil.NewTestClient(t, answering(`{"max_artifacts_size": 100}`))
	out, err := Get(t.Context(), client, GetInput{Names: []string{"max_artifacts_size"}})
	if err != nil {
		t.Fatalf("Get() error = %v, want the setting", err)
	}
	if want := map[string]any{"max_artifacts_size": float64(100)}; !reflect.DeepEqual(out.Settings, want) {
		t.Errorf("Settings = %v, want %v", out.Settings, want)
	}
	if want := []string{"max_artifacts_size"}; len(out.About) != 0 || !slices.Equal(out.Undescribed, want) {
		t.Errorf("About = %v and Undescribed = %v, want nothing and %v", out.About, out.Undescribed, want)
	}
}

// TestFormatGetMarkdown_NamedSettings_ShowsEveryOneAsked verifies the card of a
// read of named settings: a setting with nothing in it is a row that says so,
// since it was asked for, an object is the JSON it arrived as, and what the
// server knows of them follows.
func TestFormatGetMarkdown_NamedSettings_ShowsEveryOneAsked(t *testing.T) {
	out := GetOutput{
		Settings: map[string]any{
			"duo_custom":  map[string]any{"a": true},
			"duo_enabled": false,
			"duo_text":    nil,
		},
		About: map[string]string{"duo_enabled": "Takes true or false. Turns Duo on."},
	}
	want := "## Application Settings\n\n" +
		"### Values\n\n" +
		"- **duo_custom**: `{\"a\":true}`\n" +
		"- **duo_enabled**: ❌\n" +
		"- **duo_text**: not set\n\n" +
		"### What they do\n\n" +
		"- **duo_enabled**: Takes true or false. Turns Duo on.\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'admin.settings_update' to change one of these settings\n"
	if got := markdownText(t, FormatGetMarkdown(out)); got != want {
		t.Errorf("FormatGetMarkdown() =\n%q\nwant\n%q", got, want)
	}
}

// TestFormatNamedSettingsCard_NothingToShow_OpensNoSection verifies that a
// named read with no value or no description to show leaves out the section it
// would have filled, since a heading with nothing under it reads as a setting
// that says nothing.
func TestFormatNamedSettingsCard_NothingToShow_OpensNoSection(t *testing.T) {
	for _, tt := range []struct {
		name          string
		out           GetOutput
		has, hasNotIn string
	}{
		{"no value", GetOutput{About: map[string]string{"duo_enabled": "Turns Duo on."}}, "### What they do", "### Values"},
		{"no description", GetOutput{Settings: map[string]any{"duo_enabled": true}}, "### Values", "### What they do"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if card := formatNamedSettingsCard(tt.out, ""); !strings.Contains(card, tt.has) || strings.Contains(card, tt.hasNotIn) {
				t.Errorf("the card is\n%s\nwant %q and no %q", card, tt.has, tt.hasNotIn)
			}
		})
	}
}

// TestGet_NamesNoSettingHas_IsRefused verifies that a read of a name nothing
// answers to says so, instead of an empty answer that reads as an instance
// with nothing set.
func TestGet_NamesNoSettingHas_IsRefused(t *testing.T) {
	client := testutil.NewTestClient(t, answering(settingsJSON))
	_, err := Get(t.Context(), client, GetInput{Names: []string{"two_factors_of", "zzz"}})
	if err == nil || !strings.Contains(err.Error(), "two_factors_of; zzz") {
		t.Errorf("Get() error = %v, want it to name what was asked for", err)
	}
}

// TestGet_WithoutNames_SaysNothingAboutTheSettings verifies that a read of
// every setting carries no description, which would double its length.
func TestGet_WithoutNames_SaysNothingAboutTheSettings(t *testing.T) {
	client := testutil.NewTestClient(t, answering(settingsJSON))
	for name, names := range map[string][]string{"none": nil, "only blanks": {" ", ""}} {
		t.Run(name, func(t *testing.T) {
			out, err := Get(t.Context(), client, GetInput{Names: names})
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			if out.About != nil || len(out.Settings) == 0 {
				t.Errorf("Get() answered %d settings and about %v, want every setting and nothing about them", len(out.Settings), out.About)
			}
		})
	}
}

// TestUpdateSettingsProperties_TakeWhatTheHandlerTakes verifies the types of
// the settings the served schema names: null is in one exactly where the
// handler takes null, since a schema stricter than the handler refuses the
// call before it, and where it is, the null is in the body GitLab is sent,
// alone and beside another setting. A list says what it holds, without which
// a function calling API refuses the whole tool list.
func TestUpdateSettingsProperties_TakeWhatTheHandlerTakes(t *testing.T) {
	properties := UpdateSettingsProperties()
	for name := range properties {
		t.Run(name+" null", func(t *testing.T) {
			property, _ := properties[name].(map[string]any)
			types, isList := property["type"].([]any)
			refused := unsendableSettings(map[string]any{name: nil})
			takes := isList && slices.Contains(types, any("null"))
			if takes != (refused.count() == 0) {
				t.Fatalf("the schema types %s as %v, want null in it only where the handler takes null", name, property["type"])
			}
			if !takes {
				return
			}
			for how, patch := range map[string]map[string]any{
				"alone":                  {name: nil},
				"beside another setting": {name: nil, "user_oauth_applications": false},
			} {
				t.Run(how, func(t *testing.T) {
					if body := updateBody(t, patch); !reflect.DeepEqual(body, patch) {
						t.Errorf("GitLab is sent %v, want %v", body, patch)
					}
				})
			}
		})
	}
	for _, name := range []string{"max_personal_access_token_lifetime", "max_ssh_key_lifetime"} {
		t.Run(name+" can be lifted", func(t *testing.T) {
			property, _ := properties[name].(map[string]any)
			if want := []any{"null", "integer"}; !reflect.DeepEqual(property["type"], want) {
				t.Errorf("the schema types %s as %v, want %v: null is the only way to lift it", name, property["type"], want)
			}
		})
	}
	sources, _ := properties["disabled_oauth_sign_in_sources"].(map[string]any)
	if want := map[string]any{"type": "string"}; !reflect.DeepEqual(sources["items"], want) {
		t.Errorf("the schema describes the elements of disabled_oauth_sign_in_sources as %v, want %v", sources["items"], want)
	}
}

// TestUpdateSettingsProperties_WhatCutsPeopleOff_IsSaid verifies the effect on
// people and programs each of these settings has in GitLab 19.7's source, in
// the description a model reads before it writes the patch. None of their names
// says it. The phrase of authorized_keys_enabled ends with its full stop,
// because the description once went on to say that a removed key keeps
// working, which it does not.
func TestUpdateSettingsProperties_WhatCutsPeopleOff_IsSaid(t *testing.T) {
	properties := UpdateSettingsProperties()
	for name, effect := range map[string]string{
		"authorized_keys_enabled":                                       "a key added from then on does not work.",
		"auto_ban_user_on_excessive_projects_download":                  "but administrators and the users in git_rate_limit_users_allowlist",
		"deactivate_dormant_users":                                      "The API and Git refuse them",
		"deletion_adjourned_period":                                     "already marked for longer",
		"disable_admin_oauth_scopes":                                    "Stops administrators from authorizing",
		"disable_password_authentication_for_users_with_sso_identities": "and the password for Git over HTTP(S) too, while access tokens keep working",
		"disable_personal_access_tokens":                                "every personal, project, group and impersonation access token of the instance, those of service accounts included",
		"ed25519_key_restriction":                                       "Keys in use that fall short are refused too",
		"email_confirmation_setting":                                    "refuses the sign-in, the API and Git to every user who has not",
		"email_otp_enabled":                                             "Git then refuses the password of a user the code is required of, while access tokens keep working",
		"enabled_git_access_protocol":                                   "every clone and push",
		"enforce_ci_inbound_job_token_scope_enabled":                    "allowlist",
		"enforce_email_subaddress_restrictions":                         "bans every active user who shares that address with a user being banned",
		"enforce_granular_tokens":                                       "cannot be rotated from then on",
		"enforce_terms":                                                 "administrators included",
		"external_authorization_service_enabled": "only administrators, auditors and organization owners open one. " +
			"Deploy tokens and deploy keys stop working, and allow_deploy_tokens_and_keys_with_external_authn keeps them only while that URL is empty. " +
			"True needs external_authorization_service_default_label, in the patch or set before.",
		"granular_tokens_enforced_after":                    "today or later",
		"inactive_resource_access_tokens_delete_after_days": "deleted with its bot user",
		"max_ssh_key_lifetime":                              "Refuses every SSH key in use",
		"mldsa44_ed25519_key_restriction":                   "Keys in use that fall short are refused too",
		"password_authentication_enabled_for_web":           "passwords and passkeys",
		"require_admin_two_factor_authentication":           "Git then refuses their password too",
		"require_email_verification_on_account_locked":      "The API and Git refuse a locked user too",
		"require_two_factor_authentication":                 "Git then refuses their password too",
		"sign_in_restrictions":                              "requires that code of every user who signs in with a password",
		"unique_ips_limit_enabled":                          "on every address, those already in use",
	} {
		t.Run(name, func(t *testing.T) {
			property, _ := properties[name].(map[string]any)
			if said, _ := property["description"].(string); !strings.Contains(said, effect) {
				t.Errorf("the schema describes %s as %q, want %q in it", name, said, effect)
			}
		})
	}
}

// TestUpdateSettingsProperties_WhereGitLabIgnoresOne_IsSaid verifies that the
// served description of a setting says where GitLab 19.7 ignores or refuses it:
// the two client-go models that depend on a site or on another setting, and
// the rows of the table that name what they need, which reach the schema.
func TestUpdateSettingsProperties_WhereGitLabIgnoresOne_IsSaid(t *testing.T) {
	properties := UpdateSettingsProperties()
	for name, need := range map[string]string{
		"deactivate_dormant_users":                  "Ignored on GitLab.com.",
		"delete_unconfirmed_users":                  "GitLab refuses true while email_confirmation_setting is off.",
		"duo_code_review_default_level":             "GitLab drops it unless GitLab Duo features,",
		"ml_experiment_tracking_run_retention_days": "only while GitLab's ml_delete_expired_experiment_runs feature flag is on.",
	} {
		t.Run(name, func(t *testing.T) {
			property, _ := properties[name].(map[string]any)
			if said, _ := property["description"].(string); !strings.Contains(said, need) {
				t.Errorf("the schema describes %s as %q, want %q in it", name, said, need)
			}
		})
	}
}

// TestUpdateSettingsProperties_NamesWhatLocksPeopleOut verifies the part of
// the served schema that names settings: every setting that can lock people
// out or destroy data says so there, and every closed list is an enum, so a
// model reads both before it writes the patch.
func TestUpdateSettingsProperties_NamesWhatLocksPeopleOut(t *testing.T) {
	properties := UpdateSettingsProperties()
	modeled := modeledSettingKeys()
	for name, spec := range guardedSettings {
		t.Run(name, func(t *testing.T) {
			property, _ := properties[name].(map[string]any)
			if property["description"] != spec.does() || spec.about == "" {
				t.Errorf("the schema describes %s as %v, want %q", name, property["description"], spec.does())
			}
			if _, ok := modeled[name]; !ok {
				t.Errorf("client-go does not model %s, whose description belongs in unmodeledSettings", name)
			}
			if _, ok := undeclaredSettingKeys[name]; ok {
				t.Errorf("GitLab's update route does not take %s", name)
			}
		})
	}
	for _, name := range guardedUnmodeledSettings {
		t.Run(name, func(t *testing.T) {
			property, _ := properties[name].(map[string]any)
			if spec, ok := unmodeledSettings[name]; !ok || property["description"] != spec.does() {
				t.Errorf("the schema describes %s as %v, want what unmodeledSettings says", name, property["description"])
			}
		})
	}
	for name, spec := range unmodeledSettings {
		if len(spec.values) == 0 {
			continue
		}
		t.Run(name+" enum", func(t *testing.T) {
			property, _ := properties[name].(map[string]any)
			enum, _ := property["enum"].([]any)
			got := make([]string, 0, len(enum))
			for _, value := range enum {
				got = append(got, value.(string))
			}
			if !slices.Equal(got, spec.values) {
				t.Errorf("the schema holds %s to %v, want %v", name, got, spec.values)
			}
		})
	}
}
