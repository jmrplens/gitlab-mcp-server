// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// memberroles_test.go covers custom member roles at the two levels GitLab
// offers them: the instance level, which a self-managed Ultimate instance
// serves, and the group level, which it refuses as deprecated and points at
// the instance level instead. The group half is therefore a refusal on the
// runtime this package targets, and it is asserted as one. The instance's
// admin roles, custom roles that grant parts of the Admin area, are covered
// beside them.

package ee

import (
	"context"
	"net/http"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/memberroles"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The access level a custom role is based on: Guest, the lowest GitLab
// accepts for one.
const memberRoleBaseAccessLevel = int64(10)

// memberRoleIDs lists the IDs of a role listing.
func memberRoleIDs(roles []memberroles.Output) []int64 {
	ids := make([]int64, 0, len(roles))
	for _, role := range roles {
		ids = append(ids, role.ID)
	}
	return ids
}

// TestMemberRoles_InstanceLevel_CreatesListsAndDeletes creates an instance
// custom role on every surface, finds it in the listing, and deletes it.
//
// Replaces: TestMeta_MemberRoles
func TestMemberRoles_InstanceLevel_CreatesListsAndDeletes(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin, harness.Tier(edition.Ultimate)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)

		before := harness.Do[memberroles.ListOutput](s, actionMemberRoleListInstance, nil)
		e.T.Logf("%d instance member role(s) before the create", len(before.Roles))

		created := harness.Do[memberroles.Output](s, actionMemberRoleCreateInstance, map[string]any{
			"name": e.Name("role"), "base_access_level": memberRoleBaseAccessLevel,
			"description": "e2e instance custom role", "read_code": true, "read_package_protection_rule": true,
			"admin_integrations": true,
		})
		if created.ID == 0 {
			e.T.Fatalf("create_instance answered %+v, want a role with an ID", created)
		}
		if created.AdminIntegrations == nil || !*created.AdminIntegrations {
			e.T.Errorf("create_instance answered admin_integrations %v, want the permission the role was given", created.AdminIntegrations)
		}
		if e.GitLabAtLeast(19, 7) && (created.ReadPackageProtectionRule == nil || !*created.ReadPackageProtectionRule) {
			e.T.Errorf("create_instance answered read_package_protection_rule %v, want the permission the role was given", created.ReadPackageProtectionRule)
		}
		e.Defer("instance member role", func(ctx context.Context) error {
			_, err := e.Client().GL().MemberRolesService.DeleteInstanceMemberRole(created.ID, gl.WithContext(ctx))
			if err != nil && !fixture.IsStatus(err, http.StatusNotFound) {
				return err
			}
			return nil
		})

		after := harness.Do[memberroles.ListOutput](s, actionMemberRoleListInstance, nil)
		if !containsID(memberRoleIDs(after.Roles), created.ID) {
			e.T.Errorf("the instance listing does not hold the created role %d: %v", created.ID, memberRoleIDs(after.Roles))
		}

		harness.DoVoid(s, actionMemberRoleDeleteInstance, map[string]any{"member_role_id": created.ID})
		gone := harness.Do[memberroles.ListOutput](s, actionMemberRoleListInstance, nil)
		if containsID(memberRoleIDs(gone.Roles), created.ID) {
			e.T.Errorf("the instance listing still holds role %d after its delete", created.ID)
		}
	})
}

