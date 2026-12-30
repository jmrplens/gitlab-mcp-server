// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// resource_events_test.go contains unit tests for the resource event MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package resourceevents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// fmtWantOneEvent identifies the fmt want one event constant used by this package.
	fmtWantOneEvent = "got %d events, want 1"
	// fmtGotStateWant identifies the fmt got state want constant used by this package.
	fmtGotStateWant = "got state %q, want %q"
	// fmtGotWant identifies the fmt got want constant used by this package.
	fmtGotWant = "got %q, want %q"
)

// TestListIssueLabelEvents_Success_DetailedFields verifies ListIssueLabelEvents returns correct fields.
func TestListIssueLabelEvents_Success_DetailedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/issues/1/resource_label_events" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":10,"action":"add","created_at":"2026-01-15T10:00:00Z","resource_type":"Issue","resource_id":1,"user":{"id":5,"username":"alice"},"label":{"id":100,"name":"bug","color":"#ff0000","text_color":"#ffffff","description":"A *bug*","description_html":"<p>A <em>bug</em></p>","archived":true}}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := ListIssueLabelEvents(context.Background(), client, ListIssueLabelEventsInput{ProjectID: "42", IssueIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 {
		t.Fatalf(fmtWantOneEvent, len(out.Events))
	}
	if out.Events[0].Action != "add" {
		t.Errorf("got action %q, want %q", out.Events[0].Action, "add")
	}
	if out.Events[0].Label == nil || out.Events[0].Label.Name != "bug" {
		t.Fatalf("got label %v, want name %q", out.Events[0].Label, "bug")
	}
	// gl.LabelEventLabel carries neither key, so both are read off the
	// captured answer by the label's ID.
	if out.Events[0].Label.DescriptionHTML != "<p>A <em>bug</em></p>" || !out.Events[0].Label.Archived {
		t.Errorf("got label %+v, want the description_html and archived GitLab sent", out.Events[0].Label)
	}
	if out.Events[0].User == nil || out.Events[0].User.Username != "alice" {
		t.Errorf("got user %v, want username %q", out.Events[0].User, "alice")
	}
}

// TestGetIssueLabelEvent_Success_DetailedFields verifies GetIssueLabelEvent returns correct fields.
func TestGetIssueLabelEvent_Success_DetailedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/issues/1/resource_label_events/10" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"action":"add","created_at":"2026-01-15T10:00:00Z","resource_type":"Issue","resource_id":1,"user":{"id":5,"username":"alice"},"label":{"id":100,"name":"bug","color":"#ff0000"}}`)
	}))

	out, err := GetIssueLabelEvent(context.Background(), client, GetIssueLabelEventInput{ProjectID: "42", IssueIID: 1, LabelEventID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 10 {
		t.Errorf("got ID %d, want 10", out.ID)
	}
	if out.Label == nil || out.Label.Name != "bug" {
		t.Errorf("got label %v, want name %q", out.Label, "bug")
	}
}

// TestListIssueLabelEvents_ValidationError verifies ListIssueLabelEvents when validation error.
func TestListIssueLabelEvents_ValidationError(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListIssueLabelEvents(context.Background(), client, ListIssueLabelEventsInput{IssueIID: 1})
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
}

// TestListMRLabelEvents_Success_DetailedFields verifies ListMRLabelEvents returns correct fields.
func TestListMRLabelEvents_Success_DetailedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/merge_requests/5/resource_label_events" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":20,"action":"remove","created_at":"2026-02-01T12:00:00Z","resource_type":"MergeRequest","resource_id":5,"user":{"id":6,"username":"bob"},"label":{"id":101,"name":"feature"}}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := ListMRLabelEvents(context.Background(), client, ListMRLabelEventsInput{ProjectID: "42", MRIID: 5})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 {
		t.Fatalf(fmtWantOneEvent, len(out.Events))
	}
	if out.Events[0].Action != "remove" {
		t.Errorf("got action %q, want %q", out.Events[0].Action, "remove")
	}
}

// TestListIssueMilestoneEvents_Success_DetailedFields verifies ListIssueMilestoneEvents returns correct fields.
func TestListIssueMilestoneEvents_Success_DetailedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/issues/1/resource_milestone_events" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":30,"action":"add","created_at":"2026-03-01T08:00:00Z","resource_type":"Issue","resource_id":1,"user":{"id":5,"username":"alice"},"milestone":{"id":200,"title":"v1.0"}}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := ListIssueMilestoneEvents(context.Background(), client, ListIssueMilestoneEventsInput{ProjectID: "42", IssueIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 {
		t.Fatalf(fmtWantOneEvent, len(out.Events))
	}
	if out.Events[0].Milestone == nil || out.Events[0].Milestone.Title != "v1.0" {
		t.Errorf("got milestone %v, want title %q", out.Events[0].Milestone, "v1.0")
	}
}

// TestGetIssueMilestoneEvent_Success_DetailedFields verifies GetIssueMilestoneEvent returns correct fields.
func TestGetIssueMilestoneEvent_Success_DetailedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/issues/1/resource_milestone_events/30" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":30,"action":"add","created_at":"2026-03-01T08:00:00Z","resource_type":"Issue","resource_id":1,"user":{"id":5,"username":"alice"},"milestone":{"id":200,"title":"v1.0"}}`)
	}))

	out, err := GetIssueMilestoneEvent(context.Background(), client, GetIssueMilestoneEventInput{ProjectID: "42", IssueIID: 1, MilestoneEventID: 30})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Milestone == nil || out.Milestone.Title != "v1.0" {
		t.Errorf("got milestone %v, want title %q", out.Milestone, "v1.0")
	}
}

// TestListIssueStateEvents_Success_DetailedFields verifies ListIssueStateEvents returns correct fields.
func TestListIssueStateEvents_Success_DetailedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/issues/1/resource_state_events" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":40,"state":"closed","created_at":"2026-04-01T14:00:00Z","resource_type":"Issue","resource_id":1,"user":{"id":5,"username":"alice"}}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := ListIssueStateEvents(context.Background(), client, ListIssueStateEventsInput{ProjectID: "42", IssueIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 {
		t.Fatalf(fmtWantOneEvent, len(out.Events))
	}
	if out.Events[0].State != "closed" {
		t.Errorf(fmtGotStateWant, out.Events[0].State, "closed")
	}
}

// TestGetIssueStateEvent_Success_DetailedFields verifies GetIssueStateEvent returns correct fields.
func TestGetIssueStateEvent_Success_DetailedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/issues/1/resource_state_events/40" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":40,"state":"closed","created_at":"2026-04-01T14:00:00Z","resource_type":"Issue","resource_id":1,"user":{"id":5,"username":"alice"}}`)
	}))

	out, err := GetIssueStateEvent(context.Background(), client, GetIssueStateEventInput{ProjectID: "42", IssueIID: 1, StateEventID: 40})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.State != "closed" {
		t.Errorf(fmtGotStateWant, out.State, "closed")
	}
}

// TestListMRStateEvents_Success_DetailedFields verifies ListMRStateEvents returns correct fields.
func TestListMRStateEvents_Success_DetailedFields(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/merge_requests/5/resource_state_events" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":50,"state":"merged","created_at":"2026-05-01T16:00:00Z","resource_type":"MergeRequest","resource_id":5,"user":{"id":6,"username":"bob"}}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := ListMRStateEvents(context.Background(), client, ListMRStateEventsInput{ProjectID: "42", MRIID: 5})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 {
		t.Fatalf(fmtWantOneEvent, len(out.Events))
	}
	if out.Events[0].State != "merged" {
		t.Errorf(fmtGotStateWant, out.Events[0].State, "merged")
	}
}

// TestListIssueLabelEvents_APIError_Forbidden verifies ListIssueLabelEvents returns error on HTTP 403.
func TestListIssueLabelEvents_APIError_Forbidden(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	_, err := ListIssueLabelEvents(context.Background(), client, ListIssueLabelEventsInput{ProjectID: "42", IssueIID: 1})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestFormatLabelEventsMarkdown_Empty_NoEvents verifies FormatLabelEventsMarkdown with empty slice.
func TestFormatLabelEventsMarkdown_Empty_NoEvents(t *testing.T) {
	out := ListLabelEventsOutput{Events: []LabelEventOutput{}}
	md := FormatLabelEventsMarkdown(out)
	if md != "No label events found.\n" {
		t.Errorf(fmtGotWant, md, "No label events found.\n")
	}
}

// TestFormatMilestoneEventsMarkdown_Empty_NoEvents verifies FormatMilestoneEventsMarkdown with empty slice.
func TestFormatMilestoneEventsMarkdown_Empty_NoEvents(t *testing.T) {
	out := ListMilestoneEventsOutput{Events: []MilestoneEventOutput{}}
	md := FormatMilestoneEventsMarkdown(out)
	if md != "No milestone events found.\n" {
		t.Errorf(fmtGotWant, md, "No milestone events found.\n")
	}
}

// TestFormatStateEventsMarkdown_Empty_NoEvents verifies FormatStateEventsMarkdown with empty slice.
func TestFormatStateEventsMarkdown_Empty_NoEvents(t *testing.T) {
	out := ListStateEventsOutput{Events: []StateEventOutput{}}
	md := FormatStateEventsMarkdown(out)
	if md != "No state events found.\n" {
		t.Errorf(fmtGotWant, md, "No state events found.\n")
	}
}

// Int64 validation tests.

// assertErrContains checks err contains invariants for tests.
func assertErrContains(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", substr)
	}
	if !contains(err.Error(), substr) {
		t.Errorf("error %q does not contain %q", err.Error(), substr)
	}
}

// contains reports whether contains.
func contains(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// TestListIssueLabelEvents_InvalidIID verifies ListIssueLabelEvents when invalid IID.
func TestListIssueLabelEvents_InvalidIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListIssueLabelEvents(context.Background(), client, ListIssueLabelEventsInput{ProjectID: "p", IssueIID: 0})
	assertErrContains(t, err, "issue_iid")
}

// TestGetIssueLabelEvent_InvalidIDs verifies GetIssueLabelEvent when invalid IDs.
func TestGetIssueLabelEvent_InvalidIDs(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetIssueLabelEvent(context.Background(), client, GetIssueLabelEventInput{ProjectID: "p", IssueIID: 0, LabelEventID: 1})
	assertErrContains(t, err, "issue_iid")
	_, err = GetIssueLabelEvent(context.Background(), client, GetIssueLabelEventInput{ProjectID: "p", IssueIID: 1, LabelEventID: 0})
	assertErrContains(t, err, "label_event_id")
}

// TestListIssueMilestoneEvents_InvalidIID verifies ListIssueMilestoneEvents when invalid IID.
func TestListIssueMilestoneEvents_InvalidIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListIssueMilestoneEvents(context.Background(), client, ListIssueMilestoneEventsInput{ProjectID: "p", IssueIID: 0})
	assertErrContains(t, err, "issue_iid")
}

// TestGetIssueMilestoneEvent_InvalidIDs verifies GetIssueMilestoneEvent when invalid IDs.
func TestGetIssueMilestoneEvent_InvalidIDs(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetIssueMilestoneEvent(context.Background(), client, GetIssueMilestoneEventInput{ProjectID: "p", IssueIID: 0, MilestoneEventID: 1})
	assertErrContains(t, err, "issue_iid")
	_, err = GetIssueMilestoneEvent(context.Background(), client, GetIssueMilestoneEventInput{ProjectID: "p", IssueIID: 1, MilestoneEventID: 0})
	assertErrContains(t, err, "milestone_event_id")
}

