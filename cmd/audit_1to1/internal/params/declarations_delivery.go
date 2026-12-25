// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// deliveryDeclarations answers the findings of lot L07 of issue 1599 on the
// routes of merge requests, CI/CD, the repository, environments and releases
// that this server answers rather than sends. The GitLab sources the reasons
// cite are read at the v19.6 line the live record was taken from.
// paramDeclarations appends it after its own rows, in the order
// lotDeclarations names the lots.
func deliveryDeclarations() []paramDeclaration {
	// Reasons shared by more than one declaration, local so the coverage
	// profile, which marks function bodies only, sees them.
	const (
		reasonJobToken = "lib/api/ci/job_artifacts.rb declares job_token on every artifact route that allows a CI job's " +
			"token (route_setting :authentication, job_token_allowed: true): it is the CI_JOB_TOKEN of a running job, " +
			"another credential than the token this server authenticates every request with, so no input carries one"
		reasonMRCollaboration = "lib/api/merge_requests.rb declares allow_maintainer_to_push as: :allow_collaboration, " +
			"'[deprecated] See allow_collaboration', so GitLab applies it as allow_collaboration, which the input offers"
		reasonApprovalPassword = "ee/lib/api/merge_request_approval_settings.rb mirrors require_password_to_approve and " +
			"require_reauthentication_to_approve into each other in setting_params until the old spelling is removed " +
			"(gitlab-org/gitlab issue 431346), and the input offers require_reauthentication_to_approve"
		reasonEnvironmentSlug = "lib/api/environments.rb declares slug with absence: 'is automatically generated and " +
			"cannot be changed', hidden from the documentation: GitLab refuses a request that carries it"
		reasonApprovalRuleOnCreate = "ee/lib/api/protected_environments.rb shares optional_approval_rules between the " +
			"POST and the PUT, and with them the id and _destroy of shared_update_params, which name a rule the protected " +
			"environment already has; the POST answers 409 when the environment is protected already, so the " +
			"ProtectedEnvironments::CreateService it calls builds a new record that has no rule to update or destroy"
		reasonMRLists  = "ListMergeRequestsOptions and ListProjectMergeRequestsOptions lack source_project_id, which ListGroupMergeRequestsOptions models"
		reasonMRCreate = "CreateMergeRequestOptions lacks add_labels, remove_labels and approval_rules_attributes"
		reasonMRUpdate = "UpdateMergeRequestOptions lacks approval_rules_attributes and approvals_before_merge, which CreateMergeRequestOptions models"
		// The declared id would make GitLab look for a rule of a merge
		// request that is not saved yet, which nested attributes answer with
		// a record not found.
		reasonMRCreateRuleID = "lib/api/merge_requests.rb shares optional_params with the update, and with them the id of an approval rule " +
			"the merge request already has, and a merge request that does not exist yet has none to name"
		reasonMRApprove          = "ApproveMergeRequestOptions lacks approval_password and publish_review"
		reasonGroupOwnerRemovals = "ee/lib/api/merge_request_approval_settings.rb shares its params between the project and the group, and for a " +
			"group MergeRequestApprovalSettings::UpdateService assigns params.except(:selective_code_owner_removals), with " +
			"GroupMergeRequestApprovalSetting#selective_code_owner_removals answering false whatever was sent (v19.7.0-ee), so " +
			"the group's update offers no such input"
		reasonBranches    = "UpdateProtectedBranchOptions and UpdateGroupProtectedBranchOptions lack unprotect_access_level"
		reasonArtifacts   = "DownloadArtifactsFileOptions and GetJobArtifactsOptions lack download_mode and search_recent_successful_pipelines"
		reasonCommits     = "ListCommitsOptions lacks follow and order"
		reasonChangelog   = "GenerateChangelogDataOptions and AddChangelogOptions lack config_file_ref"
		reasonPipelines   = "ListProjectPipelinesOptions lacks ids and iids"
		reasonSchedules   = "ListPipelinesTriggeredByScheduleOptions models the pagination alone"
		reasonRunnerLists = "ListRunnersOptions, ListProjectRunnersOptions and ListGroupsRunnersOptions lack version_prefix, and ListGroupsRunnersOptions paused"
		reasonReleaseList = "ListReleasesOptions lacks updated_after and updated_before"
		reasonMilestones  = "CreateReleaseOptions and UpdateReleaseOptions model milestones by title and lack milestone_ids"
	)
	declared := []paramDeclaration{}
	declare := func(route, category, reason string, params ...string) {
		for _, param := range params {
			declared = append(declared, paramDeclaration{Route: route, Param: param, Category: category, Reason: reason})
		}
	}
	for _, route := range []string{
		"GET /projects/:id/jobs/:job_id/artifacts",
		"GET /projects/:id/jobs/:job_id/artifacts/*artifact_path",
		"GET /projects/:id/jobs/:job_id/artifacts/tree",
		"GET /projects/:id/jobs/artifacts/:ref_name/download",
		"GET /projects/:id/jobs/artifacts/:ref_name/raw/*artifact_path",
	} {
		declare(route, categoryOtherCredential, reasonJobToken, "job_token")
	}
	declare("POST /projects/:id/merge_requests", categoryDeprecatedAlias, reasonMRCollaboration, "allow_maintainer_to_push")
	declare("PUT /projects/:id/merge_requests/:merge_request_iid", categoryDeprecatedAlias, reasonMRCollaboration, "allow_maintainer_to_push")
	declare("POST /runners", categoryDeprecatedAlias,
		"lib/api/ci/runner.rb declares maintainer_note as 'Deprecated: see maintenance_note', mutually exclusive with it, "+
			"and folds it into maintenance_note when that is absent, which runner.register offers", "maintainer_note")
	declare("PUT /projects/:id/merge_request_approval_setting", categoryDeprecatedAlias, reasonApprovalPassword, "require_password_to_approve")
	declare("PUT /groups/:id/merge_request_approval_setting", categoryDeprecatedAlias, reasonApprovalPassword, "require_password_to_approve")
	declare("GET /projects/:id/ci/lint", categoryDeprecatedAlias,
		"lib/api/lint.rb declares sha as 'Deprecated. Use `content_ref` instead.', mutually exclusive with it, and reads "+
			"params[:content_ref] || params[:sha], so GitLab applies it as content_ref, which template.lint_project offers", "sha")
	declare("GET /projects/:id/terraform/state/:name", categoryDeclaredNotApplied,
		"lib/api/terraform/state.rb declares the lock ID on the whole state namespace and hands it to "+
			"Terraform::RemoteStateHandler as lock_id, and the GET calls find_with_lock, which retrieves the state with "+
			"find_only and never reads lock_id (app/services/terraform/remote_state_handler.rb): only the lock, the unlock "+
			"and the writes compare it", "ID")
	declare("POST /projects/:id/environments", categoryDeclaredNotApplied, reasonEnvironmentSlug, "slug")
	declare("PUT /projects/:id/environments/:environment_id", categoryDeclaredNotApplied, reasonEnvironmentSlug, "slug")
	declare("POST /projects/:id/protected_environments", categoryDeclaredNotApplied, reasonApprovalRuleOnCreate, "approval_rules[_destroy]", "approval_rules[id]")
	declare("POST /groups/:id/protected_environments", categoryDeclaredNotApplied, reasonApprovalRuleOnCreate, "approval_rules[_destroy]", "approval_rules[id]")

	await := func(route, reason string, params ...string) {
		declared = append(declared, awaiting(route, reason, params...)...)
	}
	await("GET /merge_requests", reasonMRLists, "source_project_id")
	await("GET /projects/:id/merge_requests", reasonMRLists, "source_project_id")
	await("GET /projects/:id/deployments/:deployment_id/merge_requests",
		"ListMergeRequestsOptions, which a deployment's merge request list sends, lacks source_project_id", "source_project_id")
	await("POST /projects/:id/merge_requests", reasonMRCreate, "add_labels", "approval_rules_attributes", "remove_labels")
	declare("POST /projects/:id/merge_requests", categoryDeclaredNotApplied, reasonMRCreateRuleID, "approval_rules_attributes[id]")
	await("PUT /projects/:id/merge_requests/:merge_request_iid", reasonMRUpdate, "approval_rules_attributes", "approvals_before_merge")
	await("POST /projects/:id/merge_requests/:merge_request_iid/approve", reasonMRApprove, "approval_password", "publish_review")
	await("POST /projects/:id/merge_requests/:merge_request_iid/pipelines",
		"CreateMergeRequestPipeline takes no options, so it cannot send async", "async")
	await("PUT /projects/:id/merge_requests/:merge_request_iid/merge", "AcceptMergeRequestOptions lacks skip_merge_train", "skip_merge_train")
	await("POST /projects/:id/merge_requests/:merge_request_iid/draft_notes/bulk_publish",
		"PublishAllDraftNotesOptions lacks ids, which GitLab 19.7 added", "ids")
	declare("PUT /groups/:id/merge_request_approval_setting", categoryDeclaredNotApplied, reasonGroupOwnerRemovals, "selective_code_owner_removals")
	declare("PATCH /projects/:id/protected_branches/:name", categoryUpstream, reasonBranches, "unprotect_access_level")
	declare("PATCH /groups/:id/protected_branches/:name", categoryUpstream, reasonBranches, "unprotect_access_level")

	declare("GET /projects/:id/jobs", categoryUpstream, "ListJobsOptions lacks ref", "ref")
	declare("GET /projects/:id/jobs/:job_id/trace", categoryUpstream, "GetTraceFile takes no options, so it cannot send the byte range", "byte_limit", "byte_offset")
	declare("POST /projects/:id/jobs/:job_id/retry", categoryUpstream, "RetryJob takes no options, so it cannot send inputs", "inputs")
	declare("GET /projects/:id/jobs/:job_id/artifacts", categoryUpstream, reasonArtifacts, "download_mode")
	declare("GET /projects/:id/jobs/artifacts/:ref_name/download", categoryUpstream, reasonArtifacts, "download_mode", "search_recent_successful_pipelines")
	declare("GET /projects/:id/jobs/artifacts/:ref_name/raw/*artifact_path", categoryUpstream, reasonArtifacts, "search_recent_successful_pipelines")
	declare("GET /projects/:id/pipelines", categoryUpstream, reasonPipelines, "ids", "iids")
	declare("GET /projects/:id/pipeline_schedules/:pipeline_schedule_id/pipelines", categoryUpstream, reasonSchedules,
		"created_after", "created_before", "scope", "status", "updated_after", "updated_before")
	declare("POST /projects/:id/triggers", categoryUpstream, "AddPipelineTriggerOptions lacks expires_at", "expires_at")

	for _, route := range []string{"GET /runners", "GET /runners/all", "GET /projects/:id/runners", "GET /groups/:id/runners"} {
		declare(route, categoryUpstream, reasonRunnerLists, "version_prefix")
	}
	declare("GET /groups/:id/runners", categoryUpstream, reasonRunnerLists, "paused")
	declare("GET /runners/:id", categoryUpstream, "GetRunnerDetails takes no options, so it cannot send include_projects", "include_projects")
	declare("GET /runners/:id/jobs", categoryUpstream, "ListRunnerJobsOptions lacks system_id", "system_id")
	declare("POST /runners/verify", categoryUpstream, "VerifyRegisteredRunnerOptions lacks system_id", "system_id")

	declare("GET /projects/:id/repository/commits", categoryUpstream, reasonCommits, "follow", "order")
	declare("GET /projects/:id/repository/commits/:sha/merge_requests", categoryUpstream,
		"ListMergeRequestsByCommit takes no options, so it cannot send state", "state")
	declare("POST /projects/:id/repository/commits", categoryUpstream, "CreateCommitOptions lacks allow_empty", "allow_empty")
	declare("POST /projects/:id/repository/commits/:sha/revert", categoryUpstream, "RevertCommitOptions lacks dry_run", "dry_run")
	declare("GET /projects/:id/repository/contributors", categoryUpstream, "ListContributorsOptions lacks ref", "ref")
	declare("GET /projects/:id/repository/changelog", categoryUpstream, reasonChangelog, "config_file_ref")
	declare("POST /projects/:id/repository/changelog", categoryUpstream, reasonChangelog, "config_file_ref")

	declare("GET /projects/:id/releases", categoryUpstream, reasonReleaseList, "updated_after", "updated_before")
	declare("GET /projects/:id/releases/:tag_name", categoryUpstream,
		"GetRelease takes no options, so it cannot send include_html_description, and the redirect release.get_latest "+
			"follows to the route carries none either", "include_html_description")
	declare("POST /projects/:id/releases", categoryUpstream, "CreateReleaseOptions lacks legacy_catalog_publish", "legacy_catalog_publish")
	declare("POST /projects/:id/releases", categoryUpstream, reasonMilestones, "milestone_ids")
	declare("PUT /projects/:id/releases/:tag_name", categoryUpstream, reasonMilestones, "milestone_ids")
	return declared
}
