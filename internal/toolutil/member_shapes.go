// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// MemberUserOutput is the created_by object of a member or an access
// request, which GitLab renders with lib/api/entities/user_basic.rb.
// client-go decodes it into gl.MemberCreatedBy, which carries neither
// public_email nor locked, so [FillEmbeddedUsers] reads those two off the
// captured response.
type MemberUserOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	PublicEmail string `json:"public_email,omitempty"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Locked      bool   `json:"locked,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
}

// NewMemberUserOutput mirrors a gl.MemberCreatedBy into the shared output
// shape, returning nil when the SDK value is nil.
func NewMemberUserOutput(u *gl.MemberCreatedBy) *MemberUserOutput {
	if u == nil {
		return nil
	}
	return &MemberUserOutput{
		ID:        u.ID,
		Username:  u.Username,
		Name:      u.Name,
		State:     u.State,
		AvatarURL: u.AvatarURL,
		WebURL:    u.WebURL,
	}
}

// SAMLIdentityOutput mirrors gl.GroupMemberSAMLIdentity (the
// group_saml_identity object).
type SAMLIdentityOutput struct {
	ExternUID      string `json:"extern_uid"`
	Provider       string `json:"provider"`
	SAMLProviderID int64  `json:"saml_provider_id"`
}

// NewSAMLIdentityOutput mirrors a gl.GroupMemberSAMLIdentity into the shared
// output shape, returning nil when the SDK value is nil.
func NewSAMLIdentityOutput(s *gl.GroupMemberSAMLIdentity) *SAMLIdentityOutput {
	if s == nil {
		return nil
	}
	return &SAMLIdentityOutput{
		ExternUID:      s.ExternUID,
		Provider:       s.Provider,
		SAMLProviderID: s.SAMLProviderID,
	}
}

// SCIMIdentityOutput mirrors the group_scim_identity object,
// ee/lib/api/entities/scim_identity.rb, which client-go does not model: the
// SCIM identity a member holds in an SSO-enabled group, sent to the group's
// owners.
type SCIMIdentityOutput struct {
	ExternUID string `json:"extern_uid"`
	GroupID   int64  `json:"group_id"`
	Active    bool   `json:"active"`
}

// MemberExtra is what lib/api/entities/member.rb sends on a member that
// client-go's GroupMember and ProjectMember do not carry, read from the
// captured response beside the SDK's own decode (ADR-0021). locked is on
// every member and membership_state on every member of an Enterprise
// instance; the rest are sent when their condition holds, so each is a
// pointer that stays nil otherwise. public_email and group_saml_identity are
// on GroupMember, and only a project member reads them from here.
type MemberExtra struct {
	Locked            bool                `json:"locked"`
	PublicEmail       string              `json:"public_email"`
	MembershipState   string              `json:"membership_state"`
	TwoFactorEnabled  *bool               `json:"two_factor_enabled"`
	GroupSAMLIdentity *SAMLIdentityOutput `json:"group_saml_identity"`
	GroupSCIMIdentity *SCIMIdentityOutput `json:"group_scim_identity"`
	Override          *bool               `json:"override"`
	// AvatarPath is the avatar as a path on the instance rather than a full
	// URL, and CustomAttributes the attributes an administrator who asked for
	// them receives. Both come from the user object merged into the member.
	AvatarPath       string                  `json:"avatar_path"`
	CustomAttributes []CustomAttributeOutput `json:"custom_attributes"`
	// MemberRole is the half of the member's custom role read from the
	// capture, nil when the member holds none. The other half is what the SDK
	// decoded into the member's own MemberRole.
	MemberRole *MemberRoleExtra `json:"member_role"`
}

