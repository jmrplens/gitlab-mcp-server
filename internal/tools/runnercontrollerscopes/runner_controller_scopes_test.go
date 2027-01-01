// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// runner_controller_scopes_test.go contains unit tests for the runner controller scope MCP tool handlers.
// Tests use httptest to mock GitLab API responses and verify success, error,
// and edge-case paths.
package runnercontrollerscopes

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

const (
	sampleScopesJSON = `{"instance_level_scopings":[{"created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-15T12:00:00Z"}],"runner_level_scopings":[{"runner_id":42,"created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-15T12:00:00Z"}]}`
	// halfTimestampedScopesJSON gives every scoping one of the two timestamps
	// and a value no other scoping carries, so a converter that reads the
	// neighboring field or skips a nil guard cannot answer the same card.
	halfTimestampedScopesJSON = `{"instance_level_scopings":[{"created_at":"2026-01-15T10:00:00Z","updated_at":null},{"updated_at":"2026-01-15T11:00:00Z"}],` +
		`"runner_level_scopings":[{"runner_id":42,"created_at":"2026-01-15T12:00:00Z"},{"runner_id":43,"updated_at":"2026-01-15T13:00:00Z","created_at":null}]}`
	sampleInstanceScopeJSON = `{"created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-15T12:00:00Z"}`
	sampleRunnerScopeJSON   = `{"runner_id":42,"created_at":"2026-01-15T10:00:00Z","updated_at":"2026-01-15T12:00:00Z"}`
	errUnexpected           = "unexpected error: %v"
	errExpValid             = "expected validation error, got nil"
	errExpAPIErr            = "expected API error, got nil"
	errExpCtxCancel         = "expected context error, got nil"
)

func nopHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})
}

// TestList_Success verifies that List returns scopes for a controller.
func TestList_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, sampleScopesJSON)
	}))

	out, err := List(context.Background(), client, ListInput{ControllerID: 1})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
	if len(out.InstanceLevelScopings) != 1 {
		t.Errorf("expected 1 instance scope, got %d", len(out.InstanceLevelScopings))
	}
	if len(out.RunnerLevelScopings) != 1 {
		t.Errorf("expected 1 runner scope, got %d", len(out.RunnerLevelScopings))
	}
	if out.RunnerLevelScopings[0].RunnerID != 42 {
		t.Errorf("runner_id = %d, want 42", out.RunnerLevelScopings[0].RunnerID)
	}
}

// TestList_ScopingsWithOneTimestamp_CarryOnlyWhatGitLabSent pins each scoping
// against the timestamp GitLab sent for it and nothing else. Both fields are
// pointers, so a converter reading its neighbor, or dropping the nil guard,
// still produces a plausible card; only a fixture where each entry carries one
// of the two, all four values distinct, tells those apart.
func TestList_ScopingsWithOneTimestamp_CarryOnlyWhatGitLabSent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, halfTimestampedScopesJSON)
	}))

	out, err := List(context.Background(), client, ListInput{ControllerID: 1})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}

	wantInstance := []InstanceScopeItem{
		{CreatedAt: "2026-01-15T10:00:00Z"},
		{UpdatedAt: "2026-01-15T11:00:00Z"},
	}
	if !reflect.DeepEqual(out.InstanceLevelScopings, wantInstance) {
		t.Errorf("instance scopings = %+v, want %+v", out.InstanceLevelScopings, wantInstance)
	}

	wantRunner := []RunnerScopeItem{
		{RunnerID: 42, CreatedAt: "2026-01-15T12:00:00Z"},
		{RunnerID: 43, UpdatedAt: "2026-01-15T13:00:00Z"},
	}
	if !reflect.DeepEqual(out.RunnerLevelScopings, wantRunner) {
		t.Errorf("runner scopings = %+v, want %+v", out.RunnerLevelScopings, wantRunner)
	}
}

// TestList_MissingControllerID verifies that List rejects missing controller_id.
func TestList_MissingControllerID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	_, err := List(context.Background(), client, ListInput{})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "controller_id") {
		t.Errorf("error should mention controller_id: %v", err)
	}
}

// TestList_APIError verifies that List propagates API errors.
func TestList_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := List(context.Background(), client, ListInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
}

