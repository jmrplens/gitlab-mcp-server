// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// CapturedNote reads, from the captured answer of a call that returned one
// note, what GitLab sends that client-go's Note does not model.
func CapturedNote(capture *gitlabclient.ResponseCapture) (NoteExtra, error) {
	return capturedOne[NoteExtra](capture)
}

// noteCommands is GitLab's NoteCommands entity, what a note create, a
// discussion create or reply, a commit comment or a note edit answers with
// 202 Accepted when its body held only quick actions and every one of them
// applied (API::Helpers::NotesHelpers#process_note_creation_result). GitLab
// keeps no note then, and an edit deletes the note it was given, so client-go
// decodes the answer into a zero note or discussion. `summary` is the quick
// actions status's messages, which is why it is published as those.
//
// GitLab runs quick actions on notes of an issue, a merge request, a commit,
// a work item and an epic only (Notes::QuickActionsService), so the snippet,
// wiki page and vulnerability note writes never receive this answer and read
// their notes with [CapturedNote].
type noteCommands struct {
	CommandsChanges map[string]any
	Summary         []string
}

// noteCommandsEntity decodes the NoteCommands entity with each of its two
// keys told apart from its absence. GitLab always sends both, the changes as
// an object (`commands_changes || {}`) and the summary as the status's
// messages, an array, so an answer missing either, or carrying either as
// null, is not that entity: an empty object, an intermediary's own 202 body
// or a note would otherwise decode without error and read as quick actions
// that ran and changed nothing.
type noteCommandsEntity struct {
	CommandsChanges *map[string]any `json:"commands_changes"`
	Summary         *[]string       `json:"summary"`
}

// ErrCommandsOnlyAnswerUnreadable is wrapped by the error a write reader
// returns when GitLab answered 202, its commands-only answer, with a body
// that is not its NoteCommands entity. GitLab answers 202 only when the body
// held nothing but quick actions and every one of them applied, so the write
// has run by then: [ClassifyError] says so, and that resending would run the
// quick actions again, rather than describing a failed write a model would
// retry.
var ErrCommandsOnlyAnswerUnreadable = errors.New("the 202 answer GitLab gave to quick actions alone could not be read")

// CommandsOnlyAnswerUnreadableMessage is what [ClassifyError] says of an
// error wrapping [ErrCommandsOnlyAnswerUnreadable] for a create, a reply or a
// commit comment.
const CommandsOnlyAnswerUnreadableMessage = "GitLab accepted the note (HTTP 202), which it does only after running every quick action the body held and keeping no note, but its answer could not be read. " +
	"Do not send the note again, which would run its quick actions again; read the item the note was written on to see what they changed"

// commandsOnlyEditUnreadableFormat is what [ClassifyError] says of the same
// error for an edit, given the note twice. GitLab deletes the note an edit
// names when the new body held only quick actions
// (Notes::UpdateService#delete_note), so the message says the ID the caller
// holds names nothing any more, or its next edit or delete of it reads as a
// note that went missing.
const commandsOnlyEditUnreadableFormat = "GitLab accepted the edit of note %d (HTTP 202), which it does only after running every quick action the new body held and deleting that note, but its answer could not be read. " +
	"Note %d no longer exists, so no note action can read, edit or delete it. " +
	"Do not send the edit again, which would run its quick actions again; read the item the note was written on to see what they changed"

// commandsOnlyUnreadableError is the error a write reports when GitLab
// answered it 202, its commands-only answer, with a body this server could
// not read: it matches [ErrCommandsOnlyAnswerUnreadable] and carries the
// cause, and for an edit the note GitLab deleted, which [ClassifyError]
// names.
type commandsOnlyUnreadableError struct {
	deletedNoteID int64
	cause         error
}

// Error reports the sentinel's text and the cause.
func (e *commandsOnlyUnreadableError) Error() string {
	return ErrCommandsOnlyAnswerUnreadable.Error() + ": " + e.cause.Error()
}

// Unwrap answers both the sentinel and the cause, so errors.Is finds either.
func (e *commandsOnlyUnreadableError) Unwrap() []error {
	return []error{ErrCommandsOnlyAnswerUnreadable, e.cause}
}

