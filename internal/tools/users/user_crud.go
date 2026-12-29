// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package users

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// createUserForbiddenHint is the hint returned when CreateUser fails with 403.
// The string mentions password policy as part of GitLab's documented user-creation
// requirements; it is operator guidance, not a credential. The trailing NOSONAR
// suppresses go:S2068 (hard-coded credential heuristic).
const createUserForbiddenHint = "creating users requires admin token; email and username must be unique; password must meet instance complexity policy or use reset_password=true; required fields: email, name, username" // NOSONAR

// deleteUserSoleOwnerHint is the hint returned when DeleteUser fails with 409,
// which GitLab answers for a user who is the sole owner of a group unless the
// call sends hard_delete. It puts the way that keeps the groups first and says
// what hard_delete costs, so it is not read as the plain fix.
const deleteUserSoleOwnerHint = "the user is the sole owner of at least one group; give each such group another owner, then retry." +
	" hard_delete=true deletes those groups with their projects, and everything the user contributed, for good, so send it only when the user asked for exactly that"

// CreateInput holds parameters for creating a new GitLab user (admin only).
//
// There is deliberately no skype field, though client-go's CreateUserOptions
// and ModifyUserOptions still carry one. GitLab ignores the users.skype column
// since 18.4 (app/models/user.rb) and neither POST /users nor PUT /users/:id
// declares the parameter, so Grape drops the key before anything reads it: a
// caller who set it was answered with a user carrying no Skype account at all.
// Nor is there a job_title field, for the same reason: lib/api/users.rb
// declares no such parameter on either route, though the user entity sends
// the stored job title, and client-go v3.18.0 deprecated both options as ones
// GitLab ignores.
type CreateInput struct {
	Email                          string `json:"email" jsonschema:"The user email address,required"`
	Name                           string `json:"name" jsonschema:"The user display name,required"`
	Username                       string `json:"username" jsonschema:"The username,required"`
	Password                       string `json:"password,omitempty" jsonschema:"The user password (required unless reset_password or force_random_password is set)" secret:"true"`
	ResetPassword                  *bool  `json:"reset_password,omitempty" jsonschema:"Send a password reset email instead of setting password"`
	ForceRandomPassword            *bool  `json:"force_random_password,omitempty" jsonschema:"Set a random password instead of requiring one"`
	SkipConfirmation               *bool  `json:"skip_confirmation,omitempty" jsonschema:"Skip confirmation email and activate user immediately"`
	Admin                          *bool  `json:"admin,omitempty" jsonschema:"Grant admin privileges"`
	Auditor                        *bool  `json:"auditor,omitempty" tier:"premium" jsonschema:"Grant auditor privileges (Premium/Ultimate)"`
	External                       *bool  `json:"external,omitempty" jsonschema:"Mark user as external"`
	CanCreateGroup                 *bool  `json:"can_create_group,omitempty" jsonschema:"Allow the user to create groups"`
	PrivateProfile                 *bool  `json:"private_profile,omitempty" jsonschema:"Make the user's profile private"`
	ViewDiffsFileByFile            *bool  `json:"view_diffs_file_by_file,omitempty" jsonschema:"Show whitespace changes in diffs file by file"`
	Bio                            string `json:"bio,omitempty" jsonschema:"User bio text"`
	Location                       string `json:"location,omitempty" jsonschema:"User location"`
	Organization                   string `json:"organization,omitempty" jsonschema:"User organization"`
	Pronouns                       string `json:"pronouns,omitempty" jsonschema:"User pronouns"`
	CommitEmail                    string `json:"commit_email,omitempty" jsonschema:"Email used for commits"`
	PublicEmail                    string `json:"public_email,omitempty" jsonschema:"Publicly visible email address"`
	WebsiteURL                     string `json:"website_url,omitempty" jsonschema:"User website URL"`
	Linkedin                       string `json:"linkedin,omitempty" jsonschema:"LinkedIn account"`
	Twitter                        string `json:"twitter,omitempty" jsonschema:"Twitter/X account"`
	Discord                        string `json:"discord,omitempty" jsonschema:"Discord account"`
	Github                         string `json:"github,omitempty" jsonschema:"GitHub account"`
	Provider                       string `json:"provider,omitempty" jsonschema:"External provider name (use with extern_uid)"`
	ExternUID                      string `json:"extern_uid,omitempty" jsonschema:"External UID for the provider"`
	GroupIDForSAML                 *int64 `json:"group_id_for_saml,omitempty" tier:"premium" jsonschema:"ID of the group whose SAML provider the identity in provider and extern_uid belongs to (Premium/Ultimate)"`
	ProjectsLimit                  *int64 `json:"projects_limit,omitempty" jsonschema:"Maximum number of projects the user can create"`
	ThemeID                        *int64 `json:"theme_id,omitempty" jsonschema:"GitLab theme ID for the user's UI"`
	ColorSchemeID                  *int64 `json:"color_scheme_id,omitempty" jsonschema:"Syntax-highlighting color scheme ID"`
	SharedRunnersMinutesLimit      *int64 `json:"shared_runners_minutes_limit,omitempty" tier:"premium" jsonschema:"Shared runners minutes limit (admin, Premium/Ultimate)"`
	ExtraSharedRunnersMinutesLimit *int64 `json:"extra_shared_runners_minutes_limit,omitempty" tier:"premium" jsonschema:"Extra shared runners minutes (admin, Premium/Ultimate)"`
	Note                           string `json:"note,omitempty" jsonschema:"Admin note about the user"`

	// Avatar is uploaded with the create, which GitLab takes only as a
	// multipart form.
	Avatar *AvatarInput `json:"avatar,omitempty" jsonschema:"Avatar image to upload for the user, from a local file or base64 content"`
}

