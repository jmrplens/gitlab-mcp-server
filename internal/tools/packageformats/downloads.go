// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package packageformats

import (
	"context"
	"fmt"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The download routes of each format, with the container's escaped ID or
// path and the escaped coordinates in their segments.
const (
	mavenProjectPath      = "projects/%s/packages/maven/%s/%s"
	mavenGroupPath        = "groups/%s/-/packages/maven/%s/%s"
	mavenInstancePath     = "packages/maven/%s/%s"
	pypiProjectPath       = "projects/%s/packages/pypi/files/%s/%s"
	pypiGroupPath         = "groups/%s/-/packages/pypi/files/%s/%s"
	npmTarballPath        = "projects/%s/packages/npm/%s/-/%s"
	composerArchivePath   = "projects/%s/packages/composer/archives/%s.zip"
	cargoCratePath        = "projects/%s/packages/cargo/%s/%s/download"
	goModPath             = "projects/%s/packages/go/%s/@v/%s.mod"
	goZipPath             = "projects/%s/packages/go/%s/@v/%s.zip"
	helmChartPath         = "projects/%s/packages/helm/%s/charts/%s.tgz"
	nugetContentPath      = "projects/%s/packages/nuget/download/%s/%s/%s"
	rpmFilePath           = "projects/%s/packages/rpm/%d/%s"
	rubygemPath           = "projects/%s/packages/rubygems/gems/%s"
	debianProjectPoolPath = "projects/%s/packages/debian/pool/%s/%s/%s/%s/%s"
	debianGroupPoolPath   = "groups/%s/-/packages/debian/pool/%s/%d/%s/%s/%s/%s"
	terraformLatestPath   = "projects/%s/packages/terraform/modules/%s/%s"
	terraformVersionPath  = "projects/%s/packages/terraform/modules/%s/%s/%s"
	proxyMavenPath        = "projects/%s/dependency_proxy/packages/maven/%s/%s"
	proxyNpmPath          = "projects/%s/dependency_proxy/packages/npm/%s/-/%s"
)

// The operations each download wraps its errors with.
const (
	opMaven          = "package_maven_file_download"
	opPypi           = "package_pypi_file_download"
	opNpm            = "package_npm_tarball_download"
	opComposer       = "package_composer_archive_download"
	opCargo          = "package_cargo_crate_download"
	opGo             = "package_go_module_download"
	opHelm           = "package_helm_chart_download"
	opNuget          = "package_nuget_package_download"
	opRpm            = "package_rpm_file_download"
	opRubygem        = "package_rubygem_download"
	opDebian         = "package_debian_file_download"
	opTerraform      = "package_terraform_module_download"
	opProxyMaven     = "package_dependency_proxy_maven_download"
	opProxyNpm       = "package_dependency_proxy_npm_download"
	fieldProjectID   = "project_id"
	fieldGroupID     = "group_id"
	fieldFileName    = "file_name"
	fieldPackageName = "package_name"
	fieldVersion     = "package_version"
)

// hintNotFound is the 404 hint every download carries, naming what GitLab
// answers it for.
const hintNotFound = "GitLab answers 404 for a package, a file or a project it does not find alike, and for a registry the project disabled; verify the coordinates with package.list and package.file_list"

// MavenFileInput names one file of a Maven package of a project.
type MavenFileInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Path      string               `json:"path"       jsonschema:"The Maven path of the package version: the group ID with its dots as slashes, the artifact ID and the version, such as com/mycompany/my-app/1.0-SNAPSHOT,required"`
	FileName  string               `json:"file_name"  jsonschema:"The file to download, such as my-app-1.0.jar, my-app-1.0.pom or maven-metadata.xml,required"`
}

