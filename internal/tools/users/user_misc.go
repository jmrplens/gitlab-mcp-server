// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package users

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// CurrentUserStatus retrieves the status of the current authenticated user.
func CurrentUserStatus(ctx context.Context, client *gitlabclient.Client, _ CurrentInput) (StatusOutput, error) {
	if err := ctx.Err(); err != nil {
		return StatusOutput{}, err
	}

	s, _, err := client.GL().Users.CurrentUserStatus(gl.WithContext(ctx))
	if err != nil {
		return StatusOutput{}, toolutil.WrapErrWithStatusHint("current_user_status", err, http.StatusUnauthorized,
			"verify your token is valid with read_user or api scope")
	}
	return toStatusOutput(s), nil
}

// UploadCurrentUserAvatarInput defines parameters for uploading the current
// authenticated user's avatar. Exactly one of FilePath or ContentBase64 must be
// provided. There is no user identifier: the GitLab endpoint always targets the
// token's own user (PUT /user/avatar).
type UploadCurrentUserAvatarInput struct {
	Filename      string `json:"filename" jsonschema:"Avatar filename (e.g. avatar.png),required"`
	FilePath      string `json:"file_path,omitempty" jsonschema:"Absolute path to a local image file on the MCP server filesystem. Alternative to content_base64 for files too large to base64-encode. Only one of file_path or content_base64 should be provided."`
	ContentBase64 string `json:"content_base64,omitempty" jsonschema:"Base64-encoded image content. Only one of file_path or content_base64 should be provided."`
}

// UploadCurrentUserAvatar uploads or replaces the avatar for the current
// authenticated user. Accepts either file_path (local file) or content_base64
// (base64-encoded string), mirroring the project avatar upload tool.
func UploadCurrentUserAvatar(ctx context.Context, client *gitlabclient.Client, input UploadCurrentUserAvatarInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.Filename == "" {
		return Output{}, errors.New("upload_user_avatar: filename is required")
	}

	reader, _, cleanup, err := toolutil.OpenFileOrBase64Source("upload_user_avatar", input.FilePath, input.ContentBase64)
	if err != nil {
		return Output{}, err
	}
	defer cleanup()

	// Wired like every other handler returning Output even though this one
	// cannot fill a captured key: lib/api/entities/avatar.rb carries avatar_url
	// and nothing else, so the extra comes back empty and omitempty keeps the
	// keys off the wire. Reading it anyway leaves one rule for the package.
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	u, _, err := client.GL().Users.UploadAvatar(reader, input.Filename, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint("upload_user_avatar", err,
				"avatar must be JPG/PNG/GIF and under 200 KB; verify filename has a valid image extension")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("upload_user_avatar", err, http.StatusUnauthorized,
			"verify your token is valid with the api scope; the avatar is set for the token's own user")
	}
	out, err := userOutput("upload_user_avatar", u, captured)
	if err != nil {
		return Output{}, err
	}
	// GitLab 19 responds with only {avatar_url}, so the decoded user ID is
	// legitimately zero even though the upload succeeded.
	if out.ID == 0 && out.AvatarURL != "" {
		out.NextSteps = []string{
			"The avatar was updated; GitLab 19 returns only avatar_url for this endpoint. Use user.current to fetch the caller's full profile",
		}
	}
	return out, nil
}

// UserActivityOutput represents a user activity entry.
type UserActivityOutput struct {
	Username       string `json:"username"`
	LastActivityOn string `json:"last_activity_on,omitempty"`
}

