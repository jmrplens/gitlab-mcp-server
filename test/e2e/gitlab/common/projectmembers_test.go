// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// projectmembers_test.go covers a project's direct members: the reads of a
// project of the test's own, whose creator is its one direct member, the
// life of a member added to it, and the read of an inherited membership,
// refused for a user who is a member of nothing and answered for one who
// holds the project's group.

package common

import (
	"fmt"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/members"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The polling an unassignment takes: GitLab takes a removed member off their
// issues and merge requests from a background job.
const (
	unassignInterval = 2 * time.Second
	unassignWait     = 3 * time.Minute
)

// memberIDs lists the user ids of a member listing.
func memberIDs(listed []members.Output) []int64 {
	ids := make([]int64, 0, len(listed))
	for _, member := range listed {
		ids = append(ids, member.ID)
	}
	return ids
}

// TestProjectMembers_Lifecycle_AddEditAndRemove adds a disposable user to
// a personal project of each surface's own as a Developer, raises it to
// Maintainer, finds it in the listing, assigns it an issue, and removes it
// with unassign_issuables, which takes it off the issue. Before the add, a
// level outside the set GitLab takes is refused by the server itself, in
// words that name the parameter and the levels, and the user is not a
// member afterwards (issue 1508): the served schema states the levels in
// prose only, since Gemini refuses an enum of integers, so on every surface
// the handler is what holds a call to them.
//
// Replaces: TestMeta_ProjectMemberLifecycle
func TestProjectMembers_Lifecycle_AddEditAndRemove(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("members"))
		user := fixture.NewUser(e, "member")
		params := map[string]any{"project_id": project.IDParam()}
		member := withParams(params, map[string]any{"user_id": user.ID})

		refused := harness.ExpectToolError(s, actionProjectMemberAdd, withParams(member, map[string]any{"access_level": 35}),
			"access_level is 35, which is not one of the values it takes")
		e.T.Logf("the level outside the set was refused by the server: %s", firstLine(refused))
		if before := harness.Do[members.ListOutput](s, actionProjectMembers, params); containsID(memberIDs(before.Members), user.ID) {
			e.T.Fatalf("the project lists user %d after the refused add, want the refusal made before GitLab was asked", user.ID)
		}

		asDeveloper := withParams(member, map[string]any{"access_level": int64(gl.DeveloperPermissions), "invite_source": "e2e"})
		added := harness.Do[members.WriteOutput](s, actionProjectMemberAdd, asDeveloper)
		if added.Status != members.WriteStatusSuccess || added.Output == nil || added.ID != user.ID || added.AccessLevel != int(gl.DeveloperPermissions) {
			e.T.Errorf("member_add answered status %q and the member %+v, want user %d as a Developer", added.Status, added.Output, user.ID)
		}
		repeated := harness.ExpectToolError(s, actionProjectMemberAdd, asDeveloper, "already a member of this project")
		e.T.Logf("adding the member again is refused: %s", firstLine(repeated))
		edited := harness.Do[members.WriteOutput](s, actionProjectMemberEdit, withParams(member, map[string]any{"access_level": int64(gl.MaintainerPermissions)}))
		if edited.Status != members.WriteStatusSuccess || edited.Output == nil || edited.ID != user.ID || edited.AccessLevel != int(gl.MaintainerPermissions) {
			e.T.Errorf("member_edit answered status %q and the member %+v, want user %d as a Maintainer", edited.Status, edited.Output, user.ID)
		}
		listed := harness.Do[members.ListOutput](s, actionProjectMembers, params)
		if !containsID(memberIDs(listed.Members), user.ID) {
			e.T.Errorf("the project lists the members %v, want user %d among them", memberIDs(listed.Members), user.ID)
		}

		// Until the user can read the private project, GitLab creates the
		// issue without the assignee and answers 201 all the same.
		fixture.AwaitProjectAccess(e, user, project)
		assigned, _, err := e.Client().GL().Issues.CreateIssue(project.ID, &gl.CreateIssueOptions{Title: new("assigned to a member"), AssigneeIDs: &[]int64{user.ID}}, gl.WithContext(e.Ctx))
		if err != nil {
			e.T.Fatalf("creating an issue assigned to user %d: %v", user.ID, err)
		}
		if len(assigned.Assignees) != 1 || assigned.Assignees[0].ID != user.ID {
			e.T.Fatalf("issue %d was created with the assignees %+v, want user %d", assigned.IID, assigned.Assignees, user.ID)
		}

		harness.DoVoid(s, actionProjectMemberDelete, withParams(member, map[string]any{"unassign_issuables": true, "skip_subresources": true}))
		remaining := harness.Do[members.ListOutput](s, actionProjectMembers, params)
		if containsID(memberIDs(remaining.Members), user.ID) {
			e.T.Errorf("the project still lists user %d after the member was removed", user.ID)
		}

		// GitLab unassigns from a background job.
		fixture.DrainSidekiq(e.Ctx, e.Client())
		err = harness.Poll(e.Ctx, unassignInterval, unassignWait, func() (bool, string, error) {
			issue, _, getErr := e.Client().GL().Issues.GetIssue(project.ID, assigned.IID, gl.WithContext(e.Ctx))
			if getErr != nil {
				return false, "", getErr
			}
			return len(issue.Assignees) == 0, fmt.Sprintf("%d assignee(s) left", len(issue.Assignees)), nil
		})
		if err != nil {
			e.T.Errorf("issue %d kept its assignee after the member was removed with unassign_issuables: %v", assigned.IID, err)
		}
	})
}

