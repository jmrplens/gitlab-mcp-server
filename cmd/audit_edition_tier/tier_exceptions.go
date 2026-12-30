// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

// tierException records the doc-grounded expected tier for an action whose
// owner-domain doc page does not, by itself, imply that tier. Two situations
// produce these:
//
//   - cross-page endpoints: the action is owned by one package (mapped to one
//     doc page) but its REST endpoint is documented on a different page with a
//     different tier (e.g. project push rules live in the Free-badged
//     projects.md owner domain but are documented on the Premium push-rules
//     page);
//   - per-section overrides: the doc page default differs from a specific
//     endpoint's tier (e.g. merge_request_approvals.md is page-Premium but the
//     basic approval-state endpoints are Free);
//   - live-verified corrections: the doc text misstates the tier and a check
//     against a real instance settled it (e.g. merge_request.approval_state).
//
// Each entry is the audited, intended tier. The auditor treats a matching
// action as correct; a divergence from the entry would surface as a mismatch.
type tierException struct {
	tier   tier
	reason string
}

// acceptedTierExceptions maps canonical action IDs to their audited tier and a
// rationale citing the real doc page/section.
const (
	docMRApprovalsPremium   = "merge_request_approvals.md = Premium"
	docProjPushRulesPremium = "project_push_rules.md = Premium"
	docGrpPushRulesPremium  = "group_push_rules.md = Premium"
	docTargetBranchPremium  = "target branch rules = Premium"
	docPullMirrorPremium    = "project_pull_mirroring.md = Premium"
	docBillableMembersPrem  = "billable members = Premium"

	docMRApprovalRulesPremium = "merge_request_approvals.md per-MR approval-rule sections = Premium override"

	docIncidentMetricImagesPremium = "incident metric images: mounted only by ee/lib/ee/api/issues.rb (404 on CE) and gated on incident_metric_upload, a PREMIUM_FEATURES entry"

	docDependencyProxyPackagesPremium = "dependency proxy for packages: mounted only by ee/lib/api/dependency_proxy/packages (404 on CE) and gated on dependency_proxy_for_packages, a PREMIUM_FEATURES entry"

	docGroupWorkItemPremium   = "the work item REST API is hidden and no doc/api page grades it: a group's work items are epics, a Premium feature, so every list of a group's work item is Premium" //#nosec G101 -- the rationale of a tier, not a credential
	docWorkItemFeatureFlagsEE = "the work item feature flag lists are mounted only by ee/lib/api/work_items/feature_flags.rb (404 on CE), and linking a feature flag to an issue is Premium"

	docDuoEERoute        = "a GitLab Duo route mounted only by GitLab's EE codebase (ee/lib/api/chat.rb, ee/lib/api/code_suggestions.rb, ee/lib/api/ai/llm/git_command.rb): 404 on CE, and GitLab Duo needs Premium or Ultimate"
	docDuoExternalAgents = "the external agent routes are mounted only by ee/lib/api/ai/external_agents/ and declare route_setting :tier, :premium, behind the ai_catalog licensed feature: 404 on CE"

	docEpicReactionsPremium   = "reactions on an epic and its notes: emoji_reactions.md is page-Free and marks no epic route, while epics are a PREMIUM_FEATURES entry"
	docEpicStateEventsPremium = "epic state events: resource_state_events.md is page-Free and marks no epic route, while epics are a PREMIUM_FEATURES entry"

	docApprovalSettingsPremium = "the private project approval settings API, on no doc/api page, is mounted only by ee/lib/api/project_approval_settings.rb with route_setting :tier, :premium: 404 on CE"

	docLDAPOverridePremium = "the LDAP override of a group member is mounted only by ee/lib/ee/api/members.rb (404 on CE), and the override applies to a member LDAP group sync added, which ldap_group_sync, a Premium feature, runs"

	docAuditStreamGroup    = "doc/api/graphql/audit_event_streaming_groups.md = Ultimate"
	docAuditStreamInstance = "doc/api/graphql/audit_event_streaming_instances.md = Ultimate"
)