// TestListIssueStateEvents_InvalidIID verifies ListIssueStateEvents when invalid IID.
func TestListIssueStateEvents_InvalidIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListIssueStateEvents(context.Background(), client, ListIssueStateEventsInput{ProjectID: "p", IssueIID: 0})
	assertErrContains(t, err, "issue_iid")
}

// TestGetIssueStateEvent_InvalidIDs verifies GetIssueStateEvent when invalid IDs.
func TestGetIssueStateEvent_InvalidIDs(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetIssueStateEvent(context.Background(), client, GetIssueStateEventInput{ProjectID: "p", IssueIID: 0, StateEventID: 1})
	assertErrContains(t, err, "issue_iid")
	_, err = GetIssueStateEvent(context.Background(), client, GetIssueStateEventInput{ProjectID: "p", IssueIID: 1, StateEventID: 0})
	assertErrContains(t, err, "state_event_id")
}

// TestListMRLabelEvents_InvalidIID verifies ListMRLabelEvents when invalid IID.
func TestListMRLabelEvents_InvalidIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListMRLabelEvents(context.Background(), client, ListMRLabelEventsInput{ProjectID: "p", MRIID: 0})
	assertErrContains(t, err, "merge_request_iid")
}

// TestGetMRLabelEvent_InvalidIDs verifies GetMRLabelEvent when invalid IDs.
func TestGetMRLabelEvent_InvalidIDs(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetMRLabelEvent(context.Background(), client, GetMRLabelEventInput{ProjectID: "p", MRIID: 0, LabelEventID: 1})
	assertErrContains(t, err, "merge_request_iid")
	_, err = GetMRLabelEvent(context.Background(), client, GetMRLabelEventInput{ProjectID: "p", MRIID: 1, LabelEventID: 0})
	assertErrContains(t, err, "label_event_id")
}

// TestListMRMilestoneEvents_InvalidIID verifies ListMRMilestoneEvents when invalid IID.
func TestListMRMilestoneEvents_InvalidIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListMRMilestoneEvents(context.Background(), client, ListMRMilestoneEventsInput{ProjectID: "p", MRIID: 0})
	assertErrContains(t, err, "merge_request_iid")
}

// TestGetMRMilestoneEvent_InvalidIDs verifies GetMRMilestoneEvent when invalid IDs.
func TestGetMRMilestoneEvent_InvalidIDs(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetMRMilestoneEvent(context.Background(), client, GetMRMilestoneEventInput{ProjectID: "p", MRIID: 0, MilestoneEventID: 1})
	assertErrContains(t, err, "merge_request_iid")
	_, err = GetMRMilestoneEvent(context.Background(), client, GetMRMilestoneEventInput{ProjectID: "p", MRIID: 1, MilestoneEventID: 0})
	assertErrContains(t, err, "milestone_event_id")
}

// TestListMRStateEvents_InvalidIID verifies ListMRStateEvents when invalid IID.
func TestListMRStateEvents_InvalidIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListMRStateEvents(context.Background(), client, ListMRStateEventsInput{ProjectID: "p", MRIID: 0})
	assertErrContains(t, err, "merge_request_iid")
}

// TestGetMRStateEvent_InvalidIDs verifies GetMRStateEvent when invalid IDs.
func TestGetMRStateEvent_InvalidIDs(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetMRStateEvent(context.Background(), client, GetMRStateEventInput{ProjectID: "p", MRIID: 0, StateEventID: 1})
	assertErrContains(t, err, "merge_request_iid")
	_, err = GetMRStateEvent(context.Background(), client, GetMRStateEventInput{ProjectID: "p", MRIID: 1, StateEventID: 0})
	assertErrContains(t, err, "state_event_id")
}

// ---------- Tests consolidated from coverage_test.go ----------.

// Mock JSON responses.
const (
	errExpectedValidation = "expected validation error"
	fmtUnexpErr           = "unexpected error: %v"
	covLabelEventJSON     = `[{"id":10,"action":"add","created_at":"2026-01-15T10:00:00Z","resource_type":"Issue","resource_id":1,"user":{"id":5,"username":"alice"},"label":{"id":100,"name":"bug","color":"#f00","text_color":"#fff","description":"Bug label"}}]`
	covLabelEventSingle   = `{"id":10,"action":"add","created_at":"2026-01-15T10:00:00Z","resource_type":"Issue","resource_id":1,"user":{"id":5,"username":"alice"},"label":{"id":100,"name":"bug","color":"#f00","text_color":"#fff","description":"Bug label"}}`
	covMilestoneEventJSON = `[{"id":30,"action":"add","created_at":"2026-03-01T08:00:00Z","resource_type":"Issue","resource_id":1,"user":{"id":5,"username":"alice"},"milestone":{"id":200,"title":"v1.0"}}]`
	covMilestoneSingle    = `{"id":30,"action":"add","created_at":"2026-03-01T08:00:00Z","resource_type":"Issue","resource_id":1,"user":{"id":5,"username":"alice"},"milestone":{"id":200,"title":"v1.0"}}`
	covStateEventJSON     = `[{"id":40,"state":"closed","created_at":"2026-04-01T14:00:00Z","resource_type":"Issue","resource_id":1,"user":{"id":5,"username":"alice"}}]`
	covStateSingle        = `{"id":40,"state":"closed","created_at":"2026-04-01T14:00:00Z","resource_type":"Issue","resource_id":1,"user":{"id":5,"username":"alice"}}`
)

// covPID supports cov pid assertions in resourceevents tests.
func covPID() toolutil.StringOrInt { return toolutil.StringOrInt("42") }

