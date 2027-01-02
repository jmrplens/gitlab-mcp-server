// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitems

import (
	"context"
	"fmt"
	"slices"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The names these specs register under. The canonical catalog IDs they are
// published as are the block after this one.
//
// Work items are routes on the issue catalog group, so a spec registered under
// the bare name work_item_get is published as issue.work_item_get, and that is
// the ID a model passes to gitlab_execute_action. This file used to name them
// under a work_item domain the catalog does not have: "work_item.get" resolves
// to no action, and a model that followed one was answered "unknown action".
// markdown.go held the right spelling in a block of its own, which is the
// drift that declaring every ID here, beside the name it publishes, ends. Each
// ID is written out as a literal, and
// TestActionIDs_AreTheirSpecNamesInTheIssueGroup holds it to the spec name it
// publishes, so renaming an action fails that test until both move; the block
// after this one says why they are literals and what holds them to the
// catalog.
const (
	specWorkItemGet      = "work_item_get"
	specWorkItemList     = "work_item_list"
	specWorkItemCreate   = "work_item_create"
	specWorkItemUpdate   = "work_item_update"
	specWorkItemConvert  = "work_item_convert"
	specWorkItemDelete   = "work_item_delete"
	specWorkItemTypeList = "work_item_type_list"
)

// The canonical IDs of the actions above, each its spec name in the issue
// catalog group, which buildIssueActionSpecs in internal/tools/action_specs.go
// aggregates these specs into.
//
// Each is one literal rather than the group and the spec name joined with a
// plus: a package-level declaration carries no coverage counter, so a
// mutation run files the arithmetic mutant on that plus as not covered, and
// no test can kill it, since subtracting one string from another does not
// compile. TestPublishedActionIDs_EveryID_NamesACatalogAction holds every one
// to an action the catalog builds.
const (
	actionWorkItemGet      = "issue.work_item_get"
	actionWorkItemList     = "issue.work_item_list"
	actionWorkItemCreate   = "issue.work_item_create"
	actionWorkItemUpdate   = "issue.work_item_update"
	actionWorkItemConvert  = "issue.work_item_convert"
	actionWorkItemDelete   = "issue.work_item_delete"
	actionWorkItemTypeList = "issue.work_item_type_list"
)

// ActionSpecs returns canonical specs for work item actions exposed through gitlab_issue.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_get_work_item — fetch a single work item by namespace path and IID.
		workItemReadSpec(specWorkItemGet, toolutil.RouteAction(client, Get).WithMemberNeeds(toolutil.WorkItemIncludeNeeds()), "gitlab_get_work_item"),
		// gitlab_list_work_items — list work items for a project or group with cursor pagination.
		workItemReadSpec(specWorkItemList, listRoute(client), "gitlab_list_work_items"),
		// gitlab_create_work_item — create a new work item under a namespace.
		workItemCreateSpec(specWorkItemCreate, toolutil.RouteAction(client, Create).WithMemberNeeds(linkTypeNeeds()), "gitlab_create_work_item"),
		// gitlab_update_work_item — update an existing work item's fields, status, or labels.
		workItemUpdateSpec(specWorkItemUpdate, toolutil.RouteAction(client, Update), "gitlab_update_work_item"),
		// gitlab_convert_work_item: change a work item's type, which removes what the new type has no widget for (destructive).
		workItemConvertSpec(specWorkItemConvert, toolutil.RouteAction(client, Convert), "gitlab_convert_work_item"),
		// gitlab_delete_work_item — permanently delete a work item by IID (destructive).
		workItemDeleteSpec(specWorkItemDelete, toolutil.DestructiveAction(client, deleteOutput), "gitlab_delete_work_item"),
		// gitlab_list_work_item_types — list system-defined and custom work item types for a namespace.
		workItemReadSpec(specWorkItemTypeList, toolutil.RouteAction(client, ListWorkItemTypes).WithMemberNeeds(typeNameNeeds()), "gitlab_list_work_item_types"),
	}
}

