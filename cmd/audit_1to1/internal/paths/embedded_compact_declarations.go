// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import "slices"

// The compact rows other objects embed. A group detail lists the group's
// projects, and an approval rule its approver groups, each with the whole
// entity GitLab renders for the object on its own route: Entities::Project for
// a project, Entities::Group for a group. The row this server publishes keeps
// what names the object and tells it apart from its siblings, which is what a
// caller reads the parent for, and leaves the rest of the entity to the action
// that returns the object whole. That is the decision [categoryCompactRow]
// records for a top-level row, taken here for the property the row sits under,
// one key at a time, so a key GitLab adds to the entity is a finding rather
// than a decision a splat already took. The reason of each row names the
// detail action, and says so where the parent's formatter also names it as a
// next step with the ID of an object it embeds.

// embeddedCompactProperty is one property of a package's answers that holds a
// compact row of an entity another action returns whole.
type embeddedCompactProperty struct {
	// Package is the package's directory below [toolsDir].
	Package string
	// Type is the row's output type, which every declaration names.
	Type string
	// Entity is the entity GitLab renders the embedded object with.
	Entity string
	// Under is the property the row sits under.
	Under string
	// Detail is the canonical ID of the action that returns the object whole,
	// which the reason names.
	Detail string
	// Reason says where GitLab embeds the object and what the row keeps.
	Reason string
	// Fields are the keys the row leaves out. Empty takes the keys of the
	// top-level compact row of the same type, for a row that is the same type
	// on both routes and so leaves out the same keys.
	Fields []string
}

// The reasons of the embedded compact rows.
const (
	reasonGroupDetailProjects = "lib/api/entities/group_detail.rb exposes projects and shared_projects only when the presenter " +
		"is given with_projects, which GET /groups/:id passes by default and group.get leaves on, rendering each with " +
		"Entities::Project.prepare_relation, the whole project. group.get publishes each as the ProjectItem row " +
		"group.projects returns, which keeps the names and paths, the web and clone URLs, visibility, default branch, " +
		"topics, the star and fork counts, the archived flag and the created and last-activity instants, and leaves the " +
		"rest of the project to project.get, which the group card names as a next step with the ID of a project it embeds."
	reasonApprovalRuleGroups = "ee/lib/api/entities/approval_rule.rb exposes an approval rule's groups using " +
		"::API::Entities::Group, the whole group, and the project rule (ProjectApprovalRule) and the merge request rule " +
		"(MergeRequestApprovalRule) both extend it. The rule's row of each group keeps what names it (its ID, names, paths, " +
		"visibility, avatar and web URL), which is what says who may approve, and leaves the rest of the group to " +
		"group.get, which the rule's Markdown names as a next step with the ID of a group the rule embeds."
)

