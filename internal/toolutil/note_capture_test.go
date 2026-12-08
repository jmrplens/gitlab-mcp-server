// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// TestCapturedNote_ReadsWhatTheSDKDoesNotModel verifies the single-note
// reader: the fields GitLab sends beside the ones client-go decodes, the
// author's and resolver's own, and a capture nothing ran under reported as
// such.
func TestCapturedNote_ReadsWhatTheSDKDoesNotModel(t *testing.T) {
	capture := gitlabclient.CapturedBody([]byte(`{"id":1,"confidential":true,"imported":true,"imported_from":"github",` +
		`"commands_changes":{"label":"bug"},"suggestions":[{"id":5,"from_line":1,"to_line":2,"appliable":true,"applied":false,"from_content":"a","to_content":"b"}],` +
		`"author":{"id":1,"public_email":"alice@public.example","locked":true},"resolved_by":{"id":2,"locked":false}}`))

	got, err := CapturedNote(capture)
	if err != nil {
		t.Fatalf("CapturedNote() error = %v", err)
	}
	if !got.Confidential || !got.Imported || got.ImportedFrom != "github" || got.CommandsChanges["label"] != "bug" ||
		len(got.Suggestions) != 1 || got.Suggestions[0].ToContent != "b" || !got.Author.Locked ||
		got.Author.PublicEmail != "alice@public.example" || got.ResolvedBy.Locked {
		t.Errorf("CapturedNote() = %+v, want every captured field", got)
	}
	_, untouched := gitlabclient.WithResponseCapture(t.Context())
	_, err = CapturedNote(untouched)
	if !errors.Is(err, gitlabclient.ErrNoResponseCaptured) {
		t.Errorf("CapturedNote() on a capture nothing ran under = %v, want ErrNoResponseCaptured", err)
	}
}

// TestCapturedNotes_HoldsTheCountToTheSDKs verifies the list reader: one
// extra per note in order, a count other than the SDK's refused with both
// numbers, and a body that is not a list refused as a decode.
func TestCapturedNotes_HoldsTheCountToTheSDKs(t *testing.T) {
	capture := gitlabclient.CapturedBody([]byte(`[{"id":1,"imported":true},{"id":2,"imported_from":"gitlab"}]`))

	got, err := CapturedNotes(capture, 2)
	if err != nil {
		t.Fatalf("CapturedNotes() error = %v", err)
	}
	if len(got) != 2 || !got[0].Imported || got[1].ImportedFrom != "gitlab" {
		t.Errorf("CapturedNotes() = %+v, want two extras in order", got)
	}

	_, err = CapturedNotes(capture, 3)
	if err == nil || !strings.Contains(err.Error(), "holds 2 notes and the SDK decoded 3") {
		t.Errorf("CapturedNotes() with another count = %v, want the two numbers", err)
	}
	_, err = CapturedNotes(gitlabclient.CapturedBody([]byte(`{"id":1}`)), 1)
	if err == nil || !strings.Contains(err.Error(), "decode the captured response") {
		t.Errorf("CapturedNotes() on an object = %v, want a decode error", err)
	}
}

// packageThread and packageThreadNote stand for the types a discussion
// package declares over the shared thread shapes, which the combinators
// answer in.
type (
	packageThread     DiscussionThreadOutput
	packageThreadNote DiscussionThreadNoteOutput
)

