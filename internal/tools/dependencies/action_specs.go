// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dependencies

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs this package names as siblings. The vulnerability list
// is its own catalog group and so its domain is "vulnerability": the
// "security.vulnerability_list" that stood here named a domain the catalog
// does not have, and a model following it was answered "unknown action".
const (
	actionPipelineGet       = "pipeline.get"
	actionVulnerabilityList = "vulnerability.list"
	actionPackageList       = "package.list"
)

// What the export actions tell a caller about the GitLab releases the server
// serves, from 17.9 to the release the live record holds, written once so
// that the usage, the individual description, the hints and the schema text
// of every export action state the same facts. From GitLab's own routes:
//
//   - 17.9 answers GET /dependency_list_exports/:id with 202 and no export
//     until the export has finished, and a failed export never finishes, so
//     neither the status nor the failure can be seen there. 17.10 presents the
//     export whatever its state, with its status, and answers a failed one
//     with 200.
//   - A project's export_type reaches the creation service on every one of
//     them: 17.9 passes it through undeclared and 17.10 declares
//     dependency_list and csv. cyclonedx_1_6_json is declared from 17.11, and
//     17.9 and 17.10 refuse it.
//   - A group's export_type is overwritten with json_array by 17.9 and
//     declared as json_array or csv from 17.10.
//   - send_email is declared on both routes from 17.9.
const (
	exportPollGuidance = "poll dependency.export_get until has_finished is true, and stop and report the failure if its status is failed. " +
		"On GitLab 17.9 the read answers an unfinished export without its status and a failed export never finishes, " +
		"so bound the poll there and report the outcome as unknown once the bound passes."
	// exportCreationGuidance is the sentence the usage and the description of
	// both export creations end their summary with, written once.
	exportCreationGuidance    = " Creation is async: " + exportPollGuidance
	projectExportTypeGuidance = "export_type cyclonedx_1_6_json needs GitLab 17.11, and from 19.7 separate_component_group_and_name writes its component groups as a field of their own."
	groupExportTypeGuidance   = "export_type csv needs GitLab 17.10, and 17.9 exports a JSON array whatever export_type says."
)

// ActionSpecs returns canonical specs for dependency list and export actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		dependencyReadSpec("list", toolutil.RouteAction(client, ListDeps), "gitlab_list_project_dependencies"),
		dependencyCreateSpec("export_create", toolutil.RouteAction(client, CreateExport), "gitlab_create_dependency_list_export"),
		dependencyCreateSpec("project_export_create", toolutil.RouteAction(client, CreateProjectExport), "gitlab_dependency_project_export_create"),
		dependencyCreateSpec("group_export_create", toolutil.RouteAction(client, CreateGroupExport), "gitlab_dependency_group_export_create"),
		dependencyReadSpec("export_get", toolutil.RouteAction(client, GetExport), "gitlab_get_dependency_list_export"),
		dependencyReadSpec("export_download", toolutil.RouteAction(client, DownloadExport), "gitlab_download_dependency_list_export"),
	}
}

func dependencyReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, dependencyOptions(name, individualTool))
}

func dependencyCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, dependencyOptions(name, individualTool))
}

