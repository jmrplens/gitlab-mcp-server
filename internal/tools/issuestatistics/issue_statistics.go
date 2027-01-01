// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package issuestatistics

import (
	"context"
	"errors"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Shared output.

// CountsOutput mirrors [gl.IssuesStatisticsCounts]: the all/closed/opened
// issue counts returned by the GitLab Issue statistics API.
type CountsOutput struct {
	All    int64 `json:"all"`
	Closed int64 `json:"closed"`
	Opened int64 `json:"opened"`
}

// StatisticsCountsOutput mirrors [gl.IssuesStatisticsStatistics], nesting the
// issue counts under a "counts" object exactly as the GitLab API does.
type StatisticsCountsOutput struct {
	Counts CountsOutput `json:"counts"`
}

// StatisticsOutput mirrors [gl.IssuesStatistics]: a single "statistics"
// object containing the nested issue counts. The nested shape matches the
// GitLab Issue statistics API response 1:1.
type StatisticsOutput struct {
	toolutil.HintableOutput
	Statistics StatisticsCountsOutput `json:"statistics"`
}

// fromGL converts a [gl.IssuesStatistics] response into the package's
// [StatisticsOutput], preserving the nested statistics/counts structure.
func fromGL(s *gl.IssuesStatistics) StatisticsOutput {
	return StatisticsOutput{
		Statistics: StatisticsCountsOutput{
			Counts: CountsOutput{
				All:    s.Statistics.Counts.All,
				Closed: s.Statistics.Counts.Closed,
				Opened: s.Statistics.Counts.Opened,
			},
		},
	}
}

// statisticsFilters is the shared filter set for global, group, and project
// issue-statistics lookups. It mirrors the common option fields of
// [gl.GetIssuesStatisticsOptions], [gl.GetGroupIssuesStatisticsOptions], and
// [gl.GetProjectIssuesStatisticsOptions] so the option-builder helpers stay in
// lockstep across the three scopes. The assignee usernames are not among them:
// client-go writes that list as a repeated assignee_username, of which GitLab
// reads the last, so each handler sends it as assignee_username[] itself.
type statisticsFilters struct {
	Labels          []string             `json:"labels,omitempty"`
	Milestone       string               `json:"milestone,omitempty"`
	Scope           string               `json:"scope,omitempty"`
	Search          string               `json:"search,omitempty"`
	AssigneeID      toolutil.StringOrInt `json:"assignee_id,omitempty"`
	AuthorID        *int64               `json:"author_id,omitempty"`
	AuthorUsername  string               `json:"author_username,omitempty"`
	Confidential    *bool                `json:"confidential,omitempty"`
	CreatedAfter    string               `json:"created_after,omitempty"`
	CreatedBefore   string               `json:"created_before,omitempty"`
	UpdatedAfter    string               `json:"updated_after,omitempty"`
	UpdatedBefore   string               `json:"updated_before,omitempty"`
	IIDs            []int64              `json:"iids[],omitempty"`
	In              string               `json:"in,omitempty"`
	MyReactionEmoji string               `json:"my_reaction_emoji,omitempty"`
}

// labelOptions converts a label-name slice into a [*gl.LabelOptions], or nil
// when empty.
func labelOptions(values []string) *gl.LabelOptions {
	if len(values) == 0 {
		return nil
	}
	labels := gl.LabelOptions(values)
	return &labels
}

// optStr returns a pointer to s, or nil when s is empty.
func optStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// optIIDs returns a pointer to the int64 IID slice, or nil when empty.
func optIIDs(iids []int64) *[]int64 {
	if len(iids) == 0 {
		return nil
	}
	return &iids
}

// Get (global).

// GetInput contains parameters for global issue statistics, which GitLab
// counts over the issues the caller created unless Scope names another scope.
type GetInput struct {
	Labels           []string             `json:"labels,omitempty"            jsonschema:"Label names to filter by (or None/Any)"`
	Milestone        string               `json:"milestone,omitempty"         jsonschema:"Milestone title to filter by"`
	Scope            string               `json:"scope,omitempty"             jsonschema:"Which issues to count: created_by_me (the caller's own, and GitLab's default when scope is omitted), assigned_to_me, or all (every issue the caller can see, which GitLab.com may refuse here, and if it does, count a group's or a project's issues instead)"`
	Search           string               `json:"search,omitempty"            jsonschema:"Search string for title and description"`
	In               string               `json:"in,omitempty"                jsonschema:"Fields the search query applies to (title, description, or title,description)"`
	AssigneeID       toolutil.StringOrInt `json:"assignee_id,omitempty"       jsonschema:"Filter by assignee: a user ID, None for issues nobody is assigned, or Any for issues somebody is"`
	AssigneeUsername []string             `json:"assignee_username,omitempty" jsonschema:"Usernames the issue has to be assigned to, all of them. GitLab skips a name it does not know. An instance without a Premium or Ultimate license takes one"`
	AuthorID         *int64               `json:"author_id,omitempty"         jsonschema:"Filter by author user ID"`
	AuthorUsername   string               `json:"author_username,omitempty"   jsonschema:"Filter by author username"`
	Confidential     *bool                `json:"confidential,omitempty"      jsonschema:"Filter by confidential status"`
	CreatedAfter     string               `json:"created_after,omitempty"     jsonschema:"Return issues created after date (ISO 8601, e.g. 2025-01-01T00:00:00Z)"`
	CreatedBefore    string               `json:"created_before,omitempty"    jsonschema:"Return issues created before date (ISO 8601, e.g. 2025-12-31T23:59:59Z)"`
	UpdatedAfter     string               `json:"updated_after,omitempty"     jsonschema:"Return issues updated after date (ISO 8601, e.g. 2025-01-01T00:00:00Z)"`
	UpdatedBefore    string               `json:"updated_before,omitempty"    jsonschema:"Return issues updated before date (ISO 8601, e.g. 2025-12-31T23:59:59Z)"`
	IIDs             []int64              `json:"iids,omitempty"              jsonschema:"Filter by issue internal IDs"`
	MyReactionEmoji  string               `json:"my_reaction_emoji,omitempty" jsonschema:"Filter by issues you reacted to with this emoji (or None/Any)"`
	PlanningFilters
}

// scopeAllRefusal is the sentence GitLab.com refuses scope=all on the global
// issue statistics with when it does: reject_global_scope_all! in
// lib/api/issues.rb, behind the gitlab_com_derisk feature flag
// restrict_global_issues_scope_all (19.6, off by default), answers a 400 whose
// message is "400 Bad request - ", this sentence and the scopes and lists to
// use instead. The flag's actor is the caller and GitLab.com is rolling it out
// to a share of users, so one caller may be refused while another is answered;
// the handler sends what it was given and reads the answer. The status alone
// does not say it, since GitLab answers 400 for any parameter it cannot read.
const scopeAllRefusal = "`scope=all` is not supported on this endpoint"

// hintScopeAllRefused is the remedy for that refusal, shown only once
// GitLab.com has refused. GitLab Self-Managed and Dedicated accept scope=all
// here, so the action keeps offering it, and the group and project statistics
// count every issue the caller can see in them whatever the instance.
const hintScopeAllRefused = "GitLab.com refused scope=all on the global issue statistics, a restriction it is rolling out per user and GitLab Self-Managed and Dedicated do not apply: pass scope=created_by_me or scope=assigned_to_me, or count one group's or project's issues with issue.statistics_get_group or issue.statistics_get_project, which count every issue the caller can see in it"

// refusesGlobalScopeAll reports whether GitLab answered err with GitLab.com's
// refusal of scope=all on the global issue statistics (issue 1779).
func refusesGlobalScopeAll(err error) bool {
	return toolutil.IsHTTPStatus(err, http.StatusBadRequest) && toolutil.ContainsAny(err, scopeAllRefusal)
}

// Get retrieves global issue statistics via the GitLab Issue statistics API
// (GET /issues_statistics). The scope is passed through as the caller wrote
// it, so an omitted one gets GitLab's default, created_by_me, and the counts
// cover only the issues the caller created; scope=all counts every issue it
// can see, and GitLab.com may refuse it on this route. Optional filters narrow
// the result.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (StatisticsOutput, error) {
	opts := &gl.GetIssuesStatisticsOptions{
		Labels:          labelOptions(input.Labels),
		Milestone:       optStr(input.Milestone),
		Scope:           optStr(input.Scope),
		Search:          optStr(input.Search),
		In:              optStr(input.In),
		AuthorID:        input.AuthorID,
		AuthorUsername:  optStr(input.AuthorUsername),
		MyReactionEmoji: optStr(input.MyReactionEmoji),
		IIDs:            optIIDs(input.IIDs),
		Confidential:    input.Confidential,
	}
	assigneeQuery, err := parseStatisticsFilters(statisticsFilters{
		AssigneeID:   input.AssigneeID,
		CreatedAfter: input.CreatedAfter, CreatedBefore: input.CreatedBefore,
		UpdatedAfter: input.UpdatedAfter, UpdatedBefore: input.UpdatedBefore,
	}, statisticsDests{
		assignee:     &opts.AssigneeID,
		createdAfter: &opts.CreatedAfter, createdBefore: &opts.CreatedBefore,
		updatedAfter: &opts.UpdatedAfter, updatedBefore: &opts.UpdatedBefore,
	})
	if err != nil {
		return StatisticsOutput{}, err
	}
	planning, err := input.read(input.Milestone, false)
	if err != nil {
		return StatisticsOutput{}, err
	}
	stats, _, err := client.GL().IssuesStatistics.GetIssuesStatistics(opts, gl.WithContext(ctx), assigneeQuery,
		toolutil.SendUnmodeledParams(planning.unmodeled()), toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"assignee_username": input.AssigneeUsername}))
	if err != nil {
		if refusesGlobalScopeAll(err) {
			return StatisticsOutput{}, toolutil.WrapErrWithHint("gitlab_get_issue_statistics", err, hintScopeAllRefused)
		}
		return StatisticsOutput{}, toolutil.WrapErrWithStatusHint("gitlab_get_issue_statistics", err, http.StatusForbidden, "verify your token has read_api scope")
	}
	return fromGL(stats), nil
}

