// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// packageformats_test.go covers the routes each package manager's registry
// serves through the server: the format downloads, the NuGet feed's
// documents and the Conan ping.
//
// The fixtures publish generic packages alone, which no format download
// serves, so a download is driven at a package the project does not hold and
// held to GitLab's refusal: the request reaches the registry route, with the
// authentication that route reads, and the registry answers it. What a feed
// or a remote answers for any project (the NuGet service indexes and
// $metadata, the Conan ping, the Terraform download location) is held to the
// answer itself.

package common

import (
	"bytes"
	"encoding/base64"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/packageformats"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The registry routes of each package format.
const (
	actionMavenFileDownload           harness.ActionID = "package.maven_file_download"
	actionGroupMavenFileDownload      harness.ActionID = "package.group_maven_file_download"
	actionInstanceMavenFileDownload   harness.ActionID = "package.instance_maven_file_download"
	actionPypiFileDownload            harness.ActionID = "package.pypi_file_download"
	actionGroupPypiFileDownload       harness.ActionID = "package.group_pypi_file_download"
	actionNpmTarballDownload          harness.ActionID = "package.npm_tarball_download"
	actionComposerArchiveDownload     harness.ActionID = "package.composer_archive_download"
	actionCargoCrateDownload          harness.ActionID = "package.cargo_crate_download"
	actionGoModuleFileDownload        harness.ActionID = "package.go_module_file_download"
	actionGoModuleSourceDownload      harness.ActionID = "package.go_module_source_download"
	actionHelmChartDownload           harness.ActionID = "package.helm_chart_download"
	actionNugetPackageDownload        harness.ActionID = "package.nuget_package_download"
	actionRpmFileDownload             harness.ActionID = "package.rpm_file_download"
	actionRubygemDownload             harness.ActionID = "package.rubygem_download"
	actionDebianFileDownload          harness.ActionID = "package.debian_file_download"
	actionGroupDebianFileDownload     harness.ActionID = "package.group_debian_file_download"
	actionTerraformModuleDownload     harness.ActionID = "package.terraform_module_download"
	actionTerraformVersionDownload    harness.ActionID = "package.terraform_module_version_download"
	actionGroupTerraformDownload      harness.ActionID = "package.group_terraform_module_download"
	actionConanRecipeFileDownload     harness.ActionID = "package.conan_recipe_file_download"
	actionConanPackageFileDownload    harness.ActionID = "package.conan_package_file_download"
	actionInstanceConanRecipeDownload harness.ActionID = "package.instance_conan_recipe_file_download"
	actionInstanceConanPackageDownld  harness.ActionID = "package.instance_conan_package_file_download"
	actionConanV2RecipeFileDownload   harness.ActionID = "package.conan_v2_recipe_file_download"
	actionConanV2PackageFileDownload  harness.ActionID = "package.conan_v2_package_file_download"
	actionConanPing                   harness.ActionID = "package.conan_ping"
	actionInstanceConanPing           harness.ActionID = "package.instance_conan_ping"
	actionNugetIndex                  harness.ActionID = "package.nuget_index"
	actionGroupNugetIndex             harness.ActionID = "package.group_nuget_index"
	actionNugetV2Index                harness.ActionID = "package.nuget_v2_index"
	actionGroupNugetV2Index           harness.ActionID = "package.group_nuget_v2_index"
	actionNugetV2Metadata             harness.ActionID = "package.nuget_v2_metadata"
	actionGroupNugetV2Metadata        harness.ActionID = "package.group_nuget_v2_metadata"
	actionNugetV2FindByID             harness.ActionID = "package.nuget_v2_find_by_id"
	actionNugetV2PackageList          harness.ActionID = "package.nuget_v2_package_list"
	actionNugetV2PackageGet           harness.ActionID = "package.nuget_v2_package_get"
	actionNugetSymbolFileDownload     harness.ActionID = "package.nuget_symbol_file_download"
	actionGroupNugetSymbolDownload    harness.ActionID = "package.group_nuget_symbol_file_download"
)

// absentPackage is the name every download asks for, which no fixture
// publishes and no public registry a forwarding route reaches holds.
const absentPackage = "e2e-absent-package-0a1b2c"

// formatFixture is a group and a project inside it, the containers the
// project-, group- and instance-level routes are asked about.
type formatFixture struct {
	group   fixture.Group
	project fixture.Project
}

// conanReference is a recipe reference no remote holds.
func conanReference() map[string]any {
	return map[string]any{"package_name": absentPackage, "package_version": "1.0.0", "package_username": "_", "package_channel": "_"}
}

// TestPackageFormats_DownloadsOfAnAbsentPackage_AreRefusedByTheRegistry asks
// every format download, on every surface, for a package the project does
// not hold, and holds each to a refusal: the request reached the registry
// route and the registry answered it.
func TestPackageFormats_DownloadsOfAnAbsentPackage_AreRefusedByTheRegistry(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) formatFixture {
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("pkgformats"))
		return formatFixture{group: group, project: fixture.NewProject(e, fixture.InGroup(group), fixture.WithNamePrefix("pkgformats"))}
	}, func(e *harness.Env, surface harness.Surface, f formatFixture) {
		s := e.On(surface)
		project := map[string]any{"project_id": f.project.IDParam()}
		numeric := map[string]any{"project_id": strconv.FormatInt(f.project.ID, 10)}
		group := map[string]any{"group_id": f.group.IDParam()}
		maven := map[string]any{"path": "org/e2e/" + absentPackage + "/1.0.0", "file_name": absentPackage + "-1.0.0.jar"}
		pypi := map[string]any{"sha256": strings.Repeat("0", 64), "file_identifier": absentPackage + "-1.0.0.tar.gz"}
		pool := map[string]any{"distribution": "e2e", "letter": "e", "package_name": absentPackage, "package_version": "1.0-1", "file_name": absentPackage + "_1.0-1_all.deb"}
		conanPackage := map[string]any{"conan_package_reference": strings.Repeat("0", 40)}
		module := map[string]any{"module_name": absentPackage, "module_system": "local"}

		for _, call := range []struct {
			id     harness.ActionID
			params map[string]any
		}{
			{actionMavenFileDownload, withParams(project, maven)},
			{actionGroupMavenFileDownload, withParams(group, maven)},
			{actionInstanceMavenFileDownload, maven},
			{actionPypiFileDownload, withParams(project, pypi)},
			{actionGroupPypiFileDownload, withParams(group, pypi)},
			{actionNpmTarballDownload, withParams(project, map[string]any{"package_name": absentPackage, "file_name": absentPackage + "-1.0.0.tgz"})},
			{actionComposerArchiveDownload, withParams(project, map[string]any{"package_name": "e2e/" + absentPackage, "sha": strings.Repeat("0", 40)})},
			{actionCargoCrateDownload, withParams(project, map[string]any{"package_name": absentPackage, "package_version": "1.0.0"})},
			{actionGoModuleFileDownload, withParams(project, map[string]any{"module_name": "example.com/e2e/" + absentPackage, "module_version": "v1.0.0"})},
			{actionGoModuleSourceDownload, withParams(project, map[string]any{"module_name": "example.com/e2e/" + absentPackage, "module_version": "v1.0.0"})},
			{actionHelmChartDownload, withParams(project, map[string]any{"channel": "stable", "file_name": absentPackage + "-0.1.0"})},
			{actionNugetPackageDownload, withParams(numeric, map[string]any{"package_name": absentPackage, "package_version": "1.0.0", "package_filename": absentPackage + ".1.0.0.nupkg"})},
			{actionRpmFileDownload, withParams(project, map[string]any{"package_file_id": int64(2147483000), "file_name": absentPackage + "-1.0-1.noarch.rpm"})},
			{actionRubygemDownload, withParams(project, map[string]any{"file_name": absentPackage + "-1.0.0.gem"})},
			{actionDebianFileDownload, withParams(project, pool)},
			{actionGroupDebianFileDownload, withParams(withParams(group, pool), map[string]any{"project_id": f.project.ID})},
			{actionTerraformModuleDownload, withParams(project, module)},
			{actionTerraformVersionDownload, withParams(withParams(project, module), map[string]any{"module_version": "1.0.0"})},
			{actionConanRecipeFileDownload, withParams(withParams(project, conanReference()), map[string]any{"file_name": "conanfile.py"})},
			{actionConanPackageFileDownload, withParams(withParams(withParams(project, conanReference()), conanPackage), map[string]any{"file_name": "conan_package.tgz"})},
			{actionInstanceConanRecipeDownload, withParams(conanReference(), map[string]any{"file_name": "conanfile.py"})},
			{actionInstanceConanPackageDownld, withParams(withParams(conanReference(), conanPackage), map[string]any{"file_name": "conan_package.tgz"})},
			{actionConanV2RecipeFileDownload, withParams(withParams(project, conanReference()), map[string]any{"recipe_revision": strings.Repeat("0", 32), "file_name": "conanfile.py"})},
			{actionConanV2PackageFileDownload, withParams(withParams(withParams(project, conanReference()), conanPackage), map[string]any{
				"recipe_revision": strings.Repeat("0", 32), "package_revision": strings.Repeat("0", 32), "file_name": "conan_package.tgz",
			})},
			{actionNugetSymbolFileDownload, withParams(numeric, map[string]any{"file_name": absentPackage + ".pdb", "signature": strings.Repeat("0", 40), "checksum": strings.Repeat("0", 64)})},
			{actionGroupNugetSymbolDownload, withParams(group, map[string]any{"file_name": absentPackage + ".pdb", "signature": strings.Repeat("0", 40), "checksum": strings.Repeat("0", 64)})},
		} {
			e.Run(string(call.id), func(e *harness.Env) {
				_, err := harness.Try[packageformats.DownloadOutput](s.In(e), call.id, call.params)
				switch {
				case err == nil:
					e.T.Errorf("%s answered a file for a package the project does not hold", call.id)
				case !harness.RefusedByGitLab(err):
					e.T.Errorf("%s did not reach the registry: %s", call.id, firstLine(err.Error()))
				default:
					e.T.Logf("%s refused the absent package: %s", call.id, firstLine(err.Error()))
				}
			})
		}
	})
}

