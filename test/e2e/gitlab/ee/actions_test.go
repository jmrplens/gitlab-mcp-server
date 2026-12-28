// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// actions_test.go names every catalog action this package calls, once.
//
// They are typed constants rather than string literals at the call sites
// because the push-time static gate reads constants of the harness's
// ActionID type out of the type checker's record, follows them through
// helper parameters, and checks each against the catalog and against the
// package's tier. A literal would be invisible to it. Keeping them together
// also means a renamed action fails to compile in one place.
//
// A Free action is here too where the scenario that drives it needs a
// license: the license endpoints, a merge request's approval reset, a
// deployment's approval and the group Datadog integration are Free in the
// catalog and answer only on a licensed instance, an access request
// approval grants Minimal access only under a license, and a project
// update reaches the pull mirror's settings only where pull mirroring is
// licensed.

package ee

import "github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"

// The license, the one thing this package changes about the instance.
const (
	actionLicenseGet    harness.ActionID = "admin.license_get"
	actionLicenseAdd    harness.ActionID = "admin.license_add"
	actionLicenseDelete harness.ActionID = "admin.license_delete"
)

// Audit events at their three scopes.
const (
	actionAuditEventListProject  harness.ActionID = "audit_event.list_project"
	actionAuditEventGetProject   harness.ActionID = "audit_event.get_project"
	actionAuditEventListGroup    harness.ActionID = "audit_event.list_group"
	actionAuditEventGetGroup     harness.ActionID = "audit_event.get_group"
	actionAuditEventListInstance harness.ActionID = "audit_event.list_instance"
	actionAuditEventGetInstance  harness.ActionID = "audit_event.get_instance"
)

// Merge trains.
const (
	actionMergeTrainListProject harness.ActionID = "merge_train.list_project"
	actionMergeTrainListBranch  harness.ActionID = "merge_train.list_branch"
	actionMergeTrainAdd         harness.ActionID = "merge_train.add"
	actionMergeTrainGet         harness.ActionID = "merge_train.get"
)

// The merge request read a scheduled train addition waits on, and the cancel
// that takes the addition back. Any instance serves both.
const (
	actionMRGet             harness.ActionID = "merge_request.get"
	actionMRCancelAutoMerge harness.ActionID = "merge_request.cancel_auto_merge"
)

// DORA metrics.
const (
	actionDORAMetricsProject harness.ActionID = "dora_metrics.project"
	actionDORAMetricsGroup   harness.ActionID = "dora_metrics.group"
	// actionDORADeploymentFrequency counts one named environment's successful
	// deployments.
	actionDORADeploymentFrequency harness.ActionID = "dora_metrics.deployment_frequency"
)

// A release's evidence, which GitLab collects on request for Premium and
// Ultimate.
const (
	actionReleaseEvidenceCreate harness.ActionID = "release.evidence_create"
)

// Dependencies and their exports.
const (
	actionDependencyList           harness.ActionID = "dependency.list"
	actionDependencyExportCreate   harness.ActionID = "dependency.export_create"
	actionDependencyProjectExport  harness.ActionID = "dependency.project_export_create"
	actionDependencyGroupExport    harness.ActionID = "dependency.group_export_create"
	actionDependencyExportGet      harness.ActionID = "dependency.export_get"
	actionDependencyExportDownload harness.ActionID = "dependency.export_download"
)

// External status checks.
const (
	actionStatusCheckListProjectChecks   harness.ActionID = "external_status_check.list_project_checks"
	actionStatusCheckListProject         harness.ActionID = "external_status_check.list_project"
	actionStatusCheckCreateProject       harness.ActionID = "external_status_check.create_project"
	actionStatusCheckUpdateProject       harness.ActionID = "external_status_check.update_project"
	actionStatusCheckDeleteProject       harness.ActionID = "external_status_check.delete_project"
	actionStatusCheckListProjectMRChecks harness.ActionID = "external_status_check.list_project_mr_checks"
	actionStatusCheckSetProjectMRStatus  harness.ActionID = "external_status_check.set_project_mr_status"
	actionStatusCheckRetryProject        harness.ActionID = "external_status_check.retry_project"
)

// Custom member roles at both levels, and the instance's admin roles.
const (
	actionMemberRoleListInstance   harness.ActionID = "member_role.list_instance"
	actionMemberRoleCreateInstance harness.ActionID = "member_role.create_instance"
	actionMemberRoleDeleteInstance harness.ActionID = "member_role.delete_instance"
	actionMemberRoleListGroup      harness.ActionID = "member_role.list_group"
	actionMemberRoleCreateGroup    harness.ActionID = "member_role.create_group"
	actionMemberRoleDeleteGroup    harness.ActionID = "member_role.delete_group"
	actionMemberRoleListAdmin      harness.ActionID = "member_role.list_admin"
	actionMemberRoleCreateAdmin    harness.ActionID = "member_role.create_admin"
	actionMemberRoleDeleteAdmin    harness.ActionID = "member_role.delete_admin"
)

// Attestations.
const (
	actionAttestationList     harness.ActionID = "attestation.list"
	actionAttestationDownload harness.ActionID = "attestation.download"
)

// The compliance frameworks of a group and of a project, and their templates.
const (
	actionComplianceFrameworkList         harness.ActionID = "compliance.framework_list"
	actionComplianceFrameworkListProject  harness.ActionID = "compliance.framework_list_project"
	actionComplianceFrameworkGet          harness.ActionID = "compliance.framework_get"
	actionComplianceFrameworkCreate       harness.ActionID = "compliance.framework_create"
	actionComplianceFrameworkUpdate       harness.ActionID = "compliance.framework_update"
	actionComplianceFrameworkDelete       harness.ActionID = "compliance.framework_delete"
	actionComplianceProjectFrameworkSet   harness.ActionID = "compliance.project_framework_set"
	actionComplianceTemplateList          harness.ActionID = "compliance.framework_template_list"
	actionComplianceFrameworkFromTemplate harness.ActionID = "compliance.framework_create_from_template"
	actionComplianceRequirementCreate     harness.ActionID = "compliance.requirement_create"
	actionComplianceRequirementUpdate     harness.ActionID = "compliance.requirement_update"
	actionComplianceRequirementDelete     harness.ActionID = "compliance.requirement_delete"
	actionComplianceControlLibraryList    harness.ActionID = "compliance.control_library_list"
	actionComplianceControlCreate         harness.ActionID = "compliance.control_create"
	actionComplianceControlUpdate         harness.ActionID = "compliance.control_update"
	actionComplianceControlDelete         harness.ActionID = "compliance.control_delete"
)

