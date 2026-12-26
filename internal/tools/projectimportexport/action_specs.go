// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projectimportexport

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ActionSpecs returns canonical specs for project import and export actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		projectImportExportCreateSpec("export_schedule", toolutil.RouteAction(client, ScheduleExport), "gitlab_schedule_project_export"),
		projectImportExportReadSpec("export_status", toolutil.RouteAction(client, GetExportStatus), "gitlab_get_project_export_status"),
		projectImportExportReadSpec("export_download", toolutil.RouteAction(client, ExportDownload), "gitlab_download_project_export"),
		projectImportExportCreateSpec("import_from_file", toolutil.RouteAction(client, ImportFromFile), "gitlab_import_project_from_file"),
		projectImportExportReadSpec("import_status", toolutil.RouteAction(client, GetImportStatus), "gitlab_get_project_import_status"),

		// The relations export and import and the imports GitLab fetches
		// itself, which R-ROUTE's tracked rows of issue 1606 named.
		projectImportExportCreateSpec(nameRelationsExportSchedule, toolutil.RouteAction(client, RelationsExportSchedule), toolRelationsExportSchedule),
		projectImportExportReadSpec(nameRelationsExportStatus, toolutil.RouteAction(client, RelationsExportStatus), toolRelationsExportStatus),
		projectImportExportReadSpec(nameRelationsExportDownload, toolutil.RouteAction(client, RelationsExportDownload), toolRelationsExportDownload),
		projectImportExportCreateSpec(nameRelationImport, toolutil.RouteAction(client, RelationImport), toolRelationImport),
		projectImportExportReadSpec(nameRelationImportStatus, toolutil.RouteAction(client, RelationImportStatus), toolRelationImportStatus),
		projectImportExportCreateSpec(nameImportFromURL, toolutil.RouteAction(client, ImportFromURL), toolImportFromURL),
		projectImportExportCreateSpec(nameImportFromS3, toolutil.RouteAction(client, ImportFromS3), toolImportFromS3),
		projectImportExportCreateSpec(nameImportGit, toolutil.RouteAction(client, ImportGit), toolImportGit),
	}
}

func projectImportExportReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, projectImportExportOptions(individualTool))
}

func projectImportExportCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, projectImportExportOptions(individualTool))
}

// projectIDGuidance is the shared parameter guidance for the project_id input
// used by every project import/export action.
func projectIDGuidance() map[string]toolutil.ParameterGuidance {
	return map[string]toolutil.ParameterGuidance{
		"project_id": {
			SemanticRole:     "scope_project",
			ValueSource:      "Project ID or URL-encoded full path of the project being exported or imported.",
			ExampleBinding:   `params.project_id:"group/project"`,
			CommonConfusions: []string{"Use the source project for export status/download. For import_status use the newly created target project, not the archive."},
		},
	}
}

