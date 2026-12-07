// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package duo

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes an external coding agent reports its sessions on a project
// with (ee/lib/api/ai/external_agents/), the scope written as %s: the
// project's ID or path escaped as one segment.
const (
	agentIdentitiesFormat  = "projects/%s/ai_agent/identities"
	agentSessionsFormat    = "projects/%s/ai_agent/sessions"
	agentSessionFormat     = "projects/%s/ai_agent/sessions/%d"
	agentAuditEventsFormat = "projects/%s/ai_agent/audit_events"
)

// The operations the external agent errors name, and the refusals made
// before a request.
const (
	opRegisterAgentIdentity = "register external agent identity"
	opCreateAgentSession    = "create external agent session"
	opListAgentSessions     = "list external agent sessions"
	opCompleteAgentSession  = "complete external agent session"
	opIngestAgentAudit      = "ingest external agent audit events"
	paramProjectID          = "project_id"
	paramSessionID          = "session_id"
	paramAgentType          = "agent_type"
	maxAuditEvents          = 500
	errFingerprintShape     = "machine_fingerprint must be the 64 hexadecimal characters of a SHA-256 hash"
	errTranscriptShape      = "jsonl_sha256 must be the 64 hexadecimal characters of a SHA-256 hash"
	errAuditEventsCount     = "events takes between 1 and 500 audit events"
	errAuditEventShape      = "every event needs an event_name, a cloud_event_id that is a UUID and an occurred_at"
	errSessionCreateFields  = "agent_identity_id, agent_type and sync_type are required"
	errSessionCompleteState = "status is required: completed or failed"
)

// The hints a refusal of the external agent routes carries.
const (
	hintAgentNotFound = "GitLab answers 404 while the ai_agent_session_tracking feature flag is off for the project, while AI agent governance does not report to the caller, and for a session that is not the project's: check the flag and session_id against duo.agent_session_list"
	hintAgentRefused  = "external agent sessions need a Premium or Ultimate license with the AI Catalog, the Developer role on the project, an identity that was not revoked, and a session the caller created"
	hintAgentInvalid  = "GitLab refused the request: agent_type is one of claude-code, opencode, cursor or codex, sync_type one of hook, fallback or manual, an event's occurred_at within the last 90 days and at most an hour ahead, and its details at most 32 KB"
)

// The shapes GitLab holds a SHA-256 hash and a CloudEvent ID to, as the
// schema publishes them.
const (
	sha256Pattern = `^[0-9a-fA-F]{64}$`
	uuidPattern   = `^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`
)

// sha256Hex and uuidShape check the two shapes before a request.
var (
	sha256Hex = regexp.MustCompile(sha256Pattern)
	uuidShape = regexp.MustCompile(uuidPattern)
)

// AgentIdentityRegisterInput names the project and the agent whose identity
// is registered.
type AgentIdentityRegisterInput struct {
	ProjectID          toolutil.StringOrInt `json:"project_id"          jsonschema:"Project ID or URL-encoded path,required"`
	AgentType          string               `json:"agent_type"          jsonschema:"Type of the agent being registered,required"`
	MachineFingerprint string               `json:"machine_fingerprint" jsonschema:"SHA-256 hash of the machine identifier, as 64 hexadecimal characters,required"`
}

// AgentSessionCreateInput is a new session of an external agent on a
// project.
type AgentSessionCreateInput struct {
	ProjectID            toolutil.StringOrInt `json:"project_id"                       jsonschema:"Project ID or URL-encoded path,required"`
	AgentIdentityID      int64                `json:"agent_identity_id"                jsonschema:"ID of the registered agent identity, from duo.agent_identity_register,required"`
	AgentType            string               `json:"agent_type"                       jsonschema:"Type of the agent,required"`
	SyncType             string               `json:"sync_type"                        jsonschema:"How the session was synced,required"`
	Goal                 string               `json:"goal,omitempty"                   jsonschema:"Description of the session the user gave"`
	StartedAt            string               `json:"started_at,omitempty"             jsonschema:"When the session started, ISO 8601. A past time backfills it"`
	IdempotencyKey       string               `json:"idempotency_key,omitempty"        jsonschema:"Client-generated UUID that makes a retry return the session already created"`
	ParentIdempotencyKey string               `json:"parent_idempotency_key,omitempty" jsonschema:"Key shared by the sessions of one agent run, one per project the agent worked in. Not used for idempotency"`
	WorkflowDefinition   string               `json:"workflow_definition,omitempty"    jsonschema:"Workflow definition identifier of the session"`
	GlabVersion          string               `json:"glab_version,omitempty"           jsonschema:"Version of the glab binary that created the session"`
	AgentVersion         string               `json:"agent_version,omitempty"          jsonschema:"Version of the agent that ran the session"`
}

