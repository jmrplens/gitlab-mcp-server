// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package packages

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	actionPackageList      = "package.list"
	actionPackageGroupList = "package.group_list"
	actionPackageGet       = "package.get"
	actionPackageFileList  = "package.file_list"
	actionPackagePublish   = "package.publish"
	actionPackageDelete    = "package.delete"
	actionNameList         = "list"
	actionNameGroupList    = "group_list"
	actionNameGet          = "get"
	actionNameDownload     = "download"
	actionNamePublishDir   = "publish_directory"
	actionNamePublishLink  = "publish_and_link"
	actionNameFileList     = "file_list"
	schemaEnum             = "enum"
	schemaDescription      = "description"
	paramOrderBy           = "order_by"
	paramPackageID         = "package_id"
	paramProjectID         = "project_id"

	// The actions R-ROUTE's fifth wave added, and their individual tools,
	// named domain first as every new action is.
	actionNamePipelineList  = "pipeline_list"
	actionNameFileDownload  = "file_download"
	toolPackagePipelineList = "gitlab_package_pipeline_list"
	toolPackageFileDownload = "gitlab_package_file_download"
)

// ActionSpecs returns canonical specs for Generic Package Registry
// actions exposed as MCP tools. The publish, download, list, group list,
// get, file list, delete, file delete, publish-and-link, and
// publish-directory routes are projected into the dynamic, meta,
// individual, and audit surfaces by the action catalog (ADR-0004).
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_package_publish — publish a file to the Generic Package Registry.
		packageCreateSpec("publish", toolutil.RouteActionWithRequest(client, Publish), "gitlab_package_publish"),
		// gitlab_package_download — download a file from the Generic Package
		// Registry. Classified as mutating, not read-only: the read is of the
		// registry, but the write is to this machine's disk, and every
		// protective mode keys on that flag rather than on what the handler
		// does. Read-only removes it, safe mode previews it, and a client that
		// auto-approves readOnlyHint:true no longer auto-approves a file write.
		packageWriteSpec(actionNameDownload, toolutil.RouteActionWithRequest(client, Download), "gitlab_package_download"),
		// gitlab_package_list — list project packages with optional filters and ordering.
		packageReadSpec(actionNameList, toolutil.RouteAction(client, List), "gitlab_package_list"),
		// gitlab_list_group_packages — list packages across a group and its descendant projects.
		packageReadSpec(actionNameGroupList, toolutil.RouteAction(client, GroupList), "gitlab_list_group_packages"),
		// gitlab_package_get: get one package with the package's other versions.
		packageReadSpec(actionNameGet, packageGetRoute(client), "gitlab_package_get"),
		// gitlab_package_file_list — list files within a single package.
		packageReadSpec(actionNameFileList, toolutil.RouteAction(client, FileList), "gitlab_package_file_list"),
		// gitlab_package_delete — delete a package (destructive).
		packageDeleteSpec("delete", toolutil.DestructiveActionWithRequest(client, deleteOutput), "gitlab_package_delete"),
		// gitlab_package_file_delete — delete a single file from a package (destructive).
		packageDeleteSpec("file_delete", toolutil.DestructiveActionWithRequest(client, fileDeleteOutput), "gitlab_package_file_delete"),
		// gitlab_package_publish_and_link — publish a file and link it to a release in one call.
		packageCreateSpec(actionNamePublishLink, toolutil.RouteActionWithRequest(client, PublishAndLink), "gitlab_package_publish_and_link"),
		// gitlab_package_publish_directory — publish every file from a local directory.
		packageCreateSpec(actionNamePublishDir, toolutil.RouteActionWithRequest(client, PublishDirectory), "gitlab_package_publish_directory"),
		// gitlab_package_pipeline_list: list the pipelines that built a package.
		packageReadSpec(actionNamePipelineList, toolutil.RouteAction(client, PipelineList), toolPackagePipelineList),
		// gitlab_package_file_download: download one file of a package of any type by its ID.
		packageReadSpec(actionNameFileDownload, toolutil.RouteAction(client, FileDownload), toolPackageFileDownload),
	}
}

// packageGetRoute wraps the canonical [Get] route so that a package GitLab
// answers 404 for is reported as a structured not-found result naming the
// package and its project, logged at INFO, rather than as a Go error.
func packageGetRoute(client *gitlabclient.Client) toolutil.ActionRoute {
	return toolutil.RouteAction(client, Get).WrapNotFound(func(params map[string]any) any {
		return packageNotFoundOutput{
			Identifier: toolutil.ParamText(params[paramPackageID]) + " in project " + toolutil.ParamText(params[paramProjectID]),
		}
	})
}

