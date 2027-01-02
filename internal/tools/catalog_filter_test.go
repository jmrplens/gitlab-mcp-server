// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// catalog_filter_test.go covers the bookkeeping behind a narrowed catalog: what
// a filter removed and on whose decision, which is what lets the dynamic
// surface tell a model "this credential cannot" apart from "this server
// cannot".
package tools

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestFilterActionCatalog_ReportsWhatItWithheldAndWhy pins that narrowing the
// catalog records what was removed, split by whose decision the caller can act
// on.
//
// The dynamic surface answers an action it cannot find with "unknown action"
// plus near misses. That is correct for a typo and a misdiagnosis for a
// narrowed credential: the near misses are all real read-only actions, so the
// answer reads as "this server cannot write" rather than "this token cannot".
// Splitting the two causes is what lets the surface say "reauthorize" only when
// reauthorizing would actually help.
//
// Tools removed by name through --exclude-tools stay out of both lists on
// purpose: the operator asked for them not to exist, so naming them in an error
// would leak the configuration and contradict it.
func TestFilterActionCatalog_ReportsWhatItWithheldAndWhy(t *testing.T) {
	t.Parallel()

	catalog, err := BuildActionCatalog(nil, ActionCatalogOptions{
		Tier:       edition.Free,
		IncludeMCP: true,
	})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}

	t.Run("a read-only token gets the reauthorize half", func(t *testing.T) {
		t.Parallel()
		assertWithheldByTokenScope(t, catalog)
	})

	t.Run("an operator-imposed read-only mode gets the other half", func(t *testing.T) {
		t.Parallel()
		assertWithheldByOperator(t, catalog)
	})

	t.Run("an excluded tool is not withheld, it is absent", func(t *testing.T) {
		t.Parallel()
		assertExcludedToolIsNotWithheld(t, catalog)
	})

	t.Run("nothing is withheld when nothing is narrowed", func(t *testing.T) {
		t.Parallel()
		assertNothingWithheld(t, catalog)
	})
}

// withheldWriteAction and withheldReadAction are the two catalog actions the
// withheld-bookkeeping assertions below are written against: one that read-only
// mode removes and one it must keep.
const (
	withheldWriteAction = "issue.create"
	withheldReadAction  = "issue.list"
)

// mustFilterCatalog runs the catalog filter and fails on error, returning both
// the narrowed catalog and the bookkeeping under test.
func mustFilterCatalog(t *testing.T, catalog *actioncatalog.Catalog, cfg *config.ServerConfig) (*actioncatalog.Catalog, WithheldActions) {
	t.Helper()
	filtered, withheld, err := FilterActionCatalog(catalog, cfg)
	if err != nil {
		t.Fatalf("FilterActionCatalog() error = %v", err)
	}
	return filtered, withheld
}

// readAPIConfig is the configuration a credential carrying read_api and not
// api is served with, after NarrowToTokenScope.
func readAPIConfig() *config.ServerConfig {
	return &config.ServerConfig{ReadAPIOnly: true, TokenScopes: []string{"read_api"}}
}

// scopeWithheldIDs lists the keys of the token-scope bookkeeping.
func scopeWithheldIDs(withheld []actioncatalog.ScopeWithheld) []string {
	ids := make([]string, 0, len(withheld))
	for _, entry := range withheld {
		ids = append(ids, entry.ID)
	}
	return ids
}

// scopeMissing is what the token-scope bookkeeping says the credential lacks
// for one key, both halves together, and whether it names the key at all.
func scopeMissing(withheld []actioncatalog.ScopeWithheld, id string) ([]string, bool) {
	entry, ok := scopeEntry(withheld, id)
	return entry.Missing(), ok
}

// scopeEntry is the token-scope bookkeeping's entry for one key, and whether
// it names the key at all.
func scopeEntry(withheld []actioncatalog.ScopeWithheld, id string) (actioncatalog.ScopeWithheld, bool) {
	for _, entry := range withheld {
		if entry.ID == id {
			return entry, true
		}
	}
	return actioncatalog.ScopeWithheld{}, false
}

func assertWithheldByTokenScope(t *testing.T, catalog *actioncatalog.Catalog) {
	t.Helper()
	filtered, withheld := mustFilterCatalog(t, catalog, readAPIConfig())
	if _, ok := filtered.Action(withheldWriteAction); ok {
		t.Fatalf("FilterActionCatalog() kept %q for a read_api token", withheldWriteAction)
	}
	if missing, ok := scopeMissing(withheld.ByTokenScope, withheldWriteAction); !ok || !slices.Equal(missing, []string{"api"}) {
		t.Errorf("withheld.ByTokenScope gives %q missing %v (named %t); want api, or a narrowed credential would be reported as a missing capability",
			withheldWriteAction, missing, ok)
	}
	if slices.Contains(withheld.ByOperator, withheldWriteAction) {
		t.Errorf("withheld.ByOperator names %q, but the token is the cause here", withheldWriteAction)
	}
	if slices.Contains(scopeWithheldIDs(withheld.ByTokenScope), withheldReadAction) {
		t.Errorf("withheld.ByTokenScope names %q, which is still reachable", withheldReadAction)
	}
}

func assertWithheldByOperator(t *testing.T, catalog *actioncatalog.Catalog) {
	t.Helper()
	_, withheld := mustFilterCatalog(t, catalog, &config.ServerConfig{ReadOnly: true})
	if !slices.Contains(withheld.ByOperator, withheldWriteAction) {
		t.Errorf("withheld.ByOperator does not name %q", withheldWriteAction)
	}
	if slices.Contains(scopeWithheldIDs(withheld.ByTokenScope), withheldWriteAction) {
		t.Errorf("withheld.ByTokenScope names %q, but no credential narrowed this deployment", withheldWriteAction)
	}
}

func assertExcludedToolIsNotWithheld(t *testing.T, catalog *actioncatalog.Catalog) {
	t.Helper()
	cfg := readAPIConfig()
	cfg.ReadOnly = true
	cfg.ExcludeTools = []string{"gitlab_issue"}
	_, withheld := mustFilterCatalog(t, catalog, cfg)
	for _, keys := range [][]string{scopeWithheldIDs(withheld.ByTokenScope), withheld.ByOperator} {
		if slices.Contains(keys, withheldWriteAction) {
			t.Errorf("an excluded tool's action %q was reported as withheld; exclusion means it does not exist here", withheldWriteAction)
		}
	}
}

