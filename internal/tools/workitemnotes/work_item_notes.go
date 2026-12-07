// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemnotes

import (
	"context"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/workitemrest"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of a work item's notes, with the escaped project or namespace,
// the work item's IID and, in the second of each pair, the note's ID in
// their segments (lib/api/work_items/notes.rb). client-go models none of
// them, so every request is built here.
const (
	projectNotesPathFormat   = "projects/%s/-/work_items/%d/notes"
	projectNotePathFormat    = "projects/%s/-/work_items/%d/notes/%d"
	namespaceNotesPathFormat = "namespaces/%s/-/work_items/%d/notes"
	namespaceNotePathFormat  = "namespaces/%s/-/work_items/%d/notes/%d"
)

// The hints a refused note request carries.
const (
	hintProjectWorkItem   = "verify project_id and work_item_iid with issue.work_item_list (the work item's iid, as its URL shows it)"
	hintNamespaceWorkItem = "verify namespace_id (a namespace ID, or the full path of a group or a project) and work_item_iid with issue.work_item_list"
	hintNoteWrite         = "only the note's author can edit it and its author or a Maintainer delete it, and a system note cannot be changed; verify note_id with the note list of the same work item"
	hintNoteCreate        = "commenting needs a role that can read the work item and create notes on it (an internal note asks for more than a public one), and GitLab refuses a note whose quick actions the token's scopes do not allow"
)

// NoteOutput is a note of a work item, read through the work item REST API:
// a type of its own over [toolutil.NoteOutput], so the Markdown registry
// renders it with next steps naming the project actions.
type NoteOutput toolutil.NoteOutput

// NamespaceNoteOutput is the same note read through a namespace, so its card
// names the namespace actions.
type NamespaceNoteOutput toolutil.NoteOutput

// ListOutput is one page of a project work item's notes. GitLab pages it by
// cursor, so its successor is the pagination block's next_page_token.
type ListOutput struct {
	toolutil.HintableOutput
	Notes      []NoteOutput              `json:"notes"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// NamespaceListOutput is one page of the notes of a namespace's work item.
type NamespaceListOutput struct {
	toolutil.HintableOutput
	Notes      []NoteOutput              `json:"notes"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListFilters are the filter and order every notes listing takes.
type ListFilters struct {
	ActivityFilter string `json:"activity_filter,omitempty" jsonschema:"Which notes to list: all_notes (GitLab's default), only_comments or only_activity (system notes alone)"`
	OrderBy        string `json:"order_by,omitempty"        jsonschema:"Field to order the notes by: created_at (GitLab's default) or updated_at"`
	Sort           string `json:"sort,omitempty"            jsonschema:"Sort direction: asc (GitLab's default) or desc"`
}

// ListInput names the project work item whose notes are listed.
type ListInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded full path,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the project,required"`
	ListFilters
	workitemrest.CursorPage
}

// NamespaceListInput names the namespace work item whose notes are listed.
type NamespaceListInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id"  jsonschema:"Namespace ID, or the URL-encoded full path of a group, a project or a user namespace,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the namespace,required"`
	ListFilters
	workitemrest.CursorPage
}

// GetInput names one note of a project's work item.
type GetInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded full path,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the project,required"`
	NoteID      int64                `json:"note_id"       jsonschema:"ID of the note,required"`
}

// NamespaceGetInput names one note of a namespace's work item.
type NamespaceGetInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id"  jsonschema:"Namespace ID, or the URL-encoded full path of a group, a project or a user namespace,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the namespace,required"`
	NoteID      int64                `json:"note_id"       jsonschema:"ID of the note,required"`
}

