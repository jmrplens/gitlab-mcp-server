// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go covers what the specs declare by hand: the limits their
// input schemas publish beyond what the Go types say, and the GitLab release
// their usage names.
package securityfindings

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// schemaAt follows path below the properties of an action's served input
// schema and returns what it finds, or nil.
func schemaAt(t *testing.T, action, property string, path ...string) any {
	t.Helper()
	var node any = servedActionProperty(t, action, property)
	for _, key := range path {
		object, ok := node.(map[string]any)
		if !ok {
			return nil
		}
		node = object[key]
	}
	return node
}

// TestActionSpecs_DeclaredLimits_AreServed verifies every limit the input
// schemas state besides a type and an enum, each of which the handler refuses
// a value by, so that a caller reads it before asking.
func TestActionSpecs_DeclaredLimits_AreServed(t *testing.T) {
	for _, tc := range []struct {
		action, property string
		path             []string
		want             any
	}{
		{"state_confirm", "comment", []string{"maxLength"}, 50_000},
		{"state_dismiss", "comment", []string{"maxLength"}, 50_000},
		{"state_resolve", "comment", []string{"maxLength"}, 50_000},
		{"state_revert", "comment", []string{"maxLength"}, 50_000},
		{"remediation_schedule", "updates", []string{"minItems"}, 1},
		{"remediation_schedule", "updates", []string{"maxItems"}, 1000},
		{"remediation_schedule", "updates", []string{"items", "properties", "due_date", "format"}, "date"},
		{
			"remediation_schedule", "updates",
			[]string{"items", "properties", "finding_uuid", "pattern"},
			"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$",
		},
	} {
		name := tc.action + " " + tc.property + " " + strings.Join(tc.path, ".")
		t.Run(name, func(t *testing.T) {
			// The schema holds its numbers as JSON does, so the two are
			// compared as they are written.
			if got := schemaAt(t, tc.action, tc.property, tc.path...); fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("the schema publishes %v, want %v", got, tc.want)
			}
		})
	}
}

// releaseNamed finds each GitLab release a text names.
var releaseNamed = regexp.MustCompile(`GitLab (\d+\.\d+)`)

// releasesIn returns the GitLab releases text names, in order.
func releasesIn(text string) []string {
	var releases []string
	for _, match := range releaseNamed.FindAllStringSubmatch(text, -1) {
		releases = append(releases, match[1])
	}
	return releases
}

// TestActionSpecs_List_SaysWhichActionTellsACutList verifies that the usage of
// the list says its severity changes and issue links stop at 100 with nothing
// in the answer telling so, and names the action that tells.
func TestActionSpecs_List_SaysWhichActionTellsACutList(t *testing.T) {
	const want = "Each finding carries at most 100 severity_overrides and 100 issue_links, and nothing in the list says that it has more: security_finding.get does."
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, http.NewServeMux())) {
		if spec.IndividualTool.Name != "gitlab_list_security_findings" {
			continue
		}
		if !strings.Contains(spec.Usage, want) {
			t.Errorf("usage = %q, want %q in it", spec.Usage, want)
		}
		return
	}
	t.Error("no spec of the list")
}

// TestActionSpecs_WritesNeedingANewerGitLab_SayWhichInUsage verifies that the
// usage of every write names the release its mutation needs and no other, the
// same one its refusal by an older GitLab names, and that a write every
// supported release has names none in either.
func TestActionSpecs_WritesNeedingANewerGitLab_SayWhichInUsage(t *testing.T) {
	specs := ActionSpecs(testutil.NewTestClient(t, http.NewServeMux()))
	for _, write := range writes() {
		t.Run(write.op.name, func(t *testing.T) {
			at := slices.IndexFunc(specs, func(spec toolutil.ActionSpec) bool {
				return "security_finding_"+spec.Name == write.op.name
			})
			if at < 0 {
				t.Fatalf("no action is reported as %s", write.op.name)
			}
			var want []string
			if write.older != "" {
				want = []string{write.older}
			}
			if got := releasesIn(specs[at].Usage); !slices.Equal(got, want) {
				t.Errorf("the usage names the releases %v, want %v: %s", got, want, specs[at].Usage)
			}
			if got := releasesIn(write.op.older); !slices.Equal(got, want) {
				t.Errorf("the refusal by an older GitLab names the releases %v, want %v: %s", got, want, write.op.older)
			}
		})
	}
}

// unspacedSentence is the end of a sentence that the next one follows with no
// space, which two texts joined in a spec leave behind. An action ID continues
// in lower case and a release in digits, so neither matches.
var unspacedSentence = regexp.MustCompile(`[a-z)]\.[A-Z]`)

// TestActionSpecs_ServedTexts_KeepTheirSentencesApart verifies that no text a
// spec joins from several runs two sentences together.
func TestActionSpecs_ServedTexts_KeepTheirSentencesApart(t *testing.T) {
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, http.NewServeMux())) {
		for _, served := range []struct{ name, text string }{
			{"usage", spec.Usage},
			{"description", spec.IndividualTool.Description},
		} {
			t.Run(spec.Name+" "+served.name, func(t *testing.T) {
				if joined := unspacedSentence.FindString(served.text); joined != "" {
					t.Errorf("%q runs two sentences together in %q", joined, served.text)
				}
			})
		}
	}
}
