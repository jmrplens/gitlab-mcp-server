// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// The creation and the edit of a group.
const (
	routeGroupCreate = "POST /groups"
	routeGroupUpdate = "PUT /groups/:id"
)

// groupsDeclarations answers the findings of lot L04 of issue 1599 on the
// group, membership, SAML link and group hook routes: the params client-go
// does not model that these actions offer and send all the same, each a wait;
// the ones client-go is about to model or an input of another package lacks,
// each named with the option struct or the method that lacks it; and the
// params GitLab declares on a group route and never applies.
// [paramDeclarations] appends this table after its own rows, in the order
// lotDeclarations names the lots.
func groupsDeclarations() []paramDeclaration {
	// The reasons are local so the coverage profile, which marks function
	// bodies only, sees them.
	const (
		reasonGroupCreate = "client-go's CreateGroupOptions does not model these settings, which " +
			"lib/api/helpers/groups_helpers.rb (optional_params_ce) and ee/lib/ee/api/helpers/groups_helpers.rb " +
			"(optional_params_ee) declare on POST /groups at v19.6.1-ee and Groups::CreateService applies"
		reasonGroupUpdate = "client-go's UpdateGroupOptions does not model these settings, which " +
			"lib/api/helpers/groups_helpers.rb (optional_params_ce) and ee/lib/ee/api/helpers/groups_helpers.rb " +
			"(optional_params_ee and optional_update_params_ee) declare on PUT /groups/:id at v19.6.1-ee " +
			"and Groups::UpdateService applies"
		reasonGroupAISettings = "client-go's group AiSettingsAttributes models neither key of ai_settings_attributes GitLab " +
			"19.7 added, and a client-go merge request that adds both is open"
		reasonGroupCreateAgents = "ee/app/services/ee/groups/create_service.rb deletes foundational_agents_statuses in " +
			"remove_unallowed_params, so a new group stores none; group.update sets them"
		reasonGroupCreateAmazonQ = "ee/app/services/ee/groups/update_service.rb alone reads amazon_q_auto_review_enabled " +
			"(update_amazon_q!) and takes it off the attributes (non_assignable_group_params); Groups::CreateService hands it " +
			"to Group.new, and a group has no such attribute; group.update sets it"
		reasonGroupCreateBeforeSettings = "app/services/groups/create_service.rb build_group hands these to Group.new before " +
			"build_namespace_settings, and their setters are delegated to namespace_settings with allow_nil " +
			"(app/models/namespace.rb, app/models/group.rb), so the value goes nowhere; group.update sets both"
		reasonGroupRuleNames = "ee/app/models/ee/namespace.rb build_ai_feature_rules looks the subgroup of a rule up by " +
			"through_namespace[id] alone, and nothing under ee/app/services or ee/lib reads its name or path; the input " +
			"sends the ID as through_namespace_id"
		reasonGroupUpdateLDAP = "ee/app/models/ee/group.rb defines ldap_cn and ldap_access as readers of the first LDAP link " +
			"alone, and Groups::UpdateService assigns every param to the group, so an edit carrying either fails and sets no link; " +
			"group.ldap_link_add and group.ldap_link_delete edit the links"
		reasonGroupHook = "client-go's AddGroupHookOptions and EditGroupHookOptions do not model duo_flow_callback_enabled, " +
			"nor the log_successful_deliveries and log_failed_deliveries of GitLab 19.7, " +
			"which ee/lib/api/group_hooks.rb declares on the create and the edit of a group hook"
		reasonGroupProjects = "client-go's ListGroupProjectsOptions models neither the custom_attributes filter nor " +
			"include_ancestor_groups, which lib/api/groups.rb reads on GET :id/projects (project_finder_params into " +
			"ProjectsFinder#by_custom_attributes, and the finder's include_ancestor_groups option)"
		reasonGroupSharedProjects = "client-go's ListGroupSharedProjectsOptions does not model the custom_attributes filter, " +
			"which lib/api/groups.rb hands GroupProjectsFinder on GET :id/projects/shared through project_finder_params, " +
			"where ProjectsFinder#by_custom_attributes applies it"
		reasonCustomAttributesUnread = "lib/api/groups.rb declares custom_attributes on this route through " +
			"use :with_custom_attributes (lib/api/helpers/custom_attributes.rb), and nothing on it reads the filter: " +
			"GET :id presents the one group it found (present_group_details), and GET :id/groups/shared and " +
			"GET :id/invited_groups hand their params to Namespaces::Groups::SharedGroupsFinder and InvitedGroupsFinder, " +
			"which filter by visibility, skip_groups, search, min_access_level and relation alone; with_custom_attributes " +
			"only adds the attributes to the answer"
		reasonMemberFilters = "client-go's ListGroupMembersOptions and ListProjectMembersOptions do not model skip_users or " +
			"with_saml_identity, which lib/api/members.rb declares on GET :id/members and " +
			"ee/lib/ee/api/helpers/members_helpers.rb applies (retrieve_members)"
		reasonMemberState = "client-go's ListGroupMembersOptions and ListProjectMembersOptions do not model state, which " +
			"lib/api/members.rb declares on GET :id/members/all (optional_state_filter_ee) and " +
			"ee/lib/ee/api/helpers/members_helpers.rb applies (members.with_state)"
		reasonProjectSAMLIdentity = "lib/api/members.rb declares with_saml_identity on GET :id/members of a project as of a " +
			"group, and ee/lib/ee/api/helpers/members_helpers.rb reads it only when the source has a saml_provider and " +
			"the caller holds read_group_saml_identity on it: Project has no saml_provider, and config/authz/roles/owner.yml " +
			"grants the ability on the group boundary alone, so a project's listing never applies it"
		reasonInviteSource = "client-go's AddGroupMemberOptions and AddProjectMemberOptions do not model invite_source, " +
			"which lib/api/members.rb declares on POST :id/members (default members-api) and Members::CreateService " +
			"records as the source of the invitation"
		reasonProjectMemberDelete = "client-go's ProjectMembers.DeleteProjectMember takes no options, so it cannot send " +
			"skip_subresources or unassign_issuables, which lib/api/members.rb declares on DELETE :id/members/:user_id " +
			"and hands Members::DestroyService; RemoveGroupMemberOptions models both for a group"
		reasonSAMLProvider = "client-go's Groups.GetGroupSAMLLink and DeleteGroupSAMLLink take no options, so they cannot " +
			"send provider, which ee/lib/api/saml_group_links.rb reads to tell apart links of the same name " +
			"(find_saml_group_link_with_provider answers 422 without it when two match)"
	)
	var declared []paramDeclaration
	add := func(route, category, reason string, params ...string) {
		for _, param := range params {
			declared = append(declared, paramDeclaration{Route: route, Param: param, Category: category, Reason: reason})
		}
	}
	for _, route := range []string{routeGroupCreate, routeGroupUpdate} {
		add(route, categoryUpstream, reasonGroupAISettings,
			"ai_settings_attributes[auto_model_routing_enabled]", "ai_settings_attributes[external_agent_audit_event_content_enabled]")
	}
	sharedSettings := []string{
		"duo_auto_mode_availability", "duo_code_suggestions_availability", "duo_custom_agents_availability",
		"duo_custom_flows_availability", "duo_external_agents_availability", "duo_foundational_flows_availability",
		"duo_scheduled_automations_availability", "lock_resource_access_token_notify_inherited",
		"resource_access_token_notify_inherited", "tool_approval_for_session_availability",
	}
	declared = append(declared, awaiting(routeGroupCreate, reasonGroupCreate, append([]string{"ldap_access", "ldap_cn"}, sharedSettings...)...)...)
	add(routeGroupCreate, categoryDeclaredNotApplied, reasonGroupCreateAgents, "foundational_agents_statuses")
	add(routeGroupCreate, categoryDeclaredNotApplied, reasonGroupCreateAmazonQ, "amazon_q_auto_review_enabled")
	add(routeGroupCreate, categoryDeclaredNotApplied, reasonGroupCreateBeforeSettings, "model_prompt_cache_enabled", "show_diff_preview_in_email")
	declared = append(declared, awaiting(routeGroupUpdate, reasonGroupUpdate, append([]string{
		"ai_governance_dap_dashboard_enabled", "ai_governance_external_agents_dashboard_enabled",
		"ai_governance_mcp_auditing_enabled", "amazon_q_auto_review_enabled", "auto_duo_code_review_enabled",
		"create_code_review_flow_consent", "duo_code_review_decisions_enabled", "duo_code_review_default_level",
		"duo_code_review_level_allowed", "duo_core_features_enabled", "duo_namespace_access_rules", "duo_template_project_id",
		"enabled_foundational_flows", "foundational_agents_statuses",
		"lock_ai_governance_dap_dashboard_enabled", "lock_ai_governance_external_agents_dashboard_enabled",
		"lock_ai_governance_mcp_auditing_enabled", "model_prompt_cache_enabled", "show_diff_preview_in_email",
	}, sharedSettings...)...)...)
	add(routeGroupUpdate, categoryDeclaredNotApplied, reasonGroupRuleNames,
		"duo_namespace_access_rules[through_namespace][full_path]", "duo_namespace_access_rules[through_namespace][name]")
	add(routeGroupUpdate, categoryDeclaredNotApplied, reasonGroupUpdateLDAP, "ldap_access", "ldap_cn")
	for _, route := range []string{"POST /groups/:id/hooks", "PUT /groups/:id/hooks/:hook_id"} {
		declared = append(declared, awaiting(route, reasonGroupHook,
			"duo_flow_callback_enabled", "log_failed_deliveries", "log_successful_deliveries")...)
	}
	declared = append(declared, awaiting("GET /groups/:id/projects", reasonGroupProjects, "custom_attributes", "include_ancestor_groups")...)
	declared = append(declared, awaiting("GET /groups/:id/projects/shared", reasonGroupSharedProjects, "custom_attributes")...)
	for _, route := range []string{"GET /groups/:id", "GET /groups/:id/groups/shared", "GET /groups/:id/invited_groups"} {
		add(route, categoryDeclaredNotApplied, reasonCustomAttributesUnread, "custom_attributes")
	}
	declared = append(declared, awaiting("GET /groups/:id/members", reasonMemberFilters, "skip_users", "with_saml_identity")...)
	add("GET /projects/:id/members", categoryDeclaredNotApplied, reasonProjectSAMLIdentity, "with_saml_identity")
	declared = append(declared, awaiting("GET /projects/:id/members", reasonMemberFilters, "skip_users")...)
	for _, scope := range []string{"groups", "projects"} {
		declared = append(declared, awaiting("GET /"+scope+"/:id/members/all", reasonMemberState, "state")...)
		declared = append(declared, awaiting("POST /"+scope+"/:id/members", reasonInviteSource, "invite_source")...)
	}
	declared = append(declared, awaiting("DELETE /projects/:id/members/:user_id", reasonProjectMemberDelete,
		"skip_subresources", "unassign_issuables")...)
	for _, verb := range []string{"GET", "DELETE"} {
		declared = append(declared, awaiting(verb+" /groups/:id/saml_group_links/:saml_group_name", reasonSAMLProvider, "provider")...)
	}
	return declared
}
