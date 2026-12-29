// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package milestones

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ListInput defines parameters for listing milestones in a GitLab project.
type ListInput struct {
	ProjectID               toolutil.StringOrInt `json:"project_id"                         jsonschema:"Project ID or URL-encoded path,required"`
	State                   string               `json:"state,omitempty"                    jsonschema:"Filter by state: active, closed or all, the default"`
	Title                   string               `json:"title,omitempty"                    jsonschema:"Filter by exact milestone title"`
	Search                  string               `json:"search,omitempty"                   jsonschema:"Search milestones by title or description"`
	SearchTitle             string               `json:"search_title,omitempty"             jsonschema:"Search milestones by title only"`
	UpdatedBefore           string               `json:"updated_before,omitempty"           jsonschema:"Return milestones updated at or before this ISO 8601 time, such as 2026-02-01T18:00:00Z. A plain date is read as midnight UTC"`
	UpdatedAfter            string               `json:"updated_after,omitempty"            jsonschema:"Return milestones updated at or after this ISO 8601 time, such as 2026-01-01T08:30:00Z. A plain date is read as midnight UTC"`
	ContainingDate          string               `json:"containing_date,omitempty"          jsonschema:"Return milestones containing this date (YYYY-MM-DD)"`
	StartDate               string               `json:"start_date,omitempty"               jsonschema:"Return milestones due on or after this date (YYYY-MM-DD) or with no due date. GitLab reads it only together with end_date"`
	EndDate                 string               `json:"end_date,omitempty"                 jsonschema:"Return milestones that start on or before this date (YYYY-MM-DD) or have no start date. GitLab reads it only together with start_date"`
	IncludeAncestors        bool                 `json:"include_ancestors,omitempty"        jsonschema:"Include milestones from parent groups"`
	IncludeParentMilestones bool                 `json:"include_parent_milestones,omitempty" jsonschema:"Deprecated (GitLab 16.7+): use include_ancestors instead. Include milestones from parent groups"`
	IIDs                    []int64              `json:"iids,omitempty"                     jsonschema:"Filter by milestone IIDs"`
	Sort                    string               `json:"sort,omitempty"                     jsonschema:"Order of the milestones, a field and a direction in one value: due_date_asc (GitLab's default), due_date_desc, start_date_asc, start_date_desc, name_asc, name_desc, created_asc, created_desc, updated_asc or updated_desc"`
	toolutil.PaginationInput
}

// Output represents a single project milestone.
type Output struct {
	toolutil.HintableOutput
	ID          int64  `json:"id"`
	IID         int64  `json:"iid"`
	ProjectID   int64  `json:"project_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	State       string `json:"state"`
	StartDate   string `json:"start_date"`
	DueDate     string `json:"due_date"`
	WebURL      string `json:"web_url"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
	Expired     bool   `json:"expired"`
	GroupID     int64  `json:"group_id,omitempty"`
}

