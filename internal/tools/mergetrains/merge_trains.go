// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergetrains

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ListProjectInput defines parameters for listing project merge trains. It
// mirrors gl.ListMergeTrainsOptions (scope, sort), with offset pagination
// through the embedded PaginationInput. Its keyset fields are not offered,
// since GitLab pages this list by offset alone, and neither is the order_by
// of the embedded gl.ListOptions, which the route does not declare (issue
// 1670).
type ListProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Scope     string               `json:"scope,omitempty" jsonschema:"Filter by scope: active, complete"`
	Sort      string               `json:"sort,omitempty" jsonschema:"Sort order: asc or desc"`
	toolutil.PaginationInput
}

// ListBranchInput defines parameters for listing MRs in a merge train for a
// specific branch. It mirrors gl.ListMergeTrainsOptions (scope, sort), with
// offset pagination alone; the route declares no order_by (issue 1670).
type ListBranchInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	TargetBranch string               `json:"target_branch" jsonschema:"Target branch name,required"`
	Scope        string               `json:"scope,omitempty" jsonschema:"Filter by scope: active, complete"`
	Sort         string               `json:"sort,omitempty" jsonschema:"Sort order: asc or desc"`
	toolutil.PaginationInput
}

// GetInput defines parameters for getting a merge request on a merge train.
type GetInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MergeRequestID int64                `json:"merge_request_iid" jsonschema:"Merge request internal ID,required"`
}

// AddInput defines parameters for adding a merge request to a merge train. It
// mirrors gl.AddMergeRequestToMergeTrainOptions (auto_merge, sha, squash, and
// the deprecated when_pipeline_succeeds).
type AddInput struct {
	ProjectID            toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MergeRequestID       int64                `json:"merge_request_iid" jsonschema:"Merge request internal ID,required"`
	AutoMerge            bool                 `json:"auto_merge,omitempty" jsonschema:"Add the merge request to the train once its checks pass, instead of immediately"`
	SHA                  string               `json:"sha,omitempty" jsonschema:"Head SHA of the merge request to verify"`
	Squash               bool                 `json:"squash,omitempty" jsonschema:"Squash commits when merging"`
	WhenPipelineSucceeds bool                 `json:"when_pipeline_succeeds,omitempty" jsonschema:"Deprecated in 17.11. Use auto_merge instead. Merge only when the pipeline succeeds"`
}

// MergeRequestOutput mirrors gl.MergeTrainMergeRequest, the merge request
// embedded on the merge-train "merge_request" key, surfacing every SDK field.
type MergeRequestOutput struct {
	ID          int64  `json:"id"`
	IID         int64  `json:"iid"`
	ProjectID   int64  `json:"project_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	State       string `json:"state"`
	CreatedAt   string `json:"created_at,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
}

// Output represents a merge train entry, mirroring gl.MergeTrain with full
// nested objects for the merge_request, user, and pipeline sub-objects.
type Output struct {
	toolutil.HintableOutput
	ID           int64                        `json:"id"`
	MergeRequest MergeRequestOutput           `json:"merge_request"`
	User         *toolutil.BasicUserOutput    `json:"user,omitempty"`
	Pipeline     *toolutil.PipelineInfoOutput `json:"pipeline,omitempty"`
	TargetBranch string                       `json:"target_branch"`
	Status       string                       `json:"status"`
	Duration     *int64                       `json:"duration,omitempty"`
	CreatedAt    string                       `json:"created_at,omitempty"`
	UpdatedAt    string                       `json:"updated_at,omitempty"`
	MergedAt     string                       `json:"merged_at,omitempty"`
}