// commandsOnlyUnreadableDescription is what [ClassifyError] says of err,
// known to wrap [ErrCommandsOnlyAnswerUnreadable]: the edit's message when
// it names the note GitLab deleted, the create's otherwise.
func commandsOnlyUnreadableDescription(err error) string {
	var unreadable *commandsOnlyUnreadableError
	if errors.As(err, &unreadable) && unreadable.deletedNoteID != 0 {
		return fmt.Sprintf(commandsOnlyEditUnreadableFormat, unreadable.deletedNoteID, unreadable.deletedNoteID)
	}
	return CommandsOnlyAnswerUnreadableMessage
}

// CommandsOnlyDecodeError is what a note write whose SDK call failed
// returns in place of err, the call's error, before wrapping it. client-go
// decodes every 2xx body as the write's object and returns the decode's
// error with the response, so a 202 whose body is empty or not JSON never
// reaches the capture readers: the call itself fails. GitLab answers 202 only
// after running every quick action the body held, so for that status the
// error wraps [ErrCommandsOnlyAnswerUnreadable], which [ClassifyError]
// describes as a write that ran and must not be sent again. A 202 whose body
// could not be read whole, because the connection closed or the caller went
// away partway through it, reaches here with no response at all, and the
// status the capture transport carried in its error ([gitlabclient.CaptureReadError])
// is read instead. Any other answer returns err unchanged, so the caller's
// wrapping and hints apply as before.
func CommandsOnlyDecodeError(resp *gl.Response, err error) error {
	return commandsOnlyDecodeError(resp, err, 0)
}

// CommandsOnlyEditDecodeError is [CommandsOnlyDecodeError] for an edit of
// the note noteID, which GitLab deleted when it answered 202, so the error
// names that note as gone (see [CapturedNoteEdit]).
func CommandsOnlyEditDecodeError(resp *gl.Response, err error, noteID int64) error {
	return commandsOnlyDecodeError(resp, err, noteID)
}

// commandsOnlyDecodeError is the two above, deletedNoteID 0 for a write that
// deleted no note.
func commandsOnlyDecodeError(resp *gl.Response, err error, deletedNoteID int64) error {
	if err == nil || AnsweredStatus(resp, err) != http.StatusAccepted {
		return err
	}
	return &commandsOnlyUnreadableError{deletedNoteID: deletedNoteID, cause: err}
}

// AnsweredStatus is the status GitLab answered a call with, for a caller to
// whom the status alone says what happened, such as a 202 that queued a
// write: the response's, or, when the body could not be read and the SDK got
// none, the one the capture transport carried in err, and 0 when neither says.
func AnsweredStatus(resp *gl.Response, err error) int {
	if resp != nil {
		return resp.StatusCode
	}
	if unread, ok := errors.AsType[*gitlabclient.CaptureReadError](err); ok {
		return unread.StatusCode
	}
	return 0
}

// capturedNoteCommands reads GitLab's commands-only answer when resp is one,
// reporting false for any other answer, and an error wrapping
// [ErrCommandsOnlyAnswerUnreadable] for a 202 whose body is not that answer.
// deletedNoteID is the note an edit named, which that error names as gone,
// and 0 for any other write.
func capturedNoteCommands(resp *gl.Response, capture *gitlabclient.ResponseCapture, deletedNoteID int64) (noteCommands, bool, error) {
	if resp == nil || resp.StatusCode != http.StatusAccepted {
		return noteCommands{}, false, nil
	}
	entity, err := capturedOne[noteCommandsEntity](capture)
	if err != nil {
		return noteCommands{}, false, &commandsOnlyUnreadableError{deletedNoteID: deletedNoteID, cause: err}
	}
	if entity.CommandsChanges == nil || entity.Summary == nil {
		return noteCommands{}, false, &commandsOnlyUnreadableError{deletedNoteID: deletedNoteID, cause: errors.New("the body carries no commands_changes object and summary array")}
	}
	return noteCommands{CommandsChanges: *entity.CommandsChanges, Summary: *entity.Summary}, true, nil
}

// status is the commands-only answer as the quick actions status every note
// mutation publishes.
func (c noteCommands) status() *QuickActionsStatusOutput {
	return &QuickActionsStatusOutput{CommandsOnly: true, Messages: c.Summary}
}

