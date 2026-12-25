// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// issuediscussions_test.go covers the threaded discussions of an issue
// through the server: open a thread, find it in the listing, read it, add a
// note, list its notes and read one, resolve and reopen it, edit the opening
// note and delete it, once per surface on one shared issue; and open a
// thread whose first note is quick actions alone, which GitLab runs without
// opening a thread.

package common

import (
	"slices"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issuediscussions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrdiscussions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/snippetdiscussions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestIssueDiscussions_CommandsOnlyBody_OpensNoThread opens, on every
// surface, a thread on the fixture issue whose first note is a /label quick
// action and nothing else. GitLab runs it, opens no thread and answers 202
// with what the command did (issue 1999), so the answer must carry the
// commands-only status with GitLab's summary, no thread ID and no note, the
// label must be on the issue, and no thread may hold the command's text.
func TestIssueDiscussions_CommandsOnlyBody_OpensNoThread(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) issueFixture {
		return newIssueFixture(e, "issuedisccommands")
	}, func(e *harness.Env, surface harness.Surface, f issueFixture) {
		s := e.On(surface)
		label := fixture.NewLabel(e, f.project, "thread-commands-"+string(surface))
		body := `/label ~"` + label.Name + `"`

		answer := commandsOnlyAnswer[issuediscussions.Output](e, s, actionIssueDiscussionCreate, withParams(f.params(), map[string]any{"body": body}))
		if answer.ID != "" || len(answer.Notes) != 0 {
			e.T.Errorf("discussion_create of a body of quick actions alone answered %+v, want no thread and no note", answer)
		}

		issue, _, err := e.Client().GL().Issues.GetIssue(f.project.ID, f.issue.IID, gl.WithContext(e.Ctx))
		if err != nil {
			e.T.Fatalf("reading issue %d back: %v", f.issue.IID, err)
		}
		if !slices.Contains(issue.Labels, label.Name) {
			e.T.Errorf("issue %d carries labels %v, want %q the quick action added", f.issue.IID, issue.Labels, label.Name)
		}
		listed := harness.Do[issuediscussions.ListOutput](s, actionIssueDiscussionList, f.params())
		for _, thread := range listed.Discussions {
			for _, note := range toolutil.DiscussionThreadOutput(thread).Notes {
				if note != nil && note.Body == body {
					e.T.Errorf("thread %s holds the command's text %q, want no thread opened for it", thread.ID, body)
				}
			}
		}
	})
}

// discussionThread is the thread type of each discussion package these
// helpers read: each is a type of its own over the one shared thread shape,
// so one helper converts any of them to that shape and reads the three
// listings.
type discussionThread interface {
	issuediscussions.Output | mrdiscussions.Output | snippetdiscussions.Output
}

// discussionIDs lists the IDs of a discussion listing.
func discussionIDs[T discussionThread](discussions []T) []string {
	ids := make([]string, 0, len(discussions))
	for _, discussion := range discussions {
		ids = append(ids, toolutil.DiscussionThreadOutput(discussion).ID)
	}
	return ids
}

// threadHoldsNote reports whether the named thread of a listing still
// carries the note.
func threadHoldsNote[T discussionThread](discussions []T, threadID string, noteID int64) bool {
	for _, thread := range discussions {
		discussion := toolutil.DiscussionThreadOutput(thread)
		if discussion.ID != threadID {
			continue
		}
		for _, note := range discussion.Notes {
			if note != nil && note.ID == noteID {
				return true
			}
		}
	}
	return false
}

// assertIssueThreadNotesAndResolve lists the notes of an issue thread and
// finds its opening note and the reply among them, reads the reply alone,
// then resolves the thread and reopens it, holding each answer to the thread
// with its notes in the resolved state the call left.
func assertIssueThreadNotesAndResolve(e *harness.Env, s *harness.Session, threadParams map[string]any, threadID string, openingID int64, reply issuediscussions.NoteOutput) {
	e.T.Helper()

	notes := harness.Do[issuediscussions.NoteListOutput](s, actionIssueDiscussionNoteList, threadParams)
	listedIDs := make([]int64, 0, len(notes.Notes))
	for _, n := range notes.Notes {
		listedIDs = append(listedIDs, n.ID)
	}
	if !slices.Contains(listedIDs, openingID) || !slices.Contains(listedIDs, reply.ID) {
		e.T.Errorf("the notes of %s are %v, want the opening note %d and the reply %d", threadID, listedIDs, openingID, reply.ID)
	}
	read := harness.Do[issuediscussions.NoteOutput](s, actionIssueDiscussionNoteGet, withParams(threadParams, map[string]any{"note_id": reply.ID}))
	if read.ID != reply.ID || read.Body != reply.Body {
		e.T.Errorf("discussion_note_get answered %+v, want note %d with the reply body", read, reply.ID)
	}

	resolved := harness.Do[issuediscussions.Output](s, actionIssueDiscussionResolve, withParams(threadParams, map[string]any{"resolved": true}))
	if resolved.ID != threadID || !threadNotesResolved(resolved, true) {
		e.T.Errorf("discussion_resolve answered %+v, want thread %s with every resolvable note resolved", resolved, threadID)
	}
	reopened := harness.Do[issuediscussions.Output](s, actionIssueDiscussionResolve, withParams(threadParams, map[string]any{"resolved": false}))
	if reopened.ID != threadID || !threadNotesResolved(reopened, false) {
		e.T.Errorf("discussion_resolve with resolved=false answered %+v, want thread %s with no note resolved", reopened, threadID)
	}
}

