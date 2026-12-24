// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliancepolicy

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the policy store (doc/api/policy_store.md), which
// ee/lib/api/govern/policies.rb mounts and client-go models none of, so every
// request is built here. The three catalogs take no parameter. The policy
// routes of a group and of an organization differ only in the scope segment,
// written as %s: a group's ID or path escaped as one segment, or an
// organization's numeric ID.
const (
	policyStoreTriggersPath           = "security/policy_store/triggers"
	policyStoreActionsPath            = "security/policy_store/actions"
	policyStoreRulesPath              = "security/policy_store/rules"
	groupPolicyStorePathFormat        = "groups/%s/security/policy_store"
	groupPolicyPathFormat             = "groups/%s/security/policy_store/%d"
	organizationPolicyStorePathFormat = "organizations/%s/security/policy_store"
	organizationPolicyPathFormat      = "organizations/%s/security/policy_store/%d"
)

// The operations every error of the policy store names.
const (
	opListPolicyTriggers           = "list policy store triggers"
	opListPolicyActions            = "list policy store actions"
	opListPolicyRules              = "list policy store rules"
	opListGroupPolicies            = "list group policies"
	opGetGroupPolicy               = "get group policy"
	opCreateGroupPolicy            = "create group policy"
	opUpdateGroupPolicy            = "update group policy"
	opDeleteGroupPolicy            = "delete group policy"
	opListOrganizationPolicies     = "list organization policies"
	opGetOrganizationPolicy        = "get organization policy"
	opCreateOrganizationPolicy     = "create organization policy"
	opUpdateOrganizationPolicy     = "update organization policy"
	opDeleteOrganizationPolicy     = "delete organization policy"
	errPolicyUpdateNamesNothing    = "provide at least one of name, description, trigger_type, rules, actions, mode, lifecycle_state, policy_scope or scope_rego"
	errPolicyCreateNeedsRules      = "rules is required: a policy needs at least one rule"
	errPolicyEntryNeedsType        = "every entry of rules and actions needs a type"
	errPolicyScopeAndRegoExclusive = "send policy_scope or a non-empty scope_rego, not both: GitLab compiles one into the other and refuses the pair"
)

// The hints a refusal of the policy store carries. GitLab answers 404 for
// every switch the experiment depends on (ee/lib/api/govern/policies.rb): the
// instance setting, the security_policies_v2 flag for the caller's or the
// scope's organization, and the organization's opt-in, as well as for a
// policy or a scope it does not find. It answers 403 for an instance without
// the license, a group that has not opted in and a caller without the role.
const (
	hintPolicyStoreNotFound = "GitLab answers 404 while the policy store experiment is off (the security_policies_v2 feature flag, the instance's policy store setting, or the organization's opt-in) as well as for a policy, group or organization it does not find: check those, then list the scope's policies for the policy_id"
	hintPolicyStoreRefused  = "the policy store needs an Ultimate license, a group opted in to the experiment, and the Owner role on the group or ownership of the organization (an auditor or an administrator may read), and an administrator may do everything"
	hintPolicyStoreInvalid  = "GitLab refused the policy: name at most 255 characters and unique in the organization, trigger_type one compliance_policy.store_trigger_list returns (from GitLab 19.6 a group policy not the deployment and environment ones, which carry no group), each rule type custom, setting_validation from GitLab 19.6, ai_tool_call_control from 19.7, or calendar or environment before 19.7 alone, each action type one compliance_policy.store_action_list returns, at most 5 rules and 5 actions of 4096 bytes each, a custom rule's value Rego that parses and reads only what the trigger carries, and not both policy_scope and scope_rego. A policy on the AI agent tool call trigger takes only custom and ai_tool_call_control rules, only block and ask_user actions, and mode enforce"
	hintPolicyStoreListing  = "GitLab refused the listing: from GitLab 19.7 it is paged by page_token and refuses page, so pass the next_page_token of the previous response as page_token, and keep per_page between 1 and 100"
	hintPolicyStoreDefault  = "GitLab.com refuses an organization-wide policy in its default organization, which groups without an organization of their own share: create the policy in a group instead"
)

// nextPageTokenHeader names the next page of a policy listing from GitLab
// 19.7 on. GitLab repeats the token under X-Next-Page, where 19.6 sent a page
// number, and writes no Link header.
const nextPageTokenHeader = "X-Next-Page-Token" //#nosec G101 -- the name of a header, not a credential

// TriggerListInput takes nothing: the triggers are the same for every caller.
type TriggerListInput struct{}

// ActionKindListInput takes nothing: the actions are the same for every caller.
type ActionKindListInput struct{}

// RuleKindListInput takes nothing: the rule kinds are the same for every caller.
type RuleKindListInput struct{}

