// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliancepolicy

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical action IDs the hints name, the one form every surface resolves.
const (
	actionUpdate   = "compliance_policy.update"
	actionGroupGet = "group.get"
)

// cspNotSet is what the card shows when no namespace hosts the centralized
// compliance security policy project. It is an answer rather than a missing
// value, so it is written instead of the ID and not beside it.
const cspNotSet = "not set"

// FormatOutputMarkdown renders the instance compliance policy settings as the
// card of one object: the namespace that hosts the centralized compliance
// security policy (CSP) project, or the statement that none does.
func FormatOutputMarkdown(out Output) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Compliance Policy Settings")
	if out.CSPNamespaceID != nil {
		c.Int("CSP Namespace ID", *out.CSPNamespaceID)
	} else {
		c.Field("CSP Namespace ID", cspNotSet)
	}
	c.End(
		toolutil.HintAction(actionUpdate, "bind the compliance security policy project to a top-level group"),
		toolutil.HintAction(actionGroupGet, "read the group this namespace ID names"),
	)
	return b.String()
}

// FormatTriggerListMarkdown renders the triggers a policy can respond to.
func FormatTriggerListMarkdown(out TriggerListOutput) string {
	if len(out.Triggers) == 0 {
		return toolutil.EmptyMessage("policy store triggers")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Policy Store Triggers", len(out.Triggers), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Kind"))
	for _, t := range out.Triggers {
		b.WriteString(toolutil.MarkdownTableRow(toolutil.MdCodeSpanCell(t.ID), toolutil.EscapeMdTableCell(t.Name), toolutil.EscapeMdTableCell(t.Kind)))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionStoreGroupCreate, "create a group policy with one of these as trigger_type"),
		toolutil.HintAction(actionStoreOrganizationCreate, "create an organization policy with one of these as trigger_type"),
	)
	return b.String()
}

// FormatActionKindListMarkdown renders the actions a policy can take.
func FormatActionKindListMarkdown(out ActionKindListOutput) string {
	return formatCatalog(out.Actions, "Policy Store Actions", "policy store actions",
		toolutil.HintAction(actionStoreRuleList, "list the rule kinds a policy can be built from"))
}

// FormatRuleKindListMarkdown renders the rule kinds a policy can be built
// from.
func FormatRuleKindListMarkdown(out RuleKindListOutput) string {
	return formatCatalog(out.Rules, "Policy Store Rule Kinds", "policy store rule kinds",
		toolutil.HintAction(actionStoreActionList, "list the actions a policy can take"))
}

// formatCatalog renders the action or the rule catalog, whose ids are what a
// policy's entries name, so they are code spans.
func formatCatalog(entries []CatalogEntryOutput, title, resource string, hints ...string) string {
	if len(entries) == 0 {
		return toolutil.EmptyMessage(resource)
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, title, len(entries), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name"))
	for _, e := range entries {
		b.WriteString(toolutil.MarkdownTableRow(toolutil.MdCodeSpanCell(e.ID), toolutil.EscapeMdTableCell(e.Name)))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false, hints...)
	return b.String()
}

// FormatPolicyListMarkdown renders a page of the policies of a group or an
// organization. A policy carries no web URL, so the table has no link.
func FormatPolicyListMarkdown(out PolicyListOutput) string {
	if len(out.Policies) == 0 {
		return toolutil.EmptyMessage("security policies in the policy store")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Policy Store Policies", len(out.Policies), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Trigger", "Mode", "State", "Version", "Group"))
	for _, p := range out.Policies {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(p.ID, 10),
			toolutil.EscapeMdTableCell(p.Name),
			toolutil.MdCodeSpanCell(p.TriggerType),
			toolutil.EscapeMdTableCell(p.Mode),
			toolutil.EscapeMdTableCell(p.LifecycleState),
			strconv.FormatInt(p.Version, 10),
			policyOwner(p.NamespaceID),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionStoreGroupGet, "read one group policy with its rules, actions and Rego"),
		toolutil.HintAction(actionStoreOrganizationGet, "read one organization policy with its rules, actions and Rego"),
	)
	return b.String()
}

