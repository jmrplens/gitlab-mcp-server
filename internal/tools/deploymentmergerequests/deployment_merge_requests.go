// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package deploymentmergerequests

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ListInput is the input for listing deployment merge requests. The deployment
// merge requests endpoint shares its query options with the project merge
// request list endpoint (gl.ListMergeRequestsOptions), so this mirrors the same
// filters for 1:1 fidelity with client-go.
//
// Three of those options are left out because this route declares them and
// never reads them. lib/api/deployments.rb takes merge_requests_base_params
// and presents `Entities::MergeRequestBasic, current_user: current_user`
// whatever the request said. All three are turned into presenter options by
// serializer_options_for in lib/api/merge_requests.rb, which this route does
// not call: view=simple selects MergeRequestSimple there, with_labels_details
// is passed through to the entity there, and with_merge_status_recheck is
// inverted into skip_merge_status_recheck there. Here MergeRequestBasic is
// given none of them, so it renders label titles and rechecks the merge
// status on every call, and MergeRequestsFinder reads none of the three.
type ListInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"    jsonschema:"Project ID or URL-encoded path,required"`
	DeploymentID int64                `json:"deployment_id" jsonschema:"Deployment ID,required"`

	State               string                     `json:"state,omitempty"           jsonschema:"Filter by state: opened, closed, locked, merged, or all (default all)"`
	OrderBy             string                     `json:"order_by,omitempty"        jsonschema:"Order by: created_at, updated_at, merged_at, label_priority, priority, milestone_due, popularity, or title (default created_at)"`
	Sort                string                     `json:"sort,omitempty"            jsonschema:"Sort order: asc or desc"`
	ApprovedByIDs       toolutil.ApproverIDsFilter `json:"approved_by_ids,omitempty" jsonschema:"Filter by MRs approved by all listed user IDs. Accepts user IDs, or exactly one of \"Any\" (approved by someone) or \"None\" (unapproved)"`
	ApprovedByUsernames []string                   `json:"approved_by_usernames,omitempty" jsonschema:"Filter by MRs approved by all listed usernames"`
	ApproverIDs         toolutil.ApproverIDsFilter `json:"approver_ids,omitempty"    jsonschema:"Filter by MRs with all listed users as eligible approvers. Accepts user IDs, or exactly one of \"Any\" (has approvers) or \"None\" (has none)"`
	AssigneeID          toolutil.StringOrInt       `json:"assignee_id,omitempty"     jsonschema:"Filter by assignee: a user ID, None for merge requests nobody is assigned, or Any for those somebody is"`
	AuthorID            int64                      `json:"author_id,omitempty"       jsonschema:"Filter by author user ID"`
	AuthorUsername      string                     `json:"author_username,omitempty" jsonschema:"Filter by author username"`
	NotAuthorUsername   string                     `json:"not_author_username,omitempty" jsonschema:"Exclude MRs authored by this username"`
	ReviewerID          toolutil.StringOrInt       `json:"reviewer_id,omitempty"         jsonschema:"Filter by reviewer: a user ID, None for merge requests with no reviewer, or Any for those with one"`
	ReviewerUsername    string                     `json:"reviewer_username,omitempty"   jsonschema:"Filter by reviewer username"`
	Labels              []string                   `json:"labels,omitempty"          jsonschema:"Label names to filter by"`
	NotLabels           []string                   `json:"not_labels,omitempty"      jsonschema:"Label names to exclude"`
	Milestone           string                     `json:"milestone,omitempty"       jsonschema:"Milestone title to filter by"`
	Scope               string                     `json:"scope,omitempty"           jsonschema:"Filter by scope: created_by_me, assigned_to_me, reviews_for_me, or all"`
	Search              string                     `json:"search,omitempty"          jsonschema:"Search in title and description"`
	SourceBranch        string                     `json:"source_branch,omitempty"   jsonschema:"Filter by source branch name"`
	SourceProjectID     int64                      `json:"source_project_id,omitempty" jsonschema:"Filter by the ID of the project the MR's source branch is in, a fork's ID for the MRs opened from it"`
	TargetBranch        string                     `json:"target_branch,omitempty"   jsonschema:"Filter by target branch name"`
	MyReactionEmoji     string                     `json:"my_reaction_emoji,omitempty"   jsonschema:"Filter by MRs the caller reacted to with this emoji (e.g. thumbsup)"`
	WIP                 string                     `json:"wip,omitempty"                 jsonschema:"Filter by draft/WIP status: 'yes' for draft MRs, 'no' for non-draft"`
	CreatedAfter        string                     `json:"created_after,omitempty"   jsonschema:"Return MRs created after date (ISO 8601, e.g. 2025-01-01T00:00:00Z)"`
	CreatedBefore       string                     `json:"created_before,omitempty"  jsonschema:"Return MRs created before date (ISO 8601, e.g. 2025-12-31T23:59:59Z)"`
	UpdatedAfter        string                     `json:"updated_after,omitempty"   jsonschema:"Return MRs updated after date (ISO 8601, e.g. 2025-01-01T00:00:00Z)"`
	UpdatedBefore       string                     `json:"updated_before,omitempty"  jsonschema:"Return MRs updated before date (ISO 8601, e.g. 2025-12-31T23:59:59Z)"`
	Draft               *bool                      `json:"draft,omitempty"           jsonschema:"Filter by draft status (true=only drafts, false=only non-drafts)"`
	NonArchived         *bool                      `json:"non_archived,omitempty"    jsonschema:"Return merge requests from non-archived projects only. Default is true"`
	In                  string                     `json:"in,omitempty"              jsonschema:"Fields the search parameter matches. Accepts title, description, or both joined with a comma. Default is title,description"`
	Environment         string                     `json:"environment,omitempty"     jsonschema:"Filter by MRs deployed to this environment name"`
	DeployedAfter       string                     `json:"deployed_after,omitempty"  jsonschema:"Return MRs deployed after date (ISO 8601)"`
	DeployedBefore      string                     `json:"deployed_before,omitempty" jsonschema:"Return MRs deployed before date (ISO 8601)"`
	AssigneeUsername    []string                   `json:"assignee_username,omitempty"     jsonschema:"Filter by assignee usernames: MRs assigned to all of them. GitLab takes one unless the license carries multiple assignees (Premium or Ultimate). Cannot be combined with assignee_id"`
	MergeUserID         int64                      `json:"merge_user_id,omitempty"         jsonschema:"Filter by the user ID of who merged the MR. Cannot be combined with merge_user_username"`
	MergeUserUsername   string                     `json:"merge_user_username,omitempty"   jsonschema:"Filter by the username of who merged the MR. Cannot be combined with merge_user_id"`
	MergedAfter         string                     `json:"merged_after,omitempty"          jsonschema:"Return MRs merged on or after this time (ISO 8601, e.g. 2025-01-01T00:00:00Z)"`
	MergedBefore        string                     `json:"merged_before,omitempty"         jsonschema:"Return MRs merged on or before this time (ISO 8601, e.g. 2025-12-31T23:59:59Z)"`
	NotAssigneeID       int64                      `json:"not_assignee_id,omitempty"       jsonschema:"Exclude MRs assigned to this user ID"`
	NotAssigneeUsername []string                   `json:"not_assignee_username,omitempty" jsonschema:"Exclude MRs assigned to these usernames. GitLab takes one unless the license carries multiple assignees (Premium or Ultimate)"`
	NotAuthorID         int64                      `json:"not_author_id,omitempty"         jsonschema:"Exclude MRs authored by this user ID"`
	NotMilestone        string                     `json:"not_milestone,omitempty"         jsonschema:"Exclude MRs in this milestone (its title)"`
	NotMyReactionEmoji  string                     `json:"not_my_reaction_emoji,omitempty" jsonschema:"Exclude MRs the caller reacted to with this emoji (e.g. thumbsup)"`
	NotReviewerID       int64                      `json:"not_reviewer_id,omitempty"       jsonschema:"Exclude MRs with this user ID as a reviewer"`
	NotReviewerUsername string                     `json:"not_reviewer_username,omitempty" jsonschema:"Exclude MRs with this username as a reviewer"`

	toolutil.PaginationInput
}

