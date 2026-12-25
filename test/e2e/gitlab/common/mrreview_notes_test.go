// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// mrreview_notes_test.go covers the review group's plain notes on a merge
// request: create, list, read, update and delete, once per surface on one
// shared request, and a note whose body is quick actions alone, which GitLab
// runs and keeps no note for.

package common

import (
	"slices"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrnotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestMRReviewNotes_CommandsOnlyBody_PublishesTheCommandsAndNoNote writes,
// on every surface, a merge request note whose body is a /label quick action
// and nothing else. GitLab runs it, keeps no note and answers 202 with what
// the command did (issue 1999), as it does for an issue note: the answer must
// carry the commands-only status with GitLab's summary and publish no note
// ID or body, the label must be on the merge request, and no note may hold
// the command's text.
func TestMRReviewNotes_CommandsOnlyBody_PublishesTheCommandsAndNoNote(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) mergeRequestFixture {
		return newMergeRequestFixture(e, "mrnotecommands")
	}, func(e *harness.Env, surface harness.Surface, f mergeRequestFixture) {
		s := e.On(surface)
		label := fixture.NewLabel(e, f.project, "commands-"+string(surface))
		body := `/label ~"` + label.Name + `"`

		answer := commandsOnlyAnswer[mrnotes.Output](e, s, actionMRReviewNoteCreate, withParams(f.params(), map[string]any{"body": body}))
		if answer.DeletedNoteID != 0 {
			e.T.Errorf("note_create of a body of quick actions alone answered %+v, want no deleted note", answer)
		}

		mr, _, err := e.Client().GL().MergeRequests.GetMergeRequest(f.project.ID, f.mr.IID, nil, gl.WithContext(e.Ctx))
		if err != nil {
			e.T.Fatalf("reading merge request %d back: %v", f.mr.IID, err)
		}
		if !slices.Contains(mr.Labels, label.Name) {
			e.T.Errorf("merge request %d carries labels %v, want %q the quick action added", f.mr.IID, mr.Labels, label.Name)
		}
		listed := harness.Do[mrnotes.ListOutput](s, actionMRReviewNoteList, f.params())
		if slices.Contains(noteBodies(listed.Notes), body) {
			e.T.Errorf("the merge request's notes hold the command's text %q, want no note kept for it", body)
		}
	})
}

// TestMRReviewNotes_Lifecycle_CreateListGetUpdateDelete writes a note on
// the fixture request on every surface, finds it in the listing, reads it
// back, changes its body, deletes it and checks the listing no longer holds
// it.
//
// Replaces: TestIndividual_MRNotes, TestMeta_MRNotes
func TestMRReviewNotes_Lifecycle_CreateListGetUpdateDelete(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) mergeRequestFixture {
		return newMergeRequestFixture(e, "mrnotes")
	}, func(e *harness.Env, surface harness.Surface, f mergeRequestFixture) {
		s := e.On(surface)
		params := f.params()
		body := "note from the " + string(surface) + " surface"

		created, said := harness.DoAnswer[mrnotes.Output](s, actionMRReviewNoteCreate, withParams(params, map[string]any{"body": body}))
		if created.ID == 0 || created.Body != body {
			e.T.Fatalf("note_create answered %+v, want the note %q with an ID", created, body)
		}
		// The card is the merge request note's own, not the issue note card
		// the registry used to render every shared note shape with (issue
		// 1291). Next steps are named in the dynamic surface's call form,
		// the canonical ID, which the other surfaces may spell their own way.
		assertMentions(e, "the merge request note card", said, "MR Note")
		if containsAny(said, "Issue Note") {
			e.T.Errorf("the merge request note card reads as an issue note: %s", firstLine(said))
		}
		if surface == harness.SurfaceDynamic {
			assertMentions(e, "the merge request note card's next steps", said, "mr_review.note_update", "mr_review.note_delete")
		}
		noteParams := withParams(params, map[string]any{"note_id": created.ID})

		listed := harness.Do[mrnotes.ListOutput](s, actionMRReviewNoteList, params)
		if !containsID(noteIDs(listed.Notes), created.ID) {
			e.T.Errorf("the request's notes do not hold %d: %v", created.ID, noteIDs(listed.Notes))
		}
		activity := harness.Do[mrnotes.ListOutput](s, actionMRReviewNoteList, withParams(params, map[string]any{"activity_filter": "only_activity"}))
		if containsID(noteIDs(activity.Notes), created.ID) {
			e.T.Errorf("the comment %d is listed among the request's activity alone: %v", created.ID, noteIDs(activity.Notes))
		}

		got := harness.Do[mrnotes.Output](s, actionMRReviewNoteGet, noteParams)
		if got.ID != created.ID || got.Body != body {
			e.T.Errorf("note_get answered %+v, want note %d with body %q", got, created.ID, body)
		}

		updated := harness.Do[mrnotes.Output](s, actionMRReviewNoteUpdate, withParams(noteParams, map[string]any{"body": body + " (edited)"}))
		if updated.ID != created.ID || updated.Body != body+" (edited)" {
			e.T.Errorf("note_update answered %+v, want note %d with the edited body", updated, created.ID)
		}

		harness.DoVoid(s, actionMRReviewNoteDelete, noteParams)
		remaining := harness.Do[mrnotes.ListOutput](s, actionMRReviewNoteList, params)
		if containsID(noteIDs(remaining.Notes), created.ID) {
			e.T.Errorf("note %d is still listed after its delete", created.ID)
		}
	})
}