// embeddedCompactProperties are the embedded rows the nested comparison
// reads, by package.
var embeddedCompactProperties = []embeddedCompactProperty{ //nolint:gochecknoglobals // the adjudication table
	{Package: "groups", Type: "ProjectItem", Entity: projectEntity, Under: "projects", Detail: "project.get", Reason: reasonGroupDetailProjects},
	{Package: "groups", Type: "ProjectItem", Entity: projectEntity, Under: "shared_projects", Detail: "project.get", Reason: reasonGroupDetailProjects},
	{
		Package: "mrapprovals", Type: "GroupOutput", Entity: groupEntity, Under: "groups", Detail: "group.get",
		Reason: reasonApprovalRuleGroups,
		Fields: approvalGroupKeys("description", "parent_id", "request_access_enabled", "lfs_enabled"),
	},
	{
		Package: "projects", Type: "ApprovalGroupOutput", Entity: groupEntity, Under: "groups", Detail: "group.get",
		Reason: reasonApprovalRuleGroups,
		Fields: approvalGroupKeys(),
	},
	{
		Package: "runners", Type: "RunnerDetailsProjectOutput", Entity: basicProjectDetailsEntity, Under: "projects", Detail: "project.get",
		Reason: reasonRunnerProjects,
		Fields: []string{
			"avatar_url", "created_at", "custom_attributes", "default_branch", "description", "forks_count", "http_url_to_repo",
			"last_activity_at", "license", "license_url", "namespace", "readme_url", "repository_storage", "ssh_url_to_repo",
			"star_count", "tag_list", "topics", "visibility", "web_url",
		},
	},
	{
		Package: "projects", Type: "ForkParentOutput", Entity: basicProjectDetailsEntity, Under: "forked_from_project", Detail: "project.get",
		Reason: reasonForkParent,
		Fields: []string{
			"avatar_url", "created_at", "custom_attributes", "default_branch", "description", "forks_count", "last_activity_at",
			"license", "license_url", "namespace", "readme_url", "ssh_url_to_repo", "star_count", "tag_list", "topics", "visibility",
		},
	},
	{
		Package: "boards", Type: "ProjectOutput", Entity: basicProjectDetailsEntity, Under: "project", Detail: "project.get",
		Reason: reasonBoardProject,
		Fields: []string{"custom_attributes", "description", "license", "license_url", "namespace", "repository_storage", "visibility"},
	},
	{
		Package: "jobs", Type: "ProjectObject", Entity: "API::Entities::ProjectIdentity", Under: "project", Detail: "project.get",
		Reason: reasonRunnerJobProject,
		Fields: []string{"created_at", "description", "id", "name", "name_with_namespace", "path", "path_with_namespace"},
	},
	{
		Package: "jobs", Type: "CommitObject", Entity: commitEntity, Under: "commit", Detail: "repository.commit_get",
		Reason: reasonJobCommit,
		Fields: []string{
			"authored_date", "committed_date", "committer_email", "committer_name", "extended_trailers", "parent_ids", "trailers", "web_url",
		},
	},
	{
		Package: "jobs", Type: "PipelineObject", Entity: pipelineBasicEntity, Under: "pipeline", Detail: "pipeline.get",
		Reason: reasonJobPipeline,
		Fields: []string{"created_at", "iid", "source", "updated_at", "web_url"},
	},
	{
		Package: "jobs", Type: "PipelineInfoObject", Entity: pipelineBasicEntity, Under: "pipeline", Detail: "pipeline.get",
		Reason: reasonBridgePipelines, Fields: []string{"iid", "source"},
	},
	{
		Package: "jobs", Type: "PipelineInfoObject", Entity: pipelineBasicEntity, Under: "downstream_pipeline", Detail: "pipeline.get",
		Reason: reasonBridgePipelines, Fields: []string{"iid", "source"},
	},
	{
		Package: "jobs", Type: "RunnerObject", Entity: "API::Entities::Ci::Runner", Under: "runner", Detail: "runner.get",
		Reason: reasonJobRunner, Fields: []string{"created_at", "created_by", "job_execution_status"},
	},
	{
		Package: "jobs", Type: "RunnerManagerObject", Entity: "API::Entities::Ci::RunnerManager", Under: "runner_manager",
		Detail: "runner.list_managers", Reason: reasonJobRunnerManager, Fields: []string{"job_execution_status"},
	},
	{
		Package: "deployments", Type: "DeployableOutput", Entity: "API::Entities::Ci::Job", Under: "deployable", Detail: "job.get",
		Reason: reasonDeployable,
		Fields: []string{
			"allow_failure", "archived", "artifacts", "artifacts_expire_at", "artifacts_file", "duration", "erased_at",
			"failure_reason", "queued_duration", "runner_manager", "tag_list", "web_url",
		},
	},
	{
		Package: "deployments", Type: "EnvironmentOutput", Entity: "API::Entities::EnvironmentBasic", Under: "environment",
		Detail: "environment.get", Reason: reasonDeploymentEnvironment, Fields: []string{"created_at", "slug", "updated_at"},
	},
	{
		Package: "environments", Type: "DeploymentOutput", Entity: "API::Entities::Deployment", Under: "last_deployment",
		Detail: "environment.deployment_get", Reason: reasonLastDeployment, Fields: []string{"environment", "updated_at"},
	},
	{
		Package: "pipelineschedules", Type: "LastPipelineOutput", Entity: pipelineBasicEntity, Under: "last_pipeline", Detail: "pipeline.get",
		Reason: reasonScheduleLastPipeline, Fields: []string{"created_at", "iid", "project_id", "source", "updated_at", "web_url"},
	},
	{
		Package: "externalstatuschecks", Type: "ProtectedBranchOutput", Entity: protectedBranchEntity, Under: "protected_branches",
		Detail: "branch.get_protected", Reason: reasonStatusCheckBranches,
		Fields: []string{"allow_force_push", "inherited", "merge_access_levels", "push_access_levels", "unprotect_access_levels"},
	},
	{
		Package: "projects", Type: "ProtectedBranchRefOutput", Entity: protectedBranchEntity, Under: "protected_branches",
		Detail: "branch.get_protected", Reason: reasonApprovalRuleBranches,
		Fields: []string{
			"allow_force_push", "code_owner_approval_required", "inherited", "merge_access_levels", "push_access_levels", "unprotect_access_levels",
		},
	},
	{
		Package: "snippetstoragemoves", Type: "SnippetOutput", Entity: "API::Entities::BasicSnippet", Under: "snippet", Detail: "snippet.get",
		Reason: reasonStorageMoveSnippet, Fields: []string{"author"},
	},
	{
		Package: "resourceevents", Type: "LabelEventLabelOutput", Entity: labelBasicEntity, Under: "label", Detail: "project.label_get",
		Reason: reasonLabelRow, Fields: []string{"archived", "description_html"},
	},
	{
		Package: "boards", Type: "LabelOutput", Entity: labelBasicEntity, Under: "label", Detail: "project.label_get",
		Reason: reasonLabelRow, Fields: []string{"description_html"},
	},
	{
		Package: "boards", Type: "LabelDetailsOutput", Entity: labelBasicEntity, Under: "labels", Detail: "project.label_get",
		Reason: reasonLabelRow, Fields: []string{"archived", "description_html", "text_color"},
	},
	{
		Package: "groupboards", Type: "LabelOutput", Entity: labelBasicEntity, Under: "label", Detail: "group.group_label_get",
		Reason: reasonGroupLabelRow, Fields: []string{"description_html"},
	},
	{
		Package: "groupboards", Type: "LabelDetailsOutput", Entity: labelBasicEntity, Under: "labels", Detail: "group.group_label_get",
		Reason: reasonGroupLabelRow, Fields: []string{"archived", "description_html", "text_color"},
	},
	{
		Package: "boards", Type: "MilestoneOutput", Entity: milestoneEntity, Under: "milestone", Detail: "project.milestone_get",
		Reason: reasonMilestoneRow, Fields: []string{"expired", "group_id"},
	},
	{
		Package: "groupboards", Type: "MilestoneOutput", Entity: milestoneEntity, Under: "milestone", Detail: "group.group_milestone_get",
		Reason: reasonGroupMilestoneRow, Fields: []string{"expired", "project_id"},
	},
	{
		Package: "releases", Type: "toolutil.MilestoneOutput", Entity: "API::Entities::MilestoneWithStats", Under: "milestones",
		Detail: "project.milestone_get", Reason: reasonReleaseMilestones, Fields: []string{"expired", "group_id"},
	},
	{
		Package: "groupreleases", Type: "toolutil.MilestoneOutput", Entity: "API::Entities::MilestoneWithStats", Under: "milestones",
		Detail: "project.milestone_get", Reason: reasonReleaseMilestones, Fields: []string{"expired", "group_id"},
	},
	{
		Package: "releases", Type: "toolutil.CommitOutput", Entity: commitEntity, Under: "commit", Detail: "repository.commit_get",
		Reason: reasonReleaseCommit, Fields: []string{"extended_trailers", "trailers", "web_url"},
	},
	{
		Package: "groupreleases", Type: "CommitOutput", Entity: commitEntity, Under: "commit", Detail: "repository.commit_get",
		Reason: reasonReleaseCommit, Fields: []string{"extended_trailers", "trailers"},
	},
	{
		Package: "tags", Type: "CommitOutput", Entity: commitEntity, Under: "commit", Detail: "repository.commit_get",
		Reason: reasonTagCommit, Fields: []string{"extended_trailers", "trailers", "web_url"},
	},
	{
		Package: "events", Type: "NoteOutput", Entity: noteEntity, Under: "note", Detail: "issue.note_get",
		Reason: reasonEventNote, Fields: []string{"commands_changes", "imported", "imported_from", "suggestions"},
	},
	{
		Package: "users", Type: "events.NoteOutput", Entity: noteEntity, Under: "note", Detail: "issue.note_get",
		Reason: reasonEventNote, Fields: []string{"commands_changes", "imported", "imported_from", "suggestions"},
	},
	{
		Package: "events", Type: "ProjectEventNoteOutput", Entity: noteEntity, Under: "note", Detail: "issue.note_get",
		Reason: reasonEventNote,
		Fields: []string{
			"commands_changes", "commit_id", "confidential", "imported", "imported_from", "position", "project_id", "resolvable",
			"resolved", "resolved_at", "resolved_by", "suggestions", "type", "updated_at",
		},
	},
	{
		Package: "mergerequests", Type: "BlockingMergeRequestOutput", Entity: mrBasicEntity, Under: "blocking_merge_request",
		Detail: "merge_request.get", Reason: reasonBlockingForkKeys, Fields: []string{"allow_collaboration", "allow_maintainer_to_push"},
	},
	{
		Package: "mergerequests", Type: "BlockingMergeRequestOutput", Entity: mrBasicEntity, Under: "blocked_merge_request",
		Detail: "merge_request.get", Reason: reasonBlockingForkKeys, Fields: []string{"allow_collaboration", "allow_maintainer_to_push"},
	},
}

