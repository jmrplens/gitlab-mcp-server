// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"context"
	"net/http"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// cacheEntryAnswer is a cached Maven file as GitLab renders it.
const cacheEntryAnswer = `{"id":"MjMgNTAw","group_id":7,"upstream_id":5,"upstream_checked_at":"2026-11-02T10:00:00.000Z",
	"file_md5":"d8e8fca2dc0f896fd7cb4cb0031ba249","file_sha1":"4e1243bd22c66e76c2ba9eddc1f91394e57f9f83","size":2048,
	"relative_path":"/com/example/test/1.0/test-1.0.jar","upstream_etag":"9f86","content_type":"application/java-archive",
	"created_at":"2026-11-02T10:00:00.000Z","updated_at":"2026-11-02T10:00:00.000Z","downloads_count":3,"downloaded_at":"2026-11-03T10:00:00.000Z"}`

// TestCacheEntries_EveryAction_SendsItsRoute asserts the method, path and
// query each cache entry action sends, the identifier escaped as one segment.
func TestCacheEntries_EveryAction_SendsItsRoute(t *testing.T) {
	list := CacheEntryListInput{UpstreamID: 5, Search: "com/example", Page: 2, PerPage: 5}
	query := map[string]string{"search": "com/example", "page": "2", "per_page": "5"}
	runRouteCases(t, []routeCase{
		{
			name: "container list", answer: `[` + cacheEntryAnswer + `]`, method: http.MethodGet, path: "/api/v4/virtual_registries/container/upstreams/5/cache_entries", query: query,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return ListContainerCacheEntries(ctx, c, list)
			},
		},
		{
			name: "container delete", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/container/cache_entries/MjMgNTAw",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, DeleteContainerCacheEntry(ctx, c, CacheEntryInput{CacheEntryID: "MjMgNTAw"})
			},
		},
		{
			name: "maven list", answer: `[` + cacheEntryAnswer + `]`, method: http.MethodGet, path: "/api/v4/virtual_registries/packages/maven/upstreams/5/cache_entries", query: query,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return ListMavenCacheEntries(ctx, c, list)
			},
		},
		{
			name: "maven delete padded", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/packages/maven/cache_entries/MSAy=",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, DeleteMavenCacheEntry(ctx, c, CacheEntryInput{CacheEntryID: "MSAy="})
			},
		},
		{
			name: "npm list", answer: `[]`, method: http.MethodGet, path: "/api/v4/virtual_registries/packages/npm/remote/upstreams/5/cache_entries", query: query,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return ListNpmCacheEntries(ctx, c, list)
			},
		},
		{
			name: "npm delete", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/packages/npm/remote/cache_entries/MjMgNTAw",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, DeleteNpmCacheEntry(ctx, c, CacheEntryInput{CacheEntryID: "MjMgNTAw"})
			},
		},
	})
}

// TestCacheEntries_InvalidInput_IsRefusedBeforeAnyRequest asserts the checks
// the cache entry actions make before they send anything.
func TestCacheEntries_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	runRefusalCases(t, []refusalCase{
		{name: "list without upstream", want: "upstream_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(ListMavenCacheEntries(ctx, c, CacheEntryListInput{}))
		}},
		{name: "delete without entry", want: "cache_entry_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteContainerCacheEntry(ctx, c, CacheEntryInput{})
		}},
	})
}

// TestListMavenCacheEntries_Answer_KeepsEveryField asserts the decoded entry
// with both checksums, and the page GitLab's headers name.
func TestListMavenCacheEntries_Answer_KeepsEveryField(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, `[`+cacheEntryAnswer+`]`)
	out, err := ListMavenCacheEntries(t.Context(), client, CacheEntryListInput{UpstreamID: 5})
	if err != nil {
		t.Fatalf("ListMavenCacheEntries() error: %v", err)
	}
	want := PackageCacheEntryOutput{
		ID: "MjMgNTAw", GroupID: 7, UpstreamID: 5, RelativePath: "/com/example/test/1.0/test-1.0.jar", Size: 2048,
		ContentType: "application/java-archive", FileMD5: "d8e8fca2dc0f896fd7cb4cb0031ba249", FileSHA1: "4e1243bd22c66e76c2ba9eddc1f91394e57f9f83",
		UpstreamEtag: "9f86", UpstreamCheckedAt: "2026-11-02T10:00:00.000Z", DownloadsCount: 3, DownloadedAt: "2026-11-03T10:00:00.000Z",
		CreatedAt: "2026-11-02T10:00:00.000Z", UpdatedAt: "2026-11-02T10:00:00.000Z",
	}
	if len(out.CacheEntries) != 1 || out.CacheEntries[0] != want {
		t.Errorf("entries = %+v, want %+v", out.CacheEntries, want)
	}
	if out.Pagination.Page != 2 {
		t.Errorf("pagination = %+v, want page 2", out.Pagination)
	}
}

// TestListCacheEntries_NullOrRefused_IsEmptyOrAnError asserts that a null
// answer is an empty list and a refusal is returned.
func TestListCacheEntries_NullOrRefused_IsEmptyOrAnError(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, `null`)
	out, err := ListContainerCacheEntries(t.Context(), client, CacheEntryListInput{UpstreamID: 5})
	if err != nil || out.CacheEntries == nil {
		t.Errorf("ListContainerCacheEntries() = %#v, %v, want an empty list", out.CacheEntries, err)
	}
	refused, _ := recordingClient(t, http.StatusNotFound, `{"message":"404 Not found"}`)
	if _, refusedErr := ListNpmCacheEntries(t.Context(), refused, CacheEntryListInput{UpstreamID: 5}); refusedErr == nil {
		t.Error("ListNpmCacheEntries() error = nil, want the refusal")
	}
}