// TriggerOutput is one trigger a policy can respond to, as
// API::Entities::Govern::Trigger renders it.
type TriggerOutput struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind,omitempty"`
}

// CatalogEntryOutput is one action or rule kind a policy can be built from,
// as API::Entities::Govern::Action and API::Entities::Govern::Rule render it.
type CatalogEntryOutput struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// TriggerListOutput holds every trigger the policy store offers.
type TriggerListOutput struct {
	toolutil.HintableOutput
	Triggers []TriggerOutput `json:"triggers"`
}

// ActionKindListOutput holds every action a policy can take.
type ActionKindListOutput struct {
	toolutil.HintableOutput
	Actions []CatalogEntryOutput `json:"actions"`
}

// RuleKindListOutput holds every rule kind a policy can be built from.
type RuleKindListOutput struct {
	toolutil.HintableOutput
	Rules []CatalogEntryOutput `json:"rules"`
}

// RuleInput is one rule of a policy.
type RuleInput struct {
	Type  string `json:"type" jsonschema:"Rule kind, one ID compliance_policy.store_rule_list returns. setting_validation is taken from GitLab 19.6 and ai_tool_call_control from 19.7. calendar and environment are taken before GitLab 19.7 alone: 19.7 still lists both and refuses a policy written with either,required"`
	Value any    `json:"value,omitempty" jsonschema:"What the rule evaluates: Rego source as a string for a custom rule, an object for every other kind"`
}

// ActionInput is one action a policy takes. Its value is a free-form
// configuration passed to GitLab as sent, so a safe-mode preview redacts
// every member of it whose name reads as a credential.
type ActionInput struct {
	Type  string         `json:"type" jsonschema:"Action, one ID compliance_policy.store_action_list returns (block, require_approval, set_setting, log_audit_trail or, from GitLab 19.7, ask_user),required"`
	Value map[string]any `json:"value,omitempty" jsonschema:"Configuration the action uses, as an object" secret:"names"`
}

// PolicyEntryOutput is one rule or action as a policy stores it.
type PolicyEntryOutput struct {
	Type  string `json:"type"`
	Value any    `json:"value,omitempty"`
}

// ViolationDetailOutput is one context path a policy's rules constrain, with
// the compliant value when the rules name one.
type ViolationDetailOutput struct {
	Path     string `json:"path"`
	Expected any    `json:"expected,omitempty"`
}

// PolicyOutput is one policy of the policy store, as
// API::Entities::Govern::Policy renders it. ViolationDetails arrives from
// GitLab 19.7 on: GitLab derives it from the rules, and answers null for a
// policy saved before it did, which an empty list is not.
type PolicyOutput struct {
	toolutil.HintableOutput
	ID               int64                   `json:"id"`
	OrganizationID   int64                   `json:"organization_id"`
	NamespaceID      *int64                  `json:"namespace_id"`
	Name             string                  `json:"name"`
	Description      string                  `json:"description,omitempty"`
	Version          int64                   `json:"version"`
	TriggerType      string                  `json:"trigger_type"`
	Rules            []PolicyEntryOutput     `json:"rules"`
	PolicyRego       string                  `json:"policy_rego,omitempty"`
	Actions          []PolicyEntryOutput     `json:"actions"`
	PolicyScope      map[string]any          `json:"policy_scope,omitempty"`
	ScopeRego        string                  `json:"scope_rego,omitempty"`
	ScopeDimensions  []string                `json:"scope_dimensions,omitempty"`
	ViolationDetails []ViolationDetailOutput `json:"violation_details,omitzero"`
	Mode             string                  `json:"mode"`
	LifecycleState   string                  `json:"lifecycle_state"`
	CreatedAt        string                  `json:"created_at,omitempty"`
	UpdatedAt        string                  `json:"updated_at,omitempty"`
}

