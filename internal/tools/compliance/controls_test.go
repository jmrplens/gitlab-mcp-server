// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The global IDs of the requirement and the control the tests write.
const (
	requirementGID = "gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirement/11"
	controlGID     = "gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirementsControl/22"
)

// controlJSON is the answer of a control write, the external control of
// [requirementJSON].
const controlJSON = `{"data":{"payload":{"object":{"id":"` + controlGID + `","name":"external_control","controlType":"external",` +
	`"externalControlName":"Vault","externalUrl":"https://audit.example.com/hook","pingEnabled":true},"errors":[]}}}`

// sast is an internal control given by its name alone.
func sast() ControlInput { return ControlInput{Name: "scanner_sast_running"} }

// vault is an external control with every field an external one takes.
func vault() ControlInput {
	return ControlInput{
		Name: "external_control", ControlType: new("external"), ExternalControlName: new("Vault"),
		ExternalURL: new("https://audit.example.com/hook?key=hidden"), SecretToken: new("s3cr3t"),
	}
}

// vaultSent is [vault] as GitLab is sent it.
func vaultSent() map[string]any {
	return map[string]any{
		"name": "external_control", "controlType": "external", "externalControlName": "Vault",
		"externalUrl": "https://audit.example.com/hook?key=hidden", "secretToken": "s3cr3t",
	}
}

// changed is a control with one change made to it.
func changed(control ControlInput, change func(*ControlInput)) ControlInput {
	change(&control)
	return control
}

// TestListControlLibrary_WritesTheExpressionAControlTakes verifies the text of
// an expression whose value is a boolean, a number and a string, false and
// zero included, with an operator written as it is rather than escaped.
func TestListControlLibrary_WritesTheExpressionAControlTakes(t *testing.T) {
	client, got := serve(t, reply{field: "complianceRequirementControls", body: `{"data":{"complianceRequirementControls":{"controlExpressions":[
		{"id":"scanner_sast_running","name":"SAST running","expression":{"field":"scanner_sast_running","operator":"=","booleanValue":true}},
		{"id":"project_archived","name":"Not archived","expression":{"field":"project_archived","operator":"=","booleanValue":false}},
		{"id":"minimum_approvals_required_2","name":"Two approvals","expression":{"field":"minimum_approvals_required","operator":">=","integerValue":2}},
		{"id":"none_open","name":"None","expression":{"field":"open","operator":"<=","integerValue":0}},
		{"id":"default_branch_name_matches","name":"Branch","expression":{"field":"default_branch_name","operator":"=","stringValue":"main"}}]}}}`})
	out, err := ListControlLibrary(t.Context(), client, ControlLibraryInput{})
	if err != nil {
		t.Fatalf("ListControlLibrary() error = %v", err)
	}
	want := []LibraryControl{
		{ID: "scanner_sast_running", Name: "SAST running", Expression: `{"field":"scanner_sast_running","operator":"=","value":true}`},
		{ID: "project_archived", Name: "Not archived", Expression: `{"field":"project_archived","operator":"=","value":false}`},
		{ID: "minimum_approvals_required_2", Name: "Two approvals", Expression: `{"field":"minimum_approvals_required","operator":">=","value":2}`},
		{ID: "none_open", Name: "None", Expression: `{"field":"open","operator":"<=","value":0}`},
		{ID: "default_branch_name_matches", Name: "Branch", Expression: `{"field":"default_branch_name","operator":"=","value":"main"}`},
	}
	if !reflect.DeepEqual(out.Controls, want) {
		t.Errorf("Controls = %+v, want %+v", out.Controls, want)
	}
	if len((*got)[0].Variables) != 0 {
		t.Errorf("variables = %v, want none", (*got)[0].Variables)
	}
}

