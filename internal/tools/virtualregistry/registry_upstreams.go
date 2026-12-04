// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the link that places an upstream in a registry: its creation,
// then one link, which its PATCH moves and its DELETE removes.
const (
	containerRegistryUpstreamsLinkPath = "virtual_registries/container/registry_upstreams"
	containerRegistryUpstreamLinkPath  = "virtual_registries/container/registry_upstreams/%d"
	mavenRegistryUpstreamsLinkPath     = "virtual_registries/packages/maven/registry_upstreams"
	mavenRegistryUpstreamLinkPath      = "virtual_registries/packages/maven/registry_upstreams/%d"
	npmRegistryUpstreamsLinkPath       = "virtual_registries/packages/npm/registry_upstreams"
	npmRegistryUpstreamLinkPath        = "virtual_registries/packages/npm/registry_upstreams/%d"
)

// The operations the link errors name.
const (
	opAddContainerUpstream          = "associate container virtual registry upstream"
	opMoveContainerUpstream         = "move container virtual registry upstream"
	opDisassociateContainerUpstream = "disassociate container virtual registry upstream"
	opAddMavenUpstream              = "associate maven virtual registry upstream"
	opMoveMavenUpstream             = "move maven virtual registry upstream"
	opDisassociateMavenUpstream     = "disassociate maven virtual registry upstream"
	opAddNpmUpstream                = "associate npm virtual registry upstream"
	opMoveNpmUpstream               = "move npm virtual registry upstream"
	opDisassociateNpmUpstream       = "disassociate npm virtual registry upstream"
)

// The bounds GitLab holds a position to (values: 1..20), and the input field
// that names a link.
const (
	minPosition             = 1
	maxPosition             = 20
	fieldRegistryUpstreamID = "registry_upstream_id"
	errMavenUpstreamTarget  = "name exactly one of upstream_id and local_upstream_id: the remote or the local upstream to place in the registry"
)

// RegistryUpstreamAssociateInput names a registry and an upstream of the same
// group to place in it, last.
type RegistryUpstreamAssociateInput struct {
	RegistryID int64 `json:"registry_id" jsonschema:"Virtual registry ID,required"`
	UpstreamID int64 `json:"upstream_id" jsonschema:"ID of the upstream to place in the registry,required"`
}

// MavenRegistryUpstreamAssociateInput names a Maven registry and a remote or
// a local upstream of the same group to place in it, last.
type MavenRegistryUpstreamAssociateInput struct {
	RegistryID      int64 `json:"registry_id" jsonschema:"Maven virtual registry ID,required"`
	UpstreamID      int64 `json:"upstream_id,omitempty" jsonschema:"ID of the remote upstream to place in the registry. Exactly one of upstream_id and local_upstream_id"`
	LocalUpstreamID int64 `json:"local_upstream_id,omitempty" jsonschema:"ID of the local upstream to place in the registry. Exactly one of upstream_id and local_upstream_id"`
}

// RegistryUpstreamMoveInput names a link and the place to move its upstream
// to.
type RegistryUpstreamMoveInput struct {
	RegistryUpstreamID int64 `json:"registry_upstream_id" jsonschema:"Registry upstream ID: the id of the link between a registry and an upstream, as a registry's registry_upstreams list it,required"`
	Position           int64 `json:"position" jsonschema:"New place of the upstream in the registry, 1 (asked first) to 20,required"`
}

// ContainerRegistryUpstreamOutput is the link that placed a container
// upstream in a registry.
type ContainerRegistryUpstreamOutput struct {
	toolutil.HintableOutput
	UpstreamLink
}

// MavenRegistryUpstreamOutput is the link that placed a Maven upstream,
// remote or local, in a registry.
type MavenRegistryUpstreamOutput struct {
	toolutil.HintableOutput
	MavenUpstreamLink
}

// NpmRegistryUpstreamOutput is the link that placed an npm upstream in a
// registry.
type NpmRegistryUpstreamOutput struct {
	toolutil.HintableOutput
	UpstreamLink
}

// associateBody is the documented POST body of a link; the local upstream is
// Maven's alone.
type associateBody struct {
	RegistryID      int64 `json:"registry_id"`
	UpstreamID      int64 `json:"upstream_id,omitempty"`
	LocalUpstreamID int64 `json:"local_upstream_id,omitempty"`
}

// positionBody is the documented PATCH body of a link.
type positionBody struct {
	Position int64 `json:"position"`
}

// AssociateContainerUpstream places a container upstream last in a container
// registry, through POST /virtual_registries/container/registry_upstreams.
func AssociateContainerUpstream(ctx context.Context, client *gitlabclient.Client, in RegistryUpstreamAssociateInput) (ContainerRegistryUpstreamOutput, error) {
	return associate[ContainerRegistryUpstreamOutput](ctx, client, opAddContainerUpstream, containerRegistryUpstreamsLinkPath, in)
}

