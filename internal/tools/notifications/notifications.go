// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package notifications

import (
	"context"
	"net/http"
	"slices"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Input types.

// GetGlobalInput is the input for getting global notification settings.
type GetGlobalInput struct{}

// GetProjectInput is the input for getting project notification settings.
type GetProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// GetGroupInput is the input for getting group notification settings.
type GetGroupInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
}

// eventFields holds the notification event boolean flags all three update
// inputs share. new_epic, which a project's settings do not take, is
// [epicEvent], and approver, which a group's do not, is [approverEvent].
//
// The Level description names no values on purpose: the account-wide settings
// accept one level fewer than a project's or a group's, and one embedded struct
// cannot say two things. Each of the three update specs overrides this
// description and the enum beside it with the list its own scope accepts (see
// levelSchemaOverrides in action_specs.go), so what a model reads is always the
// scope's own list rather than this fallback.
type eventFields struct {
	Level                     string `json:"level,omitempty" jsonschema:"Notification level, one of the values this action's enum publishes"`
	CloseIssue                *bool  `json:"close_issue,omitempty" jsonschema:"Notify on issue close"`
	CloseMergeRequest         *bool  `json:"close_merge_request,omitempty" jsonschema:"Notify on MR close"`
	FailedPipeline            *bool  `json:"failed_pipeline,omitempty" jsonschema:"Notify on pipeline failure"`
	FixedPipeline             *bool  `json:"fixed_pipeline,omitempty" jsonschema:"Notify on pipeline fix"`
	IssueDue                  *bool  `json:"issue_due,omitempty" jsonschema:"Notify on issue due date"`
	MergeMergeRequest         *bool  `json:"merge_merge_request,omitempty" jsonschema:"Notify on MR merge"`
	MergeWhenPipelineSucceeds *bool  `json:"merge_when_pipeline_succeeds,omitempty" jsonschema:"Notify on merge when pipeline succeeds"`
	MovedProject              *bool  `json:"moved_project,omitempty" jsonschema:"Notify on project move"`
	NewIssue                  *bool  `json:"new_issue,omitempty" jsonschema:"Notify on new issue"`
	NewMergeRequest           *bool  `json:"new_merge_request,omitempty" jsonschema:"Notify on new MR"`
	NewNote                   *bool  `json:"new_note,omitempty" jsonschema:"Notify on new note"`
	PushToMergeRequest        *bool  `json:"push_to_merge_request,omitempty" jsonschema:"Notify on push to MR"`
	ReassignIssue             *bool  `json:"reassign_issue,omitempty" jsonschema:"Notify on issue reassign"`
	ReassignMergeRequest      *bool  `json:"reassign_merge_request,omitempty" jsonschema:"Notify on MR reassign"`
	ReopenIssue               *bool  `json:"reopen_issue,omitempty" jsonschema:"Notify on issue reopen"`
	ReopenMergeRequest        *bool  `json:"reopen_merge_request,omitempty" jsonschema:"Notify on MR reopen"`
	SuccessPipeline           *bool  `json:"success_pipeline,omitempty" jsonschema:"Notify on pipeline success"`

	ChangeReviewerMergeRequest    *bool `json:"change_reviewer_merge_request,omitempty" jsonschema:"Notify when the reviewers of an MR change"`
	NewRelease                    *bool `json:"new_release,omitempty" jsonschema:"Notify on new release"`
	ServiceAccountFailedPipeline  *bool `json:"service_account_failed_pipeline,omitempty" jsonschema:"Notify when a pipeline a service account started fails. Only a GitLab Enterprise Edition instance has this event, and Community Edition ignores it"`
	ServiceAccountFixedPipeline   *bool `json:"service_account_fixed_pipeline,omitempty" jsonschema:"Notify when a pipeline a service account started passes after the last one failed. Only a GitLab Enterprise Edition instance has this event, and Community Edition ignores it"`
	ServiceAccountSuccessPipeline *bool `json:"service_account_success_pipeline,omitempty" jsonschema:"Notify when a pipeline a service account started succeeds. Only a GitLab Enterprise Edition instance has this event, and Community Edition ignores it"`
}