// The entities the nested compact rows are rendered with that no other
// declaration here spells.
const (
	commitEntity          = "API::Entities::Commit"
	pipelineBasicEntity   = "API::Entities::Ci::PipelineBasic"
	protectedBranchEntity = "API::Entities::ProtectedBranch"
	labelBasicEntity      = "API::Entities::LabelBasic"
)

// The reasons of the nested compact rows. Each names the file that embeds the
// object, the entity it embeds it with and the action that returns it whole.
const (
	reasonRunnerProjects = "lib/api/entities/ci/runner_details.rb exposes a runner's projects with " +
		"Entities::BasicProjectDetails. runner.get publishes each as a row of the IDs, names and paths that say which " +
		"project the runner serves, and leaves the rest of the project to project.get."
	reasonForkParent = "lib/api/entities/project.rb exposes forked_from_project with Entities::BasicProjectDetails. The " +
		"project row keeps the parent's IDs, names, paths, URLs and storage, which say where the fork came from, and " +
		"leaves the rest of the parent to project.get."
	reasonBoardProject = "lib/api/entities/board.rb exposes a board's project with ::API::Entities::BasicProjectDetails. " +
		"The board row keeps the project's IDs, names, paths, URLs, branch, topics and counts, and leaves the rest of the " +
		"project to project.get."
	reasonRunnerJobProject = "lib/api/entities/ci/job_basic_with_project.rb, which GET /runners/:id/jobs presents, exposes " +
		"a job's project with ::API::Entities::ProjectIdentity, while every other job route sends the one-key block " +
		"lib/api/entities/ci/job_basic.rb renders. The job object publishes that block's key and leaves the project's " +
		"identity to project.get, which returns it whole."
	reasonJobCommit = "lib/api/entities/ci/job_basic.rb exposes a job's commit with ::API::Entities::Commit. The job " +
		"keeps the commit's IDs, title, message, author and creation instant, which say what the job ran on, and leaves " +
		"the rest of the commit to repository.commit_get."
	reasonJobPipeline = "lib/api/entities/ci/job_basic.rb exposes a job's pipeline with ::API::Entities::Ci::PipelineBasic. " +
		"The job keeps the pipeline's ID, project, ref, SHA and status, and leaves the rest of the pipeline to pipeline.get."
	reasonBridgePipelines = "lib/api/entities/ci/job_basic.rb exposes a trigger job's pipeline, and " +
		"lib/api/entities/ci/bridge.rb its downstream_pipeline, with ::API::Entities::Ci::PipelineBasic. The trigger " +
		"job keeps each pipeline's ID, project, status, ref, SHA, web URL and instants, and leaves its iid and source " +
		"to pipeline.get."
	reasonJobRunner = "lib/api/entities/ci/job.rb exposes a job's runner with ::API::Entities::Ci::Runner. The job keeps " +
		"what identifies the runner and says whether it can run (ID, description, address, type, name, flags and status), " +
		"and leaves its creation and current job state to runner.get."
	reasonJobRunnerManager = "lib/api/entities/ci/job.rb exposes a build's runner_manager with " +
		"::API::Entities::Ci::RunnerManager. The job keeps the manager's ID, system ID, version, platform, instants, " +
		"address and status, and leaves its current job state to runner.list_managers."
	reasonDeployable = "lib/api/entities/deployment.rb exposes a deployment's deployable with Entities::Ci::Job. The " +
		"deployment keeps the job's ID, status, stage, name, ref, coverage, instants and the objects it ran for, and " +
		"leaves the rest of the job to job.get."
	reasonDeploymentEnvironment = "lib/api/entities/deployment.rb exposes a deployment's environment with " +
		"Entities::EnvironmentBasic. The deployment keeps the environment's ID, name and external URL, and leaves the " +
		"rest of it to environment.get."
	reasonLastDeployment = "lib/api/entities/environment.rb exposes last_deployment with Entities::Deployment. The " +
		"environment keeps the deployment's IDs, ref, SHA, status, creation instant, user and job, and leaves the " +
		"environment it repeats and its update instant to environment.deployment_get."
	reasonScheduleLastPipeline = "lib/api/entities/ci/pipeline_schedule_details.rb exposes last_pipeline with " +
		"::API::Entities::Ci::PipelineBasic. The schedule keeps the pipeline's ID, SHA, ref and status, which say how " +
		"its last run went, and leaves the rest of the pipeline to pipeline.get."
	reasonStatusCheckBranches = "ee/lib/api/entities/external_status_check.rb exposes protected_branches with " +
		"::API::Entities::ProtectedBranch. The status check keeps each branch's ID, name and code owner flag, which say " +
		"what the check applies to, and leaves the access levels and flags to branch.get_protected."
	reasonApprovalRuleBranches = "ee/lib/api/entities/project_approval_rule.rb exposes protected_branches with " +
		"::API::Entities::ProtectedBranch. The rule keeps each branch's ID and name, which say what the rule applies " +
		"to, and leaves the access levels and flags to branch.get_protected."
	reasonStorageMoveSnippet = "lib/api/entities/snippet_repository_storage_move.rb exposes the snippet with " +
		"::API::Entities::BasicSnippet. The move keeps the snippet's IDs, title, description, visibility, instants and " +
		"URLs, and leaves its author to snippet.get."
	reasonLabelRow = "lib/api/entities/list.rb, ee/lib/ee/api/entities/board.rb and lib/api/entities/resource_label_event.rb " +
		"expose a label with ::API::Entities::LabelBasic. The row keeps the label's ID, name and colors where it has them, " +
		"and leaves the rest of the label to project.label_get."
	reasonGroupLabelRow = "lib/api/entities/list.rb and ee/lib/ee/api/entities/board.rb expose a group board's label with " +
		"::API::Entities::LabelBasic. The row keeps the label's ID, name and color, and leaves the rest of the label to " +
		"group.group_label_get."
	reasonMilestoneRow = "ee/lib/ee/api/entities/list.rb exposes a list's milestone with ::API::Entities::Milestone. " +
		"The list keeps the milestone's IDs, project, title, description, state, dates and URL, and leaves the rest to " +
		"project.milestone_get."
	reasonGroupMilestoneRow = "ee/lib/ee/api/entities/list.rb exposes a group board list's milestone with " +
		"::API::Entities::Milestone. The list keeps the milestone's IDs, group, title, description, state, dates and URL, " +
		"and leaves the rest to group.group_milestone_get."
	reasonReleaseMilestones = "lib/api/entities/release.rb exposes a release's milestones with " +
		"Entities::MilestoneWithStats. The release keeps each milestone's IDs, project, title, description, state, dates, " +
		"URL and issue stats, and leaves the rest to project.milestone_get."
	reasonReleaseCommit = "lib/api/entities/release.rb exposes a release's commit with Entities::Commit. The release " +
		"keeps the commit it points at, and leaves its trailers and the rest of it to repository.commit_get."
	reasonTagCommit = "lib/api/entities/tag.rb exposes a tag's commit with ::API::Entities::Commit. The tag keeps the " +
		"commit's IDs, title, message, author, committer, instants and parents, and leaves its trailers and URL to " +
		"repository.commit_get."
	reasonEventNote = "lib/api/entities/event.rb exposes a note event's note with Entities::Note. The event keeps the " +
		"note's ID, body, author, instants and what it is attached to, which say what the event was, and leaves the rest " +
		"of the note to issue.note_get, mr_review.note_get or snippet.note_get, by the noteable it names."
	reasonBlockingForkKeys = "lib/api/entities/merge_request_basic.rb sends allow_collaboration and its deprecated alias " +
		"allow_maintainer_to_push only for a merge request from a fork. The dependency rows keep everything that says " +
		"whether one merge request blocks another, and leave the fork's collaboration setting to merge_request.get."
)

