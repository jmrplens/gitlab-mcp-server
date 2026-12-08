// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// groupapprovals_test.go covers the group routes of the Enterprise
// Edition the second layer of R-ROUTE's final stack reached: a hook's
// delivered events after a test delivery, a billable member's membership
// held through an invited group, the LDAP override an instance without LDAP
// refuses, and a member held for approval, listed as pending and approved
// one by one and all at once.

package ee

import (
	"slices"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupmembers"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groups"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// hookEventIDs lists the IDs of a hook's delivered events.
func hookEventIDs(events []groups.HookEventOutput) []int64 {
	ids := make([]int64, 0, len(events))
	for _, event := range events {
		ids = append(ids, event.ID)
	}
	return ids
}

// pendingUsernames lists the usernames of a group's pending members.
func pendingUsernames(members []groupmembers.PendingMemberOutput) []string {
	names := make([]string, 0, len(members))
	for _, member := range members {
		names = append(names, member.Username)
	}
	return names
}

// TestGroupHookEvents_AfterATestDelivery_ListIt adds a hook per surface that
// delivers to the fixture service, fires a test push event and lists the
// delivery GitLab recorded, filtered by its status class.
func TestGroupHookEvents_AfterATestDelivery_ListIt(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedFixtureService))

	harness.SurfacesWith(e, buildDeliveringHookFixture, func(e *harness.Env, surface harness.Surface, f deliveringHookFixture) {
		s := e.On(surface)
		params := map[string]any{"group_id": f.group.IDParam()}

		added := harness.Do[groups.HookOutput](s, actionGroupHookAdd, withParams(params, map[string]any{
			// A path the fixture service answers 200: GitLab answers the test
			// delivery 422 when the endpoint answers an error.
			"url": fixture.ServiceURL(e, "/group-hook"), "push_events": true,
		}))
		if added.ID == 0 {
			e.T.Fatalf("hook_add answered %+v, want a hook with an ID", added)
		}
		hook := withParams(params, map[string]any{"hook_id": added.ID})
		harness.DoVoid(s, actionGroupHookTest, withParams(hook, map[string]any{"trigger": "push_events"}))
		eventID := fixture.WaitForGroupHookEvent(e, f.group, added.ID)

		listed := harness.Do[groups.HookEventListOutput](s, actionGroupHookEventList, hook)
		if !containsID(hookEventIDs(listed.Events), eventID) {
			e.T.Errorf("hook_event_list answered %v, want delivery %d among them", hookEventIDs(listed.Events), eventID)
		}
		failed := harness.Do[groups.HookEventListOutput](s, actionGroupHookEventList, withParams(hook, map[string]any{"status": []string{"server_failure"}}))
		if containsID(hookEventIDs(failed.Events), eventID) {
			e.T.Errorf("the server failures of the hook hold delivery %d, which the fixture service answered", eventID)
		}
	})
}

// invitedBillingFixture is a top-level group shared with another group
// whose member is billed by the first through that invitation alone.
type invitedBillingFixture struct {
	billing, invited fixture.Group
	member           fixture.User
}

// buildInvitedBillingFixture creates both groups, the member of the invited
// one and the share.
func buildInvitedBillingFixture(e *harness.Env) invitedBillingFixture {
	billing := fixture.NewGroup(e, fixture.WithGroupNamePrefix("billing"))
	invited := fixture.NewGroup(e, fixture.WithGroupNamePrefix("invited"))
	member := fixture.NewUser(e, "billable")
	fixture.AddGroupMember(e, invited, member, gl.DeveloperPermissions)
	if _, _, err := e.Client().GL().Groups.ShareGroupWithGroup(billing.ID, &gl.ShareGroupWithGroupOptions{
		GroupID: new(invited.ID), GroupAccess: new(gl.DeveloperPermissions),
	}, gl.WithContext(e.Ctx)); err != nil {
		e.T.Fatalf("share group %d with group %d: %v", billing.ID, invited.ID, err)
	}
	return invitedBillingFixture{billing: billing, invited: invited, member: member}
}

// TestGroupBillableMember_InvitedGroup_ListsTheIndirectMembership lists the
// memberships a billable member holds in the billing group through the
// group it was invited with.
func TestGroupBillableMember_InvitedGroup_ListsTheIndirectMembership(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.SurfacesWith(e, buildInvitedBillingFixture, func(e *harness.Env, surface harness.Surface, f invitedBillingFixture) {
		s := e.On(surface)
		params := map[string]any{"group_id": f.billing.IDParam(), "user_id": f.member.ID}
		listed := harness.Eventually(s, actionGroupBillableMemberIndirect, params, 2*time.Second, 30*time.Second,
			func(out groupmembers.BillableMembershipsOutput) bool { return len(out.Memberships) > 0 })
		if !slices.ContainsFunc(listed.Memberships, func(m groupmembers.BillableMembershipOutput) bool { return m.SourceID == f.invited.ID }) {
			e.T.Errorf("billable_member_indirect_list answered %+v, want the membership held through group %d", listed.Memberships, f.invited.ID)
		}
	})
}

