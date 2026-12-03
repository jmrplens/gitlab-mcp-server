// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// duo_test.go covers GitLab Duo: the Duo Agent Platform's flows, Duo Chat,
// the Git command helper, Code Suggestions and an external agent's sessions.
//
// A Docker instance has a license but no GitLab Duo seat, no AI gateway and
// none of the experiments' feature flags on, so what the scenarios hold is
// what such an instance answers: the one read GitLab serves to any
// authenticated user, the project setting Code Suggestions reads, the
// refusals that name an object it does not have, and for every other action
// that the request reached GitLab and came back as GitLab's answer, never as
// a call the server refused before sending it.

package ee

import (
	"encoding/base64"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/duo"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// duoFingerprint is a machine fingerprint of the shape GitLab accepts, the
// SHA-256 of no machine in particular.
const duoFingerprint = "a3f1c2d4e5b60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"

// duoCloudEventID is a CloudEvent ID of the shape GitLab accepts.
const duoCloudEventID = "0f8fad5b-d9cb-469f-a165-70867728950e"

// gitLabAnswered asserts that a call the instance may serve or refuse came
// back either served or as GitLab's own refusal: a 404, a permission refusal
// or another error GitLab answered, and never as arguments the dispatcher
// rejected, an action it does not know, or a protocol error. It logs which,
// since the answer depends on the Duo settings of the instance.
func gitLabAnswered(e *harness.Env, id harness.ActionID, err error) {
	e.T.Helper()
	if err == nil {
		e.T.Logf("%s was served", id)
		return
	}
	said := err.Error()
	for _, refused := range []string{string(harness.FailureNotFound), string(harness.FailureForbidden), string(harness.FailureToolError)} {
		if strings.HasPrefix(said, refused) {
			e.T.Logf("%s was refused by GitLab: %s", id, said)
			return
		}
	}
	e.T.Errorf("%s did not reach GitLab: %s", id, said)
}

// TestDuo_AgentPlatform_ReadsAndRefusals reads the agent privileges, which
// GitLab serves to any authenticated user, on every surface; asks for the
// trace, a restart, a resume and a session file of a workflow that does not
// exist, which GitLab answers 404; and sends a flow, the tool listing and a
// session file upload, whose answer depends on the instance's Duo settings,
// asserting that each reached GitLab.
func TestDuo_AgentPlatform_ReadsAndRefusals(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium)))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("duo"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)

		privileges := harness.Do[duo.AgentPrivilegeListOutput](s, actionDuoWorkflowAgentPrivileges, nil)
		if !slices.ContainsFunc(privileges.AllPrivileges, func(p duo.AgentPrivilegeOutput) bool { return p.Name == "read_write_files" }) {
			e.T.Errorf("privileges = %+v, want read_write_files among them", privileges.AllPrivileges)
		}

		missing := map[string]any{"workflow_id": missingID}
		harness.Refused(s, actionDuoWorkflowTrace, missing, harness.FailureNotFound)
		harness.Refused(s, actionDuoWorkflowRestart, missing, harness.FailureNotFound)
		harness.Refused(s, actionDuoWorkflowResume, withParams(missing, map[string]any{"human_approval": true}), harness.FailureNotFound)
		missingFile := withParams(missing, map[string]any{"file_id": missingID})
		harness.Refused(s, actionDuoSessionFileGet, missingFile, harness.FailureNotFound)
		harness.Refused(s, actionDuoSessionFileDownload, missingFile, harness.FailureNotFound)

		_, err := harness.Try[duo.SessionFileOutput](s, actionDuoSessionFileUpload, withParams(missing, map[string]any{
			"filename": "shot.png", "content_base64": base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n")),
		}))
		gitLabAnswered(e, actionDuoSessionFileUpload, err)

		_, err = harness.Try[duo.WorkflowToolListOutput](s, actionDuoWorkflowToolList, nil)
		gitLabAnswered(e, actionDuoWorkflowToolList, err)

		_, err = harness.Try[duo.WorkflowOutput](s, actionDuoWorkflowCreate, map[string]any{
			"project_id": project.IDParam(), "goal": "Describe the repository", "workflow_definition": "chat",
			"environment": "web",
		})
		gitLabAnswered(e, actionDuoWorkflowCreate, err)
	})
}

