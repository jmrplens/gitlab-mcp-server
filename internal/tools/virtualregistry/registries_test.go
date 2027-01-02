// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"context"
	"net/http"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// registryAnswer is a registry as GitLab renders one read alone: with its
// upstreams' places, the registry_id left out.
const registryAnswer = `{"id":3,"name":"docker | hub","description":"pulls","group_id":7,
	"created_at":"2026-11-02T10:00:00.000Z","updated_at":"2026-11-03T10:00:00.000Z",
	"registry_upstreams":[{"id":8,"position":1,"upstream_id":5}]}`

// mavenRegistryAnswer is a Maven registry whose second place holds a local
// upstream.
const mavenRegistryAnswer = `{"id":4,"name":"maven","group_id":7,
	"registry_upstreams":[{"id":9,"position":1,"upstream_id":5,"local_upstream_id":null},{"id":10,"position":2,"local_upstream_id":2}]}`

// TestRegistries_EveryAction_SendsItsRoute asserts the method, path and body
// each registry action sends, for every kind.
func TestRegistries_EveryAction_SendsItsRoute(t *testing.T) {
	name, description := "renamed", "described"
	update := RegistryUpdateInput{RegistryID: 3, Name: &name, Description: &description}
	created := map[string]any{"name": "reg", "description": "d"}
	changed := map[string]any{"name": "renamed", "description": "described"}
	create := RegistryCreateInput{GroupID: "top/sub", Name: "reg", Description: "d"}
	runRouteCases(t, []routeCase{
		{
			name: "container list", answer: `[` + registryAnswer + `]`, method: http.MethodGet, path: "/api/v4/groups/top%2Fsub/-/virtual_registries/container/registries",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return ListContainerRegistries(ctx, c, GroupInput{GroupID: "top/sub"})
			},
		},
		{
			name: "container create", answer: registryAnswer, method: http.MethodPost, path: "/api/v4/groups/top%2Fsub/-/virtual_registries/container/registries", body: created,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return CreateContainerRegistry(ctx, c, create)
			},
		},
		{
			name: "container get", answer: registryAnswer, method: http.MethodGet, path: "/api/v4/virtual_registries/container/registries/3",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return GetContainerRegistry(ctx, c, RegistryInput{RegistryID: 3})
			},
		},
		{
			name: "container update", answer: `200`, method: http.MethodPatch, path: "/api/v4/virtual_registries/container/registries/3", body: changed,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, UpdateContainerRegistry(ctx, c, update)
			},
		},
		{
			name: "container update the description alone", answer: `200`, method: http.MethodPatch, path: "/api/v4/virtual_registries/container/registries/3",
			body: map[string]any{"description": "described"},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, UpdateContainerRegistry(ctx, c, RegistryUpdateInput{RegistryID: 3, Description: &description})
			},
		},
		{
			name: "container delete", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/container/registries/3",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, DeleteContainerRegistry(ctx, c, RegistryInput{RegistryID: 3})
			},
		},
		{
			name: "container purge", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/container/registries/3/cache",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, PurgeContainerRegistryCache(ctx, c, RegistryInput{RegistryID: 3})
			},
		},
		{
			name: "maven list", answer: `[]`, method: http.MethodGet, path: "/api/v4/groups/7/-/virtual_registries/packages/maven/registries",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return ListMavenRegistries(ctx, c, GroupInput{GroupID: "7"})
			},
		},
		{
			name: "maven create", answer: mavenRegistryAnswer, method: http.MethodPost, path: "/api/v4/groups/top%2Fsub/-/virtual_registries/packages/maven/registries", body: created,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return CreateMavenRegistry(ctx, c, create)
			},
		},
		{
			name: "maven get", answer: mavenRegistryAnswer, method: http.MethodGet, path: "/api/v4/virtual_registries/packages/maven/registries/3",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return GetMavenRegistry(ctx, c, RegistryInput{RegistryID: 3})
			},
		},
		{
			name: "maven update", answer: `200`, method: http.MethodPatch, path: "/api/v4/virtual_registries/packages/maven/registries/3", body: changed,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, UpdateMavenRegistry(ctx, c, update)
			},
		},
		{
			name: "maven delete", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/packages/maven/registries/3",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, DeleteMavenRegistry(ctx, c, RegistryInput{RegistryID: 3})
			},
		},
		{
			name: "maven purge", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/packages/maven/registries/3/cache",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, PurgeMavenRegistryCache(ctx, c, RegistryInput{RegistryID: 3})
			},
		},
		{
			name: "npm list", answer: `[]`, method: http.MethodGet, path: "/api/v4/groups/7/-/virtual_registries/packages/npm/registries",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return ListNpmRegistries(ctx, c, GroupInput{GroupID: "7"})
			},
		},
		{
			name: "npm create", answer: registryAnswer, method: http.MethodPost, path: "/api/v4/groups/top%2Fsub/-/virtual_registries/packages/npm/registries", body: created,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return CreateNpmRegistry(ctx, c, create)
			},
		},
		{
			name: "npm get", answer: registryAnswer, method: http.MethodGet, path: "/api/v4/virtual_registries/packages/npm/registries/3",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return GetNpmRegistry(ctx, c, RegistryInput{RegistryID: 3})
			},
		},
		{
			name: "npm update", answer: `200`, method: http.MethodPatch, path: "/api/v4/virtual_registries/packages/npm/registries/3", body: changed,
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, UpdateNpmRegistry(ctx, c, update)
			},
		},
		{
			name: "npm update name only", answer: `200`, method: http.MethodPatch, path: "/api/v4/virtual_registries/packages/npm/registries/3", body: map[string]any{"name": "renamed"},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, UpdateNpmRegistry(ctx, c, RegistryUpdateInput{RegistryID: 3, Name: &name})
			},
		},
		{
			name: "npm delete", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/packages/npm/registries/3",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, DeleteNpmRegistry(ctx, c, RegistryInput{RegistryID: 3})
			},
		},
		{
			name: "npm purge", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/packages/npm/registries/3/cache",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, PurgeNpmRegistryCache(ctx, c, RegistryInput{RegistryID: 3})
			},
		},
	})
}

