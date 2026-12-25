// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// guarded_settings.go describes the settings the served input schema names one
// by one. The patch is an open object of some eight hundred settings, and
// describing them all would cost every client that lists the tool more tokens
// than the rest of its group; so the schema carries the ones a wrong value is
// expensive for, those that can keep people out of the instance or destroy
// data, and the closed lists of values. What the server knows of the others is
// read with admin.settings_get and its names.

package settings

import "maps"

// guardedSettings are the settings client-go models that can keep people or
// programs out of the instance, or delete what does not come back. Each was
// read against GitLab 19.7.0-ee beside lib/api/settings.rb: the sessions
// controller for the passwords, lib/gitlab/auth/two_factor_auth_verifier.rb
// for two-factor authentication, lib/api/api_guard.rb for admin_mode, and
// PersonalAccessToken.find_by_token for disable_personal_access_tokens, which
// is why that one cannot be undone the way it was done.
var guardedSettings = map[string]settingSpec{
	"admin_mode": flag("Has administrators sign in again before administrative tasks. An access token then needs the admin_mode scope for them, " +
		"so with a token that lacks it this route stops answering and cannot turn it off again."),
	"deactivate_dormant_users": flag("Deactivates, every day, the users with no activity for deactivate_dormant_users_period days. They have to sign in to come back."),
	"delete_inactive_projects": flag("Deletes projects with no activity for inactive_projects_delete_after_months months, after a warning by email."),
	"delete_unconfirmed_users": flag("Deletes users who have not confirmed their email unconfirmed_users_delete_after_days days after they signed up.").premium(),
	"disable_password_authentication_for_users_with_sso_identities": flag("Refuses the GitLab password of every user with an SSO identity in the web interface, " +
		"so they cannot sign in while the provider is down."),
	"disable_personal_access_tokens": flag("Refuses every personal access token of the instance. The API cannot undo it with one: " +
		"if this server uses a personal access token, it stops working at once.").premium(),
	"disabled_oauth_sign_in_sources": texts("OAuth providers nobody can sign in with. A user with no other way in is locked out."),
	"external_authorization_service_enabled": flag("Asks an external service before it grants access to a project. While the service refuses or does not answer, nobody but administrators opens one. " +
		"True needs external_authorization_service_url, _timeout and _default_label in the patch."),
	"maintenance_mode": flag("Refuses every write to the instance, over the web, the API and Git, until it is false again. This route keeps answering.").premium(),
	"max_personal_access_token_lifetime": whole("Longest life of an access token, in days. Setting or lowering it revokes the tokens that expire later, " +
		"the one this server uses included.").ultimate(),
	"password_authentication_enabled_for_git": flag("Accepts GitLab passwords for Git over HTTP(S). False breaks every clone and push that sends one, while access tokens keep working."),
	"password_authentication_enabled_for_web": flag("Accepts GitLab passwords in the web interface. False locks out everyone with no working SSO or LDAP sign-in, administrators included."),
	"require_admin_two_factor_authentication": flag("Has every administrator set up two-factor authentication before anything else in the web interface, once two_factor_grace_period is over."),
	"require_two_factor_authentication": flag("Has every user set up two-factor authentication before anything else in the web interface, once two_factor_grace_period is over. " +
		"True needs two_factor_grace_period in the patch."),
	"signup_enabled":          flag("Lets anyone who reaches the instance create an account. False leaves that to administrators."),
	"two_factor_grace_period": whole("Hours a user may put off the two-factor authentication the instance requires. 0 gives none."),
}

// guardedUnmodeledSettings are the settings of [unmodeledSettings] named for
// the same reason.
var guardedUnmodeledSettings = []string{
	"authn_data_retention_cleanup_enabled",
	"deny_all_requests_except_allowed",
	"dynamic_client_registration_enabled",
	"elasticsearch_code_scope",
	"email_otp_enabled",
	"enforce_granular_tokens",
	"granular_tokens_enforced_after",
	"ml_experiment_tracking_run_retention_days",
	"require_email_verification_on_account_locked",
	"security_scan_stale_after_days",
	"sign_in_restrictions",
}

// knownSettings are the settings the server can describe, by name.
func knownSettings() map[string]settingSpec {
	known := maps.Clone(unmodeledSettings)
	maps.Copy(known, guardedSettings)
	return known
}

// schemaTypes are the JSON Schema types of the kinds.
var schemaTypes = map[valueKind]string{
	kindFlag: "boolean", kindWhole: "integer", kindNumber: "number", kindText: "string",
	kindTexts: "array", kindObject: "object", kindObjects: "array",
}

// elementTypes are the JSON Schema types of the elements of the kinds that
// are lists. A served array always says what it holds, since the function
// calling of OpenAI and of Gemini refuses a request whose schema leaves it out.
var elementTypes = map[valueKind]string{kindTexts: "string", kindObjects: "object"}

// UpdateSettingsProperties are the members the input schema of the update
// gives its settings object: the guarded settings and every setting held to a
// closed list of values. The object stays open to the rest.
//
// A member takes null where the handler does, since the individual surface
// and the meta surface's full mode hold a call to this schema before the
// handler runs: a setting GitLab reads null as unset for, and every one
// client-go models, whose null it leaves out of the request.
func UpdateSettingsProperties() map[string]any {
	named := maps.Clone(guardedSettings)
	for _, name := range guardedUnmodeledSettings {
		named[name] = unmodeledSettings[name]
	}
	for name, spec := range unmodeledSettings {
		if len(spec.values) > 0 {
			named[name] = spec
		}
	}
	properties := make(map[string]any, len(named))
	for name, spec := range named {
		property := map[string]any{"type": schemaTypes[spec.kind], "description": spec.does()}
		if _, modeled := guardedSettings[name]; modeled || spec.nullable {
			property["type"] = []any{"null", schemaTypes[spec.kind]}
		}
		if element, isList := elementTypes[spec.kind]; isList {
			property["items"] = map[string]any{"type": element}
		}
		if len(spec.values) > 0 {
			enum := make([]any, 0, len(spec.values))
			for _, value := range spec.values {
				enum = append(enum, value)
			}
			property["enum"] = enum
		}
		properties[name] = property
	}
	return properties
}
