// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// searchDeclarations answers the findings of lot L11 of issue 1599, on the
// routes the actions of duo, search, notifications and orbit reach.
// paramDeclarations appends it after its own rows, in the order
// lotDeclarations names the lots.
func searchDeclarations() []paramDeclaration {
	// Reasons shared by more than one declaration. They are local so the
	// coverage profile, which marks function bodies only, sees them.
	const (
		reasonNotificationEvents = "lib/api/notification_settings.rb declares one Boolean per NotificationSetting.email_events(source) " +
			"on each of the three updates: new_release and change_reviewer_merge_request among EMAIL_EVENTS " +
			"(app/models/notification_setting.rb), approver on the account-wide and a project's update and the three " +
			"service_account_*_pipeline events on all three (EE::NotificationSetting::EMAIL_EVENTS_MAPPING, which the " +
			"account-wide update takes whole, ee/app/models/ee/notification_setting.rb, at v19.7.0-ee), and client-go's " +
			"NotificationSettingsOptions models none of them (issue 1598)"
		reasonSearchCommon = "lib/api/search.rb declares state, confidential and type (params_common) on the three search " +
			"routes, include_archived (param_archived_filter) on the global and group ones, and ee/lib/ee/api/search.rb " +
			"fields on the three and exclude_forks on the global and group ones, at v19.6.1-ee; client-go's SearchOptions " +
			"models none of them (issue 1598), so no search input can send it"
		reasonSearchMRFilters = "ee/lib/ee/api/search.rb declares the merge request filters (ee_param_mr_filters: source_branch, " +
			"target_branch, author_username, label_name and the not hash) on the global search route as on the group and " +
			"project ones, and client-go's SearchOptions models none of them (issue 1598)"
		reasonOrbitSourceType = "ee/lib/api/orbit/data.rb hands source_type to Analytics::KnowledgeGraph::SourceType.for_orbit_request " +
			"as frontend_subtype, which reads it only for a request of the GitLab UI (frontend_request?: a session CSRF token " +
			"Rails verifies) and otherwise answers dws for an ai_workflows OAuth token and rest for any other " +
			"(ee/lib/analytics/knowledge_graph/source_type.rb, at v19.6.1-ee), so a request with an access token, which is " +
			"every request this server sends, has it dropped; it labels the billing metadata of the query and nothing else"
	)
	var declared []paramDeclaration
	add := func(route, category, reason string, params ...string) {
		for _, param := range params {
			declared = append(declared, paramDeclaration{Route: route, Param: param, Category: category, Reason: reason})
		}
	}
	serviceAccountEvents := []string{"service_account_failed_pipeline", "service_account_fixed_pipeline", "service_account_success_pipeline"}
	sharedEvents := append([]string{"change_reviewer_merge_request", "new_release"}, serviceAccountEvents...)
	withApprover := append([]string{"approver"}, sharedEvents...)
	declared = append(declared, awaiting("PUT /notification_settings", reasonNotificationEvents, withApprover...)...)
	declared = append(declared, awaiting("PUT /projects/:id/notification_settings", reasonNotificationEvents, withApprover...)...)
	declared = append(declared, awaiting("PUT /groups/:id/notification_settings", reasonNotificationEvents, sharedEvents...)...)
	add("GET /search", categoryUpstream, reasonSearchCommon, "confidential", "exclude_forks", "fields", "include_archived", "state", "type")
	add("GET /groups/:id/(-/)search", categoryUpstream, reasonSearchCommon, "confidential", "exclude_forks", "fields", "include_archived", "state", "type")
	add("GET /projects/:id/(-/)search", categoryUpstream, reasonSearchCommon, "confidential", "fields", "state", "type")
	// The negations stand as the one container they sit under.
	add("GET /search", categoryUpstream, reasonSearchMRFilters, "author_username", "label_name", "not", "source_branch", "target_branch")
	add("POST /orbit/query", categoryDeclaredNotApplied, reasonOrbitSourceType, "source_type")
	add("POST /orbit/query/:name", categoryDeclaredNotApplied, reasonOrbitSourceType, "source_type")
	return declared
}
