// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/freshness"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamic"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/securityscanprofiles"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestCollectedActionSpecs_ProjectIntoActionCatalog covers CollectedActionSpecs with table-driven subtests for project into action catalog.
func TestCollectedActionSpecs_ProjectIntoActionCatalog(t *testing.T) {
	testCases := []struct {
		name       string
		client     *gitlabclient.Client
		enterprise bool
	}{
		{name: "base"},
		{name: "self-managed enterprise", enterprise: true},
		{name: "gitlab.com enterprise", client: newGitLabDotComClient(t), enterprise: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			catalog, catalogErr := BuildActionCatalog(tc.client, ActionCatalogOptions{Enterprise: tc.enterprise, Build: edition.BuildEnterprise})
			if catalogErr != nil {
				t.Fatalf("BuildActionCatalog() error = %v", catalogErr)
			}

			// The catalog applies the central tier filter; align the raw collected
			// specs to the same effective tier so route parity is comparable.
			tier := edition.TierForEnterprise(tc.enterprise)
			collected := forInstanceClass(CollectActionSpecs(tc.client), tc.client.IsGitLabDotCom())
			for _, specGroup := range filterActionSpecGroupsByTier(collected, tier, edition.BuildEnterprise) {
				t.Run(specGroup.ToolName, func(t *testing.T) {
					catalogGroup, ok := catalog.Group(specGroup.ToolName)
					if !ok {
						t.Fatalf("catalog missing group %s", specGroup.ToolName)
					}
					specRoutes, routeErr := toolutil.ActionSpecsToMapWithError(specGroup.Actions)
					if routeErr != nil {
						t.Fatalf("ActionSpecsToMapWithError() error = %v", routeErr)
					}
					assertActionRouteParity(t, specGroup.ToolName, specRoutes, catalogGroup.ActionMap())
					assertSpecProjectionParity(t, specGroup.ToolName, specGroup.Actions)
				})
			}
		})
	}
}

// TestCollectedActionSpecs_ContentKindDeclarations_OverrideTheDerivation
// holds every content kind a spec declares to the one thing a declaration is
// for: naming a kind the catalog would otherwise get wrong (issue 1168).
//
// The catalog derives the kind from what the action does
// ([toolutil.ResolveContentKind]), so a declaration agreeing with it answers
// nothing and would only hide the derivation from the next reader. Five
// packages declared a kind on every action before the derivation existed,
// nearly all of them what the derivation gives; what is left is the handful
// of lists whose output carries something beside the list and no pagination
// block. The specs of both instances are read, since GitLab.com collects
// actions a self-managed instance does not, and so are the two kinds of spec
// the catalog takes from elsewhere: the gitlab_server group's, which the
// catalog adds after the collected groups, and the standalone utilities',
// which the meta and individual surfaces register from their own projection.
// That projection carries no declaration today, and reading it is what holds
// one to this rule the day it does.
func TestCollectedActionSpecs_ContentKindDeclarations_OverrideTheDerivation(t *testing.T) {
	instances := []struct {
		name   string
		dotcom bool
	}{{name: "self-managed"}, {name: "GitLab.com", dotcom: true}}
	for _, instance := range instances {
		t.Run(instance.name, func(t *testing.T) {
			declarations := 0
			for _, group := range everyDeclaringSpecGroup(t, UnboundClient(instance.dotcom)) {
				for _, spec := range group.Actions {
					if strings.TrimSpace(spec.ContentKind) == "" {
						continue
					}
					declarations++
					undeclared := spec
					undeclared.ContentKind = ""
					if toolutil.ResolveContentKind(undeclared) == strings.TrimSpace(spec.ContentKind) {
						t.Errorf("%s %s declares content kind %q, which the catalog derives anyway; remove the declaration",
							group.ToolName, spec.Name, spec.ContentKind)
					}
				}
			}
			if declarations == 0 {
				t.Error("no spec declares a content kind, so the rule was never exercised")
			}
		})
	}
}

// everyDeclaringSpecGroup is every spec a content kind can be declared on,
// grouped by the tool that serves it: the collected domain groups, the
// gitlab_server group's specs, and each standalone utility's projection.
func everyDeclaringSpecGroup(t *testing.T, client *gitlabclient.Client) []ActionSpecGroup {
	t.Helper()
	groups := append(CollectActionSpecs(client), ActionSpecGroup{ToolName: "gitlab_server", Actions: mcpHealthActionSpecs(client)})
	for _, standalone := range StandaloneSurfaceToolSpecs(client) {
		spec, err := standalone.ActionSpec()
		if err != nil {
			t.Fatalf("%s ActionSpec() error = %v", standalone.Name, err)
		}
		groups = append(groups, ActionSpecGroup{ToolName: standalone.Name, Actions: []toolutil.ActionSpec{spec}})
	}
	return groups
}

// TestCollectedActionSpecs_KnownGuidancePreserved covers CollectedActionSpecs with table-driven subtests for known guidance preserved.
func TestCollectedActionSpecs_KnownGuidancePreserved(t *testing.T) {
	specsByTool, err := actionSpecGroupsByTool(CollectActionSpecs(newGitLabDotComClient(t)))
	if err != nil {
		t.Fatalf("actionSpecGroupsByTool() error = %v", err)
	}

	testCases := []struct {
		toolName string
		action   string
		keys     []string
	}{
		{toolName: "gitlab_merge_request", action: "create", keys: []string{"source_branch", "target_branch", "milestone_id", "project_id"}},
		{toolName: "gitlab_issue", action: "link_create", keys: []string{"project_id", "issue_iid", "target_project_id", "target_issue_iid", "link_type"}},
		{toolName: "gitlab_group", action: "epic_issue_assign", keys: []string{"full_path", "child_project_path", "child_iid"}},
		{toolName: "gitlab_job", action: "token_scope_remove_project", keys: []string{"project_id", "target_project_id"}},
		{toolName: "gitlab_access", action: "deploy_token_delete_project", keys: []string{"project_id", "deploy_token_id"}},
	}

	for _, tc := range testCases {
		t.Run(tc.toolName+"/"+tc.action, func(t *testing.T) {
			routes, routeErr := toolutil.ActionSpecsToMapWithError(specsByTool[tc.toolName])
			if routeErr != nil {
				t.Fatalf("ActionSpecsToMapWithError() error = %v", routeErr)
			}
			route, ok := routes[tc.action]
			if !ok {
				t.Fatalf("%s specs missing action %q", tc.toolName, tc.action)
			}
			assertGuidanceKeys(t, tc.toolName, tc.action, route.ParameterGuidance, tc.keys)
		})
	}
}

// TestCollectedActionSpecs_DeclareCatalogOwnership verifies CollectedActionSpecs when declare catalog ownership.
func TestCollectedActionSpecs_DeclareCatalogOwnership(t *testing.T) {
	owners := sourceToolPackageNames(t)
	owners["tools"] = struct{}{}
	var missingGroupOwners []string
	var unknownGroupOwners []string
	var missingActionOwners []string
	var unknownActionOwners []string

	for _, group := range CollectActionSpecs(newGitLabDotComClient(t)) {
		groupOwner := strings.TrimSpace(group.OwnerPackage)
		if groupOwner == "" {
			missingGroupOwners = append(missingGroupOwners, group.ToolName)
		} else if _, ok := owners[groupOwner]; !ok {
			unknownGroupOwners = append(unknownGroupOwners, fmt.Sprintf("%s owner %s", group.ToolName, groupOwner))
		}
		for _, spec := range group.Actions {
			actionOwner := strings.TrimSpace(spec.OwnerPackage)
			if actionOwner == "" {
				missingActionOwners = append(missingActionOwners, group.ToolName+"."+spec.Name)
				continue
			}
			if _, ok := owners[actionOwner]; !ok {
				unknownActionOwners = append(unknownActionOwners, fmt.Sprintf("%s.%s owner %s", group.ToolName, spec.Name, actionOwner))
			}
		}
	}

	if len(missingGroupOwners)+len(unknownGroupOwners)+len(missingActionOwners)+len(unknownActionOwners) > 0 {
		sort.Strings(missingGroupOwners)
		sort.Strings(unknownGroupOwners)
		sort.Strings(missingActionOwners)
		sort.Strings(unknownActionOwners)
		t.Fatalf("catalog ownership drift:\nmissing group owners: %v\nunknown group owners: %v\nmissing action owners: %v\nunknown action owners: %v", missingGroupOwners, unknownGroupOwners, missingActionOwners, unknownActionOwners)
	}
}

// TestActionSpecGroup_EmptySpecsReturnsNil verifies empty groups are omitted
// before catalog construction.
func TestActionSpecGroup_EmptySpecsReturnsNil(t *testing.T) {
	if groups := actionSpecGroup("gitlab_empty", nil); groups != nil {
		t.Fatalf("actionSpecGroup(empty) = %+v, want nil", groups)
	}
}

// TestActionSpecGroupsByTool_RejectsInvalidSpecs verifies grouping reports
// blank tool names, blank actions, duplicates, and still sorts valid specs.
func TestActionSpecGroupsByTool_RejectsInvalidSpecs(t *testing.T) {
	groups := []ActionSpecGroup{
		{ToolName: " ", Actions: []toolutil.ActionSpec{toolutil.NewActionSpec("ignored", testCatalogActionRoute(), toolutil.ActionSpecOptions{})}},
		{ToolName: "gitlab_test", Actions: []toolutil.ActionSpec{
			toolutil.NewActionSpec("zeta", testCatalogActionRoute(), toolutil.ActionSpecOptions{}),
			{Name: ""},
			toolutil.NewActionSpec("alpha", testCatalogActionRoute(), toolutil.ActionSpecOptions{}),
			toolutil.NewActionSpec("alpha", testCatalogActionRoute(), toolutil.ActionSpecOptions{}),
		}},
	}

	byTool, err := actionSpecGroupsByTool(groups)
	if err == nil {
		t.Fatal("expected grouped validation errors")
	}
	for _, want := range []string{"tool name", "action spec name is required", "duplicate action"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %q, want %q", err.Error(), want)
			}
		})
	}
	specs := byTool["gitlab_test"]
	if len(specs) != 4 {
		t.Fatalf("gitlab_test specs = %d, want 4", len(specs))
	}
	if specs[1].Name != "alpha" || specs[3].Name != "zeta" {
		t.Fatalf("sorted specs = %+v, want blank, alpha, alpha, zeta", specs)
	}
}

// TestActionSpecGroupsByTool_DuplicateActionNames_KeepDeclarationOrder pins the
// stability of the per-tool sort.
//
// A duplicate action name is reported as an error and the specs are returned
// anyway, so the order decides which of the two a reader working from the
// returned slice sees first. The sort is stable for exactly that reason: a
// comparison that answered true for two equal names would reorder them, and the
// error would then name one spec while the slice handed back the other.
func TestActionSpecGroupsByTool_DuplicateActionNames_KeepDeclarationOrder(t *testing.T) {
	groups := []ActionSpecGroup{{ToolName: "gitlab_test", Actions: []toolutil.ActionSpec{
		toolutil.NewActionSpec("duplicate", testCatalogActionRoute(), toolutil.ActionSpecOptions{Usage: "declared first"}),
		toolutil.NewActionSpec("duplicate", testCatalogActionRoute(), toolutil.ActionSpecOptions{Usage: "declared second"}),
		toolutil.NewActionSpec("zeta", testCatalogActionRoute(), toolutil.ActionSpecOptions{Usage: "declared last"}),
	}}}

	byTool, err := actionSpecGroupsByTool(groups)
	if err == nil {
		t.Fatal("actionSpecGroupsByTool() error = nil, want the duplicate action name reported")
	}
	specs := byTool["gitlab_test"]
	if len(specs) != 3 {
		t.Fatalf("gitlab_test specs = %d, want all three kept for the caller to inspect", len(specs))
	}
	got := []string{specs[0].Usage, specs[1].Usage, specs[2].Usage}
	want := []string{"declared first", "declared second", "declared last"}
	if !slices.Equal(got, want) {
		t.Errorf("sorted specs = %v, want %v: two specs of one name must stay in declaration order", got, want)
	}
}

// TestSortedActionSpecGroups_EmptyReturnsNil verifies nil inputs are preserved.
func TestSortedActionSpecGroups_EmptyReturnsNil(t *testing.T) {
	if got := sortedActionSpecGroups(nil); got != nil {
		t.Fatalf("sortedActionSpecGroups(nil) = %+v, want nil", got)
	}
}

// TestSortedActionSpecGroups_SortsByToolNameAndKeepsDeclarationOrder covers
// both halves of the sort every collected catalog is assembled through.
//
// The order is what makes a catalog deterministic: the groups reach
// [BuildActionCatalog] in it, and the merge that folds overrides in reads it.
// Two groups contributing to one tool are ordered by declaration, so a domain
// that splits its specs across two builders keeps the order it wrote them in;
// a comparison that answered true for two equal tool names would swap those.
func TestSortedActionSpecGroups_SortsByToolNameAndKeepsDeclarationOrder(t *testing.T) {
	groups := []ActionSpecGroup{
		{ToolName: "gitlab_zeta", Title: "first zeta"},
		{ToolName: "gitlab_alpha", Title: "alpha"},
		{ToolName: "gitlab_zeta", Title: "second zeta"},
	}

	sorted := sortedActionSpecGroups(groups)

	got := []string{sorted[0].Title, sorted[1].Title, sorted[2].Title}
	want := []string{"alpha", "first zeta", "second zeta"}
	if !slices.Equal(got, want) {
		t.Errorf("sorted groups = %v, want %v", got, want)
	}
	if groups[0].Title != "first zeta" {
		t.Errorf("input group 0 = %q, want the caller's slice left untouched", groups[0].Title)
	}
}

// TestEnterpriseGroupBuilders_CarryTheirOwnDescription pins the four catalog
// groups that document their own actions instead of taking the curated
// snapshot text.
//
// The description is what a model reads to decide whether the group can do what
// it was asked, and these four describe GraphQL-only domains whose parameters
// appear nowhere else. It is set where the group is built, so a domain that
// contributed no specs yields no group rather than an assignment guarded
// against a slice that cannot be empty.
func TestEnterpriseGroupBuilders_CarryTheirOwnDescription(t *testing.T) {
	cases := []struct {
		name       string
		build      actionSpecGroupBuilder
		wantPrefix string
	}{
		{name: "gitlab_compliance", build: buildComplianceActionSpecs, wantPrefix: "Manage GitLab compliance frameworks via GraphQL"},
		{name: "gitlab_security_attribute", build: buildSecurityAttributeActionSpecs, wantPrefix: "Manage GitLab security attributes via GraphQL"},
		{name: "gitlab_security_category", build: buildSecurityCategoryActionSpecs, wantPrefix: "Manage GitLab security categories via GraphQL"},
		{name: "gitlab_security_scan_profile", build: buildSecurityScanProfileActionSpecs, wantPrefix: "Attach, detach, and inspect GitLab security scan profiles"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			groups := tc.build(nil)
			if len(groups) != 1 {
				t.Fatalf("%s builder returned %d groups, want exactly one", tc.name, len(groups))
			}
			if groups[0].ToolName != tc.name {
				t.Errorf("tool name = %q, want %q", groups[0].ToolName, tc.name)
			}
			if !strings.HasPrefix(groups[0].Description, tc.wantPrefix) {
				t.Errorf("description = %q, want it to start with %q", groups[0].Description, tc.wantPrefix)
			}
		})
	}
}

// TestSecurityScanProfileGroup_Description_OffersTheNamesTheirReleasesAndTheRefusals
// verifies that the meta group description, which a model on the meta surface
// reads where the individual surface reads the attach usage line, carries the
// same three sentences: the default profile names attach takes, the release
// each needs, and the scan types attach refuses by name. It used to offer the
// names alone, so a meta caller was never told container_scanning would be
// refused.
func TestSecurityScanProfileGroup_Description_OffersTheNamesTheirReleasesAndTheRefusals(t *testing.T) {
	groups := buildSecurityScanProfileActionSpecs(nil)
	if len(groups) != 1 {
		t.Fatalf("builder returned %d groups, want exactly one", len(groups))
	}
	sentences := map[string]string{
		"names":    securityscanprofiles.DefaultProfileNames,
		"releases": securityscanprofiles.DefaultProfileFloors,
		"refusals": securityscanprofiles.RefusedByName,
	}
	for name, want := range sentences {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(groups[0].Description, want) {
				t.Errorf("description = %q, want it to carry %q", groups[0].Description, want)
			}
		})
	}
}

// neededRelease matches the sentence an input names a GitLab release in, and
// releaseNumber each release it names.
var (
	neededRelease = regexp.MustCompile(`Needs GitLab [^"]*`)
	releaseNumber = regexp.MustCompile(`\b(\d+)\.(\d+)\b`)
)

// TestWorkItemInputs_NamedRelease_IsOneTheRequestRunsOn holds every release an
// input of these actions names to one the request it goes in can run on.
// client-go reads the item with WorkItem.features, which GitLab has from 18.9,
// so an older GitLab refuses the whole request whatever release the input
// itself arrived in. A filter both lists share may name an older one for the
// work item list, which reaches it when returned_fields asks for no widget,
// as long as it names the one the epic list needs too.
func TestWorkItemInputs_NamedRelease_IsOneTheRequestRunsOn(t *testing.T) {
	const featuresMajor, featuresMinor = 18, 9
	specsByTool, err := actionSpecGroupsByTool(CollectActionSpecs(newGitLabDotComClient(t)))
	if err != nil {
		t.Fatalf("actionSpecGroupsByTool() error = %v", err)
	}
	for tool, actions := range map[string][]string{
		"gitlab_issue": {"work_item_get", "work_item_create", "work_item_update"},
		"gitlab_group": {"epic_list", "epic_get", "epic_create", "epic_update"},
	} {
		for _, action := range actions {
			t.Run(tool+"/"+action, func(t *testing.T) {
				index := slices.IndexFunc(specsByTool[tool], func(spec toolutil.ActionSpec) bool { return spec.Name == action })
				if index < 0 {
					t.Fatalf("%s has no action %q", tool, action)
				}
				schema, marshalErr := json.Marshal(specsByTool[tool][index].Route.InputSchema)
				if marshalErr != nil {
					t.Fatalf("marshal the input schema: %v", marshalErr)
				}
				for _, sentence := range neededRelease.FindAllString(string(schema), -1) {
					if !slices.ContainsFunc(releaseNumber.FindAllStringSubmatch(sentence, -1), func(release []string) bool {
						major, _ := strconv.Atoi(release[1])
						minor, _ := strconv.Atoi(release[2])
						return major > featuresMajor || major == featuresMajor && minor >= featuresMinor
					}) {
						t.Errorf("an input says %q, and the request it goes in needs GitLab %d.%d", sentence, featuresMajor, featuresMinor)
					}
				}
			})
		}
	}
}

// sourceToolPackageNames supports source tool package names assertions in tools tests.
func sourceToolPackageNames(t *testing.T) map[string]struct{} {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	owners := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			owners[entry.Name()] = struct{}{}
		}
	}
	return owners
}

// TestActionSpecSurfacePolicy_MetadataProjectsPerSurface verifies ActionSpecSurfacePolicy when metadata projects per surface.
func TestActionSpecSurfacePolicy_MetadataProjectsPerSurface(t *testing.T) {
	spec, handlerCalled := surfacePolicyTestSpec(t)
	metaRoutes := assertSurfacePolicyMetaProjection(t, spec, handlerCalled)
	assertSurfacePolicyDynamicProjection(t, spec)
	assertSurfacePolicySchemaProjection(t, metaRoutes)
	assertSurfacePolicyIndividualProjection(t, spec)
}

func surfacePolicyTestSpec(t *testing.T) (toolutil.ActionSpec, *bool) {
	t.Helper()
	openWorldOverride := false
	handlerCalled := false
	route := toolutil.ActionRoute{
		Handler: func(_ context.Context, params map[string]any) (any, error) {
			handlerCalled = true
			if params["project_id"] != "123" {
				t.Errorf("handler project_id = %v, want 123", params["project_id"])
				return nil, fmt.Errorf("unexpected project_id %v", params["project_id"])
			}
			return map[string]any{"ok": true}, nil
		},
		Destructive: true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"project_id": map[string]any{"type": "string", "description": "GitLab project ID,required"},
			},
			"required":             []any{"project_id"},
			"additionalProperties": false,
		},
		OutputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"ok": map[string]any{"type": "boolean"},
			},
		},
		ParameterGuidance: map[string]toolutil.ParameterGuidance{
			"project_id": {SemanticRole: "gitlab project id"},
		},
	}
	spec := toolutil.NewActionSpec("delete", route, toolutil.ActionSpecOptions{
		Aliases:        []string{"remove repository"},
		Tags:           []string{"project", "destructive"},
		Usage:          "Delete a project permanently; use project.archive for reversible changes.",
		RelatedActions: []string{"project.archive"},
		ParameterGuidance: map[string]toolutil.ParameterGuidance{
			"project_id": {
				ValueSource:      "prompt project reference",
				CommonConfusions: []string{"target_project_id belongs to project sharing actions"},
			},
		},
		Destructive:  true,
		Idempotent:   true,
		OpenWorld:    true,
		OwnerPackage: "projects",
		IndividualTool: toolutil.IndividualToolSpec{
			Name:        "gitlab_project_delete",
			Title:       "Delete Project",
			Description: "Delete a GitLab project.",
			AnnotationOverrides: toolutil.IndividualToolAnnotationOverrides{
				OpenWorld: &openWorldOverride,
			},
		},
	})
	return spec, &handlerCalled
}

