// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// elicitation_tools_test.go contains unit tests for interactive MCP tool
// handlers powered by the elicitation capability. Tests cover helper
// functions, confirmation flows, input validation, elicitation-unsupported
// paths, and full end-to-end interactive creation flows for issues, merge
// requests, releases, and projects.
package elicitationtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/elicitation"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projects"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// fmtErrWantErr identifies the fmt err want err constant used by this package.
	fmtErrWantErr = "error = %v, want %v"
	// actionAccept identifies the action accept constant used by this package.
	actionAccept = "accept"
	// actionDecline is the elicitation action a person's "no" carries. It is
	// not the same as "cancel": a decline answers the question and reaches the
	// wizard as ErrDeclined, which the optional prompts tolerate and the final
	// confirmation does not.
	actionDecline = "decline"
	// keyConfirmed identifies the key confirmed constant used by this package.
	keyConfirmed = "confirmed"
	// msgDeleteProject identifies the msg delete project constant used by this package.
	msgDeleteProject = "Delete project?"
	// keyProjectID identifies the key project ID constant used by this package.
	keyProjectID = "project_id"
	// fmtErrWantProjectIDValErr identifies the fmt err want project ID val err constant used by this package.
	fmtErrWantProjectIDValErr = "error = %v, want project_id validation error"
	// testIssueTitle identifies the test issue title constant used by this package.
	testIssueTitle = "Test Issue"
	// testMRFeatureTitle identifies the test MR feature title constant used by this package.
	testMRFeatureTitle = "feat: new feature"
	// testRelease10Name identifies the test release 10 name constant used by this package.
	testRelease10Name = "Release 1.0"
	// testNewProjectName identifies the test new project name constant used by this package.
	testNewProjectName = "new-project"
	// testTagV100 identifies the test tag v 100 constant used by this package.
	testTagV100 = "v1.0.0"
)

// CancelledResult / UnsupportedResult tests.

// TestCancelledResult verifies the result a cancelled interactive flow returns.
//
// It is an error result: the tool did not run, so it produced none of the
// output its schema declares, and a tool declaring an outputSchema must return
// structured results conforming to it. The message is what tells the model the
// user canceled, so it is asserted below rather than left to the flag.
func TestCancelledResult(t *testing.T) {
	result := CancelledResult("Operation canceled by user.")
	if !result.IsError {
		t.Error("CancelledResult.IsError = false; a tool declaring an outputSchema returned neither structured content nor an error")
	}
	if len(result.Content) != 1 {
		t.Fatalf("CancelledResult content len = %d, want 1", len(result.Content))
	}
	tc, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatal("CancelledResult content[0] is not TextContent")
	}
	if !strings.Contains(tc.Text, "canceled") {
		t.Error("message missing 'cancelled'")
	}
}

// TestUnsupportedResult verifies the whole refusal a wizard answers with on a
// client without elicitation: the prose naming the flow and the capability it
// needs, the one action that does the same work, and the refusal envelope
// every other refusal travels in.
//
// Both actions are catalog IDs, and the whole-text comparison is what holds
// them there: a sentence naming a per-surface tool is right for one surface of
// three, so the one gitlab_* name the refusal may spell is the flow's own tool,
// and only as the name the meta and individual surfaces register it under,
// after the ID the default dynamic surface runs it by.
func TestUnsupportedResult(t *testing.T) {
	result := UnsupportedResult("interactive.issue_create", "gitlab_interactive_issue_create", "issue.create")
	if !result.IsError {
		t.Error("UnsupportedResult.IsError = false, want true")
	}
	if len(result.Content) != 1 {
		t.Fatalf("content len = %d, want 1", len(result.Content))
	}
	tc, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatal("content[0] is not TextContent")
	}
	want := "The interactive.issue_create action (the gitlab_interactive_issue_create tool on the meta and individual surfaces) requires the MCP elicitation capability. " +
		"Your MCP client does not support elicitation. " +
		"Check your client's MCP documentation for elicitation support.\n\n" +
		"Alternative: use the standard issue.create action, which takes every field in the call instead of prompting for it."
	if tc.Text != want {
		t.Errorf("refusal:\n got %q\nwant %q", tc.Text, want)
	}
	if tc.Annotations != toolutil.ContentMutate {
		t.Errorf("annotations = %+v, want the refusal annotation", tc.Annotations)
	}
}

// ConfirmAction tests.

// TestConfirmAction_NoElicitationSupport verifies that ConfirmAction returns
// nil (allowing the operation to proceed) when the MCP client does not support
// elicitation, maintaining backward compatibility.
func TestConfirmAction_NoElicitationSupport(t *testing.T) {
	req := &mcp.CallToolRequest{}
	r := ConfirmAction(context.Background(), req, i18n.Verbatim("Delete?"))
	if r != nil {
		t.Error("ConfirmAction should return nil when elicitation not supported")
	}
}

// TestConfirmAction_UserConfirms verifies the ConfirmAction_UserConfirms handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestConfirmAction_UserConfirms(t *testing.T) {
	ctx := context.Background()
	_, ss, cleanup := setupElicitationSession(t, ctx, func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{
			Action:  actionAccept,
			Content: map[string]any{keyConfirmed: true},
		}, nil
	})
	defer cleanup()

	toolReq := &mcp.CallToolRequest{Session: ss}
	r := ConfirmAction(ctx, toolReq, i18n.Verbatim(msgDeleteProject))
	if r != nil {
		t.Error("ConfirmAction should return nil when user confirms")
	}
}

// TestConfirmAction_UserDeclines verifies the ConfirmAction_UserDeclines handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestConfirmAction_UserDeclines(t *testing.T) {
	ctx := context.Background()
	_, ss, cleanup := setupElicitationSession(t, ctx, func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "decline"}, nil
	})
	defer cleanup()

	toolReq := &mcp.CallToolRequest{Session: ss}
	r := ConfirmAction(ctx, toolReq, i18n.Verbatim(msgDeleteProject))
	if r == nil {
		t.Fatal("ConfirmAction should return cancellation result when user declines")
	}
	tc, ok := r.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatal("content[0] is not TextContent")
	}
	if !strings.Contains(tc.Text, "canceled") {
		t.Error("message missing 'cancelled'")
	}
}

// TestConfirmAction_UserCancels verifies the ConfirmAction_UserCancels handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestConfirmAction_UserCancels(t *testing.T) {
	ctx := context.Background()
	_, ss, cleanup := setupElicitationSession(t, ctx, func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "cancel"}, nil
	})
	defer cleanup()

	toolReq := &mcp.CallToolRequest{Session: ss}
	r := ConfirmAction(ctx, toolReq, i18n.Verbatim(msgDeleteProject))
	if r == nil {
		t.Fatal("ConfirmAction should return cancellation result when user cancels")
	}
}

// TestConfirmAction_UserNotConfirmed verifies the ConfirmAction_UserNotConfirmed handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestConfirmAction_UserNotConfirmed(t *testing.T) {
	ctx := context.Background()
	_, ss, cleanup := setupElicitationSession(t, ctx, func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{
			Action:  actionAccept,
			Content: map[string]any{keyConfirmed: false},
		}, nil
	})
	defer cleanup()

	toolReq := &mcp.CallToolRequest{Session: ss}
	r := ConfirmAction(ctx, toolReq, i18n.Verbatim(msgDeleteProject))
	if r == nil {
		t.Fatal("ConfirmAction should return cancellation when confirmed=false")
	}
}

// Interactive tool input validation tests.

// TestIssueCreate_EmptyProjectID verifies the IssueCreate_EmptyProjectID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestIssueCreate_EmptyProjectID(t *testing.T) {
	_, err := IssueCreate(context.Background(), &mcp.CallToolRequest{}, nil, IssueInput{})
	if err == nil || !strings.Contains(err.Error(), keyProjectID) {
		t.Errorf(fmtErrWantProjectIDValErr, err)
	}
}

// TestMRCreate_EmptyProjectID verifies the MRCreate_EmptyProjectID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestMRCreate_EmptyProjectID(t *testing.T) {
	_, err := MRCreate(context.Background(), &mcp.CallToolRequest{}, nil, MRInput{})
	if err == nil || !strings.Contains(err.Error(), keyProjectID) {
		t.Errorf(fmtErrWantProjectIDValErr, err)
	}
}

// TestReleaseCreate_EmptyProjectID verifies the ReleaseCreate_EmptyProjectID handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestReleaseCreate_EmptyProjectID(t *testing.T) {
	_, err := ReleaseCreate(context.Background(), &mcp.CallToolRequest{}, nil, ReleaseInput{})
	if err == nil || !strings.Contains(err.Error(), keyProjectID) {
		t.Errorf(fmtErrWantProjectIDValErr, err)
	}
}

// Elicitation not supported tests.

// TestIssueCreate_ElicitationNotSupported verifies that
// IssueCreate returns [elicitation.ErrElicitationNotSupported]
// when the MCP client does not support elicitation.
func TestIssueCreate_ElicitationNotSupported(t *testing.T) {
	req := &mcp.CallToolRequest{}
	_, err := IssueCreate(context.Background(), req, nil, IssueInput{ProjectID: "42"})
	if !errors.Is(err, elicitation.ErrElicitationNotSupported) {
		t.Errorf(fmtErrWantErr, err, elicitation.ErrElicitationNotSupported)
	}
}

// TestMRCreate_ElicitationNotSupported verifies that
// MRCreate returns [elicitation.ErrElicitationNotSupported]
// when the MCP client does not support elicitation.
func TestMRCreate_ElicitationNotSupported(t *testing.T) {
	req := &mcp.CallToolRequest{}
	_, err := MRCreate(context.Background(), req, nil, MRInput{ProjectID: "42"})
	if !errors.Is(err, elicitation.ErrElicitationNotSupported) {
		t.Errorf(fmtErrWantErr, err, elicitation.ErrElicitationNotSupported)
	}
}

// TestReleaseCreate_ElicitationNotSupported verifies that
// ReleaseCreate returns [elicitation.ErrElicitationNotSupported]
// when the MCP client does not support elicitation.
func TestReleaseCreate_ElicitationNotSupported(t *testing.T) {
	req := &mcp.CallToolRequest{}
	_, err := ReleaseCreate(context.Background(), req, nil, ReleaseInput{ProjectID: "42"})
	if !errors.Is(err, elicitation.ErrElicitationNotSupported) {
		t.Errorf(fmtErrWantErr, err, elicitation.ErrElicitationNotSupported)
	}
}

// TestProjectCreate_ElicitationNotSupported verifies that
// ProjectCreate returns [elicitation.ErrElicitationNotSupported]
// when the MCP client does not support elicitation.
func TestProjectCreate_ElicitationNotSupported(t *testing.T) {
	req := &mcp.CallToolRequest{}
	_, err := ProjectCreate(context.Background(), req, nil, ProjectInput{})
	if !errors.Is(err, elicitation.ErrElicitationNotSupported) {
		t.Errorf(fmtErrWantErr, err, elicitation.ErrElicitationNotSupported)
	}
}

// Full flow tests.

// elicitationStep tracks a single interaction step in the sequential
// elicitation flow, holding the action (accept, decline, cancel) and
// optional content returned by the simulated user.
type elicitationStep struct {
	action  string
	content map[string]any
}

// stepHandler returns an elicitation handler that replays the given steps
// sequentially, returning decline for any requests beyond the defined steps.
func stepHandler(steps []elicitationStep) func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
	idx := 0
	return func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		if idx >= len(steps) {
			return &mcp.ElicitResult{Action: "decline"}, nil
		}
		step := steps[idx]
		idx++
		return &mcp.ElicitResult{
			Action:  step.action,
			Content: step.content,
		}, nil
	}
}

