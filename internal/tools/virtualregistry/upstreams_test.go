// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"context"
	"net/http"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// containerUpstreamAnswer is a container upstream as GitLab renders it read
// through a registry, with the place it holds there.
const containerUpstreamAnswer = `{"id":5,"name":"hub","description":"docker hub","group_id":7,"url":"https://registry-1.docker.io",
	"username":"bot","cache_validity_hours":24,"created_at":"2026-11-02T10:00:00.000Z","updated_at":"2026-11-02T10:00:00.000Z",
	"registry_upstream":{"id":8,"position":1,"registry_id":3}}`

// mavenLocalUpstreamAnswer is a local Maven upstream read alone, with every
// place it holds.
const mavenLocalUpstreamAnswer = `{"id":2,"name":"ours","group_id":7,"upstream_type":"local","local_project_id":11,
	"cache_validity_hours":24,"metadata_cache_validity_hours":1,
	"registry_upstreams":[{"id":10,"position":2,"registry_id":4,"local_upstream_id":2}]}`

// testAnswer is GitLab's verdict on an upstream it could not reach.
const testAnswer = `{"success":false,"result":"Error: 401 - Unauthorized"}`

// TestContainerUpstreams_EveryAction_SendsItsRoute asserts the method, path,
// body and query each container upstream action sends, every field it
// offers included.
func TestContainerUpstreams_EveryAction_SendsItsRoute(t *testing.T) {
	hours := int64(12)
	name, description, url, username, password := "renamed", "described", "https://mirror.example.com", "u", "p"
	runRouteCases(t, []routeCase{
		{
			name: "container group list", answer: `[` + containerUpstreamAnswer + `]`, method: http.MethodGet,
			path: "/api/v4/groups/top%2Fsub/-/virtual_registries/container/upstreams", query: map[string]string{"upstream_name": "hub", "page": "2", "per_page": "5"},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return ListContainerUpstreams(ctx, c, UpstreamListInput{GroupID: "top/sub", UpstreamName: "hub", Page: 2, PerPage: 5})
			},
		},
		{
			name: "container test url", answer: testAnswer, method: http.MethodPost, path: "/api/v4/groups/7/-/virtual_registries/container/upstreams/test",
			body: map[string]any{"url": "https://registry-1.docker.io", "username": "u", "password": "p"},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return TestContainerUpstreamURL(ctx, c, UpstreamTestURLInput{GroupID: "7", URL: "https://registry-1.docker.io", Username: "u", Password: "p"})
			},
		},
		{
			name: "container registry upstreams", answer: `[` + containerUpstreamAnswer + `]`, method: http.MethodGet, path: "/api/v4/virtual_registries/container/registries/3/upstreams",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return ListContainerRegistryUpstreams(ctx, c, RegistryInput{RegistryID: 3})
			},
		},
		{
			name: "container create", answer: containerUpstreamAnswer, method: http.MethodPost, path: "/api/v4/virtual_registries/container/registries/3/upstreams",
			body: map[string]any{"name": "hub", "url": "https://registry-1.docker.io", "description": "d", "username": "u", "password": "p", "cache_validity_hours": float64(12)},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return CreateContainerUpstream(ctx, c, ContainerUpstreamCreateInput{RegistryID: 3, Name: "hub", URL: "https://registry-1.docker.io", Description: "d", Username: "u", Password: "p", CacheValidityHours: &hours})
			},
		},
		{
			name: "container get", answer: containerUpstreamAnswer, method: http.MethodGet, path: "/api/v4/virtual_registries/container/upstreams/5",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return GetContainerUpstream(ctx, c, UpstreamInput{UpstreamID: 5})
			},
		},
		{
			name: "container update", answer: `200`, method: http.MethodPatch, path: "/api/v4/virtual_registries/container/upstreams/5",
			body: map[string]any{"name": "renamed", "cache_validity_hours": float64(12)},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, UpdateContainerUpstream(ctx, c, ContainerUpstreamUpdateInput{UpstreamID: 5, Name: &name, CacheValidityHours: &hours})
			},
		},
		{
			name: "container update every field", answer: `200`, method: http.MethodPatch, path: "/api/v4/virtual_registries/container/upstreams/5",
			body: map[string]any{
				"name": "renamed", "description": "described", "url": "https://mirror.example.com", "username": "u", "password": "p",
				"cache_validity_hours": float64(12),
			},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, UpdateContainerUpstream(ctx, c, ContainerUpstreamUpdateInput{
					UpstreamID: 5, Name: &name, Description: &description, URL: &url, Username: &username, Password: &password, CacheValidityHours: &hours,
				})
			},
		},
		{
			name: "container delete", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/container/upstreams/5",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, DeleteContainerUpstream(ctx, c, UpstreamInput{UpstreamID: 5})
			},
		},
		{
			name: "container purge", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/container/upstreams/5/cache",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, PurgeContainerUpstreamCache(ctx, c, UpstreamInput{UpstreamID: 5})
			},
		},
		{
			name: "container test", answer: testAnswer, method: http.MethodPost, path: "/api/v4/virtual_registries/container/upstreams/5/test",
			body: map[string]any{"username": "other"},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return TestContainerUpstream(ctx, c, UpstreamTestInput{UpstreamID: 5, Username: "other"})
			},
		},
		{
			name: "container test every field", answer: testAnswer, method: http.MethodPost, path: "/api/v4/virtual_registries/container/upstreams/5/test",
			body: map[string]any{"url": "https://mirror.example.com", "username": "u", "password": "p"},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return TestContainerUpstream(ctx, c, UpstreamTestInput{UpstreamID: 5, URL: url, Username: username, Password: password})
			},
		},
	})
}

