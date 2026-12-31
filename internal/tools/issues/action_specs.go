// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package issues

import (
	"context"
	"fmt"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The names these specs register under, and the canonical catalog IDs they are
// published as.
//
// A spec is registered under its bare name and the catalog publishes it under
// the group it is aggregated into, so the ID a model calls is domainIssue plus
// that name. Every ID naming an action of this package is written out, and
// TestActionIDs_AreTheDomainPlusTheSpecName holds each to the domain and the
// constant its spec is built from, so the two cannot drift apart. They used to
// be concatenated here, which held them as well but left a constant
// expression mutation testing reports as never covered, since nothing runs
// it. markdown.go used to keep a second block of its own, and the two
// disagreed: it had issue.note_list while the RelatedActions here said
// issue.notes_list, which resolves to no action.
const (
	// domainIssue is the catalog group these specs are aggregated into, by
	// buildIssueActionSpecs in internal/tools/action_specs.go.
	domainIssue = "issue."

	specCreate            = "create"
	specGet               = "get"
	specGetByID           = "get_by_id"
	specList              = "list"
	specListAll           = "list_all"
	specListGroup         = "list_group"
	specUpdate            = "update"
	specDelete            = "delete"
	specReorder           = "reorder"
	specMove              = "move"
	specSubscribe         = "subscribe"
	specUnsubscribe       = "unsubscribe"
	specCreateTodo        = "create_todo"
	specTimeEstimateSet   = "time_estimate_set"
	specTimeEstimateReset = "time_estimate_reset"
	specSpentTimeAdd      = "spent_time_add"
	specSpentTimeReset    = "spent_time_reset"
	specTimeStatsGet      = "time_stats_get"
	specParticipants      = "participants"
	specMRsClosing        = "mrs_closing"
	specMRsRelated        = "mrs_related"
	specClone             = "clone"
	specUserAgentDetail   = "user_agent_detail"
	specMetricImageList   = "metric_image_list"
	specMetricImageUpload = "metric_image_upload"
	specMetricImageUpdate = "metric_image_update"
	specMetricImageDelete = "metric_image_delete"
	// specGroupIssues is the group-scoped listing, which is a route on the
	// gitlab_group catalog group rather than on gitlab_issue.
	specGroupIssues = "issues"

	actionIssueCreate         = "issue.create"
	actionIssueGet            = "issue.get"
	actionIssueList           = "issue.list"
	actionIssueListGroup      = "issue.list_group"
	actionIssueUpdate         = "issue.update"
	actionIssueDelete         = "issue.delete"
	actionIssueSubscribe      = "issue.subscribe"
	actionIssueUnsubscribe    = "issue.unsubscribe"
	actionIssueTimeEstSet     = "issue.time_estimate_set"
	actionIssueTimeEstReset   = "issue.time_estimate_reset"
	actionIssueSpentTimeAdd   = "issue.spent_time_add"
	actionIssueSpentTimeReset = "issue.spent_time_reset"
	actionIssueTimeStatsGet   = "issue.time_stats_get"
	actionIssueMRsClosing     = "issue.mrs_closing"
	actionIssueMRsRelated     = "issue.mrs_related"
	actionIssueMove           = "issue.move"
	actionIssueClone          = "issue.clone"

	actionIssueMetricImageList   = "issue.metric_image_list"
	actionIssueMetricImageUpload = "issue.metric_image_upload"
	actionIssueMetricImageUpdate = "issue.metric_image_update"
	actionIssueMetricImageDelete = "issue.metric_image_delete"

	// Actions of other packages. The two note actions are routes the
	// issuenotes package registers on this same catalog group; the rest
	// belong to other groups entirely.
	actionIssueNoteList   = "issue.note_list"
	actionIssueNoteCreate = "issue.note_create"
	actionGroupGet        = "group.get"
	actionSearchIssues    = "search.issues"
	actionTodoMarkDone    = "user.todo_mark_done"
	actionMRGet           = "merge_request.get"
	// The merge request diff is a route on the mr_review group, not on
	// merge_request: "merge_request.changes_get" resolved to nothing.
	actionMRChangesGet = "mr_review.changes_get"
	actionProjectGet   = "project.get"

	toolIssueListGroup = "gitlab_issue_list_group"

	// The individual tools of the actions R-ROUTE's fourth wave added, named
	// domain first as every new action is.
	toolIssueClone             = "gitlab_issue_clone"
	toolIssueUserAgentDetail   = "gitlab_issue_user_agent_detail"
	toolIssueMetricImageList   = "gitlab_issue_metric_image_list"
	toolIssueMetricImageUpload = "gitlab_issue_metric_image_upload"
	toolIssueMetricImageUpdate = "gitlab_issue_metric_image_update"
	toolIssueMetricImageDelete = "gitlab_issue_metric_image_delete"

	// editionPremium is the tier an incident's metric images need: GitLab's
	// Enterprise Edition mounts their routes and gates them on the
	// incident_metric_upload licensed feature.
	editionPremium = "premium"

	paramStateEvent  = "state_event"
	roleScopeProject = "scope_project"
	paramProjectID   = "project_id"
	ownerPackage     = "issues"
)

// ActionSpecs returns canonical specs for issue lifecycle actions exposed
// as MCP tools. The create, read, update, delete, reorder, move, subscribe,
// todo, and time-tracking routes are projected into the dynamic, meta,
// individual, and audit surfaces by the action catalog (ADR-0004).
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_issue_create — open a new issue in a project.
		issueCreateSpec(specCreate, toolutil.RouteAction(client, Create).WithMemberNeeds(issueTypeNeeds()), "gitlab_issue_create"),
		// gitlab_issue_get — fetch a single issue by IID (returns a structured not-found result on 404).
		issueReadSpec(specGet, toolutil.RouteAction(client, getWithEmbeddedResource), "gitlab_issue_get"),
		// gitlab_issue_get_by_id — fetch a single issue by its global database ID.
		issueReadSpec(specGetByID, toolutil.RouteAction(client, GetByID), "gitlab_issue_get_by_id"),
		// gitlab_issue_list — list project issues with optional filtering and pagination.
		issueReadSpec(specList, issueListRoute(toolutil.RouteAction(client, List)), "gitlab_issue_list"),
		// gitlab_issue_list_all: list issues across projects, the caller's own
		// unless scope names another (GitLab's default is created_by_me).
		issueReadSpec(specListAll, issueListRoute(toolutil.RouteAction(client, ListAll)), "gitlab_issue_list_all"),
		// gitlab_issue_list_group — list issues across a group and its projects.
		issueReadSpec(specListGroup, issueListRoute(toolutil.RouteAction(client, ListGroup)), toolIssueListGroup),
		// gitlab_issue_update — update issue fields; supports close/reopen via state_event.
		issueUpdateActionSpec(client),
		// gitlab_issue_delete — permanently delete an issue (destructive, requires confirmation).
		issueDeleteSpec(specDelete, toolutil.DestructiveAction(client, deleteOutput), "gitlab_issue_delete"),
		// gitlab_issue_reorder — move an issue before/after another issue in the list.
		issueUpdateSpec(specReorder, toolutil.RouteAction(client, Reorder), "gitlab_issue_reorder"),
		// gitlab_issue_move — move an issue to a different project.
		issueMoveSpec(specMove, toolutil.RouteAction(client, Move), "gitlab_issue_move"),
		// gitlab_issue_subscribe — subscribe the caller to issue notifications.
		issueUpdateSpec(specSubscribe, toolutil.RouteAction(client, Subscribe), "gitlab_issue_subscribe"),
		// gitlab_issue_unsubscribe — remove the caller's subscription from the issue.
		issueUpdateSpec(specUnsubscribe, toolutil.RouteAction(client, Unsubscribe), "gitlab_issue_unsubscribe"),
		// gitlab_issue_create_todo — add a to-do item for the caller on this issue.
		issueCreateSpec(specCreateTodo, toolutil.RouteAction(client, CreateTodo), "gitlab_issue_create_todo"),
		// gitlab_issue_time_estimate_set — set the time estimate (e.g. "3h30m").
		issueUpdateSpec(specTimeEstimateSet, toolutil.RouteAction(client, SetTimeEstimate), "gitlab_issue_time_estimate_set"),
		// gitlab_issue_time_estimate_reset — clear the time estimate.
		issueUpdateSpec(specTimeEstimateReset, toolutil.RouteAction(client, ResetTimeEstimate), "gitlab_issue_time_estimate_reset"),
		// gitlab_issue_spent_time_add — log time spent on the issue.
		// Additive rather than an update: GitLab adds the duration to what is
		// already logged, so two identical calls leave twice the time.
		issueAdditiveSpec(specSpentTimeAdd, toolutil.RouteAction(client, AddSpentTime), "gitlab_issue_spent_time_add"),
		// gitlab_issue_spent_time_reset — clear total spent time for the issue.
		issueUpdateSpec(specSpentTimeReset, toolutil.RouteAction(client, ResetSpentTime), "gitlab_issue_spent_time_reset"),
		// gitlab_issue_time_stats_get — read time tracking totals for the issue.
		issueReadSpec(specTimeStatsGet, toolutil.RouteAction(client, GetTimeStats), "gitlab_issue_time_stats_get"),
		// gitlab_issue_participants — list users participating in the issue.
		issueReadSpec(specParticipants, toolutil.RouteAction(client, GetParticipants), "gitlab_issue_participants"),
		// gitlab_issue_mrs_closing — list MRs that will close this issue on merge.
		issueReadSpec(specMRsClosing, toolutil.RouteAction(client, ListMRsClosing), "gitlab_issue_mrs_closing"),
		// gitlab_issue_mrs_related — list MRs related to this issue (broader than closing).
		issueReadSpec(specMRsRelated, toolutil.RouteAction(client, ListMRsRelated), "gitlab_issue_mrs_related"),
		// gitlab_issue_clone: copy an issue into another project, the source staying open.
		issueCreateSpec(specClone, toolutil.RouteAction(client, Clone), toolIssueClone),
		// gitlab_issue_user_agent_detail: an administrator reads the user agent an issue was created with.
		issueReadSpec(specUserAgentDetail, toolutil.RouteAction(client, UserAgentDetail), toolIssueUserAgentDetail),
		// The metric images of an incident (Premium).
		issuePremiumSpec(issueReadSpec(specMetricImageList, toolutil.RouteAction(client, ListMetricImages), toolIssueMetricImageList)),
		issuePremiumSpec(issueCreateSpec(specMetricImageUpload, toolutil.RouteAction(client, UploadMetricImage), toolIssueMetricImageUpload)),
		issuePremiumSpec(issueUpdateSpec(specMetricImageUpdate, toolutil.RouteAction(client, UpdateMetricImage), toolIssueMetricImageUpdate)),
		issuePremiumSpec(issueDeleteSpec(specMetricImageDelete, toolutil.DestructiveVoidAction(client, DeleteMetricImage), toolIssueMetricImageDelete)),
	}
}

