// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mergerequests

import (
	"context"
	"fmt"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical catalog IDs this package owns, aggregated into the
// gitlab_merge_request catalog group. Every ID that both the related-action
// metadata below and a result hint in markdown.go name is declared here or in
// the block beneath, so the two cannot say different things about the same
// action. They did: markdown.go kept a block of its own spelling the diff
// action "mr_review.changes_get", which is right, while the related list here
// spelled it "merge_request.changes_get", which no surface registers. Both
// named "commit.get", which is not a dead spelling of anything but an
// invention: there is no commit domain at all.
const (
	actionMRGet             = "merge_request.get"
	actionMRList            = "merge_request.list"
	actionMRCreate          = "merge_request.create"
	actionMRMerge           = "merge_request.merge"
	actionMRUpdate          = "merge_request.update"
	actionMRApprove         = "merge_request.approve"
	actionMRCommits         = "merge_request.commits"
	actionMRPipelines       = "merge_request.pipelines"
	actionMRRelatedIssues   = "merge_request.related_issues"
	actionMRDependencies    = "merge_request.dependencies_list"
	actionMRBlockees        = "merge_request.blockees_list"
	actionMRDependencyGet   = "merge_request.dependency_get"
	actionMRDependencyDel   = "merge_request.dependency_delete"
	actionMRParticipants    = "merge_request.participants"
	actionMRTimeStats       = "merge_request.time_stats"
	actionMRTimeEstimateSet = "merge_request.time_estimate_set"
	actionMRSpentTimeAdd    = "merge_request.spent_time_add"
)

// Canonical catalog IDs owned by other packages that this package's metadata
// and result hints send a model on to. The diff and review-thread actions sit
// in the gitlab_mr_review group rather than gitlab_merge_request, and a single
// commit is read through the repository domain, not a commit domain: there is
// no such domain, which is what "commit.get" was.
const (
	actionApprovalState  = "merge_request.approval_state"
	actionChangesGet     = "mr_review.changes_get"
	actionDiscussionList = "mr_review.discussion_list"
	actionNoteCreate     = "mr_review.note_create"
	actionIssueGet       = "issue.get"
	actionCommitGet      = "repository.commit_get"
	pipelineGetAction    = "pipeline.get"
	pipelineWaitAction   = "pipeline.wait"
	actionJobList        = "job.list"
	actionTodoMarkDone   = "user.todo_mark_done"
)

// ActionSpecs returns canonical specs for merge request actions exposed
// as MCP tools. The full MR lifecycle (create, read, update, merge,
// approve, delete, rebase, subscribe, time tracking, dependencies) is
// projected into the dynamic, meta, individual, and audit surfaces by
// the action catalog (ADR-0004).
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_mr_create — open a new merge request from source into target branch.
		toolutil.NewCreateActionSpec("create",
			toolutil.RouteAction(client, Create),
			toolutil.ActionSpecOptions{
				Aliases: []string{"create merge request", "open mr", "new merge request", "raise pull request"}, Tags: []string{"merge-request", "branch"},
				Usage:          "Use to open a merge request from a source branch into the target branch in a project.",
				RelatedActions: []string{actionMRGet, actionMRList, "branch.create", "project.get"},
				ParameterGuidance: map[string]toolutil.ParameterGuidance{
					"source_branch": {
						SemanticRole:     "source_branch",
						ValueSource:      "Branch named after 'from'.",
						CommonConfusions: []string{"Do not use ref, tag_name, target_branch, or value for the source branch."},
						ExampleBinding:   "from feature/eval into main => source_branch=feature/eval.",
					},
					"target_branch": {
						SemanticRole:     "target_branch",
						ValueSource:      "Branch named after 'into' or the merge target.",
						CommonConfusions: []string{"Do not use source_branch, ref, tag_name, or to for the target branch."},
						ExampleBinding:   "from feature/eval into main => target_branch=main.",
					},
				},
				OpenWorld:    true,
				OwnerPackage: "mergerequests",
				IndividualTool: toolutil.IndividualToolSpec{
					Name:        "gitlab_mr_create",
					Title:       toolutil.TitleFromName("gitlab_mr_create"),
					Description: "Open a new merge request from a source branch into a target branch. Returns: the created MR with IID, state, source/target branches, merge status, assignees, reviewers, labels, and web URL. See also: gitlab_mr_get, gitlab_mr_list, gitlab_mr_merge.",
				},
			}),
		// gitlab_mr_get — fetch a single MR (returns a structured not-found result on 404).
		mergeRequestReadSpec("get", mergeRequestGetRoute(client), "gitlab_mr_get").
			WithEmbeddedResource("gitlab://project/{project_id}/mr/{merge_request_iid}"),
		// gitlab_mr_list — list project MRs.
		mergeRequestReadSpec("list", toolutil.RouteAction(client, List), "gitlab_mr_list"),
		// gitlab_mr_list_global: list MRs across projects, the caller's own
		// unless scope names another (GitLab's default is created_by_me).
		mergeRequestReadSpec("list_global", toolutil.RouteAction(client, ListGlobal), "gitlab_mr_list_global"),
		// gitlab_mr_list_group — list MRs across a group and its projects.
		mergeRequestReadSpec("list_group", toolutil.RouteAction(client, ListGroup), "gitlab_mr_list_group"),
		// gitlab_mr_update — update MR fields.
		mergeRequestUpdateSpec("update", toolutil.RouteAction(client, Update), "gitlab_mr_update"),
		// gitlab_mr_merge — merge an MR now or schedule merge-when-pipeline-succeeds.
		mergeRequestDeleteSpec("merge", toolutil.DestructiveAction(client, Merge), "gitlab_mr_merge"),
		// gitlab_mr_approve — add the caller's approval to the MR.
		mergeRequestUpdateSpec("approve", toolutil.RouteAction(client, Approve), "gitlab_mr_approve"),
		// gitlab_mr_unapprove — remove the caller's approval (destructive, idempotent).
		mergeRequestDeleteSpec("unapprove", toolutil.RouteAction(client, Unapprove), "gitlab_mr_unapprove"),
		// gitlab_mr_commits — list commits on the MR.
		mergeRequestReadSpec("commits", toolutil.RouteAction(client, Commits), "gitlab_mr_commits"),
		// gitlab_mr_pipelines — list pipelines attached to the MR.
		mergeRequestReadSpec("pipelines", toolutil.RouteAction(client, Pipelines), "gitlab_mr_pipelines"),
		// gitlab_mr_delete — delete an MR (destructive).
		mergeRequestDeleteSpec("delete", toolutil.RouteAction(client, DeleteOutput), "gitlab_mr_delete"),
		// gitlab_mr_rebase — rebase the MR's source branch.
		mergeRequestUpdateSpec("rebase", toolutil.RouteAction(client, Rebase), "gitlab_mr_rebase"),
		// gitlab_mr_participants — list MR participants.
		mergeRequestReadSpec("participants", toolutil.RouteAction(client, Participants), "gitlab_mr_participants"),
		// gitlab_mr_reviewers — list MR reviewers.
		mergeRequestReadSpec("reviewers", toolutil.RouteAction(client, Reviewers), "gitlab_mr_reviewers"),
		// gitlab_mr_rerequest_review: ask a reviewer for a new review.
		mergeRequestConfirmedAdditiveSpec("rerequest_review", toolutil.RouteAction(client, ReRequestReviewOutput), "gitlab_mr_rerequest_review"),
		// gitlab_mr_create_pipeline — trigger a new pipeline for the MR.
		mergeRequestCreateSpec("create_pipeline", toolutil.RouteAction(client, CreatePipeline), "gitlab_mr_create_pipeline"),
		// gitlab_mr_issues_closed — list issues closed by the MR.
		mergeRequestReadSpec("issues_closed", toolutil.RouteAction(client, IssuesClosed), "gitlab_mr_issues_closed"),
		// gitlab_mr_cancel_auto_merge — cancel merge-when-pipeline-succeeds.
		mergeRequestUpdateSpec("cancel_auto_merge", toolutil.RouteAction(client, CancelAutoMerge), "gitlab_mr_cancel_auto_merge"),
		// gitlab_mr_subscribe — subscribe the caller to MR notifications.
		mergeRequestUpdateSpec("subscribe", toolutil.RouteAction(client, Subscribe), "gitlab_mr_subscribe"),
		// gitlab_mr_unsubscribe — remove the caller's subscription.
		mergeRequestUpdateSpec("unsubscribe", toolutil.RouteAction(client, Unsubscribe), "gitlab_mr_unsubscribe"),
		// gitlab_mr_set_time_estimate — set the MR's time estimate.
		mergeRequestUpdateSpec("time_estimate_set", toolutil.RouteAction(client, SetTimeEstimate), "gitlab_mr_set_time_estimate"),
		// gitlab_mr_reset_time_estimate — clear the MR's time estimate.
		mergeRequestUpdateSpec("time_estimate_reset", toolutil.RouteAction(client, ResetTimeEstimate), "gitlab_mr_reset_time_estimate"),
		// gitlab_mr_add_spent_time — log time spent on the MR.
		// Additive rather than an update: GitLab adds the duration to what is
		// already logged, so two identical calls leave twice the time.
		mergeRequestAdditiveSpec("spent_time_add", toolutil.RouteAction(client, AddSpentTime), "gitlab_mr_add_spent_time"),
		// gitlab_mr_reset_spent_time — clear the MR's spent time.
		mergeRequestUpdateSpec("spent_time_reset", toolutil.RouteAction(client, ResetSpentTime), "gitlab_mr_reset_spent_time"),
		// gitlab_mr_time_stats — read MR time tracking totals.
		mergeRequestReadSpec("time_stats", toolutil.RouteAction(client, GetTimeStats), "gitlab_mr_time_stats"),
		// gitlab_mr_related_issues — list issues that mention or are closed by the MR.
		mergeRequestReadSpec("related_issues", toolutil.RouteAction(client, RelatedIssues), "gitlab_mr_related_issues"),
		// gitlab_mr_create_todo — add a to-do item on the MR for the caller.
		mergeRequestCreateSpec("create_todo", toolutil.RouteAction(client, CreateTodo), "gitlab_mr_create_todo"),
		// gitlab_mr_dependency_create — add a blocking dependency (Premium/Ultimate).
		mergeRequestPremiumSpec(mergeRequestCreateSpec("dependency_create", toolutil.RouteAction(client, CreateDependency), "gitlab_mr_dependency_create")),
		// gitlab_mr_dependency_delete — remove a blocking dependency (Premium/Ultimate, destructive).
		mergeRequestPremiumSpec(mergeRequestDeleteSpec("dependency_delete", toolutil.RouteAction(client, DeleteDependencyOutput), "gitlab_mr_dependency_delete")),
		// gitlab_mr_dependencies_list — list blocking dependencies (Premium/Ultimate).
		mergeRequestPremiumSpec(mergeRequestReadSpec("dependencies_list", toolutil.RouteAction(client, GetDependencies), "gitlab_mr_dependencies_list")),
		// gitlab_mr_create_ci_config: open the merge request that adds a CI/CD
		// configuration to a project. Only an Enterprise Edition instance
		// mounts the route, and it asks no license for it, as for the token
		// exchange.
		mergeRequestEnterpriseBuildSpec(mergeRequestCreateSpec("create_ci_config", toolutil.RouteAction(client, CreateCIConfig), "gitlab_mr_create_ci_config")),
		// gitlab_mr_dependency_get: read one blocking dependency (Premium/Ultimate).
		mergeRequestPremiumSpec(mergeRequestReadSpec("dependency_get", toolutil.RouteAction(client, GetDependency), "gitlab_mr_dependency_get")),
		// gitlab_mr_blockees_list: list the merge requests this one blocks (Premium/Ultimate).
		mergeRequestPremiumSpec(mergeRequestReadSpec("blockees_list", toolutil.RouteAction(client, ListBlockees), "gitlab_mr_blockees_list")),
		// gitlab_mr_legacy_changes: the MR with every changed file, through the deprecated changes route.
		mergeRequestReadSpec("legacy_changes", toolutil.RouteAction(client, LegacyChanges), "gitlab_mr_legacy_changes"),
		// gitlab_mr_merge_ref: merge the source into refs/merge-requests/:iid/merge and read its HEAD.
		mergeRequestReadSpec("merge_ref", toolutil.RouteAction(client, MergeRef), "gitlab_mr_merge_ref"),
		// gitlab_mr_code_review_analytics: a project's open MRs with review metrics (Premium/Ultimate).
		mergeRequestPremiumSpec(mergeRequestReadSpec("code_review_analytics", toolutil.RouteAction(client, CodeReviewAnalytics), "gitlab_mr_code_review_analytics")),
	}
}