// ListOutput holds a paginated list of milestones.
type ListOutput struct {
	toolutil.HintableOutput
	Milestones []Output                  `json:"milestones"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// List retrieves a paginated list of project milestones via the
// GitLab Milestones API (GET /projects/:id/milestones). Supports
// filtering by state, exact title, free-text search, ancestor
// inclusion, and explicit IID list.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, errors.New("milestoneList: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}

	opts := &gl.ListMilestonesOptions{}
	if input.State != "" {
		opts.State = new(input.State)
	}
	if input.Title != "" {
		opts.Title = new(input.Title)
	}
	if input.Search != "" {
		opts.Search = new(input.Search)
	}
	if input.IncludeAncestors {
		opts.IncludeAncestors = new(true)
	}
	if input.IncludeParentMilestones {
		//nolint:staticcheck // 1:1 SDK field coverage: deprecated in GitLab 16.7 in favor of include_ancestors.
		opts.IncludeParentMilestones = new(true)
	}
	// No emptiness guard: the query encoder leaves an empty slice out of the
	// request whatever pointer holds it, so a guard would decide nothing.
	opts.IIDs = &input.IIDs
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	if input.Sort != "" {
		opts.Sort = input.Sort
	}
	requestOptions := []gl.RequestOptionFunc{gl.WithContext(ctx)}
	filters, err := listFiltersUnmodeled(input)
	if err != nil {
		return ListOutput{}, err
	}
	if filters != nil {
		requestOptions = append(requestOptions, filters)
	}

	milestones, resp, err := client.GL().Milestones.ListMilestones(string(input.ProjectID), opts, requestOptions...)
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("milestoneList", err, http.StatusNotFound,
			"verify project_id with project.get")
	}

	out := make([]Output, len(milestones))
	for i, m := range milestones {
		out[i] = ToOutput(m)
	}
	return ListOutput{Milestones: out, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// listFiltersUnmodeled writes the six filters lib/api/milestone_responses.rb
// declares in list_params on the list of a project's milestones that
// client-go's ListMilestonesOptions does not model, as a request option that
// adds them to the query the struct encodes. The two update bounds go as the
// instants given and the other three as days, which is what GitLab compares.
// It refuses a time or a date that does not parse before any request, and
// returns nil when the caller named none.
func listFiltersUnmodeled(input ListInput) (gl.RequestOptionFunc, error) {
	query := url.Values{}
	bounds := []struct{ field, value string }{
		{"updated_before", input.UpdatedBefore},
		{"updated_after", input.UpdatedAfter},
	}
	for _, bound := range bounds {
		at, err := toolutil.ParseTimeField(bound.field, bound.value)
		if err != nil {
			return nil, fmt.Errorf("milestoneList: %w", err)
		}
		if at != nil {
			query.Set(bound.field, at.Format(time.RFC3339Nano))
		}
	}
	dates := []struct{ field, value string }{
		{"containing_date", input.ContainingDate},
		{"start_date", input.StartDate},
		{"end_date", input.EndDate},
	}
	for _, date := range dates {
		parsed, err := toolutil.ParseDateField(date.field, date.value)
		if err != nil {
			return nil, fmt.Errorf("milestoneList: %w", err)
		}
		if parsed != nil {
			query.Set(date.field, parsed.String())
		}
	}
	if input.SearchTitle != "" {
		query.Set("search_title", input.SearchTitle)
	}
	if len(query) == 0 {
		return nil, nil //nolint:nilnil // no filter named is no option to add, which the caller leaves out
	}
	return func(req *retryablehttp.Request) error {
		merged := req.URL.Query()
		maps.Copy(merged, query)
		req.URL.RawQuery = merged.Encode()
		return nil
	}, nil
}

// ToOutput converts a GitLab API [gl.Milestone] into the package's
// [Output], formatting optional start/due dates as ISO strings and
// created/updated timestamps as RFC 3339.
func ToOutput(m *gl.Milestone) Output {
	out := Output{
		ID:          m.ID,
		IID:         m.IID,
		ProjectID:   m.ProjectID,
		Title:       m.Title,
		Description: m.Description,
		State:       m.State,
		WebURL:      m.WebURL,
	}
	if m.StartDate != nil {
		out.StartDate = m.StartDate.String()
	}
	if m.DueDate != nil {
		out.DueDate = m.DueDate.String()
	}
	if m.CreatedAt != nil {
		out.CreatedAt = m.CreatedAt.Format(time.RFC3339)
	}
	if m.UpdatedAt != nil {
		out.UpdatedAt = m.UpdatedAt.Format(time.RFC3339)
	}
	if m.Expired != nil {
		out.Expired = *m.Expired
	}
	out.GroupID = m.GroupID
	return out
}

// ---------- Input types ----------.

// GetInput defines parameters for getting a single milestone.
type GetInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path,required"`
	MilestoneIID int64                `json:"milestone_iid"  jsonschema:"Milestone IID (project-scoped). Use project.milestone_list to find IIDs,required"`
}

// CreateInput defines parameters for creating a milestone.
type CreateInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	Title       string               `json:"title"                   jsonschema:"Milestone title,required"`
	Description string               `json:"description,omitempty"   jsonschema:"Milestone description"`
	StartDate   string               `json:"start_date,omitempty"    jsonschema:"Start date (YYYY-MM-DD)"`
	DueDate     string               `json:"due_date,omitempty"      jsonschema:"Due date (YYYY-MM-DD)"`
}

