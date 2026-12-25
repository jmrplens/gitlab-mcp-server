// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package impersonationtokens

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/tokengrantdata"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const errUserIDPositive = "user_id must be a positive integer"

// grantNeedsGitLab196Hint explains the 400 an instance older than GitLab 19.6
// answers a grant on the administrator token route with: the route requires
// classic scopes there and ignores granular_scopes, so the refusal names the
// parameter the caller did not send rather than the one it did.
const grantNeedsGitLab196Hint = "the administrator route takes granular_scopes from GitLab 19.6 on; an older instance requires classic scopes there, so send scopes instead, or create the fine-grained token on GitLab 19.6 or later"

// Output represents an impersonation token: what [gl.ImpersonationToken]
// decodes, its description, its granular_scopes (set on a granular token the
// endpoint asked them for) and its last_used_ips (sent while the instance
// exposes them) included, plus what lib/api/entities/impersonation_token.rb
// sends and the SDK struct does not carry, read from the captured response
// (ADR-0021). The user_id comes from the personal access token entity it
// inherits, which the SDK models on PersonalAccessToken alone; impersonation
// and granular are on every impersonation token.
type Output struct {
	toolutil.HintableOutput
	ID             int64                               `json:"id"`
	Name           string                              `json:"name"`
	Active         bool                                `json:"active"`
	Token          string                              `json:"token,omitempty"`
	Scopes         []string                            `json:"scopes"`
	Granular       bool                                `json:"granular"`
	GranularScopes []toolutil.TokenGranularScopeOutput `json:"granular_scopes,omitempty"`
	Revoked        bool                                `json:"revoked"`
	Description    string                              `json:"description,omitempty"`
	UserID         int64                               `json:"user_id"`
	Impersonation  bool                                `json:"impersonation"`
	CreatedAt      string                              `json:"created_at,omitempty"`
	ExpiresAt      string                              `json:"expires_at,omitempty"`
	LastUsedAt     string                              `json:"last_used_at,omitempty"`
	LastUsedIPs    []string                            `json:"last_used_ips,omitempty"`
}