// unmodeled are the shared events client-go's NotificationSettingsOptions has
// no field for.
func (e eventFields) unmodeled() toolutil.UnmodeledParams {
	return toolutil.UnmodeledParams{
		"change_reviewer_merge_request":    e.ChangeReviewerMergeRequest,
		"new_release":                      e.NewRelease,
		"service_account_failed_pipeline":  e.ServiceAccountFailedPipeline,
		"service_account_fixed_pipeline":   e.ServiceAccountFixedPipeline,
		"service_account_success_pipeline": e.ServiceAccountSuccessPipeline,
	}
}

// approverEvent holds the one event flag the account-wide and a project's
// settings take and a group's do not (EE::NotificationSetting::
// EMAIL_EVENTS_MAPPING, ee/app/models/ee/notification_setting.rb:7-17, at
// v19.7.0-ee). An Enterprise Edition build stores it on every tier, so it
// carries no tier.
type approverEvent struct {
	Approver *bool `json:"approver,omitempty" jsonschema:"Notify when an MR the user is eligible to approve is created. Only a GitLab Enterprise Edition instance has this event, and Community Edition ignores it"`
}

// epicEvent holds the one event flag the account-wide and the group settings
// take and a project's do not. Enterprise Edition declares new_epic for a
// group, where epics live, and for the account-wide settings a group falls
// back to, and not for a project, whose route Grape would drop it from
// (EE::NotificationSetting::EMAIL_EVENTS_MAPPING, at v19.5.0-ee). Where it is
// declared it is stored on every tier, but an epic exists only from Premium,
// so the flag is offered from Premium, as every epic action is (issue 1240).
type epicEvent struct {
	NewEpic *bool `json:"new_epic,omitempty" tier:"premium" jsonschema:"Notify on new epic"`
}

// UpdateGlobalInput is the input for updating global notification settings.
//
// The notification email is offered here alone: PUT /notification_settings
// declares it, and the group and project routes declare no
// notification_email, so a caller who set it there changed nothing (issue
// 1306). client-go's NotificationSettingsOptions carries it for all three.
//
// The email is a pointer so the empty string that removes it reaches GitLab:
// "" empties the setting and null leaves it as it is (measured on
// 19.5.0-ee), and GitLab then reports the primary email for it.
type UpdateGlobalInput struct {
	NotificationEmail *string `json:"notification_email,omitempty" jsonschema:"Email address for notifications. Pass an empty string to remove it, so notifications go to the primary email, which GitLab then reports here. Omit the field to leave it untouched"`
	eventFields
	epicEvent
	approverEvent
}

// UpdateProjectInput is the input for updating project notification settings.
type UpdateProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	eventFields
	approverEvent
}

// UpdateGroupInput is the input for updating group notification settings.
type UpdateGroupInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	eventFields
	epicEvent
}

// Output type.

// Output represents notification settings.
type Output struct {
	toolutil.HintableOutput
	Level             string       `json:"level"`
	NotificationEmail string       `json:"notification_email,omitempty"`
	Events            *EventOutput `json:"events,omitempty"`
}

// EventOutput represents which events trigger notifications.
type EventOutput struct {
	CloseIssue                bool `json:"close_issue"`
	CloseMergeRequest         bool `json:"close_merge_request"`
	FailedPipeline            bool `json:"failed_pipeline"`
	FixedPipeline             bool `json:"fixed_pipeline"`
	IssueDue                  bool `json:"issue_due"`
	MergeWhenPipelineSucceeds bool `json:"merge_when_pipeline_succeeds"`
	MergeMergeRequest         bool `json:"merge_merge_request"`
	MovedProject              bool `json:"moved_project"`
	NewIssue                  bool `json:"new_issue"`
	NewMergeRequest           bool `json:"new_merge_request"`
	NewEpic                   bool `json:"new_epic"`
	NewNote                   bool `json:"new_note"`
	PushToMergeRequest        bool `json:"push_to_merge_request"`
	ReassignIssue             bool `json:"reassign_issue"`
	ReassignMergeRequest      bool `json:"reassign_merge_request"`
	ReopenIssue               bool `json:"reopen_issue"`
	ReopenMergeRequest        bool `json:"reopen_merge_request"`
	SuccessPipeline           bool `json:"success_pipeline"`
	unmodeledEvents
}

