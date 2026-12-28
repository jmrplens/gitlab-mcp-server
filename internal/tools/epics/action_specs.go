// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epics

import (
	"context"
	"fmt"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The canonical catalog IDs this package publishes. Epic actions are projected
// into the gitlab_group catalog group, so every surface resolves
// "group.epic_list" and never the bare "epic.list" the domain reads like.
const (
	actionEpicList     = "group.epic_list"
	actionEpicGet      = "group.epic_get"
	actionEpicUpdate   = "group.epic_update"
	actionEpicCreate   = "group.epic_create"
	actionEpicDelete   = "group.epic_delete"
	actionEpicGetLinks = "group.epic_get_links"
	actionEpicNoteList = "group.epic_note_list"
	actionGroupGet     = "group.get"

	actionEpicRelatedList     = "group.epic_related_list"
	actionEpicRelatedCreate   = "group.epic_related_create"
	actionEpicRelatedDelete   = "group.epic_related_delete"
	actionEpicRelatedLinkList = "group.epic_related_link_list"
	actionUserTodoList        = "user.todo_list"
)

// restDeprecation is the sentence the usage of every action over the Epics
// REST API ends with: GitLab deprecated it in 17.0 and plans its removal for
// API v5, while 19.6 still mounts every route these actions send.
const restDeprecation = "Uses the Epics REST API, which GitLab deprecated in 17.0 and plans to remove in API v5."

const (
	// formatDateTime is the JSON Schema format of the four timestamp filters
	// and of created_at: GitLab reads them as ISO 8601 date-times, and the
	// canonical list in toolutil does not know these names.
	formatDateTime = "date-time"
)

// ActionSpecs returns canonical specs for group epic actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_epic_list — list epics in a group.
		epicReadSpec("epic_list", toolutil.RouteAction(client, List), "gitlab_epic_list"),
		// gitlab_epic_get — fetch a single epic by IID.
		epicReadSpec("epic_get", toolutil.RouteAction(client, Get), "gitlab_epic_get"),
		// gitlab_epic_get_links — list child epics linked to a parent epic.
		epicReadSpec("epic_get_links", toolutil.RouteAction(client, GetLinks), "gitlab_epic_get_links"),
		// gitlab_epic_create — create a new epic in a group.
		epicCreateSpec("epic_create", toolutil.RouteAction(client, Create), "gitlab_epic_create"),
		// gitlab_epic_update — update an existing epic.
		epicUpdateSpec("epic_update", toolutil.RouteAction(client, Update), "gitlab_epic_update"),
		// gitlab_epic_delete — delete an epic and its associations.
		epicDeleteSpec("epic_delete", toolutil.DestructiveAction(client, DeleteOutput), "gitlab_epic_delete"),
		// The related (linked) epics and the to-do, over the Epics REST API.
		epicListSpec("epic_related_list", toolutil.RouteAction(client, ListRelated), "gitlab_epic_related_list"),
		relatedCreateSpec(client),
		epicDeleteSpec("epic_related_delete", toolutil.DestructiveAction(client, DeleteRelated), "gitlab_epic_related_delete"),
		epicReadSpec("epic_related_link_list", toolutil.RouteAction(client, ListRelatedLinks), "gitlab_epic_related_link_list"),
		toolutil.NewCreateActionSpec("epic_todo_create", toolutil.RouteAction(client, CreateTodo), epicOptions("gitlab_epic_todo_create")),
	}
}

// relatedCreateSpec is the create of a related epic link, its link_type held
// to the three kinds ee/lib/api/related_epic_links.rb accepts
// (Epic::RelatedEpicLink.available_link_types).
func relatedCreateSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	opts := epicOptions("gitlab_epic_related_create")
	opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		toolutil.SchemaEnumOverride("link_type", "relates_to", "blocks", "is_blocked_by"),
	}
	return toolutil.NewCreateActionSpec("epic_related_create", toolutil.RouteAction(client, CreateRelated), opts)
}