// issuePremiumSpec marks an issue action as Premium, so the central tier
// filter withholds it from a Free instance on every surface.
func issuePremiumSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.Edition = editionPremium
	return spec
}

// getOutput wraps [Output] so the issue.get route can return a distinct
// type that downstream formatters recognize as a single-issue payload.
type getOutput struct {
	Output
}

// getWithEmbeddedResource delegates to [Get] and embeds the result in a
// [getOutput]. Used by the get route so the formatter registry can pick
// the single-issue Markdown renderer.
func getWithEmbeddedResource(ctx context.Context, client *gitlabclient.Client, input GetInput) (getOutput, error) {
	out, err := Get(ctx, client, input)
	return getOutput{Output: out}, err
}

// deleteOutput adapts the package's [Delete] handler to the
// [toolutil.DestructiveAction] contract, returning a structured success
// result that names the issue and project in the message.
func deleteOutput(ctx context.Context, client *gitlabclient.Client, input DeleteInput) (toolutil.DeleteOutput, error) {
	if err := Delete(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult(fmt.Sprintf("issue #%d from project %s", input.IssueIID, input.ProjectID))
	return out, nil
}

// GroupActionSpecs returns canonical specs for issue actions exposed
// through the group meta-tool surface. Currently scoped to group issue
// listing.
func GroupActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_issue_list_group — list issues across a group's projects.
		groupIssueReadSpec(specGroupIssues, issueListRoute(toolutil.RouteAction(client, ListGroup)), toolIssueListGroup),
	}
}

