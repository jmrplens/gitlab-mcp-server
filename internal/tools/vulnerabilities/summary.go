// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package vulnerabilities

import (
	"context"
	"errors"
	"fmt"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// GraphQL queries for severity counts and pipeline security summary.

// severityCountSelection is what a count by severity is read with on every
// scope, decoded into [gqlSeverityCount].
const severityCountSelection = `
      critical
      high
      medium
      low
      info
      unknown
`

const querySeverityCount = `
query(
  $projectPath: ID!
  $capped: Boolean` + filterVariables + advancedFilterVariables + `
) {
  project(fullPath: $projectPath) {
    vulnerabilitySeveritiesCount(
      capped: $capped` + filterArguments + advancedFilterArguments + `
    ) {` + severityCountSelection + `}
  }
}
`

// summarySectionFields is what every scan type's section of a pipeline's
// security report summary is read with, decoded into [gqlScannerSummary]:
// the counts, the scans that ran for the type with what each reported going
// wrong, and the resources a DAST or API fuzzing scan requested. GitLab caps
// scannedResources at the first twenty, and the CSV path is where the rest are.
const summarySectionFields = `
          vulnerabilitiesCount
          scannedResourcesCount
          scannedResourcesCsvPath
          scans {
            nodes {
              name
              status
              errors
              warnings
            }
          }
          scannedResources {
            nodes {
              requestMethod
              url
            }
          }
`

const queryPipelineSecuritySummary = `
query($projectPath: ID!, $pipelineIID: ID!) {
  project(fullPath: $projectPath) {
    pipeline(iid: $pipelineIID) {
      securityReportSummary {
        sast {` + summarySectionFields + `}
        dast {` + summarySectionFields + `}
        dependencyScanning {` + summarySectionFields + `}
        containerScanning {` + summarySectionFields + `}
        secretDetection {` + summarySectionFields + `}
        coverageFuzzing {` + summarySectionFields + `}
        apiFuzzing {` + summarySectionFields + `}
        clusterImageScanning {` + summarySectionFields + `}
      }
    }
  }
}
`

// GraphQL response structs.

type gqlSeverityCount struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
	Info     int `json:"info"`
	Unknown  int `json:"unknown"`
}

// gqlScannerSummary is what GitLab says of one scan type. Every report is asked
// for both connections, so they are values: one GitLab answered null reads as
// one whose list is null, and neither as an empty list.
type gqlScannerSummary struct {
	VulnerabilitiesCount    int                           `json:"vulnerabilitiesCount"`
	ScannedResourcesCount   int                           `json:"scannedResourcesCount"`
	ScannedResourcesCsvPath string                        `json:"scannedResourcesCsvPath"`
	Scans                   gqlScanConnection             `json:"scans"`
	ScannedResources        gqlScannedResourcesConnection `json:"scannedResources"`
}

// gqlScanConnection holds the scans that ran for one scan type. A node is null
// where the credential may not read the scan, as one of
// [gqlScannedResourcesConnection] is.
type gqlScanConnection struct {
	Nodes []*gqlScan `json:"nodes"`
}

// gqlScan is one security scan a pipeline ran: normally one per job that
// published a report of the type.
type gqlScan struct {
	Name     string   `json:"name"`
	Status   string   `json:"status"`
	Errors   []string `json:"errors"`
	Warnings []string `json:"warnings"`
}

// gqlScannedResourcesConnection holds the resources a scan requested.
//
// The nodes are pointers because the schema lets each be null, and GitLab
// answers an item the credential may not read as null with no error: every
// scanned resource, for a fine-grained token, since at 19.4.1 ScannedResource
// declares no fine-grained permission. Decoded by value, a null became a
// request with no method and no address (issue 1103).
type gqlScannedResourcesConnection struct {
	Nodes []*gqlScannedResource `json:"nodes"`
}

// gqlScannedResource is one resource a DAST or API fuzzing scan requested.
type gqlScannedResource struct {
	RequestMethod string `json:"requestMethod"`
	URL           string `json:"url"`
}

