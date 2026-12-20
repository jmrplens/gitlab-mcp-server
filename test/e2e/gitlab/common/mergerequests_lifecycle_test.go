// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// mergerequests_lifecycle_test.go covers the rest of a merge request's own
// lifecycle through the server: the read, the listing, the retitle, its
// commits and participants, the close and the state event it records, the
// delete. The create lives in mergerequests_test.go, which an earlier port
// wrote. Each surface opens a request of its own in one shared project,
// since the delete at the end consumes it.

package common

import (
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/branches"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/resourceevents"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The waits on what GitLab computes for a request after it exists: its
// commits and diff versions arrive once the diff is written, which the
// fixture's readiness wait usually covers and a loaded instance sometimes
// does not. The budget is the one the old suite used for the same reads.
const (
	mergeRequestReadInterval = 2 * time.Second
	mergeRequestReadWait     = 120 * time.Second
)

// mergeRequestFixture is a merge request in a project, with the branch and
// the one commit it carries over the default branch.
type mergeRequestFixture struct {
	project fixture.Project
	branch  fixture.Branch
	commit  fixture.Commit
	mr      fixture.MergeRequest
}

// newMergeRequestIn opens a mergeable request in an existing project: a
// branch off the default one, one file committed on it, the request from
// it, waited for until GitLab has finished preparing it. The prefix keeps
// the branches and files of the tests here apart.
func newMergeRequestIn(e *harness.Env, project fixture.Project, prefix string) mergeRequestFixture {
	e.T.Helper()

	branch := fixture.NewBranch(e, project, e.Name(prefix))
	commit := fixture.CommitFile(e, project, branch.Name, prefix+".txt", prefix+" fixture on "+branch.Name+"\n", "add the "+prefix+" fixture")
	mr := fixture.NewMergeRequest(e, project, branch.Name, project.DefaultBranch, e.Name(prefix))
	return mergeRequestFixture{project: project, branch: branch, commit: commit, mr: mr}
}

// newMergeRequestFixture creates a project and opens a mergeable request
// in it.
func newMergeRequestFixture(e *harness.Env, prefix string) mergeRequestFixture {
	e.T.Helper()
	return newMergeRequestIn(e, fixture.NewProject(e, fixture.WithNamePrefix(prefix)), prefix)
}

// params spells the two parameters every request-scoped action takes.
func (f mergeRequestFixture) params() map[string]any {
	return map[string]any{"project_id": f.project.IDParam(), "merge_request_iid": f.mr.IID}
}

// awaitPrepared waits until GitLab has finished preparing the request. The
// background job that prepares it records the issues its description refers
// to, reading the description as it was when the job loaded the request, so a
// description edited before the job ends can have its references deleted, and
// nothing records them again.
func (f mergeRequestFixture) awaitPrepared(e *harness.Env, s *harness.Session) {
	e.T.Helper()
	prepared := harness.Eventually(s, actionMergeRequestGet, f.params(), mergeRequestReadInterval, mergeRequestReadWait,
		func(out mergerequests.Output) bool { return out.PreparedAt != "" })
	e.T.Logf("request !%d was prepared at %s", f.mr.IID, prepared.PreparedAt)
}

// mergeRequestIIDs lists the iids of a request listing.
func mergeRequestIIDs(listed []mergerequests.Output) []int64 {
	ids := make([]int64, 0, len(listed))
	for _, mr := range listed {
		ids = append(ids, mr.IID)
	}
	return ids
}

// TestMergeRequest_Lifecycle_GetListUpdateCloseDelete opens a request of
// its own on every surface, reads it back, finds it among the open ones,
// retitles it, reads its commits and participants, closes it and reads the
// state event the close recorded, then deletes it and checks the read is
// refused.
//
// Replaces: TestIndividual_MergeRequests, TestMeta_MergeRequests, TestMeta_StateEvents
func TestMergeRequest_Lifecycle_GetListUpdateCloseDelete(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("mrlife"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		f := newMergeRequestIn(e, project, "mrlife")
		params := f.params()

		got := harness.Do[mergerequests.Output](s, actionMergeRequestGet, params)
		if got.IID != f.mr.IID || got.Title != f.mr.Title || got.State != "opened" {
			e.T.Errorf("merge_request get answered %+v, want the opened request !%d titled %q", got, f.mr.IID, f.mr.Title)
		}

		listed := harness.Do[mergerequests.ListOutput](s, actionMergeRequestList, map[string]any{"project_id": project.IDParam(), "state": "opened"})
		if !containsID(mergeRequestIIDs(listed.MergeRequests), f.mr.IID) {
			e.T.Errorf("the open requests do not hold !%d: %v", f.mr.IID, mergeRequestIIDs(listed.MergeRequests))
		}

		retitled := harness.Do[mergerequests.Output](s, actionMergeRequestUpdate, withParams(params, map[string]any{"title": "Updated " + f.mr.Title}))
		if retitled.IID != f.mr.IID || retitled.Title != "Updated "+f.mr.Title {
			e.T.Errorf("merge_request update answered %+v, want request !%d retitled", retitled, f.mr.IID)
		}

		commits := harness.Eventually(s, actionMergeRequestCommits, params, mergeRequestReadInterval, mergeRequestReadWait,
			func(out mergerequests.CommitsOutput) bool { return len(out.Commits) > 0 })
		if !commitListed(commits, f.commit.SHA) {
			e.T.Errorf("the request's commits do not hold the fixture commit %s: %+v", f.commit.ShortID, commits.Commits)
		}

		participants := harness.Do[mergerequests.ParticipantsOutput](s, actionMergeRequestParticipants, params)
		if !participantListed(participants, e.Runtime().UserID) {
			e.T.Errorf("the request's participants do not hold its author, user %d: %+v", e.Runtime().UserID, participants.Participants)
		}

		closed := harness.Do[mergerequests.Output](s, actionMergeRequestUpdate, withParams(params, map[string]any{"state_event": "close"}))
		if closed.IID != f.mr.IID || closed.State != "closed" {
			e.T.Errorf("merge_request update answered %+v, want request !%d closed", closed, f.mr.IID)
		}
		events := harness.Eventually(s, actionMergeRequestStateEventList, params, stateEventInterval, stateEventWait,
			func(out resourceevents.ListStateEventsOutput) bool { return len(out.Events) > 0 })
		if !stateEventRecorded(events.Events, "closed") {
			e.T.Errorf("the request's state events do not record the close: %+v", events.Events)
		}

		harness.DoVoid(s, actionMergeRequestDelete, params)
		refused := harness.Refused(s, actionMergeRequestGet, params, harness.FailureNotFound)
		e.T.Logf("the read of the deleted request was refused: %s", firstLine(refused))
	})
}

