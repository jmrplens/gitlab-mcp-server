// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// workitemdiscussions_test.go covers the discussion threads of a work item
// and their notes through GitLab's work item REST API, once per surface,
// through the project and through the namespace route named by the project's
// full path. It pins the work_item_rest_api flag the way the notes scenario
// does.

package common

import (
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemdiscussions"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// workItemThreadActions are the nine thread actions of one scope.
type workItemThreadActions struct {
	scope                                                       string
	list, get, create, resolve                                  harness.ActionID
	noteList, noteGet, noteCreate, noteUpdate, noteDeleteAction harness.ActionID
}

// TestWorkItemDiscussions_ProjectAndNamespace_Lifecycle pins the flag on and,
// on every surface and in both scopes, starts a thread on an issue, finds it
// in the listing, reads it, replies, pages the thread's notes, reads and
// edits the reply, resolves the reply and then the thread, reopens the
// thread, and deletes the reply.
func TestWorkItemDiscussions_ProjectAndNamespace_Lifecycle(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))
	if !pinWorkItemRESTAPI(e) {
		return
	}

	project := workItemThreadActions{
		scope: "project_id", list: actionWorkItemDiscussionList, get: actionWorkItemDiscussionGet,
		create: actionWorkItemDiscussionCreate, resolve: actionWorkItemDiscussionResolve,
		noteList: actionWorkItemDiscussionNoteList, noteGet: actionWorkItemDiscussionNoteGet,
		noteCreate: actionWorkItemDiscussionNoteCreate, noteUpdate: actionWorkItemDiscussionNoteUpdate,
		noteDeleteAction: actionWorkItemDiscussionNoteDelete,
	}
	namespace := workItemThreadActions{
		scope: "namespace_id", list: actionNamespaceWorkItemDiscussionList, get: actionNamespaceWorkItemDiscussionGet,
		create: actionNamespaceWorkItemDiscussionCreate, resolve: actionNamespaceWorkItemDiscussionResolve,
		noteList: actionNamespaceWorkItemDiscussionNoteList, noteGet: actionNamespaceWorkItemDiscussionNoteGet,
		noteCreate: actionNamespaceWorkItemDiscussionNoteCreate, noteUpdate: actionNamespaceWorkItemDiscussionNoteUpdate,
		noteDeleteAction: actionNamespaceWorkItemDiscussionNoteDelete,
	}
	harness.SurfacesWith(e, buildWorkItemFixture("withreads"), func(e *harness.Env, surface harness.Surface, f workItemFixture) {
		s := e.On(surface)
		assertWorkItemThreadLifecycle(e, s, project, map[string]any{"project_id": f.project.IDParam(), "work_item_iid": f.issue.IID})
		assertWorkItemThreadLifecycle(e, s, namespace, map[string]any{"namespace_id": f.project.Path, "work_item_iid": f.issue.IID})
	})
}

// assertWorkItemThreadLifecycle walks one scope's nine actions on the work
// item target names. Both outputs of a scope share the thread shape, so the
// project types decode either.
func assertWorkItemThreadLifecycle(e *harness.Env, s *harness.Session, a workItemThreadActions, target map[string]any) {
	e.T.Helper()

	created := harness.Do[workitemdiscussions.Output](s, a.create, withParams(target, map[string]any{"body": "thread through " + a.scope}))
	if created.ID == "" || len(created.Notes) == 0 || !created.Resolvable {
		e.T.Fatalf("%s answered %+v, want a resolvable thread with its first note", a.create, created)
	}
	thread := withParams(target, map[string]any{"discussion_id": created.ID})

	listed := harness.Do[workitemdiscussions.ListOutput](s, a.list, withParams(target, map[string]any{"activity_filter": "only_comments"}))
	if !slices.ContainsFunc(listed.Discussions, func(d workitemdiscussions.Output) bool { return d.ID == created.ID }) {
		e.T.Errorf("%s does not hold thread %s among %d", a.list, created.ID, len(listed.Discussions))
	}
	if got := harness.Do[workitemdiscussions.Output](s, a.get, thread); got.ID != created.ID {
		e.T.Errorf("%s answered thread %s, want %s", a.get, got.ID, created.ID)
	}

	reply := harness.Do[workitemdiscussions.NoteOutput](s, a.noteCreate, withParams(thread, map[string]any{"body": "reply"}))
	if reply.ID == 0 || reply.Body != "reply" {
		e.T.Fatalf("%s answered %+v, want the reply", a.noteCreate, reply)
	}
	note := withParams(thread, map[string]any{"note_id": reply.ID})

	notes := harness.Do[workitemdiscussions.NoteListOutput](s, a.noteList, withParams(thread, map[string]any{"per_page": 1}))
	if len(notes.Notes) != 1 || notes.Pagination.NextPageToken == "" {
		e.T.Errorf("%s with per_page 1 answered %d notes and next_page_token %q, want one note and a next page", a.noteList, len(notes.Notes), notes.Pagination.NextPageToken)
	} else {
		next := harness.Do[workitemdiscussions.NoteListOutput](s, a.noteList, withParams(thread, map[string]any{"per_page": 1, "page_token": notes.Pagination.NextPageToken}))
		if len(next.Notes) != 1 || next.Notes[0].ID != reply.ID {
			e.T.Errorf("%s on the next page answered %+v, want the reply %d", a.noteList, next.Notes, reply.ID)
		}
	}
	if got := harness.Do[workitemdiscussions.NoteOutput](s, a.noteGet, note); got.ID != reply.ID {
		e.T.Errorf("%s answered note %d, want %d", a.noteGet, got.ID, reply.ID)
	}
	if edited := harness.Do[workitemdiscussions.NoteOutput](s, a.noteUpdate, withParams(note, map[string]any{"body": "edited reply"})); edited.Body != "edited reply" {
		e.T.Errorf("%s answered the body %q, want the one just written", a.noteUpdate, edited.Body)
	}
	if resolvedNote := harness.Do[workitemdiscussions.NoteOutput](s, a.noteUpdate, withParams(note, map[string]any{"resolved": true})); !resolvedNote.Resolved {
		e.T.Errorf("%s with resolved=true answered %+v, want the note resolved", a.noteUpdate, resolvedNote)
	}

	if resolved := harness.Do[workitemdiscussions.Output](s, a.resolve, withParams(thread, map[string]any{"resolved": true})); !resolved.Resolved {
		e.T.Errorf("%s with resolved=true answered %+v, want the thread resolved", a.resolve, resolved)
	}
	if reopened := harness.Do[workitemdiscussions.Output](s, a.resolve, withParams(thread, map[string]any{"resolved": false})); reopened.Resolved {
		e.T.Errorf("%s with resolved=false answered %+v, want the thread open", a.resolve, reopened)
	}

	harness.DoVoid(s, a.noteDeleteAction, note)
	refused := harness.Refused(s, a.noteGet, note, harness.FailureNotFound)
	e.T.Logf("the read of reply %d after its delete is refused: %s", reply.ID, firstLine(refused))
}
