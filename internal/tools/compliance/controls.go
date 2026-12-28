// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// queryControlLibrary reads the checks this GitLab release can run. An
// expression is one of three types with the same fields, whose value has
// another type in each, so each value is read under a name of its own.
const queryControlLibrary = `
query {
  complianceRequirementControls {
    controlExpressions {
      id name
      expression {
        ... on BooleanExpression { field operator booleanValue: value }
        ... on IntegerExpression { field operator integerValue: value }
        ... on StringExpression { field operator stringValue: value }
      }
    }
  }
}`

// The mutations of a control.
const (
	mutationCreateControl = `
mutation($input: CreateComplianceRequirementsControlInput!) {
  payload: createComplianceRequirementsControl(input: $input) {
    object: requirementsControl { id name controlType expression externalControlName externalUrl pingEnabled }
    errors
  }
}`
	mutationUpdateControl = `
mutation($input: UpdateComplianceRequirementsControlInput!) {
  payload: updateComplianceRequirementsControl(input: $input) {
    object: requirementsControl { id name controlType expression externalControlName externalUrl pingEnabled }
    errors
  }
}`
	mutationDeleteControl = `
mutation($input: DestroyComplianceRequirementsControlInput!) {
  payload: destroyComplianceRequirementsControl(input: $input) {
    errors
  }
}`
)

// The labels the control actions report their errors under.
const (
	opControlLibrary = "list_compliance_control_library"
	opControlCreate  = "create_compliance_control"
	opControlUpdate  = "update_compliance_control"
	opControlDelete  = "delete_compliance_control"
)

// objectControl is what the control writes return, in a reader's words.
const objectControl = "compliance control"

// The types of a control: a check GitLab runs, or one a service answers.
const (
	controlInternal = "internal"
	controlExternal = "external"
)

// What a caller can check when a control action is refused or answers nothing.
const (
	hintLibrary = "the checks GitLab can run need a GitLab with compliance requirements, which are part of the Ultimate license"
	hintControl = "take the name and the expression of an internal control from compliance.control_library_list. The names, addresses and external names of the controls of a requirement are unique in it. " + roleNote
)

// ControlInput is one control as a write takes it. A field left out is
// GitLab's to choose in a new control and stays as it is in one that exists.
type ControlInput struct {
	Name                string  `json:"name"                            jsonschema:"For an internal control, the id of a check from compliance.control_library_list. For an external one, external_control,required"`
	ControlType         *string `json:"control_type,omitempty"          jsonschema:"internal for a check GitLab runs, external for one a service of yours answers. GitLab creates an internal control when it is omitted"`
	Expression          *string `json:"expression,omitempty"            jsonschema:"What an internal control checks, as the JSON text compliance.control_library_list returns for its name, up to 255 characters. From GitLab 19.4 an empty one makes GitLab write the expression of the name, as leaving it out of a new control does. An earlier release refuses both"`
	ExternalControlName *string `json:"external_control_name,omitempty" jsonschema:"Name to show for an external control, up to 255 characters and unique in the requirement"`
	ExternalURL         *string `json:"external_url,omitempty"          jsonschema:"Address of the service of an external control. GitLab posts the details of every project that carries the framework there, unless ping_enabled is false" secret:"url"`
	SecretToken         *string `json:"secret_token,omitempty"          jsonschema:"Secret GitLab signs its requests to an external control with, up to 240 characters. GitLab never returns it. Treat as secret: do not log or store it, and redact it in telemetry/errors" secret:"true"`
	PingEnabled         *bool   `json:"ping_enabled,omitempty"          jsonschema:"Whether GitLab sends the projects to an external control each time it evaluates them, about every 12 hours. GitLab turns it on for a new control when it is omitted"`
}

