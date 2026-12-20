// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package duo

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatWorkflowMarkdown renders one flow as a card: its identity, the
// privileges its agent holds and what GitLab said of its workload.
func FormatWorkflowMarkdown(out WorkflowOutput) string {
	var b strings.Builder
	heading := "Duo Workflow " + strconv.FormatInt(out.ID, 10)
	if out.Title != "" {
		heading += ": " + out.Title
	}
	c := toolutil.NewCard(&b, heading)
	c.Int("ID", out.ID)
	c.Field("Status", out.Status)
	c.Code("Workflow definition", out.WorkflowDefinition)
	if out.ProjectID != nil {
		c.Int("Project ID", *out.ProjectID)
	}
	if out.NamespaceID != nil {
		c.Int("Namespace ID", *out.NamespaceID)
	}
	if out.ServiceAccountID != nil {
		c.Int("Service account ID", *out.ServiceAccountID)
	}
	c.Text("Summary", out.Summary)
	c.Field("Environment", out.Environment)
	c.Code("Image", out.Image)
	c.Field("Agent privileges", strings.Join(out.AgentPrivilegesNames, ", "))
	c.Field("Pre-approved privileges", strings.Join(out.PreApprovedAgentPrivilegesNames, ", "))
	c.Bool("Agent may ask the user", out.AllowAgentToRequestUser)
	c.Bool("MCP tools enabled", out.MCPEnabled)
	if out.AICatalogItemVersionID != nil {
		c.Int("AI Catalog item version ID", *out.AICatalogItemVersionID)
	}
	if out.Workload != nil {
		w := c.Sub("Workload")
		w.Code("ID", out.Workload.ID)
		w.Text("Message", out.Workload.Message)
	}
	c.URL(out.WebURL)
	c.End(
		toolutil.HintAction(actionWorkflowTrace, "read what the agent has done so far"),
		toolutil.HintAction(actionWorkflowResume, "answer the agent when the workflow pauses for input"),
	)
	return b.String()
}

// FormatTraceMarkdown renders a workflow's trace: one row per line, its
// channel and its fields as compact JSON, the goal first as GitLab writes
// it.
func FormatTraceMarkdown(out TraceOutput) string {
	if len(out.Entries) == 0 {
		return toolutil.EmptyMessage("trace entries for this Duo workflow")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, fmt.Sprintf("Duo Workflow %d Trace", out.WorkflowID), len(out.Entries), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("#", "Channel", "Entry"))
	for i, e := range out.Entries {
		b.WriteString(toolutil.MarkdownTableRow(strconv.Itoa(i+1), toolutil.MdCodeSpanCell(e.Channel), toolutil.MdCodeSpanCell(compactJSON(e.Fields))))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionWorkflowResume, "answer the agent if the last status asks for input"),
		toolutil.HintAction(actionWorkflowRestart, "start the workflow again if it failed or was stopped"),
	)
	return b.String()
}

// FormatWorkflowToolListMarkdown renders the tools a flow may use, by the
// name and the description the Duo Workflow Service gives each.
func FormatWorkflowToolListMarkdown(out WorkflowToolListOutput) string {
	if len(out.Tools) == 0 {
		return toolutil.EmptyMessage("Duo Agent Platform tools")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Duo Agent Platform Tools", len(out.Tools), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("Name", "Description"))
	for _, t := range out.Tools {
		b.WriteString(toolutil.MarkdownTableRow(toolutil.MdCodeSpanCell(t.Name), toolutil.EscapeMdTableCell(t.Description)))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionWorkflowCreate, "create a flow that uses these tools"),
	)
	return b.String()
}

// FormatAgentPrivilegeListMarkdown renders the privileges a flow's agent can
// be given.
func FormatAgentPrivilegeListMarkdown(out AgentPrivilegeListOutput) string {
	if len(out.AllPrivileges) == 0 {
		return toolutil.EmptyMessage("Duo agent privileges")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Duo Agent Privileges", len(out.AllPrivileges), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Name", "Description", "Default"))
	for _, p := range out.AllPrivileges {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(p.ID, 10), toolutil.MdCodeSpanCell(p.Name),
			toolutil.EscapeMdTableCell(p.Description), toolutil.BoolEmoji(p.DefaultEnabled),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(actionWorkflowCreate, "pass these ids as agent_privileges of a new flow"),
	)
	return b.String()
}

