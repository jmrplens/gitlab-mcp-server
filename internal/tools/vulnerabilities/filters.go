// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package vulnerabilities

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The filters GitLab takes on a vulnerability list and on a count by
// severity, which are the same ones. Resolvers::VulnerabilitiesResolver and
// Resolvers::VulnerabilitySeveritiesCountResolver share their validation
// (VulnerabilityFilterable), and it splits the filters in two: those it
// answers from the database, and the advanced ones, which it refuses unless
// the instance has advanced vulnerability management, the search index over
// vulnerabilities.
//
// Three arguments GitLab declares are not offered: clusterId, which the
// resolver takes and never reads; projectId on a project, which only repeats
// the project; and securityAttributesFilters on a project, which GitLab
// refuses.

// filterVariables and filterArguments declare and spend the filters GitLab
// answers from the database. Every document that filters vulnerabilities is
// written around them and trimmed to the filters a call gives
// ([toolutil.TrimGraphQLDocument]), so naming them all costs a caller that
// uses none of them nothing.
const (
	filterVariables = `
  $severity: [VulnerabilitySeverity!]
  $state: [VulnerabilityState!]
  $scanner: [String!]
  $scannerId: [VulnerabilitiesScannerID!]
  $reportType: [VulnerabilityReportType!]
  $clusterAgentId: [ClustersAgentID!]
  $dismissalReason: [VulnerabilityDismissalReason!]
  $owaspTopTen: [VulnerabilityOwaspTop10!]
  $hasIssues: Boolean
  $hasMergeRequest: Boolean
  $hasRemediations: Boolean
  $hasResolution: Boolean
  $hasAiResolution: Boolean`
	filterArguments = `
      severity: $severity
      state: $state
      scanner: $scanner
      scannerId: $scannerId
      reportType: $reportType
      clusterAgentId: $clusterAgentId
      dismissalReason: $dismissalReason
      owaspTopTen: $owaspTopTen
      hasIssues: $hasIssues
      hasMergeRequest: $hasMergeRequest
      hasRemediations: $hasRemediations
      hasResolution: $hasResolution
      hasAiResolution: $hasAiResolution`
)

// advancedFilterVariables and advancedFilterArguments are the filters a
// project and a group take besides. All but image are GitLab's advanced ones
// or, for identifierName, answered from the database only for a project or a
// small group.
const (
	advancedFilterVariables = `
  $image: [String!]
  $identifierName: String
  $owaspTopTen2021: [VulnerabilityOwasp2021Top10!]
  $owaspTopTen2025: [VulnerabilityOwasp2025Top10!]
  $reachability: ReachabilityType
  $validityCheck: [VulnerabilityFindingTokenStatusState!]
  $policyViolations: [PolicyViolations!]
  $policyAutoDismissed: Boolean
  $falsePositive: Boolean
  $malware: Boolean
  $dueDateAfter: Date
  $dueDateBefore: Date
  $dueDateWildcard: VulnerabilityDueDateWildcardId
  $trackedRefIds: [SecurityProjectTrackedContextID!]
  $trackedRefsScope: SecurityTrackedRefScope
  $securityBoundary: [VulnerabilitySecurityBoundaryFilter!]
  $authentication: [VulnerabilityAuthenticationFilter!]
  $authorization: [VulnerabilityAuthorizationFilter!]
  $sensitiveData: [VulnerabilitySensitiveDataFilter!]`
	advancedFilterArguments = `
      image: $image
      identifierName: $identifierName
      owaspTopTen2021: $owaspTopTen2021
      owaspTopTen2025: $owaspTopTen2025
      reachability: $reachability
      validityCheck: $validityCheck
      policyViolations: $policyViolations
      policyAutoDismissed: $policyAutoDismissed
      falsePositive: $falsePositive
      malware: $malware
      dueDateAfter: $dueDateAfter
      dueDateBefore: $dueDateBefore
      dueDateWildcard: $dueDateWildcard
      trackedRefIds: $trackedRefIds
      trackedRefsScope: $trackedRefsScope
      securityBoundary: $securityBoundary
      authentication: $authentication
      authorization: $authorization
      sensitiveData: $sensitiveData`
)

