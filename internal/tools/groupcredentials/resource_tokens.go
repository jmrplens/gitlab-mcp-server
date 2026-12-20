// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupcredentials

import (
	"context"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The credentials inventory routes client-go does not model
// (ee/lib/api/manage/groups.rb): the group and project access tokens under a
// group, their revocation and rotation, and the rotation of an enterprise
// user's personal access token. Each request is built here.
const (
	resourceTokensPath      = "groups/%s/manage/resource_access_tokens"
	resourceTokenPath       = "groups/%s/manage/resource_access_tokens/%d"
	resourceTokenRotatePath = "groups/%s/manage/resource_access_tokens/%d/rotate"
	personalTokenRotatePath = "groups/%s/manage/personal_access_tokens/%d/rotate"
)

// The operations each error is wrapped with, and the params they name.
const (
	opListResourceTokens  = "list group resource access tokens" //nolint:gosec // G101: an operation name, not a credential.
	opRevokeResourceToken = "revoke group resource access token"
	opRotateResourceToken = "rotate group resource access token"
	opRotatePAT           = "rotate group personal access token"
	paramGroupID          = "group_id"
	paramTokenID          = "token_id"
)

// The hints a refusal carries. GitLab serves the inventory routes on
// GitLab.com only (ee/lib/api/manage/groups.rb), and the catalog withholds
// these actions from a self-managed instance, so a 404 a session sees comes
// from GitLab.com and means the group or token is not there, as for the
// four actions of group_credentials.go. The license and the role are named
// only where GitLab's answer leaves a missing permission open
// (wrapInventoryErr), so a 404 or a token GitLab rejected is not sent to
// look for either.
const (
	resourceTokenInventoryHint = "verify group_id with group.get; GitLab serves the group credential inventory (/groups/:id/manage) on GitLab.com only"
	resourceTokenHint          = "verify token_id with group.credential_list_resource_tokens; GitLab serves the group credential inventory on GitLab.com only"
	personalTokenRotateHint    = "verify token_id with group.credential_list_pats; GitLab rotates only the token of an enterprise user or service account of the group, and serves the group credential inventory on GitLab.com only"
	inventoryPermissionHint    = "the inventory requires Ultimate and the Owner role in the top-level group"
)

// The second meaning a 403 has on a route that names a token. Past the
// permission check every inventory route makes, ee/lib/api/manage/groups.rb
// answers a plain 403 to the group's owner as well when the token is not one
// the inventory holds: a personal access token whose user is neither an
// enterprise user nor a service account of the group, or a resource access
// token that is not a bot's of a group or project in the group's hierarchy.
// That cause is named first, since the license and the role are what the
// caller most likely has already.
const (
	personalTokenOwnerHint = "GitLab answers 403 even to the group's owner when the token's user is neither an enterprise user nor a service account of the group; otherwise " + inventoryPermissionHint
	resourceTokenOwnerHint = "GitLab answers 403 even to the group's owner when the token is not a bot's token of a group or project in the group's hierarchy; otherwise " + inventoryPermissionHint
)

// wrapInventoryErr wraps a refused inventory request: the availability hint
// on a 404, that hint with the license and role on an answer that leaves a
// missing permission open, and GitLab's message alone otherwise.
func wrapInventoryErr(op string, err error, hint string) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, hint)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hint+"; "+inventoryPermissionHint)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}

// wrapTokenErr is wrapInventoryErr for a route that names a token, whose 403
// does not only mean a missing permission: there the hint names the token
// GitLab refuses to touch before the license and the role (ownerHint). The
// status is checked beside IsPermissionRefusal, so a fine-grained grant
// refusal and a refused account keep wrapInventoryErr's answer.
func wrapTokenErr(op string, err error, hint, ownerHint string) error {
	if toolutil.IsHTTPStatus(err, http.StatusForbidden) && toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err, hint+"; "+ownerHint)
	}
	return wrapInventoryErr(op, err, hint)
}

// newInventoryRequest builds an inventory request. It is a test seam, and a
// method expression so each handler's call stays a raw request the 1:1
// audit's walk finds at the handler's own site. No input reaches the
// construction failure: every path escapes the group it interpolates, so it
// always unescapes, the query and the body always encode, and the one
// option passed never fails.
var newInventoryRequest = (*gl.Client).NewRequest