type gqlSecurityReportSummary struct {
	Sast                 *gqlScannerSummary `json:"sast"`
	Dast                 *gqlScannerSummary `json:"dast"`
	DependencyScanning   *gqlScannerSummary `json:"dependencyScanning"`
	ContainerScanning    *gqlScannerSummary `json:"containerScanning"`
	SecretDetection      *gqlScannerSummary `json:"secretDetection"`
	CoverageFuzzing      *gqlScannerSummary `json:"coverageFuzzing"`
	APIFuzzing           *gqlScannerSummary `json:"apiFuzzing"`
	ClusterImageScanning *gqlScannerSummary `json:"clusterImageScanning"`
}

// gqlSeverityCountOwner wraps the severity count inside what it was counted
// for. The count is a pointer because GitLab answers a filter it refuses with
// the count null and the reason in the top-level errors, which a value
// decoded as six zeros.
type gqlSeverityCountOwner struct {
	VulnerabilitySeveritiesCount *gqlSeverityCount `json:"vulnerabilitySeveritiesCount"`
}

// gqlSecurityPipeline wraps the security report summary inside a pipeline.
type gqlSecurityPipeline struct {
	SecurityReportSummary *gqlSecurityReportSummary `json:"securityReportSummary"`
}

// gqlSecurityProject wraps the pipeline inside a project for security summary.
type gqlSecurityProject struct {
	Pipeline *gqlSecurityPipeline `json:"pipeline"`
}

// Severity count types.

// SeverityCountInput is the input for retrieving vulnerability severity counts.
type SeverityCountInput struct {
	ProjectPath string `json:"project_path" jsonschema:"Full path of the project (e.g. my-group/my-project),required"`
	CappedInput
	FilterInput
	AdvancedFilterInput
}

// CappedInput lets a count stop early.
type CappedInput struct {
	Capped *bool `json:"capped,omitempty" jsonschema:"Stop counting each severity at 1001, which answers a large project or group faster: 1001 then means more than 1000. GitLab ignores it beside a filter that needs advanced search"`
}

// severityCountCap is where GitLab stops counting a severity for a call that
// caps it (Vulnerabilities::Read::SEVERITY_COUNT_LIMIT).
const severityCountCap = 1001

// SeverityCountOutput contains vulnerability counts grouped by severity level.
type SeverityCountOutput struct {
	toolutil.HintableOutput
	Critical         int      `json:"critical"`
	High             int      `json:"high"`
	Medium           int      `json:"medium"`
	Low              int      `json:"low"`
	Info             int      `json:"info"`
	Unknown          int      `json:"unknown"`
	Total            int      `json:"total"`
	CappedSeverities []string `json:"capped_severities,omitempty" jsonschema:"Severities whose count stopped at 1001 because the call was capped: there are that many or more of each, and total is a lower bound too"`
}

