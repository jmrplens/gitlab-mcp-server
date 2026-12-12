// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// settingsDeclarations answers the findings of lot L01 of issue 1599, on the
// routes the actions of internal/tools/settings reach. paramDeclarations
// appends it after its own rows, in the order lotDeclarations names the lots.
func settingsDeclarations() []paramDeclaration {
	const (
		reasonUnmodeledSettings = "UpdateSettingsOptions lacks this application setting (issue 1598), and admin.settings_update's " +
			"map refuses a key that struct does not model, so no input can send it"
		reasonUnmodeledSettingsAlias = "UpdateSettingsOptions lacks this legacy alias, which lib/api/settings.rb declares mutually " +
			"exclusive with password_authentication_enabled_for_web and renames to it before the update; the struct models that " +
			"setting and admin.settings_update's map sends it, so the alias adds nothing an input could not already set"
		reasonSettingsNoAttribute = "lib/api/settings.rb:278 at v19.6.1-ee declares bulk_import_max_download_file, and nothing " +
			"can take it: ApplicationSetting has no such column, attribute or writer (the setting is bulk_import_max_download_file_size, " +
			"which UpdateSettingsOptions models), so ApplicationSettings::UpdateService#update_settings hands it to assign_attributes, " +
			"which raises ActiveModel::UnknownAttributeError, and GitLab's settings_spec.rb lists it among the declared params " +
			"optional_attributes lacks"
		route = "PUT /application/settings"
	)
	var declared []paramDeclaration
	for _, param := range settingsUnmodeledParams() {
		declared = append(declared, paramDeclaration{Route: route, Param: param, Category: categoryUpstream, Reason: reasonUnmodeledSettings})
	}
	for _, param := range []string{"password_authentication_enabled", "signin_enabled"} {
		declared = append(declared, paramDeclaration{Route: route, Param: param, Category: categoryUpstream, Reason: reasonUnmodeledSettingsAlias})
	}
	return append(declared, paramDeclaration{
		Route: route, Param: "bulk_import_max_download_file",
		Category: categoryDeclaredNotApplied, Reason: reasonSettingsNoAttribute,
	})
}

