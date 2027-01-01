// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupsaml

import (
	"context"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The suggestions of this package's refusals, each for the one status whose
// cause it names.
//
// GitLab asks one permission of all four link routes, admin_saml_group_links,
// and answers its absence with 401 (ee/lib/api/saml_group_links.rb). An Owner
// holds it only where the license has SAML group sync and the top-level group
// has SAML SSO or the instance a SAML provider (ee/app/policies/ee/group_policy.rb),
// so an Owner of a licensed instance with no SAML at all is refused too. The
// listing of the users asks for the Owner role alone, and answers a group
// without SAML SSO with an empty list.
const (
	linkRefusedHint = "GitLab answers 401 here to a valid token as well: the SAML links of a group take the Owner role in it and a SAML sign-in that serves it, on Premium or Ultimate, where either its top-level group has SAML SSO enabled or the instance has a SAML provider. Without one nobody can read or change the links; an administrator or an Owner of the top-level group sets it up in GitLab"
	groupLostHint   = "verify group_id with group.get"
	linkLostHint    = "verify group_id with group.get, and the name and its provider with group.saml_link_list"
	usersRootHint   = "GitLab lists the SAML users of a top-level group alone: give the top-level group of this one"
	usersOwnerHint  = "listing the SAML users of a group takes the Owner role in it"
)

// linkError describes the refusal of a call on the links of a group: the
// permission, or the group or link lost names. Any other answer carries only
// what GitLab said.
func linkError(operation string, err error, lost string) error {
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(operation, err, linkRefusedHint)
	}
	return toolutil.WrapErrWithStatusHint(operation, err, http.StatusNotFound, lost)
}

// usersError describes the refusal of the listing of the SAML users.
func usersError(err error) error {
	const operation = "list group SAML users"
	switch {
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(operation, err, usersOwnerHint)
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(operation, err, usersRootHint)
	default:
		return toolutil.WrapErrWithStatusHint(operation, err, http.StatusNotFound, groupLostHint)
	}
}

// Output represents a single group SAML link.
type Output struct {
	toolutil.HintableOutput
	Name         string `json:"name"`
	AccessLevel  int    `json:"access_level"`
	MemberRoleID int64  `json:"member_role_id,omitempty"`
	Provider     string `json:"provider,omitempty"`
}

// ListOutput holds a list of group SAML links.
type ListOutput struct {
	toolutil.HintableOutput
	Links []Output `json:"links"`
}

func toOutput(l *gl.SAMLGroupLink) Output {
	return Output{
		Name:         l.Name,
		AccessLevel:  int(l.AccessLevel),
		MemberRoleID: l.MemberRoleID,
		Provider:     l.Provider,
	}
}

// ListInput holds parameters for listing group SAML links.
type ListInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
}

// List retrieves all SAML links for a group.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if input.GroupID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("group_id")
	}
	links, _, err := client.GL().Groups.ListGroupSAMLLinks(string(input.GroupID), gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, linkError("list group SAML links", err, groupLostHint)
	}
	out := make([]Output, len(links))
	for i, l := range links {
		out[i] = toOutput(l)
	}
	return ListOutput{Links: out}, nil
}

