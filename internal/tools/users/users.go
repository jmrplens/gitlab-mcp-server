// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package users

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/events"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Output mirrors the top-level fields of gl.User. The GitLab user endpoints
// return full User objects, so this shape reflects gl.User as completely as
// practical: every top-level scalar plus the nested identities, SCIM
// identities, custom attributes, and created_by sub-objects. It is kept in
// sync with the enterpriseusers package UserOutput for cross-domain
// consistency.
type Output struct {
	toolutil.HintableOutput
	ID                             int64                   `json:"id"`
	Username                       string                  `json:"username"`
	Email                          string                  `json:"email"`
	Name                           string                  `json:"name"`
	State                          string                  `json:"state"`
	WebURL                         string                  `json:"web_url"`
	AvatarURL                      string                  `json:"avatar_url"`
	IsAdmin                        bool                    `json:"is_admin"`
	IsAuditor                      *bool                   `json:"is_auditor,omitempty" tier:"premium"`
	Bot                            bool                    `json:"bot"`
	Bio                            string                  `json:"bio,omitempty"`
	Location                       string                  `json:"location,omitempty"`
	JobTitle                       string                  `json:"job_title,omitempty"`
	Organization                   string                  `json:"organization,omitempty"`
	CreatedAt                      string                  `json:"created_at,omitempty"`
	ConfirmedAt                    string                  `json:"confirmed_at,omitempty"`
	PublicEmail                    string                  `json:"public_email,omitempty"`
	Linkedin                       string                  `json:"linkedin,omitempty"`
	Twitter                        string                  `json:"twitter,omitempty"`
	WebsiteURL                     string                  `json:"website_url,omitempty"`
	LastActivityOn                 string                  `json:"last_activity_on,omitempty"`
	TwoFactorEnabled               bool                    `json:"two_factor_enabled"`
	External                       bool                    `json:"external"`
	Locked                         bool                    `json:"locked"`
	PrivateProfile                 bool                    `json:"private_profile"`
	CurrentSignInAt                string                  `json:"current_sign_in_at,omitempty"`
	CurrentSignInIP                string                  `json:"current_sign_in_ip,omitempty"`
	LastSignInAt                   string                  `json:"last_sign_in_at,omitempty"`
	LastSignInIP                   string                  `json:"last_sign_in_ip,omitempty"`
	ProjectsLimit                  int64                   `json:"projects_limit"`
	CanCreateProject               bool                    `json:"can_create_project"`
	CanCreateGroup                 bool                    `json:"can_create_group"`
	Note                           string                  `json:"note,omitempty"`
	UsingLicenseSeat               *bool                   `json:"using_license_seat,omitempty" build:"ee"`
	ThemeID                        int64                   `json:"theme_id,omitempty"`
	ColorSchemeID                  int64                   `json:"color_scheme_id,omitempty"`
	SharedRunnersMinutesLimit      int64                   `json:"shared_runners_minutes_limit,omitempty" build:"ee"`
	ExtraSharedRunnersMinutesLimit int64                   `json:"extra_shared_runners_minutes_limit,omitempty" build:"ee"`
	NamespaceID                    int64                   `json:"namespace_id,omitempty"`
	Identities                     []IdentityOutput        `json:"identities,omitempty"`
	SCIMIdentities                 []SCIMIdentityOutput    `json:"scim_identities,omitempty" build:"ee"`
	CustomAttributes               []CustomAttributeOutput `json:"custom_attributes,omitempty"`
	CreatedBy                      *BasicUserOutput        `json:"created_by,omitempty"`
	// The profile keys GitLab's user entities send on every user, which
	// client-go's User models since v3.47.0, followed by the keys it does not
	// model, read from the captured response beside the SDK's own decode
	// (ADR-0021) and described on toolutil.InstanceUserExtra. Which of those
	// arrives depends on the route: the three counts on a caller allowed to
	// read the profile, bio_html on the single-user GET, the two enterprise
	// keys and the provisioning group on the administrator routes under their
	// license, the provisioning project wherever an administrator is answered,
	// with no license, the highest role, the sign-in count and, on an
	// Enterprise Edition, the plan and the trial of the personal namespace on
	// the single-user GET to an administrator, an auditor or a holder of a
	// custom admin role that reads users, and unconfirmed_email on the service
	// account POST alone.
	CommitEmail                 string `json:"commit_email,omitempty"`
	Discord                     string `json:"discord,omitempty"`
	GitHub                      string `json:"github,omitempty"`
	LocalTime                   string `json:"local_time,omitempty"`
	PreferredLanguage           string `json:"preferred_language,omitempty"`
	Pronouns                    string `json:"pronouns,omitempty"`
	WorkInformation             string `json:"work_information,omitempty"`
	BioHTML                     string `json:"bio_html,omitempty"`
	Followers                   *int64 `json:"followers,omitempty"`
	Following                   *int64 `json:"following,omitempty"`
	IsFollowed                  *bool  `json:"is_followed,omitempty"`
	UnconfirmedEmail            string `json:"unconfirmed_email,omitempty"`
	EnterpriseGroupID           *int64 `json:"enterprise_group_id,omitempty" tier:"premium"`
	EnterpriseGroupAssociatedAt string `json:"enterprise_group_associated_at,omitempty" tier:"premium"`
	ProvisionedByGroupID        *int64 `json:"provisioned_by_group_id,omitempty" tier:"premium"`
	ProvisionedByProjectID      *int64 `json:"provisioned_by_project_id,omitempty"`
	HighestRole                 *int64 `json:"highest_role,omitempty"`
	SignInCount                 *int64 `json:"sign_in_count,omitempty"`
	Plan                        string `json:"plan,omitempty" build:"ee"`
	Trial                       *bool  `json:"trial,omitempty" build:"ee"`
}

