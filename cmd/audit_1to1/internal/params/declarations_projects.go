// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// projectsDeclarations answers the findings of lot L02 of issue 1599 that no
// request can close, on the routes the actions of internal/tools/projects
// reach: the params client-go's option structs do not model, each an
// upstream declaration naming the struct that lacks it and issue 1598, which
// tracks the client-go param backlog, and the params GitLab declares on a
// project route and drops before it acts. The rest of the package's findings
// are closed by the requests its tests record. paramDeclarations appends it
// after its own rows, in the order lotDeclarations names the lots.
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
			"auto_duo_code_review_enabled", "duo_remote_flows_enabled", "mr_default_target_self",
			"prevent_merge_without_jira_issue", "repository_object_format", "show_diff_preview_in_email",
			"spp_repository_pipeline_access", "warn_about_potentially_unwanted_characters")
		add(route, categoryDeclaredNotApplied, reasonDuoCodeReviewOnCreate,
			"duo_code_review_decisions_enabled", "duo_code_review_default_level", "duo_code_review_level_allowed")
	}
	add("PUT /projects/:id", categoryUpstream, reasonUnmodeledProjectEdit,
		"ci_allow_fork_pipelines_to_run_in_parent_project", "ci_skip_branch_pipelines_for_mrs",
		"duo_code_review_decisions_enabled", "duo_code_review_default_level", "duo_code_review_level_allowed",
		"duo_dependency_bump_breaking_changes_enabled", "duo_remote_flows_enabled", "fallback_approvals_required",
		"feature_flags_minimum_role", "max_pipelines_per_merge_train", "security_policy_pipeline_must_succeed",
		"show_diff_preview_in_email", "spp_repository_pipeline_access", "warn_about_potentially_unwanted_characters",
		"web_based_commit_signing_enabled")
	for _, route := range []string{
		"GET /projects", "GET /projects/:id/forks", "GET /users/:user_id/projects", "GET /users/:user_id/starred_projects",
	} {
		add(route, categoryUpstream, reasonUnmodeledProjectList, "marked_for_deletion_on")
	}
	ruleParams := []string{
		"coverage_minimum_threshold", "groups", "scanners", "severity_levels", "users",
		"vulnerabilities_allowed", "vulnerability_states",
	}
	add("POST /projects/:id/approval_rules", categoryUpstream, reasonUnmodeledApprovalRule, ruleParams...)
	add("PUT /projects/:id/approval_rules/:approval_rule_id", categoryUpstream, reasonUnmodeledApprovalRule,
		append(ruleParams, "remove_hidden_groups")...)
	for _, route := range []string{"POST /projects/:id/hooks", "PUT /projects/:id/hooks/:hook_id"} {
		add(route, categoryUpstream, reasonUnmodeledHook,
			"duo_flow_callback_enabled", "log_failed_deliveries", "log_successful_deliveries")
	}
	add("POST /projects/:id/share", categoryUpstream,
		"client-go's ShareWithGroupOptions lacks member_role_id, which share_project_params_ee in "+
			"ee/lib/ee/api/helpers/projects_helpers.rb declares and the EE Projects::GroupLinks::CreateService "+
			"sets on the link (issue 1598)",
		"member_role_id")
	add("GET /projects/:id/users", categoryUpstream,
		"client-go's ListProjectUserOptions lacks skip_users, which lib/api/projects.rb declares on GET :id/users "+
			"and applies as users.where_not_in(params[:skip_users]) (issue 1598)",
		"skip_users")
	add("POST /projects/:id/housekeeping", categoryUpstream,
		"client-go's StartHousekeepingProject takes no options, so it cannot send task, which lib/api/projects.rb "+
			"declares (eager or prune) and passes to Repositories::HousekeepingService (issue 1598)",
		"task")
	add("POST /projects/:id/mirror/pull", categoryUpstream,
		"client-go's StartMirroringProject takes no options, so it cannot send force, which ee/lib/api/project_mirror.rb "+
			"reads through force_requested? to start the pull without pausing it on a hard failure (issue 1598)",
		"force")
	add("GET /projects/:id", categoryDeclaredNotApplied, reasonCustomAttributesGet, "custom_attributes")
	add("GET /projects/:id/invited_groups", categoryDeclaredNotApplied, reasonCustomAttributesInvited, "custom_attributes")
	return declared
}