// FilterInput holds the vulnerability filters GitLab answers on every scope.
type FilterInput struct {
	Severity        []string               `json:"severity,omitempty" jsonschema:"Filter by severity: CRITICAL, HIGH, MEDIUM, LOW, INFO, UNKNOWN"`
	State           []string               `json:"state,omitempty" jsonschema:"Filter by state: DETECTED, CONFIRMED, DISMISSED, RESOLVED"`
	Scanner         []string               `json:"scanner,omitempty" jsonschema:"Filter by scanner external IDs"`
	ScannerGID      []toolutil.StringOrInt `json:"scanner_gid,omitempty" jsonschema:"Filter by scanner record: numeric IDs or global IDs (gid://gitlab/Vulnerabilities::Scanner/7), the scanner.id of a vulnerability. scanner takes the external ID instead"`
	ReportType      []string               `json:"report_type,omitempty" jsonschema:"Filter by report type: SAST, DAST, DEPENDENCY_SCANNING, CONTAINER_SCANNING, CONTAINER_SCANNING_FOR_REGISTRY, SECRET_DETECTION, COVERAGE_FUZZING, API_FUZZING, CLUSTER_IMAGE_SCANNING, SARIF, GENERIC"`
	ClusterAgentID  []toolutil.StringOrInt `json:"cluster_agent_id,omitempty" jsonschema:"Filter by the cluster agent that scanned: numeric IDs or global IDs (gid://gitlab/Clusters::Agent/3). Only CLUSTER_IMAGE_SCANNING vulnerabilities have one"`
	DismissalReason []string               `json:"dismissal_reason,omitempty" jsonschema:"Filter dismissed vulnerabilities by reason. With state, GitLab answers those in any of the states or dismissed for any of the reasons"`
	OwaspTopTen     []string               `json:"owasp_top_ten,omitempty" jsonschema:"Filter by OWASP Top 10 2017 category. NONE, sent alone, matches vulnerabilities in no category"`
	HasIssues       *bool                  `json:"has_issues,omitempty" jsonschema:"Filter by whether a linked issue exists"`
	HasMergeRequest *bool                  `json:"has_merge_request,omitempty" jsonschema:"Filter by whether a linked merge request exists"`
	HasRemediations *bool                  `json:"has_remediations,omitempty" jsonschema:"Filter by whether the scanner proposed a fix"`
	HasResolution   *bool                  `json:"has_resolution,omitempty" jsonschema:"Filter by whether a resolution exists"`
	HasAIResolution *bool                  `json:"has_ai_resolution,omitempty" jsonschema:"Filter by whether GitLab Duo can propose a resolution"`
}

