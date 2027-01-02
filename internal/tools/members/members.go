// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package members

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ListInput defines parameters for listing project members.
type ListInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Query        string               `json:"query,omitempty" jsonschema:"Filter members by name or username"`
	UserIDs      []int                `json:"user_ids,omitempty" jsonschema:"Filter the results to only the listed user IDs"`
	ShowSeatInfo bool                 `json:"show_seat_info,omitempty" build:"ee" jsonschema:"Include seat usage information (is_using_seat) for each member. Needs GitLab Enterprise Edition"`
	State        string               `json:"state,omitempty" tier:"premium" jsonschema:"Return only the members whose membership is active, or only those awaiting approval to take a seat (Premium). Omitted, GitLab lists both"`
	toolutil.PaginationInput
}

// Output represents a project member: what [gl.ProjectMember] decodes, plus
// what lib/api/entities/member.rb sends that the SDK does not carry, read
// from the captured response (ADR-0021). locked and public_email are on
// every member, membership_state on every member of an Enterprise instance,
// and group_saml_identity, group_scim_identity and override when the caller
// may see them. two_factor_enabled is named by neither this type nor the
// member entity: [toolutil.MemberExtra] carries it for the group member
// surface, and the member entity does not send it.
type Output struct {
	toolutil.HintableOutput
	ID                int64               `json:"id"`
	Username          string              `json:"username"`
	Name              string              `json:"name"`
	State             string              `json:"state"`
	Locked            bool                `json:"locked"`
	AvatarURL         string              `json:"avatar_url,omitempty"`
	AccessLevel       int                 `json:"access_level"`
	WebURL            string              `json:"web_url"`
	CreatedAt         string              `json:"created_at,omitempty"`
	CreatedBy         *CreatedByOutput    `json:"created_by,omitempty"`
	ExpiresAt         string              `json:"expires_at,omitempty"`
	Email             string              `json:"email,omitempty" build:"ee"`
	PublicEmail       string              `json:"public_email,omitempty"`
	GroupSAMLIdentity *SAMLIdentityOutput `json:"group_saml_identity,omitempty" tier:"premium"`
	GroupSCIMIdentity *SCIMIdentityOutput `json:"group_scim_identity,omitempty" tier:"premium"`
	Override          *bool               `json:"override,omitempty" tier:"premium"`
	MembershipState   string              `json:"membership_state,omitempty" build:"ee"`
	MemberRole        *MemberRoleOutput   `json:"member_role,omitempty" tier:"ultimate"`
	IsUsingSeat       bool                `json:"is_using_seat,omitempty" build:"ee"`
	// AvatarPath is the avatar as a path on the instance rather than a full
	// URL, and CustomAttributes what an administrator who asked for them
	// receives.
	AvatarPath       string                           `json:"avatar_path,omitempty"`
	CustomAttributes []toolutil.CustomAttributeOutput `json:"custom_attributes,omitempty"`
}

// CreatedByOutput mirrors [gl.MemberCreatedBy], the user who created the
// membership record (1:1 SDK fidelity); canonical shape shared via toolutil.
type CreatedByOutput = toolutil.MemberUserOutput

// SAMLIdentityOutput mirrors the group_saml_identity object, which
// [gl.ProjectMember] does not carry; canonical shape shared via toolutil.
type SAMLIdentityOutput = toolutil.SAMLIdentityOutput

// SCIMIdentityOutput mirrors the group_scim_identity object, which client-go
// does not model; canonical shape shared via toolutil.
type SCIMIdentityOutput = toolutil.SCIMIdentityOutput

// MemberRoleOutput is the custom member role attached to a membership
// (Ultimate), published whole: the permissions [gl.MemberRole] models and the
// ones the capture reads beside it. Canonical shape shared via toolutil.
type MemberRoleOutput = toolutil.MemberRoleOutput

// createdByOutput converts [gl.MemberCreatedBy] into the shared mirror, or nil.
func createdByOutput(c *gl.MemberCreatedBy) *CreatedByOutput {
	return toolutil.NewMemberUserOutput(c)
}

// memberRoleOutput converts [gl.MemberRole] and the permissions the capture
// read beside it into the shared mirror, or nil.
func memberRoleOutput(r *gl.MemberRole, extra *toolutil.MemberRoleExtra) *MemberRoleOutput {
	return toolutil.NewMemberRoleOutput(r, extra)
}

