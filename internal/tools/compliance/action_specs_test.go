// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestActionSpecs_RoleTexts_NameTheCustomRolePermission verifies that a usage
// naming the roles an action takes also names the permission of a custom role
// that does, and that the writes of a violation, which none gives, name none.
func TestActionSpecs_RoleTexts_NameTheCustomRolePermission(t *testing.T) {
	const manage, read = "admin_compliance_framework", "read_compliance_dashboard"
	want := map[string]string{
		"framework_create": manage, "framework_update": manage, "framework_delete": manage, "project_framework_set": manage,
		"framework_create_from_template": manage, "requirement_create": manage, "requirement_update": manage, "requirement_delete": manage,
		"control_create": manage, "control_update": manage, "control_delete": manage,
		"violation_list": read, "violation_get": read, "compliance_status_list": read, "compliance_status_list_project": read,
		"control_status_list_project": read, "framework_coverage_get": read,
		"violation_update": "", "violation_issue_link_create": "", "violation_issue_link_delete": "",
	}
	for _, spec := range ActionSpecs(nil) {
		permission, judged := want[spec.Name]
		if !judged {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			if !strings.Contains(spec.Usage, "Security Manager") {
				t.Fatalf("usage = %q, want the roles in it", spec.Usage)
			}
			if permission == "" && strings.Contains(spec.Usage, "custom role") {
				t.Errorf("usage = %q, want no custom role, since none may change a violation", spec.Usage)
			}
			if !strings.Contains(spec.Usage, permission) {
				t.Errorf("usage = %q, want the permission %s", spec.Usage, permission)
			}
		})
	}
}

// specKind is what an action of the domain is to a caller.
type specKind struct {
	edition     string
	readOnly    bool
	destructive bool
	idempotent  bool
}

// wantSpecs is the tier and the kind of every action of the domain.
func wantSpecs() map[string]specKind {
	return map[string]specKind{
		"framework_list":                 {edition: editionPremium, readOnly: true, idempotent: true},
		"framework_list_project":         {edition: editionPremium, readOnly: true, idempotent: true},
		"framework_get":                  {edition: editionPremium, readOnly: true, idempotent: true},
		"framework_create":               {edition: editionPremium},
		"framework_update":               {edition: editionPremium, idempotent: true},
		"framework_delete":               {edition: editionPremium, destructive: true, idempotent: true},
		"project_framework_set":          {edition: editionPremium, idempotent: true},
		"framework_template_list":        {edition: editionUltimate, readOnly: true, idempotent: true},
		"framework_create_from_template": {edition: editionUltimate},
		"requirement_create":             {edition: editionUltimate},
		"requirement_update":             {edition: editionUltimate, idempotent: true},
		"requirement_delete":             {edition: editionUltimate, destructive: true, idempotent: true},
		"control_library_list":           {edition: editionUltimate, readOnly: true, idempotent: true},
		"control_create":                 {edition: editionUltimate},
		"control_update":                 {edition: editionUltimate, idempotent: true},
		"control_delete":                 {edition: editionUltimate, destructive: true, idempotent: true},
		"violation_list":                 {edition: editionUltimate, readOnly: true, idempotent: true},
		"violation_get":                  {edition: editionUltimate, readOnly: true, idempotent: true},
		"violation_update":               {edition: editionUltimate, idempotent: true},
		"violation_issue_link_create":    {edition: editionUltimate},
		"violation_issue_link_delete":    {edition: editionUltimate, destructive: true, idempotent: true},
		"compliance_status_list":         {edition: editionUltimate, readOnly: true, idempotent: true},
		"compliance_status_list_project": {edition: editionUltimate, readOnly: true, idempotent: true},
		"control_status_list_project":    {edition: editionUltimate, readOnly: true, idempotent: true},
		"framework_coverage_get":         {edition: editionUltimate, readOnly: true, idempotent: true},
	}
}

// TestActionSpecs_TierAndKind verifies the set of actions, the tier GitLab
// serves each in, and whether it reads, writes or deletes.
func TestActionSpecs_TierAndKind(t *testing.T) {
	want := wantSpecs()
	specs := ActionSpecs(nil)
	if len(specs) != len(want) {
		t.Errorf("ActionSpecs() has %d actions, want %d", len(specs), len(want))
	}
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			kind, ok := want[spec.Name]
			if !ok {
				t.Fatalf("%s is not an action this test knows", spec.Name)
			}
			got := specKind{edition: spec.Edition, readOnly: spec.ReadOnly, destructive: spec.Destructive, idempotent: spec.Idempotent}
			if got != kind {
				t.Errorf("%s = %+v, want %+v", spec.Name, got, kind)
			}
		})
	}
}

// TestActionSpecs_Metadata verifies what find and the individual surface read
// of every action: how it is used, the phrases that match it, the actions it
// points at, none of them itself, and a tool named after it.
func TestActionSpecs_Metadata(t *testing.T) {
	for _, spec := range ActionSpecs(nil) {
		t.Run(spec.Name, func(t *testing.T) {
			if spec.Usage == "" || len(spec.Aliases) < 3 || len(spec.RelatedActions) < 2 {
				t.Errorf("%s has usage %q, aliases %q and related actions %q", spec.Name, spec.Usage, spec.Aliases, spec.RelatedActions)
			}
			if slices.Contains(spec.RelatedActions, "compliance."+spec.Name) {
				t.Errorf("%s points at itself", spec.Name)
			}
			if tool := spec.IndividualTool; tool.Name != "gitlab_compliance_"+spec.Name || !strings.Contains(tool.Description, "Returns: ") || !strings.Contains(tool.Description, "See also: ") {
				t.Errorf("%s has the tool %q described %q", spec.Name, tool.Name, tool.Description)
			}
			if spec.OwnerPackage != "compliance" {
				t.Errorf("%s is owned by %q", spec.Name, spec.OwnerPackage)
			}
		})
	}
}

