// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package accesstokens

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// errTokenIDInvalid identifies the err token ID invalid constant used by this package.
	errTokenIDInvalid = "token_id is required and must be > 0" //#nosec G101 -- false positive: error message, not a credential
	// hintTokenAlreadyRevoked is returned when revoking a token that the API
	// reports as not found.
	hintTokenAlreadyRevoked = "token already revoked or never existed. Nothing to do" //#nosec G101 -- error hint, not a credential
	// Operation names for the handlers that report under one name from their
	// hint, their other refusal and their capture alike.
	opRotateGroupToken        = "rotate group access token"         //#nosec G101 -- operation name, not a credential
	opRotatePersonalToken     = "rotate personal access token"      //#nosec G101 -- operation name, not a credential
	opListProjectTokens       = "list project access tokens"        //#nosec G101 -- operation name, not a credential
	opListGroupTokens         = "list group access tokens"          //#nosec G101 -- operation name, not a credential
	opListPersonalTokens      = "list personal access tokens"       //#nosec G101 -- operation name, not a credential
	opGetPersonalToken        = "get personal access token"         //#nosec G101 -- operation name, not a credential
	opSelfRotatePersonalToken = "self-rotate personal access token" //#nosec G101 -- operation name, not a credential
)

// The hints a refused caller is given. GitLab refuses each of these with 401
// rather than 403, so they are keyed on toolutil.IsPermissionRefusal and
// never on a status alone.
const (
	// hintProjectTokenRole names the role reading a project's access tokens
	// needs (lib/api/resource_access_tokens.rb:32 and 63), and the one rule
	// that withdraws read_resource_access_tokens whatever the role: an
	// administrator who disabled personal access tokens on the instance, which
	// on EE disables project and group access tokens with them
	// (ee/app/policies/ee/project_policy.rb:1412-1417,
	// app/policies/project_policy.rb:874-879).
	hintProjectTokenRole = "reading a project's access tokens needs the Maintainer or Owner role on the project, and GitLab refuses it whatever the role when an administrator has disabled personal access tokens on the instance, which disables project and group access tokens too" //#nosec G101 -- error hint, not a credential
	// hintGroupTokenRole is [hintProjectTokenRole] for a group
	// (ee/app/policies/ee/group_policy.rb:1174-1179,
	// app/policies/group_policy.rb:234-237).
	hintGroupTokenRole = "reading a group's access tokens needs the Owner role on the group, and GitLab refuses it whatever the role when an administrator has disabled personal access tokens on the instance, which disables project and group access tokens too" //#nosec G101 -- error hint, not a credential
	// hintProjectTokenRotateRefused is the rotate's answer to a token that is
	// missing or that the caller may not rotate, which GitLab tells apart
	// only for an administrator (lib/api/resource_access_tokens.rb:200).
	// "May not rotate" is manage_resource_access_tokens, which a role grants
	// and four policy rules withdraw whatever the role: a calling token that
	// is itself a project or group bot's (project_policy.rb:886-889), a
	// top-level group that disallows access token creation (:881-884,
	// :1089-1094), an administrator who disabled personal access tokens on the
	// instance, which on EE disables project and group access tokens with them
	// (ee/app/policies/ee/project_policy.rb:1412-1417,
	// project_policy.rb:874-879), and on GitLab.com a namespace whose plan
	// lacks the feature (ee/app/policies/ee/project_policy.rb:1403-1409). A
	// hint naming the role alone is false for a Maintainer's project access
	// token, which has it.
	hintProjectTokenRotateRefused = "token_id is not an active access token of this project, or the caller may not rotate it: that needs the Maintainer or Owner role, and GitLab refuses it whatever the role when the calling token is itself a project or group access token, when the top-level group does not allow access token creation, when an administrator has disabled personal access tokens on the instance (which disables project and group access tokens too), or on GitLab.com when the namespace's plan lacks access tokens. GitLab answers all of these the same unless you are an administrator. Check token_id with access.token_project_list" //#nosec G101 -- error hint, not a credential
	// hintGroupTokenRotateRefused is [hintProjectTokenRotateRefused] for a
	// group, under the same four rules (group_policy.rb:234-251 and 313-314,
	// ee/app/policies/ee/group_policy.rb:1166-1179): the disabled tokens
	// withdraw read_resource_access_tokens there, and a group grants
	// manage_resource_access_tokens only beside it.
	hintGroupTokenRotateRefused = "token_id is not an active access token of this group, or the caller may not rotate it: that needs the Owner role, and GitLab refuses it whatever the role when the calling token is itself a project or group access token, when the top-level group does not allow access token creation, when an administrator has disabled personal access tokens on the instance (which disables project and group access tokens too), or on GitLab.com when the group's plan lacks access tokens. GitLab answers all of these the same unless you are an administrator. Check token_id with access.token_group_list" //#nosec G101 -- error hint, not a credential
	// hintPersonalTokenNotFoundOrNotYours is the read-by-id answer to a
	// personal access token that is missing or belongs to someone else
	// (lib/api/personal_access_tokens.rb:73). Reading another user's token is
	// read_personal_access_token, which UserPolicy grants the token's owner
	// and an administrator alone.
	hintPersonalTokenNotFoundOrNotYours = "token_id is not one of your personal access tokens: either it does not exist or it belongs to another user, which only an administrator may act on, and GitLab answers the two the same unless you are one. Check token_id with access.token_personal_list" //#nosec G101 -- error hint, not a credential
	// hintPersonalTokenRotateNotFoundOrNotYours is
	// [hintPersonalTokenNotFoundOrNotYours] for the rotation
	// (lib/api/personal_access_tokens.rb:95 and 107), whose ability reaches
	// further: rotate_personal_access_token is also granted to whoever may
	// administer the service accounts of the group or project that
	// provisioned the token's owner (app/policies/user_policy.rb:53-66), the
	// Owner of that group or the Maintainer of that project.
	hintPersonalTokenRotateNotFoundOrNotYours = "token_id is not a personal access token you may rotate: either it does not exist or it belongs to another user, which only an administrator, or whoever administers the service accounts of the group or project that provisioned that user, may rotate, and GitLab answers the two the same for anyone else. Check token_id with access.token_personal_list" //#nosec G101 -- error hint, not a credential
	// hintNotAPersonalToken is what the routes about the calling token answer
	// a credential they authenticate and that is not a personal access token
	// with. That is an OAuth token: a credential GitLab cannot authenticate on
	// these routes, a CI job token included, never reaches that check,
	// because none of them allows a job token and authenticate! answers it
	// with its plain 401 first.
	hintNotAPersonalToken = "the calling credential is not a personal access token (an OAuth token, for example), and this action acts on the calling personal access token" //#nosec G101 -- error hint, not a credential
	// hintPersonalTokenRotateSelfUnauthenticated is the personal
	// self-rotation's answer to its API guard's 401, which is about a
	// credential GitLab did not authenticate on the route: a token that no
	// longer works, or one the route does not accept, such as a CI job token.
	hintPersonalTokenRotateSelfUnauthenticated = "GitLab did not authenticate the calling credential here: the token has already been rotated or revoked (a rotation revokes the token it replaces, so use the token it returned), or it is a credential this route does not accept, a CI job token for example" //#nosec G101 -- error hint, not a credential
	// hintProjectTokenNotFound is the project read's answer to the 404 GitLab
	// gives a caller who may read the project's tokens when the token is
	// missing.
	hintProjectTokenNotFound = "token_id not found on this project (already revoked or never existed) - use access.token_project_list to discover current token IDs" //#nosec G101 -- error hint, not a credential
	// hintGroupTokenNotFound is [hintProjectTokenNotFound] for a group.
	hintGroupTokenNotFound = "token_id not found on this group. Use access.token_group_list to discover current token IDs" //#nosec G101 -- error hint, not a credential
	// hintResourceTokenRotateSelfWrongKind is the self-rotation's answer to
	// a credential that is not a project or group bot's access token.
	hintResourceTokenRotateSelfWrongKind = "only a project or group access token can rotate itself here; a person's personal access token is rotated with access.token_personal_rotate_self, and an OAuth or CI job token cannot be rotated this way" //#nosec G101 -- error hint, not a credential
)