// TestList_ControllerNotThere_NamesTheActionThatListsThem verifies that the
// 404 of the route, which is the controller alone, says how to find its ID.
func TestList_ControllerNotThere_NamesTheActionThatListsThem(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Runner Controller Not Found"}`)
	}))
	_, err := List(t.Context(), client, ListInput{ControllerID: 1})
	if want := "Suggestion: verify controller_id with runner.controller_list"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want it to carry %q", err, want)
	}
}

// TestList_ContextCancelled verifies that List respects context cancellation.
func TestList_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())
	ctx := testutil.CancelledCtx(t)

	_, err := List(ctx, client, ListInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpCtxCancel)
	}
}

// TestAddInstanceScope_Success verifies successful instance scope addition.
func TestAddInstanceScope_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, sampleInstanceScopeJSON)
	}))

	out, err := AddInstanceScope(context.Background(), client, AddInstanceScopeInput{ControllerID: 1})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
	if out.CreatedAt != "2026-01-15T10:00:00Z" || out.UpdatedAt != "2026-01-15T12:00:00Z" {
		t.Errorf("timestamps = %q/%q, want the created and updated values GitLab sent", out.CreatedAt, out.UpdatedAt)
	}
}

// TestAddInstanceScope_OneTimestamp_LeavesTheOtherEmpty holds the granted scope
// to the fields GitLab actually sent. client-go models both as pointers, so a
// missing one must stay empty rather than borrow the other's value, which is
// what a card reader would otherwise report as a scope updated when it was not.
func TestAddInstanceScope_OneTimestamp_LeavesTheOtherEmpty(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantCreated string
		wantUpdated string
	}{
		{"created only", `{"created_at":"2026-01-15T10:00:00Z","updated_at":null}`, "2026-01-15T10:00:00Z", ""},
		{"updated only", `{"updated_at":"2026-01-15T11:00:00Z"}`, "", "2026-01-15T11:00:00Z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusCreated, tt.body)
			}))

			out, err := AddInstanceScope(context.Background(), client, AddInstanceScopeInput{ControllerID: 1})
			if err != nil {
				t.Fatalf(errUnexpected, err)
			}
			if out.CreatedAt != tt.wantCreated || out.UpdatedAt != tt.wantUpdated {
				t.Errorf("timestamps = %q/%q, want %q/%q", out.CreatedAt, out.UpdatedAt, tt.wantCreated, tt.wantUpdated)
			}
		})
	}
}

// TestAddInstanceScope_MissingControllerID verifies rejection of missing controller_id.
func TestAddInstanceScope_MissingControllerID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	_, err := AddInstanceScope(context.Background(), client, AddInstanceScopeInput{})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "controller_id") {
		t.Errorf("error should mention controller_id: %v", err)
	}
}

// TestAddInstanceScope_APIError verifies API error propagation.
func TestAddInstanceScope_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := AddInstanceScope(context.Background(), client, AddInstanceScopeInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
}

// TestAddInstanceScope_ARefusalWithACause_NamesTheActionThatSettlesIt holds
// the two refusals of the route a caller can act on to what they mean: a 404
// is the controller alone, and a 409 either of the two states GitLab refuses
// the scope in, the instance scope being there already or runner scopes that
// have to go first.
func TestAddInstanceScope_ARefusalWithACause_NamesTheActionThatSettlesIt(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
		want   []string
	}{
		{
			name: "no such controller", status: http.StatusNotFound, body: `{"message":"404 Runner Controller Not Found"}`,
			want: []string{"Suggestion: verify controller_id with runner.controller_list"},
		},
		{
			name: "a scope is in the way", status: http.StatusConflict, body: `{"message":"conflict"}`,
			want: []string{"runner.controller_scope_list", "it has the instance scope already", "runner.controller_scope_remove_runner"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := AddInstanceScope(t.Context(), client, AddInstanceScopeInput{ControllerID: 1})
			if err == nil {
				t.Fatal(errExpAPIErr)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to carry %q", err, want)
				}
			}
		})
	}
}

// TestAddInstanceScope_ContextCancelled verifies context cancellation.
func TestAddInstanceScope_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())
	ctx := testutil.CancelledCtx(t)

	_, err := AddInstanceScope(ctx, client, AddInstanceScopeInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpCtxCancel)
	}
}

// TestRemoveInstanceScope_Success verifies successful instance scope removal.
func TestRemoveInstanceScope_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	err := RemoveInstanceScope(context.Background(), client, RemoveInstanceScopeInput{ControllerID: 1})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
}

