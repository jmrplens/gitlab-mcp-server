// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

// packagesDeclarations answers the findings of lot L08 of issue 1599, on the
// routes the actions of debiandistributions, virtualregistry,
// packageformats, packages, containerregistry, modelregistry,
// dependencyfirewall and dependencies reach. paramDeclarations appends it
// after its own rows, in the order lotDeclarations names the lots.
//
// Every GitLab path and line is read at v19.6.1-ee unless its reason names
// 19.7, and every client-go struct at v3.71.0.
func packagesDeclarations() []paramDeclaration {
	return []paramDeclaration{
		{
			Route: "POST /pipelines/:id/dependency_list_exports", Param: "send_email", Category: categoryUpstream,
			Reason: "CreateDependencyListExportOptions (dependency_list_export.go:69) carries export_type alone, while " +
				"ee/lib/api/dependency_list_exports.rb:84 declares send_email on the pipeline's export and hands its params to " +
				"Dependencies::CreateExportService (line 100), which keeps it among ALLOWED_PARAMS " +
				"(ee/app/services/dependencies/create_export_service.rb:8-10) and mails the requester when the export completes",
		},
		{
			Route: "POST /pipelines/:id/dependency_list_exports", Param: "separate_component_group_and_name", Category: categoryUpstream,
			Reason: "CreateDependencyListExportOptions (dependency_list_export.go:69) carries export_type alone, while " +
				"ee/lib/api/dependency_list_exports.rb declares separate_component_group_and_name on the pipeline's export since " +
				"19.7 and Dependencies::CreateExportService applies it to an sbom export; the project's export, whose request " +
				"this server builds itself, offers it",
		},
		{
			Route: "POST /projects/:id/dependency_firewall/evaluate", Param: "operation", Category: categoryUpstream,
			Reason: "EvaluatePackageOptions (security_dependency_firewall.go:109) lacks operation, which " +
				"ee/lib/api/security/dependency_firewall/evaluations.rb:72 declares with the values of " +
				"EvaluatePackageService::OPERATIONS and passes to the service (line 109) as the package operation it judges",
		},
		{
			Route: "GET /projects/:id/packages/ml_models/:model_version_id/files/(*path/):file_name", Param: "status",
			Category: categoryDeclaredNotApplied,
			Reason: "lib/api/ml_model_packages.rb:90 declares status on the namespace the upload and the download share, and " +
				"only the upload reads it, through declared(params) into CreatePackageFileService (line 131): the download " +
				"(get, line 162) finds the file from path, file_name and the model version's package alone, so a download " +
				"applies no status",
		},
	}
}