// TestFilterActionCatalog_ReadAPI_ServesWhatGitLabAcceptsFromIt pins the
// reach of a credential carrying read_api and not api, decided per action
// from what it sends rather than by its classification: a read GitLab
// refuses read_api (template.lint posts to the CI lint route) is withheld for
// want of api, a write it accepts (package.download sends GETs and writes a
// file on the server's machine; pipeline.trigger_run is authenticated by the
// trigger token the caller passes) is served, and a group keeping one such
// write is not annotated read-only.
func TestFilterActionCatalog_ReadAPI_ServesWhatGitLabAcceptsFromIt(t *testing.T) {
	t.Parallel()
	filtered, withheld := mustFilterCatalog(t, freeCatalogWithMCP(t), readAPIConfig())
	for _, id := range []actioncatalog.ActionID{"package.download", "pipeline.trigger_run", "repository.markdown_render", "issue.list"} {
		t.Run(string(id), func(t *testing.T) {
			t.Parallel()
			if _, ok := filtered.Action(id); !ok {
				t.Errorf("a read_api token is not served %s, which GitLab accepts from read_api", id)
			}
		})
	}
	if missing, ok := scopeMissing(withheld.ByTokenScope, "template.lint"); !ok || !slices.Equal(missing, []string{"api"}) {
		t.Errorf("template.lint is withheld from read_api with %v missing (named %t), want api", missing, ok)
	}
	if group, ok := filtered.Group("gitlab_package"); !ok || group.ReadOnly {
		t.Errorf("gitlab_package keeps package.download for read_api and is annotated read-only %t (present %t)", group.ReadOnly, ok)
	}
	if group, ok := filtered.Group("gitlab_issue"); !ok || !group.ReadOnly {
		t.Errorf("gitlab_issue keeps only reads for read_api and is annotated read-only %t (present %t)", group.ReadOnly, ok)
	}
}

// TestFilterActionCatalog_OAuthCredential_WithholdsWhatNoWayRunsByItsKind pins
// the credential-kind narrowing (issue 1238, register row AUT-009): for a
// credential known to be an OAuth access token, the actions GitLab refuses to
// one on every way are removed and filed under the credential's kind, every
// name a caller may ask for one by included, the personal token read stays
// served since a call by id reaches a route GitLab serves an OAuth token, and
// a credential whose kind is unknown is served all of them. A write a
// read-only deployment already removed is filed under the operator.
func TestFilterActionCatalog_OAuthCredential_WithholdsWhatNoWayRunsByItsKind(t *testing.T) {
	t.Parallel()
	refused := []string{
		"access.token_group_rotate_self", "access.token_personal_revoke_self", "access.token_personal_rotate_self",
		"access.token_project_rotate_self", "model_registry.download",
	}
	filtered, withheld := mustFilterCatalog(t, freeCatalogWithMCP(t), &config.ServerConfig{Tier: edition.Free, Build: edition.BuildEnterprise, OAuthCredential: true})
	for _, id := range refused {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			if _, served := filtered.Action(actioncatalog.ActionID(id)); served {
				t.Errorf("an OAuth session is served %s, which GitLab refuses to it on every way", id)
			}
			if !slices.Contains(scopeWithheldIDs(withheld.ByCredentialKind), id) {
				t.Errorf("ByCredentialKind = %v, want %s filed under the credential's kind", withheld.ByCredentialKind, id)
			}
		})
	}
	if _, served := filtered.Action("access.token_personal_get"); !served {
		t.Error("an OAuth session lost access.token_personal_get, whose call by id GitLab serves it")
	}

	unknown, unknownWithheld := mustFilterCatalog(t, freeCatalogWithMCP(t), &config.ServerConfig{Tier: edition.Free, Build: edition.BuildEnterprise})
	if _, served := unknown.Action("access.token_personal_rotate_self"); !served || len(unknownWithheld.ByCredentialKind) != 0 {
		t.Errorf("a credential of unknown kind was narrowed: served %t, withheld %v", served, unknownWithheld.ByCredentialKind)
	}

	_, readOnly := mustFilterCatalog(t, freeCatalogWithMCP(t), &config.ServerConfig{Tier: edition.Free, Build: edition.BuildEnterprise, OAuthCredential: true, ReadOnly: true})
	if slices.Contains(scopeWithheldIDs(readOnly.ByCredentialKind), "access.token_personal_rotate_self") || !slices.Contains(readOnly.ByOperator, "access.token_personal_rotate_self") {
		t.Errorf("a read-only deployment filed a self rotation under the credential's kind %v rather than the operator", readOnly.ByCredentialKind)
	}
}

// TestFilterActionCatalog_OAuthReadAPI_FilesWhatTheKindRefusesUnderTheKind
// pins the order of the kind and reach steps for an OAuth access token
// carrying read_api and not api: a self rotation, which needs api and which
// GitLab refuses an OAuth token whatever its scopes, is filed under the
// credential's kind with api named as what the personal access token must
// carry, and never under the token's scope, whose answer would send the
// caller to reauthorize an OAuth token that GitLab would refuse again. A
// read GitLab refuses read_api that any token kind runs stays the scope's.
func TestFilterActionCatalog_OAuthReadAPI_FilesWhatTheKindRefusesUnderTheKind(t *testing.T) {
	t.Parallel()
	cfg := readAPIConfig()
	cfg.Tier = edition.Free
	cfg.OAuthCredential = true
	_, withheld := mustFilterCatalog(t, freeCatalogWithMCP(t), cfg)
	for _, id := range []string{"access.token_personal_rotate_self", "access.token_group_rotate_self", "access.token_project_rotate_self"} {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			if slices.Contains(scopeWithheldIDs(withheld.ByTokenScope), id) {
				t.Errorf("%s is filed under the token's scope, whose answer is to reauthorize an OAuth token GitLab refuses it", id)
			}
			entry, filed := scopeEntry(withheld.ByCredentialKind, id)
			if !filed || !slices.Equal(entry.Missing(), []string{"api"}) {
				t.Errorf("ByCredentialKind entry for %s = %+v (filed %t), want it naming api for the personal access token", id, entry, filed)
			}
		})
	}
	if entry, filed := scopeEntry(withheld.ByCredentialKind, "access.token_personal_revoke_self"); !filed || len(entry.Missing()) != 0 {
		t.Errorf("access.token_personal_revoke_self, which read_api reaches, is filed %t lacking %v, want the kind alone", filed, entry.Missing())
	}
	if _, ok := scopeMissing(withheld.ByTokenScope, "template.lint"); !ok {
		t.Error("template.lint, a read GitLab refuses read_api from any token kind, is not withheld by the token's scope")
	}
}