// TestMemberRoles_AdminRoles_CreatesListsAndDeletes creates an admin role on
// every surface, finds it in the admin listing with the Admin area permission
// it was given, deletes it, and checks that GitLab refuses an admin role that
// grants no admin permission, with the hint naming the permissions to set.
func TestMemberRoles_AdminRoles_CreatesListsAndDeletes(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin, harness.Tier(edition.Ultimate)))
	if e.Client().IsGitLabDotCom() {
		e.Skipf("admin roles are an instance's, and GitLab.com serves none")
	}

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)

		created := harness.Do[memberroles.AdminOutput](s, actionMemberRoleCreateAdmin, map[string]any{
			"name": e.Name("admin-role"), "description": "e2e admin role", "read_admin_users": true,
		})
		if created.ID == 0 {
			e.T.Fatalf("create_admin answered %+v, want a role with an ID", created)
		}
		// client-go has no method for the admin role routes. The instance
		// route deletes a role of any kind by its ID, so the cleanup goes
		// there.
		e.Defer("admin role", func(ctx context.Context) error {
			_, err := e.Client().GL().MemberRolesService.DeleteInstanceMemberRole(created.ID, gl.WithContext(ctx))
			if err != nil && !fixture.IsStatus(err, http.StatusNotFound) {
				return err
			}
			return nil
		})
		if created.ReadAdminUsers == nil || !*created.ReadAdminUsers {
			e.T.Errorf("create_admin answered read_admin_users = %v, want true", created.ReadAdminUsers)
		}

		listed := harness.Do[memberroles.AdminListOutput](s, actionMemberRoleListAdmin, nil)
		if !containsID(memberRoleIDs(listed.Roles), created.ID) {
			e.T.Errorf("the admin listing does not hold the created role %d: %v", created.ID, memberRoleIDs(listed.Roles))
		}

		harness.DoVoid(s, actionMemberRoleDeleteAdmin, map[string]any{"member_role_id": created.ID})
		gone := harness.Do[memberroles.AdminListOutput](s, actionMemberRoleListAdmin, nil)
		if containsID(memberRoleIDs(gone.Roles), created.ID) {
			e.T.Errorf("the admin listing still holds role %d after its delete", created.ID)
		}

		refused := harness.ExpectToolError(s, actionMemberRoleCreateAdmin, map[string]any{"name": e.Name("empty-admin-role")}, "read_admin")
		assertMentions(e, "the admin role create that grants nothing", refused, "at least one of read_admin_cicd")
	})
}

// TestMemberRoles_InstanceLevel_OwnerBase_IsRefused probes the level the
// schema used to offer and GitLab refuses (issue 1280): the create route
// declares Guest to Owner, and MemberRole validates the base level against
// options_for_custom_roles, which has no Owner, so an Owner-based role is
// answered 400 and nothing is created. The catalog's enum for the level no
// longer lists 50, and no served schema carries an integer enum (issue
// 1508), so the handler's guard refuses the call on every surface before
// anything is sent, naming the parameter and the levels it takes.
func TestMemberRoles_InstanceLevel_OwnerBase_IsRefused(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin, harness.Tier(edition.Ultimate)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		params := map[string]any{"name": e.Name("owner-role"), "base_access_level": int(gl.OwnerPermissions), "read_code": true}
		refused := harness.ExpectToolError(s, actionMemberRoleCreateInstance, params, "base_access_level is 50, which is not one of the values it takes")
		assertMentions(e, "the Owner-based role create", refused, "40")
	})
}

// TestMemberRoles_GroupLevel_IsRefusedAsDeprecatedOnSelfManaged asks for
// the group-level roles of a fresh group on every surface and checks that
// all three group actions are refused with the hint naming the instance
// level, which is where a self-managed instance keeps custom roles.
//
// Replaces: TestMeta_MemberRoles
func TestMemberRoles_GroupLevel_IsRefusedAsDeprecatedOnSelfManaged(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin, harness.Tier(edition.Ultimate)))
	if e.Client().IsGitLabDotCom() {
		e.Skipf("group-level custom roles are served on GitLab.com, and this scenario asserts the self-managed refusal")
	}

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("roles"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		hint := []string{"deprecated", "self-managed", "instance-level"}

		refused := harness.ExpectToolError(s, actionMemberRoleListGroup, map[string]any{"group_id": group.IDParam()}, "deprecated")
		assertMentions(e, "the group role listing", refused, hint...)

		refused = harness.ExpectToolError(s, actionMemberRoleCreateGroup, map[string]any{
			"group_id": group.IDParam(), "name": e.Name("role"), "base_access_level": memberRoleBaseAccessLevel,
			"description": "e2e group custom role", "read_code": true,
		}, "deprecated")
		assertMentions(e, "the group role create", refused, hint...)

		refused = harness.ExpectToolError(s, actionMemberRoleDeleteGroup, map[string]any{"group_id": group.IDParam(), "member_role_id": int64(1)}, "deprecated")
		assertMentions(e, "the group role delete", refused, hint...)
	})
}
