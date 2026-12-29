// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package users

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the caller's own account that client-go has no method for
// (lib/api/users.rb and lib/api/user_counts.rb), and the two an
// administrator sends for another user's Support PIN.
const (
	preferencesPath          = "user/preferences"
	statusPath               = "user/status"
	userCountsPath           = "user_counts"
	supportPinPath           = "user/support_pin"
	supportPinForUserFormat  = "users/%d/support_pin"
	supportPinRevokeFormat   = "users/%d/support_pin/revoke"
	supportPinAdminHint      = "reading or revoking another user's Support PIN requires an administrator token"
	supportPinNotFoundHint   = "the user has no Support PIN, or it expired; a PIN lasts seven days after user.support_pin_create makes it"
	opPreferencesGet         = "user_preferences_get"
	opPreferencesUpdate      = "user_preferences_update"
	opUpdateStatus           = "user_update_status"
	opUserCounts             = "user_counts"
	opSupportPinGet          = "user_support_pin_get"
	opSupportPinCreate       = "user_support_pin_create"
	opSupportPinGetForUser   = "user_support_pin_get_for_user"
	opSupportPinRevokeForUsr = "user_support_pin_revoke_for_user"
	opDeletePhoneNumber      = "user_delete_phone_number"
	phoneNumberFormat        = "users/%d/phone_number"
	phoneNumberAdminHint     = "deleting a user's phone number requires a GitLab.com administrator token"
	phoneNumberNotFoundHint  = "GitLab found no user of that ID, or the user has no phone number. Only GitLab.com, from GitLab 19.7 on, keeps one"
)

// Preferences.

// PreferencesGetInput holds the parameters of the preferences read, which
// takes none: GitLab answers the caller's own preferences.
type PreferencesGetInput struct{}

// PreferencesOutput is the caller's preferences, every field
// API::Entities::UserPreferences sends.
type PreferencesOutput struct {
	toolutil.HintableOutput
	ID                             int64    `json:"id"`
	UserID                         int64    `json:"user_id"`
	ViewDiffsFileByFile            bool     `json:"view_diffs_file_by_file"`
	ShowWhitespaceInDiffs          bool     `json:"show_whitespace_in_diffs"`
	PassUserIdentitiesToCIJWT      bool     `json:"pass_user_identities_to_ci_jwt"`
	PolicyAdvancedEditor           bool     `json:"policy_advanced_editor"`
	EmojiSkinTone                  string   `json:"emoji_skin_tone,omitempty"`
	MobilePushWorkingHoursEnabled  bool     `json:"mobile_push_working_hours_enabled"`
	MobilePushWorkingHoursStart    *int64   `json:"mobile_push_working_hours_start,omitempty"`
	MobilePushWorkingHoursEnd      *int64   `json:"mobile_push_working_hours_end,omitempty"`
	MobilePushWorkingDays          []string `json:"mobile_push_working_days,omitempty"`
	MobilePushWorkingHoursTimeZone string   `json:"mobile_push_working_hours_time_zone,omitempty"`
}

// PreferencesUpdateInput holds every preference PUT /user/preferences
// declares. Each is a pointer, or a nil slice, so a preference the caller
// leaves out is not sent and keeps its value; GitLab refuses an update that
// sends none.
type PreferencesUpdateInput struct {
	ViewDiffsFileByFile            *bool    `json:"view_diffs_file_by_file,omitempty"             jsonschema:"If true, the user sees only one file diff per page"`
	ShowWhitespaceInDiffs          *bool    `json:"show_whitespace_in_diffs,omitempty"            jsonschema:"If true, the user sees whitespace changes in diffs"`
	PassUserIdentitiesToCIJWT      *bool    `json:"pass_user_identities_to_ci_jwt,omitempty"      jsonschema:"If true, passes the user's external identities to CI jobs as part of a JSON web token"`
	PolicyAdvancedEditor           *bool    `json:"policy_advanced_editor,omitempty"              build:"ee" jsonschema:"If true, enables the advanced editor of security policies. Needs GitLab Enterprise Edition, which alone has that editor"`
	EmojiSkinTone                  *string  `json:"emoji_skin_tone,omitempty"                     jsonschema:"Default skin tone for emoji that have skin tone variants: default, light, medium_light, medium, medium_dark or dark"`
	MobilePushWorkingHoursEnabled  *bool    `json:"mobile_push_working_hours_enabled,omitempty"   jsonschema:"If true, mobile push notifications are sent only during the working hours. Requires a start, an end that differs from it, a time zone and at least one working day, in the same request or set before"`
	MobilePushWorkingHoursStart    *int64   `json:"mobile_push_working_hours_start,omitempty"     jsonschema:"Start of the working hours as minutes after midnight, 0 to 1439 (540 is 09:00)"`
	MobilePushWorkingHoursEnd      *int64   `json:"mobile_push_working_hours_end,omitempty"       jsonschema:"End of the working hours as minutes after midnight, 0 to 1439. A value before the start means the window crosses midnight"`
	MobilePushWorkingDays          []string `json:"mobile_push_working_days,omitempty"            jsonschema:"Weekdays with working hours, such as monday and tuesday. The list sent replaces the whole set"`
	MobilePushWorkingHoursTimeZone *string  `json:"mobile_push_working_hours_time_zone,omitempty" jsonschema:"IANA time zone the working hours are defined in, such as Europe/Berlin"`
}

