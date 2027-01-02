// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// edition_settings.go says which settings a Community Edition instance does
// not have, and which of the rest a license gates. GitLab drops a setting its
// build does not declare or its license does not carry and answers 200, so one
// sent there used to be reported saved and named afterwards among the
// unconfirmed ones. The catalog leaves them out of the schema and refuses them
// before anything is sent, through what [EditionNeeds] hands the route.

package settings

import (
	"slices"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The licenses of [enterpriseSettings], spelled as a `tier:` tag spells them.
const (
	needsPremium  = "premium"
	needsUltimate = "ultimate"
)

// enterpriseSettings are the settings only an Enterprise Edition build has,
// under what each needs. They are the params PUT /application/settings
// declares on GitLab 19.7.0-ee and not on 19.7.0-ce, both read from a booted
// instance on 2026-12-28.
//
// One that needs more than the build is one GitLab gives no effect without the
// license: filter_attributes_using_license in ee/lib/ee/api/settings.rb drops
// it, or, for max_personal_access_token_lifetime, max_ssh_key_lifetime and the
// two of unconfirmed users, everything that reads the value asks the license
// first, or, for enable_member_promotion_management, update_service.rb saves
// false whatever was sent (it keeps true, too, while a promotion waits for its
// approval). One that call drops unless the instance has a feature registration
// features give without a license is offered to every Enterprise Edition build
// and says so ([toolutil.NeedsInstanceRegistrationFeatures]).
//
// One that needs GitLab.com does nothing anywhere else. That call drops
// enforce_pipl_compliance there, and GitLab saves the others and reads them
// only behind Gitlab::Saas (the limits of what a subscription, a trial or a
// sales contact asks for, and the secret detection service) or, for
// check_namespace_plan, where should_check_namespace_plan? asks which
// instance it is. GitLab's page gives resource_usage_limits and the
// observability provisioner to GitLab.com too, but its code reads them on any
// instance once their feature flags are on, so every instance keeps them.
//
// Every other one needs the build alone, and its description names the license
// of what it governs. The settings of advanced search are among them, which
// GitLab saves whatever the instance has, and so are the GitLab Duo ones the
// license does not decide, which an instance may hold credits for.
//
// Needing the build alone does not say that GitLab saves it. That call and
// ee/app/services/ee/application_settings/update_service.rb drop some of them
// for a reason that is neither the build nor the license, and that this server
// does not read: disabled_direct_code_suggestions without a GitLab Duo add-on,
// the two of CI job telemetry and the sub-settings of AI Governance, with their
// locks, while the feature flag of their page is off, and those of GitLab Duo
// Code Review where the instance is not offered them. The description of each says what it
// takes, and an update names in unconfirmed_settings one the answer does not
// hold as it was sent.
//
// Three settings described with a license are not here, because Community
// Edition declares them and saves them: dependency_management_settings,
// observability_backend_ssl_verification_enabled and
// pages_extra_deployments_default_expiry_seconds.
//
// The record this repository keeps is of the Enterprise Edition alone, so a
// setting a later release adds to that build only is added here by hand
// (docs/development/tier-gating.md).
var enterpriseSettings = map[string][]string{
	toolutil.NeedsEnterpriseBuild: {
		"active_context_pause_indexing",
		"ai_audit_events_storage_enabled",
		"ai_audit_events_streaming_enabled",
		"ai_governance_dap_dashboard_enabled",
		"ai_governance_enabled",
		"ai_governance_external_agents_dashboard_enabled",
		"ai_governance_mcp_auditing_enabled",
		"allow_all_integrations",
		"allow_group_owners_to_manage_ldap",
		"allow_top_level_group_owners_to_create_service_accounts",
		"allowed_integrations",
		"auto_duo_code_review_enabled",
		"auto_duo_code_review_on_push_enabled",
		"automatic_purchased_storage_allocation",
		"billed_users_scan_per_day_limit",
		"billed_users_scan_per_hour_limit",
		"billed_users_scan_per_minute_limit",
		"ci_cd_catalog_projects_allowlist",
		"ci_cd_catalog_projects_allowlist_raw",
		"ci_job_telemetry_sampling_rate",
		"ci_telemetry_otel_endpoint",
		"cube_api_base_url",
		"cube_api_key",
		"dast_configuration_show_limit",
		"dependency_firewall_policies_per_configuration_limit",
		"disable_invite_members",
		"disabled_direct_code_suggestions",
		"display_gitlab_credits_user_data",
		"duo_agent_platform_concurrent_sessions_limit",
		"duo_agent_platform_enabled",
		"duo_auto_mode_availability",
		"duo_auto_mode_enabled",
		"duo_availability",
		"duo_chat_expiration_column",
		"duo_chat_expiration_days",
		"duo_cli_enabled",
		"duo_code_review_decisions_enabled",
		"duo_code_review_default_level",
		"duo_code_review_level_allowed",
		"duo_code_suggestions_availability",
		"duo_custom_agents_availability",
		"duo_custom_agents_enabled",
		"duo_custom_flows_availability",
		"duo_custom_flows_enabled",
		"duo_external_agents_availability",
		"duo_external_agents_enabled",
		"duo_foundational_flows_availability",
		"duo_foundational_flows_enabled",
		"duo_namespace_access_rules",
		"duo_remote_flows_availability",
		"duo_remote_flows_enabled",
		"duo_scheduled_automations_availability",
		"duo_scheduled_automations_enabled",
		"duo_token_usage_tracking_enabled",
		"duo_workflow_file_attachments_enabled",
		"duo_workflow_oauth_application_id",
		"duo_workflows_default_image_registry",
		"elastic_migration_worker_enabled",
		"elasticsearch_advanced_search_pause_indexing",
		"elasticsearch_analyzers_kuromoji_enabled",
		"elasticsearch_analyzers_kuromoji_search",
		"elasticsearch_analyzers_smartcn_enabled",
		"elasticsearch_analyzers_smartcn_search",
		"elasticsearch_aws",
		"elasticsearch_aws_access_key",
		"elasticsearch_aws_region",
		"elasticsearch_aws_role_arn",
		"elasticsearch_aws_secret_access_key",
		"elasticsearch_client_adapter",
		"elasticsearch_client_request_timeout",
		"elasticsearch_code_scope",
		"elasticsearch_indexed_field_length_limit",
		"elasticsearch_indexed_file_size_limit_kb",
		"elasticsearch_indexing",
		"elasticsearch_indexing_timeout_minutes",
		"elasticsearch_limit_indexing",
		"elasticsearch_max_bulk_concurrency",
		"elasticsearch_max_bulk_size_mb",
		"elasticsearch_max_code_indexing_concurrency",
		"elasticsearch_namespace_ids",
		"elasticsearch_password",
		"elasticsearch_pause_indexing",
		"elasticsearch_project_ids",
		"elasticsearch_replicas",
		"elasticsearch_requeue_workers",
		"elasticsearch_retry_on_failure",
		"elasticsearch_search",
		"elasticsearch_shards",
		"elasticsearch_url",
		"elasticsearch_username",
		"elasticsearch_worker_number_of_shards",
		"enabled_expanded_logging",
		"enforce_namespace_storage_limit",
		"epic_move_list_limit",
		"fetch_observability_alerts_from_cloud",
		"foundational_agents_default_enabled",
		"foundational_agents_statuses",
		"geo_node_allowed_ips",
		"geo_status_timeout",
		"global_search_code_enabled",
		"global_search_commits_enabled",
		"global_search_limited_indexing_enabled",
		"global_search_wiki_enabled",
		"globally_allowed_ips",
		"group_secrets_limit",
		"insights_query_limit",
		"instance_level_ai_beta_features_enabled",
		"issues_analytics_limit",
		"lock_ai_audit_events_storage_enabled",
		"lock_ai_governance_dap_dashboard_enabled",
		"lock_ai_governance_enabled",
		"lock_ai_governance_external_agents_dashboard_enabled",
		"lock_ai_governance_mcp_auditing_enabled",
		"lock_duo_custom_agents_enabled",
		"lock_duo_custom_flows_enabled",
		"lock_duo_external_agents_enabled",
		"lock_duo_remote_flows_enabled",
		"lock_duo_scheduled_automations_enabled",
		"lock_memberships_to_ldap",
		"lock_memberships_to_saml",
		"lock_model_prompt_cache_enabled",
		"merge_train_removal_limit_per_user",
		"model_prompt_cache_enabled",
		"orbit_auto_index_root_namespace",
		"orbit_dap_enabled_by_default",
		"orbit_indexing_status_limit",
		"orbit_item_counts_limit",
		"orbit_query_limit",
		"orbit_rate_limit_allowlist_raw",
		"package_metadata_purl_types",
		"pipeline_execution_policies_per_configuration_limit",
		"policy_store_experiment_enabled",
		"preview_billable_user_change_limit",
		"product_analytics_configurator_connection_string",
		"product_analytics_data_collector_host",
		"product_analytics_enabled",
		"project_secrets_limit",
		"repository_size_limit",
		"scan_execution_policies_action_limit",
		"scan_execution_policies_per_configuration_limit",
		"scan_execution_policies_schedule_limit",
		"scanned_resources_artifacts_count_limit",
		"scanned_resources_artifacts_size_limit_megabytes",
		"scanned_resources_csv_download_limit",
		"scanned_resources_pipelines_query_limit",
		"seat_usage_export_limit",
		"secret_detection_revocation_token_types_url",
		"secret_detection_token_revocation_enabled",
		"secret_detection_token_revocation_token",
		"secret_detection_token_revocation_url",
		"security_approval_policies_limit",
		"security_mr_report_cache_lifetime_minutes",
		"security_scan_stale_after_days",
		"service_access_tokens_expiration_enforced",
		"shared_runners_minutes",
		"third_party_agents_direct_access_limit",
		"throttle_incident_management_notification_enabled",
		"throttle_incident_management_notification_per_period",
		"throttle_incident_management_notification_period_in_seconds",
		"tool_approval_for_session_availability",
		"tool_approval_for_session_enabled",
		"use_nats_for_audit_streaming",
		"user_add_on_assignment_bulk_create_limit",
		"vac_project_ids_raw",
		"vulnerability_bulk_dismiss_per_hour_limit",
		"vulnerability_bulk_dismiss_per_minute_limit",
		"vulnerability_management_policies_per_configuration_limit",
		"vulnerability_severity_override_per_hour_limit",
		"vulnerability_severity_override_per_minute_limit",
		"zoekt_auto_index_root_namespace",
		"zoekt_cache_response",
		"zoekt_cpu_to_tasks_ratio",
		"zoekt_default_number_of_replicas",
		"zoekt_force_reindexing_percentage",
		"zoekt_indexed_file_size_limit",
		"zoekt_indexing_enabled",
		"zoekt_indexing_parallelism",
		"zoekt_indexing_paused",
		"zoekt_indexing_timeout",
		"zoekt_initial_indexing_limit",
		"zoekt_lost_node_threshold",
		"zoekt_max_projects_for_legacy_search",
		"zoekt_max_restarts_15m",
		"zoekt_maximum_files",
		"zoekt_rollout_batch_size",
		"zoekt_rollout_retry_interval",
		"zoekt_search_enabled",
		"zoekt_trigram_max",
	},
	toolutil.NeedsInstanceRegistrationFeatures: {
		"email_additional_text",
		"maintenance_mode",
		"maintenance_mode_message",
		"mirror_capacity_threshold",
		"mirror_max_capacity",
		"mirror_max_delay",
		"password_lowercase_required",
		"password_number_required",
		"password_symbol_required",
		"password_uppercase_required",
	},
	toolutil.NeedsGitLabDotCom: {
		"budget_cap_update_per_day_limit",
		"budget_cap_update_per_hour_limit",
		"budget_cap_update_per_minute_limit",
		"check_namespace_plan",
		"ci_minutes_usage_projects_per_hour_limit",
		"ci_minutes_usage_projects_per_minute_limit",
		"credits_usage_per_day_limit",
		"credits_usage_per_hour_limit",
		"credits_usage_per_minute_limit",
		"enforce_pipl_compliance",
		"hand_raise_lead_create_limit",
		"secret_detection_service_auth_token",
		"secret_detection_service_url",
		"subscription_usage_per_day_limit",
		"subscription_usage_per_hour_limit",
		"subscription_usage_per_minute_limit",
		"subscriptions_payment_form_per_hour_limit",
		"subscriptions_validate_payment_method_per_hour_limit",
		"trial_create_limit",
	},
	needsPremium: {
		"audit_events_api_limit",
		"built_in_project_templates_enabled",
		"default_project_deletion_protection",
		"delete_unconfirmed_users",
		"disable_overriding_approvers_per_merge_request",
		"disable_personal_access_tokens",
		"duo_code_suggestions_enabled",
		"duo_features_enabled",
		"duo_template_project_id",
		"file_template_project_id",
		"git_two_factor_session_expiry",
		"group_audit_events_api_limit",
		"group_owners_can_manage_default_branch_protection",
		"lock_built_in_project_templates_enabled",
		"lock_duo_code_suggestions_enabled",
		"lock_duo_features_enabled",
		"make_profile_private",
		"maven_package_requests_forwarding",
		"npm_package_requests_forwarding",
		"prevent_merge_requests_author_approval",
		"prevent_merge_requests_committers_approval",
		"project_audit_events_api_limit",
		"pypi_package_requests_forwarding",
		"rubygems_package_requests_forwarding",
		"unconfirmed_users_delete_after_days",
		"updating_name_disabled_for_users",
		"virtual_registries_endpoints_api_limit",
	},
	needsUltimate: {
		"auto_ban_user_on_excessive_projects_download",
		"dependency_scanning_sbom_scan_api_download_limit",
		"dependency_scanning_sbom_scan_api_upload_limit",
		"enable_member_promotion_management",
		"git_rate_limit_users_alertlist",
		"git_rate_limit_users_allowlist",
		"max_number_of_repository_downloads",
		"max_number_of_repository_downloads_within_time_period",
		"max_personal_access_token_lifetime",
		"max_ssh_key_lifetime",
		"receptive_cluster_agents_enabled",
		"secret_push_protection_available",
	},
}

// EditionNeeds returns what each setting not every instance takes needs, by its
// path in the input of the update, for [toolutil.ActionRoute.WithMemberNeeds].
func EditionNeeds() map[string]string {
	needs := map[string]string{}
	for need, names := range enterpriseSettings {
		for _, name := range names {
			needs["settings."+name] = need
		}
	}
	return needs
}

// notTaken returns, for each setting the instance client is bound to does not
// take, what it needs and why this instance has it not.
func notTaken(client *gitlabclient.Client) map[string]string {
	served := edition.Served{Tier: client.Tier(), Pinned: client.TierPinned(), Build: client.Build()}
	served.Build = served.Build.Serving(served.Tier, client.IsGitLabDotCom())
	reasons := map[string]string{}
	for need, names := range enterpriseSettings {
		if toolutil.ServesNeed(need, served.Tier, served.Build) {
			continue
		}
		why, _, _ := toolutil.NeedsRefusal([]string{need}, nil, served, true)
		for name := range slices.Values(names) {
			reasons[name] = "Not taken here: it needs " + toolutil.TierRequired(need) + ", and " + strings.Join(why, ", and ") + "."
		}
	}
	return reasons
}
