// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package vulnerabilities

import (
	"context"
	"errors"
	"fmt"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// IdentifierItem represents a vulnerability identifier (CVE, CWE, etc.).
type IdentifierItem struct {
	Name         string `json:"name"`
	ExternalType string `json:"external_type,omitempty"`
	ExternalID   string `json:"external_id,omitempty"`
	URL          string `json:"url,omitempty"`
}

// ScannerItem represents the scanner that detected the vulnerability.
// ScannerID is the id the report gives the scanner ("semgrep", "zap"), which
// is GitLab's externalId and what the scanner filter takes, and ID is the
// scanner's own record, a global ID the scanner_gid filter takes
// ([scannerRecordID]). GitLab keeps one record per project and external ID, so
// on a group's list the first finds the scanner in every project and the
// second in one.
type ScannerItem struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name"`
	Vendor    string `json:"vendor,omitempty"`
	ScannerID string `json:"scanner_id,omitempty"`
}

// LocationItem is where the scanner found the vulnerability. It is the shape
// the security findings share, so a finding and the vulnerability it becomes
// name their location in the same words.
type LocationItem = toolutil.VulnerabilityLocationOutput

// ProjectItem represents a minimal project reference on a vulnerability.
type ProjectItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	FullPath string `json:"full_path"`
}

// CVSSItem is one CVSS assessment of the vulnerability, as the vendor that
// scored it published it. A vulnerability can carry several, one per vendor
// and CVSS version.
type CVSSItem struct {
	Vendor       string  `json:"vendor"`
	Version      float64 `json:"version"`
	Vector       string  `json:"vector"`
	BaseScore    float64 `json:"base_score"`
	OverallScore float64 `json:"overall_score"`
	Severity     string  `json:"severity"`
}

// CVEEnrichmentItem is what GitLab knows about the CVE beyond the scanner's
// report: the EPSS probability of exploitation in the next thirty days, and
// whether CISA lists it as exploited in the wild.
type CVEEnrichmentItem struct {
	CVE            string  `json:"cve"`
	EPSSScore      float64 `json:"epss_score"`
	IsKnownExploit bool    `json:"is_known_exploit"`
}

// ReferenceItem is a merge request linked to a vulnerability, in the shape a
// finding names its merge request in as well.
type ReferenceItem = toolutil.VulnerabilityReferenceOutput

// IssueLinkItem is an issue linked to a vulnerability, in the shape a finding
// names its issues in as well.
type IssueLinkItem = toolutil.VulnerabilityIssueLinkOutput

