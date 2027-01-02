// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupsaml

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of a group's SAML identities (ee/lib/api/provider_identity.rb,
// which mounts them beside the SCIM ones), with the group's escaped ID or
// path, and the identity's external UID where one is named. client-go models
// none of them, so each request is built here.
const (
	samlIdentitiesPath = "groups/%s/saml/identities"
	samlIdentityPath   = "groups/%s/saml/%s"
)

// The operations each error is wrapped with, and the params they name.
const (
	opIdentityList   = "list group SAML identities"
	opIdentityGet    = "get group SAML identity"
	opIdentityUpdate = "update group SAML identity"
	opIdentityDelete = "delete group SAML identity"
	paramGroupID     = "group_id"
	paramUID         = "uid"
	paramExternUID   = "extern_uid"
)

// samlIdentityHint is what a refusal of an identity route names: the
// identities exist only on a top-level group whose SAML SSO is configured,
// and only its owner reads or changes them.
const samlIdentityHint = "SAML identities exist only on a top-level group with SAML SSO configured (GitLab.com, or a self-managed instance with group SAML enabled); verify group_id with group.get and the uid with group.saml_identity_list; requires Premium/Ultimate and the Owner role"

// IdentityOutput is one SAML identity of a group, as
// API::Entities::IdentityDetail renders it: the user's ID, the identifier
// the identity provider knows the user by, and whether the identity is
// active, which GitLab sends only where the record carries it.
type IdentityOutput struct {
	toolutil.HintableOutput
	ExternUID string `json:"extern_uid"`
	UserID    int64  `json:"user_id"`
	Active    *bool  `json:"active,omitempty"`
}

// identityResponse decodes the entity.
type identityResponse struct {
	ExternUID string `json:"extern_uid"`
	UserID    int64  `json:"user_id"`
	Active    *bool  `json:"active"`
}

// IdentityListOutput holds a group's SAML identities.
type IdentityListOutput struct {
	toolutil.HintableOutput
	Identities []IdentityOutput `json:"identities"`
}

// IdentityListInput names the group whose SAML identities are listed.
type IdentityListInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Top-level group ID or URL-encoded path,required"`
}

// IdentityInput names one SAML identity of a group by its external UID.
type IdentityInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Top-level group ID or URL-encoded path,required"`
	UID     string               `json:"uid"      jsonschema:"External UID of the identity, the extern_uid group.saml_identity_list answers,required"`
}

// IdentityUpdateInput changes the external UID of a SAML identity.
type IdentityUpdateInput struct {
	GroupID   toolutil.StringOrInt `json:"group_id"   jsonschema:"Top-level group ID or URL-encoded path,required"`
	UID       string               `json:"uid"        jsonschema:"Current external UID of the identity, as group.saml_identity_list answers it,required"`
	ExternUID string               `json:"extern_uid" jsonschema:"New external UID the identity provider knows the user by,required"`
}

// identityUpdateBody is the body of an update.
type identityUpdateBody struct {
	ExternUID string `json:"extern_uid"`
}

// ListIdentities lists a group's SAML identities, through GET
// /groups/:id/saml/identities.
func ListIdentities(ctx context.Context, client *gitlabclient.Client, input IdentityListInput) (IdentityListOutput, error) {
	if err := requireGroup(ctx, opIdentityList, input.GroupID); err != nil {
		return IdentityListOutput{}, err
	}
	path := fmt.Sprintf(samlIdentitiesPath, gl.PathEscape(input.GroupID.String()))
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return IdentityListOutput{}, toolutil.WrapErr(opIdentityList, err)
	}
	var found []identityResponse
	if _, err = client.GL().Do(req, &found); err != nil {
		// GitLab answers the listing of a group with no SAML provider with a
		// 400 that says no more.
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return IdentityListOutput{}, toolutil.WrapErrWithHint(opIdentityList, err, samlIdentityHint)
		}
		return IdentityListOutput{}, identityRefusedErr(opIdentityList, err)
	}
	out := IdentityListOutput{Identities: make([]IdentityOutput, len(found))}
	for i, identity := range found {
		out.Identities[i] = toIdentityOutput(identity)
	}
	return out, nil
}