// TestRemoveInstanceScope_MissingControllerID verifies rejection of missing controller_id.
func TestRemoveInstanceScope_MissingControllerID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	err := RemoveInstanceScope(context.Background(), client, RemoveInstanceScopeInput{})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "controller_id") {
		t.Errorf("error should mention controller_id: %v", err)
	}
}

// TestRemoveInstanceScope_APIError verifies API error propagation.
func TestRemoveInstanceScope_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	err := RemoveInstanceScope(context.Background(), client, RemoveInstanceScopeInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
}

// TestRemoveInstanceScope_NotFound verifies that a 404 is blamed on the
// controller, since GitLab answers success when there is no scope to remove.
func TestRemoveInstanceScope_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
	}))
	err := RemoveInstanceScope(context.Background(), client, RemoveInstanceScopeInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
	if want := "verify controller_id with runner.controller_list"; !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want it to say %q", err, want)
	}
}

// TestRemoveInstanceScope_ContextCancelled verifies context cancellation.
func TestRemoveInstanceScope_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())
	ctx := testutil.CancelledCtx(t)

	err := RemoveInstanceScope(ctx, client, RemoveInstanceScopeInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpCtxCancel)
	}
}

// TestAddRunnerScope_Success verifies successful runner scope addition.
func TestAddRunnerScope_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, sampleRunnerScopeJSON)
	}))

	out, err := AddRunnerScope(context.Background(), client, AddRunnerScopeInput{ControllerID: 1, RunnerID: 42})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
	if out.RunnerID != 42 {
		t.Errorf("runner_id = %d, want 42", out.RunnerID)
	}
	if out.CreatedAt != "2026-01-15T10:00:00Z" || out.UpdatedAt != "2026-01-15T12:00:00Z" {
		t.Errorf("timestamps = %q/%q, want the created and updated values GitLab sent", out.CreatedAt, out.UpdatedAt)
	}
}

// TestAddRunnerScope_OneTimestamp_KeepsTheRunnerAndLeavesTheOtherEmpty is the
// runner-level half of the same property: the runner a scope names survives
// whichever timestamp GitLab omitted, and the omitted one stays empty instead
// of taking its neighbor's value.
func TestAddRunnerScope_OneTimestamp_KeepsTheRunnerAndLeavesTheOtherEmpty(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantCreated string
		wantUpdated string
	}{
		{"created only", `{"runner_id":42,"created_at":"2026-01-15T10:00:00Z","updated_at":null}`, "2026-01-15T10:00:00Z", ""},
		{"updated only", `{"runner_id":42,"updated_at":"2026-01-15T11:00:00Z"}`, "", "2026-01-15T11:00:00Z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusCreated, tt.body)
			}))

			out, err := AddRunnerScope(context.Background(), client, AddRunnerScopeInput{ControllerID: 1, RunnerID: 42})
			if err != nil {
				t.Fatalf(errUnexpected, err)
			}
			want := RunnerScopeOutput{RunnerID: 42, CreatedAt: tt.wantCreated, UpdatedAt: tt.wantUpdated}
			if !reflect.DeepEqual(out, want) {
				t.Errorf("output = %+v, want %+v", out, want)
			}
		})
	}
}

// TestAddRunnerScope_MissingControllerID verifies rejection of missing controller_id.
func TestAddRunnerScope_MissingControllerID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	_, err := AddRunnerScope(context.Background(), client, AddRunnerScopeInput{RunnerID: 42})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "controller_id") {
		t.Errorf("error should mention controller_id: %v", err)
	}
}

// TestAddRunnerScope_MissingRunnerID verifies rejection of missing runner_id.
func TestAddRunnerScope_MissingRunnerID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	_, err := AddRunnerScope(context.Background(), client, AddRunnerScopeInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "runner_id") {
		t.Errorf("error should mention runner_id: %v", err)
	}
}

// TestAddRunnerScope_APIError verifies API error propagation.
func TestAddRunnerScope_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	_, err := AddRunnerScope(context.Background(), client, AddRunnerScopeInput{ControllerID: 1, RunnerID: 42})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
}

// TestAddRunnerScope_NotFound verifies controller or runner lookup hints.
func TestAddRunnerScope_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
	}))
	_, err := AddRunnerScope(context.Background(), client, AddRunnerScopeInput{ControllerID: 1, RunnerID: 42})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
	if !strings.Contains(err.Error(), "controller_id with runner.controller_list and runner_id with runner.list_all") {
		t.Fatalf("error = %v, want controller/runner hint", err)
	}
}

