// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// shapes_test.go contains unit tests for the MR approval sub-object converters
// that mirror client-go types (basic users, approver users, approver groups,
// project approval rules, protected branches, and groups). Tests cover full
// data, nil values, and nil-slice-element branches to exercise the nil-safe
// converter paths to completion.
package mrapprovals

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// TestCapturedEnterpriseState_NothingCaptured_IsAnError verifies that a read
// with no answer behind it is reported rather than taken for a Community
// Edition answer, which would publish no approval state where one was never
// asked for.
func TestCapturedEnterpriseState_NothingCaptured_IsAnError(t *testing.T) {
	_, err := CapturedEnterpriseState(&gl.MergeRequestApprovals{}, &gitlabclient.ResponseCapture{})
	if !errors.Is(err, gitlabclient.ErrNoResponseCaptured) {
		t.Fatalf("CapturedEnterpriseState() error = %v, want ErrNoResponseCaptured", err)
	}
}

// TestCapturedEnterpriseState_ACommunityEditionAnswer_IsTheZeroValue verifies
// that the four keys every edition sends leave the Enterprise state empty, so
// it publishes nothing.
func TestCapturedEnterpriseState_ACommunityEditionAnswer_IsTheZeroValue(t *testing.T) {
	body := []byte(`{"approved": true, "approved_by": [], "user_has_approved": false, "user_can_approve": true}`)
	var approvals gl.MergeRequestApprovals
	if err := json.Unmarshal(body, &approvals); err != nil {
		t.Fatalf("decode the answer as client-go does: %v", err)
	}
	state, err := CapturedEnterpriseState(&approvals, gitlabclient.CapturedBody(body))
	if err != nil {
		t.Fatalf("CapturedEnterpriseState() unexpected error: %v", err)
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal the state: %v", err)
	}
	if string(encoded) != "{}" {
		t.Errorf("state = %s, want {} for a Community Edition answer", encoded)
	}
}

// TestCapturedEnterpriseState_TimestampsAndPendingRules_ComeFromClientGo
// verifies that the two timestamps and the rules still to satisfy are read off
// client-go's decode, which carries them as GitLab sent them, and not off the
// captured answer: the capture here carries other values for all three, and
// none of them is published.
func TestCapturedEnterpriseState_TimestampsAndPendingRules_ComeFromClientGo(t *testing.T) {
	created := time.Date(2026, 10, 2, 10, 32, 16, 589000000, time.UTC)
	updated := time.Date(2026, 10, 5, 4, 28, 5, 0, time.UTC)
	approvals := &gl.MergeRequestApprovals{
		CreatedAt: &created, UpdatedAt: &updated,
		ApprovalRulesLeft: []*gl.MergeRequestApprovalRule{{ID: 3, Name: "Security", RuleType: "regular"}},
	}
	state, err := CapturedEnterpriseState(approvals, gitlabclient.CapturedBody([]byte(
		`{"id": 9, "created_at": "2001-01-01T00:00:00Z", "updated_at": "2001-01-01T00:00:00Z", "approval_rules_left": []}`,
	)))
	if err != nil {
		t.Fatalf("CapturedEnterpriseState() unexpected error: %v", err)
	}
	if state.ID == nil || *state.ID != 9 {
		t.Errorf("ID = %v, want 9 off the captured answer", state.ID)
	}
	if state.CreatedAt != "2026-10-02T10:32:16Z" || state.UpdatedAt != "2026-10-05T04:28:05Z" {
		t.Errorf("timestamps = %q and %q, want client-go's in RFC 3339", state.CreatedAt, state.UpdatedAt)
	}
	want := []ApprovalRuleShortOutput{{ID: 3, Name: "Security", RuleType: "regular"}}
	if len(state.ApprovalRulesLeft) != 1 || state.ApprovalRulesLeft[0] != want[0] {
		t.Errorf("approval_rules_left = %+v, want %+v", state.ApprovalRulesLeft, want)
	}
}