// TestNarrowForReading_RunsReadOnlyThenTheReadAPIReach pins the two steps the
// dynamic surface applies again once the standalone utilities joined its
// catalog, in FilterActionCatalog's order: a write is filed under the
// operator, a read GitLab refuses read_api under the token's scope, what the
// record already held is kept, and a read both serve stays.
func TestNarrowForReading_RunsReadOnlyThenTheReadAPIReach(t *testing.T) {
	t.Parallel()
	cfg := readAPIConfig()
	cfg.ReadOnly = true
	narrowed, withheld := NarrowForReading(freeCatalogWithMCP(t), cfg, WithheldActions{ByOperator: []string{"already.withheld"}})
	if !slices.Contains(withheld.ByOperator, withheldWriteAction) || !slices.Contains(withheld.ByOperator, "already.withheld") {
		t.Errorf("ByOperator = %v, want %s added to what it held", withheld.ByOperator, withheldWriteAction)
	}
	if _, ok := scopeMissing(withheld.ByTokenScope, "template.lint"); !ok {
		t.Error("template.lint, a read GitLab refuses read_api, is not withheld by the token's scope")
	}
	if _, ok := narrowed.Action("issue.list"); !ok {
		t.Error("issue.list is not served")
	}
}

// TestFilterActionCatalog_GroupStep_FilesWhatTheKindRefusesUnderTheKind pins
// the group step's share of the same order: for an OAuth access token without
// admin_mode, an action of an admin_mode group that GitLab refuses an OAuth
// token is filed under the credential's kind with admin_mode named as what
// the personal access token must carry, while the group's other action stays
// the scope's, since reauthorizing with admin_mode is what runs it. No such
// action is in the catalog today, so the group is built here.
func TestFilterActionCatalog_GroupStep_FilesWhatTheKindRefusesUnderTheKind(t *testing.T) {
	t.Parallel()
	route := toolutil.Route(func(context.Context, map[string]any) (any, error) { return "ran", nil })
	group := actioncatalog.NewGroup(actioncatalog.GroupOptions{ToolName: "gitlab_admin", BaseDomain: "access", SurfaceKind: actioncatalog.SurfaceKindMetaGroup})
	group.SetAction(actioncatalog.Action{Name: "token_personal_rotate_self", Route: route})
	group.SetAction(actioncatalog.Action{Name: "token_personal_get", Route: route, ReadOnly: true})
	catalog := actioncatalog.NewCatalog()
	if err := catalog.AddGroup(group); err != nil {
		t.Fatalf("AddGroup() error = %v", err)
	}

	_, withheld := mustFilterCatalog(t, catalog, &config.ServerConfig{OAuthCredential: true, TokenScopes: []string{"api"}})
	entry, filed := scopeEntry(withheld.ByCredentialKind, "access.token_personal_rotate_self")
	if !filed || !slices.Equal(entry.ByServer, []string{"admin_mode"}) || len(entry.ByGitLab) != 0 {
		t.Errorf("ByCredentialKind entry = %+v (filed %t), want the rotation under the kind lacking admin_mode for this server", entry, filed)
	}
	if slices.Contains(scopeWithheldIDs(withheld.ByTokenScope), "access.token_personal_rotate_self") {
		t.Error("the rotation is filed under the token's scope too")
	}
	if missing, ok := scopeMissing(withheld.ByTokenScope, "access.token_personal_get"); !ok || !slices.Equal(missing, []string{"admin_mode"}) {
		t.Errorf("access.token_personal_get is withheld by scope %t lacking %v, want admin_mode", ok, missing)
	}
}

// TestFilterActionCatalog_ReadAPIUnderReadOnly_FilesEveryWriteUnderTheOperator
// pins the two narrowings together: with the operator's read-only mode on as
// well as a read_api token, every write is filed under the operator, which
// runs first, the writes GitLab would accept from read_api included, and the
// read GitLab refuses read_api is still filed under the token.
func TestFilterActionCatalog_ReadAPIUnderReadOnly_FilesEveryWriteUnderTheOperator(t *testing.T) {
	t.Parallel()
	cfg := readAPIConfig()
	cfg.ReadOnly = true
	filtered, withheld := mustFilterCatalog(t, freeCatalogWithMCP(t), cfg)
	for _, id := range []string{"package.download", "pipeline.trigger_run", withheldWriteAction} {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			if !slices.Contains(withheld.ByOperator, id) || slices.Contains(scopeWithheldIDs(withheld.ByTokenScope), id) {
				t.Errorf("%s is not withheld by the operator alone", id)
			}
		})
	}
	if _, ok := scopeMissing(withheld.ByTokenScope, "template.lint"); !ok {
		t.Error("template.lint, a read GitLab refuses read_api, is not withheld by the token's scope")
	}
	if _, ok := filtered.Action("issue.list"); !ok {
		t.Error("issue.list is not served")
	}
}

// readAPIWrites are the five actions the catalog classifies as writes that a
// credential carrying read_api and not api is served, because GitLab accepts
// each of them from read_api (ADR-0026).
var readAPIWrites = []actioncatalog.ActionID{
	"package.download",
	"access.token_personal_revoke_self",
	"pipeline.trigger_run",
	"runner.register",
	"runner.delete_by_token",
}

