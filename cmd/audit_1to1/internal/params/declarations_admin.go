// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// adminDeclarations answers the findings of lot L10 of issue 1599, on the
// routes the actions of the instance administration packages reach:
// sidekiq, billingadmin, planlimits, dbmigrations, usagedata, features, geo,
// systemhooks, the two applications packages, experiments, activecontext,
// datamanagement, organizations, namespaces, projectstoragemoves,
// projecttemplates and topics. paramDeclarations appends it after its own
// rows, in the order lotDeclarations names the lots.
//
// Every row is an upstream one: a param GitLab 19.7.0 declares on a route
// these actions reach that the client-go option struct the action hands its
// request does not model, so no input can offer it until client-go does and
// the row goes stale the day it is modeled.
func adminDeclarations() []paramDeclaration {
	var declared []paramDeclaration
	upstream := func(route, reason string, params ...string) {
		for _, param := range params {
			declared = append(declared, paramDeclaration{Route: route, Param: param, Category: categoryUpstream, Reason: reason})
		}
	}
	upstream("PUT /application/plan_limits",
		"lib/api/admin/plan_limits.rb declares these limits on the update and ChangePlanLimitOptions models none of them",
		"ci_group_variables_count", "ci_job_variables_count", "ci_pipeline_inputs_count",
		"ci_pipeline_schedule_variables_count", "ci_pipeline_variables_count", "ci_project_variables_count",
		"ci_variable_file_value_size", "ci_variable_value_size", "draft_notes_per_merge_request",
		"git_egress_bytes_per_month", "git_egress_limit_mode", "integration_executions", "integration_executions_datadog", "organization_hooks",
		"swift_max_file_size")
	const reasonGeoSite = "ee/lib/api/geo_sites.rb declares these settings on a site's create and edit, " +
		"and CreateGeoSitesOptions and EditGeoSiteOptions model none of them"
	upstream("POST /geo_sites", reasonGeoSite,
		"blob_download_timeout", "checksum_mismatch_report_threshold", "checksum_mismatch_self_heal_cooldown_minutes",
		"selective_sync_organization_ids")
	upstream("PUT /geo_sites/:id", reasonGeoSite,
		"blob_download_timeout", "checksum_mismatch_report_threshold", "checksum_mismatch_self_heal_cooldown_minutes",
		"selective_sync_organization_ids")
	upstream("PUT /geo_sites/:id",
		"ee/lib/api/geo_sites.rb declares sync_object_storage on a site's edit as on its create, "+
			"and EditGeoSiteOptions lacks the field CreateGeoSitesOptions carries",
		"sync_object_storage")
	upstream("GET /geo_sites/:id/status",
		"ee/lib/api/geo_sites.rb declares refresh on a site's status, and GeoSitesService.GetStatusOfGeoSite takes no options",
		"refresh")
	const reasonHookArrays = "lib/api/helpers/web_hooks_helpers.rb declares url_variables and custom_headers on a system " +
		"hook's create and edit, and AddHookOptions and EditHookOptions model neither; " +
		"admin.system_hook_set_url_variable and admin.system_hook_set_custom_header write them one at a time"
	upstream("POST /hooks", reasonHookArrays, "custom_headers", "url_variables")
	upstream("PUT /hooks/:hook_id", reasonHookArrays, "custom_headers", "url_variables")
	const reasonHookLogging = "lib/api/system_hooks.rb declares which deliveries a system hook records, from GitLab 19.7, " +
		"on its create and edit, and AddHookOptions and EditHookOptions model neither param"
	upstream("POST /hooks", reasonHookLogging, "log_failed_deliveries", "log_successful_deliveries")
	upstream("PUT /hooks/:hook_id", reasonHookLogging, "log_failed_deliveries", "log_successful_deliveries")
	upstream("GET /usage_data/metric_definitions",
		"lib/api/usage_data.rb declares include_paths on the metric definitions, "+
			"and UsageDataService.GetMetricDefinitionsAsYAML takes no options",
		"include_paths")
	const reasonTrackProjectPath = "lib/api/helpers/usage_data_helpers.rb declares project_path beside project_id on a tracked " +
		"event, and TrackEventOptions models project_id alone"
	upstream("POST /usage_data/track_event", reasonTrackProjectPath, "project_path")
	upstream("POST /usage_data/track_events", reasonTrackProjectPath, "events[project_path]")
	upstream("POST /features/:name",
		"lib/api/features.rb declares the organization, runner and endpoint gates on a flag's set, "+
			"and SetFeatureFlagOptions models none of them",
		"endpoint", "organization", "runner")
	upstream("GET /namespaces",
		"lib/api/namespaces.rb declares full_path_search and ee/lib/ee/api/namespaces.rb requested_hosted_plan on the list, "+
			"and ListNamespacesOptions models neither",
		"full_path_search", "requested_hosted_plan")
	upstream("GET /projects/:id/templates/:type/:name",
		"lib/api/project_templates.rb declares source_template_project_id, and project and fullname for a license's "+
			"placeholders, on a template's read, and ProjectTemplatesService.GetProjectTemplate takes no options",
		"fullname", "project", "source_template_project_id")
	upstream("POST /applications",
		"lib/api/applications.rb takes the granular_scopes of lib/api/helpers/authz/granular_scopes_helpers.rb on an "+
			"instance application's create, and CreateApplicationOptions does not model it",
		"granular_scopes")
	return declared
}
