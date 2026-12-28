// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securityfindings

import (
	"context"
	"fmt"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The three actions that open something from a finding: an issue, a merge
// request with the patch its report proposes, and a Jira issue. Each creates
// the finding's vulnerability when it has none and links what it opened to it.
//
// Two of the mutations take the project as a global ID and one as a path, and
// the inputs name it the same way, since GitLab reads neither where it takes
// the other.

const mutationCreateIssue = `
mutation($project: ProjectID!, $uuid: String!) {
  securityFindingCreateIssue(input: {project: $project, uuid: $uuid}) {
    issue {` + toolutil.VulnerabilityReferenceSelection + `}
    errors
  }
}
`

const mutationCreateMergeRequest = `
mutation($projectPath: ID!, $uuid: String!) {
  securityFindingCreateMergeRequest(input: {projectPath: $projectPath, uuid: $uuid}) {
    mergeRequest {` + toolutil.VulnerabilityReferenceSelection + `}
    errors
  }
}
`

// mutationCreateExternalIssue writes the tracker and the link type out: GitLab
// requires both and each enum has one value.
const mutationCreateExternalIssue = `
mutation($project: ProjectID!, $uuid: String!) {
  securityFindingExternalIssueLinkCreate(input: {project: $project, uuid: $uuid, externalTracker: JIRA, linkType: CREATED}) {
    externalIssueLink {` + toolutil.VulnerabilityExternalIssueLinkSelection + `}
    errors
  }
}
`

const (
	// developerRole names who may link a finding to an issue or ask for its
	// token's status.
	developerRole = "needs the Developer or the Security Manager role in the project, or a custom role with the permission, and GitLab Ultimate"

	// linkCheck is how to see what a write that answered nothing opened.
	linkCheck = "read the finding with security_finding.get, which answers its issue_links and its merge_request,"
)

// The operations of the three.
var (
	createIssueOperation = operation{
		name: "security_finding_issue_create", field: "securityFindingCreateIssue",
		refusal: "opening an issue from a finding " + developerRole + "; check project_id with project.get",
		notDone: "check uuid with security_finding.list, and that the project has issues enabled with project.get",
		object:  "issue", check: linkCheck,
	}
	createMergeRequestOperation = operation{
		name: "security_finding_merge_request_create", field: "securityFindingCreateMergeRequest",
		refusal: maintainerRefusal,
		older:   needsProjectPath,
		notDone: "a merge request takes the patch the scanner's report proposes, which security_finding.get answers as remediations and few scanners write; " +
			"it has to apply to the default branch as it is now",
		object: "merge request", check: linkCheck,
	}
	createExternalIssueOperation = operation{
		name: "security_finding_external_issue_create", field: "securityFindingExternalIssueLinkCreate",
		refusal: "opening a Jira issue from a finding " + developerRole + "; check project_id with project.get",
		notDone: "it needs the project's Jira integration set to create issues from vulnerabilities, which project.integration_get reads; " +
			"GitLab may have changed the finding's state before Jira refused, so read it with security_finding.get",
		object: "external issue link", check: "look for the issue in Jira",
	}
)

// CreateIssueInput is the input for opening an issue from a finding, in
// GitLab or in Jira.
type CreateIssueInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"ID of the project the finding belongs to: numeric or global (gid://gitlab/Project/42), not a path,required"`
	UUID      string               `json:"uuid" jsonschema:"UUID of the finding as security_finding.list answers it,required"`
}

// CreateMergeRequestInput is the input for opening a merge request with the
// patch a finding's report proposes.
type CreateMergeRequestInput struct {
	ProjectPath string `json:"project_path" jsonschema:"Full path of the project the finding belongs to (e.g. my-group/my-project),required"`
	UUID        string `json:"uuid" jsonschema:"UUID of the finding as security_finding.list answers it,required"`
}

// CreateIssueOutput is the issue opened from a finding.
type CreateIssueOutput struct {
	toolutil.HintableOutput
	UUID  string                                `json:"uuid"`
	Issue toolutil.VulnerabilityReferenceOutput `json:"issue"`

	// partial is GitLab's account of an issue it answered in part.
	partial string
}

// CreateMergeRequestOutput is the merge request opened from a finding.
type CreateMergeRequestOutput struct {
	toolutil.HintableOutput
	UUID         string                                `json:"uuid"`
	MergeRequest toolutil.VulnerabilityReferenceOutput `json:"merge_request"`

	// partial is GitLab's account of a merge request it answered in part.
	partial string
}

// CreateExternalIssueOutput is the link to the Jira issue opened from a
// finding. The issue is what Jira says of it, and is left out when Jira did
// not answer.
type CreateExternalIssueOutput struct {
	toolutil.HintableOutput
	UUID              string                                        `json:"uuid"`
	ExternalIssueLink toolutil.VulnerabilityExternalIssueLinkOutput `json:"external_issue_link"`

	// partial is GitLab's account of a link it answered in part.
	partial string
}

// The payloads of the three. What each opened is a pointer so that a write
// GitLab ran and answered without it is told apart.
type (
	gqlIssuePayload struct {
		Issue  *toolutil.GraphQLVulnerabilityReference `json:"issue"`
		Errors []string                                `json:"errors"`
	}
	gqlMergeRequestPayload struct {
		MergeRequest *toolutil.GraphQLVulnerabilityReference `json:"mergeRequest"`
		Errors       []string                                `json:"errors"`
	}
	gqlExternalIssuePayload struct {
		ExternalIssueLink *toolutil.GraphQLVulnerabilityExternalIssueLink `json:"externalIssueLink"`
		Errors            []string                                        `json:"errors"`
	}
)

// projectVars builds the variables of a mutation that takes the project as a
// global ID, and refuses a project_id that is no ID of a project: GitLab reads
// no path there and would answer one with a refusal that names no parameter.
func projectVars(op operation, input CreateIssueInput) (map[string]any, error) {
	if input.ProjectID == "" {
		return nil, toolutil.ErrRequiredString(op.name, "project_id")
	}
	if input.UUID == "" {
		return nil, toolutil.ErrRequiredString(op.name, "uuid")
	}
	id, err := input.ProjectID.Int64()
	if err != nil {
		var typeName string
		if typeName, id, err = toolutil.ParseGID(input.ProjectID.String()); typeName != "Project" {
			id = 0
		}
	}
	if err != nil || id <= 0 {
		return nil, fmt.Errorf("%s: project_id %q is not the ID of a project, numeric or global (gid://gitlab/Project/42). A path is not accepted here: project.get answers the ID of one", op.name, input.ProjectID)
	}
	return map[string]any{"project": toolutil.FormatGID("Project", id), "uuid": input.UUID}, nil
}

// CreateIssue opens a confidential issue from a finding and links it to the
// finding's vulnerability, which GitLab creates when there is none.
func CreateIssue(ctx context.Context, client *gitlabclient.Client, input CreateIssueInput) (CreateIssueOutput, error) {
	vars, err := projectVars(createIssueOperation, input)
	if err != nil {
		return CreateIssueOutput{}, err
	}
	payload, partial, err := runMutation(ctx, client, createIssueOperation, mutationCreateIssue, vars, func(p *gqlIssuePayload) (held bool, refusals []string) {
		return p.Issue != nil, p.Errors
	})
	if err != nil {
		return CreateIssueOutput{}, err
	}
	return CreateIssueOutput{UUID: input.UUID, Issue: *payload.Issue.Output(), partial: partial}, nil
}

// CreateMergeRequest opens a merge request with the first patch a finding's
// report proposes, on a branch GitLab names, into the default branch.
func CreateMergeRequest(ctx context.Context, client *gitlabclient.Client, input CreateMergeRequestInput) (CreateMergeRequestOutput, error) {
	vars, err := findingVars(createMergeRequestOperation, input.ProjectPath, input.UUID)
	if err != nil {
		return CreateMergeRequestOutput{}, err
	}
	payload, partial, err := runMutation(ctx, client, createMergeRequestOperation, mutationCreateMergeRequest, vars, func(p *gqlMergeRequestPayload) (held bool, refusals []string) {
		return p.MergeRequest != nil, p.Errors
	})
	if err != nil {
		return CreateMergeRequestOutput{}, err
	}
	return CreateMergeRequestOutput{UUID: input.UUID, MergeRequest: *payload.MergeRequest.Output(), partial: partial}, nil
}

// CreateExternalIssue opens a Jira issue from a finding and links it to the
// finding's vulnerability, which GitLab creates when there is none.
func CreateExternalIssue(ctx context.Context, client *gitlabclient.Client, input CreateIssueInput) (CreateExternalIssueOutput, error) {
	vars, err := projectVars(createExternalIssueOperation, input)
	if err != nil {
		return CreateExternalIssueOutput{}, err
	}
	payload, partial, err := runMutation(ctx, client, createExternalIssueOperation, mutationCreateExternalIssue, vars, func(p *gqlExternalIssuePayload) (held bool, refusals []string) {
		return p.ExternalIssueLink != nil, p.Errors
	})
	if err != nil {
		return CreateExternalIssueOutput{}, err
	}
	return CreateExternalIssueOutput{UUID: input.UUID, ExternalIssueLink: payload.ExternalIssueLink.Output(), partial: partial}, nil
}
