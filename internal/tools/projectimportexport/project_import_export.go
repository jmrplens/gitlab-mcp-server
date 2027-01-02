// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projectimportexport

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ---------------------------------------------------------------------------
// Schedule Export
// ---------------------------------------------------------------------------.

// ScheduleExportUploadInput mirrors [gl.ScheduleExportUploadOptions]: the
// nested upload destination for a scheduled export. When set, GitLab uploads
// the generated archive to the given URL instead of (or in addition to)
// keeping it for download.
type ScheduleExportUploadInput struct {
	URL        string `json:"url,omitempty" jsonschema:"URL to upload the exported project archive to after export completes" secret:"url"`
	HTTPMethod string `json:"http_method,omitempty" jsonschema:"HTTP method to use for the upload (PUT or POST. Default PUT)"`
}

// ScheduleExportInput is the input for scheduling a project export. Fields
// mirror [gl.ScheduleExportOptions] 1:1.
type ScheduleExportInput struct {
	ProjectID   toolutil.StringOrInt       `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Description string                     `json:"description,omitempty" jsonschema:"Override the project description in the export"`
	Upload      *ScheduleExportUploadInput `json:"upload,omitempty" jsonschema:"Optional upload destination for the generated export archive (mirrors the GitLab upload[] options)"`

	ExcludedRelations []string `json:"excluded_relations,omitempty" jsonschema:"Parts of the project to leave out of the archive, to make a large one smaller or an export that times out finish: merge_requests, issues, ci_pipelines, uploads, lfs_objects, avatar, wiki_repository, or another relation name of GitLab's project export. What is left out cannot be imported from the archive. GitLab refuses the export and names a relation it cannot leave out, such as repository. GitLab reads it from 18.11, and an older instance ignores it and exports everything"`

	// Deprecated: use Upload.URL. Retained as a flat alias for backward
	// compatibility; ignored when Upload is set.
	UploadURL string `json:"upload_url,omitempty" jsonschema:"Deprecated: use upload.url. URL to upload the exported project to after export completes" secret:"url"`
	// Deprecated: use Upload.HTTPMethod. Retained as a flat alias for backward
	// compatibility; ignored when Upload is set.
	UploadHTTP string `json:"upload_http_method,omitempty" jsonschema:"Deprecated: use upload.http_method. HTTP method to use for the upload (PUT or POST)"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms having GitLab upload the export archive, the whole project, to the URL the call names. Pass true only after the user approves that. Only required when the call names an upload URL. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// ScheduleExportOutput is the output for scheduling a project export.
type ScheduleExportOutput struct {
	toolutil.HintableOutput
	Message string `json:"message"`
}

// ScheduleExport schedules an asynchronous project export. An export that
// names an upload URL is confirmed first, as [toolutil.ConfirmExportUpload]
// describes.
func ScheduleExport(ctx context.Context, client *gitlabclient.Client, input ScheduleExportInput) (ScheduleExportOutput, error) {
	opts := &gl.ScheduleExportOptions{}
	if input.Description != "" {
		opts.Description = new(input.Description)
	}

	// Prefer the structured nested upload options; fall back to the deprecated
	// flat fields for backward compatibility, read as the nested input they
	// stand for, so the upload destination is built from one shape.
	upload := input.Upload
	if upload == nil {
		upload = &ScheduleExportUploadInput{URL: input.UploadURL, HTTPMethod: input.UploadHTTP}
	}
	// The guard reads the same address the request is about to carry, so the
	// nested field and its flat alias cannot be asked about differently.
	if err := toolutil.ConfirmExportUpload(ctx, "schedule_export", string(input.ProjectID), upload.URL); err != nil {
		return ScheduleExportOutput{}, err
	}
	if upload.URL != "" {
		opts.Upload = gl.ScheduleExportUploadOptions{
			URL: new(upload.URL),
		}
		if upload.HTTPMethod != "" {
			opts.Upload.HTTPMethod = new(upload.HTTPMethod)
		}
	}

	_, err := client.GL().ProjectImportExport.ScheduleExport(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"excluded_relations": input.ExcludedRelations}))
	if err != nil {
		return ScheduleExportOutput{}, toolutil.WrapErrWithStatusHint("schedule_export", err, http.StatusForbidden,
			"requires Owner role on the project; only one export at a time per project. Wait for the previous to finish or use project.export_status to check")
	}
	return ScheduleExportOutput{Message: "Export scheduled successfully"}, nil
}

// ---------------------------------------------------------------------------
// Export Status
// ---------------------------------------------------------------------------.

