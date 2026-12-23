// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package testutil

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestNoteCommandsOnlyHandler_AnswersWritesWith202AndReadsWith404 verifies
// the mocks: a write gets GitLab's commands-only answer, or the body
// [NoteAcceptedHandler] was given, empty included, with 202, and a read is
// not found, so a handler that reads the note back fails rather than passes.
func TestNoteCommandsOnlyHandler_AnswersWritesWith202AndReadsWith404(t *testing.T) {
	cases := []struct {
		name     string
		handler  http.Handler
		method   string
		wantCode int
		wantBody string
	}{
		{name: "POST", handler: NoteCommandsOnlyHandler(), method: http.MethodPost, wantCode: http.StatusAccepted, wantBody: NoteCommandsOnlyBody},
		{name: "PUT", handler: NoteCommandsOnlyHandler(), method: http.MethodPut, wantCode: http.StatusAccepted, wantBody: NoteCommandsOnlyBody},
		{name: "GET", handler: NoteCommandsOnlyHandler(), method: http.MethodGet, wantCode: http.StatusNotFound, wantBody: "404 page not found\n"},
		{name: "POST empty", handler: NoteAcceptedHandler(""), method: http.MethodPost, wantCode: http.StatusAccepted, wantBody: ""},
		{name: "PUT not JSON", handler: NoteAcceptedHandler("accepted"), method: http.MethodPut, wantCode: http.StatusAccepted, wantBody: "accepted"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tc.method, "/api/v4/projects/1/issues/1/notes", http.NoBody))
			body, err := io.ReadAll(rec.Result().Body)
			if err != nil {
				t.Fatalf("io.ReadAll() error = %v", err)
			}
			if rec.Code != tc.wantCode || string(body) != tc.wantBody {
				t.Errorf("answer = %d %q, want %d %q", rec.Code, body, tc.wantCode, tc.wantBody)
			}
		})
	}
}

// commandsOnlyCard is a card that says the body held only quick actions and
// GitLab kept no note.
const commandsOnlyCard = "## Issue Note: quick actions only\n> The body held only quick actions, so GitLab ran them and kept no note.\n- **Applied**: Added ~bug label.\n"

// editedCard is the card of an edit of note 100 that says GitLab deleted it.
const editedCard = "## Issue Note #100 deleted: quick actions only\n> The new body held only quick actions, so GitLab ran them and deleted note 100, the note this edit was given.\n- **Applied**: Added ~bug label.\n"

// published stands for a write's output by the document it marshals to.
func published(document string) json.RawMessage {
	return json.RawMessage(document)
}