// Output is the canonical merge-request output shape shared with the
// mergerequests domain. The single authoritative definition lives in
// toolutil.MergeRequestOutput; this alias keeps all existing call sites
// within this package unchanged (ADR-0004).
type Output = toolutil.MergeRequestOutput

// DiffRefsOutput mirrors gl.MergeRequestDiffRefs (the diff_refs object with the
// base, head, and start SHAs of a merge request). The canonical definition
// lives in toolutil.DiffRefsOutput; this alias preserves all existing
// references within the package unchanged.
type DiffRefsOutput = toolutil.DiffRefsOutput

// ListOutput is the output for listing deployment merge requests.
type ListOutput struct {
	toolutil.HintableOutput
	MergeRequests []Output                  `json:"merge_requests"`
	Pagination    toolutil.PaginationOutput `json:"pagination"`
}

// List returns merge requests associated with a deployment.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if input.DeploymentID <= 0 {
		return ListOutput{}, toolutil.ErrRequiredInt64("list_deployment_merge_requests", "deployment_id")
	}

	opts, err := buildListOptions(input)
	if err != nil {
		return ListOutput{}, err
	}

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	mrs, resp, err := client.GL().DeploymentMergeRequests.ListDeploymentMergeRequests(string(input.ProjectID), input.DeploymentID, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"source_project_id": input.SourceProjectID}))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("list_deployment_merge_requests", err, http.StatusNotFound, "verify project_id and deployment_id with environment.deployment_list")
	}
	extras, err := toolutil.CapturedMergeRequests(captured, len(mrs))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr("list_deployment_merge_requests", err)
	}

	items := make([]Output, 0, len(mrs))
	for i, mr := range mrs {
		items = append(items, toOutput(mr, extras[i]))
	}
	toolutil.FillEmbeddedUsers(captured, &items)

	return ListOutput{
		MergeRequests: items,
		Pagination:    toolutil.PaginationFromResponse(resp),
	}, nil
}