// GroupMavenFileInput names one file of a Maven package of a group's
// projects.
type GroupMavenFileInput struct {
	GroupID  toolutil.StringOrInt `json:"group_id"  jsonschema:"Group ID or URL-encoded path,required"`
	Path     string               `json:"path"      jsonschema:"The Maven path of the package version: the group ID with its dots as slashes, the artifact ID and the version, such as com/mycompany/my-app/1.0-SNAPSHOT,required"`
	FileName string               `json:"file_name" jsonschema:"The file to download, such as my-app-1.0.jar, my-app-1.0.pom or maven-metadata.xml,required"`
}

// InstanceMavenFileInput names one file of a Maven package anywhere on the
// instance, which GitLab finds by its path.
type InstanceMavenFileInput struct {
	Path     string `json:"path"      jsonschema:"The Maven path of the package version: the group ID with its dots as slashes, the artifact ID and the version, such as com/mycompany/my-app/1.0-SNAPSHOT,required"`
	FileName string `json:"file_name" jsonschema:"The file to download, such as my-app-1.0.jar, my-app-1.0.pom or maven-metadata.xml,required"`
}

// MavenFileDownload downloads a Maven package file of a project, through GET
// /projects/:id/packages/maven/*path/:file_name.
func MavenFileDownload(ctx context.Context, client *gitlabclient.Client, input MavenFileInput) (DownloadOutput, error) {
	project, err := container(ctx, opMaven, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	path, file, err := mavenCoordinates(input.Path, input.FileName)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(mavenProjectPath, project, path, file), input.FileName, fetchOptions{op: opMaven, notFound: hintNotFound})
}

// GroupMavenFileDownload downloads a Maven package file of a group's
// projects, through GET /groups/:id/-/packages/maven/*path/:file_name.
func GroupMavenFileDownload(ctx context.Context, client *gitlabclient.Client, input GroupMavenFileInput) (DownloadOutput, error) {
	group, err := container(ctx, opMaven, fieldGroupID, input.GroupID)
	if err != nil {
		return DownloadOutput{}, err
	}
	path, file, err := mavenCoordinates(input.Path, input.FileName)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(mavenGroupPath, group, path, file), input.FileName, fetchOptions{op: opMaven, notFound: hintNotFound})
}

// InstanceMavenFileDownload downloads a Maven package file the instance
// finds by its path, through GET /packages/maven/*path/:file_name.
func InstanceMavenFileDownload(ctx context.Context, client *gitlabclient.Client, input InstanceMavenFileInput) (DownloadOutput, error) {
	if err := ctx.Err(); err != nil {
		return DownloadOutput{}, err
	}
	path, file, err := mavenCoordinates(input.Path, input.FileName)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(mavenInstancePath, path, file), input.FileName, fetchOptions{op: opMaven, notFound: hintNotFound})
}

// mavenCoordinates escapes a Maven path and file name.
func mavenCoordinates(path, fileName string) (escapedPath, file piece, err error) {
	if escapedPath, err = segments(opMaven, "path", path); err != nil {
		return piece{}, piece{}, err
	}
	file, err = segment(opMaven, fieldFileName, fileName)
	return escapedPath, file, err
}

// PypiFileInput names one file of a PyPI package of a project.
type PypiFileInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"      jsonschema:"Project ID or URL-encoded path,required"`
	SHA256         string               `json:"sha256"          jsonschema:"The SHA-256 digest of the file, as the simple index links it,required"`
	FileIdentifier string               `json:"file_identifier" jsonschema:"The file name, such as my_package-1.0.0-py3-none-any.whl or my_package-1.0.0.tar.gz,required"`
}

// GroupPypiFileInput names one file of a PyPI package of a group's projects.
type GroupPypiFileInput struct {
	GroupID        toolutil.StringOrInt `json:"group_id"        jsonschema:"Group ID or URL-encoded path,required"`
	SHA256         string               `json:"sha256"          jsonschema:"The SHA-256 digest of the file, as the simple index links it,required"`
	FileIdentifier string               `json:"file_identifier" jsonschema:"The file name, such as my_package-1.0.0-py3-none-any.whl or my_package-1.0.0.tar.gz,required"`
}