// mergeRequestGetRoute wraps the [Get] route so a 404 response is
// converted into a structured [mergeRequestNotFoundOutput] hint rather
// than an error, matching the get-not-found pattern used across the
// project.
func mergeRequestGetRoute(client *gitlabclient.Client) toolutil.ActionRoute {
	return toolutil.RouteAction(client, Get).WrapNotFound(func(params map[string]any) any {
		return mergeRequestNotFoundOutput{Identifier: fmt.Sprintf("!%s in project %s",
			toolutil.ParamText(params["merge_request_iid"]), toolutil.ParamText(params["project_id"]))}
	})
}

// DeleteOutput deletes a merge request and returns the legacy
// [toolutil.DeleteOutput] success shape required by the
// destructive-action contract.
func DeleteOutput(ctx context.Context, client *gitlabclient.Client, input DeleteInput) (toolutil.DeleteOutput, error) {
	if err := Delete(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: "success", Message: fmt.Sprintf("Successfully deleted MR !%d from project %s.", input.MRIID, input.ProjectID)}, nil
}

// DeleteDependencyOutput removes a merge request dependency and
// returns the legacy [toolutil.DeleteOutput] success shape required by
// the destructive-action contract.
func DeleteDependencyOutput(ctx context.Context, client *gitlabclient.Client, input DeleteDependencyInput) (toolutil.DeleteOutput, error) {
	if err := DeleteDependency(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{Status: "success", Message: fmt.Sprintf("Successfully deleted dependency %d from MR !%d in project %s.", input.BlockingMergeRequestID, input.MRIID, input.ProjectID)}, nil
}

// mergeRequestReadSpec builds a read-only [toolutil.ActionSpec] for a
// merge request action using the package's default
// [mergeRequestOptions].
func mergeRequestReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, mergeRequestOptions(name, individualTool))
}