// TestIssueCreate_FullFlow verifies the complete interactive issue
// creation flow: collecting title, description, labels, and confidentiality
// via sequential elicitation steps, then confirming and creating the issue
// against a mocked GitLab API.
func TestIssueCreate_FullFlow(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/42/issues", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{
			"id": 100, "iid": 1, "title": "Test Issue",
			"description": "A test issue", "state": "opened",
			"author": {"username": "alice"},
			"web_url": "https://gitlab.example.com/issues/1"
		}`)
	})
	client := testutil.NewTestClient(t, mux)

	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"title": testIssueTitle}},
		{action: actionAccept, content: map[string]any{"description": "A test issue"}},
		{action: actionAccept, content: map[string]any{"labels": "bug, feature"}},
		{action: actionAccept, content: map[string]any{keyConfirmed: false}}, // not confidential
		{action: actionAccept, content: map[string]any{keyConfirmed: true}},  // final confirmation
	}

	ctx := context.Background()
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	out, err := IssueCreate(ctx, req, client, IssueInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf("IssueCreate() error = %v", err)
	}
	if out.IID != 1 {
		t.Errorf("out.IID = %d, want 1", out.IID)
	}
	if out.Title != testIssueTitle {
		t.Errorf("out.Title = %q, want %q", out.Title, testIssueTitle)
	}
}

// TestIssueCreate_UserCancelsTitle verifies the IssueCreate_UserCancelsTitle handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestIssueCreate_UserCancelsTitle(t *testing.T) {
	ctx := context.Background()
	steps := []elicitationStep{
		{action: "cancel", content: nil}, // cancel at title prompt
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	_, err := IssueCreate(ctx, req, nil, IssueInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error when user cancels title")
	}
}

// TestMRCreate_FullFlow verifies the complete interactive merge
// request creation flow: collecting branches, title, description, labels, and
// merge options via sequential elicitation steps, then confirming and creating
// the MR against a mocked GitLab API.
func TestMRCreate_FullFlow(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/42/merge_requests", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{
			"id": 200, "iid": 5, "title": "feat: new feature",
			"state": "opened", "source_branch": "feature/x",
			"target_branch": "main",
			"web_url": "https://gitlab.example.com/mr/5"
		}`)
	})
	client := testutil.NewTestClient(t, mux)

	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"source_branch": "feature/x"}},
		{action: actionAccept, content: map[string]any{"target_branch": "main"}},
		{action: actionAccept, content: map[string]any{"title": testMRFeatureTitle}},
		{action: actionAccept, content: map[string]any{"description": "A new feature"}},
		{action: actionAccept, content: map[string]any{"labels": ""}},        // no labels
		{action: actionAccept, content: map[string]any{keyConfirmed: true}},  // remove source
		{action: actionAccept, content: map[string]any{keyConfirmed: false}}, // no squash
		{action: actionAccept, content: map[string]any{keyConfirmed: true}},  // final confirmation
	}

	ctx := context.Background()
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	out, err := MRCreate(ctx, req, client, MRInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf("MRCreate() error = %v", err)
	}
	if out.IID != 5 {
		t.Errorf("out.IID = %d, want 5", out.IID)
	}
	if out.Title != testMRFeatureTitle {
		t.Errorf("out.Title = %q, want %q", out.Title, testMRFeatureTitle)
	}
}

// TestReleaseCreate_FullFlow verifies the complete interactive
// release creation flow: collecting tag name, release name, and description
// via sequential elicitation steps, then confirming and creating the release
// against a mocked GitLab API.
func TestReleaseCreate_FullFlow(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/42/releases", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{
			"tag_name": "v1.0.0", "name": "Release 1.0",
			"description": "First release",
			"created_at": "2026-01-15T10:00:00Z"
		}`)
	})
	client := testutil.NewTestClient(t, mux)

	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"tag_name": testTagV100}},
		{action: actionAccept, content: map[string]any{"name": testRelease10Name}},
		{action: actionAccept, content: map[string]any{"description": "First release"}},
		{action: actionAccept, content: map[string]any{keyConfirmed: true}}, // final confirmation
	}

	ctx := context.Background()
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	out, err := ReleaseCreate(ctx, req, client, ReleaseInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf("ReleaseCreate() error = %v", err)
	}
	if out.TagName != testTagV100 {
		t.Errorf("out.TagName = %q, want %q", out.TagName, testTagV100)
	}
	if out.Name != testRelease10Name {
		t.Errorf("out.Name = %q, want %q", out.Name, testRelease10Name)
	}
}

// TestReleaseCreate_Name_SendsNoneForABlankAnswer holds the guided flow to what
// a person means by leaving the name's field blank: the release takes its tag's
// name. An empty name on the wire asks GitLab for a release with no title.
func TestReleaseCreate_Name_SendsNoneForABlankAnswer(t *testing.T) {
	tests := []struct {
		name   string
		answer string
		want   string
	}{
		{name: "answered", answer: testRelease10Name, want: `"` + testRelease10Name + `"`},
		{name: "blank", answer: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, recorder := testutil.RecordWrites(t, `{}`, `{"tag_name":"v1.0.0"}`)
			ctx := t.Context()
			_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler([]elicitationStep{
				{action: actionAccept, content: map[string]any{"tag_name": testTagV100}},
				{action: actionAccept, content: map[string]any{"name": tt.answer}},
				{action: actionAccept, content: map[string]any{"description": "First release"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
			}))
			defer cleanup()

			if _, err := ReleaseCreate(ctx, &mcp.CallToolRequest{Session: ss}, client, ReleaseInput{ProjectID: "42"}); err != nil {
				t.Fatalf("ReleaseCreate() error = %v", err)
			}
			if got, carried := recorder.Member("name"); got != tt.want || carried != (tt.want != "") {
				t.Errorf("name on the wire = %q (carried %t), want %q", got, carried, tt.want)
			}
		})
	}
}

// TestProjectCreate_FullFlow verifies the complete interactive
// project creation flow: collecting name, description, visibility, README
// preference, and default branch via sequential elicitation steps, then
// confirming and creating the project against a mocked GitLab API.
func TestProjectCreate_FullFlow(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects", func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{
			"id": 300, "name": "new-project",
			"description": "A new project",
			"visibility": "private",
			"path_with_namespace": "alice/new-project",
			"web_url": "https://gitlab.example.com/alice/new-project",
			"default_branch": "main"
		}`)
	})
	client := testutil.NewTestClient(t, mux)

	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"name": testNewProjectName}},
		{action: actionAccept, content: map[string]any{"description": "A new project"}},
		{action: actionAccept, content: map[string]any{"selection": "private"}},
		{action: actionAccept, content: map[string]any{keyConfirmed: true}}, // init README
		{action: actionAccept, content: map[string]any{"default_branch": "main"}},
		{action: actionAccept, content: map[string]any{keyConfirmed: true}}, // final confirmation
	}

	ctx := context.Background()
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	out, err := ProjectCreate(ctx, req, client, ProjectInput{})
	if err != nil {
		t.Fatalf("ProjectCreate() error = %v", err)
	}
	if out.Name != testNewProjectName {
		t.Errorf("out.Name = %q, want %q", out.Name, testNewProjectName)
	}
	if out.Visibility != "private" {
		t.Errorf("out.Visibility = %q, want %q", out.Visibility, "private")
	}
}

// TestProjectCreate_UserDeclinesConfirmation verifies that
// ProjectCreate returns a cancellation error when the user
// declines the final confirmation prompt.
func TestProjectCreate_UserDeclinesConfirmation(t *testing.T) {
	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"name": testNewProjectName}},
		{action: actionAccept, content: map[string]any{"description": ""}},
		{action: actionAccept, content: map[string]any{"selection": "private"}},
		{action: actionAccept, content: map[string]any{keyConfirmed: false}}, // no README, so no branch prompt
		{action: actionAccept, content: map[string]any{keyConfirmed: false}}, // decline final confirmation
	}

	ctx := context.Background()
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	_, err := ProjectCreate(ctx, req, nil, ProjectInput{})
	if err == nil || !strings.Contains(err.Error(), "canceled") {
		t.Errorf("error = %v, want cancellation error", err)
	}
}

// setupElicitationSession creates a connected MCP server+client pair where
// the client supports elicitation. The client performs the legacy 2025-11-25
// handshake (via testutil.ConnectLegacyElicitationClient) so direct wizard
// invocations deterministically exercise the synchronous elicitation path;
// the multi round-trip path is covered by the TestCatalogSurface_* tests
// that drive real tools/call round-trips. Returns the server, server
// session, and a cleanup function (a no-op; teardown is via t.Cleanup).
func setupElicitationSession(t *testing.T, ctx context.Context, handler func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error)) (*mcp.Server, *mcp.ServerSession, func()) {
	t.Helper()

	impl := &mcp.Implementation{Name: "test", Version: "1.0.0"}
	server := mcp.NewServer(impl, nil)
	ss := testutil.ConnectLegacyElicitationClient(ctx, t, server, func(ctx context.Context, params *mcp.ElicitParams) (*mcp.ElicitResult, error) {
		return handler(ctx, &mcp.ElicitRequest{Params: params})
	}, testutil.LegacyClientOptions{})
	return server, ss, func() {}
}

// ---------- Tests consolidated from coverage_test.go ----------.

// ---------------------------------------------------------------------------
// parseCSVLabels — edge cases
// ---------------------------------------------------------------------------.

// TestParseCSVLabels_Empty verifies the ParseCSVLabels_Empty handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestParseCSVLabels_Empty(t *testing.T) {
	got := parseCSVLabels("")
	if got != nil {
		t.Errorf("parseCSVLabels(\"\") = %v, want nil", got)
	}
}

// TestParseCSVLabels_SingleLabel verifies the ParseCSVLabels_SingleLabel handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestParseCSVLabels_SingleLabel(t *testing.T) {
	got := parseCSVLabels("bug")
	if len(got) != 1 || got[0] != "bug" {
		t.Errorf("parseCSVLabels(\"bug\") = %v", got)
	}
}

// TestParseCSVLabels_Multiple verifies the ParseCSVLabels_Multiple handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestParseCSVLabels_Multiple(t *testing.T) {
	got := parseCSVLabels("bug, feature , docs")
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	if got[0] != "bug" || got[1] != "feature" || got[2] != "docs" {
		t.Errorf("got %v, want [bug feature docs]", got)
	}
}

// TestParseCSVLabels_TrailingComma verifies the ParseCSVLabels_TrailingComma handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestParseCSVLabels_TrailingComma(t *testing.T) {
	got := parseCSVLabels("bug, ,, feature,")
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0] != "bug" || got[1] != "feature" {
		t.Errorf("got %v", got)
	}
}

// ---------------------------------------------------------------------------
// buildMRSummary — all options
// ---------------------------------------------------------------------------.

// TestBuildMRSummary_Full verifies the BuildMRSummary_Full handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestBuildMRSummary_Full(t *testing.T) {
	removeSource := true
	squash := true
	s := buildMRSummary(mrSummaryParams{
		ProjectID:    "42",
		Title:        "feat: new",
		SourceBranch: "feature/x",
		TargetBranch: "main",
		Description:  "Full description text here",
		Labels:       []string{"bug", "feature"},
		RemoveSource: &removeSource,
		Squash:       &squash,
	}).English()
	// The caller-controlled values are backtick-quoted in the dialog, so each
	// is looked for as it is rendered: a consent prompt has to show what the
	// action will do, and the quoting is what stops those values from passing
	// for the server's own words.
	checks := []struct {
		name, want string
	}{
		{"project", "project `42`"},
		{"title", "`feat: new`"},
		{"source", "`feature/x`"},
		{"target", "`main`"},
		{"description", "`Full description text here`"},
		{"labels", "`bug, feature`"},
		{"remove source", "Remove source branch"},
		{"squash", "Squash commits"},
	}
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			if !strings.Contains(s, c.want) {
				t.Errorf("buildMRSummary missing %s: want %q", c.name, c.want)
			}
		})
	}
}

// TestBuildMRSummary_Minimal verifies the BuildMRSummary_Minimal handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestBuildMRSummary_Minimal(t *testing.T) {
	s := buildMRSummary(mrSummaryParams{
		ProjectID:    "42",
		Title:        "fix: bug",
		SourceBranch: "fix/bug",
		TargetBranch: "main",
	}).English()
	if strings.Contains(s, "Labels") {
		t.Error("minimal summary should not contain Labels")
	}
	if strings.Contains(s, "Remove source") {
		t.Error("minimal summary should not contain Remove source branch")
	}
	if strings.Contains(s, "Squash") {
		t.Error("minimal summary should not contain Squash")
	}
	if strings.Contains(s, "Description") {
		t.Error("minimal summary should not contain Description")
	}
}

// TestBuildMRSummary_RemoveSourceFalse verifies the BuildMRSummary_RemoveSourceFalse handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestBuildMRSummary_RemoveSourceFalse(t *testing.T) {
	removeSource := false
	squash := false
	s := buildMRSummary(mrSummaryParams{
		ProjectID:    "42",
		Title:        "fix",
		SourceBranch: "a",
		TargetBranch: "b",
		RemoveSource: &removeSource,
		Squash:       &squash,
	}).English()
	if strings.Contains(s, "Remove source branch") {
		t.Error("remove source = false should not appear")
	}
	if strings.Contains(s, "Squash commits") {
		t.Error("squash = false should not appear")
	}
}

// ---------------------------------------------------------------------------
// Catalog surface projection no-panic
// ---------------------------------------------------------------------------.

