// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the container and Maven upstreams: a group's listing and its
// test of a URL, a registry's upstreams and the creation of one, then one
// upstream, its cache and its test. Maven adds local upstreams, which point
// at a group or a project of the instance instead of a URL.
const (
	containerGroupUpstreamsPath    = "groups/%s/-/virtual_registries/container/upstreams"
	containerGroupUpstreamTestPath = "groups/%s/-/virtual_registries/container/upstreams/test"
	containerRegistryUpstreamsPath = "virtual_registries/container/registries/%d/upstreams"
	containerUpstreamPath          = "virtual_registries/container/upstreams/%d"
	containerUpstreamCachePath     = "virtual_registries/container/upstreams/%d/cache"
	containerUpstreamTestPath      = "virtual_registries/container/upstreams/%d/test"
	mavenGroupUpstreamsPath        = "groups/%s/-/virtual_registries/packages/maven/upstreams"
	mavenGroupUpstreamTestPath     = "groups/%s/-/virtual_registries/packages/maven/upstreams/test"
	mavenRegistryUpstreamsPath     = "virtual_registries/packages/maven/registries/%d/upstreams"
	mavenRegistryLocalPath         = "virtual_registries/packages/maven/registries/%d/local/upstreams"
	mavenUpstreamPath              = "virtual_registries/packages/maven/upstreams/%d"
	mavenUpstreamCachePath         = "virtual_registries/packages/maven/upstreams/%d/cache"
	mavenUpstreamTestPath          = "virtual_registries/packages/maven/upstreams/%d/test"
	mavenLocalUpstreamPath         = "virtual_registries/packages/maven/local/upstreams/%d"
)

// The operations the upstream errors name.
const (
	opListContainerUpstreams         = "list container virtual registry upstreams"
	opTestContainerUpstreamURL       = "test container virtual registry upstream URL"
	opListContainerRegistryUpstreams = "list container virtual registry upstreams of a registry"
	opCreateContainerUpstream        = "create container virtual registry upstream"
	opGetContainerUpstream           = "get container virtual registry upstream"
	opUpdateContainerUpstream        = "update container virtual registry upstream"
	opDeleteContainerUpstream        = "delete container virtual registry upstream"
	opPurgeContainerUpstream         = "purge container virtual registry upstream cache"
	opTestContainerUpstream          = "test container virtual registry upstream"
	opListMavenUpstreams             = "list maven virtual registry upstreams"
	opTestMavenUpstreamURL           = "test maven virtual registry upstream URL"
	opListMavenRegistryUpstreams     = "list maven virtual registry upstreams of a registry"
	opCreateMavenUpstream            = "create maven virtual registry upstream"
	opCreateMavenLocalUpstream       = "create maven virtual registry local upstream"
	opGetMavenUpstream               = "get maven virtual registry upstream"
	opGetMavenLocalUpstream          = "get maven virtual registry local upstream"
	opUpdateMavenUpstream            = "update maven virtual registry upstream"
	opUpdateMavenLocalUpstream       = "update maven virtual registry local upstream"
	opDeleteMavenUpstream            = "delete maven virtual registry upstream"
	opDeleteMavenLocalUpstream       = "delete maven virtual registry local upstream"
	opPurgeMavenUpstream             = "purge maven virtual registry upstream cache"
	opTestMavenUpstream              = "test maven virtual registry upstream"
	opTestMavenUpstreamStored        = "test maven virtual registry upstream as stored"
)

// The fields an update may change, as its refusal of an empty update lists
// them.
const (
	containerUpstreamFields  = "name, description, url, username, password, cache_validity_hours"
	mavenUpstreamFields      = containerUpstreamFields + ", metadata_cache_validity_hours"
	mavenLocalUpstreamFields = "name, description, cache_validity_hours, metadata_cache_validity_hours"
	fieldUpstreamID          = "upstream_id"
	errLocalTargetExclusive  = "name exactly one of local_group_id and local_project_id: the group or the project the local upstream serves"
)

// UpstreamListInput names the group whose upstreams are listed, the name
// filter and the page.
type UpstreamListInput struct {
	GroupID      toolutil.StringOrInt `json:"group_id" jsonschema:"Top-level group ID or URL-encoded full path,required"`
	UpstreamName string               `json:"upstream_name,omitempty" jsonschema:"Return only the upstreams with this name"`
	toolutil.PaginationInput
}