func assertSurfacePolicyMetaProjection(t *testing.T, spec toolutil.ActionSpec, handlerCalled *bool) toolutil.ActionMap {
	t.Helper()
	metaRoutes, err := toolutil.ActionSpecsToMapWithError([]toolutil.ActionSpec{spec})
	if err != nil {
		t.Fatalf("ActionSpecsToMapWithError() error = %v", err)
	}
	metaRoute := metaRoutes["delete"]
	if metaRoute.Handler == nil {
		t.Fatal("meta route lost handler")
	}
	if _, handlerErr := metaRoute.Handler(context.Background(), map[string]any{"project_id": "123"}); handlerErr != nil {
		t.Fatalf("meta route handler error = %v", handlerErr)
	}
	if !*handlerCalled {
		t.Fatal("meta route handler was not called")
	}
	if got := metaRoute.ParameterGuidance["project_id"].SemanticRole; got != "gitlab project id" {
		t.Fatalf("meta route guidance semantic role = %q", got)
	}
	if got := metaRoute.ParameterGuidance["project_id"].ValueSource; got != "prompt project reference" {
		t.Fatalf("meta route guidance value source = %q", got)
	}

	metaPrefix := toolutil.MetaToolDescriptionPrefix("gitlab_project", metaRoutes)
	if !strings.Contains(metaPrefix, "Action params schema: gitlab://tools/gitlab_project.<action>.") {
		t.Fatalf("meta description prefix missing schema hint: %q", metaPrefix)
	}
	if !strings.Contains(metaPrefix, "delete.project_id: gitlab project id. Source: prompt project reference") {
		t.Fatalf("meta description prefix missing parameter guidance: %q", metaPrefix)
	}
	if strings.Contains(metaPrefix, "Delete a GitLab project.") {
		t.Fatalf("meta description prefix leaked individual tool prose: %q", metaPrefix)
	}
	return metaRoutes
}

// surfacePolicyRelatedSpec is the action the spec under test cross-links to.
//
// It belongs in the group because the dynamic registry publishes a cross-link
// only when the session it serves can run it: a related ID the catalog does
// not hold is dropped rather than handed to a model as a next step it would be
// told is unknown. Without this the projection assertion would be checking
// that a dead link survives.
func surfacePolicyRelatedSpec() toolutil.ActionSpec {
	return toolutil.NewActionSpec("archive", toolutil.ActionRoute{
		Handler:     func(context.Context, map[string]any) (any, error) { return map[string]any{"ok": true}, nil },
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}, toolutil.ActionSpecOptions{
		Usage:          "Archive a project reversibly.",
		OwnerPackage:   "projects",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_project_archive", Title: "Archive Project"},
	})
}

func assertSurfacePolicyDynamicProjection(t *testing.T, spec toolutil.ActionSpec) {
	t.Helper()
	group, err := actioncatalog.GroupFromSpecs(actioncatalog.GroupOptions{ToolName: "gitlab_project"}, []toolutil.ActionSpec{spec, surfacePolicyRelatedSpec()})
	if err != nil {
		t.Fatalf("GroupFromSpecs() error = %v", err)
	}
	catalog := actioncatalog.NewCatalog()
	if addErr := catalog.AddGroup(group); addErr != nil {
		t.Fatalf("AddGroup() error = %v", addErr)
	}
	registry := dynamic.NewRegistryFromCatalog(catalog)

	_, searchOutput, err := registry.Search(context.Background(), nil, dynamic.SearchInput{Query: "remove repository", Limit: 1})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if searchOutput.Count != 1 || searchOutput.Results[0].ID != "project.delete" {
		t.Fatalf("search result = %+v, want project.delete", searchOutput.Results)
	}
	searchResult := searchOutput.Results[0]
	if searchResult.SchemaURI != "gitlab://tools/project.delete" {
		t.Fatalf("search schema URI = %q", searchResult.SchemaURI)
	}
	if searchResult.Usage != spec.Usage {
		t.Fatalf("search usage = %q, want spec usage", searchResult.Usage)
	}

	_, describeOutput, err := registry.Describe(context.Background(), nil, dynamic.DescribeInput{Action: "project.delete"})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	if describeOutput.Count != 1 {
		t.Fatalf("describe count = %d, want 1", describeOutput.Count)
	}
	description := describeOutput.Actions[0]
	if description.ParamGuidance["project_id"].ValueSource != "prompt project reference" {
		t.Fatalf("describe parameter guidance = %+v", description.ParamGuidance["project_id"])
	}
	if got := strings.Join(description.RelatedActions, ","); got != "project.archive" {
		t.Fatalf("describe related actions = %q", got)
	}
	if description.Example.Arguments["action"] != "project.delete" {
		t.Fatalf("describe example action = %v", description.Example.Arguments["action"])
	}
}

func assertSurfacePolicySchemaProjection(t *testing.T, metaRoutes toolutil.ActionMap) {
	t.Helper()
	schema, ok := toolutil.LookupMetaActionSchema(map[string]toolutil.ActionMap{"gitlab_project": metaRoutes}, "gitlab_project", "delete")
	if !ok {
		t.Fatal("schema resource lookup failed")
	}
	if schema["x_destructive"] != true {
		t.Fatalf("schema x_destructive = %v", schema["x_destructive"])
	}
	properties, _ := schema["properties"].(map[string]any)
	if _, hasConfirm := properties["confirm"]; !hasConfirm {
		t.Fatalf("schema properties missing confirm: %+v", properties)
	}
	xGuidance, _ := schema["x_parameter_guidance"].(map[string]any)
	projectGuidance, _ := xGuidance["project_id"].(map[string]any)
	if projectGuidance["semantic_role"] != "gitlab project id" || projectGuidance["value_source"] != "prompt project reference" {
		t.Fatalf("schema parameter guidance = %+v", projectGuidance)
	}
}

func assertSurfacePolicyIndividualProjection(t *testing.T, spec toolutil.ActionSpec) {
	t.Helper()
	individual, err := toolutil.IndividualToolFromActionSpec(spec, toolutil.IndividualToolProjectionOptions{Description: "fallback description", Icons: toolutil.IconProject})
	if err != nil {
		t.Fatalf("IndividualToolFromActionSpec() error = %v", err)
	}
	if individual.Name != "gitlab_project_delete" || individual.Title != "Delete Project" || individual.Description != "Delete a GitLab project." {
		t.Fatalf("individual projection = name %q title %q description %q", individual.Name, individual.Title, individual.Description)
	}
	if individual.Annotations == nil || individual.Annotations.OpenWorldHint == nil || *individual.Annotations.OpenWorldHint {
		t.Fatalf("individual open-world annotation = %+v, want override false", individual.Annotations)
	}
	individualInputSchema, ok := individual.InputSchema.(map[string]any)
	if !ok {
		t.Fatalf("individual input schema type = %T, want map[string]any", individual.InputSchema)
	}
	if individualInputSchema["x_parameter_guidance"] != nil {
		t.Fatalf("individual input schema leaked schema-resource guidance extension: %+v", individualInputSchema["x_parameter_guidance"])
	}
}

// TestIndividualToolProjection_RepresentativeDomainParity verifies IndividualToolProjection when representative domain parity.
func TestIndividualToolProjection_RepresentativeDomainParity(t *testing.T) {
	session := newMCPSession(t, auditHandler(), true)
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}
	toolsByName := make(map[string]*mcp.Tool, len(result.Tools))
	for _, tool := range result.Tools {
		toolsByName[tool.Name] = tool
	}

	// The session is a self-managed one, which is served no GitLab.com-only action.
	specsByTool, err := actionSpecGroupsByTool(forInstanceClass(CollectActionSpecs(nil), false))
	if err != nil {
		t.Fatalf("actionSpecGroupsByTool() error = %v", err)
	}

	for _, toolName := range []string{"gitlab_project", "gitlab_issue", "gitlab_merge_request", "gitlab_job", "gitlab_group"} {
		t.Run(toolName, func(t *testing.T) {
			for _, spec := range specsByTool[toolName] {
				individualName := strings.TrimSpace(spec.IndividualTool.Name)
				actual, ok := toolsByName[individualName]
				if !ok {
					t.Fatalf("%s.%s individual tool %q is not registered", toolName, spec.Name, individualName)
				}
				projected, projectionErr := toolutil.IndividualToolFromActionSpec(spec, toolutil.IndividualToolProjectionOptions{
					Description: actual.Description,
					Icons:       actual.Icons,
				})
				if projectionErr != nil {
					t.Fatalf("%s.%s projection error = %v", toolName, spec.Name, projectionErr)
				}
				assertProjectedToolParity(t, toolName, spec.Name, actual, projected)
			}
		})
	}
}

// TestIndividualToolProjection_GoldenSnapshotParity verifies that every tool of
// the golden snapshot is what its spec projects on the instance the snapshot is
// taken for, a self-managed Ultimate one, so without what GitLab.com alone has.
func TestIndividualToolProjection_GoldenSnapshotParity(t *testing.T) {
	goldenPath := filepath.Join("testdata", "tools_individual.json")
	goldenData, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden file %s: %v", goldenPath, err)
	}
	var golden []toolSnapshot
	if unmarshalErr := json.Unmarshal(goldenData, &golden); unmarshalErr != nil {
		t.Fatalf("parse golden file %s: %v", goldenPath, unmarshalErr)
	}
	goldenByName := make(map[string]toolSnapshot, len(golden))
	for _, snapshot := range golden {
		goldenByName[snapshot.Name] = snapshot
	}
	specsByIndividualName := individualSpecsByToolNameMap(CollectActionSpecs(nil))

	var projectedTools []*mcp.Tool
	missingSpecs := make([]string, 0)
	for _, snapshot := range golden {
		if _, ok := standaloneIndividualToolExceptions[snapshot.Name]; ok {
			continue
		}
		specs := specsByIndividualName[snapshot.Name]
		if len(specs) == 0 {
			missingSpecs = append(missingSpecs, snapshot.Name)
			continue
		}
		for _, spec := range specs {
			spec = pruneSpecFieldsByTier(spec, edition.Ultimate, edition.BuildEnterprise)
			projected, projectionErr := toolutil.IndividualToolFromActionSpec(spec, toolutil.IndividualToolProjectionOptions{Description: snapshot.Description})
			if projectionErr != nil {
				t.Fatalf("project %s from ActionSpec: %v", snapshot.Name, projectionErr)
			}
			projectedTools = append(projectedTools, projected)
		}
	}
	if len(missingSpecs) > 0 {
		sort.Strings(missingSpecs)
		t.Fatalf("golden individual tools missing ActionSpec projections: %v", missingSpecs)
	}

	projectedSnapshots := buildSnapshots(t, projectedTools)
	var wantSnapshots []toolSnapshot
	for _, projected := range projectedSnapshots {
		want, ok := goldenByName[projected.Name]
		if !ok {
			t.Fatalf("projected individual tool %q missing from golden snapshot", projected.Name)
		}
		wantSnapshots = append(wantSnapshots, want)
	}
	compareSnapshotSlices(t, goldenPath, wantSnapshots, projectedSnapshots)
}

// TestIndividualToolMetadata_CatalogBackedCoverage verifies IndividualToolMetadata when catalog backed coverage.
func TestIndividualToolMetadata_CatalogBackedCoverage(t *testing.T) {
	session := newMCPSession(t, auditHandler(), true)
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}
	toolsByName := make(map[string]*mcp.Tool, len(result.Tools))
	for _, tool := range result.Tools {
		toolsByName[tool.Name] = tool
	}

	specNames := collectCatalogBackedIndividualToolNames(t, toolsByName)

	missingSpecs := make([]string, 0)
	for _, tool := range result.Tools {
		if _, ok := specNames[tool.Name]; ok {
			continue
		}
		if _, ok := standaloneIndividualToolExceptions[tool.Name]; ok {
			continue
		}
		missingSpecs = append(missingSpecs, tool.Name)
	}
	sort.Strings(missingSpecs)
	if len(missingSpecs) > 0 {
		t.Fatalf("individual tools missing ActionSpec metadata: %v", missingSpecs)
	}
}

func collectCatalogBackedIndividualToolNames(t *testing.T, toolsByName map[string]*mcp.Tool) map[string]string {
	t.Helper()
	specNames := make(map[string]string)
	duplicateSpecNames := make([]string, 0)
	for _, group := range forInstanceClass(CollectActionSpecs(nil), false) {
		duplicates := recordCatalogBackedGroupSpecs(t, specNames, toolsByName, group)
		duplicateSpecNames = append(duplicateSpecNames, duplicates...)
	}
	if len(duplicateSpecNames) > 0 {
		sort.Strings(duplicateSpecNames)
		t.Fatalf("unexpected shared individual tool references: %v", duplicateSpecNames)
	}
	return specNames
}

func recordCatalogBackedGroupSpecs(t *testing.T, specNames map[string]string, toolsByName map[string]*mcp.Tool, group ActionSpecGroup) []string {
	t.Helper()
	duplicates := make([]string, 0)
	for _, spec := range group.Actions {
		name := strings.TrimSpace(spec.IndividualTool.Name)
		if name == "" {
			t.Fatalf("%s.%s missing individual tool name", group.ToolName, spec.Name)
		}
		if duplicate := recordCatalogBackedSpecName(specNames, group, spec, name); duplicate != "" {
			duplicates = append(duplicates, duplicate)
		}
		if _, ok := toolsByName[name]; !ok {
			t.Fatalf("%s.%s references unregistered individual tool %q", group.ToolName, spec.Name, name)
		}
	}
	return duplicates
}

func recordCatalogBackedSpecName(specNames map[string]string, group ActionSpecGroup, spec toolutil.ActionSpec, name string) string {
	if previous, exists := specNames[name]; exists {
		if _, ok := sharedIndividualToolSpecNames[name]; !ok {
			return fmt.Sprintf("%s => %s, %s.%s", name, previous, group.ToolName, spec.Name)
		}
		return ""
	}
	specNames[name] = group.ToolName + "." + spec.Name
	return ""
}

// TestIndividualToolMetadata_SourceRegistrationUsesActionSpecProjection verifies IndividualToolMetadata when source registration uses action spec projection.
func TestIndividualToolMetadata_SourceRegistrationUsesActionSpecProjection(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}

	manualRegistrations := make([]string, 0)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(entry.Name(), "register.go")
		src, readErr := os.ReadFile(path)
		if os.IsNotExist(readErr) {
			continue
		}
		if readErr != nil {
			t.Fatalf("ReadFile %s: %v", path, readErr)
		}
		if !strings.Contains(string(src), "&mcp.Tool{") {
			continue
		}
		if reason, ok := manualRegistrationExceptions[path]; ok {
			t.Logf("allowing manual tool registration in %s: %s", path, reason)
			continue
		}
		manualRegistrations = append(manualRegistrations, path)
	}

	if len(manualRegistrations) > 0 {
		sort.Strings(manualRegistrations)
		t.Fatalf("tool register.go files must use ActionSpec individual projection instead of manual mcp.Tool metadata: %v", manualRegistrations)
	}
}

// standaloneIndividualToolExceptions lists manually registered tools that do not
// belong to a GitLab API action catalog group.
var standaloneIndividualToolExceptions = map[string]string{
	"gitlab_discover_project":           "dynamic standalone project discovery helper",
	"gitlab_interactive_issue_create":   "elicitation standalone multi-step workflow",
	"gitlab_interactive_mr_create":      "elicitation standalone multi-step workflow",
	"gitlab_interactive_project_create": "elicitation standalone multi-step workflow",
	"gitlab_interactive_release_create": "elicitation standalone multi-step workflow",
	"gitlab_server_status":              "server diagnostic helper outside the GitLab API catalog",
}

// manualRegistrationExceptions allows the few package-level registration files
// that intentionally stay outside ordinary GitLab API action projection.
var manualRegistrationExceptions = map[string]string{
	filepath.Join("dynamic", "register.go"): "dynamic catalog controller tools are generated from the canonical catalog surface, not individual GitLab API tools",
}

// sharedIndividualToolSpecNames records individual tool names that are projected
// from more than one canonical action for compatibility.
var sharedIndividualToolSpecNames = map[string]string{
	"gitlab_commit_list":      "shared by gitlab_repository.commit_list and gitlab_repository.file_history",
	"gitlab_issue_list_group": "shared by gitlab_group.issues and gitlab_issue.list_group",
	"gitlab_user_current":     "shared by gitlab_user.current and gitlab_user.me",
}

// individualSpecsByToolNameMap groups canonical specs by projected individual
// tool name.
func individualSpecsByToolNameMap(groups []ActionSpecGroup) map[string][]toolutil.ActionSpec {
	byName := make(map[string][]toolutil.ActionSpec)
	for _, group := range groups {
		for _, spec := range group.Actions {
			name := strings.TrimSpace(spec.IndividualTool.Name)
			if name != "" {
				byName[name] = append(byName[name], spec)
			}
		}
	}
	return byName
}

// compareSnapshotSlices compares expected and projected tool snapshots and
// reports only non-allowlisted drift. It compares nothing when the harness
// deferred the comparison ([freshness.SkipIfDeferred]).
func compareSnapshotSlices(t *testing.T, goldenPath string, want, got []toolSnapshot) {
	t.Helper()
	freshness.SkipIfDeferred(t)
	sortToolSnapshots(want)
	sortToolSnapshots(got)
	if len(want) != len(got) {
		diffs, err := diffSnapshots(want, got)
		if err != nil {
			t.Fatalf("diff snapshots: %v", err)
		}
		if len(diffs) > 0 {
			t.Errorf("Tool snapshots changed (%s). Found %d difference(s):\n%s\n\nRun with UPDATE_TOOLSNAPS=true to update golden files.",
				goldenPath, len(diffs), strings.Join(diffs, "\n"))
		}
		return
	}
	var diffs []string
	observed := projectionGapsObserved{schema: map[string]struct{}{}, annotation: map[string]struct{}{}}
	// The two slices are the same length by the guard above; the loop bound
	// repeats it so that the indexing is provably in range where it happens.
	for index := 0; index < len(want) && index < len(got); index++ {
		diffs = append(diffs, projectionDiffs(t, want[index], got[index], observed)...)
	}
	appendStaleProjectionGapDiffs(&diffs, "schema", knownIndividualProjectionSchemaGaps, observed.schema)
	appendStaleProjectionGapDiffs(&diffs, "annotation", knownIndividualProjectionAnnotationGaps, observed.annotation)
	if len(diffs) > 0 {
		sort.Strings(diffs)
		t.Fatalf("generated individual snapshot parity drift against %s:\n%s", goldenPath, strings.Join(diffs, "\n"))
	}
}

// projectionGapsObserved records which allowlisted projection gaps a
// comparison actually met, so an allowlist entry nothing meets any more can be
// reported as stale.
type projectionGapsObserved struct {
	schema     map[string]struct{}
	annotation map[string]struct{}
}

// projectionDiffs compares one expected snapshot with its projection and
// returns the drift, allowlisted gaps recorded in observed rather than
// reported.
func projectionDiffs(t *testing.T, wanted, projected toolSnapshot, observed projectionGapsObserved) []string {
	t.Helper()
	name := wanted.Name
	if name != projected.Name {
		return []string{fmt.Sprintf("%s projected name = %s", name, projected.Name)}
	}
	var diffs []string
	if wanted.Description != projected.Description {
		diffs = append(diffs, "CHANGED "+name+" description")
	}
	if !schemaJSONEqual(t, name, wanted.InputSchema, projected.InputSchema) {
		if _, ok := knownIndividualProjectionSchemaGaps[name]; !ok {
			diffs = append(diffs, schemaDiffMessage(t, name, wanted.InputSchema, projected.InputSchema))
		} else {
			observed.schema[name] = struct{}{}
		}
	}
	if !schemaJSONEqual(t, name, wanted.OutputSchema, projected.OutputSchema) {
		diffs = append(diffs, "CHANGED "+name+" outputSchema")
	}
	if !annotationsEqual(t, name, wanted.Annotations, projected.Annotations) {
		if _, ok := knownIndividualProjectionAnnotationGaps[name]; !ok {
			diffs = append(diffs, "CHANGED "+name+" annotations")
		} else {
			observed.annotation[name] = struct{}{}
		}
	}
	return diffs
}

// schemaDiffMessage formats a stable JSON schema diff for snapshot failures.
func schemaDiffMessage(t *testing.T, name string, want, got json.RawMessage) string {
	t.Helper()
	wantJSON, wantErr := normalizedSchemaJSON(want)
	if wantErr != nil {
		t.Fatalf("normalize want schema for %s: %v", name, wantErr)
	}
	gotJSON, gotErr := normalizedSchemaJSON(got)
	if gotErr != nil {
		t.Fatalf("normalize got schema for %s: %v", name, gotErr)
	}
	return "CHANGED " + name + " inputSchema:\n  old: " + string(wantJSON) + "\n  new: " + string(gotJSON)
}

// appendStaleProjectionGapDiffs reports allowlisted projection gaps that no
// longer appear in the generated snapshot.
func appendStaleProjectionGapDiffs(diffs *[]string, kind string, known map[string]string, observed map[string]struct{}) {
	for name := range known {
		if _, ok := observed[name]; !ok {
			*diffs = append(*diffs, fmt.Sprintf("STALE %s gap allowlist: %s", kind, name))
		}
	}
}

// sortToolSnapshots orders projected tool snapshots by name before comparison.
func sortToolSnapshots(snapshots []toolSnapshot) {
	sort.SliceStable(snapshots, func(left, right int) bool {
		return snapshots[left].Name < snapshots[right].Name
	})
}

// annotationsEqual reports whether projected MCP annotations match exactly.
func annotationsEqual(t *testing.T, name string, want, got *mcp.ToolAnnotations) bool {
	t.Helper()
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("marshal want annotations for %s: %v", name, err)
	}
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal got annotations for %s: %v", name, err)
	}
	return string(wantJSON) == string(gotJSON)
}

// schemaJSONEqual reports whether two JSON schemas are equal after normalizing
// unstable field order.
func schemaJSONEqual(t *testing.T, name string, want, got json.RawMessage) bool {
	t.Helper()
	wantJSON, wantErr := normalizedSchemaJSON(want)
	if wantErr != nil {
		t.Fatalf("normalize want schema for %s: %v", name, wantErr)
	}
	gotJSON, gotErr := normalizedSchemaJSON(got)
	if gotErr != nil {
		t.Fatalf("normalize got schema for %s: %v", name, gotErr)
	}
	return string(wantJSON) == string(gotJSON)
}

// normalizedSchemaJSON normalizes schema JSON for stable test assertions.
func normalizedSchemaJSON(raw json.RawMessage) ([]byte, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	normalizeSchemaValue("", value)
	return json.Marshal(value)
}

