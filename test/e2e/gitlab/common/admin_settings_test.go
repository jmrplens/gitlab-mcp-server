// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// admin_settings_test.go ports the instance-settings half of the old admin
// meta suite: topics, application and appearance settings, instance metadata
// and plan limits, broadcast messages, feature flags, system hooks, Sidekiq
// metrics, OAuth applications, custom attributes and the dependency proxy
// purge.
//
// Every scenario here mutates instance-global state and runs through the
// gitlab_admin meta tool on the meta surface, which is the surface the old
// suite used and the one the run's administrator token serves the group on.
// The dynamic and individual surfaces are exercised for the admin reads by
// the reads-and-previews sweeps, so a meta-only write scenario loses no
// coverage the sweeps do not already give. Each declares the instance-global
// lock so two admin scenarios never race for the same instance state, and the
// admin need so a non-administrator run is skipped with a reason rather than
// buried under a wall of 403s.

package common

import (
	"context"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/appearance"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/applications"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/appstatistics"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/broadcastmessages"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/customattributes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/features"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/metadata"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/planlimits"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/settings"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/sidekiq"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/systemhooks"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/topics"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/users"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// adminDeferDelete registers a best-effort cleanup that removes a resource
// through the server after the test, so a failure before the body reaches its
// own delete does not leave instance-global state behind. A resource the body
// already deleted answers not found, which is logged rather than reported as a
// cleanup failure: the delete the test asserts on is the one in the body.
func adminDeferDelete(e *harness.Env, s *harness.Session, label string, action harness.ActionID, params map[string]any) {
	e.Defer(label, func(ctx context.Context) error {
		if _, err := harness.Undo[toolutil.DeleteOutput](ctx, s, action, params); err != nil {
			e.T.Logf("best-effort cleanup of %s answered: %v", label, err)
		}
		return nil
	})
}

// TestAdmin_Topics_Lifecycle lists the instance topics, creates one with a
// generated PNG as its avatar, reads it back, changes its description and
// removes its avatar, and deletes it, asserting the id round-trips through
// each call.
//
// Replaces: TestMeta_AdminTopics, TestMeta_Admin
func TestAdmin_Topics_Lifecycle(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	s := e.On(harness.SurfaceMeta)

	before := harness.Do[topics.ListOutput](s, actionAdminTopicList, nil)
	e.T.Logf("%d topic(s) before the create", len(before.Topics))

	name := e.Name("topic")
	created := harness.Do[topics.CreateOutput](s, actionAdminTopicCreate, map[string]any{
		"name": name, "title": "E2E " + name,
		"avatar": map[string]any{"filename": "avatar.png", "content_base64": fixture.PNGBase64(e)},
	})
	if created.Topic.ID == 0 {
		e.T.Fatalf("topic_create answered %+v, want a topic with an ID", created.Topic)
	}
	adminDeferDelete(e, s, "topic "+name, actionAdminTopicDelete, map[string]any{"topic_id": created.Topic.ID})
	if !strings.Contains(created.Topic.AvatarURL, "avatar.png") {
		e.T.Errorf("topic_create answered the avatar URL %q, want the uploaded avatar.png", created.Topic.AvatarURL)
	}

	got := harness.Do[topics.GetOutput](s, actionAdminTopicGet, map[string]any{"topic_id": created.Topic.ID})
	if got.Topic.ID != created.Topic.ID {
		e.T.Errorf("topic_get answered %d, want the created %d", got.Topic.ID, created.Topic.ID)
	}

	updated := harness.Do[topics.UpdateOutput](s, actionAdminTopicUpdate, map[string]any{
		"topic_id": created.Topic.ID, "description": "updated by the e2e suite", "remove_avatar": true,
	})
	if updated.Topic.ID != created.Topic.ID || updated.Topic.AvatarURL != "" {
		e.T.Errorf("topic_update answered %+v, want topic %d with no avatar URL", updated.Topic, created.Topic.ID)
	}

	harness.DoVoid(s, actionAdminTopicDelete, map[string]any{"topic_id": created.Topic.ID})
}

// TestAdmin_SettingsAndAppearance reads the application settings, sets the
// default branch name, reads the appearance and changes its title.
//
// Replaces: TestMeta_AdminSettingsAppearance, TestMeta_Admin
func TestAdmin_SettingsAndAppearance(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	s := e.On(harness.SurfaceMeta)

	got := harness.Do[settings.GetOutput](s, actionAdminSettingsGet, nil)
	if len(got.Settings) == 0 {
		e.T.Fatalf("settings_get answered an empty settings map")
	}

	// Both values below are instance-global. The lock keeps another test from
	// reading them mid-flight, and nothing but this restores them, so a run
	// would otherwise leave its own branch name and title behind for the next
	// one and for whoever owns the instance.
	restoreSetting(e, s, got.Settings, "default_branch_name")

	const wantBranch = "main"
	updated := harness.Do[settings.UpdateOutput](s, actionAdminSettingsUpdate, map[string]any{
		"settings": map[string]any{"default_branch_name": wantBranch},
	})
	if name, _ := updated.Settings["default_branch_name"].(string); name != wantBranch {
		e.T.Errorf("settings_update answered default_branch_name %q, want %q", name, wantBranch)
	}

	appearanceGet := harness.Do[appearance.GetOutput](s, actionAdminAppearanceGet, nil)
	beforeTitle := appearanceGet.Appearance.Title
	e.T.Logf("appearance title before: %q", beforeTitle)
	e.Defer("appearance title", func(ctx context.Context) error {
		_, err := harness.Undo[appearance.UpdateOutput](ctx, s, actionAdminAppearanceUpd, map[string]any{"title": beforeTitle})
		return err
	})

	const wantTitle = "E2E GitLab"
	appearanceUpd := harness.Do[appearance.UpdateOutput](s, actionAdminAppearanceUpd, map[string]any{"title": wantTitle})
	if appearanceUpd.Appearance.Title != wantTitle {
		e.T.Errorf("appearance_update answered title %q, want %q", appearanceUpd.Appearance.Title, wantTitle)
	}
}

// TestAdmin_SettingsBeyondClientGo sets a number, a flag and a text that
// client-go's options do not model, reads them back, and has an unknown name
// and a value off a closed list refused without the rest of the patch being
// applied. The three settings are ones no other test reads, and every one named
// here is a setting Community Edition has too: one it lacks is refused for the
// build before the patch is judged, which the ce package covers.
func TestAdmin_SettingsBeyondClientGo(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	s := e.On(harness.SurfaceMeta)

	before := harness.Do[settings.GetOutput](s, actionAdminSettingsGet, nil)
	want := map[string]any{
		"gitea_import_limit":                 float64(7),
		"show_migrate_from_jenkins_banner":   false,
		"deactivation_email_additional_text": "Ask the end-to-end suite.",
	}
	// sequential: each step registers what puts one setting back
	for key := range want {
		restoreSetting(e, s, before.Settings, key)
	}

	updated := harness.Do[settings.UpdateOutput](s, actionAdminSettingsUpdate, map[string]any{"settings": want})
	if len(updated.Unconfirmed) != 0 {
		e.T.Errorf("settings_update says GitLab's answer does not show %v as sent, want it to confirm the three", updated.Unconfirmed)
	}
	read := harness.Do[settings.GetOutput](s, actionAdminSettingsGet, map[string]any{"names": []string{
		"gitea_import_limit", "show_migrate_from_jenkins_banner", "deactivation_email_additional_text",
	}})
	if len(read.Settings) != len(want) || len(read.About) != len(want) {
		e.T.Errorf("settings_get of three names answered %d settings and described %d, want the three", len(read.Settings), len(read.About))
	}
	for key, value := range want {
		e.Run(key, func(e *harness.Env) {
			if updated.Settings[key] != value || read.Settings[key] != value {
				e.T.Errorf("%s is %v in the update's answer and %v when read, want %v", key, updated.Settings[key], read.Settings[key], value)
			}
		})
	}

	refused := harness.ExpectToolError(s, actionAdminSettingsUpdate, map[string]any{"settings": map[string]any{
		"gitea_import_limit": 9, "not_a_setting": true, "logging_field_schema_version": 7,
	}}, "not_a_setting")
	assertMentions(e, "the refusal of a value off a closed list", refused,
		"logging_field_schema_version takes one of 0, 1")
	read = harness.Do[settings.GetOutput](s, actionAdminSettingsGet, nil)
	if got := read.Settings["gitea_import_limit"]; got != want["gitea_import_limit"] {
		e.T.Errorf("a refused patch left gitea_import_limit at %v, want %v", got, want["gitea_import_limit"])
	}
}

// TestAdmin_SettingsCredentials_AreHidden gives the instance an Akismet key,
// which GitLab sends back in clear, and has the update and the read show the
// marker in its place and a patch carrying that marker refused. Akismet stays
// off, so the key is never used, and an instance that has one keeps it.
func TestAdmin_SettingsCredentials_AreHidden(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	s := e.On(harness.SurfaceMeta)

	const key = "akismet_api_key"
	before := harness.Do[settings.GetOutput](s, actionAdminSettingsGet, map[string]any{"names": []string{key}})
	if held, _ := before.Settings[key].(string); held != "" {
		e.Skipf("the instance has an Akismet key of its own, which this test could not put back")
	}
	e.Defer("instance setting "+key, func(ctx context.Context) error {
		_, err := harness.Undo[settings.UpdateOutput](ctx, s, actionAdminSettingsUpdate,
			map[string]any{"settings": map[string]any{key: ""}})
		return err
	})

	updated := harness.Do[settings.UpdateOutput](s, actionAdminSettingsUpdate, map[string]any{
		"settings": map[string]any{key: "e2e-" + e.Name("key")},
	})
	read := harness.Do[settings.GetOutput](s, actionAdminSettingsGet, map[string]any{"names": []string{key}})
	if updated.Settings[key] != toolutil.RedactedSecretValue || read.Settings[key] != toolutil.RedactedSecretValue {
		e.T.Errorf("%s is %v in the update's answer and %v when read, want %s in both",
			key, updated.Settings[key], read.Settings[key], toolutil.RedactedSecretValue)
	}
	harness.ExpectToolError(s, actionAdminSettingsUpdate, map[string]any{
		"settings": map[string]any{key: read.Settings[key]},
	}, "send the value it stands for")
}

// restoreSetting registers a cleanup that puts one instance setting back to
// the value the run found it at, or leaves it alone when the instance had none.
func restoreSetting(e *harness.Env, s *harness.Session, before map[string]any, key string) {
	e.T.Helper()

	previous, present := before[key]
	if !present {
		return
	}
	e.Defer("instance setting "+key, func(ctx context.Context) error {
		_, err := harness.Undo[settings.UpdateOutput](ctx, s, actionAdminSettingsUpdate,
			map[string]any{"settings": map[string]any{key: previous}})
		return err
	})
}

// featureState is how the instance held one feature flag before a test
// touched it.
//
// The three fields are three different states, and two of them used to read
// alike. A flag nothing lists is at its default, so deleting it puts it back;
// a flag listed with a boolean gate is set globally, so that value puts it
// back; and a flag listed with only percentage or actor gates is a rollout in
// progress, which neither a delete nor a set can restore.
type featureState struct {
	// Listed says the instance carried a record for the flag at all.
	Listed bool
	// Boolean says that record carried an instance-global boolean gate.
	Boolean bool
	// Value is that gate.
	Value bool
}

// Restorable reports whether the flag actions can put this state back, which
// is false exactly for a rollout gated by percentage or by actor.
func (f featureState) Restorable() bool { return !f.Listed || f.Boolean }

// featureStateOf reads how the instance held one flag out of a listing.
func featureStateOf(listed []features.FeatureItem, name string) featureState {
	for _, flag := range listed {
		if flag.Name != name {
			continue
		}
		state := featureState{Listed: true}
		for _, gate := range flag.Gates {
			if gate.Key != "boolean" {
				continue
			}
			state.Value, state.Boolean = gate.Value.(bool)
			break
		}
		return state
	}
	return featureState{}
}

// restoreFeature registers a cleanup that puts one instance-global feature
// flag back where the run found it: the boolean gate it carried, or the delete
// that returns it to its default when the instance listed it nowhere.
//
// It refuses a state it cannot restore rather than guessing, since the guess
// available (the delete) would drop a rollout the instance's own operator
// configured.
func restoreFeature(e *harness.Env, s *harness.Session, before featureState, name string) {
	e.T.Helper()
	if !before.Restorable() {
		e.T.Fatalf("feature flag %s is rolled out by percentage or actor, and these actions can put back only a boolean gate; "+
			"the caller has to leave such a flag alone", name)
	}

	e.Defer("feature flag "+name, func(ctx context.Context) error {
		if !before.Listed {
			_, err := harness.Undo[toolutil.DeleteOutput](ctx, s, actionAdminFeatureDelete, map[string]any{"name": name})
			return err
		}
		_, err := harness.Undo[features.SetOutput](ctx, s, actionAdminFeatureSet,
			map[string]any{"name": name, "value": before.Value})
		return err
	})
}

// TestAdmin_InstanceMetadata reads the instance metadata, application
// statistics and plan limits, and raises then restores the default plan's
// PyPI file-size limit.
//
// Replaces: TestMeta_AdminPlanLimitsMetadata, TestMeta_AdminPlanLimitsChange
func TestAdmin_InstanceMetadata(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	s := e.On(harness.SurfaceMeta)

	meta := harness.Do[metadata.GetOutput](s, actionAdminMetadataGet, nil)
	if meta.Version == "" {
		e.T.Errorf("metadata_get answered an empty version")
	}

	// GitLab sends every count as a string grouped in the caller's language,
	// and a count the handler stopped reading would come back as zero, which
	// reads like an empty instance. active_users is the one count GitLab takes
	// exactly rather than approximating, and the administrator making this call
	// is one of them, so it is the one count a floor can be put on.
	stats := harness.Do[appstatistics.GetOutput](s, actionAdminAppStatsGet, nil)
	if stats.ActiveUsers < 1 {
		e.T.Errorf("app_statistics_get answered %d active users, want at least the administrator calling it", stats.ActiveUsers)
	}
	e.T.Logf("application statistics: %d users, %d projects", stats.Users, stats.Projects)

	const planName = "default"
	current := harness.Do[planlimits.GetOutput](s, actionAdminPlanLimitsGet, map[string]any{"plan_name": planName})
	if e.GitLabAtLeast(19, 7) && (current.CIPipelineInputsCount == nil || current.GitEgressLimitMode == nil) {
		e.T.Errorf("plan_limits_get answered no pipeline inputs limit or Git egress mode on a 19.7 instance: %+v", current.PlanLimitItem)
	}
	original := current.PyPiMaxFileSize
	raised := original + 1
	e.Defer("restore plan limit", func(ctx context.Context) error {
		if _, err := harness.Undo[planlimits.ChangeOutput](ctx, s, actionAdminPlanLimitsChg, map[string]any{
			"plan_name": planName, "pypi_max_file_size": original,
		}); err != nil {
			e.T.Logf("restoring the default plan's PyPI limit answered: %v", err)
		}
		return nil
	})

	changed := harness.Do[planlimits.ChangeOutput](s, actionAdminPlanLimitsChg, map[string]any{
		"plan_name": planName, "pypi_max_file_size": raised,
	})
	if changed.PyPiMaxFileSize != raised {
		e.T.Errorf("plan_limits_change answered pypi_max_file_size %d, want %d", changed.PyPiMaxFileSize, raised)
	}
}

// TestAdmin_BroadcastMessages walks the broadcast message CRUD cycle: list,
// create, get, update and delete, asserting the id round-trips.
//
// Replaces: TestMeta_AdminBroadcast
func TestAdmin_BroadcastMessages(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	s := e.On(harness.SurfaceMeta)

	before := harness.Do[broadcastmessages.ListOutput](s, actionAdminBroadcastList, nil)
	e.T.Logf("%d broadcast message(s) before the create", len(before.Messages))

	created := harness.Do[broadcastmessages.CreateOutput](s, actionAdminBroadcastCreate, map[string]any{
		"message": "E2E broadcast " + e.Name("msg"),
	})
	if created.Message.ID == 0 {
		e.T.Fatalf("broadcast_message_create answered %+v, want a message with an ID", created.Message)
	}
	adminDeferDelete(e, s, "broadcast message", actionAdminBroadcastDelete, map[string]any{"id": created.Message.ID})

	got := harness.Do[broadcastmessages.GetOutput](s, actionAdminBroadcastGet, map[string]any{"id": created.Message.ID})
	if got.Message.ID != created.Message.ID {
		e.T.Errorf("broadcast_message_get answered %d, want %d", got.Message.ID, created.Message.ID)
	}

	updated := harness.Do[broadcastmessages.UpdateOutput](s, actionAdminBroadcastUpdate, map[string]any{
		"id": created.Message.ID, "message": "Updated E2E broadcast",
	})
	if updated.Message.ID != created.Message.ID {
		e.T.Errorf("broadcast_message_update answered %d, want %d", updated.Message.ID, created.Message.ID)
	}

	harness.DoVoid(s, actionAdminBroadcastDelete, map[string]any{"id": created.Message.ID})
}

// TestAdmin_FeatureFlags lists the instance feature flags and their
// definitions, sets a unique flag and deletes it.
//
// Replaces: TestMeta_AdminFeatures
func TestAdmin_FeatureFlags(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	s := e.On(harness.SurfaceMeta)

	flags := harness.Do[features.ListOutput](s, actionAdminFeatureList, nil)
	e.T.Logf("%d feature flag(s)", len(flags.Features))

	defs := harness.Do[features.ListDefinitionsOutput](s, actionAdminFeatureListDefs, nil)
	if len(defs.Definitions) == 0 {
		e.T.Errorf("feature_list_definitions answered no definitions; GitLab ships with a set of them")
	}

	name := adminFeatureName(e)
	set := harness.Do[features.SetOutput](s, actionAdminFeatureSet, map[string]any{"name": name, "value": true})
	if set.Feature.Name != name {
		e.T.Errorf("feature_set answered %q, want %q", set.Feature.Name, name)
	}
	adminDeferDelete(e, s, "feature flag "+name, actionAdminFeatureDelete, map[string]any{"name": name})

	harness.DoVoid(s, actionAdminFeatureDelete, map[string]any{"name": name})

	// Set for one organization, or for one endpoint, the flag is on for that
	// alone, which GitLab calls conditional. An instance that ignored the
	// scope would turn it on for everyone, so the state is what tells.
	for _, scope := range []struct {
		since       int
		name, value string
	}{{2, "organization", "1"}, {0, "endpoint", "GET /api/v4/version"}} {
		if !e.GitLabAtLeast(19, scope.since) {
			continue
		}
		e.Run(scope.name, func(e *harness.Env) {
			session := s.In(e)
			// Each case has a flag of its own. GitLab answers 204 to a delete
			// and keeps the flag when the process that answers read the names
			// of the flags within the minute before this one was set
			// (Feature.persisted_name? in lib/feature.rb), so a gate set
			// before could still be there. The deferred delete is for a case
			// that ends before its own.
			own := name + "_" + scope.name
			adminDeferDelete(e, session, "feature flag "+own, actionAdminFeatureDelete, map[string]any{"name": own})
			scoped := harness.Do[features.SetOutput](session, actionAdminFeatureSet, map[string]any{"name": own, "value": true, scope.name: scope.value})
			if scoped.Feature.State != "conditional" {
				e.T.Errorf("feature_set for one %s answered state %q, want conditional", scope.name, scoped.Feature.State)
			}
			harness.DoVoid(session, actionAdminFeatureDelete, map[string]any{"name": own})
		})
	}
}

// adminFeatureName is a feature-flag name unique to this run, so two admin
// scenarios never set the same flag. GitLab feature flag names carry only
// lowercase letters, digits and underscores, so the run ID is folded to that
// alphabet.
func adminFeatureName(e *harness.Env) string {
	var b strings.Builder
	b.WriteString("e2e_test_feature_")
	for _, r := range strings.ToLower(e.RunID()) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// TestAdmin_SystemHooks registers an instance system hook, registers a second
// and pages through the hooks one at a time, edits the first, sets and
// removes a URL variable, fires a test event and deletes it.
//
// Replaces: TestMeta_AdminSystemHooks, TestMeta_AdminSystemHookEditURLVariables
func TestAdmin_SystemHooks(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	s := e.On(harness.SurfaceMeta)

	before := harness.Do[systemhooks.ListOutput](s, actionAdminSystemHookList, nil)
	e.T.Logf("%d system hook(s) before the add", len(before.Hooks))

	added := harness.Do[systemhooks.AddOutput](s, actionAdminSystemHookAdd, map[string]any{
		"url": "https://e2e-test.example.com/hook", "name": "e2e-adm-hook",
	})
	if added.Hook.ID == 0 {
		e.T.Fatalf("system_hook_add answered %+v, want a hook with an ID", added.Hook)
	}
	hookID := added.Hook.ID
	adminDeferDelete(e, s, "system hook", actionAdminSystemHookDelete, map[string]any{"id": hookID})

	// A second hook makes the listing at least two pages long at one hook per
	// page. This scenario is the only one that adds a system hook, and it
	// holds the instance-global lock, so the two pages cannot be shifted by
	// anyone else between the reads.
	second := harness.Do[systemhooks.AddOutput](s, actionAdminSystemHookAdd, map[string]any{
		"url": "https://e2e-test.example.com/hook-page", "name": "e2e-adm-hook-page",
	})
	adminDeferDelete(e, s, "second system hook", actionAdminSystemHookDelete, map[string]any{"id": second.Hook.ID})
	assertPagesOneAtATime(e, s, actionAdminSystemHookList, nil, func(out systemhooks.ListOutput) ([]string, toolutil.PaginationOutput) {
		ids := make([]int64, 0, len(out.Hooks))
		for _, hook := range out.Hooks {
			ids = append(ids, hook.ID)
		}
		return idKeys(ids), out.Pagination
	})

	edited := harness.Do[systemhooks.EditOutput](s, actionAdminSystemHookEdit, map[string]any{
		"id": hookID, "name": "e2e-adm-hook-edited", "push_events": true,
	})
	if edited.Hook.Name != "e2e-adm-hook-edited" || !edited.Hook.PushEvents {
		e.T.Errorf("system_hook_edit answered %+v, want the edited name with push_events on", edited.Hook)
	}

	// The key ends in a digit, which GitLab takes after a letter.
	harness.DoVoid(s, actionAdminSystemHookSetVar, map[string]any{"id": hookID, "key": "EXTRA_ENV2", "value": "extra-value"})
	withVar := harness.Do[systemhooks.GetOutput](s, actionAdminSystemHookGet, map[string]any{"id": hookID})
	if !systemHookHasVariable(withVar.Hook, "EXTRA_ENV2") {
		e.T.Errorf("the hook does not carry the URL variable EXTRA_ENV2 after the set: %+v", withVar.Hook.URLVariables)
	}
	harness.DoVoid(s, actionAdminSystemHookDeleteVar, map[string]any{"id": hookID, "key": "EXTRA_ENV2"})

	// The test event delivers to the example.com placeholder, which never
	// answers on an isolated network; a tool error is the expected outcome
	// there and a success the expected one where the URL is reachable.
	if _, err := harness.Try[systemhooks.TestOutput](s, actionAdminSystemHookTest, map[string]any{"id": hookID}); err != nil {
		e.T.Logf("system_hook_test against the example.com placeholder answered: %v", err)
	}

	harness.DoVoid(s, actionAdminSystemHookDelete, map[string]any{"id": hookID})
}

// systemHookHasVariable reports whether a hook carries a URL variable key.
func systemHookHasVariable(hook systemhooks.HookItem, key string) bool {
	for _, variable := range hook.URLVariables {
		if variable.Key == key {
			return true
		}
	}
	return false
}

// TestAdmin_SidekiqMetrics reads the four Sidekiq metric endpoints.
//
// Replaces: TestMeta_AdminSidekiqMetrics
func TestAdmin_SidekiqMetrics(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	s := e.On(harness.SurfaceMeta)

	queues := harness.Do[sidekiq.GetQueueMetricsOutput](s, actionAdminSidekiqQueue, nil)
	e.T.Logf("Sidekiq queues: %d", len(queues.Queues))
	processes := harness.Do[sidekiq.GetProcessMetricsOutput](s, actionAdminSidekiqProcess, nil)
	e.T.Logf("Sidekiq processes: %d", len(processes.Processes))
	jobStats := harness.Do[sidekiq.GetJobStatsOutput](s, actionAdminSidekiqJobStats, nil)
	e.T.Logf("Sidekiq processed jobs: %d", jobStats.Jobs.Processed)
	compound := harness.Do[sidekiq.GetCompoundMetricsOutput](s, actionAdminSidekiqCompound, nil)
	e.T.Logf("Sidekiq compound: %d queues, %d processes", len(compound.Queues), len(compound.Processes))
}

// TestAdmin_OAuthApplications lists the OAuth applications, creates one,
// rotates its secret and deletes it.
//
// Replaces: TestMeta_AdminApplications, TestMeta_AdminApplicationRenewSecret
func TestAdmin_OAuthApplications(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	s := e.On(harness.SurfaceMeta)

	before := harness.Do[applications.ListOutput](s, actionAdminApplicationList, nil)
	e.T.Logf("%d OAuth application(s) before the create", len(before.Applications))

	created := harness.Do[applications.CreateOutput](s, actionAdminApplicationCreate, map[string]any{
		"name": "e2e-adm-" + e.Name("app"), "redirect_uri": "https://e2e-test.example.com/callback", "scopes": "read_user",
	})
	if created.ID == 0 || created.Secret == "" {
		e.T.Fatalf("application_create answered %+v, want an application with an ID and a secret", created.ApplicationItem)
	}
	adminDeferDelete(e, s, "oauth application", actionAdminApplicationDelete, map[string]any{"id": created.ID})

	renewed := harness.Do[applications.RenewSecretOutput](s, actionAdminApplicationRenew, map[string]any{"id": created.ID})
	if renewed.ID != created.ID || renewed.Secret == "" || renewed.Secret == created.Secret {
		e.T.Errorf("application_renew_secret answered %+v, want application %d with a fresh secret", renewed.ApplicationItem, created.ID)
	}

	harness.DoVoid(s, actionAdminApplicationDelete, map[string]any{"id": created.ID})
}

// TestAdmin_CustomAttributes sets, reads and lists a custom attribute on the
// authenticated user, then deletes it.
//
// Replaces: TestMeta_AdminCustomAttributes
func TestAdmin_CustomAttributes(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockCurrentUserState))
	s := e.On(harness.SurfaceMeta)

	me := harness.Do[users.Output](s, actionUserCurrent, nil)
	if me.ID == 0 {
		e.T.Fatalf("user.current answered %+v, want the authenticated user with an ID", me)
	}
	const key = "e2e_test_attr"
	base := map[string]any{"resource_type": "user", "resource_id": me.ID, "key": key}

	set := harness.Do[customattributes.SetOutput](s, actionAdminCustomAttrSet, withParams(base, map[string]any{"value": "test-value"}))
	if set.Key != key || set.Value != "test-value" {
		e.T.Fatalf("custom_attr_set answered key=%q value=%q, want %q test-value", set.Key, set.Value, key)
	}
	adminDeferDelete(e, s, "custom attribute", actionAdminCustomAttrDelete, base)

	got := harness.Do[customattributes.GetOutput](s, actionAdminCustomAttrGet, base)
	if got.Key != key || got.Value != "test-value" {
		e.T.Errorf("custom_attr_get answered key=%q value=%q, want %q test-value", got.Key, got.Value, key)
	}

	list := harness.Do[customattributes.ListOutput](s, actionAdminCustomAttrList, map[string]any{"resource_type": "user", "resource_id": me.ID})
	if len(list.Attributes) == 0 {
		e.T.Errorf("custom_attr_list answered no attributes after the set")
	}

	harness.DoVoid(s, actionAdminCustomAttrDelete, base)
}