// ---------------------------------------------------------------------------
// Output types
// ---------------------------------------------------------------------------.

// Output represents a GitLab access token in responses: what the SDK's token
// structs decode, granular_scopes and last_used_ips included, plus what
// lib/api/entities/personal_access_token.rb and
// lib/api/entities/resource_access_token.rb send and neither struct carries,
// read from the captured response (ADR-0021). granular is on every token and
// resource_type on every project or group one; granular_scopes, last_used_ips
// and resource_id are sent under a condition, and personal tokens carry no
// resource at all.
type Output struct {
	toolutil.HintableOutput
	ID             int64                               `json:"id"`
	Name           string                              `json:"name"`
	Description    string                              `json:"description,omitempty"`
	Revoked        bool                                `json:"revoked"`
	Active         bool                                `json:"active"`
	Scopes         []string                            `json:"scopes,omitempty"`
	Granular       bool                                `json:"granular"`
	GranularScopes []toolutil.TokenGranularScopeOutput `json:"granular_scopes,omitempty"`
	UserID         int64                               `json:"user_id,omitempty"`
	AccessLevel    int                                 `json:"access_level,omitempty"`
	Role           string                              `json:"role,omitempty"`
	ResourceType   string                              `json:"resource_type,omitempty"`
	ResourceID     int64                               `json:"resource_id,omitempty"`
	CreatedAt      string                              `json:"created_at,omitempty"`
	LastUsedAt     string                              `json:"last_used_at,omitempty"`
	LastUsedIPs    []string                            `json:"last_used_ips,omitempty"`
	ExpiresAt      string                              `json:"expires_at,omitempty"`
	Token          string                              `json:"token,omitempty"`
}

