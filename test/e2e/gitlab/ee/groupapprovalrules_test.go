// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// groupapprovalrules_test.go covers a group's merge request approval rules
// through the server: create one, find it in the listing and change the
// approvals it requires, once per surface. GitLab serves the routes behind
// the development flag approval_group_rules, off by default, so the
// scenario pins it on for its length and puts it back. GitLab mounts no
// delete route for a group rule; the fixture group's removal takes it.

package ee

import (
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupapprovalrules"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// flagApprovalGroupRules is the flag GitLab serves group approval rules
// behind (ee/lib/api/group_approval_rules.rb), off by default.
const flagApprovalGroupRules = "approval_group_rules"

// TestGroupApprovalRules_Lifecycle_CreateListUpdate pins the flag on and, on
// every surface, creates a rule in a group of its own, finds it in the
// listing and raises the approvals it requires. A flag this GitLab does not
// define belongs to a release the API predates, and the scenario logs it
// and stops.
//
// Each surface makes its own group: a rule that names no approver is
// GitLab's any_approver rule, of which a group holds one ("any-approver for
// the group already exists"), so a second surface creating it on a shared
// group would be refused 400.
func TestGroupApprovalRules_Lifecycle_CreateListUpdate(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	if !fixture.FeatureDefined(e, flagApprovalGroupRules) {
		e.T.Logf("this GitLab does not define %s, so the group approval rules API is not in this release", flagApprovalGroupRules)
		return
	}
	fixture.PinFeature(e, flagApprovalGroupRules, true)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("grprules"))
		s := e.On(surface)
		params := map[string]any{"group_id": group.IDParam()}
		name := e.Name("rule")

		created := harness.Do[groupapprovalrules.Output](s, actionGroupApprovalRuleCreate, withParams(params, map[string]any{
			"name": name, "approvals_required": 1,
		}))
		if created.ID == 0 || created.Name != name || created.ApprovalsRequired != 1 {
			e.T.Fatalf("%s answered %+v, want rule %q requiring one approval", actionGroupApprovalRuleCreate, created, name)
		}

		listed := harness.Do[groupapprovalrules.ListOutput](s, actionGroupApprovalRuleList, params)
		if !slices.ContainsFunc(listed.Rules, func(r groupapprovalrules.Output) bool { return r.ID == created.ID }) {
			e.T.Errorf("the group's approval rules do not hold rule %d: %+v", created.ID, listed.Rules)
		}

		updated := harness.Do[groupapprovalrules.Output](s, actionGroupApprovalRuleUpdate, withParams(params, map[string]any{
			"approval_rule_id": created.ID, "approvals_required": 2,
		}))
		if updated.ID != created.ID || updated.ApprovalsRequired != 2 {
			e.T.Errorf("%s answered %+v, want rule %d requiring two approvals", actionGroupApprovalRuleUpdate, updated, created.ID)
		}
	})
}
