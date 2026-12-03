// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mrdiscussions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two routes that apply code suggestions. A suggestion is addressed by
// its own ID alone, which GitLab resolves to the note, the merge request and
// the project, so neither route names a project. client-go has no method for
// either, so both are built here.
const (
	suggestionApplyPathFormat = "suggestions/%d/apply"
	suggestionBatchApplyPath  = "suggestions/batch_apply"
)

// suggestionNotAppliableHint is what a 400 from either route means: GitLab
// judged a suggestion it found not appliable, and says why in the message
// the error already carries.
const suggestionNotAppliableHint = "a suggestion is appliable only while it is unapplied, its diff note is not outdated by a later push, the merge request is open and the caller can push to its source branch; read the note's suggestions, with their appliable and applied flags, with mr_review.discussion_note_get"

// suggestionNotFoundHint is what a 404 from either route means: no suggestion
// of that ID exists, or the caller cannot read the merge request it is on.
const suggestionNotFoundHint = "suggestion IDs are the id of each entry in the suggestions field of a merge request diff note, which mr_review.discussion_get and mr_review.discussion_note_get answer; a note ID is not a suggestion ID"

// suggestionPermissionHint is what a refusal of the caller's permission
// means: applying a suggestion commits to the merge request's source branch.
const suggestionPermissionHint = "applying a suggestion commits to the merge request's source branch, so the caller needs permission to push to it"

// ApplySuggestionInput names one suggestion to apply.
type ApplySuggestionInput struct {
	SuggestionID  int64  `json:"suggestion_id"            jsonschema:"ID of the suggestion, from the suggestions field of a merge request diff note,required"`
	CommitMessage string `json:"commit_message,omitempty" jsonschema:"Commit message to use instead of the default generated message or the project's default suggestion commit message"`
}

// BatchApplySuggestionsInput names several suggestions to apply in one
// commit.
type BatchApplySuggestionsInput struct {
	SuggestionIDs []int64 `json:"suggestion_ids"           jsonschema:"IDs of the suggestions to apply in one commit, each from the suggestions field of a diff note of the same merge request,required"`
	CommitMessage string  `json:"commit_message,omitempty" jsonschema:"Commit message to use instead of the default generated message or the project's default suggestion commit message"`
}

// SuggestionOutput is one code suggestion as GitLab answers the apply of
// it: the lines of the file it replaces, the content before and after, and
// whether it is appliable and applied.
type SuggestionOutput struct {
	toolutil.HintableOutput
	ID          int64  `json:"id"`
	FromLine    int64  `json:"from_line"`
	ToLine      int64  `json:"to_line"`
	Appliable   bool   `json:"appliable"`
	Applied     bool   `json:"applied"`
	FromContent string `json:"from_content"`
	ToContent   string `json:"to_content"`
}

// SuggestionListOutput is the suggestions a batch apply committed, in the
// order GitLab answers them.
type SuggestionListOutput struct {
	toolutil.HintableOutput
	Suggestions []toolutil.SuggestionOutput `json:"suggestions"`
}

// applySuggestionBody is the body of PUT /suggestions/:id/apply.
type applySuggestionBody struct {
	CommitMessage *string `json:"commit_message,omitempty"`
}

// batchApplySuggestionsBody is the body of PUT /suggestions/batch_apply.
type batchApplySuggestionsBody struct {
	IDs           []int64 `json:"ids"`
	CommitMessage *string `json:"commit_message,omitempty"`
}

// commitMessage returns the commit message to send, or nil when the caller
// gave none or only blanks, which leaves GitLab to use its default.
func commitMessage(message string) *string {
	if strings.TrimSpace(message) == "" {
		return nil
	}
	return new(toolutil.NormalizeText(message))
}

// wrapSuggestionErr adds the hint that fits GitLab's refusal of an apply.
func wrapSuggestionErr(op string, err error) error {
	switch {
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, suggestionPermissionHint)
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, suggestionNotFoundHint)
	default:
		return toolutil.WrapErrWithStatusHint(op, err, http.StatusBadRequest, suggestionNotAppliableHint)
	}
}

// ApplySuggestion applies one code suggestion of a merge request diff note,
// committing it to the source branch, through PUT /suggestions/:id/apply.
func ApplySuggestion(ctx context.Context, client *gitlabclient.Client, input ApplySuggestionInput) (SuggestionOutput, error) {
	const op = "mrSuggestionApply"
	if err := ctx.Err(); err != nil {
		return SuggestionOutput{}, err
	}
	if input.SuggestionID <= 0 {
		return SuggestionOutput{}, toolutil.ErrRequiredInt64(op, "suggestion_id")
	}
	body := &applySuggestionBody{CommitMessage: commitMessage(input.CommitMessage)}
	req, err := client.GL().NewRequest(http.MethodPut, fmt.Sprintf(suggestionApplyPathFormat, input.SuggestionID), body,
		[]gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return SuggestionOutput{}, toolutil.WrapErr(op, err)
	}
	var applied toolutil.SuggestionOutput
	if _, err = client.GL().Do(req, &applied); err != nil {
		return SuggestionOutput{}, wrapSuggestionErr(op, err)
	}
	return SuggestionOutput{
		ID:          applied.ID,
		FromLine:    applied.FromLine,
		ToLine:      applied.ToLine,
		Appliable:   applied.Appliable,
		Applied:     applied.Applied,
		FromContent: applied.FromContent,
		ToContent:   applied.ToContent,
	}, nil
}

// BatchApplySuggestions applies several code suggestions of one merge
// request in a single commit, through PUT /suggestions/batch_apply. An ID
// named twice is refused before the request: GitLab finds each suggestion
// once and answers a list shorter than the IDs sent as one not found.
func BatchApplySuggestions(ctx context.Context, client *gitlabclient.Client, input BatchApplySuggestionsInput) (SuggestionListOutput, error) {
	const op = "mrSuggestionBatchApply"
	if err := ctx.Err(); err != nil {
		return SuggestionListOutput{}, err
	}
	if len(input.SuggestionIDs) == 0 {
		return SuggestionListOutput{}, errors.New(op + ": suggestion_ids is required: name at least one suggestion ID")
	}
	seen := make(map[int64]struct{}, len(input.SuggestionIDs))
	for _, id := range input.SuggestionIDs {
		if id <= 0 {
			return SuggestionListOutput{}, fmt.Errorf("%s: suggestion_ids holds %d, and every suggestion ID is a positive integer", op, id)
		}
		if _, dup := seen[id]; dup {
			return SuggestionListOutput{}, fmt.Errorf("%s: suggestion_ids names %d twice; name each suggestion once", op, id)
		}
		seen[id] = struct{}{}
	}
	body := &batchApplySuggestionsBody{IDs: input.SuggestionIDs, CommitMessage: commitMessage(input.CommitMessage)}
	req, err := client.GL().NewRequest(http.MethodPut, suggestionBatchApplyPath, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return SuggestionListOutput{}, toolutil.WrapErr(op, err)
	}
	var applied []toolutil.SuggestionOutput
	if _, err = client.GL().Do(req, &applied); err != nil {
		return SuggestionListOutput{}, wrapSuggestionErr(op, err)
	}
	if applied == nil {
		applied = []toolutil.SuggestionOutput{}
	}
	return SuggestionListOutput{Suggestions: applied}, nil
}
