// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/mcpsurface"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/freshness"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	gitlabtools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// schemaOf builds an input schema with the named properties, the ones in
// required listed as required.
func schemaOf(required []string, names ...string) map[string]any {
	props := map[string]any{}
	for _, name := range names {
		props[name] = map[string]any{"type": "string", "description": name + " value"}
	}
	return map[string]any{"type": "object", "properties": props, "required": required}
}

// testGrants is the table the synthetic actions' rows point into: one read
// of a widget, granted at project, as GitLab 19.4.1 records it.
func testGrants() *finegrained.Table {
	return &finegrained.Table{
		Version:     "19.4.1-ee",
		Permissions: []string{"read_widget"},
		Displays:    []string{"", "Widget: Read"},
		Display:     []uint16{1},
		Groups:      []finegrained.Group{{Perms: []uint16{0}, Any: finegrained.BoundaryProject}},
		Operations:  []finegrained.Operation{{Name: "GET /widgets", Groups: []uint32{0}, Classic: finegrained.ClassicReadAPI}},
	}
}

// testAction is an action named name whose individual tool is tool, with the
// changes edit makes. Unless edit gives it a row of its own, its row in the
// grants table reads a widget and needs read_api when the action reads and
// api when it writes, which is what the generator derives for most actions.
func testAction(name, tool string, edit func(*actioncatalog.Action)) actioncatalog.Action {
	action := actioncatalog.Action{
		Name:           name,
		Route:          toolutil.ActionRoute{InputSchema: schemaOf(nil)},
		IndividualTool: toolutil.IndividualToolSpec{Name: tool, Description: "Does " + name + "."},
	}
	if edit != nil {
		edit(&action)
	}
	if action.FineGrained == nil {
		classic := finegrained.ClassicAPI
		if action.ReadOnly {
			classic = finegrained.ClassicReadAPI
		}
		action.FineGrained = &finegrained.Requirement{Classic: classic, Paths: [][]uint32{{0}}}
	}
	return action
}

// testGroup is a group named tool of kind holding actions.
func testGroup(tool string, kind actioncatalog.SurfaceKind, capabilities []string, actions ...actioncatalog.Action) actioncatalog.Group {
	group := actioncatalog.NewGroup(actioncatalog.GroupOptions{ToolName: tool, SurfaceKind: kind, CapabilityRequirements: capabilities})
	for _, action := range actions {
		group.SetAction(action)
	}
	return group
}

// testCatalog assembles a catalog of groups, failing the test on any error.
func testCatalog(t *testing.T, groups ...actioncatalog.Group) *actioncatalog.Catalog {
	t.Helper()
	catalog := actioncatalog.NewCatalog()
	for _, group := range groups {
		if err := catalog.AddGroup(group); err != nil {
			t.Fatalf("AddGroup(%s) error = %v", group.ToolName, err)
		}
	}
	return catalog
}

// widgetList, widgetCreate and widgetGraph are the actions of the synthetic
// widget group: one served everywhere, one from Premium that gains a
// parameter at Ultimate, and one GitLab.com serves alone from Premium.
func widgetList() actioncatalog.Action {
	return testAction("list", "gitlab_widget_list", func(a *actioncatalog.Action) {
		a.ReadOnly, a.Idempotent = true, true
		a.Route.InputSchema = schemaOf([]string{"project_id"}, "project_id", "page")
		a.IndividualTool.Description = "List widgets. See also: gitlab_widget_create, gitlab_unknown_tool."
	})
}

func widgetCreate(withWeight bool) actioncatalog.Action {
	return testAction("create", "gitlab_widget_create", func(a *actioncatalog.Action) {
		a.Destructive = true
		a.Route.InputSchema = schemaOf([]string{"project_id"}, "project_id")
		if withWeight {
			a.Route.InputSchema = schemaOf([]string{"project_id"}, "project_id", "weight")
		}
	})
}

func widgetGraph() actioncatalog.Action {
	return testAction("graph", "gitlab_widget_graph", func(a *actioncatalog.Action) {
		a.ReadOnly = true
		a.IndividualTool.Description = ""
		a.Usage = "Reads the graph."
	})
}

// helperResolve is the one action of the synthetic standalone group.
func helperResolve() actioncatalog.Action {
	return testAction("resolve", "gitlab_helper_resolve", func(a *actioncatalog.Action) {
		a.ReadOnly, a.Idempotent = true, true
	})
}

