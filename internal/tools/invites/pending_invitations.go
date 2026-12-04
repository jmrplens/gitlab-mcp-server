// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package invites

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes that update and delete one pending invitation, the project's and
// the group's. lib/api/invitations.rb mounts both as :id/invitations/:email
// with the address as the last segment, and client-go models neither, so both
// are built here.
const (
	projectInvitationPathFormat = "projects/%s/invitations/%s"
	groupInvitationPathFormat   = "groups/%s/invitations/%s"
)

// The hints a refusal of either write carries.
const (
	invitationNotFoundHint = "verify the email: GitLab finds a pending invitation by the exact address it was sent to " +
		"and answers 404 for one that was accepted, deleted or never sent, so list the scope's pending invitations first"
	invitationProjectPermissionHint = "managing a project's invitations requires the Maintainer or Owner role on the project"
	invitationGroupPermissionHint   = "managing a group's invitations requires the Owner role on the group"
	invitationDeleteConflictHint    = "GitLab could not delete the invitation: read the pending invitations again, it may have been accepted meanwhile"
)

// UpdateProjectInvitationInput names a pending invitation to a project and
// what to change on it.
type UpdateProjectInvitationInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Email        string               `json:"email" jsonschema:"Email address the pending invitation was sent to,required"`
	AccessLevel  *int                 `json:"access_level,omitempty" jsonschema:"Access level to grant once the invitation is accepted (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner). Left out, the invitation keeps its current level"`
	ExpiresAt    *string              `json:"expires_at,omitempty" jsonschema:"Date the membership the invitation grants expires (YYYY-MM-DD). An empty string removes the expiry"`
	MemberRoleID *int64               `json:"member_role_id,omitempty" jsonschema:"Custom role to assign the invited user (Ultimate only)" tier:"ultimate"`
}

// UpdateGroupInvitationInput names a pending invitation to a group and what
// to change on it.
type UpdateGroupInvitationInput struct {
	GroupID      toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Email        string               `json:"email" jsonschema:"Email address the pending invitation was sent to,required"`
	AccessLevel  *int                 `json:"access_level,omitempty" jsonschema:"Access level to grant once the invitation is accepted (5=Minimal access (only on a top-level group with a Premium or Ultimate license), 10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner). Left out, the invitation keeps its current level"`
	ExpiresAt    *string              `json:"expires_at,omitempty" jsonschema:"Date the membership the invitation grants expires (YYYY-MM-DD). An empty string removes the expiry"`
	MemberRoleID *int64               `json:"member_role_id,omitempty" jsonschema:"Custom role to assign the invited user (Ultimate only)" tier:"ultimate"`
}

// DeleteProjectInvitationInput names a pending invitation to a project.
type DeleteProjectInvitationInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Email     string               `json:"email" jsonschema:"Email address the pending invitation was sent to,required"`
}

// DeleteGroupInvitationInput names a pending invitation to a group.
type DeleteGroupInvitationInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Email   string               `json:"email" jsonschema:"Email address the pending invitation was sent to,required"`
}

// InvitationOutput is one invitation as GitLab's API::Entities::Invitation
// answers an update with: the fields a pending listing carries, under the same
// names.
type InvitationOutput struct {
	toolutil.HintableOutput
	PendingInviteOutput
}

// invitationUpdateBody is the documented PUT body. Each field is a pointer so
// a field the caller left out is left out of the request, since GitLab updates
// what the body names and answers 400 to a body naming nothing, and an expiry
// the caller cleared is sent as JSON null, which a zero gl.ISOTime encodes to.
type invitationUpdateBody struct {
	AccessLevel  *int        `json:"access_level,omitempty"`
	ExpiresAt    *gl.ISOTime `json:"expires_at,omitempty"`
	MemberRoleID *int64      `json:"member_role_id,omitempty"`
}

// invitationResponse decodes API::Entities::Invitation, which an update and
// a pending listing both answer with: client-go's own PendingInvite for every
// field it decodes, the invite_token it does not model, and expires_at, which
// it decodes into a time.Time although GitLab sends the member's expiry as
// the date it is (2099-12-31), which a time.Time refuses, failing the whole
// answer. The field here is at a shallower depth than the embedded one, so
// encoding/json fills it and leaves PendingInvite's alone.
type invitationResponse struct {
	gl.PendingInvite
	ExpiresAt   *gl.ISOTime `json:"expires_at"`
	InviteToken string      `json:"invite_token"`
}

// invitationScope carries what differs between the project and the group
// variant of a write: the operation it is reported under, the field naming the
// scope and the hint for a permission refusal. The route is passed beside it
// as a constant, so the request derivation of cmd/gen_action_grants reads
// which one each action sends.
type invitationScope struct {
	operation      string
	scopeField     string
	permissionHint string
}

var (
	projectInvitationUpdate = invitationScope{"project_invite_update", "project_id", invitationProjectPermissionHint}
	groupInvitationUpdate   = invitationScope{"group_invite_update", "group_id", invitationGroupPermissionHint}
	projectInvitationDelete = invitationScope{"project_invite_delete", "project_id", invitationProjectPermissionHint}
	groupInvitationDelete   = invitationScope{"group_invite_delete", "group_id", invitationGroupPermissionHint}
)

// invitationChange is what an update asks for, shared by the project and the
// group input.
type invitationChange struct {
	accessLevel  *int
	expiresAt    *string
	memberRoleID *int64
}

