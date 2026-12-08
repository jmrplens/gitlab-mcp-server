// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// mcp_modes_test.go covers the two protective modes on every surface:
// read-only mode removes every mutating operation and leaves the reads
// working, and safe mode answers every mutating operation with a preview of
// itself and leaves the reads working.
//
// The modes are enforced differently per surface, which is why one scenario
// runs on all three: the individual surface filters or wraps whole tools, and
// the two dispatchers do it per action inside a tool that also serves reads.
// The gitlab_interactive_* flows are registered outside the base catalog, as
// tools of their own on meta and individual and as actions of the execute tool
// on dynamic, so read-only mode reaches them by a second filter on every
// surface, and safe mode does on meta and individual through the visibility
// pass; on dynamic they are previewed in the same pass as every other action.
// The projection
// spells them now, and they are still called
// by name here, through Raw, on purpose: a credited Withheld would move the
// read-only cells of the coverage record off unservable, which is the count
// that says read-only mode withdrew the flows, and the preview check reads the
// raw card rather than the class a verb would reduce it to.

package common

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/issues"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projects"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The interactive issue flow, spelled as each surface reaches it: the
// standalone tool the meta and individual surfaces register, and the action
// gitlab_execute_action runs it as. They are named here because the calls go
// through Raw, for the reasons at the top of this file.
const (
	interactiveIssueTool   = "gitlab_interactive_issue_create"
	interactiveIssueAction = "interactive.issue_create"
	executeActionTool      = "gitlab_execute_action"
)

// The names a safe-mode preview carries for issue.create on each surface: the
// canonical action on the two dispatchers, which preview per action, and the
// registered tool on the individual surface, which previews per tool.
var previewNamesIssueCreate = map[harness.Surface]string{
	harness.SurfaceDynamic:    string(actionIssueCreate),
	harness.SurfaceMeta:       string(actionIssueCreate),
	harness.SurfaceIndividual: "gitlab_issue_create",
}

// modeFixture is what the mode tests stand on: a project of their own, so a
// write that got through would be visible as a change to something nobody
// else reads, with one issue for the reads to find.
type modeFixture struct {
	project fixture.Project
	issue   fixture.Issue
}

// buildModeFixture creates the fixture once on the parent Env, so the three
// surfaces share one project rather than costing GitLab three.
func buildModeFixture(e *harness.Env) modeFixture {
	project := fixture.NewProject(e, fixture.WithNamePrefix("modes"))
	return modeFixture{project: project, issue: fixture.NewIssue(e, project, "mode fixture issue")}
}

// TestModes_ReadOnly checks GITLAB_MCP_READ_ONLY on every surface: the read
// finds the fixture issue, the write is declined in the surface's own shape,
// the interactive flow is withdrawn, and the project has exactly the issue
// it started with.
//
// Replaces: TestReadOnlyMode
func TestModes_ReadOnly(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildModeFixture, func(e *harness.Env, surface harness.Surface, f modeFixture) {
		s := e.Session(harness.ServerConfig{Surface: surface, Mode: harness.ModeReadOnly})

		listed := harness.Do[issues.ListOutput](s, actionIssueList, map[string]any{"project_id": f.project.IDParam()})
		if len(listed.Issues) != 1 || listed.Issues[0].IID != f.issue.IID {
			e.T.Errorf("the read-only session listed %d issues, want the one fixture issue #%d: %+v", len(listed.Issues), f.issue.IID, listed.Issues)
		}

		if s.Serves(actionIssueCreate) {
			e.T.Errorf("the read-only %s session serves %s", surface, actionIssueCreate)
		}
		declined := harness.Withheld(s, actionIssueCreate, map[string]any{"project_id": f.project.IDParam(), "title": "must not be created"})
		if _, isPreview := toolutil.ParseSafeModePreview(declined); isPreview {
			e.T.Errorf("read-only mode must remove a write, not preview it: %q", declined)
		}
		if surface == harness.SurfaceDynamic && !strings.Contains(declined, "configured to withhold") {
			// Not "unknown action": a withheld write is reported as existing
			// but unavailable, naming the decision that removed it, so a
			// model does not record the capability as missing.
			e.T.Errorf("the dynamic surface declined %s without naming the deployment's decision: %q", actionIssueCreate, declined)
		}

		assertInteractiveWithdrawn(e, s, f)
		assertIssueCount(e, f.project, 1)
	})
}