// PypiFileDownload downloads a PyPI package file of a project, through GET
// /projects/:id/packages/pypi/files/:sha256/*file_identifier.
func PypiFileDownload(ctx context.Context, client *gitlabclient.Client, input PypiFileInput) (DownloadOutput, error) {
	project, err := container(ctx, opPypi, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	sha, file, err := pypiCoordinates(input.SHA256, input.FileIdentifier)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(pypiProjectPath, project, sha, file), input.FileIdentifier, fetchOptions{op: opPypi, notFound: hintNotFound})
}

// GroupPypiFileDownload downloads a PyPI package file of a group's projects,
// through GET /groups/:id/-/packages/pypi/files/:sha256/*file_identifier.
func GroupPypiFileDownload(ctx context.Context, client *gitlabclient.Client, input GroupPypiFileInput) (DownloadOutput, error) {
	group, err := container(ctx, opPypi, fieldGroupID, input.GroupID)
	if err != nil {
		return DownloadOutput{}, err
	}
	sha, file, err := pypiCoordinates(input.SHA256, input.FileIdentifier)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(pypiGroupPath, group, sha, file), input.FileIdentifier, fetchOptions{op: opPypi, notFound: hintNotFound})
}

// pypiCoordinates escapes a PyPI file's digest and name.
func pypiCoordinates(sha256, fileIdentifier string) (sha, file piece, err error) {
	if sha, err = segment(opPypi, "sha256", sha256); err != nil {
		return piece{}, piece{}, err
	}
	file, err = segments(opPypi, "file_identifier", fileIdentifier)
	return sha, file, err
}

// NpmTarballInput names the tarball of an npm package version of a project.
type NpmTarballInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"   jsonschema:"Project ID or URL-encoded path,required"`
	PackageName string               `json:"package_name" jsonschema:"The npm package name, scope included, such as @my-scope/my-package,required"`
	FileName    string               `json:"file_name"    jsonschema:"The tarball's file name, such as my-package-1.0.0.tgz,required"`
}

// NpmTarballDownload downloads an npm package's tarball from a project,
// through GET /projects/:id/packages/npm/*package_name/-/*file_name. GitLab
// forwards a package it does not hold to the public npm registry while
// package forwarding is on.
func NpmTarballDownload(ctx context.Context, client *gitlabclient.Client, input NpmTarballInput) (DownloadOutput, error) {
	project, err := container(ctx, opNpm, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	name, file, err := npmCoordinates(opNpm, input.PackageName, input.FileName)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(npmTarballPath, project, name, file), input.FileName, fetchOptions{op: opNpm, notFound: hintNotFound})
}

// npmCoordinates escapes an npm package name and tarball name, each of which
// the route takes across segments.
func npmCoordinates(op, packageName, fileName string) (name, file piece, err error) {
	if name, err = segments(op, fieldPackageName, packageName); err != nil {
		return piece{}, piece{}, err
	}
	file, err = segments(op, fieldFileName, fileName)
	return name, file, err
}

// ComposerArchiveInput names the archive of a Composer package version of a
// project by the commit it was built from.
type ComposerArchiveInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"   jsonschema:"Project ID or URL-encoded path,required"`
	PackageName string               `json:"package_name" jsonschema:"The Composer package name, vendor included, such as my-vendor/my-package,required"`
	SHA         string               `json:"sha"          jsonschema:"The commit SHA of the package version, as its dist reference in the repository metadata names it,required"`
}

// composerQuery is the query of a Composer archive download.
type composerQuery struct {
	SHA string `url:"sha"`
}

