// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package packageformats

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ownerPackage is this package, the owner every spec names.
const ownerPackage = "packageformats"

// editionPremium is the tier the dependency proxy for packages needs: GitLab's
// Enterprise Edition mounts its routes behind a Premium licensed feature.
const editionPremium = "premium"

// The action names the specs declare.
const (
	nameMavenFile            = "maven_file_download"
	nameGroupMavenFile       = "group_maven_file_download"
	nameInstanceMavenFile    = "instance_maven_file_download"
	namePypiFile             = "pypi_file_download"
	nameGroupPypiFile        = "group_pypi_file_download"
	nameNpmTarball           = "npm_tarball_download"
	nameComposerArchive      = "composer_archive_download"
	nameCargoCrate           = "cargo_crate_download"
	nameGoModuleFile         = "go_module_file_download"
	nameGoModuleSource       = "go_module_source_download"
	nameHelmChart            = "helm_chart_download"
	nameNugetPackage         = "nuget_package_download"
	nameRpmFile              = "rpm_file_download"
	nameRubygem              = "rubygem_download"
	nameDebianFile           = "debian_file_download"
	nameGroupDebianFile      = "group_debian_file_download"
	nameTerraformModule      = "terraform_module_download"
	nameTerraformVersion     = "terraform_module_version_download"
	nameGroupTerraform       = "group_terraform_module_download"
	nameProxyMaven           = "dependency_proxy_maven_download"
	nameProxyNpm             = "dependency_proxy_npm_download"
	nameConanRecipe          = "conan_recipe_file_download"
	nameConanPackage         = "conan_package_file_download"
	nameInstanceConanRecipe  = "instance_conan_recipe_file_download"
	nameInstanceConanPackage = "instance_conan_package_file_download"
	nameConanV2Recipe        = "conan_v2_recipe_file_download"
	nameConanV2Package       = "conan_v2_package_file_download"
	nameConanPing            = "conan_ping"
	nameInstanceConanPing    = "instance_conan_ping"
	nameNugetIndex           = "nuget_index"
	nameGroupNugetIndex      = "group_nuget_index"
	nameNugetV2Index         = "nuget_v2_index"
	nameGroupNugetV2Index    = "group_nuget_v2_index"
	nameNugetV2Metadata      = "nuget_v2_metadata"
	nameGroupNugetV2Metadata = "group_nuget_v2_metadata"
	nameNugetV2FindByID      = "nuget_v2_find_by_id"
	nameNugetV2PackageList   = "nuget_v2_package_list"
	nameNugetV2PackageGet    = "nuget_v2_package_get"
	nameNugetSymbol          = "nuget_symbol_file_download"
	nameGroupNugetSymbol     = "group_nuget_symbol_file_download"
)

// The individual tools the actions project to, named domain first.
const (
	toolMavenFile            = "gitlab_package_maven_file_download"
	toolGroupMavenFile       = "gitlab_package_group_maven_file_download"
	toolInstanceMavenFile    = "gitlab_package_instance_maven_file_download"
	toolPypiFile             = "gitlab_package_pypi_file_download"
	toolGroupPypiFile        = "gitlab_package_group_pypi_file_download"
	toolNpmTarball           = "gitlab_package_npm_tarball_download"
	toolComposerArchive      = "gitlab_package_composer_archive_download"
	toolCargoCrate           = "gitlab_package_cargo_crate_download"
	toolGoModuleFile         = "gitlab_package_go_module_file_download"
	toolGoModuleSource       = "gitlab_package_go_module_source_download"
	toolHelmChart            = "gitlab_package_helm_chart_download"
	toolNugetPackage         = "gitlab_package_nuget_package_download"
	toolRpmFile              = "gitlab_package_rpm_file_download"
	toolRubygem              = "gitlab_package_rubygem_download"
	toolDebianFile           = "gitlab_package_debian_file_download"
	toolGroupDebianFile      = "gitlab_package_group_debian_file_download"
	toolTerraformModule      = "gitlab_package_terraform_module_download"
	toolTerraformVersion     = "gitlab_package_terraform_module_version_download"
	toolGroupTerraform       = "gitlab_package_group_terraform_module_download"
	toolProxyMaven           = "gitlab_package_dependency_proxy_maven_download"
	toolProxyNpm             = "gitlab_package_dependency_proxy_npm_download"
	toolConanRecipe          = "gitlab_package_conan_recipe_file_download"
	toolConanPackage         = "gitlab_package_conan_package_file_download"
	toolInstanceConanRecipe  = "gitlab_package_instance_conan_recipe_file_download"
	toolInstanceConanPackage = "gitlab_package_instance_conan_package_file_download"
	toolConanV2Recipe        = "gitlab_package_conan_v2_recipe_file_download"
	toolConanV2Package       = "gitlab_package_conan_v2_package_file_download"
	toolConanPing            = "gitlab_package_conan_ping"
	toolInstanceConanPing    = "gitlab_package_instance_conan_ping"
	toolNugetIndex           = "gitlab_package_nuget_index"
	toolGroupNugetIndex      = "gitlab_package_group_nuget_index"
	toolNugetV2Index         = "gitlab_package_nuget_v2_index"
	toolGroupNugetV2Index    = "gitlab_package_group_nuget_v2_index"
	toolNugetV2Metadata      = "gitlab_package_nuget_v2_metadata"
	toolGroupNugetV2Metadata = "gitlab_package_group_nuget_v2_metadata"
	toolNugetV2FindByID      = "gitlab_package_nuget_v2_find_by_id"
	toolNugetV2PackageList   = "gitlab_package_nuget_v2_package_list"
	toolNugetV2PackageGet    = "gitlab_package_nuget_v2_package_get"
	toolNugetSymbol          = "gitlab_package_nuget_symbol_file_download"
	toolGroupNugetSymbol     = "gitlab_package_group_nuget_symbol_file_download"
)

