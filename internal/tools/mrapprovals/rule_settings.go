// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mrapprovals

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two approval routes of a merge request client-go has no method for: one
// rule read by its ID, and the rules as the approval settings API renders
// them. Only GitLab's EE codebase mounts them, so a Community Edition
// instance answers 404, and the requests are built here.
const (
	ruleGetPathFormat  = "projects/%s/merge_requests/%d/approval_rules/%d"
	mrSettingsPathForm = "projects/%s/merge_requests/%d/approval_settings"
)

// Operation names the two handlers open their errors with.
const (
	opApprovalRuleGet   = "mrApprovalRuleGet"
	opApprovalSettingMR = "mrApprovalSettingsGet"
)

// hintApprovalRulesPremium is what a 404 of either route names: an instance
// without approval rules (Community Edition, or a license below Premium)
// mounts neither, and a licensed one answers 404 for an identifier it does
// not know.
const hintApprovalRulesPremium = "approval rules of a merge request need GitLab Premium or Ultimate. On a licensed instance verify project_id and merge_request_iid with merge_request.get, and approval_rule_id with merge_request.approval_rules"

// GetRuleInput names one approval rule of a merge request.
type GetRuleInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	MRIID          int64                `json:"merge_request_iid" jsonschema:"Merge request internal ID,required"`
	ApprovalRuleID int64                `json:"approval_rule_id"  jsonschema:"ID of the merge request's approval rule, as merge_request.approval_rules lists it,required"`
}

// MRSettingsInput names the merge request whose approval rules are read
// through the approval settings API, and the target branch whose scoped
// rules apply.
type MRSettingsInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	MRIID        int64                `json:"merge_request_iid"       jsonschema:"Merge request internal ID,required"`
	TargetBranch string               `json:"target_branch,omitempty" jsonschema:"Branch whose scoped approval rules apply, when it is not the merge request's own target branch"`
}

// SettingSourceRuleOutput is the project rule a merge request rule was
// copied from, as API::Entities::MergeRequestApprovalRule::SourceRule renders
// it: its required approvals and nothing else.
type SettingSourceRuleOutput struct {
	ApprovalsRequired int64 `json:"approvals_required"`
}

// SettingRuleOutput is one rule as API::Entities::MergeRequestApprovalSettingRule
// renders it: the rule, who may approve it, who did and who commented, and
// whether it is satisfied.
type SettingRuleOutput struct {
	ID                   int64                    `json:"id"`
	Name                 string                   `json:"name"`
	RuleType             string                   `json:"rule_type"`
	ReportType           string                   `json:"report_type,omitempty"`
	Section              string                   `json:"section,omitempty"`
	ApprovalsRequired    int64                    `json:"approvals_required"`
	Approved             bool                     `json:"approved"`
	Overridden           bool                     `json:"overridden"`
	CodeOwner            bool                     `json:"code_owner"`
	ContainsHiddenGroups bool                     `json:"contains_hidden_groups"`
	Users                []*BasicUserOutput       `json:"users,omitempty"`
	Groups               []*GroupOutput           `json:"groups,omitempty"`
	Approvers            []*BasicUserOutput       `json:"approvers,omitempty"`
	ApprovedBy           []*BasicUserOutput       `json:"approved_by,omitempty"`
	CommentedBy          []*BasicUserOutput       `json:"commented_by,omitempty"`
	SourceRule           *SettingSourceRuleOutput `json:"source_rule,omitempty"`
}

// MRSettingsOutput is what GET .../approval_settings answers,
// API::Entities::MergeRequestApprovalSettings: whether the merge request
// overrode the project's rules, and its rules as the approval UI groups them.
type MRSettingsOutput struct {
	toolutil.HintableOutput
	ApprovalRulesOverwritten bool                `json:"approval_rules_overwritten"`
	Rules                    []SettingRuleOutput `json:"rules"`
}

// settingRuleAPI is a rule as GitLab sends it on the approval settings route.
type settingRuleAPI struct {
	ID                   int64                    `json:"id"`
	Name                 string                   `json:"name"`
	RuleType             string                   `json:"rule_type"`
	ReportType           string                   `json:"report_type"`
	Section              string                   `json:"section"`
	ApprovalsRequired    int64                    `json:"approvals_required"`
	Approved             bool                     `json:"approved"`
	Overridden           bool                     `json:"overridden"`
	CodeOwner            bool                     `json:"code_owner"`
	ContainsHiddenGroups bool                     `json:"contains_hidden_groups"`
	Users                []*gl.BasicUser          `json:"users"`
	Groups               []*gl.Group              `json:"groups"`
	Approvers            []*gl.BasicUser          `json:"approvers"`
	ApprovedBy           []*gl.BasicUser          `json:"approved_by"`
	CommentedBy          []*gl.BasicUser          `json:"commented_by"`
	SourceRule           *SettingSourceRuleOutput `json:"source_rule"`
}