// UserActivitiesOutput holds a paginated list of user activities.
type UserActivitiesOutput struct {
	Activities []UserActivityOutput      `json:"activities"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// GetUserActivitiesInput holds parameters for listing user activities (admin only).
type GetUserActivitiesInput struct {
	From string `json:"from,omitempty" jsonschema:"Only activities after this date (YYYY-MM-DD)"`
	toolutil.PaginationInput
}

// GetUserActivities retrieves user activity entries (admin only).
func GetUserActivities(ctx context.Context, client *gitlabclient.Client, input GetUserActivitiesInput) (UserActivitiesOutput, error) {
	if err := ctx.Err(); err != nil {
		return UserActivitiesOutput{}, err
	}

	// A from date that does not parse is refused. The parser this replaced
	// answered the zero time for it, so the request asked for every activity
	// since the year one (issue 1308).
	from, err := toolutil.ParseDateField("from", input.From)
	if err != nil {
		return UserActivitiesOutput{}, fmt.Errorf("get_user_activities: %w", err)
	}
	opts := &gl.GetUserActivitiesOptions{From: from}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	activities, resp, err := client.GL().Users.GetUserActivities(opts, gl.WithContext(ctx))
	if err != nil {
		return UserActivitiesOutput{}, toolutil.WrapErrWithStatusHint("get_user_activities", err, http.StatusForbidden,
			"user activities require admin token; activity is reported as last_activity_on date")
	}

	out := make([]UserActivityOutput, 0, len(activities))
	for _, a := range activities {
		o := UserActivityOutput{Username: a.Username}
		if a.LastActivityOn != nil {
			o.LastActivityOn = time.Time(*a.LastActivityOn).Format(toolutil.DateFormatISO)
		}
		out = append(out, o)
	}
	return UserActivitiesOutput{
		Activities: out,
		Pagination: toolutil.PaginationFromResponse(resp),
	}, nil
}

// UserMembershipOutput represents a user's membership in a project or group.
type UserMembershipOutput struct {
	SourceID    int64  `json:"source_id"`
	SourceName  string `json:"source_name"`
	SourceType  string `json:"source_type"`
	AccessLevel int64  `json:"access_level"`
}

// UserMembershipsOutput holds a paginated list of user memberships.
type UserMembershipsOutput struct {
	Memberships []UserMembershipOutput    `json:"memberships"`
	Pagination  toolutil.PaginationOutput `json:"pagination"`
}

// GetUserMembershipsInput holds parameters for listing a user's memberships.
type GetUserMembershipsInput struct {
	UserID int64  `json:"user_id" jsonschema:"The ID of the user,required"`
	Type   string `json:"type,omitempty" jsonschema:"Filter by membership type: Project or Namespace"`
	toolutil.PaginationInput
}

// GetUserMemberships retrieves a user's project and group memberships.
func GetUserMemberships(ctx context.Context, client *gitlabclient.Client, input GetUserMembershipsInput) (UserMembershipsOutput, error) {
	if input.UserID == 0 {
		return UserMembershipsOutput{}, errors.New("get_user_memberships: user_id is required")
	}
	if err := ctx.Err(); err != nil {
		return UserMembershipsOutput{}, err
	}

	opts := &gl.GetUserMembershipOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Type != "" {
		opts.Type = new(input.Type)
	}

	memberships, resp, err := client.GL().Users.GetUserMemberships(input.UserID, opts, gl.WithContext(ctx))
	if err != nil {
		return UserMembershipsOutput{}, toolutil.WrapErrWithStatusHint("get_user_memberships", err, http.StatusForbidden,
			"user memberships require admin token; type filter must be one of {Project, Namespace}; verify user_id with user.get")
	}

	out := make([]UserMembershipOutput, 0, len(memberships))
	for _, m := range memberships {
		out = append(out, UserMembershipOutput{
			SourceID:    m.SourceID,
			SourceName:  m.SourceName,
			SourceType:  m.SourceType,
			AccessLevel: int64(m.AccessLevel),
		})
	}
	return UserMembershipsOutput{
		Memberships: out,
		Pagination:  toolutil.PaginationFromResponse(resp),
	}, nil
}

// UserRunnerOutput represents a GitLab runner linked to the current user.
type UserRunnerOutput struct {
	ID             int64  `json:"id"`
	Token          string `json:"token"`
	TokenExpiresAt string `json:"token_expires_at,omitempty"`
}

// CreateUserRunnerInput holds parameters for creating a runner linked to a user.
type CreateUserRunnerInput struct {
	RunnerType      string   `json:"runner_type" jsonschema:"Runner type: instance_type or group_type or project_type,required"`
	GroupID         *int64   `json:"group_id,omitempty" jsonschema:"Group ID (required for group_type runners)"`
	ProjectID       *int64   `json:"project_id,omitempty" jsonschema:"Project ID (required for project_type runners)"`
	Description     string   `json:"description,omitempty" jsonschema:"Runner description"`
	Paused          *bool    `json:"paused,omitempty" jsonschema:"Whether the runner should be paused"`
	Locked          *bool    `json:"locked,omitempty" jsonschema:"Whether the runner should be locked"`
	RunUntagged     *bool    `json:"run_untagged,omitempty" jsonschema:"Whether the runner can run untagged jobs"`
	TagList         []string `json:"tag_list,omitempty" jsonschema:"List of runner tags"`
	AccessLevel     string   `json:"access_level,omitempty" jsonschema:"Which jobs the runner takes: not_protected those of every ref, ref_protected those of protected refs alone"`
	MaximumTimeout  *int64   `json:"maximum_timeout,omitempty" jsonschema:"Maximum timeout for jobs in seconds"`
	MaintenanceNote string   `json:"maintenance_note,omitempty" jsonschema:"Maintenance note for the runner"`

	// The two fields below are the ones client-go's CreateUserRunnerOptions
	// does not model.
	TokenExpiresAt        string `json:"token_expires_at,omitempty" tier:"premium" jsonschema:"When the authentication token expires (ISO 8601 date and time), between 5 minutes and 21 days ahead (15 days before GitLab 19.5) and within the instance, group or project limit. It holds for this first token only, not for the one a rotation issues. When omitted, the expiry comes from those settings. Needs GitLab 18.10 or later: an older one ignores it and the token can never expire, so the call is refused there, and where the version cannot be read (Premium/Ultimate)"`
	TokenRotationDeadline string `json:"token_rotation_deadline,omitempty" tier:"premium" jsonschema:"Time after which GitLab refuses to rotate the token (ISO 8601 date and time), in the future and no later than token_expires_at, which it requires. The same time as token_expires_at turns rotation off, and a rotation clears it. Needs GitLab 18.10 or later, as token_expires_at does (Premium/Ultimate)"`
}

// tokenTimes is what the call sends of the expiry and the rotation deadline
// of the runner's token, which client-go does not model. GitLab refuses a
// deadline with no expiry and one later than it, so both are refused here,
// before a runner is asked for. How far ahead the expiry may be is left to
// GitLab, since the instance, group and project limits decide it.
func (in CreateUserRunnerInput) tokenTimes() (toolutil.UnmodeledParams, error) {
	var expiresAt, deadline *time.Time
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "token_expires_at", Value: in.TokenExpiresAt, Dest: &expiresAt},
		toolutil.TimeInput{Field: "token_rotation_deadline", Value: in.TokenRotationDeadline, Dest: &deadline},
	); err != nil {
		return nil, err
	}
	if deadline != nil && expiresAt == nil {
		return nil, errors.New("token_rotation_deadline needs token_expires_at; send the expiry too, or leave the deadline out")
	}
	if deadline != nil && deadline.After(*expiresAt) {
		return nil, errors.New("token_rotation_deadline is later than token_expires_at; send a deadline at or before the expiry")
	}
	return toolutil.UnmodeledParams{"token_expires_at": expiresAt, "token_rotation_deadline": deadline}, nil
}

// readsTokenTimesSinceMajor and readsTokenTimesSinceMinor are the first
// release whose runner creation (lib/api/user_runners.rb) reads
// token_expires_at and token_rotation_deadline. v18.9.0-ee declares neither.
const (
	readsTokenTimesSinceMajor = 18
	readsTokenTimesSinceMinor = 10
)

// checkTokenTimesAreRead refuses an expiry for the runner's token, and the
// rotation deadline only an expiry can come with, on an instance not known to
// read them, before anything is sent: an older one drops both, creates the
// runner with a token that lives as long as its settings say, forever by
// default, and answers with success. A call that names neither reads no
// version.
func (in CreateUserRunnerInput) checkTokenTimesAreRead(ctx context.Context, client *gitlabclient.Client) error {
	if in.TokenExpiresAt == "" {
		return nil
	}
	reads, instance := client.RunsRelease(ctx, readsTokenTimesSinceMajor, readsTokenTimesSinceMinor)
	if reads {
		return nil
	}
	return fmt.Errorf("no runner was created: GitLab reads token_expires_at and token_rotation_deadline from %d.%d, an older one ignores them and creates a token that can never expire, and %s. Leave both out to create the runner with the expiry the instance, group or project settings give its token, which is none by default",
		readsTokenTimesSinceMajor, readsTokenTimesSinceMinor, instance)
}

// CreateUserRunner creates a runner linked to the current user. A time for its
// token that the instance is not known to read is refused before the request
// ([CreateUserRunnerInput.checkTokenTimesAreRead]).
func CreateUserRunner(ctx context.Context, client *gitlabclient.Client, input CreateUserRunnerInput) (UserRunnerOutput, error) {
	if input.RunnerType == "" {
		return UserRunnerOutput{}, errors.New("create_user_runner: runner_type is required")
	}
	if err := ctx.Err(); err != nil {
		return UserRunnerOutput{}, err
	}

	opts := &gl.CreateUserRunnerOptions{
		RunnerType: new(input.RunnerType),
	}
	if input.GroupID != nil {
		opts.GroupID = input.GroupID
	}
	if input.ProjectID != nil {
		opts.ProjectID = input.ProjectID
	}
	if input.Description != "" {
		opts.Description = new(input.Description)
	}
	if input.Paused != nil {
		opts.Paused = input.Paused
	}
	if input.Locked != nil {
		opts.Locked = input.Locked
	}
	if input.RunUntagged != nil {
		opts.RunUntagged = input.RunUntagged
	}
	if len(input.TagList) > 0 {
		opts.TagList = &input.TagList
	}
	if input.AccessLevel != "" {
		opts.AccessLevel = new(input.AccessLevel)
	}
	if input.MaximumTimeout != nil {
		opts.MaximumTimeout = input.MaximumTimeout
	}
	if input.MaintenanceNote != "" {
		opts.MaintenanceNote = new(input.MaintenanceNote)
	}

	tokenTimes, err := input.tokenTimes()
	if err != nil {
		return UserRunnerOutput{}, fmt.Errorf("create_user_runner: %w", err)
	}
	if err = input.checkTokenTimesAreRead(ctx, client); err != nil {
		return UserRunnerOutput{}, fmt.Errorf("create_user_runner: %w", err)
	}
	r, _, err := client.GL().Users.CreateUserRunner(opts, gl.WithContext(ctx), toolutil.SendUnmodeledParams(tokenTimes))
	if err != nil {
		// GitLab's refusal of a token time names it and the bound it breaks,
		// which the hint about the other inputs would only bury.
		if toolutil.ContainsAny(err, "token_expires_at", "token_rotation_deadline") {
			return UserRunnerOutput{}, toolutil.WrapErrWithMessage("create_user_runner", err)
		}
		return UserRunnerOutput{}, toolutil.WrapErrWithStatusHint("create_user_runner", err, http.StatusBadRequest,
			"runner_type must be one of {instance_type, group_type, project_type}; group_id required for group_type, project_id for project_type; tag_list optional; access_level one of {not_protected, ref_protected}")
	}

	out := UserRunnerOutput{ID: r.ID, Token: r.Token}
	if r.TokenExpiresAt != nil {
		out.TokenExpiresAt = r.TokenExpiresAt.Format(time.RFC3339)
	}
	return out, nil
}

// DeleteUserIdentityInput holds parameters for deleting a user's identity provider.
type DeleteUserIdentityInput struct {
	UserID   int64  `json:"user_id" jsonschema:"The ID of the user,required"`
	Provider string `json:"provider" jsonschema:"The external provider name (e.g. ldap or saml),required"`
}

// DeleteUserIdentityOutput represents the result of deleting a user identity.
type DeleteUserIdentityOutput struct {
	UserID   int64  `json:"user_id"`
	Provider string `json:"provider"`
	Deleted  bool   `json:"deleted"`
}

// DeleteUserIdentity deletes a user's identity provider (admin only).
func DeleteUserIdentity(ctx context.Context, client *gitlabclient.Client, input DeleteUserIdentityInput) (DeleteUserIdentityOutput, error) {
	if input.UserID == 0 {
		return DeleteUserIdentityOutput{}, errors.New("delete_user_identity: user_id is required")
	}
	if input.Provider == "" {
		return DeleteUserIdentityOutput{}, errors.New("delete_user_identity: provider is required")
	}
	if err := ctx.Err(); err != nil {
		return DeleteUserIdentityOutput{}, err
	}

	_, err := client.GL().Users.DeleteUserIdentity(input.UserID, input.Provider, gl.WithContext(ctx))
	if err != nil {
		return DeleteUserIdentityOutput{}, toolutil.WrapErrWithStatusHint("delete_user_identity", err, http.StatusForbidden,
			"deleting user identity providers requires admin token; verify user_id and provider name (e.g. 'github', 'google_oauth2', 'ldapmain'); identity must currently be associated")
	}
	return DeleteUserIdentityOutput{
		UserID:   input.UserID,
		Provider: input.Provider,
		Deleted:  true,
	}, nil
}

// Markdown helpers for misc tools.

// FormatUserActivitiesMarkdownString renders user activities as a Markdown string.
func FormatUserActivitiesMarkdownString(o UserActivitiesOutput) string {
	if len(o.Activities) == 0 {
		return toolutil.EmptyMessage("user activities")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "User Activities", len(o.Activities), o.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Username", "Last Activity"))
	for _, a := range o.Activities {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(a.Username),
			toolutil.FormatTime(a.LastActivityOn),
		))
	}
	// The table carries no link, so the footer carries no instruction to keep
	// them.
	toolutil.WriteListFooter(&b, o.Pagination, false, hintUserDetails)
	return b.String()
}

// FormatUserMembershipsMarkdownString renders user memberships as a Markdown string.
// The access level is the name GitLab gives it rather than the bare number a
// reader has to know the scale to read.
func FormatUserMembershipsMarkdownString(o UserMembershipsOutput) string {
	if len(o.Memberships) == 0 {
		return toolutil.EmptyMessage("memberships")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "User Memberships", len(o.Memberships), o.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("Source ID", "Source Name", "Source Type", "Access Level"))
	for _, m := range o.Memberships {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(m.SourceID, 10),
			toolutil.EscapeMdTableCell(m.SourceName),
			toolutil.EscapeMdTableCell(m.SourceType),
			toolutil.EscapeMdTableCell(toolutil.AccessLevelDescription(gl.AccessLevelValue(m.AccessLevel))),
		))
	}
	toolutil.WriteListFooter(&b, o.Pagination, false, hintUserProfile)
	return b.String()
}

// FormatUserRunnerMarkdownString renders a user runner as a Markdown string.
// The token is a value GitLab shows once, so it is written as a secret and the
// card ends with the sentence that says so.
func FormatUserRunnerMarkdownString(o UserRunnerOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "User Runner Created")
	card.Int("ID", o.ID)
	card.Secret("Token", o.Token)
	card.Time("Token Expires At", o.TokenExpiresAt)
	card.End()
	return b.String()
}

// FormatDeleteUserIdentityMarkdownString renders a delete identity result as Markdown.
func FormatDeleteUserIdentityMarkdownString(o DeleteUserIdentityOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "User Identity Deleted")
	card.Int("ID", o.UserID)
	// The provider is the caller's own argument echoed back, not a response
	// field, so nothing in this repository constrains it.
	card.Field("Provider", o.Provider)
	card.Bool("Deleted", o.Deleted)
	card.End()
	return b.String()
}
