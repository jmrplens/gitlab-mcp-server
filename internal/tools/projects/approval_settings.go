// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projects

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of a project's approval settings API, which the merge request
// approvals settings page reads and writes (ee/lib/api/project_approval_settings.rb).
// client-go models none of them; the approval rules API it does model is
// project.approval_rule_*.
const (
	approvalSettingsPath     = "projects/%s/approval_settings"
	approvalSettingRulesPath = "projects/%s/approval_settings/rules"
	approvalSettingRulePath  = "projects/%s/approval_settings/rules/%d"
)

// The operations the approval settings handlers wrap their errors with.
const (
	opApprovalSettingGet        = "projectApprovalSettingGet"
	opApprovalSettingRuleCreate = "projectApprovalSettingRuleCreate"
	opApprovalSettingRuleUpdate = "projectApprovalSettingRuleUpdate"
	opApprovalSettingRuleDelete = "projectApprovalSettingRuleDelete"
)

// hintApprovalSettings is what a refused approval settings request carries.
const hintApprovalSettings = "the approval settings API needs a Premium or Ultimate license and the Maintainer role to change a rule (the Developer role to read them). " +
	"Users, groups and protected branches must exist in or be visible to the project, and project.approval_rule_list and its siblings manage the same rules through the approval rules API"

// ApprovalSettingGetInput names the project whose approval settings are read.
type ApprovalSettingGetInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id"              jsonschema:"Project ID or URL-encoded path,required"`
	TargetBranch string               `json:"target_branch,omitempty" jsonschema:"Branch whose scoped approval rules are read, every rule when omitted"`
}

// ApprovalSettingRuleOutput is one rule of the approval settings, as GitLab's
// API::Entities::ProjectApprovalSettingRule exposes it.
type ApprovalSettingRuleOutput struct {
	toolutil.HintableOutput
	ID                            int64                       `json:"id"`
	Name                          string                      `json:"name"`
	RuleType                      string                      `json:"rule_type,omitempty"`
	ReportType                    string                      `json:"report_type,omitempty"`
	ApprovalsRequired             int64                       `json:"approvals_required"`
	Approvers                     []*toolutil.BasicUserOutput `json:"approvers,omitempty"`
	Users                         []*toolutil.BasicUserOutput `json:"users,omitempty"`
	Groups                        []*ApprovalGroupOutput      `json:"groups,omitempty"`
	ProtectedBranches             []*ProtectedBranchRefOutput `json:"protected_branches,omitempty"`
	ContainsHiddenGroups          bool                        `json:"contains_hidden_groups"`
	AppliesToAllProtectedBranches bool                        `json:"applies_to_all_protected_branches"`
	CoverageMinimumThreshold      *float64                    `json:"coverage_minimum_threshold,omitempty"`
	Scanners                      []string                    `json:"scanners,omitempty"`
	VulnerabilitiesAllowed        *int64                      `json:"vulnerabilities_allowed,omitempty"`
	SeverityLevels                []string                    `json:"severity_levels,omitempty"`
	VulnerabilityStates           []string                    `json:"vulnerability_states,omitempty"`
}

// ApprovalSettingsOutput is a project's approval settings, as GitLab's
// API::Entities::ProjectApprovalSettings exposes them: the rules and the
// approvals a merge request needs when no rule applies.
type ApprovalSettingsOutput struct {
	toolutil.HintableOutput
	Rules                     []ApprovalSettingRuleOutput `json:"rules"`
	FallbackApprovalsRequired int64                       `json:"fallback_approvals_required"`
}

// approvalSettingRuleAPI decodes the ProjectApprovalSettingRule entity.
type approvalSettingRuleAPI struct {
	ID                            int64               `json:"id"`
	Name                          string              `json:"name"`
	RuleType                      string              `json:"rule_type"`
	ReportType                    string              `json:"report_type"`
	ApprovalsRequired             int64               `json:"approvals_required"`
	Approvers                     []*gl.BasicUser     `json:"approvers"`
	Users                         []*gl.BasicUser     `json:"users"`
	Groups                        []*gl.Group         `json:"groups"`
	ProtectedBranches             []*settingBranchAPI `json:"protected_branches"`
	ContainsHiddenGroups          bool                `json:"contains_hidden_groups"`
	AppliesToAllProtectedBranches bool                `json:"applies_to_all_protected_branches"`
	CoverageMinimumThreshold      *float64            `json:"coverage_minimum_threshold"`
	Scanners                      []string            `json:"scanners"`
	VulnerabilitiesAllowed        *int64              `json:"vulnerabilities_allowed"`
	SeverityLevels                []string            `json:"severity_levels"`
	VulnerabilityStates           []string            `json:"vulnerability_states"`
}