// issueTypes are the values every issues route declares for issue_type:
// WorkItems::TypesFramework::Provider.unfiltered_base_types_for_issues, the
// base work item types less epic, key_result and objective (lib/api/issues.rb:113
// and :133 at v19.6.1-ee, issue 1670).
var issueTypes = []string{"issue", "incident", "test_case", "task", "requirement", "ticket"}

// issueTypeNeeds says which of [issueTypes] a license pays for: requirements
// and test cases are Ultimate. GitLab takes the name without the license and
// makes an ordinary issue of it (Issues::BuildService and
// ee/app/models/gitlab_subscriptions/features.rb at v19.7.0-ee).
func issueTypeNeeds() map[string]string {
	return toolutil.ValueNeeds("issue_type", map[string]string{"requirement": "ultimate", "test_case": "ultimate"})
}

// issueListRoute is the route of an issue list, with the values of its closed
// lists a license pays for: the types and the order by weight, which only
// Enterprise Edition appends to the route's sort_options and only a license
// fills.
func issueListRoute(route toolutil.ActionRoute) toolutil.ActionRoute {
	return route.WithMemberNeeds(issueTypeNeeds()).
		WithMemberNeeds(toolutil.ValueNeeds("order_by", map[string]string{"weight": editionPremium}))
}

// issueTypeEnumOverride constrains issue_type to [issueTypes].
func issueTypeEnumOverride() toolutil.InputSchemaOverride {
	return toolutil.SchemaEnumOverride("issue_type", issueTypes...)
}

// issueListEnumOverrides returns the InputSchemaOverrides shared by the three
// issue list actions (list, list_all, list_group). Each override constrains a
// fixed-vocabulary filter parameter to a JSON Schema enum so model tool calls
// are validated before reaching the GitLab API. sort is omitted here because
// it is already handled centrally via canonicalParamEnums.
func issueListEnumOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		toolutil.SchemaPropertyOverride("state", map[string]any{
			"enum": []any{"opened", "closed", "all"},
		}),
		issueTypeEnumOverride(),
		toolutil.SchemaPropertyOverride("scope", map[string]any{
			"enum": []any{"created_by_me", "assigned_to_me", "all"},
		}),
		toolutil.SchemaPropertyOverride("in", map[string]any{
			"enum": []any{"title", "description", "title,description"},
		}),
		// The sort_options GitLab declares as the values of order_by on all
		// three issue list routes, and weight, which only its Enterprise
		// Edition appends. id is not one of them: Issue's keyset orderings
		// name it, but the routes refuse it as a value with a 400 (issue 1688).
		toolutil.SchemaPropertyOverride("order_by", map[string]any{
			"enum": []any{
				"created_at", "due_date", "label_priority", "milestone_due", "popularity",
				"priority", "relative_position", "title", "updated_at", "weight",
			},
		}),
		toolutil.SchemaEnumOverride("due_date", dueDateFilterKeywords...),
		toolutil.SchemaEnumOverride("milestone_id", "None", "Any", "Upcoming", "Started"),
		toolutil.SchemaEnumOverride("not_milestone_id", "None", "Any", "Upcoming", "Started"),
		toolutil.SchemaEnumOverride("health_status", "on_track", "needs_attention", "at_risk", "none", "any"),
	}
}

