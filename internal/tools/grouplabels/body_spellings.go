// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package grouplabels

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// groupLabelsPath is PUT and DELETE /groups/:id/labels, the spelling that
// names the label in the body rather than the path. GitLab mounts it beside
// the path spelling, and since its master of 2026-12-01 (after the 19.6
// release the live record holds) marks both routes deprecated in
// lib/api/group_labels.rb, pointing at PUT and DELETE
// /groups/:id/labels/:name, which group.group_label_update and
// group.group_label_delete send and which take a name or an ID.
const groupLabelsPath = "groups/%s/labels"

// The operations the two body spellings report under.
const (
	opUpdateByBody = "groupLabelUpdateByBody"
	opDeleteByName = "groupLabelDeleteByName"
)

// UpdateByBodyInput changes a group label named in the body, by its ID or
// its name, exactly one of the two.
type UpdateByBodyInput struct {
	GroupID     toolutil.StringOrInt `json:"group_id"              jsonschema:"Group ID or URL-encoded path,required"`
	LabelID     *int64               `json:"label_id,omitempty"    jsonschema:"Numeric ID of the label to update. Send exactly one of label_id or name"`
	Name        string               `json:"name,omitempty"        jsonschema:"Current name of the label to update. Send exactly one of label_id or name"`
	NewName     string               `json:"new_name,omitempty"    jsonschema:"New label name"`
	Color       string               `json:"color,omitempty"       jsonschema:"New label color in hex format"`
	Description *string              `json:"description,omitempty" jsonschema:"New label description. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Archived    *bool                `json:"archived,omitempty"    jsonschema:"Set true to archive, false to unarchive"`
}

// updateByBodyBody is the body of the update: client-go's options, which name
// the label by its name alone, and the label_id they do not model.
type updateByBodyBody struct {
	gl.UpdateGroupLabelOptions
	LabelID *int64 `url:"label_id,omitempty" json:"label_id,omitempty"`
}

// DeleteByNameInput names the group label to delete by its name in the body.
type DeleteByNameInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Name    string               `json:"name"     jsonschema:"Name of the label to delete,required"`
}

// labelSelectorError refuses an update that names both a label ID and a
// name, or neither, before anything is sent: GitLab declares exactly_one_of
// :label_id, :name on the route. A name of blanks beside a label ID counts as
// a name, since the request would carry it: only a name left empty leaves
// the label ID alone.
func labelSelectorError(labelID *int64, name string) error {
	if labelID != nil && name != "" {
		return fmt.Errorf("%s: send exactly one of label_id or name, not both", opUpdateByBody)
	}
	if labelID == nil && strings.TrimSpace(name) == "" {
		return fmt.Errorf("%s: exactly one of label_id or name is required", opUpdateByBody)
	}
	return nil
}

// UpdateByBody changes a group label named in the body, through PUT
// /groups/:id/labels. client-go sends this spelling with a nil label but
// names the label by its name alone, so the request is built here, with the
// label_id GitLab also accepts.
func UpdateByBody(ctx context.Context, client *gitlabclient.Client, input UpdateByBodyInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.GroupID == "" {
		return Output{}, errors.New(opUpdateByBody + ": group_id is required")
	}
	if err := labelSelectorError(input.LabelID, input.Name); err != nil {
		return Output{}, err
	}
	body := updateByBodyBody{LabelID: input.LabelID}
	if input.Name != "" {
		body.Name = new(input.Name)
	}
	if input.NewName != "" {
		body.NewName = new(input.NewName)
	}
	if input.Color != "" {
		body.Color = new(input.Color)
	}
	body.Description = input.Description
	body.Archived = input.Archived

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(groupLabelsPath, gl.PathEscape(string(input.GroupID)))
	req, err := client.GL().NewRequest(http.MethodPut, path, &body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, toolutil.WrapErrWithMessage(opUpdateByBody, err)
	}
	var label gl.GroupLabel
	if _, err = client.GL().Do(req, &label); err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint(opUpdateByBody, err, http.StatusBadRequest,
			"name exactly one label by label_id or name, and change at least one of new_name, color, description or archived; new_name must be unique within the group and color a 6-digit hex string with leading #")
	}
	return capturedOutput(opUpdateByBody, &label, captured)
}

// DeleteByName deletes a group label named in the body, through DELETE
// /groups/:id/labels, which client-go sends for a nil label with the name in
// its options.
func DeleteByName(ctx context.Context, client *gitlabclient.Client, input DeleteByNameInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.GroupID == "" {
		return errors.New(opDeleteByName + ": group_id is required")
	}
	if strings.TrimSpace(input.Name) == "" {
		return toolutil.ErrRequiredString(opDeleteByName, "name")
	}
	_, err := client.GL().GroupLabels.DeleteGroupLabel(string(input.GroupID), nil, &gl.DeleteGroupLabelOptions{Name: new(input.Name)}, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return toolutil.WrapErrWithHint(opDeleteByName, err, "deleting group labels requires the Maintainer or Owner role")
		}
		return toolutil.WrapErrWithStatusHint(opDeleteByName, err, http.StatusNotFound, "verify the label's name with group.group_label_list; it is matched exactly")
	}
	return nil
}