// BaseItem is what every vulnerability action reads about a vulnerability. The
// lists and the get add what the caller names in include.
//
// The three people GitLab records against a state change are published beside
// the time of it, and the triage signals it computes (present on the default
// branch, resolved there, removed from the code) beside the state.
// present_on_default_branch is written at false as well as true, since GitLab
// always sends it and false is the answer that matters: the vulnerability was
// found only on another branch.
type BaseItem struct {
	ID                      string                                   `json:"id"`
	UUID                    string                                   `json:"uuid,omitempty"`
	Title                   string                                   `json:"title"`
	Severity                string                                   `json:"severity"`
	State                   string                                   `json:"state"`
	StateComment            string                                   `json:"state_comment,omitempty"`
	Description             string                                   `json:"description,omitempty"`
	ReportType              string                                   `json:"report_type,omitempty"`
	Scanner                 *ScannerItem                             `json:"scanner,omitempty"`
	Location                *LocationItem                            `json:"location,omitempty"`
	Identifiers             []IdentifierItem                         `json:"identifiers,omitempty"`
	CVSS                    []CVSSItem                               `json:"cvss,omitempty"`
	CVEEnrichment           *CVEEnrichmentItem                       `json:"cve_enrichment,omitempty"`
	Links                   []toolutil.VulnerabilityLinkOutput       `json:"links,omitempty"`
	TokenStatus             *toolutil.VulnerabilityTokenStatusOutput `json:"token_status,omitempty"`
	DetectedAt              string                                   `json:"detected_at,omitempty"`
	UpdatedAt               string                                   `json:"updated_at,omitempty"`
	DismissedAt             string                                   `json:"dismissed_at,omitempty"`
	DismissedBy             *toolutil.UserCoreRefOutput              `json:"dismissed_by,omitempty"`
	ResolvedAt              string                                   `json:"resolved_at,omitempty"`
	ResolvedBy              *toolutil.UserCoreRefOutput              `json:"resolved_by,omitempty"`
	ConfirmedAt             string                                   `json:"confirmed_at,omitempty"`
	ConfirmedBy             *toolutil.UserCoreRefOutput              `json:"confirmed_by,omitempty"`
	Project                 *ProjectItem                             `json:"project,omitempty"`
	WebURL                  string                                   `json:"web_url,omitempty"`
	PrimaryID               *IdentifierItem                          `json:"primary_identifier,omitempty"`
	Solution                string                                   `json:"solution,omitempty"`
	HasRemediations         bool                                     `json:"has_remediations,omitempty"`
	FalsePositive           *bool                                    `json:"false_positive,omitempty"`
	PresentOnDefaultBranch  bool                                     `json:"present_on_default_branch"`
	ResolvedOnDefaultBranch bool                                     `json:"resolved_on_default_branch,omitempty"`
	RemovedFromCode         bool                                     `json:"removed_from_code,omitempty"`
	UserNotesCount          int                                      `json:"user_notes_count,omitempty"`
	HasIssues               bool                                     `json:"has_issues,omitempty"`
	IssueLinks              []IssueLinkItem                          `json:"issue_links,omitempty"`
	HasMR                   bool                                     `json:"has_merge_request,omitempty"`
	MergeRequest            *ReferenceItem                           `json:"merge_request,omitempty"`
	DismissalReason         string                                   `json:"dismissal_reason,omitempty"`
}

// GraphQL queries.

// vulnFields is the selection every vulnerability document shares. The list,
// the get and the four state mutations all answer with a vulnerability node
// decoded into [gqlVulnerabilityNode], so the one selection is written once:
// a document selecting less left the struct's other fields empty, and the
// output claimed an empty description and no identifiers for a vulnerability
// that has both. make check-graphql-shapes refuses that shape.
//
// GitLab refuses a whole document that names a field it does not have, so the
// fields here decide which GitLab releases these actions work on at all, and
// two kinds are read only for a call that names them in include, behind the
// flags of optionalSelection:
//
//   - a field GitLab's GraphQL reference marks Status: Experiment, which GitLab
//     may change or remove without notice (reachability among them);
//   - a field newer than GitLab 18.10, the oldest release this selection is
//     served by. The newest field selected is removedFromCode, added in 18.10;
//     unverified, added in 18.11, would stop all six actions on every 18.10
//     instance for one boolean. Measured against GitLab's versioned GraphQL
//     references, the selection before issue 967 was served back to 16.11 at
//     least, and what moved the floor is, newest first: removedFromCode
//     (18.10), findingTokenStatus.lastVerifiedAt (18.5), the location's
//     dependency package path (18.3), findingTokenStatus (18.1),
//     cveEnrichment.isKnownExploit (17.7), cveEnrichment (17.6) and
//     containerRepositoryUrl (17.4).
//
// The list sends this selection for up to 100 nodes, and GitLab refuses a
// query whose complexity exceeds 250 for an authenticated caller, which every
// call this server makes is (AUTHENTICATED_MAX_COMPLEXITY in GitLab's
// app/graphql/gitlab_schema.rb). Measured on GitLab.com (19.5-pre), the list
// at first=100 cost 235, and scanner.id has added one to each node since,
// which GitLab's own arithmetic makes 237. The tests hold testutil's estimate
// of that arithmetic to the figure, so a field added here fails them until it
// is measured against the ceiling.
const vulnFields = `
    id
    uuid
    title
    severity
    state
    stateComment
    webUrl
    description
    reportType
    detectedAt
    updatedAt
    dismissedAt
    dismissedBy {` + toolutil.UserCoreRefSelection + `}
    resolvedAt
    resolvedBy {` + toolutil.UserCoreRefSelection + `}
    confirmedAt
    confirmedBy {` + toolutil.UserCoreRefSelection + `}
    solution
    hasRemediations
    dismissalReason
    falsePositive
    presentOnDefaultBranch
    resolvedOnDefaultBranch
    removedFromCode
    userNotesCount
    primaryIdentifier {
      name
      externalType
      externalId
      url
    }
    identifiers {
      name
      externalType
      externalId
      url
    }
    cvss {
      vendor
      version
      vector
      baseScore
      overallScore
      severity
    }
    cveEnrichment {
      cve
      epssScore
      isKnownExploit
    }
    links {` + toolutil.VulnerabilityLinkSelection + `}
    findingTokenStatus {` + toolutil.VulnerabilityTokenStatusSelection + `}
    scanner {
      id
      name
      vendor
      externalId
    }
    location {` + toolutil.VulnerabilityLocationSelection + `}
    project {
      id
      name
      fullPath
    }
    issueLinks {` + toolutil.VulnerabilityIssueLinksSelection + `}
    mergeRequest {` + toolutil.VulnerabilityReferenceSelection + `}
`

