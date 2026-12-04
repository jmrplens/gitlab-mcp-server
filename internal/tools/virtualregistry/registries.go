// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"context"
	"fmt"
	"net/http"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the three kinds of registry: a group's listing and creation,
// then one registry and its cache. A group is written as %s, escaped as one
// segment, and a registry's ID as %d.
const (
	containerGroupRegistriesPath = "groups/%s/-/virtual_registries/container/registries"
	containerRegistryPath        = "virtual_registries/container/registries/%d"
	containerRegistryCachePath   = "virtual_registries/container/registries/%d/cache"
	mavenGroupRegistriesPath     = "groups/%s/-/virtual_registries/packages/maven/registries"
	mavenRegistryPath            = "virtual_registries/packages/maven/registries/%d"
	mavenRegistryCachePath       = "virtual_registries/packages/maven/registries/%d/cache"
	npmGroupRegistriesPath       = "groups/%s/-/virtual_registries/packages/npm/registries"
	npmRegistryPath              = "virtual_registries/packages/npm/registries/%d"
	npmRegistryCachePath         = "virtual_registries/packages/npm/registries/%d/cache"
)

// The operations the registry errors name.
const (
	opListContainerRegistries = "list container virtual registries"
	opCreateContainerRegistry = "create container virtual registry"
	opGetContainerRegistry    = "get container virtual registry"
	opUpdateContainerRegistry = "update container virtual registry"
	opDeleteContainerRegistry = "delete container virtual registry"
	opPurgeContainerRegistry  = "purge container virtual registry cache"
	opListMavenRegistries     = "list maven virtual registries"
	opCreateMavenRegistry     = "create maven virtual registry"
	opGetMavenRegistry        = "get maven virtual registry"
	opUpdateMavenRegistry     = "update maven virtual registry"
	opDeleteMavenRegistry     = "delete maven virtual registry"
	opPurgeMavenRegistry      = "purge maven virtual registry cache"
	opListNpmRegistries       = "list npm virtual registries"
	opCreateNpmRegistry       = "create npm virtual registry"
	opGetNpmRegistry          = "get npm virtual registry"
	opUpdateNpmRegistry       = "update npm virtual registry"
	opDeleteNpmRegistry       = "delete npm virtual registry"
	opPurgeNpmRegistry        = "purge npm virtual registry cache"
)

// fieldRegistryID is the input field that names a registry.
const fieldRegistryID = "registry_id"

// RegistryCreateInput names the group a registry is created in and the
// registry.
type RegistryCreateInput struct {
	GroupID     toolutil.StringOrInt `json:"group_id" jsonschema:"Top-level group ID or URL-encoded full path,required"`
	Name        string               `json:"name" jsonschema:"Name of the registry, unique among the group's registries of the kind,required"`
	Description string               `json:"description,omitempty" jsonschema:"Description of the registry"`
}

// RegistryUpdateInput names a registry and what to change. A field left out
// is left as it is.
type RegistryUpdateInput struct {
	RegistryID  int64   `json:"registry_id" jsonschema:"Virtual registry ID,required"`
	Name        *string `json:"name,omitempty" jsonschema:"New name of the registry, not blank"`
	Description *string `json:"description,omitempty" jsonschema:"New description of the registry, not blank"`
}

