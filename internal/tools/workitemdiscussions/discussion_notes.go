// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemdiscussions

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemrest"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the notes of a work item's thread, with the escaped project
// or namespace, the work item's IID, the escaped discussion ID and, in the
// second of each pair, the note's ID in their segments
// (lib/api/work_items/discussion_notes.rb).
const (
	projectThreadNotesPathFormat   = "projects/%s/-/work_items/%d/discussions/%s/notes"
	projectThreadNotePathFormat    = "projects/%s/-/work_items/%d/discussions/%s/notes/%d"
	namespaceThreadNotesPathFormat = "namespaces/%s/-/work_items/%d/discussions/%s/notes"
	namespaceThreadNotePathFormat  = "namespaces/%s/-/work_items/%d/discussions/%s/notes/%d"
)

// The hints a refused thread note request carries.
const (
	hintProjectThreadNote   = "verify discussion_id and note_id with issue.work_item_discussion_note_list"
	hintNamespaceThreadNote = "verify discussion_id and note_id with issue.namespace_work_item_discussion_note_list"
	hintThreadNoteWrite     = "only the note's author can edit it and its author or a Maintainer delete it, a system note cannot be changed, and resolving needs a role that can resolve the note on a resolvable thread"
	hintReplyBadRequest     = "GitLab refuses a reply to a system note, and a body it cannot save"
)

// NoteOutput is a note of a project work item's thread: a type of its own
// over [toolutil.DiscussionThreadNoteOutput], so the Markdown registry
// renders it with next steps naming the project actions.
type NoteOutput toolutil.DiscussionThreadNoteOutput

// NamespaceNoteOutput is a note of a namespace work item's thread.
type NamespaceNoteOutput toolutil.DiscussionThreadNoteOutput

// NoteListOutput is one page of the notes of a project work item's thread.
type NoteListOutput struct {
	toolutil.HintableOutput
	Notes      []NoteOutput              `json:"notes"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// NamespaceNoteListOutput is one page of the notes of a namespace work
// item's thread.
type NamespaceNoteListOutput struct {
	toolutil.HintableOutput
	Notes      []NoteOutput              `json:"notes"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// NoteListInput names the thread of a project's work item whose notes are
// listed.
type NoteListInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded full path,required"`
	WorkItemIID  int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the project,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"ID of the discussion thread, as the thread list answers it,required"`
	workitemrest.CursorPage
}

// NamespaceNoteListInput names the thread of a namespace's work item whose
// notes are listed.
type NamespaceNoteListInput struct {
	NamespaceID  toolutil.StringOrInt `json:"namespace_id"  jsonschema:"Namespace ID, or the URL-encoded full path of a group, a project or a user namespace,required"`
	WorkItemIID  int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the namespace,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"ID of the discussion thread, as the thread list answers it,required"`
	workitemrest.CursorPage
}

// NoteGetInput names one note of a project work item's thread.
type NoteGetInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded full path,required"`
	WorkItemIID  int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the project,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"ID of the discussion thread, as the thread list answers it,required"`
	NoteID       int64                `json:"note_id"       jsonschema:"ID of the note in the thread,required"`
}

// NamespaceNoteGetInput names one note of a namespace work item's thread.
type NamespaceNoteGetInput struct {
	NamespaceID  toolutil.StringOrInt `json:"namespace_id"  jsonschema:"Namespace ID, or the URL-encoded full path of a group, a project or a user namespace,required"`
	WorkItemIID  int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the namespace,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"ID of the discussion thread, as the thread list answers it,required"`
	NoteID       int64                `json:"note_id"       jsonschema:"ID of the note in the thread,required"`
}

