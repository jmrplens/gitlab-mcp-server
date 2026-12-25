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

// ---------------------------------------------------------------------------
// Input types
// ---------------------------------------------------------------------------.

// StateInput defines parameters for retrieving the approval state
// of a merge request.
type StateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request internal ID,required"`
}

// RulesInput defines parameters for listing the approval rules
// of a merge request.
type RulesInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request internal ID,required"`
	toolutil.PaginationInput
}

// ConfigInput defines parameters for getting approval configuration.
type ConfigInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request internal ID,required"`
}

// ResetInput defines parameters for resetting approvals on a merge request.
type ResetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request internal ID,required"`
}

// CreateRuleInput defines parameters for creating an MR approval rule.
//
// The three optional fields carry omitempty because the schema generator
// marks a field required unless the tag says it may be absent: without it
// the individual surface, which validates arguments against the schema
// before any handler runs, refused every create that named no source rule
// and no approvers, which is the ordinary one. The dispatcher surfaces
// decode the arguments directly and never saw the refusal.
type CreateRuleInput struct {
	ProjectID             toolutil.StringOrInt `json:"project_id"                         jsonschema:"Project ID or URL-encoded path,required"`
	MRIID                 int64                `json:"merge_request_iid"                  jsonschema:"Merge request internal ID,required"`
	Name                  string               `json:"name"                               jsonschema:"Rule name,required"`
	ApprovalsRequired     int64                `json:"approvals_required"                 jsonschema:"Number of approvals required,required"`
	ApprovalProjectRuleID int64                `json:"approval_project_rule_id,omitempty" jsonschema:"Project-level approval rule ID to inherit from"`
	UserIDs               []int64              `json:"user_ids,omitempty"                 jsonschema:"User IDs eligible to approve"`
	GroupIDs              []int64              `json:"group_ids,omitempty"                jsonschema:"Group IDs eligible to approve"`
	Usernames             []string             `json:"usernames,omitempty"                jsonschema:"Usernames eligible to approve, added to user_ids. GitLab leaves out, without an error, a user who cannot approve in the project"`
}

// UpdateRuleInput defines parameters for updating an MR approval rule. Every
// field but the three that name the rule is optional, and says so for the
// reason [CreateRuleInput] gives.
type UpdateRuleInput struct {
	ProjectID         toolutil.StringOrInt `json:"project_id"                   jsonschema:"Project ID or URL-encoded path,required"`
	MRIID             int64                `json:"merge_request_iid"            jsonschema:"Merge request internal ID,required"`
	ApprovalRuleID    int64                `json:"approval_rule_id"             jsonschema:"Approval rule ID,required"`
	Name              string               `json:"name,omitempty"               jsonschema:"Rule name"`
	ApprovalsRequired *int64               `json:"approvals_required,omitempty" jsonschema:"Number of approvals required"`
	UserIDs           []int64              `json:"user_ids,omitempty"           jsonschema:"User IDs eligible to approve. Pass [] to take every user off the rule. Omit the field to leave them untouched"`
	GroupIDs          []int64              `json:"group_ids,omitempty"          jsonschema:"Group IDs eligible to approve. Pass [] to take every group off the rule. Omit the field to leave them untouched"`

	Usernames          []string `json:"usernames,omitempty"            jsonschema:"Usernames eligible to approve. The rule's users become these together with user_ids, so name everyone who stays. Pass [] to take every user off the rule. Omit both fields to leave the users untouched"`
	RemoveHiddenGroups *bool    `json:"remove_hidden_groups,omitempty" jsonschema:"Whether group_ids also takes off the rule the groups the caller cannot see, which GitLab keeps otherwise. Applies only together with group_ids. merge_request.approval_rules says in contains_hidden_groups whether the rule has any"`
}

// createRuleOptions are the SDK's options for the create and the usernames
// they do not model.
type createRuleOptions struct {
	gl.CreateMergeRequestApprovalRuleOptions
	Usernames *[]string `json:"usernames,omitempty"`
}

// updateRuleOptions are the SDK's options for the update and the two fields
// they do not model.
type updateRuleOptions struct {
	gl.UpdateMergeRequestApprovalRuleOptions
	Usernames          *[]string `json:"usernames,omitempty"`
	RemoveHiddenGroups *bool     `json:"remove_hidden_groups,omitempty"`
}

