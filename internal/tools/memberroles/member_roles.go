// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package memberroles

import (
	"context"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const groupMemberRoleSelfManagedHint = "group-level custom roles are deprecated on self-managed GitLab; use instance-level member roles with member_role.list_instance or member_role.create_instance, or retry group-level roles only on GitLab.com Ultimate where supported"

// The two group operations name themselves three times each: the deprecation
// hint, the status hint and the captured-response reader all take the operation
// name. The instance and delete operations name themselves twice and stay
// literals, so these are the two the reader benefits from and not a sweep.
const (
	opListGroupMemberRoles  = "list group member roles"
	opCreateGroupMemberRole = "create group member role"
)

// ListInstanceInput holds parameters for listing instance member roles.
type ListInstanceInput struct{}

// ListGroupInput holds parameters for listing group member roles.
type ListGroupInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
}

// CreateInstanceInput holds parameters for creating an instance member role.
// It mirrors [gl.CreateMemberRoleOptions] 1:1 by json/url tag (name,
// base_access_level, description, plus the permission flags via the embedded
// [Permissions]) and is the canonical typed pairing the shared options builder
// consumes, so the SDK Options literal is attributed here rather than to the
// permission-only [Permissions] fragment.
//
// base_access_level accepts 5, 10, 15, 20, 25, 30 and 40,
// [toolutil.CustomRoleBaseAccessLevels]: from 19.7 the route declares the set
// MemberRole validates against, options_for_custom_roles, which has Minimal
// access and no Owner (issue 1280). An earlier route declares
// Gitlab::Access.all_values, so it refuses Minimal access (5) before the model
// sees it, which the descriptions say.
type CreateInstanceInput struct {
	Name            string `json:"name,omitempty"    jsonschema:"Name of the custom role. GitLab names a role created without one"`
	BaseAccessLevel int    `json:"base_access_level" jsonschema:"Base access level (5=Minimal access, 10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer). Minimal access needs GitLab 19.7 or later. A custom role extends no other level,required"`
	Description     string `json:"description,omitempty" jsonschema:"Description of the custom role"`
	Permissions
	CustomAbilities
	UnmodeledPermissions
}

// CreateGroupInput holds parameters for creating a group member role.
type CreateGroupInput struct {
	GroupID         toolutil.StringOrInt `json:"group_id"          jsonschema:"Group ID or URL-encoded path,required"`
	Name            string               `json:"name,omitempty"    jsonschema:"Name of the custom role. GitLab names a role created without one"`
	BaseAccessLevel int                  `json:"base_access_level" jsonschema:"Base access level (5=Minimal access, 10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer). Minimal access needs GitLab 19.7 or later. A custom role extends no other level,required"`
	Description     string               `json:"description,omitempty" jsonschema:"Description of the custom role"`
	Permissions
	CustomAbilities
	UnmodeledPermissions
}

// DeleteInstanceInput holds parameters for deleting an instance member role.
type DeleteInstanceInput struct {
	MemberRoleID int64 `json:"member_role_id" jsonschema:"Member role ID to delete,required"`
}

// DeleteGroupInput holds parameters for deleting a group member role.
type DeleteGroupInput struct {
	GroupID      toolutil.StringOrInt `json:"group_id"       jsonschema:"Group ID or URL-encoded path,required"`
	MemberRoleID int64                `json:"member_role_id" jsonschema:"Member role ID to delete,required"`
}

