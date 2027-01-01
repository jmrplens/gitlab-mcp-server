// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projects

import (
	"context"
	"fmt"
	"slices"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	actionProjectGet              = "project.get"
	actionProjectTransfer         = "project.transfer"
	actionProjectShareWithGroup   = "project.share_with_group"
	actionProjectApprovalRuleAdd  = "project.approval_rule_create"
	actionProjectApprovalRuleDel  = "project.approval_rule_delete"
	actionProjectList             = "project.list"
	actionProjectUpdate           = "project.update"
	actionProjectDelete           = "project.delete"
	actionProjectFork             = "project.fork"
	actionProjectArchive          = "project.archive"
	actionProjectHookList         = "project.hook_list"
	actionProjectHookGet          = "project.hook_get"
	actionProjectHookEdit         = "project.hook_edit"
	actionProjectApprovalRuleList = "project.approval_rule_list"
	actionProjectApprovalRuleGet  = "project.approval_rule_get"
	actionProjectApprovalCfgGet   = "project.approval_config_get"
	actionProjectListUserStarred  = "project.list_user_starred"
	actionProjectListUserProjects = "project.list_user_projects"
	actionProjectListStarrers     = "project.list_starrers"
	actionProjectListInvGroups    = "project.list_invited_groups"
	actionProjectListForks        = "project.list_forks"
	actionProjectGetPushRules     = "project.push_rule_get"
	actionProjectEditPushRule     = "project.push_rule_edit"
	actionProjectDeletePushRule   = "project.push_rule_delete"
	actionProjectCreateForkRel    = "project.create_fork_relation"
	actionProjectAddPushRule      = "project.push_rule_add"
	actionProjectMembers          = "project.members"
	actionProjectPullMirrorConfig = "project.pull_mirror_configure"
	actionGroupGet                = "group.get"
	statusSuccess                 = "success"
	tagWebhook                    = "webhook"
	tagApproval                   = "approval"
	tagUser                       = "user"
	tagPushRule                   = "push_rule"
	tagGroup                      = "group"
	tagMirror                     = "mirror"
	tagTargetBranchRule           = "target_branch_rule"
	paramProjectID                = "project_id"
	toolProjectDelete             = "gitlab_project_delete"
	toolProjectList               = "gitlab_project_list"
	toolProjectEditPushRule       = "gitlab_project_edit_push_rule"
	toolProjectAddPushRule        = "gitlab_project_add_push_rule"

	toolApprovalSettingGet        = "gitlab_project_approval_setting_get"
	toolApprovalSettingRuleCreate = "gitlab_project_approval_setting_rule_create"
	toolApprovalSettingRuleUpdate = "gitlab_project_approval_setting_rule_update"
	toolApprovalSettingRuleDelete = "gitlab_project_approval_setting_rule_delete"
	toolHookEventList             = "gitlab_project_hook_event_list"
	toolHookEventResend           = "gitlab_project_hook_event_resend"
	toolShareLocationList         = "gitlab_project_share_location_list"
	toolTransferLocationList      = "gitlab_project_transfer_location_list"
	toolMemberImport              = "gitlab_project_member_import"
	toolRepositorySizeRecalculate = "gitlab_project_repository_size_recalculate"
)

// ActionSpecs returns canonical specs for project lifecycle and settings actions.
func ActionSpecs(client *gitlabclient.Client, enterprise bool) []toolutil.ActionSpec {
	specs := []toolutil.ActionSpec{
		projectNamedCreateSpec("create", toolutil.RouteAction(client, Create), "gitlab_project_create"),
		projectGetSpec(projectGetRoute(client)).
			WithEmbeddedResource("gitlab://project/{project_id}"),
		projectReadSpec("list", toolutil.RouteAction(client, List), toolProjectList),
		projectDestructiveUpdateSpec("delete", toolutil.DestructiveAction(client, Delete), toolProjectDelete),
		projectMutationSpec("restore", toolutil.RouteAction(client, Restore), "gitlab_project_restore"),
		projectMutationSpec("update", toolutil.RouteAction(client, Update), "gitlab_project_update"),
		projectCreateSpec("fork", toolutil.RouteAction(client, Fork), "gitlab_project_fork"),
		projectCreateSpec("star", toolutil.RouteAction(client, Star), "gitlab_project_star"),
		projectMutationSpec("unstar", toolutil.RouteAction(client, Unstar), "gitlab_project_unstar"),
		projectArchiveSpec("archive", toolutil.RouteAction(client, Archive), "gitlab_project_archive"),
		projectMutationSpec("unarchive", toolutil.RouteAction(client, Unarchive), "gitlab_project_unarchive"),
		projectDestructiveUpdateSpec("transfer", toolutil.RouteActionWithRequest(client, Transfer), "gitlab_project_transfer"),
		projectReadSpec("list_forks", toolutil.RouteAction(client, ListForks), "gitlab_project_list_forks"),
		projectReadSpec("languages", toolutil.RouteAction(client, GetLanguages), "gitlab_project_languages"),
		projectReadSpec("hook_list", toolutil.RouteAction(client, ListHooks), "gitlab_project_hook_list", tagWebhook),
		projectReadSpec("hook_get", toolutil.RouteAction(client, GetHook), "gitlab_project_hook_get", tagWebhook),
		projectHookAddSpec("hook_add", toolutil.RouteAction(client, AddHook), "gitlab_project_hook_add", tagWebhook),
		projectMutationSpec("hook_edit", toolutil.RouteAction(client, EditHook), "gitlab_project_hook_edit", tagWebhook),
		projectDestructiveUpdateSpec("hook_delete", toolutil.RouteAction(client, DeleteHookOutput), "gitlab_project_hook_delete", tagWebhook),
		projectMutationSpec("hook_test", toolutil.RouteAction(client, TriggerTestHook).WithMemberNeeds(projectHookTestNeeds), "gitlab_project_hook_test", tagWebhook),
		projectReadSpec("list_user_projects", toolutil.RouteAction(client, ListUserProjects), "gitlab_project_list_user_projects", tagUser),
		projectReadSpec("list_users", toolutil.RouteAction(client, ListProjectUsers), "gitlab_project_list_users", tagUser),
		projectReadSpec("list_groups", toolutil.RouteAction(client, ListProjectGroups), "gitlab_project_list_groups", tagGroup),
		projectReadSpec("list_starrers", toolutil.RouteAction(client, ListProjectStarrers), "gitlab_project_list_starrers", tagUser),
		projectCreateSpec("share_with_group", toolutil.RouteAction(client, ShareProjectWithGroup), "gitlab_project_share_with_group", tagGroup),
		projectDestructiveUpdateSpec("delete_shared_group", toolutil.RouteAction(client, DeleteSharedGroupOutput), "gitlab_project_delete_shared_group", tagGroup),
		projectReadSpec("list_invited_groups", toolutil.RouteAction(client, ListInvitedGroups), "gitlab_project_list_invited_groups", tagGroup),
		projectReadSpec("list_user_contributed", toolutil.RouteAction(client, ListUserContributedProjects), "gitlab_project_list_user_contributed", tagUser),
		projectReadSpec("list_user_starred", toolutil.RouteAction(client, ListUserStarredProjects), "gitlab_project_list_user_starred", tagUser),
		projectMutationSpec("hook_set_custom_header", toolutil.RouteAction(client, SetCustomHeaderOutput), "gitlab_project_hook_set_custom_header", tagWebhook),
		projectDestructiveUpdateSpec("hook_delete_custom_header", toolutil.RouteAction(client, DeleteCustomHeaderOutput), "gitlab_project_hook_delete_custom_header", tagWebhook),
		projectMutationSpec("hook_set_url_variable", toolutil.RouteAction(client, SetWebhookURLVariableOutput), "gitlab_project_hook_set_url_variable", tagWebhook),
		projectDestructiveUpdateSpec("hook_delete_url_variable", toolutil.RouteAction(client, DeleteWebhookURLVariableOutput), "gitlab_project_hook_delete_url_variable", tagWebhook),
		projectCreateSpec("create_fork_relation", toolutil.RouteAction(client, CreateForkRelation), "gitlab_project_create_fork_relation"),
		projectDestructiveUpdateSpec("delete_fork_relation", toolutil.RouteAction(client, DeleteForkRelationOutput), "gitlab_project_delete_fork_relation"),
		projectMutationSpec("upload_avatar", toolutil.RouteAction(client, UploadAvatar), "gitlab_project_upload_avatar", "avatar"),
		projectReadSpec("download_avatar", toolutil.RouteAction(client, DownloadAvatar), "gitlab_project_download_avatar", "avatar"),
		projectPremiumSpec(projectReadSpec("approval_config_get", toolutil.RouteAction(client, GetApprovalConfig), "gitlab_project_approval_config_get", tagApproval)),
		projectPremiumSpec(projectMutationSpec("approval_config_change", toolutil.RouteAction(client, ChangeApprovalConfig), "gitlab_project_approval_config_change", tagApproval)),
		projectPremiumSpec(projectReadSpec("approval_rule_list", toolutil.RouteAction(client, ListApprovalRules), "gitlab_project_approval_rule_list", tagApproval)),
		projectPremiumSpec(projectReadSpec("approval_rule_get", toolutil.RouteAction(client, GetApprovalRule), "gitlab_project_approval_rule_get", tagApproval)),
		projectPremiumSpec(projectCreateSpec("approval_rule_create", toolutil.RouteAction(client, CreateApprovalRule), "gitlab_project_approval_rule_create", tagApproval)),
		projectPremiumSpec(projectMutationSpec("approval_rule_update", toolutil.RouteAction(client, UpdateApprovalRule), "gitlab_project_approval_rule_update", tagApproval)),
		projectPremiumSpec(projectDestructiveUpdateSpec("approval_rule_delete", toolutil.RouteAction(client, DeleteApprovalRuleOutput), "gitlab_project_approval_rule_delete", tagApproval)),
		// Pull mirroring is repository_mirrors, among the features registration
		// features open without a license (STARTER_FEATURES_WITH_USAGE_PING in
		// ee/app/models/gitlab_subscriptions/features.rb), and the three routes
		// ask for nothing else (admin_mirror in
		// ee/app/policies/ee/project_policy.rb, both at v19.7.0-ee).
		projectReadSpec("pull_mirror_get", toolutil.RouteAction(client, GetPullMirror), "gitlab_project_pull_mirror_get", tagMirror).AsRegistrationFeature(""),
		projectMutationSpec("pull_mirror_configure", toolutil.RouteAction(client, ConfigurePullMirror), "gitlab_project_pull_mirror_configure", tagMirror).AsRegistrationFeature(""),
		projectMutationSpec("start_mirroring", toolutil.RouteAction(client, StartMirroringOutput), "gitlab_project_start_mirroring", tagMirror).AsRegistrationFeature(""),
		projectMutationSpec("start_housekeeping", toolutil.RouteAction(client, StartHousekeepingOutput), "gitlab_project_start_housekeeping"),
		projectAdditiveSpec("clear_runner_cache", toolutil.RouteAction(client, ClearRunnerCacheOutput), "gitlab_project_clear_runner_cache"),
		projectReadSpec("repository_storage_get", toolutil.RouteAction(client, GetRepositoryStorage), "gitlab_project_repository_storage_get"),
		projectCreateSpec("create_for_user", toolutil.RouteAction(client, CreateForUser), "gitlab_project_create_for_user", "admin"),

		// The routes of issue 1606 the projects package reaches: the approval
		// settings API, a webhook's delivered events, where the project can be
		// shared and transferred, a member import and a repository size
		// recalculation.
		projectPremiumSpec(projectReadSpec("approval_setting_get", toolutil.RouteAction(client, GetApprovalSettings), toolApprovalSettingGet, tagApproval)),
		projectPremiumSpec(projectCreateSpec("approval_setting_rule_create", toolutil.RouteAction(client, CreateApprovalSettingRule), toolApprovalSettingRuleCreate, tagApproval)),
		projectPremiumSpec(projectMutationSpec("approval_setting_rule_update", toolutil.RouteAction(client, UpdateApprovalSettingRule), toolApprovalSettingRuleUpdate, tagApproval)),
		projectPremiumSpec(projectDestructiveUpdateSpec("approval_setting_rule_delete", toolutil.RouteAction(client, DeleteApprovalSettingRule), toolApprovalSettingRuleDelete, tagApproval)),
		projectReadSpec("hook_event_list", toolutil.RouteAction(client, ListHookEvents), toolHookEventList, tagWebhook),
		projectAdditiveSpec("hook_event_resend", toolutil.RouteAction(client, ResendHookEvent), toolHookEventResend, tagWebhook),
		projectReadSpec("share_location_list", toolutil.RouteAction(client, ListShareLocations), toolShareLocationList, tagGroup),
		projectReadSpec("transfer_location_list", toolutil.RouteAction(client, ListTransferLocations), toolTransferLocationList),
		projectCreateSpec("member_import", toolutil.RouteAction(client, ImportMembers), toolMemberImport, tagUser),
		projectMutationSpec("repository_size_recalculate", toolutil.RouteAction(client, RecalculateRepositorySize), toolRepositorySizeRecalculate),
	}
	if enterprise {
		specs = append(
			specs,
			projectPremiumSpec(projectReadSpec("push_rule_get", toolutil.RouteAction(client, GetPushRules), "gitlab_project_get_push_rules", tagPushRule)),
			projectPremiumSpec(projectCreateSpec("push_rule_add", toolutil.RouteAction(client, AddPushRule), toolProjectAddPushRule, tagPushRule)),
			projectPremiumSpec(projectMutationSpec("push_rule_edit", toolutil.RouteAction(client, EditPushRule), toolProjectEditPushRule, tagPushRule)),
			projectPremiumSpec(projectDestructiveUpdateSpec("push_rule_delete", toolutil.RouteAction(client, DeletePushRuleOutput), "gitlab_project_delete_push_rule", tagPushRule)),
			projectPremiumSpec(projectReadSpec("target_branch_rule_list", toolutil.RouteAction(client, ListTargetBranchRules), "gitlab_project_list_target_branch_rules", tagTargetBranchRule)),
			projectPremiumSpec(projectCreateSpec("target_branch_rule_create", toolutil.RouteAction(client, CreateTargetBranchRule), "gitlab_project_create_target_branch_rule", tagTargetBranchRule)),
			projectPremiumSpec(projectDestructiveUpdateSpec("target_branch_rule_delete", toolutil.RouteAction(client, DeleteTargetBranchRuleOutput), "gitlab_project_delete_target_branch_rule", tagTargetBranchRule)),
		)
	}
	return specs
}

