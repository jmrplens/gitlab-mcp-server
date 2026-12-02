// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modelregistry

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ActionSpecs returns canonical specs for Model Registry actions
// exposed as MCP tools: the download of a model package's file, and the
// download of a model version's or a run's artifact file through the MLflow
// artifacts API. Both are projected into the dynamic, meta, individual, and
// audit surfaces by the action catalog (ADR-0004).
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_download_ml_model_package — download a file from a model package version.
		toolutil.NewReadActionSpec("download", toolutil.RouteAction(client, Download), toolutil.ActionSpecOptions{
			Aliases: []string{
				"gitlab_download_ml_model_package",
				"download ml model artifact",
				"fetch machine learning model file",
				"get model registry package file",
				"download model version artifact",
				"pull ml model binary",
			},
			Tags:           []string{"model_registry", "package", "download"},
			Usage:          "Download a single artifact file from a model package version in the project ML model registry, returning the raw bytes base64-encoded. Leave path empty for a file at the package root.",
			RelatedActions: []string{"package.list", "release.link_create", "repository.raw_blob"},
			ParameterGuidance: map[string]toolutil.ParameterGuidance{
				"project_id": {
					SemanticRole:   "scope_project",
					ValueSource:    "Project ID or path that owns the model registry package.",
					ExampleBinding: `params.project_id:"group/project"`,
				},
				"model_version_id": {
					SemanticRole:   "model_version_id",
					ValueSource:    "Numeric model version ID from the model version URL, or a candidate run ID prefixed with candidate: such as candidate:5.",
					ExampleBinding: `params.model_version_id:"7"`,
				},
				"path": {
					SemanticRole:   "model_artifact_path",
					ValueSource:    "Directory in the package where the artifact is stored, such as models or sub/dir. Empty or . for a file at the package root.",
					ExampleBinding: `params.path:"models"`,
				},
				"filename": {
					SemanticRole:   "model_artifact_filename",
					ValueSource:    "Artifact file name to download from the package.",
					ExampleBinding: `params.filename:"model.bin"`,
				},
			},
			OpenWorld:    true,
			OwnerPackage: "modelregistry",
			IndividualTool: toolutil.IndividualToolSpec{
				Name:        "gitlab_download_ml_model_package",
				Title:       toolutil.TitleFromName("gitlab_download_ml_model_package"),
				Description: "Download one artifact file from a project ML model registry package version by project, model version, path (empty for a file at the package root), and filename. Returns: the artifact bytes base64-encoded in content_base64, plus project, model version, path, filename, and decoded size_bytes. See also: gitlab_package_list, gitlab_release_link_create, gitlab_repository_raw_blob.",
			},
		}),
		// gitlab_model_registry_mlflow_artifact_download: download an artifact file through the MLflow artifacts API.
		toolutil.NewReadActionSpec("mlflow_artifact_download", toolutil.RouteAction(client, DownloadMLflowArtifact), toolutil.ActionSpecOptions{
			Aliases: []string{
				"gitlab_model_registry_mlflow_artifact_download",
				"download mlflow artifact",
				"get mlflow artifact file",
				"fetch mlflow model artifact",
				"download experiment run artifact",
				"read MLmodel file",
			},
			Tags:           []string{"model_registry", "mlflow", "artifact", "download"},
			Usage:          "Download one artifact file of a model version, or of an experiment run with model_version candidate:<iid>, through the project's MLflow artifacts API, returning the raw bytes base64-encoded. file_path is the file's path inside the version's package, such as MLmodel or model/model.pkl.",
			RelatedActions: []string{"model_registry.download", "package.list", "package.file_list"},
			ParameterGuidance: map[string]toolutil.ParameterGuidance{
				"project_id": {
					SemanticRole:   "scope_project",
					ValueSource:    "Project ID or path that owns the model registry or the experiment.",
					ExampleBinding: `params.project_id:"group/project"`,
				},
				"model_version": {
					SemanticRole:   "model_version_id",
					ValueSource:    "Numeric model version ID from the model version URL, or candidate: followed by an experiment run's IID, such as candidate:5.",
					ExampleBinding: `params.model_version:"7"`,
				},
				"file_path": {
					SemanticRole:   "model_artifact_path",
					ValueSource:    "Path of the artifact inside the version's package, directories included, as the MLflow client logged it.",
					ExampleBinding: `params.file_path:"model/model.pkl"`,
				},
			},
			OpenWorld:    true,
			OwnerPackage: "modelregistry",
			IndividualTool: toolutil.IndividualToolSpec{
				Name:        "gitlab_model_registry_mlflow_artifact_download",
				Title:       toolutil.TitleFromName("gitlab_model_registry_mlflow_artifact_download"),
				Description: "Download one artifact file of a model version, or of an experiment run named candidate:<iid>, through the project MLflow artifacts API, by project, model version and file path. Returns: the file bytes base64-encoded in content_base64, plus project, model version, file path, and decoded size_bytes. See also: gitlab_download_ml_model_package, gitlab_package_list, gitlab_package_file_list.",
			},
		}),
	}
}