// Permissions represents the optional permission flags for a custom member role.
type Permissions struct {
	AdminCICDVariables         *bool `json:"admin_cicd_variables,omitempty"          jsonschema:"Allow admin CI/CD variables"`
	AdminComplianceFramework   *bool `json:"admin_compliance_framework,omitempty"    jsonschema:"Allow admin compliance framework"`
	AdminGroupMembers          *bool `json:"admin_group_member,omitempty"            jsonschema:"Allow admin group members"`
	AdminMergeRequests         *bool `json:"admin_merge_request,omitempty"           jsonschema:"Allow admin merge requests"`
	AdminPushRules             *bool `json:"admin_push_rules,omitempty"              jsonschema:"Allow admin push rules"`
	AdminTerraformState        *bool `json:"admin_terraform_state,omitempty"         jsonschema:"Allow admin Terraform state"`
	AdminVulnerability         *bool `json:"admin_vulnerability,omitempty"           jsonschema:"Allow admin vulnerability"`
	AdminWebHook               *bool `json:"admin_web_hook,omitempty"                jsonschema:"Allow admin webhooks"`
	ArchiveProject             *bool `json:"archive_project,omitempty"               jsonschema:"Allow archive project"`
	ManageDeployTokens         *bool `json:"manage_deploy_tokens,omitempty"          jsonschema:"Allow manage deploy tokens"`
	ManageGroupAccessTokens    *bool `json:"manage_group_access_tokens,omitempty"    jsonschema:"Allow manage group access tokens"`
	ManageMergeRequestSettings *bool `json:"manage_merge_request_settings,omitempty" jsonschema:"Allow manage MR settings"`
	ManageProjectAccessTokens  *bool `json:"manage_project_access_tokens,omitempty"  jsonschema:"Allow manage project access tokens"`
	ManageSecurityPolicyLink   *bool `json:"manage_security_policy_link,omitempty"   jsonschema:"Allow manage security policy link"`
	ReadCode                   *bool `json:"read_code,omitempty"                     jsonschema:"Allow read code"`
	ReadRunners                *bool `json:"read_runners,omitempty"                  jsonschema:"Allow read runners"`
	ReadDependency             *bool `json:"read_dependency,omitempty"               jsonschema:"Allow read dependency"`
	ReadVulnerability          *bool `json:"read_vulnerability,omitempty"            jsonschema:"Allow read vulnerability"`
	RemoveGroup                *bool `json:"remove_group,omitempty"                  jsonschema:"Allow remove group"`
	RemoveProject              *bool `json:"remove_project,omitempty"                jsonschema:"Allow remove project"`
}

// CustomAbilities are the permissions a create accepts beside [Permissions],
// each a file of ee/config/custom_abilities, whose milestone and requirements
// the descriptions state. They are apart from [Permissions] because [Output]
// embeds that one beside [toolutil.MemberRoleExtra], which publishes these
// names already.
type CustomAbilities struct {
	AdminAICatalogItem          *bool `json:"admin_ai_catalog_item,omitempty"           jsonschema:"Allow creating, editing and deleting custom agents and flows in a project's AI catalog. GitLab 19.0 or later"`
	AdminAICatalogItemConsumer  *bool `json:"admin_ai_catalog_item_consumer,omitempty"  jsonschema:"Allow enabling, disabling and configuring AI catalog items for a project. GitLab 19.0 or later"`
	AdminIntegrations           *bool `json:"admin_integrations,omitempty"              jsonschema:"Allow managing the integrations with external applications of a group or project"`
	AdminProtectedBranch        *bool `json:"admin_protected_branch,omitempty"          jsonschema:"Allow managing the protected branches and branch rules of a project"`
	AdminProtectedEnvironments  *bool `json:"admin_protected_environments,omitempty"    jsonschema:"Allow managing the protected environments of a group or project"`
	AdminRunners                *bool `json:"admin_runners,omitempty"                   jsonschema:"Allow managing the runners of a group or project and their settings. Needs read_runners as well, unless the base access level includes it"`
	AdminSecurityAttributes     *bool `json:"admin_security_attributes,omitempty"       jsonschema:"Allow managing security categories and attributes. Needs read_security_attribute as well, unless the base access level includes it"`
	ApplySecurityScanProfiles   *bool `json:"apply_security_scan_profiles,omitempty"    jsonschema:"Allow applying security scan profiles. GitLab 18.9 or later"`
	ArchiveSubgroup             *bool `json:"archive_subgroup,omitempty"                jsonschema:"Allow archiving and unarchiving subgroups, but not a top-level group. GitLab 19.6 or later"`
	CreateSecurityScanProfiles  *bool `json:"create_security_scan_profiles,omitempty"   jsonschema:"Allow creating security scan profiles. GitLab 19.3 or later"`
	DeleteSecurityScanProfiles  *bool `json:"delete_security_scan_profiles,omitempty"   jsonschema:"Allow deleting security scan profiles. GitLab 19.3 or later"`
	DestroyPackage              *bool `json:"destroy_package,omitempty"                 jsonschema:"Allow deleting packages and package files from the package registry. GitLab 19.2 or later"`
	PullContainerImage          *bool `json:"pull_container_image,omitempty"            jsonschema:"Allow pulling images from the container registry. GitLab 19.6 or later"`
	PushContainerImage          *bool `json:"push_container_image,omitempty"            jsonschema:"Allow pushing images to a project's container registry. Needs pull_container_image as well, unless the base access level includes it. GitLab 19.6 or later"`
	ReadAgentArtifacts          *bool `json:"read_agent_artifacts,omitempty"            jsonschema:"Allow reading GitLab Duo Agent Platform artifacts, audit events and session metadata included. GitLab 19.2 or later"`
	ReadComplianceDashboard     *bool `json:"read_compliance_dashboard,omitempty"       jsonschema:"Allow reading the compliance center of a group or project, adherence and violations included"`
	ReadCRMContact              *bool `json:"read_crm_contact,omitempty"                jsonschema:"Allow reading a group's customer relations contacts"`
	ReadSecurityAttribute       *bool `json:"read_security_attribute,omitempty"         jsonschema:"Allow read-only access to security categories and attributes. GitLab 18.6 or later"`
	ReadSecurityScanProfiles    *bool `json:"read_security_scan_profiles,omitempty"     jsonschema:"Allow reading security scan profiles. GitLab 18.7 or later"`
	ReadVirtualRegistry         *bool `json:"read_virtual_registry,omitempty"           jsonschema:"Allow resolving packages through the virtual registries of a top-level group. GitLab 18.10 or later"`
	UpdateSecAIWorkflowSettings *bool `json:"update_sec_ai_workflow_settings,omitempty" jsonschema:"Allow updating a project's security AI workflow settings, such as SAST vulnerability resolution. Needs read_vulnerability as well, unless the base access level includes it. GitLab 19.1 or later"`
	UpdateSecurityScanProfiles  *bool `json:"update_security_scan_profiles,omitempty"   jsonschema:"Allow updating security scan profiles. GitLab 19.3 or later"`
}

