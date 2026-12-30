// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package auditevents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ListInstanceInput defines parameters for listing instance-level audit events.
type ListInstanceInput struct {
	CreatedAfter  string `json:"created_after,omitempty"  jsonschema:"Return events created after this time: an ISO 8601 timestamp such as 2025-01-01T00:00:00Z, or a date such as 2025-01-01 read as midnight UTC"`
	CreatedBefore string `json:"created_before,omitempty" jsonschema:"Return events created before this time: an ISO 8601 timestamp such as 2025-01-01T00:00:00Z, or a date such as 2025-01-01 read as midnight UTC"`
	EntityType    string `json:"entity_type,omitempty"    jsonschema:"Return only events of this entity type: Project, User, Group or Gitlab::Audit::InstanceScope"`
	EntityID      int64  `json:"entity_id,omitempty"      jsonschema:"Return only events of the entity with this ID. Requires entity_type"`
	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
}

// GetInstanceInput defines parameters for retrieving a single instance audit event.
type GetInstanceInput struct {
	EventID int64 `json:"event_id" jsonschema:"Audit event ID,required"`
}

// ListGroupInput defines parameters for listing group-level audit events.
type ListGroupInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id"                 jsonschema:"Group ID or URL-encoded path,required"`
	CreatedAfter  string               `json:"created_after,omitempty"  jsonschema:"Return events created after this time: an ISO 8601 timestamp such as 2025-01-01T00:00:00Z, or a date such as 2025-01-01 read as midnight UTC"`
	CreatedBefore string               `json:"created_before,omitempty" jsonschema:"Return events created before this time: an ISO 8601 timestamp such as 2025-01-01T00:00:00Z, or a date such as 2025-01-01 read as midnight UTC"`
	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
}

// GetGroupInput defines parameters for retrieving a single group audit event.
type GetGroupInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	EventID int64                `json:"event_id" jsonschema:"Audit event ID,required"`
}

// ListProjectInput defines parameters for listing project-level audit events.
type ListProjectInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id"               jsonschema:"Project ID or URL-encoded path,required"`
	CreatedAfter  string               `json:"created_after,omitempty"  jsonschema:"Return events created after this time: an ISO 8601 timestamp such as 2025-01-01T00:00:00Z, or a date such as 2025-01-01 read as midnight UTC"`
	CreatedBefore string               `json:"created_before,omitempty" jsonschema:"Return events created before this time: an ISO 8601 timestamp such as 2025-01-01T00:00:00Z, or a date such as 2025-01-01 read as midnight UTC"`
	toolutil.PaginationInput
	toolutil.KeysetPaginationInput
}

// GetProjectInput defines parameters for retrieving a single project audit event.
type GetProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	EventID   int64                `json:"event_id"   jsonschema:"Audit event ID,required"`
}

// ChangeEntry mirrors a single entry in the client-go AuditEventChange struct,
// i.e. one element of the plural "changes" array that some audit events emit.
type ChangeEntry struct {
	Change string `json:"change,omitempty" jsonschema:"The setting or attribute that was changed"`
	From   string `json:"from,omitempty"   jsonschema:"Previous value before the change"`
	To     string `json:"to,omitempty"     jsonschema:"New value after the change"`
}

// DetailsOutput represents the details of an audit event. The exact fields
// returned depend on the action being recorded; this mirrors every field of
// the client-go AuditEventDetails struct for 1:1 API fidelity.
type DetailsOutput struct {
	With          string        `json:"with,omitempty"`
	Add           string        `json:"add,omitempty"`
	As            string        `json:"as,omitempty"`
	Change        string        `json:"change,omitempty"`
	ChangeObject  any           `json:"change_object,omitempty" jsonschema:"Object form of the change field. Populated when the API returns change as a JSON object instead of a plain string (e.g. project_group_link_updated). Holds the raw JSON object so the object-valued change is not lost"`
	Changes       []ChangeEntry `json:"changes,omitempty" jsonschema:"Plural list of changes emitted by some audit events. Each entry records a changed setting with its previous (from) and new (to) values"`
	From          string        `json:"from,omitempty"`
	To            string        `json:"to,omitempty"`
	Remove        string        `json:"remove,omitempty"`
	CustomMessage string        `json:"custom_message,omitempty"`
	AuthorName    string        `json:"author_name,omitempty"`
	AuthorEmail   string        `json:"author_email,omitempty"`
	AuthorClass   string        `json:"author_class,omitempty"`
	TargetID      string        `json:"target_id,omitempty"`
	TargetType    string        `json:"target_type,omitempty"`
	TargetDetails string        `json:"target_details,omitempty"`
	IPAddress     string        `json:"ip_address,omitempty"`
	EntityPath    string        `json:"entity_path,omitempty"`
	FailedLogin   string        `json:"failed_login,omitempty"`
	EventName     string        `json:"event_name,omitempty"`
}

