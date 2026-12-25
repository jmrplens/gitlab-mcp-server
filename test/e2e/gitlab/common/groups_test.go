// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// groups_test.go covers a group's own lifecycle through the server, and the
// one membership write the old suite drove: create a group, read it, rename
// it, delete it and check the read is then refused; and add a user to one
// as a Developer. The old suite made these calls before nearly every
// Enterprise scenario, to build the group that scenario stood on, and never
// as a scenario of their own.

package common

import (
	"context"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupmembers"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groups"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestGroup_Lifecycle_CreateGetUpdateDelete creates a private group on
// every surface, reads it back, renames it, deletes it and checks the read
// is then refused. The fixture library's deletion is registered behind the
// server's, for a delete that only marked the group.
//
// Replaces: TestEE_MetaGroupEnterpriseOperations, TestMeta_Epics, TestIndividual_GroupCreateUltimateFields
func TestGroup_Lifecycle_CreateGetUpdateDelete(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		name := e.Name("grp")

		created := harness.Do[groups.DetailOutput](s, actionGroupCreate, map[string]any{"name": name, "path": name, "visibility": "private"})
		if created.ID == 0 || created.Path != name || created.Visibility != "private" {
			e.T.Fatalf("group create answered %+v, want a private group at %q with an ID", created, name)
		}
		e.Defer("group "+created.FullPath, func(ctx context.Context) error {
			return fixture.DeleteGroup(ctx, e.Client(), created.ID, created.FullPath)
		})
		group := fixture.Group{ID: created.ID, Path: created.FullPath, Name: created.Name}
		params := map[string]any{"group_id": group.IDParam()}

		got := harness.Do[groups.DetailOutput](s, actionGroupGet, params)
		if got.ID != created.ID || got.FullPath != created.FullPath {
			e.T.Errorf("group get answered %d at %q, want %d at %q", got.ID, got.FullPath, created.ID, created.FullPath)
		}
		// GitLab 19.7 says whether a group is on its way out beside the date.
		if sent := got.DeletionScheduled != nil; sent != e.GitLabAtLeast(19, 7) || (sent && *got.DeletionScheduled) {
			e.T.Errorf("group get answered marked_for_deletion %v, want it false from GitLab 19.7 and absent before", got.DeletionScheduled)
		}

		updated := harness.Do[groups.DetailOutput](s, actionGroupUpdate, withParams(params, map[string]any{"name": "Renamed " + name, "description": "renamed by the e2e suite"}))
		if updated.ID != created.ID || updated.Name != "Renamed "+name || updated.Description != "renamed by the e2e suite" {
			e.T.Errorf("group update answered %+v, want group %d renamed with the new description", updated, created.ID)
		}

		// Two settings the server sends ahead of client-go, off by default
		// for the first and on for the second, read back to tell a stored
		// value from an echoed one.
		updated = harness.Do[groups.DetailOutput](s, actionGroupUpdate, withParams(params, map[string]any{
			"resource_access_token_notify_inherited": true, "show_diff_preview_in_email": false,
		}))
		if updated.Name != "Renamed "+name {
			e.T.Errorf("group update of two settings answered the name %q, want %q kept", updated.Name, "Renamed "+name)
		}
		if set := harness.Do[groups.DetailOutput](s, actionGroupGet, params); set.ResourceAccessTokenNotifyInherited == nil || !*set.ResourceAccessTokenNotifyInherited || set.ShowDiffPreviewInEmail {
			e.T.Errorf("group get answered resource_access_token_notify_inherited %v and show_diff_preview_in_email %t after the update, want true and false",
				set.ResourceAccessTokenNotifyInherited, set.ShowDiffPreviewInEmail)
		}

		harness.DoVoid(s, actionGroupDelete, params)
		// A delete on an instance with delayed deletion marks the group and
		// renames its path, so the read by id is what tells the two apart:
		// gone, or marked and still readable under the new path.
		if remaining, err := harness.Try[groups.DetailOutput](s, actionGroupGet, params); err == nil {
			if remaining.MarkedForDeletion == "" {
				e.T.Errorf("the group still reads as %+v after its delete, and is not marked for deletion", remaining)
			}
			e.T.Logf("the delete marked the group for deletion on %s", remaining.MarkedForDeletion)
		}
	})
}

// TestGroup_CreateWithAvatar_UpdateRemovesIt creates a private group on every
// surface with a generated PNG as its avatar, which the create sends as a
// multipart upload, and removes the avatar again with the update's
// remove_avatar, which sends it blank.
func TestGroup_CreateWithAvatar_UpdateRemovesIt(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		name := e.Name("grpavatar")

		created := harness.Do[groups.DetailOutput](s, actionGroupCreate, map[string]any{
			"name": name, "path": name, "visibility": "private",
			"avatar": map[string]any{"filename": "avatar.png", "content_base64": fixture.PNGBase64(e)},
		})
		if created.ID == 0 || created.Path != name {
			e.T.Fatalf("group create answered %+v, want a group at %q with an ID", created, name)
		}
		e.Defer("group "+created.FullPath, func(ctx context.Context) error {
			return fixture.DeleteGroup(ctx, e.Client(), created.ID, created.FullPath)
		})
		if !strings.Contains(created.AvatarURL, "avatar.png") {
			e.T.Errorf("group create answered the avatar URL %q, want the uploaded avatar.png", created.AvatarURL)
		}

		updated := harness.Do[groups.DetailOutput](s, actionGroupUpdate, map[string]any{
			"group_id": fixture.Group{ID: created.ID}.IDParam(), "remove_avatar": true,
		})
		if updated.ID != created.ID || updated.AvatarURL != "" {
			e.T.Errorf("group update with remove_avatar answered %+v, want group %d with no avatar URL", updated, created.ID)
		}
	})
}

// TestGroupMembers_AddDeveloper_AnswersTheMembership adds a disposable user
// to a fresh group on every surface as a Developer and reads the access
// level off the answer.
//
// Replaces: TestMeta_GroupBillableMembers
func TestGroupMembers_AddDeveloper_AnswersTheMembership(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("members"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		user := fixture.NewUser(e, "member")

		added := harness.Do[groupmembers.Output](s, actionGroupMemberAdd, map[string]any{
			"group_id": group.IDParam(), "user_id": user.ID, "access_level": int64(gl.DeveloperPermissions),
		})
		if added.ID != user.ID || added.AccessLevel != int(gl.DeveloperPermissions) {
			e.T.Errorf("group_member_add answered user %d at level %d, want %d as a Developer", added.ID, added.AccessLevel, user.ID)
		}
	})
}