// ListOutput holds a paginated list of access tokens.
type ListOutput struct {
	toolutil.HintableOutput
	Tokens     []Output                  `json:"tokens"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ---------------------------------------------------------------------------
// Converters
// ---------------------------------------------------------------------------.

// capturedProjectOutput converts one project access token with what its
// captured answer carries beside the SDK's decode, or reports the answer the
// type cannot hold.
func capturedProjectOutput(t *gl.ProjectAccessToken, captured *gitlabclient.ResponseCapture) (Output, error) {
	extra, err := toolutil.CapturedResourceToken(captured)
	if err != nil {
		return Output{}, err
	}
	return fromProjectToken(t, extra), nil
}

// capturedGroupOutput does the same for one group access token.
func capturedGroupOutput(t *gl.GroupAccessToken, captured *gitlabclient.ResponseCapture) (Output, error) {
	extra, err := toolutil.CapturedResourceToken(captured)
	if err != nil {
		return Output{}, err
	}
	return fromGroupToken(t, extra), nil
}

// capturedPersonalOutput does the same for one personal access token, which
// belongs to no resource and so reads the plain token extra.
func capturedPersonalOutput(t *gl.PersonalAccessToken, captured *gitlabclient.ResponseCapture) (Output, error) {
	extra, err := toolutil.CapturedToken(captured)
	if err != nil {
		return Output{}, err
	}
	return fromPersonalToken(t, extra), nil
}

// fromProjectToken maps from project token between API and evaluator models,
// with the fields the capture read beside the SDK.
func fromProjectToken(t *gl.ProjectAccessToken, extra toolutil.ResourceTokenExtra) Output {
	out := Output{
		ID:             t.ID,
		Name:           t.Name,
		Description:    t.Description,
		Revoked:        t.Revoked,
		Active:         t.Active,
		Scopes:         t.Scopes,
		Granular:       extra.Granular,
		GranularScopes: toolutil.NewTokenGranularScopes(t.GranularScopes),
		UserID:         t.UserID,
		AccessLevel:    int(t.AccessLevel),
		Role:           extra.Role,
		ResourceType:   extra.ResourceType,
		ResourceID:     extra.ResourceID,
		LastUsedIPs:    t.LastUsedIPs,
		Token:          t.Token,
	}
	if t.CreatedAt != nil {
		out.CreatedAt = t.CreatedAt.Format(time.RFC3339)
	}
	if t.LastUsedAt != nil {
		out.LastUsedAt = t.LastUsedAt.Format(time.RFC3339)
	}
	if t.ExpiresAt != nil {
		out.ExpiresAt = time.Time(*t.ExpiresAt).Format(toolutil.DateFormatISO)
	}
	return out
}

// fromGroupToken maps from group token between API and evaluator models,
// with the fields the capture read beside the SDK.
//
// client-go declares [gl.ProjectAccessToken] and [gl.GroupAccessToken] as two
// names for one unexported struct, and GitLab renders both through
// lib/api/entities/resource_access_token.rb, so the conversion is exact and
// the two kinds share one mapping rather than two that must be kept in step.
func fromGroupToken(t *gl.GroupAccessToken, extra toolutil.ResourceTokenExtra) Output {
	return fromProjectToken((*gl.ProjectAccessToken)(t), extra)
}

// fromPersonalToken maps from personal token between API and evaluator models.
func fromPersonalToken(t *gl.PersonalAccessToken, extra toolutil.TokenExtra) Output {
	out := Output{
		ID:             t.ID,
		Name:           t.Name,
		Description:    t.Description,
		Revoked:        t.Revoked,
		Active:         t.Active,
		Scopes:         t.Scopes,
		Granular:       extra.Granular,
		GranularScopes: toolutil.NewTokenGranularScopes(t.GranularScopes),
		UserID:         t.UserID,
		LastUsedIPs:    t.LastUsedIPs,
		Token:          t.Token,
	}
	if t.CreatedAt != nil {
		out.CreatedAt = t.CreatedAt.Format(time.RFC3339)
	}
	if t.LastUsedAt != nil {
		out.LastUsedAt = t.LastUsedAt.Format(time.RFC3339)
	}
	if t.ExpiresAt != nil {
		out.ExpiresAt = time.Time(*t.ExpiresAt).Format(toolutil.DateFormatISO)
	}
	return out
}

// ---------------------------------------------------------------------------
// Project Access Tokens
// ---------------------------------------------------------------------------.

// ProjectListInput defines parameters for listing project access tokens.
type ProjectListInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	State          string               `json:"state,omitempty" jsonschema:"Token state filter: all, active or inactive. Omitted, GitLab lists every state"`
	Search         string               `json:"search,omitempty" jsonschema:"Filter tokens by name (partial match)"`
	Revoked        *bool                `json:"revoked,omitempty" jsonschema:"Filter by revoked status: true to return only revoked tokens, false for non-revoked"`
	CreatedAfter   string               `json:"created_after,omitempty" jsonschema:"Return tokens created at or after this ISO 8601 time, such as 2026-01-01T08:30:00Z. A plain date is read as midnight UTC"`
	CreatedBefore  string               `json:"created_before,omitempty" jsonschema:"Return tokens created at or before this ISO 8601 time, such as 2026-02-01T18:00:00Z. A plain date is read as midnight UTC"`
	ExpiresAfter   string               `json:"expires_after,omitempty" jsonschema:"Return tokens that expire on or after this date (YYYY-MM-DD)"`
	ExpiresBefore  string               `json:"expires_before,omitempty" jsonschema:"Return tokens that expire before this date (YYYY-MM-DD)"`
	LastUsedAfter  string               `json:"last_used_after,omitempty" jsonschema:"Return tokens last used at or after this ISO 8601 time, such as 2026-01-01T08:30:00Z. A plain date is read as midnight UTC"`
	LastUsedBefore string               `json:"last_used_before,omitempty" jsonschema:"Return tokens last used at or before this ISO 8601 time, such as 2026-02-01T18:00:00Z. A plain date is read as midnight UTC"`
	Sort           string               `json:"sort,omitempty" jsonschema:"Sort order: created_asc, created_desc, expires_asc, expires_desc, last_used_asc, last_used_desc, name_asc, name_desc"`
	toolutil.PaginationInput
}

// projectTokenFilters returns the filters of the project token list client-go
// carries on the group and personal lists and not on this one, or the refusal
// of a time or date that does not parse.
func projectTokenFilters(input ProjectListInput) (toolutil.UnmodeledParams, error) {
	bounds, err := accessTokenDateFilters{
		createdAfter:   input.CreatedAfter,
		createdBefore:  input.CreatedBefore,
		expiresAfter:   input.ExpiresAfter,
		expiresBefore:  input.ExpiresBefore,
		lastUsedAfter:  input.LastUsedAfter,
		lastUsedBefore: input.LastUsedBefore,
	}.parse()
	if err != nil {
		return nil, err
	}
	return toolutil.UnmodeledParams{
		"search":           input.Search,
		"revoked":          input.Revoked,
		"created_after":    bounds.createdAfter,
		"created_before":   bounds.createdBefore,
		"expires_after":    bounds.expiresAfter,
		"expires_before":   bounds.expiresBefore,
		"last_used_after":  bounds.lastUsedAfter,
		"last_used_before": bounds.lastUsedBefore,
	}, nil
}

// ProjectList returns access tokens for a project.
func ProjectList(ctx context.Context, client *gitlabclient.Client, input ProjectListInput) (ListOutput, error) {
	if input.ProjectID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if err := ctx.Err(); err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gl.ListProjectAccessTokensOptions{}
	if input.State != "" {
		opts.State = new(input.State)
	}
	if input.Sort != "" {
		opts.Sort = input.Sort
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	filters, err := projectTokenFilters(input)
	if err != nil {
		return ListOutput{}, err
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	tokens, resp, err := client.GL().ProjectAccessTokens.ListProjectAccessTokens(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(filters))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return ListOutput{}, toolutil.WrapErrWithHint(opListProjectTokens, err, hintProjectTokenRole)
		}
		return ListOutput{}, toolutil.WrapErrWithMessage(opListProjectTokens, err)
	}
	extras, err := toolutil.CapturedResourceTokens(captured, len(tokens))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(opListProjectTokens, err)
	}

	items := make([]Output, len(tokens))
	for i, t := range tokens {
		items[i] = fromProjectToken(t, extras[i])
	}
	return ListOutput{Tokens: items, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ProjectGetInput defines parameters for getting a project access token.
type ProjectGetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	TokenID   int64                `json:"token_id"   jsonschema:"Access token ID,required"`
}

// ProjectGet returns a specific project access token.
func ProjectGet(ctx context.Context, client *gitlabclient.Client, input ProjectGetInput) (Output, error) {
	return getAccessToken(ctx, accessTokenGetArgs{
		scopeID:        input.ProjectID,
		tokenID:        input.TokenID,
		requiredField:  "project_id",
		operation:      "get project access token",
		notFoundHint:   hintProjectTokenNotFound,
		permissionHint: hintProjectTokenRole,
		get: func(scopeID string, tokenID int64) (Output, error) {
			capturingCtx, captured := gitlabclient.WithResponseCapture(ctx)
			t, _, err := client.GL().ProjectAccessTokens.GetProjectAccessToken(scopeID, tokenID, gl.WithContext(capturingCtx))
			if err != nil {
				return Output{}, err
			}
			return capturedProjectOutput(t, captured)
		},
	})
}

// accessTokenGetArgs is what one access-token read needs beyond its own
// service call: the identifiers to validate and the words to report under.
type accessTokenGetArgs struct {
	scopeID        toolutil.StringOrInt
	tokenID        int64
	requiredField  string
	operation      string
	notFoundHint   string
	permissionHint string
	get            func(string, int64) (Output, error)
}

// getAccessToken validates one read's identifiers, runs it, and reports a
// failure under the operation's own name, the way createAccessToken and
// rotateAccessToken do for the other two shapes.
func getAccessToken(ctx context.Context, args accessTokenGetArgs) (Output, error) {
	if args.scopeID == "" {
		return Output{}, toolutil.ErrFieldRequired(args.requiredField)
	}
	if args.tokenID == 0 {
		return Output{}, errors.New(errTokenIDInvalid)
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}
	out, err := args.get(string(args.scopeID), args.tokenID)
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return Output{}, toolutil.WrapErrWithHint(args.operation, err, args.permissionHint)
		}
		return Output{}, toolutil.WrapErrWithStatusHint(args.operation, err, http.StatusNotFound, args.notFoundHint)
	}
	return out, nil
}

// ProjectCreateInput defines parameters for creating a project access token.
type ProjectCreateInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	Name        string               `json:"name"                    jsonschema:"Token name,required"`
	Description string               `json:"description,omitempty"   jsonschema:"Token description"`
	Scopes      []string             `json:"scopes"                  jsonschema:"Token scopes. GitLab refuses the registry scopes where its container registry is off and the virtual_registry ones where its dependency proxy is. granular alone grants nothing,required"`
	AccessLevel int                  `json:"access_level,omitempty"  jsonschema:"Access level of the token (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner). Planner (15) and Security Manager (25) are granted only by an Owner of the project or by a member who holds that role, and any other level no higher than the caller's own. GitLab grants Maintainer when it is left out"`
	ExpiresAt   string               `json:"expires_at,omitempty"    jsonschema:"Expiry date in YYYY-MM-DD format"`
}

// projectTokenLevelRule is who may give a project access token which level,
// as ResourceAccessTokens::CreateService decides it through
// Gitlab::Access.level_encompasses?: Planner and Security Manager sit outside
// the role hierarchy, so a Maintainer is refused both. A group token needs no
// such rule, since only an Owner creates one.
const projectTokenLevelRule = "Planner (15) and Security Manager (25) are granted only by an Owner of the project or by a member who holds that role, and any other level no higher than the caller's own"

// ProjectCreate creates a new project access token.
func ProjectCreate(ctx context.Context, client *gitlabclient.Client, input ProjectCreateInput) (Output, error) {
	return createAccessToken(ctx, accessTokenCreateArgs{
		scopeID:        input.ProjectID,
		requiredField:  "project_id",
		operation:      "create project access token",
		validationHint: "validate scopes (" + scopesAnInstanceMayRefuse + "), access_level (one of " + toolutil.AccessTokenAccessLevels.Choices() + "; " + projectTokenLevelRule + "), and expires_at format (YYYY-MM-DD, must be within instance-configured maximum lifetime)",
		forbiddenHint:  "creating project access tokens requires Maintainer or Owner role; the requested access_level cannot exceed the caller's role",
		req:            accessTokenCreateRequest{Name: input.Name, Description: input.Description, Scopes: input.Scopes, AccessLevel: input.AccessLevel, ExpiresAt: input.ExpiresAt},
		create: func(scopeID string, req accessTokenCreateRequest, expiresAt *gl.ISOTime) (Output, error) {
			return createProjectAccessToken(ctx, client, scopeID, req, expiresAt)
		},
	})
}

func createProjectAccessToken(ctx context.Context, client *gitlabclient.Client, projectID string, req accessTokenCreateRequest, expiresAt *gl.ISOTime) (Output, error) {
	opts := &gl.CreateProjectAccessTokenOptions{Name: new(req.Name), Scopes: &req.Scopes, ExpiresAt: expiresAt}
	applyAccessTokenCreateOptions(req, func(value *string) { opts.Description = value }, func(value *gl.AccessLevelValue) { opts.AccessLevel = value })
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	token, _, err := client.GL().ProjectAccessTokens.CreateProjectAccessToken(projectID, opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, err
	}
	return capturedProjectOutput(token, captured)
}

// accessTokenCreateRequest is the shared, internal projection of the user-facing
// ProjectCreateInput / GroupCreateInput create payloads. Its json tags mirror the
// client-go Create{Project,Group}AccessTokenOptions url tags so the 1:1 struct
// auditor attributes the &gl.Create…AccessTokenOptions{} composite literals (built
// in createProjectAccessToken / createGroupAccessToken from this struct) to a
// tagged intermediate rather than reporting phantom missing inputs. Every field
// here is already surfaced on the public ProjectCreateInput / GroupCreateInput.
type accessTokenCreateRequest struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Scopes      []string `json:"scopes"`
	AccessLevel int      `json:"access_level,omitempty"`
	ExpiresAt   string   `json:"expires_at,omitempty"`
}

type accessTokenCreateArgs struct {
	scopeID        toolutil.StringOrInt
	requiredField  string
	operation      string
	validationHint string
	forbiddenHint  string
	req            accessTokenCreateRequest
	create         func(string, accessTokenCreateRequest, *gl.ISOTime) (Output, error)
}

func createAccessToken(ctx context.Context, args accessTokenCreateArgs) (Output, error) {
	if args.scopeID == "" {
		return Output{}, toolutil.ErrFieldRequired(args.requiredField)
	}
	if args.req.Name == "" {
		return Output{}, toolutil.ErrFieldRequired("name")
	}
	if len(args.req.Scopes) == 0 {
		return Output{}, toolutil.ErrFieldRequired("scopes")
	}
	if err := validateAccessTokenScopes(args.req.Scopes); err != nil {
		return Output{}, err
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}
	expiresAt, err := toolutil.ParseDateField("expires_at", args.req.ExpiresAt)
	if err != nil {
		return Output{}, err
	}
	out, err := args.create(string(args.scopeID), args.req, expiresAt)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint(args.operation, err, args.validationHint)
		}
		return Output{}, toolutil.WrapErrWithStatusHint(args.operation, err, http.StatusForbidden, args.forbiddenHint)
	}
	return out, nil
}

func applyAccessTokenCreateOptions(req accessTokenCreateRequest, setDescription func(*string), setAccessLevel func(*gl.AccessLevelValue)) {
	if req.Description != "" {
		setDescription(&req.Description)
	}
	if req.AccessLevel > 0 {
		level := gl.AccessLevelValue(req.AccessLevel)
		setAccessLevel(&level)
	}
}

// ProjectRotateInput defines parameters for rotating a project access token.
type ProjectRotateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"           jsonschema:"Project ID or URL-encoded path,required"`
	TokenID   int64                `json:"token_id"             jsonschema:"Access token ID,required"`
	ExpiresAt string               `json:"expires_at,omitempty" jsonschema:"New expiry date in YYYY-MM-DD format"`
}

