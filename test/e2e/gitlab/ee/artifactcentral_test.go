// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// artifactcentral_test.go covers the Artifact Central read of an
// organization. The service behind it is not part of the GitLab image, so no
// Docker instance has one activated, and what the scenario holds is GitLab's
// answer for an organization without one, told apart from the answer for an
// organization it does not hold.

package ee

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// actionOrganizationArtifactCentralGet reads an organization's Artifact
// Central.
const actionOrganizationArtifactCentralGet harness.ActionID = "group.organization_artifact_central_get"

// TestArtifactCentral_OrganizationWithoutOne_IsToldApartFromAnUnknownOrganization
// reads the default organization's Artifact Central and an unknown
// organization's, and holds each refusal to the hint that names its cause,
// once per surface.
func TestArtifactCentral_OrganizationWithoutOne_IsToldApartFromAnUnknownOrganization(t *testing.T) {
	// Organization.artifactCentral is served under this name from 19.7.
	e := harness.New(t, harness.Needs(harness.GitLabAtLeast(19, 7)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		harness.ExpectToolError(s, actionOrganizationArtifactCentralGet, map[string]any{"organization_id": 1}, "not activated")
		harness.ExpectToolError(s, actionOrganizationArtifactCentralGet, map[string]any{"organization_id": 999999999}, "verify organization_id")
	})
}
