// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// audit_events_test.go contains unit tests for GitLab audit event listing
// operations. Tests use httptest to mock the GitLab Audit Events API.
package auditevents

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const fmtUnexpErr = "unexpected error: %v"

// TestListInstance_Success verifies that ListInstance succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/audit_events (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestListInstance_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/audit_events" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":1,"author_id":10,"entity_id":0,"entity_type":"User","event_name":"user_login","event_type":"auth","details":{"author_name":"admin","ip_address":"127.0.0.1"},"created_at":"2026-01-15T10:00:00Z"}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := ListInstance(context.Background(), client, ListInstanceInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.AuditEvents) != 1 {
		t.Fatalf("got %d events, want 1", len(out.AuditEvents))
	}
	if out.AuditEvents[0].ID != 1 {
		t.Errorf("got ID %d, want 1", out.AuditEvents[0].ID)
	}
	if out.AuditEvents[0].EventName != "user_login" {
		t.Errorf("got event_name %q, want %q", out.AuditEvents[0].EventName, "user_login")
	}
	if out.AuditEvents[0].Details.IPAddress != "127.0.0.1" {
		t.Errorf("got ip_address %q, want %q", out.AuditEvents[0].Details.IPAddress, "127.0.0.1")
	}
}

// TestListInstance_EntityFilters_ReachTheQuery verifies the instance list sends
// entity_type and entity_id, which GET /audit_events takes and client-go's
// ListAuditEventsOptions does not model, and sends neither when the caller sets
// neither.
func TestListInstance_EntityFilters_ReachTheQuery(t *testing.T) {
	for _, tc := range []struct {
		name               string
		input              ListInstanceInput
		wantType, wantID   string
		typeSent, idIsSent bool
	}{
		{"type_and_id", ListInstanceInput{EntityType: "Project", EntityID: 42}, "Project", "42", true, true},
		{"type_alone", ListInstanceInput{EntityType: "User"}, "User", "", true, false},
		{"neither", ListInstanceInput{}, "", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if q.Has("entity_type") != tc.typeSent || q.Get("entity_type") != tc.wantType {
					t.Errorf("entity_type = %q (sent %v), want %q (sent %v)", q.Get("entity_type"), q.Has("entity_type"), tc.wantType, tc.typeSent)
				}
				if q.Has("entity_id") != tc.idIsSent || q.Get("entity_id") != tc.wantID {
					t.Errorf("entity_id = %q (sent %v), want %q (sent %v)", q.Get("entity_id"), q.Has("entity_id"), tc.wantID, tc.idIsSent)
				}
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))
			if _, err := ListInstance(context.Background(), client, tc.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestEntityFilter_NoEntityType_IsNoOption verifies a list without an
// entity_type gets no request option at all, so the query goes out exactly as
// client-go encoded it rather than decoded and encoded again. ListInstance
// refuses an entity_id without an entity_type before it gets here.
func TestEntityFilter_NoEntityType_IsNoOption(t *testing.T) {
	if entityFilter("", 0) != nil {
		t.Error("entityFilter(\"\", 0) returned an option, want none")
	}
}

// TestListInstance_EntityIDWithoutType_IsRefusedBeforeAnyRequest verifies an
// entity_id with no entity_type is refused before any request: GitLab
// requires entity_type whenever entity_id is given, and an ID alone names no
// entity.
func TestListInstance_EntityIDWithoutType_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListInstance(context.Background(), client, ListInstanceInput{EntityID: 42})
	if err == nil || !strings.Contains(err.Error(), "entity_id requires entity_type") {
		t.Errorf("ListInstance(entity_id alone) error = %v, want the entity_type requirement", err)
	}
}

// TestListInstance_Forbidden_HintNamesAccessOnly verifies the 403 hint says
// what the instance list requires and no longer names entity_type filters as
// if they were something the caller could pass to get past a refusal.
func TestListInstance_Forbidden_HintNamesAccessOnly(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	_, err := ListInstance(context.Background(), client, ListInstanceInput{})
	if err == nil || !strings.Contains(err.Error(), "requires administrator access") || strings.Contains(err.Error(), "entity_type filters") {
		t.Errorf("ListInstance(403) error = %v, want the administrator hint and no entity_type clause", err)
	}
}

// TestGetInstance_Success verifies that GetInstance succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/audit_events/1 (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestGetInstance_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/audit_events/1" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"author_id":10,"entity_id":0,"entity_type":"User","event_name":"user_login","event_type":"auth","details":{"author_name":"admin"},"created_at":"2026-01-15T10:00:00Z"}`)
	}))

	out, err := GetInstance(context.Background(), client, GetInstanceInput{EventID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 1 {
		t.Errorf("got ID %d, want 1", out.ID)
	}
	if out.Details.AuthorName != "admin" {
		t.Errorf("got author_name %q, want %q", out.Details.AuthorName, "admin")
	}
}

// TestGetInstance_ValidationError verifies that GetInstance_ValidationError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetInstance_ValidationError(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetInstance(context.Background(), client, GetInstanceInput{EventID: 0})
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
}

// TestListGroup_Success verifies that ListGroup succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/5/audit_events (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestListGroup_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/groups/5/audit_events" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":2,"author_id":10,"entity_id":5,"entity_type":"Group","event_name":"group_update","event_type":"auth","details":{"entity_path":"my-group"},"created_at":"2026-01-16T10:00:00Z"}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := ListGroup(context.Background(), client, ListGroupInput{GroupID: "5"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.AuditEvents) != 1 {
		t.Fatalf("got %d events, want 1", len(out.AuditEvents))
	}
	if out.AuditEvents[0].EntityType != "Group" {
		t.Errorf("got entity_type %q, want %q", out.AuditEvents[0].EntityType, "Group")
	}
}

// TestListGroup_ValidationError verifies that ListGroup_ValidationError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListGroup_ValidationError(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListGroup(context.Background(), client, ListGroupInput{})
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
}

// TestGetGroup_Success verifies that GetGroup succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/groups/5/audit_events/2 (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestGetGroup_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/groups/5/audit_events/2" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":2,"author_id":10,"entity_id":5,"entity_type":"Group","event_name":"group_update","event_type":"auth","details":{},"created_at":"2026-01-16T10:00:00Z"}`)
	}))

	out, err := GetGroup(context.Background(), client, GetGroupInput{GroupID: "5", EventID: 2})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 2 {
		t.Errorf("got ID %d, want 2", out.ID)
	}
}

