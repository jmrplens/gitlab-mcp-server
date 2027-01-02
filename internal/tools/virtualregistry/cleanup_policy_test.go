// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"context"
	"net/http"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// policyAnswer is a cleanup policy as GitLab renders it after a failed run.
const policyAnswer = `{"group_id":7,"next_run_at":"2026-11-09T00:00:00.000Z","last_run_at":"2026-11-02T00:00:00.000Z",
	"last_run_deleted_size":4096,"last_run_deleted_entries_count":2,"keep_n_days_after_download":30,"status":"failed",
	"cadence":7,"enabled":true,"failure_message":"timeout","last_run_detailed_metrics":{"maven":{"deleted_entries_count":2}},
	"notify_on_success":false,"notify_on_failure":true,"created_at":"2026-10-01T00:00:00.000Z","updated_at":"2026-11-02T00:00:00.000Z"}`

// TestCleanupPolicy_EveryAction_SendsItsRoute asserts the method, path and
// body each cleanup policy action sends.
func TestCleanupPolicy_EveryAction_SendsItsRoute(t *testing.T) {
	enabled, cadence, keep, notify, notifyFailure := true, int64(7), int64(30), false, true
	fields := CleanupPolicyFields{
		Enabled: &enabled, Cadence: &cadence, KeepNDaysAfterDownload: &keep, NotifyOnSuccess: &notify, NotifyOnFailure: &notifyFailure,
	}
	body := map[string]any{
		"enabled": true, "cadence": float64(7), "keep_n_days_after_download": float64(30), "notify_on_success": false, "notify_on_failure": true,
	}
	path := "/api/v4/groups/top%2Fsub/-/virtual_registries/cleanup/policy"
	runRouteCases(t, []routeCase{
		{
			name: "get", answer: policyAnswer, method: http.MethodGet, path: path,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return GetCleanupPolicy(ctx, c, GroupInput{GroupID: "top/sub"})
			},
		},
		{
			name: "create", answer: policyAnswer, status: http.StatusCreated, method: http.MethodPost, path: path, body: body,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return CreateCleanupPolicy(ctx, c, CleanupPolicyCreateInput{GroupID: "top/sub", CleanupPolicyFields: fields})
			},
		},
		{
			name: "create with defaults", answer: policyAnswer, status: http.StatusCreated, method: http.MethodPost, path: path,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return CreateCleanupPolicy(ctx, c, CleanupPolicyCreateInput{GroupID: "top/sub"})
			},
		},
		{
			name: "update", answer: policyAnswer, method: http.MethodPatch, path: path, body: body,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return UpdateCleanupPolicy(ctx, c, CleanupPolicyUpdateInput{GroupID: "top/sub", CleanupPolicyFields: fields})
			},
		},
		{
			name: "delete", status: http.StatusNoContent, method: http.MethodDelete, path: path,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, DeleteCleanupPolicy(ctx, c, GroupInput{GroupID: "top/sub"})
			},
		},
	})
}

// TestUpdateCleanupPolicy_OneField_SendsThatFieldAlone asserts that an update
// naming any one field is sent, and sends nothing else.
func TestUpdateCleanupPolicy_OneField_SendsThatFieldAlone(t *testing.T) {
	no, days := false, int64(7)
	tests := []struct {
		name   string
		fields CleanupPolicyFields
		body   map[string]any
	}{
		{"enabled", CleanupPolicyFields{Enabled: &no}, map[string]any{"enabled": false}},
		{"cadence", CleanupPolicyFields{Cadence: &days}, map[string]any{"cadence": float64(7)}},
		{"keep_n_days_after_download", CleanupPolicyFields{KeepNDaysAfterDownload: &days}, map[string]any{"keep_n_days_after_download": float64(7)}},
		{"notify_on_success", CleanupPolicyFields{NotifyOnSuccess: &no}, map[string]any{"notify_on_success": false}},
		{"notify_on_failure", CleanupPolicyFields{NotifyOnFailure: &no}, map[string]any{"notify_on_failure": false}},
	}
	cases := make([]routeCase, 0, len(tests))
	for _, tt := range tests {
		cases = append(cases, routeCase{
			name: tt.name, answer: policyAnswer, method: http.MethodPatch, path: "/api/v4/groups/7/-/virtual_registries/cleanup/policy", body: tt.body,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return UpdateCleanupPolicy(ctx, c, CleanupPolicyUpdateInput{GroupID: "7", CleanupPolicyFields: tt.fields})
			},
		})
	}
	runRouteCases(t, cases)
}

// TestCleanupPolicy_InvalidInput_IsRefusedBeforeAnyRequest asserts the checks
// the cleanup policy actions make before they send anything: the group, an
// update naming nothing, and the cadences and retention GitLab accepts.
func TestCleanupPolicy_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	cadence, keepZero, keepTooLong := int64(3), int64(0), int64(366)
	runRefusalCases(t, []refusalCase{
		{name: "get without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(GetCleanupPolicy(ctx, c, GroupInput{}))
		}},
		{name: "create without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(CreateCleanupPolicy(ctx, c, CleanupPolicyCreateInput{}))
		}},
		{name: "create with an unknown cadence", want: "cadence 3 is not one of the days it takes: 1, 7, 14, 30, 90", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(CreateCleanupPolicy(ctx, c, CleanupPolicyCreateInput{GroupID: "g", Cadence: &cadence}))
		}},
		{name: "update without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(UpdateCleanupPolicy(ctx, c, CleanupPolicyUpdateInput{}))
		}},
		{name: "update naming nothing", want: "at least one", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(UpdateCleanupPolicy(ctx, c, CleanupPolicyUpdateInput{GroupID: "g"}))
		}},
		{name: "update keeping zero days", want: "outside 1 to 365", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(UpdateCleanupPolicy(ctx, c, CleanupPolicyUpdateInput{GroupID: "g", KeepNDaysAfterDownload: &keepZero}))
		}},
		{name: "update keeping too long", want: "outside 1 to 365", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(UpdateCleanupPolicy(ctx, c, CleanupPolicyUpdateInput{GroupID: "g", KeepNDaysAfterDownload: &keepTooLong}))
		}},
		{name: "delete without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteCleanupPolicy(ctx, c, GroupInput{})
		}},
	})
}

// TestGetCleanupPolicy_Answer_KeepsEveryField asserts the decoded policy,
// its false notification and its last run's metrics.
func TestGetCleanupPolicy_Answer_KeepsEveryField(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, policyAnswer)
	out, err := GetCleanupPolicy(t.Context(), client, GroupInput{GroupID: "7"})
	if err != nil {
		t.Fatalf("GetCleanupPolicy() error: %v", err)
	}
	if out.GroupID != 7 || !out.Enabled || out.Status != "failed" || out.Cadence != 7 || out.KeepNDaysAfterDownload != 30 ||
		out.NotifyOnSuccess || !out.NotifyOnFailure || out.LastRunDeletedSize != 4096 || out.LastRunDeletedEntriesCount != 2 ||
		out.FailureMessage != "timeout" || out.LastRunDetailedMetrics["maven"] == nil || out.NextRunAt == "" {
		t.Errorf("policy = %+v, want every field of the answer", out)
	}
}
