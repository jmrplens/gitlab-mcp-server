// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergerequests

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two dependency routes client-go has no method for: the merge requests
// a merge request blocks, and one dependency of it read by its ID. Both are
// mounted by ee/lib/api/merge_request_dependencies.rb and render
// EE::API::Entities::MergeRequestDependency, the entity the dependency list
// renders, so the requests are built here and decoded into client-go's
// MergeRequestDependency with the blocked merge request read off the capture.
const (
	blockeesPathFormat   = "projects/%s/merge_requests/%d/blockees"
	dependencyPathFormat = "projects/%s/merge_requests/%d/blocks/%d"
)

// Operation names the two handlers open their errors with.
const (
	opListBlockees  = "mrListBlockees"
	opGetDependency = "mrGetDependency"
)

// hintDependencyID is what a dependency GitLab does not find names: the ID
// the route takes is the dependency's own.
const hintDependencyID = "block_id is the id of a dependency, as merge_request.dependencies_list and merge_request.dependency_create report it, not the blocking merge request's own id or IID"

// hintDependenciesPremium is what a refusal for want of a license names:
// merge request dependencies are a Premium feature
// (doc/user/project/merge_requests/dependencies.md).
const hintDependenciesPremium = "MR dependencies require GitLab Premium or Ultimate"

// BlockeesInput names the merge request whose blocked merge requests are
// listed, and the page.
type BlockeesInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid" jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	toolutil.PaginationInput
}

// BlockeesOutput holds one page of the dependencies in which a merge request
// is the blocker: each names, as blocked_merge_request, a merge request that
// cannot merge until this one does.
type BlockeesOutput struct {
	toolutil.HintableOutput
	Blockees   []DependencyOutput        `json:"blockees"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// GetDependencyInput names one dependency of a merge request.
type GetDependencyInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid" jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	BlockID   int64                `json:"block_id"          jsonschema:"ID of the dependency: the id of a dependencies_list entry, not the blocking merge request's own id,required"`
}

// checkMergeRequestRef refuses a call that does not name the merge request,
// before anything reaches GitLab.
func checkMergeRequestRef(ctx context.Context, op string, projectID toolutil.StringOrInt, mrIID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if projectID == "" {
		return errors.New(op + ": project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if mrIID <= 0 {
		return toolutil.ErrRequiredInt64(op, "merge_request_iid")
	}
	return nil
}

// ListBlockees lists one page of the merge requests a merge request blocks,
// the other direction of merge_request.dependencies_list. GitLab pages the
// route by offset alone.
func ListBlockees(ctx context.Context, client *gitlabclient.Client, input BlockeesInput) (BlockeesOutput, error) {
	if err := checkMergeRequestRef(ctx, opListBlockees, input.ProjectID, input.MRIID); err != nil {
		return BlockeesOutput{}, err
	}
	var query gl.ListOptions
	toolutil.ApplyListOptions(&query, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(blockeesPathFormat, gl.PathEscape(string(input.ProjectID)), input.MRIID)
	req, err := client.GL().NewRequest(http.MethodGet, path, &query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return BlockeesOutput{}, toolutil.WrapErr(opListBlockees, err)
	}
	var deps []gl.MergeRequestDependency
	resp, err := client.GL().Do(req, &deps)
	if err != nil {
		return BlockeesOutput{}, wrapDependencyReadErr(opListBlockees, err, hintVerifyMR)
	}
	extras, err := capturedDependencies(captured, len(deps))
	if err != nil {
		return BlockeesOutput{}, toolutil.WrapErr(opListBlockees, err)
	}
	out := make([]DependencyOutput, len(deps))
	for i := range deps {
		out[i] = dependencyToOutput(&deps[i], extras[i])
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return BlockeesOutput{Blockees: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// GetDependency reads one dependency of a merge request by its ID, both ends
// of it included.
func GetDependency(ctx context.Context, client *gitlabclient.Client, input GetDependencyInput) (DependencyOutput, error) {
	if err := checkMergeRequestRef(ctx, opGetDependency, input.ProjectID, input.MRIID); err != nil {
		return DependencyOutput{}, err
	}
	if input.BlockID <= 0 {
		return DependencyOutput{}, toolutil.ErrRequiredInt64(opGetDependency, "block_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	path := fmt.Sprintf(dependencyPathFormat, gl.PathEscape(string(input.ProjectID)), input.MRIID, input.BlockID)
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return DependencyOutput{}, toolutil.WrapErr(opGetDependency, err)
	}
	var dep gl.MergeRequestDependency
	if _, err = client.GL().Do(req, &dep); err != nil {
		return DependencyOutput{}, wrapDependencyReadErr(opGetDependency, err, hintDependencyID)
	}
	var extra dependencyExtra
	if err = captured.Decode(&extra); err != nil {
		return DependencyOutput{}, toolutil.WrapErr(opGetDependency, err)
	}
	out := dependencyToOutput(&dep, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// wrapDependencyReadErr names what the caller can do about a refused read: a
// license without dependencies, or an identifier GitLab does not know.
func wrapDependencyReadErr(op string, err error, notFoundHint string) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, notFoundHint)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintDependenciesPremium)
	default:
		return toolutil.WrapErr(op, err)
	}
}