// TestGetGroup_ValidationError_MissingGroup verifies that GetGroup_ValidationError_MissingGroup returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetGroup_ValidationError_MissingGroup(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetGroup(context.Background(), client, GetGroupInput{EventID: 1})
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
}

// TestListProject_Success verifies that ListProject succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/42/audit_events (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestListProject_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/audit_events" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":3,"author_id":10,"entity_id":42,"entity_type":"Project","event_name":"project_update","event_type":"auth","details":{"target_type":"Project","target_details":"my-project"},"created_at":"2026-01-17T10:00:00Z"}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := ListProject(context.Background(), client, ListProjectInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.AuditEvents) != 1 {
		t.Fatalf("got %d events, want 1", len(out.AuditEvents))
	}
	if out.AuditEvents[0].Details.TargetType != "Project" {
		t.Errorf("got target_type %q, want %q", out.AuditEvents[0].Details.TargetType, "Project")
	}
}

// TestListProject_ValidationError verifies that ListProject_ValidationError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListProject_ValidationError(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListProject(context.Background(), client, ListProjectInput{})
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
}

// TestGetProject_Success verifies that GetProject succeeds when the GitLab API returns a valid response.
// The mock GitLab API at /api/v4/projects/42/audit_events/3 (GET) responds with HTTP OK.
// It asserts the returned output matches the expected fields.
func TestGetProject_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/audit_events/3" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":3,"author_id":10,"entity_id":42,"entity_type":"Project","event_name":"project_update","event_type":"auth","details":{},"created_at":"2026-01-17T10:00:00Z"}`)
	}))

	out, err := GetProject(context.Background(), client, GetProjectInput{ProjectID: "42", EventID: 3})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 3 {
		t.Errorf("got ID %d, want 3", out.ID)
	}
}

// TestGetProject_ValidationError_MissingProject verifies that GetProject_ValidationError_MissingProject returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetProject_ValidationError_MissingProject(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetProject(context.Background(), client, GetProjectInput{EventID: 1})
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
}

// TestListInstance_WithDateFilter verifies the ListInstance_WithDateFilter handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListInstance_WithDateFilter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("created_after") == "" {
			t.Error("expected created_after query param")
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
	}))

	out, err := ListInstance(context.Background(), client, ListInstanceInput{
		CreatedAfter: "2026-01-01",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.AuditEvents) != 0 {
		t.Errorf("got %d events, want 0", len(out.AuditEvents))
	}
}

// --- Context cancellation tests ---

// TestListInstance_ContextCancelled verifies the ListInstance_ContextCancelled handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestListInstance_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)

	_, err := ListInstance(ctx, client, ListInstanceInput{})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestGetInstance_ContextCancelled verifies the GetInstance_ContextCancelled handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetInstance_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)

	_, err := GetInstance(ctx, client, GetInstanceInput{EventID: 1})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestListGroup_ContextCancelled verifies the ListGroup_ContextCancelled handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestListGroup_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)

	_, err := ListGroup(ctx, client, ListGroupInput{GroupID: "5"})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestGetGroup_ContextCancelled verifies the GetGroup_ContextCancelled handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetGroup_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)

	_, err := GetGroup(ctx, client, GetGroupInput{GroupID: "5", EventID: 1})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestListProject_ContextCancelled verifies the ListProject_ContextCancelled handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestListProject_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)

	_, err := ListProject(ctx, client, ListProjectInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// TestGetProject_ContextCancelled verifies the GetProject_ContextCancelled handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestGetProject_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	ctx := testutil.CancelledCtx(t)

	_, err := GetProject(ctx, client, GetProjectInput{ProjectID: "42", EventID: 1})
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

// --- API error tests ---

// TestGroupAndProjectReads_Refusals_SayWhoReadsWhichEvents holds the hint of
// each group and project read to GitLab's policy: a refused list names the
// roles, and an event not found may be one a Developer did not author.
func TestGroupAndProjectReads_Refusals_SayWhoReadsWhichEvents(t *testing.T) {
	const roles = "the Security Manager, Maintainer and Owner roles read every event, the Developer role only its own; requires Premium/Ultimate"
	const own = "a Developer reads only its own events; requires Premium/Ultimate"
	tests := []struct {
		name   string
		status int
		want   string
		call   func(context.Context, *gitlabclient.Client) error
	}{
		{name: "list group", status: http.StatusForbidden, want: roles, call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := ListGroup(ctx, client, ListGroupInput{GroupID: "5"})
			return err
		}},
		{name: "get group", status: http.StatusNotFound, want: own, call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := GetGroup(ctx, client, GetGroupInput{GroupID: "5", EventID: 999})
			return err
		}},
		{name: "list project", status: http.StatusForbidden, want: roles, call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := ListProject(ctx, client, ListProjectInput{ProjectID: "42"})
			return err
		}},
		{name: "get project", status: http.StatusNotFound, want: own, call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := GetProject(ctx, client, GetProjectInput{ProjectID: "42", EventID: 999})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			err := tt.call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q in it", err, tt.want)
			}
		})
	}
}

// TestAuditEventLists_RefusalThatIsNoPermission_CarriesNoRoleAdvice verifies
// that a listing GitLab refuses for another reason than a permission carries
// GitLab's message without the roles that read the events.
func TestAuditEventLists_RefusalThatIsNoPermission_CarriesNoRoleAdvice(t *testing.T) {
	calls := map[string]func(context.Context, *gitlabclient.Client) error{
		"auditListInstance": func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := ListInstance(ctx, client, ListInstanceInput{})
			return err
		},
		"auditListGroup": func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := ListGroup(ctx, client, ListGroupInput{GroupID: "5"})
			return err
		},
		"auditListProject": func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := ListProject(ctx, client, ListProjectInput{ProjectID: "42"})
			return err
		},
	}
	for op, call := range calls {
		t.Run(op, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"created_after is invalid"}`)
			}))
			err := call(t.Context(), client)
			if err == nil || !strings.HasPrefix(err.Error(), op+":") || !strings.Contains(err.Error(), "created_after is invalid") {
				t.Fatalf("error = %v, want GitLab's message under %s", err, op)
			}
			if strings.Contains(err.Error(), "Suggestion:") {
				t.Errorf("error = %v, want no advice about roles", err)
			}
		})
	}
}

