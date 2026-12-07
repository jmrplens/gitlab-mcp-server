// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package testutil

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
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

// UnreadableCommandsOnlyBodies are 202 bodies client-go cannot decode as the
// write's object, by name: an empty body, which decodes to io.EOF, and one
// that is not JSON, as an intermediary between the server and GitLab might
// send. The SDK call itself fails on either, before any capture reader runs,
// so a handler has to tell the 202 apart in the call's error branch
// ([AssertCommandsOnlyUnreadable]).
var UnreadableCommandsOnlyBodies = map[string]string{
	"an empty body":     "",
	"a body not JSON":   "accepted",
	"a mistyped object": `{"id":"one"}`,
}

// NoteCommandsOnlyHandler answers every write (any method but GET) with
// GitLab's commands-only 202 and [NoteCommandsOnlyBody], and a read with 404,
// so a handler under test that reads first is caught.
func NoteCommandsOnlyHandler() http.Handler {
	return NoteAcceptedHandler(NoteCommandsOnlyBody)
}

// NoteAcceptedHandler answers every write (any method but GET) with 202 and
// body as it is, and a read with 404. [NoteCommandsOnlyHandler] is it with
// GitLab's own entity; a body of [UnreadableCommandsOnlyBodies] is the 202
// the server cannot read.
func NoteAcceptedHandler(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.NotFound(w, r)
			return
		}
		RespondJSON(w, http.StatusAccepted, body)
	})
}

// AssertNoteCommandsOnly fails the test unless out, a write's output, and
// markdown, the card its formatter rendered, publish the answer
// [NoteCommandsOnlyBody] carries as what it is. The output must marshal to
// exactly one of the commands-only documents (see commandsOnlyDocuments):
// the commands' changes and a commands-only status whose messages are
// GitLab's summary, with no `id`, author, body, comment text or note time,
// and nothing beside them but the shape's flags. The card must say the body
// held only quick actions rather than name a note #0.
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

// commandsOnlyFields are the members every commands-only document carries
// for [NoteCommandsOnlyBody]: the commands' changes and their status.
const commandsOnlyFields = `"commands_changes":{"add_label_ids":[1]},"quick_actions_status":{"commands_only":true,"messages":["Added ~bug label."]}`

// commandsOnlyDocuments are the whole documents a write publishes for
// [NoteCommandsOnlyBody], one per output shape. A note (NoteOutput) and a
// thread note (DiscussionThreadNoteOutput) keep the flags their shapes always
// publish, each false, which is what the documentation shows; an edit adds
// `deleted_note_id`. A thread create keeps its two flags and an empty
// `notes`, and a commit comment publishes the two members alone. Neither of
// those two is ever an edit.
func commandsOnlyDocuments(deletedNoteID int64) []string {
	deleted := ""
	if deletedNoteID != 0 {
		deleted = fmt.Sprintf(`,"deleted_note_id":%d`, deletedNoteID)
	}
	docs := []string{
		`{"system":false,"internal":false,"confidential":false,"imported":false,` + commandsOnlyFields + deleted + `}`,
		`{"resolved":false,"resolvable":false,"system":false,"internal":false,"confidential":false,"imported":false,` + commandsOnlyFields + deleted + `}`,
	}
	if deletedNoteID == 0 {
		docs = append(docs,
			`{"individual_note":false,"resolvable":false,"notes":[],`+commandsOnlyFields+`}`,
			`{`+commandsOnlyFields+`}`,
		)
	}
	return docs
}

// decodedJSON is document decoded into the values encoding/json gives any,
// so two documents compare by content rather than by member order. Both
// sides are JSON already, a marshaled output or a constant, so an error
// cannot happen and would leave nil, which matches no document.
func decodedJSON(document []byte) any {
	var v any
	_ = json.Unmarshal(document, &v)
	return v
}

// reportNoteCommandsOnly is [AssertNoteCommandsOnly] behind the reporter
// seam, so its failure branches are testable.
func reportNoteCommandsOnly(r errorReporter, out any, markdown string, deletedNoteID int64) {
	published, err := json.Marshal(out)
	if err != nil {
		r.Errorf("json.Marshal(output) error = %v", err)
		return
	}
	got := decodedJSON(published)
	matched := false
	for _, doc := range commandsOnlyDocuments(deletedNoteID) {
		if reflect.DeepEqual(got, decodedJSON([]byte(doc))) {
			matched = true
			break
		}
	}
	if !matched {
		r.Errorf("published %s, want exactly one of the commands-only documents %s", published, strings.Join(commandsOnlyDocuments(deletedNoteID), " | "))
	}
	if !strings.Contains(markdown, "quick actions only") || !strings.Contains(markdown, "Added ~bug label.") || strings.Contains(markdown, "#0") {
		r.Errorf("markdown = %q, want the quick actions card and no note #0", markdown)
	}
	if deletedNoteID == 0 {
		if !strings.Contains(markdown, "kept no note") {
			r.Errorf("markdown = %q, want a card saying GitLab kept no note", markdown)
		}
		return
	}
	if !strings.Contains(markdown, fmt.Sprintf("deleted note %d", deletedNoteID)) {
		r.Errorf("markdown = %q, want note %d named as the note GitLab deleted", markdown, deletedNoteID)
	}
}

// commandsOnlyUnreadableText is what every error for an unreadable
// commands-only 202 says, create or edit: that the write ran and must not be
// sent again.
const commandsOnlyUnreadableText = "again, which would run its quick actions again"

// AssertCommandsOnlyUnreadable fails the test unless err, a write's error
// for a 202 it could not read, says the write ran and must not be sent
// again, says it once (the error is wrapped under the write's operation a
// single time), and carries no suggestion, since a handler's hint is about a
// refused write. deletedNoteID is the note an edit was given, which the
// error must name as no longer existing; a create or a reply passes 0.
func AssertCommandsOnlyUnreadable(tb testing.TB, err error, deletedNoteID int64) {
	tb.Helper()
	reportCommandsOnlyUnreadable(tb, err, deletedNoteID)
}

// reportCommandsOnlyUnreadable is [AssertCommandsOnlyUnreadable] behind the
// reporter seam, so its failure branches are testable.
func reportCommandsOnlyUnreadable(r errorReporter, err error, deletedNoteID int64) {
	if err == nil {
		r.Errorf("error = nil, want one saying the 202 GitLab answered could not be read")
		return
	}
	msg := err.Error()
	if strings.Count(msg, commandsOnlyUnreadableText) != 1 || strings.Contains(msg, "Suggestion:") {
		r.Errorf("error = %q, want the write said once to have run and not to be sent again, and no suggestion", msg)
	}
	if deletedNoteID == 0 {
		if strings.Contains(msg, "no longer exists") {
			r.Errorf("error = %q, want no note named as gone: a create or a reply deletes none", msg)
		}
		return
	}
	if !strings.Contains(msg, fmt.Sprintf("Note %d no longer exists", deletedNoteID)) {
		r.Errorf("error = %q, want note %d named as the note GitLab deleted", msg, deletedNoteID)
	}
}