// TestActionSpecs_Role_IsTheGroupGitLabChecks verifies the role each write of a
// framework names: the top-level group's, but for the frameworks of a project,
// where the role in the project's own group is enough.
func TestActionSpecs_Role_IsTheGroupGitLabChecks(t *testing.T) {
	const topLevel, own = "role in the top-level group", "role in the group the project is in"
	roles := map[string]string{
		"framework_create": topLevel, "framework_update": topLevel, "framework_delete": topLevel,
		"framework_create_from_template": topLevel, "project_framework_set": own,
	}
	for _, spec := range ActionSpecs(nil) {
		want, named := roles[spec.Name]
		if !named {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			if strings.Contains(spec.Usage, topLevel) != (want == topLevel) || strings.Contains(spec.Usage, own) != (want == own) {
				t.Errorf("usage = %q, want it to name the %q alone", spec.Usage, want)
			}
		})
	}
}

// TestActionSpecs_Experiment_IsWhatGitLabMarks verifies which actions say that
// GitLab marks what they use as an experiment, which is what its GraphQL types
// declare in 19.7: creating from a template, the writes of requirements and
// controls, the statuses and the coverage.
func TestActionSpecs_Experiment_IsWhatGitLabMarks(t *testing.T) {
	marked := []string{
		"framework_create_from_template",
		"requirement_create", "requirement_update", "requirement_delete",
		"control_create", "control_update", "control_delete",
		"compliance_status_list", "compliance_status_list_project", "control_status_list_project", "framework_coverage_get",
	}
	for _, spec := range ActionSpecs(nil) {
		t.Run(spec.Name, func(t *testing.T) {
			if got, want := strings.Contains(spec.Usage, experimentUsage), slices.Contains(marked, spec.Name); got != want {
				t.Errorf("usage says it is an experiment: %t, want %t: %q", got, want, spec.Usage)
			}
		})
	}
}

// TestActionSpecs_Sort_OffersGitLabsOrders verifies that both lists of
// frameworks publish the orders GitLab has and no other.
func TestActionSpecs_Sort_OffersGitLabsOrders(t *testing.T) {
	for _, spec := range ActionSpecs(nil) {
		if spec.Name != "framework_list" && spec.Name != "framework_list_project" {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			got := schemaEnum(t, spec, "sort")
			if want := []any{"NAME_ASC", "NAME_DESC", "UPDATED_AT_ASC", "UPDATED_AT_DESC"}; !slices.Equal(got, want) {
				t.Errorf("sort = %v, want %v", got, want)
			}
		})
	}
}

// TestActionSpecs_ControlType_OffersGitLabsTypes verifies that every write that
// takes a control publishes its two types, inside the list as beside it.
func TestActionSpecs_ControlType_OffersGitLabsTypes(t *testing.T) {
	inList := map[string]bool{"requirement_create": true, "requirement_update": true, "control_create": false, "control_update": false}
	for _, spec := range ActionSpecs(nil) {
		nested, takes := inList[spec.Name]
		if !takes {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			if nested {
				properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
				controls, _ := properties["controls"].(map[string]any)
				spec.Route.InputSchema, _ = controls["items"].(map[string]any)
			}
			if got, want := schemaEnum(t, spec, "control_type"), []any{"internal", "external"}; !slices.Equal(got, want) {
				t.Errorf("control_type = %v, want %v", got, want)
			}
		})
	}
}

// TestActionSpecs_Reports_OfferGitLabsValues verifies that every closed input
// of the violations and the reports publishes GitLab's values and no other,
// the list of statuses in its items.
func TestActionSpecs_Reports_OfferGitLabsValues(t *testing.T) {
	statuses := []any{"DETECTED", "IN_REVIEW", "RESOLVED", "DISMISSED"}
	orders := []any{"FRAMEWORK", "PROJECT", "REQUIREMENT"}
	inputs := map[string]struct {
		input string
		want  []any
	}{
		"violation_list":                 {"status", statuses},
		"violation_get":                  {"notes_filter", []any{"ALL_NOTES", "ONLY_COMMENTS", "ONLY_ACTIVITY"}},
		"violation_update":               {"status", statuses},
		"compliance_status_list":         {"order_by", orders},
		"compliance_status_list_project": {"order_by", orders},
	}
	for _, spec := range ActionSpecs(nil) {
		closed, ok := inputs[spec.Name]
		if !ok {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			if got := schemaEnum(t, spec, closed.input); !slices.Equal(got, closed.want) {
				t.Errorf("%s = %v, want %v", closed.input, got, closed.want)
			}
		})
	}
}

// schemaEnum returns the values an input of an action publishes, or those of
// its items for one that takes a list.
func schemaEnum(t *testing.T, spec toolutil.ActionSpec, input string) []any {
	t.Helper()
	properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
	property, _ := properties[input].(map[string]any)
	if items, list := property["items"].(map[string]any); list {
		property = items
	}
	values, ok := property["enum"].([]any)
	if !ok {
		t.Fatalf("%s publishes no enum for %s: %v", spec.Name, input, property)
	}
	return values
}