// MoveContainerUpstream moves a container upstream to another place in its
// registry, through PATCH /virtual_registries/container/registry_upstreams/:id,
// which GitLab answers without the link.
func MoveContainerUpstream(ctx context.Context, client *gitlabclient.Client, in RegistryUpstreamMoveInput) error {
	return move(ctx, client, opMoveContainerUpstream, containerRegistryUpstreamLinkPath, in)
}

// DisassociateContainerUpstream removes a container upstream from a
// registry, through DELETE /virtual_registries/container/registry_upstreams/:id.
// The upstream stays in the group.
func DisassociateContainerUpstream(ctx context.Context, client *gitlabclient.Client, in RegistryUpstreamInput) error {
	return deleteByID(ctx, client, opDisassociateContainerUpstream, containerRegistryUpstreamLinkPath, fieldRegistryUpstreamID, in.RegistryUpstreamID)
}

// AssociateMavenUpstream places a remote or a local Maven upstream last in a
// Maven registry, through POST /virtual_registries/packages/maven/registry_upstreams.
func AssociateMavenUpstream(ctx context.Context, client *gitlabclient.Client, in MavenRegistryUpstreamAssociateInput) (MavenRegistryUpstreamOutput, error) {
	var out MavenRegistryUpstreamOutput
	if err := checkID(opAddMavenUpstream, fieldRegistryID, in.RegistryID); err != nil {
		return out, err
	}
	if (in.UpstreamID > 0) == (in.LocalUpstreamID > 0) {
		return out, errors.New(opAddMavenUpstream + ": " + errMavenUpstreamTarget)
	}
	err := write(ctx, client, opAddMavenUpstream, http.MethodPost, mavenRegistryUpstreamsLinkPath, associateBody(in), &out)
	return out, err
}

// MoveMavenUpstream moves a Maven upstream to another place in its registry,
// through PATCH /virtual_registries/packages/maven/registry_upstreams/:id.
func MoveMavenUpstream(ctx context.Context, client *gitlabclient.Client, in RegistryUpstreamMoveInput) error {
	return move(ctx, client, opMoveMavenUpstream, mavenRegistryUpstreamLinkPath, in)
}

// DisassociateMavenUpstream removes a Maven upstream from a registry,
// through DELETE /virtual_registries/packages/maven/registry_upstreams/:id.
func DisassociateMavenUpstream(ctx context.Context, client *gitlabclient.Client, in RegistryUpstreamInput) error {
	return deleteByID(ctx, client, opDisassociateMavenUpstream, mavenRegistryUpstreamLinkPath, fieldRegistryUpstreamID, in.RegistryUpstreamID)
}

// AssociateNpmUpstream places an npm upstream last in an npm registry,
// through POST /virtual_registries/packages/npm/registry_upstreams.
func AssociateNpmUpstream(ctx context.Context, client *gitlabclient.Client, in RegistryUpstreamAssociateInput) (NpmRegistryUpstreamOutput, error) {
	return associate[NpmRegistryUpstreamOutput](ctx, client, opAddNpmUpstream, npmRegistryUpstreamsLinkPath, in)
}

// MoveNpmUpstream moves an npm upstream to another place in its registry,
// through PATCH /virtual_registries/packages/npm/registry_upstreams/:id.
func MoveNpmUpstream(ctx context.Context, client *gitlabclient.Client, in RegistryUpstreamMoveInput) error {
	return move(ctx, client, opMoveNpmUpstream, npmRegistryUpstreamLinkPath, in)
}

// DisassociateNpmUpstream removes an npm upstream from a registry, through
// DELETE /virtual_registries/packages/npm/registry_upstreams/:id.
func DisassociateNpmUpstream(ctx context.Context, client *gitlabclient.Client, in RegistryUpstreamInput) error {
	return deleteByID(ctx, client, opDisassociateNpmUpstream, npmRegistryUpstreamLinkPath, fieldRegistryUpstreamID, in.RegistryUpstreamID)
}

// associate places a remote upstream in the registry of the kind path names.
func associate[T any](ctx context.Context, client *gitlabclient.Client, op, path string, in RegistryUpstreamAssociateInput) (T, error) {
	var out T
	if err := checkID(op, fieldRegistryID, in.RegistryID); err != nil {
		return out, err
	}
	if err := checkID(op, fieldUpstreamID, in.UpstreamID); err != nil {
		return out, err
	}
	body := associateBody{RegistryID: in.RegistryID, UpstreamID: in.UpstreamID}
	err := write(ctx, client, op, http.MethodPost, path, body, &out)
	return out, err
}

// move sends a link's new position, refusing one GitLab's values range
// refuses.
func move(ctx context.Context, client *gitlabclient.Client, op, pathFormat string, in RegistryUpstreamMoveInput) error {
	if err := checkID(op, fieldRegistryUpstreamID, in.RegistryUpstreamID); err != nil {
		return err
	}
	if in.Position < minPosition || in.Position > maxPosition {
		return fmt.Errorf("%s: position %d is outside %d to %d", op, in.Position, minPosition, maxPosition)
	}
	return write(ctx, client, op, http.MethodPatch, fmt.Sprintf(pathFormat, in.RegistryUpstreamID), positionBody{Position: in.Position}, nil)
}
