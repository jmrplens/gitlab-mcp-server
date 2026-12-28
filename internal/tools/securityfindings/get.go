// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securityfindings

import (
	"context"
	"fmt"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// getOptionalFields are the fields the get reads on request. Every other field
// the list reads on request is read for one finding always, since it costs one
// finding next to nothing: only a field newer than [findingSelection] is asked
// for by name, because an older GitLab refuses the whole document for it.
var getOptionalFields = toolutil.GraphQLOptionalFields{
	{Name: "unverified", Cost: 1},
	{Name: "validity_display_state", Cost: 1},
}

const (
	// morePageSelection asks a connection whether its first page, the only one
	// a finding is read with, is all of it.
	morePageSelection = `pageInfo { hasNextPage }`

	// detailSelection is what the list reads on request and every GitLab this
	// server supports has, which one finding is always read with.
	detailSelection = `
          aiResolutionAvailable
          aiResolutionEnabled
          severityOverrides {` + toolutil.VulnerabilitySeverityOverridesSelection + morePageSelection + `}
          issueLinks {` + toolutil.VulnerabilityIssueLinksSelection + morePageSelection + `}
          mergeRequest {` + toolutil.VulnerabilityReferenceSelection + `}`

	// changedFindingSelection is the finding a mutation of 19.6 or newer
	// answers, every field of it, since each GitLab that has the mutation has
	// them all.
	changedFindingSelection = findingSelection + `
          unverified
          validityDisplayState` + detailSelection
)

// queryGetFinding reads one finding of a pipeline by its UUID.
const queryGetFinding = `
query(
  $projectPath: ID!
  $pipelineIID: ID!
  $uuid: String!
  $withUnverified: Boolean = false
  $withValidityDisplayState: Boolean = false
) {
  project(fullPath: $projectPath) {
    pipeline(iid: $pipelineIID) {
      securityReportFinding(uuid: $uuid) {` + findingSelection + `
          unverified @include(if: $withUnverified)
          validityDisplayState @include(if: $withValidityDisplayState)` + detailSelection + `
      }
    }
  }
}
`

// getOperation is how the get is reported.
var getOperation = operation{
	name: "security_finding_get",
	refusal: "reading a pipeline's findings needs the Developer or the Security Manager role in the project and GitLab Ultimate; " +
		"check project_path with project.get",
}

// GetInput is the input for reading one finding of a pipeline.
type GetInput struct {
	ProjectPath string   `json:"project_path" jsonschema:"Full path of the project (e.g. my-group/my-project),required"`
	PipelineIID string   `json:"pipeline_iid" jsonschema:"Pipeline IID within the project,required"`
	UUID        string   `json:"uuid" jsonschema:"UUID of the finding as security_finding.list answers it,required"`
	Include     []string `json:"include,omitempty" jsonschema:"Fields to answer besides the usual ones, each under the name given here. A field GitLab does not have yet fails the whole call: unverified needs GitLab 18.11 and validity_display_state 19.5"`
}

// GetOutput is the output for reading one finding of a pipeline.
type GetOutput struct {
	toolutil.HintableOutput
	FindingDetail

	// partial is GitLab's account of a finding it answered in part, as
	// [ListOutput.partial] is of a page.
	partial string
}

// FindingDetail is one finding read whole, and which of its lists GitLab cut
// at the largest page it answers.
type FindingDetail struct {
	Finding               FindingItem `json:"finding"`
	MoreSeverityOverrides bool        `json:"more_severity_overrides,omitempty" jsonschema:"Whether the finding has more severity changes than the 100 GitLab answers"`
	MoreIssueLinks        bool        `json:"more_issue_links,omitempty"        jsonschema:"Whether the finding has more linked issues than the 100 GitLab answers"`
}

// gqlMorePage decodes what [morePageSelection] selects.
type gqlMorePage struct {
	PageInfo struct {
		HasNextPage bool `json:"hasNextPage"`
	} `json:"pageInfo"`
}

// gqlFindingDetail decodes a finding read with [detailSelection]: the finding
// of the list, whose two connections are read here instead, each with whether
// it goes on.
type gqlFindingDetail struct {
	gqlFindingNode
	SeverityOverrides *struct {
		toolutil.GraphQLVulnerabilitySeverityOverrides
		gqlMorePage
	} `json:"severityOverrides"`
	IssueLinks *struct {
		toolutil.GraphQLVulnerabilityIssueLinks
		gqlMorePage
	} `json:"issueLinks"`
}

// output converts the finding. op names the operation, and partial is GitLab's
// account of the errors beside the finding. With none, the account is of the
// entries inside the finding that GitLab answered null and said nothing about.
func (d gqlFindingDetail) output(op operation, partial string) (detail FindingDetail, account string) {
	node := d.gqlFindingNode
	if overrides := d.SeverityOverrides; overrides != nil {
		node.SeverityOverrides = &overrides.GraphQLVulnerabilitySeverityOverrides
		detail.MoreSeverityOverrides = overrides.PageInfo.HasNextPage
	}
	if links := d.IssueLinks; links != nil {
		node.IssueLinks = &links.GraphQLVulnerabilityIssueLinks
		detail.MoreIssueLinks = links.PageInfo.HasNextPage
	}
	detail.Finding = nodeToItem(node)
	if partial == "" {
		partial = toolutil.GraphQLNullEntries(op.name, "the severity changes and issue links of the finding", node.nulled())
	}
	return detail, partial
}

// gqlGetProject is the project the get reads, with every level a pointer:
// GitLab answers null for one it does not find.
type gqlGetProject struct {
	Pipeline *struct {
		SecurityReportFinding *gqlFindingDetail `json:"securityReportFinding"`
	} `json:"pipeline"`
}

// Get retrieves one finding of a pipeline via the GitLab GraphQL API.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (GetOutput, error) {
	for _, required := range []struct{ field, value string }{
		{"project_path", input.ProjectPath},
		{"pipeline_iid", input.PipelineIID},
		{"uuid", input.UUID},
	} {
		if required.value == "" {
			return GetOutput{}, toolutil.ErrRequiredString(getOperation.name, required.field)
		}
	}
	flags, _, err := getOptionalFields.Select(input.Include)
	if err != nil {
		return GetOutput{}, fmt.Errorf("%s: %w", getOperation.name, err)
	}

	var resp struct {
		Data struct {
			Project *gqlGetProject `json:"project"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	vars := map[string]any{"projectPath": input.ProjectPath, "pipelineIID": input.PipelineIID, "uuid": input.UUID}
	_, err = client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     toolutil.TrimGraphQLDocument(queryGetFinding, vars, flags...),
		Variables: vars,
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return GetOutput{}, toolutil.WrapErrWithMessage(getOperation.name, err)
	}

	// Errors beside a finding say which of its fields GitLab could not
	// resolve; beside a null they say why there is none.
	said := getOperation.topLevelError(resp.Errors)
	answered, missing := findingAnswered(resp.Data.Project, input)
	if answered == nil {
		if said != nil {
			return GetOutput{}, said
		}
		return GetOutput{}, toolutil.WrapErrWithHint(getOperation.name, gl.ErrNotFound, missing)
	}
	partial := ""
	if said != nil {
		partial = said.Error()
	}
	var out GetOutput
	out.FindingDetail, out.partial = answered.output(getOperation, partial)
	return out, nil
}

// findingAnswered is the finding GitLab answered, or none and what to check of
// the level it answered null.
func findingAnswered(project *gqlGetProject, input GetInput) (finding *gqlFindingDetail, missing string) {
	switch {
	case project == nil:
		return nil, fmt.Sprintf("GitLab found no project %q the caller can read; check project_path with project.get", input.ProjectPath)
	case project.Pipeline == nil:
		return nil, fmt.Sprintf("GitLab found no pipeline with pipeline_iid %q in %q; check it with pipeline.list, which gives the iid beside the id", input.PipelineIID, input.ProjectPath)
	case project.Pipeline.SecurityReportFinding == nil:
		return nil, fmt.Sprintf("pipeline %q has no finding with uuid %q that the caller can read; check it with security_finding.list, since a finding is read from the latest successful scans of the pipeline and its child pipelines", input.PipelineIID, input.UUID)
	}
	return project.Pipeline.SecurityReportFinding, ""
}
