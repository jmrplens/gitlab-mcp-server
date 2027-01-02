// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergerequests

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/commits"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issues"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrapprovals"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/pipelines"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// hintVerifyMR is the 404 hint shared by MR tools.
const hintVerifyMR = "verify project_id and merge_request_iid with merge_request.get"

// hintMergeRefused is what a refused merge needs. GitLab refuses a caller who
// may not push to the target branch with 401 rather than 403
// (lib/api/merge_requests.rb:896), so the hint names the right the refusal is
// about and where the branch's rules are read.
const hintMergeRefused = "merging needs the right to push to the merge request's target branch: at least the Developer role, and whatever the branch's protection allows (read it with branch.get_protected)"

// hintCancelAutoMergeRefused is what a refused auto-merge cancel needs:
// GitLab lets the merge request's author or anyone who may merge it cancel,
// and refuses everyone else, with 401 on the deprecated route and 403 on
// cancel_auto_merge (lib/api/merge_requests.rb:957 and :979 at v19.5.0-ee).
const hintCancelAutoMergeRefused = "only the merge request's author or a user who may merge it into its target branch can cancel auto-merge; check the author and the branch's protection with merge_request.get and branch.get_protected"

// hintNoAutoMergeToCancel is what a cancel GitLab found nothing to cancel
// needs. cancel_auto_merge refuses it 409 with "Can't cancel the automatic
// merge". The deprecated route documents 405 and 406 for it but answers 201
// with the service's error hash (lib/api/merge_requests.rb:954 and
// app/services/auto_merge_service.rb at v19.5.0-ee), which the read-back turns
// into the merge request as it is, so the hint is kept on those two statuses
// only because the route's page names them. merge_when_pipeline_succeeds is
// the field merge_request.get publishes the setting in: GitLab's entity
// exposes it, under the column its model aliases as auto_merge_enabled.
const hintNoAutoMergeToCancel = "the MR may already be merged/closed, or auto-merge was not enabled. Use merge_request.get to check state and merge_when_pipeline_succeeds"

// CreateInput defines parameters for creating a merge request.
type CreateInput struct {
	// Basic metadata
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	SourceBranch string               `json:"source_branch" jsonschema:"Source branch name,required"`
	TargetBranch string               `json:"target_branch" jsonschema:"Target branch name. If not specified by the user use the project default branch from project.get (do NOT assume main),required"`
	Title        string               `json:"title" jsonschema:"Merge request title,required"`
	Description  string               `json:"description,omitempty" jsonschema:"Merge request description (Markdown supported)"`

	// Assignment and tracking
	AssigneeID  int64    `json:"assignee_id,omitempty" jsonschema:"Single user ID to assign (use assignee_ids for multiple)"`
	AssigneeIDs []int64  `json:"assignee_ids,omitempty" jsonschema:"User IDs to assign"`
	ReviewerIDs []int64  `json:"reviewer_ids,omitempty" jsonschema:"User IDs to add as reviewers"`
	Labels      []string `json:"labels,omitempty" jsonschema:"Label names to apply"`
	// Issuable::Callbacks::Labels adds AddLabels to Labels and then takes
	// RemoveLabels off, which it looks up after it creates the names of
	// AddLabels and before those of Labels. A quick action of the description
	// hands it the same two changes by ID, and it reads no title where it has
	// an ID.
	AddLabels    []string `json:"add_labels,omitempty" jsonschema:"Label names to apply beside labels, or alone. GitLab ignores it when a /label quick action of the description adds a label"`
	RemoveLabels []string `json:"remove_labels,omitempty" jsonschema:"Label names to leave off the new merge request, whether labels, add_labels or a /label quick action of the description brings them. A name in labels that is no label yet is the exception: GitLab creates it and it stays on. GitLab ignores remove_labels when an /unlabel quick action of the description names a label"`
	MilestoneID  int64    `json:"milestone_id,omitempty" jsonschema:"Milestone ID to associate with the merge request. Mutually exclusive with milestone"`
	Milestone    string   `json:"milestone,omitempty" jsonschema:"Title of a project or ancestor-group milestone to associate, matched exactly (case-sensitive). GitLab leaves the merge request without a milestone when no milestone has that title. Mutually exclusive with milestone_id"`

	// Merge behavior
	MergeAfter         string `json:"merge_after,omitempty" jsonschema:"Earliest instant the merge request can be merged, an ISO 8601 timestamp such as 2026-12-31T23:00:00Z. A date such as 2026-12-31 is read as midnight UTC. GitLab reads it from 17.8"`
	RemoveSourceBranch *bool  `json:"remove_source_branch,omitempty" jsonschema:"Delete source branch after merge. Only set if explicitly requested by the user. Omit to preserve repository defaults"`
	Squash             *bool  `json:"squash,omitempty" jsonschema:"Squash commits on merge. Only set if explicitly requested by the user. Omit to preserve repository defaults"`
	AllowCollaboration *bool  `json:"allow_collaboration,omitempty" jsonschema:"Allow commits from upstream members who can merge to target branch"`

	// Cross-project
	TargetProjectID int64 `json:"target_project_id,omitempty" jsonschema:"Target project ID (for cross-project/fork MRs)"`

	// Deprecated approvals control (use the Merge Request Approvals API instead)
	ApprovalsBeforeMerge *int64 `json:"approvals_before_merge,omitempty" tier:"premium" jsonschema:"Number of approvals required before this MR can be merged (deprecated. Use the approval rules API). Where the project lets merge requests override its approval rules, sets the approvals this MR needs from any eligible user, 0 for none, in place of the project's number. The project's named rules still apply. Omit to keep the project's rules"`

	// Approvals of the new merge request, which GitLab applies and leaves
	// out of its documentation.
	ApprovalRulesAttributes []NewApprovalRuleCount `json:"approval_rules_attributes,omitempty" tier:"premium" jsonschema:"One entry with the approvals the merge request needs from any eligible member. GitLab then copies none of the project's approval rules that apply to the target branch, so omit it to keep them. It is ignored when the caller may not change the merge request's approvers. To name who approves, create the merge request and use merge_request.approval_rule_create"`

	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms running the quick actions the description carries. Pass true only after the user approves that. Only required when a line of the description begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// Output is the canonical merge-request output shape. The authoritative
// definition lives in toolutil.MergeRequestOutput; this alias keeps all
// existing call sites within this package unchanged (ADR-0004).
type Output = toolutil.MergeRequestOutput

// DiffRefsOutput is the diff refs object (base, head, start SHAs) of a merge
// request. The canonical definition lives in toolutil.DiffRefsOutput; this
// alias preserves all existing references within the package unchanged.
type DiffRefsOutput = toolutil.DiffRefsOutput

// GetInput defines parameters for retrieving a merge request.
type GetInput struct {
	ProjectID                   toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID                       int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	IncludeDivergedCommitsCount *bool                `json:"include_diverged_commits_count,omitempty" jsonschema:"Include the count of commits the source branch is behind the target branch (diverged_commits_count)"`
	IncludeRebaseInProgress     *bool                `json:"include_rebase_in_progress,omitempty"     jsonschema:"Include whether a rebase is currently in progress (rebase_in_progress)"`
	RenderHTML                  *bool                `json:"render_html,omitempty"                    jsonschema:"Return the title and description rendered to HTML"`
}

// MergeRequestInput names one merge request and nothing else, for the actions
// whose route takes no option: the auto-merge cancel, the two subscription
// toggles, the two time-tracking resets and the time statistics.
type MergeRequestInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
}