// CreateFields are what a new note carries.
type CreateFields struct {
	Body      string `json:"body"                 jsonschema:"Content of the note (Markdown supported),required"`
	Internal  *bool  `json:"internal,omitempty"   jsonschema:"Mark the note internal, visible only to members whose role lets them read internal notes (GitLab's default: false)"`
	CreatedAt string `json:"created_at,omitempty" jsonschema:"Backdate the note to this RFC 3339 timestamp (e.g. 2026-01-15T10:00:00Z). GitLab applies it only for an administrator or an owner of the project or group, and ignores it otherwise"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with a quick action GitLab runs when it saves the text, such as /unassign or /remove_parent. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// CreateInput describes a note to add to a project's work item.
type CreateInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded full path,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the project,required"`
	CreateFields
}

// NamespaceCreateInput describes a note to add to a namespace's work item.
type NamespaceCreateInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id"  jsonschema:"Namespace ID, or the URL-encoded full path of a group, a project or a user namespace,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the namespace,required"`
	CreateFields
}

// UpdateFields are what an edit of a note carries.
type UpdateFields struct {
	NoteID int64  `json:"note_id" jsonschema:"ID of the note to edit,required"`
	Body   string `json:"body"    jsonschema:"New content of the note (Markdown supported), which replaces the whole body,required"`
	// Confirm is declared for the reason [CreateFields] gives.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with a quick action GitLab runs when it saves the text, such as /unassign or /remove_parent. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// UpdateInput names a note of a project's work item and its new content.
type UpdateInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded full path,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the project,required"`
	UpdateFields
}

// NamespaceUpdateInput names a note of a namespace's work item and its new
// content.
type NamespaceUpdateInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id"  jsonschema:"Namespace ID, or the URL-encoded full path of a group, a project or a user namespace,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the namespace,required"`
	UpdateFields
}

// DeleteInput names the note of a project's work item to delete.
type DeleteInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded full path,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the project,required"`
	NoteID      int64                `json:"note_id"       jsonschema:"ID of the note to delete,required"`
}

// NamespaceDeleteInput names the note of a namespace's work item to delete.
type NamespaceDeleteInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id"  jsonschema:"Namespace ID, or the URL-encoded full path of a group, a project or a user namespace,required"`
	WorkItemIID int64                `json:"work_item_iid" jsonschema:"Internal ID (iid) of the work item in the namespace,required"`
	NoteID      int64                `json:"note_id"       jsonschema:"ID of the note to delete,required"`
}

// listQuery is the query of a notes listing: the filter, the order, the
// sort, the per_page and a bare cursor, each left out when empty so GitLab
// applies its default.
type listQuery struct {
	ActivityFilter string `url:"activity_filter,omitempty" json:"activity_filter,omitempty"`
	OrderBy        string `url:"order_by,omitempty"        json:"order_by,omitempty"`
	Sort           string `url:"sort,omitempty"            json:"sort,omitempty"`
	PerPage        int    `url:"per_page,omitempty"        json:"per_page,omitempty"`
	Cursor         string `url:"cursor,omitempty"          json:"cursor,omitempty"`
}