// ProjectRotate rotates a project access token and returns the new token.
func ProjectRotate(ctx context.Context, client *gitlabclient.Client, input ProjectRotateInput) (Output, error) {
	return rotateAccessToken(ctx, accessTokenRotateArgs{
		scopeID:        input.ProjectID,
		tokenID:        input.TokenID,
		expiresAtValue: input.ExpiresAt,
		requiredField:  "project_id",
		operation:      "rotate project access token",
		validationHint: "token may already be revoked/expired; expires_at must be YYYY-MM-DD and within instance maximum lifetime",
		notFoundHint:   hintProjectTokenRotateRefused,
		rotate: func(scopeID string, tokenID int64, expiresAt *gl.ISOTime) (Output, error) {
			opts := &gl.RotateProjectAccessTokenOptions{ExpiresAt: expiresAt}
			capturingCtx, captured := gitlabclient.WithResponseCapture(ctx)
			token, _, err := client.GL().ProjectAccessTokens.RotateProjectAccessToken(scopeID, tokenID, opts, gl.WithContext(capturingCtx))
			if err != nil {
				return Output{}, err
			}
			return capturedProjectOutput(token, captured)
		},
	})
}

type accessTokenRotateArgs struct {
	scopeID        toolutil.StringOrInt
	tokenID        int64
	expiresAtValue string
	requiredField  string
	operation      string
	validationHint string
	notFoundHint   string
	rotate         func(string, int64, *gl.ISOTime) (Output, error)
}

func rotateAccessToken(ctx context.Context, args accessTokenRotateArgs) (Output, error) {
	if args.scopeID == "" {
		return Output{}, toolutil.ErrFieldRequired(args.requiredField)
	}
	if args.tokenID == 0 {
		return Output{}, errors.New(errTokenIDInvalid)
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}
	expiresAt, err := toolutil.ParseDateField("expires_at", args.expiresAtValue)
	if err != nil {
		return Output{}, err
	}
	out, err := args.rotate(string(args.scopeID), args.tokenID, expiresAt)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint(args.operation, err, args.validationHint)
		}
		if tokenNotFoundOrNotYours(err) {
			return Output{}, toolutil.WrapErrWithHint(args.operation, err, args.notFoundHint)
		}
		return Output{}, toolutil.WrapErrWithMessage(args.operation, err)
	}
	return out, nil
}

// tokenNotFoundOrNotYours reports whether err is the answer GitLab gives a
// token that is missing or that the caller may not act on. The rotate and
// read-by-id routes do not tell the two apart for anyone but an
// administrator: an administrator gets 404, and everyone else gets 401 for
// both (resource_access_tokens.rb:200, personal_access_tokens.rb:73 and 107),
// so one hint naming both is the only honest one.
func tokenNotFoundOrNotYours(err error) bool {
	return toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err)
}

// ProjectRevokeInput defines parameters for revoking a project access token.
type ProjectRevokeInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	TokenID   int64                `json:"token_id"   jsonschema:"Access token ID to revoke,required"`
}