// TestCapturedThreadCombinators_ConvertOrReportUnderTheOperation verifies the
// three combinators a discussion handler ends with: each converts the SDK's
// value with what the capture read beside it into the type the caller names,
// and each reports a body the type cannot hold under the operation's own
// name.
func TestCapturedThreadCombinators_ConvertOrReportUnderTheOperation(t *testing.T) {
	discussion := &gl.Discussion{ID: "d1", Notes: []*gl.Note{{ID: 1}}}
	note := &gl.Note{ID: 1, Body: "hello"}
	good := func() *gitlabclient.ResponseCapture {
		return gitlabclient.CapturedBody([]byte(`{"id":"d1","resolvable":true,"notes":[{"id":1,"imported":true}]}`))
	}

	thread, err := CapturedThread[packageThread]("op", discussion, good())
	if err != nil || thread.ID != "d1" || !thread.Resolvable || len(thread.Notes) != 1 || !thread.Notes[0].Imported {
		t.Errorf("CapturedThread() = %+v, %v; want the thread with its captured half", thread, err)
	}

	threads, err := CapturedThreads[packageThread]("op", []*gl.Discussion{discussion},
		gitlabclient.CapturedBody([]byte(`[{"id":"d1","resolvable":true,"notes":[{"id":1}]}]`)))
	if err != nil || len(threads) != 1 || !threads[0].Resolvable {
		t.Errorf("CapturedThreads() = %+v, %v; want one thread with its captured half", threads, err)
	}

	threadNote, err := CapturedThreadNote[packageThreadNote]("op", note, gitlabclient.CapturedBody([]byte(`{"id":1,"imported":true}`)))
	if err != nil || threadNote.Body != "hello" || !threadNote.Imported {
		t.Errorf("CapturedThreadNote() = %+v, %v; want both halves of the note", threadNote, err)
	}

	failures := []struct {
		name string
		call func() error
	}{
		{name: "thread", call: func() error {
			_, readErr := CapturedThread[packageThread]("op", discussion, gitlabclient.CapturedBody([]byte(`{"resolvable":7}`)))
			return readErr
		}},
		{name: "threads", call: func() error {
			_, readErr := CapturedThreads[packageThread]("op", []*gl.Discussion{discussion}, gitlabclient.CapturedBody([]byte(`{}`)))
			return readErr
		}},
		{name: "thread note", call: func() error {
			_, readErr := CapturedThreadNote[packageThreadNote]("op", note, gitlabclient.CapturedBody([]byte(`{"imported":7}`)))
			return readErr
		}},
	}
	for _, failure := range failures {
		t.Run(failure.name+" reports under the operation", func(t *testing.T) {
			reported := failure.call()
			if reported == nil || !strings.Contains(reported.Error(), "op") {
				t.Errorf("error = %v, want one naming the operation", reported)
			}
		})
	}
}

// TestCapturedDiscussions_ReadTheThreadAndItsNotes verifies the discussion
// readers: the thread's own resolution state, the notes' extras nested under
// it, the single form, and the count held on the list form.
func TestCapturedDiscussions_ReadTheThreadAndItsNotes(t *testing.T) {
	body := []byte(`[{"id":"d1","resolvable":true,"resolved":true,"notes":[{"id":1,"confidential":true},{"id":2}]},{"id":"d2","notes":[]}]`)

	got, err := CapturedDiscussions(gitlabclient.CapturedBody(body), 2)
	if err != nil {
		t.Fatalf("CapturedDiscussions() error = %v", err)
	}
	if len(got) != 2 || !got[0].Resolvable || !got[0].Resolved || len(got[0].Notes) != 2 || !got[0].Notes[0].Confidential || got[1].Resolvable || len(got[1].Notes) != 0 {
		t.Errorf("CapturedDiscussions() = %+v, want the two threads with their notes", got)
	}
	_, err = CapturedDiscussions(gitlabclient.CapturedBody(body), 1)
	if err == nil || !strings.Contains(err.Error(), "holds 2 discussions and the SDK decoded 1") {
		t.Errorf("CapturedDiscussions() with another count = %v, want the two numbers", err)
	}

	one, err := CapturedDiscussion(gitlabclient.CapturedBody([]byte(`{"id":"d1","resolvable":true,"notes":[{"id":1,"imported":true}]}`)))
	if err != nil || !one.Resolvable || one.Resolved || len(one.Notes) != 1 || !one.Notes[0].Imported {
		t.Errorf("CapturedDiscussion() = %+v, %v; want the thread with its note", one, err)
	}
	_, err = CapturedDiscussion(gitlabclient.CapturedBody([]byte(`[]`)))
	if err == nil {
		t.Error("CapturedDiscussion() on a list = nil error, want a decode error")
	}
}

// commandsOnlyBody is GitLab's NoteCommands entity, the body of its 202
// answer to a note write whose body held only quick actions.
const commandsOnlyBody = `{"commands_changes":{"add_label_ids":[1]},"summary":["Added ~bug label."]}`

// commandsOnlyStatus is the status [commandsOnlyBody] reads as.
func commandsOnlyStatus() QuickActionsStatusOutput {
	return QuickActionsStatusOutput{CommandsOnly: true, Messages: []string{"Added ~bug label."}}
}