// packageDomain is the catalog domain the format actions join, the prefix of
// their canonical IDs.
const packageDomain = "package."

// The tails of the descriptions that point a caller at another tool.
const (
	seeAlsoMavenFile   = " See also: gitlab_package_maven_file_download."
	seeAlsoPackageList = " See also: gitlab_package_list."
)

// The canonical IDs of actions the hints and related actions name.
const (
	actionPackageList     = "package.list"
	actionPackageFileList = "package.file_list"
	actionFileDownload    = "package.file_download"
	actionConanPing       = packageDomain + nameConanPing
	actionNugetIndex      = packageDomain + nameNugetIndex
	actionNugetV2Find     = packageDomain + nameNugetV2FindByID
)

// ActionSpecs returns the canonical specs of the package format actions,
// projected into every surface by the action catalog (ADR-0004). Every
// action reads, so all of them are read-only; the two dependency proxy
// downloads need Premium.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		toolutil.NewReadActionSpec(nameMavenFile, toolutil.RouteAction(client, MavenFileDownload), options(nameMavenFile, toolMavenFile)),
		toolutil.NewReadActionSpec(nameGroupMavenFile, toolutil.RouteAction(client, GroupMavenFileDownload), options(nameGroupMavenFile, toolGroupMavenFile)),
		toolutil.NewReadActionSpec(nameInstanceMavenFile, toolutil.RouteAction(client, InstanceMavenFileDownload), options(nameInstanceMavenFile, toolInstanceMavenFile)),
		toolutil.NewReadActionSpec(namePypiFile, toolutil.RouteAction(client, PypiFileDownload), options(namePypiFile, toolPypiFile)),
		toolutil.NewReadActionSpec(nameGroupPypiFile, toolutil.RouteAction(client, GroupPypiFileDownload), options(nameGroupPypiFile, toolGroupPypiFile)),
		toolutil.NewReadActionSpec(nameNpmTarball, toolutil.RouteAction(client, NpmTarballDownload), options(nameNpmTarball, toolNpmTarball)),
		toolutil.NewReadActionSpec(nameComposerArchive, toolutil.RouteAction(client, ComposerArchiveDownload), options(nameComposerArchive, toolComposerArchive)),
		toolutil.NewReadActionSpec(nameCargoCrate, toolutil.RouteAction(client, CargoCrateDownload), options(nameCargoCrate, toolCargoCrate)),
		toolutil.NewReadActionSpec(nameGoModuleFile, toolutil.RouteAction(client, GoModuleFileDownload), options(nameGoModuleFile, toolGoModuleFile)),
		toolutil.NewReadActionSpec(nameGoModuleSource, toolutil.RouteAction(client, GoModuleSourceDownload), options(nameGoModuleSource, toolGoModuleSource)),
		toolutil.NewReadActionSpec(nameHelmChart, toolutil.RouteAction(client, HelmChartDownload), options(nameHelmChart, toolHelmChart)),
		toolutil.NewReadActionSpec(nameNugetPackage, toolutil.RouteAction(client, NugetPackageDownload), options(nameNugetPackage, toolNugetPackage)),
		toolutil.NewReadActionSpec(nameRpmFile, toolutil.RouteAction(client, RpmFileDownload), options(nameRpmFile, toolRpmFile)),
		toolutil.NewReadActionSpec(nameRubygem, toolutil.RouteAction(client, RubygemDownload), options(nameRubygem, toolRubygem)),
		toolutil.NewReadActionSpec(nameDebianFile, toolutil.RouteAction(client, DebianFileDownload), options(nameDebianFile, toolDebianFile)),
		toolutil.NewReadActionSpec(nameGroupDebianFile, toolutil.RouteAction(client, GroupDebianFileDownload), options(nameGroupDebianFile, toolGroupDebianFile)),
		toolutil.NewReadActionSpec(nameTerraformModule, toolutil.RouteAction(client, TerraformModuleDownload), options(nameTerraformModule, toolTerraformModule)),
		toolutil.NewReadActionSpec(nameTerraformVersion, toolutil.RouteAction(client, TerraformModuleVersionDownload), options(nameTerraformVersion, toolTerraformVersion)),
		toolutil.NewReadActionSpec(nameGroupTerraform, toolutil.RouteAction(client, GroupTerraformModuleDownload), options(nameGroupTerraform, toolGroupTerraform)),
		premium(toolutil.NewReadActionSpec(nameProxyMaven, toolutil.RouteAction(client, ProxyMavenDownload), options(nameProxyMaven, toolProxyMaven))),
		premium(toolutil.NewReadActionSpec(nameProxyNpm, toolutil.RouteAction(client, ProxyNpmDownload), options(nameProxyNpm, toolProxyNpm))),
		toolutil.NewReadActionSpec(nameConanRecipe, toolutil.RouteAction(client, ConanRecipeFileDownload), options(nameConanRecipe, toolConanRecipe)),
		toolutil.NewReadActionSpec(nameConanPackage, toolutil.RouteAction(client, ConanPackageFileDownload), options(nameConanPackage, toolConanPackage)),
		toolutil.NewReadActionSpec(nameInstanceConanRecipe, toolutil.RouteAction(client, InstanceConanRecipeFileDownload), options(nameInstanceConanRecipe, toolInstanceConanRecipe)),
		toolutil.NewReadActionSpec(nameInstanceConanPackage, toolutil.RouteAction(client, InstanceConanPackageFileDownload), options(nameInstanceConanPackage, toolInstanceConanPackage)),
		toolutil.NewReadActionSpec(nameConanV2Recipe, toolutil.RouteAction(client, ConanV2RecipeFileDownload), options(nameConanV2Recipe, toolConanV2Recipe)),
		toolutil.NewReadActionSpec(nameConanV2Package, toolutil.RouteAction(client, ConanV2PackageFileDownload), options(nameConanV2Package, toolConanV2Package)),
		toolutil.NewReadActionSpec(nameConanPing, toolutil.RouteAction(client, ConanPingProject), options(nameConanPing, toolConanPing)),
		toolutil.NewReadActionSpec(nameInstanceConanPing, toolutil.RouteAction(client, ConanPingInstance), options(nameInstanceConanPing, toolInstanceConanPing)),
		toolutil.NewReadActionSpec(nameNugetIndex, toolutil.RouteAction(client, NugetIndex), options(nameNugetIndex, toolNugetIndex)),
		toolutil.NewReadActionSpec(nameGroupNugetIndex, toolutil.RouteAction(client, GroupNugetIndex), options(nameGroupNugetIndex, toolGroupNugetIndex)),
		toolutil.NewReadActionSpec(nameNugetV2Index, toolutil.RouteAction(client, NugetV2Index), options(nameNugetV2Index, toolNugetV2Index)),
		toolutil.NewReadActionSpec(nameGroupNugetV2Index, toolutil.RouteAction(client, GroupNugetV2Index), options(nameGroupNugetV2Index, toolGroupNugetV2Index)),
		toolutil.NewReadActionSpec(nameNugetV2Metadata, toolutil.RouteAction(client, NugetV2Metadata), options(nameNugetV2Metadata, toolNugetV2Metadata)),
		toolutil.NewReadActionSpec(nameGroupNugetV2Metadata, toolutil.RouteAction(client, GroupNugetV2Metadata), options(nameGroupNugetV2Metadata, toolGroupNugetV2Metadata)),
		toolutil.NewReadActionSpec(nameNugetV2FindByID, toolutil.RouteAction(client, NugetV2FindByID), options(nameNugetV2FindByID, toolNugetV2FindByID)),
		toolutil.NewReadActionSpec(nameNugetV2PackageList, toolutil.RouteAction(client, NugetV2PackageList), options(nameNugetV2PackageList, toolNugetV2PackageList)),
		toolutil.NewReadActionSpec(nameNugetV2PackageGet, toolutil.RouteAction(client, NugetV2PackageGet), options(nameNugetV2PackageGet, toolNugetV2PackageGet)),
		toolutil.NewReadActionSpec(nameNugetSymbol, toolutil.RouteAction(client, NugetSymbolFileDownload), options(nameNugetSymbol, toolNugetSymbol)),
		toolutil.NewReadActionSpec(nameGroupNugetSymbol, toolutil.RouteAction(client, GroupNugetSymbolFileDownload), options(nameGroupNugetSymbol, toolGroupNugetSymbol)),
	}
}