// TestAddRunnerScope_ContextCancelled verifies context cancellation.
func TestAddRunnerScope_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())
	ctx := testutil.CancelledCtx(t)

	_, err := AddRunnerScope(ctx, client, AddRunnerScopeInput{ControllerID: 1, RunnerID: 42})
	if err == nil {
		t.Fatal(errExpCtxCancel)
	}
}

// TestRemoveRunnerScope_Success verifies successful runner scope removal.
func TestRemoveRunnerScope_Success(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	err := RemoveRunnerScope(context.Background(), client, RemoveRunnerScopeInput{ControllerID: 1, RunnerID: 42})
	if err != nil {
		t.Fatalf(errUnexpected, err)
	}
}

// TestRemoveRunnerScope_MissingControllerID verifies rejection of missing controller_id.
func TestRemoveRunnerScope_MissingControllerID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	err := RemoveRunnerScope(context.Background(), client, RemoveRunnerScopeInput{RunnerID: 42})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "controller_id") {
		t.Errorf("error should mention controller_id: %v", err)
	}
}

// TestRemoveRunnerScope_MissingRunnerID verifies rejection of missing runner_id.
func TestRemoveRunnerScope_MissingRunnerID(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())

	err := RemoveRunnerScope(context.Background(), client, RemoveRunnerScopeInput{ControllerID: 1})
	if err == nil {
		t.Fatal(errExpValid)
	}
	if !strings.Contains(err.Error(), "runner_id") {
		t.Errorf("error should mention runner_id: %v", err)
	}
}

// TestRemoveRunnerScope_APIError verifies API error propagation.
func TestRemoveRunnerScope_APIError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))

	err := RemoveRunnerScope(context.Background(), client, RemoveRunnerScopeInput{ControllerID: 1, RunnerID: 42})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
}