// approvalGroupKeys lists the keys of Entities::Group an approver group row
// leaves out, less the ones a row publishes on top of the identity both rows
// keep.
func approvalGroupKeys(published ...string) []string {
	keys := []string{
		"allow_personal_snippets", "archived", "auto_devops_enabled", "auto_duo_code_review_enabled",
		"built_in_project_templates_enabled", "created_at", "crm_enabled", "custom_attributes", "default_branch",
		"default_branch_protection", "default_branch_protection_defaults", "description",
		"duo_code_review_decisions_enabled", "duo_code_review_default_level", "duo_code_review_level_allowed",
		"duo_code_suggestions_enabled", "duo_core_features_enabled", "duo_features_enabled",
		"duo_namespace_access_rules", "emails_disabled", "emails_enabled", "file_template_project_id", "ldap_access",
		"ldap_cn", "ldap_group_links", "lfs_enabled", "lock_built_in_project_templates_enabled",
		"lock_duo_code_suggestions_enabled", "lock_duo_features_enabled", "lock_math_rendering_limits_enabled",
		"lock_resource_access_token_notify_inherited", "marked_for_deletion_on", "math_rendering_limits_enabled",
		"max_artifacts_size", "mentions_disabled", "organization_id", "parent_id", "project_creation_level",
		"repository_storage", "request_access_enabled", "require_two_factor_authentication",
		"resource_access_token_notify_inherited", "root_storage_statistics", "saml_group_links",
		"share_with_group_lock", "shared_runners_setting", "show_diff_preview_in_email", "statistics",
		"subgroup_creation_level", "two_factor_grace_period", "web_based_commit_signing_enabled", "wiki_access_level",
	}
	return slices.DeleteFunc(keys, func(key string) bool { return slices.Contains(published, key) })
}

// declaredEmbeddedCompactRows expands [embeddedCompactProperties] into one
// compact-row declaration per key and property, each naming the row's type and
// the property, with the reason followed by every key the row leaves out.
func declaredEmbeddedCompactRows() []sentDeclaration {
	var declarations []sentDeclaration
	for _, property := range embeddedCompactProperties {
		pkg := toolsDir + "/" + property.Package
		fields := property.Fields
		if len(fields) == 0 {
			fields = topLevelCompactKeys(pkg, property.Type)
		}
		for _, declaration := range compactRow(pkg, property.Type, property.Entity, property.Reason, fields...) {
			declaration.Under = property.Under
			declarations = append(declarations, declaration)
		}
	}
	return declarations
}

// topLevelCompactKeys reads the keys the top-level compact row of a type
// leaves out, in the order [declaredCompactRows] writes them.
func topLevelCompactKeys(pkg, typ string) []string {
	var keys []string
	for _, declaration := range declaredCompactRows() {
		if declaration.Package == pkg && declaration.Type == typ && declaration.Under == "" {
			keys = append(keys, declaration.Field)
		}
	}
	return keys
}
