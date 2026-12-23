// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// unmodeled_params.go holds the params of the project routes client-go's
// option structs have no field for: settings of a project create and update,
// what an approval rule stores about a report, and what a hook records and
// which GitLab Duo events it gets. Each is sent with
// toolutil.SendUnmodeledParams and held by a wait of the params audit until
// client-go models it.

package projects

import (
	"errors"
	"fmt"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// CreateSettingsInput holds the settings the two project creates take and
// client-go's create options lack, embedded in [CreateInput].
type CreateSettingsInput struct {
	AutoDuoCodeReviewEnabled      *bool `json:"auto_duo_code_review_enabled,omitempty"     jsonschema:"Enable automatic GitLab Duo code review. GitLab keeps it only where the instance's license or GitLab.com offers Duo code review, and drops it elsewhere"`
	DuoRemoteFlowsEnabled         *bool `json:"duo_remote_flows_enabled,omitempty"         tier:"premium"  jsonschema:"Let GitLab Duo flows run in the project's CI/CD (Premium/Ultimate). GitLab drops it where the instance has no GitLab Duo flows"`
	MergeRequestDefaultTargetSelf *bool `json:"mr_default_target_self,omitempty"           jsonschema:"Default merge request target to the project itself. It matters once the project is a fork, so set it on the fork with project.fork or project.update instead"`
	PreventMergeWithoutJiraIssue  *bool `json:"prevent_merge_without_jira_issue,omitempty" tier:"ultimate" jsonschema:"Require an associated Jira issue before merge (Ultimate)"`
	ShowDiffPreviewInEmail        *bool `json:"show_diff_preview_in_email,omitempty"       jsonschema:"Include the diff in merge request notification emails"`
	SPPRepositoryPipelineAccess   *bool `json:"spp_repository_pipeline_access,omitempty"   tier:"ultimate" jsonschema:"Let the pipelines of the projects a security policy project governs read its policy configuration without a membership (Ultimate)"`
}

// UpdateSettingsInput holds the settings PUT /projects/:id takes and
// client-go's edit options lack, embedded in [UpdateInput].
type UpdateSettingsInput struct {
	DuoDependencyBumpBreakingChanges  *bool  `json:"duo_dependency_bump_breaking_changes_enabled,omitempty" tier:"ultimate" jsonschema:"Have GitLab Duo resolve the breaking changes of a dependency bump (Ultimate). GitLab keeps it only where the instance's license carries its AI features, and drops it elsewhere"`
	FallbackApprovalsRequired         *int64 `json:"fallback_approvals_required,omitempty"                  tier:"premium"  jsonschema:"Approvals a merge request needs when no approval rule applies (Premium/Ultimate). Pass 0 to require none. Omit the field to leave it untouched"`
	SecurityPolicyPipelineMustSucceed *bool  `json:"security_policy_pipeline_must_succeed,omitempty"        tier:"ultimate" jsonschema:"Require every security policy pipeline to succeed before a merge request can merge (Ultimate)"`
	ShowDiffPreviewInEmail            *bool  `json:"show_diff_preview_in_email,omitempty"                   jsonschema:"Include the diff in merge request notification emails. The project's group can turn it off for all its projects"`
}

// ApprovalRuleReportInput holds what an approval rule stores about the report
// it reads, embedded in [CreateApprovalRuleInput] and
// [UpdateApprovalRuleInput].
//
// GitLab stores the four security report values on any rule and applies them
// to the scan_finding rules it generates from a merge request approval policy
// alone, which neither route creates or edits, so each description says so.
type ApprovalRuleReportInput struct {
	CoverageMinimumThreshold *float64 `json:"coverage_minimum_threshold,omitempty" jsonschema:"Coverage percentage, 0 to 100, below which a code_coverage rule asks for its approvals, instead of any drop against the target branch. GitLab 19.1 and later store it, and apply it only with the feature flag coverage_minimum_threshold, off by default"`
	Scanners                 []string `json:"scanners,omitempty"                   jsonschema:"Security scanners stored on the rule and shown by project.approval_setting_get. GitLab applies them only to the rules it generates from a merge request approval policy. To act on scan results, write a policy instead"`
	SeverityLevels           []string `json:"severity_levels,omitempty"            jsonschema:"Severity levels stored on the rule. Applied as scanners is"`
	VulnerabilityStates      []string `json:"vulnerability_states,omitempty"       jsonschema:"Vulnerability states stored on the rule. Applied as scanners is"`
	VulnerabilitiesAllowed   *int64   `json:"vulnerabilities_allowed,omitempty"    jsonschema:"Number of vulnerabilities the rule allows, 0 or more. Applied as scanners is"`
}

// AddHookDeliveryInput holds what a new project hook records and which GitLab
// Duo events it gets, embedded in [AddHookInput].
type AddHookDeliveryInput struct {
	DuoFlowCallbackEnabled  *bool `json:"duo_flow_callback_enabled,omitempty" jsonschema:"Deliver the events of the GitLab Duo flows that name this webhook as their callback. false when omitted. From GitLab 19.4, and true is refused where the project has no such callbacks"`
	LogSuccessfulDeliveries *bool `json:"log_successful_deliveries,omitempty" jsonschema:"Record successful deliveries in the hook's recent events. false when omitted. From GitLab 19.7, and an older instance ignores it"`
	LogFailedDeliveries     *bool `json:"log_failed_deliveries,omitempty"     jsonschema:"Record failed deliveries in the hook's recent events. true when omitted. From GitLab 19.7, and an older instance ignores it"`
}

// EditHookDeliveryInput holds the same settings for an existing hook,
// embedded in [EditHookInput]. Its descriptions say what an instance without
// a setting answers to an edit that sends nothing else: it drops the param,
// which leaves an edit with no parameters, a 400.
type EditHookDeliveryInput struct {
	DuoFlowCallbackEnabled  *bool `json:"duo_flow_callback_enabled,omitempty" jsonschema:"Deliver the events of the GitLab Duo flows that name this webhook as their callback. From GitLab 19.4, and true is refused where the project has no such callbacks. An older instance ignores it beside other fields, and refuses an edit that sends nothing else"`
	LogSuccessfulDeliveries *bool `json:"log_successful_deliveries,omitempty" jsonschema:"Record successful deliveries in the hook's recent events. From GitLab 19.7. An older instance ignores it beside other fields, and refuses an edit that sends nothing else"`
	LogFailedDeliveries     *bool `json:"log_failed_deliveries,omitempty"     jsonschema:"Record failed deliveries in the hook's recent events. From GitLab 19.7. An older instance ignores it beside other fields, and refuses an edit that sends nothing else"`
}

// createSettings are the params of [CreateSettingsInput], each sent only when
// the caller gave it.
func createSettings(input CreateSettingsInput) toolutil.UnmodeledParams {
	return toolutil.UnmodeledParams{
		"auto_duo_code_review_enabled":     input.AutoDuoCodeReviewEnabled,
		"duo_remote_flows_enabled":         input.DuoRemoteFlowsEnabled,
		"mr_default_target_self":           input.MergeRequestDefaultTargetSelf,
		"prevent_merge_without_jira_issue": input.PreventMergeWithoutJiraIssue,
		"show_diff_preview_in_email":       input.ShowDiffPreviewInEmail,
		"spp_repository_pipeline_access":   input.SPPRepositoryPipelineAccess,
	}
}

// updateSettings are the params of [UpdateSettingsInput], each sent only when
// the caller gave it.
func updateSettings(input UpdateSettingsInput) toolutil.UnmodeledParams {
	return toolutil.UnmodeledParams{
		"duo_dependency_bump_breaking_changes_enabled": input.DuoDependencyBumpBreakingChanges,
		"fallback_approvals_required":                  input.FallbackApprovalsRequired,
		"security_policy_pipeline_must_succeed":        input.SecurityPolicyPipelineMustSucceed,
		"show_diff_preview_in_email":                   input.ShowDiffPreviewInEmail,
	}
}

// approvalRuleReport are the params of [ApprovalRuleReportInput], each sent
// only when the caller gave it. An empty list is given, and clears what the
// rule stores.
func approvalRuleReport(input ApprovalRuleReportInput) toolutil.UnmodeledParams {
	return toolutil.UnmodeledParams{
		"coverage_minimum_threshold": input.CoverageMinimumThreshold,
		"scanners":                   input.Scanners,
		"severity_levels":            input.SeverityLevels,
		"vulnerability_states":       input.VulnerabilityStates,
		"vulnerabilities_allowed":    input.VulnerabilitiesAllowed,
	}
}

// checkApprovalRuleReport refuses the numbers GitLab answers with a 400.
func checkApprovalRuleReport(input ApprovalRuleReportInput) error {
	if threshold := input.CoverageMinimumThreshold; threshold != nil && (*threshold < 0 || *threshold > 100) {
		return fmt.Errorf("coverage_minimum_threshold is a percentage from 0 to 100, got %v", *threshold)
	}
	if allowed := input.VulnerabilitiesAllowed; allowed != nil && *allowed < 0 {
		return fmt.Errorf("vulnerabilities_allowed is 0 or more, got %d", *allowed)
	}
	return nil
}

// checkCreateApprovalRule refuses a create whose report values GitLab would
// refuse, a coverage threshold on a rule that is no coverage rule among them:
// ee/app/models/approval_project_rule.rb requires its absence there.
func checkCreateApprovalRule(input CreateApprovalRuleInput) error {
	if input.CoverageMinimumThreshold != nil && input.ReportType != approvalReportCoverage {
		return errors.New("coverage_minimum_threshold is for a coverage rule. Send report_type code_coverage with it, or leave it out")
	}
	return checkApprovalRuleReport(input.ApprovalRuleReportInput)
}

// checkUpdateApprovalRule refuses an update whose report values GitLab would
// refuse, and the removal of hidden groups it would skip.
func checkUpdateApprovalRule(input UpdateApprovalRuleInput) error {
	if input.RemoveHiddenGroups != nil && input.GroupIDs == nil {
		return errors.New("remove_hidden_groups is read only beside group_ids. Send group_ids with the visible groups to keep, or [] to remove those as well")
	}
	return checkApprovalRuleReport(input.ApprovalRuleReportInput)
}

// approvalReportCoverage is the one report type a caller may give an approval
// rule.
const approvalReportCoverage = "code_coverage"

// hookDelivery are the params an add and an edit of a hook send beside
// client-go's options, each only when the caller gave it.
func hookDelivery(duoFlowCallback, logSuccessful, logFailed *bool) toolutil.UnmodeledParams {
	return toolutil.UnmodeledParams{
		"duo_flow_callback_enabled": duoFlowCallback,
		"log_successful_deliveries": logSuccessful,
		"log_failed_deliveries":     logFailed,
	}
}

// unmodeledParamOverrides close the values of the params this file declares,
// for the individual tool that takes them.
func unmodeledParamOverrides(individualTool string) []toolutil.InputSchemaOverride {
	switch individualTool {
	case "gitlab_project_approval_rule_create", "gitlab_project_approval_rule_update":
		return approvalRuleReportOverrides()
	case "gitlab_project_start_housekeeping":
		return []toolutil.InputSchemaOverride{toolutil.SchemaEnumOverride("task", "eager", "prune")}
	}
	return nil
}

// approvalRuleReportOverrides close the values of the report lists of an
// approval rule, which ee/app/models/approval_project_rule.rb validates:
// SUPPORTED_SCANNERS, the severity levels of Enums::Vulnerability and
// APPROVAL_VULNERABILITY_STATES. The API declares none of them as a param's
// values.
func approvalRuleReportOverrides() []toolutil.InputSchemaOverride {
	return []toolutil.InputSchemaOverride{
		toolutil.SchemaItemsOverride("scanners", map[string]any{"enum": []any{
			"sast", "secret_detection", "dependency_scanning", "container_scanning", "dast", "coverage_fuzzing", "api_fuzzing", "sarif",
		}}),
		toolutil.SchemaItemsOverride("severity_levels", map[string]any{"enum": []any{
			"info", "unknown", "low", "medium", "high", "critical",
		}}),
		toolutil.SchemaItemsOverride("vulnerability_states", map[string]any{"enum": []any{
			"detected", "confirmed", "resolved", "dismissed", "newly_detected", "new_needs_triage", "new_dismissed",
		}}),
	}
}