// The compliance violations and the reports.
const (
	actionComplianceViolationList        harness.ActionID = "compliance.violation_list"
	actionComplianceViolationGet         harness.ActionID = "compliance.violation_get"
	actionComplianceViolationUpdate      harness.ActionID = "compliance.violation_update"
	actionComplianceViolationIssueLink   harness.ActionID = "compliance.violation_issue_link_create"
	actionComplianceViolationIssueUnlink harness.ActionID = "compliance.violation_issue_link_delete"
	actionComplianceStatusList           harness.ActionID = "compliance.compliance_status_list"
	actionComplianceStatusListProject    harness.ActionID = "compliance.compliance_status_list_project"
	actionComplianceControlStatusList    harness.ActionID = "compliance.control_status_list_project"
	actionComplianceCoverageGet          harness.ActionID = "compliance.framework_coverage_get"
)

// The compliance policy settings.
const (
	actionCompliancePolicyGet    harness.ActionID = "compliance_policy.get"
	actionCompliancePolicyUpdate harness.ActionID = "compliance_policy.update"
)

// The policy store: its three catalogs and the policies of an organization
// and of a group.
const (
	actionPolicyStoreTriggerList        harness.ActionID = "compliance_policy.store_trigger_list"
	actionPolicyStoreActionList         harness.ActionID = "compliance_policy.store_action_list"
	actionPolicyStoreRuleList           harness.ActionID = "compliance_policy.store_rule_list"
	actionPolicyStoreToolCallSnapshot   harness.ActionID = "compliance_policy.store_tool_call_snapshot"
	actionPolicyStoreGroupList          harness.ActionID = "compliance_policy.store_group_list"
	actionPolicyStoreGroupGet           harness.ActionID = "compliance_policy.store_group_get"
	actionPolicyStoreGroupCreate        harness.ActionID = "compliance_policy.store_group_create"
	actionPolicyStoreGroupUpdate        harness.ActionID = "compliance_policy.store_group_update"
	actionPolicyStoreGroupDelete        harness.ActionID = "compliance_policy.store_group_delete"
	actionPolicyStoreOrganizationList   harness.ActionID = "compliance_policy.store_organization_list"
	actionPolicyStoreOrganizationGet    harness.ActionID = "compliance_policy.store_organization_get"
	actionPolicyStoreOrganizationCreate harness.ActionID = "compliance_policy.store_organization_create"
	actionPolicyStoreOrganizationUpdate harness.ActionID = "compliance_policy.store_organization_update"
	actionPolicyStoreOrganizationDelete harness.ActionID = "compliance_policy.store_organization_delete"
)

// Project aliases.
const (
	actionProjectAliasList   harness.ActionID = "project_alias.list"
	actionProjectAliasCreate harness.ActionID = "project_alias.create"
	actionProjectAliasGet    harness.ActionID = "project_alias.get"
	actionProjectAliasDelete harness.ActionID = "project_alias.delete"
)

// Geo sites.
const (
	actionGeoList       harness.ActionID = "geo.list"
	actionGeoCreate     harness.ActionID = "geo.create"
	actionGeoGet        harness.ActionID = "geo.get"
	actionGeoEdit       harness.ActionID = "geo.edit"
	actionGeoListStatus harness.ActionID = "geo.list_status"
	actionGeoGetStatus  harness.ActionID = "geo.get_status"
	actionGeoRepair     harness.ActionID = "geo.repair"
	actionGeoDelete     harness.ActionID = "geo.delete"
	// actionGeoProxyGraphQL queries a site's GraphQL endpoint through this
	// one, which an instance with no Geo deployment refuses for any site.
	actionGeoProxyGraphQL harness.ActionID = "geo.proxy_graphql"
)

// Group storage moves, the licensed half of the storage move family.
const (
	actionStorageMoveRetrieveAllGroup harness.ActionID = "storage_move.retrieve_all_group"
	actionStorageMoveRetrieveGroup    harness.ActionID = "storage_move.retrieve_group"
	actionStorageMoveGetGroup         harness.ActionID = "storage_move.get_group"
	actionStorageMoveGetGroupForGroup harness.ActionID = "storage_move.get_group_for_group"
	actionStorageMoveScheduleGroup    harness.ActionID = "storage_move.schedule_group"
	actionStorageMoveScheduleAllGroup harness.ActionID = "storage_move.schedule_all_group"
)

// Security findings.
const (
	actionSecurityFindingList                    harness.ActionID = "security_finding.list"
	actionSecurityFindingGet                     harness.ActionID = "security_finding.get"
	actionSecurityFindingStateConfirm            harness.ActionID = "security_finding.state_confirm"
	actionSecurityFindingStateDismiss            harness.ActionID = "security_finding.state_dismiss"
	actionSecurityFindingStateResolve            harness.ActionID = "security_finding.state_resolve"
	actionSecurityFindingStateRevert             harness.ActionID = "security_finding.state_revert"
	actionSecurityFindingDetectedSeverityReplace harness.ActionID = "security_finding.detected_severity_replace"

	actionSecurityFindingIssueCreate         harness.ActionID = "security_finding.issue_create"
	actionSecurityFindingMergeRequestCreate  harness.ActionID = "security_finding.merge_request_create"
	actionSecurityFindingExternalIssueCreate harness.ActionID = "security_finding.external_issue_create"
	actionSecurityFindingSecretValidityCheck harness.ActionID = "security_finding.secret_validity_check"
	actionSecurityFindingRemediationSchedule harness.ActionID = "security_finding.remediation_schedule"
)