// testBuilds are six synthetic builds in the order defaultBuilds makes them.
func testBuilds(t *testing.T) []build {
	t.Helper()
	helper := func() actioncatalog.Group {
		return testGroup("gitlab_helper", actioncatalog.SurfaceKindRuntimeUtility, []string{"elicitation"}, helperResolve())
	}
	free := func() *actioncatalog.Catalog {
		return testCatalog(t, testGroup("gitlab_widget", actioncatalog.SurfaceKindMetaGroup, nil, widgetList()), helper())
	}
	premium := func(dotcom, weight bool) *actioncatalog.Catalog {
		actions := []actioncatalog.Action{widgetList(), widgetCreate(weight)}
		if dotcom {
			actions = append(actions, widgetGraph())
		}
		return testCatalog(t, testGroup("gitlab_widget", actioncatalog.SurfaceKindMetaGroup, nil, actions...), helper())
	}
	return []build{
		{dotcom: false, tier: edition.Free, catalog: free()},
		{unlicensed: true, tier: edition.Free, catalog: free()},
		{dotcom: true, tier: edition.Free, catalog: free()},
		{dotcom: false, tier: edition.Premium, catalog: premium(false, false)},
		{dotcom: true, tier: edition.Premium, catalog: premium(true, false)},
		{dotcom: false, tier: edition.Ultimate, catalog: premium(false, true)},
		{dotcom: true, tier: edition.Ultimate, catalog: premium(true, true)},
	}
}

// testSurfaces registers every tool the synthetic builds name.
func testSurfaces() surfaceNames {
	return surfaceNames{
		meta:       map[string]bool{"gitlab_widget": true, "gitlab_helper_resolve": true},
		individual: map[string]bool{"gitlab_widget_list": true, "gitlab_widget_create": true, "gitlab_widget_graph": true, "gitlab_helper_resolve": true},
	}
}

// testReference assembles the synthetic builds, failing the test on an error.
func testReference(t *testing.T) reference {
	t.Helper()
	ref, err := assemble(testBuilds(t), testSurfaces(), map[string][]string{"gitlab_widget": {"admin_mode"}}, testGrants())
	if err != nil {
		t.Fatalf("assemble() error = %v", err)
	}
	return ref
}

// actionByID finds an assembled action, failing the test when it is absent.
func actionByID(t *testing.T, ref reference, id string) *refAction {
	t.Helper()
	for _, group := range ref.groups {
		for _, action := range group.actions {
			if action.id == id {
				return action
			}
		}
	}
	t.Fatalf("no action %s in the reference", id)
	return nil
}

func TestAssemble_SyntheticBuilds_FoldsGroupsInNameOrder(t *testing.T) {
	ref := testReference(t)
	var tools, slugs []string
	for _, group := range ref.groups {
		tools = append(tools, group.tool)
		slugs = append(slugs, group.slug)
	}
	if !slices.Equal(tools, []string{"gitlab_helper", "gitlab_widget"}) {
		t.Errorf("group tools = %v, want gitlab_helper then gitlab_widget", tools)
	}
	if !slices.Equal(slugs, []string{"helper", "widget"}) {
		t.Errorf("group slugs = %v", slugs)
	}
	helper, widget := ref.groups[0], ref.groups[1]
	if !helper.standalone || widget.standalone {
		t.Errorf("standalone = %t, %t, want true for the runtime utility only", helper.standalone, widget.standalone)
	}
	if !slices.Equal(widget.scopes, []string{"admin_mode"}) || helper.scopes != nil {
		t.Errorf("scopes = %v, %v", widget.scopes, helper.scopes)
	}
	if !slices.Equal(helper.capabilities, []string{"elicitation"}) {
		t.Errorf("capabilities = %v", helper.capabilities)
	}
	var ids []string
	for _, action := range widget.actions {
		ids = append(ids, action.id)
	}
	if !slices.Equal(ids, []string{"widget.create", "widget.graph", "widget.list"}) {
		t.Errorf("widget actions = %v, want them in ID order", ids)
	}
	if got := ref.actionCount(); got != 4 {
		t.Errorf("actionCount() = %d, want 4", got)
	}
}

func TestAssemble_SyntheticBuilds_CountsWhatEachBuildServes(t *testing.T) {
	ref := testReference(t)
	widget := ref.groups[1]
	want := [2][3]int{{1, 2, 2}, {1, 3, 3}}
	if widget.served != want {
		t.Errorf("widget served = %v, want %v", widget.served, want)
	}
	if wantTotal := [2][3]int{{2, 3, 3}, {2, 4, 4}}; ref.served != wantTotal {
		t.Errorf("reference served = %v, want %v", ref.served, wantTotal)
	}
	if widget.unlicensed != 1 || ref.unlicensed != 2 {
		t.Errorf("unlicensed Enterprise Edition served %d of the widgets and %d in all, want 1 and 2", widget.unlicensed, ref.unlicensed)
	}
}

func TestAssemble_SyntheticBuilds_TierIsTheLowestBuildThatServes(t *testing.T) {
	ref := testReference(t)
	tests := []struct {
		id         string
		tier       edition.Tier
		dotcomOnly bool
	}{
		{id: "widget.list", tier: edition.Free},
		{id: "widget.create", tier: edition.Premium},
		{id: "widget.graph", tier: edition.Premium, dotcomOnly: true},
		{id: "helper.resolve", tier: edition.Free},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			action := actionByID(t, ref, tt.id)
			if action.tier != tt.tier || action.dotcomOnly != tt.dotcomOnly {
				t.Errorf("tier, dotcomOnly = %v, %t, want %v, %t", action.tier, action.dotcomOnly, tt.tier, tt.dotcomOnly)
			}
		})
	}
}