// UpstreamTestURLInput is a URL to test before an upstream is created, with
// the credentials it would use.
type UpstreamTestURLInput struct {
	GroupID  toolutil.StringOrInt `json:"group_id" jsonschema:"Top-level group ID or URL-encoded full path,required"`
	URL      string               `json:"url" jsonschema:"URL of the upstream registry to test,required" secret:"url"`
	Username string               `json:"username,omitempty" jsonschema:"Username for the upstream, sent with password"`
	Password string               `json:"password,omitempty" jsonschema:"Password or token for the upstream, sent with username" secret:"true"`
}

// UpstreamTestInput names an upstream to test and what to test in place of
// its stored URL and credentials.
type UpstreamTestInput struct {
	UpstreamID int64  `json:"upstream_id" jsonschema:"Upstream ID,required"`
	URL        string `json:"url,omitempty" jsonschema:"URL to test in place of the stored one" secret:"url"`
	Username   string `json:"username,omitempty" jsonschema:"Username to test in place of the stored one"`
	Password   string `json:"password,omitempty" jsonschema:"Password to test in place of the stored one" secret:"true"`
}

// ContainerUpstreamCreateInput is a remote container registry to add to a
// container virtual registry.
type ContainerUpstreamCreateInput struct {
	RegistryID         int64  `json:"registry_id" jsonschema:"Container virtual registry ID,required"`
	Name               string `json:"name" jsonschema:"Name of the upstream,required"`
	URL                string `json:"url" jsonschema:"URL of the upstream container registry,required" secret:"url"`
	Description        string `json:"description,omitempty" jsonschema:"Description of the upstream"`
	Username           string `json:"username,omitempty" jsonschema:"Username for the upstream, sent with password"`
	Password           string `json:"password,omitempty" jsonschema:"Password or token for the upstream, sent with username" secret:"true"`
	CacheValidityHours *int64 `json:"cache_validity_hours,omitempty" jsonschema:"Hours a cached file stays valid, 0 or more. GitLab defaults to 24"`
}

// ContainerUpstreamUpdateInput names a container upstream and what to
// change. A field left out is left as it is.
type ContainerUpstreamUpdateInput struct {
	UpstreamID         int64   `json:"upstream_id" jsonschema:"Upstream ID,required"`
	Name               *string `json:"name,omitempty" jsonschema:"New name, not blank"`
	Description        *string `json:"description,omitempty" jsonschema:"New description"`
	URL                *string `json:"url,omitempty" jsonschema:"New URL, not blank" secret:"url"`
	Username           *string `json:"username,omitempty" jsonschema:"New username"`
	Password           *string `json:"password,omitempty" jsonschema:"New password or token" secret:"true"`
	CacheValidityHours *int64  `json:"cache_validity_hours,omitempty" jsonschema:"New cache validity in hours"`
}

// MavenUpstreamCreateInput is a remote Maven repository to add to a Maven
// virtual registry.
type MavenUpstreamCreateInput struct {
	RegistryID                 int64  `json:"registry_id" jsonschema:"Maven virtual registry ID,required"`
	Name                       string `json:"name" jsonschema:"Name of the upstream,required"`
	URL                        string `json:"url" jsonschema:"URL of the upstream Maven repository,required" secret:"url"`
	Description                string `json:"description,omitempty" jsonschema:"Description of the upstream"`
	Username                   string `json:"username,omitempty" jsonschema:"Username for the upstream, sent with password"`
	Password                   string `json:"password,omitempty" jsonschema:"Password or token for the upstream, sent with username" secret:"true"`
	CacheValidityHours         *int64 `json:"cache_validity_hours,omitempty" jsonschema:"Hours a cached file stays valid, 0 or more. GitLab defaults to 24, and forces 0 for Maven Central"`
	MetadataCacheValidityHours *int64 `json:"metadata_cache_validity_hours,omitempty" jsonschema:"Hours cached metadata stays valid, 1 or more. GitLab defaults to 24"`
}

// MavenUpstreamUpdateInput names a remote Maven upstream and what to change.
type MavenUpstreamUpdateInput struct {
	UpstreamID                 int64   `json:"upstream_id" jsonschema:"Upstream ID,required"`
	Name                       *string `json:"name,omitempty" jsonschema:"New name, not blank"`
	Description                *string `json:"description,omitempty" jsonschema:"New description"`
	URL                        *string `json:"url,omitempty" jsonschema:"New URL, not blank" secret:"url"`
	Username                   *string `json:"username,omitempty" jsonschema:"New username"`
	Password                   *string `json:"password,omitempty" jsonschema:"New password or token" secret:"true"`
	CacheValidityHours         *int64  `json:"cache_validity_hours,omitempty" jsonschema:"New cache validity in hours"`
	MetadataCacheValidityHours *int64  `json:"metadata_cache_validity_hours,omitempty" jsonschema:"New metadata cache validity in hours"`
}