// ComposerArchiveDownload downloads a Composer package's archive from a
// project, through GET /projects/:id/packages/composer/archives/*package_name
// with the version's commit as sha.
func ComposerArchiveDownload(ctx context.Context, client *gitlabclient.Client, input ComposerArchiveInput) (DownloadOutput, error) {
	project, err := container(ctx, opComposer, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	name, err := segments(opComposer, fieldPackageName, strings.TrimSuffix(input.PackageName, ".zip"))
	if err != nil {
		return DownloadOutput{}, err
	}
	if strings.TrimSpace(input.SHA) == "" {
		return DownloadOutput{}, toolutil.ErrRequiredString(opComposer, "sha")
	}
	return download(ctx, client, fmt.Sprintf(composerArchivePath, project, name), input.PackageName+".zip",
		fetchOptions{op: opComposer, query: composerQuery{SHA: input.SHA}, notFound: hintNotFound})
}

// CargoCrateInput names one version of a crate of a project.
type CargoCrateInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"      jsonschema:"Project ID or URL-encoded path,required"`
	PackageName    string               `json:"package_name"    jsonschema:"The crate name,required"`
	PackageVersion string               `json:"package_version" jsonschema:"The crate version, such as 1.0.0,required"`
}

// CargoCrateDownload downloads a crate from a project's Cargo registry,
// through GET /projects/:id/packages/cargo/:package_name/:package_version/
// download, which reads the token as a Bearer alone.
func CargoCrateDownload(ctx context.Context, client *gitlabclient.Client, input CargoCrateInput) (DownloadOutput, error) {
	project, err := container(ctx, opCargo, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	name, version, err := nameAndVersion(opCargo, input.PackageName, input.PackageVersion)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(cargoCratePath, project, name, version), input.PackageName+"-"+input.PackageVersion+".crate",
		fetchOptions{op: opCargo, options: bearerAuth(client), notFound: hintNotFound})
}

// GoModuleInput names one version of a Go module of a project.
type GoModuleInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id"     jsonschema:"Project ID or URL-encoded path,required"`
	ModuleName    string               `json:"module_name"    jsonschema:"The module path, such as gitlab.example.com/my-group/my-project, with any uppercase letter written as ! and its lowercase as the Go module proxy protocol escapes it,required"`
	ModuleVersion string               `json:"module_version" jsonschema:"The module version, such as v1.0.0, a tag of the project,required"`
}

// GoModuleFileDownload downloads a Go module version's go.mod from a
// project's module proxy, through GET /projects/:id/packages/go/
// *module_name/@v/:module_version.mod.
func GoModuleFileDownload(ctx context.Context, client *gitlabclient.Client, input GoModuleInput) (DownloadOutput, error) {
	project, module, version, err := goCoordinates(ctx, input)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(goModPath, project, module, version), input.ModuleVersion+".mod", fetchOptions{op: opGo, notFound: hintNotFound})
}

// GoModuleSourceDownload downloads a Go module version's source archive from
// a project's module proxy, through GET /projects/:id/packages/go/
// *module_name/@v/:module_version.zip.
func GoModuleSourceDownload(ctx context.Context, client *gitlabclient.Client, input GoModuleInput) (DownloadOutput, error) {
	project, module, version, err := goCoordinates(ctx, input)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(goZipPath, project, module, version), input.ModuleVersion+".zip", fetchOptions{op: opGo, notFound: hintNotFound})
}

// goCoordinates escapes a Go module's project, path and version.
func goCoordinates(ctx context.Context, input GoModuleInput) (project, module, version piece, err error) {
	if project, err = container(ctx, opGo, fieldProjectID, input.ProjectID); err != nil {
		return piece{}, piece{}, piece{}, err
	}
	if module, err = segments(opGo, "module_name", input.ModuleName); err != nil {
		return piece{}, piece{}, piece{}, err
	}
	version, err = segment(opGo, "module_version", input.ModuleVersion)
	return project, module, version, err
}

// HelmChartInput names one chart file of a project's Helm channel.
type HelmChartInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Channel   string               `json:"channel"    jsonschema:"The Helm channel the chart was published to, such as stable,required"`
	FileName  string               `json:"file_name"  jsonschema:"The chart's file name, with or without .tgz, such as mychart-0.1.0,required"`
}

