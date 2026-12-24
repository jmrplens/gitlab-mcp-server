// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securityfindings

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs of the sibling vulnerability and project domains, which
// are what this package cross-links to. Its own security_finding.list is not
// here: an action does not name itself among its related actions, and the
// cross-link in the other direction is declared by internal/tools/vulnerabilities.
const (
	actionVulnList            = "vulnerability.list"
	actionVulnPipelineSummary = "vulnerability.pipeline_security_summary"
	actionVulnSeverityCount   = "vulnerability.severity_count"
	actionProjectGet          = "project.get"
)

// ActionSpecs returns canonical specs for security finding actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// gitlab_list_security_findings — list a pipeline's security report findings.
		toolutil.NewReadActionSpec("list", toolutil.RouteAction(client, List), toolutil.ActionSpecOptions{
			Aliases: []string{
				"gitlab_list_security_findings",
				"list pipeline security findings",
				"show security scan findings",
				"list SAST and DAST findings",
				"find security report findings for pipeline",
			},
			Usage:          "List the security report findings produced by one pipeline run. Filter by severity, scanner, state, or report_type (SAST, DAST, dependency scanning, container scanning, secret detection), sort by severity, and page through results when the prompt asks for a pipeline's scan findings or raw security report output. include adds what is not read by default, such as the severity_overrides people made and the issue_links and merge_request of the vulnerability a finding became. Use vulnerability.pipeline_security_summary first for an aggregate count, then this action for individual findings.",
			Tags:           []string{"security", "finding"},
			RelatedActions: []string{actionVulnList, actionVulnPipelineSummary, actionVulnSeverityCount, actionProjectGet},
			OpenWorld:      true,
			Edition:        "premium",
			OwnerPackage:   "securityfindings",
			// PipelineSecurityReportFindingSort has these two values. Without
			// the override the canonical REST "sort" enum (asc, desc) is
			// injected, and the server itself would then refuse both of them.
			InputSchemaOverrides: []toolutil.InputSchemaOverride{
				toolutil.SchemaEnumOverride("sort", "severity_desc", "severity_asc"),
				optionalFields.Override(),
				// The document sends state as [VulnerabilityState!], so a value
				// outside the enum is refused by GitLab; the schema says so
				// first rather than describing the values in prose and
				// accepting any string.
				toolutil.SchemaPropertyOverride("state", map[string]any{
					"items": map[string]any{
						"type": "string",
						"enum": []any{"DETECTED", "CONFIRMED", "DISMISSED", "RESOLVED"},
					},
				}),
			},
			IndividualTool: toolutil.IndividualToolSpec{
				Name:        "gitlab_list_security_findings",
				Title:       toolutil.TitleFromName("gitlab_list_security_findings"),
				Description: "List a pipeline's security report findings with severity, scanner, report-type and state filters, severity sorting and keyset pagination. Returns: matching findings with UUID, title, severity and original severity, report type, scanner, identifiers (CVE, CWE, OWASP), location, state, who dismissed it and why, evidence with the recorded HTTP exchange, proposed remediations, report links, and linked vulnerability state, plus the fields named in include. See also: gitlab_list_vulnerabilities, gitlab_pipeline_security_summary, gitlab_vulnerability_severity_count.",
			},
		}),
	}
}