// ProjectRevoke revokes a project access token.
func ProjectRevoke(ctx context.Context, client *gitlabclient.Client, input ProjectRevokeInput) error {
	if input.ProjectID == "" {
		return toolutil.ErrFieldRequired("project_id")
	}
	if input.TokenID == 0 {
		return errors.New(errTokenIDInvalid)
	}
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	_, err := client.GL().ProjectAccessTokens.RevokeProjectAccessToken(string(input.ProjectID), input.TokenID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("revoke project access token", err, http.StatusNotFound,
			hintTokenAlreadyRevoked)
	}
	return nil
}

// ProjectRotateSelfInput defines parameters for self-rotating a project access token.
type ProjectRotateSelfInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"           jsonschema:"Project ID or URL-encoded path,required"`
	ExpiresAt string               `json:"expires_at,omitempty" jsonschema:"New expiry date in YYYY-MM-DD format"`
}

// ProjectRotateSelf rotates the project access token used for the current request.
func ProjectRotateSelf(ctx context.Context, client *gitlabclient.Client, input ProjectRotateSelfInput) (Output, error) {
	return rotateSelfAccessToken(ctx, input.ProjectID, input.ExpiresAt, "project_id", "self-rotate project access token",
		"the calling token is not one of this project's access tokens, or has already been rotated or revoked; a rotation revokes the token it replaces, so use the token it returned",
		func(scopeID string, expiresAt *gl.ISOTime) (Output, error) {
			opts := &gl.RotateProjectAccessTokenOptions{ExpiresAt: expiresAt}
			capturingCtx, captured := gitlabclient.WithResponseCapture(ctx)
			token, _, err := client.GL().ProjectAccessTokens.RotateProjectAccessTokenSelf(scopeID, opts, gl.WithContext(capturingCtx))
			if err != nil {
				return Output{}, err
			}
			return capturedProjectOutput(token, captured)
		})
}

// ---------------------------------------------------------------------------
// Group Access Tokens
// ---------------------------------------------------------------------------.

// GroupListInput defines parameters for listing group access tokens.
type GroupListInput struct {
	GroupID        toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	State          string               `json:"state,omitempty" jsonschema:"Token state filter: all, active or inactive. Omitted, GitLab lists every state"`
	Search         string               `json:"search,omitempty" jsonschema:"Filter tokens by name (partial match)"`
	Revoked        *bool                `json:"revoked,omitempty" jsonschema:"Filter by revoked status: true to return only revoked tokens, false for non-revoked"`
	CreatedAfter   string               `json:"created_after,omitempty" jsonschema:"Return tokens created at or after this ISO 8601 time, such as 2026-01-01T08:30:00Z. A plain date is read as midnight UTC"`
	CreatedBefore  string               `json:"created_before,omitempty" jsonschema:"Return tokens created at or before this ISO 8601 time, such as 2026-02-01T18:00:00Z. A plain date is read as midnight UTC"`
	ExpiresAfter   string               `json:"expires_after,omitempty" jsonschema:"Return tokens that expire on or after this date (YYYY-MM-DD)"`
	ExpiresBefore  string               `json:"expires_before,omitempty" jsonschema:"Return tokens that expire before this date (YYYY-MM-DD)"`
	LastUsedAfter  string               `json:"last_used_after,omitempty" jsonschema:"Return tokens last used at or after this ISO 8601 time, such as 2026-01-01T08:30:00Z. A plain date is read as midnight UTC"`
	LastUsedBefore string               `json:"last_used_before,omitempty" jsonschema:"Return tokens last used at or before this ISO 8601 time, such as 2026-02-01T18:00:00Z. A plain date is read as midnight UTC"`
	Sort           string               `json:"sort,omitempty" jsonschema:"Sort order: created_asc, created_desc, expires_asc, expires_desc, last_used_asc, last_used_desc, name_asc, name_desc"`
	toolutil.PaginationInput
}

