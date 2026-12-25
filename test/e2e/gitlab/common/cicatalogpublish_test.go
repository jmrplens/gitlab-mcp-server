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
	"time"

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
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("cicat-pub"))
		project := fixture.NewProject(e, fixture.WithNamePrefix("cicat-pub"), fixture.InGroup(group))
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
		assertCatalogFindsThePublishedVersion(e, s, group, project)

		if !e.GitLabAtLeast(19, 7) {
			harness.ExpectToolError(s, actionCICatalogPublish, params, "already been published")
			return
		}
		if again := harness.Do[cicatalog.PublishOutput](s, actionCICatalogPublish, params); again.CatalogURL != published.CatalogURL {
			e.T.Errorf("a second publish answered catalog_url %q, want the version published first, %q", again.CatalogURL, published.CatalogURL)
		}
	})
}

// assertCatalogFindsThePublishedVersion reads the published version by its
// name and finds its resource through the list's group filter: the group
// holds one catalog resource, so the filter answers that one alone where the
// unfiltered catalog answers every resource of the instance. The read waits,
// since a background job writes the index it consults. GitLab takes the
// group filter from 19.0.
func assertCatalogFindsThePublishedVersion(e *harness.Env, s *harness.Session, group fixture.Group, project fixture.Project) {
	e.T.Helper()
	got := harness.Eventually[cicatalog.GetOutput](s, actionCICatalogGet,
		map[string]any{"full_path": project.Path, "version": catalogPublishVersion},
		2*time.Second, 60*time.Second, func(out cicatalog.GetOutput) bool { return len(out.Resource.Versions) == 1 })
	if version := got.Resource.Versions[0]; version.Name != catalogPublishVersion {
		e.T.Errorf("ci_catalog.get of version %s answered version %q", catalogPublishVersion, version.Name)
	}
	if !e.GitLabAtLeast(19, 0) {
		return
	}
	found := harness.Do[cicatalog.GetOutput](s, actionCICatalogGet,
		map[string]any{"full_path": project.Path, "version_search": catalogPublishVersion[:2]})
	if len(found.Resource.Versions) != 1 || found.Resource.Versions[0].Name != catalogPublishVersion {
		e.T.Errorf("ci_catalog.get searching %q answered versions %+v, want %s alone", catalogPublishVersion[:2], found.Resource.Versions, catalogPublishVersion)
	}
	listed := harness.Do[cicatalog.ListOutput](s, actionCICatalogList, map[string]any{
		"group_ids": []int64{group.ID}, "scope": "NAMESPACES", "min_access_level": "MAINTAINER",
	})
	if len(listed.Resources) != 1 || listed.Resources[0].FullPath != project.Path {
		e.T.Errorf("ci_catalog.list in group %s answered %+v, want the one resource %s", group.Path, listed.Resources, project.Path)
	}
}
