// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// NoteReader reads the answer to a request of a handler's own for one note,
// for a route client-go has no method for: Extra reads what the captured
// answer adds to client-go's decode, given the response it came with, and
// Failed is what the request returns when client-go's call failed on that
// response, given its error.
type NoteReader struct {
	Extra  func(*gl.Response, *gitlabclient.ResponseCapture) (NoteExtra, error)
	Failed func(*gl.Response, error) error
}

// ReadNote is the [NoteReader] of a read and of a resolve, which GitLab
// answers with the note alone: only a write of a body can be answered with
// the commands-only 202, so neither reads one, and a failed one is
// client-go's error as it is.
var ReadNote = NoteReader{
	Extra: func(_ *gl.Response, captured *gitlabclient.ResponseCapture) (NoteExtra, error) {
		return CapturedNote(captured)
	},
	Failed: func(_ *gl.Response, err error) error { return err },
}

// WriteNote is the [NoteReader] of a create or a reply, which GitLab answers
// with its commands-only 202 rather than a note when the body held only
// quick actions ([CapturedNoteWrite]); a 202 client-go could not decode is
// that answer unread ([CommandsOnlyDecodeError]).
var WriteNote = NoteReader{Extra: CapturedNoteWrite, Failed: CommandsOnlyDecodeError}

// EditNote is the [NoteReader] of an edit of the note noteID, which GitLab
// deletes when the new body held only quick actions, answering with the
// commands-only 202 that [CapturedNoteEdit] names it in, and that
// [CommandsOnlyEditDecodeError] names it in when client-go could not decode
// it.
func EditNote(noteID int64) NoteReader {
	return NoteReader{
		Extra: func(resp *gl.Response, captured *gitlabclient.ResponseCapture) (NoteExtra, error) {
			return CapturedNoteEdit(resp, captured, noteID)
		},
		Failed: func(resp *gl.Response, err error) error {
			return CommandsOnlyEditDecodeError(resp, err, noteID)
		},
	}
}
