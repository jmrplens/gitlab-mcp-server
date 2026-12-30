// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// projectsettings_test.go covers the project routes client-go does not model
// that every instance serves: a webhook's delivered events and their resend,
// the groups and namespaces a project can be shared with and transferred to,
// the import of another project's members, the direct member listing and the
// recalculation of a repository's size.

package common

import (
	"strconv"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/members"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projects"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The project actions this file drives.
const (
	actionHookEventList            harness.ActionID = "project.hook_event_list"
	actionHookEventResend          harness.ActionID = "project.hook_event_resend"
	actionShareLocationList        harness.ActionID = "project.share_location_list"
	actionTransferLocationList     harness.ActionID = "project.transfer_location_list"
	actionMemberImport             harness.ActionID = "project.member_import"
	actionMemberDirectList         harness.ActionID = "project.member_direct_list"
	actionRepositorySizeRecalulate harness.ActionID = "project.repository_size_recalculate"
)

// How long a test delivery takes to appear among a hook's events: GitLab
// writes the log after the delivery, which the test endpoint makes at once.
const (
	hookEventPollInterval = 2 * time.Second
	hookEventWait         = time.Minute
)

// TestProjectHookEvents_ListsTheTestDeliveryAndResendsIt fires a test
// delivery at a hook pointed at the fixture service, waits for it among the
// hook's events, filters them by its category and resends it.
func TestProjectHookEvents_ListsTheTestDeliveryAndResendsIt(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedFixtureService))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("hookevents"))
		hook := fixture.NewProjectHook(e, project)
		params := map[string]any{"project_id": project.IDParam(), "hook_id": hook.ID}

		delivery := harness.Do[projects.TriggerTestHookOutput](s, actionProjectHookTest, withParams(params, map[string]any{"event": "push_events"}))
		if delivery.Message == "" {
			e.T.Errorf("hook_test answered %+v, want a message about the delivery", delivery)
		}
		listed := harness.Eventually(s, actionHookEventList, params, hookEventPollInterval, hookEventWait,
			func(out projects.HookEventListOutput) bool { return len(out.Events) > 0 })
		event := listed.Events[0]
		if event.ID == 0 || event.URL != hook.URL || event.ResponseStatus == "" {
			e.T.Fatalf("hook_event_list answered %+v, want the test delivery to %s with its status", event, hook.URL)
		}

		// The status filter is held to the delivery's own status: listed by
		// that code, and left out by a code it does not have. A delivery that
		// got no answer has no code to filter by.
		if _, err := strconv.Atoi(event.ResponseStatus); err != nil {
			e.T.Fatalf("the test delivery got no answer (%s); the fixture service at %s should answer it", event.ResponseStatus, hook.URL)
		}
		other := "500"
		if event.ResponseStatus == other {
			other = "200"
		}
		kept := harness.Do[projects.HookEventListOutput](s, actionHookEventList, withParams(params, map[string]any{"status": []string{event.ResponseStatus}}))
		dropped := harness.Do[projects.HookEventListOutput](s, actionHookEventList, withParams(params, map[string]any{"status": []string{other}}))
		if !containsID(hookEventIDs(kept.Events), event.ID) || containsID(hookEventIDs(dropped.Events), event.ID) {
			e.T.Errorf("event %d (status %s) is among those of status %s %v and of status %s %v, want the first only",
				event.ID, event.ResponseStatus, event.ResponseStatus, hookEventIDs(kept.Events), other, hookEventIDs(dropped.Events))
		}

		resent := harness.Do[projects.HookEventResendOutput](s, actionHookEventResend, withParams(params, map[string]any{"hook_event_id": event.ID}))
		if resent.HookEventID != event.ID || resent.ResponseStatus == "" {
			e.T.Errorf("hook_event_resend answered %+v, want event %d with the receiver's status", resent, event.ID)
		}
	})
}