// DeleteRuleInput defines parameters for deleting an MR approval rule.
type DeleteRuleInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"       jsonschema:"Project ID or URL-encoded path,required"`
	MRIID          int64                `json:"merge_request_iid"           jsonschema:"Merge request internal ID,required"`
	ApprovalRuleID int64                `json:"approval_rule_id" jsonschema:"Approval rule ID,required"`
}

// ---------------------------------------------------------------------------
// Output types
// ---------------------------------------------------------------------------.

// RuleOutput represents a single approval rule for a merge request. It mirrors
// gl.MergeRequestApprovalRule, surfacing the full approver/eligible/user/group
// objects and the project-level source rule on their canonical keys.
type RuleOutput struct {
	toolutil.HintableOutput
	ID                   int64                    `json:"id"`
	Name                 string                   `json:"name"`
	RuleType             string                   `json:"rule_type"`
	ReportType           string                   `json:"report_type,omitempty"`
	Section              string                   `json:"section,omitempty"`
	ApprovalsRequired    int                      `json:"approvals_required"`
	ContainsHiddenGroups bool                     `json:"contains_hidden_groups,omitempty"`
	Overridden           bool                     `json:"overridden,omitempty"`
	EligibleApprovers    []*BasicUserOutput       `json:"eligible_approvers,omitempty"`
	Users                []*BasicUserOutput       `json:"users,omitempty"`
	Groups               []*GroupOutput           `json:"groups,omitempty"`
	SourceRule           *SettingSourceRuleOutput `json:"source_rule,omitempty"`
}

// StateRuleOutput is a rule as the approval-state endpoint renders it: the
// rule, plus whether it is satisfied and by whom.
//
// It exists because one Go type used to serve two GitLab entities.
// ee/lib/api/entities/merge_request_approval_state_rule.rb adds approved and
// approved_by, and only GET .../approval_state presents it; the three
// approval_rules routes present MergeRequestApprovalRule, which adds section,
// source_rule and overridden and neither of these. Publishing both on one type
// meant every rules row asserted "approved": false, since that field carried no
// omitempty, which is the shape of issue 580 one entity over.
type StateRuleOutput struct {
	RuleOutput
	Approved   bool               `json:"approved"`
	ApprovedBy []*BasicUserOutput `json:"approved_by,omitempty"`
}

// StateOutput holds the overall approval state for a merge request,
// including whether rules have been overridden and the list of applicable rules.
type StateOutput struct {
	toolutil.HintableOutput
	ApprovalRulesOverwritten bool              `json:"approval_rules_overwritten"`
	Rules                    []StateRuleOutput `json:"rules"`
}

