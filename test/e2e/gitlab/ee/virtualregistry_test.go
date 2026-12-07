// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// virtualregistry_test.go covers the virtual registries of a top-level
// group, a Premium feature: the container and Maven registries with their
// upstreams, the links that order them, their caches, the connection tests
// and the download through a Maven registry; the npm registries, behind a
// flag off by default; and the group's cleanup policy.
//
// Nothing here needs the Internet. A connection test answers success or the
// error GitLab met, both of which are answers; an upstream's URL is stored,
// never fetched, until a download asks it; and the one download asks a
// registry whose only upstream is a local one, so GitLab answers from the
// instance alone.

package ee

import (
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/virtualregistry"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// Upstream URLs the scenarios store. GitLab tests them only when asked and
// fetches through them only on a download, which no scenario sends to them.
const (
	dockerHubURL    = "https://registry-1.docker.io"
	mavenCentralURL = "https://repo.maven.apache.org/maven2"
	// mavenMirrorURL is the URL the test of a stored upstream is given as its
	// override. It must differ from mavenCentralURL once GitLab normalizes it:
	// GitLab compares the override before normalizing, so a spelling of the
	// same address (a trailing slash) is built as a new upstream and refused
	// as a duplicate of the stored one.
	mavenMirrorURL = "https://repo1.maven.org/maven2"
)

// missingCacheEntry is a cache entry identifier GitLab decodes to an entry
// no group holds: base64 of "0 0".
const missingCacheEntry = "MCAw"

// flagNpmVirtualRegistry is the feature flag the npm virtual registries are
// served behind, off by default (ee/config/feature_flags/wip).
const flagNpmVirtualRegistry = "npm_virtual_registry"

// TestVirtualRegistry_Container_RegistryUpstreamsAndCaches creates a
// container virtual registry on every surface, gives it an upstream, tests
// the upstream and a URL, reads, lists and changes both, places the upstream
// in a second registry, moves it and takes it out, empties the caches and
// deletes everything it made, asserting the refusal of a cache entry no
// upstream holds.
func TestVirtualRegistry_Container_RegistryUpstreamsAndCaches(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium)))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e)
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		groupParam := map[string]any{"group_id": group.IDParam()}

		name := e.Name("container")
		registry := harness.Do[virtualregistry.ContainerRegistryOutput](s, actionVRContainerRegistryCreate, map[string]any{
			"group_id": group.IDParam(), "name": name, "description": "pulls through",
		})
		if registry.Name != name || registry.GroupID != group.ID {
			e.T.Errorf("created registry = %+v, want %s in group %d", registry.RegistryFields, name, group.ID)
		}
		registryParam := map[string]any{"registry_id": registry.ID}
		listed := harness.Do[virtualregistry.ContainerRegistryListOutput](s, actionVRContainerRegistryList, groupParam)
		if !slices.ContainsFunc(listed.Registries, func(r virtualregistry.ContainerRegistryOutput) bool { return r.ID == registry.ID }) {
			e.T.Errorf("registries = %+v, want registry %d", listed.Registries, registry.ID)
		}
		harness.DoVoid(s, actionVRContainerRegistryUpdate, withParams(registryParam, map[string]any{"description": "changed"}))
		if got := harness.Do[virtualregistry.ContainerRegistryOutput](s, actionVRContainerRegistryGet, registryParam); got.Description != "changed" {
			e.T.Errorf("description after the update = %q, want changed", got.Description)
		}

		verdict := harness.Do[virtualregistry.UpstreamTestOutput](s, actionVRContainerUpstreamTestURL, map[string]any{"group_id": group.IDParam(), "url": dockerHubURL})
		e.T.Logf("the URL test answered success %t %s", verdict.Success, verdict.Result)

		upstream := harness.Do[virtualregistry.ContainerUpstreamOutput](s, actionVRContainerUpstreamCreate, map[string]any{
			"registry_id": registry.ID, "name": e.Name("hub"), "url": dockerHubURL,
		})
		if upstream.URL != dockerHubURL || upstream.RegistryUpstream == nil || upstream.RegistryUpstream.Position != 1 {
			e.T.Errorf("created upstream = %+v, want the URL at position 1", upstream)
		}
		upstreamParam := map[string]any{"upstream_id": upstream.ID}
		inGroup := harness.Do[virtualregistry.ContainerUpstreamListOutput](s, actionVRContainerUpstreamList, map[string]any{"group_id": group.IDParam(), "upstream_name": upstream.Name})
		if len(inGroup.Upstreams) != 1 || inGroup.Upstreams[0].ID != upstream.ID {
			e.T.Errorf("group upstreams named %s = %+v, want upstream %d", upstream.Name, inGroup.Upstreams, upstream.ID)
		}
		inRegistry := harness.Do[virtualregistry.ContainerRegistryUpstreamListOutput](s, actionVRContainerRegistryUpstreamList, registryParam)
		if len(inRegistry.Upstreams) != 1 || inRegistry.Upstreams[0].ID != upstream.ID {
			e.T.Errorf("registry upstreams = %+v, want upstream %d", inRegistry.Upstreams, upstream.ID)
		}
		harness.DoVoid(s, actionVRContainerUpstreamUpdate, withParams(upstreamParam, map[string]any{"cache_validity_hours": 12}))
		if got := harness.Do[virtualregistry.ContainerUpstreamOutput](s, actionVRContainerUpstreamGet, upstreamParam); got.CacheValidityHours != 12 {
			e.T.Errorf("cache validity after the update = %d, want 12", got.CacheValidityHours)
		}
		verdict = harness.Do[virtualregistry.UpstreamTestOutput](s, actionVRContainerUpstreamTest, upstreamParam)
		e.T.Logf("the upstream test answered success %t %s", verdict.Success, verdict.Result)
		entries := harness.Do[virtualregistry.ContainerCacheEntryListOutput](s, actionVRContainerCacheEntryList, upstreamParam)
		if len(entries.CacheEntries) != 0 {
			e.T.Errorf("cache entries = %+v, want none before a pull", entries.CacheEntries)
		}
		harness.Refused(s, actionVRContainerCacheEntryDelete, map[string]any{"cache_entry_id": missingCacheEntry}, harness.FailureNotFound)

		second := harness.Do[virtualregistry.ContainerRegistryOutput](s, actionVRContainerRegistryCreate, map[string]any{"group_id": group.IDParam(), "name": e.Name("second")})
		link := harness.Do[virtualregistry.ContainerRegistryUpstreamOutput](s, actionVRContainerRegistryUpstreamAdd, map[string]any{"registry_id": second.ID, "upstream_id": upstream.ID})
		if link.RegistryID != second.ID || link.UpstreamID != upstream.ID || link.Position != 1 {
			e.T.Errorf("link = %+v, want upstream %d first in registry %d", link.UpstreamLink, upstream.ID, second.ID)
		}
		harness.DoVoid(s, actionVRContainerRegistryUpstreamMove, map[string]any{"registry_upstream_id": link.ID, "position": 1})
		harness.DoVoid(s, actionVRContainerRegistryUpstreamRemove, map[string]any{"registry_upstream_id": link.ID})

		harness.DoVoid(s, actionVRContainerUpstreamPurgeCache, upstreamParam)
		harness.DoVoid(s, actionVRContainerRegistryPurgeCache, registryParam)
		harness.DoVoid(s, actionVRContainerUpstreamDelete, upstreamParam)
		harness.DoVoid(s, actionVRContainerRegistryDelete, map[string]any{"registry_id": second.ID})
		harness.DoVoid(s, actionVRContainerRegistryDelete, registryParam)
		harness.Refused(s, actionVRContainerRegistryGet, registryParam, harness.FailureNotFound)
	})
}

