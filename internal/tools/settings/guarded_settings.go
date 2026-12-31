// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// guarded_settings.go describes the settings the served input schema names one
// by one. The patch is an open object of some eight hundred settings, and
// describing them all would cost every client that lists the tool more tokens
// than the rest of its group; so the schema carries the ones a wrong value is
// expensive for, those known to keep people out of the instance or destroy
// data, and the closed lists of values of the settings client-go does not
// model. What the server knows of the others is read with admin.settings_get
// and its names, which lists the ones it has no description of.

package settings

import "maps"

// guardedSettings are the settings client-go models that can keep people or
// programs out of the instance, or delete what does not come back. Each was
// read against GitLab 19.7.0-ee beside lib/api/settings.rb: the sessions
// controller for the passwords, lib/gitlab/auth/two_factor_auth_verifier.rb
// for two-factor authentication, lib/api/api_guard.rb for admin_mode, and
// PersonalAccessToken.find_by_token for disable_personal_access_tokens, which
// is why that one cannot be undone the way it was done. The same holds for
// enforce_terms, which GlobalPolicy reads for the API as for Git, with only
// bots and service accounts exempt. GlobalPolicy refuses the API and Git to an
// unconfirmed, locked or deactivated user as well, and
// Gitlab::Auth::UniqueIpsLimiter counts the address it refuses, so one address
// too many refuses the others. The SSH settings were read in Gitlab::GitAccess
// and Key, the deletions in the cron workers that run them.
//
// A key removed while authorized_keys_enabled is off keeps its line in the
// file, and still does not work: gitlab-shell sends the key's ID, which
// API::Support::GitAccessActor no longer finds.
//
// GitLab's API page and lib/api/settings.rb say
// disable_password_authentication_for_users_with_sso_identities does not
// affect Git over HTTP(S). User#allow_password_authentication_for_git? and
// spec/requests/git_http_spec.rb say the opposite, and so does the
// administration page, so the description follows them. The worker behind
// deactivate_dormant_users takes the users of type human and service_user,
// and the second is not the service_account an instance creates, which it
// leaves alone.
//
// The API page and lib/api/settings.rb also say
// external_authorization_service_enabled requires the service's URL and
// timeout. ApplicationSetting requires the default label alone: it takes an
// empty URL, with which Gitlab::ExternalAuthorization asks nobody, and the
// timeout has a default.
//
// The list is what that reading found, not a proof that no other setting can
// do it: a rate limit set too low refuses people as well. The descriptions a
// caller is served say so.
var guardedSettings = map[string]settingSpec{
	"admin_mode": flag("Has administrators sign in again before administrative tasks. An access token then needs the admin_mode scope for them, " +
		"so with a token that lacks it this route stops answering and cannot turn it off again."),
	"authorized_keys_enabled": flag("Writes SSH keys to the authorized_keys file. Without it, unless OpenSSH reads keys with AuthorizedKeysCommand, " +
		"a key added from then on does not work."),
	"auto_ban_user_on_excessive_projects_download": flag("Bans every user who downloads more than max_number_of_repository_downloads projects that are not public " +
		"in max_number_of_repository_downloads_within_time_period seconds, but administrators and the users in git_rate_limit_users_allowlist.").ultimate(),
	"deactivate_dormant_users": flag("Deactivates, every day, the users with no activity for deactivate_dormant_users_period days. " +
		"The API and Git refuse them, their tokens included, until they sign in to the web interface. Ignored on GitLab.com."),
	"delete_inactive_projects": flag("Deletes projects with no activity for inactive_projects_delete_after_months months, after a warning by email."),
	"delete_unconfirmed_users": flag("Deletes users who have not confirmed their email unconfirmed_users_delete_after_days days after they signed up. GitLab refuses true while email_confirmation_setting is off.").premium(),
	"deletion_adjourned_period": whole("Days from marking a project or group for deletion to deleting it for good, from 1 to 90. " +
		"A lower value also deletes the ones already marked for longer."),
	"disable_admin_oauth_scopes": flag("Stops administrators from authorizing a non-trusted OAuth application that asks for API, repository, registry or administrator scopes, " +
		"the one a client of this server signs in with included."),
	"disable_password_authentication_for_users_with_sso_identities": flag("Refuses every user with an SSO identity their GitLab password and passkeys in the web interface, " +
		"and the password for Git over HTTP(S) too, while access tokens keep working. They cannot sign in while the provider is down."),
	"disable_personal_access_tokens": flag("Refuses every personal, project, group and impersonation access token of the instance, those of service accounts included, for the API and Git. " +
		"The API cannot undo it with one: if this server uses any of them, it stops working at once.").premium(),
	"disabled_oauth_sign_in_sources": texts("OAuth providers nobody can sign in with. A user with no other way in is locked out."),
	"dsa_key_restriction":            smallestKey("DSA"),
	"ecdsa_key_restriction":          smallestKey("ECDSA"),
	"ecdsa_sk_key_restriction":       smallestKey("ECDSA_SK"),
	"ed25519_key_restriction":        smallestKey("ED25519"),
	"ed25519_sk_key_restriction":     smallestKey("ED25519_SK"),
	"email_confirmation_setting": text("When users confirm their email address: off, soft or hard. " +
		"hard refuses the sign-in, the API and Git to every user who has not, their tokens included, and soft does from three days after they sign up."),
	"enabled_git_access_protocol": text("Protocol Git works over: ssh, http, or all for both. " +
		"ssh refuses every clone and push over HTTP(S) but those of CI/CD jobs, and http every one over SSH."),
	"enforce_ci_inbound_job_token_scope_enabled": flag("Has every project refuse the CI/CD job tokens of the projects that are not on its allowlist, so jobs that reach another project can start to fail."),
	"enforce_terms": flag("Refuses the API and Git to every user, administrators included, until they accept the terms in a web browser. " +
		"If the user of this server's token has not, it stops working at once and this route cannot undo it. True needs terms, in the patch or set before."),
	"external_authorization_service_enabled": flag("Asks the service at external_authorization_service_url, when that is set, before it grants access to a project. " +
		"While the service refuses or does not answer, only administrators, auditors and organization owners open one. " +
		"Deploy tokens and deploy keys stop working, and allow_deploy_tokens_and_keys_with_external_authn keeps them only while that URL is empty. " +
		"True needs external_authorization_service_default_label, in the patch or set before."),
	"inactive_resource_access_tokens_delete_after_days": whole("Days after which a project or group access token that expired or was revoked is deleted with its bot user. " +
		"A lower value also deletes the ones already past it."),
	"maintenance_mode": flag("Refuses every write to the instance, over the web, the API and Git, until it is false again. This route keeps answering.").premium().orRegistration(),
	"max_personal_access_token_lifetime": whole("Longest life of an access token, in days. Setting or lowering it revokes the tokens that expire later, " +
		"the one this server uses included.").ultimate().orNull(),
	"max_ssh_key_lifetime":                    whole("Longest life of an SSH key, in days. Refuses every SSH key in use that has no expiry date, or a later one than this allows.").ultimate().orNull(),
	"password_authentication_enabled_for_git": flag("Accepts GitLab passwords for Git over HTTP(S). False breaks every clone and push that sends one, while access tokens keep working."),
	"password_authentication_enabled_for_web": flag("Accepts GitLab passwords and passkeys in the web interface. False locks out everyone with no working SSO or LDAP sign-in, administrators included."),
	"require_admin_two_factor_authentication": flag("Has every administrator set up two-factor authentication before anything else in the web interface, once two_factor_grace_period is over. " +
		"Git then refuses their password too, while access tokens keep working."),
	"require_two_factor_authentication": flag("Has every user set up two-factor authentication before anything else in the web interface, once two_factor_grace_period is over. " +
		"Git then refuses their password too, while access tokens keep working. True needs two_factor_grace_period in the patch."),
	"rsa_key_restriction":     smallestKey("RSA"),
	"signup_enabled":          flag("Lets anyone who reaches the instance create an account. False leaves that to administrators."),
	"two_factor_grace_period": whole("Hours a user may put off the two-factor authentication the instance requires. 0 gives none."),
	"unique_ips_limit_enabled": flag("Once a user is seen on more than unique_ips_limit_per_user addresses in unique_ips_limit_time_window seconds, " +
		"refuses them the web interface, the API and Git on every address, those already in use and this server's included, until enough of the addresses have sent nothing for that long."),
}

