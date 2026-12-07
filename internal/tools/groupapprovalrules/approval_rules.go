// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupapprovalrules

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of a group's approval rules (ee/lib/api/group_approval_rules.rb),
// with the group's escaped ID or path, and the rule's ID where one is named.
const (
	rulesPath = "groups/%s/approval_rules"
	rulePath  = "groups/%s/approval_rules/%d"
)

// The operations each error is wrapped with, and the params they name.
const (
	opList        = "group_approval_rule_list"
	opCreate      = "group_approval_rule_create"
	opUpdate      = "group_approval_rule_update"
	paramGroupID  = "group_id"
	paramRuleID   = "approval_rule_id"
	paramRuleName = "name"
)

// ruleTypes are the rule types the routes declare.
var ruleTypes = []string{"any_approver", "regular", "report_approver"}

// The hints a refusal carries.
const (
	hintNotFound   = "GitLab serves group approval rules only while the approval_group_rules feature flag is on, which it is not by default, and answers 404 otherwise; verify group_id with group.get and approval_rule_id with group.approval_rule_list; requires Premium/Ultimate"
	hintBadRequest = "name is required on create and at most 1024 characters, approvals_required is zero or more, rule_type is any_approver, regular or report_approver, and user_ids and group_ids name users and groups that exist"
	hintForbidden  = "managing a group's approval rules requires the Owner role on the group"
)

// RuleUserOutput is a user a rule names, as API::Entities::UserBasic
// renders it.
type RuleUserOutput = toolutil.UserBasicOutput

// RuleGroupOutput is a group a rule names as approvers.
type RuleGroupOutput struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	FullPath string `json:"full_path,omitempty"`
	WebURL   string `json:"web_url,omitempty"`
}

// ProtectedBranchOutput is a protected branch a rule applies to.
type ProtectedBranchOutput struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Output is one group approval rule as API::Entities::GroupApprovalRule
// renders it.
type Output struct {
	toolutil.HintableOutput
	ID                            int64                   `json:"id"`
	Name                          string                  `json:"name"`
	RuleType                      string                  `json:"rule_type,omitempty"`
	ReportType                    string                  `json:"report_type,omitempty"`
	ApprovalsRequired             int64                   `json:"approvals_required"`
	EligibleApprovers             []RuleUserOutput        `json:"eligible_approvers,omitempty"`
	Users                         []RuleUserOutput        `json:"users,omitempty"`
	Groups                        []RuleGroupOutput       `json:"groups,omitempty"`
	ContainsHiddenGroups          bool                    `json:"contains_hidden_groups"`
	ProtectedBranches             []ProtectedBranchOutput `json:"protected_branches,omitempty"`
	AppliesToAllProtectedBranches bool                    `json:"applies_to_all_protected_branches"`
	// GroupID is the group the call named, so the card's next steps can
	// name it; GitLab does not send it.
	GroupID string `json:"group_id"`
}

// ruleResponse decodes the entity.
type ruleResponse struct {
	ID                            int64                   `json:"id"`
	Name                          string                  `json:"name"`
	RuleType                      string                  `json:"rule_type"`
	ReportType                    string                  `json:"report_type"`
	ApprovalsRequired             int64                   `json:"approvals_required"`
	EligibleApprovers             []RuleUserOutput        `json:"eligible_approvers"`
	Users                         []RuleUserOutput        `json:"users"`
	Groups                        []RuleGroupOutput       `json:"groups"`
	ContainsHiddenGroups          bool                    `json:"contains_hidden_groups"`
	ProtectedBranches             []ProtectedBranchOutput `json:"protected_branches"`
	AppliesToAllProtectedBranches bool                    `json:"applies_to_all_protected_branches"`
}

