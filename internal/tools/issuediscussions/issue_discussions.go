// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package issuediscussions

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Input types.

// ListInput defines parameters for listing issue discussions.
type ListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	toolutil.PaginationInput
}

// GetInput defines parameters for getting a single issue discussion.
type GetInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID     int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"Discussion ID,required"`
}

// CreateInput defines parameters for creating an issue discussion.
type CreateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	Body      string               `json:"body" jsonschema:"Discussion body (Markdown supported),required"`
	// CreatedAt backdates the discussion's first note; requires admin or project/group owner rights (ISO 8601).
	CreatedAt string `json:"created_at,omitempty" jsonschema:"Backdate the discussion creation time (ISO 8601, e.g. 2025-01-01T00:00:00Z). Requires admin or owner rights"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// AddNoteInput defines parameters for adding a note to an issue discussion.
type AddNoteInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID     int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"Discussion ID to reply to,required"`
	Body         string               `json:"body" jsonschema:"Note body (Markdown supported),required"`
	// CreatedAt backdates the note; requires admin or project/group owner rights (ISO 8601).
	CreatedAt string `json:"created_at,omitempty" jsonschema:"Backdate the note creation time (ISO 8601, e.g. 2025-01-01T00:00:00Z). Requires admin or owner rights"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// UpdateNoteInput defines parameters for updating an issue discussion note.
// It offers no created_at: client-go's update options carry one, but the
// update route neither declares nor reads it, so a note's creation time is
// set only when the note is created (issue 1670).
type UpdateNoteInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID     int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"Discussion ID,required"`
	NoteID       int64                `json:"note_id" jsonschema:"Note ID to update,required"`
	Body         string               `json:"body,omitempty" jsonschema:"Updated note body. Pass either body or resolved, not both"`
	Resolved     *bool                `json:"resolved,omitempty" jsonschema:"True to resolve the note, false to reopen it, on a resolvable thread. Pass either body or resolved, not both"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// DeleteNoteInput defines parameters for deleting an issue discussion note.
type DeleteNoteInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID     int64                `json:"issue_iid" jsonschema:"Issue internal ID,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"Discussion ID,required"`
	NoteID       int64                `json:"note_id" jsonschema:"Note ID to delete,required"`
}

// Output types.

// NoteOutput is a note of an issue discussion: a type of its own over
// [toolutil.DiscussionThreadNoteOutput], the note shape the four REST
// discussion packages share, every field GitLab's Note entity sends, the
// author as the UserBasic object it is. Until 2.8.0 this package published a
// six-field note with the author's username as a string. It is a defined type
// rather than an alias because the Markdown registry is keyed by type: while
// the four packages aliased one, the commit discussion card rendered every
// issue thread and note, offering commit discussion actions as their next
// steps (issue 1291).
type NoteOutput toolutil.DiscussionThreadNoteOutput

// Output is an issue discussion thread: a type of its own over
// [toolutil.DiscussionThreadOutput], the thread shape with full note payloads
// and the thread's own resolution state, for the reason [NoteOutput] gives.
type Output toolutil.DiscussionThreadOutput

// ListOutput holds a list of issue discussions.
type ListOutput struct {
	toolutil.HintableOutput
	Discussions []Output                  `json:"discussions"`
	Pagination  toolutil.PaginationOutput `json:"pagination"`
}

// Handlers.

// List lists issue discussions.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := toolutil.RequireProjectItem(ctx, "issue_discussion_list", input.ProjectID, "issue_iid", input.IssueIID); err != nil {
		return ListOutput{}, err
	}
	opts := &gl.ListIssueDiscussionsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	discussions, resp, err := client.GL().Discussions.ListIssueDiscussions(string(input.ProjectID), input.IssueIID, opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("issue_discussion_list", err, http.StatusNotFound,
			"verify project_id and issue_iid with issue.get")
	}
	threads, err := capturedThreads("issue_discussion_list", discussions, captured)
	if err != nil {
		return ListOutput{}, err
	}
	return ListOutput{Discussions: threads, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// Get gets a single issue discussion.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := toolutil.RequireProjectItem(ctx, "issue_discussion_get", input.ProjectID, "issue_iid", input.IssueIID); err != nil {
		return Output{}, err
	}
	if input.DiscussionID == "" {
		return Output{}, errors.New("issue_discussion_get: discussion_id is required")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	d, _, err := client.GL().Discussions.GetIssueDiscussion(string(input.ProjectID), input.IssueIID, input.DiscussionID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("issue_discussion_get", err, http.StatusNotFound,
			"verify discussion_id with issue.discussion_list")
	}
	return capturedThread("issue_discussion_get", d, captured)
}