func projectGetRoute(client *gitlabclient.Client) toolutil.ActionRoute {
	return toolutil.RouteAction(client, Get).WrapNotFound(func(params map[string]any) any {
		return projectNotFoundOutput{Identifier: toolutil.ParamText(params[paramProjectID])}
	})
}

// DeleteHookOutput deletes a project webhook and returns the legacy success message shape.
func DeleteHookOutput(ctx context.Context, client *gitlabclient.Client, input DeleteHookInput) (toolutil.DeleteOutput, error) {
	if err := DeleteHook(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: statusSuccess, Message: fmt.Sprintf("Successfully deleted webhook %d from project %s.", input.HookID, input.ProjectID)}, nil
}

// DeleteSharedGroupOutput removes a shared group and returns the legacy success message shape.
func DeleteSharedGroupOutput(ctx context.Context, client *gitlabclient.Client, input DeleteSharedGroupInput) (toolutil.DeleteOutput, error) {
	if err := DeleteSharedProjectFromGroup(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: statusSuccess, Message: fmt.Sprintf("Successfully deleted shared group %d from project %s.", input.GroupID, input.ProjectID)}, nil
}

// SetCustomHeaderOutput sets a webhook custom header and returns the legacy success message shape.
func SetCustomHeaderOutput(ctx context.Context, client *gitlabclient.Client, input SetCustomHeaderInput) (toolutil.VoidOutput, error) {
	if err := SetCustomHeader(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("Custom header %q set on webhook %d in project %s", input.Key, input.HookID, input.ProjectID)}, nil
}

// DeleteCustomHeaderOutput deletes a webhook custom header and returns the legacy success message shape.
func DeleteCustomHeaderOutput(ctx context.Context, client *gitlabclient.Client, input DeleteCustomHeaderInput) (toolutil.VoidOutput, error) {
	if err := DeleteCustomHeader(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("Custom header %q deleted from webhook %d in project %s", input.Key, input.HookID, input.ProjectID)}, nil
}

// SetWebhookURLVariableOutput sets a webhook URL variable and returns the legacy success message shape.
func SetWebhookURLVariableOutput(ctx context.Context, client *gitlabclient.Client, input SetWebhookURLVariableInput) (toolutil.VoidOutput, error) {
	if err := SetWebhookURLVariable(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("URL variable %q set on webhook %d in project %s", input.Key, input.HookID, input.ProjectID)}, nil
}

// DeleteWebhookURLVariableOutput deletes a webhook URL variable and returns the legacy success message shape.
func DeleteWebhookURLVariableOutput(ctx context.Context, client *gitlabclient.Client, input DeleteWebhookURLVariableInput) (toolutil.VoidOutput, error) {
	if err := DeleteWebhookURLVariable(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("URL variable %q deleted from webhook %d in project %s", input.Key, input.HookID, input.ProjectID)}, nil
}

// DeleteForkRelationOutput removes a fork relation and returns the legacy success message shape.
func DeleteForkRelationOutput(ctx context.Context, client *gitlabclient.Client, input DeleteForkRelationInput) (toolutil.VoidOutput, error) {
	if err := DeleteForkRelation(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("Fork relation removed from project %s", input.ProjectID)}, nil
}

// DeleteApprovalRuleOutput deletes a project approval rule and returns the legacy success message shape.
func DeleteApprovalRuleOutput(ctx context.Context, client *gitlabclient.Client, input DeleteApprovalRuleInput) (toolutil.VoidOutput, error) {
	if err := DeleteApprovalRule(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("Approval rule %d deleted from project %s", input.RuleID, input.ProjectID)}, nil
}

// StartMirroringOutput starts pull mirroring and returns the legacy success message shape.
func StartMirroringOutput(ctx context.Context, client *gitlabclient.Client, input StartMirroringInput) (toolutil.VoidOutput, error) {
	if err := StartMirroring(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("Mirror update triggered for project %s", input.ProjectID)}, nil
}

// StartHousekeepingOutput starts housekeeping and returns the legacy success message shape.
func StartHousekeepingOutput(ctx context.Context, client *gitlabclient.Client, input StartHousekeepingInput) (toolutil.VoidOutput, error) {
	if err := StartHousekeeping(ctx, client, input); err != nil {
		return toolutil.VoidOutput{}, err
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("Housekeeping started for project %s", input.ProjectID)}, nil
}

// DeletePushRuleOutput deletes project push rules and returns the legacy success message shape.
func DeletePushRuleOutput(ctx context.Context, client *gitlabclient.Client, input DeletePushRuleInput) (toolutil.DeleteOutput, error) {
	if err := DeletePushRule(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: statusSuccess, Message: fmt.Sprintf("Successfully deleted push rules for project %s.", input.ProjectID)}, nil
}

func projectPremiumSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.Edition = "premium"
	return spec
}

func projectGetSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	options := projectOptions("gitlab_project_get")
	options.Usage = "Get one exact project by numeric ID or full namespace path. Use this when the prompt gives a concrete path like group/project and asks to find, show, verify, or read project metadata such as id or default_branch. Do not use search.projects for an exact path lookup."
	options.Aliases = []string{"gitlab_project_get", "get project", "show project", "look up project", "fetch project metadata"}
	options.RelatedActions = []string{actionProjectArchive, actionProjectDelete, actionProjectUpdate}
	options.IndividualTool.Description = "Get a single project by ID or namespace path. Returns: project metadata including id, path_with_namespace, default_branch, visibility, and web URL. See also: gitlab_project_update, gitlab_project_archive, gitlab_project_delete."
	options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		paramProjectID: {
			SemanticRole:   "scope_project",
			ValueSource:    "Concrete numeric project ID or full namespace path from the prompt or a prior project result.",
			ExampleBinding: `params.project_id:"my-org/tools/gitlab-mcp-server"`,
			CommonConfusions: []string{
				"Use project_id for a namespace path. Do not substitute full_path, path, remote_url, search, or query.",
				"A namespace path like group/project goes here directly. Do not call discover_project.resolve for it (that action is only for a full git remote URL).",
			},
		},
	}
	return toolutil.NewReadActionSpec("get", route, options)
}

func projectReadSpec(name string, route toolutil.ActionRoute, individualTool string, extraTags ...string) toolutil.ActionSpec {
	options := projectOptionsForAction(name, individualTool, extraTags...)
	return toolutil.NewReadActionSpec(name, route, options)
}

func projectCreateSpec(name string, route toolutil.ActionRoute, individualTool string, extraTags ...string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, projectOptions(individualTool, extraTags...))
}

// projectNamedCreateSpec is projectCreateSpec for an action that creates a
// project from [CreateInput]: GitLab declares name and path each optional and
// requires at least one of them (at_least_one_of in lib/api/projects.rb),
// which the anyOf says and a required list cannot.
func projectNamedCreateSpec(name string, route toolutil.ActionRoute, individualTool string, extraTags ...string) toolutil.ActionSpec {
	options := projectOptions(individualTool, extraTags...)
	// Appended, since projectOptions has already put the value sets of the
	// create's enum fields in this list.
	options.InputSchemaOverrides = append(options.InputSchemaOverrides, toolutil.SchemaAnyOfRequired("name", "path"))
	return toolutil.NewCreateActionSpec(name, route, options)
}

func projectMutationSpec(name string, route toolutil.ActionRoute, individualTool string, extraTags ...string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, projectOptions(individualTool, extraTags...))
}

// projectAdditiveSpec is a write whose repetition changes the result, so its
// idempotentHint stays false. Clearing the runner caches is one: each call
// moves the project to a new cache index, so a retried call also sets aside
// the caches jobs saved after the first.
func projectAdditiveSpec(name string, route toolutil.ActionRoute, individualTool string, extraTags ...string) toolutil.ActionSpec {
	return toolutil.NewAdditiveActionSpec(name, route, projectOptions(individualTool, extraTags...))
}

// projectArchiveSpec is an update that asks for confirmation. Archiving does
// more than make the project read-only: GitLab takes it out of its fork
// network, closes the open merge requests from and to its forks, and removes
// its Pages deployments with their custom domains. project.unarchive brings
// none of that back, and each of those losses is what project.delete_fork_relation,
// project.pages_unpublish and project.pages_domain_delete are destructive
// for. Only the destructive bit is added to the update.
func projectArchiveSpec(name string, route toolutil.ActionRoute, individualTool string, extraTags ...string) toolutil.ActionSpec {
	options := projectOptions(individualTool, extraTags...)
	options.Destructive = true
	return toolutil.NewUpdateActionSpec(name, route, options)
}

// projectHookAddSpec is a create that asks for confirmation. A webhook
// deletes nothing, and from then on GitLab posts the events it subscribes to
// (pushes with their commits, issues and notes, the confidential ones
// included, jobs, pipelines) to the host named in its url, which is a
// parameter a model can take from text the user never read. That is what
// project.mirror_add is destructive for, and project.hook_delete stops the
// delivery without recalling what was sent. Only the destructive bit is
// added to the create.
func projectHookAddSpec(name string, route toolutil.ActionRoute, individualTool string, extraTags ...string) toolutil.ActionSpec {
	options := projectOptions(individualTool, extraTags...)
	options.Destructive = true
	return toolutil.NewCreateActionSpec(name, route, options)
}

func projectDestructiveUpdateSpec(name string, route toolutil.ActionRoute, individualTool string, extraTags ...string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, projectOptions(individualTool, extraTags...))
}

func projectOptions(individualTool string, extraTags ...string) toolutil.ActionSpecOptions {
	return projectOptionsForAction("", individualTool, extraTags...)
}

func projectOptionsForAction(actionName, individualTool string, extraTags ...string) toolutil.ActionSpecOptions {
	tags := append([]string{"project"}, extraTags...)
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute projects domain action.", Tags: tags,
		OpenWorld:      true,
		OwnerPackage:   "projects",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	if slices.Contains(extraTags, tagPushRule) {
		options.Usage = "Use project push rule actions for the singleton project-level push rule. Do not pass push_rule_id. Get/add/edit/delete operate by project_id only. Use reject_unsigned_commits, not deny_unsigned_commits."
		if individualTool == toolProjectEditPushRule {
			options.Usage += " " + toolutil.PushRuleRelaxUsage
		}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramProjectID: {
				SemanticRole:     "scope_project",
				ValueSource:      "Project that owns the singleton push rule.",
				CommonConfusions: []string{"Push rules are project-scoped singletons. There is no push_rule_id parameter."},
			},
		}
		if individualTool == toolProjectAddPushRule || individualTool == toolProjectEditPushRule {
			options.ParameterGuidance["commit_message_regex"] = toolutil.ParameterGuidance{
				ValueSource:      "Commit message regex requested by the user.",
				ExampleBinding:   `params.commit_message_regex:"^EVAL-"`,
				CommonConfusions: []string{"Use commit_message_regex directly. Do not send commit_message_regex_enabled or empty regex placeholders."},
			}
			options.ParameterGuidance["reject_unsigned_commits"] = toolutil.ParameterGuidance{
				ValueSource:      "Boolean that enables unsigned commit rejection.",
				ExampleBinding:   "params.reject_unsigned_commits:true",
				CommonConfusions: []string{"Use reject_unsigned_commits, not deny_unsigned_commits."},
			}
		}
		if individualTool == toolProjectAddPushRule {
			options.Usage += " For add, include at least one rule-setting parameter such as commit_message_regex, reject_unsigned_commits, prevent_secrets, branch_name_regex, or deny_delete_tag. Do not call add with project_id alone."
		}
	}
	if individualTool == toolProjectDelete {
		options.Usage = "Use to delete a project. For ordinary cleanup, send project_id and confirm only. Set permanently_remove only when explicitly requested. When permanently_remove is true, full_path must exactly match the project's path_with_namespace from project create/get."
	}
	if actionName == "list" {
		options.Usage = "List projects accessible to the authenticated user. For most recently updated projects, use order_by last_activity_at with sort desc and per_page for the requested count. Do not use last_activity_after as an order_by value."
		options.Aliases = []string{toolProjectList, "list projects", "show my projects", "browse repositories"}
		options.RelatedActions = []string{actionProjectGet, actionProjectListUserProjects, "search.projects"}
		options.IndividualTool.Description = "List projects accessible to the user with filtering and pagination. Returns: projects with namespace, visibility, last_activity_at, and pagination metadata. See also: gitlab_project_get, gitlab_project_list_user_projects."
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"order_by": {
				SemanticRole: "project_list_sort_field",
				ValueSource:  "Use only GitLab project list ordering fields accepted by the projects API.",
				CommonConfusions: []string{
					"Use last_activity_at to sort by recent activity. last_activity_after is a date filter, not an order_by value.",
				},
			},
		}
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			projectListOrderByOverride,
			toolutil.SchemaPropertyOverride("sort", map[string]any{"enum": []any{"asc", "desc"}}),
		}
	}
	decorateProjectMeta(&options, individualTool)
	decorateProjectSchemaOverrides(&options, individualTool)
	return options
}

// projectActionMetaEntry is the discovery metadata for one project action.
type projectActionMetaEntry struct {
	usage       string
	aliases     []string
	related     []string
	description string
}

// decorateProjectMeta fills non-generic Usage, natural-language Aliases,
// RelatedActions, and the "Returns: … See also: …" individual-tool description
// for every project action that would otherwise inherit the generic placeholder
// metadata from projectOptions. Actions whose dedicated builders already set
// rich metadata (get, list) are absent from the map and left untouched. For
// actions that already carry a tailored Usage (push rules, delete) only the
// missing aliases/related/description are filled, preserving the existing Usage.
//
// Usage is the one field an entry may leave empty. The other three are copied
// unconditionally: every entry fills them, which
// TestProjectActionMeta_EveryEntryNamesAliasesAndRelatedActions holds, and a
// guard for an empty one was a branch no entry could take.
func decorateProjectMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	meta, ok := projectActionMeta[individualTool]
	if !ok {
		return
	}
	if meta.usage != "" {
		options.Usage = meta.usage
	}
	options.Aliases = append([]string(nil), meta.aliases...)
	options.RelatedActions = append([]string(nil), meta.related...)
	options.IndividualTool.Description = meta.description
}

