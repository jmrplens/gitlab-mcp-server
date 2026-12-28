// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// writtenJSON is the answer of a framework write.
const writtenJSON = `{"data":{"payload":{"object":{` + frameworkJSON + `},"errors":[]}}}`

// TestCreateFramework_SendsWhatWasGiven verifies the input of a create: the
// three required fields, a default only when one was given, false included, and
// both project lists as soon as there is one, since GitLab requires the pair.
func TestCreateFramework_SendsWhatWasGiven(t *testing.T) {
	base := CreateFrameworkInput{NamespacePath: " my-group ", Name: "SOC 2", Description: "Audit", Color: "#112233"}
	params := func(more map[string]any) map[string]any {
		out := map[string]any{"name": "SOC 2", "description": "Audit", "color": "#112233"}
		maps.Copy(out, more)
		return map[string]any{"namespacePath": "my-group", "params": out}
	}
	noProjects := map[string]any{"addProjects": []any{}, "removeProjects": []any{}}
	tests := []struct {
		name   string
		change func(*CreateFrameworkInput)
		want   map[string]any
		warned string
	}{
		{"required fields", func(*CreateFrameworkInput) {}, params(nil), ""},
		{"default", func(in *CreateFrameworkInput) { in.Default = new(true) }, params(map[string]any{"default": true}), ""},
		{
			"not default", func(in *CreateFrameworkInput) { in.Default = new(false) },
			params(map[string]any{"default": false}), "the framework is still the default framework of the group",
		},
		{"no projects at all", func(in *CreateFrameworkInput) { in.ProjectIDs = []int64{} }, params(map[string]any{"projects": noProjects}), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := base
			tt.change(&input)
			client, got := serve(t, reply{field: "createComplianceFramework(", body: writtenJSON})
			out, err := CreateFramework(t.Context(), client, input)
			if err != nil {
				t.Fatalf("CreateFramework() error = %v", err)
			}
			wantInput(t, (*got)[0], tt.want)
			if !reflect.DeepEqual(out.Framework, wantFramework()) {
				t.Errorf("Framework = %+v, want %+v", out.Framework, wantFramework())
			}
			wantWarnings(t, out.Warnings, tt.warned)
		})
	}
}

// wantWarnings fails unless warnings hold one for each non-empty part, in
// order.
func wantWarnings(t *testing.T, warnings []string, parts ...string) {
	t.Helper()
	var want []string
	for _, part := range parts {
		if part != "" {
			want = append(want, part)
		}
	}
	if len(warnings) != len(want) {
		t.Fatalf("warnings = %q, want one for each of %q", warnings, want)
	}
	for i, part := range want {
		if !strings.Contains(warnings[i], part) {
			t.Errorf("warnings[%d] = %q, want it to hold %q", i, warnings[i], part)
		}
	}
}

// carriersJSON is the answer of the read that follows a write with projects.
func carriersJSON(projects string) string {
	return `{"data":{"projects":{"nodes":[` + projects + `]}}}`
}

// carrier is one project of that answer with the frameworks it carries.
func carrier(id, frameworks string) string {
	return `{"id":"gid://gitlab/Project/` + id + `","complianceFrameworks":{"nodes":[` + frameworks + `]}}`
}

// framework7 is the framework of the tests as a project's list names it.
const framework7 = `{"id":"gid://gitlab/ComplianceManagement::Framework/7","name":"SOC 2"}`

// TestCreateFramework_Projects_AreReadBack verifies that the projects a create
// names are read back, since GitLab answers no error for one it could not add,
// and that each one left out is named.
func TestCreateFramework_Projects_AreReadBack(t *testing.T) {
	client, got := serve(
		t,
		reply{field: "createComplianceFramework(", body: writtenJSON},
		reply{field: "projects(ids", body: carriersJSON(carrier("1", framework7) + "," + carrier("2", "") + ",null")},
	)
	out, err := CreateFramework(t.Context(), client, CreateFrameworkInput{NamespacePath: "g", Name: "n", Description: "d", Color: "#1", ProjectIDs: []int64{1, 2, 3}})
	if err != nil {
		t.Fatalf("CreateFramework() error = %v", err)
	}
	wantWarnings(t, out.Warnings, "project 2 does not carry the framework", "does not show the frameworks of project 3")
	wantInput(t, (*got)[0], map[string]any{"namespacePath": "g", "params": map[string]any{
		"name": "n", "description": "d", "color": "#1",
		"projects": map[string]any{"addProjects": []any{float64(1), float64(2), float64(3)}, "removeProjects": []any{}},
	}})
	if want := map[string]any{"ids": []any{"gid://gitlab/Project/1", "gid://gitlab/Project/2", "gid://gitlab/Project/3"}, "first": float64(100)}; !reflect.DeepEqual((*got)[1].Variables, want) {
		t.Errorf("variables = %#v, want %#v", (*got)[1].Variables, want)
	}
}