// TestProjectMembers_SeveralUsernames_AddedOrReportedInOneCall adds two
// disposable users to a project in one call, which GitLab answers with a
// status and no member, and then one more beside a user it has to refuse: a
// Maintainer of the project's group cannot hold a lower level in the project.
// GitLab answers that call 201 as well, with the refusal in the body, so the
// server is what makes it an error, and the user it did not refuse is a
// member afterwards.
func TestProjectMembers_SeveralUsernames_AddedOrReportedInOneCall(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("severalmembers"))
		project := fixture.NewProject(e, fixture.WithNamePrefix("severalmembers"), fixture.InGroup(group))
		first, second, third := fixture.NewUser(e, "first"), fixture.NewUser(e, "second"), fixture.NewUser(e, "third")
		maintainer := fixture.NewUser(e, "maintainer")
		fixture.AddGroupMember(e, group, maintainer, gl.MaintainerPermissions)
		params := map[string]any{"project_id": project.IDParam()}
		asDevelopers := func(one, other fixture.User) map[string]any {
			return withParams(params, map[string]any{"username": one.Username + "," + other.Username, "access_level": int64(gl.DeveloperPermissions)})
		}

		added := harness.Do[members.WriteOutput](s, actionProjectMemberAdd, asDevelopers(first, second))
		if added.Status != members.WriteStatusSuccess || added.Output != nil {
			e.T.Errorf("member_add of two users answered status %q and the member %+v, want %q and no member", added.Status, added.Output, members.WriteStatusSuccess)
		}

		refused := harness.ExpectToolError(s, actionProjectMemberAdd, asDevelopers(third, maintainer), "GitLab did not add every user: "+maintainer.Username)
		e.T.Logf("the user GitLab refused is reported: %s", firstLine(refused))

		listed := harness.Do[members.ListOutput](s, actionProjectMembers, params)
		// sequential: one listing is read for every user the two calls added.
		for _, user := range []fixture.User{first, second, third} {
			if !containsID(memberIDs(listed.Members), user.ID) {
				e.T.Errorf("the project lists the members %v, want user %d among them", memberIDs(listed.Members), user.ID)
			}
		}
	})
}

// TestProjectMembers_Inherited_RefusedThenAnsweredThroughTheGroup asks for
// the inherited membership of a disposable user in a group project of each
// surface's own: refused while the user belongs to nothing, answered with
// the group's access level once the user holds the group.
//
// Replaces: TestMeta_ProjectMembersDeep
func TestProjectMembers_Inherited_RefusedThenAnsweredThroughTheGroup(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("inherited"))
		project := fixture.NewProject(e, fixture.WithNamePrefix("inherited"), fixture.InGroup(group))
		user := fixture.NewUser(e, "inheritor")
		member := map[string]any{"project_id": project.IDParam(), "user_id": user.ID}

		refused := harness.Refused(s, actionProjectMemberInherited, member, harness.FailureNotFound)
		e.T.Logf("the inherited read of a user who is a member of nothing is refused: %s", firstLine(refused))

		fixture.AddGroupMember(e, group, user, gl.DeveloperPermissions)
		inherited := harness.Do[members.Output](s, actionProjectMemberInherited, member)
		if inherited.ID != user.ID || inherited.AccessLevel != int(gl.DeveloperPermissions) {
			e.T.Errorf("member_inherited answered user %d at level %d, want %d as the group's Developer", inherited.ID, inherited.AccessLevel, user.ID)
		}
	})
}

// TestProjectMembers_OwnProject_ListsAndGetsTheOwner lists the members of
// one project on every surface, finds the run user among them as its
// owner, and reads that membership back by user ID.
//
// Replaces: TestIndividual_Members, TestMeta_Members
func TestProjectMembers_OwnProject_ListsAndGetsTheOwner(t *testing.T) {
	e := harness.New(t)
	rt := e.Runtime()

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("members"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		id := project.IDParam()

		listed := harness.Do[members.ListOutput](s, actionProjectMembers, map[string]any{"project_id": id})
		if !containsID(memberUserIDs(listed.Members), rt.UserID) {
			e.T.Fatalf("the members of project %d do not hold its creator %d: %+v", project.ID, rt.UserID, listed.Members)
		}

		owner := harness.Do[members.Output](s, actionProjectMemberGet, map[string]any{"project_id": id, "user_id": rt.UserID})
		if owner.ID != rt.UserID || owner.Username != rt.Username {
			e.T.Errorf("member_get answered %d %q, want the run user %d %q", owner.ID, owner.Username, rt.UserID, rt.Username)
		}
		if owner.AccessLevel != int(gl.OwnerPermissions) {
			e.T.Errorf("the creator holds access level %d on project %d, want owner (%d)", owner.AccessLevel, project.ID, gl.OwnerPermissions)
		}
	})
}

// memberUserIDs collects the user IDs of listed members.
func memberUserIDs(listed []members.Output) []int64 {
	ids := make([]int64, 0, len(listed))
	for _, member := range listed {
		ids = append(ids, member.ID)
	}
	return ids
}