// GetGroup.

// GetGroupInput contains parameters for group issue statistics.
type GetGroupInput struct {
	GroupID          toolutil.StringOrInt `json:"group_id"                    jsonschema:"Group ID or URL-encoded path,required"`
	Labels           []string             `json:"labels,omitempty"            jsonschema:"Label names to filter by (or None/Any)"`
	Milestone        string               `json:"milestone,omitempty"         jsonschema:"Milestone title to filter by"`
	Scope            string               `json:"scope,omitempty"             jsonschema:"Scope: created_by_me, assigned_to_me, all"`
	Search           string               `json:"search,omitempty"            jsonschema:"Search string for title and description"`
	AssigneeID       toolutil.StringOrInt `json:"assignee_id,omitempty"       jsonschema:"Filter by assignee: a user ID, None for issues nobody is assigned, or Any for issues somebody is"`
	AssigneeUsername []string             `json:"assignee_username,omitempty" jsonschema:"Usernames the issue has to be assigned to, all of them. GitLab skips a name it does not know. An instance without a Premium or Ultimate license takes one"`
	AuthorID         *int64               `json:"author_id,omitempty"         jsonschema:"Filter by author user ID"`
	AuthorUsername   string               `json:"author_username,omitempty"   jsonschema:"Filter by author username"`
	Confidential     *bool                `json:"confidential,omitempty"      jsonschema:"Filter by confidential status"`
	CreatedAfter     string               `json:"created_after,omitempty"     jsonschema:"Return issues created after date (ISO 8601)"`
	CreatedBefore    string               `json:"created_before,omitempty"    jsonschema:"Return issues created before date (ISO 8601)"`
	UpdatedAfter     string               `json:"updated_after,omitempty"     jsonschema:"Return issues updated after date (ISO 8601)"`
	UpdatedBefore    string               `json:"updated_before,omitempty"    jsonschema:"Return issues updated before date (ISO 8601)"`
	IIDs             []int64              `json:"iids,omitempty"              jsonschema:"Filter by issue internal IDs"`
	In               string               `json:"in,omitempty"                jsonschema:"Fields the search query applies to (title, description, or title,description, which is the default). Needs search"`
	MyReactionEmoji  string               `json:"my_reaction_emoji,omitempty" jsonschema:"Filter by issues you reacted to with this emoji (or None/Any)"`
	PlanningFilters
}

