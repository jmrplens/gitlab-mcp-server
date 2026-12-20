// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// cicatalogpublish_test.go covers the publish of a component project's
// release as a version of the CI/CD Catalog on every surface: a release made
// before the project became a catalog resource, published by its tag, and what
// a second publish of the same release answers.

package common

import (
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/cicatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// catalogPublishVersion is the tag the scenario releases and publishes. A
// catalog version is named by a semantic version, and each surface publishes
// from a project of its own, so the one name serves all three.
const catalogPublishVersion = "1.0.0"

// TestCICatalog_Publish_ReleaseMadeBeforeTheResource publishes, on each
// surface, a release its project carried before it became a catalog resource,
// and publishes the same release again: up to GitLab 19.6 that is refused, and
// from 19.7 it answers the version already published, since the flag
// ci_release_cli_catalog_publish_option is off.
//
// The order is what makes the publish reachable without a runner: GitLab
// publishes a release created on a project that is already a catalog
// resource as it creates it, so the release is made first, on a commit that
// holds a component, and the project is marked a catalog resource after.
// The fixture project carries the description and the README.md GitLab asks
// of a catalog resource. The token's user creates the release, which GitLab
// requires of the publisher too.
//
// The dynamic and individual surfaces publish with no metadata, which asks
// GitLab to read the component from the repository; the meta surface hands
// GitLab the component itself, which is what the CLI tools send.
func TestCICatalog_Publish_ReleaseMadeBeforeTheResource(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("cicat-pub"))
		fixture.CommitFile(e, project, project.DefaultBranch, "templates/hello.yml", catalogComponent, "Add component")

		if _, _, err := e.Client().GL().Tags.CreateTag(project.ID, &gl.CreateTagOptions{
			TagName: new(catalogPublishVersion), Ref: new(project.DefaultBranch),
		}, gl.WithContext(e.Ctx)); err != nil {
			e.T.Fatalf("creating tag %s for the catalog release: %v", catalogPublishVersion, err)
		}
		if _, _, err := e.Client().GL().Releases.CreateRelease(project.ID, &gl.CreateReleaseOptions{
			TagName: new(catalogPublishVersion), Name: new("Release " + catalogPublishVersion),
		}, gl.WithContext(e.Ctx)); err != nil {
			e.T.Fatalf("creating the release on tag %s: %v", catalogPublishVersion, err)
		}
		if !markCatalogResource(e, project) {
			return
		}

		params := map[string]any{"project_id": project.IDParam(), "version": catalogPublishVersion}
		if surface == harness.SurfaceMeta {
			params["metadata"] = map[string]any{"components": []any{map[string]any{
				"name":           "hello",
				"spec":           map[string]any{"inputs": map[string]any{"stage": map[string]any{"default": "test"}}},
				"component_type": "template",
			}}}
		}
		published := harness.Do[cicatalog.PublishOutput](s, actionCICatalogPublish, params)
		if want := "/explore/catalog/" + project.Path; !strings.HasSuffix(published.CatalogURL, want) {
			e.T.Errorf("ci_catalog.publish answered catalog_url %q, want the catalog page ending %q", published.CatalogURL, want)
		}

		if !e.GitLabAtLeast(19, 7) {
			harness.ExpectToolError(s, actionCICatalogPublish, params, "already been published")
			return
		}
		if again := harness.Do[cicatalog.PublishOutput](s, actionCICatalogPublish, params); again.CatalogURL != published.CatalogURL {
			e.T.Errorf("a second publish answered catalog_url %q, want the version published first, %q", again.CatalogURL, published.CatalogURL)
		}
	})
}
