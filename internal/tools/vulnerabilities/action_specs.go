// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package vulnerabilities

import (
	"slices"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ActionSpecs returns canonical specs for vulnerability list, triage, and summary actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_list_vulnerabilities — list project vulnerabilities with optional filters.
		vulnerabilityReadSpec("list", toolutil.RouteAction(client, List), "gitlab_list_vulnerabilities"),
		// gitlab_get_vulnerability — fetch a single vulnerability by ID.
		vulnerabilityReadSpec("get", toolutil.RouteAction(client, Get), "gitlab_get_vulnerability"),
		// gitlab_dismiss_vulnerability — mark a vulnerability as dismissed with a reason.
		vulnerabilityUpdateSpec("dismiss", toolutil.RouteAction(client, Dismiss), "gitlab_dismiss_vulnerability"),
		// gitlab_confirm_vulnerability — mark a vulnerability as confirmed (needs triage).
		vulnerabilityUpdateSpec("confirm", toolutil.RouteAction(client, Confirm), "gitlab_confirm_vulnerability"),
		// gitlab_resolve_vulnerability — mark a vulnerability as resolved.
		vulnerabilityUpdateSpec("resolve", toolutil.RouteAction(client, Resolve), "gitlab_resolve_vulnerability"),
		// gitlab_revert_vulnerability — revert a vulnerability to its prior state (for example from resolved back to detected).
		vulnerabilityUpdateSpec("revert", toolutil.RouteAction(client, Revert), "gitlab_revert_vulnerability"),
		// gitlab_vulnerability_severity_count — return vulnerability counts grouped by severity.
		vulnerabilityReadSpec("severity_count", toolutil.RouteAction(client, SeverityCount), "gitlab_vulnerability_severity_count"),
		// gitlab_pipeline_security_summary — return the security finding summary for a pipeline run.
		vulnerabilityReadSpec("pipeline_security_summary", toolutil.RouteAction(client, PipelineSecuritySummary), "gitlab_pipeline_security_summary"),

		// The list and the count GitLab answers for a group and for the
		// caller's instance Security Dashboard as it does for a project.
		vulnerabilityReadSpec(specGroupList, toolutil.RouteAction(client, GroupList), toolVulnGroupList),
		vulnerabilityReadSpec(specInstanceList, toolutil.RouteAction(client, InstanceList), toolVulnInstanceList),
		vulnerabilityReadSpec(specGroupSeverityCount, toolutil.RouteAction(client, GroupSeverityCount), toolVulnGroupSeverityCount),
		vulnerabilityReadSpec(specInstanceSeverityCount, toolutil.RouteAction(client, InstanceSeverityCount), toolVulnInstanceSeverityCount),

		// The REST routes R-ROUTE's fifth wave reached (issue 1617): a
		// vulnerability's issue links, its notes, its AI detection flag,
		// the vulnerability exports and archive exports, a dependency
		// occurrence's vulnerabilities and the SAST scan of one file.
		vulnerabilityReadSpec(specIssueLinkList, toolutil.RouteAction(client, ListIssueLinks), toolVulnIssueLinkList),
		vulnerabilityCreateSpec(specIssueLinkCreate, toolutil.RouteAction(client, CreateIssueLink), toolVulnIssueLinkCreate),
		vulnerabilityDeleteSpec(specIssueLinkDelete, toolutil.DestructiveAction(client, DeleteIssueLink), toolVulnIssueLinkDelete),
		vulnerabilityUpdateSpec(specAIDetectionUpdate, toolutil.RouteAction(client, UpdateAIDetection), toolVulnAIDetectionUpdate),
		vulnerabilityReadSpec(specNoteList, toolutil.RouteAction(client, ListNotes), toolVulnNoteList),
		vulnerabilityReadSpec(specNoteGet, toolutil.RouteAction(client, GetNote), toolVulnNoteGet),
		vulnerabilityCreateSpec(specNoteCreate, toolutil.RouteAction(client, CreateNote), toolVulnNoteCreate),
		vulnerabilityUpdateSpec(specNoteUpdate, toolutil.RouteAction(client, UpdateNote), toolVulnNoteUpdate),
		vulnerabilityDeleteSpec(specNoteDelete, toolutil.DestructiveVoidAction(client, DeleteNote), toolVulnNoteDelete),
		vulnerabilityCreateSpec(specExportProjectCreate, toolutil.RouteAction(client, CreateProjectExport), toolVulnExportProjectCreate),
		vulnerabilityCreateSpec(specExportGroupCreate, toolutil.RouteAction(client, CreateGroupExport), toolVulnExportGroupCreate),
		vulnerabilityCreateSpec(specExportInstanceCreate, toolutil.RouteAction(client, CreateInstanceExport), toolVulnExportInstanceCreate),
		vulnerabilityReadSpec(specExportGet, toolutil.RouteAction(client, GetExport), toolVulnExportGet),
		vulnerabilityReadSpec(specExportDownload, toolutil.RouteAction(client, DownloadExport), toolVulnExportDownload),
		vulnerabilityCreateSpec(specArchiveExportCreate, toolutil.RouteAction(client, CreateArchiveExport), toolVulnArchiveExportCreate),
		vulnerabilityReadSpec(specArchiveExportGet, toolutil.RouteAction(client, GetArchiveExport), toolVulnArchiveExportGet),
		vulnerabilityReadSpec(specArchiveExportDownload, toolutil.RouteAction(client, DownloadArchiveExport), toolVulnArchiveExportDownload),
		vulnerabilityReadSpec(specOccurrenceList, toolutil.RouteAction(client, ListOccurrenceVulnerabilities), toolVulnOccurrenceList),
		// The SAST scan is a POST that stores nothing and relays the
		// scanner's answer: GitLab grants the route read_api for that reason
		// (ee/lib/api/security_scans.rb), so it is a read, served in
		// read-only mode and run rather than previewed in safe mode.
		vulnerabilityReadSpec(specSASTScan, toolutil.RouteAction(client, ScanSAST), toolVulnSASTScan),
		// The creation of a vulnerability from a finding that has none, the
		// last route issue 1617 tracked.
		vulnerabilityCreateSpec(specCreateFromFinding, toolutil.RouteAction(client, CreateFromFinding), toolVulnCreateFromFinding),
	}
}