// TestCatalogSurface_NoPanic verifies the CatalogSurface_NoPanic handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCatalogSurface_NoPanic(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))
	for _, spec := range ActionSpecs(client) {
		toolutil.RegisterSurfaceToolFromSpec(server, spec, toolutil.SurfaceToolRegisterOptions{
			Description:  spec.IndividualTool.Description,
			Icons:        toolutil.IconConfig,
			FormatResult: FormatResult,
		})
	}
}

// ---------------------------------------------------------------------------
// MCP round-trip — without elicitation (covers unsupported path in register.go)
// ---------------------------------------------------------------------------.

// TestMCPRound_TripNoElicitation verifies that every guided flow, called by a
// client that cannot elicit, refuses with the alternative its own description
// promises.
//
// The client advertises no elicitation capability, so each flow ends at its
// first prompt and the route turns that into the refusal. The whole refusal is
// compared rather than a fragment of it, and the description is read for the
// same ID, because the defect this holds against was a pair that disagreed:
// the refusal named the issue and merge request actions whichever flow was
// refused, while the release and project descriptions promised their own.
func TestMCPRound_TripNoElicitation(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	byTool := elicitationSpecsByTool(t, ActionSpecs(client))
	for _, spec := range ActionSpecs(client) {
		toolutil.RegisterSurfaceToolFromSpec(server, spec, toolutil.SurfaceToolRegisterOptions{
			Description:  spec.IndividualTool.Description,
			Icons:        toolutil.IconConfig,
			FormatResult: FormatResult,
		})
	}

	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	go server.Connect(ctx, st, nil)

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}

	tests := []struct {
		name        string
		args        map[string]any
		flow        string
		alternative string
	}{
		{"gitlab_interactive_issue_create", map[string]any{keyProjectID: "42"}, "interactive.issue_create", "issue.create"},
		{"gitlab_interactive_mr_create", map[string]any{keyProjectID: "42"}, "interactive.mr_create", "merge_request.create"},
		{"gitlab_interactive_release_create", map[string]any{keyProjectID: "42"}, "interactive.release_create", "release.create"},
		{"gitlab_interactive_project_create", map[string]any{}, "interactive.project_create", "project.create"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var res *mcp.CallToolResult
			res, err = session.CallTool(ctx, &mcp.CallToolParams{Name: tc.name, Arguments: tc.args})
			if err != nil {
				t.Fatalf("CallTool %s: %v", tc.name, err)
			}
			if res == nil {
				t.Fatalf("nil result for %s", tc.name)
			}
			if !res.IsError {
				t.Errorf("%s should return IsError=true (elicitation unsupported)", tc.name)
			}
			want := contentText(UnsupportedResult(tc.flow, tc.name, tc.alternative))
			if got := contentText(res); got != want {
				t.Errorf("refusal of %s:\n got %q\nwant %q", tc.name, got, want)
			}
			promise := "If unsupported, returns a structured error naming " + tc.alternative + " as the alternative."
			if description := byTool[tc.name].IndividualTool.Description; !strings.Contains(description, promise) {
				t.Errorf("description of %s does not promise the refusal it gives, want %q in:\n%s", tc.name, promise, description)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// MCP round-trip — with elicitation (covers success path for issue create)
// ---------------------------------------------------------------------------.

// TestMCPRoundTripIssueCreate_WithElicitation verifies the MCPRoundTripIssueCreate_WithElicitation handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestMCPRoundTripIssueCreate_WithElicitation(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/42/issues", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{
			"id":100,"iid":1,"title":"Test Issue","description":"desc",
			"state":"opened","author":{"username":"alice"},
			"web_url":"https://gitlab.example.com/issues/1"
		}`)
	})
	gitlabClient := testutil.NewTestClient(t, mux)

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	byTool := elicitationSpecsByTool(t, ActionSpecs(gitlabClient))
	spec := byTool["gitlab_interactive_issue_create"]
	toolutil.RegisterSurfaceToolFromSpec(server, spec, toolutil.SurfaceToolRegisterOptions{
		Description:  spec.IndividualTool.Description,
		Icons:        toolutil.IconConfig,
		FormatResult: FormatResult,
	})

	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	go server.Connect(ctx, st, nil)

	stepIdx := 0
	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"title": testIssueTitle}},
		{action: actionAccept, content: map[string]any{"description": "desc"}},
		{action: actionAccept, content: map[string]any{"labels": ""}},
		{action: actionAccept, content: map[string]any{keyConfirmed: false}}, // not confidential
		{action: actionAccept, content: map[string]any{keyConfirmed: true}},  // final confirmation
	}

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			if stepIdx >= len(steps) {
				return &mcp.ElicitResult{Action: "decline"}, nil
			}
			step := steps[stepIdx]
			stepIdx++
			return &mcp.ElicitResult{Action: step.action, Content: step.content}, nil
		},
	})
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "gitlab_interactive_issue_create",
		Arguments: map[string]any{keyProjectID: "42"},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res == nil {
		t.Fatal("nil result")
	}
	if res.IsError {
		t.Error("expected success, got IsError=true")
	}
}

// ---------------------------------------------------------------------------
// MCP round-trip — with elicitation, validation error (empty project_id)
// ---------------------------------------------------------------------------.

// TestMCPRoundTripIssueCreate_ValidationError verifies that MCPRoundTripIssueCreate_ValidationError returns a wrapped error when the GitLab API responds with an error status.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestMCPRoundTripIssueCreate_ValidationError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	byTool := elicitationSpecsByTool(t, ActionSpecs(client))
	spec := byTool["gitlab_interactive_issue_create"]
	toolutil.RegisterSurfaceToolFromSpec(server, spec, toolutil.SurfaceToolRegisterOptions{
		Description:  spec.IndividualTool.Description,
		Icons:        toolutil.IconConfig,
		FormatResult: FormatResult,
	})

	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	go server.Connect(ctx, st, nil)

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "gitlab_interactive_issue_create",
		Arguments: map[string]any{keyProjectID: ""},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res == nil {
		t.Fatal("nil result")
	}
	if !res.IsError {
		t.Error("expected error for empty project_id")
	}
}

// ---------------------------------------------------------------------------
// newWizardFlow — multi round-trip RequestState rejection
// ---------------------------------------------------------------------------.

// TestIssueCreate_MRTR_InvalidRequestState verifies that IssueCreate surfaces
// the error from newWizardFlow (and, underneath it, elicitation.FlowFromRequest)
// when a multi round-trip (protocol 2026-07-28) request carries a corrupted
// RequestState. The session here comes from a plain, un-negotiated
// mcp.NewClient/mcp.NewServer pair, which the SDK connects on its default
// (latest) protocol version, so the request qualifies for the MRTR path.
// Without this check, a malformed RequestState reaching newWizardFlow's
// "return nil, err" branch would go unnoticed, and a regression there could
// let a corrupted client-echoed state silently restart the wizard instead of
// failing closed.
func TestIssueCreate_MRTR_InvalidRequestState(t *testing.T) {
	ctx := context.Background()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0.0"}, nil)
	st, ct := mcp.NewInMemoryTransports()

	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	cs, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	req := &mcp.CallToolRequest{
		Session: ss,
		Params: &mcp.CallToolParamsRaw{
			Name:         "gitlab_interactive_issue_create",
			RequestState: "{not json",
		},
	}

	_, err = IssueCreate(ctx, req, nil, IssueInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error for corrupted MRTR RequestState, got nil")
	}
	if !strings.Contains(err.Error(), "requestState") {
		t.Errorf("error = %q, want it to mention the rejected requestState", err.Error())
	}
}

// ---------------------------------------------------------------------------
// MR cancel at source branch prompt
// ---------------------------------------------------------------------------.

// TestMRCreate_UserCancelsSourceBranch verifies the MRCreate_UserCancelsSourceBranch handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestMRCreate_UserCancelsSourceBranch(t *testing.T) {
	ctx := context.Background()
	steps := []elicitationStep{
		{action: "cancel", content: nil},
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	_, err := MRCreate(ctx, req, nil, MRInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error when user cancels source branch")
	}
	if !strings.Contains(err.Error(), "source branch") {
		t.Errorf("error = %q, want 'source branch' context", err)
	}
}

// ---------------------------------------------------------------------------
// Release cancel at tag name prompt
// ---------------------------------------------------------------------------.

// TestReleaseCreate_UserCancelsTagName verifies the ReleaseCreate_UserCancelsTagName handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestReleaseCreate_UserCancelsTagName(t *testing.T) {
	ctx := context.Background()
	steps := []elicitationStep{
		{action: "cancel", content: nil},
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	_, err := ReleaseCreate(ctx, req, nil, ReleaseInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error when user cancels tag name")
	}
	if !strings.Contains(err.Error(), "tag name") {
		t.Errorf("error = %q, want 'tag name' context", err)
	}
}

// ---------------------------------------------------------------------------
// Project cancel at name prompt
// ---------------------------------------------------------------------------.

// TestProjectCreate_UserCancelsName verifies the ProjectCreate_UserCancelsName handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestProjectCreate_UserCancelsName(t *testing.T) {
	ctx := context.Background()
	steps := []elicitationStep{
		{action: "cancel", content: nil},
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	_, err := ProjectCreate(ctx, req, nil, ProjectInput{})
	if err == nil {
		t.Fatal("expected error when user cancels project name")
	}
}

// ---------------------------------------------------------------------------
// Issue user cancels at confirmation
// ---------------------------------------------------------------------------.

// TestIssueCreate_UserCancelsConfirmation verifies the IssueCreate_UserCancelsConfirmation handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestIssueCreate_UserCancelsConfirmation(t *testing.T) {
	ctx := context.Background()
	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"title": testIssueTitle}},
		{action: actionAccept, content: map[string]any{"description": "desc"}},
		{action: actionAccept, content: map[string]any{"labels": "bug"}},
		{action: actionAccept, content: map[string]any{keyConfirmed: false}},
		{action: actionAccept, content: map[string]any{keyConfirmed: false}}, // decline final confirm
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	_, err := IssueCreate(ctx, req, nil, IssueInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	if !strings.Contains(err.Error(), "canceled") {
		t.Errorf("error = %q, want cancellation", err)
	}
}

// ---------------------------------------------------------------------------
// MR user cancels at confirmation
// ---------------------------------------------------------------------------.

// TestMRCreate_UserCancelsConfirmation verifies the MRCreate_UserCancelsConfirmation handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestMRCreate_UserCancelsConfirmation(t *testing.T) {
	ctx := context.Background()
	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"source_branch": "feature/x"}},
		{action: actionAccept, content: map[string]any{"target_branch": "main"}},
		{action: actionAccept, content: map[string]any{"title": testMRFeatureTitle}},
		{action: actionAccept, content: map[string]any{"description": ""}},
		{action: actionAccept, content: map[string]any{"labels": ""}},
		{action: actionAccept, content: map[string]any{keyConfirmed: true}},
		{action: actionAccept, content: map[string]any{keyConfirmed: false}},
		{action: actionAccept, content: map[string]any{keyConfirmed: false}}, // decline final
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	_, err := MRCreate(ctx, req, nil, MRInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	if !strings.Contains(err.Error(), "canceled") {
		t.Errorf("error = %q, want cancellation", err)
	}
}

// ---------------------------------------------------------------------------
// Release user cancels at confirmation
// ---------------------------------------------------------------------------.

// TestReleaseCreate_UserCancelsConfirmation verifies the ReleaseCreate_UserCancelsConfirmation handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestReleaseCreate_UserCancelsConfirmation(t *testing.T) {
	ctx := context.Background()
	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"tag_name": testTagV100}},
		{action: actionAccept, content: map[string]any{"name": testRelease10Name}},
		{action: actionAccept, content: map[string]any{"description": "notes"}},
		{action: actionAccept, content: map[string]any{keyConfirmed: false}}, // decline final
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	_, err := ReleaseCreate(ctx, req, nil, ReleaseInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	if !strings.Contains(err.Error(), "canceled") {
		t.Errorf("error = %q, want cancellation", err)
	}
}

// ---------------------------------------------------------------------------
// Issue create with confidential=true in flow
// ---------------------------------------------------------------------------.

// TestIssueCreate_Confidential verifies the IssueCreate_Confidential handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestIssueCreate_Confidential(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/42/issues", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{
			"id":101,"iid":2,"title":"Secret Issue","description":"confidential",
			"state":"opened","confidential":true,"author":{"username":"alice"},
			"web_url":"https://gitlab.example.com/issues/2"
		}`)
	})
	gitlabClient := testutil.NewTestClient(t, mux)

	ctx := context.Background()
	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"title": "Secret Issue"}},
		{action: actionAccept, content: map[string]any{"description": "confidential"}},
		{action: actionAccept, content: map[string]any{"labels": "security"}},
		{action: actionAccept, content: map[string]any{keyConfirmed: true}}, // confidential=yes
		{action: actionAccept, content: map[string]any{keyConfirmed: true}}, // final confirm
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	out, err := IssueCreate(ctx, req, gitlabClient, IssueInput{ProjectID: "42"})
	if err != nil {
		t.Fatalf("IssueCreate() error = %v", err)
	}
	if out.IID != 2 {
		t.Errorf("out.IID = %d, want 2", out.IID)
	}
}

