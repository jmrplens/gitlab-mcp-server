// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
)

// TestCatalogGroupIcons_EveryGroupTheCatalogBuilds_HasAnEntry holds the icon
// map to the groups the catalog actually serves, in both directions.
//
// A group the map does not name is not refused: catalogGroupIcons hands it
// IconServer, which is also the icon of gitlab_execute_action on the dynamic
// surface, so the meta-tool and every individual tool of that group are drawn
// as the server rather than as their domain and nothing reports it. That is
// how gitlab_achievement shipped. The catalog is built at every tier on a
// self-managed instance and on GitLab.com, because the set of groups differs
// between them (gitlab_orbit holds different actions on each class at Premium
// and above, and the paid groups exist only above Free), and each group is held to carry the
// map's entry rather than merely to have one, so a group whose icon came from
// anywhere else fails too.
//
// The reverse direction keeps the map from carrying a name no build serves:
// an entry left behind by a renamed group draws nothing, and the renamed group
// itself would be back on the fallback.
//
// All six catalogs are built, and the set of groups they serve collected,
// before any subtest runs, so that neither direction depends on which sibling
// subtests ran: an entry subtest selected on its own with -run reads the whole
// served set rather than an empty one.
func TestCatalogGroupIcons_EveryGroupTheCatalogBuilds_HasAnEntry(t *testing.T) {
	builds := catalogBuildsAtEveryTier(t)
	served := make(map[string]bool)
	for _, build := range builds {
		for _, group := range build.groups {
			served[group.ToolName] = true
		}
	}

	for _, build := range builds {
		t.Run(build.name, func(t *testing.T) {
			if len(build.groups) == 0 {
				t.Fatal("the catalog built no group, so there is nothing to hold the icon map to")
			}
			for _, group := range build.groups {
				t.Run(group.ToolName, func(t *testing.T) {
					want, ok := catalogGroupIconsByToolName[group.ToolName]
					if !ok {
						t.Fatalf("%s has no entry in catalogGroupIconsByToolName, so it and its individual tools are served IconServer, the icon of gitlab_execute_action", group.ToolName)
					}
					assertSameIcons(t, group.Icons, want)
				})
			}
		})
	}

	for toolName := range catalogGroupIconsByToolName {
		t.Run("entry "+toolName, func(t *testing.T) {
			if !served[toolName] {
				t.Errorf("catalogGroupIconsByToolName names %s, which no tier of either instance builds", toolName)
			}
		})
	}
}

// catalogBuild is one catalog the server can build, named by the instance and
// tier it was built for, with the groups it serves.
type catalogBuild struct {
	name   string
	groups []actioncatalog.Group
}

// catalogBuildsAtEveryTier builds the catalog at Free, Premium and Ultimate on
// a self-managed instance and on GitLab.com, the six builds whose sets of
// groups differ, and fails the calling test when one cannot be built, since
// nothing about the groups can be judged without it.
func catalogBuildsAtEveryTier(t *testing.T) []catalogBuild {
	t.Helper()
	instances := []struct {
		name   string
		client *gitlabclient.Client
	}{
		{name: "self-managed"},
		{name: "gitlab.com", client: newGitLabDotComClient(t)},
	}
	builds := make([]catalogBuild, 0, len(instances)*3)
	for _, instance := range instances {
		for _, tier := range []edition.Tier{edition.Free, edition.Premium, edition.Ultimate} {
			catalog := mustBuildActionCatalog(t, instance.client, ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise})
			builds = append(builds, catalogBuild{name: instance.name + "_" + tier.String(), groups: catalog.Groups()})
		}
	}
	return builds
}

// TestLoadCatalogMetaToolDescriptions_SkipsIncompleteSnapshots verifies meta
// tool description loading ignores snapshot rows without names or descriptions.
//
// The test temporarily replaces the embedded snapshot JSON and expects only the
// complete gitlab_project entry to be returned, preserving robust catalog startup
// when generated snapshot rows are incomplete.
func TestLoadCatalogMetaToolDescriptions_SkipsIncompleteSnapshots(t *testing.T) {
	original := metaToolSnapshotJSON
	t.Cleanup(func() { metaToolSnapshotJSON = original })

	metaToolSnapshotJSON = []byte(`[
		{"name":"gitlab_project","description":"Project tools"},
		{"name":"","description":"missing name"},
		{"name":"gitlab_issue","description":""}
	]`)

	descriptions := loadCatalogMetaToolDescriptions()
	if len(descriptions) != 1 {
		t.Fatalf("descriptions length = %d, want 1", len(descriptions))
	}
	if descriptions["gitlab_project"] != "Project tools" {
		t.Fatalf("gitlab_project description = %q", descriptions["gitlab_project"])
	}
}