// TestMavenUpstreams_EveryAction_SendsItsRoute asserts the method, path, body
// and query each Maven upstream action sends, local upstreams and every field
// each offers included.
func TestMavenUpstreams_EveryAction_SendsItsRoute(t *testing.T) {
	hours, metadata := int64(12), int64(2)
	name, description, url, username, password := "renamed", "described", "https://mirror.example.com", "u", "p"
	runRouteCases(t, []routeCase{
		{
			name: "maven group list", answer: `[` + mavenLocalUpstreamAnswer + `]`, method: http.MethodGet,
			path: "/api/v4/groups/7/-/virtual_registries/packages/maven/upstreams",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return ListMavenUpstreams(ctx, c, UpstreamListInput{GroupID: "7"})
			},
		},
		{
			name: "maven group list every filter", answer: `[` + mavenLocalUpstreamAnswer + `]`, method: http.MethodGet,
			path: "/api/v4/groups/7/-/virtual_registries/packages/maven/upstreams", query: map[string]string{"upstream_name": "ours", "page": "2", "per_page": "5"},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return ListMavenUpstreams(ctx, c, UpstreamListInput{GroupID: "7", UpstreamName: "ours", Page: 2, PerPage: 5})
			},
		},
		{
			name: "maven test url", answer: `{"success":true}`, method: http.MethodPost, path: "/api/v4/groups/7/-/virtual_registries/packages/maven/upstreams/test",
			body: map[string]any{"url": "https://repo.maven.apache.org/maven2"},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return TestMavenUpstreamURL(ctx, c, UpstreamTestURLInput{GroupID: "7", URL: "https://repo.maven.apache.org/maven2"})
			},
		},
		{
			name: "maven test url with credentials", answer: `{"success":true}`, method: http.MethodPost, path: "/api/v4/groups/7/-/virtual_registries/packages/maven/upstreams/test",
			body: map[string]any{"url": "https://repo.maven.apache.org/maven2", "username": "u", "password": "p"},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return TestMavenUpstreamURL(ctx, c, UpstreamTestURLInput{GroupID: "7", URL: "https://repo.maven.apache.org/maven2", Username: username, Password: password})
			},
		},
		{
			name: "maven registry upstreams", answer: `[]`, method: http.MethodGet, path: "/api/v4/virtual_registries/packages/maven/registries/4/upstreams",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return ListMavenRegistryUpstreams(ctx, c, RegistryInput{RegistryID: 4})
			},
		},
		{
			name: "maven create", answer: mavenLocalUpstreamAnswer, method: http.MethodPost, path: "/api/v4/virtual_registries/packages/maven/registries/4/upstreams",
			body: map[string]any{"name": "central", "url": "https://repo.maven.apache.org/maven2", "metadata_cache_validity_hours": float64(2)},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return CreateMavenUpstream(ctx, c, MavenUpstreamCreateInput{RegistryID: 4, Name: "central", URL: "https://repo.maven.apache.org/maven2", MetadataCacheValidityHours: &metadata})
			},
		},
		{
			name: "maven create every field", answer: mavenLocalUpstreamAnswer, method: http.MethodPost, path: "/api/v4/virtual_registries/packages/maven/registries/4/upstreams",
			body: map[string]any{
				"name": "central", "url": "https://repo.maven.apache.org/maven2", "description": "described", "username": "u", "password": "p",
				"cache_validity_hours": float64(12), "metadata_cache_validity_hours": float64(2),
			},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return CreateMavenUpstream(ctx, c, MavenUpstreamCreateInput{
					RegistryID: 4, Name: "central", URL: "https://repo.maven.apache.org/maven2", Description: description, Username: username,
					Password: password, CacheValidityHours: &hours, MetadataCacheValidityHours: &metadata,
				})
			},
		},
		{
			name: "maven local create", answer: mavenLocalUpstreamAnswer, method: http.MethodPost, path: "/api/v4/virtual_registries/packages/maven/registries/4/local/upstreams",
			body: map[string]any{"name": "ours", "local_project_id": float64(11), "cache_validity_hours": float64(12)},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return CreateMavenLocalUpstream(ctx, c, MavenLocalUpstreamCreateInput{RegistryID: 4, Name: "ours", LocalProjectID: 11, CacheValidityHours: &hours})
			},
		},
		{
			name: "maven local create for a group", answer: mavenLocalUpstreamAnswer, method: http.MethodPost, path: "/api/v4/virtual_registries/packages/maven/registries/4/local/upstreams",
			body: map[string]any{
				"name": "ours", "description": "described", "local_group_id": float64(9), "cache_validity_hours": float64(12),
				"metadata_cache_validity_hours": float64(2),
			},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return CreateMavenLocalUpstream(ctx, c, MavenLocalUpstreamCreateInput{
					RegistryID: 4, Name: "ours", Description: description, LocalGroupID: 9, CacheValidityHours: &hours, MetadataCacheValidityHours: &metadata,
				})
			},
		},
		{
			name: "maven get", answer: mavenLocalUpstreamAnswer, method: http.MethodGet, path: "/api/v4/virtual_registries/packages/maven/upstreams/5",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return GetMavenUpstream(ctx, c, UpstreamInput{UpstreamID: 5})
			},
		},
		{
			name: "maven local get", answer: mavenLocalUpstreamAnswer, method: http.MethodGet, path: "/api/v4/virtual_registries/packages/maven/local/upstreams/2",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return GetMavenLocalUpstream(ctx, c, UpstreamInput{UpstreamID: 2})
			},
		},
		{
			name: "maven update", answer: `200`, method: http.MethodPatch, path: "/api/v4/virtual_registries/packages/maven/upstreams/5",
			body: map[string]any{"metadata_cache_validity_hours": float64(2)},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, UpdateMavenUpstream(ctx, c, MavenUpstreamUpdateInput{UpstreamID: 5, MetadataCacheValidityHours: &metadata})
			},
		},
		{
			name: "maven update every field", answer: `200`, method: http.MethodPatch, path: "/api/v4/virtual_registries/packages/maven/upstreams/5",
			body: map[string]any{
				"name": "renamed", "description": "described", "url": "https://mirror.example.com", "username": "u", "password": "p",
				"cache_validity_hours": float64(12), "metadata_cache_validity_hours": float64(2),
			},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, UpdateMavenUpstream(ctx, c, MavenUpstreamUpdateInput{
					UpstreamID: 5, Name: &name, Description: &description, URL: &url, Username: &username, Password: &password,
					CacheValidityHours: &hours, MetadataCacheValidityHours: &metadata,
				})
			},
		},
		{
			name: "maven local update", answer: `200`, method: http.MethodPatch, path: "/api/v4/virtual_registries/packages/maven/local/upstreams/2",
			body: map[string]any{"name": "renamed"},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, UpdateMavenLocalUpstream(ctx, c, MavenLocalUpstreamUpdateInput{UpstreamID: 2, Name: &name})
			},
		},
		{
			name: "maven local update every field", answer: `200`, method: http.MethodPatch, path: "/api/v4/virtual_registries/packages/maven/local/upstreams/2",
			body: map[string]any{
				"name": "renamed", "description": "described", "cache_validity_hours": float64(12), "metadata_cache_validity_hours": float64(2),
			},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, UpdateMavenLocalUpstream(ctx, c, MavenLocalUpstreamUpdateInput{
					UpstreamID: 2, Name: &name, Description: &description, CacheValidityHours: &hours, MetadataCacheValidityHours: &metadata,
				})
			},
		},
		{
			name: "maven delete", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/packages/maven/upstreams/5",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, DeleteMavenUpstream(ctx, c, UpstreamInput{UpstreamID: 5})
			},
		},
		{
			name: "maven local delete", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/packages/maven/local/upstreams/2",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, DeleteMavenLocalUpstream(ctx, c, UpstreamInput{UpstreamID: 2})
			},
		},
		{
			name: "maven purge", status: http.StatusNoContent, method: http.MethodDelete, path: "/api/v4/virtual_registries/packages/maven/upstreams/5/cache",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return nil, PurgeMavenUpstreamCache(ctx, c, UpstreamInput{UpstreamID: 5})
			},
		},
		{
			name: "maven test", answer: testAnswer, method: http.MethodPost, path: "/api/v4/virtual_registries/packages/maven/upstreams/5/test",
			body: map[string]any{"url": "https://example.com/maven", "password": "p"},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return TestMavenUpstream(ctx, c, UpstreamTestInput{UpstreamID: 5, URL: "https://example.com/maven", Password: "p"})
			},
		},
		{
			name: "maven test every field", answer: testAnswer, method: http.MethodPost, path: "/api/v4/virtual_registries/packages/maven/upstreams/5/test",
			body: map[string]any{"url": "https://mirror.example.com", "username": "u", "password": "p"},
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return TestMavenUpstream(ctx, c, UpstreamTestInput{UpstreamID: 5, URL: url, Username: username, Password: password})
			},
		},
		{
			name: "maven test stored", answer: `{"success":true}`, method: http.MethodGet, path: "/api/v4/virtual_registries/packages/maven/upstreams/5/test",
			call: func(ctx context.Context, c *gitlabclient.Client) (any, error) {
				return TestMavenUpstreamStored(ctx, c, UpstreamInput{UpstreamID: 5})
			},
		},
	})
}

