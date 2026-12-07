// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package testutil

import (
	"encoding/json"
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
// commands-only status whose messages are GitLab's summary, no author, and a
// card that says the body held only quick actions rather than one naming a
// note #0.
func AssertNoteCommandsOnly(tb testing.TB, out any, markdown string) {
	tb.Helper()
	reportNoteCommandsOnly(tb, out, markdown)
}

// reportNoteCommandsOnly is [AssertNoteCommandsOnly] behind the reporter
// seam, so its failure branches are testable.
func reportNoteCommandsOnly(r errorReporter, out any, markdown string) {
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
	if !strings.Contains(markdown, "quick actions only") || !strings.Contains(markdown, "Added ~bug label.") || strings.Contains(markdown, "#0") {
		r.Errorf("markdown = %q, want the quick actions card and no note #0", markdown)
	}
}
