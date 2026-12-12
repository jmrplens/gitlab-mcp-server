// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package civariables

import (
	"context"
	"net/http"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Operation names used by error wrappers (kept as constants to satisfy S1192).
const (
	opCreateCIVariable = "create CI/CD variable"
	opUpdateCIVariable = "update CI/CD variable"
	opDeleteCIVariable = "delete CI/CD variable"
)

// ---------------------------------------------------------------------------
// Input / Output types
// ---------------------------------------------------------------------------.

// ListInput holds parameters for listing project CI/CD variables. The OrderBy
// and Sort fields mirror the order_by and sort of the SDK's
// gitlab.ListProjectVariablesOptions (its embedded gitlab.ListOptions); its
// pagination and page_token are not offered, since GitLab pages this list by
// offset alone.
type ListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	OrderBy   string               `json:"order_by,omitempty" jsonschema:"Column by which to order results"`
	Sort      string               `json:"sort,omitempty" jsonschema:"Sort direction (asc, desc)"`
	toolutil.PaginationInput
}

// Filter mirrors gitlab.VariableFilter: the available filter on project
// variable get/update/delete operations, selecting the variable instance by
// its environment scope when several variables share a key.
type Filter struct {
	EnvironmentScope string `json:"environment_scope,omitempty" jsonschema:"Filter the variable by its environment scope (e.g. * or production)"`
}

// GetInput holds parameters for retrieving a single project CI/CD variable.
type GetInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Key              string               `json:"key" jsonschema:"Variable key name,required"`
	EnvironmentScope string               `json:"environment_scope" jsonschema:"Filter by environment scope (shorthand for filter.environment_scope)"`
	Filter           *Filter              `json:"filter,omitempty" jsonschema:"Filter selecting the variable by environment scope. Mirrors the GitLab variable filter object"`
}

// CreateInput holds parameters for creating a project CI/CD variable.
type CreateInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Key              string               `json:"key" jsonschema:"Variable key name,required"`
	Value            string               `json:"value" jsonschema:"Variable value,required" secret:"true"`
	Description      string               `json:"description" jsonschema:"Variable description"`
	VariableType     string               `json:"variable_type,omitempty" jsonschema:"Variable type: env_var or file"`
	Protected        *bool                `json:"protected" jsonschema:"Only expose in protected branches/tags"`
	Masked           *bool                `json:"masked" jsonschema:"Mask variable value in job logs"`
	MaskedAndHidden  *bool                `json:"masked_and_hidden" jsonschema:"Mask and hide variable value"`
	Raw              *bool                `json:"raw" jsonschema:"Treat variable value as raw string"`
	EnvironmentScope string               `json:"environment_scope" jsonschema:"Environment scope (default: *)"`
}

// UpdateInput holds parameters for updating a project CI/CD variable.
type UpdateInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Key              string               `json:"key" jsonschema:"Variable key name,required"`
	Value            *string              `json:"value" jsonschema:"Updated variable value. Pass an empty string to empty it. Omit the field to leave it untouched" secret:"true"`
	Description      *string              `json:"description" jsonschema:"Updated variable description. Pass an empty string to remove it. Omit the field to leave it untouched"`
	VariableType     string               `json:"variable_type,omitempty" jsonschema:"Variable type: env_var or file"`
	Protected        *bool                `json:"protected" jsonschema:"Only expose in protected branches/tags"`
	Masked           *bool                `json:"masked" jsonschema:"Mask variable value in job logs"`
	Raw              *bool                `json:"raw" jsonschema:"Treat variable value as raw string"`
	EnvironmentScope string               `json:"environment_scope" jsonschema:"Filter by environment scope (shorthand for filter.environment_scope)"`
	Filter           *Filter              `json:"filter,omitempty" jsonschema:"Filter selecting the variable by environment scope. Mirrors the GitLab variable filter object"`
	// NewEnvironmentScope is sent as GitLab's environment_scope, the scope the
	// variable is moved to: the input's environment_scope already names the
	// filter selecting it, the meaning callers of this tool have relied on.
	NewEnvironmentScope string `json:"new_environment_scope,omitempty" jsonschema:"Move the variable to this environment scope (e.g. production or *). Sent as GitLab's environment_scope. Select the variable to move with environment_scope or filter"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms replacing the variable's value, which no call restores. Pass true only after the user approves that. Only required when the call sends value. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// DeleteInput holds parameters for deleting a project CI/CD variable.
type DeleteInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Key              string               `json:"key" jsonschema:"Variable key name,required"`
	EnvironmentScope string               `json:"environment_scope" jsonschema:"Filter by environment scope (shorthand for filter.environment_scope)"`
	Filter           *Filter              `json:"filter,omitempty" jsonschema:"Filter selecting the variable by environment scope. Mirrors the GitLab variable filter object"`
}

// Output represents a single CI/CD variable.
type Output struct {
	toolutil.HintableOutput
	Key              string `json:"key"`
	Value            string `json:"value"`
	VariableType     string `json:"variable_type"`
	Protected        bool   `json:"protected"`
	Masked           bool   `json:"masked"`
	Hidden           bool   `json:"hidden"`
	Raw              bool   `json:"raw"`
	EnvironmentScope string `json:"environment_scope"`
	Description      string `json:"description"`
}

// ListOutput represents a paginated list of CI/CD variables.
type ListOutput struct {
	toolutil.HintableOutput
	Variables  []Output                  `json:"variables"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ---------------------------------------------------------------------------