// issueReadSpec builds a read-only [toolutil.ActionSpec] for an issue
// action and fills in the usage, related actions, and parameter guidance
// for the most common individual tools.
func issueReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := issueOptions(individualTool)
	switch individualTool {
	case "gitlab_issue_get":
		options.EmbeddedResourcePolicy = toolutil.ActionSpecEmbeddedAlways
		options.EmbeddedResource = "gitlab://project/{project_id}/issue/{issue_iid}"
		options.Usage = "Get one exact issue by project_id plus issue_iid. Use this after list/search results or when the prompt already names a concrete issue number. Prefer issue.get over issue.list when the target issue is already known."
		options.Aliases = []string{"get issue", "show issue details", "fetch issue"}
		options.RelatedActions = []string{actionIssueList, actionIssueUpdate, actionIssueDelete, actionIssueNoteList}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramProjectID: {
				SemanticRole:     roleScopeProject,
				ValueSource:      "Project ID or full namespace path that owns the issue.",
				ExampleBinding:   `params.project_id:"group/project"`,
				CommonConfusions: []string{"Use the issue's parent project here, not a group path or global issue ID."},
			},
			"issue_iid": {
				SemanticRole:     "issue_iid",
				ValueSource:      "Issue number visible in the project, usually from the URL or prior issue list output.",
				ExampleBinding:   "params.issue_iid:42",
				CommonConfusions: []string{"Use issue_iid for project-scoped issue numbers. issue_id is only for the global issue ID action."},
			},
		}
		options.IndividualTool.Description = "Get a single issue from a project by issue IID. Returns: issue metadata, state, labels, assignees, author, due date, task completion, and web URL. See also: gitlab_issue_list, gitlab_issue_update, gitlab_issue_delete, gitlab_issue_note_list."
	case "gitlab_issue_list":
		options.Usage = "List issues in one project. Use filters such as state, labels, search, assignee_username, milestone, order_by, sort, and pagination when the prompt asks for matching or recent issues in a known project."
		options.Aliases = []string{"list project issues", "find issues in project", "show project issues"}
		options.RelatedActions = []string{actionIssueGet, actionIssueCreate, actionSearchIssues}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			paramProjectID: {
				SemanticRole:     roleScopeProject,
				ValueSource:      "Project ID or namespace path whose issues should be listed.",
				ExampleBinding:   `params.project_id:"group/project"`,
				CommonConfusions: []string{"Use project_id for the project scope. Use group_id only with issue.list_group."},
			},
			"search": {
				ValueSource:      "Keywords from the user's issue title or description request.",
				ExampleBinding:   `params.search:"oauth timeout"`,
				CommonConfusions: []string{"search narrows within the selected project. It does not replace project_id."},
			},
			"order_by": {
				SemanticRole:     "issue_list_sort_field",
				ValueSource:      "Field requested for sorting, such as created_at or updated_at for recent or oldest issues, or title for alphabetical order.",
				ExampleBinding:   `params.order_by:"updated_at"`,
				CommonConfusions: []string{"Combine order_by with sort. Do not pass natural-language phrases like newest first as the field value."},
			},
		}
		options.IndividualTool.Description = "List issues in one project with filtering and pagination. Returns: matching issues with state, labels, assignees, author, and pagination metadata. See also: gitlab_issue_get, gitlab_issue_create, gitlab_search_issues."
		options.InputSchemaOverrides = issueListEnumOverrides()
	// GET /issues answers with scope=created_by_me when no scope is sent, so
	// the usage and the description say what an omitted scope returns and
	// which value lists everything (issue 1172). They used to call the result
	// every issue visible to the caller. GitLab.com may refuse that value on
	// this route, behind a feature flag it rolls out per user, and GitLab
	// Self-Managed and Dedicated never do, so each text says where it may be
	// refused and what lists issues there when it is (issue 1779).
	// GET /issues and GET /groups/:id/issues default non_archived to true, so
	// both texts say that archived projects' issues are left out until it is
	// passed false.
	case "gitlab_issue_list_all":
		options.Usage = "List issues across projects. When scope is omitted GitLab answers scope=created_by_me, only the issues the caller created. Pass scope=assigned_to_me for the caller's assigned issues, or scope=all for every issue the caller can see in a project that is not archived, which GitLab Self-Managed and Dedicated accept. Whatever the scope, GitLab leaves out the issues of archived projects unless non_archived is false. GitLab.com may refuse scope=all on this list with 400, a restriction it is rolling out per user. When it does, pass scope=created_by_me or scope=assigned_to_me, or list one group's or project's issues with issue.list_group or issue.list, which return the issues the caller can see in it, the group list leaving out its archived projects' issues by default as well."
		options.Aliases = []string{"list all issues", "show my issues across projects", "list visible issues"}
		options.RelatedActions = []string{actionIssueList, actionIssueListGroup, actionSearchIssues}
		options.IndividualTool.Description = "List issues across projects that are not archived: only the ones the caller created when scope is omitted, since GitLab defaults to scope=created_by_me, and every one the caller can see with scope=all, which GitLab.com may refuse on this list (if it does, pass scope=created_by_me or scope=assigned_to_me, or list a group's or a project's issues). Pass non_archived=false for an archived project's issues too. Returns: the matching issues with project context and pagination metadata. See also: gitlab_issue_list, gitlab_issue_list_group, gitlab_search_issues."
		options.InputSchemaOverrides = issueListEnumOverrides()
	case toolIssueListGroup:
		decorateIssueMeta(&options, individualTool)
		options.InputSchemaOverrides = issueListEnumOverrides()
	default:
		decorateIssueMeta(&options, individualTool)
	}
	return toolutil.NewReadActionSpec(name, route, options)
}

