// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package issuediscussions

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// discussionPathFormat is the route that resolves or reopens an issue
// discussion, with the project's escaped ID or path, the issue's IID and the
// escaped discussion ID in its segments. client-go models the merge request's
// resolve and not the issue's, so the request is built here.
const discussionPathFormat = "projects/%s/issues/%d/discussions/%s"

// resolveForbiddenHint is what a refused resolve carries: GitLab answers 403
// when discussion.can_resolve? is false for the caller, which takes at least
// the Reporter role or authorship of the thread.
const resolveForbiddenHint = "resolving an issue discussion requires at least the Reporter role in the project or being the thread's author, and a thread with a resolvable note"

// ResolveInput names the issue discussion to resolve or reopen.
type ResolveInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded path,required"`
	IssueIID     int64                `json:"issue_iid"     jsonschema:"Issue internal ID,required"`
	DiscussionID string               `json:"discussion_id" jsonschema:"Discussion ID,required"`
	Resolved     bool                 `json:"resolved"      jsonschema:"True to resolve the discussion, false to reopen it,required"`
}

// resolveBody is the body the route takes: resolved, always sent.
type resolveBody struct {
	Resolved bool `json:"resolved"`
}

// Resolve resolves or reopens an issue discussion, through PUT
// /projects/:id/issues/:noteable_id/discussions/:discussion_id, and answers
// the thread with its notes as GitLab left them.
func Resolve(ctx context.Context, client *gitlabclient.Client, input ResolveInput) (Output, error) {
	const op = "issue_discussion_resolve"
	if err := requireDiscussion(ctx, op, input.ProjectID, input.IssueIID, input.DiscussionID); err != nil {
		return Output{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(discussionPathFormat,
		gl.PathEscape(string(input.ProjectID)), input.IssueIID, gl.PathEscape(input.DiscussionID))
	req, err := client.GL().NewRequest(http.MethodPut, path, resolveBody{Resolved: input.Resolved}, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	d := new(gl.Discussion)
	if _, err = client.GL().Do(req, d); err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return Output{}, toolutil.WrapErrWithHint(op, err, resolveForbiddenHint)
		}
		return Output{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify discussion_id with issue.discussion_list")
	}
	return capturedThread(op, d, captured)
}
