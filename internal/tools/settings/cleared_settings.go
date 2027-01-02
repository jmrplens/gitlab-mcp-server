// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package settings

import (
	"maps"
	"slices"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// takesNoNull is what the refusal of a null says of a setting that takes none.
const takesNoNull = `%s takes no null: send the value it has to hold, which for a text or a list is "" or [] to empty it`

// clearableSettings is the edit that clears every setting client-go models
// and GitLab starts without: a limit nobody set, an address or a credential
// nobody gave. Null is how an administrator takes one of those away again,
// and for some the only way, since the least max_personal_access_token_lifetime
// accepts is 1.
//
// GitLab 19.7 stores no value for these on a new instance, and its model takes
// null for each while nothing that needs the value is on, which it answers
// with a 400 that names it. Two more, security_mr_report_cache_lifetime_minutes
// and security_scan_stale_after_days, answer null with their default. The other
// settings client-go models have no place here: a column that is never null, a
// default of their own a null would erase, or a writer that meets null by
// keeping what was there or by failing.
//
// The names are written out, one a line, because the 1:1 audit reads them from
// here and holds each to the wait that says client-go cannot send its null.
func clearableSettings() toolutil.BodyEdit {
	return toolutil.BodyEdit{Set: map[string]any{
		"abuse_notification_email":                       nil,
		"admin_notification_email":                       nil,
		"after_sign_out_path":                            nil,
		"after_sign_up_text":                             nil,
		"akismet_api_key":                                nil,
		"archive_builds_in_human_readable":               nil,
		"asset_proxy_secret_key":                         nil,
		"asset_proxy_url":                                nil,
		"auto_devops_domain":                             nil,
		"custom_http_clone_url_root":                     nil,
		"default_branch_name":                            nil,
		"default_ci_config_path":                         nil,
		"eks_access_key_id":                              nil,
		"eks_account_id":                                 nil,
		"eks_secret_access_key":                          nil,
		"elasticsearch_aws_access_key":                   nil,
		"elasticsearch_aws_secret_access_key":            nil,
		"elasticsearch_password":                         nil,
		"elasticsearch_username":                         nil,
		"email_additional_text":                          nil,
		"email_restrictions":                             nil,
		"external_auth_client_cert":                      nil,
		"external_auth_client_key":                       nil,
		"external_auth_client_key_pass":                  nil,
		"external_authorization_service_url":             nil,
		"external_pipeline_validation_service_timeout":   nil,
		"external_pipeline_validation_service_token":     nil,
		"external_pipeline_validation_service_url":       nil,
		"failed_login_attempts_unlock_period_in_minutes": nil,
		"file_template_project_id":                       nil,
		"group_runner_token_expiration_interval":         nil,
		"help_page_support_url":                          nil,
		"help_page_text":                                 nil,
		"home_page_url":                                  nil,
		"jira_connect_application_key":                   nil,
		"jira_connect_proxy_url":                         nil,
		"kroki_url":                                      nil,
		"mailgun_signing_key":                            nil,
		"maintenance_mode_message":                       nil,
		"max_login_attempts":                             nil,
		"max_personal_access_token_lifetime":             nil,
		"max_ssh_key_lifetime":                           nil,
		"o11y_provisioner_api_key":                       nil,
		"performance_bar_allowed_group_id":               nil,
		"performance_bar_allowed_group_path":             nil,
		"plantuml_url":                                   nil,
		"project_runner_token_expiration_interval":       nil,
		"rate_limiting_response_text":                    nil,
		"recaptcha_private_key":                          nil,
		"recaptcha_site_key":                             nil,
		"receive_max_input_size":                         nil,
		"runner_token_expiration_interval":               nil,
		"secret_detection_revocation_token_types_url":    nil,
		"secret_detection_token_revocation_token":        nil,
		"secret_detection_token_revocation_url":          nil,
		"security_mr_report_cache_lifetime_minutes":      nil,
		"security_scan_stale_after_days":                 nil,
		"security_txt_content":                           nil,
		"sentry_clientside_dsn":                          nil,
		"sentry_dsn":                                     nil,
		"sentry_environment":                             nil,
		"shared_runners_text":                            nil,
		"slack_app_id":                                   nil,
		"slack_app_secret":                               nil,
		"slack_app_signing_secret":                       nil,
		"slack_app_verification_token":                   nil,
		"snowplow_app_id":                                nil,
		"snowplow_collector_hostname":                    nil,
		"snowplow_cookie_domain":                         nil,
		"snowplow_database_collector_hostname":           nil,
		"sourcegraph_url":                                nil,
		"spam_check_api_key":                             nil,
		"spam_check_endpoint_url":                        nil,
		"static_objects_external_storage_auth_token":     nil,
		"static_objects_external_storage_url":            nil,
		"user_default_internal_regex":                    nil,
	}}
}

// clearSettings returns the request option that writes the nulls of patch into
// the body, for the settings client-go models: its options struct holds each
// in a pointer tagged omitempty, so a null decoded into it is left out of the
// request and GitLab never hears of it.
//
// client-go reads a name in any case, so two spellings of one name are one
// setting, and the last in the order the patch is encoded decides, as it does
// for a value.
func clearSettings(patch map[string]any) gl.RequestOptionFunc {
	edit := clearableSettings()
	cleared := map[string]bool{}
	for _, key := range slices.Sorted(maps.Keys(patch)) {
		cleared[strings.ToLower(key)] = patch[key] == nil
	}
	maps.DeleteFunc(edit.Set, func(name string, _ any) bool { return !cleared[name] })
	return toolutil.EditJSONBody(edit)
}
