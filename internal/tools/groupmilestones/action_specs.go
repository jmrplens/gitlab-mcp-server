// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupmilestones

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs this package publishes, both as RelatedActions metadata
// and as the hints markdown.go writes. One block, read by both, because the two
// used to be declared apart and drifted into naming the owner package as the
// domain: these specs are aggregated into the gitlab_group catalog group, so
// every ID here is group.group_milestone_*, and "group_milestone.get" resolved
// to nothing on any surface.
const (
	actionList          = "group.group_milestone_list"
	actionGet           = "group.group_milestone_get"
	actionCreate        = "group.group_milestone_create"
	actionUpdate        = "group.group_milestone_update"
	actionDelete        = "group.group_milestone_delete"
	actionIssues        = "group.group_milestone_issues"
	actionMergeRequests = "group.group_milestone_merge_requests"
	actionBurndown      = "group.group_milestone_burndown"

	// Siblings outside this package a hint or a related entry reaches for.
	actionProjectMilestoneList = "project.milestone_list"
	actionIssueGet             = "issue.get"
	actionMRGet                = "merge_request.get"
)

// ActionSpecs returns canonical specs for group milestone actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		groupMilestoneReadSpec("group_milestone_list", toolutil.RouteAction(client, List), "gitlab_group_milestone_list"),
		groupMilestoneReadSpec("group_milestone_get", toolutil.RouteAction(client, Get), "gitlab_group_milestone_get").
			WithEmbeddedResource("gitlab://group/{group_id}/milestone/{milestone_iid}"),
		groupMilestoneCreateSpec("group_milestone_create", toolutil.RouteAction(client, Create), "gitlab_group_milestone_create"),
		groupMilestoneUpdateSpec("group_milestone_update", toolutil.RouteAction(client, Update), "gitlab_group_milestone_update"),
		groupMilestoneDeleteSpec("group_milestone_delete", toolutil.DestructiveVoidAction(client, Delete), "gitlab_group_milestone_delete"),
		groupMilestoneReadSpec("group_milestone_issues", toolutil.RouteAction(client, GetIssues), "gitlab_group_milestone_issues"),
		groupMilestoneReadSpec("group_milestone_merge_requests", toolutil.RouteAction(client, GetMergeRequests), "gitlab_group_milestone_merge_requests"),
		groupMilestoneBurndownSpec("group_milestone_burndown", toolutil.RouteAction(client, GetBurndownChartEvents), "gitlab_group_milestone_burndown_events"),
	}
}

func groupMilestoneReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupMilestoneOptions(individualTool)
	decorateGroupMilestoneMeta(&options, individualTool)
	return toolutil.NewReadActionSpec(name, route, options)
}

// groupMilestoneBurndownSpec builds the burndown-chart-events read spec. The
// burndown_events endpoint is Premium/Ultimate (group_milestones.md "Tier:
// Premium, Ultimate"), so the whole action is tier-gated.
func groupMilestoneBurndownSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupMilestoneOptions(individualTool)
	decorateGroupMilestoneMeta(&options, individualTool)
	options.Edition = "premium"
	return toolutil.NewReadActionSpec(name, route, options)
}

func groupMilestoneCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupMilestoneOptions(individualTool)
	decorateGroupMilestoneMeta(&options, individualTool)
	return toolutil.NewCreateActionSpec(name, route, options)
}

func groupMilestoneUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupMilestoneOptions(individualTool)
	decorateGroupMilestoneMeta(&options, individualTool)
	return toolutil.NewUpdateActionSpec(name, route, options)
}

func groupMilestoneDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := groupMilestoneOptions(individualTool)
	decorateGroupMilestoneMeta(&options, individualTool)
	return toolutil.NewDeleteActionSpec(name, route, options)
}

func groupMilestoneOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute groupmilestones domain action.", Tags: []string{"group", "milestone"},
		RelatedActions: []string{"group.get", "group.issues"},
		OpenWorld:      true,
		OwnerPackage:   "groupmilestones",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
}

// decorateGroupMilestoneMeta fills non-generic Usage, natural-language Aliases,
// RelatedActions, and the "Returns: … See also: …" individual-tool description
// for each group milestone action so none inherits the generic placeholder
// metadata from groupMilestoneOptions (1:1 audit R-META).
func decorateGroupMilestoneMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	meta, ok := groupMilestoneActionMeta[individualTool]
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
	// Appending nothing leaves the overrides as they were, so this needs no
	// guard.
	options.InputSchemaOverrides = append(options.InputSchemaOverrides, meta.inputSchemaOverrides...)
}

// milestoneStates and milestoneSorts are the values GET /groups/:id/milestones
// declares for state and sort (the list_params of
// lib/api/milestone_responses.rb:17 at v19.6.1-ee). The sort is a field and a
// direction in one value, so the central asc and desc would refuse every
// order the route takes (issue 1670).
var (
	milestoneStates = []string{"active", "closed", "all"}
	milestoneSorts  = []string{
		"due_date_asc", "due_date_desc", "start_date_asc", "start_date_desc",
		"name_asc", "name_desc", "created_asc", "created_desc", "updated_asc", "updated_desc",
	}
)

// groupMilestoneActionMetaEntry is the discovery metadata for one group
// milestone action.
type groupMilestoneActionMetaEntry struct {
	usage                string
	aliases              []string
	related              []string
	description          string
	inputSchemaOverrides []toolutil.InputSchemaOverride
}