// RegistryFields are the fields every kind of registry renders
// (API::Entities::VirtualRegistries::Container::Registry and its Maven and
// npm twins).
type RegistryFields struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	GroupID     int64  `json:"group_id"`
	CreatedAt   string `json:"created_at,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

// ContainerRegistryOutput is one container virtual registry. A read of one
// registry carries its upstreams in priority order; a listing does not.
type ContainerRegistryOutput struct {
	toolutil.HintableOutput
	RegistryFields
	RegistryUpstreams []UpstreamLink `json:"registry_upstreams,omitempty"`
}

// MavenRegistryOutput is one Maven virtual registry, whose upstreams may be
// local ones.
type MavenRegistryOutput struct {
	toolutil.HintableOutput
	RegistryFields
	RegistryUpstreams []MavenUpstreamLink `json:"registry_upstreams,omitempty"`
}

// NpmRegistryOutput is one npm virtual registry.
type NpmRegistryOutput struct {
	toolutil.HintableOutput
	RegistryFields
	RegistryUpstreams []UpstreamLink `json:"registry_upstreams,omitempty"`
}

// ContainerRegistryListOutput holds every container virtual registry of a
// group. GitLab answers the whole list unpaged.
type ContainerRegistryListOutput struct {
	toolutil.HintableOutput
	Registries []ContainerRegistryOutput `json:"registries"`
}

// MavenRegistryListOutput holds every Maven virtual registry of a group,
// answered unpaged.
type MavenRegistryListOutput struct {
	toolutil.HintableOutput
	Registries []MavenRegistryOutput `json:"registries"`
}

// NpmRegistryListOutput holds every npm virtual registry of a group,
// answered unpaged.
type NpmRegistryListOutput struct {
	toolutil.HintableOutput
	Registries []NpmRegistryOutput `json:"registries"`
}

// registryCreateBody is the documented POST body of a registry.
type registryCreateBody struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// registryUpdateBody is the documented PATCH body of a registry, each field
// sent only when the caller named it.
type registryUpdateBody struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
}

// ListContainerRegistries lists a group's container virtual registries,
// through GET /groups/:id/-/virtual_registries/container/registries.
func ListContainerRegistries(ctx context.Context, client *gitlabclient.Client, in GroupInput) (ContainerRegistryListOutput, error) {
	rows, err := listRegistries[ContainerRegistryOutput](ctx, client, opListContainerRegistries, containerGroupRegistriesPath, in.GroupID)
	return ContainerRegistryListOutput{Registries: rows}, err
}

// CreateContainerRegistry creates a container virtual registry in a group,
// through POST /groups/:id/-/virtual_registries/container/registries.
func CreateContainerRegistry(ctx context.Context, client *gitlabclient.Client, in RegistryCreateInput) (ContainerRegistryOutput, error) {
	return createRegistry[ContainerRegistryOutput](ctx, client, opCreateContainerRegistry, containerGroupRegistriesPath, in)
}

// GetContainerRegistry reads one container virtual registry with its
// upstreams, through GET /virtual_registries/container/registries/:id.
func GetContainerRegistry(ctx context.Context, client *gitlabclient.Client, in RegistryInput) (ContainerRegistryOutput, error) {
	return getByID[ContainerRegistryOutput](ctx, client, opGetContainerRegistry, containerRegistryPath, fieldRegistryID, in.RegistryID)
}

// UpdateContainerRegistry changes a container virtual registry, through
// PATCH /virtual_registries/container/registries/:id, which GitLab answers
// without the registry.
func UpdateContainerRegistry(ctx context.Context, client *gitlabclient.Client, in RegistryUpdateInput) error {
	return updateRegistry(ctx, client, opUpdateContainerRegistry, containerRegistryPath, in)
}

// DeleteContainerRegistry deletes a container virtual registry, through
// DELETE /virtual_registries/container/registries/:id.
func DeleteContainerRegistry(ctx context.Context, client *gitlabclient.Client, in RegistryInput) error {
	return deleteByID(ctx, client, opDeleteContainerRegistry, containerRegistryPath, fieldRegistryID, in.RegistryID)
}

// PurgeContainerRegistryCache empties the cache of every upstream of a
// container virtual registry, through
// DELETE /virtual_registries/container/registries/:id/cache.
func PurgeContainerRegistryCache(ctx context.Context, client *gitlabclient.Client, in RegistryInput) error {
	return deleteByID(ctx, client, opPurgeContainerRegistry, containerRegistryCachePath, fieldRegistryID, in.RegistryID)
}

// ListMavenRegistries lists a group's Maven virtual registries, through
// GET /groups/:id/-/virtual_registries/packages/maven/registries.
func ListMavenRegistries(ctx context.Context, client *gitlabclient.Client, in GroupInput) (MavenRegistryListOutput, error) {
	rows, err := listRegistries[MavenRegistryOutput](ctx, client, opListMavenRegistries, mavenGroupRegistriesPath, in.GroupID)
	return MavenRegistryListOutput{Registries: rows}, err
}

// CreateMavenRegistry creates a Maven virtual registry in a group, through
// POST /groups/:id/-/virtual_registries/packages/maven/registries.
func CreateMavenRegistry(ctx context.Context, client *gitlabclient.Client, in RegistryCreateInput) (MavenRegistryOutput, error) {
	return createRegistry[MavenRegistryOutput](ctx, client, opCreateMavenRegistry, mavenGroupRegistriesPath, in)
}

// GetMavenRegistry reads one Maven virtual registry with its upstreams,
// through GET /virtual_registries/packages/maven/registries/:id.
func GetMavenRegistry(ctx context.Context, client *gitlabclient.Client, in RegistryInput) (MavenRegistryOutput, error) {
	return getByID[MavenRegistryOutput](ctx, client, opGetMavenRegistry, mavenRegistryPath, fieldRegistryID, in.RegistryID)
}

// UpdateMavenRegistry changes a Maven virtual registry, through
// PATCH /virtual_registries/packages/maven/registries/:id.
func UpdateMavenRegistry(ctx context.Context, client *gitlabclient.Client, in RegistryUpdateInput) error {
	return updateRegistry(ctx, client, opUpdateMavenRegistry, mavenRegistryPath, in)
}

// DeleteMavenRegistry deletes a Maven virtual registry, through
// DELETE /virtual_registries/packages/maven/registries/:id.
func DeleteMavenRegistry(ctx context.Context, client *gitlabclient.Client, in RegistryInput) error {
	return deleteByID(ctx, client, opDeleteMavenRegistry, mavenRegistryPath, fieldRegistryID, in.RegistryID)
}

// PurgeMavenRegistryCache empties the cache of every upstream of a Maven
// virtual registry, through
// DELETE /virtual_registries/packages/maven/registries/:id/cache.
func PurgeMavenRegistryCache(ctx context.Context, client *gitlabclient.Client, in RegistryInput) error {
	return deleteByID(ctx, client, opPurgeMavenRegistry, mavenRegistryCachePath, fieldRegistryID, in.RegistryID)
}

// ListNpmRegistries lists a group's npm virtual registries, through
// GET /groups/:id/-/virtual_registries/packages/npm/registries.
func ListNpmRegistries(ctx context.Context, client *gitlabclient.Client, in GroupInput) (NpmRegistryListOutput, error) {
	rows, err := listRegistries[NpmRegistryOutput](ctx, client, opListNpmRegistries, npmGroupRegistriesPath, in.GroupID)
	return NpmRegistryListOutput{Registries: rows}, err
}

// CreateNpmRegistry creates an npm virtual registry in a group, through
// POST /groups/:id/-/virtual_registries/packages/npm/registries.
func CreateNpmRegistry(ctx context.Context, client *gitlabclient.Client, in RegistryCreateInput) (NpmRegistryOutput, error) {
	return createRegistry[NpmRegistryOutput](ctx, client, opCreateNpmRegistry, npmGroupRegistriesPath, in)
}

// GetNpmRegistry reads one npm virtual registry with its upstreams, through
// GET /virtual_registries/packages/npm/registries/:id.
func GetNpmRegistry(ctx context.Context, client *gitlabclient.Client, in RegistryInput) (NpmRegistryOutput, error) {
	return getByID[NpmRegistryOutput](ctx, client, opGetNpmRegistry, npmRegistryPath, fieldRegistryID, in.RegistryID)
}

// UpdateNpmRegistry changes an npm virtual registry, through
// PATCH /virtual_registries/packages/npm/registries/:id.
func UpdateNpmRegistry(ctx context.Context, client *gitlabclient.Client, in RegistryUpdateInput) error {
	return updateRegistry(ctx, client, opUpdateNpmRegistry, npmRegistryPath, in)
}

// DeleteNpmRegistry deletes an npm virtual registry, through
// DELETE /virtual_registries/packages/npm/registries/:id.
func DeleteNpmRegistry(ctx context.Context, client *gitlabclient.Client, in RegistryInput) error {
	return deleteByID(ctx, client, opDeleteNpmRegistry, npmRegistryPath, fieldRegistryID, in.RegistryID)
}

// PurgeNpmRegistryCache empties the cache of every upstream of an npm
// virtual registry, through
// DELETE /virtual_registries/packages/npm/registries/:id/cache.
func PurgeNpmRegistryCache(ctx context.Context, client *gitlabclient.Client, in RegistryInput) error {
	return deleteByID(ctx, client, opPurgeNpmRegistry, npmRegistryCachePath, fieldRegistryID, in.RegistryID)
}

// listRegistries reads a group's registries of the kind pathFormat names,
// never nil so the structured output carries [] rather than null.
func listRegistries[T any](ctx context.Context, client *gitlabclient.Client, op, pathFormat string, group toolutil.StringOrInt) ([]T, error) {
	if err := checkGroup(op, group); err != nil {
		return nil, err
	}
	rows := []T{}
	if _, err := read(ctx, client, op, fmt.Sprintf(pathFormat, groupScope(group)), nil, &rows); err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []T{}
	}
	return rows, nil
}

// createRegistry creates a registry of the kind pathFormat names.
func createRegistry[T any](ctx context.Context, client *gitlabclient.Client, op, pathFormat string, in RegistryCreateInput) (T, error) {
	var out T
	if err := checkGroup(op, in.GroupID); err != nil {
		return out, err
	}
	if in.Name == "" {
		return out, toolutil.ErrRequiredString(op, "name")
	}
	body := registryCreateBody{Name: in.Name, Description: in.Description}
	err := write(ctx, client, op, http.MethodPost, fmt.Sprintf(pathFormat, groupScope(in.GroupID)), body, &out)
	return out, err
}

// getByID reads the object pathFormat names by its ID.
func getByID[T any](ctx context.Context, client *gitlabclient.Client, op, pathFormat, field string, id int64) (T, error) {
	var out T
	if err := checkID(op, field, id); err != nil {
		return out, err
	}
	_, err := read(ctx, client, op, fmt.Sprintf(pathFormat, id), nil, &out)
	return out, err
}

// updateRegistry changes a registry of the kind pathFormat names. GitLab
// answers a body naming nothing with 400 (at_least_one_of), so it is
// refused here first.
func updateRegistry(ctx context.Context, client *gitlabclient.Client, op, pathFormat string, in RegistryUpdateInput) error {
	if err := checkID(op, fieldRegistryID, in.RegistryID); err != nil {
		return err
	}
	if in.Name == nil && in.Description == nil {
		return errUpdateNothing(op, "name, description")
	}
	body := registryUpdateBody{Name: in.Name, Description: in.Description}
	return write(ctx, client, op, http.MethodPatch, fmt.Sprintf(pathFormat, in.RegistryID), body, nil)
}

// deleteByID sends the DELETE of the object pathFormat names by its ID,
// which GitLab answers with 204.
func deleteByID(ctx context.Context, client *gitlabclient.Client, op, pathFormat, field string, id int64) error {
	if err := checkID(op, field, id); err != nil {
		return err
	}
	return write(ctx, client, op, http.MethodDelete, fmt.Sprintf(pathFormat, id), nil, nil)
}