// UpdateInput defines parameters for updating a milestone.
type UpdateInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	MilestoneIID int64                `json:"milestone_iid"           jsonschema:"Milestone IID (project-scoped). Use project.milestone_list to find IIDs,required"`
	Title        string               `json:"title,omitempty"         jsonschema:"Milestone title"`
	Description  *string              `json:"description,omitempty"   jsonschema:"Milestone description. Pass an empty string to remove it. Omit the field to leave it untouched"`
	StartDate    *string              `json:"start_date,omitempty"    jsonschema:"Start date (YYYY-MM-DD). Pass an empty string to remove it. Omit the field to leave it untouched"`
	DueDate      *string              `json:"due_date,omitempty"      jsonschema:"Due date (YYYY-MM-DD). Pass an empty string to remove it. Omit the field to leave it untouched"`
	StateEvent   string               `json:"state_event,omitempty"   jsonschema:"State transition: activate or close"`
}

// DeleteInput defines parameters for deleting a milestone.
type DeleteInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path,required"`
	MilestoneIID int64                `json:"milestone_iid"  jsonschema:"Milestone IID (project-scoped). Use project.milestone_list to find IIDs,required"`
}

// GetIssuesInput defines parameters for listing issues assigned to a milestone.
type GetIssuesInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path,required"`
	MilestoneIID int64                `json:"milestone_iid"  jsonschema:"Milestone IID (project-scoped). Use project.milestone_list to find IIDs,required"`
	toolutil.PaginationInput
}

// GetMergeRequestsInput defines parameters for listing merge requests assigned to a milestone.
type GetMergeRequestsInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path,required"`
	MilestoneIID int64                `json:"milestone_iid"  jsonschema:"Milestone IID (project-scoped). Use project.milestone_list to find IIDs,required"`
	toolutil.PaginationInput
}

// ---------- Output types for related resources ----------.

// IssueItem is one issue of a milestone as a compact row: what tells the
// issues apart and lets a caller pick one, the people and labels on it, and
// its dates. GitLab answers the list with IssueBasic, whose other keys (the
// description, the milestone being listed, time tracking and the counters)
// are what issue.get returns; repeating them on every row of a milestone is a
// cost this row does not pay.
type IssueItem struct {
	ID           int64                       `json:"id"`
	IID          int64                       `json:"iid"`
	ProjectID    int64                       `json:"project_id"`
	Title        string                      `json:"title"`
	State        string                      `json:"state"`
	Labels       []string                    `json:"labels,omitempty"`
	Author       *toolutil.IssueUserOutput   `json:"author,omitempty"`
	Assignees    []*toolutil.IssueUserOutput `json:"assignees,omitempty"`
	Confidential bool                        `json:"confidential,omitempty"`
	// Weight is a pointer because 0 is a weight GitLab stores and null is an
	// issue without one (issue 1390).
	Weight    *int64 `json:"weight,omitempty" tier:"premium"`
	DueDate   string `json:"due_date,omitempty"`
	WebURL    string `json:"web_url"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at,omitempty"`
	ClosedAt  string `json:"closed_at,omitempty"`
}