// listRoute is the route of the work item list, with the values of its closed
// lists an instance may not have: fields to return, orders and types.
func listRoute(client *gitlabclient.Client) toolutil.ActionRoute {
	return toolutil.RouteAction(client, List).
		WithMemberNeeds(returnedFieldNeeds()).
		WithMemberNeeds(toolutil.WorkItemSortNeeds()).
		WithMemberNeeds(toolutil.ValueNeeds("types[]", paidIssueTypes)).
		WithMemberNeeds(toolutil.ValueNeeds("not_types[]", paidIssueTypes))
}

// paidIssueTypes are the values of [issueTypeValues] a license pays for, each
// with its tier: epics are Premium, and requirements, test cases, objectives
// and key results Ultimate. Without the license no work item is of the type
// (ee/app/models/work_items/types_framework/system_defined/definitions and
// ee/app/models/gitlab_subscriptions/features.rb at v19.7.0-ee).
var paidIssueTypes = map[string]string{
	"EPIC": "premium", "KEY_RESULT": "ultimate", "OBJECTIVE": "ultimate",
	"REQUIREMENT": "ultimate", "TEST_CASE": "ultimate",
}

// typeNameNeeds says which types the type list can be asked for by name on an
// Enterprise Edition alone. That edition defines the types of [paidIssueTypes]
// whatever its license, and with only_available false GitLab looks the name up
// without asking for one (app/finders/work_items/types_finder.rb and
// ee/app/models/work_items/types_framework/system_defined/definitions at
// v19.7.0-ee). Community Edition defines none of them.
func typeNameNeeds() map[string]string {
	needs := make(map[string]string, len(paidIssueTypes))
	for value := range paidIssueTypes {
		needs[value] = toolutil.NeedsEnterpriseBuild
	}
	return toolutil.ValueNeeds("name", needs)
}

// linkTypeNeeds says which types of a new work item's links a license pays
// for: GitLab offers the blocking ones where it has the blocked_work_items
// feature, and refuses them with an error elsewhere
// (ee/app/services/ee/work_items/related_work_item_links/create_service.rb at
// v19.7.0-ee).
func linkTypeNeeds() map[string]string {
	return toolutil.ValueNeeds("linked_items.link_type", map[string]string{"BLOCKED_BY": "premium", "BLOCKS": "premium"})
}