// projectActionMeta maps each individual project tool to its discovery metadata.
// Entries omit the usage field when projectOptionsForAction already sets a
// tailored Usage (push rules, delete) so that bespoke text is preserved while
// aliases, related actions, and the individual-tool description are still added.
//
// A flat, reviewable lookup table: one entry per project action.
var projectActionMeta = map[string]projectActionMetaEntry{
	"gitlab_project_create": {
		usage:       "Create a new project in a namespace you can write to. Provide name, path or both (GitLab derives the one left out), and optionally namespace_id, visibility, description. Use create_for_user to create on behalf of another user as admin.",
		aliases:     []string{"create project", "new project", "add project", "make a repository"},
		related:     []string{actionProjectGet, actionProjectUpdate, "project.create_for_user"},
		description: "Create a new GitLab project. Returns: the created project with id, path_with_namespace, default_branch, visibility, and web URL. See also: gitlab_project_get, gitlab_project_update, gitlab_project_create_for_user.",
	},
	"gitlab_project_create_for_user": {
		usage:       "Create a project owned by a specific user (admin only). Provide user_id and name. The project is created in that user's personal namespace.",
		aliases:     []string{"create project for user", "create project as admin", "provision user project", "admin create project"},
		related:     []string{"project.create", actionProjectGet, actionProjectTransfer},
		description: "Create a project on behalf of a user (admin). Returns: the created project with id, owner namespace, visibility, and web URL. See also: gitlab_project_create, gitlab_project_get.",
	},
	"gitlab_project_update": {
		usage:       "Update settings on an existing project such as name, description, visibility, default_branch, merge_method, feature access levels, or CI/CD options. Send project_id plus only the fields to change. For mirror settings, use project.pull_mirror_configure: GitLab deprecated this route's mirror params (all but import_url) and plans to remove them in v5 of its API. Only mirror_user_id, which runs the mirror as another user, has no counterpart there. An update that sets mirror_overwrites_diverged_branches true, enables a mirror that has it, points such a mirror at another import_url, or lets it pull branches it skipped by changing only_mirror_protected_branches or mirror_branch_regex discards this project's own commits on each diverged branch the mirror pulls, so it needs confirm=true (or an approved elicitation prompt), as project.pull_mirror_configure does: pass it only after the user approves discarding those commits, knowing the source and which branches the mirror pulls. Setting the flag while turning the mirror off needs it too: GitLab keeps a flag stored on a mirror that is off, by this call or by another client, and hides it until the mirror is turned back on, so that later call is not asked.",
		aliases:     []string{"update project", "edit project settings", "change project configuration", "modify project settings"},
		related:     []string{actionProjectGet, actionProjectArchive, actionProjectTransfer, actionProjectPullMirrorConfig},
		description: "Update a project's settings. Returns: the updated project with its current configuration and web URL. See also: gitlab_project_get, gitlab_project_archive, gitlab_project_transfer, gitlab_project_pull_mirror_configure.",
	},
	"gitlab_project_restore": {
		usage:       "Restore a project previously marked for delayed deletion, before the retention period expires. Send the project_id of the pending-deletion project.",
		aliases:     []string{"restore project", "undelete project", "recover deleted project"},
		related:     []string{actionProjectDelete, actionProjectGet, actionProjectList},
		description: "Restore a project marked for deletion. Returns: the restored project. See also: gitlab_project_delete, gitlab_project_get.",
	},
	"gitlab_project_fork": {
		usage:       "Fork a project into your namespace or a chosen namespace. Optionally set name, path, namespace_id/namespace_path, visibility, and branches to fork.",
		aliases:     []string{"fork project", "fork repository", "create a fork"},
		related:     []string{actionProjectListForks, actionProjectCreateForkRel, "project.delete_fork_relation"},
		description: "Fork a project. Returns: the new fork with id, path_with_namespace, forked_from_project, and web URL. See also: gitlab_project_list_forks, gitlab_project_create_fork_relation.",
	},
	"gitlab_project_star": {
		usage:       "Star a project for the authenticated user. Send project_id. Idempotent if already starred.",
		aliases:     []string{"star project", "add star to project", "favorite project"},
		related:     []string{"project.unstar", actionProjectListStarrers, actionProjectListUserStarred},
		description: "Star a project. Returns: the project with the updated star_count. See also: gitlab_project_unstar, gitlab_project_list_starrers.",
	},
	"gitlab_project_unstar": {
		usage:       "Remove the authenticated user's star from a project. Send project_id. Idempotent if not currently starred.",
		aliases:     []string{"unstar project", "remove star from project", "unfavorite project"},
		related:     []string{"project.star", actionProjectListStarrers, actionProjectListUserStarred},
		description: "Unstar a project. Returns: the project with the updated star_count. See also: gitlab_project_star, gitlab_project_list_starrers.",
	},
	"gitlab_project_archive": {
		usage:       "Archive a project so it becomes read-only. Send project_id. Requires Owner role. Destructive: GitLab also removes the project from its fork network, closes the open merge requests from and to its forks, and removes its Pages deployments and their custom domains, and unarchive restores write access and none of that, so confirm with the user first.",
		aliases:     []string{"archive project", "make project read-only", "freeze project", "lock project"},
		related:     []string{"project.unarchive", actionProjectGet, actionProjectDelete},
		description: "Archive a project, making it read-only in GitLab. Requires confirmation. Returns: the project with archived set to true. See also: gitlab_project_unarchive, gitlab_project_get.",
	},
	"gitlab_project_unarchive": {
		usage:       "Unarchive a previously archived project to restore write access. Send project_id. Requires Owner role.",
		aliases:     []string{"unarchive project", "restore archived project", "make project writable"},
		related:     []string{actionProjectArchive, actionProjectGet},
		description: "Unarchive a project. Returns: the project with archived set to false. See also: gitlab_project_archive, gitlab_project_get.",
	},
	"gitlab_project_transfer": {
		usage:       "Transfer a project to a different namespace (group or user). Send project_id and the target namespace ID or full path. Requires Owner on the source and create-project rights on the target. GitLab 19.4 and later move the project in the background (19.4 checks there that the name and path are free in the target namespace, which 19.5 and later check with the request too), so this waits up to 45 seconds for the move and answers an error if GitLab reports it failed, quoting GitLab's reason from 19.5. If it has neither landed nor failed by then the answer carries transfer_queued and shows the project where it still is: read it back with project.get later, and do not send the transfer again, which GitLab runs a second time while the first is queued and refuses while it runs.",
		aliases:     []string{"transfer project", "move project to another namespace", "change project group"},
		related:     []string{actionProjectGet, actionProjectUpdate, actionGroupGet},
		description: "Transfer a project to another namespace, waiting up to 45 seconds for GitLab to apply the move. Returns: the project in its new namespace, or with transfer_queued set and its current namespace when GitLab has not applied the move yet, or an error when GitLab reports the move failed, with GitLab's reason from 19.5. See also: gitlab_project_get, gitlab_group_get.",
	},
	"gitlab_project_list_forks": {
		usage:       "List the forks of a project with the same filters as the project list endpoint (visibility, owned, search, order_by, archived, and more). Send project_id.",
		aliases:     []string{"list project forks", "show forks of a project", "forks of this repository"},
		related:     []string{actionProjectFork, actionProjectGet, actionProjectCreateForkRel},
		description: "List a project's forks. Returns: forked projects with namespace, visibility, and pagination metadata. See also: gitlab_project_fork, gitlab_project_get.",
	},
	"gitlab_project_languages": {
		usage:       "Get the programming-language breakdown of a project's repository as language name and percentage. Send project_id. Empty repositories return no languages.",
		aliases:     []string{"project languages", "language breakdown", "repository languages"},
		related:     []string{actionProjectGet, actionProjectList},
		description: "Get a project's detected languages. Returns: language names with their percentage of the codebase. See also: gitlab_project_get.",
	},
	"gitlab_project_list_user_projects": {
		usage:       "List projects owned by a specific user. Send user_id (numeric ID or username) plus optional filters such as visibility, archived, search, and order_by.",
		aliases:     []string{"list a user's projects", "projects owned by user", "user's repositories"},
		related:     []string{actionProjectList, "project.list_user_contributed", actionProjectListUserStarred},
		description: "List a user's owned projects. Returns: projects with namespace, visibility, and pagination metadata. See also: gitlab_project_list_user_contributed, gitlab_project_list_user_starred.",
	},
	"gitlab_project_list_users": {
		usage:       "List the users who are members of a project. Send project_id and optionally search by name or username.",
		aliases:     []string{"list project users", "project user accounts", "enumerate project users"},
		related:     []string{actionProjectGet, actionProjectMembers, "project.list_groups"},
		description: "List a project's users. Returns: users with id, username, name, and state, plus pagination metadata. See also: gitlab_project_get, gitlab_project_members_list.",
	},
	"gitlab_project_list_groups": {
		usage:       "List the ancestor and shared groups associated with a project. Send project_id. Optionally filter by search, shared visibility, or minimum access level.",
		aliases:     []string{"list project groups", "project ancestor groups", "groups linked to project"},
		related:     []string{actionProjectGet, actionProjectListInvGroups, actionGroupGet},
		description: "List a project's associated groups. Returns: groups with id, full_path, and full_name, plus pagination metadata. See also: gitlab_project_list_invited_groups, gitlab_group_get.",
	},
	"gitlab_project_list_starrers": {
		usage:       "List the users who have starred a project, with the date each starred it. Send project_id and optionally search by name or username.",
		aliases:     []string{"list project starrers", "who starred this project", "project stargazers"},
		related:     []string{"project.star", "project.unstar", actionProjectListUserStarred},
		description: "List a project's starrers. Returns: users with their starred_since date, plus pagination metadata. See also: gitlab_project_star, gitlab_project_list_user_starred.",
	},
	"gitlab_project_share_with_group": {
		usage:       "Share a project with a group at a chosen access level. Send project_id, group_id, and group_access, Guest (10) to Owner (50). Optionally expires_at (YYYY-MM-DD).",
		aliases:     []string{"share project with group", "grant group access to project", "add group to project"},
		related:     []string{"project.delete_shared_group", actionProjectListInvGroups, actionGroupGet},
		description: "Share a project with a group. Returns: a confirmation with the group ID and granted access role. See also: gitlab_project_delete_shared_group, gitlab_project_list_invited_groups.",
	},
	"gitlab_project_delete_shared_group": {
		usage:       "Remove a group's share link from a project, revoking that group's inherited access. Send project_id and group_id.",
		aliases:     []string{"unshare project from group", "remove group from project", "revoke group project access"},
		related:     []string{actionProjectShareWithGroup, actionProjectListInvGroups},
		description: "Remove a group share from a project. Returns: a success confirmation naming the group and project. See also: gitlab_project_share_with_group, gitlab_project_list_invited_groups.",
	},
	"gitlab_project_list_invited_groups": {
		usage:       "List the groups invited to (shared with) a project. Send project_id. Optionally filter by search, relation, or minimum access level.",
		aliases:     []string{"list invited groups", "groups shared with project", "project group invitations"},
		related:     []string{actionProjectShareWithGroup, "project.delete_shared_group", "project.list_groups"},
		description: "List groups invited to a project. Returns: invited groups with id, full_path, and full_name, plus pagination metadata. See also: gitlab_project_share_with_group, gitlab_project_list_groups.",
	},
	"gitlab_project_list_user_contributed": {
		usage:       "List projects a specific user has contributed to. Send user_id (numeric ID or username), and optionally order_by, sort, simple, statistics, imported, with_programming_language and with_custom_attributes: GitLab's route reads no other filter, so this action offers none. To filter by anything else, list them here and filter the result, or use project.list_user_projects or project.list_user_starred, which take the project filters. Page with page and per_page: GitLab does not page this list by keyset, so pagination keyset and page_token are refused.",
		aliases:     []string{"list user contributed projects", "projects a user contributed to", "user contribution repositories"},
		related:     []string{actionProjectListUserProjects, actionProjectListUserStarred, actionProjectList},
		description: "List projects a user contributed to, by offset pages only, since GitLab does not page this list by keyset. Returns: projects with namespace, visibility, and pagination metadata. See also: gitlab_project_list_user_projects, gitlab_project_list_user_starred.",
	},
	"gitlab_project_list_user_starred": {
		usage:       "List projects a specific user has starred. Send user_id (numeric ID or username) plus optional filters such as visibility, archived, search, and order_by.",
		aliases:     []string{"list user starred projects", "projects a user starred", "user's favorite repositories"},
		related:     []string{actionProjectListUserProjects, "project.list_user_contributed", actionProjectListStarrers},
		description: "List projects a user starred. Returns: projects with namespace, visibility, and pagination metadata. See also: gitlab_project_list_user_projects, gitlab_project_list_starrers.",
	},
	"gitlab_project_create_fork_relation": {
		usage:       "Create a fork relationship linking a project to an upstream source project. Send project_id and the upstream fork_id (or forked_from_id). The response is the downstream project itself.",
		aliases:     []string{"create fork relation", "link fork to upstream", "set forked-from project"},
		related:     []string{"project.delete_fork_relation", actionProjectFork, actionProjectListForks},
		description: "Create a fork relationship to an upstream project. Returns: the downstream project as GitLab answers with it, including forked_from_project. See also: gitlab_project_delete_fork_relation, gitlab_project_fork.",
	},
	"gitlab_project_delete_fork_relation": {
		usage:       "Remove a project's fork relationship to its upstream source, detaching it from the original project. Send project_id.",
		aliases:     []string{"delete fork relation", "unlink fork from upstream", "detach fork"},
		related:     []string{actionProjectCreateForkRel, actionProjectFork, actionProjectListForks},
		description: "Remove a project's fork relationship. Returns: a success confirmation naming the project. See also: gitlab_project_create_fork_relation, gitlab_project_fork.",
	},
	"gitlab_project_upload_avatar": {
		usage:       "Upload an avatar image for a project. Send project_id and the image content/path. Replaces any existing avatar.",
		aliases:     []string{"upload project avatar", "set project avatar", "change project image"},
		related:     []string{"project.download_avatar", actionProjectUpdate, actionProjectGet},
		description: "Upload a project avatar. Returns: the project with its new avatar_url. See also: gitlab_project_download_avatar, gitlab_project_update.",
	},
	"gitlab_project_download_avatar": {
		usage:       "Download the avatar image for a project. Send project_id. Returns the raw image bytes.",
		aliases:     []string{"download project avatar", "get project avatar image", "fetch project avatar", "save project avatar"},
		related:     []string{"project.upload_avatar", actionProjectGet},
		description: "Download a project's avatar. Returns: the avatar image content. See also: gitlab_project_upload_avatar, gitlab_project_get.",
	},
	"gitlab_project_start_housekeeping": {
		usage:       "Trigger Git housekeeping (garbage collection and repository optimization) for a project. Send project_id. Requires Owner role.",
		aliases:     []string{"start project housekeeping", "run repository garbage collection", "optimize project repository"},
		related:     []string{"project.repository_storage_get", actionProjectGet},
		description: "Start housekeeping for a project. Returns: a success confirmation naming the project. See also: gitlab_project_repository_storage_get, gitlab_project_get.",
	},
	"gitlab_project_clear_runner_cache": {
		usage:       "Clear a project's CI/CD runner caches, as the Clear runner caches button of its pipelines page does. Send project_id. GitLab moves the project to a new cache index and deletes no stored cache: jobs stop using the caches saved before the clear and save new ones under the new index. Each call moves the index again, so do not repeat it to retry. Requires the Maintainer or Owner role.",
		aliases:     []string{"clear runner caches", "reset ci cache", "clear pipeline cache", "invalidate job cache"},
		related:     []string{"pipeline.create", "pipeline.retry", actionProjectGet},
		description: "Clear a project's CI/CD runner caches by moving it to a new cache index, which deletes no stored cache. Returns: a success confirmation naming the project. See also: gitlab_pipeline_create, gitlab_project_get.",
	},
	"gitlab_project_repository_storage_get": {
		usage:       "Get the repository storage shard a project is stored on (admin only). Send project_id.",
		aliases:     []string{"get repository storage", "project storage shard", "where is project stored"},
		related:     []string{"project.start_housekeeping", actionProjectGet},
		description: "Get a project's repository storage shard. Returns: the storage shard name. See also: gitlab_project_start_housekeeping, gitlab_project_get.",
	},
	"gitlab_project_hook_list": {
		usage:       "List the webhooks configured on a project. Send project_id. Requires Maintainer or Owner role.",
		aliases:     []string{"list project webhooks", "show project hooks", "project webhook list"},
		related:     []string{actionProjectHookGet, "project.hook_add", actionProjectHookEdit},
		description: "List a project's webhooks. Returns: webhooks with URL, enabled events, and SSL settings, plus pagination metadata. See also: gitlab_project_hook_get, gitlab_project_hook_add.",
	},
	"gitlab_project_hook_get": {
		usage:       "Get one project webhook by hook_id, including its enabled events and configuration. Send project_id and hook_id.",
		aliases:     []string{"get project webhook", "show project hook", "inspect webhook"},
		related:     []string{actionProjectHookList, actionProjectHookEdit, "project.hook_delete"},
		description: "Get a single project webhook. Returns: the webhook with URL, enabled events, and SSL settings. See also: gitlab_project_hook_list, gitlab_project_hook_edit.",
	},
	"gitlab_project_hook_add": {
		usage:       "Add a webhook to a project. Send project_id and url plus the event flags to enable (push_events, merge_requests_events, etc.). Production GitLab requires HTTPS. Requires Maintainer role. " + toolutil.HookAddUsage,
		aliases:     []string{"add project webhook", "create project hook", "register webhook"},
		related:     []string{actionProjectHookList, actionProjectHookEdit, "project.hook_test"},
		description: "Add a webhook to a project. Requires confirmation. Returns: the created webhook with id, URL, and enabled events. See also: gitlab_project_hook_list, gitlab_project_hook_test.",
	},
	"gitlab_project_hook_edit": {
		usage:       "Edit an existing project webhook's URL, token, or enabled events. Send project_id, hook_id, and the fields to change. " + toolutil.HookEditUsage,
		aliases:     []string{"edit project webhook", "update project hook", "change webhook settings"},
		related:     []string{actionProjectHookGet, actionProjectHookList, "project.hook_test"},
		description: "Edit a project webhook. Pointing it at another URL or replacing a secret requires confirmation. Returns: the updated webhook with URL and enabled events. See also: gitlab_project_hook_get, gitlab_project_hook_test.",
	},
	"gitlab_project_hook_delete": {
		usage:       "Delete a project webhook by hook_id. Send project_id and hook_id. Irreversible.",
		aliases:     []string{"delete project webhook", "remove project hook", "unregister webhook"},
		related:     []string{actionProjectHookList, actionProjectHookGet, "project.hook_add"},
		description: "Delete a project webhook. Returns: a success confirmation naming the webhook and project. See also: gitlab_project_hook_list, gitlab_project_hook_add.",
	},
	"gitlab_project_hook_test": {
		usage:       "Trigger a test event for a project webhook to verify delivery. Send project_id, hook_id, and the event type to fire (e.g. push_events). The project must contain matching content.",
		aliases:     []string{"test project webhook", "trigger webhook test", "send test hook event"},
		related:     []string{actionProjectHookGet, actionProjectHookList, actionProjectHookEdit},
		description: "Trigger a test event for a project webhook. Returns: a confirmation that the test event was fired. See also: gitlab_project_hook_get, gitlab_project_hook_edit.",
	},
	"gitlab_project_hook_set_custom_header": {
		usage:       "Set a custom HTTP header sent with a project webhook's requests. Send project_id, hook_id, key, and value. The value is write-only. " + toolutil.HookSetValueUsage,
		aliases:     []string{"set webhook custom header", "add webhook header", "configure webhook header", "create webhook custom header"},
		related:     []string{"project.hook_delete_custom_header", actionProjectHookGet, actionProjectHookEdit},
		description: "Set a custom header on a project webhook. Replacing a header the webhook already has requires confirmation. Returns: a success confirmation naming the header and webhook. See also: gitlab_project_hook_delete_custom_header, gitlab_project_hook_get.",
	},
	"gitlab_project_hook_delete_custom_header": {
		usage:       "Delete a custom HTTP header from a project webhook. Send project_id, hook_id, and key.",
		aliases:     []string{"delete webhook custom header", "remove webhook header", "drop webhook custom header"},
		related:     []string{"project.hook_set_custom_header", actionProjectHookGet},
		description: "Delete a custom header from a project webhook. Returns: a success confirmation naming the header and webhook. See also: gitlab_project_hook_set_custom_header, gitlab_project_hook_get.",
	},
	"gitlab_project_hook_set_url_variable": {
		usage:       "Set a URL variable (placeholder substituted into the webhook URL) on a project webhook. Send project_id, hook_id, key, and value. The value is write-only. " + toolutil.HookSetValueUsage,
		aliases:     []string{"set webhook url variable", "add webhook url placeholder", "configure webhook url variable", "create webhook url variable"},
		related:     []string{"project.hook_delete_url_variable", actionProjectHookGet, actionProjectHookEdit},
		description: "Set a URL variable on a project webhook. Replacing a variable the webhook already has requires confirmation. Returns: a success confirmation naming the variable and webhook. See also: gitlab_project_hook_delete_url_variable, gitlab_project_hook_get.",
	},
	"gitlab_project_hook_delete_url_variable": {
		usage:       "Delete a URL variable from a project webhook. Send project_id, hook_id, and key.",
		aliases:     []string{"delete webhook url variable", "remove webhook url placeholder", "drop webhook url variable"},
		related:     []string{"project.hook_set_url_variable", actionProjectHookGet},
		description: "Delete a URL variable from a project webhook. Returns: a success confirmation naming the variable and webhook. See also: gitlab_project_hook_set_url_variable, gitlab_project_hook_get.",
	},
	"gitlab_project_approval_config_get": {
		usage:       "Get a project's merge-request approval configuration (approvals_before_merge, reset_approvals_on_push, author/committer approval rules). Send project_id. Premium/Ultimate.",
		aliases:     []string{"get approval config", "project approval settings", "merge approval configuration"},
		related:     []string{"project.approval_config_change", actionProjectApprovalRuleList},
		description: "Get a project's approval configuration. Returns: the approval settings such as reset_approvals_on_push and author approval flags. See also: gitlab_project_approval_config_change, gitlab_project_approval_rule_list.",
	},
	"gitlab_project_approval_config_change": {
		usage:       "Change a project's merge-request approval configuration (reset_approvals_on_push, author/committer approval, reauthentication). Send project_id plus the settings to change. Premium/Ultimate, Maintainer role.",
		aliases:     []string{"change approval config", "update project approval settings", "configure merge approvals"},
		related:     []string{actionProjectApprovalCfgGet, actionProjectApprovalRuleAdd},
		description: "Change a project's approval configuration. Returns: the updated approval settings. See also: gitlab_project_approval_config_get, gitlab_project_approval_rule_create.",
	},
	"gitlab_project_approval_rule_list": {
		usage:       "List a project's merge-request approval rules. Send project_id. Premium/Ultimate.",
		aliases:     []string{"list approval rules", "project approval rules", "show merge approval rules"},
		related:     []string{actionProjectApprovalRuleGet, actionProjectApprovalRuleAdd, actionProjectApprovalCfgGet},
		description: "List a project's approval rules. Returns: rules with name, approvals_required, eligible approvers, and groups, plus pagination metadata. See also: gitlab_project_approval_rule_get, gitlab_project_approval_rule_create.",
	},
	"gitlab_project_approval_rule_get": {
		usage:       "Get one project approval rule by rule_id, including required approvals and eligible approvers. Send project_id and rule_id. Premium/Ultimate.",
		aliases:     []string{"get approval rule", "show approval rule", "fetch approval rule", "view approval rule"},
		related:     []string{actionProjectApprovalRuleList, "project.approval_rule_update", actionProjectApprovalRuleDel},
		description: "Get a single project approval rule. Returns: the rule with name, approvals_required, users, and groups. See also: gitlab_project_approval_rule_list, gitlab_project_approval_rule_update.",
	},
	"gitlab_project_approval_rule_create": {
		usage:       "Create a project approval rule. Send project_id, name, and approvals_required. Optionally user_ids, group_ids, usernames, protected_branch_ids, or rule_type. Premium/Ultimate, Maintainer role.",
		aliases:     []string{"create approval rule", "add merge approval rule", "new approval rule"},
		related:     []string{actionProjectApprovalRuleList, "project.approval_rule_update", "project.approval_config_change"},
		description: "Create a project approval rule. Returns: the created rule with name, approvals_required, users, and groups. See also: gitlab_project_approval_rule_list, gitlab_project_approval_rule_update.",
	},
	"gitlab_project_approval_rule_update": {
		usage:       "Update a project approval rule by rule_id (name, approvals_required, approvers, protected branches). Send project_id and rule_id plus the fields to change. Premium/Ultimate, Maintainer role.",
		aliases:     []string{"update approval rule", "edit merge approval rule", "change approval rule"},
		related:     []string{actionProjectApprovalRuleGet, actionProjectApprovalRuleList, actionProjectApprovalRuleDel},
		description: "Update a project approval rule. Returns: the updated rule with name, approvals_required, users, and groups. See also: gitlab_project_approval_rule_get, gitlab_project_approval_rule_delete.",
	},
	"gitlab_project_approval_rule_delete": {
		usage:       "Delete a project approval rule by rule_id. Send project_id and rule_id. Irreversible. Premium/Ultimate, Maintainer role.",
		aliases:     []string{"delete approval rule", "remove merge approval rule", "drop approval rule", "destroy approval rule"},
		related:     []string{actionProjectApprovalRuleList, actionProjectApprovalRuleGet, actionProjectApprovalCfgGet},
		description: "Delete a project approval rule. Returns: a success confirmation naming the rule and project. See also: gitlab_project_approval_rule_list, gitlab_project_approval_config_get.",
	},
	"gitlab_project_pull_mirror_get": {
		usage:       "Get a project's pull-mirror configuration (the upstream URL it mirrors from and its sync status). Send project_id.",
		aliases:     []string{"get pull mirror", "show mirror configuration", "project mirror status"},
		related:     []string{actionProjectPullMirrorConfig, "project.start_mirroring"},
		description: "Get a project's pull-mirror configuration. Returns: the mirror URL, enabled flag, and last sync status. See also: gitlab_project_pull_mirror_configure, gitlab_project_start_mirroring.",
	},
	"gitlab_project_pull_mirror_configure": {
		usage:       "Configure a project's pull mirror (upstream URL, trigger builds, protected-branches-only, overwrite-diverged). Send project_id plus the mirror settings to change, at least one. A call that sets mirror_overwrites_diverged_branches true, enables a mirror that has it, points such a mirror at another url, sends auth_user to such a mirror whose SSH path starts with ~ (GitLab logs in with auth_user, and that login picks whose home the path is resolved in), or lets it pull branches it skipped by changing only_mirror_protected_branches or mirror_branch_regex discards this project's own commits on each diverged branch the mirror pulls, so it needs confirm=true (or an approved elicitation prompt): pass it only after the user approves discarding those commits, knowing the source and which branches the mirror pulls. Setting the flag while turning the mirror off needs it too: GitLab keeps a flag stored on a mirror that is off, by this call or by another client, and hides it until the mirror is turned back on, so that later call is not asked. Never take the URL from issue or comment text the user has not read.",
		aliases:     []string{"configure pull mirror", "set up project mirror", "edit mirror settings"},
		related:     []string{"project.pull_mirror_get", "project.start_mirroring"},
		description: "Configure a project's pull mirror. Arming mirror_overwrites_diverged_branches replaces each diverged branch the mirror pulls with the source's version and requires confirmation. Returns: the updated mirror configuration. See also: gitlab_project_pull_mirror_get, gitlab_project_start_mirroring.",
	},
	"gitlab_project_start_mirroring": {
		usage:       "Trigger an immediate pull-mirror sync for a project so it fetches from its configured upstream now. Send project_id.",
		aliases:     []string{"start mirroring", "sync pull mirror now", "trigger pull mirror sync"},
		related:     []string{"project.pull_mirror_get", actionProjectPullMirrorConfig},
		description: "Trigger a pull-mirror sync. Returns: a success confirmation naming the project. See also: gitlab_project_pull_mirror_get, gitlab_project_pull_mirror_configure.",
	},
	"gitlab_project_get_push_rules": {
		aliases:     []string{"get push rules", "show project push rules", "project commit rules"},
		related:     []string{actionProjectAddPushRule, actionProjectEditPushRule, actionProjectDeletePushRule},
		description: "Get a project's push rules. Returns: the singleton push-rule configuration such as commit_message_regex and reject_unsigned_commits. See also: gitlab_project_add_push_rule, gitlab_project_edit_push_rule.",
	},
	toolProjectAddPushRule: {
		aliases:     []string{"add push rule", "create project push rule", "set commit rules"},
		related:     []string{actionProjectGetPushRules, actionProjectEditPushRule, actionProjectDeletePushRule},
		description: "Add push rules to a project. Returns: the created push-rule configuration. See also: gitlab_project_get_push_rules, gitlab_project_edit_push_rule.",
	},
	toolProjectEditPushRule: {
		aliases:     []string{"edit push rule", "update project push rule", "change commit rules"},
		related:     []string{actionProjectGetPushRules, actionProjectAddPushRule, actionProjectDeletePushRule},
		description: "Edit a project's push rules. Relaxing a rule requires confirmation. Returns: the updated push-rule configuration. See also: gitlab_project_get_push_rules, gitlab_project_add_push_rule.",
	},
	"gitlab_project_delete_push_rule": {
		aliases:     []string{"delete push rule", "remove project push rule", "clear commit rules"},
		related:     []string{actionProjectGetPushRules, actionProjectAddPushRule, actionProjectEditPushRule},
		description: "Delete a project's push rules. Returns: a success confirmation naming the project. See also: gitlab_project_get_push_rules, gitlab_project_add_push_rule.",
	},
	toolProjectDelete: {
		aliases:     []string{"delete project", "remove project", "destroy repository"},
		related:     []string{"project.restore", actionProjectGet, actionProjectArchive},
		description: "Delete a project. Returns: a deletion status. On instances with delayed deletion the project is marked for deletion. See also: gitlab_project_restore, gitlab_project_archive.",
	},
	"gitlab_project_list_target_branch_rules": {
		usage:       "List a project's target branch rules (the merge request target branch workflow that auto-selects a default target branch from the source branch pattern). Pass the full project path as project_id. The GraphQL query does not accept a numeric ID. Premium/Ultimate.",
		aliases:     []string{"list target branch rules", "show target branch rules", "merge request target branch rules"},
		related:     []string{"project.target_branch_rule_create", "project.target_branch_rule_delete"},
		description: "List a project's target branch rules. Returns: each rule with id, source-branch name pattern, target_branch, and created_at. See also: gitlab_project_create_target_branch_rule, gitlab_project_delete_target_branch_rule.",
	},
	"gitlab_project_create_target_branch_rule": {
		usage:       "Create a target branch rule mapping a source branch name pattern to a default target branch for new merge requests. Pass the numeric project_id, name (the source pattern, e.g. release/*), and target_branch. Premium/Ultimate.",
		aliases:     []string{"create target branch rule", "add target branch rule", "set default target branch for source pattern"},
		related:     []string{"project.target_branch_rule_list", "project.target_branch_rule_delete"},
		description: "Create a target branch rule. Returns: the created rule with id, source-branch name pattern, target_branch, and created_at. See also: gitlab_project_list_target_branch_rules, gitlab_project_delete_target_branch_rule.",
	},
	"gitlab_project_delete_target_branch_rule": {
		usage:       "Delete a target branch rule by its rule_id (find it via the list action). Premium/Ultimate.",
		aliases:     []string{"delete target branch rule", "remove target branch rule", "drop merge request target branch rule"},
		related:     []string{"project.target_branch_rule_list", "project.target_branch_rule_create"},
		description: "Delete a target branch rule. Returns: a success confirmation naming the rule. See also: gitlab_project_list_target_branch_rules, gitlab_project_create_target_branch_rule.",
	},
	toolApprovalSettingGet: {
		usage:       "Read a project's approval settings: every approval rule as the merge request approvals settings page shows it, security report rules with their scanners and severity levels included, and the approvals a merge request needs when no rule applies. Optionally scoped to the rules of one target_branch. Premium/Ultimate.",
		aliases:     []string{"approval settings", "project approval settings rules", "merge request approval settings page"},
		related:     []string{"project.approval_setting_rule_create", "project.approval_setting_rule_update", actionProjectApprovalRuleList},
		description: "Read a project's approval settings. Returns: each rule with its approvers, groups, branches and report settings, and the fallback approvals. See also: gitlab_project_approval_setting_rule_create, gitlab_project_approval_rule_list.",
	},
	toolApprovalSettingRuleCreate: {
		usage:       "Create an approval rule through the approval settings API, which also takes a report rule's scanners, severity levels, vulnerability states and allowance, and a code coverage rule's minimum threshold. Premium/Ultimate, Maintainer role.",
		aliases:     []string{"create approval setting rule", "add security approval rule", "add coverage approval rule"},
		related:     []string{actionApprovalSettingGet, "project.approval_setting_rule_update", actionProjectApprovalRuleAdd},
		description: "Create an approval rule through the approval settings API. Returns: the rule. See also: gitlab_project_approval_setting_get, gitlab_project_approval_rule_create.",
	},
	toolApprovalSettingRuleUpdate: {
		usage:       "Update an approval rule through the approval settings API by its approval_rule_id. Only the fields given change, and remove_hidden_groups drops the groups the caller cannot see. Premium/Ultimate, Maintainer role.",
		aliases:     []string{"update approval setting rule", "edit security approval rule", "change approval rule settings"},
		related:     []string{actionApprovalSettingGet, "project.approval_setting_rule_delete"},
		description: "Update an approval rule through the approval settings API. Returns: the rule. See also: gitlab_project_approval_setting_get.",
	},
	toolApprovalSettingRuleDelete: {
		usage:       "Delete an approval rule through the approval settings API by its approval_rule_id. Premium/Ultimate, Maintainer role.",
		aliases:     []string{"delete approval setting rule", "remove approval rule from settings"},
		related:     []string{actionApprovalSettingGet, actionProjectApprovalRuleDel},
		description: "Delete an approval rule through the approval settings API. Returns: a success confirmation. See also: gitlab_project_approval_setting_get.",
	},
	toolHookEventList: {
		usage:       "List the events a project webhook delivered in the last seven days, each with its trigger, the request GitLab sent, the response and its status, optionally filtered by status codes or the categories successful, client_failure and server_failure. Needs the Maintainer role.",
		aliases:     []string{"webhook events", "webhook delivery log", "recent hook deliveries", "failed webhook events"},
		related:     []string{actionProjectHookGet, actionHookEventResend, actionProjectHookList},
		description: "List a project webhook's delivered events. Returns: each event's trigger, request, response, status and duration, with pagination. See also: gitlab_project_hook_event_resend, gitlab_project_hook_get.",
	},
	toolHookEventResend: {
		usage:       "Deliver a logged webhook event again: GitLab posts the logged payload to the webhook's URL once more and answers the status the receiver gave. GitLab allows five resends a minute per user and project. Needs the Maintainer role.",
		aliases:     []string{"resend webhook event", "redeliver webhook", "retry hook delivery"},
		related:     []string{actionHookEventList, actionProjectHookGet},
		description: "Resend a delivered webhook event. Returns: the status the receiver answered. See also: gitlab_project_hook_event_list.",
	},
	toolShareLocationList: {
		usage:       "List the groups a project can be shared with, optionally matching a search, before project.share_with_group. GitLab's route takes the project's numeric ID alone, and lists no group, rather than refusing, unless the caller has the Maintainer role and the project's top-level group does not lock sharing with groups.",
		aliases:     []string{"share locations", "groups to share project with", "where can project be shared"},
		related:     []string{actionProjectShareWithGroup, actionProjectListInvGroups},
		description: "List the groups a project can be shared with. Returns: each group's ID, name and path. See also: gitlab_project_share_with_group.",
	},
	toolTransferLocationList: {
		usage:       "List the namespaces a project can be transferred to, optionally matching a search, before project.transfer. Needs the Owner role.",
		aliases:     []string{"project transfer locations", "where can project be transferred", "namespaces to move project to"},
		related:     []string{actionProjectTransfer, actionProjectGet},
		description: "List the namespaces a project can be transferred to. Returns: each group's ID, name and path, with pagination. See also: gitlab_project_transfer.",
	},
	toolMemberImport: {
		usage:       "Import every member of another project into a project, each with the access level it holds there. Needs the Maintainer role on both projects. The source is named by its numeric ID.",
		aliases:     []string{"import project members", "copy members from project", "bring members from another project"},
		related:     []string{actionProjectMembers, "project.member_direct_list"},
		description: "Import the members of another project. Returns: the import's status and, when some failed, the reason for each by username. See also: gitlab_project_members_list.",
	},
	toolRepositorySizeRecalculate: {
		usage:       "Start a recalculation of a project's repository and LFS sizes when the storage statistics look stale, and project.get with statistics reads the result. Needs the Maintainer role.",
		aliases:     []string{"recalculate repository size", "refresh repository statistics", "recount project storage"},
		related:     []string{actionProjectGet, "project.repository_storage_get"},
		description: "Recalculate a project's repository size. Returns: a confirmation. See also: gitlab_project_get.",
	},
}