// settingBranchAPI decodes one protected branch a setting rule names: the
// keys gl.ProtectedBranch models, and inherited, which it does not.
type settingBranchAPI struct {
	gl.ProtectedBranch
	Inherited *bool `json:"inherited"`
}

// settingBranchRefs maps the protected branches a setting rule names onto
// their rows, the inherited flag included, skipping a null entry.
func settingBranchRefs(branches []*settingBranchAPI) []*ProtectedBranchRefOutput {
	var out []*ProtectedBranchRefOutput
	for _, b := range branches {
		if b == nil {
			continue
		}
		ref := protectedBranchRef(&b.ProtectedBranch)
		ref.Inherited = b.Inherited
		out = append(out, ref)
	}
	return out
}

// output maps the decoded rule onto the output.
func (r approvalSettingRuleAPI) output() ApprovalSettingRuleOutput {
	return ApprovalSettingRuleOutput{
		ID: r.ID, Name: r.Name, RuleType: r.RuleType, ReportType: r.ReportType, ApprovalsRequired: r.ApprovalsRequired,
		Approvers: toolutil.NewBasicUserOutputs(r.Approvers), Users: toolutil.NewBasicUserOutputs(r.Users),
		Groups: approvalGroupsOutput(r.Groups), ProtectedBranches: settingBranchRefs(r.ProtectedBranches),
		ContainsHiddenGroups: r.ContainsHiddenGroups, AppliesToAllProtectedBranches: r.AppliesToAllProtectedBranches,
		CoverageMinimumThreshold: r.CoverageMinimumThreshold, Scanners: r.Scanners, VulnerabilitiesAllowed: r.VulnerabilitiesAllowed,
		SeverityLevels: r.SeverityLevels, VulnerabilityStates: r.VulnerabilityStates,
	}
}

// capturedSettingRule maps a written rule onto the output and reads the
// approvers' UserBasic keys gl.BasicUser does not model off the captured
// answer.
func capturedSettingRule(rule approvalSettingRuleAPI, captured *gitlabclient.ResponseCapture) ApprovalSettingRuleOutput {
	out := rule.output()
	toolutil.FillEmbeddedUsers(captured, &out)
	return out
}

// approvalSettingsRefusal wraps a refused approval settings write.
func approvalSettingsRefusal(op string, err error) error {
	if approvalSettingsHinted(err) {
		return toolutil.WrapErrWithHint(op, err, hintApprovalSettings)
	}
	return toolutil.WrapErrWithMessage(op, err)
}

// approvalSettingsReadRefusal wraps a refused approval settings read, which
// carries the same hint and otherwise only the generic classification a read
// is given.
func approvalSettingsReadRefusal(op string, err error) error {
	if approvalSettingsHinted(err) {
		return toolutil.WrapErrWithHint(op, err, hintApprovalSettings)
	}
	return toolutil.WrapErr(op, err)
}

// approvalSettingsHinted reports whether a refusal is one the approval
// settings hint explains.
func approvalSettingsHinted(err error) bool {
	return toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) || toolutil.IsPermissionRefusal(err)
}

// sendProjectRequest sends a request built from path and body under the
// caller's context and decodes the answer into out, which may be nil.
func sendProjectRequest(ctx context.Context, client *gitlabclient.Client, method, path string, body, out any) (*gl.Response, error) {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	return client.GL().Do(req, out)
}