// ExportStatusInput is the input for getting export status.
type ExportStatusInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// ExportStatusOutput is the output for getting export status.
type ExportStatusOutput struct {
	toolutil.HintableOutput
	ID                int64  `json:"id"`
	Description       string `json:"description"`
	Name              string `json:"name"`
	NameWithNamespace string `json:"name_with_namespace"`
	Path              string `json:"path"`
	PathWithNamespace string `json:"path_with_namespace"`
	CreatedAt         string `json:"created_at,omitempty"`
	ExportStatus      string `json:"export_status"`
	APIURL            string `json:"api_url,omitempty"`
	WebURL            string `json:"web_url,omitempty"`
}

// GetExportStatus returns the export status of a project.
func GetExportStatus(ctx context.Context, client *gitlabclient.Client, input ExportStatusInput) (ExportStatusOutput, error) {
	status, _, err := client.GL().ProjectImportExport.ExportStatus(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		return ExportStatusOutput{}, toolutil.WrapErrWithStatusHint("export_status", err, http.StatusNotFound,
			"verify project_id with project.get; export must be scheduled first via project.export_schedule; status values: none, started, finished, after_export_action_failed")
	}

	out := ExportStatusOutput{
		ID:                status.ID,
		Description:       status.Description,
		Name:              status.Name,
		NameWithNamespace: status.NameWithNamespace,
		Path:              status.Path,
		PathWithNamespace: status.PathWithNamespace,
		ExportStatus:      status.ExportStatus,
	}
	if status.CreatedAt != nil {
		out.CreatedAt = status.CreatedAt.Format(time.RFC3339)
	}
	if status.Links.APIURL != "" {
		out.APIURL = status.Links.APIURL
	}
	if status.Links.WebURL != "" {
		out.WebURL = status.Links.WebURL
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Export Download
// ---------------------------------------------------------------------------.

// ExportDownloadInput is the input for downloading a project export.
type ExportDownloadInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// ExportDownloadOutput is the output for downloading a project export.
type ExportDownloadOutput struct {
	toolutil.HintableOutput
	ContentBase64 string `json:"content_base64"`
	SizeBytes     int    `json:"size_bytes"`
}

// errExportTooLarge is the way out for an archive this action will not carry,
// whichever ceiling stopped it: the shared download ceiling, or the
// client-wide response ceiling.
const errExportTooLarge = "the archive is too large to return in one MCP response; download it from GitLab directly (GET /projects/:id/export/download)"

// ExportDownload downloads the finished export archive of a project as base64.
//
// client-go reads the whole body before it returns it, so the shared download
// ceiling is applied where the body is read, as a response limit on this one
// request: an archive over it stops the read there instead of being buffered
// up to the client's own ceiling and then refused, and is answered with the
// way out rather than returned or truncated.
func ExportDownload(ctx context.Context, client *gitlabclient.Client, input ExportDownloadInput) (ExportDownloadOutput, error) {
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	data, _, err := client.GL().ProjectImportExport.ExportDownload(string(input.ProjectID), gl.WithContext(limited))
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return ExportDownloadOutput{}, toolutil.WrapErrWithHint("export_download", err, errExportTooLarge)
		}
		return ExportDownloadOutput{}, toolutil.WrapErrWithStatusHint("export_download", err, http.StatusNotFound,
			"export must be in 'finished' state. Check project.export_status first; archives are kept for 24 hours after generation")
	}
	return ExportDownloadOutput{
		ContentBase64: base64.StdEncoding.EncodeToString(data),
		SizeBytes:     len(data),
	}, nil
}

// ---------------------------------------------------------------------------
// Import From File
// ---------------------------------------------------------------------------.