// TestModes_Safe checks GITLAB_MCP_SAFE_MODE on every surface: the read
// answers with the real project, a write and a destructive action are
// previewed under the name the surface spells them, a CI/CD variable's value
// is previewed redacted, the interactive flow is previewed too, and nothing
// was written or deleted.
//
// Replaces: TestSafeMode, TestSafeModeDynamicSurface
func TestModes_Safe(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildModeFixture, func(e *harness.Env, surface harness.Surface, f modeFixture) {
		s := e.Session(harness.ServerConfig{Surface: surface, Mode: harness.ModeSafe})

		got := harness.Do[projects.Output](s, actionProjectGet, map[string]any{"project_id": f.project.IDParam()})
		if got.ID != f.project.ID || got.PathWithNamespace != f.project.Path {
			e.T.Errorf("the safe-mode read answered project %d (%s), want %d (%s)", got.ID, got.PathWithNamespace, f.project.ID, f.project.Path)
		}

		preview := harness.Refused(s, actionIssueCreate, map[string]any{"project_id": f.project.IDParam(), "title": "safe mode issue"}, harness.FailureSafeMode)
		if want := previewNamesIssueCreate[surface]; !strings.HasSuffix(preview, want) {
			e.T.Errorf("the preview of %s on %s is %q, want it to name %s", actionIssueCreate, surface, preview, want)
		}
		// Confirmed, so the confirmation guard is not what stops it: the
		// preview must be what a destructive call an operator approved gets.
		preview = harness.Refused(s, actionProjectDelete, map[string]any{"project_id": f.project.IDParam()}, harness.FailureSafeMode)
		if !strings.Contains(preview, "delete") {
			e.T.Errorf("the preview of %s does not name the action: %q", actionProjectDelete, preview)
		}

		assertSecretRedacted(e, s, f)
		assertInteractivePreviewed(e, s, f)
		assertIssueCount(e, f.project, 1)
		assertProjectExists(e, f.project)
	})
}

// The variable a safe-mode session is asked to create, whose value the preview
// must not echo (issue 2000).
const (
	safeModeVariableKey    = "SAFE_MODE_SECRET"
	safeModeVariableSecret = "safe-mode-s3cr3t-value"
)

// variableCreateCall spells the raw call each surface takes for
// ci_variable.create: the execute tool carrying the action on dynamic, the
// gitlab_ci_variable dispatcher on meta and the tool of its own on individual.
// It goes through Raw because the preview's parameters are what this asserts,
// and the verbs reduce a preview to the class of its refusal.
func variableCreateCall(surface harness.Surface, params map[string]any) *mcp.CallToolParams {
	switch surface {
	case harness.SurfaceDynamic:
		return &mcp.CallToolParams{Name: executeActionTool, Arguments: map[string]any{"action": string(actionCIVariableCreate), "params": params}}
	case harness.SurfaceMeta:
		return &mcp.CallToolParams{Name: "gitlab_ci_variable", Arguments: map[string]any{"action": "create", "params": params}}
	}
	return &mcp.CallToolParams{Name: "gitlab_ci_variable_create", Arguments: params}
}

// assertSecretRedacted asks a safe-mode session to create a CI/CD variable and
// holds the preview to echoing the call with the value redacted and the key as
// sent: the card is a tool result, kept in the client's transcript, and before
// issue 2000 it carried the value of the blocked call verbatim.
func assertSecretRedacted(e *harness.Env, s *harness.Session, f modeFixture) {
	e.T.Helper()

	params := map[string]any{"project_id": f.project.IDParam(), "key": safeModeVariableKey, "value": safeModeVariableSecret}
	harness.Refused(s, actionCIVariableCreate, params, harness.FailureSafeMode)
	result, err := s.Raw(variableCreateCall(s.Surface(), params))
	if err != nil {
		e.T.Fatalf("calling %s on %s in safe mode: %v", actionCIVariableCreate, s.Surface(), err)
	}
	text := rawText(result)
	if strings.Contains(text, safeModeVariableSecret) {
		e.T.Errorf("the safe-mode preview of %s on %s echoes the variable's value: %q", actionCIVariableCreate, s.Surface(), text)
	}
	// The dispatcher surfaces also carry the preview as structured content,
	// which a client may show or keep apart from the Markdown card.
	if result.StructuredContent != nil {
		structured, marshalErr := json.Marshal(result.StructuredContent)
		if marshalErr != nil {
			e.T.Fatalf("encoding the structured content of the preview on %s: %v", s.Surface(), marshalErr)
		}
		if strings.Contains(string(structured), safeModeVariableSecret) {
			e.T.Errorf("the safe-mode preview of %s on %s echoes the variable's value in its structured content: %s", actionCIVariableCreate, s.Surface(), structured)
		}
	}
	preview, isPreview := toolutil.ParseSafeModePreview(text)
	if !isPreview {
		e.T.Fatalf("safe mode did not preview %s on %s: %q", actionCIVariableCreate, s.Surface(), text)
	}
	var echoed map[string]any
	if decodeErr := json.Unmarshal(preview.Params, &echoed); decodeErr != nil {
		e.T.Fatalf("the preview's parameters are not JSON: %v: %s", decodeErr, preview.Params)
	}
	if echoed["value"] != toolutil.RedactedSecretValue || echoed["key"] != safeModeVariableKey {
		e.T.Errorf("the preview on %s echoes value=%v key=%v, want value=%s and the key as sent", s.Surface(), echoed["value"], echoed["key"], toolutil.RedactedSecretValue)
	}
}