// vulnerabilityCreateSpec builds the canonical create spec for a vulnerability tool.
func vulnerabilityCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := vulnerabilityOptions(individualTool)
	decorateVulnerabilityMeta(&options, individualTool)
	return toolutil.NewCreateActionSpec(name, route, options)
}

// vulnerabilityDeleteSpec builds the canonical destructive spec for a vulnerability tool.
func vulnerabilityDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := vulnerabilityOptions(individualTool)
	decorateVulnerabilityMeta(&options, individualTool)
	return toolutil.NewDeleteActionSpec(name, route, options)
}

// vulnerabilityReadSpec builds the canonical read-only spec for a vulnerability tool.
func vulnerabilityReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := vulnerabilityOptions(individualTool)
	decorateVulnerabilityMeta(&options, individualTool)
	return toolutil.NewReadActionSpec(name, route, options)
}

// vulnerabilityUpdateSpec builds the canonical update spec for a vulnerability tool.
func vulnerabilityUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := vulnerabilityOptions(individualTool)
	decorateVulnerabilityMeta(&options, individualTool)
	return toolutil.NewUpdateActionSpec(name, route, options)
}

func vulnerabilityOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute vulnerabilities domain action.", Tags: []string{"vulnerability", "security"},
		OpenWorld:      true,
		Edition:        "premium",
		OwnerPackage:   "vulnerabilities",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
}

// Canonical action IDs for the vulnerability domain (catalog group
// gitlab_vulnerability → base domain "vulnerability") plus the sibling
// security-finding and project domains used for cross-links.
const (
	actionVulnList            = "vulnerability.list"
	actionVulnGet             = "vulnerability.get"
	actionVulnDismiss         = "vulnerability.dismiss"
	actionVulnConfirm         = "vulnerability.confirm"
	actionVulnResolve         = "vulnerability.resolve"
	actionVulnRevert          = "vulnerability.revert"
	actionVulnSeverityCount   = "vulnerability.severity_count"
	actionVulnPipelineSummary = "vulnerability.pipeline_security_summary"
	actionSecurityFindingList = "security_finding.list"
	actionSecurityFindingGet  = "security_finding.get"
	actionProjectGet          = "project.get"
	actionIssueGet            = "issue.get"
	actionGroupGet            = "group.get"
	actionDependencyList      = "dependency.list"
)

// The spec names, action IDs and individual tools of the list and the count
// over a group and over the caller's instance Security Dashboard.
const (
	specGroupList             = "group_list"
	specInstanceList          = "instance_list"
	specGroupSeverityCount    = "group_severity_count"
	specInstanceSeverityCount = "instance_severity_count"

	actionVulnGroupList             = vulnerabilityDomain + specGroupList
	actionVulnInstanceList          = vulnerabilityDomain + specInstanceList
	actionVulnGroupSeverityCount    = vulnerabilityDomain + specGroupSeverityCount
	actionVulnInstanceSeverityCount = vulnerabilityDomain + specInstanceSeverityCount

	toolVulnGroupList             = "gitlab_vulnerability_group_list"
	toolVulnInstanceList          = "gitlab_vulnerability_instance_list"
	toolVulnGroupSeverityCount    = "gitlab_vulnerability_group_severity_count"
	toolVulnInstanceSeverityCount = "gitlab_vulnerability_instance_severity_count"

	// vulnerabilityFilterGuidance names the filters every scope takes, and
	// vulnerabilityAdvancedGuidance the ones a project and a group take
	// besides.
	vulnerabilityFilterGuidance   = "Filter by severity, state, scanner, report_type, dismissal_reason, owasp_top_ten, cluster_agent_id, or has_issues, has_merge_request, has_remediations, has_resolution and has_ai_resolution."
	vulnerabilityAdvancedGuidance = "identifier_name (one CVE or CWE) and image narrow further. The filters whose description says so (reachability, validity_check, due_date_after and others) need advanced search, and GitLab refuses the request on an instance without it."
)