// HelmChartDownload downloads a Helm chart from a project's repository,
// through GET /projects/:id/packages/helm/:channel/charts/:file_name.tgz,
// which reads the token through HTTP Basic alone.
func HelmChartDownload(ctx context.Context, client *gitlabclient.Client, input HelmChartInput) (DownloadOutput, error) {
	project, err := container(ctx, opHelm, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	channel, err := segment(opHelm, "channel", input.Channel)
	if err != nil {
		return DownloadOutput{}, err
	}
	name := strings.TrimSuffix(input.FileName, ".tgz")
	file, err := segment(opHelm, fieldFileName, name)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(helmChartPath, project, channel, file), name+".tgz",
		fetchOptions{op: opHelm, options: anyBasicAuth(client), basic: true, notFound: hintNotFound})
}

// NugetPackageInput names one file of a NuGet package version of a project.
type NugetPackageInput struct {
	ProjectID       toolutil.StringOrInt `json:"project_id"       jsonschema:"Numeric project ID: GitLab's NuGet routes take no project path,required"`
	PackageName     string               `json:"package_name"     jsonschema:"The NuGet package ID, lowercase as the feed names it, such as my.package,required"`
	PackageVersion  string               `json:"package_version"  jsonschema:"The package version, such as 1.0.0,required"`
	PackageFilename string               `json:"package_filename" jsonschema:"The file to download, such as my.package.1.0.0.nupkg,required"`
}

// NugetPackageDownload downloads a NuGet package's content from a project's
// feed, through GET /projects/:id/packages/nuget/download/*package_name/
// *package_version/*package_filename, which reads the token through HTTP
// Basic under its owner's username.
func NugetPackageDownload(ctx context.Context, client *gitlabclient.Client, input NugetPackageInput) (DownloadOutput, error) {
	project, err := numericProject(ctx, opNuget, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	name, version, err := nameAndVersion(opNuget, input.PackageName, input.PackageVersion)
	if err != nil {
		return DownloadOutput{}, err
	}
	file, err := segment(opNuget, "package_filename", input.PackageFilename)
	if err != nil {
		return DownloadOutput{}, err
	}
	auth, err := ownerBasicAuth(ctx, client, opNuget)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(nugetContentPath, project, name, version, file), input.PackageFilename,
		fetchOptions{op: opNuget, options: auth, basic: true, notFound: hintNotFound})
}

// RpmFileInput names one RPM package file of a project by its package file
// ID.
type RpmFileInput struct {
	ProjectID     toolutil.StringOrInt `json:"project_id"      jsonschema:"Project ID or URL-encoded path,required"`
	PackageFileID int64                `json:"package_file_id" jsonschema:"The package file ID, as package.file_list returns it,required"`
	FileName      string               `json:"file_name"       jsonschema:"The RPM file's name, such as my-package-1.0-1.x86_64.rpm,required"`
}

// RpmFileDownload downloads an RPM package file from a project's
// repository, through GET /projects/:id/packages/rpm/*package_file_id/
// *file_name, which reads the token through HTTP Basic under its owner's
// username.
func RpmFileDownload(ctx context.Context, client *gitlabclient.Client, input RpmFileInput) (DownloadOutput, error) {
	project, err := container(ctx, opRpm, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	if input.PackageFileID <= 0 {
		return DownloadOutput{}, toolutil.ErrRequiredInt64(opRpm, "package_file_id")
	}
	file, err := segment(opRpm, fieldFileName, input.FileName)
	if err != nil {
		return DownloadOutput{}, err
	}
	auth, err := ownerBasicAuth(ctx, client, opRpm)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(rpmFilePath, project, input.PackageFileID, file), input.FileName,
		fetchOptions{op: opRpm, options: auth, basic: true, notFound: hintNotFound})
}

// RubygemInput names one gem file of a project.
type RubygemInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	FileName  string               `json:"file_name"  jsonschema:"The gem's file name, such as my_gem-1.0.0.gem,required"`
}

