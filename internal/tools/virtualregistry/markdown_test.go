// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// local is a local upstream ID a Maven place names.
var local = int64(2)

// TestFormatters_EveryOutput_RendersItsFieldsAndHints renders every output
// type and asserts the text each must carry: the escaped GitLab text, the
// rows of the nested tables, and the action its hints name.
func TestFormatters_EveryOutput_RendersItsFieldsAndHints(t *testing.T) {
	fields := RegistryFields{ID: 3, Name: "docker | hub", Description: "pulls", GroupID: 7, CreatedAt: "2026-11-02T10:00:00Z"}
	links := []UpstreamLink{{ID: 8, Position: 1, UpstreamID: 5}}
	mavenLinks := []MavenUpstreamLink{{ID: 9, Position: 1, UpstreamID: 5}, {ID: 10, Position: 2, LocalUpstreamID: &local}}
	project := int64(11)
	cases := []struct {
		name string
		got  string
		want []string
	}{
		{
			name: "container registry", got: FormatContainerRegistryMarkdown(ContainerRegistryOutput{RegistryFields: fields, RegistryUpstreams: links}),
			want: []string{"Container Virtual Registry: docker | hub", "Description**: pulls", "| 1 | 8 | upstream 5 |", actionContainerRegistryUpstreamList, actionContainerRegistryUpstreamMove},
		},
		{
			name: "maven registry", got: FormatMavenRegistryMarkdown(MavenRegistryOutput{RegistryFields: fields, RegistryUpstreams: mavenLinks}),
			want: []string{"Maven Virtual Registry", "| 2 | 10 | local upstream 2 |", "| 1 | 9 | upstream 5 |", actionMavenRegistryUpstreamList},
		},
		{
			name: "npm registry", got: FormatNpmRegistryMarkdown(NpmRegistryOutput{RegistryFields: fields}),
			want: []string{"npm Virtual Registry", actionNpmRegistryUpstreamMove, actionNpmRegistryUpdate},
		},
		{
			name: "container registry list", got: FormatContainerRegistryListMarkdown(ContainerRegistryListOutput{Registries: []ContainerRegistryOutput{{RegistryFields: fields}}}),
			want: []string{"Container Virtual Registry List (1)", "docker &#124; hub", "2 Nov 2026", actionContainerRegistryGet},
		},
		{
			name: "maven registry list", got: FormatMavenRegistryListMarkdown(MavenRegistryListOutput{Registries: []MavenRegistryOutput{{RegistryFields: fields}}}),
			want: []string{"Maven Virtual Registry List (1)", actionMavenRegistryCreate},
		},
		{
			name: "npm registry list", got: FormatNpmRegistryListMarkdown(NpmRegistryListOutput{Registries: []NpmRegistryOutput{{RegistryFields: fields}}}),
			want: []string{"npm Virtual Registry List (1)", actionNpmRegistryGet},
		},
		{
			name: "container upstream", got: FormatContainerUpstreamMarkdown(ContainerUpstreamOutput{
				ID: 5, Name: "hub", URL: "https://registry-1.docker.io", Username: "bot",
				CacheValidityHours: 24, RegistryUpstream: &UpstreamLink{ID: 8, Position: 1, RegistryID: 3}, RegistryUpstreams: []UpstreamLink{{ID: 12, Position: 4}},
			}),
			want: []string{"Container Upstream: hub", "`https://registry-1.docker.io`", "| 8 | 3 | 1 |", "| 12 | - | 4 |", actionContainerUpstreamTest},
		},
		{
			name: "maven remote upstream", got: FormatMavenUpstreamMarkdown(MavenUpstreamOutput{
				ID: 5, Name: "central", UpstreamType: "remote", URL: "https://repo.maven.apache.org/maven2",
				MetadataCacheValidityHours: 24, RegistryUpstream: &MavenUpstreamLink{ID: 9, Position: 1, RegistryID: 4},
			}),
			want: []string{"Maven Upstream: central", "Metadata cache validity (hours)", "| 9 | 4 | 1 |", actionMavenUpstreamTestStored},
		},
		{
			name: "maven local upstream", got: FormatMavenUpstreamMarkdown(MavenUpstreamOutput{
				ID: 2, Name: "ours", UpstreamType: "local", LocalProjectID: &project, LocalGroupID: &local,
				RegistryUpstreams: []MavenUpstreamLink{{ID: 10, Position: 2, RegistryID: 4}},
			}),
			want: []string{"Local project ID**: 11", "Local group ID**: 2", actionMavenLocalUpstreamUpdate},
		},
		{
			name: "container upstream list", got: FormatContainerUpstreamListMarkdown(ContainerUpstreamListOutput{
				Upstreams:  []ContainerUpstreamOutput{{ID: 5, Name: "hub", URL: "https://x", RegistryUpstream: &UpstreamLink{Position: 2}}, {ID: 6, Name: "quay"}},
				Pagination: toolutil.PaginationOutput{Page: 1, NextPage: 2, HasMore: true},
			}),
			want: []string{"Container Upstreams", "| 5 | hub | `https://x` | 0 | 2 |", "| 6 | quay |", actionContainerUpstreamGet},
		},
		{
			name: "container registry upstream list", got: FormatContainerRegistryUpstreamListMarkdown(ContainerRegistryUpstreamListOutput{Upstreams: []ContainerUpstreamOutput{{ID: 5, Name: "hub"}}}),
			want: []string{"Container Registry Upstreams (1)", actionContainerRegistryUpstreamAdd},
		},
		{
			name: "maven upstream list", got: FormatMavenUpstreamListMarkdown(MavenUpstreamListOutput{Upstreams: []MavenUpstreamOutput{
				{ID: 5, Name: "central", UpstreamType: "remote", URL: "https://repo", RegistryUpstream: &MavenUpstreamLink{Position: 1}},
				{ID: 2, Name: "ours", UpstreamType: "local", LocalProjectID: &project},
				{ID: 3, Name: "team", UpstreamType: "local", LocalGroupID: &local},
			}}),
			want: []string{"Maven Upstreams (3)", "`https://repo`", "project 11", "group 2", actionMavenLocalUpstreamGet},
		},
		{
			name: "maven registry upstream list", got: FormatMavenRegistryUpstreamListMarkdown(MavenRegistryUpstreamListOutput{Upstreams: []MavenUpstreamOutput{{ID: 5, Name: "central"}}}),
			want: []string{"Maven Registry Upstreams (1)", actionMavenUpstreamGet},
		},
		{
			name: "container link", got: FormatContainerRegistryUpstreamMarkdown(ContainerRegistryUpstreamOutput{ID: 8, Position: 2, RegistryID: 3, UpstreamID: 5}),
			want: []string{"Registry Upstream 8", "Registry ID**: 3", "Upstream ID**: 5", "Position**: 2", actionContainerRegistryUpstreamMove},
		},
		{
			name: "maven local link", got: FormatMavenRegistryUpstreamMarkdown(MavenRegistryUpstreamOutput{ID: 9, Position: 3, RegistryID: 3, LocalUpstreamID: &local}),
			want: []string{"Local upstream ID**: 2", actionMavenRegistryGet},
		},
		{
			name: "npm link", got: FormatNpmRegistryUpstreamMarkdown(NpmRegistryUpstreamOutput{ID: 8, Position: 1, RegistryID: 3, UpstreamID: 5}),
			want: []string{"Registry Upstream 8", actionNpmRegistryUpstreamMove},
		},
		{
			name: "container cache entries", got: FormatContainerCacheEntryListMarkdown(ContainerCacheEntryListOutput{CacheEntries: []ContainerCacheEntryOutput{
				{ID: "MjMgNTAw", RelativePath: "library/alpine/manifests/latest", Size: 512, ContentType: "application/json", DownloadsCount: 2},
			}}),
			want: []string{"Container Cache Entries (1)", "`MjMgNTAw`", "`library/alpine/manifests/latest`", "| 512 |", actionContainerCacheEntryDelete},
		},
		{
			name: "maven cache entries", got: FormatMavenCacheEntryListMarkdown(MavenCacheEntryListOutput{CacheEntries: []PackageCacheEntryOutput{
				{ID: "MSAy", RelativePath: "/com/x.jar", Size: 1, DownloadedAt: "2026-11-03T10:00:00Z"},
			}}),
			want: []string{"Maven Cache Entries (1)", "3 Nov 2026", actionMavenUpstreamPurgeCache},
		},
		{
			name: "npm cache entries", got: FormatNpmCacheEntryListMarkdown(NpmCacheEntryListOutput{CacheEntries: []PackageCacheEntryOutput{{ID: "MSAy", RelativePath: "/x.tgz"}}}),
			want: []string{"npm Cache Entries (1)", actionNpmCacheEntryDelete},
		},
		{
			name: "failed test", got: FormatUpstreamTestMarkdown(UpstreamTestOutput{Result: "Error: 401 - Unauthorized"}),
			want: []string{"Upstream Connection Test", "Error: 401 - Unauthorized"},
		},
		{
			name: "cleanup policy", got: FormatCleanupPolicyMarkdown(CleanupPolicyOutput{
				GroupID: 7, Enabled: true, Status: "failed", Cadence: 7, KeepNDaysAfterDownload: 30,
				LastRunDeletedSize: 4096, FailureMessage: "timeout",
			}),
			want: []string{"Virtual Registry Cleanup Policy", "Cadence (days)**: 7", "Keep after last download (days)**: 30", "timeout", actionCleanupPolicyUpdate},
		},
		{
			name: "download", got: FormatMavenDownloadMarkdown(MavenDownloadOutput{RegistryID: 4, Path: "com/x.pom", ContentType: "application/xml", SizeBytes: 10}),
			want: []string{"Maven Virtual Registry Download", "`com/x.pom`", "Size (bytes)**: 10", "content_base64", actionMavenCacheEntryList},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, want := range tc.want {
				if !strings.Contains(tc.got, want) {
					t.Errorf("rendered text lacks %q:\n%s", want, tc.got)
				}
			}
		})
	}
}