// IdentityOutput is one identity linking a user to an external authentication
// source, as API::Entities::Identity renders it: the provider, the user's ID
// there, and, on an EE instance, the SAML provider of a group_saml identity,
// which client-go's UserIdentity does not model and is read from the captured
// response.
type IdentityOutput struct {
	Provider       string `json:"provider"`
	ExternUID      string `json:"extern_uid"`
	SAMLProviderID *int64 `json:"saml_provider_id,omitempty" build:"ee"`
}

// SCIMIdentityOutput represents a SCIM identity associated with a user.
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

// CurrentInput is an empty struct for the current user tool (no parameters needed).
type CurrentInput struct{}

// Current retrieves the currently authenticated GitLab user.
func Current(ctx context.Context, client *gitlabclient.Client, _ CurrentInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	u, _, err := client.GL().Users.CurrentUser(gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("userCurrent", err, http.StatusUnauthorized, toolutil.HintTokenRefused)
	}
	return userOutput("userCurrent", u, captured)
}

// userOutput converts a user the SDK has just decoded, filling the keys
// client-go's User models on no field of its own from the same answer the
// transport captured (ADR-0021). A body that will not decode is the
// operation's error rather than a silently empty set of keys.
func userOutput(op string, u *gl.User, capture *gitlabclient.ResponseCapture) (Output, error) {
	extra, err := toolutil.CapturedInstanceUser(capture)
	if err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	out := toOutput(u, extra)
	toolutil.FillEmbeddedUsers(capture, &out)
	return out, nil
}

// List Users.