// The spec names, action IDs and individual tools of the REST actions
// R-ROUTE's fifth wave added (issue 1617), the tools named domain first as
// every new action is.
const (
	specIssueLinkList         = "issue_link_list"
	specIssueLinkCreate       = "issue_link_create"
	specIssueLinkDelete       = "issue_link_delete"
	specAIDetectionUpdate     = "ai_detection_update"
	specNoteList              = "note_list"
	specNoteGet               = "note_get"
	specNoteCreate            = "note_create"
	specNoteUpdate            = "note_update"
	specNoteDelete            = "note_delete"
	specExportProjectCreate   = "export_project_create"
	specExportGroupCreate     = "export_group_create"
	specExportInstanceCreate  = "export_instance_create"
	specExportGet             = "export_get"
	specExportDownload        = "export_download"
	specArchiveExportCreate   = "archive_export_create"
	specArchiveExportGet      = "archive_export_get"
	specArchiveExportDownload = "archive_export_download"
	specOccurrenceList        = "occurrence_list"
	specSASTScan              = "sast_scan"
	specCreateFromFinding     = "create_from_finding"

	// vulnerabilityDomain is the catalog domain these actions join, the
	// prefix of their canonical IDs.
	vulnerabilityDomain = "vulnerability."

	actionVulnIssueLinkList           = vulnerabilityDomain + specIssueLinkList
	actionVulnIssueLinkCreate         = vulnerabilityDomain + specIssueLinkCreate
	actionVulnIssueLinkDelete         = vulnerabilityDomain + specIssueLinkDelete
	actionVulnAIDetectionUpdate       = vulnerabilityDomain + specAIDetectionUpdate
	actionVulnNoteList                = vulnerabilityDomain + specNoteList
	actionVulnNoteGet                 = vulnerabilityDomain + specNoteGet
	actionVulnNoteCreate              = vulnerabilityDomain + specNoteCreate
	actionVulnNoteUpdate              = vulnerabilityDomain + specNoteUpdate
	actionVulnNoteDelete              = vulnerabilityDomain + specNoteDelete
	actionVulnExportProjectCreate     = vulnerabilityDomain + specExportProjectCreate
	actionVulnExportGroupCreate       = vulnerabilityDomain + specExportGroupCreate
	actionVulnExportInstanceCreate    = vulnerabilityDomain + specExportInstanceCreate
	actionVulnExportGet               = vulnerabilityDomain + specExportGet
	actionVulnExportDownload          = vulnerabilityDomain + specExportDownload
	actionVulnArchiveExportCreate     = vulnerabilityDomain + specArchiveExportCreate
	actionVulnArchiveExportGet        = vulnerabilityDomain + specArchiveExportGet
	actionVulnArchiveExportDownload   = vulnerabilityDomain + specArchiveExportDownload
	actionVulnOccurrenceList          = vulnerabilityDomain + specOccurrenceList
	actionVulnSASTScan                = vulnerabilityDomain + specSASTScan
	toolVulnIssueLinkList             = "gitlab_vulnerability_issue_link_list"
	toolVulnIssueLinkCreate           = "gitlab_vulnerability_issue_link_create"
	toolVulnIssueLinkDelete           = "gitlab_vulnerability_issue_link_delete"
	toolVulnAIDetectionUpdate         = "gitlab_vulnerability_ai_detection_update"
	toolVulnNoteList                  = "gitlab_vulnerability_note_list"
	toolVulnNoteGet                   = "gitlab_vulnerability_note_get"
	toolVulnNoteCreate                = "gitlab_vulnerability_note_create"
	toolVulnNoteUpdate                = "gitlab_vulnerability_note_update"
	toolVulnNoteDelete                = "gitlab_vulnerability_note_delete"
	toolVulnExportProjectCreate       = "gitlab_vulnerability_export_project_create"
	toolVulnExportGroupCreate         = "gitlab_vulnerability_export_group_create"
	toolVulnExportInstanceCreate      = "gitlab_vulnerability_export_instance_create"
	toolVulnExportGet                 = "gitlab_vulnerability_export_get"
	toolVulnExportDownload            = "gitlab_vulnerability_export_download"
	toolVulnArchiveExportCreate       = "gitlab_vulnerability_archive_export_create"
	toolVulnArchiveExportGet          = "gitlab_vulnerability_archive_export_get"
	toolVulnArchiveExportDownload     = "gitlab_vulnerability_archive_export_download"
	toolVulnOccurrenceList            = "gitlab_vulnerability_occurrence_list"
	toolVulnSASTScan                  = "gitlab_vulnerability_sast_scan"
	toolVulnCreateFromFinding         = "gitlab_vulnerability_create_from_finding"
	vulnerabilityExportPollGuidance   = "Creation is asynchronous: poll vulnerability.export_get with the export's id until status is finished, then call vulnerability.export_download."
	vulnerabilityArchivePollGuidance  = "Creation is asynchronous: poll vulnerability.archive_export_get with the export's id until status is finished, then call vulnerability.archive_export_download."
	vulnerabilityRESTIDGuidanceNumber = "vulnerability_id takes the numeric ID or the global ID gid://gitlab/Vulnerability/<id> that vulnerability.list answers."
)

// decorateVulnerabilityMeta fills non-generic Usage, natural-language
// Aliases, RelatedActions, and the "Returns: … See also: …" individual-tool
// description for the vulnerability actions that would otherwise inherit the
// generic placeholder metadata from vulnerabilityOptions. It is a no-op for
// any tool with no entry in vulnerabilityActionMeta.
func decorateVulnerabilityMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	meta, ok := vulnerabilityActionMeta[individualTool]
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
	if len(meta.overrides) > 0 {
		options.InputSchemaOverrides = append([]toolutil.InputSchemaOverride(nil), meta.overrides...)
	}
}

