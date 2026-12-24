// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projectserviceaccounts

import (
	"context"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opRotateProjectServiceAccountPAT names the rotation in its request, hint
// and capture errors alike.
const opRotateProjectServiceAccountPAT = "rotate project service account PAT" //#nosec G101 -- operation name, not a credential

const projectServiceAccountTokenHint = "token_id must be the project service account personal access token ID returned by service_account_pat_list or service_account_pat_create; do not use service_account_id as token_id; available on all tiers, requires sufficient project permissions"

// Output represents a project service account.
type Output struct {
	toolutil.HintableOutput
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	Username         string `json:"username"`
	Email            string `json:"email"`
	UnconfirmedEmail string `json:"unconfirmed_email,omitempty"`
	// PublicEmail is the address the account shows publicly.
	PublicEmail string `json:"public_email,omitempty"`
	// External is whether the account is an external user, who can reach
	// only the projects and groups it is a member of. GitLab sends it on
	// every account from 19.5, and it is absent from an older instance's
	// answer rather than reported as internal.
	External *bool `json:"external,omitempty"`
}

// ListOutput holds a paginated list of project service accounts.
type ListOutput struct {
	toolutil.HintableOutput
	Accounts   []Output                  `json:"accounts"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// PATOutput represents a personal access token for a project service
// account: what [gl.PersonalAccessToken] decodes, plus what
// lib/api/entities/personal_access_token.rb sends and the SDK struct does not
// carry, read from the captured response (ADR-0021).
type PATOutput struct {
	toolutil.HintableOutput
	ID             int64                               `json:"id"`
	Name           string                              `json:"name"`
	Revoked        bool                                `json:"revoked"`
	CreatedAt      string                              `json:"created_at,omitempty"`
	LastUsedAt     string                              `json:"last_used_at,omitempty"`
	LastUsedIPs    []string                            `json:"last_used_ips,omitempty"`
	Description    string                              `json:"description,omitempty"`
	Scopes         []string                            `json:"scopes"`
	Granular       bool                                `json:"granular"`
	GranularScopes []toolutil.TokenGranularScopeOutput `json:"granular_scopes,omitempty"`
	UserID         int64                               `json:"user_id"`
	Active         bool                                `json:"active"`
	ExpiresAt      string                              `json:"expires_at,omitempty"`
	Token          string                              `json:"token,omitempty"`
}

// ListPATOutput holds a paginated list of project service account PATs.
type ListPATOutput struct {
	toolutil.HintableOutput
	Tokens     []PATOutput               `json:"tokens"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// toOutput converts the GitLab API response to the tool output format, filling
// from the decoded account and from what the capture read beside it.
func toOutput(account *gl.ProjectServiceAccount, extra toolutil.ServiceAccountExtra) Output {
	return Output{
		ID:               account.ID,
		Name:             account.Name,
		Username:         account.Username,
		Email:            account.Email,
		UnconfirmedEmail: account.UnconfirmedEmail,
		PublicEmail:      extra.PublicEmail,
		External:         extra.External,
	}
}

func toPATOutput(token *gl.PersonalAccessToken, extra toolutil.TokenExtra) PATOutput {
	out := PATOutput{
		ID:             token.ID,
		Name:           token.Name,
		Revoked:        token.Revoked,
		LastUsedIPs:    token.LastUsedIPs,
		Description:    token.Description,
		Scopes:         token.Scopes,
		Granular:       extra.Granular,
		GranularScopes: toolutil.NewTokenGranularScopes(token.GranularScopes),
		UserID:         token.UserID,
		Active:         token.Active,
		Token:          token.Token,
	}
	if token.CreatedAt != nil {
		out.CreatedAt = token.CreatedAt.Format(time.RFC3339)
	}
	if token.LastUsedAt != nil {
		out.LastUsedAt = token.LastUsedAt.Format(time.RFC3339)
	}
	if token.ExpiresAt != nil {
		out.ExpiresAt = time.Time(*token.ExpiresAt).Format(toolutil.DateFormatISO)
	}
	return out
}

// ListInput holds parameters for listing project service accounts.
type ListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
	OrderBy string `json:"order_by,omitempty" jsonschema:"Order by id or username"`
	Sort    string `json:"sort,omitempty" jsonschema:"Sort direction: asc or desc"`
}

// List retrieves service accounts for a project.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if input.ProjectID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if err := ctx.Err(); err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gl.ListProjectServiceAccountsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, input.KeysetPaginationInput)
	if input.OrderBy != "" {
		opts.OrderBy = &input.OrderBy
	}
	if input.Sort != "" {
		opts.Sort = &input.Sort
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	accounts, resp, err := client.GL().Projects.ListProjectServiceAccounts(input.ProjectID.String(), opts, gl.WithContext(ctx), toolutil.KeysetContinuation(input.KeysetPaginationInput))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("list project service accounts", err)
	}
	extras, err := toolutil.CapturedServiceAccounts(captured, len(accounts))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("list project service accounts", err)
	}
	out := make([]Output, len(accounts))
	for i, account := range accounts {
		out[i] = toOutput(account, extras[i])
	}
	return ListOutput{Accounts: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// GetInput holds parameters for retrieving one project service account.
type GetInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ServiceAccountID int64                `json:"service_account_id" jsonschema:"Service account user ID,required"`
}

