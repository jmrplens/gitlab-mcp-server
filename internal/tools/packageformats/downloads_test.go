// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// downloads_test.go covers the format downloads: the route, the query and
// the authentication each sends, the bytes it publishes, and the refusals
// before any request.
package packageformats

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// downloadCase is one download: how to call it, and the request it must
// send.
type downloadCase struct {
	name string
	call func(context.Context, *gitlab.Client) (DownloadOutput, error)
	want sent
	file string
}

// downloadCases are every format download of downloads.go.
func downloadCases() []downloadCase {
	return []downloadCase{
		{name: "maven project", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return MavenFileDownload(ctx, c, MavenFileInput{ProjectID: "g/p", Path: "com/acme/app/1.0", FileName: "app-1.0.jar"})
		}, want: sent{path: "/api/v4/projects/g%2Fp/packages/maven/com/acme/app/1.0/app-1.0.jar", auth: "private"}, file: "app-1.0.jar"},
		{name: "maven group", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return GroupMavenFileDownload(ctx, c, GroupMavenFileInput{GroupID: "7", Path: "com/acme/app/1.0", FileName: "app-1.0.pom"})
		}, want: sent{path: "/api/v4/groups/7/-/packages/maven/com/acme/app/1.0/app-1.0.pom", auth: "private"}, file: "app-1.0.pom"},
		{name: "maven instance", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return InstanceMavenFileDownload(ctx, c, InstanceMavenFileInput{Path: "com/acme/app", FileName: "maven-metadata.xml"})
		}, want: sent{path: "/api/v4/packages/maven/com/acme/app/maven-metadata.xml", auth: "private"}, file: "maven-metadata.xml"},
		{name: "pypi project", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return PypiFileDownload(ctx, c, PypiFileInput{ProjectID: "1", SHA256: "abc", FileIdentifier: "pkg-1.0.tar.gz"})
		}, want: sent{path: "/api/v4/projects/1/packages/pypi/files/abc/pkg-1.0.tar.gz", auth: "private"}, file: "pkg-1.0.tar.gz"},
		{name: "pypi group", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return GroupPypiFileDownload(ctx, c, GroupPypiFileInput{GroupID: "g", SHA256: "def", FileIdentifier: "pkg-1.0-py3-none-any.whl"})
		}, want: sent{path: "/api/v4/groups/g/-/packages/pypi/files/def/pkg-1.0-py3-none-any.whl", auth: "private"}, file: "pkg-1.0-py3-none-any.whl"},
		{name: "npm tarball", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return NpmTarballDownload(ctx, c, NpmTarballInput{ProjectID: "1", PackageName: "pkg", FileName: "pkg-1.0.0.tgz"})
		}, want: sent{path: "/api/v4/projects/1/packages/npm/pkg/-/pkg-1.0.0.tgz", auth: "private"}, file: "pkg-1.0.0.tgz"},
		{name: "composer archive", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return ComposerArchiveDownload(ctx, c, ComposerArchiveInput{ProjectID: "1", PackageName: "vendor/pkg", SHA: "f00"})
		}, want: sent{path: "/api/v4/projects/1/packages/composer/archives/vendor/pkg.zip", query: "sha=f00", auth: "private"}, file: "vendor/pkg.zip"},
		{name: "cargo crate", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return CargoCrateDownload(ctx, c, CargoCrateInput{ProjectID: "1", PackageName: "serde", PackageVersion: "1.0.0"})
		}, want: sent{path: "/api/v4/projects/1/packages/cargo/serde/1.0.0/download", auth: "bearer"}, file: "serde-1.0.0.crate"},
		{name: "go mod", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return GoModuleFileDownload(ctx, c, GoModuleInput{ProjectID: "1", ModuleName: "gitlab.example.com/g/p", ModuleVersion: "v1.0.0"})
		}, want: sent{path: "/api/v4/projects/1/packages/go/gitlab.example.com/g/p/@v/v1.0.0.mod", auth: "private"}, file: "v1.0.0.mod"},
		{name: "go zip", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return GoModuleSourceDownload(ctx, c, GoModuleInput{ProjectID: "1", ModuleName: "gitlab.example.com/g/p", ModuleVersion: "v1.0.0"})
		}, want: sent{path: "/api/v4/projects/1/packages/go/gitlab.example.com/g/p/@v/v1.0.0.zip", auth: "private"}, file: "v1.0.0.zip"},
		{name: "helm chart", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return HelmChartDownload(ctx, c, HelmChartInput{ProjectID: "1", Channel: "stable", FileName: "chart-0.1.0.tgz"})
		}, want: sent{path: "/api/v4/projects/1/packages/helm/stable/charts/chart-0.1.0.tgz", auth: "basic:" + basicAuthUser}, file: "chart-0.1.0.tgz"},
		{name: "nuget package", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return NugetPackageDownload(ctx, c, NugetPackageInput{ProjectID: "1", PackageName: "my.pkg", PackageVersion: "1.0.0", PackageFilename: "my.pkg.1.0.0.nupkg"})
		}, want: sent{path: "/api/v4/projects/1/packages/nuget/download/my.pkg/1.0.0/my.pkg.1.0.0.nupkg", auth: "basic:" + ownerUsername}, file: "my.pkg.1.0.0.nupkg"},
		{name: "rpm file", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return RpmFileDownload(ctx, c, RpmFileInput{ProjectID: "1", PackageFileID: 9, FileName: "pkg-1.0-1.x86_64.rpm"})
		}, want: sent{path: "/api/v4/projects/1/packages/rpm/9/pkg-1.0-1.x86_64.rpm", auth: "basic:" + ownerUsername}, file: "pkg-1.0-1.x86_64.rpm"},
		{name: "rubygem", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return RubygemDownload(ctx, c, RubygemInput{ProjectID: "1", FileName: "gem-1.0.0.gem"})
		}, want: sent{path: "/api/v4/projects/1/packages/rubygems/gems/gem-1.0.0.gem", auth: "basic:" + basicAuthUser}, file: "gem-1.0.0.gem"},
		{name: "debian project", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return DebianFileDownload(ctx, c, DebianFileInput{ProjectID: "1", DebianPoolFields: debianPool()})
		}, want: sent{path: "/api/v4/projects/1/packages/debian/pool/sid/libm/libmy/1.0-1/libmy_1.0-1_amd64.deb", auth: "basic:" + ownerUsername}, file: "libmy_1.0-1_amd64.deb"},
		{name: "debian group", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return GroupDebianFileDownload(ctx, c, GroupDebianFileInput{GroupID: "g", PoolProjectID: 5, DebianPoolFields: debianPool()})
		}, want: sent{path: "/api/v4/groups/g/-/packages/debian/pool/sid/5/libm/libmy/1.0-1/libmy_1.0-1_amd64.deb", auth: "basic:" + ownerUsername}, file: "libmy_1.0-1_amd64.deb"},
		{name: "terraform latest", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return TerraformModuleDownload(ctx, c, TerraformModuleInput{ProjectID: "1", ModuleName: "infra", ModuleSystem: "aws", TerraformGet: true})
		}, want: sent{path: "/api/v4/projects/1/packages/terraform/modules/infra/aws", query: "terraform-get=1", auth: "basic:" + ownerUsername}, file: "infra-aws.tgz"},
		{name: "terraform version", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return TerraformModuleVersionDownload(ctx, c, TerraformModuleVersionInput{ProjectID: "1", ModuleName: "infra", ModuleSystem: "aws", ModuleVersion: "1.0.0"})
		}, want: sent{path: "/api/v4/projects/1/packages/terraform/modules/infra/aws/1.0.0", auth: "basic:" + ownerUsername}, file: "infra-aws-1.0.0.tgz"},
		{name: "proxy maven", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return ProxyMavenDownload(ctx, c, ProxyMavenInput{ProjectID: "1", Path: "org/junit/junit/4.13", FileName: "junit-4.13.jar"})
		}, want: sent{path: "/api/v4/projects/1/dependency_proxy/packages/maven/org/junit/junit/4.13/junit-4.13.jar", auth: "private"}, file: "junit-4.13.jar"},
		{name: "proxy npm", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return ProxyNpmDownload(ctx, c, ProxyNpmInput{ProjectID: "1", PackageName: "lodash", FileName: "lodash-4.17.21.tgz"})
		}, want: sent{path: "/api/v4/projects/1/dependency_proxy/packages/npm/lodash/-/lodash-4.17.21.tgz", auth: "bearer"}, file: "lodash-4.17.21.tgz"},
	}
}