// GetGroup retrieves issue statistics scoped to a group and its
// descendant projects via the GitLab Group Issue statistics API
// (GET /groups/:id/issues_statistics).
//
//nolint:dupl // GetGroupInput and GetProjectInput are two published schemas and the SDK methods take two option types, so the steps the two handlers share have no common value to be written over.
func GetGroup(ctx context.Context, client *gitlabclient.Client, input GetGroupInput) (StatisticsOutput, error) {
	opts, assigneeQuery, err := groupIssueStatsOptions(statisticsFilters{
		Labels: input.Labels, Milestone: input.Milestone, Scope: input.Scope, Search: input.Search,
		AssigneeID: input.AssigneeID, AuthorID: input.AuthorID, AuthorUsername: input.AuthorUsername,
		Confidential: input.Confidential, CreatedAfter: input.CreatedAfter, CreatedBefore: input.CreatedBefore,
		UpdatedAfter: input.UpdatedAfter, UpdatedBefore: input.UpdatedBefore,
		IIDs: input.IIDs, MyReactionEmoji: input.MyReactionEmoji,
	})
	if err != nil {
		return StatisticsOutput{}, err
	}
	planning, err := input.read(input.Milestone, true)
	if err != nil {
		return StatisticsOutput{}, err
	}
	if searchErr := requireSearch(input.In, input.Search); searchErr != nil {
		return StatisticsOutput{}, searchErr
	}
	stats, _, err := client.GL().IssuesStatistics.GetGroupIssuesStatistics(string(input.GroupID), opts, gl.WithContext(ctx), assigneeQuery,
		toolutil.SendUnmodeledParams(planning.unmodeled()), toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"in": input.In, "assignee_username": input.AssigneeUsername}))
	if err != nil {
		return StatisticsOutput{}, toolutil.WrapErrWithStatusHint("gitlab_get_group_issue_statistics", err, http.StatusNotFound, "verify group_id with group.get")
	}
	return fromGL(stats), nil
}