// TestRegistries_InvalidInput_IsRefusedBeforeAnyRequest asserts the checks
// every registry action makes before it sends anything.
func TestRegistries_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	runRefusalCases(t, []refusalCase{
		{name: "list without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(ListContainerRegistries(ctx, c, GroupInput{}))
		}},
		{name: "create without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(CreateMavenRegistry(ctx, c, RegistryCreateInput{Name: "n"}))
		}},
		{name: "create without name", want: "name", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(CreateNpmRegistry(ctx, c, RegistryCreateInput{GroupID: "g"}))
		}},
		{name: "get without registry", want: "registry_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(GetMavenRegistry(ctx, c, RegistryInput{}))
		}},
		{name: "update without registry", want: "registry_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return UpdateContainerRegistry(ctx, c, RegistryUpdateInput{})
		}},
		{name: "update naming nothing", want: "at least one", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return UpdateMavenRegistry(ctx, c, RegistryUpdateInput{RegistryID: 3})
		}},
		{name: "delete without registry", want: "registry_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteNpmRegistry(ctx, c, RegistryInput{RegistryID: -1})
		}},
	})
}

// TestGetContainerRegistry_Answer_KeepsEveryFieldAndPlace asserts the decoded
// registry and its upstreams' places.
func TestGetContainerRegistry_Answer_KeepsEveryFieldAndPlace(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, registryAnswer)
	out, err := GetContainerRegistry(t.Context(), client, RegistryInput{RegistryID: 3})
	if err != nil {
		t.Fatalf("GetContainerRegistry() error: %v", err)
	}
	if out.ID != 3 || out.Name != "docker | hub" || out.Description != "pulls" || out.GroupID != 7 || out.CreatedAt == "" {
		t.Errorf("registry = %+v, want the answer's fields", out.RegistryFields)
	}
	if len(out.RegistryUpstreams) != 1 || out.RegistryUpstreams[0] != (UpstreamLink{ID: 8, Position: 1, UpstreamID: 5}) {
		t.Errorf("places = %+v, want the one place", out.RegistryUpstreams)
	}
}

// TestGetMavenRegistry_LocalPlace_KeepsItsLocalUpstream asserts that a
// Maven place holding a local upstream keeps its local_upstream_id and a
// remote one has none.
func TestGetMavenRegistry_LocalPlace_KeepsItsLocalUpstream(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, mavenRegistryAnswer)
	out, err := GetMavenRegistry(t.Context(), client, RegistryInput{RegistryID: 4})
	if err != nil {
		t.Fatalf("GetMavenRegistry() error: %v", err)
	}
	if len(out.RegistryUpstreams) != 2 || out.RegistryUpstreams[0].LocalUpstreamID != nil ||
		out.RegistryUpstreams[1].LocalUpstreamID == nil || *out.RegistryUpstreams[1].LocalUpstreamID != 2 {
		t.Errorf("places = %+v, want a remote and a local one", out.RegistryUpstreams)
	}
}

// TestListRegistries_Answers_AreNeverNil asserts that an empty listing and a
// null one reach the output as [] rather than null, and that a refusal is
// returned.
func TestListRegistries_Answers_AreNeverNil(t *testing.T) {
	for _, answer := range []string{`[]`, `null`} {
		t.Run(answer, func(t *testing.T) {
			client, _ := recordingClient(t, http.StatusOK, answer)
			out, err := ListNpmRegistries(t.Context(), client, GroupInput{GroupID: "g"})
			if err != nil || out.Registries == nil {
				t.Errorf("ListNpmRegistries() = %#v, %v, want an empty list", out.Registries, err)
			}
		})
	}
	t.Run("refused", func(t *testing.T) {
		client, _ := recordingClient(t, http.StatusNotFound, `{"message":"404 Not found"}`)
		if _, err := ListMavenRegistries(t.Context(), client, GroupInput{GroupID: "g"}); err == nil {
			t.Error("ListMavenRegistries() error = nil, want the refusal")
		}
	})
}
