// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package resourceevents

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ---------------------------------------------------------------------------
// Input types
// ---------------------------------------------------------------------------.

// ListIssueLabelEventsInput defines parameters for listing issue label events.
type ListIssueLabelEventsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	OrderBy   string               `json:"order_by,omitempty" jsonschema:"Column to order results by (e.g. id)"`
	Sort      string               `json:"sort,omitempty" jsonschema:"Sort direction: asc or desc"`
	toolutil.PaginationInput
}

// GetIssueLabelEventInput defines parameters for getting a single issue label event.
type GetIssueLabelEventInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID     int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	LabelEventID int64                `json:"label_event_id" jsonschema:"Label event ID,required"`
}

// ListMRLabelEventsInput defines parameters for listing merge request label events.
type ListMRLabelEventsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid" jsonschema:"Merge request internal ID,required"`
	OrderBy   string               `json:"order_by,omitempty" jsonschema:"Column to order results by (e.g. id)"`
	Sort      string               `json:"sort,omitempty" jsonschema:"Sort direction: asc or desc"`
	toolutil.PaginationInput
}

// GetMRLabelEventInput defines parameters for getting a single MR label event.
type GetMRLabelEventInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID        int64                `json:"merge_request_iid" jsonschema:"Merge request internal ID,required"`
	LabelEventID int64                `json:"label_event_id" jsonschema:"Label event ID,required"`
}

// ListGroupEpicLabelEventsInput defines parameters for listing group epic
// label events. The route takes the epic's ID, not its iid, as the epic state
// event routes do: lib/api/resource_label_events.rb looks the epic up with
// find_noteable(Epic, id), which searches an epic by its ID.
type ListGroupEpicLabelEventsInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	EpicID  int64                `json:"epic_id" jsonschema:"Numeric ID of the epic (the id of a group.epic_list result whose id differs from its work_item_id), not its IID nor its work item ID,required"`
	OrderBy string               `json:"order_by,omitempty" jsonschema:"Column to order results by (e.g. id)"`
	Sort    string               `json:"sort,omitempty" jsonschema:"Sort direction: asc or desc"`
	toolutil.PaginationInput
}

// GetGroupEpicLabelEventInput defines parameters for getting a single group
// epic label event, the epic named by its ID as in the listing.
type GetGroupEpicLabelEventInput struct {
	GroupID      toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	EpicID       int64                `json:"epic_id" jsonschema:"Numeric ID of the epic (the id of a group.epic_list result whose id differs from its work_item_id), not its IID nor its work item ID,required"`
	LabelEventID int64                `json:"label_event_id" jsonschema:"Label event ID,required"`
}

// ListIssueMilestoneEventsInput defines parameters for listing issue milestone events.
type ListIssueMilestoneEventsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	OrderBy   string               `json:"order_by,omitempty" jsonschema:"Column to order results by (e.g. id)"`
	Sort      string               `json:"sort,omitempty" jsonschema:"Sort direction: asc or desc"`
	toolutil.PaginationInput
}

// GetIssueMilestoneEventInput defines parameters for getting a single issue milestone event.
type GetIssueMilestoneEventInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID         int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	MilestoneEventID int64                `json:"milestone_event_id" jsonschema:"Milestone event ID,required"`
}

// ListMRMilestoneEventsInput defines parameters for listing MR milestone events.
type ListMRMilestoneEventsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid" jsonschema:"Merge request internal ID,required"`
	OrderBy   string               `json:"order_by,omitempty" jsonschema:"Column to order results by (e.g. id)"`
	Sort      string               `json:"sort,omitempty" jsonschema:"Sort direction: asc or desc"`
	toolutil.PaginationInput
}

// GetMRMilestoneEventInput defines parameters for getting a single MR milestone event.
type GetMRMilestoneEventInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID            int64                `json:"merge_request_iid" jsonschema:"Merge request internal ID,required"`
	MilestoneEventID int64                `json:"milestone_event_id" jsonschema:"Milestone event ID,required"`
}

// ListIssueStateEventsInput defines parameters for listing issue state events.
type ListIssueStateEventsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	OrderBy   string               `json:"order_by,omitempty" jsonschema:"Column to order results by (e.g. id)"`
	Sort      string               `json:"sort,omitempty" jsonschema:"Sort direction: asc or desc"`
	toolutil.PaginationInput
}

// GetIssueStateEventInput defines parameters for getting a single issue state event.
type GetIssueStateEventInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID     int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	StateEventID int64                `json:"state_event_id" jsonschema:"State event ID,required"`
}

// ListMRStateEventsInput defines parameters for listing MR state events.
type ListMRStateEventsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid" jsonschema:"Merge request internal ID,required"`
	OrderBy   string               `json:"order_by,omitempty" jsonschema:"Column to order results by (e.g. id)"`
	Sort      string               `json:"sort,omitempty" jsonschema:"Sort direction: asc or desc"`
	toolutil.PaginationInput
}

// GetMRStateEventInput defines parameters for getting a single MR state event.
type GetMRStateEventInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID        int64                `json:"merge_request_iid" jsonschema:"Merge request internal ID,required"`
	StateEventID int64                `json:"state_event_id" jsonschema:"State event ID,required"`
}