// vulnerabilityActionMetaEntry is the discovery metadata for one
// vulnerability action.
type vulnerabilityActionMetaEntry struct {
	usage       string
	aliases     []string
	related     []string
	description string
	overrides   []toolutil.InputSchemaOverride
}

// dismissalReasonValues is the VulnerabilityDismissalReason GraphQL enum, which
// the dismiss mutation requires verbatim. An unknown value is otherwise
// forwarded and rejected by GitLab with an opaque argument error.
//
// GitLab API docs: https://docs.gitlab.com/api/graphql/reference/#vulnerabilitydismissalreason
var dismissalReasonValues = []string{"ACCEPTABLE_RISK", "FALSE_POSITIVE", "MITIGATING_CONTROL", "NOT_APPLICABLE", "USED_IN_TESTS"}

// commentLengthOverride publishes the longest comment the four state changes
// take, which [stateChangeVars] refuses a longer one by.
func commentLengthOverride() toolutil.InputSchemaOverride {
	return toolutil.SchemaPropertyOverride("comment", map[string]any{"maxLength": maxCommentRunes})
}

// vulnerabilitySortValues is the VulnerabilitySort GraphQL enum. Without it the
// canonical "sort" enum shared by the REST endpoints (asc, desc) is injected
// instead, and the server itself then refuses the only four values GitLab
// accepts here.
//
// GitLab API docs: https://docs.gitlab.com/api/graphql/reference/#vulnerabilitysort
var vulnerabilitySortValues = []string{"severity_desc", "severity_asc", "detected_desc", "detected_asc"}

// pageOverrides publishes the sort orders and the optional fields of the three
// lists.
func pageOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("sort", vulnerabilitySortValues...), optionalFields.Override()}
}