// ListInput defines filters for listing merge requests.
//
// It has no non_archived, although client-go models one: the project list does
// not declare it and GitLab drops a value sent there, since the project named
// is the only one whose merge requests can answer.
type ListInput struct {
	ProjectID              toolutil.StringOrInt       `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	State                  string                     `json:"state,omitempty"         jsonschema:"Filter by state (opened, closed, merged, all)"`
	Labels                 []string                   `json:"labels,omitempty"        jsonschema:"Label names to filter by (or None/Any)"`
	NotLabels              []string                   `json:"not_labels,omitempty"    jsonschema:"Label names to exclude"`
	Milestone              string                     `json:"milestone,omitempty"     jsonschema:"Milestone title to filter by (or None/Any)"`
	Scope                  string                     `json:"scope,omitempty"         jsonschema:"Filter by scope (created_by_me, assigned_to_me, reviews_for_me, all)"`
	Search                 string                     `json:"search,omitempty"        jsonschema:"Search in title and description"`
	SourceBranch           string                     `json:"source_branch,omitempty" jsonschema:"Filter by source branch name"`
	SourceProjectID        int64                      `json:"source_project_id,omitempty" jsonschema:"Filter by the ID of the project the MR's source branch is in, a fork's ID for the MRs opened from it"`
	TargetBranch           string                     `json:"target_branch,omitempty" jsonschema:"Filter by target branch name"`
	AuthorUsername         string                     `json:"author_username,omitempty"     jsonschema:"Filter by author username"`
	NotAuthorUsername      string                     `json:"not_author_username,omitempty" jsonschema:"Exclude MRs authored by this username"`
	ReviewerUsername       string                     `json:"reviewer_username,omitempty"   jsonschema:"Filter by reviewer username"`
	Environment            string                     `json:"environment,omitempty"         jsonschema:"Filter by deployment environment name"`
	MyReactionEmoji        string                     `json:"my_reaction_emoji,omitempty"   jsonschema:"Filter by MRs the caller reacted to with this emoji (e.g. thumbsup, or None/Any)"`
	View                   string                     `json:"view,omitempty"                jsonschema:"Set to 'simple' to return only basic MR fields"`
	WIP                    string                     `json:"wip,omitempty"                 jsonschema:"Filter by draft/WIP status: 'yes' for draft MRs, 'no' for non-draft"`
	AuthorID               int64                      `json:"author_id,omitempty"           jsonschema:"Filter by author user ID"`
	AssigneeID             toolutil.StringOrInt       `json:"assignee_id,omitempty"         jsonschema:"Filter by assignee: a user ID, None for merge requests nobody is assigned, or Any for those somebody is"`
	ReviewerID             toolutil.StringOrInt       `json:"reviewer_id,omitempty"         jsonschema:"Filter by reviewer: a user ID, None for merge requests with no reviewer, or Any for those with one"`
	ApproverIDs            toolutil.ApproverIDsFilter `json:"approver_ids,omitempty"        tier:"premium" jsonschema:"Filter by MRs with all listed users as eligible approvers. Accepts user IDs, or exactly one of \"Any\" (has approvers) or \"None\" (has none)"`
	ApprovedByIDs          toolutil.ApproverIDsFilter `json:"approved_by_ids,omitempty"     build:"ee" jsonschema:"Filter by MRs approved by all listed user IDs, 5 at most. Accepts user IDs, or exactly one of \"Any\" (approved by someone) or \"None\" (unapproved). Needs GitLab Enterprise Edition"`
	ApprovedByUsernames    []string                   `json:"approved_by_usernames,omitempty" build:"ee" jsonschema:"Filter by MRs approved by all listed usernames, 5 at most. Accepts usernames, or exactly one of \"Any\" (approved by someone) or \"None\" (unapproved). Cannot be combined with approved_by_ids. Needs GitLab Enterprise Edition"`
	WithLabelsDetails      *bool                      `json:"with_labels_details,omitempty"        jsonschema:"Include full label details (color, description) in the response"`
	WithMergeStatusRecheck *bool                      `json:"with_merge_status_recheck,omitempty"  jsonschema:"Asynchronously recalculate each MR's merge_status before returning"`
	Draft                  *bool                      `json:"draft,omitempty"         jsonschema:"Filter by draft status (true=only drafts, false=only non-drafts)"`
	IIDs                   []int64                    `json:"iids,omitempty"          jsonschema:"Filter by merge request internal IDs"`
	CreatedAfter           string                     `json:"created_after,omitempty"  jsonschema:"Return MRs created after date (ISO 8601 format, e.g. 2025-01-01T00:00:00Z)"`
	CreatedBefore          string                     `json:"created_before,omitempty" jsonschema:"Return MRs created before date (ISO 8601 format, e.g. 2025-12-31T23:59:59Z)"`
	UpdatedAfter           string                     `json:"updated_after,omitempty"  jsonschema:"Return MRs updated after date (ISO 8601 format, e.g. 2025-01-01T00:00:00Z)"`
	UpdatedBefore          string                     `json:"updated_before,omitempty" jsonschema:"Return MRs updated before date (ISO 8601 format, e.g. 2025-12-31T23:59:59Z)"`
	DeployedAfter          string                     `json:"deployed_after,omitempty"  jsonschema:"Return MRs deployed after date (ISO 8601 format)"`
	DeployedBefore         string                     `json:"deployed_before,omitempty" jsonschema:"Return MRs deployed before date (ISO 8601 format)"`
	In                     string                     `json:"in,omitempty"            jsonschema:"Fields the search parameter matches: title, description, or both joined with a comma (title,description, GitLab's default)"`
	AssigneeUsername       []string                   `json:"assignee_username,omitempty"     jsonschema:"Filter by assignee usernames: MRs assigned to all of them. GitLab takes one unless the license carries multiple assignees (Premium or Ultimate). Cannot be combined with assignee_id"`
	MergeUserID            int64                      `json:"merge_user_id,omitempty"         jsonschema:"Filter by the user ID of who merged the MR. Cannot be combined with merge_user_username"`
	MergeUserUsername      string                     `json:"merge_user_username,omitempty"   jsonschema:"Filter by the username of who merged the MR. Cannot be combined with merge_user_id"`
	MergedAfter            string                     `json:"merged_after,omitempty"          jsonschema:"Return MRs merged on or after this time (ISO 8601, e.g. 2025-01-01T00:00:00Z)"`
	MergedBefore           string                     `json:"merged_before,omitempty"         jsonschema:"Return MRs merged on or before this time (ISO 8601, e.g. 2025-12-31T23:59:59Z)"`
	NotAssigneeID          int64                      `json:"not_assignee_id,omitempty"       jsonschema:"Exclude MRs assigned to this user ID"`
	NotAssigneeUsername    []string                   `json:"not_assignee_username,omitempty" jsonschema:"Exclude MRs assigned to these usernames. GitLab takes one unless the license carries multiple assignees (Premium or Ultimate)"`
	NotAuthorID            int64                      `json:"not_author_id,omitempty"         jsonschema:"Exclude MRs authored by this user ID"`
	NotMilestone           string                     `json:"not_milestone,omitempty"         jsonschema:"Exclude MRs in this milestone (its title)"`
	NotMyReactionEmoji     string                     `json:"not_my_reaction_emoji,omitempty" jsonschema:"Exclude MRs the caller reacted to with this emoji (e.g. thumbsup)"`
	NotReviewerID          int64                      `json:"not_reviewer_id,omitempty"       jsonschema:"Exclude MRs with this user ID as a reviewer"`
	NotReviewerUsername    string                     `json:"not_reviewer_username,omitempty" jsonschema:"Exclude MRs with this username as a reviewer"`
	OrderBy                string                     `json:"order_by,omitempty"      jsonschema:"Order by field (created_at, updated_at, title, merged_at, label_priority, milestone_due, popularity, priority)"`
	Sort                   string                     `json:"sort,omitempty"          jsonschema:"Sort direction (asc, desc)"`
	toolutil.PaginationInput
}

// ListOutput holds a paginated list of merge requests.
type ListOutput struct {
	toolutil.HintableOutput
	MergeRequests []Output                  `json:"merge_requests"`
	Pagination    toolutil.PaginationOutput `json:"pagination"`
}

type mergeRequestListFilters struct {
	State             string
	Labels            []string
	NotLabels         []string
	Milestone         string
	Scope             string
	Search            string
	SourceBranch      string
	TargetBranch      string
	AuthorUsername    string
	NotAuthorUsername string
	ReviewerUsername  string
	In                string
	MyReactionEmoji   string
	View              string
	WIP               string
	Environment       string
	AuthorID          int64
	AssigneeID        toolutil.StringOrInt
	ReviewerID        toolutil.StringOrInt
	ApproverIDs       toolutil.ApproverIDsFilter
	ApprovedByIDs     toolutil.ApproverIDsFilter
	WithLabelsDetails *bool
	WithMergeRecheck  *bool
	Draft             *bool
	NonArchived       *bool
	CreatedAfter      string
	CreatedBefore     string
	UpdatedAfter      string
	UpdatedBefore     string
	DeployedAfter     string
	DeployedBefore    string
	OrderBy           string
	Sort              string
	Page              int
	PerPage           int
	mergeAndNegated
}

// mergeAndNegated are the filters every merge request list takes that
// client-go's list options model from v3.33.0, and source_project_id, which
// only the group list's options model: who merged a merge request and when,
// the assignee usernames, and the negated filters. The project and global
// lists leave source_project_id unset here and send it beside their options.
type mergeAndNegated struct {
	AssigneeUsername    []string
	NotAssigneeUsername []string
	MergeUserID         int64
	NotAssigneeID       int64
	NotAuthorID         int64
	NotReviewerID       int64
	SourceProjectID     int64
	MergeUserUsername   string
	NotMilestone        string
	NotMyReactionEmoji  string
	NotReviewerUsername string
	MergedAfter         string
	MergedBefore        string
}

// mergeRequestListTarget is the set of setters one listing's options accept.
// Every field is a closure [newMergeRequestListTarget] builds, so none of them
// is ever nil and none is checked: a listing that lacks an option leaves the
// matching filter field unset on its side instead.
type mergeRequestListTarget struct {
	state               func(*string)
	labels              func(*gl.LabelOptions)
	notLabels           func(*gl.LabelOptions)
	milestone           func(*string)
	scope               func(*string)
	search              func(*string)
	sourceBranch        func(*string)
	targetBranch        func(*string)
	authorUsername      func(*string)
	notAuthorUsername   func(*string)
	reviewerUsername    func(*string)
	in                  func(*string)
	myReactionEmoji     func(*string)
	view                func(*string)
	wip                 func(*string)
	environment         func(*string)
	authorID            func(int64)
	assigneeID          func(*gl.AssigneeIDValue)
	reviewerID          func(*gl.ReviewerIDValue)
	approverIDs         func(*gl.ApproverIDsValue)
	approvedByIDs       func(*gl.ApproverIDsValue)
	withLabelsDetails   func(*bool)
	withMergeRecheck    func(*bool)
	draft               func(*bool)
	nonArchived         func(*bool)
	createdAfter        func(*time.Time)
	createdBefore       func(*time.Time)
	updatedAfter        func(*time.Time)
	updatedBefore       func(*time.Time)
	deployedAfter       func(*time.Time)
	deployedBefore      func(*time.Time)
	orderBy             func(*string)
	sort                func(*string)
	listOptions         *gl.ListOptions
	assigneeUsername    func([]string)
	notAssigneeUsername func([]string)
	mergeUserID         func(int64)
	notAssigneeID       func(int64)
	notAuthorID         func(int64)
	notReviewerID       func(int64)
	sourceProjectID     func(int64)
	mergeUserUsername   func(*string)
	notMilestone        func(*string)
	notMyReactionEmoji  func(*string)
	notReviewerUsername func(*string)
	mergedAfter         func(*time.Time)
	mergedBefore        func(*time.Time)
}

// mergeRequestOutput converts a merge request the SDK has just decoded, filling
// the keys client-go models on no merge request struct from the same answer the
// transport captured (ADR-0021). A body that will not decode is the operation's
// error rather than a silently empty set of keys.
func mergeRequestOutput(op string, mr *gl.MergeRequest, capture *gitlabclient.ResponseCapture) (Output, error) {
	extra, err := toolutil.CapturedMergeRequest(capture)
	if err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	out := ToOutput(mr, extra)
	toolutil.FillEmbeddedUsers(capture, &out)
	return out, nil
}

// mergeRequestListOutput does the same for a page of merge requests, one extra
// per merge request in order.
func mergeRequestListOutput(op string, mrs []*gl.BasicMergeRequest, resp *gl.Response, capture *gitlabclient.ResponseCapture) (ListOutput, error) {
	extras, err := toolutil.CapturedMergeRequests(capture, len(mrs))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(op, err)
	}
	out := make([]Output, len(mrs))
	for i, m := range mrs {
		out[i] = BasicToOutput(m, extras[i])
	}
	toolutil.FillEmbeddedUsers(capture, &out)
	return ListOutput{MergeRequests: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// labelOptions converts a label-name slice into a *gl.LabelOptions, or nil when
// empty.
func labelOptions(values []string) *gl.LabelOptions {
	if len(values) == 0 {
		return nil
	}
	labels := gl.LabelOptions(values)
	return &labels
}

func applyMergeRequestListFilters(input mergeRequestListFilters, target mergeRequestListTarget) error {
	setString(input.State, target.state)
	setString(input.Milestone, target.milestone)
	setString(input.Scope, target.scope)
	setString(input.Search, target.search)
	setString(input.SourceBranch, target.sourceBranch)
	setString(input.TargetBranch, target.targetBranch)
	setString(input.AuthorUsername, target.authorUsername)
	setString(input.NotAuthorUsername, target.notAuthorUsername)
	setString(input.ReviewerUsername, target.reviewerUsername)
	setString(input.In, target.in)
	setString(input.MyReactionEmoji, target.myReactionEmoji)
	setString(input.View, target.view)
	setString(input.WIP, target.wip)
	setString(input.Environment, target.environment)
	setString(input.OrderBy, target.orderBy)
	setString(input.Sort, target.sort)
	setInt64(input.AuthorID, target.authorID)
	applyMergeAndNegatedFilters(input.mergeAndNegated, target)
	if err := applyUserIDFilters(input, target); err != nil {
		return err
	}
	if err := setApproverIDs(input.ApproverIDs, target.approverIDs); err != nil {
		return fmt.Errorf("approver_ids: %w", err)
	}
	if err := refuseMoreApprovers(input.ApprovedByIDs); err != nil {
		return fmt.Errorf("approved_by_ids: %w", err)
	}
	if err := setApproverIDs(input.ApprovedByIDs, target.approvedByIDs); err != nil {
		return fmt.Errorf("approved_by_ids: %w", err)
	}
	if input.WithLabelsDetails != nil {
		target.withLabelsDetails(input.WithLabelsDetails)
	}
	if input.WithMergeRecheck != nil {
		target.withMergeRecheck(input.WithMergeRecheck)
	}
	if labels := labelOptions(input.Labels); labels != nil {
		target.labels(labels)
	}
	if labels := labelOptions(input.NotLabels); labels != nil {
		target.notLabels(labels)
	}
	if input.Draft != nil {
		target.draft(input.Draft)
	}
	if input.NonArchived != nil {
		target.nonArchived(input.NonArchived)
	}
	timeFilters := []struct {
		field  string
		value  string
		setter func(*time.Time)
	}{
		{"created_after", input.CreatedAfter, target.createdAfter},
		{"created_before", input.CreatedBefore, target.createdBefore},
		{"updated_after", input.UpdatedAfter, target.updatedAfter},
		{"updated_before", input.UpdatedBefore, target.updatedBefore},
		{"deployed_after", input.DeployedAfter, target.deployedAfter},
		{"deployed_before", input.DeployedBefore, target.deployedBefore},
		{"merged_after", input.MergedAfter, target.mergedAfter},
		{"merged_before", input.MergedBefore, target.mergedBefore},
	}
	for _, filter := range timeFilters {
		if err := setTime(filter.field, filter.value, filter.setter); err != nil {
			return err
		}
	}
	toolutil.ApplyListOptions(target.listOptions, toolutil.PaginationInput{Page: input.Page, PerPage: input.PerPage}, toolutil.KeysetPaginationInput{})
	return nil
}

// applyMergeAndNegatedFilters sets the filters client-go's list options model
// from v3.33.0, each only when the caller gave it, and source_project_id. The
// two time bounds among them are parsed with the other time filters.
func applyMergeAndNegatedFilters(input mergeAndNegated, target mergeRequestListTarget) {
	setStringSlice(input.AssigneeUsername, target.assigneeUsername)
	setStringSlice(input.NotAssigneeUsername, target.notAssigneeUsername)
	setInt64(input.MergeUserID, target.mergeUserID)
	setInt64(input.NotAssigneeID, target.notAssigneeID)
	setInt64(input.NotAuthorID, target.notAuthorID)
	setInt64(input.NotReviewerID, target.notReviewerID)
	setInt64(input.SourceProjectID, target.sourceProjectID)
	setString(input.MergeUserUsername, target.mergeUserUsername)
	setString(input.NotMilestone, target.notMilestone)
	setString(input.NotMyReactionEmoji, target.notMyReactionEmoji)
	setString(input.NotReviewerUsername, target.notReviewerUsername)
}

// applyUserIDFilters sets the assignee and reviewer filters, each a user ID,
// None or Any, refusing 0 and anything else no user is before any request
// (issue 1354).
func applyUserIDFilters(input mergeRequestListFilters, target mergeRequestListTarget) error {
	assignee, err := toolutil.AssigneeFilter("assignee_id", input.AssigneeID)
	if err != nil {
		return err
	}
	reviewer, err := toolutil.ReviewerFilter("reviewer_id", input.ReviewerID)
	if err != nil {
		return err
	}
	if assignee != nil {
		target.assigneeID(assignee)
	}
	if reviewer != nil {
		target.reviewerID(reviewer)
	}
	return nil
}

// setApproverIDs converts an approver filter to its SDK value and hands it to
// the setter, leaving the option untouched when the filter is empty.
func setApproverIDs(value toolutil.ApproverIDsFilter, setter func(*gl.ApproverIDsValue)) error {
	if len(value) == 0 {
		return nil
	}
	converted, err := value.ApproverIDsValue()
	if err != nil {
		return err
	}
	setter(converted)
	return nil
}

// approvedByUsernames returns what a listing sends as approved_by_usernames:
// the usernames, or None or Any alone, which GitLab takes as one bare value.
//
// client-go writes the list as the bare key once per name, and GitLab reads
// that as one text, which its array_none_any validator answers with 400
// unless it is None or Any. So the listings leave the client-go field unset
// and send this beside their options, as approved_by_usernames[] for a list.
//
// None or Any beside a name is refused: GitLab reads either one anywhere in
// the list as the whole filter and drops the names.
//
// More than [maxApprovedBy] names are refused too: GitLab reads the first
// five and says nothing of the others.
func approvedByUsernames(usernames []string) (any, error) {
	for _, username := range usernames {
		var literal string
		switch strings.ToLower(strings.TrimSpace(username)) {
		case "any":
			literal = toolutil.ApproverAny
		case "none":
			literal = toolutil.ApproverNone
		default:
			continue
		}
		if len(usernames) > 1 {
			return nil, fmt.Errorf("approved_by_usernames: %q must be the only value; it cannot be combined with usernames", literal)
		}
		return literal, nil
	}
	if err := refuseMoreApprovers(usernames); err != nil {
		return nil, fmt.Errorf("approved_by_usernames: %w", err)
	}
	return usernames, nil
}

// maxApprovedBy is how many different users GitLab reads from
// approved_by_ids and approved_by_usernames (MAX_FILTER_ELEMENTS in
// app/finders/merge_requests/by_approvals_finder.rb).
const maxApprovedBy = 5

// refuseMoreApprovers refuses a list of approvers GitLab would cut: it keeps
// the first five and lists what those approved, so the caller would be
// answered merge requests that the others did not approve.
func refuseMoreApprovers[T ~string](approvers []T) error {
	distinct := map[T]bool{}
	for _, approver := range approvers {
		distinct[approver] = true
	}
	if len(distinct) > maxApprovedBy {
		return fmt.Errorf("GitLab reads %d users at most and drops the others, and %d were given", maxApprovedBy, len(distinct))
	}
	return nil
}

func setInt64(value int64, setter func(int64)) {
	if value != 0 {
		setter(value)
	}
}

func setStringSlice(value []string, setter func([]string)) {
	if len(value) > 0 {
		setter(value)
	}
}

func setString(value string, setter func(*string)) {
	if value != "" {
		setter(&value)
	}
}

// setTime parses one timestamp filter and hands it to the setter, leaving the
// option untouched when the filter is empty and refusing one that does not
// parse. The parser before it answered nil for such a value and the list went
// out without the filter (issue 1308).
func setTime(field, value string, setter func(*time.Time)) error {
	parsed, err := toolutil.ParseTimeField(field, value)
	if err != nil {
		return err
	}
	if parsed != nil {
		setter(parsed)
	}
	return nil
}

// UpdateInput defines parameters for updating a merge request.
//
// MilestoneID is a pointer, as on issues.UpdateInput, because GitLab reads
// milestone_id=0 as "unassign" and a plain int64 cannot tell that zero from an
// omitted field: the description promised "0 to unset" while the handler
// dropped every zero on the floor. AssigneeID is a pointer for the same
// reason: GitLab documents assignee_id=0 as unassigning everybody (issue
// 1306).
type UpdateInput struct {
	ProjectID          toolutil.StringOrInt `json:"project_id"                    jsonschema:"Project ID or URL-encoded path,required"`
	MRIID              int64                `json:"merge_request_iid"                        jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	Title              string               `json:"title,omitempty"               jsonschema:"New title"`
	Description        *string              `json:"description,omitempty"         jsonschema:"New description. Pass an empty string to remove it. Omit the field to leave it untouched"`
	TargetBranch       string               `json:"target_branch,omitempty"       jsonschema:"New target branch"`
	AssigneeID         *int64               `json:"assignee_id,omitempty"          jsonschema:"Single user ID to assign (use assignee_ids for multiple). Pass 0 to remove every assignee. Omit the field to leave them untouched"`
	AssigneeIDs        []int64              `json:"assignee_ids,omitempty"         jsonschema:"User IDs that replace the merge request's assignees. Pass [] or [0] to remove every assignee. Omit the field to leave them untouched"`
	ReviewerIDs        []int64              `json:"reviewer_ids,omitempty"         jsonschema:"User IDs that replace the merge request's reviewers. Pass [] to remove every reviewer. Omit the field to leave them untouched"`
	Labels             []string             `json:"labels,omitempty"               jsonschema:"Label names that replace all labels on the merge request. Pass [] to remove every label. Omit the field to leave them untouched"`
	AddLabels          []string             `json:"add_labels,omitempty"          jsonschema:"Label names to add without removing existing"`
	RemoveLabels       []string             `json:"remove_labels,omitempty"       jsonschema:"Label names to remove"`
	MilestoneID        *int64               `json:"milestone_id,omitempty"        jsonschema:"Milestone ID (0 to unset). Mutually exclusive with milestone"`
	Milestone          string               `json:"milestone,omitempty"           jsonschema:"Title of a project or ancestor-group milestone to assign, matched exactly (case-sensitive). GitLab leaves the milestone unchanged when no milestone has that title. Use milestone_id 0 to unset. Mutually exclusive with milestone_id"`
	MergeAfter         *string              `json:"merge_after,omitempty"         jsonschema:"Earliest instant the merge request can be merged, an ISO 8601 timestamp such as 2026-12-31T23:00:00Z. A date such as 2026-12-31 is read as midnight UTC. Pass an empty string to remove the schedule. Omit the field to leave it untouched. GitLab reads it from 17.8"`
	RemoveSourceBranch *bool                `json:"remove_source_branch,omitempty" jsonschema:"Delete source branch after merge. Only set if explicitly requested"`
	Squash             *bool                `json:"squash,omitempty"              jsonschema:"Squash commits on merge. Only set if explicitly requested"`
	DiscussionLocked   *bool                `json:"discussion_locked,omitempty"   jsonschema:"Lock discussions on the merge request"`
	AllowCollaboration *bool                `json:"allow_collaboration,omitempty" jsonschema:"Allow commits from upstream members who can merge to target branch"`
	StateEvent         string               `json:"state_event,omitempty"         jsonschema:"State transition (close, reopen)"`
	LockVersion        *int64               `json:"lock_version,omitempty"        jsonschema:"The lock_version merge_request.get returned, 0 included. A change of the title or description is refused with 409 when either changed after that read. Omit the field to skip the check. GitLab reads it from 19.7 and ignores it before"`

	ApprovalsBeforeMerge    *int64              `json:"approvals_before_merge,omitempty" tier:"premium" jsonschema:"Number of approvals required before the merge request can be merged, 0 for none. Send another field beside it, such as title: an update that changes only the approvals is refused. GitLab ignores it when the caller may not change the merge request's approvers. Deprecated: use merge_request.approval_rule_update"`
	ApprovalRulesAttributes []ApprovalRuleCount `json:"approval_rules_attributes,omitempty" tier:"premium" jsonschema:"Approvals to ask of the merge request's own rules, by rule ID. Send another field beside it, such as title: an update that changes only the approvals is refused. Use it only for the rule of type any_approver: GitLab turns a rule with named approvers into that type and renames it All Members. For those use merge_request.approval_rule_update. GitLab ignores it when the caller may not change the merge request's approvers, and an entry that names a code owner or a security policy rule"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms removing every current assignee when assignee_ids is [] or begins with 0, or assignee_id is 0. Also confirms running the quick actions the description carries. Pass true only after the user approves that. Required when one of those fields removes assignees the merge request has, or when a line of the description begins with /move, /merge, /promote, /convert_to_ticket, /add_email, /publish, /unapprove, /unlink, /remove_epic, /remove_parent, /remove_parent_epic, /remove_child, /remove_child_epic, /remove_contacts, /unassign or a /reassign that names nobody, which GitLab runs when it saves the text. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// MergeInput defines parameters for merging a merge request.
type MergeInput struct {
	ProjectID                 toolutil.StringOrInt `json:"project_id"                              jsonschema:"Project ID or URL-encoded path,required"`
	MRIID                     int64                `json:"merge_request_iid"                                  jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	MergeCommitMessage        string               `json:"merge_commit_message,omitempty"           jsonschema:"Custom merge commit message"`
	Squash                    *bool                `json:"squash,omitempty"                         jsonschema:"Squash commits on merge. Only set if explicitly requested by the user. Omit to apply the merge request's own squash setting. false is refused when the merge request squashes on merge, since GitLab ignores false on this route: turn its squash off first with merge_request.update"`
	ShouldRemoveSourceBranch  *bool                `json:"should_remove_source_branch,omitempty"   jsonschema:"Delete source branch after merge. Only set if explicitly requested by the user. Omit to apply the merge request's own Delete source branch setting. Set false to keep the branch even when that setting is on"`
	AutoMerge                 *bool                `json:"auto_merge,omitempty"                     jsonschema:"Automatically merge when pipeline succeeds (auto-merge)"`
	MergeWhenPipelineSucceeds *bool                `json:"merge_when_pipeline_succeeds,omitempty"   jsonschema:"Deprecated alias for auto_merge: merge when the pipeline succeeds. Prefer auto_merge"`
	SHA                       string               `json:"sha,omitempty"                            jsonschema:"Head SHA of the merge request. Merge only if HEAD matches (safety check)"`
	SquashCommitMessage       string               `json:"squash_commit_message,omitempty"          jsonschema:"Custom squash commit message (used when squash is enabled)"`
	SkipMergeTrain            *bool                `json:"skip_merge_train,omitempty" tier:"premium"      jsonschema:"Merge at once without restarting the pipelines of the merge requests already on the project's merge train. GitLab applies it only when it merges immediately and the project allows skipping the merge train, and ignores it otherwise"`
}

// ApproveInput defines parameters for approving a merge request.
type ApproveInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID            int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	SHA              string               `json:"sha,omitempty"         jsonschema:"Head SHA of the merge request. Approve only if HEAD matches (safety check)"`
	PublishReview    *bool                `json:"publish_review,omitempty" jsonschema:"Publish all of the caller's pending draft notes on the merge request before approving it. Read them first with mr_review.draft_note_list, since publishing cannot be undone. GitLab reads it from 18.6: an older one ignores it, so it approves and leaves the drafts unpublished"`
	ApprovalPassword string               `json:"approval_password,omitempty" tier:"premium" secret:"true" jsonschema:"The caller's own GitLab password. Pass it only when the project requires approvers to authenticate again and the user supplied it for this approval. It never works where the group or instance forces SAML sign-in. Treat as secret: do not log or store it, and redact it in telemetry/errors"`
}

// UnapproveInput defines parameters for withdrawing the caller's approval of a
// merge request.
type UnapproveInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
}

// ApproveOutput holds the approval state GitLab answers an approve or an
// unapprove with.
//
// POST /projects/:id/merge_requests/:merge_request_iid/approve and .../unapprove
// both answer through present_approval, which a Community Edition instance
// renders with lib/api/entities/merge_request_approvals.rb and every
// Enterprise Edition build, licensed or not, with the merge request's approval
// state (ee/lib/api/entities/approval_state.rb). Both send who approved,
// whether the caller has approved and whether the caller may approve in the
// same shape; the Enterprise one adds the twenty keys
// [mrapprovals.EnterpriseApprovalState] carries, approvals_required among them,
// each absent when GitLab did not send it rather than published as a zero.
// ApprovedBy counts the approvers; ApprovedByUsers lists them as GitLab sends
// them, each user whole, which is read from the captured response because
// client-go decodes the approvers' users into BasicUser.
type ApproveOutput struct {
	toolutil.HintableOutput
	ApprovedBy      int              `json:"approved_by_count"`
	Approved        bool             `json:"approved"          jsonschema:"Community Edition: whether anyone has approved. Enterprise Edition: whether the approvals required are met, true when none are required"`
	ApprovedByUsers []ApproverOutput `json:"approved_by,omitempty"`
	UserHasApproved bool             `json:"user_has_approved"`
	UserCanApprove  bool             `json:"user_can_approve"`
	mrapprovals.EnterpriseApprovalState
}

// ApproverOutput is one approval of a merge request, as
// lib/api/entities/approvals.rb renders it: the user who approved and when.
type ApproverOutput struct {
	User       *toolutil.UserBasicOutput `json:"user,omitempty"`
	ApprovedAt string                    `json:"approved_at,omitempty"`
}

// approvalsExtra is the list of approvals as the captured answer carries it,
// with every key of each approver's UserBasic.
type approvalsExtra struct {
	ApprovedBy []struct {
		User       *toolutil.UserBasicOutput `json:"user"`
		ApprovedAt *time.Time                `json:"approved_at"`
	} `json:"approved_by"`
}

// ToOutput converts a GitLab API [gl.MergeRequest] (the get endpoint payload)
// to the MCP tool output format. It first projects the embedded
// BasicMergeRequest, then layers on the MergeRequest-only fields.
//
// extra carries the keys GitLab sends that no client-go merge request struct
// models, read from the captured response (ADR-0021); a caller with nothing
// captured passes the zero value and every one of them stays absent.
func ToOutput(m *gl.MergeRequest, extra toolutil.MergeRequestExtra) Output {
	out := BasicToOutput(&m.BasicMergeRequest, extra)
	out.MergeError = m.MergeError
	out.ChangesCount = m.ChangesCount
	out.RebaseInProgress = m.RebaseInProgress
	out.DivergedCommitsCount = m.DivergedCommitsCount
	out.Subscribed = m.Subscribed
	out.FirstContribution = m.FirstContribution
	out.User = mergeRequestUserOutputPtr(m.User)
	if m.DiffRefs.BaseSha != "" || m.DiffRefs.HeadSha != "" || m.DiffRefs.StartSha != "" {
		out.DiffRefs = &DiffRefsOutput{
			BaseSHA:  m.DiffRefs.BaseSha,
			HeadSHA:  m.DiffRefs.HeadSha,
			StartSHA: m.DiffRefs.StartSha,
		}
	}
	out.Pipeline = toolutil.NewPipelineInfoOutput(m.Pipeline)
	out.HeadPipeline = toolutil.NewPipelineOutput(m.HeadPipeline, extra.HeadPipeline)
	out.LatestBuildStartedAt = toolutil.FormatTimePtr(m.LatestBuildStartedAt)
	out.LatestBuildFinishedAt = toolutil.FormatTimePtr(m.LatestBuildFinishedAt)
	out.FirstDeployedToProductionAt = toolutil.FormatTimePtr(m.FirstDeployedToProductionAt)
	out.LockVersion = m.LockVersion
	return out
}

