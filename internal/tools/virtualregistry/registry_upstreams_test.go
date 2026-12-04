// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"context"
	"net/http"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// linkAnswer is the link GitLab answers an association with.
const linkAnswer = `{"id":8,"position":2,"registry_id":3,"upstream_id":5}`

// TestRegistryUpstreams_EveryAction_SendsItsRoute asserts the method, path
// and body each link action sends, for every kind.
func TestRegistryUpstreams_EveryAction_SendsItsRoute(t *testing.T) {
	associate := RegistryUpstreamAssociateInput{RegistryID: 3, UpstreamID: 5}
	associated := map[string]any{"registry_id": float64(3), "upstream_id": float64(5)}
	move := RegistryUpstreamMoveInput{RegistryUpstreamID: 8, Position: 2}
	moved := map[string]any{"position": float64(2)}
	runRouteCases(t, []routeCase{
		{
			name: "container add", answer: linkAnswer, method: http.MethodPost, path: "/api/v4/virtual_registries/container/registry_upstreams", body: associated,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return AssociateContainerUpstream(ctx, c, associate)
			},
		},
		{
			name: "container move", answer: `200`, method: http.MethodPatch, path: "/api/v4/virtual_registries/container/registry_upstreams/8", body: moved,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, MoveContainerUpstream(ctx, c, move)
			},
		},
		{
			name: "container remove", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/container/registry_upstreams/8",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, DisassociateContainerUpstream(ctx, c, RegistryUpstreamInput{RegistryUpstreamID: 8})
			},
		},
		{
			name: "maven add remote", answer: linkAnswer, method: http.MethodPost, path: "/api/v4/virtual_registries/packages/maven/registry_upstreams", body: associated,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return AssociateMavenUpstream(ctx, c, MavenRegistryUpstreamAssociateInput{RegistryID: 3, UpstreamID: 5})
			},
		},
		{
			name: "maven add local", answer: `{"id":9,"position":3,"registry_id":3,"local_upstream_id":2}`, method: http.MethodPost,
			path: "/api/v4/virtual_registries/packages/maven/registry_upstreams", body: map[string]any{"registry_id": float64(3), "local_upstream_id": float64(2)},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return AssociateMavenUpstream(ctx, c, MavenRegistryUpstreamAssociateInput{RegistryID: 3, LocalUpstreamID: 2})
			},
		},
		{
			name: "maven move", answer: `200`, method: http.MethodPatch, path: "/api/v4/virtual_registries/packages/maven/registry_upstreams/8", body: moved,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, MoveMavenUpstream(ctx, c, move)
			},
		},
		{
			name: "maven remove", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/packages/maven/registry_upstreams/8",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, DisassociateMavenUpstream(ctx, c, RegistryUpstreamInput{RegistryUpstreamID: 8})
			},
		},
		{
			name: "npm add", answer: linkAnswer, method: http.MethodPost, path: "/api/v4/virtual_registries/packages/npm/registry_upstreams", body: associated,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return AssociateNpmUpstream(ctx, c, associate)
			},
		},
		{
			name: "npm move", answer: `200`, method: http.MethodPatch, path: "/api/v4/virtual_registries/packages/npm/registry_upstreams/8", body: moved,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, MoveNpmUpstream(ctx, c, move)
			},
		},
		{
			name: "npm remove", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/packages/npm/registry_upstreams/8",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, DisassociateNpmUpstream(ctx, c, RegistryUpstreamInput{RegistryUpstreamID: 8})
			},
		},
	})
}

// TestRegistryUpstreams_InvalidInput_IsRefusedBeforeAnyRequest asserts the
// checks every link action makes before it sends anything, the position's
// range among them.
func TestRegistryUpstreams_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	runRefusalCases(t, []refusalCase{
		{name: "add without registry", want: "registry_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(AssociateContainerUpstream(ctx, c, RegistryUpstreamAssociateInput{UpstreamID: 5}))
		}},
		{name: "add without upstream", want: "upstream_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(AssociateNpmUpstream(ctx, c, RegistryUpstreamAssociateInput{RegistryID: 3}))
		}},
		{name: "maven add without registry", want: "registry_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(AssociateMavenUpstream(ctx, c, MavenRegistryUpstreamAssociateInput{UpstreamID: 5}))
		}},
		{name: "maven add naming neither", want: "exactly one", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(AssociateMavenUpstream(ctx, c, MavenRegistryUpstreamAssociateInput{RegistryID: 3}))
		}},
		{name: "maven add naming both", want: "exactly one", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(AssociateMavenUpstream(ctx, c, MavenRegistryUpstreamAssociateInput{RegistryID: 3, UpstreamID: 5, LocalUpstreamID: 2}))
		}},
		{name: "move without link", want: "registry_upstream_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return MoveMavenUpstream(ctx, c, RegistryUpstreamMoveInput{Position: 1})
		}},
		{name: "move to zero", want: "outside 1 to 20", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return MoveContainerUpstream(ctx, c, RegistryUpstreamMoveInput{RegistryUpstreamID: 8})
		}},
		{name: "move past twenty", want: "outside 1 to 20", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return MoveNpmUpstream(ctx, c, RegistryUpstreamMoveInput{RegistryUpstreamID: 8, Position: 21})
		}},
		{name: "remove without link", want: "registry_upstream_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DisassociateNpmUpstream(ctx, c, RegistryUpstreamInput{})
		}},
	})
}

// TestAssociateMavenUpstream_Local_KeepsTheLocalUpstream asserts that the
// link to a local upstream decodes its local_upstream_id.
func TestAssociateMavenUpstream_Local_KeepsTheLocalUpstream(t *testing.T) {
	client, _ := recordingClient(t, http.StatusCreated, `{"id":9,"position":3,"registry_id":3,"local_upstream_id":2}`)
	out, err := AssociateMavenUpstream(t.Context(), client, MavenRegistryUpstreamAssociateInput{RegistryID: 3, LocalUpstreamID: 2})
	if err != nil || out.LocalUpstreamID == nil || *out.LocalUpstreamID != 2 || out.Position != 3 {
		t.Errorf("AssociateMavenUpstream() = %+v, %v, want the local link at position 3", out, err)
	}
}
