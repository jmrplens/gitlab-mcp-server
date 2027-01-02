// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"slices"
	"strings"
	"testing"
)

// TestDeclaredEmbeddedCompactRows_ExpandEachProperty verifies the expansion of
// the embedded compact table: one compact-row declaration per key, each naming
// the row's type, the entity and the property it sits under, with the reason
// followed by the whole list of keys, and a property without keys of its own
// taking the keys of the top-level row of the same type.
func TestDeclaredEmbeddedCompactRows_ExpandEachProperty(t *testing.T) {
	cases := []struct {
		name     string
		property embeddedCompactProperty
		want     []sentDeclaration
	}{
		{
			name: "own keys",
			property: embeddedCompactProperty{
				Package: "mrapprovals", Type: "GroupOutput", Entity: groupEntity, Under: "groups",
				Detail: "group.get", Reason: "Left to group.get.", Fields: []string{"archived", "ldap_cn"},
			},
			want: []sentDeclaration{
				{Package: toolsDir + "/mrapprovals", Type: "GroupOutput", Entity: groupEntity, Under: "groups", Field: "archived", Category: categoryCompactRow, Reason: "Left to group.get. The keys it leaves out: archived, ldap_cn."},
				{Package: toolsDir + "/mrapprovals", Type: "GroupOutput", Entity: groupEntity, Under: "groups", Field: "ldap_cn", Category: categoryCompactRow, Reason: "Left to group.get. The keys it leaves out: archived, ldap_cn."},
			},
		},
		{
			name: "keys of the top-level row",
			property: embeddedCompactProperty{
				Package: "groups", Type: "ProjectItem", Entity: projectEntity, Under: "projects",
				Detail: "project.get", Reason: "Left to project.get.",
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			saved := embeddedCompactProperties
			t.Cleanup(func() { embeddedCompactProperties = saved })
			embeddedCompactProperties = []embeddedCompactProperty{testCase.property}

			got := declaredEmbeddedCompactRows()

			if testCase.want != nil {
				if !slices.Equal(got, testCase.want) {
					t.Errorf("declarations = %+v, want %+v", got, testCase.want)
				}
				return
			}
			top := topLevelCompactKeys(groupsPkg, "ProjectItem")
			if len(top) == 0 || len(got) != len(top) {
				t.Fatalf("declarations = %d, want one per top-level key (%d)", len(got), len(top))
			}
			for i, declaration := range got {
				if declaration.Field != top[i] || declaration.Under != "projects" || declaration.Type != "ProjectItem" ||
					declaration.Category != categoryCompactRow || !strings.HasPrefix(declaration.Reason, "Left to project.get.") {
					t.Errorf("declaration %d = %+v, want key %q of ProjectItem under projects", i, declaration, top[i])
				}
			}
		})
	}
}

// TestTopLevelCompactKeys_ReadsTheRowOfItsPackageAndType verifies the keys
// come from one row: two packages declare an IssueItem row, and each of them a
// MergeRequestItem row beside it whose keys are others.
func TestTopLevelCompactKeys_ReadsTheRowOfItsPackageAndType(t *testing.T) {
	cases := []struct {
		name, pkg, typ string
		has, hasNot    string
	}{
		{name: "the issue row", pkg: milestonesPkg, typ: "IssueItem", has: "issue_type", hasNot: "squash"},
		{name: "the merge request row", pkg: milestonesPkg, typ: "MergeRequestItem", has: "squash", hasNot: "issue_type"},
		{name: "another package's row", pkg: groupMilestonesPkg, typ: "IssueItem", has: "issue_type", hasNot: "squash"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			keys := topLevelCompactKeys(testCase.pkg, testCase.typ)
			if !slices.Contains(keys, testCase.has) || slices.Contains(keys, testCase.hasNot) {
				t.Errorf("keys = %v, want %q among them and not %q", keys, testCase.has, testCase.hasNot)
			}
			if sorted := slices.Compact(slices.Sorted(slices.Values(keys))); len(sorted) != len(keys) {
				t.Errorf("keys = %v, want each once", keys)
			}
		})
	}
	if keys := topLevelCompactKeys(milestonesPkg, "ProjectItem"); keys != nil {
		t.Errorf("keys of a row the package does not declare = %v, want none", keys)
	}
}

// TestEmbeddedCompactProperties_EachNamesItsDetailAction verifies every row of
// the table names the action that returns the object whole in its reason, as
// the compact-row category asks, and names each package, type and property
// once, so no two rows declare the same key.
func TestEmbeddedCompactProperties_EachNamesItsDetailAction(t *testing.T) {
	seen := map[[3]string]bool{}
	for _, property := range embeddedCompactProperties {
		key := [3]string{property.Package, property.Type, property.Under}
		t.Run(strings.Join(key[:], "/"), func(t *testing.T) {
			if property.Detail == "" || !strings.Contains(property.Reason, property.Detail) {
				t.Errorf("reason of %v does not name its detail action %q", key, property.Detail)
			}
			if seen[key] {
				t.Errorf("property %v is declared twice", key)
			}
			seen[key] = true
		})
	}
}

// TestApprovalGroupKeys_LeaveOutWhatTheRowPublishes verifies the approver
// group key list drops only the keys a row publishes on top of the identity,
// and keeps its order.
func TestApprovalGroupKeys_LeaveOutWhatTheRowPublishes(t *testing.T) {
	all := approvalGroupKeys()
	less := approvalGroupKeys("description", "parent_id")
	if len(less) != len(all)-2 {
		t.Fatalf("approvalGroupKeys(description, parent_id) = %d keys, want %d", len(less), len(all)-2)
	}
	for _, key := range []string{"description", "parent_id"} {
		t.Run(key, func(t *testing.T) {
			if !slices.Contains(all, key) || slices.Contains(less, key) {
				t.Errorf("key %q: in all = %t, in less = %t, want true and false", key, slices.Contains(all, key), slices.Contains(less, key))
			}
		})
	}
	if !slices.IsSorted(all) {
		t.Errorf("approvalGroupKeys() is not sorted: %v", all)
	}
}
