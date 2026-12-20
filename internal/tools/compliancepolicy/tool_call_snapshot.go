// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliancepolicy

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// toolCallSnapshotPathFormat is the route of the snapshot, which
// ee/lib/api/govern/policies.rb mounts from GitLab 19.7 on and client-go does
// not model.
const toolCallSnapshotPathFormat = "projects/%s/security/policy_store/ai_tool_call_snapshot"

// opGetToolCallSnapshot is the operation its errors are wrapped with.
const opGetToolCallSnapshot = "get AI tool call policy snapshot"

// The hints a refusal of the snapshot carries. GitLab judges its two flags
// against the project and its top-level group, not the organization the rest
// of the policy store asks.
const (
	hintSnapshotNotFound = "GitLab found no project of that ID or path the token can read, or the snapshot is off: it needs GitLab 19.7, the ai_tool_call_policy_snapshot feature flag for the project and security_policies_v2 for its top-level group"
	hintSnapshotRefused  = "the snapshot needs an Ultimate license, a group opted in to the policy store experiment and at least the Developer role on the project"
	hintSnapshotTooMany  = "more AI agent tool call policies apply to the project than GitLab compiles into one snapshot. GitLab still enforces them"
)

// ToolCallSnapshotInput names the project whose snapshot is read.
type ToolCallSnapshotInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// SnapshotProjectOutput is the project a snapshot is for.
type SnapshotProjectOutput struct {
	ID       int64  `json:"id"`
	FullPath string `json:"full_path"`
}

// SnapshotRuleOutput is one rule of a snapshot. Target says which of the
// pattern lists it carries: blocked_patterns for command, operations and
// path_patterns for file, and the other three for mcp.
type SnapshotRuleOutput struct {
	RuleIndex       int64    `json:"rule_index"`
	Target          string   `json:"target"`
	BlockedPatterns []string `json:"blocked_patterns,omitempty"`
	Operations      []string `json:"operations,omitempty"`
	PathPatterns    []string `json:"path_patterns,omitempty"`
	ServerPatterns  []string `json:"server_patterns,omitempty"`
	ToolPatterns    []string `json:"tool_patterns,omitempty"`
	InputPatterns   []string `json:"input_patterns,omitempty"`
}

// SnapshotPolicyOutput is one policy of a snapshot, with the rules a client
// can match itself.
type SnapshotPolicyOutput struct {
	ID      int64                `json:"id"`
	Version int64                `json:"version"`
	Name    string               `json:"name"`
	Mode    string               `json:"mode"`
	Action  string               `json:"action"`
	Message string               `json:"message,omitempty"`
	Rules   []SnapshotRuleOutput `json:"rules"`
}

// SnapshotSkippedRuleOutput is one rule only GitLab can evaluate.
type SnapshotSkippedRuleOutput struct {
	PolicyID  int64  `json:"policy_id"`
	RuleIndex int64  `json:"rule_index"`
	Type      string `json:"type"`
}

// ToolCallSnapshotOutput is the snapshot, as
// API::Entities::Govern::AiToolCallSnapshot renders it.
type ToolCallSnapshotOutput struct {
	toolutil.HintableOutput
	SchemaVersion int64                       `json:"schema_version"`
	GeneratedAt   string                      `json:"generated_at"`
	Project       SnapshotProjectOutput       `json:"project"`
	Policies      []SnapshotPolicyOutput      `json:"policies"`
	SkippedRules  []SnapshotSkippedRuleOutput `json:"skipped_rules"`
}