// TestUpdateUpstream_OneField_SendsThatFieldAlone asserts that an update of a
// remote or a local Maven upstream naming any one field is sent, and sends
// nothing else. A username or a password goes alone here, unlike on a create
// or a test, since the upstream may hold the other half already.
func TestUpdateUpstream_OneField_SendsThatFieldAlone(t *testing.T) {
	text, url, hours := "changed", "https://mirror.example.com", int64(0)
	const remotePath, localPath = "/api/v4/virtual_registries/packages/maven/upstreams/5", "/api/v4/virtual_registries/packages/maven/local/upstreams/2"
	remote := func(in MavenUpstreamUpdateInput) func(context.Context, *gitlabclient.Client) (any, error) {
		in.UpstreamID = 5
		return func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return nil, UpdateMavenUpstream(ctx, c, in)
		}
	}
	local := func(in MavenLocalUpstreamUpdateInput) func(context.Context, *gitlabclient.Client) (any, error) {
		in.UpstreamID = 2
		return func(ctx context.Context, c *gitlabclient.Client) (any, error) {
			return nil, UpdateMavenLocalUpstream(ctx, c, in)
		}
	}
	tests := []struct {
		name string
		path string
		call func(context.Context, *gitlabclient.Client) (any, error)
		body map[string]any
	}{
		{"remote description", remotePath, remote(MavenUpstreamUpdateInput{Description: &text}), map[string]any{"description": text}},
		{"remote url", remotePath, remote(MavenUpstreamUpdateInput{URL: &url}), map[string]any{"url": url}},
		{"remote username", remotePath, remote(MavenUpstreamUpdateInput{Username: &text}), map[string]any{"username": text}},
		{"remote password", remotePath, remote(MavenUpstreamUpdateInput{Password: &text}), map[string]any{"password": text}},
		{"remote cache validity", remotePath, remote(MavenUpstreamUpdateInput{CacheValidityHours: &hours}), map[string]any{"cache_validity_hours": float64(0)}},
		{"local description", localPath, local(MavenLocalUpstreamUpdateInput{Description: &text}), map[string]any{"description": text}},
		{"local cache validity", localPath, local(MavenLocalUpstreamUpdateInput{CacheValidityHours: &hours}), map[string]any{"cache_validity_hours": float64(0)}},
		{"local metadata cache validity", localPath, local(MavenLocalUpstreamUpdateInput{MetadataCacheValidityHours: &hours}), map[string]any{"metadata_cache_validity_hours": float64(0)}},
	}
	cases := make([]routeCase, 0, len(tests))
	for _, tt := range tests {
		cases = append(cases, routeCase{name: tt.name, answer: `200`, method: http.MethodPatch, path: tt.path, body: tt.body, call: tt.call})
	}
	runRouteCases(t, cases)
}

