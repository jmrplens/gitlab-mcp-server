// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// queryListTemplates reads the templates GitLab ships, or one of them with the
// requirements it creates.
const queryListTemplates = `
query($id: ComplianceManagementFrameworksTemplateRegistryTemplateID, $withDefinition: Boolean!) {
  complianceFrameworkTemplates(id: $id) {
    id templateVersion name description color
    json @include(if: $withDefinition)
  }
}`

// mutationCreateFromTemplate creates a framework with a template's
// requirements and controls. The answer carries them, since GitLab reports no
// error for one it could not create.
const mutationCreateFromTemplate = `
mutation($input: CreateComplianceFrameworkFromTemplateInput!) {
  payload: createComplianceFrameworkFromTemplate(input: $input) {
    object: framework {
      id name description color default updatedAt namespaceId editPath
      complianceRequirements {
        nodes {
          id name description
          complianceRequirementsControls {
            nodes { id name controlType expression externalControlName externalUrl pingEnabled }
          }
        }
      }
    }
    errors
  }
}`

// The labels the template actions report their errors under.
const (
	opTemplateList       = "list_compliance_framework_templates"
	opCreateFromTemplate = "create_compliance_framework_from_template"
)

// gidTemplatePrefix opens the global ID of a template, which ends in its name
// rather than in a number.
const gidTemplatePrefix = "gid://gitlab/ComplianceManagement::Frameworks::TemplateRegistry::Template/"

// flagDefinition is the flag [queryListTemplates] puts a template's
// requirements behind, which only the read of one asks for.
const flagDefinition = "withDefinition"

// hintTemplate is what a caller can check when GitLab answers no template.
const hintTemplate = "verify template_id with compliance.framework_template_list, which lists the templates this GitLab release ships. GitLab has them from release 19.1"

// hintCreateFromTemplate is what a caller can check when GitLab refuses to
// create the framework.
const hintCreateFromTemplate = "GitLab refuses a name the group already uses, so give another with name, and a template it does not ship (compliance.framework_template_list lists them). GitLab has them from release 19.1. " + roleNote

// ListTemplatesInput selects one template, or none for every one.
type ListTemplatesInput struct {
	TemplateID string `json:"template_id,omitempty" jsonschema:"ID of one template, such as soc2, to read with the requirements and controls it creates. Omit it to list every template without them"`
}

// Template is one framework template.
type Template struct {
	ID           string                `json:"id"                     jsonschema:"ID of the template, such as soc2"`
	Version      int64                 `json:"version"`
	Name         string                `json:"name"`
	Description  string                `json:"description"`
	Color        string                `json:"color"`
	Requirements []TemplateRequirement `json:"requirements,omitempty" jsonschema:"What a framework made from the template requires. Only when one template is read"`
}

// TemplateRequirement is one requirement of a template with its controls.
type TemplateRequirement struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Controls    []TemplateControl `json:"controls,omitempty"`
}

// TemplateControl is one control of a template's requirement.
type TemplateControl struct {
	Name        string         `json:"name"`
	ControlType string         `json:"control_type"`
	Expression  map[string]any `json:"expression,omitempty"`
}

// ListTemplatesOutput is the templates of the release.
type ListTemplatesOutput struct {
	toolutil.HintableOutput
	Templates []Template `json:"templates"`
}

// CreateFromTemplateInput names a template and what to change of it.
type CreateFromTemplateInput struct {
	NamespacePath string  `json:"namespace_path"        jsonschema:"Full path of the top-level group the framework belongs to,required"`
	TemplateID    string  `json:"template_id"           jsonschema:"ID of the template, such as soc2 (from compliance.framework_template_list),required"`
	Name          *string `json:"name,omitempty"        jsonschema:"Name of the framework in place of the template's, unique in the group"`
	Description   *string `json:"description,omitempty" jsonschema:"Description of the framework in place of the template's"`
	Color         *string `json:"color,omitempty"       jsonschema:"Color of the framework's label in place of the template's, such as #1aaa55"`
	Default       *bool   `json:"default,omitempty"     jsonschema:"Give the framework to every project created in the group from now on"`
}

// CreateFromTemplateOutput is the framework with the requirements GitLab
// created and what it left out.
type CreateFromTemplateOutput struct {
	FrameworkWriteOutput
	Requirements []FrameworkRequirement `json:"requirements,omitempty" jsonschema:"Requirements the framework has, with their controls"`
}

