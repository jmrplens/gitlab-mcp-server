// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// nuget_test.go covers the NuGet feed reads: the route and query each sends,
// the document it publishes as GitLab wrote it, the symbol download's
// checksum header, and the refusals before any request.
package packageformats

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// TestNugetDocuments_SendTheRouteAndPublishTheDocument holds each feed
// document read to its route and query and to the text GitLab answered.
func TestNugetDocuments_SendTheRouteAndPublishTheDocument(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) (DocumentOutput, error)
		want sent
	}{
		{name: "project index", call: func(ctx context.Context, c *gitlab.Client) (DocumentOutput, error) {
			return NugetIndex(ctx, c, NugetProjectInput{ProjectID: "12"})
		}, want: sent{path: "/api/v4/projects/12/packages/nuget/index"}},
		{name: "group index", call: func(ctx context.Context, c *gitlab.Client) (DocumentOutput, error) {
			return GroupNugetIndex(ctx, c, NugetGroupInput{GroupID: "my/group"})
		}, want: sent{path: "/api/v4/groups/my%2Fgroup/-/packages/nuget/index"}},
		{name: "project v2", call: func(ctx context.Context, c *gitlab.Client) (DocumentOutput, error) {
			return NugetV2Index(ctx, c, NugetProjectInput{ProjectID: "12"})
		}, want: sent{path: "/api/v4/projects/12/packages/nuget/v2"}},
		{name: "group v2", call: func(ctx context.Context, c *gitlab.Client) (DocumentOutput, error) {
			return GroupNugetV2Index(ctx, c, NugetGroupInput{GroupID: "7"})
		}, want: sent{path: "/api/v4/groups/7/-/packages/nuget/v2"}},
		{name: "project metadata", call: func(ctx context.Context, c *gitlab.Client) (DocumentOutput, error) {
			return NugetV2Metadata(ctx, c, NugetProjectInput{ProjectID: "12"})
		}, want: sent{path: "/api/v4/projects/12/packages/nuget/v2/$metadata"}},
		{name: "group metadata", call: func(ctx context.Context, c *gitlab.Client) (DocumentOutput, error) {
			return GroupNugetV2Metadata(ctx, c, NugetGroupInput{GroupID: "7"})
		}, want: sent{path: "/api/v4/groups/7/-/packages/nuget/v2/$metadata"}},
		{name: "find by id", call: func(ctx context.Context, c *gitlab.Client) (DocumentOutput, error) {
			return NugetV2FindByID(ctx, c, NugetPackageIDInput{ProjectID: "12", PackageName: "My.Package"})
		}, want: sent{path: "/api/v4/projects/12/packages/nuget/v2/FindPackagesById()", query: "id=%27My.Package%27"}},
		{name: "packages filter", call: func(ctx context.Context, c *gitlab.Client) (DocumentOutput, error) {
			return NugetV2PackageList(ctx, c, NugetPackageIDInput{ProjectID: "12", PackageName: "My.Package"})
		}, want: sent{path: "/api/v4/projects/12/packages/nuget/v2/Packages()", query: "%24filter=tolower%28Id%29+eq+%27my.package%27"}},
		{name: "package entry", call: func(ctx context.Context, c *gitlab.Client) (DocumentOutput, error) {
			return NugetV2PackageGet(ctx, c, NugetPackageVersionInput{ProjectID: "12", PackageName: "My.Package", PackageVersion: "1.0.0"})
		}, want: sent{path: "/api/v4/projects/12/packages/nuget/v2/Packages(Id='My.Package',Version='1.0.0')"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, reg := newRegistry(t, http.StatusOK, "<feed/>", map[string]string{"Content-Type": "application/xml"})
			out, err := tt.call(t.Context(), client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if got, _ := reg.request(); got.path != tt.want.path || got.query != tt.want.query {
				t.Errorf("request = %+v, want %+v", got, tt.want)
			}
			if out.Content != "<feed/>" || out.ContentType != "application/xml" || out.SizeBytes != len("<feed/>") || out.Document == "" {
				t.Errorf("output = %+v, want the document as GitLab wrote it", out)
			}
		})
	}
}

