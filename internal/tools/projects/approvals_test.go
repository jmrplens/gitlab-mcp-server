// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// approvals_test.go contains unit tests for project approval configuration
// and approval rule operations.
package projects

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Test paths for approval operations.
const (
	pathProject42Approvals      = "/api/v4/projects/42/approvals"
	pathProject42ApprovalRules  = "/api/v4/projects/42/approval_rules"
	pathProject42ApprovalRule10 = "/api/v4/projects/42/approval_rules/10"

	approvalConfigJSON = `{
		"approvals_before_merge":2,
		"reset_approvals_on_push":true,
		"disable_overriding_approvers_per_merge_request":false,
		"merge_requests_author_approval":false,
		"merge_requests_disable_committers_approval":true,
		"require_password_to_approve":false,
		"selective_code_owner_removals":true
	}`

	approvalRuleJSON = `{
		"id":10,
		"name":"Security Review",
		"rule_type":"regular",
		"approvals_required":2,
		"contains_hidden_groups":false,
		"applies_to_all_protected_branches":true,
		"eligible_approvers":[{"username":"alice"}],
		"users":[{"username":"bob"}],
		"groups":[{"name":"security-team"}]
	}`
)

// TestGetApprovalConfig_Success verifies GetApprovalConfig returns the project's approval configuration when the GitLab API returns HTTP 200, asserting key fields like ApprovalsBeforeMerge and SelectiveCodeOwnerRemovals.
func TestGetApprovalConfig_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProject42Approvals {
			testutil.RespondJSON(w, http.StatusOK, approvalConfigJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := GetApprovalConfig(context.Background(), client, GetApprovalConfigInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ApprovalsBeforeMerge != 2 {
		t.Errorf("ApprovalsBeforeMerge = %d, want 2", out.ApprovalsBeforeMerge)
	}
	if !out.ResetApprovalsOnPush {
		t.Error("ResetApprovalsOnPush = false, want true")
	}
	if !out.MergeRequestsDisableCommittersApproval {
		t.Error("MergeRequestsDisableCommittersApproval = false, want true")
	}
	if !out.SelectiveCodeOwnerRemovals {
		t.Error("SelectiveCodeOwnerRemovals = false, want true")
	}
}

// TestGetApprovalConfig_EmptyProjectID verifies GetApprovalConfig returns an error when ProjectID is empty.
func TestGetApprovalConfig_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetApprovalConfig(context.Background(), client, GetApprovalConfigInput{})
	if err == nil {
		t.Fatal(errEmptyProjID)
	}
}

// TestGetApprovalConfig_APIError verifies GetApprovalConfig returns an error when the GitLab API responds with HTTP 400.
func TestGetApprovalConfig_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := GetApprovalConfig(context.Background(), client, GetApprovalConfigInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetApprovalConfig_ContextCancelled verifies GetApprovalConfig returns an error when the request context is already cancelled.
func TestGetApprovalConfig_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := GetApprovalConfig(ctx, client, GetApprovalConfigInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpectedCtxErr)
	}
}

// TestChangeApprovalConfig_Success verifies ChangeApprovalConfig updates approval settings via POST and returns the resulting configuration on HTTP 200.
func TestChangeApprovalConfig_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathProject42Approvals {
			testutil.RespondJSON(w, http.StatusOK, approvalConfigJSON)
			return
		}
		http.NotFound(w, r)
	}))
	approvals := int64(2)
	out, err := ChangeApprovalConfig(context.Background(), client, ChangeApprovalConfigInput{
		ProjectID: "42", ApprovalsBeforeMerge: &approvals,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ApprovalsBeforeMerge != 2 {
		t.Errorf("ApprovalsBeforeMerge = %d, want 2", out.ApprovalsBeforeMerge)
	}
}

// TestChangeApprovalConfig_EmptyProjectID verifies ChangeApprovalConfig returns an error when ProjectID is empty.
func TestChangeApprovalConfig_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := ChangeApprovalConfig(context.Background(), client, ChangeApprovalConfigInput{})
	if err == nil {
		t.Fatal(errEmptyProjID)
	}
}