var acceptedTierExceptions = map[string]tierException{
	// merge_request_approvals.md is page-Free with Premium section overrides:
	// the basic per-MR approval STATE endpoints are Free; approval RULES are
	// Premium (each rule section carries its own Premium badge).
	"merge_request.approval_config": {tierFree, "basic approval state (GET /approvals) is Free; only approval rules are Premium per merge_request_approvals.md"},
	"merge_request.approval_reset":  {tierFree, "reset approvals is a basic approval-state mutation, Free per merge_request_approvals.md"},

	// Per-MR approval rules — merge_request_approvals.md 'Approval rules for a
	// merge request' subsections each carry a Premium override badge.
	"merge_request.approval_rules":       {tierPremium, docMRApprovalRulesPremium},
	"merge_request.approval_rule_create": {tierPremium, docMRApprovalRulesPremium},
	"merge_request.approval_rule_update": {tierPremium, docMRApprovalRulesPremium},
	"merge_request.approval_rule_delete": {tierPremium, docMRApprovalRulesPremium},
	"merge_request.approval_rule_get":    {tierPremium, docMRApprovalRulesPremium},

	// The approval settings of one merge request and the deprecated write of
	// its approvals are documented on no doc/api page and mounted only by
	// GitLab's EE codebase, so a CE instance answers 404 for both. The rules
	// the settings render are the Premium per-MR approval rules.
	"merge_request.approval_settings_mr_get":      {tierPremium, "GET .../approval_settings renders the per-MR approval rules (merge_request_approvals.md Premium override) and only the EE codebase mounts it: 404 on CE"},
	"merge_request.legacy_approvals_required_set": {tierPremium, "POST .../approvals, deprecated in 16.0 and dropped from merge_request_approvals.md, is mounted only by the EE codebase: 404 on CE"},

	// Per-MR approval state — merge_request_approvals.md lists 'Retrieve
	// approval state for a merge request' among its Free endpoints, but live
	// behavior contradicts that text: GitLab 19.0.1 CE returns 404 for
	// GET /projects/:id/merge_requests/:iid/approval_state while the sibling
	// /approvals endpoint returns 200 (verified 2026-07-07). Live behavior
	// wins over the misleading doc listing, so the Premium label stands.
	"merge_request.approval_state": {tierPremium, "live-verified Premium: 404 on GitLab 19.0.1 CE (verified 2026-07-07) despite merge_request_approvals.md listing approval_state as Free"},

	// Project push rules — owned by the projects package (projects.md = Free) but
	// documented on the Premium project push-rules page.
	"project.push_rule_get":    {tierPremium, docProjPushRulesPremium},
	"project.push_rule_add":    {tierPremium, docProjPushRulesPremium},
	"project.push_rule_edit":   {tierPremium, docProjPushRulesPremium},
	"project.push_rule_delete": {tierPremium, docProjPushRulesPremium},

	// Project-level approval configuration/rules — documented on the Premium
	// merge_request_approvals page, not on projects.md.
	"project.approval_config_get":    {tierPremium, docMRApprovalsPremium},
	"project.approval_config_change": {tierPremium, docMRApprovalsPremium},
	"project.approval_rule_list":     {tierPremium, docMRApprovalsPremium},
	"project.approval_rule_get":      {tierPremium, docMRApprovalsPremium},
	"project.approval_rule_create":   {tierPremium, docMRApprovalsPremium},
	"project.approval_rule_update":   {tierPremium, docMRApprovalsPremium},
	"project.approval_rule_delete":   {tierPremium, docMRApprovalsPremium},

	// The private API behind the approval settings page of a project, which no
	// doc/api page documents.
	"project.approval_setting_get":         {tierPremium, docApprovalSettingsPremium},
	"project.approval_setting_rule_create": {tierPremium, docApprovalSettingsPremium},
	"project.approval_setting_rule_update": {tierPremium, docApprovalSettingsPremium},
	"project.approval_setting_rule_delete": {tierPremium, docApprovalSettingsPremium},

	// Pull mirroring — documented on the Premium project_pull_mirroring page,
	// distinct from the Free remote_mirrors (push) page.
	"project.pull_mirror_get":       {tierPremium, docPullMirrorPremium},
	"project.pull_mirror_configure": {tierPremium, docPullMirrorPremium},
	"project.start_mirroring":       {tierPremium, docPullMirrorPremium},

	// Target branch rules — Premium, documented separately (GraphQL-backed).
	"project.target_branch_rule_list":   {tierPremium, docTargetBranchPremium},
	"project.target_branch_rule_create": {tierPremium, docTargetBranchPremium},
	"project.target_branch_rule_delete": {tierPremium, docTargetBranchPremium},

	// Group push rules — group_push_rules.md = Premium (groups.md is Free).
	"group.push_rule_get":    {tierPremium, docGrpPushRulesPremium},
	"group.push_rule_add":    {tierPremium, docGrpPushRulesPremium},
	"group.push_rule_edit":   {tierPremium, docGrpPushRulesPremium},
	"group.push_rule_delete": {tierPremium, docGrpPushRulesPremium},

	// Group billable members & provisioned users — Premium/Ultimate billing
	// endpoints documented under members/billing, not on groups.md.
	"group.group_billable_members_list":            {tierPremium, docBillableMembersPrem},
	"group.group_billable_member_memberships_list": {tierPremium, docBillableMembersPrem},
	"group.group_billable_member_remove":           {tierPremium, docBillableMembersPrem},
	"group.list_provisioned_users":                 {tierPremium, "provisioned users = Premium"},

	// The LDAP override of a group member: group_members.md is page-Free and
	// marks neither section.
	"group.group_member_override_set":    {tierPremium, docLDAPOverridePremium},
	"group.group_member_override_remove": {tierPremium, docLDAPOverridePremium},

	// Deployment approval, the same split on deployments.md: the page is Free
	// and the 'Approve or reject a deployment' section is Premium, Ultimate,
	// the route GitLab mounts only from ee/lib/ee/api/deployments.rb.
	"environment.deployment_approve_or_reject": {tierPremium, "deployments.md 'Approve or reject a deployment' section = Premium override"},

	// Group issue board create/delete — group_boards.md page is Free but the
	// create/delete sections are Premium-overridden. The delete was missing
	// here while its action was tagged Free, so the auditor and the catalog
	// agreed with each other and not with the page.
	"group.group_board_create": {tierPremium, "group_boards.md 'Create' section = Premium override"},
	"group.group_board_delete": {tierPremium, "group_boards.md 'Delete' section = Premium override"},

	// Group milestone burndown events — group_milestones.md page is Free but the
	// burndown-chart-events section carries a Premium override badge.
	"group.group_milestone_burndown": {tierPremium, "group_milestones.md 'burndown chart events' section = Premium override"},
	// Project milestone burndown events, the same split on milestones.md: the
	// page is Free and the burndown chart events section is Premium, Ultimate.
	"project.milestone_burndown": {tierPremium, "milestones.md 'burndown chart events' section = Premium override"},
	// Release evidence collection, the same split on releases/_index.md: the
	// page is Free and the 'Collect release evidence' section is Premium,
	// Ultimate, the route GitLab mounts only from ee/lib/ee/api/releases.rb.
	"release.evidence_create": {tierPremium, "releases/_index.md 'Collect release evidence' section = Premium override"},

	// Epic resource label events — owned via resourceevents (resource_label_events.md
	// = Free) but epic-scoped events are Premium (epics are Premium).
	"group.event_epic_label_get":  {tierPremium, "epic label events = Premium (epics)"},
	"group.event_epic_label_list": {tierPremium, "epic label events = Premium (epics)"},

	// Epic state events and the reactions on an epic and its notes, the same
	// split on pages that mark no epic route.
	"group.event_epic_state_get":   {tierPremium, docEpicStateEventsPremium},
	"group.event_epic_state_list":  {tierPremium, docEpicStateEventsPremium},
	"group.emoji_epic_list":        {tierPremium, docEpicReactionsPremium},
	"group.emoji_epic_get":         {tierPremium, docEpicReactionsPremium},
	"group.emoji_epic_create":      {tierPremium, docEpicReactionsPremium},
	"group.emoji_epic_delete":      {tierPremium, docEpicReactionsPremium},
	"group.emoji_epic_note_list":   {tierPremium, docEpicReactionsPremium},
	"group.emoji_epic_note_get":    {tierPremium, docEpicReactionsPremium},
	"group.emoji_epic_note_create": {tierPremium, docEpicReactionsPremium},
	"group.emoji_epic_note_delete": {tierPremium, docEpicReactionsPremium},

	// Issue iteration & weight resource events — iterations and weight are Premium
	// issue features (issues.md is page-Free).
	"issue.event_issue_iteration_get":  {tierPremium, "issue iterations = Premium"},
	"issue.event_issue_iteration_list": {tierPremium, "issue iterations = Premium"},
	"issue.event_issue_weight_list":    {tierPremium, "issue weight = Premium"},
	"issue.event_issue_weight_get":     {tierPremium, "issue weight = Premium"},

	// An incident's metric images are owned by issues (issues.md = Free), and
	// issues.md's 'Incidents' sections carry no badge of their own. GitLab
	// mounts the four routes only from ee/lib/ee/api/issues.rb, so a CE
	// instance answers 404, and IssuableMetricImage.available_for? reads the
	// incident_metric_upload licensed feature, which
	// GitlabSubscriptions::Features lists under PREMIUM_FEATURES.
	"issue.metric_image_list":   {tierPremium, docIncidentMetricImagesPremium},
	"issue.metric_image_upload": {tierPremium, docIncidentMetricImagesPremium},
	"issue.metric_image_update": {tierPremium, docIncidentMetricImagesPremium},
	"issue.metric_image_delete": {tierPremium, docIncidentMetricImagesPremium},

	// The work item REST API (workitemrelations), hidden in GitLab's
	// documentation: the lists of a group's work item and the feature flag
	// lists at every scope are Premium, the rest Free.
	"issue.group_work_item_award_emoji_list":       {tierPremium, docGroupWorkItemPremium},
	"issue.group_work_item_closing_mr_list":        {tierPremium, docGroupWorkItemPremium},
	"issue.group_work_item_todo_list":              {tierPremium, docGroupWorkItemPremium},
	"issue.group_work_item_email_participant_list": {tierPremium, docGroupWorkItemPremium},
	"issue.group_work_item_feature_flag_list":      {tierPremium, docWorkItemFeatureFlagsEE},
	"issue.group_work_item_linked_item_list":       {tierPremium, docGroupWorkItemPremium},
	"issue.group_work_item_linked_resource_list":   {tierPremium, docGroupWorkItemPremium},
	"issue.group_work_item_related_branch_list":    {tierPremium, docGroupWorkItemPremium},
	"issue.group_work_item_related_mr_list":        {tierPremium, docGroupWorkItemPremium},
	"issue.work_item_feature_flag_list":            {tierPremium, docWorkItemFeatureFlagsEE},
	"issue.namespace_work_item_feature_flag_list":  {tierPremium, docWorkItemFeatureFlagsEE},

	// The two downloads of the dependency proxy for packages are owned by
	// packageformats, which the packages page grades (packages.md = Free).
	// GitLab mounts both routes only from its Enterprise Edition and serves
	// them behind the dependency_proxy_for_packages licensed feature, which
	// GitlabSubscriptions::Features lists under PREMIUM_FEATURES.
	"package.dependency_proxy_maven_download": {tierPremium, docDependencyProxyPackagesPremium},
	"package.dependency_proxy_npm_download":   {tierPremium, docDependencyProxyPackagesPremium},

	// The token exchange is owned by accesstokens (project_access_tokens.md =
	// Free) and documented on no doc/api page: GitLab marks the route an
	// experiment and mounts it only from ee/lib/ee/api/api.rb, so a CE
	// instance answers 404. The route the CE build does not mount is labeled
	// Premium, as merge_request.approval_state is.
	"access.token_exchange": {tierPremium, "POST /token_exchange is mounted only by ee/lib/ee/api/api.rb (API::Authn::TokenExchange, an experiment no doc/api page documents): 404 on CE"},
	// The CI configuration merge request is owned by mergerequests
	// (merge_requests.md = Free) and documented on no doc/api page: GitLab
	// mounts the route only from ee/lib/ee/api/merge_requests.rb, with no
	// licensed feature behind it, so a CE instance answers 404 and the action
	// is labeled Premium on the same terms as the token exchange.
	"merge_request.create_ci_config": {tierPremium, "POST /projects/:id/create_ci_config is mounted only by ee/lib/ee/api/merge_requests.rb (ComplianceManagement::Projects::CreateCiConfigService, no doc/api page documents it): 404 on CE"},

	// Semantic code search: search.md is page-Free but its 'Semantic search'
	// section carries a Premium, Ultimate badge with a GitLab Duo add-on.
	"search.semantic_code": {tierPremium, "search.md 'Semantic search' section = Premium override (GitLab Duo Core, Pro or Enterprise add-on)"},

	// The GitLab Duo actions are owned by duo (duo_agent_platform_flows.md =
	// Premium, Ultimate). The routes that page does not document are each
	// mounted only by GitLab's EE codebase, so a CE instance answers 404:
	// chat.md and code_suggestions.md carry no tier badge at all, the Git
	// command helper and the external agent sessions have no doc/api page,
	// and the external agent routes declare route_setting :tier, :premium.
	"duo.chat_completion":          {tierPremium, docDuoEERoute},
	"duo.git_command":              {tierPremium, docDuoEERoute},
	"duo.code_completion":          {tierPremium, docDuoEERoute},
	"duo.code_suggestions_enabled": {tierPremium, docDuoEERoute},
	"duo.agent_identity_register":  {tierPremium, docDuoExternalAgents},
	"duo.agent_session_create":     {tierPremium, docDuoExternalAgents},
	"duo.agent_session_list":       {tierPremium, docDuoExternalAgents},
	"duo.agent_session_complete":   {tierPremium, docDuoExternalAgents},
	"duo.agent_audit_event_create": {tierPremium, docDuoExternalAgents},

	// The work item discussions are owned by workitemdiscussions, which the
	// discussions page grades (discussions.md = Free). The work item REST API
	// is documented on no doc/api page, and its group route is mounted by CE
	// code (lib/api/work_items/discussions.rb), but a group's work items are
	// epics, which need Premium, so only a Premium instance has a thread for
	// it to resolve, as group.epic_discussion_get is graded.
	"issue.group_work_item_discussion_resolve": {tierPremium, "PUT /groups/:id/-/work_items/:work_item_iid/discussions/:discussion_id is documented on no doc/api page (lib/api/work_items/discussions.rb); a group's work items are epics, which need Premium"},

	// Audit event streaming is owned by auditevents, whose page
	// (audit_events.md = Premium) grades the audit trail alone. Streaming has
	// two GraphQL pages of its own, one per scope, a tier above it.
	"audit_event.stream_list_group":      {tierUltimate, docAuditStreamGroup},
	"audit_event.stream_create_group":    {tierUltimate, docAuditStreamGroup},
	"audit_event.stream_update_group":    {tierUltimate, docAuditStreamGroup},
	"audit_event.stream_delete_group":    {tierUltimate, docAuditStreamGroup},
	"audit_event.stream_list_instance":   {tierUltimate, docAuditStreamInstance},
	"audit_event.stream_create_instance": {tierUltimate, docAuditStreamInstance},
	"audit_event.stream_update_instance": {tierUltimate, docAuditStreamInstance},
	"audit_event.stream_delete_instance": {tierUltimate, docAuditStreamInstance},
	// The filters of a destination are on the same two pages.
	"audit_event.stream_event_allow_add_group":            {tierUltimate, docAuditStreamGroup},
	"audit_event.stream_event_allow_remove_group":         {tierUltimate, docAuditStreamGroup},
	"audit_event.stream_event_deny_add_group":             {tierUltimate, docAuditStreamGroup},
	"audit_event.stream_event_deny_remove_group":          {tierUltimate, docAuditStreamGroup},
	"audit_event.stream_namespace_filter_create_group":    {tierUltimate, docAuditStreamGroup},
	"audit_event.stream_namespace_filter_delete_group":    {tierUltimate, docAuditStreamGroup},
	"audit_event.stream_event_allow_add_instance":         {tierUltimate, docAuditStreamInstance},
	"audit_event.stream_event_allow_remove_instance":      {tierUltimate, docAuditStreamInstance},
	"audit_event.stream_event_deny_add_instance":          {tierUltimate, docAuditStreamInstance},
	"audit_event.stream_event_deny_remove_instance":       {tierUltimate, docAuditStreamInstance},
	"audit_event.stream_namespace_filter_create_instance": {tierUltimate, docAuditStreamInstance},
	"audit_event.stream_namespace_filter_delete_instance": {tierUltimate, docAuditStreamInstance},
}
