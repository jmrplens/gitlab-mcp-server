// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groups

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// hookEventsPathFormat is the route lib/api/hooks/events.rb mounts under a
// group hook in GitLab's Enterprise Edition. client-go resends one event and
// lists none, so the request is built here.
const hookEventsPathFormat = "groups/%s/hooks/%d/events"

// hookEventsMaxPerPage is the largest page the route accepts: it declares
// per_page with values 1..20, below the page size every other listing takes.
const hookEventsMaxPerPage = 20

// redactedHeader replaces the value of a header that carries the hook's
// secret token.
const redactedHeader = "[REDACTED]"

// HookEventListInput names the group hook whose delivered events are listed.
type HookEventListInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	HookID  int64                `json:"hook_id" jsonschema:"Group hook ID,required"`
	Status  []string             `json:"status,omitempty" jsonschema:"Response statuses to keep: HTTP status codes that GitLab knows by name, such as 200, 404 or 500 (it refuses any other, such as 299), or the categories successful, client_failure and server_failure"`
	toolutil.PaginationInput
}

// HookEventOutput is one delivery of a group hook, as GitLab's
// API::Entities::WebHookLog exposes it. RequestData is the payload the hook
// sent, a JSON object, published as decoded JSON: a json.RawMessage would
// be given a byte-array schema, which the individual surface validates the
// object against and refuses.
type HookEventOutput struct {
	ID                int64             `json:"id"`
	URL               string            `json:"url"`
	Trigger           string            `json:"trigger"`
	RequestHeaders    map[string]string `json:"request_headers,omitempty"`
	RequestData       any               `json:"request_data,omitempty"`
	ResponseHeaders   map[string]string `json:"response_headers,omitempty"`
	ResponseBody      string            `json:"response_body,omitempty"`
	ExecutionDuration float64           `json:"execution_duration"`
	ResponseStatus    string            `json:"response_status"`
	CreatedAt         string            `json:"created_at,omitempty"`
}

// HookEventListOutput is a page of a group hook's delivered events.
type HookEventListOutput struct {
	toolutil.HintableOutput
	HookID     int64                     `json:"hook_id"`
	Events     []HookEventOutput         `json:"events"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// hookEventsQuery is the query of the listing: the status filter beside the
// page.
type hookEventsQuery struct {
	gl.ListOptions
	Status []string `url:"status,omitempty,comma"`
}

// hookEventAPI decodes the WebHookLog entity. The status is a string in the
// entity, and GitLab writes "internal error" there for a delivery that
// never got an answer.
type hookEventAPI struct {
	ID                int64             `json:"id"`
	URL               string            `json:"url"`
	Trigger           string            `json:"trigger"`
	RequestHeaders    map[string]string `json:"request_headers"`
	RequestData       any               `json:"request_data"`
	ResponseHeaders   map[string]string `json:"response_headers"`
	ResponseBody      string            `json:"response_body"`
	ExecutionDuration float64           `json:"execution_duration"`
	ResponseStatus    string            `json:"response_status"`
	CreatedAt         string            `json:"created_at"`
}

// redactHookHeaders copies the request headers of a delivery with the hook's
// secret token blanked. GitLab already redacts it in what it stores, so this
// only guards a log written by an older release, whose token must not reach a
// model's context.
func redactHookHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for key, value := range headers {
		if strings.EqualFold(key, "X-Gitlab-Token") && value != "" {
			value = redactedHeader
		}
		out[key] = value
	}
	return out
}

// HookEventList lists a page of the events a group hook delivered, through
// GET /groups/:id/hooks/:hook_id/events. GitLab keeps a hook's deliveries for
// a limited time.
func HookEventList(ctx context.Context, client *gitlabclient.Client, input HookEventListInput) (HookEventListOutput, error) {
	const op = "group_hook_event_list"
	if err := ctx.Err(); err != nil {
		return HookEventListOutput{}, err
	}
	if input.GroupID == "" {
		return HookEventListOutput{}, toolutil.ErrRequiredString(op, paramGroupID)
	}
	if input.HookID <= 0 {
		return HookEventListOutput{}, toolutil.ErrRequiredInt64(op, paramHookID)
	}
	query := &hookEventsQuery{Status: input.Status}
	toolutil.ApplyListOptions(&query.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if query.PerPage > hookEventsMaxPerPage {
		query.PerPage = hookEventsMaxPerPage
	}
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(hookEventsPathFormat, gl.PathEscape(string(input.GroupID)), input.HookID), query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return HookEventListOutput{}, toolutil.WrapErr(op, err)
	}
	var events []*hookEventAPI
	resp, err := client.GL().Do(req, &events)
	if err != nil {
		// GitLab refuses a caller below Owner with 403 (authorize! :admin_group),
		// so the role is named on a permission refusal and a 404 is about the hook.
		if toolutil.IsPermissionRefusal(err) {
			return HookEventListOutput{}, toolutil.WrapErrWithHint(op, err, "group hooks need the Owner role on the group")
		}
		return HookEventListOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify hook_id with group.hook_list; group hooks need GitLab Premium or Ultimate")
	}
	out := HookEventListOutput{HookID: input.HookID, Events: make([]HookEventOutput, 0, len(events)), Pagination: toolutil.PaginationFromResponse(resp)}
	for _, e := range events {
		if e == nil {
			continue
		}
		out.Events = append(out.Events, HookEventOutput{
			ID:                e.ID,
			URL:               e.URL,
			Trigger:           e.Trigger,
			RequestHeaders:    redactHookHeaders(e.RequestHeaders),
			RequestData:       e.RequestData,
			ResponseHeaders:   e.ResponseHeaders,
			ResponseBody:      e.ResponseBody,
			ExecutionDuration: e.ExecutionDuration,
			ResponseStatus:    e.ResponseStatus,
			CreatedAt:         e.CreatedAt,
		})
	}
	return out, nil
}
