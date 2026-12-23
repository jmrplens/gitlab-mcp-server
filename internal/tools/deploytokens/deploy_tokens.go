// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package deploytokens

import (
	"context"
	"net/http"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ---------------------------------------------------------------------------
// Output types
// ---------------------------------------------------------------------------.

// Output represents a GitLab deploy token.
type Output struct {
	toolutil.HintableOutput
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	Username  string   `json:"username"`
	ExpiresAt string   `json:"expires_at,omitempty"`
	Revoked   bool     `json:"revoked"`
	Expired   bool     `json:"expired"`
	Token     string   `json:"token,omitempty"`
	Scopes    []string `json:"scopes"`
}

// ListOutput holds a paginated list of deploy tokens.
type ListOutput struct {
	toolutil.HintableOutput
	DeployTokens []Output                  `json:"deploy_tokens"`
	Pagination   toolutil.PaginationOutput `json:"pagination"`
}

// ---------------------------------------------------------------------------
// Converters
// ---------------------------------------------------------------------------.

// timeStr formats optional deploy-token timestamps as RFC3339 strings.
func timeStr(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.RFC3339)
}

// toOutput converts the GitLab API response to the tool output format.
func toOutput(t *gl.DeployToken) Output {
	return Output{
		ID:        t.ID,
		Name:      t.Name,
		Username:  t.Username,
		ExpiresAt: timeStr(t.ExpiresAt),
		Revoked:   t.Revoked,
		Expired:   t.Expired,
		Token:     t.Token,
		Scopes:    t.Scopes,
	}
}

// ---------------------------------------------------------------------------
// Input types
// ---------------------------------------------------------------------------.

// ListAllInput represents parameters for listing all instance deploy tokens.
type ListAllInput struct {
	Active bool `json:"active,omitempty" jsonschema:"Set true to list only the active tokens, leaving out revoked and expired ones. Left out or false, GitLab lists every token"`
	toolutil.PaginationInput
}

// ListProjectInput represents parameters for listing project deploy tokens.
type ListProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Active    bool                 `json:"active,omitempty" jsonschema:"Set true to list only the active tokens, leaving out revoked and expired ones. Left out or false, GitLab lists every token"`
	toolutil.PaginationInput
}

// ListGroupInput represents parameters for listing group deploy tokens.
type ListGroupInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Active  bool                 `json:"active,omitempty" jsonschema:"Set true to list only the active tokens, leaving out revoked and expired ones. Left out or false, GitLab lists every token"`
	toolutil.PaginationInput
}

// GetProjectInput represents parameters for getting a project deploy token.
type GetProjectInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	DeployTokenID int64                `json:"deploy_token_id" jsonschema:"Deploy token ID,required"`
}

// GetGroupInput represents parameters for getting a group deploy token.
type GetGroupInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	DeployTokenID int64                `json:"deploy_token_id" jsonschema:"Deploy token ID,required"`
}

// deployTokenScopes are the scopes a project or group deploy token can carry
// (DeployToken::AVAILABLE_SCOPES in app/models/deploy_token.rb at GitLab
// 19.7.0-ee), which both create routes hold the param to.
var deployTokenScopes = []string{
	"read_repository",
	"read_registry", "write_registry",
	"read_package_registry", "write_package_registry",
	"read_virtual_registry", "write_virtual_registry",
}

// hintDeployTokenScopes names the scopes in the refusal of a create.
var hintDeployTokenScopes = "scopes must be one of {" + strings.Join(deployTokenScopes, ", ") + "}"

// CreateProjectInput represents parameters for creating a project deploy token.
type CreateProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Name      string               `json:"name" jsonschema:"Deploy token name,required"`
	ExpiresAt string               `json:"expires_at,omitempty" jsonschema:"Expiry, an ISO 8601 timestamp such as 2025-01-01T00:00:00Z, or a date such as 2025-01-01 read as midnight UTC"`
	Username  string               `json:"username,omitempty" jsonschema:"Username for the deploy token"`
	Scopes    []string             `json:"scopes" jsonschema:"Scopes of the token. Pushing a container image needs read_registry beside write_registry. The virtual_registry scopes reach the group's dependency proxy and virtual registries, where the instance runs the proxy,required"`
}