// AgentSessionListInput names the project whose sessions are listed, the
// filters and the page.
type AgentSessionListInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id"               jsonschema:"Project ID or URL-encoded path,required"`
	AgentType     string               `json:"agent_type,omitempty"     jsonschema:"Return only the sessions of this agent type"`
	Status        string               `json:"status,omitempty"         jsonschema:"Return only the sessions in this status"`
	CreatedAfter  string               `json:"created_after,omitempty"  jsonschema:"Return only the sessions created after this time, ISO 8601"`
	CreatedBefore string               `json:"created_before,omitempty" jsonschema:"Return only the sessions created before this time, ISO 8601"`
	toolutil.PaginationInput
}

// AgentSessionCompleteInput ends a session the caller created.
type AgentSessionCompleteInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"             jsonschema:"Project ID or URL-encoded path,required"`
	SessionID   int64                `json:"session_id"             jsonschema:"ID of the session,required"`
	Status      string               `json:"status"                 jsonschema:"Terminal status of the session,required"`
	JSONLSHA256 string               `json:"jsonl_sha256,omitempty" jsonschema:"SHA-256 of the session's transcript file, as 64 hexadecimal characters"`
}

// AuditEventInput is one audit event of an external agent session.
type AuditEventInput struct {
	EventName    string         `json:"event_name"        jsonschema:"The audit event type,required"`
	CloudEventID string         `json:"cloud_event_id"    jsonschema:"Unique CloudEvent ID, a UUID, which GitLab deduplicates events by,required"`
	OccurredAt   string         `json:"occurred_at"       jsonschema:"When the event occurred, ISO 8601, within the last 90 days,required"`
	Details      map[string]any `json:"details,omitempty" jsonschema:"Additional details of the event, at most 32 KB" secret:"names"`
}

// AgentAuditEventCreateInput is a batch of audit events for one session.
type AgentAuditEventCreateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	SessionID int64                `json:"session_id" jsonschema:"ID of the session the events belong to,required"`
	Events    []AuditEventInput    `json:"events"     jsonschema:"The audit events, 1 to 500,required"`
}

