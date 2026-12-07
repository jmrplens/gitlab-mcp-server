// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// workitemnotes_test.go covers the notes of a work item through GitLab's
// work item REST API, once per surface: through the project, and through the
// namespace route named by the project's full path, which GitLab resolves to
// the project. GitLab serves the API behind the work_item_rest_api flag,
// off by default, so the scenario pins it on for its length and puts it back.

package common

import (
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemnotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// flagWorkItemRESTAPI is the flag GitLab serves the work item REST API
// behind (lib/api/helpers/work_items/authorization.rb), off by default.
const flagWorkItemRESTAPI = "work_item_rest_api"

// workItemFixture is a project and an issue in it, the work item the
// scenarios drive by its iid.
type workItemFixture struct {
	project fixture.Project
	issue   fixture.Issue
}

// buildWorkItemFixture creates the project and the issue.
func buildWorkItemFixture(prefix string) func(*harness.Env) workItemFixture {
	return func(e *harness.Env) workItemFixture {
		project := fixture.NewProject(e, fixture.WithNamePrefix(prefix))
		return workItemFixture{project: project, issue: fixture.NewIssue(e, project, e.Name("work item"))}
	}
}

// pinWorkItemRESTAPI pins the flag on, and reports whether this GitLab
// defines it at all; a release that does not predates the API.
func pinWorkItemRESTAPI(e *harness.Env) bool {
	e.T.Helper()
	if !fixture.FeatureDefined(e, flagWorkItemRESTAPI) {
		e.T.Logf("this GitLab does not define %s, so the work item REST API is not in this release", flagWorkItemRESTAPI)
		return false
	}
	fixture.PinFeature(e, flagWorkItemRESTAPI, true)
	return true
}

// workItemNoteActions are the five note actions of one scope, and the
// parameter and value that name the scope.
type workItemNoteActions struct {
	scope                                   string
	list, get, create, update, deleteAction harness.ActionID
}

// TestWorkItemNotes_ProjectAndNamespace_Lifecycle pins the flag on and, on
// every surface, comments on an issue through the work item REST API of its
// project and of its namespace, finds the note in the listing, reads it,
// edits it, deletes it and holds the read after the delete to GitLab's 404.
func TestWorkItemNotes_ProjectAndNamespace_Lifecycle(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	if !pinWorkItemRESTAPI(e) {
		return
	}

	project := workItemNoteActions{
		scope: "project_id", list: actionWorkItemNoteList, get: actionWorkItemNoteGet, create: actionWorkItemNoteCreate,
		update: actionWorkItemNoteUpdate, deleteAction: actionWorkItemNoteDelete,
	}
	namespace := workItemNoteActions{
		scope: "namespace_id", list: actionNamespaceWorkItemNoteList, get: actionNamespaceWorkItemNoteGet, create: actionNamespaceWorkItemNoteCreate,
		update: actionNamespaceWorkItemNoteUpdate, deleteAction: actionNamespaceWorkItemNoteDelete,
	}
	harness.SurfacesWith(e, buildWorkItemFixture("winotes"), func(e *harness.Env, surface harness.Surface, f workItemFixture) {
		s := e.On(surface)
		assertWorkItemNoteLifecycle(e, s, project, map[string]any{"project_id": f.project.IDParam(), "work_item_iid": f.issue.IID})
		assertWorkItemNoteLifecycle(e, s, namespace, map[string]any{"namespace_id": f.project.Path, "work_item_iid": f.issue.IID})
	})
}

// assertWorkItemNoteLifecycle walks one scope's five actions on the work
// item target names.
func assertWorkItemNoteLifecycle(e *harness.Env, s *harness.Session, a workItemNoteActions, target map[string]any) {
	e.T.Helper()
	body := "note through " + a.scope

	created := harness.Do[workitemnotes.NoteOutput](s, a.create, withParams(target, map[string]any{"body": body}))
	if created.ID == 0 || created.Body != body || created.System {
		e.T.Fatalf("%s answered %+v, want a comment holding %q", a.create, created, body)
	}
	note := withParams(target, map[string]any{"note_id": created.ID})

	listed := harness.Do[workitemnotes.ListOutput](s, a.list, withParams(target, map[string]any{"activity_filter": "only_comments", "sort": "desc"}))
	if !slices.ContainsFunc(listed.Notes, func(n workitemnotes.NoteOutput) bool { return n.ID == created.ID }) {
		e.T.Errorf("%s does not hold note %d among %d", a.list, created.ID, len(listed.Notes))
	}
	got := harness.Do[workitemnotes.NoteOutput](s, a.get, note)
	if got.ID != created.ID || got.Body != body {
		e.T.Errorf("%s answered %+v, want note %d", a.get, got, created.ID)
	}

	// lib/api/work_items/notes.rb mounts the note update and delete from
	// GitLab 19.6; an older release stops at the read.
	if !e.GitLabAtLeast(19, 6) {
		e.T.Logf("this GitLab predates the work item note update and delete (19.6), so %s and %s are not sent", a.update, a.deleteAction)
		return
	}
	edited := harness.Do[workitemnotes.NoteOutput](s, a.update, withParams(note, map[string]any{"body": body + ", edited"}))
	if edited.ID != created.ID || edited.Body != body+", edited" {
		e.T.Errorf("%s answered %+v, want note %d with the new body", a.update, edited, created.ID)
	}

	harness.DoVoid(s, a.deleteAction, note)
	refused := harness.Refused(s, a.get, note, harness.FailureNotFound)
	e.T.Logf("the read of note %d after its delete is refused: %s", created.ID, firstLine(refused))
}