// TestVirtualRegistry_Maven_RemoteAndLocalUpstreams creates a Maven virtual
// registry on every surface with a remote upstream, tests it three ways,
// reads, lists and changes it, creates a local upstream serving the group's
// own packages in a second registry, downloads a file the group does not
// hold through that registry, and deletes everything it made.
func TestVirtualRegistry_Maven_RemoteAndLocalUpstreams(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium)))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e)
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)

		registry := harness.Do[virtualregistry.MavenRegistryOutput](s, actionVRMavenRegistryCreate, map[string]any{"group_id": group.IDParam(), "name": e.Name("maven")})
		registryParam := map[string]any{"registry_id": registry.ID}
		listed := harness.Do[virtualregistry.MavenRegistryListOutput](s, actionVRMavenRegistryList, map[string]any{"group_id": group.IDParam()})
		if !slices.ContainsFunc(listed.Registries, func(r virtualregistry.MavenRegistryOutput) bool { return r.ID == registry.ID }) {
			e.T.Errorf("registries = %+v, want registry %d", listed.Registries, registry.ID)
		}
		harness.DoVoid(s, actionVRMavenRegistryUpdate, withParams(registryParam, map[string]any{"name": e.Name("renamed")}))

		verdict := harness.Do[virtualregistry.UpstreamTestOutput](s, actionVRMavenUpstreamTestURL, map[string]any{"group_id": group.IDParam(), "url": mavenCentralURL})
		e.T.Logf("the URL test answered success %t %s", verdict.Success, verdict.Result)
		remote := harness.Do[virtualregistry.MavenUpstreamOutput](s, actionVRMavenUpstreamCreate, map[string]any{
			"registry_id": registry.ID, "name": e.Name("central"), "url": mavenCentralURL, "metadata_cache_validity_hours": 6,
		})
		if remote.URL != mavenCentralURL || remote.MetadataCacheValidityHours != 6 || remote.RegistryUpstream == nil {
			e.T.Errorf("created upstream = %+v, want the URL, 6 metadata hours and its place", remote)
		}
		remoteParam := map[string]any{"upstream_id": remote.ID}
		inGroup := harness.Do[virtualregistry.MavenUpstreamListOutput](s, actionVRMavenUpstreamList, map[string]any{"group_id": group.IDParam(), "upstream_name": remote.Name})
		if len(inGroup.Upstreams) != 1 || inGroup.Upstreams[0].ID != remote.ID {
			e.T.Errorf("group upstreams named %s = %+v, want upstream %d", remote.Name, inGroup.Upstreams, remote.ID)
		}
		harness.DoVoid(s, actionVRMavenUpstreamUpdate, withParams(remoteParam, map[string]any{"description": "central"}))
		if got := harness.Do[virtualregistry.MavenUpstreamOutput](s, actionVRMavenUpstreamGet, remoteParam); got.Description != "central" {
			e.T.Errorf("description after the update = %q, want central", got.Description)
		}
		verdict = harness.Do[virtualregistry.UpstreamTestOutput](s, actionVRMavenUpstreamTestStored, remoteParam)
		e.T.Logf("the stored test answered success %t %s", verdict.Success, verdict.Result)
		verdict = harness.Do[virtualregistry.UpstreamTestOutput](s, actionVRMavenUpstreamTest, withParams(remoteParam, map[string]any{"url": mavenMirrorURL}))
		e.T.Logf("the override test answered success %t %s", verdict.Success, verdict.Result)
		entries := harness.Do[virtualregistry.MavenCacheEntryListOutput](s, actionVRMavenCacheEntryList, remoteParam)
		if len(entries.CacheEntries) != 0 {
			e.T.Errorf("cache entries = %+v, want none before a download", entries.CacheEntries)
		}
		harness.Refused(s, actionVRMavenCacheEntryDelete, map[string]any{"cache_entry_id": missingCacheEntry}, harness.FailureNotFound)

		second := harness.Do[virtualregistry.MavenRegistryOutput](s, actionVRMavenRegistryCreate, map[string]any{"group_id": group.IDParam(), "name": e.Name("local")})
		local := harness.Do[virtualregistry.MavenUpstreamOutput](s, actionVRMavenLocalUpstreamCreate, map[string]any{
			"registry_id": second.ID, "name": e.Name("ours"), "local_group_id": group.ID,
		})
		if local.LocalGroupID == nil || *local.LocalGroupID != group.ID {
			e.T.Errorf("local upstream = %+v, want group %d", local, group.ID)
		}
		localParam := map[string]any{"upstream_id": local.ID}
		harness.DoVoid(s, actionVRMavenLocalUpstreamUpdate, withParams(localParam, map[string]any{"metadata_cache_validity_hours": 2}))
		if got := harness.Do[virtualregistry.MavenUpstreamOutput](s, actionVRMavenLocalUpstreamGet, localParam); got.MetadataCacheValidityHours != 2 {
			e.T.Errorf("metadata validity after the update = %d, want 2", got.MetadataCacheValidityHours)
		}
		harness.Refused(s, actionVRMavenDownload, map[string]any{"registry_id": second.ID, "path": "com/example/absent/1.0/absent-1.0.pom"}, harness.FailureNotFound)

		link := harness.Do[virtualregistry.MavenRegistryUpstreamOutput](s, actionVRMavenRegistryUpstreamAdd, map[string]any{"registry_id": registry.ID, "local_upstream_id": local.ID})
		if link.LocalUpstreamID == nil || *link.LocalUpstreamID != local.ID || link.Position != 2 {
			e.T.Errorf("link = %+v, want local upstream %d second", link.MavenUpstreamLink, local.ID)
		}
		order := harness.Do[virtualregistry.MavenRegistryUpstreamListOutput](s, actionVRMavenRegistryUpstreamList, registryParam)
		if len(order.Upstreams) != 2 {
			e.T.Errorf("registry upstreams = %+v, want the remote and the local one", order.Upstreams)
		}
		harness.DoVoid(s, actionVRMavenRegistryUpstreamMove, map[string]any{"registry_upstream_id": link.ID, "position": 1})
		if got := harness.Do[virtualregistry.MavenRegistryOutput](s, actionVRMavenRegistryGet, registryParam); len(got.RegistryUpstreams) != 2 ||
			got.RegistryUpstreams[0].LocalUpstreamID == nil {
			e.T.Errorf("places after the move = %+v, want the local upstream first", got.RegistryUpstreams)
		}
		harness.DoVoid(s, actionVRMavenRegistryUpstreamRemove, map[string]any{"registry_upstream_id": link.ID})

		harness.DoVoid(s, actionVRMavenUpstreamPurgeCache, remoteParam)
		harness.DoVoid(s, actionVRMavenRegistryPurgeCache, registryParam)
		harness.DoVoid(s, actionVRMavenLocalUpstreamDelete, localParam)
		harness.DoVoid(s, actionVRMavenUpstreamDelete, remoteParam)
		harness.DoVoid(s, actionVRMavenRegistryDelete, map[string]any{"registry_id": second.ID})
		harness.DoVoid(s, actionVRMavenRegistryDelete, registryParam)
	})
}