// MavenLocalUpstreamCreateInput is a group or a project of the instance to
// serve Maven packages from through a Maven virtual registry.
type MavenLocalUpstreamCreateInput struct {
	RegistryID                 int64  `json:"registry_id" jsonschema:"Maven virtual registry ID,required"`
	Name                       string `json:"name" jsonschema:"Name of the local upstream,required"`
	Description                string `json:"description,omitempty" jsonschema:"Description of the local upstream"`
	LocalGroupID               int64  `json:"local_group_id,omitempty" jsonschema:"ID of the group whose Maven packages the upstream serves. Exactly one of local_group_id and local_project_id"`
	LocalProjectID             int64  `json:"local_project_id,omitempty" jsonschema:"ID of the project whose Maven packages the upstream serves. Exactly one of local_group_id and local_project_id"`
	CacheValidityHours         *int64 `json:"cache_validity_hours,omitempty" jsonschema:"Hours a cached file stays valid, 0 or more. GitLab defaults to 24"`
	MetadataCacheValidityHours *int64 `json:"metadata_cache_validity_hours,omitempty" jsonschema:"Hours cached metadata stays valid, 1 or more. GitLab defaults to 1"`
}

// MavenLocalUpstreamUpdateInput names a local Maven upstream and what to
// change.
type MavenLocalUpstreamUpdateInput struct {
	UpstreamID                 int64   `json:"upstream_id" jsonschema:"Local upstream ID,required"`
	Name                       *string `json:"name,omitempty" jsonschema:"New name, not blank"`
	Description                *string `json:"description,omitempty" jsonschema:"New description"`
	CacheValidityHours         *int64  `json:"cache_validity_hours,omitempty" jsonschema:"New cache validity in hours"`
	MetadataCacheValidityHours *int64  `json:"metadata_cache_validity_hours,omitempty" jsonschema:"New metadata cache validity in hours"`
}

// ContainerUpstreamOutput is one container upstream, as
// API::Entities::VirtualRegistries::Container::Upstream renders it: with the
// place it holds in the registry it was read or created through, or with
// every place it holds when read alone.
type ContainerUpstreamOutput struct {
	toolutil.HintableOutput
	ID                 int64          `json:"id"`
	Name               string         `json:"name"`
	Description        string         `json:"description,omitempty"`
	GroupID            int64          `json:"group_id"`
	URL                string         `json:"url"`
	Username           string         `json:"username,omitempty"`
	CacheValidityHours int64          `json:"cache_validity_hours"`
	CreatedAt          string         `json:"created_at,omitempty"`
	UpdatedAt          string         `json:"updated_at,omitempty"`
	RegistryUpstream   *UpstreamLink  `json:"registry_upstream,omitempty"`
	RegistryUpstreams  []UpstreamLink `json:"registry_upstreams,omitempty"`
}

// MavenUpstreamOutput is one Maven upstream, as
// API::Entities::VirtualRegistries::Packages::Maven::Upstream renders it: a
// remote one with its URL and username, a local one with the group or the
// project it serves.
type MavenUpstreamOutput struct {
	toolutil.HintableOutput
	ID                         int64               `json:"id"`
	Name                       string              `json:"name"`
	Description                string              `json:"description,omitempty"`
	GroupID                    int64               `json:"group_id"`
	UpstreamType               string              `json:"upstream_type,omitempty"`
	URL                        string              `json:"url,omitempty"`
	Username                   string              `json:"username,omitempty"`
	LocalGroupID               *int64              `json:"local_group_id,omitempty"`
	LocalProjectID             *int64              `json:"local_project_id,omitempty"`
	CacheValidityHours         int64               `json:"cache_validity_hours"`
	MetadataCacheValidityHours int64               `json:"metadata_cache_validity_hours"`
	CreatedAt                  string              `json:"created_at,omitempty"`
	UpdatedAt                  string              `json:"updated_at,omitempty"`
	RegistryUpstream           *MavenUpstreamLink  `json:"registry_upstream,omitempty"`
	RegistryUpstreams          []MavenUpstreamLink `json:"registry_upstreams,omitempty"`
}