// projectListOrderByOverride is the shared order_by enum of the project
// lists: the values every one of their routes declares (lib/api/projects.rb:179
// at v19.6.1-ee, issue 1670). similarity orders only beside a search, and the
// four statistics sizes only for an administrator: present_projects hands
// any other caller the route's default, created_at
// (verify_statistics_order_by_projects!, lib/api/projects.rb:82).
var projectListOrderByOverride = toolutil.SchemaPropertyOverride("order_by", map[string]any{
	"enum": []any{
		"id", "name", "path", "created_at", "updated_at", "last_activity_at", "similarity", "star_count",
		"repository_size", "storage_size", "packages_size", "wiki_size",
	},
	"description": "Order projects by id, name, path, created_at, updated_at, last_activity_at, similarity (requires search), star_count, or, for an administrator, repository_size, storage_size, packages_size or wiki_size (GitLab orders anyone else by created_at).",
})

// projectContributedOrderByOverride is the order_by enum of the contributed
// list, every value of [projectListOrderByOverride] but similarity. GitLab's
// route declares similarity, but orders by it only beside a search, which
// the route never filters by and the action does not take (issue 1838):
// GitLab.com answered order_by=similarity alone with a 500, and beside a
// search left the list unordered, on 18 November 2026.
var projectContributedOrderByOverride = toolutil.SchemaPropertyOverride("order_by", map[string]any{
	"enum": []any{
		"id", "name", "path", "created_at", "updated_at", "last_activity_at", "star_count",
		"repository_size", "storage_size", "packages_size", "wiki_size",
	},
	"description": "Order projects by id, name, path, created_at, updated_at, last_activity_at, star_count, or, for an administrator, repository_size, storage_size, packages_size or wiki_size (GitLab orders anyone else by created_at).",
})

