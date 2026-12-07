// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go covers the twenty-seven specs: one per list and
// scope, each a read named domain-first, Free or Premium by its scope and
// list, routed, and carrying the discovery metadata that tells it from its
// two twins.
package workitemrelations

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestActionSpecs_EveryListAtEveryScope_IsDescribedAndTiered holds the
// twenty-seven specs to their names, tiers, routes and metadata.
func TestActionSpecs_EveryListAtEveryScope_IsDescribedAndTiered(t *testing.T) {
	specs := ActionSpecs(nil)
	if len(specs) != len(lists)*len(scopes) {
		t.Fatalf("ActionSpecs() = %d specs, want %d", len(specs), len(lists)*len(scopes))
	}
	seen := map[string]bool{}
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			if seen[spec.Name] {
				t.Fatalf("spec %s declared twice", spec.Name)
			}
			seen[spec.Name] = true
			assertSpecIdentity(t, spec)
			assertSpecMetadata(t, spec)
		})
	}
}

// assertSpecIdentity holds a spec to a routed read of this package, to its
// tier and to its individual tool's name.
func assertSpecIdentity(t *testing.T, spec toolutil.ActionSpec) {
	t.Helper()
	if spec.Route.Handler == nil || !spec.ReadOnly || spec.Destructive || spec.OwnerPackage != ownerPackage {
		t.Errorf("spec %s: handler %v, read-only %v, destructive %v, owner %q; want a routed read of %s",
			spec.Name, spec.Route.Handler != nil, spec.ReadOnly, spec.Destructive, spec.OwnerPackage, ownerPackage)
	}
	wantPremium := strings.HasPrefix(spec.Name, scopeGroup) || strings.HasSuffix(spec.Name, stemFeatureFlags)
	if (spec.Edition == editionPremium) != wantPremium || (spec.Edition != "" && spec.Edition != editionPremium) {
		t.Errorf("spec %s edition = %q, want premium %v", spec.Name, spec.Edition, wantPremium)
	}
	if spec.IndividualTool.Name != toolPrefix+spec.Name {
		t.Errorf("tool = %q, want %s%s", spec.IndividualTool.Name, toolPrefix, spec.Name)
	}
}

// assertSpecMetadata holds a spec's usage, description, aliases and related
// actions to what tells it from its twins.
func assertSpecMetadata(t *testing.T, spec toolutil.ActionSpec) {
	t.Helper()
	if !strings.Contains(spec.Usage, "work_item_rest_api") || strings.Contains(spec.Usage, "%s") {
		t.Errorf("usage = %q, want the flag named and the scope filled in", spec.Usage)
	}
	description := spec.IndividualTool.Description
	if !strings.Contains(description, "Returns:") || !strings.Contains(description, "See also: ") || strings.Contains(description, "%s") {
		t.Errorf("description = %q, want Returns:, See also: and the scope filled in", description)
	}
	if len(spec.Aliases) < 4 || len(spec.RelatedActions) != 3 || spec.RelatedActions[2] != actionWorkItemGet {
		t.Fatalf("aliases %v and related %v, want the tool and three phrases, and the two twins and %s",
			spec.Aliases, spec.RelatedActions, actionWorkItemGet)
	}
	for _, twin := range spec.RelatedActions[:2] {
		if !strings.HasPrefix(twin, issueDomain) || strings.TrimPrefix(twin, issueDomain) == spec.Name {
			t.Errorf("related %q is not a twin of %s", twin, spec.Name)
		}
	}
}

// TestActionSpecs_Usage_TellsTheScopesApart holds the three twins of one list
// to three different usages, each naming its scope.
func TestActionSpecs_Usage_TellsTheScopesApart(t *testing.T) {
	for _, l := range lists {
		t.Run(l.stem, func(t *testing.T) {
			usages := map[string]bool{}
			for _, s := range scopes {
				u := usage(l, s)
				if !strings.Contains(u, s.of) {
					t.Errorf("usage %q does not name the scope %q", u, s.of)
				}
				usages[u] = true
			}
			if len(usages) != len(scopes) {
				t.Errorf("the %s twins share a usage", l.stem)
			}
		})
	}
}