// AgentIdentityOutput is a registered agent identity, as
// API::Entities::Ai::ExternalAgents::Identity renders it.
type AgentIdentityOutput struct {
	toolutil.HintableOutput
	ID        int64  `json:"id"`
	AgentType string `json:"agent_type"`
	RevokedAt string `json:"revoked_at,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

// AgentSessionOutput is an external agent session, as
// API::Entities::Ai::ExternalAgents::Session renders it.
type AgentSessionOutput struct {
	toolutil.HintableOutput
	ID                int64  `json:"id"`
	AgentType         string `json:"agent_type"`
	UserID            int64  `json:"user_id"`
	Status            string `json:"status"`
	FlowType          string `json:"flow_type,omitempty"`
	GlabVersion       string `json:"glab_version,omitempty"`
	AgentVersion      string `json:"agent_version,omitempty"`
	SyncType          string `json:"sync_type,omitempty"`
	ExternalXID       string `json:"external_xid,omitempty"`
	ParentExternalXID string `json:"parent_external_xid,omitempty"`
	SessionStartedAt  string `json:"session_started_at,omitempty"`
	SessionFinishedAt string `json:"session_finished_at,omitempty"`
	CreatedAt         string `json:"created_at,omitempty"`
	UpdatedAt         string `json:"updated_at,omitempty"`
}

// AgentSessionListOutput holds a page of a project's external agent
// sessions.
type AgentSessionListOutput struct {
	toolutil.HintableOutput
	Sessions   []AgentSessionOutput      `json:"sessions"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// AgentAuditEventOutput says how many events GitLab accepted for storage.
type AgentAuditEventOutput struct {
	toolutil.HintableOutput
	SessionID int64 `json:"session_id"`
	Count     int64 `json:"count"`
}

// agentSessionResponse decodes API::Entities::Ai::ExternalAgents::Session,
// whose nullable strings arrive as null.
type agentSessionResponse struct {
	ID                int64   `json:"id"`
	AgentType         string  `json:"agent_type"`
	UserID            int64   `json:"user_id"`
	Status            string  `json:"status"`
	FlowType          *string `json:"flow_type"`
	GlabVersion       *string `json:"glab_version"`
	AgentVersion      *string `json:"agent_version"`
	SyncType          *string `json:"sync_type"`
	ExternalXID       *string `json:"external_xid"`
	ParentExternalXID *string `json:"parent_external_xid"`
	SessionStartedAt  *string `json:"session_started_at"`
	SessionFinishedAt *string `json:"session_finished_at"`
	CreatedAt         *string `json:"created_at"`
	UpdatedAt         *string `json:"updated_at"`
}

// agentSessionQuery is the query of a session listing, each filter sent only
// when set.
type agentSessionQuery struct {
	gl.ListOptions
	AgentType     string     `url:"agent_type,omitempty"     json:"agent_type,omitempty"`
	Status        string     `url:"status,omitempty"         json:"status,omitempty"`
	CreatedAfter  *time.Time `url:"created_after,omitempty"  json:"created_after,omitempty"`
	CreatedBefore *time.Time `url:"created_before,omitempty" json:"created_before,omitempty"`
}

// agentIdentityBody is the POST body of an identity registration.
type agentIdentityBody struct {
	AgentType          string `json:"agent_type"`
	MachineFingerprint string `json:"machine_fingerprint"`
}

// agentSessionBody is the POST body of a session.
type agentSessionBody struct {
	AgentIdentityID      int64      `json:"agent_identity_id"`
	AgentType            string     `json:"agent_type"`
	SyncType             string     `json:"sync_type"`
	Goal                 string     `json:"goal,omitempty"`
	StartedAt            *time.Time `json:"started_at,omitempty"`
	IdempotencyKey       string     `json:"idempotency_key,omitempty"`
	ParentIdempotencyKey string     `json:"parent_idempotency_key,omitempty"`
	WorkflowDefinition   string     `json:"workflow_definition,omitempty"`
	GlabVersion          string     `json:"glab_version,omitempty"`
	AgentVersion         string     `json:"agent_version,omitempty"`
}

// agentSessionCompleteBody is the PATCH body that ends a session.
type agentSessionCompleteBody struct {
	Status      string `json:"status"`
	JSONLSHA256 string `json:"jsonl_sha256,omitempty"`
}

// agentAuditBody is the POST body of an audit event batch.
type agentAuditBody struct {
	SessionID int64             `json:"session_id"`
	Events    []AuditEventInput `json:"events"`
}

// RegisterAgentIdentity registers an external agent's identity on a
// project, or returns the one already registered for the same caller, agent
// and machine, through POST /projects/:id/ai_agent/identities.
func RegisterAgentIdentity(ctx context.Context, client *gitlabclient.Client, in AgentIdentityRegisterInput) (AgentIdentityOutput, error) {
	if in.ProjectID == "" {
		return AgentIdentityOutput{}, toolutil.WrapErrWithMessage(opRegisterAgentIdentity, toolutil.ErrFieldRequired(paramProjectID))
	}
	if in.AgentType == "" {
		return AgentIdentityOutput{}, toolutil.ErrRequiredString(opRegisterAgentIdentity, paramAgentType)
	}
	if !sha256Hex.MatchString(in.MachineFingerprint) {
		return AgentIdentityOutput{}, fmt.Errorf("%s: %s", opRegisterAgentIdentity, errFingerprintShape)
	}
	var resp struct {
		ID        int64   `json:"id"`
		AgentType string  `json:"agent_type"`
		RevokedAt *string `json:"revoked_at"`
		CreatedAt *string `json:"created_at"`
	}
	body := agentIdentityBody{AgentType: in.AgentType, MachineFingerprint: in.MachineFingerprint}
	if _, err := send(ctx, client, call{opRegisterAgentIdentity, agentError}, http.MethodPost, fmt.Sprintf(agentIdentitiesFormat, projectSegment(in.ProjectID)), body, &resp); err != nil {
		return AgentIdentityOutput{}, err
	}
	return AgentIdentityOutput{ID: resp.ID, AgentType: resp.AgentType, RevokedAt: deref(resp.RevokedAt), CreatedAt: deref(resp.CreatedAt)}, nil
}

// CreateAgentSession starts an external agent session on a project, through
// POST /projects/:id/ai_agent/sessions.
func CreateAgentSession(ctx context.Context, client *gitlabclient.Client, in AgentSessionCreateInput) (AgentSessionOutput, error) {
	if in.ProjectID == "" {
		return AgentSessionOutput{}, toolutil.WrapErrWithMessage(opCreateAgentSession, toolutil.ErrFieldRequired(paramProjectID))
	}
	if in.AgentIdentityID <= 0 || in.AgentType == "" || in.SyncType == "" {
		return AgentSessionOutput{}, fmt.Errorf("%s: %s", opCreateAgentSession, errSessionCreateFields)
	}
	body := agentSessionBody{
		AgentIdentityID: in.AgentIdentityID, AgentType: in.AgentType, SyncType: in.SyncType, Goal: in.Goal,
		IdempotencyKey: in.IdempotencyKey, ParentIdempotencyKey: in.ParentIdempotencyKey,
		WorkflowDefinition: in.WorkflowDefinition, GlabVersion: in.GlabVersion, AgentVersion: in.AgentVersion,
	}
	if err := toolutil.ParseTimeInputs(toolutil.TimeInput{Field: "started_at", Value: in.StartedAt, Dest: &body.StartedAt}); err != nil {
		return AgentSessionOutput{}, fmt.Errorf("%s: %w", opCreateAgentSession, err)
	}
	var resp agentSessionResponse
	if _, err := send(ctx, client, call{opCreateAgentSession, agentError}, http.MethodPost, fmt.Sprintf(agentSessionsFormat, projectSegment(in.ProjectID)), body, &resp); err != nil {
		return AgentSessionOutput{}, err
	}
	return toAgentSessionOutput(&resp), nil
}

// ListAgentSessions lists the caller's external agent sessions on a project,
// newest first, through GET /projects/:id/ai_agent/sessions.
func ListAgentSessions(ctx context.Context, client *gitlabclient.Client, in AgentSessionListInput) (AgentSessionListOutput, error) {
	if in.ProjectID == "" {
		return AgentSessionListOutput{}, toolutil.WrapErr(opListAgentSessions, toolutil.ErrFieldRequired(paramProjectID))
	}
	query := &agentSessionQuery{AgentType: in.AgentType, Status: in.Status}
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: in.CreatedAfter, Dest: &query.CreatedAfter},
		toolutil.TimeInput{Field: "created_before", Value: in.CreatedBefore, Dest: &query.CreatedBefore},
	); err != nil {
		return AgentSessionListOutput{}, fmt.Errorf("%s: %w", opListAgentSessions, err)
	}
	toolutil.ApplyListOptions(&query.ListOptions, in.PaginationInput, toolutil.KeysetPaginationInput{})
	var page []agentSessionResponse
	resp, err := send(ctx, client, call{opListAgentSessions, agentError}, http.MethodGet, fmt.Sprintf(agentSessionsFormat, projectSegment(in.ProjectID)), query, &page)
	if err != nil {
		return AgentSessionListOutput{}, err
	}
	out := AgentSessionListOutput{Sessions: make([]AgentSessionOutput, 0, len(page)), Pagination: toolutil.PaginationFromResponse(resp)}
	for i := range page {
		out.Sessions = append(out.Sessions, toAgentSessionOutput(&page[i]))
	}
	return out, nil
}