// ListOutput wraps a list of merge train entries.
type ListOutput struct {
	toolutil.HintableOutput
	Trains     []Output                  `json:"trains"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// AddOutput is what an add answers: the train of the merge request's target
// branch, and whether the merge request is still to be added to it.
type AddOutput struct {
	toolutil.HintableOutput
	// Scheduled is GitLab's 202, which it answers instead of 201 when
	// auto-merge is set and the merge request has no car yet. The body is the
	// target branch's train either way, so without it a caller reads other
	// merge requests, or none, as the result of its own add.
	Scheduled  bool                      `json:"scheduled,omitempty" jsonschema:"True when GitLab adds the merge request to the train once its checks pass and it is not on it yet"`
	Trains     []Output                  `json:"trains"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// trainMeasures is how long a car took, as GitLab sends it: null for a car
// whose train has not run, which client-go's MergeTrain decodes as int64 and
// so reads as 0. Read from the captured response (ADR-0021). The car's
// pipeline carries no duration to read, since it is rendered with
// API::Entities::Ci::PipelineBasic.
type trainMeasures struct {
	Duration *int64 `json:"duration"`
}

// pipelineBasicOutput converts the car's pipeline into the keys
// ee/lib/api/entities/merge_trains/car.rb renders it with,
// API::Entities::Ci::PipelineBasic, returning nil when the car has none.
// client-go decodes it into the full gl.Pipeline, whose other fields GitLab
// never sends here, so they are left out rather than published empty.
func pipelineBasicOutput(p *gl.Pipeline) *toolutil.PipelineInfoOutput {
	if p == nil {
		return nil
	}
	return &toolutil.PipelineInfoOutput{
		ID:        p.ID,
		IID:       p.IID,
		ProjectID: p.ProjectID,
		Status:    p.Status,
		Source:    string(p.Source),
		Ref:       p.Ref,
		SHA:       p.SHA,
		WebURL:    p.WebURL,
		UpdatedAt: toolutil.FormatTimePtr(p.UpdatedAt),
		CreatedAt: toolutil.FormatTimePtr(p.CreatedAt),
	}
}

// capturedOutput converts one car client-go decoded with the measures the
// captured answer to its request carried, or reports under op an answer the
// reader cannot hold.
func capturedOutput(op string, mt *gl.MergeTrain, captured *gitlabclient.ResponseCapture) (Output, error) {
	var measures trainMeasures
	if err := captured.Decode(&measures); err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	out := toOutput(mt, measures)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// capturedTrains reads the same off a list answer, one per car in order, the
// count held to what the SDK decoded.
func capturedTrains(op string, captured *gitlabclient.ResponseCapture, decoded int) ([]trainMeasures, error) {
	var measures []trainMeasures
	if err := captured.Decode(&measures); err != nil {
		return nil, toolutil.WrapErr(op, err)
	}
	if len(measures) != decoded {
		return nil, toolutil.WrapErr(op, fmt.Errorf("the captured answer holds %d merge train cars and the SDK decoded %d", len(measures), decoded))
	}
	return measures, nil
}

// toOutput converts a [gl.MergeTrain] into the package's [Output], mirroring
// the embedded merge request, user, and pipeline sub-objects as nested
// shapes and writing every timestamp in the wire form via [toolutil.RFC3339Ptr].
// The car's duration comes from measures, what GitLab sent.
func toOutput(mt *gl.MergeTrain, measures trainMeasures) Output {
	if mt == nil {
		return Output{}
	}
	out := Output{
		ID:           mt.ID,
		User:         toolutil.NewBasicUserOutput(mt.User),
		Pipeline:     pipelineBasicOutput(mt.Pipeline),
		TargetBranch: mt.TargetBranch,
		Status:       mt.Status,
		Duration:     measures.Duration,
	}
	if mt.MergeRequest != nil {
		out.MergeRequest = MergeRequestOutput{
			ID:          mt.MergeRequest.ID,
			IID:         mt.MergeRequest.IID,
			ProjectID:   mt.MergeRequest.ProjectID,
			Title:       mt.MergeRequest.Title,
			Description: mt.MergeRequest.Description,
			State:       mt.MergeRequest.State,
			WebURL:      mt.MergeRequest.WebURL,
		}
		out.MergeRequest.CreatedAt = toolutil.RFC3339Ptr(mt.MergeRequest.CreatedAt)
		out.MergeRequest.UpdatedAt = toolutil.RFC3339Ptr(mt.MergeRequest.UpdatedAt)
	}
	out.CreatedAt = toolutil.RFC3339Ptr(mt.CreatedAt)
	out.UpdatedAt = toolutil.RFC3339Ptr(mt.UpdatedAt)
	out.MergedAt = toolutil.RFC3339Ptr(mt.MergedAt)
	return out
}

// ListProjectMergeTrains lists all merge trains in a project via the
// GitLab Merge trains API (GET /projects/:id/merge_trains). Merge
// trains require a Premium license.
func ListProjectMergeTrains(ctx context.Context, client *gitlabclient.Client, input ListProjectInput) (ListOutput, error) {
	if input.ProjectID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	opts := &gl.ListMergeTrainsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Scope != "" {
		opts.Scope = new(input.Scope)
	}
	if input.Sort != "" {
		opts.Sort = new(input.Sort)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	trains, resp, err := client.GL().MergeTrains.ListProjectMergeTrains(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("gitlab_list_project_merge_trains", err, http.StatusNotFound, "verify project_id with project.get. Merge trains require Premium license")
	}
	return toListOutput("gitlab_list_project_merge_trains", trains, resp, captured)
}

// ListMergeRequestInMergeTrain lists the merge requests currently
// sitting on the merge train for a specific target branch via the
// GitLab Merge trains API (GET /projects/:id/merge_trains/:target_branch).
func ListMergeRequestInMergeTrain(ctx context.Context, client *gitlabclient.Client, input ListBranchInput) (ListOutput, error) {
	if input.ProjectID == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.TargetBranch == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("target_branch")
	}
	opts := &gl.ListMergeTrainsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Scope != "" {
		opts.Scope = new(input.Scope)
	}
	if input.Sort != "" {
		opts.Sort = new(input.Sort)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	trains, resp, err := client.GL().MergeTrains.ListMergeRequestInMergeTrain(string(input.ProjectID), input.TargetBranch, opts, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("gitlab_list_merge_request_in_merge_train", err, http.StatusNotFound, "verify project_id and target_branch. Merge trains require Premium license")
	}
	return toListOutput("gitlab_list_merge_request_in_merge_train", trains, resp, captured)
}

// GetMergeRequestOnMergeTrain retrieves the merge train status for a
// single merge request via the GitLab Merge trains API
// (GET /projects/:id/merge_trains/merge_requests/:merge_request_iid).
// Returns the active train entry or a 404 when the MR is not on a
// merge train.
func GetMergeRequestOnMergeTrain(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.MergeRequestID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("gitlab_get_merge_request_on_merge_train", "merge_request_iid")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	train, _, err := client.GL().MergeTrains.GetMergeRequestOnAMergeTrain(string(input.ProjectID), input.MergeRequestID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("gitlab_get_merge_request_on_merge_train", err, http.StatusNotFound, "verify project_id and merge_request_iid. The MR must be on a merge train")
	}
	return capturedOutput("gitlab_get_merge_request_on_merge_train", train, captured)
}

// AddMergeRequestToMergeTrain adds a merge request to a project's
// merge train via the GitLab Merge trains API
// (POST /projects/:id/merge_trains/merge_requests/:merge_request_iid).
// Optional AutoMerge/SHA/Squash parameters forward to the underlying
// client-go options. Requires the MR to be approved with a passing
// pipeline, unless auto-merge leaves the add for when they are; merge
// trains require a Premium license.
func AddMergeRequestToMergeTrain(ctx context.Context, client *gitlabclient.Client, input AddInput) (AddOutput, error) {
	if input.ProjectID == "" {
		return AddOutput{}, toolutil.ErrFieldRequired("project_id")
	}
	if input.MergeRequestID <= 0 {
		return AddOutput{}, toolutil.ErrRequiredInt64("gitlab_add_merge_request_to_merge_train", "merge_request_iid")
	}
	opts := &gl.AddMergeRequestToMergeTrainOptions{}
	if input.AutoMerge {
		opts.AutoMerge = new(true)
	}
	if input.SHA != "" {
		opts.SHA = new(input.SHA)
	}
	if input.Squash {
		opts.Squash = new(true)
	}
	if input.WhenPipelineSucceeds {
		opts.WhenPipelineSucceeds = new(true) //nolint:staticcheck // SA1019: mirrored for 1:1 SDK fidelity; use auto_merge.
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	trains, resp, err := client.GL().MergeTrains.AddMergeRequestToMergeTrain(string(input.ProjectID), input.MergeRequestID, opts, gl.WithContext(ctx))
	if err != nil {
		// GitLab answers a caller who may not merge the request with 401
		// (ee/lib/api/merge_trains.rb:168). Its 403 is the read check every
		// merge train route runs first (:10-12), which is not the merge right,
		// so only the 401 earns this hint.
		if toolutil.IsHTTPStatus(err, http.StatusUnauthorized) && toolutil.IsPermissionRefusal(err) {
			return AddOutput{}, toolutil.WrapErrWithHint("gitlab_add_merge_request_to_merge_train", err,
				"adding a merge request to a merge train needs the right to merge it into its target branch; read the branch's protection with branch.get_protected")
		}
		return AddOutput{}, toolutil.WrapErrWithStatusHint("gitlab_add_merge_request_to_merge_train", err, http.StatusBadRequest, "verify the MR is approved and pipeline passed. Merge trains require Premium license")
	}
	train, err := toListOutput("gitlab_add_merge_request_to_merge_train", trains, resp, captured)
	return AddOutput{Scheduled: resp.StatusCode == http.StatusAccepted, Trains: train.Trains, Pagination: train.Pagination}, err
}

// toListOutput converts a slice of [gl.MergeTrain] entries into a
// paginated [ListOutput] using the supplied GitLab [gl.Response] for
// pagination metadata, each car with the measures its captured answer
// carried, or reports the answer the reader cannot hold.
func toListOutput(op string, trains []*gl.MergeTrain, resp *gl.Response, captured *gitlabclient.ResponseCapture) (ListOutput, error) {
	measures, err := capturedTrains(op, captured, len(trains))
	if err != nil {
		return ListOutput{}, err
	}
	out := ListOutput{
		Trains:     make([]Output, 0, len(trains)),
		Pagination: toolutil.PaginationFromResponse(resp),
	}
	for i, t := range trains {
		out.Trains = append(out.Trains, toOutput(t, measures[i]))
	}
	toolutil.FillEmbeddedUsers(captured, &out.Trains)
	return out, nil
}
