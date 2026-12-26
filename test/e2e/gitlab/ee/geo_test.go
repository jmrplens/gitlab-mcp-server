// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// geo_test.go covers the Geo site actions on an instance with no Geo
// deployment: a disabled secondary site can still be created, read, listed,
// edited, repaired and deleted, and the status actions answer what a site
// that never reported gives, an empty status list and a not-found for the
// site's own status. The GraphQL proxy answers the same way: a query GitLab
// has no running site to forward to.

package ee

import (
	"context"
	"net/http"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/geo"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// geoSiteURL is the address the fixture site claims to be at. Nothing ever
// connects to it: the site is created disabled.
const geoSiteURL = "https://geo-secondary.example.com/"

// geoRepositoryCapacity is the value the edit changes the site's backfill
// capacity to, which is read back as the proof the edit happened.
const geoRepositoryCapacity = int64(11)

// geoBlobDownloadTimeout and geoMismatchThreshold are values no site starts
// with, so reading them back proves the edit applied them.
const (
	geoBlobDownloadTimeout = int64(1234)
	geoMismatchThreshold   = int64(7)
)

// geoProxyQuery is the read the proxy scenario sends: the name of the Geo
// node the queried site runs as, the smallest query a secondary answers.
const geoProxyQuery = "{ geoNode { name } }"

// geoAbsentSiteOffset is added to a created site's ID to name a site that does
// not exist, since the IDs are a sequence and the scenario creates one site.
const geoAbsentSiteOffset = int64(1_000_000)

// geoSiteIDs lists the IDs of a site listing.
func geoSiteIDs(sites []geo.Output) []int64 {
	ids := make([]int64, 0, len(sites))
	for _, site := range sites {
		ids = append(ids, site.ID)
	}
	return ids
}

// TestGeo_DisabledSecondarySite_Lifecycle walks one disabled site per
// surface through create, get, list, edit, the two status reads, repair and
// delete. Geo is an administrator's, so the run's token must be one.
//
// Replaces: TestMeta_Geo
func TestGeo_DisabledSecondarySite_Lifecycle(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		name := e.Name("geo")

		before := harness.Do[geo.ListOutput](s, actionGeoList, nil)
		e.T.Logf("%d Geo site(s) before the create", len(before.Sites))

		created := harness.Do[geo.Output](s, actionGeoCreate, map[string]any{
			"name": name, "url": geoSiteURL, "internal_url": geoSiteURL, "enabled": false,
		})
		if created.ID == 0 || created.Name != name || created.Enabled {
			e.T.Fatalf("create answered %+v, want a disabled site named %q with an ID", created, name)
		}
		e.Defer("geo site "+name, func(ctx context.Context) error {
			_, err := e.Client().GL().GeoSites.DeleteGeoSite(created.ID, gl.WithContext(ctx))
			if err != nil && !fixture.IsStatus(err, http.StatusNotFound) {
				return err
			}
			return nil
		})

		got := harness.Do[geo.Output](s, actionGeoGet, map[string]any{"id": created.ID})
		if got.ID != created.ID || got.Name != name {
			e.T.Errorf("get answered %+v, want site %d named %q", got, created.ID, name)
		}

		listed := harness.Do[geo.ListOutput](s, actionGeoList, nil)
		if !containsID(geoSiteIDs(listed.Sites), created.ID) {
			e.T.Errorf("the listing does not hold the created site %d: %v", created.ID, geoSiteIDs(listed.Sites))
		}

		edited := harness.Do[geo.Output](s, actionGeoEdit, map[string]any{
			"id": created.ID, "name": name + "-updated", "repos_max_capacity": geoRepositoryCapacity,
			"sync_object_storage": true, "blob_download_timeout": geoBlobDownloadTimeout, "checksum_mismatch_report_threshold": geoMismatchThreshold,
		})
		assertGeoSettings(e, edited)
		if edited.ID != created.ID || edited.Name != name+"-updated" || edited.ReposMaxCapacity != geoRepositoryCapacity {
			e.T.Errorf("edit answered %+v, want site %d renamed to %q with repos_max_capacity %d", edited, created.ID, name+"-updated", geoRepositoryCapacity)
		}

		statuses := harness.Do[geo.ListStatusOutput](s, actionGeoListStatus, nil)
		e.T.Logf("%d Geo status(es) reported", len(statuses.Statuses))

		// A site that never ran has reported nothing, and the read of its
		// status says so rather than answering an empty one.
		refused := harness.Refused(s, actionGeoGetStatus, map[string]any{"id": created.ID}, harness.FailureNotFound)
		assertMentions(e, "the status of a site that never reported", refused, "reported status", "geo.list")

		repaired := harness.Do[geo.Output](s, actionGeoRepair, map[string]any{"id": created.ID})
		if repaired.ID != created.ID {
			e.T.Errorf("repair answered site %d, want %d", repaired.ID, created.ID)
		}

		harness.DoVoid(s, actionGeoDelete, map[string]any{"id": created.ID})
		gone := harness.Do[geo.ListOutput](s, actionGeoList, nil)
		if containsID(geoSiteIDs(gone.Sites), created.ID) {
			e.T.Errorf("the listing still holds site %d after its delete", created.ID)
		}
	})
}

