// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package repository

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The three comparison routes GitLab added in 19.3 and 19.4, each behind a
// feature flag that is off by default, with the project's escaped ID or path
// in their segment. client-go has a method for none of them, so each request
// is built here.
const (
	changedPathsPathFormat     = "projects/%s/repository/changed_paths"
	diffStatsPathFormat        = "projects/%s/repository/diff_stats"
	divergingCommitsPathFormat = "projects/%s/repository/diverging_commits"
)

// The labels the errors of the three comparisons carry.
const (
	opChangedPaths     = "repositoryChangedPaths"
	opDiffStats        = "repositoryDiffStats"
	opDivergingCommits = "repositoryDivergingCommits"
)

// comparisonNotFoundHint names both causes GitLab answers a comparison with
// 404 for: a ref the repository does not hold, and the route's feature flag
// left off, which an administrator turns on.
func comparisonNotFoundHint(flag string) string {
	return "verify from and to with branch.list, tag.list or repository.commit_list; GitLab also answers 404 while the " +
		flag + " feature flag is off, which an administrator enables with admin.feature_set"
}

// requireRefs holds the project and the two refs every comparison route
// requires, naming the one that is missing.
func requireRefs(ctx context.Context, op string, projectID toolutil.StringOrInt, from, to string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if projectID == "" {
		return errors.New(op + ": project_id is required")
	}
	if from == "" {
		return errors.New(op + ": from is required")
	}
	if to == "" {
		return errors.New(op + ": to is required")
	}
	return nil
}

// ---------------------------------------------------------------------------
// Changed paths
// ---------------------------------------------------------------------------.

// ChangedPathsInput defines the parameters of the files changed between two
// refs, GET /projects/:id/repository/changed_paths.
type ChangedPathsInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"             jsonschema:"Project ID or URL-encoded path,required"`
	From        string               `json:"from"                   jsonschema:"Commit SHA, branch or tag to compare from,required"`
	To          string               `json:"to"                     jsonschema:"Commit SHA, branch or tag to compare to,required"`
	FindRenames bool                 `json:"find_renames,omitempty" jsonschema:"Detect renamed files, reported as RENAMED with their old path (default false)"`
	toolutil.PaginationInput
}

// ChangedPathOutput is one file that changed between the two refs, the
// API::Entities::ChangedPath entity.
type ChangedPathOutput struct {
	Status  string `json:"status"`
	Path    string `json:"path"`
	OldPath string `json:"old_path"`
	OldMode string `json:"old_mode"`
	NewMode string `json:"new_mode"`
}

// ChangedPathsOutput is a page of the files changed between two refs.
type ChangedPathsOutput struct {
	toolutil.HintableOutput
	From         string                    `json:"from"`
	To           string                    `json:"to"`
	ChangedPaths []ChangedPathOutput       `json:"changed_paths"`
	Pagination   toolutil.PaginationOutput `json:"pagination"`
}

// changedPathsQuery is the query of the changed paths route.
type changedPathsQuery struct {
	gl.ListOptions
	From        string `url:"from"                   json:"from"`
	To          string `url:"to"                     json:"to"`
	FindRenames *bool  `url:"find_renames,omitempty" json:"find_renames,omitempty"`
}