// UpdateProjectInvitation changes the access level, the expiry or the custom
// role of a pending invitation to a project, through
// PUT /projects/:id/invitations/:email.
func UpdateProjectInvitation(ctx context.Context, client *gitlabclient.Client, input UpdateProjectInvitationInput) (InvitationOutput, error) {
	return updateInvitation(ctx, client, projectInvitationUpdate, projectInvitationPathFormat, input.ProjectID, input.Email,
		invitationChange{accessLevel: input.AccessLevel, expiresAt: input.ExpiresAt, memberRoleID: input.MemberRoleID})
}

// UpdateGroupInvitation changes the access level, the expiry or the custom
// role of a pending invitation to a group, through
// PUT /groups/:id/invitations/:email.
func UpdateGroupInvitation(ctx context.Context, client *gitlabclient.Client, input UpdateGroupInvitationInput) (InvitationOutput, error) {
	return updateInvitation(ctx, client, groupInvitationUpdate, groupInvitationPathFormat, input.GroupID, input.Email,
		invitationChange{accessLevel: input.AccessLevel, expiresAt: input.ExpiresAt, memberRoleID: input.MemberRoleID})
}

// DeleteProjectInvitation deletes a pending invitation to a project, through
// DELETE /projects/:id/invitations/:email.
func DeleteProjectInvitation(ctx context.Context, client *gitlabclient.Client, input DeleteProjectInvitationInput) error {
	return deleteInvitation(ctx, client, projectInvitationDelete, projectInvitationPathFormat, input.ProjectID, input.Email)
}

// DeleteGroupInvitation deletes a pending invitation to a group, through
// DELETE /groups/:id/invitations/:email.
func DeleteGroupInvitation(ctx context.Context, client *gitlabclient.Client, input DeleteGroupInvitationInput) error {
	return deleteInvitation(ctx, client, groupInvitationDelete, groupInvitationPathFormat, input.GroupID, input.Email)
}

// updateInvitation checks the call, refusing one that names nothing to change
// before anything is sent, since GitLab answers such a body 400, and sends the
// update.
func updateInvitation(ctx context.Context, client *gitlabclient.Client, scope invitationScope, pathFormat string, scopeID toolutil.StringOrInt, email string, change invitationChange) (InvitationOutput, error) {
	if err := ctx.Err(); err != nil {
		return InvitationOutput{}, err
	}
	expiresAt, err := toolutil.ClearableDate("expires_at", change.expiresAt)
	if err != nil {
		return InvitationOutput{}, fmt.Errorf("%s: %w", scope.operation, err)
	}
	if targetErr := checkInvitationTarget(scope, scopeID, email); targetErr != nil {
		return InvitationOutput{}, targetErr
	}
	if change.accessLevel == nil && change.expiresAt == nil && change.memberRoleID == nil {
		return InvitationOutput{}, errors.New(scope.operation + ": provide at least one of access_level, expires_at or member_role_id")
	}
	body := invitationUpdateBody{AccessLevel: change.accessLevel, ExpiresAt: expiresAt, MemberRoleID: change.memberRoleID}
	req, err := client.GL().NewRequest(http.MethodPut, invitationPath(pathFormat, scopeID, email), body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return InvitationOutput{}, toolutil.WrapErrWithMessage(scope.operation, err)
	}
	var invitation invitationResponse
	if _, err = client.GL().Do(req, &invitation); err != nil {
		return InvitationOutput{}, invitationWriteError(scope, err, http.StatusBadRequest,
			"access_level must be a level the "+scopeNoun(scope)+" grants ("+inviteLevels(scope.scopeField).Choices()+"), expires_at a date in YYYY-MM-DD form, and member_role_id a custom role whose base level matches")
	}
	return InvitationOutput{PendingInviteOutput: toPendingInviteOutput(&invitation.PendingInvite, invitation.ExpiresAt, invitation.InviteToken)}, nil
}

// deleteInvitation checks the call and sends the delete, which GitLab answers
// with 204.
func deleteInvitation(ctx context.Context, client *gitlabclient.Client, scope invitationScope, pathFormat string, scopeID toolutil.StringOrInt, email string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkInvitationTarget(scope, scopeID, email); err != nil {
		return err
	}
	req, err := client.GL().NewRequest(http.MethodDelete, invitationPath(pathFormat, scopeID, email), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErrWithMessage(scope.operation, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return invitationWriteError(scope, err, http.StatusConflict, invitationDeleteConflictHint)
	}
	return nil
}

// checkInvitationTarget refuses a call that does not name the scope and the
// address of the invitation.
func checkInvitationTarget(scope invitationScope, scopeID toolutil.StringOrInt, email string) error {
	if scopeID == "" {
		return toolutil.WrapErrWithMessage(scope.operation, toolutil.ErrFieldRequired(scope.scopeField))
	}
	if email == "" {
		return toolutil.WrapErrWithMessage(scope.operation, toolutil.ErrFieldRequired("email"))
	}
	return nil
}

// invitationPath spells the route of one invitation from its format, the
// scope's identifier and the address each escaped as one path segment.
func invitationPath(pathFormat string, scopeID toolutil.StringOrInt, email string) string {
	return fmt.Sprintf(pathFormat, gl.PathEscape(string(scopeID)), gl.PathEscape(email))
}

// invitationWriteError names a refusal of either write: a permission refusal
// with the role it needs, a 404 with what GitLab finds an invitation by, and
// the status the write documents with the hint for it.
func invitationWriteError(scope invitationScope, err error, status int, statusHint string) error {
	switch {
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(scope.operation, err, scope.permissionHint)
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(scope.operation, err, invitationNotFoundHint)
	}
	return toolutil.WrapErrWithStatusHint(scope.operation, err, status, statusHint)
}

// scopeNoun names the scope a write acts in, for a hint.
func scopeNoun(scope invitationScope) string {
	if scope.scopeField == "project_id" {
		return "project"
	}
	return "group"
}