// buildListOptions maps ListInput onto the shared gl.ListMergeRequestsOptions,
// setting only the filters the caller supplied. Interface-typed ID filters are
// wrapped via the SDK constructors (gl.AssigneeID, gl.ApproverIDs); date filters
// are parsed with toolutil.ParseTimeInputs, which refuses one it cannot read;
// offset pagination is applied via toolutil.ApplyListOptions.
func buildListOptions(input ListInput) (*gl.ListMergeRequestsOptions, error) {
	opts := &gl.ListMergeRequestsOptions{}

	applyStringFilters(input, opts)
	applyLabelAndBoolFilters(input, opts)
	if err := applyIDFilters(input, opts); err != nil {
		return nil, err
	}
	if err := applyDateFilters(input, opts); err != nil {
		return nil, err
	}

	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	return opts, nil
}

// applyStringFilters sets the scalar string filters that are forwarded verbatim
// to the GitLab API, mapping each non-empty ListInput field onto its
// gl.ListMergeRequestsOptions *string counterpart.
func applyStringFilters(input ListInput, opts *gl.ListMergeRequestsOptions) {
	filters := []struct {
		value  string
		target **string
	}{
		{input.State, &opts.State},
		{input.OrderBy, &opts.OrderBy},
		{input.Sort, &opts.Sort},
		{input.AuthorUsername, &opts.AuthorUsername},
		{input.NotAuthorUsername, &opts.NotAuthorUsername},
		{input.ReviewerUsername, &opts.ReviewerUsername},
		{input.Milestone, &opts.Milestone},
		{input.Scope, &opts.Scope},
		{input.Search, &opts.Search},
		{input.SourceBranch, &opts.SourceBranch},
		{input.TargetBranch, &opts.TargetBranch},
		{input.MyReactionEmoji, &opts.MyReactionEmoji},
		{input.WIP, &opts.WIP},
		{input.In, &opts.In},
		{input.Environment, &opts.Environment},
		{input.MergeUserUsername, &opts.MergeUserUsername},
		{input.NotMilestone, &opts.NotMilestone},
		{input.NotMyReactionEmoji, &opts.NotMyReactionEmoji},
		{input.NotReviewerUsername, &opts.NotReviewerUsername},
	}
	for _, f := range filters {
		if f.value != "" {
			v := f.value
			*f.target = &v
		}
	}
}

// applyLabelAndBoolFilters sets the label-name and assignee username list
// filters and the two boolean toggles (draft and non-archived), each of which
// is left unset when the caller supplied no value, so GitLab applies its own
// default rather than ours.
func applyLabelAndBoolFilters(input ListInput, opts *gl.ListMergeRequestsOptions) {
	if labels := labelOptions(input.Labels); labels != nil {
		opts.Labels = labels
	}
	if labels := labelOptions(input.NotLabels); labels != nil {
		opts.NotLabels = labels
	}
	if len(input.AssigneeUsername) > 0 {
		opts.AssigneeUsername = &input.AssigneeUsername
	}
	if len(input.NotAssigneeUsername) > 0 {
		opts.NotAssigneeUsername = &input.NotAssigneeUsername
	}
	if input.Draft != nil {
		opts.Draft = input.Draft
	}
	if input.NonArchived != nil {
		opts.NonArchived = input.NonArchived
	}
}