// CompleteAgentSession marks a session the caller created as completed or
// failed, through PATCH /projects/:id/ai_agent/sessions/:session_id.
func CompleteAgentSession(ctx context.Context, client *gitlabclient.Client, in AgentSessionCompleteInput) (AgentSessionOutput, error) {
	if in.ProjectID == "" {
		return AgentSessionOutput{}, toolutil.WrapErrWithMessage(opCompleteAgentSession, toolutil.ErrFieldRequired(paramProjectID))
	}
	if in.SessionID <= 0 {
		return AgentSessionOutput{}, toolutil.ErrRequiredInt64(opCompleteAgentSession, paramSessionID)
	}
	if in.Status == "" {
		return AgentSessionOutput{}, fmt.Errorf("%s: %s", opCompleteAgentSession, errSessionCompleteState)
	}
	if in.JSONLSHA256 != "" && !sha256Hex.MatchString(in.JSONLSHA256) {
		return AgentSessionOutput{}, fmt.Errorf("%s: %s", opCompleteAgentSession, errTranscriptShape)
	}
	body := agentSessionCompleteBody{Status: in.Status, JSONLSHA256: in.JSONLSHA256}
	var resp agentSessionResponse
	path := fmt.Sprintf(agentSessionFormat, projectSegment(in.ProjectID), in.SessionID)
	if _, err := send(ctx, client, call{opCompleteAgentSession, agentError}, http.MethodPatch, path, body, &resp); err != nil {
		return AgentSessionOutput{}, err
	}
	return toAgentSessionOutput(&resp), nil
}