// pageVariables and pageArguments page and sort a list, and pageSelection is
// what every one of them answers, the fields behind the flags pageVariables
// declares among it.
const (
	pageVariables = `
  $first: Int
  $after: String
  $last: Int
  $before: String
  $sort: VulnerabilitySort` + optionalFlags
	pageArguments = `
      first: $first
      after: $after
      last: $last
      before: $before
      sort: $sort`
	pageSelection = `
      nodes {` + vulnFields + optionalSelection + `
      }
      pageInfo {
        hasNextPage
        hasPreviousPage
        endCursor
        startCursor
      }`
)

const queryListVulnerabilities = `
query(
  $projectPath: ID!` + pageVariables + filterVariables + advancedFilterVariables + `
) {
  project(fullPath: $projectPath) {
    vulnerabilities(` + pageArguments + filterArguments + advancedFilterArguments + `
    ) {` + pageSelection + `
    }
  }
}
`

const queryGetVulnerability = `
query(
  $id: VulnerabilityID!` + getOptionalFlags + `
) {
  vulnerability(id: $id) {` + vulnFields + getOptionalSelection + `
  }
}
`

// GraphQL response structs (camelCase to match API).

type gqlIdentifier struct {
	Name         string `json:"name"`
	ExternalType string `json:"externalType"`
	ExternalID   string `json:"externalId"`
	URL          string `json:"url"`
}

// gqlScanner reads the scanner GitLab reports the finding under. externalId is
// selected because [ScannerItem] publishes it as scanner_id and no document
// asked for it, so the field was declared and always empty.
type gqlScanner struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Vendor     string `json:"vendor"`
	ExternalID string `json:"externalId"`
}

type gqlProject struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	FullPath string `json:"fullPath"`
}

// gqlCVSS reads one CvssType. GitLab types the scores and the version as
// Float, which a CVSS version of 3.1 and a score of 9.8 need.
type gqlCVSS struct {
	Vendor       string  `json:"vendor"`
	Version      float64 `json:"version"`
	Vector       string  `json:"vector"`
	BaseScore    float64 `json:"baseScore"`
	OverallScore float64 `json:"overallScore"`
	Severity     string  `json:"severity"`
}

// gqlCVEEnrichment reads the CveEnrichmentType GitLab attaches to a
// vulnerability identified by a CVE, and sends null for any other.
type gqlCVEEnrichment struct {
	CVE            string  `json:"cve"`
	EPSSScore      float64 `json:"epssScore"`
	IsKnownExploit bool    `json:"isKnownExploit"`
}

