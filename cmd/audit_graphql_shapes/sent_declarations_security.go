// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

// The answers for the two GraphQL-only security domains, vulnerabilities and
// securityfindings, and for the shapes both decode through one struct of
// internal/toolutil (the location union, the person who changed a state, a
// leaked token's status, a linked issue, a severity change).
//
// Issue 967 triaged the 99 fields the pinned schema offered at the objects
// these packages decode and no document of theirs selected. The ones a caller
// triaging a vulnerability needs are selected and published: who changed its
// state and what they wrote, the CVSS and EPSS scores, whether a leaked secret
// still works, the report's links, the remediation a scanner proposed, the
// HTTP exchange a DAST scan recorded as evidence, and every member of the
// location union. What GitLab marks an experiment, serves only from a newer
// release than the documents are held to, or charges a page more for than it
// can carry is selected behind a flag, for a call that names it in include.
// What is left is answered below, each with the reason a reviewer can check
// against GitLab's own GraphQL reference or resolvers.

// Where the security findings are filed.
const (
	vulnerabilitiesPackage  = "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/vulnerabilities"
	securityFindingsPackage = "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/securityfindings"
)

// The schema types the declarations below are keyed by.
const (
	vulnerabilityType        = "Vulnerability"
	securityFindingType      = "PipelineSecurityReportFinding"
	vulnerabilityScannerType = "VulnerabilityScanner"
)

// securitySentDeclarations answers the sent findings of the two security
// domains and of the shapes they share.
func securitySentDeclarations() []sentDeclaration {
	declarations := []sentDeclaration{
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: "Project",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason:     referenceStub("project", "gitlab_project"),
		},
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: "Pipeline",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason:     referenceStub("pipeline that first or last detected the vulnerability", "gitlab_pipeline"),
		},
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: "Dependency",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason: referenceStub("dependency the vulnerability affects",
				"the dependency.list action"),
		},
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: "Location",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason: "Where a dependency the vulnerability affects is declared, selected by its path and its address " +
				"so a reader knows which file to change. ancestors and topLevel place the dependency in its own " +
				"dependency tree, which describes the dependency and not the vulnerability read here.",
		},
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: "DuoWorkflow",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason: "The GitLab Duo session a vulnerability's AI workflow ran as, selected to say how it is going " +
				"and where to read it. Its goal, checkpoints, executor logs and tool approvals are the session's " +
				"own surface, the size of a conversation, and say nothing about the vulnerability.",
		},
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: "AscpComponent",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason: "The component of the project's security map the vulnerability belongs to, selected by its id, " +
				"title, directory and description so a reader knows which part of the code it is. Its scan, its " +
				"security context and its dependencies describe the component, and the lists filter on the " +
				"security context through security_boundary, authentication, authorization and sensitive_data.",
		},
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: "SecurityTrackedRef",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason: "The branch or tag the vulnerability was detected on, selected by what names it and says " +
				"whether GitLab still tracks it. Its commit and its protection are the repository's surface, and " +
				"vulnerabilitiesCount counts every vulnerability of the ref once for each node of a page, which " +
				"vulnerability.severity_count answers for the ref in one query.",
		},
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: "VulnerabilityStateTransitionType",
			Field:      "id",
			Category:   categoryUnusedIdentifier,
			Reason: "The transition's own global id. A transition is a record of what happened: no action of this " +
				"server takes one, and GitLab offers no mutation that does. What it records is published whole " +
				"as state_transitions.",
		},
		{
			Package:    securityFindingsPackage,
			SchemaType: vulnerabilityType,
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason: referenceStub("vulnerability a pipeline finding was promoted to", "gitlab_vulnerability") +
				" The vulnerabilities package sends its own documents against this same object, and is held to this " +
				"question on them.",
		},
		{
			Package:    securityFindingsPackage,
			SchemaType: securityFindingType,
			Field:      "project",
			Category:   categoryNotThisResponse,
			Reason: "Every finding of the pipeline belongs to the project the caller named as project_path, so the " +
				"project says nothing the request did not; its own fields are the projects domain's surface, " +
				"published by gitlab_project.",
		},
		{
			Package:    securityFindingsPackage,
			SchemaType: "SecurityFindingDismissPayload",
			Field:      "uuid",
			Category:   categoryPublishedElsewhere,
			Reason: "The UUID of the finding dismissed, which the caller named and which the finding in the same " +
				"payload carries, published as finding.uuid.",
		},
		{
			Package:    toolutilDir,
			SchemaType: "UserCore",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason: "The object is a person GitLab recorded against a vulnerability or a finding (who confirmed, " +
				"dismissed or resolved it), selected by username, name and profile URL so a reader knows who it was. " +
				"Its own fields are the users domain's surface, published through gitlab_user, and a vulnerability " +
				"answering with a person's saved replies, callouts and group memberships would be that domain twice.",
		},
		{
			Package:    toolutilDir,
			SchemaType: "MergeRequest",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason:     referenceStub("merge request that fixes the vulnerability", "gitlab_merge_request"),
		},
		{
			Package:    toolutilDir,
			SchemaType: "Issue",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason:     referenceStub("issue linked to the vulnerability", "gitlab_issue"),
		},
		{
			Package:    toolutilDir,
			SchemaType: "VulnerabilityIssueLink",
			Field:      "id",
			Category:   categoryPublishedElsewhere,
			Reason: "The link's own global id. The one action that takes a link, vulnerability.issue_link_delete, " +
				"takes it as the number vulnerability.issue_link_list publishes as vulnerability_link_id, and " +
				"refuses this spelling of it; the link's type and the issue it names are published as issue_links.",
		},
		{
			Package:    toolutilDir,
			SchemaType: "ClusterAgent",
			Field:      declaredSegment,
			Category:   categoryNotThisResponse,
			Reason: referenceStub("cluster agent that ran a cluster image scan",
				"the admin.cluster_agent_get and admin.cluster_agent_list actions"),
		},
		{
			// The sent walk files a union member's field under the union the
			// decoder reads, which is why this names VulnerabilityLocation
			// and not the coverage fuzzing member that declares the field.
			Package:    toolutilDir,
			SchemaType: "VulnerabilityLocation",
			Field:      "crashState",
			Category:   categoryNewerThanFloor,
			Reason: "crashState (the minimized and normalized stack trace of a coverage fuzzing crash) was added in GitLab " +
				"19.6 by gitlab-org/gitlab!264173, merged on 2026-10-23: the release pin has it since 19.6.1 " +
				"(dump job 18210278050) and the schema of GitLab 19.5.0 does not, and it stays out while the floor " +
				"the location selection is held to (locationSelectionFloor in internal/toolutil) is 19.5. GitLab " +
				"refuses a whole document that names a field it does not have, and the location selection is " +
				"spliced into the vulnerability list, get and four state changes (served from 18.10) and the " +
				"security finding list (served from 18.5), so selecting it stopped all seven actions on every " +
				"release up to 19.5, as the Enterprise end-to-end run against 19.5.3 showed. The stack trace a " +
				"fuzzing location carries is published as stacktrace_snippet.",
		},
		{
			Package:    toolutilDir,
			SchemaType: "VulnerabilityFindingTokenStatus",
			Field:      "id",
			Category:   categoryUnusedIdentifier,
			Reason: "The token status record's own global id. What a caller needs of it is whether the leaked " +
				"secret still works and when GitLab last checked, which are published as token_status; no action " +
				"of this server takes the record's id.",
		},
		{
			Package:    toolutilDir,
			SchemaType: "SecurityFindingTokenStatus",
			Field:      "id",
			Category:   categoryUnusedIdentifier,
			Reason: "The same record as VulnerabilityFindingTokenStatus, kept for a finding that is no vulnerability " +
				"yet, and its id is left out for the same reason: security_finding.secret_validity_check takes the " +
				"finding, and no action of this server takes the record.",
		},
	}
	for _, pkg := range []string{vulnerabilitiesPackage, securityFindingsPackage} {
		declarations = append(declarations, scannerDeclarations(pkg)...)
	}
	declarations = append(declarations, vulnerabilityDeclarations()...)
	return append(declarations, findingDeclarations()...)
}