// AvatarInput is an image a user create or modify uploads as the user's
// avatar, as [gl.UserAvatar] carries it: the file name GitLab reads the
// image type from, and the content, from a local file or as base64.
type AvatarInput struct {
	Filename      string `json:"filename" jsonschema:"Avatar file name such as avatar.png, whose extension GitLab reads the image type from,required"`
	FilePath      string `json:"file_path,omitempty" jsonschema:"Absolute path to a local image file on the MCP server filesystem. Alternative to content_base64 for files too large to base64-encode. Only one of file_path or content_base64 should be provided."`
	ContentBase64 string `json:"content_base64,omitempty" jsonschema:"Base64-encoded image content. Only one of file_path or content_base64 should be provided."`
}

// openAvatar opens the image an avatar input names, nil for no avatar, with
// the function that releases it.
func openAvatar(op string, in *AvatarInput) (*gl.UserAvatar, func(), error) {
	if in == nil {
		return nil, func() { /* no avatar: nothing to release */ }, nil
	}
	if in.Filename == "" {
		return nil, nil, fmt.Errorf("%s: avatar.filename is required with an avatar, since GitLab reads the image type from its extension", op)
	}
	reader, _, release, err := toolutil.OpenFileOrBase64Source(op+" avatar", in.FilePath, in.ContentBase64)
	if err != nil {
		return nil, nil, err
	}
	return &gl.UserAvatar{Filename: in.Filename, Image: reader}, release, nil
}

// Create creates a new GitLab user (admin only).
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if input.Email == "" {
		return Output{}, errors.New("create_user: email is required")
	}
	if input.Name == "" {
		return Output{}, errors.New("create_user: name is required")
	}
	if input.Username == "" {
		return Output{}, errors.New("create_user: username is required")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}

	opts := buildCreateUserOptions(input)
	avatar, release, err := openAvatar("create_user", input.Avatar)
	if err != nil {
		return Output{}, err
	}
	defer release()
	opts.Avatar = avatar

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	u, _, err := client.GL().Users.CreateUser(opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("create_user", err, http.StatusForbidden,
			createUserForbiddenHint)
	}
	return userOutput("create_user", u, captured)
}

