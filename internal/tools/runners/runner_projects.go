// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package runners

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projects"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// runnerProjectsPathFormat is GET /runners/:id/projects, the projects a
// runner is assigned to. client-go has no method for it, so the request is
// built here.
const runnerProjectsPathFormat = "runners/%d/projects"

// opListRunnerProjects names the operation in every error the handler
// returns.
const opListRunnerProjects = "list runner projects"

// hintRunnerProjectsForbidden is what a refusal of the read names. GitLab
// checks read_runner on the runner itself (authenticate_show_runner! in
// lib/api/ci/runners.rb), which Ci::RunnerPolicy grants an administrator on
// any runner, and on a project or group runner to a user who may read the
// runners of a project or group it is assigned to.
const hintRunnerProjectsForbidden = "the token's user cannot read this runner: an administrator reads any runner, and a project or group runner is readable through a project or group it is assigned to where the user may read runners (Maintainer or above)"

// ListProjectsInput names the runner whose projects are listed, and the page.
type ListProjectsInput struct {
	RunnerID int64 `json:"runner_id" jsonschema:"Runner ID,required"`
	toolutil.PaginationInput
}

// ProjectListOutput holds a page of the projects a runner is assigned to.
// GitLab renders each of them as Entities::BasicProjectDetails
// (lib/api/ci/runners.rb), which is internal/tools/projects' BasicOutput.
// The list is what ProjectsFinder leaves the caller to see, so a project the
// token's user cannot read is not on it even when the runner serves it. An
// instance runner is assigned to no project and answers an empty list.
type ProjectListOutput struct {
	toolutil.HintableOutput
	Projects   []projects.BasicOutput    `json:"projects"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListProjects lists the projects a runner is assigned to, the full project
// rows runner.get carries only the names and paths of. GitLab pages the
// route by offset alone.
func ListProjects(ctx context.Context, client *gitlabclient.Client, input ListProjectsInput) (ProjectListOutput, error) {
	if input.RunnerID <= 0 {
		return ProjectListOutput{}, errors.New(errRunnerIDRequired)
	}
	if err := ctx.Err(); err != nil {
		return ProjectListOutput{}, toolutil.WrapErrWithMessage(toolutil.ErrMsgContextCanceled, err)
	}

	var query gl.ListOptions
	toolutil.ApplyListOptions(&query, input.PaginationInput, toolutil.KeysetPaginationInput{})
	path := fmt.Sprintf(runnerProjectsPathFormat, input.RunnerID)
	req, err := client.GL().NewRequest(http.MethodGet, path, &query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ProjectListOutput{}, toolutil.WrapErr(opListRunnerProjects, err)
	}
	var list []*gl.Project
	resp, err := client.GL().Do(req, &list)
	if err != nil {
		return ProjectListOutput{}, wrapRunnerProjectsErr(err)
	}

	items := make([]projects.BasicOutput, 0, len(list))
	for _, p := range list {
		items = append(items, projects.ToBasicOutput(p))
	}
	return ProjectListOutput{Projects: items, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// wrapRunnerProjectsErr names what the caller can do about a refused read: a
// runner_id GitLab does not know, or a runner the token's user may not read.
func wrapRunnerProjectsErr(err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(opListRunnerProjects, err, hintRunnerNotFound)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(opListRunnerProjects, err, hintRunnerProjectsForbidden)
	default:
		return toolutil.WrapErr(opListRunnerProjects, err)
	}
}