// TestLoadCatalogIndividualToolDescriptions_SkipsIncompleteSnapshots verifies
// individual tool description loading ignores incomplete snapshot rows.
//
// The test replaces the embedded individual snapshot with one complete entry and
// two incomplete entries. The loader should return only gitlab_get_project with
// its stored description.
func TestLoadCatalogIndividualToolDescriptions_SkipsIncompleteSnapshots(t *testing.T) {
	original := individualToolSnapshotJSON
	t.Cleanup(func() { individualToolSnapshotJSON = original })

	individualToolSnapshotJSON = []byte(`[
		{"name":"gitlab_get_project","description":"Get project"},
		{"name":"","description":"missing name"},
		{"name":"gitlab_list_projects","description":""}
	]`)

	descriptions := loadCatalogIndividualToolDescriptions()
	if len(descriptions) != 1 {
		t.Fatalf("descriptions length = %d, want 1", len(descriptions))
	}
	if descriptions["gitlab_get_project"] != "Get project" {
		t.Fatalf("gitlab_get_project description = %q", descriptions["gitlab_get_project"])
	}
}

// TestCatalogGroupDescription_StripsStoredMetaPrefix verifies generated meta
// descriptions do not duplicate the runtime action-envelope preamble.
//
// The stored description includes the usage and schema prefix already added at
// runtime. The expected result keeps only the base domain description so tool
// help remains concise and avoids repeated instructions.
func TestCatalogGroupDescription_StripsStoredMetaPrefix(t *testing.T) {
	original := catalogMetaToolDescriptions
	t.Cleanup(func() { catalogMetaToolDescriptions = original })

	catalogMetaToolDescriptions = map[string]string{
		"gitlab_widget": "Use {\"action\":\"archive\",\"params\":{...}}. The only top-level keys are action and params.\nAction params schema: gitlab://tools/gitlab_widget.<action>.\n\nDetailed widget actions.",
	}

	if got := catalogGroupDescription("gitlab_widget"); got != "Detailed widget actions." {
		t.Fatalf("catalogGroupDescription() = %q, want stored base description", got)
	}
}

// TestCatalogGroupDescription_FallsBackWhenNothingIsLeftToUse covers the three
// ways the curated snapshot answers nothing usable, all of which must end at the
// derived sentence rather than at a description that is empty or is the runtime
// preamble a client has already been told.
//
// The preamble says how to call a meta-tool and where its per-action schema
// lives. Serving it as the group's own description would spend a client's
// context repeating the instructions the tool's schema already carries, and
// serving the empty string would leave the domain unexplained, so a snapshot row
// that is only the preamble, one that carries no preamble to remove, and a name
// with no row at all are all worth the derived sentence instead.
func TestCatalogGroupDescription_FallsBackWhenNothingIsLeftToUse(t *testing.T) {
	original := catalogMetaToolDescriptions
	t.Cleanup(func() { catalogMetaToolDescriptions = original })

	const preamble = "Use {\"action\":\"archive\",\"params\":{...}}. The only top-level keys are action and params.\nAction params schema: gitlab://tools/gitlab_widget.<action>."
	catalogMetaToolDescriptions = map[string]string{
		"gitlab_widget":       preamble,
		"gitlab_other_widget": "Widget actions with no runtime preamble in front of them.",
		"gitlab_blank_widget": "   ",
	}

	cases := []struct {
		name     string
		toolName string
		want     string
	}{
		{name: "a row that is only the runtime preamble", toolName: "gitlab_widget", want: "GitLab widget actions."},
		{name: "a row with no preamble to strip", toolName: "gitlab_other_widget", want: "GitLab other widget actions."},
		// The one row that makes the emptiness check decide: a description of
		// nothing but spaces is too short for the prefix stripper to touch, so
		// it comes back unchanged and only the trimmed test tells it from prose.
		{name: "a row that is blank rather than absent", toolName: "gitlab_blank_widget", want: "GitLab blank widget actions."},
		{name: "a tool name the snapshot does not carry", toolName: "gitlab_absent_widget", want: "GitLab absent widget actions."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := catalogGroupDescription(tc.toolName); got != tc.want {
				t.Errorf("catalogGroupDescription(%q) = %q, want the derived sentence %q", tc.toolName, got, tc.want)
			}
		})
	}
}