// normalizeSchemaValue recursively sorts JSON Schema `required` arrays so
// comparisons ignore map iteration order.
func normalizeSchemaValue(key string, value any) {
	switch typed := value.(type) {
	case map[string]any:
		for childKey, childValue := range typed {
			normalizeSchemaValue(childKey, childValue)
		}
	case []any:
		if key == "required" {
			required := make([]string, 0, len(typed))
			for _, item := range typed {
				field, ok := item.(string)
				if !ok {
					return
				}
				required = append(required, field)
			}
			sort.Strings(required)
			for index, field := range required {
				typed[index] = field
			}
			return
		}
		for _, childValue := range typed {
			normalizeSchemaValue("", childValue)
		}
	}
}

// knownIndividualProjectionAnnotationGaps tracks accepted annotation parity gaps
// until their source packages are migrated.
var knownIndividualProjectionAnnotationGaps = map[string]string{}

// knownIndividualProjectionSchemaGaps tracks accepted schema parity gaps until
// their source packages are migrated.
var knownIndividualProjectionSchemaGaps = map[string]string{}

// assertActionRouteParity checks action route parity invariants for tests.
func assertActionRouteParity(t *testing.T, toolName string, captured, specRoutes toolutil.ActionMap) {
	t.Helper()
	if len(specRoutes) != len(captured) {
		t.Fatalf("%s specs route count = %d, want %d; missing: %v", toolName, len(specRoutes), len(captured), missingRouteNames(captured, specRoutes))
	}
	for actionName, capturedRoute := range captured {
		specRoute, ok := specRoutes[actionName]
		if !ok {
			t.Fatalf("%s spec routes missing action %q", toolName, actionName)
		}
		if specRoute.Destructive != capturedRoute.Destructive {
			t.Fatalf("%s.%s destructive = %t, want %t", toolName, actionName, specRoute.Destructive, capturedRoute.Destructive)
		}
		if specRoute.InputSchema == nil {
			t.Fatalf("%s.%s missing input schema", toolName, actionName)
		}
		if specRoute.OutputSchema == nil {
			t.Fatalf("%s.%s missing output schema", toolName, actionName)
		}
	}
}

// assertSpecProjectionParity checks spec projection parity invariants for tests.
func assertSpecProjectionParity(t *testing.T, toolName string, specs []toolutil.ActionSpec) {
	t.Helper()
	group, err := actioncatalog.GroupFromSpecs(actioncatalog.GroupOptions{ToolName: toolName}, specs)
	if err != nil {
		t.Fatalf("GroupFromSpecs() error = %v", err)
	}
	if len(group.Actions) != len(specs) {
		t.Fatalf("%s projected action count = %d, want %d", toolName, len(group.Actions), len(specs))
	}
	for _, spec := range specs {
		action, ok := group.Actions[spec.Name]
		if !ok {
			t.Fatalf("%s projection missing action %q", toolName, spec.Name)
		}
		if !action.SpecBacked {
			t.Fatalf("%s.%s projection is not spec-backed", toolName, spec.Name)
		}
		if action.ReadOnly != spec.ReadOnly {
			t.Fatalf("%s.%s read-only = %t, want %t", toolName, spec.Name, action.ReadOnly, spec.ReadOnly)
		}
		if strings.TrimSpace(spec.IndividualTool.Name) == "" {
			t.Fatalf("%s.%s missing individual tool metadata", toolName, spec.Name)
		}
	}
}

// assertGuidanceKeys checks guidance keys invariants for tests.
func assertGuidanceKeys(t *testing.T, toolName, actionName string, guidance map[string]toolutil.ParameterGuidance, want []string) {
	t.Helper()
	got := make([]string, 0, len(guidance))
	for key := range guidance {
		got = append(got, key)
	}
	sort.Strings(got)
	want = append([]string(nil), want...)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("%s.%s guidance keys = %v, want %v", toolName, actionName, got, want)
	}
}

// assertProjectedToolParity checks projected tool parity invariants for tests.
func assertProjectedToolParity(t *testing.T, toolName, actionName string, actual, projected *mcp.Tool) {
	t.Helper()
	if projected.Name != actual.Name {
		t.Fatalf("%s.%s projected name = %q, want %q", toolName, actionName, projected.Name, actual.Name)
	}
	if projected.Title != actual.Title {
		t.Fatalf("%s.%s projected title = %q, want %q", toolName, actionName, projected.Title, actual.Title)
	}
	if projected.Description != actual.Description {
		t.Fatalf("%s.%s projected description drift", toolName, actionName)
	}
	if projected.InputSchema == nil {
		t.Fatalf("%s.%s projected input schema is nil", toolName, actionName)
	}
	if projected.OutputSchema == nil {
		t.Fatalf("%s.%s projected output schema is nil", toolName, actionName)
	}
	assertProjectedToolAnnotations(t, toolName, actionName, projected.Annotations)
	assertToolIconsParity(t, toolName, actionName, actual.Icons, projected.Icons)
}

// assertProjectedToolAnnotations checks projected tool annotations invariants for tests.
func assertProjectedToolAnnotations(t *testing.T, toolName, actionName string, projected *mcp.ToolAnnotations) {
	t.Helper()
	if projected == nil {
		t.Fatalf("%s.%s projected annotations are nil", toolName, actionName)
	}
	if projected.DestructiveHint == nil {
		t.Fatalf("%s.%s projected destructive annotation is nil", toolName, actionName)
	}
	if projected.OpenWorldHint == nil {
		t.Fatalf("%s.%s projected open-world annotation is nil", toolName, actionName)
	}
	if projected.ReadOnlyHint && *projected.DestructiveHint {
		t.Fatalf("%s.%s projected annotations are both read-only and destructive", toolName, actionName)
	}
}

// assertToolIconsParity checks tool icons parity invariants for tests.
func assertToolIconsParity(t *testing.T, toolName, actionName string, actual, projected []mcp.Icon) {
	t.Helper()
	if len(projected) != len(actual) {
		t.Fatalf("%s.%s projected icon count = %d, want %d", toolName, actionName, len(projected), len(actual))
	}
	for i := range actual {
		if projected[i].Source != actual[i].Source || projected[i].MIMEType != actual[i].MIMEType || strings.Join(projected[i].Sizes, ",") != strings.Join(actual[i].Sizes, ",") || projected[i].Theme != actual[i].Theme {
			t.Fatalf("%s.%s projected icon[%d] = %+v, want %+v", toolName, actionName, i, projected[i], actual[i])
		}
	}
}

// missingRouteNames returns canonical action names absent from the projected
// route map.
func missingRouteNames(want, got toolutil.ActionMap) []string {
	missing := make([]string, 0)
	for actionName := range want {
		if _, ok := got[actionName]; !ok {
			missing = append(missing, actionName)
		}
	}
	sort.Strings(missing)
	return missing
}

// premiumGatingExempt lists individual tools whose model-facing text mentions
// "Premium/Ultimate" but which are genuine CE (Free-tier) features. For these
// the premium wording describes an OPTIONAL parameter, not the action itself,
// so the action must NOT be Edition-gated (gating would hide a CE feature from
// CE clients). Each entry carries a one-line rationale.
var premiumGatingExempt = map[string]string{
	// Sharing a group with a group is CE; only the optional member_role_id
	// custom role (Ultimate) and the Minimal access level (a Premium or
	// Ultimate top-level group) need a license. The tool itself works on Free.
	"gitlab_group_share": "CE feature; only the optional member_role_id custom role and the Minimal access level need a license.",
	// Approving a group access request is CE; only the Minimal access level,
	// which the description says a Premium or Ultimate top-level group grants,
	// needs a license, and the handler refuses it on the Free tier (issue 1280).
	"gitlab_access_request_approve_group": "CE feature; only the Minimal access level needs a license.",
	// Linking two issues is CE; only the two blocking types need a license,
	// and the catalog withholds them below Premium.
	"gitlab_issue_link_create": "CE feature; only the blocks and is_blocked_by link types need a license.",
	// Group integration management is Free per doc/api/group_integrations.md
	// (page tier = Free, Premium, Ultimate); only specific integrations need a
	// paid tier. The wording references that sub-feature nuance, not the API tier.
	"gitlab_list_group_integrations":          "Group integration management API is Free per group_integrations.md; only some integrations need a paid tier.",
	"gitlab_set_group_integration":            "Group integration management API is Free per group_integrations.md; only some integrations need a paid tier.",
	"gitlab_get_group_datadog_integration":    "Group integration management API is Free per group_integrations.md; the Premium/Ultimate wording is over-stated.",
	"gitlab_set_group_datadog_integration":    "Group integration management API is Free per group_integrations.md; the Premium/Ultimate wording is over-stated.",
	"gitlab_delete_group_datadog_integration": "Group integration management API is Free per group_integrations.md; the Premium/Ultimate wording is over-stated.",
}

// TestPremiumDescribedActionsAreEditionGated guards the premium-tool gating
// contract: any action whose model-facing text advertises a GitLab
// Premium/Ultimate requirement MUST also set ActionSpec.Edition, because the
// individual catalog hides an action from non-enterprise (CE) clients only when
// Edition != "" (see individualCatalogActionEligible). A premium action with an
// empty Edition leaks into the CE surface, where it would only 403 at runtime.
//
// Actions in premiumGatingExempt are skipped: they are CE features whose
// Premium/Ultimate text describes only an optional parameter. An entry whose
// action no longer carries that text, or no longer exists ungated, excuses
// nothing and fails the test too, since it would only hide the wording if it
// came back: gitlab_add_project_mirror kept one after its usage stopped
// claiming Premium/Ultimate.
func TestPremiumDescribedActionsAreEditionGated(t *testing.T) {
	var leaks []string
	excused := make(map[string]bool, len(premiumGatingExempt))
	for _, group := range CollectActionSpecs(nil) {
		for _, spec := range group.Actions {
			if spec.Edition != "" {
				continue
			}
			text := strings.ToLower(spec.Usage + " " + spec.IndividualTool.Description)
			if strings.Contains(text, "premium/ultimate") ||
				strings.Contains(text, "premium or ultimate") ||
				strings.Contains(text, "ultimate only") {
				name := spec.IndividualTool.Name
				if name == "" {
					name = group.ToolName + "/" + spec.Name
				}
				if _, ok := premiumGatingExempt[name]; ok {
					excused[name] = true
					continue
				}
				leaks = append(leaks, name)
			}
		}
	}
	var stale []string
	for name := range premiumGatingExempt {
		if !excused[name] {
			stale = append(stale, name)
		}
	}
	if len(stale) > 0 {
		sort.Strings(stale)
		t.Errorf("premiumGatingExempt names %d action(s) that no longer claim Premium/Ultimate while ungated, so the entry excuses nothing; delete it:\n  %s",
			len(stale), strings.Join(stale, "\n  "))
	}
	if len(leaks) > 0 {
		sort.Strings(leaks)
		t.Fatalf("%d premium-described action(s) have empty Edition and leak into the CE surface; gate them via the package's premium spec helper (e.g. groupPremiumSpec/projectPremiumSpec) or set opts.Edition:\n  %s",
			len(leaks), strings.Join(leaks, "\n  "))
	}
}

// clearingCategory names why an update field's empty value is not sent to
// GitLab, for a field [TestUpdateActions_AnEmptyValueReachesGitLabOrIsDeclared]
// would otherwise report.
type clearingCategory string

// The reasons an empty value may stay unsent. There is deliberately no
// category for "GitLab clears it and we drop it": that is the finding.
const (
	// clearingRequired is a field GitLab requires a value for, so an empty
	// one would be refused and the handler reads it as unset.
	clearingRequired clearingCategory = "required"
	// clearingNotStored is a field that names an operation, a credential, a
	// file or a moment rather than a stored value an update can empty.
	clearingNotStored clearingCategory = "not-stored"
	// clearingUnseen is a field whose empty value the write carries under a
	// name the probe does not look for; its package's own tests hold its clear.
	clearingUnseen clearingCategory = "unseen"
)

// There is deliberately no category for a field nobody has checked either.
// Issue 1306 parked 85 fields as unverified while GitLab's answer to each was
// established, by reading its model and routes or by probing 19.5.0-ee, and
// removed the category once every one had an answer: a new update field is
// sent empty or declared with the evidence, and never parked.

// clearingDeclaration answers one field the clearing gate would report.
type clearingDeclaration struct {
	category clearingCategory
	reason   string
}

// clearRequired declares a field GitLab requires a value for.
func clearRequired(reason string) clearingDeclaration {
	return clearingDeclaration{category: clearingRequired, reason: reason}
}

// clearNotStored declares a field that names something other than a stored
// value.
func clearNotStored(reason string) clearingDeclaration {
	return clearingDeclaration{category: clearingNotStored, reason: reason}
}

// clearUnseen declares a field that is cleared under a name of GitLab's own.
func clearUnseen(reason string) clearingDeclaration {
	return clearingDeclaration{category: clearingUnseen, reason: reason}
}

// The reasons several declarations share.
const (
	reasonAccessRuleEntries = "each entry adds, changes or removes one access rule, so an empty list changes nothing and is not a clear"
	reasonAdminMoment       = "a moment only an administrator may set, not a value an update empties"
	reasonAvatarUpload      = "part of an image upload, not a stored value"
	reasonVariableFilter    = "chooses which variable of the key is updated, not a value stored on it"
	reasonIntegrationConfig = "is sent as the request body itself, so each of its fields is emptied under its own name and an empty one changes none"
	reasonCommitMetadata    = "describes the commit the update makes, not a value stored on the object"
	reasonCustomFieldValues = "each entry sets or empties one custom field, and GitLab changes only the fields listed (ee/app/services/work_items/callbacks/custom_fields.rb), so an empty list changes nothing; TestSendWorkItemInput_EachInput_ReachesItsWidget in toolutil holds the entry that empties one"
	reasonEmptyEstimate     = "GitLab refuses an empty estimate as badly formatted (app/services/issuable/callbacks/time_tracking.rb) and removes the estimate on 0, which is what an empty one is sent as; TestSendWorkItemInput_EachInput_ReachesItsWidget in toolutil holds it"
	reasonHookSigningToken  = "WebHooks::Hook holds a signing token to its format and allows only nil besides (app/models/concerns/web_hooks/hook.rb), so GitLab refuses an empty one"
	reasonHookURLVariables  = "each entry sets one URL variable, which lib/api/helpers/web_hooks_helpers.rb merges into the hook's own and skips when the list is empty, so an empty list changes nothing and is not a clear; hook_delete_url_variable removes one"
	reasonLabelSelector     = "names the label the update changes, not a value stored on it; new_name is what renames it"
	reasonSecurityOperation = "the attributes to put on the project or to take from it, an operation rather than a stored list, so an empty one changes nothing"
	reasonSecurityTargets   = "the groups or the projects the update reaches, not a value stored on them"
	reasonStreamHeaders     = "each entry adds, changes or removes one header, so an empty list changes nothing, and the handler says so; remove_headers is what removes one"
	reasonStreamLogID       = "the update reads the destination before it writes, which the probe's stand-in does not have; an empty one goes back to GitLab's default log, which TestStreamUpdate_SendsOnlyWhatChanges in auditevents holds"
	reasonStreamName        = "the update reads the destination before it writes, which the probe's stand-in does not have; GitLab stores an empty name, which TestStreamUpdate_SendsOnlyWhatChanges in auditevents holds"
	reasonStreamSecret      = "GitLab refuses an empty secret of an aws or a gcp destination, and one of an http destination outside 16 to 24 characters (AuditEvents::ExternallyStreamable, AuditEvents::HttpDestinationValidator)"
	reasonStreamSetting     = "the config schema of the destination's category requires it with at least one character (ee/app/validators/json_schemas/audit_events_*_external_streaming_destination_config.json)"
	reasonLabelOperation    = "labels to add or remove, an operation rather than a stored list"
	reasonReactionChange    = "a reaction to add, remove or toggle, an operation rather than a stored value; GitLab requires its action and its name (app/graphql/types/work_items/widgets/award_emoji_update_input_type.rb)"
	reasonTimeSpent         = "an entry added to the time already logged, not a stored value; GitLab requires the time of one (app/graphql/types/work_items/widgets/time_tracking/timelog_input_type.rb)"
	reasonTodoChange        = "a to-do to add or to mark as done, an operation rather than a stored value; GitLab requires its action (app/services/work_items/callbacks/current_user_todos.rb)"
	reasonMilestoneTitle    = "a title lib/api/helpers/milestones_helpers.rb resolves to a milestone and skips when blank, so an empty one names nothing; milestone_id 0 is what unassigns the milestone"
	reasonWorkItemColor     = "WorkItems::Color validates the presence of its color (ee/app/models/work_items/color.rb), and an epic or a work item goes back to the default one by naming it"
	reasonWebhookURL        = "a webhook delivers to its URL, which GitLab requires"
	reasonBadgeURL          = "GitLab validates a badge's link and image URLs as addresses and an empty one is not (app/models/badge.rb)"
	reasonServiceAccount    = "a service account has a name and a username"
	reasonBroadcastWindow   = "System::BroadcastMessage validates the presence of its start and its end (app/models/system/broadcast_message.rb)"
	reasonHookHeaders       = "lib/api/helpers/web_hooks_helpers.rb merges the headers given into the stored ones and ignores an empty list, so an empty list changes nothing; a header is removed by the custom header delete route"
	reasonSnippetContent    = "Snippet validates the presence of its content (app/models/snippet.rb)"
	// reasonServiceAccountEmail is GitLab's answer to an empty address on
	// the three service account updates: 200 with the address kept, empty
	// and null alike, where a 400 would say so (measured on 19.5.0-ee).
	reasonServiceAccountEmail = "a user account always has an email; GitLab answers an empty or null one with 200 and keeps the address (measured on 19.5.0-ee)"
	reasonSnippetFileName     = "a snippet file has a name; GitLab replaces an empty one with snippetfile1.txt and ignores null (measured on 19.5.0-ee)"
	// reasonReleasedAt is GitLab's answer to an empty date on a release
	// update, a 500 where a 400 belongs (measured on 19.5.0-ee).
	reasonReleasedAt = "a release has a release date: releases.released_at is NOT NULL, and GitLab answers an empty or null one with 500 PG::NotNullViolation (measured on 19.5.0-ee)"
)

// clearingCompanions names, by "action.field", the fields GitLab clears only
// beside another and the parameters the probe sends with each. The handler
// refuses such a field alone before any request, since GitLab would answer it
// with a 400, so a probe of it alone sees no write; with its companion it sees
// the write carry the empty value. An entry no judged field reads fails the
// gate like a stale declaration.
var clearingCompanions = map[string]map[string]any{
	// GitLab validates the key against the certificate, so either emptied
	// alone is answered "key doesn't match the certificate"; both emptied
	// are removed (measured on 19.5.0-ee).
	"project.pages_domain_update.certificate": {"key": ""},
	"project.pages_domain_update.key":         {"certificate": ""},
	// PUT /projects/:id leaves mirror_branch_regex out of its at-least-one-of
	// list, so a body carrying it alone, empty or not, is refused, and beside
	// any other setting it is stored (measured on 19.5.0-ee). Removing the regex can widen the branches an
	// overwriting pull mirror reaches, so both calls that send it read the
	// mirror and ask before they write unless the overwrite goes off with it,
	// which the probe sends beside it.
	"project.update.mirror_branch_regex":                {"description": "probe", "mirror_overwrites_diverged_branches": false},
	"project.pull_mirror_configure.mirror_branch_regex": {"mirror_overwrites_diverged_branches": false},
	// PUT /projects/:id/merge_requests/:merge_request_iid leaves both out of
	// its at-least-one-of list, so either is refused without another field.
	"merge_request.update.approval_rules_attributes": {"title": "probe"},
	"merge_request.update.approvals_before_merge":    {"title": "probe"},
	// GitLab requires both dates on every update of an add-on purchase, and
	// the handler refuses a value that is not a date before any request, so
	// the probe's fill of "1" never reaches the write: the dates go beside the
	// field probed. The card validation's timestamp is the same, and so is
	// its mask number, which the handler holds to exactly four digits.
	"admin.namespace_add_on_purchase_update.purchase_xid":           companionAddOnDates,
	"admin.namespace_add_on_purchase_update.quantity":               companionAddOnDates,
	"admin.credit_card_validation_update.stripe_card_fingerprint":   companionCardValidatedAt,
	"admin.credit_card_validation_update.stripe_payment_method_xid": companionCardValidatedAt,
	"admin.credit_card_validation_update.stripe_setup_intent_xid":   companionCardValidatedAt,
	"admin.credit_card_validation_update.zuora_payment_method_xid":  companionCardValidatedAt,
}

// The companions of the billing updates' optional fields: the dates the
// handler reads before it sends anything.
var (
	companionAddOnDates      = map[string]any{"started_on": "2026-12-01", "expires_on": "2027-12-01"}
	companionCardValidatedAt = map[string]any{"credit_card_validated_at": "2026-12-04T10:00:00Z", "credit_card_mask_number": "4242"}
)

