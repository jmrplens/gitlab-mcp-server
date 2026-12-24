// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestActionSpecs_Cadence_PublishesTheDaysGitLabTakes holds the days between
// two runs of a cleanup policy to the five its create and its update declare,
// each an integer: AssertInputEnums compares the members as text, and an enum
// of "7" would refuse the 7 a caller sends.
func TestActionSpecs_Cadence_PublishesTheDaysGitLabTakes(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(nil) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	cadence := []string{"1", "7", "14", "30", "90"}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		"cleanup_policy_create.cadence": cadence,
		"cleanup_policy_update.cadence": cadence,
	})
	for _, name := range []string{"cleanup_policy_create", "cleanup_policy_update"} {
		t.Run(name+" as integers", func(t *testing.T) {
			properties, _ := schemas[name]["properties"].(map[string]any)
			property, _ := properties["cadence"].(map[string]any)
			members, _ := property["enum"].([]any)
			if len(members) != len(cadence) {
				t.Fatalf("the enum is %#v, want a list of %d members", property["enum"], len(cadence))
			}
			for _, member := range members {
				if !reflect.ValueOf(member).CanInt() {
					t.Errorf("the enum holds %#v, a %T, want an integer", member, member)
				}
			}
		})
	}
}

// TestActionSpecs_Cadence_ProseNamesEveryDayPublished holds the sentences a
// constant has to spell the days in, the parameter's description and the two
// Usage lines, to the list the schemas and the check read.
func TestActionSpecs_Cadence_ProseNamesEveryDayPublished(t *testing.T) {
	const days = "1, 7, 14, 30 or 90"
	listed := strings.ReplaceAll(toolutil.EnumValuesText(cadenceEnum()), ", 90", " or 90")
	if listed != days {
		t.Fatalf("the cadences are %q, and the prose below says %q", listed, days)
	}
	specs := map[string]toolutil.ActionSpec{}
	for _, spec := range ActionSpecs(nil) {
		specs[spec.Name] = spec
	}
	for _, name := range []string{"cleanup_policy_create", "cleanup_policy_update"} {
		t.Run(name, func(t *testing.T) {
			spec := specs[name]
			properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
			cadence, _ := properties["cadence"].(map[string]any)
			description, _ := cadence["description"].(string)
			if !strings.Contains(description, days) || !strings.Contains(spec.Usage, days) {
				t.Errorf("description %q and usage %q, want both to name %s", description, spec.Usage, days)
			}
		})
	}
}

// TestActionSpecs_EveryAction_IsPremiumAndDescribed asserts that the package
// declares the sixty-one actions, each Premium, owned here, with its
// individual tool, discovery metadata and a classification that fits what
// it sends.
func TestActionSpecs_EveryAction_IsPremiumAndDescribed(t *testing.T) {
	specs := ActionSpecs(nil)
	if len(specs) != 61 {
		t.Fatalf("ActionSpecs() returned %d specs, want 61", len(specs))
	}
	seen := map[string]bool{}
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			if seen[spec.Name] {
				t.Errorf("action %s declared twice", spec.Name)
			}
			seen[spec.Name] = true
			assertDescribed(t, spec)
			assertClassified(t, spec)
		})
	}
}

// assertDescribed holds a spec to its individual tool, its tier and owner,
// and the four kinds of discovery metadata.
func assertDescribed(t *testing.T, spec toolutil.ActionSpec) {
	t.Helper()
	meta, ok := actionMetadata[spec.IndividualTool.Name]
	if !ok {
		t.Fatalf("no metadata for %s", spec.IndividualTool.Name)
	}
	if spec.IndividualTool.Name != "gitlab_virtual_registry_"+spec.Name {
		t.Errorf("individual tool = %s, want gitlab_virtual_registry_%s", spec.IndividualTool.Name, spec.Name)
	}
	if spec.Edition != "premium" || spec.OwnerPackage != "virtualregistry" || !spec.OpenWorld {
		t.Errorf("edition %q, owner %q, open world %t", spec.Edition, spec.OwnerPackage, spec.OpenWorld)
	}
	if meta.usage == "" || len(meta.aliases) < 3 || len(meta.related) == 0 || !strings.Contains(meta.description, "Returns:") ||
		!strings.Contains(meta.description, "See also:") || len(spec.ParameterGuidance) == 0 {
		t.Errorf("discovery metadata incomplete: %+v", meta)
	}
}

// assertClassified holds a spec's destructive and read-only flags to what
// its name says it does, and a destructive one's usage to saying so.
func assertClassified(t *testing.T, spec toolutil.ActionSpec) {
	t.Helper()
	destructive := strings.HasSuffix(spec.Name, "_delete") || strings.HasSuffix(spec.Name, "_purge_cache") || strings.HasSuffix(spec.Name, "_remove")
	if spec.Destructive != destructive {
		t.Errorf("destructive = %t, want %t", spec.Destructive, destructive)
	}
	if destructive && !strings.Contains(spec.Usage, "Destructive") {
		t.Errorf("a destructive action's usage does not say so: %s", spec.Usage)
	}
	read := strings.HasSuffix(spec.Name, "_list") || strings.HasSuffix(spec.Name, "_get") || spec.Name == "maven_upstream_test_stored" || spec.Name == "maven_download"
	if spec.ReadOnly != read {
		t.Errorf("read only = %t, want %t", spec.ReadOnly, read)
	}
}

// TestActionSpecs_ConnectionTests_AreIdempotentWrites asserts that a test
// sent as a POST is a write GitLab refuses a read_api token, and harmless to
// repeat.
func TestActionSpecs_ConnectionTests_AreIdempotentWrites(t *testing.T) {
	for _, spec := range ActionSpecs(nil) {
		if !strings.Contains(spec.Name, "_test") || spec.Name == "maven_upstream_test_stored" {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			if spec.ReadOnly || !spec.Idempotent || spec.Destructive {
				t.Errorf("read only %t, idempotent %t, destructive %t; want an idempotent write", spec.ReadOnly, spec.Idempotent, spec.Destructive)
			}
		})
	}
}

// TestGuidanceFor_UnknownParam_IsLeftOut asserts that only the identifiers
// the guidance table holds are attached.
func TestGuidanceFor_UnknownParam_IsLeftOut(t *testing.T) {
	got := guidanceFor("registry_id", "unknown")
	if len(got) != 1 || got["registry_id"].SemanticRole == "" {
		t.Errorf("guidanceFor() = %v, want the registry guidance alone", got)
	}
}