// TestLoadCatalogToolDescriptions_PanicOnInvalidJSON verifies embedded catalog
// description snapshots fail fast when their JSON is invalid.
//
// The meta and individual subtests temporarily corrupt their snapshot bytes and
// expect the loader to panic, making generated-data corruption visible during
// tests instead of silently omitting descriptions.
func TestLoadCatalogToolDescriptions_PanicOnInvalidJSON(t *testing.T) {
	t.Run("meta", func(t *testing.T) {
		original := metaToolSnapshotJSON
		t.Cleanup(func() { metaToolSnapshotJSON = original })
		metaToolSnapshotJSON = []byte(`{`)
		assertPanics(t, func() { _ = loadCatalogMetaToolDescriptions() })
	})

	t.Run("individual", func(t *testing.T) {
		original := individualToolSnapshotJSON
		t.Cleanup(func() { individualToolSnapshotJSON = original })
		individualToolSnapshotJSON = []byte(`{`)
		assertPanics(t, func() { _ = loadCatalogIndividualToolDescriptions() })
	})
}

// TestCatalogGroupDescription_MRChangesPagination_StatesReturnAndParameters verifies the curated offset contract and accepted parameter summary.
func TestCatalogGroupDescription_MRChangesPagination_StatesReturnAndParameters(t *testing.T) {
	description := catalogGroupDescription("gitlab_mr_review")
	for _, want := range []string{
		"truncated_files, pagination: {has_more, next_page, ...}",
		"next_page as page for offset pagination",
		"Use per_page: 100",
		"changes_get: page, per_page, unidiff",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(description, want) {
				t.Errorf("MR review description lacks %q", want)
			}
		})
	}
	for line := range strings.SplitSeq(description, "\n") {
		if strings.HasPrefix(line, "- changes_get:") && strings.Contains(strings.ToLower(line), "keyset") {
			t.Errorf("MR changes description advertises keyset: %s", line)
		}
	}
	if strings.Contains(description, "- changes_get.page_token") {
		t.Error("MR changes parameter guidance advertises page_token")
	}
}

// TestCatalogGroupDescription_MRReviewPosition_SaysWhatEachTypeNeeds verifies
// that the curated description of gitlab_mr_review says what a position
// needs by its position_type, in the hint of a 400 and in the position object
// it lists. Both were written for a text position alone: the hint asked every
// position for a line, which an image or file position does not carry, and
// asked for new_line or old_line where an unchanged line needs both
// (Gitlab::Diff::File#line_for_position), and the object listed none of
// position_type, width, height, x and y. The hint then asked every text
// position for both paths, which the check before the write asks only of a
// text position on a file the diff renames and of a file position, a text or
// image position on any other file being taken with one. The hint now
// repeats the one the handlers of mr_review.discussion_create and
// mr_review.draft_note_create return.
func TestCatalogGroupDescription_MRReviewPosition_SaysWhatEachTypeNeeds(t *testing.T) {
	description := catalogGroupDescription("gitlab_mr_review")
	for _, want := range []string{
		"400 invalid params (hint: position requires base_sha + start_sha + head_sha and the file's path (send old_path + new_path), " +
			"and by position_type: text its line (new_line for an added line, old_line for a removed one, both for an unchanged one) " +
			"and both paths on a renamed file, image width + height + x + y, file old_path + new_path)",
		"position object: {base_sha, start_sha, head_sha, old_path, new_path, position_type (text by default, image or file), " +
			"new_line (added line), old_line (removed line), both lines for an unchanged line, width, height, x, y in whole pixels for an image}",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(description, want) {
				t.Errorf("MR review description lacks %q", want)
			}
		})
	}
	for _, stale := range []string{"new_path/old_path + new_line/old_line", "text old_path + new_path"} {
		t.Run(stale, func(t *testing.T) {
			if strings.Contains(description, stale) {
				t.Errorf("MR review description still asks %q", stale)
			}
		})
	}
}

func assertPanics(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	fn()
}