// DeleteOutput deletes an epic and returns the canonical success message shape.
func DeleteOutput(ctx context.Context, client *gitlabclient.Client, input DeleteInput) (toolutil.DeleteOutput, error) {
	if err := Delete(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	return toolutil.DeleteOutput{
		Status:  "success",
		Message: fmt.Sprintf("Successfully deleted epic &%d from group %s.", input.IID, input.FullPath),
	}, nil
}

// epicListSpec is epicReadSpec for a list the output's shape cannot show: the
// related epics are published beside the epic they relate to, with no
// pagination block, which the catalog would derive as a read of one object.
func epicListSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	spec := epicReadSpec(name, route, individualTool)
	spec.ContentKind = toolutil.ActionSpecContentList
	return spec
}

func epicReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	opts := epicOptions(individualTool)
	if individualTool == "gitlab_epic_list" {
		opts.InputSchemaOverrides = epicListEnumOverrides()
	}
	if individualTool == "gitlab_epic_get" {
		opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.WorkItemIncludeOverride(epicFeatures)}
	}
	return toolutil.NewReadActionSpec(name, route, opts)
}

func epicCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	opts := epicOptions(individualTool)
	opts.InputSchemaOverrides = epicCreateEnumOverrides()
	return toolutil.NewCreateActionSpec(name, route, opts)
}

// epicUpdateSpec builds the canonical update spec for an epic tool. It is
// additive for the timelog and award_emoji it shares with the work item update:
// a repeated call logs the time again and flips a toggled reaction.
func epicUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	opts := epicOptions(individualTool)
	opts.InputSchemaOverrides = epicUpdateEnumOverrides()
	return toolutil.NewAdditiveActionSpec(name, route, opts)
}

func epicDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewDeleteActionSpec(name, route, epicOptions(individualTool))
}

// epicListEnumOverrides constrains the fixed-vocabulary filter fields on the
// epic list action. state is accepted by both the REST epics endpoint and the
// Work Items API path. order_by is published in the REST endpoint's spelling
// on both, because the Work Items query takes the order_by and sort pair as a
// single WorkItemSort value that [workItemsSort] assembles; publishing that
// enum instead would leave the REST path with a vocabulary it refuses.
//
// The wildcard and searchable-field vocabularies are published because a
// GraphQL enum coercion failure arrives as HTTP 200 carrying a GraphQL error,
// so the status-keyed hint on the handler never fires for one and a model that
// guessed "me" or "title" is told nothing it can act on. health_status_filter
// is not the HealthStatus list the create and update actions publish: it adds
// the upper-case wildcards ANY and NONE beside the lower-camel values.
//
// The four new date filters take their format here rather than from
// toolutil's canonical map, which carries the created, updated, last_used,
// last_activity, started, finished, deployed and expires pairs and none of
// these four. All eight parse through toolutil.ParseTimeInputs, which takes
// RFC 3339, a local date-time or a bare date and refuses anything else, so the
// schema says date-time for all eight rather than let the four new ones read
// as free text beside four siblings that do not.
func epicListEnumOverrides() []toolutil.InputSchemaOverride {
	return append(toolutil.WorkItemFilterOverrides(),
		toolutil.SchemaEnumOverride("parent_wildcard_id", "ANY", "NONE"),
		toolutil.WorkItemStatusOverride(),
		toolutil.SchemaPropertyOverride("state", map[string]any{
			"enum": []any{"opened", "closed", "all"},
		}),
		toolutil.SchemaPropertyOverride("order_by", map[string]any{
			"enum": []any{"created_at", "updated_at", "title"},
		}),
		toolutil.SchemaEnumOverride("assignee_wildcard_id", "ANY", "ME", "NONE"),
		toolutil.SchemaEnumOverride("milestone_wildcard_id", "ANY", "NONE", "STARTED", "UPCOMING"),
		toolutil.SchemaEnumOverride("weight_wildcard_id", "ANY", "NONE"),
		toolutil.SchemaEnumOverride("subscribed", "EXPLICITLY_SUBSCRIBED", "EXPLICITLY_UNSUBSCRIBED"),
		toolutil.SchemaEnumOverride("health_status_filter", "ANY", "NONE", "atRisk", "needsAttention", "onTrack"),
		// in is [IssuableSearchableField!], so the vocabulary belongs on the
		// array's items; a top-level enum here is a schema no array satisfies.
		toolutil.SchemaPropertyOverride("in", map[string]any{
			"items": map[string]any{"type": "string", "enum": []any{"TITLE", "DESCRIPTION"}},
		}),
		toolutil.SchemaFormatOverride("closed_after", formatDateTime),
		toolutil.SchemaFormatOverride("closed_before", formatDateTime),
		toolutil.SchemaFormatOverride("due_after", formatDateTime),
		toolutil.SchemaFormatOverride("due_before", formatDateTime),
	)
}