// ListOutput holds one page of a user's impersonation tokens and the
// pagination GitLab sent with it.
type ListOutput struct {
	toolutil.HintableOutput
	Tokens     []Output                  `json:"tokens"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// PATOutput represents a personal access token.
type PATOutput struct {
	toolutil.HintableOutput
	toolutil.PersonalTokenOutput
}

// RevokeOutput confirms a token revocation.
type RevokeOutput struct {
	toolutil.HintableOutput
	UserID  int64 `json:"user_id"`
	TokenID int64 `json:"token_id"`
	Revoked bool  `json:"revoked"`
}

// --- Input types ---.

// ListInput holds parameters for listing impersonation tokens. It mirrors
// v2.GetAllImpersonationTokensOptions (the embedded ListOptions plus the state
// filter), exposing offset pagination; its keyset fields are not offered,
// since GitLab pages this list by offset alone. The other filters are the ones
// GitLab reads on the route and that struct does not carry.
type ListInput struct {
	UserID         int64  `json:"user_id" jsonschema:"GitLab user ID,required"`
	State          string `json:"state,omitempty" jsonschema:"Filter by state: all, active, or inactive"`
	Search         string `json:"search,omitempty" jsonschema:"Filter tokens by name (partial match)"`
	Revoked        *bool  `json:"revoked,omitempty" jsonschema:"Filter by revoked status: true to return only revoked tokens, false for non-revoked"`
	CreatedAfter   string `json:"created_after,omitempty" jsonschema:"Return tokens created at or after this ISO 8601 time, such as 2026-01-01T08:30:00Z. A plain date is read as midnight UTC"`
	CreatedBefore  string `json:"created_before,omitempty" jsonschema:"Return tokens created at or before this ISO 8601 time, such as 2026-02-01T18:00:00Z. A plain date is read as midnight UTC"`
	ExpiresAfter   string `json:"expires_after,omitempty" jsonschema:"Return tokens that expire on or after this date (YYYY-MM-DD)"`
	ExpiresBefore  string `json:"expires_before,omitempty" jsonschema:"Return tokens that expire before this date (YYYY-MM-DD)"`
	LastUsedAfter  string `json:"last_used_after,omitempty" jsonschema:"Return tokens last used at or after this ISO 8601 time, such as 2026-01-01T08:30:00Z. A plain date is read as midnight UTC"`
	LastUsedBefore string `json:"last_used_before,omitempty" jsonschema:"Return tokens last used at or before this ISO 8601 time, such as 2026-02-01T18:00:00Z. A plain date is read as midnight UTC"`
	Sort           string `json:"sort,omitempty" jsonschema:"Sort order, a field and a direction in one value: created_asc, created_desc, expires_asc, expires_desc, last_used_asc, last_used_desc, name_asc or name_desc. GitLab 19.6 or later reads it, and an older instance ignores it"`
	toolutil.PaginationInput
}

// unmodeledFilters returns the filters of the list client-go's options do not
// carry, or the refusal of a time or date that does not parse. GitLab declares
// the creation and last use filters DateTime, so each goes as the instant
// given, and the expiry ones Date.
func (input ListInput) unmodeledFilters() (toolutil.UnmodeledParams, error) {
	var createdAfter, createdBefore, lastUsedAfter, lastUsedBefore *time.Time
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: input.CreatedAfter, Dest: &createdAfter},
		toolutil.TimeInput{Field: "created_before", Value: input.CreatedBefore, Dest: &createdBefore},
		toolutil.TimeInput{Field: "last_used_after", Value: input.LastUsedAfter, Dest: &lastUsedAfter},
		toolutil.TimeInput{Field: "last_used_before", Value: input.LastUsedBefore, Dest: &lastUsedBefore},
	); err != nil {
		return nil, err
	}
	var expiresAfter, expiresBefore *gl.ISOTime
	if err := toolutil.ParseDateInputs(
		toolutil.DateInput{Field: "expires_after", Value: input.ExpiresAfter, Dest: &expiresAfter},
		toolutil.DateInput{Field: "expires_before", Value: input.ExpiresBefore, Dest: &expiresBefore},
	); err != nil {
		return nil, err
	}
	return toolutil.UnmodeledParams{
		"search":           input.Search,
		"revoked":          input.Revoked,
		"created_after":    createdAfter,
		"created_before":   createdBefore,
		"expires_after":    expiresAfter,
		"expires_before":   expiresBefore,
		"last_used_after":  lastUsedAfter,
		"last_used_before": lastUsedBefore,
	}, nil
}

// GetInput identifies a specific impersonation token.
type GetInput struct {
	UserID  int64 `json:"user_id" jsonschema:"GitLab user ID,required"`
	TokenID int64 `json:"token_id" jsonschema:"Impersonation token ID,required"`
}

// CreateInput holds parameters for creating an impersonation token: a
// classic one with scopes or a fine-grained one with granular_scopes, never
// both.
type CreateInput struct {
	UserID         int64                               `json:"user_id" jsonschema:"GitLab user ID,required"`
	Name           string                              `json:"name" jsonschema:"Name of the impersonation token,required"`
	Description    string                              `json:"description,omitempty" jsonschema:"Description of the token, up to 255 characters"`
	Scopes         []string                            `json:"scopes,omitempty" jsonschema:"Classic scopes of the token. Send this or granular_scopes, not both. GitLab refuses the registry scopes where its container registry is off and the virtual_registry ones where its dependency proxy is. granular alone grants nothing"`
	GranularScopes []tokengrantdata.GranularScopeInput `json:"granular_scopes,omitempty" jsonschema:"Grant of a fine-grained token, one entry per access and its permissions. Send this or scopes, not both"`
	ExpiresAt      string                              `json:"expires_at,omitempty" jsonschema:"Token expiration date (YYYY-MM-DD)"`
}

// RevokeInput identifies a token to revoke.
type RevokeInput struct {
	UserID  int64 `json:"user_id" jsonschema:"GitLab user ID,required"`
	TokenID int64 `json:"token_id" jsonschema:"Impersonation token ID to revoke,required"`
}

// CreatePATInput holds parameters for creating a personal access token for a
// user: a classic one with scopes or, from GitLab 19.6, a fine-grained one with
// granular_scopes, exactly one of the two as the route declares
// (exactly_one_of in lib/api/users.rb).
type CreatePATInput struct {
	UserID         int64                               `json:"user_id" jsonschema:"GitLab user ID,required"`
	Name           string                              `json:"name" jsonschema:"Name of the personal access token,required"`
	Scopes         []string                            `json:"scopes,omitempty" jsonschema:"Classic scopes of the token. Send this or granular_scopes, not both. GitLab refuses the registry scopes where its container registry is off and the virtual_registry ones where its dependency proxy is. granular alone grants nothing"`
	GranularScopes []tokengrantdata.GranularScopeInput `json:"granular_scopes,omitempty" jsonschema:"Grant of a fine-grained token, one entry per access and its permissions, applied to the user the token is for (GitLab 19.6 and later). Send this or scopes, not both"`
	Description    string                              `json:"description,omitempty" jsonschema:"Description for the token"`
	ExpiresAt      string                              `json:"expires_at,omitempty" jsonschema:"Token expiration date (YYYY-MM-DD)"`
}

// --- Conversion helpers ---.

func toOutput(t *gl.ImpersonationToken, extra toolutil.ImpersonationTokenExtra) Output {
	o := Output{
		ID:             t.ID,
		Name:           t.Name,
		Active:         t.Active,
		Token:          t.Token,
		Scopes:         t.Scopes,
		Granular:       extra.Granular,
		GranularScopes: toolutil.NewTokenGranularScopes(t.GranularScopes),
		Revoked:        t.Revoked,
		Description:    t.Description,
		UserID:         extra.UserID,
		Impersonation:  extra.Impersonation,
		LastUsedIPs:    t.LastUsedIPs,
	}
	if t.CreatedAt != nil {
		o.CreatedAt = t.CreatedAt.Format(time.RFC3339)
	}
	if t.ExpiresAt != nil {
		o.ExpiresAt = time.Time(*t.ExpiresAt).Format(toolutil.DateFormatISO)
	}
	if t.LastUsedAt != nil {
		o.LastUsedAt = t.LastUsedAt.Format(time.RFC3339)
	}
	return o
}

func toPATOutput(t *gl.PersonalAccessToken, extra toolutil.TokenExtra) PATOutput {
	return PATOutput{PersonalTokenOutput: toolutil.NewPersonalTokenOutput(t, extra)}
}

// --- Handlers ---.

// List retrieves one page of a user's impersonation tokens.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if input.UserID <= 0 {
		return ListOutput{}, errors.New(errUserIDPositive)
	}
	opts := &gl.GetAllImpersonationTokensOptions{}
	if input.State != "" {
		opts.State = new(input.State)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Sort != "" {
		opts.Sort = input.Sort
	}
	filters, err := input.unmodeledFilters()
	if err != nil {
		return ListOutput{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	tokens, resp, err := client.GL().Users.GetAllImpersonationTokens(input.UserID, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(filters))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("list_impersonation_tokens", err, http.StatusForbidden,
			"impersonation tokens require admin token; verify user_id with user.get; state must be one of {all, active, inactive}")
	}
	extras, err := toolutil.CapturedImpersonationTokens(captured, len(tokens))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("list_impersonation_tokens", err)
	}
	out := make([]Output, 0, len(tokens))
	for i, t := range tokens {
		out = append(out, toOutput(t, extras[i]))
	}
	return ListOutput{Tokens: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// Get retrieves a specific impersonation token.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.UserID <= 0 {
		return Output{}, errors.New(errUserIDPositive)
	}
	if input.TokenID <= 0 {
		return Output{}, errors.New("token_id must be a positive integer")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	token, _, err := client.GL().Users.GetImpersonationToken(input.UserID, input.TokenID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("get_impersonation_token", err, http.StatusNotFound,
			"verify token_id with user.list_impersonation_tokens; admin token required; the token may have been revoked")
	}
	return capturedOutput("get_impersonation_token", token, captured)
}

// capturedOutput converts one impersonation token with what its captured
// answer carries beside the SDK's decode, or reports the answer the type
// cannot hold.
func capturedOutput(op string, token *gl.ImpersonationToken, captured *gitlabclient.ResponseCapture) (Output, error) {
	extra, err := toolutil.CapturedImpersonationToken(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	return toOutput(token, extra), nil
}

// Create creates an impersonation token for a user.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if input.UserID <= 0 {
		return Output{}, errors.New(errUserIDPositive)
	}
	if input.Name == "" {
		return Output{}, toolutil.ErrFieldRequired("name")
	}
	expiresAt, err := toolutil.ParseDateField("expires_at", input.ExpiresAt)
	if err != nil {
		return Output{}, fmt.Errorf("create_impersonation_token: %w", err)
	}
	if grantErr := tokengrantdata.CheckGrant(input.Scopes, input.GranularScopes); grantErr != nil {
		return Output{}, grantErr
	}
	granular := tokengrantdata.Options(input.GranularScopes)
	opts := &gl.CreateImpersonationTokenOptions{
		Name:           new(input.Name),
		GranularScopes: granular,
	}
	if len(input.Scopes) > 0 {
		opts.Scopes = &input.Scopes
	}
	if input.Description != "" {
		opts.Description = new(input.Description)
	}
	if expiresAt != nil {
		opts.ExpiresAt = new(time.Time(*expiresAt))
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	token, _, err := client.GL().Users.CreateImpersonationToken(input.UserID, opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, tokengrantdata.WrapCreateErr("create_impersonation_token", err, granular != nil, toolutil.IsPermissionRefusal,
			"creating impersonation tokens requires admin token; scopes must be from {"+strings.Join(toolutil.PersonalAccessTokenScopes(), ", ")+"}; expires_at format YYYY-MM-DD")
	}
	return capturedOutput("create_impersonation_token", token, captured)
}

// Revoke revokes an impersonation token.
func Revoke(ctx context.Context, client *gitlabclient.Client, input RevokeInput) (RevokeOutput, error) {
	if input.UserID <= 0 {
		return RevokeOutput{}, errors.New(errUserIDPositive)
	}
	if input.TokenID <= 0 {
		return RevokeOutput{}, errors.New("token_id must be a positive integer")
	}
	_, err := client.GL().Users.RevokeImpersonationToken(input.UserID, input.TokenID, gl.WithContext(ctx))
	if err != nil {
		return RevokeOutput{}, toolutil.WrapErrWithStatusHint("revoke_impersonation_token", err, http.StatusNotFound,
			"verify token_id with user.list_impersonation_tokens; admin token required; the token may already be revoked")
	}
	return RevokeOutput{UserID: input.UserID, TokenID: input.TokenID, Revoked: true}, nil
}

// CreatePAT creates a personal access token for a user (admin only).
func CreatePAT(ctx context.Context, client *gitlabclient.Client, input CreatePATInput) (PATOutput, error) {
	if input.UserID <= 0 {
		return PATOutput{}, errors.New(errUserIDPositive)
	}
	if input.Name == "" {
		return PATOutput{}, toolutil.ErrFieldRequired("name")
	}
	expiresAt, err := toolutil.ParseDateField("expires_at", input.ExpiresAt)
	if err != nil {
		return PATOutput{}, fmt.Errorf("create_personal_access_token: %w", err)
	}
	if grantErr := tokengrantdata.CheckGrant(input.Scopes, input.GranularScopes); grantErr != nil {
		return PATOutput{}, grantErr
	}
	granular := tokengrantdata.Options(input.GranularScopes)
	opts := &gl.CreatePersonalAccessTokenOptions{
		Name:           new(input.Name),
		GranularScopes: granular,
		ExpiresAt:      expiresAt,
	}
	if len(input.Scopes) > 0 {
		opts.Scopes = &input.Scopes
	}
	if input.Description != "" {
		opts.Description = new(input.Description)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	token, _, err := client.GL().Users.CreatePersonalAccessToken(input.UserID, opts, gl.WithContext(ctx))
	if err != nil && granular != nil && toolutil.IsHTTPStatus(err, http.StatusBadRequest) && toolutil.ContainsAny(err, "scopes is missing") {
		return PATOutput{}, toolutil.WrapErrWithHint("create_personal_access_token", err, grantNeedsGitLab196Hint)
	}
	if err != nil {
		return PATOutput{}, tokengrantdata.WrapCreateErr("create_personal_access_token", err, granular != nil, toolutil.IsPermissionRefusal,
			"creating PAT for another user requires admin token; scopes must include valid PAT scopes; expires_at format YYYY-MM-DD")
	}
	extra, err := toolutil.CapturedToken(captured)
	if err != nil {
		return PATOutput{}, toolutil.WrapErr("create_personal_access_token", err)
	}
	return toPATOutput(token, extra), nil
}

// The Markdown formatters of this package live in markdown.go, with the
// package's other rendering, so that a card and the list it belongs to are
// read and changed together.