// requireSearch refuses in beside no search, which GitLab takes and counts
// every issue for.
func requireSearch(in, search string) error {
	if in != "" && search == "" {
		return errors.New("in chooses the fields search is matched against, so pass search with it")
	}
	return nil
}

// statisticsDests names the option fields of one statistics read that
// [parseStatisticsFilters] fills.
type statisticsDests struct {
	assignee      **int64
	createdAfter  **time.Time
	createdBefore **time.Time
	updatedAfter  **time.Time
	updatedBefore **time.Time
}

// parseStatisticsFilters reads the filters of a statistics read that have to
// be parsed into dest, refusing the call on the first that does not parse:
// the assignee, a user ID or None or Any, then the four dates. client-go types
// the assignee *int64 on all three routes, so an
// ID goes into the option and None or Any come back as the request option
// that writes them into the query (issue 1354).
func parseStatisticsFilters(filters statisticsFilters, dest statisticsDests) (gl.RequestOptionFunc, error) {
	assignee, assigneeQuery, err := toolutil.Int64UserIDFilter("assignee_id", filters.AssigneeID)
	if err != nil {
		return nil, err
	}
	*dest.assignee = assignee
	dateErr := parseStatisticsDates(filters, dest.createdAfter, dest.createdBefore, dest.updatedAfter, dest.updatedBefore)
	if dateErr != nil {
		return nil, dateErr
	}
	return assigneeQuery, nil
}

