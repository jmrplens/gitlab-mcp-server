// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groups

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

// ListProvisionedUsersInput defines parameters for listing the users provisioned
// for a group through SAML/SCIM. Mirrors gl.ListProvisionedUsersOptions filters
// plus offset pagination.
type ListProvisionedUsersInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Username      string               `json:"username,omitempty" jsonschema:"Filter provisioned users by exact username"`
	Search        string               `json:"search,omitempty" jsonschema:"Search provisioned users by name, username, or email"`
	Active        *bool                `json:"active,omitempty" jsonschema:"Filter to active (true) or inactive (false) users"`
	Blocked       *bool                `json:"blocked,omitempty" jsonschema:"Filter to blocked (true) or unblocked (false) users"`
	CreatedAfter  string               `json:"created_after,omitempty" jsonschema:"Return users created after this RFC3339 timestamp (e.g. 2024-01-02T15:04:05Z)"`
	CreatedBefore string               `json:"created_before,omitempty" jsonschema:"Return users created before this RFC3339 timestamp (e.g. 2024-12-31T23:59:59Z)"`
	toolutil.PaginationInput
}

// ProvisionedUserOutput is a user provisioned through SAML or SCIM as
// GET /groups/:id/provisioned_users answers with it: ee/lib/ee/api/groups.rb
// presents the list with API::Entities::UserPublic, so the six keys
// client-go's User models and that entity never renders (skype, extern_uid
// and provider at the top level, can_create_organization, and the two
// sign-in addresses only the administrator's user entity carries) are not
// published. Nested identities (identities, scim_identities,
// custom_attributes, created_by) are surfaced as full local mirrors on their
// canonical json keys (C-IMPORTS: replicated here rather than imported from
// sibling packages to preserve the zero-import-cycle constraint).
type ProvisionedUserOutput struct {
	ID                             int64                            `json:"id"`
	Username                       string                           `json:"username"`
	Email                          string                           `json:"email,omitempty"`
	Name                           string                           `json:"name"`
	State                          string                           `json:"state"`
	WebURL                         string                           `json:"web_url,omitempty"`
	CreatedAt                      string                           `json:"created_at,omitempty"`
	Bio                            string                           `json:"bio,omitempty"`
	Bot                            bool                             `json:"bot,omitempty"`
	Location                       string                           `json:"location,omitempty"`
	PublicEmail                    string                           `json:"public_email,omitempty"`
	Linkedin                       string                           `json:"linkedin,omitempty"`
	Twitter                        string                           `json:"twitter,omitempty"`
	WebsiteURL                     string                           `json:"website_url,omitempty"`
	Organization                   string                           `json:"organization,omitempty"`
	JobTitle                       string                           `json:"job_title,omitempty"`
	ThemeID                        int64                            `json:"theme_id,omitempty"`
	LastActivityOn                 string                           `json:"last_activity_on,omitempty"`
	ColorSchemeID                  int64                            `json:"color_scheme_id,omitempty"`
	IsAdmin                        bool                             `json:"is_admin,omitempty"`
	IsAuditor                      bool                             `json:"is_auditor,omitempty"`
	AvatarURL                      string                           `json:"avatar_url,omitempty"`
	CanCreateGroup                 bool                             `json:"can_create_group,omitempty"`
	CanCreateProject               bool                             `json:"can_create_project,omitempty"`
	ProjectsLimit                  int64                            `json:"projects_limit,omitempty"`
	CurrentSignInAt                string                           `json:"current_sign_in_at,omitempty"`
	LastSignInAt                   string                           `json:"last_sign_in_at,omitempty"`
	ConfirmedAt                    string                           `json:"confirmed_at,omitempty"`
	TwoFactorEnabled               bool                             `json:"two_factor_enabled,omitempty"`
	Note                           string                           `json:"note,omitempty"`
	Identities                     []ProvisionedUserIdentity        `json:"identities,omitempty"`
	SCIMIdentities                 []ProvisionedUserSCIMIdentity    `json:"scim_identities,omitempty"`
	External                       bool                             `json:"external,omitempty"`
	PrivateProfile                 bool                             `json:"private_profile,omitempty"`
	SharedRunnersMinutesLimit      int64                            `json:"shared_runners_minutes_limit,omitempty"`
	ExtraSharedRunnersMinutesLimit int64                            `json:"extra_shared_runners_minutes_limit,omitempty"`
	UsingLicenseSeat               bool                             `json:"using_license_seat,omitempty"`
	CustomAttributes               []ProvisionedUserCustomAttribute `json:"custom_attributes,omitempty"`
	NamespaceID                    int64                            `json:"namespace_id,omitempty"`
	Locked                         bool                             `json:"locked,omitempty"`
	CreatedBy                      *ProvisionedUserBasicUser        `json:"created_by,omitempty"`
	// The keys lib/api/entities/user_public.rb adds to the user it inherits.
	// GitLab presents GET /groups/:id/provisioned_users with UserPublic, so
	// the seven profile keys, which client-go's User models since v3.47.0, are
	// on every response, and the three counts, which it does not model and
	// which are read from the captured response beside the SDK's own decode
	// (ADR-0021) and described on toolutil.UserExtra, on one whose caller may
	// read the profile.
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

// ProvisionedUserIdentity mirrors gl.UserIdentity (the identities object),
// with the SAML provider of a group_saml identity that client-go leaves out,
// read from the captured response.
type ProvisionedUserIdentity struct {
	Provider       string `json:"provider"`
	ExternUID      string `json:"extern_uid"`
	SAMLProviderID *int64 `json:"saml_provider_id,omitempty"`
}

// ProvisionedUserSCIMIdentity mirrors gl.SCIMIdentity (the scim_identities object).
type ProvisionedUserSCIMIdentity struct {
	ExternUID string `json:"extern_uid"`
	GroupID   int64  `json:"group_id"`
	Active    bool   `json:"active"`
}

// ProvisionedUserCustomAttribute mirrors gl.CustomAttribute (custom_attributes).
type ProvisionedUserCustomAttribute struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ProvisionedUserBasicUser is the created_by object, which GitLab renders
// with lib/api/entities/user_basic.rb: gl.BasicUser's created_at is a key
// that entity never sends, so it is not published. public_email, locked and
// the custom_attributes a request with with_custom_attributes is answered
// with are keys gl.BasicUser does not model, read off the captured response
// by [toolutil.FillEmbeddedUsers].
type ProvisionedUserBasicUser struct {
	ID               int64                            `json:"id"`
	Username         string                           `json:"username"`
	PublicEmail      string                           `json:"public_email,omitempty"`
	Name             string                           `json:"name"`
	State            string                           `json:"state,omitempty"`
	Locked           bool                             `json:"locked,omitempty"`
	AvatarURL        string                           `json:"avatar_url,omitempty"`
	WebURL           string                           `json:"web_url,omitempty"`
	CustomAttributes []ProvisionedUserCustomAttribute `json:"custom_attributes,omitempty"`
}

// ProvisionedUsersListOutput holds a paginated list of provisioned users.
type ProvisionedUsersListOutput struct {
	toolutil.HintableOutput
	Users      []ProvisionedUserOutput   `json:"users"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ProvisionedUserToOutput converts a gl.User to the full provisioned-user output
// shape (1:1 audit policy: full nested objects), filling from extra the keys
// client-go's User declares on no field of its own (ADR-0021).
func ProvisionedUserToOutput(u *gl.User, extra toolutil.UserExtra) ProvisionedUserOutput {
	out := ProvisionedUserOutput{
		ID:                             u.ID,
		Username:                       u.Username,
		Email:                          u.Email,
		Name:                           u.Name,
		State:                          u.State,
		WebURL:                         u.WebURL,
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
		AvatarURL:                      u.AvatarURL,
		CanCreateGroup:                 u.CanCreateGroup,
		CanCreateProject:               u.CanCreateProject,
		ProjectsLimit:                  u.ProjectsLimit,
		TwoFactorEnabled:               u.TwoFactorEnabled,
		Note:                           u.Note,
		Identities:                     provisionedUserIdentities(u.Identities, extra),
		SCIMIdentities:                 provisionedUserSCIMIdentities(u.SCIMIdentities),
		External:                       u.External,
		PrivateProfile:                 u.PrivateProfile,
		SharedRunnersMinutesLimit:      u.SharedRunnersMinutesLimit,
		ExtraSharedRunnersMinutesLimit: u.ExtraSharedRunnersMinutesLimit,
		UsingLicenseSeat:               u.UsingLicenseSeat,
		CustomAttributes:               provisionedUserCustomAttributes(u.CustomAttributes),
		NamespaceID:                    u.NamespaceID,
		Locked:                         u.Locked,
		CreatedBy:                      provisionedUserBasicUser(u.CreatedBy),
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
		out.CreatedAt = u.CreatedAt.Format(time.RFC3339)
	}
	if u.LastActivityOn != nil {
		out.LastActivityOn = u.LastActivityOn.String()
	}
	if u.CurrentSignInAt != nil {
		out.CurrentSignInAt = u.CurrentSignInAt.Format(time.RFC3339)
	}
	if u.LastSignInAt != nil {
		out.LastSignInAt = u.LastSignInAt.Format(time.RFC3339)
	}
	if u.ConfirmedAt != nil {
		out.ConfirmedAt = u.ConfirmedAt.Format(time.RFC3339)
	}
	return out
}

// provisionedUserIdentities converts the user's identities, each with the
// SAML provider extra read off the captured answer at the same position.
func provisionedUserIdentities(in []*gl.UserIdentity, extra toolutil.UserExtra) []ProvisionedUserIdentity {
	if len(in) == 0 {
		return nil
	}
	out := make([]ProvisionedUserIdentity, 0, len(in))
	for i, id := range in {
		if id == nil {
			continue
		}
		out = append(out, ProvisionedUserIdentity{
			Provider:       id.Provider,
			ExternUID:      id.ExternUID,
			SAMLProviderID: extra.IdentitySAMLProviderID(i),
		})
	}
	return out
}

func provisionedUserSCIMIdentities(in []*gl.SCIMIdentity) []ProvisionedUserSCIMIdentity {
	if len(in) == 0 {
		return nil
	}
	out := make([]ProvisionedUserSCIMIdentity, 0, len(in))
	for _, id := range in {
		if id == nil {
			continue
		}
		out = append(out, ProvisionedUserSCIMIdentity{ExternUID: id.ExternUID, GroupID: id.GroupID, Active: id.Active})
	}
	return out
}

func provisionedUserCustomAttributes(in []*gl.CustomAttribute) []ProvisionedUserCustomAttribute {
	if len(in) == 0 {
		return nil
	}
	out := make([]ProvisionedUserCustomAttribute, 0, len(in))
	for _, a := range in {
		if a == nil {
			continue
		}
		out = append(out, ProvisionedUserCustomAttribute{Key: a.Key, Value: a.Value})
	}
	return out
}

func provisionedUserBasicUser(u *gl.BasicUser) *ProvisionedUserBasicUser {
	if u == nil {
		return nil
	}
	return &ProvisionedUserBasicUser{
		ID:        u.ID,
		Username:  u.Username,
		Name:      u.Name,
		State:     u.State,
		AvatarURL: u.AvatarURL,
		WebURL:    u.WebURL,
	}
}

// ListProvisionedUsers lists the users provisioned for a group through SAML/SCIM
// (Premium/Ultimate). Supports username/search/active/blocked/created_after/
// created_before filters plus offset pagination.
func ListProvisionedUsers(ctx context.Context, client *gitlabclient.Client, input ListProvisionedUsersInput) (ProvisionedUsersListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ProvisionedUsersListOutput{}, err
	}
	if input.GroupID == "" {
		return ProvisionedUsersListOutput{}, errors.New("ListProvisionedUsers: group_id is required. Use group.list to find the ID first, then pass it as group_id")
	}

	opts, err := provisionedUsersOptions(input)
	if err != nil {
		return ProvisionedUsersListOutput{}, err
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	users, resp, err := client.GL().Groups.ListProvisionedUsers(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		return ProvisionedUsersListOutput{}, toolutil.WrapErrWithStatusHint("ListProvisionedUsers", err, http.StatusNotFound,
			"verify group_id with group.get; provisioned users require a SAML/SCIM-enabled group and Owner role (Premium/Ultimate)")
	}

	extras, err := toolutil.CapturedUsers(captured, len(users))
	if err != nil {
		return ProvisionedUsersListOutput{}, toolutil.WrapErr("ListProvisionedUsers", err)
	}
	out := ProvisionedUsersListOutput{
		Users:      make([]ProvisionedUserOutput, len(users)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, u := range users {
		out.Users[i] = ProvisionedUserToOutput(u, extras[i])
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// provisionedUsersOptions builds the ListProvisionedUsers options from the input,
// applying offset pagination and every supported filter. Split out to keep
// the handler's cyclomatic complexity flat.
func provisionedUsersOptions(input ListProvisionedUsersInput) (*gl.ListProvisionedUsersOptions, error) {
	opts := &gl.ListProvisionedUsersOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Username != "" {
		opts.Username = new(input.Username)
	}
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	if input.Active != nil {
		opts.Active = input.Active
	}
	if input.Blocked != nil {
		opts.Blocked = input.Blocked
	}
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: input.CreatedAfter, Dest: &opts.CreatedAfter},
		toolutil.TimeInput{Field: "created_before", Value: input.CreatedBefore, Dest: &opts.CreatedBefore},
	); err != nil {
		return nil, fmt.Errorf("ListProvisionedUsers: %w", err)
	}
	return opts, nil
}