// BasicToOutput converts a GitLab API [gl.BasicMergeRequest] to the MCP tool
// output format. BasicMergeRequest is used in list endpoints that return a
// lighter payload than the full MergeRequest object.
//
// extra is what [ToOutput] documents: the keys client-go does not model, read
// from the captured response.
func BasicToOutput(m *gl.BasicMergeRequest, extra toolutil.MergeRequestExtra) Output {
	out := Output{
		ID:                          m.ID,
		IID:                         m.IID,
		ProjectID:                   m.ProjectID,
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
		SHA:                         m.SHA,
		MergeCommitSHA:              m.MergeCommitSHA,
		UserNotesCount:              m.UserNotesCount,
	}
	populatePeople(&out, m)
	out.ApplyExtra(extra)
	return out
}

// populatePeople extracts author, assignees, reviewers, labels, and metadata
// from a BasicMergeRequest into the Output, mirroring the SDK sub-objects on
// their canonical json keys.
func populatePeople(out *Output, m *gl.BasicMergeRequest) {
	out.SourceProjectID = m.SourceProjectID
	out.TargetProjectID = m.TargetProjectID
	out.DiscussionLocked = m.DiscussionLocked
	out.MergeWhenPipelineSucceeds = m.MergeWhenPipelineSucceeds
	out.ShouldRemoveSourceBranch = m.ShouldRemoveSourceBranch
	out.ForceRemoveSourceBranch = m.ForceRemoveSourceBranch
	out.AllowCollaboration = m.AllowCollaboration
	out.AllowMaintainerToPush = m.AllowMaintainerToPush
	out.SquashOnMerge = m.SquashOnMerge
	out.SquashCommitSHA = m.SquashCommitSHA
	out.Upvotes = m.Upvotes
	out.Downvotes = m.Downvotes
	out.Author = toolutil.NewMergeRequestAuthorOutput(m.Author)
	out.Assignee = toolutil.NewBasicUserOutput(m.Assignee)
	out.MergeUser = toolutil.NewBasicUserOutput(m.MergeUser)
	out.ClosedBy = toolutil.NewBasicUserOutput(m.ClosedBy)
	out.MergedBy = toolutil.NewBasicUserOutput(m.MergedBy) //nolint:staticcheck // SA1019: mirrored for 1:1 SDK fidelity; use MergeUser.
	out.Assignees = toolutil.NewBasicUserOutputs(m.Assignees)
	if out.Assignees == nil {
		out.Assignees = []*toolutil.BasicUserOutput{}
	}
	out.Reviewers = toolutil.NewBasicUserOutputs(m.Reviewers)
	if out.Reviewers == nil {
		out.Reviewers = []*toolutil.BasicUserOutput{}
	}
	out.Labels = []string(m.Labels)
	if out.Labels == nil {
		out.Labels = []string{}
	}
	out.LabelDetails = toolutil.NewLabelDetailsOutputs(m.LabelDetails)
	out.Milestone = mrMilestoneOutputPtr(m.Milestone)
	out.TaskCompletionStatus = toolutil.NewTaskCompletionStatusOutput(m.TaskCompletionStatus)
	out.TimeStats = timeStatsPtr(m.TimeStats)
	populateTimestamps(out, m)
}

// populateTimestamps extracts timestamps and references from a
// BasicMergeRequest into the Output.
func populateTimestamps(out *Output, m *gl.BasicMergeRequest) {
	out.MergeAfter = toolutil.FormatTimePtr(m.MergeAfter)
	out.CreatedAt = toolutil.FormatTimePtr(m.CreatedAt)
	out.UpdatedAt = toolutil.FormatTimePtr(m.UpdatedAt)
	out.MergedAt = toolutil.FormatTimePtr(m.MergedAt)
	out.ClosedAt = toolutil.FormatTimePtr(m.ClosedAt)
	out.PreparedAt = toolutil.FormatTimePtr(m.PreparedAt)
	out.References = toolutil.NewReferencesOutput(m.References)
}

// mrMilestoneOutputPtr converts a gl.Milestone pointer into the
// canonical MRMilestoneOutput. It exists as a package-local wrapper so
// the call site reads naturally next to the other conversion helpers
// in this file (e.g. timeStatsPtr) without scattering toolutil.*
// references throughout the body.
func mrMilestoneOutputPtr(m *gl.Milestone) *toolutil.MRMilestoneOutput {
	out := toolutil.NewMRMilestoneOutputs([]*gl.Milestone{m})
	if len(out) == 0 {
		return nil
	}
	return out[0]
}

// checkCreate holds the three checks of a create that the arguments alone
// decide: the milestone is named one way, the approvals asked for are ones
// GitLab can apply, and a description that carries a quick action the guard
// asks about is confirmed first, as [toolutil.ConfirmQuickActions] describes.
func checkCreate(ctx context.Context, input CreateInput) error {
	if err := checkMilestoneChoice("mrCreate", input.Milestone, input.MilestoneID != 0); err != nil {
		return err
	}
	if err := checkNewApprovalRuleCounts("mrCreate", input.ApprovalRulesAttributes); err != nil {
		return err
	}
	return toolutil.ConfirmQuickActions(ctx, "mrCreate", input.Description)
}

// Create creates a new merge request in the specified GitLab project.
// It maps optional fields (description, assignees, reviewers, labels, squash)
// only when provided. Returns the created merge request details.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("mrCreate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if err := checkCreate(ctx, input); err != nil {
		return Output{}, err
	}
	mergeAfter, err := toolutil.ParseTimeField("merge_after", input.MergeAfter)
	if err != nil {
		return Output{}, fmt.Errorf("mrCreate: %w", err)
	}
	opts := &gl.CreateMergeRequestOptions{
		SourceBranch: new(input.SourceBranch),
		TargetBranch: new(input.TargetBranch),
		Title:        new(input.Title),
		MergeAfter:   mergeAfter,
	}
	if input.Milestone != "" {
		opts.Milestone = new(input.Milestone)
	}
	if input.Description != "" {
		opts.Description = new(toolutil.NormalizeText(input.Description))
	}
	if input.AssigneeID != 0 {
		opts.AssigneeID = new(input.AssigneeID)
	}
	if len(input.AssigneeIDs) > 0 {
		opts.AssigneeIDs = &input.AssigneeIDs
	}
	if len(input.ReviewerIDs) > 0 {
		opts.ReviewerIDs = &input.ReviewerIDs
	}
	if labels := labelOptions(input.Labels); labels != nil {
		opts.Labels = labels
	}
	if input.RemoveSourceBranch != nil {
		opts.RemoveSourceBranch = input.RemoveSourceBranch
	}
	if input.Squash != nil {
		opts.Squash = input.Squash
	}
	if input.MilestoneID != 0 {
		opts.MilestoneID = new(input.MilestoneID)
	}
	if input.AllowCollaboration != nil {
		opts.AllowCollaboration = input.AllowCollaboration
	}
	if input.TargetProjectID != 0 {
		opts.TargetProjectID = new(input.TargetProjectID)
	}
	opts.ApprovalsBeforeMerge = input.ApprovalsBeforeMerge //nolint:staticcheck // SA1019: mirrored for 1:1 SDK fidelity; no replacement on CreateMergeRequestOptions.
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	mr, _, err := client.GL().MergeRequests.CreateMergeRequest(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
			"add_labels": labelOptions(input.AddLabels), "remove_labels": labelOptions(input.RemoveLabels),
			"approval_rules_attributes": input.ApprovalRulesAttributes,
		}))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusConflict) {
			return Output{}, toolutil.WrapErrWithHint("mrCreate", err,
				"an MR for this source branch may already exist. Use merge_request.list with source_branch filter to find it")
		}
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint("mrCreate", err,
				"verify both source_branch and target_branch exist. Use branch.list to check")
		}
		return Output{}, toolutil.WrapErrWithMessage("mrCreate", err)
	}
	return mergeRequestOutput("mrCreate", mr, captured)
}

// Get retrieves a single merge request by its internal ID within a project.
// Returns an error if the merge request does not exist.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("mrGet: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("mrGet", "merge_request_iid")
	}
	opts := &gl.GetMergeRequestsOptions{}
	if input.IncludeDivergedCommitsCount != nil {
		opts.IncludeDivergedCommitsCount = input.IncludeDivergedCommitsCount
	}
	if input.IncludeRebaseInProgress != nil {
		opts.IncludeRebaseInProgress = input.IncludeRebaseInProgress
	}
	if input.RenderHTML != nil {
		opts.RenderHTML = input.RenderHTML
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	mr, _, err := client.GL().MergeRequests.GetMergeRequest(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return Output{}, toolutil.WrapErrWithHint("mrGet", err,
				"verify project_id and merge_request_iid (the project-scoped IID, not the global merge_request_id); use merge_request.list to find existing MRs")
		}
		return Output{}, toolutil.WrapErrWithMessage("mrGet", err)
	}
	return mergeRequestOutput("mrGet", mr, captured)
}

// List returns a paginated list of merge requests for a project.
// Results can be filtered by state and search terms, and ordered by
// the specified field and direction.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, errors.New("mrList: project_id is required. Use project.list to find the project ID first, then pass it as project_id")
	}
	opts, err := buildListOptions(input)
	if err != nil {
		return ListOutput{}, err
	}
	approvers, err := approvedByUsernames(input.ApprovedByUsernames)
	if err != nil {
		return ListOutput{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	mrs, resp, err := client.GL().MergeRequests.ListProjectMergeRequests(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"source_project_id": input.SourceProjectID, "approved_by_usernames": approvers}))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("mrList", err, http.StatusNotFound,
			"verify the project exists with project.get")
	}
	return mergeRequestListOutput("mrList", mrs, resp, captured)
}

// buildListOptions maps ListInput fields to the GitLab API list options,
// applying only non-zero values so that unset filters are omitted.
func buildListOptions(input ListInput) (*gl.ListProjectMergeRequestsOptions, error) {
	opts := &gl.ListProjectMergeRequestsOptions{}
	if err := applyMergeRequestListFilters(projectMRListFilters(input), projectMergeRequestListTarget(opts)); err != nil {
		return nil, err
	}
	if len(input.IIDs) > 0 {
		opts.IIDs = &input.IIDs
	}
	return opts, nil
}

// projectMRListFilters reads the project list input: what
// [globalMRListFilters] reads of the global one, without non_archived, which
// the project route does not declare; see [groupMRListFilters] for why the
// three are not one function.
func projectMRListFilters(input ListInput) mergeRequestListFilters {
	return mergeRequestListFilters{
		State: input.State, Labels: input.Labels, NotLabels: input.NotLabels, Milestone: input.Milestone,
		Scope: input.Scope, Search: input.Search, SourceBranch: input.SourceBranch, TargetBranch: input.TargetBranch,
		AuthorUsername: input.AuthorUsername, NotAuthorUsername: input.NotAuthorUsername, ReviewerUsername: input.ReviewerUsername,
		MyReactionEmoji: input.MyReactionEmoji, View: input.View, WIP: input.WIP, Environment: input.Environment,
		AuthorID: input.AuthorID, AssigneeID: input.AssigneeID, ReviewerID: input.ReviewerID,
		ApproverIDs: input.ApproverIDs, ApprovedByIDs: input.ApprovedByIDs,
		WithLabelsDetails: input.WithLabelsDetails, WithMergeRecheck: input.WithMergeStatusRecheck,
		Draft: input.Draft, CreatedAfter: input.CreatedAfter,
		CreatedBefore: input.CreatedBefore, UpdatedAfter: input.UpdatedAfter, UpdatedBefore: input.UpdatedBefore,
		DeployedAfter: input.DeployedAfter, DeployedBefore: input.DeployedBefore, In: input.In,
		OrderBy: input.OrderBy, Sort: input.Sort, Page: input.Page, PerPage: input.PerPage,
		AssigneeUsername: input.AssigneeUsername, NotAssigneeUsername: input.NotAssigneeUsername,
		MergeUserID: input.MergeUserID, NotAssigneeID: input.NotAssigneeID, NotAuthorID: input.NotAuthorID,
		NotReviewerID: input.NotReviewerID, MergeUserUsername: input.MergeUserUsername, NotMilestone: input.NotMilestone,
		NotMyReactionEmoji: input.NotMyReactionEmoji, NotReviewerUsername: input.NotReviewerUsername,
		MergedAfter: input.MergedAfter, MergedBefore: input.MergedBefore,
	}
}

func projectMergeRequestListTarget(opts *gl.ListProjectMergeRequestsOptions) mergeRequestListTarget {
	return newMergeRequestListTarget(mergeRequestListTargetFields{
		state: &opts.State, labels: &opts.Labels, notLabels: &opts.NotLabels, milestone: &opts.Milestone, scope: &opts.Scope,
		search: &opts.Search, sourceBranch: &opts.SourceBranch, targetBranch: &opts.TargetBranch, authorUsername: &opts.AuthorUsername,
		notAuthorUsername: &opts.NotAuthorUsername, reviewerUsername: &opts.ReviewerUsername, myReactionEmoji: &opts.MyReactionEmoji,
		view: &opts.View, wip: &opts.WIP, environment: &opts.Environment, authorID: &opts.AuthorID,
		assigneeID: &opts.AssigneeID, reviewerID: &opts.ReviewerID, approverIDs: &opts.ApproverIDs, approvedByIDs: &opts.ApprovedByIDs,
		withLabelsDetails: &opts.WithLabelsDetails, withMergeRecheck: &opts.WithMergeStatusRecheck,
		draft: &opts.Draft, createdAfter: &opts.CreatedAfter, createdBefore: &opts.CreatedBefore,
		updatedAfter: &opts.UpdatedAfter, updatedBefore: &opts.UpdatedBefore, deployedAfter: &opts.DeployedAfter, deployedBefore: &opts.DeployedBefore,
		orderBy: &opts.OrderBy, sort: &opts.Sort, listOptions: &opts.ListOptions, in: &opts.In,
		assigneeUsername: &opts.AssigneeUsername, notAssigneeUsername: &opts.NotAssigneeUsername,
		mergeUserID: &opts.MergeUserID, notAssigneeID: &opts.NotAssigneeID, notAuthorID: &opts.NotAuthorID,
		notReviewerID: &opts.NotReviewerID, mergeUserUsername: &opts.MergeUserUsername, notMilestone: &opts.NotMilestone,
		notMyReactionEmoji: &opts.NotMyReactionEmoji, notReviewerUsername: &opts.NotReviewerUsername,
		mergedAfter: &opts.MergedAfter, mergedBefore: &opts.MergedBefore,
	})
}

// buildUpdateOpts maps UpdateInput fields to the GitLab API update options,
// applying only non-zero values so that unset fields are omitted, and returns
// the body edit for the one value the options cannot carry: an empty
// merge_after, which GitLab reads as removing the merge schedule
// (MergeRequests::UpdateMergeScheduleService destroys it for a blank value)
// and client-go's *time.Time tagged omitempty cannot send, so it goes out as
// null. It refuses a milestone named both by title and by ID, and a
// merge_after that is not a timestamp, before any request.
func buildUpdateOpts(input UpdateInput) (*gl.UpdateMergeRequestOptions, toolutil.BodyEdit, error) {
	var nulls toolutil.BodyEdit
	if err := checkMilestoneChoice("mrUpdate", input.Milestone, input.MilestoneID != nil); err != nil {
		return nil, nulls, err
	}
	opts := &gl.UpdateMergeRequestOptions{}
	if mergeAfter := toolutil.NullWhenZero(input.MergeAfter, "merge_after", &nulls); mergeAfter != nil {
		at, err := toolutil.ParseTimeField("merge_after", *mergeAfter)
		if err != nil {
			return nil, nulls, fmt.Errorf("mrUpdate: %w", err)
		}
		opts.MergeAfter = at
	}
	if input.Milestone != "" {
		opts.Milestone = new(input.Milestone)
	}
	if input.Title != "" {
		opts.Title = new(input.Title)
	}
	// Presence decides, never emptiness: an empty description is the caller
	// removing it (issue 1306).
	if input.Description != nil {
		opts.Description = new(toolutil.NormalizeText(*input.Description))
	}
	if input.TargetBranch != "" {
		opts.TargetBranch = new(input.TargetBranch)
	}
	if input.StateEvent != "" {
		opts.StateEvent = new(input.StateEvent)
	}
	if input.AssigneeID != nil {
		opts.AssigneeID = input.AssigneeID
	}
	// The three lists replace what the merge request holds, so an empty one is
	// a value of its own: [] removes every assignee or reviewer and labels ""
	// every label. Presence is decided by nil, which is what a field the
	// caller left out decodes to, and never by length (issue 1300).
	if input.AssigneeIDs != nil {
		opts.AssigneeIDs = &input.AssigneeIDs
	}
	if input.ReviewerIDs != nil {
		opts.ReviewerIDs = &input.ReviewerIDs
	}
	if input.Labels != nil {
		labels := gl.LabelOptions(input.Labels)
		opts.Labels = &labels
	}
	if labels := labelOptions(input.AddLabels); labels != nil {
		opts.AddLabels = labels
	}
	if labels := labelOptions(input.RemoveLabels); labels != nil {
		opts.RemoveLabels = labels
	}
	if input.MilestoneID != nil {
		opts.MilestoneID = input.MilestoneID
	}
	if input.RemoveSourceBranch != nil {
		opts.RemoveSourceBranch = input.RemoveSourceBranch
	}
	if input.Squash != nil {
		opts.Squash = input.Squash
	}
	if input.DiscussionLocked != nil {
		opts.DiscussionLocked = input.DiscussionLocked
	}
	if input.AllowCollaboration != nil {
		opts.AllowCollaboration = input.AllowCollaboration
	}
	opts.LockVersion = input.LockVersion
	return opts, nulls, nil
}

// checkMilestoneChoice refuses a milestone named both by title and by ID
// before any request. lib/api/merge_requests.rb declares milestone and
// milestone_id mutually exclusive and answers 400 for the pair, so the refusal
// names both and says to keep one.
func checkMilestoneChoice(op, title string, idSet bool) error {
	if title != "" && idSet {
		return fmt.Errorf("%s: milestone and milestone_id are mutually exclusive, so pass the milestone's title or its ID, not both", op)
	}
	return nil
}

// Update modifies an existing merge request. Only non-zero fields in the
// input are applied, allowing partial updates such as changing the title,
// description, target branch, assignees, reviewers, or triggering a state
// transition (close/reopen).
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("mrUpdate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("mrUpdate", "merge_request_iid")
	}
	if err := toolutil.ConfirmQuickActionsOptional(ctx, "mrUpdate", input.Description); err != nil {
		return Output{}, err
	}
	opts, nulls, err := buildUpdateOpts(input)
	if err != nil {
		return Output{}, err
	}
	if countErr := checkApprovalRuleCounts("mrUpdate", input.ApprovalRulesAttributes); countErr != nil {
		return Output{}, countErr
	}
	if aloneErr := checkApprovalsNotAlone(input, opts, nulls); aloneErr != nil {
		return Output{}, aloneErr
	}
	if askErr := confirmAssigneesCleared(ctx, client, input); askErr != nil {
		return Output{}, askErr
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	mr, _, err := client.GL().MergeRequests.UpdateMergeRequest(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx),
		toolutil.EditJSONBody(nulls),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
			"approvals_before_merge": input.ApprovalsBeforeMerge, "approval_rules_attributes": input.ApprovalRulesAttributes,
		}))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return Output{}, toolutil.WrapErrWithHint("mrUpdate", err,
				"verify project_id and merge_request_iid. Use merge_request.list to check available MRs")
		}
		return Output{}, toolutil.WrapErrWithStatusHint("mrUpdate", err, http.StatusConflict,
			"the title or description changed after the merge request was read. Label and state changes of this request may already be applied. Read it again with merge_request.get and retry with the lock_version it returns")
	}
	return mergeRequestOutput("mrUpdate", mr, captured)
}

