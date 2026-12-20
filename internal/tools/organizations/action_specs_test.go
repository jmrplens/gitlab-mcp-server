// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go covers the organization action specs: the name,
// individual tool, edition and safety class each spec declares, the
// discovery metadata each publishes, and the related actions each names.
package organizations

import (
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestActionSpecs_EveryAction_DeclaresItsToolEditionAndClass holds each of
// the ten specs to the individual tool it projects to, the tier it needs and
// whether it reads, and holds a destructive action to being declared so.
func TestActionSpecs_EveryAction_DeclaresItsToolEditionAndClass(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	specs := slices.Concat(ActionSpecs(client), AdminActionSpecs(client))

	tests := []struct {
		name, tool, edition   string
		readOnly, destructive bool
	}{
		{name: nameArtifactCentralGet, tool: toolArtifactCentralGet, edition: "premium", readOnly: true},
		{name: nameCreate, tool: toolCreate},
		{name: nameDelete, tool: toolDelete, destructive: true},
		{name: nameUserList, tool: toolUserList, readOnly: true},
		{name: nameUserGet, tool: toolUserGet, readOnly: true},
		{name: nameUserAdd, tool: toolUserAdd},
		{name: nameUserUpdate, tool: toolUserUpdate},
		{name: nameUserRemove, tool: toolUserRemove, destructive: true},
		{name: nameRestore, tool: toolRestore},
		{name: nameTransferUsers, tool: toolTransferUsers, destructive: true},
	}
	if len(specs) != len(tests) {
		t.Fatalf("got %d specs, want %d", len(specs), len(tests))
	}
	byName := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byName[spec.Name] = spec
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec, ok := byName[tt.name]
			if !ok {
				t.Fatalf("no spec named %q", tt.name)
			}
			if spec.IndividualTool.Name != tt.tool || len(spec.Aliases) == 0 || spec.Aliases[0] != tt.tool {
				t.Errorf("tool = %q, aliases = %v, want both to name %q first", spec.IndividualTool.Name, spec.Aliases, tt.tool)
			}
			if spec.Edition != tt.edition {
				t.Errorf("edition = %q, want %q", spec.Edition, tt.edition)
			}
			if spec.ReadOnly != tt.readOnly || spec.Destructive != tt.destructive {
				t.Errorf("read only = %t, destructive = %t, want %t and %t", spec.ReadOnly, spec.Destructive, tt.readOnly, tt.destructive)
			}
			if spec.OwnerPackage != ownerPackage || !spec.OpenWorld || !slices.Contains(spec.Tags, "organization") {
				t.Errorf("owner = %q, open world = %t, tags = %v, want %q, true and the organization tag", spec.OwnerPackage, spec.OpenWorld, spec.Tags, ownerPackage)
			}
			if spec.Usage == "" || spec.Usage != metadata[tt.name].usage || spec.IndividualTool.Description != metadata[tt.name].description {
				t.Errorf("usage %q and description %q are not the metadata the action declares", spec.Usage, spec.IndividualTool.Description)
			}
		})
	}
}

// TestActionSpecs_RelatedActions_NameActionsOfThisPackage holds every
// related action a spec names to an action this package declares, so a
// renamed action cannot leave a link that resolves to nothing.
func TestActionSpecs_RelatedActions_NameActionsOfThisPackage(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	known := []string{
		actionCreate, actionDelete, actionUserList, actionUserGet, actionUserAdd,
		actionUserUpdate, actionUserRemove, actionArtifactCentralGet, actionRestore, actionTransferUsers,
	}
	for _, spec := range slices.Concat(ActionSpecs(client), AdminActionSpecs(client)) {
		t.Run(spec.Name, func(t *testing.T) {
			if len(spec.RelatedActions) == 0 {
				t.Errorf("names no related action")
			}
			for _, related := range spec.RelatedActions {
				if !slices.Contains(known, related) {
					t.Errorf("related action %q is not one of %v", related, known)
				}
			}
		})
	}
}
