// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// groupmembers_test.go covers what an Enterprise Edition build says about a
// group's people without a license: the billable members, with the memberships
// of one, direct and through an invited group, and the removal of one, and a
// member held for approval, listed as pending and approved one by one and all
// at once.

package eebuild

import (
	"slices"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupmembers"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The wait for a new membership to reach the billable listing, which
// GitLab serves from a count it updates a moment after the add.
const (
	billableInterval = 2 * time.Second
	billableWait     = 60 * time.Second
)

// The wait for a removal to leave the billable listing. GitLab documents
// the removal as asynchronous and completing in a few minutes: the API
// schedules the deletion and a worker performs it, so the wait is sized to
// the documentation and made once for every surface's member rather than
// once per surface.
const (
	billableRemovalInterval = 5 * time.Second
	billableRemovalWait     = 5 * time.Minute
)

// billableFixture is a group with one Developer per surface in it, so each
// surface has a member of its own to remove and the one wait for the
// removals covers all three.
type billableFixture struct {
	group fixture.Group
	users map[harness.Surface]fixture.User
}

// buildBillableFixture creates the group and adds the users.
func buildBillableFixture(e *harness.Env) billableFixture {
	group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("billable"))
	users := map[harness.Surface]fixture.User{}
	for _, surface := range harness.AllSurfaces() {
		user := fixture.NewUser(e, "billable-"+string(surface))
		fixture.AddGroupMember(e, group, user, gl.DeveloperPermissions)
		users[surface] = user
	}
	return billableFixture{group: group, users: users}
}

// containsAnyUsername reports whether a billable listing holds any of the
// users.
func containsAnyUsername(members []groupmembers.BillableMemberOutput, users map[harness.Surface]fixture.User) bool {
	for _, user := range users {
		if containsUsername(members, user.Username) {
			return true
		}
	}
	return false
}

// billableUsernames lists the usernames of a billable member listing.
func billableUsernames(members []groupmembers.BillableMemberOutput) []string {
	names := make([]string, 0, len(members))
	for _, member := range members {
		names = append(names, member.Username)
	}
	return names
}

// containsUsername reports whether a billable listing holds a member.
func containsUsername(members []groupmembers.BillableMemberOutput, username string) bool {
	for _, member := range members {
		if member.Username == username {
			return true
		}
	}
	return false
}

// TestGroupBillableMembers_DeveloperAdded_ListedWithMembershipsAndRemoved
// gives each surface a Developer of its own in a shared group, waits for
// the billable listing to show them beside the owner, lists their
// memberships and asks for their removal; then waits, once for all three,
// for the listing to let them go, which GitLab does in the background. The
// owner cannot be the one removed: GitLab keeps the last owner, which is
// why the scenario needs the other users.
//
// Replaces: TestMeta_GroupBillableMembers
func TestGroupBillableMembers_DeveloperAdded_ListedWithMembershipsAndRemoved(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	// Built on the parent's Env rather than through SurfacesWith, because the
	// wait for the removals comes after the surfaces and needs the users.
	f := buildBillableFixture(e)
	params := map[string]any{"group_id": f.group.IDParam()}
	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		user := f.users[surface]

		before := harness.Do[groupmembers.BillableMembersOutput](s, actionGroupBillableMembersList, params)
		if !containsUsername(before.Members, e.Runtime().Username) {
			e.T.Errorf("the group's billable members do not hold its owner %q: %v", e.Runtime().Username, billableUsernames(before.Members))
		}
		listed := harness.Eventually(s, actionGroupBillableMembersList, withParams(params, map[string]any{"search": user.Username}),
			billableInterval, billableWait,
			func(out groupmembers.BillableMembersOutput) bool { return containsUsername(out.Members, user.Username) })
		if !listed.Members[0].Removable {
			e.T.Errorf("the billable member %q is listed as not removable, and a Developer is", user.Username)
		}

		memberships := harness.Do[groupmembers.BillableMembershipsOutput](s, actionGroupBillableMemberMembershipsList, withParams(params, map[string]any{"user_id": user.ID}))
		if len(memberships.Memberships) == 0 {
			e.T.Errorf("the billable member %q has no memberships listed, and was just added to the group", user.Username)
		}

		harness.DoVoid(s, actionGroupBillableMemberRemove, withParams(params, map[string]any{"user_id": user.ID}))
	})

	// The removal is acknowledged before it is done: the API schedules the
	// deletion and a worker performs it, in a few minutes by GitLab's own
	// account. The three removals are waited for together, and the owner is
	// what must remain.
	s := e.On(harness.SurfaceDynamic)
	fixture.DrainSidekiq(e.Ctx, e.Client())
	after := harness.Eventually(s, actionGroupBillableMembersList, params, billableRemovalInterval, billableRemovalWait,
		func(out groupmembers.BillableMembersOutput) bool { return !containsAnyUsername(out.Members, f.users) })
	if !containsUsername(after.Members, e.Runtime().Username) {
		e.T.Errorf("the group's billable members no longer hold its owner %q after the removals: %v", e.Runtime().Username, billableUsernames(after.Members))
	}
}

// pendingUsernames lists the usernames of a group's pending members.
func pendingUsernames(members []groupmembers.PendingMemberOutput) []string {
	names := make([]string, 0, len(members))
	for _, member := range members {
		names = append(names, member.Username)
	}
	return names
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