// TestFormatters_EmptyLists_SayThereIsNone asserts that every listing
// renders the one sentence an empty list takes.
func TestFormatters_EmptyLists_SayThereIsNone(t *testing.T) {
	cases := map[string]string{
		"container registries":     FormatContainerRegistryListMarkdown(ContainerRegistryListOutput{}),
		"maven registries":         FormatMavenRegistryListMarkdown(MavenRegistryListOutput{}),
		"npm registries":           FormatNpmRegistryListMarkdown(NpmRegistryListOutput{}),
		"container upstreams":      FormatContainerUpstreamListMarkdown(ContainerUpstreamListOutput{}),
		"maven upstreams":          FormatMavenUpstreamListMarkdown(MavenUpstreamListOutput{}),
		"container registry list":  FormatContainerRegistryUpstreamListMarkdown(ContainerRegistryUpstreamListOutput{}),
		"maven registry list":      FormatMavenRegistryUpstreamListMarkdown(MavenRegistryUpstreamListOutput{}),
		"container cache entries":  FormatContainerCacheEntryListMarkdown(ContainerCacheEntryListOutput{}),
		"maven cache entries":      FormatMavenCacheEntryListMarkdown(MavenCacheEntryListOutput{}),
		"npm cache entries":        FormatNpmCacheEntryListMarkdown(NpmCacheEntryListOutput{}),
		"registry with no members": FormatContainerRegistryMarkdown(ContainerRegistryOutput{ID: 1, Name: "r"}),
	}
	for name, got := range cases {
		t.Run(name, func(t *testing.T) {
			if name == "registry with no members" {
				if strings.Contains(got, "### Upstreams") {
					t.Errorf("a registry with no upstreams renders an upstream table:\n%s", got)
				}
				return
			}
			if !strings.HasPrefix(got, "No ") {
				t.Errorf("empty list renders %q, want the empty-list sentence", got)
			}
		})
	}
}

