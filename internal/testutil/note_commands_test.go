// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package testutil

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestNoteCommandsOnlyHandler_AnswersWritesWith202AndReadsWith404 verifies
// the mock: a write gets GitLab's commands-only answer and a read is not
// found, so a handler that reads the note back fails rather than passes.
func TestNoteCommandsOnlyHandler_AnswersWritesWith202AndReadsWith404(t *testing.T) {
	cases := []struct {
		method   string
		wantCode int
		wantBody string
	}{
		{method: http.MethodPost, wantCode: http.StatusAccepted, wantBody: NoteCommandsOnlyBody},
		{method: http.MethodPut, wantCode: http.StatusAccepted, wantBody: NoteCommandsOnlyBody},
		{method: http.MethodGet, wantCode: http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.method, func(t *testing.T) {
			rec := httptest.NewRecorder()
			NoteCommandsOnlyHandler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tc.method, "/api/v4/projects/1/issues/1/notes", http.NoBody))
			body, err := io.ReadAll(rec.Result().Body)
			if err != nil {
				t.Fatalf("io.ReadAll() error = %v", err)
			}
			if rec.Code != tc.wantCode || (tc.wantBody != "" && string(body) != tc.wantBody) {
				t.Errorf("answer = %d %q, want %d %q", rec.Code, body, tc.wantCode, tc.wantBody)
			}
		})
	}
}

// commandsOnlyOutput stands for a write's output as a handler publishes the
// commands-only answer.
type commandsOnlyOutput struct {
	ID                 int64          `json:"id"`
	CommandsChanges    map[string]any `json:"commands_changes,omitempty"`
	QuickActionsStatus *struct {
		CommandsOnly bool     `json:"commands_only"`
		Messages     []string `json:"messages,omitempty"`
	} `json:"quick_actions_status,omitempty"`
	Author *struct {
		Username string `json:"username"`
	} `json:"author,omitempty"`
}

// commandsOnly is the output a handler publishes for [NoteCommandsOnlyBody].
func commandsOnly() commandsOnlyOutput {
	out := commandsOnlyOutput{CommandsChanges: map[string]any{"add_label_ids": []int{1}}}
	out.QuickActionsStatus = &struct {
		CommandsOnly bool     `json:"commands_only"`
		Messages     []string `json:"messages,omitempty"`
	}{CommandsOnly: true, Messages: []string{"Added ~bug label."}}
	return out
}

// commandsOnlyCard is a card that says the body held only quick actions.
const commandsOnlyCard = "## Issue Note: quick actions only\n- **Applied**: Added ~bug label.\n"

// TestAssertNoteCommandsOnly_PassesTheAnswerAndRefusesANote verifies the
// assertion every note package holds its writes to: the commands-only output
// with its card passes, and each way of reading the answer as a note (no
// status, an author, a card naming note #0) and an output that does not
// marshal are each reported.
func TestAssertNoteCommandsOnly_PassesTheAnswerAndRefusesANote(t *testing.T) {
	AssertNoteCommandsOnly(t, commandsOnly(), commandsOnlyCard)

	withAuthor := commandsOnly()
	withAuthor.Author = &struct {
		Username string `json:"username"`
	}{Username: "alice"}
	cases := []struct {
		name     string
		out      any
		markdown string
	}{
		{name: "no status", out: commandsOnlyOutput{}, markdown: commandsOnlyCard},
		{name: "an author", out: withAuthor, markdown: commandsOnlyCard},
		{name: "a note card", out: commandsOnly(), markdown: "## Issue Note #0\n"},
		{name: "an output that does not marshal", out: make(chan int), markdown: commandsOnlyCard},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &errorfRecorder{}
			reportNoteCommandsOnly(rec, tc.out, tc.markdown)
			if len(rec.messages) == 0 {
				t.Error("reportNoteCommandsOnly() reported nothing, want a failure")
			}
		})
	}
}
