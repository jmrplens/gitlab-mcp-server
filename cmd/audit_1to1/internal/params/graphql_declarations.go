// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// The routes the declarations below share: the work item routes GitLab
// mounts under a group, a project and a namespace, and a group's epic routes.
const (
	routeWorkItemList     = "GET /*/*/-/work_items"
	routeWorkItemCreate   = "POST /*/*/-/work_items"
	routeWorkItemGet      = "GET /*/*/-/work_items/:work_item_iid"
	routeWorkItemUpdate   = "PATCH /*/*/-/work_items/:work_item_iid"
	routeWorkItemChildren = "GET /groups/:id/-/work_items/:work_item_iid/children"
	routeWorkItemNotes    = "GET /groups/:id/-/work_items/:work_item_iid/notes"
	routeWorkItemThreads  = "GET /groups/:id/-/work_items/:work_item_iid/discussions"
	routeEpicCreate       = "POST /groups/:id/(-/)epics"
	routeEpicUpdate       = "PUT /groups/:id/(-/)epics/:epic_iid"
	routeEpicList         = "GET /groups/:id/-/epics"
	routeEpicNotes        = "GET /groups/:id/epics/:noteable_id/notes"
	routeEpicNoteCreate   = "POST /groups/:id/epics/:noteable_id/notes"
	routeFindings         = "GET /projects/:id/vulnerability_findings"
)

// coverRows collects declarations, one per param.
type coverRows []coverDeclaration

// add appends one declaration of a category for each param.
func (r *coverRows) add(category, route, names, reason string, params ...string) {
	for _, param := range params {
		*r = append(*r, coverDeclaration{Route: route, Param: param, Category: category, Names: names, Reason: reason})
	}
}

// addContainer appends the declaration of a container and says how many params
// it holds on each route, zero for a row of a mixed table that names a param
// itself.
func (r *coverRows) addContainer(category, route, names, reason, container string, holds int) {
	*r = append(*r, coverDeclaration{Route: route, Param: container, Category: category, Names: names, Reason: reason, Holds: holds})
}

// coverDeclarations is every param of a route an action answers over GraphQL
// that no input of the action offers by its name.
func coverDeclarations() []coverDeclaration {
	var rows coverRows
	coverPagination(&rows)
	coverEpics(&rows)
	coverNotes(&rows)
	coverWorkItemReads(&rows)
	coverWorkItemWrites(&rows)
	rows.add(coverOfferedAs, routeFindings, "pipeline_iid",
		"Project.pipeline finds the pipeline by its iid, where the route takes its ID", "pipeline_id")
	rows.add(coverOfferedAs, routeFindings, "state",
		"the route's scope leaves the dismissed findings out unless it is all, and state names the states wanted", "scope")
	return rows
}

// coverPagination declares the page params of the lists: REST pages by number
// or by a cursor of its own, and a GraphQL connection by first and after.
func coverPagination(rows *coverRows) {
	const (
		reasonFirst = "first is how many items of a GraphQL connection a page holds"
		reasonAfter = "after is the cursor a GraphQL connection is paged by, which has no page number"
	)
	for _, route := range []string{
		"GET /groups/:id/-/epics/:epic_iid/issues", "GET /groups/:id/epics/:epic_iid/issues",
		"GET /groups/:id/epics/:noteable_id/discussions", routeEpicNotes,
		"GET /projects/:id/vulnerabilities", routeFindings,
	} {
		rows.add(coverOfferedAs, route, "first", reasonFirst, "per_page")
		rows.add(coverOfferedAs, route, "after", reasonAfter, "page")
	}
	for _, route := range []string{routeWorkItemList, routeWorkItemChildren, routeWorkItemNotes, routeWorkItemThreads} {
		rows.add(coverOfferedAs, route, "first", reasonFirst, "per_page")
		rows.add(coverOfferedAs, route, "after", reasonAfter, "cursor")
	}
	rows.add(coverNotApplied, routeWorkItemThreads+"/:discussion_id/notes", "",
		"the pair pages the thread's notes, and group.epic_discussion_get reads every page of them and answers the thread whole",
		"cursor", "per_page")
	rows.add(coverNotApplied, "PUT /groups/:id/(-/)epics/:epic_iid/issues/:epic_issue_id", "",
		"the pair pages the list of the epic's issues the route answers a move with (ee/lib/api/epic_issues.rb, at v19.7.0-ee), "+
			"and group.epic_issue_update answers the item it moved", "page", "per_page")
}