// TestMergeRequest_Update_EmptyListsRemoveAssigneesReviewersAndLabels gives a
// request of its own on every surface an assignee, a reviewer and a label
// through the update action, then sends each list empty and holds the answer
// and a fresh read to a request with none of the three. The update used to
// forward a list only when it held something, so the empty one never left and
// the call reported success with the request unchanged (issue 1300).
func TestMergeRequest_Update_EmptyListsRemoveAssigneesReviewersAndLabels(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("mrclear"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		f := newMergeRequestIn(e, project, "mrclear")
		params := f.params()
		self := e.Runtime().UserID

		set := harness.Do[mergerequests.Output](s, actionMergeRequestUpdate, withParams(params, map[string]any{
			"assignee_ids": []int64{self}, "reviewer_ids": []int64{self}, "labels": []string{"mrclear"},
		}))
		if len(set.Assignees) != 1 || len(set.Reviewers) != 1 || len(set.Labels) != 1 {
			e.T.Fatalf("merge_request update answered assignees %v, reviewers %v, labels %v; want one of each to clear",
				set.Assignees, set.Reviewers, set.Labels)
		}

		clearing := withParams(params, map[string]any{
			"assignee_ids": []int64{}, "reviewer_ids": []int64{}, "labels": []string{},
		})
		// The empty assignee list removes the one assignee the request has,
		// so the update is refused unconfirmed and goes through with confirm.
		unconfirmed := harness.ExpectToolError(s, actionMergeRequestUpdate, clearing, "confirm=true")
		assertMentions(e, "the unconfirmed removal of the request's assignees", unconfirmed, "Remove all 1 assignees")
		cleared := harness.Do[mergerequests.Output](s, actionMergeRequestUpdate, withParams(clearing, map[string]any{"confirm": true}))
		if len(cleared.Assignees) != 0 || len(cleared.Reviewers) != 0 || len(cleared.Labels) != 0 {
			e.T.Errorf("merge_request update with empty lists answered assignees %v, reviewers %v, labels %v; want none",
				cleared.Assignees, cleared.Reviewers, cleared.Labels)
		}
		read := harness.Do[mergerequests.Output](s, actionMergeRequestGet, params)
		if len(read.Assignees) != 0 || len(read.Reviewers) != 0 || len(read.Labels) != 0 {
			e.T.Errorf("merge_request get after the clear reads assignees %v, reviewers %v, labels %v; want none",
				read.Assignees, read.Reviewers, read.Labels)
		}
	})
}