// TestPackageFormats_FeedsAndRemotes_AnswerForAnyProject reads, on every
// surface, what a feed or a remote answers for any project and group: the
// NuGet service indexes and $metadata documents, the V2 lookups of a
// package the feed does not hold, the Conan pings, and the location a
// Terraform module download names.
func TestPackageFormats_FeedsAndRemotes_AnswerForAnyProject(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) formatFixture {
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("pkgfeeds"))
		return formatFixture{group: group, project: fixture.NewProject(e, fixture.InGroup(group), fixture.WithNamePrefix("pkgfeeds"))}
	}, func(e *harness.Env, surface harness.Surface, f formatFixture) {
		s := e.On(surface)
		numeric := map[string]any{"project_id": strconv.FormatInt(f.project.ID, 10)}
		group := map[string]any{"group_id": f.group.IDParam()}

		for _, call := range []struct {
			id     harness.ActionID
			params map[string]any
			want   string
		}{
			{actionNugetIndex, numeric, "resources"},
			{actionGroupNugetIndex, group, "resources"},
			{actionNugetV2Index, numeric, "service"},
			{actionGroupNugetV2Index, group, "service"},
			{actionNugetV2Metadata, numeric, "Edmx"},
			{actionGroupNugetV2Metadata, group, "Edmx"},
		} {
			e.Run(string(call.id), func(e *harness.Env) {
				doc := harness.Do[packageformats.DocumentOutput](s.In(e), call.id, call.params)
				if !strings.Contains(doc.Content, call.want) {
					e.T.Errorf("%s answered %q, want a document holding %q", call.id, firstLine(doc.Content), call.want)
				}
			})
		}

		for _, id := range []harness.ActionID{actionNugetV2FindByID, actionNugetV2PackageList} {
			doc, err := harness.Try[packageformats.DocumentOutput](s, id, withParams(numeric, map[string]any{"package_name": absentPackage}))
			e.T.Logf("%s for an absent package answered %d bytes (%v)", id, doc.SizeBytes, err)
		}
		// GitLab builds the V2 entry from the name and version the route names
		// (Packages::Nuget::OdataPackageEntryService) without looking the
		// package up, so a package the feed does not hold is answered an entry
		// all the same, naming that version and the download it would have.
		entry := harness.Do[packageformats.DocumentOutput](s, actionNugetV2PackageGet, withParams(numeric, map[string]any{"package_name": absentPackage, "package_version": "1.0.0"}))
		for _, want := range []string{"<entry", absentPackage, "<d:Version>1.0.0</d:Version>"} {
			e.Run("the entry holds "+want, func(e *harness.Env) {
				if !strings.Contains(entry.Content, want) {
					e.T.Errorf("%s answered %q, want an OData entry holding %q", actionNugetV2PackageGet, firstLine(entry.Content), want)
				}
			})
		}

		for _, call := range []struct {
			id     harness.ActionID
			params map[string]any
		}{
			{actionConanPing, map[string]any{"project_id": f.project.IDParam()}},
			{actionInstanceConanPing, map[string]any{}},
		} {
			e.Run(string(call.id), func(e *harness.Env) {
				if ping := harness.Do[packageformats.PingOutput](s.In(e), call.id, call.params); !ping.Available {
					e.T.Errorf("%s answered %+v, want the remote available", call.id, ping)
				}
			})
		}

		location := harness.Do[packageformats.DownloadOutput](s, actionTerraformModuleDownload, map[string]any{
			"project_id": f.project.IDParam(), "module_name": absentPackage, "module_system": "local", "terraform_get": true,
		})
		if !strings.Contains(location.Location, "archive=tgz") {
			e.T.Errorf("terraform_module_download with terraform_get answered %+v, want the X-Terraform-Get location", location)
		}
	})
}