// decorateIssueMeta fills non-generic Usage, natural-language Aliases,
// RelatedActions, and the "Returns: … See also: …" individual-tool description
// for the issue actions that would otherwise inherit the generic placeholder
// metadata from issueOptions. It is a no-op for tools whose dedicated spec
// builders already set rich metadata (create, get, list, list_all, update).
func decorateIssueMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	meta, ok := issueActionMeta[individualTool]
	if !ok {
		return
	}
	if meta.usage != "" {
		options.Usage = meta.usage
	}
	if len(meta.aliases) > 0 {
		options.Aliases = append([]string(nil), meta.aliases...)
	}
	if len(meta.related) > 0 {
		options.RelatedActions = append([]string(nil), meta.related...)
	}
	if meta.description != "" {
		options.IndividualTool.Description = meta.description
	}
}

// issueActionMetaEntry is the discovery metadata for one issue action.
type issueActionMetaEntry struct {
	usage       string
	aliases     []string
	related     []string
	description string
}

// issueActionMeta maps each individual issue tool to its discovery metadata.
var issueActionMeta = map[string]issueActionMetaEntry{
	"gitlab_issue_get_by_id": {
		usage:       "Fetch one issue by its global database ID rather than a project IID. Use when the prompt or prior output gives a numeric issue id with no project context.",
		aliases:     []string{"get issue by id", "fetch issue by global id", "show issue by global id", "lookup issue by id"},
		related:     []string{actionIssueGet, actionIssueList, actionSearchIssues},
		description: "Get a single issue by its global ID. Returns: the issue with state, labels, assignees, author, and web URL. See also: gitlab_issue_get, gitlab_issue_list.",
	},
	// Note: gitlab_issue_list_group is dual-projected (issue.list_group and the
	// group surface group.issues). Both projections carry natural-language
	// aliases so neither canonical action is aliases_only (1:1 audit metadata).
	// The group surface owns the individual-tool description to avoid a
	// projected-description drift across the two canonical actions.
	toolIssueListGroup: {
		usage:   "List issues across a group and its subgroups and projects. Use when work is scoped to a group rather than a single project. GitLab leaves out the issues of archived projects unless non_archived is false. For one archived project alone, use issue.list.",
		aliases: []string{"issues in a group", "group-scoped issue list", "list a group's issues", "issues across subgroups"},
		related: []string{actionIssueList, actionGroupGet, actionSearchIssues},
	},
	"gitlab_issue_delete": {
		usage:       "Permanently delete an issue. Destructive and irreversible. Confirm project_id and issue_iid before calling.",
		aliases:     []string{"delete issue", "remove issue", "destroy issue", "drop issue"},
		related:     []string{actionIssueGet, actionIssueList, actionIssueUpdate},
		description: "Delete an issue permanently. Returns: a success confirmation naming the issue and project. See also: gitlab_issue_get, gitlab_issue_update.",
	},
	"gitlab_issue_reorder": {
		usage:       "Reposition an issue relative to another issue (move before or after) to change its manual order on a board or list.",
		aliases:     []string{"reorder issue", "move issue in list", "reorder issue in list", "reposition issue"},
		related:     []string{actionIssueGet, actionIssueList},
		description: "Reorder an issue within its list. Returns: the updated issue. See also: gitlab_issue_get, gitlab_issue_list.",
	},
	"gitlab_issue_move": {
		usage:       "Move an issue to a different project, preserving its discussion and metadata. Destructive: the issue is closed where it was and recreated in the target project under another IID, and moving it back creates a third issue rather than restoring the first, so confirm with the user first.",
		aliases:     []string{"move issue to project", "transfer issue", "move issue to another project", "relocate issue"},
		related:     []string{actionIssueGet, actionIssueUpdate, actionIssueList, actionIssueClone},
		description: "Move an issue to another project. Requires confirmation. Returns: the issue in its new project. See also: gitlab_issue_get, gitlab_issue_update, gitlab_issue_clone.",
	},
	toolIssueClone: {
		usage:       "Copy an issue into another project, given the source project_id, issue_iid and the target to_project_id. The source issue stays open where it is and the copy gets an IID of its own in the target, which keeps as much as the target can hold (labels and milestones it has equivalents for). Pass with_notes=true to copy the comments too. GitLab answers 400 when the caller may not create issues in the target. Use issue.move instead to relocate the issue, closing it at the source.",
		aliases:     []string{"clone issue", "copy issue to another project", "duplicate issue into project", "clone issue with notes"},
		related:     []string{actionIssueGet, actionIssueMove, actionProjectGet},
		description: "Clone an issue into another project, leaving the source open. Returns: the copy in the target project with its new IID, state, labels and web URL. See also: gitlab_issue_move, gitlab_issue_get.",
	},
	toolIssueUserAgentDetail: {
		usage:       "Read the user agent string and IP address an issue was created from, and whether it was submitted to Akismet, for spam review. Only an administrator may read it, and GitLab answers 404 for an issue it recorded no user agent detail for, which it records only when it ran a spam check on the issue's creation.",
		aliases:     []string{"issue user agent", "issue spam detail", "who created issue from which ip", "issue creation user agent"},
		related:     []string{actionIssueGet, actionIssueList},
		description: "Get the user agent detail of an issue (administrators only). Returns: the user agent, the IP address and the Akismet submission flag. See also: gitlab_issue_get.",
	},
	toolIssueMetricImageList: {
		usage:       "List the metric images (screenshots of metric charts) shown in an incident's Metrics tab, oldest first, all in one answer. Requires GitLab Premium or Ultimate, and the issue must be an incident: GitLab answers 404 for any other issue type.",
		aliases:     []string{"list incident metric images", "incident metric screenshots", "show incident metrics tab", "metric images of incident"},
		related:     []string{actionIssueMetricImageUpload, actionIssueMetricImageUpdate, actionIssueMetricImageDelete, actionIssueGet},
		description: "List the metric images of an incident (Premium/Ultimate). Returns: every image with id, filename, file path, link, caption and upload time. See also: gitlab_issue_metric_image_upload, gitlab_issue_metric_image_update.",
	},
	toolIssueMetricImageUpload: {
		usage:       "Upload a metric image (a screenshot of a metric chart) to an incident's Metrics tab. Provide project_id, issue_iid, filename and exactly one of file_path or content_base64, and optionally a url to the original graph and url_text describing it. Requires GitLab Premium or Ultimate, project membership, and an issue of type incident.",
		aliases:     []string{"upload incident metric image", "attach metric screenshot to incident", "add incident metric image", "upload chart to incident"},
		related:     []string{actionIssueMetricImageList, actionIssueMetricImageUpdate, actionIssueMetricImageDelete},
		description: "Upload a metric image to an incident (Premium/Ultimate). Returns: the uploaded image with id, filename, file path, link and caption. See also: gitlab_issue_metric_image_list, gitlab_issue_metric_image_update.",
	},
	toolIssueMetricImageUpdate: {
		usage:       "Change the link (url) or the caption (url_text) of a metric image on an incident, identified by metric_image_id from issue.metric_image_list. A field left out stays as it is. Requires GitLab Premium or Ultimate.",
		aliases:     []string{"update incident metric image", "edit incident metric image link", "change metric image caption", "rename incident metric link"},
		related:     []string{actionIssueMetricImageList, actionIssueMetricImageUpload, actionIssueMetricImageDelete},
		description: "Update the link or caption of an incident's metric image (Premium/Ultimate). Returns: the updated image. See also: gitlab_issue_metric_image_list, gitlab_issue_metric_image_delete.",
	},
	toolIssueMetricImageDelete: {
		usage:       "Permanently delete a metric image from an incident's Metrics tab, identified by metric_image_id from issue.metric_image_list. Destructive: the uploaded file is gone and has to be uploaded again. Requires GitLab Premium or Ultimate.",
		aliases:     []string{"delete incident metric image", "remove metric screenshot from incident", "drop incident metric image", "remove incident chart"},
		related:     []string{actionIssueMetricImageList, actionIssueMetricImageUpload, actionIssueMetricImageUpdate},
		description: "Delete a metric image from an incident (Premium/Ultimate). Returns: a deletion confirmation. See also: gitlab_issue_metric_image_list, gitlab_issue_metric_image_upload.",
	},
	"gitlab_issue_subscribe": {
		usage:       "Subscribe the authenticated user to notifications for an issue.",
		aliases:     []string{"subscribe to issue", "follow issue", "watch issue", "get notifications for issue"},
		related:     []string{actionIssueGet, actionIssueUnsubscribe},
		description: "Subscribe to an issue's notifications. Returns: the issue with the updated subscription state. See also: gitlab_issue_get, gitlab_issue_unsubscribe.",
	},
	"gitlab_issue_unsubscribe": {
		usage:       "Unsubscribe the authenticated user from an issue's notifications.",
		aliases:     []string{"unsubscribe from issue", "unfollow issue", "unwatch issue", "stop issue notifications"},
		related:     []string{actionIssueGet, actionIssueSubscribe},
		description: "Unsubscribe from an issue's notifications. Returns: the issue with the updated subscription state. See also: gitlab_issue_get, gitlab_issue_subscribe.",
	},
	"gitlab_issue_create_todo": {
		usage:       "Create a to-do item for the authenticated user on an issue so it appears in their GitLab to-do list.",
		aliases:     []string{"add issue todo", "create todo for issue", "add issue to my todo list", "mark issue as todo"},
		related:     []string{actionIssueGet, actionIssueList},
		description: "Create a to-do for an issue. Returns: the created to-do item with action, target title and URL, author, body, state and created and updated times. See also: gitlab_issue_get.",
	},
	"gitlab_issue_time_estimate_set": {
		usage:       "Set the time estimate for an issue using a human duration such as 3h30m or 1d.",
		aliases:     []string{"set issue estimate", "estimate issue time", "set time estimate", "add issue estimate"},
		related:     []string{actionIssueTimeEstReset, actionIssueSpentTimeAdd, actionIssueTimeStatsGet},
		description: "Set an issue's time estimate. Returns: the updated time tracking stats. See also: gitlab_issue_time_estimate_reset, gitlab_issue_time_stats_get.",
	},
	"gitlab_issue_time_estimate_reset": {
		usage:       "Clear the time estimate previously set on an issue.",
		aliases:     []string{"reset issue estimate", "clear issue estimate", "remove issue estimate", "delete issue estimate"},
		related:     []string{actionIssueTimeEstSet, actionIssueTimeStatsGet},
		description: "Clear an issue's time estimate. Returns: the updated time tracking stats. See also: gitlab_issue_time_estimate_set, gitlab_issue_time_stats_get.",
	},
	"gitlab_issue_spent_time_add": {
		usage:       "Log time spent on an issue using a human duration such as 2h or 30m. Logged values accumulate across calls.",
		aliases:     []string{"log issue time", "add spent time", "record time on issue", "log time on issue"},
		related:     []string{actionIssueSpentTimeReset, actionIssueTimeEstSet, actionIssueTimeStatsGet},
		description: "Add spent time to an issue. Returns: the updated time tracking stats. See also: gitlab_issue_spent_time_reset, gitlab_issue_time_stats_get.",
	},
	"gitlab_issue_spent_time_reset": {
		usage:       "Reset the total time spent on an issue back to zero.",
		aliases:     []string{"reset spent time", "clear issue spent time", "zero spent time on issue", "remove spent time"},
		related:     []string{actionIssueSpentTimeAdd, actionIssueTimeStatsGet},
		description: "Reset an issue's spent time. Returns: the updated time tracking stats. See also: gitlab_issue_spent_time_add, gitlab_issue_time_stats_get.",
	},
	"gitlab_issue_time_stats_get": {
		usage:       "Read the time tracking totals (estimate and time spent) for an issue.",
		aliases:     []string{"get issue time stats", "show issue time tracking", "issue time tracking totals", "issue time summary"},
		related:     []string{actionIssueTimeEstSet, actionIssueTimeEstReset, actionIssueSpentTimeAdd, actionIssueSpentTimeReset},
		description: "Read an issue's time tracking totals. Returns: estimate and spent time in seconds and human-readable form. See also: gitlab_issue_time_estimate_set, gitlab_issue_spent_time_add.",
	},
	"gitlab_issue_participants": {
		usage:       "List the users participating in an issue (author, assignees, commenters, and subscribers), one page at a time with page and per_page.",
		aliases:     []string{"list issue participants", "who is on this issue", "show issue participants", "issue participant list"},
		related:     []string{actionIssueGet, actionIssueNoteList},
		description: "List an issue's participants. Returns: participating users with ID, username, name, state, locked flag, public email, avatar and profile URL, with pagination metadata. See also: gitlab_issue_get, gitlab_issue_note_list.",
	},
	"gitlab_issue_mrs_closing": {
		usage:       "List merge requests that will close this issue when merged (those referencing it with a closing keyword).",
		aliases:     []string{"list mrs closing issue", "merge requests that close issue", "mrs closing this issue", "merge requests that will close this issue"},
		related:     []string{actionIssueGet, actionMRGet, actionIssueMRsRelated},
		description: "List MRs that close this issue on merge. Returns: related merge requests with state, author, and branches. See also: gitlab_issue_get, gitlab_issue_mrs_related.",
	},
	"gitlab_issue_mrs_related": {
		usage:       "List merge requests related to this issue (those mentioning it), a broader set than the closing MRs.",
		aliases:     []string{"list mrs related to issue", "merge requests mentioning issue", "mrs related to issue", "merge requests that mention issue"},
		related:     []string{actionIssueGet, actionMRGet, actionIssueMRsClosing},
		description: "List MRs related to this issue. Returns: related merge requests with state, author, branches, diff refs, pipelines and whether the caller can merge each. See also: gitlab_issue_get, gitlab_issue_mrs_closing.",
	},
}