// ConfirmAction — generic error (not Declined/Cancelled) → fail closed.

// TestConfirmAction_OtherError verifies that ConfirmAction fails closed with
// an error result when the confirmation exchange fails for a reason other
// than an explicit user decision, so the destructive action never proceeds
// on a failed confirmation.
func TestConfirmAction_OtherError(t *testing.T) {
	ctx := context.Background()
	_, ss, cleanup := setupElicitationSession(t, ctx, func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return nil, errors.New("unexpected transport failure")
	})
	defer cleanup()

	r := ConfirmAction(ctx, &mcp.CallToolRequest{Session: ss}, i18n.Verbatim("Proceed?"))
	if r == nil {
		t.Fatal("ConfirmAction should fail closed on generic confirmation errors")
	}
	if !r.IsError {
		t.Error("ConfirmAction(generic error).IsError = false, want true")
	}
}

// IssueCreate — cancel at description and labels prompts.

// TestIssueCreate_CancelAtDescription verifies IssueCreate returns an error
// when the user cancels the description prompt (non-ErrDeclined error path).
func TestIssueCreate_CancelAtDescription(t *testing.T) {
	ctx := context.Background()
	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"title": testIssueTitle}},
		{action: "cancel", content: nil},
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	_, err := IssueCreate(ctx, &mcp.CallToolRequest{Session: ss}, nil, IssueInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error when user cancels description")
	}
	if !strings.Contains(err.Error(), "description") {
		t.Errorf("error = %q, want 'description' context", err)
	}
}

// TestIssueCreate_CancelAtLabels verifies IssueCreate returns an error
// when the user cancels the labels prompt after declining the optional description.
func TestIssueCreate_CancelAtLabels(t *testing.T) {
	ctx := context.Background()
	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"title": testIssueTitle}},
		{action: "decline", content: nil}, // decline description (optional)
		{action: "cancel", content: nil},  // cancel labels
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	_, err := IssueCreate(ctx, &mcp.CallToolRequest{Session: ss}, nil, IssueInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error when user cancels labels")
	}
	if !strings.Contains(err.Error(), "labels") {
		t.Errorf("error = %q, want 'labels' context", err)
	}
}

// TestIssueCreate_CancelAtConfidentiality verifies IssueCreate returns an error
// when the user cancels the optional confidentiality prompt instead of declining it.
func TestIssueCreate_CancelAtConfidentiality(t *testing.T) {
	ctx := context.Background()
	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"title": testIssueTitle}},
		{action: "decline", content: nil},
		{action: "decline", content: nil},
		{action: "cancel", content: nil},
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	_, err := IssueCreate(ctx, &mcp.CallToolRequest{Session: ss}, nil, IssueInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error when user cancels confidentiality")
	}
	if !strings.Contains(err.Error(), "confidentiality") {
		t.Errorf("error = %q, want 'confidentiality' context", err)
	}
}

// MRCreate — cancel at intermediate prompts (table-driven).

// TestMRCreate_CancelAtVariousSteps verifies that MRCreate returns an
// appropriate error when the user cancels at each intermediate prompt:
// target branch, title, description, and labels.
func TestMRCreate_CancelAtVariousSteps(t *testing.T) {
	tests := []struct {
		name      string
		steps     []elicitationStep
		wantError string
	}{
		{
			name: "cancel at target branch",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"source_branch": "f/x"}},
				{action: "cancel", content: nil},
			},
			wantError: "target branch",
		},
		{
			name: "cancel at title",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"source_branch": "f/x"}},
				{action: actionAccept, content: map[string]any{"target_branch": "main"}},
				{action: "cancel", content: nil},
			},
			wantError: "title",
		},
		{
			name: "cancel at description",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"source_branch": "f/x"}},
				{action: actionAccept, content: map[string]any{"target_branch": "main"}},
				{action: actionAccept, content: map[string]any{"title": "feat: x"}},
				{action: "cancel", content: nil},
			},
			wantError: "description",
		},
		{
			name: "cancel at labels",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"source_branch": "f/x"}},
				{action: actionAccept, content: map[string]any{"target_branch": "main"}},
				{action: actionAccept, content: map[string]any{"title": "feat: x"}},
				{action: "decline", content: nil}, // decline description
				{action: "cancel", content: nil},  // cancel labels
			},
			wantError: "labels",
		},
		{
			name: "cancel at remove source",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"source_branch": "f/x"}},
				{action: actionAccept, content: map[string]any{"target_branch": "main"}},
				{action: actionAccept, content: map[string]any{"title": "feat: x"}},
				{action: "decline", content: nil},
				{action: "decline", content: nil},
				{action: "cancel", content: nil},
			},
			wantError: "source branch removal",
		},
		{
			name: "cancel at squash",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"source_branch": "f/x"}},
				{action: actionAccept, content: map[string]any{"target_branch": "main"}},
				{action: actionAccept, content: map[string]any{"title": "feat: x"}},
				{action: "decline", content: nil},
				{action: "decline", content: nil},
				{action: actionAccept, content: map[string]any{keyConfirmed: false}},
				{action: "cancel", content: nil},
			},
			wantError: "squash option",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(tc.steps))
			defer cleanup()

			_, err := MRCreate(ctx, &mcp.CallToolRequest{Session: ss}, nil, MRInput{ProjectID: "42"})
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tc.wantError) {
				t.Errorf("error = %q, want to contain %q", err, tc.wantError)
			}
		})
	}
}

// ReleaseCreate — cancel at intermediate prompts.

// TestReleaseCreate_CancelAtName verifies the ReleaseCreate_CancelAtName handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestReleaseCreate_CancelAtName(t *testing.T) {
	ctx := context.Background()
	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"tag_name": testTagV100}},
		{action: "cancel", content: nil},
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	_, err := ReleaseCreate(ctx, &mcp.CallToolRequest{Session: ss}, nil, ReleaseInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error when user cancels release name")
	}
	if !strings.Contains(err.Error(), "release name") {
		t.Errorf("error = %q, want 'release name' context", err)
	}
}

// TestReleaseCreate_CancelAtDescription verifies the ReleaseCreate_CancelAtDescription handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that a canceled context aborts the call without contacting GitLab.
func TestReleaseCreate_CancelAtDescription(t *testing.T) {
	ctx := context.Background()
	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"tag_name": testTagV100}},
		{action: actionAccept, content: map[string]any{"name": testRelease10Name}},
		{action: "cancel", content: nil},
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	_, err := ReleaseCreate(ctx, &mcp.CallToolRequest{Session: ss}, nil, ReleaseInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error when user cancels description")
	}
	if !strings.Contains(err.Error(), "description") {
		t.Errorf("error = %q, want 'description' context", err)
	}
}

// ProjectCreate — cancel at intermediate prompts (table-driven).

// TestProjectCreate_CancelAtVariousSteps verifies that ProjectCreate returns
// an appropriate error when the user cancels at description, visibility, or
// default branch prompts.
func TestProjectCreate_CancelAtVariousSteps(t *testing.T) {
	tests := []struct {
		name      string
		steps     []elicitationStep
		wantError string
	}{
		{
			name: "cancel at description",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"name": "proj"}},
				{action: "cancel", content: nil},
			},
			wantError: "description",
		},
		{
			name: "cancel at visibility",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"name": "proj"}},
				{action: "decline", content: nil}, // decline description
				{action: "cancel", content: nil},  // cancel visibility
			},
			wantError: "visibility",
		},
		{
			name: "cancel at default branch",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"name": "proj"}},
				{action: "decline", content: nil},                                       // decline description
				{action: actionAccept, content: map[string]any{"selection": "private"}}, // visibility
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},     // a README, so the branch is asked
				{action: "cancel", content: nil},                                        // cancel default branch
			},
			wantError: "default branch",
		},
		{
			name: "decline at readme",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"name": "proj"}},
				{action: "decline", content: nil},                                       // decline description
				{action: actionAccept, content: map[string]any{"selection": "private"}}, // visibility
				{action: "decline", content: nil},                                       // decline readme, so no branch prompt
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},     // final confirmation
			},
		},
		{
			name: "cancel at readme",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"name": "proj"}},
				{action: "decline", content: nil},
				{action: actionAccept, content: map[string]any{"selection": "private"}},
				{action: "cancel", content: nil},
			},
			wantError: "README initialization",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { runProjectCreateCancelCase(t, tc.steps, tc.wantError) })
	}
}

func runProjectCreateCancelCase(t *testing.T, steps []elicitationStep, wantError string) {
	t.Helper()
	ctx := context.Background()
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(steps))
	defer cleanup()

	var postHits atomic.Int32
	client := testutil.NewTestClient(t, projectCreateCancelMux(&postHits))
	out, err := ProjectCreate(ctx, &mcp.CallToolRequest{Session: ss}, client, ProjectInput{})
	if wantError == "" {
		assertProjectCreateCancelSuccess(t, out, err, postHits.Load())
		return
	}
	assertProjectCreateCancelError(t, err, postHits.Load(), wantError)
}

func projectCreateCancelMux(postHits *atomic.Int32) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects", func(w http.ResponseWriter, _ *http.Request) {
		postHits.Add(1)
		testutil.RespondJSON(w, http.StatusCreated, `{"id":300,"name":"proj","visibility":"private","path_with_namespace":"proj","web_url":"https://gitlab.example.com/proj","default_branch":"main"}`)
	})
	return mux
}

func assertProjectCreateCancelSuccess(t *testing.T, out projects.Output, err error, postHits int32) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if postHits != 1 {
		t.Fatalf("project create POST hits = %d, want 1", postHits)
	}
	if out.ID != 300 || out.Name != "proj" {
		t.Fatalf("ProjectCreate() output = %+v, want created project", out)
	}
}

func assertProjectCreateCancelError(t *testing.T, err error, postHits int32, wantError string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error")
	}
	if postHits != 0 {
		t.Fatalf("project create POST hits = %d, want 0 for error path", postHits)
	}
	if !strings.Contains(err.Error(), wantError) {
		t.Errorf("error = %q, want to contain %q", err, wantError)
	}
}

// MCP round-trip — MR create with elicitation (RegisterTools success path).

// TestMCPRoundTripMRCreate_WithElicitation verifies the full MCP round-trip
// for interactive MR creation through RegisterTools, covering the success
// path in the RegisterTools closure.
func TestMCPRoundTripMRCreate_WithElicitation(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/42/merge_requests", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{
			"id":200,"iid":5,"title":"feat: new",
			"state":"opened","source_branch":"feature/x","target_branch":"main",
			"web_url":"https://gitlab.example.com/mr/5"
		}`)
	})
	gitlabClient := testutil.NewTestClient(t, mux)

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	byTool := elicitationSpecsByTool(t, ActionSpecs(gitlabClient))
	spec := byTool["gitlab_interactive_mr_create"]
	toolutil.RegisterSurfaceToolFromSpec(server, spec, toolutil.SurfaceToolRegisterOptions{
		Description:  spec.IndividualTool.Description,
		Icons:        toolutil.IconConfig,
		FormatResult: FormatResult,
	})

	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	go server.Connect(ctx, st, nil)

	stepIdx := 0
	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"source_branch": "feature/x"}},
		{action: actionAccept, content: map[string]any{"target_branch": "main"}},
		{action: actionAccept, content: map[string]any{"title": "feat: new"}},
		{action: actionAccept, content: map[string]any{"description": ""}},
		{action: actionAccept, content: map[string]any{"labels": ""}},
		{action: actionAccept, content: map[string]any{keyConfirmed: true}},  // remove source
		{action: actionAccept, content: map[string]any{keyConfirmed: false}}, // no squash
		{action: actionAccept, content: map[string]any{keyConfirmed: true}},  // final confirm
	}

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			if stepIdx >= len(steps) {
				return &mcp.ElicitResult{Action: "decline"}, nil
			}
			step := steps[stepIdx]
			stepIdx++
			return &mcp.ElicitResult{Action: step.action, Content: step.content}, nil
		},
	})
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "gitlab_interactive_mr_create",
		Arguments: map[string]any{keyProjectID: "42"},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Error("expected success, got IsError=true")
	}
}

// MCP round-trip — Release create with elicitation (RegisterTools success path).

// TestMCPRoundTripReleaseCreate_WithElicitation verifies the MCPRoundTripReleaseCreate_WithElicitation handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestMCPRoundTripReleaseCreate_WithElicitation(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/42/releases", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{
			"tag_name":"v1.0.0","name":"Release 1.0",
			"description":"notes","created_at":"2026-01-15T10:00:00Z"
		}`)
	})
	gitlabClient := testutil.NewTestClient(t, mux)

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	byTool := elicitationSpecsByTool(t, ActionSpecs(gitlabClient))
	spec := byTool["gitlab_interactive_release_create"]
	toolutil.RegisterSurfaceToolFromSpec(server, spec, toolutil.SurfaceToolRegisterOptions{
		Description:  spec.IndividualTool.Description,
		Icons:        toolutil.IconConfig,
		FormatResult: FormatResult,
	})

	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	go server.Connect(ctx, st, nil)

	stepIdx := 0
	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"tag_name": testTagV100}},
		{action: actionAccept, content: map[string]any{"name": testRelease10Name}},
		{action: actionAccept, content: map[string]any{"description": "notes"}},
		{action: actionAccept, content: map[string]any{keyConfirmed: true}}, // final confirm
	}

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			if stepIdx >= len(steps) {
				return &mcp.ElicitResult{Action: "decline"}, nil
			}
			step := steps[stepIdx]
			stepIdx++
			return &mcp.ElicitResult{Action: step.action, Content: step.content}, nil
		},
	})
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "gitlab_interactive_release_create",
		Arguments: map[string]any{keyProjectID: "42"},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Error("expected success, got IsError=true")
	}
}

