// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go holds the published-ID assertions for the project
// import/export actions, and what the catalog serves of the imports'
// overrides below the tier each needs.
//
// The test package is external on purpose. The oracle for "does this ID
// exist" is the canonical catalog, which only [tools.BuildActionCatalog]
// builds, and internal/tools imports this package: an in-package test could
// not reach the catalog without an import cycle, so it could only compare the
// constants against a domain prefix written out beside them. That is the shape
// the defect hid in, since the prefix was itself what was wrong.
package projectimportexport_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projectimportexport"
)

// hintActionPattern matches the canonical ID inside the sentence
// [toolutil.HintAction] renders, which is "Use action 'id' to purpose".
var hintActionPattern = regexp.MustCompile(`Use action '([^']+)' to `)

// TestActionSpecs_Relation_PublishesTheFourAnImportRestores holds the
// relation a single import restores to the four GitLab has one for.
func TestActionSpecs_Relation_PublishesTheFourAnImportRestores(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range projectimportexport.ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		"relation_import.relation": {"issues", "merge_requests", "milestones", "ci_pipelines"},
	})
}

// TestActionSpecs_OverrideParams_PublishTheirValuesOnEveryImport holds the
// closed attributes the three imports override to the values the create of a
// project declares, the same on each: who sees a feature, with public beside
// for the two a project opens to anyone, and how it merges and builds.
func TestActionSpecs_OverrideParams_PublishTheirValuesOnEveryImport(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range projectimportexport.ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	want := map[string][]string{
		"visibility":                    {"private", "internal", "public"},
		"merge_method":                  {"merge", "rebase_merge", "ff"},
		"squash_option":                 {"never", "always", "default_on", "default_off"},
		"auto_devops_deploy_strategy":   {"continuous", "manual", "timed_incremental"},
		"auto_cancel_pending_pipelines": {"enabled", "disabled"},
		"build_git_strategy":            {"fetch", "clone"},
		"package_registry_access_level": {"disabled", "private", "enabled", "public"},
		"pages_access_level":            {"disabled", "private", "enabled", "public"},
	}
	for _, feature := range []string{
		"analytics", "builds", "container_registry", "environments", "feature_flags", "forking", "infrastructure",
		"issues", "merge_requests", "model_experiments", "model_registry", "monitor", "releases", "repository",
		"requirements", "security_and_compliance", "snippets", "wiki",
	} {
		want[feature+"_access_level"] = []string{"disabled", "private", "enabled"}
	}
	enums := map[string][]string{}
	for _, action := range []string{"import_from_file", "import_from_url", "import_from_s3"} {
		for field, values := range want {
			enums[action+".override_params."+field] = values
		}
	}
	testutil.AssertInputEnums(t, schemas, enums)
}

// TestImports_OverrideParams_SayWhichOnesTheArchiveUndoes holds the three
// imports to telling a caller that the feature and Auto DevOps settings they
// override are put back by an archive that carries its own, and what sets them
// instead.
func TestImports_OverrideParams_SayWhichOnesTheArchiveUndoes(t *testing.T) {
	catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Tier: edition.Free})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	for _, id := range []actioncatalog.ActionID{"project.import_from_file", "project.import_from_url", "project.import_from_s3"} {
		t.Run(string(id), func(t *testing.T) {
			action, held := catalog.Action(id)
			if !held {
				t.Fatalf("the Free catalog holds no %s", id)
			}
			properties, _ := action.Route.InputSchema["properties"].(map[string]any)
			param, _ := properties["override_params"].(map[string]any)
			text, _ := param["description"].(string)
			for _, want := range []string{
				"an access level", "issues, merge requests, wiki, snippets or container registry toggle",
				"auto_devops_enabled", "auto_devops_deploy_strategy", "does not stick where the archive carries its own value",
				"project.update", "project.import_status",
			} {
				if !strings.Contains(text, want) {
					t.Errorf("override_params of %s reads %q, want it to say %q", id, text, want)
				}
			}
		})
	}
}

// TestImports_PaidOverrides_AreOfferedFromTheirTier holds the overrides of the
// three imports to the tier of the feature behind each. Without the license
// GitLab drops the authorization label, and stores the number of approvals and
// the requirements level for features the project does not have.
func TestImports_PaidOverrides_AreOfferedFromTheirTier(t *testing.T) {
	free, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Tier: edition.Free})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	for _, id := range []actioncatalog.ActionID{"project.import_from_file", "project.import_from_url", "project.import_from_s3"} {
		action, held := free.Action(id)
		if !held {
			t.Fatalf("the Free catalog holds no %s", id)
		}
		for param, tier := range map[string]string{
			"override_params.approvals_before_merge":                      "premium",
			"override_params.external_authorization_classification_label": "premium",
			"override_params.requirements_access_level":                   "ultimate",
			"override_params.merge_method":                                "",
		} {
			t.Run(string(id)+" "+param, func(t *testing.T) {
				if got := action.Route.TierPruned[param]; got != tier {
					t.Errorf("%s of %s is left to tier %q, want %q", param, id, got, tier)
				}
			})
		}
	}
}

// TestPublishedActionIDs_NameActionsTheCatalogHolds holds every canonical ID
// this package offers a model to the catalog that has to resolve it.
//
// Both halves of that surface are read from what the package really publishes:
// the RelatedActions of each ActionSpec, and the hint rendered into the export
// status card. Until this existed nothing compared either against the catalog,
// and all five IDs named the owner package as the domain
// ("projectimportexport.export_status") where the catalog aggregates these
// actions into the project group ("project.export_status"). Every one of them
// answered a model "unknown action" the first time it followed the hint.
func TestPublishedActionIDs_NameActionsTheCatalogHolds(t *testing.T) {
	client := testutil.NewTestClient(t, http.NotFoundHandler())
	catalog, err := tools.BuildActionCatalog(client, tools.ActionCatalogOptions{
		Tier:       edition.Ultimate,
		IncludeMCP: true,
	})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}

	type publishedID struct{ where, id string }
	var published []publishedID
	for _, spec := range projectimportexport.ActionSpecs(client) {
		for _, related := range spec.RelatedActions {
			published = append(published, publishedID{where: "related action of " + spec.Name, id: related})
		}
	}
	for _, id := range hintActionPattern.FindAllStringSubmatch(exportStatusMarkdown(t), -1) {
		published = append(published, publishedID{where: "hint on the export status card", id: id[1]})
	}

	// A silent collection would make every assertion below vacuous, which is
	// the way this test could rot into proving nothing.
	if len(published) == 0 {
		t.Fatal("collected no published action IDs, so the test asserts nothing")
	}

	for _, p := range published {
		t.Run(p.where+" "+p.id, func(t *testing.T) {
			if _, ok := catalog.Action(actioncatalog.ActionID(p.id)); !ok {
				t.Errorf("published action ID %q resolves to no action in the catalog", p.id)
			}
		})
	}
}

// exportStatusMarkdown renders the export status card and returns its text, so
// the hint is read as a model receives it rather than from the constant behind
// it.
func exportStatusMarkdown(t *testing.T) string {
	t.Helper()
	result := projectimportexport.FormatExportStatusMarkdown(projectimportexport.ExportStatusOutput{
		ID:                1,
		Name:              "example",
		PathWithNamespace: "group/example",
		ExportStatus:      "finished",
	})
	if len(result.Content) == 0 {
		t.Fatal("FormatExportStatusMarkdown() returned no content")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("FormatExportStatusMarkdown() content = %T, want *mcp.TextContent", result.Content[0])
	}
	return text.Text
}