// GetApprovalSettings reads a project's approval settings, through GET
// /projects/:id/approval_settings.
func GetApprovalSettings(ctx context.Context, client *gitlabclient.Client, input ApprovalSettingGetInput) (ApprovalSettingsOutput, error) {
	if err := ctx.Err(); err != nil {
		return ApprovalSettingsOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return ApprovalSettingsOutput{}, toolutil.ErrRequiredString(opApprovalSettingGet, paramProjectID)
	}
	query := struct {
		TargetBranch string `url:"target_branch,omitempty"`
	}{TargetBranch: input.TargetBranch}
	var answer struct {
		Rules                     []approvalSettingRuleAPI `json:"rules"`
		FallbackApprovalsRequired int64                    `json:"fallback_approvals_required"`
	}
	path := fmt.Sprintf(approvalSettingsPath, gl.PathEscape(string(input.ProjectID)))
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	if _, err := sendProjectRequest(ctx, client, http.MethodGet, path, query, &answer); err != nil {
		return ApprovalSettingsOutput{}, approvalSettingsReadRefusal(opApprovalSettingGet, err)
	}
	out := ApprovalSettingsOutput{Rules: make([]ApprovalSettingRuleOutput, 0, len(answer.Rules)), FallbackApprovalsRequired: answer.FallbackApprovalsRequired}
	for _, rule := range answer.Rules {
		out.Rules = append(out.Rules, rule.output())
	}
	toolutil.FillEmbeddedUsers(captured, &out)
	return out, nil
}

// ApprovalSettingRuleFields are the attributes an approval settings rule is
// created or updated with, each sent only when set. The rule and report
// types are not among them: GitLab reads those on creation alone, so they
// are fields of the create input.
//
// The severity levels and the vulnerability states are omitzero because the
// create sends this struct as its body, and GitLab gives a new rule defaults of
// its own for the two when they are left out, while it stores an empty list as
// given.
type ApprovalSettingRuleFields struct {
	ApprovalsRequired             *int64   `json:"approvals_required,omitempty"                jsonschema:"Number of approvals the rule requires"`
	UserIDs                       []int64  `json:"user_ids,omitempty"                          jsonschema:"IDs of users to add as approvers"`
	Usernames                     []string `json:"usernames,omitempty"                         jsonschema:"Usernames of approvers, added beside user_ids"`
	GroupIDs                      []int64  `json:"group_ids,omitempty"                         jsonschema:"IDs of groups to add as approvers"`
	ProtectedBranchIDs            []int64  `json:"protected_branch_ids,omitempty"              jsonschema:"IDs of protected branches the rule is scoped to"`
	AppliesToAllProtectedBranches *bool    `json:"applies_to_all_protected_branches,omitempty" jsonschema:"Apply the rule to every protected branch, ignoring protected_branch_ids"`
	CoverageMinimumThreshold      *float64 `json:"coverage_minimum_threshold,omitempty"        jsonschema:"Minimum code coverage percentage, 0 to 100, below which a code_coverage rule requires approval"`
	Scanners                      []string `json:"scanners,omitempty"                          jsonschema:"Security scanners a report rule considers"`
	SeverityLevels                []string `json:"severity_levels,omitzero"                    jsonschema:"Severity levels a report rule considers. A rule created without them takes unknown, high and critical, and an empty list is stored as given"`
	VulnerabilitiesAllowed        *int64   `json:"vulnerabilities_allowed,omitempty"           jsonschema:"Number of vulnerabilities a report rule allows"`
	VulnerabilityStates           []string `json:"vulnerability_states,omitzero"               jsonschema:"Vulnerability states a report rule considers. A rule created without them takes new_needs_triage and new_dismissed, and an empty list is stored as given"`
	Users                         []int64  `json:"users,omitempty"                             jsonschema:"Deprecated: use user_ids. IDs of users to add as approvers"`
	Groups                        []int64  `json:"groups,omitempty"                            jsonschema:"Deprecated: use group_ids. IDs of groups to add as approvers"`
}

// ApprovalSettingRuleCreateInput is a rule to create.
type ApprovalSettingRuleCreateInput struct {
	ProjectID         toolutil.StringOrInt `json:"project_id"            jsonschema:"Project ID or URL-encoded path,required"`
	Name              string               `json:"name"                  jsonschema:"Name of the rule, up to 1024 characters,required"`
	ApprovalsRequired int64                `json:"approvals_required"    jsonschema:"Number of approvals the rule requires,required"`
	RuleType          string               `json:"rule_type,omitempty"   jsonschema:"Rule type: regular (GitLab's default), any_approver, or report_approver for a code coverage rule"`
	ReportType        string               `json:"report_type,omitempty" jsonschema:"Report a report_approver rule reads. code_coverage is the one value GitLab accepts"`
	ApprovalSettingRuleFields
}