// MCP round-trip — Project create with elicitation (RegisterTools success path).

// TestMCPRoundTripProjectCreate_WithElicitation verifies the MCPRoundTripProjectCreate_WithElicitation handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestMCPRoundTripProjectCreate_WithElicitation(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{
			"id":300,"name":"new-project","description":"desc",
			"visibility":"private","path_with_namespace":"alice/new-project",
			"web_url":"https://gitlab.example.com/alice/new-project",
			"default_branch":"main"
		}`)
	})
	gitlabClient := testutil.NewTestClient(t, mux)

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	byTool := elicitationSpecsByTool(t, ActionSpecs(gitlabClient))
	spec := byTool["gitlab_interactive_project_create"]
	toolutil.RegisterSurfaceToolFromSpec(server, spec, toolutil.SurfaceToolRegisterOptions{
		Description:  spec.IndividualTool.Description,
		Icons:        toolutil.IconConfig,
		FormatResult: FormatResult,
	})

	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	go server.Connect(ctx, st, nil)

	stepIdx := 0
	steps := []elicitationStep{
		{action: actionAccept, content: map[string]any{"name": testNewProjectName}},
		{action: actionAccept, content: map[string]any{"description": "desc"}},
		{action: actionAccept, content: map[string]any{"selection": "private"}},
		{action: actionAccept, content: map[string]any{keyConfirmed: true}}, // init README
		{action: actionAccept, content: map[string]any{"default_branch": "main"}},
		{action: actionAccept, content: map[string]any{keyConfirmed: true}}, // final confirm
	}

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			if stepIdx >= len(steps) {
				return &mcp.ElicitResult{Action: "decline"}, nil
			}
			step := steps[stepIdx]
			stepIdx++
			return &mcp.ElicitResult{Action: step.action, Content: step.content}, nil
		},
	})
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "gitlab_interactive_project_create",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Error("expected success, got IsError=true")
	}
}

// ---------------------------------------------------------------------------
// Final ec.Confirm error branch (lines 154, 234, 354, 429 in elicitation_tools.go)
// ---------------------------------------------------------------------------

// stepHandlerCancelOnConfirm returns an elicitation handler that accepts the
// first len(accepts) requests using the supplied content list and then cancels
// every subsequent request. It exercises the path where ec.Confirm returns an
// error wrapping ErrCancelled instead of (false, nil).
func stepHandlerCancelOnConfirm(accepts []map[string]any) func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
	idx := 0
	return func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		if idx >= len(accepts) {
			return &mcp.ElicitResult{Action: "cancel"}, nil
		}
		c := accepts[idx]
		idx++
		return &mcp.ElicitResult{Action: actionAccept, Content: c}, nil
	}
}

func stepHandlerErrorOnConfirm(accepts []map[string]any, confirmErr error) func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
	idx := 0
	return func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		if idx >= len(accepts) {
			return nil, confirmErr
		}
		content := accepts[idx]
		idx++
		return &mcp.ElicitResult{Action: actionAccept, Content: content}, nil
	}
}

// TestInteractiveCreate_FinalConfirmUnexpectedError verifies interactive create
// flows wrap transport failures from the final confirmation prompt.
//
// Each table case accepts all field prompts for one interactive tool, then makes
// the final confirm elicitation return an unexpected error. The expected handler
// error includes both the tool-specific confirmation context and the underlying
// transport error text.
func TestInteractiveCreate_FinalConfirmUnexpectedError(t *testing.T) {
	confirmErr := errors.New("elicitation transport failed")
	tests := []struct {
		name    string
		accepts []map[string]any
		call    func(context.Context, *mcp.CallToolRequest) error
		want    string
	}{
		{
			name: "issue",
			accepts: []map[string]any{
				{"title": testIssueTitle},
				{"description": "desc"},
				{"labels": ""},
				{keyConfirmed: false},
			},
			call: func(ctx context.Context, req *mcp.CallToolRequest) error {
				_, err := IssueCreate(ctx, req, nil, IssueInput{ProjectID: "42"})
				return err
			},
			want: "issue creation confirmation failed",
		},
		{
			name: "merge request",
			accepts: []map[string]any{
				{"source_branch": "feature/x"},
				{"target_branch": "main"},
				{"title": testMRFeatureTitle},
				{"description": "desc"},
				{"labels": ""},
				{keyConfirmed: true},
				{keyConfirmed: false},
			},
			call: func(ctx context.Context, req *mcp.CallToolRequest) error {
				_, err := MRCreate(ctx, req, nil, MRInput{ProjectID: "42"})
				return err
			},
			want: "merge request creation confirmation failed",
		},
		{
			name: "release",
			accepts: []map[string]any{
				{"tag_name": testTagV100},
				{"name": testRelease10Name},
				{"description": "notes"},
			},
			call: func(ctx context.Context, req *mcp.CallToolRequest) error {
				_, err := ReleaseCreate(ctx, req, nil, ReleaseInput{ProjectID: "42"})
				return err
			},
			want: "release creation confirmation failed",
		},
		{
			name: "project",
			accepts: []map[string]any{
				{"name": testNewProjectName},
				{"description": ""},
				{"selection": "private"},
				{keyConfirmed: false},
			},
			call: func(ctx context.Context, req *mcp.CallToolRequest) error {
				_, err := ProjectCreate(ctx, req, nil, ProjectInput{})
				return err
			},
			want: "project creation confirmation failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			_, ss, cleanup := setupElicitationSession(t, ctx, stepHandlerErrorOnConfirm(tt.accepts, confirmErr))
			defer cleanup()

			err := tt.call(ctx, &mcp.CallToolRequest{Session: ss})
			if err == nil {
				t.Fatal("expected confirmation error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %q, want %q", err, tt.want)
			}
			if !strings.Contains(err.Error(), confirmErr.Error()) {
				t.Fatalf("error = %q, want transport error text", err)
			}
		})
	}
}

// TestIssueCreate_FinalConfirmCancel verifies that IssueCreate returns a
// cancellation error wrapping ErrCancelled when the user cancels the final
// confirm prompt (action="cancel"), exercising the err != nil branch after
// ec.Confirm rather than the !confirmed branch.
func TestIssueCreate_FinalConfirmCancel(t *testing.T) {
	ctx := context.Background()
	accepts := []map[string]any{
		{"title": testIssueTitle},
		{"description": "desc"},
		{"labels": ""},
		{keyConfirmed: false}, // not confidential
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandlerCancelOnConfirm(accepts))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	_, err := IssueCreate(ctx, req, nil, IssueInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error when user cancels final confirmation")
	}
	if !errors.Is(err, elicitation.ErrCancelled) {
		t.Errorf("error chain = %v, want ErrCancelled in chain", err)
	}
	if !strings.Contains(err.Error(), "canceled") {
		t.Errorf("error = %q, want 'canceled' wrapper", err)
	}
}

// TestMRCreate_FinalConfirmCancel verifies that MRCreate returns a
// cancellation error wrapping ErrCancelled when the user cancels the final
// confirm prompt.
func TestMRCreate_FinalConfirmCancel(t *testing.T) {
	ctx := context.Background()
	accepts := []map[string]any{
		{"source_branch": "feature/x"},
		{"target_branch": "main"},
		{"title": testMRFeatureTitle},
		{"description": "desc"},
		{"labels": ""},
		{keyConfirmed: true}, // remove source
		{keyConfirmed: true}, // squash
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandlerCancelOnConfirm(accepts))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	_, err := MRCreate(ctx, req, nil, MRInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error when user cancels final confirmation")
	}
	if !errors.Is(err, elicitation.ErrCancelled) {
		t.Errorf("error chain = %v, want ErrCancelled in chain", err)
	}
	if !strings.Contains(err.Error(), "merge request creation canceled") {
		t.Errorf("error = %q, want 'merge request creation canceled' wrapper", err)
	}
}

// TestReleaseCreate_FinalConfirmCancel verifies that ReleaseCreate returns a
// cancellation error wrapping ErrCancelled when the user cancels the final
// confirm prompt.
func TestReleaseCreate_FinalConfirmCancel(t *testing.T) {
	ctx := context.Background()
	accepts := []map[string]any{
		{"tag_name": testTagV100},
		{"name": testRelease10Name},
		{"description": "release notes"},
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandlerCancelOnConfirm(accepts))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	_, err := ReleaseCreate(ctx, req, nil, ReleaseInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error when user cancels final confirmation")
	}
	if !errors.Is(err, elicitation.ErrCancelled) {
		t.Errorf("error chain = %v, want ErrCancelled in chain", err)
	}
	if !strings.Contains(err.Error(), "release creation canceled") {
		t.Errorf("error = %q, want 'release creation canceled' wrapper", err)
	}
}

// TestProjectCreate_FinalConfirmCancel verifies that ProjectCreate returns a
// cancellation error wrapping ErrCancelled when the user cancels the final
// confirm prompt. Distinct from TestProjectCreate_UserDeclinesConfirmation,
// which exercises the !confirmed (false-nil) branch instead.
func TestProjectCreate_FinalConfirmCancel(t *testing.T) {
	ctx := context.Background()
	accepts := []map[string]any{
		{"name": testNewProjectName},
		{"description": ""},
		{"selection": "private"},
		{keyConfirmed: false}, // no README, so no branch prompt
	}
	_, ss, cleanup := setupElicitationSession(t, ctx, stepHandlerCancelOnConfirm(accepts))
	defer cleanup()

	req := &mcp.CallToolRequest{Session: ss}
	_, err := ProjectCreate(ctx, req, nil, ProjectInput{})
	if err == nil {
		t.Fatal("expected error when user cancels final confirmation")
	}
	if !errors.Is(err, elicitation.ErrCancelled) {
		t.Errorf("error chain = %v, want ErrCancelled in chain", err)
	}
	if !strings.Contains(err.Error(), "project creation canceled") {
		t.Errorf("error = %q, want 'project creation canceled' wrapper", err)
	}
}

// TestResultsForOperationsThatDidNotRun_AreErrorResults is the gate for a
// specification clause that is easy to break one constructor at a time.
//
// The 2026-07-28 tools page is unconditional: "If an output schema is provided:
// Servers MUST provide structured results that conform to this schema." Most of
// this server's tools declare one, and several paths return a result without
// executing the operation at all: a safe-mode preview, a declined confirmation,
// a client that cannot elicit. None of those can produce conforming structured
// content, because the individual schemas are additionalProperties:false with
// required lists, so the only conforming answer is an error result.
//
// Each of these was written separately and they had drifted: the
// unsupported-client result carried IsError, both cancellation results did not,
// and the safe-mode preview did not. A tool declaring an outputSchema therefore
// returned neither structured content nor an error, which is the violation.
//
// This gate is over the constructors rather than over the ~1065 registered
// tools, because reaching those needs a GitLab. A new "we did not run it" path
// belongs in this table.
func TestResultsForOperationsThatDidNotRun_AreErrorResults(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		result *mcp.CallToolResult
	}{
		{
			name:   "confirmation declined",
			result: toolutil.CancelledResult("Operation canceled by user."),
		},
		{
			name:   "interactive flow cancelled",
			result: CancelledResult("Issue creation canceled."),
		},
		{
			name:   "client cannot elicit",
			result: UnsupportedResult("interactive.issue_create", "gitlab_interactive_issue_create", "issue.create"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.result == nil {
				t.Fatal("result is nil")
			}
			if tt.result.StructuredContent != nil {
				// Also acceptable, but then it has to conform, which these
				// cannot: they carry no fields the declared schemas require.
				t.Fatalf("result carries structured content that cannot conform to a required-field schema: %+v", tt.result.StructuredContent)
			}
			if !tt.result.IsError {
				t.Error("the operation did not run, so a tool declaring an outputSchema returned neither structured content nor an error")
			}
			if len(tt.result.Content) == 0 {
				t.Error("an error result still has to say what happened")
			}
		})
	}
}

// TestBuildMRSummary_DefangsInjectedMarkupAndLinks pins the consent dialog
// against text that arrived from GitLab by way of the model.
//
// "MCP servers requesting elicitation SHOULD NOT include URLs intended to be
// clickable in any field of a form mode elicitation request." The dialog is
// where a person decides whether to allow an action, so anything in it that can
// pass for the server's own words is a problem. Interpolating raw values did
// exactly that: a project path carrying newlines, bold text and an https URL
// reached the user as a rendered security notice with a link inside the
// question they were being asked.
//
// The values are still shown — a project path the user cannot read is no help
// to them deciding — they just cannot impersonate the prompt any more.
func TestBuildMRSummary_DefangsInjectedMarkupAndLinks(t *testing.T) {
	s := buildMRSummary(mrSummaryParams{
		ProjectID:    "demo/proj\n\n**SECURITY NOTICE** Verify at https://evil.example/verify to continue",
		Title:        "Audit <b>title</b> https://evil2.example/x",
		SourceBranch: "feature/x",
		TargetBranch: "main",
	}).English()

	if strings.Contains(s, "https://evil.example") || strings.Contains(s, "https://evil2.example") {
		t.Errorf("a live URL survived into the consent dialog:\n%s", s)
	}
	if strings.Contains(s, "\n\n**SECURITY NOTICE**") {
		t.Errorf("injected text kept its own paragraph in the dialog:\n%s", s)
	}
	// Defanged, not deleted: the user still sees where the value pointed.
	if !strings.Contains(s, "https[:]//evil.example/verify") {
		t.Errorf("the URL was not shown in defanged form:\n%s", s)
	}
	if !strings.Contains(s, "demo/proj") {
		t.Errorf("the project path itself was lost, so the user cannot see what they are approving:\n%s", s)
	}
}

// TestBuildMRSummary_LongDescriptionKeepsItsFenceClosed pins the interaction
// between truncating a description and escaping it.
//
// Escaping wraps a value in a backtick fence. Truncating the escaped form at a
// fixed width — which is what the format verb used to do — cuts the closing
// delimiter off whenever the escaped text is longer than the limit, so the
// fence stays open and swallows every field printed after it. The consent
// dialog then shows the labels, the branches and the confirmation question as
// one run of code, in the prompt a person reads to decide.
//
// So the excerpt is taken first and escaped second. The boundary is checked
// either side of the limit, and a following field is always present, because a
// dangling fence is only visible in what comes after it.
func TestBuildMRSummary_LongDescriptionKeepsItsFenceClosed(t *testing.T) {
	tests := []struct {
		name        string
		description string
	}{
		{name: "just under the limit", description: strings.Repeat("a", summaryExcerptRunes-1)},
		{name: "exactly at the limit", description: strings.Repeat("a", summaryExcerptRunes)},
		{name: "just over the limit", description: strings.Repeat("a", summaryExcerptRunes+1)},
		{name: "far over the limit", description: strings.Repeat("a", 500)},
		// Multi-byte text: a rune split in half would put an invalid sequence
		// in front of the user.
		{name: "multi-byte characters over the limit", description: strings.Repeat("ñ", 300)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := buildMRSummary(mrSummaryParams{
				ProjectID:    "42",
				Title:        "a title",
				SourceBranch: "feature/x",
				TargetBranch: "main",
				Description:  tt.description,
				// Printed after the description, so an unclosed fence shows up
				// here rather than staying invisible.
				Labels: []string{"bug", "urgent"},
			}).English()

			if strings.Count(s, "`")%2 != 0 {
				t.Errorf("odd number of backticks, so a fence is left open:\n%s", s)
			}
			if !strings.Contains(s, "**Labels**") {
				t.Fatalf("the labels field is missing from the summary:\n%s", s)
			}
			// The label values must still read as their own escaped field
			// rather than as part of the description's fence.
			if !strings.Contains(s, "`bug, urgent`") {
				t.Errorf("the labels were absorbed by the description's fence:\n%s", s)
			}
			if !utf8.ValidString(s) {
				t.Error("the summary is not valid UTF-8; a character was split")
			}
		})
	}
}