// AdvancedFilterInput holds the filters a project and a group take and the
// instance Security Dashboard does not. Each that needs the search index, or
// a GitLab newer than the list itself does, says so, because GitLab refuses
// the whole request without it.
type AdvancedFilterInput struct {
	Image               []string               `json:"image,omitempty" jsonschema:"Filter by container image, as location.file names it. Only container and cluster image scans have one"`
	IdentifierName      string                 `json:"identifier_name,omitempty" jsonschema:"Filter by an identifier's exact name, such as CVE-2026-1234 or CWE-89. A group with more than 20,000 vulnerabilities needs advanced search"`
	OwaspTopTen2021     []string               `json:"owasp_top_ten_2021,omitempty" jsonschema:"Filter by OWASP Top 10 2021 category. NONE is sent alone. Older records carry the unpadded names (A1_2021). Needs advanced search"`
	OwaspTopTen2025     []string               `json:"owasp_top_ten_2025,omitempty" jsonschema:"Filter by OWASP Top 10 2025 category. NONE is sent alone. Needs advanced search and GitLab 19.0"`
	Reachability        string                 `json:"reachability,omitempty" jsonschema:"Filter dependency vulnerabilities by whether the code uses the component. Needs advanced search"`
	ValidityCheck       []string               `json:"validity_check,omitempty" jsonschema:"Filter leaked secrets by whether the token still works. Needs advanced search"`
	PolicyViolations    []string               `json:"policy_violations,omitempty" jsonschema:"Filter by security policy violation: DISMISSED_IN_MR, a violation bypassed in its merge request. Needs advanced search"`
	PolicyAutoDismissed *bool                  `json:"policy_auto_dismissed,omitempty" jsonschema:"Filter by whether a security policy dismissed it. Needs advanced search and a project in a group"`
	FalsePositive       *bool                  `json:"false_positive,omitempty" jsonschema:"Filter by whether it is flagged as a likely false positive. Needs advanced search and a project in a group"`
	Malware             *bool                  `json:"malware,omitempty" jsonschema:"Filter by whether the vulnerable package is malware. Needs advanced search and GitLab 19.0, and cannot be combined with tracked_refs_scope ALL_REFS"`
	DueDateAfter        string                 `json:"due_date_after,omitempty" jsonschema:"Only vulnerabilities due on or after this date, YYYY-MM-DD. Needs advanced search, GitLab 19.6 and its vulnerability_due_date_filter feature flag"`
	DueDateBefore       string                 `json:"due_date_before,omitempty" jsonschema:"Only vulnerabilities due on or before this date, YYYY-MM-DD. Same needs as due_date_after"`
	DueDateWildcard     string                 `json:"due_date_wildcard,omitempty" jsonschema:"ANY for vulnerabilities with a due date, NONE for those without. Cannot be combined with due_date_after or due_date_before. Same needs as due_date_after"`
	TrackedRefIDs       []toolutil.StringOrInt `json:"tracked_ref_ids,omitempty" jsonschema:"Filter by the tracked branches or tags they were found on: numeric IDs or global IDs (gid://gitlab/Security::ProjectTrackedContext/5). Needs advanced search, GitLab 18.11 and its vulnerabilities_across_contexts feature flag"`
	TrackedRefsScope    string                 `json:"tracked_refs_scope,omitempty" jsonschema:"DEFAULT_BRANCHES, or ALL_REFS for every tracked branch and tag. Same needs as tracked_ref_ids"`
	SecurityBoundary    []string               `json:"security_boundary,omitempty" jsonschema:"Filter by who can reach the vulnerable component. Needs advanced search, GitLab 19.6 and its vulnerability_report_security_context_filters feature flag, and cannot be combined with tracked_refs_scope ALL_REFS"`
	Authentication      []string               `json:"authentication,omitempty" jsonschema:"Filter by whether the component requires authentication. Same needs and limits as security_boundary"`
	Authorization       []string               `json:"authorization,omitempty" jsonschema:"Filter by whether the component requires elevated privileges. Same needs and limits as security_boundary"`
	SensitiveData       []string               `json:"sensitive_data,omitempty" jsonschema:"Filter by whether the component handles sensitive data. Same needs and limits as security_boundary"`
}

// The values of the closed filters, each a GraphQL enum of GitLab's.
// TestFilterEnums_HeldToThePinnedSchema compares every one with the schema.
//
// The 2021 list names nine categories twice. GitLab moved to padded numbers
// and still files older records under the unpadded ones, so the two spellings
// find different vulnerabilities.
var (
	severityValues         = []string{"CRITICAL", "HIGH", "MEDIUM", "LOW", "INFO", "UNKNOWN"}
	stateValues            = []string{"DETECTED", "CONFIRMED", "DISMISSED", "RESOLVED"}
	reportTypeValues       = []string{"SAST", "DAST", "DEPENDENCY_SCANNING", "CONTAINER_SCANNING", "CONTAINER_SCANNING_FOR_REGISTRY", "SECRET_DETECTION", "COVERAGE_FUZZING", "API_FUZZING", "CLUSTER_IMAGE_SCANNING", "SARIF", "GENERIC"}
	owasp2017Values        = []string{"A1_2017", "A2_2017", "A3_2017", "A4_2017", "A5_2017", "A6_2017", "A7_2017", "A8_2017", "A9_2017", "A10_2017", owaspNone}
	owasp2021Values        = []string{"A01_2021", "A02_2021", "A03_2021", "A04_2021", "A05_2021", "A06_2021", "A07_2021", "A08_2021", "A09_2021", "A10_2021", "A1_2021", "A2_2021", "A3_2021", "A4_2021", "A5_2021", "A6_2021", "A7_2021", "A8_2021", "A9_2021", owaspNone}
	owasp2025Values        = []string{"A01_2025", "A02_2025", "A03_2025", "A04_2025", "A05_2025", "A06_2025", "A07_2025", "A08_2025", "A09_2025", "A10_2025", owaspNone}
	reachabilityValues     = []string{"IN_USE", "NOT_FOUND", "UNKNOWN"}
	validityCheckValues    = []string{"ACTIVE", "INACTIVE", "UNKNOWN"}
	policyViolationValues  = []string{"DISMISSED_IN_MR"}
	dueDateWildcardValues  = []string{"ANY", "NONE"}
	trackedRefsScopeValues = []string{"DEFAULT_BRANCHES", trackedRefsAll}
	securityBoundaryValues = []string{"USER_INPUT", "NETWORK_ACCESS", "PARTNER_BOUNDARY", "TRUSTED_SERVICE", "INTERNAL_ONLY", "ISOLATED", "UNKNOWN"}
	authenticationValues   = []string{"REQUIRED", "NOT_REQUIRED", "UNKNOWN"}
	authorizationValues    = []string{"STANDARD", "ELEVATED", "UNKNOWN"}
	sensitiveDataValues    = []string{"SENSITIVE", "NOT_SENSITIVE", "UNKNOWN"}
)

