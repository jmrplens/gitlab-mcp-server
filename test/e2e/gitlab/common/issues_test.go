// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// issues_test.go covers an issue's create and update through the server,
// which the old suite made only to build the issue its Enterprise
// scenarios stood on: the one an epic collects, the one whose weight
// events are listed.

package common

import (
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issues"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestIssue_CreateAndUpdate_TitleFollows creates an issue on every surface
// in a shared project, then retitles it and reads the new title off the
// answer.
//
// Replaces: TestMeta_EpicIssues, TestMeta_IssueWeightEvents
func TestIssue_CreateAndUpdate_TitleFollows(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("issuecreate"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		params := map[string]any{"project_id": project.IDParam()}
		title := e.Name("issue")

		created := harness.Do[issues.Output](s, actionIssueCreate, withParams(params, map[string]any{"title": title, "description": "created by the e2e suite"}))
		if created.IID == 0 || created.Title != title {
			e.T.Fatalf("issue create answered %+v, want the issue %q with an iid", created, title)
		}

		updated := harness.Do[issues.Output](s, actionIssueUpdate, withParams(params, map[string]any{"issue_iid": created.IID, "title": "Updated " + title}))
		if updated.IID != created.IID || updated.Title != "Updated "+title {
			e.T.Errorf("issue update answered %+v, want issue #%d retitled", updated, created.IID)
		}
	})
}

// TestIssue_Create_AddsRemovesLabelsAndLocksTheDiscussion creates an issue on
// every surface with a label, one to add and one to leave off, and with its
// discussion locked, and reads all of it off the answer. The label left off is
// created first, since GitLab looks it up before it creates the names of
// labels and leaves on one it did not find.
func TestIssue_Create_AddsRemovesLabelsAndLocksTheDiscussion(t *testing.T) {
	e := harness.New(t)

	type createFixture struct {
		project fixture.Project
		dropped fixture.Label
	}
	harness.SurfacesWith(e, func(e *harness.Env) createFixture {
		project := fixture.NewProject(e, fixture.WithNamePrefix("issuecreatelabels"))
		return createFixture{project: project, dropped: fixture.NewLabel(e, project, "dropped")}
	}, func(e *harness.Env, surface harness.Surface, f createFixture) {
		created := harness.Do[issues.Output](e.On(surface), actionIssueCreate, map[string]any{
			"project_id": f.project.IDParam(), "title": e.Name("issue"), "labels": []string{"kept", f.dropped.Name},
			"add_labels": []string{"added"}, "remove_labels": []string{f.dropped.Name}, "discussion_locked": true,
		})
		slices.Sort(created.Labels)
		if !slices.Equal(created.Labels, []string{"added", "kept"}) || !created.DiscussionLocked {
			e.T.Errorf("issue create answered labels %v and discussion_locked %t, want added and kept, locked", created.Labels, created.DiscussionLocked)
		}
	})
}

// TestIssue_Update_StaleLockVersion_IsRefused retitles an issue of its own on
// every surface with the lock_version its read answered with, then sends the
// same version again: GitLab 19.7 refuses the second retitle with 409, since
// the first one moved the version on, and the title stays the first one's.
func TestIssue_Update_StaleLockVersion_IsRefused(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.GitLabAtLeast(19, 7)))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("issuelock"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		issue := fixture.NewIssue(e, project, "locked on the "+string(surface)+" surface")
		params := map[string]any{"project_id": project.IDParam(), "issue_iid": issue.IID}

		read := harness.Do[issues.Output](s, actionIssueGet, params)
		if read.LockVersion == nil {
			e.T.Fatalf("issue get answered %+v, want its lock_version", read)
		}
		retitled := harness.Do[issues.Output](s, actionIssueUpdate,
			withParams(params, map[string]any{"title": "first retitle", "lock_version": *read.LockVersion}))
		if retitled.Title != "first retitle" || retitled.LockVersion == nil || *retitled.LockVersion == *read.LockVersion {
			e.T.Errorf("issue update answered %+v, want the new title and a later lock_version than %d", retitled, *read.LockVersion)
		}

		harness.ExpectToolError(s, actionIssueUpdate,
			withParams(params, map[string]any{"title": "second retitle", "lock_version": *read.LockVersion}), "retry with the lock_version it returns")
		if after := harness.Do[issues.Output](s, actionIssueGet, params); after.Title != "first retitle" {
			e.T.Errorf("the issue is titled %q after a refused update, want the first retitle kept", after.Title)
		}
	})
}

