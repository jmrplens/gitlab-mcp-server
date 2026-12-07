// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package admintokens

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	retryablehttp "github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// tokenPath is the one route both actions send, the token in the body.
const tokenPath = "admin/token"

// The operations the actions wrap their errors with.
const (
	opIdentify = "gitlab_admin_token_identify"
	opRevoke   = "gitlab_admin_token_revoke"
)

// paramToken is the parameter that carries the token.
const paramToken = "token"

// The hints of a refused request. GitLab answers 422 for a token whose type
// it does not recognize, 404 for one it recognizes and holds no record of,
// 400 for a revocation it could not carry out, and 403 to a caller who is not
// an administrator.
const (
	hintUnsupported = "GitLab does not recognize the token's type. Pass the whole token exactly as it was issued, with its prefix, such as glpat-"
	hintNotFound    = "GitLab recognizes the token's type and holds no token with that value. It may have been deleted, or mistyped"
	hintNotRevoked  = "GitLab could not revoke the token, and the message says why. A token that is already revoked or expired cannot be revoked again"
	hintAdmin       = "the token information API needs an administrator token"
)

// TokenInput carries the token GitLab is asked about.
type TokenInput struct {
	Token string `json:"token" jsonschema:"The whole token as GitLab issued it, prefix included, such as a personal access token starting glpat-. It is sent in the request body and never shown back,required" secret:"true"`
}

// tokenBody is the body both requests send.
type tokenBody struct {
	Token string `json:"token"`
}

// Output is the record GitLab keeps of a token. GitLab renders it with the
// entity of the token's type, so only the fields that type has are set. It
// names no field that carries a token's value: whatever GitLab sends besides
// these is dropped when the answer is decoded.
type Output struct {
	toolutil.HintableOutput
	ID              int64    `json:"id"`
	Name            string   `json:"name,omitempty"`
	Description     string   `json:"description,omitempty"`
	Username        string   `json:"username,omitempty"`
	UserID          int64    `json:"user_id,omitempty"`
	AgentID         int64    `json:"agent_id,omitempty"`
	Scopes          []string `json:"scopes,omitempty"`
	Revoked         *bool    `json:"revoked,omitempty"`
	Active          *bool    `json:"active,omitempty"`
	Expired         *bool    `json:"expired,omitempty"`
	Status          string   `json:"status,omitempty"`
	RunnerType      string   `json:"runner_type,omitempty"`
	CreatedAt       string   `json:"created_at,omitempty"`
	LastUsedAt      string   `json:"last_used_at,omitempty"`
	ExpiresAt       string   `json:"expires_at,omitempty"`
	CreatedByUserID int64    `json:"created_by_user_id,omitempty"`
}

// Identify reads the record GitLab keeps of a token, through POST
// /admin/token.
func Identify(ctx context.Context, client *gitlabclient.Client, input TokenInput) (Output, error) {
	if err := requireToken(ctx, opIdentify, input.Token); err != nil {
		return Output{}, err
	}
	req, err := client.GL().NewRequest(http.MethodPost, tokenPath, tokenBody(input), []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, toolutil.WrapErr(opIdentify, err)
	}
	var out Output
	if _, err = client.GL().Do(req, &out); err != nil {
		return Output{}, refusal(opIdentify, err)
	}
	return out, nil
}

// Revoke revokes a token, through DELETE /admin/token. The token goes in the
// body, where GitLab reads it, rather than in the query client-go would
// encode a DELETE's options into, so it stays out of URLs and access logs.
func Revoke(ctx context.Context, client *gitlabclient.Client, input TokenInput) error {
	if err := requireToken(ctx, opRevoke, input.Token); err != nil {
		return err
	}
	req, err := client.GL().NewRequest(http.MethodDelete, tokenPath, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(opRevoke, err)
	}
	if err = setJSONBody(req, tokenBody(input)); err != nil {
		return toolutil.WrapErr(opRevoke, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return refusal(opRevoke, err)
	}
	return nil
}

// requireToken refuses, before any request, a call that has ended or carries
// no token.
func requireToken(ctx context.Context, op, token string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(token) == "" {
		return toolutil.ErrRequiredString(op, paramToken)
	}
	return nil
}

// setJSONBody gives a request its body as JSON.
func setJSONBody(req *retryablehttp.Request, body any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if setErr := req.SetBody(encoded); setErr != nil {
		return setErr
	}
	req.Header.Set("Content-Type", "application/json")
	return nil
}

// refusal wraps what GitLab refused a request with, adding the way out its
// status names. The administrator hint follows a permission refusal rather
// than a 403, since GitLab refuses a missing permission with 401 at a family
// of REST routes, and the revocation hint follows only a revocation's 400.
func refusal(op string, err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity):
		return toolutil.WrapErrWithHint(op, err, hintUnsupported)
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, hintNotFound)
	case op == opRevoke && toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(op, err, hintNotRevoked)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintAdmin)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}
