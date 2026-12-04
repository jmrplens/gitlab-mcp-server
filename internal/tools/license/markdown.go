// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package license

import (
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatLicenseMarkdown renders one installed license as the card of one
// object: the plan and the seat figures, the three dates, and the licensee and
// the add-ons as nested objects.
func FormatLicenseMarkdown(item Item) *mcp.CallToolResult {
	var b strings.Builder
	c := toolutil.NewCard(&b, "License #"+strconv.FormatInt(item.ID, 10))
	c.Int("ID", item.ID)
	c.Field("Plan", item.Plan)
	// Expiry is marked with the warning sign rather than rendered as a flag:
	// a tick beside "Expired" reads as success, which is the opposite of what
	// an expired license means.
	c.Warn("Expired", item.Expired)
	c.Int("Active Users", item.ActiveUsers)
	c.Int("User Limit", item.UserLimit)
	c.Int("Maximum User Count", item.MaximumUserCount)
	c.Int("Historical Max", item.HistoricalMax)
	c.Int("Overage", item.Overage)
	c.Time("Starts At", item.StartsAt)
	c.Time("Expires At", item.ExpiresAt)
	c.Time("Created At", item.CreatedAt)
	writeLicensee(c, item.Licensee)
	writeAddOns(c, item.AddOns)
	c.End("Check license expiry date and plan for renewal if needed")
	return toolutil.ToolResultWithMarkdown(b.String())
}

// writeLicensee writes who the license was issued to, as a nested object, and
// writes nothing when GitLab sent none of the three fields.
//
// The row it replaces was "%s (%s) - %s", which rendered " () - " for a
// licensee GitLab sent nothing about and "Acme () - ops@acme.test" whenever
// one of the three was missing.
func writeLicensee(c *toolutil.Card, l LicenseeItem) {
	if l == (LicenseeItem{}) {
		return
	}
	// All three are free text whoever bought the license typed.
	s := c.Sub("Licensee")
	s.Field("Name", l.Name)
	s.Field("Company", l.Company)
	s.Field("Email", l.Email)
}

// writeAddOns writes the add-on seat counts the license carries, which the
// card used to publish in its JSON and drop from the Markdown entirely. An
// add-on with no seats is not licensed, so its row is left out, and a license
// with no add-ons at all opens no nested object.
func writeAddOns(c *toolutil.Card, a AddOnsItem) {
	if a == (AddOnsItem{}) {
		return
	}
	s := c.Sub("Add-ons")
	s.Count("Auditor User", a.GitLabAuditorUser)
	s.Count("Deploy Board", a.GitLabDeployBoard)
	s.Count("File Locks", a.GitLabFileLocks)
	s.Count("Geo", a.GitLabGeo)
	s.Count("Service Desk", a.GitLabServiceDesk)
}

// FormatGetMarkdown formats a GetOutput.
func FormatGetMarkdown(output GetOutput) *mcp.CallToolResult {
	return FormatLicenseMarkdown(output.License)
}

// FormatAddMarkdown formats an AddOutput.
func FormatAddMarkdown(output AddOutput) *mcp.CallToolResult {
	return FormatLicenseMarkdown(output.License)
}

// The license actions the table and cards below point to.
const (
	actionLicenseGetByID = "admin.license_get_by_id"
	actionLicenseList    = "admin.license_list"
)

// usageExportPreview is how many bytes of the usage export the card shows;
// the whole CSV is in the structured result.
const usageExportPreview = 4000

// FormatListMarkdown renders every license the instance holds as a table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Licenses) == 0 {
		return toolutil.EmptyMessage("licenses")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Licenses", len(out.Licenses), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Plan", "Licensee", "Starts", "Expires", "Expired", "User Limit"))
	for _, l := range out.Licenses {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(l.ID, 10),
			toolutil.EscapeMdTableCell(l.Plan),
			toolutil.EscapeMdTableCell(l.Licensee.Company),
			toolutil.FormatTime(l.StartsAt),
			toolutil.FormatTime(l.ExpiresAt),
			toolutil.BoolEmoji(l.Expired),
			strconv.FormatInt(l.UserLimit, 10),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionLicenseGetByID, "read one license in full"))
	return b.String()
}

// FormatUsageExportMarkdown renders the head of the usage export as a fenced
// CSV block.
func FormatUsageExportMarkdown(out UsageExportOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "License Usage Export")
	c.Int("Size (bytes)", int64(out.SizeBytes))
	preview := out.Content
	if len(preview) > usageExportPreview {
		preview = preview[:usageExportPreview]
		c.Note("The card shows the first " + strconv.Itoa(usageExportPreview) + " bytes. The whole CSV is in the structured result.")
	}
	c.Fence("CSV", "csv", preview)
	c.End(toolutil.HintAction(actionLicenseList, "see the licenses the instance holds"))
	return b.String()
}

// FormatRefreshMarkdown renders GitLab's acceptance of a billable users
// recalculation as a card.
func FormatRefreshMarkdown(out RefreshOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Billable Users Recalculation")
	c.Int("License ID", out.ID)
	c.Bool("Accepted", out.Success)
	c.End(toolutil.HintAction(actionLicenseGetByID, "read the license's user counts once GitLab has recalculated them"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdownResult(FormatLicenseMarkdown)
	toolutil.RegisterMarkdownResult(FormatGetMarkdown)
	toolutil.RegisterMarkdownResult(FormatAddMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatUsageExportMarkdown)
	toolutil.RegisterMarkdown(FormatRefreshMarkdown)
}
