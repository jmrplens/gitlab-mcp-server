// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package organizations

import (
	"context"
	"errors"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opArtifactCentralGet is the operation an error of the read is wrapped with.
const opArtifactCentralGet = "organization_artifact_central_get"

// The hints of the Artifact Central read. GitLab answers null both for an
// organization without one and for a caller it does not let read it, so the
// second names every cause it can be.
const (
	hintArtifactCentralOrganization = "verify organization_id (a self-managed instance holds the default organization, ID 1) and that the token can read the organization; the read needs GitLab 19.7 or later"
	hintArtifactCentralUnavailable  = "the organization has no Artifact Central the token can read: it is not activated for the organization, the instance has not enabled it (GitLab marks it a beta), or the user holds no Artifact Central role"
)

// ArtifactCentralOutput is the Artifact Central an organization is activated
// for, as the ArtifactCentral GraphQL type describes it.
type ArtifactCentralOutput struct {
	toolutil.HintableOutput
	// OrganizationID is the organization the call named; GitLab does not
	// send it.
	OrganizationID int64  `json:"organization_id"`
	ID             string `json:"id"                   jsonschema:"Artifact Central's UUID for the namespace mapped to the organization, which is not a GitLab ID"`
	Slug           string `json:"slug,omitempty"       jsonschema:"Artifact Central's immutable identifier for the namespace, absent when the status is unknown"`
	Status         string `json:"status"               jsonschema:"active, suspended, limit_blocked, disabled, blocked, deleted, purged or unknown, which GitLab may add values to"`
	CreatedAt      string `json:"created_at,omitempty" jsonschema:"When Artifact Central was provisioned, absent when the status is unknown"`
}

// GetArtifactCentral reads the Artifact Central an organization is activated
// for, over GraphQL.
func GetArtifactCentral(ctx context.Context, client *gitlabclient.Client, input OrganizationInput) (ArtifactCentralOutput, error) {
	if err := requireOrganization(ctx, opArtifactCentralGet, input.OrganizationID); err != nil {
		return ArtifactCentralOutput{}, err
	}
	central, resp, err := client.GL().ArtifactCentral.GetArtifactCentral(input.OrganizationID, gl.WithContext(ctx))
	if errors.Is(err, gl.ErrArtifactCentralNotAvailable) {
		return ArtifactCentralOutput{}, toolutil.WrapErrWithHint(opArtifactCentralGet, err, hintArtifactCentralUnavailable)
	}
	// The request names the organization in a header too, and GitLab answers
	// one that is not there with a 404 before it reads the document
	// (UnknownOrganizationError in app/controllers/graphql_controller.rb at
	// v19.7.0-ee), so the answer is not the 200 a GraphQL refusal has.
	if errors.Is(err, gl.ErrNotFound) {
		return ArtifactCentralOutput{}, toolutil.WrapErrWithHint(opArtifactCentralGet, err, hintArtifactCentralOrganization)
	}
	if err != nil {
		return ArtifactCentralOutput{}, toolutil.WrapAnsweredErrWithHint(opArtifactCentralGet, resp, err, hintArtifactCentralOrganization)
	}
	out := ArtifactCentralOutput{
		OrganizationID: input.OrganizationID,
		ID:             central.ID,
		Status:         central.Status,
		CreatedAt:      toolutil.RFC3339Ptr(central.CreatedAt),
	}
	if central.Slug != nil {
		out.Slug = *central.Slug
	}
	return out, nil
}
