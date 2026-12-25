// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// approval_rule_counts_test.go tests the approvals a merge request create and
// update ask for with approval_rules_attributes.
package mergerequests

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestCreateAndUpdate_ApprovalRuleCounts_ReachTheBody holds the entries of
// approval_rules_attributes to what GitLab reads: the count alone on a create,
// 0 included, and on an update the rule's ID beside it when the caller named
// one. The update carries a title beside them, since GitLab refuses one that
// sends nothing but the approvals.
func TestCreateAndUpdate_ApprovalRuleCounts_ReachTheBody(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		assertBodyKeys(t, createBody(t, CreateInput{ApprovalRulesAttributes: []NewApprovalRuleCount{{ApprovalsRequired: new(int64(0))}}}),
			withRequired(createRequired, map[string]string{"approval_rules_attributes": `[{"approvals_required":0}]`}))
	})
	t.Run("update", func(t *testing.T) {
		assertBodyKeys(t, updateBody(t, UpdateInput{Title: "t", ApprovalRulesAttributes: []ApprovalRuleCount{
			{ID: new(int64(5)), ApprovalsRequired: new(int64(2))}, {ApprovalsRequired: new(int64(1))},
		}}), map[string]string{"title": `"t"`, "approval_rules_attributes": `[{"approvals_required":2,"id":5},{"approvals_required":1}]`})
	})
}

// TestUpdate_ApprovalsAlone_AreRefusedBeforeAnyRequest holds an update whose
// only change is the approvals it asks for to a refusal that names them and
// says what to send. GitLab's at-least-one-of list for the route leaves both
// params out, so it answers such a body 400, and lock_version, which it
// leaves out as well, does not save one.
func TestUpdate_ApprovalsAlone_AreRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	rules := []ApprovalRuleCount{{ID: new(int64(5)), ApprovalsRequired: new(int64(2))}}
	tests := []struct {
		name  string
		input UpdateInput
		names string
	}{
		{"approval_rules_attributes", UpdateInput{ApprovalRulesAttributes: rules}, "nothing but approval_rules_attributes:"},
		{"an empty approval_rules_attributes", UpdateInput{ApprovalRulesAttributes: []ApprovalRuleCount{}}, "nothing but approval_rules_attributes:"},
		{"approvals_before_merge", UpdateInput{ApprovalsBeforeMerge: new(int64(0))}, "nothing but approvals_before_merge:"},
		{"both", UpdateInput{ApprovalsBeforeMerge: new(int64(1)), ApprovalRulesAttributes: rules}, "nothing but approvals_before_merge and approval_rules_attributes:"},
		{"with lock_version", UpdateInput{ApprovalRulesAttributes: rules, LockVersion: new(int64(3))}, "lock_version does not count"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.input.ProjectID, tt.input.MRIID = testProjectID, 1
			_, err := Update(t.Context(), client, tt.input)
			if err == nil {
				t.Fatal("the update was accepted, want it refused")
			}
			for _, want := range []string{"mrUpdate:", tt.names, "merge_request.approval_rule_update", "title"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to say %q", err, want)
				}
			}
		})
	}
}

// TestUpdate_ApprovalsBesideAField_AreSent verifies that one field GitLab
// counts is enough for the approvals to go out with it, the null that removes
// a merge schedule included, which leaves client-go's options empty.
func TestUpdate_ApprovalsBesideAField_AreSent(t *testing.T) {
	tests := []struct {
		name  string
		input UpdateInput
		want  map[string]string
	}{
		{"a title", UpdateInput{Title: "t"}, map[string]string{"title": `"t"`, "approvals_before_merge": "0"}},
		{"a removed merge schedule", UpdateInput{MergeAfter: new("")}, map[string]string{"merge_after": "null", "approvals_before_merge": "0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.input.ApprovalsBeforeMerge = new(int64(0))
			assertBodyKeys(t, updateBody(t, tt.input), tt.want)
		})
	}
}

// TestCreateAndUpdate_ApprovalRuleCountsGitLabCannotApply_AreRefused holds the
// entries GitLab answers with an error, or with a rule nobody asked for, to a
// refusal that names the entry and says what to send, with nothing sent.
func TestCreateAndUpdate_ApprovalRuleCountsGitLabCannotApply_AreRefused(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	create := func(rules ...NewApprovalRuleCount) error {
		_, err := Create(t.Context(), client, CreateInput{
			ProjectID: testProjectID, SourceBranch: testBranchFeat, TargetBranch: testBranchMain, Title: "t",
			ApprovalRulesAttributes: rules,
		})
		return err
	}
	update := func(rules ...ApprovalRuleCount) error {
		_, err := Update(t.Context(), client, UpdateInput{ProjectID: testProjectID, MRIID: 1, ApprovalRulesAttributes: rules})
		return err
	}
	one := new(int64(1))
	tests := []struct {
		name string
		err  error
		want []string
	}{
		{"create with no count", create(NewApprovalRuleCount{}), []string{"mrCreate: approval_rules_attributes[0].approvals_required", "0 to 100"}},
		{"create with a count over the most", create(NewApprovalRuleCount{ApprovalsRequired: new(int64(101))}), []string{"0 to 100", "101"}},
		{
			"create with two entries", create(NewApprovalRuleCount{ApprovalsRequired: one}, NewApprovalRuleCount{ApprovalsRequired: one}),
			[]string{"approval_rules_attributes takes one entry without an id", "merge_request.approval_rule_create"},
		},
		{"update with a count below zero", update(ApprovalRuleCount{ID: one, ApprovalsRequired: new(int64(-1))}), []string{"mrUpdate: approval_rules_attributes[0].approvals_required", "-1"}},
		{
			"update with an ID that is none", update(ApprovalRuleCount{ID: one, ApprovalsRequired: one}, ApprovalRuleCount{ID: new(int64(0)), ApprovalsRequired: one}),
			[]string{"approval_rules_attributes[1].id", "merge_request.approval_rules"},
		},
		{
			"update with two entries without an ID", update(ApprovalRuleCount{ApprovalsRequired: one}, ApprovalRuleCount{ApprovalsRequired: one}),
			[]string{"approval_rules_attributes takes one entry without an id"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err == nil {
				t.Fatal("the call was accepted, want it refused")
			}
			for _, want := range tt.want {
				if !strings.Contains(tt.err.Error(), want) {
					t.Errorf("error = %v, want it to say %q", tt.err, want)
				}
			}
		})
	}
}