// TestCreateControl_SendsWhatWasGiven verifies that a control is sent with the
// fields given and no other, the empty and the false ones included, and that
// one that has GitLab send nothing out asks nothing.
func TestCreateControl_SendsWhatWasGiven(t *testing.T) {
	silent := vaultSent()
	silent["pingEnabled"] = false
	tests := []struct {
		name    string
		control ControlInput
		want    map[string]any
	}{
		{"internal by name", sast(), map[string]any{"name": "scanner_sast_running"}},
		{
			"internal with its type and an empty expression", changed(sast(), func(c *ControlInput) { c.ControlType, c.Expression = new("internal"), new("") }),
			map[string]any{"name": "scanner_sast_running", "controlType": "internal", "expression": ""},
		},
		{"external that is not pinged", changed(vault(), func(c *ControlInput) { c.PingEnabled = new(false) }), silent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unconfirmed(t)
			client, got := serve(t, reply{field: "createComplianceRequirementsControl(", body: controlJSON})
			out, err := CreateControl(t.Context(), client, CreateControlInput{RequirementID: 11, ControlInput: tt.control})
			if err != nil {
				t.Fatalf("CreateControl() error = %v", err)
			}
			wantInput(t, (*got)[0], map[string]any{"complianceRequirementId": requirementGID, "params": tt.want})
			if want := (ControlWriteOutput{Control: wantRequirement().Controls[1]}); !reflect.DeepEqual(out, want) {
				t.Errorf("out = %+v, want %+v", out, want)
			}
		})
	}
}

// TestCreateControl_External_AsksFirst verifies that a control that has GitLab
// send projects out is refused with the question when there is nobody to ask,
// naming the host by its origin and never the secret or the rest of the
// address, and is sent once it is confirmed.
func TestCreateControl_External_AsksFirst(t *testing.T) {
	for name, control := range map[string]ControlInput{
		"pinged by default": vault(),
		"pinged on request": changed(vault(), func(c *ControlInput) { c.PingEnabled = new(true) }),
	} {
		t.Run(name, func(t *testing.T) {
			unconfirmed(t)
			client, _ := serve(t)
			_, err := CreateControl(t.Context(), client, CreateControlInput{RequirementID: 11, ControlInput: control})
			wantError(t, err, opControlCreate+": Send every project that carries the compliance framework to `https[:]//audit.example.com/...`?", "confirm=true")
			wantNoSecret(t, err)
		})
	}
	t.Run("confirmed", func(t *testing.T) {
		confirmed(t)
		client, got := serve(t, reply{field: "createComplianceRequirementsControl(", body: controlJSON})
		if _, err := CreateControl(t.Context(), client, CreateControlInput{RequirementID: 11, ControlInput: vault()}); err != nil {
			t.Fatalf("CreateControl() error = %v", err)
		}
		wantInput(t, (*got)[0], map[string]any{"complianceRequirementId": requirementGID, "params": vaultSent()})
	})
}

// TestUpdateControl_ChangesThatSendNothingOut_AskNothing verifies what an
// update sends when it leaves alone where the control sends projects.
func TestUpdateControl_ChangesThatSendNothingOut_AskNothing(t *testing.T) {
	tests := []struct {
		name   string
		change func(*ControlInput)
		want   map[string]any
	}{
		{"name alone", func(*ControlInput) {}, map[string]any{}},
		{"internal", func(c *ControlInput) { c.ControlType = new("internal") }, map[string]any{"controlType": "internal"}},
		{"expression", func(c *ControlInput) { c.Expression = new("{}") }, map[string]any{"expression": "{}"}},
		{"no external name", func(c *ControlInput) { c.ExternalControlName = new("") }, map[string]any{"externalControlName": ""}},
		{"ping off", func(c *ControlInput) { c.PingEnabled = new(false) }, map[string]any{"pingEnabled": false}},
		{
			"external with ping off", func(c *ControlInput) { c.ControlType, c.PingEnabled = new("external"), new(false) },
			map[string]any{"controlType": "external", "pingEnabled": false},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unconfirmed(t)
			client, got := serve(t, reply{field: "updateComplianceRequirementsControl(", body: controlJSON})
			out, err := UpdateControl(t.Context(), client, UpdateControlInput{ControlID: 22, ControlInput: changed(sast(), tt.change)})
			if err != nil {
				t.Fatalf("UpdateControl() error = %v", err)
			}
			tt.want["name"] = "scanner_sast_running"
			wantInput(t, (*got)[0], map[string]any{"id": controlGID, "params": tt.want})
			if out.ID != 22 {
				t.Errorf("ID = %d, want 22", out.ID)
			}
		})
	}
}