// Output represents a single audit event.
type Output struct {
	toolutil.HintableOutput
	ID         int64         `json:"id"`
	AuthorID   int64         `json:"author_id"`
	EntityID   int64         `json:"entity_id"`
	EntityType string        `json:"entity_type"`
	EventName  string        `json:"event_name"`
	Details    DetailsOutput `json:"details"`
	CreatedAt  string        `json:"created_at"`
}

// ListOutput holds a paginated list of audit events.
type ListOutput struct {
	toolutil.HintableOutput
	AuditEvents []Output                  `json:"audit_events"`
	Pagination  toolutil.PaginationOutput `json:"pagination"`
}

func toOutput(e *gl.AuditEvent) Output {
	o := Output{
		ID:         e.ID,
		AuthorID:   e.AuthorID,
		EntityID:   e.EntityID,
		EntityType: e.EntityType,
		EventName:  e.EventName,
	}
	if e.CreatedAt != nil {
		o.CreatedAt = e.CreatedAt.Format(time.RFC3339)
	}
	o.Details.With = e.Details.With
	o.Details.Add = e.Details.Add
	o.Details.As = e.Details.As
	o.Details.Change = e.Details.Change
	if len(e.Details.ChangeObject) > 0 {
		// Decode the raw object-valued change into a generic value so the
		// model-facing schema is an open JSON value rather than a byte array.
		// The raw message came out of a body the SDK already decoded, so it is
		// valid JSON and this decode cannot fail; if it ever did, the bytes are
		// kept as text rather than dropped, so the change is never lost.
		if err := json.Unmarshal(e.Details.ChangeObject, &o.Details.ChangeObject); err != nil {
			o.Details.ChangeObject = string(e.Details.ChangeObject)
		}
	}
	if len(e.Details.Changes) > 0 {
		o.Details.Changes = make([]ChangeEntry, len(e.Details.Changes))
		for i, c := range e.Details.Changes {
			o.Details.Changes[i] = ChangeEntry{Change: c.Change, From: c.From, To: c.To}
		}
	}
	o.Details.From = e.Details.From
	o.Details.To = e.Details.To
	o.Details.Remove = e.Details.Remove
	o.Details.CustomMessage = e.Details.CustomMessage
	o.Details.AuthorName = e.Details.AuthorName
	o.Details.AuthorEmail = e.Details.AuthorEmail
	o.Details.AuthorClass = e.Details.AuthorClass
	o.Details.TargetType = e.Details.TargetType
	o.Details.TargetDetails = e.Details.TargetDetails
	o.Details.IPAddress = e.Details.IPAddress
	o.Details.EntityPath = e.Details.EntityPath
	o.Details.FailedLogin = e.Details.FailedLogin
	o.Details.EventName = e.Details.EventName
	// TargetID is any in the SDK
	if e.Details.TargetID != nil {
		o.Details.TargetID = fmt.Sprintf("%v", e.Details.TargetID)
	}
	return o
}

// buildListOpts maps the date filters and the offset and keyset pagination of
// an audit event list onto client-go's options. All three lists page by
// cursor under pagination=keyset, the continuation of which travels on the
// call as [toolutil.KeysetContinuation] rather than on these options.
//
// A date filter that does not parse refuses the call. It used to be dropped,
// and GitLab then answered with every event the caller's range was meant to
// leave out (issue 1308).
func buildListOpts(after, before string, pag toolutil.PaginationInput, keyset toolutil.KeysetPaginationInput) (*gl.ListAuditEventsOptions, error) {
	opts := &gl.ListAuditEventsOptions{}
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: after, Dest: &opts.CreatedAfter},
		toolutil.TimeInput{Field: "created_before", Value: before, Dest: &opts.CreatedBefore},
	); err != nil {
		return nil, err
	}
	toolutil.ApplyListOptions(&opts.ListOptions, pag, keyset)
	return opts, nil
}

// listOutput maps one page of audit events, from any of the three scopes, and
// the pagination of the response that carried it, a keyset page's
// next_page_token included.
func listOutput(events []*gl.AuditEvent, resp *gl.Response) ListOutput {
	out := make([]Output, len(events))
	for i, e := range events {
		out[i] = toOutput(e)
	}
	return ListOutput{AuditEvents: out, Pagination: toolutil.PaginationFromResponse(resp)}
}

// ListInstance lists instance-level audit events (admin only).
func ListInstance(ctx context.Context, client *gitlabclient.Client, input ListInstanceInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	opts, err := buildListOpts(input.CreatedAfter, input.CreatedBefore, input.PaginationInput, input.KeysetPaginationInput)
	if err != nil {
		return ListOutput{}, fmt.Errorf("auditListInstance: %w", err)
	}
	if input.EntityID != 0 && input.EntityType == "" {
		return ListOutput{}, errors.New("auditListInstance: entity_id requires entity_type, since an ID alone names no entity; pass the entity's type (Project, User, Group or Gitlab::Audit::InstanceScope) beside it")
	}
	// The continuation goes last: it replaces the whole query with that of
	// GitLab's own link, which holds the entity the listing began with.
	events, resp, err := client.GL().AuditEvents.ListInstanceAuditEvents(opts, gl.WithContext(ctx),
		entityFilter(input.EntityType, input.EntityID), toolutil.KeysetContinuation(input.KeysetPaginationInput))
	if err != nil {
		return ListOutput{}, listError("auditListInstance", err,
			"requires administrator access; self-managed Premium/Ultimate only")
	}
	return listOutput(events, resp), nil
}

