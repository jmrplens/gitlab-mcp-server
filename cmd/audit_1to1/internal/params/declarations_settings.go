// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

import "strings"

// settingsDeclarations answers the findings of lot L01 of issue 1599, on the
// routes the actions of internal/tools/settings reach. paramDeclarations
// appends it after its own rows, in the order lotDeclarations names the lots.
func settingsDeclarations() []paramDeclaration {
	const (
		reasonUnmodeledSettings = "UpdateSettingsOptions lacks this application setting (issue 1598), and admin.settings_update's " +
			"map takes it from the table of internal/tools/settings/described_settings.go"
		reasonUnmodeledSettingsAlias = "lib/api/settings.rb declares this legacy alias mutually exclusive with " +
			"password_authentication_enabled_for_web and renames it to that before the update; admin.settings_update's map offers " +
			"password_authentication_enabled_for_web, and refuses the alias with the name to send"
		reasonSettingsNoAttribute = "lib/api/settings.rb:298 at v19.7.0-ee declares bulk_import_max_download_file, and nothing " +
			"can take it: ApplicationSetting has no such column, attribute or writer (the setting is bulk_import_max_download_file_size, " +
			"which UpdateSettingsOptions models), so ApplicationSettings::UpdateService#update_settings hands it to assign_attributes, " +
			"which raises ActiveModel::UnknownAttributeError, and GitLab's settings_spec.rb lists it among the declared params " +
			"optional_attributes lacks"
		reasonSettingsRuleGroupByID = "ee/app/models/ai/feature_access_rule.rb:98 at v19.7.0-ee builds each rule from the id of its " +
			"through_namespace and reads neither the name nor the full_path beside it, which are what the answer shows of the group"
		route = "PUT /application/settings"
	)
	declared := awaiting(route, reasonUnmodeledSettings, settingsUnmodeledParams()...)
	for _, param := range []string{"password_authentication_enabled", "signin_enabled"} {
		declared = append(declared, paramDeclaration{Route: route, Param: param, Category: categoryDeprecatedAlias, Reason: reasonUnmodeledSettingsAlias})
	}
	for _, param := range []string{"duo_namespace_access_rules[through_namespace][full_path]", "duo_namespace_access_rules[through_namespace][name]"} {
		declared = append(declared, paramDeclaration{Route: route, Param: param, Category: categoryDeclaredNotApplied, Reason: reasonSettingsRuleGroupByID})
	}
	return append(declared, paramDeclaration{
		Route: route, Param: "bulk_import_max_download_file",
		Category: categoryDeclaredNotApplied, Reason: reasonSettingsNoAttribute,
	})
}