// TestUpdateControl_DeliveryChanges_AskFirst verifies that an update that
// changes where a control sends projects, turns it on or replaces its secret
// asks first and says which of them it does.
func TestUpdateControl_DeliveryChanges_AskFirst(t *testing.T) {
	const asked = opControlUpdate + ": Change where compliance control 22 sends the projects that carry its framework, or the secret that signs them? This call "
	tests := []struct {
		name   string
		change func(*ControlInput)
		want   string
	}{
		{"address", func(c *ControlInput) { c.ExternalURL = new("https://new.example.com/hidden") }, "points it at `https[:]//new.example.com/...`. "},
		{"secret", func(c *ControlInput) { c.SecretToken = new("s3cr3t") }, "replaces its shared secret, which cannot be read back. "},
		{"made external", func(c *ControlInput) { c.ControlType = new("external") }, "has GitLab send them to the address the control holds. "},
		{"ping on", func(c *ControlInput) { c.PingEnabled = new(true) }, "has GitLab send them to the address the control holds. "},
		{
			"address and secret", func(c *ControlInput) {
				c.ControlType, c.ExternalURL, c.SecretToken = new("external"), new("https://new.example.com/hidden"), new("s3cr3t")
			},
			"points it at `https[:]//new.example.com/...` and replaces its shared secret, which cannot be read back. ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unconfirmed(t)
			client, _ := serve(t)
			_, err := UpdateControl(t.Context(), client, UpdateControlInput{ControlID: 22, ControlInput: changed(ControlInput{Name: "external_control"}, tt.change)})
			wantError(t, err, asked+tt.want, "confirm=true")
			wantNoSecret(t, err)
		})
	}
}

// TestControlWrites_SaidBesideTheControl_IsAWarning verifies that an error
// GitLab wrote beside a control it did answer is kept.
func TestControlWrites_SaidBesideTheControl_IsAWarning(t *testing.T) {
	client, _ := serve(t, reply{
		field: "updateComplianceRequirementsControl(",
		body:  controlJSON[:len(controlJSON)-1] + `,"errors":[{"message":"a field failed"}]}`,
	})
	out, err := UpdateControl(t.Context(), client, UpdateControlInput{ControlID: 22, ControlInput: sast()})
	if err != nil {
		t.Fatalf("UpdateControl() error = %v", err)
	}
	wantWarnings(t, out.Warnings, "GitLab wrote the control and said this beside it: ")
}

// TestControlWrites_BadInput_IsRefusedBeforeAnyRequest verifies that what
// GitLab would refuse, or store and never use, is refused by name.
func TestControlWrites_BadInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	create := func(control ControlInput) call {
		return with(CreateControl, CreateControlInput{RequirementID: 11, ControlInput: control})
	}
	wantRefusals(t, []refusal{
		{"create without a requirement", with(CreateControl, CreateControlInput{ControlInput: sast()}), "requirement_id"},
		{"create without a name", create(ControlInput{Name: " "}), "name is required"},
		{"create of an unknown type", create(ControlInput{Name: "n", ControlType: new("EXTERNAL")}), `invalid control_type "EXTERNAL", must be one of: internal, external`},
		{"create external without an address", create(changed(vault(), func(c *ControlInput) { c.ExternalURL = nil })), "external_url is required"},
		{"create external with a blank address", create(changed(vault(), func(c *ControlInput) { c.ExternalURL = new(" ") })), "external_url is required"},
		{"create external without a secret", create(changed(vault(), func(c *ControlInput) { c.SecretToken = nil })), "secret_token is required"},
		{"create internal with an address", create(ControlInput{Name: "n", ExternalURL: new("https://a.example")}), "external_url belongs to an external control"},
		{"create internal with a secret", create(ControlInput{Name: "n", ControlType: new("internal"), SecretToken: new("s")}), "secret_token belongs to an external control"},
		{"create internal with an external name", create(ControlInput{Name: "n", ExternalControlName: new("Vault")}), "external_control_name belongs to an external control"},
		{"update without an ID", with(UpdateControl, UpdateControlInput{ControlInput: sast()}), "control_id"},
		{"update without a name", with(UpdateControl, UpdateControlInput{ControlID: 22}), "name is required"},
		{"update to an unknown type", with(UpdateControl, UpdateControlInput{ControlID: 22, Name: "n", ControlType: new("")}), "invalid control_type"},
		{"delete without an ID", with(DeleteControl, DeleteControlInput{}), "control_id"},
	})
}