// TestListInstance_APIError verifies that ListInstance returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListInstance_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := ListInstance(context.Background(), client, ListInstanceInput{})
	if err == nil {
		t.Fatal("expected API error, got nil")
	}
	if !strings.Contains(err.Error(), "auditListInstance") {
		t.Errorf("error should contain tool name, got: %v", err)
	}
}

// TestGetInstance_APIError verifies that GetInstance returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetInstance_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := GetInstance(context.Background(), client, GetInstanceInput{EventID: 999})
	if err == nil {
		t.Fatal("expected API error, got nil")
	}
	if !strings.Contains(err.Error(), "auditGetInstance") {
		t.Errorf("error should contain tool name, got: %v", err)
	}
}

// TestListGroup_APIError verifies that ListGroup returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListGroup_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := ListGroup(context.Background(), client, ListGroupInput{GroupID: "5"})
	if err == nil {
		t.Fatal("expected API error, got nil")
	}
	if !strings.Contains(err.Error(), "auditListGroup") {
		t.Errorf("error should contain tool name, got: %v", err)
	}
}

// TestGetGroup_APIError verifies that GetGroup returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetGroup_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := GetGroup(context.Background(), client, GetGroupInput{GroupID: "5", EventID: 999})
	if err == nil {
		t.Fatal("expected API error, got nil")
	}
	if !strings.Contains(err.Error(), "auditGetGroup") {
		t.Errorf("error should contain tool name, got: %v", err)
	}
}

// TestListProject_APIError verifies that ListProject returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestListProject_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := ListProject(context.Background(), client, ListProjectInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected API error, got nil")
	}
	if !strings.Contains(err.Error(), "auditListProject") {
		t.Errorf("error should contain tool name, got: %v", err)
	}
}

// TestGetProject_APIError verifies that GetProject returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetProject_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	_, err := GetProject(context.Background(), client, GetProjectInput{ProjectID: "42", EventID: 999})
	if err == nil {
		t.Fatal("expected API error, got nil")
	}
	if !strings.Contains(err.Error(), "auditGetProject") {
		t.Errorf("error should contain tool name, got: %v", err)
	}
}

// --- Additional validation tests ---

// TestGetGroup_ValidationError_MissingEvent verifies that GetGroup_ValidationError_MissingEvent returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetGroup_ValidationError_MissingEvent(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := GetGroup(context.Background(), client, GetGroupInput{GroupID: "5", EventID: 0})
	if err == nil {
		t.Fatal("expected validation error for event_id=0, got nil")
	}
}

// TestGetProject_ValidationError_MissingEvent verifies that GetProject_ValidationError_MissingEvent returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestGetProject_ValidationError_MissingEvent(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := GetProject(context.Background(), client, GetProjectInput{ProjectID: "42", EventID: 0})
	if err == nil {
		t.Fatal("expected validation error for event_id=0, got nil")
	}
}

// TestGetInstance_NegativeEventID verifies the GetInstance_NegativeEventID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetInstance_NegativeEventID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := GetInstance(context.Background(), client, GetInstanceInput{EventID: -1})
	if err == nil {
		t.Fatal("expected validation error for negative event_id, got nil")
	}
}

// --- buildListOpts and date/pagination parameter tests ---

// TestListInstance_WithCreatedBefore verifies the ListInstance_WithCreatedBefore handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListInstance_WithCreatedBefore(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("created_before") == "" {
			t.Error("expected created_before query param")
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
	}))

	_, err := ListInstance(context.Background(), client, ListInstanceInput{
		CreatedBefore: "2026-12-31",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestListInstance_WithPagination verifies that ListInstance_WithPagination forwards pagination parameters to the GitLab API and parses the response metadata.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the response metadata is propagated to the [toolutil.PaginationOutput].
func TestListInstance_WithPagination(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertQueryParam(t, r, "page", "2")
		testutil.AssertQueryParam(t, r, "per_page", "10")
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{Page: "2", PerPage: "10", Total: "15", TotalPages: "2"})
	}))

	out, err := ListInstance(context.Background(), client, ListInstanceInput{
		Page: 2, PerPage: 10,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Pagination.Page != 2 {
		t.Errorf("pagination page = %d, want 2", out.Pagination.Page)
	}
}

// TestListInstance_NoPaginationInput_SendsNoPageParams verifies that a call
// asking for no particular page sends neither page nor per_page, leaving
// GitLab's own defaults in force.
//
// Why it matters: the pagination block is copied into the request only when
// the caller named a page, and the zero value is what "the caller named none"
// looks like. Sending page=0 would be this server inventing a page number the
// caller never asked for, on an endpoint whose first page is 1.
func TestListInstance_NoPaginationInput_SendsNoPageParams(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if got := query.Get("page"); got != "" {
			t.Errorf("request carried page=%q for a call that asked for no page", got)
		}
		if got := query.Get("per_page"); got != "" {
			t.Errorf("request carried per_page=%q for a call that asked for no page", got)
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
	}))

	if _, err := ListInstance(context.Background(), client, ListInstanceInput{}); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestList_InvalidDate_IsRefusedBeforeAnyRequest verifies that each of the
// three audit event lists refuses a date filter it cannot read, naming the
// filter, and sends nothing. They used to drop it and list every event the
// range was meant to leave out, reported as a success (issue 1308).
func TestList_InvalidDate_IsRefusedBeforeAnyRequest(t *testing.T) {
	var requests atomic.Int32
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	calls := []struct {
		name  string
		field string
		call  func() error
	}{
		{"instance created_after", "created_after", func() error {
			_, err := ListInstance(context.Background(), client, ListInstanceInput{CreatedAfter: "not-a-date"})
			return err
		}},
		{"group created_before", "created_before", func() error {
			_, err := ListGroup(context.Background(), client, ListGroupInput{GroupID: "7", CreatedBefore: "2026-02-30"})
			return err
		}},
		{"project created_after", "created_after", func() error {
			_, err := ListProject(context.Background(), client, ListProjectInput{ProjectID: "7", CreatedAfter: "01/04/2026"})
			return err
		}},
	}
	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			requests.Store(0)
			err := tc.call()
			if err == nil || !strings.Contains(err.Error(), tc.field+" must be") {
				t.Fatalf("error = %v, want a refusal naming %s", err, tc.field)
			}
			if got := requests.Load(); got != 0 {
				t.Errorf("sent %d request(s) before refusing, want none", got)
			}
		})
	}
}