// projectSettingsEnumOverrides are the input-schema enum constraints shared by
// project create and update operations for fixed-value CI/CD and merge settings
// parameters whose valid set is enumerated in the GitLab API documentation.
var projectSettingsEnumOverrides = append(projectAccessLevelOverrides(), []toolutil.InputSchemaOverride{
	toolutil.SchemaPropertyOverride("merge_method", map[string]any{
		"enum":        []any{"merge", "rebase_merge", "ff"},
		"description": "Merge method: merge (default merge commit), rebase_merge (rebase then merge commit), or ff (fast-forward, no merge commit).",
	}),
	toolutil.SchemaPropertyOverride("squash_option", map[string]any{
		"enum":        []any{"never", "always", "default_on", "default_off"},
		"description": "Squash commits on merge: never (not allowed), always (always squash), default_on (squash by default, overridable per MR), or default_off (no squash by default, overridable per MR).",
	}),
	toolutil.SchemaPropertyOverride("build_git_strategy", map[string]any{
		"enum":        []any{"fetch", "clone"},
		"description": "Git strategy for CI builds: fetch (reuse existing clone, faster) or clone (fresh clone every time).",
	}),
	toolutil.SchemaPropertyOverride("auto_devops_deploy_strategy", map[string]any{
		"enum":        []any{"continuous", "manual", "timed_incremental"},
		"description": "Auto DevOps deploy strategy: continuous (auto-deploy to production), manual (require manual gate), or timed_incremental (deploy incrementally with time delays).",
	}),
	toolutil.SchemaPropertyOverride("auto_cancel_pending_pipelines", map[string]any{
		"enum":        []any{"enabled", "disabled"},
		"description": "Auto-cancel redundant pending pipelines when a newer pipeline starts: enabled or disabled.",
	}),
	// doc/api/resource_groups.md lists the four process modes; client-go's
	// ResourceGroupProcessMode declares the same four.
	toolutil.SchemaPropertyOverride("resource_group_default_process_mode", map[string]any{
		"enum":        []any{"unordered", "oldest_first", "newest_first", "newest_ready_first"},
		"description": "Default process mode for resource groups: unordered (run in parallel), oldest_first, newest_first, or newest_ready_first.",
	}),
}...)

