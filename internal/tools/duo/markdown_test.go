// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package duo

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// assertContains asserts that md carries every fragment.
func assertContains(t *testing.T, md string, fragments ...string) {
	t.Helper()
	for _, f := range fragments {
		if !strings.Contains(md, f) {
			t.Errorf("markdown does not contain %q:\n%s", f, md)
		}
	}
}

// TestFormatWorkflowMarkdown_RendersTheFlow asserts the card of a flow:
// its escaped title, its fields, its workload and its link.
func TestFormatWorkflowMarkdown_RendersTheFlow(t *testing.T) {
	md := FormatWorkflowMarkdown(wantWorkflow())
	assertContains(t, md, "## Duo Workflow 42: Fix | the pipeline", "created", "`developer/v1`", "read_write_files, read_only_gitlab",
		"Workload", "`99`", "Workload started", "<https://gitlab.example.com/g/p/-/automate/agent-sessions/42>", actionWorkflowTrace)
	minimal := FormatWorkflowMarkdown(WorkflowOutput{ID: 1})
	assertContains(t, minimal, "Duo Workflow 1")
	if strings.Contains(minimal, "Workload") {
		t.Errorf("a flow without a workload renders one:\n%s", minimal)
	}
	five := int64(5)
	assertContains(t, FormatWorkflowMarkdown(WorkflowOutput{ID: 2, NamespaceID: &five, ServiceAccountID: &five, AICatalogItemVersionID: &five}), "Namespace ID", "Service account ID", "AI Catalog item version ID")
}

// TestFormatTraceMarkdown_RendersEachLine asserts one row per entry with
// its fields as JSON, and the empty message for no entries.
func TestFormatTraceMarkdown_RendersEachLine(t *testing.T) {
	md := FormatTraceMarkdown(TraceOutput{WorkflowID: 42, Entries: []TraceEntryOutput{
		{Channel: "goal", Fields: map[string]any{"value": "Fix | it"}},
		{Channel: "status"},
	}})
	assertContains(t, md, "Duo Workflow 42 Trace", "`goal`", `"value"`, "`status`")
	assertContains(t, FormatTraceMarkdown(TraceOutput{WorkflowID: 1}), "No trace entries")
}

// TestFormatListsMarkdown_RenderRowsOrTheEmptyMessage asserts the tool,
// privilege and session tables, escaped, and the empty message of each.
func TestFormatListsMarkdown_RenderRowsOrTheEmptyMessage(t *testing.T) {
	tools := FormatWorkflowToolListMarkdown(WorkflowToolListOutput{Tools: []WorkflowToolOutput{{Name: "read_file", Description: "Read | a file"}}})
	assertContains(t, tools, "`read_file`", "Read &#124; a file")
	assertContains(t, FormatWorkflowToolListMarkdown(WorkflowToolListOutput{}), "No Duo Agent Platform tools")

	privileges := FormatAgentPrivilegeListMarkdown(AgentPrivilegeListOutput{AllPrivileges: []AgentPrivilegeOutput{{ID: 1, Name: "run_commands", Description: "Allow running any commands", DefaultEnabled: true}}})
	assertContains(t, privileges, "`run_commands`", "Allow running any commands", toolutil.BoolEmoji(true))
	assertContains(t, FormatAgentPrivilegeListMarkdown(AgentPrivilegeListOutput{}), "No Duo agent privileges")

	sessions := FormatAgentSessionListMarkdown(AgentSessionListOutput{Sessions: []AgentSessionOutput{wantSession()}})
	assertContains(t, sessions, "External Agent Sessions", "`claude-code`", "running", "hook")
	assertContains(t, FormatAgentSessionListMarkdown(AgentSessionListOutput{}), "No external agent sessions")
}

// TestFormatSessionFileMarkdown_RendersTheFileNotItsBytes asserts the cards
// of a session file and of its download, which point at the structured
// output for the contents.
func TestFormatSessionFileMarkdown_RendersTheFileNotItsBytes(t *testing.T) {
	md := FormatSessionFileMarkdown(SessionFileOutput{ID: 3, WorkflowID: 42, Filename: "shot.png", ContentType: "image/png", Size: 4, ContentBase64: "iVBORw=="})
	assertContains(t, md, "Duo Session File 3", "`shot.png`", "image/png", "content_base64")
	if strings.Contains(md, "iVBORw==") {
		t.Errorf("the card carries the file's bytes:\n%s", md)
	}
	if strings.Contains(FormatSessionFileMarkdown(SessionFileOutput{ID: 3}), "content_base64") {
		t.Error("a file read without contents points at them")
	}
	assertContains(t, FormatSessionFileDownloadMarkdown(SessionFileDownloadOutput{WorkflowID: 42, FileID: 3, ContentType: "image/png", SizeBytes: 4}),
		"Duo Session File 3 Download", "image/png", "content_base64")
}

