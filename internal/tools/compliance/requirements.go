// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The mutations of a requirement. Each takes the controls beside the params,
// where GitLab reads them: the list the params may hold as well is never
// looked at.
const (
	mutationCreateRequirement = `
mutation($input: CreateComplianceRequirementInput!) {
  payload: createComplianceRequirement(input: $input) {
    object: requirement {
      id name description
      complianceRequirementsControls {
        nodes { id name controlType expression externalControlName externalUrl pingEnabled }
      }
    }
    errors
  }
}`
	mutationUpdateRequirement = `
mutation($input: UpdateComplianceRequirementInput!) {
  payload: updateComplianceRequirement(input: $input) {
    object: requirement {
      id name description
      complianceRequirementsControls {
        nodes { id name controlType expression externalControlName externalUrl pingEnabled }
      }
    }
    errors
  }
}`
	mutationDeleteRequirement = `
mutation($input: DestroyComplianceRequirementInput!) {
  payload: destroyComplianceRequirement(input: $input) {
    errors
  }
}`
)

// The labels the requirement writes report their errors under.
const (
	opRequirementCreate = "create_compliance_requirement"
	opRequirementUpdate = "update_compliance_requirement"
	opRequirementDelete = "delete_compliance_requirement"
)

// objectRequirement is what the requirement writes return, in a reader's
// words.
const objectRequirement = "compliance requirement"

// maxControls is how many controls GitLab keeps in a requirement
// (ComplianceRequirementsControl::MAX_COMPLIANCE_CONTROLS_PER_REQUIREMENT_COUNT).
const maxControls = 5

// hintRequirement is what a caller can check when GitLab refuses a
// requirement.
const hintRequirement = "a framework holds up to 50 requirements, each with a name of its own, a description of up to 500 characters and up to 5 controls. Take the name and the expression of an internal control from compliance.control_library_list. " + roleNote