// MilestoneIssuesOutput holds a paginated list of issues for a milestone.
type MilestoneIssuesOutput struct {
	toolutil.HintableOutput
	Issues     []IssueItem               `json:"issues"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// MergeRequestItem is one merge request of a milestone as a compact row: what
// tells the merge requests apart, whether each can merge, the branches, the
// people and labels on it, and its dates. GitLab answers the list with
// MergeRequestBasic, whose other keys (the description, the commit SHAs, the
// merge options, time tracking and the counters) are what merge_request.get
// returns; repeating them on every row of a milestone is a cost this row does
// not pay.
type MergeRequestItem struct {
	ID                  int64                              `json:"id"`
	IID                 int64                              `json:"iid"`
	ProjectID           int64                              `json:"project_id"`
	Title               string                             `json:"title"`
	State               string                             `json:"state"`
	Draft               bool                               `json:"draft,omitempty"`
	DetailedMergeStatus string                             `json:"detailed_merge_status,omitempty"`
	SourceBranch        string                             `json:"source_branch"`
	TargetBranch        string                             `json:"target_branch"`
	Labels              []string                           `json:"labels,omitempty"`
	Author              *toolutil.MergeRequestAuthorOutput `json:"author,omitempty"`
	Assignees           []*toolutil.BasicUserOutput        `json:"assignees,omitempty"`
	Reviewers           []*toolutil.BasicUserOutput        `json:"reviewers,omitempty"`
	WebURL              string                             `json:"web_url"`
	CreatedAt           string                             `json:"created_at"`
	UpdatedAt           string                             `json:"updated_at,omitempty"`
	MergedAt            string                             `json:"merged_at,omitempty"`
	ClosedAt            string                             `json:"closed_at,omitempty"`
}

// MilestoneMergeRequestsOutput holds a paginated list of merge requests for a milestone.
type MilestoneMergeRequestsOutput struct {
	toolutil.HintableOutput
	MergeRequests []MergeRequestItem        `json:"merge_requests"`
	Pagination    toolutil.PaginationOutput `json:"pagination"`
}

// ---------- Helpers ----------.

// resolveIID looks up a milestone by its project-scoped IID and returns the global ID
// needed by the GitLab API. The GitLab milestone endpoints use the global ID in the
// URL path, but users naturally work with IIDs (like issues and merge requests).
func resolveIID(ctx context.Context, client *gitlabclient.Client, projectID toolutil.StringOrInt, iid int64) (int64, error) {
	milestone, err := resolveMilestone(ctx, client, projectID, iid)
	if err != nil {
		return 0, err
	}
	return milestone.ID, nil
}

// resolveMilestone looks a milestone up by its project-scoped IID and returns
// it whole, for an action that needs more of it than the global ID: the
// promotion names the title GitLab does not send back.
func resolveMilestone(ctx context.Context, client *gitlabclient.Client, projectID toolutil.StringOrInt, iid int64) (*gl.Milestone, error) {
	iids := []int64{iid}
	opts := &gl.ListMilestonesOptions{
		IIDs: &iids,
	}
	//gitlab:request mandatory: the action is addressed by IID and GitLab's milestone routes by ID, so this lookup runs before the action's own request on every call
	milestones, _, err := client.GL().Milestones.ListMilestones(string(projectID), opts, gl.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("resolving milestone IID %d: %w", iid, err)
	}
	if len(milestones) == 0 {
		return nil, fmt.Errorf("milestone with IID %d not found in project %s", iid, projectID)
	}
	return milestones[0], nil
}

// ---------- Handlers ----------.

// Get retrieves a single project milestone by its IID via the GitLab
// Milestones API (GET /projects/:id/milestones/:milestone_id). The
// supplied IID is resolved to the global ID before the API call via
// [resolveIID] so callers can use the natural IID-style address.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, errors.New("milestoneGet: project_id is required")
	}
	if input.MilestoneIID == 0 {
		return Output{}, toolutil.ErrRequiredInt64("milestoneGet", "milestone_iid")
	}

	globalID, err := resolveIID(ctx, client, input.ProjectID, input.MilestoneIID)
	if err != nil {
		return Output{}, fmt.Errorf("milestoneGet: %w", err)
	}

	m, _, err := client.GL().Milestones.GetMilestone(string(input.ProjectID), globalID, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("milestoneGet", err, http.StatusNotFound,
			"verify milestone_iid with project.milestone_list; project_id must match the project that owns the milestone")
	}
	return ToOutput(m), nil
}

// Create creates a new project milestone via the GitLab Milestones
// API (POST /projects/:id/milestones). Title is required; start/due
// dates must be YYYY-MM-DD and the title must be unique within the
// project.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, errors.New("milestoneCreate: project_id is required")
	}
	if input.Title == "" {
		return Output{}, errors.New("milestoneCreate: title is required")
	}

	opts := &gl.CreateMilestoneOptions{
		Title: new(input.Title),
	}
	if input.Description != "" {
		opts.Description = new(input.Description)
	}
	if err := parseMilestoneDates(input.StartDate, input.DueDate, &opts.StartDate, &opts.DueDate); err != nil {
		return Output{}, fmt.Errorf("milestoneCreate: %w", err)
	}

	m, _, err := client.GL().Milestones.CreateMilestone(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint("milestoneCreate", err, "check that the title is unique and dates are in YYYY-MM-DD format")
		}
		return Output{}, toolutil.WrapErrWithMessage("milestoneCreate", err)
	}
	return ToOutput(m), nil
}

// Update modifies an existing project milestone via the GitLab
// Milestones API (PUT /projects/:id/milestones/:milestone_id). The
// IID is resolved to the global ID before the call. State transitions
// use state_event=close or state_event=activate.
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if input.ProjectID == "" {
		return Output{}, errors.New("milestoneUpdate: project_id is required")
	}
	if input.MilestoneIID == 0 {
		return Output{}, toolutil.ErrRequiredInt64("milestoneUpdate", "milestone_iid")
	}

	// The dates are read before the IID is resolved, so one that does not
	// parse is refused without a request rather than after one.
	opts := &gl.UpdateMilestoneOptions{}
	if err := toolutil.ClearableDateInputs(
		toolutil.ClearableDateInput{Field: "start_date", Value: input.StartDate, Dest: &opts.StartDate},
		toolutil.ClearableDateInput{Field: "due_date", Value: input.DueDate, Dest: &opts.DueDate},
	); err != nil {
		return Output{}, fmt.Errorf("milestoneUpdate: %w", err)
	}

	globalID, err := resolveIID(ctx, client, input.ProjectID, input.MilestoneIID)
	if err != nil {
		return Output{}, fmt.Errorf("milestoneUpdate: %w", err)
	}

	if input.Title != "" {
		opts.Title = new(input.Title)
	}
	// Presence decides, never emptiness: an empty description is the caller
	// removing it (issue 1306).
	opts.Description = input.Description
	if input.StateEvent != "" {
		opts.StateEvent = new(input.StateEvent)
	}

	m, _, err := client.GL().Milestones.UpdateMilestone(string(input.ProjectID), globalID, opts, gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("milestoneUpdate", err, http.StatusBadRequest,
			"state_event must be 'close' or 'activate'; dates must be YYYY-MM-DD with start_date <= due_date")
	}
	return ToOutput(m), nil
}

// Delete removes a project milestone via the GitLab Milestones API
// (DELETE /projects/:id/milestones/:milestone_id). The IID is resolved
// to the global ID before the call. Requires the Planner role or higher.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	if input.ProjectID == "" {
		return errors.New("milestoneDelete: project_id is required")
	}
	if input.MilestoneIID == 0 {
		return toolutil.ErrRequiredInt64("milestoneDelete", "milestone_iid")
	}

	globalID, err := resolveIID(ctx, client, input.ProjectID, input.MilestoneIID)
	if err != nil {
		return fmt.Errorf("milestoneDelete: %w", err)
	}

	_, err = client.GL().Milestones.DeleteMilestone(string(input.ProjectID), globalID, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return toolutil.WrapErrWithHint("milestoneDelete", err,
				"deleting milestones requires the Planner role or higher")
		}
		return toolutil.WrapErrWithMessage("milestoneDelete", err)
	}
	return nil
}

// GetIssues lists the issues assigned to a milestone via the GitLab
// Milestones issues API
// (GET /projects/:id/milestones/:milestone_id/issues). The IID is
// resolved to the global ID before the call.
func GetIssues(ctx context.Context, client *gitlabclient.Client, input GetIssuesInput) (MilestoneIssuesOutput, error) {
	if input.ProjectID == "" {
		return MilestoneIssuesOutput{}, errors.New("milestoneGetIssues: project_id is required")
	}
	if input.MilestoneIID == 0 {
		return MilestoneIssuesOutput{}, toolutil.ErrRequiredInt64("milestoneGetIssues", "milestone_iid")
	}

	globalID, err := resolveIID(ctx, client, input.ProjectID, input.MilestoneIID)
	if err != nil {
		return MilestoneIssuesOutput{}, fmt.Errorf("milestoneGetIssues: %w", err)
	}

	opts := &gl.GetMilestoneIssuesOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	issues, resp, err := client.GL().Milestones.GetMilestoneIssues(string(input.ProjectID), globalID, opts, gl.WithContext(ctx))
	if err != nil {
		return MilestoneIssuesOutput{}, toolutil.WrapErrWithStatusHint("milestoneGetIssues", err, http.StatusNotFound,
			"verify milestone_iid with project.milestone_list")
	}
	// The weight is read off the captured answer, since client-go reads the
	// null of an issue without one as the weight 0 (issue 1390).
	extras, err := toolutil.CapturedIssueBasics(captured, len(issues))
	if err != nil {
		return MilestoneIssuesOutput{}, toolutil.WrapErr("milestoneGetIssues", err)
	}

	items := make([]IssueItem, len(issues))
	for i, issue := range issues {
		items[i] = IssueItem{
			ID:           issue.ID,
			IID:          issue.IID,
			ProjectID:    issue.ProjectID,
			Title:        issue.Title,
			State:        issue.State,
			Labels:       []string(issue.Labels),
			Author:       toolutil.NewIssueUserOutputFromIssueAuthor(issue.Author),
			Assignees:    toolutil.NewIssueUserOutputsFromIssueAssignees(issue.Assignees),
			Confidential: issue.Confidential,
			Weight:       extras[i].Weight,
			DueDate:      toolutil.FormatISOTimePtr(issue.DueDate),
			WebURL:       issue.WebURL,
			CreatedAt:    toolutil.RFC3339Ptr(issue.CreatedAt),
			UpdatedAt:    toolutil.RFC3339Ptr(issue.UpdatedAt),
			ClosedAt:     toolutil.RFC3339Ptr(issue.ClosedAt),
		}
	}
	toolutil.FillEmbeddedUsers(captured, &items)
	return MilestoneIssuesOutput{Issues: items, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// GetMergeRequests lists the merge requests assigned to a milestone
// via the GitLab Milestones merge requests API
// (GET /projects/:id/milestones/:milestone_id/merge_requests). The
// IID is resolved to the global ID before the call.
func GetMergeRequests(ctx context.Context, client *gitlabclient.Client, input GetMergeRequestsInput) (MilestoneMergeRequestsOutput, error) {
	if input.ProjectID == "" {
		return MilestoneMergeRequestsOutput{}, errors.New("milestoneGetMergeRequests: project_id is required")
	}
	if input.MilestoneIID == 0 {
		return MilestoneMergeRequestsOutput{}, toolutil.ErrRequiredInt64("milestoneGetMergeRequests", "milestone_iid")
	}

	globalID, err := resolveIID(ctx, client, input.ProjectID, input.MilestoneIID)
	if err != nil {
		return MilestoneMergeRequestsOutput{}, fmt.Errorf("milestoneGetMergeRequests: %w", err)
	}

	opts := &gl.GetMilestoneMergeRequestsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})

	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	mrs, resp, err := client.GL().Milestones.GetMilestoneMergeRequests(string(input.ProjectID), globalID, opts, gl.WithContext(ctx))
	if err != nil {
		return MilestoneMergeRequestsOutput{}, toolutil.WrapErrWithStatusHint("milestoneGetMergeRequests", err, http.StatusNotFound,
			"verify milestone_iid with project.milestone_list")
	}

	items := make([]MergeRequestItem, len(mrs))
	for i, mr := range mrs {
		items[i] = MergeRequestItem{
			ID:                  mr.ID,
			IID:                 mr.IID,
			ProjectID:           mr.ProjectID,
			Title:               mr.Title,
			State:               mr.State,
			Draft:               mr.Draft,
			DetailedMergeStatus: mr.DetailedMergeStatus,
			SourceBranch:        mr.SourceBranch,
			TargetBranch:        mr.TargetBranch,
			Labels:              []string(mr.Labels),
			Author:              toolutil.NewMergeRequestAuthorOutput(mr.Author),
			Assignees:           toolutil.NewBasicUserOutputs(mr.Assignees),
			Reviewers:           toolutil.NewBasicUserOutputs(mr.Reviewers),
			WebURL:              mr.WebURL,
			CreatedAt:           toolutil.RFC3339Ptr(mr.CreatedAt),
			UpdatedAt:           toolutil.RFC3339Ptr(mr.UpdatedAt),
			MergedAt:            toolutil.RFC3339Ptr(mr.MergedAt),
			ClosedAt:            toolutil.RFC3339Ptr(mr.ClosedAt),
		}
	}
	toolutil.FillEmbeddedUsers(captured, &items)
	return MilestoneMergeRequestsOutput{MergeRequests: items, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ---------- Promote ----------.

// PromoteInput defines parameters for promoting a project milestone to a
// milestone of the project's group.
type PromoteInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path. The project must belong to a group,required"`
	MilestoneIID int64                `json:"milestone_iid"  jsonschema:"Milestone IID (project-scoped). Use project.milestone_list to find IIDs,required"`
}