// assertIssueNoteResolvesAlone resolves one note of a thread and reopens it
// through the note's own update, reading each state off the answer.
func assertIssueNoteResolvesAlone(e *harness.Env, s *harness.Session, threadParams map[string]any, noteID int64) {
	e.T.Helper()
	for _, resolved := range []bool{true, false} {
		answered := harness.Do[issuediscussions.NoteOutput](s, actionIssueDiscussionUpdateNote, withParams(threadParams, map[string]any{
			"note_id": noteID, "resolved": resolved,
		}))
		if answered.ID != noteID || answered.Resolved != resolved {
			e.T.Errorf("discussion_update_note with resolved=%t answered %+v, want note %d with it", resolved, answered, noteID)
		}
	}
}

// threadNotesResolved reports whether every resolvable note of an issue
// thread carries the resolved state want, and whether it holds one at all.
func threadNotesResolved(thread issuediscussions.Output, want bool) bool {
	resolvable := 0
	for _, note := range toolutil.DiscussionThreadOutput(thread).Notes {
		if note == nil || !note.Resolvable {
			continue
		}
		resolvable++
		if note.Resolved != want {
			return false
		}
	}
	return resolvable > 0
}

// TestIssueDiscussions_Lifecycle_CreateListGetAddUpdateDeleteNote opens a
// thread on the fixture issue on every surface, finds it in the listing,
// reads it back, replies to it, lists the thread's notes and reads the reply
// alone, resolves the thread and reopens it, edits the opening note and
// deletes that note, reading each answer for the ID or the body it promises.
//
// Replaces: TestIndividual_IssueDiscussions, TestMeta_IssueDiscussions
func TestIssueDiscussions_Lifecycle_CreateListGetAddUpdateDeleteNote(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) issueFixture {
		return newIssueFixture(e, "issuedisc")
	}, func(e *harness.Env, surface harness.Surface, f issueFixture) {
		s := e.On(surface)
		params := f.params()
		body := "thread from the " + string(surface) + " surface"

		created, said := harness.DoAnswer[issuediscussions.Output](s, actionIssueDiscussionCreate, withParams(params, map[string]any{"body": body}))
		if created.ID == "" || len(created.Notes) == 0 || created.Notes[0].Body != body {
			e.T.Fatalf("discussion_create answered %+v, want a thread with an ID opened by the note %q", created, body)
		}
		// The thread card is the issue discussion's own, not the commit
		// discussion card the registry used to render every shared thread
		// shape with (issue 1291). Next steps are named in the dynamic
		// surface's call form, the canonical ID, which the other surfaces may
		// spell their own way.
		if containsAny(said, "commit_discussion") {
			e.T.Errorf("the issue thread card points at commit discussion actions: %s", said)
		}
		if surface == harness.SurfaceDynamic {
			assertMentions(e, "the issue thread card's next steps", said, "issue.discussion_add_note", "issue.discussion_update_note")
		}
		noteID := created.Notes[0].ID
		threadParams := withParams(params, map[string]any{"discussion_id": created.ID})

		listed := harness.Do[issuediscussions.ListOutput](s, actionIssueDiscussionList, params)
		if !slices.Contains(discussionIDs(listed.Discussions), created.ID) {
			e.T.Errorf("the issue's discussions do not hold %s: %v", created.ID, discussionIDs(listed.Discussions))
		}

		got := harness.Do[issuediscussions.Output](s, actionIssueDiscussionGet, threadParams)
		if got.ID != created.ID || len(got.Notes) == 0 {
			e.T.Errorf("discussion_get answered %+v, want thread %s with its note", got, created.ID)
		}

		reply := harness.Do[issuediscussions.NoteOutput](s, actionIssueDiscussionAddNote, withParams(threadParams, map[string]any{"body": "a reply"}))
		if reply.ID == 0 || reply.Body != "a reply" {
			e.T.Errorf("discussion_add_note answered %+v, want the reply with an ID", reply)
		}

		assertIssueThreadNotesAndResolve(e, s, threadParams, created.ID, noteID, reply)

		updated := harness.Do[issuediscussions.NoteOutput](s, actionIssueDiscussionUpdateNote, withParams(threadParams, map[string]any{
			"note_id": noteID, "body": body + " (edited)",
		}))
		if updated.ID != noteID || updated.Body != body+" (edited)" {
			e.T.Errorf("discussion_update_note answered %+v, want note %d with the edited body", updated, noteID)
		}
		assertIssueNoteResolvesAlone(e, s, threadParams, noteID)

		// The listing rather than the thread read afterwards: the reply keeps
		// the thread alive once its opening note is gone, and the listing
		// answers either way, where a read of a thread GitLab folded would
		// fail for a reason that is not the delete's.
		harness.DoVoid(s, actionIssueDiscussionDeleteNote, withParams(threadParams, map[string]any{"note_id": noteID}))
		after := harness.Do[issuediscussions.ListOutput](s, actionIssueDiscussionList, params)
		if threadHoldsNote(after.Discussions, created.ID, noteID) {
			e.T.Errorf("note %d is still in thread %s after its delete", noteID, created.ID)
		}
	})
}