// CreateGroupInput represents parameters for creating a group deploy token.
type CreateGroupInput struct {
	GroupID   toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Name      string               `json:"name" jsonschema:"Deploy token name,required"`
	ExpiresAt string               `json:"expires_at,omitempty" jsonschema:"Expiry, an ISO 8601 timestamp such as 2025-01-01T00:00:00Z, or a date such as 2025-01-01 read as midnight UTC"`
	Username  string               `json:"username,omitempty" jsonschema:"Username for the deploy token"`
	Scopes    []string             `json:"scopes" jsonschema:"Scopes of the token. Pushing a container image needs read_registry beside write_registry. The virtual_registry scopes reach the group's dependency proxy and virtual registries, where the instance runs the proxy,required"`
}

// DeleteProjectInput represents parameters for deleting a project deploy token.
type DeleteProjectInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	DeployTokenID int64                `json:"deploy_token_id" jsonschema:"Deploy token ID,required"`
}

// DeleteGroupInput represents parameters for deleting a group deploy token.
type DeleteGroupInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	DeployTokenID int64                `json:"deploy_token_id" jsonschema:"Deploy token ID,required"`
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------.

// ListAll lists the deploy tokens of the whole instance. client-go's method
// takes no options, so the filter and the page GitLab reads on the route go as
// params it does not model.
func ListAll(ctx context.Context, client *gitlabclient.Client, input ListAllInput) (ListOutput, error) {
	tokens, resp, err := client.GL().DeployTokens.ListAllDeployTokens(gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
			"active":   input.Active,
			"page":     input.Page,
			"per_page": input.PerPage,
		}))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("deploy_token_list_all", err, http.StatusForbidden,
			"listing all instance-level deploy tokens requires admin token")
	}

	return buildListOutput(tokens, resp), nil
}

// applyListPage copies offset pagination onto gl.ListOptions. GitLab pages
// both deploy token lists by offset alone, and neither route declares
// order_by or sort (lib/api/deploy_tokens.rb at v19.6.1-ee), so the lists
// offer no ordering (issue 1670).
func applyListPage(opts *gl.ListOptions, page toolutil.PaginationInput) {
	toolutil.ApplyListOptions(opts, page, toolutil.KeysetPaginationInput{})
}

// buildListOutput assembles the paginated ListOutput from raw API tokens and response.
func buildListOutput(tokens []*gl.DeployToken, resp *gl.Response) ListOutput {
	out := ListOutput{Pagination: toolutil.PaginationFromResponse(resp)}
	for _, t := range tokens {
		out.DeployTokens = append(out.DeployTokens, toOutput(t))
	}
	return out
}

// ListProject lists deploy tokens for a project.
func ListProject(ctx context.Context, client *gitlabclient.Client, input ListProjectInput) (ListOutput, error) {
	if input.ProjectID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("project_id")
	}

	opts := &gl.ListProjectDeployTokensOptions{}
	applyListPage(&opts.ListOptions, input.PaginationInput)

	tokens, resp, err := client.GL().DeployTokens.ListProjectDeployTokens(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"active": input.Active}))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("deploy_token_list_project", err, http.StatusForbidden,
			"listing project deploy tokens requires Maintainer role; verify project_id with project.get")
	}

	return buildListOutput(tokens, resp), nil
}

// ListGroup lists deploy tokens for a group.
func ListGroup(ctx context.Context, client *gitlabclient.Client, input ListGroupInput) (ListOutput, error) {
	if input.GroupID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("group_id")
	}

	opts := &gl.ListGroupDeployTokensOptions{}
	applyListPage(&opts.ListOptions, input.PaginationInput)

	tokens, resp, err := client.GL().DeployTokens.ListGroupDeployTokens(string(input.GroupID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"active": input.Active}))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("deploy_token_list_group", err, http.StatusForbidden,
			"listing group deploy tokens requires Owner role; verify group_id with group.get")
	}

	return buildListOutput(tokens, resp), nil
}

// GetProject retrieves a specific project deploy token.
func GetProject(ctx context.Context, client *gitlabclient.Client, input GetProjectInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.DeployTokenID == 0 {
		return Output{}, toolutil.ErrFieldRequired("deploy_token_id")
	}

	token, _, err := client.GL().DeployTokens.GetProjectDeployToken(string(input.ProjectID), input.DeployTokenID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("deploy_token_get_project", err, http.StatusNotFound,
			"verify deploy_token_id with access.deploy_token_list_project; the token may have been revoked")
	}

	return toOutput(token), nil
}

// GetGroup retrieves a specific group deploy token.
func GetGroup(ctx context.Context, client *gitlabclient.Client, input GetGroupInput) (Output, error) {
	if input.GroupID == "" {
		return Output{}, toolutil.ErrFieldRequired("group_id")
	}
	if input.DeployTokenID == 0 {
		return Output{}, toolutil.ErrFieldRequired("deploy_token_id")
	}

	token, _, err := client.GL().DeployTokens.GetGroupDeployToken(string(input.GroupID), input.DeployTokenID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("deploy_token_get_group", err, http.StatusNotFound,
			"verify deploy_token_id with access.deploy_token_list_group; the token may have been revoked")
	}

	return toOutput(token), nil
}