// Get retrieves one service account of a project through
// GET /projects/:id/service_accounts/:user_id, which GitLab mounts from 19.4.
// A 404 is left to the route's not-found answer, which says what it can mean:
// no such account in the project, or an instance older than the route.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.ServiceAccountID == 0 {
		return Output{}, toolutil.ErrFieldRequired("service_account_id")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	account, _, err := client.GL().Projects.GetProjectServiceAccount(input.ProjectID.String(), input.ServiceAccountID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErr("get project service account", err)
	}
	extra, err := toolutil.CapturedServiceAccount(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("get project service account", err)
	}
	return toOutput(account, extra), nil
}

// CreateInput holds parameters for creating a project service account.
type CreateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Name      string               `json:"name,omitempty" jsonschema:"Service account name"`
	Username  string               `json:"username,omitempty" jsonschema:"Service account username"`
	Email     string               `json:"email,omitempty" jsonschema:"Service account email"`
}

// Create creates a new project service account.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gl.CreateProjectServiceAccountOptions{}
	if input.Name != "" {
		opts.Name = &input.Name
	}
	if input.Username != "" {
		opts.Username = &input.Username
	}
	if input.Email != "" {
		opts.Email = &input.Email
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	account, _, err := client.GL().Projects.CreateProjectServiceAccount(input.ProjectID.String(), opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithMessage("create project service account", err)
	}
	extra, err := toolutil.CapturedServiceAccount(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("create project service account", err)
	}
	return toOutput(account, extra), nil
}

// UpdateInput holds parameters for updating a project service account.
type UpdateInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ServiceAccountID int64                `json:"service_account_id" jsonschema:"Service account user ID,required"`
	Name             string               `json:"name,omitempty" jsonschema:"New name"`
	Username         string               `json:"username,omitempty" jsonschema:"New username"`
	Email            string               `json:"email,omitempty" jsonschema:"New email"`
}

// Update updates a project service account.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.ServiceAccountID == 0 {
		return Output{}, toolutil.ErrFieldRequired("service_account_id")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gl.UpdateProjectServiceAccountOptions{}
	if input.Name != "" {
		opts.Name = &input.Name
	}
	if input.Username != "" {
		opts.Username = &input.Username
	}
	if input.Email != "" {
		opts.Email = &input.Email
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	account, _, err := client.GL().Projects.UpdateProjectServiceAccount(input.ProjectID.String(), input.ServiceAccountID, opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithMessage("update project service account", err)
	}
	extra, err := toolutil.CapturedServiceAccount(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("update project service account", err)
	}
	return toOutput(account, extra), nil
}

// DeleteInput holds parameters for deleting a project service account.
type DeleteInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ServiceAccountID int64                `json:"service_account_id" jsonschema:"Service account user ID,required"`
	HardDelete       *bool                `json:"hard_delete,omitempty" jsonschema:"Hard delete the service account"`
}

// Delete deletes a project service account.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if input.ServiceAccountID == 0 {
		return toolutil.ErrFieldRequired("service_account_id")
	}
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gl.DeleteProjectServiceAccountOptions{HardDelete: input.HardDelete}
	_, err := client.GL().Projects.DeleteProjectServiceAccount(input.ProjectID.String(), input.ServiceAccountID, opts, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithMessage("delete project service account", err)
	}
	return nil
}

