// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// semanticsearch_test.go covers a project's semantic code search on every
// surface, on an instance with no code embeddings index.

package ee

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestSemanticCodeSearch_NoEmbeddingsIndex_IsRefusedWithWhatItNeeds asks a
// project of each surface's own a natural language question about its code,
// with every optional param, and holds the refusal to the hint that names
// what the search needs.
//
// The search needs a GitLab Duo add-on and the code embeddings index an
// administrator sets up (ActiveContext over Elasticsearch or OpenSearch, with
// the AI Gateway), which no Docker instance has. GitLab answers such an
// instance 404, and so does a release older than 18.11, which mounts no
// route. The request still reaches GitLab with every param, which is what
// the scenario proves; the answer of a configured instance is the unit suite's.
func TestSemanticCodeSearch_NoEmbeddingsIndex_IsRefusedWithWhatItNeeds(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("semantic"))

		harness.ExpectToolError(s, actionSearchSemanticCode, map[string]any{
			"project_id": project.IDParam(), "query": "where the README is written",
			"directory_path": "docs/", "knn": 10, "limit": 5,
		}, "GitLab Duo add-on")
	})
}