// groupMilestoneActionMeta maps each individual group milestone tool to its
// discovery metadata.
var groupMilestoneActionMeta = map[string]groupMilestoneActionMetaEntry{
	"gitlab_group_milestone_list": {
		usage:       "List milestones in a group with filtering, ordering, and pagination. Use filters such as state, title, search, include_ancestors, include_descendants, and sort when the prompt asks for matching group milestones.",
		aliases:     []string{"list group milestones", "show group milestones", "find milestones in group"},
		related:     []string{actionGet, actionCreate, actionProjectMilestoneList},
		description: "List milestones in a group with filtering and pagination. Returns: matching group milestones with state, dates, expiry, and pagination metadata. See also: gitlab_group_milestone_get, gitlab_group_milestone_create, gitlab_milestone_list.",
		inputSchemaOverrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("state", milestoneStates...),
			toolutil.SchemaEnumOverride("sort", milestoneSorts...),
		},
	},
	"gitlab_group_milestone_get": {
		usage:       "Get one exact group milestone by group_id plus milestone_iid. Use after list results or when the prompt already names a concrete group milestone IID.",
		aliases:     []string{"get group milestone", "show group milestone details", "fetch group milestone"},
		related:     []string{actionList, actionUpdate, actionIssues},
		description: "Get a single group milestone by IID. Returns: milestone metadata, state, start and due dates, expiry, and timestamps. See also: gitlab_group_milestone_list, gitlab_group_milestone_update, gitlab_group_milestone_issues.",
	},
	"gitlab_group_milestone_create": {
		usage:       "Create a new milestone in a group. Provide title and optional description, start_date, and due_date.",
		aliases:     []string{"create group milestone", "add group milestone", "new group milestone"},
		related:     []string{actionGet, actionList, actionUpdate},
		description: "Create a new group milestone. Returns: the created milestone with ID, IID, state, start and due dates. See also: gitlab_group_milestone_get, gitlab_group_milestone_list, gitlab_group_milestone_update.",
	},
	"gitlab_group_milestone_update": {
		usage:       "Update an existing group milestone. Only non-empty fields are applied. Use state_event to close or activate.",
		aliases:     []string{"update group milestone", "edit group milestone", "close group milestone", "activate group milestone"},
		related:     []string{actionGet, actionList, actionDelete},
		description: "Update an existing group milestone. Returns: the updated milestone with state, dates, and expiry. See also: gitlab_group_milestone_get, gitlab_group_milestone_list, gitlab_group_milestone_delete.",
		inputSchemaOverrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaPropertyOverride("state_event", map[string]any{"enum": []any{"close", "activate"}}),
		},
	},
	"gitlab_group_milestone_delete": {
		usage:       "Permanently delete a group milestone. Destructive and irreversible. Confirm group_id and milestone_iid before calling. Requires the Planner role or higher.",
		aliases:     []string{"delete group milestone", "remove group milestone", "destroy group milestone", "drop group milestone"},
		related:     []string{actionGet, actionList, actionUpdate},
		description: "Delete a group milestone permanently. Returns: a success confirmation. See also: gitlab_group_milestone_get, gitlab_group_milestone_update.",
	},
	"gitlab_group_milestone_issues": {
		usage:       "List issues assigned to a group milestone, with pagination. Use to inspect the issue scope of a group milestone.",
		aliases:     []string{"group milestone issues", "issues in group milestone", "list group milestone issues"},
		related:     []string{actionGet, actionMergeRequests, "issue.list_group"},
		description: "List issues assigned to a group milestone. Returns: assigned issues with IID, project, title, state, labels, author, assignees, confidentiality, weight, due date, web URL, timestamps, and pagination metadata. See also: gitlab_group_milestone_get, gitlab_group_milestone_merge_requests, gitlab_issue_list_group.",
	},
	"gitlab_group_milestone_merge_requests": {
		usage:       "List merge requests assigned to a group milestone, with pagination. Use to inspect the MR scope of a group milestone.",
		aliases:     []string{"group milestone merge requests", "merge requests in group milestone", "list group milestone MRs"},
		related:     []string{actionGet, actionIssues, actionBurndown},
		description: "List merge requests assigned to a group milestone. Returns: assigned merge requests with IID, project, title, state, draft flag, merge status, source and target branches, labels, author, assignees, reviewers, web URL, timestamps, and pagination metadata. See also: gitlab_group_milestone_get, gitlab_group_milestone_issues, gitlab_group_milestone_burndown_events.",
	},
	"gitlab_group_milestone_burndown_events": {
		usage:       "List the burndown chart events of a group milestone by milestone_iid: each issue's creation, closing and reopening with its weight. Requires GitLab Premium or higher. GitLab sends every event in one answer, and none for a milestone without both a start date and a due date.",
		aliases:     []string{"group milestone burndown", "burndown chart events", "group milestone burndown events"},
		related:     []string{actionGet, actionIssues, actionMergeRequests},
		description: "List the burndown chart events of a group milestone (Premium or higher). Returns: every dated event with the issue's weight and the action (created, closed, reopened). See also: gitlab_group_milestone_get, gitlab_group_milestone_issues, gitlab_group_milestone_merge_requests.",
	},
}