// Converter
// ---------------------------------------------------------------------------.

// maskedPlaceholder replaces real values for masked or hidden CI/CD variables.
const maskedPlaceholder = "[masked]"

// resolveScope returns the effective environment-scope filter for a variable
// get/update/delete request. The nested filter object takes precedence over
// the flat environment_scope shorthand; both mirror gitlab.VariableFilter.
func resolveScope(filter *Filter, flat string) string {
	if filter != nil && filter.EnvironmentScope != "" {
		return filter.EnvironmentScope
	}
	return flat
}

// toOutput converts the GitLab API response to the tool output format.
// Masked or hidden variable values are redacted to prevent accidental exposure.
func toOutput(v *gitlab.ProjectVariable) Output {
	value := v.Value
	if v.Masked || v.Hidden {
		value = maskedPlaceholder
	}

	return Output{
		Key:              v.Key,
		Value:            value,
		VariableType:     string(v.VariableType),
		Protected:        v.Protected,
		Masked:           v.Masked,
		Hidden:           v.Hidden,
		Raw:              v.Raw,
		EnvironmentScope: v.EnvironmentScope,
		Description:      v.Description,
	}
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------.

// List lists resources for the civariables package.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if input.ProjectID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if err := ctx.Err(); err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage("list CI/CD variables", err)
	}

	opts := &gitlab.ListProjectVariablesOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.OrderBy != "" {
		opts.OrderBy = input.OrderBy
	}
	if input.Sort != "" {
		opts.Sort = input.Sort
	}

	vars, resp, err := client.GL().ProjectVariables.ListVariables(string(input.ProjectID), opts, gitlab.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("list CI/CD variables", err, http.StatusNotFound,
			"verify project_id; listing CI/CD variables requires Maintainer or Owner role")
	}

	out := ListOutput{
		Variables: make([]Output, 0, len(vars)),
	}
	for _, v := range vars {
		out.Variables = append(out.Variables, toOutput(v))
	}
	out.Pagination = toolutil.PaginationFromResponse(resp)
	return out, nil
}

// Get retrieves resources for the civariables package.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.Key == "" {
		return Output{}, toolutil.ErrFieldRequired("key")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage("get CI/CD variable", err)
	}

	var opts *gitlab.GetProjectVariableOptions
	if scope := resolveScope(input.Filter, input.EnvironmentScope); scope != "" {
		opts = &gitlab.GetProjectVariableOptions{
			Filter: &gitlab.VariableFilter{EnvironmentScope: scope},
		}
	}

	v, _, err := client.GL().ProjectVariables.GetVariable(string(input.ProjectID), input.Key, opts, gitlab.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("get CI/CD variable", err, http.StatusNotFound,
			"verify the variable key with ci_variable.list; for scoped vars supply matching environment_scope filter")
	}
	return toOutput(v), nil
}