// memberFixture is a top-level group and a member of it.
type memberFixture struct {
	group  fixture.Group
	member fixture.User
}

// newMemberFixture creates the group and adds the member as a developer.
func newMemberFixture(e *harness.Env, prefix string) memberFixture {
	group := fixture.NewGroup(e, fixture.WithGroupNamePrefix(prefix))
	member := fixture.NewUser(e, prefix)
	fixture.AddGroupMember(e, group, member, gl.DeveloperPermissions)
	return memberFixture{group: group, member: member}
}

// TestGroupMemberOverride_WithoutLDAP_IsRefused sets and removes the LDAP
// override of a member no LDAP link synced. GitLab refuses each with a 403,
// which only the mounted route answers (an unmounted or misspelled route
// answers the catch-all 404, and the hint follows that too). Each refusal
// also names the LDAP group link the override needs.
func TestGroupMemberOverride_WithoutLDAP_IsRefused(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.SurfacesWith(e, func(e *harness.Env) memberFixture {
		return newMemberFixture(e, "override")
	}, func(e *harness.Env, surface harness.Surface, f memberFixture) {
		s := e.On(surface)
		params := map[string]any{"group_id": f.group.IDParam(), "user_id": f.member.ID}
		for _, action := range []harness.ActionID{actionGroupMemberOverrideSet, actionGroupMemberOverrideRemove} {
			e.Run(string(action), func(e *harness.Env) {
				refused := harness.ExpectToolError(s.In(e), action, params, "403")
				assertMentions(e, string(action)+" of a member no LDAP link synced", refused, "LDAP group link")
			})
		}
	})
}

// TestGroupMemberApproval_AwaitingMember_IsListedAndApproved holds a member
// of each surface's own group for approval, finds it among the pending
// members, approves it by its membership ID, holds it again and approves
// every pending member at once, and holds it a third time and makes it active
// through the state update.
func TestGroupMemberApproval_AwaitingMember_IsListedAndApproved(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		f := newMemberFixture(e, "approval")
		group := map[string]any{"group_id": f.group.IDParam()}
		state := withParams(group, map[string]any{"user_id": f.member.ID})

		awaiting := harness.Do[toolutil.VoidOutput](s, actionGroupMemberStateUpdate, withParams(state, map[string]any{"state": "awaiting"}))
		if awaiting.Status != "success" {
			e.T.Fatalf("state_update to awaiting answered %+v, want success", awaiting)
		}
		pending := harness.Do[groupmembers.PendingMembersOutput](s, actionGroupPendingMemberList, group)
		index := slices.IndexFunc(pending.Members, func(m groupmembers.PendingMemberOutput) bool { return m.Username == f.member.Username })
		if index < 0 {
			e.T.Fatalf("the pending members %v do not hold %s after its state was set to awaiting", pendingUsernames(pending.Members), f.member.Username)
		}

		approved := harness.Do[toolutil.VoidOutput](s, actionGroupMemberApprove, withParams(group, map[string]any{"member_id": pending.Members[index].ID}))
		if approved.Status != "success" {
			e.T.Errorf("approve answered %+v, want success", approved)
		}
		if after := harness.Do[groupmembers.PendingMembersOutput](s, actionGroupPendingMemberList, group); slices.Contains(pendingUsernames(after.Members), f.member.Username) {
			e.T.Errorf("the pending members still hold %s after its approval", f.member.Username)
		}

		if again := harness.Do[toolutil.VoidOutput](s, actionGroupMemberStateUpdate, withParams(state, map[string]any{"state": "awaiting"})); again.Status != "success" {
			e.T.Fatalf("the second state_update to awaiting answered %+v, want success", again)
		}
		all := harness.Do[toolutil.VoidOutput](s, actionGroupMemberApproveAll, group)
		if all.Status != "success" {
			e.T.Errorf("approve_all answered %+v, want success", all)
		}
		if after := harness.Do[groupmembers.PendingMembersOutput](s, actionGroupPendingMemberList, group); slices.Contains(pendingUsernames(after.Members), f.member.Username) {
			e.T.Errorf("the pending members still hold %s after approve_all", f.member.Username)
		}

		// GitLab activates only an awaiting membership (Members::ActivateService
		// answers "No memberships found" otherwise), so the member is held once
		// more before the state update makes it active.
		if third := harness.Do[toolutil.VoidOutput](s, actionGroupMemberStateUpdate, withParams(state, map[string]any{"state": "awaiting"})); third.Status != "success" {
			e.T.Fatalf("the third state_update to awaiting answered %+v, want success", third)
		}
		active := harness.Do[toolutil.VoidOutput](s, actionGroupMemberStateUpdate, withParams(state, map[string]any{"state": "active"}))
		if active.Status != "success" {
			e.T.Errorf("state_update to active answered %+v, want success", active)
		}
		if after := harness.Do[groupmembers.PendingMembersOutput](s, actionGroupPendingMemberList, group); slices.Contains(pendingUsernames(after.Members), f.member.Username) {
			e.T.Errorf("the pending members still hold %s after the state update to active", f.member.Username)
		}
	})
}