// deleteOutput adapts the package's [Delete] handler to the
// [toolutil.DestructiveAction] contract, returning a structured
// success result that names the deleted package.
func deleteOutput(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client, input DeleteInput) (toolutil.DeleteOutput, error) {
	if err := Delete(ctx, req, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult(fmt.Sprintf("package %s from project %s", input.PackageID, input.ProjectID))
	return out, nil
}

// fileDeleteOutput adapts the package's [FileDelete] handler to the
// [toolutil.DestructiveAction] contract, returning a structured
// success result that names the deleted file.
func fileDeleteOutput(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client, input FileDeleteInput) (toolutil.DeleteOutput, error) {
	if err := FileDelete(ctx, req, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult(fmt.Sprintf("file %s from package %s in project %s", input.PackageFileID, input.PackageID, input.ProjectID))
	return out, nil
}

// packageReadSpec builds a read-only [toolutil.ActionSpec] for a
// Generic Package Registry action using the package's default
// [packageOptions].
func packageReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, packageOptions(name, individualTool))
}

// packageWriteSpec builds a mutating, idempotent [toolutil.ActionSpec] for a
// Generic Package Registry action that writes to the local filesystem, using
// the package's default [packageOptions].
func packageWriteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, packageOptions(name, individualTool))
}

// packageCreateSpec builds a create-style [toolutil.ActionSpec] for a
// Generic Package Registry action using the package's default
// [packageOptions].
func packageCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, packageOptions(name, individualTool))
}

// packageDeleteSpec builds a destructive [toolutil.ActionSpec] for a
// Generic Package Registry action using the package's default
// [packageOptions].
func packageDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, packageOptions(name, individualTool))
}

// packageActionMeta bundles the discovery-metadata fields (action-specific
// Usage, natural-language Aliases, canonical RelatedActions cross-links, and
// the R-META "Returns: … See also: …" individual-tool Description) for a single
// Generic Package Registry action.
type packageActionMeta struct {
	usage       string
	aliases     []string
	related     []string
	description string
}

// packageTypeValues are the values the project and group package lists
// declare for package_type, Packages::Package.package_types.keys
// (lib/api/project_packages.rb:48 and lib/api/group_packages.rb:66 at
// v19.6.1-ee, issue 1670).
var packageTypeValues = []any{
	"cargo", "composer", "conan", "debian", "generic", "golang", "helm", "maven", "ml_model",
	"npm", "nuget", "pypi", "rpm", "rubygems", "swift", "terraform_module",
}

// packageTypeDescription states [packageTypeValues] for the served schema.
const packageTypeDescription = "Filter by package type: cargo, composer, conan, debian, generic, golang, helm, maven, ml_model, npm, nuget, pypi, rpm, rubygems, swift or terraform_module."