// apply copies the permissions the caller gave onto the create options, which
// leave out the ones nobody gave.
func (p CustomAbilities) apply(opts *gl.CreateMemberRoleOptions) {
	opts.AdminAICatalogItem = p.AdminAICatalogItem
	opts.AdminAICatalogItemConsumer = p.AdminAICatalogItemConsumer
	opts.AdminIntegrations = p.AdminIntegrations
	opts.AdminProtectedBranch = p.AdminProtectedBranch
	opts.AdminProtectedEnvironments = p.AdminProtectedEnvironments
	opts.AdminRunners = p.AdminRunners
	opts.AdminSecurityAttributes = p.AdminSecurityAttributes
	opts.ApplySecurityScanProfiles = p.ApplySecurityScanProfiles
	opts.ArchiveSubgroup = p.ArchiveSubgroup
	opts.CreateSecurityScanProfiles = p.CreateSecurityScanProfiles
	opts.DeleteSecurityScanProfiles = p.DeleteSecurityScanProfiles
	opts.DestroyPackage = p.DestroyPackage
	opts.PullContainerImage = p.PullContainerImage
	opts.PushContainerImage = p.PushContainerImage
	opts.ReadAgentArtifacts = p.ReadAgentArtifacts
	opts.ReadComplianceDashboard = p.ReadComplianceDashboard
	opts.ReadCRMContact = p.ReadCRMContact
	opts.ReadSecurityAttribute = p.ReadSecurityAttribute
	opts.ReadSecurityScanProfiles = p.ReadSecurityScanProfiles
	opts.ReadVirtualRegistry = p.ReadVirtualRegistry
	opts.UpdateSecAIWorkflowSettings = p.UpdateSecAIWorkflowSettings
	opts.UpdateSecurityScanProfiles = p.UpdateSecurityScanProfiles
}