// unmodeledEvents are the events GitLab sends that client-go's
// NotificationEvents has no field for, read off the captured response
// (ADR-0021). GitLab sends each as true, false or null, the last for an event
// nobody has set, and which of them an answer carries depends on the scope
// and on the build, so one that is null or absent is left out rather than
// published as off.
type unmodeledEvents struct {
	Approver                      *bool `json:"approver,omitempty"`
	ChangeReviewerMergeRequest    *bool `json:"change_reviewer_merge_request,omitempty"`
	NewRelease                    *bool `json:"new_release,omitempty"`
	ServiceAccountFailedPipeline  *bool `json:"service_account_failed_pipeline,omitempty"`
	ServiceAccountFixedPipeline   *bool `json:"service_account_fixed_pipeline,omitempty"`
	ServiceAccountSuccessPipeline *bool `json:"service_account_success_pipeline,omitempty"`
}

// Handlers.

// GetGlobalSettings retrieves the authenticated user's global
// notification settings via the GitLab Notification settings API
// (GET /notification_settings).
func GetGlobalSettings(ctx context.Context, client *gitlabclient.Client, _ GetGlobalInput) (Output, error) {
	ctx, capture := gitlabclient.WithResponseCapture(ctx)
	settings, _, err := client.GL().NotificationSettings.GetGlobalSettings(gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("notification_global_get", err, http.StatusUnauthorized,
			"verify token has read_user scope")
	}
	return toOutput("notification_global_get", settings, capture)
}

// GetSettingsForProject retrieves the authenticated user's notification
// settings for a project via the GitLab Notification settings API
// (GET /projects/:id/notification_settings).
func GetSettingsForProject(ctx context.Context, client *gitlabclient.Client, input GetProjectInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.WrapErrWithMessage("notification_project_get", toolutil.ErrFieldRequired("project_id"))
	}
	ctx, capture := gitlabclient.WithResponseCapture(ctx)
	settings, _, err := client.GL().NotificationSettings.GetSettingsForProject(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("notification_project_get", err, http.StatusNotFound,
			"verify project_id and that you are a member of the project")
	}
	return toOutput("notification_project_get", settings, capture)
}

// GetSettingsForGroup retrieves the authenticated user's notification
// settings for a group via the GitLab Notification settings API
// (GET /groups/:id/notification_settings).
func GetSettingsForGroup(ctx context.Context, client *gitlabclient.Client, input GetGroupInput) (Output, error) {
	if input.GroupID == "" {
		return Output{}, toolutil.WrapErrWithMessage("notification_group_get", toolutil.ErrFieldRequired("group_id"))
	}
	ctx, capture := gitlabclient.WithResponseCapture(ctx)
	settings, _, err := client.GL().NotificationSettings.GetSettingsForGroup(string(input.GroupID), gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("notification_group_get", err, http.StatusNotFound,
			"verify group_id and that you are a member of the group")
	}
	return toOutput("notification_group_get", settings, capture)
}

// UpdateGlobalSettings updates the authenticated user's global
// notification settings via the GitLab Notification settings API
// (PUT /notification_settings). Only non-nil fields are applied.
func UpdateGlobalSettings(ctx context.Context, client *gitlabclient.Client, input UpdateGlobalInput) (Output, error) {
	opts, err := buildUpdateOpts(input.eventFields, globalLevels)
	if err != nil {
		return Output{}, err
	}
	opts.NewEpic = input.NewEpic
	opts.NotificationEmail = input.NotificationEmail
	params := input.unmodeled()
	params["approver"] = input.Approver
	ctx, capture := gitlabclient.WithResponseCapture(ctx)
	settings, _, err := client.GL().NotificationSettings.UpdateGlobalSettings(opts,
		gl.WithContext(ctx), toolutil.SendUnmodeledParams(params))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("notification_global_update", err, http.StatusBadRequest,
			levelHint(globalLevels))
	}
	return toOutput("notification_global_update", settings, capture)
}

