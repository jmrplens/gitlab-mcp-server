// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// projectsDeclarations answers the findings of lot L02 of issue 1599 on the
// routes the actions of internal/tools/projects reach: the params client-go's
// option structs do not model that these actions offer and send all the same,
// each a wait; the ones a client-go merge request is about to add, each an
// upstream declaration naming the struct that lacks it and issue 1598, which
// tracks the client-go param backlog; the params GitLab declares on a project
// route and drops before it acts; and the older spellings of two an input
// offers. The rest of the package's findings are closed by the requests its
// tests record. paramDeclarations appends it after its own rows, in the order
// lotDeclarations names the lots.
func projectsDeclarations() []paramDeclaration {
	// The reasons are local so the coverage profile, which marks function
	// bodies only, sees them.
	const (
		reasonUnmodeledProjectCreate = "client-go's CreateProjectOptions, which CreateProjectForUserOptions is, lacks this param " +
			"of POST /projects and POST /projects/user/:user_id (issue 1598)"
		reasonUnmodeledProjectEdit = "client-go's EditProjectOptions lacks this param of PUT /projects/:id (issue 1598)"
		reasonUnmodeledProjectList = "client-go's ListProjectsOptions, which the project, fork, user and starred listings take, " +
			"lacks marked_for_deletion_on, which lib/api/helpers.rb hands to ProjectsFinder among its finder params and " +
			"ProjectsFinder#by_marked_for_deletion_on applies (issue 1598)"
		reasonUnmodeledApprovalRule = "client-go's CreateProjectLevelRuleOptions and UpdateProjectLevelRuleOptions lack this param, " +
			"which ee/lib/api/helpers/project_approval_rules_helpers.rb declares and the rule services apply (issue 1598)"
		reasonApprovalRuleAlias = "ee/lib/api/helpers/project_approval_rules_helpers.rb declares it as the deprecated name of " +
			"the param it renames it to; the input offers that one, user_ids for users and group_ids for groups"
		reasonUnmodeledHook = "client-go's AddProjectHookOptions and EditProjectHookOptions lack duo_flow_callback_enabled " +
			"and the log_successful_deliveries and log_failed_deliveries of GitLab 19.7, " +
			"which lib/api/project_hooks.rb declares on the project hook create and update and " +
			"lib/api/helpers/web_hooks_helpers.rb validates before the hook is saved (issue 1598)"
		reasonDuoCodeReviewOnCreate = "ee/lib/ee/api/helpers/projects_helpers.rb filter_duo_code_review_decision_attributes! " +
			"and filter_duo_code_review_level_attributes! delete duo_code_review_decisions_enabled, " +
			"duo_code_review_level_allowed and duo_code_review_default_level unless params[:id] is present, " +
			"so a create applies none of them"
		reasonCustomAttributesGet = "lib/api/projects.rb declares use :with_custom_attributes on GET /projects/:id, and the " +
			"handler passes the project to with_custom_attributes (lib/api/helpers/custom_attributes.rb), which reads " +
			"with_custom_attributes alone; no finder runs, so the custom_attributes filter is never applied"
		reasonCustomAttributesInvited = "lib/api/projects.rb declares use :with_custom_attributes on GET /projects/:id/invited_groups " +
			"and hands declared_params to Namespaces::Projects::InvitedGroupsFinder, whose apply_filters " +
			"(app/finders/concerns/namespaces/groups_filter.rb) runs by_search and by_min_access_level alone, " +
			"so the custom_attributes filter is never applied"
	)
	var declared []paramDeclaration
	add := func(route, category, reason string, params ...string) {
		for _, param := range params {
			declared = append(declared, paramDeclaration{Route: route, Param: param, Category: category, Reason: reason})
		}
	}
	for _, route := range []string{"POST /projects", "POST /projects/user/:user_id"} {
		add(route, categoryUpstream, reasonUnmodeledProjectCreate,
			"repository_object_format", "warn_about_potentially_unwanted_characters")
		declared = append(declared, awaiting(route, reasonUnmodeledProjectCreate,
			"auto_duo_code_review_enabled", "duo_remote_flows_enabled", "mr_default_target_self",
			"prevent_merge_without_jira_issue", "show_diff_preview_in_email", "spp_repository_pipeline_access")...)
		add(route, categoryDeclaredNotApplied, reasonDuoCodeReviewOnCreate,
			"duo_code_review_decisions_enabled", "duo_code_review_default_level", "duo_code_review_level_allowed")
	}
	add("PUT /projects/:id", categoryUpstream, reasonUnmodeledProjectEdit,
		"ci_allow_fork_pipelines_to_run_in_parent_project", "ci_skip_branch_pipelines_for_mrs",
		"duo_code_review_decisions_enabled", "duo_code_review_default_level", "duo_code_review_level_allowed",
		"duo_remote_flows_enabled", "feature_flags_minimum_role", "max_pipelines_per_merge_train",
		"spp_repository_pipeline_access", "warn_about_potentially_unwanted_characters",
		"web_based_commit_signing_enabled")
	declared = append(declared, awaiting("PUT /projects/:id", reasonUnmodeledProjectEdit,
		"duo_dependency_bump_breaking_changes_enabled", "fallback_approvals_required",
		"security_policy_pipeline_must_succeed", "show_diff_preview_in_email")...)
	for _, route := range []string{
		"GET /projects", "GET /projects/:id/forks", "GET /users/:user_id/projects", "GET /users/:user_id/starred_projects",
	} {
		add(route, categoryUpstream, reasonUnmodeledProjectList, "marked_for_deletion_on")
	}
	const createRule, updateRule = "POST /projects/:id/approval_rules", "PUT /projects/:id/approval_rules/:approval_rule_id"
	for _, route := range []string{createRule, updateRule} {
		declared = append(declared, awaiting(route, reasonUnmodeledApprovalRule,
			"coverage_minimum_threshold", "scanners", "severity_levels", "vulnerabilities_allowed", "vulnerability_states")...)
		add(route, categoryDeprecatedAlias, reasonApprovalRuleAlias, "groups", "users")
	}
	declared = append(declared, awaiting(updateRule, reasonUnmodeledApprovalRule, "remove_hidden_groups")...)
	for _, route := range []string{"POST /projects/:id/hooks", "PUT /projects/:id/hooks/:hook_id"} {
		declared = append(declared, awaiting(route, reasonUnmodeledHook,
			"duo_flow_callback_enabled", "log_failed_deliveries", "log_successful_deliveries")...)
	}
	declared = append(declared, awaiting("POST /projects/:id/share",
		"client-go's ShareWithGroupOptions lacks member_role_id, which share_project_params_ee in "+
			"ee/lib/ee/api/helpers/projects_helpers.rb declares and the EE Projects::GroupLinks::CreateService "+
			"sets on the link (issue 1598)",
		"member_role_id")...)
	add("GET /projects/:id/users", categoryUpstream,
		"client-go's ListProjectUserOptions lacks skip_users, which lib/api/projects.rb declares on GET :id/users "+
			"and applies as users.where_not_in(params[:skip_users]) (issue 1598)",
		"skip_users")
	declared = append(declared, awaiting("POST /projects/:id/housekeeping",
		"client-go's StartHousekeepingProject takes no options, so it has no field for task, which lib/api/projects.rb "+
			"declares (eager or prune) and passes to Repositories::HousekeepingService (issue 1598)",
		"task")...)
	declared = append(declared, awaiting("POST /projects/:id/mirror/pull",
		"client-go's StartMirroringProject takes no options, so it has no field for force, which ee/lib/api/project_mirror.rb "+
			"reads through force_requested? to start the pull without pausing it on a hard failure (issue 1598)",
		"force")...)
	add("GET /projects/:id", categoryDeclaredNotApplied, reasonCustomAttributesGet, "custom_attributes")
	add("GET /projects/:id/invited_groups", categoryDeclaredNotApplied, reasonCustomAttributesInvited, "custom_attributes")
	return declared
}