// ReplyFields are what a reply carries. A reply takes no internal flag: it
// shares the confidentiality of the thread's first note.
type ReplyFields struct {
	DiscussionID string `json:"discussion_id"        jsonschema:"ID of the discussion thread to reply to, as the thread list answers it,required"`
	Body         string `json:"body"                 jsonschema:"Content of the reply (Markdown supported),required"`
	CreatedAt    string `json:"created_at,omitempty" jsonschema:"Backdate the reply to this RFC 3339 timestamp (e.g. 2026-01-15T10:00:00Z). GitLab applies it only for an administrator or an owner of the project or group, and ignores it otherwise"`
	// Confirm is declared for the reason [CreateFields] gives.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with a quick action GitLab runs when it saves the text, such as /unassign or /remove_parent. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// NoteCreateInput describes a reply to a thread of a project's work item.
type NoteCreateInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded full path,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the project,required"`
	ReplyFields
}

// NamespaceNoteCreateInput describes a reply to a thread of a namespace's
// work item.
type NamespaceNoteCreateInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id"  jsonschema:"Namespace ID, or the URL-encoded full path of a group, a project or a user namespace,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the namespace,required"`
	ReplyFields
}

// NoteUpdateFields are what an edit of a thread note carries: a new body or
// a resolution, exactly one of them, as GitLab requires.
type NoteUpdateFields struct {
	DiscussionID string `json:"discussion_id"      jsonschema:"ID of the discussion thread, as the thread list answers it,required"`
	NoteID       int64  `json:"note_id"            jsonschema:"ID of the note to edit,required"`
	Body         string `json:"body,omitempty"     jsonschema:"New content of the note (Markdown supported), which replaces the whole body. Pass either body or resolved, not both"`
	Resolved     *bool  `json:"resolved,omitempty" jsonschema:"True to resolve the note, false to reopen it, on a resolvable thread. Pass either body or resolved, not both"`
	// Confirm is declared for the reason [CreateFields] gives.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with a quick action GitLab runs when it saves the text, such as /unassign or /remove_parent. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// NoteUpdateInput names a note of a project work item's thread and its edit.
type NoteUpdateInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded full path,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the project,required"`
	NoteUpdateFields
}

// NamespaceNoteUpdateInput names a note of a namespace work item's thread and
// its edit.
type NamespaceNoteUpdateInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id"  jsonschema:"Namespace ID, or the URL-encoded full path of a group, a project or a user namespace,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the namespace,required"`
	NoteUpdateFields
}

// NoteDeleteInput names the note of a project work item's thread to delete.
type NoteDeleteInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded full path,required"`
	WorkItemIID  int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the project,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"ID of the discussion thread, as the thread list answers it,required"`
	NoteID       int64                `json:"note_id"       jsonschema:"ID of the note to delete,required"`
}

// NamespaceNoteDeleteInput names the note of a namespace work item's thread
// to delete.
type NamespaceNoteDeleteInput struct {
	NamespaceID  toolutil.StringOrInt `json:"namespace_id"  jsonschema:"Namespace ID, or the URL-encoded full path of a group, a project or a user namespace,required"`
	WorkItemIID  int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the namespace,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"ID of the discussion thread, as the thread list answers it,required"`
	NoteID       int64                `json:"note_id"       jsonschema:"ID of the note to delete,required"`
}

// noteListQuery is the query of a thread's notes: the per_page and a bare
// cursor, each left out when empty.
type noteListQuery struct {
	PerPage int    `url:"per_page,omitempty" json:"per_page,omitempty"`
	Cursor  string `url:"cursor,omitempty"   json:"cursor,omitempty"`
}

// noteUpdateBody is the PUT body of a thread note: the body or the
// resolution, whichever the caller named.
type noteUpdateBody struct {
	Body     string `json:"body,omitempty"`
	Resolved *bool  `json:"resolved,omitempty"`
}

// reader is the noteReader of the PUT this body sends to the note noteID:
// an edit of its body, which GitLab can answer with the commands-only 202,
// or a resolve, which runs no quick action and is answered with the note.
func (b *noteUpdateBody) reader(noteID int64) noteReader {
	if b.Resolved != nil {
		return readNote
	}
	return readNoteEdit(noteID)
}