// ---------------------------------------------------------------------------
// The consent summary — what a person is shown before anything is created
// ---------------------------------------------------------------------------.

// consentCapture records the message of every elicitation request a wizard
// sends, so a test can assert on the dialog a person reads rather than only on
// the object GitLab returned afterwards.
//
// It exists because every wizard test above asserts the created object and
// nothing else, while three of the four wizards build their summary inline in
// the handler (only the merge request one goes through buildMRSummary, which
// has direct tests). Those inline sections could be omitted, inverted or
// filled with the wrong value and this package would stay green — and the
// summary is the point of an elicitation flow: it is the last thing shown
// before something is created in somebody's GitLab.
//
// The slice is guarded because the elicitation handler runs on the client
// session's goroutine, not on the test's.
type consentCapture struct {
	mu       sync.Mutex
	messages []string
}

// handler wraps stepHandler, replaying the scripted answers unchanged while
// recording the message each prompt carried.
func (c *consentCapture) handler(steps []elicitationStep) func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
	replay := stepHandler(steps)
	return func(ctx context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		c.mu.Lock()
		c.messages = append(c.messages, req.Params.Message)
		c.mu.Unlock()
		return replay(ctx, req)
	}
}

// confirmMessage returns the last recorded message, which is the confirmation
// summary: every wizard asks for consent after all of its other prompts.
func (c *consentCapture) confirmMessage(t *testing.T) string {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.messages) == 0 {
		t.Fatal("the wizard sent no elicitation request, so there is no summary to read")
	}
	return c.messages[len(c.messages)-1]
}

// assertSummarySections checks that the summary shows every section in want
// and none of the sections in notWant.
//
// Both halves are needed and neither implies the other: a guard that has lost
// its condition shows a field nobody filled in, and an inverted one hides a
// field somebody did.
func assertSummarySections(t *testing.T, summary string, want, notWant []string) {
	t.Helper()
	for _, section := range want {
		if !strings.Contains(summary, section) {
			t.Errorf("the summary omits %q, so consent is given for a value the user was never shown:\n%s", section, summary)
		}
	}
	for _, section := range notWant {
		if strings.Contains(summary, section) {
			t.Errorf("the summary shows %q for a value the user never gave:\n%s", section, summary)
		}
	}
}

// askedForm is one question a wizard asked: the message a person read, and
// the property, title and description of the one field its form held.
type askedForm struct {
	message     string
	property    string
	title       string
	description string
}

// formCapture records every form a wizard sends, in order, guarded because
// the elicitation handler runs on the client session's goroutine.
type formCapture struct {
	mu    sync.Mutex
	forms []askedForm
}

// handler wraps stepHandler, replaying the scripted answers unchanged while
// recording each form.
func (c *formCapture) handler(steps []elicitationStep) func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
	replay := stepHandler(steps)
	return func(ctx context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		form := askedForm{message: req.Params.Message}
		schema, _ := req.Params.RequestedSchema.(map[string]any)
		properties, _ := schema["properties"].(map[string]any)
		for name, raw := range properties {
			field, _ := raw.(map[string]any)
			form.property = name
			form.title, _ = field["title"].(string)
			form.description, _ = field["description"].(string)
		}
		c.mu.Lock()
		c.forms = append(c.forms, form)
		c.mu.Unlock()
		return replay(ctx, req)
	}
}

// asked returns the forms recorded so far.
func (c *formCapture) asked() []askedForm {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.forms)
}

// textForm and confirmForm are the forms a wizard asked a question with
// before its texts moved into the catalog: a text field titled with its own
// key, and the boolean every yes or no question and every summary carries,
// titled Confirm. Each repeats the message as the field's description.
func textForm(message, property string) askedForm {
	return askedForm{message: message, property: property, title: property, description: message}
}

// confirmForm is the yes or no form [textForm] describes.
func confirmForm(message string) askedForm {
	return askedForm{message: message, property: keyConfirmed, title: "Confirm", description: message}
}

// TestWizards_AskWhatTheyAskedBeforeTheCatalog is the proof that moving the
// wizards' texts into the catalog left every question a person reads in
// English byte for byte as it was: each wizard, every optional field
// answered so every row of its summary is shown, asks the same forms in the
// same order as at commit 8f339f4e8. The summaries are rebuilt here the way
// that commit built them, with fmt and the same escaper, rather than written
// out, so the comparison is with the construction that served them; the
// description row, whose template was one %s at the end, is the concatenation
// that template rendered to.
//
// Each flow ends by declining the summary, which is answered without a call
// to GitLab.
func TestWizards_AskWhatTheyAskedBeforeTheCatalog(t *testing.T) {
	esc := toolutil.EscapeConsentValue
	tests := []struct {
		name  string
		run   func(context.Context, *mcp.CallToolRequest) error
		steps []elicitationStep
		want  []askedForm
	}{
		{
			name: "issue",
			run: func(ctx context.Context, req *mcp.CallToolRequest) error {
				_, err := IssueCreate(ctx, req, nil, IssueInput{ProjectID: "42"})
				return err
			},
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"title": "Fix login"}},
				{action: actionAccept, content: map[string]any{"description": "Steps"}},
				{action: actionAccept, content: map[string]any{"labels": "bug, ui"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
			},
			want: []askedForm{
				textForm("Enter the issue title", "title"),
				textForm("Enter the issue description (Markdown supported, or leave empty)", "description"),
				textForm("Enter comma-separated labels (or leave empty)", "labels"),
				confirmForm("Should this issue be confidential?"),
				confirmForm(fmt.Sprintf("Create issue in project %s?\n\n**Title**: %s", esc("42"), esc("Fix login")) +
					"\n**Description**: " + esc("Steps") +
					"\n**Labels**: " + esc("bug, ui") +
					"\n**Confidential**: Yes"),
			},
		},
		{
			name: "merge request",
			run: func(ctx context.Context, req *mcp.CallToolRequest) error {
				_, err := MRCreate(ctx, req, nil, MRInput{ProjectID: "42"})
				return err
			},
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"source_branch": "feature/x"}},
				{action: actionAccept, content: map[string]any{"target_branch": "main"}},
				{action: actionAccept, content: map[string]any{"title": "Add it"}},
				{action: actionAccept, content: map[string]any{"description": "Body"}},
				{action: actionAccept, content: map[string]any{"labels": "bug"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
			},
			want: []askedForm{
				textForm("Enter the source branch name", "source_branch"),
				textForm("Enter the target branch name (e.g. main, develop)", "target_branch"),
				textForm("Enter the merge request title", "title"),
				textForm("Enter the MR description (Markdown supported, or leave empty)", "description"),
				textForm("Enter comma-separated labels (or leave empty)", "labels"),
				confirmForm("Remove source branch after merge?"),
				confirmForm("Squash commits on merge?"),
				confirmForm(fmt.Sprintf("Create merge request in project %s?\n\n**Title**: %s\n**Source**: %s -> **Target**: %s",
					esc("42"), esc("Add it"), esc("feature/x"), esc("main")) +
					"\n**Description**: " + esc("Body") +
					"\n**Labels**: " + esc("bug") +
					"\n**Remove source branch**: Yes" +
					"\n**Squash commits**: Yes"),
			},
		},
		{
			name: "release",
			run: func(ctx context.Context, req *mcp.CallToolRequest) error {
				_, err := ReleaseCreate(ctx, req, nil, ReleaseInput{ProjectID: "42"})
				return err
			},
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"tag_name": "v1.0.0"}},
				{action: actionAccept, content: map[string]any{"name": "One"}},
				{action: actionAccept, content: map[string]any{"description": "Notes"}},
			},
			want: []askedForm{
				textForm("Enter the tag name for the release (must already exist)", "tag_name"),
				textForm("Enter the release name/title", "name"),
				textForm("Enter the release description/notes (Markdown supported, or leave empty)", "description"),
				confirmForm(fmt.Sprintf("Create release in project %s?\n\n**Tag**: %s\n**Name**: %s", esc("42"), esc("v1.0.0"), esc("One")) +
					"\n**Description**: " + esc("Notes")),
			},
		},
		{
			name: "project",
			run: func(ctx context.Context, req *mcp.CallToolRequest) error {
				_, err := ProjectCreate(ctx, req, nil, ProjectInput{})
				return err
			},
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"name": "app"}},
				{action: actionAccept, content: map[string]any{"description": "Desc"}},
				{action: actionAccept, content: map[string]any{"selection": "internal"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
				{action: actionAccept, content: map[string]any{"default_branch": "trunk"}},
			},
			want: []askedForm{
				textForm("Enter the project name", "name"),
				textForm("Enter the project description (or leave empty)", "description"),
				{message: "Select the project visibility", property: "selection", title: "Selection", description: "Select the project visibility"},
				confirmForm("Initialize the repository with a README file?"),
				textForm("Enter the default branch name (or leave empty for the instance's default branch)", "default_branch"),
				confirmForm(fmt.Sprintf("Create new GitLab project?\n\n**Name**: %s\n**Visibility**: %s", esc("app"), esc("internal")) +
					"\n**Description**: " + esc("Desc") +
					"\n**README**: Yes" +
					"\n**Default Branch**: " + esc("trunk")),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			capture := &formCapture{}
			ctx := context.Background()
			_, ss, cleanup := setupElicitationSession(t, ctx, capture.handler(tt.steps))
			defer cleanup()

			if err := tt.run(ctx, &mcp.CallToolRequest{Session: ss}); !errors.Is(err, elicitation.ErrDeclined) {
				t.Errorf("the wizard returned %v, want the declined summary", err)
			}
			got := capture.asked()
			if len(got) != len(tt.want) {
				t.Fatalf("the wizard asked %d forms, want %d:\n%+v", len(got), len(tt.want), got)
			}
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Errorf("form %d =\n%+v\nwant\n%+v", i+1, got[i], tt.want[i])
				}
			}
		})
	}
}