// ModifyInput holds parameters for modifying an existing GitLab user (admin only).
type ModifyInput struct {
	UserID              int64   `json:"user_id" jsonschema:"The ID of the user to modify,required"`
	Email               string  `json:"email,omitempty" jsonschema:"New email address"`
	Name                string  `json:"name,omitempty" jsonschema:"New display name"`
	Username            string  `json:"username,omitempty" jsonschema:"New username"`
	Password            string  `json:"password,omitempty" jsonschema:"New password" secret:"true"`
	Admin               *bool   `json:"admin,omitempty" jsonschema:"Grant or revoke admin privileges"`
	Auditor             *bool   `json:"auditor,omitempty" tier:"premium" jsonschema:"Grant or revoke auditor privileges (Premium/Ultimate)"`
	External            *bool   `json:"external,omitempty" jsonschema:"Mark or unmark as external"`
	SkipReconfirmation  *bool   `json:"skip_reconfirmation,omitempty" jsonschema:"Skip reconfirmation on email change"`
	Bio                 *string `json:"bio,omitempty" jsonschema:"New bio text. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Location            *string `json:"location,omitempty" jsonschema:"New location. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Organization        *string `json:"organization,omitempty" jsonschema:"New organization. Pass an empty string to remove it. Omit the field to leave it untouched"`
	ProjectsLimit       *int64  `json:"projects_limit,omitempty" jsonschema:"New maximum projects limit"`
	Note                *string `json:"note,omitempty" jsonschema:"New admin note. Pass an empty string to remove it. Omit the field to leave it untouched"`
	PrivateProfile      *bool   `json:"private_profile,omitempty" jsonschema:"Set profile as private"`
	CanCreateGroup      *bool   `json:"can_create_group,omitempty" jsonschema:"Allow user to create groups"`
	ViewDiffsFileByFile *bool   `json:"view_diffs_file_by_file,omitempty" jsonschema:"Show whitespace changes in diffs file by file"`
	CommitEmail         *string `json:"commit_email,omitempty" jsonschema:"Email used for commits. Pass an empty string to remove it, so commits use the primary email, which GitLab then reports as the commit email. Omit the field to leave it untouched"`
	PublicEmail         *string `json:"public_email,omitempty" jsonschema:"Publicly visible email address. Pass an empty string to remove it. Omit the field to leave it untouched"`
	WebsiteURL          *string `json:"website_url,omitempty" jsonschema:"User website URL. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Linkedin            *string `json:"linkedin,omitempty" jsonschema:"LinkedIn account. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Twitter             *string `json:"twitter,omitempty" jsonschema:"Twitter/X account. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Provider            string  `json:"provider,omitempty" jsonschema:"External provider name (use with extern_uid)"`
	ExternUID           string  `json:"extern_uid,omitempty" jsonschema:"External UID for the provider"`
	ThemeID             *int64  `json:"theme_id,omitempty" jsonschema:"GitLab theme ID for the user's UI"`

	// The fields below are the ones client-go's ModifyUserOptions does not
	// model, sent by [ModifyInput.unmodeled].
	Pronouns                       *string `json:"pronouns,omitempty" jsonschema:"User pronouns, at most 50 characters. Pass an empty string to remove them. Omit the field to leave them untouched"`
	Discord                        *string `json:"discord,omitempty" jsonschema:"Discord user ID, 17 to 20 digits. GitLab refuses a Discord username. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Github                         *string `json:"github,omitempty" jsonschema:"GitHub username. Pass an empty string to remove it. Omit the field to leave it untouched"`
	ColorSchemeID                  *int64  `json:"color_scheme_id,omitempty" jsonschema:"Syntax highlighting color scheme of the file viewer: 1 (Light), 2 (Dark), 3 (Solarized Light), 4 (Solarized Dark), 5 (Monokai), 6 (None) or 7 (Dracula)"`
	PolicyAdvancedEditor           *bool   `json:"policy_advanced_editor,omitempty" build:"ee" jsonschema:"Whether the user edits security policies in the advanced editor. Needs GitLab Enterprise Edition"`
	SharedRunnersMinutesLimit      *int64  `json:"shared_runners_minutes_limit,omitempty" tier:"premium" jsonschema:"Compute minutes the user's personal namespace may use a month: 0 is unlimited and a greater value is the limit. It replaces the limit inherited from the instance, and this action cannot return the user to inheriting it (Premium/Ultimate)"`
	ExtraSharedRunnersMinutesLimit *int64  `json:"extra_shared_runners_minutes_limit,omitempty" tier:"premium" jsonschema:"Extra compute minutes for the user's personal namespace, used once the monthly ones run out (Premium/Ultimate)"`
	GroupIDForSAML                 *int64  `json:"group_id_for_saml,omitempty" tier:"premium" jsonschema:"ID of the group whose SAML provider the identity in provider and extern_uid belongs to. Send it with both, with provider group_saml. GitLab saves no identity and reports no error for a group without a SAML provider, so read the user's identities back afterwards (Premium/Ultimate)"`

	// Avatar is uploaded with the change, which GitLab takes only as a
	// multipart form.
	Avatar *AvatarInput `json:"avatar,omitempty" jsonschema:"New avatar image to upload for the user, from a local file or base64 content"`
	// There is deliberately no locked field. GitLab's PUT /users/:id declares
	// no locked parameter and the instance publishes no lock or unlock route
	// at all, so the one this input used to offer reached neither the SDK
	// options nor the wire: a caller who set it was answered with a user whose
	// lock state had not moved.
	//
	// Nor is there a skype or a job_title field, for the reason CreateInput
	// gives.

	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms replacing what the account signs in or is recovered with: its password, its email address or its external identity. Pass true only after the user approves that. Only required when the call sends password, email, provider or extern_uid. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// Modify modifies an existing GitLab user (admin only). An edit that
// replaces the password, the email address or the external identity is
// confirmed first, as [confirmAccessReplaced] describes.
func Modify(ctx context.Context, client *gitlabclient.Client, input ModifyInput) (Output, error) {
	if input.UserID == 0 {
		return Output{}, errors.New("modify_user: user_id is required")
	}
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.GroupIDForSAML != nil {
		// GitLab answers the edit as made and saves no identity for a group it
		// does not find (ee/app/services/ee/users/update_service.rb).
		if *input.GroupIDForSAML <= 0 {
			return Output{}, fmt.Errorf("modify_user: no group has the ID %d, and GitLab would save no identity for it without saying so; send the ID of the group whose SAML provider the identity belongs to, or leave group_id_for_saml out", *input.GroupIDForSAML)
		}
		if input.Provider == "" || input.ExternUID == "" {
			return Output{}, errors.New("modify_user: group_id_for_saml needs provider and extern_uid with it, since it only says which group's SAML provider that identity belongs to; send all three, with provider group_saml, or leave group_id_for_saml out")
		}
	}
	if err := confirmAccessReplaced(ctx, input); err != nil {
		return Output{}, err
	}

	opts := buildModifyUserOptions(input)
	avatar, release, err := openAvatar("modify_user", input.Avatar)
	if err != nil {
		return Output{}, err
	}
	defer release()
	opts.Avatar = avatar

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	u, _, err := client.GL().Users.ModifyUser(input.UserID, opts, gl.WithContext(ctx), toolutil.SendUnmodeledParams(input.unmodeled()))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("modify_user", err, http.StatusForbidden,
			"modifying users requires admin token; verify user_id with user.get; email/username changes must remain unique")
	}
	return userOutput("modify_user", u, captured)
}

// unmodeled is what the edit sends of the settings client-go's
// ModifyUserOptions has no field for. An omitted one is a nil pointer and is
// not sent, so an edit that names none of them is the request it always was.
func (in ModifyInput) unmodeled() toolutil.UnmodeledParams {
	return toolutil.UnmodeledParams{
		"pronouns":                           in.Pronouns,
		"discord":                            in.Discord,
		"github":                             in.Github,
		"color_scheme_id":                    in.ColorSchemeID,
		"policy_advanced_editor":             in.PolicyAdvancedEditor,
		"shared_runners_minutes_limit":       in.SharedRunnersMinutesLimit,
		"extra_shared_runners_minutes_limit": in.ExtraSharedRunnersMinutesLimit,
		"group_id_for_saml":                  in.GroupIDForSAML,
	}
}

// DeleteInput holds parameters for deleting a GitLab user (admin only).
type DeleteInput struct {
	UserID     int64 `json:"user_id" jsonschema:"The ID of the user to delete,required"`
	HardDelete *bool `json:"hard_delete,omitempty" jsonschema:"Also delete what the user contributed (issues, merge requests, comments and the rest) and every group they alone own with its projects. None of it can be restored. Set it only when the user asked for that and approved it. When omitted or false, GitLab moves the contributions to its ghost user and refuses to delete the sole owner of a group"`
}

// DeleteOutput represents the result of deleting a user.
type DeleteOutput struct {
	UserID  int64 `json:"user_id"`
	Deleted bool  `json:"deleted"`
}

// Delete deletes a GitLab user (admin only). GitLab answers once the deletion
// is scheduled and carries it out in the background. A call with hard_delete
// is confirmed in words of its own, as [confirmHardDelete] describes.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) (DeleteOutput, error) {
	if input.UserID == 0 {
		return DeleteOutput{}, errors.New("delete_user: user_id is required")
	}
	if err := ctx.Err(); err != nil {
		return DeleteOutput{}, err
	}

	if err := confirmHardDelete(ctx, input); err != nil {
		return DeleteOutput{}, err
	}

	_, err := client.GL().Users.DeleteUser(input.UserID, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"hard_delete": input.HardDelete}))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusConflict) {
			return DeleteOutput{}, toolutil.WrapErrWithHint("delete_user", err, deleteUserSoleOwnerHint)
		}
		return DeleteOutput{}, toolutil.WrapErrWithStatusHint("delete_user", err, http.StatusForbidden,
			"deleting users requires an administrator token")
	}
	return DeleteOutput{UserID: input.UserID, Deleted: true}, nil
}

// strPtr returns a pointer to v when v is non-empty, else nil. It keeps the
// option builders flat by collapsing the empty-string guard into one call.
func strPtr(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// intPtr converts an optional *int64 input to the *int the client-go user
// options expect. It returns nil when the input is nil.
func intPtr(v *int64) *int {
	if v == nil {
		return nil
	}
	i := int(*v)
	return &i
}

// buildCreateUserOptions maps a CreateInput onto the client-go CreateUserOptions.
// All optional fields use omitempty pointers, so nil values are simply omitted
// from the request.
func buildCreateUserOptions(input CreateInput) *gl.CreateUserOptions {
	return &gl.CreateUserOptions{
		Email:                          new(input.Email),
		Name:                           new(input.Name),
		Username:                       new(input.Username),
		Password:                       strPtr(input.Password),
		ResetPassword:                  input.ResetPassword,
		ForceRandomPassword:            input.ForceRandomPassword,
		SkipConfirmation:               input.SkipConfirmation,
		Admin:                          input.Admin,
		Auditor:                        input.Auditor,
		External:                       input.External,
		CanCreateGroup:                 input.CanCreateGroup,
		PrivateProfile:                 input.PrivateProfile,
		ViewDiffsFileByFile:            input.ViewDiffsFileByFile,
		Bio:                            strPtr(input.Bio),
		Location:                       strPtr(input.Location),
		Organization:                   strPtr(input.Organization),
		Pronouns:                       strPtr(input.Pronouns),
		CommitEmail:                    strPtr(input.CommitEmail),
		PublicEmail:                    strPtr(input.PublicEmail),
		WebsiteURL:                     strPtr(input.WebsiteURL),
		Linkedin:                       strPtr(input.Linkedin),
		Twitter:                        strPtr(input.Twitter),
		Discord:                        strPtr(input.Discord),
		Github:                         strPtr(input.Github),
		Provider:                       strPtr(input.Provider),
		ExternUID:                      strPtr(input.ExternUID),
		Note:                           strPtr(input.Note),
		ProjectsLimit:                  input.ProjectsLimit,
		ThemeID:                        input.ThemeID,
		ColorSchemeID:                  intPtr(input.ColorSchemeID),
		GroupIDForSAML:                 intPtr(input.GroupIDForSAML),
		SharedRunnersMinutesLimit:      intPtr(input.SharedRunnersMinutesLimit),
		ExtraSharedRunnersMinutesLimit: intPtr(input.ExtraSharedRunnersMinutesLimit),
	}
}

// buildModifyUserOptions maps a ModifyInput onto the client-go ModifyUserOptions.
// All optional fields use omitempty pointers, so nil values are simply omitted
// from the request.
func buildModifyUserOptions(input ModifyInput) *gl.ModifyUserOptions {
	return &gl.ModifyUserOptions{
		Email:              strPtr(input.Email),
		Name:               strPtr(input.Name),
		Username:           strPtr(input.Username),
		Password:           strPtr(input.Password),
		Admin:              input.Admin,
		Auditor:            input.Auditor,
		External:           input.External,
		SkipReconfirmation: input.SkipReconfirmation,
		// The profile texts go through as given: an empty one is the caller
		// removing it (issue 1306), which the users route's own description
		// of organization says ("Empty string or nil clears the field") and
		// GitLab stores for the location, note, emails and accounts
		// (measured on 19.5.0-ee).
		Bio:                 input.Bio,
		Location:            input.Location,
		Organization:        input.Organization,
		ProjectsLimit:       input.ProjectsLimit,
		Note:                input.Note,
		PrivateProfile:      input.PrivateProfile,
		CanCreateGroup:      input.CanCreateGroup,
		ViewDiffsFileByFile: input.ViewDiffsFileByFile,
		CommitEmail:         input.CommitEmail,
		PublicEmail:         input.PublicEmail,
		WebsiteURL:          input.WebsiteURL,
		Linkedin:            input.Linkedin,
		Twitter:             input.Twitter,
		Provider:            strPtr(input.Provider),
		ExternUID:           strPtr(input.ExternUID),
		ThemeID:             input.ThemeID,
	}
}
