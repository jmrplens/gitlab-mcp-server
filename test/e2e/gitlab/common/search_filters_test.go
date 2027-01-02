// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// search_filters_test.go covers the filters the issue, merge request and
// project searches take without advanced search: the state, the
// confidentiality of an issue and the archived projects. Each is asked for
// objects it splits, since a filter GitLab dropped answers with all of them.
// The filters of advanced search alone are refused by the instances the suite
// runs against, and that refusal is held in the ee package.

package common

import (
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/search"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// searchFilterFixture is a project with two issues whose titles share a word:
// one closed and public, the other open and confidential.
type searchFilterFixture struct {
	project      fixture.Project
	word         string
	closed, open fixture.Issue
}

// buildSearchFilterFixture creates the project and both issues.
func buildSearchFilterFixture(e *harness.Env) searchFilterFixture {
	project := fixture.NewProject(e, fixture.WithNamePrefix("searchfilters"))
	word := searchTail(e.Name("filtered"))
	f := searchFilterFixture{
		project: project, word: word,
		closed: fixture.NewIssue(e, project, word+" closed"),
		open:   fixture.NewIssue(e, project, word+" open"),
	}
	for _, change := range []struct {
		issue   fixture.Issue
		options gl.UpdateIssueOptions
	}{
		{f.closed, gl.UpdateIssueOptions{StateEvent: new("close")}},
		{f.open, gl.UpdateIssueOptions{Confidential: new(true)}},
	} {
		if _, _, err := e.Client().GL().Issues.UpdateIssue(project.ID, change.issue.IID, &change.options, gl.WithContext(e.Ctx)); err != nil {
			e.T.Fatalf("updating issue #%d: %v", change.issue.IID, err)
		}
	}
	return f
}

// TestSearchIssues_StateAndConfidential_SplitTheFixtureIssues searches the
// project's issues on every surface for the word both titles carry, by state
// and by confidentiality.
func TestSearchIssues_StateAndConfidential_SplitTheFixtureIssues(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildSearchFilterFixture, func(e *harness.Env, surface harness.Surface, f searchFilterFixture) {
		s := e.On(surface)
		for _, c := range []struct {
			name             string
			params           map[string]any
			wantClosed, open bool
		}{
			{name: "all states", params: map[string]any{"state": "all"}, wantClosed: true, open: true},
			{name: "closed", params: map[string]any{"state": "closed"}, wantClosed: true},
			{name: "opened", params: map[string]any{"state": "opened"}, open: true},
			{name: "confidential", params: map[string]any{"confidential": true}, open: true},
			{name: "not confidential", params: map[string]any{"confidential": false}, wantClosed: true},
		} {
			e.Run(c.name, func(e *harness.Env) {
				out := harness.Eventually(s.In(e), actionSearchIssues,
					withParams(map[string]any{"project_id": f.project.IDParam(), "query": f.word}, c.params), searchInterval, searchWait,
					func(out search.IssuesOutput) bool {
						return issueFound(out, f.closed.IID) == c.wantClosed && issueFound(out, f.open.IID) == c.open
					})
				if want := len(out.Issues); want == 0 {
					e.T.Errorf("the issue search with %v answered nothing", c.params)
				}
			})
		}
	})
}

// TestSearchProjects_IncludeArchived_FindsTheArchivedProject searches the
// instance on every surface for a project that is archived: only a search that
// includes the archived ones finds it.
func TestSearchProjects_IncludeArchived_FindsTheArchivedProject(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		project := fixture.NewProject(e, fixture.WithNamePrefix("searcharchived"))
		if _, _, err := e.Client().GL().Projects.ArchiveProject(project.ID, gl.WithContext(e.Ctx)); err != nil {
			e.T.Fatalf("archiving project %d: %v", project.ID, err)
		}
		return project
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		query := map[string]any{"query": searchTail(project.Name)}

		with := harness.Eventually(s, actionSearchProjects, withParams(query, map[string]any{"include_archived": true}), searchInterval, searchWait,
			func(out search.ProjectsOutput) bool { return projectFound(out, project.ID) })
		without := harness.Do[search.ProjectsOutput](s, actionSearchProjects, query)
		if !projectFound(with, project.ID) || projectFound(without, project.ID) {
			e.T.Errorf("the project search for %q found the archived project %d with include_archived %t and without it %t, want true and false",
				project.Name, project.ID, projectFound(with, project.ID), projectFound(without, project.ID))
		}
	})
}
