// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securityfindings

import "github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"

// The fields of a finding a caller asks for by name. queryListFindings says
// which GitLab each needs; a page whose fields cost more than GitLab answers
// is refused before it is asked.

// optionalFields are the fields the list reads on request.
var optionalFields = toolutil.GraphQLOptionalFields{
	{Name: "unverified", Cost: 1},
	{Name: "validity_display_state", Cost: 1},
	{Name: "severity_overrides", Cost: 18},
	{Name: "issue_links", Cost: 8},
	{Name: "merge_request", Cost: 5},
	{Name: "ai_resolution", Cost: 2},
}

// listCost is the complexity of the document before its optional fields.
// GitLab takes ten off a query that names its pipeline, which is what leaves
// the fixed part below zero.
var listCost = toolutil.GraphQLPageCost{Fixed: -7, PerPage: 105}

// optionalFlags declares the flag of every optional field, and optionalSelection
// selects each behind its own.
const (
	optionalFlags = `
  $withUnverified: Boolean = false
  $withValidityDisplayState: Boolean = false
  $withSeverityOverrides: Boolean = false
  $withIssueLinks: Boolean = false
  $withMergeRequest: Boolean = false
  $withAiResolution: Boolean = false`

	optionalSelection = `
          unverified @include(if: $withUnverified)
          validityDisplayState @include(if: $withValidityDisplayState)
          aiResolutionAvailable @include(if: $withAiResolution)
          aiResolutionEnabled @include(if: $withAiResolution)
          severityOverrides @include(if: $withSeverityOverrides) {` + toolutil.VulnerabilitySeverityOverridesSelection + `}
          issueLinks @include(if: $withIssueLinks) {` + toolutil.VulnerabilityIssueLinksSelection + `}
          mergeRequest @include(if: $withMergeRequest) {` + toolutil.VulnerabilityReferenceSelection + `}`
)

// gqlOptionalFields decodes what optionalSelection selects.
type gqlOptionalFields struct {
	Unverified            *bool                                           `json:"unverified"`
	ValidityDisplayState  string                                          `json:"validityDisplayState"`
	AIResolutionAvailable *bool                                           `json:"aiResolutionAvailable"`
	AIResolutionEnabled   *bool                                           `json:"aiResolutionEnabled"`
	SeverityOverrides     *toolutil.GraphQLVulnerabilitySeverityOverrides `json:"severityOverrides"`
	IssueLinks            *toolutil.GraphQLVulnerabilityIssueLinks        `json:"issueLinks"`
	MergeRequest          *toolutil.GraphQLVulnerabilityReference         `json:"mergeRequest"`
}

// OptionalItem holds the fields a caller asked for in include. Each is absent
// when it was not asked for and when GitLab has no value for it. GitLab reads
// the issues and the merge request off the vulnerability the finding became,
// so a finding that became none has neither.
type OptionalItem struct {
	Unverified           *bool                                          `json:"unverified,omitempty"`
	ValidityDisplayState string                                         `json:"validity_display_state,omitempty"`
	AIResolution         *toolutil.AIResolutionOutput                   `json:"ai_resolution,omitempty"`
	SeverityOverrides    []toolutil.VulnerabilitySeverityOverrideOutput `json:"severity_overrides,omitempty"`
	IssueLinks           []toolutil.VulnerabilityIssueLinkOutput        `json:"issue_links,omitempty"`
	MergeRequest         *toolutil.VulnerabilityReferenceOutput         `json:"merge_request,omitempty"`
}

// nulled counts the entries inside a finding GitLab answered null, which its
// item leaves out.
func (n gqlFindingNode) nulled() int {
	return n.SeverityOverrides.Nulled() + n.IssueLinks.Nulled()
}

// item converts the fields the caller asked for.
func (f gqlOptionalFields) item() OptionalItem {
	return OptionalItem{
		Unverified:           f.Unverified,
		ValidityDisplayState: f.ValidityDisplayState,
		AIResolution:         toolutil.NewAIResolutionOutput(f.AIResolutionAvailable, f.AIResolutionEnabled),
		SeverityOverrides:    f.SeverityOverrides.Output(),
		IssueLinks:           f.IssueLinks.Output(),
		MergeRequest:         f.MergeRequest.Output(),
	}
}