// deleteOutput adapts the void [Delete] handler into the catalog DeleteOutput contract
// so it composes with [toolutil.DestructiveAction] and surfaces a confirmation message.
func deleteOutput(ctx context.Context, client *gitlabclient.Client, input DeleteInput) (toolutil.DeleteOutput, error) {
	if err := Delete(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult(fmt.Sprintf("work item #%d from %s", input.IID, input.FullPath))
	return out, nil
}

// workItemReadSpec builds the canonical read-only spec for a work item tool. The
// work-item-types list tool gets richer description, aliases, and related actions
// because it is the entry point for discovering type IDs required by create.
func workItemReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	opts := workItemOptions(individualTool)
	switch individualTool {
	case "gitlab_get_work_item":
		opts.Usage = "Get one exact work item by namespace full_path plus work_item_iid. Use this after list/search results or when the prompt already names a concrete work item number. Prefer " + actionWorkItemGet + " over " + actionWorkItemList + " when the target is already known. include adds widgets the answer leaves out, such as time_tracking, development (its merge requests and branches), custom_fields, severity or the first notes. GitLab limits what one query may ask for, so name the ones the prompt needs rather than all of them."
		opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.WorkItemIncludeOverride(toolutil.WorkItemFeatureNames())}
		opts.Aliases = []string{"get work item", "show work item details", "fetch work item by iid", individualTool}
		opts.RelatedActions = []string{actionWorkItemList, actionWorkItemUpdate, actionWorkItemDelete}
		opts.IndividualTool.Description = "Get a single work item by namespace path and IID. Returns: id, iid, type, state, status, title, description, author, assignees, labels, linked items, parent and child work items, milestone, iteration, weight, health status, color, start and due dates, confidentiality, timestamps, and web URL, and under features the widgets include names. Experimental. See also: gitlab_list_work_items, gitlab_update_work_item, gitlab_delete_work_item."
	case "gitlab_list_work_items":
		opts.Usage = "List work items in one project or group namespace. Use filters such as state, search, types, author_username, assignee_usernames, label_name, milestone_title, iteration_id, weight, health_status_filter, the closed/created/due/updated date ranges, confidential, sort, include_ancestors/descendants, and cursor pagination when the prompt asks for matching work items in a known namespace. A not_ filter leaves out what it matches, an or_ filter matches any of its values where the plain one asks for all, relative_date_filters counts dates from today, and timeframe matches the items of a group whose dates overlap a period. A type or a status the namespace defines is filtered by work_item_type_ids and by status_name. The ids, parent_ids, iteration_id and iteration_cadence_id filters take full global IDs (gid://gitlab/WorkItem/123), while iids takes the plain numbers shown in the UI and crm_contact_id and crm_organization_id take plain numeric ids as strings, never the gid:// form. returned_fields is not a filter: it names the fields of each matching work item the query asks for, so a listing that only needs iid and title can say so and pay for nothing else. Pages in both directions: first with after walks forward, last with before walks back from a start cursor."
		opts.Aliases = []string{"list work items", "find work items in namespace", "show open work items", individualTool}
		opts.RelatedActions = []string{actionWorkItemGet, actionWorkItemCreate, actionWorkItemTypeList}
		opts.IndividualTool.Description = "List work items in a project or group namespace with filtering and cursor pagination. Returns: matching work items with type, state, title, author, assignees, labels, linked items, parent and child work items, milestone, start and due dates, timestamps, and the cursors for the next and previous pages. On Premium and Ultimate instances the status, weight, health status, iteration and color of each item come back too. returned_fields narrows that set to the fields named, which shrinks a large page without changing which work items match. Pages in both directions: first with after walks forward, last with before walks back. Experimental. See also: gitlab_get_work_item, gitlab_create_work_item, gitlab_list_work_item_types."
		opts.InputSchemaOverrides = workItemListEnumOverrides()
	case "gitlab_list_work_item_types":
		opts.Usage = "List available work item types (system-defined and custom) for a project or group namespace. Supports filtering by name and availability, with cursor-based pagination. Returns: type definitions with id, name, and enabled status. Experimental: the Work Items API may introduce breaking changes between minor versions."
		opts.Aliases = []string{"list work item types", "show work item types", "find work item types", individualTool}
		opts.RelatedActions = []string{actionWorkItemList, actionWorkItemCreate, actionWorkItemConvert}
		opts.IndividualTool.Description = "List work item types for a namespace. Returns: id, name, and enabled flag for each type. Supports name filter, only_available flag, and cursor pagination. Experimental. See also: gitlab_list_work_items, gitlab_create_work_item."
		opts.InputSchemaOverrides = workItemTypeListEnumOverrides()
	}
	return toolutil.NewReadActionSpec(name, route, opts)
}

// workItemCreateSpec builds the canonical create spec for a work item tool.
func workItemCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	opts := workItemOptions(individualTool)
	opts.Usage = "Create a new work item under a project or group namespace. Provide full_path, a work_item_type_id (discover with " + actionWorkItemTypeList + "), and a title. Add description, confidential, assignee_ids, milestone_id, label_ids, crm_contact_ids, parent_id, iteration_id, weight, health_status, status, status_name, color, dates, create_source, linked_items, custom_fields, severity, escalation_status, agent_plan, or development only when requested. discussions_to_resolve and vulnerability_id open the item for the threads of a merge request or for a vulnerability. GitLab refuses a field the type has no widget for, such as severity outside an incident. status takes one of the five default statuses and status_name any status of the namespace by its name, and the two are refused together. parent_id creates the item already under its parent, which otherwise takes a create followed by an update."
	opts.Aliases = []string{"create work item", "open new work item", "add epic or task", individualTool}
	opts.RelatedActions = []string{actionWorkItemGet, actionWorkItemList, actionWorkItemTypeList}
	opts.IndividualTool.Description = "Create a new work item under a namespace. Returns: the created work item with id, iid, type, state, title, description, assignees, labels, linked items, parent and child work items, milestone, iteration, weight, health status, color, start and due dates, and web URL. Experimental. See also: gitlab_get_work_item, gitlab_list_work_items, gitlab_list_work_item_types."
	opts.InputSchemaOverrides = workItemCreateEnumOverrides()
	return toolutil.NewCreateActionSpec(name, route, opts)
}