// ListOutput is one page of a group's approval rules.
type ListOutput struct {
	toolutil.HintableOutput
	GroupID    string                    `json:"group_id"`
	Rules      []Output                  `json:"rules"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListInput names the group whose rules are listed.
type ListInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	toolutil.PaginationInput
}

// listQuery is the query of the listing.
type listQuery struct {
	gl.ListOptions
}

// CreateInput is a rule to create in a group.
type CreateInput struct {
	GroupID           toolutil.StringOrInt `json:"group_id"            jsonschema:"Group ID or URL-encoded path,required"`
	Name              string               `json:"name"                jsonschema:"Name of the approval rule, at most 1024 characters,required"`
	ApprovalsRequired int64                `json:"approvals_required"  jsonschema:"Number of approvals the rule requires, zero or more,required"`
	RuleType          string               `json:"rule_type,omitempty" jsonschema:"Type of the rule: any_approver, regular (the default) or report_approver"`
	UserIDs           []int64              `json:"user_ids,omitempty"  jsonschema:"IDs of the users who may approve under the rule"`
	GroupIDs          []int64              `json:"group_ids,omitempty" jsonschema:"IDs of the groups whose members may approve under the rule"`
}

// createBody is the body of a create.
type createBody struct {
	Name              string  `json:"name"`
	ApprovalsRequired int64   `json:"approvals_required"`
	RuleType          string  `json:"rule_type,omitempty"`
	UserIDs           []int64 `json:"user_ids,omitempty"`
	GroupIDs          []int64 `json:"group_ids,omitempty"`
}

// UpdateInput changes a group's rule. A field left out stays as it is, and
// a list given replaces the rule's.
type UpdateInput struct {
	GroupID           toolutil.StringOrInt `json:"group_id"                     jsonschema:"Group ID or URL-encoded path,required"`
	ApprovalRuleID    int64                `json:"approval_rule_id"             jsonschema:"ID of the approval rule, as group.approval_rule_list answers it,required"`
	Name              *string              `json:"name,omitempty"               jsonschema:"New name of the rule, at most 1024 characters"`
	ApprovalsRequired *int64               `json:"approvals_required,omitempty" jsonschema:"New number of approvals the rule requires"`
	RuleType          *string              `json:"rule_type,omitempty"          jsonschema:"New type of the rule: any_approver, regular or report_approver"`
	UserIDs           *[]int64             `json:"user_ids,omitempty"           jsonschema:"IDs of the users who may approve, which replace the rule's"`
	GroupIDs          *[]int64             `json:"group_ids,omitempty"          jsonschema:"IDs of the groups whose members may approve, which replace the rule's"`
}

// updateBody is the body of an update: presence decides what is sent.
type updateBody struct {
	Name              *string  `json:"name,omitempty"`
	ApprovalsRequired *int64   `json:"approvals_required,omitempty"`
	RuleType          *string  `json:"rule_type,omitempty"`
	UserIDs           *[]int64 `json:"user_ids,omitempty"`
	GroupIDs          *[]int64 `json:"group_ids,omitempty"`
}

// List lists a group's approval rules, through GET
// /groups/:id/approval_rules.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := requireGroup(ctx, opList, input.GroupID); err != nil {
		return ListOutput{}, err
	}
	query := listQuery{}
	toolutil.ApplyListOptions(&query.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	path := fmt.Sprintf(rulesPath, gl.PathEscape(input.GroupID.String()))
	req, err := client.GL().NewRequest(http.MethodGet, path, &query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(opList, err)
	}
	var rules []ruleResponse
	resp, err := client.GL().Do(req, &rules)
	if err != nil {
		return ListOutput{}, refusal(opList, err)
	}
	out := ListOutput{GroupID: input.GroupID.String(), Rules: make([]Output, len(rules)), Pagination: toolutil.PaginationFromResponse(resp)}
	for i, r := range rules {
		out.Rules[i] = toOutput(r, input.GroupID.String())
	}
	return out, nil
}

// Create creates an approval rule in a group, through POST
// /groups/:id/approval_rules.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := requireGroup(ctx, opCreate, input.GroupID); err != nil {
		return Output{}, err
	}
	if strings.TrimSpace(input.Name) == "" {
		return Output{}, toolutil.ErrRequiredString(opCreate, paramRuleName)
	}
	if input.ApprovalsRequired < 0 {
		return Output{}, fmt.Errorf("%s: approvals_required must be zero or more, got %d", opCreate, input.ApprovalsRequired)
	}
	body := createBody{Name: input.Name, ApprovalsRequired: input.ApprovalsRequired, RuleType: input.RuleType, UserIDs: input.UserIDs, GroupIDs: input.GroupIDs}
	path := fmt.Sprintf(rulesPath, gl.PathEscape(input.GroupID.String()))
	return send(ctx, client, opCreate, http.MethodPost, path, &body, input.GroupID.String())
}

// Update changes an approval rule of a group, through PUT
// /groups/:id/approval_rules/:approval_rule_id.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if err := requireGroup(ctx, opUpdate, input.GroupID); err != nil {
		return Output{}, err
	}
	if input.ApprovalRuleID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64(opUpdate, paramRuleID)
	}
	if input.Name == nil && input.ApprovalsRequired == nil && input.RuleType == nil && input.UserIDs == nil && input.GroupIDs == nil {
		return Output{}, fmt.Errorf("%s: provide at least one of name, approvals_required, rule_type, user_ids or group_ids", opUpdate)
	}
	if input.ApprovalsRequired != nil && *input.ApprovalsRequired < 0 {
		return Output{}, fmt.Errorf("%s: approvals_required must be zero or more, got %d", opUpdate, *input.ApprovalsRequired)
	}
	body := updateBody{Name: input.Name, ApprovalsRequired: input.ApprovalsRequired, RuleType: input.RuleType, UserIDs: input.UserIDs, GroupIDs: input.GroupIDs}
	path := fmt.Sprintf(rulePath, gl.PathEscape(input.GroupID.String()), input.ApprovalRuleID)
	return send(ctx, client, opUpdate, http.MethodPut, path, &body, input.GroupID.String())
}

// send sends a create or an update and decodes the rule it answers.
func send(ctx context.Context, client *gitlabclient.Client, op, method, path string, body any, groupID string) (Output, error) {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, toolutil.WrapErrWithMessage(op, err)
	}
	var rule ruleResponse
	if _, err = client.GL().Do(req, &rule); err != nil {
		return Output{}, refusal(op, err)
	}
	return toOutput(rule, groupID), nil
}

// requireGroup refuses, before any request, a call that has ended or names
// no group.
func requireGroup(ctx context.Context, op string, groupID toolutil.StringOrInt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if groupID.String() == "" {
		return toolutil.ErrRequiredString(op, paramGroupID)
	}
	return nil
}

// refusal wraps what GitLab refused a request with, adding the way out its
// status names.
func refusal(op string, err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(op, err, hintBadRequest)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintForbidden)
	default:
		return toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, hintNotFound)
	}
}

// toOutput converts a decoded rule.
func toOutput(r ruleResponse, groupID string) Output {
	return Output{
		ID: r.ID, Name: r.Name, RuleType: r.RuleType, ReportType: r.ReportType, ApprovalsRequired: r.ApprovalsRequired,
		EligibleApprovers: r.EligibleApprovers, Users: r.Users, Groups: r.Groups, ContainsHiddenGroups: r.ContainsHiddenGroups,
		ProtectedBranches: r.ProtectedBranches, AppliesToAllProtectedBranches: r.AppliesToAllProtectedBranches, GroupID: groupID,
	}
}