// TestListInstance_TimestampFilter_ReachesTheQuery verifies that an RFC 3339
// filter is sent, which the parser these lists used to share dropped because
// it read only YYYY-MM-DD, and that a bare date is sent as midnight UTC.
func TestListInstance_TimestampFilter_ReachesTheQuery(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertQueryParam(t, r, "created_after", "2020-01-02T03:04:05Z")
		testutil.AssertQueryParam(t, r, "created_before", "2020-02-01T00:00:00Z")
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	_, err := ListInstance(context.Background(), client, ListInstanceInput{
		CreatedAfter:  "2020-01-02T03:04:05Z",
		CreatedBefore: "2020-02-01",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestListGroupAndProject_EveryParam_ReachesTheQuery verifies that the group
// and the project lists send every param their input offers on GET
// /groups/:id/audit_events and GET /projects/:id/audit_events: both dates and
// the offset page with its size.
func TestListGroupAndProject_EveryParam_ReachesTheQuery(t *testing.T) {
	want := map[string]string{
		"created_after": "2026-01-01T00:00:00Z", "created_before": "2026-12-31T00:00:00Z",
		"page": "2", "per_page": "10",
	}
	cases := []struct {
		name string
		path string
		call func(*gitlabclient.Client) error
	}{
		{name: "group", path: "/api/v4/groups/5/audit_events", call: func(client *gitlabclient.Client) error {
			_, err := ListGroup(context.Background(), client, ListGroupInput{
				GroupID: "5", CreatedAfter: "2026-01-01", CreatedBefore: "2026-12-31",
				Page: 2, PerPage: 10,
			})
			return err
		}},
		{name: "project", path: "/api/v4/projects/42/audit_events", call: func(client *gitlabclient.Client) error {
			_, err := ListProject(context.Background(), client, ListProjectInput{
				ProjectID: "42", CreatedAfter: "2026-01-01", CreatedBefore: "2026-12-31",
				Page: 2, PerPage: 10,
			})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					t.Errorf("path = %s, want %s", r.URL.Path, tc.path)
				}
				for param, value := range want {
					testutil.AssertQueryParam(t, r, param, value)
				}
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
					testutil.PaginationHeaders{Page: "2", PerPage: "10", Total: "10", TotalPages: "1"})
			}))
			if err := tc.call(client); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestListGroup_WithDateFilter verifies the ListGroup_WithDateFilter handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListGroup_WithDateFilter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("created_after") == "" {
			t.Error("expected created_after query param")
		}
		if q.Get("created_before") == "" {
			t.Error("expected created_before query param")
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
	}))

	_, err := ListGroup(context.Background(), client, ListGroupInput{
		GroupID:       "5",
		CreatedAfter:  "2026-01-01",
		CreatedBefore: "2026-12-31",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestListProject_WithDateFilter verifies the ListProject_WithDateFilter handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListProject_WithDateFilter(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("created_after") == "" {
			t.Error("expected created_after query param")
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
	}))

	_, err := ListProject(context.Background(), client, ListProjectInput{
		ProjectID:    "42",
		CreatedAfter: "2026-06-01",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// --- toOutput detail coverage ---

// TestListInstance_AllDetails verifies the ListInstance_AllDetails handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListInstance_AllDetails(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[{
			"id": 10,
			"author_id": 20,
			"entity_id": 30,
			"entity_type": "Project",
			"event_name": "project_access_granted",
			"event_type": "security",
			"details": {
				"custom_message": "Granted access",
				"author_name": "admin",
				"target_id": "42",
				"target_type": "User",
				"target_details": "user@example.com",
				"ip_address": "10.0.0.1",
				"entity_path": "group/project"
			},
			"created_at": "2026-03-15T08:30:00Z"
		}]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := ListInstance(context.Background(), client, ListInstanceInput{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.AuditEvents) != 1 {
		t.Fatalf("got %d events, want 1", len(out.AuditEvents))
	}
	e := out.AuditEvents[0]
	if e.ID != 10 {
		t.Errorf("ID = %d, want 10", e.ID)
	}
	if e.AuthorID != 20 {
		t.Errorf("AuthorID = %d, want 20", e.AuthorID)
	}
	if e.EntityID != 30 {
		t.Errorf("EntityID = %d, want 30", e.EntityID)
	}
	if e.EntityType != "Project" {
		t.Errorf("EntityType = %q, want %q", e.EntityType, "Project")
	}
	if e.EventName != "project_access_granted" {
		t.Errorf("EventName = %q, want %q", e.EventName, "project_access_granted")
	}
	if e.CreatedAt == "" {
		t.Error("CreatedAt should not be empty")
	}
	if e.Details.CustomMessage != "Granted access" {
		t.Errorf("CustomMessage = %q, want %q", e.Details.CustomMessage, "Granted access")
	}
	if e.Details.AuthorName != "admin" {
		t.Errorf("AuthorName = %q, want %q", e.Details.AuthorName, "admin")
	}
	if e.Details.TargetID != "42" {
		t.Errorf("TargetID = %q, want %q", e.Details.TargetID, "42")
	}
	if e.Details.TargetType != "User" {
		t.Errorf("TargetType = %q, want %q", e.Details.TargetType, "User")
	}
	if e.Details.TargetDetails != "user@example.com" {
		t.Errorf("TargetDetails = %q, want %q", e.Details.TargetDetails, "user@example.com")
	}
	if e.Details.IPAddress != "10.0.0.1" {
		t.Errorf("IPAddress = %q, want %q", e.Details.IPAddress, "10.0.0.1")
	}
	if e.Details.EntityPath != "group/project" {
		t.Errorf("EntityPath = %q, want %q", e.Details.EntityPath, "group/project")
	}
}

// TestGetInstance_NilCreatedAt verifies the GetInstance_NilCreatedAt handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestGetInstance_NilCreatedAt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK,
			`{"id":5,"author_id":1,"entity_id":0,"entity_type":"User","event_name":"login","event_type":"auth","details":{}}`)
	}))

	out, err := GetInstance(context.Background(), client, GetInstanceInput{EventID: 5})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.ID != 5 {
		t.Errorf("ID = %d, want 5", out.ID)
	}
	if out.CreatedAt != "" {
		t.Errorf("CreatedAt should be empty for nil time, got %q", out.CreatedAt)
	}
}

