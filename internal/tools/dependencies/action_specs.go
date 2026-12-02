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
		overrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("package_manager",
				"bundler", "composer", "conan", "go", "gradle", "maven", "npm",
				"nuget", "pip", "pipenv", "pnpm", "yarn", "sbt", "setuptools"),
		}
	case "export_create":
		aliases = []string{"create dependency export", "sbom export create", "dependency export create"}
		usage = "Create a dependency list export from a pipeline."
		guidance["pipeline_id"] = toolutil.ParameterGuidance{
			SemanticRole:   "pipeline_id",
			ValueSource:    "Pipeline numeric ID to export dependencies from.",
			ExampleBinding: "params.pipeline_id:100",
		}
	case "project_export_create":
		aliases = []string{"export project dependency list", "project sbom export", "project dependencies csv export"}
		usage = "Export a project's dependency list as a JSON object, CSV or CycloneDX 1.6 SBOM. Creation is async: poll dependency.export_get until has_finished is true, and stop and report the failure if its status is failed. Before 17.10 GitLab answers a failed export like a running one, so bound the poll there and report the outcome as unknown once the bound passes. GitLab honors send_email from 17.9 and export_type from 17.10, which refuses cyclonedx_1_6_json until 17.11, and a release before 17.10 ignores both."
		description = "Export a project's dependency list as a JSON object, CSV or CycloneDX 1.6 SBOM (Ultimate). Returns: the export's ID, status, type and download URL. Creation is async. See also: gitlab_get_dependency_list_export, gitlab_download_dependency_list_export."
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
		usage = "Export a group's dependency list, across its projects and subgroups, as a JSON array or CSV. Creation is async: poll dependency.export_get until has_finished is true, and stop and report the failure if its status is failed. Before 17.10 GitLab answers a failed export like a running one, so bound the poll there and report the outcome as unknown once the bound passes. GitLab honors send_email from 17.9 and export_type from 17.10, and an older release ignores them."
		description = "Export a group's dependency list, across its projects and subgroups, as a JSON array or CSV (Ultimate). Returns: the export's ID, status, type and download URL. Creation is async. See also: gitlab_get_dependency_list_export, gitlab_download_dependency_list_export."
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
			usage = "Get a dependency list export's status (created, running, finished or failed), has_finished, its type and its expiry. Poll it until has_finished is true before fetching the content, and stop and report the failure if the status is failed. GitLab reports the status from 17.10 and has_finished on every release. Before 17.10 it answers a failed export like a running one, so bound the poll there and report the outcome as unknown once the bound passes."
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
