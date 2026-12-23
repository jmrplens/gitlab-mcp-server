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
// Every row names a param GitLab 19.7.0 declares on a route these actions
// reach that the client-go option struct the action hands its request does not
// model. The awaiting ones are offered all the same, and the upstream ones by
// no input; either goes stale the day client-go models the param.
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
	geoSettings := []string{
		"blob_download_timeout", "checksum_mismatch_report_threshold", "checksum_mismatch_self_heal_cooldown_minutes",
		"selective_sync_organization_ids",
	}
	declared = append(declared, awaiting("POST /geo_sites", reasonGeoSite, geoSettings...)...)
	declared = append(declared, awaiting("PUT /geo_sites/:id", reasonGeoSite, geoSettings...)...)
	declared = append(declared, awaiting("PUT /geo_sites/:id",
		"ee/lib/api/geo_sites.rb declares sync_object_storage on a site's edit as on its create, "+
			"and EditGeoSiteOptions lacks the field CreateGeoSitesOptions carries",
		"sync_object_storage")...)
	declared = append(declared, paramDeclaration{
		Route: "GET /geo_sites/:id/status", Param: "refresh", Category: categoryDeclaredNotApplied,
		Reason: "ee/lib/api/geo_sites.rb:216 declares refresh on a site's status, and its handler answers geo_site_status " +
			"(lines 169-172, at v19.7.0-ee), which reads GeoNodeStatus.fast_current_node_status for the current site and the " +
			"stored status for any other, and no param, so a request naming it is answered the same",
	})
	const reasonHook = "lib/api/system_hooks.rb declares url_variables and custom_headers " +
		"(lib/api/helpers/web_hooks_helpers.rb) and which deliveries the hook records, from GitLab 19.7, on a system hook's " +
		"create and edit, and AddHookOptions and EditHookOptions model none of them"
	hookParams := []string{"custom_headers", "log_failed_deliveries", "log_successful_deliveries", "url_variables"}
	declared = append(declared, awaiting("POST /hooks", reasonHook, hookParams...)...)
	declared = append(declared, awaiting("PUT /hooks/:hook_id", reasonHook, hookParams...)...)
	declared = append(declared, awaiting("GET /usage_data/metric_definitions",
		"lib/api/usage_data.rb declares include_paths on the metric definitions, "+
			"and UsageDataService.GetMetricDefinitionsAsYAML takes no options",
		"include_paths")...)
	const reasonTrackProjectPath = "lib/api/helpers/usage_data_helpers.rb declares project_path beside project_id on a tracked " +
		"event, and TrackEventOptions models project_id alone"
	declared = append(declared, awaiting("POST /usage_data/track_event", reasonTrackProjectPath, "project_path")...)
	declared = append(declared, awaiting("POST /usage_data/track_events", reasonTrackProjectPath, "events[project_path]")...)
	declared = append(declared, awaiting("POST /features/:name",
		"lib/api/features.rb declares the organization, runner and endpoint gates on a flag's set, "+
			"and SetFeatureFlagOptions models none of them",
		"endpoint", "organization", "runner")...)
	declared = append(declared, awaiting("GET /namespaces",
		"lib/api/namespaces.rb declares full_path_search and ee/lib/ee/api/namespaces.rb requested_hosted_plan on the list, "+
			"ListNamespacesOptions models neither, and SearchNamespace, which sends the same route, takes the text alone",
		"full_path_search", "requested_hosted_plan")...)
	declared = append(declared, awaiting("GET /projects/:id/templates/:type/:name",
		"lib/api/project_templates.rb declares source_template_project_id, and project and fullname for a license's "+
			"placeholders, on a template's read, and ProjectTemplatesService.GetProjectTemplate takes no options",
		"fullname", "project", "source_template_project_id")...)
	return append(declared, awaiting("POST /applications",
		"lib/api/applications.rb takes the granular_scopes of lib/api/helpers/authz/granular_scopes_helpers.rb on an "+
			"instance application's create, and CreateApplicationOptions does not model it",
		"granular_scopes")...)
}