// listThreadNotes sends a listing of a thread's notes to path and decodes the
// page with what the captured answer adds to each note.
func listThreadNotes(ctx context.Context, client *gitlabclient.Client, path string, page workitemrest.CursorPage) ([]NoteOutput, toolutil.PaginationOutput, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	query := noteListQuery{PerPage: page.PerPage, Cursor: page.Cursor()}
	req, err := client.GL().NewRequest(http.MethodGet, path, query, []gl.RequestOptionFunc{gl.WithContext(ctx), page.Continuation()})
	if err != nil {
		return nil, toolutil.PaginationOutput{}, err
	}
	var notes []*gl.Note
	resp, err := client.GL().Do(req, &notes)
	if err != nil {
		return nil, toolutil.PaginationOutput{}, err
	}
	extras, err := toolutil.CapturedNotes(captured, len(notes))
	if err != nil {
		return nil, toolutil.PaginationOutput{}, err
	}
	out := make([]NoteOutput, 0, len(notes))
	for i, note := range notes {
		out = append(out, NoteOutput(toolutil.DiscussionThreadNoteOutputFromGitLab(note, extras[i])))
	}
	return out, toolutil.PaginationFromResponse(resp), nil
}

// noteReader reads the answer to a request for one thread note: extra reads
// what the captured answer adds to client-go's decode, given the response it
// came with, and failed is what the request returns when client-go's call
// failed on that response, given its error.
type noteReader struct {
	extra  func(*gl.Response, *gitlabclient.ResponseCapture) (toolutil.NoteExtra, error)
	failed func(*gl.Response, error) error
}

// readNote is the noteReader of a read and of a resolve, which GitLab
// answers with the note alone: only a write of a body can be answered with
// the commands-only 202, so neither reads one, and a failed one is
// client-go's error as it is.
var readNote = noteReader{
	extra: func(_ *gl.Response, captured *gitlabclient.ResponseCapture) (toolutil.NoteExtra, error) {
		return toolutil.CapturedNote(captured)
	},
	failed: func(_ *gl.Response, err error) error { return err },
}

// writeNote is the noteReader of a reply, which GitLab answers with its
// commands-only 202 rather than a note when the body held only quick
// actions ([toolutil.CapturedNoteWrite]); a 202 client-go could not decode
// is that answer unread ([toolutil.CommandsOnlyDecodeError]).
var writeNote = noteReader{extra: toolutil.CapturedNoteWrite, failed: toolutil.CommandsOnlyDecodeError}

// readNoteEdit is the noteReader of an edit of the note noteID, which GitLab
// deletes when the new body held only quick actions, answering with the
// commands-only 202 that [toolutil.CapturedNoteEdit] names it in, and that
// [toolutil.CommandsOnlyEditDecodeError] names it in when client-go could
// not decode it.
func readNoteEdit(noteID int64) noteReader {
	return noteReader{
		extra: func(resp *gl.Response, captured *gitlabclient.ResponseCapture) (toolutil.NoteExtra, error) {
			return toolutil.CapturedNoteEdit(resp, captured, noteID)
		},
		failed: func(resp *gl.Response, err error) error {
			return toolutil.CommandsOnlyEditDecodeError(resp, err, noteID)
		},
	}
}

// doThreadNote sends a request answered with one note and decodes it with
// what the captured answer adds, as read reads it: [readNote] for a read or
// a resolve, [writeNote] for a reply and [readNoteEdit] for an edit.
func doThreadNote(ctx context.Context, client *gitlabclient.Client, method, path string, body any, read noteReader) (toolutil.DiscussionThreadNoteOutput, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.DiscussionThreadNoteOutput{}, err
	}
	note := new(gl.Note)
	resp, err := client.GL().Do(req, note)
	if err != nil {
		return toolutil.DiscussionThreadNoteOutput{}, read.failed(resp, err)
	}
	extra, err := read.extra(resp, captured)
	if err != nil {
		return toolutil.DiscussionThreadNoteOutput{}, err
	}
	return toolutil.DiscussionThreadNoteOutputFromGitLab(note, extra), nil
}

// removeThreadNote sends the DELETE of one thread note.
func removeThreadNote(ctx context.Context, client *gitlabclient.Client, path string) error {
	req, err := client.GL().NewRequest(http.MethodDelete, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return err
	}
	_, err = client.GL().Do(req, nil)
	return err
}