// policyOwner names who owns a policy in a table cell: the group's ID, or
// the organization when GitLab names no group, which it does for an
// organization-wide policy and for a group the caller cannot view.
func policyOwner(namespaceID *int64) string {
	if namespaceID == nil {
		return "organization"
	}
	return strconv.FormatInt(*namespaceID, 10)
}

// FormatPolicyMarkdown renders one policy as a card: its identity, its
// entries as tables, and the two Rego programs as fenced blocks. A policy a
// group owns is followed by the group actions, any other by the organization
// actions.
func FormatPolicyMarkdown(out PolicyOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Policy: "+out.Name)
	c.Int("ID", out.ID)
	c.Int("Organization ID", out.OrganizationID)
	if out.NamespaceID != nil {
		c.Int("Group ID", *out.NamespaceID)
	}
	c.Code("Trigger", out.TriggerType)
	c.Field("Mode", out.Mode)
	c.Field("Lifecycle state", out.LifecycleState)
	c.Int("Version", out.Version)
	c.Text("Description", out.Description)
	c.Time("Created", out.CreatedAt)
	c.Time("Updated", out.UpdatedAt)
	if len(out.ScopeDimensions) > 0 {
		c.Field("Scope dimensions", strings.Join(out.ScopeDimensions, ", "))
	}
	writeEntries(c, "Rules", out.Rules)
	writeEntries(c, "Actions", out.Actions)
	writeViolationDetails(c, out.ViolationDetails)
	if len(out.PolicyScope) > 0 {
		c.Fence("Policy scope", "json", policyJSON(out.PolicyScope))
	}
	c.Fence("Policy Rego", "rego", out.PolicyRego)
	c.Fence("Scope Rego", "rego", out.ScopeRego)
	if out.NamespaceID != nil {
		c.End(
			toolutil.HintAction(actionStoreGroupUpdate, "change this policy, or disable it with lifecycle_state"),
			toolutil.HintAction(actionStoreGroupList, "list the group's other policies"),
		)
		return b.String()
	}
	c.End(
		toolutil.HintAction(actionStoreOrganizationUpdate, "change this policy, or disable it with lifecycle_state"),
		toolutil.HintAction(actionStoreOrganizationList, "list the organization's other policies"),
	)
	return b.String()
}

// writeEntries writes a policy's rules or actions as a table of each entry's
// type and value, the value as the JSON GitLab stored, in a code span.
func writeEntries(c *toolutil.Card, title string, entries []PolicyEntryOutput) {
	if len(entries) == 0 {
		return
	}
	table := c.Table(title, "Type", "Value")
	for _, e := range entries {
		value := "-"
		if e.Value != nil {
			value = toolutil.MdCodeSpanCell(policyJSON(e.Value))
		}
		table.Row(toolutil.MdCodeSpanCell(e.Type), value)
	}
}

// writeViolationDetails writes the context paths a policy's rules constrain
// as a table, the compliant value as JSON, or a dash when the rules name none.
func writeViolationDetails(c *toolutil.Card, details []ViolationDetailOutput) {
	if len(details) == 0 {
		return
	}
	table := c.Table("Violation details", "Path", "Expected")
	for _, d := range details {
		expected := "-"
		if d.Expected != nil {
			expected = toolutil.MdCodeSpanCell(policyJSON(d.Expected))
		}
		table.Row(toolutil.MdCodeSpanCell(d.Path), expected)
	}
}

// policyJSON renders a value GitLab stored as compact JSON, or as Go would
// print it when it does not encode, which a decoded JSON value always does.
func policyJSON(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}

func init() {
	toolutil.RegisterMarkdown(FormatOutputMarkdown)         // Output
	toolutil.RegisterMarkdown(FormatTriggerListMarkdown)    // TriggerListOutput
	toolutil.RegisterMarkdown(FormatActionKindListMarkdown) // ActionKindListOutput
	toolutil.RegisterMarkdown(FormatRuleKindListMarkdown)   // RuleKindListOutput
	toolutil.RegisterMarkdown(FormatPolicyListMarkdown)     // PolicyListOutput
	toolutil.RegisterMarkdown(FormatPolicyMarkdown)         // PolicyOutput
	toolutil.RegisterMarkdown(FormatToolCallSnapshotMarkdown)
}