// TestChangeApprovalConfig_APIError verifies ChangeApprovalConfig returns an error when the GitLab API responds with HTTP 400.
func TestChangeApprovalConfig_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := ChangeApprovalConfig(context.Background(), client, ChangeApprovalConfigInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestListApprovalRules_Success verifies ListApprovalRules returns the project's approval rules from HTTP 200, asserting rule ID, name, and required approvals.
func TestListApprovalRules_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProject42ApprovalRules {
			testutil.RespondJSON(w, http.StatusOK, `[`+approvalRuleJSON+`]`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := ListApprovalRules(context.Background(), client, ListApprovalRulesInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if len(out.Rules) != 1 {
		t.Fatalf("len(Rules) = %d, want 1", len(out.Rules))
	}
	if out.Rules[0].ID != 10 {
		t.Errorf("Rules[0].ID = %d, want 10", out.Rules[0].ID)
	}
	if out.Rules[0].Name != "Security Review" {
		t.Errorf("Rules[0].Name = %q, want %q", out.Rules[0].Name, "Security Review")
	}
	if out.Rules[0].ApprovalsRequired != 2 {
		t.Errorf("Rules[0].ApprovalsRequired = %d, want 2", out.Rules[0].ApprovalsRequired)
	}
}

// TestListApprovalRules_EmptyProjectID verifies ListApprovalRules returns an error when ProjectID is empty.
func TestListApprovalRules_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := ListApprovalRules(context.Background(), client, ListApprovalRulesInput{})
	if err == nil {
		t.Fatal(errEmptyProjID)
	}
}

// TestListApprovalRules_APIError verifies ListApprovalRules returns an error when the GitLab API responds with HTTP 400.
func TestListApprovalRules_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := ListApprovalRules(context.Background(), client, ListApprovalRulesInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestGetApprovalRule_Success verifies GetApprovalRule fetches a single approval rule by ID and asserts its name and AppliesToAllProtectedBranches flag.
func TestGetApprovalRule_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProject42ApprovalRule10 {
			testutil.RespondJSON(w, http.StatusOK, approvalRuleJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := GetApprovalRule(context.Background(), client, GetApprovalRuleInput{
		ProjectID: "42", RuleID: 10,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 10 {
		t.Errorf("ID = %d, want 10", out.ID)
	}
	if out.Name != "Security Review" {
		t.Errorf("Name = %q, want %q", out.Name, "Security Review")
	}
	if !out.AppliesToAllProtectedBranches {
		t.Error("AppliesToAllProtectedBranches = false, want true")
	}
}

// TestGetApprovalRule_EmptyProjectID verifies GetApprovalRule returns an error when ProjectID is empty.
func TestGetApprovalRule_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetApprovalRule(context.Background(), client, GetApprovalRuleInput{RuleID: 10})
	if err == nil {
		t.Fatal(errEmptyProjID)
	}
}

// TestGetApprovalRule_EmptyRuleID verifies GetApprovalRule returns an error when RuleID is zero.
func TestGetApprovalRule_EmptyRuleID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := GetApprovalRule(context.Background(), client, GetApprovalRuleInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error for empty rule_id, got nil")
	}
}

// TestGetApprovalRule_APIError verifies GetApprovalRule returns an error when the GitLab API responds with HTTP 400.
func TestGetApprovalRule_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := GetApprovalRule(context.Background(), client, GetApprovalRuleInput{
		ProjectID: "42", RuleID: 10,
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCreateApprovalRule_Success verifies CreateApprovalRule issues POST to the approval rules endpoint and returns the created rule on HTTP 201.
func TestCreateApprovalRule_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == pathProject42ApprovalRules {
			testutil.RespondJSON(w, http.StatusCreated, approvalRuleJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := CreateApprovalRule(context.Background(), client, CreateApprovalRuleInput{
		ProjectID: "42", Name: "Security Review", ApprovalsRequired: 2,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 10 {
		t.Errorf("ID = %d, want 10", out.ID)
	}
	if out.Name != "Security Review" {
		t.Errorf("Name = %q, want %q", out.Name, "Security Review")
	}
}

// TestCreateApprovalRule_EmptyProjectID verifies CreateApprovalRule returns an error when ProjectID is empty.
func TestCreateApprovalRule_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := CreateApprovalRule(context.Background(), client, CreateApprovalRuleInput{Name: "rule"})
	if err == nil {
		t.Fatal(errEmptyProjID)
	}
}

// TestCreateApprovalRule_EmptyName verifies CreateApprovalRule returns an error when Name is empty.
func TestCreateApprovalRule_EmptyName(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := CreateApprovalRule(context.Background(), client, CreateApprovalRuleInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error for empty name, got nil")
	}
}

// TestCreateApprovalRule_APIError verifies CreateApprovalRule returns an error when the GitLab API responds with HTTP 400.
func TestCreateApprovalRule_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := CreateApprovalRule(context.Background(), client, CreateApprovalRuleInput{
		ProjectID: "42", Name: "rule", ApprovalsRequired: 1,
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestCreateApprovalRule_ContextCancelled verifies CreateApprovalRule returns an error when the request context is already cancelled.
func TestCreateApprovalRule_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	ctx := testutil.CancelledCtx(t)
	_, err := CreateApprovalRule(ctx, client, CreateApprovalRuleInput{
		ProjectID: "42", Name: "rule", ApprovalsRequired: 1,
	})
	if err == nil {
		t.Fatal(errExpectedCtxErr)
	}
}

// TestUpdateApprovalRule_Success verifies UpdateApprovalRule issues PUT to the rule endpoint and returns the updated rule on HTTP 200.
func TestUpdateApprovalRule_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == pathProject42ApprovalRule10 {
			testutil.RespondJSON(w, http.StatusOK, approvalRuleJSON)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := UpdateApprovalRule(context.Background(), client, UpdateApprovalRuleInput{
		ProjectID: "42", RuleID: 10, Name: "Security Review",
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if out.ID != 10 {
		t.Errorf("ID = %d, want 10", out.ID)
	}
}

// TestUpdateApprovalRule_EmptyProjectID verifies UpdateApprovalRule returns an error when ProjectID is empty.
func TestUpdateApprovalRule_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := UpdateApprovalRule(context.Background(), client, UpdateApprovalRuleInput{RuleID: 10})
	if err == nil {
		t.Fatal(errEmptyProjID)
	}
}

// TestUpdateApprovalRule_EmptyRuleID verifies UpdateApprovalRule returns an error when RuleID is zero.
func TestUpdateApprovalRule_EmptyRuleID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	_, err := UpdateApprovalRule(context.Background(), client, UpdateApprovalRuleInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error for empty rule_id, got nil")
	}
}

// TestUpdateApprovalRule_APIError verifies UpdateApprovalRule returns an error when the GitLab API responds with HTTP 400.
func TestUpdateApprovalRule_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	_, err := UpdateApprovalRule(context.Background(), client, UpdateApprovalRuleInput{
		ProjectID: "42", RuleID: 10,
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestDeleteApprovalRule_Success verifies DeleteApprovalRule issues DELETE to the rule endpoint and succeeds on HTTP 204.
func TestDeleteApprovalRule_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == pathProject42ApprovalRule10 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	err := DeleteApprovalRule(context.Background(), client, DeleteApprovalRuleInput{
		ProjectID: "42", RuleID: 10,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestDeleteApprovalRule_EmptyProjectID verifies DeleteApprovalRule returns an error when ProjectID is empty.
func TestDeleteApprovalRule_EmptyProjectID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	err := DeleteApprovalRule(context.Background(), client, DeleteApprovalRuleInput{RuleID: 10})
	if err == nil {
		t.Fatal(errEmptyProjID)
	}
}

// TestDeleteApprovalRule_EmptyRuleID verifies DeleteApprovalRule returns an error when RuleID is zero.
func TestDeleteApprovalRule_EmptyRuleID(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	err := DeleteApprovalRule(context.Background(), client, DeleteApprovalRuleInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error for empty rule_id, got nil")
	}
}

// TestDeleteApprovalRule_APIError verifies DeleteApprovalRule returns an error when the GitLab API responds with HTTP 400.
func TestDeleteApprovalRule_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	err := DeleteApprovalRule(context.Background(), client, DeleteApprovalRuleInput{
		ProjectID: "42", RuleID: 10,
	})
	if err == nil {
		t.Fatal(errExpectedAPI)
	}
}

// TestFormatApprovalConfigMarkdown_NonEmpty verifies the whole approval
// configuration card, every setting a flag rendered as its glyph.
func TestFormatApprovalConfigMarkdown_NonEmpty(t *testing.T) {
	md := FormatApprovalConfigMarkdown(ApprovalConfigOutput{
		ApprovalsBeforeMerge: 2, ResetApprovalsOnPush: true,
	})
	want := "## Approval Configuration\n\n" +
		"- **Approvals before merge**: 2\n" +
		"- **Reset approvals on push**: ✅\n" +
		"- **Disable overriding approvers per MR**: ❌\n" +
		"- **Author self-approval**: ❌\n" +
		"- **Disable committers approval**: ❌\n" +
		"- **Require reauthentication to approve**: ❌\n" +
		"- **Selective code owner removals**: ❌\n\n" +
		"---\n💡 **Next steps:**\n" +
		"- Use action 'project.approval_config_change' to modify these settings\n" +
		"- Use action 'project.approval_rule_list' to see the approval rules\n"
	if md != want {
		t.Errorf("FormatApprovalConfigMarkdown()\n got: %q\nwant: %q", md, want)
	}
}

// TestFormatApprovalRuleMarkdown_NonEmpty verifies the whole approval rule
// card: the rule GitLab sent no type, users or groups for writes none of those
// rows.
func TestFormatApprovalRuleMarkdown_NonEmpty(t *testing.T) {
	md := FormatApprovalRuleMarkdown(ApprovalRuleOutput{
		ID: 10, Name: "Security Review", ApprovalsRequired: 2,
	})
	want := "## Approval Rule: Security Review\n\n" +
		"- **ID**: 10\n" +
		"- **Approvals Required**: 2\n" +
		"- **Applies to all protected branches**: ❌\n" +
		"- **Contains hidden groups**: ❌\n\n" +
		"---\n💡 **Next steps:**\n" +
		"- Use action 'project.approval_rule_update' to modify this rule\n" +
		"- Use action 'project.approval_rule_delete' to remove it\n"
	if md != want {
		t.Errorf("FormatApprovalRuleMarkdown()\n got: %q\nwant: %q", md, want)
	}
}

// TestApprovalRuleHandlers_ReadTheCoverageThresholdOffTheCapture verifies the
// one key client-go's ProjectApprovalRule does not model reaches the output on
// every rule handler, and that an answer whose threshold is not a number is
// an error rather than a rule with the key quietly dropped.
func TestApprovalRuleHandlers_ReadTheCoverageThresholdOffTheCapture(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		body     string
		call     func(context.Context, *testing.T, string) (*float64, error)
		wantFail bool
	}{
		{name: "get", body: `{"id":10,"report_type":"code_coverage","coverage_minimum_threshold":80.5}`, call: getRuleThreshold},
		{name: "list", body: `[{"id":10,"report_type":"code_coverage","coverage_minimum_threshold":80.5}]`, call: listRuleThreshold},
		{name: "get with a threshold that is not a number", body: `{"id":10,"coverage_minimum_threshold":"high"}`, call: getRuleThreshold, wantFail: true},
		{name: "list with a threshold that is not a number", body: `[{"id":10,"coverage_minimum_threshold":"high"}]`, call: listRuleThreshold, wantFail: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := testCase.call(t.Context(), t, testCase.body)
			if testCase.wantFail {
				if err == nil {
					t.Error("handler succeeded on a threshold its extra cannot hold")
				}
				return
			}
			if err != nil || got == nil || *got != 80.5 {
				t.Errorf("threshold = %v, %v; want 80.5", got, err)
			}
		})
	}
}

// getRuleThreshold serves body as the answer to a single approval rule and
// returns the threshold the handler read.
func getRuleThreshold(ctx context.Context, t *testing.T, body string) (*float64, error) {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	out, err := GetApprovalRule(ctx, client, GetApprovalRuleInput{ProjectID: "42", RuleID: 10})
	return out.CoverageMinimumThreshold, err
}

// listRuleThreshold serves body as a page of approval rules and returns the
// first row's threshold.
func listRuleThreshold(ctx context.Context, t *testing.T, body string) (*float64, error) {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, body)
	}))
	out, err := ListApprovalRules(ctx, client, ListApprovalRulesInput{ProjectID: "42"})
	if err != nil || len(out.Rules) == 0 {
		return nil, err
	}
	return out.Rules[0].CoverageMinimumThreshold, nil
}

// TestListApprovalRules_SendsNoOrdering holds a rule listing to a query with
// no order_by or sort, which GET /projects/:id/approval_rules does not declare
// (issue 1670).
func TestListApprovalRules_SendsNoOrdering(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestPath(t, r, pathProject42ApprovalRules)
		testutil.AssertQueryParam(t, r, "order_by", "")
		testutil.AssertQueryParam(t, r, "sort", "")
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	}))
	if _, err := ListApprovalRules(t.Context(), client, ListApprovalRulesInput{ProjectID: "42"}); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
}

// TestCreateApprovalRule_SendsExactlyWhatTheCallerSet holds the create body
// to the caller's own settings, both when only the required ones are given
// and when every optional one is: an optional list that is not set must not
// reach GitLab as null, and one that is must reach it with its members.
func TestCreateApprovalRule_SendsExactlyWhatTheCallerSet(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		input CreateApprovalRuleInput
		want  string
	}{
		{
			name:  "required only",
			input: CreateApprovalRuleInput{ProjectID: "42", Name: "review", ApprovalsRequired: 2},
			want:  `{"name":"review","approvals_required":2}`,
		},
		{
			name: "every setting",
			input: CreateApprovalRuleInput{
				ProjectID: "42", Name: "review", ApprovalsRequired: 2,
				RuleType: "regular", ReportType: "code_coverage",
				UserIDs: []int64{11, 12}, GroupIDs: []int64{21}, ProtectedBranchIDs: []int64{31},
				Usernames: []string{"alice"}, AppliesToAllProtectedBranches: new(false),
			},
			want: `{"name":"review","approvals_required":2,"rule_type":"regular","report_type":"code_coverage",` +
				`"user_ids":[11,12],"group_ids":[21],"protected_branch_ids":[31],"usernames":["alice"],"applies_to_all_protected_branches":false}`,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			client := bodyAssertingClient(t, http.MethodPost, pathProject42ApprovalRules, testCase.want, http.StatusCreated, approvalRuleJSON)
			if _, err := CreateApprovalRule(t.Context(), client, testCase.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestUpdateApprovalRule_SendsExactlyWhatTheCallerSet holds the update body
// to the caller's own settings: an update naming only the rule sends an empty
// object, and one naming every setting sends each under its own key.
func TestUpdateApprovalRule_SendsExactlyWhatTheCallerSet(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		input UpdateApprovalRuleInput
		want  string
	}{
		{
			name:  "rule only",
			input: UpdateApprovalRuleInput{ProjectID: "42", RuleID: 10},
			want:  `{}`,
		},
		{
			name: "every setting",
			input: UpdateApprovalRuleInput{
				ProjectID: "42", RuleID: 10, Name: "renamed", ApprovalsRequired: new(int64(3)),
				UserIDs: []int64{11}, GroupIDs: []int64{21, 22}, ProtectedBranchIDs: []int64{31},
				Usernames: []string{"bob"}, AppliesToAllProtectedBranches: new(true),
			},
			want: `{"name":"renamed","approvals_required":3,"user_ids":[11],"group_ids":[21,22],` +
				`"protected_branch_ids":[31],"usernames":["bob"],"applies_to_all_protected_branches":true}`,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			client := bodyAssertingClient(t, http.MethodPut, pathProject42ApprovalRule10, testCase.want, http.StatusOK, approvalRuleJSON)
			if _, err := UpdateApprovalRule(t.Context(), client, testCase.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
		})
	}
}

// TestGetApprovalConfig_EachKeyIsPublishedUnderItsOwnName holds the approval
// configuration to what GitLab sent, its seven flags one at a time and its
// one count beside them.
func TestGetApprovalConfig_EachKeyIsPublishedUnderItsOwnName(t *testing.T) {
	get := func(client *gitlabclient.Client) (any, error) {
		return GetApprovalConfig(t.Context(), client, GetApprovalConfigInput{ProjectID: "42"})
	}
	assertFlagsPublishedOneAtATime(t, []reflect.Type{reflect.TypeFor[gl.ProjectApprovals]()}, nil, nil, oneKeyJSON, get)
	fixture := distinctScalarFixture(reflect.TypeFor[gl.ProjectApprovals]())
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, mustJSON(t, fixture))
	}))
	out, err := get(client)
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	assertPublishedAsSent(t, fixture, out, nil)
}