// MemberRoleExtra is what ee/lib/api/entities/member_role.rb sends on a member
// role that client-go's MemberRole does not carry, or carries as a bool that
// cannot tell a permission the instance never sent from a denied one, read
// from the captured response beside the SDK's own decode (ADR-0021). It is one
// declaration for every place a role arrives: the member role routes, which
// answer with the role itself, and the member, access request and group member
// routes, which nest it under member_role.
//
// These are not a subset anybody chose. The entity exposes its permissions by
// looping over `::MemberRole.all_customizable_permissions`, so the names exist
// only in a constant the running application assembles and no scan of the Ruby
// can read them; the committed live record, taken from a booted GitLab, is the
// only oracle that has them. Every one is exposed with `default: false` and no
// condition, so a member role carries all of them wherever it is rendered.
//
// Each is a pointer rather than a bool because absent and false are different
// answers here: GitLab adds customizable permissions most releases, and an
// instance older than one of these sends no key for it. A value would tell the
// caller the permission was denied when the instance never had it.
type MemberRoleExtra struct {
	AdminAICatalogItem          *bool `json:"admin_ai_catalog_item,omitempty"`
	AdminAICatalogItemConsumer  *bool `json:"admin_ai_catalog_item_consumer,omitempty"`
	AdminIntegrations           *bool `json:"admin_integrations,omitempty"`
	AdminProtectedBranch        *bool `json:"admin_protected_branch,omitempty"`
	AdminProtectedEnvironments  *bool `json:"admin_protected_environments,omitempty"`
	AdminRunners                *bool `json:"admin_runners,omitempty"`
	AdminSecurityAttributes     *bool `json:"admin_security_attributes,omitempty"`
	ApplySecurityScanProfiles   *bool `json:"apply_security_scan_profiles,omitempty"`
	CreateSecurityScanProfiles  *bool `json:"create_security_scan_profiles,omitempty"`
	DeleteSecurityScanProfiles  *bool `json:"delete_security_scan_profiles,omitempty"`
	DestroyPackage              *bool `json:"destroy_package,omitempty"`
	ReadAdminCICD               *bool `json:"read_admin_cicd,omitempty"`
	ReadAdminGroups             *bool `json:"read_admin_groups,omitempty"`
	ReadAdminMonitoring         *bool `json:"read_admin_monitoring,omitempty"`
	ReadAdminProjects           *bool `json:"read_admin_projects,omitempty"`
	ReadAdminSubscription       *bool `json:"read_admin_subscription,omitempty"`
	ReadAdminUsers              *bool `json:"read_admin_users,omitempty"`
	ReadAgentArtifacts          *bool `json:"read_agent_artifacts,omitempty"`
	ReadComplianceDashboard     *bool `json:"read_compliance_dashboard,omitempty"`
	ReadCRMContact              *bool `json:"read_crm_contact,omitempty"`
	ReadSecurityAttribute       *bool `json:"read_security_attribute,omitempty"`
	ReadSecurityScanProfiles    *bool `json:"read_security_scan_profiles,omitempty"`
	ReadVirtualRegistry         *bool `json:"read_virtual_registry,omitempty"`
	UpdateSecAIWorkflowSettings *bool `json:"update_sec_ai_workflow_settings,omitempty"`
	UpdateSecurityScanProfiles  *bool `json:"update_security_scan_profiles,omitempty"`
	// The three customizable permissions 19.6 adds.
	ArchiveSubgroup    *bool `json:"archive_subgroup,omitempty"`
	PullContainerImage *bool `json:"pull_container_image,omitempty"`
	PushContainerImage *bool `json:"push_container_image,omitempty"`
	// The five customizable permissions 19.7 adds.
	DismissVulnerability                *bool `json:"dismiss_vulnerability,omitempty"`
	ReadContainerRegistryProtectionRule *bool `json:"read_container_registry_protection_rule,omitempty"`
	ReadPackageProtectionRule           *bool `json:"read_package_protection_rule,omitempty"`
	UpdateVulnerabilitySeverity         *bool `json:"update_vulnerability_severity,omitempty"`
	UpdateVulnerabilityStatus           *bool `json:"update_vulnerability_status,omitempty"`
}