// TestCapturedNoteWrite_CommandsOnlyAnswer_ConvertsToTheCommandsAlone
// verifies that the 202 of a note write whose body held only quick actions
// reads as its changes and a commands-only status carrying GitLab's summary,
// and that both note converters publish those alone, with no ID, author or
// time a zero note would carry.
func TestCapturedNoteWrite_CommandsOnlyAnswer_ConvertsToTheCommandsAlone(t *testing.T) {
	extra, err := CapturedNoteWrite(answeredWith(http.StatusAccepted), gitlabclient.CapturedBody([]byte(commandsOnlyBody)))
	if err != nil {
		t.Fatalf("CapturedNoteWrite() error = %v", err)
	}
	if extra.QuickActions == nil || !reflect.DeepEqual(*extra.QuickActions, commandsOnlyStatus()) || extra.CommandsChanges["add_label_ids"] == nil {
		t.Fatalf("CapturedNoteWrite() = %+v, want the commands and their status", extra)
	}
	out := NoteOutputFromGitLab(&gl.Note{}, extra)
	if out.QuickActionsStatus != extra.QuickActions || out.ID != 0 || out.Author != nil || out.CreatedAt != "" {
		t.Errorf("NoteOutputFromGitLab() = %+v, want the commands alone", out)
	}
	threadNote := DiscussionThreadNoteOutputFromGitLab(nil, extra)
	if threadNote.QuickActionsStatus != extra.QuickActions || threadNote.CommandsChanges == nil {
		t.Errorf("DiscussionThreadNoteOutputFromGitLab() = %+v, want the commands alone", threadNote)
	}
}

// TestCapturedThreadWrites_CommandsOnlyAnswer_PublishNoThreadOrNote verifies
// the two combinators a discussion write ends with: a thread create GitLab
// answered with its commands-only 202 converts to the commands and an empty
// note list with no thread ID, and a reply or an edit to the commands alone.
func TestCapturedThreadWrites_CommandsOnlyAnswer_PublishNoThreadOrNote(t *testing.T) {
	accepted := answeredWith(http.StatusAccepted)
	thread, err := CapturedThreadWrite[packageThread]("op", &gl.Discussion{}, accepted, gitlabclient.CapturedBody([]byte(commandsOnlyBody)))
	if err != nil {
		t.Fatalf("CapturedThreadWrite() error = %v", err)
	}
	if thread.QuickActionsStatus == nil || !reflect.DeepEqual(*thread.QuickActionsStatus, commandsOnlyStatus()) ||
		thread.CommandsChanges == nil || thread.ID != "" || thread.Notes == nil || len(thread.Notes) != 0 {
		t.Errorf("CapturedThreadWrite() = %+v, want the commands, an empty note list and no thread", thread)
	}
	note, err := CapturedThreadNoteWrite[packageThreadNote]("op", &gl.Note{}, accepted, gitlabclient.CapturedBody([]byte(commandsOnlyBody)))
	if err != nil || note.QuickActionsStatus == nil || !note.QuickActionsStatus.CommandsOnly {
		t.Errorf("CapturedThreadNoteWrite() = %+v, %v; want the commands", note, err)
	}
	if _, err = CapturedThreadWrite[packageThread]("op", &gl.Discussion{}, accepted, gitlabclient.CapturedBody([]byte(`{"summary":7}`))); err == nil || !strings.Contains(err.Error(), "op") {
		t.Errorf("CapturedThreadWrite() on a malformed 202 = %v, want an error naming the operation", err)
	}
}