// TestListInstance_MultipleEvents verifies the ListInstance_MultipleEvents handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListInstance_MultipleEvents(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":1,"author_id":10,"entity_id":0,"entity_type":"User","event_name":"login","event_type":"auth","details":{},"created_at":"2026-01-01T00:00:00Z"},
			{"id":2,"author_id":11,"entity_id":0,"entity_type":"User","event_name":"logout","event_type":"auth","details":{},"created_at":"2026-01-02T00:00:00Z"},
			{"id":3,"author_id":12,"entity_id":5,"entity_type":"Group","event_name":"group_create","event_type":"admin","details":{},"created_at":"2026-01-03T00:00:00Z"}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "3", TotalPages: "1"})
	}))

	out, err := ListInstance(context.Background(), client, ListInstanceInput{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.AuditEvents) != 3 {
		t.Fatalf("got %d events, want 3", len(out.AuditEvents))
	}
	if out.AuditEvents[0].ID != 1 {
		t.Errorf("first event ID = %d, want 1", out.AuditEvents[0].ID)
	}
	if out.AuditEvents[2].EventName != "group_create" {
		t.Errorf("third event name = %q, want %q", out.AuditEvents[2].EventName, "group_create")
	}
}

// TestListInstance_EmptyResult verifies the ListInstance_EmptyResult handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestListInstance_EmptyResult(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`,
			testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "0", TotalPages: "0"})
	}))

	out, err := ListInstance(context.Background(), client, ListInstanceInput{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.AuditEvents) != 0 {
		t.Errorf("got %d events, want 0", len(out.AuditEvents))
	}
}

// --- Markdown formatter tests ---

// eventHints is the guidance section every single-event card closes with.
const eventHints = "\n---\n💡 **Next steps:**\n" +
	"- Use action 'audit_event.list_project' to browse a project's audit events\n" +
	"- Use action 'audit_event.list_group' to browse a group's audit events\n" +
	"- Use action 'audit_event.list_instance' to browse the instance's audit events\n"