// ImportOverrideParamsInput mirrors the project attributes an import from
// file applies from its `override_params` field: every one that
// [gl.CreateProjectOptions] (the type of [gl.ImportFileOptions.OverrideParams])
// models and the import keeps. Only set fields are forwarded, so a boolean or
// a number is a pointer: overriding a setting the export carries as true with
// false is the point of the field.
//
// The project's name, path and namespace are not among them: GitLab declares
// them as the import's own params and not under override_params, whose
// declared params (optional_project_params) Grape keeps alone, so an
// override_params name, path, namespace_id or default_branch was dropped.
// The name, path and namespace of [ImportFromFileInput] place the project.
//
// Nor is any key GitLab declares under override_params and the import never
// applies. The tree restorer merges the overrides into the archive's project
// attributes and keeps only those import_export.yml permits for a project
// (Gitlab::ImportExport::AttributesPermitter, through
// Group::RelationTreeRestorer#filter_attributes), which leaves out the CI/CD
// configuration path, the cleanup policy, the email, mirroring, runner and
// template settings among others, and excludes lfs_enabled, mirror,
// repository_storage and tag_list by name. Two keys it permits are left out
// too, because the restorer cannot assign them: topics is the project's
// association with Projects::Topic, which a list of names does not fill, and
// the project has no jobs_enabled (lib/api/projects.rb renames it to
// builds_enabled for the create and the edit alone), so either one fails the
// restore and the import with it. builds_access_level sets what jobs_enabled
// would.
//
// The access levels, the toggles of the five features GitLab still keeps one
// for (issues, merge requests, wiki, snippets, container registry) and the two
// Auto DevOps settings are here because GitLab declares and accepts them, and
// an archive that carries its own value defeats each: the restorer merges the
// overrides into the project first and restores the archive's project_feature
// and auto_devops relations over them after, in every edition and whatever the
// license (Gitlab::ImportExport::Group::RelationTreeRestorer#restore,
// update_params! before create_relations!). Every ordinary archive carries
// project_feature, though a Community Edition one has no requirements level in
// it, and one carries auto_devops when the exported project had Auto DevOps
// settings of its own. The description each import gives override_params says
// so and names the way that works, project.update once the import has
// finished.
type ImportOverrideParamsInput struct {
	Description                  string `json:"description,omitempty" jsonschema:"Override the imported project's description"`
	Visibility                   string `json:"visibility,omitempty" jsonschema:"Override visibility level (private, internal, public)"`
	MergeMethod                  string `json:"merge_method,omitempty" jsonschema:"Override merge method (merge, rebase_merge, ff)"`
	RequestAccessEnabled         *bool  `json:"request_access_enabled,omitempty" jsonschema:"Override whether users can request access"`
	SharedRunnersEnabled         *bool  `json:"shared_runners_enabled,omitempty" jsonschema:"Override whether shared (instance) CI runners are enabled"`
	IssuesAccessLevel            string `json:"issues_access_level,omitempty" jsonschema:"Override issues access level (disabled, private, enabled)"`
	MergeRequestsAccessLevel     string `json:"merge_requests_access_level,omitempty" jsonschema:"Override merge requests access level (disabled, private, enabled)"`
	WikiAccessLevel              string `json:"wiki_access_level,omitempty" jsonschema:"Override wiki access level (disabled, private, enabled)"`
	BuildsAccessLevel            string `json:"builds_access_level,omitempty" jsonschema:"Override CI/CD builds access level (disabled, private, enabled)"`
	SnippetsAccessLevel          string `json:"snippets_access_level,omitempty" jsonschema:"Override snippets access level (disabled, private, enabled)"`
	ContainerRegistryAccessLevel string `json:"container_registry_access_level,omitempty" jsonschema:"Override container registry access level (disabled, private, enabled)"`

	RepositoryAccessLevel            string `json:"repository_access_level,omitempty" jsonschema:"Override repository access level (disabled, private, enabled)"`
	ForkingAccessLevel               string `json:"forking_access_level,omitempty" jsonschema:"Override forking access level (disabled, private, enabled)"`
	AnalyticsAccessLevel             string `json:"analytics_access_level,omitempty" jsonschema:"Override analytics access level (disabled, private, enabled)"`
	PagesAccessLevel                 string `json:"pages_access_level,omitempty" jsonschema:"Override Pages access level (disabled, private, enabled, public)"`
	PackageRegistryAccessLevel       string `json:"package_registry_access_level,omitempty" jsonschema:"Override package registry access level (disabled, private, enabled, public)"`
	ReleasesAccessLevel              string `json:"releases_access_level,omitempty" jsonschema:"Override releases access level (disabled, private, enabled)"`
	EnvironmentsAccessLevel          string `json:"environments_access_level,omitempty" jsonschema:"Override environments access level (disabled, private, enabled)"`
	FeatureFlagsAccessLevel          string `json:"feature_flags_access_level,omitempty" jsonschema:"Override feature flags access level (disabled, private, enabled)"`
	InfrastructureAccessLevel        string `json:"infrastructure_access_level,omitempty" jsonschema:"Override infrastructure access level (disabled, private, enabled)"`
	MonitorAccessLevel               string `json:"monitor_access_level,omitempty" jsonschema:"Override monitor access level (disabled, private, enabled)"`
	RequirementsAccessLevel          string `json:"requirements_access_level,omitempty" tier:"ultimate" jsonschema:"Override requirements access level (disabled, private, enabled)"`
	SecurityAndComplianceAccessLevel string `json:"security_and_compliance_access_level,omitempty" jsonschema:"Override security and compliance access level (disabled, private, enabled)"`
	ModelExperimentsAccessLevel      string `json:"model_experiments_access_level,omitempty" jsonschema:"Override model experiments access level (disabled, private, enabled)"`
	ModelRegistryAccessLevel         string `json:"model_registry_access_level,omitempty" jsonschema:"Override model registry access level (disabled, private, enabled)"`

	SquashOption                              string `json:"squash_option,omitempty" jsonschema:"Override the squash option (never, always, default_on, default_off)"`
	OnlyAllowMergeIfPipelineSucceeds          *bool  `json:"only_allow_merge_if_pipeline_succeeds,omitempty" jsonschema:"Override whether a merge waits for a successful pipeline"`
	OnlyAllowMergeIfAllDiscussionsAreResolved *bool  `json:"only_allow_merge_if_all_discussions_are_resolved,omitempty" jsonschema:"Override whether a merge waits for every discussion to be resolved"`
	AllowMergeOnSkippedPipeline               *bool  `json:"allow_merge_on_skipped_pipeline,omitempty" jsonschema:"Override whether a merge is allowed when the pipeline is skipped"`
	RemoveSourceBranchAfterMerge              *bool  `json:"remove_source_branch_after_merge,omitempty" jsonschema:"Override whether the source branch is removed after a merge by default"`
	AutocloseReferencedIssues                 *bool  `json:"autoclose_referenced_issues,omitempty" jsonschema:"Override whether a merge closes the issues it references"`
	ResolveOutdatedDiffDiscussions            *bool  `json:"resolve_outdated_diff_discussions,omitempty" jsonschema:"Override whether outdated diff discussions are resolved on push"`
	PrintingMergeRequestLinkEnabled           *bool  `json:"printing_merge_request_link_enabled,omitempty" jsonschema:"Override whether a push prints the create-merge-request link"`
	MergeCommitTemplate                       string `json:"merge_commit_template,omitempty" jsonschema:"Override the merge commit message template"`
	SquashCommitTemplate                      string `json:"squash_commit_template,omitempty" jsonschema:"Override the squash commit message template"`
	SuggestionCommitMessage                   string `json:"suggestion_commit_message,omitempty" jsonschema:"Override the default commit message for applied suggestions"`
	ApprovalsBeforeMerge                      *int64 `json:"approvals_before_merge,omitempty" tier:"premium" jsonschema:"Override how many approvals a merge request needs (deprecated: use the merge request approvals API)"`

	ServiceDeskEnabled *bool `json:"service_desk_enabled,omitempty" jsonschema:"Override whether Service Desk is enabled"`
	AutoDevopsEnabled  *bool `json:"auto_devops_enabled,omitempty" jsonschema:"Override whether Auto DevOps is enabled"`

	AutoDevopsDeployStrategy                 string `json:"auto_devops_deploy_strategy,omitempty" jsonschema:"Override the Auto DevOps deploy strategy (continuous, manual, timed_incremental)"`
	AutoCancelPendingPipelines               string `json:"auto_cancel_pending_pipelines,omitempty" jsonschema:"Override whether pending pipelines are auto-canceled (enabled, disabled)"`
	BuildGitStrategy                         string `json:"build_git_strategy,omitempty" jsonschema:"Override the Git strategy of jobs (fetch, clone)"`
	BuildTimeout                             *int64 `json:"build_timeout,omitempty" jsonschema:"Override the job timeout in seconds"`
	ExternalAuthorizationClassificationLabel string `json:"external_authorization_classification_label,omitempty" tier:"premium" jsonschema:"Override the external authorization classification label"`

	// The deprecated toggles GitLab still declares under override_params
	// and the import applies, each sent as the caller gives it.
	IssuesEnabled            *bool `json:"issues_enabled,omitempty" jsonschema:"Override whether issues are enabled (deprecated: use issues_access_level)"`
	MergeRequestsEnabled     *bool `json:"merge_requests_enabled,omitempty" jsonschema:"Override whether merge requests are enabled (deprecated: use merge_requests_access_level)"`
	WikiEnabled              *bool `json:"wiki_enabled,omitempty" jsonschema:"Override whether the wiki is enabled (deprecated: use wiki_access_level)"`
	SnippetsEnabled          *bool `json:"snippets_enabled,omitempty" jsonschema:"Override whether snippets are enabled (deprecated: use snippets_access_level)"`
	ContainerRegistryEnabled *bool `json:"container_registry_enabled,omitempty" jsonschema:"Override whether the container registry is enabled (deprecated: use container_registry_access_level)"`
	PublicBuilds             *bool `json:"public_builds,omitempty" jsonschema:"Override whether pipelines and job logs are public (the import applies this name, not public_jobs)"`
}