// TestFilterActionCatalog_ReadAPIUnderSafeMode_PreviewsTheWritesReadAPIReaches
// pins safe mode over the read_api narrowing on the catalog the meta surface
// registers, for both instance classes. Each of the five writes a read_api
// credential is served keeps its write classification, which is what safe
// mode keys on, answers with a preview, and carries no destructive flag any
// more, since the preview replaced the handler there was something to confirm
// for. They are real writes such a session reaches, the revocation and the
// runner deletion destructive among them, so a narrowing that ran after the
// previews, or one that rebuilt the actions it kept, would run them in a
// safe-mode session with nothing else failing.
func TestFilterActionCatalog_ReadAPIUnderSafeMode_PreviewsTheWritesReadAPIReaches(t *testing.T) {
	t.Parallel()
	for _, instance := range []struct {
		name   string
		dotcom bool
	}{{name: "self-managed"}, {name: "GitLab.com", dotcom: true}} {
		t.Run(instance.name, func(t *testing.T) {
			t.Parallel()
			base, err := SharedBaseCatalog(instance.dotcom, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
			if err != nil {
				t.Fatalf("SharedBaseCatalog() error = %v", err)
			}
			cfg := readAPIConfig()
			cfg.SafeMode = true
			filtered, _ := mustFilterCatalog(t, base, cfg)
			for _, id := range readAPIWrites {
				t.Run(string(id), func(t *testing.T) {
					assertPreviewedWrite(t, filtered, id)
				})
			}
		})
	}
}

// assertPreviewedWrite asserts a catalog serves the action as a write whose
// handler answers with a safe-mode preview and that asks for no confirmation.
func assertPreviewedWrite(t *testing.T, catalog *actioncatalog.Catalog, id actioncatalog.ActionID) {
	t.Helper()
	action, ok := catalog.Action(id)
	if !ok {
		t.Fatalf("%s is not served to a read_api credential", id)
	}
	if action.ReadOnly || action.Destructive || action.Route.Destructive {
		t.Errorf("%s is read-only %t and destructive %t (route %t); want a write whose preview asks for no confirmation",
			id, action.ReadOnly, action.Destructive, action.Route.Destructive)
	}
	result, err := action.Route.Handler(t.Context(), map[string]any{})
	if _, isPreview := result.(toolutil.SafeModePreview); err != nil || !isPreview {
		t.Errorf("%s in safe mode answered %T (error %v), want a preview", id, result, err)
	}
}

// freeCatalogWithMCP is the Free catalog with the MCP-only actions, the one
// the read_api narrowing tests filter.
func freeCatalogWithMCP(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	catalog, err := BuildActionCatalog(nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	return catalog
}

// TestFilterActionCatalog_AdminMode_NamesEveryScopeTheTokenLacks pins what a
// credential without admin_mode is told it lacks for an action of an
// admin_mode group, and who asks for each: admin_mode, which this server
// demands before it serves the group, alone for a read; api beside it for a
// write when the token carries read_api, which GitLab requires for what the
// write sends; and admin_mode alone again for a write when the token carries
// api, which is what it used to be told to reauthorize with. admin_mode is
// never put on GitLab, which serves admin.metadata_get to any authenticated
// token.
func TestFilterActionCatalog_AdminMode_NamesEveryScopeTheTokenLacks(t *testing.T) {
	t.Parallel()
	catalog, err := BuildActionCatalog(nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	admin := []string{"admin_mode"}
	cases := []struct {
		name       string
		cfg        *config.ServerConfig
		action     string
		wantGitLab []string
		wantServer []string
	}{
		{name: "a read and read_api", cfg: readAPIConfig(), action: "admin.metadata_get", wantServer: admin},
		{name: "a write and read_api", cfg: readAPIConfig(), action: "admin.settings_update", wantGitLab: []string{"api"}, wantServer: admin},
		{name: "a write and api", cfg: &config.ServerConfig{TokenScopes: []string{"api"}}, action: "admin.settings_update", wantServer: admin},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, withheld := mustFilterCatalog(t, catalog, tc.cfg)
			entry, ok := scopeEntry(withheld.ByTokenScope, tc.action)
			if !ok || !slices.Equal(entry.ByGitLab, tc.wantGitLab) || !slices.Equal(entry.ByServer, tc.wantServer) {
				t.Errorf("%s is withheld with %v by GitLab and %v by this server (named %t), want %v and %v",
					tc.action, entry.ByGitLab, entry.ByServer, ok, tc.wantGitLab, tc.wantServer)
			}
		})
	}
}

// TestFilterActionCatalog_AdminModeUnderReadOnly_FilesEveryWriteUnderTheOperator
// verifies a write of an admin_mode group in a read-only deployment is filed
// under the operator, whatever scope the credential lacks besides, for a
// read_api token and an api token alike: the group step removes it before
// read-only mode runs, and filed under the token it would send the caller to
// reauthorize for an action the deployment withholds anyway. A read of the
// group is still the token's, and names admin_mode alone.
func TestFilterActionCatalog_AdminModeUnderReadOnly_FilesEveryWriteUnderTheOperator(t *testing.T) {
	t.Parallel()
	catalog := freeCatalogWithMCP(t)
	cases := []struct {
		name string
		cfg  *config.ServerConfig
	}{
		{name: "read_api", cfg: &config.ServerConfig{ReadOnly: true, ReadAPIOnly: true, TokenScopes: []string{"read_api"}}},
		{name: "api", cfg: &config.ServerConfig{ReadOnly: true, TokenScopes: []string{"api"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, withheld := mustFilterCatalog(t, catalog, tc.cfg)
			if missing, byScope := scopeMissing(withheld.ByTokenScope, "admin.settings_update"); byScope || !slices.Contains(withheld.ByOperator, "admin.settings_update") {
				t.Errorf("admin.settings_update is withheld by the operator %t, by the token's scope %t with %v missing; want the operator alone",
					slices.Contains(withheld.ByOperator, "admin.settings_update"), byScope, missing)
			}
			if missing, ok := scopeMissing(withheld.ByTokenScope, "admin.metadata_get"); !ok || !slices.Equal(missing, []string{"admin_mode"}) {
				t.Errorf("admin.metadata_get is withheld with %v missing (named %t), want [admin_mode]", missing, ok)
			}
			if slices.Contains(withheld.ByOperator, "admin.metadata_get") {
				t.Error("admin.metadata_get, a read, is withheld by the operator")
			}
		})
	}
}

func assertNothingWithheld(t *testing.T, catalog *actioncatalog.Catalog) {
	t.Helper()
	_, withheld := mustFilterCatalog(t, catalog, &config.ServerConfig{})
	if len(withheld.ByTokenScope) != 0 || len(withheld.ByOperator) != 0 {
		t.Errorf("withheld = %+v, want empty for an unnarrowed catalog", withheld)
	}
}

// TestRemovedActionKeys_CoverCompatibilityAliases pins that an action's older
// names are withheld alongside its canonical one.
//
// The dynamic registry resolves compatibility aliases exactly as it resolves
// declared ones, so a caller working from a name the catalog used to carry
// would otherwise be told the action is unknown, which is precisely the
// misdiagnosis the withheld path exists to prevent, arriving through the door
// left open.
func TestRemovedActionKeys_CoverCompatibilityAliases(t *testing.T) {
	t.Parallel()

	catalog, err := BuildActionCatalog(nil, ActionCatalogOptions{
		Tier:       edition.Free,
		IncludeMCP: true,
	})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}

	var wantAlias string
	var wantAction string
	for _, action := range catalog.Actions() {
		if action.ClassicNeed() != finegrained.ClassicAPI || len(action.Compatibility.ActionAliases) == 0 {
			continue
		}
		wantAlias = action.Compatibility.ActionAliases[0].Alias
		wantAction = string(action.ID)
		break
	}
	if wantAlias == "" {
		// A claim about this repository's own catalog, not about the
		// environment: compatibility aliases are declared today, and a catalog
		// that stopped declaring any on a mutating action would silently
		// retire the ADR-0018 refusal message this test covers.
		t.Fatal("no mutating action in the Free catalog declares a compatibility alias, so the withheld-alias report this test exists for is not exercised")
	}

	_, withheld := mustFilterCatalog(t, catalog, readAPIConfig())
	if !slices.Contains(scopeWithheldIDs(withheld.ByTokenScope), wantAlias) {
		t.Errorf("withheld.ByTokenScope omits %q, the compatibility alias of the withheld action %q; a caller using it would be told the action does not exist",
			wantAlias, wantAction)
	}
}

// TestRemovedActionKeys_ReportsWhatAFilterTookAway covers the diff behind the
// message a caller gets when an action was withheld.
//
// Naming the cause is the whole point: a model told only that an action is
// unknown, alongside suggestions that are all real read-only actions, concludes
// the server lacks the capability rather than that the credential is narrow.
// A missing catalog on either side yields nothing rather than claiming
// everything was removed.
func TestRemovedActionKeys_ReportsWhatAFilterTookAway(t *testing.T) {
	t.Parallel()

	if got := RemovedActionKeys(nil, actioncatalog.NewCatalog()); got != nil {
		t.Errorf("RemovedActionKeys(nil, empty) = %v, want nothing claimed", got)
	}
	if got := RemovedActionKeys(actioncatalog.NewCatalog(), nil); got != nil {
		t.Errorf("RemovedActionKeys(empty, nil) = %v, want nothing claimed", got)
	}
	// The populated cases are the ones that can go wrong: a missing "after"
	// carries no actions, so a diff that ran anyway would report every action
	// of "before" as withheld and tell the caller the whole catalog was taken
	// from them.
	populated := scopeFilterTestCatalog(t)
	if got := RemovedActionKeys(populated, nil); got != nil {
		t.Errorf("RemovedActionKeys(populated, nil) = %v, want nothing claimed rather than every action of the catalog", got)
	}
	if got := RemovedActionKeys(nil, populated); got != nil {
		t.Errorf("RemovedActionKeys(nil, populated) = %v, want nothing claimed", got)
	}
}

// TestExcludeFromCatalog_LogsExactlyWhatItRemoved covers the count in the one
// line an operator sees about their own --exclude-tools configuration.
//
// The count is the whole point of the line. Removal already worked when it was
// added; what did not was telling a working exclusion apart from one that
// matched nothing, because the only figure logged came from the registered-tool
// filter and the default surface registers two tools, neither of them an
// exclusion target. A count that is not the difference between the two catalogs
// puts that back, and a line logged when nothing was removed says an exclusion
// happened that did not.
func TestExcludeFromCatalog_LogsExactlyWhatItRemoved(t *testing.T) {
	catalog := excludeCountingTestCatalog(t)

	t.Run("a matching entry reports the actions it took away", func(t *testing.T) {
		output := captureSlogOutput(t)

		filtered := ExcludeFromCatalog(catalog, []string{"gitlab_zzz_exclude_first"})

		if got, want := filtered.CountActions(), catalog.CountActions()-1; got != want {
			t.Fatalf("filtered catalog has %d actions, want %d", got, want)
		}
		if !strings.Contains(output.String(), `"excluded":1`) {
			t.Errorf("startup log = %s, want the one removed action counted as the difference between %d and %d",
				output.String(), catalog.CountActions(), filtered.CountActions())
		}
	})

	t.Run("an entry that matches nothing reports no removal", func(t *testing.T) {
		output := captureSlogOutput(t)

		ExcludeFromCatalog(catalog, []string{"gitlab_zzz_exclude_absent"})

		if strings.Contains(output.String(), "excluded catalog actions by configuration") {
			t.Errorf("startup log = %s, want no removal line when the entry named nothing", output.String())
		}
	})
}

// TestExcludeFromCatalog_StandaloneEntries_AreNotReportedAsNamingNothing
// covers the warning an operator reads about their own --exclude-tools file.
//
// The standalone utilities are in none of the catalogs this function
// filters, so an entry naming one was always unmatched here, and the warning
// used to name it beside the dead entries with a note excusing them all as
// filtered elsewhere. That was false of the canonical ID on every surface and
// made every standalone entry, working or not, read the same. The warning now
// names only what neither the catalog nor a standalone utility answers, in
// the operator's order, and is absent when that is nothing.
//
// Sequential: the logger it captures is process-wide.
func TestExcludeFromCatalog_StandaloneEntries_AreNotReportedAsNamingNothing(t *testing.T) {
	catalog := excludeCountingTestCatalog(t)

	cases := []struct {
		name    string
		exclude []string
		// wantEntries is the entries value the one warning carries, or ""
		// when no warning is due.
		wantEntries string
	}{
		{
			name:        "every standalone spelling beside one dead entry",
			exclude:     []string{"interactive.issue_create", "gitlab_interactive", "gitlab_discover_project", "gitlab_zzz_absent"},
			wantEntries: "gitlab_zzz_absent",
		},
		{
			name:    "only standalone entries",
			exclude: []string{"interactive.issue_create", "gitlab_interactive", "discover_project.resolve"},
		},
		{
			name:    "a catalog entry and a standalone one",
			exclude: []string{"gitlab_zzz_exclude_first", "interactive.mr_create"},
		},
		{
			name:        "dead entries keep the operator's order around a live one",
			exclude:     []string{"gitlab_zzz_absent", "gitlab_zzz_exclude_first", "other.absent"},
			wantEntries: "gitlab_zzz_absent, other.absent",
		},
		{
			name:        "an entry no name is spelled like is reported and not quoted",
			exclude:     []string{"gitlab_zzz_absent", "gitlab_x;GITLAB_TOKEN=glpat-FAKEfakeFAKEfake0001"},
			wantEntries: "gitlab_zzz_absent, " + config.NotShown,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			output := captureSlogOutput(t)

			ExcludeFromCatalog(catalog, tc.exclude)

			logged := output.String()
			warnings := strings.Count(logged, `"level":"WARN"`)
			if tc.wantEntries == "" {
				if warnings != 0 {
					t.Errorf("log = %s, want no warning when every entry named something", logged)
				}
				return
			}
			if warnings != 1 || !strings.Contains(logged, `"entries":"`+tc.wantEntries+`"`) {
				t.Errorf("log = %s, want one warning naming exactly %q", logged, tc.wantEntries)
			}
			if strings.Contains(logged, `"note"`) {
				t.Errorf("log = %s, want no note excusing the standalone entries", logged)
			}
		})
	}
}