const (
	// owaspNone asks for the vulnerabilities in no OWASP category. GitLab
	// refuses it beside a category.
	owaspNone = "NONE"
	// trackedRefsAll widens a list to every tracked ref, which GitLab refuses
	// beside the filters it only computes for default branches.
	trackedRefsAll = "ALL_REFS"
)

// The types of the global IDs the filters take.
const (
	scannerGIDType      = "Vulnerabilities::Scanner"
	clusterAgentGIDType = "Clusters::Agent"
	trackedRefGIDType   = "Security::ProjectTrackedContext"
)

// filterEnumOverrides publishes the values of the filters every scope takes.
func filterEnumOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		itemsEnumOverride("severity", severityValues),
		itemsEnumOverride("state", stateValues),
		itemsEnumOverride("report_type", reportTypeValues),
		itemsEnumOverride("dismissal_reason", dismissalReasonValues),
		itemsEnumOverride("owasp_top_ten", owasp2017Values),
	}
}

// advancedFilterEnumOverrides publishes the values of the filters a project
// and a group take besides.
func advancedFilterEnumOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		itemsEnumOverride("owasp_top_ten_2021", owasp2021Values),
		itemsEnumOverride("owasp_top_ten_2025", owasp2025Values),
		toolutil.SchemaEnumOverride("reachability", reachabilityValues...),
		itemsEnumOverride("validity_check", validityCheckValues),
		itemsEnumOverride("policy_violations", policyViolationValues),
		toolutil.SchemaFormatOverride("due_date_after", "date"),
		toolutil.SchemaFormatOverride("due_date_before", "date"),
		toolutil.SchemaEnumOverride("due_date_wildcard", dueDateWildcardValues...),
		toolutil.SchemaEnumOverride("tracked_refs_scope", trackedRefsScopeValues...),
		itemsEnumOverride("security_boundary", securityBoundaryValues),
		itemsEnumOverride("authentication", authenticationValues),
		itemsEnumOverride("authorization", authorizationValues),
		itemsEnumOverride("sensitive_data", sensitiveDataValues),
	}
}

// itemsEnumOverride publishes the values each element of a list filter takes.
func itemsEnumOverride(property string, values []string) toolutil.InputSchemaOverride {
	enum := make([]any, len(values))
	for i, value := range values {
		enum[i] = value
	}
	return toolutil.SchemaItemsOverride(property, map[string]any{"enum": enum})
}

// variables adds the filters the caller gave to vars, under the names the
// documents declare them by, and nothing for one left out.
func (f FilterInput) variables(vars map[string]any) error {
	if err := refuseMixedOwaspNone("owasp_top_ten", f.OwaspTopTen); err != nil {
		return err
	}
	scanners, err := globalIDs("scanner_gid", scannerGIDType, f.ScannerGID)
	if err != nil {
		return err
	}
	agents, err := globalIDs("cluster_agent_id", clusterAgentGIDType, f.ClusterAgentID)
	if err != nil {
		return err
	}
	setList(vars, "severity", f.Severity)
	setList(vars, "state", f.State)
	setList(vars, "scanner", f.Scanner)
	setList(vars, "scannerId", scanners)
	setList(vars, "reportType", f.ReportType)
	setList(vars, "clusterAgentId", agents)
	setList(vars, "dismissalReason", f.DismissalReason)
	setList(vars, "owaspTopTen", f.OwaspTopTen)
	setFlag(vars, "hasIssues", f.HasIssues)
	setFlag(vars, "hasMergeRequest", f.HasMergeRequest)
	setFlag(vars, "hasRemediations", f.HasRemediations)
	setFlag(vars, "hasResolution", f.HasResolution)
	setFlag(vars, "hasAiResolution", f.HasAIResolution)
	return nil
}