// premium marks an action as Premium, so the central tier filter withholds
// it from a Free instance on every surface.
func premium(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.Edition = editionPremium
	return spec
}

// specMeta is the discovery metadata of one action.
type specMeta struct {
	usage       string
	aliases     []string
	related     []string
	description string
}

// options builds the spec options of one action from its metadata.
func options(name, tool string) toolutil.ActionSpecOptions {
	m := metadata[name]
	opts := toolutil.ActionSpecOptions{
		Aliases:        append([]string{tool}, m.aliases...),
		Tags:           []string{"package", "package_registry"},
		Usage:          m.usage,
		RelatedActions: m.related,
		OpenWorld:      true,
		OwnerPackage:   ownerPackage,
		IndividualTool: toolutil.IndividualToolSpec{Name: tool, Title: toolutil.TitleFromName(tool), Description: m.description},
	}
	if numericProjectActions[name] {
		opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride(fieldProjectID, map[string]any{"examples": []any{numericProjectExample}}),
		}
	}
	switch name {
	case nameConanRecipe, nameConanPackage, nameInstanceConanRecipe, nameInstanceConanPackage, nameConanV2Recipe, nameConanV2Package:
		opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("file_name", conanFileNames...)}
	}
	return opts
}

// numericProjectActions are the actions whose project_id GitLab takes by its
// numeric ID alone, the project NuGet routes, which numericProject holds a
// call to before anything is sent. project_id stays a string or an integer,
// as every project_id is, so their schema carries a number as its example:
// the path the type would otherwise suggest is refused.
var numericProjectActions = map[string]bool{
	nameNugetPackage: true, nameNugetIndex: true, nameNugetV2Index: true, nameNugetV2Metadata: true,
	nameNugetV2FindByID: true, nameNugetV2PackageList: true, nameNugetV2PackageGet: true, nameNugetSymbol: true,
}