// SeverityCount retrieves vulnerability severity counts for a project via GraphQL.
func SeverityCount(ctx context.Context, client *gitlabclient.Client, input SeverityCountInput) (SeverityCountOutput, error) {
	if input.ProjectPath == "" {
		return SeverityCountOutput{}, toolutil.ErrRequiredString("vulnerability_severity_count", "project_path")
	}

	vars := map[string]any{"projectPath": input.ProjectPath}
	setFlag(vars, "capped", input.Capped)
	if err := errors.Join(input.FilterInput.variables(vars), input.AdvancedFilterInput.variables(vars)); err != nil {
		return SeverityCountOutput{}, fmt.Errorf("vulnerability_severity_count: %w", err)
	}

	var resp struct {
		Data struct {
			Project *gqlSeverityCountOwner `json:"project"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}

	_, err := client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     toolutil.TrimGraphQLDocument(querySeverityCount, vars),
		Variables: vars,
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return SeverityCountOutput{}, toolutil.WrapErrWithMessage("vulnerability_severity_count", err)
	}
	return severityCounts("vulnerability_severity_count", fmt.Sprintf("project %q", input.ProjectPath), projectCountRefused, input.CappedInput, resp.Data.Project, resp.Errors)
}

// countRefused says what a null count of a project or a group means. GitLab
// authorizes the count by read_security_resource, which it grants to the
// Developer and Security Manager roles where the security dashboard is
// licensed, and answers null with no error to anybody else. Any user may
// count their own instance Security Dashboard, so it is not said of that one.
const countRefused = ". That is what GitLab answers a caller without the Developer or Security Manager role on it, or without an Ultimate license"

// projectCountRefused adds the cause only a project has: with its Security and
// compliance feature turned off, GitLab withholds read_security_resource from
// every role, its owner's included.
const projectCountRefused = countRefused + ", and anybody when the project's Security and compliance feature is turned off"

// severityCounts reads the count GitLab answered for subject, whose owner is
// nil when GitLab did not find it, and the errors beside it. capped is what
// the call asked for, without which a count at the cap is exact.
//
// nullMeans is what to add for a count GitLab answered null, which is where a
// missing role or license shows. A request that failed says nothing of either,
// and naming them there sent the caller of a GitLab that was down after access
// it had.
func severityCounts(op, subject, nullMeans string, capped CappedInput, owner *gqlSeverityCountOwner, responseErrors []toolutil.GraphQLError) (SeverityCountOutput, error) {
	if owner == nil || owner.VulnerabilitySeveritiesCount == nil {
		if err := filterRefusal(op, responseErrors); err != nil {
			return SeverityCountOutput{}, err
		}
		if owner == nil {
			return SeverityCountOutput{}, fmt.Errorf("%s: %s not found", op, subject)
		}
		return SeverityCountOutput{}, fmt.Errorf("%s: GitLab answered the counts of %s as null with no error, so they are unknown rather than zero%s", op, subject, nullMeans)
	}
	c := owner.VulnerabilitySeveritiesCount
	return SeverityCountOutput{
		Critical: c.Critical,
		High:     c.High,
		Medium:   c.Medium,
		Low:      c.Low,
		Info:     c.Info,
		Unknown:  c.Unknown,
		Total:    c.Critical + c.High + c.Medium + c.Low + c.Info + c.Unknown,

		CappedSeverities: capped.stopped(*c),
	}, nil
}

// stopped names the severities GitLab stopped counting, which is what a count
// at the cap means in a capped call and nothing in the answer says. A count
// above it was not capped: GitLab ignores the argument when it counts through
// advanced search. One that is exactly the cap may be exact there, and is
// still that many or more.
func (i CappedInput) stopped(c gqlSeverityCount) []string {
	if i.Capped == nil || !*i.Capped {
		return nil
	}
	var stopped []string
	for _, severity := range []struct {
		name  string
		count int
	}{
		{"critical", c.Critical},
		{"high", c.High},
		{"medium", c.Medium},
		{"low", c.Low},
		{"info", c.Info},
		{"unknown", c.Unknown},
	} {
		if severity.count == severityCountCap {
			stopped = append(stopped, severity.name)
		}
	}
	return stopped
}

// Pipeline security summary types.

// ScannerSummaryItem represents the security scan results from a single scanner type.
//
// Scans are what ran for the type and how each ended, with the errors and
// warnings the analyzer wrote into its report: a scan type that found nothing
// because its scan failed reads here as a failure rather than as a clean
// result. ScannedResources are the first twenty resources a DAST or API
// fuzzing scan requested, which is as many as GitLab sends; the CSV path
// downloads them all.
type ScannerSummaryItem struct {
	VulnerabilitiesCount    int                   `json:"vulnerabilities_count"`
	ScannedResourcesCount   int                   `json:"scanned_resources_count"`
	ScannedResourcesCsvPath string                `json:"scanned_resources_csv_path,omitempty"`
	Scans                   []ScanItem            `json:"scans,omitempty"`
	ScannedResources        []ScannedResourceItem `json:"scanned_resources,omitempty"`
}

// ScanItem is one security scan the pipeline ran for a scan type.
type ScanItem struct {
	Name     string   `json:"name"`
	Status   string   `json:"status"`
	Errors   []string `json:"errors,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// ScannedResourceItem is one resource a DAST or API fuzzing scan requested.
type ScannedResourceItem struct {
	RequestMethod string `json:"request_method,omitempty"`
	URL           string `json:"url"`
}

// PipelineSecuritySummaryInput is the input for retrieving a pipeline's security report summary.
type PipelineSecuritySummaryInput struct {
	ProjectPath string `json:"project_path" jsonschema:"Full path of the project (e.g. my-group/my-project),required"`
	PipelineIID string `json:"pipeline_iid" jsonschema:"Pipeline IID (internal ID within the project),required"`
}

// PipelineSecuritySummaryOutput contains scanner-level breakdown of a pipeline's security report.
type PipelineSecuritySummaryOutput struct {
	toolutil.HintableOutput
	Sast                 *ScannerSummaryItem `json:"sast,omitempty"`
	Dast                 *ScannerSummaryItem `json:"dast,omitempty"`
	DependencyScanning   *ScannerSummaryItem `json:"dependency_scanning,omitempty"`
	ContainerScanning    *ScannerSummaryItem `json:"container_scanning,omitempty"`
	SecretDetection      *ScannerSummaryItem `json:"secret_detection,omitempty"`
	CoverageFuzzing      *ScannerSummaryItem `json:"coverage_fuzzing,omitempty"`
	APIFuzzing           *ScannerSummaryItem `json:"api_fuzzing,omitempty"`
	ClusterImageScanning *ScannerSummaryItem `json:"cluster_image_scanning,omitempty"`
	TotalVulnerabilities int                 `json:"total_vulnerabilities"`

	// partial is GitLab's account of a report it answered beside errors, and
	// nulledEntries how many scans and scanned resources it answered null,
	// which the summaries leave out. The card names either, the errors first.
	partial       string
	nulledEntries int
}

// reportWithheld is what GitLab means by a report it answers null with no
// error: the resolver gives nothing to a caller who may not
// read_security_resource on the project, and an object with every scan type
// null for a pipeline that ran no scan (Resolvers::SecurityReportSummaryResolver
// and Security::ReportSummaryService at v19.7.0-ee). Read as the second, the
// first told a caller without the role that no security scan had run.
const reportWithheld = "pipeline_security_summary: GitLab answered the security report of pipeline %q in project %q as null with no error, so what its scans found is unknown" + projectCountRefused

// PipelineSecuritySummary retrieves a pipeline's security report summary via GraphQL.
//
// GitLab nulls what it could not resolve where it sits and says why in
// errors[]: it does so for the scanned resources of a caller it rate limits,
// or whose report artifacts are too large. A report that still holds a scan
// type is answered with that account, and one that holds none is the error,
// since it would read as a pipeline no scan ran in.
func PipelineSecuritySummary(ctx context.Context, client *gitlabclient.Client, input PipelineSecuritySummaryInput) (PipelineSecuritySummaryOutput, error) {
	if input.ProjectPath == "" {
		return PipelineSecuritySummaryOutput{}, toolutil.ErrRequiredString("pipeline_security_summary", "project_path")
	}
	if input.PipelineIID == "" {
		return PipelineSecuritySummaryOutput{}, toolutil.ErrRequiredString("pipeline_security_summary", "pipeline_iid")
	}

	var resp struct {
		Data struct {
			Project *gqlSecurityProject `json:"project"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}

	_, err := client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query: queryPipelineSecuritySummary,
		Variables: map[string]any{
			"projectPath": input.ProjectPath,
			"pipelineIID": input.PipelineIID,
		},
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return PipelineSecuritySummaryOutput{}, toolutil.WrapErrWithHint("pipeline_security_summary", err, "verify the project fullPath and pipeline_iid are correct")
	}

	said := toolutil.GraphQLTopLevelError("pipeline_security_summary", resp.Errors)
	summary := resp.Data.Project.report()
	switch {
	case said != nil && (summary == nil || *summary == gqlSecurityReportSummary{}):
		return PipelineSecuritySummaryOutput{}, said
	case resp.Data.Project == nil:
		return PipelineSecuritySummaryOutput{}, fmt.Errorf("pipeline_security_summary: project %q not found", input.ProjectPath)
	case resp.Data.Project.Pipeline == nil:
		return PipelineSecuritySummaryOutput{}, fmt.Errorf("pipeline_security_summary: pipeline %q not found in project %q", input.PipelineIID, input.ProjectPath)
	case summary == nil:
		return PipelineSecuritySummaryOutput{}, fmt.Errorf(reportWithheld, input.PipelineIID, input.ProjectPath)
	}

	out := PipelineSecuritySummaryOutput{nulledEntries: summary.nulled()}
	if said != nil {
		out.partial = said.Error()
	}
	total := 0

	if summary.Sast != nil {
		out.Sast = gqlToScannerSummary(summary.Sast)
		total += summary.Sast.VulnerabilitiesCount
	}
	if summary.Dast != nil {
		out.Dast = gqlToScannerSummary(summary.Dast)
		total += summary.Dast.VulnerabilitiesCount
	}
	if summary.DependencyScanning != nil {
		out.DependencyScanning = gqlToScannerSummary(summary.DependencyScanning)
		total += summary.DependencyScanning.VulnerabilitiesCount
	}
	if summary.ContainerScanning != nil {
		out.ContainerScanning = gqlToScannerSummary(summary.ContainerScanning)
		total += summary.ContainerScanning.VulnerabilitiesCount
	}
	if summary.SecretDetection != nil {
		out.SecretDetection = gqlToScannerSummary(summary.SecretDetection)
		total += summary.SecretDetection.VulnerabilitiesCount
	}
	if summary.CoverageFuzzing != nil {
		out.CoverageFuzzing = gqlToScannerSummary(summary.CoverageFuzzing)
		total += summary.CoverageFuzzing.VulnerabilitiesCount
	}
	if summary.APIFuzzing != nil {
		out.APIFuzzing = gqlToScannerSummary(summary.APIFuzzing)
		total += summary.APIFuzzing.VulnerabilitiesCount
	}
	if summary.ClusterImageScanning != nil {
		out.ClusterImageScanning = gqlToScannerSummary(summary.ClusterImageScanning)
		total += summary.ClusterImageScanning.VulnerabilitiesCount
	}

	out.TotalVulnerabilities = total
	return out, nil
}

// report is the security report summary of the project's pipeline, and nil
// when GitLab answered the project, the pipeline or the summary null.
func (p *gqlSecurityProject) report() *gqlSecurityReportSummary {
	if p == nil || p.Pipeline == nil {
		return nil
	}
	return p.Pipeline.SecurityReportSummary
}

// nulled counts the scans and the scanned resources GitLab answered null,
// which the summary of each scan type leaves out, and one for each list of
// them that is null itself or whose connection is.
func (s *gqlSecurityReportSummary) nulled() int {
	return toolutil.SumNodes([]*gqlScannerSummary{
		s.Sast, s.Dast, s.DependencyScanning, s.ContainerScanning,
		s.SecretDetection, s.CoverageFuzzing, s.APIFuzzing, s.ClusterImageScanning,
	}, func(scanner gqlScannerSummary) int {
		return toolutil.HiddenNodes(scanner.Scans.Nodes) + toolutil.HiddenNodes(scanner.ScannedResources.Nodes)
	})
}

// gqlToScannerSummary converts a raw GraphQL scanner summary struct into a
// [ScannerSummaryItem] output struct.
func gqlToScannerSummary(s *gqlScannerSummary) *ScannerSummaryItem {
	item := &ScannerSummaryItem{
		VulnerabilitiesCount:    s.VulnerabilitiesCount,
		ScannedResourcesCount:   s.ScannedResourcesCount,
		ScannedResourcesCsvPath: s.ScannedResourcesCsvPath,
	}
	for _, scan := range s.Scans.Nodes {
		if scan != nil {
			item.Scans = append(item.Scans, ScanItem(*scan))
		}
	}
	for _, resource := range s.ScannedResources.Nodes {
		if resource != nil {
			item.ScannedResources = append(item.ScannedResources, ScannedResourceItem(*resource))
		}
	}
	return item
}