// TestVirtualRegistry_Npm_RegistryLife turns the npm virtual registry flag
// on, then on every surface creates, reads, lists, renames, purges and
// deletes an npm registry, and asserts the refusals of an upstream, a link
// and a cache entry none of which exist, since no route this release mounts
// creates an npm upstream. A flag this GitLab does not define belongs to a
// release the npm registries predate, and the scenario logs it and stops.
func TestVirtualRegistry_Npm_RegistryLife(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin, harness.Tier(edition.Premium)), harness.Locks(harness.LockInstanceGlobal))

	if !fixture.FeatureDefined(e, flagNpmVirtualRegistry) {
		e.T.Logf("this GitLab does not define %s, so the npm virtual registries are not in this release", flagNpmVirtualRegistry)
		return
	}
	fixture.PinFeature(e, flagNpmVirtualRegistry, true)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e)
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)

		registry := harness.Do[virtualregistry.NpmRegistryOutput](s, actionVRNpmRegistryCreate, map[string]any{"group_id": group.IDParam(), "name": e.Name("npm")})
		registryParam := map[string]any{"registry_id": registry.ID}
		listed := harness.Do[virtualregistry.NpmRegistryListOutput](s, actionVRNpmRegistryList, map[string]any{"group_id": group.IDParam()})
		if !slices.ContainsFunc(listed.Registries, func(r virtualregistry.NpmRegistryOutput) bool { return r.ID == registry.ID }) {
			e.T.Errorf("registries = %+v, want registry %d", listed.Registries, registry.ID)
		}
		harness.DoVoid(s, actionVRNpmRegistryUpdate, withParams(registryParam, map[string]any{"description": "npm"}))
		if got := harness.Do[virtualregistry.NpmRegistryOutput](s, actionVRNpmRegistryGet, registryParam); got.Description != "npm" {
			e.T.Errorf("description after the update = %q, want npm", got.Description)
		}
		harness.Refused(s, actionVRNpmRegistryUpstreamAdd, map[string]any{"registry_id": registry.ID, "upstream_id": missingID}, harness.FailureNotFound)
		harness.Refused(s, actionVRNpmRegistryUpstreamMove, map[string]any{"registry_upstream_id": missingID, "position": 1}, harness.FailureNotFound)
		harness.Refused(s, actionVRNpmRegistryUpstreamRemove, map[string]any{"registry_upstream_id": missingID}, harness.FailureNotFound)
		harness.Refused(s, actionVRNpmCacheEntryList, map[string]any{"upstream_id": missingID}, harness.FailureNotFound)
		harness.Refused(s, actionVRNpmCacheEntryDelete, map[string]any{"cache_entry_id": missingCacheEntry}, harness.FailureNotFound)
		harness.DoVoid(s, actionVRNpmRegistryPurgeCache, registryParam)
		harness.DoVoid(s, actionVRNpmRegistryDelete, registryParam)
	})
}