// TestRemoveRunnerScope_NotFound verifies that a 404 is blamed on the
// controller or the runner, since GitLab answers success when the runner is not
// scoped to the controller.
func TestRemoveRunnerScope_NotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"not found"}`)
	}))
	err := RemoveRunnerScope(context.Background(), client, RemoveRunnerScopeInput{ControllerID: 1, RunnerID: 42})
	if err == nil {
		t.Fatal(errExpAPIErr)
	}
	if want := "verify controller_id with runner.controller_list and runner_id with runner.list_all"; !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want it to say %q", err, want)
	}
}

// TestRemoveRunnerScope_ContextCancelled verifies context cancellation.
func TestRemoveRunnerScope_ContextCancelled(t *testing.T) {
	client := testutil.NewTestClient(t, nopHandler())
	ctx := testutil.CancelledCtx(t)

	err := RemoveRunnerScope(ctx, client, RemoveRunnerScopeInput{ControllerID: 1, RunnerID: 42})
	if err == nil {
		t.Fatal(errExpCtxCancel)
	}
}

// scopesHints, instanceHints and runnerHints are the guidance sections the
// three scope renderings close with.
const (
	scopesHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'runner.controller_scope_add_instance' to grant this controller the instance-level scope\n" +
		"- Use action 'runner.controller_scope_add_runner' to scope this controller to one more runner\n"
	instanceHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'runner.controller_scope_list' to see every scope this controller holds\n" +
		"- Use action 'runner.controller_scope_remove_instance' to revoke the instance-level scope\n"
	runnerHints = "\n---\n\U0001F4A1 **Next steps:**\n" +
		"- Use action 'runner.controller_scope_list' to see every scope this controller holds\n" +
		"- Use action 'runner.controller_scope_remove_runner' to remove this runner from the controller's scope\n"
)

// TestFormatScopesMarkdown_BothKinds pins the whole card of a controller that
// holds both kinds of scope: each collection as a table of its own, under a
// heading that counts it.
func TestFormatScopesMarkdown_BothKinds(t *testing.T) {
	got := FormatScopesMarkdown(ScopesOutput{
		InstanceLevelScopings: []InstanceScopeItem{
			{CreatedAt: "2026-01-15T10:00:00Z", UpdatedAt: "2026-01-15T12:00:00Z"},
		},
		RunnerLevelScopings: []RunnerScopeItem{
			{RunnerID: 42, CreatedAt: "2026-01-15T10:00:00Z", UpdatedAt: "2026-01-15T12:00:00Z"},
		},
	})

	want := "## Runner Controller Scopes\n\n" +
		"### Instance-Level Scopes (1)\n\n" +
		"| Created | Updated |\n| --- | --- |\n" +
		"| 15 Jan 2026 10:00 UTC | 15 Jan 2026 12:00 UTC |\n" +
		"\n### Runner-Level Scopes (1)\n\n" +
		"| Runner ID | Created | Updated |\n| --- | --- | --- |\n" +
		"| 42 | 15 Jan 2026 10:00 UTC | 15 Jan 2026 12:00 UTC |\n" +
		scopesHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestFormatScopesMarkdown_EmptyKinds pins the card of a controller with no
// scope of one kind or of either: the section says so in a sentence instead of
// opening an empty table.
func TestFormatScopesMarkdown_EmptyKinds(t *testing.T) {
	noInstance := FormatScopesMarkdown(ScopesOutput{
		RunnerLevelScopings: []RunnerScopeItem{{RunnerID: 42, CreatedAt: "2026-01-15T10:00:00Z"}},
	})

	wantNoInstance := "## Runner Controller Scopes\n\n" +
		"### Instance-Level Scopes (0)\n\n" +
		"No instance-level scopes configured.\n" +
		"\n### Runner-Level Scopes (1)\n\n" +
		"| Runner ID | Created | Updated |\n| --- | --- | --- |\n" +
		"| 42 | 15 Jan 2026 10:00 UTC |  |\n" +
		scopesHints

	if noInstance != wantNoInstance {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", noInstance, wantNoInstance)
	}

	neither := FormatScopesMarkdown(ScopesOutput{})

	wantNeither := "## Runner Controller Scopes\n\n" +
		"### Instance-Level Scopes (0)\n\n" +
		"No instance-level scopes configured.\n" +
		"\n### Runner-Level Scopes (0)\n\n" +
		"No runner-level scopes configured.\n" +
		scopesHints

	if neither != wantNeither {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", neither, wantNeither)
	}
}

// TestFormatInstanceScopeMarkdown pins the whole card of an instance-level
// scope, with and without the timestamps GitLab may omit.
func TestFormatInstanceScopeMarkdown(t *testing.T) {
	got := FormatInstanceScopeMarkdown(InstanceScopeOutput{
		CreatedAt: "2026-01-15T10:00:00Z",
		UpdatedAt: "2026-01-15T12:00:00Z",
	})

	want := "## Instance-Level Scope\n\n" +
		"- **Created**: 15 Jan 2026 10:00 UTC\n" +
		"- **Updated**: 15 Jan 2026 12:00 UTC\n" +
		instanceHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}

	bare := FormatInstanceScopeMarkdown(InstanceScopeOutput{})

	if wantBare := "## Instance-Level Scope\n" + instanceHints; bare != wantBare {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", bare, wantBare)
	}
}

// TestFormatRunnerScopeMarkdown pins the whole card of a runner-level scope,
// with and without the timestamps GitLab may omit.
func TestFormatRunnerScopeMarkdown(t *testing.T) {
	got := FormatRunnerScopeMarkdown(RunnerScopeOutput{
		RunnerID:  42,
		CreatedAt: "2026-01-15T10:00:00Z",
		UpdatedAt: "2026-01-15T12:00:00Z",
	})

	want := "## Runner Scope (Runner #42)\n\n" +
		"- **Runner ID**: 42\n" +
		"- **Created**: 15 Jan 2026 10:00 UTC\n" +
		"- **Updated**: 15 Jan 2026 12:00 UTC\n" +
		runnerHints

	if got != want {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}

	bare := FormatRunnerScopeMarkdown(RunnerScopeOutput{RunnerID: 42})

	wantBare := "## Runner Scope (Runner #42)\n\n" +
		"- **Runner ID**: 42\n" +
		runnerHints

	if bare != wantBare {
		t.Errorf("card mismatch:\ngot:\n%s\nwant:\n%s", bare, wantBare)
	}
}

// TestFormatScopesResult verifies FormatScopesResult returns a non-nil result.
func TestFormatScopesResult(t *testing.T) {
	result := FormatScopesResult(ScopesOutput{})
	if result == nil {
		t.Fatal("expected non-nil result")
	}
}