// CapturedCommandsOnly reads GitLab's commands-only 202 (see noteCommands)
// for a write whose output is not a note, such as a commit comment: for that
// answer it returns the commands' changes and status, and for any other a
// nil status, so the caller reads its object as before.
func CapturedCommandsOnly(resp *gl.Response, capture *gitlabclient.ResponseCapture) (map[string]any, *QuickActionsStatusOutput, error) {
	answer, commandsOnly, err := capturedNoteCommands(resp, capture, 0)
	if err != nil || !commandsOnly {
		return nil, nil, err
	}
	return answer.CommandsChanges, answer.status(), nil
}

// CapturedNoteWrite is [CapturedNote] for a write that can be answered with
// GitLab's commands-only 202 (see noteCommands): for that answer it returns
// the commands' changes and status, which [NoteOutputFromGitLab] and
// [DiscussionThreadNoteOutputFromGitLab] publish in place of a note, and for
// any other the note's extra.
func CapturedNoteWrite(resp *gl.Response, capture *gitlabclient.ResponseCapture) (NoteExtra, error) {
	return capturedNoteWrite(resp, capture, 0)
}

// CapturedNoteEdit is [CapturedNoteWrite] for an edit of the note noteID.
// GitLab answers an edit whose new body held only quick actions with the
// same commands-only 202 as a create, but it has deleted the note being
// edited by then (Notes::UpdateService#delete_note), so the extra also names
// noteID as the note that is gone and the converters publish it as
// `deleted_note_id`, and a 202 that cannot be read is an error naming it.
// Any other answer reads as [CapturedNoteWrite] reads it.
func CapturedNoteEdit(resp *gl.Response, capture *gitlabclient.ResponseCapture, noteID int64) (NoteExtra, error) {
	return capturedNoteWrite(resp, capture, noteID)
}

// capturedNoteWrite is the two above, deletedNoteID 0 for a create or a
// reply.
func capturedNoteWrite(resp *gl.Response, capture *gitlabclient.ResponseCapture, deletedNoteID int64) (NoteExtra, error) {
	answer, commandsOnly, err := capturedNoteCommands(resp, capture, deletedNoteID)
	if err != nil {
		return NoteExtra{}, err
	}
	if !commandsOnly {
		return CapturedNote(capture)
	}
	return NoteExtra{CommandsChanges: answer.CommandsChanges, QuickActions: answer.status(), DeletedNoteID: deletedNoteID}, nil
}

// CapturedDiscussionWrite is [CapturedDiscussion] for a thread create, which
// GitLab answers with its commands-only 202 when the first note held only
// quick actions: no thread is opened then, and the extra carries the
// commands' changes and status for [DiscussionThreadOutputFromGitLab].
func CapturedDiscussionWrite(resp *gl.Response, capture *gitlabclient.ResponseCapture) (DiscussionExtra, error) {
	answer, commandsOnly, err := capturedNoteCommands(resp, capture, 0)
	if err != nil {
		return DiscussionExtra{}, err
	}
	if !commandsOnly {
		return CapturedDiscussion(capture)
	}
	return DiscussionExtra{CommandsChanges: answer.CommandsChanges, QuickActions: answer.status()}, nil
}

// CapturedNotes reads the same from the captured answer of a call that
// returned a list of notes, one extra per note in the list's order. The
// count is held to what the SDK decoded: the two read the same bytes, so a
// difference is a fault in this reader and not in GitLab's answer.
func CapturedNotes(capture *gitlabclient.ResponseCapture, decoded int) ([]NoteExtra, error) {
	return capturedList[NoteExtra](capture, decoded, "notes")
}

// CapturedDiscussion reads, from the captured answer of a call that returned
// one discussion, what GitLab sends that client-go's Discussion and its notes
// do not model.
func CapturedDiscussion(capture *gitlabclient.ResponseCapture) (DiscussionExtra, error) {
	return capturedOne[DiscussionExtra](capture)
}

// CapturedDiscussions reads the same from the captured answer of a call that
// returned a list of discussions, one extra per discussion in the list's
// order, the count held to what the SDK decoded as [CapturedNotes] holds it.
func CapturedDiscussions(capture *gitlabclient.ResponseCapture, decoded int) ([]DiscussionExtra, error) {
	return capturedList[DiscussionExtra](capture, decoded, "discussions")
}

