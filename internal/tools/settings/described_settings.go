// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// described_settings.go describes the settings GitLab's PUT
// /application/settings takes that client-go's UpdateSettingsOptions did not
// model when they were added here: what kind of value each one takes, the
// closed list of values where GitLab holds it to one, the tier it needs and
// what it does. The patch is held to it before anything is sent, and a refusal
// is written from it. A row stays when a client-go release models its setting,
// which moves how the value is sent and nothing a caller sees.
//
// Every row was read against GitLab 19.7.0-ee: lib/api/settings.rb and
// ee/lib/ee/api/helpers/settings_helpers.rb for the declaration, the
// ApplicationSetting model, its JSON schemas and the update services for what
// the value has to be and what else it changes, doc/api/settings.md for what
// it is for, and every place GitLab's code reads it for what the reading
// depends on. A row names a feature flag only when it is off by default, and
// says so when 19.7 keeps the value and nothing reads it.

package settings

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
)

// valueKind is the JSON a setting takes, spelled as a refusal names it.
type valueKind string

// The kinds of value the settings take.
const (
	kindFlag    valueKind = "true or false"
	kindWhole   valueKind = "a whole number"
	kindNumber  valueKind = "a number"
	kindText    valueKind = "text"
	kindTexts   valueKind = "a list of texts"
	kindObject  valueKind = "an object"
	kindObjects valueKind = "a list of objects"
)

// The licenses a setting needs, spelled as a refusal and a description name
// them. GitLab drops a setting its license does not carry without an error.
const (
	tierPremium  = "Premium"
	tierUltimate = "Ultimate"
)

// settingSpec is what the server knows about one setting.
type settingSpec struct {
	kind valueKind
	// tier is the lowest license the setting works on, and empty for one
	// every instance takes.
	tier string
	// registration is set beside tier where registration features, which an
	// administrator turns on, give the feature without that license.
	registration bool
	// values are the texts a kindText setting is held to, numbers the whole
	// numbers a kindWhole one is, and both are empty when GitLab closes no
	// list.
	values  []string
	numbers []int
	// nullable is set where GitLab reads null as "not set", and resets where
	// what it then has is the default, which is what it answers with.
	nullable bool
	resets   bool
	about    string
	// members are the ones a kindObject setting, or each object of a
	// kindObjects one, has, and are empty where the server lists none.
	// membersCheckedByGitLab is set where GitLab refuses any other itself, and
	// moved names the setting to send for a member the route does not declare.
	members                map[string]settingSpec
	membersCheckedByGitLab bool
	moved                  map[string]string
}

// flag describes a setting that is on or off.
func flag(about string) settingSpec { return settingSpec{kind: kindFlag, about: about} }

// whole describes a setting that takes a whole number.
func whole(about string) settingSpec { return settingSpec{kind: kindWhole, about: about} }

// number describes a setting that takes a number with a fraction.
func number(about string) settingSpec { return settingSpec{kind: kindNumber, about: about} }

// text describes a setting that takes text, held to values when there are any.
func text(about string, values ...string) settingSpec {
	return settingSpec{kind: kindText, about: about, values: values}
}

// texts describes a setting that takes a list of texts.
func texts(about string) settingSpec { return settingSpec{kind: kindTexts, about: about} }

// object describes a setting that takes an object.
func object(about string) settingSpec { return settingSpec{kind: kindObject, about: about} }

// objects describes a setting that takes a list of objects.
func objects(about string) settingSpec { return settingSpec{kind: kindObjects, about: about} }

// limit describes a ceiling that 0 turns off: what it counts, over what and
// for whom, and the value GitLab starts with.
func limit(counted string, byDefault int) settingSpec {
	return whole(fmt.Sprintf("Maximum number of %s. 0 turns the limit off; the default is %d.", counted, byDefault))
}

// smallestKey describes the restriction on one type of SSH key, followed by
// what is said of that type alone. GitLab validates the key again on every use
// (Gitlab::GitAccess#check_valid_actor!), so the restriction reaches the ones
// already added.
func smallestKey(keyType string, more ...string) settingSpec {
	return whole(strings.Join(append([]string{
		"Smallest " + keyType + " SSH key accepted, in bits: 0 for any, -1 for none. Keys in use that fall short are refused too.",
	}, more...), " "))
}

// premium marks a setting that needs a Premium license.
func (s settingSpec) premium() settingSpec { s.tier = tierPremium; return s }

// orRegistration marks a setting whose license registration features stand in
// for (the *_WITH_USAGE_PING lists of
// ee/app/models/gitlab_subscriptions/features.rb at v19.7.0-ee).
func (s settingSpec) orRegistration() settingSpec { s.registration = true; return s }

// ultimate marks a setting that needs an Ultimate license.
func (s settingSpec) ultimate() settingSpec { s.tier = tierUltimate; return s }

// orNull marks a setting GitLab lets null clear.
func (s settingSpec) orNull() settingSpec { s.nullable = true; return s }

// orNullForDefault marks a setting null puts back to its default: its reader
// in the ApplicationSetting model answers the default for a null, and
// jsonb_accessor stores what the reader answers.
func (s settingSpec) orNullForDefault() settingSpec {
	s.nullable, s.resets = true, true
	return s
}

// oneOf holds a setting that takes a whole number to numbers.
func (s settingSpec) oneOf(numbers ...int) settingSpec { s.numbers = numbers; return s }

// behind says which feature flags of GitLab's make the setting count, all of
// them together. Only a flag that is off by default is named: default_enabled
// is false in its file under config/feature_flags or ee/config/feature_flags.
func (s settingSpec) behind(featureFlags ...string) settingSpec {
	last := len(featureFlags) - 1
	if last == 0 {
		s.about += " It counts only while GitLab's " + featureFlags[0] + " feature flag is on."
		return s
	}
	s.about += " It counts only while GitLab's " + strings.Join(featureFlags[:last], ", ") + " and " + featureFlags[last] + " feature flags are on."
	return s
}

// doesNothing says GitLab saves the setting and no code of it reads the value.
func (s settingSpec) doesNothing() settingSpec {
	s.about += " GitLab 19.7 saves the value and does nothing with it."
	return s
}

// groupsAndProjects are the holders of a setting GitLab keeps at both levels.
const groupsAndProjects = "group and project"

// overwrites says GitLab writes a changed value into the settings of every one
// of holders, so whatever they had chosen is gone and a change back does not
// restore it.
func (s settingSpec) overwrites(holders string) settingSpec {
	s.about += " A change is written over the value of every " + holders + "."
	return s
}

// overwritesUnlocked says the same of a setting a group can lock: GitLab skips
// that group and everything below it.
func (s settingSpec) overwritesUnlocked(holders string) settingSpec {
	return s.overwrites(holders + ", except where a group locked its own")
}

// behindEither says which of two feature flags of GitLab's makes the setting
// count, for a setting read in two places with a flag of its own in each.
func (s settingSpec) behindEither(featureFlag, where, otherFlag, otherWhere string) settingSpec {
	s.about += " It counts " + where + " only while GitLab's " + featureFlag + " feature flag is on, and " +
		otherWhere + " only while " + otherFlag + " is."
	return s
}

// onGitLabCom says the setting works on GitLab.com alone.
func (s settingSpec) onGitLabCom() settingSpec {
	s.about += " GitLab.com only."
	return s
}

// takes is the value the setting takes, in the words a refusal uses.
func (s settingSpec) takes() string {
	takes := string(s.kind)
	switch {
	case len(s.values) > 0:
		takes = "one of " + strings.Join(s.values, ", ")
	case len(s.numbers) > 0:
		takes = "one of " + strings.Join(strings.Fields(strings.Trim(fmt.Sprint(s.numbers), "[]")), ", ")
	}
	switch {
	case s.resets:
		takes += ", or null for the default"
	case s.nullable:
		takes += ", or null to clear it"
	}
	return takes
}