// TestUpstreams_InvalidInput_IsRefusedBeforeAnyRequest asserts the checks
// every upstream action makes before it sends anything.
func TestUpstreams_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	empty := ""
	runRefusalCases(t, []refusalCase{
		{name: "group list without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(ListMavenUpstreams(ctx, c, UpstreamListInput{}))
		}},
		{name: "test url without group", want: "group_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(TestContainerUpstreamURL(ctx, c, UpstreamTestURLInput{URL: "https://x"}))
		}},
		{name: "test url without url", want: "url", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(TestMavenUpstreamURL(ctx, c, UpstreamTestURLInput{GroupID: "g"}))
		}},
		{name: "test url with a lone username", want: "together", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(TestMavenUpstreamURL(ctx, c, UpstreamTestURLInput{GroupID: "g", URL: "https://x", Username: "u"}))
		}},
		{name: "registry upstreams without registry", want: "registry_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(ListContainerRegistryUpstreams(ctx, c, RegistryInput{}))
		}},
		{name: "create without registry", want: "registry_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(CreateContainerUpstream(ctx, c, ContainerUpstreamCreateInput{Name: "n", URL: "https://x"}))
		}},
		{name: "create without name", want: "name", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(CreateMavenUpstream(ctx, c, MavenUpstreamCreateInput{RegistryID: 4, URL: "https://x"}))
		}},
		{name: "create without url", want: "url", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(CreateMavenUpstream(ctx, c, MavenUpstreamCreateInput{RegistryID: 4, Name: "n"}))
		}},
		{name: "create with a lone password", want: "together", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(CreateContainerUpstream(ctx, c, ContainerUpstreamCreateInput{RegistryID: 3, Name: "n", URL: "https://x", Password: "p"}))
		}},
		{name: "local create without registry", want: "registry_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(CreateMavenLocalUpstream(ctx, c, MavenLocalUpstreamCreateInput{Name: "n", LocalGroupID: 1}))
		}},
		{name: "local create without name", want: "name", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(CreateMavenLocalUpstream(ctx, c, MavenLocalUpstreamCreateInput{RegistryID: 4, LocalGroupID: 1}))
		}},
		{name: "local create with no target", want: "exactly one", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(CreateMavenLocalUpstream(ctx, c, MavenLocalUpstreamCreateInput{RegistryID: 4, Name: "n"}))
		}},
		{name: "local create with both targets", want: "exactly one", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(CreateMavenLocalUpstream(ctx, c, MavenLocalUpstreamCreateInput{RegistryID: 4, Name: "n", LocalGroupID: 1, LocalProjectID: 2}))
		}},
		{name: "update without upstream", want: "upstream_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return UpdateContainerUpstream(ctx, c, ContainerUpstreamUpdateInput{Name: &empty})
		}},
		{name: "update naming nothing", want: "cache_validity_hours", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return UpdateMavenUpstream(ctx, c, MavenUpstreamUpdateInput{UpstreamID: 5})
		}},
		{name: "local update naming nothing", want: "metadata_cache_validity_hours", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return UpdateMavenLocalUpstream(ctx, c, MavenLocalUpstreamUpdateInput{UpstreamID: 2})
		}},
		{name: "test without upstream", want: "upstream_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(TestContainerUpstream(ctx, c, UpstreamTestInput{}))
		}},
		{name: "stored test without upstream", want: "upstream_id", call: func(ctx context.Context, c *gitlabclient.Client) error {
			return ignore(TestMavenUpstreamStored(ctx, c, UpstreamInput{}))
		}},
	})
}