// clearingDeclarations answers, by "action.field", every optional update field
// whose empty value does not reach GitLab. A field that starts reaching GitLab
// makes its entry stale, and a stale entry fails the gate like a missing one.
var clearingDeclarations = map[string]clearingDeclaration{
	"access.deploy_key_update.title":                           clearRequired("a deploy key has a title"),
	"achievement.update.avatar_content_base64":                 clearNotStored(reasonAvatarUpload),
	"achievement.update.avatar_content_type":                   clearNotStored(reasonAvatarUpload),
	"achievement.update.avatar_file_path":                      clearNotStored(reasonAvatarUpload),
	"achievement.update.avatar_filename":                       clearNotStored(reasonAvatarUpload),
	"achievement.update.name":                                  clearRequired("an achievement has a name"),
	"admin.active_context_collection_update.connection_id":     clearNotStored(reasonActiveContextConnection),
	"admin.active_context_connection_deactivate.connection_id": clearNotStored(reasonActiveContextConnection),
	"admin.active_context_namespace_update.connection_id":      clearNotStored(reasonActiveContextConnection),
	"admin.appearance_update.favicon":                          clearNotStored(reasonAvatarUpload),
	"admin.appearance_update.header_logo":                      clearNotStored(reasonAvatarUpload),
	"admin.appearance_update.logo":                             clearNotStored(reasonAvatarUpload),
	"admin.appearance_update.pwa_icon":                         clearNotStored(reasonAvatarUpload),
	"admin.broadcast_message_update.ends_at":                   clearRequired(reasonBroadcastWindow),
	"admin.broadcast_message_update.message":                   clearRequired("a broadcast message has a message"),
	"admin.broadcast_message_update.starts_at":                 clearRequired(reasonBroadcastWindow),
	"admin.data_management_checksum_all.identifiers":           clearNotStored("a filter of the records whose checksums are recalculated, which no record stores; leaving it out recalculates every record"),
	"admin.sidekiq_concurrency_limit_set.ttl":                  clearNotStored("the lifetime of the override the call sets, which GitLab takes as 1800 seconds when left out; a zero lifetime is no override, and sidekiq_concurrency_limit_delete is what removes one"),
	"admin.system_hook_edit.signing_token":                     clearRequired(reasonHookSigningToken),
	"admin.system_hook_edit.url":                               clearRequired(reasonWebhookURL),
	"admin.terraform_state_protection_rule_update.state_name":  clearRequired("a Terraform state protection rule names the state it protects"),
	"admin.topic_update.avatar":                                clearNotStored(reasonAvatarUpload),
	"admin.topic_update.name":                                  clearRequired("a topic has a name"),
	"admin.topic_update.title":                                 clearRequired("a topic has a title"),
	"admin.zoekt_namespace_update.number_of_replicas_override": clearRequired("GitLab holds the override to values: 1.. (ee/lib/api/admin/search/zoekt.rb), so 0 is refused; leaving the field out sends null, which is how GitLab removes the override"),
	"audit_event.stream_update_group.access_key_id":            clearRequired(reasonStreamSetting),
	"audit_event.stream_update_group.aws_region":               clearRequired(reasonStreamSetting),
	"audit_event.stream_update_group.bucket_name":              clearRequired(reasonStreamSetting),
	"audit_event.stream_update_group.client_email":             clearRequired(reasonStreamSetting),
	"audit_event.stream_update_group.google_project_id":        clearRequired(reasonStreamSetting),
	"audit_event.stream_update_group.headers":                  clearNotStored(reasonStreamHeaders),
	"audit_event.stream_update_group.log_id":                   clearUnseen(reasonStreamLogID),
	"audit_event.stream_update_group.name":                     clearUnseen(reasonStreamName),
	"audit_event.stream_update_group.remove_headers":           clearNotStored(reasonStreamHeaders),
	"audit_event.stream_update_group.secret_token":             clearRequired(reasonStreamSecret),
	"audit_event.stream_update_group.url":                      clearRequired(reasonStreamSetting),
	"audit_event.stream_update_instance.access_key_id":         clearRequired(reasonStreamSetting),
	"audit_event.stream_update_instance.aws_region":            clearRequired(reasonStreamSetting),
	"audit_event.stream_update_instance.bucket_name":           clearRequired(reasonStreamSetting),
	"audit_event.stream_update_instance.client_email":          clearRequired(reasonStreamSetting),
	"audit_event.stream_update_instance.google_project_id":     clearRequired(reasonStreamSetting),
	"audit_event.stream_update_instance.headers":               clearNotStored(reasonStreamHeaders),
	"audit_event.stream_update_instance.log_id":                clearUnseen(reasonStreamLogID),
	"audit_event.stream_update_instance.name":                  clearUnseen(reasonStreamName),
	"audit_event.stream_update_instance.remove_headers":        clearNotStored(reasonStreamHeaders),
	"audit_event.stream_update_instance.secret_token":          clearRequired(reasonStreamSecret),
	"audit_event.stream_update_instance.url":                   clearRequired(reasonStreamSetting),
	"branch.update_protected.allowed_to_merge":                 clearNotStored(reasonAccessRuleEntries),
	"branch.update_protected.allowed_to_push":                  clearNotStored(reasonAccessRuleEntries),
	"branch.update_protected.allowed_to_unprotect":             clearNotStored(reasonAccessRuleEntries),
	"ci_variable.group_update.environment_scope":               clearRequired("a variable has an environment scope, * for every environment"),
	"ci_variable.group_update.filter":                          clearNotStored(reasonVariableFilter),
	"ci_variable.group_update.new_environment_scope":           clearRequired("a variable has an environment scope, * for every environment"),
	"ci_variable.update.environment_scope":                     clearRequired("a variable has an environment scope, * for every environment"),
	"ci_variable.update.filter":                                clearNotStored(reasonVariableFilter),
	"ci_variable.update.new_environment_scope":                 clearRequired("a variable has an environment scope, * for every environment"),
	"compliance.framework_update.add_project_ids":              clearNotStored("the projects to give the framework to, not the ones that carry it, so an empty list changes nothing"),
	"compliance.framework_update.remove_project_ids":           clearNotStored("the projects to take the framework from, not the ones that carry it, so an empty list changes nothing"),
	"duo.agent_session_complete.jsonl_sha256":                  clearRequired("GitLab refuses a blank transcript hash (allow_blank: false and a 64-hex regexp, ee/lib/api/ai/external_agents/sessions.rb), so the hash an ended session records is never cleared"),
	"environment.freeze_update.cron_timezone":                  clearRequired("Ci::FreezePeriod validates the presence of its cron time zone (app/models/ci/freeze_period.rb)"),
	"environment.freeze_update.freeze_end":                     clearRequired("a freeze period has a cron end"),
	"environment.freeze_update.freeze_start":                   clearRequired("a freeze period has a cron start"),
	"environment.protected_update.approval_rules":              clearNotStored(reasonAccessRuleEntries),
	"environment.protected_update.deploy_access_levels":        clearNotStored(reasonAccessRuleEntries),
	"environment.protected_update.name":                        clearRequired("a protected environment names an environment"),
	"external_status_check.update_project.external_url":        clearRequired("a status check calls its external URL"),
	"external_status_check.update_project.name":                clearRequired("a status check has a name"),
	"feature_flags.feature_flag_update.new_name":               clearRequired("a feature flag has a name"),
	"feature_flags.feature_flag_update.strategies":             clearNotStored("each entry changes or removes one strategy by its ID, so an empty list changes nothing"),
	"feature_flags.ff_user_list_update.name":                   clearRequired("a user list has a name"),
	"group.application_update.name":                            clearRequired("an OAuth application has a name"),
	"group.application_update.scopes":                          clearRequired("an OAuth application has at least one scope"),
	"group.badge_edit.image_url":                               clearRequired(reasonBadgeURL),
	"group.badge_edit.link_url":                                clearRequired(reasonBadgeURL),
	"group.epic_issue_update.adjacent_id":                      clearNotStored("the issue the moved one is placed beside, not a stored value"),
	"group.epic_update.add_label_ids":                          clearNotStored(reasonLabelOperation),
	"group.epic_update.award_emoji":                            clearNotStored(reasonReactionChange),
	"group.epic_update.color":                                  clearRequired(reasonWorkItemColor),
	"group.epic_update.current_user_todos":                     clearNotStored(reasonTodoChange),
	"group.epic_update.custom_fields":                          clearNotStored(reasonCustomFieldValues),
	"group.epic_update.remove_label_ids":                       clearNotStored(reasonLabelOperation),
	"group.epic_update.status_name":                            clearRequired("an epic always has a status, so there is none to clear it to"),
	"group.epic_update.time_estimate":                          clearUnseen(reasonEmptyEstimate),
	"group.epic_update.timelog":                                clearNotStored(reasonTimeSpent),
	"group.epic_update.title":                                  clearRequired("an epic has a title"),
	"group.group_board_update.name":                            clearRequired("a board has a name"),
	"group.group_label_update.color":                           clearRequired("a label has a color"),
	"group.group_label_update.new_name":                        clearRequired("a label has a name"),
	"group.group_label_update_by_body.color":                   clearRequired("a label has a color"),
	"group.group_label_update_by_body.name":                    clearNotStored(reasonLabelSelector),
	"group.group_label_update_by_body.new_name":                clearRequired("a label has a name"),
	"group.group_milestone_update.title":                       clearRequired("a milestone has a title"),
	"group.hook_edit.custom_headers":                           clearNotStored(reasonHookHeaders),
	"group.hook_edit.signing_token":                            clearRequired(reasonHookSigningToken),
	"group.hook_edit.url":                                      clearRequired(reasonWebhookURL),
	"group.hook_edit.url_variables":                            clearNotStored(reasonHookURLVariables),
	"group.protected_branch_update.allowed_to_merge":           clearNotStored(reasonAccessRuleEntries),
	"group.protected_branch_update.allowed_to_push":            clearNotStored(reasonAccessRuleEntries),
	"group.protected_branch_update.allowed_to_unprotect":       clearNotStored(reasonAccessRuleEntries),
	"group.protected_env_update.approval_rules":                clearNotStored(reasonAccessRuleEntries),
	"group.protected_env_update.deploy_access_levels":          clearNotStored(reasonAccessRuleEntries),
	"group.security_settings_update.projects_to_exclude":       clearNotStored("scopes the one write it is sent with, and GitLab keeps nothing of it: [] and null both mean every project, and an empty list sent alone is answered secret_push_protection_enabled is missing (measured on 19.5.0-ee)"),
	"group.service_account_update.email":                       clearRequired(reasonServiceAccountEmail),
	"group.service_account_update.name":                        clearRequired(reasonServiceAccount),
	"group.service_account_update.username":                    clearRequired(reasonServiceAccount),
	"group.update.name":                                        clearRequired("a group has a name"),
	"group.update.path":                                        clearRequired("a group has a path"),
	"group.wiki_edit.title":                                    clearRequired("a wiki page has a title"),
	"issue.discussion_update_note.body":                        clearRequired("a note has a body"),
	"issue.namespace_work_item_discussion_note_update.body":    clearRequired("a note has a body"),
	"issue.work_item_discussion_note_update.body":              clearRequired("a note has a body"),
	"issue.update.add_labels":                                  clearNotStored(reasonLabelOperation),
	"issue.update.milestone":                                   clearNotStored(reasonMilestoneTitle),
	"issue.update.remove_labels":                               clearNotStored(reasonLabelOperation),
	"issue.update.title":                                       clearRequired("an issue has a title"),
	"issue.update.updated_at":                                  clearNotStored(reasonAdminMoment),
	"issue.work_item_saved_view_update.name":                   clearRequired("a saved view has a name"),
	"issue.work_item_update.add_label_ids":                     clearNotStored(reasonLabelOperation),
	"issue.work_item_update.agent_plan":                        clearNotStored("each part of the plan is emptied under its own name and an object with none changes nothing (ee/app/services/work_items/callbacks/agent_plan.rb), so it is refused; TestUpdate_UnmodeledInputs_ReachTheWire in the workitems package holds the empty content that removes the plan"),
	"issue.work_item_update.award_emoji":                       clearNotStored(reasonReactionChange),
	"issue.work_item_update.color":                             clearRequired(reasonWorkItemColor),
	"issue.work_item_update.crm_contact_ids":                   clearUnseen("the mutation names it contactIds; TestUpdate_AnEmptyList_ReachesGitLabAsAnEmptyArray in the workitems package holds its clear"),
	"issue.work_item_update.current_user_todos":                clearNotStored(reasonTodoChange),
	"issue.work_item_update.custom_fields":                     clearNotStored(reasonCustomFieldValues),
	"issue.work_item_update.progress":                          clearRequired("GitLab requires the current value of a progress (ee/app/graphql/types/work_items/widgets/progress_input_type.rb), so it is set back to 0 rather than emptied"),
	"issue.work_item_update.remove_label_ids":                  clearNotStored(reasonLabelOperation),
	"issue.work_item_update.status_name":                       clearRequired("a work item of a type that has statuses always has one, so there is none to clear it to"),
	"issue.work_item_update.time_estimate":                     clearUnseen(reasonEmptyEstimate),
	"issue.work_item_update.timelog":                           clearNotStored(reasonTimeSpent),
	"issue.work_item_update.title":                             clearRequired("a work item has a title"),
	"merge_request.approval_rule_update.name":                  clearRequired("an approval rule has a name"),
	"merge_request.merge.merge_commit_message":                 clearNotStored("describes the commit the merge makes, not a value stored on the merge request"),
	"merge_request.merge.sha":                                  clearNotStored("the head the merge must find, a guard on the write rather than a stored value"),
	"merge_request.merge.squash_commit_message":                clearNotStored("describes the commit the merge makes, not a value stored on the merge request"),
	"merge_request.update.add_labels":                          clearNotStored(reasonLabelOperation),
	"merge_request.update.milestone":                           clearNotStored(reasonMilestoneTitle),
	"merge_request.update.remove_labels":                       clearNotStored(reasonLabelOperation),
	"merge_request.update.target_branch":                       clearRequired("a merge request targets a branch"),
	"merge_request.update.title":                               clearRequired("a merge request has a title"),
	"mr_review.discussion_note_update.body":                    clearRequired("a note has a body"),
	"mr_review.draft_note_update.note":                         clearRequired("GitLab refuses an update of a draft whose note is blank (lib/api/draft_notes.rb)"),
	"mr_review.draft_note_update.position":                     clearRequired("a position names the commits and the file it is on, and GitLab keeps the draft's own when it is sent none (lib/api/draft_notes.rb), so a comment on a line is never turned into a general one"),
	"mr_review.suggestion_apply.commit_message":                clearNotStored("describes the commit the apply makes, not a value stored on the suggestion: an empty one leaves GitLab its default message"),
	"mr_review.suggestion_batch_apply.commit_message":          clearNotStored("describes the commit the apply makes, not a value stored on the suggestions: an empty one leaves GitLab its default message"),
	"package.protection_rule_update.package_name_pattern":      clearRequired("a package protection rule matches a package name pattern (app/models/packages/protection/rule.rb validates its presence)"),
	"package.registry_rule_update.repository_path_pattern":     clearRequired("a protection rule matches a repository path pattern"),
	"package.registry_tag_rule_update.tag_name_pattern":        clearRequired("a tag protection rule matches a tag name pattern"),
	"pipeline.schedule_update.cron":                            clearRequired("a schedule has a cron expression"),
	"pipeline.schedule_update.cron_timezone":                   clearRequired("Ci::PipelineSchedule validates the presence of its cron time zone (app/models/ci/pipeline_schedule.rb)"),
	"pipeline.schedule_update.description":                     clearRequired("GitLab validates the presence of a schedule's description (app/models/ci/pipeline_schedule.rb)"),
	"pipeline.schedule_update.inputs":                          clearNotStored("each entry adds or changes one input, and one is removed by naming it with destroy: true, so an empty list changes nothing: [] and null both leave the inputs as they are (measured on 19.5.0-ee)"),
	"pipeline.schedule_update.ref":                             clearRequired("a schedule runs on a ref"),
	"project.approval_rule_update.name":                        clearRequired("an approval rule has a name"),
	"project.approval_setting_rule_update.name":                clearRequired("an approval rule has a name"),
	"project.badge_edit.image_url":                             clearRequired(reasonBadgeURL),
	"project.badge_edit.link_url":                              clearRequired(reasonBadgeURL),
	"project.board_update.name":                                clearRequired("a board has a name"),
	"project.hook_edit.custom_headers":                         clearNotStored(reasonHookHeaders),
	"project.hook_edit.signing_token":                          clearRequired(reasonHookSigningToken),
	"project.hook_edit.url":                                    clearRequired(reasonWebhookURL),
	"project.hook_edit.url_variables":                          clearNotStored(reasonHookURLVariables),
	"project.integration_set.config":                           clearNotStored(reasonIntegrationConfig),
	"project.integration_set_group.config":                     clearNotStored(reasonIntegrationConfig),
	"project.label_update.color":                               clearRequired("a label has a color"),
	"project.label_update.label_id":                            clearNotStored(reasonLabelSelector),
	"project.label_update.name":                                clearNotStored(reasonLabelSelector),
	"project.label_update.new_name":                            clearRequired("a label has a name"),
	"project.milestone_update.title":                           clearRequired("a milestone has a title"),
	"project.pull_mirror_configure.url":                        clearRequired("a pull mirror pulls from its URL: EE::Project validates the presence of import_url while the mirror is on (ee/app/models/ee/project.rb)"),
	"project.service_account_update.email":                     clearRequired(reasonServiceAccountEmail),
	"project.service_account_update.name":                      clearRequired(reasonServiceAccount),
	"project.service_account_update.username":                  clearRequired(reasonServiceAccount),
	"project.update.ci_id_token_sub_claim_components":          clearRequired("GitLab refuses an empty list with 400 ci_cd_settings.id_token_sub_claim_components is too short (minimum is 1 character) and the first element of the sub claim must be one of: project_path, project_id, job_project_path, job_project_id, source_project_path, source_project_id (measured on 19.5.0-ee)"),
	"project.update.container_expiration_policy_attributes":    clearNotStored("groups the settings of the cleanup policy, each changed under its own name, so an empty one changes none"),
	"project.update.default_branch":                            clearRequired("a project's default branch names a branch"),
	"project.update.import_url":                                clearNotStored("starts an import from the address, not a value an update empties"),
	"project.update.name":                                      clearRequired("a project has a name"),
	"project.update.path":                                      clearRequired("a project has a path"),
	"project.update.repository_storage":                        clearNotStored("moves the repository to another storage, not a value an update empties"),
	"release.link_update.name":                                 clearRequired("Releases::Link validates the presence of its name (app/models/releases/link.rb)"),
	"release.link_update.url":                                  clearRequired("Releases::Link validates the presence of its URL (app/models/releases/link.rb)"),
	"release.update.released_at":                               clearRequired(reasonReleasedAt),
	"repository.file_update.author_email":                      clearNotStored(reasonCommitMetadata),
	"repository.file_update.author_name":                       clearNotStored(reasonCommitMetadata),
	"repository.file_update.last_commit_id":                    clearNotStored(reasonCommitMetadata),
	"repository.file_update.start_branch":                      clearNotStored(reasonCommitMetadata),
	"repository.update_submodule.commit_message":               clearNotStored(reasonCommitMetadata),
	"security_attribute.bulk_update.group_ids":                 clearNotStored(reasonSecurityTargets),
	"security_attribute.bulk_update.project_ids":               clearNotStored(reasonSecurityTargets),
	"security_attribute.project_update.add_attribute_ids":      clearNotStored(reasonSecurityOperation),
	"security_attribute.project_update.remove_attribute_ids":   clearNotStored(reasonSecurityOperation),
	"security_attribute.update.color":                          clearRequired("Security::Attribute validates the presence of its color (ee/app/models/security/attribute.rb)"),
	"security_attribute.update.name":                           clearRequired("Security::Attribute validates the presence of its name (ee/app/models/security/attribute.rb)"),
	"security_category.update.name":                            clearRequired("Security::Category validates the presence of its name (ee/app/models/security/category.rb)"),
	"snippet.project_update.content":                           clearRequired(reasonSnippetContent),
	"snippet.project_update.file_name":                         clearRequired(reasonSnippetFileName),
	"snippet.project_update.files":                             clearNotStored("each entry is a file action (create, update, delete or move), so an empty list changes nothing"),
	"snippet.project_update.title":                             clearRequired("a snippet has a title"),
	"snippet.update.content":                                   clearRequired(reasonSnippetContent),
	"snippet.update.file_name":                                 clearRequired(reasonSnippetFileName),
	"snippet.update.files":                                     clearNotStored("each entry is a file action (create, update, delete or move), so an empty list changes nothing"),
	"snippet.update.title":                                     clearRequired("a snippet has a title"),
	"user.modify.avatar":                                       clearNotStored(reasonAvatarUpload),
	"user.modify.email":                                        clearRequired("a user has a primary email"),
	"user.modify.extern_uid":                                   clearNotStored("links an external identity, an operation rather than a stored value"),
	"user.modify.group_id_for_saml":                            clearNotStored("names the group whose SAML provider the identity in provider and extern_uid belongs to, an operation rather than a stored value, and is refused without both"),
	"user.modify.name":                                         clearRequired("a user has a name"),
	"user.modify.password":                                     clearNotStored("a secret GitLab only ever replaces"),
	"user.modify.provider":                                     clearNotStored("links an external identity, an operation rather than a stored value"),
	"user.modify.username":                                     clearRequired("a user has a username"),
	"user.update_service_account.email":                        clearRequired(reasonServiceAccountEmail),
	"user.update_service_account.name":                         clearRequired(reasonServiceAccount),
	"user.update_service_account.username":                     clearRequired(reasonServiceAccount),
	"user.vscode_settings_update.settings_context_hash":        clearNotStored("an optional path segment that scopes the extensions resource to a context, not a stored value: an empty one sends the route without a context"),
	"vulnerability.ai_detection_update.origin":                 clearNotStored("names which flag the result is recorded on, one per origin, rather than a value stored on it: an empty one leaves GitLab its ai_sast_fp_detection origin, and GitLab refuses an empty origin (regexp \\A.{1,255}\\z)"),
	"wiki.update.title":                                        clearRequired("a wiki page has a title"),

	"virtual_registry.cleanup_policy_update.keep_n_days_after_download": clearRequired("GitLab takes 1 to 365 days and refuses a blank one (ee/lib/api/virtual_registries/cleanup/policies.rb); enabled is what stops the policy"),
}

// reasonActiveContextConnection is why an ActiveContext write's connection_id
// is never sent empty: it selects the connection the write applies to, which
// GitLab defaults to the active one when the parameter is absent, and is not
// a value stored on the record.
const reasonActiveContextConnection = "selects the connection the write applies to, the active one when absent, not a value stored on the record"

// updateActionName selects the actions the clearing gate judges by name: the
// writes that change an object that already exists. A write named otherwise
// is judged too when its request is a PUT or a PATCH, which is GitLab
// changing a stored object ([clearingProbe.changesAnObject]). That request
// carries the required fields alone, so a write that refuses a call changing
// nothing has to be known by its name: project.pull_mirror_configure is one.
var updateActionName = regexp.MustCompile(`(^|_)(update|edit|modify|configure)($|_)`)

// graphQLMutation tells a GraphQL write from a read in a request body's query.
var graphQLMutation = regexp.MustCompile(`\bmutation\b`)

