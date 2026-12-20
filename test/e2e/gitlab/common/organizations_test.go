// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// organizations_test.go covers the organization actions on a self-managed
// instance, which holds one organization, the default one, and every user
// in it: the users are listed and one has its access level raised and put
// back, and every other write is held to the refusal GitLab gives it there,
// each one a route's own answer rather than a missing route's.

package common

import (
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/organizations"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestOrganizations_DefaultOrganization_ListsUpdatesAndHoldsEachRefusal
// lists the default organization's users, makes a fresh user its owner and
// puts the user back, reads that one user where GitLab serves the read, and
// holds the create, delete, restore, user transfer, add and remove to
// GitLab's answer on an instance with one organization, once per surface. The
// access level is instance-wide state, so the scenario holds the instance
// lock.
func TestOrganizations_DefaultOrganization_ListsUpdatesAndHoldsEachRefusal(t *testing.T) {
	// The user, restore and transfer routes of lib/api/organizations.rb are
	// mounted from GitLab 19.6.
	e := harness.New(t, harness.Needs(harness.NeedAdmin, harness.GitLabAtLeast(19, 6)), harness.Locks(harness.LockInstanceGlobal))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.User {
		return fixture.NewUser(e, "orguser")
	}, func(e *harness.Env, surface harness.Surface, user fixture.User) {
		s := e.On(surface)
		organization := map[string]any{"organization_id": defaultOrganizationID}
		member := withParams(organization, map[string]any{"user_id": user.ID})

		listed := harness.Do[organizations.UserListOutput](s, actionOrganizationUserList, withParams(organization, map[string]any{"per_page": 100}))
		if len(listed.Users) == 0 {
			e.T.Errorf("the default organization lists no users")
		}
		if !slices.ContainsFunc(listed.Users, func(u organizations.UserOutput) bool { return u.AccessLevel == "owner" }) {
			e.T.Errorf("the default organization lists no owner: %+v", listed.Users)
		}

		raised := harness.Do[organizations.UserOutput](s, actionOrganizationUserUpdate, withParams(member, map[string]any{"access_level": "owner"}))
		if raised.UserID != user.ID || raised.AccessLevel != "owner" {
			e.T.Errorf("%s answered %+v, want user %d as owner", actionOrganizationUserUpdate, raised, user.ID)
		}
		// The read of one user, and a user named by username, came with 19.7.
		if e.GitLabAtLeast(19, 7) {
			read := harness.Do[organizations.UserOutput](s, actionOrganizationUserGet, withParams(organization, map[string]any{"user_id": user.Username}))
			if read.UserID != user.ID || read.Username != user.Username || read.AccessLevel != "owner" {
				e.T.Errorf("%s answered %+v, want user %d as owner", actionOrganizationUserGet, read, user.ID)
			}
			said := harness.ExpectToolError(s, actionOrganizationUserAdd, withParams(organization, map[string]any{"user_id": user.ID}), "already a member")
			assertMentions(e, "the add of a member by ID", said, "belongs to one organization")
		}
		restored := harness.Do[organizations.UserOutput](s, actionOrganizationUserUpdate, withParams(member, map[string]any{"access_level": "default"}))
		if restored.AccessLevel != "default" {
			e.T.Errorf("%s answered %+v, want the user back at default", actionOrganizationUserUpdate, restored)
		}

		said := harness.ExpectToolError(s, actionOrganizationUserAdd, withParams(organization, map[string]any{"username": user.Username}), "already a member")
		assertMentions(e, "the add of a member", said, "belongs to one organization")
		said = harness.ExpectToolError(s, actionOrganizationUserRemove, member, "home organization")
		assertMentions(e, "the removal from the home organization", said, "home organization")

		said = harness.Refused(s, actionOrganizationCreate, map[string]any{"name": e.Name("org"), "path": e.Name("org")}, harness.FailureForbidden)
		assertMentions(e, "the create off GitLab.com", said, "only on GitLab.com")
		said = harness.Refused(s, actionOrganizationDelete, organization, harness.FailureForbidden)
		assertMentions(e, "the delete of the default organization", said, "cannot be deleted")

		said = harness.ExpectToolError(s, actionOrganizationRestore, organization, "not soft-deleted")
		assertMentions(e, "the restore of a live organization", said, "soft-deleted with group.organization_delete")
		said = harness.ExpectToolError(s, actionOrganizationTransferUsers, withParams(organization, map[string]any{"user_ids": []int64{user.ID}}), "already in the target organization")
		assertMentions(e, "the transfer into the user's own organization", said, "at most 50")
	})
}