// TestListContainerUpstreams_Page_KeepsItsPaginationAndPlace asserts the
// decoded upstream, the place it holds and the page GitLab's headers name.
func TestListContainerUpstreams_Page_KeepsItsPaginationAndPlace(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, `[`+containerUpstreamAnswer+`]`)
	out, err := ListContainerUpstreams(t.Context(), client, UpstreamListInput{GroupID: "g"})
	if err != nil {
		t.Fatalf("ListContainerUpstreams() error: %v", err)
	}
	if len(out.Upstreams) != 1 || out.Upstreams[0].URL != "https://registry-1.docker.io" || out.Upstreams[0].RegistryUpstream == nil ||
		out.Upstreams[0].RegistryUpstream.RegistryID != 3 {
		t.Errorf("upstreams = %+v, want the upstream with its place", out.Upstreams)
	}
	if out.Pagination.Page != 2 || out.Pagination.NextPage != 3 {
		t.Errorf("pagination = %+v, want page 2 with page 3 next", out.Pagination)
	}
}

// TestUpstreamLists_NullAnswer_IsAnEmptyList asserts that a null answer
// reaches every listing as [] and that a refusal is returned.
func TestUpstreamLists_NullAnswer_IsAnEmptyList(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, `null`)
	group, err := ListMavenUpstreams(t.Context(), client, UpstreamListInput{GroupID: "g"})
	if err != nil || group.Upstreams == nil {
		t.Errorf("ListMavenUpstreams() = %#v, %v, want an empty list", group.Upstreams, err)
	}
	registry, err := ListMavenRegistryUpstreams(t.Context(), client, RegistryInput{RegistryID: 4})
	if err != nil || registry.Upstreams == nil {
		t.Errorf("ListMavenRegistryUpstreams() = %#v, %v, want an empty list", registry.Upstreams, err)
	}
	refused, _ := recordingClient(t, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	if _, groupErr := ListContainerUpstreams(t.Context(), refused, UpstreamListInput{GroupID: "g"}); groupErr == nil {
		t.Error("ListContainerUpstreams() error = nil, want the refusal")
	}
	if _, registryErr := ListContainerRegistryUpstreams(t.Context(), refused, RegistryInput{RegistryID: 3}); registryErr == nil {
		t.Error("ListContainerRegistryUpstreams() error = nil, want the refusal")
	}
}

