// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package billingadmin

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The billing actions the tables and cards below point to.
const (
	actionSubscriptionUpdate = "admin.namespace_subscription_update"
	actionSubscriptionGet    = "admin.namespace_subscription_get"
	actionExclusionDelete    = "admin.storage_limit_exclusion_delete"
	actionAddOnUpdate        = "admin.namespace_add_on_purchase_update"
)

// labelNamespaceID heads the namespace ID in the tables and cards below.
const labelNamespaceID = "Namespace ID"

// FormatSubscriptionMarkdown renders a namespace's subscription as the card
// of one object, with what GitLab sent of its plan, seats and billing period.
func FormatSubscriptionMarkdown(out SubscriptionOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Namespace Subscription")
	plan := c.Sub("Plan")
	plan.Code("Code", deref(out.Plan.Code))
	plan.Field("Name", deref(out.Plan.Name))
	plan.BoolPtr("Trial", out.Plan.Trial)
	plan.BoolPtr("Auto Renew", out.Plan.AutoRenew)
	plan.BoolPtr("Upgradable", out.Plan.Upgradable)
	plan.BoolPtr("Exclude Guests", out.Plan.ExcludeGuests)
	usage := c.Sub("Usage")
	usage.Field("Seats in Subscription", count(out.Usage.SeatsInSubscription))
	usage.Field("Seats in Use", count(out.Usage.SeatsInUse))
	usage.Field("Max Seats Used", count(out.Usage.MaxSeatsUsed))
	usage.Field("Seats Owed", count(out.Usage.SeatsOwed))
	billing := c.Sub("Billing")
	billing.Time("Start Date", deref(out.Billing.SubscriptionStartDate))
	billing.Time("End Date", deref(out.Billing.SubscriptionEndDate))
	billing.Time("Trial Ends On", deref(out.Billing.TrialEndsOn))
	c.End(toolutil.HintAction(actionSubscriptionUpdate, "change the subscription's plan, seats or dates"))
	return b.String()
}

// FormatNamespaceMarkdown renders a namespace with its plan settings as the
// card of one object.
func FormatNamespaceMarkdown(out NamespaceOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Namespace "+out.FullPath)
	c.Int("ID", out.ID)
	c.Field("Name", out.Name)
	c.Field("Kind", out.Kind)
	c.Code("Full Path", out.FullPath)
	c.Field("Plan", out.Plan)
	c.Field("Compute Minutes Limit", count(out.SharedRunnersMinutesLimit))
	c.Field("Extra Compute Minutes", count(out.ExtraSharedRunnersMinutesLimit))
	c.Field("Additional Storage (MiB)", count(out.AdditionalPurchasedStorageSize))
	c.Time("Additional Storage Ends On", deref(out.AdditionalPurchasedStorageEndsOn))
	c.Field("Billable Members", count(out.BillableMembersCount))
	c.Field("Seats in Use", count(out.SeatsInUse))
	c.Field("Max Seats Used", count(out.MaxSeatsUsed))
	c.Time("End Date", deref(out.EndDate))
	c.BoolPtr("Trial", out.Trial)
	c.Time("Trial Ends On", deref(out.TrialEndsOn))
	c.End(toolutil.HintAction(actionSubscriptionGet, "read the namespace's subscription"))
	return b.String()
}

// FormatMinutesCreateMarkdown renders the recorded compute minute packs as a
// table.
func FormatMinutesCreateMarkdown(out MinutesCreateOutput) string {
	if len(out.Packs) == 0 {
		return toolutil.EmptyMessage("compute minute packs")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Compute Minute Packs", len(out.Packs), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader(labelNamespaceID, "Minutes", "Expires", "Purchase"))
	for _, p := range out.Packs {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(p.NamespaceID, 10),
			strconv.FormatInt(p.NumberOfMinutes, 10),
			toolutil.FormatTime(p.ExpiresAt),
			toolutil.EscapeMdTableCell(p.PurchaseXID),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false)
	return b.String()
}

// FormatMinutesMoveMarkdown renders GitLab's acceptance of a move of compute
// minute packs as a card.
func FormatMinutesMoveMarkdown(out MinutesMoveOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Compute Minutes Move")
	c.Code("From Namespace", out.NamespaceID)
	c.Code("To Namespace", out.TargetID)
	c.Field("Message", out.Message)
	c.End()
	return b.String()
}

// FormatExclusionListMarkdown renders a page of storage limit exclusions as
// a table.
func FormatExclusionListMarkdown(out ExclusionListOutput) string {
	if len(out.Exclusions) == 0 {
		return toolutil.EmptyMessage("storage limit exclusions")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Storage Limit Exclusions", len(out.Exclusions), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", labelNamespaceID, "Namespace", "Reason"))
	for _, e := range out.Exclusions {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(e.ID, 10),
			strconv.FormatInt(e.NamespaceID, 10),
			toolutil.EscapeMdTableCell(e.NamespaceName),
			toolutil.EscapeMdTableCell(e.Reason),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionExclusionDelete, "remove a namespace's exclusion"))
	return b.String()
}

// FormatExclusionMarkdown renders one storage limit exclusion as a card.
func FormatExclusionMarkdown(out Exclusion) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Storage Limit Exclusion #"+strconv.FormatInt(out.ID, 10))
	c.Int("ID", out.ID)
	c.Int(labelNamespaceID, out.NamespaceID)
	c.Field("Namespace", out.NamespaceName)
	c.Text("Reason", out.Reason)
	c.End(toolutil.HintAction(actionExclusionDelete, "remove the exclusion"))
	return b.String()
}

// FormatAddOnPurchaseMarkdown renders a namespace's purchase of an add-on as
// a card.
func FormatAddOnPurchaseMarkdown(out AddOnPurchase) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Add-on Purchase")
	c.Field("Add-on", out.AddOnName)
	c.Int(labelNamespaceID, out.NamespaceID)
	c.Field("Namespace", out.NamespaceName)
	c.Int("Quantity", out.Quantity)
	c.Time("Started On", out.StartedOn)
	c.Time("Expires On", out.ExpiresOn)
	c.Code("Purchase", out.PurchaseXID)
	c.Bool("Trial", out.Trial)
	c.End(toolutil.HintAction(actionAddOnUpdate, "change the purchase's seats or dates"))
	return b.String()
}

// FormatCreditCardMarkdown renders the record of a user's card validation as
// a card, which carries nothing of the card itself.
func FormatCreditCardMarkdown(out CreditCardOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Credit Card Validation")
	c.Int("User ID", out.UserID)
	c.Time("Validated At", out.CreditCardValidatedAt)
	c.End()
	return b.String()
}

// deref is the value a pointer GitLab may send null points to, or nothing.
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// count is a number GitLab may send null, or nothing.
func count(n *int64) string {
	if n == nil {
		return ""
	}
	return strconv.FormatInt(*n, 10)
}

func init() {
	toolutil.RegisterMarkdown(FormatSubscriptionMarkdown)
	toolutil.RegisterMarkdown(FormatNamespaceMarkdown)
	toolutil.RegisterMarkdown(FormatMinutesCreateMarkdown)
	toolutil.RegisterMarkdown(FormatMinutesMoveMarkdown)
	toolutil.RegisterMarkdown(FormatExclusionListMarkdown)
	toolutil.RegisterMarkdown(FormatExclusionMarkdown)
	toolutil.RegisterMarkdown(FormatAddOnPurchaseMarkdown)
	toolutil.RegisterMarkdown(FormatCreditCardMarkdown)
}
