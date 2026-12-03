// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package branches

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// branchPathFormat is the route of one branch, with the project's escaped ID
// or path and the escaped branch name each in its one segment: GitLab mounts
// it with BRANCH_ENDPOINT_REQUIREMENTS, so a "/" in a branch name travels as
// %2F.
const branchPathFormat = "projects/%s/repository/branches/%s"

// ExistsInput defines parameters for checking whether a branch exists.
type ExistsInput struct {
	ProjectID  toolutil.StringOrInt `json:"project_id"  jsonschema:"Project ID or URL-encoded path,required"`
	BranchName string               `json:"branch_name" jsonschema:"Branch name to check (param 'branch_name' not 'branch'). Names are case-sensitive,required"`
}

// ExistsOutput is the answer to an existence check: the branch asked about
// and whether GitLab found it. GitLab answers HEAD with a status and no body,
// so nothing else about the branch is known.
type ExistsOutput struct {
	toolutil.HintableOutput
	ProjectID  string `json:"project_id"`
	BranchName string `json:"branch_name"`
	Exists     bool   `json:"exists"`
}

// Exists checks whether a branch exists with HEAD
// /projects/:id/repository/branches/:branch, which GitLab answers 204 when
// the repository holds the branch and 404 when it does not, without reading
// the branch. A 404 is the answer exists=false; GitLab answers a project the
// token cannot see with the same 404, which a body-less HEAD cannot tell
// apart. client-go has no method for the route, so the request is built here.
func Exists(ctx context.Context, client *gitlabclient.Client, input ExistsInput) (ExistsOutput, error) {
	const op = "branchExists"
	if err := ctx.Err(); err != nil {
		return ExistsOutput{}, err
	}
	if input.ProjectID == "" {
		return ExistsOutput{}, errors.New(op + ": project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.BranchName == "" {
		return ExistsOutput{}, toolutil.ErrRequiredString(op, paramBranchName)
	}
	path := fmt.Sprintf(branchPathFormat, gl.PathEscape(string(input.ProjectID)), gl.PathEscape(input.BranchName))
	req, err := client.GL().NewRequest(http.MethodHead, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ExistsOutput{}, toolutil.WrapErr(op, err)
	}
	out := ExistsOutput{ProjectID: string(input.ProjectID), BranchName: input.BranchName, Exists: true}
	if _, err = client.GL().Do(req, nil); err != nil {
		if toolutil.IsNotFound(err) {
			out.Exists = false
			return out, nil
		}
		if toolutil.IsPermissionRefusal(err) {
			return ExistsOutput{}, toolutil.WrapErrWithHint(op, err,
				"checking a branch requires read access to the project's repository; verify project_id with project.get")
		}
		return ExistsOutput{}, toolutil.WrapErr(op, err)
	}
	return out, nil
}
