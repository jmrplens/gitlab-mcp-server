// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// releases_test.go covers a release through the server: the tag it stands
// on, its lifecycle, the asset links it carries, one at a time and in a
// batch, and the download of an asset by its direct asset path.

package common

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/releaselinks"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/releases"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// releaseAssetFixture is a release with one asset link that carries a direct
// asset path, pointing at a file of the project's own repository.
type releaseAssetFixture struct {
	project fixture.Project
	release fixture.Release
	// content is what the linked file holds, which the download returns.
	content string
}

// releaseAssetPath is the direct asset path the fixture's link is given.
const releaseAssetPath = "/dist/asset.txt"

// buildReleaseAssetFixture commits a file, cuts a release on the commit and
// links the file to the release under releaseAssetPath. The link points at
// the file's raw read in the instance's own API, so the redirect GitLab
// answers the download with stays on the instance and the token goes with
// it. The link is created straight in GitLab: what this scenario is about is
// the download, and the link actions have a scenario of their own.
func buildReleaseAssetFixture(e *harness.Env) releaseAssetFixture {
	project := fixture.NewProject(e, fixture.WithNamePrefix("release-asset"))
	content := "release asset of " + e.RunID() + "\n"
	fixture.CommitFile(e, project, project.DefaultBranch, "dist/asset.txt", content, "chore: the file a release links")
	release := fixture.NewRelease(e, project, "v-asset")
	raw := e.Client().GL().BaseURL().String() + fmt.Sprintf("projects/%d/repository/files/%s/raw?ref=%s",
		project.ID, url.PathEscape("dist/asset.txt"), url.QueryEscape(project.DefaultBranch))
	if _, _, err := e.Client().GL().ReleaseLinks.CreateReleaseLink(project.ID, release.TagName, &gl.CreateReleaseLinkOptions{
		Name:            new("asset.txt"),
		URL:             new(raw),
		DirectAssetPath: new(releaseAssetPath),
	}, gl.WithContext(e.Ctx)); err != nil {
		e.T.Fatalf("linking %s to release %s of project %d: %v", raw, release.TagName, project.ID, err)
	}
	return releaseAssetFixture{project: project, release: release, content: content}
}

// TestRelease_AssetDownload_ReturnsTheLinkedFile downloads a release asset by
// its direct asset path on every surface, through the redirect GitLab answers
// with, and asserts the bytes are the linked file's, then asserts a path no
// link carries is refused with the hint that names the link listing.
func TestRelease_AssetDownload_ReturnsTheLinkedFile(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildReleaseAssetFixture, func(e *harness.Env, surface harness.Surface, f releaseAssetFixture) {
		s := e.On(surface)
		params := map[string]any{"project_id": f.project.IDParam(), "tag_name": f.release.TagName}

		got := harness.Do[releases.AssetDownloadOutput](s, actionReleaseAssetDownload, withParams(params, map[string]any{
			"direct_asset_path": releaseAssetPath,
		}))
		content, err := base64.StdEncoding.DecodeString(got.ContentBase64)
		if err != nil || string(content) != f.content || got.SizeBytes != len(f.content) || got.DirectAssetPath != releaseAssetPath {
			e.T.Errorf("asset download answered %+v (content %q, %v), want the %d bytes of %s", got, content, err, len(f.content), releaseAssetPath)
		}

		refused := harness.ExpectToolError(s, actionReleaseAssetDownload, withParams(params, map[string]any{
			"direct_asset_path": "/dist/no-such-asset.txt",
		}), "release.link_list")
		e.T.Logf("a path no link carries is refused: %s", firstLine(refused))
	})
}

// releaseTagNames returns the tag names of a release listing.
func releaseTagNames(listed []releases.Output) []string {
	names := make([]string, 0, len(listed))
	for _, release := range listed {
		names = append(names, release.TagName)
	}
	return names
}

// releaseLinkIDs returns the identifiers of a release link listing.
func releaseLinkIDs(listed []releaselinks.Output) []int64 {
	ids := make([]int64, 0, len(listed))
	for _, link := range listed {
		ids = append(ids, link.ID)
	}
	return ids
}