// preferencesUpdateBody is [PreferencesUpdateInput] without the schema
// descriptions, the JSON body of the PUT.
type preferencesUpdateBody struct {
	ViewDiffsFileByFile            *bool    `json:"view_diffs_file_by_file,omitempty"`
	ShowWhitespaceInDiffs          *bool    `json:"show_whitespace_in_diffs,omitempty"`
	PassUserIdentitiesToCIJWT      *bool    `json:"pass_user_identities_to_ci_jwt,omitempty"`
	PolicyAdvancedEditor           *bool    `json:"policy_advanced_editor,omitempty"`
	EmojiSkinTone                  *string  `json:"emoji_skin_tone,omitempty"`
	MobilePushWorkingHoursEnabled  *bool    `json:"mobile_push_working_hours_enabled,omitempty"`
	MobilePushWorkingHoursStart    *int64   `json:"mobile_push_working_hours_start,omitempty"`
	MobilePushWorkingHoursEnd      *int64   `json:"mobile_push_working_hours_end,omitempty"`
	MobilePushWorkingDays          []string `json:"mobile_push_working_days,omitzero"`
	MobilePushWorkingHoursTimeZone *string  `json:"mobile_push_working_hours_time_zone,omitempty"`
}

// PreferencesGet reads the caller's preferences (GET /user/preferences).
func PreferencesGet(ctx context.Context, client *gitlabclient.Client, _ PreferencesGetInput) (PreferencesOutput, error) {
	if err := ctx.Err(); err != nil {
		return PreferencesOutput{}, err
	}
	var out PreferencesOutput
	if _, err := accountGet(ctx, client, preferencesPath, nil, &out); err != nil {
		return PreferencesOutput{}, toolutil.WrapErr(opPreferencesGet, err)
	}
	return out, nil
}

// PreferencesUpdate updates the caller's preferences (PUT /user/preferences),
// sending only what the caller gave.
func PreferencesUpdate(ctx context.Context, client *gitlabclient.Client, input PreferencesUpdateInput) (PreferencesOutput, error) {
	if err := ctx.Err(); err != nil {
		return PreferencesOutput{}, err
	}
	body := preferencesUpdateBody(input)
	if !body.sendsAny() {
		return PreferencesOutput{}, toolutil.WrapErrWithMessage(opPreferencesUpdate,
			fmt.Errorf("at least one preference is required: %s", strings.Join(preferenceNames, ", ")))
	}
	var out PreferencesOutput
	if _, err := accountPut(ctx, client, preferencesPath, body, &out); err != nil {
		return PreferencesOutput{}, toolutil.WrapErrWithStatusHint(opPreferencesUpdate, err, http.StatusBadRequest,
			"emoji_skin_tone must be default, light, medium_light, medium, medium_dark or dark; the working hours take minutes 0 to 1439, weekday names in lower case and an IANA time zone, and enabling them needs a start, a different end, a time zone and a working day")
	}
	return out, nil
}

// sendsAny reports whether the body carries at least one preference, which
// the route requires (at_least_one_of in lib/api/users.rb).
func (b preferencesUpdateBody) sendsAny() bool {
	return b.ViewDiffsFileByFile != nil || b.ShowWhitespaceInDiffs != nil || b.PassUserIdentitiesToCIJWT != nil ||
		b.PolicyAdvancedEditor != nil || b.EmojiSkinTone != nil || b.MobilePushWorkingHoursEnabled != nil ||
		b.MobilePushWorkingHoursStart != nil || b.MobilePushWorkingHoursEnd != nil || b.MobilePushWorkingDays != nil ||
		b.MobilePushWorkingHoursTimeZone != nil
}

