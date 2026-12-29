// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// mergerequests_test.go covers the licensed half of the merge request
// group: the approval settings of a project and of a group, a request's
// approval state and rules, the reset of its approvals, the blocking
// dependencies between two requests, and the merge request that adds a CI/CD
// configuration, a route only the EE codebase mounts.
//
// The approval reset is the one scenario that needs a second credential.
// GitLab allows that call to a bot user alone, one holding a project or a
// group token, and answers a person with 401; so the request is approved
// and reset from a private session started on a group token, and the run's
// own session then reads that no approval is left.

package ee

import (
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrapprovals"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrapprovalsettings"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The propagation waits: a bot minted a moment ago is not yet a member
// every endpoint recognizes, and the old suite retried on that for the
// same reason.
const (
	membershipInterval = 2 * time.Second
	membershipWait     = 60 * time.Second
)

// approvalFixture is a project with an open, mergeable merge request.
type approvalFixture struct {
	project fixture.Project
	mr      fixture.MergeRequest
}

// newApprovalFixture creates the project, a branch with one commit, and the
// merge request from it. The prefix keeps the projects of the tests here
// apart in a listing.
func newApprovalFixture(e *harness.Env, prefix string, opts ...fixture.ProjectOption) approvalFixture {
	project := fixture.NewProject(e, append([]fixture.ProjectOption{fixture.WithNamePrefix(prefix)}, opts...)...)
	branch := fixture.NewBranch(e, project, e.Name(prefix))
	fixture.CommitFile(e, project, branch.Name, prefix+".txt", prefix+" fixture\n", "add the "+prefix+" fixture")
	mr := fixture.NewMergeRequest(e, project, branch.Name, project.DefaultBranch, prefix+" fixture")
	return approvalFixture{project: project, mr: mr}
}

// TestMRApprovalSettings_ProjectAndGroup_ReadAndUpdate reads the approval
// settings of a project and of a group on every surface, then turns author
// approval and approval retention on for both and reads the change off the
// answer.
//
// Replaces: TestMeta_MRApprovalSettings, TestMeta_GroupMRApprovalSettings
func TestMRApprovalSettings_ProjectAndGroup_ReadAndUpdate(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("apprset"))
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("apprset"))

		before := harness.Do[mrapprovalsettings.Output](s, actionApprovalSettingsProjectGet, map[string]any{"project_id": project.IDParam()})
		e.T.Logf("project approval settings before: author=%t committer=%t", before.AllowAuthorApproval.Value, before.AllowCommitterApproval.Value)
		updated := harness.Do[mrapprovalsettings.Output](s, actionApprovalSettingsProjectUpdate, map[string]any{
			"project_id": project.IDParam(), "allow_author_approval": true, "retain_approvals_on_push": true,
		})
		if !updated.AllowAuthorApproval.Value || !updated.RetainApprovalsOnPush.Value {
			e.T.Errorf("the project update answered author=%t retain=%t, want both true", updated.AllowAuthorApproval.Value, updated.RetainApprovalsOnPush.Value)
		}

		groupBefore := harness.Do[mrapprovalsettings.Output](s, actionApprovalSettingsGroupGet, map[string]any{"group_id": group.IDParam()})
		e.T.Logf("group approval settings before: author=%t retain=%t", groupBefore.AllowAuthorApproval.Value, groupBefore.RetainApprovalsOnPush.Value)
		groupUpdated := harness.Do[mrapprovalsettings.Output](s, actionApprovalSettingsGroupUpdate, map[string]any{
			"group_id": group.IDParam(), "allow_author_approval": true, "retain_approvals_on_push": true,
		})
		if !groupUpdated.AllowAuthorApproval.Value || !groupUpdated.RetainApprovalsOnPush.Value {
			e.T.Errorf("the group update answered author=%t retain=%t, want both true", groupUpdated.AllowAuthorApproval.Value, groupUpdated.RetainApprovalsOnPush.Value)
		}
	})
}

// mrApprovalRuleIDs lists the IDs of a request's rules.
func mrApprovalRuleIDs(rules []mrapprovals.RuleOutput) []int64 {
	ids := make([]int64, 0, len(rules))
	for _, rule := range rules {
		ids = append(ids, rule.ID)
	}
	return ids
}

