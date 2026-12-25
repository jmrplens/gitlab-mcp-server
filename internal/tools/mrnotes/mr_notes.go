// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mrnotes

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// CreateInput defines parameters for adding a general comment to a merge request.
type CreateInput struct {
	ProjectID               toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID                   int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	Body                    string               `json:"body"       jsonschema:"Comment body (Markdown supported),required"`
	Internal                *bool                `json:"internal,omitempty"   jsonschema:"Mark note as internal (visible only to project members)"`
	CreatedAt               string               `json:"created_at,omitempty" jsonschema:"Backdate the note to this RFC 3339 timestamp (e.g. 2026-01-15T10:00:00Z). Requires administrator or project/group owner permissions. Ignored otherwise."`
	MergeRequestDiffHeadSHA string               `json:"merge_request_diff_head_sha,omitempty" jsonschema:"Required for the deduplication of system notes: SHA referencing the most recent diff version of the merge request."`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// Output is a merge request note: a type of its own over
// [toolutil.NoteOutput], the canonical REST note shape the issue, merge
// request and snippet note packages share, whose fields and JSON tags are
// defined there; see [toolutil.NoteOutputFromGitLab] for the 1:1 audit
// conversion logic. It is a defined type rather than an alias because the
// Markdown registry is keyed by type: while the three packages aliased one,
// the issue note formatter rendered every merge request note as an "Issue
// Note" naming issue actions, and this package's card was never served
// (issue 1291).
type Output toolutil.NoteOutput

// ListInput defines parameters for listing merge request notes.
type ListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"         jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	OrderBy   string               `json:"order_by,omitempty" jsonschema:"Order by field (created_at, updated_at)"`
	Sort      string               `json:"sort,omitempty"     jsonschema:"Sort direction (asc, desc)"`

	ActivityFilter string `json:"activity_filter,omitempty" jsonschema:"Which notes to list: all_notes (GitLab's default), only_comments, or only_activity (system notes alone)"`
	toolutil.PaginationInput
}

// ListOutput holds a list of notes.
type ListOutput struct {
	toolutil.HintableOutput
	Notes      []Output                  `json:"notes"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// UpdateInput defines parameters for editing a note.
type UpdateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	NoteID    int64                `json:"note_id"    jsonschema:"ID of the note to update,required"`
	Body      string               `json:"body"       jsonschema:"Updated comment body,required"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// DeleteInput defines parameters for deleting a note.
type DeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	NoteID    int64                `json:"note_id"    jsonschema:"ID of the note to delete,required"`
}

// GetInput defines parameters for getting a single note.
type GetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	NoteID    int64                `json:"note_id"    jsonschema:"ID of the note to retrieve,required"`
}

// ToOutput converts a GitLab API [gl.Note], and what the captured response
// adds to it, to the MCP tool [Output] shape. Delegates to
// [toolutil.NoteOutputFromGitLab] which owns the 1:1 audit field mapping
// and timestamp formatting.
func ToOutput(n *gl.Note, extra toolutil.NoteExtra) Output {
	return Output(toolutil.NoteOutputFromGitLab(n, extra))
}

// Create adds a new general comment to a merge request.
// The body is normalized before submission. Returns the created note.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("mrNoteCreate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("mrNoteCreate", "merge_request_iid")
	}
	if err := toolutil.ConfirmQuickActions(ctx, "mrNoteCreate", input.Body); err != nil {
		return Output{}, err
	}
	opts := &gl.CreateMergeRequestNoteOptions{
		Body: new(toolutil.NormalizeText(input.Body)),
	}
	if input.Internal != nil {
		opts.Internal = input.Internal
	}
	createdAt, err := toolutil.ParseTimeField("created_at", input.CreatedAt)
	if err != nil {
		return Output{}, fmt.Errorf("mrNoteCreate: %w", err)
	}
	opts.CreatedAt = createdAt
	if input.MergeRequestDiffHeadSHA != "" {
		opts.MergeRequestDiffHeadSHA = new(input.MergeRequestDiffHeadSHA)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	n, resp, err := client.GL().Notes.CreateMergeRequestNote(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx))
	if err != nil {
		err = toolutil.CommandsOnlyDecodeError(resp, err)
		return Output{}, toolutil.WrapErrWithStatusHint("mrNoteCreate", err, http.StatusNotFound,
			"verify project_id and merge_request_iid with merge_request.get; creating notes requires Reporter role or higher")
	}
	extra, err := toolutil.CapturedNoteWrite(resp, captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("mrNoteCreate", err)
	}
	return ToOutput(n, extra), nil
}