// applyIDFilters sets the user-ID filters: the assignee and reviewer through
// toolutil.AssigneeFilter and toolutil.ReviewerFilter, which take a user ID,
// None or Any and refuse 0, and the approver filters through the SDK's
// gl.ApproverIDs.
func applyIDFilters(input ListInput, opts *gl.ListMergeRequestsOptions) error {
	if input.AuthorID != 0 {
		opts.AuthorID = new(input.AuthorID)
	}
	if err := applyUserIDFilters(input, opts); err != nil {
		return err
	}
	// An empty approver filter converts to nil, which leaves the option unset.
	approvers, err := input.ApproverIDs.ApproverIDsValue()
	if err != nil {
		return fmt.Errorf("approver_ids: %w", err)
	}
	opts.ApproverIDs = approvers
	approvedBy, err := input.ApprovedByIDs.ApproverIDsValue()
	if err != nil {
		return fmt.Errorf("approved_by_ids: %w", err)
	}
	opts.ApprovedByIDs = approvedBy
	if len(input.ApprovedByUsernames) > 0 {
		opts.ApprovedByUsernames = &input.ApprovedByUsernames
	}
	applyMergeAndNegatedIDFilters(input, opts)
	return nil
}

// applyMergeAndNegatedIDFilters sets the user-ID filters client-go's list
// options model from v3.33.0, each only when the caller gave it: who merged
// the merge request, and the negated author, reviewer and assignee. The
// negated assignee takes a user ID alone: GitLab declares None and Any for it
// as for assignee_id, and Issuables::AssigneeFilter#by_negated_assignee reads
// either as a user ID no user has, which excludes nobody.
func applyMergeAndNegatedIDFilters(input ListInput, opts *gl.ListMergeRequestsOptions) {
	if input.MergeUserID != 0 {
		opts.MergeUserID = new(input.MergeUserID)
	}
	if input.NotAuthorID != 0 {
		opts.NotAuthorID = new(input.NotAuthorID)
	}
	if input.NotReviewerID != 0 {
		opts.NotReviewerID = new(input.NotReviewerID)
	}
	if input.NotAssigneeID != 0 {
		opts.NotAssigneeID = gl.AssigneeID(input.NotAssigneeID)
	}
}

// applyUserIDFilters sets the assignee and reviewer filters, each a user ID,
// None or Any, refusing 0 and anything else no user is before any request
// (issue 1354).
func applyUserIDFilters(input ListInput, opts *gl.ListMergeRequestsOptions) error {
	assignee, err := toolutil.AssigneeFilter("assignee_id", input.AssigneeID)
	if err != nil {
		return err
	}
	reviewer, err := toolutil.ReviewerFilter("reviewer_id", input.ReviewerID)
	if err != nil {
		return err
	}
	opts.AssigneeID, opts.ReviewerID = assignee, reviewer
	return nil
}

// applyDateFilters parses the created, updated, deployed and merged bounds,
// setting each one supplied and refusing the call on the first that does not
// parse.
func applyDateFilters(input ListInput, opts *gl.ListMergeRequestsOptions) error {
	return toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: input.CreatedAfter, Dest: &opts.CreatedAfter},
		toolutil.TimeInput{Field: "created_before", Value: input.CreatedBefore, Dest: &opts.CreatedBefore},
		toolutil.TimeInput{Field: "updated_after", Value: input.UpdatedAfter, Dest: &opts.UpdatedAfter},
		toolutil.TimeInput{Field: "updated_before", Value: input.UpdatedBefore, Dest: &opts.UpdatedBefore},
		toolutil.TimeInput{Field: "deployed_after", Value: input.DeployedAfter, Dest: &opts.DeployedAfter},
		toolutil.TimeInput{Field: "deployed_before", Value: input.DeployedBefore, Dest: &opts.DeployedBefore},
		toolutil.TimeInput{Field: "merged_after", Value: input.MergedAfter, Dest: &opts.MergedAfter},
		toolutil.TimeInput{Field: "merged_before", Value: input.MergedBefore, Dest: &opts.MergedBefore},
	)
}

// labelOptions converts a label-name slice into a *gl.LabelOptions, returning
// nil when the slice is empty so the filter is omitted.
func labelOptions(values []string) *gl.LabelOptions {
	if len(values) == 0 {
		return nil
	}
	labels := gl.LabelOptions(values)
	return &labels
}