// ApprovalSettingRuleUpdateInput is a rule to update. It offers no rule or
// report type, which GitLab's update route does not read.
type ApprovalSettingRuleUpdateInput struct {
	ProjectID          toolutil.StringOrInt `json:"project_id"                     jsonschema:"Project ID or URL-encoded path,required"`
	ApprovalRuleID     int64                `json:"approval_rule_id"               jsonschema:"ID of the rule, as project.approval_setting_get lists it,required"`
	Name               string               `json:"name,omitempty"                 jsonschema:"New name of the rule"`
	RemoveHiddenGroups *bool                `json:"remove_hidden_groups,omitempty" jsonschema:"Drop the groups the caller cannot see when the rule's groups are replaced. GitLab reads it only beside group_ids, which lists the visible groups to keep: alone it changes nothing, and group_ids [] with it removes the visible groups as well"`
	ApprovalSettingRuleFields
}

// ApprovalSettingRuleDeleteInput names the rule to delete.
type ApprovalSettingRuleDeleteInput struct {
	ProjectID      toolutil.StringOrInt `json:"project_id"       jsonschema:"Project ID or URL-encoded path,required"`
	ApprovalRuleID int64                `json:"approval_rule_id" jsonschema:"ID of the rule to delete,required"`
}

// approvalSettingRuleBody is the body of a create.
type approvalSettingRuleBody struct {
	Name       string `json:"name,omitempty"`
	RuleType   string `json:"rule_type,omitempty"`
	ReportType string `json:"report_type,omitempty"`
	ApprovalSettingRuleFields
}

// CreateApprovalSettingRule creates a rule through the approval settings API,
// POST /projects/:id/approval_settings/rules.
func CreateApprovalSettingRule(ctx context.Context, client *gitlabclient.Client, input ApprovalSettingRuleCreateInput) (ApprovalSettingRuleOutput, error) {
	if err := ctx.Err(); err != nil {
		return ApprovalSettingRuleOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return ApprovalSettingRuleOutput{}, toolutil.ErrRequiredString(opApprovalSettingRuleCreate, paramProjectID)
	}
	if strings.TrimSpace(input.Name) == "" {
		return ApprovalSettingRuleOutput{}, toolutil.ErrRequiredString(opApprovalSettingRuleCreate, "name")
	}
	fields := input.ApprovalSettingRuleFields
	fields.ApprovalsRequired = &input.ApprovalsRequired
	body := approvalSettingRuleBody{Name: input.Name, RuleType: input.RuleType, ReportType: input.ReportType, ApprovalSettingRuleFields: fields}
	var rule approvalSettingRuleAPI
	path := fmt.Sprintf(approvalSettingRulesPath, gl.PathEscape(string(input.ProjectID)))
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	if _, err := sendProjectRequest(ctx, client, http.MethodPost, path, body, &rule); err != nil {
		return ApprovalSettingRuleOutput{}, approvalSettingsRefusal(opApprovalSettingRuleCreate, err)
	}
	return capturedSettingRule(rule, captured), nil
}

// approvalSettingRuleUpdateBody is the body of an update. Its lists are
// pointers so a list the caller gave empty reaches GitLab as [] and clears
// the approvers, groups, branches or report settings, while a list the caller
// left out is not sent and keeps what the rule has.
type approvalSettingRuleUpdateBody struct {
	Name                          string    `json:"name,omitempty"`
	RemoveHiddenGroups            *bool     `json:"remove_hidden_groups,omitempty"`
	ApprovalsRequired             *int64    `json:"approvals_required,omitempty"`
	UserIDs                       *[]int64  `json:"user_ids,omitempty"`
	Usernames                     *[]string `json:"usernames,omitempty"`
	GroupIDs                      *[]int64  `json:"group_ids,omitempty"`
	ProtectedBranchIDs            *[]int64  `json:"protected_branch_ids,omitempty"`
	AppliesToAllProtectedBranches *bool     `json:"applies_to_all_protected_branches,omitempty"`
	CoverageMinimumThreshold      *float64  `json:"coverage_minimum_threshold,omitempty"`
	Scanners                      *[]string `json:"scanners,omitempty"`
	SeverityLevels                *[]string `json:"severity_levels,omitempty"`
	VulnerabilitiesAllowed        *int64    `json:"vulnerabilities_allowed,omitempty"`
	VulnerabilityStates           *[]string `json:"vulnerability_states,omitempty"`
	Users                         *[]int64  `json:"users,omitempty"`
	Groups                        *[]int64  `json:"groups,omitempty"`
}