// TestCapturedWrites_OtherAnswers_ReadTheObject verifies that an answer other
// than the commands-only 202 (a 201, or no response at all) reads the object
// as before, and that the reader for a write that is not a note returns
// nothing for it.
func TestCapturedWrites_OtherAnswers_ReadTheObject(t *testing.T) {
	extra, err := CapturedNoteWrite(answeredWith(http.StatusCreated), gitlabclient.CapturedBody([]byte(`{"id":1,"imported":true}`)))
	if err != nil || extra.QuickActions != nil || !extra.Imported {
		t.Errorf("CapturedNoteWrite() on a 201 = %+v, %v; want the note's extra", extra, err)
	}
	thread, err := CapturedDiscussionWrite(nil, gitlabclient.CapturedBody([]byte(`{"id":"d1","resolvable":true,"notes":[]}`)))
	if err != nil || thread.QuickActions != nil || !thread.Resolvable {
		t.Errorf("CapturedDiscussionWrite() with no response = %+v, %v; want the thread's extra", thread, err)
	}
	changes, status, err := CapturedCommandsOnly(answeredWith(http.StatusCreated), gitlabclient.CapturedBody([]byte(`{"note":"hi"}`)))
	if err != nil || status != nil || changes != nil {
		t.Errorf("CapturedCommandsOnly() on a 201 = %v, %+v, %v; want nothing", changes, status, err)
	}
	changes, status, err = CapturedCommandsOnly(answeredWith(http.StatusAccepted), gitlabclient.CapturedBody([]byte(commandsOnlyBody)))
	if err != nil || status == nil || !reflect.DeepEqual(*status, commandsOnlyStatus()) || changes["add_label_ids"] == nil {
		t.Errorf("CapturedCommandsOnly() on the 202 = %v, %+v, %v; want the commands and their status", changes, status, err)
	}
}

// TestCapturedWrites_MalformedCommandsOnlyAnswer_IsADecodeError verifies that
// a 202 whose body is not GitLab's NoteCommands entity is reported by every
// write reader rather than read as a silent zero note or as quick actions
// that changed nothing: a mistyped field, an empty object, an intermediary's
// own body, a note, and either key missing or null. GitLab sends both keys
// on every such answer. Each error is told apart as an answer to a write
// GitLab ran, which [ClassifyError] describes as one not to resend, and an
// edit's as one that deleted note 100. These are the bodies client-go
// decodes as a note or a discussion without error; one it cannot decode
// fails the SDK call before any reader runs, and
// TestCommandsOnlyDecodeError_A202TheSDKCouldNotDecode_IsTheUnreadableAnswer
// covers that path.
func TestCapturedWrites_MalformedCommandsOnlyAnswer_IsADecodeError(t *testing.T) {
	accepted := answeredWith(http.StatusAccepted)
	editMessage := fmt.Sprintf(commandsOnlyEditUnreadableFormat, 100, 100)
	readers := []struct {
		name string
		want string
		read func(*gitlabclient.ResponseCapture) error
	}{
		{name: "note", want: CommandsOnlyAnswerUnreadableMessage, read: func(c *gitlabclient.ResponseCapture) error {
			_, err := CapturedNoteWrite(accepted, c)
			return err
		}},
		{name: "thread", want: CommandsOnlyAnswerUnreadableMessage, read: func(c *gitlabclient.ResponseCapture) error {
			_, err := CapturedDiscussionWrite(accepted, c)
			return err
		}},
		{name: "not a note", want: CommandsOnlyAnswerUnreadableMessage, read: func(c *gitlabclient.ResponseCapture) error {
			_, _, err := CapturedCommandsOnly(accepted, c)
			return err
		}},
		{name: "edit", want: editMessage, read: func(c *gitlabclient.ResponseCapture) error {
			_, err := CapturedNoteEdit(accepted, c, 100)
			return err
		}},
		{name: "thread note edit", want: editMessage, read: func(c *gitlabclient.ResponseCapture) error {
			_, err := CapturedThreadNoteEdit[packageThreadNote]("op", &gl.Note{}, accepted, c, 100)
			if err != nil && !strings.Contains(err.Error(), "op") {
				t.Errorf("CapturedThreadNoteEdit() error = %v, want it to name the operation", err)
			}
			return err
		}},
	}
	bodies := []struct {
		name string
		body string
	}{
		{name: "a mistyped summary", body: `{"commands_changes":{},"summary":7}`},
		{name: "an empty object", body: `{}`},
		{name: "an intermediary's body", body: `{"status":"queued"}`},
		{name: "a note", body: `{"id":1,"body":"hi","author":{"id":2,"username":"alice"}}`},
		{name: "no summary", body: `{"commands_changes":{"add_label_ids":[1]}}`},
		{name: "no changes", body: `{"summary":["Added ~bug label."]}`},
		{name: "null changes", body: `{"commands_changes":null,"summary":[]}`},
		{name: "a null summary", body: `{"commands_changes":{},"summary":null}`},
		{name: "not JSON", body: `accepted`},
	}
	for _, reader := range readers {
		t.Run(reader.name, func(t *testing.T) {
			for _, tc := range bodies {
				t.Run(tc.name, func(t *testing.T) {
					err := reader.read(gitlabclient.CapturedBody([]byte(tc.body)))
					if !errors.Is(err, ErrCommandsOnlyAnswerUnreadable) {
						t.Fatalf("error = %v, want one wrapping ErrCommandsOnlyAnswerUnreadable", err)
					}
					if got := ClassifyError(err); got != reader.want {
						t.Errorf("ClassifyError() = %q, want %q", got, reader.want)
					}
				})
			}
		})
	}
}