type gqlVulnerabilityNode struct {
	ID                      string                                    `json:"id"`
	UUID                    string                                    `json:"uuid"`
	Title                   string                                    `json:"title"`
	Severity                string                                    `json:"severity"`
	State                   string                                    `json:"state"`
	StateComment            string                                    `json:"stateComment"`
	Description             string                                    `json:"description"`
	ReportType              string                                    `json:"reportType"`
	WebURL                  string                                    `json:"webUrl"`
	DetectedAt              string                                    `json:"detectedAt"`
	UpdatedAt               string                                    `json:"updatedAt"`
	DismissedAt             string                                    `json:"dismissedAt"`
	DismissedBy             *toolutil.GraphQLUserCoreRef              `json:"dismissedBy"`
	ResolvedAt              string                                    `json:"resolvedAt"`
	ResolvedBy              *toolutil.GraphQLUserCoreRef              `json:"resolvedBy"`
	ConfirmedAt             string                                    `json:"confirmedAt"`
	ConfirmedBy             *toolutil.GraphQLUserCoreRef              `json:"confirmedBy"`
	Solution                string                                    `json:"solution"`
	HasRemediations         bool                                      `json:"hasRemediations"`
	DismissalReason         string                                    `json:"dismissalReason"`
	FalsePositive           *bool                                     `json:"falsePositive"`
	PresentOnDefaultBranch  bool                                      `json:"presentOnDefaultBranch"`
	ResolvedOnDefaultBranch bool                                      `json:"resolvedOnDefaultBranch"`
	RemovedFromCode         bool                                      `json:"removedFromCode"`
	UserNotesCount          int                                       `json:"userNotesCount"`
	PrimaryIdentifier       *gqlIdentifier                            `json:"primaryIdentifier"`
	Identifiers             []gqlIdentifier                           `json:"identifiers"`
	CVSS                    []gqlCVSS                                 `json:"cvss"`
	CVEEnrichment           *gqlCVEEnrichment                         `json:"cveEnrichment"`
	Links                   []toolutil.GraphQLVulnerabilityLink       `json:"links"`
	FindingTokenStatus      *toolutil.GraphQLVulnerabilityTokenStatus `json:"findingTokenStatus"`
	Scanner                 *gqlScanner                               `json:"scanner"`
	Location                *toolutil.GraphQLVulnerabilityLocation    `json:"location"`
	Project                 *gqlProject                               `json:"project"`
	IssueLinks              *toolutil.GraphQLVulnerabilityIssueLinks  `json:"issueLinks"`
	MergeRequest            *toolutil.GraphQLVulnerabilityReference   `json:"mergeRequest"`
}

// gqlVulnerabilitiesConnection holds the paginated list of vulnerability
// nodes. The nodes are pointers because GitLab answers a node it could not
// resolve null where it sits, which a value decoded as a row of zero values
// (issue 1298).
type gqlVulnerabilitiesConnection struct {
	Nodes    []*gqlListedNode            `json:"nodes"`
	PageInfo toolutil.GraphQLRawPageInfo `json:"pageInfo"`
}

// gqlVulnerabilitiesOwner wraps the vulnerabilities connection inside what it
// was listed for: a project, a group, or the query itself for the caller's
// instance Security Dashboard.
type gqlVulnerabilitiesOwner struct {
	Vulnerabilities *gqlVulnerabilitiesConnection `json:"vulnerabilities"`
}

// nodeToItem converts a raw GraphQL vulnerability node into a [BaseItem],
// mapping identifiers, scanner, location, project, issues, and MR fields.
func nodeToItem(n gqlVulnerabilityNode) BaseItem {
	item := BaseItem{
		ID:                      n.ID,
		UUID:                    n.UUID,
		Title:                   n.Title,
		Severity:                n.Severity,
		State:                   n.State,
		StateComment:            n.StateComment,
		Description:             n.Description,
		ReportType:              n.ReportType,
		WebURL:                  n.WebURL,
		DetectedAt:              n.DetectedAt,
		UpdatedAt:               n.UpdatedAt,
		DismissedAt:             n.DismissedAt,
		DismissedBy:             n.DismissedBy.Output(),
		ResolvedAt:              n.ResolvedAt,
		ResolvedBy:              n.ResolvedBy.Output(),
		ConfirmedAt:             n.ConfirmedAt,
		ConfirmedBy:             n.ConfirmedBy.Output(),
		Solution:                n.Solution,
		HasRemediations:         n.HasRemediations,
		DismissalReason:         dismissalReasonWhileDismissed(n.State, n.DismissalReason),
		FalsePositive:           n.FalsePositive,
		PresentOnDefaultBranch:  n.PresentOnDefaultBranch,
		ResolvedOnDefaultBranch: n.ResolvedOnDefaultBranch,
		RemovedFromCode:         n.RemovedFromCode,
		UserNotesCount:          n.UserNotesCount,
		CVSS:                    cvssToItems(n.CVSS),
		CVEEnrichment:           cveEnrichmentToItem(n.CVEEnrichment),
		Links:                   toolutil.VulnerabilityLinkOutputs(n.Links),
		TokenStatus:             n.FindingTokenStatus.Output(),
		Location:                n.Location.Output(),
		MergeRequest:            n.MergeRequest.Output(),
		HasMR:                   n.MergeRequest != nil,
		IssueLinks:              n.IssueLinks.Output(),
	}
	// A link GitLab answered null is one it may not show, and still a link. A
	// list that is null itself names none, and is told apart from an empty one
	// by the account of what GitLab left out.
	item.HasIssues = n.IssueLinks != nil && len(n.IssueLinks.Nodes) > 0
	if n.PrimaryIdentifier != nil {
		item.PrimaryID = identifierToItem(n.PrimaryIdentifier)
	}
	for _, id := range n.Identifiers {
		item.Identifiers = append(item.Identifiers, *identifierToItem(&id))
	}
	if n.Scanner != nil {
		item.Scanner = &ScannerItem{ID: scannerRecordID(n.Scanner.ID), Name: n.Scanner.Name, Vendor: n.Scanner.Vendor, ScannerID: n.Scanner.ExternalID}
	}
	if n.Project != nil {
		item.Project = &ProjectItem{ID: n.Project.ID, Name: n.Project.Name, FullPath: n.Project.FullPath}
	}
	return item
}

