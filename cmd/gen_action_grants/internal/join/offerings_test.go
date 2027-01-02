// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package join

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
)

// assignableNamed returns the table's assignable of one name.
func assignableNamed(t *testing.T, table *finegrained.Table, name string) *finegrained.Assignable {
	t.Helper()
	assignable := table.Assignable(name)
	if assignable == nil {
		t.Fatalf("the table has no assignable %s", name)
	}
	return assignable
}

// recordWithConditions is the fixture record with read_project, granted at
// project and group, offered at group only to an administrator and
// everywhere only on GitLab.com, and read_user offered under the conditions
// given.
func recordWithConditions(userConditions ...apilive.AssignableCondition) *apilive.Document {
	record := fixtureRecord()
	for i := range record.Granular.Assignable {
		switch record.Granular.Assignable[i].Name {
		case "read_project":
			record.Granular.Assignable[i].AssignableWhen = []apilive.AssignableCondition{
				{Condition: "admin", Boundaries: []string{"group"}},
				{Condition: "saas"},
			}
		case "read_user":
			record.Granular.Assignable[i].AssignableWhen = userConditions
		}
	}
	return record
}

// TestJoin_AssignableWhen_IsCarriedIntoTheTable verifies issue 1883's half of
// the join: an assignable's conditions reach the table with the boundaries
// each applies at, a condition GitLab declares with none applying at every
// boundary the assignable is granted at, so a requirement worded from the
// table says the token creation page offers read_project at group only to
// an administrator on GitLab.com and at project only on GitLab.com, and an
// assignable that declares none is offered to anyone.
func TestJoin_AssignableWhen_IsCarriedIntoTheTable(t *testing.T) {
	result := Join(recordWithConditions(), fixtureSchema(t), nil, Declarations{})
	if len(result.Findings) != 0 {
		t.Fatalf("findings = %q, want none", result.Findings)
	}
	table := &result.Table
	project := assignableNamed(t, table, "read_project")
	want := []finegrained.Offering{
		{Condition: finegrained.ConditionAdmin, At: finegrained.BoundaryGroup},
		{Condition: finegrained.ConditionSaaS, At: finegrained.BoundaryProject | finegrained.BoundaryGroup},
	}
	if !reflect.DeepEqual(project.When, want) {
		t.Errorf("read_project is offered %+v, want %+v", project.When, want)
	}
	if issue := assignableNamed(t, table, "read_issue"); issue.When != nil {
		t.Errorf("read_issue, which declares no condition, is offered %+v", issue.When)
	}
	perm := uint16(slices.Index(table.Permissions, "read_project")) //#nosec G115 -- an index into the fixture's sixteen permissions
	offers := table.OfferedOnly(&finegrained.Group{Perms: []uint16{perm}, Any: finegrained.BoundaryProject | finegrained.BoundaryGroup})
	wantOffers := []finegrained.Offer{
		{Permission: "Project: Read", At: "project", When: []string{"saas"}},
		{Permission: "Project: Read", At: "group", When: []string{"admin", "saas"}},
	}
	if !reflect.DeepEqual(offers, wantOffers) {
		t.Errorf("read_project is worded as offered %+v, want %+v", offers, wantOffers)
	}
}

// TestJoin_Named_IsTheAssignableTheGrantNamesAPermissionBy verifies the table
// says per raw permission which assignable a grant names it by, the one the
// record reads as the first a token can be granted, never a deprecated one
// before it, and none for a permission no token can be granted or the record
// names no assignable for.
func TestJoin_Named_IsTheAssignableTheGrantNamesAPermissionBy(t *testing.T) {
	table := Join(fixtureRecord(), fixtureSchema(t), nil, Declarations{}).Table
	if len(table.Named) != len(table.Permissions) {
		t.Fatalf("%d names for %d permissions", len(table.Named), len(table.Permissions))
	}
	tests := []struct {
		perm string
		want string
	}{
		{perm: "read_issue", want: "read_issue"},
		{perm: "read_project", want: "read_project"},
		{perm: "read_role_only"},
		{perm: "read_epic"},
	}
	for _, tt := range tests {
		t.Run(tt.perm, func(t *testing.T) {
			named := table.Named[slices.Index(table.Permissions, tt.perm)]
			got := ""
			if named > 0 {
				got = table.Assignables[named-1].Name
			}
			if got != tt.want {
				t.Errorf("%s is named by %q, want %q", tt.perm, got, tt.want)
			}
		})
	}
}

// TestNamedAssignables_ANameListedTwice_IsTheFirst verifies a permission whose
// assignable the table lists twice is named by the first of them, and that
// the one after it is counted from its own place.
func TestNamedAssignables_ANameListedTwice_IsTheFirst(t *testing.T) {
	granular := &apilive.Granular{RawToAssignable: map[string]apilive.AssignableMatch{
		"read_issue": {FirstAvailable: "read_issue"},
		"read_wiki":  {FirstAvailable: "read_wiki"},
	}}
	assignables := []finegrained.Assignable{{Name: "read_issue"}, {Name: "read_issue"}, {Name: "read_wiki"}}
	if got, want := namedAssignables([]string{"read_wiki", "read_issue"}, granular, assignables), []uint16{3, 1}; !slices.Equal(got, want) {
		t.Errorf("namedAssignables = %d, want %d", got, want)
	}
}

// TestJoin_AssignableWhenTheTableCannotRead_IsAFinding verifies a condition
// finegrained does not name, a boundary GitLab does not know and one the
// assignable is not granted at are findings, and are left out of the table
// rather than read as a condition that applies nowhere or everywhere.
func TestJoin_AssignableWhenTheTableCannotRead_IsAFinding(t *testing.T) {
	tests := []struct {
		name      string
		condition apilive.AssignableCondition
		finding   string
		want      []finegrained.Offering
	}{
		{
			name:      "unknown_condition",
			condition: apilive.AssignableCondition{Condition: "dedicated"},
			finding:   `the assignable read_user is offered under the condition "dedicated", which finegrained.Condition does not name`,
		},
		{
			name:      "unknown_boundary",
			condition: apilive.AssignableCondition{Condition: "admin", Boundaries: []string{"organization"}},
			finding:   `the assignable read_user is offered under the condition admin at the boundary "organization"`,
		},
		{
			name:      "boundary_not_granted",
			condition: apilive.AssignableCondition{Condition: "admin", Boundaries: []string{"instance", "user"}},
			finding:   `the assignable read_user is offered under the condition admin at the boundary "instance"`,
			want:      []finegrained.Offering{{Condition: finegrained.ConditionAdmin, At: finegrained.BoundaryUser}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := Join(recordWithConditions(tt.condition), fixtureSchema(t), nil, Declarations{})
			if len(result.Findings) != 1 || !strings.HasPrefix(result.Findings[0], tt.finding) {
				t.Errorf("findings = %q, want one starting %q", result.Findings, tt.finding)
			}
			if got := assignableNamed(t, &result.Table, "read_user").When; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("read_user is offered %+v, want %+v", got, tt.want)
			}
		})
	}
}