// GetToolCallSnapshot reads the AI agent tool call policies GitLab enforces on
// a project, compiled into patterns, through
// GET /projects/:id/security/policy_store/ai_tool_call_snapshot.
func GetToolCallSnapshot(ctx context.Context, client *gitlabclient.Client, in ToolCallSnapshotInput) (ToolCallSnapshotOutput, error) {
	if err := ctx.Err(); err != nil {
		return ToolCallSnapshotOutput{}, err
	}
	if in.ProjectID == "" {
		return ToolCallSnapshotOutput{}, toolutil.WrapErrWithMessage(opGetToolCallSnapshot, toolutil.ErrFieldRequired("project_id"))
	}
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(toolCallSnapshotPathFormat, gl.PathEscape(string(in.ProjectID))), nil,
		[]gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ToolCallSnapshotOutput{}, toolutil.WrapErr(opGetToolCallSnapshot, err)
	}
	var out ToolCallSnapshotOutput
	if _, err = client.GL().Do(req, &out); err != nil {
		return ToolCallSnapshotOutput{}, snapshotError(err)
	}
	if out.Policies == nil {
		out.Policies = []SnapshotPolicyOutput{}
	}
	for i := range out.Policies {
		if out.Policies[i].Rules == nil {
			out.Policies[i].Rules = []SnapshotRuleOutput{}
		}
	}
	if out.SkippedRules == nil {
		out.SkippedRules = []SnapshotSkippedRuleOutput{}
	}
	return out, nil
}

// snapshotError names what the caller can do about a refusal of the snapshot.
func snapshotError(err error) error {
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(opGetToolCallSnapshot, err, hintSnapshotRefused)
	}
	if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
		return toolutil.WrapErrWithHint(opGetToolCallSnapshot, err, hintSnapshotNotFound)
	}
	return toolutil.WrapErrWithStatusHint(opGetToolCallSnapshot, err, http.StatusUnprocessableEntity, hintSnapshotTooMany)
}

// FormatToolCallSnapshotMarkdown renders a snapshot as a card with one row per
// rule, and one per rule only GitLab evaluates.
func FormatToolCallSnapshotMarkdown(out ToolCallSnapshotOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "AI Tool Call Policy Snapshot")
	c.Field("Project", out.Project.FullPath)
	c.Int("Project ID", out.Project.ID)
	c.Int("Schema version", out.SchemaVersion)
	c.Time("Generated", out.GeneratedAt)
	if len(out.Policies) == 0 {
		c.Field("Policies", "none apply to the project")
	}
	if len(out.Policies) > 0 {
		table := c.Table("Policies", "Policy", "Name", "Action", "Rule", "Target", "Patterns", "Message")
		for _, policy := range out.Policies {
			for _, rule := range policy.Rules {
				table.Row(strconv.FormatInt(policy.ID, 10), toolutil.EscapeMdTableCell(policy.Name), toolutil.EscapeMdTableCell(policy.Action),
					strconv.FormatInt(rule.RuleIndex, 10), toolutil.EscapeMdTableCell(rule.Target),
					toolutil.EscapeMdTableCell(snapshotRulePatterns(rule)), toolutil.EscapeMdTableCell(policy.Message))
			}
		}
	}
	if len(out.SkippedRules) > 0 {
		table := c.Table("Rules only GitLab evaluates", "Policy", "Rule", "Type")
		for _, rule := range out.SkippedRules {
			table.Row(strconv.FormatInt(rule.PolicyID, 10), strconv.FormatInt(rule.RuleIndex, 10), toolutil.EscapeMdTableCell(rule.Type))
		}
	}
	c.End(toolutil.HintAction(actionStoreGroupList, "list the policies of a group"))
	return b.String()
}

// snapshotRulePatterns spells what a rule matches, each list under its name.
func snapshotRulePatterns(rule SnapshotRuleOutput) string {
	var parts []string
	for _, list := range []struct {
		name   string
		values []string
	}{
		{"command", rule.BlockedPatterns},
		{"operations", rule.Operations},
		{"path", rule.PathPatterns},
		{"server", rule.ServerPatterns},
		{"tool", rule.ToolPatterns},
		{"input", rule.InputPatterns},
	} {
		if len(list.values) > 0 {
			parts = append(parts, list.name+": "+strings.Join(list.values, ", "))
		}
	}
	return strings.Join(parts, " / ")
}
