// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package duo

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// The routes the external agent actions send, for project "g/p" (escaped as
// one segment) and session 7.
const (
	identitiesRoute  = "/api/v4/projects/g%2Fp/ai_agent/identities"
	sessionsRoute    = "/api/v4/projects/g%2Fp/ai_agent/sessions"
	sessionRoute     = "/api/v4/projects/g%2Fp/ai_agent/sessions/7"
	auditEventsRoute = "/api/v4/projects/g%2Fp/ai_agent/audit_events"
	fingerprint      = "a3f1c2d4e5b60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"
	cloudEventID     = "0f8fad5b-d9cb-469f-a165-70867728950e"
)

// sessionAnswer is a session as API::Entities::Ai::ExternalAgents::Session
// renders one that is running, its finish time null.
const sessionAnswer = `{
	"id":7,"agent_type":"claude-code","user_id":1,"status":"running","flow_type":"external_agent",
	"glab_version":"glab 1.121.0","agent_version":"2.1.295","sync_type":"hook","external_xid":"uuid-1",
	"parent_external_xid":null,"session_started_at":"2026-06-17T00:00:00.000Z","session_finished_at":null,
	"created_at":"2026-06-17T00:00:00.000Z","updated_at":"2026-06-17T00:00:01.000Z"
}`

// wantSession is sessionAnswer decoded.
func wantSession() AgentSessionOutput {
	return AgentSessionOutput{
		ID: 7, AgentType: "claude-code", UserID: 1, Status: "running", FlowType: "external_agent",
		GlabVersion: "glab 1.121.0", AgentVersion: "2.1.295", SyncType: "hook", ExternalXID: "uuid-1",
		SessionStartedAt: "2026-06-17T00:00:00.000Z", CreatedAt: "2026-06-17T00:00:00.000Z", UpdatedAt: "2026-06-17T00:00:01.000Z",
	}
}

// TestRegisterAgentIdentity_SendsTheAgentAndTheMachine asserts the route,
// the body and the identity decoded, and the checks made before a request.
func TestRegisterAgentIdentity_SendsTheAgentAndTheMachine(t *testing.T) {
	client, got := recordingClient(t, http.StatusCreated, `{"id":3,"agent_type":"claude-code","revoked_at":null,"created_at":"2026-06-17T00:00:00.000Z"}`, "")
	out, err := RegisterAgentIdentity(t.Context(), client, AgentIdentityRegisterInput{ProjectID: "g/p", AgentType: "claude-code", MachineFingerprint: fingerprint})
	if err != nil {
		t.Fatalf("RegisterAgentIdentity() error: %v", err)
	}
	assertSent(t, got, http.MethodPost, identitiesRoute)
	assertBodyKeys(t, got, "agent_type", "machine_fingerprint")
	want := AgentIdentityOutput{ID: 3, AgentType: "claude-code", CreatedAt: "2026-06-17T00:00:00.000Z"}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("RegisterAgentIdentity() = %+v, want %+v", out, want)
	}
	cases := map[string]struct {
		in   AgentIdentityRegisterInput
		want string
	}{
		"no project":        {in: AgentIdentityRegisterInput{AgentType: "codex", MachineFingerprint: fingerprint}, want: "project_id"},
		"no agent type":     {in: AgentIdentityRegisterInput{ProjectID: "g/p", MachineFingerprint: fingerprint}, want: "agent_type"},
		"short fingerprint": {in: AgentIdentityRegisterInput{ProjectID: "g/p", AgentType: "codex", MachineFingerprint: "abc"}, want: "64 hexadecimal"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, refused := RegisterAgentIdentity(t.Context(), client, tc.in)
			if refused == nil || !strings.Contains(refused.Error(), tc.want) {
				t.Errorf("RegisterAgentIdentity() error = %v, want it to say %q", refused, tc.want)
			}
		})
	}
}

