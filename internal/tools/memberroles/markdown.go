// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package memberroles

import (
	"fmt"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// accessLevel renders a role's numeric base access level as the name GitLab
// gives it with the number beside it, "Developer (30)": the base level is the
// role a custom role starts from, and the bare integer said nothing about it.
func accessLevel(level int) string {
	return fmt.Sprintf("%s (%d)", toolutil.AccessLevelDescription(gl.AccessLevelValue(level)), level)
}

// FormatOutputMarkdown renders a single member role as Markdown.
func FormatOutputMarkdown(o Output) string {
	if o.ID == 0 {
		return ""
	}
	var b strings.Builder
	// A custom member role's name and description are typed by the group owner
	// who created it.
	c := toolutil.NewCard(&b, fmt.Sprintf("Member Role #%d: %s", o.ID, o.Name))
	c.Text("Description", o.Description)
	c.Count("Group ID", o.GroupID)
	c.Field("Base Access Level", accessLevel(o.BaseAccessLevel))
	writeGrantedPermissions(c, o)
	c.End(
		toolutil.HintAction("member_role.list_group", "view every custom role of a group"),
		toolutil.HintAction("member_role.list_instance", "view every custom role of the instance"),
	)
	return b.String()
}

// writeGrantedPermissions writes the permissions the role carries as a nested
// collection, and nothing at all when it carries none: a header over no rows
// is a table that says a role has permissions and names none.
func writeGrantedPermissions(c *toolutil.Card, o Output) {
	granted := grantedPermissionLabels(o)
	if len(granted) == 0 {
		return
	}
	t := c.Table("Permissions", "Permission", "Granted")
	for _, label := range granted {
		t.Row(toolutil.EscapeMdTableCell(label), toolutil.BoolEmoji(true))
	}
}

// permissionRow is one line of the permissions table: the label a reader sees
// and the flag deciding whether the role carries it.
type permissionRow struct {
	label   string
	granted *bool
}

// permissionRows is every customizable permission a member role can carry, in
// the order the table prints them: the twenty client-go models, then the
// thirty-three read from the captured response.
//
// A table rather than a run of calls because the second half grows whenever
// GitLab adds a customizable permission, which is most releases, and a list is
// where that is one line rather than a line plus a call site.
func permissionRows(o Output) []permissionRow {
	return []permissionRow{
		{"Admin CI/CD Variables", o.AdminCICDVariables},
		{"Admin Compliance Framework", o.AdminComplianceFramework},
		{"Admin Group Members", o.AdminGroupMembers},
		{"Admin Merge Requests", o.AdminMergeRequests},
		{"Admin Push Rules", o.AdminPushRules},
		{"Admin Terraform State", o.AdminTerraformState},
		{"Admin Vulnerability", o.AdminVulnerability},
		{"Admin Webhooks", o.AdminWebHook},
		{"Archive Project", o.ArchiveProject},
		{"Manage Deploy Tokens", o.ManageDeployTokens},
		{"Manage Group Access Tokens", o.ManageGroupAccessTokens},
		{"Manage MR Settings", o.ManageMergeRequestSettings},
		{"Manage Project Access Tokens", o.ManageProjectAccessTokens},
		{"Manage Security Policy Link", o.ManageSecurityPolicyLink},
		{"Read Code", o.ReadCode},
		{"Read Runners", o.ReadRunners},
		{"Read Dependency", o.ReadDependency},
		{"Read Vulnerability", o.ReadVulnerability},
		{"Remove Group", o.RemoveGroup},
		{"Remove Project", o.RemoveProject},
		{"Admin AI Catalog Item", o.AdminAICatalogItem},
		{"Admin AI Catalog Item Consumer", o.AdminAICatalogItemConsumer},
		{"Admin Integrations", o.AdminIntegrations},
		{"Admin Protected Branch", o.AdminProtectedBranch},
		{"Admin Protected Environments", o.AdminProtectedEnvironments},
		{"Admin Runners", o.AdminRunners},
		{"Admin Security Attributes", o.AdminSecurityAttributes},
		{"Apply Security Scan Profiles", o.ApplySecurityScanProfiles},
		{"Create Security Scan Profiles", o.CreateSecurityScanProfiles},
		{"Delete Security Scan Profiles", o.DeleteSecurityScanProfiles},
		{"Destroy Package", o.DestroyPackage},
		{"Read Admin CI/CD", o.ReadAdminCICD},
		{"Read Admin Groups", o.ReadAdminGroups},
		{"Read Admin Monitoring", o.ReadAdminMonitoring},
		{"Read Admin Projects", o.ReadAdminProjects},
		{"Read Admin Subscription", o.ReadAdminSubscription},
		{"Read Admin Users", o.ReadAdminUsers},
		{"Read Agent Artifacts", o.ReadAgentArtifacts},
		{"Read Compliance Dashboard", o.ReadComplianceDashboard},
		{"Read CRM Contact", o.ReadCRMContact},
		{"Read Security Attribute", o.ReadSecurityAttribute},
		{"Read Security Scan Profiles", o.ReadSecurityScanProfiles},
		{"Read Virtual Registry", o.ReadVirtualRegistry},
		{"Update Security AI Workflow Settings", o.UpdateSecAIWorkflowSettings},
		{"Update Security Scan Profiles", o.UpdateSecurityScanProfiles},
		{"Archive Subgroup", o.ArchiveSubgroup},
		{"Pull Container Image", o.PullContainerImage},
		{"Push Container Image", o.PushContainerImage},
		{"Dismiss Vulnerability", o.DismissVulnerability},
		{"Read Container Registry Protection Rule", o.ReadContainerRegistryProtectionRule},
		{"Read Package Protection Rule", o.ReadPackageProtectionRule},
		{"Update Vulnerability Severity", o.UpdateVulnerabilitySeverity},
		{"Update Vulnerability Status", o.UpdateVulnerabilityStatus},
	}
}

// FormatListMarkdown renders a group's member roles as Markdown. GitLab
// serves the group routes, this list among them, only on GitLab.com: a
// self-managed instance answers each of them 400 as deprecated, and GitLab.com
// refuses the instance routes, so a group list reaches this formatter only
// where the group create works, and that is its one next step.
func FormatListMarkdown(out ListOutput) string {
	return formatRoleList(out.Roles,
		toolutil.HintAction("member_role.create_group", "define a new custom role in a group"))
}

// FormatInstanceListMarkdown renders the instance's member roles as Markdown.
// Instance-level roles exist only on self-managed, where a group-level create
// is refused as deprecated, so its one next step is the instance create.
func FormatInstanceListMarkdown(out InstanceListOutput) string {
	return formatRoleList(out.Roles,
		toolutil.HintAction("member_role.create_instance", "define a new custom role on the instance"))
}

// formatRoleList renders a list of member roles with the next step its scope
// serves.
func formatRoleList(roles []Output, next string) string {
	if len(roles) == 0 {
		return toolutil.EmptyMessage("member roles")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Member Roles", len(roles), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Base Level", "Group ID"))
	for _, r := range roles {
		gid := "-"
		if r.GroupID != 0 {
			gid = strconv.FormatInt(r.GroupID, 10)
		}
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(r.ID, 10),
			toolutil.EscapeMdTableCell(r.Name),
			accessLevel(r.BaseAccessLevel),
			gid,
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false, next)
	return b.String()
}