// issueCreateSpec builds a create-style [toolutil.ActionSpec] for an issue
// action and fills in the usage, related actions, and parameter guidance
// for the create and create_todo individual tools.
func issueCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := issueOptions(individualTool)
	if individualTool != "gitlab_issue_create" {
		decorateIssueMeta(&options, individualTool)
		return toolutil.NewCreateActionSpec(name, route, options)
	}
	options.Usage = "Create a new issue in a known project. Provide project_id and a clear title, then add description, labels, assignee_ids, milestone_id, due_date, confidential, discussion_locked, or task metadata only when requested. add_labels adds to labels, and remove_labels leaves off what labels or a /label quick action of the description brings."
	options.Aliases = []string{"open issue", "create bug report", "file issue"}
	options.RelatedActions = []string{actionIssueGet, actionIssueList, actionIssueUpdate}
	options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		paramProjectID: {
			SemanticRole:     roleScopeProject,
			ValueSource:      "Project where the issue should be created.",
			ExampleBinding:   `params.project_id:"group/project"`,
			CommonConfusions: []string{"Use the target project path or numeric ID. Do not substitute group_id or repository URL."},
		},
		"title": {
			SemanticRole:   "issue_title",
			ValueSource:    "Short issue summary from the user's request.",
			ExampleBinding: `params.title:"OAuth login fails after redirect"`,
		},
		"due_date": {
			SemanticRole:     "calendar_date",
			ValueSource:      "Requested due date in ISO format when the user specifies one.",
			ExampleBinding:   `params.due_date:"2026-06-01"`,
			CommonConfusions: []string{"Use YYYY-MM-DD. Natural-language dates must be normalized before calling the tool."},
		},
	}
	options.IndividualTool.Description = "Create a new issue in a project. Returns: the created issue with IID, state, labels, assignees, milestone, due date, and web URL. See also: gitlab_issue_get, gitlab_issue_list, gitlab_issue_update."
	options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		issueTypeEnumOverride(),
		severityEnumOverride(),
	}
	return toolutil.NewCreateActionSpec(name, route, options)
}