// Merge accepts (merges) a merge request. It reads the merge request first,
// for two reasons. When the caller left squash out and the merge request
// squashes on merge, it sends squash=true, which a project whose squash option
// is always needs when the merge request's own squash flag is off. When the
// caller sent squash=false and the merge request squashes on merge, it refuses
// before merging, because GitLab ignores squash=false on this route and would
// squash anyway (D12 of issue 1293). should_remove_source_branch is the
// caller's alone: GitLab applies the merge request's own flag when it is left
// out and keeps the branch on an explicit false, and the handler used to send
// the flag in place of the caller's false. The read also lets a 405 be
// explained by what blocks the merge, unless GitLab refused it for naming a
// moved project by its old path: the read is a GET, which GitLab follows to
// the new location, so it answers the merge request, while the merge is
// refused before GitLab looks at the merge request at all.
func Merge(ctx context.Context, client *gitlabclient.Client, input MergeInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("mrMerge: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64("mrMerge", "merge_request_iid")
	}

	//gitlab:request optional: a failed prefetch is ignored and the merge runs with the caller's options, so only the merge itself is needed
	prefetched, _, fetchErr := client.GL().MergeRequests.GetMergeRequest(string(input.ProjectID), input.MRIID, nil, gl.WithContext(ctx))
	if fetchErr == nil && prefetched.SquashOnMerge {
		if input.Squash != nil && !*input.Squash {
			return Output{}, fmt.Errorf("mrMerge: merge request !%d squashes its commits on merge, and GitLab ignores squash=false on the merge route, so it would squash anyway. "+
				"To merge without squashing, turn its squash off first with merge_request.update and squash=false, then merge; "+
				"a project whose squash option is always squashes whatever the merge request says", input.MRIID)
		}
		input.Squash = new(true)
	}

	opts := &gl.AcceptMergeRequestOptions{}
	if input.MergeCommitMessage != "" {
		opts.MergeCommitMessage = new(input.MergeCommitMessage)
	}
	if input.Squash != nil {
		opts.Squash = input.Squash
	}
	if input.ShouldRemoveSourceBranch != nil {
		opts.ShouldRemoveSourceBranch = input.ShouldRemoveSourceBranch
	}
	if input.AutoMerge != nil {
		opts.AutoMerge = input.AutoMerge
	}
	if input.MergeWhenPipelineSucceeds != nil {
		opts.MergeWhenPipelineSucceeds = input.MergeWhenPipelineSucceeds //nolint:staticcheck // SA1019: deprecated alias mirrored for 1:1 SDK fidelity; prefer auto_merge.
	}
	if input.SHA != "" {
		opts.SHA = new(input.SHA)
	}
	if input.SquashCommitMessage != "" {
		opts.SquashCommitMessage = new(input.SquashCommitMessage)
	}
	// Captured after the pre-fetch above, so the capture holds the merge's own
	// answer rather than the merge request as it was before it.
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	mr, resp, err := client.GL().MergeRequests.AcceptMergeRequest(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"skip_merge_train": input.SkipMergeTrain}))
	if err != nil {
		return Output{}, mergeFailure(input.MRIID, resp, prefetched, fetchErr, err)
	}
	return mergeRequestOutput("mrMerge", mr, captured)
}

// mergeFailure is the error of a merge GitLab refused with err, answered with
// resp: the moved project refusal as ClassifyError describes it, a 405 the
// pre-fetched merge request explains by what blocks it, the merge permission
// hint for a refusal of the caller's permission, and GitLab's message
// otherwise. The moved project refusal comes first, since GitLab gives it
// before it looks at the merge request, which the pre-fetch read through the
// redirect all the same.
func mergeFailure(mrIID int64, resp *gl.Response, prefetched *gl.MergeRequest, fetchErr, err error) error {
	if toolutil.IsMovedProjectRefusal(err) {
		return toolutil.WrapErrWithMessage("mrMerge", err)
	}
	if resp != nil && resp.StatusCode == http.StatusMethodNotAllowed && fetchErr == nil {
		return diagnoseMergeBlocker(mrIID, prefetched, err)
	}
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint("mrMerge", err, hintMergeRefused)
	}
	return toolutil.WrapErrWithMessage("mrMerge", err)
}

// Approve adds an approval to the specified merge request and returns the
// updated approval state: the approved-by count, overall approved status, the
// approvers, the caller's own approval state and, on an Enterprise Edition
// instance, the approvals required and left and the rules left to satisfy.
func Approve(ctx context.Context, client *gitlabclient.Client, input ApproveInput) (ApproveOutput, error) {
	if err := ctx.Err(); err != nil {
		return ApproveOutput{}, err
	}
	if input.ProjectID == "" {
		return ApproveOutput{}, errors.New("mrApprove: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return ApproveOutput{}, toolutil.ErrRequiredInt64("mrApprove", "merge_request_iid")
	}
	approveOpts := &gl.ApproveMergeRequestOptions{}
	if input.SHA != "" {
		approveOpts.SHA = new(input.SHA)
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	approvals, _, err := client.GL().MergeRequestApprovals.ApproveMergeRequest(string(input.ProjectID), input.MRIID, approveOpts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
			"publish_review": input.PublishReview, "approval_password": input.ApprovalPassword,
		}))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return ApproveOutput{}, toolutil.WrapErrWithHint("mrApprove", err,
				"you may be the MR author (self-approval not allowed) or lack sufficient permissions, or the project requires approvers to authenticate again, which takes the user's own password in approval_password")
		}
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return ApproveOutput{}, toolutil.WrapErrWithHint("mrApprove", err,
				"MR not found or approval features require GitLab Premium. Use merge_request.get to verify")
		}
		return ApproveOutput{}, toolutil.WrapErrWithMessage("mrApprove", err)
	}
	return approvalOutput("mrApprove", approvals, captured)
}

// approvalOutput builds the approval state an approve or an unapprove was
// answered with: the keys every edition sends off client-go's decode, off the
// captured answer each approver whole, and the Enterprise Edition approval
// state, which [mrapprovals.CapturedEnterpriseState] reads off both and a
// Community Edition answer leaves empty. An answer either read
// refuses is the operation's error, since client-go accepted the same bytes and
// the fault is then in the type that read them.
func approvalOutput(op string, approvals *gl.MergeRequestApprovals, captured *gitlabclient.ResponseCapture) (ApproveOutput, error) {
	var extra approvalsExtra
	if err := captured.Decode(&extra); err != nil {
		return ApproveOutput{}, toolutil.WrapErr(op, err)
	}
	state, err := mrapprovals.CapturedEnterpriseState(approvals, captured)
	if err != nil {
		return ApproveOutput{}, toolutil.WrapErr(op, err)
	}
	var approvers []ApproverOutput
	for _, approval := range extra.ApprovedBy {
		approvers = append(approvers, ApproverOutput{User: approval.User, ApprovedAt: toolutil.RFC3339Ptr(approval.ApprovedAt)})
	}
	return ApproveOutput{
		ApprovedBy:              len(approvals.ApprovedBy),
		Approved:                approvals.Approved,
		ApprovedByUsers:         approvers,
		UserHasApproved:         approvals.UserHasApproved,
		UserCanApprove:          approvals.UserCanApprove,
		EnterpriseApprovalState: state,
	}, nil
}

// Unapprove removes the current user's approval from the specified merge
// request and returns the approval state GitLab answers with, which is the
// same one an approve answers with.
//
// client-go's UnapproveMergeRequest discards that answer, so the whole state
// is read off the captured response: a withdrawal that left the merge request
// unapproved, or still approved by somebody else, is then what the caller is
// told rather than a bare confirmation.
func Unapprove(ctx context.Context, client *gitlabclient.Client, input UnapproveInput) (ApproveOutput, error) {
	if err := ctx.Err(); err != nil {
		return ApproveOutput{}, err
	}
	if input.ProjectID == "" {
		return ApproveOutput{}, errors.New("mrUnapprove: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return ApproveOutput{}, toolutil.ErrRequiredInt64("mrUnapprove", "merge_request_iid")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	_, err := client.GL().MergeRequestApprovals.UnapproveMergeRequest(string(input.ProjectID), input.MRIID, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return ApproveOutput{}, toolutil.WrapErrWithHint("mrUnapprove", err,
				"verify project_id and merge_request_iid; unapproval requires you to have previously approved the MR (use merge_request.approve first if you have not)")
		}
		return ApproveOutput{}, toolutil.WrapErrWithMessage("mrUnapprove", err)
	}
	var approvals gl.MergeRequestApprovals
	if err = captured.Decode(&approvals); err != nil {
		return ApproveOutput{}, toolutil.WrapErr("mrUnapprove", err)
	}
	return approvalOutput("mrUnapprove", &approvals, captured)
}

// CommitsInput defines parameters for listing commits in a merge request.
type CommitsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	toolutil.PaginationInput
}

// CommitsOutput holds a paginated list of commits for a merge request.
type CommitsOutput struct {
	toolutil.HintableOutput
	Commits    []commits.Output          `json:"commits"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// mrItemListOptions captures the offset pagination of the per-MR list helpers
// (commits, issues-closed, related-issues), which GitLab pages by offset
// alone and whose routes declare no order_by or sort (issue 1670). applyTo
// wires it onto a [gl.ListOptions] via ApplyListOptions.
type mrItemListOptions struct {
	pagination toolutil.PaginationInput
}

func (o mrItemListOptions) applyTo(opts *gl.ListOptions) {
	toolutil.ApplyListOptions(opts, o.pagination, toolutil.KeysetPaginationInput{})
}

type mergeRequestItemsListArgs struct {
	projectID         toolutil.StringOrInt
	mrIID             int64
	listOpts          mrItemListOptions
	operation         string
	missingProjectMsg string
	notFoundHint      string
}

// listMergeRequestItems converts the whole page at once rather than one item
// at a time, because a converter may need the captured response beside what
// the SDK decoded (ADR-0021) and a capture answers for the page.
func listMergeRequestItems[T, O, R any](ctx context.Context, args mergeRequestItemsListArgs, list func(string, int64, mrItemListOptions, ...gl.RequestOptionFunc) ([]T, *gl.Response, error), convert func([]T) ([]O, error), buildOutput func([]O, toolutil.PaginationOutput) R) (R, error) {
	var zero R
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if args.projectID == "" {
		return zero, errors.New(args.missingProjectMsg)
	}
	if args.mrIID <= 0 {
		return zero, toolutil.ErrRequiredInt64(args.operation, "merge_request_iid")
	}
	items, resp, err := list(string(args.projectID), args.mrIID, args.listOpts, gl.WithContext(ctx))
	if err != nil {
		return zero, toolutil.WrapErrWithStatusHint(args.operation, err, http.StatusNotFound, args.notFoundHint)
	}
	out, err := convert(items)
	if err != nil {
		return zero, toolutil.WrapErr(args.operation, err)
	}
	return buildOutput(out, toolutil.PaginationFromResponse(resp)), nil
}

// Commits retrieves the list of commits in a merge request.
func Commits(ctx context.Context, client *gitlabclient.Client, input CommitsInput) (CommitsOutput, error) {
	return listMergeRequestItems(ctx, mergeRequestItemsListArgs{
		projectID: input.ProjectID, mrIID: input.MRIID, operation: "mrCommits",
		listOpts:          mrItemListOptions{pagination: input.PaginationInput},
		missingProjectMsg: "mrCommits: project_id is required. Use project.list to find the ID first, then pass it as project_id",
		notFoundHint:      "verify project_id and merge_request_iid (project-scoped IID, not global merge_request_id) with merge_request.get",
	},
		func(projectID string, mrIID int64, lo mrItemListOptions, opts ...gl.RequestOptionFunc) ([]*gl.Commit, *gl.Response, error) {
			listOptions := &gl.GetMergeRequestCommitsOptions{}
			lo.applyTo(&listOptions.ListOptions)
			return client.GL().MergeRequests.GetMergeRequestCommits(projectID, mrIID, listOptions, opts...)
		}, func(page []*gl.Commit) ([]commits.Output, error) {
			out := make([]commits.Output, len(page))
			for i, c := range page {
				out[i] = commits.ToOutput(c)
			}
			return out, nil
		}, func(out []commits.Output, pagination toolutil.PaginationOutput) CommitsOutput {
			return CommitsOutput{Commits: out, Pagination: pagination}
		})
}

// PipelinesInput defines parameters for listing pipelines of a merge request,
// and the page of them to list. client-go's ListMergeRequestPipelines takes no
// options struct, so the page travels as a request option.
type PipelinesInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	toolutil.PaginationInput
}

// PipelinesOutput holds one page of the pipelines of a merge request.
type PipelinesOutput struct {
	toolutil.HintableOutput
	Pipelines  []pipelines.Output        `json:"pipelines"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// Pipelines retrieves one page of the pipelines of a merge request. GitLab
// pages the list whether or not the route declares page and per_page, which
// it does not.
func Pipelines(ctx context.Context, client *gitlabclient.Client, input PipelinesInput) (PipelinesOutput, error) {
	if err := ctx.Err(); err != nil {
		return PipelinesOutput{}, err
	}
	if input.ProjectID == "" {
		return PipelinesOutput{}, errors.New("mrPipelines: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return PipelinesOutput{}, toolutil.ErrRequiredInt64("mrPipelines", "merge_request_iid")
	}

	pipelineList, resp, err := client.GL().MergeRequests.ListMergeRequestPipelines(string(input.ProjectID), input.MRIID, gl.WithContext(ctx), toolutil.PaginationRequestOption(input.PaginationInput))
	if err != nil {
		return PipelinesOutput{}, toolutil.WrapErrWithStatusHint("mrPipelines", err, http.StatusNotFound,
			"verify project_id and merge_request_iid with merge_request.get. The MR may have no pipelines yet (use merge_request.create_pipeline to trigger one)")
	}

	out := make([]pipelines.Output, len(pipelineList))
	for i, p := range pipelineList {
		out[i] = pipelines.ToOutput(p)
	}
	return PipelinesOutput{Pipelines: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// DeleteInput defines parameters for deleting a merge request.
type DeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID to delete (project-scoped, not 'merge_request_id'),required"`
}

// Delete permanently deletes a merge request.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("mrDelete: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return toolutil.ErrRequiredInt64("mrDelete", "merge_request_iid")
	}

	_, err := client.GL().MergeRequests.DeleteMergeRequest(string(input.ProjectID), input.MRIID, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return toolutil.WrapErrWithHint("mrDelete", err,
				"only project owners can delete MRs. Use merge_request.update with state_event='close' to close it instead")
		}
		return toolutil.WrapErrWithMessage("mrDelete", err)
	}
	return nil
}

// RebaseInput defines parameters for rebasing a merge request.
type RebaseInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"            jsonschema:"Merge request IID to rebase (project-scoped, not 'merge_request_id'),required"`
	SkipCI    bool                 `json:"skip_ci,omitempty"  jsonschema:"Skip triggering CI pipeline after rebase"`
}

// RebaseOutput represents the result of a rebase operation.
type RebaseOutput struct {
	toolutil.HintableOutput
	RebaseInProgress bool `json:"rebase_in_progress"`
}

// Rebase triggers a rebase of the merge request's source branch.
func Rebase(ctx context.Context, client *gitlabclient.Client, input RebaseInput) (RebaseOutput, error) {
	if err := ctx.Err(); err != nil {
		return RebaseOutput{}, err
	}
	if input.ProjectID == "" {
		return RebaseOutput{}, errors.New("mrRebase: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return RebaseOutput{}, toolutil.ErrRequiredInt64("mrRebase", "merge_request_iid")
	}

	opts := &gl.RebaseMergeRequestOptions{}
	if input.SkipCI {
		opts.SkipCI = new(true)
	}

	resp, err := client.GL().MergeRequests.RebaseMergeRequest(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) || toolutil.IsHTTPStatus(err, http.StatusConflict) {
			return RebaseOutput{}, toolutil.WrapErrWithHint("mrRebase", err,
				"rebase may have conflicts requiring manual resolution, or a rebase is already in progress. Use merge_request.get to check rebase_in_progress")
		}
		return RebaseOutput{}, toolutil.WrapErrWithMessage("mrRebase", err)
	}

	return RebaseOutput{RebaseInProgress: resp.StatusCode == http.StatusAccepted}, nil
}

// ---------------------------------------------------------------------------
// Global & Group MR listing
// ---------------------------------------------------------------------------.

// ListGlobalInput defines filters for GitLab's global merge request list,
// GET /merge_requests, which answers only the merge requests the caller
// created unless Scope names another scope.
type ListGlobalInput struct {
	State                  string                     `json:"state,omitempty"           jsonschema:"Filter by state (opened, closed, merged, all)"`
	Labels                 []string                   `json:"labels,omitempty"          jsonschema:"Label names to filter by (or None/Any)"`
	NotLabels              []string                   `json:"not_labels,omitempty"      jsonschema:"Label names to exclude"`
	Milestone              string                     `json:"milestone,omitempty"       jsonschema:"Milestone title to filter by (or None/Any)"`
	Scope                  string                     `json:"scope,omitempty"           jsonschema:"Which merge requests to return: created_by_me (the caller's own, and GitLab's default when scope is omitted), assigned_to_me, reviews_for_me, or all (every merge request the caller can see)"`
	Search                 string                     `json:"search,omitempty"          jsonschema:"Search in title and description"`
	SourceBranch           string                     `json:"source_branch,omitempty"   jsonschema:"Filter by source branch name"`
	SourceProjectID        int64                      `json:"source_project_id,omitempty" jsonschema:"Filter by the ID of the project the MR's source branch is in, a fork's ID for the MRs opened from it"`
	TargetBranch           string                     `json:"target_branch,omitempty"   jsonschema:"Filter by target branch name"`
	AuthorUsername         string                     `json:"author_username,omitempty"     jsonschema:"Filter by author username"`
	NotAuthorUsername      string                     `json:"not_author_username,omitempty" jsonschema:"Exclude MRs authored by this username"`
	ReviewerUsername       string                     `json:"reviewer_username,omitempty"   jsonschema:"Filter by reviewer username"`
	In                     string                     `json:"in,omitempty"                  jsonschema:"Scope of the search filter (e.g. title, description, or title,description)"`
	MyReactionEmoji        string                     `json:"my_reaction_emoji,omitempty"   jsonschema:"Filter by MRs the caller reacted to with this emoji (e.g. thumbsup, or None/Any)"`
	View                   string                     `json:"view,omitempty"                jsonschema:"Set to 'simple' to return only basic MR fields"`
	WIP                    string                     `json:"wip,omitempty"                 jsonschema:"Filter by draft/WIP status: 'yes' for draft MRs, 'no' for non-draft"`
	AuthorID               int64                      `json:"author_id,omitempty"           jsonschema:"Filter by author user ID"`
	AssigneeID             toolutil.StringOrInt       `json:"assignee_id,omitempty"         jsonschema:"Filter by assignee: a user ID, None for merge requests nobody is assigned, or Any for those somebody is"`
	ReviewerID             toolutil.StringOrInt       `json:"reviewer_id,omitempty"         jsonschema:"Filter by reviewer: a user ID, None for merge requests with no reviewer, or Any for those with one"`
	ApproverIDs            toolutil.ApproverIDsFilter `json:"approver_ids,omitempty"        tier:"premium" jsonschema:"Filter by MRs with all listed users as eligible approvers. Accepts user IDs, or exactly one of \"Any\" (has approvers) or \"None\" (has none)"`
	ApprovedByIDs          toolutil.ApproverIDsFilter `json:"approved_by_ids,omitempty"     build:"ee" jsonschema:"Filter by MRs approved by all listed user IDs, 5 at most. Accepts user IDs, or exactly one of \"Any\" (approved by someone) or \"None\" (unapproved). Needs GitLab Enterprise Edition"`
	ApprovedByUsernames    []string                   `json:"approved_by_usernames,omitempty" build:"ee" jsonschema:"Filter by MRs approved by all listed usernames, 5 at most. Accepts usernames, or exactly one of \"Any\" (approved by someone) or \"None\" (unapproved). Cannot be combined with approved_by_ids. Needs GitLab Enterprise Edition"`
	WithLabelsDetails      *bool                      `json:"with_labels_details,omitempty"       jsonschema:"Include full label details (color, description) in the response"`
	WithMergeStatusRecheck *bool                      `json:"with_merge_status_recheck,omitempty" jsonschema:"Asynchronously recalculate each MR's merge_status before returning"`
	Draft                  *bool                      `json:"draft,omitempty"           jsonschema:"Filter by draft status (true=only drafts, false=only non-drafts)"`
	NonArchived            *bool                      `json:"non_archived,omitempty"    jsonschema:"Return merge requests from non-archived projects only. Default is false, which includes those of archived projects"`
	CreatedAfter           string                     `json:"created_after,omitempty"   jsonschema:"Return MRs created after date (ISO 8601)"`
	CreatedBefore          string                     `json:"created_before,omitempty"  jsonschema:"Return MRs created before date (ISO 8601)"`
	UpdatedAfter           string                     `json:"updated_after,omitempty"   jsonschema:"Return MRs updated after date (ISO 8601)"`
	UpdatedBefore          string                     `json:"updated_before,omitempty"  jsonschema:"Return MRs updated before date (ISO 8601)"`
	Environment            string                     `json:"environment,omitempty"     jsonschema:"Filter by MRs deployed to this environment name"`
	DeployedAfter          string                     `json:"deployed_after,omitempty"  jsonschema:"Return MRs deployed after date (ISO 8601)"`
	DeployedBefore         string                     `json:"deployed_before,omitempty" jsonschema:"Return MRs deployed before date (ISO 8601)"`
	AssigneeUsername       []string                   `json:"assignee_username,omitempty"     jsonschema:"Filter by assignee usernames: MRs assigned to all of them. GitLab takes one unless the license carries multiple assignees (Premium or Ultimate). Cannot be combined with assignee_id"`
	MergeUserID            int64                      `json:"merge_user_id,omitempty"         jsonschema:"Filter by the user ID of who merged the MR. Cannot be combined with merge_user_username"`
	MergeUserUsername      string                     `json:"merge_user_username,omitempty"   jsonschema:"Filter by the username of who merged the MR. Cannot be combined with merge_user_id"`
	MergedAfter            string                     `json:"merged_after,omitempty"          jsonschema:"Return MRs merged on or after this time (ISO 8601, e.g. 2025-01-01T00:00:00Z)"`
	MergedBefore           string                     `json:"merged_before,omitempty"         jsonschema:"Return MRs merged on or before this time (ISO 8601, e.g. 2025-12-31T23:59:59Z)"`
	NotAssigneeID          int64                      `json:"not_assignee_id,omitempty"       jsonschema:"Exclude MRs assigned to this user ID"`
	NotAssigneeUsername    []string                   `json:"not_assignee_username,omitempty" jsonschema:"Exclude MRs assigned to these usernames. GitLab takes one unless the license carries multiple assignees (Premium or Ultimate)"`
	NotAuthorID            int64                      `json:"not_author_id,omitempty"         jsonschema:"Exclude MRs authored by this user ID"`
	NotMilestone           string                     `json:"not_milestone,omitempty"         jsonschema:"Exclude MRs in this milestone (its title)"`
	NotMyReactionEmoji     string                     `json:"not_my_reaction_emoji,omitempty" jsonschema:"Exclude MRs the caller reacted to with this emoji (e.g. thumbsup)"`
	NotReviewerID          int64                      `json:"not_reviewer_id,omitempty"       jsonschema:"Exclude MRs with this user ID as a reviewer"`
	NotReviewerUsername    string                     `json:"not_reviewer_username,omitempty" jsonschema:"Exclude MRs with this username as a reviewer"`
	OrderBy                string                     `json:"order_by,omitempty"        jsonschema:"Order by field (created_at, updated_at, title, merged_at, label_priority, milestone_due, popularity, priority)"`
	Sort                   string                     `json:"sort,omitempty"            jsonschema:"Sort direction (asc, desc)"`
	toolutil.PaginationInput
}