// assertGeoSettings holds an edited site to the settings client-go's options
// do not carry, each from the release that reads it.
func assertGeoSettings(e *harness.Env, edited geo.Output) {
	e.T.Helper()
	if !edited.SyncObjectStorage {
		e.T.Errorf("edit answered sync_object_storage off after turning it on")
	}
	if e.GitLabAtLeast(18, 10) && edited.BlobDownloadTimeout != geoBlobDownloadTimeout {
		e.T.Errorf("edit answered blob_download_timeout %d, want %d", edited.BlobDownloadTimeout, geoBlobDownloadTimeout)
	}
	if e.GitLabAtLeast(19, 3) && edited.ChecksumMismatchReportThreshold != geoMismatchThreshold {
		e.T.Errorf("edit answered checksum_mismatch_report_threshold %d, want %d", edited.ChecksumMismatchReportThreshold, geoMismatchThreshold)
	}
}

// TestGeo_ProxyGraphQL_AnswersWhatAnInstanceWithoutGeoCan drives
// geo.proxy_graphql on every surface against what a Docker instance holds: a
// disabled secondary site nothing listens for. GitLab has nowhere to forward
// the query, so it answers the route's 500 and the action says what to check;
// a site that does not exist is GitLab's 404, and a document that would write
// is refused by the action before GitLab is asked. A Geo secondary that
// answers is a deployment no Docker fixture provides, so the answer the
// action passes back is held by the unit tests.
func TestGeo_ProxyGraphQL_AnswersWhatAnInstanceWithoutGeoCan(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		name := e.Name("geo-proxy")

		created := harness.Do[geo.Output](s, actionGeoCreate, map[string]any{
			"name": name, "url": geoSiteURL, "internal_url": geoSiteURL, "enabled": false,
		})
		if created.ID == 0 {
			e.T.Fatalf("create answered %+v, want a site with an ID", created)
		}
		e.Defer("geo site "+name, func(ctx context.Context) error {
			_, err := e.Client().GL().GeoSites.DeleteGeoSite(created.ID, gl.WithContext(ctx))
			if err != nil && !fixture.IsStatus(err, http.StatusNotFound) {
				return err
			}
			return nil
		})

		unforwarded := harness.Refused(s, actionGeoProxyGraphQL, map[string]any{
			"id": created.ID, "query": geoProxyQuery,
		}, harness.FailureToolError)
		assertMentions(e, "a query GitLab could not forward", unforwarded, "500", "geo.get_status")

		absent := harness.Refused(s, actionGeoProxyGraphQL, map[string]any{
			"id": created.ID + geoAbsentSiteOffset, "query": geoProxyQuery,
		}, harness.FailureNotFound)
		assertMentions(e, "a query to a site that does not exist", absent, "geo.list")

		writing := harness.Refused(s, actionGeoProxyGraphQL, map[string]any{
			"id": created.ID, "query": "mutation { geoRegistriesUpdate(input: {}) { errors } }",
		}, harness.FailureToolError)
		assertMentions(e, "a document that would write", writing, "mutation", "queries only")
	})
}