// variables adds the filters the caller gave to vars, as
// [FilterInput.variables] does.
func (f AdvancedFilterInput) variables(vars map[string]any) error {
	if err := f.validate(); err != nil {
		return err
	}
	refs, err := globalIDs("tracked_ref_ids", trackedRefGIDType, f.TrackedRefIDs)
	if err != nil {
		return err
	}
	setList(vars, "image", f.Image)
	setText(vars, "identifierName", f.IdentifierName)
	setList(vars, "owaspTopTen2021", f.OwaspTopTen2021)
	setList(vars, "owaspTopTen2025", f.OwaspTopTen2025)
	setText(vars, "reachability", f.Reachability)
	setList(vars, "validityCheck", f.ValidityCheck)
	setList(vars, "policyViolations", f.PolicyViolations)
	setFlag(vars, "policyAutoDismissed", f.PolicyAutoDismissed)
	setFlag(vars, "falsePositive", f.FalsePositive)
	setFlag(vars, "malware", f.Malware)
	setText(vars, "dueDateAfter", f.DueDateAfter)
	setText(vars, "dueDateBefore", f.DueDateBefore)
	setText(vars, "dueDateWildcard", f.DueDateWildcard)
	setList(vars, "trackedRefIds", refs)
	setText(vars, "trackedRefsScope", f.TrackedRefsScope)
	setList(vars, "securityBoundary", f.SecurityBoundary)
	setList(vars, "authentication", f.Authentication)
	setList(vars, "authorization", f.Authorization)
	setList(vars, "sensitiveData", f.SensitiveData)
	return nil
}

// The most security attribute filters GitLab takes in one request, and the
// most attributes in each (MAX_SECURITY_ATTRIBUTE_FILTERS and the argument's
// own length limit).
const maxSecurityAttributeFilters = 20

// SecurityAttributeFilterInput narrows a group's vulnerabilities to projects
// by the security attributes they carry.
type SecurityAttributeFilterInput struct {
	Operator   string                 `json:"operator" jsonschema:"IS_ONE_OF for projects with any of the attributes, IS_NOT_ONE_OF for projects with none of them,required"`
	Attributes []toolutil.StringOrInt `json:"attributes" jsonschema:"The attributes: numeric IDs or global IDs (gid://gitlab/Security::Attribute/9), at most 20,required"`
}

// securityAttributeOperators is GitLab's AttributeFilterOperator.
var securityAttributeOperators = []string{"IS_ONE_OF", "IS_NOT_ONE_OF"}

// securityAttributeVariable reads the attribute filters into the input
// objects GitLab's argument takes, and nothing when there are none.
func securityAttributeVariable(filters []SecurityAttributeFilterInput) ([]map[string]any, error) {
	if len(filters) > maxSecurityAttributeFilters {
		return nil, fmt.Errorf("security_attributes takes at most %d filters, and got %d", maxSecurityAttributeFilters, len(filters))
	}
	out := make([]map[string]any, 0, len(filters))
	for i, filter := range filters {
		if !slices.Contains(securityAttributeOperators, filter.Operator) {
			return nil, fmt.Errorf("security_attributes[%d]: %w", i, toolutil.ErrInvalidEnum("operator", filter.Operator, securityAttributeOperators))
		}
		if n := len(filter.Attributes); n == 0 || n > maxSecurityAttributeFilters {
			return nil, fmt.Errorf("security_attributes[%d]: attributes takes between 1 and %d attributes, and got %d", i, maxSecurityAttributeFilters, n)
		}
		attributes, err := globalIDs("security_attributes.attributes", "Security::Attribute", filter.Attributes)
		if err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"operator": filter.Operator, "attributes": attributes})
	}
	return out, nil
}

// projectIDs reads the projects a group or an instance filter names. GitLab
// takes either spelling of a project's ID here, and the numeric one is what
// every release reads.
func projectIDs(values []toolutil.StringOrInt) ([]string, error) {
	gids, err := globalIDs("project_id", "Project", values)
	if err != nil {
		return nil, fmt.Errorf("%w. A project path is not accepted here: project.get answers the ID of one", err)
	}
	for i, gid := range gids {
		gids[i] = strings.TrimPrefix(gid, "gid://gitlab/Project/")
	}
	return gids, nil
}