func projectImportExportOptions(individualTool string) toolutil.ActionSpecOptions {
	opts := toolutil.ActionSpecOptions{
		Tags:           []string{"project", "import", "export"},
		OpenWorld:      true,
		OwnerPackage:   "projectimportexport",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	meta := projectImportExportMeta[individualTool]
	opts.Usage = meta.usage
	opts.Aliases = append([]string{individualTool}, meta.aliases...)
	opts.RelatedActions = meta.related
	opts.ParameterGuidance = meta.guidance
	opts.IndividualTool.Description = meta.description
	opts.InputSchemaOverrides = meta.overrides
	return opts
}

// projectImportExportMetaEntry is the discovery metadata for one project
// import/export action.
type projectImportExportMetaEntry struct {
	usage       string
	aliases     []string
	related     []string
	guidance    map[string]toolutil.ParameterGuidance
	description string
	// overrides constrains the input schema where GitLab documents a closed
	// value set that the SDK types as a plain string.
	overrides []toolutil.InputSchemaOverride
}

// The spec names and individual tools of the relations export and import and
// of the imports GitLab fetches itself, the tools named domain first as every
// new action is.
const (
	nameRelationsExportSchedule = "relations_export_schedule"
	nameRelationsExportStatus   = "relations_export_status"
	nameRelationsExportDownload = "relations_export_download"
	nameRelationImport          = "relation_import"
	nameRelationImportStatus    = "relation_import_status"
	nameImportFromURL           = "import_from_url"
	nameImportFromS3            = "import_from_s3"
	nameImportGit               = "import_git"

	toolRelationsExportSchedule = "gitlab_project_relations_export_schedule"
	toolRelationsExportStatus   = "gitlab_project_relations_export_status"
	toolRelationsExportDownload = "gitlab_project_relations_export_download"
	toolRelationImport          = "gitlab_project_relation_import"
	toolRelationImportStatus    = "gitlab_project_relation_import_status"
	toolImportFromURL           = "gitlab_project_import_from_url"
	toolImportFromS3            = "gitlab_project_import_from_s3"
	toolImportGit               = "gitlab_project_import_git"

	// projectDomain prefixes the action IDs of this package, which the
	// catalog aggregates into the project group.
	projectDomain = "project."

	actionRelationsExportSchedule = projectDomain + nameRelationsExportSchedule
	actionRelationsExportStatus   = projectDomain + nameRelationsExportStatus
	actionRelationsExportDownload = projectDomain + nameRelationsExportDownload
	actionRelationImport          = projectDomain + nameRelationImport
	actionRelationImportStatus    = projectDomain + nameRelationImportStatus
	actionImportFromURL           = projectDomain + nameImportFromURL
)

// overrideFeatureAccessLevels are the override_params that set who sees one
// feature of the imported project, and overridePublicAccessLevels the two of
// them a project can also open to anyone, beyond its own visibility.
var (
	overrideFeatureAccessLevels = []string{
		"analytics", "builds", "container_registry", "environments", "feature_flags", "forking", "infrastructure",
		"issues", "merge_requests", "model_experiments", "model_registry", "monitor", "releases", "repository",
		"requirements", "security_and_compliance", "snippets", "wiki",
	}
	overridePublicAccessLevels = []string{"package_registry", "pages"}
)

// overrideEnums are the closed value sets of the override_params the three
// imports share, which are those of the create-project attributes
// (lib/api/helpers/projects_helpers.rb at v19.7.0-ee). The central visibility
// enum applies to top-level fields only, not to the nested one.
func overrideEnums() []toolutil.InputSchemaOverride {
	closed := func(name string, values ...string) toolutil.InputSchemaOverride {
		return toolutil.SchemaEnumOverride("override_params."+name, values...)
	}
	overrides := []toolutil.InputSchemaOverride{
		closed("visibility", "private", "internal", "public"),
		closed("merge_method", "merge", "rebase_merge", "ff"),
		closed("squash_option", "never", "always", "default_on", "default_off"),
		closed("auto_devops_deploy_strategy", "continuous", "manual", "timed_incremental"),
		closed("auto_cancel_pending_pipelines", "enabled", "disabled"),
		closed("build_git_strategy", "fetch", "clone"),
	}
	for _, feature := range overrideFeatureAccessLevels {
		overrides = append(overrides, closed(feature+"_access_level", "disabled", "private", "enabled"))
	}
	for _, feature := range overridePublicAccessLevels {
		overrides = append(overrides, closed(feature+"_access_level", "disabled", "private", "enabled", "public"))
	}
	return overrides
}

// Canonical action IDs used for cross-linking related actions, read by both
// the metadata below and the hints in markdown.go so the two cannot drift.
// Every action here is aggregated into the "project" group rather than one
// named after this package, so the domain is "project" and never
// "projectimportexport".
const (
	actionExportSchedule = "project.export_schedule"
	actionExportStatus   = "project.export_status"
	actionExportDownload = "project.export_download"
	actionImportFromFile = "project.import_from_file"
	actionImportStatus   = "project.import_status"
	actionProjectGet     = "project.get"
)

// projectImportExportMeta maps each individual tool to its discovery metadata
// (R-META: action-specific usage, natural-language aliases, canonical related
// actions, parameter guidance, and a "Returns: … See also: …" description).
var projectImportExportMeta = map[string]projectImportExportMetaEntry{
	"gitlab_schedule_project_export": {
		usage:   "Schedule an asynchronous export archive for a project. Optionally upload the archive to a URL when it is ready. Then poll project.export_status until 'finished' and download with project.export_download. Naming an upload URL has GitLab send the whole project to that host, so that call needs confirm=true (or an approved elicitation prompt): pass it only after the user approves. An export without an upload URL asks nothing.",
		aliases: []string{"export project", "schedule project export", "create project export archive", "back up project"},
		related: []string{actionExportStatus, actionExportDownload, actionProjectGet},
		guidance: map[string]toolutil.ParameterGuidance{
			"project_id": projectIDGuidance()["project_id"],
			"excluded_relations": {
				SemanticRole:     "excluded_export_relations",
				ValueSource:      "GitLab's names for the parts to leave out, such as merge_requests, issues, ci_pipelines, uploads, lfs_objects, avatar and wiki_repository. Omit to export the whole project.",
				ExampleBinding:   `params.excluded_relations:["ci_pipelines","uploads","lfs_objects"]`,
				CommonConfusions: []string{"An archive without a relation cannot give it back on import, so leave nothing out of one meant as the only copy."},
			},
		},
		description: "Schedule an asynchronous project export. Uploading it to a URL requires confirmation. Returns: a confirmation message. See also: gitlab_get_project_export_status, gitlab_download_project_export.",
		// GitLab accepts only PUT and POST for upload[http_method]
		// (https://docs.gitlab.com/api/project_import_export/#schedule-an-export).
		overrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("upload.http_method", "PUT", "POST"),
			toolutil.SchemaEnumOverride("upload_http_method", "PUT", "POST"),
		},
	},
	"gitlab_get_project_export_status": {
		usage:       "Get the current export status of a project. Use after project.export_schedule to poll until export_status is 'finished'. Status values are none, started, finished, regeneration_in_progress.",
		aliases:     []string{"export status", "check project export progress", "is project export ready"},
		related:     []string{actionExportSchedule, actionExportDownload, actionProjectGet},
		guidance:    projectIDGuidance(),
		description: "Get the export status of a project. Returns: export id, name, path, status, message, and download links. See also: gitlab_schedule_project_export, gitlab_download_project_export.",
	},
	"gitlab_download_project_export": {
		usage:       "Download the generated export archive (.tar.gz) of a project as base64 once the export status is 'finished'. Archives are retained for 24 hours after generation.",
		aliases:     []string{"download project export", "get project export archive", "fetch export tarball"},
		related:     []string{actionExportStatus, actionExportSchedule, actionImportFromFile},
		guidance:    projectIDGuidance(),
		description: "Download a finished project export archive as base64. Returns: base64 archive content and size in bytes. See also: gitlab_get_project_export_status, gitlab_import_project_from_file.",
	},
	"gitlab_import_project_from_file": {
		usage:   "Import a project from a GitLab export archive (.tar.gz) supplied as a local file path or base64 content, at the URL path the new project takes. Optionally set the namespace and name, and override project attributes via override_params. Poll project.import_status afterward. With overwrite=true GitLab replaces the project that is already at that path and nothing brings it back, so that call needs confirm=true (or an approved elicitation prompt): pass it only after the user approves. An import without overwrite asks nothing.",
		aliases: []string{"import project", "import project from file", "restore project from export", "upload project archive"},
		related: []string{actionImportStatus, actionExportDownload, actionProjectGet},
		guidance: map[string]toolutil.ParameterGuidance{
			"path": {
				SemanticRole:     "new_project_path",
				ValueSource:      "URL-safe path (slug) for the imported project.",
				ExampleBinding:   `params.path:"imported-project"`,
				CommonConfusions: []string{"This names the NEW project. The source archive is supplied via file_path or content_base."},
			},
			"namespace": {
				SemanticRole:     "target_namespace",
				ValueSource:      "Group/user namespace (id or full path) to import into. Defaults to the caller's namespace when omitted.",
				ExampleBinding:   `params.namespace:"my-group"`,
				CommonConfusions: []string{"Omit to import into your own namespace."},
			},
			"file_path": {
				SemanticRole:     "archive_source",
				ValueSource:      "Local filesystem path to the .tar.gz export archive (alternative to content_base).",
				ExampleBinding:   `params.file_path:"/tmp/project-export.tar.gz"`,
				CommonConfusions: []string{"Supply exactly one of file_path or content_base."},
			},
		},
		description: "Import a project from an export archive. Overwriting an existing project requires confirmation. Returns: the new project's import status, type, correlation id, any import error, and the relations that failed to import. See also: gitlab_get_project_import_status, gitlab_download_project_export.",
		overrides:   overrideEnums(),
	},
	"gitlab_get_project_import_status": {
		usage:       "Get the import status of a project created by project.import_from_file. Poll until import_status is 'finished' or 'failed'. Inspect import_error on failure. Status values are none, scheduled, started, finished, failed.",
		aliases:     []string{"import status", "check project import progress", "did project import succeed"},
		related:     []string{actionImportFromFile, actionProjectGet},
		guidance:    projectIDGuidance(),
		description: "Get the import status of a project. Returns: import id, name, path, status, type, correlation id, import error, the relations that failed to import, and a GitHub import's fetched and imported counts. See also: gitlab_import_project_from_file.",
	},
	toolRelationsExportSchedule: {
		usage:       "Schedule the export of every top-level relation of a project (issues, merge requests, labels and the rest), one archive per relation, as GitLab's direct transfer reads them. Needs the Owner role and the instance's bulk import setting on. Then poll project.relations_export_status and download each relation with project.relations_export_download.",
		aliases:     []string{"export project relations", "schedule relations export", "direct transfer export of project", "export issues and merge requests of project"},
		related:     []string{actionRelationsExportStatus, actionRelationsExportDownload, actionExportSchedule},
		guidance:    projectIDGuidance(),
		description: "Schedule a project's relations export. Returns: GitLab's acknowledgement. See also: gitlab_project_relations_export_status, gitlab_project_relations_export_download.",
	},
	toolRelationsExportStatus: {
		usage:       "Read the export status of a project's relations, every relation or the one relation named, after project.relations_export_schedule: each relation's status, error, and for a batched export its batches.",
		aliases:     []string{"relations export status", "is relations export ready", "check direct transfer export progress"},
		related:     []string{actionRelationsExportSchedule, actionRelationsExportDownload},
		guidance:    projectIDGuidance(),
		description: "Read a project's relations export status. Returns: each relation's status, error, update time and batches. See also: gitlab_project_relations_export_download.",
	},
	toolRelationsExportDownload: {
		usage:       "Download the export archive of one relation of a project once project.relations_export_status reports it finished, or with batched=true one batch of it by batch_number. Returns the bytes base64-encoded, up to the 32 MiB one response carries.",
		aliases:     []string{"download relation export", "get relations export archive", "fetch exported issues archive"},
		related:     []string{actionRelationsExportStatus, actionRelationImport},
		guidance:    projectIDGuidance(),
		description: "Download a relation's export archive. Returns: the archive base64-encoded and its size. See also: gitlab_project_relations_export_status.",
	},
	toolRelationImport: {
		usage:   "Import one relation (issues, merge_requests, milestones or ci_pipelines) of a project export archive, a local file or base64 content, into the existing project at path. Needs the Maintainer role. GitLab imports in the background: poll project.relation_import_status.",
		aliases: []string{"import project relation", "import issues from export", "restore merge requests from archive", "import one relation"},
		related: []string{actionRelationImportStatus, actionExportDownload, actionImportFromFile},
		guidance: map[string]toolutil.ParameterGuidance{
			"path": {
				SemanticRole:     "target_project",
				ValueSource:      "Full path of the existing project the relation goes into.",
				ExampleBinding:   `params.path:"my-group/my-project"`,
				CommonConfusions: []string{"This is the existing target project, not a new one. The archive is supplied via file_path or content_base64."},
			},
		},
		description: "Import one relation of a project export into an existing project. Returns: the import's id, relation and status. See also: gitlab_project_relation_import_status.",
		// Projects::ImportExport::RelationImportService::IMPORTABLE_RELATIONS,
		// which lib/api/project_import.rb declares for the parameter.
		overrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("relation", "issues", "merge_requests", "milestones", "ci_pipelines"),
		},
	},
	toolRelationImportStatus: {
		usage:       "List the relation imports of a project, each with its relation and status, after project.relation_import.",
		aliases:     []string{"relation import status", "list relation imports", "did relation import finish"},
		related:     []string{actionRelationImport},
		guidance:    projectIDGuidance(),
		description: "List a project's relation imports. Returns: each import's id, relation, status and times. See also: gitlab_project_relation_import.",
	},
	toolImportFromURL: {
		usage:       "Import a project from a GitLab export archive at a URL the GitLab server fetches without authentication, at the path the new project takes, optionally in a namespace and with override_params. Poll project.import_status afterward. With overwrite=true GitLab replaces the project already at that path and nothing brings it back, so that call needs confirm=true (or an approved elicitation prompt): pass it only after the user approves.",
		aliases:     []string{"import project from url", "remote project import", "import export archive from link"},
		related:     []string{actionImportStatus, actionImportFromFile},
		description: "Import a project from an export archive at a URL. Overwriting an existing project requires confirmation. Returns: the new project's import status. See also: gitlab_get_project_import_status, gitlab_import_project_from_file.",
		overrides:   overrideEnums(),
	},
	toolImportFromS3: {
		usage:       "Import a project from a GitLab export archive in an AWS S3 bucket, which the GitLab server fetches with the access key given. The secret access key goes to GitLab and is never returned. Poll project.import_status afterward. With overwrite=true GitLab replaces the project already at that path and nothing brings it back, so that call needs confirm=true (or an approved elicitation prompt).",
		aliases:     []string{"import project from s3", "import export archive from aws bucket", "s3 project import"},
		related:     []string{actionImportStatus, actionImportFromURL},
		description: "Import a project from an export archive in AWS S3. Overwriting an existing project requires confirmation. Returns: the new project's import status. See also: gitlab_get_project_import_status, gitlab_project_import_from_url.",
		overrides:   overrideEnums(),
	},
	toolImportGit: {
		usage:       "Import a Git repository by its URL into an existing, empty project, which the GitLab server clones, optionally authenticating with a username and a password or token that go to GitLab and are never returned. Poll project.import_status afterward.",
		aliases:     []string{"import git repository into project", "clone repository into project", "pull repository by url"},
		related:     []string{actionImportStatus, actionProjectGet},
		guidance:    projectIDGuidance(),
		description: "Import a Git repository into an empty project. Returns: the project's import status. See also: gitlab_get_project_import_status.",
		overrides:   []toolutil.InputSchemaOverride{toolutil.SchemaFormatOverride("import_url", "uri")},
	},
}