// Security categories, attributes and scan profiles.
const (
	actionSecurityCategoryCreate         harness.ActionID = "security_category.create"
	actionSecurityCategoryUpdate         harness.ActionID = "security_category.update"
	actionSecurityCategoryDelete         harness.ActionID = "security_category.delete"
	actionSecurityAttributeCreate        harness.ActionID = "security_attribute.create"
	actionSecurityAttributeUpdate        harness.ActionID = "security_attribute.update"
	actionSecurityAttributeDelete        harness.ActionID = "security_attribute.delete"
	actionSecurityAttributeProjectUpdate harness.ActionID = "security_attribute.project_update"
	actionSecurityAttributeBulkUpdate    harness.ActionID = "security_attribute.bulk_update"
	actionScanProfileAttach              harness.ActionID = "security_scan_profile.attach"
	actionScanProfileDetach              harness.ActionID = "security_scan_profile.detach"
	actionScanProfileListProjectStatuses harness.ActionID = "security_scan_profile.list_project_statuses"
)

// Group SCIM identities.
const (
	actionGroupSCIMList   harness.ActionID = "group_scim.list"
	actionGroupSCIMGet    harness.ActionID = "group_scim.get"
	actionGroupSCIMUpdate harness.ActionID = "group_scim.update"
	actionGroupSCIMDelete harness.ActionID = "group_scim.delete"
)

// Enterprise users.
const (
	actionEnterpriseUserList       harness.ActionID = "enterprise_user.list"
	actionEnterpriseUserGet        harness.ActionID = "enterprise_user.get"
	actionEnterpriseUserDisable2FA harness.ActionID = "enterprise_user.disable_2fa"
	actionEnterpriseUserDelete     harness.ActionID = "enterprise_user.delete"
	actionEnterpriseUserUpdate     harness.ActionID = "enterprise_user.update"
)

// The licensed reads and writes of the group tool that stand on a group
// alone, and the group Datadog integration the project tool routes.
const (
	actionGroupAnalyticsIssuesCount   harness.ActionID = "group.analytics_issues_count"
	actionGroupAnalyticsMRCount       harness.ActionID = "group.analytics_mr_count"
	actionGroupAnalyticsMembersCount  harness.ActionID = "group.analytics_members_count"
	actionGroupSecuritySettingsUpdate harness.ActionID = "group.security_settings_update"
	actionGroupDatadogSet             harness.ActionID = "project.integration_set_group_datadog"
	actionGroupDatadogGet             harness.ActionID = "project.integration_get_group_datadog"
	actionGroupDatadogDelete          harness.ActionID = "project.integration_delete_group_datadog"
)

// The group create, update and read, Free in the catalog and driven here for
// the Ultimate download-limit fields only an Ultimate schema carries.
const (
	actionGroupCreate harness.ActionID = "group.create"
	actionGroupUpdate harness.ActionID = "group.update"
	actionGroupGet    harness.ActionID = "group.get"
)

// Epics, their notes, their discussions, their child issues and their
// links, all reached through the group tool.
const (
	actionEpicCreate               harness.ActionID = "group.epic_create"
	actionEpicList                 harness.ActionID = "group.epic_list"
	actionEpicGet                  harness.ActionID = "group.epic_get"
	actionEpicUpdate               harness.ActionID = "group.epic_update"
	actionEpicDelete               harness.ActionID = "group.epic_delete"
	actionEpicGetLinks             harness.ActionID = "group.epic_get_links"
	actionEpicNoteCreate           harness.ActionID = "group.epic_note_create"
	actionEpicNoteList             harness.ActionID = "group.epic_note_list"
	actionEpicNoteGet              harness.ActionID = "group.epic_note_get"
	actionEpicNoteUpdate           harness.ActionID = "group.epic_note_update"
	actionEpicNoteDelete           harness.ActionID = "group.epic_note_delete"
	actionEpicDiscussionCreate     harness.ActionID = "group.epic_discussion_create"
	actionEpicDiscussionList       harness.ActionID = "group.epic_discussion_list"
	actionEpicDiscussionGet        harness.ActionID = "group.epic_discussion_get"
	actionEpicDiscussionAddNote    harness.ActionID = "group.epic_discussion_add_note"
	actionEpicDiscussionUpdateNote harness.ActionID = "group.epic_discussion_update_note"
	actionEpicDiscussionDeleteNote harness.ActionID = "group.epic_discussion_delete_note"
	actionEpicIssueAssign          harness.ActionID = "group.epic_issue_assign"
	actionEpicIssueList            harness.ActionID = "group.epic_issue_list"
	actionEpicIssueUpdate          harness.ActionID = "group.epic_issue_update"
	actionEpicIssueRemove          harness.ActionID = "group.epic_issue_remove"
	actionEpicBoardList            harness.ActionID = "group.epic_board_list"
	actionEpicBoardGet             harness.ActionID = "group.epic_board_get"
	actionEpicLabelEventList       harness.ActionID = "group.event_epic_label_list"
	actionEpicLabelEventGet        harness.ActionID = "group.event_epic_label_get"
)

// The group board create and delete, the two Premium actions of the board
// family, and the Free actions called beside them here: the reads, the
// update and the column create, whose answers carry what only a licensed
// instance sends on a board (its assignee and weight scope) and on a column
// (the metric its work-in-progress limit is counted by). The rest of the
// board and column lifecycle is Free and lives in the common package.
const (
	actionGroupBoardCreate     harness.ActionID = "group.group_board_create"
	actionGroupBoardList       harness.ActionID = "group.group_board_list"
	actionGroupBoardGet        harness.ActionID = "group.group_board_get"
	actionGroupBoardUpdate     harness.ActionID = "group.group_board_update"
	actionGroupBoardDelete     harness.ActionID = "group.group_board_delete"
	actionGroupBoardCreateList harness.ActionID = "group.group_board_create_list"
)