// settingsUnmodeledParams names, sorted, every param PUT /application/settings
// declares in the live record that client-go's UpdateSettingsOptions does not
// model (issue 1598 tracks them on the client-go side). admin.settings_update
// takes the settings as one map, refuses a key that struct lacks and decodes
// the rest into it, so none of these can be sent, and the map-input
// declaration of the route, which answers only what the struct models, does
// not answer them. Each is named rather than covered by a wildcard so that
// its declaration goes stale the day client-go models it, and a re-pin of the
// live record that adds a setting is a finding until it is declared here.
// It leaves out what settingsDeclarations declares apart: the two legacy
// aliases of password_authentication_enabled_for_web, and
// bulk_import_max_download_file, which no setting takes.
func settingsUnmodeledParams() []string {
	return []string{
		"active_context_pause_indexing", "ai_audit_events_streaming_enabled",
		"allow_application_default_credentials_for_offline_transfer", "allow_bypass_placeholder_confirmation",
		"allow_contribution_mapping_to_admins", "allow_deploy_tokens_and_keys_with_external_authn",
		"allow_possible_spam", "allow_s3_compatible_storage_for_offline_transfer",
		"allow_top_level_group_owners_to_create_service_accounts", "authn_data_retention_cleanup_enabled",
		"auto_duo_code_review_enabled", "auto_duo_code_review_on_push_enabled",
		"background_operations_max_jobs", "block_jwt_for_reclaimed_paths", "budget_cap_update_per_day_limit",
		"budget_cap_update_per_hour_limit", "budget_cap_update_per_minute_limit",
		"built_in_project_templates_enabled",
		"ci_cd_catalog_projects_allowlist", "ci_cd_catalog_projects_allowlist_raw",
		"ci_delete_pipelines_in_seconds_limit_human_readable", "ci_job_telemetry_sampling_rate",
		"ci_job_trace_update_interval", "ci_job_trace_update_interval_when_being_watched",
		"ci_lint_api_require_authentication", "ci_max_caches_per_job", "ci_max_runner_managers_per_runner",
		"ci_partitions_in_seconds_limit", "ci_partitions_in_seconds_limit_human_readable",
		"ci_runner_manager_cap_cleanup_backlog_limit", "ci_runner_manager_cap_deletions_per_run",
		"ci_runner_manager_creation_ceiling", "ci_stale_runner_managers_cleanup_backlog_limit",
		"ci_stale_runner_managers_cleanup_deletions_per_run", "ci_telemetry_otel_endpoint",
		"code_dropdown_custom_clients", "code_suggestions_api_rate_limit", "create_organization_api_limit",
		"credits_usage_per_day_limit", "credits_usage_per_hour_limit", "credits_usage_per_minute_limit",
		"cross_reference_checks_limit", "cube_api_base_url", "cube_api_key",
		"deactivation_email_additional_text", "default_dark_syntax_highlighting_theme",
		"default_remove_source_branch_after_merge", "default_search_scope", "delay_user_account_self_deletion",
		"deny_all_requests_except_allowed", "dependency_firewall_policies_per_configuration_limit",
		"dependency_management_settings", "dependency_scanning_sbom_scan_api_download_limit",
		"dependency_scanning_sbom_scan_api_upload_limit", "description_and_note_max_size", "diff_max_commits",
		"diff_max_versions", "disable_invite_members", "disabled_direct_code_suggestions",
		"discussions_resolve_limit", "display_gitlab_credits_user_data", "domain_allowlist_raw",
		"domain_denylist_raw", "draft_notes_create_limit", "duo_agent_platform_enabled",
		"duo_auto_mode_availability", "duo_auto_mode_enabled", "duo_availability", "duo_chat_expiration_column",
		"duo_chat_expiration_days", "duo_cli_enabled", "duo_code_review_decisions_enabled",
		"duo_code_review_default_depth", "duo_code_review_depth_allowed", "duo_custom_agents_availability",
		"duo_custom_agents_enabled", "duo_custom_flows_availability", "duo_custom_flows_enabled",
		"duo_external_agents_availability", "duo_external_agents_enabled",
		"duo_foundational_flows_availability", "duo_foundational_flows_enabled", "duo_namespace_access_rules",
		"duo_remote_flows_availability", "duo_remote_flows_enabled", "duo_scheduled_automations_availability",
		"duo_scheduled_automations_enabled", "duo_template_project_id", "duo_token_usage_tracking_enabled",
		"duo_workflow_file_attachments_enabled", "duo_workflow_oauth_application_id",
		"duo_workflows_default_image_registry", "dynamic_client_registration_enabled",
		"elastic_migration_worker_enabled", "elasticsearch_advanced_search_pause_indexing",
		"elasticsearch_aws_role_arn", "elasticsearch_client_adapter", "elasticsearch_code_scope",
		"elasticsearch_indexing_timeout_minutes", "email_otp_enabled", "enable_language_server_restrictions",
		"enable_member_promotion_management", "enabled_expanded_logging",
		"enforce_email_subaddress_restrictions", "enforce_granular_tokens", "enforce_pipl_compliance",
		"environment_delete_rows_limit_per_user", "epic_move_list_limit", "error_tracking_api_url",
		"error_tracking_enabled", "feature_flag_user_list_write_bytes_limit_per_user",
		"fetch_observability_alerts_from_cloud", "force_pages_access_control",
		"foundational_agents_default_enabled", "foundational_agents_statuses", "git_push_per_project_limit",
		"github_gists_import_limit", "gitlab_product_usage_data_enabled",
		"gitlab_shell_operation_per_actor_limit", "global_search_block_anonymous_searches_enabled",
		"global_search_code_enabled", "global_search_commits_enabled", "global_search_groups_enabled",
		"global_search_limited_indexing_enabled", "global_search_merge_requests_enabled",
		"global_search_snippet_titles_enabled", "global_search_users_enabled", "global_search_wiki_enabled",
		"global_search_work_items_enabled", "glql_db_seconds_per_ip_limit", "glql_db_seconds_per_query_limit",
		"glql_db_seconds_per_user_limit", "glql_duo_db_seconds_per_user_limit",
		"granular_tokens_enforced_after", "group_api_limit", "group_archive_unarchive_api_limit",
		"group_create_limit", "group_hooks_create_limit", "group_invited_groups_api_limit",
		"group_projects_api_limit", "group_relations_export_download_limit", "group_relations_export_limit",
		"group_shared_groups_api_limit", "groups_api_limit", "helm_max_packages_count",
		"iframe_rendering_allowlist", "iframe_rendering_allowlist_raw", "iframe_rendering_enabled",
		"insights_query_limit", "instance_level_ai_beta_features_enabled", "instance_token_prefix",
		"invitation_flow_enforcement", "ipv6_rate_limit_prefix_length", "issuable_csv_import_limit",
		"jira_connect_additional_audience_url", "jira_connect_domain_allowlist",
		"jira_connect_domain_allowlist_raw", "jira_forge_app_id", "job_cancel_limit_per_user_project",
		"job_erase_limit_per_user_project", "kroki_diagram_proxy_enabled", "label_delete_limit",
		"lock_built_in_project_templates_enabled", "lock_duo_custom_agents_enabled",
		"lock_duo_custom_flows_enabled", "lock_duo_external_agents_enabled", "lock_duo_remote_flows_enabled",
		"lock_duo_scheduled_automations_enabled", "lock_model_prompt_cache_enabled",
		"lock_require_sha_for_merge", "lock_resource_access_token_notify_inherited",
		"logging_field_dual_emit_target", "logging_field_schema_version", "make_profile_private",
		"markdown_upload_limit_megabytes_per_day", "math_rendering_limits_enabled",
		"max_artifacts_content_include_size", "max_github_response_json_value_count",
		"max_http_decompressed_size", "max_http_response_csv_structural_chars", "max_http_response_json_depth",
		"max_http_response_json_structural_chars", "max_http_response_xml_structural_chars",
		"max_pages_custom_domains_per_project", "mcp_server_enabled", "members_delete_limit",
		"merge_request_diff_resources_request_limit", "merge_request_diffs_page_request_limit",
		"merge_requests_create_limit", "merge_requests_rebase_limit", "merge_train_removal_limit_per_user",
		"milestone_destroy_limit", "minimum_language_server_version", "model_prompt_cache_enabled",
		"namespace_aggregation_schedule_lease_duration_in_seconds", "notes_create_limit_allowlist_raw",
		"oauth_access_token_expires_in", "observability_backend_ssl_verification_enabled",
		"offline_transfer_exports_enabled", "offline_transfer_imports_enabled",
		"orbit_auto_index_root_namespace", "orbit_dap_enabled_by_default", "orbit_indexing_status_limit",
		"orbit_item_counts_limit", "orbit_query_limit", "orbit_rate_limit_allowlist_raw",
		"organization_cluster_agent_authorization_enabled", "pages_deployments_api_limit",
		"pages_domain_create_limit", "pages_domain_verify_limit",
		"pages_extra_deployments_default_expiry_seconds",
		"pg_ash_sample_interval_seconds", "pg_ash_sampling_enabled", "pipeline_delete_limit_per_user_project",
		"pipeline_execution_policies_per_configuration_limit", "pipeline_schedule_management_limit_per_user",
		"pipeline_trigger_management_limit_per_user", "plantuml_diagram_proxy_enabled",
		"policy_store_experiment_enabled", "product_analytics_configurator_connection_string",
		"product_analytics_data_collector_host", "product_analytics_enabled", "project_api_limit",
		"project_create_limit", "project_hooks_create_limit", "project_invited_groups_api_limit",
		"project_members_api_limit", "project_relations_export_download_limit",
		"project_relations_export_limit", "project_repositories_archive_limit",
		"project_repositories_archive_unauthenticated_limit", "project_repositories_blame_limit",
		"project_repositories_blame_unauthenticated_limit", "project_repositories_blobs_batch_limit",
		"project_repository_commits_api_limit", "projects_api_limit", "protected_branch_write_limit",
		"protected_paths_for_get_request_raw", "protected_paths_raw", "reindexing_minimum_index_size",
		"reindexing_minimum_relative_bloat_size", "relation_export_batch_size",
		"release_evidence_collections_limit_per_user", "release_evidence_max_size_bytes",
		"release_writes_limit_per_project", "release_writes_limit_per_user",
		"require_email_verification_on_account_locked", "require_sha_for_merge",
		"resource_access_token_notify_inherited", "resource_usage_limits", "root_moved_permanently_redirection",
		"rubygems_package_requests_forwarding", "runner_job_list_completed_statuses_limit_per_user",
		"runner_job_list_project_filtered_limit_per_user", "runner_manager_creation_limit",
		"runner_manager_list_limit_per_user", "scan_execution_policies_per_configuration_limit",
		"secret_detection_service_auth_token", "secret_detection_service_url",
		"security_mr_report_cache_lifetime_minutes", "security_scan_stale_after_days",
		"sentry_clientside_traces_sample_rate", "show_migrate_from_jenkins_banner", "sidekiq_timezone_override",
		"sign_in_restrictions", "subscription_usage_per_day_limit",
		"subscription_usage_per_hour_limit", "subscription_usage_per_minute_limit", "system_hooks_create_limit",
		"terraform_state_encryption_enabled", "todos_list_api_limit", "tool_approval_for_session_availability",
		"tool_approval_for_session_enabled", "top_level_group_creation_enabled",
		"usage_ping_generation_enabled", "use_nats_for_audit_streaming", "user_contributed_projects_api_limit",
		"user_projects_api_limit", "user_starred_projects_api_limit", "vac_project_ids_raw",
		"vscode_extension_marketplace", "vscode_extension_marketplace_enabled",
		"vscode_extension_marketplace_extension_host_domain",
		"vscode_extension_marketplace_single_origin_fallback_enabled",
		"vulnerability_management_policies_per_configuration_limit", "wiki_asciidoc_allow_uri_includes",
		"wiki_read_request_limit_unauthenticated", "work_item_hierarchy_add_children_limit",
		"work_item_move_limit", "work_item_update_limit", "zoekt_auto_index_root_namespace",
		"zoekt_cache_response", "zoekt_cpu_to_tasks_ratio", "zoekt_default_number_of_replicas",
		"zoekt_force_reindexing_percentage", "zoekt_indexed_file_size_limit", "zoekt_indexing_enabled",
		"zoekt_indexing_parallelism", "zoekt_indexing_paused", "zoekt_indexing_timeout",
		"zoekt_initial_indexing_limit", "zoekt_lost_node_threshold", "zoekt_max_projects_for_legacy_search",
		"zoekt_max_restarts_15m", "zoekt_maximum_files", "zoekt_rollout_batch_size",
		"zoekt_rollout_retry_interval", "zoekt_search_enabled", "zoekt_trigram_max",
	}
}