// TestUpdateActions_AnEmptyValueReachesGitLabOrIsDeclared is the gate issue
// 1306 asked for. Update handlers across the catalog decided whether a field
// was sent by testing it for emptiness, so the one value that empties a field
// in GitLab was the one value that could never be sent: the caller was told
// the update succeeded, or that it sent nothing, and the field kept its value.
//
// The gate calls every update action of the Ultimate catalog once per optional
// text, list, object or integer field, with that field set to "", [], {} or 0
// and the required fields filled, against a stand-in GitLab that records what
// it is sent. 0 is the integer's probe because it is the value that clears an
// ID reference, and the one value a guard reading "set" as "positive" drops. A
// field whose type is toolutil.Nullable is probed with null instead, since
// its zero is a value of its own and null is how the caller removes it. A
// field of a root anyOf or oneOf is probed like any other, without the filled
// copy of itself the other probes carry and, where that sends no clear,
// beside the first alternative that lacks it: what an update asks for at least
// one of is what it changes, and one more name for the object it changes is
// declared as that. A field passes when some write carries it with that empty
// value or null, as a member at the top of a REST body, anywhere in a GraphQL
// request's variables (in camel case there), or as a query parameter
// ([probedRequest.carriesEmpty]). Any other field must be answered in
// [clearingDeclarations], a field GitLab clears only beside another is probed
// with that companion emptied too ([clearingCompanions]), and an entry the
// probe no longer needs fails in either table.
//
// A field is cleared by sending its empty value or null, never by a clear_*
// flag beside it. The one exception issue 1306 admits is clear_health_status,
// which issue 1508 added to the work item and epic updates: health_status is
// served as an enum, and Gemini's function parameters accept an enum of
// non-empty strings only, so neither "" nor null can stand there for removing
// it. The flag is refused beside health_status, and an empty health_status is
// refused with a pointer to it. The probe fills no field with an enum and no
// boolean, so neither half reaches this test. Both refusals are held by
// TestApplyWorkItemWidgets_HealthStatusRemoval_TakesTheFlagAlone in toolutil
// and, through each update's catalog
// route, by TestCatalogSurface_UpdateHealthStatusMisuse_IsRefusedBeforeAnyRequest
// in the epics and workitems packages; the removal by the flag is held by
// each package's wire tests.
//
// The stand-in answers with one generic object or list per request, so the
// probe sees the first write each handler makes and nothing about GitLab's
// answer. It is built by hand rather than with testutil.NewTestClient on
// purpose: the requests carry the probe's fill values, which are not what this
// server sends GitLab, and recording them would put every update route in the
// request inventory under this package.
func TestUpdateActions_AnEmptyValueReachesGitLabOrIsDeclared(t *testing.T) {
	probe := newClearingProbe(t)
	catalog, err := BuildActionCatalog(probe.client, ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}

	judged := make(map[string]bool)
	var undeclared, stale []string
	for _, action := range catalog.Actions() {
		if action.ReadOnly {
			continue
		}
		base, fields := clearingProbeInput(action.Route.InputSchema, action.Route.InputType)
		if !updateActionName.MatchString(action.Name) && !probe.changesAnObject(t, action.Route.Handler, base) {
			continue
		}
		for _, field := range fields {
			key := string(action.ID) + "." + field.name
			judged[key] = true
			outcome := probe.send(t, action.Route.Handler, base, field, clearingCompanions[key])
			_, declared := clearingDeclarations[key]
			switch {
			case outcome.reached && declared:
				stale = append(stale, key+": the empty value now reaches GitLab")
			case !outcome.reached && !declared:
				undeclared = append(undeclared, key+": "+outcome.String())
			}
		}
	}
	for key := range clearingDeclarations {
		if !judged[key] {
			stale = append(stale, key+": no update action of the catalog has this optional field")
		}
	}
	for key := range clearingCompanions {
		if !judged[key] {
			stale = append(stale, key+": a companion for a field no update action of the catalog has")
		}
	}

	sort.Strings(undeclared)
	sort.Strings(stale)
	if len(undeclared) > 0 {
		t.Errorf("%d update field(s) drop the empty value a caller sets to clear them; send it (nil decides presence, never emptiness) or declare why in clearingDeclarations:\n  %s",
			len(undeclared), strings.Join(undeclared, "\n  "))
	}
	if len(stale) > 0 {
		t.Errorf("%d clearing declaration(s) answer nothing; delete them:\n  %s", len(stale), strings.Join(stale, "\n  "))
	}
}

// TestClearingWrite_CarriesEmpty_HoldsTheValueAndThePlace pins what the gate
// counts as a field reaching GitLab empty: the empty value or null, where a
// field the caller sets lands. A write that re-sends the stored value, or that
// carries another object's member of the same name, is not a clear, and the
// gate counted both as one while it matched a key at any depth with any value.
func TestClearingWrite_CarriesEmpty_HoldsTheValueAndThePlace(t *testing.T) {
	text := clearingField{name: "description", empty: ""}
	list := clearingField{name: "labels", empty: []any{}}
	number := clearingField{name: "assignee_id", empty: 0}
	nullable := clearingField{name: "weight", empty: nil}
	object := clearingField{name: "display_settings", empty: map[string]any{}}
	for _, tc := range []struct {
		name  string
		write probedRequest
		field clearingField
		want  bool
	}{
		{"empty text at the top of the body", probedRequest{body: map[string]any{"description": ""}}, text, true},
		{"null at the top of the body", probedRequest{body: map[string]any{"description": nil}}, text, true},
		{"the stored text sent back", probedRequest{body: map[string]any{"description": "kept"}}, text, false},
		{"another object's member of the same name", probedRequest{body: map[string]any{"owner": map[string]any{"description": ""}}}, text, false},
		{"empty list", probedRequest{body: map[string]any{"labels": []any{}}}, list, true},
		{"empty comma-separated list", probedRequest{body: map[string]any{"labels": ""}}, list, true},
		{"a list that still holds a label", probedRequest{body: map[string]any{"labels": []any{"bug"}}}, list, false},
		{"zero", probedRequest{body: map[string]any{"assignee_id": float64(0)}}, number, true},
		{"the stored number sent back", probedRequest{body: map[string]any{"assignee_id": float64(7)}}, number, false},
		{"zero in the query", probedRequest{query: map[string][]string{"assignee_id": {"0"}}}, number, true},
		{"empty list in the query", probedRequest{query: map[string][]string{"labels[]": {""}}}, list, true},
		{"a value in the query", probedRequest{query: map[string][]string{"description": {"kept"}}}, text, false},
		{"camel case in GraphQL variables", probedRequest{graphQL: true, body: map[string]any{"variables": map[string]any{"input": map[string]any{"assigneeId": nil}}}}, number, true},
		{"the stored value in GraphQL variables", probedRequest{graphQL: true, body: map[string]any{"variables": map[string]any{"input": map[string]any{"description": "kept"}}}}, text, false},
		{"a list of inputs in GraphQL variables", probedRequest{graphQL: true, body: map[string]any{"variables": map[string]any{"inputs": []any{map[string]any{"labels": []any{}}}}}}, list, true},
		{"a GraphQL member outside the variables", probedRequest{graphQL: true, body: map[string]any{"description": ""}}, text, false},
		{"null for a field whose zero is a value", probedRequest{body: map[string]any{"weight": nil}}, nullable, true},
		{"zero for a field whose zero is a value", probedRequest{body: map[string]any{"weight": float64(0)}}, nullable, false},
		{"null in GraphQL variables for such a field", probedRequest{graphQL: true, body: map[string]any{"variables": map[string]any{"input": map[string]any{"weightWidget": map[string]any{"weight": nil}}}}}, nullable, true},
		{"zero in GraphQL variables for such a field", probedRequest{graphQL: true, body: map[string]any{"variables": map[string]any{"input": map[string]any{"weightWidget": map[string]any{"weight": float64(0)}}}}}, nullable, false},
		{"empty object", probedRequest{body: map[string]any{"display_settings": map[string]any{}}}, object, true},
		{"an object that still holds a member", probedRequest{body: map[string]any{"display_settings": map[string]any{"hidden": []any{}}}}, object, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.write.carriesEmpty(tc.field); got != tc.want {
				t.Errorf("carriesEmpty(%s) = %t, want %t for %+v", tc.field.name, got, tc.want, tc.write)
			}
		})
	}
}

// clearingField is one optional field the gate empties. beside is set for a
// field of a root anyOf or oneOf alone: the parameters to send it with, in the
// order they are tried, since the base every other probe carries would hold
// the field filled or beside an alternative it excludes.
type clearingField struct {
	name   string
	empty  any
	beside []map[string]any
}

// clearingOutcome is what one probe call did with the empty value.
type clearingOutcome struct {
	reached bool
	writes  int
	err     error
}

// String describes an outcome the gate reports.
func (o clearingOutcome) String() string {
	switch {
	case o.writes == 0 && o.err != nil:
		return "no write was sent: " + o.err.Error()
	case o.writes == 0:
		return "no write was sent"
	default:
		return fmt.Sprintf("none of the %d write(s) carried it", o.writes)
	}
}

// clearingProbeInput reads an input schema into the parameters every probe of
// the action carries (its required fields and the first set of any root
// alternative, filled) and the optional fields to empty one at a time: the
// text and integer fields with no enumeration, the lists and the objects. A
// field of a root alternative comes with parameters of its own.
//
// A field whose Go type is a toolutil.Nullable is probed with null rather
// than 0: the type is the per-field marker that the field's zero is a value
// of its own and null is what removes it, as an issue's weight of 0 is a
// weight (issue 1390). Probing such a field with 0 would count the value it
// sends as a clear, and the null that does clear it would go unexamined.
func clearingProbeInput(schema map[string]any, input reflect.Type) (map[string]any, []clearingField) {
	nullable := nullableFieldNames(input)
	properties := asMap(schema["properties"])
	alternatives := schemaAlternatives(schema)
	required := clearingFilled(properties, schemaNames(schema["required"]))
	base := maps.Clone(required)
	if len(alternatives) > 0 {
		maps.Copy(base, clearingFilled(properties, alternatives[0]))
	}
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	sort.Strings(names)
	var fields []clearingField
	for _, name := range names {
		if _, isRequired := required[name]; isRequired {
			continue
		}
		field := clearingField{name: name, beside: clearingBeside(properties, required, alternatives, name)}
		property := asMap(properties[name])
		switch schemaTypeName(property) {
		case "string":
			if property["enum"] != nil {
				continue
			}
			field.empty = ""
		case "array":
			field.empty = []any{}
		case "object":
			field.empty = map[string]any{}
		case "integer":
			if !nullable[name] {
				if property["enum"] != nil {
					continue
				}
				field.empty = 0
			}
		default:
			continue
		}
		fields = append(fields, field)
	}
	return base, fields
}

// clearingFilled gives each named parameter a value of its type.
func clearingFilled(properties map[string]any, names []string) map[string]any {
	filled := make(map[string]any, len(names))
	for _, name := range names {
		filled[name] = clearingFill(asMap(properties[name]), "1")
	}
	return filled
}

// clearingBeside returns what a field of a root alternative is probed with:
// the set it belongs to, then the first set that lacks it, each beside the
// required parameters and without the field itself. It returns nil for a field
// no alternative lists.
func clearingBeside(properties, required map[string]any, alternatives [][]string, name string) []map[string]any {
	own := slices.IndexFunc(alternatives, func(set []string) bool { return slices.Contains(set, name) })
	if own < 0 {
		return nil
	}
	sets := [][]string{alternatives[own]}
	if other := slices.IndexFunc(alternatives, func(set []string) bool { return !slices.Contains(set, name) }); other >= 0 {
		sets = append(sets, alternatives[other])
	}
	bases := make([]map[string]any, 0, len(sets))
	for _, set := range sets {
		each := maps.Clone(required)
		maps.Copy(each, clearingFilled(properties, set))
		delete(each, name)
		bases = append(bases, each)
	}
	return bases
}

// schemaAlternatives returns the sets of parameters a root anyOf or oneOf
// lists, in order: the identifiers a call picks between, or the values an
// update asks for at least one of.
func schemaAlternatives(schema map[string]any) [][]string {
	var alternatives [][]string
	for _, keyword := range []string{"anyOf", "oneOf"} {
		branches, _ := schema[keyword].([]any)
		for _, branch := range branches {
			if names := schemaNames(asMap(branch)["required"]); len(names) > 0 {
				alternatives = append(alternatives, names)
			}
		}
	}
	return alternatives
}

// nullableFieldNames returns the JSON names of the fields of an input struct,
// its embedded structs included, whose type is a toolutil.Nullable.
func nullableFieldNames(input reflect.Type) map[string]bool {
	names := map[string]bool{}
	for input != nil && input.Kind() == reflect.Pointer {
		input = input.Elem()
	}
	if input == nil || input.Kind() != reflect.Struct {
		return names
	}
	nullablePkg := reflect.TypeFor[toolutil.Nullable[int64]]().PkgPath()
	for field := range input.Fields() {
		if field.Anonymous {
			maps.Copy(names, nullableFieldNames(field.Type))
			continue
		}
		if field.Type.PkgPath() == nullablePkg && strings.HasPrefix(field.Type.Name(), "Nullable[") {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			names[name] = true
		}
	}
	return names
}

// schemaNames reads a schema keyword holding a list of names, in either of the
// two shapes the catalog's schemas carry it.
func schemaNames(raw any) []string {
	switch names := raw.(type) {
	case []string:
		return slices.Clone(names)
	case []any:
		out := make([]string, 0, len(names))
		for _, name := range names {
			out = append(out, fmt.Sprint(name))
		}
		return out
	}
	return nil
}

// asMap reads a schema node as an object, or as an empty one.
func asMap(raw any) map[string]any {
	node, _ := raw.(map[string]any)
	return node
}

// schemaTypeName reads the JSON type of a schema property, skipping the null
// a nullable property lists beside it.
func schemaTypeName(property map[string]any) string {
	switch kind := property["type"].(type) {
	case string:
		return kind
	case []any:
		for _, each := range kind {
			if name, ok := each.(string); ok && name != "null" {
				return name
			}
		}
	}
	return ""
}

// clearingFill is the value the probe gives a field it has to fill: the first
// value of an enumeration, or a value of the field's type, with text for a
// text, one element for a list, and for an object its required members.
func clearingFill(property map[string]any, text string) any {
	if values, ok := enumMembers(property["enum"]); ok && len(values) > 0 {
		return values[0]
	}
	switch schemaTypeName(property) {
	case "integer", "number":
		return 7
	case "boolean":
		return true
	case "array":
		return []any{clearingFill(asMap(property["items"]), text)}
	case "object":
		members := map[string]any{}
		for _, name := range schemaNames(property["required"]) {
			members[name] = clearingFill(asMap(asMap(property["properties"])[name]), text)
		}
		return members
	}
	return text
}

// clearingProbe is the stand-in GitLab the two gates over left-out and empty
// values drive every handler against, and the record of the requests it
// received during one call.
type clearingProbe struct {
	client   *gitlabclient.Client
	host     string
	mu       sync.Mutex
	requests []probedRequest
}

// probedRequest is one request as the probe judges it. A form, multipart or
// not, is held apart from a JSON body, since its values are texts.
type probedRequest struct {
	method  string
	path    string
	query   map[string][]string
	body    any
	form    map[string][]string
	graphQL bool
	write   bool
}

// carriesEmpty reports whether the write sends field with the value that
// empties it, or null. The value is read where a field the caller sets can
// land and nowhere else: a query parameter, a member at the top of a REST
// body, or a member anywhere in a GraphQL request's variables, which nest
// under an input object and spell the name in camel case. Holding the value
// and the place is what keeps the gate from counting a write that re-sends
// the stored value, or another object's member of the same name, as a clear.
func (w probedRequest) carriesEmpty(field clearingField) bool {
	for _, key := range []string{field.name, field.name + "[]"} {
		if values, ok := w.query[key]; ok && emptyQueryValues(values, field.empty) {
			return true
		}
	}
	body := asMap(w.body)
	if !w.graphQL {
		value, ok := body[field.name]
		return ok && emptyJSONValue(value, field.empty)
	}
	return variablesCarryEmpty(body["variables"], field)
}

// variablesCarryEmpty reports whether a GraphQL request's variables hold the
// field, under its own name or its camel-case spelling, with the value that
// empties it, at any depth.
func variablesCarryEmpty(node any, field clearingField) bool {
	camel := camelCase(field.name)
	switch value := node.(type) {
	case map[string]any:
		for key, member := range value {
			if (key == field.name || key == camel) && emptyJSONValue(member, field.empty) {
				return true
			}
			if variablesCarryEmpty(member, field) {
				return true
			}
		}
	case []any:
		for _, member := range value {
			if variablesCarryEmpty(member, field) {
				return true
			}
		}
	}
	return false
}

// emptyJSONValue reports whether a decoded JSON value is null or the empty
// value the probe sent: "" for a text, 0 for an integer, {} for an object, and
// for a list [] or the "" client-go writes for an empty comma-separated one. A
// null probe, sent to a field whose zero is a value, is answered by null
// alone.
func emptyJSONValue(got, probe any) bool {
	if got == nil {
		return true
	}
	switch probe.(type) {
	case nil:
		return false
	case string:
		return got == ""
	case int:
		number, ok := got.(float64)
		return ok && number == 0
	case map[string]any:
		object, isObject := got.(map[string]any)
		return isObject && len(object) == 0
	default:
		list, isList := got.([]any)
		return got == "" || isList && len(list) == 0
	}
}

// emptyQueryValues reports whether every value a query parameter carries is
// the empty value the probe sent: "0" for an integer, "" otherwise.
func emptyQueryValues(values []string, probe any) bool {
	want := ""
	if _, ok := probe.(int); ok {
		want = "0"
	}
	for _, value := range values {
		if value != want {
			return false
		}
	}
	return len(values) > 0
}

// newClearingProbe starts the stand-in and a client on it.
//
// What is under test is a request, so the server runs with confirmation
// switched off: what the guard asks, and when, is held by its own tests. An
// action that saves the stand-in's answer to the path its fill names would
// write it into the package directory, so the probe runs from one of its own.
func newClearingProbe(t *testing.T) *clearingProbe {
	t.Helper()
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	t.Chdir(t.TempDir())
	probe := &clearingProbe{}
	srv := httptest.NewServer(http.HandlerFunc(probe.serve))
	t.Cleanup(srv.Close)
	client, err := gitlabclient.NewClient(&config.Config{GitLabURL: srv.URL, GitLabToken: "test-token", DisableRetries: true})
	if err != nil {
		t.Fatalf("create the probe's GitLab client: %v", err)
	}
	if err = os.Mkdir(probedFolder, 0o700); err != nil {
		t.Fatalf("create the probe's folder: %v", err)
	}
	for _, name := range []string{probedFile, probedArchive} {
		if err = os.WriteFile(filepath.Join(probedFolder, name), []byte("x"), 0o600); err != nil {
			t.Fatalf("fill the probe's folder: %v", err)
		}
	}
	probe.client, probe.host = client, strings.TrimPrefix(srv.URL, "http://")
	return probe
}

// dotComClient returns a client whose instance is GitLab.com, and so whose
// catalog is GitLab.com's, with every request of it sent to the stand-in.
func (p *clearingProbe) dotComClient(t *testing.T) *gitlabclient.Client {
	t.Helper()
	client := newGitLabDotComClient(t)
	client.GL().HTTPClient().Transport = standInTransport{host: p.host}
	return client
}

// standInTransport sends a request to the stand-in at host, whatever instance
// it was addressed to.
type standInTransport struct {
	host string
}

// RoundTrip sends the request to the stand-in.
func (s standInTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = "http", s.host
	return http.DefaultTransport.RoundTrip(req)
}

// singletonReads are the routes whose last segment is a word and that answer
// one object all the same, where the stand-in would otherwise take the word
// for a collection. The push rule of a project or a group is one: its edit
// reads it to decide whether the call relaxes a rule, and the generic object,
// which sets none, is a rule an empty value relaxes nothing of, so the probe
// sees the write carry it.
var singletonReads = map[string]bool{"push_rule": true}

// probedLookup is what the stand-in answers every GraphQL request: the work
// item an update looks up by its number before it writes, and nothing else.
const probedLookup = `{"data":{"namespace":{"workItem":{"id":"gid://gitlab/WorkItem/1"}}}}`

// probedVersion is the release the stand-in reports: one past every release a
// handler holds a parameter to, so the write that carries it is sent and the
// probe judges that request rather than the read of the version alone.
const probedVersion = `{"version":"99.0.0-ee"}`

// probedObject is what the stand-in answers for one object: a finished one,
// in the namespace the probe's fill names and under the parent the request
// gave, if it gave one. A handler waiting for a job or a pipeline to end, or
// for a transfer to land, then reads it done and does not sit out its wait.
func probedObject(body any) string {
	given := asMap(body)
	parent := "null"
	// A group's transfer names its new parent group_id.
	if id := cmp.Or(given["parent_id"], given["group_id"]); id != nil {
		parent = strconv.Quote(fmt.Sprint(id))
		if number, isNumber := id.(float64); isNumber {
			parent = strconv.FormatFloat(number, 'f', -1, 64)
		}
	}
	return `{"id":1,"iid":1,"name":"x","status":"success","namespace":{"id":1},"parent_id":` + parent + `}`
}

// serve records a request and answers it with one generic object, or a list of
// one for a read of a collection.
func (p *clearingProbe) serve(w http.ResponseWriter, r *http.Request) {
	request := probedRequest{
		method: r.Method, path: r.URL.EscapedPath(), query: r.URL.Query(),
		graphQL: r.URL.Path == "/api/graphql",
		write:   r.Method != http.MethodGet && r.Method != http.MethodHead,
	}
	if form, err := testutil.ReadMultipartForm(r, 1<<20); err == nil {
		request.form = form.Value
	} else {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &request.body)
	}
	if request.graphQL {
		query, _ := asMap(request.body)["query"].(string)
		request.write = graphQLMutation.MatchString(query)
	}
	p.mu.Lock()
	p.requests = append(p.requests, request)
	p.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	segments := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	last := segments[len(segments)-1]
	switch {
	case request.graphQL:
		_, _ = io.WriteString(w, probedLookup)
	case r.URL.Path == "/api/v4/version":
		_, _ = io.WriteString(w, probedVersion)
	case r.Method == http.MethodGet && strings.Trim(last, "0123456789") != "" && !singletonReads[last]:
		_, _ = io.WriteString(w, `[{"id":1,"iid":1,"name":"x","key":"K"}]`)
	default:
		_, _ = io.WriteString(w, probedObject(request.body))
	}
}

