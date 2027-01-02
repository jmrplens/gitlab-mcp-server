// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// user_vscode_settings_test.go covers the VS Code Settings Sync actions: the
// paths with and without a settings context hash, the body the store sends
// and the version ID it reads off the ETag, the 204 GitLab answers for a
// resource never stored, the resource names refused before sending, the
// context each request carries, and the Markdown of every output.
package users

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestVSCodePath_PlacesTheContextHashBeforeV1 verifies the optional hash
// lands between settings_sync and v1, escaped.
func TestVSCodePath_PlacesTheContextHashBeforeV1(t *testing.T) {
	if got := vscodePath("", "v1/manifest"); got != "vscode/settings_sync/v1/manifest" {
		t.Errorf("without a hash = %q", got)
	}
	if got := vscodePath("a/b", "v1/manifest"); got != "vscode/settings_sync/a%2Fb/v1/manifest" {
		t.Errorf("with a hash = %q", got)
	}
}

// TestVSCodeSettings_ReadManifestReferencesAndResource holds the three reads
// to their routes and answers.
func TestVSCodeSettings_ReadManifestReferencesAndResource(t *testing.T) {
	client := newAccountClient(t)
	manifest, err := VSCodeSettingsManifest(t.Context(), client, VSCodeContextInput{})
	if err != nil || manifest.Session != "1" || manifest.Latest["settings"] != "uuid-1" {
		t.Errorf("VSCodeSettingsManifest() = %+v, %v; want session 1 with settings uuid-1", manifest, err)
	}
	refs, err := VSCodeSettingsList(t.Context(), client, VSCodeResourceInput{ResourceName: "settings"})
	if err != nil || len(refs.References) != 1 || refs.References[0].Created != 1764583200 {
		t.Errorf("VSCodeSettingsList() = %+v, %v; want one reference", refs, err)
	}
	setting, err := VSCodeSettingsGet(t.Context(), client, VSCodeResourceGetInput{ResourceName: "settings", ID: "uuid-1"})
	if err != nil || !setting.Found || setting.Version != 2 || setting.MachineID == "" || !strings.Contains(setting.Content, "fontSize") {
		t.Errorf("VSCodeSettingsGet() = %+v, %v; want the stored settings", setting, err)
	}
}

// TestVSCodeSettings_WeakETag_ReadsAsTheBareID verifies the version ID reads
// the same from the bare UUID GitLab wrote up to 19.6 and from the weak entity
// tag it writes from 19.7, in the manifest and in the store's ETag header.
func TestVSCodeSettings_WeakETag_ReadsAsTheBareID(t *testing.T) {
	for _, etag := range []string{`uuid-3`, `"uuid-3"`, `W/"uuid-3"`} {
		t.Run(etag, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v4/vscode/settings_sync/v1/manifest", func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"latest":{"settings":`+strconv.Quote(etag)+`},"session":"1"}`)
			})
			mux.HandleFunc("POST /api/v4/vscode/settings_sync/v1/resource/settings", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Etag", etag)
				testutil.RespondJSON(w, http.StatusOK, `"OK"`)
			})
			client := testutil.NewTestClient(t, mux)

			manifest, err := VSCodeSettingsManifest(t.Context(), client, VSCodeContextInput{})
			if err != nil || manifest.Latest["settings"] != "uuid-3" {
				t.Errorf("VSCodeSettingsManifest() = %+v, %v; want settings at uuid-3", manifest, err)
			}
			stored, err := VSCodeSettingsUpdate(t.Context(), client, VSCodeResourceUpdateInput{ResourceName: "settings", Content: "{}", Version: 2})
			if err != nil || stored.ETag != "uuid-3" {
				t.Errorf("VSCodeSettingsUpdate() = %+v, %v; want it stored as uuid-3", stored, err)
			}
		})
	}
}

