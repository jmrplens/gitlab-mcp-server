// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// conan_test.go covers the Conan routes: the six file downloads, whose
// routes and Basic authentication downloads_test.go holds through
// conanDownloadCases, the revision a v1 remote defaults to, the refusals
// before any request, and the two pings.
package packageformats

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// conanRef is a recipe reference.
func conanRef() ConanReference {
	return ConanReference{PackageName: "zlib", PackageVersion: "1.3", PackageUsername: "g+p", PackageChannel: "stable"}
}

// conanDownloadCases are the six Conan downloads.
func conanDownloadCases() []downloadCase {
	basic := "basic:" + basicAuthUser
	return []downloadCase{
		{name: "conan v1 recipe", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return ConanRecipeFileDownload(ctx, c, ConanRecipeFileInput{ProjectID: "1", ConanReference: conanRef(), FileName: "conanfile.py"})
		}, want: sent{path: "/api/v4/projects/1/packages/conan/v1/files/zlib/1.3/g+p/stable/0/export/conanfile.py", auth: basic}, file: "conanfile.py"},
		{name: "conan v1 package", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return ConanPackageFileDownload(ctx, c, ConanPackageFileInput{ProjectID: "1", ConanReference: conanRef(), ConanPackageReference: "abc123", FileName: "conan_package.tgz"})
		}, want: sent{path: "/api/v4/projects/1/packages/conan/v1/files/zlib/1.3/g+p/stable/0/package/abc123/0/conan_package.tgz", auth: basic}, file: "conan_package.tgz"},
		{name: "conan v1 instance recipe", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return InstanceConanRecipeFileDownload(ctx, c, InstanceConanRecipeFileInput{ConanReference: conanRef(), RecipeRevision: "0", FileName: "conanmanifest.txt"})
		}, want: sent{path: "/api/v4/packages/conan/v1/files/zlib/1.3/g+p/stable/0/export/conanmanifest.txt", auth: basic}, file: "conanmanifest.txt"},
		{name: "conan v1 instance package", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return InstanceConanPackageFileDownload(ctx, c, InstanceConanPackageFileInput{ConanReference: conanRef(), ConanPackageReference: "abc123", FileName: "conaninfo.txt"})
		}, want: sent{path: "/api/v4/packages/conan/v1/files/zlib/1.3/g+p/stable/0/package/abc123/0/conaninfo.txt", auth: basic}, file: "conaninfo.txt"},
		{name: "conan v2 recipe", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return ConanV2RecipeFileDownload(ctx, c, ConanV2RecipeFileInput{ProjectID: "1", ConanReference: conanRef(), RecipeRevision: "rrev", FileName: "conanfile.py"})
		}, want: sent{path: "/api/v4/projects/1/packages/conan/v2/conans/zlib/1.3/g+p/stable/revisions/rrev/files/conanfile.py", auth: basic}, file: "conanfile.py"},
		{name: "conan v2 package", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return ConanV2PackageFileDownload(ctx, c, ConanV2PackageFileInput{ProjectID: "1", ConanReference: conanRef(), RecipeRevision: "rrev", ConanPackageReference: "abc123", PackageRevision: "prev", FileName: "conan_package.tgz"})
		}, want: sent{path: "/api/v4/projects/1/packages/conan/v2/conans/zlib/1.3/g+p/stable/revisions/rrev/packages/abc123/revisions/prev/files/conan_package.tgz", auth: basic}, file: "conan_package.tgz"},
	}
}

// TestConanDownloads_RefuseBeforeAnyRequest covers the refusals of the Conan
// downloads before they send anything.
func TestConanDownloads_RefuseBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name     string
		call     func(context.Context, *gitlab.Client) error
		wantText string
	}{
		{name: "v1 recipe without project", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ConanRecipeFileDownload(ctx, c, ConanRecipeFileInput{ConanReference: conanRef(), FileName: "f"})
			return err
		}, wantText: fieldProjectID},
		{name: "v1 package without reference", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ConanPackageFileDownload(ctx, c, ConanPackageFileInput{ProjectID: "1", ConanReference: conanRef(), FileName: "f"})
			return err
		}, wantText: "conan_package_reference"},
		{name: "instance recipe without channel", call: func(ctx context.Context, c *gitlab.Client) error {
			ref := conanRef()
			ref.PackageChannel = ""
			_, err := InstanceConanRecipeFileDownload(ctx, c, InstanceConanRecipeFileInput{ConanReference: ref, FileName: "f"})
			return err
		}, wantText: "package_channel"},
		{name: "instance package without file", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := InstanceConanPackageFileDownload(ctx, c, InstanceConanPackageFileInput{ConanReference: conanRef(), ConanPackageReference: "r"})
			return err
		}, wantText: fieldFileName},
		{name: "v2 recipe without revision", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ConanV2RecipeFileDownload(ctx, c, ConanV2RecipeFileInput{ProjectID: "1", ConanReference: conanRef(), FileName: "f"})
			return err
		}, wantText: fieldConanRecipeRevision},
		{name: "v2 package without package revision", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ConanV2PackageFileDownload(ctx, c, ConanV2PackageFileInput{ProjectID: "1", ConanReference: conanRef(), RecipeRevision: "r", ConanPackageReference: "p", FileName: "f"})
			return err
		}, wantText: "package_revision"},
		{name: "ping without project", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ConanPingProject(ctx, c, ConanPingProjectInput{})
			return err
		}, wantText: fieldProjectID},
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

// TestConanPing_PublishesTheCapabilities holds each ping to its route and to
// the capabilities header GitLab answers with.
func TestConanPing_PublishesTheCapabilities(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlab.Client) (PingOutput, error)
		want string
	}{
		{name: "project", call: func(ctx context.Context, c *gitlab.Client) (PingOutput, error) {
			return ConanPingProject(ctx, c, ConanPingProjectInput{ProjectID: "g/p"})
		}, want: "/api/v4/projects/g%2Fp/packages/conan/v1/ping"},
		{name: "instance", call: func(ctx context.Context, c *gitlab.Client) (PingOutput, error) {
			return ConanPingInstance(ctx, c, ConanPingInstanceInput{})
		}, want: "/api/v4/packages/conan/v1/ping"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, reg := newRegistry(t, http.StatusOK, "", map[string]string{conanCapabilitiesHeader: "revisions"})
			out, err := tt.call(t.Context(), client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if got, _ := reg.request(); got.path != tt.want {
				t.Errorf("path = %s, want %s", got.path, tt.want)
			}
			if !out.Available || out.Capabilities != "revisions" {
				t.Errorf("output = %+v, want available with the revisions capability", out)
			}
		})
	}
	t.Run("refused", func(t *testing.T) {
		client, _ := newRegistry(t, http.StatusNotFound, `{"message":"404 Not Found"}`, nil)
		if _, err := ConanPingProject(t.Context(), client, ConanPingProjectInput{ProjectID: "1"}); err == nil || !strings.Contains(err.Error(), opConanPing) {
			t.Errorf("error = %v, want the ping's refusal", err)
		}
	})
}