// TestCreateAgentSession_SendsOnlyWhatWasGiven asserts the route, the body
// keys and the session decoded, and the checks made before a request.
func TestCreateAgentSession_SendsOnlyWhatWasGiven(t *testing.T) {
	client, got := recordingClient(t, http.StatusCreated, sessionAnswer, "")
	out, err := CreateAgentSession(t.Context(), client, AgentSessionCreateInput{
		ProjectID: "g/p", AgentIdentityID: 3, AgentType: "claude-code", SyncType: "hook", Goal: "Fix it", IdempotencyKey: cloudEventID,
	})
	if err != nil {
		t.Fatalf("CreateAgentSession() error: %v", err)
	}
	assertSent(t, got, http.MethodPost, sessionsRoute)
	assertBodyKeys(t, got, "agent_identity_id", "agent_type", "sync_type", "goal", "idempotency_key")
	if !reflect.DeepEqual(out, wantSession()) {
		t.Errorf("CreateAgentSession() = %+v, want %+v", out, wantSession())
	}
	for name, tc := range map[string]struct {
		in   AgentSessionCreateInput
		want string
	}{
		"no project":    {in: AgentSessionCreateInput{AgentIdentityID: 3, AgentType: "codex", SyncType: "hook"}, want: "project_id"},
		"no identity":   {in: AgentSessionCreateInput{ProjectID: "g/p", AgentType: "codex", SyncType: "hook"}, want: errSessionCreateFields},
		"no agent type": {in: AgentSessionCreateInput{ProjectID: "g/p", AgentIdentityID: 3, SyncType: "hook"}, want: errSessionCreateFields},
		"no sync":       {in: AgentSessionCreateInput{ProjectID: "g/p", AgentIdentityID: 3, AgentType: "codex"}, want: errSessionCreateFields},
	} {
		t.Run(name, func(t *testing.T) {
			if _, refused := CreateAgentSession(t.Context(), client, tc.in); refused == nil || !strings.Contains(refused.Error(), tc.want) {
				t.Errorf("CreateAgentSession() error = %v, want it to say %q", refused, tc.want)
			}
		})
	}
}

// TestCreateAgentSession_EveryAttribute_IsSentUnderGitLabsName asserts that
// a session create sets every attribute the input offers in the body under
// the name POST /projects/:id/ai_agent/sessions declares
// (ee/lib/api/ai/external_agents/sessions.rb), the optional ones included.
func TestCreateAgentSession_EveryAttribute_IsSentUnderGitLabsName(t *testing.T) {
	client, got := recordingClient(t, http.StatusCreated, sessionAnswer, "")
	if _, err := CreateAgentSession(t.Context(), client, AgentSessionCreateInput{
		ProjectID: "g/p", AgentIdentityID: 3, AgentType: "claude-code", SyncType: "hook", Goal: "Fix it",
		StartedAt: "2026-06-17T00:00:00Z", IdempotencyKey: cloudEventID, ParentIdempotencyKey: "run-1",
		WorkflowDefinition: "external_agent/v1", GlabVersion: "glab 1.121.0", AgentVersion: "2.1.295",
	}); err != nil {
		t.Fatalf("CreateAgentSession() error: %v", err)
	}
	assertSent(t, got, http.MethodPost, sessionsRoute)
	assertBodyKeys(t, got,
		"agent_identity_id", "agent_type", "sync_type", "goal", "started_at", "idempotency_key",
		"parent_idempotency_key", "workflow_definition", "glab_version", "agent_version")
	for key, want := range map[string]string{
		"parent_idempotency_key": `"run-1"`, "workflow_definition": `"external_agent/v1"`,
		"glab_version": `"glab 1.121.0"`, "agent_version": `"2.1.295"`,
	} {
		t.Run(key, func(t *testing.T) {
			if string(got.body[key]) != want {
				t.Errorf("%s = %s, want %s", key, got.body[key], want)
			}
		})
	}
}

// TestListAgentSessions_EveryFilterAndThePage_AreSent asserts that a listing
// sends both bounds of the creation time and the page the caller asked for,
// which GET /projects/:id/ai_agent/sessions declares with use :pagination.
func TestListAgentSessions_EveryFilterAndThePage_AreSent(t *testing.T) {
	client, got := recordingClient(t, http.StatusOK, "["+sessionAnswer+"]", "")
	if _, err := ListAgentSessions(t.Context(), client, AgentSessionListInput{
		ProjectID: "g/p", AgentType: "claude-code", Status: "running",
		CreatedAfter: "2026-06-01T00:00:00Z", CreatedBefore: "2026-06-30T00:00:00Z",
		Page: 2, PerPage: 5,
	}); err != nil {
		t.Fatalf("ListAgentSessions() error: %v", err)
	}
	assertSent(t, got, http.MethodGet, sessionsRoute)
	for key, want := range map[string]string{
		"agent_type": "claude-code", "status": "running", "created_after": "2026-06-01T00:00:00Z",
		"created_before": "2026-06-30T00:00:00Z", "page": "2", "per_page": "5",
	} {
		t.Run(key, func(t *testing.T) {
			if got.query.Get(key) != want {
				t.Errorf("query %s = %q, want %q", key, got.query.Get(key), want)
			}
		})
	}
}