// workItemUpdateSpec builds the canonical update spec for a work item tool. It
// is additive although most of its fields set a value: a repeated call logs the
// time of timelog again and flips a reaction award_emoji toggled, and the one
// hint covers every call of the action.
func workItemUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	opts := workItemOptions(individualTool)
	opts.Usage = "Update an existing work item's fields, status, labels, or hierarchy. Provide full_path plus work_item_iid. Set state_event to CLOSE or REOPEN to change state, and supply only the widget-supported fields you want to change. status takes one of the five default statuses and status_name any status of the namespace by its name, and the two are refused together. Send the lock_version " + actionWorkItemGet + " returned to have GitLab 19.7 or later refuse a title or description somebody else changed after that read. The type is changed with " + actionWorkItemConvert + ". Set custom_fields one entry per field, log time with timelog and set the estimate with time_estimate, react with award_emoji, change the user's to-dos with current_user_todos and notifications with subscribed, and lock comments with discussion_locked. severity and escalation_status belong to an incident, progress to an objective or a key result, and verification_status to a requirement. To remove a value, send 0 for milestone_id, parent_id or iteration_id, an empty string for start_date, due_date or description, and clear_health_status true for the health status, which is refused beside health_status. parent_id 0 takes the item out of its parent and requires confirm=true (or an approved elicitation prompt). assignee_ids and crm_contact_ids replace the whole list: send an empty array to remove every entry, and omit the field to leave it untouched. crm_contacts_operation_mode APPEND or REMOVE adds or takes away only the contacts named. An ID of 0 or below in either list is refused before any request. An empty assignee_ids, unless the item has no assignees, and an empty crm_contact_ids always, require confirm=true (or an approved elicitation prompt)."
	opts.Aliases = []string{"update work item", "edit work item fields", "close or reopen work item", individualTool}
	opts.RelatedActions = []string{actionWorkItemGet, actionWorkItemConvert, actionWorkItemDelete, actionWorkItemList}
	opts.IndividualTool.Description = "Update an existing work item by namespace path and IID. Returns: the updated work item with id, iid, type, state, status, title, description, assignees, labels, linked items, parent and child work items, milestone, iteration, weight, health status, color, start and due dates, and web URL. Experimental. See also: gitlab_get_work_item, gitlab_delete_work_item, gitlab_list_work_items."
	opts.InputSchemaOverrides = workItemUpdateEnumOverrides()
	return toolutil.NewAdditiveActionSpec(name, route, opts)
}

// workItemConvertSpec builds the canonical spec for a work item's change of
// type. It is an update, since the item keeps its ID, its IID and its notes,
// and a destructive one, since GitLab removes the values the new type has no
// widget for and converting back does not bring them back.
func workItemConvertSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	opts := workItemOptions(individualTool)
	opts.Usage = "Change the type of an existing work item, such as an issue into a task or an incident. Provide full_path, work_item_iid and the work_item_type_id to convert to (discover with " + actionWorkItemTypeList + " for the same full_path). The item keeps its IID, title and discussions. GitLab removes the values the new type has no widget for, such as a milestone, assignees or a weight, and converting back does not restore them, so it requires confirm=true (or an approved elicitation prompt). Some types cannot be converted to, and the token's user has to be allowed to create items of the new type."
	opts.Aliases = []string{"convert work item", "change work item type", "turn issue into task", individualTool}
	opts.RelatedActions = []string{actionWorkItemTypeList, actionWorkItemGet, actionWorkItemUpdate}
	opts.IndividualTool.Description = "Change the type of a work item by namespace path and IID. Returns: the work item with id, iid, its new type, state, title, web URL and lock version. Values the new type has no widget for are removed. Experimental. See also: gitlab_list_work_item_types, gitlab_get_work_item, gitlab_update_work_item."
	opts.Destructive = true
	return toolutil.NewUpdateActionSpec(name, route, opts)
}