// RubygemDownload downloads a gem from a project's repository, through GET
// /projects/:id/packages/rubygems/gems/:file_name, which reads the token
// through HTTP Basic.
func RubygemDownload(ctx context.Context, client *gitlabclient.Client, input RubygemInput) (DownloadOutput, error) {
	project, err := container(ctx, opRubygem, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	file, err := segment(opRubygem, fieldFileName, input.FileName)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(rubygemPath, project, file), input.FileName,
		fetchOptions{op: opRubygem, options: anyBasicAuth(client), basic: true, notFound: hintNotFound})
}

// DebianPoolFields are the coordinates of a file in a Debian pool.
type DebianPoolFields struct {
	Distribution   string `json:"distribution"    jsonschema:"The codename or suite of the distribution, such as sid,required"`
	Letter         string `json:"letter"          jsonschema:"The pool letter of the source package: its first letter, or lib and its fourth letter for a lib package, such as m or libm,required"`
	PackageName    string `json:"package_name"    jsonschema:"The source package name,required"`
	PackageVersion string `json:"package_version" jsonschema:"The package version, such as 1.0-1,required"`
	FileName       string `json:"file_name"       jsonschema:"The file to download, such as my-package_1.0-1_amd64.deb,required"`
}

// DebianFileInput names one file of a project's Debian pool.
type DebianFileInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	DebianPoolFields
}

// GroupDebianFileInput names one file of a group's Debian pool, which names
// the project that holds it.
type GroupDebianFileInput struct {
	GroupID       toolutil.StringOrInt `json:"group_id"   jsonschema:"Group ID or URL-encoded path,required"`
	PoolProjectID int64                `json:"project_id" jsonschema:"The numeric ID of the project in the group that holds the package,required"`
	DebianPoolFields
}

// DebianFileDownload downloads a Debian package file from a project's
// repository, through GET /projects/:id/packages/debian/pool/:distribution/
// :letter/:package_name/:package_version/:file_name, which reads the token
// through HTTP Basic under its owner's username.
func DebianFileDownload(ctx context.Context, client *gitlabclient.Client, input DebianFileInput) (DownloadOutput, error) {
	project, err := container(ctx, opDebian, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	pool, err := debianCoordinates(input.DebianPoolFields)
	if err != nil {
		return DownloadOutput{}, err
	}
	auth, err := ownerBasicAuth(ctx, client, opDebian)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(debianProjectPoolPath, project, pool[0], pool[1], pool[2], pool[3], pool[4]), input.FileName,
		fetchOptions{op: opDebian, options: auth, basic: true, notFound: hintDebianNotFound})
}

// GroupDebianFileDownload downloads a Debian package file from a group's
// repository, through GET /groups/:id/-/packages/debian/pool/:distribution/
// :project_id/:letter/:package_name/:package_version/:file_name, which reads
// the token through HTTP Basic under its owner's username.
func GroupDebianFileDownload(ctx context.Context, client *gitlabclient.Client, input GroupDebianFileInput) (DownloadOutput, error) {
	group, err := container(ctx, opDebian, fieldGroupID, input.GroupID)
	if err != nil {
		return DownloadOutput{}, err
	}
	if input.PoolProjectID <= 0 {
		return DownloadOutput{}, toolutil.ErrRequiredInt64(opDebian, fieldProjectID)
	}
	pool, err := debianCoordinates(input.DebianPoolFields)
	if err != nil {
		return DownloadOutput{}, err
	}
	auth, err := ownerBasicAuth(ctx, client, opDebian)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(debianGroupPoolPath, group, pool[0], input.PoolProjectID, pool[1], pool[2], pool[3], pool[4]), input.FileName,
		fetchOptions{op: opDebian, options: auth, basic: true, notFound: hintDebianNotFound})
}

// hintDebianNotFound is the Debian download's 404 hint: GitLab serves the
// pool only while the Debian feature flags are on.
const hintDebianNotFound = "GitLab serves a Debian pool only while the debian_packages feature flag (debian_group_packages for a group) is on, which it is not by default; otherwise verify the distribution, the letter, the package and the file name"