// scannerRecordID is the global ID of the scanner's record, whatever GitLab
// typed the one it answered after.
//
// A vulnerability answers its scanner inside a wrapper that carries the report
// type (Representation::VulnerabilityScannerEntry), and GitLab types a global
// ID after the class of the object it was asked for, so the ID it answers names
// the wrapper. Its own scannerId argument takes a Vulnerabilities::Scanner and
// refuses that one. The number is the record's in both.
func scannerRecordID(gid string) string {
	if id, wrapped := strings.CutPrefix(gid, "gid://gitlab/Representation::VulnerabilityScannerEntry/"); wrapped {
		return "gid://gitlab/" + scannerGIDType + "/" + id
	}
	return gid
}

// dismissalReasonWhileDismissed is the dismissal reason GitLab answered, kept
// only while the vulnerability is dismissed (issue 1310).
//
// The schema describes the field as null for every state but dismissed, and
// GitLab 19.4 does not do that: it reads the reason from the vulnerability
// read with no look at the state, and on a default self-managed instance no
// later transition clears it (the derisk flag that would is off, and the
// database trigger updates the state and leaves the reason). A vulnerability
// confirmed, resolved or redetected after a dismissal therefore kept
// answering the reason it was dismissed with, which read as a false positive
// on one that had just been confirmed.
func dismissalReasonWhileDismissed(state, reason string) string {
	if state != "DISMISSED" {
		return ""
	}
	return reason
}

// identifierToItem converts a raw GraphQL identifier struct into an
// [IdentifierItem] output struct. Returns nil if id is nil.
func identifierToItem(id *gqlIdentifier) *IdentifierItem {
	if id == nil {
		return nil
	}
	return &IdentifierItem{
		Name:         id.Name,
		ExternalType: id.ExternalType,
		ExternalID:   id.ExternalID,
		URL:          id.URL,
	}
}

// cvssToItems converts the CVSS assessments, and answers nil for none so the
// field is left out rather than written as an empty list.
func cvssToItems(assessments []gqlCVSS) []CVSSItem {
	if len(assessments) == 0 {
		return nil
	}
	out := make([]CVSSItem, 0, len(assessments))
	for _, a := range assessments {
		out = append(out, CVSSItem(a))
	}
	return out
}

// cveEnrichmentToItem converts the CVE enrichment, and answers nil for a
// vulnerability GitLab has none for.
func cveEnrichmentToItem(e *gqlCVEEnrichment) *CVEEnrichmentItem {
	if e == nil {
		return nil
	}
	item := CVEEnrichmentItem(*e)
	return &item
}

// List.

// ListInput is the input for listing project vulnerabilities.
type ListInput struct {
	ProjectPath string `json:"project_path" jsonschema:"Full path of the project (e.g. my-group/my-project),required"`
	FilterInput
	AdvancedFilterInput
	PageInput
}

