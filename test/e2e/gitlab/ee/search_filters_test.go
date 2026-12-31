// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// search_filters_test.go covers the search filters that need advanced search,
// which the suite's instance does not run: GitLab refuses each on basic
// search, and the server says which search_type takes them.

package ee

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestSearch_AdvancedFilters_AreRefusedOnBasicSearch asks the project's issue
// and merge request searches on every surface for each filter, and holds the
// refusal to the hint that names advanced search. The author, label and branch
// filters are read from GitLab 19.5 on.
func TestSearch_AdvancedFilters_AreRefusedOnBasicSearch(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.GitLabAtLeast(19, 5)))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("searchrefusal"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		for _, c := range []struct {
			name   string
			action harness.ActionID
			params map[string]any
		}{
			{name: "issue fields", action: actionSearchIssues, params: map[string]any{"fields": []string{"title"}}},
			{name: "issue author", action: actionSearchIssues, params: map[string]any{"author_username": "root"}},
			{name: "issue labels", action: actionSearchIssues, params: map[string]any{"label_name": []string{"bug"}}},
			{name: "merge request author left out", action: actionSearchMergeRequests, params: map[string]any{"not_author_username": "root"}},
			{name: "merge request source branch", action: actionSearchMergeRequests, params: map[string]any{"source_branch": "main"}},
			{name: "merge request target branch left out", action: actionSearchMergeRequests, params: map[string]any{"not_target_branch": "main"}},
		} {
			e.Run(c.name, func(e *harness.Env) {
				refused := harness.ExpectToolError(s.In(e), c.action,
					withParams(map[string]any{"project_id": project.IDParam(), "query": "anything", "search_type": "basic"}, c.params),
					"supported only for advanced search")
				assertMentions(e, c.name, refused, "retry with search_type advanced")
			})
		}
	})
}