// The project board actions whose answers carry a column, called here because
// a column's work-in-progress limit, and with it the limit_metric those
// answers carry, is licensed; the board and column lifecycle is Free and
// lives in the common package.
const (
	actionProjectBoardCreate     harness.ActionID = "project.board_create"
	actionProjectBoardList       harness.ActionID = "project.board_list"
	actionProjectBoardGet        harness.ActionID = "project.board_get"
	actionProjectBoardUpdate     harness.ActionID = "project.board_update"
	actionProjectBoardListList   harness.ActionID = "project.board_list_list"
	actionProjectBoardListCreate harness.ActionID = "project.board_list_create"
	actionProjectBoardListGet    harness.ActionID = "project.board_list_get"
	actionProjectBoardListUpdate harness.ActionID = "project.board_list_update"
)

// Group wikis.
const (
	actionGroupWikiCreate harness.ActionID = "group.wiki_create"
	actionGroupWikiList   harness.ActionID = "group.wiki_list"
	actionGroupWikiGet    harness.ActionID = "group.wiki_get"
	actionGroupWikiEdit   harness.ActionID = "group.wiki_edit"
	actionGroupWikiDelete harness.ActionID = "group.wiki_delete"
)

// Group LDAP links and the LDAP sync.
const (
	actionGroupLDAPLinkAdd               harness.ActionID = "group.ldap_link_add"
	actionGroupLDAPLinkList              harness.ActionID = "group.ldap_link_list"
	actionGroupLDAPLinkDelete            harness.ActionID = "group.ldap_link_delete"
	actionGroupLDAPLinkDeleteForProvider harness.ActionID = "group.ldap_link_delete_for_provider"
	actionGroupLDAPSync                  harness.ActionID = "group.ldap_sync"
)

// Group SAML links and the SAML user listing.
const (
	actionGroupSAMLLinkList   harness.ActionID = "group.saml_link_list"
	actionGroupSAMLLinkAdd    harness.ActionID = "group.saml_link_add"
	actionGroupSAMLLinkGet    harness.ActionID = "group.saml_link_get"
	actionGroupSAMLLinkDelete harness.ActionID = "group.saml_link_delete"
	actionGroupSAMLUsersList  harness.ActionID = "group.saml_users_list"
)

// Group SSH certificates.
const (
	actionGroupSSHCertCreate harness.ActionID = "group.ssh_cert_create"
	actionGroupSSHCertList   harness.ActionID = "group.ssh_cert_list"
	actionGroupSSHCertDelete harness.ActionID = "group.ssh_cert_delete"
)

// Group protected branches and protected environments.
const (
	actionGroupProtectedBranchProtect   harness.ActionID = "group.protected_branch_protect"
	actionGroupProtectedBranchList      harness.ActionID = "group.protected_branch_list"
	actionGroupProtectedBranchGet       harness.ActionID = "group.protected_branch_get"
	actionGroupProtectedBranchUpdate    harness.ActionID = "group.protected_branch_update"
	actionGroupProtectedBranchUnprotect harness.ActionID = "group.protected_branch_unprotect"
	actionGroupProtectedEnvProtect      harness.ActionID = "group.protected_env_protect"
	actionGroupProtectedEnvList         harness.ActionID = "group.protected_env_list"
	actionGroupProtectedEnvGet          harness.ActionID = "group.protected_env_get"
	actionGroupProtectedEnvUpdate       harness.ActionID = "group.protected_env_update"
	actionGroupProtectedEnvUnprotect    harness.ActionID = "group.protected_env_unprotect"
)

// Group push rules.
const (
	actionGroupPushRuleAdd    harness.ActionID = "group.push_rule_add"
	actionGroupPushRuleGet    harness.ActionID = "group.push_rule_get"
	actionGroupPushRuleEdit   harness.ActionID = "group.push_rule_edit"
	actionGroupPushRuleDelete harness.ActionID = "group.push_rule_delete"
)

// Billable members and provisioned users.
const (
	actionGroupBillableMembersList           harness.ActionID = "group.group_billable_members_list"
	actionGroupBillableMemberMembershipsList harness.ActionID = "group.group_billable_member_memberships_list"
	actionGroupBillableMemberRemove          harness.ActionID = "group.group_billable_member_remove"
	actionGroupListProvisionedUsers          harness.ActionID = "group.list_provisioned_users"
)

// The group members' share and unshare, Free in the catalog and driven here
// for the custom role only an Ultimate instance lets a share grant.
const (
	actionGroupMemberShare   harness.ActionID = "group.group_member_share"
	actionGroupMemberUnshare harness.ActionID = "group.group_member_unshare"
)

// The member writes, Free in the catalog and driven here for the approval an
// administrator has to give on an Ultimate instance that asks for it.
const (
	actionProjectMembers    harness.ActionID = "project.members"
	actionProjectMemberAdd  harness.ActionID = "project.member_add"
	actionProjectMemberEdit harness.ActionID = "project.member_edit"
	actionGroupMemberAdd    harness.ActionID = "group.group_member_add"
	actionGroupMemberEdit   harness.ActionID = "group.group_member_edit"
)