// TestGetApprovalRule_EachKeyIsPublishedUnderItsOwnName holds one approval
// rule to what GitLab sent: its two flags one at a time, and its scalars
// together, the coverage threshold read off the capture among them.
func TestGetApprovalRule_EachKeyIsPublishedUnderItsOwnName(t *testing.T) {
	get := func(client *gitlabclient.Client) (any, error) {
		return GetApprovalRule(t.Context(), client, GetApprovalRuleInput{ProjectID: "42", RuleID: 10})
	}
	assertFlagsPublishedOneAtATime(t, []reflect.Type{reflect.TypeFor[gl.ProjectApprovalRule]()}, nil, nil, oneKeyJSON, get)
	fixture := distinctScalarFixture(reflect.TypeFor[gl.ProjectApprovalRule](), reflect.TypeFor[toolutil.ProjectApprovalRuleExtra]())
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, mustJSON(t, fixture))
	}))
	out, err := get(client)
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	assertPublishedAsSent(t, fixture, out, nil)
}

// approverGroupHint is the next step an approval rule's Markdown adds for the
// groups it embeds, with the ID it is given as the example.
const approverGroupHint = "- Use action 'group.get' to read one of the approver groups in full, passing its ID as group_id (for example %s)\n"

// TestApprovalRuleMarkdown_ApproverGroups_NameGroupGet verifies the next step
// a project approval rule's card and table add for the approver groups the
// rules embed, whose rows keep only the group's identity: it names group.get
// with the first group that carries an ID, and a rule whose groups carry none
// gets no such step, since there is nothing to pass.
func TestApprovalRuleMarkdown_ApproverGroups_NameGroupGet(t *testing.T) {
	hint := func(id string) string { return strings.Replace(approverGroupHint, "%s", id, 1) }
	cardHints := "\n---\n💡 **Next steps:**\n" +
		"- Use action 'project.approval_rule_update' to modify this rule\n" +
		"- Use action 'project.approval_rule_delete' to remove it\n"
	tableHints := "\n---\n💡 **Next steps:**\n" +
		"- Use action 'project.approval_rule_get' to see one rule in full\n" +
		"- Use action 'project.approval_rule_create' to add a new rule\n"
	t.Run("card", func(t *testing.T) {
		md := FormatApprovalRuleMarkdown(ApprovalRuleOutput{
			ID: 10, Name: "Security", ApprovalsRequired: 1,
			Groups: []*ApprovalGroupOutput{nil, {Name: "unnamed"}, {ID: 31, Name: "sec"}},
		})
		want := "## Approval Rule: Security\n\n" +
			"- **ID**: 10\n" +
			"- **Approvals Required**: 1\n" +
			"- **Applies to all protected branches**: ❌\n" +
			"- **Contains hidden groups**: ❌\n" +
			"- **Groups**: unnamed, sec\n" +
			cardHints + hint("31")
		if md != want {
			t.Errorf("FormatApprovalRuleMarkdown()\n got: %q\nwant: %q", md, want)
		}
	})
	t.Run("table", func(t *testing.T) {
		md := FormatListApprovalRulesMarkdown(ListApprovalRulesOutput{Rules: []ApprovalRuleOutput{
			{ID: 1, Name: "A", ApprovalsRequired: 1},
			{ID: 2, Name: "B", ApprovalsRequired: 1, Groups: []*ApprovalGroupOutput{{ID: 52, Name: "devs"}}},
		}})
		want := "## Approval Rules (2)\n\n" +
			"| ID | Name | Type | Approvals | All Protected | Users | Groups |\n" +
			"| --- | --- | --- | --- | --- | --- | --- |\n" +
			"| 1 | A | - | 1 | ❌ | - | - |\n" +
			"| 2 | B | - | 1 | ❌ | - | devs |\n" +
			tableHints + hint("52")
		if md != want {
			t.Errorf("FormatListApprovalRulesMarkdown()\n got: %q\nwant: %q", md, want)
		}
	})
}

