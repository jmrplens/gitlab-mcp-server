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

// The NuGet feed routes GitLab serves with or without a token
// (public_endpoint): the service indexes, the V2 OData documents and the
// symbol file download of a project and a group.
const (
	nugetIndexProjectPath    = "projects/%s/packages/nuget/index"
	nugetIndexGroupPath      = "groups/%s/-/packages/nuget/index"
	nugetV2ProjectPath       = "projects/%s/packages/nuget/v2"
	nugetV2GroupPath         = "groups/%s/-/packages/nuget/v2"
	nugetMetadataProjectPath = "projects/%s/packages/nuget/v2/$metadata"
	nugetMetadataGroupPath   = "groups/%s/-/packages/nuget/v2/$metadata"
	nugetFindByIDPath        = "projects/%s/packages/nuget/v2/FindPackagesById()"
	nugetPackagesPath        = "projects/%s/packages/nuget/v2/Packages()"
	nugetPackagePath         = "projects/%s/packages/nuget/v2/Packages(Id='%s',Version='%s')"
	nugetSymbolProjectPath   = "projects/%s/packages/nuget/symbolfiles/%s/%s/%s"
	nugetSymbolGroupPath     = "groups/%s/-/packages/nuget/symbolfiles/%s/%s/%s"
)

// The operations the feed reads wrap their errors with.
const (
	opNugetIndex    = "package_nuget_index"
	opNugetV2       = "package_nuget_v2_index"
	opNugetMetadata = "package_nuget_v2_metadata"
	opNugetFind     = "package_nuget_v2_find_by_id"
	opNugetPackages = "package_nuget_v2_package_list"
	opNugetPackage  = "package_nuget_v2_package_get"
	opNugetSymbol   = "package_nuget_symbol_file_download"
)

// The hints of the feed reads: a 404 for a project or group GitLab does not
// find or lets the caller not read, and for a package it does not hold; and
// the symbol download's 403 for an instance with the symbol server off.
const (
	hintNugetNotFound = "verify the project or group and the package ID; GitLab answers 404 for a feed it does not find or lets the caller not read, and for a package it does not hold"
	hintNugetSymbol   = "GitLab answers 403 while the namespace's NuGet symbol server is off, 400 without a checksum, and 404 for a symbol whose file name, signature and checksum no file matches"
)

// NugetProjectInput names a project's NuGet feed.
type NugetProjectInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Numeric project ID: GitLab's NuGet routes take no project path,required"`
}

// NugetGroupInput names a group's NuGet feed.
type NugetGroupInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
}

// NugetPackageIDInput names a package of a project's NuGet feed by its ID.
type NugetPackageIDInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"   jsonschema:"Numeric project ID: GitLab's NuGet routes take no project path,required"`
	PackageName string               `json:"package_name" jsonschema:"The NuGet package ID, such as My.Package,required"`
}

// NugetPackageVersionInput names one version of a package of a project's
// NuGet feed.
type NugetPackageVersionInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"      jsonschema:"Numeric project ID: GitLab's NuGet routes take no project path,required"`
	PackageName    string               `json:"package_name"    jsonschema:"The NuGet package ID, such as My.Package,required"`
	PackageVersion string               `json:"package_version" jsonschema:"The package version, such as 1.0.0,required"`
}

// NugetSymbolFields name one symbol file by the three values a debugger
// asks for it with.
type NugetSymbolFields struct {
	FileName  string `json:"file_name" jsonschema:"The symbol file name, such as mypackage.pdb,required"`
	Signature string `json:"signature" jsonschema:"The symbol file's signature, as the debugger asks for it, such as k813f89485474661234z7109cve5709eFFFFFFFF,required"`
	Checksum  string `json:"checksum"  jsonschema:"The SHA-256 checksum of the symbol file, with or without its SHA256: prefix, sent as the Symbolchecksum header GitLab requires,required"`
}

// NugetSymbolInput names one symbol file of a project's NuGet feed.
type NugetSymbolInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Numeric project ID: GitLab's NuGet routes take no project path,required"`
	NugetSymbolFields
}

// GroupNugetSymbolInput names one symbol file of a group's NuGet feed.
type GroupNugetSymbolInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	NugetSymbolFields
}

// nugetFindQuery is the query of FindPackagesById(), the package ID quoted
// as the NuGet V2 client sends it.
type nugetFindQuery struct {
	ID string `url:"id"`
}

// nugetFilterQuery is the query of Packages(), the OData filter the NuGet V2
// client enumerates one package's versions with.
type nugetFilterQuery struct {
	Filter string `url:"$filter"`
}