// TestListAgentSessions_SendsTheFiltersAndThePage asserts the query and the
// page of sessions with its pagination.
func TestListAgentSessions_SendsTheFiltersAndThePage(t *testing.T) {
	client, got := recordingClient(t, http.StatusOK, "["+sessionAnswer+"]", "")
	out, err := ListAgentSessions(t.Context(), client, AgentSessionListInput{
		ProjectID: "g/p", AgentType: "claude-code", Status: "running", CreatedAfter: "2026-06-01T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("ListAgentSessions() error: %v", err)
	}
	assertSent(t, got, http.MethodGet, sessionsRoute)
	if got.query.Get("agent_type") != "claude-code" || got.query.Get("status") != "running" ||
		got.query.Get("created_after") != "2026-06-01T00:00:00Z" || got.query.Has("created_before") {
		t.Errorf("query = %v, want the three filters set and no other", got.query)
	}
	if len(out.Sessions) != 1 || !reflect.DeepEqual(out.Sessions[0], wantSession()) {
		t.Errorf("Sessions = %+v, want the one session", out.Sessions)
	}
	if _, err = ListAgentSessions(t.Context(), client, AgentSessionListInput{}); err == nil {
		t.Error("ListAgentSessions() without project_id error = nil, want it refused")
	}
}

// TestCompleteAgentSession_SendsTheEndState asserts the route, the body and
// the checks made before a request.
func TestCompleteAgentSession_SendsTheEndState(t *testing.T) {
	client, got := recordingClient(t, http.StatusOK, sessionAnswer, "")
	if _, err := CompleteAgentSession(t.Context(), client, AgentSessionCompleteInput{ProjectID: "g/p", SessionID: 7, Status: "completed", JSONLSHA256: fingerprint}); err != nil {
		t.Fatalf("CompleteAgentSession() error: %v", err)
	}
	assertSent(t, got, http.MethodPatch, sessionRoute)
	assertBodyKeys(t, got, "status", "jsonl_sha256")
	cases := map[string]struct {
		in   AgentSessionCompleteInput
		want string
	}{
		"no project":     {in: AgentSessionCompleteInput{SessionID: 7, Status: "failed"}, want: "project_id"},
		"no session":     {in: AgentSessionCompleteInput{ProjectID: "g/p", Status: "failed"}, want: "session_id"},
		"no status":      {in: AgentSessionCompleteInput{ProjectID: "g/p", SessionID: 7}, want: "status"},
		"bad transcript": {in: AgentSessionCompleteInput{ProjectID: "g/p", SessionID: 7, Status: "failed", JSONLSHA256: "zz"}, want: "jsonl_sha256"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := CompleteAgentSession(t.Context(), client, tc.in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("CompleteAgentSession() error = %v, want it to say %q", err, tc.want)
			}
		})
	}
}

// TestIngestAgentAuditEvents_SendsTheBatch asserts the route, the body and
// the count answered, and the checks made before a request.
func TestIngestAgentAuditEvents_SendsTheBatch(t *testing.T) {
	client, got := recordingClient(t, http.StatusAccepted, `{"count":1}`, "")
	event := AuditEventInput{EventName: "tool_call", CloudEventID: cloudEventID, OccurredAt: "2026-06-17T00:00:00Z", Details: map[string]any{"tool": "bash"}}
	out, err := IngestAgentAuditEvents(t.Context(), client, AgentAuditEventCreateInput{ProjectID: "g/p", SessionID: 7, Events: []AuditEventInput{event}})
	if err != nil {
		t.Fatalf("IngestAgentAuditEvents() error: %v", err)
	}
	assertSent(t, got, http.MethodPost, auditEventsRoute)
	assertBodyKeys(t, got, "session_id", "events")
	if out.Count != 1 || out.SessionID != 7 {
		t.Errorf("IngestAgentAuditEvents() = %+v, want one event for session 7", out)
	}
	tooMany := make([]AuditEventInput, maxAuditEvents+1)
	for i := range tooMany {
		tooMany[i] = event
	}
	cases := map[string]struct {
		in   AgentAuditEventCreateInput
		want string
	}{
		"no project": {in: AgentAuditEventCreateInput{SessionID: 7, Events: []AuditEventInput{event}}, want: "project_id"},
		"no session": {in: AgentAuditEventCreateInput{ProjectID: "g/p", Events: []AuditEventInput{event}}, want: "session_id"},
		"no events":  {in: AgentAuditEventCreateInput{ProjectID: "g/p", SessionID: 7}, want: "between 1 and 500"},
		"too many":   {in: AgentAuditEventCreateInput{ProjectID: "g/p", SessionID: 7, Events: tooMany}, want: "between 1 and 500"},
		"bad id": {
			in:   AgentAuditEventCreateInput{ProjectID: "g/p", SessionID: 7, Events: []AuditEventInput{{EventName: "x", CloudEventID: "nope", OccurredAt: "2026-06-17T00:00:00Z"}}},
			want: "UUID",
		},
		"no event name": {
			in:   AgentAuditEventCreateInput{ProjectID: "g/p", SessionID: 7, Events: []AuditEventInput{{CloudEventID: cloudEventID, OccurredAt: "2026-06-17T00:00:00Z"}}},
			want: errAuditEventShape,
		},
		"no time": {
			in:   AgentAuditEventCreateInput{ProjectID: "g/p", SessionID: 7, Events: []AuditEventInput{event, {EventName: "x", CloudEventID: cloudEventID}}},
			want: errAuditEventShape,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, refused := IngestAgentAuditEvents(t.Context(), client, tc.in)
			if refused == nil || !strings.Contains(refused.Error(), tc.want) {
				t.Errorf("IngestAgentAuditEvents() error = %v, want it to say %q", refused, tc.want)
			}
		})
	}
}