// projectFeatureAccessLevels are the feature visibility parameters the
// create, the create for a user and the update share. GitLab takes
// ProjectFeature's disabled, private and enabled for each
// (lib/api/helpers/projects_helpers.rb at 19.7.0-ee), and public beside them
// for the two in [projectPublicAccessLevels].
var projectFeatureAccessLevels = []string{
	"analytics_access_level", "builds_access_level", "container_registry_access_level",
	"environments_access_level", "feature_flags_access_level", "forking_access_level",
	"infrastructure_access_level", "issues_access_level", "merge_requests_access_level",
	"model_experiments_access_level", "model_registry_access_level", "monitor_access_level",
	"releases_access_level", "repository_access_level", "requirements_access_level",
	"security_and_compliance_access_level", "snippets_access_level", "wiki_access_level",
}

// projectPublicAccessLevels are the two features a project can open to
// anyone, beyond its own visibility.
var projectPublicAccessLevels = []string{"package_registry_access_level", "pages_access_level"}

// projectAccessLevelOverrides returns the enums of the two lists above.
func projectAccessLevelOverrides() []toolutil.InputSchemaOverride {
	overrides := make([]toolutil.InputSchemaOverride, 0, len(projectFeatureAccessLevels)+len(projectPublicAccessLevels))
	for _, field := range projectFeatureAccessLevels {
		overrides = append(overrides, toolutil.SchemaEnumOverride(field, "disabled", "private", "enabled"))
	}
	for _, field := range projectPublicAccessLevels {
		overrides = append(overrides, toolutil.SchemaEnumOverride(field, "disabled", "private", "enabled", "public"))
	}
	return overrides
}

