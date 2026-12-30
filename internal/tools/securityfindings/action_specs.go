// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securityfindings

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs of this domain and of the sibling vulnerability,
// pipeline and project ones it cross-links to.
//
// The names leave the everyday words to the resources people ask about with
// them. find gives an action whose name spells every word of a query the first
// place, so one named due_date_set answers "set due date" before the update of
// an issue does, and one named confirm ties with vulnerability.confirm.
const (
	actionFindingList                    = "security_finding.list"
	actionFindingGet                     = "security_finding.get"
	actionFindingStateConfirm            = "security_finding.state_confirm"
	actionFindingStateDismiss            = "security_finding.state_dismiss"
	actionFindingStateResolve            = "security_finding.state_resolve"
	actionFindingStateRevert             = "security_finding.state_revert"
	actionFindingDetectedSeverityReplace = "security_finding.detected_severity_replace"

	actionFindingIssueCreate         = "security_finding.issue_create"
	actionFindingMergeRequestCreate  = "security_finding.merge_request_create"
	actionFindingExternalIssueCreate = "security_finding.external_issue_create"
	actionFindingSecretValidityCheck = "security_finding.secret_validity_check"
	actionFindingRemediationSchedule = "security_finding.remediation_schedule"

	actionVulnList            = "vulnerability.list"
	actionVulnGet             = "vulnerability.get"
	actionVulnIssueLinkCreate = "vulnerability.issue_link_create"
	actionVulnPipelineSummary = "vulnerability.pipeline_security_summary"
	actionVulnSeverityCount   = "vulnerability.severity_count"
	actionIntegrationGet      = "project.integration_get"
	actionIssueGet            = "issue.get"
	actionMergeRequestGet     = "merge_request.get"
	actionProjectGet          = "project.get"
)

const (
	// createsVulnerability is what every change to a finding with no
	// vulnerability does besides, which a caller has to know before asking.
	createsVulnerability = "A finding that has no vulnerability yet, such as one of a branch not merged, gets one."

	// backToDetected is what opening something from a finding does to a state
	// somebody set, which nothing in the action's name says.
	backToDetected = "A finding already confirmed, dismissed or resolved goes back to detected."

	// maintainerNote names who may change a finding, and developerNote who may
	// link one to an issue or ask for its token's status.
	maintainerNote = "Needs the Maintainer or the Security Manager role."
	developerNote  = "Needs the Developer or the Security Manager role."

	// since196 and since197 end the usage of an action with the release that
	// brought it.
	since196 = " Needs GitLab 19.6."
	since197 = " Needs GitLab 19.7."
)

// ActionSpecs returns canonical specs for security finding actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_list_security_findings: list a pipeline's security report findings.
		listSpec(toolutil.RouteAction(client, List)),
		// gitlab_security_finding_get: read one finding by its UUID.
		getSpec(toolutil.RouteAction(client, Get)),
		// gitlab_security_finding_state_confirm: confirm a finding.
		stateConfirmSpec(toolutil.RouteAction(client, Confirm)),
		// gitlab_security_finding_state_dismiss: dismiss a finding with a reason.
		stateDismissSpec(toolutil.RouteAction(client, Dismiss)),
		// gitlab_security_finding_state_resolve: mark a finding resolved.
		stateResolveSpec(toolutil.RouteAction(client, Resolve)),
		// gitlab_security_finding_state_revert: take a finding back to detected.
		stateRevertSpec(toolutil.RouteAction(client, Revert)),
		// gitlab_security_finding_detected_severity_replace: change a finding's severity.
		detectedSeverityReplaceSpec(toolutil.RouteAction(client, SeverityOverride)),
		// gitlab_security_finding_issue_create: open an issue from a finding.
		issueCreateSpec(toolutil.RouteAction(client, CreateIssue)),
		// gitlab_security_finding_merge_request_create: open a merge request with a finding's patch.
		mergeRequestCreateSpec(toolutil.RouteAction(client, CreateMergeRequest)),
		// gitlab_security_finding_external_issue_create: open a Jira issue from a finding.
		externalIssueCreateSpec(toolutil.RouteAction(client, CreateExternalIssue)),
		// gitlab_security_finding_secret_validity_check: ask whether a leaked token still works.
		secretValidityCheckSpec(toolutil.RouteAction(client, RefreshTokenStatus)),
		// gitlab_security_finding_remediation_schedule: set or remove the due dates of findings.
		remediationScheduleSpec(toolutil.RouteAction(client, SetDueDates)),
	}
}