// GetIdentity reads one SAML identity of a group, through GET
// /groups/:id/saml/:uid.
func GetIdentity(ctx context.Context, client *gitlabclient.Client, input IdentityInput) (IdentityOutput, error) {
	if err := requireIdentity(ctx, opIdentityGet, input.GroupID, input.UID); err != nil {
		return IdentityOutput{}, err
	}
	path := fmt.Sprintf(samlIdentityPath, gl.PathEscape(input.GroupID.String()), url.PathEscape(input.UID))
	return sendIdentity(ctx, client, opIdentityGet, http.MethodGet, path, nil)
}

// UpdateIdentity changes the external UID of a group's SAML identity,
// through PATCH /groups/:id/saml/:uid. The new UID is held to the rule the
// uid of every identity action is, so an update never stores one that the
// get, the update and the delete would refuse to name afterwards.
func UpdateIdentity(ctx context.Context, client *gitlabclient.Client, input IdentityUpdateInput) (IdentityOutput, error) {
	if err := requireIdentity(ctx, opIdentityUpdate, input.GroupID, input.UID); err != nil {
		return IdentityOutput{}, err
	}
	if strings.TrimSpace(input.ExternUID) == "" {
		return IdentityOutput{}, toolutil.ErrRequiredString(opIdentityUpdate, paramExternUID)
	}
	if err := toolutil.RejectTraversalArg(opIdentityUpdate, paramExternUID, input.ExternUID); err != nil {
		return IdentityOutput{}, err
	}
	path := fmt.Sprintf(samlIdentityPath, gl.PathEscape(input.GroupID.String()), url.PathEscape(input.UID))
	return sendIdentity(ctx, client, opIdentityUpdate, http.MethodPatch, path, &identityUpdateBody{ExternUID: input.ExternUID})
}

// DeleteIdentity deletes a group's SAML identity, through DELETE
// /groups/:id/saml/:uid, which unlinks the user from the identity provider.
func DeleteIdentity(ctx context.Context, client *gitlabclient.Client, input IdentityInput) error {
	if err := requireIdentity(ctx, opIdentityDelete, input.GroupID, input.UID); err != nil {
		return err
	}
	path := fmt.Sprintf(samlIdentityPath, gl.PathEscape(input.GroupID.String()), url.PathEscape(input.UID))
	req, err := client.GL().NewRequest(http.MethodDelete, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErrWithMessage(opIdentityDelete, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return identityRefusedErr(opIdentityDelete, err)
	}
	return nil
}

// identityRefusedErr wraps what GitLab refused an identity request with:
// samlIdentityHint for a missing permission and for a group or an identity it
// does not find, and GitLab's own message alone for any other answer.
func identityRefusedErr(operation string, err error) error {
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(operation, err, samlIdentityHint)
	}
	return toolutil.WrapErrWithStatusHint(operation, err, http.StatusNotFound, samlIdentityHint)
}

// sendIdentity sends one request that answers an identity: the read and
// the update, the last with the body given.
func sendIdentity(ctx context.Context, client *gitlabclient.Client, op, method, path string, body any) (IdentityOutput, error) {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return IdentityOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	var found identityResponse
	if _, err = client.GL().Do(req, &found); err != nil {
		return IdentityOutput{}, identityRefusedErr(op, err)
	}
	return toIdentityOutput(found), nil
}

// requireGroup refuses, before any request, a call that has ended or names
// no group.
func requireGroup(ctx context.Context, op string, groupID toolutil.StringOrInt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if groupID.String() == "" {
		return toolutil.ErrRequiredString(op, paramGroupID)
	}
	return nil
}

// requireIdentity is requireGroup for an action that names an identity by
// its external UID as well, and refuses a UID that is a dot segment, which
// would name another route once the path is resolved.
func requireIdentity(ctx context.Context, op string, groupID toolutil.StringOrInt, uid string) error {
	if err := requireGroup(ctx, op, groupID); err != nil {
		return err
	}
	if strings.TrimSpace(uid) == "" {
		return toolutil.ErrRequiredString(op, paramUID)
	}
	return toolutil.RejectTraversalArg(op, paramUID, uid)
}

// toIdentityOutput converts a decoded identity.
func toIdentityOutput(identity identityResponse) IdentityOutput {
	return IdentityOutput{ExternUID: identity.ExternUID, UserID: identity.UserID, Active: identity.Active}
}
