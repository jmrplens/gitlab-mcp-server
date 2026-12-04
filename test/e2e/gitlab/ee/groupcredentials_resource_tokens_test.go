// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// groupcredentials_resource_tokens_test.go covers the four credentials
// inventory actions GitLab serves on GitLab.com alone (assignable_when
// saas): a self-managed instance answers each with 404, and each refusal
// is held to the hint that names GitLab.com.

package ee

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestGroupCredentialResourceTokens_SelfManaged_EveryActionIsNotFound
// drives the listing, the revocation and both rotations on a fresh group on
// every surface and holds each to GitLab's 404 and the GitLab.com hint.
func TestGroupCredentialResourceTokens_SelfManaged_EveryActionIsNotFound(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate)))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("credrat"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		params := map[string]any{"group_id": group.IDParam()}
		token := withParams(params, map[string]any{"token_id": missingCredentialID})

		refused := harness.Refused(s, actionGroupCredentialListResource, params, harness.FailureNotFound)
		assertMentions(e, "the resource token listing", refused, "GitLab.com only")
		refused = harness.Refused(s, actionGroupCredentialRevokeResource, token, harness.FailureNotFound)
		assertMentions(e, "the resource token revocation", refused, "GitLab.com only")
		refused = harness.Refused(s, actionGroupCredentialRotateResource, token, harness.FailureNotFound)
		assertMentions(e, "the resource token rotation", refused, "GitLab.com only")
		refused = harness.Refused(s, actionGroupCredentialRotatePAT, token, harness.FailureNotFound)
		assertMentions(e, "the personal token rotation", refused, "GitLab.com only")
	})
}