// ListResourceTokensInput filters the group and project access tokens under
// a group.
type ListResourceTokensInput struct {
	GroupID        toolutil.StringOrInt `json:"group_id"                   jsonschema:"Top-level group ID or URL-encoded path,required"`
	Search         string               `json:"search,omitempty"           jsonschema:"Return tokens whose name contains this text"`
	State          string               `json:"state,omitempty"            jsonschema:"Return tokens in this state: all, active or inactive. Omitted, GitLab lists every state"`
	Revoked        *bool                `json:"revoked,omitempty"          jsonschema:"Return only revoked tokens (true) or only tokens not revoked (false)"`
	CreatedAfter   string               `json:"created_after,omitempty"    jsonschema:"Return tokens created on or after this time (RFC 3339, e.g. 2026-01-15T10:00:00Z)"`
	CreatedBefore  string               `json:"created_before,omitempty"   jsonschema:"Return tokens created on or before this time (RFC 3339)"`
	LastUsedAfter  string               `json:"last_used_after,omitempty"  jsonschema:"Return tokens last used on or after this time (RFC 3339)"`
	LastUsedBefore string               `json:"last_used_before,omitempty" jsonschema:"Return tokens last used on or before this time (RFC 3339)"`
	ExpiresAfter   string               `json:"expires_after,omitempty"    jsonschema:"Return tokens that expire on or after this date (YYYY-MM-DD)"`
	ExpiresBefore  string               `json:"expires_before,omitempty"   jsonschema:"Return tokens that expire before this date (YYYY-MM-DD)"`
	Sort           string               `json:"sort,omitempty"             jsonschema:"Order of the tokens, such as created_asc, created_desc, expires_asc, last_used_desc or name_asc"`
	toolutil.PaginationInput
}

// listResourceTokensQuery is the query of the listing.
type listResourceTokensQuery struct {
	gl.ListOptions
	Search         string      `url:"search,omitempty"           json:"search,omitempty"`
	State          string      `url:"state,omitempty"            json:"state,omitempty"`
	Revoked        *bool       `url:"revoked,omitempty"          json:"revoked,omitempty"`
	CreatedAfter   *time.Time  `url:"created_after,omitempty"    json:"created_after,omitempty"`
	CreatedBefore  *time.Time  `url:"created_before,omitempty"   json:"created_before,omitempty"`
	LastUsedAfter  *time.Time  `url:"last_used_after,omitempty"  json:"last_used_after,omitempty"`
	LastUsedBefore *time.Time  `url:"last_used_before,omitempty" json:"last_used_before,omitempty"`
	ExpiresAfter   *gl.ISOTime `url:"expires_after,omitempty"    json:"expires_after,omitempty"`
	ExpiresBefore  *gl.ISOTime `url:"expires_before,omitempty"   json:"expires_before,omitempty"`
}

// ResourceTokenInput names one group or project access token of the
// inventory.
type ResourceTokenInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Top-level group ID or URL-encoded path,required"`
	TokenID int64                `json:"token_id" jsonschema:"ID of the group or project access token, as group.credential_list_resource_tokens answers it,required"`
}

// RotateTokenInput names a token to rotate and when the new one expires.
type RotateTokenInput struct {
	GroupID   toolutil.StringOrInt `json:"group_id"             jsonschema:"Top-level group ID or URL-encoded path,required"`
	TokenID   int64                `json:"token_id"             jsonschema:"ID of the token to rotate,required"`
	ExpiresAt string               `json:"expires_at,omitempty" jsonschema:"Date the new token expires (YYYY-MM-DD). Omitted, it expires one week after the rotation where token expiry is enforced"`
}

// rotateBody is the body of a rotation.
type rotateBody struct {
	ExpiresAt *gl.ISOTime `json:"expires_at,omitempty"`
}

// ResourceTokenOutput is one group or project access token of the inventory,
// as API::Entities::ResourceAccessToken renders it. Token is set only on the
// answer of a rotation, the one time GitLab shows the new token.
type ResourceTokenOutput struct {
	toolutil.HintableOutput
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	Scopes       []string `json:"scopes"`
	Active       bool     `json:"active"`
	Revoked      bool     `json:"revoked"`
	UserID       int64    `json:"user_id"`
	AccessLevel  int64    `json:"access_level,omitempty"`
	Role         string   `json:"role,omitempty"`
	ResourceType string   `json:"resource_type,omitempty"`
	ResourceID   int64    `json:"resource_id,omitempty"`
	CreatedAt    string   `json:"created_at,omitempty"`
	ExpiresAt    string   `json:"expires_at,omitempty"`
	LastUsedAt   string   `json:"last_used_at,omitempty"`
	LastUsedIPs  []string `json:"last_used_ips,omitempty"`
	// Granular says whether the token is a fine-grained one, and
	// GranularScopes are its grants, which GitLab sends for a fine-grained
	// token on a route that asks for them, as the rotation of a personal
	// access token does.
	Granular       bool                                `json:"granular"`
	GranularScopes []toolutil.TokenGranularScopeOutput `json:"granular_scopes,omitempty"`
	Token          string                              `json:"token,omitempty"`
	// Personal is set on the answer of a personal access token's rotation,
	// so the card's next step names the inventory that lists the token; it
	// is not published.
	Personal bool `json:"-"`
}