// FormatSessionFileMarkdown renders a file attached to a workflow. The
// contents stay in the structured output, base64-encoded.
func FormatSessionFileMarkdown(out SessionFileOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Duo Session File "+strconv.FormatInt(out.ID, 10))
	c.Int("ID", out.ID)
	c.Int("Workflow ID", out.WorkflowID)
	c.Code("Filename", out.Filename)
	c.Field("Content type", out.ContentType)
	c.Int("Size (bytes)", out.Size)
	if out.ContentBase64 != "" {
		c.Note("The contents are in content_base64 of the structured output.")
	}
	c.End(
		toolutil.HintAction(actionSessionFileDownload, "download the raw contents"),
		toolutil.HintAction(actionWorkflowTrace, "read the workflow the file belongs to"),
	)
	return b.String()
}

// FormatSessionFileDownloadMarkdown renders a downloaded session file.
func FormatSessionFileDownloadMarkdown(out SessionFileDownloadOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, fmt.Sprintf("Duo Session File %d Download", out.FileID))
	c.Int("Workflow ID", out.WorkflowID)
	c.Int("File ID", out.FileID)
	c.Field("Content type", out.ContentType)
	c.Int("Size (bytes)", int64(out.SizeBytes))
	c.Note("The contents are in content_base64 of the structured output.")
	c.End(toolutil.HintAction(actionSessionFileGet, "read the file's name and type"))
	return b.String()
}

// FormatChatCompletionMarkdown renders Duo Chat's answer, which is Markdown
// a model wrote, inside a fence sized to its content so nothing in it renders
// as part of this response.
func FormatChatCompletionMarkdown(out ChatCompletionOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "GitLab Duo Chat")
	c.Fence("Answer", "markdown", out.Response)
	c.End(toolutil.HintAction(actionChatCompletion, "ask a follow-up question"))
	return b.String()
}

// FormatGitCommandMarkdown renders the Git commands Duo generated, each
// candidate in a fence of its own.
func FormatGitCommandMarkdown(out GitCommandOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "GitLab Duo Git Command")
	c.Text("Prompt", out.Prompt)
	if len(out.Candidates) == 0 {
		c.Note("GitLab Duo gave no candidate for this prompt.")
	}
	for i, candidate := range out.Candidates {
		c.Fence(fmt.Sprintf("Candidate %d", i+1), "markdown", candidate)
	}
	c.End(toolutil.HintAction(actionChatCompletion, "ask Duo Chat to explain a command before running it"))
	return b.String()
}

// FormatCodeCompletionMarkdown renders what Code Suggestions offered, each
// completion in a fence, or the streamed text as it arrived.
func FormatCodeCompletionMarkdown(out CodeCompletionOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "GitLab Duo Code Suggestions")
	c.Code("ID", out.ID)
	if name, ok := out.Model["name"].(string); ok {
		c.Code("Model", name)
	}
	if out.Streamed != "" {
		c.Fence("Streamed answer", "text", out.Streamed)
	}
	if out.Streamed == "" && len(out.Choices) == 0 {
		c.Note("Code Suggestions offered no completion.")
	}
	for _, choice := range out.Choices {
		c.Fence(fmt.Sprintf("Completion %d (%s)", choice.Index, choice.FinishReason), "", choice.Text)
	}
	c.End(toolutil.HintAction(actionCodeSuggestionsEnabled, "check that Code Suggestions is on for the project"))
	return b.String()
}

// FormatCodeSuggestionsEnabledMarkdown renders whether Code Suggestions is
// on for a project.
func FormatCodeSuggestionsEnabledMarkdown(out CodeSuggestionsEnabledOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Code Suggestions: "+out.ProjectPath)
	c.Code("Project", out.ProjectPath)
	c.Bool("Enabled", out.Enabled)
	c.Text("Reason", out.Reason)
	c.End(toolutil.HintAction(actionCodeCompletion, "ask Code Suggestions for a completion"))
	return b.String()
}

// FormatAgentIdentityMarkdown renders a registered agent identity.
func FormatAgentIdentityMarkdown(out AgentIdentityOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "External Agent Identity "+strconv.FormatInt(out.ID, 10))
	c.Int("ID", out.ID)
	c.Code("Agent type", out.AgentType)
	c.Time("Created", out.CreatedAt)
	c.Warn("Revoked", out.RevokedAt != "")
	c.Time("Revoked at", out.RevokedAt)
	c.End(toolutil.HintAction(actionAgentSessionCreate, "start a session for this identity"))
	return b.String()
}