// excludeCountingTestCatalog returns a catalog of two one-action groups, so a
// count of what an exclusion removed differs from the count of what it kept and
// from their sum.
func excludeCountingTestCatalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	catalog := actioncatalog.NewCatalog()
	for _, toolName := range []string{"gitlab_zzz_exclude_first", "gitlab_zzz_exclude_second"} {
		action := actioncatalog.Action{
			Name:         "list",
			OwnerPackage: "tools",
			Route:        toolutil.ActionRoute{InputSchema: map[string]any{"type": "object"}},
		}
		options := actioncatalog.GroupOptions{
			ToolName:     toolName,
			OwnerPackage: "tools",
			SurfaceKind:  actioncatalog.SurfaceKindMetaGroup,
		}
		if err := catalog.AddAction(toolName, action, options); err != nil {
			t.Fatalf("AddAction(%s) error = %v", toolName, err)
		}
	}
	return catalog
}

// captureSlogOutput sends the default logger into a buffer for the rest of the
// test and restores it afterwards.
//
// The logger is process-wide, so a test that captures it must not run in
// parallel with one that logs. Every caller here is sequential, which the Go
// runner keeps apart from the parallel tests of this package: those are paused
// until the sequential ones have all run.
func captureSlogOutput(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buffer bytes.Buffer
	original := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(original) })
	return &buffer
}