// packageActionMetadata provides per-action discovery metadata for each
// Generic Package Registry action so that no action falls back to a generic
// Usage, toolname-only Aliases, or empty RelatedActions (1:1 audit R-META).
var packageActionMetadata = map[string]packageActionMeta{
	"publish": {
		usage:       "Upload a single file as a Generic Package Registry asset. Provide project_id, package_name, package_version, and file_name plus the local file to stream. Optional status and select fields control visibility and processing. To upload ALL files from a local directory in one call, use publish_directory instead.",
		aliases:     []string{"upload generic package file", "publish package asset", "push file to package registry", "create generic package version"},
		related:     []string{"package.publish_and_link", "package.publish_directory", actionPackageList, actionPackageFileList},
		description: "Publish a single file to the Generic Package Registry. Returns: the published file's id, package id, name, size, checksums (md5/sha1/sha256), and download URL. See also: gitlab_package_publish_and_link, gitlab_package_publish_directory, gitlab_package_list.",
	},
	actionNameDownload: {
		usage:       "Download one Generic Package Registry file to a local path. Provide project_id, package_name, package_version, file_name, and the output_path to write. The file is streamed and checksummed locally. Optional download_mode asks GitLab to stream a file kept in object storage through itself (proxy) or to redirect to object storage or a CDN (direct), which GitLab honors only where its configuration allows that mode.",
		aliases:     []string{"download generic package file", "fetch package asset", "pull file from package registry", "retrieve package version file"},
		related:     []string{actionPackageFileList, actionPackageList, actionPackagePublish},
		description: "Download a single file from the Generic Package Registry to a local path. Returns: the local output path, byte size, and SHA256 checksum. See also: gitlab_package_file_list, gitlab_package_list.",
	},
	actionNameList: {
		// usage is set in packageOptions with extra ordering guidance.
		aliases:     []string{"list project packages", "browse package registry", "find published packages", "enumerate package versions"},
		related:     []string{actionPackageGet, actionPackageFileList, actionPackagePublish, actionPackageDelete},
		description: "List packages in a project with optional filters and ordering. Returns: matching packages with type, status, pipeline metadata, tags, _links, and pagination metadata. See also: gitlab_package_get, gitlab_package_file_list, gitlab_package_publish, gitlab_package_delete.",
	},
	actionNameGroupList: {
		// usage is set in packageOptions with extra ordering guidance.
		aliases:     []string{"list group packages", "browse group package registry", "list packages across group projects", "enumerate packages in a group"},
		related:     []string{actionPackageList, actionPackageGet, actionPackageFileList, actionPackageDelete},
		description: "List packages across a group and its descendant projects with optional filters and ordering. Returns: matching packages with type, status, owning project id/path, pipeline metadata, tags, _links, and pagination metadata. See also: gitlab_package_list, gitlab_package_get, gitlab_package_file_list, gitlab_package_delete.",
	},
	actionNameGet: {
		usage:       "Get one package of a project by the package_id package.list or package.group_list returns. GitLab reads only a package whose status is default or deprecated here, so one listed with another status (error, hidden, processing or pending_destruction) answers 404 while it still exists. The answer carries every field package.list does plus the package's other versions, each with its tags and the pipeline that built it, which no listing sends. To read the files inside the package, use package.file_list.",
		aliases:     []string{"get package", "show package details", "list other versions of a package", "retrieve a project package", "inspect a registry package"},
		related:     []string{actionPackageList, actionPackageGroupList, actionPackageFileList, actionPackageDelete},
		description: "Get one package of a project with its other versions. Returns: the package's type, status, creator, pipeline metadata, tags, _links, and its other versions with their tags and the pipeline that built each. See also: gitlab_package_list, gitlab_package_file_list, gitlab_package_delete.",
	},
	actionNameFileList: {
		usage:       "List the individual files belonging to one package. Provide project_id and the package_id returned by package.list to enumerate every asset, its size, and checksums.",
		aliases:     []string{"list package files", "show package assets", "enumerate files in package", "browse package version files"},
		related:     []string{"package.download", "package.file_delete", actionPackageList},
		description: "List the files within a single package. Returns: package files with name, size, checksums, creation time, the pipelines that built each, and pagination metadata. See also: gitlab_package_download, gitlab_package_file_delete, gitlab_package_list.",
	},
	"delete": {
		usage:       "Permanently delete an entire package and all of its files. Provide project_id and the package_id from package.list. This is irreversible and removes every version asset.",
		aliases:     []string{"delete package", "remove package from registry", "purge package version", "destroy published package"},
		related:     []string{actionPackageList, "package.file_delete", actionPackageFileList},
		description: "Delete a package permanently. Returns: a success confirmation naming the deleted package and project. See also: gitlab_package_list, gitlab_package_file_delete.",
	},
	"file_delete": {
		usage:       "Permanently delete a single file from a package while keeping the package itself. Provide project_id, package_id, and as package_file_id the id package.file_list returns for the file.",
		aliases:     []string{"delete package file", "remove one package asset", "purge single package file", "drop file from package"},
		related:     []string{actionPackageFileList, actionPackageDelete, actionPackageList},
		description: "Delete a single file from a package permanently. Returns: a success confirmation naming the deleted file, package, and project. See also: gitlab_package_file_list, gitlab_package_delete.",
	},
	actionNamePublishLink: {
		usage:       "Publish a Generic Package Registry file and attach it to a release as an asset link in one call. Provide the package coordinates plus the tag_name of the target release.",
		aliases:     []string{"publish package and link to release", "upload package asset and attach release link", "attach generic package to release", "publish file and create release asset"},
		related:     []string{actionPackagePublish, "package.publish_directory", "release.create", "release.link_create"},
		description: "Publish a file to the Generic Package Registry and link it to a release in one call. Returns: the published file metadata and the created release asset link. See also: gitlab_package_publish, gitlab_package_publish_directory, gitlab_release_get.",
	},
	actionNamePipelineList: {
		usage:       "List the pipelines that built a package, newest first, given project_id and the package_id package.list returns. GitLab pages this list by cursor only: pass per_page (1 to 20) and follow next_page_token with page_token. GitLab answers 404 for a package type it records no build information for.",
		aliases:     []string{"list package pipelines", "which pipelines built this package", "package build pipelines", "pipelines that published a package"},
		related:     []string{actionPackageGet, actionPackageList, "pipeline.get"},
		description: "List the pipelines that built a package. Returns: each pipeline's id, iid, status, ref, sha, source, the user who ran it, its web URL and timestamps, and a cursor to the next page. See also: gitlab_package_get, gitlab_package_list.",
	},
	actionNameFileDownload: {
		usage:       "Download one file of a package of any type (Maven, npm, PyPI, NuGet, generic and the rest) by the package_id package.list returns and the package_file_id package.file_list returns, returning the bytes base64-encoded, up to the 32 MiB one response carries. Optional download_mode asks GitLab to stream a file kept in object storage through itself (proxy) or to redirect to object storage (direct). For a large generic package file, package.download streams it to a local path instead.",
		aliases:     []string{"download package file by id", "fetch package file content", "get package asset bytes", "download file of any package type"},
		related:     []string{actionPackageFileList, actionPackageDownload, actionPackageList},
		description: "Download one package file by its package and file IDs. Returns: the file bytes base64-encoded in content_base64, its content type and decoded size_bytes. See also: gitlab_package_file_list, gitlab_package_download.",
	},
	actionNamePublishDir: {
		// usage, aliases, and related are set in packageOptions with extra
		// glob guidance and tags.
		description: "Publish every regular file from a local directory to the Generic Package Registry. Returns: total files, total bytes, per-file results, and any per-file errors. See also: gitlab_package_publish, gitlab_package_publish_and_link, gitlab_package_list.",
	},
}

