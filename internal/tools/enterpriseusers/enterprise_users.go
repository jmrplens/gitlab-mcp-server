// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package enterpriseusers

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

const (
	hintVerifyEnterpriseUser = "verify user_id with enterprise_user.list; enterprise user actions only apply to users managed by the group's enterprise namespace"
	hintOwnerRole            = "an action on an enterprise user requires the Owner role in the top-level group that manages the user"
)

// refusedErr wraps what GitLab refused a request about one enterprise user
// with: the Owner role for a missing permission, and the user when it is not
// one of the group's. Any other answer is GitLab's own message alone, which
// says that the group is not a top-level one, that two-factor authentication
// is not enabled, or that the user is the only owner of a group.
func refusedErr(operation string, err error) error {
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(operation, err, hintOwnerRole)
	}
	return toolutil.WrapErrWithStatusHint(operation, err, http.StatusNotFound, hintVerifyEnterpriseUser)
}

// ListInput holds parameters for listing enterprise users.
type ListInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id"        jsonschema:"Group ID or URL-encoded path,required"`
	Username      string               `json:"username,omitempty" jsonschema:"Filter by exact username"`
	Search        string               `json:"search,omitempty"   jsonschema:"Search by name or username or email"`
	Active        *bool                `json:"active,omitempty"   jsonschema:"Filter for active users only"`
	Blocked       *bool                `json:"blocked,omitempty"  jsonschema:"Filter for blocked users only"`
	CreatedAfter  string               `json:"created_after,omitempty"  jsonschema:"Filter users created after this date (ISO 8601)"`
	CreatedBefore string               `json:"created_before,omitempty" jsonschema:"Filter users created before this date (ISO 8601)"`
	TwoFactor     string               `json:"two_factor,omitempty"     jsonschema:"Filter by 2FA status: enabled or disabled"`
	toolutil.PaginationInput
}

// GetInput holds parameters for getting a single enterprise user.
type GetInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	UserID  int64                `json:"user_id"  jsonschema:"User ID,required"`
}

// Disable2FAInput holds parameters for disabling 2FA for an enterprise user.
type Disable2FAInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	UserID  int64                `json:"user_id"  jsonschema:"User ID,required"`
}

// DeleteInput holds parameters for deleting an enterprise user.
type DeleteInput struct {
	GroupID    toolutil.StringOrInt `json:"group_id"    jsonschema:"Group ID or URL-encoded path,required"`
	UserID     int64                `json:"user_id"     jsonschema:"User ID,required"`
	HardDelete *bool                `json:"hard_delete,omitempty" jsonschema:"Permanently delete user instead of soft delete"`
}

// UpdateInput holds parameters for updating an enterprise user. Every field
// but the two identifiers is optional, and only the ones given are sent, since
// GitLab's Users::UpdateService changes only the attributes the request names.
type UpdateInput struct {
	GroupID        toolutil.StringOrInt `json:"group_id"                   jsonschema:"Top-level group ID or URL-encoded path,required"`
	UserID         int64                `json:"user_id"                    jsonschema:"User ID,required"`
	Name           *string              `json:"name,omitempty"             jsonschema:"New name of the user account"`
	Email          *string              `json:"email,omitempty"            jsonschema:"New email address of the user account. Must belong to one of the group's verified domains"`
	ProjectsLimit  *int64               `json:"projects_limit,omitempty"   jsonschema:"Maximum number of projects the user can create (0 or more)"`
	CanCreateGroup *bool                `json:"can_create_group,omitempty" jsonschema:"Whether the user can create groups"`
}

// updateRequest is the body of PATCH /groups/:id/enterprise_users/:user_id,
// which NewRequest encodes as JSON. A nil field is left out, so GitLab keeps
// the attribute it would otherwise have reset.
type updateRequest struct {
	Name           *string `json:"name,omitempty"`
	Email          *string `json:"email,omitempty"`
	ProjectsLimit  *int64  `json:"projects_limit,omitempty"`
	CanCreateGroup *bool   `json:"can_create_group,omitempty"`
}