// TestAgentTimestamps_AreRefusedWhenTheyDoNotParse asserts that a session's
// start, a listing's bounds and an event's time that are not timestamps are
// refused naming the input, before any request, and that a valid start is
// sent as RFC 3339.
func TestAgentTimestamps_AreRefusedWhenTheyDoNotParse(t *testing.T) {
	client, got := recordingClient(t, http.StatusCreated, sessionAnswer, "")
	if _, err := CreateAgentSession(t.Context(), client, AgentSessionCreateInput{ProjectID: "g/p", AgentIdentityID: 3, AgentType: "codex", SyncType: "hook", StartedAt: "2026-06-17"}); err != nil {
		t.Fatalf("CreateAgentSession() error: %v", err)
	}
	if string(got.body["started_at"]) != `"2026-06-17T00:00:00Z"` {
		t.Errorf("started_at = %s, want the date as an RFC 3339 timestamp", got.body["started_at"])
	}
	got.method = ""
	cases := map[string]struct {
		call func() error
		want string
	}{
		"started_at": {call: func() error {
			_, err := CreateAgentSession(t.Context(), client, AgentSessionCreateInput{ProjectID: "g/p", AgentIdentityID: 3, AgentType: "codex", SyncType: "hook", StartedAt: "soon"})
			return err
		}, want: "started_at"},
		"created_after": {call: func() error {
			_, err := ListAgentSessions(t.Context(), client, AgentSessionListInput{ProjectID: "g/p", CreatedAfter: "yesterday"})
			return err
		}, want: "created_after"},
		"created_before": {call: func() error {
			_, err := ListAgentSessions(t.Context(), client, AgentSessionListInput{ProjectID: "g/p", CreatedBefore: "tomorrow"})
			return err
		}, want: "created_before"},
		"occurred_at": {call: func() error {
			_, err := IngestAgentAuditEvents(t.Context(), client, AgentAuditEventCreateInput{ProjectID: "g/p", SessionID: 7, Events: []AuditEventInput{{EventName: "x", CloudEventID: cloudEventID, OccurredAt: "now"}}})
			return err
		}, want: "occurred_at"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if err := tc.call(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to name %s", err, tc.want)
			}
		})
	}
	if got.method != "" {
		t.Errorf("a refused call reached GitLab: %s %s", got.method, got.path)
	}
}

// TestAgentError_NamesWhatToDoForEachStatus asserts the hint each status of
// an external agent refusal carries, a listing's other errors wrapped as a
// read.
func TestAgentError_NamesWhatToDoForEachStatus(t *testing.T) {
	cases := map[string]struct {
		status int
		want   string
	}{
		"not found":   {status: http.StatusNotFound, want: "ai_agent_session_tracking"},
		"forbidden":   {status: http.StatusForbidden, want: "AI Catalog"},
		"bad request": {status: http.StatusBadRequest, want: "sync_type"},
		"server":      {status: http.StatusInternalServerError, want: "list external agent sessions"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			client, _ := recordingClient(t, tc.status, `{"message":"no"}`, "")
			_, err := ListAgentSessions(t.Context(), client, AgentSessionListInput{ProjectID: "g/p"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("ListAgentSessions() error = %v, want it to say %q", err, tc.want)
			}
		})
	}
	server, _ := recordingClient(t, http.StatusInternalServerError, `{"message":"boom"}`, "")
	if _, err := CompleteAgentSession(t.Context(), server, AgentSessionCompleteInput{ProjectID: "g/p", SessionID: 7, Status: "failed"}); err == nil {
		t.Error("CompleteAgentSession() error = nil, want the server error")
	}
}