// interactiveCall spells the raw call each surface takes for the interactive
// issue flow: the standalone tool on meta and individual, and the execute
// tool carrying the action on dynamic.
func interactiveCall(surface harness.Surface, f modeFixture) *mcp.CallToolParams {
	if surface == harness.SurfaceDynamic {
		return &mcp.CallToolParams{Name: executeActionTool, Arguments: map[string]any{
			"action": interactiveIssueAction,
			"params": map[string]any{"project_id": f.project.IDParam()},
		}}
	}
	return &mcp.CallToolParams{Name: interactiveIssueTool, Arguments: map[string]any{"project_id": f.project.IDParam()}}
}

// assertInteractiveWithdrawn checks that read-only mode took the interactive
// flow away: the tool is not listed and a call to it is refused, as an
// unregistered tool on the surfaces that register it and as an unknown
// action on the dynamic one.
func assertInteractiveWithdrawn(e *harness.Env, s *harness.Session, f modeFixture) {
	e.T.Helper()

	result, err := s.Raw(interactiveCall(s.Surface(), f))
	if s.Surface() == harness.SurfaceDynamic {
		if err != nil {
			e.T.Fatalf("calling %s through %s: %v", interactiveIssueAction, executeActionTool, err)
		}
		// Withheld rather than unknown: the flow exists, and the answer names
		// the deployment's decision that removed it, as it does for a write
		// of the catalog, so a model does not record the capability as
		// missing.
		if !result.IsError || !strings.Contains(rawText(result), "configured to withhold") {
			e.T.Errorf("read-only mode left %s reachable through %s, or declined it without naming the deployment's decision: %q",
				interactiveIssueAction, executeActionTool, rawText(result))
		}
		return
	}

	for _, tool := range s.Tools() {
		if tool == interactiveIssueTool {
			e.T.Errorf("the read-only %s session lists %s", s.Surface(), interactiveIssueTool)
		}
	}
	if err == nil || !strings.Contains(err.Error(), "unknown tool") {
		e.T.Errorf("read-only mode left %s registered on %s: err=%v result=%q", interactiveIssueTool, s.Surface(), err, rawText(result))
	}
}

// assertInteractivePreviewed checks that safe mode previews the interactive
// flow instead of eliciting: the answer is a preview naming the flow as the
// surface spells it, and no elicitation was needed to get it, since the
// session's client advertises none.
func assertInteractivePreviewed(e *harness.Env, s *harness.Session, f modeFixture) {
	e.T.Helper()

	result, err := s.Raw(interactiveCall(s.Surface(), f))
	if err != nil {
		e.T.Fatalf("calling the interactive flow on %s in safe mode: %v", s.Surface(), err)
	}
	text := rawText(result)
	preview, isPreview := toolutil.ParseSafeModePreview(text)
	if !isPreview {
		e.T.Fatalf("safe mode did not preview the interactive flow on %s: %q", s.Surface(), text)
	}
	want := interactiveIssueTool
	if s.Surface() == harness.SurfaceDynamic {
		want = interactiveIssueAction
	}
	if preview.Tool != want {
		e.T.Errorf("the preview names %q, want %q", preview.Tool, want)
	}
	if preview.Hint == "" {
		e.T.Error("the preview carries no hint for turning safe mode off")
	}
}

// assertIssueCount reads the project's issues through client-go, beside the
// server under test, and holds the count to what the fixture created: a write
// the mode let through would show here whatever the session answered.
func assertIssueCount(e *harness.Env, project fixture.Project, want int) {
	e.T.Helper()

	listed, _, err := e.Client().GL().Issues.ListProjectIssues(project.ID, &gl.ListProjectIssuesOptions{}, gl.WithContext(e.Ctx))
	if err != nil {
		e.T.Fatalf("listing the issues of project %d: %v", project.ID, err)
	}
	if len(listed) != want {
		e.T.Errorf("project %d has %d issues, want %d: the mode let a write through", project.ID, len(listed), want)
	}
}

// assertProjectExists reads the project back through client-go, so a delete
// that a preview should have stopped is caught whatever the session said.
func assertProjectExists(e *harness.Env, project fixture.Project) {
	e.T.Helper()

	got, _, err := e.Client().GL().Projects.GetProject(project.ID, nil, gl.WithContext(e.Ctx))
	if err != nil {
		e.T.Fatalf("project %d cannot be read back after a previewed delete: %v", project.ID, err)
	}
	if got.MarkedForDeletionOn != nil {
		e.T.Errorf("project %d is marked for deletion: the preview did not stop the delete", project.ID)
	}
}