// PageInput sorts and pages a vulnerability list, and names the fields of its
// vulnerabilities that are read only on request.
type PageInput struct {
	Sort    string   `json:"sort,omitempty" jsonschema:"Sort order: severity_desc, severity_asc, detected_desc, detected_asc"`
	Include []string `json:"include,omitempty" jsonschema:"Fields to answer besides the usual ones, each under the name given here. A field GitLab does not have yet fails the whole call: due_date and unverified need GitLab 18.11, malware and ai_workflows 19.0, ascp_component 19.4, validity_display_state 19.5, ai_explanation_available 19.6 and custom_risk_score 19.7. The collections (state_transitions, severity_overrides, merge_requests, flags, ai_workflows) hold the first 100 and make a large page more than GitLab answers, which is refused naming the page size that fits"`
	toolutil.GraphQLCursorPaginationInput
}

// variables starts the variables of a list document with its page and its
// sort order, and returns the flags of the fields the caller asked for. cost
// is the document's, and a page those fields put beyond what GitLab answers
// is refused.
func (p PageInput) variables(document string, cost toolutil.GraphQLPageCost) (vars map[string]any, flags []string, err error) {
	flags, extra, err := optionalFields.Select(p.Include)
	if err != nil {
		return nil, nil, err
	}
	vars, err = p.Variables(document)
	if err != nil {
		return nil, nil, err
	}
	setText(vars, "sort", p.Sort)
	return vars, flags, cost.Refuse(vars, extra)
}

// ListOutput is the output for listing vulnerabilities, of a project, a group
// or the caller's instance Security Dashboard.
type ListOutput struct {
	toolutil.HintableOutput
	Vulnerabilities []Item                           `json:"vulnerabilities"`
	Pagination      toolutil.GraphQLPaginationOutput `json:"pagination"`

	// partial is GitLab's account of a page it answered in part, empty for
	// a page answered whole. It is the formatter's to name in a next step and
	// no part of the published answer.
	partial string

	// acrossProjects is whether the page can mix projects, as a group's and
	// the dashboard's do, so that the table says which each row belongs to.
	// The published answer names it in every vulnerability.
	acrossProjects bool
}

