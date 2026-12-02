// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// glql_test.go covers the two GLQL actions on every surface: the schema
// read, and a query over a project's issues read one page at a time through
// the cursor GitLab answers.

package common

import (
	"fmt"
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/search"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// glqlTitle returns the title of the one node of a GLQL page, or nothing
// when the node is not an object with a title.
func glqlTitle(page search.GLQLOutput) string {
	node, _ := page.Data.Nodes[0].(map[string]any)
	title, _ := node["title"].(string)
	return title
}

// TestGLQL_SchemaAndPagedQuery_ReadTheProjectsIssues reads the GLQL schema,
// then queries a project of each surface's own for its two issues one per
// page, and holds the two pages to the two titles and the count to two.
//
// GitLab mounts the query from 18.7 and the schema from 19.3, and an older
// instance answers 404, which each action names with its release. That
// answer is asserted there instead of skipping, as the feature flag settings
// scenario does, so a complete run on an older image needs no declaration.
func TestGLQL_SchemaAndPagedQuery_ReadTheProjectsIssues(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)

		if e.GitLabAtLeast(19, 3) {
			schema := harness.Do[search.GLQLSchemaOutput](s, actionSearchGLQLSchema, nil)
			sources := make([]string, 0, len(schema.Sources))
			for _, source := range schema.Sources {
				sources = append(sources, source.Name)
			}
			if schema.Version == "" || len(schema.Operators) == 0 || !slices.Contains(sources, "WorkItems") {
				e.T.Errorf("glql_schema answered version %q, %d operators and the sources %v; want a version, operators and WorkItems among the sources",
					schema.Version, len(schema.Operators), sources)
			}
		} else {
			harness.ExpectToolError(s, actionSearchGLQLSchema, nil, "release 19.3")
		}

		project := fixture.NewProject(e, fixture.WithNamePrefix("glql"))
		query := fmt.Sprintf("fields: title\nlimit: 1\nquery: project = %q AND type = Issue", project.Path)
		if !e.GitLabAtLeast(18, 7) {
			harness.ExpectToolError(s, actionSearchGLQL, map[string]any{"glql_yaml": query}, "release 18.7")
			return
		}
		want := []string{fixture.NewIssue(e, project, e.Name("glql-first")).Title, fixture.NewIssue(e, project, e.Name("glql-second")).Title}

		first := harness.Do[search.GLQLOutput](s, actionSearchGLQL, map[string]any{"glql_yaml": query})
		if !first.Success || first.Data.Count != 2 || len(first.Data.Nodes) != 1 || !first.Data.PageInfo.HasNextPage || first.Data.PageInfo.EndCursor == "" {
			e.T.Fatalf("the first page answered %+v, want one of two issues and a cursor to the next", first)
		}
		second := harness.Do[search.GLQLOutput](s, actionSearchGLQL, map[string]any{"glql_yaml": query, "after": first.Data.PageInfo.EndCursor})
		if len(second.Data.Nodes) != 1 || second.Data.PageInfo.HasNextPage {
			e.T.Fatalf("the second page answered %+v, want the last issue and no next page", second)
		}

		got := []string{glqlTitle(first), glqlTitle(second)}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			e.T.Errorf("the two pages answered the titles %v, want %v", got, want)
		}
	})
}