// debianCoordinates escapes the five pool coordinates in route order.
func debianCoordinates(f DebianPoolFields) ([5]piece, error) {
	var out [5]piece
	for i, field := range []struct{ name, value string }{
		{"distribution", f.Distribution},
		{"letter", f.Letter},
		{fieldPackageName, f.PackageName},
		{fieldVersion, f.PackageVersion},
		{fieldFileName, f.FileName},
	} {
		escaped, err := segment(opDebian, field.name, field.value)
		if err != nil {
			return out, err
		}
		out[i] = escaped
	}
	return out, nil
}

// TerraformModuleInput names a module of a project's Terraform registry and,
// for the version download, its version.
type TerraformModuleInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	ModuleName   string               `json:"module_name"             jsonschema:"The module name, such as infra-registry,required"`
	ModuleSystem string               `json:"module_system"           jsonschema:"The module's provider system, such as aws,required"`
	TerraformGet bool                 `json:"terraform_get,omitempty" jsonschema:"Ask for the download location rather than the archive: GitLab answers with the X-Terraform-Get header, published as location, as terraform init reads it"`
}

// TerraformModuleVersionInput is TerraformModuleInput with the version.
type TerraformModuleVersionInput struct {
	TerraformModuleInput
	ModuleVersion string `json:"module_version" jsonschema:"The module version, a semantic version such as 1.0.0,required"`
}

// terraformQuery is the query of a module download, which asks for the
// location rather than the archive.
type terraformQuery struct {
	TerraformGet string `url:"terraform-get,omitempty"`
}

// TerraformModuleDownload downloads the latest version of a module from a
// project's Terraform registry, through GET /projects/:id/packages/terraform/
// modules/:module_name/:module_system, which reads the token through HTTP
// Basic under its owner's username.
func TerraformModuleDownload(ctx context.Context, client *gitlabclient.Client, input TerraformModuleInput) (DownloadOutput, error) {
	project, name, system, err := terraformCoordinates(ctx, input)
	if err != nil {
		return DownloadOutput{}, err
	}
	auth, err := ownerBasicAuth(ctx, client, opTerraform)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(terraformLatestPath, project, name, system), input.ModuleName+"-"+input.ModuleSystem+".tgz",
		fetchOptions{op: opTerraform, query: terraformGet(input.TerraformGet), options: auth, basic: true, notFound: hintNotFound})
}

// TerraformModuleVersionDownload downloads one version of a module from a
// project's Terraform registry, through GET /projects/:id/packages/terraform/
// modules/:module_name/:module_system/*module_version, which reads the token
// through HTTP Basic under its owner's username.
func TerraformModuleVersionDownload(ctx context.Context, client *gitlabclient.Client, input TerraformModuleVersionInput) (DownloadOutput, error) {
	project, name, system, err := terraformCoordinates(ctx, input.TerraformModuleInput)
	if err != nil {
		return DownloadOutput{}, err
	}
	version, err := segments(opTerraform, "module_version", input.ModuleVersion)
	if err != nil {
		return DownloadOutput{}, err
	}
	auth, err := ownerBasicAuth(ctx, client, opTerraform)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(terraformVersionPath, project, name, system, version),
		input.ModuleName+"-"+input.ModuleSystem+"-"+input.ModuleVersion+".tgz",
		fetchOptions{op: opTerraform, query: terraformGet(input.TerraformGet), options: auth, basic: true, notFound: hintNotFound})
}

// terraformCoordinates escapes a module's project, name and system.
func terraformCoordinates(ctx context.Context, input TerraformModuleInput) (project, name, system piece, err error) {
	if project, err = container(ctx, opTerraform, fieldProjectID, input.ProjectID); err != nil {
		return piece{}, piece{}, piece{}, err
	}
	if name, err = segment(opTerraform, "module_name", input.ModuleName); err != nil {
		return piece{}, piece{}, piece{}, err
	}
	system, err = segment(opTerraform, "module_system", input.ModuleSystem)
	return project, name, system, err
}

// terraformGet maps the flag onto the one value the route accepts.
func terraformGet(location bool) terraformQuery {
	if location {
		return terraformQuery{TerraformGet: "1"}
	}
	return terraformQuery{}
}