// TestVSCodeSettingsGet_NoContent_SaysNothingIsStored verifies the 204 GitLab
// answers for a resource never stored reads as not found, without an error.
func TestVSCodeSettingsGet_NoContent_SaysNothingIsStored(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/vscode/settings_sync/ctx/v1/resource/extensions/x", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	out, err := VSCodeSettingsGet(t.Context(), testutil.NewTestClient(t, mux), VSCodeResourceGetInput{ResourceName: "extensions", ID: "x", SettingsContextHash: "ctx"})
	if err != nil || out.Found || out.ResourceName != "extensions" {
		t.Errorf("VSCodeSettingsGet() = %+v, %v; want nothing stored", out, err)
	}
}

// TestVSCodeSettingsGet_Machines_ReadsTheMachines verifies the machines
// resource reads as GitLab's default machine.
func TestVSCodeSettingsGet_Machines_ReadsTheMachines(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"machines":[{"id":1,"name":"GitLab WebIDE","platform":"GitLab"}],"version":1}`)
	}))
	out, err := VSCodeSettingsGet(t.Context(), client, VSCodeResourceGetInput{ResourceName: "machines", ID: "1"})
	if err != nil || len(out.Machines) != 1 || out.Machines[0].Name != "GitLab WebIDE" {
		t.Errorf("VSCodeSettingsGet() = %+v, %v; want the default machine", out, err)
	}
}

// TestVSCodeSettingsList_NoReferences_AnswersAnEmptyList verifies a resource
// with no stored version reads as an empty list, never null.
func TestVSCodeSettingsList_NoReferences_AnswersAnEmptyList(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `null`)
	}))
	out, err := VSCodeSettingsList(t.Context(), client, VSCodeResourceInput{ResourceName: "settings"})
	if err != nil || out.References == nil || len(out.References) != 0 {
		t.Errorf("VSCodeSettingsList() = %+v, %v; want an empty list", out, err)
	}
}

// TestVSCodeSettingsUpdate_SendsContentAndVersion holds the store to a body
// of the content and version GitLab reads, sent as text/plain, the one
// Content-Type the settings_sync resource accepts (it answers
// application/json with 415), and to the ETag it answers.
func TestVSCodeSettingsUpdate_SendsContentAndVersion(t *testing.T) {
	var body map[string]any
	var contentType string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/vscode/settings_sync/v1/resource/settings", func(w http.ResponseWriter, r *http.Request) {
		contentType = r.Header.Get("Content-Type")
		w.Header().Set("Etag", `"uuid-2"`)
		recordBody(t, &body, http.StatusOK, `"OK"`)(w, r)
	})
	out, err := VSCodeSettingsUpdate(t.Context(), testutil.NewTestClient(t, mux), VSCodeResourceUpdateInput{ResourceName: "settings", Content: "{}", Version: 2})
	if err != nil {
		t.Fatalf("VSCodeSettingsUpdate() error: %v", err)
	}
	if body["content"] != "{}" || body["version"] != float64(2) {
		t.Errorf("body = %v, want the content and version", body)
	}
	if contentType != "text/plain" {
		t.Errorf("Content-Type = %q, want text/plain", contentType)
	}
	if !out.Stored || out.ETag != "uuid-2" {
		t.Errorf("output = %+v, want stored as uuid-2", out)
	}
}

// TestVSCodeSettingsUpdate_Machines_NeedsNoContent verifies the machines
// resource, which GitLab never stores, is sent without content.
func TestVSCodeSettingsUpdate_Machines_NeedsNoContent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `"OK"`)
	}))
	if _, err := VSCodeSettingsUpdate(t.Context(), client, VSCodeResourceUpdateInput{ResourceName: "machines"}); err != nil {
		t.Errorf("VSCodeSettingsUpdate(machines) error: %v", err)
	}
}

// TestVSCodeSettings_InvalidInput_SendsNothing verifies a missing or unknown
// resource name, a missing ID, content or version are refused before any
// request.
func TestVSCodeSettings_InvalidInput_SendsNothing(t *testing.T) {
	client := refusingClient(t)
	tests := map[string]struct {
		call func() error
		want string
	}{
		"list without resource": {func() error { _, err := VSCodeSettingsList(t.Context(), client, VSCodeResourceInput{}); return err }, "resource_name"},
		"list unknown resource": {func() error {
			_, err := VSCodeSettingsList(t.Context(), client, VSCodeResourceInput{ResourceName: "themes"})
			return err
		}, "themes"},
		"get without id": {func() error {
			_, err := VSCodeSettingsGet(t.Context(), client, VSCodeResourceGetInput{ResourceName: "settings"})
			return err
		}, "id"},
		"get unknown resource": {func() error {
			_, err := VSCodeSettingsGet(t.Context(), client, VSCodeResourceGetInput{ResourceName: "x", ID: "1"})
			return err
		}, "resource_name"},
		"update without content": {func() error {
			_, err := VSCodeSettingsUpdate(t.Context(), client, VSCodeResourceUpdateInput{ResourceName: "settings", Version: 1})
			return err
		}, "content"},
		"update without version": {func() error {
			_, err := VSCodeSettingsUpdate(t.Context(), client, VSCodeResourceUpdateInput{ResourceName: "settings", Content: "{}"})
			return err
		}, "version"},
		"update unknown resource": {func() error {
			_, err := VSCodeSettingsUpdate(t.Context(), client, VSCodeResourceUpdateInput{ResourceName: "x"})
			return err
		}, "resource_name"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if err := tt.call(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one naming %q", err, tt.want)
			}
		})
	}
}

// vscodeCalls calls every Settings Sync action with valid input.
func vscodeCalls() map[string]func(context.Context, *gitlabclient.Client) error {
	return map[string]func(context.Context, *gitlabclient.Client) error{
		"manifest": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := VSCodeSettingsManifest(ctx, c, VSCodeContextInput{})
			return err
		},
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := VSCodeSettingsList(ctx, c, VSCodeResourceInput{ResourceName: "settings"})
			return err
		},
		"get": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := VSCodeSettingsGet(ctx, c, VSCodeResourceGetInput{ResourceName: "settings", ID: "1"})
			return err
		},
		"update": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := VSCodeSettingsUpdate(ctx, c, VSCodeResourceUpdateInput{ResourceName: "settings", Content: "{}", Version: 1})
			return err
		},
		"delete all": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := VSCodeSettingsDeleteAll(ctx, c, VSCodeContextInput{})
			return err
		},
	}
}

// TestVSCodeSettings_Refusals_AreWrapped verifies a refusal of every action
// names its operation, and a 400 of a resource route names the resources.
func TestVSCodeSettings_Refusals_AreWrapped(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"refused"}`)
	}))
	for name, call := range vscodeCalls() {
		t.Run(name, func(t *testing.T) {
			err := call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), "vscode_settings") {
				t.Errorf("error = %v, want it to name the operation", err)
			}
			if name == "list" || name == "get" || name == "update" {
				if !strings.Contains(err.Error(), "globalState") {
					t.Errorf("error = %v, want the hint listing the resources", err)
				}
			}
		})
	}
}