// settingsUnmodeledParams names, sorted, every param PUT /application/settings
// declares in the live record that client-go's UpdateSettingsOptions does not
// model and admin.settings_update sends beside it with
// toolutil.SendUnmodeledParams (issue 1598 tracks them on the client-go side).
// Each is named rather than covered by a wildcard so that its wait fails the
// day client-go models it, and a re-pin of the live record that adds a setting
// is a finding until the tool sends it and it is declared here.
// It leaves out what settingsDeclarations declares apart: the two legacy
// aliases of password_authentication_enabled_for_web, and
// bulk_import_max_download_file, which no setting takes.
//
// The names are one block of text split at white space rather than a slice
// literal of two hundred and more strings: a list of names is data, and as
// data it is read and diffed one name at a time without a quote or comma per
// name.
func settingsUnmodeledParams() []string {
	return strings.Fields(`
		active_context_pause_indexing ai_audit_events_streaming_enabled
		allow_application_default_credentials_for_offline_transfer allow_bypass_placeholder_confirmation
		allow_contribution_mapping_to_admins allow_deploy_tokens_and_keys_with_external_authn
		allow_possible_spam allow_s3_compatible_storage_for_offline_transfer
		allow_top_level_group_owners_to_create_service_accounts authn_data_retention_cleanup_enabled
		auto_duo_code_review_enabled auto_duo_code_review_on_push_enabled background_operations_max_jobs
		billed_users_scan_per_day_limit billed_users_scan_per_hour_limit
		billed_users_scan_per_minute_limit bitbucket_server_import_limit budget_cap_update_per_day_limit
		budget_cap_update_per_hour_limit budget_cap_update_per_minute_limit
		built_in_project_templates_enabled ci_cd_catalog_projects_allowlist
		ci_cd_catalog_projects_allowlist_raw ci_job_telemetry_sampling_rate ci_max_caches_per_job
		ci_partitions_in_seconds_limit ci_telemetry_otel_endpoint code_dropdown_custom_clients
		code_suggestions_api_rate_limit credits_usage_per_day_limit credits_usage_per_hour_limit
		credits_usage_per_minute_limit cube_api_base_url cube_api_key
		deactivation_email_additional_text default_dark_syntax_highlighting_theme
		default_remove_source_branch_after_merge default_search_scope delay_user_account_self_deletion
		deny_all_requests_except_allowed dependency_management_settings
		description_and_note_max_size diff_max_commits diff_max_versions disable_invite_members
		disabled_direct_code_suggestions display_gitlab_credits_user_data domain_allowlist_raw
		domain_denylist_raw duo_agent_platform_concurrent_sessions_limit duo_auto_mode_availability
		duo_auto_mode_enabled duo_chat_expiration_column duo_chat_expiration_days duo_cli_enabled
		duo_code_review_decisions_enabled duo_code_suggestions_availability
		duo_custom_agents_availability duo_custom_flows_availability duo_external_agents_availability
		duo_foundational_flows_availability duo_foundational_flows_enabled duo_namespace_access_rules
		duo_remote_flows_availability duo_scheduled_automations_availability duo_template_project_id
		duo_workflow_oauth_application_id duo_workflows_default_image_registry
		dynamic_client_registration_enabled elastic_migration_worker_enabled
		elasticsearch_advanced_search_pause_indexing elasticsearch_aws_role_arn
		elasticsearch_client_adapter elasticsearch_code_scope elasticsearch_indexing_timeout_minutes
		email_otp_enabled enable_language_server_restrictions enabled_expanded_logging
		enforce_email_subaddress_restrictions enforce_granular_tokens enforce_pipl_compliance
		error_tracking_api_url error_tracking_enabled
		fetch_observability_alerts_from_cloud force_pages_access_control
		foundational_agents_default_enabled foundational_agents_statuses gitea_import_limit
		gitlab_product_usage_data_enabled global_search_block_anonymous_searches_enabled
		global_search_code_enabled global_search_commits_enabled global_search_groups_enabled
		global_search_limited_indexing_enabled global_search_merge_requests_enabled
		global_search_snippet_titles_enabled global_search_users_enabled global_search_wiki_enabled
		global_search_work_items_enabled granular_tokens_enforced_after
		hand_raise_lead_create_limit helm_max_packages_count
		iframe_rendering_allowlist iframe_rendering_allowlist_raw iframe_rendering_enabled
		instance_level_ai_beta_features_enabled instance_token_prefix
		invitation_flow_enforcement ipv6_rate_limit_prefix_length
		jira_connect_additional_audience_url jira_connect_domain_allowlist
		jira_connect_domain_allowlist_raw jira_forge_app_id kroki_diagram_proxy_enabled
		lock_built_in_project_templates_enabled lock_model_prompt_cache_enabled
		lock_require_sha_for_merge lock_resource_access_token_notify_inherited
		logging_field_dual_emit_target logging_field_schema_version make_profile_private
		math_rendering_limits_enabled max_artifacts_content_include_size
		max_github_response_json_value_count max_http_decompressed_size
		max_http_response_csv_structural_chars max_http_response_json_depth
		max_http_response_json_structural_chars max_http_response_xml_structural_chars
		max_import_record_size max_pages_custom_domains_per_project mcp_server_enabled
		merge_request_branches_autocomplete_request_limit
		merge_request_branches_autocomplete_unauthenticated_request_limit
		minimum_language_server_version
		ml_experiment_tracking_run_retention_days mldsa44_ed25519_key_restriction
		model_prompt_cache_enabled namespace_aggregation_schedule_lease_duration_in_seconds
		oauth_access_token_expires_in observability_backend_ssl_verification_enabled
		offline_transfer_exports_enabled offline_transfer_imports_enabled orbit_auto_index_root_namespace
		orbit_dap_enabled_by_default orbit_indexing_status_limit orbit_item_counts_limit
		orbit_query_limit orbit_rate_limit_allowlist_raw organization_cluster_agent_authorization_enabled
		pages_extra_deployments_default_expiry_seconds
		pg_ash_sample_interval_seconds pg_ash_sampling_enabled plantuml_diagram_proxy_enabled
		policy_store_experiment_enabled preview_billable_user_change_limit
		product_analytics_configurator_connection_string product_analytics_data_collector_host
		product_analytics_enabled project_export_limit_per_root_namespace
		protected_paths_for_get_request_raw protected_paths_raw
		reindexing_minimum_index_size reindexing_minimum_relative_bloat_size relation_export_batch_size
		require_email_verification_on_account_locked require_sha_for_merge
		resource_access_token_notify_inherited resource_usage_limits root_moved_permanently_redirection
		rubygems_package_requests_forwarding seat_usage_export_limit secret_detection_service_auth_token
		secret_detection_service_url sentry_clientside_traces_sample_rate
		show_migrate_from_jenkins_banner sidekiq_timezone_override sign_in_restrictions
		subscription_usage_per_day_limit subscription_usage_per_hour_limit
		subscription_usage_per_minute_limit subscriptions_payment_form_per_hour_limit
		subscriptions_validate_payment_method_per_hour_limit terraform_state_encryption_enabled
		third_party_agents_direct_access_limit tool_approval_for_session_availability
		tool_approval_for_session_enabled top_level_group_creation_enabled track_namespace_visits_limit
		trial_create_limit usage_ping_generation_enabled use_nats_for_audit_streaming
		user_add_on_assignment_bulk_create_limit vac_project_ids_raw
		vscode_extension_marketplace vscode_extension_marketplace_enabled
		vscode_extension_marketplace_extension_host_domain
		vscode_extension_marketplace_single_origin_fallback_enabled wiki_asciidoc_allow_uri_includes
		zoekt_auto_index_root_namespace zoekt_cache_response zoekt_cpu_to_tasks_ratio
		zoekt_default_number_of_replicas zoekt_force_reindexing_percentage zoekt_indexed_file_size_limit
		zoekt_indexing_enabled zoekt_indexing_parallelism zoekt_indexing_paused zoekt_indexing_timeout
		zoekt_initial_indexing_limit zoekt_lost_node_threshold zoekt_max_projects_for_legacy_search
		zoekt_max_restarts_15m zoekt_maximum_files zoekt_rollout_batch_size zoekt_rollout_retry_interval
		zoekt_search_enabled zoekt_trigram_max
	`)
}