// does is what the setting does, and the license it needs, or what stands in
// for it.
func (s settingSpec) does() string {
	switch {
	case s.tier == "":
		return s.about
	case s.registration:
		return s.about + " " + s.tier + " license, or registration features turned on."
	}
	return s.about + " " + s.tier + " license."
}

// describe is everything the server knows about the setting in one line.
func (s settingSpec) describe() string {
	return "Takes " + s.takes() + ". " + s.does()
}

// misfit is what the refusal of a value the setting does not take says of key,
// the name the caller gave it, and never repeats the value.
func (s settingSpec) misfit(key string) string {
	return key + " takes " + s.takes() + " (" + strings.TrimSuffix(s.about, ".") + ")"
}

// accepts reports whether value, as encoding/json decodes one into an any, is
// of the kind the setting takes and on its closed list when it has one. A
// number inside a range is left to GitLab, which refuses one outside it with
// the range in its own words and moves the range between releases.
func (s settingSpec) accepts(value any) bool {
	if value == nil {
		return s.nullable
	}
	switch s.kind {
	case kindFlag:
		_, isFlag := value.(bool)
		return isFlag
	case kindWhole:
		given, isNumber := asNumber(value)
		return isNumber && given == math.Trunc(given) &&
			(len(s.numbers) == 0 || slices.Contains(s.numbers, int(given)))
	case kindNumber:
		_, isNumber := asNumber(value)
		return isNumber
	case kindText:
		given, isText := value.(string)
		return isText && (len(s.values) == 0 || slices.Contains(s.values, given))
	case kindObject:
		_, isObject := value.(map[string]any)
		return isObject
	case kindTexts:
		return isListOf[string](value)
	default:
		return isListOf[map[string]any](value)
	}
}

// isListOf reports whether value is a list whose every element is a T.
func isListOf[T any](value any) bool {
	list, isList := value.([]any)
	return isList && !slices.ContainsFunc(list, func(element any) bool {
		_, isT := element.(T)
		return !isT
	})
}

// asNumber reads a JSON number, whichever Go type the dispatcher left it in.
func asNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case json.Number:
		given, err := typed.Float64()
		return given, err == nil
	}
	return 0, false
}

// renamedSettings are the names PUT /application/settings declares for a
// setting client-go models under another: two old ones GitLab turns into the
// present name and refuses beside it, and bulk_import_max_download_file, which
// no setting answers to, so that GitLab fails the whole request. A patch is
// asked for the name that works.
var renamedSettings = map[string]string{
	"bulk_import_max_download_file":   "bulk_import_max_download_file_size",
	"password_authentication_enabled": "password_authentication_enabled_for_web",
	"signin_enabled":                  "password_authentication_enabled_for_web",
}