// Group webhooks and their sub-operations.
const (
	actionGroupHookAdd                harness.ActionID = "group.hook_add"
	actionGroupHookList               harness.ActionID = "group.hook_list"
	actionGroupHookGet                harness.ActionID = "group.hook_get"
	actionGroupHookEdit               harness.ActionID = "group.hook_edit"
	actionGroupHookDelete             harness.ActionID = "group.hook_delete"
	actionGroupHookSetCustomHeader    harness.ActionID = "group.hook_set_custom_header"
	actionGroupHookDeleteCustomHeader harness.ActionID = "group.hook_delete_custom_header"
	actionGroupHookSetURLVariable     harness.ActionID = "group.hook_set_url_variable"
	actionGroupHookDeleteURLVariable  harness.ActionID = "group.hook_delete_url_variable"
	actionGroupHookTest               harness.ActionID = "group.hook_test"
	actionGroupHookResendEvent        harness.ActionID = "group.hook_resend_event"
)

// The group milestone burndown, the one licensed read of the group
// milestone family, which the old suite kept behind an enterprise guard in
// its Community group file.
const actionGroupMilestoneBurndown harness.ActionID = "group.group_milestone_burndown"

// The project milestone burndown, the licensed read of the project milestone
// family client-go v3.18.0 added.
const actionProjectMilestoneBurndown harness.ActionID = "project.milestone_burndown"

// Protected environments and the deployment approval they gate.
const (
	actionProtectedEnvProtect       harness.ActionID = "environment.protected_protect"
	actionProtectedEnvList          harness.ActionID = "environment.protected_list"
	actionProtectedEnvGet           harness.ActionID = "environment.protected_get"
	actionProtectedEnvUpdate        harness.ActionID = "environment.protected_update"
	actionProtectedEnvUnprotect     harness.ActionID = "environment.protected_unprotect"
	actionDeploymentCreate          harness.ActionID = "environment.deployment_create"
	actionDeploymentApproveOrReject harness.ActionID = "environment.deployment_approve_or_reject"
)

// The licensed actions of the project tool.
const (
	actionPushRuleAdd                   harness.ActionID = "project.push_rule_add"
	actionPushRuleGet                   harness.ActionID = "project.push_rule_get"
	actionPushRuleEdit                  harness.ActionID = "project.push_rule_edit"
	actionPushRuleDelete                harness.ActionID = "project.push_rule_delete"
	actionTargetBranchRuleCreate        harness.ActionID = "project.target_branch_rule_create"
	actionTargetBranchRuleList          harness.ActionID = "project.target_branch_rule_list"
	actionTargetBranchRuleDelete        harness.ActionID = "project.target_branch_rule_delete"
	actionProjectGet                    harness.ActionID = "project.get"
	actionProjectUpdate                 harness.ActionID = "project.update"
	actionPullMirrorGet                 harness.ActionID = "project.pull_mirror_get"
	actionPullMirrorConfigure           harness.ActionID = "project.pull_mirror_configure"
	actionStartMirroring                harness.ActionID = "project.start_mirroring"
	actionProjectApprovalConfigGet      harness.ActionID = "project.approval_config_get"
	actionProjectApprovalConfigChange   harness.ActionID = "project.approval_config_change"
	actionProjectApprovalRuleCreate     harness.ActionID = "project.approval_rule_create"
	actionProjectApprovalRuleList       harness.ActionID = "project.approval_rule_list"
	actionProjectApprovalRuleGet        harness.ActionID = "project.approval_rule_get"
	actionProjectApprovalRuleUpdate     harness.ActionID = "project.approval_rule_update"
	actionProjectApprovalRuleDelete     harness.ActionID = "project.approval_rule_delete"
	actionProjectSecuritySettingsGet    harness.ActionID = "project.security_settings_get"
	actionProjectSecuritySettingsUpdate harness.ActionID = "project.security_settings_update"
)

// The licensed actions of the merge request tool, and the three Free ones
// its approval scenarios stand on.
const (
	actionApprovalSettingsProjectGet    harness.ActionID = "merge_request.approval_settings_project_get"
	actionApprovalSettingsProjectUpdate harness.ActionID = "merge_request.approval_settings_project_update"
	actionApprovalSettingsGroupGet      harness.ActionID = "merge_request.approval_settings_group_get"
	actionApprovalSettingsGroupUpdate   harness.ActionID = "merge_request.approval_settings_group_update"
	actionMRApprovalState               harness.ActionID = "merge_request.approval_state"
	actionMRApprovalRules               harness.ActionID = "merge_request.approval_rules"
	actionMRApprovalConfig              harness.ActionID = "merge_request.approval_config"
	actionMRApprovalRuleCreate          harness.ActionID = "merge_request.approval_rule_create"
	actionMRApprovalRuleUpdate          harness.ActionID = "merge_request.approval_rule_update"
	actionMRApprovalRuleDelete          harness.ActionID = "merge_request.approval_rule_delete"
	actionMRApprove                     harness.ActionID = "merge_request.approve"
	actionMRApprovalReset               harness.ActionID = "merge_request.approval_reset"
	actionMRDependenciesList            harness.ActionID = "merge_request.dependencies_list"
	actionMRDependencyCreate            harness.ActionID = "merge_request.dependency_create"
	actionMRDependencyDelete            harness.ActionID = "merge_request.dependency_delete"
)

// The merge request that adds a CI/CD configuration to a project, a route
// only GitLab's EE codebase mounts (issue 1604).
const actionMRCreateCIConfig harness.ActionID = "merge_request.create_ci_config"

// The two writes any instance serves, called here for the approvals they can
// ask for, which only a licensed one applies.
const (
	actionMRCreate harness.ActionID = "merge_request.create"
	actionMRUpdate harness.ActionID = "merge_request.update"
)

// The merge any instance serves, called here for the compliance violation a
// merge nobody approved raises, which only an Ultimate one records.
const actionMRMerge harness.ActionID = "merge_request.merge"

// The licensed merge request routes R-ROUTE added (issue 1608): one approval
// rule, a merge request's approval settings, the deprecated approvals write,
// the merge requests one blocks, one dependency, and Code Review Analytics.
const (
	actionMRApprovalRuleGet       harness.ActionID = "merge_request.approval_rule_get"
	actionMRApprovalSettingsMRGet harness.ActionID = "merge_request.approval_settings_mr_get"
	actionMRLegacyApprovalsSet    harness.ActionID = "merge_request.legacy_approvals_required_set"
	actionMRBlockeesList          harness.ActionID = "merge_request.blockees_list"
	actionMRDependencyGet         harness.ActionID = "merge_request.dependency_get"
	actionMRCodeReviewAnalytics   harness.ActionID = "merge_request.code_review_analytics"
)