// coverEpics declares the params of a group's epic routes.
func coverEpics(rows *coverRows) {
	const (
		reasonGroups = "Namespace.workItems spells the switch without the word groups"
		reasonLabels = "the labels widget takes the labels by ID"
		reasonDates  = "start_date and end_date are the deprecated names the route gives start_date_fixed and due_date_fixed, " +
			"and GitLab stores a date the dates widget is sent as the fixed one"
		reasonIsFixed = "false makes GitLab take the date from the epic's milestones and children again, which the dates widget takes as isFixed; " +
			"the epic actions send the dates alone, and GitLab stores them as fixed"
	)
	rows.add(coverOfferedAs, routeEpicList, "include_ancestors", reasonGroups, "include_ancestor_groups")
	rows.add(coverOfferedAs, routeEpicList, "include_descendants", reasonGroups, "include_descendant_groups")
	rows.add(coverOfferedAs, routeEpicList, "label_name", "Namespace.workItems takes the label names as labelName", "labels")
	rows.addContainer(coverNotOfferedYet, routeEpicList, "Namespace.workItems(not)",
		"group.epic_list takes no negated filter: client-go's ListWorkItemsOptions, which it lists through, has no field for one", "not", 3)
	for _, route := range []string{routeEpicCreate, routeEpicUpdate} {
		rows.add(coverOfferedAs, route, "start_date", reasonDates, "start_date_fixed")
		rows.add(coverOfferedAs, route, "due_date", reasonDates, "due_date_fixed", "end_date")
		rows.add(coverNotOfferedYet, route, "WorkItemWidgetStartAndDueDateUpdateInput.isFixed", reasonIsFixed, "due_date_is_fixed", "start_date_is_fixed")
	}
	rows.add(coverOfferedAs, routeEpicCreate, "label_ids", reasonLabels, "labels")
	rows.add(coverOfferedAs, routeEpicUpdate, "add_label_ids", reasonLabels, "add_labels")
	rows.add(coverOfferedAs, routeEpicUpdate, "remove_label_ids", reasonLabels, "remove_labels")
	rows.add(coverRESTOnly, routeEpicUpdate, "WorkItemWidgetLabelsUpdateInput.labelIds",
		"the route replaces every label of the epic, and the labels widget of an update adds and removes labels only", "labels")
	rows.add(coverRESTOnly, routeEpicUpdate, "WorkItemUpdateInput.updatedAt",
		"the route records a time an administrator or an owner of the group gives the update, and workItemUpdate takes none", "updated_at")
	rows.add(coverNotOfferedYet, routeEpicUpdate, "WorkItemUpdateInput.confidential",
		"group.epic_update cannot change whether an epic is confidential, which group.epic_create chooses", "confidential")
	for _, route := range []string{
		"PUT /groups/:id/(-/)epics/:epic_iid/issues/:epic_issue_id", "PUT /groups/:id/(-/)epics/:epic_iid/epics/:child_epic_id",
		"PUT /groups/:id/-/work_items/:work_item_iid/children/:child_id",
	} {
		rows.add(coverOfferedAs, route, "adjacent_id",
			"adjacent_id names the item to move beside, and relative_position whether the child goes before or after it", "move_after_id", "move_before_id")
	}
}

