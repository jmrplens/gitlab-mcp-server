// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package finegrained

import (
	"reflect"
	"testing"
)

// TestParseCondition_ReadsGitLabsSpelling verifies each condition GitLab's
// assignable_when names is read to its own bit and spelled back the same,
// and that a name GitLab does not use, the empty one included, is refused
// rather than read as no condition.
func TestParseCondition_ReadsGitLabsSpelling(t *testing.T) {
	tests := []struct {
		name  string
		want  Condition
		known bool
	}{
		{name: "admin", want: ConditionAdmin, known: true},
		{name: "gitlab_team_member", want: ConditionGitLabTeamMember, known: true},
		{name: "saas", want: ConditionSaaS, known: true},
		{name: "self_managed", want: ConditionSelfManaged, known: true},
		{name: "dedicated"},
		{name: "Admin"},
		{name: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, known := ParseCondition(tt.name)
			if got != tt.want || known != tt.known {
				t.Fatalf("ParseCondition(%q) = %v, %t, want %v, %t", tt.name, got, known, tt.want, tt.known)
			}
			if known && !reflect.DeepEqual(got.Names(), []string{tt.name}) {
				t.Errorf("%q spells back as %q", tt.name, got.Names())
			}
		})
	}
}

// TestCondition_Names_SpellsEveryBitInOrder verifies a set of conditions is
// spelled in bit order, which is the order a requirement prints them in, and
// that the empty set spells nothing.
func TestCondition_Names_SpellsEveryBitInOrder(t *testing.T) {
	tests := []struct {
		name string
		set  Condition
		want []string
	}{
		{name: "none", set: 0, want: nil},
		{name: "admin_and_self_managed", set: ConditionSelfManaged | ConditionAdmin, want: []string{"admin", "self_managed"}},
		{
			name: "all", set: ConditionAdmin | ConditionGitLabTeamMember | ConditionSaaS | ConditionSelfManaged,
			want: []string{"admin", "gitlab_team_member", "saas", "self_managed"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.set.Names(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Names() = %q, want %q", got, tt.want)
			}
		})
	}
}

// memberRole is an assignable shaped like GitLab 19.6's create_member_role:
// offered at instance only to an administrator on a self-managed instance,
// at group only on GitLab.com, and at project to anyone.
func memberRole() Assignable {
	return Assignable{
		Name:       "create_member_role",
		Boundaries: BoundaryProject | BoundaryGroup | BoundaryInstance,
		When: []Offering{
			{Condition: ConditionAdmin, At: BoundaryInstance},
			{Condition: ConditionSaaS, At: BoundaryGroup},
			{Condition: ConditionSelfManaged, At: BoundaryInstance},
		},
	}
}

// TestAssignable_ConditionsAt_JoinsTheEntriesOfOneBoundary verifies the
// conditions at a boundary are every entry that applies there, all of which
// must hold, and that a boundary no entry names is offered to anyone.
func TestAssignable_ConditionsAt_JoinsTheEntriesOfOneBoundary(t *testing.T) {
	assignable := memberRole()
	tests := []struct {
		name     string
		boundary Boundary
		want     Condition
	}{
		{name: "instance", boundary: BoundaryInstance, want: ConditionAdmin | ConditionSelfManaged},
		{name: "group", boundary: BoundaryGroup, want: ConditionSaaS},
		{name: "project", boundary: BoundaryProject, want: 0},
		{name: "user", boundary: BoundaryUser, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := assignable.ConditionsAt(tt.boundary); got != tt.want {
				t.Errorf("ConditionsAt(%s) = %q, want %q", tt.boundary, got.Names(), tt.want.Names())
			}
		})
	}
}

// offeredTable is a table of three raw permissions: one named by an
// assignable offered under conditions, one by an assignable offered to
// anyone, and one no token can be granted, which a deprecated assignable
// still expands to and offers only to an administrator.
func offeredTable() *Table {
	deprecated := Assignable{
		Name: "read_old", Permissions: []uint16{2}, Boundaries: BoundaryInstance, Deprecated: true,
		When: []Offering{{Condition: ConditionAdmin, At: BoundaryInstance}},
	}
	plain := Assignable{Name: "read_plain", Permissions: []uint16{1}, Boundaries: BoundaryProject | BoundaryInstance, Grantable: true}
	role := memberRole()
	role.Permissions, role.Grantable = []uint16{0}, true
	return &Table{
		Permissions: []string{"create_member_role", "read_plain", "read_old"},
		Displays:    []string{"", "Member Role: Create", "Plain: Read"},
		Display:     []uint16{1, 2, 0},
		Named:       []uint16{3, 2, 0},
		Assignables: []Assignable{deprecated, plain, role},
	}
}