// IngestAgentAuditEvents posts a batch of audit events for a session the
// caller created, through POST /projects/:id/ai_agent/audit_events. GitLab
// deduplicates them by cloud_event_id and queues them for storage.
func IngestAgentAuditEvents(ctx context.Context, client *gitlabclient.Client, in AgentAuditEventCreateInput) (AgentAuditEventOutput, error) {
	if in.ProjectID == "" {
		return AgentAuditEventOutput{}, toolutil.WrapErrWithMessage(opIngestAgentAudit, toolutil.ErrFieldRequired(paramProjectID))
	}
	if in.SessionID <= 0 {
		return AgentAuditEventOutput{}, toolutil.ErrRequiredInt64(opIngestAgentAudit, paramSessionID)
	}
	if len(in.Events) == 0 || len(in.Events) > maxAuditEvents {
		return AgentAuditEventOutput{}, fmt.Errorf("%s: %s", opIngestAgentAudit, errAuditEventsCount)
	}
	for _, e := range in.Events {
		if e.EventName == "" || e.OccurredAt == "" || !uuidShape.MatchString(e.CloudEventID) {
			return AgentAuditEventOutput{}, fmt.Errorf("%s: %s", opIngestAgentAudit, errAuditEventShape)
		}
		if _, err := toolutil.ParseTimeField("occurred_at", e.OccurredAt); err != nil {
			return AgentAuditEventOutput{}, fmt.Errorf("%s: %w", opIngestAgentAudit, err)
		}
	}
	var resp struct {
		Count int64 `json:"count"`
	}
	body := agentAuditBody{SessionID: in.SessionID, Events: in.Events}
	if _, err := send(ctx, client, call{opIngestAgentAudit, agentError}, http.MethodPost, fmt.Sprintf(agentAuditEventsFormat, projectSegment(in.ProjectID)), body, &resp); err != nil {
		return AgentAuditEventOutput{}, err
	}
	return AgentAuditEventOutput{SessionID: in.SessionID, Count: resp.Count}, nil
}

// toAgentSessionOutput converts a decoded session.
func toAgentSessionOutput(s *agentSessionResponse) AgentSessionOutput {
	return AgentSessionOutput{
		ID: s.ID, AgentType: s.AgentType, UserID: s.UserID, Status: s.Status,
		FlowType: deref(s.FlowType), GlabVersion: deref(s.GlabVersion), AgentVersion: deref(s.AgentVersion),
		SyncType: deref(s.SyncType), ExternalXID: deref(s.ExternalXID), ParentExternalXID: deref(s.ParentExternalXID),
		SessionStartedAt: deref(s.SessionStartedAt), SessionFinishedAt: deref(s.SessionFinishedAt),
		CreatedAt: deref(s.CreatedAt), UpdatedAt: deref(s.UpdatedAt),
	}
}

// agentError names what the caller can do about a refusal of the external
// agent routes.
func agentError(op string, err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, hintAgentNotFound)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintAgentRefused)
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(op, err, hintAgentInvalid)
	case op == opListAgentSessions:
		return toolutil.WrapErr(op, err)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}
