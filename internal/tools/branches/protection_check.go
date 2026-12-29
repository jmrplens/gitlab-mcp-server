// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package branches

import (
	"context"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The params of a protected branch rule, as the comparison of the rule with a
// call names them.
const (
	paramPushLevel          = "push_access_level"
	paramMergeLevel         = "merge_access_level"
	paramUnprotectLevel     = "unprotect_access_level"
	paramAllowedToPush      = "allowed_to_push"
	paramAllowedToMerge     = "allowed_to_merge"
	paramAllowedToUnprotect = "allowed_to_unprotect"
	paramCodeOwnerApproval  = "code_owner_approval_required"
	paramAllowForcePush     = "allow_force_push"
)

// protectionAsked is what a call asks of a protected branch rule, by the
// params branch.protect and branch.update_protected share.
type protectionAsked struct {
	name                           string
	push, merge, unprotect         *int
	pushEntries                    []BranchPermissionInput
	mergeEntries, unprotectEntries []BranchRolePermissionInput
	allowForcePush, codeOwnerFlag  *bool
}

// asked reads the input of branch.protect.
func (input ProtectInput) asked() protectionAsked {
	return protectionAsked{
		push: input.PushAccessLevel, merge: input.MergeAccessLevel, unprotect: levelGiven(input.UnprotectAccessLevel),
		pushEntries: input.AllowedToPush, mergeEntries: input.AllowedToMerge, unprotectEntries: input.AllowedToUnprotect,
		allowForcePush: input.AllowForcePush, codeOwnerFlag: input.CodeOwnerApprovalRequired,
	}
}

// asked reads the input of branch.update_protected, which has a level for
// unprotecting alone.
func (input ProtectedUpdateInput) asked() protectionAsked {
	return protectionAsked{
		name: input.Name, unprotect: levelGiven(input.UnprotectAccessLevel),
		pushEntries: input.AllowedToPush, mergeEntries: input.AllowedToMerge, unprotectEntries: input.AllowedToUnprotect,
		allowForcePush: input.AllowForcePush, codeOwnerFlag: input.CodeOwnerApprovalRequired,
	}
}

// levelGiven returns an unprotect level the call gave, whose 0 is a level left
// out since nobody unprotects at No access.
func levelGiven(level int) *int {
	if level == 0 {
		return nil
	}
	return &level
}

// lists returns the three access lists of the rule out beside what the call
// asked of each. Before a write there is no rule, so out is empty and the lists
// hold only what was asked.
func (a protectionAsked) lists(out ProtectedOutput) []toolutil.ProtectedRefAccess {
	return []toolutil.ProtectedRefAccess{
		{Param: paramAllowedToPush, LevelParam: paramPushLevel, Level: a.push, Entries: askedEntries(a.pushEntries), Rows: storedRows(out.PushAccessLevels)},
		{Param: paramAllowedToMerge, LevelParam: paramMergeLevel, Level: a.merge, Entries: askedEntries(withDeployKey(a.mergeEntries)), Rows: storedRows(out.MergeAccessLevels)},
		{Param: paramAllowedToUnprotect, LevelParam: paramUnprotectLevel, Level: a.unprotect, Entries: askedEntries(withDeployKey(a.unprotectEntries)), Rows: storedRows(out.UnprotectAccessLevels)},
	}
}

// checkBeforeWrite refuses what GitLab is known to drop, before anything is
// sent. levelParam is the param of the action that names a role for pushing,
// empty when it has none.
func (a protectionAsked) checkBeforeWrite(ctx context.Context, client *gitlabclient.Client, op, levelParam string) error {
	lists := a.lists(ProtectedOutput{})
	if err := toolutil.CheckProtectedRefEntries(op, lists...); err != nil {
		return err
	}
	push := lists[0]
	push.LevelParam = levelParam
	return toolutil.CheckCommunityReadsEntries(ctx, client, op, push)
}

// compare returns out with what the comparison of the rule with the call
// found.
func (a protectionAsked) compare(client *gitlabclient.Client, write toolutil.ProtectedRefWrite, out ProtectedOutput) ProtectedOutput {
	values := toolutil.ProtectedRefFlag(paramAllowForcePush, a.allowForcePush, out.AllowForcePush)
	values = append(values, toolutil.ProtectedRefFlag(paramCodeOwnerApproval, a.codeOwnerFlag, out.CodeOwnerApprovalRequired)...)
	if a.name != "" {
		values = append(values, toolutil.ProtectedRefValue{Param: "name", Asked: a.name, Answered: out.Name})
	}
	report := toolutil.CompareProtectedRef(write, a.lists(out), values...)
	if report.Contradicted() {
		community := client.Build() == edition.BuildCommunity
		report.Reason = missingReason(report, community)
		report.NextStep = missingNextStep(report, community)
	}
	out.report = report
	return out
}

// missingReason says why GitLab leaves a part of a write out, where what is
// missing tells. A rule that was already there misses what it never held, which
// has no reason to give.
func missingReason(report *toolutil.ProtectedRefReport, community bool) string {
	switch {
	case report.Write == toolutil.ProtectedRefExisting:
		return ""
	case community && report.Missed(paramAllowedToPush, paramAllowedToMerge, paramAllowedToUnprotect, paramUnprotectLevel, paramCodeOwnerApproval):
		return "This GitLab is Community Edition, which takes only deploy keys in allowed_to_push, and none of allowed_to_merge, allowed_to_unprotect, unprotect_access_level and code_owner_approval_required"
	case report.Missed(paramCodeOwnerApproval):
		return "Code owner approval needs GitLab Premium or Ultimate for the project, by the plan of its own namespace"
	case report.Missed(paramAllowForcePush):
		return "GitLab also answers allow_force_push false while a security policy blocks pushes to the branch"
	default:
		return ""
	}
}

// missingNextStep is the one next step of a rule that misses a part. A rule
// that was already there is changed in place: on Community Edition, whose
// update takes no role, the branches API changes one. A rule that was just
// written is read and decided upon, since what GitLab dropped once it drops
// again.
func missingNextStep(report *toolutil.ProtectedRefReport, community bool) string {
	switch {
	case report.Write != toolutil.ProtectedRefExisting:
		return toolutil.HintAction(actionBranchGetProtected, "read the rule again, and ask the user how to go on. The protection stays as it is meanwhile")
	case community && report.Missed(paramPushLevel, paramMergeLevel):
		return toolutil.HintAction(actionBranchLegacyProtect, "let Developers push or merge, or only Maintainers, with the protection kept. It takes the name of an existing branch, not a wildcard")
	default:
		return toolutil.HintAction(actionBranchUpdateProtected, "change the rule that is there. It adds the entries it is given, and removes an old one with _destroy and its id, which "+actionBranchGetProtected+" answers")
	}
}

// askedEntries converts the entries of a list for the comparison.
func askedEntries(in []BranchPermissionInput) []toolutil.ProtectedRefEntry {
	out := make([]toolutil.ProtectedRefEntry, 0, len(in))
	for _, p := range in {
		out = append(out, toolutil.ProtectedRefEntry{
			ID: p.ID, UserID: p.UserID, GroupID: p.GroupID, DeployKeyID: p.DeployKeyID, MemberRoleID: p.MemberRoleID,
			AccessLevel: p.AccessLevel, Destroy: p.Destroy != nil && *p.Destroy,
		})
	}
	return out
}

// storedRows converts the entries GitLab answers for the comparison.
func storedRows(in []BranchAccessDescriptionOutput) []toolutil.ProtectedRefRow {
	out := make([]toolutil.ProtectedRefRow, 0, len(in))
	for _, d := range in {
		out = append(out, toolutil.ProtectedRefRow{
			ID: d.ID, UserID: d.UserID, GroupID: d.GroupID, DeployKeyID: d.DeployKeyID, MemberRoleID: d.MemberRoleID,
			AccessLevel: d.AccessLevel, Description: d.AccessLevelDescription,
		})
	}
	return out
}