// TestPackageFormats_NamespaceModule_DownloadsThePublishedArchive publishes
// a Terraform module in a project of a top-level group and downloads it, on
// every surface, from the group's namespace of the instance's module
// registry, through the location route and the archive route it names: the
// bytes are the archive published, and an absent version is refused at the
// location route.
func TestPackageFormats_NamespaceModule_DownloadsThePublishedArchive(t *testing.T) {
	e := harness.New(t)

	type moduleFixture struct {
		group  fixture.Group
		module fixture.TerraformModule
	}
	harness.SurfacesWith(e, func(e *harness.Env) moduleFixture {
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("tfmodule"))
		project := fixture.NewProject(e, fixture.InGroup(group), fixture.WithNamePrefix("tfmodule"))
		return moduleFixture{group: group, module: fixture.NewTerraformModule(e, project)}
	}, func(e *harness.Env, surface harness.Surface, f moduleFixture) {
		s := e.On(surface)
		params := map[string]any{
			"module_namespace": f.group.Path, "module_name": f.module.Name,
			"module_system": f.module.System, "module_version": f.module.Version,
		}
		out := harness.Do[packageformats.DownloadOutput](s, actionGroupTerraformDownload, params)
		archive, err := base64.StdEncoding.DecodeString(out.ContentBase64)
		if err != nil || !bytes.Equal(archive, f.module.Archive) || out.Location != "" {
			e.T.Errorf("%s answered %d bytes (location %q, %v), want the %d bytes published and no location",
				actionGroupTerraformDownload, out.SizeBytes, out.Location, err, len(f.module.Archive))
		}

		_, err = harness.Try[packageformats.DownloadOutput](s, actionGroupTerraformDownload,
			withParams(params, map[string]any{"module_version": "9.9.9"}))
		if err == nil || !harness.RefusedByGitLab(err) {
			e.T.Errorf("%s of an absent version answered %v, want GitLab's refusal", actionGroupTerraformDownload, err)
		}
	})
}
