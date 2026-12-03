// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mrdiscussions

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two routes that read the notes of one merge request discussion, with
// the project's escaped ID or path, the merge request IID and the escaped
// discussion ID in their segments, and the note ID in the second. client-go
// models the writes of these routes and neither read, so both are built here.
const (
	discussionNotesPathFormat = "projects/%s/merge_requests/%d/discussions/%s/notes"
	discussionNotePathFormat  = "projects/%s/merge_requests/%d/discussions/%s/notes/%d"
)

// ListNotesInput names the merge request discussion whose notes are listed.
type ListNotesInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	MRIID        int64                `json:"merge_request_iid" jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	DiscussionID string               `json:"discussion_id"     jsonschema:"ID of the discussion whose notes are listed,required"`
}

// GetNoteInput names one note of a merge request discussion.
type GetNoteInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	MRIID        int64                `json:"merge_request_iid" jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	DiscussionID string               `json:"discussion_id"     jsonschema:"ID of the discussion containing the note,required"`
	NoteID       int64                `json:"note_id"           jsonschema:"ID of the note to read,required"`
}

// NoteListOutput is every note of one merge request discussion the caller
// can read. GitLab answers the whole thread in one array and pages none of
// it, so the output carries no pagination.
type NoteListOutput struct {
	toolutil.HintableOutput
	Notes []NoteOutput `json:"notes"`
}

// requireDiscussion holds the three identifiers both reads carry in their
// path, naming the one that is missing.
func requireDiscussion(ctx context.Context, op string, projectID toolutil.StringOrInt, mrIID int64, discussionID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if projectID == "" {
		return errors.New(op + ": project_id is required")
	}
	if mrIID <= 0 {
		return toolutil.ErrRequiredInt64(op, "merge_request_iid")
	}
	if discussionID == "" {
		return errors.New(op + ": discussion_id is required")
	}
	return nil
}

// ListNotes lists the notes of one merge request discussion, through GET
// /projects/:id/merge_requests/:noteable_id/discussions/:discussion_id/notes.
func ListNotes(ctx context.Context, client *gitlabclient.Client, input ListNotesInput) (NoteListOutput, error) {
	const op = "mrDiscussionNoteList"
	if err := requireDiscussion(ctx, op, input.ProjectID, input.MRIID, input.DiscussionID); err != nil {
		return NoteListOutput{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(discussionNotesPathFormat,
		gl.PathEscape(string(input.ProjectID)), input.MRIID, gl.PathEscape(input.DiscussionID))
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return NoteListOutput{}, toolutil.WrapErr(op, err)
	}
	var notes []*gl.Note
	if _, err = client.GL().Do(req, &notes); err != nil {
		return NoteListOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify merge_request_iid and discussion_id with mr_review.discussion_list; GitLab answers 404 for a discussion that holds no note the caller can read")
	}
	extras, err := toolutil.CapturedNotes(captured, len(notes))
	if err != nil {
		return NoteListOutput{}, toolutil.WrapErr(op, err)
	}
	out := NoteListOutput{Notes: make([]NoteOutput, 0, len(notes))}
	for i, note := range notes {
		out.Notes = append(out.Notes, NoteToOutput(note, extras[i]))
	}
	return out, nil
}

// GetNote reads one note of a merge request discussion, through GET
// /projects/:id/merge_requests/:noteable_id/discussions/:discussion_id/notes/:note_id.
func GetNote(ctx context.Context, client *gitlabclient.Client, input GetNoteInput) (NoteOutput, error) {
	const op = "mrDiscussionNoteGet"
	if err := requireDiscussion(ctx, op, input.ProjectID, input.MRIID, input.DiscussionID); err != nil {
		return NoteOutput{}, err
	}
	if input.NoteID <= 0 {
		return NoteOutput{}, toolutil.ErrRequiredInt64(op, "note_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(discussionNotePathFormat,
		gl.PathEscape(string(input.ProjectID)), input.MRIID, gl.PathEscape(input.DiscussionID), input.NoteID)
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return NoteOutput{}, toolutil.WrapErr(op, err)
	}
	note := new(gl.Note)
	if _, err = client.GL().Do(req, note); err != nil {
		return NoteOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify discussion_id and note_id with mr_review.discussion_note_list")
	}
	extra, err := toolutil.CapturedNote(captured)
	if err != nil {
		return NoteOutput{}, toolutil.WrapErr(op, err)
	}
	return NoteToOutput(note, extra), nil
}