// What the probe's calls find in its directory: the file "1", which is what
// the probe fills a path with, and a folder that holds another and an archive.
const (
	probedFile    = "1"
	probedFolder  = "folder"
	probedArchive = "archive.tar.gz"
)

// probedFinding is a security finding's UUID as GitLab writes one, for a call
// that takes nothing else for one.
const probedFinding = "550e8400-e29b-41d4-a716-446655440000"

// call runs the handler with params and returns every request it sent, in
// order, and the error it answered. The files it finds are the same on every
// call, whatever a download of the call before left behind.
func (p *clearingProbe) call(t *testing.T, handler toolutil.ActionFunc, params map[string]any) ([]probedRequest, error) {
	t.Helper()
	p.mu.Lock()
	p.requests = nil
	p.mu.Unlock()
	if err := os.WriteFile(probedFile, []byte("x"), 0o600); err != nil {
		t.Fatalf("write the probe's file: %v", err)
	}
	_, err := handler(t.Context(), maps.Clone(params))
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requests, err
}

// changesAnObject calls the handler with its required fields alone and
// reports whether a write it sent is a PUT or a PATCH, a REST change to an
// object that already exists.
func (p *clearingProbe) changesAnObject(t *testing.T, handler toolutil.ActionFunc, base map[string]any) bool {
	t.Helper()
	requests, _ := p.call(t, handler, base)
	return slices.ContainsFunc(requests, func(request probedRequest) bool {
		return request.method == http.MethodPut || request.method == http.MethodPatch
	})
}

// send calls the handler with field emptied, beside the companions GitLab
// clears it with when it clears it only beside another, and reports whether a
// write carried it. A field of a root alternative is tried beside each of the
// parameter sets it names until a write carries it.
func (p *clearingProbe) send(t *testing.T, handler toolutil.ActionFunc, base map[string]any, field clearingField, companions map[string]any) clearingOutcome {
	t.Helper()
	if len(field.beside) == 0 {
		return p.sendBeside(t, handler, base, field, companions)
	}
	var outcome clearingOutcome
	for _, beside := range field.beside {
		if outcome = p.sendBeside(t, handler, beside, field, companions); outcome.reached {
			break
		}
	}
	return outcome
}

// sendBeside makes one call of [clearingProbe.send].
func (p *clearingProbe) sendBeside(t *testing.T, handler toolutil.ActionFunc, base map[string]any, field clearingField, companions map[string]any) clearingOutcome {
	t.Helper()
	params := make(map[string]any, len(base)+len(companions)+1)
	maps.Copy(params, base)
	maps.Copy(params, companions)
	params[field.name] = field.empty
	requests, err := p.call(t, handler, params)
	outcome := clearingOutcome{err: err}
	for _, request := range requests {
		if !request.write {
			continue
		}
		outcome.writes++
		if request.carriesEmpty(field) {
			outcome.reached = true
		}
	}
	return outcome
}

// sentWhenLeftOut answers, by "action.field" or by "*.field" for every action
// that has it, an optional input that puts a value in the request while it is
// left out, with why the value is meant.
var sentWhenLeftOut = map[string]string{
	"*.first":                                                                       "a GraphQL connection asked for no size answers up to a hundred items, so the server asks for its own page of twenty (toolutil.GraphQLDefaultFirst), which the input's description says",
	"admin.import_github.optional_stages":                                           "client-go writes the stages' struct on every call, and an empty one leaves each at its default, off (lib/gitlab/github_import/settings.rb)",
	"admin.terraform_state_get.versions_first":                                      "the size of a page of a state's versions, which GitLab would answer up to a hundred of: the server asks for twenty as it does for first, and the input's description says so",
	"admin.terraform_state_lock.created":                                            reasonTerraformLock,
	"admin.terraform_state_lock.info":                                               reasonTerraformLock,
	"admin.terraform_state_lock.operation":                                          reasonTerraformLock,
	"admin.terraform_state_lock.path":                                               reasonTerraformLock,
	"admin.terraform_state_lock.version":                                            reasonTerraformLock,
	"admin.terraform_state_lock.who":                                                reasonTerraformLock,
	"audit_event.stream_create_group.headers.active":                                reasonStreamHeaderActive,
	"audit_event.stream_create_instance.headers.active":                             reasonStreamHeaderActive,
	"ci_catalog.publish.metadata":                                                   "lib/api/ci/catalog.rb requires the key, and an empty one has GitLab read the components from the repository, as the input says",
	"compliance.requirement_update.description":                                     reasonRequirementParams,
	"compliance.requirement_update.name":                                            reasonRequirementParams,
	"group.epic_list.per_page":                                                      "the REST spelling of the page of twenty that first asks for, and GitLab's own default",
	"orbit.context.expand":                                                          "false is GitLab's own default (ee/lib/api/orbit/data.rb), which the body states on every call",
	"orbit.named_query.parameters":                                                  "{} is GitLab's own default (ee/lib/api/orbit/data.rb), which the body states on every call",
	"orbit.schema.expand":                                                           "the input lists the nodes to expand, and the query's required $withProperties says whether there is any",
	"package.publish_and_link.link_name":                                            "a release link needs a name, and the package's file name is the documented one",
	"package.publish_and_link.link_type":                                            "the link leads to the package just published, so package is the documented type in place of GitLab's other",
	"issue.work_item_saved_view_create.filters":                                     "the mutation requires the argument (app/graphql/mutations/work_items/saved_views/create.rb), and {} is a view that filters nothing",
	"issue.work_item_update.crm_contacts_operation_mode":                            "what is sent is the list of crm_contact_ids, whose first contact REMOVE always sends twice, since GitLab compares the list with the current contacts before it reads the mode and removes none when the two are equal (app/services/work_items/callbacks/crm_contacts.rb)",
	"project.delete.full_path":                                                      "client-go writes the nil path as an empty text, and GitLab reads it only beside permanently_remove (lib/api/projects.rb)",
	"project.delete.permanently_remove":                                             "client-go writes the nil flag as an empty text, which GitLab reads as not given",
	"project.export_schedule.upload":                                                reasonExportUpload,
	"project.export_schedule.upload_url":                                            reasonExportUpload,
	"repository.commit_create.actions":                                              "client-go writes the list on every call, and GitLab refuses a null one before it reads the allow_empty that a commit without actions needs",
	"repository.list_submodules.ref":                                                reasonFileRef,
	"repository.read_submodule_file.ref":                                            reasonFileRef,
	"security_attribute.bulk_update.group_ids":                                      reasonBulkItems,
	"security_attribute.bulk_update.project_ids":                                    reasonBulkItems,
	"security_scan_profile.attach.group_ids":                                        reasonScanProfileTargets,
	"security_scan_profile.attach.project_ids":                                      reasonScanProfileTargets,
	"security_scan_profile.detach.group_ids":                                        reasonScanProfileTargets,
	"security_scan_profile.detach.project_ids":                                      reasonScanProfileTargets,
	"snippet.create.visibility":                                                     reasonSnippetVisibility,
	"snippet.project_create.visibility":                                             reasonSnippetVisibility,
	"issue.work_item_saved_view_create.display_settings":                            "the mutation requires the argument (app/graphql/mutations/work_items/saved_views/create.rb), and {} is a view with no settings of its own",
	"project.google_cloud_integration_script.enable_google_cloud_artifact_registry": "GitLab declares the flag optional and refuses the request without it, so the documented false is sent",
}

// The reasons several inputs share, for a value sent unasked and for a zero
// not carried.
const (
	reasonTerraformLock      = "lib/api/terraform/state.rb requires every member of the lock info, so one the caller does not know is sent empty"
	reasonExportUpload       = "client-go writes the upload's struct on every call, and GitLab uploads nothing without a url in it (lib/api/project_export.rb)"
	reasonFileRef            = "the repository files API refuses a read without a ref, so the documented HEAD, the default branch, is sent"
	reasonBulkItems          = "groups and projects share the mutation's one items list: what is there with one left out is the other's"
	reasonRequirementParams  = "the mutation requires the params argument (ee/app/graphql/mutations/compliance_management/compliance_framework/compliance_requirements/update.rb), and {} is an update that changes the controls alone"
	reasonScanProfileTargets = "client-go writes both lists on every call, and [] is each argument's own default (ee/app/graphql/mutations/security/scan_profiles/attach.rb)"
	reasonStreamHeaderActive = "GitLab's schema calls true the default and stores what it is sent, and the streamer sends only a header stored as active (ee/app/models/concerns/audit_events/externally_streamable.rb), so the documented true is sent"
	reasonSnippetVisibility  = "the documented default of the server is private, so that a snippet is never wider than its caller said"

	reasonNoOrganization   = "no organization has the ID 0: lib/api/topics.rb would look it up and answer 404"
	reasonInviteSource     = "Members::CreateService refuses a blank source (app/services/members/create_service.rb), so an empty one means nothing but its default"
	reasonEnvironmentTiers = "a query has no spelling for an empty list: environment_tiers[]= is one tier with an empty name, which the endpoint's values: refuse, and metrics of no tier are none"
	reasonIterationSearch  = "the fields a search is matched against, taken beside search alone: GitLab drops a search over no field (by_search, ee/app/finders/iterations_finder.rb) and lists what a call with no search lists, so an empty one asks for nothing"
	reasonChangelogName    = "a changelog is written to a file and gathered by a trailer (app/services/repositories/changelog_service.rb), and neither has an empty name"
)

// zeroNotCarried answers, by "action.field" or "*.field", an optional input
// whose zero does not reach a param the live record declares another default
// for, with the evidence that GitLab gives that zero no meaning of its own.
var zeroNotCarried = map[string]string{
	"*.page":                                    "pages count from 1, so page 0 names none of its own: GitLab's paginator reads it as the first, the default. Only the branch and commit endpoints would refuse it, behind only_positive_pagination_values, a flag that is off by default (lib/api/pagination_params.rb)",
	"*.per_page":                                "lib/api/pagination_params.rb refuses a page of 0 items (except_values: [0], which the live record does not carry)",
	"access.invite_group.invite_source":         reasonInviteSource,
	"access.invite_project.invite_source":       reasonInviteSource,
	"admin.broadcast_message_create.ends_at":    reasonBroadcastWindow,
	"admin.broadcast_message_create.starts_at":  reasonBroadcastWindow,
	"admin.topic_create.organization_id":        reasonNoOrganization,
	"admin.topic_list.organization_id":          reasonNoOrganization,
	"dora_metrics.group.environment_tiers":      reasonEnvironmentTiers,
	"dora_metrics.project.environment_tiers":    reasonEnvironmentTiers,
	"environment.delete_review_apps.before":     "no moment is empty, and GitLab would find no environment older than none (lib/api/environments.rb)",
	"group.epic_list.first":                     "a page of 0 epics is refused as one of 0 items is on every list",
	"group.group_member_add.invite_source":      reasonInviteSource,
	"issue.iteration_list_group.in":             reasonIterationSearch,
	"issue.iteration_list_project.in":           reasonIterationSearch,
	"pipeline.schedule_create.cron_timezone":    "Ci::PipelineSchedule validates the presence of its cron time zone (app/models/ci/pipeline_schedule.rb)",
	"project.member_add.invite_source":          reasonInviteSource,
	"repository.changelog_add.file":             reasonChangelogName,
	"repository.changelog_add.trailer":          reasonChangelogName,
	"repository.changelog_generate.trailer":     reasonChangelogName,
	"user.activities.from":                      "no date is empty, and GitLab would find nobody active since none (lib/api/users.rb)",
	"vulnerability.issue_link_create.link_type": "a link is related or created: an empty type is stored as null, which the column refuses (ee/app/models/vulnerabilities/issue_link.rb)",
}

// zeroUnprobed answers, by action or by "action.field", what the probe cannot
// judge: an action no call of the probe gets a request out of, an input every
// call that gives it is refused for before any request, and one named after a
// param with a default of its own that no value of the probe's moves. It says
// where the pair is held instead.
var zeroUnprobed = map[string]string{
	"repository.archive": "the handler builds the archive's address and sends no request",
}

// presenceInputs are the params of a call that reaches GitLab, for an action
// whose handler checks more than the probe's fill can meet.
var presenceInputs = map[string]map[string]any{
	"admin.credit_card_validation_update": {
		"user_id": "7", "credit_card_validated_at": "2026-12-04T10:00:00Z", "credit_card_expiration_month": 7,
		"credit_card_expiration_year": 2030, "credit_card_holder_name": "x", "credit_card_mask_number": "4242", "credit_card_type": "visa",
	},
	"admin.offline_import_create": {
		"bucket": "x", "gcs_adc_configuration": map[string]any{"google_project": "x"}, "export_prefix": "x",
		"entities": []any{map[string]any{"source_type": "group_entity", "source_full_path": "x", "destination_namespace": "x"}},
	},
	"admin.terraform_state_write": {"project_id": "1", "name": "1", "state": map[string]any{"version": 4, "serial": 1, "lineage": "x"}},
	"duo.agent_audit_event_create": {
		"project_id": "1", "session_id": 7,
		"events": []any{map[string]any{"event_name": "x", "cloud_event_id": "0b9f3f0e-5a53-4a8a-9c5e-0d0f5c1c2b3a", "occurred_at": "2026-12-04T10:00:00Z"}},
	},
	"environment.protected_protect": {"project_id": "1", "name": "1", "deploy_access_levels": []any{map[string]any{"access_level": 40}}},
	"group.epic_issue_update": {
		"full_path": "x", "epic_iid": 7, "child_id": "gid://gitlab/WorkItem/7", "adjacent_id": "gid://gitlab/WorkItem/8", "relative_position": "BEFORE",
	},
	"group.group_import_file":     {"name": "x", "path": "x", "file": probedFolder + "/" + probedArchive},
	"group.protected_env_protect": {"group_id": "1", "name": "production", "deploy_access_levels": []any{map[string]any{"access_level": 40}}},
	"repository.merge_base":       {"project_id": "1", "refs": []any{"main", "x"}},
	"security_finding.remediation_schedule": {
		"project_path": "x", "updates": []any{map[string]any{"finding_uuid": probedFinding, "due_date": "2027-01-31"}},
	},
}

// presenceBeside are the params one input needs beside those its action
// reaches GitLab with, by "action.field" or by "*.field" for every action that
// has it, for an input no base the probe makes for itself can give. An entry
// for an object is the one its members are driven on too, a value the entry
// gives the input itself is the first it is set to, and a null withdraws a
// param.
var presenceBeside = map[string]map[string]any{
	"*.granular_scopes": {
		"granular_scopes": []any{map[string]any{"access": "selected_memberships", "permissions": []any{"read_project"}, "project_ids": []any{7}, "group_ids": []any{7}}},
		"scopes":          nil,
	},
	"*.position": {"position": map[string]any{
		"base_sha": strings.Repeat("a", 40), "start_sha": strings.Repeat("a", 40), "head_sha": strings.Repeat("b", 40), "new_path": "x", "new_line": 7,
	}},
	"*.response_format": {"response_format": "raw"},
	"*.approval_rules":  {"approval_rules": []any{map[string]any{"access_level": 40, "required_approvals": 2}}},
	// A filter on a custom field takes the field and its options, each by its
	// IDs or by its names, so neither one member nor all four reach GitLab.
	"*.custom_field":     {"custom_field": presenceCustomField},
	"*.not_custom_field": {"not_custom_field": presenceCustomField},
	"*.or_custom_field":  {"or_custom_field": presenceCustomField},
	// A to-do is named to mark it as done, never to add one.
	"*.current_user_todos.todo_id": {"current_user_todos": map[string]any{"action": "MARK_AS_DONE", "todo_id": 7}},
	// The settings of a streaming destination are those of its category, and
	// the handler refuses one of another category and a category without the
	// ones it needs.
	"audit_event.stream_create_group.access_key_id":        presenceStreamAWS,
	"audit_event.stream_create_group.aws_region":           presenceStreamAWS,
	"audit_event.stream_create_group.bucket_name":          presenceStreamAWS,
	"audit_event.stream_create_group.client_email":         presenceStreamGCP,
	"audit_event.stream_create_group.google_project_id":    presenceStreamGCP,
	"audit_event.stream_create_group.headers":              presenceStreamHeaders,
	"audit_event.stream_create_group.log_id":               presenceStreamGCP,
	"audit_event.stream_create_instance.access_key_id":     presenceStreamAWS,
	"audit_event.stream_create_instance.aws_region":        presenceStreamAWS,
	"audit_event.stream_create_instance.bucket_name":       presenceStreamAWS,
	"audit_event.stream_create_instance.client_email":      presenceStreamGCP,
	"audit_event.stream_create_instance.google_project_id": presenceStreamGCP,
	"audit_event.stream_create_instance.headers":           presenceStreamHeaders,
	"audit_event.stream_create_instance.log_id":            presenceStreamGCP,
	// GitLab reads the role in the scope of the caller's own namespaces alone,
	// and the handler refuses it in any other.
	"ci_catalog.list.min_access_level": {"scope": "NAMESPACES"},
	// The fields of an external control are refused in one that is not.
	"compliance.control_create.external_control_name": presenceExternalControl,
	"compliance.control_create.external_url":          presenceExternalControl,
	"compliance.control_create.secret_token":          presenceExternalControl,
	"compliance.requirement_create.controls":          {"controls": []any{presenceExternalControl}},
	"compliance.requirement_update.controls":          {"controls": []any{presenceExternalControl}},
	"feature_flags.feature_flag_update.strategies.scopes": {"strategies": []any{map[string]any{
		"name": "default", "scopes": []any{map[string]any{"id": 7, "environment_scope": "x"}},
	}}},
	"orbit.schema.format":                {"format": "raw"},
	"project.import_from_file.file_path": {"file_path": probedFolder + "/" + probedArchive, "content_base64": nil},
	"project.relation_import.file_path":  {"file_path": probedFolder + "/" + probedArchive, "content_base64": nil},
	"project.list.updated_after":         {"order_by": "updated_at", "updated_after": "2026-12-01"},
	"project.list.updated_before":        {"order_by": "updated_at", "updated_before": "2026-12-01"},
	"security_finding.list.report_type":  {"report_type": []any{"SAST"}},
	"security_finding.list.severity":     {"severity": []any{"HIGH"}},
	"snippet.create.content":             {"file_name": "x", "content": "x", "files": nil},
	"snippet.project_create.content":     {"file_name": "x", "content": "x", "files": nil},
	"user.application_create.granular_scopes": {
		"granular_scopes": []any{map[string]any{"access": "selected_memberships", "permissions": []any{"read_project"}, "project_ids": []any{7}, "group_ids": []any{7}}},
	},
	// The deadline to rotate a runner's token is refused without the expiry it
	// may not outlast.
	"user.create_runner.token_rotation_deadline": {
		"token_expires_at": "2026-12-05T10:00:00Z", "token_rotation_deadline": "2026-12-04T10:00:00Z",
	},
	// The group says whose SAML provider an identity belongs to, so it is
	// refused without the identity.
	"user.modify.group_id_for_saml":         {"provider": "group_saml", "extern_uid": "x"},
	"vulnerability.sast_scan.sast_endpoint": {"sast_endpoint": "https://example.com/scan"},
}

// presenceExternalControl is a compliance control an outside service answers.
var presenceExternalControl = map[string]any{
	"name": "x", "control_type": "external", "external_url": "https://example.com/x", "secret_token": "x",
}

// presenceCustomField is one filter on a custom field, as every one of the
// list's three takes it.
var presenceCustomField = []any{map[string]any{"custom_field_id": 7, "selected_option_ids": []any{7}}}

// The params of a streaming destination of each category that has settings of
// its own beside an address, and a custom header of one that has an address.
var (
	presenceStreamAWS = map[string]any{
		"category": "aws", "secret_token": "x", "access_key_id": strings.Repeat("A", 16), "bucket_name": "x", "aws_region": "x", "url": nil,
	}
	presenceStreamGCP = map[string]any{
		"category": "gcp", "secret_token": "x", "google_project_id": "acme-project", "client_email": "x", "log_id": "x", "url": nil,
	}
	presenceStreamHeaders = map[string]any{"headers": []any{map[string]any{"name": "X-Audit", "value": "x"}}}
)

