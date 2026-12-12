// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package vulnerabilities

import (
	"context"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two routes of a vulnerability's notes, with the project's escaped ID or
// path and the vulnerability's numeric ID in their segments, and the note's
// ID in the second. GitLab mounts them from lib/api/notes.rb for every
// noteable type, Vulnerability among them in its Enterprise Edition, and
// client-go's NotesService models the issue's, the merge request's, the
// snippet's and the epic's and not the vulnerability's, so every request is
// built here.
const (
	notesPathFormat = "projects/%s/vulnerabilities/%d/notes"
	notePathFormat  = "projects/%s/vulnerabilities/%d/notes/%d"
)

// The hints a refused note request carries.
const (
	notesNotFoundHint = "verify project_id and vulnerability_id with vulnerability.list (the vulnerability must belong to the project); reading a vulnerability's notes needs the Developer role and an Ultimate license"
	noteNotFoundHint  = "verify note_id with vulnerability.note_list"
	noteWriteHint     = "only the note's author can edit it and its author or a Maintainer delete it; system notes cannot be changed. Verify note_id with vulnerability.note_list"
)

// NoteOutput is a vulnerability note: a type of its own over
// [toolutil.NoteOutput], the REST note shape the note packages share, so the
// Markdown registry renders it under its own title.
type NoteOutput toolutil.NoteOutput

// NoteListOutput holds a page of a vulnerability's notes.
type NoteListOutput struct {
	toolutil.HintableOutput
	Notes      []NoteOutput              `json:"notes"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// NoteListInput names the vulnerability whose notes are listed, with the
// filter, order and page GitLab's notes route takes.
type NoteListInput struct {
	ProjectID       toolutil.StringOrInt `json:"project_id"                jsonschema:"ID or URL-encoded path of the project the vulnerability belongs to,required"`
	VulnerabilityID toolutil.StringOrInt `json:"vulnerability_id"          jsonschema:"Numeric ID of the vulnerability, or its global ID (gid://gitlab/Vulnerability/42) as vulnerability.list and vulnerability.get answer it,required"`
	ActivityFilter  string               `json:"activity_filter,omitempty" jsonschema:"Which notes to list: all_notes (GitLab's default), only_comments or only_activity (system notes alone)"`
	OrderBy         string               `json:"order_by,omitempty"        jsonschema:"Field to order the notes by: created_at (GitLab's default) or updated_at"`
	Sort            string               `json:"sort,omitempty"            jsonschema:"Sort direction: desc (GitLab's default) or asc"`
	toolutil.PaginationInput
}

// NoteGetInput names one note of a vulnerability.
type NoteGetInput struct {
	ProjectID       toolutil.StringOrInt `json:"project_id"       jsonschema:"ID or URL-encoded path of the project the vulnerability belongs to,required"`
	VulnerabilityID toolutil.StringOrInt `json:"vulnerability_id" jsonschema:"Numeric ID of the vulnerability, or its global ID (gid://gitlab/Vulnerability/42) as vulnerability.list and vulnerability.get answer it,required"`
	NoteID          int64                `json:"note_id"          jsonschema:"ID of the note,required"`
}

// NoteCreateInput describes the comment to add to a vulnerability.
type NoteCreateInput struct {
	ProjectID       toolutil.StringOrInt `json:"project_id"           jsonschema:"ID or URL-encoded path of the project the vulnerability belongs to,required"`
	VulnerabilityID toolutil.StringOrInt `json:"vulnerability_id"     jsonschema:"Numeric ID of the vulnerability, or its global ID (gid://gitlab/Vulnerability/42) as vulnerability.list and vulnerability.get answer it,required"`
	Body            string               `json:"body"                 jsonschema:"Content of the note (Markdown supported), up to 1,000,000 characters,required"`
	CreatedAt       string               `json:"created_at,omitempty" jsonschema:"Backdate the note to this RFC 3339 timestamp (e.g. 2026-01-15T10:00:00Z), on or after 1970-01-01. Requires administrator or project/group owner rights"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with a quick action GitLab runs when it saves the text, such as /unassign or /remove_parent. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// NoteUpdateInput names the note to edit and its new content.
type NoteUpdateInput struct {
	ProjectID       toolutil.StringOrInt `json:"project_id"       jsonschema:"ID or URL-encoded path of the project the vulnerability belongs to,required"`
	VulnerabilityID toolutil.StringOrInt `json:"vulnerability_id" jsonschema:"Numeric ID of the vulnerability, or its global ID (gid://gitlab/Vulnerability/42) as vulnerability.list and vulnerability.get answer it,required"`
	NoteID          int64                `json:"note_id"          jsonschema:"ID of the note to edit,required"`
	Body            string               `json:"body"             jsonschema:"New content of the note (Markdown supported), which replaces the whole body,required"`
	// Confirm is declared for the reason [NoteCreateInput] gives.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with a quick action GitLab runs when it saves the text, such as /unassign or /remove_parent. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// NoteDeleteInput names the note to delete.
type NoteDeleteInput struct {
	ProjectID       toolutil.StringOrInt `json:"project_id"       jsonschema:"ID or URL-encoded path of the project the vulnerability belongs to,required"`
	VulnerabilityID toolutil.StringOrInt `json:"vulnerability_id" jsonschema:"Numeric ID of the vulnerability, or its global ID (gid://gitlab/Vulnerability/42) as vulnerability.list and vulnerability.get answer it,required"`
	NoteID          int64                `json:"note_id"          jsonschema:"ID of the note to delete,required"`
}

// noteListQuery is the query of the notes listing: client-go's ListOptions,
// which carries the page, the order and the sort, and the activity filter it
// does not model, each only when the caller set it.
type noteListQuery struct {
	gl.ListOptions
	ActivityFilter string `url:"activity_filter,omitempty" json:"activity_filter,omitempty"`
}

// noteCreateBody is the POST body of a note. It carries no internal flag:
// GitLab refuses an internal note on any noteable that is neither an issuable
// nor a wiki page (Note#ensure_noteable_can_have_confidential_note,
// app/models/note.rb), and a vulnerability is neither, so the flag either
// fails the create or, for a caller who may not mark notes internal, is
// dropped.
type noteCreateBody struct {
	Body      string     `json:"body"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
}

// noteUpdateBody is the PUT body of a note.
type noteUpdateBody struct {
	Body string `json:"body"`
}

// noteTarget holds the project and the vulnerability a note action names,
// read once and refused, naming the parameter, before any request.
type noteTarget struct {
	project string
	id      int64
}

// requireNoteTarget validates the project and the vulnerability of a note
// action.
func requireNoteTarget(ctx context.Context, op string, projectID, vulnerabilityID toolutil.StringOrInt) (noteTarget, error) {
	if err := ctx.Err(); err != nil {
		return noteTarget{}, err
	}
	if projectID == "" {
		return noteTarget{}, toolutil.ErrRequiredString(op, "project_id")
	}
	id, err := vulnerabilityRESTID(op, vulnerabilityID)
	if err != nil {
		return noteTarget{}, err
	}
	return noteTarget{project: gl.PathEscape(string(projectID)), id: id}, nil
}

// requireNote validates a note action that names one note.
func requireNote(ctx context.Context, op string, projectID, vulnerabilityID toolutil.StringOrInt, noteID int64) (noteTarget, error) {
	target, err := requireNoteTarget(ctx, op, projectID, vulnerabilityID)
	if err != nil {
		return noteTarget{}, err
	}
	if noteID <= 0 {
		return noteTarget{}, toolutil.ErrRequiredInt64(op, "note_id")
	}
	return target, nil
}

// doNote sends a request answered with one note and decodes it with what the
// captured answer adds.
func doNote(ctx context.Context, client *gitlabclient.Client, method, path string, body any) (NoteOutput, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return NoteOutput{}, err
	}
	note := new(gl.Note)
	if _, err = client.GL().Do(req, note); err != nil {
		return NoteOutput{}, err
	}
	extra, err := toolutil.CapturedNote(captured)
	if err != nil {
		return NoteOutput{}, err
	}
	return NoteOutput(toolutil.NoteOutputFromGitLab(note, extra)), nil
}

// ListNotes lists a page of a vulnerability's notes, through GET
// /projects/:id/vulnerabilities/:noteable_id/notes.
func ListNotes(ctx context.Context, client *gitlabclient.Client, input NoteListInput) (NoteListOutput, error) {
	const op = "vulnerability_note_list"
	target, err := requireNoteTarget(ctx, op, input.ProjectID, input.VulnerabilityID)
	if err != nil {
		return NoteListOutput{}, err
	}
	query := &noteListQuery{ActivityFilter: input.ActivityFilter}
	toolutil.ApplyListOptions(&query.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	query.OrderBy = input.OrderBy
	query.Sort = input.Sort
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(notesPathFormat, target.project, target.id), query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return NoteListOutput{}, toolutil.WrapErr(op, err)
	}
	var notes []*gl.Note
	resp, err := client.GL().Do(req, &notes)
	if err != nil {
		return NoteListOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, notesNotFoundHint)
	}
	extras, err := toolutil.CapturedNotes(captured, len(notes))
	if err != nil {
		return NoteListOutput{}, toolutil.WrapErr(op, err)
	}
	out := NoteListOutput{Notes: make([]NoteOutput, 0, len(notes)), Pagination: toolutil.PaginationFromResponse(resp)}
	for i, note := range notes {
		out.Notes = append(out.Notes, NoteOutput(toolutil.NoteOutputFromGitLab(note, extras[i])))
	}
	return out, nil
}

// GetNote reads one note of a vulnerability, through GET
// /projects/:id/vulnerabilities/:noteable_id/notes/:note_id.
func GetNote(ctx context.Context, client *gitlabclient.Client, input NoteGetInput) (NoteOutput, error) {
	const op = "vulnerability_note_get"
	target, err := requireNote(ctx, op, input.ProjectID, input.VulnerabilityID, input.NoteID)
	if err != nil {
		return NoteOutput{}, err
	}
	out, err := doNote(ctx, client, http.MethodGet, fmt.Sprintf(notePathFormat, target.project, target.id, input.NoteID), nil)
	if err != nil {
		return NoteOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, noteNotFoundHint)
	}
	return out, nil
}

// CreateNote adds a comment to a vulnerability, through POST
// /projects/:id/vulnerabilities/:noteable_id/notes. A quick action the body
// carries is confirmed before anything is sent, as on every other note.
func CreateNote(ctx context.Context, client *gitlabclient.Client, input NoteCreateInput) (NoteOutput, error) {
	const op = "vulnerability_note_create"
	target, err := requireNoteTarget(ctx, op, input.ProjectID, input.VulnerabilityID)
	if err != nil {
		return NoteOutput{}, err
	}
	if input.Body == "" {
		return NoteOutput{}, toolutil.ErrRequiredString(op, "body")
	}
	createdAt, err := toolutil.ParseTimeField("created_at", input.CreatedAt)
	if err != nil {
		return NoteOutput{}, fmt.Errorf("%s: %w", op, err)
	}
	if confirmErr := toolutil.ConfirmQuickActions(ctx, op, input.Body); confirmErr != nil {
		return NoteOutput{}, confirmErr
	}
	body := &noteCreateBody{Body: toolutil.NormalizeText(input.Body), CreatedAt: createdAt}
	out, err := doNote(ctx, client, http.MethodPost, fmt.Sprintf(notesPathFormat, target.project, target.id), body)
	if err != nil {
		return NoteOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, notesNotFoundHint)
	}
	return out, nil
}

// UpdateNote replaces the body of a vulnerability note, through PUT
// /projects/:id/vulnerabilities/:noteable_id/notes/:note_id.
func UpdateNote(ctx context.Context, client *gitlabclient.Client, input NoteUpdateInput) (NoteOutput, error) {
	const op = "vulnerability_note_update"
	target, err := requireNote(ctx, op, input.ProjectID, input.VulnerabilityID, input.NoteID)
	if err != nil {
		return NoteOutput{}, err
	}
	if input.Body == "" {
		return NoteOutput{}, toolutil.ErrRequiredString(op, "body")
	}
	if confirmErr := toolutil.ConfirmQuickActions(ctx, op, input.Body); confirmErr != nil {
		return NoteOutput{}, confirmErr
	}
	body := &noteUpdateBody{Body: toolutil.NormalizeText(input.Body)}
	out, err := doNote(ctx, client, http.MethodPut, fmt.Sprintf(notePathFormat, target.project, target.id, input.NoteID), body)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return NoteOutput{}, toolutil.WrapErrWithHint(op, err, noteWriteHint)
		}
		return NoteOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	return out, nil
}

// DeleteNote deletes a vulnerability note, through DELETE
// /projects/:id/vulnerabilities/:noteable_id/notes/:note_id.
func DeleteNote(ctx context.Context, client *gitlabclient.Client, input NoteDeleteInput) error {
	const op = "vulnerability_note_delete"
	target, err := requireNote(ctx, op, input.ProjectID, input.VulnerabilityID, input.NoteID)
	if err != nil {
		return err
	}
	req, err := client.GL().NewRequest(http.MethodDelete, fmt.Sprintf(notePathFormat, target.project, target.id, input.NoteID), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return toolutil.WrapErrWithHint(op, err, noteWriteHint)
		}
		return toolutil.WrapErrWithMessage(op, err)
	}
	return nil
}