// issueUpdateSpec builds an update-style [toolutil.ActionSpec] for an
// issue action using the package's default [issueOptions].
func issueUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := issueOptions(individualTool)
	decorateIssueMeta(&options, individualTool)
	return toolutil.NewUpdateActionSpec(name, route, options)
}

// issueMoveSpec is an update that asks for confirmation. Moving an issue
// closes it where it was and creates another in the target project, under
// another IID and another URL, in front of that project's members. No call
// brings the original back: moving the new issue again creates a third one
// and leaves the first closed. Every call does that, so the action carries
// the destructive bit rather than a guard. Only the bit is added to the
// update.
func issueMoveSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := issueOptions(individualTool)
	decorateIssueMeta(&options, individualTool)
	options.Destructive = true
	return toolutil.NewUpdateActionSpec(name, route, options)
}

// issueAdditiveSpec is issueUpdateSpec for an action that accumulates rather
// than sets, so repeating it is not the same as doing it once.
func issueAdditiveSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := issueOptions(individualTool)
	decorateIssueMeta(&options, individualTool)
	return toolutil.NewAdditiveActionSpec(name, route, options)
}

// issueUpdateActionSpec builds the special update spec for the
// gitlab_issue_update individual tool, adding the state_event schema
// override and explicit guidance for the close/reopen aliases.
func issueUpdateActionSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := issueOptions("gitlab_issue_update")
	options.Usage = "Update issue fields. To close or reopen an issue with issue.update, set params.state_event to close or reopen. Dynamic execute also accepts issue.close and issue.reopen aliases that fill state_event automatically. epic_id 0 takes the issue out of its epic and requires confirm=true (or an approved elicitation prompt). assignee_ids [], an assignee_ids list that begins with 0, or assignee_id 0 removes every assignee and requires confirm=true unless the issue has none."
	options.Aliases = []string{"close issue", "reopen issue", "change issue state", "transition issue"}
	options.RelatedActions = []string{actionIssueGet, actionIssueDelete, actionIssueList}
	options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		paramStateEvent: {
			SemanticRole:     "issue_state_transition",
			ValueSource:      "task intent when closing or reopening an issue",
			CommonConfusions: []string{"Do not use state=closed/opened for transitions. Use state_event=close or state_event=reopen."},
			ExampleBinding:   `params.state_event:"close"`,
		},
	}
	options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		{
			PropertyPath: paramStateEvent,
			Values: map[string]any{
				"enum":        []any{"close", "reopen"},
				"description": "State transition. Set to close or reopen when changing issue state.",
			},
		},
		issueTypeEnumOverride(),
		severityEnumOverride(),
	}
	return toolutil.NewUpdateActionSpec(specUpdate, toolutil.RouteAction(client, Update).WithMemberNeeds(issueTypeNeeds()), options)
}

