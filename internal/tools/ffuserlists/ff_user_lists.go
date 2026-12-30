// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package ffuserlists

import (
	"context"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// hintMinimumRole ends the role of a refused user list call: a project may ask
// for a role above Developer, and only where GitLab enforces the setting. It
// then refuses reading a user list as well as writing one, while reading a
// feature flag stays open.
const hintMinimumRole = ", or the minimum role feature_flags.feature_flag_settings_get answers where GitLab enforces it"

// ──────────────────────────────────────────────
// Output types
// ──────────────────────────────────────────────.

// Output represents a single feature flag user list.
type Output struct {
	toolutil.HintableOutput
	ID        int64  `json:"id"`
	IID       int64  `json:"iid"`
	ProjectID int64  `json:"project_id"`
	Name      string `json:"name"`
	UserXIDs  string `json:"user_xids"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	// Path and EditPath are where the list lives in GitLab's own interface.
	Path     string `json:"path,omitempty"`
	EditPath string `json:"edit_path,omitempty"`
}

// ListOutput represents a paginated list of feature flag user lists.
type ListOutput struct {
	toolutil.HintableOutput
	UserLists  []Output                  `json:"user_lists"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ──────────────────────────────────────────────
// Input types
// ──────────────────────────────────────────────.

// ListInput contains parameters for listing feature flag user lists.
type ListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	Search    string               `json:"search,omitempty" jsonschema:"Search by name"`
	toolutil.PaginationInput
}

// GetInput contains parameters for getting a feature flag user list.
type GetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	IID       int64                `json:"user_list_iid" jsonschema:"Feature flag user list internal ID returned by list or create. Do not use the user list name,required"`
}

// CreateInput contains parameters for creating a feature flag user list.
type CreateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	Name      string               `json:"name" jsonschema:"User list name,required"`
	UserXIDs  string               `json:"user_xids" jsonschema:"Comma-separated list of user external IDs,required"`
}

// UpdateInput contains parameters for updating a feature flag user list.
type UpdateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	IID       int64                `json:"user_list_iid" jsonschema:"Feature flag user list internal ID returned by list or create. Do not use the user list name,required"`
	Name      string               `json:"name,omitempty" jsonschema:"New user list name"`
	// UserXIDs is a pointer so the empty string that takes every user off
	// the list is told from a list left alone (issue 1306).
	UserXIDs *string `json:"user_xids,omitempty" jsonschema:"Comma-separated list of user external IDs. Pass an empty string to take every user off the list. Omit the field to leave it untouched"`
}

// DeleteInput contains parameters for deleting a feature flag user list.
type DeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or path,required"`
	IID       int64                `json:"user_list_iid" jsonschema:"Feature flag user list internal ID returned by list or create. Do not use the user list name,required"`
}

// ──────────────────────────────────────────────
// Handlers
// ──────────────────────────────────────────────.

// ListUserLists lists feature flag user lists for a project.
func ListUserLists(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if input.ProjectID == "" {
		return ListOutput{}, toolutil.WrapErrWithMessage("ff_user_list_list", toolutil.ErrFieldRequired("project_id"))
	}
	opts := &gl.ListFeatureFlagUserListsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Search != "" {
		opts.Search = input.Search
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	lists, resp, err := client.GL().FeatureFlagUserLists.ListFeatureFlagUserLists(
		string(input.ProjectID), opts, gl.WithContext(ctx),
	)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return ListOutput{}, toolutil.WrapErrWithHint("ff_user_list_list", err,
				"reading feature flag user lists requires the Developer role or higher"+hintMinimumRole+"; feature flags must also be turned on for the project")
		}
		return ListOutput{}, toolutil.WrapErrWithStatusHint("ff_user_list_list", err, http.StatusNotFound,
			"verify the project exists with project.get")
	}
	extras, err := toolutil.CapturedFeatureFlagUserLists(captured, len(lists))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("ff_user_list_list", err)
	}
	out := ListOutput{
		UserLists:  make([]Output, 0, len(lists)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, l := range lists {
		out.UserLists = append(out.UserLists, convertUserList(l, extras[i]))
	}
	return out, nil
}

// GetUserList gets a single feature flag user list by IID.
func GetUserList(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.WrapErrWithMessage("ff_user_list_get", toolutil.ErrFieldRequired("project_id"))
	}
	if input.IID == 0 {
		return Output{}, toolutil.WrapErrWithMessage("ff_user_list_get", toolutil.ErrFieldRequired("user_list_iid"))
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	l, _, err := client.GL().FeatureFlagUserLists.GetFeatureFlagUserList(
		string(input.ProjectID), input.IID, gl.WithContext(ctx),
	)
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return Output{}, toolutil.WrapErrWithHint("ff_user_list_get", err,
				"reading a feature flag user list requires the Developer role or higher"+hintMinimumRole+"; feature flags must also be turned on for the project")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("ff_user_list_get", err, http.StatusNotFound,
			"verify user_list_iid with feature_flags.ff_user_list_list. User lists are scoped per project")
	}
	extra, err := toolutil.CapturedFeatureFlagUserList(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("ff_user_list_get", err)
	}
	return convertUserList(l, extra), nil
}