// PolicyListOutput holds a page of the policies of a group or an
// organization. GitLab never counts the policies, so the pagination says
// whether another page follows, by number on GitLab 19.6 and by
// next_page_token from 19.7, and no total.
type PolicyListOutput struct {
	toolutil.HintableOutput
	Policies   []PolicyOutput            `json:"policies"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// GroupPolicyListInput names the group whose policies are listed, the
// filters and the page.
type GroupPolicyListInput struct {
	GroupID        toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	TriggerType    string               `json:"trigger_type,omitempty" jsonschema:"Return only the policies that respond to this trigger, which compliance_policy.store_trigger_list describes"`
	LifecycleState string               `json:"lifecycle_state,omitempty" jsonschema:"Return only active policies (GitLab's default), only disabled ones, or all of them"`
	PolicyPageInput
}

// PolicyPageInput is the page of a policy listing. GitLab 19.7 replaced page
// with page_token and answers 400 to page, while 19.6 pages by number and
// knows no token, so both are offered and each release is sent what its own
// previous response named: next_page_token or next_page.
type PolicyPageInput struct {
	toolutil.PaginationInput
	PageToken string `json:"page_token,omitempty" jsonschema:"Next page on GitLab 19.7 and later: the next_page_token of the previous response, passed back unchanged. GitLab 19.7 refuses page, which only an older GitLab that answered next_page takes. Leave both out for the first page"`
}

// apply puts the page on a listing's query.
func (in PolicyPageInput) apply(opts *gl.ListOptions) {
	toolutil.ApplyListOptions(opts, in.PaginationInput, toolutil.KeysetPaginationInput{})
	opts.PageToken = in.PageToken
}

// OrganizationPolicyListInput names the organization whose policies are
// listed, the filters and the page.
type OrganizationPolicyListInput struct {
	OrganizationID int64   `json:"organization_id" jsonschema:"Organization ID,required"`
	TriggerType    string  `json:"trigger_type,omitempty" jsonschema:"Return only the policies that respond to this trigger, which compliance_policy.store_trigger_list describes"`
	LifecycleState string  `json:"lifecycle_state,omitempty" jsonschema:"Return only active policies (GitLab's default), only disabled ones, or all of them"`
	NamespaceIDs   []int64 `json:"namespace_ids,omitempty" jsonschema:"Return only the policies of these namespaces, usually a group and its ancestors, plus the organization-wide ones. Up to 21 IDs"`
	PolicyPageInput
}

// GroupPolicyGetInput names one policy of a group.
type GroupPolicyGetInput struct {
	GroupID  toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	PolicyID int64                `json:"policy_id" jsonschema:"Policy ID,required"`
}

// OrganizationPolicyGetInput names one policy of an organization.
type OrganizationPolicyGetInput struct {
	OrganizationID int64 `json:"organization_id" jsonschema:"Organization ID,required"`
	PolicyID       int64 `json:"policy_id" jsonschema:"Policy ID,required"`
}

// GroupPolicyDeleteInput names one policy of a group.
type GroupPolicyDeleteInput = GroupPolicyGetInput

// OrganizationPolicyDeleteInput names one policy of an organization.
type OrganizationPolicyDeleteInput = OrganizationPolicyGetInput

// PolicyCreateFields is what a new policy is made of, the same in a group and
// in an organization.
type PolicyCreateFields struct {
	Name           string         `json:"name" jsonschema:"Name of the policy, at most 255 characters and unique in the organization,required"`
	TriggerType    string         `json:"trigger_type" jsonschema:"Trigger the policy responds to, one ID compliance_policy.store_trigger_list returns. A group policy takes the deployment and environment triggers, which carry no group, on GitLab 19.5 alone,required"`
	Rules          []RuleInput    `json:"rules" jsonschema:"Rules of the policy, at least one and at most 5,required"`
	Actions        []ActionInput  `json:"actions,omitempty" jsonschema:"Actions the policy takes, at most 5"`
	Description    string         `json:"description,omitempty" jsonschema:"Description of the policy, at most 4096 characters"`
	Mode           string         `json:"mode,omitempty" jsonschema:"Enforcement mode. GitLab defaults to warn"`
	LifecycleState string         `json:"lifecycle_state,omitempty" jsonschema:"Lifecycle state. GitLab defaults to active"`
	PolicyScope    map[string]any `json:"policy_scope,omitempty" jsonschema:"Structured scope GitLab compiles into scope_rego: match_mode (all or any) and criteria such as projects, groups or compliance_frameworks. Not with scope_rego"`
	ScopeRego      string         `json:"scope_rego,omitempty" jsonschema:"Scope written directly as a Rego program, at most 4096 characters. Not with policy_scope"`
}

// PolicyUpdateFields is what an update may change. A field left out is left
// as it is; a field sent empty is sent empty, for GitLab to clear or refuse.
type PolicyUpdateFields struct {
	Name           *string         `json:"name,omitempty" jsonschema:"New name, at most 255 characters and unique in the organization"`
	Description    *string         `json:"description,omitempty" jsonschema:"New description, at most 4096 characters"`
	TriggerType    *string         `json:"trigger_type,omitempty" jsonschema:"New trigger, one ID compliance_policy.store_trigger_list returns. A group policy takes the deployment and environment triggers, which carry no group, on GitLab 19.5 alone"`
	Rules          *[]RuleInput    `json:"rules,omitempty" jsonschema:"Rules that replace the stored ones, at most 5"`
	Actions        *[]ActionInput  `json:"actions,omitempty" jsonschema:"Actions that replace the stored ones, at most 5"`
	Mode           *string         `json:"mode,omitempty" jsonschema:"New enforcement mode"`
	LifecycleState *string         `json:"lifecycle_state,omitempty" jsonschema:"New lifecycle state"`
	PolicyScope    *map[string]any `json:"policy_scope,omitempty" jsonschema:"New structured scope GitLab compiles into scope_rego. Not with a non-empty scope_rego"`
	ScopeRego      *string         `json:"scope_rego,omitempty" jsonschema:"New scope as a Rego program, at most 4096 characters. An empty one retires an authored program and recompiles from policy_scope"`
}

// GroupPolicyCreateInput names the group a policy is created in and the
// policy.
type GroupPolicyCreateInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	PolicyCreateFields
}

// OrganizationPolicyCreateInput names the organization a policy is created
// in and the policy.
type OrganizationPolicyCreateInput struct {
	OrganizationID int64 `json:"organization_id" jsonschema:"Organization ID,required"`
	PolicyCreateFields
}

// GroupPolicyUpdateInput names one policy of a group and what to change.
type GroupPolicyUpdateInput struct {
	GroupID  toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	PolicyID int64                `json:"policy_id" jsonschema:"Policy ID,required"`
	PolicyUpdateFields
}

// OrganizationPolicyUpdateInput names one policy of an organization and what
// to change.
type OrganizationPolicyUpdateInput struct {
	OrganizationID int64 `json:"organization_id" jsonschema:"Organization ID,required"`
	PolicyID       int64 `json:"policy_id" jsonschema:"Policy ID,required"`
	PolicyUpdateFields
}

// catalogRow decodes one row of any of the three catalogs; only a trigger
// carries a kind.
type catalogRow struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// policyEntry decodes one stored rule or action.
type policyEntry struct {
	Type  string `json:"type"`
	Value any    `json:"value"`
}

// policyResponse decodes API::Entities::Govern::Policy.
type policyResponse struct {
	ID              int64          `json:"id"`
	OrganizationID  int64          `json:"organization_id"`
	NamespaceID     *int64         `json:"namespace_id"`
	Name            string         `json:"name"`
	Description     *string        `json:"description"`
	Version         int64          `json:"version"`
	TriggerType     string         `json:"trigger_type"`
	Rules           []policyEntry  `json:"rules"`
	PolicyRego      *string        `json:"policy_rego"`
	Actions         []policyEntry  `json:"actions"`
	PolicyScope     map[string]any `json:"policy_scope"`
	ScopeRego       *string        `json:"scope_rego"`
	ScopeDimensions []string       `json:"scope_dimensions"`
	Mode            string         `json:"mode"`
	LifecycleState  string         `json:"lifecycle_state"`
	CreatedAt       *time.Time     `json:"created_at"`
	UpdatedAt       *time.Time     `json:"updated_at"`

	ViolationDetails []ViolationDetailOutput `json:"violation_details"`
}

// policyListQuery is the query of a policy listing: the page client-go's
// ListOptions encodes and the three filters GitLab declares, each
// sent only when set. namespace_ids is the organization listing's alone.
type policyListQuery struct {
	gl.ListOptions
	TriggerType    string  `url:"trigger_type,omitempty" json:"trigger_type,omitempty"`
	LifecycleState string  `url:"lifecycle_state,omitempty" json:"lifecycle_state,omitempty"`
	NamespaceIDs   []int64 `url:"namespace_ids[],omitempty" json:"namespace_ids,omitempty"`
}

// policyCreateBody is the documented POST body, sent as JSON so a rule's or
// an action's value keeps its type.
type policyCreateBody struct {
	Name           string         `json:"name"`
	TriggerType    string         `json:"trigger_type"`
	Rules          []RuleInput    `json:"rules"`
	Actions        []ActionInput  `json:"actions,omitempty"`
	Description    string         `json:"description,omitempty"`
	Mode           string         `json:"mode,omitempty"`
	LifecycleState string         `json:"lifecycle_state,omitempty"`
	PolicyScope    map[string]any `json:"policy_scope,omitempty"`
	ScopeRego      string         `json:"scope_rego,omitempty"`
}

// ListTriggers lists the triggers a policy can respond to, through
// GET /security/policy_store/triggers.
func ListTriggers(ctx context.Context, client *gitlabclient.Client, _ TriggerListInput) (TriggerListOutput, error) {
	rows, err := listCatalog(ctx, client, opListPolicyTriggers, policyStoreTriggersPath)
	if err != nil {
		return TriggerListOutput{}, err
	}
	out := TriggerListOutput{Triggers: make([]TriggerOutput, 0, len(rows))}
	for _, row := range rows {
		out.Triggers = append(out.Triggers, TriggerOutput(row))
	}
	return out, nil
}

// ListActionKinds lists the actions a policy can take, through
// GET /security/policy_store/actions.
func ListActionKinds(ctx context.Context, client *gitlabclient.Client, _ ActionKindListInput) (ActionKindListOutput, error) {
	rows, err := listCatalog(ctx, client, opListPolicyActions, policyStoreActionsPath)
	if err != nil {
		return ActionKindListOutput{}, err
	}
	return ActionKindListOutput{Actions: catalogEntries(rows)}, nil
}

// ListRuleKinds lists the rule kinds a policy can be built from, through
// GET /security/policy_store/rules.
func ListRuleKinds(ctx context.Context, client *gitlabclient.Client, _ RuleKindListInput) (RuleKindListOutput, error) {
	rows, err := listCatalog(ctx, client, opListPolicyRules, policyStoreRulesPath)
	if err != nil {
		return RuleKindListOutput{}, err
	}
	return RuleKindListOutput{Rules: catalogEntries(rows)}, nil
}

// ListGroupPolicies lists the policies of a group, through
// GET /groups/:id/security/policy_store.
func ListGroupPolicies(ctx context.Context, client *gitlabclient.Client, in GroupPolicyListInput) (PolicyListOutput, error) {
	if in.GroupID == "" {
		return PolicyListOutput{}, toolutil.WrapErrWithMessage(opListGroupPolicies, toolutil.ErrFieldRequired("group_id"))
	}
	query := policyListQuery{TriggerType: in.TriggerType, LifecycleState: in.LifecycleState}
	in.apply(&query.ListOptions)
	return listPolicies(ctx, client, opListGroupPolicies, groupPolicyStorePathFormat, groupScope(in.GroupID), &query)
}

// ListOrganizationPolicies lists the policies of an organization, through
// GET /organizations/:id/security/policy_store.
func ListOrganizationPolicies(ctx context.Context, client *gitlabclient.Client, in OrganizationPolicyListInput) (PolicyListOutput, error) {
	if in.OrganizationID <= 0 {
		return PolicyListOutput{}, toolutil.ErrRequiredInt64(opListOrganizationPolicies, "organization_id")
	}
	query := policyListQuery{TriggerType: in.TriggerType, LifecycleState: in.LifecycleState, NamespaceIDs: in.NamespaceIDs}
	in.apply(&query.ListOptions)
	return listPolicies(ctx, client, opListOrganizationPolicies, organizationPolicyStorePathFormat, organizationScope(in.OrganizationID), &query)
}

// GetGroupPolicy reads one policy of a group, through
// GET /groups/:id/security/policy_store/:policy_id.
func GetGroupPolicy(ctx context.Context, client *gitlabclient.Client, in GroupPolicyGetInput) (PolicyOutput, error) {
	if err := checkGroupPolicy(opGetGroupPolicy, in.GroupID, in.PolicyID); err != nil {
		return PolicyOutput{}, err
	}
	return getPolicy(ctx, client, opGetGroupPolicy, groupPolicyPathFormat, groupScope(in.GroupID), in.PolicyID)
}

// GetOrganizationPolicy reads one policy of an organization, through
// GET /organizations/:id/security/policy_store/:policy_id.
func GetOrganizationPolicy(ctx context.Context, client *gitlabclient.Client, in OrganizationPolicyGetInput) (PolicyOutput, error) {
	if err := checkOrganizationPolicy(opGetOrganizationPolicy, in.OrganizationID, in.PolicyID); err != nil {
		return PolicyOutput{}, err
	}
	return getPolicy(ctx, client, opGetOrganizationPolicy, organizationPolicyPathFormat, organizationScope(in.OrganizationID), in.PolicyID)
}

// CreateGroupPolicy creates a policy in a group, through
// POST /groups/:id/security/policy_store.
func CreateGroupPolicy(ctx context.Context, client *gitlabclient.Client, in GroupPolicyCreateInput) (PolicyOutput, error) {
	if in.GroupID == "" {
		return PolicyOutput{}, toolutil.WrapErrWithMessage(opCreateGroupPolicy, toolutil.ErrFieldRequired("group_id"))
	}
	body, err := createBody(opCreateGroupPolicy, in.PolicyCreateFields)
	if err != nil {
		return PolicyOutput{}, err
	}
	return createPolicy(ctx, client, opCreateGroupPolicy, groupPolicyStorePathFormat, groupScope(in.GroupID), body)
}

// CreateOrganizationPolicy creates a policy in an organization, through
// POST /organizations/:id/security/policy_store.
func CreateOrganizationPolicy(ctx context.Context, client *gitlabclient.Client, in OrganizationPolicyCreateInput) (PolicyOutput, error) {
	if in.OrganizationID <= 0 {
		return PolicyOutput{}, toolutil.ErrRequiredInt64(opCreateOrganizationPolicy, "organization_id")
	}
	body, err := createBody(opCreateOrganizationPolicy, in.PolicyCreateFields)
	if err != nil {
		return PolicyOutput{}, err
	}
	return createPolicy(ctx, client, opCreateOrganizationPolicy, organizationPolicyStorePathFormat, organizationScope(in.OrganizationID), body)
}

// UpdateGroupPolicy changes a policy of a group, through
// PATCH /groups/:id/security/policy_store/:policy_id.
func UpdateGroupPolicy(ctx context.Context, client *gitlabclient.Client, in GroupPolicyUpdateInput) (PolicyOutput, error) {
	if err := checkGroupPolicy(opUpdateGroupPolicy, in.GroupID, in.PolicyID); err != nil {
		return PolicyOutput{}, err
	}
	if err := checkUpdate(opUpdateGroupPolicy, in.PolicyUpdateFields); err != nil {
		return PolicyOutput{}, err
	}
	return updatePolicy(ctx, client, opUpdateGroupPolicy, groupPolicyPathFormat, groupScope(in.GroupID), in.PolicyID, in.PolicyUpdateFields)
}

// UpdateOrganizationPolicy changes a policy of an organization, through
// PATCH /organizations/:id/security/policy_store/:policy_id.
func UpdateOrganizationPolicy(ctx context.Context, client *gitlabclient.Client, in OrganizationPolicyUpdateInput) (PolicyOutput, error) {
	if err := checkOrganizationPolicy(opUpdateOrganizationPolicy, in.OrganizationID, in.PolicyID); err != nil {
		return PolicyOutput{}, err
	}
	if err := checkUpdate(opUpdateOrganizationPolicy, in.PolicyUpdateFields); err != nil {
		return PolicyOutput{}, err
	}
	return updatePolicy(ctx, client, opUpdateOrganizationPolicy, organizationPolicyPathFormat, organizationScope(in.OrganizationID), in.PolicyID, in.PolicyUpdateFields)
}

// DeleteGroupPolicy deletes a policy of a group, through
// DELETE /groups/:id/security/policy_store/:policy_id.
func DeleteGroupPolicy(ctx context.Context, client *gitlabclient.Client, in GroupPolicyDeleteInput) error {
	if err := checkGroupPolicy(opDeleteGroupPolicy, in.GroupID, in.PolicyID); err != nil {
		return err
	}
	return deletePolicy(ctx, client, opDeleteGroupPolicy, groupPolicyPathFormat, groupScope(in.GroupID), in.PolicyID)
}

// DeleteOrganizationPolicy deletes a policy of an organization, through
// DELETE /organizations/:id/security/policy_store/:policy_id.
func DeleteOrganizationPolicy(ctx context.Context, client *gitlabclient.Client, in OrganizationPolicyDeleteInput) error {
	if err := checkOrganizationPolicy(opDeleteOrganizationPolicy, in.OrganizationID, in.PolicyID); err != nil {
		return err
	}
	return deletePolicy(ctx, client, opDeleteOrganizationPolicy, organizationPolicyPathFormat, organizationScope(in.OrganizationID), in.PolicyID)
}

// listCatalog reads one of the three catalogs, which GitLab answers whole and
// unpaged.
func listCatalog(ctx context.Context, client *gitlabclient.Client, op, path string) ([]catalogRow, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, toolutil.WrapErr(op, err)
	}
	var rows []catalogRow
	if _, err = client.GL().Do(req, &rows); err != nil {
		return nil, policyStoreError(op, err)
	}
	return rows, nil
}

// listPolicies sends a policy listing of the scope pathFormat names.
func listPolicies(ctx context.Context, client *gitlabclient.Client, op, pathFormat, scope string, query *policyListQuery) (PolicyListOutput, error) {
	if err := ctx.Err(); err != nil {
		return PolicyListOutput{}, err
	}
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(pathFormat, scope), query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return PolicyListOutput{}, toolutil.WrapErr(op, err)
	}
	var page []policyResponse
	resp, err := client.GL().Do(req, &page)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
			return PolicyListOutput{}, toolutil.WrapErrWithHint(op, err, hintPolicyStoreListing)
		}
		return PolicyListOutput{}, policyStoreError(op, err)
	}
	out := PolicyListOutput{Policies: make([]PolicyOutput, 0, len(page)), Pagination: policyPagination(resp)}
	for i := range page {
		out.Policies = append(out.Policies, toPolicyOutput(&page[i]))
	}
	return out, nil
}

// policyPagination reads the page of a policy listing: the page numbers of
// GitLab 19.6, or the token 19.7 names the next page by. The token sits in
// X-Next-Page too, where a token of digits alone would read as a page number,
// so a response that names one has no next page.
func policyPagination(resp *gl.Response) toolutil.PaginationOutput {
	page := toolutil.PaginationFromResponse(resp)
	if token := resp.Header.Get(nextPageTokenHeader); token != "" {
		page.NextPage, page.NextPageToken, page.HasMore = 0, token, true
	}
	return page
}

// getPolicy reads one policy of the scope pathFormat names.
func getPolicy(ctx context.Context, client *gitlabclient.Client, op, pathFormat, scope string, policyID int64) (PolicyOutput, error) {
	if err := ctx.Err(); err != nil {
		return PolicyOutput{}, err
	}
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(pathFormat, scope, policyID), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return PolicyOutput{}, toolutil.WrapErr(op, err)
	}
	var policy policyResponse
	if _, err = client.GL().Do(req, &policy); err != nil {
		return PolicyOutput{}, policyStoreError(op, err)
	}
	return toPolicyOutput(&policy), nil
}

// createPolicy sends the creation of a policy in the scope pathFormat names.
func createPolicy(ctx context.Context, client *gitlabclient.Client, op, pathFormat, scope string, body policyCreateBody) (PolicyOutput, error) {
	if err := ctx.Err(); err != nil {
		return PolicyOutput{}, err
	}
	req, err := client.GL().NewRequest(http.MethodPost, fmt.Sprintf(pathFormat, scope), body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return PolicyOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	var policy policyResponse
	if _, err = client.GL().Do(req, &policy); err != nil {
		return PolicyOutput{}, policyStoreError(op, err)
	}
	return toPolicyOutput(&policy), nil
}

// updatePolicy sends the change of a policy of the scope pathFormat names.
func updatePolicy(ctx context.Context, client *gitlabclient.Client, op, pathFormat, scope string, policyID int64, body PolicyUpdateFields) (PolicyOutput, error) {
	if err := ctx.Err(); err != nil {
		return PolicyOutput{}, err
	}
	req, err := client.GL().NewRequest(http.MethodPatch, fmt.Sprintf(pathFormat, scope, policyID), body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return PolicyOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	var policy policyResponse
	if _, err = client.GL().Do(req, &policy); err != nil {
		return PolicyOutput{}, policyStoreError(op, err)
	}
	return toPolicyOutput(&policy), nil
}

// deletePolicy sends the deletion of a policy of the scope pathFormat names,
// which GitLab answers with 204.
func deletePolicy(ctx context.Context, client *gitlabclient.Client, op, pathFormat, scope string, policyID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	req, err := client.GL().NewRequest(http.MethodDelete, fmt.Sprintf(pathFormat, scope, policyID), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErrWithMessage(op, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return policyStoreError(op, err)
	}
	return nil
}

// groupScope spells a group's ID or path as the one path segment it is.
func groupScope(group toolutil.StringOrInt) string {
	return gl.PathEscape(string(group))
}

// organizationScope spells an organization's ID as its path segment.
func organizationScope(organizationID int64) string {
	return strconv.FormatInt(organizationID, 10)
}

// checkGroupPolicy refuses a call that does not name the group and the policy.
func checkGroupPolicy(op string, group toolutil.StringOrInt, policyID int64) error {
	if group == "" {
		return toolutil.WrapErrWithMessage(op, toolutil.ErrFieldRequired("group_id"))
	}
	if policyID <= 0 {
		return toolutil.ErrRequiredInt64(op, "policy_id")
	}
	return nil
}

// checkOrganizationPolicy refuses a call that does not name the organization
// and the policy.
func checkOrganizationPolicy(op string, organizationID, policyID int64) error {
	if organizationID <= 0 {
		return toolutil.ErrRequiredInt64(op, "organization_id")
	}
	if policyID <= 0 {
		return toolutil.ErrRequiredInt64(op, "policy_id")
	}
	return nil
}

// createBody checks a new policy and builds the body that creates it. GitLab
// refuses a policy without a rule, an entry without a type and both scope
// forms at once, so each is refused here before anything is sent.
func createBody(op string, in PolicyCreateFields) (policyCreateBody, error) {
	if in.Name == "" {
		return policyCreateBody{}, toolutil.ErrRequiredString(op, "name")
	}
	if in.TriggerType == "" {
		return policyCreateBody{}, toolutil.ErrRequiredString(op, "trigger_type")
	}
	if len(in.Rules) == 0 {
		return policyCreateBody{}, fmt.Errorf("%s: %s", op, errPolicyCreateNeedsRules)
	}
	if err := checkEntries(op, in.Rules, in.Actions); err != nil {
		return policyCreateBody{}, err
	}
	if in.PolicyScope != nil && in.ScopeRego != "" {
		return policyCreateBody{}, fmt.Errorf("%s: %s", op, errPolicyScopeAndRegoExclusive)
	}
	return policyCreateBody(in), nil
}

// checkUpdate refuses an update that names nothing to change, which GitLab
// answers 400 (at_least_one_of), an entry without a type, and both scope
// forms at once. A field counts as named when it was sent, empty or not.
func checkUpdate(op string, in PolicyUpdateFields) error {
	if in.Name == nil && in.Description == nil && in.TriggerType == nil && in.Rules == nil && in.Actions == nil &&
		in.Mode == nil && in.LifecycleState == nil && in.PolicyScope == nil && in.ScopeRego == nil {
		return errors.New(op + ": " + errPolicyUpdateNamesNothing)
	}
	var rules []RuleInput
	if in.Rules != nil {
		rules = *in.Rules
	}
	var actions []ActionInput
	if in.Actions != nil {
		actions = *in.Actions
	}
	if err := checkEntries(op, rules, actions); err != nil {
		return err
	}
	if in.PolicyScope != nil && in.ScopeRego != nil && *in.ScopeRego != "" {
		return fmt.Errorf("%s: %s", op, errPolicyScopeAndRegoExclusive)
	}
	return nil
}

// checkEntries refuses a rule or an action without a type, which GitLab
// requires of every entry.
func checkEntries(op string, rules []RuleInput, actions []ActionInput) error {
	for _, rule := range rules {
		if rule.Type == "" {
			return fmt.Errorf("%s: %s", op, errPolicyEntryNeedsType)
		}
	}
	for _, action := range actions {
		if action.Type == "" {
			return fmt.Errorf("%s: %s", op, errPolicyEntryNeedsType)
		}
	}
	return nil
}

// catalogEntries converts the rows of the action or rule catalog.
func catalogEntries(rows []catalogRow) []CatalogEntryOutput {
	out := make([]CatalogEntryOutput, 0, len(rows))
	for _, row := range rows {
		out = append(out, CatalogEntryOutput{ID: row.ID, Name: row.Name})
	}
	return out
}

// toPolicyOutput converts a decoded policy, its times in RFC 3339 and its
// entry lists never nil, so the structured output carries [] and not null.
func toPolicyOutput(p *policyResponse) PolicyOutput {
	out := PolicyOutput{
		ID: p.ID, OrganizationID: p.OrganizationID, NamespaceID: p.NamespaceID, Name: p.Name,
		Version: p.Version, TriggerType: p.TriggerType, PolicyScope: p.PolicyScope,
		ScopeDimensions: p.ScopeDimensions, ViolationDetails: p.ViolationDetails,
		Mode: p.Mode, LifecycleState: p.LifecycleState,
		Rules: toEntries(p.Rules), Actions: toEntries(p.Actions),
		CreatedAt: toolutil.RFC3339Ptr(p.CreatedAt), UpdatedAt: toolutil.RFC3339Ptr(p.UpdatedAt),
	}
	if p.Description != nil {
		out.Description = *p.Description
	}
	if p.PolicyRego != nil {
		out.PolicyRego = *p.PolicyRego
	}
	if p.ScopeRego != nil {
		out.ScopeRego = *p.ScopeRego
	}
	return out
}

// toEntries converts stored rules or actions.
func toEntries(entries []policyEntry) []PolicyEntryOutput {
	out := make([]PolicyEntryOutput, 0, len(entries))
	for _, entry := range entries {
		out = append(out, PolicyEntryOutput(entry))
	}
	return out
}

// policyStoreError names what the caller can do about a refusal: a 404 lists
// the switches the experiment depends on beside an unknown object, a
// permission refusal what the store requires, a 400 the documented limits,
// and the 422 GitLab.com answers an organization policy created in its
// default organization says so; any other error keeps GitLab's own words.
func policyStoreError(op string, err error) error {
	if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
		return toolutil.WrapErrWithHint(op, err, hintPolicyStoreNotFound)
	}
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err, hintPolicyStoreRefused)
	}
	if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
		return toolutil.WrapErrWithHint(op, err, hintPolicyStoreInvalid)
	}
	if op == opCreateOrganizationPolicy {
		return toolutil.WrapErrWithStatusHint(op, err, http.StatusUnprocessableEntity, hintPolicyStoreDefault)
	}
	return toolutil.WrapErrWithMessage(op, err)
}
