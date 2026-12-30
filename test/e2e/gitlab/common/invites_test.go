// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// invites_test.go covers invitations by email to a project and to a group:
// each is sent to an address nobody holds, on a domain that delivers
// nowhere, and then found pending in the listing, and a pending invitation is
// updated and deleted. An invitation to an unregistered address is a
// membership waiting for a sign-up, and it goes away with the project or
// group the fixture library deletes.

package common

import (
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/invites"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// inviteStatusSuccess is the status GitLab answers a sent invitation with.
const inviteStatusSuccess = "success"

// inviteFixture is what the invitations are sent for: a project and a
// group of the test's own.
type inviteFixture struct {
	project fixture.Project
	group   fixture.Group
}

// TestInvites_ProjectAndGroup_InviteByEmailAndListPending invites one fresh
// address per surface to the project and one to the group, as developers,
// and finds each in the pending listing of its scope.
//
// Replaces: TestMeta_Invitations, TestIndividual_GroupInvitations
func TestInvites_ProjectAndGroup_InviteByEmailAndListPending(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) inviteFixture {
		return inviteFixture{
			project: fixture.NewProject(e, fixture.WithNamePrefix("invite")),
			group:   fixture.NewGroup(e, fixture.WithGroupNamePrefix("invite")),
		}
	}, func(e *harness.Env, surface harness.Surface, f inviteFixture) {
		s := e.On(surface)

		projectEmail := uniqueAddress("pinv")
		// Named in the log because GitLab validates an invitation's address
		// and refuses it without echoing it, so a refusal here says nothing
		// about which address was refused unless the test says so itself.
		e.T.Logf("inviting %s to project %d and a second address to group %d", projectEmail, f.project.ID, f.group.ID)
		sent := harness.Do[invites.InviteResultOutput](s, actionAccessInviteProject, map[string]any{
			"project_id": f.project.IDParam(), "email": projectEmail, "access_level": int(gl.DeveloperPermissions),
		})
		if sent.Status != inviteStatusSuccess {
			e.T.Errorf("invite_project answered status %q with message %v, want %q", sent.Status, sent.Message, inviteStatusSuccess)
		}
		pending := harness.Do[invites.ListPendingInvitationsOutput](s, actionAccessInviteListProject, map[string]any{"project_id": f.project.IDParam()})
		if !invitesAddress(pending.Invitations, projectEmail) {
			e.T.Errorf("the pending invitations of project %d do not hold %s: %+v", f.project.ID, projectEmail, pending.Invitations)
		}

		groupEmail := uniqueAddress("ginv")
		sentGroup := harness.Do[invites.InviteResultOutput](s, actionAccessInviteGroup, map[string]any{
			"group_id": f.group.IDParam(), "email": groupEmail, "access_level": int(gl.DeveloperPermissions),
		})
		if sentGroup.Status != inviteStatusSuccess {
			e.T.Errorf("invite_group answered status %q with message %v, want %q", sentGroup.Status, sentGroup.Message, inviteStatusSuccess)
		}
		pendingGroup := harness.Do[invites.ListPendingInvitationsOutput](s, actionAccessInviteListGroup, map[string]any{"group_id": f.group.IDParam()})
		if !invitesAddress(pendingGroup.Invitations, groupEmail) {
			e.T.Errorf("the pending invitations of group %d do not hold %s: %+v", f.group.ID, groupEmail, pendingGroup.Invitations)
		}
	})
}

// invitedLevelAfterUpdate is the level a pending invitation is raised to,
// and invitedExpiryAfterUpdate the expiry it is given, by the update
// scenario below.
const (
	invitedLevelAfterUpdate  = int(gl.MaintainerPermissions)
	invitedExpiryAfterUpdate = "2099-12-31"
)