// PromoteOutput confirms a promotion. GitLab answers one with no milestone:
// POST /projects/:id/milestones/:milestone_id/promote sets the status and
// presents nothing (lib/api/project_milestones.rb), and client-go returns the
// response alone. The title is therefore the one the IID lookup read before
// the call, which is the group milestone's title too, since
// Milestones::PromoteService copies the title, description, dates and state
// into the group milestone it creates.
type PromoteOutput struct {
	toolutil.HintableOutput
	Status  string `json:"status"`
	Message string `json:"message"`
	Title   string `json:"title"`
}

// Promote turns a project milestone into a milestone of the project's group
// via the GitLab Milestones API
// (POST /projects/:id/milestones/:milestone_id/promote). The IID is resolved
// first, which also reads the title GitLab does not send back.
//
// GitLab creates the group milestone in the group the project sits in, moves
// to it the issues, merge requests and milestone events of every milestone of
// that title in the group's own projects, and deletes those milestones, the
// promoted one included (app/services/milestones/promote_service.rb). It
// refuses a project outside a group, and a caller without the Planner role in
// that group, as it refuses any missing permission.
func Promote(ctx context.Context, client *gitlabclient.Client, input PromoteInput) (PromoteOutput, error) {
	if input.ProjectID == "" {
		return PromoteOutput{}, errors.New("milestonePromote: project_id is required")
	}
	if input.MilestoneIID == 0 {
		return PromoteOutput{}, toolutil.ErrRequiredInt64("milestonePromote", paramMilestoneIID)
	}

	milestone, err := resolveMilestone(ctx, client, input.ProjectID, input.MilestoneIID)
	if err != nil {
		return PromoteOutput{}, fmt.Errorf("milestonePromote: %w", err)
	}

	_, err = client.GL().Milestones.PromoteMilestone(string(input.ProjectID), milestone.ID, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return PromoteOutput{}, toolutil.WrapErrWithHint("milestonePromote", err,
				"promoting a milestone needs the project to belong to a group and the Planner role or higher in that group; a project in a personal namespace has no group to promote to")
		}
		return PromoteOutput{}, toolutil.WrapErrWithMessage("milestonePromote", err)
	}
	return promotedOutput(input.MilestoneIID, milestone.Title), nil
}