// TestAdmin_CustomAttributes_ByName names a user by username and a project and
// a group by path, which is what GitLab's routes take and client-go's methods
// do not: each action reads the name into its ID first. An attribute set by name
// is read back by ID, which shows the read found the resource the name names,
// then listed and deleted by name, and a name that names nothing is refused as
// not found, naming it.
func TestAdmin_CustomAttributes_ByName(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockCurrentUserState))
	s := e.On(harness.SurfaceMeta)

	me := harness.Do[users.Output](s, actionUserCurrent, nil)
	if me.Username == "" {
		e.T.Fatalf("user.current answered %+v, want the authenticated user with a username", me)
	}
	project := fixture.NewProject(e, fixture.WithNamePrefix("caname"))
	group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("caname"))

	const key = "e2e_by_name_attr"
	for _, resource := range []struct {
		resourceType, name, missing string
		id                          int64
	}{
		{"user", me.Username, "e2e-no-such-user", me.ID},
		{"project", project.Path, "e2e-no-such-namespace/no-such-project", project.ID},
		{"group", group.Path, "e2e-no-such-namespace/no-such-group", group.ID},
	} {
		e.Run(resource.resourceType, func(e *harness.Env) {
			session := s.In(e)
			byName := map[string]any{"resource_type": resource.resourceType, "resource_id": resource.name, "key": key}
			set := harness.Do[customattributes.SetOutput](session, actionAdminCustomAttrSet, withParams(byName, map[string]any{"value": "by-name"}))
			if set.Key != key || set.Value != "by-name" {
				e.T.Fatalf("custom_attr_set by name answered key=%q value=%q, want %q by-name", set.Key, set.Value, key)
			}
			adminDeferDelete(e, session, "custom attribute of "+resource.name, actionAdminCustomAttrDelete, byName)

			byID := map[string]any{"resource_type": resource.resourceType, "resource_id": resource.id, "key": key}
			if got := harness.Do[customattributes.GetOutput](session, actionAdminCustomAttrGet, byID); got.Value != "by-name" {
				e.T.Errorf("custom_attr_get by ID answered value=%q, want what the set by name wrote", got.Value)
			}
			list := harness.Do[customattributes.ListOutput](session, actionAdminCustomAttrList, map[string]any{"resource_type": resource.resourceType, "resource_id": resource.name})
			if len(list.Attributes) == 0 {
				e.T.Errorf("custom_attr_list by name answered no attributes after the set")
			}
			harness.DoVoid(session, actionAdminCustomAttrDelete, byName)

			refused := harness.Refused(session, actionAdminCustomAttrGet, map[string]any{
				"resource_type": resource.resourceType, "resource_id": resource.missing, "key": key,
			}, harness.FailureNotFound)
			assertMentions(e, "a name that names nothing", refused, resource.missing)
		})
	}
}