// covBadHandler supports cov bad handler assertions in resourceevents tests.
func covBadHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"bad"}`)
	})
}

// ======================== Label Events ========================.

// TestListIssueLabelEvents_Validation verifies ListIssueLabelEvents refuses
// empty input before it reaches GitLab.
//
// The handler here fails the test if any request arrives, which is the whole
// assertion: against a mock that answers 400 the test passed whether the
// refusal came from the handler or from the mock, so deleting the guard left
// it green.
func TestListIssueLabelEvents_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListIssueLabelEvents(t.Context(), client, ListIssueLabelEventsInput{})
	if err == nil {
		t.Fatal(errExpectedValidation)
	}
}

// TestListIssueLabelEvents_APIError verifies ListIssueLabelEvents when API error.
func TestListIssueLabelEvents_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, covBadHandler())
	_, err := ListIssueLabelEvents(t.Context(), client, ListIssueLabelEventsInput{ProjectID: covPID(), IssueIID: 1})
	if err == nil {
		t.Fatal("expected API error")
	}
}

// TestListIssueLabelEvents_Success verifies ListIssueLabelEvents when success.
func TestListIssueLabelEvents_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covLabelEventJSON)
	}))
	out, err := ListIssueLabelEvents(t.Context(), client, ListIssueLabelEventsInput{ProjectID: covPID(), IssueIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 || out.Events[0].ID != 10 {
		t.Errorf("unexpected output: %+v", out)
	}
}

// TestGetIssueLabelEvent_Validation verifies GetIssueLabelEvent refuses empty
// input before it reaches GitLab.
func TestGetIssueLabelEvent_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetIssueLabelEvent(t.Context(), client, GetIssueLabelEventInput{})
	if err == nil {
		t.Fatal(errExpectedValidation)
	}
}

// TestGetIssueLabelEvent_APIError verifies GetIssueLabelEvent when API error.
func TestGetIssueLabelEvent_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, covBadHandler())
	_, err := GetIssueLabelEvent(t.Context(), client, GetIssueLabelEventInput{ProjectID: covPID(), IssueIID: 1, LabelEventID: 10})
	if err == nil {
		t.Fatal("expected API error")
	}
}

// TestGetIssueLabelEvent_Success verifies GetIssueLabelEvent when success.
func TestGetIssueLabelEvent_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covLabelEventSingle)
	}))
	out, err := GetIssueLabelEvent(t.Context(), client, GetIssueLabelEventInput{ProjectID: covPID(), IssueIID: 1, LabelEventID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 10 || out.Label.Name != "bug" {
		t.Errorf("unexpected output: %+v", out)
	}
}

// TestListMRLabelEvents_Validation verifies ListMRLabelEvents refuses empty
// input before it reaches GitLab.
func TestListMRLabelEvents_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListMRLabelEvents(t.Context(), client, ListMRLabelEventsInput{})
	if err == nil {
		t.Fatal(errExpectedValidation)
	}
}

// TestListMRLabelEvents_APIError verifies ListMRLabelEvents when API error.
func TestListMRLabelEvents_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, covBadHandler())
	_, err := ListMRLabelEvents(t.Context(), client, ListMRLabelEventsInput{ProjectID: covPID(), MRIID: 1})
	if err == nil {
		t.Fatal("expected API error")
	}
}

// TestListMRLabelEvents_Success verifies ListMRLabelEvents when success.
func TestListMRLabelEvents_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covLabelEventJSON)
	}))
	out, err := ListMRLabelEvents(t.Context(), client, ListMRLabelEventsInput{ProjectID: covPID(), MRIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 {
		t.Error("expected 1 event")
	}
}

// TestGetMRLabelEvent_Validation verifies GetMRLabelEvent refuses empty input
// before it reaches GitLab.
func TestGetMRLabelEvent_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetMRLabelEvent(t.Context(), client, GetMRLabelEventInput{})
	if err == nil {
		t.Fatal(errExpectedValidation)
	}
}

// TestGetMRLabelEvent_APIError verifies GetMRLabelEvent when API error.
func TestGetMRLabelEvent_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, covBadHandler())
	_, err := GetMRLabelEvent(t.Context(), client, GetMRLabelEventInput{ProjectID: covPID(), MRIID: 1, LabelEventID: 10})
	if err == nil {
		t.Fatal("expected API error")
	}
}

// TestGetMRLabelEvent_Success verifies GetMRLabelEvent when success.
func TestGetMRLabelEvent_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covLabelEventSingle)
	}))
	out, err := GetMRLabelEvent(t.Context(), client, GetMRLabelEventInput{ProjectID: covPID(), MRIID: 1, LabelEventID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 10 {
		t.Error("unexpected ID")
	}
}

// ======================== Milestone Events ========================.

// TestListIssueMilestoneEvents_Validation verifies ListIssueMilestoneEvents
// refuses empty input before it reaches GitLab.
func TestListIssueMilestoneEvents_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListIssueMilestoneEvents(t.Context(), client, ListIssueMilestoneEventsInput{})
	if err == nil {
		t.Fatal(errExpectedValidation)
	}
}

// TestListIssueMilestoneEvents_APIError verifies ListIssueMilestoneEvents when API error.
func TestListIssueMilestoneEvents_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, covBadHandler())
	_, err := ListIssueMilestoneEvents(t.Context(), client, ListIssueMilestoneEventsInput{ProjectID: covPID(), IssueIID: 1})
	if err == nil {
		t.Fatal("expected API error")
	}
}

// TestListIssueMilestoneEvents_Success verifies ListIssueMilestoneEvents when success.
func TestListIssueMilestoneEvents_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covMilestoneEventJSON)
	}))
	out, err := ListIssueMilestoneEvents(t.Context(), client, ListIssueMilestoneEventsInput{ProjectID: covPID(), IssueIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 || out.Events[0].ID != 30 {
		t.Errorf("unexpected output: %+v", out)
	}
}

// TestGetIssueMilestoneEvent_Validation verifies GetIssueMilestoneEvent refuses
// empty input before it reaches GitLab.
func TestGetIssueMilestoneEvent_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetIssueMilestoneEvent(t.Context(), client, GetIssueMilestoneEventInput{})
	if err == nil {
		t.Fatal(errExpectedValidation)
	}
}

// TestGetIssueMilestoneEvent_APIError verifies GetIssueMilestoneEvent when API error.
func TestGetIssueMilestoneEvent_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, covBadHandler())
	_, err := GetIssueMilestoneEvent(t.Context(), client, GetIssueMilestoneEventInput{ProjectID: covPID(), IssueIID: 1, MilestoneEventID: 30})
	if err == nil {
		t.Fatal("expected API error")
	}
}

// TestGetIssueMilestoneEvent_Success verifies GetIssueMilestoneEvent when success.
func TestGetIssueMilestoneEvent_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covMilestoneSingle)
	}))
	out, err := GetIssueMilestoneEvent(t.Context(), client, GetIssueMilestoneEventInput{ProjectID: covPID(), IssueIID: 1, MilestoneEventID: 30})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Milestone == nil || out.Milestone.Title != "v1.0" {
		t.Errorf("expected v1.0, got %v", out.Milestone)
	}
}

// TestListMRMilestoneEvents_Validation verifies ListMRMilestoneEvents refuses
// empty input before it reaches GitLab.
func TestListMRMilestoneEvents_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListMRMilestoneEvents(t.Context(), client, ListMRMilestoneEventsInput{})
	if err == nil {
		t.Fatal(errExpectedValidation)
	}
}

// TestListMRMilestoneEvents_APIError verifies ListMRMilestoneEvents when API error.
func TestListMRMilestoneEvents_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, covBadHandler())
	_, err := ListMRMilestoneEvents(t.Context(), client, ListMRMilestoneEventsInput{ProjectID: covPID(), MRIID: 1})
	if err == nil {
		t.Fatal("expected API error")
	}
}

// TestListMRMilestoneEvents_Success verifies ListMRMilestoneEvents when success.
func TestListMRMilestoneEvents_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covMilestoneEventJSON)
	}))
	out, err := ListMRMilestoneEvents(t.Context(), client, ListMRMilestoneEventsInput{ProjectID: covPID(), MRIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 {
		t.Error("expected 1 event")
	}
}

// TestGetMRMilestoneEvent_Validation verifies GetMRMilestoneEvent refuses empty
// input before it reaches GitLab.
func TestGetMRMilestoneEvent_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetMRMilestoneEvent(t.Context(), client, GetMRMilestoneEventInput{})
	if err == nil {
		t.Fatal(errExpectedValidation)
	}
}

// TestGetMRMilestoneEvent_APIError verifies GetMRMilestoneEvent when API error.
func TestGetMRMilestoneEvent_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, covBadHandler())
	_, err := GetMRMilestoneEvent(t.Context(), client, GetMRMilestoneEventInput{ProjectID: covPID(), MRIID: 1, MilestoneEventID: 30})
	if err == nil {
		t.Fatal("expected API error")
	}
}

// TestGetMRMilestoneEvent_Success verifies GetMRMilestoneEvent when success.
func TestGetMRMilestoneEvent_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covMilestoneSingle)
	}))
	out, err := GetMRMilestoneEvent(t.Context(), client, GetMRMilestoneEventInput{ProjectID: covPID(), MRIID: 1, MilestoneEventID: 30})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 30 {
		t.Error("unexpected id")
	}
}

// ======================== State Events ========================.

// TestListIssueStateEvents_Validation verifies ListIssueStateEvents refuses
// empty input before it reaches GitLab.
func TestListIssueStateEvents_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListIssueStateEvents(t.Context(), client, ListIssueStateEventsInput{})
	if err == nil {
		t.Fatal(errExpectedValidation)
	}
}

// TestListIssueStateEvents_APIError verifies ListIssueStateEvents when API error.
func TestListIssueStateEvents_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, covBadHandler())
	_, err := ListIssueStateEvents(t.Context(), client, ListIssueStateEventsInput{ProjectID: covPID(), IssueIID: 1})
	if err == nil {
		t.Fatal("expected API error")
	}
}

// TestListIssueStateEvents_Success verifies ListIssueStateEvents when success.
func TestListIssueStateEvents_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covStateEventJSON)
	}))
	out, err := ListIssueStateEvents(t.Context(), client, ListIssueStateEventsInput{ProjectID: covPID(), IssueIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 || out.Events[0].State != "closed" {
		t.Errorf("unexpected output: %+v", out)
	}
}

// TestGetIssueStateEvent_Validation verifies GetIssueStateEvent refuses empty
// input before it reaches GitLab.
func TestGetIssueStateEvent_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetIssueStateEvent(t.Context(), client, GetIssueStateEventInput{})
	if err == nil {
		t.Fatal(errExpectedValidation)
	}
}

// TestGetIssueStateEvent_APIError verifies GetIssueStateEvent when API error.
func TestGetIssueStateEvent_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, covBadHandler())
	_, err := GetIssueStateEvent(t.Context(), client, GetIssueStateEventInput{ProjectID: covPID(), IssueIID: 1, StateEventID: 40})
	if err == nil {
		t.Fatal("expected API error")
	}
}

// TestGetIssueStateEvent_Success verifies GetIssueStateEvent when success.
func TestGetIssueStateEvent_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covStateSingle)
	}))
	out, err := GetIssueStateEvent(t.Context(), client, GetIssueStateEventInput{ProjectID: covPID(), IssueIID: 1, StateEventID: 40})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.State != "closed" {
		t.Errorf("expected closed, got %q", out.State)
	}
}

// TestListMRStateEvents_Validation verifies ListMRStateEvents refuses empty
// input before it reaches GitLab.
func TestListMRStateEvents_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListMRStateEvents(t.Context(), client, ListMRStateEventsInput{})
	if err == nil {
		t.Fatal(errExpectedValidation)
	}
}

// TestListMRStateEvents_APIError verifies ListMRStateEvents when API error.
func TestListMRStateEvents_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, covBadHandler())
	_, err := ListMRStateEvents(t.Context(), client, ListMRStateEventsInput{ProjectID: covPID(), MRIID: 1})
	if err == nil {
		t.Fatal("expected API error")
	}
}

// TestListMRStateEvents_Success verifies ListMRStateEvents when success.
func TestListMRStateEvents_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covStateEventJSON)
	}))
	out, err := ListMRStateEvents(t.Context(), client, ListMRStateEventsInput{ProjectID: covPID(), MRIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 {
		t.Error("expected 1 event")
	}
}

// TestGetMRStateEvent_Validation verifies GetMRStateEvent refuses empty input
// before it reaches GitLab.
func TestGetMRStateEvent_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetMRStateEvent(t.Context(), client, GetMRStateEventInput{})
	if err == nil {
		t.Fatal(errExpectedValidation)
	}
}

// TestGetMRStateEvent_APIError verifies GetMRStateEvent when API error.
func TestGetMRStateEvent_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, covBadHandler())
	_, err := GetMRStateEvent(t.Context(), client, GetMRStateEventInput{ProjectID: covPID(), MRIID: 1, StateEventID: 40})
	if err == nil {
		t.Fatal("expected API error")
	}
}

// TestGetMRStateEvent_Success verifies GetMRStateEvent when success.
func TestGetMRStateEvent_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, covStateSingle)
	}))
	out, err := GetMRStateEvent(t.Context(), client, GetMRStateEventInput{ProjectID: covPID(), MRIID: 1, StateEventID: 40})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 40 {
		t.Error("unexpected ID")
	}
}

// ======================== Converters: Edge cases ========================.

// TestCovtoLabelEventOutput_Nil verifies CovtoLabelEventOutput when nil.
func TestCovtoLabelEventOutput_Nil(t *testing.T) {
	out := toLabelEventOutput(nil)
	if out.ID != 0 {
		t.Error("expected zero value for nil event")
	}
}

// TestCovtoMilestoneEventOutput_Nil verifies CovtoMilestoneEventOutput when nil.
func TestCovtoMilestoneEventOutput_Nil(t *testing.T) {
	out := toMilestoneEventOutput(nil, toolutil.ResourceMilestoneEventExtra{})
	if out.ID != 0 {
		t.Error("expected zero value for nil event")
	}
}

// TestCovtoMilestoneEventOutput_NilUserAndMilestone verifies CovtoMilestoneEventOutput when nil user and milestone.
func TestCovtoMilestoneEventOutput_NilUserAndMilestone(t *testing.T) {
	e := &gl.MilestoneEvent{ID: 1, Action: "add"}
	out := toMilestoneEventOutput(e, toolutil.ResourceMilestoneEventExtra{State: "closed"})
	if out.User != nil || out.Milestone != nil {
		t.Error("expected nil user/milestone for nil event sub-objects")
	}
}

// TestCovtoStateEventOutput_Nil verifies CovtoStateEventOutput when nil.
func TestCovtoStateEventOutput_Nil(t *testing.T) {
	out := toStateEventOutput(nil, toolutil.ResourceStateEventExtra{})
	if out.ID != 0 {
		t.Error("expected zero value for nil event")
	}
}

// TestCovtoStateEventOutput_NilUser verifies CovtoStateEventOutput when nil user.
func TestCovtoStateEventOutput_NilUser(t *testing.T) {
	e := &gl.StateEvent{ID: 1, State: "opened"}
	out := toStateEventOutput(e, toolutil.ResourceStateEventExtra{SourceCommit: "abc123"})
	if out.User != nil {
		t.Error("expected nil user for nil event user")
	}
	if out.State != "opened" {
		t.Errorf("expected opened, got %q", out.State)
	}
	if out.SourceCommit != "abc123" {
		t.Errorf("SourceCommit = %q, want what was read beside the decode", out.SourceCommit)
	}
}

// ======================== Converters: every published field ========================.

// The fixtures above send two or three keys of each object, so every other
// field of the converters was assigned from whatever neighbor the source
// happened to name and nothing could tell. The fixtures below send every key
// GitLab sends, with no two values equal anywhere in the object, which is what
// makes reading the wrong neighbor visible.
const covFullUserJSON = `"user":{"id":5,"username":"alice","name":"Alice Adams","state":"active",` +
	`"avatar_url":"https://gitlab.example.com/avatar/5.png","web_url":"https://gitlab.example.com/alice"}`

// covFullUser is covFullUserJSON as the output shape publishes it.
func covFullUser() EventUserOutput {
	return EventUserOutput{
		ID: 5, Username: "alice", Name: "Alice Adams", State: "active",
		AvatarURL: "https://gitlab.example.com/avatar/5.png",
		WebURL:    "https://gitlab.example.com/alice",
	}
}

// TestGetIssueLabelEvent_FullFixture_PublishesEveryFieldGitLabSent pins the
// label event, its label and its acting user field by field. Only the action,
// the label name and the username were ever asserted, so the label's colors
// and description and five of the user's seven fields could each have been
// read from the neighboring key.
func TestGetIssueLabelEvent_FullFixture_PublishesEveryFieldGitLabSent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":10,"action":"add","created_at":"2026-01-15T10:00:00Z",`+
			`"resource_type":"Issue","resource_id":7,`+covFullUserJSON+`,`+
			`"label":{"id":100,"name":"bug","color":"#ff0000","text_color":"#ffffff","description":"Something is broken"}}`)
	}))

	out, err := GetIssueLabelEvent(t.Context(), client, GetIssueLabelEventInput{ProjectID: covPID(), IssueIID: 1, LabelEventID: 10})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 10 || out.Action != "add" || out.CreatedAt != "2026-01-15T10:00:00Z" {
		t.Errorf("event = %+v, want id 10, action add and the created_at GitLab sent", out)
	}
	if out.ResourceType != "Issue" || out.ResourceID != 7 {
		t.Errorf("resource = %q/%d, want Issue/7", out.ResourceType, out.ResourceID)
	}
	wantUser := covFullUser()
	if out.User == nil || !reflect.DeepEqual(*out.User, wantUser) {
		t.Errorf("user = %+v, want %+v", out.User, wantUser)
	}
	wantLabel := LabelEventLabelOutput{ID: 100, Name: "bug", Color: "#ff0000", TextColor: "#ffffff", Description: "Something is broken"}
	if out.Label == nil || !reflect.DeepEqual(*out.Label, wantLabel) {
		t.Errorf("label = %+v, want %+v", out.Label, wantLabel)
	}
}