// releaseLinkLifecycle adds an asset link to a release, finds it in the
// listing, reads and renames it, adds two more links in one batch, deletes
// the first and asserts the listing is left with the batch's two.
func releaseLinkLifecycle(e *harness.Env, s *harness.Session, release map[string]any, tag string) {
	e.T.Helper()

	linkURL := "https://example.com/releases/" + tag + "/binary-linux-amd64"
	link := harness.Do[releaselinks.Output](s, actionReleaseLinkCreate, withParams(release, map[string]any{
		"name": "binary-linux-amd64", "url": linkURL, "link_type": "package",
	}))
	if link.ID == 0 || link.Name != "binary-linux-amd64" || link.URL != linkURL || link.LinkType != "package" {
		e.T.Fatalf("release link create answered %+v, want a package link to %s with an ID", link, linkURL)
	}
	byLink := withParams(release, map[string]any{"link_id": link.ID})

	links := harness.Do[releaselinks.ListOutput](s, actionReleaseLinkList, release)
	if !containsID(releaseLinkIDs(links.Links), link.ID) {
		e.T.Errorf("the link listing of %s does not hold %d: %v", tag, link.ID, releaseLinkIDs(links.Links))
	}
	linkGot := harness.Do[releaselinks.Output](s, actionReleaseLinkGet, byLink)
	if linkGot.ID != link.ID || linkGot.Name != link.Name {
		e.T.Errorf("release link get answered %+v, want link %d %q", linkGot, link.ID, link.Name)
	}
	linkUpdated := harness.Do[releaselinks.Output](s, actionReleaseLinkUpdate, withParams(byLink, map[string]any{"name": "binary-linux-amd64-renamed"}))
	if linkUpdated.ID != link.ID || linkUpdated.Name != "binary-linux-amd64-renamed" {
		e.T.Errorf("release link update answered %+v, want link %d renamed", linkUpdated, link.ID)
	}

	// The second batch link carries a direct asset path, which the dynamic
	// surface used to delete from every batch entry before the handler saw
	// it, so the link was created without its permalink (issue 1326).
	batch := harness.Do[releaselinks.CreateBatchOutput](s, actionReleaseLinkCreateBatch, withParams(release, map[string]any{
		"links": []map[string]any{
			{"name": "batch-one", "url": "https://example.com/releases/" + tag + "/batch-one.zip"},
			{"name": "batch-two", "url": "https://example.com/releases/" + tag + "/batch-two.zip", "direct_asset_path": "/batch-two.zip"},
		},
	}))
	if len(batch.Created) != 2 {
		e.T.Errorf("release link create batch answered %+v, want the two links created", batch)
	}
	permalink := "/-/releases/" + tag + "/downloads/batch-two.zip"
	if !slices.ContainsFunc(batch.Created, func(link releaselinks.Output) bool {
		return link.Name == "batch-two" && strings.HasSuffix(link.DirectAssetURL, permalink)
	}) {
		e.T.Errorf("release link create batch answered %+v, want batch-two with a direct asset URL ending in %s", batch.Created, permalink)
	}

	// An empty direct asset path removes it, which GitLab does only on null,
	// so the link goes back to answering with its own URL. The update used
	// to drop the empty value and report success with the permalink still in
	// place (issue 1306). GitLab updates a link only when the request carries
	// its name or its URL, so the current name goes beside the removal.
	if index := slices.IndexFunc(batch.Created, func(link releaselinks.Output) bool { return link.Name == "batch-two" }); index >= 0 {
		second := withParams(release, map[string]any{"link_id": batch.Created[index].ID})
		updated := harness.Do[releaselinks.Output](s, actionReleaseLinkUpdate, withParams(second, map[string]any{"name": "batch-two", "direct_asset_path": ""}))
		cleared := harness.Do[releaselinks.Output](s, actionReleaseLinkGet, second)
		assertOwnURL := func(call string, out releaselinks.Output) {
			if strings.HasSuffix(out.DirectAssetURL, permalink) || out.DirectAssetURL != out.URL {
				e.T.Errorf("release link %s after removing the direct asset path answered %+v, want the link's own URL as its direct asset URL", call, out)
			}
		}
		assertOwnURL("update", updated)
		assertOwnURL("get", cleared)
	}

	linkDeleted := harness.Do[releaselinks.Output](s, actionReleaseLinkDelete, byLink)
	if linkDeleted.ID != link.ID {
		e.T.Errorf("release link delete answered %+v, want link %d", linkDeleted, link.ID)
	}
	remaining := harness.Do[releaselinks.ListOutput](s, actionReleaseLinkList, release)
	if containsID(releaseLinkIDs(remaining.Links), link.ID) || len(remaining.Links) != 2 {
		e.T.Errorf("the link listing after the delete holds %v, want the two batch links and not %d", releaseLinkIDs(remaining.Links), link.ID)
	}
}