// TestWrapErr_CommandsOnlyAnswerUnreadable_SaysTheWriteRanAndNotToResend
// verifies what a handler that wraps a malformed 202 with [WrapErr] returns:
// the operation, the statement that GitLab ran the quick actions and that
// the note is not to be sent again, rather than a failed write a model would
// retry, running the quick actions twice.
func TestWrapErr_CommandsOnlyAnswerUnreadable_SaysTheWriteRanAndNotToResend(t *testing.T) {
	_, err := CapturedNoteWrite(answeredWith(http.StatusAccepted), gitlabclient.CapturedBody([]byte(`{}`)))
	wrapped := WrapErr("issueNoteCreate", err)
	if !errors.Is(wrapped, ErrCommandsOnlyAnswerUnreadable) {
		t.Fatalf("WrapErr() = %v, want it to keep the cause", wrapped)
	}
	said := wrapped.Error()
	if !strings.Contains(said, "issueNoteCreate") || !strings.Contains(said, "HTTP 202") || !strings.Contains(said, "Do not send the note again") {
		t.Errorf("WrapErr() = %q, want the operation, the 202 and not to send the note again", said)
	}
	if strings.Contains(said, "unexpected error") {
		t.Errorf("WrapErr() = %q, want no unexpected-error classification", said)
	}
}

// TestCapturedNoteEdit_CommandsOnlyAnswer_NamesTheDeletedNote verifies the
// edit form of the commands-only reader: GitLab deletes the note an edit of
// quick actions alone was given, so its 202 converts to the commands and the
// note_id the edit sent as the note that is gone, on both note shapes, while
// any other answer to an edit reads the edited note and names nothing
// deleted.
func TestCapturedNoteEdit_CommandsOnlyAnswer_NamesTheDeletedNote(t *testing.T) {
	accepted := answeredWith(http.StatusAccepted)
	extra, err := CapturedNoteEdit(accepted, gitlabclient.CapturedBody([]byte(commandsOnlyBody)), 100)
	if err != nil {
		t.Fatalf("CapturedNoteEdit() error = %v", err)
	}
	if extra.DeletedNoteID != 100 || extra.QuickActions == nil || !reflect.DeepEqual(*extra.QuickActions, commandsOnlyStatus()) {
		t.Fatalf("CapturedNoteEdit() = %+v, want the commands and note 100 deleted", extra)
	}
	if out := NoteOutputFromGitLab(&gl.Note{}, extra); out.DeletedNoteID != 100 || out.QuickActionsStatus == nil {
		t.Errorf("NoteOutputFromGitLab() = %+v, want note 100 named as deleted", out)
	}
	note, err := CapturedThreadNoteEdit[packageThreadNote]("op", &gl.Note{}, accepted, gitlabclient.CapturedBody([]byte(commandsOnlyBody)), 100)
	if err != nil || note.DeletedNoteID != 100 || note.QuickActionsStatus == nil {
		t.Errorf("CapturedThreadNoteEdit() = %+v, %v; want the commands and note 100 deleted", note, err)
	}

	kept, err := CapturedNoteEdit(answeredWith(http.StatusOK), gitlabclient.CapturedBody([]byte(`{"id":100,"imported":true}`)), 100)
	if err != nil || kept.DeletedNoteID != 0 || kept.QuickActions != nil || !kept.Imported {
		t.Errorf("CapturedNoteEdit() on a 200 = %+v, %v; want the edited note's extra and nothing deleted", kept, err)
	}
}