// preferenceNames are the preferences an update may send, in the order the
// route declares them, which the refusal of an empty update lists.
var preferenceNames = []string{
	"view_diffs_file_by_file", "show_whitespace_in_diffs", "pass_user_identities_to_ci_jwt",
	"policy_advanced_editor", "emoji_skin_tone", "mobile_push_working_hours_enabled",
	"mobile_push_working_hours_start", "mobile_push_working_hours_end", "mobile_push_working_days",
	"mobile_push_working_hours_time_zone",
}

// Status update.

// UpdateStatusInput holds what PATCH /user/status declares. Unlike
// user.set_status, whose PUT replaces the whole status, the PATCH changes
// only the fields it sends, so each is a pointer and a field left out is
// not sent. GitLab keeps the message and the clear time a PATCH leaves out,
// but not the emoji nor the availability: Users::SetStatusService sets
// speech_balloon and not_set whenever the params carry none, so a PATCH
// that leaves either out replaces what the status had.
type UpdateStatusInput struct {
	Emoji            *string `json:"emoji,omitempty"              jsonschema:"Name of the emoji to use as the status, such as coffee. Left out, GitLab sets speech_balloon rather than keeping the emoji the status had, so send it again to keep it"`
	Message          *string `json:"message,omitempty"            jsonschema:"Status message of at most 100 characters, which may contain emoji codes. Left out, the message stays as it is, and an empty string removes it"`
	Availability     *string `json:"availability,omitempty"       jsonschema:"Availability: busy or not_set. Left out, GitLab sets not_set rather than keeping the availability the status had"`
	ClearStatusAfter *string `json:"clear_status_after,omitempty" jsonschema:"Time after which the status clears itself: 30_minutes, 3_hours, 8_hours, 1_day, 3_days, 7_days or 30_days"`
}

// updateStatusBody is [UpdateStatusInput] without the schema descriptions.
type updateStatusBody struct {
	Emoji            *string `json:"emoji,omitempty"`
	Message          *string `json:"message,omitempty"`
	Availability     *string `json:"availability,omitempty"`
	ClearStatusAfter *string `json:"clear_status_after,omitempty"`
}

// statusAnswer is API::Entities::UserStatus as the PATCH answers it.
type statusAnswer struct {
	Emoji         string `json:"emoji"`
	Message       string `json:"message"`
	Availability  string `json:"availability"`
	MessageHTML   string `json:"message_html"`
	ClearStatusAt string `json:"clear_status_at"`
}

// UpdateStatus changes the fields of the caller's status it is given (PATCH
// /user/status) and leaves the rest as they are.
func UpdateStatus(ctx context.Context, client *gitlabclient.Client, input UpdateStatusInput) (StatusOutput, error) {
	if err := ctx.Err(); err != nil {
		return StatusOutput{}, err
	}
	var answer statusAnswer
	if _, err := accountPatch(ctx, client, statusPath, updateStatusBody(input), &answer); err != nil {
		return StatusOutput{}, toolutil.WrapErrWithStatusHint(opUpdateStatus, err, http.StatusBadRequest,
			"emoji must be a valid name such as coffee without colons, the message at most 100 characters, availability busy or not_set, and clear_status_after one of 30_minutes, 3_hours, 8_hours, 1_day, 3_days, 7_days or 30_days")
	}
	return StatusOutput{
		Emoji: answer.Emoji, Message: answer.Message, Availability: answer.Availability,
		MessageHTML: answer.MessageHTML, ClearStatusAt: answer.ClearStatusAt,
	}, nil
}

// Counts.

// CountsInput holds the parameters of the counts read, which takes none.
type CountsInput struct{}

// CountsOutput is the caller's counts, API::Entities::UserCounts: open
// merge requests assigned to the caller, open issues assigned, every merge
// request assigned, open merge requests whose review the caller was asked
// for, and pending to-do items.
type CountsOutput struct {
	toolutil.HintableOutput
	MergeRequests                int64 `json:"merge_requests"`
	AssignedIssues               int64 `json:"assigned_issues"`
	AssignedMergeRequests        int64 `json:"assigned_merge_requests"`
	ReviewRequestedMergeRequests int64 `json:"review_requested_merge_requests"`
	Todos                        int64 `json:"todos"`
}

// Counts reads the caller's counts (GET /user_counts).
func Counts(ctx context.Context, client *gitlabclient.Client, _ CountsInput) (CountsOutput, error) {
	if err := ctx.Err(); err != nil {
		return CountsOutput{}, err
	}
	var out CountsOutput
	if _, err := accountGet(ctx, client, userCountsPath, nil, &out); err != nil {
		return CountsOutput{}, toolutil.WrapErr(opUserCounts, err)
	}
	return out, nil
}

// Support PIN.

// SupportPinInput holds the parameters of the caller's Support PIN read and
// create, which take none.
type SupportPinInput struct{}