// ---------------------------------------------------------------------------
// Output types
// ---------------------------------------------------------------------------.

// LabelEventOutput represents a resource label event.
type LabelEventOutput struct {
	toolutil.HintableOutput
	ID           int64                  `json:"id"`
	Action       string                 `json:"action"`
	CreatedAt    string                 `json:"created_at"`
	ResourceType string                 `json:"resource_type"`
	ResourceID   int64                  `json:"resource_id"`
	User         *EventUserOutput       `json:"user,omitempty"`
	Label        *LabelEventLabelOutput `json:"label,omitempty"`
}

// ListLabelEventsOutput wraps a list of label events.
type ListLabelEventsOutput struct {
	toolutil.HintableOutput
	Events     []LabelEventOutput        `json:"events"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// MilestoneEventOutput represents a resource milestone event.
type MilestoneEventOutput struct {
	toolutil.HintableOutput
	ID           int64            `json:"id"`
	Action       string           `json:"action"`
	CreatedAt    string           `json:"created_at"`
	ResourceType string           `json:"resource_type"`
	ResourceID   int64            `json:"resource_id"`
	User         *EventUserOutput `json:"user,omitempty"`
	Milestone    *MilestoneOutput `json:"milestone,omitempty"`
	// State is the issue or merge request's own state at the moment the
	// milestone changed, not the state of the event.
	State string `json:"state,omitempty"`
}

// ListMilestoneEventsOutput wraps a list of milestone events.
type ListMilestoneEventsOutput struct {
	toolutil.HintableOutput
	Events     []MilestoneEventOutput    `json:"events"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// StateEventOutput represents a resource state event.
type StateEventOutput struct {
	toolutil.HintableOutput
	ID           int64            `json:"id"`
	State        string           `json:"state"`
	CreatedAt    string           `json:"created_at"`
	ResourceType string           `json:"resource_type"`
	ResourceID   int64            `json:"resource_id"`
	User         *EventUserOutput `json:"user,omitempty"`
	// SourceCommit is the commit that closed the issue and
	// SourceMergeRequestID the merge request that did, each empty when
	// something else caused the change.
	SourceCommit         string `json:"source_commit,omitempty"`
	SourceMergeRequestID int64  `json:"source_merge_request_id,omitempty"`
}

// ListStateEventsOutput wraps a list of state events.
type ListStateEventsOutput struct {
	toolutil.HintableOutput
	Events     []StateEventOutput        `json:"events"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ---------------------------------------------------------------------------
// Handlers — Label Events
// ---------------------------------------------------------------------------.

// ListIssueLabelEvents lists label events for an issue.
func ListIssueLabelEvents(ctx context.Context, client *gitlabclient.Client, input ListIssueLabelEventsInput) (ListLabelEventsOutput, error) {
	if input.ProjectID == "" {
		return ListLabelEventsOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.IssueIID <= 0 {
		return ListLabelEventsOutput{}, toolutil.ErrRequiredInt64("gitlab_issue_label_event_list", "issue_iid")
	}
	opts := &gl.ListLabelEventsOptions{}
	applyEventListOptions(&opts.ListOptions, input.OrderBy, input.Sort, input.PaginationInput)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	events, resp, err := client.GL().ResourceLabelEvents.ListIssueLabelEvents(string(input.ProjectID), input.IssueIID, opts, gl.WithContext(ctx))
	if err != nil {
		return ListLabelEventsOutput{}, toolutil.WrapErrWithStatusHint("gitlab_issue_label_event_list", err, http.StatusNotFound,
			"verify project_id and issue_iid (the per-project issue number) with issue.get")
	}
	out := toLabelEventsOutput(events, resp)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// GetIssueLabelEvent gets a single label event for an issue.
func GetIssueLabelEvent(ctx context.Context, client *gitlabclient.Client, input GetIssueLabelEventInput) (LabelEventOutput, error) {
	if input.ProjectID == "" {
		return LabelEventOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.IssueIID <= 0 {
		return LabelEventOutput{}, toolutil.ErrRequiredInt64("gitlab_issue_label_event_get", "issue_iid")
	}
	if input.LabelEventID <= 0 {
		return LabelEventOutput{}, toolutil.ErrRequiredInt64("gitlab_issue_label_event_get", "label_event_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	event, _, err := client.GL().ResourceLabelEvents.GetIssueLabelEvent(string(input.ProjectID), input.IssueIID, input.LabelEventID, gl.WithContext(ctx))
	if err != nil {
		return LabelEventOutput{}, toolutil.WrapErrWithStatusHint("gitlab_issue_label_event_get", err, http.StatusNotFound,
			"verify label_event_id with issue.event_issue_label_list")
	}
	out := toLabelEventOutput(event)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ListMRLabelEvents lists label events for a merge request.
func ListMRLabelEvents(ctx context.Context, client *gitlabclient.Client, input ListMRLabelEventsInput) (ListLabelEventsOutput, error) {
	if input.ProjectID == "" {
		return ListLabelEventsOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.MRIID <= 0 {
		return ListLabelEventsOutput{}, toolutil.ErrRequiredInt64("gitlab_mr_label_event_list", "merge_request_iid")
	}
	opts := &gl.ListLabelEventsOptions{}
	applyEventListOptions(&opts.ListOptions, input.OrderBy, input.Sort, input.PaginationInput)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	events, resp, err := client.GL().ResourceLabelEvents.ListMergeRequestsLabelEvents(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx))
	if err != nil {
		return ListLabelEventsOutput{}, toolutil.WrapErrWithStatusHint("gitlab_mr_label_event_list", err, http.StatusNotFound,
			"verify project_id and merge_request_iid (per-project MR number) with merge_request.get")
	}
	out := toLabelEventsOutput(events, resp)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// GetMRLabelEvent gets a single label event for a merge request.
func GetMRLabelEvent(ctx context.Context, client *gitlabclient.Client, input GetMRLabelEventInput) (LabelEventOutput, error) {
	if input.ProjectID == "" {
		return LabelEventOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.MRIID <= 0 {
		return LabelEventOutput{}, toolutil.ErrRequiredInt64("gitlab_mr_label_event_get", "merge_request_iid")
	}
	if input.LabelEventID <= 0 {
		return LabelEventOutput{}, toolutil.ErrRequiredInt64("gitlab_mr_label_event_get", "label_event_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	event, _, err := client.GL().ResourceLabelEvents.GetMergeRequestLabelEvent(string(input.ProjectID), input.MRIID, input.LabelEventID, gl.WithContext(ctx))
	if err != nil {
		return LabelEventOutput{}, toolutil.WrapErrWithStatusHint("gitlab_mr_label_event_get", err, http.StatusNotFound,
			"verify label_event_id with merge_request.event_mr_label_list")
	}
	out := toLabelEventOutput(event)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ListGroupEpicLabelEvents lists label events for a group epic (Premium/Ultimate).
func ListGroupEpicLabelEvents(ctx context.Context, client *gitlabclient.Client, input ListGroupEpicLabelEventsInput) (ListLabelEventsOutput, error) {
	if input.GroupID == "" {
		return ListLabelEventsOutput{}, toolutil.ErrFieldRequired("group_id")
	}
	if input.EpicID <= 0 {
		return ListLabelEventsOutput{}, toolutil.ErrRequiredInt64("gitlab_list_group_epic_label_events", "epic_id")
	}
	opts := &gl.ListLabelEventsOptions{}
	applyEventListOptions(&opts.ListOptions, input.OrderBy, input.Sort, input.PaginationInput)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	events, resp, err := client.GL().ResourceLabelEvents.ListGroupEpicLabelEvents(string(input.GroupID), input.EpicID, opts, gl.WithContext(ctx))
	if err != nil {
		return ListLabelEventsOutput{}, toolutil.WrapErrWithStatusHint("gitlab_list_group_epic_label_events", err, http.StatusNotFound, epicStateEventsHint)
	}
	out := toLabelEventsOutput(events, resp)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// GetGroupEpicLabelEvent gets a single label event for a group epic (Premium/Ultimate).
func GetGroupEpicLabelEvent(ctx context.Context, client *gitlabclient.Client, input GetGroupEpicLabelEventInput) (LabelEventOutput, error) {
	if input.GroupID == "" {
		return LabelEventOutput{}, toolutil.ErrFieldRequired("group_id")
	}
	if input.EpicID <= 0 {
		return LabelEventOutput{}, toolutil.ErrRequiredInt64("gitlab_get_group_epic_label_event", "epic_id")
	}
	if input.LabelEventID <= 0 {
		return LabelEventOutput{}, toolutil.ErrRequiredInt64("gitlab_get_group_epic_label_event", "label_event_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	event, _, err := client.GL().ResourceLabelEvents.GetGroupEpicLabelEvent(string(input.GroupID), input.EpicID, input.LabelEventID, gl.WithContext(ctx))
	if err != nil {
		return LabelEventOutput{}, toolutil.WrapErrWithStatusHint("gitlab_get_group_epic_label_event", err, http.StatusNotFound,
			"verify label_event_id with group.event_epic_label_list; "+epicStateEventsHint)
	}
	out := toLabelEventOutput(event)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ---------------------------------------------------------------------------
// Handlers — Milestone Events
// ---------------------------------------------------------------------------.

// ListIssueMilestoneEvents lists milestone events for an issue.
//
//nolint:dupl // ResourceMilestoneEvents and ResourceStateEvents are distinct SDK services with no shared interface, and each handler carries its own input type, output type and not-found hint; the parallel shape is the API's.
func ListIssueMilestoneEvents(ctx context.Context, client *gitlabclient.Client, input ListIssueMilestoneEventsInput) (ListMilestoneEventsOutput, error) {
	if input.ProjectID == "" {
		return ListMilestoneEventsOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.IssueIID <= 0 {
		return ListMilestoneEventsOutput{}, toolutil.ErrRequiredInt64("gitlab_issue_milestone_event_list", "issue_iid")
	}
	opts := &gl.ListMilestoneEventsOptions{}
	applyEventListOptions(&opts.ListOptions, input.OrderBy, input.Sort, input.PaginationInput)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	events, resp, err := client.GL().ResourceMilestoneEvents.ListIssueMilestoneEvents(string(input.ProjectID), input.IssueIID, opts, gl.WithContext(ctx))
	if err != nil {
		return ListMilestoneEventsOutput{}, toolutil.WrapErrWithStatusHint("gitlab_issue_milestone_event_list", err, http.StatusNotFound,
			"verify project_id and issue_iid with issue.get")
	}
	extras, err := toolutil.CapturedResourceMilestoneEvents(captured, len(events))
	if err != nil {
		return ListMilestoneEventsOutput{}, toolutil.WrapErr("gitlab_issue_milestone_event_list", err)
	}
	out := toMilestoneEventsOutput(events, extras, resp)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// GetIssueMilestoneEvent gets a single milestone event for an issue.
func GetIssueMilestoneEvent(ctx context.Context, client *gitlabclient.Client, input GetIssueMilestoneEventInput) (MilestoneEventOutput, error) {
	if input.ProjectID == "" {
		return MilestoneEventOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.IssueIID <= 0 {
		return MilestoneEventOutput{}, toolutil.ErrRequiredInt64("gitlab_issue_milestone_event_get", "issue_iid")
	}
	if input.MilestoneEventID <= 0 {
		return MilestoneEventOutput{}, toolutil.ErrRequiredInt64("gitlab_issue_milestone_event_get", "milestone_event_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	event, _, err := client.GL().ResourceMilestoneEvents.GetIssueMilestoneEvent(string(input.ProjectID), input.IssueIID, input.MilestoneEventID, gl.WithContext(ctx))
	if err != nil {
		return MilestoneEventOutput{}, toolutil.WrapErrWithStatusHint("gitlab_issue_milestone_event_get", err, http.StatusNotFound,
			"verify milestone_event_id with issue.event_issue_milestone_list")
	}
	extra, err := toolutil.CapturedResourceMilestoneEvent(captured)
	if err != nil {
		return MilestoneEventOutput{}, toolutil.WrapErr("gitlab_issue_milestone_event_get", err)
	}
	out := toMilestoneEventOutput(event, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ListMRMilestoneEvents lists milestone events for a merge request.
//
//nolint:dupl // ResourceMilestoneEvents and ResourceStateEvents are distinct SDK services with no shared interface, and each handler carries its own input type, output type and not-found hint; the parallel shape is the API's.
func ListMRMilestoneEvents(ctx context.Context, client *gitlabclient.Client, input ListMRMilestoneEventsInput) (ListMilestoneEventsOutput, error) {
	if input.ProjectID == "" {
		return ListMilestoneEventsOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.MRIID <= 0 {
		return ListMilestoneEventsOutput{}, toolutil.ErrRequiredInt64("gitlab_mr_milestone_event_list", "merge_request_iid")
	}
	opts := &gl.ListMilestoneEventsOptions{}
	applyEventListOptions(&opts.ListOptions, input.OrderBy, input.Sort, input.PaginationInput)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	events, resp, err := client.GL().ResourceMilestoneEvents.ListMergeMilestoneEvents(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx))
	if err != nil {
		return ListMilestoneEventsOutput{}, toolutil.WrapErrWithStatusHint("gitlab_mr_milestone_event_list", err, http.StatusNotFound,
			"verify project_id and merge_request_iid with merge_request.get")
	}
	extras, err := toolutil.CapturedResourceMilestoneEvents(captured, len(events))
	if err != nil {
		return ListMilestoneEventsOutput{}, toolutil.WrapErr("gitlab_mr_milestone_event_list", err)
	}
	out := toMilestoneEventsOutput(events, extras, resp)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// GetMRMilestoneEvent gets a single milestone event for a merge request.
func GetMRMilestoneEvent(ctx context.Context, client *gitlabclient.Client, input GetMRMilestoneEventInput) (MilestoneEventOutput, error) {
	if input.ProjectID == "" {
		return MilestoneEventOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.MRIID <= 0 {
		return MilestoneEventOutput{}, toolutil.ErrRequiredInt64("gitlab_mr_milestone_event_get", "merge_request_iid")
	}
	if input.MilestoneEventID <= 0 {
		return MilestoneEventOutput{}, toolutil.ErrRequiredInt64("gitlab_mr_milestone_event_get", "milestone_event_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	event, _, err := client.GL().ResourceMilestoneEvents.GetMergeRequestMilestoneEvent(string(input.ProjectID), input.MRIID, input.MilestoneEventID, gl.WithContext(ctx))
	if err != nil {
		return MilestoneEventOutput{}, toolutil.WrapErrWithStatusHint("gitlab_mr_milestone_event_get", err, http.StatusNotFound,
			"verify milestone_event_id with merge_request.event_mr_milestone_list")
	}
	extra, err := toolutil.CapturedResourceMilestoneEvent(captured)
	if err != nil {
		return MilestoneEventOutput{}, toolutil.WrapErr("gitlab_mr_milestone_event_get", err)
	}
	out := toMilestoneEventOutput(event, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ---------------------------------------------------------------------------
// Handlers — State Events
// ---------------------------------------------------------------------------.

// ListIssueStateEvents lists state events for an issue.
//
//nolint:dupl // ResourceMilestoneEvents and ResourceStateEvents are distinct SDK services with no shared interface, and each handler carries its own input type, output type and not-found hint; the parallel shape is the API's.
func ListIssueStateEvents(ctx context.Context, client *gitlabclient.Client, input ListIssueStateEventsInput) (ListStateEventsOutput, error) {
	if input.ProjectID == "" {
		return ListStateEventsOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.IssueIID <= 0 {
		return ListStateEventsOutput{}, toolutil.ErrRequiredInt64("gitlab_issue_state_event_list", "issue_iid")
	}
	opts := &gl.ListStateEventsOptions{}
	applyEventListOptions(&opts.ListOptions, input.OrderBy, input.Sort, input.PaginationInput)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	events, resp, err := client.GL().ResourceStateEvents.ListIssueStateEvents(string(input.ProjectID), input.IssueIID, opts, gl.WithContext(ctx))
	if err != nil {
		return ListStateEventsOutput{}, toolutil.WrapErrWithStatusHint("gitlab_issue_state_event_list", err, http.StatusNotFound,
			"verify project_id and issue_iid with issue.get")
	}
	extras, err := toolutil.CapturedResourceStateEvents(captured, len(events))
	if err != nil {
		return ListStateEventsOutput{}, toolutil.WrapErr("gitlab_issue_state_event_list", err)
	}
	out := toStateEventsOutput(events, extras, resp)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// GetIssueStateEvent gets a single state event for an issue.
func GetIssueStateEvent(ctx context.Context, client *gitlabclient.Client, input GetIssueStateEventInput) (StateEventOutput, error) {
	if input.ProjectID == "" {
		return StateEventOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.IssueIID <= 0 {
		return StateEventOutput{}, toolutil.ErrRequiredInt64("gitlab_issue_state_event_get", "issue_iid")
	}
	if input.StateEventID <= 0 {
		return StateEventOutput{}, toolutil.ErrRequiredInt64("gitlab_issue_state_event_get", "state_event_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	event, _, err := client.GL().ResourceStateEvents.GetIssueStateEvent(string(input.ProjectID), input.IssueIID, input.StateEventID, gl.WithContext(ctx))
	if err != nil {
		return StateEventOutput{}, toolutil.WrapErrWithStatusHint("gitlab_issue_state_event_get", err, http.StatusNotFound,
			"verify state_event_id with issue.event_issue_state_list")
	}
	extra, err := toolutil.CapturedResourceStateEvent(captured)
	if err != nil {
		return StateEventOutput{}, toolutil.WrapErr("gitlab_issue_state_event_get", err)
	}
	out := toStateEventOutput(event, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ListMRStateEvents lists state events for a merge request.
//
//nolint:dupl // ResourceMilestoneEvents and ResourceStateEvents are distinct SDK services with no shared interface, and each handler carries its own input type, output type and not-found hint; the parallel shape is the API's.
func ListMRStateEvents(ctx context.Context, client *gitlabclient.Client, input ListMRStateEventsInput) (ListStateEventsOutput, error) {
	if input.ProjectID == "" {
		return ListStateEventsOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.MRIID <= 0 {
		return ListStateEventsOutput{}, toolutil.ErrRequiredInt64("gitlab_mr_state_event_list", "merge_request_iid")
	}
	opts := &gl.ListStateEventsOptions{}
	applyEventListOptions(&opts.ListOptions, input.OrderBy, input.Sort, input.PaginationInput)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	events, resp, err := client.GL().ResourceStateEvents.ListMergeStateEvents(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx))
	if err != nil {
		return ListStateEventsOutput{}, toolutil.WrapErrWithStatusHint("gitlab_mr_state_event_list", err, http.StatusNotFound,
			"verify project_id and merge_request_iid with merge_request.get")
	}
	extras, err := toolutil.CapturedResourceStateEvents(captured, len(events))
	if err != nil {
		return ListStateEventsOutput{}, toolutil.WrapErr("gitlab_mr_state_event_list", err)
	}
	out := toStateEventsOutput(events, extras, resp)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// GetMRStateEvent gets a single state event for a merge request.
func GetMRStateEvent(ctx context.Context, client *gitlabclient.Client, input GetMRStateEventInput) (StateEventOutput, error) {
	if input.ProjectID == "" {
		return StateEventOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.MRIID <= 0 {
		return StateEventOutput{}, toolutil.ErrRequiredInt64("gitlab_mr_state_event_get", "merge_request_iid")
	}
	if input.StateEventID <= 0 {
		return StateEventOutput{}, toolutil.ErrRequiredInt64("gitlab_mr_state_event_get", "state_event_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	event, _, err := client.GL().ResourceStateEvents.GetMergeRequestStateEvent(string(input.ProjectID), input.MRIID, input.StateEventID, gl.WithContext(ctx))
	if err != nil {
		return StateEventOutput{}, toolutil.WrapErrWithStatusHint("gitlab_mr_state_event_get", err, http.StatusNotFound,
			"verify state_event_id with merge_request.event_mr_state_list")
	}
	extra, err := toolutil.CapturedResourceStateEvent(captured)
	if err != nil {
		return StateEventOutput{}, toolutil.WrapErr("gitlab_mr_state_event_get", err)
	}
	out := toStateEventOutput(event, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ---------------------------------------------------------------------------
// Converters
// ---------------------------------------------------------------------------.

// applyEventListOptions copies the order_by/sort plus offset pagination
// parameters from a list input onto a gl.ListOptions. The resource event
// endpoints expose only the shared ListOptions, so order_by and sort are set
// directly on the embedded struct (gl.ListOptions.OrderBy / .Sort); GitLab
// pages every one of them by offset alone.
func applyEventListOptions(opts *gl.ListOptions, orderBy, sort string, page toolutil.PaginationInput) {
	if opts == nil {
		return
	}
	if orderBy != "" {
		opts.OrderBy = orderBy
	}
	if sort != "" {
		opts.Sort = sort
	}
	toolutil.ApplyListOptions(opts, page, toolutil.KeysetPaginationInput{})
}

// toLabelEventOutput converts the GitLab API response to the tool output format.
func toLabelEventOutput(e *gl.LabelEvent) LabelEventOutput {
	if e == nil {
		return LabelEventOutput{}
	}
	out := LabelEventOutput{
		ID:           e.ID,
		Action:       e.Action,
		ResourceType: e.ResourceType,
		ResourceID:   e.ResourceID,
		User:         eventUserOutput(&e.User),
		Label:        labelEventLabelOutput(e.Label),
	}
	out.CreatedAt = toolutil.RFC3339Ptr(e.CreatedAt)
	return out
}

// toLabelEventsOutput converts the GitLab API response to the tool output format.
func toLabelEventsOutput(events []*gl.LabelEvent, resp *gl.Response) ListLabelEventsOutput {
	out := ListLabelEventsOutput{
		Events:     make([]LabelEventOutput, 0, len(events)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for _, e := range events {
		out.Events = append(out.Events, toLabelEventOutput(e))
	}
	return out
}

// toMilestoneEventOutput converts the GitLab API response to the tool output format.
func toMilestoneEventOutput(e *gl.MilestoneEvent, extra toolutil.ResourceMilestoneEventExtra) MilestoneEventOutput {
	if e == nil {
		return MilestoneEventOutput{}
	}
	out := MilestoneEventOutput{
		ID:           e.ID,
		Action:       e.Action,
		ResourceType: e.ResourceType,
		ResourceID:   e.ResourceID,
		User:         eventUserOutput(e.User),
		Milestone:    milestoneOutput(e.Milestone),
		State:        extra.State,
	}
	out.CreatedAt = toolutil.RFC3339Ptr(e.CreatedAt)
	return out
}

// toMilestoneEventsOutput converts the GitLab API response to the tool output format.
func toMilestoneEventsOutput(events []*gl.MilestoneEvent, extras []toolutil.ResourceMilestoneEventExtra, resp *gl.Response) ListMilestoneEventsOutput {
	out := ListMilestoneEventsOutput{
		Events:     make([]MilestoneEventOutput, 0, len(events)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, e := range events {
		out.Events = append(out.Events, toMilestoneEventOutput(e, extras[i]))
	}
	return out
}

// toStateEventOutput converts the GitLab API response to the tool output format.
func toStateEventOutput(e *gl.StateEvent, extra toolutil.ResourceStateEventExtra) StateEventOutput {
	if e == nil {
		return StateEventOutput{}
	}
	out := StateEventOutput{
		ID:                   e.ID,
		State:                string(e.State),
		ResourceType:         e.ResourceType,
		ResourceID:           e.ResourceID,
		User:                 eventUserOutput(e.User),
		SourceCommit:         extra.SourceCommit,
		SourceMergeRequestID: extra.SourceMergeRequestID,
	}
	out.CreatedAt = toolutil.RFC3339Ptr(e.CreatedAt)
	return out
}

// toStateEventsOutput converts the GitLab API response to the tool output format.
func toStateEventsOutput(events []*gl.StateEvent, extras []toolutil.ResourceStateEventExtra, resp *gl.Response) ListStateEventsOutput {
	out := ListStateEventsOutput{
		Events:     make([]StateEventOutput, 0, len(events)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, e := range events {
		out.Events = append(out.Events, toStateEventOutput(e, extras[i]))
	}
	return out
}

// ---------------------------------------------------------------------------
// Input types — Iteration Events
// ---------------------------------------------------------------------------.

// ListIssueIterationEventsInput defines parameters for listing issue iteration events.
type ListIssueIterationEventsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	OrderBy   string               `json:"order_by,omitempty" jsonschema:"Column to order results by (e.g. id)"`
	Sort      string               `json:"sort,omitempty" jsonschema:"Sort direction: asc or desc"`
	toolutil.PaginationInput
}

// GetIssueIterationEventInput defines parameters for getting a single issue iteration event.
type GetIssueIterationEventInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID         int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	IterationEventID int64                `json:"iteration_event_id" jsonschema:"Iteration event ID,required"`
}

// ---------------------------------------------------------------------------
// Input types — Weight Events
// ---------------------------------------------------------------------------.

// ListIssueWeightEventsInput defines parameters for listing issue weight events.
type ListIssueWeightEventsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	OrderBy   string               `json:"order_by,omitempty" jsonschema:"Column to order results by (e.g. id)"`
	Sort      string               `json:"sort,omitempty" jsonschema:"Sort direction: asc or desc"`
	toolutil.PaginationInput
}

// ---------------------------------------------------------------------------
// Output types — Iteration Events
// ---------------------------------------------------------------------------.

// IterationEventOutput represents a resource iteration event.
type IterationEventOutput struct {
	toolutil.HintableOutput
	ID           int64            `json:"id"`
	Action       string           `json:"action"`
	CreatedAt    string           `json:"created_at"`
	ResourceType string           `json:"resource_type"`
	ResourceID   int64            `json:"resource_id"`
	User         *EventUserOutput `json:"user,omitempty"`
	Iteration    *IterationOutput `json:"iteration,omitempty"`
}

// ListIterationEventsOutput wraps a list of iteration events.
type ListIterationEventsOutput struct {
	toolutil.HintableOutput
	Events     []IterationEventOutput    `json:"events"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ---------------------------------------------------------------------------
// Output types — Weight Events
// ---------------------------------------------------------------------------.

// WeightEventOutput represents a resource weight event.
// The weight entity is the odd one among the resource-event entities: its
// siblings (iteration, state and milestone events) do expose resource_type and
// resource_id, and ee/lib/api/entities/resource_weight_event.rb exposes exactly
// id, user, created_at, issue_id and weight. client-go's WeightEvent carries
// the other three anyway, copied from those siblings, so publishing them here
// asserted an empty type, a zero id and an empty state on every event.
type WeightEventOutput struct {
	ID        int64            `json:"id"`
	CreatedAt string           `json:"created_at"`
	IssueID   int64            `json:"issue_id"`
	Weight    *int64           `json:"weight"`
	User      *EventUserOutput `json:"user,omitempty"`
}

// ListWeightEventsOutput wraps a list of weight events.
type ListWeightEventsOutput struct {
	toolutil.HintableOutput
	Events     []WeightEventOutput       `json:"events"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ---------------------------------------------------------------------------
// Handlers — Iteration Events
// ---------------------------------------------------------------------------.

// ListIssueIterationEvents lists iteration events for an issue.
func ListIssueIterationEvents(ctx context.Context, client *gitlabclient.Client, input ListIssueIterationEventsInput) (ListIterationEventsOutput, error) {
	if input.ProjectID == "" {
		return ListIterationEventsOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.IssueIID <= 0 {
		return ListIterationEventsOutput{}, toolutil.ErrRequiredInt64("gitlab_issue_iteration_event_list", "issue_iid")
	}
	opts := &gl.ListIterationEventsOptions{}
	applyEventListOptions(&opts.ListOptions, input.OrderBy, input.Sort, input.PaginationInput)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	events, resp, err := client.GL().ResourceIterationEvents.ListIssueIterationEvents(string(input.ProjectID), input.IssueIID, opts, gl.WithContext(ctx))
	if err != nil {
		return ListIterationEventsOutput{}, toolutil.WrapErrWithStatusHint("gitlab_issue_iteration_event_list", err, http.StatusNotFound,
			"iteration events require GitLab Premium/Ultimate. Verify the project tier and that issue_iid exists")
	}
	out := toIterationEventsOutput(events, resp)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// GetIssueIterationEvent gets a single iteration event for an issue.
func GetIssueIterationEvent(ctx context.Context, client *gitlabclient.Client, input GetIssueIterationEventInput) (IterationEventOutput, error) {
	if input.ProjectID == "" {
		return IterationEventOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.IssueIID <= 0 {
		return IterationEventOutput{}, toolutil.ErrRequiredInt64("gitlab_issue_iteration_event_get", "issue_iid")
	}
	if input.IterationEventID <= 0 {
		return IterationEventOutput{}, toolutil.ErrRequiredInt64("gitlab_issue_iteration_event_get", "iteration_event_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	event, _, err := client.GL().ResourceIterationEvents.GetIssueIterationEvent(string(input.ProjectID), input.IssueIID, input.IterationEventID, gl.WithContext(ctx))
	if err != nil {
		return IterationEventOutput{}, toolutil.WrapErrWithStatusHint("gitlab_issue_iteration_event_get", err, http.StatusNotFound,
			"iteration events require Premium/Ultimate. Verify iteration_event_id with issue.event_issue_iteration_list")
	}
	out := toIterationEventOutput(event)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ---------------------------------------------------------------------------
// Handlers — Weight Events
// ---------------------------------------------------------------------------.

// ListIssueWeightEvents lists weight events for an issue.
func ListIssueWeightEvents(ctx context.Context, client *gitlabclient.Client, input ListIssueWeightEventsInput) (ListWeightEventsOutput, error) {
	if input.ProjectID == "" {
		return ListWeightEventsOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.IssueIID <= 0 {
		return ListWeightEventsOutput{}, toolutil.ErrRequiredInt64("gitlab_issue_weight_event_list", "issue_iid")
	}
	opts := &gl.ListWeightEventsOptions{}
	applyEventListOptions(&opts.ListOptions, input.OrderBy, input.Sort, input.PaginationInput)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	events, resp, err := client.GL().ResourceWeightEvents.ListIssueWeightEvents(string(input.ProjectID), input.IssueIID, opts, gl.WithContext(ctx))
	if err != nil {
		return ListWeightEventsOutput{}, toolutil.WrapErrWithStatusHint("gitlab_issue_weight_event_list", err, http.StatusNotFound,
			"weight events require GitLab Premium/Ultimate. Verify the project tier and that issue_iid exists")
	}
	return toWeightEventsOutput("gitlab_issue_weight_event_list", events, resp, captured)
}

// weightEventPathFormat is the route that reads one weight event of an
// issue, with the project's escaped ID or path, the issue's IID and the
// event's ID in its segments. client-go lists an issue's weight events and
// reads none of them, so the request is built here.
const weightEventPathFormat = "projects/%s/issues/%d/resource_weight_events/%d"

// GetIssueWeightEventInput defines parameters for getting a single issue
// weight event.
type GetIssueWeightEventInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id"      jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID      int64                `json:"issue_iid"       jsonschema:"Issue internal ID,required"`
	WeightEventID int64                `json:"weight_event_id" jsonschema:"Weight event ID, from issue.event_issue_weight_list,required"`
}

// GetIssueWeightEvent reads one weight event of an issue, through GET
// /projects/:id/issues/:eventable_id/resource_weight_events/:event_id, the
// weight read off the captured answer for the reason capturedWeight gives.
func GetIssueWeightEvent(ctx context.Context, client *gitlabclient.Client, input GetIssueWeightEventInput) (WeightEventOutput, error) {
	const op = "gitlab_issue_weight_event_get"
	if err := toolutil.RequireProjectItem(ctx, op, input.ProjectID, "issue_iid", input.IssueIID); err != nil {
		return WeightEventOutput{}, err
	}
	if input.WeightEventID <= 0 {
		return WeightEventOutput{}, toolutil.ErrRequiredInt64(op, "weight_event_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(weightEventPathFormat, gl.PathEscape(string(input.ProjectID)), input.IssueIID, input.WeightEventID)
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return WeightEventOutput{}, toolutil.WrapErr(op, err)
	}
	event := new(gl.WeightEvent)
	if _, err = client.GL().Do(req, event); err != nil {
		return WeightEventOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"weight events require GitLab Premium/Ultimate. Verify weight_event_id with issue.event_issue_weight_list")
	}
	var weight capturedWeight
	if err = captured.Decode(&weight); err != nil {
		return WeightEventOutput{}, toolutil.WrapErr(op, err)
	}
	out := toWeightEventOutput(event, weight)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ---------------------------------------------------------------------------
// Converters — Iteration Events
// ---------------------------------------------------------------------------.

func toIterationEventOutput(e *gl.IterationEvent) IterationEventOutput {
	if e == nil {
		return IterationEventOutput{}
	}
	out := IterationEventOutput{
		ID:           e.ID,
		Action:       e.Action,
		ResourceType: e.ResourceType,
		ResourceID:   e.ResourceID,
		User:         eventUserOutput(e.User),
		Iteration:    iterationOutput(e.Iteration),
	}
	out.CreatedAt = toolutil.RFC3339Ptr(e.CreatedAt)
	return out
}

func toIterationEventsOutput(events []*gl.IterationEvent, resp *gl.Response) ListIterationEventsOutput {
	out := ListIterationEventsOutput{
		Events:     make([]IterationEventOutput, 0, len(events)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for _, e := range events {
		out.Events = append(out.Events, toIterationEventOutput(e))
	}
	return out
}

// ---------------------------------------------------------------------------
// Converters — Weight Events
// ---------------------------------------------------------------------------.

// capturedWeight is the weight a weight event carries, as GitLab sends it:
// null for an event that took the issue's weight away, which client-go's
// WeightEvent decodes as int64 and so reads as a weight of 0. Read from the
// captured response (ADR-0021).
type capturedWeight struct {
	Weight *int64 `json:"weight"`
}

// capturedWeights reads each event's weight off the captured list answer, in
// order, the count held to what the SDK decoded.
func capturedWeights(captured *gitlabclient.ResponseCapture, decoded int) ([]capturedWeight, error) {
	var weights []capturedWeight
	if err := captured.Decode(&weights); err != nil {
		return nil, err
	}
	if len(weights) != decoded {
		return nil, fmt.Errorf("the captured answer holds %d weight events and the SDK decoded %d", len(weights), decoded)
	}
	return weights, nil
}

func toWeightEventOutput(e *gl.WeightEvent, weight capturedWeight) WeightEventOutput {
	if e == nil {
		return WeightEventOutput{}
	}
	out := WeightEventOutput{
		ID:      e.ID,
		IssueID: e.IssueID,
		Weight:  weight.Weight,
		User:    eventUserOutput(e.User),
	}
	out.CreatedAt = toolutil.RFC3339Ptr(e.CreatedAt)
	return out
}

// toWeightEventsOutput converts a page of weight events, each with the weight
// its captured answer carried, or reports under op an answer the reader
// cannot hold.
func toWeightEventsOutput(op string, events []*gl.WeightEvent, resp *gl.Response, captured *gitlabclient.ResponseCapture) (ListWeightEventsOutput, error) {
	weights, err := capturedWeights(captured, len(events))
	if err != nil {
		return ListWeightEventsOutput{}, toolutil.WrapErr(op, err)
	}
	out := ListWeightEventsOutput{
		Events:     make([]WeightEventOutput, 0, len(events)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, e := range events {
		out.Events = append(out.Events, toWeightEventOutput(e, weights[i]))
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ---------------------------------------------------------------------------
// Markdown formatters
// ---------------------------------------------------------------------------.
