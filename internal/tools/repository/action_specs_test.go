// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go holds the changelog actions' input schemas to the
// semantic version GitLab requires of a release's version, and the sha
// guidance of the blob and archive actions to what their routes take.
package repository

import (
	"regexp"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestActionSpecs_TreePagination_OffersWhatTheTreeTakes holds the tree to the
// methods its route takes, none for a whole recursive tree among them, and to
// offset, the earlier name of legacy, which the handler sends as legacy
// because GitLab answers it with 400.
func TestActionSpecs_TreePagination_OffersWhatTheTreeTakes(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(nil) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{"tree.pagination": {"legacy", "keyset", "none", "offset"}})
}

// TestActionSpecs_ChangelogVersion_IsHeldToTheSemanticVersionGitLabRequires
// verifies that the two changelog actions, and no other, publish version with
// semanticVersionPattern, so a model knows the form and find's example sends
// one where it wrote "value", which GitLab answered with 400 (issue 1272).
//
// The pattern is then held to GitLab's own rule: both routes declare version
// with Gitlab::Regex.unbounded_semver_regex, which Grape matches anywhere in
// the value. Every value below was put to that regular expression, loaded
// from GitLab's source, the way Grape's RegexpValidator puts it, and the
// pattern answers each one as GitLab does: a leading v, a prerelease, a build,
// a fourth number and a prefix are all taken, since the core is found inside
// them, and a value with two numbers or a leading zero on the minor one is
// refused.
func TestActionSpecs_ChangelogVersion_IsHeldToTheSemanticVersionGitLabRequires(t *testing.T) {
	for _, spec := range ActionSpecs(nil) {
		t.Run(spec.Name, func(t *testing.T) {
			properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
			version, has := properties["version"].(map[string]any)
			want := spec.Name == "changelog_add" || spec.Name == "changelog_generate"
			if has != want {
				t.Fatalf("%s has a version property: %t, want %t", spec.Name, has, want)
			}
			if has && version["pattern"] != semanticVersionPattern {
				t.Errorf("%s version pattern = %v, want semanticVersionPattern", spec.Name, version["pattern"])
			}
		})
	}

	pattern := regexp.MustCompile(semanticVersionPattern)
	cases := []struct {
		value string
		want  bool
	}{
		{value: "1.0.0", want: true},
		{value: "0.0.0", want: true},
		{value: "v1.2.3", want: true},
		{value: "1.0.0-rc.1+build.5", want: true},
		{value: "2.0.0-alpha", want: true},
		{value: "release-10.20.30", want: true},
		{value: "1.2.3.4", want: true},
		{value: "01.2.3", want: true},
		{value: "1.0.01", want: true},
		{value: "value", want: false},
		{value: "1.0", want: false},
		{value: "v1", want: false},
		{value: "1.02.3", want: false},
		{value: "1..0.0", want: false},
		{value: "1.0.x", want: false},
		{value: "", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.value, func(t *testing.T) {
			if got := pattern.MatchString(tc.value); got != tc.want {
				t.Errorf("semanticVersionPattern matches %q = %t, want %t", tc.value, got, tc.want)
			}
		})
	}
}

// TestActionSpecs_SHAGuidance_NamesWhatEachRouteTakes verifies that every
// repository action taking sha declares its own guidance for it, since none
// of them takes only the full commit SHA the catalog's default asks for: GitLab
// archives whatever ref the archive routes are given (lib/api/repositories.rb
// sends params[:sha] to send_git_archive as the ref at v19.7.0-ee), and the
// blob routes read a blob object by its id. An action without a declaration
// would be served the default, which tells a model a branch name or a blob id
// is wrong where it is the right value.
func TestActionSpecs_SHAGuidance_NamesWhatEachRouteTakes(t *testing.T) {
	want := map[string]string{
		"archive":          "git_ref",
		"archive_download": "git_ref",
		"blob":             "blob_sha",
		"raw_blob":         "blob_sha",
	}
	seen := map[string]bool{}
	for _, spec := range ActionSpecs(nil) {
		properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
		if _, takesSHA := properties["sha"]; !takesSHA {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			seen[spec.Name] = true
			role, declared := want[spec.Name]
			if !declared {
				t.Fatalf("%s takes sha and this test does not say what it is", spec.Name)
			}
			guidance, ok := spec.ParameterGuidance["sha"]
			if !ok {
				t.Fatalf("%s declares no sha guidance, so it would be served the full commit SHA default", spec.Name)
			}
			if guidance.SemanticRole != role {
				t.Errorf("%s sha SemanticRole = %q, want %q", spec.Name, guidance.SemanticRole, role)
			}
			if guidance.ValueSource == "" {
				t.Errorf("%s sha ValueSource is empty", spec.Name)
			}
		})
	}
	var gone []string
	for name := range want {
		if !seen[name] {
			gone = append(gone, name)
		}
	}
	if len(gone) > 0 {
		t.Errorf("%v no longer take sha; drop them from this test", gone)
	}
}
