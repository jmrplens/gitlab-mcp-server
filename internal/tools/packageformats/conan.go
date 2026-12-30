// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package packageformats

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The Conan routes: the availability check of the instance's remote and of
// a project's, and the recipe and package file downloads of the v1 remotes
// and of a project's v2 remote.
const (
	conanPingInstancePath    = "packages/conan/v1/ping"
	conanPingProjectPath     = "projects/%s/packages/conan/v1/ping"
	conanV1RecipeProject     = "projects/%s/packages/conan/v1/files/%s/%s/%s/%s/%s/export/%s"
	conanV1PackageProject    = "projects/%s/packages/conan/v1/files/%s/%s/%s/%s/%s/package/%s/%s/%s"
	conanV1RecipeInstance    = "packages/conan/v1/files/%s/%s/%s/%s/%s/export/%s"
	conanV1PackageInstance   = "packages/conan/v1/files/%s/%s/%s/%s/%s/package/%s/%s/%s"
	conanV2RecipeProject     = "projects/%s/packages/conan/v2/conans/%s/%s/%s/%s/revisions/%s/files/%s"
	conanV2PackageProject    = "projects/%s/packages/conan/v2/conans/%s/%s/%s/%s/revisions/%s/packages/%s/revisions/%s/files/%s"
	opConanPing              = "package_conan_ping"
	opConan                  = "package_conan_file_download"
	conanDefaultRevision     = "0"
	conanCapabilitiesHeader  = "X-Conan-Server-Capabilities"
	fieldConanRecipeRevision = "recipe_revision"
)

// conanFileNames are the files every Conan download route takes, a recipe's
// and a package's alike (CONAN_RECIPE_FILES and CONAN_PACKAGE_FILES in
// lib/gitlab/regex/packages.rb at GitLab 19.7.0-ee). The schema offers all of
// them on both kinds of route, as GitLab does: the upload routes take the
// same list, so a file of the other kind can be there to download.
var conanFileNames = []string{
	"conanfile.py", "conanmanifest.txt", "conan_sources.tgz", "conan_export.tgz", "conaninfo.txt", "conan_package.tgz",
}

// hintConanNotFound is the 404 hint of a Conan download.
const hintConanNotFound = "verify the recipe reference (name, version, user and channel, _ for a recipe published without a user or channel) and the file name; the v1 remotes take revision 0, and GitLab answers 404 for a recipe or a file it does not hold"

// ConanReference is a Conan recipe reference: name/version@user/channel.
type ConanReference struct {
	PackageName     string `json:"package_name"     jsonschema:"The recipe name,required"`
	PackageVersion  string `json:"package_version"  jsonschema:"The recipe version, such as 1.0.0,required"`
	PackageUsername string `json:"package_username" jsonschema:"The recipe's user: the project's full path with + in place of /, or _ for a recipe published without one,required"`
	PackageChannel  string `json:"package_channel"  jsonschema:"The recipe's channel, such as stable, or _ for a recipe published without one,required"`
}

// ConanRecipeFileInput names one recipe file of a project's v1 remote.
type ConanRecipeFileInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ConanReference
	RecipeRevision string `json:"recipe_revision,omitempty" jsonschema:"The recipe revision. The v1 remote serves revision 0 alone, its default"`
	FileName       string `json:"file_name"                 jsonschema:"The recipe file. conaninfo.txt and conan_package.tgz belong to a package rather than to a recipe,required"`
}

// ConanPackageFileInput names one package file of a project's v1 remote.
type ConanPackageFileInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ConanReference
	RecipeRevision        string `json:"recipe_revision,omitempty"  jsonschema:"The recipe revision. The v1 remote serves revision 0 alone, its default"`
	ConanPackageReference string `json:"conan_package_reference"    jsonschema:"The package reference, the hash Conan computes from the package's settings and options,required"`
	PackageRevision       string `json:"package_revision,omitempty" jsonschema:"The package revision. The v1 remote serves revision 0 alone, its default"`
	FileName              string `json:"file_name"                  jsonschema:"The package file. conanfile.py, conan_sources.tgz and conan_export.tgz belong to a recipe rather than to a package,required"`
}

// InstanceConanRecipeFileInput names one recipe file of the instance's v1
// remote, which finds the project by the recipe's user.
type InstanceConanRecipeFileInput struct {
	ConanReference
	RecipeRevision string `json:"recipe_revision,omitempty" jsonschema:"The recipe revision. The v1 remote serves revision 0 alone, its default"`
	FileName       string `json:"file_name"                 jsonschema:"The recipe file. conaninfo.txt and conan_package.tgz belong to a package rather than to a recipe,required"`
}

// InstanceConanPackageFileInput names one package file of the instance's v1
// remote.
type InstanceConanPackageFileInput struct {
	ConanReference
	RecipeRevision        string `json:"recipe_revision,omitempty"  jsonschema:"The recipe revision. The v1 remote serves revision 0 alone, its default"`
	ConanPackageReference string `json:"conan_package_reference"    jsonschema:"The package reference, the hash Conan computes from the package's settings and options,required"`
	PackageRevision       string `json:"package_revision,omitempty" jsonschema:"The package revision. The v1 remote serves revision 0 alone, its default"`
	FileName              string `json:"file_name"                  jsonschema:"The package file. conanfile.py, conan_sources.tgz and conan_export.tgz belong to a recipe rather than to a package,required"`
}

