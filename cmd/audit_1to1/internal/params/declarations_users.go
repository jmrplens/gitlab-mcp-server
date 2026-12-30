// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// usersDeclarations answers the findings of lot L05 of issue 1599, the params
// of the user, custom role and token routes client-go's option structs do not
// model, each declared on the struct that lacks it, as awaited where this
// server sends it ahead of client-go and as upstream where it does not, and
// the ones GitLab declares and never applies. paramDeclarations appends it
// after its own rows, in the order lotDeclarations names the lots.
func usersDeclarations() []paramDeclaration {
	// Reasons shared by more than one declaration. They are local so the
	// coverage profile, which marks function bodies only, sees them.
	const (
		reasonMemberRolePermissions = "CreateMemberRoleOptions models twenty of the permissions ee/config/custom_abilities " +
			"declares and MemberRole.all_customizable_permissions turns into a Boolean param of both create routes, " +
			"and lacks this one, which MemberRoles::CreateService stores on the role (issue 1598 lists the MemberRoles params)"
		reasonMemberRoleAdmin = "ee/config/custom_abilities/admin holds this permission, so create_role_params declares it " +
			"through MemberRole.all_customizable_permissions, but both routes require base_access_level, which makes " +
			"admin_related_role? false, and MemberRole#validate_permissions then admits the standard permissions alone: " +
			"sent true, the create fails with Unknown permission, and false, its default, is dropped, so neither applies it"
		reasonProjectTokenFilters = "lib/api/resource_access_tokens.rb declares access_token_params on GET :id/access_tokens " +
			"and PersonalAccessTokensFinder applies each filter, and ListProjectAccessTokensOptions models state alone " +
			"beside ListOptions, where ListGroupAccessTokensOptions models the filters of the group's same route"
		reasonImpersonationFilters = "lib/api/users.rb declares access_token_params on GET :user_id/impersonation_tokens " +
			"and hands them to PersonalAccessTokensFinder, which applies each, and GetAllImpersonationTokensOptions " +
			"models state alone beside ListOptions"
		reasonAllDeployTokens = "ListAllDeployTokens takes no options at all, so it sends neither the pagination " +
			"nor the active filter lib/api/deploy_tokens.rb declares on GET /deploy_tokens and DeployTokens::TokensFinder applies"
		reasonDeployTokenActive = "lib/api/deploy_tokens.rb declares filter_params (active) on the project's and the group's " +
			"listing and DeployTokens::TokensFinder#by_active applies it, and ListProjectDeployTokensOptions and " +
			"ListGroupDeployTokensOptions model ListOptions alone"
		reasonGroupPATExpiry = "ee/lib/api/manage/groups.rb declares access_token_params on the enterprise users' token " +
			"listing and PersonalAccessTokensFinder#by_expires_before and #by_expires_after apply both, and " +
			"ListGroupPersonalAccessTokensOptions models the other filters and not these two"
		reasonRevokeExpiry = "ee/lib/api/manage/groups.rb declares the rotation's expires_at on DELETE " +
			"resource_access_tokens/:prat_id as well, and the handler reads only prat_id, finding the token and " +
			"revoking it through ResourceAccessTokens::RevokeService, so the date is never applied"
		reasonUserListFilters = "ee/lib/ee/api/helpers/users_helpers.rb declares this filter among optional_index_params_ee " +
			"and EE::UsersFinder applies it, and ListUsersOptions does not model it"
		reasonUserGetCustomAttributes = "lib/api/users.rb declares with_custom_attributes on GET /users/:id through " +
			"API::Helpers::CustomAttributes, which declares the custom_attributes filter beside it, and the handler finds " +
			"the one user by id and passes with_custom_attributes alone, so the filter is never read"
		reasonUserRunnerToken = "lib/api/user_runners.rb declares the EE token expiry params of POST /user/runners and " +
			"passes them to Ci::Runners::CreateRunnerService, which applies both, and CreateUserRunnerOptions models neither"
		reasonUserModify = "lib/api/users.rb declares optional_attributes, the EE ones among them, on PUT /users/:id as on " +
			"the create and Users::UpdateService assigns this one, and ModifyUserOptions lacks it where CreateUserOptions models it"
		reasonUserModifyEditor = "lib/api/users.rb declares policy_advanced_editor among the optional_attributes of PUT /users/:id " +
			"and Users::UpdateService assigns it, and ModifyUserOptions does not model it, nor does CreateUserOptions"
		reasonUserCreateEditor = "lib/api/users.rb declares policy_advanced_editor among the optional_attributes of POST /users, " +
			"and Users::BuildService#build_user_params_for_admin keeps of an administrator's params only the ones " +
			"admin_create_params lists (app/services/users/build_service.rb, with auditor and composite_identity_enforced " +
			"added by ee/app/services/ee/users/build_service.rb), which this one is not among, so the create drops it"
		reasonUserCreateMinutes = "ee/lib/ee/api/helpers/users_helpers.rb declares both compute minutes limits among the " +
			"optional_params_ee of POST /users, and Users::BuildService#build_user_params_for_admin keeps of an " +
			"administrator's params only the ones admin_create_params lists, which neither is among, so the create drops them " +
			"and only the update assigns them"
		reasonUserHardDelete = "lib/api/users.rb declares hard_delete on DELETE /users/:id, which lets it remove a group's sole owner " +
			"and reaches the deletion through user.delete_async(params:), and DeleteUser takes no options, so it cannot send it"
	)
	var declared []paramDeclaration
	add := func(route, category, reason string, params ...string) {
		for _, param := range params {
			declared = append(declared, paramDeclaration{Route: route, Param: param, Category: category, Reason: reason})
		}
	}
	for _, route := range []string{"POST /member_roles", "POST /groups/:id/member_roles"} {
		add(route, categoryUpstream, reasonMemberRolePermissions,
			"admin_ai_catalog_item", "admin_ai_catalog_item_consumer", "admin_integrations", "admin_protected_branch",
			"admin_protected_environments", "admin_runners", "admin_security_attributes", "apply_security_scan_profiles",
			"archive_subgroup", "create_security_scan_profiles", "delete_security_scan_profiles", "destroy_package",
			"pull_container_image", "push_container_image", "read_agent_artifacts",
			"read_compliance_dashboard", "read_crm_contact", "read_security_attribute", "read_security_scan_profiles",
			"read_virtual_registry", "update_sec_ai_workflow_settings", "update_security_scan_profiles")
		declared = append(declared, awaiting(route, reasonMemberRolePermissions,
			"dismiss_vulnerability", "read_container_registry_protection_rule", "read_package_protection_rule",
			"update_vulnerability_severity", "update_vulnerability_status")...)
		add(route, categoryDeclaredNotApplied, reasonMemberRoleAdmin,
			"read_admin_cicd", "read_admin_groups", "read_admin_monitoring", "read_admin_projects",
			"read_admin_subscription", "read_admin_users")
	}
	tokenFilters := []string{
		"created_after", "created_before", "expires_after", "expires_before",
		"last_used_after", "last_used_before", "revoked", "search",
	}
	declared = append(declared, awaiting("GET /projects/:id/access_tokens", reasonProjectTokenFilters, tokenFilters...)...)
	declared = append(declared, awaiting("GET /users/:user_id/impersonation_tokens", reasonImpersonationFilters, tokenFilters...)...)
	declared = append(declared, awaiting("GET /deploy_tokens", reasonAllDeployTokens, "active", "page", "per_page")...)
	declared = append(declared, awaiting("GET /projects/:id/deploy_tokens", reasonDeployTokenActive, "active")...)
	declared = append(declared, awaiting("GET /groups/:id/deploy_tokens", reasonDeployTokenActive, "active")...)
	declared = append(declared, awaiting("GET /groups/:id/manage/personal_access_tokens", reasonGroupPATExpiry, "expires_after", "expires_before")...)
	add("DELETE /groups/:id/manage/resource_access_tokens/:prat_id", categoryDeclaredNotApplied, reasonRevokeExpiry, "expires_at")
	declared = append(declared, awaiting("GET /users", reasonUserListFilters, "auditors", "skip_ldap")...)
	add("GET /users/:id", categoryDeclaredNotApplied, reasonUserGetCustomAttributes, "custom_attributes")
	declared = append(declared, awaiting("DELETE /users/:id", reasonUserHardDelete, "hard_delete")...)
	declared = append(declared, awaiting("POST /user/runners", reasonUserRunnerToken, "token_expires_at", "token_rotation_deadline")...)
	add("POST /users", categoryDeclaredNotApplied, reasonUserCreateEditor, "policy_advanced_editor")
	add("POST /users", categoryDeclaredNotApplied, reasonUserCreateMinutes,
		"extra_shared_runners_minutes_limit", "shared_runners_minutes_limit")
	declared = append(declared, awaiting("PUT /users/:id", reasonUserModify,
		"color_scheme_id", "discord", "extra_shared_runners_minutes_limit", "github", "group_id_for_saml",
		"pronouns", "shared_runners_minutes_limit")...)
	declared = append(declared, awaiting("PUT /users/:id", reasonUserModifyEditor, "policy_advanced_editor")...)
	return declared
}