// TestGetIssueMilestoneEvent_FullFixture_PublishesEveryFieldGitLabSent pins the
// milestone event, its milestone field by field, and the issue state read off
// the captured response (ADR-0021), which the SDK's own struct does not model
// and which nothing asserted at all.
func TestGetIssueMilestoneEvent_FullFixture_PublishesEveryFieldGitLabSent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":30,"action":"add","created_at":"2026-03-01T08:00:00Z",`+
			`"resource_type":"Issue","resource_id":7,"state":"closed",`+covFullUserJSON+`,`+
			`"milestone":{"id":200,"iid":3,"group_id":11,"project_id":13,"title":"v1.0","description":"First release",`+
			`"state":"active","web_url":"https://gitlab.example.com/milestones/3","start_date":"2026-01-02",`+
			`"due_date":"2026-02-03","created_at":"2025-12-01T00:00:00Z","updated_at":"2025-12-02T00:00:00Z","expired":false}}`)
	}))

	out, err := GetIssueMilestoneEvent(t.Context(), client, GetIssueMilestoneEventInput{ProjectID: covPID(), IssueIID: 1, MilestoneEventID: 30})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 30 || out.Action != "add" || out.CreatedAt != "2026-03-01T08:00:00Z" {
		t.Errorf("event = %+v, want id 30, action add and the created_at GitLab sent", out)
	}
	if out.ResourceType != "Issue" || out.ResourceID != 7 {
		t.Errorf("resource = %q/%d, want Issue/7", out.ResourceType, out.ResourceID)
	}
	if out.State != "closed" {
		t.Errorf("State = %q, want the issue state read off the captured response", out.State)
	}
	wantUser := covFullUser()
	if out.User == nil || !reflect.DeepEqual(*out.User, wantUser) {
		t.Errorf("user = %+v, want %+v", out.User, wantUser)
	}
	expired := false
	wantMilestone := MilestoneOutput{
		ID: 200, IID: 3, GroupID: 11, ProjectID: 13, Title: "v1.0", Description: "First release",
		State: "active", WebURL: "https://gitlab.example.com/milestones/3",
		StartDate: "2026-01-02", DueDate: "2026-02-03",
		CreatedAt: "2025-12-01T00:00:00Z", UpdatedAt: "2025-12-02T00:00:00Z", Expired: &expired,
	}
	if out.Milestone == nil || !reflect.DeepEqual(*out.Milestone, wantMilestone) {
		t.Errorf("milestone = %+v, want %+v", out.Milestone, wantMilestone)
	}
}

// TestGetIssueStateEvent_FullFixture_PublishesEveryFieldGitLabSent pins the
// state event including both fields read off the captured response: the commit
// that closed the issue, and the merge request that did, which nothing
// asserted and which could be dropped with the suite still green.
func TestGetIssueStateEvent_FullFixture_PublishesEveryFieldGitLabSent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":40,"state":"closed","created_at":"2026-04-01T14:00:00Z",`+
			`"resource_type":"Issue","resource_id":7,"source_commit":"abc123","source_merge_request_id":88,`+
			covFullUserJSON+`}`)
	}))

	out, err := GetIssueStateEvent(t.Context(), client, GetIssueStateEventInput{ProjectID: covPID(), IssueIID: 1, StateEventID: 40})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 40 || out.State != "closed" || out.CreatedAt != "2026-04-01T14:00:00Z" {
		t.Errorf("event = %+v, want id 40, state closed and the created_at GitLab sent", out)
	}
	if out.ResourceType != "Issue" || out.ResourceID != 7 {
		t.Errorf("resource = %q/%d, want Issue/7", out.ResourceType, out.ResourceID)
	}
	if out.SourceCommit != "abc123" || out.SourceMergeRequestID != 88 {
		t.Errorf("source = %q/%d, want abc123/88 read off the captured response", out.SourceCommit, out.SourceMergeRequestID)
	}
	wantUser := covFullUser()
	if out.User == nil || !reflect.DeepEqual(*out.User, wantUser) {
		t.Errorf("user = %+v, want %+v", out.User, wantUser)
	}
}

// ======================== Formatters ========================.

// The guidance sections the label, milestone and state event results end with,
// so each expectation below can pin the whole rendered document.
const (
	labelListHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use filters to narrow down label events by date or action\n"
	labelCardHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use `issue.event_issue_label_list` or `merge_request.event_mr_label_list` to see all label changes\n"
	milestoneListHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use filters to narrow down milestone events by date or action\n"
	milestoneCardHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use `issue.event_issue_milestone_list` or `merge_request.event_mr_milestone_list` to see all milestone changes\n"
	stateListHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use filters to narrow down state events by date or action\n"
	stateCardHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use `issue.event_issue_state_list` or `merge_request.event_mr_state_list` to see all state changes\n"
)

// TestFormatLabelEventsMarkdown_Empty pins the whole response of an issue with
// no label events.
func TestFormatLabelEventsMarkdown_Empty(t *testing.T) {
	got := FormatLabelEventsMarkdown(ListLabelEventsOutput{})

	if want := "No label events found.\n"; got != want {
		t.Errorf(fmtGotWant, got, want)
	}
}

// TestFormatLabelEventsMarkdown_WithEvents pins the whole list document: the
// heading counts the total GitLab reported, and the pagination footer opens a
// block of its own after the last row, where the list used to end at the row and
// say nothing about the pages that follow.
func TestFormatLabelEventsMarkdown_WithEvents(t *testing.T) {
	out := ListLabelEventsOutput{
		Events:     []LabelEventOutput{{ID: 1, Action: "add", Label: &LabelEventLabelOutput{Name: "bug"}, User: &EventUserOutput{Username: "alice"}, CreatedAt: "2026-01-01T00:00:00Z"}},
		Pagination: toolutil.PaginationOutput{Page: 1, PerPage: 20, TotalItems: 45, TotalPages: 3, NextPage: 2, HasMore: true},
	}

	got := FormatLabelEventsMarkdown(out)

	want := "## Label Events (45)\n\n" +
		"Showing 1 of 45 results (page 1 of 3)\n\n" +
		"| ID | Action | Label | User | Date |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| 1 | add | bug | alice | 1 Jan 2026 00:00 UTC |\n\n" +
		"Page 1 of 3 | 45 items total | 20 per page\n" +
		labelListHints
	if got != want {
		t.Errorf(fmtGotWant, got, want)
	}
}

// TestFormatLabelEventMarkdown pins the whole card of one label event, the
// object it hangs on as two rows rather than one "Issue #1" whose sigil reads as
// the per-project number while the value is the database ID.
func TestFormatLabelEventMarkdown(t *testing.T) {
	out := LabelEventOutput{ID: 10, Action: "add", Label: &LabelEventLabelOutput{Name: "bug"}, User: &EventUserOutput{Username: "alice"}, ResourceType: "Issue", ResourceID: 1, CreatedAt: "2026-01-01T00:00:00Z"}

	got := FormatLabelEventMarkdown(out)

	want := "## Label Event #10\n\n" +
		"- **Action**: add\n" +
		"- **Label**: bug\n" +
		"- **User**: alice\n" +
		"- **Resource Type**: Issue\n" +
		"- **Resource ID**: 1\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		labelCardHints
	if got != want {
		t.Errorf(fmtGotWant, got, want)
	}
}

// TestFormatLabelEventMarkdown_DeletedActors pins the card of an event whose
// user and label GitLab no longer sends: each row is absent rather than empty,
// where the card used to print a label with nothing after it.
func TestFormatLabelEventMarkdown_DeletedActors(t *testing.T) {
	got := FormatLabelEventMarkdown(LabelEventOutput{ID: 11, Action: "remove"})

	want := "## Label Event #11\n\n" +
		"- **Action**: remove\n" +
		labelCardHints
	if got != want {
		t.Errorf(fmtGotWant, got, want)
	}
}

// TestFormatMilestoneEventsMarkdown_Empty pins the whole response of an issue
// with no milestone events.
func TestFormatMilestoneEventsMarkdown_Empty(t *testing.T) {
	got := FormatMilestoneEventsMarkdown(ListMilestoneEventsOutput{})

	if want := "No milestone events found.\n"; got != want {
		t.Errorf(fmtGotWant, got, want)
	}
}

// TestFormatMilestoneEventsMarkdown_WithEvents pins the whole list document of
// a single page: no summary line and no pagination footer, since there is
// nothing to page through.
func TestFormatMilestoneEventsMarkdown_WithEvents(t *testing.T) {
	out := ListMilestoneEventsOutput{
		Events: []MilestoneEventOutput{{ID: 1, Action: "add", Milestone: &MilestoneOutput{Title: "v1.0"}, User: &EventUserOutput{Username: "alice"}, CreatedAt: "2026-01-01T00:00:00Z"}},
	}

	got := FormatMilestoneEventsMarkdown(out)

	want := "## Milestone Events (1)\n\n" +
		"| ID | Action | Milestone | User | Date |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| 1 | add | v1.0 | alice | 1 Jan 2026 00:00 UTC |\n" +
		milestoneListHints
	if got != want {
		t.Errorf(fmtGotWant, got, want)
	}
}

// TestFormatMilestoneEventMarkdown pins the whole card of one milestone event,
// the milestone's own ID a row of its own.
func TestFormatMilestoneEventMarkdown(t *testing.T) {
	out := MilestoneEventOutput{ID: 30, Action: "add", Milestone: &MilestoneOutput{ID: 200, Title: "v1.0"}, User: &EventUserOutput{Username: "alice"}, ResourceType: "Issue", ResourceID: 1, CreatedAt: "2026-01-01T00:00:00Z"}

	got := FormatMilestoneEventMarkdown(out)

	want := "## Milestone Event #30\n\n" +
		"- **Action**: add\n" +
		"- **Milestone**: v1.0\n" +
		"- **Milestone ID**: 200\n" +
		"- **User**: alice\n" +
		"- **Resource Type**: Issue\n" +
		"- **Resource ID**: 1\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		milestoneCardHints
	if got != want {
		t.Errorf(fmtGotWant, got, want)
	}
}