// tokenResponse decodes a resource access token and a personal access token
// alike, the second carrying no access level or resource.
type tokenResponse struct {
	ID             int64                               `json:"id"`
	Name           string                              `json:"name"`
	Description    string                              `json:"description"`
	Scopes         []string                            `json:"scopes"`
	Active         bool                                `json:"active"`
	Revoked        bool                                `json:"revoked"`
	UserID         int64                               `json:"user_id"`
	AccessLevel    int64                               `json:"access_level"`
	Role           string                              `json:"role"`
	ResourceType   string                              `json:"resource_type"`
	ResourceID     int64                               `json:"resource_id"`
	CreatedAt      *time.Time                          `json:"created_at"`
	ExpiresAt      *gl.ISOTime                         `json:"expires_at"`
	LastUsedAt     *time.Time                          `json:"last_used_at"`
	LastUsedIPs    []string                            `json:"last_used_ips"`
	Granular       bool                                `json:"granular"`
	GranularScopes []toolutil.TokenGranularScopeOutput `json:"granular_scopes"`
	Token          string                              `json:"token"`
}

// ResourceTokenListOutput is one page of the inventory's resource access
// tokens.
type ResourceTokenListOutput struct {
	toolutil.HintableOutput
	Tokens     []ResourceTokenOutput     `json:"tokens"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListResourceTokens lists the group and project access tokens under a
// group, through GET /groups/:id/manage/resource_access_tokens.
func ListResourceTokens(ctx context.Context, client *gitlabclient.Client, in ListResourceTokensInput) (ResourceTokenListOutput, error) {
	if err := requireGroupID(ctx, opListResourceTokens, in.GroupID); err != nil {
		return ResourceTokenListOutput{}, err
	}
	query := listResourceTokensQuery{Search: in.Search, State: in.State, Revoked: in.Revoked}
	toolutil.ApplyListOptions(&query.ListOptions, in.PaginationInput, toolutil.KeysetPaginationInput{})
	query.Sort = in.Sort
	if err := parseTimeFilters(&query, in); err != nil {
		return ResourceTokenListOutput{}, err
	}
	path := fmt.Sprintf(resourceTokensPath, gl.PathEscape(in.GroupID.String()))
	req, err := newInventoryRequest(client.GL(), http.MethodGet, path, &query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ResourceTokenListOutput{}, toolutil.WrapErr(opListResourceTokens, err)
	}
	var tokens []tokenResponse
	resp, err := client.GL().Do(req, &tokens)
	if err != nil {
		return ResourceTokenListOutput{}, wrapInventoryErr(opListResourceTokens, err, resourceTokenInventoryHint)
	}
	out := ResourceTokenListOutput{Tokens: make([]ResourceTokenOutput, len(tokens)), Pagination: toolutil.PaginationFromResponse(resp)}
	for i, t := range tokens {
		out.Tokens[i] = toResourceTokenOutput(t)
	}
	return out, nil
}

// parseTimeFilters reads the six time filters of the listing; one that does
// not parse refuses the call rather than listing unfiltered.
func parseTimeFilters(query *listResourceTokensQuery, in ListResourceTokensInput) error {
	times := []struct {
		field, value string
		dest         **time.Time
	}{
		{"created_after", in.CreatedAfter, &query.CreatedAfter},
		{"created_before", in.CreatedBefore, &query.CreatedBefore},
		{"last_used_after", in.LastUsedAfter, &query.LastUsedAfter},
		{"last_used_before", in.LastUsedBefore, &query.LastUsedBefore},
	}
	for _, t := range times {
		parsed, err := toolutil.ParseTimeField(t.field, t.value)
		if err != nil {
			return fmt.Errorf("%s: %w", opListResourceTokens, err)
		}
		*t.dest = parsed
	}
	if err := toolutil.ParseDateInputs(
		toolutil.DateInput{Field: "expires_after", Value: in.ExpiresAfter, Dest: &query.ExpiresAfter},
		toolutil.DateInput{Field: "expires_before", Value: in.ExpiresBefore, Dest: &query.ExpiresBefore},
	); err != nil {
		return fmt.Errorf("%s: %w", opListResourceTokens, err)
	}
	return nil
}

// RevokeResourceToken revokes a group or project access token under a
// group, through DELETE /groups/:id/manage/resource_access_tokens/:id.
func RevokeResourceToken(ctx context.Context, client *gitlabclient.Client, in ResourceTokenInput) error {
	if err := requireToken(ctx, opRevokeResourceToken, in.GroupID, in.TokenID); err != nil {
		return err
	}
	path := fmt.Sprintf(resourceTokenPath, gl.PathEscape(in.GroupID.String()), in.TokenID)
	req, err := newInventoryRequest(client.GL(), http.MethodDelete, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErrWithMessage(opRevokeResourceToken, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return wrapTokenErr(opRevokeResourceToken, err, resourceTokenHint, resourceTokenOwnerHint)
	}
	return nil
}

// RotateResourceToken rotates a group or project access token under a
// group, through POST /groups/:id/manage/resource_access_tokens/:id/rotate.
// The old token stops working and the answer carries the new one.
func RotateResourceToken(ctx context.Context, client *gitlabclient.Client, in RotateTokenInput) (ResourceTokenOutput, error) {
	if err := requireToken(ctx, opRotateResourceToken, in.GroupID, in.TokenID); err != nil {
		return ResourceTokenOutput{}, err
	}
	path := fmt.Sprintf(resourceTokenRotatePath, gl.PathEscape(in.GroupID.String()), in.TokenID)
	return rotate(ctx, client, opRotateResourceToken, path, in.ExpiresAt, resourceTokenHint, resourceTokenOwnerHint)
}

// RotatePersonalToken rotates an enterprise user's personal access token,
// through POST /groups/:id/manage/personal_access_tokens/:id/rotate. The
// old token stops working and the answer carries the new one.
func RotatePersonalToken(ctx context.Context, client *gitlabclient.Client, in RotateTokenInput) (ResourceTokenOutput, error) {
	if err := requireToken(ctx, opRotatePAT, in.GroupID, in.TokenID); err != nil {
		return ResourceTokenOutput{}, err
	}
	path := fmt.Sprintf(personalTokenRotatePath, gl.PathEscape(in.GroupID.String()), in.TokenID)
	out, err := rotate(ctx, client, opRotatePAT, path, in.ExpiresAt, personalTokenRotateHint, personalTokenOwnerHint)
	out.Personal = err == nil
	return out, err
}

// rotate sends a rotation with the expiry given and decodes the new token.
// The token reaches the output and nothing else: an error carries GitLab's
// refusal, which never holds one.
func rotate(ctx context.Context, client *gitlabclient.Client, op, path, expiresAt, hint, ownerHint string) (ResourceTokenOutput, error) {
	body := rotateBody{}
	if err := toolutil.ParseDateInputs(toolutil.DateInput{Field: "expires_at", Value: expiresAt, Dest: &body.ExpiresAt}); err != nil {
		return ResourceTokenOutput{}, fmt.Errorf("%s: %w", op, err)
	}
	req, err := newInventoryRequest(client.GL(), http.MethodPost, path, &body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ResourceTokenOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	var rotated tokenResponse
	if _, err = client.GL().Do(req, &rotated); err != nil {
		return ResourceTokenOutput{}, wrapTokenErr(op, err, hint, ownerHint)
	}
	out := toResourceTokenOutput(rotated)
	out.Token = rotated.Token
	return out, nil
}

// requireGroupID refuses, before any request, a call that has ended or
// names no group.
func requireGroupID(ctx context.Context, op string, groupID toolutil.StringOrInt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if groupID.String() == "" {
		return toolutil.ErrRequiredString(op, paramGroupID)
	}
	return nil
}

// requireToken is requireGroupID for an action that names a token as well.
func requireToken(ctx context.Context, op string, groupID toolutil.StringOrInt, tokenID int64) error {
	if err := requireGroupID(ctx, op, groupID); err != nil {
		return err
	}
	if tokenID <= 0 {
		return toolutil.ErrRequiredInt64(op, paramTokenID)
	}
	return nil
}

// toResourceTokenOutput converts a decoded token without its secret, which
// only the rotation publishes: a listing never echoes a token, even when
// GitLab's answer carries one.
func toResourceTokenOutput(t tokenResponse) ResourceTokenOutput {
	out := ResourceTokenOutput{
		ID: t.ID, Name: t.Name, Description: t.Description, Scopes: t.Scopes, Active: t.Active, Revoked: t.Revoked,
		UserID: t.UserID, AccessLevel: t.AccessLevel, Role: t.Role, ResourceType: t.ResourceType, ResourceID: t.ResourceID,
		CreatedAt: toolutil.RFC3339Ptr(t.CreatedAt), LastUsedAt: toolutil.RFC3339Ptr(t.LastUsedAt),
		LastUsedIPs: t.LastUsedIPs, Granular: t.Granular, GranularScopes: t.GranularScopes,
	}
	if t.ExpiresAt != nil {
		out.ExpiresAt = t.ExpiresAt.String()
	}
	return out
}