// TestMRApprovalRules_Lifecycle_ReadsStateAndManagesARule reads a fresh
// request's approval state, rules and configuration, then creates, updates
// and deletes a rule of its own, once per surface on a shared request. This
// is the block the old suite kept behind an enterprise guard in its
// Community merge request file, where it never ran.
//
// Replaces: TestMeta_MRDeep
func TestMRApprovalRules_Lifecycle_ReadsStateAndManagesARule(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) approvalFixture {
		return newApprovalFixture(e, "apprrules")
	}, func(e *harness.Env, surface harness.Surface, f approvalFixture) {
		s := e.On(surface)
		params := map[string]any{"project_id": f.project.IDParam(), "merge_request_iid": f.mr.IID}

		state := harness.Do[mrapprovals.StateOutput](s, actionMRApprovalState, params)
		e.T.Logf("approval state: overwritten=%t rules=%d", state.ApprovalRulesOverwritten, len(state.Rules))
		rules := harness.Do[mrapprovals.RulesOutput](s, actionMRApprovalRules, params)
		e.T.Logf("%d approval rule(s) before the create", len(rules.Rules))
		// What the fixture guarantees is that nobody approved. Whether the
		// request counts as approved is GitLab's own reading of a request
		// that requires no approvals, which it settles as it computes the
		// request's mergeability, and a licensed run saw both answers.
		config := harness.Do[mrapprovals.ConfigOutput](s, actionMRApprovalConfig, params)
		if len(config.ApprovedBy) != 0 || config.UserHasApproved {
			e.T.Errorf("a fresh request reports %d approver(s) and user_has_approved=%t, want none", len(config.ApprovedBy), config.UserHasApproved)
		}
		// A licensed instance answers with the request's whole approval
		// state, and the license includes the approval rules this scenario
		// goes on to create.
		if config.IID == nil || *config.IID != f.mr.IID || config.MergeRequestApproversAvailable == nil || !*config.MergeRequestApproversAvailable {
			e.T.Errorf("approval_config published iid %v and merge_request_approvers_available %v, want %d and true on a licensed instance",
				config.IID, config.MergeRequestApproversAvailable, f.mr.IID)
		}

		name := e.Name("rule")
		created := harness.Do[mrapprovals.RuleOutput](s, actionMRApprovalRuleCreate, withParams(params, map[string]any{"name": name, "approvals_required": 1}))
		if created.ID == 0 {
			e.T.Fatalf("approval_rule_create answered %+v, want a rule with an ID", created)
		}

		updated := harness.Do[mrapprovals.RuleOutput](s, actionMRApprovalRuleUpdate, withParams(params, map[string]any{
			"approval_rule_id": created.ID, "name": name + "-updated", "approvals_required": 2,
		}))
		if updated.ID != created.ID || updated.Name != name+"-updated" || updated.ApprovalsRequired != 2 {
			e.T.Errorf("approval_rule_update answered %+v, want rule %d renamed to %q requiring 2", updated, created.ID, name+"-updated")
		}

		// A second rule makes the request's rules two pages long at one rule
		// per page. The request is this scenario's own and its surfaces run
		// one after another, so nothing else writes to its rules between the
		// two reads; the second rule goes again before the next surface runs.
		// It names the run's user as its approver: GitLab types a rule that
		// names nobody as any_approver and allows one per request, so a
		// second rule without approvers is refused with 400.
		second := harness.Do[mrapprovals.RuleOutput](s, actionMRApprovalRuleCreate, withParams(params, map[string]any{
			"name": e.Name("rule-page"), "approvals_required": 1, "usernames": []string{e.Runtime().Username},
		}))
		if len(second.Users) != 1 || second.Users[0].Username != e.Runtime().Username {
			e.T.Errorf("approval_rule_create with a username answered the users %+v, want %s", second.Users, e.Runtime().Username)
		}
		kept := harness.Do[mrapprovals.RuleOutput](s, actionMRApprovalRuleUpdate, withParams(params, map[string]any{
			"approval_rule_id": second.ID, "usernames": []string{e.Runtime().Username}, "group_ids": []int64{}, "remove_hidden_groups": true,
		}))
		if len(kept.Users) != 1 || len(kept.Groups) != 0 {
			e.T.Errorf("approval_rule_update answered %d user(s) and %d group(s), want the one user named and no group", len(kept.Users), len(kept.Groups))
		}
		assertPagesOneAtATime(e, s, actionMRApprovalRules, params, func(out mrapprovals.RulesOutput) ([]string, toolutil.PaginationOutput) {
			return idKeys(mrApprovalRuleIDs(out.Rules)), out.Pagination
		})
		harness.DoVoid(s, actionMRApprovalRuleDelete, withParams(params, map[string]any{"approval_rule_id": second.ID}))

		harness.DoVoid(s, actionMRApprovalRuleDelete, withParams(params, map[string]any{"approval_rule_id": created.ID}))
		remaining := harness.Do[mrapprovals.RulesOutput](s, actionMRApprovalRules, params)
		if containsID(mrApprovalRuleIDs(remaining.Rules), created.ID) {
			e.T.Errorf("rule %d is still listed after its delete", created.ID)
		}
	})
}