// TestVSCodeSettings_Requests_CarryTheHandlersContext proves every action
// sends its request with the caller's context.
func TestVSCodeSettings_Requests_CarryTheHandlersContext(t *testing.T) {
	assertCallsCarryContext(t, vscodeCalls())
}

// TestVSCodeSettings_CancelledContext_SendsNothing verifies every action
// honors a context already cancelled.
func TestVSCodeSettings_CancelledContext_SendsNothing(t *testing.T) {
	assertCallsHonourCancel(t, vscodeCalls())
}

// TestVSCodeSettingsDeleteAll_DeletesTheCollection holds the delete to its
// route.
func TestVSCodeSettingsDeleteAll_DeletesTheCollection(t *testing.T) {
	out, err := VSCodeSettingsDeleteAll(t.Context(), newAccountClient(t), VSCodeContextInput{})
	if err != nil || !out.Deleted {
		t.Errorf("VSCodeSettingsDeleteAll() = %+v, %v; want deleted", out, err)
	}
}

// TestFormatVSCodeMarkdown_RendersEachOutput verifies the cards and the list
// of the Settings Sync outputs.
func TestFormatVSCodeMarkdown_RendersEachOutput(t *testing.T) {
	tests := []struct {
		name  string
		md    string
		wants []string
	}{
		{name: "manifest", md: FormatVSCodeManifestMarkdownString(VSCodeManifestOutput{Session: "1", Latest: map[string]string{"settings": "u1", "machines": "u0"}}), wants: []string{"Manifest", "`u1`", actionUserVSCodeGet}},
		{name: "references", md: FormatVSCodeReferenceListMarkdownString(VSCodeReferenceListOutput{ResourceName: "settings", References: []VSCodeReferenceOutput{{URL: "/api/v4/x", Created: 1764583200}}}), wants: []string{"Stored versions of settings", "2025-12-01T10:00:00Z"}},
		{name: "references empty", md: FormatVSCodeReferenceListMarkdownString(VSCodeReferenceListOutput{ResourceName: "tasks"}), wants: []string{"tasks"}},
		{name: "setting", md: FormatVSCodeSettingMarkdownString(VSCodeSettingOutput{ResourceName: "settings", Found: true, Version: 2, Content: "{\"a\":1}", Machines: []VSCodeMachineOutput{{ID: 1, Name: "IDE"}}}), wants: []string{"VS Code Setting: settings", `{"a":1}`, "IDE"}},
		{name: "not stored", md: FormatVSCodeSettingMarkdownString(VSCodeSettingOutput{ResourceName: "tasks"}), wants: []string{"Nothing is stored", actionUserVSCodeUpdate}},
		{name: "stored", md: FormatVSCodeUpdateMarkdownString(VSCodeUpdateOutput{ResourceName: "settings", Stored: true, ETag: "u2"}), wants: []string{"VS Code Setting Stored", "`u2`", actionUserVSCodeManifest}},
		{name: "deleted", md: FormatVSCodeDeleteAllMarkdownString(VSCodeDeleteAllOutput{Deleted: true}), wants: []string{"VS Code Settings Deleted"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.wants {
				if !strings.Contains(tt.md, want) {
					t.Errorf("markdown lacks %q:\n%s", want, tt.md)
				}
			}
		})
	}
}