// guardedDescribedSettings are the settings of [describedSettings] named for
// the same reason.
var guardedDescribedSettings = []string{
	"authn_data_retention_cleanup_enabled",
	"deny_all_requests_except_allowed",
	"dynamic_client_registration_enabled",
	"elasticsearch_code_scope",
	"email_otp_enabled",
	"enforce_email_subaddress_restrictions",
	"enforce_granular_tokens",
	"granular_tokens_enforced_after",
	"ml_experiment_tracking_run_retention_days",
	"mldsa44_ed25519_key_restriction",
	"require_email_verification_on_account_locked",
	"security_scan_stale_after_days",
	"sign_in_restrictions",
}

// misreadSettings are settings client-go models whose answer reads as what it
// is not. The served schema leaves them out; a read of the setting describes
// them.
var misreadSettings = map[string]settingSpec{
	"repository_size_limit": whole("Size limit of each repository. It is sent in megabytes and answered in bytes, so the number read here is not the one to send. 0 sets no limit.").premium().orRegistration(),
}

// knownSettings are the settings the server can describe, by name.
func knownSettings() map[string]settingSpec {
	known := maps.Clone(describedSettings)
	maps.Copy(known, guardedSettings)
	maps.Copy(known, misreadSettings)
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
// gives its settings object: the guarded settings and every setting of
// [describedSettings] held to a closed list of values. The object stays open
// to the rest.
//
// A member takes null where the handler does and nowhere else, since the
// individual surface and the meta surface's full mode hold a call to this
// schema before the handler runs: a setting GitLab reads null as unset for,
// which for one client-go models is a row of [clearableSettings]. For the same
// reason an object names its members: the individual surface closes every
// object of the schema to the members it names, so one that named none took
// nothing but {}.
func UpdateSettingsProperties() map[string]any {
	named := maps.Clone(guardedSettings)
	for _, name := range guardedDescribedSettings {
		named[name] = describedSettings[name]
	}
	for name, spec := range describedSettings {
		if len(spec.values) > 0 {
			named[name] = spec
		}
	}
	properties := make(map[string]any, len(named))
	for name, spec := range named {
		properties[name] = spec.schema()
	}
	return properties
}