// replyBody validates a reply under op, asks for the confirmation of a quick
// action the body carries, and builds the body.
func replyBody(ctx context.Context, op string, f ReplyFields) (*noteCreateBody, error) {
	if err := workitemrest.RequireDiscussion(op, f.DiscussionID); err != nil {
		return nil, err
	}
	if f.Body == "" {
		return nil, toolutil.ErrRequiredString(op, "body")
	}
	createdAt, err := toolutil.ParseTimeField("created_at", f.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	if confirmErr := toolutil.ConfirmQuickActions(ctx, op, f.Body); confirmErr != nil {
		return nil, confirmErr
	}
	return &noteCreateBody{Body: toolutil.NormalizeText(f.Body), CreatedAt: createdAt}, nil
}

// noteUpdateBodyFor validates an edit under op, refusing one that names
// neither a body nor a resolution, or both, as GitLab's exactly_one_of does,
// before anything is sent.
func noteUpdateBodyFor(ctx context.Context, op string, f NoteUpdateFields) (*noteUpdateBody, error) {
	if err := workitemrest.RequireDiscussion(op, f.DiscussionID); err != nil {
		return nil, err
	}
	if err := workitemrest.RequireNote(op, f.NoteID); err != nil {
		return nil, err
	}
	switch {
	case f.Body == "" && f.Resolved == nil:
		return nil, fmt.Errorf("%s: pass body to edit the note or resolved to resolve or reopen it; one of them is required", op)
	case f.Body != "" && f.Resolved != nil:
		return nil, fmt.Errorf("%s: pass either body or resolved, not both: GitLab edits a note or resolves it in one request, never both", op)
	case f.Resolved != nil:
		return &noteUpdateBody{Resolved: f.Resolved}, nil
	}
	if confirmErr := toolutil.ConfirmQuickActions(ctx, op, f.Body); confirmErr != nil {
		return nil, confirmErr
	}
	return &noteUpdateBody{Body: toolutil.NormalizeText(f.Body)}, nil
}

// wrapReply wraps a refused reply under op: a 400 is a reply to a system
// note or a body GitLab cannot save.
func wrapReply(op string, err error, verify string) error {
	if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
		return toolutil.WrapErrWithHint(op, err, hintReplyBadRequest)
	}
	return wrapCreate(op, err, verify)
}

// wrapNoteWrite wraps a refused edit or delete of a thread note under op.
func wrapNoteWrite(op string, err error, verify string) error {
	if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
		return toolutil.WrapErrWithHint(op, err, workitemrest.NotFoundHint(verify))
	}
	if toolutil.IsPermissionRefusal(err) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
		return toolutil.WrapErrWithHint(op, err, hintThreadNoteWrite)
	}
	return toolutil.WrapErrWithMessage(op, err)
}

// NoteListProject lists a page of the notes of a project work item's thread,
// through GET /projects/:id/-/work_items/:work_item_iid/discussions/:discussion_id/notes.
func NoteListProject(ctx context.Context, client *gitlabclient.Client, input NoteListInput) (NoteListOutput, error) {
	const op = "work_item_discussion_note_list"
	if err := workitemrest.RequireThread(ctx, op, workitemrest.ParamProjectID, input.ProjectID, input.WorkItemIID, input.DiscussionID); err != nil {
		return NoteListOutput{}, err
	}
	if err := input.Check(op); err != nil {
		return NoteListOutput{}, err
	}
	path := fmt.Sprintf(projectThreadNotesPathFormat, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID))
	notes, pagination, err := listThreadNotes(ctx, client, path, input.CursorPage)
	if err != nil {
		return NoteListOutput{}, wrapRead(op, err, hintProjectThread)
	}
	return NoteListOutput{Notes: notes, Pagination: pagination}, nil
}