// The reviewers of a merge request, Free in the catalog and paged here
// because a list of two reviewers is a licensed one: Community Edition keeps
// a single reviewer per request.
const actionMRReviewers harness.ActionID = "merge_request.reviewers"

// The three merge request listings, Free in the catalog and filtered here by
// the username of an approver, a filter GitLab declares on Enterprise Edition
// alone.
const (
	actionMRList       harness.ActionID = "merge_request.list"
	actionMRListGroup  harness.ActionID = "merge_request.list_group"
	actionMRListGlobal harness.ActionID = "merge_request.list_global"
)

// The licensed reads of the issue tool.
const (
	actionIssueWeightEventList    harness.ActionID = "issue.event_issue_weight_list"
	actionIssueWeightEventGet     harness.ActionID = "issue.event_issue_weight_get"
	actionIssueUpdate             harness.ActionID = "issue.update"
	actionIssueGet                harness.ActionID = "issue.get"
	actionIterationListProject    harness.ActionID = "issue.iteration_list_project"
	actionIterationListGroup      harness.ActionID = "issue.iteration_list_group"
	actionIssueIterationEventList harness.ActionID = "issue.event_issue_iteration_list"
	actionIssueIterationEventGet  harness.ActionID = "issue.event_issue_iteration_get"
)

// The issue counts, Free in the catalog and read here because counting the
// issues of two assignees is licensed.
const (
	actionIssueStatisticsGet        harness.ActionID = "issue.statistics_get"
	actionIssueStatisticsGetGroup   harness.ActionID = "issue.statistics_get_group"
	actionIssueStatisticsGetProject harness.ActionID = "issue.statistics_get_project"
)

// The metric images of an incident, which GitLab's Enterprise Edition mounts
// behind a Premium licensed feature.
const (
	actionIssueMetricImageList   harness.ActionID = "issue.metric_image_list"
	actionIssueMetricImageUpload harness.ActionID = "issue.metric_image_upload"
	actionIssueMetricImageUpdate harness.ActionID = "issue.metric_image_update"
	actionIssueMetricImageDelete harness.ActionID = "issue.metric_image_delete"
)

// The work item update, driven here for the widgets it can set only on a
// licensed instance: the iteration and the health status.
const actionWorkItemUpdate harness.ActionID = "issue.work_item_update"

// The read and the create beside it, whose documents select widgets a
// Community Edition schema does not define.
const (
	actionWorkItemGet    harness.ActionID = "issue.work_item_get"
	actionWorkItemCreate harness.ActionID = "issue.work_item_create"
)

// Runner controllers, their tokens and their scopes.
const (
	actionRunnerControllerList                harness.ActionID = "runner.controller_list"
	actionRunnerControllerGet                 harness.ActionID = "runner.controller_get"
	actionRunnerControllerCreate              harness.ActionID = "runner.controller_create"
	actionRunnerControllerUpdate              harness.ActionID = "runner.controller_update"
	actionRunnerControllerDelete              harness.ActionID = "runner.controller_delete"
	actionRunnerControllerTokenCreate         harness.ActionID = "runner.controller_token_create"
	actionRunnerControllerTokenList           harness.ActionID = "runner.controller_token_list"
	actionRunnerControllerTokenGet            harness.ActionID = "runner.controller_token_get"
	actionRunnerControllerTokenRotate         harness.ActionID = "runner.controller_token_rotate"
	actionRunnerControllerTokenRevoke         harness.ActionID = "runner.controller_token_revoke"
	actionRunnerControllerScopeList           harness.ActionID = "runner.controller_scope_list"
	actionRunnerControllerScopeAddInstance    harness.ActionID = "runner.controller_scope_add_instance"
	actionRunnerControllerScopeRemoveInstance harness.ActionID = "runner.controller_scope_remove_instance"
	actionRunnerControllerScopeAddRunner      harness.ActionID = "runner.controller_scope_add_runner"
	actionRunnerControllerScopeRemoveRunner   harness.ActionID = "runner.controller_scope_remove_runner"
)

// Vulnerabilities.
const (
	actionVulnerabilitySeverityCount           harness.ActionID = "vulnerability.severity_count"
	actionVulnerabilityList                    harness.ActionID = "vulnerability.list"
	actionVulnerabilityGroupList               harness.ActionID = "vulnerability.group_list"
	actionVulnerabilityInstanceList            harness.ActionID = "vulnerability.instance_list"
	actionVulnerabilityGroupSeverityCount      harness.ActionID = "vulnerability.group_severity_count"
	actionVulnerabilityInstanceSeverityCount   harness.ActionID = "vulnerability.instance_severity_count"
	actionVulnerabilityPipelineSecuritySummary harness.ActionID = "vulnerability.pipeline_security_summary"
	actionVulnerabilityGet                     harness.ActionID = "vulnerability.get"
	actionVulnerabilityConfirm                 harness.ActionID = "vulnerability.confirm"
	actionVulnerabilityResolve                 harness.ActionID = "vulnerability.resolve"
	actionVulnerabilityRevert                  harness.ActionID = "vulnerability.revert"
	actionVulnerabilityDismiss                 harness.ActionID = "vulnerability.dismiss"

	// The REST routes R-ROUTE's fifth wave reached (issue 1617).
	actionVulnerabilityIssueLinkList         harness.ActionID = "vulnerability.issue_link_list"
	actionVulnerabilityIssueLinkCreate       harness.ActionID = "vulnerability.issue_link_create"
	actionVulnerabilityIssueLinkDelete       harness.ActionID = "vulnerability.issue_link_delete"
	actionVulnerabilityAIDetectionUpdate     harness.ActionID = "vulnerability.ai_detection_update"
	actionVulnerabilityNoteList              harness.ActionID = "vulnerability.note_list"
	actionVulnerabilityNoteGet               harness.ActionID = "vulnerability.note_get"
	actionVulnerabilityNoteCreate            harness.ActionID = "vulnerability.note_create"
	actionVulnerabilityNoteUpdate            harness.ActionID = "vulnerability.note_update"
	actionVulnerabilityNoteDelete            harness.ActionID = "vulnerability.note_delete"
	actionVulnerabilityExportProjectCreate   harness.ActionID = "vulnerability.export_project_create"
	actionVulnerabilityExportGroupCreate     harness.ActionID = "vulnerability.export_group_create"
	actionVulnerabilityExportInstanceCreate  harness.ActionID = "vulnerability.export_instance_create"
	actionVulnerabilityExportGet             harness.ActionID = "vulnerability.export_get"
	actionVulnerabilityExportDownload        harness.ActionID = "vulnerability.export_download"
	actionVulnerabilityArchiveExportCreate   harness.ActionID = "vulnerability.archive_export_create"
	actionVulnerabilityArchiveExportGet      harness.ActionID = "vulnerability.archive_export_get"
	actionVulnerabilityArchiveExportDownload harness.ActionID = "vulnerability.archive_export_download"
	actionVulnerabilityOccurrenceList        harness.ActionID = "vulnerability.occurrence_list"
)