// List retrieves project vulnerabilities via the GitLab GraphQL API.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if input.ProjectPath == "" {
		return ListOutput{}, toolutil.ErrRequiredString("list_vulnerabilities", "project_path")
	}

	vars, flags, err := input.PageInput.variables(queryListVulnerabilities, ownedListCost)
	if err == nil {
		err = errors.Join(input.FilterInput.variables(vars), input.AdvancedFilterInput.variables(vars))
	}
	if err != nil {
		return ListOutput{}, fmt.Errorf("list_vulnerabilities: %w", err)
	}
	vars["projectPath"] = input.ProjectPath

	var resp struct {
		Data struct {
			Project *gqlVulnerabilitiesOwner `json:"project"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}

	_, err = client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     toolutil.TrimGraphQLDocument(queryListVulnerabilities, vars, flags...),
		Variables: vars,
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage("list_vulnerabilities", err)
	}

	// GitLab answers a rejected document with HTTP 200 and a top-level errors
	// array, which client-go does not turn into an error. Reporting it here
	// matters more than elsewhere: the branch below answers a project that
	// resolves over REST with an empty page, so a refused query would be read
	// as a project with no vulnerabilities.
	if resp.Data.Project == nil {
		if graphQLErr := toolutil.GraphQLTopLevelError("list_vulnerabilities", resp.Errors); graphQLErr != nil {
			return ListOutput{}, graphQLErr
		}
		if _, _, projectErr := client.GL().Projects.GetProject(input.ProjectPath, nil, gl.WithContext(ctx)); projectErr == nil {
			return ListOutput{Vulnerabilities: []Item{}}, nil
		}
		return ListOutput{}, fmt.Errorf("list_vulnerabilities: project %q not found", input.ProjectPath)
	}
	return listPage("list_vulnerabilities", "the project's vulnerabilities", input.Include, resp.Data.Project.Vulnerabilities, resp.Errors)
}

// listPage reads one page of vulnerabilities out of the connection GitLab
// answered with and the errors beside it. include is what the call asked for
// besides the usual fields.
func listPage(op, subject string, include []string, connection *gqlVulnerabilitiesConnection, responseErrors []toolutil.GraphQLError) (ListOutput, error) {
	// The connection is nullable, and GitLab nulls it when its resolver raised
	// or timed out, with the reason in errors[] under its path. Read as a
	// value it decoded as an empty page, which reported a failed query, or a
	// filter GitLab refused, as nothing to triage (issue 1298). A connection
	// whose list is null says as little.
	if connection == nil || connection.Nodes == nil {
		if graphQLErr := filterRefusal(op, responseErrors); graphQLErr != nil {
			return ListOutput{}, graphQLErr
		}
		return ListOutput{}, toolutil.GraphQLNullList(op, subject, nil)
	}

	// GitLab nulls a node or a field it could not resolve where it sits and
	// says why in errors[], so a page beside them was answered in part, and
	// one with no node left is no page at all.
	items, nulled := toolutil.NodesAnswered(connection.Nodes, listedToItem)
	partial, err := toolutil.GraphQLPartialPage(op, responseErrors, len(items), nulled)
	if err != nil {
		return ListOutput{}, err
	}
	partial = toolutil.GraphQLNestedNulls(op, responseErrors, partial, nestedEntries,
		toolutil.SumNodes(connection.Nodes, func(n gqlListedNode) int { return n.nulled(include) }))

	return ListOutput{
		Vulnerabilities: items,
		Pagination:      toolutil.PageInfoToOutput(connection.PageInfo),
		partial:         partial,
	}, nil
}

// Get.

// GetInput is the input for getting a single vulnerability.
type GetInput struct {
	ID      string   `json:"id" jsonschema:"Vulnerability GID (e.g. gid://gitlab/Vulnerability/42),required"`
	Include []string `json:"include,omitempty" jsonschema:"Fields to answer besides the usual ones, each under the name given here. A field GitLab does not have yet fails the whole call: due_date and unverified need GitLab 18.11, malware and ai_workflows 19.0, ascp_component 19.4, validity_display_state 19.5, ai_explanation_available 19.6 and custom_risk_score 19.7. A collection holds its first 100, and external_issue_links asks the external tracker for each issue"`
}

// GetOutput is the output for getting a single vulnerability.
type GetOutput struct {
	toolutil.HintableOutput
	Vulnerability DetailItem `json:"vulnerability"`

	// partial is GitLab's account of a vulnerability it answered in part, as
	// [ListOutput]'s is of a page.
	partial string
}

// Get retrieves a single vulnerability by GID via the GitLab GraphQL API.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (GetOutput, error) {
	if input.ID == "" {
		return GetOutput{}, toolutil.ErrRequiredString("get_vulnerability", "id")
	}

	flags, _, err := getOptionalFields.Select(input.Include)
	if err != nil {
		return GetOutput{}, fmt.Errorf("get_vulnerability: %w", err)
	}

	var resp struct {
		Data struct {
			Vulnerability gqlReadNode `json:"vulnerability"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}

	vars := map[string]any{"id": input.ID}
	_, err = client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     toolutil.TrimGraphQLDocument(queryGetVulnerability, vars, flags...),
		Variables: vars,
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return GetOutput{}, toolutil.WrapErrWithMessage("get_vulnerability", err)
	}

	// A field named in include can be one this GitLab does not have, or one it
	// could not resolve: it refuses the document for the first and nulls the
	// field for the second, both with the reason in errors[].
	if resp.Data.Vulnerability.ID == "" {
		if refusal := toolutil.GraphQLTopLevelError("get_vulnerability", resp.Errors); refusal != nil {
			return GetOutput{}, refusal
		}
		return GetOutput{}, fmt.Errorf("get_vulnerability: vulnerability %q not found. Suggestion: take the global ID, gid://gitlab/Vulnerability/<id>, from vulnerability.list", input.ID)
	}

	return GetOutput{
		Vulnerability: readToItem(resp.Data.Vulnerability),
		partial:       partialAccount("get_vulnerability", resp.Errors, nestedEntries, resp.Data.Vulnerability.nulled(input.Include)),
	}, nil
}
