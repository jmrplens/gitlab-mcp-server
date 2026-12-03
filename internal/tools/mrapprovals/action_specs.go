// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mrapprovals

import (
	"context"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ActionSpecs returns canonical specs for merge request approval actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		// Per-MR approval *rule* endpoints (/approval_state, /approval_rules) are
		// Premium/Ultimate; the basic approval-state flow (/approvals config,
		// reset_approvals) is Free. See the merge_request_approvals API docs.
		approvalPremiumSpec(approvalReadSpec("approval_state", toolutil.RouteAction(client, State), "gitlab_mr_approval_state")),
		approvalPremiumSpec(approvalReadSpec("approval_rules", toolutil.RouteAction(client, Rules), "gitlab_mr_approval_rules")),
		approvalReadSpec("approval_config", toolutil.RouteAction(client, Config), "gitlab_mr_approval_config"),
		approvalResetSpec(client),
		approvalPremiumSpec(approvalCreateSpec("approval_rule_create", toolutil.RouteAction(client, CreateRule), "gitlab_mr_approval_rule_create")),
		approvalPremiumSpec(approvalUpdateSpec("approval_rule_update", toolutil.RouteAction(client, UpdateRule), "gitlab_mr_approval_rule_update")),
		approvalPremiumSpec(approvalDeleteSpec("approval_rule_delete", toolutil.DestructiveAction(client, deleteRuleOutput), "gitlab_mr_approval_rule_delete")),
		approvalPremiumSpec(approvalReadSpec("approval_rule_get", toolutil.RouteAction(client, GetRule), toolApprovalRuleGet)),
		approvalPremiumSpec(approvalReadSpec("approval_settings_mr_get", toolutil.RouteAction(client, GetMRSettings), toolApprovalSettingsMRGet)),
		// The deprecated write of the approvals a merge request requires, which
		// only GitLab's EE codebase mounts.
		approvalPremiumSpec(approvalUpdateSpec("legacy_approvals_required_set", toolutil.RouteAction(client, LegacyApprovalsRequiredSet), toolLegacyApprovalsSet)),
	}
}

// Individual tool names of the actions R-ROUTE added (issue 1608).
const (
	toolApprovalRuleGet       = "gitlab_mr_approval_rule_get"
	toolApprovalSettingsMRGet = "gitlab_mr_approval_settings_get"
	toolLegacyApprovalsSet    = "gitlab_mr_legacy_approvals_required_set"
)

func resetOutput(ctx context.Context, client *gitlabclient.Client, input ResetInput) (toolutil.DeleteOutput, error) {
	if err := Reset(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult("MR approvals")
	return out, nil
}

func deleteRuleOutput(ctx context.Context, client *gitlabclient.Client, input DeleteRuleInput) (toolutil.DeleteOutput, error) {
	if err := DeleteRule(ctx, client, input); err != nil {
		return toolutil.DeleteOutput{}, err
	}
	_, out, _ := toolutil.DeleteResult("approval rule")
	return out, nil
}

// Canonical action IDs referenced as RelatedActions. MR approval actions are
// projected into the gitlab_merge_request catalog group, so their canonical IDs
// share the merge_request domain prefix.
const (
	actionApprovalState      = "merge_request.approval_state"
	actionApprovalRules      = "merge_request.approval_rules"
	actionApprovalConfig     = "merge_request.approval_config"
	actionApprovalRuleCreate = "merge_request.approval_rule_create"
	actionApprovalRuleUpdate = "merge_request.approval_rule_update"
	actionApprovalRuleDelete = "merge_request.approval_rule_delete"
	actionMRApprove          = "merge_request.approve"
	actionMRUnapprove        = "merge_request.unapprove"

	actionApprovalRuleGet            = "merge_request.approval_rule_get"
	actionApprovalSettingsProjectGet = "merge_request.approval_settings_project_get"
)

// approvalPremiumSpec marks an MR approval action as Premium/Ultimate so the
// individual catalog hides it from CE clients. Merge-request approval *rules*
// (listing, per-rule approval state, create/update/delete) are a GitLab Premium
// feature; the basic approval-state config and reset endpoints remain Free.
func approvalPremiumSpec(spec toolutil.ActionSpec) toolutil.ActionSpec {
	spec.Edition = "premium"
	return spec
}

func approvalReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := approvalOptions(individualTool)
	toolutil.ApplyActionMeta(&options, approvalActionMeta[individualTool])
	return toolutil.NewReadActionSpec(name, route, options)
}

func approvalCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := approvalOptions(individualTool)
	toolutil.ApplyActionMeta(&options, approvalActionMeta[individualTool])
	return toolutil.NewCreateActionSpec(name, route, options)
}

func approvalUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := approvalOptions(individualTool)
	toolutil.ApplyActionMeta(&options, approvalActionMeta[individualTool])
	return toolutil.NewUpdateActionSpec(name, route, options)
}

func approvalDeleteSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := approvalOptions(individualTool)
	toolutil.ApplyActionMeta(&options, approvalActionMeta[individualTool])
	return toolutil.NewDeleteActionSpec(name, route, options)
}

func approvalResetSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := approvalOptions("gitlab_mr_approval_reset")
	toolutil.ApplyActionMeta(&options, approvalActionMeta["gitlab_mr_approval_reset"])
	return toolutil.NewDeleteActionSpec("approval_reset", toolutil.DestructiveAction(client, resetOutput), options)
}

func approvalOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute mrapprovals domain action.", Tags: []string{"merge_request", "approval"},
		OpenWorld:      true,
		OwnerPackage:   "mrapprovals",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
}

// projectScopeGuidance is the shared parameter guidance for the project_id
// argument carried by every MR approval action.
var projectScopeGuidance = toolutil.ParameterGuidance{
	SemanticRole:     "scope_project",
	ValueSource:      "Project ID or full namespace path that owns the merge request.",
	ExampleBinding:   `params.project_id:"group/project"`,
	CommonConfusions: []string{"Use the MR's parent project here, not a group path or the merge request's global ID."},
}

// mrIIDGuidance is the shared parameter guidance for the merge_request_iid
// argument carried by every MR approval action.
var mrIIDGuidance = toolutil.ParameterGuidance{
	SemanticRole:     "merge_request_iid",
	ValueSource:      "Merge request number visible in the project, usually from the URL or prior MR list output.",
	ExampleBinding:   "params.merge_request_iid:42",
	CommonConfusions: []string{"Use the project-scoped merge_request_iid, not the merge request's global database ID."},
}

// ruleIDGuidance is the shared parameter guidance for the approval_rule_id
// argument carried by the rule update and delete actions.
var ruleIDGuidance = toolutil.ParameterGuidance{
	SemanticRole:     "approval_rule_id",
	ValueSource:      "Approval rule ID from a prior merge_request.approval_rules listing.",
	ExampleBinding:   "params.approval_rule_id:5",
	CommonConfusions: []string{"This is the MR-level approval rule ID, not the project-level approval rule ID or the merge request IID."},
}

