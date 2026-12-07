// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package terraformstates

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of a project's Terraform state protection rules
// (lib/api/terraform/state_protection_rules.rb), with the project's escaped ID
// or path, and the rule's ID where one is named, in their segments. client-go
// models none of them, so each request is built here.
const (
	protectionRulesPathFormat = "projects/%s/terraform/state_protection_rules"
	protectionRulePathFormat  = "projects/%s/terraform/state_protection_rules/%d"
)

// The operations the protection rule actions wrap their errors with.
const (
	opRuleList   = "gitlab_admin_terraform_state_protection_rule_list"
	opRuleCreate = "gitlab_admin_terraform_state_protection_rule_create"
	opRuleUpdate = "gitlab_admin_terraform_state_protection_rule_update"
	opRuleDelete = "gitlab_admin_terraform_state_protection_rule_delete"
)

// paramRuleID is the parameter that names one protection rule.
const paramRuleID = "rule_id"

// The hints a refused protection rule action carries. GitLab answers 404 for
// every route while the protected_terraform_states feature flag is off for the
// project, which it is by default, as it does for a rule that does not exist.
const (
	hintRuleNotFound = "GitLab serves Terraform state protection rules only while the protected_terraform_states feature flag is on for the project, which it is not by default; otherwise verify rule_id with admin.terraform_state_protection_rule_list"
	hintRuleRefused  = "minimum_access_level_for_write takes developer, maintainer, owner or admin, allowed_from takes anywhere, ci_only or ci_on_protected_branch_only, and a project holds one rule per state name"
)

// ProtectionRuleListInput names the project whose rules are listed.
type ProtectionRuleListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// ProtectionRuleCreateInput is a rule to add to a project.
type ProtectionRuleCreateInput struct {
	ProjectID                  toolutil.StringOrInt `json:"project_id"                     jsonschema:"Project ID or URL-encoded path,required"`
	StateName                  string               `json:"state_name"                     jsonschema:"Name of the Terraform state to protect, up to 255 characters, one rule per name in a project,required"`
	MinimumAccessLevelForWrite string               `json:"minimum_access_level_for_write" jsonschema:"Lowest role that may write the state: developer, maintainer, owner or admin,required"`
	AllowedFrom                string               `json:"allowed_from,omitempty"         jsonschema:"Where a write may come from: anywhere (the default), ci_only, or ci_on_protected_branch_only"`
}

// ProtectionRuleUpdateInput changes a rule. A field left out stays as it is.
type ProtectionRuleUpdateInput struct {
	ProjectID                  toolutil.StringOrInt `json:"project_id"                               jsonschema:"Project ID or URL-encoded path,required"`
	RuleID                     int64                `json:"rule_id"                                  jsonschema:"Protection rule ID, as admin.terraform_state_protection_rule_list returns it,required"`
	StateName                  string               `json:"state_name,omitempty"                     jsonschema:"New name of the Terraform state the rule protects"`
	MinimumAccessLevelForWrite string               `json:"minimum_access_level_for_write,omitempty" jsonschema:"Lowest role that may write the state: developer, maintainer, owner or admin"`
	AllowedFrom                string               `json:"allowed_from,omitempty"                   jsonschema:"Where a write may come from: anywhere, ci_only, or ci_on_protected_branch_only"`
}

// ProtectionRuleDeleteInput names one rule of a project.
type ProtectionRuleDeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	RuleID    int64                `json:"rule_id"    jsonschema:"Protection rule ID, as admin.terraform_state_protection_rule_list returns it,required"`
}

// ProtectionRuleOutput is one rule as API::Entities::Terraform::
// StateProtectionRule renders it.
type ProtectionRuleOutput struct {
	toolutil.HintableOutput
	ID                         int64  `json:"id"`
	ProjectID                  int64  `json:"project_id"`
	StateName                  string `json:"state_name"`
	MinimumAccessLevelForWrite string `json:"minimum_access_level_for_write"`
	AllowedFrom                string `json:"allowed_from"`
}

// ProtectionRuleListOutput is every rule of a project, which GitLab answers
// whole rather than by page.
type ProtectionRuleListOutput struct {
	toolutil.HintableOutput
	Rules []ProtectionRuleOutput `json:"rules"`
}