// UpdateSettingsForProject updates the authenticated user's
// notification settings for a project via the GitLab Notification
// settings API (PUT /projects/:id/notification_settings).
func UpdateSettingsForProject(ctx context.Context, client *gitlabclient.Client, input UpdateProjectInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.WrapErrWithMessage("notification_project_update", toolutil.ErrFieldRequired("project_id"))
	}
	opts, err := buildUpdateOpts(input.eventFields, scopedLevels)
	if err != nil {
		return Output{}, err
	}
	params := input.unmodeled()
	params["approver"] = input.Approver
	ctx, capture := gitlabclient.WithResponseCapture(ctx)
	settings, _, err := client.GL().NotificationSettings.UpdateSettingsForProject(string(input.ProjectID), opts,
		gl.WithContext(ctx), toolutil.SendUnmodeledParams(params))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("notification_project_update", err, http.StatusBadRequest,
			levelHint(scopedLevels)+"; verify project_id")
	}
	return toOutput("notification_project_update", settings, capture)
}

// UpdateSettingsForGroup updates the authenticated user's notification
// settings for a group via the GitLab Notification settings API
// (PUT /groups/:id/notification_settings).
func UpdateSettingsForGroup(ctx context.Context, client *gitlabclient.Client, input UpdateGroupInput) (Output, error) {
	if input.GroupID == "" {
		return Output{}, toolutil.WrapErrWithMessage("notification_group_update", toolutil.ErrFieldRequired("group_id"))
	}
	opts, err := buildUpdateOpts(input.eventFields, scopedLevels)
	if err != nil {
		return Output{}, err
	}
	opts.NewEpic = input.NewEpic
	ctx, capture := gitlabclient.WithResponseCapture(ctx)
	settings, _, err := client.GL().NotificationSettings.UpdateSettingsForGroup(string(input.GroupID), opts,
		gl.WithContext(ctx), toolutil.SendUnmodeledParams(input.unmodeled()))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("notification_group_update", err, http.StatusBadRequest,
			levelHint(scopedLevels)+"; verify group_id")
	}
	return toOutput("notification_group_update", settings, capture)
}

// Helpers.

// inheritLevel is the level that defers to the setting one scope up. It is the
// only difference between the two lists below, so it is spelled once and read
// by both of them rather than written out three times.
const inheritLevel = "global"

// levelMap translates the human-friendly notification level strings
// accepted in [eventFields.Level] to the [gl.NotificationLevelValue]
// enum expected by the GitLab API.
var levelMap = map[string]gl.NotificationLevelValue{
	"disabled":      gl.DisabledNotificationLevel,
	"participating": gl.ParticipatingNotificationLevel,
	"watch":         gl.WatchNotificationLevel,
	inheritLevel:    gl.GlobalNotificationLevel,
	"mention":       gl.MentionNotificationLevel,
	"custom":        gl.CustomNotificationLevel,
}

// scopedLevels are the levels a project's or a group's settings accept, in the
// order they are published. [inheritLevel] belongs here because a project and a
// group both have account-wide settings to defer to.
var scopedLevels = []string{"disabled", "participating", "watch", inheritLevel, "mention", "custom"}

// globalLevels are the levels the account-wide settings accept: [scopedLevels]
// without [inheritLevel], since nothing sits above the account to inherit from.
// It is derived rather than written out so the one value that separates the two
// scopes stays the only difference between them.
//
// client-go refuses [inheritLevel] in NotificationSettingsService.UpdateGlobalSettings
// before it builds a request, so publishing it on the account-wide action would
// advertise a value no caller could ever use. GitLab itself is laxer: its
// NotificationSetting model declares the value and its Grape layer takes level
// as a free string, so the narrowing is the SDK's, but it sits upstream of the
// wire and nothing sent from here can get past it.
var globalLevels = slices.DeleteFunc(slices.Clone(scopedLevels), func(level string) bool {
	return level == inheritLevel
})

// levelHint renders the "valid level values" suggestion a 400 carries, from the
// same list the action publishes as its enum so that the two cannot disagree.
func levelHint(levels []string) string {
	return "valid level values: " + strings.Join(levels, ", ")
}