// findingOptions are the options every action of the domain shares.
func findingOptions(tool string, aliases ...string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases:        append([]string{tool}, aliases...),
		Tags:           []string{"security", "finding"},
		OpenWorld:      true,
		Edition:        "ultimate",
		OwnerPackage:   "securityfindings",
		IndividualTool: toolutil.IndividualToolSpec{Name: tool, Title: toolutil.TitleFromName(tool)},
	}
}

// changeOptions are the options the actions that name a finding by its UUID
// share: where its two identifying parameters come from.
func changeOptions(tool string, aliases ...string) toolutil.ActionSpecOptions {
	opts := findingOptions(tool, aliases...)
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		"project_path": {
			SemanticRole:   "scope_project",
			ValueSource:    "Full path of the project whose pipeline reported the finding.",
			ExampleBinding: `params.project_path:"group/project"`,
		},
		"uuid": {
			SemanticRole:     "finding uuid",
			ValueSource:      "uuid of a finding security_finding.list or security_finding.get answered.",
			CommonConfusions: []string{"vulnerability_id is the vulnerability the finding became, which the vulnerability actions take"},
			ExampleBinding:   `params.uuid:"1c1b2c3d-0000-5000-8000-000000000000"`,
		},
	}
	return opts
}

// commentLengthOverride publishes the longest comment a state change takes,
// which [setComment] refuses a longer one by.
func commentLengthOverride() toolutil.InputSchemaOverride {
	return toolutil.SchemaPropertyOverride("comment", map[string]any{"maxLength": maxCommentRunes})
}

func listSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := findingOptions("gitlab_list_security_findings",
		"list pipeline security findings", "show security scan findings", "list SAST and DAST findings", "find security report findings for pipeline", "security findings of a pipeline")
	// Only the list carries the plural: asked for the findings of a pipeline,
	// find offers it before get, whose uuid nothing else answers.
	opts.Tags = append(opts.Tags, "findings")
	opts.Usage = "List the security report findings produced by one pipeline run. Filter by severity, scanner, state, or report_type (SAST, DAST, dependency scanning, container scanning, secret detection), sort by severity, and page through results when the prompt asks for a pipeline's scan findings or raw security report output. include adds what is not read by default, such as the severity_overrides people made and the issue_links and merge_request of the vulnerability a finding became. Each finding carries at most 100 severity_overrides and 100 issue_links, and nothing in the list says that it has more: security_finding.get does. Use vulnerability.pipeline_security_summary first for an aggregate count, then this action for individual findings, and security_finding.get for one of them in full."
	opts.RelatedActions = []string{actionFindingGet, actionVulnList, actionVulnPipelineSummary, actionVulnSeverityCount, actionProjectGet}
	opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		// PipelineSecurityReportFindingSort has these two values. Without
		// the override the canonical REST "sort" enum (asc, desc) is
		// injected, and the server itself would then refuse both of them.
		toolutil.SchemaEnumOverride("sort", "severity_desc", "severity_asc"),
		optionalFields.Override(),
		// The document sends state as [VulnerabilityState!], so a value
		// outside the enum is refused by GitLab; the schema says so
		// first rather than describing the values in prose and
		// accepting any string.
		toolutil.SchemaPropertyOverride("state", map[string]any{
			"items": map[string]any{
				"type": "string",
				"enum": []any{stateDetected, stateConfirmed, stateDismissed, stateResolved},
			},
		}),
	}
	opts.IndividualTool.Description = "List a pipeline's security report findings with severity, scanner, report-type and state filters, severity sorting and keyset pagination. Returns: matching findings with UUID, title, severity and original severity, report type, scanner, identifiers (CVE, CWE, OWASP), location, state, who dismissed it and why, evidence with the recorded HTTP exchange, proposed remediations, report links, and linked vulnerability state, plus the fields named in include. See also: gitlab_security_finding_get, gitlab_list_vulnerabilities, gitlab_pipeline_security_summary, gitlab_vulnerability_severity_count."
	return toolutil.NewReadActionSpec("list", route, opts)
}

func getSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := changeOptions("gitlab_security_finding_get",
		"get security finding", "show one security finding", "view security finding", "read a finding by uuid", "security finding details")
	opts.Usage = "Read one security finding of a pipeline by its UUID, with everything GitLab holds of it: evidence, proposed remediations, who dismissed it, the severity changes people made, its linked issues and its merge request. The pipeline is part of the address, so take pipeline_iid and uuid from the same security_finding.list answer. include adds the two fields that need a newer GitLab. For the vulnerability a finding became, vulnerability.get reads more, its state history included."
	opts.RelatedActions = []string{
		actionFindingList, actionFindingStateConfirm, actionFindingStateDismiss, actionFindingDetectedSeverityReplace,
		actionFindingSecretValidityCheck, actionFindingRemediationSchedule, actionVulnGet,
	}
	opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{getOptionalFields.Override()}
	opts.IndividualTool.Description = "Get one security finding of a pipeline by UUID. Returns: title, description, severity and original severity, report type, scanner, identifiers, location, state, who dismissed it and why, evidence with the recorded HTTP exchange, proposed remediations with their patch, a leaked token's status, severity changes, linked issues, merge request and the vulnerability it became, plus the fields named in include. See also: gitlab_list_security_findings, gitlab_security_finding_state_confirm, gitlab_security_finding_state_dismiss, gitlab_get_vulnerability."
	return toolutil.NewReadActionSpec("get", route, opts)
}

func stateConfirmSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := changeOptions("gitlab_security_finding_state_confirm",
		"confirm security finding", "confirm a scan finding", "mark finding as real vulnerability")
	opts.Usage = "Confirm a security finding by its UUID, so the vulnerability it is becomes confirmed. Use it for a finding of a pipeline or a merge request that the default branch does not hold yet. By vulnerability ID, vulnerability.confirm does the same. " + createsVulnerability + " " + maintainerNote + since196
	opts.RelatedActions = []string{actionFindingGet, actionFindingStateDismiss, actionFindingStateResolve, actionFindingStateRevert}
	opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{commentLengthOverride()}
	opts.IndividualTool.Description = "Confirm a security finding by UUID, creating its vulnerability when it has none. Returns: the finding with its new state and its vulnerability. See also: gitlab_security_finding_get, gitlab_security_finding_state_dismiss, gitlab_confirm_vulnerability."
	return toolutil.NewUpdateActionSpec("state_confirm", route, opts)
}

func stateDismissSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := changeOptions("gitlab_security_finding_state_dismiss",
		"dismiss security finding", "ignore a scan finding", "mark finding as false positive")
	opts.Usage = "Dismiss a security finding by its UUID, with a dismissal_reason and a comment. Use it to triage a finding of a pipeline or a merge request that the default branch does not hold yet. Dismissing one already dismissed replaces the reason and the comment given, and keeps the one left out. By vulnerability ID, vulnerability.dismiss dismisses it too, and removes the one left out. " + createsVulnerability + " " + maintainerNote + since197
	opts.RelatedActions = []string{actionFindingGet, actionFindingStateConfirm, actionFindingStateResolve, actionFindingStateRevert}
	opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		commentLengthOverride(),
		toolutil.SchemaEnumOverride("dismissal_reason", dismissalReasons...),
	}
	opts.IndividualTool.Description = "Dismiss a security finding by UUID with a reason, creating its vulnerability when it has none. Returns: the finding with its new state, who dismissed it, when and why, and its vulnerability. See also: gitlab_security_finding_get, gitlab_security_finding_state_revert, gitlab_dismiss_vulnerability."
	return toolutil.NewUpdateActionSpec("state_dismiss", route, opts)
}

func stateResolveSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := changeOptions("gitlab_security_finding_state_resolve",
		"resolve security finding", "mark finding as fixed", "close a scan finding")
	opts.Usage = "Mark a security finding resolved by its UUID. Use it for a finding of a pipeline or a merge request that the default branch does not hold yet. By vulnerability ID, vulnerability.resolve does the same. " + createsVulnerability + " " + maintainerNote + since196
	opts.RelatedActions = []string{actionFindingGet, actionFindingStateConfirm, actionFindingStateDismiss, actionFindingStateRevert}
	opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{commentLengthOverride()}
	opts.IndividualTool.Description = "Mark a security finding resolved by UUID, creating its vulnerability when it has none. Returns: the finding with its new state and its vulnerability. See also: gitlab_security_finding_get, gitlab_security_finding_state_revert, gitlab_resolve_vulnerability."
	return toolutil.NewUpdateActionSpec("state_resolve", route, opts)
}

func stateRevertSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := changeOptions("gitlab_security_finding_state_revert",
		"revert security finding to detected", "undo finding dismissal", "reopen a scan finding")
	opts.Usage = "Take a confirmed, dismissed or resolved security finding back to detected by its UUID, which undoes a dismissal among others. A finding that never became a vulnerability is detected already, and GitLab answers it unchanged. vulnerability.revert does the same by vulnerability ID. " + maintainerNote + since197
	opts.RelatedActions = []string{actionFindingGet, actionFindingStateConfirm, actionFindingStateDismiss, actionFindingStateResolve}
	opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{commentLengthOverride()}
	opts.IndividualTool.Description = "Take a security finding back to detected by UUID, undoing a confirmation, a dismissal or a resolution. Returns: the finding with its new state and its vulnerability. See also: gitlab_security_finding_get, gitlab_security_finding_state_dismiss, gitlab_revert_vulnerability."
	return toolutil.NewUpdateActionSpec("state_revert", route, opts)
}

func detectedSeverityReplaceSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := changeOptions("gitlab_security_finding_detected_severity_replace",
		"change finding severity", "override severity of a security finding", "raise or lower a finding's severity")
	opts.Tags = append(opts.Tags, "vulnerability", "finding_severity", "vulnerability_severity", "set_vulnerability_severity", "change_vulnerability_severity")
	opts.Usage = "Change the severity of a security finding, and of the vulnerability it is, by the finding's UUID. GitLab keeps every change, which security_finding.get answers as severity_overrides, and original_severity stays what the scanner reported. Naming the severity it already has changes nothing. " + createsVulnerability + " " + maintainerNote + since197
	opts.RelatedActions = []string{actionFindingGet, actionFindingList, actionFindingStateDismiss, actionVulnGet}
	opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("severity", findingSeverities...)}
	opts.IndividualTool.Description = "Change the severity of a security finding by UUID, creating its vulnerability when it has none. Returns: the finding with its new and its original severity and its vulnerability. See also: gitlab_security_finding_get, gitlab_list_security_findings, gitlab_get_vulnerability."
	return toolutil.NewUpdateActionSpec("detected_severity_replace", route, opts)
}

// issueOptions are the options of the two actions whose mutation takes the
// project as an ID rather than a path.
func issueOptions(tool string, aliases ...string) toolutil.ActionSpecOptions {
	opts := changeOptions(tool, aliases...)
	delete(opts.ParameterGuidance, "project_path")
	opts.ParameterGuidance["project_id"] = toolutil.ParameterGuidance{
		SemanticRole:     "scope_project",
		ValueSource:      "ID of the project whose pipeline reported the finding, as project.get answers it.",
		CommonConfusions: []string{"a project path is refused here, unlike the project_path the other finding actions take"},
		ExampleBinding:   "params.project_id:42",
	}
	return opts
}

func issueCreateSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := issueOptions("gitlab_security_finding_issue_create",
		"create issue from security finding", "open an issue for a scan finding", "track a finding in an issue")
	opts.Usage = "Open a GitLab issue from a security finding by its UUID and link the two. GitLab writes the title and the description and makes the issue confidential. " + createsVulnerability + " " + backToDetected + " vulnerability.issue_link_create links an issue that exists already. " + developerNote
	opts.RelatedActions = []string{actionFindingGet, actionIssueGet, actionFindingMergeRequestCreate, actionFindingExternalIssueCreate, actionVulnIssueLinkCreate}
	opts.IndividualTool.Description = "Open a confidential GitLab issue from a security finding by UUID, creating its vulnerability when it has none and linking the issue to it. Returns: the issue's IID, title, state and URL. See also: gitlab_security_finding_get, gitlab_security_finding_merge_request_create, gitlab_issue_get."
	return toolutil.NewCreateActionSpec("issue_create", route, opts)
}

func mergeRequestCreateSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := changeOptions("gitlab_security_finding_merge_request_create",
		"create merge request from security finding", "fix finding with a merge request", "apply the fix of a security finding")
	opts.Usage = "Open a merge request that applies the patch the scanner proposed for a security finding, by the finding's UUID. GitLab commits the first patch of the finding's remediations to a new branch of its own naming and targets the default branch. Read security_finding.get first: a finding whose remediations hold no diff is refused. " + createsVulnerability + " " + backToDetected + " " + maintainerNote + since197
	opts.RelatedActions = []string{actionFindingGet, actionMergeRequestGet, actionFindingIssueCreate, actionFindingStateResolve}
	opts.IndividualTool.Description = "Open a merge request with the patch a scanner proposed for a security finding, by UUID, creating the finding's vulnerability when it has none. Returns: the merge request's IID, title, state and URL. See also: gitlab_security_finding_get, gitlab_security_finding_issue_create, gitlab_mr_get."
	return toolutil.NewCreateActionSpec("merge_request_create", route, opts)
}

func externalIssueCreateSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := issueOptions("gitlab_security_finding_external_issue_create",
		"create Jira issue from security finding", "open a Jira ticket for a scan finding", "track a finding in Jira")
	opts.Tags = append(opts.Tags, "jira", "jira_issue", "jira_finding")
	opts.Usage = "Open a Jira issue from a security finding by its UUID and link the two. The project's Jira integration has to be active and set to create issues from vulnerabilities, which project.integration_get reads. For an issue in GitLab use security_finding.issue_create. " + createsVulnerability + " " + backToDetected + " GitLab does both before it asks Jira, so they stay when Jira refuses. " + developerNote
	opts.RelatedActions = []string{actionFindingGet, actionFindingIssueCreate, actionIntegrationGet}
	opts.IndividualTool.Description = "Open a Jira issue from a security finding by UUID, creating its vulnerability when it has none and linking the issue to it. Returns: the link's ID and type, and the Jira issue's key, title, status and URL. See also: gitlab_security_finding_get, gitlab_security_finding_issue_create, gitlab_get_integration."
	return toolutil.NewCreateActionSpec("external_issue_create", route, opts)
}

func secretValidityCheckSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := changeOptions("gitlab_security_finding_secret_validity_check",
		"check if leaked token is active", "refresh secret finding token status", "verify a leaked secret")
	opts.Tags = append(opts.Tags, "leaked", "leaked_secret", "verify_leaked_secret")
	opts.Usage = "Ask whether the token a secret detection finding exposed still works, by the finding's UUID. GitLab asks the service that issued it and answers ACTIVE, INACTIVE or UNKNOWN. To read the last answer without asking again, use security_finding.get. Needs validity checks turned on in the project, and GitLab 19.7. " + developerNote
	opts.RelatedActions = []string{actionFindingGet, actionFindingList, actionFindingStateDismiss, actionFindingStateResolve}
	opts.IndividualTool.Description = "Ask whether the token a secret detection finding exposed still works, by UUID. Returns: the token's status and when GitLab last verified it. See also: gitlab_security_finding_get, gitlab_list_security_findings, gitlab_security_finding_state_resolve."
	return toolutil.NewUpdateActionSpec("secret_validity_check", route, opts)
}

// remediationScheduleSpec names the due date in its aliases and tags only
// beside the finding or the vulnerability it is of. A due date alone is an
// issue's, an epic's or a milestone's.
func remediationScheduleSpec(route toolutil.ActionRoute) toolutil.ActionSpec {
	opts := findingOptions("gitlab_security_finding_remediation_schedule",
		"set due date of security finding", "remove due date of security finding", "change due date of vulnerability", "bulk set vulnerability due dates")
	opts.Tags = append(opts.Tags, "vulnerability", "finding_due", "finding_due_date", "set_finding_due_date",
		"vulnerability_due", "vulnerability_due_date", "set_vulnerability_due_date")
	opts.ParameterGuidance = map[string]toolutil.ParameterGuidance{
		"updates": {
			SemanticRole:     "due dates by finding",
			ValueSource:      "One item per finding: finding_uuid from security_finding.list, with either due_date or clear_due_date.",
			CommonConfusions: []string{"an item that names no date is refused rather than read as a removal, which clear_due_date: true asks for"},
			ExampleBinding:   `params.updates:[{"finding_uuid":"1c1b2c3d-0000-5000-8000-000000000000","due_date":"2027-01-31"}]`,
		},
	}
	opts.Usage = "Set or remove the due dates of up to 1000 security findings of a project in one call, each by its UUID. Only a finding that is a vulnerability already takes one, so confirm a finding of a branch not merged first. GitLab changes those it can: read errors, which names each it did not and why, since the call succeeds either way. vulnerability.get answers the date when include names due_date. " + maintainerNote + " Needs GitLab 18.11, where an administrator has to turn on the vulnerability_finding_set_due_dates_api feature flag. From 19.0 there is no flag."
	opts.RelatedActions = []string{actionFindingList, actionFindingStateConfirm, actionVulnGet, actionVulnList}
	opts.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		toolutil.SchemaPropertyOverride("updates", map[string]any{"minItems": 1, "maxItems": maxDueDateUpdates}),
		toolutil.SchemaPatternOverride("updates.finding_uuid", findingUUIDPattern),
		toolutil.SchemaFormatOverride("updates.due_date", "date"),
	}
	opts.IndividualTool.Description = "Set or remove the due dates of up to 1000 security findings of a project. Returns: how many dates were set, removed and skipped, and the findings not changed with GitLab's reason. See also: gitlab_list_security_findings, gitlab_security_finding_state_confirm, gitlab_get_vulnerability."
	return toolutil.NewUpdateActionSpec("remediation_schedule", route, opts)
}