// TestShortRules_NilEmptyAndNilElements verifies that no list stays no list,
// an empty one stays an empty one, which the state publishes as [], and a nil
// rule in the list is passed over.
func TestShortRules_NilEmptyAndNilElements(t *testing.T) {
	if got := shortRules(nil); got != nil {
		t.Errorf("shortRules(nil) = %v, want nil", got)
	}
	if got := shortRules([]*gl.MergeRequestApprovalRule{}); got == nil || len(got) != 0 {
		t.Errorf("shortRules([]) = %#v, want an empty list", got)
	}
	got := shortRules([]*gl.MergeRequestApprovalRule{nil, {ID: 4, Name: "QA", RuleType: "any_approver"}})
	if len(got) != 1 || got[0] != (ApprovalRuleShortOutput{ID: 4, Name: "QA", RuleType: "any_approver"}) {
		t.Errorf("shortRules with a nil rule = %+v, want the one rule", got)
	}
}

// TestBasicUserOutput_NilAndFull verifies basicUserOutput maps every field and
// returns nil for a nil input.
func TestBasicUserOutput_NilAndFull(t *testing.T) {
	if got := basicUserOutput(nil); got != nil {
		t.Errorf("basicUserOutput(nil) = %v, want nil", got)
	}
	// created_at is intentionally not projected: the documented reference subset
	// (doc/api/merge_request_approvals.md) omits it. Supplying it on the SDK
	// input must not surface a CreatedAt field on the output (the field no
	// longer exists on BasicUserOutput).
	created := time.Date(2026, 2, 1, 9, 0, 0, 0, time.UTC)
	out := basicUserOutput(&gl.BasicUser{
		ID: 7, Username: "alice", Name: "Alice", State: "active",
		AvatarURL: "https://a", WebURL: "https://w", CreatedAt: &created,
	})
	if out == nil || out.ID != 7 || out.Username != "alice" || out.Name != "Alice" ||
		out.State != "active" || out.AvatarURL != "https://a" || out.WebURL != "https://w" {
		t.Fatalf("basicUserOutput full = %+v", out)
	}
}

// TestBasicUserOutputs_EmptyAndNilElements verifies basicUserOutputs returns nil
// for an empty slice and skips nil elements.
func TestBasicUserOutputs_EmptyAndNilElements(t *testing.T) {
	if got := basicUserOutputs(nil); got != nil {
		t.Errorf("basicUserOutputs(nil) = %v, want nil", got)
	}
	out := basicUserOutputs([]*gl.BasicUser{nil, {Name: "Kept"}, nil})
	if len(out) != 1 || out[0].Name != "Kept" {
		t.Fatalf("basicUserOutputs skip-nil = %+v", out)
	}
}

// TestApproverUserOutput_NilUserAndTimestamp verifies approverUserOutput maps the
// nested user and approval timestamp, preserves a nil user, and returns nil for a
// nil input.
func TestApproverUserOutput_NilUserAndTimestamp(t *testing.T) {
	if got := approverUserOutput(nil); got != nil {
		t.Errorf("approverUserOutput(nil) = %v, want nil", got)
	}
	// {User: nil} is preserved with a nil user object and empty timestamp.
	nilUser := approverUserOutput(&gl.MergeRequestApproverUser{})
	if nilUser == nil || nilUser.User != nil || nilUser.ApprovedAt != "" {
		t.Fatalf("approverUserOutput nil-user = %+v", nilUser)
	}
	approved := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	full := approverUserOutput(&gl.MergeRequestApproverUser{
		User: &gl.BasicUser{Name: "Bob"}, ApprovedAt: &approved,
	})
	if full == nil || full.User == nil || full.User.Name != "Bob" || full.ApprovedAt != "2026-03-01T12:00:00Z" {
		t.Fatalf("approverUserOutput full = %+v", full)
	}
}