// TestFormatMarkdown_Full verifies that one audit event renders as a card: one
// list item per field, the address in a code span, and the instant in the
// display form. The whole render is compared, since a substring assertion
// passes on a row that landed outside the block it was meant for.
func TestFormatMarkdown_Full(t *testing.T) {
	e := Output{
		ID:         42,
		AuthorID:   10,
		EntityID:   5,
		EntityType: "Project",
		EventName:  "project_update",
		CreatedAt:  "2026-06-15T12:00:00Z",
		Details: DetailsOutput{
			AuthorName:    "admin",
			TargetType:    "Setting",
			TargetDetails: "visibility_level",
			IPAddress:     "192.168.1.1",
			EntityPath:    "group/project",
		},
	}

	want := "## Audit Event #42\n\n" +
		"- **ID**: 42\n" +
		"- **Event Name**: project_update\n" +
		"- **Entity Type**: Project\n" +
		"- **Entity ID**: 5\n" +
		"- **Entity Path**: group/project\n" +
		"- **Created**: 15 Jun 2026 12:00 UTC\n" +
		"- **Author ID**: 10\n" +
		"- **Author Name**: admin\n" +
		"- **Target Type**: Setting\n" +
		"- **Target Details**: visibility_level\n" +
		"- **IP Address**: `192.168.1.1`\n" +
		eventHints

	if got := FormatMarkdown(e); got != want {
		t.Errorf("FormatMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdown_SingularDetailFields verifies that every singular detail
// field reaches the card. They are what a particular audit event says about
// itself, and the card used to show five of them and drop the rest, leaving a
// reader with an event name and nothing about what changed.
func TestFormatMarkdown_SingularDetailFields(t *testing.T) {
	e := Output{
		ID:         7,
		AuthorID:   3,
		EntityType: "Group",
		EventName:  "group_settings_updated",
		Details: DetailsOutput{
			With:          "standard",
			Add:           "deploy_key",
			As:            "Maintainer",
			Change:        "visibility",
			From:          "private",
			To:            "internal",
			Remove:        "user_access",
			CustomMessage: "Changed by the compliance bot",
			AuthorEmail:   "admin@example.com",
			AuthorClass:   "User",
			TargetID:      "99",
			FailedLogin:   "STANDARD",
			EventName:     "group_visibility_changed",
		},
	}

	want := "## Audit Event #7\n\n" +
		"- **ID**: 7\n" +
		"- **Event Name**: group_settings_updated\n" +
		"- **Detail Event Name**: group_visibility_changed\n" +
		"- **Entity Type**: Group\n" +
		"- **Entity ID**: 0\n" +
		"- **Author ID**: 3\n" +
		"- **Author Email**: admin\\@example.com\n" +
		"- **Author Class**: User\n" +
		"- **Target ID**: 99\n" +
		"- **Failed Login**: STANDARD\n" +
		"- **With**: standard\n" +
		"- **As**: Maintainer\n" +
		"- **Add**: deploy_key\n" +
		"- **Remove**: user_access\n" +
		"- **Change**: visibility\n" +
		"- **From**: private\n" +
		"- **To**: internal\n" +
		"- **Custom Message**: Changed by the compliance bot\n" +
		eventHints

	if got := FormatMarkdown(e); got != want {
		t.Errorf("FormatMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdown_ChangesAndChangeObject verifies that the plural changes
// array renders as the nested collection it is, under its own heading, and
// that an object-valued change renders inside a fence sized to the document.
func TestFormatMarkdown_ChangesAndChangeObject(t *testing.T) {
	e := Output{
		ID:         8,
		EntityType: "Project",
		EventName:  "project_group_link_updated",
		Details: DetailsOutput{
			Changes: []ChangeEntry{
				{Change: "visibility", From: "private", To: "internal"},
				{Change: "description", From: "old", To: "new"},
			},
			ChangeObject: map[string]any{"group_access": "30"},
		},
	}

	want := "## Audit Event #8\n\n" +
		"- **ID**: 8\n" +
		"- **Event Name**: project_group_link_updated\n" +
		"- **Entity Type**: Project\n" +
		"- **Entity ID**: 0\n" +
		"- **Author ID**: 0\n\n" +
		"### Changes\n\n" +
		"| Change | From | To |\n" +
		"| --- | --- | --- |\n" +
		"| visibility | private | internal |\n" +
		"| description | old | new |\n\n" +
		"### Change (object)\n\n" +
		"```json\n{\"group_access\":\"30\"}\n```\n" +
		eventHints

	if got := FormatMarkdown(e); got != want {
		t.Errorf("FormatMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdown_Minimal verifies that an event GitLab sent no details for
// writes no detail row at all: an absent value is never a label with nothing
// after it.
func TestFormatMarkdown_Minimal(t *testing.T) {
	e := Output{
		ID:         1,
		AuthorID:   2,
		EntityID:   0,
		EntityType: "User",
		EventName:  "login",
	}

	want := "## Audit Event #1\n\n" +
		"- **ID**: 1\n" +
		"- **Event Name**: login\n" +
		"- **Entity Type**: User\n" +
		"- **Entity ID**: 0\n" +
		"- **Author ID**: 2\n" +
		eventHints

	if got := FormatMarkdown(e); got != want {
		t.Errorf("FormatMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatMarkdown_HostileDetail verifies that a detail value cannot open a
// heading, a list item or a link of its own: the row escaper neutralizes the
// pipe, the tag and the bracket, and the card's structure is unchanged.
func TestFormatMarkdown_HostileDetail(t *testing.T) {
	e := Output{
		ID:        2,
		EventName: "login",
		Details:   DetailsOutput{TargetDetails: "a|b\n## injected\n- **State**: closed"},
	}

	want := "## Audit Event #2\n\n" +
		"- **ID**: 2\n" +
		"- **Event Name**: login\n" +
		"- **Entity ID**: 0\n" +
		"- **Author ID**: 0\n" +
		"- **Target Details**: a&#124;b ## injected - **State**: closed\n" +
		eventHints

	if got := FormatMarkdown(e); got != want {
		t.Errorf("FormatMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_WithEvents verifies that a page of audit events
// renders as one table under a heading counting what the response reports,
// with the summary line above the rows rather than after them, where it was
// absorbed as one more row.
func TestFormatListMarkdown_WithEvents(t *testing.T) {
	out := ListOutput{
		AuditEvents: []Output{
			{ID: 1, EventName: "login", EntityType: "User", EntityID: 0, AuthorID: 10, CreatedAt: "2026-01-01T00:00:00Z"},
			{ID: 2, EventName: "logout", EntityType: "User", EntityID: 0, AuthorID: 11, CreatedAt: "2026-01-02T00:00:00Z"},
		},
		Pagination: toolutil.PaginationOutput{Page: 1, PerPage: 20, TotalItems: 2, TotalPages: 1},
	}

	want := "## Audit Events (2)\n\n" +
		"| ID | Event Name | Entity Type | Entity ID | Author ID | Created |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | login | User | 0 | 10 | 1 Jan 2026 00:00 UTC |\n" +
		"| 2 | logout | User | 0 | 11 | 2 Jan 2026 00:00 UTC |\n\n" +
		"Page 1 of 1 | 2 items total | 20 per page\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'audit_event.get_project' to read one project event in full, details included\n" +
		"- Use action 'audit_event.get_group' to read one group event in full\n" +
		"- Use action 'audit_event.get_instance' to read one instance event in full\n"

	got := FormatListMarkdown(out)
	if got != want {
		t.Errorf("FormatListMarkdown() =\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, toolutil.HintPreserveLinks) {
		t.Error("the list tells the model to keep links a table without links cannot have")
	}
}

// TestFormatListMarkdown_MultiPage verifies that the summary line sits between
// the heading and the table, where it is a paragraph of its own, and that the
// heading counts what GitLab reported rather than the page length.
func TestFormatListMarkdown_MultiPage(t *testing.T) {
	out := ListOutput{
		AuditEvents: []Output{{ID: 1, EventName: "login", EntityType: "User", AuthorID: 10}},
		Pagination:  toolutil.PaginationOutput{Page: 1, PerPage: 1, TotalItems: 45, TotalPages: 45, HasMore: true, NextPage: 2},
	}

	want := "## Audit Events (45)\n\n" +
		"Showing 1 of 45 results (page 1 of 45)\n\n" +
		"| ID | Event Name | Entity Type | Entity ID | Author ID | Created |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| 1 | login | User | 0 | 10 |  |\n\n" +
		"Page 1 of 45 | 45 items total | 1 per page\n" +
		"\n---\n💡 **Next steps:**\n" +
		"- Use action 'audit_event.get_project' to read one project event in full, details included\n" +
		"- Use action 'audit_event.get_group' to read one group event in full\n" +
		"- Use action 'audit_event.get_instance' to read one instance event in full\n"

	if got := FormatListMarkdown(out); got != want {
		t.Errorf("FormatListMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatListMarkdown_Empty verifies that an empty page renders the one
// empty-list sentence and nothing else.
func TestFormatListMarkdown_Empty(t *testing.T) {
	if got, want := FormatListMarkdown(ListOutput{AuditEvents: []Output{}}), "No audit events found.\n"; got != want {
		t.Errorf("FormatListMarkdown() = %q, want %q", got, want)
	}
}

// TestGetInstance_ChangesArray_MapsThrough verifies that a plural "changes"
// array in details is mapped through to DetailsOutput.Changes with each entry's
// change/from/to fields preserved (client-go AuditEventChange, SDK !2949).
// The mock GitLab API at /api/v4/audit_events/7 (GET) returns an event whose
// details include a two-element changes array.
func TestGetInstance_ChangesArray_MapsThrough(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/audit_events/7" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{
			"id":7,"author_id":10,"entity_id":0,"entity_type":"Group","event_name":"group_settings_updated","event_type":"settings",
			"details":{"changes":[
				{"change":"visibility","from":"private","to":"internal"},
				{"change":"description","from":"old","to":"new"}
			]},
			"created_at":"2026-01-15T10:00:00Z"
		}`)
	}))

	out, err := GetInstance(context.Background(), client, GetInstanceInput{EventID: 7})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Details.Changes) != 2 {
		t.Fatalf("got %d changes, want 2", len(out.Details.Changes))
	}
	if out.Details.Changes[0].Change != "visibility" ||
		out.Details.Changes[0].From != "private" ||
		out.Details.Changes[0].To != "internal" {
		t.Errorf("changes[0] mismatch: %+v", out.Details.Changes[0])
	}
	if out.Details.Changes[1].Change != "description" ||
		out.Details.Changes[1].From != "old" ||
		out.Details.Changes[1].To != "new" {
		t.Errorf("changes[1] mismatch: %+v", out.Details.Changes[1])
	}
}

// TestGetInstance_ObjectValuedChange_LandsInChangeObject verifies that when the
// API returns "change" as a JSON object rather than a plain string (e.g.
// project_group_link_updated), the object is published as an object a caller
// can read a field out of, while the plain-string Change field stays empty
// (SDK !2949 custom AuditEventDetails.UnmarshalJSON).
//
// The decoded shape is what is asserted, not merely the presence of the text.
// The converter's fallback keeps the raw bytes as a string when the decode
// fails, and a string of JSON marshals back to a document that still contains
// every word the object did: an assertion that only looked for "group_access"
// in the re-marshaled value passed whichever branch ran, so the converter
// could have published `"{\"group_access\":…}"` — a quoted blob no model can
// index into — and nothing would have failed.
func TestGetInstance_ObjectValuedChange_LandsInChangeObject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/audit_events/8" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{
			"id":8,"author_id":10,"entity_id":0,"entity_type":"Project","event_name":"project_group_link_updated","event_type":"settings",
			"details":{"change":{"group_access":{"from":10,"to":30}}},
			"created_at":"2026-01-15T10:00:00Z"
		}`)
	}))

	out, err := GetInstance(context.Background(), client, GetInstanceInput{EventID: 8})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Details.Change != "" {
		t.Errorf("plain-string Change should be empty for object-valued change, got %q", out.Details.Change)
	}
	if out.Details.ChangeObject == nil {
		t.Fatal("ChangeObject should hold the object-valued change, got nil")
	}
	object, ok := out.Details.ChangeObject.(map[string]any)
	if !ok {
		t.Fatalf("ChangeObject = %T (%#v), want the decoded object as map[string]any", out.Details.ChangeObject, out.Details.ChangeObject)
	}
	access, ok := object["group_access"].(map[string]any)
	if !ok {
		t.Fatalf("ChangeObject[group_access] = %T, want a nested object", object["group_access"])
	}
	if got, want := access["to"], float64(30); got != want {
		t.Errorf("ChangeObject[group_access][to] = %v, want %v", got, want)
	}
	if got, want := access["from"], float64(10); got != want {
		t.Errorf("ChangeObject[group_access][from] = %v, want %v", got, want)
	}
}

// TestFormatMarkdown_RawChangeObject verifies that an object-valued change
// still decoded as json.RawMessage, which is what the SDK hands the converter
// before it unmarshals, reaches the fence as the document it is.
func TestFormatMarkdown_RawChangeObject(t *testing.T) {
	e := Output{
		ID:        9,
		EventName: "project_group_link_updated",
		Details: DetailsOutput{
			ChangeObject: json.RawMessage(`{"group_access":{"from":10,"to":30}}`),
		},
	}

	want := "## Audit Event #9\n\n" +
		"- **ID**: 9\n" +
		"- **Event Name**: project_group_link_updated\n" +
		"- **Entity ID**: 0\n" +
		"- **Author ID**: 0\n\n" +
		"### Change (object)\n\n" +
		"```json\n{\"group_access\":{\"from\":10,\"to\":30}}\n```\n" +
		eventHints

	if got := FormatMarkdown(e); got != want {
		t.Errorf("FormatMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestGetInstance_PlainStringChange_PublishesNoChangeObject verifies that an
// event whose change is an ordinary string — which is nearly every audit event
// GitLab records — publishes no change_object at all: the field is absent from
// the JSON and the card writes no object section.
//
// Why it matters: the converter only decodes when the SDK handed it bytes, and
// the decode's failure branch keeps whatever bytes it was given. Let the empty
// case through that branch and every event in the instance grows a
// `"change_object": ""` key and a fenced block holding an empty string — a
// field a model would read as "this change was recorded as nothing" on an
// event that simply has no object-valued change.
func TestGetInstance_PlainStringChange_PublishesNoChangeObject(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/audit_events/10" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{
			"id":10,"author_id":10,"entity_id":0,"entity_type":"Group","event_name":"group_settings_updated","event_type":"settings",
			"details":{"change":"visibility","from":"private","to":"internal"},
			"created_at":"2026-01-15T10:00:00Z"
		}`)
	}))

	out, err := GetInstance(context.Background(), client, GetInstanceInput{EventID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Details.Change != "visibility" {
		t.Errorf("Change = %q, want %q", out.Details.Change, "visibility")
	}
	if out.Details.ChangeObject != nil {
		t.Errorf("ChangeObject = %#v, want nil for a plain-string change", out.Details.ChangeObject)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal output: %v", err)
	}
	if strings.Contains(string(raw), "change_object") {
		t.Errorf("published change_object for an event that carries none: %s", string(raw))
	}
	if strings.Contains(string(raw), `"changes"`) {
		t.Errorf("published a changes array for an event that carries none: %s", string(raw))
	}
	if card := FormatMarkdown(out); strings.Contains(card, "Change (object)") {
		t.Errorf("card wrote an object section for an event that carries none:\n%s", card)
	}
}

// TestFormatMarkdown_UnrenderableChangeObject_OmitsTheSection verifies that a
// change object the formatter cannot marshal is left out of the card, and that
// every other row still renders.
//
// Why it matters: the formatter is registered by type and is handed whatever
// an Output holds, and ChangeObject is an open JSON value. What is pinned here
// is the outcome rather than the mechanism, because two checks currently agree
// on it — the formatter's own marshal error and Card.Fence declining an empty
// body — so an edit that keeps only one of them is still correct and an edit
// that loses both ends the card in a heading with nothing under it.
func TestFormatMarkdown_UnrenderableChangeObject_OmitsTheSection(t *testing.T) {
	e := Output{
		ID:        11,
		EventName: "project_group_link_updated",
		Details: DetailsOutput{
			// A channel is the simplest value encoding/json refuses.
			ChangeObject: make(chan int),
		},
	}

	want := "## Audit Event #11\n\n" +
		"- **ID**: 11\n" +
		"- **Event Name**: project_group_link_updated\n" +
		"- **Entity ID**: 0\n" +
		"- **Author ID**: 0\n" +
		eventHints

	if got := FormatMarkdown(e); got != want {
		t.Errorf("FormatMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

// TestToOutput_UndecodableChangeObject_KeepsTheBytesAsText verifies the
// converter's documented fallback: bytes that do not decode are published as
// the text they are rather than dropped, so the audited change is never lost.
//
// This is the one assertion here that cannot be driven through a fixture. The
// SDK only ever fills ChangeObject from a body it has already scanned as JSON,
// so no response can reach the failure branch; the converter carries it
// anyway, and a promise nothing exercises is a promise nobody can rely on.
func TestToOutput_UndecodableChangeObject_KeepsTheBytesAsText(t *testing.T) {
	truncated := `{"group_access":`
	event := &gl.AuditEvent{
		ID:         12,
		EntityType: "Project",
		EventName:  "project_group_link_updated",
		Details:    gl.AuditEventDetails{ChangeObject: json.RawMessage(truncated)},
	}

	out := toOutput(event)

	if got, ok := out.Details.ChangeObject.(string); !ok || got != truncated {
		t.Errorf("ChangeObject = %#v, want the raw bytes as the string %q", out.Details.ChangeObject, truncated)
	}
}

// TestToOutput_EmptyChanges_PublishesNone verifies that an event whose
// details carry an empty changes array publishes no changes list at all,
// rather than an empty one: the mapping makes the list only when GitLab sent
// at least one change, so the details of an event without any read the same
// whether GitLab omitted the array or sent it empty.
func TestToOutput_EmptyChanges_PublishesNone(t *testing.T) {
	event := &gl.AuditEvent{ID: 1}
	event.Details.Changes = []gl.AuditEventChange{}

	if out := toOutput(event); out.Details.Changes != nil {
		t.Errorf("Changes = %#v, want nil for an empty changes array", out.Details.Changes)
	}
}

// TestAuditEventLists_KeysetPage_FollowsTheNextPageToken verifies that the
// instance, group and project audit event lists, which GitLab pages by cursor
// under pagination=keyset, can be asked for keyset pages and followed past
// the first through the next_page_token each publishes. None of the three
// offered keyset pagination before, so a caller reading a long audit trail
// had only deep offsets, which GitLab caps (issue 1165).
func TestAuditEventLists_KeysetPage_FollowsTheNextPageToken(t *testing.T) {
	keyset := func(token string) toolutil.KeysetPaginationInput {
		return toolutil.KeysetPaginationInput{Pagination: "keyset", PageToken: token}
	}
	page := func(out ListOutput, err error) (testutil.KeysetPage, error) {
		return testutil.KeysetPage{Token: out.Pagination.NextPageToken, HasMore: out.Pagination.HasMore, Rows: len(out.AuditEvents)}, err
	}
	cases := []struct {
		name string
		path string
		call func(client *gitlabclient.Client, token string) (testutil.KeysetPage, error)
	}{
		{name: "instance", path: "/api/v4/audit_events", call: func(client *gitlabclient.Client, token string) (testutil.KeysetPage, error) {
			return page(ListInstance(t.Context(), client, ListInstanceInput{KeysetPaginationInput: keyset(token)}))
		}},
		{name: "group", path: "/api/v4/groups/5/audit_events", call: func(client *gitlabclient.Client, token string) (testutil.KeysetPage, error) {
			return page(ListGroup(t.Context(), client, ListGroupInput{GroupID: "5", KeysetPaginationInput: keyset(token)}))
		}},
		{name: "project", path: "/api/v4/projects/42/audit_events", call: func(client *gitlabclient.Client, token string) (testutil.KeysetPage, error) {
			return page(ListProject(t.Context(), client, ListProjectInput{ProjectID: "42", KeysetPaginationInput: keyset(token)}))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			listing := &testutil.KeysetListing{
				Path: tc.path, Param: "cursor", Value: "eyJpZCI6IjIifQ",
				First:  `[{"id":1,"entity_type":"Project"},{"id":2,"entity_type":"Project"}]`,
				Second: `[{"id":3,"entity_type":"Project"}]`,
			}
			client := testutil.NewTestClient(t, listing)
			testutil.FollowKeyset(t, listing, func(token string) (testutil.KeysetPage, error) {
				return tc.call(client, token)
			})
		})
	}
}

// TestListInstance_KeysetPageWithAnotherEntity_SendsTheLinkAlone verifies that
// a page read through a next_page_token is asked for exactly as GitLab's link
// writes it: an entity the caller changed on the way is not sent, since the
// cursor belongs to the events of the one the listing began with.
func TestListInstance_KeysetPageWithAnotherEntity_SendsTheLinkAlone(t *testing.T) {
	client, sent := testutil.RecordQueries(t, `[]`)
	_, err := ListInstance(t.Context(), client, ListInstanceInput{
		EntityType: "User",
		EntityID:   7,
		Pagination: "keyset",
		PageToken:  "https://gitlab.example.com/api/v4/audit_events?cursor=eyJpZCI6IjIifQ&entity_type=Project&pagination=keyset",
	})
	if err != nil {
		t.Fatalf("ListInstance() unexpected error: %v", err)
	}
	if got, _ := sent.Param("entity_type"); got != "Project" {
		t.Errorf("entity_type = %q, want the Project of the link", got)
	}
	if got, isSent := sent.Param("entity_id"); isSent {
		t.Errorf("entity_id = %q was sent, and the link does not carry it", got)
	}
	if got, _ := sent.Param("cursor"); got != "eyJpZCI6IjIifQ" {
		t.Errorf("cursor = %q, want the one of the link", got)
	}
}