// TestAdmin_DependencyProxyPurge schedules the dependency proxy cache purge
// for a disposable group, which GitLab accepts even on a group whose proxy
// cache was never populated.
//
// Replaces: TestMeta_AdminDependencyProxyPurge
func TestAdmin_DependencyProxyPurge(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	s := e.On(harness.SurfaceMeta)

	group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("adm-depproxy"))
	harness.DoVoid(s, actionAdminDependencyProxyDelete, map[string]any{"group_id": group.IDParam()})
	e.T.Logf("scheduled the dependency proxy cache purge for group %d", group.ID)
}

// TestFeatureStateOf_TellsTheThreeStatesApart pins the distinction the restore
// rests on.
//
// A flag nothing lists and a flag listed with only percentage or actor gates
// both carry no boolean value, and reading them as one state is what made the
// restore delete a rollout: the delete is right for the first and destroys the
// second.
func TestFeatureStateOf_TellsTheThreeStatesApart(t *testing.T) {
	const name = "usage_data_queries_api"
	listed := []features.FeatureItem{
		{Name: "another_flag", Gates: []features.GateItem{{Key: "boolean", Value: true}}},
		{Name: "globally_on", Gates: []features.GateItem{{Key: "boolean", Value: true}}},
		{Name: "globally_off", Gates: []features.GateItem{{Key: "boolean", Value: false}}},
		{Name: "rolling_out", Gates: []features.GateItem{{Key: "percentage_of_actors", Value: float64(25)}}},
	}

	cases := []struct {
		name           string
		flag           string
		want           featureState
		wantRestorable bool
	}{
		{
			name:           "absent",
			flag:           name,
			want:           featureState{},
			wantRestorable: true,
		},
		{
			name:           "globally on",
			flag:           "globally_on",
			want:           featureState{Listed: true, Boolean: true, Value: true},
			wantRestorable: true,
		},
		{
			name:           "globally off",
			flag:           "globally_off",
			want:           featureState{Listed: true, Boolean: true, Value: false},
			wantRestorable: true,
		},
		{
			name:           "rolling out by actor",
			flag:           "rolling_out",
			want:           featureState{Listed: true},
			wantRestorable: false,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := featureStateOf(listed, testCase.flag)
			if got != testCase.want {
				t.Errorf("featureStateOf(%q) = %+v, want %+v", testCase.flag, got, testCase.want)
			}
			if got.Restorable() != testCase.wantRestorable {
				t.Errorf("featureStateOf(%q).Restorable() = %v, want %v", testCase.flag, got.Restorable(), testCase.wantRestorable)
			}
		})
	}
}
