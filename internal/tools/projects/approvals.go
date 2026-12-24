// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projects

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// GetApprovalConfigInput defines parameters for getting approval configuration.
type GetApprovalConfigInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// ApprovalConfigOutput holds project-level approval configuration. It mirrors
// gl.ProjectApprovals 1:1, including the approvers / approver_groups object
// arrays and the deprecated require_password_to_approve scalar.
type ApprovalConfigOutput struct {
	toolutil.HintableOutput
	Approvers                                 []*ApproverUserOutput  `json:"approvers,omitempty"`
	ApproverGroups                            []*ApproverGroupOutput `json:"approver_groups,omitempty"`
	ApprovalsBeforeMerge                      int64                  `json:"approvals_before_merge"`
	ResetApprovalsOnPush                      bool                   `json:"reset_approvals_on_push"`
	DisableOverridingApproversPerMergeRequest bool                   `json:"disable_overriding_approvers_per_merge_request"`
	MergeRequestsAuthorApproval               bool                   `json:"merge_requests_author_approval"`
	MergeRequestsDisableCommittersApproval    bool                   `json:"merge_requests_disable_committers_approval"`
	RequireReauthenticationToApprove          bool                   `json:"require_reauthentication_to_approve"`
	SelectiveCodeOwnerRemovals                bool                   `json:"selective_code_owner_removals"`
	RequirePasswordToApprove                  bool                   `json:"require_password_to_approve"`
}

func approvalConfigToOutput(a *gl.ProjectApprovals) ApprovalConfigOutput {
	return ApprovalConfigOutput{
		Approvers:            approverUsersOutput(a.Approvers),
		ApproverGroups:       approverGroupsOutput(a.ApproverGroups),
		ApprovalsBeforeMerge: a.ApprovalsBeforeMerge, //nolint:staticcheck // Deprecated field still present in API response.
		ResetApprovalsOnPush: a.ResetApprovalsOnPush,
		DisableOverridingApproversPerMergeRequest: a.DisableOverridingApproversPerMergeRequest,
		MergeRequestsAuthorApproval:               a.MergeRequestsAuthorApproval,
		MergeRequestsDisableCommittersApproval:    a.MergeRequestsDisableCommittersApproval,
		RequireReauthenticationToApprove:          a.RequireReauthenticationToApprove,
		SelectiveCodeOwnerRemovals:                a.SelectiveCodeOwnerRemovals,
		RequirePasswordToApprove:                  a.RequirePasswordToApprove, //nolint:staticcheck // 1:1 SDK parity; deprecated, surfaced additively.
	}
}