// severityEnumOverride constrains severity to the values
// IssuableSeverity.severities declares, the ones lib/api/issues.rb accepts on
// create and update.
func severityEnumOverride() toolutil.InputSchemaOverride {
	return toolutil.SchemaPropertyOverride("severity", map[string]any{
		"enum": []any{"unknown", "low", "medium", "high", "critical"},
	})
}

// issueDeleteSpec builds a destructive [toolutil.ActionSpec] for an issue
// action using the package's default [issueOptions].
func issueDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := issueOptions(individualTool)
	decorateIssueMeta(&options, individualTool)
	return toolutil.NewDeleteActionSpec(name, route, options)
}

// issueOptions returns the base [toolutil.ActionSpecOptions] shared by
// every issue action (tags, owner, individual tool metadata).
func issueOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute issues domain action.", Tags: []string{"issue"},
		OpenWorld:      true,
		OwnerPackage:   ownerPackage,
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
}

// groupIssueReadSpec builds a read-only [toolutil.ActionSpec] for a group
// issue action and fills in the usage and related actions for the
// gitlab_issue_list_group individual tool.
func groupIssueReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupIssueOptions(individualTool)
	if individualTool == toolIssueListGroup {
		options.Usage = "List issues across a group and its projects. Use this when the prompt scopes work to a group or subgroup rather than a single project. GitLab leaves out the issues of archived projects unless non_archived is false. For one archived project alone, use issue.list."
		options.Aliases = []string{"list group issues", "show issues in group", "find issues across group"}
		options.RelatedActions = []string{actionIssueList, actionGroupGet, actionSearchIssues}
		options.ParameterGuidance = map[string]toolutil.ParameterGuidance{
			"group_id": {
				SemanticRole:     "scope_group",
				ValueSource:      "Group ID or full group path from the user's request.",
				ExampleBinding:   `params.group_id:"platform/backend"`,
				CommonConfusions: []string{"Use group_id for group paths or IDs. Use project_id only with issue.list for a single project."},
			},
		}
		options.IndividualTool.Description = "List issues across a group. Returns: matching issues from the group's projects that are not archived, or from every one with non_archived=false, with pagination metadata. See also: gitlab_issue_list, gitlab_group_get, gitlab_search_issues."
		options.InputSchemaOverrides = issueListEnumOverrides()
	}
	return toolutil.NewReadActionSpec(name, route, options)
}

// groupIssueOptions returns the base [toolutil.ActionSpecOptions] shared
// by every group-scoped issue action (tags, owner, individual tool
// metadata).
func groupIssueOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute issues domain action.", Tags: []string{"group", "issue"},
		OpenWorld:      true,
		OwnerPackage:   ownerPackage,
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
}