// TestProjectLocations_ListWhereAProjectCanGo lists the groups a project of
// each surface's own can be shared with and the namespaces it can be
// transferred to, and recalculates its repository size.
func TestProjectLocations_ListWhereAProjectCanGo(t *testing.T) {
	e := harness.New(t)
	group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("locations"))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("locations"))
		params := map[string]any{"project_id": project.IDParam()}

		shared := harness.Do[projects.LocationListOutput](s, actionShareLocationList, withParams(params, map[string]any{"search": group.Path}))
		if !locationListed(shared.Locations, group.ID) {
			e.T.Errorf("share_location_list answered %v, want group %d among them", locationIDs(shared.Locations), group.ID)
		}
		moved := harness.Do[projects.LocationListOutput](s, actionTransferLocationList, withParams(params, map[string]any{"search": group.Path}))
		if !locationListed(moved.Locations, group.ID) {
			e.T.Errorf("transfer_location_list answered %v, want group %d among them", locationIDs(moved.Locations), group.ID)
		}

		recalculated := harness.Do[toolutil.VoidOutput](s, actionRepositorySizeRecalulate, params)
		if recalculated.Status != voidStatusSuccess {
			e.T.Errorf("repository_size_recalculate answered %+v, want a %s status", recalculated, voidStatusSuccess)
		}
	})
}

// TestProjectMembers_ImportFromAnotherProjectAndListDirect imports the
// members of a project holding a user of its own into a project of each
// surface's own, and finds that user among the target's direct members.
func TestProjectMembers_ImportFromAnotherProjectAndListDirect(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	source := fixture.NewProject(e, fixture.WithNamePrefix("membersource"))
	user := fixture.NewUser(e, "imported")
	fixture.AddProjectMember(e, source, user, gl.DeveloperPermissions)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		target := fixture.NewProject(e, fixture.WithNamePrefix("membertarget"))
		params := map[string]any{"project_id": target.IDParam()}

		imported := harness.Do[projects.MemberImportOutput](s, actionMemberImport, withParams(params, map[string]any{"source_project_id": source.ID}))
		if imported.Status != "success" {
			e.T.Fatalf("member_import answered %+v, want success", imported)
		}

		direct := harness.Do[members.ListOutput](s, actionMemberDirectList, withParams(params, map[string]any{"user_ids": []int64{user.ID}}))
		if len(direct.Members) != 1 || direct.Members[0].ID != user.ID || direct.Members[0].AccessLevel != int(gl.DeveloperPermissions) {
			e.T.Errorf("member_direct_list answered %+v, want %s as a Developer", direct.Members, user.Username)
		}
		// Both editions declare skip_users and only the Enterprise one applies
		// it, licensed or not: a Community instance would list the user still,
		// so its session refuses the param rather than send it.
		skipping := withParams(params, map[string]any{"skip_users": []int64{user.ID}})
		if !e.Runtime().Enterprise {
			harness.ExpectToolError(s, actionMemberDirectList, skipping, skipUsersNeedsEnterprise)
			return
		}
		others := memberIDs(harness.Do[members.ListOutput](s, actionMemberDirectList, skipping).Members)
		if len(others) == 0 || containsID(others, user.ID) {
			e.T.Errorf("the direct members with user %d skipped are %v, want the owner listed and the user left out", user.ID, others)
		}
	})
}

// hookEventIDs lists the IDs of a hook event listing.
func hookEventIDs(events []projects.HookEventOutput) []int64 {
	ids := make([]int64, 0, len(events))
	for _, event := range events {
		ids = append(ids, event.ID)
	}
	return ids
}

// locationIDs lists the IDs of a location listing.
func locationIDs(locations []projects.LocationOutput) []int64 {
	ids := make([]int64, 0, len(locations))
	for _, location := range locations {
		ids = append(ids, location.ID)
	}
	return ids
}

// locationListed reports whether a group is among the locations listed.
func locationListed(locations []projects.LocationOutput, groupID int64) bool {
	return containsID(locationIDs(locations), groupID)
}