// NugetIndex reads the NuGet V3 service index of a project's feed, through
// GET /projects/:id/packages/nuget/index.
func NugetIndex(ctx context.Context, client *gitlabclient.Client, input NugetProjectInput) (DocumentOutput, error) {
	project, err := numericProject(ctx, opNugetIndex, input.ProjectID)
	if err != nil {
		return DocumentOutput{}, err
	}
	return document(ctx, client, fmt.Sprintf(nugetIndexProjectPath, project), "NuGet V3 service index", fetchOptions{op: opNugetIndex, notFound: hintNugetNotFound})
}

// GroupNugetIndex reads the NuGet V3 service index of a group's feed,
// through GET /groups/:id/-/packages/nuget/index.
func GroupNugetIndex(ctx context.Context, client *gitlabclient.Client, input NugetGroupInput) (DocumentOutput, error) {
	group, err := container(ctx, opNugetIndex, fieldGroupID, input.GroupID)
	if err != nil {
		return DocumentOutput{}, err
	}
	return document(ctx, client, fmt.Sprintf(nugetIndexGroupPath, group), "NuGet V3 service index", fetchOptions{op: opNugetIndex, notFound: hintNugetNotFound})
}

// NugetV2Index reads the NuGet V2 service index of a project's feed,
// through GET /projects/:id/packages/nuget/v2.
func NugetV2Index(ctx context.Context, client *gitlabclient.Client, input NugetProjectInput) (DocumentOutput, error) {
	project, err := numericProject(ctx, opNugetV2, input.ProjectID)
	if err != nil {
		return DocumentOutput{}, err
	}
	return document(ctx, client, fmt.Sprintf(nugetV2ProjectPath, project), "NuGet V2 service index", fetchOptions{op: opNugetV2, notFound: hintNugetNotFound})
}

// GroupNugetV2Index reads the NuGet V2 service index of a group's feed,
// through GET /groups/:id/-/packages/nuget/v2.
func GroupNugetV2Index(ctx context.Context, client *gitlabclient.Client, input NugetGroupInput) (DocumentOutput, error) {
	group, err := container(ctx, opNugetV2, fieldGroupID, input.GroupID)
	if err != nil {
		return DocumentOutput{}, err
	}
	return document(ctx, client, fmt.Sprintf(nugetV2GroupPath, group), "NuGet V2 service index", fetchOptions{op: opNugetV2, notFound: hintNugetNotFound})
}

// NugetV2Metadata reads the OData $metadata document of a project's NuGet V2
// feed, through GET /projects/:id/packages/nuget/v2/$metadata.
func NugetV2Metadata(ctx context.Context, client *gitlabclient.Client, input NugetProjectInput) (DocumentOutput, error) {
	project, err := numericProject(ctx, opNugetMetadata, input.ProjectID)
	if err != nil {
		return DocumentOutput{}, err
	}
	return document(ctx, client, fmt.Sprintf(nugetMetadataProjectPath, project), "NuGet V2 $metadata", fetchOptions{op: opNugetMetadata, notFound: hintNugetNotFound})
}

// GroupNugetV2Metadata reads the OData $metadata document of a group's NuGet
// V2 feed, through GET /groups/:id/-/packages/nuget/v2/$metadata.
func GroupNugetV2Metadata(ctx context.Context, client *gitlabclient.Client, input NugetGroupInput) (DocumentOutput, error) {
	group, err := container(ctx, opNugetMetadata, fieldGroupID, input.GroupID)
	if err != nil {
		return DocumentOutput{}, err
	}
	return document(ctx, client, fmt.Sprintf(nugetMetadataGroupPath, group), "NuGet V2 $metadata", fetchOptions{op: opNugetMetadata, notFound: hintNugetNotFound})
}

// NugetV2FindByID reads every version of a package of a project's NuGet V2
// feed as an OData feed, through GET /projects/:project_id/packages/nuget/
// v2/FindPackagesById()?id='<package_name>'.
func NugetV2FindByID(ctx context.Context, client *gitlabclient.Client, input NugetPackageIDInput) (DocumentOutput, error) {
	project, err := numericProject(ctx, opNugetFind, input.ProjectID)
	if err != nil {
		return DocumentOutput{}, err
	}
	if strings.TrimSpace(input.PackageName) == "" {
		return DocumentOutput{}, toolutil.ErrRequiredString(opNugetFind, fieldPackageName)
	}
	return document(ctx, client, fmt.Sprintf(nugetFindByIDPath, project), "NuGet V2 FindPackagesById feed",
		fetchOptions{op: opNugetFind, query: nugetFindQuery{ID: "'" + input.PackageName + "'"}, notFound: hintNugetNotFound})
}

