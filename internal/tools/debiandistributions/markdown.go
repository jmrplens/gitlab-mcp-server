// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package debiandistributions

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatListMarkdown renders a page of distributions as a Markdown table.
func FormatListMarkdown(out ListOutput) string {
	if len(out.Distributions) == 0 {
		return toolutil.EmptyMessage("Debian distributions")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Debian Distributions", len(out.Distributions), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Codename", "Suite", "Version", "Components", "Architectures"))
	for _, d := range out.Distributions {
		// Every value but the ID is a name whoever created the distribution
		// chose.
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(d.ID, 10),
			toolutil.EscapeMdTableCell(d.Codename),
			toolutil.EscapeMdTableCell(d.Suite),
			toolutil.EscapeMdTableCell(d.Version),
			toolutil.EscapeMdTableCell(strings.Join(d.Components, ", ")),
			toolutil.EscapeMdTableCell(strings.Join(d.Architectures, ", ")),
		))
	}
	// A group's page names the group actions, so a next step continues
	// where the call was made rather than asking for a project.
	hints := []string{
		toolutil.HintAction(actionGet, "read one distribution, given its codename"),
		toolutil.HintAction(actionKeyGet, "read the key apt trusts a distribution with"),
	}
	if out.Group {
		hints = []string{
			toolutil.HintAction(actionGroupGet, "read one distribution, given its codename"),
			toolutil.HintAction(actionGroupKeyGet, "read the key apt trusts a distribution with"),
		}
	}
	toolutil.WriteListFooter(&b, out.Pagination, false, hints...)
	return b.String()
}

// FormatMarkdown renders one distribution as the card of one object.
func FormatMarkdown(out Output) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Debian Distribution: "+out.Codename)
	c.Int("ID", out.ID)
	c.Field("Codename", out.Codename)
	c.Field("Suite", out.Suite)
	c.Field("Origin", out.Origin)
	c.Field("Label", out.Label)
	c.Field("Version", out.Version)
	c.Text("Description", out.Description)
	if out.ValidTimeDurationSeconds > 0 {
		c.Field("Valid For", strconv.FormatInt(out.ValidTimeDurationSeconds, 10)+" seconds")
	}
	c.Field("Components", strings.Join(out.Components, ", "))
	c.Field("Architectures", strings.Join(out.Architectures, ", "))
	if out.Group {
		c.End(
			toolutil.HintAction(actionGroupKeyGet, "read the key apt trusts this distribution with"),
			toolutil.HintAction(actionGroupUpdate, "change its attributes"),
		)
		return b.String()
	}
	c.End(
		toolutil.HintAction(actionKeyGet, "read the key apt trusts this distribution with"),
		toolutil.HintAction(actionUpdate, "change its attributes"),
	)
	return b.String()
}

// FormatKeyMarkdown renders a distribution's public key in a fenced block,
// sized so no run of backticks in it can close the block.
func FormatKeyMarkdown(out KeyOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Debian Distribution Key: "+out.Codename)
	c.Field("Codename", out.Codename)
	c.Fence("Public Key", "text", out.PublicKey)
	if out.Group {
		c.End(toolutil.HintAction(actionGroupGet, "read the distribution the key signs"))
		return b.String()
	}
	c.End(toolutil.HintAction(actionGet, "read the distribution the key signs"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatListMarkdown)
	toolutil.RegisterMarkdown(FormatMarkdown)
	toolutil.RegisterMarkdown(FormatKeyMarkdown)
}