// validate refuses the combinations GitLab refuses
// (Resolvers::VulnerabilityFilterable), before it is asked and in the words
// of these inputs: GitLab's own messages name its arguments, and it reports
// them only on an instance that has advanced vulnerability management.
func (f AdvancedFilterInput) validate() error {
	for _, owasp := range []struct {
		param  string
		values []string
	}{{"owasp_top_ten_2021", f.OwaspTopTen2021}, {"owasp_top_ten_2025", f.OwaspTopTen2025}} {
		if err := refuseMixedOwaspNone(owasp.param, owasp.values); err != nil {
			return err
		}
	}
	for _, due := range []struct{ param, value string }{{"due_date_after", f.DueDateAfter}, {"due_date_before", f.DueDateBefore}} {
		if due.value == "" {
			continue
		}
		if _, err := time.Parse(time.DateOnly, due.value); err != nil {
			return fmt.Errorf("%s %q is not a date: write it as YYYY-MM-DD, such as 2026-12-31", due.param, due.value)
		}
		if f.DueDateWildcard != "" {
			return fmt.Errorf("due_date_wildcard cannot be combined with %s: send the wildcard for whether a due date is set at all, or the dates for a range", due.param)
		}
	}
	if f.TrackedRefsScope != trackedRefsAll {
		return nil
	}
	for _, filter := range []struct {
		param string
		given bool
	}{
		{"malware", f.Malware != nil},
		{"security_boundary", len(f.SecurityBoundary) > 0},
		{"authentication", len(f.Authentication) > 0},
		{"authorization", len(f.Authorization) > 0},
		{"sensitive_data", len(f.SensitiveData) > 0},
	} {
		if filter.given {
			return fmt.Errorf("%s cannot be combined with tracked_refs_scope %s: GitLab computes it for default branches only. Leave tracked_refs_scope out, or send DEFAULT_BRANCHES", filter.param, trackedRefsAll)
		}
	}
	return nil
}

// refuseMixedOwaspNone refuses NONE beside an OWASP category, as GitLab does.
func refuseMixedOwaspNone(param string, values []string) error {
	if len(values) > 1 && slices.Contains(values, owaspNone) {
		return fmt.Errorf("%s: %s cannot be combined with a category: send it alone for the vulnerabilities in none, or send the categories without it", param, owaspNone)
	}
	return nil
}

// globalIDs reads the records a filter names, each as its numeric ID or as
// the global ID GitLab answers it with, and returns the global IDs GitLab's
// argument takes.
func globalIDs(param, typeName string, values []toolutil.StringOrInt) ([]string, error) {
	ids := make([]string, len(values))
	for i, raw := range values {
		value := strings.TrimSpace(raw.String())
		prefixed := value
		if !strings.HasPrefix(value, "gid://") {
			prefixed = "gid://gitlab/" + typeName + "/" + value
		}
		named, id, err := toolutil.ParseGID(prefixed)
		if err != nil || named != typeName || id <= 0 {
			return nil, fmt.Errorf("%s: %q is neither a numeric ID nor a global ID of the form gid://gitlab/%s/<id>", param, value, typeName)
		}
		ids[i] = toolutil.FormatGID(typeName, id)
	}
	return ids, nil
}

// setList, setFlag and setText give a variable the value the caller gave the
// filter behind it, and leave the variable out when the caller gave none.
func setList(vars map[string]any, name string, values []string) {
	if len(values) > 0 {
		vars[name] = values
	}
}

func setFlag(vars map[string]any, name string, value *bool) {
	if value != nil {
		vars[name] = *value
	}
}

func setText(vars map[string]any, name, value string) {
	if value != "" {
		vars[name] = value
	}
}

// advancedSearchRefusal is what GitLab answers a filter that needs advanced
// vulnerability management with on an instance that does not have it.
const advancedSearchRefusal = "advanced vulnerability management"

// filterRefusal reads the top-level errors of a filtered query, adding what
// to do about the one a caller can act on and GitLab does not explain: the
// message naming advanced vulnerability management names no filter.
func filterRefusal(op string, responseErrors []toolutil.GraphQLError) error {
	err := toolutil.GraphQLTopLevelError(op, responseErrors)
	if err == nil || !strings.Contains(err.Error(), advancedSearchRefusal) {
		return err
	}
	return fmt.Errorf("%w. This instance has no search index over vulnerabilities: leave out every filter whose description says it needs advanced search, and narrow the answer with severity, state, report_type or scanner instead", err)
}