// releaseMilestonesByID puts a milestone on a release by its ID and takes it
// off again with an empty list.
func releaseMilestonesByID(e *harness.Env, s *harness.Session, release map[string]any, milestone fixture.Milestone) {
	e.T.Helper()
	attached := harness.Do[releases.Output](s, actionReleaseUpdate, withParams(release, map[string]any{"milestone_ids": []int64{milestone.ID}}))
	if len(attached.Milestones) != 1 || attached.Milestones[0].ID != milestone.ID {
		e.T.Errorf("release update answered the milestones %+v, want %d alone", attached.Milestones, milestone.ID)
	}
	detached := harness.Do[releases.Output](s, actionReleaseUpdate, withParams(release, map[string]any{"milestone_ids": []int64{}}))
	if len(detached.Milestones) != 0 {
		e.T.Errorf("release update answered the milestones %+v after an empty list, want none", detached.Milestones)
	}
}

// TestRelease_Lifecycle_CreateGetUpdateListLinksDelete tags a shared
// project per surface, creates a release on the tag, reads and lists it,
// changes its description, adds an asset link and reads, lists, renames and
// deletes it, adds two links in one batch, deletes the release and asserts
// the read afterwards is refused as not found and the update with the hint
// that a tag with no release is refused like a missing role.
//
// Replaces: TestIndividual_Releases, TestMeta_Releases, TestMeta_ReleaseLinksExtended
func TestRelease_Lifecycle_CreateGetUpdateListLinksDelete(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("releases"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		tag := createTag(e, s, project, e.Name("v1.0.0"))
		params := map[string]any{"project_id": project.IDParam(), "tag_name": tag.Name}
		title := "e2e release " + tag.Name

		created := harness.Do[releases.Output](s, actionReleaseCreate, withParams(params, map[string]any{"name": title, "description": "automated e2e release"}))
		if created.TagName != tag.Name || created.Name != title {
			e.T.Fatalf("release create answered %+v, want %q on %s", created, title, tag.Name)
		}
		got := harness.Do[releases.Output](s, actionReleaseGet, params)
		if got.TagName != tag.Name || got.Name != title || got.Description != "automated e2e release" {
			e.T.Errorf("release get answered %+v, want %q on %s with its description", got, title, tag.Name)
		}
		updated := harness.Do[releases.Output](s, actionReleaseUpdate, withParams(params, map[string]any{"description": "updated e2e release"}))
		if updated.TagName != tag.Name || updated.Description != "updated e2e release" || updated.Name != title {
			e.T.Errorf("release update answered %+v, want the release %q on %s with the new description", updated, title, tag.Name)
		}
		// An update of the release date alone used to send the title and the
		// notes as null, which GitLab stores: the notes were erased and the
		// title fell back to the tag (issue 1305).
		redated := harness.Do[releases.Output](s, actionReleaseUpdate, withParams(params, map[string]any{"released_at": "2026-01-15T10:00:00Z"}))
		reread := harness.Do[releases.Output](s, actionReleaseGet, params)
		assertKept := func(call string, out releases.Output) {
			if out.Name != title || out.Description != "updated e2e release" {
				e.T.Errorf("release %s after a date-only update reads name %q and notes %q, want %q and %q",
					call, out.Name, out.Description, title, "updated e2e release")
			}
		}
		assertKept("update", redated)
		assertKept("get", reread)
		listed := harness.Do[releases.ListOutput](s, actionReleaseList, map[string]any{"project_id": project.IDParam()})
		if !slices.Contains(releaseTagNames(listed.Releases), tag.Name) {
			e.T.Errorf("the release listing does not hold %s: %v", tag.Name, releaseTagNames(listed.Releases))
		}

		older := harness.Do[releases.ListOutput](s, actionReleaseList, map[string]any{"project_id": project.IDParam(), "updated_before": "2001-01-01"})
		if len(older.Releases) != 0 {
			e.T.Errorf("the releases last updated before 2001 are %v, want none", releaseTagNames(older.Releases))
		}
		rendered := harness.Do[releases.Output](s, actionReleaseGet, withParams(params, map[string]any{"include_html_description": true}))
		if !strings.Contains(rendered.DescriptionHTML, "updated e2e release") {
			e.T.Errorf("release get answered the rendered notes %q, want the description in them", rendered.DescriptionHTML)
		}
		releaseMilestonesByID(e, s, params, fixture.NewMilestone(e, project, "release"))

		releaseLinkLifecycle(e, s, params, tag.Name)

		deleted := harness.Do[releases.Output](s, actionReleaseDelete, params)
		if deleted.TagName != tag.Name {
			e.T.Errorf("release delete answered %+v, want the release on %s", deleted, tag.Name)
		}
		refused := harness.Refused(s, actionReleaseGet, params, harness.FailureNotFound)
		e.T.Logf("the read after the delete is refused: %s", firstLine(refused))
		// The update authorizes the release before it looks for it, so GitLab
		// answers a tag that has none with a 403 rather than a 404.
		harness.ExpectToolError(s, actionReleaseUpdate, withParams(params, map[string]any{"name": title}), "a tag that has no release")
	})
}