// numericProjectExample is the numeric project ID those schemas offer as
// their example.
const numericProjectExample = 123

// The sentences the usages share.
const (
	bytesNote   = " Returns the bytes base64-encoded, up to the 32 MiB one response carries."
	basicNote   = " The route reads a personal access token through HTTP Basic alone, so an OAuth session is refused."
	ownerNote   = " The route reads a personal access token through HTTP Basic under its owner's username, which the action reads first, so an OAuth session is refused."
	numericNote = " GitLab's NuGet routes take the project by its numeric ID alone."
	publicNote  = " GitLab serves it with or without a token for a public project or group."
	downloadRet = "Returns: the file bytes base64-encoded in content_base64, its content type and decoded size_bytes."
	documentRet = "Returns: the document as GitLab wrote it in content, its content type and size."
)

// metadata is the discovery metadata of each action.
var metadata = map[string]specMeta{
	nameMavenFile: {
		usage:   "Download one file of a Maven package of a project by its Maven path (group ID with slashes, artifact ID, version) and file name, such as a jar, a pom or maven-metadata.xml." + bytesNote,
		aliases: []string{"download maven package file", "get maven jar", "fetch maven pom", "maven artifact download"},
		related: []string{nameRef(nameGroupMavenFile), nameRef(nameInstanceMavenFile), actionPackageList, actionFileDownload},
		description: "Download a Maven package file of a project. " + downloadRet +
			" See also: gitlab_package_group_maven_file_download, gitlab_package_file_download.",
	},
	nameGroupMavenFile: {
		usage:       "Download one file of a Maven package from a group's registry, which serves the packages of every project in it, by Maven path and file name." + bytesNote,
		aliases:     []string{"download group maven file", "group maven jar download", "maven file from group registry", "fetch group maven artifact"},
		related:     []string{nameRef(nameMavenFile), nameRef(nameInstanceMavenFile), "package.group_list"},
		description: "Download a Maven package file from a group's registry. " + downloadRet + seeAlsoMavenFile,
	},
	nameInstanceMavenFile: {
		usage:       "Download one file of a Maven package from the instance-level Maven endpoint, which finds the project by the package's Maven path." + bytesNote,
		aliases:     []string{"download instance maven file", "instance maven artifact", "maven file without project", "fetch maven file from instance"},
		related:     []string{nameRef(nameMavenFile), nameRef(nameGroupMavenFile)},
		description: "Download a Maven package file from the instance-level endpoint. " + downloadRet + seeAlsoMavenFile,
	},
	namePypiFile: {
		usage:       "Download one file of a PyPI package of a project by its SHA-256 digest and file name, as the project's simple index links it." + bytesNote,
		aliases:     []string{"download pypi package file", "get python wheel", "fetch pypi sdist", "pypi file download"},
		related:     []string{nameRef(nameGroupPypiFile), actionPackageFileList, actionFileDownload},
		description: "Download a PyPI package file of a project. " + downloadRet + " See also: gitlab_package_group_pypi_file_download, gitlab_package_file_download.",
	},
	nameGroupPypiFile: {
		usage:       "Download one file of a PyPI package from a group's index by its SHA-256 digest and file name." + bytesNote,
		aliases:     []string{"download group pypi file", "group python wheel", "pypi file from group index", "fetch group pypi package"},
		related:     []string{nameRef(namePypiFile), "package.group_list"},
		description: "Download a PyPI package file from a group's index. " + downloadRet + " See also: gitlab_package_pypi_file_download.",
	},
	nameNpmTarball: {
		usage:       "Download the tarball of an npm package version of a project, given the package name (scope included) and the tarball's file name. GitLab forwards a package it does not hold to the public npm registry while forwarding is on." + bytesNote,
		aliases:     []string{"download npm tarball", "get npm package tgz", "fetch npm package version", "npm package download"},
		related:     []string{nameRef(nameProxyNpm), actionPackageList, actionFileDownload},
		description: "Download an npm package's tarball from a project. " + downloadRet + " See also: gitlab_package_list, gitlab_package_file_download.",
	},
	nameComposerArchive: {
		usage:       "Download the zip archive of a Composer package version of a project, given the package name (vendor included) and the commit SHA of the version." + bytesNote,
		aliases:     []string{"download composer archive", "get composer package zip", "fetch php package archive", "composer dist download"},
		related:     []string{actionPackageList, actionFileDownload},
		description: "Download a Composer package's archive from a project. " + downloadRet + seeAlsoPackageList,
	},
	nameCargoCrate: {
		usage:       "Download one version of a crate from a project's Cargo registry. The route reads the token as a Bearer alone." + bytesNote,
		aliases:     []string{"download cargo crate", "get rust crate", "fetch crate version", "cargo package download"},
		related:     []string{actionPackageList, actionFileDownload},
		description: "Download a crate from a project's Cargo registry. " + downloadRet + seeAlsoPackageList,
	},
	nameGoModuleFile: {
		usage:       "Download the go.mod of a Go module version from a project's module proxy, given the module path and a version tag of the project." + bytesNote,
		aliases:     []string{"download go.mod", "go module mod file", "fetch go module definition", "go proxy mod download"},
		related:     []string{nameRef(nameGoModuleSource), actionPackageList},
		description: "Download a Go module version's go.mod from a project's proxy. " + downloadRet + " See also: gitlab_package_go_module_source_download.",
	},
	nameGoModuleSource: {
		usage:       "Download the source archive of a Go module version from a project's module proxy, given the module path and a version tag of the project." + bytesNote,
		aliases:     []string{"download go module zip", "go module source archive", "fetch go module source", "go proxy zip download"},
		related:     []string{nameRef(nameGoModuleFile), actionPackageList},
		description: "Download a Go module version's source archive from a project's proxy. " + downloadRet + " See also: gitlab_package_go_module_file_download.",
	},
	nameHelmChart: {
		usage:       "Download a Helm chart from a project's repository, given the channel and the chart's file name." + basicNote + bytesNote,
		aliases:     []string{"download helm chart", "get helm tgz", "fetch helm chart package", "helm chart download"},
		related:     []string{actionPackageList, actionFileDownload},
		description: "Download a Helm chart from a project's repository. " + downloadRet + seeAlsoPackageList,
	},
	nameNugetPackage: {
		usage:       "Download one file of a NuGet package version from a project's feed, such as its .nupkg." + numericNote + ownerNote + bytesNote,
		aliases:     []string{"download nuget package", "get nupkg", "fetch nuget package content", "nuget package download"},
		related:     []string{actionNugetIndex, actionNugetV2Find, actionFileDownload},
		description: "Download a NuGet package's content from a project's feed. " + downloadRet + " See also: gitlab_package_nuget_index, gitlab_package_file_download.",
	},
	nameRpmFile: {
		usage:       "Download an RPM package file from a project's repository by the package file ID package.file_list returns and its file name." + ownerNote + bytesNote,
		aliases:     []string{"download rpm package", "get rpm file", "fetch rpm from repository", "rpm package download"},
		related:     []string{actionPackageFileList, actionFileDownload},
		description: "Download an RPM package file from a project's repository. " + downloadRet + " See also: gitlab_package_file_list.",
	},
	nameRubygem: {
		usage:       "Download a gem from a project's RubyGems repository by its file name." + basicNote + bytesNote,
		aliases:     []string{"download ruby gem", "get gem file", "fetch rubygem", "gem package download"},
		related:     []string{actionPackageList, actionFileDownload},
		description: "Download a gem from a project's repository. " + downloadRet + seeAlsoPackageList,
	},
	nameDebianFile: {
		usage:       "Download a Debian package file from a project's pool, given the distribution, the pool letter, the package, its version and the file name. GitLab serves the pool only while the debian_packages feature flag is on." + ownerNote + bytesNote,
		aliases:     []string{"download debian package", "get deb file", "fetch debian pool file", "deb package download"},
		related:     []string{nameRef(nameGroupDebianFile), "package.debian_distribution_list"},
		description: "Download a Debian package file from a project's pool. " + downloadRet + " See also: gitlab_package_group_debian_file_download, gitlab_package_debian_distribution_list.",
	},
	nameGroupDebianFile: {
		usage:       "Download a Debian package file from a group's pool, given the distribution, the numeric ID of the project holding the package, the pool letter, the package, its version and the file name. GitLab serves it only while the debian_group_packages feature flag is on." + ownerNote + bytesNote,
		aliases:     []string{"download group debian package", "group deb file", "fetch group debian pool file", "group deb download"},
		related:     []string{nameRef(nameDebianFile), "package.group_debian_distribution_list"},
		description: "Download a Debian package file from a group's pool. " + downloadRet + " See also: gitlab_package_debian_file_download, gitlab_package_group_debian_distribution_list.",
	},
	nameTerraformModule: {
		usage:       "Download the latest version of a module from a project's Terraform module registry, or with terraform_get its download location as terraform init reads it." + ownerNote + bytesNote,
		aliases:     []string{"download terraform module", "latest terraform module archive", "fetch terraform module", "terraform registry download"},
		related:     []string{nameRef(nameTerraformVersion), actionPackageList},
		description: "Download a project's Terraform module, latest version. Returns: the archive base64-encoded in content_base64 with its size, or the location GitLab names with terraform_get. See also: gitlab_package_terraform_module_version_download.",
	},
	nameTerraformVersion: {
		usage:       "Download one version of a module from a project's Terraform module registry, or with terraform_get its download location." + ownerNote + bytesNote,
		aliases:     []string{"download terraform module version", "terraform module version archive", "fetch terraform module release", "terraform version download"},
		related:     []string{nameRef(nameTerraformModule), actionPackageList},
		description: "Download one version of a project's Terraform module. Returns: the archive base64-encoded in content_base64 with its size, or the location GitLab names with terraform_get. See also: gitlab_package_terraform_module_download.",
	},
	nameGroupTerraform: {
		usage: "Download one version of a module from the instance's Terraform module registry, which files the modules of every project under a top-level group in that group's namespace, as terraform init does: the action reads the archive's location, then sends the token GitLab minted for it, which it never returns." +
			" The location route reads a personal access token as a Bearer alone, so an OAuth session is refused." + bytesNote,
		aliases: []string{"download terraform module from namespace", "group terraform module archive", "terraform registry namespace download", "fetch module by namespace"},
		related: []string{nameRef(nameTerraformVersion), nameRef(nameTerraformModule), actionPackageList},
		description: "Download a module version from a top-level group's namespace of the Terraform module registry. " + downloadRet +
			" See also: gitlab_package_terraform_module_version_download.",
	},
	nameProxyMaven: {
		usage:       "Download a Maven package file through a project's dependency proxy for packages, which fetches it from the configured upstream and caches it in the project. Requires GitLab Premium." + bytesNote,
		aliases:     []string{"dependency proxy maven download", "proxy maven artifact", "fetch maven through proxy", "maven upstream via gitlab"},
		related:     []string{nameRef(nameMavenFile), nameRef(nameProxyNpm)},
		description: "Download a Maven file through a project's dependency proxy for packages (Premium). " + downloadRet + seeAlsoMavenFile,
	},
	nameProxyNpm: {
		usage:       "Download an npm tarball through a project's dependency proxy for packages, which fetches it from the configured upstream and caches it in the project. The route reads the token as a Bearer alone. Requires GitLab Premium." + bytesNote,
		aliases:     []string{"dependency proxy npm download", "proxy npm tarball", "fetch npm through proxy", "npm upstream via gitlab"},
		related:     []string{nameRef(nameNpmTarball), nameRef(nameProxyMaven)},
		description: "Download an npm tarball through a project's dependency proxy for packages (Premium). " + downloadRet + " See also: gitlab_package_npm_tarball_download.",
	},
	nameConanRecipe: {
		usage:       "Download a recipe file (conanfile.py, conanmanifest.txt, conan_export.tgz) from a project's Conan v1 remote, given the recipe reference." + basicNote + bytesNote,
		aliases:     []string{"download conan recipe file", "get conanfile", "fetch conan export", "conan v1 recipe download"},
		related:     []string{nameRef(nameConanPackage), nameRef(nameConanV2Recipe), actionConanPing},
		description: "Download a recipe file from a project's Conan v1 remote. " + downloadRet + " See also: gitlab_package_conan_package_file_download, gitlab_package_conan_v2_recipe_file_download.",
	},
	nameConanPackage: {
		usage:       "Download a package file (conaninfo.txt, conanmanifest.txt, conan_package.tgz) from a project's Conan v1 remote, given the recipe reference and the package reference." + basicNote + bytesNote,
		aliases:     []string{"download conan package file", "get conan binary package", "fetch conan package archive", "conan v1 package download"},
		related:     []string{nameRef(nameConanRecipe), nameRef(nameConanV2Package)},
		description: "Download a package file from a project's Conan v1 remote. " + downloadRet + " See also: gitlab_package_conan_recipe_file_download, gitlab_package_conan_v2_package_file_download.",
	},
	nameInstanceConanRecipe: {
		usage:       "Download a recipe file from the instance's Conan v1 remote, which finds the project by the recipe's user (its full path with + in place of /)." + basicNote + bytesNote,
		aliases:     []string{"download instance conan recipe", "instance conanfile", "conan recipe from instance remote", "fetch instance conan export"},
		related:     []string{nameRef(nameConanRecipe), nameRef(nameInstanceConanPackage), packageDomain + nameInstanceConanPing},
		description: "Download a recipe file from the instance's Conan v1 remote. " + downloadRet + " See also: gitlab_package_conan_recipe_file_download.",
	},
	nameInstanceConanPackage: {
		usage:       "Download a package file from the instance's Conan v1 remote, given the recipe reference and the package reference." + basicNote + bytesNote,
		aliases:     []string{"download instance conan package", "instance conan binary", "conan package from instance remote", "fetch instance conan package"},
		related:     []string{nameRef(nameConanPackage), nameRef(nameInstanceConanRecipe)},
		description: "Download a package file from the instance's Conan v1 remote. " + downloadRet + " See also: gitlab_package_conan_package_file_download.",
	},
	nameConanV2Recipe: {
		usage:       "Download a recipe file of a recipe revision from a project's Conan v2 remote." + basicNote + bytesNote,
		aliases:     []string{"download conan v2 recipe file", "conan 2 conanfile", "fetch conan recipe revision file", "conan v2 export download"},
		related:     []string{nameRef(nameConanV2Package), nameRef(nameConanRecipe)},
		description: "Download a recipe file from a project's Conan v2 remote. " + downloadRet + " See also: gitlab_package_conan_v2_package_file_download.",
	},
	nameConanV2Package: {
		usage:       "Download a package file of a package revision from a project's Conan v2 remote." + basicNote + bytesNote,
		aliases:     []string{"download conan v2 package file", "conan 2 binary package", "fetch conan package revision file", "conan v2 package download"},
		related:     []string{nameRef(nameConanV2Recipe), nameRef(nameConanPackage)},
		description: "Download a package file from a project's Conan v2 remote. " + downloadRet + " See also: gitlab_package_conan_v2_recipe_file_download.",
	},
	nameConanPing: {
		usage:       "Check that a project's Conan remote answers, as conan remote add does, and read the capabilities it announces." + publicNote,
		aliases:     []string{"conan ping", "check conan remote", "is conan registry available", "conan remote capabilities"},
		related:     []string{packageDomain + nameInstanceConanPing, nameRef(nameConanRecipe)},
		description: "Check a project's Conan remote. Returns: whether it answered and the capabilities header it sent. See also: gitlab_package_instance_conan_ping.",
	},
	nameInstanceConanPing: {
		usage:       "Check that the instance's Conan remote answers and read the capabilities it announces." + publicNote,
		aliases:     []string{"instance conan ping", "check instance conan remote", "conan registry health", "instance conan capabilities"},
		related:     []string{actionConanPing, nameRef(nameInstanceConanRecipe)},
		description: "Check the instance's Conan remote. Returns: whether it answered and the capabilities header it sent. See also: gitlab_package_conan_ping.",
	},
	nameNugetIndex: {
		usage:       "Read the NuGet V3 service index of a project's feed, the JSON document a NuGet client reads to find the feed's resources." + numericNote + publicNote,
		aliases:     []string{"nuget service index", "nuget v3 index", "nuget feed index json", "project nuget source url"},
		related:     []string{nameRef(nameGroupNugetIndex), nameRef(nameNugetV2Index), nameRef(nameNugetPackage)},
		description: "Read the NuGet V3 service index of a project. " + documentRet + " See also: gitlab_package_group_nuget_index, gitlab_package_nuget_v2_index.",
	},
	nameGroupNugetIndex: {
		usage:       "Read the NuGet V3 service index of a group's feed, which serves the packages of every project in it." + publicNote,
		aliases:     []string{"group nuget service index", "group nuget v3 index", "group nuget feed json", "group nuget source url"},
		related:     []string{actionNugetIndex, nameRef(nameGroupNugetV2Index)},
		description: "Read the NuGet V3 service index of a group. " + documentRet + " See also: gitlab_package_nuget_index.",
	},
	nameNugetV2Index: {
		usage:       "Read the NuGet V2 service index of a project's feed, the XML document a NuGet V2 client starts from." + numericNote + publicNote,
		aliases:     []string{"nuget v2 service index", "nuget v2 feed xml", "project nuget v2 root", "nuget odata service document"},
		related:     []string{nameRef(nameNugetV2Metadata), nameRef(nameNugetV2FindByID), actionNugetIndex},
		description: "Read the NuGet V2 service index of a project. " + documentRet + " See also: gitlab_package_nuget_v2_metadata, gitlab_package_nuget_index.",
	},
	nameGroupNugetV2Index: {
		usage:       "Read the NuGet V2 service index of a group's feed." + publicNote,
		aliases:     []string{"group nuget v2 service index", "group nuget v2 feed xml", "group nuget v2 root", "group nuget odata service document"},
		related:     []string{nameRef(nameNugetV2Index), nameRef(nameGroupNugetV2Metadata)},
		description: "Read the NuGet V2 service index of a group. " + documentRet + " See also: gitlab_package_nuget_v2_index.",
	},
	nameNugetV2Metadata: {
		usage:       "Read the OData $metadata document of a project's NuGet V2 feed, which describes the package entity the feed serves." + numericNote + publicNote,
		aliases:     []string{"nuget v2 metadata", "nuget odata metadata", "nuget v2 $metadata", "nuget feed schema"},
		related:     []string{nameRef(nameNugetV2Index), nameRef(nameGroupNugetV2Metadata)},
		description: "Read the NuGet V2 $metadata document of a project. " + documentRet + " See also: gitlab_package_nuget_v2_index.",
	},
	nameGroupNugetV2Metadata: {
		usage:       "Read the OData $metadata document of a group's NuGet V2 feed." + publicNote,
		aliases:     []string{"group nuget v2 metadata", "group nuget odata metadata", "group nuget v2 $metadata", "group nuget feed schema"},
		related:     []string{nameRef(nameNugetV2Metadata), nameRef(nameGroupNugetV2Index)},
		description: "Read the NuGet V2 $metadata document of a group. " + documentRet + " See also: gitlab_package_nuget_v2_metadata.",
	},
	nameNugetV2FindByID: {
		usage:       "Read every version of a package of a project's NuGet V2 feed, given its package ID, as the OData feed FindPackagesById() answers." + numericNote + publicNote,
		aliases:     []string{"nuget find packages by id", "nuget v2 package versions", "list nuget versions odata", "nuget findpackagesbyid"},
		related:     []string{nameRef(nameNugetV2PackageList), nameRef(nameNugetV2PackageGet), nameRef(nameNugetPackage)},
		description: "Read every version of a NuGet package from a project's V2 feed. " + documentRet + " See also: gitlab_package_nuget_v2_package_get, gitlab_package_nuget_package_download.",
	},
	nameNugetV2PackageList: {
		usage:       "Enumerate the versions of a package of a project's NuGet V2 feed through the Packages() OData query, filtered by its package ID." + numericNote + publicNote,
		aliases:     []string{"nuget v2 packages query", "nuget odata packages filter", "enumerate nuget package versions", "nuget packages() feed"},
		related:     []string{actionNugetV2Find, nameRef(nameNugetV2PackageGet)},
		description: "Enumerate a NuGet package's versions from a project's V2 feed. " + documentRet + " See also: gitlab_package_nuget_v2_find_by_id.",
	},
	nameNugetV2PackageGet: {
		usage:       "Read one version of a package of a project's NuGet V2 feed as an OData entry, given its package ID and version." + numericNote + publicNote,
		aliases:     []string{"nuget v2 package metadata", "nuget package version entry", "get nuget package odata", "nuget packages(id,version)"},
		related:     []string{actionNugetV2Find, nameRef(nameNugetPackage)},
		description: "Read one NuGet package version from a project's V2 feed. " + documentRet + " See also: gitlab_package_nuget_v2_find_by_id, gitlab_package_nuget_package_download.",
	},
	nameNugetSymbol: {
		usage:       "Download a symbol file (.pdb) from a project's NuGet symbol server, given the file name, the signature and the SHA-256 checksum a debugger asks for it with. GitLab answers 403 while the symbol server is off." + numericNote + publicNote + bytesNote,
		aliases:     []string{"download nuget symbol file", "get pdb from nuget", "nuget symbol server download", "fetch debugging symbols"},
		related:     []string{nameRef(nameGroupNugetSymbol), nameRef(nameNugetPackage)},
		description: "Download a symbol file from a project's NuGet symbol server. " + downloadRet + " See also: gitlab_package_group_nuget_symbol_file_download.",
	},
	nameGroupNugetSymbol: {
		usage:       "Download a symbol file (.pdb) from a group's NuGet symbol server, given the file name, the signature and the SHA-256 checksum. GitLab answers 403 while the symbol server is off." + publicNote + bytesNote,
		aliases:     []string{"download group nuget symbol file", "group pdb download", "group nuget symbol server", "fetch group debugging symbols"},
		related:     []string{nameRef(nameNugetSymbol)},
		description: "Download a symbol file from a group's NuGet symbol server. " + downloadRet + " See also: gitlab_package_nuget_symbol_file_download.",
	},
}

// nameRef is the canonical ID of one of this package's actions.
func nameRef(name string) string {
	return packageDomain + name
}
