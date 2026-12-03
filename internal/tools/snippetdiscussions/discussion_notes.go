// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package snippetdiscussions

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two routes that read the notes of one snippet discussion, with the
// project's escaped ID or path, the snippet ID and the escaped discussion ID
// in their segments, and the note ID in the second. client-go models the
// writes of these routes and neither read, so both are built here.
const (
	discussionNotesPathFormat = "projects/%s/snippets/%d/discussions/%s/notes"
	discussionNotePathFormat  = "projects/%s/snippets/%d/discussions/%s/notes/%d"
)

// ListNotesInput names the snippet discussion whose notes are listed.
type ListNotesInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	SnippetID    int64                `json:"snippet_id" jsonschema:"Snippet ID,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"Discussion ID,required"`
}

// GetNoteInput names one note of a snippet discussion.
type GetNoteInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	SnippetID    int64                `json:"snippet_id" jsonschema:"Snippet ID,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"Discussion ID,required"`
	NoteID       int64                `json:"note_id" jsonschema:"Note ID to read,required"`
}

// NoteListOutput is every note of one snippet discussion the caller can read.
// GitLab answers the whole thread in one array and pages none of it, so the
// output carries no pagination.
type NoteListOutput struct {
	toolutil.HintableOutput
	Notes []NoteOutput `json:"notes"`
}

// ListNotes lists the notes of one snippet discussion, through GET
// /projects/:id/snippets/:noteable_id/discussions/:discussion_id/notes.
func ListNotes(ctx context.Context, client *gitlabclient.Client, input ListNotesInput) (NoteListOutput, error) {
	const op = "snippet_discussion_note_list"
	if err := toolutil.RequireProjectItem(ctx, op, input.ProjectID, "snippet_id", input.SnippetID); err != nil {
		return NoteListOutput{}, err
	}
	if input.DiscussionID == "" {
		return NoteListOutput{}, errors.New(op + ": discussion_id is required")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(discussionNotesPathFormat,
		gl.PathEscape(string(input.ProjectID)), input.SnippetID, gl.PathEscape(input.DiscussionID))
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return NoteListOutput{}, toolutil.WrapErr(op, err)
	}
	var notes []*gl.Note
	if _, err = client.GL().Do(req, &notes); err != nil {
		return NoteListOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify discussion_id with snippet.discussion_list; GitLab answers 404 for a discussion that holds no note the caller can read")
	}
	extras, err := toolutil.CapturedNotes(captured, len(notes))
	if err != nil {
		return NoteListOutput{}, toolutil.WrapErr(op, err)
	}
	out := NoteListOutput{Notes: make([]NoteOutput, 0, len(notes))}
	for i, note := range notes {
		out.Notes = append(out.Notes, NoteOutput(toolutil.DiscussionThreadNoteOutputFromGitLab(note, extras[i])))
	}
	return out, nil
}

// GetNote reads one note of a snippet discussion, through GET
// /projects/:id/snippets/:noteable_id/discussions/:discussion_id/notes/:note_id.
func GetNote(ctx context.Context, client *gitlabclient.Client, input GetNoteInput) (NoteOutput, error) {
	const op = "snippet_discussion_note_get"
	if err := toolutil.RequireProjectItem(ctx, op, input.ProjectID, "snippet_id", input.SnippetID); err != nil {
		return NoteOutput{}, err
	}
	if input.DiscussionID == "" {
		return NoteOutput{}, errors.New(op + ": discussion_id is required")
	}
	if input.NoteID <= 0 {
		return NoteOutput{}, toolutil.ErrRequiredInt64(op, "note_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(discussionNotePathFormat,
		gl.PathEscape(string(input.ProjectID)), input.SnippetID, gl.PathEscape(input.DiscussionID), input.NoteID)
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return NoteOutput{}, toolutil.WrapErr(op, err)
	}
	note := new(gl.Note)
	if _, err = client.GL().Do(req, note); err != nil {
		return NoteOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify discussion_id and note_id with snippet.discussion_note_list")
	}
	return capturedThreadNote(op, note, captured)
}
