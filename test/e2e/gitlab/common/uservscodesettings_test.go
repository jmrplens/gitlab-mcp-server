// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// uservscodesettings_test.go covers a user's VS Code Settings Sync: the
// scenario stores a settings resource, finds its version in the manifest
// and among the resource's references, reads its content back, reads a
// resource never stored as nothing, and deletes every resource, after which
// the manifest names only the machine GitLab always reports. It runs as a
// user of its own, created for the test with a token of its own, since the
// delete removes every resource the user has synced in every context, and on
// a self-hosted instance the run user's are a person's real settings.

package common

import (
	"path"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/users"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestUserVSCodeSettings_StoreReadAndDeleteAll runs the settings resource's
// life on every surface, as a disposable user.
func TestUserVSCodeSettings_StoreReadAndDeleteAll(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	token := fixture.NewToken(e, fixture.NewUser(e, "vscode"), "api")

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.Session(harness.ServerConfig{Surface: surface, Token: token.Value})
		content := `{"editor.fontSize":14,"e2e.surface":"` + string(surface) + `"}`
		settings := map[string]any{"resource_name": "settings"}

		stored := harness.Do[users.VSCodeUpdateOutput](s, actionUserVSCodeSettingsUpdate, withParams(settings, map[string]any{"content": content, "version": 2}))
		if !stored.Stored || stored.ETag == "" {
			e.T.Fatalf("vscode_settings_update answered %+v, want the stored version's ID", stored)
		}

		manifest := harness.Do[users.VSCodeManifestOutput](s, actionUserVSCodeSettingsManifest, nil)
		if manifest.Latest["settings"] != stored.ETag {
			e.T.Errorf("the manifest maps settings to %q, want the stored version %q", manifest.Latest["settings"], stored.ETag)
		}
		refs := harness.Do[users.VSCodeReferenceListOutput](s, actionUserVSCodeSettingsList, settings)
		if len(refs.References) != 1 || path.Base(refs.References[0].URL) != stored.ETag {
			e.T.Errorf("vscode_settings_list answered %+v, want one reference to %q", refs.References, stored.ETag)
		}

		got := harness.Do[users.VSCodeSettingOutput](s, actionUserVSCodeSettingsGet, withParams(settings, map[string]any{"id": stored.ETag}))
		if !got.Found || got.Content != content || got.Version != 2 {
			e.T.Errorf("vscode_settings_get answered %+v, want the content stored", got)
		}
		never := harness.Do[users.VSCodeSettingOutput](s, actionUserVSCodeSettingsGet, map[string]any{"resource_name": "tasks", "id": "none"})
		if never.Found {
			e.T.Errorf("vscode_settings_get of the tasks resource answered %+v, want nothing stored", never)
		}

		harness.DoVoid(s, actionUserVSCodeSettingsDeleteAll, nil)
		after := harness.Do[users.VSCodeManifestOutput](s, actionUserVSCodeSettingsManifest, nil)
		for name := range after.Latest {
			if name != "machines" {
				e.T.Errorf("the manifest still maps %s after every resource was deleted: %v", name, after.Latest)
			}
		}
	})
}