// ListGlobal returns a page of GitLab's global merge request list. The scope
// is passed through as the caller wrote it, so an omitted one gets GitLab's
// default, created_by_me: the merge requests the caller created, not every
// merge request it can see, which takes scope=all.
func ListGlobal(ctx context.Context, client *gitlabclient.Client, input ListGlobalInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	opts, err := buildGlobalListOptions(input)
	if err != nil {
		return ListOutput{}, err
	}
	approvers, err := approvedByUsernames(input.ApprovedByUsernames)
	if err != nil {
		return ListOutput{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	mrs, resp, err := client.GL().MergeRequests.ListMergeRequests(opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"source_project_id": input.SourceProjectID, "approved_by_usernames": approvers}))
	if err != nil {
		// No scope is a remedy for this 401. GET /merge_requests demands a
		// user only when scope is not all, and the API guard refuses a token
		// it cannot use whatever the scope, so the one cause left is the token.
		return ListOutput{}, toolutil.WrapErrWithStatusHint("mrListGlobal", err, http.StatusUnauthorized,
			"GitLab answers the global merge request list with 401 only when it refused the token itself, not for a missing permission: check that the token is valid, has not expired and has not been revoked")
	}
	return mergeRequestListOutput("mrListGlobal", mrs, resp, captured)
}

// buildGlobalListOptions maps ListGlobalInput to the GitLab API list options.
func buildGlobalListOptions(input ListGlobalInput) (*gl.ListMergeRequestsOptions, error) {
	opts := &gl.ListMergeRequestsOptions{}
	if err := applyMergeRequestListFilters(globalMRListFilters(input), globalMergeRequestListTarget(opts)); err != nil {
		return nil, err
	}
	return opts, nil
}

// globalMRListFilters reads the global list input; see [groupMRListFilters]
// for why its twins are not copies of it.
func globalMRListFilters(input ListGlobalInput) mergeRequestListFilters {
	return mergeRequestListFilters{
		State: input.State, Labels: input.Labels, NotLabels: input.NotLabels, Milestone: input.Milestone,
		Scope: input.Scope, Search: input.Search, SourceBranch: input.SourceBranch, TargetBranch: input.TargetBranch,
		AuthorUsername: input.AuthorUsername, NotAuthorUsername: input.NotAuthorUsername, ReviewerUsername: input.ReviewerUsername,
		In: input.In, MyReactionEmoji: input.MyReactionEmoji, View: input.View, WIP: input.WIP,
		AuthorID: input.AuthorID, AssigneeID: input.AssigneeID, ReviewerID: input.ReviewerID,
		ApproverIDs: input.ApproverIDs, ApprovedByIDs: input.ApprovedByIDs,
		WithLabelsDetails: input.WithLabelsDetails, WithMergeRecheck: input.WithMergeStatusRecheck,
		Draft: input.Draft, NonArchived: input.NonArchived, CreatedAfter: input.CreatedAfter, CreatedBefore: input.CreatedBefore, UpdatedAfter: input.UpdatedAfter,
		UpdatedBefore: input.UpdatedBefore, OrderBy: input.OrderBy, Sort: input.Sort, Page: input.Page, PerPage: input.PerPage,
		Environment: input.Environment, DeployedAfter: input.DeployedAfter, DeployedBefore: input.DeployedBefore,
		AssigneeUsername: input.AssigneeUsername, NotAssigneeUsername: input.NotAssigneeUsername,
		MergeUserID: input.MergeUserID, NotAssigneeID: input.NotAssigneeID, NotAuthorID: input.NotAuthorID,
		NotReviewerID: input.NotReviewerID, MergeUserUsername: input.MergeUserUsername, NotMilestone: input.NotMilestone,
		NotMyReactionEmoji: input.NotMyReactionEmoji, NotReviewerUsername: input.NotReviewerUsername,
		MergedAfter: input.MergedAfter, MergedBefore: input.MergedBefore,
	}
}

func globalMergeRequestListTarget(opts *gl.ListMergeRequestsOptions) mergeRequestListTarget {
	return newMergeRequestListTarget(mergeRequestListTargetFields{
		state: &opts.State, labels: &opts.Labels, notLabels: &opts.NotLabels, milestone: &opts.Milestone, scope: &opts.Scope,
		search: &opts.Search, sourceBranch: &opts.SourceBranch, targetBranch: &opts.TargetBranch, authorUsername: &opts.AuthorUsername,
		notAuthorUsername: &opts.NotAuthorUsername, reviewerUsername: &opts.ReviewerUsername,
		in:              &opts.In,
		myReactionEmoji: &opts.MyReactionEmoji, view: &opts.View, wip: &opts.WIP, authorID: &opts.AuthorID,
		assigneeID: &opts.AssigneeID, reviewerID: &opts.ReviewerID, approverIDs: &opts.ApproverIDs, approvedByIDs: &opts.ApprovedByIDs,
		withLabelsDetails: &opts.WithLabelsDetails, withMergeRecheck: &opts.WithMergeStatusRecheck,
		draft: &opts.Draft, nonArchived: &opts.NonArchived, createdAfter: &opts.CreatedAfter, createdBefore: &opts.CreatedBefore,
		updatedAfter: &opts.UpdatedAfter, updatedBefore: &opts.UpdatedBefore, orderBy: &opts.OrderBy, sort: &opts.Sort,
		listOptions: &opts.ListOptions,
		environment: &opts.Environment, deployedAfter: &opts.DeployedAfter, deployedBefore: &opts.DeployedBefore,
		assigneeUsername: &opts.AssigneeUsername, notAssigneeUsername: &opts.NotAssigneeUsername,
		mergeUserID: &opts.MergeUserID, notAssigneeID: &opts.NotAssigneeID, notAuthorID: &opts.NotAuthorID,
		notReviewerID: &opts.NotReviewerID, mergeUserUsername: &opts.MergeUserUsername, notMilestone: &opts.NotMilestone,
		notMyReactionEmoji: &opts.NotMyReactionEmoji, notReviewerUsername: &opts.NotReviewerUsername,
		mergedAfter: &opts.MergedAfter, mergedBefore: &opts.MergedBefore,
	})
}

type mergeRequestListTargetFields struct {
	state               **string
	labels              **gl.LabelOptions
	notLabels           **gl.LabelOptions
	milestone           **string
	scope               **string
	search              **string
	sourceBranch        **string
	targetBranch        **string
	authorUsername      **string
	notAuthorUsername   **string
	reviewerUsername    **string
	in                  **string
	myReactionEmoji     **string
	view                **string
	wip                 **string
	environment         **string
	authorID            **int64
	assigneeID          **gl.AssigneeIDValue
	reviewerID          **gl.ReviewerIDValue
	approverIDs         **gl.ApproverIDsValue
	approvedByIDs       **gl.ApproverIDsValue
	withLabelsDetails   **bool
	withMergeRecheck    **bool
	draft               **bool
	nonArchived         **bool
	createdAfter        **time.Time
	createdBefore       **time.Time
	updatedAfter        **time.Time
	updatedBefore       **time.Time
	deployedAfter       **time.Time
	deployedBefore      **time.Time
	orderBy             **string
	sort                **string
	listOptions         *gl.ListOptions
	assigneeUsername    **[]string
	notAssigneeUsername **[]string
	mergeUserID         **int64
	notAssigneeID       **gl.AssigneeIDValue
	notAuthorID         **int64
	notReviewerID       **int64
	sourceProjectID     **int64
	mergeUserUsername   **string
	notMilestone        **string
	notMyReactionEmoji  **string
	notReviewerUsername **string
	mergedAfter         **time.Time
	mergedBefore        **time.Time
}

func newMergeRequestListTarget(fields mergeRequestListTargetFields) mergeRequestListTarget {
	return mergeRequestListTarget{
		state: setStringPtr(fields.state), labels: setLabelOptionsPtr(fields.labels), notLabels: setLabelOptionsPtr(fields.notLabels),
		milestone: setStringPtr(fields.milestone), scope: setStringPtr(fields.scope), search: setStringPtr(fields.search),
		sourceBranch: setStringPtr(fields.sourceBranch), targetBranch: setStringPtr(fields.targetBranch),
		authorUsername: setStringPtr(fields.authorUsername), notAuthorUsername: setStringPtr(fields.notAuthorUsername),
		reviewerUsername: setStringPtr(fields.reviewerUsername), in: setStringPtr(fields.in),
		myReactionEmoji: setStringPtr(fields.myReactionEmoji), view: setStringPtr(fields.view), wip: setStringPtr(fields.wip),
		environment: setStringPtr(fields.environment), authorID: setInt64Ptr(fields.authorID),
		assigneeID: setAssigneeIDPtr(fields.assigneeID), reviewerID: setReviewerIDPtr(fields.reviewerID),
		approverIDs: setApproverIDsPtr(fields.approverIDs), approvedByIDs: setApproverIDsPtr(fields.approvedByIDs),
		withLabelsDetails: setBoolPtr(fields.withLabelsDetails), withMergeRecheck: setBoolPtr(fields.withMergeRecheck),
		draft: setBoolPtr(fields.draft), nonArchived: setBoolPtr(fields.nonArchived),
		createdAfter: setTimePtr(fields.createdAfter), createdBefore: setTimePtr(fields.createdBefore),
		updatedAfter: setTimePtr(fields.updatedAfter), updatedBefore: setTimePtr(fields.updatedBefore),
		deployedAfter: setTimePtr(fields.deployedAfter), deployedBefore: setTimePtr(fields.deployedBefore),
		orderBy: setStringPtr(fields.orderBy), sort: setStringPtr(fields.sort), listOptions: fields.listOptions,
		assigneeUsername: setStringSlicePtr(fields.assigneeUsername), notAssigneeUsername: setStringSlicePtr(fields.notAssigneeUsername),
		mergeUserID: setInt64Ptr(fields.mergeUserID), notAssigneeID: setUserAssigneeIDPtr(fields.notAssigneeID),
		notAuthorID: setInt64Ptr(fields.notAuthorID), notReviewerID: setInt64Ptr(fields.notReviewerID),
		sourceProjectID: setInt64Ptr(fields.sourceProjectID), mergeUserUsername: setStringPtr(fields.mergeUserUsername),
		notMilestone: setStringPtr(fields.notMilestone), notMyReactionEmoji: setStringPtr(fields.notMyReactionEmoji),
		notReviewerUsername: setStringPtr(fields.notReviewerUsername),
		mergedAfter:         setTimePtr(fields.mergedAfter), mergedBefore: setTimePtr(fields.mergedBefore),
	}
}

// setInt64Ptr returns a setter that wraps a scalar int64 into a *int64 stored
// on the target options field (used for author_id).
func setInt64Ptr(target **int64) func(int64) {
	return func(value int64) {
		v := value
		*target = &v
	}
}

// setUserAssigneeIDPtr returns a setter that stores a user ID as the SDK's
// assignee filter value. The negated assignee filter takes a user ID alone:
// GitLab declares None and Any for it as for assignee_id, and
// Issuables::AssigneeFilter#by_negated_assignee reads either as a user ID no
// user has, which excludes nobody.
func setUserAssigneeIDPtr(target **gl.AssigneeIDValue) func(int64) {
	return func(value int64) { *target = gl.AssigneeID(value) }
}

// setAssigneeIDPtr returns a setter that stores an assignee filter, a user ID
// or None or Any, on the target options field.
func setAssigneeIDPtr(target **gl.AssigneeIDValue) func(*gl.AssigneeIDValue) {
	return func(value *gl.AssigneeIDValue) { *target = value }
}

// setReviewerIDPtr returns a setter that stores a reviewer filter, a user ID
// or None or Any, on the target options field.
func setReviewerIDPtr(target **gl.ReviewerIDValue) func(*gl.ReviewerIDValue) {
	return func(value *gl.ReviewerIDValue) { *target = value }
}

// setApproverIDsPtr returns a setter that wraps a slice of user IDs into the
// SDK's *ApproverIDsValue via gl.ApproverIDs (used for approver_ids and
// approved_by_ids).
func setApproverIDsPtr(target **gl.ApproverIDsValue) func(*gl.ApproverIDsValue) {
	return func(value *gl.ApproverIDsValue) { *target = value }
}

func setStringSlicePtr(target **[]string) func([]string) {
	return func(value []string) { *target = &value }
}

func setStringPtr(target **string) func(*string) {
	return func(value *string) { *target = value }
}

func setLabelOptionsPtr(target **gl.LabelOptions) func(*gl.LabelOptions) {
	return func(value *gl.LabelOptions) { *target = value }
}

func setBoolPtr(target **bool) func(*bool) {
	return func(value *bool) { *target = value }
}

func setTimePtr(target **time.Time) func(*time.Time) {
	return func(value *time.Time) { *target = value }
}

// ListGroupInput defines filters for listing merge requests in a group.
type ListGroupInput struct {
	GroupID                toolutil.StringOrInt       `json:"group_id"                    jsonschema:"Group ID or URL-encoded path,required"`
	State                  string                     `json:"state,omitempty"             jsonschema:"Filter by state (opened, closed, merged, all)"`
	Labels                 []string                   `json:"labels,omitempty"            jsonschema:"Label names to filter by (or None/Any)"`
	NotLabels              []string                   `json:"not_labels,omitempty"        jsonschema:"Label names to exclude"`
	Milestone              string                     `json:"milestone,omitempty"         jsonschema:"Milestone title to filter by (or None/Any)"`
	Scope                  string                     `json:"scope,omitempty"             jsonschema:"Filter by scope (created_by_me, assigned_to_me, reviews_for_me, all)"`
	Search                 string                     `json:"search,omitempty"            jsonschema:"Search in title and description"`
	SourceBranch           string                     `json:"source_branch,omitempty"     jsonschema:"Filter by source branch name"`
	TargetBranch           string                     `json:"target_branch,omitempty"     jsonschema:"Filter by target branch name"`
	AuthorUsername         string                     `json:"author_username,omitempty"     jsonschema:"Filter by author username"`
	NotAuthorUsername      string                     `json:"not_author_username,omitempty" jsonschema:"Exclude MRs authored by this username"`
	ReviewerUsername       string                     `json:"reviewer_username,omitempty"   jsonschema:"Filter by reviewer username"`
	In                     string                     `json:"in,omitempty"                  jsonschema:"Scope of the search filter (e.g. title, description, or title,description)"`
	MyReactionEmoji        string                     `json:"my_reaction_emoji,omitempty"   jsonschema:"Filter by MRs the caller reacted to with this emoji (e.g. thumbsup, or None/Any)"`
	View                   string                     `json:"view,omitempty"                jsonschema:"Set to 'simple' to return only basic MR fields"`
	WIP                    string                     `json:"wip,omitempty"                 jsonschema:"Filter by draft/WIP status: 'yes' for draft MRs, 'no' for non-draft"`
	AuthorID               int64                      `json:"author_id,omitempty"           jsonschema:"Filter by author user ID"`
	AssigneeID             toolutil.StringOrInt       `json:"assignee_id,omitempty"         jsonschema:"Filter by assignee: a user ID, None for merge requests nobody is assigned, or Any for those somebody is"`
	ReviewerID             toolutil.StringOrInt       `json:"reviewer_id,omitempty"         jsonschema:"Filter by reviewer: a user ID, None for merge requests with no reviewer, or Any for those with one"`
	ApproverIDs            toolutil.ApproverIDsFilter `json:"approver_ids,omitempty"        tier:"premium" jsonschema:"Filter by MRs with all listed users as eligible approvers. Accepts user IDs, or exactly one of \"Any\" (has approvers) or \"None\" (has none)"`
	ApprovedByIDs          toolutil.ApproverIDsFilter `json:"approved_by_ids,omitempty"     build:"ee" jsonschema:"Filter by MRs approved by all listed user IDs, 5 at most. Accepts user IDs, or exactly one of \"Any\" (approved by someone) or \"None\" (unapproved). Needs GitLab Enterprise Edition"`
	ApprovedByUsernames    []string                   `json:"approved_by_usernames,omitempty" build:"ee" jsonschema:"Filter by MRs approved by all listed usernames, 5 at most. Accepts usernames, or exactly one of \"Any\" (approved by someone) or \"None\" (unapproved). Cannot be combined with approved_by_ids. Needs GitLab Enterprise Edition"`
	WithLabelsDetails      *bool                      `json:"with_labels_details,omitempty"       jsonschema:"Include full label details (color, description) in the response"`
	WithMergeStatusRecheck *bool                      `json:"with_merge_status_recheck,omitempty" jsonschema:"Asynchronously recalculate each MR's merge_status before returning"`
	Draft                  *bool                      `json:"draft,omitempty"             jsonschema:"Filter by draft status (true=only drafts, false=only non-drafts)"`
	NonArchived            *bool                      `json:"non_archived,omitempty"      jsonschema:"Return merge requests from non-archived projects only. Default is true"`
	CreatedAfter           string                     `json:"created_after,omitempty"     jsonschema:"Return MRs created after date (ISO 8601)"`
	CreatedBefore          string                     `json:"created_before,omitempty"    jsonschema:"Return MRs created before date (ISO 8601)"`
	UpdatedAfter           string                     `json:"updated_after,omitempty"     jsonschema:"Return MRs updated after date (ISO 8601)"`
	UpdatedBefore          string                     `json:"updated_before,omitempty"    jsonschema:"Return MRs updated before date (ISO 8601)"`
	Environment            string                     `json:"environment,omitempty"       jsonschema:"Filter by MRs deployed to this environment name"`
	DeployedAfter          string                     `json:"deployed_after,omitempty"    jsonschema:"Return MRs deployed after date (ISO 8601)"`
	DeployedBefore         string                     `json:"deployed_before,omitempty"   jsonschema:"Return MRs deployed before date (ISO 8601)"`
	SourceProjectID        int64                      `json:"source_project_id,omitempty" jsonschema:"Filter by the ID of the project the MR's source branch is in"`
	AssigneeUsername       []string                   `json:"assignee_username,omitempty"     jsonschema:"Filter by assignee usernames: MRs assigned to all of them. GitLab takes one unless the license carries multiple assignees (Premium or Ultimate). Cannot be combined with assignee_id"`
	MergeUserID            int64                      `json:"merge_user_id,omitempty"         jsonschema:"Filter by the user ID of who merged the MR. Cannot be combined with merge_user_username"`
	MergeUserUsername      string                     `json:"merge_user_username,omitempty"   jsonschema:"Filter by the username of who merged the MR. Cannot be combined with merge_user_id"`
	MergedAfter            string                     `json:"merged_after,omitempty"          jsonschema:"Return MRs merged on or after this time (ISO 8601, e.g. 2025-01-01T00:00:00Z)"`
	MergedBefore           string                     `json:"merged_before,omitempty"         jsonschema:"Return MRs merged on or before this time (ISO 8601, e.g. 2025-12-31T23:59:59Z)"`
	NotAssigneeID          int64                      `json:"not_assignee_id,omitempty"       jsonschema:"Exclude MRs assigned to this user ID"`
	NotAssigneeUsername    []string                   `json:"not_assignee_username,omitempty" jsonschema:"Exclude MRs assigned to these usernames. GitLab takes one unless the license carries multiple assignees (Premium or Ultimate)"`
	NotAuthorID            int64                      `json:"not_author_id,omitempty"         jsonschema:"Exclude MRs authored by this user ID"`
	NotMilestone           string                     `json:"not_milestone,omitempty"         jsonschema:"Exclude MRs in this milestone (its title)"`
	NotMyReactionEmoji     string                     `json:"not_my_reaction_emoji,omitempty" jsonschema:"Exclude MRs the caller reacted to with this emoji (e.g. thumbsup)"`
	NotReviewerID          int64                      `json:"not_reviewer_id,omitempty"       jsonschema:"Exclude MRs with this user ID as a reviewer"`
	NotReviewerUsername    string                     `json:"not_reviewer_username,omitempty" jsonschema:"Exclude MRs with this username as a reviewer"`
	OrderBy                string                     `json:"order_by,omitempty"          jsonschema:"Order by field (created_at, updated_at, title, merged_at, label_priority, milestone_due, popularity, priority)"`
	Sort                   string                     `json:"sort,omitempty"              jsonschema:"Sort direction (asc, desc)"`
	toolutil.PaginationInput
}