// ContainerUpstreamListOutput holds a page of a group's container upstreams.
type ContainerUpstreamListOutput struct {
	toolutil.HintableOutput
	Upstreams  []ContainerUpstreamOutput `json:"upstreams"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ContainerRegistryUpstreamListOutput holds every upstream of a container
// registry in priority order, each with its place, answered unpaged.
type ContainerRegistryUpstreamListOutput struct {
	toolutil.HintableOutput
	Upstreams []ContainerUpstreamOutput `json:"upstreams"`
}

// MavenUpstreamListOutput holds a page of a group's Maven upstreams, remote
// and local.
type MavenUpstreamListOutput struct {
	toolutil.HintableOutput
	Upstreams  []MavenUpstreamOutput     `json:"upstreams"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// MavenRegistryUpstreamListOutput holds every upstream of a Maven registry in
// priority order, remote and local, answered unpaged.
type MavenRegistryUpstreamListOutput struct {
	toolutil.HintableOutput
	Upstreams []MavenUpstreamOutput `json:"upstreams"`
}

// upstreamListQuery is the query of a group's upstream listing: client-go's
// offset pagination and the name filter, sent only when set.
type upstreamListQuery struct {
	gl.ListOptions
	UpstreamName string `url:"upstream_name,omitempty" json:"upstream_name,omitempty"`
}

// remoteUpstreamBody is the documented POST body of a remote upstream; the
// metadata validity is Maven's alone.
type remoteUpstreamBody struct {
	Name                       string `json:"name"`
	URL                        string `json:"url"`
	Description                string `json:"description,omitempty"`
	Username                   string `json:"username,omitempty"`
	Password                   string `json:"password,omitempty"`
	CacheValidityHours         *int64 `json:"cache_validity_hours,omitempty"`
	MetadataCacheValidityHours *int64 `json:"metadata_cache_validity_hours,omitempty"`
}

// remoteUpstreamUpdateBody is the documented PATCH body of a remote
// upstream, each field sent only when the caller named it.
type remoteUpstreamUpdateBody struct {
	Name                       *string `json:"name,omitempty"`
	Description                *string `json:"description,omitempty"`
	URL                        *string `json:"url,omitempty"`
	Username                   *string `json:"username,omitempty"`
	Password                   *string `json:"password,omitempty"`
	CacheValidityHours         *int64  `json:"cache_validity_hours,omitempty"`
	MetadataCacheValidityHours *int64  `json:"metadata_cache_validity_hours,omitempty"`
}

// localUpstreamBody is the documented POST body of a local Maven upstream.
type localUpstreamBody struct {
	Name                       string `json:"name"`
	Description                string `json:"description,omitempty"`
	LocalGroupID               int64  `json:"local_group_id,omitempty"`
	LocalProjectID             int64  `json:"local_project_id,omitempty"`
	CacheValidityHours         *int64 `json:"cache_validity_hours,omitempty"`
	MetadataCacheValidityHours *int64 `json:"metadata_cache_validity_hours,omitempty"`
}

// localUpstreamUpdateBody is the documented PATCH body of a local Maven
// upstream.
type localUpstreamUpdateBody struct {
	Name                       *string `json:"name,omitempty"`
	Description                *string `json:"description,omitempty"`
	CacheValidityHours         *int64  `json:"cache_validity_hours,omitempty"`
	MetadataCacheValidityHours *int64  `json:"metadata_cache_validity_hours,omitempty"`
}

// ListContainerUpstreams lists a page of a group's container upstreams,
// through GET /groups/:id/-/virtual_registries/container/upstreams.
func ListContainerUpstreams(ctx context.Context, client *gitlabclient.Client, in UpstreamListInput) (ContainerUpstreamListOutput, error) {
	rows, pagination, err := listGroupUpstreams[ContainerUpstreamOutput](ctx, client, opListContainerUpstreams, containerGroupUpstreamsPath, in)
	return ContainerUpstreamListOutput{Upstreams: rows, Pagination: pagination}, err
}

// TestContainerUpstreamURL tests a container registry URL before an
// upstream is created for it, through
// POST /groups/:id/-/virtual_registries/container/upstreams/test.
func TestContainerUpstreamURL(ctx context.Context, client *gitlabclient.Client, in UpstreamTestURLInput) (UpstreamTestOutput, error) {
	return testURL(ctx, client, opTestContainerUpstreamURL, containerGroupUpstreamTestPath, in)
}

// ListContainerRegistryUpstreams lists the upstreams of a container
// registry in priority order, through
// GET /virtual_registries/container/registries/:id/upstreams.
func ListContainerRegistryUpstreams(ctx context.Context, client *gitlabclient.Client, in RegistryInput) (ContainerRegistryUpstreamListOutput, error) {
	rows, err := listRegistryUpstreams[ContainerUpstreamOutput](ctx, client, opListContainerRegistryUpstreams, containerRegistryUpstreamsPath, in.RegistryID)
	return ContainerRegistryUpstreamListOutput{Upstreams: rows}, err
}

// CreateContainerUpstream adds a remote container registry to a container
// virtual registry as its last upstream, through
// POST /virtual_registries/container/registries/:id/upstreams.
func CreateContainerUpstream(ctx context.Context, client *gitlabclient.Client, in ContainerUpstreamCreateInput) (ContainerUpstreamOutput, error) {
	body := remoteUpstreamBody{
		Name: in.Name, URL: in.URL, Description: in.Description, Username: in.Username, Password: in.Password,
		CacheValidityHours: in.CacheValidityHours,
	}
	return createRemoteUpstream[ContainerUpstreamOutput](ctx, client, opCreateContainerUpstream, containerRegistryUpstreamsPath, in.RegistryID, body)
}

// GetContainerUpstream reads one container upstream with every place it
// holds, through GET /virtual_registries/container/upstreams/:id.
func GetContainerUpstream(ctx context.Context, client *gitlabclient.Client, in UpstreamInput) (ContainerUpstreamOutput, error) {
	return getByID[ContainerUpstreamOutput](ctx, client, opGetContainerUpstream, containerUpstreamPath, fieldUpstreamID, in.UpstreamID)
}

// UpdateContainerUpstream changes a container upstream, through
// PATCH /virtual_registries/container/upstreams/:id, which GitLab answers
// without the upstream.
func UpdateContainerUpstream(ctx context.Context, client *gitlabclient.Client, in ContainerUpstreamUpdateInput) error {
	body := remoteUpstreamUpdateBody{
		Name: in.Name, Description: in.Description, URL: in.URL, Username: in.Username, Password: in.Password,
		CacheValidityHours: in.CacheValidityHours,
	}
	return updateUpstream(ctx, client, opUpdateContainerUpstream, containerUpstreamPath, in.UpstreamID, body, namedNothing(body.empty(), containerUpstreamFields))
}

// DeleteContainerUpstream deletes a container upstream, through
// DELETE /virtual_registries/container/upstreams/:id. GitLab moves the
// upstreams after it up one place in every registry that held it.
func DeleteContainerUpstream(ctx context.Context, client *gitlabclient.Client, in UpstreamInput) error {
	return deleteByID(ctx, client, opDeleteContainerUpstream, containerUpstreamPath, fieldUpstreamID, in.UpstreamID)
}

// PurgeContainerUpstreamCache empties a container upstream's cache, through
// DELETE /virtual_registries/container/upstreams/:id/cache.
func PurgeContainerUpstreamCache(ctx context.Context, client *gitlabclient.Client, in UpstreamInput) error {
	return deleteByID(ctx, client, opPurgeContainerUpstream, containerUpstreamCachePath, fieldUpstreamID, in.UpstreamID)
}

// TestContainerUpstream tests a container upstream's connection, with its
// stored URL and credentials or the ones given in their place, through
// POST /virtual_registries/container/upstreams/:id/test.
func TestContainerUpstream(ctx context.Context, client *gitlabclient.Client, in UpstreamTestInput) (UpstreamTestOutput, error) {
	return testUpstream(ctx, client, opTestContainerUpstream, containerUpstreamTestPath, in)
}

// ListMavenUpstreams lists a page of a group's Maven upstreams, remote and
// local, through GET /groups/:id/-/virtual_registries/packages/maven/upstreams.
func ListMavenUpstreams(ctx context.Context, client *gitlabclient.Client, in UpstreamListInput) (MavenUpstreamListOutput, error) {
	rows, pagination, err := listGroupUpstreams[MavenUpstreamOutput](ctx, client, opListMavenUpstreams, mavenGroupUpstreamsPath, in)
	return MavenUpstreamListOutput{Upstreams: rows, Pagination: pagination}, err
}

// TestMavenUpstreamURL tests a Maven repository URL before an upstream is
// created for it, through
// POST /groups/:id/-/virtual_registries/packages/maven/upstreams/test.
func TestMavenUpstreamURL(ctx context.Context, client *gitlabclient.Client, in UpstreamTestURLInput) (UpstreamTestOutput, error) {
	return testURL(ctx, client, opTestMavenUpstreamURL, mavenGroupUpstreamTestPath, in)
}

// ListMavenRegistryUpstreams lists the upstreams of a Maven registry in
// priority order, through
// GET /virtual_registries/packages/maven/registries/:id/upstreams.
func ListMavenRegistryUpstreams(ctx context.Context, client *gitlabclient.Client, in RegistryInput) (MavenRegistryUpstreamListOutput, error) {
	rows, err := listRegistryUpstreams[MavenUpstreamOutput](ctx, client, opListMavenRegistryUpstreams, mavenRegistryUpstreamsPath, in.RegistryID)
	return MavenRegistryUpstreamListOutput{Upstreams: rows}, err
}

// CreateMavenUpstream adds a remote Maven repository to a Maven virtual
// registry as its last upstream, through
// POST /virtual_registries/packages/maven/registries/:id/upstreams.
func CreateMavenUpstream(ctx context.Context, client *gitlabclient.Client, in MavenUpstreamCreateInput) (MavenUpstreamOutput, error) {
	body := remoteUpstreamBody{
		Name: in.Name, URL: in.URL, Description: in.Description, Username: in.Username, Password: in.Password,
		CacheValidityHours: in.CacheValidityHours, MetadataCacheValidityHours: in.MetadataCacheValidityHours,
	}
	return createRemoteUpstream[MavenUpstreamOutput](ctx, client, opCreateMavenUpstream, mavenRegistryUpstreamsPath, in.RegistryID, body)
}

// CreateMavenLocalUpstream adds a group or a project of the instance to a
// Maven virtual registry as its last upstream, through
// POST /virtual_registries/packages/maven/registries/:id/local/upstreams.
func CreateMavenLocalUpstream(ctx context.Context, client *gitlabclient.Client, in MavenLocalUpstreamCreateInput) (MavenUpstreamOutput, error) {
	var out MavenUpstreamOutput
	if err := checkID(opCreateMavenLocalUpstream, fieldRegistryID, in.RegistryID); err != nil {
		return out, err
	}
	if in.Name == "" {
		return out, toolutil.ErrRequiredString(opCreateMavenLocalUpstream, "name")
	}
	if (in.LocalGroupID > 0) == (in.LocalProjectID > 0) {
		return out, errors.New(opCreateMavenLocalUpstream + ": " + errLocalTargetExclusive)
	}
	body := localUpstreamBody{
		Name: in.Name, Description: in.Description, LocalGroupID: in.LocalGroupID, LocalProjectID: in.LocalProjectID,
		CacheValidityHours: in.CacheValidityHours, MetadataCacheValidityHours: in.MetadataCacheValidityHours,
	}
	err := write(ctx, client, opCreateMavenLocalUpstream, http.MethodPost, fmt.Sprintf(mavenRegistryLocalPath, in.RegistryID), body, &out)
	return out, err
}

// GetMavenUpstream reads one remote Maven upstream with every place it
// holds, through GET /virtual_registries/packages/maven/upstreams/:id.
func GetMavenUpstream(ctx context.Context, client *gitlabclient.Client, in UpstreamInput) (MavenUpstreamOutput, error) {
	return getByID[MavenUpstreamOutput](ctx, client, opGetMavenUpstream, mavenUpstreamPath, fieldUpstreamID, in.UpstreamID)
}

// GetMavenLocalUpstream reads one local Maven upstream with every place it
// holds, through GET /virtual_registries/packages/maven/local/upstreams/:id.
func GetMavenLocalUpstream(ctx context.Context, client *gitlabclient.Client, in UpstreamInput) (MavenUpstreamOutput, error) {
	return getByID[MavenUpstreamOutput](ctx, client, opGetMavenLocalUpstream, mavenLocalUpstreamPath, fieldUpstreamID, in.UpstreamID)
}

// UpdateMavenUpstream changes a remote Maven upstream, through
// PATCH /virtual_registries/packages/maven/upstreams/:id.
func UpdateMavenUpstream(ctx context.Context, client *gitlabclient.Client, in MavenUpstreamUpdateInput) error {
	body := remoteUpstreamUpdateBody{
		Name: in.Name, Description: in.Description, URL: in.URL, Username: in.Username, Password: in.Password,
		CacheValidityHours: in.CacheValidityHours, MetadataCacheValidityHours: in.MetadataCacheValidityHours,
	}
	return updateUpstream(ctx, client, opUpdateMavenUpstream, mavenUpstreamPath, in.UpstreamID, body, namedNothing(body.empty(), mavenUpstreamFields))
}

// UpdateMavenLocalUpstream changes a local Maven upstream, through
// PATCH /virtual_registries/packages/maven/local/upstreams/:id.
func UpdateMavenLocalUpstream(ctx context.Context, client *gitlabclient.Client, in MavenLocalUpstreamUpdateInput) error {
	body := localUpstreamUpdateBody{
		Name: in.Name, Description: in.Description,
		CacheValidityHours: in.CacheValidityHours, MetadataCacheValidityHours: in.MetadataCacheValidityHours,
	}
	empty := body.Name == nil && body.Description == nil && body.CacheValidityHours == nil && body.MetadataCacheValidityHours == nil
	return updateUpstream(ctx, client, opUpdateMavenLocalUpstream, mavenLocalUpstreamPath, in.UpstreamID, body, namedNothing(empty, mavenLocalUpstreamFields))
}

// DeleteMavenUpstream deletes a remote Maven upstream, through
// DELETE /virtual_registries/packages/maven/upstreams/:id.
func DeleteMavenUpstream(ctx context.Context, client *gitlabclient.Client, in UpstreamInput) error {
	return deleteByID(ctx, client, opDeleteMavenUpstream, mavenUpstreamPath, fieldUpstreamID, in.UpstreamID)
}

// DeleteMavenLocalUpstream deletes a local Maven upstream, through
// DELETE /virtual_registries/packages/maven/local/upstreams/:id.
func DeleteMavenLocalUpstream(ctx context.Context, client *gitlabclient.Client, in UpstreamInput) error {
	return deleteByID(ctx, client, opDeleteMavenLocalUpstream, mavenLocalUpstreamPath, fieldUpstreamID, in.UpstreamID)
}

// PurgeMavenUpstreamCache empties a remote Maven upstream's cache, through
// DELETE /virtual_registries/packages/maven/upstreams/:id/cache.
func PurgeMavenUpstreamCache(ctx context.Context, client *gitlabclient.Client, in UpstreamInput) error {
	return deleteByID(ctx, client, opPurgeMavenUpstream, mavenUpstreamCachePath, fieldUpstreamID, in.UpstreamID)
}

// TestMavenUpstream tests a remote Maven upstream's connection, with its
// stored URL and credentials or the ones given in their place, through
// POST /virtual_registries/packages/maven/upstreams/:id/test.
func TestMavenUpstream(ctx context.Context, client *gitlabclient.Client, in UpstreamTestInput) (UpstreamTestOutput, error) {
	return testUpstream(ctx, client, opTestMavenUpstream, mavenUpstreamTestPath, in)
}

// TestMavenUpstreamStored tests a remote Maven upstream's connection as it
// is stored, through GET /virtual_registries/packages/maven/upstreams/:id/test.
func TestMavenUpstreamStored(ctx context.Context, client *gitlabclient.Client, in UpstreamInput) (UpstreamTestOutput, error) {
	var out UpstreamTestOutput
	if err := checkID(opTestMavenUpstreamStored, fieldUpstreamID, in.UpstreamID); err != nil {
		return out, err
	}
	_, err := read(ctx, client, opTestMavenUpstreamStored, fmt.Sprintf(mavenUpstreamTestPath, in.UpstreamID), nil, &out)
	return out, err
}

// empty reports whether the update names nothing to change.
func (b remoteUpstreamUpdateBody) empty() bool {
	return b.Name == nil && b.Description == nil && b.URL == nil && b.Username == nil && b.Password == nil &&
		b.CacheValidityHours == nil && b.MetadataCacheValidityHours == nil
}

// listGroupUpstreams reads a page of a group's upstreams of the kind
// pathFormat names.
func listGroupUpstreams[T any](ctx context.Context, client *gitlabclient.Client, op, pathFormat string, in UpstreamListInput) ([]T, toolutil.PaginationOutput, error) {
	if err := checkGroup(op, in.GroupID); err != nil {
		return nil, toolutil.PaginationOutput{}, err
	}
	query := upstreamListQuery{UpstreamName: in.UpstreamName}
	toolutil.ApplyListOptions(&query.ListOptions, in.PaginationInput, toolutil.KeysetPaginationInput{})
	rows := []T{}
	resp, err := read(ctx, client, op, fmt.Sprintf(pathFormat, groupScope(in.GroupID)), &query, &rows)
	if err != nil {
		return nil, toolutil.PaginationOutput{}, err
	}
	if rows == nil {
		rows = []T{}
	}
	return rows, toolutil.PaginationFromResponse(resp), nil
}

// listRegistryUpstreams reads every upstream of the registry pathFormat
// names.
func listRegistryUpstreams[T any](ctx context.Context, client *gitlabclient.Client, op, pathFormat string, registryID int64) ([]T, error) {
	if err := checkID(op, fieldRegistryID, registryID); err != nil {
		return nil, err
	}
	rows := []T{}
	if _, err := read(ctx, client, op, fmt.Sprintf(pathFormat, registryID), nil, &rows); err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []T{}
	}
	return rows, nil
}