// List returns a paginated list of notes for a merge request.
// Results can be ordered by creation or update time and sorted in ascending
// or descending direction.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, errors.New("mrNotesList: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return ListOutput{}, toolutil.ErrRequiredInt64("mrNotesList", "merge_request_iid")
	}
	opts := &gl.ListMergeRequestNotesOptions{}
	if input.OrderBy != "" {
		opts.OrderBy = new(input.OrderBy)
	}
	if input.Sort != "" {
		opts.Sort = new(input.Sort)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	notes, resp, err := client.GL().Notes.ListMergeRequestNotes(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"activity_filter": input.ActivityFilter}))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("mrNotesList", err, http.StatusNotFound,
			"verify project_id and merge_request_iid with merge_request.get")
	}
	extras, err := toolutil.CapturedNotes(captured, len(notes))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("mrNotesList", err)
	}
	out := make([]Output, len(notes))
	for i, n := range notes {
		out[i] = ToOutput(n, extras[i])
	}
	return ListOutput{Notes: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// Update modifies the body of an existing note on a merge request.
// Returns the updated note with refreshed timestamps.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("mrNoteUpdate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("mrNoteUpdate", "merge_request_iid")
	}
	if input.NoteID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("mrNoteUpdate", "note_id")
	}
	if err := toolutil.ConfirmQuickActions(ctx, "mrNoteUpdate", input.Body); err != nil {
		return Output{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	n, resp, err := client.GL().Notes.UpdateMergeRequestNote(string(input.ProjectID), input.MRIID, input.NoteID, &gl.UpdateMergeRequestNoteOptions{
		Body: new(toolutil.NormalizeText(input.Body)),
	}, gl.WithContext(ctx))
	if err != nil {
		err = toolutil.CommandsOnlyEditDecodeError(resp, err, input.NoteID)
		return Output{}, toolutil.WrapErrWithStatusHint("mrNoteUpdate", err, http.StatusForbidden,
			"only the note author can edit a note. System notes cannot be edited")
	}
	extra, err := toolutil.CapturedNoteEdit(resp, captured, input.NoteID)
	if err != nil {
		return Output{}, toolutil.WrapErr("mrNoteUpdate", err)
	}
	return ToOutput(n, extra), nil
}

// GetNote retrieves a single note from a merge request by note ID.
func GetNote(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("mrNoteGet: project_id is required")
	}
	if input.MRIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("mrNoteGet", "merge_request_iid")
	}
	if input.NoteID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("mrNoteGet", "note_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	n, _, err := client.GL().Notes.GetMergeRequestNote(string(input.ProjectID), input.MRIID, input.NoteID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("mrNoteGet", err, http.StatusNotFound,
			"verify note_id with mr_review.note_list")
	}
	extra, err := toolutil.CapturedNote(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("mrNoteGet", err)
	}
	return ToOutput(n, extra), nil
}

// Delete removes a note from a merge request. Returns an error if the
// note does not exist or the user lacks permission.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("mrNoteDelete: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return toolutil.ErrRequiredInt64("mrNoteDelete", "merge_request_iid")
	}
	if input.NoteID <= 0 {
		return toolutil.ErrRequiredInt64("mrNoteDelete", "note_id")
	}
	_, err := client.GL().Notes.DeleteMergeRequestNote(string(input.ProjectID), input.MRIID, input.NoteID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("mrNoteDelete", err, http.StatusForbidden,
			"only the note author or a Maintainer can delete a note. System notes cannot be deleted")
	}
	return nil
}

// Markdown Formatting.