// TestControlInputs_CredentialsAreHiddenFromAPreview holds the four inputs
// that take a control to what a safe-mode preview and a log may show: the host
// and the path of an external control's address, never the user info, the query
// values or the fragment a service may take its key in, and never the secret.
func TestControlInputs_CredentialsAreHiddenFromAPreview(t *testing.T) {
	control := func(address, secret string) map[string]any {
		return map[string]any{"name": "external_control", "external_url": address, "secret_token": secret}
	}
	const sent = "https://bot:hunter2@audit.example.com/hook?key=hidden#token"
	want := control(toolutil.RedactSecretParams(reflect.TypeFor[struct {
		URL string `json:"url" secret:"url"`
	}](), map[string]any{"url": sent})["url"].(string), toolutil.RedactedSecretValue)
	for _, tt := range []struct {
		name   string
		input  reflect.Type
		params map[string]any
		want   map[string]any
	}{
		{"create control", reflect.TypeFor[CreateControlInput](), control(sent, "s3cr3t"), want},
		{"update control", reflect.TypeFor[UpdateControlInput](), control(sent, "s3cr3t"), want},
		{"create requirement", reflect.TypeFor[CreateRequirementInput](), map[string]any{"controls": []any{control(sent, "s3cr3t")}}, map[string]any{"controls": []any{want}}},
		{"update requirement", reflect.TypeFor[UpdateRequirementInput](), map[string]any{"controls": []any{control(sent, "s3cr3t")}}, map[string]any{"controls": []any{want}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			shown := toolutil.RedactSecretParams(tt.input, tt.params)
			if !reflect.DeepEqual(shown, tt.want) {
				t.Errorf("a preview shows %v, want %v", shown, tt.want)
			}
			text := fmt.Sprint(shown)
			for _, hidden := range []string{"bot", "hunter2", "hidden", "#token", "s3cr3t"} {
				if strings.Contains(text, hidden) {
					t.Errorf("a preview shows %q in %s", hidden, text)
				}
			}
			if !strings.Contains(text, "audit.example.com/hook") {
				t.Errorf("a preview shows %s, want the host and the path of the address", text)
			}
		})
	}
}

// TestDeleteControl_NamesWhatItDeleted verifies the ID a delete sends and the
// confirmation it answers.
func TestDeleteControl_NamesWhatItDeleted(t *testing.T) {
	client, got := serve(t, reply{field: "destroyComplianceRequirementsControl(", body: `{"data":{"payload":{"errors":[]}}}`})
	out, err := DeleteControl(t.Context(), client, DeleteControlInput{ControlID: 22})
	if err != nil {
		t.Fatalf("DeleteControl() error = %v", err)
	}
	wantInput(t, (*got)[0], map[string]any{"id": controlGID})
	if want := (toolutil.DeleteOutput{Status: "success", Message: "Successfully deleted compliance control 22."}); !reflect.DeepEqual(out, want) {
		t.Errorf("out = %+v, want %+v", out, want)
	}
}