// CreateUserList creates a new feature flag user list.
func CreateUserList(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.WrapErrWithMessage("ff_user_list_create", toolutil.ErrFieldRequired("project_id"))
	}
	if input.Name == "" {
		return Output{}, toolutil.WrapErrWithMessage("ff_user_list_create", toolutil.ErrFieldRequired("name"))
	}
	opts := &gl.CreateFeatureFlagUserListOptions{
		Name:     input.Name,
		UserXIDs: input.UserXIDs,
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	l, _, err := client.GL().FeatureFlagUserLists.CreateFeatureFlagUserList(
		string(input.ProjectID), opts, gl.WithContext(ctx),
	)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint("ff_user_list_create", err,
				"creating feature flag user lists requires the Developer role or higher"+hintMinimumRole)
		}
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint("ff_user_list_create", err,
				"name must be unique within the project; user_xids must be a comma-separated list of external user IDs")
		}
		return Output{}, toolutil.WrapErrWithMessage("ff_user_list_create", err)
	}
	extra, err := toolutil.CapturedFeatureFlagUserList(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("ff_user_list_create", err)
	}
	return convertUserList(l, extra), nil
}

// UpdateUserList updates an existing feature flag user list.
func UpdateUserList(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.WrapErrWithMessage("ff_user_list_update", toolutil.ErrFieldRequired("project_id"))
	}
	if input.IID == 0 {
		return Output{}, toolutil.WrapErrWithMessage("ff_user_list_update", toolutil.ErrFieldRequired("user_list_iid"))
	}
	// client-go types the users as a string tagged omitempty, so the empty
	// one that empties the list (measured on 19.5.0-ee) is written into the
	// body through a request option (issue 1306).
	opts := &gl.UpdateFeatureFlagUserListOptions{Name: input.Name}
	var emptied toolutil.BodyEdit
	if input.UserXIDs != nil {
		opts.UserXIDs = *input.UserXIDs
		if *input.UserXIDs == "" {
			emptied.Set = map[string]any{"user_xids": ""}
		}
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	l, _, err := client.GL().FeatureFlagUserLists.UpdateFeatureFlagUserList(
		string(input.ProjectID), input.IID, opts, gl.WithContext(ctx), toolutil.EditJSONBody(emptied),
	)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return Output{}, toolutil.WrapErrWithHint("ff_user_list_update", err,
				"updating feature flag user lists requires the Developer role or higher"+hintMinimumRole)
		}
		return Output{}, toolutil.WrapErrWithStatusHint("ff_user_list_update", err, http.StatusNotFound,
			"verify user_list_iid with feature_flags.ff_user_list_list")
	}
	extra, err := toolutil.CapturedFeatureFlagUserList(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("ff_user_list_update", err)
	}
	return convertUserList(l, extra), nil
}

// DeleteUserList deletes a feature flag user list.
func DeleteUserList(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.ProjectID == "" {
		return toolutil.WrapErrWithMessage("ff_user_list_delete", toolutil.ErrFieldRequired("project_id"))
	}
	if input.IID == 0 {
		return toolutil.WrapErrWithMessage("ff_user_list_delete", toolutil.ErrFieldRequired("user_list_iid"))
	}
	_, err := client.GL().FeatureFlagUserLists.DeleteFeatureFlagUserList(
		string(input.ProjectID), input.IID, gl.WithContext(ctx),
	)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return toolutil.WrapErrWithHint("ff_user_list_delete", err,
				"deleting feature flag user lists requires the Developer role or higher"+hintMinimumRole+"; a list that a feature flag strategy uses cannot be deleted")
		}
		return toolutil.WrapErrWithStatusHint("ff_user_list_delete", err, http.StatusNotFound,
			"verify user_list_iid with feature_flags.ff_user_list_list")
	}
	return nil
}

// deleteUserListOutput deletes user list output and returns [toolutil.DeleteOutput].
func deleteUserListOutput(ctx context.Context, client *gitlabclient.Client, input DeleteInput) (toolutil.DeleteOutput, error) {
	if err := DeleteUserList(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: "success", Message: "Successfully deleted feature flag user list."}, nil
}

// ──────────────────────────────────────────────
// Converter
// ──────────────────────────────────────────────.

// convertUserList maps a GitLab feature flag user list into MCP output.
func convertUserList(l *gl.FeatureFlagUserList, extra toolutil.FeatureFlagUserListExtra) Output {
	out := Output{
		ID:        l.ID,
		IID:       l.IID,
		ProjectID: l.ProjectID,
		Name:      l.Name,
		UserXIDs:  l.UserXIDs,
		Path:      extra.Path,
		EditPath:  extra.EditPath,
	}
	if l.CreatedAt != nil {
		out.CreatedAt = l.CreatedAt.Format(time.RFC3339)
	}
	if l.UpdatedAt != nil {
		out.UpdatedAt = l.UpdatedAt.Format(time.RFC3339)
	}
	return out
}

// ──────────────────────────────────────────────
// Markdown formatters
// ──────────────────────────────────────────────.