// updatePathFormat is the route the update sends, with the group's escaped ID
// or path and the user's ID.
const updatePathFormat = "groups/%s/enterprise_users/%d"

// Output is a user as the group_enterprise_users endpoints answer with it.
// ee/lib/api/group_enterprise_users.rb presents every one of them with
// API::Entities::UserPublic, so the shape carries what that entity renders:
// client-go's User decodes the answer, and the six keys that struct models
// and UserPublic never sends (skype, extern_uid and provider at the top
// level, can_create_organization, and the two sign-in addresses only the
// administrator's user entity carries) are not published.
type Output struct {
	toolutil.HintableOutput
	ID                             int64                   `json:"id"`
	Username                       string                  `json:"username"`
	Email                          string                  `json:"email"`
	Name                           string                  `json:"name"`
	State                          string                  `json:"state"`
	WebURL                         string                  `json:"web_url"`
	AvatarURL                      string                  `json:"avatar_url,omitempty"`
	Bio                            string                  `json:"bio,omitempty"`
	Bot                            bool                    `json:"bot"`
	Location                       string                  `json:"location,omitempty"`
	PublicEmail                    string                  `json:"public_email,omitempty"`
	Linkedin                       string                  `json:"linkedin,omitempty"`
	Twitter                        string                  `json:"twitter,omitempty"`
	WebsiteURL                     string                  `json:"website_url,omitempty"`
	Organization                   string                  `json:"organization,omitempty"`
	JobTitle                       string                  `json:"job_title,omitempty"`
	ThemeID                        int64                   `json:"theme_id,omitempty"`
	LastActivityOn                 string                  `json:"last_activity_on,omitempty"`
	ColorSchemeID                  int64                   `json:"color_scheme_id,omitempty"`
	IsAdmin                        bool                    `json:"is_admin"`
	IsAuditor                      bool                    `json:"is_auditor"`
	CanCreateGroup                 bool                    `json:"can_create_group"`
	CanCreateProject               bool                    `json:"can_create_project"`
	ProjectsLimit                  int64                   `json:"projects_limit"`
	CurrentSignInAt                string                  `json:"current_sign_in_at,omitempty"`
	LastSignInAt                   string                  `json:"last_sign_in_at,omitempty"`
	ConfirmedAt                    string                  `json:"confirmed_at,omitempty"`
	TwoFactorEnabled               bool                    `json:"two_factor_enabled"`
	Note                           string                  `json:"note,omitempty"`
	Identities                     []IdentityOutput        `json:"identities,omitempty"`
	SCIMIdentities                 []SCIMIdentityOutput    `json:"scim_identities,omitempty"`
	External                       bool                    `json:"external"`
	PrivateProfile                 bool                    `json:"private_profile"`
	SharedRunnersMinutesLimit      int64                   `json:"shared_runners_minutes_limit,omitempty"`
	ExtraSharedRunnersMinutesLimit int64                   `json:"extra_shared_runners_minutes_limit,omitempty"`
	UsingLicenseSeat               bool                    `json:"using_license_seat"`
	CustomAttributes               []CustomAttributeOutput `json:"custom_attributes,omitempty"`
	NamespaceID                    int64                   `json:"namespace_id,omitempty"`
	Locked                         bool                    `json:"locked"`
	CreatedBy                      *BasicUserOutput        `json:"created_by,omitempty"`
	CreatedAt                      string                  `json:"created_at,omitempty"`
	// The keys lib/api/entities/user_public.rb adds to the user it inherits.
	// Both enterprise user routes present UserPublic, so the seven profile
	// keys, which client-go's User models since v3.47.0, are on every
	// response, and the three counts, which it does not model and which are
	// read from the captured response beside the SDK's own decode (ADR-0021)
	// and described on toolutil.UserExtra, on one whose caller may read the
	// profile.
	CommitEmail       string `json:"commit_email,omitempty"`
	Discord           string `json:"discord,omitempty"`
	GitHub            string `json:"github,omitempty"`
	LocalTime         string `json:"local_time,omitempty"`
	PreferredLanguage string `json:"preferred_language,omitempty"`
	Pronouns          string `json:"pronouns,omitempty"`
	WorkInformation   string `json:"work_information,omitempty"`
	Followers         *int64 `json:"followers,omitempty"`
	Following         *int64 `json:"following,omitempty"`
	IsFollowed        *bool  `json:"is_followed,omitempty"`
}