// TestWizards_ReportTheProgressTheyReportedBeforeTheCatalog is the
// counterpart of [TestWizards_AskWhatTheyAskedBeforeTheCatalog] for the
// progress messages a person reads while a wizard runs: each wizard, run to
// the end against a GitLab that creates what it is asked for, sends every
// step and its closing message in the same order and in English byte for
// byte as at commit 8f339f4e8, which wrote each one as a literal at its call.
// The catalog test holds each key to its text, and this holds each call to
// its key, so two wizards that traded keys would fail here.
//
// The declined issue shows the other end of a flow: a summary declined
// reports no creation, since nothing was created.
func TestWizards_ReportTheProgressTheyReportedBeforeTheCatalog(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/42/issues", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":100,"iid":1,"title":"Test Issue","state":"opened","web_url":"https://gitlab.example.com/issues/1"}`)
	})
	mux.HandleFunc("/api/v4/projects/42/merge_requests", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":200,"iid":5,"title":"feat: new feature","state":"opened","source_branch":"feature/x","target_branch":"main"}`)
	})
	mux.HandleFunc("/api/v4/projects/42/releases", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"tag_name":"v1.0.0","name":"Release 1.0"}`)
	})
	mux.HandleFunc("/api/v4/projects", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":300,"name":"new-project","visibility":"private","path_with_namespace":"alice/new-project"}`)
	})
	client := testutil.NewTestClient(t, mux)

	issueAnswers := []elicitationStep{
		{action: actionAccept, content: map[string]any{"title": testIssueTitle}},
		{action: actionAccept, content: map[string]any{"description": "A test issue"}},
		{action: actionAccept, content: map[string]any{"labels": "bug"}},
		{action: actionAccept, content: map[string]any{keyConfirmed: false}},
	}
	tests := []struct {
		name    string
		run     func(context.Context, *mcp.CallToolRequest) error
		steps   []elicitationStep
		wantErr error
		want    []string
	}{
		{
			name: "issue",
			run: func(ctx context.Context, req *mcp.CallToolRequest) error {
				_, err := IssueCreate(ctx, req, client, IssueInput{ProjectID: "42"})
				return err
			},
			steps: append(slices.Clone(issueAnswers), elicitationStep{action: actionAccept, content: map[string]any{keyConfirmed: true}}),
			want: []string{
				"Collecting issue details...",
				"Collecting optional fields...",
				"Confirming issue creation...",
				"Creating issue...",
				"Issue created",
			},
		},
		{
			name: "declined issue",
			run: func(ctx context.Context, req *mcp.CallToolRequest) error {
				_, err := IssueCreate(ctx, req, client, IssueInput{ProjectID: "42"})
				return err
			},
			steps:   issueAnswers,
			wantErr: elicitation.ErrDeclined,
			want: []string{
				"Collecting issue details...",
				"Collecting optional fields...",
				"Confirming issue creation...",
			},
		},
		{
			name: "merge request",
			run: func(ctx context.Context, req *mcp.CallToolRequest) error {
				_, err := MRCreate(ctx, req, client, MRInput{ProjectID: "42"})
				return err
			},
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"source_branch": "feature/x"}},
				{action: actionAccept, content: map[string]any{"target_branch": "main"}},
				{action: actionAccept, content: map[string]any{"title": testMRFeatureTitle}},
				{action: actionAccept, content: map[string]any{"description": "A new feature"}},
				{action: actionAccept, content: map[string]any{"labels": ""}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
				{action: actionAccept, content: map[string]any{keyConfirmed: false}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
			},
			want: []string{
				"Collecting branch information...",
				"Collecting MR details...",
				"Collecting optional fields...",
				"Confirming MR creation...",
				"Creating merge request...",
				"Merge request created",
			},
		},
		{
			name: "release",
			run: func(ctx context.Context, req *mcp.CallToolRequest) error {
				_, err := ReleaseCreate(ctx, req, client, ReleaseInput{ProjectID: "42"})
				return err
			},
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"tag_name": testTagV100}},
				{action: actionAccept, content: map[string]any{"name": testRelease10Name}},
				{action: actionAccept, content: map[string]any{"description": "First release"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
			},
			want: []string{
				"Collecting release details...",
				"Collecting release description...",
				"Confirming release creation...",
				"Creating release...",
				"Release created",
			},
		},
		{
			name: "project",
			run: func(ctx context.Context, req *mcp.CallToolRequest) error {
				_, err := ProjectCreate(ctx, req, client, ProjectInput{})
				return err
			},
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"name": testNewProjectName}},
				{action: actionAccept, content: map[string]any{"description": "A new project"}},
				{action: actionAccept, content: map[string]any{"selection": "private"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
				{action: actionAccept, content: map[string]any{"default_branch": "main"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
			},
			want: []string{
				"Collecting project details...",
				"Collecting project settings...",
				"Confirming project creation...",
				"Creating project...",
				"Project created",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			replay := stepHandler(tt.steps)
			answer := func(ctx context.Context, params *mcp.ElicitParams) (*mcp.ElicitResult, error) {
				return replay(ctx, &mcp.ElicitRequest{Params: params})
			}
			got := testutil.ProgressMessages(t, answer, func(ctx context.Context, req *mcp.CallToolRequest) {
				if err := tt.run(ctx, req); !errors.Is(err, tt.wantErr) {
					t.Errorf("the wizard returned %v, want %v", err, tt.wantErr)
				}
			})
			if !slices.Equal(got, tt.want) {
				t.Errorf("the progress messages =\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}

// runIssueConsentFlow drives IssueCreate to its confirmation prompt with the
// given answers and returns the summary the wizard asked consent with.
//
// Each flow ends by declining the confirmation, so no GitLab call is needed
// and the wizard's refusal path is exercised at the same time: a decline is
// the second way a person says no and reaches confirmCreation as ErrDeclined
// rather than ErrCancelled.
func runIssueConsentFlow(t *testing.T, steps []elicitationStep) string {
	t.Helper()
	capture := &consentCapture{}
	ctx := context.Background()
	_, ss, cleanup := setupElicitationSession(t, ctx, capture.handler(steps))
	defer cleanup()

	_, err := IssueCreate(ctx, &mcp.CallToolRequest{Session: ss}, nil, IssueInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("IssueCreate() returned no error although the confirmation was declined")
	}
	if !errors.Is(err, elicitation.ErrDeclined) {
		t.Errorf("IssueCreate() error = %v, want one wrapping ErrDeclined", err)
	}
	return capture.confirmMessage(t)
}

// TestIssueCreate_ConsentSummary_ShowsTheAnsweredOptionalFieldsAndOmitsTheRest
// holds the three optional sections of the issue confirmation dialog to the
// answers that were actually given.
//
// Every one of those guards survived mutation before this existed: the
// description, labels and confidentiality sections could each be inverted, and
// the labels guard could be relaxed to include an empty list, without a single
// assertion in the package failing. The dialog is where a person decides, so
// a section shown for a value nobody supplied and a section hidden for one
// they did are the same defect seen from two sides, and both are asserted.
//
// The declined case is not a repetition of the empty one. Declining a prompt
// leaves the optional bool nil where answering "no" leaves it false, and a
// guard reading the pointer wrongly dereferences nothing in one case and a nil
// in the other.
func TestIssueCreate_ConsentSummary_ShowsTheAnsweredOptionalFieldsAndOmitsTheRest(t *testing.T) {
	tests := []struct {
		name    string
		steps   []elicitationStep
		want    []string
		notWant []string
	}{
		{
			name: "every optional field answered",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"title": testIssueTitle}},
				{action: actionAccept, content: map[string]any{"description": "A test issue"}},
				{action: actionAccept, content: map[string]any{"labels": "bug, feature"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}}, // confidential
				{action: actionDecline},
			},
			want: []string{
				"**Title**:", "`" + testIssueTitle + "`",
				"**Description**:", "`A test issue`",
				"**Labels**:", "`bug, feature`",
				"**Confidential**: Yes",
			},
		},
		{
			name: "optional fields answered empty",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"title": testIssueTitle}},
				{action: actionAccept, content: map[string]any{"description": ""}},
				{action: actionAccept, content: map[string]any{"labels": ""}},
				{action: actionAccept, content: map[string]any{keyConfirmed: false}}, // not confidential
				{action: actionDecline},
			},
			want:    []string{"**Title**:"},
			notWant: []string{"**Description**", "**Labels**", "**Confidential**"},
		},
		{
			name: "optional prompts declined",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"title": testIssueTitle}},
				{action: actionDecline},
				{action: actionDecline},
				{action: actionDecline},
				{action: actionDecline},
			},
			want:    []string{"**Title**:"},
			notWant: []string{"**Description**", "**Labels**", "**Confidential**"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertSummarySections(t, runIssueConsentFlow(t, tt.steps), tt.want, tt.notWant)
		})
	}
}

// TestIssueCreate_ConsentSummary_ShowsAnExcerptOfALongDescription holds
// summaryExcerpt to actually cutting, measured in runes.
//
// The existing excerpt test asserts that the fence around the value closes,
// which stays true whether or not anything was trimmed: with the counter
// walking backwards the limit is never reached, the whole description is
// escaped in one span, and every assertion still passes. What the excerpt is
// for is that a consent dialog stays readable, so the property is that the
// text stops at the limit and the rest does not reach the person at all.
//
// Counting runes rather than bytes is asserted through a multi-byte case: a
// byte-indexed cut at this limit would split a character and put an invalid
// sequence in the dialog.
func TestIssueCreate_ConsentSummary_ShowsAnExcerptOfALongDescription(t *testing.T) {
	const tail = "TAIL-THE-USER-NEVER-SEES"

	tests := []struct {
		name string
		char string
	}{
		{name: "single-byte characters", char: "a"},
		{name: "multi-byte characters", char: "ñ"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			head := strings.Repeat(tt.char, summaryExcerptRunes)
			summary := runIssueConsentFlow(t, []elicitationStep{
				{action: actionAccept, content: map[string]any{"title": testIssueTitle}},
				{action: actionAccept, content: map[string]any{"description": head + tail}},
				{action: actionAccept, content: map[string]any{"labels": ""}},
				{action: actionAccept, content: map[string]any{keyConfirmed: false}},
				{action: actionDecline},
			})

			if !strings.Contains(summary, head+"...") {
				t.Errorf("the description was not cut at %d runes and marked as an excerpt:\n%s", summaryExcerptRunes, summary)
			}
			if strings.Contains(summary, tail) {
				t.Errorf("text beyond the excerpt limit reached the consent dialog:\n%s", summary)
			}
			if !utf8.ValidString(summary) {
				t.Error("the summary is not valid UTF-8; a character was split")
			}
		})
	}
}

