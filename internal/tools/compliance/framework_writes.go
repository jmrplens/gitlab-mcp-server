// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The mutations of a framework. Each renames its fields so [payload] and
// [deletionAnswer] read every one of them.
const (
	mutationCreateFramework = `
mutation($input: CreateComplianceFrameworkInput!) {
  payload: createComplianceFramework(input: $input) {
    object: framework { id name description color default updatedAt namespaceId editPath }
    errors
  }
}`
	mutationUpdateFramework = `
mutation($input: UpdateComplianceFrameworkInput!) {
  payload: updateComplianceFramework(input: $input) {
    object: complianceFramework { id name description color default updatedAt namespaceId editPath }
    errors
  }
}`
	mutationDeleteFramework = `
mutation($input: DestroyComplianceFrameworkInput!) {
  payload: destroyComplianceFramework(input: $input) {
    errors
  }
}`
)

// The labels the framework writes report their errors under.
const (
	opFrameworkCreate = "create_compliance_framework"
	opFrameworkUpdate = "update_compliance_framework"
	opFrameworkDelete = "delete_compliance_framework"
)

// objectFramework is what the framework writes return, in a reader's words.
const objectFramework = "compliance framework"

// hintDeleteFramework is why GitLab keeps a framework it is asked to delete.
const hintDeleteFramework = "GitLab does not delete the default framework of a group (send default=false with compliance.framework_update first) nor one a security policy with active projects uses (compliance.framework_get lists the policies). " + roleNote

// CreateFrameworkInput holds the fields of a new framework.
type CreateFrameworkInput struct {
	NamespacePath string  `json:"namespace_path"        jsonschema:"Full path of the top-level group the framework belongs to. GitLab also takes the path of a group inside it and stores the framework in the top-level one,required"`
	Name          string  `json:"name"                  jsonschema:"Name of the framework, up to 255 characters and unique in the group,required"`
	Description   string  `json:"description"           jsonschema:"Description of the framework, up to 255 characters,required"`
	Color         string  `json:"color"                 jsonschema:"Color of the framework's label in hexadecimal, such as #1aaa55,required"`
	Default       *bool   `json:"default,omitempty"     jsonschema:"Give the framework to every project created in the group from now on"`
	ProjectIDs    []int64 `json:"project_ids,omitempty" jsonschema:"Numeric IDs of projects of the group to give the framework to"`
}