// UnmodeledPermissions are the permissions a create accepts and
// gl.CreateMemberRoleOptions does not carry, apart from [Permissions] for the
// reason [CustomAbilities] is.
//
// The three on vulnerabilities each require read_vulnerability
// (ee/config/custom_abilities), which GitLab refuses the role without unless
// the base access level already includes it.
type UnmodeledPermissions struct {
	DismissVulnerability                *bool `json:"dismiss_vulnerability,omitempty"                   jsonschema:"Allow dismissing vulnerabilities, with an optional comment and reason. Needs read_vulnerability as well, unless the base access level includes it. GitLab 19.7 or later"`
	UpdateVulnerabilitySeverity         *bool `json:"update_vulnerability_severity,omitempty"           jsonschema:"Allow changing the severity of vulnerabilities. Needs read_vulnerability as well, unless the base access level includes it. GitLab 19.7 or later"`
	UpdateVulnerabilityStatus           *bool `json:"update_vulnerability_status,omitempty"             jsonschema:"Allow confirming, resolving and reverting vulnerabilities to Needs triage, but not dismissing them, which is dismiss_vulnerability. Needs read_vulnerability as well, unless the base access level includes it. GitLab 19.7 or later"`
	ReadContainerRegistryProtectionRule *bool `json:"read_container_registry_protection_rule,omitempty" jsonschema:"Allow read-only access to a project's container registry protection rules, for repositories and for tags, immutable tag rules included. GitLab 19.7 or later"`
	ReadPackageProtectionRule           *bool `json:"read_package_protection_rule,omitempty"            jsonschema:"Allow read-only access to a project's package protection rules. GitLab 19.7 or later"`
}

// params returns the permissions the caller gave, keyed as the routes declare
// them.
func (p UnmodeledPermissions) params() toolutil.UnmodeledParams {
	return toolutil.UnmodeledParams{
		"dismiss_vulnerability":                   p.DismissVulnerability,
		"update_vulnerability_severity":           p.UpdateVulnerabilitySeverity,
		"update_vulnerability_status":             p.UpdateVulnerabilityStatus,
		"read_container_registry_protection_rule": p.ReadContainerRegistryProtectionRule,
		"read_package_protection_rule":            p.ReadPackageProtectionRule,
	}
}

// missingRequirement is how MemberRole words the refusal of a permission that
// needs another one the role does not have
// (ee/app/models/members/member_role.rb, validate_requirements).
const (
	missingRequirement     = "has to be enabled in order to enable"
	missingRequirementHint = "a permission of this role needs another one: set the one GitLab names first to true as well (for example, dismiss_vulnerability, update_vulnerability_severity and update_vulnerability_status need read_vulnerability, and push_container_image needs pull_container_image), or leave out the one that needs it"
)

// Output represents a member role.
//
// The block after [Permissions] is what ee/lib/api/entities/member_role.rb
// sends and client-go's MemberRole declares on no field, or on one that cannot
// tell a permission the instance never sent from a denied one, read from the
// captured response beside the SDK's decode (ADR-0021) and described on
// [toolutil.MemberRoleExtra], the one declaration of them that the member
// role a membership nests shares. The entity exposes every customizable
// permission with `default: false` and no condition, so all of them are on
// every response of every member role route, and each stays nil when the
// instance sent no key for it.
type Output struct {
	toolutil.HintableOutput
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description,omitempty"`
	GroupID         int64  `json:"group_id,omitempty"`
	BaseAccessLevel int    `json:"base_access_level"`
	Permissions
	toolutil.MemberRoleExtra
}

// ListOutput holds the list response of a group's roles.
type ListOutput struct {
	toolutil.HintableOutput
	Roles []Output `json:"roles"`
}

// InstanceListOutput holds the list response of the instance's roles. It is a
// type of its own so its Markdown can suggest the create its scope serves:
// instance-level roles exist only on self-managed, where a group-level create
// is refused as deprecated.
type InstanceListOutput struct {
	toolutil.HintableOutput
	Roles []Output `json:"roles"`
}

