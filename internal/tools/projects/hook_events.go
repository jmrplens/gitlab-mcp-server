// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projects

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of a project webhook's delivered events, which client-go does
// not model (lib/api/project_hooks.rb and lib/api/hooks/resend_hook.rb).
const (
	hookEventsPath      = "projects/%s/hooks/%d/events"
	hookEventResendPath = "projects/%s/hooks/%d/events/%d/resend"
)

// The operations the hook event handlers wrap their errors with.
const (
	opHookEventList   = "projectHookEventList"
	opHookEventResend = "projectHookEventResend"
)

// The hints a refused hook event request carries.
const (
	hintHookEvents      = "reading a webhook's events needs the Maintainer role on the project; verify hook_id with project.hook_list, and GitLab keeps a hook's events for seven days"
	hintHookEventResend = "resending needs the Maintainer role; verify hook_event_id with project.hook_event_list, and GitLab allows five resends a minute per user and project (429)"
)

// HookEventListInput names the webhook whose delivered events are listed.
type HookEventListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"       jsonschema:"Project ID or URL-encoded path,required"`
	HookID    int64                `json:"hook_id"          jsonschema:"ID of the project webhook, as project.hook_list lists it,required"`
	Status    []string             `json:"status,omitempty" jsonschema:"Response statuses to keep: HTTP status codes that GitLab knows by name, such as 200, 404 or 500 (it refuses any other, such as 299), or the categories successful, client_failure and server_failure"`
	toolutil.PaginationInput
}

// HookEventOutput is one event a webhook delivered, as GitLab's
// API::Entities::WebHookLog exposes it. GitLab masks the secret token in the
// request headers it logged.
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

// HookEventListOutput is one page of a webhook's delivered events.
type HookEventListOutput struct {
	toolutil.HintableOutput
	HookID     int64                     `json:"hook_id"`
	Events     []HookEventOutput         `json:"events"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// hookEventAPI decodes the WebHookLog entity. response_status is a string for
// a delivery that failed before an answer ("internal error") and a number
// otherwise, so it is read either way.
type hookEventAPI struct {
	ID                int64             `json:"id"`
	URL               string            `json:"url"`
	Trigger           string            `json:"trigger"`
	RequestHeaders    map[string]string `json:"request_headers"`
	RequestData       any               `json:"request_data"`
	ResponseHeaders   map[string]string `json:"response_headers"`
	ResponseBody      string            `json:"response_body"`
	ExecutionDuration float64           `json:"execution_duration"`
	ResponseStatus    any               `json:"response_status"`
	CreatedAt         *time.Time        `json:"created_at"`
}

// hookEventQuery is the query of an event listing.
type hookEventQuery struct {
	Status  []string `url:"status[],omitempty"`
	Page    int      `url:"page,omitempty"`
	PerPage int      `url:"per_page,omitempty"`
}

// ListHookEvents lists the events a project webhook delivered in the last
// seven days, through GET /projects/:id/hooks/:hook_id/events.
func ListHookEvents(ctx context.Context, client *gitlabclient.Client, input HookEventListInput) (HookEventListOutput, error) {
	if err := ctx.Err(); err != nil {
		return HookEventListOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return HookEventListOutput{}, toolutil.ErrRequiredString(opHookEventList, paramProjectID)
	}
	if input.HookID <= 0 {
		return HookEventListOutput{}, toolutil.ErrRequiredInt64(opHookEventList, "hook_id")
	}
	query := hookEventQuery{Status: input.Status, Page: input.Page, PerPage: input.PerPage}
	var events []hookEventAPI
	path := fmt.Sprintf(hookEventsPath, gl.PathEscape(string(input.ProjectID)), input.HookID)
	resp, err := sendProjectRequest(ctx, client, http.MethodGet, path, query, &events)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return HookEventListOutput{}, toolutil.WrapErrWithHint(opHookEventList, err, hintHookEvents)
		}
		return HookEventListOutput{}, toolutil.WrapErr(opHookEventList, err)
	}
	out := HookEventListOutput{HookID: input.HookID, Events: make([]HookEventOutput, 0, len(events)), Pagination: toolutil.PaginationFromResponse(resp)}
	for _, event := range events {
		out.Events = append(out.Events, HookEventOutput{
			ID: event.ID, URL: event.URL, Trigger: event.Trigger, RequestHeaders: event.RequestHeaders, RequestData: event.RequestData,
			ResponseHeaders: event.ResponseHeaders, ResponseBody: event.ResponseBody, ExecutionDuration: event.ExecutionDuration,
			ResponseStatus: responseStatusText(event.ResponseStatus), CreatedAt: toolutil.RFC3339Ptr(event.CreatedAt),
		})
	}
	return out, nil
}

// responseStatusText renders a logged response status, a number or GitLab's
// text for a delivery that got none.
func responseStatusText(status any) string {
	switch value := status.(type) {
	case nil:
		return ""
	case float64:
		return fmt.Sprintf("%.0f", value)
	default:
		return fmt.Sprint(value)
	}
}

// HookEventResendInput names the delivered event to resend.
type HookEventResendInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded path,required"`
	HookID      int64                `json:"hook_id"       jsonschema:"ID of the project webhook,required"`
	HookEventID int64                `json:"hook_event_id" jsonschema:"ID of the delivered event, as project.hook_event_list lists it,required"`
}

// HookEventResendOutput is the status the receiver answered the resent event
// with.
type HookEventResendOutput struct {
	toolutil.HintableOutput
	HookID         int64  `json:"hook_id"`
	HookEventID    int64  `json:"hook_event_id"`
	ResponseStatus string `json:"response_status"`
}

// ResendHookEvent delivers a logged event again to the webhook's URL, through
// POST /projects/:id/hooks/:hook_id/events/:hook_log_id/resend. GitLab sends
// the logged payload to the receiver once more and answers the status the
// receiver gave.
func ResendHookEvent(ctx context.Context, client *gitlabclient.Client, input HookEventResendInput) (HookEventResendOutput, error) {
	if err := ctx.Err(); err != nil {
		return HookEventResendOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return HookEventResendOutput{}, toolutil.ErrRequiredString(opHookEventResend, paramProjectID)
	}
	if input.HookID <= 0 {
		return HookEventResendOutput{}, toolutil.ErrRequiredInt64(opHookEventResend, "hook_id")
	}
	if input.HookEventID <= 0 {
		return HookEventResendOutput{}, toolutil.ErrRequiredInt64(opHookEventResend, "hook_event_id")
	}
	var answer struct {
		ResponseStatus any `json:"response_status"`
	}
	path := fmt.Sprintf(hookEventResendPath, gl.PathEscape(string(input.ProjectID)), input.HookID, input.HookEventID)
	if _, err := sendProjectRequest(ctx, client, http.MethodPost, path, nil, &answer); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsHTTPStatus(err, http.StatusTooManyRequests) || toolutil.IsPermissionRefusal(err) {
			return HookEventResendOutput{}, toolutil.WrapErrWithHint(opHookEventResend, err, hintHookEventResend)
		}
		return HookEventResendOutput{}, toolutil.WrapErrWithMessage(opHookEventResend, err)
	}
	return HookEventResendOutput{HookID: input.HookID, HookEventID: input.HookEventID, ResponseStatus: responseStatusText(answer.ResponseStatus)}, nil
}
