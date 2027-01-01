// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epicdiscussions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// epicDiscussionPathFormat is the route lib/api/discussions.rb mounts to
// resolve or unresolve a thread on the Epic noteable of GitLab's Enterprise
// Edition. It takes the epic's ID, not its iid: GitLab answers 404 to an
// iid there. The other epic discussion actions go through the work item
// GraphQL API, which has no thread resolution for an epic, and client-go's
// DiscussionsService models this verb for merge requests only.
const epicDiscussionPathFormat = "groups/%s/epics/%d/discussions/%s"

// resolveNotFoundHint is the hint a refused resolution carries.
const resolveNotFoundHint = "epic_id is the epic's numeric ID, the id of a group.epic_list result whose id differs from its work_item_id (a list sent without Work Items filters such as author_username, confidential or a cursor), not its iid (GitLab answers 404 to an iid here) nor the work item ID; verify discussion_id with group.epic_discussion_list"

// ResolveInput names the epic thread to resolve or reopen.
type ResolveInput struct {
	FullPath     toolutil.StringOrInt `json:"full_path" jsonschema:"Full path or numeric ID of the group the epic belongs to,required"`
	EpicID       int64                `json:"epic_id" jsonschema:"Numeric ID of the epic (the id of a group.epic_list result whose id differs from its work_item_id), not its IID nor its work item ID,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"Discussion thread ID (hex hash or full Discussion GID),required"`
	Resolved     *bool                `json:"resolved" jsonschema:"true resolves the thread and false reopens it,required"`
}

// noteOutputFromREST maps a note of a REST discussion onto the output the
// GraphQL actions of this package answer, so a thread reads the same
// whichever API returned it.
func noteOutputFromREST(n *gl.Note) NoteOutput {
	out := NoteOutput{
		ID:           n.ID,
		Body:         n.Body,
		Author:       n.Author.Username,
		CreatedAt:    toolutil.FormatTimePtr(n.CreatedAt),
		UpdatedAt:    toolutil.FormatTimePtr(n.UpdatedAt),
		System:       n.System,
		Internal:     n.Internal,
		NoteableID:   n.NoteableID,
		NoteableType: n.NoteableType,
		Resolvable:   n.Resolvable,
		Resolved:     n.Resolved,
		ResolvedAt:   toolutil.FormatTimePtr(n.ResolvedAt),
	}
	if n.ResolvedBy.Username != "" {
		out.ResolvedBy = n.ResolvedBy.Username
	}
	return out
}

// discussionOutputFromREST maps a REST discussion: the thread is resolved
// when every resolvable note in it is, which is how GitLab decides it.
func discussionOutputFromREST(d *gl.Discussion) Output {
	out := Output{ID: d.ID, IndividualNote: d.IndividualNote, Notes: make([]NoteOutput, 0, len(d.Notes))}
	resolved := true
	for _, n := range d.Notes {
		if n == nil {
			continue
		}
		note := noteOutputFromREST(n)
		out.Notes = append(out.Notes, note)
		if note.Resolvable {
			out.Resolvable = true
			resolved = resolved && note.Resolved
			if note.Resolved {
				out.ResolvedAt, out.ResolvedBy = note.ResolvedAt, note.ResolvedBy
			}
		}
	}
	out.Resolved = out.Resolvable && resolved
	if !out.Resolved {
		out.ResolvedAt, out.ResolvedBy = "", ""
	}
	return out
}

// Resolve resolves or reopens a thread on an epic, through PUT
// /groups/:id/epics/:noteable_id/discussions/:discussion_id.
func Resolve(ctx context.Context, client *gitlabclient.Client, input ResolveInput) (Output, error) {
	const op = "epic_discussion_resolve"
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.FullPath == "" {
		return Output{}, toolutil.ErrRequiredString(op, "full_path")
	}
	if input.EpicID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64(op, "epic_id")
	}
	discussion := extractDiscussionHex(strings.TrimSpace(input.DiscussionID))
	if discussion == "" {
		return Output{}, toolutil.ErrRequiredString(op, "discussion_id")
	}
	if input.Resolved == nil {
		return Output{}, fmt.Errorf("%s: resolved is required (true to resolve the thread, false to reopen it)", op)
	}
	body := &gl.ResolveMergeRequestDiscussionOptions{Resolved: input.Resolved}
	path := fmt.Sprintf(epicDiscussionPathFormat, gl.PathEscape(string(input.FullPath)), input.EpicID, url.PathEscape(discussion))
	req, err := client.GL().NewRequest(http.MethodPut, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	thread := new(restThread)
	if _, err = client.GL().Do(req, thread); err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, resolveNotFoundHint)
	}
	out := discussionOutputFromREST(&thread.Discussion)
	for i := range out.Notes {
		out.Notes[i].Imported = thread.imported[out.Notes[i].ID]
	}
	return out, nil
}

// restThread is the thread the resolution answers: client-go's Discussion,
// and the imported flag of each note, which GitLab's Note entity exposes and
// client-go's Note does not model, by note ID.
type restThread struct {
	gl.Discussion
	imported map[int64]bool
}

// UnmarshalJSON decodes the thread into client-go's Discussion and reads the
// imported flag of each note from the same bytes.
func (t *restThread) UnmarshalJSON(data []byte) error {
	var flags struct {
		Notes []struct {
			ID       int64 `json:"id"`
			Imported bool  `json:"imported"`
		} `json:"notes"`
	}
	if err := json.Unmarshal(data, &flags); err != nil {
		return err
	}
	if err := json.Unmarshal(data, &t.Discussion); err != nil {
		return err
	}
	t.imported = make(map[int64]bool, len(flags.Notes))
	for _, note := range flags.Notes {
		t.imported[note.ID] = note.Imported
	}
	return nil
}
