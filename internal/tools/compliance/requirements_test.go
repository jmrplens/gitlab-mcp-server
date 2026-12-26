// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// requirementWrittenJSON is the answer of a requirement write.
const requirementWrittenJSON = `{"data":{"payload":{"object":` + requirementJSON + `,"errors":[]}}}`

// wantNoSecret fails when an error repeats the secret the tests send, or more
// of an address than its origin.
func wantNoSecret(t *testing.T, err error) {
	t.Helper()
	for _, hidden := range []string{"s3cr3t", "hidden"} {
		if strings.Contains(err.Error(), hidden) {
			t.Errorf("error = %q, want it to leave out %q", err, hidden)
		}
	}
}

// TestCreateRequirement_SendsWhatWasGiven verifies the input of a create: no
// list for a requirement given no controls, an empty one for an empty one, and
// each control with the fields it was given.
func TestCreateRequirement_SendsWhatWasGiven(t *testing.T) {
	tests := []struct {
		name     string
		controls []ControlInput
		want     map[string]any
	}{
		{"no controls", nil, map[string]any{}},
		{"an empty list", []ControlInput{}, map[string]any{"controls": []any{}}},
		{"two checks", []ControlInput{sast(), {Name: "has_forks", Expression: new("{}")}}, map[string]any{"controls": []any{
			map[string]any{"name": "scanner_sast_running"}, map[string]any{"name": "has_forks", "expression": "{}"},
		}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unconfirmed(t)
			client, got := serve(t, reply{field: "createComplianceRequirement(", body: requirementWrittenJSON})
			out, err := CreateRequirement(t.Context(), client, CreateRequirementInput{FrameworkID: 7, Name: "Scanning", Description: "Scan it", Controls: tt.controls})
			if err != nil {
				t.Fatalf("CreateRequirement() error = %v", err)
			}
			tt.want["complianceFrameworkId"] = "gid://gitlab/ComplianceManagement::Framework/7"
			tt.want["params"] = map[string]any{"name": "Scanning", "description": "Scan it"}
			wantInput(t, (*got)[0], tt.want)
			if want := (RequirementWriteOutput{FrameworkRequirement: wantRequirement()}); !reflect.DeepEqual(out, want) {
				t.Errorf("out = %+v, want %+v", out, want)
			}
		})
	}
}

// TestCreateRequirement_ExternalControls_AskFirst verifies that a requirement
// whose controls send projects out asks first, with each host named once.
func TestCreateRequirement_ExternalControls_AskFirst(t *testing.T) {
	unconfirmed(t)
	client, _ := serve(t)
	other := changed(vault(), func(c *ControlInput) { c.ExternalURL = new("https://other.example.com/hidden") })
	_, err := CreateRequirement(t.Context(), client, CreateRequirementInput{
		FrameworkID: 7, Name: "n", Description: "d", Controls: []ControlInput{sast(), vault(), vault(), other},
	})
	wantError(t, err, opRequirementCreate+": Send every project that carries the compliance framework to `https[:]//audit.example.com/...`, `https[:]//other.example.com/...`?", "confirm=true")
	wantNoSecret(t, err)
}

// TestUpdateRequirement_SendsWhatWasGiven verifies that an update sends each
// field given, the empty one included, asks nothing for them, and sends no
// list of controls it was not given.
func TestUpdateRequirement_SendsWhatWasGiven(t *testing.T) {
	for name, tt := range map[string]struct {
		input UpdateRequirementInput
		want  map[string]any
	}{
		"name":              {UpdateRequirementInput{Name: new("n")}, map[string]any{"name": "n"}},
		"empty description": {UpdateRequirementInput{Description: new("")}, map[string]any{"description": ""}},
	} {
		t.Run(name, func(t *testing.T) {
			unconfirmed(t)
			tt.input.RequirementID = 11
			client, got := serve(t, reply{field: "updateComplianceRequirement(", body: requirementWrittenJSON})
			if _, err := UpdateRequirement(t.Context(), client, tt.input); err != nil {
				t.Fatalf("UpdateRequirement() error = %v", err)
			}
			wantInput(t, (*got)[0], map[string]any{"id": requirementGID, "params": tt.want})
		})
	}
}

// TestUpdateRequirement_Controls_AskFirst verifies the question of each kind
// of list, and what is sent once it is answered: the list beside params that
// change nothing, an external control without its secret as one the
// requirement may have already.
func TestUpdateRequirement_Controls_AskFirst(t *testing.T) {
	kept := changed(vault(), func(c *ControlInput) { c.SecretToken = nil })
	keptSent := vaultSent()
	delete(keptSent, "secretToken")
	unnamed := changed(kept, func(c *ControlInput) { c.ExternalControlName, c.PingEnabled = new(" "), new(false) })
	unnamedSent := map[string]any{
		"name": "external_control", "controlType": "external", "externalControlName": " ",
		"externalUrl": "https://audit.example.com/hook?key=hidden", "pingEnabled": false,
	}
	const replaced = opRequirementUpdate + ": Replace the controls of compliance requirement 11 with these: "
	tests := []struct {
		name     string
		controls []ControlInput
		asked    string
		want     []any
	}{
		{"none", []ControlInput{}, opRequirementUpdate + ": Remove every control of compliance requirement 11?", []any{}},
		{"internal", []ControlInput{sast()}, replaced + "`scanner_sast_running`? GitLab deletes every other control it has, with the status and the violations recorded for it. ", []any{map[string]any{"name": "scanner_sast_running"}}},
		{
			"external",
			[]ControlInput{sast(), kept},
			replaced + "`scanner_sast_running`, `Vault`? GitLab deletes every other control it has, with the status and the violations recorded for it, and sends every project that carries the framework to `https[:]//audit.example.com/...`. ",
			[]any{map[string]any{"name": "scanner_sast_running"}, keptSent},
		},
		{"external not pinged", []ControlInput{unnamed}, replaced + "`external_control`? GitLab deletes every other control it has, with the status and the violations recorded for it. ", []any{unnamedSent}},
	}
	for _, tt := range tests {
		input := UpdateRequirementInput{RequirementID: 11, Controls: tt.controls}
		t.Run(tt.name+" unanswered", func(t *testing.T) {
			unconfirmed(t)
			client, _ := serve(t)
			_, err := UpdateRequirement(t.Context(), client, input)
			wantError(t, err, tt.asked, "confirm=true")
			wantNoSecret(t, err)
		})
		t.Run(tt.name+" confirmed", func(t *testing.T) {
			confirmed(t)
			client, got := serve(t, reply{field: "updateComplianceRequirement(", body: requirementWrittenJSON})
			if _, err := UpdateRequirement(t.Context(), client, input); err != nil {
				t.Fatalf("UpdateRequirement() error = %v", err)
			}
			wantInput(t, (*got)[0], map[string]any{"id": requirementGID, "params": map[string]any{}, "controls": tt.want})
		})
	}
}

