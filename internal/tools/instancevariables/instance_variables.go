// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package instancevariables

import (
	"context"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Operation names used by error wrappers (kept as constants to satisfy S1192).
const (
	opListInstanceVariables  = "list instance variables"
	opGetInstanceVariable    = "get instance variable"
	opCreateInstanceVariable = "create instance variable"
	opUpdateInstanceVariable = "update instance variable"
	opDeleteInstanceVariable = "delete instance variable"
)

// ---------- Input types ----------.

// ListInput holds parameters for listing instance CI/CD variables. The OrderBy
// and Sort fields mirror the order_by and sort of the SDK's
// gl.ListInstanceVariablesOptions (its embedded gl.ListOptions); its
// pagination and page_token are not offered, since GitLab pages this list by
// offset alone.
type ListInput struct {
	OrderBy string `json:"order_by,omitempty" jsonschema:"Column by which to order results"`
	Sort    string `json:"sort,omitempty" jsonschema:"Sort direction (asc, desc)"`
	toolutil.PaginationInput
}

// GetInput holds parameters for retrieving a single instance CI/CD variable.
type GetInput struct {
	Key string `json:"key" jsonschema:"Variable key name,required"`
}

// CreateInput holds parameters for creating an instance CI/CD variable.
type CreateInput struct {
	Key          string `json:"key"                        jsonschema:"Variable key name,required"`
	Value        string `json:"value"                      jsonschema:"Variable value,required" secret:"true"`
	Description  string `json:"description,omitempty"      jsonschema:"Variable description"`
	VariableType string `json:"variable_type,omitempty"    jsonschema:"Variable type: env_var or file"`
	Protected    *bool  `json:"protected,omitempty"        jsonschema:"Only expose in protected branches/tags"`
	Masked       *bool  `json:"masked,omitempty"           jsonschema:"Mask variable value in job logs"`
	Raw          *bool  `json:"raw,omitempty"              jsonschema:"Treat variable value as raw string"`
}

// UpdateInput holds parameters for updating an instance CI/CD variable.
type UpdateInput struct {
	Key          string  `json:"key"                        jsonschema:"Variable key name,required"`
	Value        *string `json:"value,omitempty"            jsonschema:"Updated variable value. Pass an empty string to empty it. Omit the field to leave it untouched" secret:"true"`
	Description  *string `json:"description,omitempty"      jsonschema:"Updated variable description. Pass an empty string to remove it. Omit the field to leave it untouched"`
	VariableType string  `json:"variable_type,omitempty"    jsonschema:"Variable type: env_var or file"`
	Protected    *bool   `json:"protected,omitempty"        jsonschema:"Only expose in protected branches/tags"`
	Masked       *bool   `json:"masked,omitempty"           jsonschema:"Mask variable value in job logs"`
	Raw          *bool   `json:"raw,omitempty"              jsonschema:"Treat variable value as raw string"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms replacing the variable's value, which no call restores. Pass true only after the user approves that. Only required when the call sends value. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// DeleteInput holds parameters for deleting an instance CI/CD variable.
type DeleteInput struct {
	Key string `json:"key" jsonschema:"Variable key name,required"`
}

// ---------- Output types ----------.

// Output represents a single instance CI/CD variable.
type Output struct {
	toolutil.HintableOutput
	Key          string `json:"key"`
	Value        string `json:"value"`
	VariableType string `json:"variable_type"`
	Protected    bool   `json:"protected"`
	Masked       bool   `json:"masked"`
	Raw          bool   `json:"raw"`
	Description  string `json:"description"`
	// EnvironmentScope is the environments the value applies to, and Hidden
	// whether the value is withheld from every reader once set.
	EnvironmentScope string `json:"environment_scope,omitempty"`
	Hidden           bool   `json:"hidden"`
}

// ListOutput represents a paginated list of instance CI/CD variables.
type ListOutput struct {
	toolutil.HintableOutput
	Variables  []Output                  `json:"variables"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ---------- Converter ----------.

// toOutput converts the GitLab API response to the tool output format, filling
// from the decoded variable and from what the capture read beside it.
func toOutput(v *gl.InstanceVariable, extra toolutil.CIVariableExtra) Output {
	return Output{
		Key:              v.Key,
		Value:            v.Value,
		VariableType:     string(v.VariableType),
		Protected:        v.Protected,
		Masked:           v.Masked,
		Raw:              v.Raw,
		Description:      v.Description,
		EnvironmentScope: extra.EnvironmentScope,
		Hidden:           extra.Hidden,
	}
}

// ---------- Handlers ----------.

// List retrieves a paginated list of instance-level CI/CD variables.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage(opListInstanceVariables, err)
	}

	opts := &gl.ListInstanceVariablesOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.OrderBy != "" {
		opts.OrderBy = input.OrderBy
	}
	if input.Sort != "" {
		opts.Sort = input.Sort
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	vars, resp, err := client.GL().InstanceVariables.ListVariables(opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint(opListInstanceVariables, err, http.StatusForbidden,
			"instance-level CI/CD variables are admin-only. Verify your token has admin scope")
	}
	extras, err := toolutil.CapturedCIVariables(captured, len(vars))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(opListInstanceVariables, err)
	}

	out := ListOutput{Variables: make([]Output, 0, len(vars))}
	for i, v := range vars {
		out.Variables = append(out.Variables, toOutput(v, extras[i]))
	}
	out.Pagination = toolutil.PaginationFromResponse(resp)
	return out, nil
}