// SAMLUserOutput represents a SAML-provisioned user of a top-level group, as
// GET /groups/:id/saml_users answers with it: ee/lib/ee/api/groups.rb
// presents the list with API::Entities::UserPublic, so the six keys
// client-go's User models and that entity never renders (skype, extern_uid
// and provider at the top level, can_create_organization, and the two
// sign-in addresses only the administrator's user entity carries) are not
// published. The groups sub-packages cannot import each other (zero import
// cycles), so the shape is replicated here rather than shared.
type SAMLUserOutput struct {
	ID                             int64                   `json:"id"`
	Username                       string                  `json:"username"`
	Email                          string                  `json:"email"`
	Name                           string                  `json:"name"`
	State                          string                  `json:"state"`
	WebURL                         string                  `json:"web_url"`
	AvatarURL                      string                  `json:"avatar_url"`
	IsAdmin                        bool                    `json:"is_admin"`
	IsAuditor                      bool                    `json:"is_auditor"`
	Bot                            bool                    `json:"bot"`
	Bio                            string                  `json:"bio,omitempty"`
	Location                       string                  `json:"location,omitempty"`
	JobTitle                       string                  `json:"job_title,omitempty"`
	Organization                   string                  `json:"organization,omitempty"`
	Linkedin                       string                  `json:"linkedin,omitempty"`
	Twitter                        string                  `json:"twitter,omitempty"`
	CreatedAt                      string                  `json:"created_at,omitempty"`
	ConfirmedAt                    string                  `json:"confirmed_at,omitempty"`
	PublicEmail                    string                  `json:"public_email,omitempty"`
	WebsiteURL                     string                  `json:"website_url,omitempty"`
	LastActivityOn                 string                  `json:"last_activity_on,omitempty"`
	TwoFactorEnabled               bool                    `json:"two_factor_enabled"`
	External                       bool                    `json:"external"`
	Locked                         bool                    `json:"locked"`
	PrivateProfile                 bool                    `json:"private_profile"`
	CurrentSignInAt                string                  `json:"current_sign_in_at,omitempty"`
	LastSignInAt                   string                  `json:"last_sign_in_at,omitempty"`
	ProjectsLimit                  int64                   `json:"projects_limit"`
	CanCreateProject               bool                    `json:"can_create_project"`
	CanCreateGroup                 bool                    `json:"can_create_group"`
	Note                           string                  `json:"note,omitempty"`
	UsingLicenseSeat               bool                    `json:"using_license_seat"`
	ThemeID                        int64                   `json:"theme_id,omitempty"`
	ColorSchemeID                  int64                   `json:"color_scheme_id,omitempty"`
	NamespaceID                    int64                   `json:"namespace_id,omitempty"`
	SharedRunnersMinutesLimit      int64                   `json:"shared_runners_minutes_limit,omitempty"`
	ExtraSharedRunnersMinutesLimit int64                   `json:"extra_shared_runners_minutes_limit,omitempty"`
	Identities                     []UserIdentityOutput    `json:"identities,omitempty"`
	SCIMIdentities                 []SCIMIdentityOutput    `json:"scim_identities,omitempty"`
	CustomAttributes               []CustomAttributeOutput `json:"custom_attributes,omitempty"`
	CreatedBy                      *BasicUserOutput        `json:"created_by,omitempty"`
	// The keys lib/api/entities/user_public.rb adds to the user it inherits.
	// GitLab presents GET /groups/:id/saml_users with UserPublic, so the seven
	// profile keys, which client-go's User models since v3.47.0, are on every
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

// SCIMIdentityOutput represents a SCIM identity associated with a SAML user.
type SCIMIdentityOutput struct {
	ExternUID string `json:"extern_uid"`
	GroupID   int64  `json:"group_id"`
	Active    bool   `json:"active"`
}

// UserIdentityOutput represents a linked external identity (provider,
// extern_uid), with the SAML provider of a group_saml identity that
// client-go's UserIdentity leaves out, read from the captured response.
type UserIdentityOutput struct {
	Provider       string `json:"provider"`
	ExternUID      string `json:"extern_uid"`
	SAMLProviderID *int64 `json:"saml_provider_id,omitempty"`
}

// CustomAttributeOutput represents a single custom attribute key/value pair.
type CustomAttributeOutput struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// BasicUserOutput is the created_by reference, which GitLab renders with
// lib/api/entities/user_basic.rb: gl.BasicUser's created_at is a key that
// entity never sends, so it is not published. public_email, locked and the
// custom_attributes a request with with_custom_attributes is answered with
// are keys gl.BasicUser does not model, read off the captured response by
// [toolutil.FillEmbeddedUsers].
type BasicUserOutput struct {
	ID               int64                            `json:"id"`
	Username         string                           `json:"username"`
	PublicEmail      string                           `json:"public_email,omitempty"`
	Name             string                           `json:"name"`
	State            string                           `json:"state,omitempty"`
	Locked           bool                             `json:"locked,omitempty"`
	AvatarURL        string                           `json:"avatar_url,omitempty"`
	WebURL           string                           `json:"web_url,omitempty"`
	CustomAttributes []toolutil.CustomAttributeOutput `json:"custom_attributes,omitempty"`
}

// toSAMLUserOutput maps a GitLab API user into the MCP output, carrying every
// key UserPublic renders that client-go's User models, and filling from extra
// the keys client-go's User declares on no field of its own (ADR-0021).
func toSAMLUserOutput(u *gl.User, extra toolutil.UserExtra) SAMLUserOutput {
	out := SAMLUserOutput{
		ID:                             u.ID,
		Username:                       u.Username,
		Email:                          u.Email,
		Name:                           u.Name,
		State:                          u.State,
		WebURL:                         u.WebURL,
		AvatarURL:                      u.AvatarURL,
		IsAdmin:                        u.IsAdmin,
		IsAuditor:                      u.IsAuditor,
		Bot:                            u.Bot,
		Bio:                            u.Bio,
		Location:                       u.Location,
		JobTitle:                       u.JobTitle,
		Organization:                   u.Organization,
		Linkedin:                       u.Linkedin,
		Twitter:                        u.Twitter,
		PublicEmail:                    u.PublicEmail,
		WebsiteURL:                     u.WebsiteURL,
		TwoFactorEnabled:               u.TwoFactorEnabled,
		External:                       u.External,
		Locked:                         u.Locked,
		PrivateProfile:                 u.PrivateProfile,
		ProjectsLimit:                  u.ProjectsLimit,
		CanCreateProject:               u.CanCreateProject,
		CanCreateGroup:                 u.CanCreateGroup,
		Note:                           u.Note,
		UsingLicenseSeat:               u.UsingLicenseSeat,
		ThemeID:                        u.ThemeID,
		ColorSchemeID:                  u.ColorSchemeID,
		NamespaceID:                    u.NamespaceID,
		SharedRunnersMinutesLimit:      u.SharedRunnersMinutesLimit,
		ExtraSharedRunnersMinutesLimit: u.ExtraSharedRunnersMinutesLimit,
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
	if u.ConfirmedAt != nil {
		out.ConfirmedAt = u.ConfirmedAt.Format(time.RFC3339)
	}
	if u.LastActivityOn != nil {
		out.LastActivityOn = time.Time(*u.LastActivityOn).Format(toolutil.DateFormatISO)
	}
	if u.CurrentSignInAt != nil {
		out.CurrentSignInAt = u.CurrentSignInAt.Format(time.RFC3339)
	}
	if u.LastSignInAt != nil {
		out.LastSignInAt = u.LastSignInAt.Format(time.RFC3339)
	}
	for i, identity := range u.Identities {
		if identity == nil {
			continue
		}
		out.Identities = append(out.Identities, UserIdentityOutput{
			Provider:       identity.Provider,
			ExternUID:      identity.ExternUID,
			SAMLProviderID: extra.IdentitySAMLProviderID(i),
		})
	}
	for _, identity := range u.SCIMIdentities {
		if identity == nil {
			continue
		}
		out.SCIMIdentities = append(out.SCIMIdentities, SCIMIdentityOutput{
			ExternUID: identity.ExternUID,
			GroupID:   identity.GroupID,
			Active:    identity.Active,
		})
	}
	for _, attr := range u.CustomAttributes {
		if attr == nil {
			continue
		}
		out.CustomAttributes = append(out.CustomAttributes, CustomAttributeOutput{
			Key:   attr.Key,
			Value: attr.Value,
		})
	}
	if u.CreatedBy != nil {
		out.CreatedBy = &BasicUserOutput{
			ID:        u.CreatedBy.ID,
			Username:  u.CreatedBy.Username,
			Name:      u.CreatedBy.Name,
			State:     u.CreatedBy.State,
			AvatarURL: u.CreatedBy.AvatarURL,
			WebURL:    u.CreatedBy.WebURL,
		}
	}
	return out
}

// SAMLUsersListOutput holds a paginated list of SAML-provisioned group users.
type SAMLUsersListOutput struct {
	toolutil.HintableOutput
	Users      []SAMLUserOutput          `json:"users"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// SAMLUsersListInput holds parameters for listing the SAML users of a top-level group.
type SAMLUsersListInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id" jsonschema:"Top-level group ID or URL-encoded path,required"`
	Search        string               `json:"search,omitempty" jsonschema:"Filter SAML users by name, username, or public email"`
	Username      string               `json:"username,omitempty" jsonschema:"Filter by an exact username"`
	Active        *bool                `json:"active,omitempty" jsonschema:"Limit to active users only"`
	Blocked       *bool                `json:"blocked,omitempty" jsonschema:"Limit to blocked users only"`
	CreatedAfter  string               `json:"created_after,omitempty" jsonschema:"Return users created after the specified time. Format: ISO 8601 (YYYY-MM-DDTHH:MM:SSZ)"`
	CreatedBefore string               `json:"created_before,omitempty" jsonschema:"Return users created before the specified time. Format: ISO 8601 (YYYY-MM-DDTHH:MM:SSZ)"`
	toolutil.PaginationInput
}

// SAMLUsersList retrieves the users provisioned via SAML SSO for a top-level group.
func SAMLUsersList(ctx context.Context, client *gitlabclient.Client, input SAMLUsersListInput) (SAMLUsersListOutput, error) {
	if input.GroupID == "" {
		return SAMLUsersListOutput{}, toolutil.ErrFieldRequired("group_id")
	}
	opts := &gl.ListSAMLUsersOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	if input.Username != "" {
		opts.Username = new(input.Username)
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
		return SAMLUsersListOutput{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	users, resp, err := client.GL().Groups.ListSAMLUsers(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		return SAMLUsersListOutput{}, usersError(err)
	}
	extras, err := toolutil.CapturedUsers(captured, len(users))
	if err != nil {
		return SAMLUsersListOutput{}, toolutil.WrapErr("list group SAML users", err)
	}
	out := SAMLUsersListOutput{
		Users:      make([]SAMLUserOutput, len(users)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, u := range users {
		out.Users[i] = toSAMLUserOutput(u, extras[i])
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// GetInput holds parameters for getting a single group SAML link.
type GetInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	SAMLGroupName string               `json:"saml_group_name" jsonschema:"Name of the SAML group,required"`
	// Provider is a pointer because the empty string selects something: the
	// link that names no provider.
	Provider *string `json:"provider,omitempty" jsonschema:"Provider of the link, needed when the group has several links with this SAML group name: the provider group.saml_link_list shows, or an empty string for the link that has none (GitLab 18.2 or later). Omit it when the name is unique"`
}

// linkByNameError describes the refusal of a read or a deletion of one link by
// its name. GitLab answers 422 only when several links share the name and the
// request names no provider, which none of the causes of the other refusals
// explains.
func linkByNameError(operation string, err error) error {
	if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
		return toolutil.WrapErrWithHint(operation, err, "several SAML group links of this group have that name: set provider to the one meant, as group.saml_link_list shows it, or to an empty string for the link with no provider")
	}
	return linkError(operation, err, linkLostHint)
}

// Get retrieves a single SAML link for a group.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.GroupID == "" {
		return Output{}, toolutil.ErrFieldRequired("group_id")
	}
	if input.SAMLGroupName == "" {
		return Output{}, toolutil.ErrFieldRequired("saml_group_name")
	}
	link, _, err := client.GL().Groups.GetGroupSAMLLink(string(input.GroupID), input.SAMLGroupName, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"provider": input.Provider}))
	if err != nil {
		return Output{}, linkByNameError("get group SAML link", err)
	}
	return toOutput(link), nil
}

// AddInput holds parameters for adding a group SAML link.
type AddInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	SAMLGroupName string               `json:"saml_group_name" jsonschema:"Name of the SAML group,required"`
	AccessLevel   int                  `json:"access_level" jsonschema:"Access level (5=Minimal access (only on a top-level group with a Premium or Ultimate license), 10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner). A SAML group link takes no other level,required"`
	MemberRoleID  *int64               `json:"member_role_id,omitempty" tier:"ultimate" jsonschema:"Custom member role ID the link's members get (Ultimate)"`
	Provider      string               `json:"provider,omitempty" jsonschema:"SAML provider name"`
}

// Add creates a new group SAML link.
func Add(ctx context.Context, client *gitlabclient.Client, input AddInput) (Output, error) {
	if input.GroupID == "" {
		return Output{}, toolutil.ErrFieldRequired("group_id")
	}
	if input.SAMLGroupName == "" {
		return Output{}, toolutil.ErrFieldRequired("saml_group_name")
	}
	access := gl.AccessLevelValue(input.AccessLevel)
	opts := &gl.AddGroupSAMLLinkOptions{
		SAMLGroupName: &input.SAMLGroupName,
		AccessLevel:   &access,
		MemberRoleID:  input.MemberRoleID,
	}
	if input.Provider != "" {
		opts.Provider = &input.Provider
	}
	link, _, err := client.GL().Groups.AddGroupSAMLLink(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, linkError("add group SAML link", err, groupLostHint)
	}
	return toOutput(link), nil
}

// DeleteInput holds parameters for deleting a group SAML link.
type DeleteInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	SAMLGroupName string               `json:"saml_group_name" jsonschema:"Name of the SAML group to delete,required"`
	// Provider is a pointer for the reason GetInput's is.
	Provider *string `json:"provider,omitempty" jsonschema:"Provider of the link, needed when the group has several links with this SAML group name: the provider group.saml_link_list shows, or an empty string for the link that has none (GitLab 18.2 or later). Omit it when the name is unique"`
}

// Delete removes a group SAML link.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.GroupID == "" {
		return toolutil.ErrFieldRequired("group_id")
	}
	if input.SAMLGroupName == "" {
		return toolutil.ErrFieldRequired("saml_group_name")
	}
	_, err := client.GL().Groups.DeleteGroupSAMLLink(string(input.GroupID), input.SAMLGroupName, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"provider": input.Provider}))
	if err != nil {
		return linkByNameError("delete group SAML link", err)
	}
	return nil
}
