// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the cache entries an upstream fills: an upstream's listing,
// and one entry by the identifier GitLab gives it, written as %s.
const (
	containerCacheEntriesPath = "virtual_registries/container/upstreams/%d/cache_entries"
	containerCacheEntryPath   = "virtual_registries/container/cache_entries/%s"
	mavenCacheEntriesPath     = "virtual_registries/packages/maven/upstreams/%d/cache_entries"
	mavenCacheEntryPath       = "virtual_registries/packages/maven/cache_entries/%s"
	npmCacheEntriesPath       = "virtual_registries/packages/npm/remote/upstreams/%d/cache_entries"
	npmCacheEntryPath         = "virtual_registries/packages/npm/remote/cache_entries/%s"
)

// The operations the cache entry errors name.
const (
	opListContainerCacheEntries = "list container virtual registry cache entries"
	opDeleteContainerCacheEntry = "delete container virtual registry cache entry"
	opListMavenCacheEntries     = "list maven virtual registry cache entries"
	opDeleteMavenCacheEntry     = "delete maven virtual registry cache entry"
	opListNpmCacheEntries       = "list npm virtual registry cache entries"
	opDeleteNpmCacheEntry       = "delete npm virtual registry cache entry"
)

// CacheEntryListInput names the upstream whose cache entries are listed, the
// search and the page.
type CacheEntryListInput struct {
	UpstreamID int64  `json:"upstream_id" jsonschema:"Upstream ID,required"`
	Search     string `json:"search,omitempty" jsonschema:"Return only the entries whose relative path matches this text"`
	toolutil.PaginationInput
}

// ContainerCacheEntryOutput is one file a container upstream's cache holds,
// as API::Entities::VirtualRegistries::Container::Cache::Remote::Entry
// renders it.
type ContainerCacheEntryOutput struct {
	ID                string `json:"id"`
	GroupID           int64  `json:"group_id"`
	UpstreamID        int64  `json:"upstream_id"`
	RelativePath      string `json:"relative_path"`
	Size              int64  `json:"size"`
	ContentType       string `json:"content_type,omitempty"`
	FileSHA1          string `json:"file_sha1,omitempty"`
	UpstreamEtag      string `json:"upstream_etag,omitempty"`
	UpstreamCheckedAt string `json:"upstream_checked_at,omitempty"`
	DownloadsCount    int64  `json:"downloads_count"`
	DownloadedAt      string `json:"downloaded_at,omitempty"`
	CreatedAt         string `json:"created_at,omitempty"`
	UpdatedAt         string `json:"updated_at,omitempty"`
}

// PackageCacheEntryOutput is one file a Maven or npm upstream's cache holds,
// which GitLab renders with its MD5 beside its SHA-1.
type PackageCacheEntryOutput struct {
	ID                string `json:"id"`
	GroupID           int64  `json:"group_id"`
	UpstreamID        int64  `json:"upstream_id"`
	RelativePath      string `json:"relative_path"`
	Size              int64  `json:"size"`
	ContentType       string `json:"content_type,omitempty"`
	FileMD5           string `json:"file_md5,omitempty"`
	FileSHA1          string `json:"file_sha1,omitempty"`
	UpstreamEtag      string `json:"upstream_etag,omitempty"`
	UpstreamCheckedAt string `json:"upstream_checked_at,omitempty"`
	DownloadsCount    int64  `json:"downloads_count"`
	DownloadedAt      string `json:"downloaded_at,omitempty"`
	CreatedAt         string `json:"created_at,omitempty"`
	UpdatedAt         string `json:"updated_at,omitempty"`
}

// ContainerCacheEntryListOutput holds a page of a container upstream's cache
// entries.
type ContainerCacheEntryListOutput struct {
	toolutil.HintableOutput
	CacheEntries []ContainerCacheEntryOutput `json:"cache_entries"`
	Pagination   toolutil.PaginationOutput   `json:"pagination"`
}

// MavenCacheEntryListOutput holds a page of a Maven upstream's cache
// entries.
type MavenCacheEntryListOutput struct {
	toolutil.HintableOutput
	CacheEntries []PackageCacheEntryOutput `json:"cache_entries"`
	Pagination   toolutil.PaginationOutput `json:"pagination"`
}

// NpmCacheEntryListOutput holds a page of an npm upstream's cache entries.
type NpmCacheEntryListOutput struct {
	toolutil.HintableOutput
	CacheEntries []PackageCacheEntryOutput `json:"cache_entries"`
	Pagination   toolutil.PaginationOutput `json:"pagination"`
}