// createRemoteUpstream creates a remote upstream in the registry pathFormat
// names. GitLab requires the name and the URL and takes the credentials
// together, so each is refused here first.
func createRemoteUpstream[T any](ctx context.Context, client *gitlabclient.Client, op, pathFormat string, registryID int64, body remoteUpstreamBody) (T, error) {
	var out T
	if err := checkID(op, fieldRegistryID, registryID); err != nil {
		return out, err
	}
	if body.Name == "" {
		return out, toolutil.ErrRequiredString(op, "name")
	}
	if body.URL == "" {
		return out, toolutil.ErrRequiredString(op, "url")
	}
	if err := checkCredentials(op, body.Username, body.Password); err != nil {
		return out, err
	}
	err := write(ctx, client, op, http.MethodPost, fmt.Sprintf(pathFormat, registryID), body, &out)
	return out, err
}

// namedNothing is the fields an update could have named, when its body names
// none of them, and nothing when it names one.
func namedNothing(empty bool, fields string) string {
	if empty {
		return fields
	}
	return ""
}

// updateUpstream changes the upstream pathFormat names. GitLab answers a
// body naming nothing with 400 (at_least_one_of), so a body namedNothing
// reports as empty is refused here first, listing the fields it could name.
func updateUpstream(ctx context.Context, client *gitlabclient.Client, op, pathFormat string, upstreamID int64, body any, unnamed string) error {
	if err := checkID(op, fieldUpstreamID, upstreamID); err != nil {
		return err
	}
	if unnamed != "" {
		return errUpdateNothing(op, unnamed)
	}
	return write(ctx, client, op, http.MethodPatch, fmt.Sprintf(pathFormat, upstreamID), body, nil)
}