// TestApproverUserOutputs_EmptyAndNilElements verifies approverUserOutputs returns
// nil for an empty slice and skips nil elements.
func TestApproverUserOutputs_EmptyAndNilElements(t *testing.T) {
	if got := approverUserOutputs(nil); got != nil {
		t.Errorf("approverUserOutputs(nil) = %v, want nil", got)
	}
	out := approverUserOutputs([]*gl.MergeRequestApproverUser{nil, {User: &gl.BasicUser{Name: "X"}}})
	if len(out) != 1 || out[0].User == nil || out[0].User.Name != "X" {
		t.Fatalf("approverUserOutputs skip-nil = %+v", out)
	}
}

// The two approver-group converter tests stood here. Their subject is gone
// along with the field that reached it: GitLab answers approver_groups only at
// the deprecated POST this package does not call.

// TestGroupOutput_NilAndFull verifies groupOutput maps the documented reference
// subset fields and returns nil for a nil input. created_at is intentionally not
// projected per doc/api/merge_request_approvals.md, so supplying it on the SDK
// input must not surface a CreatedAt field on the output.
func TestGroupOutput_NilAndFull(t *testing.T) {
	if got := groupOutput(nil); got != nil {
		t.Errorf("groupOutput(nil) = %v, want nil", got)
	}
	created := time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC)
	out := groupOutput(&gl.Group{
		ID: 9, Name: "Eng", Path: "eng", FullPath: "org/eng", FullName: "Engineering",
		Description: "team", Visibility: gl.PrivateVisibility, WebURL: "https://w",
		AvatarURL: "https://a", ParentID: 2, RequestAccessEnabled: true, LFSEnabled: true,
		CreatedAt: &created,
	})
	if out == nil || out.ID != 9 || out.Name != "Eng" || out.Path != "eng" || out.FullPath != "org/eng" ||
		out.FullName != "Engineering" || out.Description != "team" || out.Visibility != "private" ||
		out.WebURL != "https://w" || out.AvatarURL != "https://a" || out.ParentID != 2 ||
		!out.RequestAccessEnabled || !out.LFSEnabled {
		t.Fatalf("groupOutput full = %+v", out)
	}
}