// CapturedThread converts one discussion with what its captured answer
// carries beside the SDK's decode, or reports under op the answer the type
// cannot hold. It is the whole tail of a handler that returns one thread, and
// answers in T, the thread type the handler's own package declares over
// [DiscussionThreadOutput] so the Markdown registry finds that package's
// formatter (see convertShape for what T must be).
func CapturedThread[T any](op string, d *gl.Discussion, capture *gitlabclient.ResponseCapture) (T, error) {
	return CapturedThreadWrite[T](op, d, nil, capture)
}

// CapturedThreadWrite is [CapturedThread] for a thread create, given the
// response GitLab answered it with, so the commands-only 202 is published as
// the commands it ran (see [CapturedDiscussionWrite]).
func CapturedThreadWrite[T any](op string, d *gl.Discussion, resp *gl.Response, capture *gitlabclient.ResponseCapture) (T, error) {
	extra, err := CapturedDiscussionWrite(resp, capture)
	if err != nil {
		var zero T
		return zero, WrapErr(op, err)
	}
	return DiscussionThreadOutputAs[T](d, extra), nil
}

// CapturedThreads does the same for a list of discussions, pairing each with
// its own extra by position.
func CapturedThreads[T any](op string, ds []*gl.Discussion, capture *gitlabclient.ResponseCapture) ([]T, error) {
	extras, err := CapturedDiscussions(capture, len(ds))
	if err != nil {
		return nil, WrapErr(op, err)
	}
	return DiscussionThreadOutputsFromGitLab[T](ds, extras), nil
}

// CapturedThreadNote converts one note of a thread the same way, answering in
// T, the note type the handler's package declares over
// [DiscussionThreadNoteOutput].
func CapturedThreadNote[T any](op string, n *gl.Note, capture *gitlabclient.ResponseCapture) (T, error) {
	return CapturedThreadNoteWrite[T](op, n, nil, capture)
}

// CapturedThreadNoteWrite is [CapturedThreadNote] for a reply, given the
// response GitLab answered it with, so the commands-only 202 is published as
// the commands it ran (see [CapturedNoteWrite]).
func CapturedThreadNoteWrite[T any](op string, n *gl.Note, resp *gl.Response, capture *gitlabclient.ResponseCapture) (T, error) {
	extra, err := CapturedNoteWrite(resp, capture)
	if err != nil {
		var zero T
		return zero, WrapErr(op, err)
	}
	return convertShape[T](DiscussionThreadNoteOutputFromGitLab(n, extra)), nil
}

// CapturedThreadNoteEdit is [CapturedThreadNoteWrite] for an edit of the
// note noteID, whose commands-only 202 also names that note as the one
// GitLab deleted (see [CapturedNoteEdit]).
func CapturedThreadNoteEdit[T any](op string, n *gl.Note, resp *gl.Response, capture *gitlabclient.ResponseCapture, noteID int64) (T, error) {
	extra, err := CapturedNoteEdit(resp, capture, noteID)
	if err != nil {
		var zero T
		return zero, WrapErr(op, err)
	}
	return convertShape[T](DiscussionThreadNoteOutputFromGitLab(n, extra)), nil
}

// capturedOne decodes a captured answer to a request for one object.
//
// It is the single-object half of [capturedList], and exists for the same
// reason: every reader in sent_shapes.go was the same five lines around a
// different type, and one more copy per gap is how a file of small readers
// stops being readable.
func capturedOne[T any](capture *gitlabclient.ResponseCapture) (T, error) {
	var extra T
	if err := capture.Decode(&extra); err != nil {
		var zero T
		return zero, err
	}
	return extra, nil
}

// capturedList decodes a captured list answer and holds its length to the
// SDK's.
func capturedList[T any](capture *gitlabclient.ResponseCapture, decoded int, what string) ([]T, error) {
	var extras []T
	if err := capture.Decode(&extras); err != nil {
		return nil, err
	}
	if len(extras) != decoded {
		return nil, fmt.Errorf("the captured answer holds %d %s and the SDK decoded %d", len(extras), what, decoded)
	}
	return extras, nil
}
