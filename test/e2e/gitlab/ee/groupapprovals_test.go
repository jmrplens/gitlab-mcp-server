// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// groupapprovals_test.go covers the licensed group routes the second layer of
// R-ROUTE's final stack reached: a hook's delivered events after a test
// delivery, and the LDAP override an instance without LDAP refuses.

package ee

import (
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groups"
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
