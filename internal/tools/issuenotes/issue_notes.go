// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package issuenotes

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// CreateInput defines parameters for adding a comment to an issue.
type CreateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"  jsonschema:"Issue internal ID,required"`
	Body      string               `json:"body"       jsonschema:"Note body (Markdown supported),required"`
	Internal  *bool                `json:"internal,omitempty"   jsonschema:"Mark note as internal (visible only to project members)"`
	CreatedAt string               `json:"created_at,omitempty" jsonschema:"Backdate the note to this RFC 3339 timestamp (e.g. 2026-01-15T10:00:00Z). Requires administrator or project/group owner permissions. Ignored otherwise."`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// Output is an issue note: a type of its own over [toolutil.NoteOutput], the
// canonical REST note shape the issue, merge request and snippet note
// packages share, whose fields and JSON tags are defined there; see
// [toolutil.NoteOutputFromGitLab] for the 1:1 audit conversion logic. It is a
// defined type rather than an alias because the Markdown registry is keyed by
// type: while the three packages aliased one, whichever init ran first
// rendered all three, and a merge request note came back as an "Issue Note"
// (issue 1291).
type Output toolutil.NoteOutput

// CreateOutput is the answer to a create: the note, and from GitLab 19.7 on
// what the quick actions in its body answered. Only the create route sends
// it, and only for a note GitLab kept: a body of quick actions alone is
// answered in quick_actions_status instead.
type CreateOutput struct {
	Output
	// Summary holds a message per quick action GitLab ran, or the reason it
	// could not run one, such as /status, which this route does not apply.
	Summary []string `json:"summary,omitempty"`
}

// createSummary is the one key lib/api/entities/issue_note_with_command_summary.rb
// adds to the note, which client-go's Note does not model.
type createSummary struct {
	Summary []string `json:"summary"`
}

// ListInput defines parameters for listing issue notes.
type ListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"         jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"          jsonschema:"Issue internal ID,required"`
	OrderBy   string               `json:"order_by,omitempty" jsonschema:"Order by field (created_at, updated_at)"`
	Sort      string               `json:"sort,omitempty"     jsonschema:"Sort direction (asc, desc)"`

	ActivityFilter string `json:"activity_filter,omitempty" jsonschema:"Which notes to list: all_notes (GitLab's default), only_comments, or only_activity (system notes alone)"`
	toolutil.PaginationInput
}

// ListOutput holds a paginated list of issue notes.
type ListOutput struct {
	toolutil.HintableOutput
	Notes      []Output                  `json:"notes"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// GetInput defines parameters for getting a single issue note.
type GetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"  jsonschema:"Issue internal ID,required"`
	NoteID    int64                `json:"note_id"    jsonschema:"ID of the note to retrieve,required"`
}