// ListOutput holds a paginated list of members.
type ListOutput struct {
	toolutil.HintableOutput
	Members    []Output                  `json:"members"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// AccessLevelDescription delegates to [toolutil.AccessLevelDescription].
//
// Deprecated: Import toolutil.AccessLevelDescription directly instead.
func AccessLevelDescription(level gl.AccessLevelValue) string {
	return toolutil.AccessLevelDescription(level)
}

// ToOutput converts a GitLab API [gl.ProjectMember] to the MCP tool output
// format, mirroring the SDK fields 1:1 including the full created_by and
// member_role sub-objects, and takes the fields the capture read beside the
// SDK. The numeric access level is surfaced directly; callers can map it via
// [toolutil.AccessLevelDescription] when a label is needed.
func ToOutput(m *gl.ProjectMember, extra toolutil.MemberExtra) Output {
	out := Output{
		ID:                m.ID,
		Username:          m.Username,
		Name:              m.Name,
		State:             m.State,
		Locked:            extra.Locked,
		AvatarURL:         m.AvatarURL,
		AccessLevel:       int(m.AccessLevel),
		WebURL:            m.WebURL,
		Email:             m.Email,
		PublicEmail:       extra.PublicEmail,
		CreatedBy:         createdByOutput(m.CreatedBy),
		GroupSAMLIdentity: extra.GroupSAMLIdentity,
		GroupSCIMIdentity: extra.GroupSCIMIdentity,
		Override:          extra.Override,
		MembershipState:   extra.MembershipState,
		MemberRole:        memberRoleOutput(m.MemberRole, extra.MemberRole),
		AvatarPath:        extra.AvatarPath,
		CustomAttributes:  extra.CustomAttributes,
	}
	if m.CreatedAt != nil {
		out.CreatedAt = m.CreatedAt.Format(time.RFC3339)
	}
	if m.ExpiresAt != nil {
		out.ExpiresAt = m.ExpiresAt.String()
	}
	out.IsUsingSeat = m.IsUsingSeat
	return out
}

// List retrieves all project members (including inherited members
// from parent groups) via the GitLab Project members API
// (GET /projects/:id/members/all). Supports filtering by name or
// username via the Query field and pagination.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, errors.New("projectMembersList: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}

	opts := &gl.ListProjectMembersOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Query != "" {
		opts.Query = new(input.Query)
	}
	if input.ShowSeatInfo {
		opts.ShowSeatInfo = new(true)
	}
	// Converted whatever its length: the query encoder leaves an empty list
	// out, so no IDs reaches GitLab as no filter, the same request a guard on
	// the length would send.
	ids := make([]int64, len(input.UserIDs))
	for i, id := range input.UserIDs {
		ids[i] = int64(id)
	}
	opts.UserIDs = &ids

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	members, resp, err := client.GL().ProjectMembers.ListAllProjectMembers(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"state": input.State}))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("projectMembersList", err, http.StatusNotFound,
			"verify project_id with project.get; lists direct + inherited members from parent groups")
	}
	extras, err := toolutil.CapturedMembers(captured, len(members))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("projectMembersList", err)
	}

	out := ListOutput{
		Members:    make([]Output, len(members)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, m := range members {
		out.Members[i] = ToOutput(m, extras[i])
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ---------------------------------------------------------------------------
// Input types for member CRUD
// ---------------------------------------------------------------------------.

// GetInput defines parameters for retrieving a single project member.
type GetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	UserID    int64                `json:"user_id"    jsonschema:"User ID of the member,required"`
}

// AddInput defines parameters for adding a project member.
type AddInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	UserID       int64                `json:"user_id,omitempty"       jsonschema:"User ID to add (provide user_id or username)"`
	Username     string               `json:"username,omitempty"      jsonschema:"Username to add (provide user_id or username). Several, separated by commas, are added in one call, which answers without the members, skips an unknown username and overwrites the access level, expiry and custom role of any who already belong"`
	AccessLevel  int                  `json:"access_level"            jsonschema:"Access level (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner). A project grants no other level,required"`
	ExpiresAt    string               `json:"expires_at,omitempty"    jsonschema:"Membership expiration date (YYYY-MM-DD)"`
	MemberRoleID int64                `json:"member_role_id,omitempty" tier:"ultimate" jsonschema:"Custom member role ID (Ultimate)"`
	InviteSource string               `json:"invite_source,omitempty" jsonschema:"Label GitLab records in its own usage tracking as where the member was added from (members-api when omitted). It changes nothing about the membership"`
}

// EditInput defines parameters for editing a project member.
type EditInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	UserID       int64                `json:"user_id"                 jsonschema:"User ID of the member to edit,required"`
	AccessLevel  int                  `json:"access_level"            jsonschema:"New access level (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner). A project grants no other level,required"`
	ExpiresAt    *string              `json:"expires_at,omitempty"    jsonschema:"Membership expiration date (YYYY-MM-DD). Pass an empty string to remove the expiration, so the membership never expires. Omit the field to leave it untouched"`
	MemberRoleID *int64               `json:"member_role_id,omitempty" build:"ee" jsonschema:"Custom member role ID to assign, which needs Ultimate: a lower tier ignores it. Pass 0 to remove the custom role, which every tier does and Ultimate requires before it changes the access level of a member that holds one. Omit the field to leave it untouched"`
}

// DeleteInput defines parameters for removing a project member.
type DeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	UserID    int64                `json:"user_id"    jsonschema:"User ID of the member to remove,required"`
	// SkipSubresources is named for what it does on a group. Of the member of
	// a project it keeps the invitations alone
	// (app/services/members/destroy_service.rb,
	// delete_project_invitations_by).
	SkipSubresources  bool `json:"skip_subresources,omitempty"  jsonschema:"Set true to keep the invitations to this project the member sent and nobody accepted yet, which GitLab deletes with the membership otherwise. A project has no subgroups for it to skip"`
	UnassignIssuables bool `json:"unassign_issuables,omitempty" jsonschema:"Set true to also unassign the member from every issue and merge request of the project, which GitLab does in the background"`
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------.

// Get retrieves a direct project member by user ID via the GitLab
// Project members API (GET /projects/:id/members/:user_id). Does not
// include members inherited from parent groups; use [GetInherited] for
// that.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, errors.New("memberGet: project_id is required")
	}
	if input.UserID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("memberGet", "user_id")
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	m, _, err := client.GL().ProjectMembers.GetProjectMember(string(input.ProjectID), input.UserID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("memberGet", err, http.StatusNotFound,
			"user is not a direct member of this project; use project.member_inherited to include parent-group inheritance, or project.members to enumerate members")
	}
	extra, err := toolutil.CapturedMember(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("memberGet", err)
	}
	out := ToOutput(m, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// GetInherited retrieves a project member including membership
// inherited from any parent group via the GitLab Project members API
// (GET /projects/:id/members/all/:user_id).
func GetInherited(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, errors.New("memberGetInherited: project_id is required")
	}
	if input.UserID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("memberGetInherited", "user_id")
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	m, _, err := client.GL().ProjectMembers.GetInheritedProjectMember(string(input.ProjectID), input.UserID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("memberGetInherited", err, http.StatusNotFound,
			"user is not a member of this project nor any parent group; verify user_id with user.list")
	}
	extra, err := toolutil.CapturedMember(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("memberGetInherited", err)
	}
	out := ToOutput(m, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// Add adds a user as a member of a project via the GitLab Project
// members API (POST /projects/:id/members). The user may be identified
// by either user_id or username. The AccessLevel must be one of
// [toolutil.ProjectAccessLevels]; a MemberRoleID (Ultimate) may be
// provided instead to attach a custom role. GitLab may answer without the
// member it was asked to add, which [ReadWriteAnswer] reads.
func Add(ctx context.Context, client *gitlabclient.Client, input AddInput) (WriteOutput, error) {
	if input.ProjectID == "" {
		return WriteOutput{}, errors.New("memberAdd: project_id is required")
	}
	if input.UserID <= 0 && input.Username == "" {
		return WriteOutput{}, errors.New("memberAdd: user_id or username is required. Name the user to add by one of them")
	}
	if input.AccessLevel == 0 {
		return WriteOutput{}, errors.New("memberAdd: access_level is required")
	}

	opts := &gl.AddProjectMemberOptions{
		AccessLevel: new(gl.AccessLevelValue(input.AccessLevel)),
	}
	if input.UserID != 0 {
		opts.UserID = input.UserID
	}
	if input.Username != "" {
		opts.Username = new(input.Username)
	}
	expiresAt, err := toolutil.ParseDateFieldString("expires_at", input.ExpiresAt)
	if err != nil {
		return WriteOutput{}, fmt.Errorf("memberAdd: %w", err)
	}
	opts.ExpiresAt = expiresAt
	if input.MemberRoleID != 0 {
		opts.MemberRoleID = new(input.MemberRoleID)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	m, resp, err := client.GL().ProjectMembers.AddProjectMember(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"invite_source": input.InviteSource}))
	if err != nil {
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusConflict):
			return WriteOutput{}, toolutil.WrapErrWithHint("memberAdd", err, "user is already a member of this project. Use project.member_edit to change their access level")
		case toolutil.IsHTTPStatus(err, http.StatusNotFound):
			return WriteOutput{}, toolutil.WrapErrWithHint("memberAdd", err, "user not found. Use user.list to search for the user")
		default:
			return WriteOutput{}, toolutil.WrapErrWithMessage("memberAdd", err)
		}
	}
	return writeOutput("memberAdd", m, resp, captured)
}

// memberExpiry parses the expiry an edit sets, or returns nil when it sets
// none: an expiry left out, or one being removed, which the caller has
// already written into the body as null.
func memberExpiry(value *string) (*string, error) {
	if value == nil {
		return nil, nil //nolint:nilnil // no expiry to set: the option stays unset
	}
	return toolutil.ParseDateFieldString("expires_at", *value)
}

// Edit modifies an existing project member's access level, expiration
// date, or custom member role via the GitLab Project members API
// (PUT /projects/:id/members/:user_id). Requires at least the same
// access level as the target member. GitLab answers without the member when
// an administrator has to approve the change, which [ReadWriteAnswer] reads.
func Edit(ctx context.Context, client *gitlabclient.Client, input EditInput) (WriteOutput, error) {
	if input.ProjectID == "" {
		return WriteOutput{}, errors.New("memberEdit: project_id is required")
	}
	if input.UserID <= 0 {
		return WriteOutput{}, toolutil.ErrRequiredInt64("memberEdit", "user_id")
	}
	if input.AccessLevel == 0 {
		return WriteOutput{}, errors.New("memberEdit: access_level is required")
	}

	// GitLab takes a custom role off a member only on null, and an expiry is
	// removed by null too (Member validates expires_at allow_blank), neither
	// of which the option's omitempty pointers can carry, so 0 and "" are
	// written into the body as null through a request option (issue 1306).
	var nulls toolutil.BodyEdit
	expiresAt, err := memberExpiry(toolutil.NullWhenZero(input.ExpiresAt, "expires_at", &nulls))
	if err != nil {
		return WriteOutput{}, fmt.Errorf("memberEdit: %w", err)
	}
	opts := &gl.EditProjectMemberOptions{
		AccessLevel: new(gl.AccessLevelValue(input.AccessLevel)),
		ExpiresAt:   expiresAt,
	}
	opts.MemberRoleID = toolutil.NullWhenZero(input.MemberRoleID, "member_role_id", &nulls)

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	m, resp, err := client.GL().ProjectMembers.EditProjectMember(string(input.ProjectID), input.UserID, opts, gl.WithContext(ctx),
		toolutil.EditJSONBody(nulls))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return WriteOutput{}, toolutil.WrapErrWithHint("memberEdit", err, "you need at least the same or higher access level as the target member")
		}
		return WriteOutput{}, toolutil.WrapErrWithStatusHint("memberEdit", err, http.StatusBadRequest,
			"access_level must be one of "+toolutil.ProjectAccessLevels.Choices()+"; expires_at must be YYYY-MM-DD format; member_role_id (if provided) must exist for the namespace (Ultimate)")
	}
	return writeOutput("memberEdit", m, resp, captured)
}

// Delete removes a member from a project via the GitLab Project
// members API (DELETE /projects/:id/members/:user_id). Requires
// Maintainer role; the last Owner of a project cannot be removed.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.ProjectID == "" {
		return errors.New("memberDelete: project_id is required")
	}
	if input.UserID <= 0 {
		return toolutil.ErrRequiredInt64("memberDelete", "user_id")
	}

	_, err := client.GL().ProjectMembers.DeleteProjectMember(string(input.ProjectID), input.UserID, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
			"skip_subresources":  input.SkipSubresources,
			"unassign_issuables": input.UnassignIssuables,
		}))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return toolutil.WrapErrWithHint("memberDelete", err,
				"requires Maintainer role; you cannot remove members whose access level equals or exceeds yours; the last Owner of a project cannot be removed")
		}
		return toolutil.WrapErrWithMessage("memberDelete", err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Markdown (single member)
// ---------------------------------------------------------------------------.