// TestExcludeFromCatalog_NothingToExclude_ReturnsTheSameCatalog covers the
// early exit: with no patterns the catalog is handed back untouched rather
// than copied and counted.
func TestExcludeFromCatalog_NothingToExclude_ReturnsTheSameCatalog(t *testing.T) {
	t.Parallel()

	catalog := actioncatalog.NewCatalog()
	if ExcludeFromCatalog(catalog, nil) != catalog {
		t.Error("ExcludeFromCatalog with no patterns returned a different catalog")
	}
}

// TestFilterActionCatalog_ScopeFilterFails_ReturnsTheErrorAndNoCatalog covers
// the one path out of the filter that is not a narrowed catalog.
//
// A half-filtered catalog is worse than none: the caller would register a
// surface missing whichever domain the rebuild stopped at, with nothing said
// about it. So the error is returned and the catalog is not, and the withheld
// bookkeeping is empty rather than partial.
func TestFilterActionCatalog_ScopeFilterFails_ReturnsTheErrorAndNoCatalog(t *testing.T) {
	restore := failAddFilteredGroup(t)
	defer restore()

	catalog, withheld, err := FilterActionCatalog(scopeFilterTestCatalog(t), &config.ServerConfig{TokenScopes: []string{"api"}})

	if err == nil {
		t.Fatal("FilterActionCatalog() error = nil, want the rebuild failure")
	}
	if catalog != nil {
		t.Errorf("catalog = %+v, want none when the rebuild failed", catalog)
	}
	if len(withheld.ByTokenScope) != 0 || len(withheld.ByOperator) != 0 || len(withheld.ExcludedByName) != 0 {
		t.Errorf("withheld = %+v, want nothing recorded when the rebuild failed", withheld)
	}
}

// tierRemovedKeys is the oracle TierWithheld is held to: every name of every
// action the catalog built at Ultimate carries and the one built at tier does
// not, with the tier the action needs, read off the two shared catalogs rather
// than off the specs TierWithheld reads, so the two paths have to agree.
func tierRemovedKeys(t *testing.T, dotcom bool, tier edition.Tier, skip func(actioncatalog.Action) bool) []actioncatalog.TierWithheld {
	t.Helper()
	full, err := SharedBaseCatalog(dotcom, ActionCatalogOptions{Tier: edition.Ultimate})
	if err != nil {
		t.Fatalf("SharedBaseCatalog(Ultimate) error = %v", err)
	}
	tiered, err := SharedBaseCatalog(dotcom, ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise})
	if err != nil {
		t.Fatalf("SharedBaseCatalog(%s) error = %v", tier, err)
	}
	var want []actioncatalog.TierWithheld
	for _, action := range removedActions(full, tiered) {
		if skip(action) {
			continue
		}
		for _, key := range actionKeys(action) {
			want = append(want, actioncatalog.TierWithheld{ID: key, Edition: action.Edition, RegistrationFeatures: action.RegistrationFeatures})
		}
	}
	return want
}

// sortedTierWithheld orders entries for a comparison that does not depend on
// the order either side was built in.
func sortedTierWithheld(entries []actioncatalog.TierWithheld) []actioncatalog.TierWithheld {
	sorted := slices.Clone(entries)
	slices.SortFunc(sorted, func(a, b actioncatalog.TierWithheld) int {
		return strings.Compare(a.ID+"\x00"+a.Edition, b.ID+"\x00"+b.Edition)
	})
	return sorted
}

// sameTierWithheld reports whether two lists hold the same entries in any
// order, scopes included.
func sameTierWithheld(got, want []actioncatalog.TierWithheld) bool {
	return reflect.DeepEqual(sortedTierWithheld(got), sortedTierWithheld(want))
}

// TestTierWithheld_IsEveryNameOfWhatTheTierRemoved pins the bookkeeping issue
// 956 added: every name a caller may ask for an action by that the tier filter
// removed, the canonical ID and every alias, each with the tier the action
// needs, for both instance classes and both tiers that remove anything. The
// tier filter runs while the catalog is built, before anything else records
// what a narrowing took, so without this a call for a Premium action on a
// Free instance was answered "unknown action". At Ultimate nothing is removed.
func TestTierWithheld_IsEveryNameOfWhatTheTierRemoved(t *testing.T) {
	t.Parallel()
	for _, instance := range []struct {
		name   string
		dotcom bool
	}{{name: "self-managed"}, {name: "GitLab.com", dotcom: true}} {
		for _, tier := range []edition.Tier{edition.Free, edition.Premium} {
			t.Run(instance.name+" at "+tier.String(), func(t *testing.T) {
				t.Parallel()
				got, err := TierWithheld(instance.dotcom, &config.ServerConfig{Tier: tier, Build: edition.BuildEnterprise})
				if err != nil {
					t.Fatalf("TierWithheld() error = %v", err)
				}
				want := tierRemovedKeys(t, instance.dotcom, tier, func(actioncatalog.Action) bool { return false })
				if len(want) == 0 {
					t.Fatal("the tier removed nothing, so this proves nothing")
				}
				if !sameTierWithheld(got, want) {
					t.Errorf("TierWithheld() = %d entries, want %d: the names of every action the tier removed, with the tier each needs", len(got), len(want))
				}
			})
		}
	}
	t.Run("at Ultimate", func(t *testing.T) {
		t.Parallel()
		if got, err := TierWithheld(false, &config.ServerConfig{Tier: edition.Ultimate}); err != nil || got != nil {
			t.Errorf("TierWithheld(Ultimate) = %v, %v; want nothing, since the tier removes nothing", got, err)
		}
	})
}