// IdentityOutput is one identity linking a user to an external authentication
// source, as API::Entities::Identity renders it: the provider, the user's ID
// there, and the SAML provider of a group_saml identity, which client-go's
// UserIdentity does not model and is read from the captured response.
type IdentityOutput struct {
	Provider       string `json:"provider"`
	ExternUID      string `json:"extern_uid"`
	SAMLProviderID *int64 `json:"saml_provider_id,omitempty"`
}

// SCIMIdentityOutput mirrors gl.SCIMIdentity, a SCIM provisioning identity for
// an enterprise user.
type SCIMIdentityOutput struct {
	ExternUID string `json:"extern_uid"`
	GroupID   int64  `json:"group_id"`
	Active    bool   `json:"active"`
}

// CustomAttributeOutput mirrors gl.CustomAttribute, a key/value custom
// attribute attached to a user. Canonical shape shared via toolutil.
type CustomAttributeOutput = toolutil.CustomAttributeOutput

// BasicUserOutput mirrors gl.BasicUser, the compact user object referenced by
// gl.User.CreatedBy. Canonical shape shared via toolutil.
type BasicUserOutput = toolutil.UserRefOutput

// ListOutput holds the list response.
type ListOutput struct {
	toolutil.HintableOutput
	Users      []Output                  `json:"users"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// toOutput converts a GitLab User to the enterprise-user output, filling from
// extra the keys client-go's User declares on no field of its own (ADR-0021).
func toOutput(u *gl.User, extra toolutil.UserExtra) Output {
	if u == nil {
		return Output{}
	}
	o := Output{
		ID:                             u.ID,
		Username:                       u.Username,
		Email:                          u.Email,
		Name:                           u.Name,
		State:                          u.State,
		WebURL:                         u.WebURL,
		AvatarURL:                      u.AvatarURL,
		Bio:                            u.Bio,
		Bot:                            u.Bot,
		Location:                       u.Location,
		PublicEmail:                    u.PublicEmail,
		Linkedin:                       u.Linkedin,
		Twitter:                        u.Twitter,
		WebsiteURL:                     u.WebsiteURL,
		Organization:                   u.Organization,
		JobTitle:                       u.JobTitle,
		ThemeID:                        u.ThemeID,
		ColorSchemeID:                  u.ColorSchemeID,
		IsAdmin:                        u.IsAdmin,
		IsAuditor:                      u.IsAuditor,
		CanCreateGroup:                 u.CanCreateGroup,
		CanCreateProject:               u.CanCreateProject,
		ProjectsLimit:                  u.ProjectsLimit,
		TwoFactorEnabled:               u.TwoFactorEnabled,
		Note:                           u.Note,
		External:                       u.External,
		PrivateProfile:                 u.PrivateProfile,
		SharedRunnersMinutesLimit:      u.SharedRunnersMinutesLimit,
		ExtraSharedRunnersMinutesLimit: u.ExtraSharedRunnersMinutesLimit,
		UsingLicenseSeat:               u.UsingLicenseSeat,
		NamespaceID:                    u.NamespaceID,
		Locked:                         u.Locked,
		Identities:                     toIdentityOutputs(u.Identities, extra),
		SCIMIdentities:                 toSCIMIdentityOutputs(u.SCIMIdentities),
		CustomAttributes:               toCustomAttributeOutputs(u.CustomAttributes),
		CreatedBy:                      toBasicUserOutput(u.CreatedBy),
		CommitEmail:                    u.CommitEmail,
		Discord:                        u.Discord,
		GitHub:                         u.Github,
		LocalTime:                      u.LocalTime,
		PreferredLanguage:              u.PreferredLanguage,
		Pronouns:                       u.Pronouns,
		WorkInformation:                u.WorkInformation,
		Followers:                      extra.Followers,
		Following:                      extra.Following,
		IsFollowed:                     extra.IsFollowed,
	}
	if u.CreatedAt != nil {
		o.CreatedAt = u.CreatedAt.Format(time.RFC3339)
	}
	if u.LastActivityOn != nil {
		o.LastActivityOn = time.Time(*u.LastActivityOn).Format(toolutil.DateFormatISO)
	}
	if u.CurrentSignInAt != nil {
		o.CurrentSignInAt = u.CurrentSignInAt.Format(time.RFC3339)
	}
	if u.LastSignInAt != nil {
		o.LastSignInAt = u.LastSignInAt.Format(time.RFC3339)
	}
	if u.ConfirmedAt != nil {
		o.ConfirmedAt = u.ConfirmedAt.Format(time.RFC3339)
	}
	return o
}

// toIdentityOutputs converts the user's identities, each with the SAML
// provider extra read off the captured answer at the same position.
func toIdentityOutputs(identities []*gl.UserIdentity, extra toolutil.UserExtra) []IdentityOutput {
	if len(identities) == 0 {
		return nil
	}
	out := make([]IdentityOutput, 0, len(identities))
	for i, id := range identities {
		if id == nil {
			continue
		}
		out = append(out, IdentityOutput{
			Provider:       id.Provider,
			ExternUID:      id.ExternUID,
			SAMLProviderID: extra.IdentitySAMLProviderID(i),
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func toSCIMIdentityOutputs(identities []*gl.SCIMIdentity) []SCIMIdentityOutput {
	if len(identities) == 0 {
		return nil
	}
	out := make([]SCIMIdentityOutput, 0, len(identities))
	for _, id := range identities {
		if id == nil {
			continue
		}
		out = append(out, SCIMIdentityOutput{ExternUID: id.ExternUID, GroupID: id.GroupID, Active: id.Active})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// toCustomAttributeOutputs converts a []*gl.CustomAttribute slice into the
// shared output shape.
func toCustomAttributeOutputs(attrs []*gl.CustomAttribute) []CustomAttributeOutput {
	return toolutil.NewCustomAttributeOutputs(attrs)
}

// toBasicUserOutput converts a *gl.BasicUser into the shared user-reference
// shape, or nil.
func toBasicUserOutput(u *gl.BasicUser) *BasicUserOutput {
	return toolutil.NewUserRefOutput(u)
}

// List returns all enterprise users for a group.
func List(ctx context.Context, client *gitlabclient.Client, in ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if in.GroupID.String() == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("group_id")
	}
	opts := &gl.ListEnterpriseUsersOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, in.PaginationInput, toolutil.KeysetPaginationInput{})
	if in.Username != "" {
		opts.Username = in.Username
	}
	if in.Search != "" {
		opts.Search = in.Search
	}
	if in.Active != nil && *in.Active {
		opts.Active = true
	}
	if in.Blocked != nil && *in.Blocked {
		opts.Blocked = true
	}
	if in.TwoFactor != "" {
		opts.TwoFactor = in.TwoFactor
	}
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: in.CreatedAfter, Dest: &opts.CreatedAfter},
		toolutil.TimeInput{Field: "created_before", Value: in.CreatedBefore, Dest: &opts.CreatedBefore},
	); err != nil {
		return ListOutput{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	users, resp, err := client.GL().EnterpriseUsers.ListEnterpriseUsers(in.GroupID.String(), opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("list enterprise users", err, http.StatusNotFound, "verify group_id; enterprise users require Ultimate license")
	}
	extras, err := toolutil.CapturedUsers(captured, len(users))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("list enterprise users", err)
	}
	out := ListOutput{
		Users:      make([]Output, 0, len(users)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, u := range users {
		out.Users = append(out.Users, toOutput(u, extras[i]))
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// Get returns details for a single enterprise user.
func Get(ctx context.Context, client *gitlabclient.Client, in GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if in.GroupID.String() == "" {
		return Output{}, toolutil.ErrFieldRequired("group_id")
	}
	if in.UserID == 0 {
		return Output{}, toolutil.ErrFieldRequired("user_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	u, _, err := client.GL().EnterpriseUsers.GetEnterpriseUser(in.GroupID.String(), in.UserID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, refusedErr("get enterprise user", err)
	}
	extra, err := toolutil.CapturedUser(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("get enterprise user", err)
	}
	out := toOutput(u, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// Update changes an enterprise user's name, email, project limit or group
// creation flag, and answers the user as GitLab saved it. client-go has no
// method for the route, so the request is built here; the response is the
// UserPublic entity the read answers with, decoded into client-go's User, and
// the keys that struct does not model are read from the captured response
// (ADR-0021).
func Update(ctx context.Context, client *gitlabclient.Client, in UpdateInput) (Output, error) {
	const op = "update enterprise user"
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if in.GroupID.String() == "" {
		return Output{}, toolutil.ErrFieldRequired("group_id")
	}
	if in.UserID == 0 {
		return Output{}, toolutil.ErrFieldRequired("user_id")
	}
	if in.Name == nil && in.Email == nil && in.ProjectsLimit == nil && in.CanCreateGroup == nil {
		return Output{}, errors.New(op + ": provide at least one of name, email, projects_limit or can_create_group")
	}
	if in.ProjectsLimit != nil && *in.ProjectsLimit < 0 {
		return Output{}, fmt.Errorf("%s: projects_limit must be 0 or more, got %d", op, *in.ProjectsLimit)
	}
	body := updateRequest{
		Name:           in.Name,
		Email:          in.Email,
		ProjectsLimit:  in.ProjectsLimit,
		CanCreateGroup: in.CanCreateGroup,
	}
	path := fmt.Sprintf(updatePathFormat, gl.PathEscape(in.GroupID.String()), in.UserID)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(http.MethodPatch, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, toolutil.WrapErrWithMessage(op, err)
	}
	var u gl.User
	if _, err = client.GL().Do(req, &u); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint(op, err,
				"group_id must name a top-level group, email must belong to one of the group's verified domains and not be taken by another account, and projects_limit must be 0 or more")
		}
		return Output{}, refusedErr(op, err)
	}
	extra, err := toolutil.CapturedUser(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	out := toOutput(&u, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// Disable2FA disables two-factor authentication for an enterprise user.
func Disable2FA(ctx context.Context, client *gitlabclient.Client, in Disable2FAInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if in.GroupID.String() == "" {
		return toolutil.ErrFieldRequired("group_id")
	}
	if in.UserID == 0 {
		return toolutil.ErrFieldRequired("user_id")
	}
	_, err := client.GL().EnterpriseUsers.Disable2FAForEnterpriseUser(in.GroupID.String(), in.UserID, gl.WithContext(ctx))
	if err != nil {
		return refusedErr("disable 2FA for enterprise user", err)
	}
	return nil
}

// Delete removes an enterprise user.
func Delete(ctx context.Context, client *gitlabclient.Client, in DeleteInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if in.GroupID.String() == "" {
		return toolutil.ErrFieldRequired("group_id")
	}
	if in.UserID == 0 {
		return toolutil.ErrFieldRequired("user_id")
	}
	opts := &gl.DeleteEnterpriseUserOptions{}
	if in.HardDelete != nil {
		opts.HardDelete = in.HardDelete
	}
	_, err := client.GL().EnterpriseUsers.DeleteEnterpriseUser(in.GroupID.String(), in.UserID, opts, gl.WithContext(ctx))
	if err != nil {
		return refusedErr("delete enterprise user", err)
	}
	return nil
}