// createBody is the POST body of a note.
type createBody struct {
	Body      string     `json:"body"`
	Internal  *bool      `json:"internal,omitempty"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
}

// updateBody is the PUT body of a note.
type updateBody struct {
	Body string `json:"body"`
}

// newListQuery maps the filters and the page onto the query.
func newListQuery(f ListFilters, page workitemrest.CursorPage) listQuery {
	return listQuery{
		ActivityFilter: f.ActivityFilter, OrderBy: f.OrderBy, Sort: f.Sort,
		PerPage: page.PerPage, Cursor: page.Cursor(),
	}
}

// listNotes sends a listing to path and decodes the page with what the
// captured answer adds to each note.
func listNotes(ctx context.Context, client *gitlabclient.Client, path string, query listQuery, page workitemrest.CursorPage) ([]NoteOutput, toolutil.PaginationOutput, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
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
		out = append(out, NoteOutput(toolutil.NoteOutputFromGitLab(note, extras[i])))
	}
	return out, toolutil.PaginationFromResponse(resp), nil
}

// noteReader reads the answer to a request for one note: extra reads what
// the captured answer adds to client-go's decode, given the response it came
// with, and failed is what the request returns when client-go's call failed
// on that response, given its error.
type noteReader struct {
	extra  func(*gl.Response, *gitlabclient.ResponseCapture) (toolutil.NoteExtra, error)
	failed func(*gl.Response, error) error
}

// readNote is the noteReader of a read, which GitLab answers with the note
// alone: only a write can be answered with the commands-only 202, so a read
// never reads one, and a failed read is client-go's error as it is.
var readNote = noteReader{
	extra: func(_ *gl.Response, captured *gitlabclient.ResponseCapture) (toolutil.NoteExtra, error) {
		return toolutil.CapturedNote(captured)
	},
	failed: func(_ *gl.Response, err error) error { return err },
}

// writeNote is the noteReader of a create, which GitLab answers with its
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

// doNote sends a request answered with one note and decodes it with what the
// captured answer adds, as read reads it: [readNote] for a read, [writeNote]
// for a create and [readNoteEdit] for an edit.
func doNote(ctx context.Context, client *gitlabclient.Client, method, path string, body any, read noteReader) (toolutil.NoteOutput, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.NoteOutput{}, err
	}
	note := new(gl.Note)
	resp, err := client.GL().Do(req, note)
	if err != nil {
		return toolutil.NoteOutput{}, read.failed(resp, err)
	}
	extra, err := read.extra(resp, captured)
	if err != nil {
		return toolutil.NoteOutput{}, err
	}
	return toolutil.NoteOutputFromGitLab(note, extra), nil
}

// removeNote sends the DELETE of one note.
func removeNote(ctx context.Context, client *gitlabclient.Client, path string) error {
	req, err := client.GL().NewRequest(http.MethodDelete, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return err
	}
	_, err = client.GL().Do(req, nil)
	return err
}

// createBodyFor validates a new note's fields under op, asks for the
// confirmation of a quick action the body carries, and builds the body.
func createBodyFor(ctx context.Context, op string, f CreateFields) (*createBody, error) {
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
	return &createBody{Body: toolutil.NormalizeText(f.Body), Internal: f.Internal, CreatedAt: createdAt}, nil
}

// updateBodyFor validates an edit under op, asks for the confirmation of a
// quick action the body carries, and builds the body.
func updateBodyFor(ctx context.Context, op string, f UpdateFields) (*updateBody, error) {
	if err := workitemrest.RequireNote(op, f.NoteID); err != nil {
		return nil, err
	}
	if f.Body == "" {
		return nil, toolutil.ErrRequiredString(op, "body")
	}
	if confirmErr := toolutil.ConfirmQuickActions(ctx, op, f.Body); confirmErr != nil {
		return nil, confirmErr
	}
	return &updateBody{Body: toolutil.NormalizeText(f.Body)}, nil
}

// wrapRead wraps a refused read under op, a 404 with the hint naming what to
// verify and the flag.
func wrapRead(op string, err error, verify string) error {
	return toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, workitemrest.NotFoundHint(verify))
}

// wrapCreate wraps a refused create under op: a 404 names the work item and
// the flag, a permission refusal the roles the route needs.
func wrapCreate(op string, err error, verify string) error {
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err, hintNoteCreate)
	}
	return wrapRead(op, err, verify)
}

// wrapWrite wraps a refused update or delete of one note under op.
func wrapWrite(op string, err error) error {
	if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
		return toolutil.WrapErrWithHint(op, err, workitemrest.NotFoundHint(hintNoteWrite))
	}
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err, hintNoteWrite)
	}
	return toolutil.WrapErrWithMessage(op, err)
}

// ListProject lists a page of a project work item's notes, through GET
// /projects/:id/-/work_items/:work_item_iid/notes.
func ListProject(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	const op = "work_item_note_list"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamProjectID, input.ProjectID, input.WorkItemIID); err != nil {
		return ListOutput{}, err
	}
	if err := input.Check(op); err != nil {
		return ListOutput{}, err
	}
	path := fmt.Sprintf(projectNotesPathFormat, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID)
	notes, pagination, err := listNotes(ctx, client, path, newListQuery(input.ListFilters, input.CursorPage), input.CursorPage)
	if err != nil {
		return ListOutput{}, wrapRead(op, err, hintProjectWorkItem)
	}
	return ListOutput{Notes: notes, Pagination: pagination}, nil
}

// ListNamespace lists a page of a namespace work item's notes, through GET
// /namespaces/:id/-/work_items/:work_item_iid/notes.
func ListNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceListInput) (NamespaceListOutput, error) {
	const op = "namespace_work_item_note_list"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamNamespaceID, input.NamespaceID, input.WorkItemIID); err != nil {
		return NamespaceListOutput{}, err
	}
	if err := input.Check(op); err != nil {
		return NamespaceListOutput{}, err
	}
	path := fmt.Sprintf(namespaceNotesPathFormat, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID)
	notes, pagination, err := listNotes(ctx, client, path, newListQuery(input.ListFilters, input.CursorPage), input.CursorPage)
	if err != nil {
		return NamespaceListOutput{}, wrapRead(op, err, hintNamespaceWorkItem)
	}
	return NamespaceListOutput{Notes: notes, Pagination: pagination}, nil
}

// GetProject reads one note of a project's work item, through GET
// /projects/:id/-/work_items/:work_item_iid/notes/:note_id.
func GetProject(ctx context.Context, client *gitlabclient.Client, input GetInput) (NoteOutput, error) {
	const op = "work_item_note_get"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamProjectID, input.ProjectID, input.WorkItemIID); err != nil {
		return NoteOutput{}, err
	}
	if err := workitemrest.RequireNote(op, input.NoteID); err != nil {
		return NoteOutput{}, err
	}
	path := fmt.Sprintf(projectNotePathFormat, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID, input.NoteID)
	out, err := doNote(ctx, client, http.MethodGet, path, nil, readNote)
	if err != nil {
		return NoteOutput{}, wrapRead(op, err, "verify note_id with issue.work_item_note_list")
	}
	return NoteOutput(out), nil
}

// GetNamespace reads one note of a namespace's work item, through GET
// /namespaces/:id/-/work_items/:work_item_iid/notes/:note_id.
func GetNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceGetInput) (NamespaceNoteOutput, error) {
	const op = "namespace_work_item_note_get"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamNamespaceID, input.NamespaceID, input.WorkItemIID); err != nil {
		return NamespaceNoteOutput{}, err
	}
	if err := workitemrest.RequireNote(op, input.NoteID); err != nil {
		return NamespaceNoteOutput{}, err
	}
	path := fmt.Sprintf(namespaceNotePathFormat, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID, input.NoteID)
	out, err := doNote(ctx, client, http.MethodGet, path, nil, readNote)
	if err != nil {
		return NamespaceNoteOutput{}, wrapRead(op, err, "verify note_id with issue.namespace_work_item_note_list")
	}
	return NamespaceNoteOutput(out), nil
}

// CreateProject adds a note to a project's work item, through POST
// /projects/:id/-/work_items/:work_item_iid/notes. A quick action the body
// carries is confirmed before anything is sent, as on every other note.
func CreateProject(ctx context.Context, client *gitlabclient.Client, input CreateInput) (NoteOutput, error) {
	const op = "work_item_note_create"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamProjectID, input.ProjectID, input.WorkItemIID); err != nil {
		return NoteOutput{}, err
	}
	body, err := createBodyFor(ctx, op, input.CreateFields)
	if err != nil {
		return NoteOutput{}, err
	}
	path := fmt.Sprintf(projectNotesPathFormat, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID)
	out, err := doNote(ctx, client, http.MethodPost, path, body, writeNote)
	if err != nil {
		return NoteOutput{}, wrapCreate(op, err, hintProjectWorkItem)
	}
	return NoteOutput(out), nil
}

// CreateNamespace adds a note to a namespace's work item, through POST
// /namespaces/:id/-/work_items/:work_item_iid/notes.
func CreateNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceCreateInput) (NamespaceNoteOutput, error) {
	const op = "namespace_work_item_note_create"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamNamespaceID, input.NamespaceID, input.WorkItemIID); err != nil {
		return NamespaceNoteOutput{}, err
	}
	body, err := createBodyFor(ctx, op, input.CreateFields)
	if err != nil {
		return NamespaceNoteOutput{}, err
	}
	path := fmt.Sprintf(namespaceNotesPathFormat, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID)
	out, err := doNote(ctx, client, http.MethodPost, path, body, writeNote)
	if err != nil {
		return NamespaceNoteOutput{}, wrapCreate(op, err, hintNamespaceWorkItem)
	}
	return NamespaceNoteOutput(out), nil
}

// UpdateProject replaces the body of a note of a project's work item,
// through PUT /projects/:id/-/work_items/:work_item_iid/notes/:note_id.
func UpdateProject(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (NoteOutput, error) {
	const op = "work_item_note_update"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamProjectID, input.ProjectID, input.WorkItemIID); err != nil {
		return NoteOutput{}, err
	}
	body, err := updateBodyFor(ctx, op, input.UpdateFields)
	if err != nil {
		return NoteOutput{}, err
	}
	path := fmt.Sprintf(projectNotePathFormat, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID, input.NoteID)
	out, err := doNote(ctx, client, http.MethodPut, path, body, readNoteEdit(input.NoteID))
	if err != nil {
		return NoteOutput{}, wrapWrite(op, err)
	}
	return NoteOutput(out), nil
}

// UpdateNamespace replaces the body of a note of a namespace's work item,
// through PUT /namespaces/:id/-/work_items/:work_item_iid/notes/:note_id.
func UpdateNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceUpdateInput) (NamespaceNoteOutput, error) {
	const op = "namespace_work_item_note_update"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamNamespaceID, input.NamespaceID, input.WorkItemIID); err != nil {
		return NamespaceNoteOutput{}, err
	}
	body, err := updateBodyFor(ctx, op, input.UpdateFields)
	if err != nil {
		return NamespaceNoteOutput{}, err
	}
	path := fmt.Sprintf(namespaceNotePathFormat, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID, input.NoteID)
	out, err := doNote(ctx, client, http.MethodPut, path, body, readNoteEdit(input.NoteID))
	if err != nil {
		return NamespaceNoteOutput{}, wrapWrite(op, err)
	}
	return NamespaceNoteOutput(out), nil
}

// DeleteProject deletes a note of a project's work item, through DELETE
// /projects/:id/-/work_items/:work_item_iid/notes/:note_id.
func DeleteProject(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	const op = "work_item_note_delete"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamProjectID, input.ProjectID, input.WorkItemIID); err != nil {
		return err
	}
	if err := workitemrest.RequireNote(op, input.NoteID); err != nil {
		return err
	}
	path := fmt.Sprintf(projectNotePathFormat, gl.PathEscape(input.ProjectID.String()), input.WorkItemIID, input.NoteID)
	if err := removeNote(ctx, client, path); err != nil {
		return wrapWrite(op, err)
	}
	return nil
}

// DeleteNamespace deletes a note of a namespace's work item, through DELETE
// /namespaces/:id/-/work_items/:work_item_iid/notes/:note_id.
func DeleteNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceDeleteInput) error {
	const op = "namespace_work_item_note_delete"
	if err := workitemrest.RequireTarget(ctx, op, workitemrest.ParamNamespaceID, input.NamespaceID, input.WorkItemIID); err != nil {
		return err
	}
	if err := workitemrest.RequireNote(op, input.NoteID); err != nil {
		return err
	}
	path := fmt.Sprintf(namespaceNotePathFormat, gl.PathEscape(input.NamespaceID.String()), input.WorkItemIID, input.NoteID)
	if err := removeNote(ctx, client, path); err != nil {
		return wrapWrite(op, err)
	}
	return nil
}