// givenList is the list a caller gave, nil when it gave none.
func givenList[T any](list []T) *[]T {
	if list == nil {
		return nil
	}
	return &list
}

// approvalSettingRuleUpdate builds the body of an update from its input.
func approvalSettingRuleUpdate(input ApprovalSettingRuleUpdateInput) approvalSettingRuleUpdateBody {
	f := input.ApprovalSettingRuleFields
	return approvalSettingRuleUpdateBody{
		Name: input.Name, RemoveHiddenGroups: input.RemoveHiddenGroups, ApprovalsRequired: f.ApprovalsRequired,
		UserIDs: givenList(f.UserIDs), Usernames: givenList(f.Usernames),
		GroupIDs: givenList(f.GroupIDs), ProtectedBranchIDs: givenList(f.ProtectedBranchIDs),
		AppliesToAllProtectedBranches: f.AppliesToAllProtectedBranches, CoverageMinimumThreshold: f.CoverageMinimumThreshold,
		Scanners: givenList(f.Scanners), SeverityLevels: givenList(f.SeverityLevels), VulnerabilitiesAllowed: f.VulnerabilitiesAllowed,
		VulnerabilityStates: givenList(f.VulnerabilityStates), Users: givenList(f.Users), Groups: givenList(f.Groups),
	}
}

// UpdateApprovalSettingRule updates a rule through the approval settings API,
// PUT /projects/:id/approval_settings/rules/:approval_rule_id.
func UpdateApprovalSettingRule(ctx context.Context, client *gitlabclient.Client, input ApprovalSettingRuleUpdateInput) (ApprovalSettingRuleOutput, error) {
	if err := ctx.Err(); err != nil {
		return ApprovalSettingRuleOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return ApprovalSettingRuleOutput{}, toolutil.ErrRequiredString(opApprovalSettingRuleUpdate, paramProjectID)
	}
	if input.ApprovalRuleID <= 0 {
		return ApprovalSettingRuleOutput{}, toolutil.ErrRequiredInt64(opApprovalSettingRuleUpdate, "approval_rule_id")
	}
	body := approvalSettingRuleUpdate(input)
	var rule approvalSettingRuleAPI
	path := fmt.Sprintf(approvalSettingRulePath, gl.PathEscape(string(input.ProjectID)), input.ApprovalRuleID)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	if _, err := sendProjectRequest(ctx, client, http.MethodPut, path, body, &rule); err != nil {
		return ApprovalSettingRuleOutput{}, approvalSettingsRefusal(opApprovalSettingRuleUpdate, err)
	}
	return capturedSettingRule(rule, captured), nil
}

// DeleteApprovalSettingRule deletes a rule through the approval settings API,
// DELETE /projects/:id/approval_settings/rules/:approval_rule_id.
func DeleteApprovalSettingRule(ctx context.Context, client *gitlabclient.Client, input ApprovalSettingRuleDeleteInput) (toolutil.VoidOutput, error) {
	if err := ctx.Err(); err != nil {
		return toolutil.VoidOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return toolutil.VoidOutput{}, toolutil.ErrRequiredString(opApprovalSettingRuleDelete, paramProjectID)
	}
	if input.ApprovalRuleID <= 0 {
		return toolutil.VoidOutput{}, toolutil.ErrRequiredInt64(opApprovalSettingRuleDelete, "approval_rule_id")
	}
	path := fmt.Sprintf(approvalSettingRulePath, gl.PathEscape(string(input.ProjectID)), input.ApprovalRuleID)
	if _, err := sendProjectRequest(ctx, client, http.MethodDelete, path, nil, nil); err != nil {
		return toolutil.VoidOutput{}, approvalSettingsRefusal(opApprovalSettingRuleDelete, err)
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("Approval rule %d deleted from project %s", input.ApprovalRuleID, input.ProjectID)}, nil
}
