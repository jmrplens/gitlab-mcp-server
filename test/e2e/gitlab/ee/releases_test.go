// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// releases_test.go covers the collection of a release's evidence, which
// GitLab serves to Premium and Ultimate: queued for a release that exists,
// and refused for a tag that carries none.

package ee

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// releaseEvidenceFixture is a project with one release to collect evidence
// for.
type releaseEvidenceFixture struct {
	project fixture.Project
	release fixture.Release
}

// buildReleaseEvidenceFixture creates the project and the release, straight
// in GitLab: the release actions have a scenario of their own.
func buildReleaseEvidenceFixture(e *harness.Env) releaseEvidenceFixture {
	project := fixture.NewProject(e, fixture.WithNamePrefix("release-evidence"))
	return releaseEvidenceFixture{project: project, release: fixture.NewRelease(e, project, "v-evidence")}
}

// TestRelease_EvidenceCreate_QueuesTheCollection asks for a new evidence of a
// release on every surface and asserts the collection was queued, then that
// a tag with no release is refused with the hint that names the release
// listing. GitLab collects the evidence in a background job, so the scenario
// does not wait for it to appear on the release.
func TestRelease_EvidenceCreate_QueuesTheCollection(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium)))

	harness.SurfacesWith(e, buildReleaseEvidenceFixture, func(e *harness.Env, surface harness.Surface, f releaseEvidenceFixture) {
		s := e.On(surface)
		params := map[string]any{"project_id": f.project.IDParam(), "tag_name": f.release.TagName}

		queued := harness.Do[toolutil.VoidOutput](s, actionReleaseEvidenceCreate, params)
		if queued.Status != "success" || !strings.Contains(queued.Message, f.release.TagName) {
			e.T.Errorf("evidence create answered %+v, want a success naming %s", queued, f.release.TagName)
		}

		refused := harness.ExpectToolError(s, actionReleaseEvidenceCreate, withParams(params, map[string]any{
			"tag_name": e.Name("v-no-release"),
		}), "release.list")
		e.T.Logf("a tag with no release is refused: %s", firstLine(refused))
	})
}