// ListInput holds parameters for listing GitLab users.
type ListInput struct {
	Search               string            `json:"search,omitempty" jsonschema:"Search users by name or username or email"`
	Username             string            `json:"username,omitempty" jsonschema:"Filter by exact username"`
	Active               *bool             `json:"active,omitempty" jsonschema:"Filter for active users only"`
	Blocked              *bool             `json:"blocked,omitempty" jsonschema:"Filter for blocked users only"`
	External             *bool             `json:"external,omitempty" jsonschema:"Filter for external users only"`
	Admins               *bool             `json:"admins,omitempty" jsonschema:"Filter for administrators only"`
	Humans               *bool             `json:"humans,omitempty" jsonschema:"Filter for human (non-bot, non-internal) users only"`
	ExcludeActive        *bool             `json:"exclude_active,omitempty" jsonschema:"Exclude active users from the result"`
	ExcludeExternal      *bool             `json:"exclude_external,omitempty" jsonschema:"Exclude external users from the result"`
	ExcludeHumans        *bool             `json:"exclude_humans,omitempty" jsonschema:"Exclude human users from the result"`
	ExcludeInternal      *bool             `json:"exclude_internal,omitempty" jsonschema:"Exclude internal (bot/system) users from the result"`
	SkipLDAP             *bool             `json:"skip_ldap,omitempty" build:"ee" jsonschema:"Exclude users who sign in through LDAP from the result (default false). Needs GitLab Enterprise Edition"`
	Auditors             *bool             `json:"auditors,omitempty" tier:"premium" jsonschema:"Filter for auditors only (default false). Takes effect only for a caller who may read every resource, an administrator or an auditor. For anybody else, or without the license, GitLab ignores it and lists every user it would have listed (Premium/Ultimate)"`
	WithoutProjects      *bool             `json:"without_projects,omitempty" jsonschema:"Filter for users without any projects"`
	WithoutProjectBots   *bool             `json:"without_project_bots,omitempty" jsonschema:"Exclude project bot users from the result"`
	WithCustomAttributes *bool             `json:"with_custom_attributes,omitempty" jsonschema:"Include custom attributes in the response (admin only)"`
	CustomAttributes     map[string]string `json:"custom_attributes,omitempty" jsonschema:"Filter users by custom attribute key/value pairs (admin only). Different from with_custom_attributes, which only controls whether attributes are returned"`
	TwoFactor            string            `json:"two_factor,omitempty" jsonschema:"Filter by 2FA status: enabled or disabled"`
	ExternUID            string            `json:"extern_uid,omitempty" jsonschema:"Filter by external UID (use with provider)"`
	Provider             string            `json:"provider,omitempty" jsonschema:"Filter by external provider name (use with extern_uid)"`
	PublicEmail          string            `json:"public_email,omitempty" jsonschema:"Filter by exact public email address"`
	CreatedAfter         string            `json:"created_after,omitempty" jsonschema:"Filter users created after this date (RFC3339)"`
	CreatedBefore        string            `json:"created_before,omitempty" jsonschema:"Filter users created before this date (RFC3339)"`
	OrderBy              string            `json:"order_by,omitempty" jsonschema:"Order by: id | name | username | created_at | updated_at"`
	Sort                 string            `json:"sort,omitempty" jsonschema:"Sort order: asc or desc"`
	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
}

