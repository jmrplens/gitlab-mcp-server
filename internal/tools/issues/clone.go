// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package issues

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// clonePathFormat is the route that clones an issue into another project,
// with the source project's escaped ID or path and the issue's IID in its
// segments. client-go models the move beside it and not the clone, so the
// request is built here.
const clonePathFormat = "projects/%s/issues/%d/clone"

// cloneHint is what a refused clone carries: GitLab answers 400, not 403,
// when the caller may not create issues in the target project, and 404 when
// the source issue or the target project is not one it can see.
const cloneHint = "verify to_project_id with project.get and the source issue with issue.get; GitLab answers 400 when the caller may not create issues in the target project and 404 when it cannot see the source issue or the target"

// CloneInput defines parameters for cloning an issue into another project.
type CloneInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"           jsonschema:"Source project ID or URL-encoded path,required"`
	IssueIID    int64                `json:"issue_iid"            jsonschema:"Internal ID of the issue to clone,required"`
	ToProjectID int64                `json:"to_project_id"        jsonschema:"ID of the project the copy is created in,required"`
	WithNotes   *bool                `json:"with_notes,omitempty" jsonschema:"Copy the issue's notes (comments) into the clone too. GitLab leaves them out when this is omitted or false"`
}

// cloneBody is the body POST /projects/:id/issues/:issue_iid/clone takes:
// to_project_id always, and with_notes only when the caller sent it, so an
// omitted value leaves GitLab's default (false) in force.
type cloneBody struct {
	ToProjectID int64 `json:"to_project_id"`
	WithNotes   *bool `json:"with_notes,omitempty"`
}

// Clone copies an issue into another project through POST
// /projects/:id/issues/:issue_iid/clone and answers the copy. The source issue
// stays open where it is; the copy gets an IID of its own in the target.
func Clone(ctx context.Context, client *gitlabclient.Client, input CloneInput) (Output, error) {
	const op = "issue_clone"
	if err := toolutil.RequireProjectItem(ctx, op, input.ProjectID, "issue_iid", input.IssueIID); err != nil {
		return Output{}, err
	}
	if input.ToProjectID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64(op, "to_project_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(clonePathFormat, gl.PathEscape(string(input.ProjectID)), input.IssueIID)
	body := cloneBody{ToProjectID: input.ToProjectID, WithNotes: input.WithNotes}
	req, err := client.GL().NewRequest(http.MethodPost, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	issue := new(gl.Issue)
	if _, err = client.GL().Do(req, issue); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint(op, err, cloneHint)
		}
		return Output{}, toolutil.WrapErrWithMessage(op, err)
	}
	return issueOutput(op, issue, captured)
}
