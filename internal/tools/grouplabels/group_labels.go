// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package grouplabels

import (
	"context"
	"errors"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/labeldata"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ListInput defines parameters for listing labels in a GitLab group.
type ListInput struct {
	GroupID                 toolutil.StringOrInt `json:"group_id"                          jsonschema:"Group ID or URL-encoded path,required"`
	Search                  string               `json:"search,omitempty"                  jsonschema:"Filter labels by keyword search"`
	WithCounts              bool                 `json:"with_counts,omitempty"             jsonschema:"Include issue and merge request counts"`
	IncludeAncestorGroups   *bool                `json:"include_ancestor_groups,omitempty"  jsonschema:"Include labels from ancestor groups (default true). Pass false to leave them out"`
	IncludeDescendantGroups bool                 `json:"include_descendant_groups,omitempty" jsonschema:"Include labels from descendant groups"`
	OnlyGroupLabels         *bool                `json:"only_group_labels,omitempty"       jsonschema:"Only return group-level labels (default true). Pass false to include the labels of the group's projects"`
	Archived                *bool                `json:"archived,omitempty"                jsonschema:"Filter by archived state: true returns only archived labels, false only active labels. Omit for both"`
	toolutil.PaginationInput
}

// GetInput defines parameters for retrieving a single group label.
type GetInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	LabelID toolutil.StringOrInt `json:"label_id" jsonschema:"Label ID or name,required"`

	IncludeAncestorGroups   *bool `json:"include_ancestor_groups,omitempty"   jsonschema:"Also find a label of the groups above this one (default true)"`
	IncludeDescendantGroups *bool `json:"include_descendant_groups,omitempty" jsonschema:"Also find a label of the groups below this one (default false)"`
	OnlyGroupLabels         *bool `json:"only_group_labels,omitempty"         jsonschema:"Look among group labels alone (default true). false also finds a label of this group's projects, and of the projects of the groups below with include_descendant_groups"`
}

// CreateInput defines parameters for creating a group label.
type CreateInput struct {
	GroupID     toolutil.StringOrInt `json:"group_id"              jsonschema:"Group ID or URL-encoded path,required"`
	Name        string               `json:"name"                  jsonschema:"Label name,required"`
	Color       string               `json:"color"                 jsonschema:"Label color in hex format (e.g. #FF0000),required"`
	Description string               `json:"description,omitempty" jsonschema:"Label description"`
	Archived    *bool                `json:"archived,omitempty"    jsonschema:"Whether to create the label in archived state"`
}

// UpdateInput defines parameters for updating a group label. Like
// [CreateInput] it offers no priority: neither group label route declares
// one, and GitLab's label helper applies a priority to a project label only
// (issue 1306).
type UpdateInput struct {
	GroupID     toolutil.StringOrInt `json:"group_id"              jsonschema:"Group ID or URL-encoded path,required"`
	LabelID     toolutil.StringOrInt `json:"label_id"              jsonschema:"Label ID or name,required"`
	NewName     string               `json:"new_name,omitempty"    jsonschema:"New label name"`
	Color       string               `json:"color,omitempty"       jsonschema:"New label color in hex format"`
	Description *string              `json:"description,omitempty" jsonschema:"New label description. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Archived    *bool                `json:"archived,omitempty"    jsonschema:"Set true to archive, false to unarchive"`
}

// DeleteInput defines parameters for deleting a group label.
type DeleteInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	LabelID toolutil.StringOrInt `json:"label_id" jsonschema:"Label ID or name,required"`
}

// SubscribeInput defines parameters for subscribing/unsubscribing to a group label.
type SubscribeInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	LabelID toolutil.StringOrInt `json:"label_id" jsonschema:"Label ID or name,required"`
}

// Output represents a single group label.
type Output = labeldata.Output

// ListOutput holds a paginated list of group labels.
type ListOutput struct {
	toolutil.HintableOutput
	Labels     []Output                  `json:"labels"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// List retrieves a paginated list of labels for a GitLab group.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.GroupID == "" {
		return ListOutput{}, errors.New("groupLabelList: group_id is required")
	}

	opts := labeldata.NewGroupListOptions(input.Page, input.PerPage, input.Search, input.WithCounts, input.IncludeAncestorGroups, input.IncludeDescendantGroups, input.OnlyGroupLabels)
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Archived != nil {
		opts.Archived = input.Archived
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	labels, resp, err := client.GL().GroupLabels.ListGroupLabels(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("groupLabelList", err, http.StatusNotFound,
			"verify group_id with group.get")
	}
	extras, err := toolutil.CapturedLabels(captured, len(labels))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("groupLabelList", err)
	}

	out := make([]Output, len(labels))
	for i, l := range labels {
		out[i] = labeldata.GroupListOutput(l, extras[i], input.WithCounts)
	}
	return ListOutput{Labels: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// Get retrieves a single group label by ID or name.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.GroupID == "" {
		return Output{}, errors.New("groupLabelGet: group_id is required")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	l, _, err := client.GL().GroupLabels.GetGroupLabel(string(input.GroupID), string(input.LabelID), gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
			"include_ancestor_groups":   input.IncludeAncestorGroups,
			"include_descendant_groups": input.IncludeDescendantGroups,
			"only_group_labels":         input.OnlyGroupLabels,
		}))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("groupLabelGet", err, http.StatusNotFound,
			"verify label_id (numeric ID or name) with group.group_label_list; label names are case-sensitive")
	}
	return capturedOutput("groupLabelGet", l, captured)
}