func TestAssemble_SyntheticBuilds_NamesEachToolAndParameterTier(t *testing.T) {
	ref := testReference(t)
	create := actionByID(t, ref, "widget.create")
	if create.metaTool != "gitlab_widget" || create.name != "create" || create.individual != "gitlab_widget_create" || create.standalone {
		t.Errorf("create tools = %q %q %q %t", create.metaTool, create.name, create.individual, create.standalone)
	}
	if !create.destructive || create.readOnly || create.idempotent {
		t.Errorf("create annotations = destructive %t, read-only %t, idempotent %t", create.destructive, create.readOnly, create.idempotent)
	}
	var tiersByName []string
	for _, p := range create.params {
		tiersByName = append(tiersByName, p.name+"="+tierNames[p.tier])
	}
	if !slices.Equal(tiersByName, []string{"project_id=Premium", "weight=Ultimate"}) {
		t.Errorf("create params = %v, want the weight served from Ultimate only", tiersByName)
	}
	resolve := actionByID(t, ref, "helper.resolve")
	if resolve.metaTool != "gitlab_helper_resolve" || !resolve.standalone {
		t.Errorf("standalone meta tool = %q (standalone %t), want the action's own tool", resolve.metaTool, resolve.standalone)
	}
	list := actionByID(t, ref, "widget.list")
	if !list.readOnly || !list.idempotent {
		t.Errorf("list annotations = read-only %t, idempotent %t", list.readOnly, list.idempotent)
	}
	if want := "List widgets. See also: widget.create."; list.description != want {
		t.Errorf("list description = %q, want %q", list.description, want)
	}
	if graph := actionByID(t, ref, "widget.graph"); graph.description != "Reads the graph." {
		t.Errorf("graph description = %q, want the usage line", graph.description)
	}
}

