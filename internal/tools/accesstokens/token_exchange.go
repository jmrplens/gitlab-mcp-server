// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package accesstokens

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// tokenExchangePath is the experimental route that mints a short-lived JWT
// for one modular service's audience (ee/lib/api/authn/token_exchange.rb).
// Only GitLab's EE codebase mounts it, and client-go has no method for it, so
// the request is built here.
const tokenExchangePath = "token_exchange"

// tokenExchangeMaxExpiresIn is the longest lifetime the route accepts, the
// largest max_ttl of the audiences GitLab 19.7 declares (twelve hours).
const tokenExchangeMaxExpiresIn = 12 * 60 * 60

// The hints a refusal of the exchange carries.
const (
	tokenExchangeBadRequestHint = "audience must be one GitLab knows and serves to this caller, such as gitlab-artifact-registry " +
		"(gitlab-autoflow, gitlab-repositories and gitlab-gitregister each sit behind a feature flag), and expires_in a number " +
		"of seconds from 1 to 43200. gitlab-repositories and gitlab-gitregister also need resource, the global ID of a project " +
		"you can see, where invalid_target means it is missing, hidden from you or of the wrong type, and take read, write or both as scope"
	tokenExchangeForbiddenHint = "the credential cannot grant what was asked: an audience bound to a resource needs your role to allow every " +
		"action in scope and a classic token with the api, read_repository or write_repository scope, since a fine-grained token " +
		"is refused there, and every other audience needs the api scope"
	tokenExchangeNotFoundHint = "the instance serves no token exchange (only GitLab Enterprise Edition mounts it), " +
		"or organization_id names an organization the caller cannot mint for"
	tokenExchangeConflictHint = "the caller belongs to more than one organization with Artifact Central (the Artifact Registry), so pass organization_id to choose one"
)

// TokenExchangeInput is what the exchange takes: the audience the token is
// minted for, how long it should live, the organization it is minted for and,
// for an audience bound to a resource, that resource and the actions granted
// on it. GitLab requires the audience of every credential but a CI/CD ID
// token, which names it in a claim and which this server never holds.
type TokenExchangeInput struct {
	Audience       string `json:"audience" jsonschema:"Modular service the token is minted for. GitLab serves gitlab-artifact-registry to every caller and refuses each of the others where its feature flag is off,required"`
	ExpiresIn      int    `json:"expires_in,omitempty" jsonschema:"Requested lifetime in seconds, from 1 to 43200 (default 300). GitLab may grant less, depending on the audience and the credential the request carries"`
	OrganizationID int64  `json:"organization_id,omitempty" jsonschema:"ID of the organization to mint the token for. Needed for Artifact Central (audience gitlab-artifact-registry) when the caller belongs to more than one"`
	Resource       string `json:"resource,omitempty" jsonschema:"Global ID of the resource the token grants access to, such as gid://gitlab/Project/1. The gitlab-gitregister audience also takes the full path of the project. Required for the gitlab-repositories and gitlab-gitregister audiences and ignored for the others. GitLab 19.7 and later"`
	Scope          string `json:"scope,omitempty" jsonschema:"Actions to grant on the resource, separated by a space: read, write or both (default read). Read only for the gitlab-repositories and gitlab-gitregister audiences. GitLab 19.7 and later"`
}

// TokenExchangeOutput is the JWT GitLab minted, under the names of
// API::Entities::Authn::TokenExchange, which follow RFC 8693. access_token and
// token carry the same value: GitLab sends the second for the Artifact
// Registry and Docker clients that read it. Scope is the grant on the
// resource, sent only for an audience bound to one.
type TokenExchangeOutput struct {
	toolutil.HintableOutput
	AccessToken     string `json:"access_token"`
	IssuedTokenType string `json:"issued_token_type,omitempty"`
	TokenType       string `json:"token_type,omitempty"`
	ExpiresIn       int    `json:"expires_in,omitempty"`
	Scope           string `json:"scope,omitempty"`
	Token           string `json:"token,omitempty"`
}

// tokenExchangeRequest is the documented POST body.
type tokenExchangeRequest struct {
	Audience       string `json:"audience"`
	ExpiresIn      int    `json:"expires_in,omitempty"`
	OrganizationID int64  `json:"organization_id,omitempty"`
	Resource       string `json:"resource,omitempty"`
	Scope          string `json:"scope,omitempty"`
}

// TokenExchange mints a short-lived JWT for one modular service's audience,
// through POST /token_exchange.
func TokenExchange(ctx context.Context, client *gitlabclient.Client, input TokenExchangeInput) (TokenExchangeOutput, error) {
	const op = "token_exchange"
	if err := ctx.Err(); err != nil {
		return TokenExchangeOutput{}, err
	}
	audience := strings.TrimSpace(input.Audience)
	if audience == "" {
		return TokenExchangeOutput{}, toolutil.WrapErrWithMessage(op, toolutil.ErrFieldRequired("audience"))
	}
	if input.ExpiresIn < 0 || input.ExpiresIn > tokenExchangeMaxExpiresIn {
		return TokenExchangeOutput{}, fmt.Errorf("%s: expires_in must be from 1 to %d seconds, got %d", op, tokenExchangeMaxExpiresIn, input.ExpiresIn)
	}
	body := tokenExchangeRequest{
		Audience: audience, ExpiresIn: input.ExpiresIn, OrganizationID: input.OrganizationID,
		Resource: input.Resource, Scope: input.Scope,
	}
	req, err := client.GL().NewRequest(http.MethodPost, tokenExchangePath, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return TokenExchangeOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	var out TokenExchangeOutput
	if _, err = client.GL().Do(req, &out); err != nil {
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
			return TokenExchangeOutput{}, toolutil.WrapErrWithHint(op, err, tokenExchangeBadRequestHint)
		case toolutil.IsHTTPStatus(err, http.StatusConflict):
			return TokenExchangeOutput{}, toolutil.WrapErrWithHint(op, err, tokenExchangeConflictHint)
		case isTokenExchangeGrantRefusal(err):
			return TokenExchangeOutput{}, toolutil.WrapErrWithHint(op, err, tokenExchangeForbiddenHint)
		}
		return TokenExchangeOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, tokenExchangeNotFoundHint)
	}
	return out, nil
}

// isTokenExchangeGrantRefusal reports whether a refused exchange is the one
// tokenExchangeForbiddenHint explains: the credential cannot grant the access
// asked for, or the audience needs the api scope. The route answers 403 for
// four other reasons as well (a job past its timeout, an audience that takes
// no bots or service accounts, a composite identity caller, a blocked
// account), and naming a role or a scope there would send the model looking
// for one, so those keep GitLab's own message alone.
func isTokenExchangeGrantRefusal(err error) bool {
	return toolutil.IsHTTPStatus(err, http.StatusForbidden) &&
		toolutil.IsPermissionRefusal(err) &&
		toolutil.ContainsAny(err, "cannot grant", "needs a token with the api scope")
}