// TestFormatMilestoneEventMarkdown_DeletedMilestone pins the card of an event
// whose milestone has since been deleted: neither the title nor the ID is
// written, where the card used to read "(ID: 0)" for a milestone that is not
// there.
func TestFormatMilestoneEventMarkdown_DeletedMilestone(t *testing.T) {
	got := FormatMilestoneEventMarkdown(MilestoneEventOutput{ID: 31, Action: "remove", User: &EventUserOutput{Username: "alice"}})

	want := "## Milestone Event #31\n\n" +
		"- **Action**: remove\n" +
		"- **User**: alice\n" +
		milestoneCardHints
	if got != want {
		t.Errorf(fmtGotWant, got, want)
	}
}

// TestFormatStateEventsMarkdown_Empty pins the whole response of an issue with
// no state events.
func TestFormatStateEventsMarkdown_Empty(t *testing.T) {
	got := FormatStateEventsMarkdown(ListStateEventsOutput{})

	if want := "No state events found.\n"; got != want {
		t.Errorf(fmtGotWant, got, want)
	}
}

// TestFormatStateEventsMarkdown_WithEvents pins the whole list document, the
// resource cell naming the kind and the ID rather than a "#" reference.
func TestFormatStateEventsMarkdown_WithEvents(t *testing.T) {
	out := ListStateEventsOutput{
		Events: []StateEventOutput{{ID: 1, State: "closed", User: &EventUserOutput{Username: "alice"}, ResourceType: "Issue", ResourceID: 1, CreatedAt: "2026-01-01T00:00:00Z"}},
	}

	got := FormatStateEventsMarkdown(out)

	want := "## State Events (1)\n\n" +
		"| ID | State | User | Resource | Date |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| 1 | closed | alice | Issue (ID 1) | 1 Jan 2026 00:00 UTC |\n" +
		stateListHints
	if got != want {
		t.Errorf(fmtGotWant, got, want)
	}
}

// TestFormatStateEventsMarkdown_ResourceCell_EveryShape pins the Resource cell
// for each of the four things GitLab can leave out of a state event. Only the
// both-present shape was ever rendered by a test, so the three others were free
// to read "Issue (ID 0)", "(ID 9)" or " (ID 0)" on a row a model is asked to
// act on.
func TestFormatStateEventsMarkdown_ResourceCell_EveryShape(t *testing.T) {
	out := ListStateEventsOutput{Events: []StateEventOutput{
		{ID: 1, State: "closed", User: &EventUserOutput{Username: "alice"}, ResourceType: "Issue", ResourceID: 7, CreatedAt: "2026-01-01T00:00:00Z"},
		{ID: 2, State: "closed", User: &EventUserOutput{Username: "alice"}, ResourceType: "Issue", CreatedAt: "2026-01-01T00:00:00Z"},
		{ID: 3, State: "closed", User: &EventUserOutput{Username: "alice"}, ResourceID: 9, CreatedAt: "2026-01-01T00:00:00Z"},
		{ID: 4, State: "closed", User: &EventUserOutput{Username: "alice"}, CreatedAt: "2026-01-01T00:00:00Z"},
	}}

	got := FormatStateEventsMarkdown(out)

	want := "## State Events (4)\n\n" +
		"| ID | State | User | Resource | Date |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| 1 | closed | alice | Issue (ID 7) | 1 Jan 2026 00:00 UTC |\n" +
		"| 2 | closed | alice | Issue | 1 Jan 2026 00:00 UTC |\n" +
		"| 3 | closed | alice | ID 9 | 1 Jan 2026 00:00 UTC |\n" +
		"| 4 | closed | alice |  | 1 Jan 2026 00:00 UTC |\n" +
		stateListHints
	if got != want {
		t.Errorf(fmtGotWant, got, want)
	}
}

// TestFormatStateEventMarkdown pins the whole card of one state event.
func TestFormatStateEventMarkdown(t *testing.T) {
	out := StateEventOutput{ID: 40, State: "closed", User: &EventUserOutput{Username: "alice"}, ResourceType: "Issue", ResourceID: 1, CreatedAt: "2026-01-01T00:00:00Z"}

	got := FormatStateEventMarkdown(out)

	want := "## State Event #40\n\n" +
		"- **State**: closed\n" +
		"- **User**: alice\n" +
		"- **Resource Type**: Issue\n" +
		"- **Resource ID**: 1\n" +
		"- **Created**: 1 Jan 2026 00:00 UTC\n" +
		stateCardHints
	if got != want {
		t.Errorf(fmtGotWant, got, want)
	}
}

// ======================== ActionSpecs Route Round-trip ========================.

// TestActionSpecs_CoverageRoundTrip validates route calls across core resource event tools.
func TestActionSpecs_CoverageRoundTrip(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.Contains(path, "label"):
			if strings.Contains(path, "events/") {
				testutil.RespondJSON(w, http.StatusOK, covLabelEventSingle)
			} else {
				testutil.RespondJSON(w, http.StatusOK, covLabelEventJSON)
			}
		case strings.Contains(path, "milestone"):
			if strings.Contains(path, "events/") {
				testutil.RespondJSON(w, http.StatusOK, covMilestoneSingle)
			} else {
				testutil.RespondJSON(w, http.StatusOK, covMilestoneEventJSON)
			}
		case strings.Contains(path, "state"):
			if strings.Contains(path, "events/") {
				testutil.RespondJSON(w, http.StatusOK, covStateSingle)
			} else {
				testutil.RespondJSON(w, http.StatusOK, covStateEventJSON)
			}
		default:
			testutil.RespondJSON(w, http.StatusOK, `[]`)
		}
	})

	client := testutil.NewTestClient(t, mux)
	byTool := resourceEventSpecsByTool(t, append(IssueActionSpecs(client), MergeRequestActionSpecs(client)...))

	tests := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_issue_label_event_list", map[string]any{"project_id": "42", "issue_iid": int64(1)}},
		{"gitlab_issue_label_event_get", map[string]any{"project_id": "42", "issue_iid": int64(1), "label_event_id": int64(10)}},
		{"gitlab_mr_label_event_list", map[string]any{"project_id": "42", "merge_request_iid": int64(1)}},
		{"gitlab_mr_label_event_get", map[string]any{"project_id": "42", "merge_request_iid": int64(1), "label_event_id": int64(10)}},
		{"gitlab_issue_milestone_event_list", map[string]any{"project_id": "42", "issue_iid": int64(1)}},
		{"gitlab_issue_milestone_event_get", map[string]any{"project_id": "42", "issue_iid": int64(1), "milestone_event_id": int64(30)}},
		{"gitlab_mr_milestone_event_list", map[string]any{"project_id": "42", "merge_request_iid": int64(1)}},
		{"gitlab_mr_milestone_event_get", map[string]any{"project_id": "42", "merge_request_iid": int64(1), "milestone_event_id": int64(30)}},
		{"gitlab_issue_state_event_list", map[string]any{"project_id": "42", "issue_iid": int64(1)}},
		{"gitlab_issue_state_event_get", map[string]any{"project_id": "42", "issue_iid": int64(1), "state_event_id": int64(40)}},
		{"gitlab_mr_state_event_list", map[string]any{"project_id": "42", "merge_request_iid": int64(1)}},
		{"gitlab_mr_state_event_get", map[string]any{"project_id": "42", "merge_request_iid": int64(1), "state_event_id": int64(40)}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := byTool[tc.name].Route.Handler(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s): %v", tc.name, err)
			}
			if res == nil {
				t.Fatalf("nil result for %s", tc.name)
			}
		})
	}
}

// TestListIssueIterationEvents_Success verifies ListIssueIterationEvents returns correct fields.
func TestListIssueIterationEvents_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/issues/1/resource_iteration_events" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":1,"action":"add","created_at":"2026-01-15T10:00:00Z","resource_type":"Issue","resource_id":1,"user":{"id":5,"username":"alice"},"iteration":{"id":10,"iid":1,"sequence":1,"group_id":5,"title":"Sprint 1","state":3,"web_url":"https://gitlab.example.com/iterations/10"}}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := ListIssueIterationEvents(context.Background(), client, ListIssueIterationEventsInput{ProjectID: "42", IssueIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(out.Events))
	}
	if out.Events[0].Action != "add" {
		t.Errorf("got action %q, want %q", out.Events[0].Action, "add")
	}
	if out.Events[0].User == nil || out.Events[0].User.Username != "alice" {
		t.Errorf("got user %v, want username %q", out.Events[0].User, "alice")
	}
	if out.Events[0].Iteration == nil || out.Events[0].Iteration.Title != "Sprint 1" {
		t.Errorf("got iteration %v, want title %q", out.Events[0].Iteration, "Sprint 1")
	}
}

// TestListIssueIterationEvents_ValidationError verifies error when ProjectID is empty.
func TestListIssueIterationEvents_ValidationError(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListIssueIterationEvents(context.Background(), client, ListIssueIterationEventsInput{IssueIID: 1})
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
}

// TestListIssueIterationEvents_MissingIssueIID verifies error when IssueIID is 0.
func TestListIssueIterationEvents_MissingIssueIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListIssueIterationEvents(context.Background(), client, ListIssueIterationEventsInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected validation error for missing issue_iid, got nil")
	}
}

// TestGetIssueIterationEvent_MissingProjectID verifies error when ProjectID is empty.
func TestGetIssueIterationEvent_MissingProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetIssueIterationEvent(context.Background(), client, GetIssueIterationEventInput{IssueIID: 1, IterationEventID: 1})
	if err == nil {
		t.Fatal("expected validation error for missing project_id, got nil")
	}
}

// TestGetIssueIterationEvent_MissingIssueIID verifies error when IssueIID is 0.
func TestGetIssueIterationEvent_MissingIssueIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetIssueIterationEvent(context.Background(), client, GetIssueIterationEventInput{ProjectID: "42", IterationEventID: 1})
	if err == nil {
		t.Fatal("expected validation error for missing issue_iid, got nil")
	}
}