// approvalActionMeta maps each individual MR approval tool to its discovery
// metadata (non-generic Usage, natural-language Aliases, canonical
// RelatedActions, ParameterGuidance, and the "Returns: … See also: …"
// individual-tool description). It satisfies the 1:1 audit R-META requirement.
var approvalActionMeta = map[string]toolutil.ActionMetaEntry{
	"gitlab_mr_approval_state": {
		Usage:   "Read the overall approval state of a merge request, including whether the project rules were overridden and the per-rule approval status. Use when checking whether an MR has met its approval requirements before merge.",
		Aliases: []string{"merge request approval state", "is this mr approved", "show mr approval status"},
		Related: []string{actionApprovalRules, actionApprovalConfig, actionMRApprove},
		Guidance: map[string]toolutil.ParameterGuidance{
			"project_id":        projectScopeGuidance,
			"merge_request_iid": mrIIDGuidance,
		},
		Description: "Get the approval state of a merge request. Returns: whether project rules were overwritten and each applicable rule with its type, required count, approved flag, and approvers. See also: gitlab_mr_approval_rules, gitlab_mr_approval_config, gitlab_mr_approve.",
	},
	"gitlab_mr_approval_rules": {
		Usage:   "List the approval rules configured on a merge request, including eligible approvers, assigned users, and groups, one page at a time with page and per_page. Use when inspecting or before editing the rules that gate an MR.",
		Aliases: []string{"list mr approval rules", "show merge request approval rules", "merge request approvers"},
		Related: []string{actionApprovalRuleCreate, actionApprovalRuleUpdate, actionApprovalState},
		Guidance: map[string]toolutil.ParameterGuidance{
			"project_id":        projectScopeGuidance,
			"merge_request_iid": mrIIDGuidance,
		},
		Description: "List the approval rules of a merge request. Returns: each rule with its type, required count, approved flag, eligible approvers, users, groups, and source rule, with pagination metadata. See also: gitlab_mr_approval_rule_create, gitlab_mr_approval_rule_update, gitlab_mr_approval_state.",
	},
	"gitlab_mr_approval_config": {
		Usage:   "Read who has approved a merge request and whether the calling user can and has. Available on every tier. An Enterprise Edition instance, GitLab.com included and licensed or not, also answers with the approvals required and left, the rules left to satisfy, the suggested approvers and the merge request's identity. Community Edition sends none of those keys, and they are then absent rather than zero. For each rule and whether it is satisfied, use the approval state.",
		Aliases: []string{"who has approved this mr", "mr approvals", "merge request approved by"},
		Related: []string{actionApprovalState, actionApprovalRules, actionMRApprove},
		Guidance: map[string]toolutil.ParameterGuidance{
			"project_id":        projectScopeGuidance,
			"merge_request_iid": mrIIDGuidance,
		},
		Description: "Get the approvals of a merge request. Returns: whether it is approved, the approved-by users with timestamps, and whether the calling user has approved and may approve, and on an Enterprise Edition instance also the approvals required and left, the rules left to satisfy and the suggested approvers, which Community Edition does not send. For each rule's status, use the approval state. See also: gitlab_mr_approval_state, gitlab_mr_approval_rules, gitlab_mr_approve.",
	},
	"gitlab_mr_approval_reset": {
		Usage:   "Reset (clear) all existing approvals on a merge request. Only a bot user that may approve it can: a project or group access token, or a service account's token. A person's token is refused, and so is a merge request that is already merged. Use when approvals must be re-collected after changes.",
		Aliases: []string{"reset mr approvals", "clear merge request approvals", "remove all mr approvals"},
		Related: []string{actionApprovalState, actionApprovalConfig, actionMRUnapprove},
		Guidance: map[string]toolutil.ParameterGuidance{
			"project_id":        projectScopeGuidance,
			"merge_request_iid": mrIIDGuidance,
		},
		Description: "Reset all approvals on a merge request. Returns: a success confirmation. See also: gitlab_mr_approval_state, gitlab_mr_approval_config, gitlab_mr_unapprove.",
	},
	"gitlab_mr_approval_rule_create": {
		Usage:   "Create a new approval rule on a merge request, naming the rule and the number of approvals required, optionally scoping it to specific users or groups. Requires Maintainer and Premium/Ultimate.",
		Aliases: []string{"add mr approval rule", "create merge request approval rule", "require approvers on mr"},
		Related: []string{actionApprovalRules, actionApprovalRuleUpdate, actionApprovalRuleDelete},
		Guidance: map[string]toolutil.ParameterGuidance{
			"project_id":        projectScopeGuidance,
			"merge_request_iid": mrIIDGuidance,
			"name": {
				SemanticRole:   "approval_rule_name",
				ValueSource:    "Short descriptive name for the new approval rule.",
				ExampleBinding: `params.name:"Security review"`,
			},
			"approvals_required": {
				SemanticRole:     "approvals_required",
				ValueSource:      "Number of approvals the rule requires before the MR can merge.",
				ExampleBinding:   "params.approvals_required:2",
				CommonConfusions: []string{"This is the count for this single rule, not the project-wide minimum."},
			},
		},
		Description: "Create an approval rule on a merge request. Returns: the created rule with its type, required count, eligible approvers, users, and groups. See also: gitlab_mr_approval_rules, gitlab_mr_approval_rule_update, gitlab_mr_approval_rule_delete.",
	},
	"gitlab_mr_approval_rule_update": {
		Usage:   "Update an existing approval rule on a merge request: change its name, required approval count, or assigned users and groups. The rule_type cannot be changed after creation.",
		Aliases: []string{"update mr approval rule", "edit merge request approval rule", "change required approvers"},
		Related: []string{actionApprovalRules, actionApprovalRuleCreate, actionApprovalRuleDelete},
		Guidance: map[string]toolutil.ParameterGuidance{
			"project_id":        projectScopeGuidance,
			"merge_request_iid": mrIIDGuidance,
			"approval_rule_id":  ruleIDGuidance,
		},
		Description: "Update an approval rule on a merge request. Returns: the updated rule with its type, required count, eligible approvers, users, and groups. See also: gitlab_mr_approval_rules, gitlab_mr_approval_rule_create, gitlab_mr_approval_rule_delete.",
	},
	"gitlab_mr_approval_rule_delete": {
		Usage:   "Delete an approval rule from a merge request. Destructive and irreversible. Confirm the approval_rule_id with merge_request.approval_rules before calling.",
		Aliases: []string{"delete mr approval rule", "remove merge request approval rule", "destroy mr approval rule", "drop merge request approval rule"},
		Related: []string{actionApprovalRules, actionApprovalRuleUpdate, actionApprovalRuleCreate},
		Guidance: map[string]toolutil.ParameterGuidance{
			"project_id":        projectScopeGuidance,
			"merge_request_iid": mrIIDGuidance,
			"approval_rule_id":  ruleIDGuidance,
		},
		Description: "Delete an approval rule from a merge request. Returns: a success confirmation. See also: gitlab_mr_approval_rules, gitlab_mr_approval_rule_update, gitlab_mr_approval_rule_create.",
	},
	toolApprovalRuleGet: {
		Usage:   "Read one approval rule of a merge request by its approval_rule_id: its type, required approvals, eligible approvers, users, groups and the project rule it came from. Use it to check a single rule before updating it. Requires Premium/Ultimate.",
		Aliases: []string{"get mr approval rule", "show merge request approval rule", "read one approval rule of a merge request"},
		Related: []string{actionApprovalRules, actionApprovalRuleUpdate, actionApprovalRuleDelete},
		Guidance: map[string]toolutil.ParameterGuidance{
			"project_id":        projectScopeGuidance,
			"merge_request_iid": mrIIDGuidance,
			"approval_rule_id":  ruleIDGuidance,
		},
		Description: "Get one approval rule of a merge request. Returns: the rule with its type, required count, overridden flag, eligible approvers, users, groups, and source rule. See also: gitlab_mr_approval_rules, gitlab_mr_approval_rule_update, gitlab_mr_approval_rule_delete.",
	},
	toolApprovalSettingsMRGet: {
		Usage:   "Read a merge request's approval rules through the approval settings API, which adds to each rule whether it is approved, who approved it, who commented, its approvers and whether it is a code owner rule. Pass target_branch to read the rules scoped to another branch. Requires Premium/Ultimate. For a project's or a group's approval settings (author approval, retention on push), use the project or group approval settings instead.",
		Aliases: []string{"merge request approval settings", "mr approval rules with status", "who approved each rule of this mr"},
		Related: []string{actionApprovalState, actionApprovalRules, actionApprovalSettingsProjectGet},
		Guidance: map[string]toolutil.ParameterGuidance{
			"project_id":        projectScopeGuidance,
			"merge_request_iid": mrIIDGuidance,
		},
		Description: "Get a merge request's approval rules as the approval settings API renders them. Returns: whether the project rules were overwritten, and each rule with its type, required count, approved flag, code owner flag, users, groups, approvers, approved-by and commented-by users. See also: gitlab_mr_approval_state, gitlab_mr_approval_rules, gitlab_get_project_mr_approval_settings.",
	},
	toolLegacyApprovalsSet: {
		Usage:   "Set how many approvals a merge request requires through the approvals write GitLab deprecated in 16.0. Prefer the merge request's approval rules (create or update one with approvals_required), and use this only where a workflow still relies on the deprecated route. GitLab refuses it when the project forbids overriding approvals per merge request. Requires Premium/Ultimate.",
		Aliases: []string{"set mr approvals required", "change required approvals of merge request", "legacy merge request approvals"},
		Related: []string{actionApprovalRuleCreate, actionApprovalRuleUpdate, actionApprovalConfig},
		Guidance: map[string]toolutil.ParameterGuidance{
			"project_id":        projectScopeGuidance,
			"merge_request_iid": mrIIDGuidance,
			"approvals_required": {
				SemanticRole:     "approvals_required",
				ValueSource:      "Number of approvals the merge request is to require.",
				ExampleBinding:   "params.approvals_required:2",
				CommonConfusions: []string{"This is the deprecated whole-request count. An approval rule's approvals_required is set through the rule actions."},
			},
		},
		Description: "Set the approvals a merge request requires through the deprecated approvals write. Returns: the approval state it left, with the approved flag, approvers, approvals required and left, and the rules left to satisfy. See also: gitlab_mr_approval_rule_create, gitlab_mr_approval_rule_update, gitlab_mr_approval_config.",
	},
}