// packageOptions returns the base [toolutil.ActionSpecOptions] for a
// Generic Package Registry action, takes its usage, aliases, related actions
// and description from packageActionMetadata, and customizes the Usage,
// ParameterGuidance and InputSchemaOverrides of the actions that need more
// than that entry holds.
func packageOptions(actionName, individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute packages domain action.", Tags: []string{"package"},
		OpenWorld:      true,
		OwnerPackage:   "packages",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	if meta, ok := packageActionMetadata[actionName]; ok {
		if meta.usage != "" {
			options.Usage = meta.usage
		}
		// The aliases, the related actions and the description are taken
		// whatever the entry holds: an entry naming none leaves the tool name
		// alone, no related action and no description, which is what the
		// defaults above already are.
		options.Aliases = append([]string{individualTool}, meta.aliases...)
		options.RelatedActions = meta.related
		options.IndividualTool.Description = meta.description
	}
	if actionName == actionNameList {
		options.Usage = "List package registry packages. If ordering is requested, use order_by with one of created_at, name, version, or type. Do not use updated_at, released_at, or downloaded_at."
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramOrderBy: {
				SemanticRole: "package_list_sort_field",
				ValueSource:  "Use only GitLab Package Registry ordering fields accepted by the packages API.",
				CommonConfusions: []string{
					"Do not use updated_at, released_at, downloaded_at, last_downloaded_at, or id as order_by values.",
				},
			},
		}
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride(paramOrderBy, map[string]any{
				schemaEnum:        []any{"created_at", "name", "version", "type"},
				schemaDescription: "Order by package registry field: created_at, name, version, or type.",
			}),
			toolutil.SchemaPropertyOverride("sort", map[string]any{schemaEnum: []any{"asc", "desc"}}),
			toolutil.SchemaPropertyOverride("status", map[string]any{
				schemaEnum:        []any{"default", "hidden", "processing", "error", "pending_destruction", "deprecated"},
				schemaDescription: "Filter by status: default, hidden, processing, error, pending_destruction, or deprecated.",
			}),
			toolutil.SchemaPropertyOverride("package_type", map[string]any{
				schemaEnum:        packageTypeValues,
				schemaDescription: packageTypeDescription,
			}),
		}
	}
	if actionName == actionNameGroupList {
		options.Usage = "List package registry packages across a group and its descendant projects. Set exclude_subgroups=true to limit results to the group's direct projects. If ordering is requested, use order_by with one of created_at, name, version, type, or project_path."
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramOrderBy: {
				SemanticRole: "group_package_list_sort_field",
				ValueSource:  "Use only GitLab group Package Registry ordering fields accepted by the group packages API.",
				CommonConfusions: []string{
					"Do not use updated_at, released_at, downloaded_at, last_downloaded_at, or id as order_by values.",
				},
			},
		}
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride(paramOrderBy, map[string]any{
				schemaEnum:        []any{"created_at", "name", "version", "type", "project_path"},
				schemaDescription: "Order by group package registry field: created_at, name, version, type, or project_path.",
			}),
			toolutil.SchemaPropertyOverride("sort", map[string]any{schemaEnum: []any{"asc", "desc"}}),
			toolutil.SchemaPropertyOverride("status", map[string]any{
				schemaEnum:        []any{"default", "hidden", "processing", "error", "pending_destruction", "deprecated"},
				schemaDescription: "Filter by status: default, hidden, processing, error, pending_destruction, or deprecated.",
			}),
			toolutil.SchemaPropertyOverride("package_type", map[string]any{
				schemaEnum:        packageTypeValues,
				schemaDescription: packageTypeDescription,
			}),
		}
	}
	if actionName == actionNamePipelineList {
		// GitLab restricts this list's per_page to 1..20, so the schema says
		// so rather than taking the shared ceiling of 100, which the handler
		// would refuse above 20.
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("per_page", map[string]any{"minimum": 1, "maximum": maxPipelinesPerPage}),
		}
	}
	if actionName == actionNameGet {
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramPackageID: {
				SemanticRole: "package_registry_id",
				ValueSource:  "The numeric id package.list or package.group_list returns for the package, whose status there must be default or deprecated: GitLab answers 404 for a package in any other status, one package.list shows in error status included, as it does for a deleted version.",
				CommonConfusions: []string{
					"Do not pass the package name or a version string: every version of a package is a package of its own, with its own package_id.",
					"Do not pass the id package.file_list returns for a file, which is a package_file_id.",
				},
			},
		}
	}
	if actionName == "publish" {
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("status", map[string]any{
				schemaEnum:        []any{"default", "hidden"},
				schemaDescription: "Package visibility on publish: default (publicly visible) or hidden.",
			}),
			toolutil.SchemaPropertyOverride("select", map[string]any{
				schemaEnum:        []any{"package_file"},
				schemaDescription: "Response detail selector. Use package_file to receive the published file metadata (id, size, checksums).",
			}),
		}
	}
	if actionName == actionNameDownload || actionName == actionNameFileDownload {
		// download_mode: lib/api/generic_packages.rb and lib/api/package_files.rb
		// declare values proxy and direct.
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride(paramDownloadMode, "proxy", "direct"),
		}
	}
	if actionName == actionNameFileList {
		// https://docs.gitlab.com/api/packages/#list-package-files
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride(paramOrderBy, "id", "file_name", "created_at"),
		}
	}
	if actionName == actionNamePublishLink {
		// link_type: https://docs.gitlab.com/api/releases/links/#create-a-release-link
		// status: gl.GenericPackageStatusValue (default, hidden)
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("link_type", "package", "runbook", "image", "other"),
			toolutil.SchemaEnumOverride("status", "default", "hidden"),
		}
	}
	if actionName == actionNamePublishDir {
		options.Usage = "Publish all regular files from a local directory to Generic Packages. Omit include_pattern to upload every file. include_pattern is one glob, not a comma-separated file list."
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("status", "default", "hidden"),
		}
		options.Aliases = []string{"publish local directory", "upload package directory", "generic package directory upload", "publish multiple package files", "publish files from directory", "upload package files from directory", "generic package publish directory files", "publish fixture files directory"}
		options.Tags = append(options.Tags, "generic_package", "directory_upload", "package-files-directory", "fixture-files-directory")
		options.RelatedActions = []string{"release.create", "release.link_create_batch", actionPackagePublish}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"include_pattern": {
				SemanticRole: "single_glob_filter",
				ValueSource:  "Optional single glob matched against file names inside directory_path. Omit it to include all regular files.",
				CommonConfusions: []string{
					"Do not pass comma-separated filenames.",
					"Do not use include_pattern to enumerate exact files. Omit it when all fixture files should be uploaded.",
				},
			},
		}
	}
	return options
}
