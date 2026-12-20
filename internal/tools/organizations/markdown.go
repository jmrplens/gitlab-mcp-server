// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package organizations

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatOutputMarkdown renders one organization as a card. The name, the
// path and the description are the creator's, so the card escapes them.
func FormatOutputMarkdown(out Output) string {
	var b strings.Builder
	heading := "Organization"
	if strings.TrimSpace(out.Name) != "" {
		heading = "Organization: " + out.Name
	}
	c := toolutil.NewCard(&b, heading)
	c.Int("ID", out.ID)
	c.Code("UUID", out.UUID)
	c.Field("Path", out.Path)
	c.Field("Visibility", out.Visibility)
	c.Text("Description", out.Description)
	c.Time("Created", out.CreatedAt)
	c.Time("Updated", out.UpdatedAt)
	c.URL(out.WebURL)
	c.End(
		toolutil.HintAction(actionUserList, "list the users of this organization"),
		toolutil.HintAction(actionDelete, "soft-delete this organization"),
	)
	return b.String()
}

// FormatUserMarkdown renders one organization user as a card.
func FormatUserMarkdown(out UserOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Organization User: "+out.Username)
	c.Int("User ID", out.UserID)
	c.Field("Username", out.Username)
	c.Field("Access Level", out.AccessLevel)
	c.Bool("Bot", out.Bot)
	c.Count("Organization ID", out.OrganizationID)
	c.End(
		toolutil.HintAction(actionUserUpdate, "change this user's access level"),
		toolutil.HintAction(actionUserList, "list the organization's users"),
	)
	return b.String()
}

// FormatUserListMarkdown renders a page of an organization's users as a
// table.
func FormatUserListMarkdown(out UserListOutput) string {
	if len(out.Users) == 0 {
		return toolutil.EmptyMessage("organization users")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, fmt.Sprintf("Organization %d Users", out.OrganizationID), len(out.Users), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("User ID", "Username", "Access Level", "Bot"))
	for _, u := range out.Users {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(u.UserID, 10),
			toolutil.EscapeMdTableCell(u.Username),
			toolutil.EscapeMdTableCell(u.AccessLevel),
			toolutil.BoolEmoji(u.Bot),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionUserUpdate, "change a user's access level, given its user ID"),
		toolutil.HintAction(actionUserAdd, "add a user to the organization"),
	)
	return b.String()
}

// FormatArtifactCentralMarkdown renders an organization's Artifact Central as
// a card.
func FormatArtifactCentralMarkdown(out ArtifactCentralOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Artifact Central")
	c.Int("Organization ID", out.OrganizationID)
	c.Code("ID", out.ID)
	c.Code("Slug", out.Slug)
	c.Field("Status", out.Status)
	c.Time("Created", out.CreatedAt)
	c.End(toolutil.HintAction(actionUserList, "list the organization's users"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatArtifactCentralMarkdown)
	toolutil.RegisterMarkdown(FormatOutputMarkdown)
	toolutil.RegisterMarkdown(FormatUserMarkdown)
	toolutil.RegisterMarkdown(FormatUserListMarkdown)
}