// GroupList returns access tokens for a group.
func GroupList(ctx context.Context, client *gitlabclient.Client, input GroupListInput) (ListOutput, error) {
	if input.GroupID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("group_id")
	}
	if err := ctx.Err(); err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gl.ListGroupAccessTokensOptions{}
	if input.State != "" {
		st := gl.AccessTokenState(input.State)
		opts.State = &st
	}
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	if input.Revoked != nil {
		opts.Revoked = input.Revoked
	}
	bounds, err := accessTokenDateFilters{
		createdAfter:   input.CreatedAfter,
		createdBefore:  input.CreatedBefore,
		expiresAfter:   input.ExpiresAfter,
		expiresBefore:  input.ExpiresBefore,
		lastUsedAfter:  input.LastUsedAfter,
		lastUsedBefore: input.LastUsedBefore,
	}.parse()
	if err != nil {
		return ListOutput{}, err
	}
	opts.ExpiresAfter, opts.ExpiresBefore = bounds.expiresAfter, bounds.expiresBefore
	if input.Sort != "" {
		sort := gl.AccessTokenSort(input.Sort)
		opts.Sort = &sort
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	tokens, resp, err := client.GL().GroupAccessTokens.ListGroupAccessTokens(string(input.GroupID), opts, gl.WithContext(ctx),
		toolutil.TimestampParam("created_after", bounds.createdAfter), toolutil.TimestampParam("created_before", bounds.createdBefore),
		toolutil.TimestampParam("last_used_after", bounds.lastUsedAfter), toolutil.TimestampParam("last_used_before", bounds.lastUsedBefore))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return ListOutput{}, toolutil.WrapErrWithHint(opListGroupTokens, err, hintGroupTokenRole)
		}
		return ListOutput{}, toolutil.WrapErrWithMessage(opListGroupTokens, err)
	}
	extras, err := toolutil.CapturedResourceTokens(captured, len(tokens))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(opListGroupTokens, err)
	}

	items := make([]Output, len(tokens))
	for i, t := range tokens {
		items[i] = fromGroupToken(t, extras[i])
	}
	return ListOutput{Tokens: items, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// GroupGetInput defines parameters for getting a group access token.
type GroupGetInput struct {
	GroupID toolutil.StringOrInt `json:"group_id"  jsonschema:"Group ID or URL-encoded path,required"`
	TokenID int64                `json:"token_id"  jsonschema:"Access token ID,required"`
}

// GroupGet returns a specific group access token.
func GroupGet(ctx context.Context, client *gitlabclient.Client, input GroupGetInput) (Output, error) {
	return getAccessToken(ctx, accessTokenGetArgs{
		scopeID:        input.GroupID,
		tokenID:        input.TokenID,
		requiredField:  "group_id",
		operation:      "get group access token",
		notFoundHint:   hintGroupTokenNotFound,
		permissionHint: hintGroupTokenRole,
		get: func(scopeID string, tokenID int64) (Output, error) {
			capturingCtx, captured := gitlabclient.WithResponseCapture(ctx)
			t, _, err := client.GL().GroupAccessTokens.GetGroupAccessToken(scopeID, tokenID, gl.WithContext(capturingCtx))
			if err != nil {
				return Output{}, err
			}
			return capturedGroupOutput(t, captured)
		},
	})
}

// GroupCreateInput defines parameters for creating a group access token.
type GroupCreateInput struct {
	GroupID     toolutil.StringOrInt `json:"group_id"                jsonschema:"Group ID or URL-encoded path,required"`
	Name        string               `json:"name"                    jsonschema:"Token name,required"`
	Description string               `json:"description,omitempty"   jsonschema:"Token description"`
	Scopes      []string             `json:"scopes"                  jsonschema:"Token scopes. GitLab refuses the registry scopes where its container registry is off and the virtual_registry ones where its dependency proxy is. granular alone grants nothing,required"`
	AccessLevel int                  `json:"access_level,omitempty"  jsonschema:"Access level of the token (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner), no higher than the caller's own. GitLab grants Maintainer when it is left out"`
	ExpiresAt   string               `json:"expires_at,omitempty"    jsonschema:"Expiry date in YYYY-MM-DD format"`
}

// GroupCreate creates a new group access token.
func GroupCreate(ctx context.Context, client *gitlabclient.Client, input GroupCreateInput) (Output, error) {
	return createAccessToken(ctx, accessTokenCreateArgs{
		scopeID:        input.GroupID,
		requiredField:  "group_id",
		operation:      "create group access token",
		validationHint: "validate scopes (" + scopesAnInstanceMayRefuse + "), access_level (one of " + toolutil.AccessTokenAccessLevels.Choices() + "), and expires_at format (YYYY-MM-DD)",
		forbiddenHint:  "creating group access tokens requires Owner role; the requested access_level cannot exceed the caller's role",
		req:            accessTokenCreateRequest{Name: input.Name, Description: input.Description, Scopes: input.Scopes, AccessLevel: input.AccessLevel, ExpiresAt: input.ExpiresAt},
		create: func(scopeID string, req accessTokenCreateRequest, expiresAt *gl.ISOTime) (Output, error) {
			return createGroupAccessToken(ctx, client, scopeID, req, expiresAt)
		},
	})
}

func createGroupAccessToken(ctx context.Context, client *gitlabclient.Client, groupID string, req accessTokenCreateRequest, expiresAt *gl.ISOTime) (Output, error) {
	opts := &gl.CreateGroupAccessTokenOptions{Name: new(req.Name), Scopes: &req.Scopes, ExpiresAt: expiresAt}
	applyAccessTokenCreateOptions(req, func(value *string) { opts.Description = value }, func(value *gl.AccessLevelValue) { opts.AccessLevel = value })
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	token, _, err := client.GL().GroupAccessTokens.CreateGroupAccessToken(groupID, opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, err
	}
	return capturedGroupOutput(token, captured)
}

// GroupRotateInput defines parameters for rotating a group access token.
type GroupRotateInput struct {
	GroupID   toolutil.StringOrInt `json:"group_id"             jsonschema:"Group ID or URL-encoded path,required"`
	TokenID   int64                `json:"token_id"             jsonschema:"Access token ID,required"`
	ExpiresAt string               `json:"expires_at,omitempty" jsonschema:"New expiry date in YYYY-MM-DD format"`
}

// GroupRotate rotates a group access token and returns the new token.
func GroupRotate(ctx context.Context, client *gitlabclient.Client, input GroupRotateInput) (Output, error) {
	if input.GroupID == "" {
		return Output{}, toolutil.ErrFieldRequired("group_id")
	}
	if input.TokenID == 0 {
		return Output{}, errors.New(errTokenIDInvalid)
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	expiresAt, err := toolutil.ParseDateField("expires_at", input.ExpiresAt)
	if err != nil {
		return Output{}, err
	}
	opts := &gl.RotateGroupAccessTokenOptions{ExpiresAt: expiresAt}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	token, _, err := client.GL().GroupAccessTokens.RotateGroupAccessToken(string(input.GroupID), input.TokenID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint(opRotateGroupToken, err,
				"token may already be revoked/expired; expires_at must be YYYY-MM-DD")
		}
		if tokenNotFoundOrNotYours(err) {
			return Output{}, toolutil.WrapErrWithHint(opRotateGroupToken, err, hintGroupTokenRotateRefused)
		}
		return Output{}, toolutil.WrapErrWithMessage(opRotateGroupToken, err)
	}
	out, err := capturedGroupOutput(token, captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(opRotateGroupToken, err)
	}
	return out, nil
}

// GroupRevokeInput defines parameters for revoking a group access token.
type GroupRevokeInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	TokenID int64                `json:"token_id" jsonschema:"Access token ID to revoke,required"`
}

// GroupRevoke revokes a group access token.
func GroupRevoke(ctx context.Context, client *gitlabclient.Client, input GroupRevokeInput) error {
	if input.GroupID == "" {
		return toolutil.ErrFieldRequired("group_id")
	}
	if input.TokenID == 0 {
		return errors.New(errTokenIDInvalid)
	}
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	_, err := client.GL().GroupAccessTokens.RevokeGroupAccessToken(string(input.GroupID), input.TokenID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("revoke group access token", err, http.StatusNotFound,
			hintTokenAlreadyRevoked)
	}
	return nil
}

// GroupRotateSelfInput defines parameters for self-rotating a group access token.
type GroupRotateSelfInput struct {
	GroupID   toolutil.StringOrInt `json:"group_id"             jsonschema:"Group ID or URL-encoded path,required"`
	ExpiresAt string               `json:"expires_at,omitempty" jsonschema:"New expiry date in YYYY-MM-DD format"`
}

// GroupRotateSelf rotates the group access token used for the current request.
func GroupRotateSelf(ctx context.Context, client *gitlabclient.Client, input GroupRotateSelfInput) (Output, error) {
	return rotateSelfAccessToken(ctx, input.GroupID, input.ExpiresAt, "group_id", "self-rotate group access token",
		"the calling token is not one of this group's access tokens, or has already been rotated or revoked; a rotation revokes the token it replaces, so use the token it returned",
		func(scopeID string, expiresAt *gl.ISOTime) (Output, error) {
			opts := &gl.RotateGroupAccessTokenOptions{ExpiresAt: expiresAt}
			capturingCtx, captured := gitlabclient.WithResponseCapture(ctx)
			token, _, err := client.GL().GroupAccessTokens.RotateGroupAccessTokenSelf(scopeID, opts, gl.WithContext(capturingCtx))
			if err != nil {
				return Output{}, err
			}
			return capturedGroupOutput(token, captured)
		})
}

func rotateSelfAccessToken(ctx context.Context, scopeID toolutil.StringOrInt, expiresAtValue, requiredField, operation, unauthorizedHint string, rotate func(string, *gl.ISOTime) (Output, error)) (Output, error) {
	if scopeID == "" {
		return Output{}, toolutil.ErrFieldRequired(requiredField)
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}
	expiresAt, err := toolutil.ParseDateField("expires_at", expiresAtValue)
	if err != nil {
		return Output{}, err
	}
	out, err := rotate(string(scopeID), expiresAt)
	if err != nil {
		// GitLab answers a credential of the wrong kind with 405 before it
		// looks the token up (resource_access_tokens/self_rotation.rb:40-41),
		// and a bot token that is not one of this project's or group's with
		// 401 (:46), which is the same status its API guard answers a revoked
		// token with. So the kind is the 405 and the 401 names both of its own.
		// The project lookup between the two (:43) answers 405 too, with its
		// own message, to a token naming a moved project by an old path. A
		// project's and a group's access tokens both reach that lookup, since
		// each is a project bot user, so its 405 is not the wrong kind, and it
		// is read first.
		if toolutil.IsMovedProjectRefusal(err) {
			return Output{}, toolutil.WrapErrWithMessage(operation, err)
		}
		if toolutil.IsHTTPStatus(err, http.StatusMethodNotAllowed) {
			return Output{}, toolutil.WrapErrWithHint(operation, err, hintResourceTokenRotateSelfWrongKind)
		}
		if toolutil.IsHTTPStatus(err, http.StatusUnauthorized) {
			return Output{}, toolutil.WrapErrWithCredentialHint(operation, err, unauthorizedHint)
		}
		return Output{}, toolutil.WrapErrWithMessage(operation, err)
	}
	return out, nil
}