// buildUpdateOpts assembles a [gl.NotificationSettingsOptions] from
// the shared [eventFields], translating the Level string via
// [levelMap] and copying every shared event flag client-go models onto the
// options; the ones it does not are [eventFields.unmodeled], and the two
// handlers whose scope takes [epicEvent] copy new_epic themselves. levels
// names the values the caller's scope accepts, and a Level outside them is
// refused here.
//
// Refusing matters more than it looks. An unrecognized level used to be dropped
// on the floor: the PUT went out carrying every other field and no level, GitLab
// kept the level it already had and answered 200, and the handler rendered that
// unchanged level as a successful update. Nothing in that answer distinguished
// it from the change the caller asked for, which is the one kind of failure a
// model cannot recover from on its own.
func buildUpdateOpts(e eventFields, levels []string) (*gl.NotificationSettingsOptions, error) {
	opts := &gl.NotificationSettingsOptions{}
	if e.Level != "" {
		lv, known := levelMap[e.Level]
		if !known || !slices.Contains(levels, e.Level) {
			return nil, toolutil.ErrInvalidEnum("level", e.Level, levels)
		}
		opts.Level = &lv
	}
	opts.CloseIssue = e.CloseIssue
	opts.CloseMergeRequest = e.CloseMergeRequest
	opts.FailedPipeline = e.FailedPipeline
	opts.FixedPipeline = e.FixedPipeline
	opts.IssueDue = e.IssueDue
	opts.MergeMergeRequest = e.MergeMergeRequest
	opts.MergeWhenPipelineSucceeds = e.MergeWhenPipelineSucceeds
	opts.MovedProject = e.MovedProject
	opts.NewIssue = e.NewIssue
	opts.NewMergeRequest = e.NewMergeRequest
	opts.NewNote = e.NewNote
	opts.PushToMergeRequest = e.PushToMergeRequest
	opts.ReassignIssue = e.ReassignIssue
	opts.ReassignMergeRequest = e.ReassignMergeRequest
	opts.ReopenIssue = e.ReopenIssue
	opts.ReopenMergeRequest = e.ReopenMergeRequest
	opts.SuccessPipeline = e.SuccessPipeline
	return opts, nil
}

// Converters.

// settingsExtra is what a settings answer carries that client-go does not
// decode.
type settingsExtra struct {
	Events unmodeledEvents `json:"events"`
}

// toOutput converts a [gl.NotificationSettings] response into the
// package's [Output] shape, flattening the optional [EventOutput]
// sub-struct, with the events client-go does not model read off the same
// response. An answer that cannot be read fails op.
func toOutput(op string, s *gl.NotificationSettings, capture *gitlabclient.ResponseCapture) (Output, error) {
	var extra settingsExtra
	if err := capture.Decode(&extra); err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	out := Output{
		Level:             s.Level.String(),
		NotificationEmail: s.NotificationEmail,
	}
	if s.Events != nil {
		out.Events = &EventOutput{
			CloseIssue:                s.Events.CloseIssue,
			CloseMergeRequest:         s.Events.CloseMergeRequest,
			FailedPipeline:            s.Events.FailedPipeline,
			FixedPipeline:             s.Events.FixedPipeline,
			IssueDue:                  s.Events.IssueDue,
			MergeWhenPipelineSucceeds: s.Events.MergeWhenPipelineSucceeds,
			MergeMergeRequest:         s.Events.MergeMergeRequest,
			MovedProject:              s.Events.MovedProject,
			NewIssue:                  s.Events.NewIssue,
			NewMergeRequest:           s.Events.NewMergeRequest,
			NewEpic:                   s.Events.NewEpic,
			NewNote:                   s.Events.NewNote,
			PushToMergeRequest:        s.Events.PushToMergeRequest,
			ReassignIssue:             s.Events.ReassignIssue,
			ReassignMergeRequest:      s.Events.ReassignMergeRequest,
			ReopenIssue:               s.Events.ReopenIssue,
			ReopenMergeRequest:        s.Events.ReopenMergeRequest,
			SuccessPipeline:           s.Events.SuccessPipeline,
			unmodeledEvents:           extra.Events,
		}
	}
	return out, nil
}
