// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// mergerequests_rroute_test.go covers the licensed merge request routes no
// other action sends: one approval rule read by its ID, a merge request's
// rules as the approval settings API renders them, the approvals write
// GitLab deprecated in 16.0, the merge requests one blocks, one dependency
// read by its ID, and Code Review Analytics.

package ee

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrapprovals"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestMRApprovalRules_GetSettingsAndLegacyWrite creates a rule on a fresh
// merge request of each surface, reads it back by its ID and among the
// approval settings, sets the approvals the merge request requires through
// the deprecated write, and deletes the rule again.
func TestMRApprovalRules_GetSettingsAndLegacyWrite(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		f := newApprovalFixture(e, "apprget")
		params := map[string]any{"project_id": f.project.IDParam(), "merge_request_iid": f.mr.IID}

		name := e.Name("rule")
		created := harness.Do[mrapprovals.RuleOutput](s, actionMRApprovalRuleCreate, withParams(params, map[string]any{
			"name": name, "approvals_required": 1, "user_ids": []int64{e.Runtime().UserID},
		}))
		if created.ID == 0 {
			e.T.Fatalf("approval_rule_create answered %+v, want a rule with an ID", created)
		}

		read := harness.Do[mrapprovals.RuleOutput](s, actionMRApprovalRuleGet, withParams(params, map[string]any{"approval_rule_id": created.ID}))
		if read.ID != created.ID || read.Name != name || read.ApprovalsRequired != 1 {
			e.T.Errorf("approval_rule_get answered %+v, want rule %d named %q requiring 1", read, created.ID, name)
		}

		settings := harness.Do[mrapprovals.MRSettingsOutput](s, actionMRApprovalSettingsMRGet, params)
		names := make([]string, 0, len(settings.Rules))
		for _, rule := range settings.Rules {
			names = append(names, rule.Name)
		}
		e.T.Logf("approval settings: overwritten=%t rules=%q", settings.ApprovalRulesOverwritten, names)
		if len(settings.Rules) == 0 {
			e.T.Errorf("approval_settings_mr_get lists no rule for a merge request that carries rule %q", name)
		}

		legacy := harness.Do[mrapprovals.ConfigOutput](s, actionMRLegacyApprovalsSet, withParams(params, map[string]any{"approvals_required": 1}))
		if legacy.IID == nil || *legacy.IID != f.mr.IID || legacy.ApprovalsRequired == nil {
			e.T.Errorf("legacy_approvals_required_set published iid %v and approvals_required %v, want !%d and a count", legacy.IID, legacy.ApprovalsRequired, f.mr.IID)
		}
		e.T.Logf("after the legacy write: approvals_required=%v approvals_left=%v", legacy.ApprovalsRequired, legacy.ApprovalsLeft)

		harness.DoVoid(s, actionMRApprovalRuleDelete, withParams(params, map[string]any{"approval_rule_id": created.ID}))
	})
}

// TestMRDependencies_BlockeesAndOneDependency makes one merge request block
// another on each surface, lists what the blocker blocks, reads the
// dependency by its ID from the blocked side, and removes it.
func TestMRDependencies_BlockeesAndOneDependency(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		blocking := newApprovalFixture(e, "mrblockees")
		dependentBranch := fixture.NewBranch(e, blocking.project, e.Name("blocked"))
		fixture.CommitFile(e, blocking.project, dependentBranch.Name, "blocked.txt", "blocked fixture\n", "add the blocked fixture")
		dependent := fixture.NewMergeRequest(e, blocking.project, dependentBranch.Name, blocking.project.DefaultBranch, "blocked fixture")
		dependentParams := map[string]any{"project_id": blocking.project.IDParam(), "merge_request_iid": dependent.IID}
		blockingParams := map[string]any{"project_id": blocking.project.IDParam(), "merge_request_iid": blocking.mr.IID}

		created := harness.Do[mergerequests.DependencyOutput](s, actionMRDependencyCreate, withParams(dependentParams, map[string]any{
			"blocking_merge_request_id": blocking.mr.ID,
		}))
		if created.ID == 0 {
			e.T.Fatalf("dependency_create answered %+v, want a block record", created)
		}

		blockees := harness.Do[mergerequests.BlockeesOutput](s, actionMRBlockeesList, blockingParams)
		found := false
		for _, d := range blockees.Blockees {
			if d.ID == created.ID && d.BlockedMergeRequest != nil && d.BlockedMergeRequest.IID == dependent.IID {
				found = true
			}
		}
		if !found {
			e.T.Errorf("blockees_list of !%d is %+v, want dependency %d naming !%d as blocked", blocking.mr.IID, blockees.Blockees, created.ID, dependent.IID)
		}

		read := harness.Do[mergerequests.DependencyOutput](s, actionMRDependencyGet, withParams(dependentParams, map[string]any{"block_id": created.ID}))
		if read.ID != created.ID || read.BlockingMergeRequest == nil || read.BlockingMergeRequest.IID != blocking.mr.IID {
			e.T.Errorf("dependency_get answered %+v, want dependency %d with !%d blocking", read, created.ID, blocking.mr.IID)
		}

		harness.DoVoid(s, actionMRDependencyDelete, withParams(dependentParams, map[string]any{"blocking_merge_request_id": created.ID}))
		refused := harness.Refused(s, actionMRDependencyGet, withParams(dependentParams, map[string]any{"block_id": created.ID}), harness.FailureNotFound)
		e.T.Logf("the removed dependency is refused: %s", refused)
	})
}

// TestMRCodeReviewAnalytics_ListsAProjectsOpenMergeRequests reads the code
// review metrics of a project with one open merge request on each surface,
// with and without a label filter. GitLab lists only the merge requests a
// review has started on, so the scenario holds the answer to its shape
// rather than to a count.
func TestMRCodeReviewAnalytics_ListsAProjectsOpenMergeRequests(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) approvalFixture {
		return newApprovalFixture(e, "codereview")
	}, func(e *harness.Env, surface harness.Surface, f approvalFixture) {
		s := e.On(surface)

		all := harness.Do[mergerequests.CodeReviewAnalyticsOutput](s, actionMRCodeReviewAnalytics, map[string]any{"project_id": f.project.ID})
		for _, mr := range all.MergeRequests {
			if mr.ProjectID != f.project.ID {
				e.T.Errorf("code_review_analytics of project %d lists %+v, which belongs to project %d", f.project.ID, mr, mr.ProjectID)
			}
		}
		e.T.Logf("code review analytics: %d merge request(s) in review", len(all.MergeRequests))

		filtered := harness.Do[mergerequests.CodeReviewAnalyticsOutput](s, actionMRCodeReviewAnalytics, map[string]any{
			"project_id": f.project.ID, "label_name": []string{"e2e-no-such-label"},
		})
		if len(filtered.MergeRequests) != 0 {
			e.T.Errorf("code_review_analytics filtered by a label no merge request carries lists %d merge request(s)", len(filtered.MergeRequests))
		}
	})
}