// TestEveryAction_AnInputLeftOutIsNotSentAndAZeroIsNotLost holds every action
// of the Ultimate catalog, GitLab.com's own included, to telling an optional
// input left out from its zero. A handler that reads the two as one sends a
// zero nobody asked for (branch.protect closed a branch to everybody when
// neither level was named) or loses one somebody asked for (include_ancestors
// false on a list GitLab opens by default), and answers success either way.
//
// The gate calls each action against the stand-in of
// [TestUpdateActions_AnEmptyValueReachesGitLabOrIsDeclared] with each
// optional input left out, at its zero (false, 0, "", [] or {}) and set,
// members of objects and of the entries of lists included, and compares the
// params of the requests. It fails when
//
//   - an input left out still sends a value for the param it sets, unless
//     [sentWhenLeftOut] answers it. An empty object or list counts, reported
//     on the input that holds the members and not on each of them. A null is
//     not a value here: which keys client-go writes as null on every call is
//     R-PATH's to judge;
//   - the zero of an input reaches no param it sets, the live record
//     (docs/development/gitlab-api-live.json) declares a default for that
//     param other than the zero, and [zeroNotCarried] does not answer it. A
//     zero GitLab's own values: refuse, one outside the input's enum and one
//     the handler refuses before any request lose nothing and are not asked
//     about;
//   - it can judge neither, since no call that gives the input sends a
//     request, or no value moves an input named after a param with such a
//     default, and [zeroUnprobed] does not say so. A handler that refuses the
//     zero alone is a verdict, and one that refuses every value is none.
//
// A handler that takes the input only beside another one, or only without one
// the call gives, refuses it on the call the others are driven on. The gate
// then tries it one step away, with one optional input or member more or one
// less, and [presenceBeside] has the params of an input that needs more than
// that. An entry of any table that answers nothing fails the test too.
//
// An input every call has to give, because the action takes one of several or
// its handler asks for more than its schema does, is driven as well: with no
// request to compare the call without it to, what a value moves is told from
// what the zero sends.
//
// What it cannot see:
//
//   - a default GitLab applies in code and declares nowhere. A pipeline list
//     filters on yaml_errors in three ways, for true, for false and for
//     neither, and only its finder says so; all_available and the work item
//     types' only_available are the same. The empty text, list or integer of
//     an update is held by the other gate whatever the default, and the rest
//     takes reading GitLab's code;
//   - a default of a GraphQL argument, which the live record does not carry:
//     only the first half reads a GraphQL request, in its variables;
//   - whether a value sent is the one the caller gave, and anything after the
//     generic answers stop a handler: it judges the requests a handler gets
//     to, and a declared default is GitLab's word for what leaving out means;
//   - an input beside which a request is sent that no value of the probe's
//     changes, when no param of its name has a declared default. Many of them
//     are confirm, which no request carries. The others are what the
//     server itself acts on (a wait, a range of lines, a response format), the
//     files of an upload and what names them, since a form is compared by its
//     values only, inputs that count after an answer the stand-in does not
//     give, such as the filters of the list pipeline.latest falls back to,
//     and inputs whose accepted values are what is sent without them, such as
//     a comment's position type;
//   - a required member left out of an object or of a list's entry, which
//     every surface refuses before the handler runs:
//     TestEveryNestedRequiredParam_IsRefusedOrExempt holds that, and names the
//     few a call may leave out.
func TestEveryAction_AnInputLeftOutIsNotSentAndAZeroIsNotLost(t *testing.T) {
	live := readLiveParams(t) // before the probe leaves the package directory
	probe := newClearingProbe(t)
	report := presenceReport{live: live}
	seen := map[actioncatalog.ActionID]bool{}
	// sequential: both catalogs are gathered into one report, which the subtests below hold to one table each.
	for _, client := range []*gitlabclient.Client{probe.client, probe.dotComClient(t)} {
		for _, action := range mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true}).Actions() {
			if !seen[action.ID] {
				seen[action.ID] = true
				report.judge(t, probe, string(action.ID), action.Route)
			}
		}
	}

	for _, table := range []struct {
		name     string
		what     string
		found    map[string]string
		declared map[string]string
	}{
		{"sentWhenLeftOut", "send a value for an input the caller left out; send it only when it is given (a pointer decides presence, never the zero)", report.unasked, sentWhenLeftOut},
		{"zeroNotCarried", "lose a zero GitLab reads apart from leaving the input out; send it whenever it is given", report.lost, zeroNotCarried},
		{"zeroUnprobed", "cannot be judged", report.unprobed, zeroUnprobed},
	} {
		t.Run(table.name, func(t *testing.T) {
			undeclared, stale := heldToDeclarations(table.found, table.declared)
			if len(undeclared) > 0 {
				t.Errorf("%d input(s) %s, or declare why in %s:\n  %s", len(undeclared), table.what, table.name, strings.Join(undeclared, "\n  "))
			}
			if len(stale) > 0 {
				t.Errorf("%d entry(ies) of %s answer nothing; delete them:\n  %s", len(stale), table.name, strings.Join(stale, "\n  "))
			}
		})
	}
	for _, action := range slices.Sorted(maps.Keys(presenceInputs)) {
		if _, needed := report.written[action]; !needed {
			t.Errorf("presenceInputs[%q] is not needed: the probe's own fill reaches GitLab, or the catalog has no such action; delete it", action)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(presenceBeside)) {
		if _, needed := report.beside[key]; !needed {
			t.Errorf("presenceBeside[%q] is not needed: a base the probe makes for itself reaches GitLab with the input, or no action has it; delete it", key)
		}
	}
	t.Logf("%d actions, %d inputs driven, %d of them moved a param", len(seen), report.driven, report.moved)
}

// TestPresenceReport_Judge_TellsLeftOutFromZeroFromSet pins each verdict of
// the gate above on a handler written to earn it, since over the catalog the
// gate shows only what is declared.
func TestPresenceReport_Judge_TellsLeftOutFromZeroFromSet(t *testing.T) {
	probe := newClearingProbe(t)
	property := func(kind string) map[string]any { return map[string]any{"type": kind} }
	holding := func(name string, member map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": map[string]any{name: member}}
	}
	branch := func(name string) map[string]any { return map[string]any{"required": []any{name}} }
	tests := []struct {
		name  string
		field map[string]any
		// orW has the action take w or the field under test.
		orW      bool
		live     map[string]liveParam
		body     presenceBody
		unasked  []string
		lost     []string
		unprobed []string
	}{
		{name: "sent as given", field: property("boolean"), live: map[string]liveParam{"x": {Default: "true"}}, body: verbatim},
		{name: "a zero sent while left out", field: property("integer"), body: zeroForNothing, unasked: []string{"thing.do.x"}},
		{
			name: "a member sent while left out", body: emptyMember, unasked: []string{"thing.do.x.y"},
			field: map[string]any{"type": "array", "items": holding("y", property("string"))},
		},
		{name: "an empty object sent while left out", field: property("object"), body: emptyWithoutX(map[string]any{}), unasked: []string{"thing.do.x"}},
		{
			name: "an empty list of objects sent while left out", body: emptyWithoutX([]any{}), unasked: []string{"thing.do.x"},
			field: map[string]any{"type": "array", "items": holding("y", property("string"))},
		},
		{name: "a member left out of an object that is given", field: holding("y", property("string")), body: verbatim},
		{name: "an empty object inside one that is given", field: holding("y", holding("z", property("string"))), body: emptyObjectInside, unasked: []string{"thing.do.x.y"}},
		{
			name: "a null while left out", field: property("integer"),
			body: func(params map[string]any) (map[string]any, error) { return map[string]any{"x": params["x"]}, nil },
		},
		{name: "a zero lost to another default", field: property("boolean"), live: map[string]liveParam{"x": {Default: "true"}}, body: guarded, lost: []string{"thing.do.x"}},
		{name: "a number lost to another default", field: property("integer"), live: map[string]liveParam{"x": {Default: "100", ValuesRule: "0..1000"}}, body: guarded, lost: []string{"thing.do.x"}},
		{name: "a zero that is the default", field: property("boolean"), live: map[string]liveParam{"x": {Default: "false"}}, body: guarded},
		{name: "an empty text that is the default", field: property("string"), live: map[string]liveParam{"x": {Default: `""`}}, body: guarded},
		{name: "a zero below GitLab's range", field: property("integer"), live: map[string]liveParam{"x": {Default: "100", ValuesRule: "1..1000"}}, body: guarded},
		{name: "a zero outside GitLab's values", field: property("string"), live: map[string]liveParam{"x": {Default: `"asc"`, Values: []string{"asc", "desc"}}}, body: guarded},
		{name: "a zero outside the input's enum", field: map[string]any{"type": "string", "enum": []any{"asc", "desc"}}, live: map[string]liveParam{"x": {Default: `"asc"`}}, body: guarded},
		{
			name: "a zero refused", field: property("integer"), live: map[string]liveParam{"x": {Default: "100"}},
			body: func(params map[string]any) (map[string]any, error) {
				if params["x"] == 0 {
					return nil, errRefused
				}
				return params, nil
			},
		},
		{
			name: "an input nothing moves", field: property("boolean"), live: map[string]liveParam{"x": {Default: "true"}}, unprobed: []string{"thing.do.x"},
			body: func(map[string]any) (map[string]any, error) { return map[string]any{}, nil },
		},
		{
			name: "an action that sends nothing", field: property("boolean"), unprobed: []string{"thing.do"},
			body: func(map[string]any) (map[string]any, error) { return nil, errRefused },
		},
		{
			name: "an input refused at its zero and set", field: property("boolean"), unprobed: []string{"thing.do.x"},
			body: func(params map[string]any) (map[string]any, error) {
				if _, given := params["x"]; given {
					return nil, errRefused
				}
				return params, nil
			},
		},
		{
			name: "a zero lost by an input that excludes what the call gives", field: property("boolean"), orW: true,
			live: map[string]liveParam{"x": {Default: "true"}}, body: notBesideW, lost: []string{"thing.do.x"},
		},
		{
			name: "a zero lost by an input every call has to give", field: property("integer"),
			live: map[string]liveParam{"x": {Default: "100", ValuesRule: "0..1000"}}, body: guardedAndNeeded, lost: []string{"thing.do.x"},
		},
		{
			name: "a zero sent by an input every call has to give", field: property("integer"),
			live: map[string]liveParam{"x": {Default: "100", ValuesRule: "0..1000"}}, body: needed,
		},
		{
			name: "an input every call has to give and nothing moves", field: property("boolean"),
			live: map[string]liveParam{"x": {Default: "true"}}, unprobed: []string{"thing.do.x"},
			body: func(params map[string]any) (map[string]any, error) {
				if _, err := needed(params); err != nil {
					return nil, err
				}
				return map[string]any{}, nil
			},
		},
		{
			name: "a zero lost by a member that needs another", live: map[string]liveParam{"x[y]": {Default: "true"}}, lost: []string{"thing.do.x.y"},
			field: map[string]any{"type": "object", "properties": map[string]any{"y": property("boolean"), "z": property("string")}},
			body:  guardedBesideZ,
		},
		{
			name: "a member with a default of its own", field: holding("y", property("boolean")), live: map[string]liveParam{"x[y]": {Default: "true"}}, body: verbatim,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			schema := map[string]any{"type": "object", "properties": map[string]any{"x": tc.field}}
			if tc.orW {
				schema["properties"] = map[string]any{"w": property("string"), "x": tc.field}
				schema["anyOf"] = []any{branch("w"), branch("x")}
			}
			report := presenceReport{live: liveParams{http.MethodPut: {
				{segments: []string{"things", ":id"}, params: tc.live},
				{segments: []string{":kind", ":id"}, params: map[string]liveParam{"x": {Default: "[7]"}}},
			}}}
			report.judge(t, probe, "thing.do", toolutil.ActionRoute{
				Handler:     tc.body.handler(probe.host),
				InputSchema: schema,
			})
			if got := slices.Sorted(maps.Keys(report.unasked)); !slices.Equal(got, tc.unasked) {
				t.Errorf("unasked = %v, want %v", report.unasked, tc.unasked)
			}
			if got := slices.Sorted(maps.Keys(report.lost)); !slices.Equal(got, tc.lost) {
				t.Errorf("lost = %v, want %v", report.lost, tc.lost)
			}
			if got := slices.Sorted(maps.Keys(report.unprobed)); !slices.Equal(got, tc.unprobed) {
				t.Errorf("unprobed = %v, want %v", report.unprobed, tc.unprobed)
			}
		})
	}
}

// errRefused is what a handler of the test above answers for a call it
// refuses.
var errRefused = errors.New("refused")

// presenceBody is a handler of the test above: the body it makes of its
// params, or its refusal.
type presenceBody func(params map[string]any) (map[string]any, error)

// handler sends the body in one PUT to the stand-in at host.
func (b presenceBody) handler(host string) toolutil.ActionFunc {
	return func(ctx context.Context, params map[string]any) (any, error) {
		body, err := b(params)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, "http://"+host+"/api/v4/things/1", bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		return struct{}{}, resp.Body.Close()
	}
}

// verbatim sends what is given.
func verbatim(params map[string]any) (map[string]any, error) { return params, nil }

// guarded leaves out every zero, as a field that is not a pointer does.
func guarded(params map[string]any) (map[string]any, error) {
	sent := maps.Clone(params)
	maps.DeleteFunc(sent, func(_ string, value any) bool { return value == false || value == 0 || value == "" })
	return sent, nil
}

// notBesideW refuses x beside w, and leaves out every zero.
func notBesideW(params map[string]any) (map[string]any, error) {
	if len(params) > 1 {
		return nil, errRefused
	}
	return guarded(params)
}

// needed refuses a call without x, which the schema calls optional.
func needed(params map[string]any) (map[string]any, error) {
	if _, given := params["x"]; !given {
		return nil, errRefused
	}
	return params, nil
}

// guardedAndNeeded is [needed], and leaves out every zero.
func guardedAndNeeded(params map[string]any) (map[string]any, error) {
	sent, err := needed(params)
	if err != nil {
		return nil, err
	}
	return guarded(sent)
}

// guardedBesideZ refuses an x without its z, and leaves out every zero of it.
func guardedBesideZ(params map[string]any) (map[string]any, error) {
	x, given := params["x"]
	if !given {
		return params, nil
	}
	if asMap(x)["z"] == nil {
		return nil, errRefused
	}
	sent, err := guarded(asMap(x))
	return map[string]any{"x": sent}, err
}

// zeroForNothing sends 0 for the x nobody gave.
func zeroForNothing(params map[string]any) (map[string]any, error) {
	if params["x"] == nil {
		return map[string]any{"x": 0}, nil
	}
	return params, nil
}

// emptyMember sends "" for the y no entry of x gives.
func emptyMember(params map[string]any) (map[string]any, error) {
	entries, _ := params["x"].([]any)
	for _, entry := range entries {
		if asMap(entry)["y"] == nil {
			return map[string]any{"x": []any{map[string]any{"y": ""}}}, nil
		}
	}
	return params, nil
}

// emptyWithoutX sends empty for the x nobody gave, as a struct or a map of an
// option struct is sent whatever it holds.
func emptyWithoutX(empty any) presenceBody {
	return func(params map[string]any) (map[string]any, error) {
		if params["x"] == nil {
			return map[string]any{"x": empty}, nil
		}
		return params, nil
	}
}

// emptyObjectInside sends an empty y in an x given without one.
func emptyObjectInside(params map[string]any) (map[string]any, error) {
	if x, given := params["x"]; given && asMap(x)["y"] == nil {
		return map[string]any{"x": map[string]any{"y": map[string]any{}}}, nil
	}
	return params, nil
}

// TestBaseByHand_TakesTheMostSpecificEntry_AndWithdrawsANull pins which entry
// of presenceBeside an input is driven on: its action's before every action's,
// that of the object that holds it, and none when no entry names either.
func TestBaseByHand_TakesTheMostSpecificEntry_AndWithdrawsANull(t *testing.T) {
	base := probedBase{params: map[string]any{"name": "x", "scopes": "api"}, text: probedFile}
	for _, tc := range []struct {
		name, action string
		path         []string
		key          string
		scopes       bool
	}{
		{"every action's, which withdraws the scopes", "user.create_current_user_pat", []string{"granular_scopes", "group_ids"}, "*.granular_scopes", false},
		{"the action's own", "user.application_create", []string{"granular_scopes", "group_ids"}, "user.application_create.granular_scopes", true},
		{"none", "user.application_create", []string{"name"}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			byHand, key := baseByHand(base, tc.action, tc.path)
			if key != tc.key || (byHand != nil) != (tc.key != "") {
				t.Fatalf("baseByHand() = %v under %q, want an entry under %q", byHand, key, tc.key)
			}
			if byHand == nil {
				return
			}
			if !byHand.gives("name") || !byHand.gives("granular_scopes") || byHand.gives("scopes") != tc.scopes {
				t.Errorf("params = %v, want the base's beside the entry's, scopes %t", byHand.params, tc.scopes)
			}
		})
	}
	if !base.gives("scopes") || base.gives("granular_scopes") {
		t.Errorf("base = %v, want it left as it was", base.params)
	}
}

// TestHeldToDeclarations_AnswersByActionOrByField_AndReportsTheRest pins that
// an entry answers its own finding or every action's of that field, and that
// one that answers nothing is reported, a "*." entry too.
func TestHeldToDeclarations_AnswersByActionOrByField_AndReportsTheRest(t *testing.T) {
	undeclared, stale := heldToDeclarations(
		map[string]string{"a.list.page": "lost", "b.list.page": "lost", "b.list.order": "lost", "c.do.x.order": "lost"},
		map[string]string{"*.page": "why", "b.list.order": "why", "*.size": "why", "b.list.gone": "why"},
	)
	if want := []string{"c.do.x.order: lost"}; !slices.Equal(undeclared, want) {
		t.Errorf("undeclared = %v, want %v", undeclared, want)
	}
	if want := []string{"*.size", "b.list.gone"}; !slices.Equal(stale, want) {
		t.Errorf("stale = %v, want %v", stale, want)
	}
}

// heldToDeclarations returns the findings no entry of declared answers, under
// their own key or under "*." and the field's name, and the entries that
// answer no finding.
func heldToDeclarations(found, declared map[string]string) (undeclared, stale []string) {
	used := map[string]bool{}
	for _, key := range slices.Sorted(maps.Keys(found)) {
		shared := "*" + key[strings.LastIndex(key, "."):]
		switch {
		case declared[key] != "":
			used[key] = true
		case declared[shared] != "":
			used[shared] = true
		default:
			undeclared = append(undeclared, key+": "+found[key])
		}
	}
	for _, key := range slices.Sorted(maps.Keys(declared)) {
		if !used[key] {
			stale = append(stale, key)
		}
	}
	return undeclared, stale
}

// presenceReport is what the gate found, by "action.field": the inputs left
// out that sent a value, the zeros lost, and what could not be judged.
type presenceReport struct {
	live                    liveParams
	unasked, lost, unprobed map[string]string
	// written holds the actions that needed their entry of presenceInputs, and
	// beside the entries of presenceBeside an input needed.
	written, beside map[string]string
	driven, moved   int
}

// note records one finding in one of the report's lists.
func (r *presenceReport) note(list *map[string]string, key, finding string) {
	if *list == nil {
		*list = map[string]string{}
	}
	(*list)[key] = finding
}

// judge drives every optional input of one action and records what it finds.
func (r *presenceReport) judge(t *testing.T, probe *clearingProbe, action string, route toolutil.ActionRoute) {
	t.Helper()
	bases, refusal := probe.reachingBases(t, route)
	if written := presenceInputs[action]; len(bases) == 0 && written != nil {
		r.note(&r.written, action, "")
		var requests []probedRequest
		if requests, refusal = probe.call(t, route.Handler, written); len(requests) > 0 {
			bases = []probedBase{{params: written, text: probedFile}}
		}
	}
	if len(bases) == 0 {
		r.note(&r.unprobed, action, fmt.Sprintf("no call of the probe's sends a request (write one in presenceInputs); the last one answers %v", refusal))
		return
	}
	for _, field := range presenceFields(route.InputSchema, nil) {
		// An input is best judged on a base that does not count on it. One every
		// base gives is driven on them all the same: the handler refuses the call
		// without it, or a base written by hand has it to spare, and what its zero
		// does is a question either way.
		usable := slices.DeleteFunc(slices.Clone(bases), func(base probedBase) bool { return base.gives(field.path[0]) })
		if len(field.path) > 1 || len(usable) == 0 {
			usable = bases
		}
		r.driven++
		r.judgeField(t, probe, action, route, usable, field)
	}
}

// baseByHand is the base the most specific entry of [presenceBeside] for an
// input makes of base, and the entry's key: the input's own, that of an object
// that holds it, or either under "*." for every action. A null withdraws what
// base gives.
func baseByHand(base probedBase, action string, path []string) (*probedBase, string) {
	for depth := len(path); depth > 0; depth-- {
		for _, owner := range []string{action, "*"} {
			key := owner + "." + strings.Join(path[:depth], ".")
			if beside, has := presenceBeside[key]; has {
				params := maps.Clone(base.params)
				maps.Copy(params, beside)
				maps.DeleteFunc(params, func(_ string, value any) bool { return value == nil })
				return &probedBase{params: params, text: base.text}, key
			}
		}
	}
	return nil, ""
}

// judgeField compares the requests of one input left out, at its zero and
// set.
func (r *presenceReport) judgeField(t *testing.T, probe *clearingProbe, action string, route toolutil.ActionRoute, bases []probedBase, field presenceField) {
	t.Helper()
	key := action + "." + strings.Join(field.path, ".")
	zero := zeroOf(field.schema)
	byHand, entry := baseByHand(bases[0], action, field.path)
	sent, usedByHand := probe.drive(t, route, bases, byHand, field)
	if usedByHand {
		r.note(&r.beside, entry, "")
	}
	if len(sent.moved) > 0 {
		r.moved++
	}
	if !sent.reached {
		r.note(&r.unprobed, key, fmt.Sprintf("no call that gives it sends a request (write what it needs beside it in presenceBeside); the last one answers %v", sent.refusal))
		return
	}
	for param, text := range sent.absent {
		if sent.unasked(field.path, param) {
			r.note(&r.unasked, key, fmt.Sprintf("left out, it sends %s %q on %s %s", param.name, text, param.method, param.path))
		}
	}
	if sent.zeroRefused || zero.outsideEnum(field.schema) {
		return
	}
	for param := range sent.moved {
		if text, has := sent.atZero[param]; has && zero.is(text) || param.isBelow(field.path[len(field.path)-1]) {
			continue
		}
		if fallback, differs := r.live.defaultBesides(param, zero); differs {
			r.note(&r.lost, key, fmt.Sprintf("its zero is not sent as %s on %s %s, which GitLab reads as %s when it is left out", param.name, param.method, param.path, fallback))
		}
	}
	if len(sent.moved) > 0 {
		return
	}
	name := field.path[0]
	if len(field.path) > 1 {
		name += "[" + strings.Join(field.path[1:], "][") + "]"
	}
	for request := range sent.unmoved() {
		param := sentParam{method: request.method, path: request.path, name: name}
		if fallback, differs := r.live.defaultBesides(param, zero); differs {
			r.note(&r.unprobed, key, fmt.Sprintf("no value moves %s on %s %s, whose default is %s", name, param.method, param.path, fallback))
		}
	}
}