// RulesOutput holds one page of a merge request's approval rules and the
// pagination GitLab sent with it.
type RulesOutput struct {
	toolutil.HintableOutput
	Rules      []RuleOutput              `json:"rules"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ConfigOutput holds what GitLab answers at
// GET /projects/:id/merge_requests/:merge_request_iid/approvals, which depends
// on the edition rather than on the license.
//
// Every edition sends approved, approved_by, user_has_approved and
// user_can_approve. An Enterprise Edition instance, GitLab.com included and
// licensed or not, sends the merge request's whole approval state besides,
// which [EnterpriseApprovalState] carries and explains; a Community Edition
// instance sends none of it, and those keys are then absent rather than zero.
//
// It once carried every field of gl.MergeRequestApprovals as a value, so a
// Community Edition answer published an id of 0 and an approvals_required of
// 0 it never sent. It was then cut to the four (issue 580), on the reading
// that the twenty belonged to the deprecated POST at the same path, which
// held for Community Edition alone: the Enterprise override of
// present_approval answers the GET with them too, and the cut dropped them on
// every Enterprise instance. Presence now comes from the captured answer, so
// each edition gets exactly what it sent.
type ConfigOutput struct {
	toolutil.HintableOutput
	Approved        bool                              `json:"approved"          jsonschema:"Community Edition: whether anyone has approved. Enterprise Edition: whether the approvals required are met, true when none are required"`
	UserHasApproved bool                              `json:"user_has_approved" jsonschema:"Whether the calling user has approved"`
	UserCanApprove  bool                              `json:"user_can_approve"  jsonschema:"Whether the calling user may approve"`
	ApprovedBy      []*MergeRequestApproverUserOutput `json:"approved_by,omitempty"`
	EnterpriseApprovalState
}

// ---------------------------------------------------------------------------
// Converters
// ---------------------------------------------------------------------------.

// RuleToOutput converts a client-go MergeRequestApprovalRule to the
// MCP output representation, surfacing the full approver/eligible/user/group
// objects and the project-level source rule on their canonical keys.
func RuleToOutput(r *gl.MergeRequestApprovalRule) RuleOutput {
	return RuleOutput{
		ID:                   r.ID,
		Name:                 r.Name,
		RuleType:             r.RuleType,
		ReportType:           r.ReportType,
		Section:              r.Section,
		ApprovalsRequired:    int(r.ApprovalsRequired),
		ContainsHiddenGroups: r.ContainsHiddenGroups,
		EligibleApprovers:    basicUserOutputs(r.EligibleApprovers),
		Users:                basicUserOutputs(r.Users),
		Groups:               groupOutputs(r.Groups),
		SourceRule:           sourceRuleOutput(r.SourceRule),
	}
}

// rawRuleToOutput converts a raw-fetch [mergeRequestApprovalRuleAPI] to the MCP
// output representation, surfacing the documented "overridden" boolean alongside
// the documented-reference-subset approver/user/group objects and the
// project-level source rule on their canonical keys.
func rawRuleToOutput(r *mergeRequestApprovalRuleAPI) RuleOutput {
	return RuleOutput{
		ID:                   r.ID,
		Name:                 r.Name,
		RuleType:             r.RuleType,
		ReportType:           r.ReportType,
		Section:              r.Section,
		ApprovalsRequired:    int(r.ApprovalsRequired),
		ContainsHiddenGroups: r.ContainsHiddenGroups,
		Overridden:           r.Overridden,
		EligibleApprovers:    basicUserOutputs(r.EligibleApprovers),
		Users:                basicUserOutputs(r.Users),
		Groups:               groupOutputs(r.Groups),
		SourceRule:           sourceRuleOutput(r.SourceRule),
	}
}

// rawStateRuleToOutput converts a raw-fetch rule as the approval-state
// endpoint renders it, wrapping [rawRuleToOutput] with the two fields only
// that entity adds.
func rawStateRuleToOutput(r *mergeRequestApprovalRuleAPI) StateRuleOutput {
	return StateRuleOutput{
		RuleOutput: rawRuleToOutput(r),
		Approved:   r.Approved,
		ApprovedBy: basicUserOutputs(r.ApprovedBy),
	}
}

// rawListApprovalRules issues a raw REST GET against an MR approval-rules list
// path for the page opts names, decoding the documented response (including
// the SDK-missing "overridden" field) into a slice of
// [mergeRequestApprovalRuleAPI]. The response is returned so the caller can
// read the pagination headers GitLab answered with.
func rawListApprovalRules(ctx context.Context, client *gitlabclient.Client, path string, opts *gl.ListOptions) ([]*mergeRequestApprovalRuleAPI, *gl.Response, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, opts, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, nil, err
	}
	var rules []*mergeRequestApprovalRuleAPI
	resp, err := client.GL().Do(req, &rules)
	return rules, resp, err
}

// rawApprovalState issues a raw REST GET against an MR approval_state path,
// decoding the documented response (including the SDK-missing per-rule
// "overridden" field) into a [mergeRequestApprovalStateAPI].
func rawApprovalState(ctx context.Context, client *gitlabclient.Client, path string) (*mergeRequestApprovalStateAPI, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	var state mergeRequestApprovalStateAPI
	_, err = client.GL().Do(req, &state)
	return &state, err
}

// rawMutateApprovalRule issues a raw REST request (POST/PUT) against an MR
// approval-rule path with the supplied options, decoding the documented response
// (including the SDK-missing "overridden" field) into a single
// [mergeRequestApprovalRuleAPI].
func rawMutateApprovalRule(ctx context.Context, client *gitlabclient.Client, method, path string, opt any) (*mergeRequestApprovalRuleAPI, error) {
	req, err := client.GL().NewRequest(method, path, opt, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	var rule mergeRequestApprovalRuleAPI
	_, err = client.GL().Do(req, &rule)
	return &rule, err
}

// configToOutput converts a client-go MergeRequestApprovals to ConfigOutput,
// taking from it the four fields every edition answers with, and the
// Enterprise Edition approval state from what the captured answer held.
//
// The SDK type's other twenty fields are deliberately not read: they are
// values, so a Community Edition answer leaves each at its zero and an
// Enterprise one cannot be told from it, and publishing a zero GitLab did not
// send is worse than publishing nothing. [EnterpriseApprovalState] carries
// those keys with their presence instead.
func configToOutput(c *gl.MergeRequestApprovals, state EnterpriseApprovalState) ConfigOutput {
	return ConfigOutput{
		Approved:                c.Approved,
		UserHasApproved:         c.UserHasApproved,
		UserCanApprove:          c.UserCanApprove,
		ApprovedBy:              approverUserOutputs(c.ApprovedBy),
		EnterpriseApprovalState: state,
	}
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------.

// State retrieves the approval state of a merge request, including
// whether approval rules have been overridden and the list of rules with their
// current approval status.
func State(ctx context.Context, client *gitlabclient.Client, input StateInput) (StateOutput, error) {
	if err := ctx.Err(); err != nil {
		return StateOutput{}, err
	}
	if input.ProjectID == "" {
		return StateOutput{}, errors.New("mrApprovalState: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return StateOutput{}, toolutil.ErrRequiredInt64("mrApprovalState", "merge_request_iid")
	}
	path := fmt.Sprintf("projects/%s/merge_requests/%d/approval_state", gl.PathEscape(string(input.ProjectID)), input.MRIID)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	state, err := rawApprovalState(ctx, client, path)
	if err != nil {
		if toolutil.IsNotFound(err) {
			return StateOutput{}, fmt.Errorf("mrApprovalState: merge request approval features require GitLab Premium or higher. This instance appears to be running Community Edition: %w", err)
		}
		return StateOutput{}, toolutil.WrapErrWithStatusHint("mrApprovalState", err, http.StatusNotFound,
			"verify project_id + merge_request_iid with merge_request.list; approval rules require Premium/Ultimate license")
	}
	out := StateOutput{
		ApprovalRulesOverwritten: state.ApprovalRulesOverwritten,
	}
	for _, r := range state.Rules {
		if r != nil {
			out.Rules = append(out.Rules, rawStateRuleToOutput(r))
		}
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// Rules lists the approval rules configured for a merge request.
func Rules(ctx context.Context, client *gitlabclient.Client, input RulesInput) (RulesOutput, error) {
	if err := ctx.Err(); err != nil {
		return RulesOutput{}, err
	}
	if input.ProjectID == "" {
		return RulesOutput{}, errors.New("mrApprovalRules: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return RulesOutput{}, toolutil.ErrRequiredInt64("mrApprovalRules", "merge_request_iid")
	}
	path := fmt.Sprintf("projects/%s/merge_requests/%d/approval_rules", gl.PathEscape(string(input.ProjectID)), input.MRIID)
	opts := &gl.ListOptions{}
	toolutil.ApplyListOptions(opts, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	rules, resp, err := rawListApprovalRules(ctx, client, path, opts)
	if err != nil {
		if toolutil.IsNotFound(err) {
			return RulesOutput{}, fmt.Errorf("mrApprovalRules: merge request approval rules require GitLab Premium or higher. This instance appears to be running Community Edition: %w", err)
		}
		return RulesOutput{}, toolutil.WrapErrWithStatusHint("mrApprovalRules", err, http.StatusNotFound,
			"verify project_id + merge_request_iid with merge_request.list; rules-per-MR require Premium/Ultimate")
	}
	out := RulesOutput{Pagination: toolutil.PaginationFromResponse(resp)}
	for _, r := range rules {
		if r != nil {
			out.Rules = append(out.Rules, rawRuleToOutput(r))
		}
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// Config reports who has approved a merge request and whether the calling user
// can and has, and on an Enterprise Edition instance the merge request's
// approval state besides.
//
// It is not a Premium action, though it long said so: GitLab answers this
// endpoint on Community Edition, and the approval *rules* that do need Premium
// are [Rules] and [State].
func Config(ctx context.Context, client *gitlabclient.Client, input ConfigInput) (ConfigOutput, error) {
	if err := ctx.Err(); err != nil {
		return ConfigOutput{}, err
	}
	if input.ProjectID == "" {
		return ConfigOutput{}, errors.New("mrApprovalConfig: project_id is required")
	}
	if input.MRIID <= 0 {
		return ConfigOutput{}, toolutil.ErrRequiredInt64("mrApprovalConfig", "merge_request_iid")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	cfg, _, err := client.GL().MergeRequestApprovals.GetConfiguration(string(input.ProjectID), input.MRIID, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsNotFound(err) {
			return ConfigOutput{}, toolutil.WrapErrWithHint("mrApprovalConfig", err,
				"verify project_id + merge_request_iid with merge_request.list; this endpoint is available on every tier, so a 404 is a wrong identifier rather than a missing license")
		}
		return ConfigOutput{}, toolutil.WrapErrWithStatusHint("mrApprovalConfig", err, http.StatusForbidden,
			"the caller must be able to see the merge request; verify project_id + merge_request_iid")
	}
	state, err := CapturedEnterpriseState(cfg, captured)
	if err != nil {
		return ConfigOutput{}, toolutil.WrapErr("mrApprovalConfig", err)
	}
	out := configToOutput(cfg, state)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// Reset clears all existing approvals on a merge request.
func Reset(ctx context.Context, client *gitlabclient.Client, input ResetInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("mrApprovalReset: project_id is required")
	}
	if input.MRIID <= 0 {
		return toolutil.ErrRequiredInt64("mrApprovalReset", "merge_request_iid")
	}
	_, err := client.GL().MergeRequestApprovals.ResetApprovalsOfMergeRequest(string(input.ProjectID), input.MRIID, gl.WithContext(ctx))
	if err != nil {
		// GitLab refuses a caller who may not reset with 401, and the only 404
		// this route answers is a merge request it cannot find, so the bot rule
		// belongs to the refusal and the 404 names the identifiers alone.
		if toolutil.IsPermissionRefusal(err) {
			return toolutil.WrapErrWithHint("mrApprovalReset", err, hintResetRefused)
		}
		return toolutil.WrapErrWithStatusHint("mrApprovalReset", err, http.StatusNotFound,
			"verify project_id and merge_request_iid with merge_request.get")
	}
	return nil
}

// hintResetRefused is what a refused reset needs: GitLab lets only a bot user
// that may approve the merge request reset its approvals, which is a project
// or group access token or a service account, and refuses a person's token
// and a merge request that is already merged with the same 401
// (lib/api/merge_request_approvals.rb:148).
const hintResetRefused = "only a bot user that may approve this merge request can reset its approvals, meaning a project or group access token or a service account; a person's token is refused, and so is a merge request that is already merged (check its state with merge_request.get)"

// CreateRule creates a new approval rule on a merge request.
func CreateRule(ctx context.Context, client *gitlabclient.Client, input CreateRuleInput) (RuleOutput, error) {
	if err := ctx.Err(); err != nil {
		return RuleOutput{}, err
	}
	if input.ProjectID == "" {
		return RuleOutput{}, errors.New("mrApprovalRuleCreate: project_id is required")
	}
	if input.MRIID <= 0 {
		return RuleOutput{}, toolutil.ErrRequiredInt64("mrApprovalRuleCreate", "merge_request_iid")
	}
	if input.Name == "" {
		return RuleOutput{}, errors.New("mrApprovalRuleCreate: name is required")
	}

	opts := &createRuleOptions{
		Name:              new(input.Name),
		ApprovalsRequired: new(input.ApprovalsRequired),
	}
	if len(input.Usernames) > 0 {
		opts.Usernames = new(input.Usernames)
	}
	if input.ApprovalProjectRuleID != 0 {
		opts.ApprovalProjectRuleID = new(input.ApprovalProjectRuleID)
	}
	if len(input.UserIDs) > 0 {
		opts.UserIDs = new(input.UserIDs)
	}
	if len(input.GroupIDs) > 0 {
		opts.GroupIDs = new(input.GroupIDs)
	}

	path := fmt.Sprintf("projects/%s/merge_requests/%d/approval_rules", gl.PathEscape(string(input.ProjectID)), input.MRIID)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	rule, err := rawMutateApprovalRule(ctx, client, http.MethodPost, path, opts)
	if err != nil {
		return RuleOutput{}, toolutil.WrapErrWithStatusHint("mrApprovalRuleCreate", err, http.StatusBadRequest,
			"requires Maintainer + Premium/Ultimate; user_ids/group_ids must be project members; rule_type must be 'regular' or 'any_approver'; cannot have multiple any_approver rules")
	}
	out := rawRuleToOutput(rule)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// UpdateRule updates an existing approval rule on a merge request.
func UpdateRule(ctx context.Context, client *gitlabclient.Client, input UpdateRuleInput) (RuleOutput, error) {
	if err := ctx.Err(); err != nil {
		return RuleOutput{}, err
	}
	if input.ProjectID == "" {
		return RuleOutput{}, errors.New("mrApprovalRuleUpdate: project_id is required")
	}
	if input.MRIID <= 0 {
		return RuleOutput{}, toolutil.ErrRequiredInt64("mrApprovalRuleUpdate", "merge_request_iid")
	}
	if input.ApprovalRuleID <= 0 {
		return RuleOutput{}, toolutil.ErrRequiredInt64("mrApprovalRuleUpdate", "approval_rule_id")
	}

	if input.RemoveHiddenGroups != nil && input.GroupIDs == nil {
		return RuleOutput{}, errors.New("mrApprovalRuleUpdate: remove_hidden_groups only says what happens to the hidden groups while group_ids replaces the rule's groups: send group_ids with it, [] to keep none")
	}

	opts := &updateRuleOptions{RemoveHiddenGroups: input.RemoveHiddenGroups}
	if input.Name != "" {
		opts.Name = new(input.Name)
	}
	if input.ApprovalsRequired != nil {
		opts.ApprovalsRequired = input.ApprovalsRequired
	}
	// Presence decides, never emptiness: [] takes every user or group off
	// the rule, which GitLab stores (measured on 19.5.0-ee, issue 1306).
	if input.UserIDs != nil {
		opts.UserIDs = new(input.UserIDs)
	}
	if input.GroupIDs != nil {
		opts.GroupIDs = new(input.GroupIDs)
	}
	if input.Usernames != nil {
		opts.Usernames = new(input.Usernames)
	}

	path := fmt.Sprintf("projects/%s/merge_requests/%d/approval_rules/%d", gl.PathEscape(string(input.ProjectID)), input.MRIID, input.ApprovalRuleID)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	rule, err := rawMutateApprovalRule(ctx, client, http.MethodPut, path, opts)
	if err != nil {
		return RuleOutput{}, toolutil.WrapErrWithStatusHint("mrApprovalRuleUpdate", err, http.StatusNotFound,
			"verify approval_rule_id with merge_request.approval_rules; requires Maintainer; cannot change rule_type after creation")
	}
	out := rawRuleToOutput(rule)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// DeleteRule removes an approval rule from a merge request.
func DeleteRule(ctx context.Context, client *gitlabclient.Client, input DeleteRuleInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("mrApprovalRuleDelete: project_id is required")
	}
	if input.MRIID <= 0 {
		return toolutil.ErrRequiredInt64("mrApprovalRuleDelete", "merge_request_iid")
	}
	if input.ApprovalRuleID <= 0 {
		return toolutil.ErrRequiredInt64("mrApprovalRuleDelete", "approval_rule_id")
	}
	_, err := client.GL().MergeRequestApprovals.DeleteApprovalRule(string(input.ProjectID), input.MRIID, input.ApprovalRuleID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("mrApprovalRuleDelete", err, http.StatusForbidden,
			"requires Maintainer role; verify approval_rule_id with merge_request.approval_rules; deletion is irreversible")
	}
	return nil
}

// ---------------------------------------------------------------------------
// Markdown formatters
// ---------------------------------------------------------------------------.