// workItemDeleteSpec builds the canonical destructive delete spec for a work item tool.
func workItemDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	opts := workItemOptions(individualTool)
	opts.Usage = "Permanently delete a work item by namespace full_path plus work_item_iid. Deletion is irreversible. Only the author or a Maintainer/Owner can delete, and some work item types are protected."
	opts.Aliases = []string{"delete work item", "remove work item permanently", "destroy work item", individualTool}
	opts.RelatedActions = []string{actionWorkItemGet, actionWorkItemUpdate}
	opts.IndividualTool.Description = "Delete a work item permanently by namespace path and IID. Returns: a success confirmation naming the work item and namespace. Experimental. See also: gitlab_get_work_item, gitlab_update_work_item."
	return toolutil.NewDeleteActionSpec(name, route, opts)
}

func workItemOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute workitems domain action.", Tags: []string{"issue", "work_item"},
		OpenWorld:      true,
		OwnerPackage:   "workitems",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
}

// workItemListEnumOverrides constrains the enum-valued and wildcard filters on
// the work item list action. The state field maps to IssuableState in the
// GraphQL query; the three values below are the safe, stable subset documented
// for work items.
//
// The sort override is not decoration. Without it, toolutil.canonicalParamEnums
// injects the REST-wide [asc, desc] pair, and this action's sort is a GraphQL
// WorkItemSort (client-go workitems.go:732 declares the variable with that
// type), which holds no such value. The published schema and GitLab then
// disagree in both directions: every value the server would accept GitLab
// refuses, and every value GitLab accepts the server refuses before the request
// is built, since go-sdk validates arguments against the published schema. It
// is the same defect the vulnerability, security finding and CI catalog sorts
// carried, and it survives here only because it is reached through client-go
// rather than through one of this repository's own documents.
//
// That injection reaches the property literally named sort and no other, so the
// seven wildcard and enum filters below are not exposed to it. They are
// published for the plainer reason: each is a GraphQL enum GitLab matches case
// sensitively, a model guessing "none" or "any" is refused before anything
// executes, and the refusal names nothing the caller can act on. The health
// status filter deliberately does not reuse the create and update
// health_status list: HealthStatusFilter carries ANY and NONE on top of the
// three HealthStatus values.
//
// GitLab API docs: https://docs.gitlab.com/api/graphql/reference/#workitemsort
func workItemListEnumOverrides() []toolutil.InputSchemaOverride {
	overrides := []toolutil.InputSchemaOverride{
		toolutil.SchemaPropertyOverride("state", map[string]any{
			"enum": []any{"opened", "closed", "all"},
		}),
		toolutil.SchemaPropertyOverride("sort", map[string]any{"enum": workItemSortValues}),
		toolutil.SchemaPropertyOverride("types", map[string]any{
			"items": map[string]any{"type": "string", "enum": issueTypeValues},
		}),
		toolutil.SchemaPropertyOverride("in", map[string]any{
			"items": map[string]any{"type": "string", "enum": []any{"DESCRIPTION", "TITLE"}},
		}),
		toolutil.SchemaEnumOverride("assignee_wildcard_id", "ANY", "ME", "NONE"),
		toolutil.SchemaEnumOverride("health_status_filter", "ANY", "NONE", "atRisk", "needsAttention", "onTrack"),
		toolutil.SchemaEnumOverride("iteration_wildcard_id", "ANY", "CURRENT", "NONE"),
		toolutil.SchemaEnumOverride("milestone_wildcard_id", "ANY", "NONE", "STARTED", "UPCOMING"),
		toolutil.SchemaEnumOverride("release_tag_wildcard_id", "ANY", "NONE"),
		toolutil.SchemaEnumOverride("subscribed", "EXPLICITLY_SUBSCRIBED", "EXPLICITLY_UNSUBSCRIBED"),
		toolutil.SchemaEnumOverride("weight_wildcard_id", "ANY", "NONE"),
		toolutil.SchemaPropertyOverride("returned_fields", map[string]any{
			"items": map[string]any{"type": "string", "enum": workItemReturnedFieldValues()},
		}),
	}
	return slices.Concat(overrides, workItemTimeFilterFormatOverrides(), filterOverrides())
}

