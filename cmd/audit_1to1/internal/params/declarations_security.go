// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// securityDeclarations answers the findings of lot L09 of issue 1599, on the
// routes the actions of vulnerabilities, compliancepolicy, auditevents and
// securitysettings reach. paramDeclarations appends it after its own rows.
func securityDeclarations() []paramDeclaration {
	// Reasons shared by more than one declaration, local so the coverage
	// profile, which marks function bodies only, sees them. Every GitLab path
	// and line is read at v19.6.1-ee, the release the live record pins.
	const (
		reasonExportReportData = "vulnerability.export_project_create and vulnerability.export_group_create take report_data as one map " +
			"(ProjectExportCreateInput.ReportData, GroupExportCreateInput.ReportData) and send it as the caller wrote it under " +
			"report_data, so every member ee/lib/api/vulnerability_exports.rb:37-81 declares in params :report_data is offered by " +
			"the map and none by name: the frontend assets of the PDF dashboard, which VulnerabilityExports::CreateService keeps " +
			"(ALLOWED_PARAMS, ee/app/services/vulnerability_exports/create_service.rb:12) and PdfExportService hands to " +
			"Gitlab::PDF::Security::GenerateDashboardPdfService whole (pdf_export_service.rb:44-48)"
		reasonVulnerabilityNoteInternal = "lib/api/notes.rb:158-159 declares internal and its deprecated name confidential on the creation " +
			"of a note of every noteable, and Notes::BuildService#handle_confidentiality_params makes either the note's confidential " +
			"attribute, which Note#ensure_noteable_can_have_confidential_note (app/models/note.rb:987-1003) refuses on a noteable " +
			"that is neither an issuable nor a wiki page; a vulnerability is neither (EE::Note#for_issuable? adds epics alone, " +
			"ee/app/models/ee/note.rb:159-162), so the create fails for a caller who may mark notes internal and drops the flag " +
			"for any other, and vulnerability.note_create offers neither"
		reasonVulnerabilityNoteUpdate = "lib/api/notes.rb:203-204 declares confidential on the update of a note as a deprecated flag that " +
			"must match the note, and update_note passes it to Notes::UpdateService (lib/api/helpers/notes_helpers.rb:54-57), " +
			"where Note#ensure_confidentiality_not_changed (app/models/note.rb:959-964) refuses any change of it on a saved note; " +
			"a vulnerability note is never confidential (Note#noteable_can_have_confidential_note?), so the update applies none"
		reasonVulnerabilityNoteDiffHeadSHA = "lib/api/notes.rb:161 declares merge_request_diff_head_sha for every noteable, and only the /merge " +
			"quick action reads it (Notes::CreateService#quick_action_options, app/services/notes/create_service.rb:181-187, " +
			"and lib/gitlab/quick_actions/merge_request_actions.rb:46, types MergeRequest), which a vulnerability's note never runs, " +
			"so the creation applies none"
		reasonSecretPushProtectionAlias = "ee/lib/api/project_security_settings.rb:44-47 declares pre_receive_secret_detection_enabled as the " +
			"name secret_push_protection_enabled replaced in GitLab 17.9 and reads it only when secret_push_protection_enabled is " +
			"absent (lines 61-68); project.security_settings_update offers secret_push_protection_enabled " +
			"(securitysettings.UpdateProjectInput.SecretPushProtectionEnabled)"
		reasonFastDependencyPaths = "ee/lib/api/project_security_settings.rb:48-49 declares fast_dependency_paths_enabled as deprecated " +
			"and of no effect: ProjectSecuritySetting#set_fast_dependency_paths! stores it (ee/app/models/project_security_setting.rb:52-54) " +
			"and nothing reads the column but the internal event recorded when it is first enabled (the after_commit at lines 25-26 and its methods at 75-85), so the update " +
			"applies nothing a caller can observe"
	)
	declared := []paramDeclaration{}
	add := func(category, reason, route string, params ...string) {
		for _, param := range params {
			declared = append(declared, paramDeclaration{Route: route, Param: param, Category: category, Reason: reason})
		}
	}
	for _, route := range []string{"POST /security/projects/:id/vulnerability_exports", "POST /security/groups/:id/vulnerability_exports"} {
		// vulnerabilities_by_severity_count stands for the severities
		// declared under it, as a container none of whose members is
		// covered does.
		add(categoryMapInput, reasonExportReportData, route,
			"report_data[dashboard_type]", "report_data[full_path]", "report_data[group_vulnerabilities_over_time]",
			"report_data[open_vulnerabilities_over_time]", "report_data[project_security_status]",
			"report_data[project_vulnerabilities_history]", "report_data[total_risk_score]",
			"report_data[vulnerabilities_by_age]", "report_data[vulnerabilities_by_severity_count]")
	}
	const vulnerabilityNotes = "/projects/:id/vulnerabilities/:noteable_id/notes"
	add(categoryDeclaredNotApplied, reasonVulnerabilityNoteInternal, "POST "+vulnerabilityNotes, "confidential", "internal")
	add(categoryDeclaredNotApplied, reasonVulnerabilityNoteDiffHeadSHA, "POST "+vulnerabilityNotes, "merge_request_diff_head_sha")
	add(categoryDeclaredNotApplied, reasonVulnerabilityNoteUpdate, "PUT "+vulnerabilityNotes+"/:note_id", "confidential")
	add(categoryDeprecatedAlias, reasonSecretPushProtectionAlias, "PUT /projects/:id/security_settings", "pre_receive_secret_detection_enabled")
	add(categoryDeclaredNotApplied, reasonFastDependencyPaths, "PUT /projects/:id/security_settings", "fast_dependency_paths_enabled")
	return declared
}