// CreateRequirementInput holds the fields of a new requirement.
type CreateRequirementInput struct {
	FrameworkID int64          `json:"framework_id"       jsonschema:"Numeric ID of the framework to add the requirement to (from compliance.framework_list),required"`
	Name        string         `json:"name"               jsonschema:"Name of the requirement, up to 255 characters and unique in the framework,required"`
	Description string         `json:"description"        jsonschema:"Description of the requirement, up to 500 characters,required"`
	Controls    []ControlInput `json:"controls,omitempty" jsonschema:"What GitLab checks for the requirement, at most 5 controls. A requirement with none has no status"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms sending the projects that carry the framework to the hosts of the external controls. Pass true only after the user approves that. Only required with an external control, unless it has ping_enabled=false. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// UpdateRequirementInput holds what to change of a requirement. A field left
// out is left as it is.
type UpdateRequirementInput struct {
	RequirementID int64          `json:"requirement_id"       jsonschema:"Numeric ID of the requirement to change (from the requirements of compliance.framework_get),required"`
	Name          *string        `json:"name,omitempty"        jsonschema:"New name of the requirement, up to 255 characters and unique in the framework"`
	Description   *string        `json:"description,omitempty" jsonschema:"New description of the requirement, up to 500 characters. GitLab refuses an empty one"`
	Controls      []ControlInput `json:"controls,omitempty"    jsonschema:"Every control the requirement is to have, at most 5. GitLab deletes the ones it has and the list leaves out, and an empty list deletes them all. It takes an external control for one it has by its external_url and an internal one by its name, and then changes only the fields given"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms replacing the controls of the requirement, which deletes the ones the list leaves out with the status and the violations GitLab recorded for them. Pass true only after the user approves that. Only required with controls. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// DeleteRequirementInput names the requirement to delete.
type DeleteRequirementInput struct {
	RequirementID int64 `json:"requirement_id" jsonschema:"Numeric ID of the requirement to delete (from the requirements of compliance.framework_get),required"`
}

// RequirementWriteOutput is a requirement with its controls after a write.
type RequirementWriteOutput struct {
	toolutil.HintableOutput
	FrameworkRequirement
	Warnings []string `json:"warnings,omitempty" jsonschema:"What GitLab said beside the requirement it wrote, and what it does not show of it"`
}

// CreateRequirement adds a requirement to a framework, with its controls. One
// with external controls is confirmed first, as [confirmExternalControls]
// says.
func CreateRequirement(ctx context.Context, client *gitlabclient.Client, input CreateRequirementInput) (RequirementWriteOutput, error) {
	if input.FrameworkID <= 0 {
		return RequirementWriteOutput{}, toolutil.ErrRequiredInt64(opRequirementCreate, "framework_id")
	}
	if _, err := requirePath("name", input.Name); err != nil {
		return RequirementWriteOutput{}, err
	}
	if _, err := requirePath("description", input.Description); err != nil {
		return RequirementWriteOutput{}, err
	}
	if invalid := validateControls(input.Controls, true); invalid != nil {
		return RequirementWriteOutput{}, fmt.Errorf("%s: %w", opRequirementCreate, invalid)
	}
	if declined := confirmExternalControls(ctx, opRequirementCreate, input.Controls...); declined != nil {
		return RequirementWriteOutput{}, declined
	}
	fields := map[string]any{
		"complianceFrameworkId": toolutil.FormatGID(gidFramework, input.FrameworkID),
		"params":                map[string]any{"name": input.Name, "description": input.Description},
	}
	setControls(fields, input.Controls)
	return writeRequirement(ctx, client, opRequirementCreate, mutationCreateRequirement, fields)
}

// UpdateRequirement changes a requirement. One that gives its controls is
// confirmed first, since GitLab deletes every control the list leaves out.
func UpdateRequirement(ctx context.Context, client *gitlabclient.Client, input UpdateRequirementInput) (RequirementWriteOutput, error) {
	if input.RequirementID <= 0 {
		return RequirementWriteOutput{}, toolutil.ErrRequiredInt64(opRequirementUpdate, "requirement_id")
	}
	params := map[string]any{}
	setGiven(params, map[string]*string{"name": input.Name, "description": input.Description})
	if len(params) == 0 && input.Controls == nil {
		return RequirementWriteOutput{}, errors.New(opRequirementUpdate + ": nothing to change: give at least one of name, description or controls")
	}
	if invalid := validateControls(input.Controls, false); invalid != nil {
		return RequirementWriteOutput{}, fmt.Errorf("%s: %w", opRequirementUpdate, invalid)
	}
	if declined := confirmControlsReplaced(ctx, input); declined != nil {
		return RequirementWriteOutput{}, declined
	}
	fields := map[string]any{"id": toolutil.FormatGID(gidRequirement, input.RequirementID), "params": params}
	setControls(fields, input.Controls)
	return writeRequirement(ctx, client, opRequirementUpdate, mutationUpdateRequirement, fields)
}

// DeleteRequirement deletes a requirement with its controls and what GitLab
// recorded for them.
func DeleteRequirement(ctx context.Context, client *gitlabclient.Client, input DeleteRequirementInput) (toolutil.DeleteOutput, error) {
	if input.RequirementID <= 0 {
		return toolutil.DeleteOutput{}, toolutil.ErrRequiredInt64(opRequirementDelete, "requirement_id")
	}
	if err := destroy(ctx, client, opRequirementDelete, roleNote, mutationDeleteRequirement, toolutil.FormatGID(gidRequirement, input.RequirementID)); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult(fmt.Sprintf("compliance requirement %d", input.RequirementID))
	return out, nil
}

// validateControls refuses a list GitLab refuses whole, naming the control at
// fault by its place in it.
func validateControls(controls []ControlInput, isNew bool) error {
	if len(controls) > maxControls {
		return fmt.Errorf("controls holds %d controls and GitLab keeps at most %d in a requirement", len(controls), maxControls)
	}
	for i, control := range controls {
		if err := control.validateNew(isNew); err != nil {
			return fmt.Errorf("controls[%d]: %w", i, err)
		}
	}
	return nil
}

// setControls sends the controls the caller gave. No list leaves them as they
// are and an empty one is a requirement with none, so the two are told apart.
func setControls(fields map[string]any, controls []ControlInput) {
	if controls == nil {
		return
	}
	list := make([]map[string]any, 0, len(controls))
	for _, control := range controls {
		list = append(list, control.fields())
	}
	fields["controls"] = list
}

// confirmControlsReplaced asks before an update replaces the controls of a
// requirement. It asks whatever the list holds: GitLab has no read of one
// requirement by its ID, so which controls the call would delete is unknown
// here, and the question says so by naming the ones that stay.
func confirmControlsReplaced(ctx context.Context, input UpdateRequirementInput) error {
	if input.Controls == nil {
		return nil
	}
	requirement := strconv.FormatInt(input.RequirementID, 10)
	names := make([]string, 0, len(input.Controls))
	for _, control := range input.Controls {
		names = append(names, toolutil.EscapeConsentValue(control.label()))
	}
	controls := strings.Join(names, ", ")
	question := i18n.New(i18n.ConfirmComplianceControlsReplaced, i18n.S("requirement", requirement), i18n.S("controls", controls))
	if len(names) == 0 {
		question = i18n.New(i18n.ConfirmComplianceControlsRemoved, i18n.S("requirement", requirement))
	}
	if hosts := externalHosts(input.Controls...); hosts != "" {
		question = i18n.New(i18n.ConfirmComplianceControlsReplacedExternal,
			i18n.S("requirement", requirement), i18n.S("controls", controls), i18n.S("hosts", hosts))
	}
	return toolutil.ConfirmGuardedCall(ctx, opRequirementUpdate, toolutil.ComplianceControlsReplaceConfirmID, question,
		"the user declined replacing the controls of the requirement; send the update without controls, or add one with compliance.control_create, which deletes none")
}

// writeRequirement sends either requirement write and converts the requirement
// it returns.
func writeRequirement(ctx context.Context, client *gitlabclient.Client, op, document string, input map[string]any) (RequirementWriteOutput, error) {
	written, said, err := write[gqlRequirement](ctx, client, op, objectRequirement, hintRequirement, document, input)
	if err != nil {
		return RequirementWriteOutput{}, err
	}
	out := RequirementWriteOutput{FrameworkRequirement: written.output(), Warnings: saidBeside(op, "requirement", said)}
	if nulled := controlNulls(written.Controls); nulled > 0 {
		out.Warnings = append(out.Warnings, "GitLab does not show this credential every control of the requirement, so the ones listed may not be all it has")
	}
	return out, nil
}