// epicCreateEnumOverrides constrains health_status, status and the nested
// linked_items.link_type on the epic create action.
// Values match the GraphQL HealthStatus enum: onTrack, needsAttention, atRisk
// (source: client-go work_items.go line 747 comment + test fixtures).
// link_type values are the WorkItemRelatedLinkType enum.
//
// created_at declares its format for the reason the list filters do: the
// handler parses it with toolutil.ParseTimeField and refuses a value it
// cannot read. The parser before it left such a value unset, so a caller
// sending a bare date got an epic stamped with now and no complaint.
func epicCreateEnumOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		toolutil.SchemaPropertyOverride("health_status", map[string]any{
			"enum": []any{"onTrack", "needsAttention", "atRisk"},
		}),
		toolutil.SchemaPropertyOverride("linked_items.link_type", map[string]any{
			"enum": []any{"BLOCKED_BY", "BLOCKS", "RELATED"},
		}),
		toolutil.WorkItemStatusOverride(),
		toolutil.SchemaFormatOverride("created_at", formatDateTime),
	}
}

// epicUpdateEnumOverrides constrains state_event, health_status and status on
// the epic update action. state_event values come from WorkItemStateEvent SDK
// constants (CLOSE/REOPEN). health_status from the GraphQL HealthStatus enum.
// It listed the empty string that removed the health status (issue 1302) until
// clear_health_status took that over, since Gemini refuses an empty string in
// an enum and with it every request carrying the tool (issue 1508).
func epicUpdateEnumOverrides() []toolutil.InputSchemaOverride {
	return append([]toolutil.InputSchemaOverride{
		toolutil.SchemaPropertyOverride("state_event", map[string]any{
			"enum": []any{"CLOSE", "REOPEN"},
		}),
		toolutil.SchemaPropertyOverride("health_status", map[string]any{
			"enum": []any{"onTrack", "needsAttention", "atRisk"},
		}),
		toolutil.WorkItemStatusOverride(),
	}, toolutil.WorkItemActivityOverrides()...)
}

func epicOptions(individualTool string) toolutil.ActionSpecOptions {
	opts := toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute epics domain action.", Tags: []string{"group", "epic"},
		RelatedActions: []string{actionGroupGet},
		Edition:        "premium",
		OpenWorld:      true,
		OwnerPackage:   "epics",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
	decorateEpicMeta(&opts, individualTool)
	return opts
}