// accessTokenDateFilters holds the raw date-filter strings supplied on a list
// input. Empty strings are ignored.
type accessTokenDateFilters struct {
	createdAfter   string
	createdBefore  string
	expiresAfter   string
	expiresBefore  string
	lastUsedAfter  string
	lastUsedBefore string
}

// accessTokenBounds holds the six filters read. GitLab declares the creation
// and last use ones DateTime and the expiry ones Date, on all three lists
// (access_token_params in lib/api/helpers/personal_access_tokens_helpers.rb).
// client-go carries every one as a date, which GitLab reads as midnight UTC,
// so a list sends the four instants beside its options and never through them.
type accessTokenBounds struct {
	createdAfter, createdBefore, lastUsedAfter, lastUsedBefore *time.Time
	expiresAfter, expiresBefore                                *gl.ISOTime
}

// parse reads the six filters the three token lists share, or refuses the
// first that does not parse under its own name.
func (filters accessTokenDateFilters) parse() (accessTokenBounds, error) {
	var bounds accessTokenBounds
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: filters.createdAfter, Dest: &bounds.createdAfter},
		toolutil.TimeInput{Field: "created_before", Value: filters.createdBefore, Dest: &bounds.createdBefore},
		toolutil.TimeInput{Field: "last_used_after", Value: filters.lastUsedAfter, Dest: &bounds.lastUsedAfter},
		toolutil.TimeInput{Field: "last_used_before", Value: filters.lastUsedBefore, Dest: &bounds.lastUsedBefore},
	); err != nil {
		return accessTokenBounds{}, err
	}
	if err := toolutil.ParseDateInputs(
		toolutil.DateInput{Field: "expires_after", Value: filters.expiresAfter, Dest: &bounds.expiresAfter},
		toolutil.DateInput{Field: "expires_before", Value: filters.expiresBefore, Dest: &bounds.expiresBefore},
	); err != nil {
		return accessTokenBounds{}, err
	}
	return bounds, nil
}

// scopesAnInstanceMayRefuse is what the refusal of a create asks the caller to
// look at in its scopes: a name outside the set never leaves this server
// ([validateAccessTokenScopes]), so what GitLab can still refuse is one its
// own configuration leaves out.
const scopesAnInstanceMayRefuse = "read_registry and write_registry need the instance's container registry, read_virtual_registry and write_virtual_registry its dependency proxy"