// TestTierWithheld_SelfManaged_NamesNoGitLabDotComOnlyAction holds the
// tier's bookkeeping to what a self-managed instance's catalog could ever
// serve: an action GitLab.com alone serves is never named as withheld by the
// tier, since no tier serves it there. The group credentials inventory is
// Ultimate and GitLab.com only (issue 2002), and execute answered a call for
// one on a self-managed Free or Premium instance as needing Ultimate. The
// actions are read from every spec GitLab.com alone serves, the flag set on
// the action or on its group, so a paid one added later is held to the same
// rule without this test changing.
func TestTierWithheld_SelfManaged_NamesNoGitLabDotComOnlyAction(t *testing.T) {
	t.Parallel()
	dotComOnly := gitLabDotComOnlyKeys(t)
	for _, tier := range []edition.Tier{edition.Free, edition.Premium} {
		t.Run(tier.String(), func(t *testing.T) {
			t.Parallel()
			got, err := TierWithheld(false, &config.ServerConfig{Tier: tier, Build: edition.BuildEnterprise})
			if err != nil {
				t.Fatalf("TierWithheld() error = %v", err)
			}
			for _, entry := range got {
				if action, found := dotComOnly[entry.ID]; found {
					t.Errorf("TierWithheld() names %s (%s) as withheld by the tier on a self-managed instance, which no tier serves it on", entry.ID, action)
				}
			}
		})
	}
}

// gitLabDotComOnlyKeys maps every name a call can give an action GitLab.com
// alone serves (its canonical ID, its aliases and its compatibility aliases)
// to its canonical ID. The actions are the specs GitLab.com's spec collection
// flags, on the action or on its group, found in the catalog built for
// GitLab.com at Ultimate, which names them as a session would; a flagged spec
// that catalog lacks fails the test, and so does a set without the group
// credentials inventory, which is flagged.
func gitLabDotComOnlyKeys(t *testing.T) map[string]actioncatalog.ActionID {
	t.Helper()
	catalog := mustBuildActionCatalog(t, newGitLabDotComClient(t), ActionCatalogOptions{Enterprise: true})
	byName := map[string]actioncatalog.Action{}
	for _, action := range catalog.Actions() {
		byName[action.ToolName+"\x00"+action.Name] = action
	}
	keys := map[string]actioncatalog.ActionID{}
	for _, group := range CollectActionSpecs(UnboundClient(true)) {
		for _, spec := range group.Actions {
			if !spec.GitLabDotComOnly && !group.GitLabDotComOnly {
				continue
			}
			action, found := byName[group.ToolName+"\x00"+spec.Name]
			if !found {
				t.Errorf("the GitLab.com catalog lacks %s %s, which its spec says GitLab.com alone serves", group.ToolName, spec.Name)
				continue
			}
			for _, key := range actionKeys(action) {
				keys[key] = action.ID
			}
		}
	}
	if _, found := keys["group.credential_list_pats"]; !found {
		t.Fatalf("no GitLab.com-only key names group.credential_list_pats, so the check would hold nothing: %v", keys)
	}
	return keys
}

// TestTierWithheld_NamesNoActionTheOperatorExcluded holds AUT-004 for the tier:
// an action the operator excluded is never named back, whichever of the three
// names the exclusion used (a group, an individual tool name, a canonical ID),
// although the tier removed it before the exclusion could. Every other removed
// action is still recorded.
func TestTierWithheld_NamesNoActionTheOperatorExcluded(t *testing.T) {
	t.Parallel()
	full, err := SharedBaseCatalog(false, ActionCatalogOptions{Tier: edition.Ultimate})
	if err != nil {
		t.Fatalf("SharedBaseCatalog(Ultimate) error = %v", err)
	}
	free, err := SharedBaseCatalog(false, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise})
	if err != nil {
		t.Fatalf("SharedBaseCatalog(Free) error = %v", err)
	}
	removed := removedActions(full, free)
	if len(removed) < 3 {
		t.Fatalf("the Free tier removed %d actions, want at least three to exclude by each name", len(removed))
	}
	// A whole group, the individual tool of an action of another group, and
	// the canonical ID of an action of a third.
	group := removed[0].ToolName
	var tool, id string
	for _, action := range removed {
		switch {
		case action.ToolName == group:
		case tool == "" && action.IndividualTool.Name != "":
			tool = action.IndividualTool.Name
		case id == "" && tool != "" && action.IndividualTool.Name != tool:
			id = string(action.ID)
		}
	}
	if tool == "" || id == "" {
		t.Fatalf("could not pick an individual tool (%q) and an ID (%q) outside %s", tool, id, group)
	}
	excluded := func(action actioncatalog.Action) bool {
		return action.ToolName == group || action.IndividualTool.Name == tool || string(action.ID) == id
	}
	got, err := TierWithheld(false, &config.ServerConfig{Tier: edition.Free, Build: edition.BuildEnterprise, ExcludeTools: []string{group, tool, id}})
	if err != nil {
		t.Fatalf("TierWithheld() error = %v", err)
	}
	want := tierRemovedKeys(t, false, edition.Free, excluded)
	if !sameTierWithheld(got, want) {
		t.Errorf("TierWithheld() = %d entries, want %d: every removed action but the three excluded by %q, %q and %q", len(got), len(want), group, tool, id)
	}
	for _, entry := range got {
		action, _ := full.Action(actioncatalog.ActionID(entry.ID))
		if excluded(action) {
			t.Errorf("TierWithheld() names %s, which the operator excluded", entry.ID)
		}
	}
}

// TestTierWithheld_TheRemovedActionsCannotBeRead_ReturnsTheError covers the
// one path out that is not the bookkeeping: an error reading the actions the
// tier removed is returned, and nothing is recorded.
func TestTierWithheld_TheRemovedActionsCannotBeRead_ReturnsTheError(t *testing.T) {
	original := sharedTierRemoved
	sharedTierRemoved = func(bool, edition.Tier, edition.Build) (*actioncatalog.Catalog, error) {
		return nil, errors.New("catalog refused")
	}
	t.Cleanup(func() { sharedTierRemoved = original })

	got, err := TierWithheld(false, &config.ServerConfig{Tier: edition.Free, Build: edition.BuildEnterprise})
	if err == nil || !strings.Contains(err.Error(), "catalog refused") || got != nil {
		t.Errorf("TierWithheld() = %v, %v; want nothing and the error", got, err)
	}
}