// TestInvites_PendingInvitation_UpdateThenDelete invites one fresh address
// per surface to the project and one to the group as developers, raises each
// pending invitation to maintainer with an expiry, finds the change in the
// pending listing, deletes it, and checks the listing no longer holds it.
func TestInvites_PendingInvitation_UpdateThenDelete(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) inviteFixture {
		return inviteFixture{
			project: fixture.NewProject(e, fixture.WithNamePrefix("invupd")),
			group:   fixture.NewGroup(e, fixture.WithGroupNamePrefix("invupd")),
		}
	}, func(e *harness.Env, surface harness.Surface, f inviteFixture) {
		s := e.On(surface)
		updateThenDeleteInvitation(e, s, invitationScope{
			name: "project", param: "project_id", id: f.project.IDParam(),
			invite: actionAccessInviteProject, list: actionAccessInviteListProject,
			update: actionAccessInviteUpdateProject, remove: actionAccessInviteDeleteProject,
		})
		updateThenDeleteInvitation(e, s, invitationScope{
			name: "group", param: "group_id", id: f.group.IDParam(),
			invite: actionAccessInviteGroup, list: actionAccessInviteListGroup,
			update: actionAccessInviteUpdateGroup, remove: actionAccessInviteDeleteGroup,
		})
	})
}

// invitationScope names the scope an invitation is sent in and the four
// actions that send, list, update and delete it there.
type invitationScope struct {
	name   string
	param  string
	id     any
	invite harness.ActionID
	list   harness.ActionID
	update harness.ActionID
	remove harness.ActionID
}

// updateThenDeleteInvitation invites a fresh address in scope as a
// developer, raises the pending invitation to maintainer with an expiry,
// finds the change in the pending listing, deletes it and checks the listing
// no longer holds it.
func updateThenDeleteInvitation(e *harness.Env, s *harness.Session, scope invitationScope) {
	e.T.Helper()
	email := uniqueAddress("uinv")
	e.T.Logf("inviting %s to the %s, then updating and deleting the invitation", email, scope.name)
	sent := harness.Do[invites.InviteResultOutput](s, scope.invite, map[string]any{
		scope.param: scope.id, "email": email, "access_level": int(gl.DeveloperPermissions),
	})
	if sent.Status != inviteStatusSuccess {
		e.T.Fatalf("the %s invitation answered status %q with message %v, want %q", scope.name, sent.Status, sent.Message, inviteStatusSuccess)
	}

	updated := harness.Do[invites.InvitationOutput](s, scope.update, map[string]any{
		scope.param: scope.id, "email": email, "access_level": invitedLevelAfterUpdate, "expires_at": invitedExpiryAfterUpdate,
	})
	if updated.InviteEmail != email || updated.AccessLevel != invitedLevelAfterUpdate || !strings.HasPrefix(updated.ExpiresAt, invitedExpiryAfterUpdate) {
		e.T.Errorf("the %s invitation update answered %+v, want %s at level %d expiring %s", scope.name, updated.PendingInviteOutput, email, invitedLevelAfterUpdate, invitedExpiryAfterUpdate)
	}
	pending := harness.Do[invites.ListPendingInvitationsOutput](s, scope.list, map[string]any{scope.param: scope.id, "query": email})
	if listed, ok := pendingInvitation(pending.Invitations, email); !ok || listed.AccessLevel != invitedLevelAfterUpdate {
		e.T.Errorf("the %s pending invitations hold %+v for %s, want it at level %d", scope.name, listed, email, invitedLevelAfterUpdate)
	}
	// GitLab compares query with the whole address, so a part of it finds
	// nothing, which is what the parameter's description says.
	part, _, _ := strings.Cut(email, "@")
	partial := harness.Do[invites.ListPendingInvitationsOutput](s, scope.list, map[string]any{scope.param: scope.id, "query": part})
	if len(partial.Invitations) != 0 {
		e.T.Errorf("the %s pending invitations found by %q are %+v, want none: the query takes a whole address", scope.name, part, partial.Invitations)
	}

	harness.DoVoid(s, scope.remove, map[string]any{scope.param: scope.id, "email": email})
	after := harness.Do[invites.ListPendingInvitationsOutput](s, scope.list, map[string]any{scope.param: scope.id})
	if invitesAddress(after.Invitations, email) {
		e.T.Errorf("the %s pending invitations still hold %s after its delete", scope.name, email)
	}
}

// invitesAddress reports whether a pending listing holds an invitation to
// the given address.
func invitesAddress(listed []invites.PendingInviteOutput, email string) bool {
	_, ok := pendingInvitation(listed, email)
	return ok
}

// pendingInvitation returns the invitation a pending listing holds for the
// given address.
func pendingInvitation(listed []invites.PendingInviteOutput, email string) (invites.PendingInviteOutput, bool) {
	for _, invitation := range listed {
		if invitation.InviteEmail == email {
			return invitation, true
		}
	}
	return invites.PendingInviteOutput{}, false
}