// TestCreateFramework_SaidBesideTheFramework_IsAWarning verifies that an error
// GitLab wrote beside a framework it did answer is kept.
func TestCreateFramework_SaidBesideTheFramework_IsAWarning(t *testing.T) {
	client, _ := serve(t, reply{field: "createComplianceFramework(", body: `{"data":{"payload":{"object":{` + frameworkJSON + `},"errors":[]}},"errors":[{"message":"a field failed"}]}`})
	out, err := CreateFramework(t.Context(), client, CreateFrameworkInput{NamespacePath: "g", Name: "n", Description: "d", Color: "#1"})
	if err != nil {
		t.Fatalf("CreateFramework() error = %v", err)
	}
	wantWarnings(t, out.Warnings, "a field failed")
}

// TestUpdateFramework_SendsWhatWasGiven verifies that an update sends each
// field given, the empty and the false ones included, and no other. GitLab
// answers the framework as the update left it, so not the default once
// default=false stopped it.
func TestUpdateFramework_SendsWhatWasGiven(t *testing.T) {
	notDefault := wantFramework()
	notDefault.Default = false
	notDefaultJSON := strings.Replace(writtenJSON, `"default":true`, `"default":false`, 1)
	noProjects := map[string]any{"projects": map[string]any{"addProjects": []any{}, "removeProjects": []any{}}}
	tests := []struct {
		name     string
		input    UpdateFrameworkInput
		want     map[string]any
		answer   string
		answered Framework
	}{
		{"name", UpdateFrameworkInput{Name: new("n")}, map[string]any{"name": "n"}, writtenJSON, wantFramework()},
		{"empty description", UpdateFrameworkInput{Description: new("")}, map[string]any{"description": ""}, writtenJSON, wantFramework()},
		{"color", UpdateFrameworkInput{Color: new("#1")}, map[string]any{"color": "#1"}, writtenJSON, wantFramework()},
		{"default", UpdateFrameworkInput{Default: new(true)}, map[string]any{"default": true}, writtenJSON, wantFramework()},
		{"not default", UpdateFrameworkInput{Default: new(false)}, map[string]any{"default": false}, notDefaultJSON, notDefault},
		{"no project to add", UpdateFrameworkInput{AddProjectIDs: []int64{}}, noProjects, writtenJSON, wantFramework()},
		{"no project to remove", UpdateFrameworkInput{RemoveProjectIDs: []int64{}}, noProjects, writtenJSON, wantFramework()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unconfirmed(t)
			tt.input.FrameworkID = 7
			client, got := serve(t, reply{field: "updateComplianceFramework(", body: tt.answer})
			out, err := UpdateFramework(t.Context(), client, tt.input)
			if err != nil {
				t.Fatalf("UpdateFramework() error = %v", err)
			}
			wantInput(t, (*got)[0], map[string]any{"id": "gid://gitlab/ComplianceManagement::Framework/7", "params": tt.want})
			if want := (FrameworkWriteOutput{Framework: tt.answered}); !reflect.DeepEqual(out, want) {
				t.Errorf("out = %+v, want %+v", out, want)
			}
		})
	}
}

// TestUpdateFramework_DefaultGitLabDidNotSet_IsAWarning verifies that an
// update GitLab answers with the framework not the default, after it was asked
// to make it so, says it.
func TestUpdateFramework_DefaultGitLabDidNotSet_IsAWarning(t *testing.T) {
	answered := strings.Replace(writtenJSON, `"default":true`, `"default":false`, 1)
	client, _ := serve(t, reply{field: "updateComplianceFramework(", body: answered})
	out, err := UpdateFramework(t.Context(), client, UpdateFrameworkInput{FrameworkID: 7, Default: new(true)})
	if err != nil {
		t.Fatalf("UpdateFramework() error = %v", err)
	}
	wantWarnings(t, out.Warnings, "the framework did not become the default framework of the group")
}

// TestUpdateFramework_Projects_AreReadBack verifies both directions of the
// projects an update names: added ones that do not carry the framework and
// removed ones that still do are each named.
func TestUpdateFramework_Projects_AreReadBack(t *testing.T) {
	confirmed(t)
	client, got := serve(
		t,
		reply{field: "updateComplianceFramework(", body: writtenJSON},
		reply{field: "projects(ids", body: carriersJSON(carrier("1", framework7) + "," + carrier("2", framework9) + "," + carrier("3", framework7) + "," + carrier("4", ""))},
	)
	out, err := UpdateFramework(t.Context(), client, UpdateFrameworkInput{FrameworkID: 7, AddProjectIDs: []int64{1, 2}, RemoveProjectIDs: []int64{3, 4}})
	if err != nil {
		t.Fatalf("UpdateFramework() error = %v", err)
	}
	wantWarnings(t, out.Warnings, "project 2 does not carry the framework", "project 3 still carries the framework")
	wantInput(t, (*got)[0], map[string]any{
		"id":     "gid://gitlab/ComplianceManagement::Framework/7",
		"params": map[string]any{"projects": map[string]any{"addProjects": []any{float64(1), float64(2)}, "removeProjects": []any{float64(3), float64(4)}}},
	})
}

