// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupprotectedbranches

import (
	"context"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// defaultRoleInstead says what an entry names where the instance serves no
// custom role, which is the one thing of these actions a tier withholds.
const defaultRoleInstead = "Name a default role in the entry with access_level, or ask the user: a rule without the entry restricts something else than was asked."

// roleInstead says it of the three lists, of the protect and of the update.
var roleInstead = map[string]string{
	"allowed_to_push": defaultRoleInstead, "allowed_to_merge": defaultRoleInstead, "allowed_to_unprotect": defaultRoleInstead,
}

// protectionAsked is what a call asks of a group's protected branch rule, by
// the params the protect and the update share.
type protectionAsked struct {
	push, merge, unprotect                      *int
	pushEntries, mergeEntries, unprotectEntries []BranchPermissionInput
	allowForcePush, codeOwnerFlag               *bool
}

// asked reads the input of the protect.
func (input ProtectInput) asked() protectionAsked {
	return protectionAsked{
		push: input.PushAccessLevel, merge: input.MergeAccessLevel, unprotect: input.UnprotectAccessLevel,
		pushEntries: newEntries(input.AllowedToPush), mergeEntries: newEntries(input.AllowedToMerge), unprotectEntries: newEntries(input.AllowedToUnprotect),
		allowForcePush: input.AllowForcePush, codeOwnerFlag: input.CodeOwnerApprovalRequired,
	}
}

// newEntries returns the entries of a new rule as the ones an update takes,
// none of them naming one that is there, so both are sent and compared by the
// same code.
func newEntries(in []NewBranchPermissionInput) []BranchPermissionInput {
	out := make([]BranchPermissionInput, 0, len(in))
	for _, p := range in {
		out = append(out, BranchPermissionInput{MemberRoleID: p.MemberRoleID, AccessLevel: p.AccessLevel})
	}
	return out
}

// asked reads the input of the update, which has a level for unprotecting
// alone.
func (input UpdateInput) asked() protectionAsked {
	return protectionAsked{
		unprotect:   input.UnprotectAccessLevel,
		pushEntries: input.AllowedToPush, mergeEntries: input.AllowedToMerge, unprotectEntries: input.AllowedToUnprotect,
		allowForcePush: input.AllowForcePush, codeOwnerFlag: input.CodeOwnerApprovalRequired,
	}
}

// lists returns the three access lists of the rule out beside what the call
// asked of each.
func (a protectionAsked) lists(out Output) []toolutil.ProtectedRefAccess {
	return []toolutil.ProtectedRefAccess{
		{Param: "allowed_to_push", LevelParam: "push_access_level", Level: a.push, Entries: askedEntries(a.pushEntries), Rows: storedRows(out.PushAccessLevels)},
		{Param: "allowed_to_merge", LevelParam: "merge_access_level", Level: a.merge, Entries: askedEntries(a.mergeEntries), Rows: storedRows(out.MergeAccessLevels)},
		{Param: "allowed_to_unprotect", LevelParam: "unprotect_access_level", Level: a.unprotect, Entries: askedEntries(a.unprotectEntries), Rows: storedRows(out.UnprotectAccessLevels), EmptyLimitsNobody: true},
	}
}

// compare returns out with what the comparison of the rule with the call
// found.
func (a protectionAsked) compare(write toolutil.ProtectedRefWrite, out Output) Output {
	values := toolutil.ProtectedRefFlag("allow_force_push", a.allowForcePush, out.AllowForcePush)
	values = append(values, toolutil.ProtectedRefFlag("code_owner_approval_required", a.codeOwnerFlag, out.CodeOwnerApprovalRequired)...)
	report := toolutil.CompareProtectedRef(write, a.lists(out), values...)
	if report.Contradicted() {
		report.NextStep = toolutil.HintAction(actionGet, "read the rule again, and ask the user how to go on. The protection stays as it is meanwhile")
		if write == toolutil.ProtectedRefExisting {
			report.NextStep = toolutil.HintAction(actionUpdate, "change the rule that is there. It adds the entries it is given, and removes an old one with _destroy and its id, which "+actionGet+" answers")
		}
	}
	out.report = report
	return out
}

// protectedBranchAlreadyExists answers the 409 of a name the group has a rule
// for, by reading that rule and comparing it with what was asked. protectErr is
// GitLab's refusal, reported when the rule cannot be read.
func protectedBranchAlreadyExists(ctx context.Context, client *gitlabclient.Client, input ProtectInput, protectErr error) (Output, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	existing, _, err := client.GL().GroupProtectedBranches.GetProtectedBranch(string(input.GroupID), input.Name, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithHint("protectGroupBranch", protectErr,
			"the group already has a rule for this name and nothing was changed, but the rule could not be read. Use group.protected_branch_list to see it")
	}
	extra, err := toolutil.CapturedGroupProtectedBranch(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("protectGroupBranch", err)
	}
	return input.asked().compare(toolutil.ProtectedRefExisting, toOutput(existing, extra)), nil
}

// askedEntries converts the entries of a list for the comparison.
func askedEntries(in []BranchPermissionInput) []toolutil.ProtectedRefEntry {
	out := make([]toolutil.ProtectedRefEntry, 0, len(in))
	for _, p := range in {
		out = append(out, toolutil.ProtectedRefEntry{
			ID: p.ID, MemberRoleID: p.MemberRoleID, AccessLevel: p.AccessLevel, Destroy: p.Destroy != nil && *p.Destroy,
		})
	}
	return out
}

// storedRows converts the entries GitLab answers for the comparison.
func storedRows(in []AccessLevelOutput) []toolutil.ProtectedRefRow {
	out := make([]toolutil.ProtectedRefRow, 0, len(in))
	for _, l := range in {
		out = append(out, toolutil.ProtectedRefRow{
			ID: l.ID, UserID: l.UserID, GroupID: l.GroupID, DeployKeyID: l.DeployKeyID, MemberRoleID: l.MemberRoleID,
			AccessLevel: l.AccessLevel, Description: l.AccessLevelDescription,
		})
	}
	return out
}