// TestMRApprovalReset_GroupBot_ClearsTheApproval approves a request from a
// session started on a group bot's token, resets the approvals from that
// same session, and reads from the run's own session that none is left.
// The bot is the request's only approver, through a rule that names it.
//
// The bot's session is served the Free catalog on a licensed instance, since
// the license endpoint answers administrators only, and the two actions it
// makes are Free: what the license gates is the rule that makes the bot an
// approver, which the run's own session creates.
//
// Replaces: TestMeta_MRDeep
func TestMRApprovalReset_GroupBot_ClearsTheApproval(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("apprreset"))
		f := newApprovalFixture(e, "apprreset", fixture.InGroup(group))
		bot := fixture.NewGroupToken(e, group, gl.OwnerPermissions)
		params := map[string]any{"project_id": f.project.IDParam(), "merge_request_iid": f.mr.IID}

		// The rule is retried while the bot's membership propagates, the
		// window the old suite met as 400s and 404s on this same call.
		rule := harness.Eventually(s, actionMRApprovalRuleCreate, withParams(params, map[string]any{
			"name": e.Name("bot-rule"), "approvals_required": 1, "user_ids": []int64{bot.UserID},
		}), membershipInterval, membershipWait, func(out mrapprovals.RuleOutput) bool { return out.ID != 0 })
		e.T.Logf("rule %d names the bot user %d as the approver", rule.ID, bot.UserID)

		botSession := e.Session(harness.ServerConfig{Surface: surface, Token: bot.Value, Private: true})
		approved := harness.Eventually(botSession, actionMRApprove, params, membershipInterval, membershipWait,
			func(out mergerequests.ApproveOutput) bool { return out.ApprovedBy > 0 })
		e.T.Logf("the bot approved: approved=%t by %d", approved.Approved, approved.ApprovedBy)
		assertListedByApproverUsername(e, s, group, f)

		harness.DoVoid(botSession, actionMRApprovalReset, params)

		config := harness.Do[mrapprovals.ConfigOutput](s, actionMRApprovalConfig, params)
		if len(config.ApprovedBy) != 0 {
			e.T.Errorf("the request still lists %d approver(s) after the reset: %+v", len(config.ApprovedBy), config.ApprovedBy)
		}
		// The reset leaves the bot's rule unsatisfied, which only the
		// Enterprise approval state can say: an approval is missing again.
		if config.ApprovalsLeft == nil || *config.ApprovalsLeft < 1 {
			e.T.Errorf("approval_config after the reset published approvals_left %v, want at least the bot's one", config.ApprovalsLeft)
		}
	})
}

