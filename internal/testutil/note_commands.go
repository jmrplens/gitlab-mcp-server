// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package testutil

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// NoteCommandsOnlyBody is GitLab's NoteCommands entity, the body it answers
// with 202 Accepted to a note create, a discussion create or reply, a commit
// comment or a note edit whose body held only quick actions that all applied
// (API::Helpers::NotesHelpers#process_note_creation_result). GitLab keeps no
// note then, so a handler that reads the answer as a note publishes one with
// ID 0, which is what [AssertNoteCommandsOnly] refuses.
const NoteCommandsOnlyBody = `{"commands_changes":{"add_label_ids":[1]},"summary":["Added ~bug label."]}`

// NoteCommandsOnlyHandler answers every write (any method but GET) with
// GitLab's commands-only 202 and [NoteCommandsOnlyBody], and a read with 404,
// so a handler under test that reads first is caught.
func NoteCommandsOnlyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.NotFound(w, r)
			return
		}
		RespondJSON(w, http.StatusAccepted, NoteCommandsOnlyBody)
	})
}

// AssertNoteCommandsOnly fails the test unless out, a write's output, and
// markdown, the card its formatter rendered, publish the answer
// [NoteCommandsOnlyBody] carries as what it is: the commands' changes and a
// commands-only status whose messages are GitLab's summary, no `id` key, no
// author, no body or comment text and no note times, and a card that says the body held only quick actions rather
// than one naming a note #0.
//
// deletedNoteID is the note an edit was given, which GitLab deletes when the
// new body held only quick actions: the output must name it as
// `deleted_note_id` and the card must say GitLab deleted it. A create or a
// reply passes 0, and its output must name no deleted note and its card
// must say GitLab kept none.
func AssertNoteCommandsOnly(tb testing.TB, out any, markdown string, deletedNoteID int64) {
	tb.Helper()
	reportNoteCommandsOnly(tb, out, markdown, deletedNoteID)
}

// noteOnlyKeys are the keys of a note, a thread note or a commit comment that
// only a kept note fills, and that a commands-only answer must leave out
// rather than publish empty: the body (`note` on a commit comment) and the
// note's times.
var noteOnlyKeys = []string{`"body":`, `"note":`, `"created_at":`, `"updated_at":`}

// reportNoteCommandsOnly is [AssertNoteCommandsOnly] behind the reporter
// seam, so its failure branches are testable.
func reportNoteCommandsOnly(r errorReporter, out any, markdown string, deletedNoteID int64) {
	published, err := json.Marshal(out)
	if err != nil {
		r.Errorf("json.Marshal(output) error = %v", err)
		return
	}
	got := string(published)
	if !strings.Contains(got, `"quick_actions_status":{"commands_only":true,"messages":["Added ~bug label."]}`) {
		r.Errorf("published %s, want the commands-only status carrying GitLab's summary", got)
	}
	if !strings.Contains(got, `"commands_changes":{"add_label_ids":[1]}`) || strings.Contains(got, `"author"`) {
		r.Errorf("published %s, want the commands' changes and no author", got)
	}
	if strings.Contains(got, `"id":`) {
		r.Errorf("published %s, want no id: GitLab kept no note or thread to name", got)
	}
	for _, key := range noteOnlyKeys {
		if strings.Contains(got, key) {
			r.Errorf("published %s, want no %s key: an empty one reads as a note or comment GitLab kept", got, key)
		}
	}
	if !strings.Contains(markdown, "quick actions only") || !strings.Contains(markdown, "Added ~bug label.") || strings.Contains(markdown, "#0") {
		r.Errorf("markdown = %q, want the quick actions card and no note #0", markdown)
	}
	if deletedNoteID == 0 {
		if strings.Contains(got, `"deleted_note_id"`) || !strings.Contains(markdown, "kept no note") {
			r.Errorf("published %s with markdown %q, want no deleted note and a card saying GitLab kept none", got, markdown)
		}
		return
	}
	if !strings.Contains(got, fmt.Sprintf(`"deleted_note_id":%d`, deletedNoteID)) || !strings.Contains(markdown, fmt.Sprintf("deleted note %d", deletedNoteID)) {
		r.Errorf("published %s with markdown %q, want note %d named as the note GitLab deleted", got, markdown, deletedNoteID)
	}
}