// mergeRequestCreateSpec builds a create-style [toolutil.ActionSpec]
// for a merge request action using the package's default
// [mergeRequestOptions].
func mergeRequestCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, mergeRequestOptions(name, individualTool))
}

// mergeRequestUpdateSpec builds an update-style [toolutil.ActionSpec]
// for a merge request action using the package's default
// [mergeRequestOptions].
func mergeRequestUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, mergeRequestOptions(name, individualTool))
}

// mergeRequestAdditiveSpec is mergeRequestUpdateSpec for an action that
// accumulates rather than sets, so repeating it is not the same as doing it
// once.
func mergeRequestAdditiveSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewAdditiveActionSpec(name, route, mergeRequestOptions(name, individualTool))
}

// mergeRequestConfirmedAdditiveSpec is mergeRequestAdditiveSpec for a write
// that asks for confirmation. rerequest_review takes it: GitLab removes the
// approval the reviewer gave on a merge request not yet merged, which
// unapprove and approval_reset ask confirmation for, and every call notifies
// the reviewer and records a system note again, so it is not idempotent
// either.
func mergeRequestConfirmedAdditiveSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := mergeRequestOptions(name, individualTool)
	options.Destructive = true
	return toolutil.NewAdditiveActionSpec(name, route, options)
}

// mergeRequestDeleteSpec builds a destructive [toolutil.ActionSpec]
// for a merge request action using the package's default
// [mergeRequestOptions].
func mergeRequestDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, mergeRequestOptions(name, individualTool))
}

// mergeRequestPremiumSpec marks a spec as a GitLab Premium/Ultimate action.
// Merge request dependencies require Premium per
// doc/user/project/merge_requests/dependencies.md.
func mergeRequestPremiumSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.Edition = "premium"
	return spec
}

// mergeRequestEnterpriseBuildSpec marks a spec as one GitLab mounts only in its
// Enterprise Edition and asks no license for.
func mergeRequestEnterpriseBuildSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.EnterpriseBuildOnly = true
	return spec
}