// debianPool is a set of pool coordinates.
func debianPool() DebianPoolFields {
	return DebianPoolFields{Distribution: "sid", Letter: "libm", PackageName: "libmy", PackageVersion: "1.0-1", FileName: "libmy_1.0-1_amd64.deb"}
}

// TestDownloads_SendTheRouteAndPublishTheBytes holds each download to the
// route, the query and the authentication its registry reads, and to the
// bytes and the content type GitLab answered.
func TestDownloads_SendTheRouteAndPublishTheBytes(t *testing.T) {
	for _, tt := range append(downloadCases(), conanDownloadCases()...) {
		t.Run(tt.name, func(t *testing.T) {
			client, reg := newRegistry(t, http.StatusOK, "file bytes", map[string]string{"Content-Type": "application/octet-stream"})
			out, err := tt.call(t.Context(), client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			got, _ := reg.request()
			if got.path != tt.want.path || got.query != tt.want.query || got.auth != tt.want.auth {
				t.Errorf("request = %+v, want %+v", got, tt.want)
			}
			decoded, _ := base64.StdEncoding.DecodeString(out.ContentBase64)
			if string(decoded) != "file bytes" || out.SizeBytes != len("file bytes") || out.ContentType != "application/octet-stream" || out.FileName != tt.file {
				t.Errorf("output = %+v, want the file's bytes named %s", out, tt.file)
			}
		})
	}
}

// TestTerraformModuleDownload_LocationOnly publishes the X-Terraform-Get
// location GitLab answers terraform_get with, and no content, for the latest
// version and for a version named, each asked for with terraform-get.
func TestTerraformModuleDownload_LocationOnly(t *testing.T) {
	module := TerraformModuleInput{ProjectID: "1", ModuleName: "infra", ModuleSystem: "aws", TerraformGet: true}
	tests := []struct {
		name     string
		call     func(context.Context, *gitlab.Client) (DownloadOutput, error)
		wantPath string
	}{
		{name: "latest", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return TerraformModuleDownload(ctx, c, module)
		}, wantPath: "/api/v4/projects/1/packages/terraform/modules/infra/aws"},
		{name: "version", call: func(ctx context.Context, c *gitlab.Client) (DownloadOutput, error) {
			return TerraformModuleVersionDownload(ctx, c, TerraformModuleVersionInput{TerraformModuleInput: module, ModuleVersion: "1.0.0"})
		}, wantPath: "/api/v4/projects/1/packages/terraform/modules/infra/aws/1.0.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, reg := newRegistry(t, http.StatusNoContent, "", map[string]string{"X-Terraform-Get": "/api/v4/projects/1/packages/terraform/modules/infra/aws/1.0.0?archive=tgz"})
			out, err := tt.call(t.Context(), client)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if got, _ := reg.request(); got.path != tt.wantPath || got.query != "terraform-get=1" {
				t.Errorf("request = %+v, want %s?terraform-get=1", got, tt.wantPath)
			}
			if !strings.Contains(out.Location, "archive=tgz") || out.ContentBase64 != "" || out.SizeBytes != 0 {
				t.Errorf("output = %+v, want the location alone", out)
			}
		})
	}
}