// TestFormatVSCodeMarkdown_PartsGitLabLeftOut_AreNotInvented verifies that a
// manifest of a user with nothing stored has no empty table, that a reference
// with no creation time is not dated 1970, and that a stored resource with
// neither machines nor content shows neither.
func TestFormatVSCodeMarkdown_PartsGitLabLeftOut_AreNotInvented(t *testing.T) {
	tests := []struct {
		name   string
		md     string
		want   string
		absent string
	}{
		{name: "a manifest of nothing stored", md: FormatVSCodeManifestMarkdownString(VSCodeManifestOutput{Session: "1"}), want: "- **Session**: 1\n", absent: "Latest versions"},
		{
			name:   "a reference without a time",
			md:     FormatVSCodeReferenceListMarkdownString(VSCodeReferenceListOutput{ResourceName: "settings", References: []VSCodeReferenceOutput{{URL: "/api/v4/x"}}}),
			want:   "| `/api/v4/x` | 0 |\n",
			absent: "1970",
		},
		{name: "a setting without machines", md: FormatVSCodeSettingMarkdownString(VSCodeSettingOutput{ResourceName: "settings", Found: true, Version: 2, Content: "{}"}), want: "{}", absent: "Machines"},
		{name: "a setting without content", md: FormatVSCodeSettingMarkdownString(VSCodeSettingOutput{ResourceName: "machines", Found: true, Version: 1, Machines: []VSCodeMachineOutput{{ID: 1, Name: "IDE"}}}), want: "| 1 | IDE |", absent: "Content"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(tt.md, tt.want) || strings.Contains(tt.md, tt.absent) {
				t.Errorf("markdown = %q, want it to hold %q and not %q", tt.md, tt.want, tt.absent)
			}
		})
	}
}
