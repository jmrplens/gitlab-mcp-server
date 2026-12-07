// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go holds the nineteen specs to their names, their owner,
// their tier (the group resolve alone Premium), the destructive pair, the
// one-of rule of the note edits and the discovery metadata each carries.
package workitemdiscussions

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestActionSpecs_EveryAction_IsDeclaredOnce holds the specs to the nineteen
// spec names with their edition and destructiveness, each owned by this
// package, with a usage naming the flag, aliases, related actions and an
// individual tool describing what it returns.
func TestActionSpecs_EveryAction_IsDeclaredOnce(t *testing.T) {
	type expectation struct {
		edition     string
		destructive bool
	}
	want := map[string]expectation{
		specDiscussionList: {}, specDiscussionGet: {}, specDiscussionCreate: {}, specDiscussionResolve: {},
		specDiscussionNoteList: {}, specDiscussionNoteGet: {}, specDiscussionNoteCreate: {}, specDiscussionNoteUpdate: {},
		specDiscussionNoteDelete:    {destructive: true},
		specNamespaceDiscussionList: {}, specNamespaceDiscussionGet: {}, specNamespaceDiscussionCreate: {},
		specNamespaceDiscussionResolve: {}, specNamespaceDiscussionNoteList: {}, specNamespaceDiscussionNoteGet: {},
		specNamespaceDiscussionNoteCreate: {}, specNamespaceDiscussionNoteUpdate: {},
		specNamespaceDiscussionNoteDelete: {destructive: true},
		specGroupDiscussionResolve:        {edition: "premium"},
	}
	specs := ActionSpecs(nil)
	if len(specs) != len(want) {
		t.Fatalf("ActionSpecs() = %d specs, want %d", len(specs), len(want))
	}
	seen := map[string]bool{}
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			expected, ok := want[spec.Name]
			if !ok || seen[spec.Name] {
				t.Fatalf("spec %q is unexpected or declared twice", spec.Name)
			}
			seen[spec.Name] = true
			if spec.OwnerPackage != "workitemdiscussions" || spec.Edition != expected.edition || spec.Destructive != expected.destructive {
				t.Errorf("owner %q, edition %q, destructive %t; want workitemdiscussions, %q, %t",
					spec.OwnerPackage, spec.Edition, spec.Destructive, expected.edition, expected.destructive)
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

// TestActionSpecs_NoteUpdates_DeclareBodyOrResolved holds both note edits to
// the one-of override their handler enforces.
func TestActionSpecs_NoteUpdates_DeclareBodyOrResolved(t *testing.T) {
	checked := 0
	for _, spec := range ActionSpecs(nil) {
		if spec.Name != specDiscussionNoteUpdate && spec.Name != specNamespaceDiscussionNoteUpdate {
			continue
		}
		checked++
		t.Run(spec.Name, func(t *testing.T) {
			want := []toolutil.InputSchemaOverride{toolutil.SchemaOneOfRequired("body", "resolved")}
			if !reflect.DeepEqual(spec.InputSchemaOverrides, want) {
				t.Errorf("overrides = %#v, want exactly one of body or resolved %#v", spec.InputSchemaOverrides, want)
			}
		})
	}
	if checked != 2 {
		t.Errorf("checked %d note edits, want the project and the namespace one", checked)
	}
}