// TestGroupOutput_EachFlagOnItsOwn verifies the two booleans are read from the
// SDK field of the same name.
//
// A fixture setting both to true cannot tell them apart, and neither gate can:
// swapping the two assignments is straight-line code with no branch to flip.
// Driving one flag at a time and comparing the whole struct distinguishes
// them, and is also what GitLab really answers for a group that enables one.
func TestGroupOutput_EachFlagOnItsOwn(t *testing.T) {
	cases := []struct {
		name string
		in   gl.Group
		want GroupOutput
	}{
		{"neither", gl.Group{ID: 1}, GroupOutput{ID: 1}},
		{
			"request access only",
			gl.Group{ID: 1, RequestAccessEnabled: true},
			GroupOutput{ID: 1, RequestAccessEnabled: true},
		},
		{
			"lfs only",
			gl.Group{ID: 1, LFSEnabled: true},
			GroupOutput{ID: 1, LFSEnabled: true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := groupOutput(&tc.in)
			if got == nil || *got != tc.want {
				t.Errorf("groupOutput(%+v) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}
}

// TestGroupOutputs_EmptyAndNilElements verifies groupOutputs returns nil for an
// empty slice and skips nil elements.
func TestGroupOutputs_EmptyAndNilElements(t *testing.T) {
	if got := groupOutputs(nil); got != nil {
		t.Errorf("groupOutputs(nil) = %v, want nil", got)
	}
	out := groupOutputs([]*gl.Group{nil, {Name: "Kept"}})
	if len(out) != 1 || out[0].Name != "Kept" {
		t.Fatalf("groupOutputs skip-nil = %+v", out)
	}
}

// TestRuleToOutput_WithSourceRule verifies RuleToOutput surfaces the source
// rule as the one key API::Entities::MergeRequestApprovalRule::SourceRule
// renders, and none of the project rule's other fields: GitLab sends only
// approvals_required under source_rule, so the rest would publish empty.
func TestRuleToOutput_WithSourceRule(t *testing.T) {
	out := RuleToOutput(&gl.MergeRequestApprovalRule{
		ID:   1,
		Name: "Rule",
		SourceRule: &gl.ProjectApprovalRule{
			ID: 99, Name: "Source", ApprovalsRequired: 3,
		},
	})
	if out.SourceRule == nil || *out.SourceRule != (SettingSourceRuleOutput{ApprovalsRequired: 3}) {
		t.Fatalf("RuleToOutput SourceRule = %+v, want approvals_required 3 alone", out.SourceRule)
	}
}

// TestRuleToOutput_NilSourceRule verifies RuleToOutput leaves source_rule nil
// when the SDK rule has no source rule.
func TestRuleToOutput_NilSourceRule(t *testing.T) {
	out := RuleToOutput(&gl.MergeRequestApprovalRule{ID: 1, Name: "Rule"})
	if out.SourceRule != nil {
		t.Errorf("RuleToOutput SourceRule = %v, want nil", out.SourceRule)
	}
}

// TestConfigToOutput_TakesTheFourFieldsTheGETAnswersWith verifies the converter
// against the endpoint rather than against the SDK type.
//
// Its predecessor asserted the opposite, field by field: that configToOutput
// surfaced every member of gl.MergeRequestApprovals. That is what held the
// first defect in place. The SDK's fields are values, so they read zero on a
// Community Edition answer that never sent them, and a test demanding SDK
// fidelity demands that those zeros be published. The twenty keys an
// Enterprise Edition answer adds come from the captured answer instead, with
// their presence, so filling every SDK field here with no captured state and
// asserting only four come out is the shape that catches a converter reading
// them off the SDK again.
func TestConfigToOutput_TakesTheFourFieldsTheGETAnswersWith(t *testing.T) {
	created := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	updated := time.Date(2026, 1, 2, 8, 0, 0, 0, time.UTC)
	c := gl.MergeRequestApprovals{
		ID: 1, IID: 10, ProjectID: 42, Title: "MR", Description: "desc", State: "opened",
		CreatedAt: &created, UpdatedAt: &updated, MergeStatus: "can_be_merged",
		Approved: true, ApprovalsRequired: 2, ApprovalsLeft: 1, ApprovalsBeforeMerge: 2,
		RequirePasswordToApprove: true, HasApprovalRules: true, UserHasApproved: true,
		UserCanApprove: true, MergeRequestApproversAvailable: true,
		MultipleApprovalRulesAvailable: true,
		ApprovedBy:                     []*gl.MergeRequestApproverUser{{User: &gl.BasicUser{Name: "Alice"}}},
		SuggestedApprovers:             []*gl.BasicUser{{Name: "Bob"}},
		Approvers:                      []*gl.MergeRequestApproverUser{{User: &gl.BasicUser{Name: "Eve"}}},
		ApproverGroups:                 []*gl.MergeRequestApproverGroup{{Group: gl.MergeRequestApproverNestedGroup{Name: "Sec"}}},
		ApprovalRulesLeft: []*gl.MergeRequestApprovalRule{
			nil,
			{ID: 5, Name: "Left Rule", ApprovalsRequired: 1},
		},
	}

	out := configToOutput(&c, EnterpriseApprovalState{})

	if !out.Approved || !out.UserHasApproved || !out.UserCanApprove {
		t.Errorf("configToOutput scalars = %+v, want the three booleans the GET answers with", out)
	}
	if len(out.ApprovedBy) != 1 || out.ApprovedBy[0].User == nil || out.ApprovedBy[0].User.Name != "Alice" {
		t.Errorf("ApprovedBy = %+v, want the one approver", out.ApprovedBy)
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal the output: %v", err)
	}
	var keys map[string]json.RawMessage
	if unmarshalErr := json.Unmarshal(encoded, &keys); unmarshalErr != nil {
		t.Fatalf("read the output back: %v", unmarshalErr)
	}
	if len(keys) != 4 {
		t.Errorf("published %d keys (%v), want exactly approved, user_has_approved, user_can_approve and approved_by", len(keys), keys)
	}
}
