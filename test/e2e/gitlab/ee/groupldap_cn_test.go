// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// groupldap_cn_test.go covers the delete of a group's LDAP link by its
// common name alone and the two listings of the LDAP directory's groups.
// A link is a record GitLab keeps about a provider, so it is added, deleted
// by common name and found gone on any licensed instance; the directory
// listings read the LDAP server itself, which the Docker stack's omnibus
// configuration does not wire to the instance, so the scenario takes what
// GitLab answers: a listing when a server answers, GitLab's own refusal
// otherwise.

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

// TestLDAPGroups_DirectoryListings_AnswerOrAreRefusedByGitLab lists the
// directory's groups across every provider and for the stack's provider on
// every surface. An instance whose LDAP server answers lists its groups; one
// whose omnibus configuration names no server refuses, and the refusal must
// be GitLab's own and carry the hint naming the LDAP server and the
// administrator access the routes need.
func TestLDAPGroups_DirectoryListings_AnswerOrAreRefusedByGitLab(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		assertLDAPGroupListing(e, s, actionGroupLDAPGroupList, map[string]any{"search": "e2e"})
		assertLDAPGroupListing(e, s, actionGroupLDAPGroupListForProvider, map[string]any{"provider": ldapProvider, "search": "e2e"})
	})
}

// assertLDAPGroupListing holds one directory listing to a list or to a
// refusal that is GitLab's own and carries the hint.
func assertLDAPGroupListing(e *harness.Env, s *harness.Session, id harness.ActionID, params map[string]any) {
	e.T.Helper()
	listed, err := harness.Try[groupldap.LDAPGroupsOutput](s, id, params)
	if err == nil {
		e.T.Logf("%s listed %d LDAP group(s)", id, len(listed.Groups))
		return
	}
	if !harness.RefusedByGitLab(err) {
		e.T.Errorf("%s failed without reaching GitLab: %v", id, err)
		return
	}
	assertMentions(e, string(id), err.Error(), "LDAP server", "administrator access")
}