// toOutput converts a gl.MergeRequest (the full deployment merge requests
// payload) to the local Output mirror, surfacing every SDK field on its
// canonical json key.
//
// extra carries the keys GitLab's merge request entity sends that no client-go
// merge request struct models, read from the captured response (ADR-0021).
func toOutput(m *gl.MergeRequest, extra toolutil.MergeRequestExtra) Output {
	out := Output{
		ID:                          m.ID,
		IID:                         m.IID,
		ProjectID:                   m.ProjectID,
		SourceProjectID:             m.SourceProjectID,
		TargetProjectID:             m.TargetProjectID,
		Title:                       m.Title,
		Description:                 m.Description,
		State:                       m.State,
		Imported:                    m.Imported,
		ImportedFrom:                m.ImportedFrom,
		SourceBranch:                m.SourceBranch,
		TargetBranch:                m.TargetBranch,
		WebURL:                      m.WebURL,
		DetailedMergeStatus:         m.DetailedMergeStatus,
		Draft:                       m.Draft,
		HasConflicts:                m.HasConflicts,
		BlockingDiscussionsResolved: m.BlockingDiscussionsResolved,
		Squash:                      m.Squash,
		SquashOnMerge:               m.SquashOnMerge,
		MergeWhenPipelineSucceeds:   m.MergeWhenPipelineSucceeds,
		ShouldRemoveSourceBranch:    m.ShouldRemoveSourceBranch,
		AllowMaintainerToPush:       m.AllowMaintainerToPush,
		DiscussionLocked:            m.DiscussionLocked,
		ForceRemoveSourceBranch:     m.ForceRemoveSourceBranch,
		AllowCollaboration:          m.AllowCollaboration,
		SHA:                         m.SHA,
		MergeCommitSHA:              m.MergeCommitSHA,
		SquashCommitSHA:             m.SquashCommitSHA,
		Upvotes:                     m.Upvotes,
		Downvotes:                   m.Downvotes,
		UserNotesCount:              m.UserNotesCount,
		Author:                      toolutil.NewMergeRequestAuthorOutput(m.Author),
		Assignee:                    toolutil.NewBasicUserOutput(m.Assignee),
		MergeUser:                   toolutil.NewBasicUserOutput(m.MergeUser),
		ClosedBy:                    toolutil.NewBasicUserOutput(m.ClosedBy),
		MergedBy:                    toolutil.NewBasicUserOutput(m.MergedBy), //nolint:staticcheck // SA1019: mirrored for 1:1 SDK fidelity; use MergeUser.
		Assignees:                   toolutil.NewBasicUserOutputs(m.Assignees),
		Reviewers:                   toolutil.NewBasicUserOutputs(m.Reviewers),
		Labels:                      []string(m.Labels),
		LabelDetails:                toolutil.NewLabelDetailsOutputs(m.LabelDetails),
		Milestone:                   mrMilestoneOutputPtr(m.Milestone),
		References:                  toolutil.NewReferencesOutput(m.References),
		TaskCompletionStatus:        toolutil.NewTaskCompletionStatusOutput(m.TaskCompletionStatus),
		TimeStats:                   timeStatsPtr(m.TimeStats),
		MergeError:                  m.MergeError,
		ChangesCount:                m.ChangesCount,
		RebaseInProgress:            m.RebaseInProgress,
		DivergedCommitsCount:        m.DivergedCommitsCount,
		Subscribed:                  m.Subscribed,
		FirstContribution:           m.FirstContribution,
		User:                        mergeRequestUserOutputPtr(m.User),
		Pipeline:                    toolutil.NewPipelineInfoOutput(m.Pipeline),
		HeadPipeline:                toolutil.NewPipelineOutput(m.HeadPipeline, extra.HeadPipeline),
		MergeAfter:                  toolutil.FormatTimePtr(m.MergeAfter),
		LatestBuildStartedAt:        toolutil.FormatTimePtr(m.LatestBuildStartedAt),
		LatestBuildFinishedAt:       toolutil.FormatTimePtr(m.LatestBuildFinishedAt),
		FirstDeployedToProductionAt: toolutil.FormatTimePtr(m.FirstDeployedToProductionAt),
		CreatedAt:                   toolutil.FormatTimePtr(m.CreatedAt),
		UpdatedAt:                   toolutil.FormatTimePtr(m.UpdatedAt),
		MergedAt:                    toolutil.FormatTimePtr(m.MergedAt),
		ClosedAt:                    toolutil.FormatTimePtr(m.ClosedAt),
		PreparedAt:                  toolutil.FormatTimePtr(m.PreparedAt),
	}
	if out.Labels == nil {
		out.Labels = []string{}
	}
	if m.DiffRefs.BaseSha != "" || m.DiffRefs.HeadSha != "" || m.DiffRefs.StartSha != "" {
		out.DiffRefs = &DiffRefsOutput{
			BaseSHA:  m.DiffRefs.BaseSha,
			HeadSHA:  m.DiffRefs.HeadSha,
			StartSHA: m.DiffRefs.StartSha,
		}
	}
	out.ApplyExtra(extra)
	return out
}