// mrSettingsAPI is the answer as GitLab sends it.
type mrSettingsAPI struct {
	ApprovalRulesOverwritten bool              `json:"approval_rules_overwritten"`
	Rules                    []*settingRuleAPI `json:"rules"`
}

// checkMRRef refuses a call that does not name the merge request, before
// anything reaches GitLab.
func checkMRRef(ctx context.Context, op string, projectID toolutil.StringOrInt, mrIID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if projectID == "" {
		return errors.New(op + ": project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if mrIID <= 0 {
		return toolutil.ErrRequiredInt64(op, "merge_request_iid")
	}
	return nil
}

// GetRule reads one approval rule of a merge request by its ID.
func GetRule(ctx context.Context, client *gitlabclient.Client, input GetRuleInput) (RuleOutput, error) {
	if err := checkMRRef(ctx, opApprovalRuleGet, input.ProjectID, input.MRIID); err != nil {
		return RuleOutput{}, err
	}
	if input.ApprovalRuleID <= 0 {
		return RuleOutput{}, toolutil.ErrRequiredInt64(opApprovalRuleGet, "approval_rule_id")
	}
	path := fmt.Sprintf(ruleGetPathFormat, gl.PathEscape(string(input.ProjectID)), input.MRIID, input.ApprovalRuleID)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	rule, err := rawGetApprovalRule(ctx, client, path)
	if err != nil {
		return RuleOutput{}, toolutil.WrapErrWithStatusHint(opApprovalRuleGet, err, http.StatusNotFound, hintApprovalRulesPremium)
	}
	out := rawRuleToOutput(rule)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// rawGetApprovalRule issues the GET of one merge request approval rule,
// decoding it into [mergeRequestApprovalRuleAPI] as the list does, so the
// overridden flag client-go's MergeRequestApprovalRule lacks is kept.
func rawGetApprovalRule(ctx context.Context, client *gitlabclient.Client, path string) (*mergeRequestApprovalRuleAPI, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	var rule mergeRequestApprovalRuleAPI
	if _, err = client.GL().Do(req, &rule); err != nil {
		return nil, err
	}
	return &rule, nil
}

// mrSettingsQuery is the one param the route reads beside the path.
type mrSettingsQuery struct {
	TargetBranch string `url:"target_branch,omitempty"`
}

// GetMRSettings reads a merge request's approval rules through the approval
// settings API, which adds to each rule whether it is satisfied, who approved
// it, who commented and whether it is a code owner rule.
func GetMRSettings(ctx context.Context, client *gitlabclient.Client, input MRSettingsInput) (MRSettingsOutput, error) {
	if err := checkMRRef(ctx, opApprovalSettingMR, input.ProjectID, input.MRIID); err != nil {
		return MRSettingsOutput{}, err
	}
	path := fmt.Sprintf(mrSettingsPathForm, gl.PathEscape(string(input.ProjectID)), input.MRIID)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(http.MethodGet, path, &mrSettingsQuery{TargetBranch: input.TargetBranch}, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return MRSettingsOutput{}, toolutil.WrapErr(opApprovalSettingMR, err)
	}
	var answer mrSettingsAPI
	if _, err = client.GL().Do(req, &answer); err != nil {
		return MRSettingsOutput{}, toolutil.WrapErrWithStatusHint(opApprovalSettingMR, err, http.StatusNotFound, hintApprovalRulesPremium)
	}
	out := MRSettingsOutput{ApprovalRulesOverwritten: answer.ApprovalRulesOverwritten, Rules: make([]SettingRuleOutput, 0, len(answer.Rules))}
	for _, r := range answer.Rules {
		if r != nil {
			out.Rules = append(out.Rules, settingRuleOutput(r))
		}
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// settingRuleOutput converts one rule of the approval settings answer.
func settingRuleOutput(r *settingRuleAPI) SettingRuleOutput {
	return SettingRuleOutput{
		ID:                   r.ID,
		Name:                 r.Name,
		RuleType:             r.RuleType,
		ReportType:           r.ReportType,
		Section:              r.Section,
		ApprovalsRequired:    r.ApprovalsRequired,
		Approved:             r.Approved,
		Overridden:           r.Overridden,
		CodeOwner:            r.CodeOwner,
		ContainsHiddenGroups: r.ContainsHiddenGroups,
		Users:                basicUserOutputs(r.Users),
		Groups:               groupOutputs(r.Groups),
		Approvers:            basicUserOutputs(r.Approvers),
		ApprovedBy:           basicUserOutputs(r.ApprovedBy),
		CommentedBy:          basicUserOutputs(r.CommentedBy),
		SourceRule:           r.SourceRule,
	}
}