// TestRequirementWrites_WhatGitLabHides_IsAWarning verifies that a control
// GitLab answers null, a list it answers null and an error beside the
// requirement are each said.
func TestRequirementWrites_WhatGitLabHides_IsAWarning(t *testing.T) {
	object := func(controls, beside string) string {
		return `{"data":{"payload":{"object":{"id":"` + requirementGID + `","name":"n","description":"d","complianceRequirementsControls":` + controls + `},"errors":[]}}` + beside + `}`
	}
	const hidden = "does not show this credential every control"
	for name, tt := range map[string]struct {
		body string
		want []string
	}{
		"whole":        {object(`{"nodes":[]}`, ""), nil},
		"hidden node":  {object(`{"nodes":[null]}`, ""), []string{hidden}},
		"hidden list":  {object(`null`, ""), []string{hidden}},
		"error beside": {object(`{"nodes":[]}`, `,"errors":[{"message":"a field failed"}]`), []string{"GitLab wrote the requirement and said this beside it: "}},
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := serve(t, reply{field: "updateComplianceRequirement(", body: tt.body})
			out, err := UpdateRequirement(t.Context(), client, UpdateRequirementInput{RequirementID: 11, Name: new("n")})
			if err != nil {
				t.Fatalf("UpdateRequirement() error = %v", err)
			}
			wantWarnings(t, out.Warnings, tt.want...)
		})
	}
}

// TestRequirementWrites_BadInput_IsRefusedBeforeAnyRequest verifies that what
// GitLab would refuse is refused by name, a control by its place in the list,
// and that five controls are not too many.
func TestRequirementWrites_BadInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	create := func(change func(*CreateRequirementInput)) call {
		input := CreateRequirementInput{FrameworkID: 7, Name: "n", Description: "d"}
		change(&input)
		return with(CreateRequirement, input)
	}
	update := func(input UpdateRequirementInput) call { return with(UpdateRequirement, input) }
	six := []ControlInput{sast(), sast(), sast(), sast(), sast(), sast()}
	noSecret := changed(vault(), func(c *ControlInput) { c.SecretToken = nil })
	noAddress := changed(vault(), func(c *ControlInput) { c.ExternalURL = nil })
	wantRefusals(t, []refusal{
		{"create without a framework", create(func(in *CreateRequirementInput) { in.FrameworkID = 0 }), "framework_id"},
		{"create without a name", create(func(in *CreateRequirementInput) { in.Name = " " }), "name is required"},
		{"create without a description", create(func(in *CreateRequirementInput) { in.Description = "" }), "description is required"},
		{"create with six controls", create(func(in *CreateRequirementInput) { in.Controls = six }), "holds 6 controls and GitLab keeps at most 5"},
		{"create with a control with no secret", create(func(in *CreateRequirementInput) { in.Controls = []ControlInput{sast(), noSecret} }), "controls[1]: secret_token is required"},
		{"update without an ID", update(UpdateRequirementInput{Name: new("n")}), "requirement_id"},
		{"update of nothing", update(UpdateRequirementInput{RequirementID: 11}), "nothing to change"},
		{"update with a control with no address", update(UpdateRequirementInput{RequirementID: 11, Controls: []ControlInput{noAddress}}), "controls[0]: external_url is required"},
		{"delete without an ID", with(DeleteRequirement, DeleteRequirementInput{}), "requirement_id"},
	})
	t.Run("create with five controls", func(t *testing.T) {
		client, _ := serve(t, reply{field: "createComplianceRequirement(", body: requirementWrittenJSON})
		if err := create(func(in *CreateRequirementInput) { in.Controls = six[:5] })(t.Context(), client); err != nil {
			t.Errorf("CreateRequirement() error = %v", err)
		}
	})
}

// TestDeleteRequirement_NamesWhatItDeleted verifies the ID a delete sends and
// the confirmation it answers.
func TestDeleteRequirement_NamesWhatItDeleted(t *testing.T) {
	client, got := serve(t, reply{field: "destroyComplianceRequirement(", body: `{"data":{"payload":{"errors":[]}}}`})
	out, err := DeleteRequirement(t.Context(), client, DeleteRequirementInput{RequirementID: 11})
	if err != nil {
		t.Fatalf("DeleteRequirement() error = %v", err)
	}
	wantInput(t, (*got)[0], map[string]any{"id": requirementGID})
	if want := (toolutil.DeleteOutput{Status: "success", Message: "Successfully deleted compliance requirement 11."}); !reflect.DeepEqual(out, want) {
		t.Errorf("out = %+v, want %+v", out, want)
	}
}
