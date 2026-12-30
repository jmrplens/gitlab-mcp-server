// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_ids_test.go holds this package against the catalog: every canonical
// action ID it publishes to a model, in an ActionSpec's RelatedActions and in
// the hints its Markdown writes, must name an action the catalog really builds.
//
// It is an external test package (projects_test) on purpose. The oracle is the
// catalog, which lives in internal/tools and imports this package, so only a
// test binary outside the package under test can hold one against the other; an
// in-package test file would be an import cycle. Asserting the corrected
// literal beside the constant would prove nothing, since both halves would be
// the same mistake written twice.
package projects_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/hints"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projects"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ownerPackage is the OwnerPackage every spec of this domain declares, and
// so the key its actions are found under in the catalog.
const ownerPackage = "projects"

// outputPkgPath is where this domain's output types are declared, which is
// how the registered Markdown formatters of this package are told from the
// several hundred registered by the others. It is read off a type of the
// package rather than spelled here, so it cannot drift from the package; and
// the import that costs is what lets gobco read this package at all, since
// its bridge into an external test package copies the package's import from
// a test file, and a file naming the package only as a string leaves the
// bridge importing "".
var outputPkgPath = reflect.TypeFor[projects.Output]().PkgPath()

// ultimateCatalog builds the canonical catalog at the highest tier, since the
// push-rule and mirror actions this package publishes are Premium and would be
// absent from a Free build, where a reference to one would read as an ID that
// resolves to nothing.
func ultimateCatalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Tier: edition.Ultimate})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	return catalog
}

// TestProjectWrites_PaidSettings_AreOfferedFromTheirTier holds the settings
// GitLab takes and does nothing with until a license brings the feature, the
// requirements access level stored among them, to the tier that has them: the
// create, the create for a user and the edit leave each out of what they offer
// below it and refuse a call that gives one, naming the tier. Merged results
// pipelines are offered to an Enterprise Edition without a license as well,
// which keeps them while its registration features are on.
func TestProjectWrites_PaidSettings_AreOfferedFromTheirTier(t *testing.T) {
	shared := map[string]string{
		"merge_request_title_regex":             "premium",
		"merge_request_title_regex_description": "premium",
		"requirements_access_level":             "ultimate",
	}
	updateOnly := map[string]string{
		"merge_trains_enabled":            "premium",
		"merge_trains_skip_train_allowed": "premium",
	}
	offers := map[actioncatalog.ActionID][]map[string]string{
		"project.create":          {shared},
		"project.create_for_user": {shared},
		"project.update":          {shared, updateOnly},
	}
	for _, instance := range []struct {
		name  string
		build edition.Build
		// mergedResults is what merge_pipelines_enabled needs there.
		mergedResults string
	}{
		{name: "Community Edition", build: edition.BuildCommunity, mergedResults: toolutil.NeedsRegistrationFeatures},
		{name: "Enterprise Edition without a license", build: edition.BuildEnterprise},
	} {
		t.Run(instance.name, func(t *testing.T) {
			free, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Tier: edition.Free, Build: instance.build})
			if err != nil {
				t.Fatalf("BuildActionCatalog() error = %v", err)
			}
			for id, params := range offers {
				for _, group := range params {
					assertOfferedFrom(t, free, id, group)
				}
			}
			assertOfferedFrom(t, free, "project.update", map[string]string{"merge_pipelines_enabled": instance.mergedResults})
		})
	}
}

// assertOfferedFrom holds each param of the action to what the catalog leaves
// it to: a tier or the build, where it is out of the served schema, or nothing,
// where it is in it.
func assertOfferedFrom(t *testing.T, catalog *actioncatalog.Catalog, id actioncatalog.ActionID, params map[string]string) {
	t.Helper()
	action, held := catalog.Action(id)
	if !held {
		t.Fatalf("the catalog holds no %s", id)
	}
	served, _ := action.Route.InputSchema["properties"].(map[string]any)
	for param, needs := range params {
		t.Run(string(id)+" "+param, func(t *testing.T) {
			if got := action.Route.TierPruned[param]; got != needs {
				t.Errorf("%s of %s is left to %q, want %q", param, id, got, needs)
			}
			if _, offered := served[param]; offered != (needs == "") {
				t.Errorf("%s of %s offered = %v, want %v", param, id, offered, needs == "")
			}
		})
	}
}