// coverNotes declares the params of the note and discussion routes of a
// group's epics and work items.
func coverNotes(rows *coverRows) {
	const (
		reasonCreatedAt = "the route records a time an administrator or an owner gives the note, and createNote takes none"
		reasonFilter    = "the list answers comments and system notes alike, and the argument leaves either out"
		reasonSort      = "the threads are answered oldest first, and the argument reverses them"
		reasonOrderBy   = "the route orders the notes by created_at or updated_at, and the notes widget by creation alone"
		reasonResolved  = "group.epic_discussion_resolve resolves and reopens the thread the note is in"
	)
	for _, route := range []string{
		routeEpicNoteCreate, "POST /groups/:id/epics/:noteable_id/discussions",
		"POST /groups/:id/epics/:noteable_id/discussions/:discussion_id/notes",
		"POST /groups/:id/-/work_items/:work_item_iid/notes", "POST /groups/:id/-/work_items/:work_item_iid/discussions",
		"POST /groups/:id/-/work_items/:work_item_iid/discussions/:discussion_id/notes",
	} {
		rows.add(coverRESTOnly, route, "CreateNoteInput.createdAt", reasonCreatedAt, "created_at")
	}
	for _, route := range []string{routeEpicNotes, routeWorkItemNotes, routeWorkItemThreads} {
		rows.add(coverNotOfferedYet, route, "WorkItemWidgetNotes.discussions(filter)", reasonFilter, "activity_filter")
		rows.add(coverNotOfferedYet, route, "WorkItemWidgetNotes.discussions(sort)", reasonSort, "sort")
	}
	for _, route := range []string{routeEpicNotes, routeWorkItemNotes} {
		rows.add(coverRESTOnly, route, "WorkItemWidgetNotes.discussions(orderBy)", reasonOrderBy, "order_by")
	}
	for _, route := range []string{
		"PUT /groups/:id/epics/:noteable_id/discussions/:discussion_id/notes/:note_id",
		"PUT /groups/:id/-/work_items/:work_item_iid/discussions/:discussion_id/notes/:note_id",
	} {
		rows.add(coverOfferedAs, route, "group.epic_discussion_resolve resolved", reasonResolved, "resolved")
	}
	rows.add(coverOfferedAs, routeEpicNoteCreate, "internal",
		"lib/api/notes.rb declares confidential as the deprecated name of internal and reads it only when internal is not sent, at v19.7.0-ee", "confidential")
	rows.add(coverNotApplied, routeEpicNoteCreate, "",
		"lib/api/notes.rb declares it for every noteable, and only the /merge quick action of a merge request reads it, at v19.7.0-ee", "merge_request_diff_head_sha")
	rows.add(coverNotApplied, "PUT /groups/:id/epics/:noteable_id/notes/:note_id", "",
		"lib/api/notes.rb declares confidential on the update as a deprecated flag that has to match what the note already is, at v19.7.0-ee", "confidential")
}

// The sentences the work item declarations share.
const (
	// reasonRESTShape is why no input chooses what an answer carries.
	reasonRESTShape = "fields and features choose what the REST answer carries, and the action selects every field it publishes"
	// reasonListGap closes the reason of a filter issue.work_item_list lacks.
	reasonListGap = ", which issue.work_item_list does not offer: client-go's ListWorkItemsOptions, which it lists through, has no field for it"
	// reasonWriteGap closes the reason of a widget the writes lack.
	reasonWriteGap = ", which the work item actions do not offer: client-go's CreateWorkItemOptions and UpdateWorkItemOptions have no field for it"
)

// coverWorkItemReads declares the params of the work item list and read.
func coverWorkItemReads(rows *coverRows) {
	rows.add(coverOfferedAs, routeWorkItemList, "returned_fields", "returned_fields chooses the fields of each work item", "features", "fields")
	rows.add(coverNotApplied, routeWorkItemGet, "", reasonRESTShape, "features", "fields")
	rows.add(coverNotApplied, routeWorkItemChildren, "", reasonRESTShape, "features", "fields")
	rows.add(coverNotOfferedYet, routeWorkItemChildren, "WorkItemWidgetHierarchy.children(state)",
		"group.epic_issue_list answers open and closed children alike, and the argument keeps one state", "state")
	rows.add(coverOfferedAs, routeWorkItemList, "sort", "a WorkItemSort value names the field and the direction in one (TITLE_ASC)", "order_by")
	rows.add(coverOfferedAs, routeWorkItemList, "types", "types takes the types GitLab defines by their IssueType value. A type a namespace defines "+
		"has none, and its filter is the type ID the list does not offer yet", "work_item_type_names")
	for _, filter := range []struct {
		param, argument, reason string
		// holds is how many params a filter that is a container holds.
		holds int
	}{
		{"custom_field", "customField", "filters by the value of a custom field", 4},
		{"include_archived", "includeArchived", "includes the work items of archived projects", 0},
		{"include_descendant_work_items", "includeDescendantWorkItems", "makes parent_ids match every level below a parent", 0},
		{"not", "not", "holds the negated filters", 14},
		{"or", "or", "holds the filters any of which may match", 3},
		{"parent_wildcard_id", "parentWildcardId", "filters by whether a work item has a parent", 0},
		{"progress_widget", "progressWidget", "filters by a range of progress", 2},
		{"relative_date_filters", "relativeDateFilters", "filters by dates relative to now", 16},
		{"status", "status", "filters by status", 2},
		{"timeframe", "timeframe", "filters by the period the dates of a work item overlap", 2},
		{"verification_status_widget", "verificationStatusWidget", "filters by the verification status of a requirement", 1},
		{"work_item_type_ids", "workItemTypeIds", "filters by type ID, one a namespace defines included", 0},
	} {
		rows.addContainer(coverNotOfferedYet, routeWorkItemList, "Namespace.workItems("+filter.argument+")", filter.reason+reasonListGap, filter.param, filter.holds)
	}
}