// gqlTemplate is a template as [queryListTemplates] selects it.
type gqlTemplate struct {
	ID              string `json:"id"`
	TemplateVersion int64  `json:"templateVersion"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	Color           string `json:"color"`
	JSON            string `json:"json"`
}

// templatesData is the data of [queryListTemplates].
type templatesData struct {
	Templates []gqlTemplate `json:"complianceFrameworkTemplates"`
}

// gqlFrameworkFromTemplate is the framework the mutation returns.
type gqlFrameworkFromTemplate struct {
	gqlFramework
	Requirements *nodes[gqlRequirement] `json:"complianceRequirements"`
}

// output converts a template without its requirements.
func (t gqlTemplate) output() Template {
	return Template{
		ID:          strings.TrimPrefix(t.ID, gidTemplatePrefix),
		Version:     t.TemplateVersion,
		Name:        t.Name,
		Description: t.Description,
		Color:       t.Color,
	}
}

// templateGID is the global ID of a template, whether the caller gave its name
// or the global ID itself.
func templateGID(id string) string {
	return gidTemplatePrefix + strings.TrimPrefix(id, gidTemplatePrefix)
}

// ListTemplates returns the framework templates GitLab ships, or one of them
// with what it creates.
func ListTemplates(ctx context.Context, client *gitlabclient.Client, input ListTemplatesInput) (ListTemplatesOutput, error) {
	id := strings.TrimSpace(input.TemplateID)
	if id != "" {
		template, err := getTemplate(ctx, client, opTemplateList, id)
		if err != nil {
			return ListTemplatesOutput{}, err
		}
		return ListTemplatesOutput{Templates: []Template{template}}, nil
	}
	data, said, err := read[templatesData](ctx, client, opTemplateList, queryListTemplates, map[string]any{})
	if err != nil {
		return ListTemplatesOutput{}, err
	}
	if data.Templates == nil {
		return ListTemplatesOutput{}, missing(opTemplateList, hintTemplate, said)
	}
	out := ListTemplatesOutput{Templates: make([]Template, 0, len(data.Templates))}
	for _, template := range data.Templates {
		out.Templates = append(out.Templates, template.output())
	}
	return out, nil
}

// getTemplate reads one template with what it creates, which GitLab answers
// as the JSON document it ships.
func getTemplate(ctx context.Context, client *gitlabclient.Client, op, id string) (Template, error) {
	data, said, err := read[templatesData](ctx, client, op, queryListTemplates, map[string]any{"id": templateGID(id)}, flagDefinition)
	if err != nil {
		return Template{}, err
	}
	if len(data.Templates) == 0 {
		return Template{}, missing(op, hintTemplate, said)
	}
	var definition struct {
		Requirements []TemplateRequirement `json:"requirements"`
	}
	if err = json.Unmarshal([]byte(data.Templates[0].JSON), &definition); err != nil {
		return Template{}, fmt.Errorf("%s: GitLab answered the template with a definition that is not the JSON it documents: %w", op, err)
	}
	template := data.Templates[0].output()
	template.Requirements = definition.Requirements
	return template, nil
}

// CreateFrameworkFromTemplate creates a framework with the requirements and
// controls of a template.
func CreateFrameworkFromTemplate(ctx context.Context, client *gitlabclient.Client, input CreateFromTemplateInput) (CreateFromTemplateOutput, error) {
	path, err := requirePath("namespace_path", input.NamespacePath)
	if err != nil {
		return CreateFromTemplateOutput{}, err
	}
	id, err := requirePath("template_id", input.TemplateID)
	if err != nil {
		return CreateFromTemplateOutput{}, err
	}
	fields := map[string]any{"namespacePath": path, "templateId": templateGID(id)}
	setGiven(fields, map[string]*string{"name": input.Name, "description": input.Description, "color": input.Color})
	if input.Default != nil {
		fields["default"] = *input.Default
	}
	created, said, err := write[gqlFrameworkFromTemplate](ctx, client, opCreateFromTemplate, objectFramework, hintCreateFromTemplate, mutationCreateFromTemplate, fields)
	if err != nil {
		return CreateFromTemplateOutput{}, err
	}
	out := CreateFromTemplateOutput{
		FrameworkWriteOutput: frameworkWritten(ctx, client, opCreateFromTemplate, created.gqlFramework, said, frameworkAsked{isDefault: input.Default}),
		Requirements:         nested(created.Requirements, gqlRequirement.output),
	}
	out.Warnings = append(out.Warnings, templateWarnings(ctx, client, id, created.Requirements)...)
	return out, nil
}

// templateWarnings compares what GitLab created with the template. It creates
// the requirements one by one after the framework and answers no error for one
// it could not, so only the comparison shows a framework that is not whole.
// One that is not in a list GitLab answered in part is unknown, not missing.
func templateWarnings(ctx context.Context, client *gitlabclient.Client, id string, created *nodes[gqlRequirement]) []string {
	//gitlab:request optional: the template is read to compare it with what the create already answered, and a failed read becomes a warning beside that answer
	template, err := getTemplate(ctx, client, opCreateFromTemplate, id)
	if err != nil {
		return []string{"GitLab does not report a requirement or a control of the template it could not create, and reading the template to compare failed (" + err.Error() + "): check them with compliance.framework_get"}
	}
	var warnings []string
	for _, wanted := range template.Requirements {
		requirement := created.find(func(r *gqlRequirement) bool { return r.Name == wanted.Name })
		if requirement == nil {
			warnings = append(warnings, notCreated(fmt.Sprintf("the requirement %q of the template", wanted.Name), created.hidden()))
			continue
		}
		for _, control := range wanted.Controls {
			if requirement.Controls.find(func(c *gqlControl) bool { return c.Name == control.Name }) == nil {
				warnings = append(warnings, notCreated(fmt.Sprintf("the control %q of the requirement %q", control.Name, wanted.Name), requirement.Controls.hidden()))
			}
		}
	}
	return warnings
}

// notCreated is the warning for a part of the template that is not in the list
// GitLab answered, which proves something only when GitLab hid none of it.
func notCreated(part string, hidden int) string {
	if hidden > 0 {
		return "GitLab does not show this credential everything the new framework holds, so whether GitLab created " + part + " is unknown: check it with compliance.framework_get"
	}
	return "GitLab did not create " + part + " and gave no reason"
}
