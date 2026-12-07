// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// groupwiki_notes_test.go covers the comments on a group wiki page and the
// upload of an attachment to a group wiki: a comment is added to a fresh
// page, found in the listing, read, edited and deleted, and an attachment
// is uploaded and answered with its Markdown link, once per surface.

package ee

import (
	"encoding/base64"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupwikis"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestGroupWikiNotes_Lifecycle_CreateListGetUpdateDeleteAndAttach walks the
// lifecycle of a comment on a group wiki page and uploads an attachment, on
// every surface in a group of its own.
func TestGroupWikiNotes_Lifecycle_CreateListGetUpdateDeleteAndAttach(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("wikinotes"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		params := map[string]any{"group_id": group.IDParam()}

		created := harness.Do[groupwikis.Output](s, actionGroupWikiCreate, withParams(params, map[string]any{
			"title": e.Name("page"), "content": wikiInitialContent,
		}))
		page := harness.Do[groupwikis.Output](s, actionGroupWikiGet, withParams(params, map[string]any{"slug": created.Slug}))
		if page.WikiPageMetaID == 0 {
			e.T.Fatalf("wiki_get answered %+v, want the page's wiki_page_meta_id", page)
		}
		onPage := withParams(params, map[string]any{"wiki_page_meta_id": page.WikiPageMetaID})

		note := harness.Do[groupwikis.NoteOutput](s, actionGroupWikiNoteCreate, withParams(onPage, map[string]any{"body": "first comment"}))
		if note.ID == 0 || note.Body != "first comment" {
			e.T.Fatalf("%s answered %+v, want the comment", actionGroupWikiNoteCreate, note)
		}
		named := withParams(onPage, map[string]any{"note_id": note.ID})

		listed := harness.Do[groupwikis.NoteListOutput](s, actionGroupWikiNoteList, onPage)
		if !slices.ContainsFunc(listed.Notes, func(n groupwikis.NoteOutput) bool { return n.ID == note.ID }) {
			e.T.Errorf("the page's comments do not hold note %d", note.ID)
		}
		if got := harness.Do[groupwikis.NoteOutput](s, actionGroupWikiNoteGet, named); got.ID != note.ID {
			e.T.Errorf("%s answered %+v, want note %d", actionGroupWikiNoteGet, got, note.ID)
		}
		if edited := harness.Do[groupwikis.NoteOutput](s, actionGroupWikiNoteUpdate, withParams(named, map[string]any{"body": "edited comment"})); edited.Body != "edited comment" {
			e.T.Errorf("%s answered %+v, want the edited body", actionGroupWikiNoteUpdate, edited)
		}
		harness.DoVoid(s, actionGroupWikiNoteDelete, named)
		after := harness.Do[groupwikis.NoteListOutput](s, actionGroupWikiNoteList, withParams(onPage, map[string]any{"activity_filter": "only_comments"}))
		if slices.ContainsFunc(after.Notes, func(n groupwikis.NoteOutput) bool { return n.ID == note.ID }) {
			e.T.Errorf("the page's comments still hold note %d after its delete", note.ID)
		}

		attached := harness.Do[groupwikis.AttachmentOutput](s, actionGroupWikiUploadAttachment, withParams(params, map[string]any{
			"filename": "notes.txt", "content_base64": base64.StdEncoding.EncodeToString([]byte("attached")),
		}))
		if attached.FileName != "notes.txt" || !strings.Contains(attached.Markdown, "notes.txt") {
			e.T.Errorf("%s answered %+v, want the attachment and its Markdown link", actionGroupWikiUploadAttachment, attached)
		}
	})
}