// assertListedByApproverUsername reads the approver of the fixture's request
// and filters the three merge request listings by that username, by Any and by
// None. The first two find the request and None does not. GitLab declares the
// filter on Enterprise Edition alone, which is why it is asserted here.
func assertListedByApproverUsername(e *harness.Env, s *harness.Session, group fixture.Group, f approvalFixture) {
	e.T.Helper()

	config := harness.Do[mrapprovals.ConfigOutput](s, actionMRApprovalConfig,
		map[string]any{"project_id": f.project.IDParam(), "merge_request_iid": f.mr.IID})
	if len(config.ApprovedBy) != 1 || config.ApprovedBy[0].User == nil {
		e.T.Fatalf("the approved request names %d approver(s), want the bot alone: %+v", len(config.ApprovedBy), config.ApprovedBy)
	}
	username := config.ApprovedBy[0].User.Username

	listings := []struct {
		action harness.ActionID
		params map[string]any
	}{
		{action: actionMRList, params: map[string]any{"project_id": f.project.IDParam()}},
		{action: actionMRListGroup, params: map[string]any{"group_id": group.IDParam()}},
		{action: actionMRListGlobal, params: map[string]any{"scope": "all", "source_project_id": f.project.ID}},
	}
	filters := []struct {
		name  string
		value string
		want  int
	}{
		{name: "the approver", value: username, want: 1},
		{name: "Any", value: "Any", want: 1},
		{name: "None", value: "None", want: 0},
	}
	for _, listing := range listings {
		for _, filter := range filters {
			e.Run(string(listing.action)+" "+filter.name, func(e *harness.Env) {
				listed := harness.Do[mergerequests.ListOutput](s.In(e), listing.action,
					withParams(listing.params, map[string]any{"approved_by_usernames": []string{filter.value}}))
				if len(listed.MergeRequests) != filter.want {
					e.T.Errorf("%s with approved_by_usernames [%s] listed %d request(s), want %d", listing.action, filter.value, len(listed.MergeRequests), filter.want)
				}
			})
		}
	}
}

// TestMRDependencies_Lifecycle_BlocksThenUnblocksARequest opens two
// requests in one project, makes the first block the second, finds the
// block in the second's listing and removes it, once per surface. The
// create names the blocking request by its instance-wide ID and the delete
// names the block record, which is the shape GitLab gives both.
//
// Replaces: TestMeta_MRBlockingDependencies, TestIndividual_MRDependenciesList
func TestMRDependencies_Lifecycle_BlocksThenUnblocksARequest(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		blocking := newApprovalFixture(e, "mrdeps")
		dependentBranch := fixture.NewBranch(e, blocking.project, e.Name("dependent"))
		fixture.CommitFile(e, blocking.project, dependentBranch.Name, "dependent.txt", "dependent fixture\n", "add the dependent fixture")
		dependent := fixture.NewMergeRequest(e, blocking.project, dependentBranch.Name, blocking.project.DefaultBranch, "dependent fixture")
		params := map[string]any{"project_id": blocking.project.IDParam(), "merge_request_iid": dependent.IID}

		fresh := harness.Do[mergerequests.DependenciesOutput](s, actionMRDependenciesList, params)
		if len(fresh.Dependencies) != 0 {
			e.T.Errorf("a fresh request lists %d dependencies: %+v", len(fresh.Dependencies), fresh.Dependencies)
		}

		created := harness.Do[mergerequests.DependencyOutput](s, actionMRDependencyCreate, withParams(params, map[string]any{
			"blocking_merge_request_id": blocking.mr.ID,
		}))
		if created.ID == 0 || created.BlockingMergeRequest == nil || created.BlockingMergeRequest.IID != blocking.mr.IID {
			e.T.Fatalf("dependency_create answered %+v, want a block record naming request !%d", created, blocking.mr.IID)
		}

		blocked := harness.Do[mergerequests.DependenciesOutput](s, actionMRDependenciesList, params)
		if len(blocked.Dependencies) != 1 {
			e.T.Errorf("the blocked request lists %d dependencies, want the one: %+v", len(blocked.Dependencies), blocked.Dependencies)
		}

		// A second blocker makes the dependent request's blockers two pages
		// long at one per page; both requests are this surface's own, so
		// nothing else writes to the list between the two reads.
		secondBranch := fixture.NewBranch(e, blocking.project, e.Name("blocker"))
		fixture.CommitFile(e, blocking.project, secondBranch.Name, "blocker.txt", "second blocker\n", "add the second blocker")
		secondBlocker := fixture.NewMergeRequest(e, blocking.project, secondBranch.Name, blocking.project.DefaultBranch, "second blocker")
		secondBlock := harness.Do[mergerequests.DependencyOutput](s, actionMRDependencyCreate, withParams(params, map[string]any{
			"blocking_merge_request_id": secondBlocker.ID,
		}))
		assertPagesOneAtATime(e, s, actionMRDependenciesList, params, func(out mergerequests.DependenciesOutput) ([]string, toolutil.PaginationOutput) {
			ids := make([]int64, 0, len(out.Dependencies))
			for _, dependency := range out.Dependencies {
				ids = append(ids, dependency.ID)
			}
			return idKeys(ids), out.Pagination
		})
		harness.DoVoid(s, actionMRDependencyDelete, withParams(params, map[string]any{"blocking_merge_request_id": secondBlock.ID}))

		harness.DoVoid(s, actionMRDependencyDelete, withParams(params, map[string]any{"blocking_merge_request_id": created.ID}))
		unblocked := harness.Do[mergerequests.DependenciesOutput](s, actionMRDependenciesList, params)
		if len(unblocked.Dependencies) != 0 {
			e.T.Errorf("the request lists %d dependencies after the delete: %+v", len(unblocked.Dependencies), unblocked.Dependencies)
		}
	})
}