// SupportPinForUserInput names the user whose Support PIN an administrator
// reads or revokes.
type SupportPinForUserInput struct {
	UserID int64 `json:"user_id" jsonschema:"ID of the user,required"`
}

// SupportPinOutput is a Support PIN, API::Entities::UserSupportPin: the PIN
// GitLab Support asks for to identify the user, and when it expires.
type SupportPinOutput struct {
	toolutil.HintableOutput
	UserID    int64  `json:"user_id,omitempty"`
	Pin       string `json:"pin"`
	ExpiresAt string `json:"expires_at,omitempty"`
}

// SupportPinRevokeOutput is the result of an administrator's revoke, which
// GitLab answers 202 with no body.
type SupportPinRevokeOutput struct {
	toolutil.HintableOutput
	UserID  int64 `json:"user_id"`
	Revoked bool  `json:"revoked"`
}

// SupportPinGet reads the caller's Support PIN (GET /user/support_pin).
func SupportPinGet(ctx context.Context, client *gitlabclient.Client, _ SupportPinInput) (SupportPinOutput, error) {
	if err := ctx.Err(); err != nil {
		return SupportPinOutput{}, err
	}
	var out SupportPinOutput
	if _, err := accountGet(ctx, client, supportPinPath, nil, &out); err != nil {
		return SupportPinOutput{}, toolutil.WrapErrWithStatusHint(opSupportPinGet, err, http.StatusNotFound,
			"you have no Support PIN, or it expired; user.support_pin_create makes one that lasts seven days")
	}
	return out, nil
}

// SupportPinCreate creates a Support PIN for the caller (POST
// /user/support_pin), replacing one it had.
func SupportPinCreate(ctx context.Context, client *gitlabclient.Client, _ SupportPinInput) (SupportPinOutput, error) {
	if err := ctx.Err(); err != nil {
		return SupportPinOutput{}, err
	}
	var out SupportPinOutput
	if _, err := accountPost(ctx, client, supportPinPath, nil, &out); err != nil {
		return SupportPinOutput{}, toolutil.WrapErrWithMessage(opSupportPinCreate, err)
	}
	return out, nil
}

// SupportPinGetForUser reads a user's Support PIN as an administrator (GET
// /users/:id/support_pin).
func SupportPinGetForUser(ctx context.Context, client *gitlabclient.Client, input SupportPinForUserInput) (SupportPinOutput, error) {
	if err := ctx.Err(); err != nil {
		return SupportPinOutput{}, err
	}
	if input.UserID <= 0 {
		return SupportPinOutput{}, toolutil.ErrRequiredInt64(opSupportPinGetForUser, "user_id")
	}
	var out SupportPinOutput
	if _, err := accountGet(ctx, client, fmt.Sprintf(supportPinForUserFormat, input.UserID), nil, &out); err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return SupportPinOutput{}, toolutil.WrapErrWithHint(opSupportPinGetForUser, err, supportPinAdminHint)
		}
		return SupportPinOutput{}, toolutil.WrapErrWithStatusHint(opSupportPinGetForUser, err, http.StatusNotFound, supportPinNotFoundHint)
	}
	out.UserID = input.UserID
	return out, nil
}

// SupportPinRevokeForUser revokes a user's Support PIN as an administrator
// (POST /users/:id/support_pin/revoke), expiring it at once.
func SupportPinRevokeForUser(ctx context.Context, client *gitlabclient.Client, input SupportPinForUserInput) (SupportPinRevokeOutput, error) {
	if err := ctx.Err(); err != nil {
		return SupportPinRevokeOutput{}, err
	}
	if input.UserID <= 0 {
		return SupportPinRevokeOutput{}, toolutil.ErrRequiredInt64(opSupportPinRevokeForUsr, "user_id")
	}
	if _, err := accountPost(ctx, client, fmt.Sprintf(supportPinRevokeFormat, input.UserID), nil, nil); err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return SupportPinRevokeOutput{}, toolutil.WrapErrWithHint(opSupportPinRevokeForUsr, err, supportPinAdminHint)
		}
		return SupportPinRevokeOutput{}, toolutil.WrapErrWithStatusHint(opSupportPinRevokeForUsr, err, http.StatusNotFound, supportPinNotFoundHint)
	}
	return SupportPinRevokeOutput{UserID: input.UserID, Revoked: true}, nil
}

// DeletePhoneNumberInput names the user whose phone number is deleted.
type DeletePhoneNumberInput struct {
	UserID int64 `json:"user_id" jsonschema:"User ID,required"`
}