// TestAssertNoteCommandsOnly_PassesTheAnswerAndRefusesANote verifies the
// assertion every note package holds its writes to: each shape's exact
// commands-only document passes with its card, members in any order, and
// every other document is reported, a published id, author, body, comment or
// note time, a flag set or added, a deleted note on a create or missing on
// an edit, as is a card naming note #0 or the wrong kind of write, and an
// output that does not marshal.
func TestAssertNoteCommandsOnly_PassesTheAnswerAndRefusesANote(t *testing.T) {
	passing := []struct {
		name     string
		document string
		markdown string
		deleted  int64
	}{
		{name: "note", document: `{"system":false,"internal":false,"confidential":false,"imported":false,` + commandsOnlyFields + `}`, markdown: commandsOnlyCard},
		{name: "note edit", document: `{"system":false,"internal":false,"confidential":false,"imported":false,` + commandsOnlyFields + `,"deleted_note_id":100}`, markdown: editedCard, deleted: 100},
		{name: "thread note", document: `{"resolved":false,"resolvable":false,"system":false,"internal":false,"confidential":false,"imported":false,` + commandsOnlyFields + `}`, markdown: commandsOnlyCard},
		{name: "thread note edit", document: `{"deleted_note_id":100,"resolved":false,"resolvable":false,"system":false,"internal":false,"confidential":false,"imported":false,` + commandsOnlyFields + `}`, markdown: editedCard, deleted: 100},
		{name: "thread", document: `{"individual_note":false,"resolvable":false,"notes":[],` + commandsOnlyFields + `}`, markdown: commandsOnlyCard},
		{name: "commit comment", document: `{` + commandsOnlyFields + `}`, markdown: commandsOnlyCard},
	}
	for _, tc := range passing {
		t.Run("passes "+tc.name, func(t *testing.T) {
			AssertNoteCommandsOnly(t, published(tc.document), tc.markdown, tc.deleted)
		})
	}

	note := `"system":false,"internal":false,"confidential":false,"imported":false,` + commandsOnlyFields
	refused := []struct {
		name     string
		out      any
		markdown string
		deleted  int64
	}{
		{name: "no status", out: published(`{"system":false,"internal":false,"confidential":false,"imported":false}`), markdown: commandsOnlyCard},
		{name: "an author", out: published(`{` + note + `,"author":{"username":"alice"}}`), markdown: commandsOnlyCard},
		{name: "a published id", out: published(`{"id":0,` + note + `}`), markdown: commandsOnlyCard},
		{name: "an empty body", out: published(`{"body":"",` + note + `}`), markdown: commandsOnlyCard},
		{name: "an empty commit comment", out: published(`{"note":"",` + commandsOnlyFields + `}`), markdown: commandsOnlyCard},
		{name: "empty note times", out: published(`{"created_at":"","updated_at":"",` + note + `}`), markdown: commandsOnlyCard},
		{name: "a flag set", out: published(`{"system":false,"internal":true,"confidential":false,"imported":false,` + commandsOnlyFields + `}`), markdown: commandsOnlyCard},
		{name: "a next step", out: published(`{"next_steps":["read the issue"],` + note + `}`), markdown: commandsOnlyCard},
		{name: "a note card", out: published(`{` + note + `}`), markdown: "## Issue Note #0\n"},
		{name: "a card that leaves out what the commands did", out: published(`{` + note + `}`), markdown: strings.ReplaceAll(commandsOnlyCard, "Added ~bug label.", "")},
		{name: "a card that names note #0 beside what the commands did", out: published(`{` + note + `}`), markdown: commandsOnlyCard + "\nNote #0\n"},
		{name: "a create naming a deleted note", out: published(`{` + note + `,"deleted_note_id":100}`), markdown: commandsOnlyCard},
		{name: "a create card that does not say no note was kept", out: published(`{` + note + `}`), markdown: editedCard},
		{name: "an edit that names no deleted note", out: published(`{` + note + `}`), markdown: editedCard, deleted: 100},
		{name: "an edit of a commit comment", out: published(`{` + commandsOnlyFields + `,"deleted_note_id":100}`), markdown: editedCard, deleted: 100},
		{name: "an edit card that says no note was kept", out: published(`{` + note + `,"deleted_note_id":100}`), markdown: commandsOnlyCard, deleted: 100},
		{name: "an output that does not marshal", out: make(chan int), markdown: commandsOnlyCard},
	}
	for _, tc := range refused {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			rec := &errorfRecorder{}
			reportNoteCommandsOnly(rec, tc.out, tc.markdown, tc.deleted)
			if len(rec.messages) == 0 {
				t.Error("reportNoteCommandsOnly() reported nothing, want a failure")
			}
		})
	}
}

// createUnreadable and editUnreadable are the error texts a create and an
// edit of note 100 return, wrapped once, for a 202 the server could not read.
const (
	createUnreadable = "issueNoteCreate: GitLab accepted the note (HTTP 202), which it does only after running every quick action the body held and keeping no note, but its answer could not be read. Do not send the note again, which would run its quick actions again; read the item the note was written on to see what they changed: EOF"
	editUnreadable   = "issueNoteUpdate: GitLab accepted the edit of note 100 (HTTP 202), which it does only after running every quick action the new body held and deleting that note, but its answer could not be read. Note 100 no longer exists, so no note action can read, edit or delete it. Do not send the edit again, which would run its quick actions again; read the item the note was written on to see what they changed: EOF"
)

// TestAssertCommandsOnlyUnreadable_PassesTheRanErrorAndRefusesAFailedWrite
// verifies the assertion the handlers' unreadable-202 cases use: a create's
// and an edit's error saying the write ran pass, and no error, an error that
// reads as a failed write, one wrapped twice, one carrying a suggestion, a
// create naming a gone note and an edit that names none are each reported.
func TestAssertCommandsOnlyUnreadable_PassesTheRanErrorAndRefusesAFailedWrite(t *testing.T) {
	AssertCommandsOnlyUnreadable(t, errors.New(createUnreadable), 0)
	AssertCommandsOnlyUnreadable(t, errors.New(editUnreadable), 100)

	cases := []struct {
		name    string
		err     error
		deleted int64
	}{
		{name: "no error", err: nil},
		{name: "a failed write", err: errors.New("issueNoteCreate: unexpected error: EOF")},
		{name: "wrapped twice", err: errors.New(createUnreadable + ": " + createUnreadable)},
		{name: "a suggestion", err: errors.New(createUnreadable + ". Suggestion: verify project_id")},
		{name: "a create naming a gone note", err: errors.New(editUnreadable)},
		{name: "an edit naming no gone note", err: errors.New(createUnreadable), deleted: 100},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &errorfRecorder{}
			reportCommandsOnlyUnreadable(rec, tc.err, tc.deleted)
			if len(rec.messages) == 0 {
				t.Error("reportCommandsOnlyUnreadable() reported nothing, want a failure")
			}
		})
	}
}