// TestFormatGenerativeMarkdown_FencesWhatAModelWrote asserts that Chat's
// answer, the Git commands and the completions are fenced, so a fence in
// them does not close the response's own.
func TestFormatGenerativeMarkdown_FencesWhatAModelWrote(t *testing.T) {
	chat := FormatChatCompletionMarkdown(ChatCompletionOutput{Response: "Run:\n```\ngit rebase -i\n```"})
	assertContains(t, chat, "GitLab Duo Chat", "````", "git rebase -i")

	git := FormatGitCommandMarkdown(GitCommandOutput{Prompt: "squash", Candidates: []string{"git reset --soft HEAD~3"}})
	assertContains(t, git, "Candidate 1", "git reset --soft HEAD~3")
	assertContains(t, FormatGitCommandMarkdown(GitCommandOutput{Prompt: "x"}), "no candidate")

	completion := FormatCodeCompletionMarkdown(CodeCompletionOutput{ID: "id", Model: map[string]any{"name": "code-gecko"}, Choices: []CompletionChoiceOutput{{Text: "return a + b", FinishReason: "length"}}})
	assertContains(t, completion, "`code-gecko`", "Completion 0 (length)", "return a + b")
	assertContains(t, FormatCodeCompletionMarkdown(CodeCompletionOutput{Streamed: "data: x"}), "Streamed answer", "data: x")
	assertContains(t, FormatCodeCompletionMarkdown(CodeCompletionOutput{}), "no completion")

	assertContains(t, FormatCodeSuggestionsEnabledMarkdown(CodeSuggestionsEnabledOutput{ProjectPath: "g/p", Reason: hintCodeSuggestionsOff}),
		"Code Suggestions: g/p", toolutil.BoolEmoji(false), "403")
}

// TestFormatAgentMarkdown_RendersIdentitySessionAndEvents asserts the
// cards of an identity, revoked or not, a session and an event batch.
func TestFormatAgentMarkdown_RendersIdentitySessionAndEvents(t *testing.T) {
	assertContains(t, FormatAgentIdentityMarkdown(AgentIdentityOutput{ID: 3, AgentType: "codex", RevokedAt: "2026-06-17T00:00:00Z"}),
		"External Agent Identity 3", "`codex`", "Revoked")
	if strings.Contains(FormatAgentIdentityMarkdown(AgentIdentityOutput{ID: 3, AgentType: "codex"}), "Revoked") {
		t.Error("an identity not revoked is marked revoked")
	}
	assertContains(t, FormatAgentSessionMarkdown(wantSession()), "External Agent Session 7", "`claude-code`", "running", "`uuid-1`", actionAgentAuditEventCreate)
	assertContains(t, FormatAgentAuditEventMarkdown(AgentAuditEventOutput{SessionID: 7, Count: 2}), "Session ID", "Accepted")
}

// TestCompactJSON_RendersOrSaysNothing asserts the compact JSON of an entry
// and nothing for an empty one.
func TestCompactJSON_RendersOrSaysNothing(t *testing.T) {
	if got := compactJSON(map[string]any{"a": 1}); got != `{"a":1}` {
		t.Errorf("compactJSON() = %q, want {\"a\":1}", got)
	}
	if got := compactJSON(nil); got != "" {
		t.Errorf("compactJSON(nil) = %q, want empty", got)
	}
	if compactJSON(map[string]any{"f": func() {}}) == "" {
		t.Error("compactJSON() of an unencodable value = empty, want it printed")
	}
}

// TestMarkdownFormatters_AreRegistered asserts that every output type of
// the package has its formatter in the registry.
func TestMarkdownFormatters_AreRegistered(t *testing.T) {
	outputs := []any{
		WorkflowOutput{},
		TraceOutput{},
		WorkflowToolListOutput{},
		AgentPrivilegeListOutput{},
		SessionFileOutput{},
		SessionFileDownloadOutput{},
		ChatCompletionOutput{},
		GitCommandOutput{},
		CodeCompletionOutput{},
		CodeSuggestionsEnabledOutput{},
		AgentIdentityOutput{},
		AgentSessionOutput{},
		AgentSessionListOutput{},
		AgentAuditEventOutput{},
	}
	for _, out := range outputs {
		t.Run(fmt.Sprintf("%T", out), func(t *testing.T) {
			if toolutil.MarkdownForResult(out) == nil {
				t.Errorf("%T has no Markdown formatter", out)
			}
		})
	}
}