// ListGroup returns a paginated list of merge requests in a group.
func ListGroup(ctx context.Context, client *gitlabclient.Client, input ListGroupInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.GroupID == "" {
		return ListOutput{}, errors.New("mrListGroup: group_id is required")
	}
	opts, err := buildGroupListOptions(input)
	if err != nil {
		return ListOutput{}, err
	}
	approvers, err := approvedByUsernames(input.ApprovedByUsernames)
	if err != nil {
		return ListOutput{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	mrs, resp, err := client.GL().MergeRequests.ListGroupMergeRequests(string(input.GroupID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"approved_by_usernames": approvers}))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("mrListGroup", err, http.StatusNotFound,
			"verify the group exists with group.get. Use full_path or numeric ID")
	}
	return mergeRequestListOutput("mrListGroup", mrs, resp, captured)
}

// buildGroupListOptions maps ListGroupInput to the GitLab API list options.
func buildGroupListOptions(input ListGroupInput) (*gl.ListGroupMergeRequestsOptions, error) {
	opts := &gl.ListGroupMergeRequestsOptions{}
	if err := applyMergeRequestListFilters(groupMRListFilters(input), groupMergeRequestListTarget(opts)); err != nil {
		return nil, err
	}
	return opts, nil
}

// groupMRListFilters differs from [globalMRListFilters] by source_project_id
// alone, which only the group list's options model and the global list sends
// beside its own, and is not a copy of it:
// the two read different input types, whose fields happen to carry the same
// names. Unifying them would mean an embedded input struct shared by two
// published tool schemas, which is a larger change than the repetition costs.
func groupMRListFilters(input ListGroupInput) mergeRequestListFilters {
	return mergeRequestListFilters{
		State: input.State, Labels: input.Labels, NotLabels: input.NotLabels, Milestone: input.Milestone,
		Scope: input.Scope, Search: input.Search, SourceBranch: input.SourceBranch, TargetBranch: input.TargetBranch,
		AuthorUsername: input.AuthorUsername, NotAuthorUsername: input.NotAuthorUsername, ReviewerUsername: input.ReviewerUsername,
		In: input.In, MyReactionEmoji: input.MyReactionEmoji, View: input.View, WIP: input.WIP,
		AuthorID: input.AuthorID, AssigneeID: input.AssigneeID, ReviewerID: input.ReviewerID,
		ApproverIDs: input.ApproverIDs, ApprovedByIDs: input.ApprovedByIDs,
		WithLabelsDetails: input.WithLabelsDetails, WithMergeRecheck: input.WithMergeStatusRecheck,
		Draft: input.Draft, NonArchived: input.NonArchived, CreatedAfter: input.CreatedAfter, CreatedBefore: input.CreatedBefore, UpdatedAfter: input.UpdatedAfter,
		UpdatedBefore: input.UpdatedBefore, OrderBy: input.OrderBy, Sort: input.Sort, Page: input.Page, PerPage: input.PerPage,
		Environment: input.Environment, DeployedAfter: input.DeployedAfter, DeployedBefore: input.DeployedBefore,
		AssigneeUsername: input.AssigneeUsername, NotAssigneeUsername: input.NotAssigneeUsername,
		MergeUserID: input.MergeUserID, NotAssigneeID: input.NotAssigneeID, NotAuthorID: input.NotAuthorID,
		NotReviewerID: input.NotReviewerID, MergeUserUsername: input.MergeUserUsername, NotMilestone: input.NotMilestone,
		NotMyReactionEmoji: input.NotMyReactionEmoji, NotReviewerUsername: input.NotReviewerUsername,
		MergedAfter: input.MergedAfter, MergedBefore: input.MergedBefore, SourceProjectID: input.SourceProjectID,
	}
}

func groupMergeRequestListTarget(opts *gl.ListGroupMergeRequestsOptions) mergeRequestListTarget {
	return newMergeRequestListTarget(mergeRequestListTargetFields{
		state: &opts.State, labels: &opts.Labels, notLabels: &opts.NotLabels, milestone: &opts.Milestone, scope: &opts.Scope,
		search: &opts.Search, sourceBranch: &opts.SourceBranch, targetBranch: &opts.TargetBranch, authorUsername: &opts.AuthorUsername,
		notAuthorUsername: &opts.NotAuthorUsername, reviewerUsername: &opts.ReviewerUsername, in: &opts.In,
		myReactionEmoji: &opts.MyReactionEmoji, view: &opts.View, wip: &opts.WIP, authorID: &opts.AuthorID,
		assigneeID: &opts.AssigneeID, reviewerID: &opts.ReviewerID, approverIDs: &opts.ApproverIDs, approvedByIDs: &opts.ApprovedByIDs,
		withLabelsDetails: &opts.WithLabelsDetails, withMergeRecheck: &opts.WithMergeStatusRecheck,
		draft: &opts.Draft, nonArchived: &opts.NonArchived, createdAfter: &opts.CreatedAfter, createdBefore: &opts.CreatedBefore,
		updatedAfter: &opts.UpdatedAfter, updatedBefore: &opts.UpdatedBefore, orderBy: &opts.OrderBy, sort: &opts.Sort,
		listOptions: &opts.ListOptions,
		environment: &opts.Environment, deployedAfter: &opts.DeployedAfter, deployedBefore: &opts.DeployedBefore,
		assigneeUsername: &opts.AssigneeUsername, notAssigneeUsername: &opts.NotAssigneeUsername,
		mergeUserID: &opts.MergeUserID, notAssigneeID: &opts.NotAssigneeID, notAuthorID: &opts.NotAuthorID,
		notReviewerID: &opts.NotReviewerID, mergeUserUsername: &opts.MergeUserUsername, notMilestone: &opts.NotMilestone,
		notMyReactionEmoji: &opts.NotMyReactionEmoji, notReviewerUsername: &opts.NotReviewerUsername,
		mergedAfter: &opts.MergedAfter, mergedBefore: &opts.MergedBefore, sourceProjectID: &opts.SourceProjectID,
	})
}

// ---------------------------------------------------------------------------
// Participants & Reviewers
// ---------------------------------------------------------------------------.

// ParticipantsInput defines parameters for listing the participants or the
// reviewers of a merge request, and the page of them to list.
//
// GitLab pages both lists: each route presents paginate(...), which reads page
// and per_page from the request although neither route declares them. The
// client-go methods take no options struct, so the page travels as a request
// option.
type ParticipantsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	toolutil.PaginationInput
}

// ParticipantOutput represents a single MR participant: the whole of
// lib/api/entities/user_basic.rb, which GET
// /projects/:id/merge_requests/:merge_request_iid/participants presents.
// locked and public_email are read from the captured response, since
// client-go decodes the participants into BasicUser, which models neither.
type ParticipantOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Locked      bool   `json:"locked"`
	PublicEmail string `json:"public_email,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
}

// ParticipantsOutput holds one page of the participants of a merge request.
type ParticipantsOutput struct {
	toolutil.HintableOutput
	Participants []ParticipantOutput       `json:"participants"`
	Pagination   toolutil.PaginationOutput `json:"pagination"`
}

// Participants retrieves one page of the users who participated in a merge
// request.
func Participants(ctx context.Context, client *gitlabclient.Client, input ParticipantsInput) (ParticipantsOutput, error) {
	if err := ctx.Err(); err != nil {
		return ParticipantsOutput{}, err
	}
	if input.ProjectID == "" {
		return ParticipantsOutput{}, errors.New("mrParticipants: project_id is required")
	}
	if input.MRIID <= 0 {
		return ParticipantsOutput{}, toolutil.ErrRequiredInt64("mrParticipants", "merge_request_iid")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	users, resp, err := client.GL().MergeRequests.GetMergeRequestParticipants(string(input.ProjectID), input.MRIID, gl.WithContext(ctx), toolutil.PaginationRequestOption(input.PaginationInput))
	if err != nil {
		return ParticipantsOutput{}, toolutil.WrapErrWithStatusHint("mrParticipants", err, http.StatusNotFound,
			hintVerifyMR)
	}
	extras, err := toolutil.CapturedUserBasics(captured, len(users))
	if err != nil {
		return ParticipantsOutput{}, toolutil.WrapErr("mrParticipants", err)
	}
	out := make([]ParticipantOutput, len(users))
	for i, u := range users {
		out[i] = ParticipantOutput{
			ID:          u.ID,
			Username:    u.Username,
			Name:        u.Name,
			State:       u.State,
			Locked:      extras[i].Locked,
			PublicEmail: extras[i].PublicEmail,
			AvatarURL:   u.AvatarURL,
			WebURL:      u.WebURL,
		}
	}
	return ParticipantsOutput{Participants: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ReviewerOutput represents a single MR reviewer with review state.
//
// GET /projects/:id/merge_requests/:merge_request_iid/reviewers presents
// lib/api/entities/merge_request_reviewer.rb: the reviewer under user, the
// review's state and when the reviewer was assigned. The reviewer's
// UserBasic keys are published one level up, beside the review, so the
// review's state is review_state here rather than a second state key; locked
// and public_email are read from the captured response, since client-go
// decodes the reviewer into BasicUser, which models neither.
type ReviewerOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Locked      bool   `json:"locked"`
	PublicEmail string `json:"public_email,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
	Review      string `json:"review_state,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
}

// ReviewersOutput holds one page of the reviewers of a merge request.
type ReviewersOutput struct {
	toolutil.HintableOutput
	Reviewers  []ReviewerOutput          `json:"reviewers"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// Reviewers retrieves one page of the reviewers assigned to a merge request.
func Reviewers(ctx context.Context, client *gitlabclient.Client, input ParticipantsInput) (ReviewersOutput, error) {
	if err := ctx.Err(); err != nil {
		return ReviewersOutput{}, err
	}
	if input.ProjectID == "" {
		return ReviewersOutput{}, errors.New("mrReviewers: project_id is required")
	}
	if input.MRIID <= 0 {
		return ReviewersOutput{}, toolutil.ErrRequiredInt64("mrReviewers", "merge_request_iid")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	reviewers, resp, err := client.GL().MergeRequests.GetMergeRequestReviewers(string(input.ProjectID), input.MRIID, gl.WithContext(ctx), toolutil.PaginationRequestOption(input.PaginationInput))
	if err != nil {
		return ReviewersOutput{}, toolutil.WrapErrWithStatusHint("mrReviewers", err, http.StatusNotFound,
			"verify project_id and merge_request_iid with merge_request.get. Use merge_request.update with reviewer_ids to assign reviewers")
	}
	extras, err := toolutil.CapturedNestedUserBasics(captured, len(reviewers))
	if err != nil {
		return ReviewersOutput{}, toolutil.WrapErr("mrReviewers", err)
	}
	out := make([]ReviewerOutput, len(reviewers))
	for i, r := range reviewers {
		ro := ReviewerOutput{
			Review: r.State,
		}
		if r.CreatedAt != nil {
			ro.CreatedAt = r.CreatedAt.Format(time.RFC3339)
		}
		if r.User != nil {
			ro.ID = r.User.ID
			ro.Username = r.User.Username
			ro.Name = r.User.Name
			ro.State = r.User.State
			ro.Locked = extras[i].Locked
			ro.PublicEmail = extras[i].PublicEmail
			ro.AvatarURL = r.User.AvatarURL
			ro.WebURL = r.User.WebURL
		}
		out[i] = ro
	}
	return ReviewersOutput{Reviewers: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ---------------------------------------------------------------------------
// Create MR pipeline
// ---------------------------------------------------------------------------.

// CreatePipelineInput defines parameters for creating a pipeline for a merge request.
type CreatePipelineInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	Async     *bool                `json:"async,omitempty"       jsonschema:"Create the pipeline in the background. The answer is then creation_queued with every pipeline field empty (id 0), and the creation can still fail: read merge_request.pipelines to find the pipeline"`
}

// CreatePipelineOutput is the pipeline a merge request create_pipeline
// answers with, or the word that GitLab queued its creation.
type CreatePipelineOutput struct {
	pipelines.Output
	// CreationQueued is set for the 202 GitLab answers an asynchronous
	// creation with. No pipeline exists yet, so every other field is empty.
	CreationQueued bool `json:"creation_queued,omitempty"`
}

// CreatePipeline triggers a new pipeline for the specified merge request, or
// with Async asks GitLab to create it in the background. GitLab answers the
// second with 202 and no pipeline, which client-go reports as a body it could
// not decode, so the status is what tells it from a failure, also when the
// body broke off and the status is all that arrived: read as a failure, that
// answer invites a second request, and so a second pipeline.
func CreatePipeline(ctx context.Context, client *gitlabclient.Client, input CreatePipelineInput) (CreatePipelineOutput, error) {
	if err := ctx.Err(); err != nil {
		return CreatePipelineOutput{}, err
	}
	if input.ProjectID == "" {
		return CreatePipelineOutput{}, errors.New("mrCreatePipeline: project_id is required")
	}
	if input.MRIID <= 0 {
		return CreatePipelineOutput{}, toolutil.ErrRequiredInt64("mrCreatePipeline", "merge_request_iid")
	}
	// This POST presents API::Entities::Ci::Pipeline, twelve keys wider than
	// the basic entity the two pipeline lists send and than gl.PipelineInfo
	// models, so the answer is read through the capture (ADR-0021).
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	pi, resp, err := client.GL().MergeRequests.CreateMergeRequestPipeline(string(input.ProjectID), input.MRIID, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"async": input.Async}))
	if toolutil.AnsweredStatus(resp, err) == http.StatusAccepted {
		return CreatePipelineOutput{CreationQueued: true}, nil
	}
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return CreatePipelineOutput{}, toolutil.WrapErrWithHint("mrCreatePipeline", err,
				"creating MR pipelines requires Developer role on the project; the project may also have CI/CD disabled")
		}
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return CreatePipelineOutput{}, toolutil.WrapErrWithHint("mrCreatePipeline", err,
				"the MR's source branch may have no .gitlab-ci.yml or the pipeline configuration is invalid; use template.lint to validate the YAML")
		}
		return CreatePipelineOutput{}, toolutil.WrapErrWithStatusHint("mrCreatePipeline", err, http.StatusNotFound,
			hintVerifyMR)
	}
	pipeline, err := pipelines.CapturedOutput("mrCreatePipeline", pi, captured)
	if err != nil {
		return CreatePipelineOutput{}, err
	}
	return CreatePipelineOutput{Output: pipeline}, nil
}

// ---------------------------------------------------------------------------
// Issues closed on merge
// ---------------------------------------------------------------------------.

// IssuesClosedInput defines parameters for listing issues that close on merge.
type IssuesClosedInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	toolutil.PaginationInput
}

// IssuesClosedOutput holds the list of issues that would be closed by merging an MR.
//
// The route renders an issue of this instance as API::Entities::IssueBasic, so
// those rows are the basic issue and not the full one: what only the issues API
// adds is not sent here. An external tracker's issue is the other entity the
// route renders, and is listed apart; see [ExternalIssueOutput].
type IssuesClosedOutput struct {
	toolutil.HintableOutput
	Issues         []issues.BasicOutput      `json:"issues"`
	ExternalIssues []ExternalIssueOutput     `json:"external_issues,omitempty"`
	Pagination     toolutil.PaginationOutput `json:"pagination"`
}

// ExternalIssueOutput is an issue of the external tracker a project can use
// instead of GitLab's own (Jira and its peers), as the two merge request
// listings that can return one render it: API::Entities::ExternalIssue, a
// title and an `id` holding the tracker's own identifier as a string. No other
// route renders that entity.
//
// lib/api/merge_requests.rb answers both listings with one array, the
// IssueBasic rows first and these after them. They are published as a list of
// their own because the two entities share nothing but a title: in one list,
// every key the basic issue carries without omitempty would have been
// published on this row too, with the zero value standing for a number, a
// state and flags the tracker never sent. The list is omitted when a page
// carries none.
//
// client-go has no type for the entity. Its Issue.UnmarshalJSON moves a
// string id into ExternalID, which is where [splitReferencedIssues] reads it
// back, so this type mirrors the entity rather than a client-go struct.
type ExternalIssueOutput struct {
	Title string `json:"title"`
	ID    string `json:"id"`
}

// splitReferencedIssues converts a page of the closes-issues or
// related-issues listing into the two entities it holds: the basic issue for
// an issue of this instance, with the keys client-go does not model read off
// the captured answer the way every IssueBasic listing reads them, and the
// tracker's title and identifier for an external one. client-go decodes an
// ExternalIssue row into an Issue with a zero ID and the tracker's identifier
// in ExternalID, which is the only mark telling the two apart after the
// decode.
//
// The whole page is converted before it is split because the captured keys
// are read by position in the array GitLab sent.
func splitReferencedIssues(list []*gl.Issue, captured *gitlabclient.ResponseCapture) (instance []issues.BasicOutput, external []ExternalIssueOutput, err error) {
	basics, err := issues.ToBasicOutputs(list, captured)
	if err != nil {
		return nil, nil, err
	}
	instance = make([]issues.BasicOutput, 0, len(list))
	for i, issue := range list {
		if issue.ExternalID != "" {
			external = append(external, ExternalIssueOutput{Title: issue.Title, ID: issue.ExternalID})
			continue
		}
		instance = append(instance, basics[i])
	}
	return instance, external, nil
}