// MemberRoleOutput mirrors the member_role object a member carries. Custom
// member roles are an Enterprise Ultimate feature; the object is nil on
// instances or members without a custom role. It is published whole: the
// twenty permission flags read from gl.MemberRole, and after them
// [MemberRoleExtra], the ones read from the captured response.
//
// The flags read from gl.MemberRole are pointers too, the shape the member role
// routes' own output gives them, and [NewMemberRoleOutput] always sets them,
// so a denied one is published as false beside a denied one from the capture.
// The SDK decodes them into plain bools, which cannot tell an unsent key from
// a false one, and needs not to: all twenty predate every instance the server
// supports, so every role GitLab renders carries them. An absent key therefore
// means one thing in the whole object, a permission the instance never sent.
type MemberRoleOutput struct {
	ID                         int64  `json:"id"`
	Name                       string `json:"name"`
	Description                string `json:"description,omitempty"`
	GroupID                    int64  `json:"group_id"`
	BaseAccessLevel            int    `json:"base_access_level"`
	AdminCICDVariables         *bool  `json:"admin_cicd_variables,omitempty"`
	AdminComplianceFramework   *bool  `json:"admin_compliance_framework,omitempty"`
	AdminGroupMembers          *bool  `json:"admin_group_member,omitempty"`
	AdminMergeRequests         *bool  `json:"admin_merge_request,omitempty"`
	AdminPushRules             *bool  `json:"admin_push_rules,omitempty"`
	AdminTerraformState        *bool  `json:"admin_terraform_state,omitempty"`
	AdminVulnerability         *bool  `json:"admin_vulnerability,omitempty"`
	AdminWebHook               *bool  `json:"admin_web_hook,omitempty"`
	ArchiveProject             *bool  `json:"archive_project,omitempty"`
	ManageDeployTokens         *bool  `json:"manage_deploy_tokens,omitempty"`
	ManageGroupAccessTokens    *bool  `json:"manage_group_access_tokens,omitempty"`
	ManageMergeRequestSettings *bool  `json:"manage_merge_request_settings,omitempty"`
	ManageProjectAccessTokens  *bool  `json:"manage_project_access_tokens,omitempty"`
	ManageSecurityPolicyLink   *bool  `json:"manage_security_policy_link,omitempty"`
	ReadCode                   *bool  `json:"read_code,omitempty"`
	ReadRunners                *bool  `json:"read_runners,omitempty"`
	ReadDependency             *bool  `json:"read_dependency,omitempty"`
	ReadVulnerability          *bool  `json:"read_vulnerability,omitempty"`
	RemoveGroup                *bool  `json:"remove_group,omitempty"`
	RemoveProject              *bool  `json:"remove_project,omitempty"`
	MemberRoleExtra
}

// NewMemberRoleOutput mirrors a gl.MemberRole into the shared output shape,
// with extra, the permissions the capture read beside it, placed after the
// SDK's. It returns nil when the SDK value is nil. Each of the twenty flags
// read from the SDK is set, false included, and a nil extra leaves the captured
// ones unset.
func NewMemberRoleOutput(r *gl.MemberRole, extra *MemberRoleExtra) *MemberRoleOutput {
	if r == nil {
		return nil
	}
	out := &MemberRoleOutput{
		ID:                         r.ID,
		Name:                       r.Name,
		Description:                r.Description,
		GroupID:                    r.GroupID,
		BaseAccessLevel:            int(r.BaseAccessLevel),
		AdminCICDVariables:         new(r.AdminCICDVariables),
		AdminComplianceFramework:   new(r.AdminComplianceFramework),
		AdminGroupMembers:          new(r.AdminGroupMembers),
		AdminMergeRequests:         new(r.AdminMergeRequests),
		AdminPushRules:             new(r.AdminPushRules),
		AdminTerraformState:        new(r.AdminTerraformState),
		AdminVulnerability:         new(r.AdminVulnerability),
		AdminWebHook:               new(r.AdminWebHook),
		ArchiveProject:             new(r.ArchiveProject),
		ManageDeployTokens:         new(r.ManageDeployTokens),
		ManageGroupAccessTokens:    new(r.ManageGroupAccessTokens),
		ManageMergeRequestSettings: new(r.ManageMergeRequestSettings),
		ManageProjectAccessTokens:  new(r.ManageProjectAccessTokens),
		ManageSecurityPolicyLink:   new(r.ManageSecurityPolicyLink),
		ReadCode:                   new(r.ReadCode),
		ReadRunners:                new(r.ReadRunners),
		ReadDependency:             new(r.ReadDependency),
		ReadVulnerability:          new(r.ReadVulnerability),
		RemoveGroup:                new(r.RemoveGroup),
		RemoveProject:              new(r.RemoveProject),
	}
	if extra != nil {
		out.MemberRoleExtra = *extra
	}
	return out
}