// drivenField is what the calls of one input sent: with it left out, at its
// zero, and at every value it was given, the zero among them; and the params
// a value other than the zero moved.
type drivenField struct {
	absent, atZero map[sentParam]string
	given          []map[sentParam]string
	moved          map[sentParam]bool
	// zeroRefused says that the handler refused the zero and sent nothing.
	zeroRefused bool
	// reached says that a call that gives the input sent a request, one at its
	// zero only when it is not the request the call without it sends.
	reached bool
	// refusal is what the last call that sent nothing with the input set
	// answered.
	refusal error
}

// compared reports whether the calls answer the gate's question: a request
// without the input, and another that is not the same with it.
func (d drivenField) compared() bool { return len(d.absent) > 0 && len(d.moved) > 0 }

// unmoved is what tells whether a value moves a param: the request without the
// input, or the one at its zero when the handler refuses the call without it.
func (d drivenField) unmoved() map[sentParam]string {
	if len(d.absent) == 0 {
		return d.atZero
	}
	return d.absent
}

// drive calls an action with one input left out, at its zero and set, on the
// first base where the three can be compared: the first given, the bases
// nearby, and the one written by hand, if there is one. Failing that it
// answers for one where a call that gives the input sends a request, and
// failing that for the first. It reports whether it got to the one by hand.
func (p *clearingProbe) drive(t *testing.T, route toolutil.ActionRoute, bases []probedBase, byHand *probedBase, field presenceField) (best drivenField, usedByHand bool) {
	t.Helper()
	best = p.driveField(t, route, bases[0], field)
	if best.compared() {
		return best, false
	}
	nearby := nearbyBases(route.InputSchema, bases, field.path)[1:]
	automatic := len(nearby)
	if byHand != nil {
		nearby = append(nearby, *byHand)
	}
	for index, base := range nearby {
		driven := p.driveField(t, route, base, field)
		if driven.compared() || driven.reached && !best.reached {
			best = driven
			usedByHand = index == automatic
		}
		if driven.compared() {
			break
		}
	}
	return best, usedByHand
}

// driveField calls an action with one input left out, at its zero, and set
// until a value moves a param.
func (p *clearingProbe) driveField(t *testing.T, route toolutil.ActionRoute, base probedBase, field presenceField) drivenField {
	t.Helper()
	call := func(value any, given bool) (map[sentParam]string, error) {
		requests, err := p.call(t, route.Handler, placeParam(route.InputSchema, base, field.path, value, given))
		return sentParams(requests), err
	}
	driven := drivenField{moved: map[sentParam]bool{}}
	driven.absent, _ = call(nil, false)
	driven.atZero, driven.refusal = call(zeroOf(field.schema).value, true)
	driven.zeroRefused = driven.refusal != nil && len(driven.atZero) == 0
	driven.reached = len(driven.atZero) > 0 && !maps.Equal(driven.atZero, driven.absent)
	driven.given = append(driven.given, driven.atZero)
	unmoved := driven.unmoved()
	values := presenceValues(field.schema, base.text)
	if value, given := givenAt(base.params, field.path); given {
		values = append([]any{value}, values...)
	}
	for _, value := range values {
		sent, refusal := call(value, true)
		driven.given = append(driven.given, sent)
		if len(sent) == 0 {
			driven.refusal = refusal
		}
		driven.reached = driven.reached || len(sent) > 0
		for param, text := range sent {
			if before, has := unmoved[param]; !has || before != text {
				driven.moved[param] = true
			}
		}
		if len(driven.moved) > 0 && field.schema["enum"] == nil {
			break
		}
	}
	return driven
}

// unasked reports whether the param carries a value while the input at path is
// left out that the input decides: one that is another when it is given. A
// null there withdraws the value for another param, as a page asked for from
// the end withdraws the first twenty, and is no other value.
//
// An empty object or list is another value when it has members once the input
// is given, which are params of their own names. The one exception is the
// object or entry the call itself gives to hold a member that is left out,
// which the request carries under that object's name.
func (d drivenField) unasked(path []string, param sentParam) bool {
	text := d.absent[param]
	container := (text == "{}" || text == "[]") && (len(path) == 1 || !param.isNamed(path[len(path)-2]))
	return text != "null" && slices.ContainsFunc(d.given, func(sent map[sentParam]string) bool {
		if other, has := sent[param]; has {
			return other != text && other != "null"
		}
		return container && param.hasMembersIn(sent)
	})
}

// sentParam is one param of one request: the request's verb and path, and the
// param under the name GitLab declares it by, a member as object[member] and
// the entries of a list as one.
type sentParam struct {
	method, path, name string
}

// isNamed reports whether the innermost name of the param is the input's, in
// the snake case of REST or the camel case of GraphQL.
func (p sentParam) isNamed(input string) bool {
	last := strings.TrimSuffix(p.name[strings.LastIndex(p.name, "[")+1:], "]")
	return last == input || last == camelCase(input)
}

// isBelow reports whether the param is a member of the input's object or of an
// entry of its list, whose default is not the input's.
func (p sentParam) isBelow(input string) bool {
	return strings.Contains("["+p.name, "["+input+"[") || strings.Contains("["+p.name, "["+input+"][")
}

// hasMembersIn reports whether the same request, as another call sent it,
// carries a member of the param.
func (p sentParam) hasMembersIn(sent map[sentParam]string) bool {
	for other := range sent {
		if other.method == p.method && other.path == p.path && strings.HasPrefix(other.name, p.name+"[") {
			return true
		}
	}
	return false
}

// sentParams reads the params of the requests a call sent, each value as its
// text. A request sent twice counts once. Every request is also there under
// an empty name, so one that carries no param is still seen.
func sentParams(requests []probedRequest) map[sentParam]string {
	sent := map[sentParam]string{}
	for _, request := range requests {
		one := map[string]string{"": ""}
		add := func(name, text string) {
			name = strings.ReplaceAll(name, "[]", "")
			if before, repeated := one[name]; repeated {
				text = before + "," + text
			}
			one[name] = text
		}
		for _, values := range []map[string][]string{request.query, request.form} {
			for name, texts := range values {
				add(name, strings.Join(texts, ","))
			}
		}
		body := request.body
		if request.graphQL {
			body = asMap(body)["variables"]
		}
		if members := asMap(body); len(members) > 0 {
			flattenParam("", members, add)
		}
		for name, text := range one {
			param := sentParam{method: request.method, path: request.path, name: name}
			if _, repeated := sent[param]; !repeated {
				sent[param] = text
			}
		}
	}
	return sent
}

// flattenParam adds every value below value under its full name.
func flattenParam(name string, value any, add func(name, text string)) {
	switch node := value.(type) {
	case map[string]any:
		for _, member := range slices.Sorted(maps.Keys(node)) {
			full := member
			if name != "" {
				full = name + "[" + member + "]"
			}
			flattenParam(full, node[member], add)
		}
		if len(node) == 0 {
			add(name, "{}")
		}
	case []any:
		for _, entry := range node {
			flattenParam(name, entry, add)
		}
		if len(node) == 0 {
			add(name, "[]")
		}
	case nil:
		add(name, "null")
	default:
		add(name, fmt.Sprint(node))
	}
}

// paramZero is the zero of one input and the texts a request carries it as.
type paramZero struct {
	value any
	texts []string
}

// zeroOf returns the zero of a schema's type.
func zeroOf(schema map[string]any) paramZero {
	switch schemaTypeName(schema) {
	case "boolean":
		return paramZero{false, []string{"false"}}
	case "integer", "number":
		return paramZero{0, []string{"0"}}
	case "array":
		return paramZero{[]any{}, []string{"[]", ""}}
	case "object":
		return paramZero{map[string]any{}, []string{"{}"}}
	}
	return paramZero{"", []string{""}}
}

// is reports whether a param's text is the zero, or the null that GitLab
// reads as a value given and empty.
func (z paramZero) is(text string) bool {
	return text == "null" || slices.Contains(z.texts, text)
}

// outsideEnum reports whether the input lists its values and the zero is not
// one of them.
func (z paramZero) outsideEnum(schema map[string]any) bool {
	members, closed := enumMembers(schema["enum"])
	return closed && !slices.ContainsFunc(members, func(member any) bool { return fmt.Sprint(member) == fmt.Sprint(z.value) })
}

// presenceField is one optional input, or optional member of one, and its
// schema.
type presenceField struct {
	path   []string
	schema map[string]any
}

// presenceDepth is how many objects deep the gate drives a member. Nothing in
// the catalog nests an input deeper.
const presenceDepth = 4

// presenceFields lists the optional inputs of a schema and the optional
// members of the objects below it, and of the entries of its lists.
func presenceFields(schema map[string]any, prefix []string) []presenceField {
	if len(prefix) == presenceDepth {
		return nil
	}
	properties := asMap(schema["properties"])
	required := schemaNames(schema["required"])
	var fields []presenceField
	for _, name := range slices.Sorted(maps.Keys(properties)) {
		property := asMap(properties[name])
		path := append(slices.Clone(prefix), name)
		if !slices.Contains(required, name) && schemaTypeName(property) != "" {
			fields = append(fields, presenceField{path: path, schema: property})
		}
		fields = append(fields, presenceFields(entrySchema(property), path)...)
	}
	return fields
}

// entrySchema is the schema of a list's entries, and any other schema as it
// is.
func entrySchema(schema map[string]any) map[string]any {
	if schemaTypeName(schema) == "array" {
		return asMap(schema["items"])
	}
	return schema
}

// presenceTexts are the texts the probe fills a text with, the next when a
// handler sends nothing with the one before: a word that is also a file, a
// folder, a date, a moment, an address, a color, a commit, a digest, a UUID
// and a file's content.
var presenceTexts = []string{
	probedFile, probedFolder, "2026-12-01", "2026-12-04T10:00:00Z", "https://example.com/x", "#336699",
	strings.Repeat("a", 40), strings.Repeat("a", 64), "0b9f3f0e-5a53-4a8a-9c5e-0d0f5c1c2b3a", "eA==",
}

// presenceValues are the values the probe sets an input to until one moves a
// param. The first and the last of an enumeration are both tried, since the
// value a handler sends unasked can be one of them.
func presenceValues(schema map[string]any, text string) []any {
	if members, closed := enumMembers(schema["enum"]); closed && len(members) > 0 {
		return []any{members[0], members[len(members)-1]}
	}
	kind, items := schemaTypeName(schema), asMap(schema["items"])
	if kind != "string" && kind != "array" && kind != "object" {
		return []any{clearingFill(schema, text)}
	}
	var values []any
	for _, each := range append([]string{text}, presenceTexts...) {
		switch {
		case kind == "object":
			values = append(values, objectFills(schema, each)...)
		case kind == "array" && schemaTypeName(items) == "object":
			for _, entry := range objectFills(items, each) {
				values = append(values, []any{entry})
			}
		default:
			values = append(values, clearingFill(schema, each))
		}
	}
	return values
}

// objectFills are the objects the probe tries for a schema: its required
// members alone when it has any, every member, and the required ones beside
// each optional one, for an object that takes one of several.
func objectFills(schema map[string]any, text string) []any {
	properties := asMap(schema["properties"])
	required := asMap(clearingFill(schema, text))
	every := maps.Clone(required)
	var fills, beside []any
	for _, name := range slices.Sorted(maps.Keys(properties)) {
		if _, given := required[name]; given {
			continue
		}
		every[name] = clearingFill(asMap(properties[name]), text)
		one := maps.Clone(required)
		one[name] = every[name]
		beside = append(beside, one)
	}
	if len(required) > 0 {
		fills = append(fills, required)
	}
	if len(every) == 0 {
		every["key"] = text
	}
	return append(append(fills, every), beside...)
}

// probedBase is a set of params a call of an action reaches GitLab with, and
// the text it fills texts with.
type probedBase struct {
	params map[string]any
	text   string
}

// gives reports whether the base gives an input.
func (b probedBase) gives(name string) bool {
	_, given := b.params[name]
	return given
}

// reachingBases returns up to two sets of params the action sends a request
// with, so that an input one has to give can be left out of the other: the
// required inputs with the first or the second of any alternatives, and when
// neither is enough, beside one optional input more. With none, it returns
// what the last call answered.
func (p *clearingProbe) reachingBases(t *testing.T, route toolutil.ActionRoute) (bases []probedBase, refusal error) {
	t.Helper()
	properties := asMap(route.InputSchema["properties"])
	try := func(base probedBase) {
		requests, err := p.call(t, route.Handler, base.params)
		if len(requests) > 0 {
			bases = append(bases, base)
		} else {
			refusal = err
		}
	}
	for _, text := range presenceTexts {
		for _, base := range alternativeBases(route.InputSchema, text) {
			try(base)
		}
		if len(bases) > 0 {
			return bases, nil
		}
	}
	for _, text := range presenceTexts {
		base := alternativeBases(route.InputSchema, text)[0]
		for _, name := range slices.Sorted(maps.Keys(properties)) {
			if base.gives(name) || len(bases) == 2 {
				continue
			}
			with := maps.Clone(base.params)
			with[name] = presenceValues(asMap(properties[name]), text)[0]
			try(probedBase{params: with, text: text})
		}
		if len(bases) > 0 {
			return bases, nil
		}
	}
	return nil, refusal
}

// alternativeBases fills the required inputs of a schema beside the first
// branch of its alternatives, and beside the second when there is one.
func alternativeBases(schema map[string]any, text string) []probedBase {
	properties := asMap(schema["properties"])
	fill := func(branch int) probedBase {
		names := schemaNames(schema["required"])
		for _, keyword := range []string{"anyOf", "oneOf"} {
			if branches, _ := schema[keyword].([]any); len(branches) > 0 {
				names = append(names, schemaNames(asMap(branches[min(branch, len(branches)-1)])["required"])...)
			}
		}
		base := probedBase{params: map[string]any{}, text: text}
		for _, name := range names {
			base.params[name] = clearingFill(asMap(properties[name]), text)
		}
		return base
	}
	bases := []probedBase{fill(0)}
	if second := fill(1); !maps.EqualFunc(bases[0].params, second.params, func(_, _ any) bool { return true }) {
		bases = append(bases, second)
	}
	return bases
}

// placeParam returns the params of base with value at path, or with nothing
// there when it is not given. A member's object, or the one entry of its
// list, is the base's own when it gives one and otherwise holds its required
// members.
func placeParam(schema map[string]any, base probedBase, path []string, value any, given bool) map[string]any {
	params := maps.Clone(base.params)
	name := path[0]
	if len(path) == 1 {
		delete(params, name)
		if given {
			params[name] = value
		}
		return params
	}
	property := asMap(asMap(schema["properties"])[name])
	entry := entrySchema(property)
	held := params[name]
	if entries, isList := held.([]any); isList && len(entries) > 0 {
		held = entries[0]
	}
	members, _ := held.(map[string]any)
	if members == nil {
		members = asMap(clearingFill(entry, base.text))
	}
	members = placeParam(entry, probedBase{params: members, text: base.text}, path[1:], value, given)
	params[name] = members
	if schemaTypeName(property) == "array" {
		params[name] = []any{members}
	}
	return params
}

// givenAt returns the value the params give at path, read in the first entry
// of a list, and whether they give one.
func givenAt(params map[string]any, path []string) (any, bool) {
	value, given := params[path[0]]
	if len(path) == 1 || !given {
		return value, given
	}
	if entries, isList := value.([]any); isList && len(entries) > 0 {
		value = entries[0]
	}
	return givenAt(asMap(value), path[1:])
}

// nearbyBases are the bases one step away from those an action's other inputs
// are driven on, for an input the handler refuses there: without one of the
// optional inputs the base gives, which the two may exclude, or with one more,
// which it may need. A member's step can also be in any of the objects that
// hold it.
func nearbyBases(schema map[string]any, bases []probedBase, path []string) []probedBase {
	nearby := slices.Clone(bases)
	for _, base := range bases {
		held := schema
		for depth := range path {
			properties, required := asMap(held["properties"]), schemaNames(held["required"])
			for _, name := range slices.Sorted(maps.Keys(properties)) {
				if name == path[depth] || slices.Contains(required, name) {
					continue
				}
				beside := append(slices.Clone(path[:depth]), name)
				_, given := givenAt(base.params, beside)
				params := placeParam(schema, base, beside, presenceValues(asMap(properties[name]), base.text)[0], !given)
				nearby = append(nearby, probedBase{params: params, text: base.text})
			}
			held = entrySchema(asMap(properties[path[depth]]))
		}
	}
	return nearby
}

// liveParams are the routes of the live record by verb, each with the params
// it declares.
type liveParams map[string][]liveRoute

// liveRoute is one spelling of one route of the live record.
type liveRoute struct {
	segments []string
	params   map[string]liveParam
}

// liveParam is what the live record says of a param's values.
type liveParam struct {
	Default    string   `json:"default"`
	Values     []string `json:"values"`
	ValuesRule string   `json:"values_rule"`
}

// optionalSegments is an optional group of a Grape path, as in :id/(-/)epics.
var optionalSegments = regexp.MustCompile(`\(([^()]*)\)`)

// readLiveParams reads the routes of the live record. The record's own reader
// is cmd/internal/apilive, which this package cannot import.
func readLiveParams(t *testing.T) liveParams {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "development", "gitlab-api-live.json"))
	if err != nil {
		t.Fatalf("read the live record: %v", err)
	}
	var record struct {
		Routes []struct {
			Method string               `json:"method"`
			Path   string               `json:"path"`
			Params map[string]liveParam `json:"params"`
		} `json:"routes"`
	}
	if err = json.Unmarshal(raw, &record); err != nil {
		t.Fatalf("decode the live record: %v", err)
	}
	live := liveParams{}
	for _, route := range record.Routes {
		path, mounted := strings.CutPrefix(route.Path, "/api/:version/")
		if !mounted {
			continue
		}
		for _, spelling := range slices.Compact([]string{
			optionalSegments.ReplaceAllString(path, "$1"), optionalSegments.ReplaceAllString(path, ""),
		}) {
			live[route.Method] = append(live[route.Method], liveRoute{segments: strings.Split(spelling, "/"), params: route.Params})
		}
	}
	if len(live) == 0 {
		t.Fatal("the live record lists no route")
	}
	return live
}

// TestHookEventList_StatusDescription_OffersOnlyWhatGitLabTakes holds the
// description of the one param of a hook's events that publishes no enum to
// the values the live record declares for it: every status and category it
// offers is one of them, and the status it says GitLab refuses is none. It
// used to offer every code from 100 to 511, and GitLab refuses the gaps of
// that range with 400.
func TestHookEventList_StatusDescription_OffersOnlyWhatGitLabTakes(t *testing.T) {
	live := readLiveParams(t)
	routes := map[string]string{
		"project.hook_event_list": "/api/v4/projects/1/hooks/1/events",
		"group.hook_event_list":   "/api/v4/groups/1/hooks/1/events",
	}
	words := regexp.MustCompile(`\b(?:\d{3}|[a-z]+_failure|successful)\b`)
	for _, action := range mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate}).Actions() {
		path, held := routes[string(action.ID)]
		if !held {
			continue
		}
		delete(routes, string(action.ID))
		t.Run(string(action.ID), func(t *testing.T) {
			status := asMap(asMap(action.Route.InputSchema["properties"])["status"])
			description, _ := status["description"].(string)
			values := live.route(http.MethodGet, path)["status"].Values
			named := words.FindAllString(description, -1)
			if len(named) != 7 || len(values) == 0 {
				t.Fatalf("the description names %q and GitLab declares %d values, want three statuses, the one refused and three categories", named, len(values))
			}
			for _, value := range named {
				if refused := value == "299"; slices.Contains(values, value) == refused {
					t.Errorf("the description says GitLab refuses %s: %t, and its values are %v", value, refused, values)
				}
			}
			if !strings.Contains(description, "it refuses any other, such as 299") {
				t.Errorf("description = %q, want it to say the rest is refused", description)
			}
		})
	}
	if len(routes) > 0 {
		t.Errorf("the catalog has no %v", slices.Sorted(maps.Keys(routes)))
	}
}

// defaultBesides returns the default the live record declares for a param
// sent, when it is not the zero and GitLab does not refuse the zero by the
// values it declares.
func (l liveParams) defaultBesides(param sentParam, zero paramZero) (string, bool) {
	declared := l.route(param.method, param.path)[param.name]
	fallback := strings.Trim(declared.Default, `"`)
	if declared.Default == "" || zero.is(fallback) || declared.refuses(zero) {
		return "", false
	}
	return declared.Default, true
}

// route returns the params of the route a request's path is: the one with the
// most literal segments among those it meets.
func (l liveParams) route(method, path string) map[string]liveParam {
	requested := strings.Split(strings.TrimPrefix(path, "/api/v4/"), "/")
	var params map[string]liveParam
	best := -1
	for _, route := range l[method] {
		if literals := route.literals(requested); literals > best {
			best, params = literals, route.params
		}
	}
	return params
}

// literals counts the literal segments a route shares with a requested path,
// or answers -1 when the path is not the route's.
func (r liveRoute) literals(requested []string) int {
	splat := strings.HasPrefix(r.segments[len(r.segments)-1], "*")
	if len(r.segments) != len(requested) && (!splat || len(requested) < len(r.segments)) {
		return -1
	}
	count := 0
	for index, segment := range r.segments {
		switch {
		case strings.HasPrefix(segment, ":"), strings.HasPrefix(segment, "*"):
		case segment == requested[index]:
			count++
		default:
			return -1
		}
	}
	return count
}

// refuses reports whether the values GitLab declares for the param leave the
// zero out: a list that does not name it, or a range that starts above it.
func (p liveParam) refuses(zero paramZero) bool {
	if _, isList := zero.value.([]any); isList {
		return false
	}
	if len(p.Values) > 0 {
		return !slices.ContainsFunc(p.Values, zero.is)
	}
	low, _, isRange := strings.Cut(p.ValuesRule, "..")
	start, err := strconv.ParseFloat(low, 64)
	return isRange && err == nil && start > 0 && slices.Contains(zero.texts, "0")
}

// camelCase spells a snake-case member name the way a GraphQL input does.
func camelCase(name string) string {
	words := strings.Split(name, "_")
	for index := 1; index < len(words); index++ {
		if words[index] != "" {
			words[index] = strings.ToUpper(words[index][:1]) + words[index][1:]
		}
	}
	return strings.Join(words, "")
}
