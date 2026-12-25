// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// mrreview_draftnotes_test.go covers the review group's draft notes on a
// merge request: create, list, read and update one, delete a second, and
// the two ways a draft becomes a note, one at a time and all at once. Every
// surface works on one shared request: drafts belong to their author, and
// each surface publishes its own before the next starts.

package common

import (
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrdraftnotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrnotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// draftNoteIDs lists the IDs of a draft note listing.
func draftNoteIDs(drafts []mrdraftnotes.Output) []int64 {
	ids := make([]int64, 0, len(drafts))
	for _, draft := range drafts {
		ids = append(ids, draft.ID)
	}
	return ids
}

// TestMRReviewDraftNotes_Lifecycle_CreateUpdateDeletePublish writes a
// draft on the fixture request on every surface, finds it in the draft
// listing, reads it back, changes its text, writes a second draft and
// deletes it, then publishes the first one by itself and reads that it left
// the drafts and became a note. A third draft is then published through
// publish-all with a summary note, and the same two reads confirm it, the
// summary among the request's notes.
//
// Replaces: TestIndividual_MRDraftNotes, TestMeta_MRDraftNotes, TestMeta_DraftNotePublish
func TestMRReviewDraftNotes_Lifecycle_CreateUpdateDeletePublish(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) mergeRequestFixture {
		return newMergeRequestFixture(e, "mrdrafts")
	}, func(e *harness.Env, surface harness.Surface, f mergeRequestFixture) {
		s := e.On(surface)
		params := f.params()
		text := "draft from the " + string(surface) + " surface"

		created := harness.Do[mrdraftnotes.Output](s, actionMRReviewDraftNoteCreate, withParams(params, map[string]any{"note": text}))
		if created.ID == 0 || created.Note != text {
			e.T.Fatalf("draft_note_create answered %+v, want the draft %q with an ID", created, text)
		}
		draftParams := withParams(params, map[string]any{"note_id": created.ID})

		listed := harness.Do[mrdraftnotes.ListOutput](s, actionMRReviewDraftNoteList, params)
		if !containsID(draftNoteIDs(listed.DraftNotes), created.ID) {
			e.T.Errorf("the request's drafts do not hold %d: %v", created.ID, draftNoteIDs(listed.DraftNotes))
		}

		got := harness.Do[mrdraftnotes.Output](s, actionMRReviewDraftNoteGet, draftParams)
		if got.ID != created.ID || got.Note != text {
			e.T.Errorf("draft_note_get answered %+v, want draft %d reading %q", got, created.ID, text)
		}

		updated := harness.Do[mrdraftnotes.Output](s, actionMRReviewDraftNoteUpdate, withParams(draftParams, map[string]any{"note": text + " (edited)"}))
		if updated.ID != created.ID || updated.Note != text+" (edited)" {
			e.T.Errorf("draft_note_update answered %+v, want draft %d with the edited text", updated, created.ID)
		}

		doomed := harness.Do[mrdraftnotes.Output](s, actionMRReviewDraftNoteCreate, withParams(params, map[string]any{"note": text + " (to delete)"}))
		if doomed.ID == 0 {
			e.T.Fatalf("draft_note_create answered %+v, want a second draft with an ID", doomed)
		}
		harness.DoVoid(s, actionMRReviewDraftNoteDelete, withParams(params, map[string]any{"note_id": doomed.ID}))
		afterDelete := harness.Do[mrdraftnotes.ListOutput](s, actionMRReviewDraftNoteList, params)
		if containsID(draftNoteIDs(afterDelete.DraftNotes), doomed.ID) {
			e.T.Errorf("draft %d is still listed after its delete", doomed.ID)
		}

		harness.DoVoid(s, actionMRReviewDraftNotePublish, draftParams)
		assertDraftPublished(e, s, params, created.ID, text+" (edited)")

		bulk := harness.Do[mrdraftnotes.Output](s, actionMRReviewDraftNoteCreate, withParams(params, map[string]any{"note": text + " (published in bulk)"}))
		if bulk.ID == 0 {
			e.T.Fatalf("draft_note_create answered %+v, want a third draft with an ID", bulk)
		}
		// The bulk publish finishes the review in the same call: the summary
		// note is posted beside the published draft.
		summary := text + " (review summary)"
		harness.DoVoid(s, actionMRReviewDraftNotePublishAll, withParams(params, map[string]any{"note": summary}))
		assertDraftPublished(e, s, params, bulk.ID, text+" (published in bulk)")
		notes := harness.Do[mrnotes.ListOutput](s, actionMRReviewNoteList, params)
		if !slices.Contains(noteBodies(notes.Notes), summary) {
			e.T.Errorf("no note reads the review summary %q after draft_note_publish_all: %v", summary, noteBodies(notes.Notes))
		}
	})
}

// TestMRReviewDraftNotes_PublishAll_PublishesOnlyTheNamedDrafts writes two
// drafts on every surface and publishes one of them through ids: it becomes a
// note, and the other is still a draft. GitLab reads ids from 19.7 and
// publishes every draft before it.
func TestMRReviewDraftNotes_PublishAll_PublishesOnlyTheNamedDrafts(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.GitLabAtLeast(19, 7)))

	harness.SurfacesWith(e, func(e *harness.Env) mergeRequestFixture {
		return newMergeRequestFixture(e, "mrdraftids")
	}, func(e *harness.Env, surface harness.Surface, f mergeRequestFixture) {
		s := e.On(surface)
		params := f.params()
		text := "one of two drafts from the " + string(surface) + " surface"

		named := harness.Do[mrdraftnotes.Output](s, actionMRReviewDraftNoteCreate, withParams(params, map[string]any{"note": text}))
		kept := harness.Do[mrdraftnotes.Output](s, actionMRReviewDraftNoteCreate, withParams(params, map[string]any{"note": text + " (kept)"}))

		harness.DoVoid(s, actionMRReviewDraftNotePublishAll, withParams(params, map[string]any{"ids": []int64{named.ID}}))
		assertDraftPublished(e, s, params, named.ID, text)
		drafts := harness.Do[mrdraftnotes.ListOutput](s, actionMRReviewDraftNoteList, params)
		if !containsID(draftNoteIDs(drafts.DraftNotes), kept.ID) {
			e.T.Errorf("draft %d left the drafts after a publish that named %d alone: %v", kept.ID, named.ID, draftNoteIDs(drafts.DraftNotes))
		}
	})
}

// assertDraftPublished checks the two halves of a publish: the draft left
// the draft listing, and a note with its text is on the request.
func assertDraftPublished(e *harness.Env, s *harness.Session, params map[string]any, draftID int64, text string) {
	e.T.Helper()

	drafts := harness.Do[mrdraftnotes.ListOutput](s, actionMRReviewDraftNoteList, params)
	if containsID(draftNoteIDs(drafts.DraftNotes), draftID) {
		e.T.Errorf("draft %d is still listed after its publish", draftID)
	}
	notes := harness.Do[mrnotes.ListOutput](s, actionMRReviewNoteList, params)
	if !slices.Contains(noteBodies(notes.Notes), text) {
		e.T.Errorf("no note reads %q after the publish of draft %d: %v", text, draftID, noteBodies(notes.Notes))
	}
}