// IssuesClosed retrieves the list of issues that would be closed when
// the specified merge request is merged.
func IssuesClosed(ctx context.Context, client *gitlabclient.Client, input IssuesClosedInput) (IssuesClosedOutput, error) {
	return listMergeRequestIssues(ctx, mergeRequestItemsListArgs{
		projectID: input.ProjectID, mrIID: input.MRIID, operation: "mrIssuesClosed",
		listOpts:          mrItemListOptions{pagination: input.PaginationInput},
		missingProjectMsg: "mrIssuesClosed: project_id is required",
		notFoundHint:      "verify project_id and merge_request_iid with merge_request.get - only issues referenced via 'Closes #N' in MR description/commits are returned",
	},
		func(projectID string, mrIID int64, lo mrItemListOptions, opts ...gl.RequestOptionFunc) ([]*gl.Issue, *gl.Response, error) {
			listOptions := &gl.GetIssuesClosedOnMergeOptions{}
			lo.applyTo(&listOptions.ListOptions)
			return client.GL().MergeRequests.GetIssuesClosedOnMerge(projectID, mrIID, listOptions, opts...)
		})
}

func listMergeRequestIssues(ctx context.Context, args mergeRequestItemsListArgs, list func(string, int64, mrItemListOptions, ...gl.RequestOptionFunc) ([]*gl.Issue, *gl.Response, error)) (IssuesClosedOutput, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	var external []ExternalIssueOutput
	return listMergeRequestItems(ctx, args, list,
		func(items []*gl.Issue) (instance []issues.BasicOutput, err error) {
			instance, external, err = splitReferencedIssues(items, captured)
			return instance, err
		}, func(out []issues.BasicOutput, pagination toolutil.PaginationOutput) IssuesClosedOutput {
			return IssuesClosedOutput{Issues: out, ExternalIssues: external, Pagination: pagination}
		})
}

// ---------------------------------------------------------------------------
// Cancel auto-merge
// ---------------------------------------------------------------------------.

// opCancelAutoMerge names the auto-merge cancel in its errors.
const opCancelAutoMerge = "mrCancelAutoMerge"

// The release that added cancel_auto_merge (gitlab-org/gitlab!255702, in
// v19.5.0-ee), the first an auto-merge cancel is sent to it on.
const (
	cancelAutoMergeSinceMajor = 19
	cancelAutoMergeSinceMinor = 5
)

// CancelAutoMerge cancels the "merge when pipeline succeeds" (auto-merge)
// setting on a merge request. Returns the updated merge request.
//
// It has two routes, chosen by the instance's release. From 19.5 on it posts to
// cancel_auto_merge, which answers 201 with the merge request, 409 when there
// is nothing to cancel and 403 to a caller who may not cancel it
// ([cancelAutoMergeRoute]). An instance older than that, or one whose release
// is not known because its version endpoint did not answer or refused this
// token, is sent the deprecated cancel_merge_when_pipeline_succeeds, as every
// instance used to be. A 404 from cancel_auto_merge also falls back to that
// route: the release an instance reports does not always match the routes it
// serves, as with a node not yet upgraded or a proxy that does not forward the
// new path. Other failures are not retried.
func CancelAutoMerge(ctx context.Context, client *gitlabclient.Client, input MergeRequestInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("mrCancelAutoMerge: project_id is required")
	}
	if input.MRIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64(opCancelAutoMerge, "merge_request_iid")
	}
	if client.AtLeast(ctx, cancelAutoMergeSinceMajor, cancelAutoMergeSinceMinor) {
		//gitlab:request alternatives: an instance on 19.5 or later is sent cancel_auto_merge in place of the deprecated route below, which it is sent only after cancel_auto_merge answered 404
		return cancelAutoMergeRoute(ctx, client, input)
	}
	//gitlab:request alternatives: an instance older than 19.5, or one whose release is not known, is sent the deprecated route instead of cancel_auto_merge
	return cancelMergeWhenPipelineSucceedsRoute(ctx, client, input)
}

// cancelMergeWhenPipelineSucceedsRoute uses the deprecated route for an older
// or unknown release, or a node that has not received cancel_auto_merge yet.
//
// The deprecated route does not send the merge request back. Its Grape
// annotation names API::Entities::MergeRequest, which is what the API
// documentation and docs/development/gitlab-api-live.json both record, but the
// endpoint ends in AutoMergeService#cancel and renders that service's status
// hash instead, so the body is {"status":"success"} with no merge request in
// it. client-go decodes that into a zero-valued struct and reports no error,
// and this handler used to hand the model an empty object: no IID, no state,
// no title. A cancel that answers nothing is read back the way
// toggleSubscription reads back a 304, with a Get of the merge request the
// caller named.
func cancelMergeWhenPipelineSucceedsRoute(ctx context.Context, client *gitlabclient.Client, input MergeRequestInput) (Output, error) {
	// The capture rides its own context so the fall-back Get below starts from
	// the caller's, with a capture of its own.
	callCtx, captured := gitlabclient.WithResponseCapture(ctx)
	//nolint:staticcheck // SA1019: an instance older than GitLab 19.5 serves only this route, and CancelAutoMerge answers 404 there
	mr, _, err := client.GL().MergeRequests.CancelMergeWhenPipelineSucceeds(string(input.ProjectID), input.MRIID, gl.WithContext(callCtx))
	if err != nil {
		return Output{}, cancelAutoMergeFailure(err, http.StatusMethodNotAllowed, http.StatusNotAcceptable)
	}
	// An instance that answered with its service's status hash rather than the
	// merge request leaves nothing to hand back. Read it instead, so the caller
	// is told the state the cancel left the request in.
	if mr == nil || mr.IID == 0 {
		return Get(ctx, client, GetInput{ProjectID: input.ProjectID, MRIID: input.MRIID})
	}
	return mergeRequestOutput(opCancelAutoMerge, mr, captured)
}

// cancelAutoMergeRoute cancels an auto-merge through cancel_auto_merge, the
// route GitLab 19.5 added, which answers with the merge request, so nothing is
// read back, and converts it with the fields client-go does not model read off
// the captured answer. Only a 404 falls back to the deprecated route, whose
// error is reported if it also fails.
func cancelAutoMergeRoute(ctx context.Context, client *gitlabclient.Client, input MergeRequestInput) (Output, error) {
	callCtx, captured := gitlabclient.WithResponseCapture(ctx)
	mr, _, err := client.GL().MergeRequests.CancelAutoMerge(string(input.ProjectID), input.MRIID, gl.WithContext(callCtx))
	if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
		//gitlab:request optional: the deprecated route is sent only when cancel_auto_merge answered 404, as an older node does during a rolling upgrade
		return cancelMergeWhenPipelineSucceedsRoute(ctx, client, input)
	}
	if err != nil {
		return Output{}, cancelAutoMergeFailure(err, http.StatusConflict)
	}
	return mergeRequestOutput(opCancelAutoMerge, mr, captured)
}

// cancelAutoMergeFailure is the error of a cancel GitLab refused: the
// nothing-to-cancel hint for the statuses the route answers that with, the
// role hint for a refusal of the caller's permission, and the merge request
// hint for a 404. Each route names its own nothing-to-cancel statuses: 409 on
// cancel_auto_merge, and on the deprecated route the 405 and 406 its page
// documents, which it does not answer with (it sends 201 and its error hash),
// and which say nothing about a cancel on the new route. A 405 refusing a
// moved project's old path comes first, on either route, since GitLab gives
// it before it looks at the merge request.
func cancelAutoMergeFailure(err error, nothingToCancel ...int) error {
	if toolutil.IsMovedProjectRefusal(err) {
		return toolutil.WrapErrWithMessage(opCancelAutoMerge, err)
	}
	for _, status := range nothingToCancel {
		if toolutil.IsHTTPStatus(err, status) {
			return toolutil.WrapErrWithHint(opCancelAutoMerge, err, hintNoAutoMergeToCancel)
		}
	}
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(opCancelAutoMerge, err, hintCancelAutoMergeRefused)
	}
	return toolutil.WrapErrWithStatusHint(opCancelAutoMerge, err, http.StatusNotFound, hintVerifyMR)
}

// ---------------------------------------------------------------------------
// Subscribe / Unsubscribe
// ---------------------------------------------------------------------------.

// subscriptionCall is the shape of the two SDK methods that toggle the calling
// user's subscription to a merge request. It is taken as a selector on the
// service rather than as the method itself so that client.GL() is reached only
// after the inputs have been validated, the way every other handler here
// reaches it.
type subscriptionCall func(gl.MergeRequestsServiceInterface) func(any, int64, ...gl.RequestOptionFunc) (*gl.MergeRequest, *gl.Response, error)

// toggleSubscription is the body Subscribe and Unsubscribe share, which is all
// of it but the operation name and the method called.
func toggleSubscription(ctx context.Context, client *gitlabclient.Client, input MergeRequestInput, op string, pick subscriptionCall) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, fmt.Errorf("%s: project_id is required", op)
	}
	if input.MRIID <= 0 {
		return Output{}, toolutil.ErrRequiredInt64(op, "merge_request_iid")
	}
	// The capture rides its own context so the fall-back Get below starts from
	// the caller's, with a capture of its own.
	callCtx, captured := gitlabclient.WithResponseCapture(ctx)
	mr, _, err := pick(client.GL().MergeRequests)(string(input.ProjectID), input.MRIID, gl.WithContext(callCtx))
	if err != nil {
		// GitLab returns 304 Not Modified with an empty body when the merge
		// request is already in the requested state, which reaches the decoder
		// as EOF. The merge request itself is what the caller asked for.
		if errors.Is(err, io.EOF) || toolutil.IsHTTPStatus(err, http.StatusNotModified) {
			return Get(ctx, client, GetInput{ProjectID: input.ProjectID, MRIID: input.MRIID})
		}
		return Output{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, hintVerifyMR)
	}
	return mergeRequestOutput(op, mr, captured)
}

// Subscribe subscribes the authenticated user to the given merge request
// to receive notifications. Returns the updated merge request.
func Subscribe(ctx context.Context, client *gitlabclient.Client, input MergeRequestInput) (Output, error) {
	return toggleSubscription(ctx, client, input, "mrSubscribe",
		func(s gl.MergeRequestsServiceInterface) func(any, int64, ...gl.RequestOptionFunc) (*gl.MergeRequest, *gl.Response, error) {
			return s.SubscribeToMergeRequest
		})
}

// Unsubscribe unsubscribes the authenticated user from the given merge request.
// Returns the updated merge request.
func Unsubscribe(ctx context.Context, client *gitlabclient.Client, input MergeRequestInput) (Output, error) {
	return toggleSubscription(ctx, client, input, "mrUnsubscribe",
		func(s gl.MergeRequestsServiceInterface) func(any, int64, ...gl.RequestOptionFunc) (*gl.MergeRequest, *gl.Response, error) {
			return s.UnsubscribeFromMergeRequest
		})
}

// ---------------------------------------------------------------------------
// Time Tracking
// ---------------------------------------------------------------------------.

// TimeStatsOutput is the standalone return type for the five time-tracking
// handlers (SetTimeEstimate, ResetTimeEstimate, AddSpentTime, ResetSpentTime,
// GetTimeStats). It embeds both HintableOutput (adds next_steps at the top
// level) and toolutil.TimeStatsOutput (the pure four-field sub-object). JSON
// serialization flattens both embeds, producing:
//
//	{ "next_steps": [...], "human_time_estimate": "3h", ... }
//
// The nested Output.TimeStats field uses *toolutil.TimeStatsOutput (pure, no
// next_steps) to avoid schema noise inside a compound response.
type TimeStatsOutput struct {
	toolutil.HintableOutput
	toolutil.TimeStatsOutput
}

// timeStatsToOutput converts the GitLab API response to the standalone
// TimeStatsOutput used by the five time-tracking handlers.
func timeStatsToOutput(ts *gl.TimeStats) TimeStatsOutput {
	if ts == nil {
		return TimeStatsOutput{}
	}
	return TimeStatsOutput{
		HumanTimeEstimate:   ts.HumanTimeEstimate,
		HumanTotalTimeSpent: ts.HumanTotalTimeSpent,
		TimeEstimate:        ts.TimeEstimate,
		TotalTimeSpent:      ts.TotalTimeSpent,
	}
}

// SetTimeEstimateInput defines parameters for setting a time estimate on an MR.
type SetTimeEstimateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	Duration  string               `json:"duration"   jsonschema:"Human-readable duration (e.g. 3h30m, 1w2d),required"`
}

// SetTimeEstimate sets the time estimate for a merge request.
func SetTimeEstimate(ctx context.Context, client *gitlabclient.Client, input SetTimeEstimateInput) (TimeStatsOutput, error) {
	if err := ctx.Err(); err != nil {
		return TimeStatsOutput{}, err
	}
	if input.ProjectID == "" {
		return TimeStatsOutput{}, errors.New("mrSetTimeEstimate: project_id is required")
	}
	if input.MRIID <= 0 {
		return TimeStatsOutput{}, toolutil.ErrRequiredInt64("mrSetTimeEstimate", "merge_request_iid")
	}
	if input.Duration == "" {
		return TimeStatsOutput{}, errors.New("mrSetTimeEstimate: duration is required")
	}
	ts, _, err := client.GL().MergeRequests.SetTimeEstimate(string(input.ProjectID), input.MRIID,
		&gl.SetTimeEstimateOptions{Duration: new(input.Duration)}, gl.WithContext(ctx))
	if err != nil {
		return TimeStatsOutput{}, toolutil.WrapErrWithStatusHint("mrSetTimeEstimate", err, http.StatusBadRequest,
			"duration must be a GitLab time-tracking string like '3h30m', '1d', or '2w' (units: M=mo, w=wk, d=day, h=hr, m=min)")
	}
	return timeStatsToOutput(ts), nil
}

// ResetTimeEstimate resets the time estimate for a merge request.
func ResetTimeEstimate(ctx context.Context, client *gitlabclient.Client, input MergeRequestInput) (TimeStatsOutput, error) {
	if err := ctx.Err(); err != nil {
		return TimeStatsOutput{}, err
	}
	if input.ProjectID == "" {
		return TimeStatsOutput{}, errors.New("mrResetTimeEstimate: project_id is required")
	}
	if input.MRIID <= 0 {
		return TimeStatsOutput{}, toolutil.ErrRequiredInt64("mrResetTimeEstimate", "merge_request_iid")
	}
	ts, _, err := client.GL().MergeRequests.ResetTimeEstimate(string(input.ProjectID), input.MRIID, gl.WithContext(ctx))
	if err != nil {
		return TimeStatsOutput{}, toolutil.WrapErrWithStatusHint("mrResetTimeEstimate", err, http.StatusNotFound,
			hintVerifyMR)
	}
	return timeStatsToOutput(ts), nil
}

// AddSpentTimeInput defines parameters for adding spent time to an MR.
type AddSpentTimeInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	Duration  string               `json:"duration"   jsonschema:"Human-readable duration (e.g. 1h, 30m, 1w2d),required"`
	Summary   string               `json:"summary,omitempty" jsonschema:"Optional summary of work done"`
}

// AddSpentTime adds spent time for a merge request.
func AddSpentTime(ctx context.Context, client *gitlabclient.Client, input AddSpentTimeInput) (TimeStatsOutput, error) {
	if err := ctx.Err(); err != nil {
		return TimeStatsOutput{}, err
	}
	if input.ProjectID == "" {
		return TimeStatsOutput{}, errors.New("mrAddSpentTime: project_id is required")
	}
	if input.MRIID <= 0 {
		return TimeStatsOutput{}, toolutil.ErrRequiredInt64("mrAddSpentTime", "merge_request_iid")
	}
	if input.Duration == "" {
		return TimeStatsOutput{}, errors.New("mrAddSpentTime: duration is required")
	}
	opts := &gl.AddSpentTimeOptions{Duration: new(input.Duration)}
	if input.Summary != "" {
		opts.Summary = new(input.Summary)
	}
	ts, _, err := client.GL().MergeRequests.AddSpentTime(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx))
	if err != nil {
		return TimeStatsOutput{}, toolutil.WrapErrWithStatusHint("mrAddSpentTime", err, http.StatusBadRequest,
			"duration must be a GitLab time-tracking string like '3h30m'; use a leading '-' to subtract logged time (e.g. '-1h')")
	}
	return timeStatsToOutput(ts), nil
}

// ResetSpentTime resets the total spent time for a merge request.
func ResetSpentTime(ctx context.Context, client *gitlabclient.Client, input MergeRequestInput) (TimeStatsOutput, error) {
	if err := ctx.Err(); err != nil {
		return TimeStatsOutput{}, err
	}
	if input.ProjectID == "" {
		return TimeStatsOutput{}, errors.New("mrResetSpentTime: project_id is required")
	}
	if input.MRIID <= 0 {
		return TimeStatsOutput{}, toolutil.ErrRequiredInt64("mrResetSpentTime", "merge_request_iid")
	}
	ts, _, err := client.GL().MergeRequests.ResetSpentTime(string(input.ProjectID), input.MRIID, gl.WithContext(ctx))
	if err != nil {
		return TimeStatsOutput{}, toolutil.WrapErrWithStatusHint("mrResetSpentTime", err, http.StatusNotFound,
			hintVerifyMR)
	}
	return timeStatsToOutput(ts), nil
}

// GetTimeStats retrieves total time tracking statistics for a merge request.
func GetTimeStats(ctx context.Context, client *gitlabclient.Client, input MergeRequestInput) (TimeStatsOutput, error) {
	if err := ctx.Err(); err != nil {
		return TimeStatsOutput{}, err
	}
	if input.ProjectID == "" {
		return TimeStatsOutput{}, errors.New("mrGetTimeStats: project_id is required")
	}
	if input.MRIID <= 0 {
		return TimeStatsOutput{}, toolutil.ErrRequiredInt64("mrGetTimeStats", "merge_request_iid")
	}
	ts, _, err := client.GL().MergeRequests.GetTimeSpent(string(input.ProjectID), input.MRIID, gl.WithContext(ctx))
	if err != nil {
		return TimeStatsOutput{}, toolutil.WrapErrWithStatusHint("mrGetTimeStats", err, http.StatusNotFound,
			hintVerifyMR)
	}
	return timeStatsToOutput(ts), nil
}

// ---------------------------------------------------------------------------
// Related Issues
// ---------------------------------------------------------------------------.

// RelatedIssuesInput defines parameters for listing issues related to an MR.
type RelatedIssuesInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	toolutil.PaginationInput
}

// RelatedIssuesOutput holds the list of issues related to a merge request.
//
// The route renders an issue of this instance as API::Entities::IssueBasic, so
// those rows are the basic issue and not the full one: what only the issues API
// adds is not sent here. An external tracker's issue is the other entity the
// route renders, and is listed apart; see [ExternalIssueOutput].
type RelatedIssuesOutput struct {
	toolutil.HintableOutput
	Issues         []issues.BasicOutput      `json:"issues"`
	ExternalIssues []ExternalIssueOutput     `json:"external_issues,omitempty"`
	Pagination     toolutil.PaginationOutput `json:"pagination"`
}

// RelatedIssues retrieves the list of issues related to a merge request.
func RelatedIssues(ctx context.Context, client *gitlabclient.Client, input RelatedIssuesInput) (RelatedIssuesOutput, error) {
	return listMergeRequestRelatedIssues(ctx, mergeRequestItemsListArgs{
		projectID: input.ProjectID, mrIID: input.MRIID, operation: "mrRelatedIssues",
		listOpts:          mrItemListOptions{pagination: input.PaginationInput},
		missingProjectMsg: "mrRelatedIssues: project_id is required. Use project.list to find the ID first, then pass it as project_id",
		notFoundHint:      "verify project_id and merge_request_iid with merge_request.get - only issues referenced in MR description/commits/notes are returned",
	},
		func(projectID string, mrIID int64, lo mrItemListOptions, opts ...gl.RequestOptionFunc) ([]*gl.Issue, *gl.Response, error) {
			listOptions := &gl.ListRelatedIssuesOptions{}
			lo.applyTo(&listOptions.ListOptions)
			return client.GL().MergeRequests.ListRelatedIssues(projectID, mrIID, listOptions, opts...)
		})
}