// TestListIssueWeightEvents_RemovedWeight_IsNull verifies an event that took
// an issue's weight away is published with the null GitLab sent, and an event
// that set it to 0 with the 0. client-go decodes the weight as int64, so a
// removal read as a weight of 0, a value with a meaning of its own.
func TestListIssueWeightEvents_RemovedWeight_IsNull(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[
			{"id":1,"issue_id":77,"weight":null,"created_at":"2026-10-01T10:00:00Z"},
			{"id":2,"issue_id":77,"weight":0,"created_at":"2026-10-02T10:00:00Z"}
		]`)
	}))
	out, err := ListIssueWeightEvents(context.Background(), client, ListIssueWeightEventsInput{ProjectID: "42", IssueIID: 1})
	if err != nil || len(out.Events) != 2 {
		t.Fatalf("ListIssueWeightEvents() = %+v, %v", out, err)
	}
	data, err := json.Marshal(out.Events)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var events []map[string]any
	if err = json.Unmarshal(data, &events); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got, present := events[0]["weight"]; !present || got != nil {
		t.Errorf("removed weight = %v (present %v), want null", got, present)
	}
	if got := events[1]["weight"]; got != float64(0) {
		t.Errorf("weight set to 0 = %v, want 0", got)
	}
	md := FormatWeightEventsMarkdown(out)
	if !strings.Contains(md, "| 1 | - |") || !strings.Contains(md, "| 2 | 0 |") {
		t.Errorf("the table does not tell a removed weight from a weight of 0:\n%s", md)
	}
}

// TestToWeightEventsOutput_AnAnswerTheReaderCannotHold_IsReported verifies the
// converter reports, under the operation it names, a captured answer it
// cannot pair with the events client-go decoded: a capture no response
// reached, a body that is not a list, and a list whose length is not what the
// SDK decoded. None is reachable through the transport, since the SDK decodes
// the same bytes, so the converter is driven directly.
func TestToWeightEventsOutput_AnAnswerTheReaderCannotHold_IsReported(t *testing.T) {
	_, untouched := gitlabclient.WithResponseCapture(t.Context())
	one := []*gl.WeightEvent{{ID: 1}}
	for _, tc := range []struct {
		name     string
		captured *gitlabclient.ResponseCapture
		want     string
	}{
		{"no response", untouched, "no response was captured"},
		{"not a list", gitlabclient.CapturedBody([]byte(`{"id":1}`)), "decode the captured response"},
		{"one short", gitlabclient.CapturedBody([]byte(`[]`)), "holds 0 weight events and the SDK decoded 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := toWeightEventsOutput("gitlab_issue_weight_event_list", one, nil, tc.captured)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "gitlab_issue_weight_event_list") {
				t.Errorf("toWeightEventsOutput() error = %v, want one naming the operation and %q", err, tc.want)
			}
		})
	}
}

// TestListIssueWeightEvents_MissingIssueIID verifies error when IssueIID is 0.
func TestListIssueWeightEvents_MissingIssueIID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListIssueWeightEvents(context.Background(), client, ListIssueWeightEventsInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected validation error for missing issue_iid, got nil")
	}
}

// TestGetIssueIterationEvent_Success verifies GetIssueIterationEvent returns
// correct fields. The event id and the resource id are deliberately different
// numbers, and the object the event hangs on is asserted, because with both at
// 1 and neither read a converter assigning one from the other published the
// same answer.
func TestGetIssueIterationEvent_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/issues/1/resource_iteration_events/1" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"action":"add","created_at":"2026-01-15T10:00:00Z","resource_type":"Issue","resource_id":7,"user":{"id":5,"username":"alice"},"iteration":{"id":10,"iid":1,"sequence":1,"group_id":5,"title":"Sprint 1","state":3,"web_url":"https://gitlab.example.com/iterations/10"}}`)
	}))

	out, err := GetIssueIterationEvent(context.Background(), client, GetIssueIterationEventInput{ProjectID: "42", IssueIID: 1, IterationEventID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 1 {
		t.Errorf("got ID %d, want 1", out.ID)
	}
	if out.Action != "add" || out.CreatedAt != "2026-01-15T10:00:00Z" {
		t.Errorf("event = %+v, want action add and the created_at GitLab sent", out)
	}
	if out.ResourceType != "Issue" || out.ResourceID != 7 {
		t.Errorf("resource = %q/%d, want Issue/7", out.ResourceType, out.ResourceID)
	}
	if out.Iteration == nil || out.Iteration.Title != "Sprint 1" {
		t.Errorf("got iteration %v, want title %q", out.Iteration, "Sprint 1")
	}
	if out.User == nil || out.User.Username != "alice" {
		t.Errorf("got user %v, want username %q", out.User, "alice")
	}
}

// TestGetIssueIterationEvent_ValidationError_MissingEventID verifies error when IterationEventID is 0.
func TestGetIssueIterationEvent_ValidationError_MissingEventID(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := GetIssueIterationEvent(context.Background(), client, GetIssueIterationEventInput{ProjectID: "42", IssueIID: 1, IterationEventID: 0})
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
}

// TestListIssueWeightEvents_Success verifies ListIssueWeightEvents returns
// correct fields. The event id, the issue id and the weight are three different
// numbers and all three are asserted: with the id and the issue_id both at 1
// and neither read, a converter that filled each from the other published the
// same answer, and issue_id is the only thing on a weight event that says which
// issue it belongs to.
func TestListIssueWeightEvents_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/issues/1/resource_weight_events" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":7,"created_at":"2026-01-15T10:00:00Z","resource_type":"Issue","resource_id":1,"state":"weight_changed","issue_id":3,"weight":5,"user":{"id":5,"username":"alice"}}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))

	out, err := ListIssueWeightEvents(context.Background(), client, ListIssueWeightEventsInput{ProjectID: "42", IssueIID: 1})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(out.Events))
	}
	got := out.Events[0]
	if got.ID != 7 || got.IssueID != 3 || got.Weight == nil || *got.Weight != 5 {
		t.Errorf("event = %+v, want id 7, issue_id 3 and weight 5", got)
	}
	if got.CreatedAt != "2026-01-15T10:00:00Z" {
		t.Errorf("CreatedAt = %q, want the created_at GitLab sent", got.CreatedAt)
	}
	if got.User == nil || got.User.Username != "alice" {
		t.Errorf("got user %v, want username %q", got.User, "alice")
	}
}

// TestListIssueWeightEvents_ValidationError verifies error when ProjectID is empty.
func TestListIssueWeightEvents_ValidationError(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ListIssueWeightEvents(context.Background(), client, ListIssueWeightEventsInput{IssueIID: 1})
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
}

// TestListIssueIterationEvents_APIError verifies ListIssueIterationEvents wraps API errors.
func TestListIssueIterationEvents_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))
	_, err := ListIssueIterationEvents(context.Background(), client, ListIssueIterationEventsInput{ProjectID: "42", IssueIID: 1})
	if err == nil {
		t.Fatal("expected error for 403, got nil")
	}
}

// TestGetIssueIterationEvent_APIError verifies GetIssueIterationEvent wraps API errors.
func TestGetIssueIterationEvent_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))
	_, err := GetIssueIterationEvent(context.Background(), client, GetIssueIterationEventInput{ProjectID: "42", IssueIID: 1, IterationEventID: 1})
	if err == nil {
		t.Fatal("expected error for 403, got nil")
	}
}

// TestListIssueWeightEvents_APIError verifies ListIssueWeightEvents wraps API errors.
func TestListIssueWeightEvents_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))
	_, err := ListIssueWeightEvents(context.Background(), client, ListIssueWeightEventsInput{ProjectID: "42", IssueIID: 1})
	if err == nil {
		t.Fatal("expected error for 403, got nil")
	}
}