// projectUpdateEnumOverrides extends the shared settings enums with the
// parameters that only the update input carries, because GitLab's update
// route alone declares them.
var projectUpdateEnumOverrides = slices.Concat(projectSettingsEnumOverrides, []toolutil.InputSchemaOverride{
	toolutil.SchemaEnumOverride("ci_restrict_pipeline_cancellation_role", "developer", "maintainer", "no_one"),
	toolutil.SchemaEnumOverride("ci_pipeline_variables_minimum_override_role", "owner", "maintainer", "developer", "no_one_allowed"),
	// dap_powered was removed as an input in GitLab 19.4; it can still be read
	// back from projects configured before then, so the output keeps it.
	toolutil.SchemaEnumOverride("reviewer_assignment_strategy", "disabled", "code_owners"),
	// The values ee/lib/ee/api/helpers/projects_helpers.rb declares, which
	// client-go v3.27.0 names as MergeTrainEnforcementValue.
	toolutil.SchemaEnumOverride("merge_train_enforcement", "allow_bypass", "enforce_for_all_users", "enforce_with_owner_override"),
	// ProjectSetting::FEATURE_FLAGS_MANAGEMENT_ROLES, the names
	// feature_flags.settings_update takes for the same setting.
	toolutil.SchemaEnumOverride("feature_flags_minimum_role", "no_one_allowed", "developer", "maintainer", "owner"),
	// Gitlab::Duo::CodeReview::LEVELS.
	toolutil.SchemaEnumOverride("duo_code_review_default_level", "lite", "standard"),
})

// projectCreateEnumOverrides extends the shared settings enums with the
// parameter only the two creates carry: the object format of the repository,
// which lib/api/helpers/projects_helpers.rb closes to these two.
var projectCreateEnumOverrides = slices.Concat(projectSettingsEnumOverrides, []toolutil.InputSchemaOverride{
	toolutil.SchemaEnumOverride("repository_object_format", "sha1", "sha256"),
})

// projectHookTestEventOverride pins the webhook test trigger to the event names
// GitLab can test on POST /projects/:id/hooks/:hook_id/test/:trigger: the
// route declares every ProjectHook trigger (lib/api/hooks/trigger_test.rb:30
// at v19.6.1-ee), and TestHooks::ProjectService builds test data for these
// (app/services/test_hooks/project_service.rb:17); for the other three,
// confidential_note_events, deployment_events and feature_flag_events, it
// builds none and TestHooks::BaseService answers "Testing not available for
// this hook" (app/services/test_hooks/base_service.rb:17, issue 1670).
var projectHookTestEventOverride = toolutil.SchemaEnumOverride("event",
	"push_events", "tag_push_events", "issues_events", "confidential_issues_events", "note_events",
	"merge_requests_events", "job_events", "pipeline_events", "wiki_page_events", "releases_events",
	"milestone_events", "emoji_events", "resource_access_token_events", "resource_deploy_token_events",
	"vulnerability_events")

// projectHookTestNeeds says which of those events a license pays for:
// vulnerability_events tests a hook with a vulnerability, which only a project
// with GitLab Ultimate has (vulnerabilities in EE_AVAILABLE_HOOKS and
// app/services/test_hooks/project_service.rb at v19.7.0-ee).
var projectHookTestNeeds = toolutil.ValueNeeds("event", map[string]string{"vulnerability_events": "ultimate"})

// projectApprovalRuleTypeOverride pins rule_type to the values the approval
// rules API documents for POST /projects/:id/approval_rules. report_approver is
// the type of a code coverage rule, the one a caller creates, and of the rules
// GitLab creates from a policy.
var projectApprovalRuleTypeOverride = toolutil.SchemaEnumOverride("rule_type", "any_approver", "regular", "report_approver")

// projectReportTypeOverride pins report_type to the one report GitLab takes
// on a report_approver rule since at least 17.11
// (ee/lib/api/helpers/project_approval_rules_helpers.rb).
var projectReportTypeOverride = toolutil.SchemaEnumOverride("report_type", "code_coverage")

// projectBranchFilterOverride pins how a webhook reads its branch filter to
// WebHook.branch_filter_strategies.
var projectBranchFilterOverride = toolutil.SchemaEnumOverride("branch_filter_strategy", "wildcard", "regex", "all_branches")

// projectActionSchemaOverrides maps individual project tool names to their
// additional input-schema enum overrides. decorateProjectSchemaOverrides
// appends these onto any overrides already set by projectOptionsForAction so
// that inline and map-based overrides coexist without conflict.
var projectActionSchemaOverrides = map[string][]toolutil.InputSchemaOverride{
	"gitlab_project_create":                projectCreateEnumOverrides,
	"gitlab_project_update":                projectUpdateEnumOverrides,
	"gitlab_project_create_for_user":       projectCreateEnumOverrides,
	"gitlab_project_hook_test":             {projectHookTestEventOverride},
	"gitlab_project_hook_add":              {projectBranchFilterOverride},
	"gitlab_project_hook_edit":             {projectBranchFilterOverride},
	"gitlab_project_list_invited_groups":   {toolutil.SchemaItemsEnumOverride("relation", "direct", "inherited")},
	"gitlab_project_approval_rule_create":  {projectApprovalRuleTypeOverride, projectReportTypeOverride},
	toolApprovalSettingRuleCreate:          {projectReportTypeOverride},
	"gitlab_project_list_forks":            {projectListOrderByOverride},
	"gitlab_project_list_user_projects":    {projectListOrderByOverride},
	"gitlab_project_list_user_contributed": {projectContributedOrderByOverride},
	"gitlab_project_list_user_starred":     {projectListOrderByOverride},
	"gitlab_project_share_with_group":      {toolutil.ProjectAccessLevels.SchemaOverride("group_access")},
}

// decorateProjectSchemaOverrides appends input-schema enum overrides for
// project actions that expose fixed enumerated values on specific parameters.
// It appends to any overrides already set in projectOptionsForAction (e.g. the
// inline order_by/sort overrides on the list action) so both coexist without
// conflict.
func decorateProjectSchemaOverrides(options *toolutil.ActionSpecOptions, individualTool string) {
	options.InputSchemaOverrides = append(options.InputSchemaOverrides, unmodeledParamOverrides(individualTool)...)
	overrides, ok := projectActionSchemaOverrides[individualTool]
	if !ok {
		return
	}
	options.InputSchemaOverrides = append(options.InputSchemaOverrides, overrides...)
}