// Create creates a new issue discussion thread.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := toolutil.RequireProjectItem(ctx, "issue_discussion_create", input.ProjectID, "issue_iid", input.IssueIID); err != nil {
		return Output{}, err
	}
	createdAt, err := toolutil.ParseTimeField("created_at", input.CreatedAt)
	if err != nil {
		return Output{}, fmt.Errorf("issue_discussion_create: %w", err)
	}
	if askErr := toolutil.ConfirmQuickActions(ctx, "issue_discussion_create", input.Body); askErr != nil {
		return Output{}, askErr
	}
	opts := &gl.CreateIssueDiscussionOptions{
		Body:      new(input.Body),
		CreatedAt: createdAt,
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	d, resp, err := client.GL().Discussions.CreateIssueDiscussion(string(input.ProjectID), input.IssueIID, opts, gl.WithContext(ctx))
	if err != nil {
		err = toolutil.CommandsOnlyDecodeError(resp, err)
		return Output{}, toolutil.WrapErrWithStatusHint("issue_discussion_create", err, http.StatusNotFound,
			"verify project_id and issue_iid with issue.get; creating discussions requires Reporter role or higher")
	}
	return capturedThreadWrite("issue_discussion_create", d, resp, captured)
}

// AddNote adds a note to an existing issue discussion.
func AddNote(ctx context.Context, client *gitlabclient.Client, input AddNoteInput) (NoteOutput, error) {
	if err := toolutil.RequireProjectItem(ctx, "issue_discussion_add_note", input.ProjectID, "issue_iid", input.IssueIID); err != nil {
		return NoteOutput{}, err
	}
	if input.DiscussionID == "" {
		return NoteOutput{}, errors.New("issue_discussion_add_note: discussion_id is required")
	}
	createdAt, err := toolutil.ParseTimeField("created_at", input.CreatedAt)
	if err != nil {
		return NoteOutput{}, fmt.Errorf("issue_discussion_add_note: %w", err)
	}
	if askErr := toolutil.ConfirmQuickActions(ctx, "issue_discussion_add_note", input.Body); askErr != nil {
		return NoteOutput{}, askErr
	}
	opts := &gl.AddIssueDiscussionNoteOptions{
		Body:      new(input.Body),
		CreatedAt: createdAt,
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	note, resp, err := client.GL().Discussions.AddIssueDiscussionNote(string(input.ProjectID), input.IssueIID, input.DiscussionID, opts, gl.WithContext(ctx))
	if err != nil {
		err = toolutil.CommandsOnlyDecodeError(resp, err)
		return NoteOutput{}, toolutil.WrapErrWithStatusHint("issue_discussion_add_note", err, http.StatusNotFound,
			"verify discussion_id with issue.discussion_list")
	}
	return capturedThreadNoteWrite("issue_discussion_add_note", note, resp, captured)
}

// checkNoteUpdate holds an edit to exactly one of a body and a resolution,
// which is what GitLab takes (exactly_one_of :body, :resolved,
// lib/api/discussions.rb).
func checkNoteUpdate(input UpdateNoteInput) error {
	const op = "issue_discussion_update_note"
	if input.Body == "" && input.Resolved == nil {
		return errors.New(op + ": pass body to replace the note's text, or resolved to resolve or reopen it")
	}
	if input.Body != "" && input.Resolved != nil {
		return errors.New(op + ": body and resolved are mutually exclusive, so edit the text in one call and resolve in another")
	}
	return nil
}

// UpdateNote edits the text of an issue discussion note, or resolves or
// reopens it.
func UpdateNote(ctx context.Context, client *gitlabclient.Client, input UpdateNoteInput) (NoteOutput, error) {
	if err := toolutil.RequireProjectItem(ctx, "issue_discussion_update_note", input.ProjectID, "issue_iid", input.IssueIID); err != nil {
		return NoteOutput{}, err
	}
	if input.DiscussionID == "" {
		return NoteOutput{}, errors.New("issue_discussion_update_note: discussion_id is required")
	}
	if input.NoteID <= 0 {
		return NoteOutput{}, toolutil.ErrRequiredInt64("issue_discussion_update_note", "note_id")
	}
	if err := checkNoteUpdate(input); err != nil {
		return NoteOutput{}, err
	}
	if askErr := toolutil.ConfirmQuickActions(ctx, "issue_discussion_update_note", input.Body); askErr != nil {
		return NoteOutput{}, askErr
	}
	opts := &gl.UpdateIssueDiscussionNoteOptions{}
	if input.Body != "" {
		opts.Body = new(input.Body)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	note, resp, err := client.GL().Discussions.UpdateIssueDiscussionNote(string(input.ProjectID), input.IssueIID, input.DiscussionID, input.NoteID, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"resolved": input.Resolved}))
	if err != nil {
		if input.Resolved != nil {
			return NoteOutput{}, resolveNoteError(err)
		}
		err = toolutil.CommandsOnlyEditDecodeError(resp, err, input.NoteID)
		return NoteOutput{}, toolutil.WrapErrWithStatusHint("issue_discussion_update_note", err, http.StatusForbidden,
			"only the note author can edit a discussion note")
	}
	return capturedThreadNoteEdit("issue_discussion_update_note", note, resp, captured, input.NoteID)
}