// mergeRequestActionMetadata holds the per-action discovery metadata that
// replaces the generic placeholders for every merge request action: an
// action-specific Usage sentence, natural-language Aliases, canonical
// RelatedActions cross-links, and the "Returns: … See also: …" individual-tool
// description required by the 1:1 metadata norm (R-META).
type mergeRequestActionMetadata struct {
	usage       string
	aliases     []string
	related     []string
	description string
}

// mergeRequestActionMetadataTable maps each merge request action name to its
// curated discovery metadata. Keys correspond to the action names passed to
// mergeRequestOptions from ActionSpecs.
func mergeRequestActionMetadataTable() map[string]mergeRequestActionMetadata {
	return map[string]mergeRequestActionMetadata{
		"get": {
			usage:       "Fetch a single merge request by its project-scoped IID, optionally including diverged-commit count, rebase-in-progress state, or HTML-rendered title/description.",
			aliases:     []string{"get merge request", "show mr", "view merge request"},
			related:     []string{actionMRList, actionMRCommits, actionMRUpdate, actionMRMerge},
			description: "Get a single merge request from a project by its IID. Returns: MR metadata, state, source/target branches, merge status, assignees, reviewers, labels, milestone, and web URL. See also: gitlab_mr_list, gitlab_mr_update, gitlab_mr_merge, gitlab_mr_commits.",
		},
		"list": {
			usage:       "List merge requests in one project with rich filtering (state, labels, author/assignee/reviewer, approvals, environment, dates) and offset pagination.",
			aliases:     []string{"list merge requests", "list mrs", "list project merge requests"},
			related:     []string{actionMRGet, actionMRCreate, "merge_request.list_group", "search.merge_requests"},
			description: "List merge requests in one project with filtering and pagination. Returns: matching MRs with state, branches, merge status, assignees, reviewers, labels, and pagination metadata. See also: gitlab_mr_get, gitlab_mr_create, gitlab_mr_list_group.",
		},
		// GET /merge_requests answers with scope=created_by_me when no scope
		// is sent, so the two texts below say what an omitted scope returns
		// and which value lists everything (issue 1172). They used to call
		// the result every merge request the caller can see and offer
		// created_by_me as a narrowing of it.
		"list_global": {
			usage:       "List merge requests across projects. When scope is omitted GitLab answers scope=created_by_me, only the merge requests the caller created. Pass scope=all for every merge request the caller can see, or assigned_to_me or reviews_for_me for the ones assigned to the caller or where it is a reviewer, and narrow with author, reviewer, approval, or label filters.",
			aliases:     []string{"list all merge requests", "list my merge requests", "list merge requests across projects"},
			related:     []string{actionMRList, "merge_request.list_group", "search.merge_requests"},
			description: "List merge requests across projects: only the ones the caller created when scope is omitted, since GitLab defaults to scope=created_by_me, and every merge request the caller can see with scope=all. Returns: the matching MRs with project context, state, branches, and pagination metadata. See also: gitlab_mr_list, gitlab_mr_list_group, gitlab_search_merge_requests.",
		},
		"list_group": {
			usage:       "List merge requests across a group and its subgroups/projects with state, author, reviewer, approval, and label filters plus offset pagination.",
			aliases:     []string{"list group merge requests", "list mrs in group", "list merge requests for group"},
			related:     []string{actionMRList, "merge_request.list_global", "group.get"},
			description: "List merge requests across a group and its projects. Returns: visible MRs with project context, state, branches, and pagination metadata. See also: gitlab_mr_list, gitlab_mr_list_global, gitlab_group_get.",
		},
		"update": {
			usage:       "Update merge request fields (title, description, target branch, assignees, reviewers, labels, milestone) or transition state with state_event=close/reopen.",
			aliases:     []string{"update merge request", "edit mr", "change merge request", "close merge request", "reopen merge request"},
			related:     []string{actionMRGet, actionMRMerge, actionMRApprove, "merge_request.delete"},
			description: "Update an existing merge request's fields or state. Returns: the updated MR with its new field values, state, labels, assignees, and reviewers. See also: gitlab_mr_get, gitlab_mr_merge, gitlab_mr_approve.",
		},
		"approve": {
			usage:       "Add the caller's approval to a merge request. Pass sha to approve only if the MR HEAD still matches (a safety check against new pushes). On GitLab 18.6 or later, pass publish_review=true to publish the caller's pending draft notes first, so the comments arrive with the approval.",
			aliases:     []string{"approve merge request", "approve mr", "add my approval to mr", "sign off on mr", "lgtm this mr"},
			related:     []string{"merge_request.unapprove", actionMRMerge, actionMRGet},
			description: "Approve a merge request on behalf of the caller. Returns: the approval state with the approved-by count, overall approved flag, the approvers with when each approved, and whether the caller has approved and may approve, and on an Enterprise Edition instance also the approvals required and left and the rules left to satisfy. See also: gitlab_mr_unapprove, gitlab_mr_merge, gitlab_mr_get.",
		},
		"unapprove": {
			usage:       "Remove the caller's previously granted approval from a merge request (idempotent. Requires the caller to have approved first).",
			aliases:     []string{"unapprove merge request", "remove approval", "revoke mr approval"},
			related:     []string{actionMRApprove, actionMRGet},
			description: "Remove the caller's approval from a merge request. Returns: the approval state left after the withdrawal, in the shape the approve answers with: the approved-by count and users, the overall approved flag, whether the caller has approved and may approve, and on an Enterprise Edition instance the approvals required and left. See also: gitlab_mr_approve, gitlab_mr_get.",
		},
		"commits": {
			usage:       "List the commits contained in a merge request, ordered and paged by offset.",
			aliases:     []string{"list merge request commits", "list mr commits", "show commits in mr"},
			related:     []string{actionMRGet, actionChangesGet, actionCommitGet},
			description: "List the commits that make up a merge request. Returns: commit SHAs, titles, authors, and timestamps with pagination metadata. See also: gitlab_mr_get, gitlab_commit_get.",
		},
		"delete": {
			usage:       "Permanently delete a merge request (owner-only). To merely stop work, use merge_request.update with state_event=close instead.",
			aliases:     []string{"delete merge request", "remove mr", "destroy merge request"},
			related:     []string{actionMRUpdate, actionMRGet},
			description: "Delete a merge request permanently. Returns: a success confirmation naming the MR and project. See also: gitlab_mr_update, gitlab_mr_get.",
		},
		"rebase": {
			usage:       "Rebase a merge request's source branch onto the latest target branch. Set skip_ci to avoid triggering a pipeline after the rebase.",
			aliases:     []string{"rebase merge request", "rebase mr", "rebase source branch"},
			related:     []string{actionMRGet, actionMRMerge, actionMRCommits},
			description: "Rebase a merge request's source branch onto its target. Returns: whether a rebase is now in progress (poll merge_request.get to track completion). See also: gitlab_mr_get, gitlab_mr_merge.",
		},
		"participants": {
			usage:       "List the users participating in a merge request (author, assignees, reviewers, commenters), one page at a time with page and per_page.",
			aliases:     []string{"list merge request participants", "list mr participants", "who is involved in mr"},
			related:     []string{"merge_request.reviewers", actionMRGet},
			description: "List the participants of a merge request. Returns: participating users with username, name, state, locked flag and public email, with pagination metadata. See also: gitlab_mr_reviewers, gitlab_mr_get.",
		},
		"reviewers": {
			usage:       "List the assigned reviewers of a merge request along with each reviewer's review state, one page at a time with page and per_page.",
			aliases:     []string{"list merge request reviewers", "list mr reviewers", "show reviewers"},
			related:     []string{actionMRParticipants, actionMRUpdate, actionMRApprove, "merge_request.rerequest_review"},
			description: "List the reviewers of a merge request. Returns: reviewer users with username, name, state, locked flag, public email, review state and assignment time, with pagination metadata. See also: gitlab_mr_participants, gitlab_mr_update.",
		},
		"rerequest_review": {
			usage:       "Ask a user who is already a reviewer of a merge request to review it again, the Re-request review of its reviewers list. Send project_id, merge_request_iid and user_id. GitLab sets the reviewer's state back to unreviewed, removes the approval the user gave unless the merge request is merged, notifies the user, adds a review to-do unless one is pending already, and records a system note. Every call does that again, so do not repeat it to retry. Requires confirmation and permission to update the merge request. A numeric project_id is first read into the project's path, which also takes read access to the project, and a path skips that read.",
			aliases:     []string{"re-request review", "request review again", "ask reviewer to review again", "rerequest merge request review"},
			related:     []string{"merge_request.reviewers", actionMRUpdate, actionApprovalState},
			description: "Re-request a review from a user who is already a reviewer of a merge request, which removes the approval the user gave unless the merge request is merged. Requires confirmation. Returns: a success confirmation naming the reviewer and the merge request. See also: gitlab_mr_reviewers, gitlab_mr_update.",
		},
		"issues_closed": {
			usage:       "List issues that will be closed when this merge request is merged (issues referenced via 'Closes #N' in the MR description or commits).",
			aliases:     []string{"list issues closed by mr", "issues closed on merge", "what issues does this mr close"},
			related:     []string{actionMRRelatedIssues, actionMRGet, actionIssueGet},
			description: "List issues that will be closed when the merge request is merged. Returns: issues with state, labels, assignees, and web URL plus pagination metadata. See also: gitlab_mr_related_issues, gitlab_issue_get.",
		},
		"subscribe": {
			usage:       "Subscribe the caller to a merge request to receive notifications about its activity.",
			aliases:     []string{"subscribe to merge request", "watch mr", "follow merge request"},
			related:     []string{"merge_request.unsubscribe", actionMRGet},
			description: "Subscribe the caller to a merge request's notifications. Returns: the MR with the updated subscription state. See also: gitlab_mr_unsubscribe, gitlab_mr_get.",
		},
		"unsubscribe": {
			usage:       "Unsubscribe the caller from a merge request to stop receiving its notifications.",
			aliases:     []string{"unsubscribe from merge request", "unwatch mr", "stop following merge request"},
			related:     []string{"merge_request.subscribe", actionMRGet},
			description: "Unsubscribe the caller from a merge request's notifications. Returns: the MR with the updated subscription state. See also: gitlab_mr_subscribe, gitlab_mr_get.",
		},
		"time_estimate_set": {
			usage:       "Set the time estimate for a merge request using a GitLab duration string such as '3h30m', '1d', or '2w'.",
			aliases:     []string{"set merge request time estimate", "estimate mr time", "set mr estimate"},
			related:     []string{"merge_request.time_estimate_reset", actionMRSpentTimeAdd, actionMRTimeStats},
			description: "Set a merge request's time estimate. Returns: the updated time tracking stats (estimate and spent time, seconds and human-readable). See also: gitlab_mr_reset_time_estimate, gitlab_mr_add_spent_time, gitlab_mr_time_stats.",
		},
		"time_estimate_reset": {
			usage:       "Clear the time estimate previously set on a merge request.",
			aliases:     []string{"reset merge request time estimate", "clear mr estimate", "remove mr time estimate"},
			related:     []string{actionMRTimeEstimateSet, actionMRTimeStats},
			description: "Clear a merge request's time estimate. Returns: the updated time tracking stats. See also: gitlab_mr_set_time_estimate, gitlab_mr_time_stats.",
		},
		"spent_time_add": {
			usage:       "Log spent time on a merge request with a GitLab duration string. Use a leading '-' (e.g. '-1h') to subtract previously logged time.",
			aliases:     []string{"add merge request spent time", "log time on mr", "record mr time"},
			related:     []string{"merge_request.spent_time_reset", actionMRTimeEstimateSet, actionMRTimeStats},
			description: "Add spent time to a merge request. Returns: the updated time tracking stats (estimate and spent time, seconds and human-readable). See also: gitlab_mr_reset_spent_time, gitlab_mr_set_time_estimate, gitlab_mr_time_stats.",
		},
		"spent_time_reset": {
			usage:       "Reset the total spent time logged on a merge request back to zero.",
			aliases:     []string{"reset merge request spent time", "clear mr spent time", "zero mr time spent"},
			related:     []string{actionMRSpentTimeAdd, actionMRTimeStats},
			description: "Reset a merge request's spent time. Returns: the updated time tracking stats. See also: gitlab_mr_add_spent_time, gitlab_mr_time_stats.",
		},
		"time_stats": {
			usage:       "Read the time tracking totals (estimate and total spent time) for a merge request.",
			aliases:     []string{"get merge request time stats", "show mr time tracking", "mr time totals"},
			related:     []string{actionMRTimeEstimateSet, actionMRSpentTimeAdd},
			description: "Read a merge request's time tracking totals. Returns: estimate and spent time in seconds and human-readable form. See also: gitlab_mr_set_time_estimate, gitlab_mr_add_spent_time.",
		},
		"related_issues": {
			usage:       "List issues referenced by a merge request in its description, commits, or notes (a superset of issues_closed).",
			aliases:     []string{"list merge request related issues", "issues related to mr", "show related issues"},
			related:     []string{"merge_request.issues_closed", actionMRGet, actionIssueGet},
			description: "List issues related to a merge request. Returns: issues with state, labels, assignees, and web URL plus pagination metadata. See also: gitlab_mr_issues_closed, gitlab_issue_get.",
		},
		"create_todo": {
			usage:       "Create a to-do item on a merge request for the caller so it appears in their GitLab to-do list.",
			aliases:     []string{"create merge request todo", "add mr todo", "mark mr as todo"},
			related:     []string{actionMRGet, "merge_request.subscribe"},
			description: "Create a to-do for a merge request for the caller. Returns: the created to-do item with action, target title and URL, project name, author, body, state and created and updated times. See also: gitlab_mr_get, gitlab_mr_subscribe.",
		},
		"dependency_create": {
			usage:       "Add a blocking dependency so this merge request cannot merge until the specified blocking MR is merged. Name the blocking MR once, by its global ID (blocking_merge_request_id) or by its IID (blocking_merge_request_iid), with blocking_project_id when it belongs to another project.",
			aliases:     []string{"create merge request dependency", "add mr dependency", "block mr on another mr"},
			related:     []string{actionMRDependencyDel, actionMRDependencies, actionMRMerge},
			description: "Add a blocking dependency to a merge request. Returns: the created dependency linking the MR to its blocking MR. See also: gitlab_mr_dependency_delete, gitlab_mr_dependencies_list.",
		},
		"dependency_delete": {
			usage:       "Remove a previously added blocking dependency from a merge request. blocking_merge_request_id is the dependency's own id, as " + actionMRDependencies + " reports it, not the blocking merge request's id.",
			aliases:     []string{"delete merge request dependency", "remove mr dependency", "unblock mr"},
			related:     []string{"merge_request.dependency_create", actionMRDependencies},
			description: "Remove a blocking dependency from a merge request. Returns: a success confirmation naming the dependency, the MR, and the project. See also: gitlab_mr_dependency_create, gitlab_mr_dependencies_list.",
		},
		"create_ci_config": {
			usage:       "Open a merge request that adds a CI/CD configuration to a project whose default branch has none. GitLab branches add-ci-config- plus a random suffix off the default branch, commits its Getting-Started .gitlab-ci.yml template to the project's CI configuration path and opens the merge request into the default branch. Refused when the project has no default branch or already has a CI configuration on it.",
			aliases:     []string{"create ci config merge request", "add gitlab-ci.yml", "set up ci for project", "add ci configuration"},
			related:     []string{actionMRGet, actionMRMerge, "repository.file_get"},
			description: "Open a merge request that adds GitLab's Getting-Started CI/CD configuration to a project without one. Returns: the created MR with IID, title, source and target branches, state, and web URL. See also: gitlab_mr_get, gitlab_mr_merge.",
		},
		"dependencies_list": {
			usage:       "List the blocking dependencies of a merge request (the MRs that must merge first), one page at a time with page and per_page.",
			aliases:     []string{"list merge request dependencies", "list mr dependencies", "show mr blockers"},
			related:     []string{"merge_request.dependency_create", actionMRDependencyDel},
			description: "List a merge request's blocking dependencies. Returns: the dependency links with blocking MR references and their states, with pagination metadata. See also: gitlab_mr_dependency_create, gitlab_mr_dependency_delete.",
		},
		"dependency_get": {
			usage:       "Read one blocking dependency of a merge request by block_id, the dependency's own id as " + actionMRDependencies + " reports it, with both the blocking and the blocked merge request.",
			aliases:     []string{"get merge request dependency", "show mr dependency", "read mr block"},
			related:     []string{actionMRDependencies, actionMRDependencyDel, actionMRBlockees},
			description: "Get one blocking dependency of a merge request. Returns: the dependency with its blocking and blocked merge requests and the project ID. See also: gitlab_mr_dependencies_list, gitlab_mr_dependency_delete, gitlab_mr_blockees_list.",
		},
		"blockees_list": {
			usage:       "List the merge requests this merge request blocks, the ones that cannot merge until it does, one page at a time with page and per_page. " + actionMRDependencies + " goes the other way, to the merge requests that block this one.",
			aliases:     []string{"list merge requests blocked by mr", "list mr blockees", "what does this mr block"},
			related:     []string{actionMRDependencies, "merge_request.dependency_get", actionMRMerge},
			description: "List the merge requests a merge request blocks. Returns: the dependency links with each blocked merge request's reference and state, with pagination metadata. See also: gitlab_mr_dependencies_list, gitlab_mr_dependency_get.",
		},
		"legacy_changes": {
			usage:       "Read a merge request together with every file it changes in one answer, through the changes route GitLab deprecated in 15.7. Prefer " + actionChangesGet + ", which pages the diffs, and use this when one answer with the merge request and all its diffs is needed. overflow true means the database's diff limits cut the list short, which access_raw_diffs lifts. The text answer lists the files GitLab marks generated that arrived with a patch, with their line counts, and leaves those patches out. Pass include_generated: true to show them.",
			aliases:     []string{"merge request changes", "mr with diffs", "legacy mr changes"},
			related:     []string{actionChangesGet, actionMRGet, actionMRCommits},
			description: "Get a merge request with all of its changed files through the deprecated changes route. Returns: the merge request, each changed file with its paths, modes, diff and new, renamed and deleted flags, and whether the list overflowed. See also: gitlab_mr_changes_get, gitlab_mr_get.",
		},
		"merge_ref": {
			usage:       "Merge a merge request's source branch into its merge ref, refs/merge-requests/:iid/merge, without touching the target branch, and read the ref's HEAD commit. Use it to find out whether the merge request merges cleanly and to get the commit a merge would produce. A merge request with conflicts is refused.",
			aliases:     []string{"merge request merge ref", "test merge mr", "does this mr merge cleanly"},
			related:     []string{actionMRGet, actionMRMerge, "merge_request.rebase"},
			description: "Merge a merge request into its merge ref and read the ref's HEAD. Returns: the commit ID of refs/merge-requests/:iid/merge. See also: gitlab_mr_get, gitlab_mr_merge, gitlab_mr_rebase.",
		},
		"code_review_analytics": {
			usage:       "List a project's open merge requests with the review metrics of Code Review Analytics: comment count, approvers, hours in review and the size of the change, filtered by labels and milestone and their negations, one page at a time. project_id is the numeric project ID. Requires Premium/Ultimate.",
			aliases:     []string{"code review analytics", "merge request review metrics", "how long are mrs in review"},
			related:     []string{actionMRList, actionMRGet, "project.get"},
			description: "List a project's open merge requests with their code review metrics. Returns: each merge request with its title, author, milestone, approvers, notes count, review time in hours and diff stats, with pagination metadata. See also: gitlab_mr_list, gitlab_mr_get.",
		},
	}
}