// parseStatisticsDates parses the created and updated bounds of filters, which
// every statistics route shares, into their option fields, refusing the call
// on the first value that does not parse. The parser before it answered nil
// for such a value and the counts covered every issue the range was meant to
// leave out (issue 1308).
func parseStatisticsDates(filters statisticsFilters, createdAfter, createdBefore, updatedAfter, updatedBefore **time.Time) error {
	return toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "created_after", Value: filters.CreatedAfter, Dest: createdAfter},
		toolutil.TimeInput{Field: "created_before", Value: filters.CreatedBefore, Dest: createdBefore},
		toolutil.TimeInput{Field: "updated_after", Value: filters.UpdatedAfter, Dest: updatedAfter},
		toolutil.TimeInput{Field: "updated_before", Value: filters.UpdatedBefore, Dest: updatedBefore},
	)
}

// groupIssueStatsOptions builds a [gl.GetGroupIssuesStatisticsOptions]
// from the shared [statisticsFilters] set, with the request option that
// carries an assignee_id of None or Any.
func groupIssueStatsOptions(filters statisticsFilters) (*gl.GetGroupIssuesStatisticsOptions, gl.RequestOptionFunc, error) {
	opts := &gl.GetGroupIssuesStatisticsOptions{
		Labels:          labelOptions(filters.Labels),
		IIDs:            optIIDs(filters.IIDs),
		Milestone:       optStr(filters.Milestone),
		Scope:           optStr(filters.Scope),
		AuthorID:        filters.AuthorID,
		AuthorUsername:  optStr(filters.AuthorUsername),
		MyReactionEmoji: optStr(filters.MyReactionEmoji),
		Search:          optStr(filters.Search),
		Confidential:    filters.Confidential,
	}
	assigneeQuery, err := parseStatisticsFilters(filters, statisticsDests{
		assignee:     &opts.AssigneeID,
		createdAfter: &opts.CreatedAfter, createdBefore: &opts.CreatedBefore,
		updatedAfter: &opts.UpdatedAfter, updatedBefore: &opts.UpdatedBefore,
	})
	if err != nil {
		return nil, nil, err
	}
	return opts, assigneeQuery, nil
}

// GetProject.

// GetProjectInput contains parameters for project issue statistics.
type GetProjectInput struct {
	ProjectID        toolutil.StringOrInt `json:"project_id"                  jsonschema:"Project ID or URL-encoded path,required"`
	Labels           []string             `json:"labels,omitempty"            jsonschema:"Label names to filter by (or None/Any)"`
	Milestone        string               `json:"milestone,omitempty"         jsonschema:"Milestone title to filter by"`
	Scope            string               `json:"scope,omitempty"             jsonschema:"Scope: created_by_me, assigned_to_me, all"`
	Search           string               `json:"search,omitempty"            jsonschema:"Search string for title and description"`
	AssigneeID       toolutil.StringOrInt `json:"assignee_id,omitempty"       jsonschema:"Filter by assignee: a user ID, None for issues nobody is assigned, or Any for issues somebody is"`
	AssigneeUsername []string             `json:"assignee_username,omitempty" jsonschema:"Usernames the issue has to be assigned to, all of them. GitLab skips a name it does not know. An instance without a Premium or Ultimate license takes one"`
	AuthorID         *int64               `json:"author_id,omitempty"         jsonschema:"Filter by author user ID"`
	AuthorUsername   string               `json:"author_username,omitempty"   jsonschema:"Filter by author username"`
	Confidential     *bool                `json:"confidential,omitempty"      jsonschema:"Filter by confidential status"`
	CreatedAfter     string               `json:"created_after,omitempty"     jsonschema:"Return issues created after date (ISO 8601)"`
	CreatedBefore    string               `json:"created_before,omitempty"    jsonschema:"Return issues created before date (ISO 8601)"`
	UpdatedAfter     string               `json:"updated_after,omitempty"     jsonschema:"Return issues updated after date (ISO 8601)"`
	UpdatedBefore    string               `json:"updated_before,omitempty"    jsonschema:"Return issues updated before date (ISO 8601)"`
	IIDs             []int64              `json:"iids,omitempty"              jsonschema:"Filter by issue internal IDs"`
	In               string               `json:"in,omitempty"                jsonschema:"Fields the search query applies to (title, description, or title,description, which is the default). Needs search"`
	MyReactionEmoji  string               `json:"my_reaction_emoji,omitempty" jsonschema:"Filter by issues you reacted to with this emoji (or None/Any)"`
	PlanningFilters
}