// ImportFromFileInput is the input for importing a project from an archive
// file. Fields mirror [gl.ImportFileOptions] 1:1, override_params as the
// nested struct over [gl.CreateProjectOptions] that ImportOverrideParamsInput
// mirrors.
type ImportFromFileInput struct {
	FilePath       string                     `json:"file_path,omitempty" jsonschema:"Canonical path to a local export archive (.tar.gz) under the current working directory, OS temp directory, or GITLAB_MCP_ALLOWED_IMPORT_DIRS. Symlinks are resolved and escapes are rejected. Only one of file_path or content_base64 should be provided."`
	ContentBase64  string                     `json:"content_base64,omitempty" jsonschema:"Base64-encoded export archive content. Only one of file_path or content_base64 should be provided."`
	Namespace      toolutil.StringOrInt       `json:"namespace,omitempty" jsonschema:"Namespace to import the project into, a user or group by its ID or path. GitLab deprecates it for namespace_id and namespace_path, which it reads from 18.7. Send only one of the three, and this one to an older instance. With none, the project goes into the caller's own namespace"`
	NamespaceID    *int64                     `json:"namespace_id,omitempty" jsonschema:"ID of the user or group namespace to import the project into. Needs GitLab 18.7 or later: an older one ignores it and imports into the caller's own namespace, so the call is refused there, and where the version cannot be read. Send namespace instead"`
	NamespacePath  string                     `json:"namespace_path,omitempty" jsonschema:"Full path of the user or group namespace to import the project into, such as my-group/subgroup. Needs GitLab 18.7 or later: an older one ignores it and imports into the caller's own namespace, so the call is refused there, and where the version cannot be read. Send namespace instead"`
	Name           string                     `json:"name,omitempty" jsonschema:"Name for the imported project"`
	Path           string                     `json:"path,omitempty" jsonschema:"URL path for the imported project,required"`
	Overwrite      *bool                      `json:"overwrite,omitempty" jsonschema:"If true, overwrite an existing project with the same path, which replaces it whole. Needs the user's approval: confirm=true once they approve, or an elicitation prompt"`
	OverrideParams *ImportOverrideParamsInput `json:"override_params,omitempty" jsonschema:"Optional project attributes to override on the imported project. GitLab restores the archive's own feature and Auto DevOps settings after applying these, so an access level, an issues, merge requests, wiki, snippets or container registry toggle, auto_devops_enabled or auto_devops_deploy_strategy given here does not stick where the archive carries its own value: set those with project.update once project.import_status says finished"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms overwriting the project that is already at the path, which no call brings back. Pass true only after the user approves that. Only required when overwrite is true. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// ImportStatusOutput is the output for import operations: every key
// lib/api/entities/project_import_status.rb sends. FailedRelations are the
// relations the import could not bring over, at most a hundred, and Stats is
// what a GitHub import has fetched and imported so far, which GitLab sends as
// null for any other import.
type ImportStatusOutput struct {
	toolutil.HintableOutput
	ID                int64                  `json:"id"`
	Description       string                 `json:"description"`
	Name              string                 `json:"name"`
	NameWithNamespace string                 `json:"name_with_namespace"`
	Path              string                 `json:"path"`
	PathWithNamespace string                 `json:"path_with_namespace"`
	CreatedAt         string                 `json:"created_at,omitempty"`
	ImportStatus      string                 `json:"import_status"`
	ImportType        string                 `json:"import_type,omitempty"`
	CorrelationID     string                 `json:"correlation_id,omitempty"`
	ImportError       string                 `json:"import_error,omitempty"`
	FailedRelations   []FailedRelationOutput `json:"failed_relations"`
	Stats             ImportStatsOutput      `json:"stats,omitzero"`
}

// ImportStatsOutput mirrors gl.ProjectImportStats: what a GitHub import has
// fetched and what it has imported so far, per object type. GitLab adds a type
// only once it counts one, so both maps start empty, and they are spelled
// omitzero so that an empty one goes out as the empty map GitLab sent while a
// key it did not send, or an answer with neither, publishes nothing.
type ImportStatsOutput struct {
	Fetched  map[string]int64 `json:"fetched,omitzero"`
	Imported map[string]int64 `json:"imported,omitzero"`
}

// FailedRelationOutput is one relation an import could not bring over, as
// lib/api/entities/project_import_failed_relation.rb renders it: when and
// where it failed, the exception's class, and the relation and line it was
// reading. The entity also exposes exception_message through a block that
// returns nil whatever the relation, so it is never filled and is not
// published.
type FailedRelationOutput struct {
	ID             int64  `json:"id"`
	CreatedAt      string `json:"created_at,omitempty"`
	ExceptionClass string `json:"exception_class"`
	Source         string `json:"source"`
	RelationName   string `json:"relation_name"`
	LineNumber     int64  `json:"line_number"`
}

// importStatusToOutput converts an import's status, failed_relations an empty
// list rather than null when the import lost none, as GitLab sends it.
func importStatusToOutput(s *gl.ImportStatus) ImportStatusOutput {
	out := ImportStatusOutput{
		ID:                s.ID,
		Description:       s.Description,
		Name:              s.Name,
		NameWithNamespace: s.NameWithNamespace,
		Path:              s.Path,
		PathWithNamespace: s.PathWithNamespace,
		CreatedAt:         toolutil.RFC3339Ptr(s.CreatedAt),
		ImportStatus:      s.ImportStatus,
		ImportType:        s.ImportType,
		CorrelationID:     s.CorrelationID,
		ImportError:       s.ImportError,
		FailedRelations:   make([]FailedRelationOutput, len(s.FailedRelations)),
	}
	for i, r := range s.FailedRelations {
		out.FailedRelations[i] = FailedRelationOutput{
			ID:             r.ID,
			CreatedAt:      toolutil.RFC3339Ptr(r.CreatedAt),
			ExceptionClass: r.ExceptionClass,
			Source:         r.Source,
			RelationName:   r.RelationName,
			LineNumber:     r.LineNumber,
		}
	}
	if s.Stats != nil {
		out.Stats = ImportStatsOutput{Fetched: s.Stats.Fetched, Imported: s.Stats.Imported}
	}
	return out
}

// openArchive opens and checks an import archive. It is a variable so a test
// can make the open or the read fail, or the file grow after it was checked.
var openArchive = toolutil.OpenImportArchive

// importTarget names where an import is aimed, for the confirmation: the
// path under the namespace the call names, by whichever of the three
// parameters names it, or the path alone when none does and GitLab uses the
// caller's own namespace. A call that names it more than once is refused, as
// GitLab refuses it.
func importTarget(input ImportFromFileInput) (string, error) {
	named := make([]string, 0, 1)
	if input.Namespace != "" {
		named = append(named, string(input.Namespace))
	}
	if input.NamespaceID != nil {
		named = append(named, strconv.FormatInt(*input.NamespaceID, 10))
	}
	if input.NamespacePath != "" {
		named = append(named, input.NamespacePath)
	}
	if len(named) > 1 {
		return "", errors.New("import_from_file: namespace, namespace_id and namespace_path name the same thing, the namespace to import into; send only one of them")
	}
	return strings.Join(append(named, input.Path), "/"), nil
}

// readsNamespaceIDSinceMajor and readsNamespaceIDSinceMinor are the first
// release whose POST /projects/import reads namespace_id and namespace_path.
const (
	readsNamespaceIDSinceMajor = 18
	readsNamespaceIDSinceMinor = 7
)

// checkNamespaceIsRead refuses namespace_id and namespace_path on an instance
// not known to read them, before anything is confirmed or sent: an older one
// ignores both and imports into the caller's own namespace, where an
// overwrite replaces a project nobody approved. An import that names its
// namespace in namespace, or names none, reads no version.
func checkNamespaceIsRead(ctx context.Context, client *gitlabclient.Client, input ImportFromFileInput) error {
	if input.NamespaceID == nil && input.NamespacePath == "" {
		return nil
	}
	reads, instance := client.RunsRelease(ctx, readsNamespaceIDSinceMajor, readsNamespaceIDSinceMinor)
	if reads {
		return nil
	}
	return fmt.Errorf("import_from_file: nothing was imported: GitLab reads namespace_id and namespace_path from %d.%d, an older one ignores them and imports into the caller's own namespace, and %s. Name the namespace in namespace, which takes its ID or its path on every GitLab",
		readsNamespaceIDSinceMajor, readsNamespaceIDSinceMinor, instance)
}

// ImportFromFile imports a project from an export archive. A namespace the
// instance is not known to read is refused first ([checkNamespaceIsRead]). An
// import that overwrites the project already at its path is then confirmed,
// before the archive is opened, as [toolutil.ConfirmImportOverwrite] describes.
func ImportFromFile(ctx context.Context, client *gitlabclient.Client, input ImportFromFileInput) (ImportStatusOutput, error) {
	hasFilePath := input.FilePath != ""
	hasBase64 := input.ContentBase64 != ""

	if hasFilePath && hasBase64 {
		return ImportStatusOutput{}, toolutil.WrapErrWithMessage("import_from_file", errors.New("provide only one of file_path or content_base64, not both"))
	}
	if !hasFilePath && !hasBase64 {
		return ImportStatusOutput{}, toolutil.WrapErrWithMessage("import_from_file", errors.New("one of file_path or content_base64 is required"))
	}
	overwrite := input.Overwrite != nil && *input.Overwrite
	target, targetErr := importTarget(input)
	if targetErr != nil {
		return ImportStatusOutput{}, targetErr
	}
	if err := checkNamespaceIsRead(ctx, client, input); err != nil {
		return ImportStatusOutput{}, err
	}
	if err := toolutil.ConfirmImportOverwrite(ctx, "import_from_file", overwrite, target); err != nil {
		return ImportStatusOutput{}, err
	}

	// The archive is read as a relation import reads it, under the upload
	// ceiling on both halves (issue 2001): an inline archive is measured
	// before it is decoded, and a file is refused by the size it reports and
	// again by the read that crosses the ceiling.
	archiveReader, closeArchive, err := archiveContent("import_from_file", input.FilePath, input.ContentBase64)
	if err != nil {
		return ImportStatusOutput{}, err
	}
	defer closeArchive()

	opts := &gl.ImportFileOptions{}
	if input.Namespace != "" {
		opts.Namespace = new(string(input.Namespace))
	}
	if input.Name != "" {
		opts.Name = new(input.Name)
	}
	if input.Path != "" {
		opts.Path = new(input.Path)
	}
	if input.Overwrite != nil {
		opts.Overwrite = input.Overwrite
	}
	if op := buildOverrideParams(input.OverrideParams); op != nil {
		opts.OverrideParams = op
	}

	status, _, err := client.GL().ProjectImportExport.ImportFromFile(archiveReader, opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"namespace_id": input.NamespaceID, "namespace_path": input.NamespacePath}))
	// client-go copies the archive into the body it builds before sending
	// anything, so a file that grew past the ceiling after it was checked
	// fails that copy and nothing reaches GitLab.
	if tooLarge := (toolutil.ArchiveTooLargeError{}); errors.As(err, &tooLarge) {
		return ImportStatusOutput{}, fmt.Errorf("import_from_file: %w", err)
	}
	if err != nil {
		return ImportStatusOutput{}, toolutil.WrapErrWithStatusHint("import_from_file", err, http.StatusBadRequest,
			"archive must be a valid GitLab project export (.tar.gz from project.export_download); namespace must exist and you need create-project permission there; path must be unique unless overwrite=true")
	}
	return importStatusToOutput(status), nil
}

// ---------------------------------------------------------------------------
// Import Status
// ---------------------------------------------------------------------------.

// GetImportStatusInput is the input for getting import status.
type GetImportStatusInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// GetImportStatus returns the import status of a project.
func GetImportStatus(ctx context.Context, client *gitlabclient.Client, input GetImportStatusInput) (ImportStatusOutput, error) {
	status, _, err := client.GL().ProjectImportExport.ImportStatus(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		return ImportStatusOutput{}, toolutil.WrapErrWithStatusHint("import_status", err, http.StatusNotFound,
			"verify project_id with project.get; status values: none, scheduled, started, finished, failed; check import_error field for failure reasons")
	}
	return importStatusToOutput(status), nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------.

// buildOverrideParams maps [ImportOverrideParamsInput] onto the SDK's
// [gl.CreateProjectOptions] used by [gl.ImportFileOptions.OverrideParams].
// It returns nil when no override field is set so the API receives no
// override_params payload.
func buildOverrideParams(in *ImportOverrideParamsInput) *gl.CreateProjectOptions {
	if in == nil {
		return nil
	}
	opts := &gl.CreateProjectOptions{
		Description:          optionalString(in.Description),
		RequestAccessEnabled: in.RequestAccessEnabled,
		SharedRunnersEnabled: in.SharedRunnersEnabled,
	}
	if in.Visibility != "" {
		opts.Visibility = new(gl.VisibilityValue(in.Visibility))
	}
	applyOverrideAccessLevels(opts, in)
	applyOverrideMergeSettings(opts, in)
	applyOverrideFeatureSettings(opts, in)
	applyOverrideDeprecatedToggles(opts, in)
	if *opts == (gl.CreateProjectOptions{}) {
		return nil
	}
	return opts
}

// applyOverrideAccessLevels sets the feature access levels an override names.
func applyOverrideAccessLevels(opts *gl.CreateProjectOptions, in *ImportOverrideParamsInput) {
	opts.IssuesAccessLevel = accessLevel(in.IssuesAccessLevel)
	opts.MergeRequestsAccessLevel = accessLevel(in.MergeRequestsAccessLevel)
	opts.WikiAccessLevel = accessLevel(in.WikiAccessLevel)
	opts.BuildsAccessLevel = accessLevel(in.BuildsAccessLevel)
	opts.SnippetsAccessLevel = accessLevel(in.SnippetsAccessLevel)
	opts.ContainerRegistryAccessLevel = accessLevel(in.ContainerRegistryAccessLevel)
	opts.RepositoryAccessLevel = accessLevel(in.RepositoryAccessLevel)
	opts.ForkingAccessLevel = accessLevel(in.ForkingAccessLevel)
	opts.AnalyticsAccessLevel = accessLevel(in.AnalyticsAccessLevel)
	opts.PagesAccessLevel = accessLevel(in.PagesAccessLevel)
	opts.PackageRegistryAccessLevel = accessLevel(in.PackageRegistryAccessLevel)
	opts.ReleasesAccessLevel = accessLevel(in.ReleasesAccessLevel)
	opts.EnvironmentsAccessLevel = accessLevel(in.EnvironmentsAccessLevel)
	opts.FeatureFlagsAccessLevel = accessLevel(in.FeatureFlagsAccessLevel)
	opts.InfrastructureAccessLevel = accessLevel(in.InfrastructureAccessLevel)
	opts.MonitorAccessLevel = accessLevel(in.MonitorAccessLevel)
	opts.RequirementsAccessLevel = accessLevel(in.RequirementsAccessLevel)
	opts.SecurityAndComplianceAccessLevel = accessLevel(in.SecurityAndComplianceAccessLevel)
	opts.ModelExperimentsAccessLevel = accessLevel(in.ModelExperimentsAccessLevel)
	opts.ModelRegistryAccessLevel = accessLevel(in.ModelRegistryAccessLevel)
}

// applyOverrideMergeSettings sets the merge request settings an override
// names.
func applyOverrideMergeSettings(opts *gl.CreateProjectOptions, in *ImportOverrideParamsInput) {
	if in.MergeMethod != "" {
		opts.MergeMethod = new(gl.MergeMethodValue(in.MergeMethod))
	}
	if in.SquashOption != "" {
		opts.SquashOption = new(gl.SquashOptionValue(in.SquashOption))
	}
	opts.OnlyAllowMergeIfPipelineSucceeds = in.OnlyAllowMergeIfPipelineSucceeds
	opts.OnlyAllowMergeIfAllDiscussionsAreResolved = in.OnlyAllowMergeIfAllDiscussionsAreResolved
	opts.AllowMergeOnSkippedPipeline = in.AllowMergeOnSkippedPipeline
	opts.RemoveSourceBranchAfterMerge = in.RemoveSourceBranchAfterMerge
	opts.AutocloseReferencedIssues = in.AutocloseReferencedIssues
	opts.ResolveOutdatedDiffDiscussions = in.ResolveOutdatedDiffDiscussions
	opts.PrintingMergeRequestLinkEnabled = in.PrintingMergeRequestLinkEnabled
	opts.MergeCommitTemplate = optionalString(in.MergeCommitTemplate)
	opts.SquashCommitTemplate = optionalString(in.SquashCommitTemplate)
	opts.SuggestionCommitMessage = optionalString(in.SuggestionCommitMessage)
	opts.ApprovalsBeforeMerge = in.ApprovalsBeforeMerge //nolint:staticcheck // 1:1 with the param GitLab declares under override_params; the approvals API is its replacement.
}

// applyOverrideFeatureSettings sets the feature and CI/CD settings an
// override names.
func applyOverrideFeatureSettings(opts *gl.CreateProjectOptions, in *ImportOverrideParamsInput) {
	opts.ServiceDeskEnabled = in.ServiceDeskEnabled
	opts.AutoDevopsEnabled = in.AutoDevopsEnabled
	opts.AutoDevopsDeployStrategy = optionalString(in.AutoDevopsDeployStrategy)
	opts.AutoCancelPendingPipelines = optionalString(in.AutoCancelPendingPipelines)
	opts.BuildGitStrategy = optionalString(in.BuildGitStrategy)
	opts.BuildTimeout = in.BuildTimeout
	opts.ExternalAuthorizationClassificationLabel = optionalString(in.ExternalAuthorizationClassificationLabel)
}

// applyOverrideDeprecatedToggles sets the deprecated toggles GitLab still
// declares under override_params and the import applies, each as the caller
// gave it.
func applyOverrideDeprecatedToggles(opts *gl.CreateProjectOptions, in *ImportOverrideParamsInput) {
	opts.IssuesEnabled = in.IssuesEnabled                       //nolint:staticcheck // 1:1 with the declared param; prefer issues_access_level.
	opts.MergeRequestsEnabled = in.MergeRequestsEnabled         //nolint:staticcheck // 1:1 with the declared param; prefer merge_requests_access_level.
	opts.WikiEnabled = in.WikiEnabled                           //nolint:staticcheck // 1:1 with the declared param; prefer wiki_access_level.
	opts.SnippetsEnabled = in.SnippetsEnabled                   //nolint:staticcheck // 1:1 with the declared param; prefer snippets_access_level.
	opts.ContainerRegistryEnabled = in.ContainerRegistryEnabled //nolint:staticcheck // 1:1 with the declared param; prefer container_registry_access_level.
	opts.PublicBuilds = in.PublicBuilds                         //nolint:staticcheck // 1:1 with the declared param, the name the import applies.
}

// optionalString returns a pointer to s, or nil for the empty string so an
// override left out is not sent.
func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return new(s)
}

// accessLevel returns s as an access level, or nil for the empty string.
func accessLevel(s string) *gl.AccessControlValue {
	if s == "" {
		return nil
	}
	return new(gl.AccessControlValue(s))
}

// ---------------------------------------------------------------------------
// Markdown formatters
// ---------------------------------------------------------------------------.