// ProtectionRuleDeleteOutput is the outcome of a delete, which GitLab answers
// with 204 and no body.
type ProtectionRuleDeleteOutput struct {
	toolutil.HintableOutput
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// protectionRuleBody is the body of a create and an update: the fields
// given, each left out when empty.
type protectionRuleBody struct {
	StateName                  string `json:"state_name,omitempty"`
	MinimumAccessLevelForWrite string `json:"minimum_access_level_for_write,omitempty"`
	AllowedFrom                string `json:"allowed_from,omitempty"`
}

// ListProtectionRules lists a project's Terraform state protection rules,
// through GET /projects/:id/terraform/state_protection_rules.
func ListProtectionRules(ctx context.Context, client *gitlabclient.Client, input ProtectionRuleListInput) (ProtectionRuleListOutput, error) {
	if err := requireProject(ctx, opRuleList, input.ProjectID); err != nil {
		return ProtectionRuleListOutput{}, err
	}
	path := fmt.Sprintf(protectionRulesPathFormat, gl.PathEscape(input.ProjectID.String()))
	var rules []ProtectionRuleOutput
	if err := sendRule(ctx, client, opRuleList, http.MethodGet, path, nil, &rules); err != nil {
		return ProtectionRuleListOutput{}, err
	}
	if rules == nil {
		rules = []ProtectionRuleOutput{}
	}
	return ProtectionRuleListOutput{Rules: rules}, nil
}

// CreateProtectionRule adds a protection rule to a project, through POST
// /projects/:id/terraform/state_protection_rules.
func CreateProtectionRule(ctx context.Context, client *gitlabclient.Client, input ProtectionRuleCreateInput) (ProtectionRuleOutput, error) {
	if err := requireProject(ctx, opRuleCreate, input.ProjectID); err != nil {
		return ProtectionRuleOutput{}, err
	}
	if input.StateName == "" {
		return ProtectionRuleOutput{}, toolutil.ErrRequiredString(opRuleCreate, "state_name")
	}
	if input.MinimumAccessLevelForWrite == "" {
		return ProtectionRuleOutput{}, toolutil.ErrRequiredString(opRuleCreate, "minimum_access_level_for_write")
	}
	path := fmt.Sprintf(protectionRulesPathFormat, gl.PathEscape(input.ProjectID.String()))
	body := protectionRuleBody{StateName: input.StateName, MinimumAccessLevelForWrite: input.MinimumAccessLevelForWrite, AllowedFrom: input.AllowedFrom}
	var rule ProtectionRuleOutput
	err := sendRule(ctx, client, opRuleCreate, http.MethodPost, path, body, &rule)
	return rule, err
}

// UpdateProtectionRule changes a protection rule, through PATCH
// /projects/:id/terraform/state_protection_rules/:terraform_state_protection_rule_id.
func UpdateProtectionRule(ctx context.Context, client *gitlabclient.Client, input ProtectionRuleUpdateInput) (ProtectionRuleOutput, error) {
	if err := toolutil.RequireProjectItem(ctx, opRuleUpdate, input.ProjectID, paramRuleID, input.RuleID); err != nil {
		return ProtectionRuleOutput{}, err
	}
	path := fmt.Sprintf(protectionRulePathFormat, gl.PathEscape(input.ProjectID.String()), input.RuleID)
	body := protectionRuleBody{StateName: input.StateName, MinimumAccessLevelForWrite: input.MinimumAccessLevelForWrite, AllowedFrom: input.AllowedFrom}
	var rule ProtectionRuleOutput
	err := sendRule(ctx, client, opRuleUpdate, http.MethodPatch, path, body, &rule)
	return rule, err
}

// DeleteProtectionRule deletes a protection rule, through DELETE
// /projects/:id/terraform/state_protection_rules/:terraform_state_protection_rule_id.
func DeleteProtectionRule(ctx context.Context, client *gitlabclient.Client, input ProtectionRuleDeleteInput) (ProtectionRuleDeleteOutput, error) {
	if err := toolutil.RequireProjectItem(ctx, opRuleDelete, input.ProjectID, paramRuleID, input.RuleID); err != nil {
		return ProtectionRuleDeleteOutput{}, err
	}
	path := fmt.Sprintf(protectionRulePathFormat, gl.PathEscape(input.ProjectID.String()), input.RuleID)
	if err := sendRule(ctx, client, opRuleDelete, http.MethodDelete, path, nil, nil); err != nil {
		return ProtectionRuleDeleteOutput{}, err
	}
	return ProtectionRuleDeleteOutput{Success: true, Message: fmt.Sprintf("Terraform state protection rule %d deleted", input.RuleID)}, nil
}

// sendRule sends one protection rule request and decodes its answer into
// out, when out is not nil.
func sendRule(ctx context.Context, client *gitlabclient.Client, op, method, path string, body, out any) error {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, out); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return toolutil.WrapErrWithHint(op, err, hintRuleNotFound)
		}
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) || toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
			return toolutil.WrapErrWithHint(op, err, hintRuleRefused)
		}
		return toolutil.WrapErrWithMessage(op, err)
	}
	return nil
}

// requireProject refuses, before any request, a call that has ended or names
// no project.
func requireProject(ctx context.Context, op string, projectID toolutil.StringOrInt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if projectID.String() == "" {
		return toolutil.ErrRequiredString(op, "project_id")
	}
	return nil
}