// DeletePhoneNumberOutput is the result of the deletion, which GitLab answers
// 204 with no body.
type DeletePhoneNumberOutput struct {
	toolutil.HintableOutput
	UserID  int64 `json:"user_id"`
	Deleted bool  `json:"deleted"`
}

// DeletePhoneNumber deletes the phone number a user gave for identity
// verification (DELETE /users/:id/phone_number), as a GitLab.com
// administrator.
func DeletePhoneNumber(ctx context.Context, client *gitlabclient.Client, input DeletePhoneNumberInput) (DeletePhoneNumberOutput, error) {
	if err := ctx.Err(); err != nil {
		return DeletePhoneNumberOutput{}, err
	}
	if input.UserID <= 0 {
		return DeletePhoneNumberOutput{}, toolutil.ErrRequiredInt64(opDeletePhoneNumber, "user_id")
	}
	if _, err := accountDelete(ctx, client, fmt.Sprintf(phoneNumberFormat, input.UserID), nil, nil); err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return DeletePhoneNumberOutput{}, toolutil.WrapErrWithHint(opDeletePhoneNumber, err, phoneNumberAdminHint)
		}
		return DeletePhoneNumberOutput{}, toolutil.WrapErrWithStatusHint(opDeletePhoneNumber, err, http.StatusNotFound, phoneNumberNotFoundHint)
	}
	return DeletePhoneNumberOutput{UserID: input.UserID, Deleted: true}, nil
}

// Markdown.

// FormatPreferencesMarkdownString renders the caller's preferences as a card.
func FormatPreferencesMarkdownString(o PreferencesOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "User Preferences")
	card.Bool("View diffs file by file", o.ViewDiffsFileByFile)
	card.Bool("Show whitespace in diffs", o.ShowWhitespaceInDiffs)
	card.Bool("Pass identities to CI JWT", o.PassUserIdentitiesToCIJWT)
	card.Bool("Policy advanced editor", o.PolicyAdvancedEditor)
	card.Field("Emoji skin tone", o.EmojiSkinTone)
	card.Bool("Mobile push working hours", o.MobilePushWorkingHoursEnabled)
	if o.MobilePushWorkingHoursStart != nil && o.MobilePushWorkingHoursEnd != nil {
		card.Field("Working hours", minutesClock(*o.MobilePushWorkingHoursStart)+" to "+minutesClock(*o.MobilePushWorkingHoursEnd))
	}
	card.Field("Working days", strings.Join(o.MobilePushWorkingDays, ", "))
	card.Field("Time zone", o.MobilePushWorkingHoursTimeZone)
	card.End(toolutil.HintAction(actionUserPreferencesUpdate, "change a preference"))
	return b.String()
}

// minutesClock renders minutes after midnight as a 24-hour clock time.
func minutesClock(minutes int64) string {
	return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60)
}

// FormatCountsMarkdownString renders the caller's counts as a card.
func FormatCountsMarkdownString(o CountsOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "User Counts")
	card.Count("Open assigned merge requests", o.MergeRequests)
	card.Count("Assigned merge requests", o.AssignedMergeRequests)
	card.Count("Review requests", o.ReviewRequestedMergeRequests)
	card.Count("Open assigned issues", o.AssignedIssues)
	card.Count("Pending to-do items", o.Todos)
	card.End(toolutil.HintAction("user.todo_list", "read the pending to-do items"))
	return b.String()
}

// labelUserID labels the user a Support PIN or phone number card is about.
const labelUserID = "User ID"

// FormatSupportPinMarkdownString renders a Support PIN as a card.
func FormatSupportPinMarkdownString(o SupportPinOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "Support PIN")
	if o.UserID != 0 {
		card.Int(labelUserID, o.UserID)
	}
	// The PIN can be read again until it expires, so it is a code to copy
	// rather than a secret shown once.
	card.Code("PIN", o.Pin)
	card.Time("Expires", o.ExpiresAt)
	card.End()
	return b.String()
}

// FormatSupportPinRevokeMarkdownString renders the revoke of a Support PIN.
func FormatSupportPinRevokeMarkdownString(o SupportPinRevokeOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "Support PIN Revoked")
	card.Int(labelUserID, o.UserID)
	card.Bool("Revoked", o.Revoked)
	card.End()
	return b.String()
}

// FormatDeletePhoneNumberMarkdown renders the deletion of a phone number.
func FormatDeletePhoneNumberMarkdown(o DeletePhoneNumberOutput) string {
	var b strings.Builder
	card := toolutil.NewCard(&b, "Phone Number Deleted")
	card.Int(labelUserID, o.UserID)
	card.Bool("Deleted", o.Deleted)
	card.End()
	return b.String()
}