// scannerDeclarations answers the scanner fields both packages leave out, the
// same ones in each.
func scannerDeclarations(pkg string) []sentDeclaration {
	return []sentDeclaration{
		{
			Package:    pkg,
			SchemaType: vulnerabilityScannerType,
			Field:      "reportType",
			Category:   categoryPublishedElsewhere,
			Reason: "The report type the scanner reported under is the report type of the object it sits on, a " +
				"vulnerability or a finding, which that object already publishes as report_type.",
		},
		{
			Package:    pkg,
			SchemaType: vulnerabilityScannerType,
			Field:      "reportTypeHumanized",
			Category:   categoryPublishedElsewhere,
			Reason: "A display label of that same report type (Dependency Scanning for DEPENDENCY_SCANNING), which " +
				"report_type already publishes in the spelling the report_type filter takes.",
		},
		{
			Package:    pkg,
			SchemaType: vulnerabilityScannerType,
			Field:      "isGitlabSbomScanner",
			Category:   categoryPublishedElsewhere,
			Reason: "GitLab answers it by comparing the scanner's external id with gitlab-sbom-vulnerability-scanner " +
				"(Vulnerabilities::Scanner#gitlab_sbom_vulnerability_scanner?), and that id is published as the " +
				"scanner's external_id. It was added in GitLab 19.6, so selecting it for every call would also stop " +
				"the action on every older instance.",
		},
	}
}

