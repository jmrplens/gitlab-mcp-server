// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// routeSearch is the search of the whole instance.
const routeSearch = "GET /search"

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
		reasonSearchType = "lib/api/search.rb declares type (params_common) on the three search routes, from GitLab 18.11, and " +
			"only a search of scope work_items reads it: the database search in by_work_item_type_ids " +
			"(lib/gitlab/search_results.rb:155-184), the advanced one where scope is work_items " +
			"(ee/lib/gitlab/elastic/search_results.rb:455, at v19.7.0-ee). No action of this server searches that scope, " +
			"and client-go has no method that does, so every search it sends would drop the param"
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
	for _, route := range []string{routeSearch, "GET /groups/:id/(-/)search", "GET /projects/:id/(-/)search"} {
		add(route, categoryDeclaredNotApplied, reasonSearchType, "type")
	}
	add("POST /orbit/query", categoryDeclaredNotApplied, reasonOrbitSourceType, "source_type")
	add("POST /orbit/query/:name", categoryDeclaredNotApplied, reasonOrbitSourceType, "source_type")
	return declared
}