// TestTierWithheld_AtUltimate_ReadsNothing verifies the promise the function
// makes at the top tier: Ultimate removes nothing, so the removed actions are
// not read at all, rather than read and found empty. A session at Ultimate is
// the one every licensed deployment builds, and the read is a whole catalog.
func TestTierWithheld_AtUltimate_ReadsNothing(t *testing.T) {
	original := sharedTierRemoved
	reads := 0
	sharedTierRemoved = func(bool, edition.Tier, edition.Build) (*actioncatalog.Catalog, error) {
		reads++
		return actioncatalog.NewCatalog(), nil
	}
	t.Cleanup(func() { sharedTierRemoved = original })

	for _, tc := range []struct {
		name   string
		dotcom bool
	}{
		{name: "self-managed", dotcom: false},
		{name: "GitLab.com", dotcom: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := TierWithheld(tc.dotcom, &config.ServerConfig{Tier: edition.Ultimate}); err != nil || got != nil {
				t.Errorf("TierWithheld(Ultimate) = %v, %v; want nothing", got, err)
			}
		})
	}
	if reads != 0 {
		t.Errorf("the removed actions were read %d times at Ultimate, want none", reads)
	}
}

// TestTierWithheld_SaysWhatElseWouldWithholdIt verifies the rest of each entry:
// what would still withhold a tier-removed action once the tier served it, so
// the answer to a call for one can say so in the same breath. Without it a
// Premium write on a read-only Free deployment sent the model to ask the
// operator to pin the tier, and the pinned deployment then answered that it
// withholds the action, so the operator was asked twice and the read-only
// mode was named only the second time. Read-only mode is filed first, as the
// catalog filter files a write it removes under the operator whatever scope
// the credential lacks besides; otherwise the scopes are named as the scope
// narrowing names them, api for what GitLab refuses read_api and admin_mode for
// a group this server serves only to a credential carrying it.
func TestTierWithheld_SaysWhatElseWouldWithholdIt(t *testing.T) {
	t.Parallel()
	entryFor := func(t *testing.T, cfg *config.ServerConfig, id string) actioncatalog.TierWithheld {
		t.Helper()
		got, err := TierWithheld(false, cfg)
		if err != nil {
			t.Fatalf("TierWithheld() error = %v", err)
		}
		for _, entry := range got {
			if entry.ID == id {
				return entry
			}
		}
		t.Fatalf("TierWithheld() does not name %s", id)
		return actioncatalog.TierWithheld{}
	}
	cases := []struct {
		name string
		cfg  *config.ServerConfig
		id   string
		want actioncatalog.TierWithheld
	}{
		{
			name: "a write on a read-only deployment",
			cfg:  &config.ServerConfig{Tier: edition.Free, Build: edition.BuildEnterprise, ReadOnly: true},
			id:   "merge_train.add",
			want: actioncatalog.TierWithheld{ID: "merge_train.add", Edition: "premium", ReadOnlyMode: true},
		},
		{
			name: "a read on a read-only deployment",
			cfg:  &config.ServerConfig{Tier: edition.Free, Build: edition.BuildEnterprise, ReadOnly: true},
			id:   "merge_train.list_project",
			want: actioncatalog.TierWithheld{ID: "merge_train.list_project", Edition: "premium"},
		},
		{
			name: "a write on a credential carrying read_api and not api",
			cfg:  &config.ServerConfig{Tier: edition.Free, Build: edition.BuildEnterprise, TokenScopes: []string{"read_api"}, ReadAPIOnly: true},
			id:   "merge_train.add",
			want: actioncatalog.TierWithheld{ID: "merge_train.add", Edition: "premium", ByGitLab: []string{"api"}},
		},
		{
			name: "a read on a credential carrying read_api and not api",
			cfg:  &config.ServerConfig{Tier: edition.Free, Build: edition.BuildEnterprise, TokenScopes: []string{"read_api"}, ReadAPIOnly: true},
			id:   "merge_train.list_project",
			want: actioncatalog.TierWithheld{ID: "merge_train.list_project", Edition: "premium"},
		},
		{
			name: "an action of a group served only with admin_mode",
			cfg:  &config.ServerConfig{Tier: edition.Free, Build: edition.BuildEnterprise, TokenScopes: []string{"api"}},
			id:   "enterprise_user.list",
			want: actioncatalog.TierWithheld{ID: "enterprise_user.list", Edition: "premium", ByServer: []string{"admin_mode"}},
		},
		{
			name: "a write on a read-only deployment and a narrowed credential",
			cfg:  &config.ServerConfig{Tier: edition.Free, Build: edition.BuildEnterprise, ReadOnly: true, TokenScopes: []string{"read_api"}, ReadAPIOnly: true},
			id:   "merge_train.add",
			want: actioncatalog.TierWithheld{ID: "merge_train.add", Edition: "premium", ReadOnlyMode: true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := entryFor(t, tc.cfg, tc.id); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("TierWithheld() entry = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestTierRemovedCatalog_AGroupThatCannotBeBuilt_NamesIt covers the two ways
// building the catalog of removed actions can fail: a group that cannot be
// materialized and one the catalog refuses. Each is returned with the group's
// name, and no catalog with it, since a partial one would answer some of the
// removed actions as unknown again.
func TestTierRemovedCatalog_AGroupThatCannotBeBuilt_NamesIt(t *testing.T) {
	t.Run("a group that cannot be materialized", func(t *testing.T) {
		original := tierRemovedGroup
		tierRemovedGroup = func(ActionSpecGroup) (actioncatalog.Group, error) {
			return actioncatalog.Group{}, errors.New("spec refused")
		}
		t.Cleanup(func() { tierRemovedGroup = original })
		catalog, err := tierRemovedCatalog(UnboundClient(false), edition.Free, edition.BuildEnterprise)
		if catalog != nil || err == nil || !strings.Contains(err.Error(), "build tier-removed group") || !strings.Contains(err.Error(), "spec refused") {
			t.Errorf("tierRemovedCatalog() = %v, %v; want no catalog and the build failure", catalog, err)
		}
	})
	t.Run("a group the catalog refuses", func(t *testing.T) {
		restore := failAddFilteredGroup(t)
		t.Cleanup(restore)
		catalog, err := tierRemovedCatalog(UnboundClient(false), edition.Free, edition.BuildEnterprise)
		if catalog != nil || err == nil || !strings.Contains(err.Error(), "add tier-removed group") || !strings.Contains(err.Error(), "group refused") {
			t.Errorf("tierRemovedCatalog() = %v, %v; want no catalog and the refusal", catalog, err)
		}
	})
}