// ListPATInput holds parameters for listing project service account PATs.
//
// It offers offset pagination only. GitLab pages these tokens with
// paginate_with_strategies over a PersonalAccessToken relation, and that class
// has no keyset ordering and is not a Project, so GitLab answers
// pagination=keyset with 405 and otherwise pages by offset, which reads page
// and per_page alone and ignores page_token. The route does not declare
// order_by, it hands the token finder its declared params alone, and the
// finder orders by sort (lib/api/project_service_accounts.rb and
// finder_params in lib/api/helpers/personal_access_tokens_helpers.rb at
// v19.5.0-ee). None of the three does anything a caller wants, so the input
// does not take them (issue 1165).
type ListPATInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ServiceAccountID int64                `json:"service_account_id" jsonschema:"Service account user ID,required"`
	toolutil.PaginationInput
	CreatedAfter   string `json:"created_after,omitempty" jsonschema:"Filter tokens created after RFC3339 datetime or YYYY-MM-DD date"`
	CreatedBefore  string `json:"created_before,omitempty" jsonschema:"Filter tokens created before RFC3339 datetime or YYYY-MM-DD date"`
	ExpiresAfter   string `json:"expires_after,omitempty" jsonschema:"Filter tokens expiring after YYYY-MM-DD date"`
	ExpiresBefore  string `json:"expires_before,omitempty" jsonschema:"Filter tokens expiring before YYYY-MM-DD date"`
	LastUsedAfter  string `json:"last_used_after,omitempty" jsonschema:"Filter tokens last used after RFC3339 datetime or YYYY-MM-DD date"`
	LastUsedBefore string `json:"last_used_before,omitempty" jsonschema:"Filter tokens last used before RFC3339 datetime or YYYY-MM-DD date"`
	Revoked        *bool  `json:"revoked,omitempty" jsonschema:"Filter by revoked state"`
	UserID         int64  `json:"user_id,omitempty" jsonschema:"Filter by user ID"`
	Search         string `json:"search,omitempty" jsonschema:"Search token names"`
	Sort           string `json:"sort,omitempty" jsonschema:"Sort order: created_asc, created_desc, expires_asc, expires_desc, last_used_asc, last_used_desc, name_asc, name_desc"`
	State          string `json:"state,omitempty" jsonschema:"Token state filter: all, active or inactive. Omitted, GitLab lists every state"`
}