// ConanV2RecipeFileInput names one recipe file of a recipe revision of a
// project's v2 remote.
type ConanV2RecipeFileInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ConanReference
	RecipeRevision string `json:"recipe_revision" jsonschema:"The recipe revision, the hash conan list prints for it,required"`
	FileName       string `json:"file_name"       jsonschema:"The recipe file. conaninfo.txt and conan_package.tgz belong to a package rather than to a recipe,required"`
}

// ConanV2PackageFileInput names one package file of a package revision of a
// project's v2 remote.
type ConanV2PackageFileInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ConanReference
	RecipeRevision        string `json:"recipe_revision"         jsonschema:"The recipe revision, the hash conan list prints for it,required"`
	ConanPackageReference string `json:"conan_package_reference" jsonschema:"The package reference, the hash Conan computes from the package's settings and options,required"`
	PackageRevision       string `json:"package_revision"        jsonschema:"The package revision, the hash conan list prints for it,required"`
	FileName              string `json:"file_name"               jsonschema:"The package file. conanfile.py, conan_sources.tgz and conan_export.tgz belong to a recipe rather than to a package,required"`
}

// ConanPingProjectInput names the project whose remote is checked.
type ConanPingProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// ConanPingInstanceInput checks the instance's remote, which takes nothing.
type ConanPingInstanceInput struct{}

// PingOutput is the answer of a Conan remote's availability check: that it
// answered, and the capabilities it announces.
type PingOutput struct {
	toolutil.HintableOutput
	Available    bool   `json:"available"`
	Capabilities string `json:"capabilities,omitempty"`
}

// ConanRecipeFileDownload downloads a recipe file from a project's Conan v1
// remote, through GET /projects/:id/packages/conan/v1/files/:package_name/
// :package_version/:package_username/:package_channel/:recipe_revision/
// export/:file_name.
func ConanRecipeFileDownload(ctx context.Context, client *gitlabclient.Client, input ConanRecipeFileInput) (DownloadOutput, error) {
	project, err := container(ctx, opConan, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	ref, err := conanCoordinates(input.ConanReference, revisionOrDefault(input.RecipeRevision), input.FileName)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(conanV1RecipeProject, project, ref[0], ref[1], ref[2], ref[3], ref[4], ref[5]), input.FileName, conanFetch(client))
}

// ConanPackageFileDownload downloads a package file from a project's Conan
// v1 remote, through GET /projects/:id/packages/conan/v1/files/
// :package_name/:package_version/:package_username/:package_channel/
// :recipe_revision/package/:conan_package_reference/:package_revision/
// :file_name.
func ConanPackageFileDownload(ctx context.Context, client *gitlabclient.Client, input ConanPackageFileInput) (DownloadOutput, error) {
	project, err := container(ctx, opConan, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	ref, err := conanCoordinates(input.ConanReference, revisionOrDefault(input.RecipeRevision), input.FileName)
	if err != nil {
		return DownloadOutput{}, err
	}
	pkg, err := conanPackage(input.ConanPackageReference, revisionOrDefault(input.PackageRevision))
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(conanV1PackageProject, project, ref[0], ref[1], ref[2], ref[3], ref[4], pkg[0], pkg[1], ref[5]), input.FileName, conanFetch(client))
}

// InstanceConanRecipeFileDownload downloads a recipe file from the
// instance's Conan v1 remote, through GET /packages/conan/v1/files/
// :package_name/:package_version/:package_username/:package_channel/
// :recipe_revision/export/:file_name.
func InstanceConanRecipeFileDownload(ctx context.Context, client *gitlabclient.Client, input InstanceConanRecipeFileInput) (DownloadOutput, error) {
	if err := ctx.Err(); err != nil {
		return DownloadOutput{}, err
	}
	ref, err := conanCoordinates(input.ConanReference, revisionOrDefault(input.RecipeRevision), input.FileName)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(conanV1RecipeInstance, ref[0], ref[1], ref[2], ref[3], ref[4], ref[5]), input.FileName, conanFetch(client))
}

// InstanceConanPackageFileDownload downloads a package file from the
// instance's Conan v1 remote, through GET /packages/conan/v1/files/
// :package_name/:package_version/:package_username/:package_channel/
// :recipe_revision/package/:conan_package_reference/:package_revision/
// :file_name.
func InstanceConanPackageFileDownload(ctx context.Context, client *gitlabclient.Client, input InstanceConanPackageFileInput) (DownloadOutput, error) {
	if err := ctx.Err(); err != nil {
		return DownloadOutput{}, err
	}
	ref, err := conanCoordinates(input.ConanReference, revisionOrDefault(input.RecipeRevision), input.FileName)
	if err != nil {
		return DownloadOutput{}, err
	}
	pkg, err := conanPackage(input.ConanPackageReference, revisionOrDefault(input.PackageRevision))
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(conanV1PackageInstance, ref[0], ref[1], ref[2], ref[3], ref[4], pkg[0], pkg[1], ref[5]), input.FileName, conanFetch(client))
}