// promotedOutput composes the confirmation of a promotion from the IID the
// caller named and the title the lookup read. It is no rendering of a
// milestone GitLab answered with, since the promotion answers with none, which
// is why it takes the two values rather than the milestone they came from.
func promotedOutput(iid int64, title string) PromoteOutput {
	return PromoteOutput{
		Status: "success",
		Title:  title,
		Message: fmt.Sprintf("Project milestone %d (%s) is now a milestone of the project's group. GitLab moved its issues and "+
			"merge requests to the group milestone and deleted every milestone of that title in the projects directly under the group.",
			iid, title),
	}
}

// ---------- Burndown chart events ----------.

// GetBurndownChartEventsInput defines parameters for listing the burndown
// chart events of a project milestone. Nothing pages them: the route declares
// no page, per_page, order_by or sort, and GitLab presents the whole burndown
// in one answer (ee/lib/ee/api/milestone_responses.rb), so the paging fields
// client-go's options struct carries would be sent and ignored.
type GetBurndownChartEventsInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path,required"`
	MilestoneIID int64                `json:"milestone_iid"  jsonschema:"Milestone IID (project-scoped). Use project.milestone_list to find IIDs,required"`
}

// BurndownChartEventItem is one event of a milestone's burndown chart, as
// GitLab derives it from an issue of the milestone: when it happened, the
// issue's weight, which GitLab sends as null for an issue without one, and
// what happened (created, closed or reopened).
type BurndownChartEventItem struct {
	CreatedAt string `json:"created_at"`
	Weight    *int64 `json:"weight,omitempty"`
	Action    string `json:"action"`
}