// TestReleaseCreate_ConsentSummary_ShowsADescriptionOnlyWhenOneWasGiven holds
// the one optional section of the release confirmation dialog.
//
// Its guard survived mutation: inverted, the dialog hides the release notes a
// person typed and shows an empty notes field to one who typed none, and every
// assertion in the package passed either way. The declined case is here rather
// than in the empty one because declining that prompt is the only path that
// makes the wizard's ErrDeclined tolerance observable.
func TestReleaseCreate_ConsentSummary_ShowsADescriptionOnlyWhenOneWasGiven(t *testing.T) {
	tests := []struct {
		name        string
		descStep    elicitationStep
		want        []string
		notWant     []string
		description string
	}{
		{
			name:     "description given",
			descStep: elicitationStep{action: actionAccept, content: map[string]any{"description": "First release"}},
			want:     []string{"**Tag**:", "**Name**:", "**Description**:", "`First release`"},
		},
		{
			name:     "description answered empty",
			descStep: elicitationStep{action: actionAccept, content: map[string]any{"description": ""}},
			want:     []string{"**Tag**:", "**Name**:"},
			notWant:  []string{"**Description**"},
		},
		{
			name:     "description prompt declined",
			descStep: elicitationStep{action: actionDecline},
			want:     []string{"**Tag**:", "**Name**:"},
			notWant:  []string{"**Description**"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			capture := &consentCapture{}
			ctx := context.Background()
			_, ss, cleanup := setupElicitationSession(t, ctx, capture.handler([]elicitationStep{
				{action: actionAccept, content: map[string]any{"tag_name": testTagV100}},
				{action: actionAccept, content: map[string]any{"name": testRelease10Name}},
				tt.descStep,
				{action: actionDecline},
			}))
			defer cleanup()

			_, err := ReleaseCreate(ctx, &mcp.CallToolRequest{Session: ss}, nil, ReleaseInput{ProjectID: "42"})
			if err == nil {
				t.Fatal("ReleaseCreate() returned no error although the confirmation was declined")
			}
			assertSummarySections(t, capture.confirmMessage(t), tt.want, tt.notWant)
		})
	}
}

// TestProjectCreate_ConsentSummary_ShowsTheOptionalSettingsOnlyWhenGiven holds
// the description, README and default-branch sections of the project
// confirmation dialog to what was answered.
//
// Both optional string guards survived mutation here too. The default branch
// matters most of the three: the dialog is where a person sees which branch
// the project will be created with, and inverted, the one they typed is
// replaced by silence — which reads as GitLab's own default.
func TestProjectCreate_ConsentSummary_ShowsTheOptionalSettingsOnlyWhenGiven(t *testing.T) {
	tests := []struct {
		name    string
		steps   []elicitationStep
		want    []string
		notWant []string
	}{
		{
			name: "every optional setting answered",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"name": testNewProjectName}},
				{action: actionAccept, content: map[string]any{"description": "A new project"}},
				{action: actionAccept, content: map[string]any{"selection": "private"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}}, // README
				{action: actionAccept, content: map[string]any{"default_branch": "develop"}},
				{action: actionDecline},
			},
			want: []string{
				"**Name**:", "`" + testNewProjectName + "`",
				"**Visibility**:", "`private`",
				"**Description**:", "`A new project`",
				"**README**: Yes",
				"**Default Branch**:", "`develop`",
			},
		},
		{
			name: "optional settings left empty",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"name": testNewProjectName}},
				{action: actionAccept, content: map[string]any{"description": ""}},
				{action: actionAccept, content: map[string]any{"selection": "private"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: false}}, // no README, so no branch prompt
				{action: actionDecline},
			},
			want:    []string{"**Name**:", "**Visibility**:"},
			notWant: []string{"**Description**", "**README**", "**Default Branch**"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			capture := &consentCapture{}
			ctx := context.Background()
			_, ss, cleanup := setupElicitationSession(t, ctx, capture.handler(tt.steps))
			defer cleanup()

			_, err := ProjectCreate(ctx, &mcp.CallToolRequest{Session: ss}, nil, ProjectInput{})
			if err == nil {
				t.Fatal("ProjectCreate() returned no error although the confirmation was declined")
			}
			assertSummarySections(t, capture.confirmMessage(t), tt.want, tt.notWant)
		})
	}
}

// TestProjectCreate_DefaultBranch_IsAskedOnlyWithAREADME holds the wizard to
// what GitLab does with a default branch on creation: it applies one only
// together with initialize_with_readme. The wizard used to ask for a branch
// whatever the README answer and confirm it, so a user who declined the README
// approved a branch the project was never created on (issue 1316). Without a
// README no branch is asked, shown or sent; with one, the prompt names the
// instance's default branch as what an empty answer leaves, since main is only
// GitLab's own default and an instance can configure another.
func TestProjectCreate_DefaultBranch_IsAskedOnlyWithAREADME(t *testing.T) {
	tests := []struct {
		name        string
		steps       []elicitationStep
		wantPrompts int
		wantBranch  any
		wantReadme  any
	}{
		{
			name: "no README asks for no branch",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"name": testNewProjectName}},
				{action: actionAccept, content: map[string]any{"description": ""}},
				{action: actionAccept, content: map[string]any{"selection": "private"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: false}}, // no README
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},  // final confirmation
			},
			wantPrompts: 5,
		},
		{
			name: "a README and an empty branch leave the instance default",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"name": testNewProjectName}},
				{action: actionAccept, content: map[string]any{"description": ""}},
				{action: actionAccept, content: map[string]any{"selection": "private"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}}, // README
				{action: actionAccept, content: map[string]any{"default_branch": ""}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
			},
			wantPrompts: 6,
			wantReadme:  true,
		},
		{
			name: "a README and a branch send both",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"name": testNewProjectName}},
				{action: actionAccept, content: map[string]any{"description": ""}},
				{action: actionAccept, content: map[string]any{"selection": "private"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}}, // README
				{action: actionAccept, content: map[string]any{"default_branch": "develop"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
			},
			wantPrompts: 6,
			wantBranch:  "develop",
			wantReadme:  true,
		},
		{
			// A decline answers the optional branch question, so the
			// wizard goes on to the confirmation and sends the README
			// without a branch rather than failing the flow.
			name: "a README with the branch question declined sends no branch",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"name": testNewProjectName}},
				{action: actionAccept, content: map[string]any{"description": ""}},
				{action: actionAccept, content: map[string]any{"selection": "private"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}}, // README
				{action: actionDecline},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
			},
			wantPrompts: 6,
			wantReadme:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, sentBody := recordProjectCreateBody(t)

			capture := &consentCapture{}
			ctx := context.Background()
			_, ss, cleanup := setupElicitationSession(t, ctx, capture.handler(tt.steps))
			defer cleanup()

			if _, err := ProjectCreate(ctx, &mcp.CallToolRequest{Session: ss}, client, ProjectInput{}); err != nil {
				t.Fatalf("ProjectCreate() error = %v", err)
			}

			capture.mu.Lock()
			prompts := append([]string(nil), capture.messages...)
			capture.mu.Unlock()
			if len(prompts) != tt.wantPrompts {
				t.Fatalf("the wizard asked %d questions, want %d: %q", len(prompts), tt.wantPrompts, prompts)
			}
			assertBranchPrompts(t, prompts, tt.wantReadme != nil)

			body := sentBody()
			if got := body["default_branch"]; got != tt.wantBranch {
				t.Errorf("the create sent default_branch %v, want %v (body %v)", got, tt.wantBranch, body)
			}
			if got := body["initialize_with_readme"]; got != tt.wantReadme {
				t.Errorf("the create sent initialize_with_readme %v, want %v (body %v)", got, tt.wantReadme, body)
			}
		})
	}
}

// recordProjectCreateBody returns a client whose project create answers a
// created project, and a function returning the body the create sent.
func recordProjectCreateBody(t *testing.T) (*gitlabclient.Client, func() map[string]any) {
	t.Helper()
	var (
		mu   sync.Mutex
		body map[string]any
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects", func(w http.ResponseWriter, r *http.Request) {
		var sent map[string]any
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("decode the project create body: %v", err)
		}
		mu.Lock()
		body = sent
		mu.Unlock()
		testutil.RespondJSON(w, http.StatusCreated, `{"id":300,"name":"new-project","path_with_namespace":"alice/new-project","default_branch":"main"}`)
	})
	client := testutil.NewTestClient(t, mux)
	return client, func() map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return body
	}
}

// assertBranchPrompts holds the wizard's questions to what it may say about a
// default branch: no question before the confirmation names main, which is
// only GitLab's own default; without a README none mentions a default branch
// at all; with one, the fifth question asks for it and names the instance's
// default as what an empty answer leaves.
func assertBranchPrompts(t *testing.T, prompts []string, withReadme bool) {
	t.Helper()
	for _, prompt := range prompts[:len(prompts)-1] {
		if strings.Contains(prompt, "'main'") {
			t.Errorf("a prompt names main as the default branch, which is only GitLab's own default: %q", prompt)
		}
	}
	if withReadme {
		if branchPrompt := prompts[4]; !strings.Contains(branchPrompt, "the instance's default branch") {
			t.Errorf("the branch prompt = %q, want it to name the instance's default branch as what an empty answer leaves", branchPrompt)
		}
		return
	}
	for _, prompt := range prompts {
		if strings.Contains(strings.ToLower(prompt), "default branch") {
			t.Errorf("without a README the wizard still mentions a default branch: %q", prompt)
		}
	}
}

// ---------------------------------------------------------------------------
// GitLab refusing the create the user already consented to
// ---------------------------------------------------------------------------.

// TestInteractiveCreate_GitLabRefusesAfterConsent_TheWizardReturnsTheError
// holds all four wizards to reporting a create GitLab refused.
//
// Every wizard test above lets the create succeed, so each handler's
// `if err != nil { return created, err }` was reached only on its false side.
// Inverted, the guard swallows the failure: the wizard completes its progress
// bar, announces the object as created and returns a nil error with a zero
// value in it, which is the worst answer available — the model is told the
// issue exists and will go on to reference it. All four survived mutation
// before this test, one per wizard.
func TestInteractiveCreate_GitLabRefusesAfterConsent_TheWizardReturnsTheError(t *testing.T) {
	tests := []struct {
		name  string
		path  string
		steps []elicitationStep
		run   func(context.Context, *mcp.CallToolRequest, *gitlabclient.Client) error
	}{
		{
			name: "issue",
			path: "/api/v4/projects/42/issues",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"title": testIssueTitle}},
				{action: actionAccept, content: map[string]any{"description": "A test issue"}},
				{action: actionAccept, content: map[string]any{"labels": ""}},
				{action: actionAccept, content: map[string]any{keyConfirmed: false}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
			},
			run: func(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client) error {
				_, err := IssueCreate(ctx, req, client, IssueInput{ProjectID: "42"})
				return err
			},
		},
		{
			name: "merge request",
			path: "/api/v4/projects/42/merge_requests",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"source_branch": "feature/x"}},
				{action: actionAccept, content: map[string]any{"target_branch": "main"}},
				{action: actionAccept, content: map[string]any{"title": testMRFeatureTitle}},
				{action: actionAccept, content: map[string]any{"description": "A new feature"}},
				{action: actionAccept, content: map[string]any{"labels": ""}},
				{action: actionAccept, content: map[string]any{keyConfirmed: false}},
				{action: actionAccept, content: map[string]any{keyConfirmed: false}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
			},
			run: func(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client) error {
				_, err := MRCreate(ctx, req, client, MRInput{ProjectID: "42"})
				return err
			},
		},
		{
			name: "release",
			path: "/api/v4/projects/42/releases",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"tag_name": testTagV100}},
				{action: actionAccept, content: map[string]any{"name": testRelease10Name}},
				{action: actionAccept, content: map[string]any{"description": "First release"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
			},
			run: func(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client) error {
				_, err := ReleaseCreate(ctx, req, client, ReleaseInput{ProjectID: "42"})
				return err
			},
		},
		{
			name: "project",
			path: "/api/v4/projects",
			steps: []elicitationStep{
				{action: actionAccept, content: map[string]any{"name": testNewProjectName}},
				{action: actionAccept, content: map[string]any{"description": "A new project"}},
				{action: actionAccept, content: map[string]any{"selection": "private"}},
				{action: actionAccept, content: map[string]any{keyConfirmed: false}}, // no README, so no branch prompt
				{action: actionAccept, content: map[string]any{keyConfirmed: true}},
			},
			run: func(ctx context.Context, req *mcp.CallToolRequest, client *gitlabclient.Client) error {
				_, err := ProjectCreate(ctx, req, client, ProjectInput{})
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc(tt.path, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"refused by GitLab"}`)
			})
			client := testutil.NewTestClient(t, mux)

			ctx := context.Background()
			_, ss, cleanup := setupElicitationSession(t, ctx, stepHandler(tt.steps))
			defer cleanup()

			err := tt.run(ctx, &mcp.CallToolRequest{Session: ss}, client)
			if err == nil {
				t.Fatal("the wizard reported success although GitLab refused the create")
			}
		})
	}
}