// ConanV2RecipeFileDownload downloads a recipe file of a recipe revision
// from a project's Conan v2 remote, through GET /projects/:id/packages/
// conan/v2/conans/:package_name/:package_version/:package_username/
// :package_channel/revisions/:recipe_revision/files/:file_name.
func ConanV2RecipeFileDownload(ctx context.Context, client *gitlabclient.Client, input ConanV2RecipeFileInput) (DownloadOutput, error) {
	project, err := container(ctx, opConan, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	ref, err := conanCoordinates(input.ConanReference, input.RecipeRevision, input.FileName)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(conanV2RecipeProject, project, ref[0], ref[1], ref[2], ref[3], ref[4], ref[5]), input.FileName, conanFetch(client))
}

// ConanV2PackageFileDownload downloads a package file of a package revision
// from a project's Conan v2 remote, through GET /projects/:id/packages/
// conan/v2/conans/:package_name/:package_version/:package_username/
// :package_channel/revisions/:recipe_revision/packages/
// :conan_package_reference/revisions/:package_revision/files/:file_name.
func ConanV2PackageFileDownload(ctx context.Context, client *gitlabclient.Client, input ConanV2PackageFileInput) (DownloadOutput, error) {
	project, err := container(ctx, opConan, fieldProjectID, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	ref, err := conanCoordinates(input.ConanReference, input.RecipeRevision, input.FileName)
	if err != nil {
		return DownloadOutput{}, err
	}
	pkg, err := conanPackage(input.ConanPackageReference, input.PackageRevision)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(conanV2PackageProject, project, ref[0], ref[1], ref[2], ref[3], ref[4], pkg[0], pkg[1], ref[5]), input.FileName, conanFetch(client))
}

// ConanPingProject checks that a project's Conan remote answers, through
// GET /projects/:id/packages/conan/v1/ping.
func ConanPingProject(ctx context.Context, client *gitlabclient.Client, input ConanPingProjectInput) (PingOutput, error) {
	project, err := container(ctx, opConanPing, fieldProjectID, input.ProjectID)
	if err != nil {
		return PingOutput{}, err
	}
	return ping(ctx, client, fmt.Sprintf(conanPingProjectPath, project))
}

// ConanPingInstance checks that the instance's Conan remote answers,
// through GET /packages/conan/v1/ping.
func ConanPingInstance(ctx context.Context, client *gitlabclient.Client, _ ConanPingInstanceInput) (PingOutput, error) {
	if err := ctx.Err(); err != nil {
		return PingOutput{}, err
	}
	return ping(ctx, client, conanPingInstancePath)
}

// ping sends the GET of a remote's ping, which GitLab answers 200 with the
// capabilities header and no body.
func ping(ctx context.Context, client *gitlabclient.Client, path string) (PingOutput, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return PingOutput{}, toolutil.WrapErr(opConanPing, err)
	}
	resp, err := client.GL().Do(req, nil)
	if err != nil {
		return PingOutput{}, toolutil.WrapErrWithStatusHint(opConanPing, err, http.StatusNotFound,
			"GitLab answers 404 for a project it does not find or whose package registry is off")
	}
	return PingOutput{Available: true, Capabilities: resp.Header.Get(conanCapabilitiesHeader)}, nil
}

// conanFetch is how every Conan download is sent: the token through HTTP
// Basic, which the Conan routes read in place of PRIVATE-TOKEN.
func conanFetch(client *gitlabclient.Client) fetchOptions {
	return fetchOptions{op: opConan, options: anyBasicAuth(client), basic: true, notFound: hintConanNotFound}
}

// revisionOrDefault is the revision a v1 remote is asked for: the one given,
// or 0, the only one it serves.
func revisionOrDefault(revision string) string {
	if strings.TrimSpace(revision) == "" {
		return conanDefaultRevision
	}
	return revision
}

// conanCoordinates escapes a recipe reference, its revision and a file name
// in route order.
func conanCoordinates(ref ConanReference, revision, fileName string) ([6]piece, error) {
	var out [6]piece
	for i, field := range []struct{ name, value string }{
		{fieldPackageName, ref.PackageName},
		{fieldVersion, ref.PackageVersion},
		{"package_username", ref.PackageUsername},
		{"package_channel", ref.PackageChannel},
		{fieldConanRecipeRevision, revision},
		{fieldFileName, fileName},
	} {
		escaped, err := segment(opConan, field.name, field.value)
		if err != nil {
			return out, err
		}
		out[i] = escaped
	}
	return out, nil
}

// conanPackage escapes a package reference and its revision.
func conanPackage(reference, revision string) ([2]piece, error) {
	ref, err := segment(opConan, "conan_package_reference", reference)
	if err != nil {
		return [2]piece{}, err
	}
	rev, err := segment(opConan, "package_revision", revision)
	return [2]piece{ref, rev}, err
}