// TestNugetSymbolFileDownload_SendsTheChecksumHeader holds both symbol
// downloads to their route, which names the file twice, and to the
// Symbolchecksum header GitLab requires, its prefix added when missing.
func TestNugetSymbolFileDownload_SendsTheChecksumHeader(t *testing.T) {
	fields := NugetSymbolFields{FileName: "my.pdb", Signature: "sig123", Checksum: "abcd"}
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) (DownloadOutput, error)
		want sent
	}{
		{name: "project", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return NugetSymbolFileDownload(ctx, c, NugetSymbolInput{ProjectID: "12", NugetSymbolFields: fields})
		}, want: sent{path: "/api/v4/projects/12/packages/nuget/symbolfiles/my.pdb/sig123/my.pdb", symbolChecksum: "SHA256:abcd"}},
		{name: "group", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			withPrefix := fields
			withPrefix.Checksum = "sha256:abcd"
			return GroupNugetSymbolFileDownload(ctx, c, GroupNugetSymbolInput{GroupID: "7", NugetSymbolFields: withPrefix})
		}, want: sent{path: "/api/v4/groups/7/-/packages/nuget/symbolfiles/my.pdb/sig123/my.pdb", symbolChecksum: "sha256:abcd"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, reg := newRegistry(t, http.StatusOK, "pdb", nil)
			out, err := tt.call(t.Context(), client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if got, _ := reg.request(); got.path != tt.want.path || got.symbolChecksum != tt.want.symbolChecksum {
				t.Errorf("request = %+v, want %+v", got, tt.want)
			}
			if out.FileName != "my.pdb" || out.SizeBytes != 3 {
				t.Errorf("output = %+v", out)
			}
		})
	}
}

// TestNuget_RefuseBeforeAnyRequest covers the refusals of the feed reads
// before they send anything: a project named by path, a missing group,
// package or checksum.
func TestNuget_RefuseBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name     string
		call     func(context.Context, *gitlab.Client) error
		wantText string
	}{
		{name: "index by path", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NugetIndex(ctx, c, NugetProjectInput{ProjectID: "g/p"})
			return err
		}, wantText: "numeric project ID"},
		{name: "group index without group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GroupNugetIndex(ctx, c, NugetGroupInput{})
			return err
		}, wantText: fieldGroupID},
		{name: "v2 without project", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NugetV2Index(ctx, c, NugetProjectInput{})
			return err
		}, wantText: fieldProjectID},
		{name: "group v2 without group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GroupNugetV2Index(ctx, c, NugetGroupInput{})
			return err
		}, wantText: fieldGroupID},
		{name: "metadata by path", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NugetV2Metadata(ctx, c, NugetProjectInput{ProjectID: "a"})
			return err
		}, wantText: "numeric project ID"},
		{name: "group metadata without group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GroupNugetV2Metadata(ctx, c, NugetGroupInput{})
			return err
		}, wantText: fieldGroupID},
		{name: "find without package", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NugetV2FindByID(ctx, c, NugetPackageIDInput{ProjectID: "1"})
			return err
		}, wantText: fieldPackageName},
		{name: "packages without package", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NugetV2PackageList(ctx, c, NugetPackageIDInput{ProjectID: "1"})
			return err
		}, wantText: fieldPackageName},
		{name: "entry without version", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NugetV2PackageGet(ctx, c, NugetPackageVersionInput{ProjectID: "1", PackageName: "p"})
			return err
		}, wantText: fieldVersion},
		{name: "symbol without checksum", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NugetSymbolFileDownload(ctx, c, NugetSymbolInput{ProjectID: "1", FileName: "a.pdb", Signature: "s"})
			return err
		}, wantText: "checksum"},
		{name: "group symbol without signature", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GroupNugetSymbolFileDownload(ctx, c, GroupNugetSymbolInput{GroupID: "1", FileName: "a.pdb", Checksum: "c"})
			return err
		}, wantText: "signature"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, reg := newRegistry(t, http.StatusOK, "", nil)
			err := tt.call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("error = %v, want one naming %q", err, tt.wantText)
			}
			if _, hits := reg.request(); hits != 0 {
				t.Errorf("sent %d registry requests for an input it refuses", hits)
			}
		})
	}
}
