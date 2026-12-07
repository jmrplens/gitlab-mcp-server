// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// groupsaml_identities_test.go covers a group's SAML identities on a group
// with no SAML SSO, which is every group on the Docker stack. Each of the
// four actions reaches its route and is refused by it in words only that
// route answers (ee/lib/api/provider_identity.rb): the listing with 400,
// since the group has no SAML provider, and the read, the extern_uid update
// and the delete with "404 Identity Not Found", since no identity carries
// the uid. client-go answers every 404 with its shared ErrNotFound and drops
// the body, so those three are held to their class and the SAML hint; the
// listing's 400, which no other route answers, is what shows the routes are
// mounted.

package ee

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestGroupSAMLIdentities_NoSSO_EveryActionIsRefusedByItsRoute drives the
// listing, the read, the extern_uid update and the delete of an identity on
// a fresh top-level group on every surface and holds each to the refusal its
// route gives and the SAML hint.
func TestGroupSAMLIdentities_NoSSO_EveryActionIsRefusedByItsRoute(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("samlid"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		params := map[string]any{"group_id": group.IDParam()}
		identity := withParams(params, map[string]any{"uid": e.Name("uid")})

		refused := harness.Refused(s, actionGroupSAMLIdentityList, params, harness.FailureToolError)
		assertMentions(e, string(actionGroupSAMLIdentityList), refused, "400", "Bad request", "SAML SSO configured")

		refused = harness.Refused(s, actionGroupSAMLIdentityGet, identity, harness.FailureNotFound)
		// The read answers a not-found card, whose hint the server resolves
		// for each surface; the update and the delete answer an error, whose
		// hint keeps the canonical ID.
		assertMentions(e, string(actionGroupSAMLIdentityGet), refused, s.NextStepMention(actionGroupSAMLIdentityList))
		refused = harness.Refused(s, actionGroupSAMLIdentityUpdate, withParams(identity, map[string]any{"extern_uid": e.Name("new")}), harness.FailureNotFound)
		assertMentions(e, string(actionGroupSAMLIdentityUpdate), refused, "group.saml_identity_list")
		refused = harness.Refused(s, actionGroupSAMLIdentityDelete, identity, harness.FailureNotFound)
		assertMentions(e, string(actionGroupSAMLIdentityDelete), refused, "group.saml_identity_list")
	})
}