// TestDuo_Generative_ReachGitLab checks on every surface that Code
// Suggestions reports a project's setting, which it reads as enabled or not
// whatever the instance's Duo settings, and that a Duo Chat question, which
// GitLab answers 404 while the access_rest_chat feature flag is off, as it
// is by default, a Git command and a code completion reach GitLab.
func TestDuo_Generative_ReachGitLab(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium)))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("duo-gen"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)

		status := harness.Do[duo.CodeSuggestionsEnabledOutput](s, actionDuoCodeSuggestionsEnabled, map[string]any{"project_path": project.Path})
		if status.ProjectPath != project.Path || (!status.Enabled && status.Reason == "") {
			e.T.Errorf("status = %+v, want the project's path and a reason when it is off", status)
		}

		_, err := harness.Try[duo.ChatCompletionOutput](s, actionDuoChatCompletion, map[string]any{"content": "What does this project do?"})
		gitLabAnswered(e, actionDuoChatCompletion, err)

		_, err = harness.Try[duo.GitCommandOutput](s, actionDuoGitCommand, map[string]any{"prompt": "squash my last three commits"})
		gitLabAnswered(e, actionDuoGitCommand, err)

		_, err = harness.Try[duo.CodeCompletionOutput](s, actionDuoCodeCompletion, map[string]any{
			"current_file": map[string]any{"file_name": "add.go", "content_above_cursor": "func add(a, b int) int {"},
			"project_path": project.Path,
		})
		gitLabAnswered(e, actionDuoCodeCompletion, err)
	})
}

// TestDuo_ExternalAgents_ReachGitLab registers an external agent's identity,
// creates, lists and completes its session and posts its audit events on
// every surface, each of which GitLab serves behind the
// ai_agent_session_tracking feature flag and the AI Catalog license, and
// asserts that each reached GitLab. When the identity and the session are
// served, the session is listed and completed with what they answered.
func TestDuo_ExternalAgents_ReachGitLab(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium)))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("duo-agent"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		projectID := map[string]any{"project_id": project.IDParam()}

		identity, err := harness.Try[duo.AgentIdentityOutput](s, actionDuoAgentIdentityRegister, withParams(projectID, map[string]any{
			"agent_type": "claude-code", "machine_fingerprint": duoFingerprint,
		}))
		gitLabAnswered(e, actionDuoAgentIdentityRegister, err)
		identityID := missingID
		if err == nil {
			identityID = identity.ID
		}

		session, err := harness.Try[duo.AgentSessionOutput](s, actionDuoAgentSessionCreate, withParams(projectID, map[string]any{
			"agent_identity_id": identityID, "agent_type": "claude-code", "sync_type": "manual", "goal": e.Name("goal"),
		}))
		gitLabAnswered(e, actionDuoAgentSessionCreate, err)
		sessionID := missingID
		if err == nil {
			sessionID = session.ID
		}

		listed, err := harness.Try[duo.AgentSessionListOutput](s, actionDuoAgentSessionList, withParams(projectID, map[string]any{"agent_type": "claude-code"}))
		gitLabAnswered(e, actionDuoAgentSessionList, err)
		if err == nil && sessionID != missingID && !slices.ContainsFunc(listed.Sessions, func(x duo.AgentSessionOutput) bool { return x.ID == sessionID }) {
			e.T.Errorf("sessions = %+v, want session %d", listed.Sessions, sessionID)
		}

		_, err = harness.Try[duo.AgentAuditEventOutput](s, actionDuoAgentAuditEventCreate, withParams(projectID, map[string]any{
			"session_id": sessionID,
			"events":     []map[string]any{{"event_name": "tool_call", "cloud_event_id": duoCloudEventID, "occurred_at": "2026-12-01T00:00:00Z"}},
		}))
		gitLabAnswered(e, actionDuoAgentAuditEventCreate, err)

		_, err = harness.Try[duo.AgentSessionOutput](s, actionDuoAgentSessionComplete, withParams(projectID, map[string]any{
			"session_id": sessionID, "status": "completed",
		}))
		gitLabAnswered(e, actionDuoAgentSessionComplete, err)
	})
}