// TestIterationEvent_WithStartDateAndDueDate verifies the converter handles
// iteration StartDate and DueDate fields.
func TestIterationEvent_WithStartDateAndDueDate(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{
			"id":1,"action":"add","created_at":"2026-01-15T10:00:00Z",
			"resource_type":"Issue","resource_id":1,
			"user":{"id":5,"username":"alice"},
			"iteration":{
				"id":10,"iid":1,"sequence":1,"group_id":5,
				"title":"Sprint 1","state":3,
				"start_date":"2026-01-01","due_date":"2026-01-14",
				"web_url":"https://gitlab.example.com/iterations/10"
			}
		}`)
	}))
	out, err := GetIssueIterationEvent(context.Background(), client, GetIssueIterationEventInput{
		ProjectID: "42", IssueIID: 1, IterationEventID: 1,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.Iteration.StartDate == "" {
		t.Error("expected Iteration.StartDate to be set")
	}
	if out.Iteration.DueDate == "" {
		t.Error("expected Iteration.DueDate to be set")
	}
}

// TestToIterationEventOutput_Nil verifies that a nil IterationEvent input
// returns a zero-value IterationEventOutput without panicking.
func TestToIterationEventOutput_Nil(t *testing.T) {
	out := toIterationEventOutput(nil)
	if out.ID != 0 {
		t.Errorf("expected zero ID, got %d", out.ID)
	}
}

// TestToWeightEventOutput_Nil verifies that a nil WeightEvent input
// returns a zero-value WeightEventOutput without panicking.
func TestToWeightEventOutput_Nil(t *testing.T) {
	out := toWeightEventOutput(nil, capturedWeight{})
	if out.ID != 0 {
		t.Errorf("expected zero ID, got %d", out.ID)
	}
}

// ======================== Group Epic Label Events ========================.

// covGID returns the group identifier used by the epic label-event tests.
func covGID() toolutil.StringOrInt { return toolutil.StringOrInt("acme") }

// TestListGroupEpicLabelEvents_Validation verifies ListGroupEpicLabelEvents
// rejects input missing the required group_id and epic_id fields without
// reaching the API.
func TestListGroupEpicLabelEvents_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := ListGroupEpicLabelEvents(t.Context(), client, ListGroupEpicLabelEventsInput{}); err == nil {
		t.Fatal(errExpectedValidation)
	}
	if _, err := ListGroupEpicLabelEvents(t.Context(), client, ListGroupEpicLabelEventsInput{GroupID: covGID()}); err == nil {
		t.Fatal(errExpectedValidation)
	}
}

// TestListGroupEpicLabelEvents_APIError verifies ListGroupEpicLabelEvents
// surfaces an error when the GitLab API responds non-2xx.
func TestListGroupEpicLabelEvents_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, covBadHandler())
	if _, err := ListGroupEpicLabelEvents(t.Context(), client, ListGroupEpicLabelEventsInput{GroupID: covGID(), EpicID: 1}); err == nil {
		t.Fatal("expected API error")
	}
}

// TestListGroupEpicLabelEvents_NotFound_HintsTheEpicID verifies that a 404
// is wrapped with the hint that epic_id is the epic's ID and not its iid,
// since GitLab looks the epic up by its ID on this route
// (find_noteable(Epic, id)) and answers 404 to an iid.
func TestListGroupEpicLabelEvents_NotFound_HintsTheEpicID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	_, err := ListGroupEpicLabelEvents(t.Context(), client, ListGroupEpicLabelEventsInput{GroupID: covGID(), EpicID: 7})
	if err == nil {
		t.Fatal("expected 404 error")
	}
	if !strings.Contains(err.Error(), "epic_id is the epic's numeric ID") || strings.Contains(err.Error(), "GitLab 19 removed") {
		t.Errorf("error = %q, want the epic ID hint and no GitLab 19 removal claim", err.Error())
	}
}

// TestListGroupEpicLabelEvents_Success verifies ListGroupEpicLabelEvents hits
// the group epic resource_label_events endpoint and maps the label event,
// nested label, acting user, and pagination metadata.
func TestListGroupEpicLabelEvents_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/groups/acme/epics/7/resource_label_events" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSONWithPagination(w, http.StatusOK, `[
			{"id":50,"action":"add","created_at":"2026-05-01T09:00:00Z","resource_type":"Epic","resource_id":7,"user":{"id":5,"username":"alice"},"label":{"id":100,"name":"bug","color":"#f00","text_color":"#fff","description":"Bug label"}}
		]`, testutil.PaginationHeaders{Page: "1", PerPage: "20", Total: "1", TotalPages: "1"})
	}))
	out, err := ListGroupEpicLabelEvents(t.Context(), client, ListGroupEpicLabelEventsInput{GroupID: covGID(), EpicID: 7})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Events) != 1 {
		t.Fatalf(fmtWantOneEvent, len(out.Events))
	}
	e := out.Events[0]
	if e.ID != 50 || e.Action != "add" || e.ResourceType != "Epic" {
		t.Errorf("unexpected event: %+v", e)
	}
	if e.Label == nil || e.Label.Name != "bug" {
		t.Errorf("got label %v, want name %q", e.Label, "bug")
	}
	if e.User == nil || e.User.Username != "alice" {
		t.Errorf("got user %v, want username %q", e.User, "alice")
	}
	if out.Pagination.TotalItems != 1 {
		t.Errorf("got total %d, want 1", out.Pagination.TotalItems)
	}
}

// TestGetGroupEpicLabelEvent_Validation verifies GetGroupEpicLabelEvent rejects
// input missing any required field without reaching the API.
//
// Every case names the fields after the missing one too, so each guard is the
// only thing that can refuse it: with epic_id left at zero and nothing after
// it, the label_event_id guard below refused instead and the epic_id guard
// could be widened to "< 0" with no test noticing.
func TestGetGroupEpicLabelEvent_Validation(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	cases := []struct {
		name string
		in   GetGroupEpicLabelEventInput
	}{
		{"empty_input", GetGroupEpicLabelEventInput{}},
		{"missing_group_id", GetGroupEpicLabelEventInput{EpicID: 7, LabelEventID: 50}},
		{"missing_epic_id", GetGroupEpicLabelEventInput{GroupID: covGID(), LabelEventID: 50}},
		{"missing_label_event_id", GetGroupEpicLabelEventInput{GroupID: covGID(), EpicID: 7}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := GetGroupEpicLabelEvent(t.Context(), client, tc.in); err == nil {
				t.Fatalf("expected validation error for %+v", tc.in)
			}
		})
	}
}

// TestGetGroupEpicLabelEvent_APIError verifies GetGroupEpicLabelEvent surfaces
// an error when the GitLab API responds non-2xx.
func TestGetGroupEpicLabelEvent_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, covBadHandler())
	if _, err := GetGroupEpicLabelEvent(t.Context(), client, GetGroupEpicLabelEventInput{GroupID: covGID(), EpicID: 7, LabelEventID: 50}); err == nil {
		t.Fatal("expected API error")
	}
}

// TestGetGroupEpicLabelEvent_NotFound_HintsTheEpicID verifies that a 404 is
// wrapped with the hint naming the listing that verifies label_event_id and
// stating that epic_id is the epic's ID, not its iid.
func TestGetGroupEpicLabelEvent_NotFound_HintsTheEpicID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	_, err := GetGroupEpicLabelEvent(t.Context(), client, GetGroupEpicLabelEventInput{GroupID: covGID(), EpicID: 7, LabelEventID: 50})
	if err == nil {
		t.Fatal("expected 404 error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "group.event_epic_label_list") || !strings.Contains(msg, "epic_id is the epic's numeric ID") || strings.Contains(msg, "GitLab 19 removed") {
		t.Errorf("error = %q, want the label event and epic ID hints and no GitLab 19 removal claim", msg)
	}
}

// TestResourceEvents_UnreadableCapturedExtras verifies that every milestone and
// state event handler returns an error rather than a half-filled event when
// GitLab sends one of the captured fields as something the shape cannot hold:
// the milestone event's state, and the state event's source_commit. The SDK
// ignores the keys its own event structs do not model, so the read of the
// captured response is the only thing that can notice.
func TestResourceEvents_UnreadableCapturedExtras(t *testing.T) {
	const (
		milestoneList = `[{"id":1,"action":"add","state":42}]`
		milestoneOne  = `{"id":1,"action":"add","state":42}`
		stateList     = `[{"id":1,"state":"closed","source_commit":42}]`
		stateOne      = `{"id":1,"state":"closed","source_commit":42}`
	)
	// A list answers with an array and a get with an object, and the two event
	// kinds are poisoned on different keys, so each case drives a client of its
	// own rather than one shared handler.
	poisoned := func(body string) *gitlabclient.Client {
		return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body)
		}))
	}
	testutil.AssertCapturedDecodeFailures(t, []testutil.CapturedCase{
		{Name: "issue_milestone_list", Call: func() error {
			_, err := ListIssueMilestoneEvents(context.Background(), poisoned(milestoneList), ListIssueMilestoneEventsInput{ProjectID: "42", IssueIID: 7})
			return err
		}},
		{Name: "issue_milestone_get", Call: func() error {
			_, err := GetIssueMilestoneEvent(context.Background(), poisoned(milestoneOne), GetIssueMilestoneEventInput{ProjectID: "42", IssueIID: 7, MilestoneEventID: 1})
			return err
		}},
		{Name: "mr_milestone_list", Call: func() error {
			_, err := ListMRMilestoneEvents(context.Background(), poisoned(milestoneList), ListMRMilestoneEventsInput{ProjectID: "42", MRIID: 7})
			return err
		}},
		{Name: "mr_milestone_get", Call: func() error {
			_, err := GetMRMilestoneEvent(context.Background(), poisoned(milestoneOne), GetMRMilestoneEventInput{ProjectID: "42", MRIID: 7, MilestoneEventID: 1})
			return err
		}},
		{Name: "issue_state_list", Call: func() error {
			_, err := ListIssueStateEvents(context.Background(), poisoned(stateList), ListIssueStateEventsInput{ProjectID: "42", IssueIID: 7})
			return err
		}},
		{Name: "issue_state_get", Call: func() error {
			_, err := GetIssueStateEvent(context.Background(), poisoned(stateOne), GetIssueStateEventInput{ProjectID: "42", IssueIID: 7, StateEventID: 1})
			return err
		}},
		{Name: "mr_state_list", Call: func() error {
			_, err := ListMRStateEvents(context.Background(), poisoned(stateList), ListMRStateEventsInput{ProjectID: "42", MRIID: 7})
			return err
		}},
		{Name: "mr_state_get", Call: func() error {
			_, err := GetMRStateEvent(context.Background(), poisoned(stateOne), GetMRStateEventInput{ProjectID: "42", MRIID: 7, StateEventID: 1})
			return err
		}},
	})
}

// TestGetGroupEpicLabelEvent_Success verifies GetGroupEpicLabelEvent hits the
// single group epic label event endpoint and maps the event fields.
func TestGetGroupEpicLabelEvent_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/groups/acme/epics/7/resource_label_events/50" {
			http.NotFound(w, r)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{"id":50,"action":"add","created_at":"2026-05-01T09:00:00Z","resource_type":"Epic","resource_id":7,"user":{"id":5,"username":"alice"},"label":{"id":100,"name":"bug","color":"#f00","text_color":"#fff","description":"Bug label"}}`)
	}))
	out, err := GetGroupEpicLabelEvent(t.Context(), client, GetGroupEpicLabelEventInput{GroupID: covGID(), EpicID: 7, LabelEventID: 50})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 50 || out.Label == nil || out.Label.Name != "bug" {
		t.Errorf("unexpected output: %+v", out)
	}
}

// weightEventRoute is the route GetIssueWeightEvent sends for weight event 9
// of issue 1 in project 42.
const weightEventRoute = "/api/v4/projects/42/issues/1/resource_weight_events/9"

// TestGetIssueWeightEvent_Success_ReadsTheEvent holds the single read to the
// route GitLab mounts and to the fields the weight entity exposes.
func TestGetIssueWeightEvent_Success_ReadsTheEvent(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+weightEventRoute, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":9,"issue_id":300,"weight":5,"user":{"id":1,"username":"alice"},"created_at":"2026-01-01T00:00:00Z"}`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := GetIssueWeightEvent(t.Context(), client, GetIssueWeightEventInput{ProjectID: "42", IssueIID: 1, WeightEventID: 9})
	if err != nil {
		t.Fatalf("GetIssueWeightEvent() error: %v", err)
	}
	if out.ID != 9 || out.IssueID != 300 || out.Weight == nil || *out.Weight != 5 || out.User == nil || out.User.Username != "alice" || out.CreatedAt == "" {
		t.Errorf("GetIssueWeightEvent() = %+v, want event 9 of issue 300 setting weight 5 by alice", out)
	}
}

// TestGetIssueWeightEvent_RemovedWeight_IsNull holds an event that took the
// weight away to a null weight rather than the 0 client-go decodes it as.
func TestGetIssueWeightEvent_RemovedWeight_IsNull(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":9,"issue_id":300,"weight":null,"created_at":"2026-01-01T00:00:00Z"}`)
	}))
	out, err := GetIssueWeightEvent(t.Context(), client, GetIssueWeightEventInput{ProjectID: "42", IssueIID: 1, WeightEventID: 9})
	if err != nil {
		t.Fatalf("GetIssueWeightEvent() error: %v", err)
	}
	if out.Weight != nil {
		t.Errorf("Weight = %d, want nil for an event that removed the weight", *out.Weight)
	}
}

// TestGetIssueWeightEvent_EscapesTheProjectPath holds a project named by its
// path to the one segment it takes.
func TestGetIssueWeightEvent_EscapesTheProjectPath(t *testing.T) {
	var gotPath atomic.Value
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath.Store(r.URL.EscapedPath())
		testutil.RespondJSON(w, http.StatusOK, `{"id":9}`)
	}))
	if _, err := GetIssueWeightEvent(t.Context(), client, GetIssueWeightEventInput{ProjectID: "group/project", IssueIID: 1, WeightEventID: 9}); err != nil {
		t.Fatalf("GetIssueWeightEvent() error: %v", err)
	}
	if want := "/api/v4/projects/group%2Fproject/issues/1/resource_weight_events/9"; gotPath.Load() != want {
		t.Errorf("path = %v, want %q", gotPath.Load(), want)
	}
}

// TestGetIssueWeightEvent_Errors covers the refusals of the single read: each
// missing identifier before any request, GitLab's refusals with the hint the
// 404 carries, and an answer the captured body cannot hold.
func TestGetIssueWeightEvent_Errors(t *testing.T) {
	valid := GetIssueWeightEventInput{ProjectID: "42", IssueIID: 1, WeightEventID: 9}
	tests := []struct {
		name     string
		input    GetIssueWeightEventInput
		status   int
		body     string
		wantText string
	}{
		{name: "missing project_id", input: GetIssueWeightEventInput{IssueIID: 1, WeightEventID: 9}, wantText: "project_id"},
		{name: "missing issue_iid", input: GetIssueWeightEventInput{ProjectID: "42", WeightEventID: 9}, wantText: "issue_iid"},
		{name: "missing weight_event_id", input: GetIssueWeightEventInput{ProjectID: "42", IssueIID: 1}, wantText: "weight_event_id"},
		{name: "not found", input: valid, status: http.StatusNotFound, body: `{"message":"404 Not found"}`, wantText: "issue.event_issue_weight_list"},
		{name: "server error", input: valid, status: http.StatusInternalServerError, body: `{"message":"boom"}`, wantText: "gitlab_issue_weight_event_get"},
		{name: "a weight client-go cannot decode", input: valid, status: http.StatusOK, body: `{"id":9,"weight":"heavy"}`, wantText: "cannot unmarshal string"},
		// client-go models the weight too, so no value of it fails the capture
		// alone; client-go reads the first JSON value and the capture refuses
		// what follows it.
		{name: "an answer the capture cannot hold", input: valid, status: http.StatusOK, body: `{"id":9,"weight":3}{}`, wantText: "decode the captured response"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := GetIssueWeightEvent(t.Context(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("GetIssueWeightEvent() error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("GetIssueWeightEvent() sent %d requests for an input it refuses", requests.Load())
			}
		})
	}
}

// TestGetIssueWeightEvent_RequestThatCannotBeBuilt_ReturnsTheError holds the
// single read to the failure that refuses its request before it is sent.
func TestGetIssueWeightEvent_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := GetIssueWeightEvent(t.Context(), client, GetIssueWeightEventInput{ProjectID: "42", IssueIID: 1, WeightEventID: 9})
	refused.AssertOnly(t, err, http.MethodGet, weightEventRoute)
}