// coverWorkItemWrites declares the params of the creation and the update of a
// work item, whose REST body nests under features what the actions take at
// the top.
func coverWorkItemWrites(rows *coverRows) {
	const reasonWidget = "the action takes the value of the widget at the top of its input"
	for _, route := range []string{routeWorkItemCreate, routeWorkItemUpdate} {
		for _, widget := range []struct{ param, field string }{
			{"features[assignees][assignee_ids]", "assignee_ids"},
			{"features[color][color]", "color"},
			{"features[crm_contacts][contact_ids]", "crm_contact_ids"},
			{"features[description][description]", "description"},
			{"features[health_status][health_status]", "health_status"},
			{"features[hierarchy][parent_id]", "parent_id"},
			{"features[iteration][iteration_id]", "iteration_id"},
			{"features[milestone][milestone_id]", "milestone_id"},
			{"features[start_and_due_date][due_date]", "due_date"},
			{"features[start_and_due_date][start_date]", "start_date"},
			{"features[weight][weight]", "weight"},
		} {
			rows.add(coverOfferedAs, route, widget.field, reasonWidget, widget.param)
		}
		rows.add(coverOfferedAs, route, "status", "status names one of the five default statuses, whose IDs GitLab fixes. "+
			"A status a namespace defines is reached by its name instead, in status_name, and no input takes its ID", "features[status][status_id]")
		rows.add(coverOfferedAs, route, "work_item_type_id",
			"the type is named by its ID, which issue.work_item_type_list gives for each name", "work_item_type_name")
		rows.add(coverNotApplied, route, "", reasonRESTShape, "fields")
	}
	rows.add(coverOfferedAs, routeWorkItemCreate, "label_ids", reasonWidget, "features[labels][label_ids]")
	rows.addContainer(coverOfferedAs, routeWorkItemCreate, "linked_items", "linked_items takes the link type and the work items to link", "features[linked_items]", 2)
	rows.add(coverOfferedAs, routeWorkItemUpdate, "add_label_ids", reasonWidget, "features[labels][add_label_ids]")
	rows.add(coverOfferedAs, routeWorkItemUpdate, "remove_label_ids", reasonWidget, "features[labels][remove_label_ids]")
	rows.add(coverOfferedAs, routeWorkItemUpdate, "status_name", reasonWidget, "features[status][name]")
	for _, input := range []struct{ route, name string }{
		{routeWorkItemCreate, "WorkItemCreateInput"},
		{routeWorkItemUpdate, "WorkItemUpdateInput"},
	} {
		rows.addContainer(coverNotOfferedYet, input.route, input.name+".agentPlanWidget",
			"holds the plan an agent wrote and how ready it is"+reasonWriteGap, "features[agent_plan]", 3)
		rows.addContainer(coverNotOfferedYet, input.route, input.name+".customFieldsWidget",
			"sets the value of a custom field"+reasonWriteGap, "features[custom_fields]", 5)
	}
	for _, missing := range []struct {
		param, element, reason string
		// holds is how many params a widget holds, and zero for a row that
		// names the param itself.
		holds int
	}{
		{"confidential", "WorkItemUpdateInput.confidential", "changes whether the work item is confidential", 0},
		{"features[award_emoji]", "WorkItemUpdateInput.awardEmojiWidget", "adds, removes or toggles a reaction", 2},
		{"features[crm_contacts][operation_mode]", "WorkItemWidgetCrmContactsUpdateInput.operationMode", "adds contacts or removes them rather than replacing the list", 0},
		{"features[current_user_todos]", "WorkItemUpdateInput.currentUserTodosWidget", "adds a to-do or marks one done", 2},
		{"features[notes]", "WorkItemUpdateInput.notesWidget", "locks the discussion", 1},
		{"features[notifications]", "WorkItemUpdateInput.notificationsWidget", "subscribes the caller", 1},
		{"features[progress]", "WorkItemUpdateInput.progressWidget", "sets the progress of an objective or a key result", 3},
		{"features[time_tracking]", "WorkItemUpdateInput.timeTrackingWidget", "sets the estimate and logs time spent", 4},
		{"features[verification_status]", "WorkItemUpdateInput.verificationStatusWidget", "sets the verification status of a requirement", 1},
	} {
		rows.addContainer(coverNotOfferedYet, routeWorkItemUpdate, missing.element, missing.reason+reasonWriteGap, missing.param, missing.holds)
	}
}