// toOutput converts a [gl.MemberRole] into the package's [Output]
// shape, wrapping every permission flag in a *bool so omitted flags
// round-trip cleanly through the MCP tool input schema, and takes beside it
// the permissions the capture read, which [roleExtra] describes.
//
// The flags are read through [toolutil.NewMemberRoleOutput], the one place
// that maps a gl.MemberRole's permissions, so the role a membership nests and
// the role these routes return cannot drift apart. The package keeps its own
// [Permissions] type because the create inputs share it.
func toOutput(r *gl.MemberRole, extra roleExtra) Output {
	role := toolutil.NewMemberRoleOutput(r, &extra)
	if role == nil {
		return Output{}
	}
	return Output{
		ID:                         role.ID,
		Name:                       role.Name,
		Description:                role.Description,
		GroupID:                    role.GroupID,
		BaseAccessLevel:            role.BaseAccessLevel,
		AdminCICDVariables:         role.AdminCICDVariables,
		AdminComplianceFramework:   role.AdminComplianceFramework,
		AdminGroupMembers:          role.AdminGroupMembers,
		AdminMergeRequests:         role.AdminMergeRequests,
		AdminPushRules:             role.AdminPushRules,
		AdminTerraformState:        role.AdminTerraformState,
		AdminVulnerability:         role.AdminVulnerability,
		AdminWebHook:               role.AdminWebHook,
		ArchiveProject:             role.ArchiveProject,
		ManageDeployTokens:         role.ManageDeployTokens,
		ManageGroupAccessTokens:    role.ManageGroupAccessTokens,
		ManageMergeRequestSettings: role.ManageMergeRequestSettings,
		ManageProjectAccessTokens:  role.ManageProjectAccessTokens,
		ManageSecurityPolicyLink:   role.ManageSecurityPolicyLink,
		ReadCode:                   role.ReadCode,
		ReadRunners:                role.ReadRunners,
		ReadDependency:             role.ReadDependency,
		ReadVulnerability:          role.ReadVulnerability,
		RemoveGroup:                role.RemoveGroup,
		RemoveProject:              role.RemoveProject,
		MemberRoleExtra:            role.MemberRoleExtra,
	}
}

// buildCreateOpts assembles a [gl.CreateMemberRoleOptions] from a
// [CreateInstanceInput], applying non-nil permission flags via
// [applyAdminPermissionOpts] and [applyManageReadRemovePermissionOpts]. Group
// creation routes through the same builder by projecting its name,
// base_access_level, description, and permissions onto a [CreateInstanceInput].
func buildCreateOpts(in CreateInstanceInput) *gl.CreateMemberRoleOptions {
	opts := &gl.CreateMemberRoleOptions{
		BaseAccessLevel: new(gl.AccessLevelValue(in.BaseAccessLevel)),
	}
	// GitLab declares the name optional and names a role created without
	// one itself, so an empty name is left out rather than sent as "".
	if in.Name != "" {
		opts.Name = new(in.Name)
	}
	if in.Description != "" {
		opts.Description = new(in.Description)
	}
	applyAdminPermissionOpts(opts, in.Permissions)
	applyManageReadRemovePermissionOpts(opts, in.Permissions)
	in.apply(opts)
	return opts
}

// applyAdminPermissionOpts copies the admin-style permission flags
// (CI/CD variables, compliance framework, members, MRs, push rules,
// Terraform, vulnerability, webhooks, archive) onto the create
// options when they are set in [Permissions].
func applyAdminPermissionOpts(opts *gl.CreateMemberRoleOptions, p Permissions) {
	if p.AdminCICDVariables != nil {
		opts.AdminCICDVariables = p.AdminCICDVariables
	}
	if p.AdminComplianceFramework != nil {
		opts.AdminComplianceFramework = p.AdminComplianceFramework
	}
	if p.AdminGroupMembers != nil {
		opts.AdminGroupMembers = p.AdminGroupMembers
	}
	if p.AdminMergeRequests != nil {
		opts.AdminMergeRequest = p.AdminMergeRequests
	}
	if p.AdminPushRules != nil {
		opts.AdminPushRules = p.AdminPushRules
	}
	if p.AdminTerraformState != nil {
		opts.AdminTerraformState = p.AdminTerraformState
	}
	if p.AdminVulnerability != nil {
		opts.AdminVulnerability = p.AdminVulnerability
	}
	if p.AdminWebHook != nil {
		opts.AdminWebHook = p.AdminWebHook
	}
	if p.ArchiveProject != nil {
		opts.ArchiveProject = p.ArchiveProject
	}
}