// TestProjectWrites_ParamTexts_SayWhatGitLabDoes holds the descriptions that
// told a caller something else: the committer check of a push rule compares
// the committer with the user who pushes and not with the project's members,
// the toggles of the project's features are the deprecated spelling of the
// access levels, and merged results pipelines are ignored without the edition
// or the license they need.
func TestProjectWrites_ParamTexts_SayWhatGitLabDoes(t *testing.T) {
	catalog := ultimateCatalog(t)
	const verified = "one of their own verified emails"
	for _, tc := range []struct {
		action actioncatalog.ActionID
		param  string
		want   string
	}{
		{"project.push_rule_add", "commit_committer_check", verified},
		{"project.push_rule_edit", "commit_committer_check", verified},
		{"project.update", "issues_enabled", "deprecated: use issues_access_level"},
		{"project.update", "merge_requests_enabled", "deprecated: use merge_requests_access_level"},
		{"project.update", "wiki_enabled", "deprecated: use wiki_access_level"},
		{"project.update", "jobs_enabled", "deprecated: use builds_access_level"},
		{"project.update", "public_builds", "deprecated: use public_jobs"},
		{"project.update", "merge_pipelines_enabled", "registration features"},
	} {
		t.Run(string(tc.action)+" "+tc.param, func(t *testing.T) {
			action, held := catalog.Action(tc.action)
			if !held {
				t.Fatalf("the catalog holds no %s", tc.action)
			}
			properties, _ := action.Route.InputSchema["properties"].(map[string]any)
			param, _ := properties[tc.param].(map[string]any)
			if text, _ := param["description"].(string); !strings.Contains(text, tc.want) {
				t.Errorf("%s of %s reads %q, want it to say %q", tc.param, tc.action, text, tc.want)
			}
		})
	}
}

// assertResolves fails when id names no action of the catalog, naming where the
// ID was published so the failure points at the line to fix.
func assertResolves(t *testing.T, catalog *actioncatalog.Catalog, site, id string) {
	t.Helper()
	if _, ok := catalog.Action(actioncatalog.ActionID(id)); !ok {
		t.Errorf("%s publishes action ID %q, which the catalog does not hold", site, id)
	}
}

// TestProjectRelatedActions_EveryPublishedID_ResolvesInTheCatalog walks the
// RelatedActions of every project action as the catalog itself materialized
// them, and checks each names an action a model could go on to call.
func TestProjectRelatedActions_EveryPublishedID_ResolvesInTheCatalog(t *testing.T) {
	catalog := ultimateCatalog(t)

	var owned int
	for _, action := range catalog.Actions() {
		if action.OwnerPackage != ownerPackage {
			continue
		}
		owned++
		for _, related := range action.RelatedActions {
			assertResolves(t, catalog, string(action.ID)+" RelatedActions", related)
		}
	}
	if owned == 0 {
		t.Fatalf("the catalog holds no action owned by %q; the join this test rests on is broken", ownerPackage)
	}
}

// TestProjectHints_EveryPublishedID_ResolvesInTheCatalog renders every Markdown
// formatter this package registers with a populated fixture and checks each
// action ID the guidance invites a model to call.
//
// The formatters are driven rather than read, because a hint spelled inline at
// the call site is published just like one behind a constant, and most of this
// package's are spelled inline.
func TestProjectHints_EveryPublishedID_ResolvesInTheCatalog(t *testing.T) {
	catalog := ultimateCatalog(t)

	hinted := hints.HintedActionIDs(t, outputPkgPath)
	if len(hinted) == 0 {
		t.Fatalf("no formatter of %s wrote a hint; the fixture no longer reaches the guidance block", outputPkgPath)
	}
	for outputType, ids := range hinted {
		t.Run(outputType, func(t *testing.T) {
			for _, id := range ids {
				assertResolves(t, catalog, outputType, id)
			}
		})
	}
}
