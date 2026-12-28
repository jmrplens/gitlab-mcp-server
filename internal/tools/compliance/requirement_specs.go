// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs of the requirements and their controls.
const (
	actionRequirementCreate = "compliance.requirement_create"
	actionRequirementUpdate = "compliance.requirement_update"
	actionRequirementDelete = "compliance.requirement_delete"
	actionControlLibrary    = "compliance.control_library_list"
	actionControlCreate     = "compliance.control_create"
	actionControlUpdate     = "compliance.control_update"
	actionControlDelete     = "compliance.control_delete"
)

// externalUsage is what the writes that can create an external control say.
const externalUsage = "An external control has GitLab send every project that carries the framework to the host in its external_url, so it needs confirm=true (or an approved elicitation prompt): pass it only after the user approves. With ping_enabled=false GitLab sends that host nothing, so such a control asks nothing, and neither does an internal one."

// expressionUsage says from which release GitLab writes the expression of an
// internal control given by its name alone.
const expressionUsage = "Before GitLab 19.4 an internal control needs its expression as well, which compliance.control_library_list returns beside the name."

// requirementSpecs returns the specs of the requirements and their controls.
func requirementSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		requirementCreateSpec(toolutil.RouteAction(client, CreateRequirement)),
		requirementUpdateSpec(toolutil.RouteAction(client, UpdateRequirement)),
		requirementDeleteSpec(toolutil.DestructiveAction(client, DeleteRequirement)),
		controlLibrarySpec(toolutil.RouteAction(client, ListControlLibrary)),
		controlCreateSpec(toolutil.RouteAction(client, CreateControl)),
		controlUpdateSpec(toolutil.RouteAction(client, UpdateControl)),
		controlDeleteSpec(toolutil.DestructiveAction(client, DeleteControl)),
	}
}

// controlTypes closes the type of a control, at the path a write takes it.
func controlTypes(path string) []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride(path, controlInternal, controlExternal)}
}

// requirementIDGuidance says where a requirement's ID comes from.
func requirementIDGuidance() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "compliance_requirement_id",
		ValueSource:      "Numeric id of a requirement (from the requirements of compliance.framework_get).",
		ExampleBinding:   "params.requirement_id:4",
		CommonConfusions: []string{"The framework's ID is another number. GitLab has no list of requirements outside their framework."},
	}
}

// controlIDGuidance says where a control's ID comes from.
func controlIDGuidance() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "compliance_control_id",
		ValueSource:      "Numeric id of a control (from the controls of a requirement in compliance.framework_get).",
		ExampleBinding:   "params.control_id:9",
		CommonConfusions: []string{"The id of a check in compliance.control_library_list, such as scanner_sast_running, is the name of a control, not its ID."},
	}
}

// controlNameGuidance says what the name of a control is.
func controlNameGuidance() toolutil.ParameterGuidance {
	return toolutil.ParameterGuidance{
		SemanticRole:     "compliance_control_name",
		ValueSource:      "id of a check (from compliance.control_library_list), or external_control for an external control.",
		ExampleBinding:   "params.name:'scanner_sast_running'",
		CommonConfusions: []string{"It is not a title of your own. external_control_name holds the title of an external control."},
	}
}

func requirementCreateSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_requirement_create", editionUltimate,
		"add a requirement to a compliance framework", "create a compliance requirement", "require SAST in a compliance framework")
	opts.Usage = "Add a requirement to a compliance framework, with up to 5 controls that check it. Take the name of an internal control from compliance.control_library_list. " + expressionUsage + " " + externalUsage + " " + groupRoleUsage + " " + releases[opRequirementCreate] + " " + experimentUsage
	opts.RelatedActions = []string{actionControlLibrary, actionFrameworkGet, actionControlCreate, actionRequirementUpdate}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"framework_id": frameworkIDGuidance()}
	opts.InputSchemaOverrides = controlTypes("controls.control_type")
	opts.IndividualTool.Description = "Add a requirement to a compliance framework. Returns: the requirement's id, global id, name, description and controls, and warnings for what GitLab does not show. See also: gitlab_compliance_control_library_list, gitlab_compliance_framework_get."
	return toolutil.NewCreateActionSpec("requirement_create", route, opts)
}

func requirementUpdateSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_requirement_update", editionUltimate,
		"rename a compliance requirement", "replace the controls of a compliance requirement")
	opts.Usage = "Change a compliance requirement: a field left out stays as it is. controls is the whole set after the call, and GitLab deletes the controls it leaves out with the status and the violations recorded for them, so it needs confirm=true (or an approved elicitation prompt): pass it only after the user approves. Read the current ones with compliance.framework_get first. An update of the name or the description asks nothing, and compliance.control_create adds a control and deletes none. " + groupRoleUsage + " " + releases[opRequirementUpdate] + " " + experimentUsage
	opts.RelatedActions = []string{actionFrameworkGet, actionControlCreate, actionControlUpdate, actionRequirementDelete}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"requirement_id": requirementIDGuidance()}
	opts.InputSchemaOverrides = controlTypes("controls.control_type")
	opts.IndividualTool.Description = "Update a compliance requirement and, if given, replace its controls. Returns: the requirement's id, global id, name, description and controls, and warnings for what GitLab does not show. See also: gitlab_compliance_framework_get, gitlab_compliance_control_create."
	return toolutil.NewUpdateActionSpec("requirement_update", route, opts)
}

func requirementDeleteSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_requirement_delete", editionUltimate,
		"delete a compliance requirement", "remove a requirement from a compliance framework")
	opts.Usage = "Permanently delete a compliance requirement with its controls, and the status and violations GitLab recorded for them in every project. " + groupRoleUsage + " " + experimentUsage
	opts.RelatedActions = []string{actionFrameworkGet, actionRequirementUpdate, actionControlDelete}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"requirement_id": requirementIDGuidance()}
	opts.IndividualTool.Description = "Delete a compliance requirement permanently. Returns: a confirmation naming the requirement. See also: gitlab_compliance_framework_get, gitlab_compliance_requirement_update."
	return toolutil.NewDeleteActionSpec("requirement_delete", route, opts)
}

func controlLibrarySpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_control_library_list", editionUltimate,
		"library of compliance controls", "predefined compliance controls", "names of the compliance controls")
	opts.Tags = append(opts.Tags, "controls")
	opts.Usage = "List every check this GitLab release can run for a compliance requirement, whole and without pages: its id, which is the name of an internal control, what it looks at in words, and its expression as the JSON text compliance.control_create takes. The list grows with each release."
	opts.RelatedActions = []string{actionControlCreate, actionRequirementCreate, actionFrameworkGet}
	opts.IndividualTool.Description = "List the checks GitLab can run for a compliance requirement. Returns: id, name and expression per check. See also: gitlab_compliance_control_create, gitlab_compliance_requirement_create."
	return toolutil.NewReadActionSpec("control_library_list", route, opts)
}

func controlCreateSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_control_create", editionUltimate,
		"add a control to a compliance requirement", "create an external compliance control", "check a compliance requirement automatically")
	opts.Usage = "Add one control to a compliance requirement and keep the ones it has, up to 5. An internal control needs only its name, from compliance.control_library_list. " + expressionUsage + " An external one needs name=external_control, control_type=external, external_url and secret_token. " + externalUsage + " " + groupRoleUsage + " " + releases[opControlCreate] + " " + experimentUsage
	opts.RelatedActions = []string{actionControlLibrary, actionFrameworkGet, actionControlUpdate, actionRequirementUpdate}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"requirement_id": requirementIDGuidance(), "name": controlNameGuidance()}
	opts.InputSchemaOverrides = controlTypes("control_type")
	opts.IndividualTool.Description = "Add a control to a compliance requirement. Returns: the control's id, global id, name, type, expression, external name and address, and whether GitLab pings it. See also: gitlab_compliance_control_library_list, gitlab_compliance_control_update."
	return toolutil.NewCreateActionSpec("control_create", route, opts)
}

func controlUpdateSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_control_update", editionUltimate,
		"change a compliance control", "change the secret of an external compliance control", "stop pinging an external compliance control")
	opts.Usage = "Change one control of a compliance requirement: a field left out stays as it is, but GitLab requires name, so send the one it has to keep it. To make an internal control run another check, send the new name with its expression, or with an empty expression from GitLab 19.4 on. external_url, secret_token, control_type=external and ping_enabled=true change where GitLab sends projects or the secret that signs them, so each needs confirm=true (or an approved elicitation prompt): pass it only after the user approves. " + groupRoleUsage + " " + releases[opControlUpdate] + " " + experimentUsage
	opts.RelatedActions = []string{actionFrameworkGet, actionControlLibrary, actionControlDelete, actionControlCreate}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"control_id": controlIDGuidance(), "name": controlNameGuidance()}
	opts.InputSchemaOverrides = controlTypes("control_type")
	opts.IndividualTool.Description = "Update a control of a compliance requirement. Returns: the control's id, global id, name, type, expression, external name and address, and whether GitLab pings it. See also: gitlab_compliance_framework_get, gitlab_compliance_control_library_list."
	return toolutil.NewUpdateActionSpec("control_update", route, opts)
}

func controlDeleteSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := options("gitlab_compliance_control_delete", editionUltimate,
		"delete a compliance control", "remove a control from a compliance requirement")
	opts.Usage = "Permanently delete one control of a compliance requirement, with the status and violations GitLab recorded for it in every project. " + groupRoleUsage + " " + experimentUsage
	opts.RelatedActions = []string{actionFrameworkGet, actionControlUpdate, actionRequirementUpdate}
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{"control_id": controlIDGuidance()}
	opts.IndividualTool.Description = "Delete a control of a compliance requirement permanently. Returns: a confirmation naming the control. See also: gitlab_compliance_framework_get, gitlab_compliance_control_update."
	return toolutil.NewDeleteActionSpec("control_delete", route, opts)
}