// vulnerabilityDeclarations answers the Vulnerability fields no document of
// the vulnerabilities package selects.
func vulnerabilityDeclarations() []sentDeclaration {
	return []sentDeclaration{
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: vulnerabilityType,
			Field:      "duoSastVrWorkflowEnabled",
			Category:   categoryPublishedElsewhere,
			Reason: "Whether the SAST vulnerability resolution workflow is enabled for the project, a setting of the " +
				"project GitLab repeats on every vulnerability of it. project.get publishes it as " +
				"duo_sast_vr_workflow_enabled, and project.update sets it.",
		},
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: vulnerabilityType,
			Field:      "latestFlag",
			Category:   categoryPublishedElsewhere,
			Reason: "The flag updated last among the vulnerability's flags (Vulnerabilities::Finding#latest_flag), " +
				"every one of which include flags answers with when it was created.",
		},
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: vulnerabilityType,
			Field:      "latestNonClosedMergeRequest",
			Category:   categoryPublishedElsewhere,
			Reason: "One of the merge requests linked to fix the vulnerability, picked by its state. include " +
				"merge_requests answers all of them with the state of each, so a caller picks the same one.",
		},
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: vulnerabilityType,
			Field:      "latestSecurityReportFinding",
			Category:   categorySeparateAction,
			Reason: "The finding of the latest scan that reported the vulnerability, the object " +
				"security_finding.list publishes whole: the pipeline to ask it for is the one include " +
				"latest_detected_pipeline names. GitLab warns in the field's own description that it can time out " +
				"on a large project and null the answer.",
		},
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: vulnerabilityType,
			Field:      "userPermissions",
			Category:   categoryAffordance,
			Reason:     permissionsReason("nine booleans (admin, feedback, issue links, export)"),
		},
		notesDeclaration("commenters", "the users who commented"),
		notesDeclaration("discussions", "the discussion threads"),
		notesDeclaration("notes", "the notes"),
		detailsDeclaration(vulnerabilitiesPackage, vulnerabilityType),
		htmlDeclaration(vulnerabilitiesPackage, vulnerabilityType, "descriptionHtml", "description"),
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: vulnerabilityType,
			Field:      "name",
			Category:   categoryPublishedElsewhere,
			Reason: "Vulnerability implements Todoable, whose name field GitLab's GraphQL reference documents as " +
				"the name or title of the object: for a vulnerability it is the title, which is published as title.",
		},
		{
			Package:    vulnerabilitiesPackage,
			SchemaType: vulnerabilityType,
			Field:      "vulnerabilityPath",
			Category:   categoryPublishedElsewhere,
			Reason: "The path of the vulnerability's details page, whose full address is published as web_url " +
				"(Vulnerability.webUrl); the relative path alone is nothing a caller can open.",
		},
	}
}

// findingDeclarations answers the PipelineSecurityReportFinding fields no
// document of the securityfindings package selects, beyond the one answered
// alongside the shared ones.
func findingDeclarations() []sentDeclaration {
	return []sentDeclaration{
		{
			Package:    securityFindingsPackage,
			SchemaType: securityFindingType,
			Field:      "userPermissions",
			Category:   categoryAffordance,
			Reason:     permissionsReason("two booleans (admin the vulnerability, create an issue)"),
		},
		detailsDeclaration(securityFindingsPackage, securityFindingType),
		htmlDeclaration(securityFindingsPackage, securityFindingType, "descriptionHtml", "description"),
		htmlDeclaration(securityFindingsPackage, securityFindingType, "solutionHtml", "solution"),
	}
}

// permissionsReason answers a permissions object.
func permissionsReason(contents string) string {
	return "The permissions object tells the web UI which controls to draw for the viewer: " + contents + ". This " +
		"server answers the same question at the call, where GitLab refuses what the token may not do, and " +
		"publishing the object would hand a model a second, weaker answer to a question GitLab already settles."
}

// notesDeclaration answers one of the three noteable connections of a
// vulnerability.
func notesDeclaration(field, what string) sentDeclaration {
	return sentDeclaration{
		Package:    vulnerabilitiesPackage,
		SchemaType: vulnerabilityType,
		Field:      field,
		Category:   categorySeparateAction,
		Reason: "The vulnerability's conversation, " + what + ", paged as a connection. Their count is published as " +
			"user_notes_count, and vulnerability.note_list pages through the conversation with the author, the " +
			"thread and the body of each note, the way this server reads an issue's or a merge request's.",
	}
}

// detailsDeclaration answers the recursive details union.
func detailsDeclaration(pkg, schemaType string) sentDeclaration {
	return sentDeclaration{
		Package:    pkg,
		SchemaType: schemaType,
		Field:      "details",
		Category:   categoryRecursiveShape,
		Reason: "details is GitLab's VulnerabilityDetail union of fifteen shapes, and its list and table members " +
			"hold the union again inside themselves (VulnerabilityDetailList.items, VulnerabilityDetailTable." +
			"headers), so no document can select the whole of it: any selection stops at an arbitrary depth and " +
			"silently drops what a report nested below it. The fields that describe the object itself (title, " +
			"description, solution, identifiers, location, links, evidence) are published.",
	}
}

// htmlDeclaration answers the HTML rendering of a Markdown field that is
// published as written.
func htmlDeclaration(pkg, schemaType, field, source string) sentDeclaration {
	return sentDeclaration{
		Package:    pkg,
		SchemaType: schemaType,
		Field:      field,
		Category:   categoryPublishedElsewhere,
		Reason: "The rendering of " + source + " from GitLab Flavored Markdown to HTML, for the web UI. The " +
			"Markdown it is rendered from is published as " + source + ", and a second rendering of the same text " +
			"tells a caller nothing the first does not.",
	}
}
