// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// tool_call_snapshot_test.go covers the AI tool call policy snapshot of a
// project: its route, every field of its entity, its refusals, its context
// and its card.
package compliancepolicy

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// snapshotRoute is the route of the snapshot of project team/app.
const snapshotRoute = "/api/v4/projects/team%2Fapp/security/policy_store/ai_tool_call_snapshot"

// snapshotAnswer is a snapshot with one rule of every target and one rule
// only GitLab evaluates.
const snapshotAnswer = `{"schema_version":2,"generated_at":"2026-12-07T10:15:00Z","project":{"id":7,"full_path":"team/app"},` +
	`"policies":[{"id":12,"version":3,"name":"Keep pipelines","mode":"enforce","action":"block","message":"Kept for audit.","rules":[` +
	`{"rule_index":0,"target":"command","blocked_patterns":["glab ci (delete|cancel)"]},` +
	`{"rule_index":1,"target":"file","operations":["write"],"path_patterns":["\\.env$"]},` +
	`{"rule_index":2,"target":"mcp","server_patterns":["gitlab"],"tool_patterns":["delete"],"input_patterns":["prod"]}]},` +
	`{"id":13,"version":1,"name":"No rules","mode":"enforce","action":"ask_user","message":""}],` +
	`"skipped_rules":[{"policy_id":12,"rule_index":3,"type":"custom"}]}`

// TestGetToolCallSnapshot_DecodesEveryField holds the read to its route and
// the output to every field GitLab sends.
func TestGetToolCallSnapshot_DecodesEveryField(t *testing.T) {
	client, got := recordingClient(t, http.StatusOK, snapshotAnswer)
	out, err := GetToolCallSnapshot(t.Context(), client, ToolCallSnapshotInput{ProjectID: "team/app"})
	if err != nil {
		t.Fatalf("GetToolCallSnapshot() error: %v", err)
	}
	assertSent(t, got, http.MethodGet, snapshotRoute)
	want := ToolCallSnapshotOutput{
		SchemaVersion: 2, GeneratedAt: "2026-12-07T10:15:00Z", Project: SnapshotProjectOutput{ID: 7, FullPath: "team/app"},
		Policies: []SnapshotPolicyOutput{
			{ID: 12, Version: 3, Name: "Keep pipelines", Mode: "enforce", Action: "block", Message: "Kept for audit.", Rules: []SnapshotRuleOutput{
				{RuleIndex: 0, Target: "command", BlockedPatterns: []string{"glab ci (delete|cancel)"}},
				{RuleIndex: 1, Target: "file", Operations: []string{"write"}, PathPatterns: []string{`\.env$`}},
				{RuleIndex: 2, Target: "mcp", ServerPatterns: []string{"gitlab"}, ToolPatterns: []string{"delete"}, InputPatterns: []string{"prod"}},
			}},
			{ID: 13, Version: 1, Name: "No rules", Mode: "enforce", Action: "ask_user", Rules: []SnapshotRuleOutput{}},
		},
		SkippedRules: []SnapshotSkippedRuleOutput{{PolicyID: 12, RuleIndex: 3, Type: "custom"}},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("output = %+v, want %+v", out, want)
	}
}

// TestGetToolCallSnapshot_NoPolicy_PublishesEmptyLists asserts an answer
// without the two lists reaches the output as [] rather than null.
func TestGetToolCallSnapshot_NoPolicy_PublishesEmptyLists(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, `{"schema_version":2,"project":{"id":7,"full_path":"team/app"}}`)
	out, err := GetToolCallSnapshot(t.Context(), client, ToolCallSnapshotInput{ProjectID: "7"})
	if err != nil || out.Policies == nil || out.SkippedRules == nil || len(out.Policies)+len(out.SkippedRules) != 0 {
		t.Fatalf("output = %+v, %v; want both lists empty and not nil", out, err)
	}
	if md := FormatToolCallSnapshotMarkdown(out); !strings.Contains(md, "none apply to the project") || strings.Contains(md, "Patterns") {
		t.Errorf("card of an empty snapshot:\n%s", md)
	}
}

// TestGetToolCallSnapshot_MissingProjectOrEndedContext_SendsNothing verifies
// a call without a project, and one on an ended context, send no request.
func TestGetToolCallSnapshot_MissingProjectOrEndedContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := GetToolCallSnapshot(t.Context(), client, ToolCallSnapshotInput{}); err == nil || !strings.Contains(err.Error(), "project_id") {
		t.Errorf("error = %v, want one naming project_id", err)
	}
	if _, err := GetToolCallSnapshot(testutil.CancelledCtx(t), client, ToolCallSnapshotInput{ProjectID: "7"}); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

// TestGetToolCallSnapshot_RequestThatCannotBeBuilt_ReturnsTheError holds the
// read to the failure that refuses its request before it is sent.
func TestGetToolCallSnapshot_RequestThatCannotBeBuilt_ReturnsTheError(t *testing.T) {
	client, refused := testutil.NewRefusingClient(t)
	_, err := GetToolCallSnapshot(t.Context(), client, ToolCallSnapshotInput{ProjectID: "team/app"})
	refused.AssertOnly(t, err, http.MethodGet, snapshotRoute)
}

// TestGetToolCallSnapshot_CarriesTheHandlersContext proves the request
// carries the caller's context.
func TestGetToolCallSnapshot_CarriesTheHandlersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, snapshotAnswer)
	})
	if _, err := GetToolCallSnapshot(ctx, client, ToolCallSnapshotInput{ProjectID: "7"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestGetToolCallSnapshot_Refusals_CarryTheirHints holds each status GitLab
// documents to its hint, and another to GitLab's own words.
func TestGetToolCallSnapshot_Refusals_CarryTheirHints(t *testing.T) {
	for status, want := range map[int]string{
		http.StatusNotFound:            hintSnapshotNotFound,
		http.StatusForbidden:           hintSnapshotRefused,
		http.StatusUnprocessableEntity: hintSnapshotTooMany,
		http.StatusInternalServerError: "engine fault",
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			client, _ := recordingClient(t, status, `{"message":"engine fault"}`)
			_, err := GetToolCallSnapshot(t.Context(), client, ToolCallSnapshotInput{ProjectID: "7"})
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want %q", err, want)
			}
		})
	}
}

// TestFormatToolCallSnapshotMarkdown_ListsEveryRule holds the card to one row
// per rule, its patterns escaped, and to the rules only GitLab evaluates.
func TestFormatToolCallSnapshotMarkdown_ListsEveryRule(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, snapshotAnswer)
	out, err := GetToolCallSnapshot(t.Context(), client, ToolCallSnapshotInput{ProjectID: "7"})
	if err != nil {
		t.Fatalf("GetToolCallSnapshot() error: %v", err)
	}
	md := FormatToolCallSnapshotMarkdown(out)
	for _, want := range []string{
		"team/app", "Keep pipelines", "command: glab ci (delete&#124;cancel)", "operations: write / path: ",
		"server: gitlab / tool: delete / input: prod", "Rules only GitLab evaluates", "| 12 | 3 | custom |", actionStoreGroupList,
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("card lacks %q:\n%s", want, md)
			}
		})
	}
}
