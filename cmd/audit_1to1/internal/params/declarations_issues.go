// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

import "slices"

// issuesDeclarations answers the findings of lot L06 of issue 1599, on the
// routes the actions of issues, issuestatistics, the note and discussion
// packages, workitemrelations, workitemchildren, awardemoji and
// resourceevents reach. paramDeclarations appends it after its own rows, in
// the order lotDeclarations names the lots.
func issuesDeclarations() []paramDeclaration {
	// Reasons shared by more than one declaration, local so the coverage
	// profile, which marks function bodies only, sees them. Every GitLab path
	// and line is read at v19.6.1-ee unless its reason names 19.7, and every
	// client-go struct at v3.73.0.
	const (
		reasonIssueListFilters = "ListIssuesOptions, ListGroupIssuesOptions and ListProjectIssuesOptions lack these filters, " +
			"which lib/api/issues.rb declares through issues_params and issues_stats_params (the EE ones through " +
			"ee/lib/ee/api/helpers/issues_helpers.rb) and IssuableFinder and EE::IssuesFinder apply"
		reasonIssueCreate = "CreateIssueOptions lacks add_labels, remove_labels and discussion_locked, which lib/api/issues.rb:135-140 " +
			"declares in issue_params for the create as for the update and Issues::CreateService applies, at v19.7.0-ee"
		reasonIssueEpicIID = "ee/lib/ee/api/helpers/issues_helpers.rb:13-14 declares epic_iid as the deprecated way to name an issue's epic, " +
			"scheduled for removal in API v5 and mutually exclusive with epic_id, which issue.create and issue.update offer " +
			"(CreateIssueOptions.EpicID, UpdateIssueOptions.EpicID)"
		reasonIssueUpdateCreatedAt = "lib/api/issues.rb:419 names created_at only in at_least_one_of " +
			"(Helpers::IssuesHelpers.update_params_at_least_one_of, lib/api/helpers/issues_helpers.rb:32), which puts it among " +
			"the route's params, while the update's params block declares no created_at, so declared_params never carries it to " +
			"Issues::UpdateService and an update applies none"
		reasonIssueStatistics = "GetIssuesStatisticsOptions, GetGroupIssuesStatisticsOptions and GetProjectIssuesStatisticsOptions " +
			"lack these filters, which lib/api/issues.rb declares through issues_stats_params (the EE ones through " +
			"ee/lib/ee/api/helpers/issues_helpers.rb:15-46) and issues_statistics applies through the issues finder, at v19.7.0-ee"
		reasonNotesActivityFilter = "ListIssueNotesOptions, ListMergeRequestNotesOptions and ListSnippetNotesOptions lack activity_filter, " +
			"which lib/api/notes.rb:80 declares on the list of every noteable and applies with with_notes_filter " +
			"(lib/api/notes.rb:112-113), at v19.7.0-ee"
		reasonNoteConfidential = "lib/api/notes.rb:158 declares confidential on the creation of a note as the deprecated name of internal " +
			"and reads internal: params[:internal] || params[:confidential] (lib/api/notes.rb:177); the action offers internal " +
			"(CreateIssueNoteOptions.Internal, CreateMergeRequestNoteOptions.Internal)"
		reasonNoteConfidentialUpdate = "lib/api/notes.rb:203 declares confidential on the update of a note as a deprecated flag that " +
			"cannot change anything: Note#ensure_confidentiality_not_changed (app/models/note.rb:959) refuses any change of it " +
			"on a saved note, so the update applies none"
		reasonSnippetNoteInternal = "app/models/note.rb:987-1003 refuses an internal note on a noteable that is neither an issuable nor " +
			"a wiki page (noteable_can_have_confidential_note?), and a snippet is neither, so a snippet note GitLab saves " +
			"is never internal whichever of internal and its deprecated name confidential is sent"
		reasonDiffHeadSHA = "lib/api/notes.rb:161 declares merge_request_diff_head_sha for every noteable, and only the /merge quick " +
			"action reads it (Notes::CreateService#quick_action_options, lib/gitlab/quick_actions/merge_request_actions.rb, " +
			"types MergeRequest), which an issue's or a snippet's note never runs, so the creation applies none"
		reasonNotResolvable = "lib/api/discussions.rb:279 declares resolved on the update of a discussion note of every noteable, and " +
			"resolve_note (lib/api/helpers/notes_helpers.rb:77) answers 400 Note is not resolvable unless the note's " +
			"noteable is one of Noteable.resolvable_types (app/models/concerns/noteable.rb:19-21 and its EE override), " +
			"which name neither a commit nor a snippet, so the update can never apply it"
		reasonIssueDiscussionResolved = "UpdateIssueDiscussionNoteOptions lacks resolved, which lib/api/discussions.rb:273 declares on the " +
			"update of a discussion note and resolve_note applies to an issue's note (Issue is among Noteable.resolvable_types), " +
			"at v19.7.0-ee"
		reasonImagePosition = "NotePosition lacks height, width, x and y, the position of a note on an image diff, which " +
			"lib/api/discussions.rb:123-126 declares under position for a commit's discussion"
	)
	declared := []paramDeclaration{}
	add := func(category, reason, route string, params ...string) {
		for _, param := range params {
			declared = append(declared, paramDeclaration{Route: route, Param: param, Category: category, Reason: reason})
		}
	}
	listFilters := []string{
		"closed_by_id", "epic_id", "health_status", "iteration_title", "milestone_id", "not[iids]", "not[iteration_id]",
		"not[iteration_title]", "not[milestone_id]", "not[weight]", "weight",
	}
	// lib/api/issues.rb declares non_archived on the global and the group
	// list alone.
	add(categoryUpstream, reasonIssueListFilters, "GET /issues", slices.Concat(listFilters, []string{"non_archived"})...)
	add(categoryUpstream, reasonIssueListFilters, "GET /groups/:id/issues", slices.Concat(listFilters, []string{"non_archived"})...)
	add(categoryUpstream, reasonIssueListFilters, "GET /projects/:id/issues", listFilters...)
	declared = append(declared, awaiting("POST /projects/:id/issues", reasonIssueCreate, "add_labels", "discussion_locked", "remove_labels")...)
	add(categoryDeprecatedAlias, reasonIssueEpicIID, "POST /projects/:id/issues", "epic_iid")
	add(categoryDeprecatedAlias, reasonIssueEpicIID, "PUT /projects/:id/issues/:issue_iid", "epic_iid")
	add(categoryDeclaredNotApplied, reasonIssueUpdateCreatedAt, "PUT /projects/:id/issues/:issue_iid", "created_at")
	statistics := []string{
		"epic_id", "health_status", "iteration_id", "iteration_title", "milestone_id", "weight",
		"not[assignee_id]", "not[assignee_username]", "not[author_id]", "not[author_username]", "not[iids]",
		"not[iteration_id]", "not[iteration_title]", "not[labels]", "not[milestone]", "not[milestone_id]", "not[weight]",
	}
	declared = append(declared, awaiting("GET /issues_statistics", reasonIssueStatistics, statistics...)...)
	// GetIssuesStatisticsOptions models in; the group's and the project's
	// options do not.
	declared = append(declared, awaiting("GET /groups/:id/issues_statistics", reasonIssueStatistics, slices.Concat(statistics, []string{"in"})...)...)
	declared = append(declared, awaiting("GET /projects/:id/issues_statistics", reasonIssueStatistics, slices.Concat(statistics, []string{"in"})...)...)
	for _, route := range []string{"GET /issues_statistics", "GET /groups/:id/issues_statistics", "GET /projects/:id/issues_statistics"} {
		declared = append(declared, awaiting(route,
			"client-go's GetIssuesStatisticsOptions, GetGroupIssuesStatisticsOptions and GetProjectIssuesStatisticsOptions write "+
				"assignee_username as the bare key once per username, of which lib/api/issues.rb reads the last, at v19.7.0-ee",
			"assignee_username")...)
	}
	for _, noteable := range []string{"issues", "merge_requests", "snippets"} {
		notes := "/projects/:id/" + noteable + "/:noteable_id/notes"
		declared = append(declared, awaiting("GET "+notes, reasonNotesActivityFilter, "activity_filter")...)
		add(categoryDeclaredNotApplied, reasonNoteConfidentialUpdate, "PUT "+notes+"/:note_id", "confidential")
	}
	add(categoryDeprecatedAlias, reasonNoteConfidential, "POST /projects/:id/issues/:noteable_id/notes", "confidential")
	add(categoryDeprecatedAlias, reasonNoteConfidential, "POST /projects/:id/merge_requests/:noteable_id/notes", "confidential")
	add(categoryDeclaredNotApplied, reasonSnippetNoteInternal, "POST /projects/:id/snippets/:noteable_id/notes", "confidential", "internal")
	add(categoryDeclaredNotApplied, reasonDiffHeadSHA, "POST /projects/:id/issues/:noteable_id/notes", "merge_request_diff_head_sha")
	add(categoryDeclaredNotApplied, reasonDiffHeadSHA, "POST /projects/:id/snippets/:noteable_id/notes", "merge_request_diff_head_sha")
	add(categoryDeclaredNotApplied, reasonNotResolvable,
		"PUT /projects/:id/repository/commits/:noteable_id/discussions/:discussion_id/notes/:note_id", "resolved")
	add(categoryDeclaredNotApplied, reasonNotResolvable,
		"PUT /projects/:id/snippets/:noteable_id/discussions/:discussion_id/notes/:note_id", "resolved")
	declared = append(declared, awaiting("PUT /projects/:id/issues/:noteable_id/discussions/:discussion_id/notes/:note_id",
		reasonIssueDiscussionResolved, "resolved")...)
	return append(declared, awaiting("POST /projects/:id/repository/commits/:noteable_id/discussions", reasonImagePosition,
		"position[height]", "position[width]", "position[x]", "position[y]")...)
}