// TestVirtualRegistry_CleanupPolicy_Life reads a group's absent cleanup
// policy on every surface, creates it disabled, changes its cadence and
// deletes it.
func TestVirtualRegistry_CleanupPolicy_Life(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium)))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e)
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		groupParam := map[string]any{"group_id": group.IDParam()}

		harness.Refused(s, actionVRCleanupPolicyGet, groupParam, harness.FailureNotFound)
		created := harness.Do[virtualregistry.CleanupPolicyOutput](s, actionVRCleanupPolicyCreate, withParams(groupParam, map[string]any{
			"enabled": false, "cadence": 7, "keep_n_days_after_download": 30,
		}))
		if created.GroupID != group.ID || created.Enabled || created.Cadence != 7 || created.KeepNDaysAfterDownload != 30 {
			e.T.Errorf("created policy = %+v, want a disabled weekly one keeping 30 days", created)
		}
		updated := harness.Do[virtualregistry.CleanupPolicyOutput](s, actionVRCleanupPolicyUpdate, withParams(groupParam, map[string]any{"cadence": 14}))
		if updated.Cadence != 14 || updated.KeepNDaysAfterDownload != 30 {
			e.T.Errorf("updated policy = %+v, want cadence 14 and the retention kept", updated)
		}
		if got := harness.Do[virtualregistry.CleanupPolicyOutput](s, actionVRCleanupPolicyGet, groupParam); got.Cadence != 14 {
			e.T.Errorf("read policy = %+v, want cadence 14", got)
		}
		harness.DoVoid(s, actionVRCleanupPolicyDelete, groupParam)
		harness.Refused(s, actionVRCleanupPolicyGet, groupParam, harness.FailureNotFound)
	})
}