// TestGetMavenLocalUpstream_Answer_KeepsTheTargetAndPlaces asserts a local
// upstream's target project and places, and no URL.
func TestGetMavenLocalUpstream_Answer_KeepsTheTargetAndPlaces(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, mavenLocalUpstreamAnswer)
	out, err := GetMavenLocalUpstream(t.Context(), client, UpstreamInput{UpstreamID: 2})
	if err != nil {
		t.Fatalf("GetMavenLocalUpstream() error: %v", err)
	}
	if out.UpstreamType != "local" || out.LocalProjectID == nil || *out.LocalProjectID != 11 || out.URL != "" ||
		out.MetadataCacheValidityHours != 1 || len(out.RegistryUpstreams) != 1 {
		t.Errorf("local upstream = %+v, want project 11 and one place", out)
	}
}

// TestTestContainerUpstream_Failure_KeepsGitLabsVerdict asserts that an
// upstream GitLab could not reach is a successful call carrying the error.
func TestTestContainerUpstream_Failure_KeepsGitLabsVerdict(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, testAnswer)
	out, err := TestContainerUpstream(t.Context(), client, UpstreamTestInput{UpstreamID: 5})
	if err != nil || out.Success || out.Result != "Error: 401 - Unauthorized" {
		t.Errorf("TestContainerUpstream() = %+v, %v, want the failed verdict", out, err)
	}
}