// TestTable_OfferedOnly_NamesEachConditionalBoundaryOfAGroup verifies a group
// is worded with an offer per permission and boundary the token creation page
// restricts, in the words the grant names the permission by, written once
// when the group repeats the permission and apart when another permission is
// offered at the same boundary, or the same words under other conditions; that
// a boundary the group does not accept is left out although the assignable
// restricts it; and that a permission no token can be granted, or a table that
// names no assignable per permission, offers nothing.
func TestTable_OfferedOnly_NamesEachConditionalBoundaryOfAGroup(t *testing.T) {
	// restrictedPlain is the table with the second assignable offered under
	// conditions of its own at the instance, where the first is too.
	restrictedPlain := func(condition Condition) *Table {
		table := offeredTable()
		table.Assignables[1].When = []Offering{{Condition: condition, At: BoundaryInstance}}
		return table
	}
	tests := []struct {
		name  string
		table *Table
		group Group
		want  []Offer
	}{
		{
			name:  "two_permissions_at_one_boundary",
			table: restrictedPlain(ConditionAdmin | ConditionSelfManaged),
			group: Group{Perms: []uint16{0, 1}, Any: BoundaryInstance},
			want: []Offer{
				{Permission: "Member Role: Create", At: "instance", When: []string{"admin", "self_managed"}},
				{Permission: "Plain: Read", At: "instance", When: []string{"admin", "self_managed"}},
			},
		},
		{
			name: "one_wording_under_two_conditions",
			table: func() *Table {
				table := restrictedPlain(ConditionSaaS)
				table.Display[1] = table.Display[0]
				return table
			}(),
			group: Group{Perms: []uint16{0, 1}, Any: BoundaryInstance},
			want: []Offer{
				{Permission: "Member Role: Create", At: "instance", When: []string{"admin", "self_managed"}},
				{Permission: "Member Role: Create", At: "instance", When: []string{"saas"}},
			},
		},
		{
			name:  "every_boundary",
			table: offeredTable(),
			group: Group{Perms: []uint16{0, 1, 0}, Any: BoundaryProject | BoundaryGroup | BoundaryInstance},
			want: []Offer{
				{Permission: "Member Role: Create", At: "group", When: []string{"saas"}},
				{Permission: "Member Role: Create", At: "instance", When: []string{"admin", "self_managed"}},
			},
		},
		{
			name:  "a_boundary_the_group_does_not_accept",
			table: offeredTable(),
			group: Group{Perms: []uint16{0}, Any: BoundaryProject | BoundaryGroup},
			want:  []Offer{{Permission: "Member Role: Create", At: "group", When: []string{"saas"}}},
		},
		{
			name:  "offered_to_anyone",
			table: offeredTable(),
			group: Group{Perms: []uint16{1}, Any: BoundaryProject | BoundaryInstance},
		},
		{
			name:  "no_token_can_be_granted_it",
			table: offeredTable(),
			group: Group{Perms: []uint16{2}, Any: BoundaryInstance},
		},
		{
			name: "a_table_without_names",
			table: func() *Table {
				table := offeredTable()
				table.Named = nil
				return table
			}(),
			group: Group{Perms: []uint16{0}, Any: BoundaryInstance},
		},
		{
			name: "a_name_past_the_assignables",
			table: func() *Table {
				table := offeredTable()
				table.Named = []uint16{9, 0, 0}
				return table
			}(),
			group: Group{Perms: []uint16{0}, Any: BoundaryInstance},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.table.OfferedOnly(&tt.group); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("OfferedOnly = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestTable_Describe_CarriesTheOffersOfEachNeed verifies the description a
// detail serves and the reference prints carries, on each need, where the
// token creation page offers its permissions only under conditions, and that
// two needs worded alike but offered differently stay two.
func TestTable_Describe_CarriesTheOffersOfEachNeed(t *testing.T) {
	table := offeredTable()
	table.Groups = []Group{
		{Perms: []uint16{0}, Any: BoundaryInstance},
		{Perms: []uint16{1}, Any: BoundaryProject},
	}
	table.Operations = []Operation{{Name: "POST /member_roles", Groups: []uint32{0, 1}}}
	table.Actions = []Requirement{{ID: "member_role.create", Paths: [][]uint32{{0}}}}
	got := table.Describe(table.Requirement("member_role.create"))
	want := []Need{
		{
			Permissions: []string{"Member Role: Create"}, At: []string{"instance"},
			OfferedOnly: []Offer{{Permission: "Member Role: Create", At: "instance", When: []string{"admin", "self_managed"}}},
		},
		{Permissions: []string{"Plain: Read"}, At: []string{"project"}},
	}
	if len(got.AnyOf) != 1 || !reflect.DeepEqual(got.AnyOf[0].Needs, want) {
		t.Fatalf("needs = %+v, want %+v", got.AnyOf, want)
	}
	plain := Need{Permissions: []string{"A"}, At: []string{"instance"}}
	offered := plain
	offered.OfferedOnly = []Offer{{Permission: "A", At: "instance", When: []string{"admin"}}}
	if sameNeed(plain, offered) {
		t.Error("a need offered only to administrators words the same as one offered to anyone")
	}
	if !sameNeed(offered, offered) {
		t.Error("a need does not word the same as itself")
	}
}