// applyManageReadRemovePermissionOpts copies the manage/read/remove
// permission flags (deploy tokens, group/project access tokens, MR
// settings, security policy link, code, runners, dependency,
// vulnerability, group, project) onto the create options when they
// are set in [Permissions].
func applyManageReadRemovePermissionOpts(opts *gl.CreateMemberRoleOptions, p Permissions) {
	if p.ManageDeployTokens != nil {
		opts.ManageDeployTokens = p.ManageDeployTokens
	}
	if p.ManageGroupAccessTokens != nil {
		opts.ManageGroupAccessTokens = p.ManageGroupAccessTokens
	}
	if p.ManageMergeRequestSettings != nil {
		opts.ManageMergeRequestSettings = p.ManageMergeRequestSettings
	}
	if p.ManageProjectAccessTokens != nil {
		opts.ManageProjectAccessTokens = p.ManageProjectAccessTokens
	}
	if p.ManageSecurityPolicyLink != nil {
		opts.ManageSecurityPolicyLink = p.ManageSecurityPolicyLink
	}
	if p.ReadCode != nil {
		opts.ReadCode = p.ReadCode
	}
	if p.ReadRunners != nil {
		opts.ReadRunners = p.ReadRunners
	}
	if p.ReadDependency != nil {
		opts.ReadDependency = p.ReadDependency
	}
	if p.ReadVulnerability != nil {
		opts.ReadVulnerability = p.ReadVulnerability
	}
	if p.RemoveGroup != nil {
		opts.RemoveGroup = p.RemoveGroup
	}
	if p.RemoveProject != nil {
		opts.RemoveProject = p.RemoveProject
	}
}

// ListInstance lists every custom member role defined at the GitLab
// instance level via the GitLab Member Roles API
// (GET /member_roles). Requires administrator access and is only
// available on self-managed Ultimate installations.
func ListInstance(ctx context.Context, client *gitlabclient.Client, _ ListInstanceInput) (InstanceListOutput, error) {
	if err := ctx.Err(); err != nil {
		return InstanceListOutput{}, err
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	roles, _, err := client.GL().MemberRolesService.ListInstanceMemberRoles(gl.WithContext(ctx))
	if err != nil {
		return InstanceListOutput{}, toolutil.WrapErrWithStatusHint("list instance member roles", err, http.StatusForbidden,
			"requires administrator access; self-managed Ultimate only. Instance-level custom roles are not available on GitLab.com")
	}
	out, err := capturedRoleList("list instance member roles", roles, captured)
	return InstanceListOutput{Roles: out.Roles}, err
}

// capturedRoleList assembles a role list with the permissions the capture read
// beside the SDK's decode, or reports the answer the reader cannot hold.
func capturedRoleList(op string, roles []*gl.MemberRole, captured *gitlabclient.ResponseCapture) (ListOutput, error) {
	extras, err := capturedRoles(captured, len(roles))
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(op, err)
	}
	out := ListOutput{Roles: make([]Output, 0, len(roles))}
	for i, r := range roles {
		out.Roles = append(out.Roles, toOutput(r, extras[i]))
	}
	return out, nil
}

// capturedRoleOne assembles one role the same way.
func capturedRoleOne(op string, role *gl.MemberRole, captured *gitlabclient.ResponseCapture) (Output, error) {
	extra, err := capturedRole(captured)
	if err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	return toOutput(role, extra), nil
}

// ListGroup lists every custom member role for a top-level group via
// the GitLab Member Roles API (GET /groups/:id/member_roles).
// Requires Owner role on the group and an Ultimate license.
func ListGroup(ctx context.Context, client *gitlabclient.Client, in ListGroupInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if in.GroupID.String() == "" {
		return ListOutput{}, toolutil.ErrFieldRequired("group_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	roles, _, err := client.GL().MemberRolesService.ListMemberRoles(in.GroupID.String(), gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return ListOutput{}, toolutil.WrapErrWithHint(opListGroupMemberRoles, err, groupMemberRoleSelfManagedHint)
		}
		return ListOutput{}, toolutil.WrapErrWithStatusHint(opListGroupMemberRoles, err, http.StatusForbidden,
			"requires Owner role on the group + Ultimate license; group-level custom roles are available on GitLab.com Ultimate; verify group_id with group.list")
	}
	return capturedRoleList(opListGroupMemberRoles, roles, captured)
}

// opCreateInstanceRole is the operation [CreateInstance] wraps its errors with.
const opCreateInstanceRole = "create instance member role"