// ProxyMavenInput names one Maven file the project's dependency proxy for
// packages serves from its upstream.
type ProxyMavenInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Path      string               `json:"path"       jsonschema:"The Maven path of the package version: the group ID with its dots as slashes, the artifact ID and the version, such as org/junit/junit/4.13,required"`
	FileName  string               `json:"file_name"  jsonschema:"The file to download, such as junit-4.13.jar,required"`
}

// ProxyNpmInput names one npm tarball the project's dependency proxy for
// packages serves from its upstream.
type ProxyNpmInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"   jsonschema:"Project ID or URL-encoded path,required"`
	PackageName string               `json:"package_name" jsonschema:"The npm package name, scope included, such as @my-scope/my-package,required"`
	FileName    string               `json:"file_name"    jsonschema:"The tarball's file name, such as my-package-1.0.0.tgz,required"`
}

// hintProxyNotFound is the dependency proxy's 404 hint.
const hintProxyNotFound = "GitLab answers 404 when the project's dependency proxy for packages is off or has no upstream for the format, and for a file the upstream does not hold; the proxy needs GitLab Premium and the project's package registry"

// ProxyMavenDownload downloads a Maven package file through a project's
// dependency proxy for packages, through GET /projects/:id/
// dependency_proxy/packages/maven/*path/:file_name.
func ProxyMavenDownload(ctx context.Context, client *gitlabclient.Client, input ProxyMavenInput) (DownloadOutput, error) {
	project, err := container(ctx, opProxyMaven, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	path, err := segments(opProxyMaven, "path", input.Path)
	if err != nil {
		return DownloadOutput{}, err
	}
	file, err := segment(opProxyMaven, fieldFileName, input.FileName)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(proxyMavenPath, project, path, file), input.FileName,
		fetchOptions{op: opProxyMaven, notFound: hintProxyNotFound})
}

// ProxyNpmDownload downloads an npm tarball through a project's dependency
// proxy for packages, through GET /projects/:id/dependency_proxy/packages/
// npm/*package_name/-/*file_name, which reads the token as a Bearer alone.
func ProxyNpmDownload(ctx context.Context, client *gitlabclient.Client, input ProxyNpmInput) (DownloadOutput, error) {
	project, err := container(ctx, opProxyNpm, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	name, file, err := npmCoordinates(opProxyNpm, input.PackageName, input.FileName)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(proxyNpmPath, project, name, file), input.FileName,
		fetchOptions{op: opProxyNpm, options: bearerAuth(client), notFound: hintProxyNotFound})
}

// container refuses, before any request, a call that has ended or names no
// project or group, and escapes the one it names.
func container(ctx context.Context, op, field string, id toolutil.StringOrInt) (piece, error) {
	if err := ctx.Err(); err != nil {
		return piece{}, err
	}
	if strings.TrimSpace(id.String()) == "" {
		return piece{}, toolutil.ErrRequiredString(op, field)
	}
	return piece{gl.PathEscape(id.String())}, nil
}

// numericProject is container for the NuGet routes, which take a project by
// its numeric ID alone.
func numericProject(ctx context.Context, op string, id toolutil.StringOrInt) (piece, error) {
	project, err := container(ctx, op, fieldProjectID, id)
	if err != nil {
		return piece{}, err
	}
	if strings.Trim(project.escaped, "0123456789") != "" {
		return piece{}, fmt.Errorf("%s: project_id must be the numeric project ID, which GitLab's NuGet routes require; read it with project.get", op)
	}
	return project, nil
}

// nameAndVersion escapes a package name and version, each one segment.
func nameAndVersion(op, name, version string) (escapedName, escapedVersion piece, err error) {
	if escapedName, err = segment(op, fieldPackageName, name); err != nil {
		return piece{}, piece{}, err
	}
	escapedVersion, err = segment(op, fieldVersion, version)
	return escapedName, escapedVersion, err
}
