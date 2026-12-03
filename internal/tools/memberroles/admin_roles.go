// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package memberroles

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// adminRolesPath is the route of the instance's admin roles
// (ee/lib/api/admin_member_roles.rb): GET lists them and POST creates one.
// client-go has no method for any of the three admin role routes, so each
// handler here builds its request through NewRequest with the caller's
// context.
const adminRolesPath = "admin_member_roles"

// adminRolePathFormat is the route that deletes one admin role by its ID.
const adminRolePathFormat = "admin_member_roles/%d"

// The operation names each admin role handler wraps its errors with.
const (
	opListAdminRoles  = "list admin roles"
	opCreateAdminRole = "create admin role"
	opDeleteAdminRole = "delete admin role"
)

// adminRoleAccessHint is what a permission refusal of any admin role route
// means: GitLab enables admin_member_role only for an administrator of an
// instance whose license carries custom roles.
const adminRoleAccessHint = "admin roles require an administrator token on a self-managed or Dedicated instance with an Ultimate license, GitLab.com serves none"

// ListAdminInput holds the parameters of the admin role listing, which takes
// none: the route lists every admin role of the instance.
type ListAdminInput struct{}

// AdminPermissions are the permissions an admin role grants in the Admin
// area, the six MemberRole.all_customizable_admin_permissions the create
// route declares at v19.5.0-ee, each a Boolean with default false. Each is a
// pointer so a permission the caller leaves out is not sent, and GitLab
// applies its default.
type AdminPermissions struct {
	ReadAdminCICD         *bool `json:"read_admin_cicd,omitempty"         jsonschema:"Read CI/CD details for runners and jobs in the Admin area"`
	ReadAdminGroups       *bool `json:"read_admin_groups,omitempty"       jsonschema:"Read group details in the Admin area"`
	ReadAdminMonitoring   *bool `json:"read_admin_monitoring,omitempty"   jsonschema:"Read system information such as background migrations, health checks and Gitaly in the Admin area"`
	ReadAdminProjects     *bool `json:"read_admin_projects,omitempty"     jsonschema:"Read project details in the Admin area"`
	ReadAdminSubscription *bool `json:"read_admin_subscription,omitempty" jsonschema:"Read subscription details in the Admin area"`
	ReadAdminUsers        *bool `json:"read_admin_users,omitempty"        jsonschema:"Read the user list and user details in the Admin area"`
}

// CreateAdminInput holds the parameters of an admin role's create, every
// param POST /admin_member_roles declares. An admin role has no base access
// level: GitLab tells it from a member role by the base level it lacks and
// the admin permissions it grants, and refuses one that grants none.
type CreateAdminInput struct {
	Name        string `json:"name,omitempty"        jsonschema:"Name of the admin role. GitLab names a role created without one Admin role - custom"`
	Description string `json:"description,omitempty" jsonschema:"Description of the admin role"`
	AdminPermissions
}

// DeleteAdminInput holds the parameters of an admin role's delete.
type DeleteAdminInput struct {
	MemberRoleID int64 `json:"member_role_id" jsonschema:"ID of the admin role to delete,required"`
}

// AdminOutput is one admin role. It is the member role GitLab answers with,
// API::Entities::MemberRole, under a type of its own so its Markdown speaks of
// an admin role and suggests the admin actions. GitLab sends no base access
// level for an admin role, so base_access_level reads 0.
type AdminOutput struct {
	Output
}

// AdminListOutput holds the instance's admin roles.
type AdminListOutput struct {
	toolutil.HintableOutput
	Roles []Output `json:"roles"`
}

// createAdminRoleRequest is the body of the create, which NewRequest encodes
// as JSON for a POST. It is [CreateAdminInput] without the schema
// descriptions, so the input converts to it field for field. A field the
// caller left empty is not sent, so GitLab names the role and applies each
// permission's default itself.
type createAdminRoleRequest struct {
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	AdminPermissions
}

// ListAdmin lists the instance's admin roles (GET /admin_member_roles). The
// answer is the member role entity, which client-go's MemberRole decodes, and
// the permissions it does not model are read from the captured response
// beside it (ADR-0021).
func ListAdmin(ctx context.Context, client *gitlabclient.Client, _ ListAdminInput) (AdminListOutput, error) {
	if err := ctx.Err(); err != nil {
		return AdminListOutput{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(http.MethodGet, adminRolesPath, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return AdminListOutput{}, toolutil.WrapErr(opListAdminRoles, err)
	}
	var roles []*gl.MemberRole
	if _, err = client.GL().Do(req, &roles); err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return AdminListOutput{}, toolutil.WrapErrWithHint(opListAdminRoles, err, adminRoleAccessHint)
		}
		return AdminListOutput{}, toolutil.WrapErr(opListAdminRoles, err)
	}
	out, err := capturedRoleList(opListAdminRoles, roles, captured)
	return AdminListOutput{Roles: out.Roles}, err
}

// CreateAdmin creates an admin role on the instance (POST
// /admin_member_roles) and answers the role GitLab saved.
func CreateAdmin(ctx context.Context, client *gitlabclient.Client, in CreateAdminInput) (AdminOutput, error) {
	if err := ctx.Err(); err != nil {
		return AdminOutput{}, err
	}
	body := createAdminRoleRequest(in)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	req, err := client.GL().NewRequest(http.MethodPost, adminRolesPath, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return AdminOutput{}, toolutil.WrapErrWithMessage(opCreateAdminRole, err)
	}
	var role gl.MemberRole
	if _, err = client.GL().Do(req, &role); err != nil {
		switch {
		case toolutil.IsPermissionRefusal(err):
			return AdminOutput{}, toolutil.WrapErrWithHint(opCreateAdminRole, err, adminRoleAccessHint)
		case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
			return AdminOutput{}, toolutil.WrapErrWithHint(opCreateAdminRole, err,
				"an admin role must grant at least one of read_admin_cicd, read_admin_groups, read_admin_monitoring, read_admin_projects, read_admin_subscription and read_admin_users, and its name must be unique on the instance")
		}
		return AdminOutput{}, toolutil.WrapErrWithMessage(opCreateAdminRole, err)
	}
	out, err := capturedRoleOne(opCreateAdminRole, &role, captured)
	return AdminOutput{Output: out}, err
}

// DeleteAdmin deletes an admin role (DELETE /admin_member_roles/:member_role_id).
func DeleteAdmin(ctx context.Context, client *gitlabclient.Client, in DeleteAdminInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if in.MemberRoleID == 0 {
		return toolutil.ErrFieldRequired("member_role_id")
	}
	req, err := client.GL().NewRequest(http.MethodDelete, fmt.Sprintf(adminRolePathFormat, in.MemberRoleID), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErrWithMessage(opDeleteAdminRole, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		switch {
		case toolutil.IsPermissionRefusal(err):
			return toolutil.WrapErrWithHint(opDeleteAdminRole, err, adminRoleAccessHint)
		case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
			return toolutil.WrapErrWithHint(opDeleteAdminRole, err,
				"GitLab keeps a role a security policy links to, remove the role from the policy first")
		}
		return toolutil.WrapErrWithStatusHint(opDeleteAdminRole, err, http.StatusNotFound,
			"verify member_role_id with member_role.list_admin")
	}
	return nil
}
