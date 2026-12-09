// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mrapprovals

import (
	"context"
	"errors"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opLegacyApprovalsSet names the operation in every error the handler returns.
const opLegacyApprovalsSet = "mrLegacyApprovalsRequiredSet"

// hintLegacyApprovalsRefused is what a refusal of the deprecated write names:
// GitLab refuses it when the project forbids overriding approvals per merge
// request, to a caller who may not update the merge request, and on an
// instance without approval rules.
const hintLegacyApprovalsRefused = "the deprecated approvals write needs GitLab Premium or Ultimate, a caller who may update the merge request, and a project that allows overriding approvals per merge request (merge_request.approval_settings_project_get). Prefer merge_request.approval_rule_create and merge_request.approval_rule_update, which replaced it"

// LegacyApprovalsInput names the merge request and the approvals it is to
// require.
type LegacyApprovalsInput struct {
	ProjectID         toolutil.StringOrInt `json:"project_id"         jsonschema:"Project ID or URL-encoded path,required"`
	MRIID             int64                `json:"merge_request_iid"  jsonschema:"Merge request internal ID,required"`
	ApprovalsRequired int64                `json:"approvals_required" jsonschema:"Approvals the merge request is to require,required"`
}

// legacyApprovalsCapture is what the captured answer is read for. The route
// answers API::Entities::ApprovalState, the merge request's approval state,
// while client-go's ChangeApprovalConfiguration decodes it into
// MergeRequest, which models the merge request's own identity and none of
// the approval keys below, merge_status among them (ADR-0021).
type legacyApprovalsCapture struct {
	MergeStatus                    *string                        `json:"merge_status"`
	Approved                       bool                           `json:"approved"`
	UserHasApproved                bool                           `json:"user_has_approved"`
	UserCanApprove                 bool                           `json:"user_can_approve"`
	ApprovedBy                     []*gl.MergeRequestApproverUser `json:"approved_by"`
	ApprovalsRequired              *int64                         `json:"approvals_required"`
	ApprovalsLeft                  *int64                         `json:"approvals_left"`
	RequirePasswordToApprove       *bool                          `json:"require_password_to_approve"`
	SuggestedApprovers             []toolutil.UserBasicOutput     `json:"suggested_approvers"`
	Approvers                      []ApproverOutput               `json:"approvers"`
	ApproverGroups                 []ApproverGroupOutput          `json:"approver_groups"`
	ApprovalRulesLeft              []ApprovalRuleShortOutput      `json:"approval_rules_left"`
	HasApprovalRules               *bool                          `json:"has_approval_rules"`
	MergeRequestApproversAvailable *bool                          `json:"merge_request_approvers_available"`
	MultipleApprovalRulesAvailable *bool                          `json:"multiple_approval_rules_available"`
	InvalidApproversRules          []ApprovalRuleShortOutput      `json:"invalid_approvers_rules"`
}

// LegacyApprovalsRequiredSet sets how many approvals a merge request requires
// through POST /projects/:id/merge_requests/:merge_request_iid/approvals, which
// GitLab deprecated in 16.0 for the merge request's approval rules and still
// serves. It answers with the approval state the write left, the shape
// merge_request.approval_config publishes.
func LegacyApprovalsRequiredSet(ctx context.Context, client *gitlabclient.Client, input LegacyApprovalsInput) (ConfigOutput, error) {
	if err := checkMRRef(ctx, opLegacyApprovalsSet, input.ProjectID, input.MRIID); err != nil {
		return ConfigOutput{}, err
	}
	if input.ApprovalsRequired < 0 {
		return ConfigOutput{}, errors.New(opLegacyApprovalsSet + ": approvals_required cannot be negative, and 0 requires no approvals")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	//nolint:staticcheck // SA1019: the deprecated route is the action's subject, and GitLab still serves it.
	opts := &gl.ChangeMergeRequestApprovalConfigurationOptions{ApprovalsRequired: new(input.ApprovalsRequired)}
	mr, _, err := client.GL().MergeRequestApprovals.ChangeApprovalConfiguration(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsPermissionRefusal(err) {
			return ConfigOutput{}, toolutil.WrapErrWithHint(opLegacyApprovalsSet, err, hintLegacyApprovalsRefused)
		}
		return ConfigOutput{}, toolutil.WrapErrWithMessage(opLegacyApprovalsSet, err)
	}
	var state legacyApprovalsCapture
	if err = captured.Decode(&state); err != nil {
		return ConfigOutput{}, toolutil.WrapErr(opLegacyApprovalsSet, err)
	}
	out := legacyApprovalsOutput(state)
	// The merge request's identity comes off client-go's decode, which always
	// carries it on this Enterprise-only route and is never nil once the call
	// succeeds. It is copied here rather than in a converter taking the
	// decoded MergeRequest, which the 1:1 audit would read as a second
	// client-go struct ConfigOutput models.
	out.ID, out.IID, out.ProjectID = new(mr.ID), new(mr.IID), new(mr.ProjectID)
	out.Title, out.Description, out.State = new(mr.Title), new(mr.Description), new(mr.State)
	out.CreatedAt, out.UpdatedAt = toolutil.RFC3339Ptr(mr.CreatedAt), toolutil.RFC3339Ptr(mr.UpdatedAt)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// legacyApprovalsOutput assembles the approval state off the capture; the
// handler adds the merge request's identity.
func legacyApprovalsOutput(s legacyApprovalsCapture) ConfigOutput {
	return ConfigOutput{
		Approved:        s.Approved,
		UserHasApproved: s.UserHasApproved,
		UserCanApprove:  s.UserCanApprove,
		ApprovedBy:      approverUserOutputs(s.ApprovedBy),
		// The Enterprise approval state's fields, promoted from the embedded
		// EnterpriseApprovalState.
		MergeStatus:                    s.MergeStatus,
		ApprovalsRequired:              s.ApprovalsRequired,
		ApprovalsLeft:                  s.ApprovalsLeft,
		RequirePasswordToApprove:       s.RequirePasswordToApprove,
		SuggestedApprovers:             s.SuggestedApprovers,
		Approvers:                      s.Approvers,
		ApproverGroups:                 s.ApproverGroups,
		ApprovalRulesLeft:              s.ApprovalRulesLeft,
		HasApprovalRules:               s.HasApprovalRules,
		MergeRequestApproversAvailable: s.MergeRequestApproversAvailable,
		MultipleApprovalRulesAvailable: s.MultipleApprovalRulesAvailable,
		InvalidApproversRules:          s.InvalidApproversRules,
	}
}
