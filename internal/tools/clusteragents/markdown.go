// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package clusteragents

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatAgentsListMarkdown renders cluster agents as a compact Markdown table.
func FormatAgentsListMarkdown(out ListAgentsOutput) string {
	if len(out.Agents) == 0 {
		return toolutil.EmptyMessage("cluster agents")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Cluster Agents", len(out.Agents), out.Pagination)
	sb.WriteString(toolutil.MarkdownTableHeader("ID", "Name"))
	for _, a := range out.Agents {
		sb.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(a.ID, 10),
			toolutil.EscapeMdTableCell(a.Name),
		))
	}
	toolutil.WriteListFooter(&sb, out.Pagination, false,
		toolutil.HintAction(actionAgentGet, "read one agent with its configuration project"),
		toolutil.HintAction(actionTokenList, "see the tokens issued for an agent"),
	)
	return sb.String()
}

// FormatAgentMarkdown renders a single cluster agent as the card of one object.
func FormatAgentMarkdown(a AgentItem) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Cluster Agent #%d", a.ID))
	c.Int("ID", a.ID)
	c.Field("Name", a.Name)
	// The agent's timestamps arrive on the output struct in the wire form, so
	// the card is what renders them for a reader.
	c.Time("Created At", a.CreatedAt)
	c.Count("Created By User ID", a.CreatedByUserID)
	// Receptive is stated only when it holds: GitLab connecting out to the
	// agent is the exception, and a cross beside every ordinary agent says
	// nothing a reader needs.
	c.Flag(toolutil.EmojiLink, "Receptive", a.IsReceptive)
	if a.ConfigProject.ID != 0 {
		project := c.Sub("Config Project")
		project.Int("ID", a.ConfigProject.ID)
		project.Field("Name", configProjectName(a.ConfigProject))
	}
	if a.IsReceptive {
		c.Note("A receptive agent is one GitLab connects out to, rather than one that connects in to GitLab.")
	}
	c.End(
		toolutil.HintAction(actionTokenList, "see the tokens issued for this agent"),
		toolutil.HintAction(actionAgentList, "see the other agents in the project"),
	)
	return b.String()
}

// configProjectName is the fullest name GitLab sent for the agent's
// configuration project: its path with namespace, or its bare name.
func configProjectName(cp ConfigProjectOutput) string {
	if cp.PathWithNamespace != "" {
		return cp.PathWithNamespace
	}
	return cp.Name
}

// FormatTokensListMarkdown renders cluster agent tokens as a compact Markdown
// table.
func FormatTokensListMarkdown(out ListAgentTokensOutput) string {
	if len(out.Tokens) == 0 {
		return toolutil.EmptyMessage("agent tokens")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Agent Tokens", len(out.Tokens), out.Pagination)
	sb.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Status"))
	for _, t := range out.Tokens {
		sb.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(t.ID, 10),
			toolutil.EscapeMdTableCell(t.Name),
			toolutil.EscapeMdTableCell(t.Status),
		))
	}
	toolutil.WriteListFooter(&sb, out.Pagination, false,
		toolutil.HintAction(actionTokenGet, "read one token's details"),
		toolutil.HintAction(actionTokenCreate, "issue another token for the agent"),
	)
	return sb.String()
}

// FormatTokenMarkdown renders a single cluster agent token as the card of one
// object.
//
// The secret is a code span written by the card rather than a fence of the
// formatter's own: the value has to be copied back verbatim, and a hand-written
// fence is closed by the first backtick run the value happens to contain.
// [toolutil.Card.Secret] also supplies the "store it securely" hint, so the
// sentence is written once, where it also reaches next_steps.
func FormatTokenMarkdown(t AgentTokenItem) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Agent Token #%d", t.ID))
	c.Int("ID", t.ID)
	c.Field("Name", t.Name)
	c.Field("Status", t.Status)
	// The description is whatever the person who issued the token typed.
	c.Text("Description", t.Description)
	c.Time("Created At", t.CreatedAt)
	c.Time("Last Used At", t.LastUsedAt)
	c.Secret("Token", t.Token)
	c.End(
		toolutil.HintAction(actionTokenList, "see the other tokens issued for this agent"),
		toolutil.HintAction(actionTokenRevoke, "revoke this token"),
	)
	return b.String()
}

// FormatURLConfigMarkdown renders one agent URL configuration as the card of
// one object. The certificates are long PEM blocks, so the card says which
// were set and leaves their text to the structured output.
func FormatURLConfigMarkdown(cfg URLConfigOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Agent URL Configuration #%d", cfg.ID))
	c.Int("ID", cfg.ID)
	c.Int("Agent ID", cfg.AgentID)
	c.Code("URL", cfg.URL)
	c.Field("TLS Host", cfg.TLSHost)
	c.Field("Authentication", urlConfigAuthentication(cfg))
	c.Flag(toolutil.EmojiLink, "CA Certificate Set", cfg.CACert != "")
	c.End(
		toolutil.HintAction(actionURLConfigList, "see the agent's URL configuration"),
		toolutil.HintAction(actionAgentGet, "read the agent, which is receptive while it has one"),
	)
	return b.String()
}

// urlConfigAuthentication names how GitLab authenticates to the agent: mTLS
// with the client certificate the configuration holds, or JWT signed with the
// key pair GitLab generated, whose public key it answers.
func urlConfigAuthentication(cfg URLConfigOutput) string {
	switch {
	case cfg.ClientCert != "":
		return "mTLS (client certificate)"
	case cfg.PublicKey != "":
		return "JWT (public key in the structured output)"
	default:
		return ""
	}
}

// FormatURLConfigListMarkdown renders an agent's URL configurations as a
// table.
func FormatURLConfigListMarkdown(out URLConfigListOutput) string {
	if len(out.URLConfigurations) == 0 {
		return toolutil.EmptyMessage("agent URL configurations")
	}
	var sb strings.Builder
	toolutil.WriteListHeading(&sb, "Agent URL Configurations", len(out.URLConfigurations), toolutil.PaginationOutput{})
	sb.WriteString(toolutil.MarkdownTableHeader("ID", "Agent ID", "URL", "TLS Host", "Authentication"))
	for _, cfg := range out.URLConfigurations {
		sb.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(cfg.ID, 10),
			strconv.FormatInt(cfg.AgentID, 10),
			toolutil.EscapeMdTableCell(cfg.URL),
			toolutil.EscapeMdTableCell(cfg.TLSHost),
			urlConfigAuthentication(cfg),
		))
	}
	toolutil.WriteListFooter(&sb, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionURLConfigGet, "read one configuration with its certificates"))
	return sb.String()
}

// FormatURLConfigDeleteMarkdown renders the outcome of a URL configuration
// delete as the card of one object.
func FormatURLConfigDeleteMarkdown(out URLConfigDeleteOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Agent URL Configuration Delete")
	c.Bool("Success", out.Success)
	c.Field("Message", out.Message)
	c.End(toolutil.HintAction(actionAgentGet, "check that the agent is no longer receptive"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatAgentsListMarkdown)
	toolutil.RegisterMarkdown(FormatAgentMarkdown)
	toolutil.RegisterMarkdown(FormatTokensListMarkdown)
	toolutil.RegisterMarkdown(FormatTokenMarkdown)
	toolutil.RegisterMarkdown(FormatURLConfigMarkdown)
	toolutil.RegisterMarkdown(FormatURLConfigListMarkdown)
	toolutil.RegisterMarkdown(FormatURLConfigDeleteMarkdown)
}