// vulnerabilityActionMeta maps each individual vulnerability tool to its
// discovery metadata. Aliases are natural-language phrases beyond the tool
// name; related actions are canonical {domain}.{action} IDs that cross-link
// sibling vulnerability actions and, where relevant, security_finding.list
// and project.get.
var vulnerabilityActionMeta = map[string]vulnerabilityActionMetaEntry{
	"gitlab_list_vulnerabilities": {
		usage:       "List a project's detected vulnerabilities, and page through results when the prompt asks for a security overview or open findings in a known project. " + vulnerabilityFilterGuidance + " " + vulnerabilityAdvancedGuidance,
		aliases:     []string{"list project vulnerabilities", "show security vulnerabilities", "find open vulnerabilities", "list security findings for project"},
		related:     []string{actionVulnGet, actionVulnSeverityCount, actionVulnGroupList, actionSecurityFindingList},
		description: "List a project's vulnerabilities with filters for severity, state, scanner, report type, identifier, dismissal reason, OWASP category, linked issue or merge request and more, plus keyset pagination. Returns: matching vulnerabilities with UUID, title, severity, state, report type, scanner, identifiers, location, CVSS and EPSS data, who confirmed, dismissed or resolved each, detection time, and web URL. See also: gitlab_get_vulnerability, gitlab_vulnerability_severity_count, gitlab_vulnerability_group_list, gitlab_list_security_findings.",
		overrides:   slices.Concat(filterEnumOverrides(), advancedFilterEnumOverrides(), pageOverrides()),
	},
	toolVulnGroupList: {
		usage:       "List the vulnerabilities of every project below a group, subgroups included, given its group_path. GitLab leaves archived projects out. " + vulnerabilityFilterGuidance + " project_id narrows to some of the projects and security_attributes to the projects carrying them. " + vulnerabilityAdvancedGuidance,
		aliases:     []string{"list group vulnerabilities", "vulnerabilities across a group", "group vulnerability report", "find a cve in every project of a group"},
		related:     []string{actionVulnGet, actionVulnGroupSeverityCount, actionVulnList, actionVulnExportGroupCreate},
		description: "List the vulnerabilities of every project below a group, with the filters of a project's list plus projects and security attributes, and keyset pagination. Returns: matching vulnerabilities with their project, title, severity, state, report type, scanner, identifiers, location, CVSS and EPSS data, triage history and web URL. See also: gitlab_vulnerability_group_severity_count, gitlab_list_vulnerabilities, gitlab_get_vulnerability.",
		overrides:   slices.Concat(filterEnumOverrides(), advancedFilterEnumOverrides(), groupFilterEnumOverrides(), pageOverrides()),
	},
	toolVulnInstanceList: {
		usage:       "List the vulnerabilities of the projects the caller added to their own instance Security Dashboard, which is a list each user keeps rather than every project of the instance. It is empty until they add one. " + vulnerabilityFilterGuidance + " project_id narrows to some of the projects.",
		aliases:     []string{"list security dashboard vulnerabilities", "instance vulnerabilities", "vulnerabilities across my projects", "my security dashboard"},
		related:     []string{actionVulnGet, actionVulnInstanceSeverityCount, actionVulnGroupList, actionVulnExportInstanceCreate},
		description: "List the vulnerabilities of the projects on the caller's instance Security Dashboard, with keyset pagination. Returns: matching vulnerabilities with their project, title, severity, state, report type, scanner, identifiers, location, CVSS and EPSS data, triage history and web URL. See also: gitlab_vulnerability_instance_severity_count, gitlab_vulnerability_group_list, gitlab_get_vulnerability.",
		overrides:   slices.Concat(filterEnumOverrides(), pageOverrides()),
	},
	"gitlab_get_vulnerability": {
		usage:       "Fetch one vulnerability by its global ID. Use after a list result or when the prompt names a concrete vulnerability ID to read its full detail, identifiers, location, linked issues, and merge request. include adds what is not read by default, such as its state_transitions, severity_overrides, due_date, reachability, dependencies or external_issue_links.",
		aliases:     []string{"get vulnerability", "show vulnerability details", "fetch vulnerability by id"},
		related:     []string{actionVulnList, actionVulnDismiss, actionVulnConfirm, actionVulnResolve},
		description: "Get a single vulnerability by global ID. Returns: title, description, severity, state and its comment, report type, scanner, identifiers, CVSS assessments, EPSS and known-exploit data, location, solution, report links, a leaked token's status, who confirmed, dismissed or resolved it, linked issues, and merge request, plus the fields named in include. See also: gitlab_list_vulnerabilities, gitlab_dismiss_vulnerability, gitlab_confirm_vulnerability.",
		overrides:   []toolutil.InputSchemaOverride{getOptionalFields.Override()},
	},
	"gitlab_dismiss_vulnerability": {
		usage:       "Dismiss a vulnerability with a reason (for example a false positive or accepted risk). Use during triage to mark a finding as not actionable. Dismissing one already dismissed replaces its reason and its comment together and removes whichever is left out, so send both again.",
		aliases:     []string{"dismiss vulnerability", "mark vulnerability false positive", "ignore vulnerability"},
		related:     []string{actionVulnGet, actionVulnConfirm, actionVulnResolve, actionVulnRevert},
		description: "Dismiss a vulnerability with a dismissal reason. Returns: the updated vulnerability with its new dismissed state and timestamp. See also: gitlab_get_vulnerability, gitlab_confirm_vulnerability, gitlab_revert_vulnerability.",
		overrides:   []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("dismissal_reason", dismissalReasonValues...), commentLengthOverride()},
	},
	"gitlab_confirm_vulnerability": {
		usage:       "Confirm a vulnerability as a genuine finding that needs remediation. Use during triage to move a detected vulnerability to the confirmed state. comment records why on the state change.",
		aliases:     []string{"confirm vulnerability", "mark vulnerability confirmed", "accept vulnerability as real"},
		related:     []string{actionVulnGet, actionVulnDismiss, actionVulnResolve, actionVulnRevert},
		description: "Confirm a vulnerability as a real finding, with an optional comment on the state change. Returns: the updated vulnerability with its new confirmed state, state comment and timestamp. See also: gitlab_get_vulnerability, gitlab_dismiss_vulnerability, gitlab_resolve_vulnerability.",
		overrides:   []toolutil.InputSchemaOverride{commentLengthOverride()},
	},
	"gitlab_resolve_vulnerability": {
		usage:       "Resolve a vulnerability once it has been fixed. Use after remediation to mark the finding as resolved. comment records how it was fixed on the state change.",
		aliases:     []string{"resolve vulnerability", "mark vulnerability fixed", "close vulnerability"},
		related:     []string{actionVulnGet, actionVulnConfirm, actionVulnRevert, actionVulnDismiss},
		description: "Resolve a vulnerability after it is fixed, with an optional comment on the state change. Returns: the updated vulnerability with its new resolved state, state comment and timestamp. See also: gitlab_get_vulnerability, gitlab_confirm_vulnerability, gitlab_revert_vulnerability.",
		overrides:   []toolutil.InputSchemaOverride{commentLengthOverride()},
	},
	"gitlab_revert_vulnerability": {
		usage:       "Revert a vulnerability to its prior detected state, undoing a previous dismiss, confirm, or resolve. Use to re-open a finding for triage. comment records why on the state change.",
		aliases:     []string{"revert vulnerability", "reopen vulnerability", "undo vulnerability triage"},
		related:     []string{actionVulnGet, actionVulnDismiss, actionVulnConfirm, actionVulnResolve},
		description: "Revert a vulnerability back to the detected state, with an optional comment on the state change. Returns: the updated vulnerability with its restored detected state and state comment. See also: gitlab_get_vulnerability, gitlab_dismiss_vulnerability, gitlab_resolve_vulnerability.",
		overrides:   []toolutil.InputSchemaOverride{commentLengthOverride()},
	},
	"gitlab_vulnerability_severity_count": {
		usage:       "Return a project's vulnerability counts grouped by severity. Use for a quick risk summary before listing individual findings. With no state it counts dismissed and resolved vulnerabilities too, so send state DETECTED and CONFIRMED for the open ones. It takes the filters of vulnerability.list. " + vulnerabilityAdvancedGuidance,
		aliases:     []string{"vulnerability counts by severity", "security severity breakdown", "count vulnerabilities by severity"},
		related:     []string{actionVulnList, actionVulnGroupSeverityCount, actionVulnPipelineSummary, actionProjectGet},
		description: "Count a project's vulnerabilities grouped by severity, with the filters of a vulnerability list. Returns: critical, high, medium, low, info, and unknown counts, and their total. See also: gitlab_list_vulnerabilities, gitlab_vulnerability_group_severity_count, gitlab_pipeline_security_summary.",
		overrides:   slices.Concat(filterEnumOverrides(), advancedFilterEnumOverrides()),
	},
	toolVulnGroupSeverityCount: {
		usage:       "Return the vulnerability counts of every project below a group grouped by severity, given its group_path. GitLab leaves archived projects out. With no state it counts dismissed and resolved vulnerabilities too, so send state DETECTED and CONFIRMED for the open ones. It takes the filters of vulnerability.group_list. " + vulnerabilityAdvancedGuidance,
		aliases:     []string{"group vulnerability counts", "count group vulnerabilities by severity", "group security posture"},
		related:     []string{actionVulnGroupList, actionVulnSeverityCount, actionGroupGet},
		description: "Count the vulnerabilities of every project below a group by severity. Returns: critical, high, medium, low, info, and unknown counts, and their total. See also: gitlab_vulnerability_group_list, gitlab_vulnerability_severity_count.",
		overrides:   slices.Concat(filterEnumOverrides(), advancedFilterEnumOverrides(), groupFilterEnumOverrides()),
	},
	toolVulnInstanceSeverityCount: {
		usage:       "Return the vulnerability counts, grouped by severity, of the projects the caller added to their own instance Security Dashboard. With no state it counts dismissed and resolved vulnerabilities too, so send state DETECTED and CONFIRMED for the open ones. It takes the filters of vulnerability.instance_list.",
		aliases:     []string{"security dashboard counts", "instance vulnerability counts", "count my vulnerabilities by severity"},
		related:     []string{actionVulnInstanceList, actionVulnGroupSeverityCount},
		description: "Count the vulnerabilities of the caller's instance Security Dashboard projects by severity. Returns: critical, high, medium, low, info, and unknown counts, and their total. See also: gitlab_vulnerability_instance_list, gitlab_vulnerability_group_severity_count.",
		overrides:   filterEnumOverrides(),
	},
	"gitlab_pipeline_security_summary": {
		usage:       "Return the security report summary for one pipeline run, broken down by scan type (SAST, DAST, and others). Use to review the security results produced by a specific pipeline.",
		aliases:     []string{"pipeline security summary", "security report for pipeline", "pipeline scan results"},
		related:     []string{actionSecurityFindingList, actionSecurityFindingGet, actionVulnSeverityCount, actionVulnList, actionProjectGet},
		description: "Summarize a pipeline's security scan results. Returns: per-scanner vulnerability and scanned-resource counts for the pipeline (SAST, DAST, and other report types), the scans that ran with their status, errors and warnings, and the first resources a DAST scan requested. See also: gitlab_vulnerability_severity_count, gitlab_list_vulnerabilities.",
	},
	toolVulnIssueLinkList: {
		usage:       "List the issues related to one vulnerability, each with the ID and kind (related or created) of the link that relates it, all in one answer. GitLab leaves out an issue the caller cannot read. " + vulnerabilityRESTIDGuidanceNumber,
		aliases:     []string{"vulnerability related issues", "issues linked to vulnerability", "list vulnerability issue links", "show issues for vulnerability"},
		related:     []string{actionVulnIssueLinkCreate, actionVulnIssueLinkDelete, actionVulnGet},
		description: "List the issues related to a vulnerability. Returns: each issue with IID, title, state, labels, assignees and web URL, and the vulnerability_link_id and type of its link. See also: gitlab_vulnerability_issue_link_create, gitlab_vulnerability_issue_link_delete.",
	},
	toolVulnIssueLinkCreate: {
		usage:       "Relate an existing issue to a vulnerability, given its target_issue_iid and, when the issue lives in another project, target_project_id. link_type is related (default) or created, which says the issue was opened to fix the vulnerability. GitLab answers 422 for an issue already linked with that type. " + vulnerabilityRESTIDGuidanceNumber,
		aliases:     []string{"link issue to vulnerability", "relate issue to vulnerability", "attach issue to vulnerability", "connect vulnerability with issue"},
		related:     []string{actionVulnIssueLinkList, actionVulnIssueLinkDelete, actionIssueGet},
		description: "Relate an issue to a vulnerability. Returns: the link with its ID and type, the vulnerability and the issue. See also: gitlab_vulnerability_issue_link_list, gitlab_vulnerability_issue_link_delete.",
	},
	toolVulnIssueLinkDelete: {
		usage:       "Remove the link between an issue and a vulnerability, given issue_link_id (the vulnerability_link_id vulnerability.issue_link_list answers). Destructive: the link is gone and has to be created again, while the issue itself stays. " + vulnerabilityRESTIDGuidanceNumber,
		aliases:     []string{"unlink issue from vulnerability", "remove vulnerability issue link", "delete vulnerability issue link", "detach issue from vulnerability"},
		related:     []string{actionVulnIssueLinkList, actionVulnIssueLinkCreate},
		description: "Remove a link between an issue and a vulnerability. Requires confirmation. Returns: the removed link with both of its ends. See also: gitlab_vulnerability_issue_link_list, gitlab_vulnerability_issue_link_create.",
	},
	toolVulnAIDetectionUpdate: {
		usage:       "Record the result of an AI false positive detection on a vulnerability: confidence_score from 0 to 100 and a description of the reasoning, and optionally the origin that produced it (one flag per origin, ai_sast_fp_detection by default). A second result from the same origin updates its flag. Needs the Maintainer role on the vulnerability's project, and the route is a GitLab experiment. " + vulnerabilityRESTIDGuidanceNumber,
		aliases:     []string{"flag vulnerability as false positive", "record ai false positive detection", "update vulnerability ai detection", "set vulnerability false positive confidence"},
		related:     []string{actionVulnGet, actionVulnDismiss},
		description: "Record an AI false positive detection result on a vulnerability. Returns: GitLab's confirmation and whether the result created a new flag. See also: gitlab_get_vulnerability, gitlab_dismiss_vulnerability.",
	},
	toolVulnNoteList: {
		usage:       "List the comments and system notes on a vulnerability, a page at a time. activity_filter narrows to only_comments or only_activity, order_by takes created_at or updated_at and sort asc or desc. " + vulnerabilityRESTIDGuidanceNumber,
		aliases:     []string{"list vulnerability comments", "vulnerability notes", "read vulnerability discussion", "show comments on vulnerability"},
		related:     []string{actionVulnNoteGet, actionVulnNoteCreate, actionVulnGet},
		description: "List the notes on a vulnerability. Returns: notes with ID, author, body, system and internal flags, timestamps, and pagination. See also: gitlab_vulnerability_note_get, gitlab_vulnerability_note_create.",
		overrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("activity_filter", "all_notes", "only_comments", "only_activity"),
			toolutil.SchemaEnumOverride("order_by", "created_at", "updated_at"),
		},
	},
	toolVulnNoteGet: {
		usage:       "Read one note of a vulnerability by note_id. " + vulnerabilityRESTIDGuidanceNumber,
		aliases:     []string{"get vulnerability comment", "show vulnerability note", "fetch vulnerability note"},
		related:     []string{actionVulnNoteList, actionVulnNoteUpdate, actionVulnNoteDelete},
		description: "Get one note of a vulnerability. Returns: the note with author, body, flags and timestamps. See also: gitlab_vulnerability_note_list, gitlab_vulnerability_note_update.",
	},
	toolVulnNoteCreate: {
		usage:       "Comment on a vulnerability. GitLab keeps no internal notes on a vulnerability, so every note is visible to whoever can read the vulnerability. created_at backdates it and needs administrator or owner rights. " + vulnerabilityRESTIDGuidanceNumber,
		aliases:     []string{"comment on vulnerability", "add vulnerability note", "post vulnerability comment", "annotate vulnerability"},
		related:     []string{actionVulnNoteList, actionVulnGet},
		description: "Add a note to a vulnerability. Returns: the created note with ID, author, body and flags. See also: gitlab_vulnerability_note_list, gitlab_get_vulnerability.",
	},
	toolVulnNoteUpdate: {
		usage:       "Replace the body of a vulnerability note. Only its author can edit it, and a system note cannot be edited. " + vulnerabilityRESTIDGuidanceNumber,
		aliases:     []string{"edit vulnerability comment", "update vulnerability note", "amend vulnerability note"},
		related:     []string{actionVulnNoteGet, actionVulnNoteList, actionVulnNoteDelete},
		description: "Update a vulnerability note's body. Returns: the updated note. See also: gitlab_vulnerability_note_get, gitlab_vulnerability_note_delete.",
	},
	toolVulnNoteDelete: {
		usage:       "Permanently delete a vulnerability note. Destructive and irreversible: only its author or a Maintainer may, and a system note cannot be deleted. " + vulnerabilityRESTIDGuidanceNumber,
		aliases:     []string{"delete vulnerability comment", "remove vulnerability note", "delete vulnerability note"},
		related:     []string{actionVulnNoteList, actionVulnNoteGet},
		description: "Delete a vulnerability note. Requires confirmation. Returns: a deletion confirmation. See also: gitlab_vulnerability_note_list, gitlab_vulnerability_note_get.",
	},
	toolVulnExportProjectCreate: {
		usage:       "Export a project's vulnerabilities as csv (default) or pdf, optionally narrowed by filters (severity, state, report_type, scanner, has_issues and the rest) and, for a PDF, with report_data components. send_email mails the requester when it completes. " + vulnerabilityExportPollGuidance,
		aliases:     []string{"export project vulnerabilities", "download vulnerability report csv", "project vulnerability export pdf", "create vulnerability export"},
		related:     []string{actionVulnExportGet, actionVulnExportDownload, actionVulnList},
		description: "Create an export of a project's vulnerabilities. Returns: the export with ID, format, status and download link. See also: gitlab_vulnerability_export_get, gitlab_vulnerability_export_download.",
		overrides:   []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("export_format", exportFormats...)},
	},
	toolVulnExportGroupCreate: {
		usage:       "Export the vulnerabilities of a group's projects as csv (default) or pdf, with report_data components for a PDF. send_email mails the requester when it completes. " + vulnerabilityExportPollGuidance,
		aliases:     []string{"export group vulnerabilities", "group vulnerability report export", "group vulnerability csv"},
		related:     []string{actionVulnExportGet, actionVulnExportDownload, actionGroupGet},
		description: "Create an export of a group's vulnerabilities. Returns: the export with ID, format, status and download link. See also: gitlab_vulnerability_export_get, gitlab_vulnerability_export_download.",
		overrides:   []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("export_format", exportFormats...)},
	},
	toolVulnExportInstanceCreate: {
		usage:       "Export the vulnerabilities of the projects the caller selected in their own instance Security Dashboard, as csv (default) or pdf. GitLab removes the export at its expires_at. " + vulnerabilityExportPollGuidance,
		aliases:     []string{"export security dashboard vulnerabilities", "instance vulnerability export", "export all my vulnerabilities"},
		related:     []string{actionVulnExportGet, actionVulnExportDownload},
		description: "Create an export of the caller's instance Security Dashboard projects. Returns: the export with ID, format, status, expiry and download link. See also: gitlab_vulnerability_export_get, gitlab_vulnerability_export_download.",
		overrides:   []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("export_format", exportFormats...)},
	},
	toolVulnExportGet: {
		usage:       "Read a vulnerability export by export_id to see whether it finished: status is created, running, finished or failed, and GitLab answers 202 while it runs. Download it once finished.",
		aliases:     []string{"vulnerability export status", "check vulnerability export", "poll vulnerability export"},
		related:     []string{actionVulnExportDownload, actionVulnExportProjectCreate},
		description: "Get a vulnerability export. Returns: its status, format, timestamps, expiry and download link. See also: gitlab_vulnerability_export_download, gitlab_vulnerability_export_project_create.",
	},
	toolVulnExportDownload: {
		usage:       "Download the file of a finished vulnerability export by export_id: a CSV comes back as text and a PDF base64-encoded. GitLab answers 404 for an export that has not finished, and a file over 32 MiB is refused rather than cut.",
		aliases:     []string{"download vulnerability export", "get vulnerability export file", "fetch vulnerability csv"},
		related:     []string{actionVulnExportGet},
		description: "Download a finished vulnerability export. Returns: the file's content type, size and content (text, or base64 for a PDF). See also: gitlab_vulnerability_export_get.",
	},
	toolVulnArchiveExportCreate: {
		usage:       "Export a project's archived vulnerabilities (those GitLab moved out of the report after a year without change) over start_date to end_date, YYYY-MM-DD, as csv. " + vulnerabilityArchivePollGuidance,
		aliases:     []string{"export archived vulnerabilities", "vulnerability archive export", "download archived vulnerabilities"},
		related:     []string{actionVulnArchiveExportGet, actionVulnArchiveExportDownload, actionProjectGet},
		description: "Create an export of a project's archived vulnerabilities. Returns: the export with ID, format, status and download link. See also: gitlab_vulnerability_archive_export_get, gitlab_vulnerability_archive_export_download.",
		overrides: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("export_format", archiveExportFormats...),
			toolutil.SchemaFormatOverride("end_date", "date"),
		},
	},
	toolVulnArchiveExportGet: {
		usage:       "Read an archive export by export_id to see whether it finished, polling while its status is not finished.",
		aliases:     []string{"vulnerability archive export status", "check archive export", "poll archive export"},
		related:     []string{actionVulnArchiveExportDownload, actionVulnArchiveExportCreate},
		description: "Get a vulnerability archive export. Returns: its status, format, timestamps and download link. See also: gitlab_vulnerability_archive_export_download, gitlab_vulnerability_archive_export_create.",
	},
	toolVulnArchiveExportDownload: {
		usage:       "Download the CSV of a finished archive export by export_id. GitLab answers 404 for one that has not finished, and a file over 32 MiB is refused rather than cut.",
		aliases:     []string{"download vulnerability archive export", "get archived vulnerabilities csv"},
		related:     []string{actionVulnArchiveExportGet},
		description: "Download a finished vulnerability archive export. Returns: the file's content type, size and content. See also: gitlab_vulnerability_archive_export_get.",
	},
	toolVulnOccurrenceList: {
		usage:       "List the vulnerabilities (up to 100) affecting one dependency occurrence, an SBOM component found in a project, given its occurrence_id. dependency.list lists a project's dependencies with their vulnerabilities by name.",
		aliases:     []string{"vulnerabilities of dependency occurrence", "sbom occurrence vulnerabilities", "dependency component vulnerabilities"},
		related:     []string{actionDependencyList, actionVulnGet},
		description: "List the vulnerabilities of a dependency occurrence. Returns: each vulnerability's ID, name, severity and URL. See also: gitlab_list_project_dependencies, gitlab_get_vulnerability.",
	},
	toolVulnSASTScan: {
		usage:       "Scan one file's content for vulnerabilities with GitLab.com's SAST scanner service, given file_path relative to the project and its content. The route is a GitLab.com experiment reached through Cloud Connector: a self-managed instance without the service answers 401. It stores nothing.",
		aliases:     []string{"sast scan file", "scan file for vulnerabilities", "static analysis of file content", "run sast on code"},
		related:     []string{actionVulnList, actionProjectGet},
		description: "Scan a file's content with GitLab's SAST scanner service. Returns: the scanner's answer as GitLab relays it. See also: gitlab_list_vulnerabilities.",
	},
	toolVulnCreateFromFinding: {
		usage: "Create a vulnerability from a finding of the project that has none, given the finding's numeric finding_id. GitLab documents this REST API as being deprecated and unstable, and on a current GitLab report ingestion stores every finding with its vulnerability, so GitLab answers 400 for a finding that already has one." +
			" A vulnerability is read with vulnerability.get and listed with vulnerability.list.",
		aliases:     []string{"create vulnerability from finding", "promote finding to vulnerability", "new vulnerability for finding", "attach vulnerability to finding"},
		related:     []string{actionVulnList, actionVulnGet, actionSecurityFindingList},
		description: "Create a vulnerability from a finding that has none. Returns: the vulnerability with its state, severity, report type, project, finding and web URL. See also: gitlab_list_vulnerabilities, gitlab_get_vulnerability.",
	},
}