// ListOutput holds a paginated list of users.
type ListOutput struct {
	toolutil.HintableOutput
	Users      []Output                  `json:"users"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// List retrieves a paginated list of GitLab users.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	opts, err := buildListUsersOptions(input)
	if err != nil {
		return ListOutput{}, fmt.Errorf("list_users: %w", err)
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	// The continuation goes last: it replaces the whole query with that of
	// GitLab's own link, which holds the filters the listing began with.
	users, resp, err := client.GL().Users.ListUsers(opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"skip_ldap": input.SkipLDAP, "auditors": input.Auditors}),
		toolutil.KeysetContinuation(input.KeysetPaginationInput))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("list_users", err, http.StatusForbidden,
			"listing all users may require admin token on private instances; use search by username/email/two_factor filters to narrow results")
	}

	extras, err := toolutil.CapturedInstanceUsers(captured, len(users))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("list_users", err)
	}
	out := make([]Output, 0, len(users))
	for i, u := range users {
		out = append(out, toOutput(u, extras[i]))
	}
	listed := ListOutput{Users: out, Pagination: toolutil.PaginationFromResponse(resp)}
	toolutil.FillEmbeddedUsers(captured, &listed)
	return listed, nil
}

// buildListUsersOptions maps a ListInput onto the client-go ListUsersOptions,
// including offset and keyset pagination. All optional filters use omitempty
// pointers, so nil values are simply omitted from the request. A creation
// bound that does not parse is refused.
func buildListUsersOptions(input ListInput) (*gl.ListUsersOptions, error) {
	opts := &gl.ListUsersOptions{
		Active:               input.Active,
		Blocked:              input.Blocked,
		External:             input.External,
		Admins:               input.Admins,
		Humans:               input.Humans,
		ExcludeActive:        input.ExcludeActive,
		ExcludeExternal:      input.ExcludeExternal,
		ExcludeHumans:        input.ExcludeHumans,
		ExcludeInternal:      input.ExcludeInternal,
		WithoutProjects:      input.WithoutProjects,
		WithoutProjectBots:   input.WithoutProjectBots,
		WithCustomAttributes: input.WithCustomAttributes,
		CustomAttributes:     gl.CustomAttributesFilter(input.CustomAttributes),
		Search:               strPtr(input.Search),
		Username:             strPtr(input.Username),
		TwoFactor:            strPtr(input.TwoFactor),
		ExternalUID:          strPtr(input.ExternUID),
		Provider:             strPtr(input.Provider),
		PublicEmail:          strPtr(input.PublicEmail),
		OrderBy:              strPtr(input.OrderBy),
		Sort:                 strPtr(input.Sort),
	}
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: input.CreatedAfter, Dest: &opts.CreatedAfter},
		toolutil.TimeInput{Field: "created_before", Value: input.CreatedBefore, Dest: &opts.CreatedBefore},
	); err != nil {
		return nil, err
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, input.KeysetPaginationInput)
	return opts, nil
}

// Get User.

// GetInput holds parameters for retrieving a single user.
type GetInput struct {
	UserID               int64 `json:"user_id" jsonschema:"The ID of the user to retrieve,required"`
	WithCustomAttributes *bool `json:"with_custom_attributes,omitempty" jsonschema:"Include custom attributes in the response (admin only)"`
}

// Get retrieves a single GitLab user by ID.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.UserID == 0 {
		return Output{}, errors.New("get_user: user_id is required")
	}

	opts := &gl.GetUserOptions{}
	if input.WithCustomAttributes != nil {
		opts.WithCustomAttributes = input.WithCustomAttributes
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	u, _, err := client.GL().Users.GetUser(input.UserID, opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("get_user", err, http.StatusNotFound,
			"verify user_id with user.list (search by username); user_id must be a positive integer")
	}
	return userOutput("get_user", u, captured)
}

// User Status.

// StatusOutput represents a user's status.
type StatusOutput struct {
	toolutil.HintableOutput
	Emoji         string `json:"emoji,omitempty"`
	Availability  string `json:"availability,omitempty"`
	Message       string `json:"message,omitempty"`
	MessageHTML   string `json:"message_html,omitempty"`
	ClearStatusAt string `json:"clear_status_at,omitempty"`
}

// GetStatusInput holds parameters for retrieving a user's status.
// GET /users/:user_id/status resolves the user by ID or by username, so
// user_id takes either.
type GetStatusInput struct {
	UserID toolutil.StringOrInt `json:"user_id" jsonschema:"The ID or username of the user whose status to retrieve,required"`
}

// GetStatus retrieves the status of a specific user.
func GetStatus(ctx context.Context, client *gitlabclient.Client, input GetStatusInput) (StatusOutput, error) {
	if input.UserID == "" {
		return StatusOutput{}, errors.New("get_user_status: user_id is required")
	}

	s, _, err := client.GL().Users.GetUserStatus(input.UserID.String(), gl.WithContext(ctx))
	if err != nil {
		return StatusOutput{}, toolutil.WrapErrWithStatusHint("get_user_status", err, http.StatusNotFound,
			"verify user_id or username; status may be empty if the user has not set one")
	}
	if s == nil {
		return StatusOutput{}, nil
	}
	return toStatusOutput(s), nil
}

// Set Status.

// SetStatusInput holds parameters for setting the current user's status.
//
// The emoji and the message are pointers so an empty one reaches GitLab as
// sent. PUT /user/status replaces the whole status (set_user_status with
// include_missing_params: true, lib/api/users.rb), so a field left out is
// emptied too; sending the empty value says so in the request rather than
// leaving it to that rule (issue 1306). An empty emoji is not stored as none:
// Users::SetStatusService gives it the default speech_balloon while a message
// or a busy availability remains, and removes the whole status when the
// emoji and the message are both empty and the availability is not_set.
type SetStatusInput struct {
	Emoji            *string `json:"emoji,omitempty" jsonschema:"The emoji to set for the status (e.g. coffee or speech_balloon). This action replaces the whole status: an empty or omitted emoji gets GitLab's default speech_balloon while a message or a busy availability remains, and an empty emoji and message with availability not_set remove the status"`
	Message          *string `json:"message,omitempty" jsonschema:"The status message text. This action replaces the whole status: pass an empty string, or leave it out, for no message. An empty message and emoji with availability not_set remove the status"`
	Availability     string  `json:"availability,omitempty" jsonschema:"The availability: not_set or busy"`
	ClearStatusAfter string  `json:"clear_status_after,omitempty" jsonschema:"Duration after which to clear status: 30_minutes | 3_hours | 8_hours | 1_day | 3_days | 7_days | 30_days"`
}

// SetStatus sets the current user's status.
func SetStatus(ctx context.Context, client *gitlabclient.Client, input SetStatusInput) (StatusOutput, error) {
	opts := &gl.UserStatusOptions{Emoji: input.Emoji, Message: input.Message}
	if input.Availability != "" {
		av := gl.AvailabilityValue(input.Availability)
		opts.Availability = &av
	}
	if input.ClearStatusAfter != "" {
		cs := gl.ClearStatusAfterValue(input.ClearStatusAfter)
		opts.ClearStatusAfter = &cs
	}

	s, _, err := client.GL().Users.SetUserStatus(opts, gl.WithContext(ctx))
	if err != nil {
		return StatusOutput{}, toolutil.WrapErrWithStatusHint("set_user_status", err, http.StatusBadRequest,
			"emoji must be a valid name (e.g. 'coffee' or 'palm_tree') without colons; availability must be one of {busy, not_set}; clear_status_after format like '30_minutes', '3_hours', '8_hours', '1_day', '3_days', '7_days', '30_days'")
	}
	if s == nil {
		return StatusOutput{}, nil
	}
	return toStatusOutput(s), nil
}

// SSH Keys.

// SSHKeyOutput represents an SSH key.
type SSHKeyOutput struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Key       string `json:"key"`
	CreatedAt string `json:"created_at,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"`
	UsageType string `json:"usage_type,omitempty"`
	// LastUsedAt is what lib/api/entities/ssh_key.rb sends unconditionally,
	// the same value internal/tools/keys publishes.
	LastUsedAt string `json:"last_used_at,omitempty"`
}

// SSHKeyListOutput holds a paginated list of SSH keys.
type SSHKeyListOutput struct {
	toolutil.HintableOutput
	Keys       []SSHKeyOutput            `json:"keys"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListSSHKeysInput holds parameters for listing SSH keys.
type ListSSHKeysInput struct {
	toolutil.PaginationInput
}

// ListSSHKeys retrieves SSH keys for the current authenticated user.
func ListSSHKeys(ctx context.Context, client *gitlabclient.Client, input ListSSHKeysInput) (SSHKeyListOutput, error) {
	opts := &gl.ListSSHKeysOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	keys, resp, err := client.GL().Users.ListSSHKeys(opts, gl.WithContext(ctx))
	if err != nil {
		return SSHKeyListOutput{}, toolutil.WrapErrWithStatusHint("list_ssh_keys", err, http.StatusUnauthorized, toolutil.HintTokenRefused)
	}

	out := make([]SSHKeyOutput, 0, len(keys))
	for _, k := range keys {
		out = append(out, toSSHKeyOutput(k))
	}
	return SSHKeyListOutput{
		Keys:       out,
		Pagination: toolutil.PaginationFromResponse(resp),
	}, nil
}

// Emails.

// EmailOutput represents an email address.
type EmailOutput struct {
	ID          int64  `json:"id"`
	Email       string `json:"email"`
	ConfirmedAt string `json:"confirmed_at,omitempty"`
}

// EmailListOutput holds one page of the current user's email addresses and
// the pagination GitLab sent with it.
type EmailListOutput struct {
	toolutil.HintableOutput
	Emails     []EmailOutput             `json:"emails"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListEmailsInput holds the page of the current user's email addresses to
// list. GitLab pages GET /user/emails like any other list, and client-go's
// ListEmails takes no options struct, so the page travels as a request option.
type ListEmailsInput struct {
	toolutil.PaginationInput
}

// ListEmails retrieves one page of the current authenticated user's email
// addresses.
func ListEmails(ctx context.Context, client *gitlabclient.Client, input ListEmailsInput) (EmailListOutput, error) {
	emails, resp, err := client.GL().Users.ListEmails(gl.WithContext(ctx), toolutil.PaginationRequestOption(input.PaginationInput))
	if err != nil {
		return EmailListOutput{}, toolutil.WrapErrWithStatusHint("list_emails", err, http.StatusUnauthorized, toolutil.HintTokenRefused)
	}

	out := make([]EmailOutput, 0, len(emails))
	for _, e := range emails {
		o := EmailOutput{ID: e.ID, Email: e.Email}
		if e.ConfirmedAt != nil {
			o.ConfirmedAt = e.ConfirmedAt.Format(time.RFC3339)
		}
		out = append(out, o)
	}
	return EmailListOutput{Emails: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// Contribution Events.

// ContributionEventOutput is one event of a user's contributions. It is the
// entity the current user's contribution listing publishes
// (internal/tools/events), read on another route, so it is that package's type
// and converter rather than a copy: the copy this package kept published nine
// of the event's keys and left out its author, the push data, the note and
// wiki page it concerns and whether it was imported.
type ContributionEventOutput = events.ContributionEventOutput

// ContributionEventsOutput holds a paginated list of contribution events.
type ContributionEventsOutput struct {
	toolutil.HintableOutput
	Events     []ContributionEventOutput `json:"events"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListContributionEventsInput holds parameters for listing user contribution
// events. GET /users/:id/events resolves the user by ID or by username, so
// user_id takes either.
type ListContributionEventsInput struct {
	UserID     toolutil.StringOrInt `json:"user_id" jsonschema:"The ID or username of the user whose events to retrieve,required"`
	Action     string               `json:"action,omitempty" jsonschema:"Filter by event action type"`
	TargetType string               `json:"target_type,omitempty" jsonschema:"Filter by event target type"`
	Before     string               `json:"before,omitempty" jsonschema:"Only events before this date (YYYY-MM-DD)"`
	After      string               `json:"after,omitempty" jsonschema:"Only events after this date (YYYY-MM-DD)"`
	Scope      string               `json:"scope,omitempty" jsonschema:"Include all events across a user's projects (e.g. 'all')"`
	Sort       string               `json:"sort,omitempty" jsonschema:"Sort order: asc or desc"`
	toolutil.PaginationInput
}

// ListContributionEvents retrieves contribution events for a user.
func ListContributionEvents(ctx context.Context, client *gitlabclient.Client, input ListContributionEventsInput) (ContributionEventsOutput, error) {
	if input.UserID == "" {
		return ContributionEventsOutput{}, errors.New("list_contribution_events: user_id is required")
	}
	if err := events.CheckActionFilter(input.Action); err != nil {
		return ContributionEventsOutput{}, toolutil.WrapErrWithMessage("list_contribution_events", err)
	}

	opts := &gl.ListContributionEventsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Action != "" {
		a := gl.EventTypeValue(input.Action)
		opts.Action = &a
	}
	if input.TargetType != "" {
		t := gl.EventTargetTypeValue(input.TargetType)
		opts.TargetType = &t
	}
	// A bound that does not parse refuses the call: the guard this replaced
	// dropped it, and an RFC 3339 value with it, and answered the user's
	// events unfiltered (issue 1308).
	if err := toolutil.ParseDateInputs(
		toolutil.DateInput{Field: "before", Value: input.Before, Dest: &opts.Before},
		toolutil.DateInput{Field: "after", Value: input.After, Dest: &opts.After},
	); err != nil {
		return ContributionEventsOutput{}, fmt.Errorf("list_contribution_events: %w", err)
	}
	if input.Scope != "" {
		opts.Scope = new(input.Scope)
	}
	if input.Sort != "" {
		opts.Sort = new(input.Sort)
	}

	captureCtx, captured := gitlabclient.WithResponseCapture(ctx)
	contributions, resp, err := client.GL().Users.ListUserContributionEvents(input.UserID.String(), opts, gl.WithContext(captureCtx))
	if err != nil {
		return ContributionEventsOutput{}, toolutil.WrapErrWithStatusHint("list_contribution_events", err, http.StatusForbidden,
			"verify user_id and that the user's contribution events are visible to your token; private profiles are not visible")
	}

	out := make([]ContributionEventOutput, 0, len(contributions))
	for _, e := range contributions {
		out = append(out, events.ToContributionEventOutput(e))
	}
	if err = events.FillContributionCapturedKeys(captured, out); err != nil {
		return ContributionEventsOutput{}, toolutil.WrapErr("list_contribution_events", err)
	}
	toolutil.FillEmbeddedUsers(captured, &out)

	events.EnrichContributionEventURLs(ctx, client, out)

	return ContributionEventsOutput{
		Events:     out,
		Pagination: toolutil.PaginationFromResponse(resp),
	}, nil
}

// Associations Count.

// AssociationsCountOutput represents a user's association counts.
type AssociationsCountOutput struct {
	toolutil.HintableOutput
	GroupsCount        int64 `json:"groups_count"`
	ProjectsCount      int64 `json:"projects_count"`
	IssuesCount        int64 `json:"issues_count"`
	MergeRequestsCount int64 `json:"merge_requests_count"`
}

// GetAssociationsCountInput holds parameters for getting user association counts.
type GetAssociationsCountInput struct {
	UserID int64 `json:"user_id" jsonschema:"The ID of the user,required"`
}

// GetAssociationsCount retrieves the count of a user's associations.
func GetAssociationsCount(ctx context.Context, client *gitlabclient.Client, input GetAssociationsCountInput) (AssociationsCountOutput, error) {
	if input.UserID == 0 {
		return AssociationsCountOutput{}, errors.New("get_user_associations_count: user_id is required")
	}

	ac, _, err := client.GL().Users.GetUserAssociationsCount(input.UserID, gl.WithContext(ctx))
	if err != nil {
		return AssociationsCountOutput{}, toolutil.WrapErrWithStatusHint("get_user_associations_count", err, http.StatusForbidden,
			"associations count requires admin token; verify user_id with user.get")
	}
	return AssociationsCountOutput{
		GroupsCount:        ac.GroupsCount,
		ProjectsCount:      ac.ProjectsCount,
		IssuesCount:        ac.IssuesCount,
		MergeRequestsCount: ac.MergeRequestsCount,
	}, nil
}

// Conversion helpers.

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

// toOutput converts a GitLab User to our Output type, filling from extra the
// keys client-go's User declares on no field of its own, and the two it
// declares on a plain boolean that cannot say a key was not sent (ADR-0021). A
// key the route did not send stays zero and its omitempty keeps it off the
// wire.
func toOutput(u *gl.User, extra toolutil.InstanceUserExtra) Output {
	if u == nil {
		return Output{}
	}
	out := Output{
		ID:                             u.ID,
		Username:                       u.Username,
		Email:                          u.Email,
		Name:                           u.Name,
		State:                          u.State,
		WebURL:                         u.WebURL,
		AvatarURL:                      u.AvatarURL,
		IsAdmin:                        u.IsAdmin,
		IsAuditor:                      extra.IsAuditor,
		Bot:                            u.Bot,
		Bio:                            u.Bio,
		Location:                       u.Location,
		JobTitle:                       u.JobTitle,
		Organization:                   u.Organization,
		PublicEmail:                    u.PublicEmail,
		Linkedin:                       u.Linkedin,
		Twitter:                        u.Twitter,
		WebsiteURL:                     u.WebsiteURL,
		TwoFactorEnabled:               u.TwoFactorEnabled,
		External:                       u.External,
		Locked:                         u.Locked,
		PrivateProfile:                 u.PrivateProfile,
		ProjectsLimit:                  u.ProjectsLimit,
		CanCreateProject:               u.CanCreateProject,
		CanCreateGroup:                 u.CanCreateGroup,
		Note:                           u.Note,
		UsingLicenseSeat:               extra.UsingLicenseSeat,
		ThemeID:                        u.ThemeID,
		ColorSchemeID:                  u.ColorSchemeID,
		SharedRunnersMinutesLimit:      u.SharedRunnersMinutesLimit,
		ExtraSharedRunnersMinutesLimit: u.ExtraSharedRunnersMinutesLimit,
		NamespaceID:                    u.NamespaceID,
		Identities:                     toIdentityOutputs(u.Identities, extra.UserExtra),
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
		BioHTML:                        extra.BioHTML,
		Followers:                      extra.Followers,
		Following:                      extra.Following,
		IsFollowed:                     extra.IsFollowed,
		UnconfirmedEmail:               extra.UnconfirmedEmail,
		EnterpriseGroupID:              extra.EnterpriseGroupID,
		ProvisionedByGroupID:           extra.ProvisionedByGroupID,
		ProvisionedByProjectID:         extra.ProvisionedByProjectID,
		HighestRole:                    extra.HighestRole,
		SignInCount:                    extra.SignInCount,
		Plan:                           extra.Plan,
		Trial:                          extra.Trial,
	}
	if extra.EnterpriseGroupAssociatedAt != nil {
		out.EnterpriseGroupAssociatedAt = extra.EnterpriseGroupAssociatedAt.Format(time.RFC3339)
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
	if u.CurrentSignInIP != nil {
		out.CurrentSignInIP = u.CurrentSignInIP.String()
	}
	if u.LastSignInIP != nil {
		out.LastSignInIP = u.LastSignInIP.String()
	}
	return out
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
	for _, identity := range identities {
		if identity == nil {
			continue
		}
		out = append(out, SCIMIdentityOutput{
			ExternUID: identity.ExternUID,
			GroupID:   identity.GroupID,
			Active:    identity.Active,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// toStatusOutput converts the GitLab API response to the tool output format.
func toStatusOutput(s *gl.UserStatus) StatusOutput {
	o := StatusOutput{
		Emoji:        s.Emoji,
		Availability: string(s.Availability),
		Message:      s.Message,
		MessageHTML:  s.MessageHTML,
	}
	if s.ClearStatusAt != nil {
		o.ClearStatusAt = s.ClearStatusAt.Format(time.RFC3339)
	}
	return o
}

// toSSHKeyOutput converts the GitLab API response to the tool output format.
func toSSHKeyOutput(k *gl.SSHKey) SSHKeyOutput {
	o := SSHKeyOutput{
		ID:         k.ID,
		Title:      k.Title,
		Key:        k.Key,
		UsageType:  k.UsageType,
		LastUsedAt: toolutil.FormatTimePtr(k.LastUsedAt),
	}
	if k.CreatedAt != nil {
		o.CreatedAt = k.CreatedAt.Format(time.RFC3339)
	}
	if k.ExpiresAt != nil {
		o.ExpiresAt = k.ExpiresAt.Format(time.RFC3339)
	}
	return o
}