// FormatAgentSessionMarkdown renders one external agent session.
func FormatAgentSessionMarkdown(out AgentSessionOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "External Agent Session "+strconv.FormatInt(out.ID, 10))
	writeSessionFields(c, out)
	c.End(
		toolutil.HintAction(actionAgentAuditEventCreate, "record the session's audit events"),
		toolutil.HintAction(actionAgentSessionComplete, "mark the session completed or failed"),
	)
	return b.String()
}

// writeSessionFields writes the fields of a session onto a card.
func writeSessionFields(c *toolutil.Card, out AgentSessionOutput) {
	c.Int("ID", out.ID)
	c.Code("Agent type", out.AgentType)
	c.Field("Status", out.Status)
	c.Int("User ID", out.UserID)
	c.Field("Flow type", out.FlowType)
	c.Field("Sync type", out.SyncType)
	c.Field("Agent version", out.AgentVersion)
	c.Field("glab version", out.GlabVersion)
	c.Code("External ID", out.ExternalXID)
	c.Code("Parent external ID", out.ParentExternalXID)
	c.Time("Started", out.SessionStartedAt)
	c.Time("Finished", out.SessionFinishedAt)
	c.Time("Created", out.CreatedAt)
	c.Time("Updated", out.UpdatedAt)
}

// FormatAgentSessionListMarkdown renders a page of a project's external
// agent sessions. A session carries no web URL, so the table has no link.
func FormatAgentSessionListMarkdown(out AgentSessionListOutput) string {
	if len(out.Sessions) == 0 {
		return toolutil.EmptyMessage("external agent sessions")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "External Agent Sessions", len(out.Sessions), out.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Agent", "Status", "Sync", "Started", "Finished"))
	for _, s := range out.Sessions {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(s.ID, 10), toolutil.MdCodeSpanCell(s.AgentType), toolutil.EscapeMdTableCell(s.Status),
			toolutil.EscapeMdTableCell(s.SyncType), toolutil.FormatTime(s.SessionStartedAt), toolutil.FormatTime(s.SessionFinishedAt),
		))
	}
	toolutil.WriteListFooter(&b, out.Pagination, false,
		toolutil.HintAction(actionAgentSessionComplete, "end one of these sessions"),
		toolutil.HintAction(actionAgentSessionCreate, "start a new session"),
	)
	return b.String()
}

// FormatAgentAuditEventMarkdown renders how many audit events GitLab
// accepted.
func FormatAgentAuditEventMarkdown(out AgentAuditEventOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "External Agent Audit Events")
	c.Int("Session ID", out.SessionID)
	c.Int("Accepted", out.Count)
	c.End(toolutil.HintAction(actionAgentSessionComplete, "mark the session completed or failed"))
	return b.String()
}

// compactJSON renders a decoded JSON value as compact JSON, and nothing for
// an empty object.
func compactJSON(v map[string]any) string {
	if len(v) == 0 {
		return ""
	}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}

func init() {
	toolutil.RegisterMarkdown(FormatWorkflowMarkdown)               // WorkflowOutput
	toolutil.RegisterMarkdown(FormatTraceMarkdown)                  // TraceOutput
	toolutil.RegisterMarkdown(FormatWorkflowToolListMarkdown)       // WorkflowToolListOutput
	toolutil.RegisterMarkdown(FormatAgentPrivilegeListMarkdown)     // AgentPrivilegeListOutput
	toolutil.RegisterMarkdown(FormatSessionFileMarkdown)            // SessionFileOutput
	toolutil.RegisterMarkdown(FormatSessionFileDownloadMarkdown)    // SessionFileDownloadOutput
	toolutil.RegisterMarkdown(FormatChatCompletionMarkdown)         // ChatCompletionOutput
	toolutil.RegisterMarkdown(FormatGitCommandMarkdown)             // GitCommandOutput
	toolutil.RegisterMarkdown(FormatCodeCompletionMarkdown)         // CodeCompletionOutput
	toolutil.RegisterMarkdown(FormatCodeSuggestionsEnabledMarkdown) // CodeSuggestionsEnabledOutput
	toolutil.RegisterMarkdown(FormatAgentIdentityMarkdown)          // AgentIdentityOutput
	toolutil.RegisterMarkdown(FormatAgentSessionMarkdown)           // AgentSessionOutput
	toolutil.RegisterMarkdown(FormatAgentSessionListMarkdown)       // AgentSessionListOutput
	toolutil.RegisterMarkdown(FormatAgentAuditEventMarkdown)        // AgentAuditEventOutput
}