// workItemReturnedFieldValues is the closed set of field names
// [gl.ListWorkItemsOptions.ReturnedFields] accepts.
//
// It is read out of client-go rather than written down here so the published
// enum tracks the SDK: client-go refuses a name outside its own registry
// before the request is built, and a hand-copied list would drift into
// advertising a name that refusal rejects. The five Enterprise names are among
// them, and the catalog of an instance that does not have one leaves it out
// ([returnedFieldNeeds]).
func workItemReturnedFieldValues() []any {
	names := append(gl.WorkItemDefaultListFields(), toolutil.EnterpriseWorkItemFields()...)
	slices.Sort(names)
	values := make([]any, len(names))
	for i, name := range names {
		values[i] = name
	}
	return values
}

// paidReturnedFields are the fields of [toolutil.EnterpriseWorkItemFields], each
// with the license that fills it, which is the one its field of [WorkItemItem]
// is tagged with. Community Edition refuses the whole list over one, and an
// Enterprise Edition instance without the license answers it empty.
var paidReturnedFields = map[string]string{
	"color": "premium", "healthStatus": "ultimate", "iteration": "premium", "status": "premium", "weight": "premium",
}

// returnedFieldNeeds says it by the path of each value in returned_fields, for
// [toolutil.ActionRoute.WithMemberNeeds].
func returnedFieldNeeds() map[string]string {
	needs := make(map[string]string, len(paidReturnedFields))
	for name, tier := range paidReturnedFields {
		needs[toolutil.ListValuePath("returned_fields", name)] = tier
	}
	return needs
}

// workItemTimeFilterFormatOverrides publishes the date-time format on the four
// time filters toolutil.canonicalParamFormats does not know.
//
// It knows created_after, created_before, updated_after and updated_before by
// name and injects the format into them centrally. Without these four the
// other half of one filter set would publish no format at all, and one input
// struct would advertise eight sibling filters as two different things while
// the handler parses all eight the same way.
func workItemTimeFilterFormatOverrides() []toolutil.InputSchemaOverride {
	names := []string{"closed_after", "closed_before", "due_after", "due_before"}
	overrides := make([]toolutil.InputSchemaOverride, 0, len(names))
	for _, name := range names {
		overrides = append(overrides, toolutil.SchemaFormatOverride(name, "date-time"))
	}
	return overrides
}

// issueTypeValues is the IssueType GraphQL enum, which the types filter and the
// work item type list's name filter both reach.
//
// It is published because "Filter by work item types" told a model nothing, and
// the natural guesses (Issue, issue) are ones GitLab refuses outright: the
// enum is case sensitive and the request fails validation before execution, so
// the caller was told the namespace had no matching work items. The handlers
// uppercase what they are given as well, so a caller who learned the old
// spelling keeps working.
//
// GitLab API docs: https://docs.gitlab.com/api/graphql/reference/#issuetype
var issueTypeValues = []any{
	"EPIC", "INCIDENT", "ISSUE", "KEY_RESULT",
	"OBJECTIVE", "REQUIREMENT", "TASK", "TEST_CASE", "TICKET",
}

