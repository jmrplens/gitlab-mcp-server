// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// groupldap_cn_test.go covers the delete of a group's LDAP link by its
// common name alone and the two listings of the LDAP directory's groups.
// A link is a record GitLab keeps about a provider, so it is added, deleted
// by common name and found gone on any licensed instance; the directory
// listings read the LDAP server itself, which the Docker stack's omnibus
// configuration does not wire to the instance (no ldap_servers), and on
// such an instance GitLab answers both with a 500: GET /ldap/groups reads
// the first configured server's provider name off an empty list, and GET
// /ldap/ldapmain/groups names a provider the instance does not know. The
// scenario pins that answer, through the hint the handlers give a 500 only.

package ee

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupldap"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestGroupLDAPLinks_DeleteByCN_RemovesTheLink adds a link on every surface
// in a group of its own, deletes it by its common name alone, and finds it
// gone from the listing.
func TestGroupLDAPLinks_DeleteByCN_RemovesTheLink(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("ldapcn"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		params := map[string]any{"group_id": group.IDParam()}
		cn := e.Name("cn")

		harness.DoVoid(s, actionGroupLDAPLinkAdd, withParams(params, map[string]any{
			"cn": cn, "group_access": ldapGroupAccess, "provider": ldapProvider,
		}))
		if listed := harness.Do[groupldap.ListOutput](s, actionGroupLDAPLinkList, params); !containsCN(listed.Links, cn) {
			e.T.Fatalf("the group's LDAP links do not hold %q: %v", cn, ldapLinkCNs(listed.Links))
		}
		harness.DoVoid(s, actionGroupLDAPLinkDeleteByCN, withParams(params, map[string]any{"cn": cn}))
		if after := harness.Do[groupldap.ListOutput](s, actionGroupLDAPLinkList, params); containsCN(after.Links, cn) {
			e.T.Errorf("the group's LDAP links still hold %q after its delete by cn", cn)
		}
	})
}

// TestLDAPGroups_DirectoryListings_WithoutAnLDAPServer_FailWith500 lists
// the first configured provider's groups and the stack's provider's groups
// on every surface of an instance that configures no LDAP server, and holds
// each to the 500 GitLab answers there: the hint naming it is given for a
// 500 alone, so a 404 of an unmounted route or a 403 cannot pass for it.
// Only the Docker stack is known to configure no LDAP server, so a
// self-hosted run skips it.
func TestLDAPGroups_DirectoryListings_WithoutAnLDAPServer_FailWith500(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	if !e.DockerMode() {
		e.Skipf("the refusal holds only on an instance with no LDAP server, which only the Docker stack guarantees")
	}

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		assertLDAPGroupListingFails500(e, s, actionGroupLDAPGroupList, map[string]any{"search": "e2e"})
		assertLDAPGroupListingFails500(e, s, actionGroupLDAPGroupListForProvider, map[string]any{"provider": ldapProvider, "search": "e2e"})
	})
}

// assertLDAPGroupListingFails500 holds one directory listing to the hint
// its handler gives GitLab's 500 alone, beside the access the routes need.
func assertLDAPGroupListingFails500(e *harness.Env, s *harness.Session, id harness.ActionID, params map[string]any) {
	e.T.Helper()
	said := harness.ExpectToolError(s, id, params, "fails with 500 when the instance configures no LDAP server")
	assertMentions(e, string(id), said, "administrator access")
}