func TestAssemble_UnregisteredTool_IsRefused(t *testing.T) {
	tests := []struct {
		name    string
		surface func(surfaceNames)
		want    string
	}{
		{name: "meta tool", surface: func(s surfaceNames) { delete(s.meta, "gitlab_widget") }, want: `the meta surface registers no tool "gitlab_widget"`},
		{name: "standalone tool", surface: func(s surfaceNames) { delete(s.meta, "gitlab_helper_resolve") }, want: `the meta surface registers no tool "gitlab_helper_resolve"`},
		{name: "individual tool", surface: func(s surfaceNames) { delete(s.individual, "gitlab_widget_graph") }, want: `the individual surface registers no tool "gitlab_widget_graph"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			surfaces := testSurfaces()
			tt.surface(surfaces)
			_, err := assemble(testBuilds(t), surfaces, nil, testGrants())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("assemble() error = %v, want it to say %s", err, tt.want)
			}
		})
	}
}

func TestAssemble_ActionWithoutIndividualTool_IsServedOnTheOtherSurfaces(t *testing.T) {
	probe := testAction("probe", "", nil)
	catalog := testCatalog(t, testGroup("gitlab_widget", actioncatalog.SurfaceKindMetaGroup, nil, probe))
	ref, err := assemble([]build{{tier: edition.Free, catalog: catalog}}, surfaceNames{meta: map[string]bool{"gitlab_widget": true}}, nil, testGrants())
	if err != nil {
		t.Fatalf("assemble() error = %v", err)
	}
	if got := ref.groups[0].actions[0].individual; got != "" {
		t.Errorf("individual = %q, want none", got)
	}
}

// TestAssemble_ActionTheGrantsTableHoldsNoClassicScopeFor_IsRefused verifies
// an action whose row is missing, or holds no classic scope, stops the run
// and says which command fills it in, rather than printing a token line that
// would be a guess: the catalog gains an action before the table is
// regenerated for it, and the pages are generated from both.
func TestAssemble_ActionTheGrantsTableHoldsNoClassicScopeFor_IsRefused(t *testing.T) {
	cases := []struct {
		name string
		row  *finegrained.Requirement
	}{
		{name: "no row"},
		{name: "unknown scope", row: &finegrained.Requirement{Paths: [][]uint32{{0}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probe := actioncatalog.Action{
				Name:           "probe",
				Route:          toolutil.ActionRoute{InputSchema: schemaOf(nil)},
				IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_widget_probe"},
				FineGrained:    tc.row,
			}
			catalog := testCatalog(t, testGroup("gitlab_widget", actioncatalog.SurfaceKindMetaGroup, nil, probe))
			surfaces := surfaceNames{meta: map[string]bool{"gitlab_widget": true}, individual: map[string]bool{"gitlab_widget_probe": true}}
			_, err := assemble([]build{{tier: edition.Free, catalog: catalog}}, surfaces, nil, testGrants())
			if err == nil || !strings.Contains(err.Error(), "widget.probe: the action grants table holds no classic scope for it; run make gen-action-grants first") {
				t.Errorf("assemble() error = %v, want the action named and the generator to run", err)
			}
		})
	}
}

// TestAssemble_SyntheticBuilds_ReadsEachActionsTokenRequirements verifies an
// action carries what its row says a token needs: the classic scope, the
// scopes its group demands beside it, the fine-grained description of its
// row in the table, and the domain it is filed under on the permissions page,
// and the reference carries the release the table was recorded from.
func TestAssemble_SyntheticBuilds_ReadsEachActionsTokenRequirements(t *testing.T) {
	ref := testReference(t)
	if ref.version != "19.4.1" {
		t.Errorf("version = %q, want the table's release without its edition", ref.version)
	}
	tests := []struct {
		id      string
		classic finegrained.ClassicScope
		scopes  []string
		domain  string
	}{
		{id: "widget.list", classic: finegrained.ClassicReadAPI, scopes: []string{"admin_mode"}, domain: "widget"},
		{id: "widget.create", classic: finegrained.ClassicAPI, scopes: []string{"admin_mode"}, domain: "widget"},
		{id: "helper.resolve", classic: finegrained.ClassicReadAPI, domain: "helper"},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			action := actionByID(t, ref, tt.id)
			if action.classic != tt.classic || !slices.Equal(action.scopes, tt.scopes) || action.domain != tt.domain {
				t.Errorf("classic, scopes, domain = %s, %v, %q, want %s, %v, %q", action.classic, action.scopes, action.domain, tt.classic, tt.scopes, tt.domain)
			}
			if action.fineGrained == nil || len(action.fineGrained.AnyOf) != 1 || action.fineGrained.AnyOf[0].Needs[0].Permissions[0] != "Widget: Read" {
				t.Errorf("fineGrained = %+v, want the widget read the row names", action.fineGrained)
			}
		})
	}
}

func TestClassIndex_EachInstanceClass_HasItsOwnIndex(t *testing.T) {
	if classIndex(false) != 0 || classIndex(true) != 1 {
		t.Errorf("classIndex = %d, %d, want 0 for self-managed and 1 for GitLab.com", classIndex(false), classIndex(true))
	}
}

func TestDefaultBuilds_CatalogFails_NamesTheBuild(t *testing.T) {
	original := buildCatalog
	t.Cleanup(func() { buildCatalog = original })
	for name, tc := range map[string]struct {
		fails edition.Build
		want  string
	}{
		"the first":                         {edition.BuildCommunity, "build the free catalog (GitLab.com false): boom"},
		"the unlicensed Enterprise Edition": {edition.BuildEnterprise, "build the free catalog of an unlicensed Enterprise Edition: boom"},
	} {
		t.Run(name, func(t *testing.T) {
			buildCatalog = func(_ *gitlabclient.Client, cfg *config.ServerConfig) (*actioncatalog.Catalog, gitlabtools.WithheldActions, error) {
				if cfg.Build == tc.fails {
					return nil, gitlabtools.WithheldActions{}, errors.New("boom")
				}
				return actioncatalog.NewCatalog(), gitlabtools.WithheldActions{}, nil
			}
			_, err := defaultBuilds()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("defaultBuilds() error = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestAssemble_WhatCommunityEditionLacks_IsMarkedWithTheBuild verifies an
// action and a parameter an unlicensed Enterprise Edition serves and Community
// Edition does not are marked with the build in each language, that GitLab.com
// serving them too changes nothing, and that a parameter of such an action
// carries no mark of its own.
func TestAssemble_WhatCommunityEditionLacks_IsMarkedWithTheBuild(t *testing.T) {
	widened := testAction("list", "gitlab_widget_list", func(action *actioncatalog.Action) {
		action.Route.InputSchema = schemaOf(nil, "project_id", "approver")
	})
	narrow := testAction("list", "gitlab_widget_list", func(action *actioncatalog.Action) {
		action.Route.InputSchema = schemaOf(nil, "project_id")
		action.Route.TierPruned = map[string]string{"approver": toolutil.NeedsEnterpriseBuild}
	})
	collect := testAction("graph", "gitlab_widget_graph", func(action *actioncatalog.Action) {
		action.Route.InputSchema = schemaOf(nil, "tag")
	})
	catalog := func(actions ...actioncatalog.Action) *actioncatalog.Catalog {
		return testCatalog(t, testGroup("gitlab_widget", actioncatalog.SurfaceKindMetaGroup, nil, actions...))
	}
	builds := []build{
		{tier: edition.Free, catalog: catalog(narrow)},
		{unlicensed: true, tier: edition.Free, catalog: catalog(widened, collect)},
		{dotcom: true, tier: edition.Free, catalog: catalog(widened, collect)},
	}
	ref, err := assemble(builds, testSurfaces(), nil, testGrants())
	if err != nil {
		t.Fatalf("assemble() error = %v", err)
	}
	graph, list := actionByID(t, ref, "widget.graph"), actionByID(t, ref, "widget.list")
	if !graph.enterpriseOnly || graph.dotcomOnly || graph.selfManagedOnly || tierLabel(graph) != "Free (Enterprise Edition)" {
		t.Errorf("widget.graph is labeled %q with enterpriseOnly %t, want the build alone", tierLabel(graph), graph.enterpriseOnly)
	}
	if list.enterpriseOnly || tierLabel(list) != "Free" {
		t.Errorf("widget.list is labeled %q, want Free", tierLabel(list))
	}
	if table := parameterTable(list, english); !strings.Contains(table, "`approver` (Enterprise Edition)") || strings.Contains(table, "`project_id` (") {
		t.Errorf("the parameters of widget.list read %s, want the approver alone marked", table)
	}
	if table := parameterTable(graph, english); strings.Contains(table, "(") {
		t.Errorf("the parameters of widget.graph read %s, want no mark beside the action's own", table)
	}
	for _, lang := range []language{english, spanish} {
		t.Run(lang.code, func(t *testing.T) {
			blocks := strings.Join(availability(ref.groups[0], lang), "\n")
			if want := fmt.Sprintf(lang.servedBuilds, "Free", 1, 2, 2); !strings.Contains(blocks, want) {
				t.Errorf("the availability reads %q, want %q in it", blocks, want)
			}
			if intro := actionsIntro(ref.groups[0], lang, "19.7"); !strings.HasSuffix(intro, lang.paramEnterpriseNote) {
				t.Errorf("the intro reads %q, want the note on the marked parameter", intro)
			}
			var section strings.Builder
			writeAction(&section, graph, lang, func(string) string { return "" })
			if want := fmt.Sprintf(lang.factTier, fmt.Sprintf(lang.factEnterpriseOnly, "Free")); !strings.Contains(section.String(), want) {
				t.Errorf("the action reads %q, want %q in it", section.String(), want)
			}
		})
	}
}

// TestAssemble_RealCatalog_EnterpriseBuildActions_AreLabeled verifies the
// labels of the actions only an Enterprise Edition build has in the catalog
// this binary builds, and of an input only that build reads.
func TestAssemble_RealCatalog_EnterpriseBuildActions_AreLabeled(t *testing.T) {
	ref := mustRealReference(t)
	for id, want := range map[string]string{
		"admin.license_get":            "Free (Self-Managed, Enterprise Edition)",
		"release.evidence_create":      "Free (Enterprise Edition)",
		"admin.experiment_list":        "Free (GitLab.com)",
		"merge_request.list":           "Free",
		"merge_request.approval_state": "Premium",
	} {
		t.Run(id, func(t *testing.T) {
			if got := tierLabel(actionByID(t, ref, id)); got != want {
				t.Errorf("tierLabel() = %q, want %q", got, want)
			}
		})
	}
	for _, p := range actionByID(t, ref, "merge_request.list").params {
		if want := strings.HasPrefix(p.name, "approved_by_"); (p.need == toolutil.NeedsEnterpriseBuild) != want {
			t.Errorf("merge_request.list %s asks for %q, want the build = %t", p.name, p.need, want)
		}
	}
}

// TestAssemble_RealCatalog_RegistrationFeaturesAndGitLabDotCom_AreMarked
// verifies how the pages mark, in the catalog this binary builds, what an
// Enterprise Edition without a license has once registration features are on
// and what GitLab.com alone has: actions, parameters and values, with the note
// that explains each mark in both languages.
func TestAssemble_RealCatalog_RegistrationFeaturesAndGitLabDotCom_AreMarked(t *testing.T) {
	ref := mustRealReference(t)
	wiki := actionByID(t, ref, "group.wiki_list")
	if got, want := tierLabel(wiki), "Premium (Registration Features)"; got != want {
		t.Errorf("group.wiki_list is labeled %q, want %q", got, want)
	}
	for id, marks := range map[string][]string{
		"project.update":                   {"`mirror` (Premium, Registration Features)", "`web_based_commit_signing_enabled` (GitLab.com)", "`visibility` |"},
		"group.wiki_list":                  {"`group_id` |"},
		"search.code":                      {"`num_context_lines` (Premium, Registration Features)", "`advanced` (Premium, Registration Features)"},
		"search.merge_requests":            {"`author_username` (Premium, Registration Features)", "`source_branch` (Premium, Registration Features)", "`state` |"},
		"project.integration_delete":       {"`google-cloud-platform-artifact-registry` (GitLab.com)", "`github` (Premium, Registration Features)"},
		"project.integration_delete_group": {"`workday` (Ultimate, GitLab.com)"},
	} {
		t.Run(id, func(t *testing.T) {
			// The columns are padded, so the spaces are folded first.
			table := strings.Join(strings.Fields(parameterTable(actionByID(t, ref, id), english)), " ")
			for _, mark := range marks {
				if !strings.Contains(table, mark) {
					t.Errorf("the parameters of %s do not read %q", id, mark)
				}
			}
		})
	}
	for _, lang := range []language{english, spanish} {
		t.Run(lang.code, func(t *testing.T) {
			assertInstanceNotes(t, ref, lang, "gitlab_group", true)
			assertInstanceNotes(t, ref, lang, "gitlab_branch", false)
			var section strings.Builder
			writeAction(&section, wiki, lang, func(string) string { return "" })
			if want := fmt.Sprintf(lang.factTier, fmt.Sprintf(lang.factRegistration, "Premium")); !strings.Contains(section.String(), want) {
				t.Errorf("group.wiki_list reads %q, want %q in it", section.String(), want)
			}
		})
	}
}

// assertInstanceNotes checks whether the page of a group opens with the notes on
// registration features and on GitLab.com.
func assertInstanceNotes(t *testing.T, ref reference, lang language, tool string, want bool) {
	t.Helper()
	at := slices.IndexFunc(ref.groups, func(group *refGroup) bool { return group.tool == tool })
	if at < 0 {
		t.Fatalf("the reference has no group %s", tool)
	}
	intro := actionsIntro(ref.groups[at], lang, "19.7")
	for _, note := range []string{lang.registrationNote, lang.dotcomNote} {
		if strings.Contains(intro, note) != want {
			t.Errorf("the page of %s opens with %q; it holds %q = %t, want %t", tool, intro, note, !want, want)
		}
	}
}

// realReference is the reference of the catalog this binary builds, made
// once: building it costs seconds, and every test that needs it only reads it.
var realReference = sync.OnceValues(func() (reference, error) {
	builds, err := defaultBuilds()
	if err != nil {
		return reference{}, err
	}
	return assemble(builds, defaultSurfaces(), gitlabtools.MetaToolScopes, actiongrants.Table())
})

// TestAssemble_RealCatalog_NamesTheActionsRefusedToAnOAuthToken verifies the
// routes the table marks refused to an OAuth token reach the actions they
// were declared for in the catalog this binary builds: the five that act on
// the calling token alone (the associations of the calling token among them),
// the model registry's package file download and the package registry routes
// that read a personal access token only where a package manager sends one
// (the Conan, Debian, Helm, NuGet, RPM, RubyGems and Terraform downloads and
// the Debian distributions), which no OAuth token can run, and the personal
// token read, which reads the calling token only when it is given no id.
func TestAssemble_RealCatalog_NamesTheActionsRefusedToAnOAuthToken(t *testing.T) {
	ref := mustRealReference(t)
	everyWay, some := []string{}, []string{}
	for _, group := range ref.groups {
		for _, action := range group.actions {
			switch {
			case action.oauthRefusedEveryWay:
				everyWay = append(everyWay, action.id)
			case len(action.oauthRefused) > 0:
				some = append(some, action.id)
			}
		}
	}
	slices.Sort(everyWay)
	slices.Sort(some)
	wantEveryWay := []string{
		"access.token_group_rotate_self", "access.token_personal_revoke_self", "access.token_personal_rotate_self",
		"access.token_personal_self_associations", "access.token_project_rotate_self", "model_registry.download",
		"package.conan_package_file_download", "package.conan_recipe_file_download",
		"package.conan_v2_package_file_download", "package.conan_v2_recipe_file_download",
		"package.debian_distribution_create", "package.debian_distribution_delete", "package.debian_distribution_get",
		"package.debian_distribution_key_get", "package.debian_distribution_list", "package.debian_distribution_update",
		"package.debian_file_download",
		"package.group_debian_distribution_create", "package.group_debian_distribution_delete",
		"package.group_debian_distribution_get", "package.group_debian_distribution_key_get",
		"package.group_debian_distribution_list", "package.group_debian_distribution_update",
		"package.group_debian_file_download", "package.group_terraform_module_download", "package.helm_chart_download",
		"package.instance_conan_package_file_download", "package.instance_conan_recipe_file_download",
		"package.nuget_package_download", "package.rpm_file_download", "package.rubygem_download",
		"package.terraform_module_download", "package.terraform_module_version_download",
	}
	if !slices.Equal(everyWay, wantEveryWay) {
		t.Errorf("actions refused to an OAuth token on every way = %v, want %v", everyWay, wantEveryWay)
	}
	if want := []string{"access.token_personal_get"}; !slices.Equal(some, want) {
		t.Errorf("actions refused to an OAuth token on some ways = %v, want %v", some, want)
	}
}

// mustRealReference is realReference, failing the test on an error.
//
// It defers with the comparisons of a committed artifact, since the real
// reference reads each action's classic scope from the generated fine-grained
// table: below the top of a stack that table is regenerated only where the
// stack lands, so a layer that adds an action would fail every caller on the
// action's missing row rather than on anything the caller checks.
func mustRealReference(t *testing.T) reference {
	t.Helper()
	freshness.SkipIfDeferred(t)
	ref, err := realReference()
	if err != nil {
		t.Fatalf("real reference: %v", err)
	}
	return ref
}

func TestDefaultBuilds_RealCatalog_BuildsEachClassAtEachTierInOrder(t *testing.T) {
	builds, err := defaultBuilds()
	if err != nil {
		t.Fatalf("defaultBuilds() error = %v", err)
	}
	var shape []string
	for _, b := range builds {
		shape = append(shape, tierNames[b.tier]+map[bool]string{false: "/self-managed", true: "/gitlab.com"}[b.dotcom]+map[bool]string{true: "/unlicensed"}[b.unlicensed])
	}
	want := []string{"Free/self-managed", "Free/self-managed/unlicensed", "Free/gitlab.com", "Premium/self-managed", "Premium/gitlab.com", "Ultimate/self-managed", "Ultimate/gitlab.com"}
	if !slices.Equal(shape, want) {
		t.Errorf("builds = %v, want %v", shape, want)
	}
	_, onCommunity := builds[0].catalog.Action("release.evidence_create")
	_, onEnterprise := builds[1].catalog.Action("release.evidence_create")
	if onCommunity || !onEnterprise {
		t.Errorf("release.evidence_create served on Community Edition %t, on an unlicensed Enterprise Edition %t, want the second only", onCommunity, onEnterprise)
	}
	_, selfManaged := builds[5].catalog.Action("orbit.status")
	_, dotcom := builds[6].catalog.Action("orbit.status")
	if selfManaged || !dotcom {
		t.Errorf("orbit.status served self-managed %t, GitLab.com %t, want GitLab.com only", selfManaged, dotcom)
	}
	if _, ok := builds[0].catalog.Action("discover_project.resolve"); !ok {
		t.Error("the Free build lacks the standalone discover_project.resolve")
	}
}

func TestDefaultSurfaces_RealCatalog_ListsBothInstanceClasses(t *testing.T) {
	surfaces := defaultSurfaces()
	for _, name := range []string{"gitlab_branch", "gitlab_orbit", "gitlab_discover_project", "gitlab_interactive_issue_create"} {
		t.Run("meta "+name, func(t *testing.T) {
			if !surfaces.meta[name] {
				t.Errorf("meta surface lacks %s", name)
			}
		})
	}
	for _, name := range []string{"gitlab_branch_list", "gitlab_orbit_status", "gitlab_server_status"} {
		t.Run("individual "+name, func(t *testing.T) {
			if !surfaces.individual[name] {
				t.Errorf("individual surface lacks %s", name)
			}
		})
	}
}

func TestAssemble_RealCatalog_ServerHealthCheckHasNoIndividualTool(t *testing.T) {
	ref := mustRealReference(t)
	health := actionByID(t, ref, "server.health_check")
	if health.individual != "" || health.metaTool != "gitlab_server" {
		t.Errorf("server.health_check tools = meta %q, individual %q", health.metaTool, health.individual)
	}
	if orbit := actionByID(t, ref, "orbit.query"); !orbit.dotcomOnly {
		t.Error("orbit.query is not GitLab.com only")
	}
}

// TestAssemble_RealCatalog_OrbitAdminWrites_AreSelfManagedOnly verifies that
// the fold marks an action no GitLab.com build serves, the three Orbit
// administrator writes since issue 2083, as self-managed only and not as
// GitLab.com only, that an action every class serves carries neither mark,
// and that the summary table's tier cell names the class with a mark that
// reads the same in both languages.
func TestAssemble_RealCatalog_OrbitAdminWrites_AreSelfManagedOnly(t *testing.T) {
	ref := mustRealReference(t)
	for _, id := range []string{"orbit.exclude_group", "orbit.instance_start_trial", "orbit.unexclude_group"} {
		t.Run(id, func(t *testing.T) {
			action := actionByID(t, ref, id)
			if !action.selfManagedOnly || action.dotcomOnly {
				t.Errorf("selfManagedOnly, dotcomOnly = %t, %t, want true, false", action.selfManagedOnly, action.dotcomOnly)
			}
			if got := tierLabel(action); got != "Premium (Self-Managed)" {
				t.Errorf("tierLabel() = %q, want %q", got, "Premium (Self-Managed)")
			}
		})
	}
	t.Run("an action every class serves", func(t *testing.T) {
		action := actionByID(t, ref, "server.health_check")
		if action.selfManagedOnly || action.dotcomOnly {
			t.Errorf("server.health_check selfManagedOnly, dotcomOnly = %t, %t, want false, false", action.selfManagedOnly, action.dotcomOnly)
		}
		if got := tierLabel(action); got != "Free" {
			t.Errorf("tierLabel() = %q, want Free", got)
		}
	})
	if got := tierLabel(actionByID(t, ref, "orbit.query")); got != "Premium (GitLab.com)" {
		t.Errorf("tierLabel(orbit.query) = %q, want %q", got, "Premium (GitLab.com)")
	}
}

// metaToolsPages are the meta-tools page and its Spanish twin. Their count
// tables are written by hand, so nothing but the test below holds them to the
// catalog.
var metaToolsPages = []string{
	"site/src/content/docs/tools/meta-tools.mdx",
	"site/src/content/docs/es/tools/meta-tools.mdx",
}

// countRow is a row of a count table: a meta-tool in code, then one count per
// tier the table states.
var countRow = regexp.MustCompile("^\\| `(gitlab_[a-z0-9_]+)` +((?:\\| +[0-9]+ +)+)\\|")

// entryCount is the entry_count of the page's gitlab://tools manifest
// example, which is a read on Free/CE.
var entryCount = regexp.MustCompile(`"entry_count": ([0-9]+)`)

// countTables reads a page's count tables in page order, each row as its tool
// and its counts joined by slashes ("gitlab_branch 11/11/11"). A table is a
// run of lines that start with a pipe, and one without a count row is not a
// count table.
func countTables(page string) [][]string {
	var tables [][]string
	var current []string
	for line := range strings.SplitSeq(page, "\n") {
		if !strings.HasPrefix(line, "|") {
			if len(current) > 0 {
				tables = append(tables, current)
				current = nil
			}
			continue
		}
		if m := countRow.FindStringSubmatch(line); m != nil {
			counts := strings.Fields(strings.ReplaceAll(m[2], "|", " "))
			current = append(current, m[1]+" "+strings.Join(counts, "/"))
		}
	}
	if len(current) > 0 {
		tables = append(tables, current)
	}
	return tables
}

// catalogCountTables is what the page's three count tables have to state, in
// the same form as countTables: the meta-tools Free serves with their counts
// at Free, Premium and Ultimate, then the ones Premium adds with theirs at
// Premium and Ultimate, then the ones Ultimate adds with the one count they
// have. Counts are a self-managed instance's, so a group only GitLab.com
// serves is in none of them.
func catalogCountTables(ref reference) [][]string {
	tables := make([][]string, len(tiers))
	for _, group := range ref.groups {
		served := group.served[classIndex(false)]
		first := slices.IndexFunc(served[:], func(n int) bool { return n > 0 })
		if group.standalone || first < 0 {
			continue
		}
		var counts []string
		for _, n := range served[first:] {
			counts = append(counts, strconv.Itoa(n))
		}
		tables[first] = append(tables[first], group.tool+" "+strings.Join(counts, "/"))
	}
	return tables
}

// rowsOnlyIn lists the rows of a that b lacks.
func rowsOnlyIn(a, b []string) []string {
	var only []string
	for _, row := range a {
		if !slices.Contains(b, row) {
			only = append(only, row)
		}
	}
	return only
}

// TestMetaToolsPage_RealCatalog_CountsWhatTheCatalogServes holds the count
// tables of the meta-tools page, in English and in Spanish, to the catalog
// this binary builds: the table of the meta-tools every tier serves, the two
// of the ones Premium and Ultimate add, and the entry_count of the manifest
// example, which counts every action Free serves, the standalone tools'
// included. The tables are written by hand, and three of their rows fell
// behind when an action joined their groups (issue 1658). It reads the rows,
// never the prose around them.
func TestMetaToolsPage_RealCatalog_CountsWhatTheCatalogServes(t *testing.T) {
	freshness.SkipIfDeferred(t)
	ref := mustRealReference(t)
	root, err := mcpsurface.ProjectRoot()
	if err != nil {
		t.Fatalf("project root: %v", err)
	}
	want := catalogCountTables(ref)
	wantEntries := strconv.Itoa(ref.served[classIndex(false)][edition.Free])
	for _, rel := range metaToolsPages {
		t.Run(rel, func(t *testing.T) {
			content, readErr := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			if readErr != nil {
				t.Fatalf("read the page: %v", readErr)
			}
			got := countTables(string(content))
			if len(got) != len(want) {
				t.Fatalf("the page has %d count tables, want %d: the meta-tools Free serves, then the ones Premium and Ultimate add", len(got), len(want))
			}
			for i, tier := range tiers {
				if slices.Equal(got[i], want[i]) {
					continue
				}
				lacks, extra := rowsOnlyIn(want[i], got[i]), rowsOnlyIn(got[i], want[i])
				if lacks == nil && extra == nil {
					t.Errorf("the table of the meta-tools %s brings has the rows the catalog serves, but not once each in tool name order: the page reads %q, want %q",
						tierNames[tier], got[i], want[i])
					continue
				}
				t.Errorf("the table of the meta-tools %s brings, in tool name order: the catalog serves %q, which the page lacks, and the page states %q, which the catalog does not serve",
					tierNames[tier], lacks, extra)
			}
			entries := entryCount.FindAllStringSubmatch(string(content), -1)
			if len(entries) != 1 || entries[0][1] != wantEntries {
				t.Errorf("entry_count of the manifest example = %q, want one, of %s", entries, wantEntries)
			}
		})
	}
}