// TestIssue_Update_EmptyValuesRemoveDescriptionDueDateAssigneesAndLabels
// creates an issue on every surface with a description, a due date, the
// runtime user as its assignee and a label, then sends each of them empty in
// one update and holds the answer and a fresh read to an issue with none of
// them. Each used to be dropped for being empty, so the update reported
// success with the issue unchanged (issue 1297).
func TestIssue_Update_EmptyValuesRemoveDescriptionDueDateAssigneesAndLabels(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("issueclear"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		params := map[string]any{"project_id": project.IDParam()}

		created := harness.Do[issues.Output](s, actionIssueCreate, withParams(params, map[string]any{
			"title": e.Name("issueclear"), "description": "to be removed", "due_date": "2030-01-31",
			"assignee_ids": []int64{e.Runtime().UserID}, "labels": []string{"issueclear"},
		}))
		if created.Description == "" || created.DueDate == "" || len(created.Assignees) != 1 || len(created.Labels) != 1 {
			e.T.Fatalf("issue create answered %+v, want a description, a due date, one assignee and one label to remove", created)
		}

		issueParams := withParams(params, map[string]any{"issue_iid": created.IID})
		clearing := withParams(issueParams, map[string]any{
			"description": "", "due_date": "", "assignee_ids": []int64{}, "labels": []string{},
		})
		// The empty assignee list removes the one assignee the issue has, so
		// the update is refused unconfirmed and goes through with confirm.
		unconfirmed := harness.ExpectToolError(s, actionIssueUpdate, clearing, "confirm=true")
		assertMentions(e, "the unconfirmed removal of the issue's assignees", unconfirmed, "Remove all 1 assignees")
		cleared := harness.Do[issues.Output](s, actionIssueUpdate, withParams(clearing, map[string]any{"confirm": true}))
		read := harness.Do[issues.Output](s, actionIssueGet, issueParams)
		assertCleared := func(call string, out issues.Output) {
			if out.Description != "" || out.DueDate != "" || len(out.Assignees) != 0 || len(out.Labels) != 0 {
				e.T.Errorf("issue %s after the removal answered description %q, due date %q, assignees %v, labels %v; want none",
					call, out.Description, out.DueDate, out.Assignees, out.Labels)
			}
		}
		assertCleared("update", cleared)
		assertCleared("get", read)
	})
}

// TestIssueList_AssigneeNoneAndAny_SplitTheIssuesByAssignment creates one
// issue nobody is assigned and one assigned to the runtime user, then asks
// issue.list for assignee_id None and for any and holds each answer to the
// one issue it names. Both literals used to be refused as not an integer, and
// the 0 a caller reached for instead answered with no issue at all (issue
// 1354).
func TestIssueList_AssigneeNoneAndAny_SplitTheIssuesByAssignment(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("unassigned"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		params := map[string]any{"project_id": project.IDParam()}

		nobody := harness.Do[issues.Output](s, actionIssueCreate, withParams(params, map[string]any{"title": e.Name("nobody")}))
		somebody := harness.Do[issues.Output](s, actionIssueCreate, withParams(params, map[string]any{
			"title": e.Name("somebody"), "assignee_ids": []int64{e.Runtime().UserID},
		}))
		cases := []struct {
			value string
			want  int64
			not   int64
		}{
			{value: "None", want: nobody.IID, not: somebody.IID},
			{value: "any", want: somebody.IID, not: nobody.IID},
		}
		for _, c := range cases {
			e.Run(c.value, func(e *harness.Env) {
				listed := harness.Do[issues.ListOutput](s.In(e), actionIssueList, withParams(params, map[string]any{"assignee_id": c.value, "state": "opened"}))
				iids := issueIIDs(listed.Issues)
				if !slices.Contains(iids, c.want) || slices.Contains(iids, c.not) {
					e.T.Errorf("issue list with assignee_id %s answered %v, want #%d and not #%d", c.value, iids, c.want, c.not)
				}
			})
		}
	})
}