// GetApprovalConfig retrieves the project-level approval configuration.
func GetApprovalConfig(ctx context.Context, client *gitlabclient.Client, input GetApprovalConfigInput) (ApprovalConfigOutput, error) {
	if err := ctx.Err(); err != nil {
		return ApprovalConfigOutput{}, err
	}
	if input.ProjectID == "" {
		return ApprovalConfigOutput{}, errors.New("projectGetApprovalConfig: project_id is required")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	approvals, _, err := client.GL().Projects.GetApprovalConfiguration(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		return ApprovalConfigOutput{}, toolutil.WrapErrWithStatusHint("projectGetApprovalConfig", err, http.StatusNotFound,
			"verify project_id with project.list; approval rules are GitLab Premium/Ultimate; requires Reporter role minimum")
	}
	return capturedApprovalConfig(approvals, captured), nil
}

// ChangeApprovalConfigInput defines parameters for changing approval configuration.
type ChangeApprovalConfigInput struct {
	ProjectID                                 toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ApprovalsBeforeMerge                      *int64               `json:"approvals_before_merge,omitempty" jsonschema:"Number of approvals required before merge"`
	ResetApprovalsOnPush                      *bool                `json:"reset_approvals_on_push,omitempty" jsonschema:"Reset approvals when new commits are pushed"`
	DisableOverridingApproversPerMergeRequest *bool                `json:"disable_overriding_approvers_per_merge_request,omitempty" jsonschema:"Prevent overriding approvers per MR"`
	MergeRequestsAuthorApproval               *bool                `json:"merge_requests_author_approval,omitempty" jsonschema:"Allow MR author to approve their own MR"`
	MergeRequestsDisableCommittersApproval    *bool                `json:"merge_requests_disable_committers_approval,omitempty" jsonschema:"Prevent MR committers from approving"`
	RequireReauthenticationToApprove          *bool                `json:"require_reauthentication_to_approve,omitempty" jsonschema:"Require reauthentication to approve"`
	SelectiveCodeOwnerRemovals                *bool                `json:"selective_code_owner_removals,omitempty" jsonschema:"Only remove code owner approvals when relevant files change"`
	RequirePasswordToApprove                  *bool                `json:"require_password_to_approve,omitempty" jsonschema:"Require the approver's password to approve (deprecated: use require_reauthentication_to_approve)"`
}

// ChangeApprovalConfig updates the project-level approval configuration.
func ChangeApprovalConfig(ctx context.Context, client *gitlabclient.Client, input ChangeApprovalConfigInput) (ApprovalConfigOutput, error) {
	if err := ctx.Err(); err != nil {
		return ApprovalConfigOutput{}, err
	}
	if input.ProjectID == "" {
		return ApprovalConfigOutput{}, errors.New("projectChangeApprovalConfig: project_id is required")
	}
	opts := &gl.ChangeApprovalConfigurationOptions{
		ApprovalsBeforeMerge:                      input.ApprovalsBeforeMerge, //nolint:staticcheck // deprecated SDK field/API is exposed deliberately: the 1:1 parity policy mirrors the full surface while upstream keeps it
		ResetApprovalsOnPush:                      input.ResetApprovalsOnPush,
		DisableOverridingApproversPerMergeRequest: input.DisableOverridingApproversPerMergeRequest,
		MergeRequestsAuthorApproval:               input.MergeRequestsAuthorApproval,
		MergeRequestsDisableCommittersApproval:    input.MergeRequestsDisableCommittersApproval,
		RequireReauthenticationToApprove:          input.RequireReauthenticationToApprove,
		SelectiveCodeOwnerRemovals:                input.SelectiveCodeOwnerRemovals,
		RequirePasswordToApprove:                  input.RequirePasswordToApprove, //nolint:staticcheck // deprecated SDK field/API is exposed deliberately: the 1:1 parity policy mirrors the full surface while upstream keeps it
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	approvals, _, err := client.GL().Projects.ChangeApprovalConfiguration(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return ApprovalConfigOutput{}, toolutil.WrapErrWithStatusHint("projectChangeApprovalConfig", err, http.StatusForbidden,
			"requires Maintainer role; approvals_before_merge is deprecated. Use approval rules instead; approval features require Premium/Ultimate")
	}
	return capturedApprovalConfig(approvals, captured), nil
}

// capturedApprovalConfig converts an approval configuration and reads the
// approvers' UserBasic keys client-go does not model off the captured answer.
func capturedApprovalConfig(a *gl.ProjectApprovals, captured *gitlabclient.ResponseCapture) ApprovalConfigOutput {
	out := approvalConfigToOutput(a)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out
}

// ListApprovalRulesInput defines parameters for listing project approval rules.
type ListApprovalRulesInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	toolutil.PaginationInput
}

// ApprovalRuleOutput holds a single project approval rule. It mirrors
// gl.ProjectApprovalRule 1:1: eligible_approvers and users are full user
// objects, groups are group objects, and protected_branches surfaces the
// branch identity objects.
type ApprovalRuleOutput struct {
	toolutil.HintableOutput
	ID                            int64                       `json:"id"`
	Name                          string                      `json:"name"`
	RuleType                      string                      `json:"rule_type,omitempty"`
	ReportType                    string                      `json:"report_type,omitempty"`
	ApprovalsRequired             int64                       `json:"approvals_required"`
	EligibleApprovers             []*toolutil.BasicUserOutput `json:"eligible_approvers,omitempty"`
	Users                         []*toolutil.BasicUserOutput `json:"users,omitempty"`
	Groups                        []*ApprovalGroupOutput      `json:"groups,omitempty"`
	ProtectedBranches             []*ProtectedBranchRefOutput `json:"protected_branches,omitempty"`
	ContainsHiddenGroups          bool                        `json:"contains_hidden_groups"`
	AppliesToAllProtectedBranches bool                        `json:"applies_to_all_protected_branches"`
	// CoverageMinimumThreshold is exposed only on a rule whose report_type is
	// code_coverage, and client-go does not model it, so it is read from the
	// captured answer (ADR-0021) and stays nil on every other rule.
	CoverageMinimumThreshold *float64 `json:"coverage_minimum_threshold,omitempty" tier:"premium"`
}

// ListApprovalRulesOutput holds a paginated list of project approval rules.
type ListApprovalRulesOutput struct {
	toolutil.HintableOutput
	Rules      []ApprovalRuleOutput      `json:"rules"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

func approvalRuleToOutput(r *gl.ProjectApprovalRule, extra toolutil.ProjectApprovalRuleExtra) ApprovalRuleOutput {
	return ApprovalRuleOutput{
		ID:                            r.ID,
		Name:                          r.Name,
		RuleType:                      r.RuleType,
		ReportType:                    r.ReportType,
		ApprovalsRequired:             r.ApprovalsRequired,
		EligibleApprovers:             toolutil.NewBasicUserOutputs(r.EligibleApprovers),
		Users:                         toolutil.NewBasicUserOutputs(r.Users),
		Groups:                        approvalGroupsOutput(r.Groups),
		ProtectedBranches:             protectedBranchRefsWithInheritance(r.ProtectedBranches, extra.ProtectedBranches),
		ContainsHiddenGroups:          r.ContainsHiddenGroups,
		AppliesToAllProtectedBranches: r.AppliesToAllProtectedBranches,
		CoverageMinimumThreshold:      extra.CoverageMinimumThreshold,
	}
}

// approvalRuleOutput finishes a handler that answers with one approval rule,
// reading the threshold and the approvers' UserBasic keys client-go does not
// model off the captured answer.
func approvalRuleOutput(op string, r *gl.ProjectApprovalRule, captured *gitlabclient.ResponseCapture) (ApprovalRuleOutput, error) {
	extra, err := toolutil.CapturedProjectApprovalRule(captured)
	if err != nil {
		return ApprovalRuleOutput{}, toolutil.WrapErr(op, err)
	}
	out := approvalRuleToOutput(r, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ListApprovalRules retrieves all project-level approval rules.
func ListApprovalRules(ctx context.Context, client *gitlabclient.Client, input ListApprovalRulesInput) (ListApprovalRulesOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListApprovalRulesOutput{}, err
	}
	if input.ProjectID == "" {
		return ListApprovalRulesOutput{}, errors.New("projectListApprovalRules: project_id is required")
	}
	opts := &gl.GetProjectApprovalRulesListsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	rules, resp, err := client.GL().Projects.GetProjectApprovalRules(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListApprovalRulesOutput{}, toolutil.WrapErrWithStatusHint("projectListApprovalRules", err, http.StatusNotFound,
			"verify project_id with project.list; approval rules require Premium/Ultimate license")
	}
	extras, err := toolutil.CapturedProjectApprovalRules(captured, len(rules))
	if err != nil {
		return ListApprovalRulesOutput{}, toolutil.WrapErr("projectListApprovalRules", err)
	}
	out := make([]ApprovalRuleOutput, len(rules))
	for i, r := range rules {
		out[i] = approvalRuleToOutput(r, extras[i])
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return ListApprovalRulesOutput{Rules: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// GetApprovalRuleInput defines parameters for getting a specific approval rule.
type GetApprovalRuleInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	RuleID    int64                `json:"rule_id" jsonschema:"Approval rule ID,required"`
}

// GetApprovalRule retrieves a single project-level approval rule.
func GetApprovalRule(ctx context.Context, client *gitlabclient.Client, input GetApprovalRuleInput) (ApprovalRuleOutput, error) {
	if err := ctx.Err(); err != nil {
		return ApprovalRuleOutput{}, err
	}
	if input.ProjectID == "" {
		return ApprovalRuleOutput{}, errors.New("projectGetApprovalRule: project_id is required")
	}
	if input.RuleID == 0 {
		return ApprovalRuleOutput{}, errors.New("projectGetApprovalRule: rule_id is required")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	rule, _, err := client.GL().Projects.GetProjectApprovalRule(string(input.ProjectID), input.RuleID, gl.WithContext(ctx))
	if err != nil {
		return ApprovalRuleOutput{}, toolutil.WrapErrWithStatusHint("projectGetApprovalRule", err, http.StatusNotFound,
			"verify approval_rule_id with project.approval_rule_list; rule may have been deleted")
	}
	return approvalRuleOutput("projectGetApprovalRule", rule, captured)
}

// CreateApprovalRuleInput defines parameters for creating an approval rule.
type CreateApprovalRuleInput struct {
	ProjectID                     toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Name                          string               `json:"name" jsonschema:"Rule name,required"`
	ApprovalsRequired             int64                `json:"approvals_required" jsonschema:"Number of approvals required,required"`
	RuleType                      string               `json:"rule_type,omitempty" jsonschema:"Rule type: any_approver (the pre-configured default rule with approvals_required 0), regular (an ordinary approval rule), or report_approver (a code coverage rule, sent with report_type code_coverage and the name Coverage-Check. GitLab creates the security ones itself, from merge request approval policies)"`
	ReportType                    string               `json:"report_type,omitempty" jsonschema:"Report a report_approver rule reads. code_coverage is the one value GitLab accepts"`
	UserIDs                       []int64              `json:"user_ids,omitempty" jsonschema:"User IDs to assign as approvers"`
	GroupIDs                      []int64              `json:"group_ids,omitempty" jsonschema:"Group IDs to assign as approvers"`
	ProtectedBranchIDs            []int64              `json:"protected_branch_ids,omitempty" jsonschema:"Protected branch IDs to scope the rule to"`
	Usernames                     []string             `json:"usernames,omitempty" jsonschema:"Usernames to assign as approvers"`
	AppliesToAllProtectedBranches *bool                `json:"applies_to_all_protected_branches,omitempty" jsonschema:"Apply this rule to all protected branches"`
	CoverageMinimumThreshold      *float64             `json:"coverage_minimum_threshold,omitempty" jsonschema:"Coverage percentage, 0 to 100, below which a code_coverage rule asks for its approvals, instead of any drop against the target branch. GitLab 19.1 and later store it, and apply it only with the feature flag coverage_minimum_threshold, off by default"`
	ApprovalRuleReportInput
}

// CreateApprovalRule creates a new project-level approval rule.
func CreateApprovalRule(ctx context.Context, client *gitlabclient.Client, input CreateApprovalRuleInput) (ApprovalRuleOutput, error) {
	if err := ctx.Err(); err != nil {
		return ApprovalRuleOutput{}, err
	}
	if input.ProjectID == "" {
		return ApprovalRuleOutput{}, errors.New("projectCreateApprovalRule: project_id is required")
	}
	if input.Name == "" {
		return ApprovalRuleOutput{}, errors.New("projectCreateApprovalRule: name is required")
	}
	if err := checkCreateApprovalRule(input); err != nil {
		return ApprovalRuleOutput{}, fmt.Errorf("projectCreateApprovalRule: %w", err)
	}
	opts := &gl.CreateProjectLevelRuleOptions{
		Name:              &input.Name,
		ApprovalsRequired: &input.ApprovalsRequired,
	}
	if input.RuleType != "" {
		opts.RuleType = &input.RuleType
	}
	if input.ReportType != "" {
		opts.ReportType = &input.ReportType
	}
	if len(input.UserIDs) > 0 {
		opts.UserIDs = &input.UserIDs
	}
	if len(input.GroupIDs) > 0 {
		opts.GroupIDs = &input.GroupIDs
	}
	if len(input.ProtectedBranchIDs) > 0 {
		opts.ProtectedBranchIDs = &input.ProtectedBranchIDs
	}
	if len(input.Usernames) > 0 {
		opts.Usernames = &input.Usernames
	}
	if input.AppliesToAllProtectedBranches != nil {
		opts.AppliesToAllProtectedBranches = input.AppliesToAllProtectedBranches
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	rule, _, err := client.GL().Projects.CreateProjectApprovalRule(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(approvalRuleReport(input.ApprovalRuleReportInput)),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"coverage_minimum_threshold": input.CoverageMinimumThreshold}))
	if err != nil {
		return ApprovalRuleOutput{}, toolutil.WrapErrWithStatusHint("projectCreateApprovalRule", err, http.StatusBadRequest,
			"requires Maintainer role + Premium/Ultimate; rule_type must be 'regular' or 'any_approver', or 'report_approver' with report_type 'code_coverage' and the name Coverage-Check; user_ids/group_ids must reference existing project members; protected_branch_ids require Premium")
	}
	return approvalRuleOutput("projectCreateApprovalRule", rule, captured)
}

// UpdateApprovalRuleInput defines parameters for updating an approval rule.
type UpdateApprovalRuleInput struct {
	ProjectID                     toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	RuleID                        int64                `json:"rule_id" jsonschema:"Approval rule ID,required"`
	Name                          string               `json:"name,omitempty" jsonschema:"Updated rule name"`
	ApprovalsRequired             *int64               `json:"approvals_required,omitempty" jsonschema:"Updated number of approvals required"`
	UserIDs                       []int64              `json:"user_ids,omitempty" jsonschema:"Updated user IDs to assign as approvers. Pass [] to take every user off the rule. Omit the field to leave them untouched"`
	GroupIDs                      []int64              `json:"group_ids,omitempty" jsonschema:"Updated group IDs to assign as approvers. Pass [] to take every group off the rule. Omit the field to leave them untouched"`
	ProtectedBranchIDs            []int64              `json:"protected_branch_ids,omitempty" jsonschema:"Updated protected branch IDs. Pass [] to scope the rule to no protected branch. Omit the field to leave them untouched"`
	Usernames                     []string             `json:"usernames,omitempty" jsonschema:"Updated usernames to assign as approvers. Pass [] to take every user off the rule. Omit the field to leave them untouched"`
	AppliesToAllProtectedBranches *bool                `json:"applies_to_all_protected_branches,omitempty" jsonschema:"Apply this rule to all protected branches"`
	RemoveHiddenGroups            *bool                `json:"remove_hidden_groups,omitempty" jsonschema:"Drop the groups the caller cannot see when the rule's groups are replaced. Send it with group_ids, which lists the visible groups to keep. group_ids [] with it removes the visible groups as well"`
	// CoverageMinimumThreshold is removed with null, which GitLab stores and
	// reads as no threshold (ee/app/models/approval_project_rule.rb), while 0
	// is a threshold no coverage falls below.
	CoverageMinimumThreshold toolutil.Nullable[float64] `json:"coverage_minimum_threshold,omitzero" jsonschema:"Coverage percentage, 0 to 100, below which a code_coverage rule asks for its approvals, instead of any drop against the target branch. Pass null to remove it, which goes back to any drop. Omit the field to leave it untouched. GitLab 19.1 and later store it, and apply it only with the feature flag coverage_minimum_threshold, off by default"`
	ApprovalRuleReportInput
}

// UpdateApprovalRule updates an existing project-level approval rule.
func UpdateApprovalRule(ctx context.Context, client *gitlabclient.Client, input UpdateApprovalRuleInput) (ApprovalRuleOutput, error) {
	if err := ctx.Err(); err != nil {
		return ApprovalRuleOutput{}, err
	}
	if input.ProjectID == "" {
		return ApprovalRuleOutput{}, errors.New("projectUpdateApprovalRule: project_id is required")
	}
	if input.RuleID == 0 {
		return ApprovalRuleOutput{}, errors.New("projectUpdateApprovalRule: rule_id is required")
	}
	if err := checkUpdateApprovalRule(input); err != nil {
		return ApprovalRuleOutput{}, fmt.Errorf("projectUpdateApprovalRule: %w", err)
	}
	opts := &gl.UpdateProjectLevelRuleOptions{}
	if input.Name != "" {
		opts.Name = &input.Name
	}
	if input.ApprovalsRequired != nil {
		opts.ApprovalsRequired = input.ApprovalsRequired
	}
	// Presence decides, never emptiness: [] empties each list, which GitLab
	// stores (measured on 19.5.0-ee, issue 1306).
	if input.UserIDs != nil {
		opts.UserIDs = &input.UserIDs
	}
	if input.GroupIDs != nil {
		opts.GroupIDs = &input.GroupIDs
	}
	if input.ProtectedBranchIDs != nil {
		opts.ProtectedBranchIDs = &input.ProtectedBranchIDs
	}
	if input.Usernames != nil {
		opts.Usernames = &input.Usernames
	}
	if input.AppliesToAllProtectedBranches != nil {
		opts.AppliesToAllProtectedBranches = input.AppliesToAllProtectedBranches
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	rule, _, err := client.GL().Projects.UpdateProjectApprovalRule(string(input.ProjectID), input.RuleID, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(approvalRuleReport(input.ApprovalRuleReportInput)),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
			"coverage_minimum_threshold": input.CoverageMinimumThreshold, "remove_hidden_groups": input.RemoveHiddenGroups,
		}))
	if err != nil {
		return ApprovalRuleOutput{}, toolutil.WrapErrWithStatusHint("projectUpdateApprovalRule", err, http.StatusNotFound,
			"verify approval_rule_id with project.approval_rule_list; requires Maintainer role; cannot change rule_type after creation")
	}
	return approvalRuleOutput("projectUpdateApprovalRule", rule, captured)
}

// DeleteApprovalRuleInput defines parameters for deleting an approval rule.
type DeleteApprovalRuleInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	RuleID    int64                `json:"rule_id" jsonschema:"Approval rule ID to delete,required"`
}

// DeleteApprovalRule deletes a project-level approval rule.
func DeleteApprovalRule(ctx context.Context, client *gitlabclient.Client, input DeleteApprovalRuleInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("projectDeleteApprovalRule: project_id is required")
	}
	if input.RuleID == 0 {
		return errors.New("projectDeleteApprovalRule: rule_id is required")
	}
	_, err := client.GL().Projects.DeleteProjectApprovalRule(string(input.ProjectID), input.RuleID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("projectDeleteApprovalRule", err, http.StatusForbidden,
			"requires Maintainer role; verify approval_rule_id with project.approval_rule_list; deletion is irreversible")
	}
	return nil
}