// CreateInstance creates a new instance-level custom member role via
// the GitLab Member Roles API (POST /member_roles). Requires
// administrator access and self-managed Ultimate.
func CreateInstance(ctx context.Context, client *gitlabclient.Client, in CreateInstanceInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if in.BaseAccessLevel == 0 {
		return Output{}, toolutil.ErrFieldRequired("base_access_level")
	}
	opts := buildCreateOpts(in)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	role, _, err := client.GL().MemberRolesService.CreateInstanceMemberRole(opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(in.params()))
	if err != nil {
		if toolutil.ContainsAny(err, missingRequirement) {
			return Output{}, toolutil.WrapErrWithHint(opCreateInstanceRole, err, missingRequirementHint)
		}
		return Output{}, toolutil.WrapErrWithStatusHint(opCreateInstanceRole, err, http.StatusBadRequest,
			"requires admin + self-managed Ultimate; base_access_level must be one of "+toolutil.CustomRoleBaseAccessLevels.Choices()+"; name must be unique; permissions are a list of valid permission strings")
	}
	return capturedRoleOne(opCreateInstanceRole, role, captured)
}

// CreateGroup creates a new group-level custom member role via the
// GitLab Member Roles API (POST /groups/:id/member_roles). Requires
// Owner role on the group and an Ultimate license.
func CreateGroup(ctx context.Context, client *gitlabclient.Client, in CreateGroupInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if in.GroupID.String() == "" {
		return Output{}, toolutil.ErrFieldRequired("group_id")
	}
	if in.BaseAccessLevel == 0 {
		return Output{}, toolutil.ErrFieldRequired("base_access_level")
	}
	opts := buildCreateOpts(CreateInstanceInput{
		Name:            in.Name,
		BaseAccessLevel: in.BaseAccessLevel,
		Description:     in.Description,
		Permissions:     in.Permissions,
		CustomAbilities: in.CustomAbilities,
	})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	role, _, err := client.GL().MemberRolesService.CreateMemberRole(in.GroupID.String(), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(in.params()))
	if err != nil {
		if toolutil.ContainsAny(err, missingRequirement) {
			return Output{}, toolutil.WrapErrWithHint(opCreateGroupMemberRole, err, missingRequirementHint)
		}
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return Output{}, toolutil.WrapErrWithHint(opCreateGroupMemberRole, err, groupMemberRoleSelfManagedHint)
		}
		return Output{}, toolutil.WrapErrWithStatusHint(opCreateGroupMemberRole, err, http.StatusBadRequest,
			"requires Owner + Ultimate; base_access_level must be one of "+toolutil.CustomRoleBaseAccessLevels.Choices()+"; name unique within group; permissions must be valid; group_id must reference a top-level group")
	}
	return capturedRoleOne(opCreateGroupMemberRole, role, captured)
}

// DeleteInstance deletes an instance-level custom member role via the
// GitLab Member Roles API (DELETE /member_roles/:member_role_id).
// Requires administrator access and self-managed Ultimate.
func DeleteInstance(ctx context.Context, client *gitlabclient.Client, in DeleteInstanceInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if in.MemberRoleID == 0 {
		return toolutil.ErrFieldRequired("member_role_id")
	}
	_, err := client.GL().MemberRolesService.DeleteInstanceMemberRole(in.MemberRoleID, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("delete instance member role", err, http.StatusForbidden,
			"requires admin + self-managed Ultimate; verify member_role_id with member_role.list_instance; deletion is irreversible and may fail if role is still assigned")
	}
	return nil
}

// DeleteGroup deletes a group-level custom member role via the GitLab
// Member Roles API (DELETE /groups/:id/member_roles/:member_role_id).
// Requires Owner role on the group and an Ultimate license.
func DeleteGroup(ctx context.Context, client *gitlabclient.Client, in DeleteGroupInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if in.GroupID.String() == "" {
		return toolutil.ErrFieldRequired("group_id")
	}
	if in.MemberRoleID == 0 {
		return toolutil.ErrFieldRequired("member_role_id")
	}
	_, err := client.GL().MemberRolesService.DeleteMemberRole(in.GroupID.String(), in.MemberRoleID, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return toolutil.WrapErrWithHint("delete group member role", err, groupMemberRoleSelfManagedHint)
		}
		return toolutil.WrapErrWithStatusHint("delete group member role", err, http.StatusForbidden,
			"requires Owner + Ultimate; verify member_role_id with member_role.list_group; deletion is irreversible and may fail if role is still assigned")
	}
	return nil
}