// cacheEntryQuery is the query of a cache entry listing: client-go's offset
// pagination and the search, sent only when set.
type cacheEntryQuery struct {
	gl.ListOptions
	Search string `url:"search,omitempty" json:"search,omitempty"`
}

// ListContainerCacheEntries lists a page of a container upstream's cache
// entries, through GET /virtual_registries/container/upstreams/:id/cache_entries.
func ListContainerCacheEntries(ctx context.Context, client *gitlabclient.Client, in CacheEntryListInput) (ContainerCacheEntryListOutput, error) {
	rows, pagination, err := listCacheEntries[ContainerCacheEntryOutput](ctx, client, opListContainerCacheEntries, containerCacheEntriesPath, in)
	return ContainerCacheEntryListOutput{CacheEntries: rows, Pagination: pagination}, err
}

// DeleteContainerCacheEntry deletes one cached file of a container upstream,
// through DELETE /virtual_registries/container/cache_entries/*id.
func DeleteContainerCacheEntry(ctx context.Context, client *gitlabclient.Client, in CacheEntryInput) error {
	return deleteCacheEntry(ctx, client, opDeleteContainerCacheEntry, containerCacheEntryPath, in.CacheEntryID)
}

// ListMavenCacheEntries lists a page of a Maven upstream's cache entries,
// through GET /virtual_registries/packages/maven/upstreams/:id/cache_entries.
func ListMavenCacheEntries(ctx context.Context, client *gitlabclient.Client, in CacheEntryListInput) (MavenCacheEntryListOutput, error) {
	rows, pagination, err := listCacheEntries[PackageCacheEntryOutput](ctx, client, opListMavenCacheEntries, mavenCacheEntriesPath, in)
	return MavenCacheEntryListOutput{CacheEntries: rows, Pagination: pagination}, err
}

// DeleteMavenCacheEntry deletes one cached file of a Maven upstream, through
// DELETE /virtual_registries/packages/maven/cache_entries/*id.
func DeleteMavenCacheEntry(ctx context.Context, client *gitlabclient.Client, in CacheEntryInput) error {
	return deleteCacheEntry(ctx, client, opDeleteMavenCacheEntry, mavenCacheEntryPath, in.CacheEntryID)
}

// ListNpmCacheEntries lists a page of an npm upstream's cache entries,
// through GET /virtual_registries/packages/npm/remote/upstreams/:id/cache_entries.
func ListNpmCacheEntries(ctx context.Context, client *gitlabclient.Client, in CacheEntryListInput) (NpmCacheEntryListOutput, error) {
	rows, pagination, err := listCacheEntries[PackageCacheEntryOutput](ctx, client, opListNpmCacheEntries, npmCacheEntriesPath, in)
	return NpmCacheEntryListOutput{CacheEntries: rows, Pagination: pagination}, err
}

// DeleteNpmCacheEntry deletes one cached file of an npm upstream, through
// DELETE /virtual_registries/packages/npm/remote/cache_entries/*id.
func DeleteNpmCacheEntry(ctx context.Context, client *gitlabclient.Client, in CacheEntryInput) error {
	return deleteCacheEntry(ctx, client, opDeleteNpmCacheEntry, npmCacheEntryPath, in.CacheEntryID)
}

// listCacheEntries reads a page of the cache entries of the upstream
// pathFormat names.
func listCacheEntries[T any](ctx context.Context, client *gitlabclient.Client, op, pathFormat string, in CacheEntryListInput) ([]T, toolutil.PaginationOutput, error) {
	if err := checkID(op, fieldUpstreamID, in.UpstreamID); err != nil {
		return nil, toolutil.PaginationOutput{}, err
	}
	query := cacheEntryQuery{Search: in.Search}
	toolutil.ApplyListOptions(&query.ListOptions, in.PaginationInput, toolutil.KeysetPaginationInput{})
	rows := []T{}
	resp, err := read(ctx, client, op, fmt.Sprintf(pathFormat, in.UpstreamID), &query, &rows)
	if err != nil {
		return nil, toolutil.PaginationOutput{}, err
	}
	if rows == nil {
		rows = []T{}
	}
	return rows, toolutil.PaginationFromResponse(resp), nil
}

// deleteCacheEntry marks one cache entry for deletion, which GitLab answers
// with 204. The identifier is base64 GitLab decodes, escaped as the one
// segment it is.
func deleteCacheEntry(ctx context.Context, client *gitlabclient.Client, op, pathFormat, entryID string) error {
	if entryID == "" {
		return toolutil.ErrRequiredString(op, "cache_entry_id")
	}
	return write(ctx, client, op, http.MethodDelete, fmt.Sprintf(pathFormat, url.PathEscape(entryID)), nil, nil)
}
