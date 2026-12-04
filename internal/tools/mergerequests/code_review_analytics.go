// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergerequests

import (
	"context"
	"errors"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// codeReviewAnalyticsPath is GET /analytics/code_review, mounted by
// ee/lib/api/analytics/code_review_analytics.rb for a project named in the
// query. client-go has no method for it, so the request is built here.
const codeReviewAnalyticsPath = "analytics/code_review"

// opCodeReviewAnalytics names the operation in every error the handler
// returns.
const opCodeReviewAnalytics = "mrCodeReviewAnalytics"

// hintCodeReviewAnalyticsRefused is what a refusal names: GitLab answers the
// route to a user who may read the project's code review analytics, a
// Premium feature (doc/user/analytics/code_review_analytics.md) granted from
// the Reporter role.
const hintCodeReviewAnalyticsRefused = "code review analytics need GitLab Premium or Ultimate and at least the Reporter role in the project, so verify project_id with project.get"

// CodeReviewAnalyticsInput names the project and narrows its open merge
// requests by label and milestone, each also negated, which is every param
// the route declares beside the page.
type CodeReviewAnalyticsInput struct {
	ProjectID         int64    `json:"project_id"                     jsonschema:"Numeric ID of the project (the route takes no path),required"`
	LabelName         []string `json:"label_name,omitempty"           jsonschema:"Only merge requests carrying every one of these labels"`
	MilestoneTitle    string   `json:"milestone_title,omitempty"      jsonschema:"Only merge requests in the milestone with this title"`
	NotLabelName      []string `json:"not_label_name,omitempty"       jsonschema:"Only merge requests carrying none of these labels (sent as not[label_name])"`
	NotMilestoneTitle string   `json:"not_milestone_title,omitempty"  jsonschema:"Only merge requests outside the milestone with this title (sent as not[milestone_title])"`
	toolutil.PaginationInput
}

// codeReviewAnalyticsQuery is the query the route reads: the project, the
// two filters as an array and a title, the same two under not, and the page.
type codeReviewAnalyticsQuery struct {
	gl.ListOptions
	ProjectID      int64                   `url:"project_id"                     json:"project_id"`
	LabelName      []string                `url:"label_name,omitempty,brackets"  json:"label_name,omitempty"`
	MilestoneTitle string                  `url:"milestone_title,omitempty"      json:"milestone_title,omitempty"`
	Not            *codeReviewAnalyticsNot `url:"not,omitempty"                  json:"not,omitempty"`
}

// codeReviewAnalyticsNot is the negated half of the query, sent as not[...].
type codeReviewAnalyticsNot struct {
	LabelName      []string `url:"label_name,omitempty,brackets" json:"label_name,omitempty"`
	MilestoneTitle string   `url:"milestone_title,omitempty"     json:"milestone_title,omitempty"`
}

// CodeReviewDiffStatsOutput is the size of a merge request's change as the
// analytics entity counts it.
type CodeReviewDiffStatsOutput struct {
	Additions    *int64 `json:"additions,omitempty"`
	Deletions    *int64 `json:"deletions,omitempty"`
	CommitsCount *int64 `json:"commits_count,omitempty"`
}

// CodeReviewMergeRequestOutput is one open merge request with its review
// metrics, as API::Entities::Analytics::CodeReview::MergeRequest renders it.
type CodeReviewMergeRequestOutput struct {
	ID          int64                       `json:"id"`
	IID         int64                       `json:"iid"`
	ProjectID   int64                       `json:"project_id"`
	Title       string                      `json:"title"`
	Description string                      `json:"description,omitempty"`
	State       string                      `json:"state"`
	CreatedAt   string                      `json:"created_at,omitempty"`
	UpdatedAt   string                      `json:"updated_at,omitempty"`
	WebURL      string                      `json:"web_url"`
	Milestone   *toolutil.MRMilestoneOutput `json:"milestone,omitempty"`
	Author      *toolutil.UserBasicOutput   `json:"author,omitempty"`
	ApprovedBy  []toolutil.UserBasicOutput  `json:"approved_by"`
	NotesCount  int64                       `json:"notes_count"`
	ReviewTime  *int64                      `json:"review_time,omitempty" jsonschema:"Hours since the first review comment, absent when no review has started"`
	DiffStats   *CodeReviewDiffStatsOutput  `json:"diff_stats,omitempty"`
}

// CodeReviewAnalyticsOutput holds one page of a project's open merge
// requests with their review metrics.
type CodeReviewAnalyticsOutput struct {
	toolutil.HintableOutput
	MergeRequests []CodeReviewMergeRequestOutput `json:"merge_requests"`
	Pagination    toolutil.PaginationOutput      `json:"pagination"`
}

// codeReviewMergeRequestAPI is the entity as GitLab sends it.
type codeReviewMergeRequestAPI struct {
	ID          int64                      `json:"id"`
	IID         int64                      `json:"iid"`
	ProjectID   int64                      `json:"project_id"`
	Title       string                     `json:"title"`
	Description string                     `json:"description"`
	State       string                     `json:"state"`
	CreatedAt   *time.Time                 `json:"created_at"`
	UpdatedAt   *time.Time                 `json:"updated_at"`
	WebURL      string                     `json:"web_url"`
	Milestone   *gl.Milestone              `json:"milestone"`
	Author      *toolutil.UserBasicOutput  `json:"author"`
	ApprovedBy  []toolutil.UserBasicOutput `json:"approved_by"`
	NotesCount  int64                      `json:"notes_count"`
	ReviewTime  *int64                     `json:"review_time"`
	DiffStats   *CodeReviewDiffStatsOutput `json:"diff_stats"`
}

// CodeReviewAnalytics lists one page of a project's open merge requests with
// the review metrics Code Review Analytics shows: comments, approvers, hours
// in review and the size of the change. GitLab pages the route by offset.
func CodeReviewAnalytics(ctx context.Context, client *gitlabclient.Client, input CodeReviewAnalyticsInput) (CodeReviewAnalyticsOutput, error) {
	if err := ctx.Err(); err != nil {
		return CodeReviewAnalyticsOutput{}, err
	}
	if input.ProjectID <= 0 {
		return CodeReviewAnalyticsOutput{}, errors.New(opCodeReviewAnalytics + ": project_id is required as the project's numeric ID, which project.get reports for a path")
	}
	query := codeReviewAnalyticsQuery{
		ProjectID:      input.ProjectID,
		LabelName:      input.LabelName,
		MilestoneTitle: input.MilestoneTitle,
	}
	if len(input.NotLabelName) > 0 || input.NotMilestoneTitle != "" {
		query.Not = &codeReviewAnalyticsNot{LabelName: input.NotLabelName, MilestoneTitle: input.NotMilestoneTitle}
	}
	toolutil.ApplyListOptions(&query.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	req, err := client.GL().NewRequest(http.MethodGet, codeReviewAnalyticsPath, &query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return CodeReviewAnalyticsOutput{}, toolutil.WrapErr(opCodeReviewAnalytics, err)
	}
	var rows []codeReviewMergeRequestAPI
	resp, err := client.GL().Do(req, &rows)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return CodeReviewAnalyticsOutput{}, toolutil.WrapErrWithHint(opCodeReviewAnalytics, err, hintCodeReviewAnalyticsRefused)
		}
		return CodeReviewAnalyticsOutput{}, toolutil.WrapErr(opCodeReviewAnalytics, err)
	}
	out := make([]CodeReviewMergeRequestOutput, len(rows))
	for i := range rows {
		out[i] = codeReviewMergeRequestOutput(&rows[i])
	}
	return CodeReviewAnalyticsOutput{MergeRequests: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// codeReviewMergeRequestOutput converts one row, its times in RFC 3339 and
// an empty approver list as [] rather than null.
func codeReviewMergeRequestOutput(r *codeReviewMergeRequestAPI) CodeReviewMergeRequestOutput {
	approvedBy := r.ApprovedBy
	if approvedBy == nil {
		approvedBy = []toolutil.UserBasicOutput{}
	}
	out := CodeReviewMergeRequestOutput{
		ID:          r.ID,
		IID:         r.IID,
		ProjectID:   r.ProjectID,
		Title:       r.Title,
		Description: r.Description,
		State:       r.State,
		CreatedAt:   toolutil.RFC3339Ptr(r.CreatedAt),
		UpdatedAt:   toolutil.RFC3339Ptr(r.UpdatedAt),
		WebURL:      r.WebURL,
		Author:      r.Author,
		ApprovedBy:  approvedBy,
		NotesCount:  r.NotesCount,
		ReviewTime:  r.ReviewTime,
		DiffStats:   r.DiffStats,
	}
	if r.Milestone != nil {
		out.Milestone = mrMilestoneOutputPtr(r.Milestone)
	}
	return out
}