// decorateEpicMeta fills the per-tool aliases, related actions, usage, and the
// "Returns: … See also: …" individual-tool description for each epic tool
// (R-META, 1:1 audit). It mirrors the discovery-metadata form used by the
// issues domain.
func decorateEpicMeta(opts *toolutil.ActionSpecOptions, individualTool string) {
	switch individualTool {
	case "gitlab_epic_list":
		opts.Usage = "List epics in a group with filtering (state, search, in, author, assignees, labels, milestone, weight, status, health status, subscription, iids, ids, parent_ids, my_reaction_emoji, created/updated/closed/due ranges, order_by, sort) and pagination in both directions. A not_ filter leaves out what it matches, an or_ filter matches any of its values where the plain one asks for all, relative_date_filters counts dates from today, and timeframe matches epics whose dates overlap a period. A filter only the Work Items API answers, such as parent_ids, weight or an or_ filter, needs GitLab 18.9 or later. Use when the prompt asks for matching or recent epics in a known group."
		opts.Aliases = []string{individualTool, "list epics", "show group epics", "find epics"}
		opts.RelatedActions = []string{actionEpicGet, actionEpicCreate, actionGroupGet}
		opts.IndividualTool.Description = "List epics in a group with filtering and pagination. Returns: matching epics with state, labels, author, assignees, dates, children, and the pagination block of whichever API answered. See also: gitlab_epic_get, gitlab_epic_create, gitlab_epic_get_links."
	case "gitlab_epic_get":
		opts.Usage = "Get one exact epic by full_path plus epic_iid. Use this after list results or when the prompt already names a concrete epic number. include adds widgets the answer leaves out, such as time_tracking, participants, custom_fields or the first notes."
		opts.Aliases = []string{individualTool, "get epic", "show epic details", "fetch epic"}
		opts.RelatedActions = []string{actionEpicList, actionEpicUpdate, actionEpicDelete, actionEpicGetLinks}
		opts.IndividualTool.Description = "Get a single epic from a group by epic IID. Returns: epic metadata, state, status, labels, author, assignees, start/due dates, health status, weight, parent, and linked items, and under features the widgets include names. See also: gitlab_epic_list, gitlab_epic_update, gitlab_epic_get_links, gitlab_epic_delete."
	case "gitlab_epic_get_links":
		opts.Usage = "List the child epics of a parent epic by full_path plus epic_iid. Use when the prompt asks for sub-epics or the epic hierarchy below a known epic."
		opts.Aliases = []string{individualTool, "list child epics", "show sub-epics", "epic children"}
		opts.RelatedActions = []string{actionEpicGet, actionEpicList}
		opts.IndividualTool.Description = "List child epics linked to a parent epic. Returns: child epics with state, labels, author, dates, and parent reference. See also: gitlab_epic_get, gitlab_epic_list, gitlab_epic_update."
	case "gitlab_epic_create":
		opts.Usage = "Create a new epic in a group. Supply title plus optional description, labels, assignees, milestone, parent epic, linked epics, dates, color, weight, status, health status, and custom_fields. parent_id creates a sub-epic in the same call rather than create-then-update. dates_fixed false has GitLab derive both dates from the child items and the milestone."
		opts.Aliases = []string{individualTool, "create epic", "add epic", "new epic", "create sub-epic"}
		opts.RelatedActions = []string{actionEpicGet, actionEpicList, actionEpicUpdate}
		opts.IndividualTool.Description = "Create a new epic in a group, optionally under a parent epic and already linked to others. Returns: the created epic with IID, state, labels, assignees, dates, and web URL. See also: gitlab_epic_get, gitlab_epic_list, gitlab_epic_update."
	case "gitlab_epic_update":
		opts.Usage = "Update an existing epic by full_path plus epic_iid. Supports close/reopen via state_event, reparenting via parent_id, milestone assignment, label add/remove, dates, weight, status, health status, confidentiality and custom_fields. A status that means finished, such as DONE, also closes the epic. dates_fixed false has GitLab derive both dates from the child items and the milestone. Log time with timelog and set the estimate with time_estimate, react with award_emoji, change the user's to-dos with current_user_todos and notifications with subscribed, and lock comments with discussion_locked. Send the lock_version " + actionEpicGet + " returned to have GitLab 19.7 or later refuse a title or description somebody else changed after that read. To remove a value, send 0 for parent_id or milestone_id, an empty string for start_date, due_date or description, and clear_health_status true for the health status, which is refused beside health_status. parent_id 0 takes the epic out of its parent and requires confirm=true (or an approved elicitation prompt). assignee_ids replaces the whole list: an empty array removes every assignee and requires confirm=true unless the epic has none, and an ID of 0 or below is refused before any request."
		opts.Aliases = []string{individualTool, "update epic", "edit epic", "close epic", "reopen epic"}
		opts.RelatedActions = []string{actionEpicGet, actionEpicList, actionEpicDelete}
		opts.IndividualTool.Description = "Update an existing epic. Supports close/reopen via state_event. Returns: the updated epic with its current state, labels, assignees, dates, and web URL. See also: gitlab_epic_get, gitlab_epic_list, gitlab_epic_delete."
	case "gitlab_epic_delete":
		opts.Usage = "Permanently delete an epic by full_path plus epic_iid. Destructive. Requires confirmation, and the Planner or Owner role in the group unless the user is a member of it who authored the epic."
		opts.Aliases = []string{individualTool, "delete epic", "remove epic", "destroy epic", "drop epic"}
		opts.RelatedActions = []string{actionEpicGet, actionEpicList, actionEpicUpdate}
		opts.IndividualTool.Description = "Permanently delete an epic from a group. Returns: a success confirmation naming the epic and group. See also: gitlab_epic_get, gitlab_epic_list, gitlab_epic_update."
	default:
		decorateEpicRESTMeta(opts, individualTool)
	}
}