// BurndownChartEventsOutput holds every burndown chart event of a milestone.
type BurndownChartEventsOutput struct {
	toolutil.HintableOutput
	Events []BurndownChartEventItem `json:"events"`
}

// GetBurndownChartEvents lists the burndown chart events of a project
// milestone via the GitLab Milestones API
// (GET /projects/:id/milestones/:milestone_id/burndown_events), a Premium and
// Ultimate route. The IID is resolved to the global ID before the call.
//
// GitLab answers 405 when the license does not include milestone charts and
// issue weights, and an empty list for a milestone without both a start date
// and a due date (ee/app/models/burndown.rb).
func GetBurndownChartEvents(ctx context.Context, client *gitlabclient.Client, input GetBurndownChartEventsInput) (BurndownChartEventsOutput, error) {
	if input.ProjectID == "" {
		return BurndownChartEventsOutput{}, errors.New("milestoneBurndownEvents: project_id is required")
	}
	if input.MilestoneIID == 0 {
		return BurndownChartEventsOutput{}, toolutil.ErrRequiredInt64("milestoneBurndownEvents", paramMilestoneIID)
	}

	globalID, err := resolveIID(ctx, client, input.ProjectID, input.MilestoneIID)
	if err != nil {
		return BurndownChartEventsOutput{}, fmt.Errorf("milestoneBurndownEvents: %w", err)
	}

	opts := &gl.GetMilestoneBurndownChartEventsOptions{}
	events, _, err := client.GL().Milestones.GetMilestoneBurndownChartEvents(string(input.ProjectID), globalID, opts, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusMethodNotAllowed) {
			return BurndownChartEventsOutput{}, toolutil.WrapErrWithHint("milestoneBurndownEvents", err,
				"GitLab draws a burndown chart only where the license includes milestone charts and issue weights (Premium or Ultimate)")
		}
		return BurndownChartEventsOutput{}, toolutil.WrapErrWithStatusHint("milestoneBurndownEvents", err, http.StatusNotFound,
			"burndown events need GitLab Premium or Ultimate, and a Free instance has no burndown route and answers 404; verify milestone_iid with project.milestone_list")
	}

	items := make([]BurndownChartEventItem, len(events))
	for i, e := range events {
		// client-go models the weight as a pointer, so the null of an issue
		// without a weight arrives as nil and stays so.
		items[i] = BurndownChartEventItem{CreatedAt: toolutil.RFC3339Ptr(e.CreatedAt), Weight: e.Weight}
		if e.Action != nil {
			items[i].Action = *e.Action
		}
	}
	return BurndownChartEventsOutput{Events: items}, nil
}

// ---------- Formatters ----------.

// ---------- Helpers ----------.

// parseMilestoneDates reads a milestone's start and due dates into their
// option fields through the parser every date input shares, refusing the
// first that does not parse.
func parseMilestoneDates(startDate, dueDate string, start, due **gl.ISOTime) error {
	return toolutil.ParseDateInputs(
		toolutil.DateInput{Field: "start_date", Value: startDate, Dest: start},
		toolutil.DateInput{Field: "due_date", Value: dueDate, Dest: due},
	)
}
