// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mrapprovals

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// legacyApprovalsPath is the route the deprecated write sends for !7 of
// project 42.
const legacyApprovalsPath = "/api/v4/projects/42/merge_requests/7/approvals"

// legacyApprovalsAnswer is API::Entities::ApprovalState after the write: the
// merge request's identity merged in, two approvals required, one approver.
const legacyApprovalsAnswer = `{
	"id":700,"iid":7,"project_id":42,"title":"Change","description":"d","state":"opened",
	"created_at":"2026-01-02T03:04:05.000Z","updated_at":"2026-01-03T03:04:05.000Z","merge_status":"can_be_merged",
	"approved":false,"approvals_required":2,"approvals_left":1,"require_password_to_approve":false,
	"approved_by":[{"user":{"id":1,"username":"eve","name":"Eve"},"approved_at":"2026-01-03T03:04:05.000Z"}],
	"suggested_approvers":[],"approvers":[],"approver_groups":[],"user_has_approved":false,"user_can_approve":true,
	"approval_rules_left":[{"id":9,"name":"All Members","rule_type":"any_approver"}],"has_approval_rules":true,
	"merge_request_approvers_available":true,"multiple_approval_rules_available":true,"invalid_approvers_rules":[]
}`

// TestLegacyApprovalsRequiredSet_SendsTheCountAndReadsTheState asserts that
// the write sends POST .../approvals with approvals_required in the body, and
// publishes the approval state off the capture with the merge request's
// identity off client-go's decode.
func TestLegacyApprovalsRequiredSet_SendsTheCountAndReadsTheState(t *testing.T) {
	var gotBody map[string]any
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != legacyApprovalsPath {
			testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		if err = json.Unmarshal(raw, &gotBody); err != nil {
			t.Errorf("decode body %q: %v", raw, err)
		}
		testutil.RespondJSON(w, http.StatusCreated, legacyApprovalsAnswer)
	}))
	out, err := LegacyApprovalsRequiredSet(context.Background(), client, LegacyApprovalsInput{ProjectID: "42", MRIID: 7, ApprovalsRequired: 2})
	if err != nil {
		t.Fatalf("LegacyApprovalsRequiredSet() unexpected error: %v", err)
	}
	if len(gotBody) != 1 || gotBody["approvals_required"] != float64(2) {
		t.Errorf("body = %v, want approvals_required 2 alone", gotBody)
	}
	assertLegacyApprovalState(t, out)
}

// assertLegacyApprovalState holds the output to the approval state
// legacyApprovalsAnswer carries: the approvals off the capture and the merge
// request's identity off client-go's decode.
func assertLegacyApprovalState(t *testing.T, out ConfigOutput) {
	t.Helper()
	if out.ApprovalsRequired == nil || *out.ApprovalsRequired != 2 || out.ApprovalsLeft == nil || *out.ApprovalsLeft != 1 ||
		!out.UserCanApprove || len(out.ApprovedBy) != 1 || len(out.ApprovalRulesLeft) != 1 ||
		out.MergeStatus == nil || *out.MergeStatus != "can_be_merged" {
		t.Errorf("state = %+v, want the approval state GitLab sent", out)
	}
	if out.IID == nil || *out.IID != 7 || out.Title == nil || *out.Title != "Change" || out.CreatedAt != "2026-01-02T03:04:05Z" {
		t.Errorf("identity = iid %v title %v created %q, want !7 as GitLab sent it", out.IID, out.Title, out.CreatedAt)
	}
}

// TestLegacyApprovalsRequiredSet_RefusedBeforeAnyRequest asserts that a call
// missing the merge request or asking for a negative count is refused before
// anything reaches GitLab.
func TestLegacyApprovalsRequiredSet_RefusedBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		name  string
		input LegacyApprovalsInput
		want  string
	}{
		{name: "no project", input: LegacyApprovalsInput{MRIID: 7, ApprovalsRequired: 1}, want: "project_id is required"},
		{name: "no merge request", input: LegacyApprovalsInput{ProjectID: "42", ApprovalsRequired: 1}, want: "merge_request_iid"},
		{name: "negative count", input: LegacyApprovalsInput{ProjectID: "42", MRIID: 7, ApprovalsRequired: -1}, want: "cannot be negative"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			if _, err := LegacyApprovalsRequiredSet(context.Background(), client, tc.input); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

// TestLegacyApprovalsRequiredSet_Refusals_CarryTheHint asserts that the
// refusals GitLab answers the deprecated write with name what allows it, and
// a server error does not.
func TestLegacyApprovalsRequiredSet_Refusals_CarryTheHint(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		wantHint bool
	}{
		{name: "not mounted", status: http.StatusNotFound, wantHint: true},
		{name: "overriding disabled", status: http.StatusUnprocessableEntity, wantHint: true},
		{name: "forbidden", status: http.StatusForbidden, wantHint: true},
		{name: "server error", status: http.StatusInternalServerError, wantHint: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, `{"message":"refused"}`)
			}))
			_, err := LegacyApprovalsRequiredSet(context.Background(), client, LegacyApprovalsInput{ProjectID: "42", MRIID: 7, ApprovalsRequired: 1})
			if err == nil || strings.Contains(err.Error(), hintLegacyApprovalsRefused) != tc.wantHint {
				t.Errorf("error = %v, want the hint %t", err, tc.wantHint)
			}
		})
	}
}

// TestLegacyApprovalsRequiredSet_UndecodableCapture_EndsTheWrite asserts that
// an answer client-go decodes, whose approval keys hold another type, is
// reported rather than published as a merge request without approvals.
func TestLegacyApprovalsRequiredSet_UndecodableCapture_EndsTheWrite(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":700,"iid":7,"approved":"yes"}`)
	}))
	_, err := LegacyApprovalsRequiredSet(t.Context(), client, LegacyApprovalsInput{ProjectID: "42", MRIID: 7, ApprovalsRequired: 1})
	if err == nil || !strings.HasPrefix(err.Error(), opLegacyApprovalsSet+":") || !strings.Contains(err.Error(), "approved") {
		t.Errorf("error = %v, want one naming the approved key under %q", err, opLegacyApprovalsSet)
	}
}

// TestLegacyApprovalsRequiredSet_PassesTheCallersContext asserts that the SDK
// call carries the caller's context.
func TestLegacyApprovalsRequiredSet_PassesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, legacyApprovalsAnswer)
	})
	_, err := LegacyApprovalsRequiredSet(ctx, client, LegacyApprovalsInput{ProjectID: "42", MRIID: 7, ApprovalsRequired: 1})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("LegacyApprovalsRequiredSet error = %v, want context.Canceled", err)
	}
}

// TestLegacyApprovalsOutput_Capture_LeavesTheIdentityToTheHandler asserts
// that the capture alone fills the approvals and no identity, which the
// handler copies from client-go's decode.
func TestLegacyApprovalsOutput_Capture_LeavesTheIdentityToTheHandler(t *testing.T) {
	out := legacyApprovalsOutput(legacyApprovalsCapture{Approved: true})
	if out.ID != nil || !out.Approved {
		t.Errorf("output = %+v, want no identity and approved", out)
	}
}
