// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// b7_issue_moves_test.go covers the two writes that change where an issue
// sits: the move to another project, and the reorder within its own list.
// Neither was reached by the rebuilt suite. Beside them, the clone into
// another project, which copies an issue and leaves it where it was.
//
// The two are asserted differently on purpose, and the difference is what
// the old CE suite did with each. The move is a happy path it asserted. The
// reorder it only ever reached on an error path, and that is what is
// asserted here: a reorder that names neither neighbor is one GitLab
// refuses, and the refusal is worth a test because the message is what tells
// a model which parameter it left out.

package common

import (
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issuenotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issues"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// issueMoveFixture is the project an issue is moved out of and the one it is
// moved into. Both are shared by the surfaces; the issue each surface moves
// is its own, since a move leaves the source project without it.
type issueMoveFixture struct {
	source fixture.Project
	target fixture.Project
}

// TestIssueMove_ToAnotherProject_AnswersTheIssueInTheTarget creates an issue
// of its own on every surface in the source project and moves it into the
// target project, reading the new home off the answer.
func TestIssueMove_ToAnotherProject_AnswersTheIssueInTheTarget(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) issueMoveFixture {
		return issueMoveFixture{
			source: fixture.NewProject(e, fixture.WithNamePrefix("issuemovefrom")),
			target: fixture.NewProject(e, fixture.WithNamePrefix("issuemoveto")),
		}
	}, func(e *harness.Env, surface harness.Surface, f issueMoveFixture) {
		s := e.On(surface)
		title := "move fixture for the " + string(surface) + " surface"
		issue := fixture.NewIssue(e, f.source, title)

		moved := harness.Do[issues.Output](s, actionIssueMove, map[string]any{
			"project_id": f.source.IDParam(), "issue_iid": issue.IID, "to_project_id": f.target.ID,
		})
		if moved.ProjectID != f.target.ID {
			e.T.Errorf("move answered an issue of project %d, want it in project %d: %+v", moved.ProjectID, f.target.ID, moved)
		}
		if moved.IID == 0 || moved.Title != title {
			e.T.Errorf("move answered %+v, want the issue titled %q with an iid of its own in the target", moved, title)
		}
	})
}

// TestIssueClone_ToAnotherProject_AnswersTheCopyAndLeavesTheSource creates
// an issue of its own on every surface in the source project, comments on
// it, and clones it with its notes into the target project, reading the copy
// off the answer, the comment off the copy's notes, and the source back from
// where it was: a clone, unlike a move, leaves the source open in its own
// project.
func TestIssueClone_ToAnotherProject_AnswersTheCopyAndLeavesTheSource(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) issueMoveFixture {
		return issueMoveFixture{
			source: fixture.NewProject(e, fixture.WithNamePrefix("issueclonefrom")),
			target: fixture.NewProject(e, fixture.WithNamePrefix("issuecloneto")),
		}
	}, func(e *harness.Env, surface harness.Surface, f issueMoveFixture) {
		s := e.On(surface)
		title := "clone fixture for the " + string(surface) + " surface"
		issue := fixture.NewIssue(e, f.source, title)
		comment := "clone comment from the " + string(surface) + " surface"
		note := harness.Do[issuenotes.Output](s, actionIssueNoteCreate, map[string]any{
			"project_id": f.source.IDParam(), "issue_iid": issue.IID, "body": comment,
		})
		if note.ID == 0 || note.Body != comment {
			e.T.Fatalf("note_create answered %+v, want the comment %q with an ID", note, comment)
		}

		copied := harness.Do[issues.Output](s, actionIssueClone, map[string]any{
			"project_id": f.source.IDParam(), "issue_iid": issue.IID, "to_project_id": f.target.ID, "with_notes": true,
		})
		if copied.ProjectID != f.target.ID || copied.IID == 0 || copied.Title != title {
			e.T.Errorf("clone answered %+v, want an issue titled %q in project %d", copied, title, f.target.ID)
		}
		if copied.ID == issue.ID {
			e.T.Errorf("clone answered the source issue %d itself, want a copy of its own", issue.ID)
		}
		if copied.IID != 0 {
			notes := harness.Do[issuenotes.ListOutput](s, actionIssueNoteList, map[string]any{
				"project_id": f.target.IDParam(), "issue_iid": copied.IID,
			})
			if !slices.Contains(noteBodies(notes.Notes), comment) {
				e.T.Errorf("the copy's notes are %q, want them to hold the source's comment %q", noteBodies(notes.Notes), comment)
			}
		}

		source := harness.Do[issues.Output](s, actionIssueGet, map[string]any{"project_id": f.source.IDParam(), "issue_iid": issue.IID})
		if source.ID != issue.ID || source.State != "opened" {
			e.T.Errorf("the source issue after the clone reads %+v, want issue %d still open", source, issue.ID)
		}
	})
}

// TestIssueReorder_WithoutANeighbour_IsRefusedNamingBothParameters asks for a
// reorder that names neither the issue to sit after nor the one to sit
// before, on every surface, and holds GitLab's refusal to a message that
// names both parameters and the project they have to share.
//
// The happy path is not driven here: the old CE suite never reached it
// either, and a reorder that works needs a second issue positioned relative
// to the first, which is state this scenario would have to build only to
// leave the refusal untested.
func TestIssueReorder_WithoutANeighbor_IsRefusedNamingBothParameters(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) issueFixture {
		return newIssueFixture(e, "issuereorder")
	}, func(e *harness.Env, surface harness.Surface, f issueFixture) {
		s := e.On(surface)

		refused := harness.ExpectToolError(s, actionIssueReorder, f.params(), "move_after_id")
		assertMentions(e, "the reorder refusal", refused, "move_before_id", "same project")
		e.T.Logf("the reorder naming no neighbor was refused: %s", firstLine(refused))
	})
}