// Get retrieves a single instance-level CI/CD variable by key.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.Key == "" {
		return Output{}, toolutil.ErrFieldRequired("key")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(opGetInstanceVariable, err)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	v, _, err := client.GL().InstanceVariables.GetVariable(input.Key, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint(opGetInstanceVariable, err, http.StatusNotFound,
			"verify the variable key exists with ci_variable.instance_list; admin-only API")
	}
	extra, err := toolutil.CapturedCIVariable(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(opGetInstanceVariable, err)
	}
	return toOutput(v, extra), nil
}

// Create creates a new instance-level CI/CD variable.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if input.Key == "" {
		return Output{}, toolutil.ErrFieldRequired("key")
	}
	if input.Value == "" {
		return Output{}, toolutil.ErrFieldRequired("value")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(opCreateInstanceVariable, err)
	}

	opts := &gl.CreateInstanceVariableOptions{
		Key:   &input.Key,
		Value: &input.Value,
	}
	if input.Description != "" {
		opts.Description = &input.Description
	}
	if input.VariableType != "" {
		vt := gl.VariableTypeValue(input.VariableType)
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

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	v, _, err := client.GL().InstanceVariables.CreateVariable(opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint(opCreateInstanceVariable, err,
				"creating instance variables requires admin privileges")
		}
		return Output{}, toolutil.WrapErrWithStatusHint(opCreateInstanceVariable, err, http.StatusBadRequest,
			"key must match /^[A-Za-z0-9_]{1,255}$/; valid variable_type: env_var (default) or file; the key may already exist")
	}
	extra, err := toolutil.CapturedCIVariable(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(opCreateInstanceVariable, err)
	}
	return toOutput(v, extra), nil
}

// Update modifies an existing instance-level CI/CD variable. An update that
// sends value is confirmed first, as [toolutil.ConfirmVariableValueReplaced]
// describes.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if input.Key == "" {
		return Output{}, toolutil.ErrFieldRequired("key")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(opUpdateInstanceVariable, err)
	}
	if err := toolutil.ConfirmVariableValueReplaced(ctx, opUpdateInstanceVariable, input.Value != nil,
		toolutil.ConfirmTargetInstance(), input.Key); err != nil {
		return Output{}, err
	}

	// Presence decides, never emptiness: an empty value or description is the
	// caller emptying it (issue 1306).
	opts := &gl.UpdateInstanceVariableOptions{Value: input.Value, Description: input.Description}
	if input.VariableType != "" {
		vt := gl.VariableTypeValue(input.VariableType)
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

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	v, _, err := client.GL().InstanceVariables.UpdateVariable(input.Key, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint(opUpdateInstanceVariable, err,
				"updating instance variables requires admin privileges")
		}
		return Output{}, toolutil.WrapErrWithStatusHint(opUpdateInstanceVariable, err, http.StatusNotFound,
			"verify the variable key exists with ci_variable.instance_list")
	}
	extra, err := toolutil.CapturedCIVariable(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(opUpdateInstanceVariable, err)
	}
	return toOutput(v, extra), nil
}

// Delete removes an instance-level CI/CD variable by key.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.Key == "" {
		return toolutil.ErrFieldRequired("key")
	}
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(opDeleteInstanceVariable, err)
	}

	_, err := client.GL().InstanceVariables.RemoveVariable(input.Key, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return toolutil.WrapErrWithHint(opDeleteInstanceVariable, err,
				"deleting instance variables requires admin privileges")
		}
		return toolutil.WrapErrWithStatusHint(opDeleteInstanceVariable, err, http.StatusNotFound,
			"the variable may already be deleted. Verify with ci_variable.instance_list")
	}
	return nil
}

// ---------- Formatters ----------.