// workItemTypeListEnumOverrides constrains the name filter on the work item
// type list action to the same IssueType enum.
func workItemTypeListEnumOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		toolutil.SchemaPropertyOverride("name", map[string]any{"enum": issueTypeValues}),
	}
}

// workItemSortValues is the WorkItemSort GraphQL enum. The deprecated lowercase
// aliases GitLab renamed in 13.5 (created_asc and friends) are deliberately
// left out: they still work, and offering both spellings would double the list
// for nothing.
var workItemSortValues = []any{
	"BLOCKING_ISSUES_ASC", "BLOCKING_ISSUES_DESC",
	"CLOSED_AT_ASC", "CLOSED_AT_DESC",
	"CREATED_ASC", "CREATED_DESC",
	"DUE_DATE_ASC", "DUE_DATE_DESC",
	"ESCALATION_STATUS_ASC", "ESCALATION_STATUS_DESC",
	"HEALTH_STATUS_ASC", "HEALTH_STATUS_DESC",
	"LABEL_PRIORITY_ASC", "LABEL_PRIORITY_DESC",
	"MILESTONE_DUE_ASC", "MILESTONE_DUE_DESC",
	"POPULARITY_ASC", "POPULARITY_DESC",
	"PRIORITY_ASC", "PRIORITY_DESC",
	"RELATIVE_POSITION_ASC",
	"SEVERITY_ASC", "SEVERITY_DESC",
	"START_DATE_ASC", "START_DATE_DESC",
	"STATUS_ASC", "STATUS_DESC",
	"TITLE_ASC", "TITLE_DESC",
	"UPDATED_ASC", "UPDATED_DESC",
	"WEIGHT_ASC", "WEIGHT_DESC",
}

// workItemCreateEnumOverrides constrains health_status and the nested
// linked_items.link_type on the work item create action.
// health_status values: GraphQL HealthStatus enum (client-go work_items.go:747).
// link_type values: SDK comment on CreateWorkItemOptionsLinkedItems.LinkType.
func workItemCreateEnumOverrides() []toolutil.InputSchemaOverride {
	return append([]toolutil.InputSchemaOverride{
		toolutil.SchemaPropertyOverride("health_status", map[string]any{
			"enum": []any{"onTrack", "needsAttention", "atRisk"},
		}),
		toolutil.SchemaPropertyOverride("linked_items.link_type", map[string]any{
			"enum": []any{"BLOCKED_BY", "BLOCKS", "RELATED"},
		}),
		// Unknown values would otherwise be forwarded verbatim as a status GID
		// and rejected by GitLab with an opaque 400.
		toolutil.WorkItemStatusOverride(),
		// created_at is a full timestamp, unlike the two date-only fields
		// beside it, and is not one of the names toolutil knows centrally.
		toolutil.SchemaFormatOverride("created_at", "date-time"),
	}, createWidgetOverrides()...)
}

// workItemUpdateEnumOverrides constrains state_event, health_status, and
// status on the work item update action. state_event values come from
// WorkItemStateEvent SDK constants. health_status from the GraphQL HealthStatus
// enum. It listed the empty string that removed the health status (issue
// 1303) until clear_health_status took that over, since Gemini refuses an
// empty string in an enum and with it every request carrying the tool (issue
// 1508). status from the names toolutil.WorkItemStatusGID reads.
func workItemUpdateEnumOverrides() []toolutil.InputSchemaOverride {
	return append([]toolutil.InputSchemaOverride{
		toolutil.SchemaPropertyOverride("state_event", map[string]any{
			"enum": []any{"CLOSE", "REOPEN"},
		}),
		toolutil.SchemaPropertyOverride("health_status", map[string]any{
			"enum": []any{"onTrack", "needsAttention", "atRisk"},
		}),
		toolutil.WorkItemStatusOverride(),
	}, updateWidgetOverrides()...)
}
