// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package settings

import (
	"encoding/json"
	"strings"
	"testing"
)

// decodedValue reads one JSON value the way a tool call's arguments are read.
func decodedValue(t *testing.T, document string) any {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(document), &value); err != nil {
		t.Fatalf("decode %s: %v", document, err)
	}
	return value
}

// TestSettingSpec_Accepts_HoldsAValueToItsKind verifies each kind of value
// against what it takes and what it refuses, closed lists and null included,
// in the JSON a caller would write.
func TestSettingSpec_Accepts_HoldsAValueToItsKind(t *testing.T) {
	tests := []struct {
		name    string
		spec    settingSpec
		takes   []string
		refuses []string
	}{
		{name: "flag", spec: flag(""), takes: []string{"true", "false"}, refuses: []string{`"true"`, "1", "null"}},
		{name: "whole", spec: whole(""), takes: []string{"0", "-3", "1073741824"}, refuses: []string{"1.5", `"5"`, "true", "null"}},
		{name: "whole on a closed list", spec: whole("").oneOf(0, 512, -1), takes: []string{"0", "512", "-1"}, refuses: []string{"1", "512.5"}},
		{name: "number", spec: number(""), takes: []string{"0", "0.25"}, refuses: []string{`"0.25"`, "[]"}},
		{name: "text", spec: text(""), takes: []string{`""`, `"1 month"`}, refuses: []string{"5", "null", "{}"}},
		{name: "text on a closed list", spec: text("", "lite", "standard"), takes: []string{`"lite"`}, refuses: []string{`"deep"`, `""`}},
		{name: "text or null", spec: text("").orNull(), takes: []string{"null", `"x"`}, refuses: []string{"5"}},
		{name: "whole or null for the default", spec: whole("").orNullForDefault(), takes: []string{"null", "10"}, refuses: []string{`"10"`}},
		{name: "texts", spec: texts(""), takes: []string{"[]", `["a","b"]`}, refuses: []string{`"a"`, `["a",1]`, "{}"}},
		{name: "object", spec: object(""), takes: []string{"{}", `{"enabled":true}`}, refuses: []string{"[]", `"{}"`}},
		{name: "objects", spec: objects(""), takes: []string{"[]", `[{"name":"x"}]`}, refuses: []string{"{}", `[{"name":"x"},"y"]`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, document := range tt.takes {
				if !tt.spec.accepts(decodedValue(t, document)) {
					t.Errorf("accepts(%s) = false, want true", document)
				}
			}
			for _, document := range tt.refuses {
				if tt.spec.accepts(decodedValue(t, document)) {
					t.Errorf("accepts(%s) = true, want false", document)
				}
			}
		})
	}
}

// TestUnmodeledSettings_MLDSAKeyRestriction_TakesWhatGitLabAccepts holds the
// closed list of the MLDSA44_ED25519 key restriction to the one GitLab's
// KeyRestrictionValidator builds: any size (0), the one size such a key has
// (512), and none at all (-1).
func TestUnmodeledSettings_MLDSAKeyRestriction_TakesWhatGitLabAccepts(t *testing.T) {
	spec := unmodeledSettings["mldsa44_ed25519_key_restriction"]
	for value, want := range map[string]bool{"0": true, "512": true, "-1": true, "1": false, "256": false} {
		t.Run(value, func(t *testing.T) {
			if got := spec.accepts(decodedValue(t, value)); got != want {
				t.Errorf("accepts(%s) = %t, want %t", value, got, want)
			}
		})
	}
}

// TestAsNumber_EveryNumberADispatcherHands_IsRead verifies that a number is
// read whichever Go type it arrives in, and that a json.Number no float holds
// is not one.
func TestAsNumber_EveryNumberADispatcherHands_IsRead(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  float64
		ok    bool
	}{
		{name: "float64", value: 2.5, want: 2.5, ok: true},
		{name: "int", value: 7, want: 7, ok: true},
		{name: "json.Number", value: json.Number("12"), want: 12, ok: true},
		{name: "json.Number out of range", value: json.Number("1e999")},
		{name: "text", value: "12"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := asNumber(tt.value)
			if ok != tt.ok || (ok && got != tt.want) {
				t.Errorf("asNumber(%v) = %v, %t; want %v, %t", tt.value, got, ok, tt.want, tt.ok)
			}
		})
	}
}