// ListPATs retrieves personal access tokens for a project service account.
func ListPATs(ctx context.Context, client *gitlabclient.Client, input ListPATInput) (ListPATOutput, error) {
	if input.ProjectID == "" {
		return ListPATOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.ServiceAccountID == 0 {
		return ListPATOutput{}, toolutil.ErrFieldRequired("service_account_id")
	}
	if err := ctx.Err(); err != nil {
		return ListPATOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts, err := listPATOptions(input)
	if err != nil {
		return ListPATOutput{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	tokens, resp, err := client.GL().Projects.ListProjectServiceAccountPersonalAccessTokens(input.ProjectID.String(), input.ServiceAccountID, opts, gl.WithContext(ctx))
	if err != nil {
		return ListPATOutput{}, toolutil.WrapErr("list project service account PATs", err)
	}
	extras, err := toolutil.CapturedTokens(captured, len(tokens))
	if err != nil {
		return ListPATOutput{}, toolutil.WrapErr("list project service account PATs", err)
	}
	out := make([]PATOutput, len(tokens))
	for i, token := range tokens {
		out[i] = toPATOutput(token, extras[i])
	}
	return ListPATOutput{Tokens: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// CreatePATInput holds parameters for creating a project service account PAT.
type CreatePATInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ServiceAccountID int64                `json:"service_account_id" jsonschema:"Service account user ID,required"`
	Name             string               `json:"name" jsonschema:"Token name,required"`
	Scopes           []string             `json:"scopes" jsonschema:"Token scopes. GitLab refuses the registry scopes where its container registry is off and the virtual_registry ones where its dependency proxy is. granular alone grants nothing,required"`
	Description      string               `json:"description,omitempty" jsonschema:"Token description"`
	ExpiresAt        string               `json:"expires_at,omitempty" jsonschema:"Expiration date in YYYY-MM-DD format"`
}

// CreatePAT creates a new personal access token for a project service account.
func CreatePAT(ctx context.Context, client *gitlabclient.Client, input CreatePATInput) (PATOutput, error) {
	if input.ProjectID == "" {
		return PATOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.ServiceAccountID == 0 {
		return PATOutput{}, toolutil.ErrFieldRequired("service_account_id")
	}
	if input.Name == "" {
		return PATOutput{}, toolutil.ErrFieldRequired("name")
	}
	if len(input.Scopes) == 0 {
		return PATOutput{}, toolutil.ErrFieldRequired("scopes")
	}
	if err := ctx.Err(); err != nil {
		return PATOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	expiresAt, err := toolutil.ParseDateField("expires_at", input.ExpiresAt)
	if err != nil {
		return PATOutput{}, err
	}
	opts := &gl.CreateProjectServiceAccountPersonalAccessTokenOptions{
		Name:      &input.Name,
		Scopes:    &input.Scopes,
		ExpiresAt: expiresAt,
	}
	if input.Description != "" {
		opts.Description = &input.Description
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	token, _, err := client.GL().Projects.CreateProjectServiceAccountPersonalAccessToken(input.ProjectID.String(), input.ServiceAccountID, opts, gl.WithContext(ctx))
	if err != nil {
		return PATOutput{}, toolutil.WrapErrWithMessage("create project service account PAT", err)
	}
	return capturedPATOutput("create project service account PAT", token, captured)
}

// capturedPATOutput converts one token with what its captured answer carries
// beside the SDK's decode, or reports the answer the type cannot hold.
func capturedPATOutput(op string, token *gl.PersonalAccessToken, captured *gitlabclient.ResponseCapture) (PATOutput, error) {
	extra, err := toolutil.CapturedToken(captured)
	if err != nil {
		return PATOutput{}, toolutil.WrapErr(op, err)
	}
	return toPATOutput(token, extra), nil
}

// RevokePATInput holds parameters for revoking a project service account PAT.
type RevokePATInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ServiceAccountID int64                `json:"service_account_id" jsonschema:"Service account user ID,required"`
	TokenID          int64                `json:"token_id" jsonschema:"Personal access token ID to revoke,required"`
}

// RevokePAT revokes a personal access token for a project service account.
func RevokePAT(ctx context.Context, client *gitlabclient.Client, input RevokePATInput) error {
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if input.ServiceAccountID == 0 {
		return toolutil.ErrFieldRequired("service_account_id")
	}
	if input.TokenID == 0 {
		return toolutil.ErrFieldRequired("token_id")
	}
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	_, err := client.GL().Projects.RevokeProjectServiceAccountPersonalAccessToken(input.ProjectID.String(), input.ServiceAccountID, input.TokenID, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) || toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
			return toolutil.WrapErrWithHint("revoke project service account PAT", err, projectServiceAccountTokenHint)
		}
		return toolutil.WrapErrWithMessage("revoke project service account PAT", err)
	}
	return nil
}

// RotatePATInput holds parameters for rotating a project service account PAT.
type RotatePATInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ServiceAccountID int64                `json:"service_account_id" jsonschema:"Service account user ID,required"`
	TokenID          int64                `json:"token_id" jsonschema:"Personal access token ID to rotate,required"`
	ExpiresAt        string               `json:"expires_at,omitempty" jsonschema:"New expiration date in YYYY-MM-DD format"`
}

// RotatePAT rotates a personal access token for a project service account.
func RotatePAT(ctx context.Context, client *gitlabclient.Client, input RotatePATInput) (PATOutput, error) {
	if input.ProjectID == "" {
		return PATOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.ServiceAccountID == 0 {
		return PATOutput{}, toolutil.ErrFieldRequired("service_account_id")
	}
	if input.TokenID == 0 {
		return PATOutput{}, toolutil.ErrFieldRequired("token_id")
	}
	if err := ctx.Err(); err != nil {
		return PATOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	expiresAt, err := toolutil.ParseDateField("expires_at", input.ExpiresAt)
	if err != nil {
		return PATOutput{}, err
	}
	opts := &gl.RotateProjectServiceAccountPersonalAccessTokenOptions{ExpiresAt: expiresAt}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	token, _, err := client.GL().Projects.RotateProjectServiceAccountPersonalAccessToken(input.ProjectID.String(), input.ServiceAccountID, input.TokenID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) || toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
			return PATOutput{}, toolutil.WrapErrWithHint(opRotateProjectServiceAccountPAT, err, projectServiceAccountTokenHint)
		}
		return PATOutput{}, toolutil.WrapErrWithMessage(opRotateProjectServiceAccountPAT, err)
	}
	return capturedPATOutput(opRotateProjectServiceAccountPAT, token, captured)
}

func listPATOptions(input ListPATInput) (*gl.ListProjectServiceAccountPersonalAccessTokensOptions, error) {
	opts := &gl.ListProjectServiceAccountPersonalAccessTokensOptions{
		Revoked: input.Revoked,
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: input.CreatedAfter, Dest: &opts.CreatedAfter},
		toolutil.TimeInput{Field: "created_before", Value: input.CreatedBefore, Dest: &opts.CreatedBefore},
		toolutil.TimeInput{Field: "last_used_after", Value: input.LastUsedAfter, Dest: &opts.LastUsedAfter},
		toolutil.TimeInput{Field: "last_used_before", Value: input.LastUsedBefore, Dest: &opts.LastUsedBefore},
	); err != nil {
		return nil, err
	}
	if err := toolutil.ParseDateInputs(
		toolutil.DateInput{Field: "expires_after", Value: input.ExpiresAfter, Dest: &opts.ExpiresAfter},
		toolutil.DateInput{Field: "expires_before", Value: input.ExpiresBefore, Dest: &opts.ExpiresBefore},
	); err != nil {
		return nil, err
	}
	if input.UserID != 0 {
		opts.UserID = &input.UserID
	}
	if input.Search != "" {
		opts.Search = &input.Search
	}
	if input.Sort != "" {
		opts.Sort = &input.Sort
	}
	if input.State != "" {
		opts.State = &input.State
	}
	return opts, nil
}