// TestFormatContainerUpstreamMarkdown_Places_AreTheOnesGitLabSent asserts
// that a card's Registries section lists the places of whichever key GitLab
// answered with, and is left out of an upstream no registry holds.
func TestFormatContainerUpstreamMarkdown_Places_AreTheOnesGitLabSent(t *testing.T) {
	const section = "Registries"
	tests := []struct {
		name string
		one  *UpstreamLink
		many []UpstreamLink
		rows []string
	}{
		{"read through a registry", &UpstreamLink{ID: 8, Position: 1, RegistryID: 3}, nil, []string{"| 8 | 3 | 1 |"}},
		{"read by itself", nil, []UpstreamLink{{ID: 12, Position: 4, RegistryID: 6}}, []string{"| 12 | 6 | 4 |"}},
		{"in no registry", nil, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatContainerUpstreamMarkdown(ContainerUpstreamOutput{ID: 5, Name: "hub", URL: "https://registry-1.docker.io", RegistryUpstream: tt.one, RegistryUpstreams: tt.many})
			if has := strings.Contains(got, section); has != (len(tt.rows) > 0) {
				t.Errorf("card has the %s section: %v, want %v:\n%s", section, has, len(tt.rows) > 0, got)
			}
			for _, row := range tt.rows {
				if !strings.Contains(got, row) {
					t.Errorf("card lacks the row %q:\n%s", row, got)
				}
			}
		})
	}
}

// TestFormatMavenUpstreamMarkdown_Remote_OffersTheRemoteActions asserts that
// a remote upstream's card names the actions a remote one takes, and a local
// one's those a local one takes.
func TestFormatMavenUpstreamMarkdown_Remote_OffersTheRemoteActions(t *testing.T) {
	remote := FormatMavenUpstreamMarkdown(MavenUpstreamOutput{ID: 5, Name: "central", URL: "https://repo"})
	if !strings.Contains(remote, actionMavenUpstreamUpdate) || strings.Contains(remote, actionMavenLocalUpstreamUpdate) {
		t.Errorf("remote card hints the wrong actions:\n%s", remote)
	}
	project := int64(11)
	localCard := FormatMavenUpstreamMarkdown(MavenUpstreamOutput{ID: 2, Name: "ours", LocalProjectID: &project})
	if !strings.Contains(localCard, actionMavenRegistryUpstreamAdd) || strings.Contains(localCard, actionMavenUpstreamTestStored) {
		t.Errorf("local card hints the wrong actions:\n%s", localCard)
	}
}
