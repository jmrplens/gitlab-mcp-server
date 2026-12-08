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

// The two routes of an epic's state events, which lib/api/resource_state_events.rb
// mounts for the Epic eventable in GitLab's Enterprise Edition. Unlike the
// epic award, related epic and to-do routes they take the epic's ID, not its
// iid: GitLab answers 404 to an iid there. client-go's
// ResourceStateEventsService models the issue and merge request routes only.
const (
	epicStateEventsPathFormat = "groups/%s/epics/%d/resource_state_events"
	epicStateEventPathFormat  = "groups/%s/epics/%d/resource_state_events/%d"
)

// epicStateEventsHint is the hint a refused epic state or label event read
// carries. Both route families look the epic up with find_noteable(Epic, id),
// which searches an epic by its ID (lib/api/helpers/notes_helpers.rb, and
// id_field 'ID' in ee/lib/ee/api/helpers/resource_events_helpers.rb).
const epicStateEventsHint = "epic_id is the epic's numeric ID, the id of a group.epic_list result whose id differs from its work_item_id (a list sent without Work Items filters such as author_username, confidential or a cursor), not its iid (GitLab answers 404 to an iid here) nor the work item ID; epics need GitLab Premium or Ultimate"

// ListGroupEpicStateEventsInput names the epic whose state events are listed.
type ListGroupEpicStateEventsInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	EpicID  int64                `json:"epic_id" jsonschema:"Numeric ID of the epic (the id of a group.epic_list result whose id differs from its work_item_id), not its IID nor its work item ID,required"`
	toolutil.PaginationInput
}

// GetGroupEpicStateEventInput names one state event of an epic.
type GetGroupEpicStateEventInput struct {
	GroupID      toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	EpicID       int64                `json:"epic_id" jsonschema:"Numeric ID of the epic (the id of a group.epic_list result whose id differs from its work_item_id), not its IID nor its work item ID,required"`
	StateEventID int64                `json:"state_event_id" jsonschema:"State event ID,required"`
}

// requireEpicEvent checks the group and the epic an epic state event action
// names. The handlers escape the group where they format the path, so the
// request's route reads off the format and the input it fills.
func requireEpicEvent(ctx context.Context, op string, groupID toolutil.StringOrInt, epicID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if groupID == "" {
		return toolutil.ErrFieldRequired("group_id")
	}
	if epicID <= 0 {
		return toolutil.ErrRequiredInt64(op, "epic_id")
	}
	return nil
}

// ListGroupEpicStateEvents lists a page of an epic's state events (closed,
// reopened), through GET /groups/:id/epics/:epic_id/resource_state_events.
func ListGroupEpicStateEvents(ctx context.Context, client *gitlabclient.Client, input ListGroupEpicStateEventsInput) (ListStateEventsOutput, error) {
	const op = "gitlab_epic_state_event_list"
	if err := requireEpicEvent(ctx, op, input.GroupID, input.EpicID); err != nil {
		return ListStateEventsOutput{}, err
	}
	opts := &gl.ListStateEventsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(epicStateEventsPathFormat, gl.PathEscape(string(input.GroupID)), input.EpicID), opts, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ListStateEventsOutput{}, toolutil.WrapErr(op, err)
	}
	var events []*gl.StateEvent
	resp, err := client.GL().Do(req, &events)
	if err != nil {
		return ListStateEventsOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, epicStateEventsHint)
	}
	extras, err := toolutil.CapturedResourceStateEvents(captured, len(events))
	if err != nil {
		return ListStateEventsOutput{}, toolutil.WrapErr(op, err)
	}
	out := toStateEventsOutput(events, extras, resp)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// GetGroupEpicStateEvent reads one state event of an epic, through GET
// /groups/:id/epics/:epic_id/resource_state_events/:event_id.
func GetGroupEpicStateEvent(ctx context.Context, client *gitlabclient.Client, input GetGroupEpicStateEventInput) (StateEventOutput, error) {
	const op = "gitlab_epic_state_event_get"
	if err := requireEpicEvent(ctx, op, input.GroupID, input.EpicID); err != nil {
		return StateEventOutput{}, err
	}
	if input.StateEventID <= 0 {
		return StateEventOutput{}, toolutil.ErrRequiredInt64(op, "state_event_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(epicStateEventPathFormat, gl.PathEscape(string(input.GroupID)), input.EpicID, input.StateEventID), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return StateEventOutput{}, toolutil.WrapErr(op, err)
	}
	event := new(gl.StateEvent)
	if _, err = client.GL().Do(req, event); err != nil {
		return StateEventOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify state_event_id with group.event_epic_state_list; "+epicStateEventsHint)
	}
	extra, err := toolutil.CapturedResourceStateEvent(captured)
	if err != nil {
		return StateEventOutput{}, toolutil.WrapErr(op, err)
	}
	out := toStateEventOutput(event, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}