// TestUpdateFramework_RemovesProjects_AsksFirst verifies that an update that
// takes the framework from projects is refused with the question when there is
// nobody to ask, before GitLab is sent anything.
func TestUpdateFramework_RemovesProjects_AsksFirst(t *testing.T) {
	unconfirmed(t)
	client, _ := serve(t)
	_, err := UpdateFramework(t.Context(), client, UpdateFrameworkInput{FrameworkID: 7, RemoveProjectIDs: []int64{3, 4}})
	wantError(t, err, opFrameworkUpdate+": Take compliance framework 7 from these projects: 3, 4?", "confirm=true")
}

// TestFrameworkWrites_BadInput_IsRefusedBeforeAnyRequest verifies that what
// GitLab would refuse, or could not tell apart, is refused by name.
func TestFrameworkWrites_BadInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	create := func(change func(*CreateFrameworkInput)) call {
		input := CreateFrameworkInput{NamespacePath: "g", Name: "n", Description: "d", Color: "#1"}
		change(&input)
		return with(CreateFramework, input)
	}
	update := func(input UpdateFrameworkInput) call { return with(UpdateFramework, input) }
	wantRefusals(t, []refusal{
		{"create without a path", create(func(in *CreateFrameworkInput) { in.NamespacePath = "" }), "namespace_path"},
		{"create without a name", create(func(in *CreateFrameworkInput) { in.Name = " " }), "name"},
		{"create without a description", create(func(in *CreateFrameworkInput) { in.Description = "" }), "description"},
		{"create without a color", create(func(in *CreateFrameworkInput) { in.Color = "" }), "color"},
		{"create with a bad project", create(func(in *CreateFrameworkInput) { in.ProjectIDs = []int64{-1} }), "project_ids"},
		{"update without an ID", update(UpdateFrameworkInput{Name: new("n")}), "framework_id"},
		{"update of nothing", update(UpdateFrameworkInput{FrameworkID: 7}), "nothing to change"},
		{"update adding a bad project", update(UpdateFrameworkInput{FrameworkID: 7, AddProjectIDs: []int64{0}}), "add_project_ids"},
		{"update removing a bad project", update(UpdateFrameworkInput{FrameworkID: 7, RemoveProjectIDs: []int64{0}}), "remove_project_ids"},
		{"update adding and removing one", update(UpdateFrameworkInput{FrameworkID: 7, AddProjectIDs: []int64{1, 2}, RemoveProjectIDs: []int64{2}}), "project 2 is in both"},
		{"delete without an ID", with(DeleteFramework, DeleteFrameworkInput{}), "framework_id"},
	})
}

// TestDeleteFramework_NamesWhatItDeleted verifies the ID a delete sends and the
// confirmation it answers.
func TestDeleteFramework_NamesWhatItDeleted(t *testing.T) {
	client, got := serve(t, reply{field: "destroyComplianceFramework(", body: `{"data":{"payload":{"errors":[]}}}`})
	out, err := DeleteFramework(t.Context(), client, DeleteFrameworkInput{FrameworkID: 7})
	if err != nil {
		t.Fatalf("DeleteFramework() error = %v", err)
	}
	wantInput(t, (*got)[0], map[string]any{"id": "gid://gitlab/ComplianceManagement::Framework/7"})
	if want := (toolutil.DeleteOutput{Status: "success", Message: "Successfully deleted compliance framework 7."}); !reflect.DeepEqual(out, want) {
		t.Errorf("out = %+v, want %+v", out, want)
	}
}

// TestCreateFramework_ReadBackFails_IsAWarning verifies that a create whose
// projects could not be read back is still a create that happened, with the
// doubt said.
func TestCreateFramework_ReadBackFails_IsAWarning(t *testing.T) {
	for name, answer := range map[string]reply{
		"refused by status": {field: "projects(ids", body: `{"message":"boom"}`, status: http.StatusForbidden},
		"answered null":     {field: "projects(ids", body: `{"data":{"projects":null}}`},
		"the list null":     {field: "projects(ids", body: `{"data":{"projects":{"nodes":null}}}`},
		"an error beside":   {field: "projects(ids", body: `{"data":{"projects":{"nodes":[` + carrier("1", framework7) + `]}},"errors":[{"message":"a field failed"}]}`},
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := serve(t, reply{field: "createComplianceFramework(", body: writtenJSON}, answer)
			out, err := CreateFramework(t.Context(), client, CreateFrameworkInput{NamespacePath: "g", Name: "n", Description: "d", Color: "#1", ProjectIDs: []int64{1}})
			if err != nil {
				t.Fatalf("CreateFramework() error = %v", err)
			}
			wantWarnings(t, out.Warnings, "reading the projects back failed")
		})
	}
}