// CreateProject creates a deploy token for a project.
func CreateProject(ctx context.Context, client *gitlabclient.Client, input CreateProjectInput) (Output, error) {
	return createDeployToken(ctx, input.ProjectID, "project_id", deployTokenCreateRequest{
		Name: input.Name, Username: input.Username, ExpiresAt: input.ExpiresAt, Scopes: input.Scopes,
	}, "deploy_token_create_project",
		hintDeployTokenScopes+"; name unique within project; requires Maintainer role",
		func(scopeID string, req deployTokenCreateRequest, expiresAt *time.Time) (*gl.DeployToken, *gl.Response, error) {
			opts := &gl.CreateProjectDeployTokenOptions{Name: new(req.Name), Scopes: &req.Scopes, ExpiresAt: expiresAt}
			if req.Username != "" {
				opts.Username = new(req.Username)
			}
			return client.GL().DeployTokens.CreateProjectDeployToken(scopeID, opts, gl.WithContext(ctx))
		})
}

// CreateGroup creates a deploy token for a group.
func CreateGroup(ctx context.Context, client *gitlabclient.Client, input CreateGroupInput) (Output, error) {
	return createDeployToken(ctx, input.GroupID, "group_id", deployTokenCreateRequest{
		Name: input.Name, Username: input.Username, ExpiresAt: input.ExpiresAt, Scopes: input.Scopes,
	}, "deploy_token_create_group",
		hintDeployTokenScopes+"; name unique within group; requires Owner role",
		func(scopeID string, req deployTokenCreateRequest, expiresAt *time.Time) (*gl.DeployToken, *gl.Response, error) {
			opts := &gl.CreateGroupDeployTokenOptions{Name: new(req.Name), Scopes: &req.Scopes, ExpiresAt: expiresAt}
			if req.Username != "" {
				opts.Username = new(req.Username)
			}
			return client.GL().DeployTokens.CreateGroupDeployToken(scopeID, opts, gl.WithContext(ctx))
		})
}

type deployTokenCreateRequest struct {
	Name      string
	Username  string
	ExpiresAt string
	Scopes    []string
}

func createDeployToken(_ context.Context, scopeID toolutil.StringOrInt, requiredField string, req deployTokenCreateRequest, operation, badRequestHint string, create func(string, deployTokenCreateRequest, *time.Time) (*gl.DeployToken, *gl.Response, error)) (Output, error) {
	if scopeID == "" {
		return Output{}, toolutil.ErrFieldRequired(requiredField)
	}
	if req.Name == "" {
		return Output{}, toolutil.ErrFieldRequired("name")
	}
	if len(req.Scopes) == 0 {
		return Output{}, toolutil.ErrFieldRequired("scopes")
	}

	expiresAt, err := toolutil.ParseTimeField("expires_at", req.ExpiresAt)
	if err != nil {
		return Output{}, err
	}
	token, _, err := create(string(scopeID), req, expiresAt)
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint(operation, err, http.StatusBadRequest, badRequestHint)
	}
	return toOutput(token), nil
}

// DeleteProject deletes a project deploy token.
func DeleteProject(ctx context.Context, client *gitlabclient.Client, input DeleteProjectInput) error {
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if input.DeployTokenID == 0 {
		return toolutil.ErrFieldRequired("deploy_token_id")
	}

	_, err := client.GL().DeployTokens.DeleteProjectDeployToken(string(input.ProjectID), input.DeployTokenID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("deploy_token_delete_project", err, http.StatusForbidden,
			"deleting project deploy tokens requires Maintainer role; deletion is irreversible. The token cannot be recovered")
	}

	return nil
}

// DeleteGroup deletes a group deploy token.
func DeleteGroup(ctx context.Context, client *gitlabclient.Client, input DeleteGroupInput) error {
	if input.GroupID == "" {
		return toolutil.ErrFieldRequired("group_id")
	}
	if input.DeployTokenID == 0 {
		return toolutil.ErrFieldRequired("deploy_token_id")
	}

	_, err := client.GL().DeployTokens.DeleteGroupDeployToken(string(input.GroupID), input.DeployTokenID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("deploy_token_delete_group", err, http.StatusForbidden,
			"deleting group deploy tokens requires Owner role; deletion is irreversible. The token cannot be recovered")
	}

	return nil
}