// TestCommandsOnlyOutputs_Marshal_PublishTheCommandsAndTheShapesFlags pins
// the whole structured result of a commands-only answer, shape by shape: the
// commands' changes and status, the deleted note's ID on an edit, and the
// flags each shape always publishes, every one false. No `id`, `author`,
// `body` or note time is published, since as zeros they read as a note or
// thread with ID 0 that a model could go on to read, edit or delete. The
// documents are the ones the output format page shows and
// testutil.AssertNoteCommandsOnly holds every handler to, so a field added to
// a shape without omitempty fails here first.
func TestCommandsOnlyOutputs_Marshal_PublishTheCommandsAndTheShapesFlags(t *testing.T) {
	status := commandsOnlyStatus()
	created := NoteExtra{CommandsChanges: map[string]any{"add_label_ids": []int{1}}, QuickActions: &status}
	edited := created
	edited.DeletedNoteID = 100
	const commands = `"commands_changes":{"add_label_ids":[1]},"quick_actions_status":{"commands_only":true,"messages":["Added ~bug label."]}`
	const noteFlags = `"system":false,"internal":false,"confidential":false,"imported":false,`
	const threadNoteFlags = `"resolved":false,"resolvable":false,` + noteFlags
	outputs := []struct {
		name string
		out  any
		want string
	}{
		{name: "note", out: NoteOutputFromGitLab(&gl.Note{}, created), want: `{` + noteFlags + commands + `}`},
		{name: "note edit", out: NoteOutputFromGitLab(&gl.Note{}, edited), want: `{` + noteFlags + commands + `,"deleted_note_id":100}`},
		{name: "thread note", out: DiscussionThreadNoteOutputFromGitLab(&gl.Note{}, created), want: `{` + threadNoteFlags + commands + `}`},
		{name: "thread note edit", out: DiscussionThreadNoteOutputFromGitLab(&gl.Note{}, edited), want: `{` + threadNoteFlags + commands + `,"deleted_note_id":100}`},
		{
			name: "thread",
			out:  DiscussionThreadOutputFromGitLab(&gl.Discussion{}, DiscussionExtra{CommandsChanges: created.CommandsChanges, QuickActions: &status}),
			want: `{"individual_note":false,"resolvable":false,"notes":[],` + commands + `}`,
		},
	}
	for _, tc := range outputs {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.out)
			if err != nil {
				t.Fatalf("json.Marshal() error = %v", err)
			}
			if string(raw) != tc.want {
				t.Errorf("published %s\nwant      %s", raw, tc.want)
			}
		})
	}
}