// validateAccessTokenScopes refuses, before anything is sent, a scope the
// project and group routes do not take, one that repeats and one with
// whitespace around it. The set is the one the schema publishes.
func validateAccessTokenScopes(scopes []string) error {
	valid := toolutil.ResourceAccessTokenScopes()
	seen := make(map[string]struct{}, len(scopes))
	for index, scope := range scopes {
		trimmed := strings.TrimSpace(scope)
		if trimmed == "" {
			return fmt.Errorf("scopes[%d] must not be empty", index)
		}
		if trimmed != scope {
			return fmt.Errorf("scopes[%d] %q must not contain surrounding whitespace", index, scope)
		}
		if !slices.Contains(valid, scope) {
			return fmt.Errorf("scopes[%d] %q is not supported; expected one of %s", index, scope, strings.Join(valid, ", "))
		}
		if _, duplicate := seen[scope]; duplicate {
			return fmt.Errorf("scopes[%d] %q is duplicated", index, scope)
		}
		seen[scope] = struct{}{}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Personal Access Tokens
// ---------------------------------------------------------------------------.

// PersonalListInput defines parameters for listing personal access tokens.
type PersonalListInput struct {
	State          string `json:"state,omitempty"  jsonschema:"Token state filter: all, active or inactive. Omitted, GitLab lists every state"`
	Search         string `json:"search,omitempty" jsonschema:"Search by token name"`
	UserID         int64  `json:"user_id,omitempty" jsonschema:"Filter by user ID (admin only)"`
	Revoked        *bool  `json:"revoked,omitempty" jsonschema:"Filter by revoked status: true to return only revoked tokens, false for non-revoked"`
	CreatedAfter   string `json:"created_after,omitempty" jsonschema:"Return tokens created at or after this ISO 8601 time, such as 2026-01-01T08:30:00Z. A plain date is read as midnight UTC"`
	CreatedBefore  string `json:"created_before,omitempty" jsonschema:"Return tokens created at or before this ISO 8601 time, such as 2026-02-01T18:00:00Z. A plain date is read as midnight UTC"`
	ExpiresAfter   string `json:"expires_after,omitempty" jsonschema:"Return tokens that expire on or after this date (YYYY-MM-DD)"`
	ExpiresBefore  string `json:"expires_before,omitempty" jsonschema:"Return tokens that expire before this date (YYYY-MM-DD)"`
	LastUsedAfter  string `json:"last_used_after,omitempty" jsonschema:"Return tokens last used at or after this ISO 8601 time, such as 2026-01-01T08:30:00Z. A plain date is read as midnight UTC"`
	LastUsedBefore string `json:"last_used_before,omitempty" jsonschema:"Return tokens last used at or before this ISO 8601 time, such as 2026-02-01T18:00:00Z. A plain date is read as midnight UTC"`
	Sort           string `json:"sort,omitempty" jsonschema:"Sort order: created_asc, created_desc, expires_asc, expires_desc, last_used_asc, last_used_desc, name_asc, name_desc"`
	toolutil.PaginationInput
}

// PersonalList returns personal access tokens.
func PersonalList(ctx context.Context, client *gitlabclient.Client, input PersonalListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	opts := &gl.ListPersonalAccessTokensOptions{}
	if input.State != "" {
		opts.State = new(input.State)
	}
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	if input.UserID > 0 {
		opts.UserID = new(input.UserID)
	}
	if input.Revoked != nil {
		opts.Revoked = input.Revoked
	}
	bounds, err := accessTokenDateFilters{
		createdAfter:   input.CreatedAfter,
		createdBefore:  input.CreatedBefore,
		expiresAfter:   input.ExpiresAfter,
		expiresBefore:  input.ExpiresBefore,
		lastUsedAfter:  input.LastUsedAfter,
		lastUsedBefore: input.LastUsedBefore,
	}.parse()
	if err != nil {
		return ListOutput{}, err
	}
	opts.ExpiresAfter, opts.ExpiresBefore = bounds.expiresAfter, bounds.expiresBefore
	if input.Sort != "" {
		opts.Sort = new(input.Sort)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	tokens, resp, err := client.GL().PersonalAccessTokens.ListPersonalAccessTokens(opts, gl.WithContext(ctx),
		toolutil.TimestampParam("created_after", bounds.createdAfter), toolutil.TimestampParam("created_before", bounds.createdBefore),
		toolutil.TimestampParam("last_used_after", bounds.lastUsedAfter), toolutil.TimestampParam("last_used_before", bounds.lastUsedBefore))
	if err != nil {
		// GitLab refuses a user_id naming someone else with 401, from a check
		// the personal access tokens API's before-block runs
		// (lib/api/personal_access_tokens.rb:11, which calls
		// lib/api/helpers/personal_access_tokens_helpers.rb:80). The routes
		// about the calling token are mounted apart and do not run it.
		if toolutil.IsPermissionRefusal(err) {
			return ListOutput{}, toolutil.WrapErrWithHint(opListPersonalTokens, err,
				"only an administrator may list another user's tokens, so user_id must be left out or name the caller; without it a non-administrator is answered their own tokens")
		}
		return ListOutput{}, toolutil.WrapErrWithMessage(opListPersonalTokens, err)
	}
	extras, err := toolutil.CapturedTokens(captured, len(tokens))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(opListPersonalTokens, err)
	}

	items := make([]Output, len(tokens))
	for i, t := range tokens {
		items[i] = fromPersonalToken(t, extras[i])
	}
	return ListOutput{Tokens: items, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// PersonalGetInput defines parameters for getting a personal access token.
type PersonalGetInput struct {
	TokenID int64 `json:"token_id" jsonschema:"Access token ID (required, use 0 for current token)"`
}

// PersonalGet returns a specific personal access token by ID, or the current token if ID is 0.
func PersonalGet(ctx context.Context, client *gitlabclient.Client, input PersonalGetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	if input.TokenID == 0 {
		t, _, err := client.GL().PersonalAccessTokens.GetSinglePersonalAccessToken(gl.WithContext(ctx))
		if err != nil {
			// GitLab answers a credential it authenticates here and that is
			// not a personal access token, an OAuth token, with 400
			// (lib/api/personal_access_tokens/self_information.rb:20-21). One
			// it cannot authenticate on this route, a CI job token included,
			// gets authenticate!'s plain 401 first, which carries no hint.
			return Output{}, toolutil.WrapErrWithStatusHint("get current personal access token", err, http.StatusBadRequest,
				hintNotAPersonalToken+"; supply token_id to read a specific personal access token instead")
		}
		out, capturedErr := capturedPersonalOutput(t, captured)
		if capturedErr != nil {
			return Output{}, toolutil.WrapErr("get current personal access token", capturedErr)
		}
		return out, nil
	}

	t, _, err := client.GL().PersonalAccessTokens.GetSinglePersonalAccessTokenByID(input.TokenID, gl.WithContext(ctx))
	if err != nil {
		if tokenNotFoundOrNotYours(err) {
			return Output{}, toolutil.WrapErrWithHint(opGetPersonalToken, err, hintPersonalTokenNotFoundOrNotYours)
		}
		return Output{}, toolutil.WrapErrWithMessage(opGetPersonalToken, err)
	}
	out, err := capturedPersonalOutput(t, captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(opGetPersonalToken, err)
	}
	return out, nil
}

// PersonalRotateInput defines parameters for rotating a personal access token.
type PersonalRotateInput struct {
	TokenID   int64  `json:"token_id"             jsonschema:"Access token ID,required"`
	ExpiresAt string `json:"expires_at,omitempty" jsonschema:"New expiry date in YYYY-MM-DD format"`
}

// PersonalRotate rotates a personal access token and returns the new token.
func PersonalRotate(ctx context.Context, client *gitlabclient.Client, input PersonalRotateInput) (Output, error) {
	if input.TokenID == 0 {
		return Output{}, errors.New(errTokenIDInvalid)
	}
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	expiresAt, err := toolutil.ParseDateField("expires_at", input.ExpiresAt)
	if err != nil {
		return Output{}, err
	}
	opts := &gl.RotatePersonalAccessTokenOptions{ExpiresAt: expiresAt}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	token, _, err := client.GL().PersonalAccessTokens.RotatePersonalAccessToken(input.TokenID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint(opRotatePersonalToken, err,
				"token may already be revoked/expired; expires_at must be YYYY-MM-DD")
		}
		if tokenNotFoundOrNotYours(err) {
			return Output{}, toolutil.WrapErrWithHint(opRotatePersonalToken, err, hintPersonalTokenRotateNotFoundOrNotYours)
		}
		return Output{}, toolutil.WrapErrWithMessage(opRotatePersonalToken, err)
	}
	out, err := capturedPersonalOutput(token, captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(opRotatePersonalToken, err)
	}
	return out, nil
}

// PersonalRevokeInput defines parameters for revoking a personal access token.
type PersonalRevokeInput struct {
	TokenID int64 `json:"token_id" jsonschema:"Access token ID to revoke,required"`
}

// PersonalRevoke revokes a personal access token by ID.
func PersonalRevoke(ctx context.Context, client *gitlabclient.Client, input PersonalRevokeInput) error {
	if input.TokenID == 0 {
		return errors.New(errTokenIDInvalid)
	}
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	_, err := client.GL().PersonalAccessTokens.RevokePersonalAccessTokenByID(input.TokenID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("revoke personal access token", err, http.StatusNotFound,
			hintTokenAlreadyRevoked)
	}
	return nil
}

// PersonalRotateSelfInput defines parameters for self-rotating the current personal access token.
type PersonalRotateSelfInput struct {
	ExpiresAt string `json:"expires_at,omitempty" jsonschema:"New expiry date in YYYY-MM-DD format"`
}

// PersonalRotateSelf rotates the personal access token used for the current request.
func PersonalRotateSelf(ctx context.Context, client *gitlabclient.Client, input PersonalRotateSelfInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	expiresAt, err := toolutil.ParseDateField("expires_at", input.ExpiresAt)
	if err != nil {
		return Output{}, err
	}
	opts := &gl.RotatePersonalAccessTokenOptions{ExpiresAt: expiresAt}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	token, _, err := client.GL().PersonalAccessTokens.RotatePersonalAccessTokenSelf(opts, gl.WithContext(ctx))
	if err != nil {
		// GitLab answers a credential it authenticates here and that is not a
		// personal access token, an OAuth token, with 405
		// (lib/api/personal_access_tokens/self_rotation.rb:37). Its only 401
		// is its API guard's, for a credential it did not authenticate on the
		// route: a token that no longer works, or one the route does not
		// accept, a CI job token included.
		if toolutil.IsHTTPStatus(err, http.StatusMethodNotAllowed) {
			return Output{}, toolutil.WrapErrWithHint(opSelfRotatePersonalToken, err, hintNotAPersonalToken)
		}
		if toolutil.IsHTTPStatus(err, http.StatusUnauthorized) {
			return Output{}, toolutil.WrapErrWithCredentialHint(opSelfRotatePersonalToken, err, hintPersonalTokenRotateSelfUnauthenticated)
		}
		return Output{}, toolutil.WrapErrWithMessage(opSelfRotatePersonalToken, err)
	}
	out, err := capturedPersonalOutput(token, captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(opSelfRotatePersonalToken, err)
	}
	return out, nil
}

// PersonalRevokeSelfInput is an empty struct for self-revoking the current PAT.
type PersonalRevokeSelfInput struct{}

// PersonalRevokeSelf revokes the personal access token used for the current request.
func PersonalRevokeSelf(ctx context.Context, client *gitlabclient.Client, _ PersonalRevokeSelfInput) error {
	if err := ctx.Err(); err != nil {
		return toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	_, err := client.GL().PersonalAccessTokens.RevokePersonalAccessTokenSelf(gl.WithContext(ctx))
	if err != nil {
		// The same 400 as reading the calling token, from the same check
		// (lib/api/personal_access_tokens/self_information.rb:20-21).
		return toolutil.WrapErrWithStatusHint("self-revoke personal access token", err, http.StatusBadRequest, hintNotAPersonalToken)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Markdown formatters
// ---------------------------------------------------------------------------.