// TestMergeRequest_Merge_KeepsTheBranchAskedForAndRefusesAnOverruledSquashFalse
// opens a mergeable request on every surface whose own settings delete its
// source branch and squash on merge, set through the update action. A merge
// asking for squash=false is refused naming merge_request.update, since GitLab
// ignores false on the merge route and would squash anyway; a merge asking to
// keep the branch merges and leaves the branch in place. The handler used to
// replace both of the caller's answers with the request's own (issue 1293).
func TestMergeRequest_Merge_KeepsTheBranchAskedForAndRefusesAnOverruledSquashFalse(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("mrkeep"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		branch := fixture.NewBranch(e, project, e.Name("mrkeep"))
		fixture.CommitFile(e, project, branch.Name, "mrkeep.txt", "mrkeep fixture on "+branch.Name+"\n", "add the mrkeep fixture")
		mr := fixture.NewMergeableMergeRequest(e, project, branch.Name, project.DefaultBranch, e.Name("mrkeep"))
		params := map[string]any{"project_id": project.IDParam(), "merge_request_iid": mr.IID}

		set := harness.Do[mergerequests.Output](s, actionMergeRequestUpdate, withParams(params, map[string]any{
			"remove_source_branch": true, "squash": true,
		}))
		if !set.ForceRemoveSourceBranch || !set.SquashOnMerge {
			e.T.Fatalf("merge_request update answered force_remove_source_branch=%t squash_on_merge=%t, want both true",
				set.ForceRemoveSourceBranch, set.SquashOnMerge)
		}

		harness.ExpectToolError(s, actionMergeRequestMerge, withParams(params, map[string]any{"squash": false}), "merge_request.update")

		fixture.WaitForMergeRequest(e, project, mr.IID)
		merged := harness.Eventually(s, actionMergeRequestMerge, withParams(params, map[string]any{"should_remove_source_branch": false}),
			mergeInterval, mergeWait, func(out mergerequests.Output) bool { return out.State == "merged" })
		if merged.IID != mr.IID {
			e.T.Errorf("merge answered request !%d, want !%d", merged.IID, mr.IID)
		}
		kept := harness.Do[branches.Output](s, actionBranchGet, map[string]any{"project_id": project.IDParam(), "branch_name": branch.Name})
		if kept.Name != branch.Name {
			e.T.Errorf("branch.get after the merge answered %q, want the source branch %q kept", kept.Name, branch.Name)
		}
	})
}

// commitListed reports whether a request's commits hold the given SHA.
func commitListed(out mergerequests.CommitsOutput, sha string) bool {
	for _, commit := range out.Commits {
		if commit.ID == sha {
			return true
		}
	}
	return false
}

// TestMergeRequestParticipants_List_PagesOneParticipantAtATime gives one
// merge request two participants, its author and a fixture user it is
// assigned to, and pages through them one at a time on every surface. GitLab
// pages the list although the route declares neither page nor per_page, and
// the action used to read the first twenty with no pagination block.
func TestMergeRequestParticipants_List_PagesOneParticipantAtATime(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.SurfacesWith(e, func(e *harness.Env) mergeRequestFixture {
		f := newMergeRequestFixture(e, "mrparticipantpage")
		assignee := fixture.NewUser(e, "mrparticipantpage")
		fixture.AddProjectMember(e, f.project, assignee, gl.DeveloperPermissions)
		fixture.AssignMergeRequest(e, f.project, f.mr.IID, assignee)
		awaitParticipant(e, assignee.Username, func() ([]*gl.BasicUser, error) {
			listed, _, err := e.Client().GL().MergeRequests.GetMergeRequestParticipants(f.project.ID, f.mr.IID, gl.WithContext(e.Ctx))
			return listed, err
		})
		return f
	}, func(e *harness.Env, surface harness.Surface, f mergeRequestFixture) {
		assertPagesOneAtATime(e, e.On(surface), actionMergeRequestParticipants, f.params(),
			func(out mergerequests.ParticipantsOutput) ([]string, toolutil.PaginationOutput) {
				usernames := make([]string, 0, len(out.Participants))
				for _, participant := range out.Participants {
					usernames = append(usernames, participant.Username)
				}
				return usernames, out.Pagination
			})
	})
}

// participantListed reports whether a participant listing holds the user.
func participantListed(out mergerequests.ParticipantsOutput, userID int64) bool {
	for _, participant := range out.Participants {
		if participant.ID == userID {
			return true
		}
	}
	return false
}
