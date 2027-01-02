// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epics

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// epicTodoPathFormat is the route lib/api/todos.rb mounts for the epic
// issuable of GitLab's Enterprise Edition, by the epic's iid. client-go
// models the issue and merge request routes and not this one.
const epicTodoPathFormat = "groups/%s/epics/%d/todo"

// epicTodoNotFoundHint is the hint a refused to-do carries.
const epicTodoNotFoundHint = "verify full_path and epic_iid with group.epic_list; epics need GitLab Premium or Ultimate, and GitLab answers 404 for an epic the caller cannot read"

// TodoInput names the epic to raise a to-do on.
type TodoInput struct {
	FullPath toolutil.StringOrInt `json:"full_path" jsonschema:"Full path or numeric ID of the group the epic belongs to,required"`
	IID      int64                `json:"epic_iid" jsonschema:"Epic IID within the group,required"`
}

// TodoOutput is the to-do raised on an epic, as lib/api/entities/todo.rb
// presents it, or the answer that the caller already had one.
//
// GitLab answers 304 Not Modified, with no body, when the caller already has
// a pending to-do on the epic. That is the outcome the caller asked for, so it
// is answered as AlreadyPending rather than as an error, with the epic it
// names and none of the to-do's own keys, which GitLab did not send.
type TodoOutput struct {
	toolutil.HintableOutput
	AlreadyPending bool                           `json:"already_pending"`
	FullPath       string                         `json:"full_path"`
	EpicIID        int64                          `json:"epic_iid"`
	ID             int64                          `json:"id,omitempty"`
	ActionName     string                         `json:"action_name,omitempty"`
	TargetType     string                         `json:"target_type,omitempty"`
	TargetTitle    string                         `json:"target_title,omitempty"`
	TargetURL      string                         `json:"target_url,omitempty"`
	Group          *toolutil.NamespaceBasicOutput `json:"group,omitempty"`
	Author         *toolutil.UserBasicOutput      `json:"author,omitempty"`
	Body           string                         `json:"body,omitempty"`
	State          string                         `json:"state,omitempty"`
	CreatedAt      string                         `json:"created_at,omitempty"`
	UpdatedAt      string                         `json:"updated_at,omitempty"`
}

// CreateTodo raises a to-do for the caller on an epic, through POST
// /groups/:id/epics/:epic_iid/todo.
func CreateTodo(ctx context.Context, client *gitlabclient.Client, input TodoInput) (TodoOutput, error) {
	const op = "epic_todo_create"
	if err := requireRelatedEpic(ctx, op, input.FullPath, input.IID); err != nil {
		return TodoOutput{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(http.MethodPost, fmt.Sprintf(epicTodoPathFormat, gl.PathEscape(string(input.FullPath)), input.IID), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return TodoOutput{}, toolutil.WrapErr(op, err)
	}
	todo := new(gl.Todo)
	resp, err := client.GL().Do(req, todo)
	if resp != nil && resp.Response != nil && resp.StatusCode == http.StatusNotModified {
		return TodoOutput{AlreadyPending: true, FullPath: string(input.FullPath), EpicIID: input.IID}, nil
	}
	if err != nil {
		return TodoOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, epicTodoNotFoundHint)
	}
	extra, err := toolutil.CapturedTodo(captured)
	if err != nil {
		return TodoOutput{}, toolutil.WrapErr(op, err)
	}
	out := TodoOutput{
		FullPath:   string(input.FullPath),
		EpicIID:    input.IID,
		ID:         todo.ID,
		ActionName: string(todo.ActionName),
		TargetType: string(todo.TargetType),
		TargetURL:  todo.TargetURL,
		Group:      toolutil.NamespaceBasicFrom(todo.Group),
		Author:     toolutil.UserBasicFrom(todo.Author, extra.Author),
		Body:       todo.Body,
		State:      todo.State,
		CreatedAt:  toolutil.RFC3339Ptr(todo.CreatedAt),
		UpdatedAt:  toolutil.RFC3339Ptr(todo.UpdatedAt),
	}
	if todo.Target != nil {
		out.TargetTitle = todo.Target.Title
	}
	return out, nil
}
