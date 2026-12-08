// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"errors"
	"net/http"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// TestNoteReaders_EachAnswer_IsReadAsItsRequestIsAnswered verifies the three
// readers on the answers each is for: a read takes the note's extra and
// returns a failed call's error as it is, a write publishes the
// commands-only 202 and reads a 202 client-go could not decode as that
// answer unread, and an edit does both naming the note GitLab deleted.
func TestNoteReaders_EachAnswer_IsReadAsItsRequestIsAnswered(t *testing.T) {
	accepted := answeredWith(http.StatusAccepted)
	commandsOnly := gitlabclient.CapturedBody([]byte(commandsOnlyBody))
	cause := errors.New("decode the answer")
	tests := []struct {
		name           string
		read           NoteReader
		wantDeleted    int64
		wantUnreadable bool
	}{
		{name: "a read", read: ReadNote},
		{name: "a write", read: WriteNote, wantUnreadable: true},
		{name: "an edit", read: EditNote(9), wantDeleted: 9, wantUnreadable: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			extra, err := tc.read.Extra(answeredWith(http.StatusOK), gitlabclient.CapturedBody([]byte(`{"id":1,"imported":true}`)))
			if err != nil || !extra.Imported || extra.QuickActions != nil {
				t.Errorf("Extra(200 note) = %+v, %v; want the note's extra and no commands", extra, err)
			}
			if extra, err = tc.read.Extra(accepted, commandsOnly); err != nil {
				t.Fatalf("Extra(202) error = %v", err)
			}
			if wantCommands := tc.wantUnreadable; (extra.QuickActions != nil) != wantCommands || extra.DeletedNoteID != tc.wantDeleted {
				t.Errorf("Extra(202) = %+v, want commands %t and deleted note %d", extra, wantCommands, tc.wantDeleted)
			}
			failed := tc.read.Failed(accepted, cause)
			if !errors.Is(failed, cause) || errors.Is(failed, ErrCommandsOnlyAnswerUnreadable) != tc.wantUnreadable {
				t.Errorf("Failed(202) = %v, want the cause and unreadable %t", failed, tc.wantUnreadable)
			}
			if unread, ok := errors.AsType[*commandsOnlyUnreadableError](failed); ok && unread.deletedNoteID != tc.wantDeleted {
				t.Errorf("Failed(202) names deleted note %d, want %d", unread.deletedNoteID, tc.wantDeleted)
			}
			if failed = tc.read.Failed(answeredWith(http.StatusNotFound), cause); !errors.Is(failed, cause) || errors.Is(failed, ErrCommandsOnlyAnswerUnreadable) {
				t.Errorf("Failed(404) = %v, want the cause as it is", failed)
			}
		})
	}
}
