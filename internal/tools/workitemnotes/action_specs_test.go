// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go holds the ten specs to their names, their owner,
// their Free tier, the destructive pair and the discovery metadata each
// carries.
package workitemnotes

import (
	"strings"
	"testing"
)

// TestActionSpecs_EveryAction_IsDeclaredOnce holds the specs to the ten
// spec names, each owned by this package, Free, with an individual tool,
// a usage naming the flag, aliases, related actions and a description, and
// the two deletes destructive.
func TestActionSpecs_EveryAction_IsDeclaredOnce(t *testing.T) {
	specs := ActionSpecs(nil)
	want := map[string]bool{
		specNoteList: false, specNoteGet: false, specNoteCreate: false, specNoteUpdate: false, specNoteDelete: true,
		specNamespaceNoteList: false, specNamespaceNoteGet: false, specNamespaceNoteCreate: false,
		specNamespaceNoteUpdate: false, specNamespaceNoteDelete: true,
	}
	if len(specs) != len(want) {
		t.Fatalf("ActionSpecs() = %d specs, want %d", len(specs), len(want))
	}
	seen := map[string]bool{}
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			destructive, ok := want[spec.Name]
			if !ok || seen[spec.Name] {
				t.Fatalf("spec %q is unexpected or declared twice", spec.Name)
			}
			seen[spec.Name] = true
			if spec.OwnerPackage != "workitemnotes" || spec.Edition != "" {
				t.Errorf("owner %q, edition %q; want workitemnotes and Free", spec.OwnerPackage, spec.Edition)
			}
			if spec.Destructive != destructive {
				t.Errorf("destructive = %t, want %t", spec.Destructive, destructive)
			}
			if !strings.Contains(spec.Usage, "work_item_rest_api") || len(spec.Aliases) < 2 || len(spec.RelatedActions) == 0 {
				t.Errorf("usage %q, %d aliases, %d related; want the flag named and both lists filled", spec.Usage, len(spec.Aliases), len(spec.RelatedActions))
			}
			if tool := spec.IndividualTool; !strings.HasPrefix(tool.Name, "gitlab_issue_") || !strings.Contains(tool.Description, "Returns:") {
				t.Errorf("individual tool %+v, want a gitlab_issue_ name and a description saying what it returns", tool)
			}
		})
	}
}