// NoteListNamespace lists a page of the notes of a namespace work item's
// thread, through GET
// /namespaces/:id/-/work_items/:work_item_iid/discussions/:discussion_id/notes.
func NoteListNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceNoteListInput) (NamespaceNoteListOutput, error) {
	const op = "namespace_work_item_discussion_note_list"
	if err := workitemrest.RequireThread(ctx, op, workitemrest.ParamNamespaceID, input.NamespaceID, input.WorkItemIID, input.DiscussionID); err != nil {
		return NamespaceNoteListOutput{}, err
	}
	if err := input.Check(op); err != nil {
		return NamespaceNoteListOutput{}, err
	}
	path := fmt.Sprintf(namespaceThreadNotesPathFormat, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID))
	notes, pagination, err := listThreadNotes(ctx, client, path, input.CursorPage)
	if err != nil {
		return NamespaceNoteListOutput{}, wrapRead(op, err, hintNamespaceThread)
	}
	return NamespaceNoteListOutput{Notes: notes, Pagination: pagination}, nil
}

// NoteGetProject reads one note of a project work item's thread, through GET
// /projects/:id/-/work_items/:work_item_iid/discussions/:discussion_id/notes/:note_id.
func NoteGetProject(ctx context.Context, client *gitlabclient.Client, input NoteGetInput) (NoteOutput, error) {
	const op = "work_item_discussion_note_get"
	if err := workitemrest.RequireThreadNote(ctx, op, workitemrest.ParamProjectID, input.ProjectID, input.WorkItemIID, input.DiscussionID, input.NoteID); err != nil {
		return NoteOutput{}, err
	}
	path := fmt.Sprintf(projectThreadNotePathFormat, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID), input.NoteID)
	out, err := doThreadNote(ctx, client, http.MethodGet, path, nil, readNote)
	if err != nil {
		return NoteOutput{}, wrapRead(op, err, hintProjectThreadNote)
	}
	return NoteOutput(out), nil
}

// NoteGetNamespace reads one note of a namespace work item's thread, through
// GET /namespaces/:id/-/work_items/:work_item_iid/discussions/:discussion_id/notes/:note_id.
func NoteGetNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceNoteGetInput) (NamespaceNoteOutput, error) {
	const op = "namespace_work_item_discussion_note_get"
	if err := workitemrest.RequireThreadNote(ctx, op, workitemrest.ParamNamespaceID, input.NamespaceID, input.WorkItemIID, input.DiscussionID, input.NoteID); err != nil {
		return NamespaceNoteOutput{}, err
	}
	path := fmt.Sprintf(namespaceThreadNotePathFormat, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID), input.NoteID)
	out, err := doThreadNote(ctx, client, http.MethodGet, path, nil, readNote)
	if err != nil {
		return NamespaceNoteOutput{}, wrapRead(op, err, hintNamespaceThreadNote)
	}
	return NamespaceNoteOutput(out), nil
}

// NoteCreateProject replies to a thread of a project's work item, through
// POST /projects/:id/-/work_items/:work_item_iid/discussions/:discussion_id/notes.
func NoteCreateProject(ctx context.Context, client *gitlabclient.Client, input NoteCreateInput) (NoteOutput, error) {
	const op = "work_item_discussion_note_create"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamProjectID, input.ProjectID, input.WorkItemIID); err != nil {
		return NoteOutput{}, err
	}
	body, err := replyBody(ctx, op, input.ReplyFields)
	if err != nil {
		return NoteOutput{}, err
	}
	path := fmt.Sprintf(projectThreadNotesPathFormat, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID))
	out, err := doThreadNote(ctx, client, http.MethodPost, path, body, writeNote)
	if err != nil {
		return NoteOutput{}, wrapReply(op, err, hintProjectThread)
	}
	return NoteOutput(out), nil
}

// NoteCreateNamespace replies to a thread of a namespace's work item, through
// POST /namespaces/:id/-/work_items/:work_item_iid/discussions/:discussion_id/notes.
func NoteCreateNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceNoteCreateInput) (NamespaceNoteOutput, error) {
	const op = "namespace_work_item_discussion_note_create"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamNamespaceID, input.NamespaceID, input.WorkItemIID); err != nil {
		return NamespaceNoteOutput{}, err
	}
	body, err := replyBody(ctx, op, input.ReplyFields)
	if err != nil {
		return NamespaceNoteOutput{}, err
	}
	path := fmt.Sprintf(namespaceThreadNotesPathFormat, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID))
	out, err := doThreadNote(ctx, client, http.MethodPost, path, body, writeNote)
	if err != nil {
		return NamespaceNoteOutput{}, wrapReply(op, err, hintNamespaceThread)
	}
	return NamespaceNoteOutput(out), nil
}