// TestSettingSpec_Describe_SaysWhatItTakesAndNeeds verifies the line a
// description is written from: the values, null where it clears the setting,
// the ceiling with its default, the feature flag, the site and the license.
func TestSettingSpec_Describe_SaysWhatItTakesAndNeeds(t *testing.T) {
	tests := []struct {
		name string
		spec settingSpec
		want string
	}{
		{
			name: "a flag every instance takes", spec: flag("Turns it on."),
			want: "Takes true or false. Turns it on.",
		},
		{
			name: "a ceiling behind a feature flag of GitLab.com's", spec: limit("queries a minute per user", 60).behind("enforce_it").onGitLabCom(),
			want: "Takes a whole number. Maximum number of queries a minute per user. 0 turns the limit off; the default is 60. " +
				"It counts only while GitLab's enforce_it feature flag is on. GitLab.com only.",
		},
		{
			name: "a flag behind two feature flags", spec: flag("Audits it.").behind("page", "gate").premium(),
			want: "Takes true or false. Audits it. It counts only while GitLab's page and gate feature flags are on. Premium license.",
		},
		{
			name: "a flag behind three feature flags", spec: flag("Audits it.").behind("page", "gate", "log"),
			want: "Takes true or false. Audits it. It counts only while GitLab's page, gate and log feature flags are on.",
		},
		{
			name: "a flag GitLab does not read", spec: flag("Meant to audit it.").doesNothing(),
			want: "Takes true or false. Meant to audit it. GitLab 19.7 saves the value and does nothing with it.",
		},
		{
			name: "a flag written over what others chose", spec: flag("Audits it.").overwrites("group and project").premium(),
			want: "Takes true or false. Audits it. A change is written over the value of every group and project. Premium license.",
		},
		{
			name: "a flag a group can lock", spec: flag("Audits it.").overwritesUnlocked("group"),
			want: "Takes true or false. Audits it. A change is written over the value of every group, except where a group locked its own.",
		},
		{
			name: "a closed list with a license", spec: text("Depth.", "lite", "standard").premium(),
			want: "Takes one of lite, standard. Depth. Premium license.",
		},
		{
			name: "numbers and null", spec: whole("Bits.").oneOf(0, -1).orNull().ultimate(),
			want: "Takes one of 0, -1, or null to clear it. Bits. Ultimate license.",
		},
		{
			name: "null for the default", spec: whole("Minutes.").orNullForDefault(),
			want: "Takes a whole number, or null for the default. Minutes.",
		},
		{
			name: "a ceiling with a feature flag in each place it is read", spec: limit("files read", 0).behindEither("csv_limits", "for the CSV", "graphql_limits", "for the GraphQL fields"),
			want: "Takes a whole number. Maximum number of files read. 0 turns the limit off; the default is 0. " +
				"It counts for the CSV only while GitLab's csv_limits feature flag is on, and for the GraphQL fields only while graphql_limits is.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.spec.describe(); got != tt.want {
				t.Errorf("describe() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestUnmodeledSettings_WhereGitLabIgnoresOne_IsSaid pins what GitLab 19.7
// needs, besides the license, before a setting has an effect: a feature flag
// that is off by default, a site, another setting, or code that reads it at
// all. A row that leaves it out describes a setting as working on an instance
// that saves the value and ignores it.
func TestUnmodeledSettings_WhereGitLabIgnoresOne_IsSaid(t *testing.T) {
	const (
		readNowhere = "GitLab 19.7 saves the value and does nothing with it."
		notOnSaaS   = "Ignored on GitLab.com."
		perGroup    = "On GitLab.com each top-level group decides instead."
		governance  = "ai_governance_settings_page and ai_governance_session_gate feature flags"
		telemetry   = "ci_job_telemetry_settings and ci_job_telemetry feature flags"
		language    = "only on GitLab Dedicated, or while GitLab's enforce_language_server_version feature flag"
	)
	for name, said := range map[string][]string{
		"ai_governance_dap_dashboard_enabled":                        {governance, "Needs ai_governance_enabled."},
		"ai_governance_enabled":                                      {"ai_governance_session_gate feature flag is off"},
		"ai_governance_external_agents_dashboard_enabled":            {governance, "Needs ai_governance_enabled."},
		"ai_governance_mcp_auditing_enabled":                         {governance, "Needs ai_governance_enabled."},
		"allow_application_default_credentials_for_offline_transfer": {"each of which needs a feature flag", "No effect on GitLab.com."},
		"allow_bypass_placeholder_confirmation":                      {"No effect while user impersonation is off"},
		"allow_s3_compatible_storage_for_offline_transfer":           {"each of which needs a feature flag"},
		"built_in_project_templates_enabled":                         {notOnSaaS},
		"ci_job_telemetry_sampling_rate":                             {telemetry, "Enterprise Edition only."},
		"ci_runner_manager_cap_cleanup_backlog_limit":                {"enforce_runner_manager_cap feature flag"},
		"ci_runner_manager_cap_deletions_per_run":                    {"enforce_runner_manager_cap feature flag"},
		"ci_telemetry_otel_endpoint":                                 {telemetry, "Enterprise Edition only."},
		"cube_api_base_url":                                          {readNowhere},
		"cube_api_key":                                               {readNowhere},
		"deactivation_email_additional_text":                         {"only while user_deactivation_emails_enabled is on"},
		"delete_merged_branches_limit":                               {"delete_merged_branches_rate_limit feature flag"},
		"dependency_firewall_policies_per_configuration_limit":       {"dependency_firewall_access feature flag"},
		"disabled_direct_code_suggestions":                           {"Needs a GitLab Duo add-on."},
		"display_gitlab_credits_user_data":                           {perGroup},
		"duo_agent_platform_concurrent_sessions_limit":               {readNowhere},
		"duo_agent_platform_enabled":                                 {perGroup},
		"duo_code_review_decisions_enabled":                          {"duo_foundational_flows_enabled", "instance_level_ai_beta_features_enabled"},
		"duo_code_review_default_level":                              {"duo_foundational_flows_enabled", "instance_level_ai_beta_features_enabled"},
		"duo_code_review_level_allowed":                              {"duo_foundational_flows_enabled", "instance_level_ai_beta_features_enabled"},
		"duo_scheduled_automations_availability":                     {"duo_remote_flows_enabled", "instance_level_ai_beta_features_enabled"},
		"duo_scheduled_automations_enabled":                          {"duo_remote_flows_enabled", "instance_level_ai_beta_features_enabled"},
		"duo_workflow_file_attachments_enabled":                      {perGroup},
		"enable_language_server_restrictions":                        {language},
		"enforce_pipl_compliance":                                    {"GitLab.com only."},
		"error_tracking_api_url":                                     {"integrated_error_tracking feature flag"},
		"error_tracking_enabled":                                     {"gitlab_error_tracking feature flag"},
		"fetch_observability_alerts_from_cloud":                      {"observability_features feature flag"},
		"force_pages_access_control":                                 {"No effect while access control is off"},
		"foundational_agents_default_enabled":                        {perGroup},
		"foundational_agents_statuses":                               {perGroup, "except an agent the instance does not offer, whose stored status GitLab keeps"},
		"instance_level_ai_beta_features_enabled":                    {perGroup},
		"instance_token_prefix":                                      {"custom_prefix_for_all_token_types feature flag"},
		"invitation_flow_enforcement":                                {readNowhere},
		"lock_ai_governance_dap_dashboard_enabled":                   {governance},
		"lock_ai_governance_external_agents_dashboard_enabled":       {governance},
		"lock_ai_governance_mcp_auditing_enabled":                    {governance},
		"lock_built_in_project_templates_enabled":                    {notOnSaaS},
		"mcp_server_enabled":                                         {perGroup},
		"minimum_language_server_version":                            {language},
		"ml_experiment_tracking_run_retention_days":                  {"ml_delete_expired_experiment_runs feature flag", "The first deletion comes no earlier than", "an experiment left with no runs"},
		"observability_backend_ssl_verification_enabled":             {"observability_features feature flag", "Ultimate license."},
		"offline_transfer_exports_enabled":                           {"offline_transfer_exports feature flag", "offline_transfer_ui"},
		"offline_transfer_imports_enabled":                           {"offline_transfer_imports feature flag", "offline_transfer_ui"},
		"orbit_auto_index_root_namespace":                            {notOnSaaS},
		"orbit_dap_enabled_by_default":                               {notOnSaaS},
		"pages_extra_deployments_default_expiry_seconds":             {"Premium license."},
		"policy_store_experiment_enabled":                            {"security_policies_v2 feature flag"},
		"product_analytics_configurator_connection_string":           {readNowhere},
		"product_analytics_data_collector_host":                      {readNowhere},
		"product_analytics_enabled":                                  {"product_analytics_features feature flag"},
		"protected_paths_for_get_request_raw":                        {"only while throttle_protected_paths_enabled is"},
		"protected_paths_raw":                                        {"only while throttle_protected_paths_enabled is"},
		"resource_usage_limits":                                      {"enable_sidekiq_resource_usage_tracking and sidekiq_throttling_middleware feature flags", "GitLab.com only."},
		"root_moved_permanently_redirection":                         {"a visitor who is not signed in"},
		"rubygems_package_requests_forwarding":                       {readNowhere, "Premium license."},
		"secret_detection_service_auth_token":                        {"use_secret_detection_service feature flag", "GitLab.com only."},
		"secret_detection_service_url":                               {"use_secret_detection_service feature flag", "GitLab.com only."},
		"sentry_clientside_traces_sample_rate":                       {"while sentry_enabled is on"},
		"show_migrate_from_jenkins_banner":                           {readNowhere},
		"top_level_group_creation_enabled":                           {"through the API", "Enterprise Edition only."},
		"use_nats_for_audit_streaming":                               {"audit_event_streaming_via_nats", "audit_event_streaming_nats_auto_route", "audit_event_streaming_nats_consumer"},
		"vac_project_ids_raw":                                        {"only on GitLab Dedicated", "vulnerabilities_across_contexts feature flag is off"},
		"zoekt_auto_index_root_namespace":                            {notOnSaaS},
	} {
		t.Run(name, func(t *testing.T) {
			described := unmodeledSettings[name].describe()
			for _, part := range said {
				if !strings.Contains(described, part) {
					t.Errorf("%s is described as %q, want %q in it", name, described, part)
				}
			}
		})
	}
}

// TestUnmodeledSettings_WhereAFeatureFlagIsAllItNeeds_ItIsNamed pins the
// feature flag of the settings the table above leaves out: a setting that
// GitLab 19.7 reads only while one flag of its own is on, which is off by
// default, and that has nothing else to say of when it counts than its
// license or site.
func TestUnmodeledSettings_WhereAFeatureFlagIsAllItNeeds_ItIsNamed(t *testing.T) {
	for name, featureFlag := range map[string]string{
		"billed_users_scan_per_day_limit":                                   "enforce_billed_users_scan_rate_limits",
		"billed_users_scan_per_hour_limit":                                  "enforce_billed_users_scan_rate_limits",
		"billed_users_scan_per_minute_limit":                                "enforce_billed_users_scan_rate_limits",
		"budget_cap_update_per_day_limit":                                   "enforce_budget_cap_rate_limits",
		"budget_cap_update_per_hour_limit":                                  "enforce_budget_cap_rate_limits",
		"budget_cap_update_per_minute_limit":                                "enforce_budget_cap_rate_limits",
		"ci_max_job_candidates_per_pipeline":                                "ci_pipeline_job_candidates_limit",
		"ci_max_runner_managers_per_runner":                                 "enforce_runner_manager_cap",
		"ci_minutes_usage_projects_per_hour_limit":                          "enforce_ci_minutes_usage_rate_limits",
		"ci_minutes_usage_projects_per_minute_limit":                        "enforce_ci_minutes_usage_rate_limits",
		"ci_runner_manager_creation_ceiling":                                "enforce_runner_manager_ceiling",
		"credits_usage_per_day_limit":                                       "enforce_credits_usage_rate_limits",
		"credits_usage_per_hour_limit":                                      "enforce_credits_usage_rate_limits",
		"credits_usage_per_minute_limit":                                    "enforce_credits_usage_rate_limits",
		"cross_reference_checks_limit":                                      "enforce_cross_reference_limits",
		"dast_configuration_show_limit":                                     "dast_configuration_rate_limit",
		"environment_delete_rows_limit_per_user":                            "rate_limit_environment_delete_rows",
		"epic_move_list_limit":                                              "epic_move_list_rate_limit",
		"feature_flag_user_list_write_bytes_limit_per_user":                 "rate_limit_feature_flag_user_list_write_bytes",
		"graphql_participant_fields_request_limit":                          "graphql_participant_fields_rate_limit",
		"ipv6_rate_limit_prefix_length":                                     "rate_limiter_bucket_ipv6_by_prefix",
		"issues_analytics_limit":                                            "issues_analytics_rate_limit_enforce",
		"logging_field_dual_emit_target":                                    "logging_field_variant_versioning",
		"logging_field_schema_version":                                      "logging_field_variant_versioning",
		"max_refs_per_push":                                                 "git_push_ref_limit_enforce",
		"merge_request_branches_autocomplete_request_limit":                 "merge_request_branches_autocomplete_rate_limit",
		"merge_request_branches_autocomplete_unauthenticated_request_limit": "merge_request_branches_autocomplete_rate_limit",
		"merge_request_closes_issues_request_limit":                         "merge_request_closes_issues_rate_limit",
		"merge_request_diff_download_request_limit":                         "merge_request_diff_download_rate_limit",
		"merge_request_notes_index_unauthenticated_limit":                   "merge_request_notes_index_unauthenticated_rate_limit",
		"merge_requests_read_diffs_limit":                                   "merge_requests_read_diffs_rate_limit_enforce",
		"merge_requests_update_limit":                                       "merge_requests_update_rate_limit",
		"merge_train_removal_limit_per_user":                                "rate_limit_merge_train_removal",
		"participant_walk_seconds_limit":                                    "participant_walk_rate_limit",
		"preview_billable_user_change_limit":                                "preview_billable_user_change_rate_limit",
		"project_export_limit_per_root_namespace":                           "project_export_by_root_namespace_rate_limit",
		"project_value_stream_analytics_limit":                              "project_value_stream_analytics_rate_limit",
		"release_evidence_max_size_bytes":                                   "release_evidence_size_limit",
		"repository_read_request_limit":                                     "enforce_repository_read_rate_limit",
		"repository_read_request_limit_unauthenticated":                     "enforce_repository_read_rate_limit",
		"repository_read_request_limit_unauthenticated_per_namespace":       "enforce_repository_read_rate_limit",
		"scanned_resources_csv_download_limit":                              "scanned_resources_csv_limits",
		"scanned_resources_pipelines_query_limit":                           "scanned_resources_graphql_limits",
		"seat_usage_export_limit":                                           "enforce_billed_users_scan_rate_limits",
		"subscription_usage_per_day_limit":                                  "enforce_subscription_usage_rate_limits",
		"subscription_usage_per_hour_limit":                                 "enforce_subscription_usage_rate_limits",
		"subscription_usage_per_minute_limit":                               "enforce_subscription_usage_rate_limits",
		"subscriptions_payment_form_per_hour_limit":                         "enforce_subscriptions_payment_form_rate_limits",
		"subscriptions_validate_payment_method_per_hour_limit":              "enforce_subscriptions_payment_form_rate_limits",
		"third_party_agents_direct_access_limit":                            "third_party_agents_direct_access_rate_limit",
		"track_namespace_visits_limit":                                      "enforce_track_namespace_visits_rate_limit",
		"value_stream_stage_metrics_limit":                                  "vsa_stage_metrics_rate_limit",
		"vulnerability_bulk_dismiss_per_hour_limit":                         "enforce_vulnerability_bulk_dismiss_rate_limit",
		"vulnerability_bulk_dismiss_per_minute_limit":                       "enforce_vulnerability_bulk_dismiss_rate_limit",
		"vulnerability_severity_override_per_hour_limit":                    "enforce_vulnerability_severity_override_rate_limit",
		"vulnerability_severity_override_per_minute_limit":                  "enforce_vulnerability_severity_override_rate_limit",
	} {
		t.Run(name, func(t *testing.T) {
			said := " It counts only while GitLab's " + featureFlag + " feature flag is on."
			if described := unmodeledSettings[name].describe(); !strings.Contains(described, said) {
				t.Errorf("%s is described as %q, want %q in it", name, described, said)
			}
		})
	}
}

// TestUnmodeledSettings_WhereItsNameSaysLess_TheEffectIsSaid pins what GitLab
// 19.7 does with a value where the setting's name, or GitLab's own line about
// it, leaves out who else it reaches or who it does not.
func TestUnmodeledSettings_WhereItsNameSaysLess_TheEffectIsSaid(t *testing.T) {
	const ownLimit = "unless its top-level group has a limit of its own"
	for name, said := range map[string][]string{
		"allow_possible_spam":                                       {"Lets through everything Akismet or Spamcheck calls spam."},
		"ci_cd_catalog_projects_allowlist":                          {"regular expressions that match a whole path"},
		"dependency_firewall_policies_per_configuration_limit":      {ownLimit},
		"duo_agent_platform_enabled":                                {"written over the values of groups and projects"},
		"duo_workflows_default_image_registry":                      {"unless the flow or its project names an image", "unless it ends in /"},
		"enabled_expanded_logging":                                  {"self-hosted or not", "GitLab's own MCP server"},
		"enforce_email_subaddress_restrictions":                     {"a banned user's or as that of five accounts", "bans every active user who shares that address"},
		"enforce_pipl_compliance":                                   {"emails the users", "block and then delete them"},
		"lock_model_prompt_cache_enabled":                           {"Holds every group and project to the instance's"},
		"lock_require_sha_for_merge":                                {"Holds every group to the instance's", "created later"},
		"lock_resource_access_token_notify_inherited":               {"Holds every group to the instance's"},
		"make_profile_private":                                      {"False makes every profile public"},
		"math_rendering_limits_enabled":                             {"unless its group says otherwise"},
		"max_github_response_json_value_count":                      {"a GitHub Enterprise server", "github.com is not limited"},
		"ml_experiment_tracking_run_retention_days":                 {"its creation or its last update"},
		"orbit_auto_index_root_namespace":                           {"except the ones excluded from it"},
		"organization_cluster_agent_authorization_enabled":          {"its whole organization", "outside its own top-level group"},
		"pipeline_execution_policies_per_configuration_limit":       {ownLimit},
		"require_email_verification_on_account_locked":              {"no second factor and no single sign-on"},
		"require_sha_for_merge":                                     {"unless its group says otherwise", "turns it off in every group created from then on, unless lock_require_sha_for_merge is on"},
		"resource_access_token_notify_inherited":                    {"unless its group says otherwise"},
		"scan_execution_policies_per_configuration_limit":           {ownLimit},
		"vulnerability_management_policies_per_configuration_limit": {ownLimit},
		"wiki_asciidoc_allow_uri_includes":                          {"wiki pages and repository files written in AsciiDoc or Markdown"},
		"zoekt_max_restarts_15m":                                    {"may have before it counts as unhealthy"},
	} {
		t.Run(name, func(t *testing.T) {
			described := unmodeledSettings[name].describe()
			for _, part := range said {
				if !strings.Contains(described, part) {
					t.Errorf("%s is described as %q, want %q in it", name, described, part)
				}
			}
		})
	}
}

// TestUnmodeledSettings_WhereAChangeIsWrittenOverOthers_IsSaid pins the
// settings whose changed value GitLab 19.7 writes into every group, and into
// every project where they have the setting (CascadeDuoSettingsWorker and
// CascadeBuiltInProjectTemplatesEnabledWorker), and which of them a group can
// keep out by locking its own.
func TestUnmodeledSettings_WhereAChangeIsWrittenOverOthers_IsSaid(t *testing.T) {
	const (
		written  = "A change is written over the value of every "
		unlocked = ", except where a group locked its own."
	)
	for name, said := range map[string]string{
		"ai_audit_events_storage_enabled":                 "changes the setting in all of them",
		"ai_governance_dap_dashboard_enabled":             "in every group and project" + unlocked,
		"ai_governance_enabled":                           "in every group and project" + unlocked,
		"ai_governance_external_agents_dashboard_enabled": "in every group and project" + unlocked,
		"ai_governance_mcp_auditing_enabled":              "in every group and project" + unlocked,
		"auto_duo_code_review_enabled":                    written + "group and project.",
		"built_in_project_templates_enabled":              written + "group.",
		"duo_auto_mode_availability":                      written + "group and project" + unlocked,
		"duo_auto_mode_enabled":                           written + "group and project" + unlocked,
		"duo_availability":                                written + "group and project.",
		"duo_code_review_default_level":                   written + "group and project.",
		"duo_code_review_level_allowed":                   written + "group and project.",
		"duo_code_suggestions_availability":               written + "group and project" + unlocked,
		"duo_code_suggestions_enabled":                    written + "group and project" + unlocked,
		"duo_custom_agents_availability":                  written + "group" + unlocked,
		"duo_custom_agents_enabled":                       written + "group" + unlocked,
		"duo_custom_flows_availability":                   written + "group" + unlocked,
		"duo_custom_flows_enabled":                        written + "group" + unlocked,
		"duo_external_agents_availability":                written + "group" + unlocked,
		"duo_external_agents_enabled":                     written + "group" + unlocked,
		"duo_foundational_flows_availability":             written + "group and project" + unlocked,
		"duo_foundational_flows_enabled":                  written + "group and project" + unlocked,
		"duo_remote_flows_availability":                   written + "group and project" + unlocked,
		"duo_remote_flows_enabled":                        written + "group and project" + unlocked,
		"duo_scheduled_automations_availability":          written + "group and project" + unlocked,
		"duo_scheduled_automations_enabled":               written + "group and project" + unlocked,
	} {
		t.Run(name, func(t *testing.T) {
			if described := unmodeledSettings[name].describe(); !strings.Contains(described, said) {
				t.Errorf("%s is described as %q, want %q in it", name, described, said)
			}
		})
	}
}

// TestUnmodeledSettings_ReadAgainstGitLab_SayWhatItDoes verifies the facts
// read in GitLab's source that a description or a refusal rests on: null is
// taken where the reader answers the default for it and refused where a job
// would fail on it or the model requires a value, both feature flags of the
// scanned resources ceilings are named, the date of the token enforcement may
// be set already, and every scope the API takes is on the list. A setting that
// takes null is on no closed list, since the enum of its schema could not say
// so.
func TestUnmodeledSettings_ReadAgainstGitLab_SayWhatItDoes(t *testing.T) {
	for name, takes := range map[string]bool{
		"security_mr_report_cache_lifetime_minutes": true,
		"security_scan_stale_after_days":            true,
		"ci_job_telemetry_sampling_rate":            false,
		"helm_max_packages_count":                   false,
	} {
		t.Run(name+" null", func(t *testing.T) {
			if got := unmodeledSettings[name].accepts(nil); got != takes {
				t.Errorf("%s accepts null = %t, want %t", name, got, takes)
			}
		})
	}
	for name, said := range map[string][]string{
		"scanned_resources_artifacts_count_limit":          {"scanned_resources_csv_limits", "scanned_resources_graphql_limits"},
		"scanned_resources_artifacts_size_limit_megabytes": {"scanned_resources_csv_limits", "scanned_resources_graphql_limits"},
		"enforce_granular_tokens":                          {"in this patch or before"},
		"default_search_scope":                             {"one of", " issues,", " work_items,"},
	} {
		t.Run(name+" description", func(t *testing.T) {
			for _, part := range said {
				if described := unmodeledSettings[name].describe(); !strings.Contains(described, part) {
					t.Errorf("%s is described as %q, want %q in it", name, described, part)
				}
			}
		})
	}
	for name, spec := range unmodeledSettings {
		if !spec.nullable {
			continue
		}
		t.Run(name+" list", func(t *testing.T) {
			if len(spec.values) > 0 {
				t.Errorf("%s takes null and is held to %v, which the enum of its schema refuses null with", name, spec.values)
			}
		})
	}
}

// TestUnmodeledSettings_EachSaysWhatItDoes verifies that every setting
// carries a sentence of its own, and that a credential says it is one, since
// that sentence is all a model reads before it writes the value.
func TestUnmodeledSettings_EachSaysWhatItDoes(t *testing.T) {
	for name, spec := range unmodeledSettings {
		t.Run(name, func(t *testing.T) {
			if !strings.HasSuffix(spec.about, ".") || strings.Contains(spec.about, "  ") {
				t.Errorf("%s is described as %q, want whole sentences", name, spec.about)
			}
		})
	}
	for _, name := range []string{"cube_api_key", "product_analytics_configurator_connection_string", "secret_detection_service_auth_token"} {
		t.Run(name+" is a credential", func(t *testing.T) {
			if !strings.Contains(unmodeledSettings[name].about, "A credential.") {
				t.Errorf("%s is described as %q, want it called a credential", name, unmodeledSettings[name].about)
			}
		})
	}
}