// GetProject retrieves issue statistics scoped to a single project via
// the GitLab Project Issue statistics API
// (GET /projects/:id/issues_statistics).
//
//nolint:dupl // see GetGroup: two published input schemas and two SDK option types around the same steps.
func GetProject(ctx context.Context, client *gitlabclient.Client, input GetProjectInput) (StatisticsOutput, error) {
	opts, assigneeQuery, err := projectIssueStatsOptions(statisticsFilters{
		Labels: input.Labels, Milestone: input.Milestone, Scope: input.Scope, Search: input.Search,
		AssigneeID: input.AssigneeID, AuthorID: input.AuthorID, AuthorUsername: input.AuthorUsername,
		Confidential: input.Confidential, CreatedAfter: input.CreatedAfter, CreatedBefore: input.CreatedBefore,
		UpdatedAfter: input.UpdatedAfter, UpdatedBefore: input.UpdatedBefore,
		IIDs: input.IIDs, MyReactionEmoji: input.MyReactionEmoji,
	})
	if err != nil {
		return StatisticsOutput{}, err
	}
	planning, err := input.read(input.Milestone, true)
	if err != nil {
		return StatisticsOutput{}, err
	}
	if searchErr := requireSearch(input.In, input.Search); searchErr != nil {
		return StatisticsOutput{}, searchErr
	}
	stats, _, err := client.GL().IssuesStatistics.GetProjectIssuesStatistics(string(input.ProjectID), opts, gl.WithContext(ctx), assigneeQuery,
		toolutil.SendUnmodeledParams(planning.unmodeled()), toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"in": input.In, "assignee_username": input.AssigneeUsername}))
	if err != nil {
		return StatisticsOutput{}, toolutil.WrapErrWithStatusHint("gitlab_get_project_issue_statistics", err, http.StatusNotFound, "verify project_id with project.get")
	}
	return fromGL(stats), nil
}

// projectIssueStatsOptions builds a [gl.GetProjectIssuesStatisticsOptions]
// from the shared [statisticsFilters] set, with the request option that
// carries an assignee_id of None or Any.
func projectIssueStatsOptions(filters statisticsFilters) (*gl.GetProjectIssuesStatisticsOptions, gl.RequestOptionFunc, error) {
	opts := &gl.GetProjectIssuesStatisticsOptions{
		IIDs:            optIIDs(filters.IIDs),
		Labels:          labelOptions(filters.Labels),
		Milestone:       optStr(filters.Milestone),
		Scope:           optStr(filters.Scope),
		AuthorID:        filters.AuthorID,
		AuthorUsername:  optStr(filters.AuthorUsername),
		MyReactionEmoji: optStr(filters.MyReactionEmoji),
		Search:          optStr(filters.Search),
		Confidential:    filters.Confidential,
	}
	assigneeQuery, err := parseStatisticsFilters(filters, statisticsDests{
		assignee:     &opts.AssigneeID,
		createdAfter: &opts.CreatedAfter, createdBefore: &opts.CreatedBefore,
		updatedAfter: &opts.UpdatedAfter, updatedBefore: &opts.UpdatedBefore,
	})
	if err != nil {
		return nil, nil, err
	}
	return opts, assigneeQuery, nil
}

// formatters.