// describedSettings are the settings of [unmodeledSettingParams] and the ones
// client-go has modeled since they were described here, each with what it takes
// and does. TestDescribedSettings_AreTheSettingsTheRequestCarries holds every
// row to one of the two ways of being sent.
//
// GitLab also saves a null ci_job_telemetry_sampling_rate, and then fails on
// it: Ci::Build compares the rate with 0.0 as a job changes state. That
// setting is therefore not one null clears.
var describedSettings = map[string]settingSpec{
	"active_context_pause_indexing":                              flag("Pauses the indexing that feeds GitLab Duo's semantic code search.").premium(),
	"ai_audit_events_storage_enabled":                            flag("Stores AI audit events for every group and project, and changes the setting in all of them. Turning it on or off also sets the AI Governance settings that are not locked.").premium(),
	"ai_audit_events_streaming_enabled":                          flag("Streams AI audit events to the instance's audit event destinations.").premium(),
	"ai_governance_dap_dashboard_enabled":                        flag("Turns the AI Governance dashboard for GitLab Duo Agent Platform on or off in every group and project, except where a group locked its own. Needs ai_governance_enabled.").behind("ai_governance_settings_page", "ai_governance_session_gate").premium(),
	"ai_governance_enabled":                                      flag("Turns AI Governance on or off in every group and project, except where a group locked its own. While GitLab's ai_governance_session_gate feature flag is off, it decides only whether MCP tool calls are captured.").premium(),
	"ai_governance_external_agents_dashboard_enabled":            flag("Turns the AI Governance dashboard for external agents on or off in every group and project, except where a group locked its own. Needs ai_governance_enabled.").behind("ai_governance_settings_page", "ai_governance_session_gate").premium(),
	"ai_governance_mcp_auditing_enabled":                         flag("Turns the auditing of MCP calls on or off in every group and project, except where a group locked its own. Needs ai_governance_enabled.").behind("ai_governance_settings_page", "ai_governance_session_gate").premium(),
	"allow_application_default_credentials_for_offline_transfer": flag("Lets administrators use Google Cloud Application Default Credentials for offline transfer, on buckets named gitlab-offline-transfer-*. It counts only where offline_transfer_exports_enabled or offline_transfer_imports_enabled does, each of which needs a feature flag. No effect on GitLab.com."),
	"allow_bypass_placeholder_confirmation":                      flag("Skips the user's confirmation when an administrator reassigns the contributions of a placeholder user. No effect while user impersonation is off in the instance's configuration."),
	"allow_contribution_mapping_to_admins":                       flag("Lets imported contributions be assigned to administrators."),
	"allow_deploy_tokens_and_keys_with_external_authn":           flag("Lets deploy tokens and deploy keys be used while external authorization is on. It counts only when external_authorization_service_url is empty."),
	"allow_possible_spam":                                        flag("Lets through everything Akismet or Spamcheck calls spam. The verdict is only logged: no content or user is blocked for it, and no CAPTCHA is asked for."),
	"allow_s3_compatible_storage_for_offline_transfer":           flag("Allows S3-compatible object storage for offline transfer. It counts only where offline_transfer_exports_enabled or offline_transfer_imports_enabled does, each of which needs a feature flag."),
	"allow_top_level_group_owners_to_create_service_accounts":    flag("Lets Owners of a top-level group create service accounts, which only administrators can otherwise. Enterprise Edition only."),
	"authn_data_retention_cleanup_enabled":                       flag("Permanently deletes sign-in history older than one year, and OAuth tokens and grants revoked over a month ago, in the background. Deleted records do not come back."),
	"auto_duo_code_review_enabled":                               flag("Has GitLab Duo review every merge request. GitLab drops it unless GitLab Duo features are on and the instance has the GitLab Duo Enterprise add-on.").overwrites(groupsAndProjects).premium(),
	"auto_duo_code_review_on_push_enabled":                       flag("Has GitLab Duo review a merge request again on every push. GitLab drops it unless GitLab Duo features are on and the instance has the GitLab Duo Enterprise add-on, and does not send this one back.").premium(),
	"background_operations_max_jobs":                             whole("Background operations that run at a time in each database, at least 1. The default is 10."),
	"billed_users_scan_per_day_limit":                            limit("requests a day that count billable users, per user and top-level group", 20000).behind("enforce_billed_users_scan_rate_limits"),
	"billed_users_scan_per_hour_limit":                           limit("requests an hour that count billable users, per user and top-level group", 2500).behind("enforce_billed_users_scan_rate_limits"),
	"billed_users_scan_per_minute_limit":                         limit("requests a minute that count billable users, per user and top-level group", 500).behind("enforce_billed_users_scan_rate_limits"),
	"bitbucket_server_import_limit":                              limit("Bitbucket Server repository list requests a minute per user while importing", 6),
	"block_jwt_for_reclaimed_paths":                              flag("Refuses CI/CD JWT and OIDC tokens to a project that took over a namespace path somebody else used. False lets such a project pass for the old one in whatever trusts those tokens. Ignored on GitLab.com."),
	"budget_cap_update_per_day_limit":                            limit("GitLab Credits cap mutations a day per user", 20000).behind("enforce_budget_cap_rate_limits").onGitLabCom(),
	"budget_cap_update_per_hour_limit":                           limit("GitLab Credits cap mutations an hour per user", 1000).behind("enforce_budget_cap_rate_limits").onGitLabCom(),
	"budget_cap_update_per_minute_limit":                         limit("GitLab Credits cap mutations a minute per user", 150).behind("enforce_budget_cap_rate_limits").onGitLabCom(),
	"built_in_project_templates_enabled":                         flag("Offers GitLab's built-in project templates when a project is created. Ignored on GitLab.com.").overwrites("group").premium(),
	"ci_cd_catalog_projects_allowlist":                           texts("Paths, or regular expressions that match a whole path, of the projects that may publish to the CI/CD Catalog. An empty list lets every project publish.").premium(),
	"ci_cd_catalog_projects_allowlist_raw":                       text("The same list as ci_cd_catalog_projects_allowlist in one text, an entry per line or separated by commas.").premium(),
	"ci_delete_pipelines_in_seconds_limit_human_readable":        text("Longest pipeline retention a project may set, as a duration such as 1 year."),
	"ci_job_telemetry_sampling_rate":                             number("Share of CI jobs whose telemetry is sent, from 0 to 1. Enterprise Edition only.").behind("ci_job_telemetry_settings", "ci_job_telemetry"),
	"ci_job_trace_update_interval":                               whole("Seconds between job log updates while nobody watches the log, from 3 to 3600. The default is 60."),
	"ci_job_trace_update_interval_when_being_watched":            whole("Seconds between job log updates while somebody watches the log, from 3 up to ci_job_trace_update_interval. The default is 3."),
	"ci_lint_api_require_authentication":                         flag("Requires authentication to lint a project's CI/CD configuration, public projects included."),
	"ci_max_caches_per_job":                                      whole("Caches one CI/CD job may define, at least 1. The default is 4."),
	"ci_max_job_candidates_per_pipeline":                         limit("jobs a pipeline configuration may define, counting the ones its rules leave out, up to 10000", 0).behind("ci_pipeline_job_candidates_limit"),
	"ci_max_runner_managers_per_runner":                          limit("managers of one runner; above it GitLab deletes the ones silent for two hours, the most stale first", 100000).behind("enforce_runner_manager_cap"),
	"ci_minutes_usage_projects_per_hour_limit":                   limit("compute minute usage queries an hour per user that list projects", 600).behind("enforce_ci_minutes_usage_rate_limits").onGitLabCom(),
	"ci_minutes_usage_projects_per_minute_limit":                 limit("compute minute usage queries a minute per user that list projects", 60).behind("enforce_ci_minutes_usage_rate_limits").onGitLabCom(),
	"ci_partitions_in_seconds_limit":                             whole("Deprecated: send ci_partitions_in_seconds_limit_human_readable. The same time in seconds, from one month to six, which GitLab does not send back."),
	"ci_partitions_in_seconds_limit_human_readable":              text("Time before the CI tables move to a new partition, as a duration from 1 month to 6 months. The default is 1 month."),
	"ci_runner_manager_cap_cleanup_backlog_limit":                whole("Deleted runner managers waiting for cleanup above which ci_max_runner_managers_per_runner stops deleting more, which it does only while GitLab's enforce_runner_manager_cap feature flag is on. A value below ci_stale_runner_managers_cleanup_backlog_limit stops the cleanup of stale managers there too, flag or not. The default is 10000."),
	"ci_runner_manager_cap_deletions_per_run":                    whole("Runner managers ci_max_runner_managers_per_runner deletes in one run. The default is 1000.").behind("enforce_runner_manager_cap"),
	"ci_runner_manager_creation_ceiling":                         limit("managers of one runner from which it can create no more", 150000).behind("enforce_runner_manager_ceiling"),
	"ci_stale_runner_managers_cleanup_backlog_limit":             whole("Deleted runner managers waiting for cleanup above which the cleanup of stale ones stops deleting more, or ci_runner_manager_cap_cleanup_backlog_limit when that is lower. The default is 5000."),
	"ci_stale_runner_managers_cleanup_deletions_per_run":         whole("Stale runner managers one run of the cleanup deletes. The default is 500."),
	"ci_telemetry_otel_endpoint":                                 text("Address of the OpenTelemetry collector CI job telemetry goes to. Enterprise Edition only.").behind("ci_job_telemetry_settings", "ci_job_telemetry").orNull(),
	"code_dropdown_custom_clients":                               objects("Clients the Code menu of a project offers to open it with, each with a name and an ssh_url_template or an http_url_template that holds {url} once. The list replaces the one there is.").holding(codeMenuClientMembers),
	"code_suggestions_api_rate_limit":                            whole("Code Suggestions requests a minute per user. The default is 60."),
	"credits_usage_per_day_limit":                                limit("GitLab Credits usage queries a day per user", 3000).behind("enforce_credits_usage_rate_limits").onGitLabCom(),
	"credits_usage_per_hour_limit":                               limit("GitLab Credits usage queries an hour per user", 300).behind("enforce_credits_usage_rate_limits").onGitLabCom(),
	"credits_usage_per_minute_limit":                             limit("GitLab Credits usage queries a minute per user", 60).behind("enforce_credits_usage_rate_limits").onGitLabCom(),
	"cross_reference_checks_limit":                               limit("references a minute per user that GitLab checks for \"mentioned in\" notes", 800).behind("enforce_cross_reference_limits"),
	"cube_api_base_url":                                          text("Address of the Cube API of product analytics. product_analytics_enabled cannot be true without it.").doesNothing().ultimate().orNull(),
	"cube_api_key":                                               text("API key of the Cube API of product analytics. A credential. product_analytics_enabled cannot be true without it.").doesNothing().ultimate().orNull(),
	"dast_configuration_show_limit":                              limit("views a minute per user of the DAST configuration page", 0).behind("dast_configuration_rate_limit").ultimate(),
	"deactivation_email_additional_text":                         text("Text added to the email a user gets when their account is deactivated, which is sent only while user_deactivation_emails_enabled is on.").orNull(),
	"default_dark_syntax_highlighting_theme":                     whole("ID of the syntax highlighting theme new and signed-out users see in dark mode. The default is 2."),
	"default_remove_source_branch_after_merge":                   flag("Selects Delete source branch by default in new projects."),
	"default_search_scope": text("Scope a search opens on when the user names none. issues is the old name of work_items, which GitLab keeps for the API.",
		"system default", "projects", "groups", "blobs", "work_items", "issues", "merge_requests", "wiki_blobs", "commits", "notes", "milestones", "users", "snippet_titles"),
	"delay_user_account_self_deletion":                     flag("Waits seven days before deleting an account whose user asked to delete it, when that user has commented or has created an issue or a merge request. Any other account is deleted at once."),
	"delete_merged_branches_limit":                         limit("requests a minute per user to delete every merged branch", 0).behind("delete_merged_branches_rate_limit"),
	"deny_all_requests_except_allowed":                     flag("Blocks every outbound request of the instance except to the addresses in outbound_local_requests_whitelist. Webhooks, integrations and GitLab Duo stop working until their hosts are on it."),
	"dependency_firewall_policies_per_configuration_limit": whole("Dependency firewall policies one security policy project may enable, from 0 to 20, unless its top-level group has a limit of its own. The default is 5.").behind("dependency_firewall_access").ultimate(),
	"dependency_management_settings": object("Limits of the security update scheduler: security_update_scheduler_max_concurrency, jobs at a time from 0 (no limit) to 200, and " +
		"security_update_scheduler_project_period_in_seconds, seconds between two runs for one project from 0 (no wait) to 86400. A member left out keeps its value.").holding(dependencyManagementMembers).ultimate(),
	"dependency_scanning_sbom_scan_api_download_limit": limit("scan result downloads an hour per project through the dependency scanning SBOM API", 6000).ultimate(),
	"dependency_scanning_sbom_scan_api_upload_limit":   limit("SBOM uploads an hour per project through the dependency scanning SBOM API", 400).ultimate(),
	"description_and_note_max_size":                    whole("Bytes a description or a comment may hold, at least 1. The default is 1048576."),
	"diff_max_commits":                                 whole("Diff commits a merge request may have, at least 1. The default is 1000000."),
	"diff_max_versions":                                whole("Diff versions a merge request may have, at least 1. The default is 1000."),
	"disable_invite_members":                           flag("Stops Owners and Maintainers from inviting members to any group or project of the instance. No effect on GitLab.com, and GitLab does not send this one back.").premium(),
	"disabled_direct_code_suggestions":                 flag("Sends Code Suggestions through the instance instead of straight from the editor. Needs a GitLab Duo add-on.").premium(),
	"display_gitlab_credits_user_data":                 flag("Shows each user's name and credit use on the GitLab Credits dashboard. On GitLab.com each top-level group decides instead.").premium(),
	"domain_allowlist_raw":                             text("The same list as domain_allowlist in one text, a domain per line. While it holds any, nobody can sign up with an email of another domain."),
	"domain_denylist_raw":                              text("The same list as domain_denylist in one text, a domain per line. Nobody can sign up with an email of these domains while domain_denylist_enabled is on."),
	"duo_agent_platform_concurrent_sessions_limit":     whole("Meant as the maximum number of GitLab Duo Agent Platform sessions active at a time on the instance. The default is 0.").doesNothing().premium(),
	"duo_agent_platform_enabled":                       flag("Turns GitLab Duo Agent Platform on or off for the instance. False also turns off remote flows, foundational flows, scheduled automations, custom agents, custom flows and external agents, and locks them off, which is written over the values of groups and projects. On GitLab.com each top-level group decides instead.").premium(),
	"duo_auto_mode_availability":                       text("Whether an agent may run without asking for each tool: on or off by default, or off with no group able to turn it on.", availabilityLevels...).overwritesUnlocked(groupsAndProjects).premium(),
	"duo_auto_mode_enabled":                            flag("Whether an agent may run without asking for each tool. duo_auto_mode_availability sets this and its lock together.").overwritesUnlocked(groupsAndProjects).premium(),
	"duo_availability": text("GitLab Duo for the whole instance: always_on and never_on lock it, default_on and default_off let groups choose. "+
		"never_on also turns off its experiment and beta features.", "always_on", "default_on", "default_off", "never_on").overwrites(groupsAndProjects).premium(),
	"duo_chat_expiration_column":                   text("What duo_chat_expiration_days counts from.", "last_updated_at", "created_at").premium(),
	"duo_chat_expiration_days":                     whole("Days before GitLab Duo Chat conversations are deleted, from 1 to 30.").premium(),
	"duo_cli_enabled":                              flag("Lets users of the instance use the GitLab Duo CLI.").premium(),
	"duo_code_review_decisions_enabled":            flag("Lets GitLab Duo approve merge requests and request changes on them. GitLab drops it unless GitLab Duo features, duo_foundational_flows_enabled and instance_level_ai_beta_features_enabled are on and the instance has the GitLab Duo Enterprise add-on.").premium(),
	"duo_code_review_default_level":                text("Depth of a GitLab Duo code review when nobody chooses one. standard is saved as lite while duo_code_review_level_allowed is false. GitLab drops it unless GitLab Duo features, duo_foundational_flows_enabled and instance_level_ai_beta_features_enabled are on.", "lite", "standard").overwrites(groupsAndProjects).premium(),
	"duo_code_review_level_allowed":                flag("Allows GitLab Duo code reviews of the standard level. GitLab drops it unless GitLab Duo features, duo_foundational_flows_enabled and instance_level_ai_beta_features_enabled are on.").overwrites(groupsAndProjects).premium(),
	"duo_code_suggestions_availability":            flag("Turns Code Suggestions on for groups to choose, or off with no group able to turn it on.").overwritesUnlocked(groupsAndProjects).premium(),
	"duo_code_suggestions_enabled":                 flag("Turns Code Suggestions on or off. False also locks it off for every group, and true removes that lock unless the patch sets lock_duo_code_suggestions_enabled. Ignored on GitLab.com.").overwritesUnlocked(groupsAndProjects).premium(),
	"duo_custom_agents_availability":               flag("Turns custom agents on for groups to choose, or off with no group able to turn them on.").overwritesUnlocked("group").premium(),
	"duo_custom_agents_enabled":                    flag("Allows custom agents.").overwritesUnlocked("group").premium(),
	"duo_custom_flows_availability":                flag("Turns custom flows on for groups to choose, or off with no group able to turn them on.").overwritesUnlocked("group").premium(),
	"duo_custom_flows_enabled":                     flag("Allows custom flows.").overwritesUnlocked("group").premium(),
	"duo_external_agents_availability":             flag("Turns external agents on for groups to choose, or off with no group able to turn them on.").overwritesUnlocked("group").premium(),
	"duo_external_agents_enabled":                  flag("Allows external agents.").overwritesUnlocked("group").premium(),
	"duo_foundational_flows_availability":          flag("Turns foundational flows on for groups to choose, or off with no group able to turn them on.").overwritesUnlocked(groupsAndProjects).premium(),
	"duo_foundational_flows_enabled":               flag("Allows foundational flows.").overwritesUnlocked(groupsAndProjects).premium(),
	"duo_namespace_access_rules":                   objects("Whose members may use which GitLab Duo features: each entry has a features list and a through_namespace object with the id of a group, or no through_namespace for everybody. The list replaces every rule there is, and an empty one removes them all.").holding(duoAccessRuleMembers).premium(),
	"duo_remote_flows_availability":                flag("Turns remote flows on for groups to choose, or off with no group able to turn them on.").overwritesUnlocked(groupsAndProjects).premium(),
	"duo_remote_flows_enabled":                     flag("Allows GitLab Duo flows to run on CI/CD runners. Ignored on GitLab.com.").overwritesUnlocked(groupsAndProjects).premium(),
	"duo_scheduled_automations_availability":       flag("Turns scheduled flows on for groups to choose, or off with no group able to turn them on. A flow runs on its schedule only while duo_remote_flows_enabled and instance_level_ai_beta_features_enabled are on too.").overwritesUnlocked(groupsAndProjects).premium(),
	"duo_scheduled_automations_enabled":            flag("Allows GitLab Duo flows to run on a schedule, which they do only while duo_remote_flows_enabled and instance_level_ai_beta_features_enabled are on too.").overwritesUnlocked(groupsAndProjects).premium(),
	"duo_template_project_id":                      whole("ID of the project whose custom instructions every GitLab Duo code review of the instance follows. Ignored on GitLab.com.").premium().orNull(),
	"duo_token_usage_tracking_enabled":             flag("Records the tokens each GitLab Duo Chat request uses, by user and model.").premium(),
	"duo_workflow_file_attachments_enabled":        flag("Lets users attach files to GitLab Duo Chat messages. On GitLab.com each top-level group decides instead.").premium(),
	"duo_workflow_oauth_application_id":            whole("ID of the OAuth application GitLab Duo Agent Platform signs in with. GitLab creates that application and sets this itself when the platform is set up.").premium().orNull(),
	"duo_workflows_default_image_registry":         text("Container registry the image of a GitLab Duo flow is pulled from, unless the flow or its project names an image. A value with a path is read as a whole image unless it ends in /. Ignored on GitLab.com.").premium().orNull(),
	"dynamic_client_registration_enabled":          flag("Lets OAuth clients such as MCP clients register themselves. False stops that and deletes, in the background, every OAuth application registered that way, which signs their users out."),
	"elastic_migration_worker_enabled":             flag("Runs the migrations of the advanced search index in the background.").premium().orRegistration(),
	"elasticsearch_advanced_search_pause_indexing": flag("Pauses the indexing of advanced search. Changes wait in the queue until it is false again.").premium().orRegistration(),
	"elasticsearch_aws_role_arn":                   text("ARN of the AWS role advanced search assumes to reach its cluster.").premium().orRegistration().orNull(),
	"elasticsearch_client_adapter":                 text("HTTP adapter of the Elasticsearch client. The default is typhoeus.", "typhoeus", "net_http").premium().orRegistration(),
	"elasticsearch_code_scope":                     flag("Offers code in advanced search. False deletes all code from the index, which has to be built again after it is true once more.").premium().orRegistration(),
	"elasticsearch_indexing_timeout_minutes":       whole("Minutes one advanced search indexing job may take. The default is 30.").premium().orRegistration(),
	"email_otp_enabled":                            flag("Offers one-time passwords by email as a second factor. Git then refuses the password of a user the code is required of, while access tokens keep working. Needs require_email_verification_on_account_locked and working outbound email, since a user who depends on it cannot sign in while email does not arrive."),
	"enable_language_server_restrictions":          flag("Refuses GitLab Language Server clients older than minimum_language_server_version. It counts only on GitLab Dedicated, or while GitLab's enforce_language_server_version feature flag is on."),
	"enabled_expanded_logging":                     flag("Logs in full what users send to GitLab Duo models and what the models answer, self-hosted or not, and the calls made to GitLab's own MCP server.").premium(),
	"enforce_email_subaddress_restrictions":        flag("Refuses a new or changed email that is the same address, subaddress aside, as a banned user's or as that of five accounts, and bans every active user who shares that address with a user being banned."),
	"enforce_granular_tokens": flag("Lets users create only fine-grained personal access tokens from the date in granular_tokens_enforced_after, which has to be set, in this patch or before. " +
		"The legacy tokens they have keep working, but cannot be rotated from then on."),
	"enforce_pipl_compliance":                                           flag("Enforces China's data protection law, the PIPL: emails the users GitLab counts as subject to it that their access will end, and lets administrators block and then delete them.").onGitLabCom(),
	"environment_delete_rows_limit_per_user":                            limit("deployment, job and merge request link rows a minute each user can delete with environments", 20000).behind("rate_limit_environment_delete_rows"),
	"epic_move_list_limit":                                              limit("epic board moves a minute per user", 200).behind("epic_move_list_rate_limit").premium(),
	"error_tracking_api_url":                                            text("Address of the backend of GitLab's integrated error tracking. A project is offered that only while GitLab's integrated_error_tracking feature flag is on.").orNull(),
	"error_tracking_enabled":                                            flag("Lets the backend at error_tracking_api_url, which it needs, take the errors of projects on integrated error tracking.").behind("gitlab_error_tracking"),
	"feature_flag_user_list_write_bytes_limit_per_user":                 limit("bytes of feature flag user lists a minute each user can write", 16777216).behind("rate_limit_feature_flag_user_list_write_bytes"),
	"fetch_observability_alerts_from_cloud":                             flag("Fetches observability alerts from GitLab's cloud service.").behind("observability_features").ultimate(),
	"force_pages_access_control":                                        flag("Turns off public access to every GitLab Pages site, whatever its project says. No effect while access control is off in the instance's GitLab Pages configuration."),
	"foundational_agents_default_enabled":                               flag("Whether foundational agents are on unless foundational_agents_statuses says otherwise. On GitLab.com each top-level group decides instead.").premium(),
	"foundational_agents_statuses":                                      objects("Foundational agents to turn on or off, each with its reference and enabled. The list replaces the one there is, and an agent left out follows foundational_agents_default_enabled, except an agent the instance does not offer, whose stored status GitLab keeps. On GitLab.com each top-level group decides instead.").holding(foundationalAgentMembers).premium(),
	"gitea_import_limit":                                                limit("Gitea repository list requests a minute per user while importing", 6),
	"gitlab_product_usage_data_enabled":                                 flag("Sends product usage data to GitLab. Not with snowplow_enabled, and the instance's GITLAB_PRODUCT_USAGE_DATA_ENABLED variable wins over it."),
	"global_search_block_anonymous_searches_enabled":                    flag("Refuses global search to visitors who are not signed in."),
	"global_search_code_enabled":                                        flag("Offers code in global search.").premium(),
	"global_search_commits_enabled":                                     flag("Offers commits in global search.").premium(),
	"global_search_groups_enabled":                                      flag("Offers groups in global search."),
	"global_search_limited_indexing_enabled":                            flag("Uses advanced search for global search while its indexing is limited to some namespaces, whose content is then all it finds.").premium().orRegistration(),
	"global_search_merge_requests_enabled":                              flag("Offers merge requests in global search."),
	"global_search_snippet_titles_enabled":                              flag("Offers snippet titles in global search."),
	"global_search_users_enabled":                                       flag("Offers users in global search."),
	"global_search_wiki_enabled":                                        flag("Offers wikis in global search.").premium(),
	"global_search_work_items_enabled":                                  flag("Offers issues, epics and other work items in global search."),
	"granular_tokens_enforced_after":                                    text("Date, as YYYY-MM-DD and today or later, from which enforce_granular_tokens applies. Today applies it at once.").orNull(),
	"graphql_participant_fields_request_limit":                          limit("GraphQL requests a minute per user, or per address signed out, that resolve participants or subscribed over 20 times", 100).behind("graphql_participant_fields_rate_limit"),
	"hand_raise_lead_create_limit":                                      limit("sales contact requests an hour per user", 10).onGitLabCom(),
	"helm_max_packages_count":                                           whole("Helm packages a channel's index lists, at least 1. The default is 1000."),
	"iframe_rendering_allowlist":                                        texts("IDs of the embed providers whose content users can embed, such as youtube, figma or miro."),
	"iframe_rendering_allowlist_raw":                                    text("The same list as iframe_rendering_allowlist in one text, an ID per line or separated by commas."),
	"iframe_rendering_enabled":                                          flag("Renders embedded content of the providers in iframe_rendering_allowlist."),
	"insights_query_limit":                                              limit("Insights chart queries a minute in a group or project per user, or per address signed out", 0).ultimate(),
	"instance_level_ai_beta_features_enabled":                           flag("Allows GitLab Duo's experiment and beta features on the instance. On GitLab.com each top-level group decides instead.").premium(),
	"instance_token_prefix":                                             text("Prefix of the tokens the instance creates from now on, up to 20 characters. gl is reserved.").behind("custom_prefix_for_all_token_types"),
	"invitation_flow_enforcement":                                       flag("Meant to add invited users and groups only once they accept the invitation.").doesNothing(),
	"ipv6_rate_limit_prefix_length":                                     whole("Network prefix, from 48 to 128, whose IPv6 addresses share one counter in the limits per address. 128 counts each address apart; the default is 64.").behind("rate_limiter_bucket_ipv6_by_prefix"),
	"issues_analytics_limit":                                            limit("issue analytics requests a minute per user in a group or project", 60).behind("issues_analytics_rate_limit_enforce").premium(),
	"jira_connect_additional_audience_url":                              text("Address accepted, besides the instance's own, as the audience of requests from the GitLab for Jira Cloud app.").orNull(),
	"jira_connect_domain_allowlist":                                     texts("Jira domains that may install the GitLab for Jira Cloud app. An empty list allows every one."),
	"jira_connect_domain_allowlist_raw":                                 text("The same list as jira_connect_domain_allowlist in one text, a domain per line or separated by commas."),
	"jira_forge_app_id":                                                 text("Atlassian Forge app IDs of the GitLab for Jira Cloud app, separated by commas or lines, that its requests are verified against.").orNull(),
	"kroki_diagram_proxy_enabled":                                       flag("Fetches Kroki diagrams through GitLab instead of from the reader's browser."),
	"lock_ai_audit_events_storage_enabled":                              flag("Stops groups and projects from changing ai_audit_events_storage_enabled.").premium(),
	"lock_ai_governance_dap_dashboard_enabled":                          flag("Stops groups and projects from changing ai_governance_dap_dashboard_enabled.").behind("ai_governance_settings_page", "ai_governance_session_gate").premium(),
	"lock_ai_governance_enabled":                                        flag("Stops groups and projects from changing ai_governance_enabled.").premium(),
	"lock_ai_governance_external_agents_dashboard_enabled":              flag("Stops groups and projects from changing ai_governance_external_agents_dashboard_enabled.").behind("ai_governance_settings_page", "ai_governance_session_gate").premium(),
	"lock_ai_governance_mcp_auditing_enabled":                           flag("Stops groups and projects from changing ai_governance_mcp_auditing_enabled.").behind("ai_governance_settings_page", "ai_governance_session_gate").premium(),
	"lock_built_in_project_templates_enabled":                           flag("Stops groups from changing built_in_project_templates_enabled. Ignored on GitLab.com.").premium(),
	"lock_duo_code_suggestions_enabled":                                 flag("Stops groups from changing duo_code_suggestions_enabled. Always true while that is false. Ignored on GitLab.com.").premium(),
	"lock_duo_custom_agents_enabled":                                    flag("Stops groups from changing duo_custom_agents_enabled.").premium(),
	"lock_duo_custom_flows_enabled":                                     flag("Stops groups from changing duo_custom_flows_enabled.").premium(),
	"lock_duo_external_agents_enabled":                                  flag("Stops groups from changing duo_external_agents_enabled.").premium(),
	"lock_duo_remote_flows_enabled":                                     flag("Stops groups and projects from changing duo_remote_flows_enabled. GitLab does not send this one back.").premium(),
	"lock_duo_scheduled_automations_enabled":                            flag("Stops groups from changing duo_scheduled_automations_enabled. GitLab does not send this one back.").premium(),
	"lock_model_prompt_cache_enabled":                                   flag("Holds every group and project to the instance's model_prompt_cache_enabled.").premium(),
	"lock_require_sha_for_merge":                                        flag("Holds every group to the instance's require_sha_for_merge, the ones created later included."),
	"lock_resource_access_token_notify_inherited":                       flag("Holds every group to the instance's resource_access_token_notify_inherited."),
	"logging_field_dual_emit_target":                                    whole("Version of the log field names written beside logging_field_schema_version, and later than it.").oneOf(1).orNull().behind("logging_field_variant_versioning"),
	"logging_field_schema_version":                                      whole("Version of the names GitLab gives the fields of its logs. It cannot go back to an earlier one.").oneOf(0, 1).behind("logging_field_variant_versioning"),
	"make_profile_private":                                              flag("Lets users make their profile private. False makes every profile public, the ones set to private included.").premium(),
	"math_rendering_limits_enabled":                                     flag("Limits how much math one Markdown text renders, which protects the page from a text made to be slow, unless its group says otherwise."),
	"max_artifacts_content_include_size":                                whole("Bytes an artifact may hold to be included as the configuration of a child pipeline. The default is 5242880."),
	"max_github_response_json_value_count":                              limit("JSON values in one API response of a GitHub Enterprise server, estimated; github.com is not limited", 250000),
	"max_http_decompressed_size":                                        limit("MiB a compressed response to an outbound request may decompress to", 100),
	"max_http_response_csv_structural_chars":                            limit("fields in a CSV response to an outbound request, estimated", 250000),
	"max_http_response_json_depth":                                      limit("levels a JSON response to an outbound request may nest", 32),
	"max_http_response_json_structural_chars":                           limit("values in a JSON response to an outbound request, estimated", 1000000),
	"max_http_response_xml_structural_chars":                            limit("elements and attributes in an XML response to an outbound request, estimated", 250000),
	"max_import_record_size":                                            limit("MiB one imported record, such as a merge request, may take", 50),
	"max_pages_custom_domains_per_project":                              limit("custom GitLab Pages domains per project", 0),
	"max_refs_per_push":                                                 limit("branches and tags one push may change", 0).behind("git_push_ref_limit_enforce"),
	"mcp_server_enabled":                                                flag("Serves GitLab's own MCP server. False disconnects every MCP client that uses it; this server does not depend on it. On GitLab.com each top-level group decides instead."),
	"merge_request_branches_autocomplete_request_limit":                 limit("merge request branch autocomplete requests a minute per user", 300).behind("merge_request_branches_autocomplete_rate_limit"),
	"merge_request_branches_autocomplete_unauthenticated_request_limit": limit("merge request branch autocomplete requests a minute per address signed out", 10).behind("merge_request_branches_autocomplete_rate_limit"),
	"merge_request_closes_issues_request_limit":                         limit("requests a minute per user, or per address signed out, for the issues a merge closes on an external tracker", 2500).behind("merge_request_closes_issues_rate_limit"),
	"merge_request_diff_download_request_limit":                         limit("merge request .diff and .patch downloads a minute per user, or per address signed out", 120).behind("merge_request_diff_download_rate_limit"),
	"merge_request_notes_index_unauthenticated_limit":                   limit("requests a minute per address signed out for new merge request comments", 60).behind("merge_request_notes_index_unauthenticated_rate_limit"),
	"merge_requests_merge_ref_limit":                                    limit("API requests a minute per user, or per address signed out, for the merge ref of a merge request", 0),
	"merge_requests_read_diffs_limit":                                   limit("API requests a minute per user, or per address signed out, for merge request changes, diffs and versions", 300).behind("merge_requests_read_diffs_rate_limit_enforce"),
	"merge_requests_update_limit":                                       limit("merge request updates a minute per user", 600).behind("merge_requests_update_rate_limit"),
	"merge_train_removal_limit_per_user":                                limit("merge requests a minute each user can take off merge trains", 30).behind("rate_limit_merge_train_removal").premium(),
	"minimum_language_server_version":                                   text("Oldest GitLab Language Server version accepted while enable_language_server_restrictions is on, as 1.2.3. It counts only on GitLab Dedicated, or while GitLab's enforce_language_server_version feature flag is on."),
	"ml_experiment_tracking_run_retention_days":                         whole("Days a model experiment run that no model version uses is kept, up to 36500, counted from its creation or its last update. It is then deleted for good, and GitLab documents the same for an experiment left with no runs. The first deletion comes no earlier than that many days after retention is turned on. 0, the default, keeps them all.").behind("ml_delete_expired_experiment_runs"),
	"mldsa44_ed25519_key_restriction":                                   smallestKey("MLDSA44_ED25519", "GitLab refuses the setting in FIPS mode.").oneOf(0, 512, -1),
	"model_prompt_cache_enabled":                                        flag("Lets GitLab Duo's model providers cache prompts.").premium(),
	"namespace_aggregation_schedule_lease_duration_in_seconds":          whole("Seconds between two refreshes of a namespace's storage statistics. The default is 300."),
	"oauth_access_token_expires_in":                                     whole("Seconds a new OAuth access token lives, from 300 to 7200. The default is 7200, and tokens already issued keep their own.").orNull(),
	"observability_backend_ssl_verification_enabled":                    flag("Verifies the certificate of the service fetch_observability_alerts_from_cloud asks. False accepts any.").behind("observability_features").ultimate(),
	"offline_transfer_exports_enabled":                                  flag("Allows groups and projects to be exported by offline transfer. GitLab's pages for it need its offline_transfer_ui feature flag as well.").behind("offline_transfer_exports"),
	"offline_transfer_imports_enabled":                                  flag("Allows groups and projects to be imported by offline transfer. GitLab's pages for it need its offline_transfer_ui feature flag as well.").behind("offline_transfer_imports"),
	"orbit_auto_index_root_namespace":                                   flag("Indexes every top-level group for GitLab Orbit, except the ones excluded from it. Ignored on GitLab.com.").premium(),
	"orbit_dap_enabled_by_default":                                      flag("Lets GitLab Duo Agent Platform use GitLab Orbit, which each user can still turn off for themselves. Ignored on GitLab.com.").premium(),
	"orbit_indexing_status_limit":                                       limit("GitLab Orbit indexing status requests a minute per user", 30).ultimate(),
	"orbit_item_counts_limit":                                           limit("GitLab Orbit item count requests a minute per user", 30).ultimate(),
	"orbit_query_limit":                                                 limit("GitLab Orbit queries a minute per user", 60).ultimate(),
	"orbit_rate_limit_allowlist_raw":                                    text("Usernames, up to 100 and separated by lines, commas or spaces, that the GitLab Orbit limits leave out.").ultimate(),
	"organization_cluster_agent_authorization_enabled":                  flag("Lets a GitLab agent for Kubernetes be authorized for its whole organization, and for groups and projects outside its own top-level group."),
	"pages_extra_deployments_default_expiry_seconds":                    whole("Seconds a parallel GitLab Pages deployment lives unless it says otherwise. 0 keeps them; the default is 86400.").premium(),
	"participant_walk_seconds_limit":                                    limit("seconds a minute per user, or per address signed out, spent finding participants of issues over REST", 120).behind("participant_walk_rate_limit"),
	"pg_ash_sample_interval_seconds":                                    whole("Seconds between two samples of the database's active sessions, from 1 to 60. Changing it deletes every sample taken."),
	"pg_ash_sampling_enabled":                                           flag("Samples the database's active sessions. No effect until pg_ash is installed."),
	"pipeline_execution_policies_per_configuration_limit":               whole("Pipeline execution policies one security policy project may enable, from 0 to 20, unless its top-level group has a limit of its own. The default is 5.").ultimate(),
	"plantuml_diagram_proxy_enabled":                                    flag("Fetches PlantUML diagrams through GitLab instead of from the reader's browser."),
	"policy_store_experiment_enabled":                                   flag("Makes the experimental Policy Store available to organizations and top-level groups, each of which still has to turn it on.").behind("security_policies_v2").ultimate(),
	"preview_billable_user_change_limit":                                limit("GraphQL previews a minute per user of a change in billable users", 0).behind("preview_billable_user_change_rate_limit"),
	"product_analytics_configurator_connection_string":                  text("Connection string of the product analytics configurator, with its user and password. A credential. product_analytics_enabled cannot be true without it.").doesNothing().ultimate().orNull(),
	"product_analytics_data_collector_host":                             text("Address of the collector of product analytics. product_analytics_enabled cannot be true without it.").doesNothing().ultimate().orNull(),
	"product_analytics_enabled":                                         flag("Turns on what GitLab 19.7 keeps of product analytics, the tracking key of a project in GraphQL. Needs cube_api_base_url, cube_api_key, product_analytics_data_collector_host and product_analytics_configurator_connection_string.").behind("product_analytics_features").ultimate(),
	"project_export_limit_per_root_namespace":                           limit("project exports every ten minutes in a top-level group or personal namespace", 0).behind("project_export_by_root_namespace_rate_limit"),
	"project_value_stream_analytics_limit":                              limit("value stream analytics requests a minute per user and project, or per address signed out", 0).behind("project_value_stream_analytics_rate_limit"),
	"protected_paths_for_get_request_raw":                               text("Paths, one per line, whose GET requests count toward the protected paths limit, which is on only while throttle_protected_paths_enabled is."),
	"protected_paths_raw":                                               text("The same list as protected_paths in one text, a path per line. A path left out, such as /users/sign_in, loses its limit against password guessing, which is on only while throttle_protected_paths_enabled is."),
	"reindexing_minimum_index_size":                                     whole("Bytes a database index needs before automatic reindexing considers it. The default is 1073741824."),
	"reindexing_minimum_relative_bloat_size":                            number("Share of an index, from 0 to 1, that has to be bloat before automatic reindexing rebuilds it. The default is 0.2."),
	"relation_export_batch_size":                                        whole("Records in each batch of a batched export. The default is 50."),
	"release_evidence_max_size_bytes":                                   limit("bytes one release evidence may take", 2097152).behind("release_evidence_size_limit"),
	"repository_read_request_limit":                                     limit("repository read requests a minute per user", 0).behind("enforce_repository_read_rate_limit"),
	"repository_read_request_limit_unauthenticated":                     limit("repository read requests a minute per address signed out", 0).behind("enforce_repository_read_rate_limit"),
	"repository_read_request_limit_unauthenticated_per_namespace":       limit("signed-out repository read requests a minute per top-level namespace", 0).behind("enforce_repository_read_rate_limit"),
	"require_email_verification_on_account_locked":                      flag("Locks a user who has no second factor and no single sign-on after a suspicious sign-in, until they enter a code sent by email. The API and Git refuse a locked user too, their tokens included. Needs working outbound email, since a user whose code does not arrive cannot sign in."),
	"require_sha_for_merge":                                             flag("Refuses an API merge that does not name the head commit in sha, unless its group says otherwise. GitLab turns it off in every group created from then on, unless lock_require_sha_for_merge is on."),
	"resource_access_token_notify_inherited":                            flag("Sends the expiry warning of a group or project access token to inherited members as well as direct ones, unless its group says otherwise."),
	"resource_usage_limits":                                             object("Limits Sidekiq workers are held to, as a rules list. The object replaces the one there is.").behind("enable_sidekiq_resource_usage_tracking", "sidekiq_throttling_middleware"),
	"root_moved_permanently_redirection":                                flag("Answers the root address with 301 instead of 302 to a visitor who is not signed in, for crawlers to index the page it redirects to."),
	"rubygems_package_requests_forwarding":                              flag("Meant to forward a request for a gem the package registry does not have to rubygems.org.").doesNothing().premium(),
	"scan_execution_policies_per_configuration_limit":                   whole("Scan execution policies one security policy project may enable, from 0 to 20, unless its top-level group has a limit of its own. The default is 5.").ultimate(),
	"scanned_resources_artifacts_count_limit":                           limit("DAST and API fuzzing artifacts read for a pipeline's scanned resources", 0).behindEither("scanned_resources_csv_limits", "for the CSV", "scanned_resources_graphql_limits", "for the GraphQL fields").ultimate(),
	"scanned_resources_artifacts_size_limit_megabytes":                  limit("megabytes of DAST and API fuzzing artifacts read for a pipeline's scanned resources", 0).behindEither("scanned_resources_csv_limits", "for the CSV", "scanned_resources_graphql_limits", "for the GraphQL fields").ultimate(),
	"scanned_resources_csv_download_limit":                              limit("scanned resources CSV downloads a minute per user", 0).behind("scanned_resources_csv_limits").ultimate(),
	"scanned_resources_pipelines_query_limit":                           limit("pipelines a minute per user whose scanned resources are queried", 0).behind("scanned_resources_graphql_limits").ultimate(),
	"seat_usage_export_limit":                                           limit("seat usage exports an hour per user and top-level group", 10).behind("enforce_billed_users_scan_rate_limits"),
	"secret_detection_service_auth_token":                               text("Token the instance signs in to the secret detection service with. A credential.").behind("use_secret_detection_service").onGitLabCom().ultimate().orNull(),
	"secret_detection_service_url":                                      text("Address of the secret detection service. An empty text leaves the detection to the instance itself.").behind("use_secret_detection_service").onGitLabCom().ultimate(),
	"security_mr_report_cache_lifetime_minutes":                         whole("Minutes the security reports of a merge request are cached, from 10 to 60. The default is 10.").premium().orNullForDefault(),
	"security_scan_stale_after_days":                                    whole("Days security scan data is kept, from 7 to 90, and then deleted for good. The default is 90, and 30 on GitLab.com.").premium().orNullForDefault(),
	"sentry_clientside_traces_sample_rate":                              number("Share of browser traces sent to Sentry, from 0 to 1, while sentry_enabled is on. The default is 0."),
	"show_migrate_from_jenkins_banner":                                  flag("Meant to show a banner on merge requests of projects with Jenkins pipelines that suggests moving to GitLab CI/CD.").doesNothing(),
	"sidekiq_timezone_override":                                         text("IANA time zone, such as America/Chicago, of every scheduled Sidekiq job. An empty text uses the one of the instance.").orNull(),
	"sign_in_restrictions": object("How users may sign in, with these members, each true or false: email_otp_enabled, disable_password_authentication_for_users_with_sso_identities, session_expire_from_init and root_moved_permanently_redirection, " +
		"which do what the settings of those names do, and require_minimum_email_based_otp_for_users_with_passwords, which with email_otp_enabled requires that code of every user who signs in with a password, so Git refuses their password too. The object replaces the one there is, so a member left out goes back to its default.").listing(signInRestrictionMembers),
	"subscription_usage_per_day_limit":                     limit("subscription and trial usage queries a day per user", 40000).behind("enforce_subscription_usage_rate_limits").onGitLabCom(),
	"subscription_usage_per_hour_limit":                    limit("subscription and trial usage queries an hour per user", 10000).behind("enforce_subscription_usage_rate_limits").onGitLabCom(),
	"subscription_usage_per_minute_limit":                  limit("subscription and trial usage queries a minute per user", 300).behind("enforce_subscription_usage_rate_limits").onGitLabCom(),
	"subscriptions_payment_form_per_hour_limit":            limit("payment form requests an hour per user, or per address while verifying an identity", 35).behind("enforce_subscriptions_payment_form_rate_limits").onGitLabCom(),
	"subscriptions_validate_payment_method_per_hour_limit": limit("payment method checks an hour per user, or per address while verifying an identity", 10).behind("enforce_subscriptions_payment_form_rate_limits").onGitLabCom(),
	"terraform_state_encryption_enabled":                   flag("Encrypts the Terraform state files stored from now on."),
	"third_party_agents_direct_access_limit":               limit("requests a minute per user for the direct access token of a third-party agent", 50).behind("third_party_agents_direct_access_rate_limit").premium(),
	"tool_approval_for_session_availability":               text("Whether a user may approve a tool for a whole agent session: on or off by default, or off with no group able to turn it on.", availabilityLevels...).premium(),
	"tool_approval_for_session_enabled":                    flag("Whether a user may approve a tool for a whole agent session. tool_approval_for_session_availability sets this and its lock together.").premium(),
	"top_level_group_creation_enabled":                     flag("Lets users create top-level groups through the API. False refuses that to administrators as well, except on GitLab.com. GitLab's pages still create them. Enterprise Edition only."),
	"track_namespace_visits_limit":                         limit("group and project visits tracked a minute per user", 60).behind("enforce_track_namespace_visits_rate_limit"),
	"trial_create_limit":                                   limit("trial requests an hour per user", 10).onGitLabCom(),
	"usage_ping_generation_enabled":                        flag("Generates the Service Ping payload. False leaves the instance none to review or send."),
	"use_nats_for_audit_streaming":                         flag("Streams audit events through NATS JetStream, which has to be configured. It counts only while GitLab's audit_event_streaming_via_nats or audit_event_streaming_nats_auto_route feature flag is on, and what goes that way is delivered only while audit_event_streaming_nats_consumer is.").premium(),
	"user_add_on_assignment_bulk_create_limit":             limit("bulk add-on seat assignments a minute per user", 0),
	"vac_project_ids_raw":                                  text("IDs, separated by commas or lines, of the projects that try the experimental tracking of vulnerabilities across several branches. It counts only on GitLab Dedicated, and only while GitLab's vulnerabilities_across_contexts feature flag is off: on, as it is by default, every project has the tracking.").ultimate(),
	"value_stream_stage_metrics_limit":                     limit("value stream stage metrics a minute per user, or per address signed out, over GraphQL", 0).behind("vsa_stage_metrics_rate_limit"),
	"vscode_extension_marketplace": object("Extension marketplace of the Web IDE and Workspaces: enabled, preset (open_vsx or custom) and, for custom, custom_values with item_url, service_url and resource_url_template. " +
		"The object replaces the one there is.").holding(extensionMarketplaceMembers).movedTo(extensionMarketplaceSettings),
	"vscode_extension_marketplace_enabled":                        flag("Turns on the extension marketplace of the Web IDE and Workspaces."),
	"vscode_extension_marketplace_extension_host_domain":          text("Domain the Web IDE runs extensions on, apart from the instance's own."),
	"vscode_extension_marketplace_single_origin_fallback_enabled": flag("Runs Web IDE extensions on the instance's own domain when the extension host domain does not answer. GitLab calls that a high-severity security risk and advises false."),
	"vulnerability_bulk_dismiss_per_hour_limit":                   limit("bulk vulnerability dismissals an hour per user", 0).behind("enforce_vulnerability_bulk_dismiss_rate_limit").ultimate(),
	"vulnerability_bulk_dismiss_per_minute_limit":                 limit("bulk vulnerability dismissals a minute per user", 0).behind("enforce_vulnerability_bulk_dismiss_rate_limit").ultimate(),
	"vulnerability_management_policies_per_configuration_limit":   whole("Vulnerability management policies one security policy project may enable, from 0 to 20, unless its top-level group has a limit of its own. The default is 5.").ultimate(),
	"vulnerability_severity_override_per_hour_limit":              limit("bulk vulnerability severity changes an hour per user", 0).behind("enforce_vulnerability_severity_override_rate_limit").ultimate(),
	"vulnerability_severity_override_per_minute_limit":            limit("bulk vulnerability severity changes a minute per user", 0).behind("enforce_vulnerability_severity_override_rate_limit").ultimate(),
	"wiki_asciidoc_allow_uri_includes":                            flag("Lets the wiki pages and repository files written in AsciiDoc or Markdown include content from other addresses, which GitLab then requests."),
	"zoekt_auto_index_root_namespace":                             flag("Indexes every top-level group for exact code search. Ignored on GitLab.com.").premium(),
	"zoekt_cache_response":                                        flag("Caches exact code search results for a short time.").premium(),
	"zoekt_cpu_to_tasks_ratio":                                    number("Indexing tasks an exact code search node takes for each CPU it has. The default is 1.").premium(),
	"zoekt_default_number_of_replicas":                            whole("Copies of each namespace's exact code search index. The default is 1.").premium(),
	"zoekt_force_reindexing_percentage":                           number("Chance, as a percentage, that an indexing task rebuilds the whole index. The default is 0.25.").premium(),
	"zoekt_indexed_file_size_limit":                               text("Largest file exact code search indexes, as 512KB or 1MB. The default is 1MB.").premium(),
	"zoekt_indexing_enabled":                                      flag("Indexes code for exact code search.").premium(),
	"zoekt_indexing_parallelism":                                  whole("Processes one exact code search indexing task uses. The default is 1.").premium(),
	"zoekt_indexing_paused":                                       flag("Pauses the indexing of exact code search.").premium(),
	"zoekt_indexing_timeout":                                      text("Time exact code search has to index one project, as 30m, 2h or 1d. The default is 30m.").premium(),
	"zoekt_initial_indexing_limit":                                whole("Pending indices one exact code search node starts to index at a time, from 1 to 100. The default is 1.").premium(),
	"zoekt_lost_node_threshold":                                   text("Time an exact code search node may be offline before it is deleted, as 30m, 2h or 1d. 0 deletes none; the default is 12h.").premium(),
	"zoekt_max_projects_for_legacy_search":                        whole("Projects one code search covers where exact code search has to name each one; the rest are left out and the results say so. The default is 1000.").premium(),
	"zoekt_max_restarts_15m":                                      whole("Restarts in 15 minutes an exact code search node may have before it counts as unhealthy. The default is 2.").premium(),
	"zoekt_maximum_files":                                         whole("Files of one project exact code search indexes. The default is 500000.").premium(),
	"zoekt_rollout_batch_size":                                    whole("Namespaces one rollout of exact code search indexes. The default is 32.").premium(),
	"zoekt_rollout_retry_interval":                                text("Time before exact code search tries a failed namespace again, as 30m, 2h or 1d. 0 never does; the default is 1d.").premium(),
	"zoekt_search_enabled":                                        flag("Answers code searches with exact code search.").premium(),
	"zoekt_trigram_max":                                           whole("Trigrams one file may have and still be indexed for exact code search. The default is 20000.").premium(),
}

// availabilityLevels are the three levels Ai::ToolApprovalHelper maps to a
// setting and its lock.
var availabilityLevels = []string{"default_on", "default_off", "never_on"}