// TestMRCreateCIConfig_ProjectWithoutCI_OpensTheMergeRequest asks GitLab, on
// every surface, to open the merge request that adds its Getting-Started
// CI/CD configuration to a fresh project, whose default branch holds only a
// README, and holds the answer to a merge request from an add-ci-config
// branch into that branch. A project whose default branch already holds a
// configuration is refused with the hint that names the reason.
func TestMRCreateCIConfig_ProjectWithoutCI_OpensTheMergeRequest(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		bare := fixture.NewProject(e, fixture.WithNamePrefix("ciconfig"))

		opened := harness.Do[mergerequests.Output](s, actionMRCreateCIConfig, map[string]any{"project_id": bare.IDParam()})
		if opened.IID == 0 || opened.TargetBranch != bare.DefaultBranch || !strings.HasPrefix(opened.SourceBranch, "add-ci-config-") || opened.State != "opened" {
			e.T.Errorf("create_ci_config answered %+v, want an open merge request from add-ci-config-* into %s", opened, bare.DefaultBranch)
		}

		configured := fixture.NewProject(e, fixture.WithNamePrefix("ciconfigured"))
		fixture.CIFile(e, configured)
		refused := harness.ExpectToolError(s, actionMRCreateCIConfig, map[string]any{"project_id": configured.IDParam()}, "already holds a CI configuration")
		e.T.Logf("a project that already has a CI configuration is refused: %s", firstLine(refused))
	})
}

// TestMRReviewers_List_PagesOneReviewerAtATime gives one request two
// reviewers, the run's own user and a fixture user, and pages through them
// one at a time on every surface. GitLab pages the reviewers although the
// route declares neither page nor per_page, and the action used to read the
// first twenty with no pagination block. It is here rather than in common
// because two reviewers on one request is a licensed feature: Community
// Edition keeps the first.
func TestMRReviewers_List_PagesOneReviewerAtATime(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.SurfacesWith(e, func(e *harness.Env) approvalFixture {
		f := newApprovalFixture(e, "mrreviewerpage")
		reviewer := fixture.NewUser(e, "mrreviewerpage")
		fixture.AddProjectMember(e, f.project, reviewer, gl.DeveloperPermissions)
		fixture.ReviewMergeRequest(e, f.project, f.mr.IID, e.Runtime().UserID, reviewer.ID)
		return f
	}, func(e *harness.Env, surface harness.Surface, f approvalFixture) {
		params := map[string]any{"project_id": f.project.IDParam(), "merge_request_iid": f.mr.IID}
		assertPagesOneAtATime(e, e.On(surface), actionMRReviewers, params,
			func(out mergerequests.ReviewersOutput) ([]string, toolutil.PaginationOutput) {
				ids := make([]int64, 0, len(out.Reviewers))
				for _, reviewer := range out.Reviewers {
					ids = append(ids, reviewer.ID)
				}
				return idKeys(ids), out.Pagination
			})
	})
}