// Create creates resources for the civariables package.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.Key == "" {
		return Output{}, toolutil.ErrFieldRequired("key")
	}
	if input.Value == "" {
		return Output{}, toolutil.ErrFieldRequired("value")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(opCreateCIVariable, err)
	}

	opts := &gitlab.CreateProjectVariableOptions{
		Key:   &input.Key,
		Value: &input.Value,
	}
	if input.Description != "" {
		opts.Description = &input.Description
	}
	if input.VariableType != "" {
		vt := gitlab.VariableTypeValue(input.VariableType)
		opts.VariableType = &vt
	}
	if input.Protected != nil {
		opts.Protected = input.Protected
	}
	if input.Masked != nil {
		opts.Masked = input.Masked
	}
	if input.MaskedAndHidden != nil {
		opts.MaskedAndHidden = input.MaskedAndHidden
	}
	if input.Raw != nil {
		opts.Raw = input.Raw
	}
	if input.EnvironmentScope != "" {
		opts.EnvironmentScope = &input.EnvironmentScope
	}

	v, _, err := client.GL().ProjectVariables.CreateVariable(string(input.ProjectID), opts, gitlab.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint(opCreateCIVariable, err,
				"creating CI/CD variables requires Maintainer or Owner role")
		}
		return Output{}, toolutil.WrapErrWithStatusHint(opCreateCIVariable, err, http.StatusBadRequest,
			"key must match /^[A-Za-z0-9_]{1,255}$/; valid variable_type: env_var (default) or file; the (key, environment_scope) pair may already exist; masked vars require values without newlines and minimum 8 chars")
	}
	return toOutput(v), nil
}

// Update updates resources for the civariables package. An update that sends
// value is confirmed first, as [toolutil.ConfirmVariableValueReplaced]
// describes.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.Key == "" {
		return Output{}, toolutil.ErrFieldRequired("key")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(opUpdateCIVariable, err)
	}
	if err := toolutil.ConfirmVariableValueReplaced(ctx, opUpdateCIVariable, input.Value != nil,
		toolutil.ConfirmTargetProject(string(input.ProjectID)), input.Key); err != nil {
		return Output{}, err
	}

	// Presence decides, never emptiness: an empty value or description is the
	// caller emptying it (issue 1306).
	opts := &gitlab.UpdateProjectVariableOptions{Value: input.Value, Description: input.Description}
	if input.VariableType != "" {
		vt := gitlab.VariableTypeValue(input.VariableType)
		opts.VariableType = &vt
	}
	if input.Protected != nil {
		opts.Protected = input.Protected
	}
	if input.Masked != nil {
		opts.Masked = input.Masked
	}
	if input.Raw != nil {
		opts.Raw = input.Raw
	}
	if scope := resolveScope(input.Filter, input.EnvironmentScope); scope != "" {
		opts.Filter = &gitlab.VariableFilter{EnvironmentScope: scope}
	}
	if input.NewEnvironmentScope != "" {
		opts.EnvironmentScope = &input.NewEnvironmentScope
	}

	v, _, err := client.GL().ProjectVariables.UpdateVariable(string(input.ProjectID), input.Key, opts, gitlab.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint(opUpdateCIVariable, err,
				"updating CI/CD variables requires Maintainer or Owner role")
		}
		return Output{}, toolutil.WrapErrWithStatusHint(opUpdateCIVariable, err, http.StatusNotFound,
			"verify the variable key and environment_scope with ci_variable.list")
	}
	return toOutput(v), nil
}

// Delete deletes resources for the civariables package.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if input.Key == "" {
		return toolutil.ErrFieldRequired("key")
	}
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(opDeleteCIVariable, err)
	}

	var opts *gitlab.RemoveProjectVariableOptions
	if scope := resolveScope(input.Filter, input.EnvironmentScope); scope != "" {
		opts = &gitlab.RemoveProjectVariableOptions{
			Filter: &gitlab.VariableFilter{EnvironmentScope: scope},
		}
	}

	_, err := client.GL().ProjectVariables.RemoveVariable(string(input.ProjectID), input.Key, opts, gitlab.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return toolutil.WrapErrWithHint(opDeleteCIVariable, err,
				"deleting CI/CD variables requires Maintainer or Owner role")
		}
		return toolutil.WrapErrWithStatusHint(opDeleteCIVariable, err, http.StatusNotFound,
			"the variable may already be deleted. Verify with ci_variable.list")
	}
	return nil
}