// ChangedPaths lists the files that changed between two refs, with the kind
// of each change and the file modes on both sides.
func ChangedPaths(ctx context.Context, client *gitlabclient.Client, input ChangedPathsInput) (ChangedPathsOutput, error) {
	if err := requireRefs(ctx, opChangedPaths, input.ProjectID, input.From, input.To); err != nil {
		return ChangedPathsOutput{}, err
	}
	query := changedPathsQuery{From: input.From, To: input.To}
	if input.FindRenames {
		query.FindRenames = new(true)
	}
	toolutil.ApplyListOptions(&query.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	path := fmt.Sprintf(changedPathsPathFormat, gl.PathEscape(string(input.ProjectID)))
	req, err := client.GL().NewRequest(http.MethodGet, path, &query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ChangedPathsOutput{}, toolutil.WrapErr(opChangedPaths, err)
	}
	changed := []ChangedPathOutput{}
	resp, err := client.GL().Do(req, &changed)
	if err != nil {
		return ChangedPathsOutput{}, toolutil.WrapErrWithStatusHint(opChangedPaths, err, http.StatusNotFound,
			comparisonNotFoundHint("repository_changed_paths_api"))
	}
	if changed == nil {
		changed = []ChangedPathOutput{}
	}
	return ChangedPathsOutput{From: input.From, To: input.To, ChangedPaths: changed, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ---------------------------------------------------------------------------
// Diff statistics
// ---------------------------------------------------------------------------.

// DiffStatsInput defines the parameters of the diff statistics between two
// refs, GET /projects/:id/repository/diff_stats.
type DiffStatsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	From      string               `json:"from"       jsonschema:"Commit SHA, branch or tag to compare from (at most 255 characters),required"`
	To        string               `json:"to"         jsonschema:"Commit SHA, branch or tag to compare to (at most 255 characters),required"`
	toolutil.PaginationInput
}

// DiffStatOutput is the count of lines added and deleted in one file, the
// API::Entities::DiffStat entity.
type DiffStatOutput struct {
	Path      string `json:"path"`
	OldPath   string `json:"old_path"`
	Additions int64  `json:"additions"`
	Deletions int64  `json:"deletions"`
}

// DiffStatsOutput is a page of the diff statistics between two refs.
type DiffStatsOutput struct {
	toolutil.HintableOutput
	From       string                    `json:"from"`
	To         string                    `json:"to"`
	DiffStats  []DiffStatOutput          `json:"diff_stats"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// diffStatsQuery is the query of the diff statistics route.
type diffStatsQuery struct {
	gl.ListOptions
	From string `url:"from" json:"from"`
	To   string `url:"to"   json:"to"`
}

// DiffStats reads the number of lines added and deleted in each file that
// differs between two refs.
func DiffStats(ctx context.Context, client *gitlabclient.Client, input DiffStatsInput) (DiffStatsOutput, error) {
	if err := requireRefs(ctx, opDiffStats, input.ProjectID, input.From, input.To); err != nil {
		return DiffStatsOutput{}, err
	}
	query := diffStatsQuery{From: input.From, To: input.To}
	toolutil.ApplyListOptions(&query.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	path := fmt.Sprintf(diffStatsPathFormat, gl.PathEscape(string(input.ProjectID)))
	req, err := client.GL().NewRequest(http.MethodGet, path, &query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return DiffStatsOutput{}, toolutil.WrapErr(opDiffStats, err)
	}
	stats := []DiffStatOutput{}
	resp, err := client.GL().Do(req, &stats)
	if err != nil {
		return DiffStatsOutput{}, toolutil.WrapErrWithStatusHint(opDiffStats, err, http.StatusNotFound,
			comparisonNotFoundHint("repository_diff_stats_api"))
	}
	if stats == nil {
		stats = []DiffStatOutput{}
	}
	return DiffStatsOutput{From: input.From, To: input.To, DiffStats: stats, Pagination: toolutil.PaginationFromResponse(resp)}, nil
}

// ---------------------------------------------------------------------------
// Diverging commits
// ---------------------------------------------------------------------------.

// DivergingCommitsInput defines the parameters of the diverging commit
// counts of two refs, GET /projects/:id/repository/diverging_commits.
type DivergingCommitsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"          jsonschema:"Project ID or URL-encoded path,required"`
	From      string               `json:"from"                jsonschema:"Commit SHA, branch or tag to compare from,required"`
	To        string               `json:"to"                  jsonschema:"Commit SHA, branch or tag to compare to,required"`
	MaxCount  int64                `json:"max_count,omitempty" jsonschema:"Stop counting at this many commits (default 0: count them all)"`
}

// DivergingCommitsOutput is how far two refs have diverged: behind is the
// number of commits of from that to lacks, ahead the number of commits of to
// that from lacks.
type DivergingCommitsOutput struct {
	toolutil.HintableOutput
	From     string `json:"from"`
	To       string `json:"to"`
	MaxCount int64  `json:"max_count,omitempty"`
	Behind   int64  `json:"behind"`
	Ahead    int64  `json:"ahead"`
}

// divergingCommitsQuery is the query of the diverging commits route.
// max_count is sent only when the caller set one, GitLab's default being 0.
type divergingCommitsQuery struct {
	From     string `url:"from"                json:"from"`
	To       string `url:"to"                  json:"to"`
	MaxCount int64  `url:"max_count,omitempty" json:"max_count,omitempty"`
}

// divergingCommitsBody is the API::Entities::DivergingCommitCount entity.
type divergingCommitsBody struct {
	Behind int64 `json:"behind"`
	Ahead  int64 `json:"ahead"`
}

// DivergingCommits counts the commits by which two refs have diverged.
func DivergingCommits(ctx context.Context, client *gitlabclient.Client, input DivergingCommitsInput) (DivergingCommitsOutput, error) {
	if err := requireRefs(ctx, opDivergingCommits, input.ProjectID, input.From, input.To); err != nil {
		return DivergingCommitsOutput{}, err
	}
	if input.MaxCount < 0 {
		return DivergingCommitsOutput{}, fmt.Errorf("%s: max_count must be 0 (count every commit) or more, got %d", opDivergingCommits, input.MaxCount)
	}
	query := divergingCommitsQuery{From: input.From, To: input.To, MaxCount: input.MaxCount}
	path := fmt.Sprintf(divergingCommitsPathFormat, gl.PathEscape(string(input.ProjectID)))
	req, err := client.GL().NewRequest(http.MethodGet, path, &query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return DivergingCommitsOutput{}, toolutil.WrapErr(opDivergingCommits, err)
	}
	var body divergingCommitsBody
	if _, err = client.GL().Do(req, &body); err != nil {
		return DivergingCommitsOutput{}, toolutil.WrapErrWithStatusHint(opDivergingCommits, err, http.StatusNotFound,
			comparisonNotFoundHint("repository_diverging_commits_api"))
	}
	return DivergingCommitsOutput{From: input.From, To: input.To, MaxCount: input.MaxCount, Behind: body.Behind, Ahead: body.Ahead}, nil
}