// testURL asks GitLab to test a URL for a group before any upstream holds
// it. The test changes nothing, and GitLab answers 200 with the verdict.
func testURL(ctx context.Context, client *gitlabclient.Client, op, pathFormat string, in UpstreamTestURLInput) (UpstreamTestOutput, error) {
	var out UpstreamTestOutput
	if err := checkGroup(op, in.GroupID); err != nil {
		return out, err
	}
	if in.URL == "" {
		return out, toolutil.ErrRequiredString(op, "url")
	}
	if err := checkCredentials(op, in.Username, in.Password); err != nil {
		return out, err
	}
	body := credentialsBody{URL: in.URL, Username: in.Username, Password: in.Password}
	err := write(ctx, client, op, http.MethodPost, fmt.Sprintf(pathFormat, groupScope(in.GroupID)), body, &out)
	return out, err
}

// testUpstream asks GitLab to test a stored upstream, with what the caller
// gave in place of its URL and credentials.
func testUpstream(ctx context.Context, client *gitlabclient.Client, op, pathFormat string, in UpstreamTestInput) (UpstreamTestOutput, error) {
	var out UpstreamTestOutput
	if err := checkID(op, fieldUpstreamID, in.UpstreamID); err != nil {
		return out, err
	}
	body := credentialsBody{URL: in.URL, Username: in.Username, Password: in.Password}
	err := write(ctx, client, op, http.MethodPost, fmt.Sprintf(pathFormat, in.UpstreamID), body, &out)
	return out, err
}