func listMergeRequestRelatedIssues(ctx context.Context, args mergeRequestItemsListArgs, list func(string, int64, mrItemListOptions, ...gl.RequestOptionFunc) ([]*gl.Issue, *gl.Response, error)) (RelatedIssuesOutput, error) {
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	var external []ExternalIssueOutput
	return listMergeRequestItems(ctx, args, list,
		func(items []*gl.Issue) (instance []issues.BasicOutput, err error) {
			instance, external, err = splitReferencedIssues(items, captured)
			return instance, err
		}, func(out []issues.BasicOutput, pagination toolutil.PaginationOutput) RelatedIssuesOutput {
			return RelatedIssuesOutput{Issues: out, ExternalIssues: external, Pagination: pagination}
		})
}

// ---------------------------------------------------------------------------
// Create To-Do for MR
// ---------------------------------------------------------------------------.

// CreateTodoInput defines parameters for creating a to-do item on a merge request.
type CreateTodoInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
}

// CreateTodoOutput holds the created to-do item details.
//
// POST /projects/:id/merge_requests/:merge_request_iid/todo presents
// lib/api/entities/todo.rb. The to-do carries its own keys, its author and the
// instant it last changed; the merge request it points at is the one the
// caller named, kept here as its title and URL, and so is its project, kept as
// its name, so both are left to merge_request.get and project.get rather than
// repeated on a confirmation. A to-do raised on a project's merge request
// belongs to no group, so the entity's group is never sent on this route.
type CreateTodoOutput struct {
	toolutil.HintableOutput
	ID          int64                     `json:"id"`
	ActionName  string                    `json:"action_name"`
	TargetType  string                    `json:"target_type"`
	TargetTitle string                    `json:"target_title"`
	TargetURL   string                    `json:"target_url"`
	Author      *toolutil.UserBasicOutput `json:"author,omitempty"`
	Body        string                    `json:"body,omitempty"`
	State       string                    `json:"state"`
	ProjectName string                    `json:"project_name,omitempty"`
	CreatedAt   string                    `json:"created_at,omitempty"`
	UpdatedAt   string                    `json:"updated_at,omitempty"`
}

// CreateTodo creates a to-do item on the specified merge request for the
// authenticated user. Returns the created to-do item details.
func CreateTodo(ctx context.Context, client *gitlabclient.Client, input CreateTodoInput) (CreateTodoOutput, error) {
	if err := ctx.Err(); err != nil {
		return CreateTodoOutput{}, err
	}
	if input.ProjectID == "" {
		return CreateTodoOutput{}, errors.New("mrCreateTodo: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return CreateTodoOutput{}, toolutil.ErrRequiredInt64("mrCreateTodo", "merge_request_iid")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	todo, resp, err := client.GL().MergeRequests.CreateTodo(string(input.ProjectID), input.MRIID, gl.WithContext(ctx))
	if err != nil {
		if resp != nil && resp.Response != nil && resp.StatusCode == http.StatusNotModified {
			err = &gl.ErrorResponse{Response: resp.Response, Message: "a pending todo for this MR already exists"}
			return CreateTodoOutput{}, toolutil.WrapErrWithHint("mrCreateTodo", err,
				"a pending todo for this MR already exists for the authenticated user. Use user.todo_list to inspect it")
		}
		return CreateTodoOutput{}, toolutil.WrapErrWithStatusHint("mrCreateTodo", err, http.StatusNotFound,
			hintVerifyMR)
	}
	extra, err := toolutil.CapturedTodo(captured)
	if err != nil {
		return CreateTodoOutput{}, toolutil.WrapErr("mrCreateTodo", err)
	}
	out := CreateTodoOutput{
		ID:         todo.ID,
		ActionName: string(todo.ActionName),
		TargetType: string(todo.TargetType),
		TargetURL:  todo.TargetURL,
		Author:     toolutil.UserBasicFrom(todo.Author, extra.Author),
		Body:       todo.Body,
		State:      todo.State,
		CreatedAt:  toolutil.RFC3339Ptr(todo.CreatedAt),
		UpdatedAt:  toolutil.RFC3339Ptr(todo.UpdatedAt),
	}
	if todo.Target != nil {
		out.TargetTitle = todo.Target.Title
	}
	if todo.Project != nil {
		out.ProjectName = todo.Project.Name
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Merge Request Dependencies
// ---------------------------------------------------------------------------.

// DependencyInput defines parameters for creating a merge request dependency.
// The blocking merge request is named exactly once, by its global ID or by its
// IID, and the IID may name a merge request of another project
// (ee/lib/api/merge_request_dependencies.rb).
type DependencyInput struct {
	ProjectID               toolutil.StringOrInt `json:"project_id"                           jsonschema:"Project ID or URL-encoded path,required"`
	MRIID                   int64                `json:"merge_request_iid"                    jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	BlockingMergeRequestID  int64                `json:"blocking_merge_request_id,omitempty"  jsonschema:"Global ID of the merge request that blocks this one. Pass it or blocking_merge_request_iid, not both"`
	BlockingMergeRequestIID int64                `json:"blocking_merge_request_iid,omitempty" jsonschema:"IID of the merge request that blocks this one, in this project or in blocking_project_id. Pass it or blocking_merge_request_id, not both"`
	BlockingProjectID       toolutil.StringOrInt `json:"blocking_project_id,omitempty"        jsonschema:"ID or full path (group/project) of the project the blocking merge request named by blocking_merge_request_iid belongs to. Defaults to this project"`
}

// DependencyOutput mirrors gl.MergeRequestDependency. The blocking merge
// request is surfaced as a full nested object on the canonical
// blocking_merge_request key rather than flattened scalars.
type DependencyOutput struct {
	toolutil.HintableOutput
	ID                   int64                       `json:"id"`
	BlockingMergeRequest *BlockingMergeRequestOutput `json:"blocking_merge_request,omitempty"`
	// BlockedMergeRequest is the other end of the dependency, which
	// lib/api/entities/merge_request_dependency.rb renders with the same
	// MergeRequestBasic and client-go's MergeRequestDependency does not model
	// at all (ADR-0021). GitLab sends it to a caller allowed to read that merge
	// request, which is why it is omitempty rather than always present.
	BlockedMergeRequest *BlockingMergeRequestOutput `json:"blocked_merge_request,omitempty"`
	ProjectID           int64                       `json:"project_id"`
}

// dependencyExtra is what the dependency entity sends that the SDK's struct
// leaves behind: the blocked merge request, and the fork collaboration keys
// of both ends.
type dependencyExtra struct {
	BlockingMergeRequest forkCollaborationExtra    `json:"blocking_merge_request"`
	BlockedMergeRequest  *blockedMergeRequestExtra `json:"blocked_merge_request"`
}

// blockedMergeRequestExtra is the blocked end of a dependency: the
// MergeRequestBasic gl.BlockingMergeRequest decodes, and the fork keys it
// does not.
type blockedMergeRequestExtra struct {
	gl.BlockingMergeRequest
	forkCollaborationExtra
}

// forkCollaborationExtra is the pair of keys MergeRequestBasic sends only for
// a merge request from a fork, which gl.BlockingMergeRequest does not model.
type forkCollaborationExtra struct {
	AllowCollaboration    *bool `json:"allow_collaboration"`
	AllowMaintainerToPush *bool `json:"allow_maintainer_to_push"`
}

// withForkCollaboration sets the fork keys of extra on mr.
func withForkCollaboration(mr *BlockingMergeRequestOutput, extra forkCollaborationExtra) *BlockingMergeRequestOutput {
	mr.AllowCollaboration = extra.AllowCollaboration
	mr.AllowMaintainerToPush = extra.AllowMaintainerToPush
	return mr
}

// capturedDependencies reads one extra per dependency off a captured list
// answer, holding the count to what the SDK decoded so a capture that fell out
// of step with the decode cannot pair an extra with the wrong dependency. It
// mirrors the readers in internal/toolutil, which the shape is too local to
// join.
func capturedDependencies(capture *gitlabclient.ResponseCapture, decoded int) ([]dependencyExtra, error) {
	var extras []dependencyExtra
	if err := capture.Decode(&extras); err != nil {
		return nil, err
	}
	if len(extras) != decoded {
		return nil, fmt.Errorf("the captured answer holds %d dependencies and the SDK decoded %d", len(extras), decoded)
	}
	return extras, nil
}

// DependenciesOutput holds one page of a merge request's dependencies and the
// pagination GitLab sent with it.
type DependenciesOutput struct {
	toolutil.HintableOutput
	Dependencies []DependencyOutput        `json:"dependencies"`
	Pagination   toolutil.PaginationOutput `json:"pagination"`
}

// dependencyToOutput converts the GitLab API response to the tool output
// format, taking the blocked merge request from what the capture read beside
// the SDK's decode.
func dependencyToOutput(d *gl.MergeRequestDependency, extra dependencyExtra) DependencyOutput {
	out := DependencyOutput{
		ID:                   d.ID,
		ProjectID:            d.ProjectID,
		BlockingMergeRequest: withForkCollaboration(blockingMergeRequestOutput(d.BlockingMergeRequest), extra.BlockingMergeRequest),
	}
	if blocked := extra.BlockedMergeRequest; blocked != nil {
		out.BlockedMergeRequest = withForkCollaboration(blockingMergeRequestOutput(blocked.BlockingMergeRequest), blocked.forkCollaborationExtra)
	}
	return out
}

// CreateDependency creates a new dependency (blocker) on a merge request.
func CreateDependency(ctx context.Context, client *gitlabclient.Client, input DependencyInput) (DependencyOutput, error) {
	if err := ctx.Err(); err != nil {
		return DependencyOutput{}, err
	}
	if input.ProjectID == "" {
		return DependencyOutput{}, errors.New("mrCreateDependency: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return DependencyOutput{}, toolutil.ErrRequiredInt64("mrCreateDependency", "merge_request_iid")
	}
	opts, err := dependencyOptions(input)
	if err != nil {
		return DependencyOutput{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	dep, _, err := client.GL().MergeRequests.CreateMergeRequestDependency(string(input.ProjectID), input.MRIID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return DependencyOutput{}, toolutil.WrapErrWithHint("mrCreateDependency", err,
				"MR dependencies require GitLab Premium or Ultimate; on Free tier the endpoint returns 403")
		}
		if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return DependencyOutput{}, toolutil.WrapErrWithHint("mrCreateDependency", err,
				"dependency would create a cycle, the blocking MR does not exist, or this dependency already exists. Use merge_request.dependencies_list to inspect current dependencies")
		}
		return DependencyOutput{}, toolutil.WrapErrWithStatusHint("mrCreateDependency", err, http.StatusNotFound,
			"verify project_id and merge_request_iid with merge_request.get; blocking_merge_request_id is a global database ID, not an IID, and an IID goes in blocking_merge_request_iid")
	}
	var extra dependencyExtra
	if decodeErr := captured.Decode(&extra); decodeErr != nil {
		return DependencyOutput{}, toolutil.WrapErr("mrCreateDependency", decodeErr)
	}
	out := dependencyToOutput(dep, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// dependencyOptions builds the create options from the one way the caller
// named the blocking merge request, refusing what
// ee/lib/api/merge_request_dependencies.rb would answer 400 for: neither or
// both of the ID and the IID. A project beside the ID is refused too: GitLab
// reads blocking_project_id only to resolve an IID, so it would be ignored.
func dependencyOptions(input DependencyInput) (gl.CreateMergeRequestDependencyOptions, error) {
	if input.BlockingMergeRequestIID > 0 {
		if input.BlockingMergeRequestID > 0 {
			return gl.CreateMergeRequestDependencyOptions{}, errors.New("mrCreateDependency: blocking_merge_request_id and blocking_merge_request_iid are mutually exclusive, so pass one of them")
		}
		opts := gl.CreateMergeRequestDependencyOptions{BlockingMergeRequestIID: new(input.BlockingMergeRequestIID)}
		if input.BlockingProjectID != "" {
			opts.BlockingProjectID = string(input.BlockingProjectID)
		}
		return opts, nil
	}
	if input.BlockingMergeRequestID <= 0 {
		return gl.CreateMergeRequestDependencyOptions{}, errors.New("mrCreateDependency: one of blocking_merge_request_id and blocking_merge_request_iid is required: the global ID from merge_request.get, or the IID with blocking_project_id when the blocking merge request is in another project")
	}
	if input.BlockingProjectID != "" {
		return gl.CreateMergeRequestDependencyOptions{}, errors.New("mrCreateDependency: blocking_project_id is read only beside blocking_merge_request_iid, so pass the IID with it or leave the project out")
	}
	return gl.CreateMergeRequestDependencyOptions{BlockingMergeRequestID: new(input.BlockingMergeRequestID)}, nil
}

// DeleteDependencyInput defines parameters for deleting a merge request dependency.
//
// The route is DELETE .../blocks/:block_id, and GitLab documents block_id as
// "the ID of the merge request dependency": the id field of a
// dependencies_list entry, not the blocking merge request's own id. The
// parameter keeps the name client-go gives it, so the description is what
// tells a model which of the two ids to send.
type DeleteDependencyInput struct {
	ProjectID              toolutil.StringOrInt `json:"project_id"                jsonschema:"Project ID or URL-encoded path,required"`
	MRIID                  int64                `json:"merge_request_iid"                    jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	BlockingMergeRequestID int64                `json:"blocking_merge_request_id" jsonschema:"ID of the dependency to remove: the id of a dependencies_list entry, not the blocking merge request's own id,required"`
}

// DeleteDependency removes a dependency (blocker) from a merge request.
func DeleteDependency(ctx context.Context, client *gitlabclient.Client, input DeleteDependencyInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("mrDeleteDependency: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return toolutil.ErrRequiredInt64("mrDeleteDependency", "merge_request_iid")
	}
	if input.BlockingMergeRequestID <= 0 {
		return toolutil.ErrRequiredInt64("mrDeleteDependency", "blocking_merge_request_id")
	}
	_, err := client.GL().MergeRequests.DeleteMergeRequestDependency(string(input.ProjectID), input.MRIID, input.BlockingMergeRequestID, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return toolutil.WrapErrWithHint("mrDeleteDependency", err,
				"MR dependencies require GitLab Premium or Ultimate")
		}
		return toolutil.WrapErrWithStatusHint("mrDeleteDependency", err, http.StatusNotFound,
			"dependency not currently active. Use merge_request.dependencies_list to inspect existing dependencies")
	}
	return nil
}

// GetDependenciesInput defines parameters for listing merge request
// dependencies, and the page of them to list. client-go's
// GetMergeRequestDependencies takes no options struct, so the page travels as
// a request option.
type GetDependenciesInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	MRIID     int64                `json:"merge_request_iid"     jsonschema:"Merge request IID (project-scoped, not 'merge_request_id'),required"`
	toolutil.PaginationInput
}

// GetDependencies retrieves one page of the dependencies (blockers) of a
// merge request.
func GetDependencies(ctx context.Context, client *gitlabclient.Client, input GetDependenciesInput) (DependenciesOutput, error) {
	if err := ctx.Err(); err != nil {
		return DependenciesOutput{}, err
	}
	if input.ProjectID == "" {
		return DependenciesOutput{}, errors.New("mrGetDependencies: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if input.MRIID <= 0 {
		return DependenciesOutput{}, toolutil.ErrRequiredInt64("mrGetDependencies", "merge_request_iid")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	deps, resp, err := client.GL().MergeRequests.GetMergeRequestDependencies(string(input.ProjectID), input.MRIID, gl.WithContext(ctx), toolutil.PaginationRequestOption(input.PaginationInput))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return DependenciesOutput{}, toolutil.WrapErrWithHint("mrGetDependencies", err,
				"MR dependencies require GitLab Premium or Ultimate")
		}
		return DependenciesOutput{}, toolutil.WrapErrWithStatusHint("mrGetDependencies", err, http.StatusNotFound,
			hintVerifyMR)
	}
	extras, err := capturedDependencies(captured, len(deps))
	if err != nil {
		return DependenciesOutput{}, toolutil.WrapErr("mrGetDependencies", err)
	}
	out := make([]DependencyOutput, len(deps))
	for i := range deps {
		out[i] = dependencyToOutput(&deps[i], extras[i])
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return DependenciesOutput{Dependencies: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// mergeStatusHints maps GitLab detailed_merge_status values to human-readable
// explanations with actionable next steps for the LLM.
var mergeStatusHints = map[string]string{ // #nosec G101 -- not credentials, these are GitLab merge status values
	"blocked_status":           "merge is blocked by another merge request that must be merged first",
	"broken_status":            "the source branch is broken (e.g. failed to compile). Fix the branch and push again",
	"checking":                 "GitLab is still checking mergeability. Wait a moment and retry",
	"ci_must_pass":             "a CI/CD pipeline must succeed before merge. Use auto_merge=true to merge automatically when the pipeline passes, or wait for the pipeline to finish",
	"ci_still_running":         "CI/CD pipeline is still running. Use auto_merge=true to merge automatically when the pipeline passes, or wait for completion",
	"conflict":                 "there are merge conflicts with the target branch. Rebase or resolve conflicts before merging (use merge_request.rebase)",
	"discussions_not_resolved": "all threads/discussions must be resolved before merge. Resolve pending discussions first",
	"draft_status":             "the merge request is a draft. Mark it as ready (remove draft status) before merging",
	"external_status_checks":   "external status checks must pass before merge. Wait for all external checks to complete",
	"jira_association_missing": "the title or description must reference a Jira issue. Add a Jira issue key to the title or description",
	"need_rebase":              "the source branch needs to be rebased onto the target branch (use merge_request.rebase)",
	"not_approved":             "the merge request has not received the required approvals. Request reviewers to approve it first",
	"not_open":                 "the merge request is not open (it may be closed or already merged). Only open MRs can be merged",
	"policies_denied":          "merge policies deny this merge request. Check project merge policies",
	"requested_changes":        "reviewers have requested changes. Address the requested changes and get re-approval",
	"unchecked":                "GitLab has not yet checked mergeability. Wait a moment and retry",
}

// diagnoseMergeBlocker builds a rich error message when a merge request cannot
// be merged (HTTP 405). It inspects the pre-fetched MR state to identify the
// exact blocker and suggests actionable next steps.
func diagnoseMergeBlocker(mrIID int64, mr *gl.MergeRequest, originalErr error) error {
	const op = "mrMerge"

	if mr == nil {
		return toolutil.WrapErrWithMessage(op, originalErr)
	}

	var reasons []string

	// A status the table has no hint for, "mergeable" among them, contributes
	// nothing: the field-level checks below say what they can about it.
	if hint, ok := mergeStatusHints[mr.DetailedMergeStatus]; ok {
		reasons = append(reasons, hint)
	}

	// Supplement with field-level checks for cases where DetailedMergeStatus
	// may not be granular enough or is "unchecked"/"checking".
	if mr.Draft && !containsReason(reasons, "draft") {
		reasons = append(reasons, "the merge request is a draft")
	}
	if mr.HasConflicts && !containsReason(reasons, "conflict") {
		reasons = append(reasons, "there are merge conflicts")
	}
	if !mr.BlockingDiscussionsResolved && !containsReason(reasons, "discussion") {
		reasons = append(reasons, "unresolved blocking discussions")
	}
	if mr.State != "opened" && !containsReason(reasons, "not open") {
		reasons = append(reasons, fmt.Sprintf("merge request state is %q (must be opened)", mr.State))
	}
	if mr.MergeError != "" {
		reasons = append(reasons, "GitLab merge error: "+mr.MergeError)
	}

	if len(reasons) == 0 {
		return toolutil.WrapErrWithMessage(op, originalErr)
	}

	return fmt.Errorf("%s: merge request !%d cannot be merged (%s): %w",
		op, mrIID, strings.Join(reasons, "; "), originalErr)
}

// containsReason checks if any accumulated reason already mentions a keyword.
func containsReason(reasons []string, keyword string) bool {
	for _, r := range reasons {
		if strings.Contains(r, keyword) {
			return true
		}
	}
	return false
}
