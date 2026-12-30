// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package branches

import (
	"context"
	"fmt"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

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

// Without who may unprotect, or without the approval of the code owners, a rule
// is written that restricts less than was asked, and no other param says it.
const (
	unprotectInstead = "Without it the rule does not limit who may unprotect the branch as asked, so ask the user before sending the call without it."
	codeOwnerInstead = "Without code_owner_approval_required no code owner has to approve, so ask the user before sending the call without it."
)

// protectInstead says what branch.protect takes where the instance does not
// serve a param of it. A call without who may push or merge lets Maintainers,
// so a refusal that only advised to leave the param out would open a branch
// somebody asked to close.
var protectInstead = map[string]string{
	paramAllowedToPush:      toolutil.ProtectedRefLevelInstead("push", paramPushLevel),
	paramAllowedToMerge:     toolutil.ProtectedRefLevelInstead("merge", paramMergeLevel),
	paramAllowedToUnprotect: unprotectInstead,
	paramUnprotectLevel:     unprotectInstead,
	paramCodeOwnerApproval:  codeOwnerInstead,
}

// updateInstead says the same of branch.update_protected, which has no param
// for the role that may push or merge.
var updateInstead = map[string]string{
	paramAllowedToPush:      updateRoleInstead,
	paramAllowedToMerge:     updateRoleInstead,
	paramAllowedToUnprotect: unprotectInstead,
	paramUnprotectLevel:     unprotectInstead,
	paramCodeOwnerApproval:  codeOwnerInstead,
}

// updateRoleInstead is how the role that may push or merge is changed on an
// instance whose update takes none.
const updateRoleInstead = "The rule stays as it is. To let nobody push, remove every push entry of the rule by its id with _destroy, where the action takes them. Where the action's schema gives an entry an access_level, an entry may name a role. Elsewhere " + actionBranchLegacyProtect + " sets Developer or Maintainer as the role that may push or merge, on an existing branch by its exact name, " +
	"and removes entries the rule has, so read the rule with " + actionBranchGetProtected + " first. For anything else ask the user how to go on: a Maintainer can change the rule in the project's repository settings."

// protectionAsked is what a call asks of a protected branch rule, by the
// params branch.protect and branch.update_protected share.
type protectionAsked struct {
	push, merge, unprotect                      *int
	pushEntries, mergeEntries, unprotectEntries []BranchPermissionInput
	allowForcePush, codeOwnerFlag               *bool
}

// asked reads the input of branch.protect.
func (input ProtectInput) asked() protectionAsked {
	return protectionAsked{
		push: input.PushAccessLevel, merge: input.MergeAccessLevel, unprotect: levelGiven(input.UnprotectAccessLevel),
		pushEntries: newPushEntries(input.AllowedToPush), mergeEntries: newRoleEntries(input.AllowedToMerge), unprotectEntries: newRoleEntries(input.AllowedToUnprotect),
		allowForcePush: input.AllowForcePush, codeOwnerFlag: input.CodeOwnerApprovalRequired,
	}
}

// asked reads the input of branch.update_protected, which has a level for
// unprotecting alone.
func (input ProtectedUpdateInput) asked() protectionAsked {
	return protectionAsked{
		unprotect:   levelGiven(input.UnprotectAccessLevel),
		pushEntries: input.AllowedToPush, mergeEntries: withDeployKey(input.AllowedToMerge), unprotectEntries: withDeployKey(input.AllowedToUnprotect),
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
		{Param: paramAllowedToMerge, LevelParam: paramMergeLevel, Level: a.merge, Entries: askedEntries(a.mergeEntries), Rows: storedRows(out.MergeAccessLevels)},
		{Param: paramAllowedToUnprotect, LevelParam: paramUnprotectLevel, Level: a.unprotect, Entries: askedEntries(a.unprotectEntries), Rows: storedRows(out.UnprotectAccessLevels), EmptyLimitsNobody: true},
	}
}

// updateEntryIDWayOut is what a caller does where Community Edition drops the
// id and _destroy of an entry.
const updateEntryIDWayOut = "To remove a deploy key there, " + actionBranchLegacyProtect + " with developers_can_push replaces every push entry of the rule of an existing branch, not a wildcard, with one role"

// checkBeforeUpdate refuses what GitLab is known to refuse or drop in the
// update of a rule, before anything is sent. The update has no param that names
// a role for pushing.
func (a protectionAsked) checkBeforeUpdate(ctx context.Context, client *gitlabclient.Client, op string) error {
	lists := a.lists(ProtectedOutput{})
	if err := toolutil.CheckProtectedRefEntries(op, lists...); err != nil {
		return err
	}
	push := lists[0]
	push.LevelParam = ""
	if err := toolutil.CheckCommunityReadsEntries(ctx, client, op, push); err != nil {
		return err
	}
	return toolutil.CheckCommunityReadsEntryIDs(ctx, client, op, updateEntryIDWayOut, push)
}

// compare returns out with what the comparison of the rule with the call
// found.
func (a protectionAsked) compare(ctx context.Context, client *gitlabclient.Client, write toolutil.ProtectedRefWrite, out ProtectedOutput) ProtectedOutput {
	values := toolutil.ProtectedRefFlag(paramAllowForcePush, a.allowForcePush, out.AllowForcePush)
	values = append(values, toolutil.ProtectedRefFlag(paramCodeOwnerApproval, a.codeOwnerFlag, out.CodeOwnerApprovalRequired)...)
	report := toolutil.CompareProtectedRef(write, a.lists(out), values...)
	if report.Contradicted() {
		report.Reason = missingReason(report, client.Build() == edition.BuildCommunity)
		report.NextStep = a.missingNextStep(ctx, client, report, out.Name)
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
		return "This GitLab is Community Edition, which takes only deploy keys in allowed_to_push, from 18.11, and the id and _destroy of one from 19.7, and none of allowed_to_merge, allowed_to_unprotect, unprotect_access_level and code_owner_approval_required"
	case report.Missed(paramCodeOwnerApproval):
		return "Code owner approval needs GitLab Premium or Ultimate for the project, by the plan of its own namespace"
	case report.Missed(paramAllowForcePush):
		return "GitLab also answers allow_force_push false while a security policy blocks pushes to the branch"
	default:
		return ""
	}
}

// missingNextStep is the one next step of the rule name that misses a part. A
// rule that was just written is read and decided upon, since what GitLab
// dropped once it drops again. A rule that was already there is changed in
// place, by the update where it takes roles. Where it takes none, which is
// Community Edition and an instance whose build is not known, the update still
// removes push entries by their id, which is how nobody is let push, and the
// branches API sets Developer or Maintainer on a branch by its exact name.
// Nothing this server has sets another level there, or a role on a wildcard.
func (a protectionAsked) missingNextStep(ctx context.Context, client *gitlabclient.Client, report *toolutil.ProtectedRefReport, name string) string {
	switch {
	case report.Write != toolutil.ProtectedRefExisting:
		return toolutil.HintAction(actionBranchGetProtected, "read the rule again, and ask the user how to go on. The protection stays as it is meanwhile")
	case !report.Missed(paramPushLevel, paramMergeLevel) || updateTakesRoles(client):
		change := "change the rule that is there. It adds the entries it is given"
		if !toolutil.CommunityDropsEntryIDs(ctx, client) {
			change += ", and removes an old one with _destroy and its id, which " + actionBranchGetProtected + " answers"
		}
		return toolutil.HintAction(actionBranchUpdateProtected, change)
	case report.Missed(paramPushLevel) && *a.push == int(gl.NoPermissions) && !toolutil.CommunityDropsEntryIDs(ctx, client):
		return toolutil.HintAction(actionBranchUpdateProtected, nobodyPushes(report))
	case strings.Contains(name, "*") ||
		report.Missed(paramPushLevel) && !legacySets(*a.push) || report.Missed(paramMergeLevel) && !legacySets(*a.merge):
		return "Ask the user how to go on: on this GitLab no action here sets that role on the rule that is there, and a Maintainer can in the project's repository settings. The protection stays as it is meanwhile"
	default:
		return toolutil.HintAction(actionBranchLegacyProtect, "let Developers push or merge, or only Maintainers, with the protection kept. It takes the exact name of an existing branch. Setting who may push also removes every deploy key the rule lets push, so tell the user when it has one")
	}
}

// nobodyPushes says how the push entries nobody asked for leave a rule that is
// there. GitLab lets nobody push through a rule with no push entry left, on
// Community Edition too, whose update can add no role in their place.
func nobodyPushes(report *toolutil.ProtectedRefReport) string {
	entries := make([]string, 0, len(report.ExtraIDs(paramAllowedToPush)))
	for _, id := range report.ExtraIDs(paramAllowedToPush) {
		entries = append(entries, fmt.Sprintf(`{"id": %d, "_destroy": true}`, id))
	}
	step := "let nobody else push, with the protection kept: send " + paramAllowedToPush + " [" + strings.Join(entries, ", ") + "], which removes the push entries nobody asked for. A rule with no push entry left lets nobody push"
	if report.Missed(paramMergeLevel) {
		step += ". Who may merge stays as it is, so ask the user about that part"
	}
	return step
}

// updateTakesRoles reports whether branch.update_protected is served with the
// entries that name a role, which an Enterprise Edition instance alone takes.
// An instance whose build is not known is served none.
func updateTakesRoles(client *gitlabclient.Client) bool {
	build := client.Build()
	return build.Serving(build.TierOn(client.Tier()), client.IsGitLabDotCom()) == edition.BuildEnterprise
}

// legacySets reports whether the branches API can give a push or a merge the
// role level names: its two flags choose between Developer and Maintainer.
func legacySets(level int) bool {
	return level == int(gl.DeveloperPermissions) || level == int(gl.MaintainerPermissions)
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