// listError words the error of an audit event listing, with hint, which names
// who may read it, only when GitLab may have refused the caller a permission.
func listError(op string, err error, hint string) error {
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err, hint)
	}
	return toolutil.WrapErrWithMessage(op, err)
}

// entityFilter adds the entity_type and entity_id filters GET /audit_events
// takes to the query client-go encoded, which its ListAuditEventsOptions does
// not model. Without an entity_type it returns no
// option at all, so the query goes out exactly as client-go encoded it;
// ListInstance refuses an entity_id without one before it gets here.
func entityFilter(entityType string, entityID int64) gl.RequestOptionFunc {
	if entityType == "" {
		return nil
	}
	return func(req *retryablehttp.Request) error {
		query := req.URL.Query()
		query.Set("entity_type", entityType)
		if entityID != 0 {
			query.Set("entity_id", strconv.FormatInt(entityID, 10))
		}
		req.URL.RawQuery = query.Encode()
		return nil
	}
}

// GetInstance retrieves a single instance-level audit event.
func GetInstance(ctx context.Context, client *gitlabclient.Client, input GetInstanceInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.EventID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("auditGetInstance", "event_id")
	}
	e, _, err := client.GL().AuditEvents.GetInstanceAuditEvent(input.EventID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("auditGetInstance", err, http.StatusNotFound,
			"verify id with audit_event.list_instance; admin-only on self-managed Premium/Ultimate")
	}
	return toOutput(e), nil
}

// ListGroup lists group-level audit events.
func ListGroup(ctx context.Context, client *gitlabclient.Client, input ListGroupInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.GroupID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("group_id")
	}
	opts, err := buildListOpts(input.CreatedAfter, input.CreatedBefore, input.PaginationInput, input.KeysetPaginationInput)
	if err != nil {
		return ListOutput{}, fmt.Errorf("auditListGroup: %w", err)
	}
	events, resp, err := client.GL().AuditEvents.ListGroupAuditEvents(string(input.GroupID), opts, gl.WithContext(ctx), toolutil.KeysetContinuation(input.KeysetPaginationInput))
	if err != nil {
		return ListOutput{}, listError("auditListGroup", err,
			"the Security Manager, Maintainer and Owner roles read every event, the Developer role only its own; requires Premium/Ultimate; verify group_id with group.list")
	}
	return listOutput(events, resp), nil
}

// GetGroup retrieves a single group-level audit event.
func GetGroup(ctx context.Context, client *gitlabclient.Client, input GetGroupInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.GroupID == "" {
		return Output{}, toolutil.ErrFieldRequired("group_id")
	}
	if input.EventID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("auditGetGroup", "event_id")
	}
	e, _, err := client.GL().AuditEvents.GetGroupAuditEvent(string(input.GroupID), input.EventID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("auditGetGroup", err, http.StatusNotFound,
			"verify group_id + id combination with audit_event.list_group; a Developer reads only its own events; requires Premium/Ultimate")
	}
	return toOutput(e), nil
}

// ListProject lists project-level audit events.
func ListProject(ctx context.Context, client *gitlabclient.Client, input ListProjectInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	opts, err := buildListOpts(input.CreatedAfter, input.CreatedBefore, input.PaginationInput, input.KeysetPaginationInput)
	if err != nil {
		return ListOutput{}, fmt.Errorf("auditListProject: %w", err)
	}
	events, resp, err := client.GL().AuditEvents.ListProjectAuditEvents(string(input.ProjectID), opts, gl.WithContext(ctx), toolutil.KeysetContinuation(input.KeysetPaginationInput))
	if err != nil {
		return ListOutput{}, listError("auditListProject", err,
			"the Security Manager, Maintainer and Owner roles read every event, the Developer role only its own; requires Premium/Ultimate; verify project_id with project.list")
	}
	return listOutput(events, resp), nil
}

// GetProject retrieves a single project-level audit event.
func GetProject(ctx context.Context, client *gitlabclient.Client, input GetProjectInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.EventID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("auditGetProject", "event_id")
	}
	e, _, err := client.GL().AuditEvents.GetProjectAuditEvent(string(input.ProjectID), input.EventID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("auditGetProject", err, http.StatusNotFound,
			"verify project_id + id combination with audit_event.list_project; a Developer reads only its own events; requires Premium/Ultimate")
	}
	return toOutput(e), nil
}
