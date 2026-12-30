// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// unmodeled_params.go holds the params of the group routes client-go's option
// structs have no field for: the settings a group create and update take, the
// ones of the update alone, what a hook records and which GitLab Duo events
// it gets, and the filters of the member and project lists. Each is sent with
// toolutil.SendUnmodeledParams and held by a wait of the params audit until
// client-go models it.

package groups

import (
	"fmt"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// SharedSettingsInput holds the group settings POST /groups and PUT
// /groups/:id both take and apply, embedded in [CreateInput] and
// [UpdateInput].
//
// The create declares four more it never applies, which [UpdateInput] alone
// offers: Groups::CreateService deletes foundational_agents_statuses, assigns
// show_diff_preview_in_email and model_prompt_cache_enabled to a group that
// has no namespace settings yet, and hands amazon_q_auto_review_enabled to a
// Group with no such attribute.
type SharedSettingsInput struct {
	DuoAutoModeAvailability                string `json:"duo_auto_mode_availability,omitempty"                 build:"ee" jsonschema:"Whether GitLab Duo auto mode is available: default_on or default_off, which a subgroup and a project can change, or never_on, which turns it off for all of them. GitLab drops it where the group has no GitLab Duo"`
	DuoCodeSuggestionsAvailability         *bool  `json:"duo_code_suggestions_availability,omitempty"          build:"ee" jsonschema:"GitLab Duo Code Suggestions. true turns it on and lets a subgroup and a project change it, false turns it off for all of them. GitLab drops it where the group has no GitLab Duo, and where a parent group or the instance enforces it"`
	DuoCustomAgentsAvailability            *bool  `json:"duo_custom_agents_availability,omitempty"             build:"ee" jsonschema:"GitLab Duo custom agents. true and false act as in duo_code_suggestions_availability"`
	DuoCustomFlowsAvailability             *bool  `json:"duo_custom_flows_availability,omitempty"              build:"ee" jsonschema:"GitLab Duo custom flows. true and false act as in duo_code_suggestions_availability"`
	DuoExternalAgentsAvailability          *bool  `json:"duo_external_agents_availability,omitempty"           build:"ee" jsonschema:"GitLab Duo external agents. true and false act as in duo_code_suggestions_availability"`
	DuoFoundationalFlowsAvailability       *bool  `json:"duo_foundational_flows_availability,omitempty"        build:"ee" jsonschema:"The flows GitLab ships, such as Code Review. true and false act as in duo_code_suggestions_availability"`
	DuoScheduledAutomationsAvailability    *bool  `json:"duo_scheduled_automations_availability,omitempty"     build:"ee" jsonschema:"GitLab Duo flows that run on a schedule. true and false act as in duo_code_suggestions_availability"`
	ToolApprovalForSessionAvailability     string `json:"tool_approval_for_session_availability,omitempty"     build:"ee" jsonschema:"Whether a user may approve a tool of a GitLab Duo session once for the whole session: default_on or default_off, which a subgroup and a project can change, or never_on, which turns it off for all of them. GitLab drops it where the group has no GitLab Duo"`
	ResourceAccessTokenNotifyInherited     *bool  `json:"resource_access_token_notify_inherited,omitempty"     jsonschema:"Send the expiry notices of the group's and its projects' access tokens to inherited members too, not to direct members alone"`
	LockResourceAccessTokenNotifyInherited *bool  `json:"lock_resource_access_token_notify_inherited,omitempty" jsonschema:"Enforce resource_access_token_notify_inherited for every subgroup"`
}

// LDAPLinkInput holds the LDAP group link POST /groups creates with the
// group. PUT /groups/:id declares the same two and fails an edit that carries
// either, since a group only reads them, so [UpdateInput] has neither.
type LDAPLinkInput struct {
	LDAPCN     string `json:"ldap_cn,omitempty"     tier:"premium" jsonschema:"Common name (CN) of the LDAP group to link to the new group, on the instance's first LDAP server. Send it with ldap_access. For a link by filter or on another server, use group.ldap_link_add once the group exists (Premium/Ultimate)"`
	LDAPAccess *int   `json:"ldap_access,omitempty" tier:"premium" jsonschema:"Access level the members of ldap_cn get (5=Minimal access, 10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner). Send it with ldap_cn (Premium/Ultimate)"`
}

// FoundationalAgentStatusInput turns one of the agents GitLab ships on or
// off.
type FoundationalAgentStatusInput struct {
	Reference string `json:"reference" jsonschema:"Reference of the agent, such as duo_planner, security_analyst_agent, analytics_agent or ci_expert_agent,required"`
	Enabled   *bool  `json:"enabled"   jsonschema:"Whether the agent is on,required"`
}

// DuoNamespaceAccessRuleInput says which GitLab Duo features the direct
// members of one subgroup, or everybody, may use.
type DuoNamespaceAccessRuleInput struct {
	ThroughNamespaceID *int64   `json:"through_namespace_id,omitempty" jsonschema:"ID of the direct subgroup whose direct members the rule is for. Omit it for the default rule, which is for everybody. GitLab drops a rule for a group that is not a direct subgroup"`
	Features           []string `json:"features"                       jsonschema:"Features the rule allows: duo_classic, duo_agent_platform. Name at least one. While a rule stands, whoever no rule names may use none,required"`
}

// UpdateSettingsInput holds the settings of PUT /groups/:id alone, embedded
// in [UpdateInput].
type UpdateSettingsInput struct {
	ShowDiffPreviewInEmail *bool `json:"show_diff_preview_in_email,omitempty" jsonschema:"Include the diff in merge request notification emails. false turns it off for every subgroup and project"`

	AmazonQAutoReviewEnabled      *bool                          `json:"amazon_q_auto_review_enabled,omitempty"      build:"ee" jsonschema:"Review merge requests with Amazon Q. GitLab reads it only on an instance connected to Amazon Q, in a group whose duo_availability is default_on or always_on"`
	AutoDuoCodeReviewEnabled      *bool                          `json:"auto_duo_code_review_enabled,omitempty"      build:"ee" jsonschema:"Have GitLab Duo review every new merge request. GitLab drops it unless the group has GitLab Duo Enterprise or the code review flow turned on"`
	DuoCodeReviewDecisions        *bool                          `json:"duo_code_review_decisions_enabled,omitempty" build:"ee" jsonschema:"Let GitLab Duo approve merge requests and request changes on them. Beta: GitLab drops it unless the group has GitLab Duo code review and its top-level group has beta flows turned on"`
	DuoCodeReviewLevelAllowed     *bool                          `json:"duo_code_review_level_allowed,omitempty"     build:"ee" jsonschema:"Allow Standard reviews, deeper than Lite ones. Beta: GitLab drops it unless the top-level group has beta flows turned on"`
	DuoCodeReviewDefaultLevel     string                         `json:"duo_code_review_default_level,omitempty"     build:"ee" jsonschema:"Review level used when none is asked for: lite or standard. GitLab saves standard as lite while duo_code_review_level_allowed is false. Beta, as that one"`
	DuoCoreFeaturesEnabled        *bool                          `json:"duo_core_features_enabled,omitempty"         build:"ee" jsonschema:"Turn GitLab Duo Core on. Top-level groups only: GitLab refuses it on a subgroup. GitLab drops it where the group has no GitLab Duo"`
	ModelPromptCacheEnabled       *bool                          `json:"model_prompt_cache_enabled,omitempty"        build:"ee" jsonschema:"Let the model provider cache GitLab Duo prompts. GitLab drops it where the group has no GitLab Duo"`
	DuoTemplateProjectID          toolutil.Nullable[int64]       `json:"duo_template_project_id,omitzero"            build:"ee" jsonschema:"ID of a project of this group or a subgroup whose custom instructions GitLab Duo Code Review follows in every project of the group. Pass null to remove it. GitLab drops it where the group has no GitLab Duo. Omit the field to leave it untouched"`
	EnabledFoundationalFlows      []string                       `json:"enabled_foundational_flows,omitempty"        build:"ee" jsonschema:"References of the GitLab-shipped flows that stay on, such as code_review/v1, developer/v1, fix_pipeline/v1 or sast_fp_detection/v1. Set it on the top-level group, whose selection its subgroups follow. Replaces the whole selection, and [] turns every flow off. GitLab drops a reference it does not know, and the whole field where the group has no GitLab Duo. Omit the field to leave the selection untouched"`
	CreateCodeReviewFlowConsent   *bool                          `json:"create_code_review_flow_consent,omitempty"   build:"ee" jsonschema:"Record the group's consent to route code reviews through the code review flow, for a top-level group with GitLab Duo Enterprise. Send it with an enabled_foundational_flows that names code_review/v1"`
	FoundationalAgentsStatuses    []FoundationalAgentStatusInput `json:"foundational_agents_statuses,omitempty"      build:"ee" jsonschema:"Which GitLab-shipped agents are on, for a top-level group. Replaces every stored status: an agent left out goes back to the group's default, and [] sends all of them there. GitLab drops it where the group has no GitLab Duo. Omit the field to leave them untouched"`
	DuoNamespaceAccessRules       []DuoNamespaceAccessRuleInput  `json:"duo_namespace_access_rules,omitempty"        build:"ee" jsonschema:"Who may use which GitLab Duo features, for a top-level group on GitLab.com. Replaces every rule, and [] removes them, so everybody may use all. Omit the field to leave them untouched"`
	GovernanceDuoDashboard        *bool                          `json:"ai_governance_dap_dashboard_enabled,omitempty"                  tier:"premium" jsonschema:"Turn on the AI Governance dashboard for GitLab Duo Agent Platform (Premium/Ultimate). It takes effect only while ai_governance_enabled is on. From GitLab 19.7, and dropped while the group's AI Governance settings page is not turned on"`
	LockGovernanceDuoDashboard    *bool                          `json:"lock_ai_governance_dap_dashboard_enabled,omitempty"             tier:"premium" jsonschema:"Enforce ai_governance_dap_dashboard_enabled for every subgroup and project (Premium/Ultimate)"`
	GovernanceAgentsDashboard     *bool                          `json:"ai_governance_external_agents_dashboard_enabled,omitempty"      tier:"premium" jsonschema:"Turn on the AI Governance dashboard for external agents (Premium/Ultimate). Applies as ai_governance_dap_dashboard_enabled does"`
	LockGovernanceAgentsDashboard *bool                          `json:"lock_ai_governance_external_agents_dashboard_enabled,omitempty" tier:"premium" jsonschema:"Enforce ai_governance_external_agents_dashboard_enabled for every subgroup and project (Premium/Ultimate)"`
	GovernanceMCPAuditing         *bool                          `json:"ai_governance_mcp_auditing_enabled,omitempty"                   tier:"premium" jsonschema:"Turn on the auditing of MCP calls (Premium/Ultimate). Applies as ai_governance_dap_dashboard_enabled does"`
	LockGovernanceMCPAuditing     *bool                          `json:"lock_ai_governance_mcp_auditing_enabled,omitempty"              tier:"premium" jsonschema:"Enforce ai_governance_mcp_auditing_enabled for every subgroup and project (Premium/Ultimate)"`
}

// AddHookDeliveryInput holds what a new group hook records and which GitLab
// Duo events it gets, embedded in [AddHookInput].
type AddHookDeliveryInput struct {
	DuoFlowCallbackEnabled  *bool `json:"duo_flow_callback_enabled,omitempty" jsonschema:"Deliver the events of the GitLab Duo flows that name this webhook as their callback. false when omitted. From GitLab 19.4, and true is refused where the group has no such callbacks"`
	LogSuccessfulDeliveries *bool `json:"log_successful_deliveries,omitempty" jsonschema:"Record successful deliveries in the hook's recent events. false when omitted. From GitLab 19.7, and an older instance ignores it"`
	LogFailedDeliveries     *bool `json:"log_failed_deliveries,omitempty"     jsonschema:"Record failed deliveries in the hook's recent events. true when omitted. From GitLab 19.7, and an older instance ignores it"`
}

// EditHookDeliveryInput holds the same settings for an existing hook,
// embedded in [EditHookInput]. Its descriptions say what an instance without
// a setting answers to an edit that sends nothing else: it drops the param,
// which leaves an edit with no parameters, a 400.
type EditHookDeliveryInput struct {
	DuoFlowCallbackEnabled  *bool `json:"duo_flow_callback_enabled,omitempty" jsonschema:"Deliver the events of the GitLab Duo flows that name this webhook as their callback. From GitLab 19.4, and true is refused where the group has no such callbacks. An older instance ignores it beside other fields, and refuses an edit that sends nothing else"`
	LogSuccessfulDeliveries *bool `json:"log_successful_deliveries,omitempty" jsonschema:"Record successful deliveries in the hook's recent events. From GitLab 19.7. An older instance ignores it beside other fields, and refuses an edit that sends nothing else"`
	LogFailedDeliveries     *bool `json:"log_failed_deliveries,omitempty"     jsonschema:"Record failed deliveries in the hook's recent events. From GitLab 19.7. An older instance ignores it beside other fields, and refuses an edit that sends nothing else"`
}

// sharedSettings are the params of [SharedSettingsInput], each sent only when
// the caller gave it.
func sharedSettings(input SharedSettingsInput) toolutil.UnmodeledParams {
	return toolutil.UnmodeledParams{
		"duo_auto_mode_availability":                  input.DuoAutoModeAvailability,
		"duo_code_suggestions_availability":           input.DuoCodeSuggestionsAvailability,
		"duo_custom_agents_availability":              input.DuoCustomAgentsAvailability,
		"duo_custom_flows_availability":               input.DuoCustomFlowsAvailability,
		"duo_external_agents_availability":            input.DuoExternalAgentsAvailability,
		"duo_foundational_flows_availability":         input.DuoFoundationalFlowsAvailability,
		"duo_scheduled_automations_availability":      input.DuoScheduledAutomationsAvailability,
		"tool_approval_for_session_availability":      input.ToolApprovalForSessionAvailability,
		"resource_access_token_notify_inherited":      input.ResourceAccessTokenNotifyInherited,
		"lock_resource_access_token_notify_inherited": input.LockResourceAccessTokenNotifyInherited,
	}
}

// ldapLink are the params of [LDAPLinkInput], refused when one is given
// without the other, which GitLab answers with a 400.
func ldapLink(op string, input LDAPLinkInput) (toolutil.UnmodeledParams, error) {
	if (input.LDAPCN == "") != (input.LDAPAccess == nil) {
		return nil, fmt.Errorf("%s: ldap_cn and ldap_access go together. Send both to link the new group to an LDAP group, or neither", op)
	}
	return toolutil.UnmodeledParams{"ldap_cn": input.LDAPCN, "ldap_access": input.LDAPAccess}, nil
}

// updateSettings are the params of [UpdateSettingsInput], each sent only when
// the caller gave it.
func updateSettings(input UpdateSettingsInput) toolutil.UnmodeledParams {
	return toolutil.UnmodeledParams{
		"show_diff_preview_in_email":                           input.ShowDiffPreviewInEmail,
		"amazon_q_auto_review_enabled":                         input.AmazonQAutoReviewEnabled,
		"auto_duo_code_review_enabled":                         input.AutoDuoCodeReviewEnabled,
		"duo_code_review_decisions_enabled":                    input.DuoCodeReviewDecisions,
		"duo_code_review_level_allowed":                        input.DuoCodeReviewLevelAllowed,
		"duo_code_review_default_level":                        input.DuoCodeReviewDefaultLevel,
		"duo_core_features_enabled":                            input.DuoCoreFeaturesEnabled,
		"model_prompt_cache_enabled":                           input.ModelPromptCacheEnabled,
		"duo_template_project_id":                              input.DuoTemplateProjectID,
		"enabled_foundational_flows":                           input.EnabledFoundationalFlows,
		"create_code_review_flow_consent":                      input.CreateCodeReviewFlowConsent,
		"foundational_agents_statuses":                         input.FoundationalAgentsStatuses,
		"duo_namespace_access_rules":                           accessRules(input.DuoNamespaceAccessRules),
		"ai_governance_dap_dashboard_enabled":                  input.GovernanceDuoDashboard,
		"lock_ai_governance_dap_dashboard_enabled":             input.LockGovernanceDuoDashboard,
		"ai_governance_external_agents_dashboard_enabled":      input.GovernanceAgentsDashboard,
		"lock_ai_governance_external_agents_dashboard_enabled": input.LockGovernanceAgentsDashboard,
		"ai_governance_mcp_auditing_enabled":                   input.GovernanceMCPAuditing,
		"lock_ai_governance_mcp_auditing_enabled":              input.LockGovernanceMCPAuditing,
	}
}

// checkUpdateSettings refuses under op the settings GitLab would take without
// doing what they ask: a consent with no flow selection beside it, which it
// skips, a list entry without the value that says what it does, and an access
// rule for the subgroup 0, which there is none of: read as one left out, it
// would be a rule for everybody.
func checkUpdateSettings(op string, input UpdateSettingsInput) error {
	if input.CreateCodeReviewFlowConsent != nil && input.EnabledFoundationalFlows == nil {
		return fmt.Errorf("%s: create_code_review_flow_consent is read only beside enabled_foundational_flows. Send the whole flow selection with it, code_review/v1 included", op)
	}
	for i, status := range input.FoundationalAgentsStatuses {
		if status.Reference == "" || status.Enabled == nil {
			return fmt.Errorf("%s: foundational_agents_statuses[%d] needs both reference and enabled. Leave an agent out to send it back to the default", op, i)
		}
	}
	for i, rule := range input.DuoNamespaceAccessRules {
		if len(rule.Features) == 0 {
			return fmt.Errorf("%s: duo_namespace_access_rules[%d] names no feature, and GitLab drops such a rule. Leave the rule out: while another rule stands, whoever no rule names may use no feature", op, i)
		}
		if id := rule.ThroughNamespaceID; id != nil && *id == 0 {
			return fmt.Errorf("%s: duo_namespace_access_rules[%d] has through_namespace_id 0, which is no subgroup, and GitLab drops such a rule. Send the ID of a direct subgroup, or leave through_namespace_id out for the default rule, which is for everybody", op, i)
		}
	}
	return nil
}

// sentAccessRule is one entry of duo_namespace_access_rules as GitLab reads
// it, the subgroup in an object of its own.
type sentAccessRule struct {
	ThroughNamespace *sentThroughNamespace `json:"through_namespace,omitempty"`
	Features         []string              `json:"features"`
}

// sentThroughNamespace names the subgroup of a rule.
type sentThroughNamespace struct {
	ID int64 `json:"id"`
}

// accessRules puts the rules in the form GitLab reads, keeping rules the
// caller left out apart from an empty list, which removes them.
func accessRules(rules []DuoNamespaceAccessRuleInput) []sentAccessRule {
	if rules == nil {
		return nil
	}
	sent := make([]sentAccessRule, len(rules))
	for i, rule := range rules {
		sent[i].Features = rule.Features
		if id := rule.ThroughNamespaceID; id != nil {
			sent[i].ThroughNamespace = &sentThroughNamespace{ID: *id}
		}
	}
	return sent
}

// hookDelivery are the params an add and an edit of a hook send beside
// client-go's options, each only when the caller gave it.
func hookDelivery(duoFlowCallback, logSuccessful, logFailed *bool) toolutil.UnmodeledParams {
	return toolutil.UnmodeledParams{
		"duo_flow_callback_enabled": duoFlowCallback,
		"log_successful_deliveries": logSuccessful,
		"log_failed_deliveries":     logFailed,
	}
}

// sharedSettingsOverrides close the values of the [SharedSettingsInput]
// settings GitLab takes one of three words for.
func sharedSettingsOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		toolutil.SchemaEnumOverride("duo_auto_mode_availability", "default_on", "default_off", "never_on"),
		toolutil.SchemaEnumOverride("tool_approval_for_session_availability", "default_on", "default_off", "never_on"),
	}
}

// createSettingsOverrides close the values of what group.create sends beside
// client-go's options.
func createSettingsOverrides() []toolutil.InputSchemaOverride {
	return append(sharedSettingsOverrides(), toolutil.LDAPGroupLinkAccessLevels.SchemaOverride("ldap_access"))
}

// updateSettingsOverrides close the values of what group.update sends beside
// client-go's options.
func updateSettingsOverrides() []toolutil.InputSchemaOverride {
	return append(sharedSettingsOverrides(),
		toolutil.SchemaEnumOverride("duo_code_review_default_level", "lite", "standard"),
		toolutil.SchemaItemsOverride("duo_namespace_access_rules.features", map[string]any{
			"enum": []any{"duo_classic", "duo_agent_platform"},
		}),
	)
}
