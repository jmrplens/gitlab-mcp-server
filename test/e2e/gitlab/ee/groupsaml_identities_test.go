// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// groupsaml_identities_test.go covers a group's SAML identities on a group
// with no SAML SSO, which is every group on the Docker stack: each of the
// four actions reaches GitLab and is refused by it, and each refusal carries
// the hint naming what the identities need.

package ee

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupsaml"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestGroupSAMLIdentities_NoSSO_EveryActionIsRefusedByGitLab drives the
// listing, the read, the extern_uid update and the delete of an identity on
// a fresh top-level group on every surface and holds each to GitLab's own
// refusal and the SAML hint.
func TestGroupSAMLIdentities_NoSSO_EveryActionIsRefusedByGitLab(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("samlid"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		params := map[string]any{"group_id": group.IDParam()}
		identity := withParams(params, map[string]any{"uid": e.Name("uid")})

		_, err := harness.Try[groupsaml.IdentityListOutput](s, actionGroupSAMLIdentityList, params)
		assertSAMLIdentityRefusal(e, actionGroupSAMLIdentityList, err)
		_, err = harness.Try[groupsaml.IdentityOutput](s, actionGroupSAMLIdentityGet, identity)
		assertSAMLIdentityRefusal(e, actionGroupSAMLIdentityGet, err)
		_, err = harness.Try[groupsaml.IdentityOutput](s, actionGroupSAMLIdentityUpdate, withParams(identity, map[string]any{"extern_uid": e.Name("new")}))
		assertSAMLIdentityRefusal(e, actionGroupSAMLIdentityUpdate, err)
		_, err = harness.Try[groupsaml.IdentityOutput](s, actionGroupSAMLIdentityDelete, identity)
		assertSAMLIdentityRefusal(e, actionGroupSAMLIdentityDelete, err)
	})
}

// assertSAMLIdentityRefusal holds one call to a refusal that is GitLab's own
// and carries the hint naming SAML SSO.
func assertSAMLIdentityRefusal(e *harness.Env, id harness.ActionID, err error) {
	e.T.Helper()
	if err == nil {
		e.T.Errorf("%s answered on a group with no SAML SSO", id)
		return
	}
	if !harness.RefusedByGitLab(err) {
		e.T.Errorf("%s failed without reaching GitLab: %v", id, err)
		return
	}
	assertMentions(e, string(id), err.Error(), "SAML SSO configured", "Owner role")
}