// TestFormatListApprovalRulesMarkdown_NonEmpty verifies the whole rule table,
// with the dash a cell whose value GitLab did not send renders as, and a footer
// that no longer names links the table has none of.
func TestFormatListApprovalRulesMarkdown_NonEmpty(t *testing.T) {
	md := FormatListApprovalRulesMarkdown(ListApprovalRulesOutput{
		Rules: []ApprovalRuleOutput{
			{ID: 10, Name: "Rule A", ApprovalsRequired: 1},
		},
	})
	want := "## Approval Rules (1)\n\n" +
		"| ID | Name | Type | Approvals | All Protected | Users | Groups |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" +
		"| 10 | Rule A | - | 1 | ❌ | - | - |\n\n" +
		"---\n💡 **Next steps:**\n" +
		"- Use action 'project.approval_rule_get' to see one rule in full\n" +
		"- Use action 'project.approval_rule_create' to add a new rule\n"
	if md != want {
		t.Errorf("FormatListApprovalRulesMarkdown()\n got: %q\nwant: %q", md, want)
	}
}

// TestApprovals_EmbeddedUsers_ArePublishedWhole pins that the approvers of a
// project's approval configuration and rules, which GitLab renders with
// UserBasic, carry the public_email and locked client-go's BasicUser does not
// model, on every handler that answers with a configuration, a rule or the
// approval settings, the writes included.
func TestApprovals_EmbeddedUsers_ArePublishedWhole(t *testing.T) {
	user := testutil.EmbeddedUserJSON
	rule := `{"id":1,"name":"r","users":[` + user + `],"eligible_approvers":[` + user + `]}`
	settingRule := `{"id":1,"name":"r","users":[` + user + `],"approvers":[` + user + `]}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects/42/approvals":
			testutil.RespondJSON(w, http.StatusOK, `{"approvers":[{"user":`+user+`}]}`)
		case "/api/v4/projects/42/approval_rules":
			if r.Method == http.MethodGet {
				testutil.RespondJSON(w, http.StatusOK, "["+rule+"]")
				return
			}
			testutil.RespondJSON(w, http.StatusCreated, rule)
		case "/api/v4/projects/42/approval_rules/1":
			testutil.RespondJSON(w, http.StatusOK, rule)
		case "/api/v4/projects/42/approval_settings":
			testutil.RespondJSON(w, http.StatusOK, `{"rules":[`+settingRule+`],"fallback_approvals_required":0}`)
		case "/api/v4/projects/42/approval_settings/rules", "/api/v4/projects/42/approval_settings/rules/1":
			testutil.RespondJSON(w, http.StatusOK, settingRule)
		default:
			http.NotFound(w, r)
		}
	}))
	testutil.AssertEmbeddedUsersWhole(t, []testutil.EmbeddedUserCase{
		{Name: "configuration", Users: 1, Call: func() (any, error) {
			return GetApprovalConfig(t.Context(), client, GetApprovalConfigInput{ProjectID: "42"})
		}},
		{Name: "configuration change", Users: 1, Call: func() (any, error) {
			return ChangeApprovalConfig(t.Context(), client, ChangeApprovalConfigInput{ProjectID: "42", ApprovalsBeforeMerge: new(int64(1))})
		}},
		{Name: "rules", Users: 2, Call: func() (any, error) {
			return ListApprovalRules(t.Context(), client, ListApprovalRulesInput{ProjectID: "42"})
		}},
		{Name: "rule", Users: 2, Call: func() (any, error) {
			return GetApprovalRule(t.Context(), client, GetApprovalRuleInput{ProjectID: "42", RuleID: 1})
		}},
		{Name: "rule create", Users: 2, Call: func() (any, error) {
			return CreateApprovalRule(t.Context(), client, CreateApprovalRuleInput{ProjectID: "42", Name: "r", ApprovalsRequired: 1})
		}},
		{Name: "rule update", Users: 2, Call: func() (any, error) {
			return UpdateApprovalRule(t.Context(), client, UpdateApprovalRuleInput{ProjectID: "42", RuleID: 1, Name: "r"})
		}},
		{Name: "settings", Users: 2, Call: func() (any, error) {
			return GetApprovalSettings(t.Context(), client, ApprovalSettingGetInput{ProjectID: "42"})
		}},
		{Name: "setting rule create", Users: 2, Call: func() (any, error) {
			return CreateApprovalSettingRule(t.Context(), client, ApprovalSettingRuleCreateInput{ProjectID: "42", Name: "r", ApprovalsRequired: 1})
		}},
		{Name: "setting rule update", Users: 2, Call: func() (any, error) {
			return UpdateApprovalSettingRule(t.Context(), client, ApprovalSettingRuleUpdateInput{ProjectID: "42", ApprovalRuleID: 1, Name: "r"})
		}},
	})
}

// TestChangeApprovalConfig_EveryOfferedField_ReachesTheBody sets every setting
// the approval configuration input offers and holds each to the body of
// POST /projects/:id/approvals, which is what R-PARAM reads from the request
// inventory.
func TestChangeApprovalConfig_EveryOfferedField_ReachesTheBody(t *testing.T) {
	var sent sentKeysRecorder
	input := ChangeApprovalConfigInput{ProjectID: "42"}
	fillOffered(&input, nil, "project_id")
	if _, err := ChangeApprovalConfig(t.Context(), recordingClient(t, &sent, approvalConfigJSON), input); err != nil {
		t.Fatalf("ChangeApprovalConfig() error: %v", err)
	}
	sent.assertSent(t, offeredKeys(reflect.TypeFor[ChangeApprovalConfigInput](), "project_id"), nil)
}

// TestGetApprovalRule_ProtectedBranchInherited_IsReadFromTheCapture verifies
// that the inherited flag of each protected branch a rule names, which
// gl.ProtectedBranch does not model, is read off the captured answer and
// lands on the branch with the same ID, and that a branch GitLab sent no flag
// for keeps it unset.
func TestGetApprovalRule_ProtectedBranchInherited_IsReadFromTheCapture(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == pathProject42ApprovalRule10 {
			testutil.RespondJSON(w, http.StatusOK, `{"id":10,"name":"Security Review","rule_type":"regular","approvals_required":2,`+
				`"protected_branches":[{"id":31,"name":"main","inherited":true,"allow_force_push":true},{"id":32,"name":"release"}]}`)
			return
		}
		http.NotFound(w, r)
	}))
	out, err := GetApprovalRule(t.Context(), client, GetApprovalRuleInput{ProjectID: "42", RuleID: 10})
	if err != nil {
		t.Fatalf("GetApprovalRule() error: %v", err)
	}
	if len(out.ProtectedBranches) != 2 {
		t.Fatalf("ProtectedBranches = %d entries, want 2", len(out.ProtectedBranches))
	}
	if got := out.ProtectedBranches[0]; got.Inherited == nil || !*got.Inherited || !got.AllowForcePush {
		t.Errorf("main = %+v, want inherited true and force push allowed", got)
	}
	if got := out.ProtectedBranches[1]; got.Inherited != nil {
		t.Errorf("release.Inherited = %v, want nil when GitLab sent no flag", *got.Inherited)
	}
}