// UpdateFrameworkInput holds what to change of a framework. A field left out
// is left as it is.
type UpdateFrameworkInput struct {
	FrameworkID      int64   `json:"framework_id"                 jsonschema:"Numeric ID of the framework to change (from compliance.framework_list),required"`
	Name             *string `json:"name,omitempty"               jsonschema:"New name of the framework, up to 255 characters and unique in the group"`
	Description      *string `json:"description,omitempty"        jsonschema:"New description of the framework, up to 255 characters. GitLab refuses an empty one"`
	Color            *string `json:"color,omitempty"              jsonschema:"New color of the framework's label in hexadecimal, such as #1aaa55"`
	Default          *bool   `json:"default,omitempty"            jsonschema:"true gives the framework to every project created in the group from now on, in place of the default framework it has. false stops it"`
	AddProjectIDs    []int64 `json:"add_project_ids,omitempty"    jsonschema:"Numeric IDs of projects of the group to give the framework to. The projects that carry it keep it"`
	RemoveProjectIDs []int64 `json:"remove_project_ids,omitempty" jsonschema:"Numeric IDs of projects to take the framework from. GitLab deletes their compliance status for it"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms taking the framework from the projects in remove_project_ids, which deletes their compliance status for it. Pass true only after the user approves that. Only required with remove_project_ids. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// DeleteFrameworkInput names the framework to delete.
type DeleteFrameworkInput struct {
	FrameworkID int64 `json:"framework_id" jsonschema:"Numeric ID of the framework to delete (from compliance.framework_list),required"`
}

// FrameworkWriteOutput is a framework after a write, with what GitLab did not
// do and did not report.
type FrameworkWriteOutput struct {
	toolutil.HintableOutput
	Framework
	Warnings []string `json:"warnings,omitempty" jsonschema:"What the call asked for that GitLab did not do. GitLab reports none of it as an error, so read them before taking the call as done"`
}

// CreateFramework creates a framework in a top-level group.
func CreateFramework(ctx context.Context, client *gitlabclient.Client, input CreateFrameworkInput) (FrameworkWriteOutput, error) {
	path, err := requirePath("namespace_path", input.NamespacePath)
	if err != nil {
		return FrameworkWriteOutput{}, err
	}
	for _, field := range []struct{ name, value string }{
		{"name", input.Name}, {"description", input.Description}, {"color", input.Color},
	} {
		if _, err = requirePath(field.name, field.value); err != nil {
			return FrameworkWriteOutput{}, err
		}
	}
	if invalid := requireIDs("project_ids", input.ProjectIDs); invalid != nil {
		return FrameworkWriteOutput{}, invalid
	}
	params := map[string]any{"name": input.Name, "description": input.Description, "color": input.Color}
	if input.Default != nil {
		params["default"] = *input.Default
	}
	setProjects(params, input.ProjectIDs, nil)
	created, said, err := write[gqlFramework](ctx, client, opFrameworkCreate, objectFramework, roleNote, mutationCreateFramework,
		map[string]any{"namespacePath": path, "params": params})
	if err != nil {
		return FrameworkWriteOutput{}, err
	}
	return frameworkWritten(ctx, client, opFrameworkCreate, *created, said, frameworkAsked{isDefault: input.Default, added: input.ProjectIDs}), nil
}

// UpdateFramework changes a framework. One that takes it from projects is
// confirmed first, since GitLab deletes their compliance status with it.
func UpdateFramework(ctx context.Context, client *gitlabclient.Client, input UpdateFrameworkInput) (FrameworkWriteOutput, error) {
	if input.FrameworkID <= 0 {
		return FrameworkWriteOutput{}, toolutil.ErrRequiredInt64(opFrameworkUpdate, "framework_id")
	}
	params, err := input.params()
	if err != nil {
		return FrameworkWriteOutput{}, fmt.Errorf("%s: %w", opFrameworkUpdate, err)
	}
	if declined := confirmFrameworkRemoval(ctx, input); declined != nil {
		return FrameworkWriteOutput{}, declined
	}
	updated, said, err := write[gqlFramework](ctx, client, opFrameworkUpdate, objectFramework, roleNote, mutationUpdateFramework,
		map[string]any{"id": toolutil.FormatGID(gidFramework, input.FrameworkID), "params": params})
	if err != nil {
		return FrameworkWriteOutput{}, err
	}
	return frameworkWritten(ctx, client, opFrameworkUpdate, *updated, said,
		frameworkAsked{isDefault: input.Default, added: input.AddProjectIDs, removed: input.RemoveProjectIDs}), nil
}

// DeleteFramework deletes a framework with its requirements and controls.
func DeleteFramework(ctx context.Context, client *gitlabclient.Client, input DeleteFrameworkInput) (toolutil.DeleteOutput, error) {
	if input.FrameworkID <= 0 {
		return toolutil.DeleteOutput{}, toolutil.ErrRequiredInt64(opFrameworkDelete, "framework_id")
	}
	err := destroy(ctx, client, opFrameworkDelete, hintDeleteFramework, mutationDeleteFramework, toolutil.FormatGID(gidFramework, input.FrameworkID))
	if err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult(fmt.Sprintf("compliance framework %d", input.FrameworkID))
	return out, nil
}

// params is the change the caller asked for, refused when it asks for none or
// for two opposite ones.
func (i UpdateFrameworkInput) params() (map[string]any, error) {
	if err := requireIDs("add_project_ids", i.AddProjectIDs); err != nil {
		return nil, err
	}
	if err := requireIDs("remove_project_ids", i.RemoveProjectIDs); err != nil {
		return nil, err
	}
	for _, id := range i.AddProjectIDs {
		if slices.Contains(i.RemoveProjectIDs, id) {
			return nil, fmt.Errorf("project %d is in both add_project_ids and remove_project_ids", id)
		}
	}
	params := map[string]any{}
	setGiven(params, map[string]*string{"name": i.Name, "description": i.Description, "color": i.Color})
	if i.Default != nil {
		params["default"] = *i.Default
	}
	setProjects(params, i.AddProjectIDs, i.RemoveProjectIDs)
	if len(params) == 0 {
		return nil, errors.New("nothing to change: give at least one of name, description, color, default, add_project_ids or remove_project_ids")
	}
	return params, nil
}

// setProjects sends the projects to add and remove. GitLab requires both
// lists when it is given either, and neither when the call gives none.
func setProjects(params map[string]any, add, remove []int64) {
	if add == nil && remove == nil {
		return
	}
	params["projects"] = map[string]any{
		"addProjects":    append([]int64{}, add...),
		"removeProjects": append([]int64{}, remove...),
	}
}

// confirmFrameworkRemoval asks before an update takes the framework from
// projects.
func confirmFrameworkRemoval(ctx context.Context, input UpdateFrameworkInput) error {
	if len(input.RemoveProjectIDs) == 0 {
		return nil
	}
	projects := make([]string, 0, len(input.RemoveProjectIDs))
	for _, id := range input.RemoveProjectIDs {
		projects = append(projects, strconv.FormatInt(id, 10))
	}
	return toolutil.ConfirmGuardedCall(ctx, opFrameworkUpdate, toolutil.ComplianceFrameworksConfirmID,
		i18n.New(i18n.ConfirmComplianceProjectsRemoved,
			i18n.S("framework", strconv.FormatInt(input.FrameworkID, 10)),
			i18n.S("projects", strings.Join(projects, ", "))),
		"the user declined taking the framework from projects; send the update without remove_project_ids")
}

// frameworkAsked is what a write asked for that GitLab may leave undone with
// no error: the group's default, when the call said, and the projects to add
// and to remove.
type frameworkAsked struct {
	isDefault      *bool
	added, removed []int64
}

// frameworkWritten is a framework a write returned with what the write asked
// for and GitLab left undone. The mutations answer without an error when a
// project could not be added or removed, and when the group's default could
// not be set, so both are read back.
func frameworkWritten(ctx context.Context, client *gitlabclient.Client, op string, written gqlFramework, said []toolutil.GraphQLError, asked frameworkAsked) FrameworkWriteOutput {
	out := FrameworkWriteOutput{Framework: written.output(), Warnings: saidBeside(op, "framework", said)}
	if asked.isDefault != nil && *asked.isDefault != written.Default {
		state := "did not become the default framework of the group"
		if written.Default {
			state = "is still the default framework of the group"
		}
		out.Warnings = append(out.Warnings, "the framework "+state+", which is not what default asked for: GitLab gave no reason")
	}
	out.Warnings = append(out.Warnings, projectWarnings(ctx, client, op, out.ID, asked.added, asked.removed)...)
	return out
}