// FormatAdminOutputMarkdown renders one admin role as Markdown. An admin role
// has no base access level, so the card prints none, and its next steps are
// the admin role actions.
func FormatAdminOutputMarkdown(o AdminOutput) string {
	if o.ID == 0 {
		return ""
	}
	var b strings.Builder
	// An admin role's name and description are typed by the administrator who
	// created it.
	c := toolutil.NewCard(&b, fmt.Sprintf("Admin Role #%d: %s", o.ID, o.Name))
	c.Text("Description", o.Description)
	writeGrantedPermissions(c, o.Output)
	c.End(toolutil.HintAction(actionMRListAdmin, "view every admin role of the instance"))
	return b.String()
}

// FormatAdminListMarkdown renders the instance's admin roles as Markdown, each
// with the Admin area permissions it grants in place of the base level a
// member role has.
func FormatAdminListMarkdown(out AdminListOutput) string {
	if len(out.Roles) == 0 {
		return toolutil.EmptyMessage("admin roles")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Admin Roles", len(out.Roles), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Permissions"))
	for _, r := range out.Roles {
		granted := grantedPermissionLabels(r)
		permissions := "-"
		if len(granted) > 0 {
			permissions = strings.Join(granted, ", ")
		}
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(r.ID, 10),
			toolutil.EscapeMdTableCell(r.Name),
			toolutil.EscapeMdTableCell(permissions),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionMRCreateAdmin, "define a new admin role"))
	return b.String()
}

// grantedPermissionLabels names the permissions a role carries, in the order
// [permissionRows] lists them.
func grantedPermissionLabels(o Output) []string {
	var granted []string
	for _, row := range permissionRows(o) {
		if row.granted != nil && *row.granted {
			granted = append(granted, row.label)
		}
	}
	return granted
}

func init() {
	toolutil.RegisterMarkdown(FormatOutputMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatInstanceListMarkdown)
	toolutil.RegisterMarkdown(FormatAdminOutputMarkdown)
	toolutil.RegisterMarkdown(FormatAdminListMarkdown)
}