// TestCommandsOnlyDecodeError_A202TheSDKCouldNotDecode_IsTheUnreadableAnswer
// verifies the reader of the SDK call's own error. client-go decodes a 2xx
// body as the write's object and fails the call when it cannot, an empty
// body included, so a 202 GitLab answered after running the quick actions
// reaches the handler as an error: that error wraps
// [ErrCommandsOnlyAnswerUnreadable] and the cause, and [ClassifyError] says
// the write ran, naming the note an edit deleted. Any other status, a nil
// response (the request never answered) and a nil error are returned as they
// are, so the handler's own wrapping and hints still apply to them.
func TestCommandsOnlyDecodeError_A202TheSDKCouldNotDecode_IsTheUnreadableAnswer(t *testing.T) {
	cause := errors.New("EOF")
	accepted := answeredWith(http.StatusAccepted)

	created := CommandsOnlyDecodeError(accepted, cause)
	if !errors.Is(created, ErrCommandsOnlyAnswerUnreadable) || !errors.Is(created, cause) {
		t.Fatalf("CommandsOnlyDecodeError() = %v, want the sentinel and the cause", created)
	}
	if got := ClassifyError(created); got != CommandsOnlyAnswerUnreadableMessage {
		t.Errorf("ClassifyError() = %q, want the create's message", got)
	}
	if got, want := created.Error(), ErrCommandsOnlyAnswerUnreadable.Error()+": EOF"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}

	edited := CommandsOnlyEditDecodeError(accepted, cause, 100)
	if got, want := ClassifyError(edited), fmt.Sprintf(commandsOnlyEditUnreadableFormat, 100, 100); got != want {
		t.Errorf("ClassifyError() = %q, want %q", got, want)
	}
	wrapped := WrapErrWithStatusHint("issueNoteUpdate", edited, http.StatusForbidden, "only the note author can edit a note")
	said := wrapped.Error()
	if strings.Count(said, "Note 100 no longer exists") != 1 || strings.Contains(said, "Suggestion:") || !strings.HasPrefix(said, "issueNoteUpdate: GitLab accepted the edit of note 100") {
		t.Errorf("WrapErrWithStatusHint() = %q, want the edit's message once under the operation and no hint", said)
	}

	others := []struct {
		name string
		resp *gl.Response
		err  error
	}{
		{name: "a 201", resp: answeredWith(http.StatusCreated), err: cause},
		{name: "a 404", resp: answeredWith(http.StatusNotFound), err: cause},
		{name: "no response", resp: nil, err: cause},
		{name: "no error", resp: accepted, err: nil},
		{name: "a 201 whose body could not be read", resp: nil, err: &gitlabclient.CaptureReadError{StatusCode: http.StatusCreated, Err: cause}},
	}
	for _, tc := range others {
		t.Run(tc.name, func(t *testing.T) {
			if got := CommandsOnlyDecodeError(tc.resp, tc.err); !errors.Is(got, tc.err) || errors.Is(got, ErrCommandsOnlyAnswerUnreadable) {
				t.Errorf("CommandsOnlyDecodeError() = %v, want %v unchanged", got, tc.err)
			}
			if got := CommandsOnlyEditDecodeError(tc.resp, tc.err, 100); !errors.Is(got, tc.err) || errors.Is(got, ErrCommandsOnlyAnswerUnreadable) {
				t.Errorf("CommandsOnlyEditDecodeError() = %v, want %v unchanged", got, tc.err)
			}
		})
	}
}

// TestCommandsOnlyDecodeError_A202WhoseBodyWasCutShort_IsTheUnreadableAnswer
// verifies a 202 whose body the capture transport could not read whole, the
// connection closing or the caller going away partway through it, which
// reaches the handler with no response and the status in the transport's
// error: it is the unreadable commands-only answer, described as a write that
// ran and must not be sent again, also when the read failed because the
// caller's context was canceled, which ClassifyError would otherwise describe
// as a request the client canceled.
func TestCommandsOnlyDecodeError_A202WhoseBodyWasCutShort_IsTheUnreadableAnswer(t *testing.T) {
	cases := []struct {
		name  string
		cause error
	}{
		{name: "connection closed", cause: errors.New("unexpected EOF")},
		{name: "caller went away", cause: context.Canceled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := fmt.Errorf("Post %q: %w", "https://gitlab.example.com/api/v4/projects/1/issues/2/notes",
				&gitlabclient.CaptureReadError{StatusCode: http.StatusAccepted, Err: tc.cause})
			created := CommandsOnlyDecodeError(nil, err)
			if !errors.Is(created, ErrCommandsOnlyAnswerUnreadable) || !errors.Is(created, tc.cause) {
				t.Fatalf("CommandsOnlyDecodeError() = %v, want the sentinel and the cause", created)
			}
			if got := ClassifyError(created); got != CommandsOnlyAnswerUnreadableMessage {
				t.Errorf("ClassifyError() = %q, want the create's message", got)
			}
			edited := CommandsOnlyEditDecodeError(nil, err, 100)
			if got, want := ClassifyError(edited), fmt.Sprintf(commandsOnlyEditUnreadableFormat, 100, 100); got != want {
				t.Errorf("ClassifyError() = %q, want %q", got, want)
			}
		})
	}
}

// TestCommandsOnlyUnreadableDescription_BareSentinel_IsTheCreatesMessage
// verifies that the sentinel wrapped by no unreadable error, as a caller
// that builds its own error from it would pass it, is described with the
// create's message, since no note is named as deleted.
func TestCommandsOnlyUnreadableDescription_BareSentinel_IsTheCreatesMessage(t *testing.T) {
	if got := commandsOnlyUnreadableDescription(ErrCommandsOnlyAnswerUnreadable); got != CommandsOnlyAnswerUnreadableMessage {
		t.Errorf("commandsOnlyUnreadableDescription(sentinel) = %q, want the create's message", got)
	}
}