// NugetV2PackageList enumerates the versions of a package of a project's
// NuGet V2 feed as an OData feed, through GET /projects/:project_id/packages/
// nuget/v2/Packages()?$filter=tolower(Id) eq '<package_name>'.
func NugetV2PackageList(ctx context.Context, client *gitlabclient.Client, input NugetPackageIDInput) (DocumentOutput, error) {
	project, err := numericProject(ctx, opNugetPackages, input.ProjectID)
	if err != nil {
		return DocumentOutput{}, err
	}
	if strings.TrimSpace(input.PackageName) == "" {
		return DocumentOutput{}, toolutil.ErrRequiredString(opNugetPackages, fieldPackageName)
	}
	filter := "tolower(Id) eq '" + strings.ToLower(input.PackageName) + "'"
	return document(ctx, client, fmt.Sprintf(nugetPackagesPath, project), "NuGet V2 Packages feed",
		fetchOptions{op: opNugetPackages, query: nugetFilterQuery{Filter: filter}, notFound: hintNugetNotFound})
}

// NugetV2PackageGet reads one version of a package of a project's NuGet V2
// feed as an OData entry, through GET /projects/:project_id/packages/nuget/
// v2/Packages(Id='<package_name>',Version='<package_version>').
func NugetV2PackageGet(ctx context.Context, client *gitlabclient.Client, input NugetPackageVersionInput) (DocumentOutput, error) {
	project, err := numericProject(ctx, opNugetPackage, input.ProjectID)
	if err != nil {
		return DocumentOutput{}, err
	}
	name, version, err := nameAndVersion(opNugetPackage, input.PackageName, input.PackageVersion)
	if err != nil {
		return DocumentOutput{}, err
	}
	return document(ctx, client, fmt.Sprintf(nugetPackagePath, project, name, version), "NuGet V2 package entry",
		fetchOptions{op: opNugetPackage, notFound: hintNugetNotFound})
}

// NugetSymbolFileDownload downloads a symbol file from a project's NuGet
// feed, through GET /projects/:id/packages/nuget/symbolfiles/*file_name/
// *signature/*same_file_name with the Symbolchecksum header.
func NugetSymbolFileDownload(ctx context.Context, client *gitlabclient.Client, input NugetSymbolInput) (DownloadOutput, error) {
	project, err := numericProject(ctx, opNugetSymbol, input.ProjectID)
	if err != nil {
		return DownloadOutput{}, err
	}
	file, signature, checksum, err := symbolCoordinates(input.NugetSymbolFields)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(nugetSymbolProjectPath, project, file, signature, file), input.FileName,
		fetchOptions{op: opNugetSymbol, options: checksum, notFound: hintNugetSymbol})
}

// GroupNugetSymbolFileDownload downloads a symbol file from a group's NuGet
// feed, through GET /groups/:id/-/packages/nuget/symbolfiles/*file_name/
// *signature/*same_file_name with the Symbolchecksum header.
func GroupNugetSymbolFileDownload(ctx context.Context, client *gitlabclient.Client, input GroupNugetSymbolInput) (DownloadOutput, error) {
	group, err := container(ctx, opNugetSymbol, fieldGroupID, input.GroupID)
	if err != nil {
		return DownloadOutput{}, err
	}
	file, signature, checksum, err := symbolCoordinates(input.NugetSymbolFields)
	if err != nil {
		return DownloadOutput{}, err
	}
	return download(ctx, client, fmt.Sprintf(nugetSymbolGroupPath, group, file, signature, file), input.FileName,
		fetchOptions{op: opNugetSymbol, options: checksum, notFound: hintNugetSymbol})
}

// symbolCoordinates escapes a symbol file's name and signature and builds
// the Symbolchecksum header from its checksum.
func symbolCoordinates(f NugetSymbolFields) (file, signature piece, headers []gl.RequestOptionFunc, err error) {
	if file, err = segment(opNugetSymbol, fieldFileName, f.FileName); err != nil {
		return piece{}, piece{}, nil, err
	}
	if signature, err = segment(opNugetSymbol, "signature", f.Signature); err != nil {
		return piece{}, piece{}, nil, err
	}
	checksum := strings.TrimSpace(f.Checksum)
	if checksum == "" {
		return piece{}, piece{}, nil, toolutil.ErrRequiredString(opNugetSymbol, "checksum")
	}
	if !strings.HasPrefix(strings.ToUpper(checksum), "SHA256:") {
		checksum = "SHA256:" + checksum
	}
	return file, signature, []gl.RequestOptionFunc{gl.WithHeader("Symbolchecksum", checksum)}, nil
}