// TestGetIssueWeightEvent_CarriesTheCallersContext holds the request to the
// handler's context: a context that ends when the request arrives ends the
// call.
func TestGetIssueWeightEvent_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"id":9}`)
	})
	_, err := GetIssueWeightEvent(ctx, client, GetIssueWeightEventInput{ProjectID: "42", IssueIID: 1, WeightEventID: 9})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("GetIssueWeightEvent() error = %v, want context.Canceled", err)
	}
}

// TestEventHandlers_EmbeddedUser_IsPublishedWhole pins that the user of a
// resource event, which GitLab renders with UserBasic, carries the
// public_email and locked client-go's BasicUser does not model, on every
// label, milestone, state, iteration and weight event handler.
func TestEventHandlers_EmbeddedUser_IsPublishedWhole(t *testing.T) {
	event := `{"id":1,"user":` + testutil.EmbeddedUserJSON + `,"created_at":"2026-01-02T03:04:05Z",` +
		`"resource_type":"Issue","resource_id":5,"action":"add","state":"closed","weight":3}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "_events") {
			testutil.RespondJSON(w, http.StatusOK, "["+event+"]")
			return
		}
		testutil.RespondJSON(w, http.StatusOK, event)
	}))
	ctx := t.Context()
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "issue label list", Users: 1, Call: func() (any, error) {
			return ListIssueLabelEvents(ctx, client, ListIssueLabelEventsInput{ProjectID: "10", IssueIID: 5})
		}},
		{Name: "issue label get", Users: 1, Call: func() (any, error) {
			return GetIssueLabelEvent(ctx, client, GetIssueLabelEventInput{ProjectID: "10", IssueIID: 5, LabelEventID: 1})
		}},
		{Name: "merge request label list", Users: 1, Call: func() (any, error) {
			return ListMRLabelEvents(ctx, client, ListMRLabelEventsInput{ProjectID: "10", MRIID: 5})
		}},
		{Name: "merge request label get", Users: 1, Call: func() (any, error) {
			return GetMRLabelEvent(ctx, client, GetMRLabelEventInput{ProjectID: "10", MRIID: 5, LabelEventID: 1})
		}},
		{Name: "epic label list", Users: 1, Call: func() (any, error) {
			return ListGroupEpicLabelEvents(ctx, client, ListGroupEpicLabelEventsInput{GroupID: "3", EpicID: 5})
		}},
		{Name: "epic label get", Users: 1, Call: func() (any, error) {
			return GetGroupEpicLabelEvent(ctx, client, GetGroupEpicLabelEventInput{GroupID: "3", EpicID: 5, LabelEventID: 1})
		}},
		{Name: "issue milestone list", Users: 1, Call: func() (any, error) {
			return ListIssueMilestoneEvents(ctx, client, ListIssueMilestoneEventsInput{ProjectID: "10", IssueIID: 5})
		}},
		{Name: "issue milestone get", Users: 1, Call: func() (any, error) {
			return GetIssueMilestoneEvent(ctx, client, GetIssueMilestoneEventInput{ProjectID: "10", IssueIID: 5, MilestoneEventID: 1})
		}},
		{Name: "merge request milestone list", Users: 1, Call: func() (any, error) {
			return ListMRMilestoneEvents(ctx, client, ListMRMilestoneEventsInput{ProjectID: "10", MRIID: 5})
		}},
		{Name: "merge request milestone get", Users: 1, Call: func() (any, error) {
			return GetMRMilestoneEvent(ctx, client, GetMRMilestoneEventInput{ProjectID: "10", MRIID: 5, MilestoneEventID: 1})
		}},
		{Name: "issue state list", Users: 1, Call: func() (any, error) {
			return ListIssueStateEvents(ctx, client, ListIssueStateEventsInput{ProjectID: "10", IssueIID: 5})
		}},
		{Name: "issue state get", Users: 1, Call: func() (any, error) {
			return GetIssueStateEvent(ctx, client, GetIssueStateEventInput{ProjectID: "10", IssueIID: 5, StateEventID: 1})
		}},
		{Name: "merge request state list", Users: 1, Call: func() (any, error) {
			return ListMRStateEvents(ctx, client, ListMRStateEventsInput{ProjectID: "10", MRIID: 5})
		}},
		{Name: "merge request state get", Users: 1, Call: func() (any, error) {
			return GetMRStateEvent(ctx, client, GetMRStateEventInput{ProjectID: "10", MRIID: 5, StateEventID: 1})
		}},
		{Name: "epic state list", Users: 1, Call: func() (any, error) {
			return ListGroupEpicStateEvents(ctx, client, ListGroupEpicStateEventsInput{GroupID: "3", EpicID: 5})
		}},
		{Name: "epic state get", Users: 1, Call: func() (any, error) {
			return GetGroupEpicStateEvent(ctx, client, GetGroupEpicStateEventInput{GroupID: "3", EpicID: 5, StateEventID: 1})
		}},
		{Name: "issue iteration list", Users: 1, Call: func() (any, error) {
			return ListIssueIterationEvents(ctx, client, ListIssueIterationEventsInput{ProjectID: "10", IssueIID: 5})
		}},
		{Name: "issue iteration get", Users: 1, Call: func() (any, error) {
			return GetIssueIterationEvent(ctx, client, GetIssueIterationEventInput{ProjectID: "10", IssueIID: 5, IterationEventID: 1})
		}},
		{Name: "issue weight list", Users: 1, Call: func() (any, error) {
			return ListIssueWeightEvents(ctx, client, ListIssueWeightEventsInput{ProjectID: "10", IssueIID: 5})
		}},
		{Name: "issue weight get", Users: 1, Call: func() (any, error) {
			return GetIssueWeightEvent(ctx, client, GetIssueWeightEventInput{ProjectID: "10", IssueIID: 5, WeightEventID: 1})
		}},
	})
}

// TestFormatWeightEventMarkdown covers the card of one weight event: the
// weight it set or a dash for one that removed it, the escaped author, and
// the next step naming the canonical list action.
func TestFormatWeightEventMarkdown(t *testing.T) {
	weight := int64(5)
	tests := []struct {
		name  string
		event WeightEventOutput
		want  []string
	}{
		{
			name:  "set",
			event: WeightEventOutput{ID: 9, IssueID: 300, Weight: &weight, User: &EventUserOutput{Username: "a|b"}, CreatedAt: "2026-01-01T00:00:00Z"},
			want:  []string{"Weight Event #9", "**Weight**: 5", "**User**: a", "**Issue ID**: 300", "issue.event_issue_weight_list"},
		},
		{
			name:  "removed",
			event: WeightEventOutput{ID: 10, IssueID: 300},
			want:  []string{"Weight Event #10", "**Weight**: -"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatWeightEventMarkdown(tt.event)
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("card lacks %q:\n%s", want, got)
				}
			}
		})
	}
}

// TestListEvents_PageAndPerPage_ReachTheQuery holds every resource event
// list, of an issue, a merge request and an epic, to sending the page and the
// page size the caller asked for.
func TestListEvents_PageAndPerPage_ReachTheQuery(t *testing.T) {
	page := toolutil.PaginationInput{Page: 2, PerPage: 5}
	tests := []struct {
		name string
		path string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "issue labels", path: "/api/v4/projects/1/issues/2/resource_label_events", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListIssueLabelEvents(ctx, c, ListIssueLabelEventsInput{ProjectID: "1", IssueIID: 2, PaginationInput: page})
			return err
		}},
		{name: "issue milestones", path: "/api/v4/projects/1/issues/2/resource_milestone_events", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListIssueMilestoneEvents(ctx, c, ListIssueMilestoneEventsInput{ProjectID: "1", IssueIID: 2, PaginationInput: page})
			return err
		}},
		{name: "issue states", path: "/api/v4/projects/1/issues/2/resource_state_events", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListIssueStateEvents(ctx, c, ListIssueStateEventsInput{ProjectID: "1", IssueIID: 2, PaginationInput: page})
			return err
		}},
		{name: "issue iterations", path: "/api/v4/projects/1/issues/2/resource_iteration_events", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListIssueIterationEvents(ctx, c, ListIssueIterationEventsInput{ProjectID: "1", IssueIID: 2, PaginationInput: page})
			return err
		}},
		{name: "issue weights", path: "/api/v4/projects/1/issues/2/resource_weight_events", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListIssueWeightEvents(ctx, c, ListIssueWeightEventsInput{ProjectID: "1", IssueIID: 2, PaginationInput: page})
			return err
		}},
		{name: "merge request labels", path: "/api/v4/projects/1/merge_requests/3/resource_label_events", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListMRLabelEvents(ctx, c, ListMRLabelEventsInput{ProjectID: "1", MRIID: 3, PaginationInput: page})
			return err
		}},
		{name: "merge request milestones", path: "/api/v4/projects/1/merge_requests/3/resource_milestone_events", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListMRMilestoneEvents(ctx, c, ListMRMilestoneEventsInput{ProjectID: "1", MRIID: 3, PaginationInput: page})
			return err
		}},
		{name: "merge request states", path: "/api/v4/projects/1/merge_requests/3/resource_state_events", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListMRStateEvents(ctx, c, ListMRStateEventsInput{ProjectID: "1", MRIID: 3, PaginationInput: page})
			return err
		}},
		{name: "epic labels", path: "/api/v4/groups/7/epics/4/resource_label_events", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListGroupEpicLabelEvents(ctx, c, ListGroupEpicLabelEventsInput{GroupID: "7", EpicID: 4, PaginationInput: page})
			return err
		}},
		{name: "epic states", path: "/api/v4/groups/7/epics/4/resource_state_events", call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListGroupEpicStateEvents(ctx, c, ListGroupEpicStateEventsInput{GroupID: "7", EpicID: 4, PaginationInput: page})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent.Store(r.URL.Path + "?" + r.URL.RawQuery)
				testutil.RespondJSONWithPagination(w, http.StatusOK, `[]`, testutil.PaginationHeaders{Page: "2", PerPage: "5", Total: "5", TotalPages: "2"})
			}))
			if err := tt.call(t.Context(), client); err != nil {
				t.Fatalf("error: %v", err)
			}
			if got, want := sent.Load(), tt.path+"?page=2&per_page=5"; got != want {
				t.Errorf("request = %v, want %s", got, want)
			}
		})
	}
}