// UpdateInput defines parameters for updating an issue note.
type UpdateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"  jsonschema:"Issue internal ID,required"`
	NoteID    int64                `json:"note_id"    jsonschema:"ID of the note to update,required"`
	Body      string               `json:"body"       jsonschema:"Updated note body (Markdown supported),required"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the text carries. Pass true only after the user approves that. Only required when a line of the text begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// DeleteInput defines parameters for deleting an issue note.
type DeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID  int64                `json:"issue_iid"  jsonschema:"Issue internal ID,required"`
	NoteID    int64                `json:"note_id"    jsonschema:"ID of the note to delete,required"`
}

// ToOutput converts a GitLab API [gl.Note], and what the captured response
// adds to it, to the MCP tool [Output] shape. Delegates to
// [toolutil.NoteOutputFromGitLab] which owns the 1:1 audit field mapping
// and timestamp formatting.
func ToOutput(n *gl.Note, extra toolutil.NoteExtra) Output {
	return Output(toolutil.NoteOutputFromGitLab(n, extra))
}

// Create adds a new comment to the specified issue in a GitLab
// project. The note body supports Markdown and can optionally be marked as
// internal. Returns the created note, with what GitLab said about the quick
// actions in its body, or an error if the API call fails.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (CreateOutput, error) {
	if err := ctx.Err(); err != nil {
		return CreateOutput{}, err
	}
	if input.ProjectID == "" {
		return CreateOutput{}, errors.New("issueNoteCreate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.IssueIID <= 0 {
		return CreateOutput{}, toolutil.ErrRequiredInt64("issueNoteCreate", "issue_iid")
	}
	if err := toolutil.ConfirmQuickActions(ctx, "issueNoteCreate", input.Body); err != nil {
		return CreateOutput{}, err
	}
	opts := &gl.CreateIssueNoteOptions{
		Body: new(toolutil.NormalizeText(input.Body)),
	}
	if input.Internal != nil {
		opts.Internal = input.Internal
	}
	createdAt, err := toolutil.ParseTimeField("created_at", input.CreatedAt)
	if err != nil {
		return CreateOutput{}, fmt.Errorf("issueNoteCreate: %w", err)
	}
	opts.CreatedAt = createdAt
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	n, resp, err := client.GL().Notes.CreateIssueNote(string(input.ProjectID), input.IssueIID, opts, gl.WithContext(ctx))
	if err != nil {
		err = toolutil.CommandsOnlyDecodeError(resp, err)
		return CreateOutput{}, toolutil.WrapErrWithStatusHint("issueNoteCreate", err, http.StatusNotFound,
			"verify project_id and issue_iid with issue.get; creating notes requires Reporter role or higher")
	}
	extra, err := toolutil.CapturedNoteWrite(resp, captured)
	if err != nil {
		return CreateOutput{}, toolutil.WrapErr("issueNoteCreate", err)
	}
	out := CreateOutput{Output: ToOutput(n, extra)}
	// The commands-only answer has a summary of its own, which the status
	// above already publishes as its messages.
	if !toolutil.QuickActionsOnly(extra.QuickActions) {
		var answer createSummary
		if err = captured.Decode(&answer); err != nil {
			return CreateOutput{}, toolutil.WrapErr("issueNoteCreate", err)
		}
		out.Summary = answer.Summary
	}
	return out, nil
}

// List retrieves a paginated list of notes for a specific issue.
// Supports ordering by created_at or updated_at and sorting in ascending
// or descending order. Returns the notes with pagination metadata.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, errors.New("issueNoteList: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.IssueIID <= 0 {
		return ListOutput{}, toolutil.ErrRequiredInt64("issueNoteList", "issue_iid")
	}
	opts := &gl.ListIssueNotesOptions{}
	if input.OrderBy != "" {
		opts.OrderBy = new(input.OrderBy)
	}
	if input.Sort != "" {
		opts.Sort = new(input.Sort)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	notes, resp, err := client.GL().Notes.ListIssueNotes(string(input.ProjectID), input.IssueIID, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"activity_filter": input.ActivityFilter}))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("issueNoteList", err, http.StatusNotFound,
			"verify project_id and issue_iid with issue.get")
	}
	extras, err := toolutil.CapturedNotes(captured, len(notes))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("issueNoteList", err)
	}
	out := make([]Output, len(notes))
	for i, n := range notes {
		out[i] = ToOutput(n, extras[i])
	}
	return ListOutput{Notes: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// GetNote retrieves a single issue note by note ID from the GitLab
// Notes API (GET /projects/:id/issues/:issue_iid/notes/:note_id).
// Returns the note details or an error if the note is not found.
func GetNote(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("issueNoteGet: project_id is required")
	}
	if input.IssueIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("issueNoteGet", "issue_iid")
	}
	if input.NoteID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("issueNoteGet", "note_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	n, _, err := client.GL().Notes.GetIssueNote(string(input.ProjectID), input.IssueIID, input.NoteID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("issueNoteGet", err, http.StatusNotFound,
			"verify note_id with issue.note_list")
	}
	extra, err := toolutil.CapturedNote(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr("issueNoteGet", err)
	}
	return ToOutput(n, extra), nil
}

// Update replaces the body of an existing issue note via the GitLab
// Notes API (PUT /projects/:id/issues/:issue_iid/notes/:note_id). Only the
// original author can edit a note; system notes cannot be edited.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("issueNoteUpdate: project_id is required")
	}
	if input.IssueIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("issueNoteUpdate", "issue_iid")
	}
	if input.NoteID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("issueNoteUpdate", "note_id")
	}
	if err := toolutil.ConfirmQuickActions(ctx, "issueNoteUpdate", input.Body); err != nil {
		return Output{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	n, resp, err := client.GL().Notes.UpdateIssueNote(string(input.ProjectID), input.IssueIID, input.NoteID, &gl.UpdateIssueNoteOptions{
		Body: new(toolutil.NormalizeText(input.Body)),
	}, gl.WithContext(ctx))
	if err != nil {
		err = toolutil.CommandsOnlyEditDecodeError(resp, err, input.NoteID)
		return Output{}, toolutil.WrapErrWithStatusHint("issueNoteUpdate", err, http.StatusForbidden,
			"only the note author can edit a note. System notes cannot be edited")
	}
	extra, err := toolutil.CapturedNoteEdit(resp, captured, input.NoteID)
	if err != nil {
		return Output{}, toolutil.WrapErr("issueNoteUpdate", err)
	}
	return ToOutput(n, extra), nil
}

// Delete removes an issue note from a GitLab project via the GitLab
// Notes API (DELETE /projects/:id/issues/:issue_iid/notes/:note_id). Only
// the note author or a project Maintainer can delete a note; system notes
// cannot be deleted.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("issueNoteDelete: project_id is required")
	}
	if input.IssueIID <= 0 {
		return toolutil.ErrRequiredInt64("issueNoteDelete", "issue_iid")
	}
	if input.NoteID <= 0 {
		return toolutil.ErrRequiredInt64("issueNoteDelete", "note_id")
	}
	_, err := client.GL().Notes.DeleteIssueNote(string(input.ProjectID), input.IssueIID, input.NoteID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("issueNoteDelete", err, http.StatusForbidden,
			"only the note author or a Maintainer can delete a note. System notes cannot be deleted")
	}
	return nil
}