// NoteUpdateProject edits or resolves a note of a project work item's thread,
// through PUT /projects/:id/-/work_items/:work_item_iid/discussions/:discussion_id/notes/:note_id.
func NoteUpdateProject(ctx context.Context, client *gitlabclient.Client, input NoteUpdateInput) (NoteOutput, error) {
	const op = "work_item_discussion_note_update"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamProjectID, input.ProjectID, input.WorkItemIID); err != nil {
		return NoteOutput{}, err
	}
	body, err := noteUpdateBodyFor(ctx, op, input.NoteUpdateFields)
	if err != nil {
		return NoteOutput{}, err
	}
	path := fmt.Sprintf(projectThreadNotePathFormat, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID), input.NoteID)
	out, err := doThreadNote(ctx, client, http.MethodPut, path, body, body.reader(input.NoteID))
	if err != nil {
		return NoteOutput{}, wrapNoteWrite(op, err, hintProjectThreadNote)
	}
	return NoteOutput(out), nil
}

// NoteUpdateNamespace edits or resolves a note of a namespace work item's
// thread, through PUT
// /namespaces/:id/-/work_items/:work_item_iid/discussions/:discussion_id/notes/:note_id.
func NoteUpdateNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceNoteUpdateInput) (NamespaceNoteOutput, error) {
	const op = "namespace_work_item_discussion_note_update"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamNamespaceID, input.NamespaceID, input.WorkItemIID); err != nil {
		return NamespaceNoteOutput{}, err
	}
	body, err := noteUpdateBodyFor(ctx, op, input.NoteUpdateFields)
	if err != nil {
		return NamespaceNoteOutput{}, err
	}
	path := fmt.Sprintf(namespaceThreadNotePathFormat, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID), input.NoteID)
	out, err := doThreadNote(ctx, client, http.MethodPut, path, body, body.reader(input.NoteID))
	if err != nil {
		return NamespaceNoteOutput{}, wrapNoteWrite(op, err, hintNamespaceThreadNote)
	}
	return NamespaceNoteOutput(out), nil
}

// NoteDeleteProject deletes a note of a project work item's thread, through
// DELETE /projects/:id/-/work_items/:work_item_iid/discussions/:discussion_id/notes/:note_id.
func NoteDeleteProject(ctx context.Context, client *gitlabclient.Client, input NoteDeleteInput) error {
	const op = "work_item_discussion_note_delete"
	if err := workitemrest.RequireThreadNote(ctx, op, workitemrest.ParamProjectID, input.ProjectID, input.WorkItemIID, input.DiscussionID, input.NoteID); err != nil {
		return err
	}
	path := fmt.Sprintf(projectThreadNotePathFormat, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID), input.NoteID)
	if err := removeThreadNote(ctx, client, path); err != nil {
		return wrapNoteWrite(op, err, hintProjectThreadNote)
	}
	return nil
}

// NoteDeleteNamespace deletes a note of a namespace work item's thread,
// through DELETE
// /namespaces/:id/-/work_items/:work_item_iid/discussions/:discussion_id/notes/:note_id.
func NoteDeleteNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceNoteDeleteInput) error {
	const op = "namespace_work_item_discussion_note_delete"
	if err := workitemrest.RequireThreadNote(ctx, op, workitemrest.ParamNamespaceID, input.NamespaceID, input.WorkItemIID, input.DiscussionID, input.NoteID); err != nil {
		return err
	}
	path := fmt.Sprintf(namespaceThreadNotePathFormat, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID, gl.PathEscape(input.DiscussionID), input.NoteID)
	if err := removeThreadNote(ctx, client, path); err != nil {
		return wrapNoteWrite(op, err, hintNamespaceThreadNote)
	}
	return nil
}