// The Dependency Firewall, whose evaluations are projected under the project
// tool and so carry that domain rather than one of their own.
const (
	actionDependencyFirewallEvaluate      harness.ActionID = "project.dependency_firewall_evaluate"
	actionDependencyFirewallEvaluateCache harness.ActionID = "project.dependency_firewall_evaluate_cache"
)

// Access requests at group scope, approved at Minimal access.
const (
	actionAccessRequestGroup     harness.ActionID = "access.request_group"
	actionAccessRequestListGroup harness.ActionID = "access.request_list_group"
	actionAccessApproveGroup     harness.ActionID = "access.approve_group"
)

// The exchange of the request's credential for a short-lived JWT of one
// modular service, a route only GitLab's EE codebase mounts (issue 1613).
const (
	actionAccessTokenExchange harness.ActionID = "access.token_exchange"
)

// The semantic code search, a search action GitLab serves on Premium and
// Ultimate only.
const (
	actionSearchSemanticCode harness.ActionID = "search.semantic_code"
)

// The container virtual registries of a top-level group, their upstreams,
// the links that order them, their caches and the connection tests.
const (
	actionVRContainerRegistryList           harness.ActionID = "virtual_registry.container_registry_list"
	actionVRContainerRegistryCreate         harness.ActionID = "virtual_registry.container_registry_create"
	actionVRContainerRegistryGet            harness.ActionID = "virtual_registry.container_registry_get"
	actionVRContainerRegistryUpdate         harness.ActionID = "virtual_registry.container_registry_update"
	actionVRContainerRegistryDelete         harness.ActionID = "virtual_registry.container_registry_delete"
	actionVRContainerRegistryPurgeCache     harness.ActionID = "virtual_registry.container_registry_purge_cache"
	actionVRContainerRegistryUpstreamList   harness.ActionID = "virtual_registry.container_registry_upstream_list"
	actionVRContainerRegistryUpstreamAdd    harness.ActionID = "virtual_registry.container_registry_upstream_add"
	actionVRContainerRegistryUpstreamMove   harness.ActionID = "virtual_registry.container_registry_upstream_move"
	actionVRContainerRegistryUpstreamRemove harness.ActionID = "virtual_registry.container_registry_upstream_remove"
	actionVRContainerUpstreamList           harness.ActionID = "virtual_registry.container_upstream_list"
	actionVRContainerUpstreamCreate         harness.ActionID = "virtual_registry.container_upstream_create"
	actionVRContainerUpstreamGet            harness.ActionID = "virtual_registry.container_upstream_get"
	actionVRContainerUpstreamUpdate         harness.ActionID = "virtual_registry.container_upstream_update"
	actionVRContainerUpstreamDelete         harness.ActionID = "virtual_registry.container_upstream_delete"
	actionVRContainerUpstreamPurgeCache     harness.ActionID = "virtual_registry.container_upstream_purge_cache"
	actionVRContainerUpstreamTest           harness.ActionID = "virtual_registry.container_upstream_test"
	actionVRContainerUpstreamTestURL        harness.ActionID = "virtual_registry.container_upstream_test_url"
	actionVRContainerCacheEntryList         harness.ActionID = "virtual_registry.container_cache_entry_list"
	actionVRContainerCacheEntryDelete       harness.ActionID = "virtual_registry.container_cache_entry_delete"
)