// mergeRequestListOrderByOverride constrains the order_by of the three merge
// request lists to Helpers::MergeRequestsHelpers.sort_options, which each of
// their routes declares (lib/api/helpers/merge_requests_helpers.rb:54 and
// :147 at v19.6.1-ee, issue 1670).
func mergeRequestListOrderByOverride() toolutil.InputSchemaOverride {
	return toolutil.SchemaEnumOverride("order_by",
		"created_at", "updated_at", "title", "merged_at", "label_priority", "milestone_due", "popularity", "priority")
}

// mergeRequestOptions returns the base [toolutil.ActionSpecOptions]
// for a merge request action with action-specific Usage, natural-language
// Aliases, canonical RelatedActions, and the "Returns: … See also: …"
// individual-tool description (R-META). The merge, pipelines,
// create_pipeline, and cancel_auto_merge actions additionally receive
// workflow-specific guidance separating auto-merge from pipeline waiting.
func mergeRequestOptions(actionName, individualTool string) toolutil.ActionSpecOptions {
	options := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute mergerequests domain action.", Tags: []string{"merge_request"},
		OpenWorld:      true,
		OwnerPackage:   "mergerequests",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	if meta, ok := mergeRequestActionMetadataTable()[actionName]; ok {
		options.Usage = meta.usage
		options.Aliases = meta.aliases
		options.RelatedActions = meta.related
		options.IndividualTool.Description = meta.description
	}
	switch actionName {
	// All three listings take the scope vocabulary GitLab declares for their
	// routes, reviews_for_me included. The enum used to leave it out, so no
	// surface offered a model the one scope that lists the merge requests the
	// caller is reviewing, and where a call is validated against the served
	// schema (the individual tools, and the meta tool under the compact and
	// full parameter schemas) it was refused before reaching GitLab; the
	// dynamic surface and the default opaque meta schema passed it through
	// (issue 1172).
	//
	// The three listings take the same overrides, order_by included since
	// their routes declare one sort_options list (issue 1670). Spelling them
	// once says they agree on purpose, where identical blocks left a reader
	// comparing seven lines by eye to find out.
	case "list", "list_global", "list_group":
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("state", map[string]any{"enum": []any{"opened", "closed", "locked", "merged", "all"}}),
			toolutil.SchemaPropertyOverride("scope", map[string]any{"enum": []any{"created_by_me", "assigned_to_me", "reviews_for_me", "all"}}),
			mergeRequestListOrderByOverride(),
			toolutil.SchemaPropertyOverride("wip", map[string]any{"enum": []any{"yes", "no"}}),
			toolutil.SchemaPropertyOverride("view", map[string]any{"enum": []any{"simple"}}),
			toolutil.SchemaApproverIDsOverride("approver_ids"),
			toolutil.SchemaApproverIDsOverride("approved_by_ids"),
		}
	case "update":
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("state_event", map[string]any{"enum": []any{"close", "reopen"}}),
		}
	case "rerequest_review":
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"merge_request_iid": {
				SemanticRole:     "merge_request_iid",
				ValueSource:      "Project-scoped MR IID from merge_request.list or merge_request.get.",
				CommonConfusions: []string{"Do not use the merge request's global id."},
			},
			"user_id": {
				SemanticRole:     "reviewer_user_id",
				ValueSource:      "Numeric ID of a user merge_request.reviewers lists for this merge request.",
				CommonConfusions: []string{"Do not use a username. A user who is not a reviewer yet is added with merge_request.update and reviewer_ids first."},
				ExampleBinding:   "ask reviewer 9 to review !7 again => merge_request_iid=7, user_id=9.",
			},
		}
	case "merge":
		options.Usage = "Use to merge a merge request now, or set params.auto_merge=true when the task asks to merge when pipeline succeeds. Do not use " + pipelineWaitAction + " unless the task only asks to wait for an existing pipeline."
		options.Aliases = []string{"merge merge request", "merge mr", "merge when pipeline succeeds"}
		options.RelatedActions = []string{actionMRPipelines, pipelineWaitAction, pipelineGetAction, "merge_request.cancel_auto_merge"}
		options.IndividualTool.Description = "Merge a merge request now, or schedule auto-merge when its pipeline succeeds. Returns: the merged MR with merge_commit_sha and updated state. See also: gitlab_mr_get, gitlab_mr_pipelines, gitlab_mr_cancel_auto_merge."
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"auto_merge": {
				SemanticRole:     "merge_scheduling",
				ValueSource:      "Set true only when the user asks to merge when the pipeline succeeds or enable auto-merge.",
				CommonConfusions: []string{"Do not call " + pipelineWaitAction + " for merge-when-pipeline-succeeds requests. Use merge_request.merge with auto_merge=true."},
				ExampleBinding:   "merge !7 when pipeline succeeds => action merge with auto_merge=true.",
			},
			"merge_request_iid": {
				SemanticRole:     "merge_request_iid",
				ValueSource:      "Project-scoped MR IID from merge_request.list or merge_request.get.",
				CommonConfusions: []string{"Do not use pipeline_id. merge_request.merge requires merge_request_iid."},
			},
		}
		options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
			{PropertyPath: "auto_merge", Values: map[string]any{"description": "Set true only when the user asks to merge when the pipeline succeeds or enable auto-merge."}},
		}
	case "pipelines":
		options.Usage = "Lists pipelines attached to a merge request, one page at a time with page and per_page. Use " + pipelineWaitAction + " with the returned pipeline_id only when the task asks to wait for CI completion."
		options.Aliases = []string{"list merge request pipelines", "list mr pipelines", "show mr pipelines"}
		options.RelatedActions = []string{pipelineWaitAction, pipelineGetAction, actionMRMerge, "merge_request.create_pipeline"}
		options.IndividualTool.Description = "List the CI/CD pipelines attached to a merge request. Returns: pipelines with id, status, ref, sha, and web URL, with pagination metadata. See also: gitlab_mr_create_pipeline, gitlab_mr_merge, gitlab_pipeline_get."
	case "create_pipeline":
		options.Usage = "Creates a new pipeline for a merge request. Use " + pipelineWaitAction + " after receiving pipeline_id if the task asks to wait for completion. With async=true GitLab only queues the creation: the answer says creation_queued and carries no pipeline, so read " + actionMRPipelines + " to find it."
		options.Aliases = []string{"create merge request pipeline", "trigger mr pipeline", "run pipeline for mr"}
		options.RelatedActions = []string{actionMRPipelines, pipelineWaitAction, pipelineGetAction}
		options.IndividualTool.Description = "Trigger a new CI/CD pipeline for a merge request. Returns: the created pipeline with id, status, ref, sha, and web URL, or with async creation_queued true and every pipeline field empty (id 0). See also: gitlab_mr_pipelines, gitlab_pipeline_get."
	case "cancel_auto_merge":
		options.Usage = "Cancels auto-merge on a merge request and returns the merge request. It does not cancel a running pipeline. " +
			"When the instance is known to run GitLab 19.5 or later, a merge request with no auto-merge set is refused, while an older instance, one whose version cannot be read, or a node of the instance not yet on 19.5 answers with the merge request as it is."
		options.Aliases = []string{"cancel auto merge", "cancel merge when pipeline succeeds", "stop auto merge"}
		options.RelatedActions = []string{actionMRMerge, actionMRGet}
		options.IndividualTool.Description = "Cancel auto-merge (merge-when-pipeline-succeeds) on a merge request. Returns: the MR with auto-merge disabled. See also: gitlab_mr_merge, gitlab_mr_get."
	}
	return options
}
