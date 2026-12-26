// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securityfindings

import (
	"context"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const mutationRefreshTokenStatus = `
mutation($projectPath: ID!, $uuid: String!) {
  refreshSecurityFindingTokenStatus(input: {projectPath: $projectPath, securityFindingUuid: $uuid}) {
    findingTokenStatus {` + toolutil.VulnerabilityTokenStatusSelection + `}
    errors
  }
}
`

// refreshTokenStatusOperation is how the refresh is reported. GitLab answers a
// project whose validity checks are off as it answers one it does not find.
var refreshTokenStatusOperation = operation{
	name: "security_finding_secret_validity_check", field: "refreshSecurityFindingTokenStatus",
	refusal: "asking whether a leaked token still works " + developerRole + ", and validity checks turned on in the project; " +
		"check project_path with project.get and uuid with security_finding.list",
	older:   needsProjectPath,
	notDone: "only a finding of secret detection, whose token is of a kind GitLab can verify, has a status",
	object:  "token status", check: "read the finding's token_status with security_finding.get",
}

// RefreshTokenStatusInput is the input for asking whether the token a finding
// exposed still works.
type RefreshTokenStatusInput struct {
	ProjectPath string `json:"project_path" jsonschema:"Full path of the project the finding belongs to (e.g. my-group/my-project),required"`
	UUID        string `json:"uuid" jsonschema:"UUID of the secret detection finding as security_finding.list answers it,required"`
}

// RefreshTokenStatusOutput says whether the token a finding exposed still
// works, as GitLab has just verified it.
type RefreshTokenStatusOutput struct {
	toolutil.HintableOutput
	UUID        string                                  `json:"uuid"`
	TokenStatus toolutil.VulnerabilityTokenStatusOutput `json:"token_status"`

	// partial is GitLab's account of a status it answered in part.
	partial string
}

// gqlTokenStatusPayload is the payload of the refresh.
type gqlTokenStatusPayload struct {
	FindingTokenStatus *toolutil.GraphQLVulnerabilityTokenStatus `json:"findingTokenStatus"`
	Errors             []string                                  `json:"errors"`
}

// RefreshTokenStatus has GitLab ask the service that issued a leaked token
// whether it still works.
func RefreshTokenStatus(ctx context.Context, client *gitlabclient.Client, input RefreshTokenStatusInput) (RefreshTokenStatusOutput, error) {
	vars, err := findingVars(refreshTokenStatusOperation, input.ProjectPath, input.UUID)
	if err != nil {
		return RefreshTokenStatusOutput{}, err
	}
	payload, partial, err := runMutation(ctx, client, refreshTokenStatusOperation, mutationRefreshTokenStatus, vars, func(p *gqlTokenStatusPayload) (held bool, refusals []string) {
		return p.FindingTokenStatus != nil, p.Errors
	})
	if err != nil {
		return RefreshTokenStatusOutput{}, err
	}
	return RefreshTokenStatusOutput{UUID: input.UUID, TokenStatus: *payload.FindingTokenStatus.Output(), partial: partial}, nil
}
