// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// approval_rule_counts.go reads approval_rules_attributes, the approvals a
// merge request create and update can ask for beside the merge request's own
// fields. GitLab leaves it out of its REST documentation and applies it for a
// caller who may change the merge request's approvers
// (ee/lib/ee/api/merge_requests.rb, ApprovalRules::ParamsFilteringService).

package mergerequests

import (
	"fmt"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// approvalsRequiredMost is ApprovalRuleLike::APPROVALS_REQUIRED_MAX, the most
// approvals a rule can ask for.
const approvalsRequiredMost = 100

// NewApprovalRuleCount is the entry of approval_rules_attributes a create
// takes. The route declares an id beside the count, which names a rule the
// merge request has, and one that does not exist yet has none.
type NewApprovalRuleCount struct {
	ApprovalsRequired *int64 `json:"approvals_required" jsonschema:"Approvals the merge request needs from any eligible member, 0 to 100,required"`
}

// ApprovalRuleCount is one entry of approval_rules_attributes on an update.
type ApprovalRuleCount struct {
	ID                *int64 `json:"id,omitempty" jsonschema:"ID of a rule of the merge request, as merge_request.approval_rules lists it. Omit it to add the rule any eligible member can satisfy, which a merge request holds once"`
	ApprovalsRequired *int64 `json:"approvals_required" jsonschema:"Approvals the rule asks for, 0 to 100,required"`
}

// checkNewApprovalRuleCounts refuses the entries a create cannot apply, as
// [checkApprovalRuleCounts] does for an update.
func checkNewApprovalRuleCounts(op string, rules []NewApprovalRuleCount) error {
	counts := make([]ApprovalRuleCount, len(rules))
	for i, rule := range rules {
		counts[i] = ApprovalRuleCount{ApprovalsRequired: rule.ApprovalsRequired}
	}
	return checkApprovalRuleCounts(op, counts)
}

// checkApprovalRuleCounts refuses the entries GitLab would answer with an
// error that does not say what to send: a count left out or out of range, an
// ID that names no rule, and a second entry without an ID, which would add a
// second rule any member can satisfy.
func checkApprovalRuleCounts(op string, rules []ApprovalRuleCount) error {
	added := 0
	for i, rule := range rules {
		if rule.ApprovalsRequired == nil {
			return fmt.Errorf("%s: approval_rules_attributes[%d].approvals_required is required: pass the approvals the rule asks for, 0 to %d", op, i, approvalsRequiredMost)
		}
		if *rule.ApprovalsRequired < 0 || *rule.ApprovalsRequired > approvalsRequiredMost {
			return fmt.Errorf("%s: approval_rules_attributes[%d].approvals_required must be 0 to %d, got %d", op, i, approvalsRequiredMost, *rule.ApprovalsRequired)
		}
		if rule.ID == nil {
			added++
		} else if *rule.ID <= 0 {
			return fmt.Errorf("%s: approval_rules_attributes[%d].id must be the ID of a rule merge_request.approval_rules lists, got %d", op, i, *rule.ID)
		}
	}
	if added > 1 {
		return fmt.Errorf("%s: approval_rules_attributes takes one entry without an id, since a merge request holds one rule any member can satisfy: to name who approves, use merge_request.approval_rule_create", op)
	}
	return nil
}

// checkApprovalsNotAlone refuses an update that changes nothing but the
// approvals the merge request asks for. PUT
// /projects/:id/merge_requests/:merge_request_iid declares
// approvals_before_merge and approval_rules_attributes, and its
// at-least-one-of list leaves both out, lock_version too
// (API::MergeRequests.update_params_at_least_one_of, lib/api/merge_requests.rb
// at v19.7.0-ee, which EE does not extend), so GitLab answers a body without
// any other field 400. Beside one it applies them, so the refusal says to send
// one, or to change the rule on its own route.
func checkApprovalsNotAlone(input UpdateInput, opts *gl.UpdateMergeRequestOptions, nulls toolutil.BodyEdit) error {
	var asked []string
	if input.ApprovalsBeforeMerge != nil {
		asked = append(asked, "approvals_before_merge")
	}
	if input.ApprovalRulesAttributes != nil {
		asked = append(asked, "approval_rules_attributes")
	}
	counted := *opts
	counted.LockVersion = nil
	if len(asked) == 0 || len(nulls.Set) > 0 || counted != (gl.UpdateMergeRequestOptions{}) {
		return nil
	}
	return fmt.Errorf("mrUpdate: GitLab refuses an update that changes nothing but %s: change the rule with merge_request.approval_rule_update, or send another field beside it, for example title with its current value (lock_version does not count)", strings.Join(asked, " and "))
}