// CreateControlInput holds the control to add to a requirement.
type CreateControlInput struct {
	RequirementID int64 `json:"requirement_id" jsonschema:"Numeric ID of the requirement to add the control to (from the requirements of compliance.framework_get),required"`
	ControlInput
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms sending the projects that carry the framework to the host in external_url. Pass true only after the user approves that. Only required for an external control, unless it has ping_enabled=false. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// UpdateControlInput holds what to change of a control. A field left out is
// left as it is.
type UpdateControlInput struct {
	ControlID int64 `json:"control_id" jsonschema:"Numeric ID of the control to change (from the requirements of compliance.framework_get),required"`
	ControlInput
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms changing where an external control sends the projects that carry the framework, or the secret that signs them. Pass true only after the user approves that. Only required with external_url, secret_token, control_type=external or ping_enabled=true. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// DeleteControlInput names the control to delete.
type DeleteControlInput struct {
	ControlID int64 `json:"control_id" jsonschema:"Numeric ID of the control to delete (from the requirements of compliance.framework_get),required"`
}

// ControlLibraryInput takes nothing: GitLab answers the library whole.
type ControlLibraryInput struct{}

// LibraryControl is one check GitLab can run for a requirement.
type LibraryControl struct {
	ID         string `json:"id"         jsonschema:"Name to give an internal control that runs this check"`
	Name       string `json:"name"       jsonschema:"What the check looks at, in words"`
	Expression string `json:"expression" jsonschema:"What the check compares, as the JSON text the expression of a control takes"`
}

// ControlLibraryOutput is every check this GitLab release can run.
type ControlLibraryOutput struct {
	toolutil.HintableOutput
	Controls []LibraryControl `json:"controls"`
}

// ControlWriteOutput is a control after a write.
type ControlWriteOutput struct {
	toolutil.HintableOutput
	Control
	Warnings []string `json:"warnings,omitempty" jsonschema:"What GitLab said beside the control it wrote"`
}

// gqlLibrary is the data of [queryControlLibrary].
type gqlLibrary struct {
	Library *struct {
		Expressions []gqlLibraryControl `json:"controlExpressions"`
	} `json:"complianceRequirementControls"`
}

// gqlLibraryControl is a check of the library. The value of its expression is
// under the name of its type and the other two are absent.
type gqlLibraryControl struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Expression struct {
		Field        string  `json:"field"`
		Operator     string  `json:"operator"`
		BooleanValue *bool   `json:"booleanValue"`
		IntegerValue *int64  `json:"integerValue"`
		StringValue  *string `json:"stringValue"`
	} `json:"expression"`
}

// output converts a check, its expression written as the text a control takes.
func (c gqlLibraryControl) output() LibraryControl {
	expression := struct {
		Field    string `json:"field"`
		Operator string `json:"operator"`
		Value    any    `json:"value"`
	}{Field: c.Expression.Field, Operator: c.Expression.Operator}
	if c.Expression.BooleanValue != nil {
		expression.Value = *c.Expression.BooleanValue
	}
	if c.Expression.IntegerValue != nil {
		expression.Value = *c.Expression.IntegerValue
	}
	if c.Expression.StringValue != nil {
		expression.Value = *c.Expression.StringValue
	}
	// encoding/json would write an operator such as >= as an escape.
	text, _ := jsonv2.Marshal(expression) //nolint:errchkjson // it fails for text that is not UTF-8 alone, which a decoded answer never holds
	return LibraryControl{ID: c.ID, Name: c.Name, Expression: string(text)}
}

// external reports whether the call writes the control as an external one.
func (c ControlInput) external() bool {
	return c.ControlType != nil && *c.ControlType == controlExternal
}

// sends reports whether GitLab posts projects to the control's address once it
// is written: an external one it was not told to leave alone.
func (c ControlInput) sends() bool {
	return c.external() && (c.PingEnabled == nil || *c.PingEnabled)
}

// fields is the control as GitLab takes it, with the fields the caller gave.
func (c ControlInput) fields() map[string]any {
	fields := map[string]any{"name": c.Name}
	setGiven(fields, map[string]*string{
		"controlType":         c.ControlType,
		"expression":          c.Expression,
		"externalControlName": c.ExternalControlName,
		"externalUrl":         c.ExternalURL,
		"secretToken":         c.SecretToken,
	})
	if c.PingEnabled != nil {
		fields["pingEnabled"] = *c.PingEnabled
	}
	return fields
}

// validate refuses what no control may be: one with no name, or of a type
// GitLab does not have.
func (c ControlInput) validate() error {
	if _, err := requirePath("name", c.Name); err != nil {
		return err
	}
	if c.ControlType != nil && *c.ControlType != controlInternal && *c.ControlType != controlExternal {
		return toolutil.ErrInvalidEnum("control_type", *c.ControlType, []string{controlInternal, controlExternal})
	}
	return nil
}

// validateNew refuses what a control GitLab is to create may not be.
//
// isNew is false for a control of a list that may be one the requirement has
// already, which keeps the secret it holds.
//
// A field of an external control in one that is not external is refused, since
// GitLab stores it and never uses it: the caller asked for a check by a
// service and would be left with none.
func (c ControlInput) validateNew(isNew bool) error {
	if err := c.validate(); err != nil {
		return err
	}
	if c.external() {
		if blank(c.ExternalURL) {
			return errors.New("external_url is required for an external control")
		}
		if isNew && blank(c.SecretToken) {
			return errors.New("secret_token is required for an external control")
		}
		return nil
	}
	for _, field := range []struct {
		name  string
		value *string
	}{{"external_url", c.ExternalURL}, {"secret_token", c.SecretToken}, {"external_control_name", c.ExternalControlName}} {
		if field.value != nil {
			return fmt.Errorf("%s belongs to an external control: send control_type=external with it", field.name)
		}
	}
	return nil
}

// label is the name the call gives the control, for a question.
func (c ControlInput) label() string {
	if blank(c.ExternalControlName) {
		return c.Name
	}
	return *c.ExternalControlName
}

// blank reports whether a text was left out or holds nothing.
func blank(value *string) bool {
	return value == nil || strings.TrimSpace(*value) == ""
}

// externalHosts is where GitLab sends projects for the given controls, each
// host once and as its origin alone, or nothing when it sends none.
func externalHosts(controls ...ControlInput) string {
	var hosts []string
	for _, control := range controls {
		if !control.sends() {
			continue
		}
		host := toolutil.ConsentURLOrigin(*control.ExternalURL)
		if !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	return strings.Join(hosts, ", ")
}

// confirmExternalControls asks before a call creates external controls.
//
// A new control is no more destructive than a new webhook, but GitLab posts
// each project that carries the framework to its host from then on, and
// deleting the control does not recall what was sent. The question shows each
// host as its origin and never the secret.
func confirmExternalControls(ctx context.Context, op string, controls ...ControlInput) error {
	hosts := externalHosts(controls...)
	if hosts == "" {
		return nil
	}
	return toolutil.ConfirmGuardedCall(ctx, op, toolutil.ComplianceControlDeliveryConfirmID,
		i18n.New(i18n.ConfirmComplianceExternalControl, i18n.S("hosts", hosts)),
		"the user declined sending projects to an outside service; send the call without the external control")
}

// confirmControlDelivery asks before an update changes where a control sends
// projects, whether it sends them, or the secret that signs them. The
// arguments alone decide, since GitLab has no read of one control by its ID.
func confirmControlDelivery(ctx context.Context, input UpdateControlInput) error {
	var changes []i18n.Message
	if input.ExternalURL != nil {
		changes = append(changes, i18n.New(i18n.ConfirmStatusCheckURL, i18n.S("url", toolutil.ConsentURLOrigin(*input.ExternalURL))))
	} else if input.sends() || (input.PingEnabled != nil && *input.PingEnabled) {
		changes = append(changes, i18n.New(i18n.ConfirmComplianceControlSends))
	}
	if input.SecretToken != nil {
		changes = append(changes, i18n.New(i18n.ConfirmStatusCheckSecret))
	}
	if len(changes) == 0 {
		return nil
	}
	return toolutil.ConfirmGuardedCall(ctx, opControlUpdate, toolutil.ComplianceControlDeliveryConfirmID,
		i18n.New(i18n.ConfirmComplianceControl,
			i18n.S("control", strconv.FormatInt(input.ControlID, 10)),
			i18n.L("changes", changes...)),
		"the user declined changing where the control sends projects or its secret; send the update without external_url, secret_token, control_type=external and ping_enabled=true")
}

// ListControlLibrary returns every check this GitLab release can run.
func ListControlLibrary(ctx context.Context, client *gitlabclient.Client, _ ControlLibraryInput) (ControlLibraryOutput, error) {
	data, said, err := read[gqlLibrary](ctx, client, opControlLibrary, queryControlLibrary, map[string]any{})
	if err != nil {
		return ControlLibraryOutput{}, err
	}
	if data.Library == nil {
		return ControlLibraryOutput{}, missing(opControlLibrary, hintLibrary, said)
	}
	out := ControlLibraryOutput{Controls: make([]LibraryControl, 0, len(data.Library.Expressions))}
	for _, control := range data.Library.Expressions {
		out.Controls = append(out.Controls, control.output())
	}
	return out, nil
}

// CreateControl adds a control to a requirement. An external one is confirmed
// first, as [confirmExternalControls] says.
func CreateControl(ctx context.Context, client *gitlabclient.Client, input CreateControlInput) (ControlWriteOutput, error) {
	if input.RequirementID <= 0 {
		return ControlWriteOutput{}, toolutil.ErrRequiredInt64(opControlCreate, "requirement_id")
	}
	if invalid := input.validateNew(true); invalid != nil {
		return ControlWriteOutput{}, fmt.Errorf("%s: %w", opControlCreate, invalid)
	}
	if declined := confirmExternalControls(ctx, opControlCreate, input.ControlInput); declined != nil {
		return ControlWriteOutput{}, declined
	}
	return writeControl(ctx, client, opControlCreate, mutationCreateControl,
		map[string]any{"complianceRequirementId": toolutil.FormatGID(gidRequirement, input.RequirementID), "params": input.fields()})
}

// UpdateControl changes a control. One that changes where it sends projects,
// or the secret that signs them, is confirmed first.
func UpdateControl(ctx context.Context, client *gitlabclient.Client, input UpdateControlInput) (ControlWriteOutput, error) {
	if input.ControlID <= 0 {
		return ControlWriteOutput{}, toolutil.ErrRequiredInt64(opControlUpdate, "control_id")
	}
	if invalid := input.validate(); invalid != nil {
		return ControlWriteOutput{}, fmt.Errorf("%s: %w", opControlUpdate, invalid)
	}
	if declined := confirmControlDelivery(ctx, input); declined != nil {
		return ControlWriteOutput{}, declined
	}
	return writeControl(ctx, client, opControlUpdate, mutationUpdateControl,
		map[string]any{"id": toolutil.FormatGID(gidControl, input.ControlID), "params": input.fields()})
}

// writeControl sends either control write and converts the control it returns.
func writeControl(ctx context.Context, client *gitlabclient.Client, op, document string, input map[string]any) (ControlWriteOutput, error) {
	written, said, err := write[gqlControl](ctx, client, op, objectControl, hintControl, document, input)
	if err != nil {
		return ControlWriteOutput{}, err
	}
	return ControlWriteOutput{Control: written.output(), Warnings: saidBeside(op, "control", said)}, nil
}

// DeleteControl deletes a control with the status and the violations GitLab
// recorded for it.
func DeleteControl(ctx context.Context, client *gitlabclient.Client, input DeleteControlInput) (toolutil.DeleteOutput, error) {
	if input.ControlID <= 0 {
		return toolutil.DeleteOutput{}, toolutil.ErrRequiredInt64(opControlDelete, "control_id")
	}
	if err := destroy(ctx, client, opControlDelete, roleNote, mutationDeleteControl, toolutil.FormatGID(gidControl, input.ControlID)); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult(fmt.Sprintf("compliance control %d", input.ControlID))
	return out, nil
}
