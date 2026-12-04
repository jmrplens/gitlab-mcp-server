// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go covers the four specs: two Free reads and two Free
// updates, named domain-first, routed and carrying their metadata.
package workitemchildren

import (
	"strings"
	"testing"
)

// TestActionSpecs_EveryAction_IsFreeRoutedAndDescribed holds the four specs
// to their kind, tier, owner, tool and metadata.
func TestActionSpecs_EveryAction_IsFreeRoutedAndDescribed(t *testing.T) {
	specs := ActionSpecs(nil)
	if len(specs) != len(metadata) {
		t.Fatalf("ActionSpecs() = %d specs, want %d", len(specs), len(metadata))
	}
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			wantRead := strings.HasSuffix(spec.Name, "_list")
			if spec.Route.Handler == nil || spec.ReadOnly != wantRead || spec.Destructive || spec.Edition != "" || spec.OwnerPackage != ownerPackage {
				t.Errorf("spec %s: handler %v, read-only %v, destructive %v, edition %q, owner %q",
					spec.Name, spec.Route.Handler != nil, spec.ReadOnly, spec.Destructive, spec.Edition, spec.OwnerPackage)
			}
			if spec.IndividualTool.Name != "gitlab_issue_"+spec.Name {
				t.Errorf("tool = %q, want gitlab_issue_%s", spec.IndividualTool.Name, spec.Name)
			}
			if !strings.Contains(spec.Usage, "work_item_rest_api") || len(spec.Aliases) < 4 || len(spec.RelatedActions) == 0 {
				t.Errorf("spec %s lacks the flag note, aliases or related actions", spec.Name)
			}
			if d := spec.IndividualTool.Description; !strings.Contains(d, "Returns:") || !strings.Contains(d, "See also:") {
				t.Errorf("description = %q, want Returns: and See also:", d)
			}
		})
	}
}