func dependencyOptions(actionName, individualTool string) toolutil.ActionSpecOptions {
	guidance := map[string]toolutil.ParameterGuidance{}
	aliases := []string{}
	usage := ""
	description := ""
	var overrides []toolutil.InputSchemaOverride
	switch actionName {
	case "list":
		aliases = []string{"list project dependencies", "dependency list", "dependencies inventory"}
		usage = "List project dependency inventory."
		guidance["project_id"] = toolutil.ParameterGuidance{
			SemanticRole:   "scope_project",
			ValueSource:    "Project ID or path containing dependencies.",
			ExampleBinding: `params.project_id:"group/project"`,
		}
		// The values GET /projects/:id/dependencies declares for
		// package_manager, Sbom::DependenciesFinder::FILTER_PACKAGE_MANAGERS_VALUES
		// (ee/lib/api/dependencies.rb:38 at v19.6.1-ee, issue 1670).
		overrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("package_manager",
				"apk", "bun", "bundler", "cargo", "composer", "conan", "conda", "go", "gradle", "maven",
				"npm", "nuget", "pip", "pipenv", "pnpm", "poetry", "pub", "sbt", "setuptools", "yarn"),
		}
	case "export_create":
		aliases = []string{"create dependency export", "sbom export create", "dependency export create"}
		usage = "Create a dependency list export from a pipeline. Set send_email to have GitLab email the caller when it completes."
		guidance["pipeline_id"] = toolutil.ParameterGuidance{
			SemanticRole:   "pipeline_id",
			ValueSource:    "Pipeline numeric ID to export dependencies from.",
			ExampleBinding: "params.pipeline_id:100",
		}
		overrides = []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("export_type", "sbom")}
	case "project_export_create":
		aliases = []string{"export project dependency list", "project sbom export", "project dependencies csv export"}
		usage = "Export a project's dependency list as a JSON object, CSV or CycloneDX 1.6 SBOM. " + projectExportTypeGuidance + exportCreationGuidance
		description = "Export a project's dependency list as a JSON object, CSV or CycloneDX 1.6 SBOM (Ultimate). " + projectExportTypeGuidance + exportCreationGuidance + " Returns: the export's ID, status, type and download URL. See also: gitlab_get_dependency_list_export, gitlab_download_dependency_list_export."
		guidance["project_id"] = toolutil.ParameterGuidance{
			SemanticRole:   "scope_project",
			ValueSource:    "Project ID or path whose dependency list to export.",
			ExampleBinding: `params.project_id:"group/project"`,
		}
		overrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("export_type", "dependency_list", "csv", "cyclonedx_1_6_json"),
		}
	case "group_export_create":
		aliases = []string{"export group dependency list", "group dependencies export", "group dependencies csv export"}
		usage = "Export a group's dependency list, across its projects and subgroups, as a JSON array or CSV. " + groupExportTypeGuidance + exportCreationGuidance
		description = "Export a group's dependency list, across its projects and subgroups, as a JSON array or CSV (Ultimate). " + groupExportTypeGuidance + exportCreationGuidance + " Returns: the export's ID, status, type and download URL. See also: gitlab_get_dependency_list_export, gitlab_download_dependency_list_export."
		guidance["group_id"] = toolutil.ParameterGuidance{
			SemanticRole:   "scope_group",
			ValueSource:    "Group ID or path whose dependency list to export.",
			ExampleBinding: `params.group_id:"my-group"`,
		}
		overrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("export_type", "json_array", "csv"),
		}
	case "export_get", "export_download":
		if actionName == "export_get" {
			aliases = []string{"get dependency export", "dependency export status", "sbom export status"}
			usage = "Get a dependency list export's status (created, running, finished or failed), has_finished, its type and its expiry. Before fetching the content, " + exportPollGuidance
			description = "Get a dependency list export's status (created, running, finished or failed), has_finished, its type and its expiry. Before fetching the content, " + exportPollGuidance + " Returns: the export's ID, status, has_finished, type and download URL. See also: gitlab_create_dependency_list_export, gitlab_download_dependency_list_export."
		} else {
			aliases = []string{"download dependency export", "download sbom export", "dependency export download"}
			usage = "Download generated dependency list export content whole, in the format the export was created in: a CycloneDX SBOM, a JSON object or array, or CSV. An export over 32 MiB is refused with the GitLab route to fetch it directly, never cut short."
			description = "Download a finished dependency list export whole, in the format it was created in: a CycloneDX SBOM, a JSON object or array, or CSV. Returns: the export's content. One over 32 MiB is refused with the GitLab route to fetch it directly. See also: gitlab_get_dependency_list_export, gitlab_create_dependency_list_export, gitlab_dependency_project_export_create."
		}
		guidance["export_id"] = toolutil.ParameterGuidance{
			SemanticRole:   "dependency_export_id",
			ValueSource:    "Export numeric ID returned by create/get export operations.",
			ExampleBinding: "params.export_id:1",
		}
	}

	return toolutil.ActionSpecOptions{
		Aliases:              aliases,
		Tags:                 []string{"dependency", "sbom"},
		Usage:                usage,
		RelatedActions:       []string{actionPipelineGet, actionVulnerabilityList, actionPackageList},
		ParameterGuidance:    guidance,
		InputSchemaOverrides: overrides,
		OpenWorld:            true,
		Edition:              "premium",
		OwnerPackage:         "dependencies",
		IndividualTool: toolutil.IndividualToolSpec{
			Name:        individualTool,
			Title:       toolutil.TitleFromName(individualTool),
			Description: description,
		},
	}
}