// resolveNoteError says why GitLab refused to resolve or reopen one note: the
// role it takes, or that the note starts no thread, which it answers with 400.
func resolveNoteError(err error) error {
	const op = "issue_discussion_update_note"
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err, resolveForbiddenHint)
	}
	return toolutil.WrapErrWithStatusHint(op, err, http.StatusBadRequest,
		"only a note of a discussion thread can be resolved, not a standalone comment or a system note. issue.discussion_get shows each note's resolvable flag")
}

// DeleteNote deletes an issue discussion note.
func DeleteNote(ctx context.Context, client *gitlabclient.Client, input DeleteNoteInput) error {
	if err := toolutil.RequireProjectItem(ctx, "issue_discussion_delete_note", input.ProjectID, "issue_iid", input.IssueIID); err != nil {
		return err
	}
	if input.DiscussionID == "" {
		return errors.New("issue_discussion_delete_note: discussion_id is required")
	}
	if input.NoteID <= 0 {
		return toolutil.ErrRequiredInt64("issue_discussion_delete_note", "note_id")
	}
	_, err := client.GL().Discussions.DeleteIssueDiscussionNote(string(input.ProjectID), input.IssueIID, input.DiscussionID, input.NoteID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("issue_discussion_delete_note", err, http.StatusForbidden,
			"only the note author or a Maintainer can delete a discussion note")
	}
	return nil
}

// Converters.

// capturedThread, capturedThreads and capturedThreadNote are the shared
// conversions of a captured answer, answering in this package's own types;
// the Write forms are those of a create and a reply, and the Edit form that
// of an edit, which GitLab answers with its commands-only 202 when the body
// held only quick actions, an edit having deleted its note by then.
var (
	capturedThread          = toolutil.CapturedThread[Output]
	capturedThreads         = toolutil.CapturedThreads[Output]
	capturedThreadNote      = toolutil.CapturedThreadNote[NoteOutput]
	capturedThreadWrite     = toolutil.CapturedThreadWrite[Output]
	capturedThreadNoteWrite = toolutil.CapturedThreadNoteWrite[NoteOutput]
	capturedThreadNoteEdit  = toolutil.CapturedThreadNoteEdit[NoteOutput]
)

// Formatters.
