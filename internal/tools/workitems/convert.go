// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// convert.go changes the type of a work item, which GitLab does with a
// mutation of its own that client-go has no method for.

package workitems

import (
	"context"
	"errors"
	"strconv"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/epicworkitems"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opConvert names the conversion in the errors it returns.
const opConvert = "convert_work_item"

// hintConvert is what a refused conversion can be answered with: the two
// refusals GitLab gives are a type the namespace does not have or that
// nothing converts to, and a role that may not create items of it.
const hintConvert = "take work_item_type_id from issue.work_item_type_list for the same full_path. GitLab converts an item only to a type the namespace has enabled and the token's user may create there"

// mutationConvert changes a work item's type. It selects what every edition
// serves: the fragment client-go reads a work item with selects the licensed
// widgets too, which a Community Edition schema refuses.
const mutationConvert = `
mutation($id: WorkItemID!, $workItemTypeId: WorkItemsTypeID!) {
  workItemConvert(input: {id: $id, workItemTypeId: $workItemTypeId}) {
    workItem {
      id
      iid
      workItemType { id name }
      state
      title
      webUrl
      lockVersion
    }
    errors
  }
}
`

// ConvertInput is the input for changing the type of a work item.
type ConvertInput struct {
	FullPath       string `json:"full_path" jsonschema:"Full path of the project or group (e.g. my-group/my-project),required"`
	IID            int64  `json:"work_item_iid" jsonschema:"Work item IID,required"`
	WorkItemTypeID string `json:"work_item_type_id" jsonschema:"Global ID of the type to convert to (e.g. gid://gitlab/WorkItems::Type/5 for Task),required"`
}

// ConvertOutput is the converted work item: what names it, the type it has
// now and the version its next update can be locked to. The widgets of the
// new type are what issue.work_item_get reads.
type ConvertOutput struct {
	toolutil.HintableOutput
	ID             int64  `json:"id"`
	IID            int64  `json:"iid"`
	Type           string `json:"type" jsonschema:"Name of the type the work item has now"`
	WorkItemTypeID string `json:"work_item_type_id" jsonschema:"Global ID of the type the work item has now"`
	State          string `json:"state"`
	Title          string `json:"title"`
	WebURL         string `json:"web_url,omitempty"`
	LockVersion    *int64 `json:"lock_version,omitempty" jsonschema:"Version GitLab raises each time the work item is updated, 0 included as a valid version"`
}

// gqlConvertedItem is the work item [mutationConvert] selects.
type gqlConvertedItem struct {
	ID           string `json:"id"`
	IID          string `json:"iid"`
	WorkItemType struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"workItemType"`
	State       string `json:"state"`
	Title       string `json:"title"`
	WebURL      string `json:"webUrl"`
	LockVersion *int64 `json:"lockVersion"`
}

// gqlConvertResponse is what the conversion answers with. The payload is a
// pointer beside the top-level errors, because GitLab answers a conversion it
// refuses with HTTP 200, a null payload and the reason as a top-level error.
type gqlConvertResponse struct {
	Data struct {
		WorkItemConvert *struct {
			WorkItem *gqlConvertedItem `json:"workItem"`
			Errors   []string          `json:"errors"`
		} `json:"workItemConvert"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// Convert changes the type of a work item, such as an issue into a task.
func Convert(ctx context.Context, client *gitlabclient.Client, input ConvertInput) (ConvertOutput, error) {
	if input.FullPath == "" {
		return ConvertOutput{}, errors.New(opConvert + ": full_path is required")
	}
	if input.IID <= 0 {
		return ConvertOutput{}, toolutil.ErrRequiredInt64(opConvert, "work_item_iid")
	}
	if input.WorkItemTypeID == "" {
		return ConvertOutput{}, errors.New(opConvert + ": work_item_type_id is required. " + hintConvert)
	}
	gid, err := epicworkitems.ResolveWorkItemGID(ctx, client, input.FullPath, input.IID)
	if err != nil {
		return ConvertOutput{}, toolutil.WrapErrWithHint(opConvert, err,
			"verify full_path and work_item_iid with issue.work_item_list")
	}
	var resp gqlConvertResponse
	//gitlab:request mandatory: the conversion is the action itself, sent on every call that resolved its work item
	_, err = client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     mutationConvert,
		Variables: map[string]any{"id": gid, "workItemTypeId": input.WorkItemTypeID},
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return ConvertOutput{}, toolutil.WrapErrWithHint(opConvert, err, hintConvert)
	}
	item, err := convertedItem(client, resp)
	if err != nil {
		return ConvertOutput{}, err
	}
	return convertOutput(item), nil
}

// convertedItem is the work item a conversion answered with, or the error
// GitLab refused it with.
func convertedItem(client *gitlabclient.Client, resp gqlConvertResponse) (*gqlConvertedItem, error) {
	payload := resp.Data.WorkItemConvert
	if payload != nil {
		if err := toolutil.GraphQLMutationError(opConvert, payload.Errors); err != nil {
			return nil, toolutil.WrapErrWithHint(opConvert, err, hintConvert)
		}
		if payload.WorkItem != nil {
			return payload.WorkItem, nil
		}
		// The item was read with the same permission before the conversion,
		// so GitLab running it and answering no item is a grant that changed
		// in between, which the authority describes.
		missing := errors.New(opConvert + ": GitLab answered without the converted work item")
		return nil, client.Authority().UnconfirmedWrite(opConvert, "work item", missing)
	}
	if err := toolutil.GraphQLTopLevelError(opConvert, resp.Errors); err != nil {
		return nil, toolutil.WrapErrWithHint(opConvert, err, hintConvert)
	}
	return nil, errors.New(opConvert + ": GitLab answered with no workItemConvert payload")
}

// convertOutput maps the converted work item onto the output.
func convertOutput(item *gqlConvertedItem) ConvertOutput {
	out := ConvertOutput{
		Type:           item.WorkItemType.Name,
		WorkItemTypeID: item.WorkItemType.ID,
		State:          item.State,
		Title:          item.Title,
		WebURL:         item.WebURL,
		LockVersion:    item.LockVersion,
	}
	// Both are numbers GitLab writes as strings, the first inside a global
	// ID, and one it spelled otherwise leaves the zero value.
	_, out.ID, _ = toolutil.ParseGID(item.ID)
	out.IID, _ = strconv.ParseInt(item.IID, 10, 64)
	return out
}
