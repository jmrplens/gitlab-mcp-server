// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliancepolicy

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestFormatCatalogs_RenderEveryRowOrSayNoneExist asserts that each catalog
// renders one row per entry with its id as a code span, and that an empty
// catalog is the one sentence saying so.
func TestFormatCatalogs_RenderEveryRowOrSayNoneExist(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want []string
	}{
		{
			name: "triggers",
			got:  FormatTriggerListMarkdown(TriggerListOutput{Triggers: []TriggerOutput{{ID: "project.after_create", Name: "Project | created", Kind: "event"}}}),
			want: []string{"## Policy Store Triggers (1)", "`project.after_create`", "Project &#124; created", "event", actionStoreGroupCreate},
		},
		{
			name: "actions",
			got:  FormatActionKindListMarkdown(ActionKindListOutput{Actions: []CatalogEntryOutput{{ID: "block", Name: "Block"}}}),
			want: []string{"## Policy Store Actions (1)", "`block`", "Block", actionStoreRuleList},
		},
		{
			name: "rules",
			got:  FormatRuleKindListMarkdown(RuleKindListOutput{Rules: []CatalogEntryOutput{{ID: "custom", Name: "Custom"}}}),
			want: []string{"## Policy Store Rule Kinds (1)", "`custom`", "Custom", actionStoreActionList},
		},
		{name: "no triggers", got: FormatTriggerListMarkdown(TriggerListOutput{}), want: []string{toolutil.EmptyMessage("policy store triggers")}},
		{name: "no actions", got: FormatActionKindListMarkdown(ActionKindListOutput{}), want: []string{toolutil.EmptyMessage("policy store actions")}},
		{name: "no rules", got: FormatRuleKindListMarkdown(RuleKindListOutput{}), want: []string{toolutil.EmptyMessage("policy store rule kinds")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, want := range tc.want {
				if !strings.Contains(tc.got, want) {
					t.Errorf("markdown does not contain %q:\n%s", want, tc.got)
				}
			}
		})
	}
}

// TestFormatPolicyListMarkdown_NamesTheOwnerAndSaysMoreFollow asserts that a
// page of policies escapes the name, names the group that owns a policy or
// the organization when none does, and says more follow when GitLab named a
// next page without a total.
func TestFormatPolicyListMarkdown_NamesTheOwnerAndSaysMoreFollow(t *testing.T) {
	group := int64(5)
	out := PolicyListOutput{
		Policies: []PolicyOutput{
			{ID: 7, Name: "Block | settings", TriggerType: "project.after_create", Mode: "warn", LifecycleState: "active", Version: 2, NamespaceID: &group},
			{ID: 8, Name: "Org wide", TriggerType: "deployment_requested", Mode: "enforce", LifecycleState: "disabled", Version: 1},
		},
		Pagination: toolutil.PaginationOutput{Page: 1, NextPage: 2, HasMore: true},
	}
	got := FormatPolicyListMarkdown(out)
	if missing := missingFrom(got, "2 shown, more available", "Block &#124; settings", "| 5 |", "| organization |", "`deployment_requested`", actionStoreGroupGet, actionStoreOrganizationGet); len(missing) > 0 {
		t.Errorf("markdown does not contain %q:\n%s", missing, got)
	}
	if empty := FormatPolicyListMarkdown(PolicyListOutput{}); empty != toolutil.EmptyMessage("security policies in the policy store") {
		t.Errorf("empty list = %q, want the empty message", empty)
	}
}

// TestFormatPolicyMarkdown_FollowsThePolicyWithItsScopesActions asserts that
// a policy card shows its entries with their values as JSON and its Rego in
// fences, and that the hints name the group actions for a group's policy and
// the organization actions for any other.
func TestFormatPolicyMarkdown_FollowsThePolicyWithItsScopesActions(t *testing.T) {
	group := int64(5)
	policy := PolicyOutput{
		ID: 7, OrganizationID: 1, NamespaceID: &group, Name: "Block", TriggerType: "project.after_create",
		Mode: "enforce", LifecycleState: "active", Version: 2, Description: "keeps settings",
		Rules:           []PolicyEntryOutput{{Type: "custom", Value: "package governance"}, {Type: "calendar", Value: map[string]any{"days": []any{"monday"}}}},
		Actions:         []PolicyEntryOutput{{Type: "block"}},
		PolicyScope:     map[string]any{"match_mode": "any"},
		ScopeDimensions: []string{"projects"},
		ViolationDetails: []ViolationDetailOutput{
			{Path: "project.settings.visibility", Expected: "private"}, {Path: "project.settings.squash_option"},
		},
		PolicyRego: "package governance\n", ScopeRego: "package gitlab.scope\n",
		CreatedAt: "2026-08-07T13:56:32Z",
	}
	got := FormatPolicyMarkdown(policy)
	if missing := missingFrom(got,
		"## Policy: Block", "**Group ID**: 5", "`project.after_create`", "keeps settings", "projects",
		"### Rules", `"package governance"`, `{"days":["monday"]}`, "### Actions", "| `block` | - |",
		"### Violation details", "| `project.settings.visibility` | `\"private\"` |", "| `project.settings.squash_option` | - |",
		`{"match_mode":"any"}`, "```rego", actionStoreGroupUpdate, actionStoreGroupList,
	); len(missing) > 0 {
		t.Errorf("markdown does not contain %q:\n%s", missing, got)
	}
	if strings.Contains(got, actionStoreOrganizationUpdate) {
		t.Errorf("a group's policy names the organization update:\n%s", got)
	}

	policy.NamespaceID, policy.Rules, policy.Actions, policy.ViolationDetails = nil, nil, nil, nil
	policy.ScopeDimensions, policy.PolicyScope = nil, nil
	org := FormatPolicyMarkdown(policy)
	if !strings.Contains(org, actionStoreOrganizationUpdate) || strings.Contains(org, actionStoreGroupUpdate) || strings.Contains(org, "Group ID") {
		t.Errorf("an organization policy is not followed by the organization actions alone:\n%s", org)
	}
	if strings.Contains(org, "### Rules") || strings.Contains(org, "### Actions") || strings.Contains(org, "### Violation details") {
		t.Errorf("a policy with no entries writes an empty entry table:\n%s", org)
	}
	if strings.Contains(org, "Scope dimensions") || strings.Contains(org, "Policy scope") {
		t.Errorf("a policy with no scope writes an empty one:\n%s", org)
	}
}

// missingFrom lists the substrings of wants that text does not contain, so a
// failure names every one at once.
func missingFrom(text string, wants ...string) []string {
	var missing []string
	for _, want := range wants {
		if !strings.Contains(text, want) {
			missing = append(missing, want)
		}
	}
	return missing
}

// TestPolicyJSON_UnencodableValue_FallsBackToItsPrintedForm asserts that a
// value encoding/json refuses still renders, as fmt prints it.
func TestPolicyJSON_UnencodableValue_FallsBackToItsPrintedForm(t *testing.T) {
	if got := policyJSON(func() {}); !strings.HasPrefix(got, "0x") {
		t.Errorf("policyJSON(func) = %q, want the printed pointer", got)
	}
}