// The Maven virtual registries, their remote and local upstreams, their
// caches and the download through a registry.
const (
	actionVRMavenRegistryList           harness.ActionID = "virtual_registry.maven_registry_list"
	actionVRMavenRegistryCreate         harness.ActionID = "virtual_registry.maven_registry_create"
	actionVRMavenRegistryGet            harness.ActionID = "virtual_registry.maven_registry_get"
	actionVRMavenRegistryUpdate         harness.ActionID = "virtual_registry.maven_registry_update"
	actionVRMavenRegistryDelete         harness.ActionID = "virtual_registry.maven_registry_delete"
	actionVRMavenRegistryPurgeCache     harness.ActionID = "virtual_registry.maven_registry_purge_cache"
	actionVRMavenRegistryUpstreamList   harness.ActionID = "virtual_registry.maven_registry_upstream_list"
	actionVRMavenRegistryUpstreamAdd    harness.ActionID = "virtual_registry.maven_registry_upstream_add"
	actionVRMavenRegistryUpstreamMove   harness.ActionID = "virtual_registry.maven_registry_upstream_move"
	actionVRMavenRegistryUpstreamRemove harness.ActionID = "virtual_registry.maven_registry_upstream_remove"
	actionVRMavenUpstreamList           harness.ActionID = "virtual_registry.maven_upstream_list"
	actionVRMavenUpstreamCreate         harness.ActionID = "virtual_registry.maven_upstream_create"
	actionVRMavenUpstreamGet            harness.ActionID = "virtual_registry.maven_upstream_get"
	actionVRMavenUpstreamUpdate         harness.ActionID = "virtual_registry.maven_upstream_update"
	actionVRMavenUpstreamDelete         harness.ActionID = "virtual_registry.maven_upstream_delete"
	actionVRMavenUpstreamPurgeCache     harness.ActionID = "virtual_registry.maven_upstream_purge_cache"
	actionVRMavenUpstreamTest           harness.ActionID = "virtual_registry.maven_upstream_test"
	actionVRMavenUpstreamTestStored     harness.ActionID = "virtual_registry.maven_upstream_test_stored"
	actionVRMavenUpstreamTestURL        harness.ActionID = "virtual_registry.maven_upstream_test_url"
	actionVRMavenLocalUpstreamCreate    harness.ActionID = "virtual_registry.maven_local_upstream_create"
	actionVRMavenLocalUpstreamGet       harness.ActionID = "virtual_registry.maven_local_upstream_get"
	actionVRMavenLocalUpstreamUpdate    harness.ActionID = "virtual_registry.maven_local_upstream_update"
	actionVRMavenLocalUpstreamDelete    harness.ActionID = "virtual_registry.maven_local_upstream_delete"
	actionVRMavenCacheEntryList         harness.ActionID = "virtual_registry.maven_cache_entry_list"
	actionVRMavenCacheEntryDelete       harness.ActionID = "virtual_registry.maven_cache_entry_delete"
	actionVRMavenDownload               harness.ActionID = "virtual_registry.maven_download"
)

// The npm virtual registries, behind a flag off by default.
const (
	actionVRNpmRegistryList           harness.ActionID = "virtual_registry.npm_registry_list"
	actionVRNpmRegistryCreate         harness.ActionID = "virtual_registry.npm_registry_create"
	actionVRNpmRegistryGet            harness.ActionID = "virtual_registry.npm_registry_get"
	actionVRNpmRegistryUpdate         harness.ActionID = "virtual_registry.npm_registry_update"
	actionVRNpmRegistryDelete         harness.ActionID = "virtual_registry.npm_registry_delete"
	actionVRNpmRegistryPurgeCache     harness.ActionID = "virtual_registry.npm_registry_purge_cache"
	actionVRNpmRegistryUpstreamAdd    harness.ActionID = "virtual_registry.npm_registry_upstream_add"
	actionVRNpmRegistryUpstreamMove   harness.ActionID = "virtual_registry.npm_registry_upstream_move"
	actionVRNpmRegistryUpstreamRemove harness.ActionID = "virtual_registry.npm_registry_upstream_remove"
	actionVRNpmCacheEntryList         harness.ActionID = "virtual_registry.npm_cache_entry_list"
	actionVRNpmCacheEntryDelete       harness.ActionID = "virtual_registry.npm_cache_entry_delete"
)

// The group's virtual registry cleanup policy.
const (
	actionVRCleanupPolicyGet    harness.ActionID = "virtual_registry.cleanup_policy_get"
	actionVRCleanupPolicyCreate harness.ActionID = "virtual_registry.cleanup_policy_create"
	actionVRCleanupPolicyUpdate harness.ActionID = "virtual_registry.cleanup_policy_update"
	actionVRCleanupPolicyDelete harness.ActionID = "virtual_registry.cleanup_policy_delete"
)

// The two downloads of the dependency proxy for packages, which GitLab's
// EE codebase mounts behind a Premium licensed feature.
const (
	actionDependencyProxyMavenDownload harness.ActionID = "package.dependency_proxy_maven_download"
	actionDependencyProxyNpmDownload   harness.ActionID = "package.dependency_proxy_npm_download"
)

// GitLab Duo (issue 1619): the Duo Agent Platform's flows, Duo Chat, the Git
// command helper, Code Suggestions and an external agent's sessions.
const (
	actionDuoWorkflowCreate          harness.ActionID = "duo.workflow_create"
	actionDuoWorkflowRestart         harness.ActionID = "duo.workflow_restart"
	actionDuoWorkflowResume          harness.ActionID = "duo.workflow_resume"
	actionDuoWorkflowTrace           harness.ActionID = "duo.workflow_trace"
	actionDuoWorkflowToolList        harness.ActionID = "duo.workflow_tool_list"
	actionDuoWorkflowAgentPrivileges harness.ActionID = "duo.workflow_agent_privilege_list"
	actionDuoSessionFileUpload       harness.ActionID = "duo.workflow_session_file_upload"
	actionDuoSessionFileGet          harness.ActionID = "duo.workflow_session_file_get"
	actionDuoSessionFileDownload     harness.ActionID = "duo.workflow_session_file_download"
	actionDuoChatCompletion          harness.ActionID = "duo.chat_completion"
	actionDuoGitCommand              harness.ActionID = "duo.git_command"
	actionDuoCodeCompletion          harness.ActionID = "duo.code_completion"
	actionDuoCodeSuggestionsEnabled  harness.ActionID = "duo.code_suggestions_enabled"
	actionDuoAgentIdentityRegister   harness.ActionID = "duo.agent_identity_register"
	actionDuoAgentSessionCreate      harness.ActionID = "duo.agent_session_create"
	actionDuoAgentSessionList        harness.ActionID = "duo.agent_session_list"
	actionDuoAgentSessionComplete    harness.ActionID = "duo.agent_session_complete"
	actionDuoAgentAuditEventCreate   harness.ActionID = "duo.agent_audit_event_create"
)
