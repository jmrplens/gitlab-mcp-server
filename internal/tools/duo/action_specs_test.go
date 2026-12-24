// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package duo

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// duoReads are the actions that change nothing in GitLab, the reads and the
// three that ask Duo for text without recording it.
var duoReads = map[string]bool{
	"workflow_trace": true, "workflow_tool_list": true, "workflow_agent_privilege_list": true,
	"workflow_session_file_get": true, "workflow_session_file_download": true, "git_command": true,
	"code_completion": true, "code_suggestions_enabled": true, "agent_session_list": true,
}

// TestActionSpecs_SourceAndGenerationType_PublishTheirValues holds what
// started a flow and what triggered a generation to the values GitLab takes.
func TestActionSpecs_SourceAndGenerationType_PublishTheirValues(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(nil) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		"code_completion.generation_type": {"comment", "empty_function", "small_file"},
		"chat_completion.additional_context.category": {
			"file", "snippet", "merge_request", "issue", "dependency", "local_git", "terminal", "user_rule", "repository",
			"directory", "agent_user_environment", "attachments",
		},
		"workflow_create.source": {
			"merge_request_code_conflict", "merge_request_dependency_bump", "merge_request_fix_pipeline",
			"merge_request_resolve_discussion", "work_item_to_merge_request", "work_item_plan_to_merge_request",
			"work_item_update_implementation", "fix_pipeline", "convert_platform_ci_pipeline",
			"vulnerability_leaked_token_rotation", "duo_cli_interactive", "duo_cli_run", "duo_cli_acp",
			"ide_extension", "web_chat", "mobile_chat",
		},
	})
}

// TestActionSpecs_EveryActionIsPremiumAndDescribed asserts that every action
// is Premium, owned by this package, named domain-first, and carries its
// usage, aliases, related actions and an individual description with what it
// returns, and that the reads, the writes and the one update are classified
// as such.
func TestActionSpecs_EveryActionIsPremiumAndDescribed(t *testing.T) {
	specs := ActionSpecs(nil)
	if len(specs) != len(duoMeta) {
		t.Fatalf("ActionSpecs() = %d specs, want one per metadata entry (%d)", len(specs), len(duoMeta))
	}
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			assertSpecIdentity(t, spec)
			assertSpecDiscovery(t, spec)
		})
	}
}

// assertSpecIdentity asserts a spec's tier, owner, individual tool name and
// classification.
func assertSpecIdentity(t *testing.T, spec toolutil.ActionSpec) {
	t.Helper()
	if spec.Edition != "premium" || spec.OwnerPackage != "duo" {
		t.Errorf("Edition = %q, OwnerPackage = %q, want premium and duo", spec.Edition, spec.OwnerPackage)
	}
	if spec.IndividualTool.Name != "gitlab_duo_"+spec.Name {
		t.Errorf("IndividualTool.Name = %q, want gitlab_duo_%s", spec.IndividualTool.Name, spec.Name)
	}
	if spec.Destructive {
		t.Errorf("spec %s is destructive, want none of the Duo actions to be", spec.Name)
	}
	if spec.ReadOnly != duoReads[spec.Name] {
		t.Errorf("ReadOnly = %v, want %v", spec.ReadOnly, duoReads[spec.Name])
	}
}

// assertSpecDiscovery asserts the discovery metadata a spec carries: usage,
// aliases, related duo actions and a description that says what it returns.
func assertSpecDiscovery(t *testing.T, spec toolutil.ActionSpec) {
	t.Helper()
	if spec.Usage == "" || len(spec.Aliases) < 2 || len(spec.RelatedActions) == 0 {
		t.Errorf("spec %s lacks usage, aliases or related actions", spec.Name)
	}
	if !strings.Contains(spec.IndividualTool.Description, "Returns:") || !strings.Contains(spec.IndividualTool.Description, "See also:") {
		t.Errorf("description = %q, want Returns: and See also:", spec.IndividualTool.Description)
	}
	for _, related := range spec.RelatedActions {
		if !strings.HasPrefix(related, "duo.") {
			t.Errorf("related action %q is not a duo action", related)
		}
	}
}