// Create creates a new label in a GitLab group.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.GroupID == "" {
		return Output{}, errors.New("groupLabelCreate: group_id is required")
	}
	opts := &gl.CreateGroupLabelOptions{
		Name:  new(input.Name),
		Color: new(input.Color),
	}
	if input.Description != "" {
		opts.Description = new(input.Description)
	}
	if input.Archived != nil {
		opts.Archived = input.Archived
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	l, _, err := client.GL().GroupLabels.CreateGroupLabel(string(input.GroupID), opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("groupLabelCreate", err, http.StatusBadRequest,
			"name must be unique within the group; color must be a 6-digit hex string with leading # (e.g. #FF0000); creating group labels requires Reporter role or higher")
	}
	return capturedOutput("groupLabelCreate", l, captured)
}

// Update modifies an existing group label. Only non-empty fields are applied.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.GroupID == "" {
		return Output{}, errors.New("groupLabelUpdate: group_id is required")
	}
	opts := &gl.UpdateGroupLabelOptions{}
	if input.NewName != "" {
		opts.NewName = new(input.NewName)
	}
	if input.Color != "" {
		opts.Color = new(input.Color)
	}
	// Presence decides, never emptiness: an empty description is the caller
	// removing it (issue 1306).
	opts.Description = input.Description
	if input.Archived != nil {
		opts.Archived = input.Archived
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	l, _, err := client.GL().GroupLabels.UpdateGroupLabel(string(input.GroupID), string(input.LabelID), opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("groupLabelUpdate", err, http.StatusBadRequest,
			"new_name must be unique within the group; color must be a 6-digit hex string with leading #; verify label_id with group.group_label_list")
	}
	return capturedOutput("groupLabelUpdate", l, captured)
}

// Delete removes a label from a GitLab group.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.GroupID == "" {
		return errors.New("groupLabelDelete: group_id is required")
	}
	_, err := client.GL().GroupLabels.DeleteGroupLabel(string(input.GroupID), string(input.LabelID), &gl.DeleteGroupLabelOptions{}, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("groupLabelDelete", err, http.StatusForbidden,
			"deleting group labels requires Maintainer or Owner role")
	}
	return nil
}

// Subscribe subscribes the authenticated user to a group label.
func Subscribe(ctx context.Context, client *gitlabclient.Client, input SubscribeInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.GroupID == "" {
		return Output{}, errors.New("groupLabelSubscribe: group_id is required")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	l, _, err := client.GL().GroupLabels.SubscribeToGroupLabel(string(input.GroupID), string(input.LabelID), gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("groupLabelSubscribe", err, http.StatusNotModified,
			"the user is already subscribed to this label")
	}
	return capturedOutput("groupLabelSubscribe", l, captured)
}

// Unsubscribe removes the authenticated user's subscription from a group label.
func Unsubscribe(ctx context.Context, client *gitlabclient.Client, input SubscribeInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.GroupID == "" {
		return errors.New("groupLabelUnsubscribe: group_id is required")
	}
	_, err := client.GL().GroupLabels.UnsubscribeFromGroupLabel(string(input.GroupID), string(input.LabelID), gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("groupLabelUnsubscribe", err, http.StatusNotModified,
			"the user is not subscribed to this label")
	}
	return nil
}

// toOutput converts a GitLab API [gl.GroupLabel] to MCP output format, and
// passes on the field the capture read beside the SDK.
func toOutput(label *gl.GroupLabel, extra toolutil.LabelExtra) Output {
	return labeldata.GroupOutput(label, extra)
}

// capturedOutput converts one label with what its captured answer carries
// beside the SDK's decode, or reports the answer the type cannot hold.
func capturedOutput(op string, label *gl.GroupLabel, captured *gitlabclient.ResponseCapture) (Output, error) {
	extra, err := toolutil.CapturedLabel(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	return toOutput(label, extra), nil
}
