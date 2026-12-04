// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupapplications

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatOutputMarkdown renders one group application as a card. A create's
// answer carries the secret, which the card shows once as a secret with the
// advice to store it; a read never does.
func FormatOutputMarkdown(out Output) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Group Application: "+toolutil.EscapeMdHeading(out.ApplicationName))
	c.Int("ID", out.ID)
	c.Code("App ID", out.ApplicationID)
	c.Field("Callback URL", out.CallbackURL)
	c.Bool("Confidential", out.Confidential)
	c.Field("Scopes", strings.Join(out.Scopes, ", "))
	c.Secret("Secret", out.Secret)
	c.End(
		toolutil.HintAction(actionUpdate, "rename or rescope this application, given its id"),
		toolutil.HintAction(actionList, "list the group's other applications"),
	)
	return b.String()
}

// FormatListMarkdown renders a page of a group's applications as a table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Applications) == 0 {
		return toolutil.EmptyMessage("group applications")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Group Applications", len(out.Applications), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "App ID", "Callback URL", "Confidential", "Scopes"))
	for _, app := range out.Applications {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(app.ID, 10),
			toolutil.EscapeMdTableCell(app.ApplicationName),
			toolutil.MdCodeSpanCell(app.ApplicationID),
			toolutil.EscapeMdTableCell(app.CallbackURL),
			toolutil.BoolEmoji(app.Confidential),
			toolutil.EscapeMdTableCell(strings.Join(app.Scopes, ", ")),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionGet, "read one application, given its id"),
		toolutil.HintAction(actionCreate, "register another application for the group"),
	)
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatOutputMarkdown)
	toolutil.RegisterMarkdown(FormatListMarkdown)
}