// TestDownloads_RefuseBeforeAnyRequest covers the refusals each download
// makes before it sends anything.
func TestDownloads_RefuseBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name     string
		call     func(context.Context, *gitlab.Client) error
		wantText string
	}{
		{name: "maven without project", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := MavenFileDownload(ctx, c, MavenFileInput{Path: "a", FileName: "b"})
			return err
		}, wantText: fieldProjectID},
		{name: "maven group without path", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GroupMavenFileDownload(ctx, c, GroupMavenFileInput{GroupID: "1", FileName: "b"})
			return err
		}, wantText: "path"},
		{name: "maven instance with a dot segment", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := InstanceMavenFileDownload(ctx, c, InstanceMavenFileInput{Path: "a/../b", FileName: "c"})
			return err
		}, wantText: "path"},
		{name: "pypi without digest", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := PypiFileDownload(ctx, c, PypiFileInput{ProjectID: "1", FileIdentifier: "f"})
			return err
		}, wantText: "sha256"},
		{name: "pypi group without group", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GroupPypiFileDownload(ctx, c, GroupPypiFileInput{SHA256: "a", FileIdentifier: "f"})
			return err
		}, wantText: fieldGroupID},
		{name: "npm without file", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NpmTarballDownload(ctx, c, NpmTarballInput{ProjectID: "1", PackageName: "p"})
			return err
		}, wantText: fieldFileName},
		{name: "composer without sha", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ComposerArchiveDownload(ctx, c, ComposerArchiveInput{ProjectID: "1", PackageName: "v/p"})
			return err
		}, wantText: "sha"},
		{name: "cargo without version", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := CargoCrateDownload(ctx, c, CargoCrateInput{ProjectID: "1", PackageName: "c"})
			return err
		}, wantText: fieldVersion},
		{name: "go without module", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GoModuleFileDownload(ctx, c, GoModuleInput{ProjectID: "1", ModuleVersion: "v1"})
			return err
		}, wantText: "module_name"},
		{name: "helm without channel", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := HelmChartDownload(ctx, c, HelmChartInput{ProjectID: "1", FileName: "c"})
			return err
		}, wantText: "channel"},
		{name: "nuget by path", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := NugetPackageDownload(ctx, c, NugetPackageInput{ProjectID: "g/p", PackageName: "a", PackageVersion: "1", PackageFilename: "a.nupkg"})
			return err
		}, wantText: "numeric project ID"},
		{name: "rpm without file id", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RpmFileDownload(ctx, c, RpmFileInput{ProjectID: "1", FileName: "r.rpm"})
			return err
		}, wantText: "package_file_id"},
		{name: "rubygem without file", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := RubygemDownload(ctx, c, RubygemInput{ProjectID: "1"})
			return err
		}, wantText: fieldFileName},
		{name: "debian without letter", call: func(ctx context.Context, c *gitlab.Client) error {
			pool := debianPool()
			pool.Letter = ""
			_, err := DebianFileDownload(ctx, c, DebianFileInput{ProjectID: "1", DebianPoolFields: pool})
			return err
		}, wantText: "letter"},
		{name: "debian group without project", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := GroupDebianFileDownload(ctx, c, GroupDebianFileInput{GroupID: "g", DebianPoolFields: debianPool()})
			return err
		}, wantText: fieldProjectID},
		{name: "terraform without system", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := TerraformModuleDownload(ctx, c, TerraformModuleInput{ProjectID: "1", ModuleName: "m"})
			return err
		}, wantText: "module_system"},
		{name: "terraform version without version", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := TerraformModuleVersionDownload(ctx, c, TerraformModuleVersionInput{ProjectID: "1", ModuleName: "m", ModuleSystem: "aws"})
			return err
		}, wantText: "module_version"},
		{name: "proxy maven without file", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ProxyMavenDownload(ctx, c, ProxyMavenInput{ProjectID: "1", Path: "a/b"})
			return err
		}, wantText: fieldFileName},
		{name: "proxy npm without package", call: func(ctx context.Context, c *gitlab.Client) error {
			_, err := ProxyNpmDownload(ctx, c, ProxyNpmInput{ProjectID: "1", FileName: "f.tgz"})
			return err
		}, wantText: fieldPackageName},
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

// TestDownloads_NotFound_NamesTheFormatHint holds a 404 to the hint of the
// download that met it.
func TestDownloads_NotFound_NamesTheFormatHint(t *testing.T) {
	client, _ := newRegistry(t, http.StatusNotFound, `{"message":"404 Not Found"}`, nil)
	if _, err := DebianFileDownload(t.Context(), client, DebianFileInput{ProjectID: "1", DebianPoolFields: debianPool()}); err == nil || !strings.Contains(err.Error(), "debian_packages") {
		t.Errorf("debian 404 = %v, want the feature flag named", err)
	}
	if _, err := ProxyNpmDownload(t.Context(), client, ProxyNpmInput{ProjectID: "1", PackageName: "p", FileName: "p.tgz"}); err == nil || !strings.Contains(err.Error(), "Premium") {
		t.Errorf("proxy 404 = %v, want the tier named", err)
	}
}
