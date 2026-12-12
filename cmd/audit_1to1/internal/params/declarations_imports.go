// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// The imports of a project export archive that take override_params: from an
// uploaded file, from a URL and from an S3 bucket.
const (
	routeProjectFileImport     = "POST /projects/import"
	routeProjectRemoteImport   = "POST /projects/remote-import"
	routeProjectRemoteImportS3 = "POST /projects/remote-import-s3"
)

// projectImportRoutes are the three imports of a project export archive.
var projectImportRoutes = []string{routeProjectFileImport, routeProjectRemoteImport, routeProjectRemoteImportS3}

// importsDeclarations answers the findings of lot L03 of issue 1599, the
// imports and exports: of a project's archive, of a group or project migrated
// directly or offline, and of a repository imported from another service.
// paramDeclarations appends it after its own rows, in the order
// lotDeclarations names the lots.
func importsDeclarations() []paramDeclaration {
	// Reasons shared by more than one declaration. They are local so the
	// coverage profile, which marks function bodies only, sees them.
	const (
		reasonImportNotRestored = "the import's tree restorer merges override_params into the archive's project attributes " +
			"and keeps only those lib/gitlab/import_export/project/import_export.yml permits for a project " +
			"(Gitlab::ImportExport::AttributesPermitter, through Group::RelationTreeRestorer#filter_attributes), " +
			"and this key is not among them, so the import drops it"
		reasonImportNotAssignable = "lib/gitlab/import_export/project/import_export.yml permits this key for a project, " +
			"and Group::RelationTreeRestorer#update_params! hands it to Project#assign_attributes, which cannot take it: " +
			"topics is the has_many :topics association with Projects::Topic (app/models/project.rb), which a list of names " +
			"does not fill, and the project has no jobs_enabled writer (lib/api/projects.rb renames it to builds_enabled for " +
			"the create and the edit alone), so either one raises, the restore fails and the import with it"
		reasonFileImportNamespace = "lib/api/project_import.rb declares namespace_id and namespace_path beside the deprecated " +
			"namespace among the namespace_params of POST /projects/import, and ImportFileOptions models namespace alone, " +
			"so project.import_from_file places the project through namespace, which GitLab still reads " +
			"(import_target_namespace); the two remote imports send both beside ImportFileOptions"
	)
	// The three imports of an export archive, from a file, from a URL and from
	// an S3 bucket, hand override_params to the same tree restorer, and the
	// keys it drops are declared on each import that reports them. One
	// CreateProjectOptions models is reported where no recorded request carries
	// it: the file import sends each key as a form field of its own, which the
	// request record names, and a remote import nests override_params in its
	// JSON body, so a recorded override_params covers every key the struct
	// models there. The inventory records the S3 import's override_params once
	// it is regenerated from the test that sends them, and the S3 import then
	// leaves these declarations nothing to answer, as the URL import does.
	modeledKeyRoutes := []string{routeProjectFileImport, routeProjectRemoteImportS3}
	var declared []paramDeclaration
	declare := func(routes []string, reason string, keys ...string) {
		for _, key := range keys {
			for _, route := range routes {
				declared = append(declared, paramDeclaration{
					Route: route, Param: "override_params[" + key + "]", Category: categoryDeclaredNotApplied, Reason: reason,
				})
			}
		}
	}
	declare(projectImportRoutes, reasonImportNotRestored,
		"auto_duo_code_review_enabled", "avatar", "duo_code_review_decisions_enabled",
		"duo_code_review_default_depth", "duo_code_review_depth_allowed",
		"duo_dependency_bump_breaking_changes_enabled", "duo_remote_flows_enabled", "duo_sast_fp_detection_enabled",
		"duo_sast_vr_workflow_enabled", "duo_secret_detection_fp_enabled", "mr_default_target_self",
		"prevent_merge_without_jira_issue", "show_diff_preview_in_email", "spp_repository_pipeline_access",
		"warn_about_potentially_unwanted_characters",
	)
	declare(modeledKeyRoutes, reasonImportNotRestored,
		"ci_config_path", "cicd_catalog_enabled", "container_expiration_policy_attributes", "emails_disabled", "emails_enabled",
		"enforce_auth_checks_on_uploads", "group_runners_enabled", "issue_branch_template", "lfs_enabled",
		"merge_request_title_regex", "merge_request_title_regex_description", "mirror", "mirror_trigger_builds",
		"mr_default_title_template", "only_allow_merge_if_all_status_checks_passed", "packages_enabled", "public_jobs",
		"repository_storage", "resource_group_default_process_mode", "show_default_award_emojis", "tag_list",
	)
	declare(modeledKeyRoutes, reasonImportNotAssignable, "jobs_enabled", "topics")
	for _, param := range []string{"namespace_id", "namespace_path"} {
		declared = append(declared, paramDeclaration{Route: routeProjectFileImport, Param: param, Category: categoryUpstream, Reason: reasonFileImportNamespace})
	}
	return append(declared,
		paramDeclaration{
			Route: "POST /projects/:id/export", Param: "excluded_relations", Category: categoryUpstream,
			Reason: "lib/api/project_export.rb takes excluded_relations, the relations an export leaves out (refusing one " +
				"it does not know with 400), and ScheduleExportOptions models only description and upload, " +
				"so project.export_schedule exports every relation",
		},
		paramDeclaration{
			Route: "POST /bulk_imports", Param: "entities[destination_name]", Category: categoryUpstream,
			Reason: "lib/api/bulk_imports.rb declares destination_name as the deprecated spelling of destination_slug, " +
				"mutually exclusive with it, and copies it into destination_slug before the import reads either; " +
				"BulkImportStartMigrationEntity models destination_slug alone, which admin.bulk_import_start offers",
		},
		paramDeclaration{
			Route: "POST /import/github", Param: "pagination_limit", Category: categoryUpstream,
			Reason: "lib/api/import_github.rb takes pagination_limit, the page size the importer asks GitHub for " +
				"(Import::GithubService hands it to Gitlab::GithubImport::Settings), and ImportRepositoryFromGitHubOptions " +
				"does not model it, so admin.import_github imports with GitLab's default page size",
		},
	)
}