// decorateEpicRESTMeta fills the metadata of the actions over the Epics REST
// API that are not the epic's own lifecycle: its related epics, the group's
// related epic links and the to-do.
func decorateEpicRESTMeta(opts *toolutil.ActionSpecOptions, individualTool string) {
	switch individualTool {
	case "gitlab_epic_related_list":
		opts.Usage = "List the epics related to (linked with) one epic by full_path plus epic_iid, each with its link ID and link type (relates_to, blocks, is_blocked_by). These are linked epics, not the parent-child hierarchy group.epic_get_links reads. " + restDeprecation
		opts.Aliases = []string{individualTool, "list related epics", "linked epics", "epics blocking this epic"}
		opts.RelatedActions = []string{actionEpicRelatedCreate, actionEpicRelatedDelete, actionEpicRelatedLinkList, actionEpicGet}
		opts.IndividualTool.Description = "List the epics related to an epic. Returns: each related epic with its state, author, dates, the related_epic_link_id and the link type. See also: gitlab_epic_related_create, gitlab_epic_related_delete, gitlab_epic_get."
	case "gitlab_epic_related_create":
		opts.Usage = "Relate two epics: the source epic by full_path plus epic_iid, the target by target_group_id plus target_epic_iid, with link_type relates_to (default), blocks or is_blocked_by. Needs at least the Guest role in both groups. " + restDeprecation
		opts.Aliases = []string{individualTool, "link epics", "relate epic", "mark epic as blocking", "add related epic"}
		opts.RelatedActions = []string{actionEpicRelatedList, actionEpicRelatedDelete}
		opts.IndividualTool.Description = "Create a two-way relation between two epics. Returns: the created link with its ID, link type, and both epics. See also: gitlab_epic_related_list, gitlab_epic_related_delete."
	case "gitlab_epic_related_delete":
		opts.Usage = "Remove the relation between two epics by its related_epic_link_id, which group.epic_related_list answers. Both epics stay. " + restDeprecation
		opts.Aliases = []string{individualTool, "unlink epics", "remove related epic", "delete epic relation"}
		opts.RelatedActions = []string{actionEpicRelatedList, actionEpicRelatedCreate}
		opts.IndividualTool.Description = "Delete a two-way relation between two epics. Returns: the removed link with both epics. See also: gitlab_epic_related_list, gitlab_epic_related_create."
	case "gitlab_epic_related_link_list":
		opts.Usage = "List every related epic link of a group and its subgroups, filtered by created or updated time, with pagination. GitLab leaves out a link whose two epics the caller cannot both read. " + restDeprecation
		opts.Aliases = []string{individualTool, "list group related epic links", "epic relations in group", "all linked epics"}
		opts.RelatedActions = []string{actionEpicRelatedList, actionEpicList}
		opts.IndividualTool.Description = "List the related epic links of a group and its subgroups. Returns: each link with its ID, link type, timestamps, and both epics, and pagination metadata. See also: gitlab_epic_related_list, gitlab_epic_list."
	case "gitlab_epic_todo_create":
		opts.Usage = "Add a to-do for the current user on one epic by full_path plus epic_iid. When the user already has a pending to-do on it, GitLab changes nothing and the result says already_pending. " + restDeprecation
		opts.Aliases = []string{individualTool, "add epic to my todos", "mark epic as todo", "create epic to-do"}
		opts.RelatedActions = []string{actionUserTodoList, actionEpicGet}
		opts.IndividualTool.Description = "Create a to-do item for the current user on an epic. Returns: the to-do with its action, state, and epic link, or already_pending when one existed. See also: gitlab_todo_list, gitlab_epic_get."
	}
}
