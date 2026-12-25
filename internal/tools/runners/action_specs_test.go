// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains canonical-route tests for runner actions.
package runners

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/jobs"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// domainRunner is the catalog group these specs aggregate into, the prefix of
// every canonical ID this package names.
const domainRunner = "runner."

const (
	actionSpecRunnerJSON         = `{"id":10,"description":"runner-1","name":"r1","paused":false,"is_shared":true,"runner_type":"instance_type","online":true,"status":"online"}`
	actionSpecRunnerDetailsJSON  = `{"id":10,"description":"runner-1","name":"r1","paused":false,"is_shared":true,"runner_type":"instance_type","online":true,"status":"online","tag_list":["docker"],"run_untagged":true,"locked":false,"access_level":"not_protected","maximum_timeout":3600}`
	actionSpecRunnerTokenJSON    = `{"token":"new-tok","token_expires_at":"2026-12-01T00:00:00Z"}`
	actionSpecRunnerRegTokenJSON = `{"token":"reg-tok-new","token_expires_at":"2026-12-01T00:00:00Z"}`
)

// TestActionSpecs_AccessLevel_PublishesBothOfThem holds a runner's access
// level to the two GitLab has, on the registration and on the update.
func TestActionSpecs_AccessLevel_PublishesBothOfThem(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	levels := []string{"not_protected", "ref_protected"}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		"register.access_level": levels,
		"update.access_level":   levels,
	})
}

// TestDecorateRunnerMeta_UnknownToolIsNoOp verifies decorateRunnerMeta leaves
// the options untouched for a tool name that has no metadata entry, and applies
// the description for a known tool.
func TestDecorateRunnerMeta_UnknownToolIsNoOp(t *testing.T) {
	opts := toolutil.ActionSpecOptions{Aliases: []string{"orig"}}
	decorateRunnerMeta(&opts, "gitlab_runner_unknown")
	if len(opts.Aliases) != 1 || opts.Aliases[0] != "orig" || opts.IndividualTool.Description != "" {
		t.Errorf("unknown tool must be a no-op, got %+v", opts)
	}

	known := toolutil.ActionSpecOptions{}
	decorateRunnerMeta(&known, "gitlab_runner_get")
	if known.IndividualTool.Description == "" || len(known.RelatedActions) == 0 {
		t.Errorf("known tool must gain description and related actions, got %+v", known)
	}
}

// TestApplyRunnerListOptions_NilIsNoOp verifies applyRunnerListOptions safely
// ignores a nil ListOptions pointer.
func TestApplyRunnerListOptions_NilIsNoOp(t *testing.T) {
	applyRunnerListOptions(nil, runnerListRequest{})
}

// TestRunnerActionMeta_EveryEntry_CarriesAllFourFields pins the invariant
// decorateRunnerMeta assigns on: an entry missing a field would silently
// replace a spec's usage or description with an empty string, which reads to a
// model as a tool that explains nothing about itself.
func TestRunnerActionMeta_EveryEntry_CarriesAllFourFields(t *testing.T) {
	for tool, meta := range runnerActionMeta {
		t.Run(tool, func(t *testing.T) {
			if meta.usage == "" {
				t.Error("usage is empty")
			}
			if len(meta.aliases) == 0 {
				t.Error("aliases are empty")
			}
			if len(meta.related) == 0 {
				t.Error("related actions are empty")
			}
			if meta.description == "" {
				t.Error("description is empty")
			}
		})
	}
}

// TestActionSpecs_EveryDecoratedTool_PublishesItsMetadataEntry drives the
// registered specs and holds each of the four decorated fields to the map. The
// discovery metadata is the only thing a model reads before choosing a runner
// tool, and until this existed a spec could have kept the generic "Use to
// execute runners domain action." usage and the bare one-element alias list
// with nothing failing.
func TestActionSpecs_EveryDecoratedTool_PublishesItsMetadataEntry(t *testing.T) {
	byTool := runnerSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, runnerActionHandler())))

	for tool, meta := range runnerActionMeta {
		t.Run(tool, func(t *testing.T) {
			spec, ok := byTool[tool]
			if !ok {
				t.Fatalf("runnerActionMeta names %q, which no spec registers", tool)
			}
			if spec.Usage != meta.usage {
				t.Errorf("Usage = %q, want %q", spec.Usage, meta.usage)
			}
			if wantAliases := append([]string{tool}, meta.aliases...); !slices.Equal(spec.Aliases, wantAliases) {
				t.Errorf("Aliases = %v, want %v", spec.Aliases, wantAliases)
			}
			if !slices.Equal(spec.RelatedActions, meta.related) {
				t.Errorf("RelatedActions = %v, want %v", spec.RelatedActions, meta.related)
			}
			if spec.IndividualTool.Description != meta.description {
				t.Errorf("Description = %q, want %q", spec.IndividualTool.Description, meta.description)
			}
		})
	}
}

// TestRunnerActionMeta_RelatedActions_NameCanonicalActionIDs checks every
// cross-link against the canonical IDs the specs really declare.
//
// It used to check them against the individual tool names instead, and passed,
// because every spec here declares its tool name as an alias: the cross-links
// resolved when a model followed one and could be found in no listing, since
// gitlab_find_action publishes IDs. `make check-action-ids` is the gate that
// holds the whole tree to this now; this test is what says it of the package a
// change is made in.
func TestRunnerActionMeta_RelatedActions_NameCanonicalActionIDs(t *testing.T) {
	client := testutil.NewTestClient(t, runnerActionHandler())
	declared := make(map[string]struct{})
	for _, spec := range ActionSpecs(client) {
		declared[domainRunner+spec.Name] = struct{}{}
	}

	for tool, meta := range runnerActionMeta {
		t.Run(tool, func(t *testing.T) {
			for _, related := range meta.related {
				if _, ok := declared[related]; !ok {
					t.Errorf("related action %q is not a canonical ID this group declares", related)
				}
				if strings.HasPrefix(related, "gitlab_") {
					t.Errorf("related action %q is an individual tool name, not a catalog ID", related)
				}
			}
		})
	}
}

// TestMarkdownHints_ActionConstants_NameActionsTheCatalogHolds holds the
// canonical IDs the Markdown hints are built from to the actions their owning
// packages declare. The hints are what a model follows next, and an ID the
// catalog does not hold is a dead end nothing else here would report.
func TestMarkdownHints_ActionConstants_NameActionsTheCatalogHolds(t *testing.T) {
	client := testutil.NewTestClient(t, runnerActionHandler())
	runnerActions := make(map[string]struct{})
	for _, spec := range ActionSpecs(client) {
		runnerActions[domainRunner+spec.Name] = struct{}{}
	}
	jobActions := make(map[string]struct{})
	for _, spec := range jobs.ActionSpecs(client) {
		jobActions["job."+spec.Name] = struct{}{}
	}

	tests := []struct {
		action string
		known  map[string]struct{}
	}{
		{actionRunnerGet, runnerActions},
		{actionRunnerJobs, runnerActions},
		{actionRunnerList, runnerActions},
		{actionRunnerListAll, runnerActions},
		{actionRunnerListProject, runnerActions},
		{actionRunnerListGroup, runnerActions},
		{actionRunnerUpdate, runnerActions},
		{actionRunnerRemove, runnerActions},
		{actionRunnerEnableProject, runnerActions},
		{actionRunnerDisableProject, runnerActions},
		{actionRunnerRegister, runnerActions},
		{actionRunnerDeleteRegistered, runnerActions},
		{actionRunnerDeleteByToken, runnerActions},
		{actionRunnerVerify, runnerActions},
		{actionRunnerResetToken, runnerActions},
		{actionRunnerResetTokenByToken, runnerActions},
		{actionRunnerRouterDiscovery, runnerActions},
		{actionRunnerResetInstanceReg, runnerActions},
		{actionRunnerResetGroupReg, runnerActions},
		{actionRunnerResetProjectReg, runnerActions},
		{actionRunnerListManagers, runnerActions},
		{actionRunnerProjects, runnerActions},
		{actionJobGet, jobActions},
	}
	for _, tt := range tests {
		t.Run(tt.action, func(t *testing.T) {
			if _, ok := tt.known[tt.action]; !ok {
				t.Errorf("hint names %q, which no action spec declares", tt.action)
			}
		})
	}
}

// TestActionSpecs_TokenActions_Classification holds the two runner-token
// actions client-go v3.18.0 added to what they do: the reset by token writes,
// like the reset by ID it mirrors, and the Job Router discovery only reads.
// The reset is destructive as every reset is, since it ends the token it is
// given; the discovery is not. Both are Free.
func TestActionSpecs_TokenActions_Classification(t *testing.T) {
	byTool := runnerSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, runnerActionHandler())))
	tests := []struct {
		tool        string
		name        string
		readOnly    bool
		destructive bool
	}{
		{tool: "gitlab_runner_reset_token_by_token", name: "reset_token_by_token", destructive: true},
		{tool: "gitlab_runner_router_discovery", name: "router_discovery", readOnly: true},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			spec := byTool[tt.tool]
			if spec.Name != tt.name || spec.ReadOnly != tt.readOnly || spec.Destructive != tt.destructive || spec.Edition != "" {
				t.Errorf("%s = name %q read-only %v destructive %v edition %q, want %s, read-only %v, destructive %v, Free",
					tt.tool, spec.Name, spec.ReadOnly, spec.Destructive, spec.Edition, tt.name, tt.readOnly, tt.destructive)
			}
		})
	}
}

// TestActionSpecs_Verify_IsAWrite holds the verification of a token to what
// GitLab does with it: it records a contact and creates the manager system_id
// names when the runner has none, a row the caller chooses. Read-only mode
// has to withhold that and safe mode to preview it. Sending the same call
// twice leaves what the first one left, and nothing it does loses anything,
// so it is an idempotent write that asks for no confirmation.
func TestActionSpecs_Verify_IsAWrite(t *testing.T) {
	spec := runnerSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, runnerActionHandler())))["gitlab_runner_verify"]
	if spec.ReadOnly || !spec.Idempotent || spec.Destructive || spec.Route.Destructive {
		t.Errorf("read-only %v, idempotent %v, destructive %v (route %v), want an idempotent write",
			spec.ReadOnly, spec.Idempotent, spec.Destructive, spec.Route.Destructive)
	}
}

// TestActionSpecs_TokenResets_AreDestructive holds the five resets to the
// answer a revocation gives. A reset ends the token it replaces: the runner
// is locked out until it is given the new authentication token, and nobody
// registers with the old registration token. The spec, its route and the
// individual tool's annotation say so, the usage tells a model which of the
// two happens, and the rest of the update is as it was.
func TestActionSpecs_TokenResets_AreDestructive(t *testing.T) {
	byTool := runnerSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, runnerActionHandler())))
	tests := []struct {
		tool    string
		warning string
	}{
		{tool: "gitlab_runner_reset_token", warning: runnerAuthTokenResetWarning},
		{tool: "gitlab_runner_reset_token_by_token", warning: runnerAuthTokenResetWarning},
		{tool: "gitlab_runner_reset_instance_reg_token", warning: runnerRegTokenResetWarning},
		{tool: "gitlab_runner_reset_group_reg_token", warning: runnerRegTokenResetWarning},
		{tool: "gitlab_runner_reset_project_reg_token", warning: runnerRegTokenResetWarning},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			spec, ok := byTool[tt.tool]
			if !ok {
				t.Fatalf("no action spec projects %s", tt.tool)
			}
			if !spec.Destructive || !spec.Route.Destructive {
				t.Errorf("%s: spec destructive %v, route destructive %v, want both true", tt.tool, spec.Destructive, spec.Route.Destructive)
			}
			if spec.ReadOnly || !spec.Idempotent {
				t.Errorf("%s: read-only %v idempotent %v, want the update it was", tt.tool, spec.ReadOnly, spec.Idempotent)
			}
			if !strings.Contains(spec.Usage, tt.warning) || !strings.Contains(spec.IndividualTool.Description, "Requires confirmation. Returns: ") {
				t.Errorf("%s: usage %q and description %q do not both say the action asks", tt.tool, spec.Usage, spec.IndividualTool.Description)
			}
			tool, err := toolutil.IndividualToolFromActionSpec(spec, toolutil.IndividualToolProjectionOptions{})
			if err != nil {
				t.Fatalf("IndividualToolFromActionSpec() error = %v", err)
			}
			if tool.Annotations == nil || tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint {
				t.Errorf("%s: destructiveHint is not true: %+v", tt.tool, tool.Annotations)
			}
		})
	}
}

// TestActionSpecs_CallRunnerRoutes exercises runner tools through their canonical routes.
func TestActionSpecs_CallRunnerRoutes(t *testing.T) {
	byTool := runnerSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, runnerActionHandler())))

	tests := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"list", "gitlab_runner_list", map[string]any{}},
		{"get", "gitlab_runner_get", map[string]any{"runner_id": 10}},
		{"update", "gitlab_runner_update", map[string]any{"runner_id": 10, "description": "updated"}},
		{"remove", "gitlab_runner_remove", map[string]any{"runner_id": 10}},
		{"jobs", "gitlab_runner_jobs", map[string]any{"runner_id": 10}},
		{"list_project", "gitlab_runner_list_project", map[string]any{"project_id": "42"}},
		{"enable_project", "gitlab_runner_enable_project", map[string]any{"project_id": "42", "runner_id": 5}},
		{"disable_project", "gitlab_runner_disable_project", map[string]any{"project_id": "42", "runner_id": 5}},
		{"list_group", "gitlab_runner_list_group", map[string]any{"group_id": "7"}},
		{"register", "gitlab_runner_register", map[string]any{"token": "reg-token-123"}},
		{"delete_registered", "gitlab_runner_delete_registered", map[string]any{"runner_id": 99}},
		{"verify", "gitlab_runner_verify", map[string]any{"token": "valid-token"}},
		{"reset_token", "gitlab_runner_reset_token", map[string]any{"runner_id": 10}},
		{"reset_token_by_token", "gitlab_runner_reset_token_by_token", map[string]any{"token": "cur-token"}},
		{"router_discovery", "gitlab_runner_router_discovery", map[string]any{"token": "cur-token"}},
		{"list_all", "gitlab_runner_list_all", map[string]any{}},
		{"delete_by_token", "gitlab_runner_delete_by_token", map[string]any{"token": "del-token"}},
		{"reset_instance_reg_token", "gitlab_runner_reset_instance_reg_token", map[string]any{}},
		{"reset_group_reg_token", "gitlab_runner_reset_group_reg_token", map[string]any{"group_id": "42"}},
		{"reset_project_reg_token", "gitlab_runner_reset_project_reg_token", map[string]any{"project_id": "99"}},
		{"list_managers", "gitlab_runner_list_managers", map[string]any{"runner_id": 10}},
		{"projects", "gitlab_runner_projects", map[string]any{"runner_id": 10}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.tool, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.tool)
			}
		})
	}
}

// TestActionSpecs_DeleteOutputs verifies destructive routes preserve their success messages.
func TestActionSpecs_DeleteOutputs(t *testing.T) {
	byTool := runnerSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, runnerActionHandler())))

	tests := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"gitlab_runner_remove", map[string]any{"runner_id": 10}, "Successfully deleted runner."},
		{"gitlab_runner_disable_project", map[string]any{"project_id": "42", "runner_id": 5}, "Successfully deleted project runner assignment."},
		{"gitlab_runner_delete_registered", map[string]any{"runner_id": 99}, "Successfully deleted registered runner."},
		{"gitlab_runner_delete_by_token", map[string]any{"token": "del-token"}, "Successfully deleted registered runner."},
	}

	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			result, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.tool, err)
			}
			out, ok := result.(toolutil.DeleteOutput)
			if !ok {
				t.Fatalf("Route.Handler(%s) returned %T, want toolutil.DeleteOutput", tt.tool, result)
			}
			if out.Message != tt.want {
				t.Fatalf("delete message = %q", out.Message)
			}
		})
	}
}

// TestActionSpecs_VerifyOutput verifies the verify route preserves its success message.
func TestActionSpecs_VerifyOutput(t *testing.T) {
	byTool := runnerSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, runnerActionHandler())))

	result, err := byTool["gitlab_runner_verify"].Route.Handler(t.Context(), map[string]any{"token": "valid-token"})
	if err != nil {
		t.Fatalf("Route.Handler(gitlab_runner_verify) error: %v", err)
	}
	out, ok := result.(toolutil.DeleteOutput)
	if !ok {
		t.Fatalf("Route.Handler(gitlab_runner_verify) returned %T, want toolutil.DeleteOutput", result)
	}
	if out.Message != "Runner token is valid." {
		t.Fatalf("verify message = %q", out.Message)
	}
}

// TestActionSpecs_ErrorOutputs verifies wrapper routes propagate backend failures.
func TestActionSpecs_ErrorOutputs(t *testing.T) {
	byTool := runnerSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))))

	tests := []struct {
		tool string
		args map[string]any
	}{
		{"gitlab_runner_remove", map[string]any{"runner_id": 10}},
		{"gitlab_runner_disable_project", map[string]any{"project_id": "42", "runner_id": 5}},
		{"gitlab_runner_delete_registered", map[string]any{"runner_id": 99}},
		{"gitlab_runner_delete_by_token", map[string]any{"token": "del-token"}},
		{"gitlab_runner_verify", map[string]any{"token": "valid-token"}},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			_, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err == nil {
				t.Fatalf("expected route error for %s", tt.tool)
			}
		})
	}
}

// TestCatalogSurface_DeleteConfirmDeclined covers destructive confirmation when the user declines.
func TestCatalogSurface_DeleteConfirmDeclined(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	byTool := runnerSpecsByTool(t, ActionSpecs(client))

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	for _, toolName := range []string{"gitlab_runner_remove", "gitlab_runner_disable_project", "gitlab_runner_delete_registered", "gitlab_runner_delete_by_token"} {
		toolutil.RegisterSurfaceToolFromSpec(server, byTool[toolName], toolutil.SurfaceToolRegisterOptions{
			Description: "Test runner destructive confirmation.",
			Icons:       toolutil.IconRunner,
		})
	}

	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	serverSession, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "decline"}, nil
		},
	})
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		session.Close()
		_ = serverSession.Wait()
	})

	tests := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_runner_remove", map[string]any{"runner_id": 10}},
		{"gitlab_runner_disable_project", map[string]any{"project_id": "42", "runner_id": 5}},
		{"gitlab_runner_delete_registered", map[string]any{"runner_id": 99}},
		{"gitlab_runner_delete_by_token", map[string]any{"token": "del-token"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: tt.name, Arguments: tt.args})
			if callErr != nil {
				t.Fatalf("CallTool(%s) error: %v", tt.name, callErr)
			}
			if result == nil {
				t.Fatalf("expected non-nil result for declined confirmation on %s", tt.name)
			}
		})
	}
}

func runnerActionHandler() http.Handler {
	handler := http.NewServeMux()
	handler.HandleFunc("/api/v4/runners", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			testutil.RespondJSON(w, http.StatusOK, `[`+actionSpecRunnerJSON+`]`)
		case http.MethodPost:
			testutil.RespondJSON(w, http.StatusCreated, actionSpecRunnerJSON)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
	handler.HandleFunc("GET /api/v4/runners/10", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, actionSpecRunnerDetailsJSON)
	})
	handler.HandleFunc("PUT /api/v4/runners/10", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, actionSpecRunnerDetailsJSON)
	})
	handler.HandleFunc("DELETE /api/v4/runners/10", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("GET /api/v4/runners/10/jobs", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":100,"name":"build","status":"success","ref":"main","stage":"build","pipeline":{"id":50},"web_url":"https://example.com/jobs/100"}]`)
	})
	handler.HandleFunc("GET /api/v4/projects/42/runners", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+actionSpecRunnerJSON+`]`)
	})
	handler.HandleFunc("POST /api/v4/projects/42/runners", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, actionSpecRunnerJSON)
	})
	handler.HandleFunc("DELETE /api/v4/projects/42/runners/5", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("GET /api/v4/groups/7/runners", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+actionSpecRunnerJSON+`]`)
	})
	handler.HandleFunc("DELETE /api/v4/runners/99", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("POST /api/v4/runners/verify", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler.HandleFunc("POST /api/v4/runners/10/reset_authentication_token", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, actionSpecRunnerTokenJSON)
	})
	handler.HandleFunc("POST /api/v4/runners/reset_authentication_token", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, actionSpecRunnerTokenJSON)
	})
	handler.HandleFunc("GET /api/v4/runners/router/discovery", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"server_url":"wss://kas.example.com"}`)
	})
	handler.HandleFunc("GET /api/v4/runners/all", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+actionSpecRunnerJSON+`]`)
	})
	handler.HandleFunc("POST /api/v4/runners/reset_registration_token", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, actionSpecRunnerRegTokenJSON)
	})
	handler.HandleFunc("POST /api/v4/groups/42/runners/reset_registration_token", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, actionSpecRunnerRegTokenJSON)
	})
	handler.HandleFunc("POST /api/v4/projects/99/runners/reset_registration_token", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, actionSpecRunnerRegTokenJSON)
	})
	handler.HandleFunc("GET /api/v4/runners/10/managers", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":10,"system_id":"sys-01","version":"16.0","platform":"linux","architecture":"amd64","ip_address":"10.0.0.1","status":"online"}]`)
	})
	handler.HandleFunc("GET /api/v4/runners/10/projects", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, runnerProjectsAnswer)
	})
	return handler
}

func runnerSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		toolName := spec.IndividualTool.Name
		if toolName == "" {
			t.Fatalf("spec %s missing IndividualTool.Name", spec.Name)
		}
		if _, exists := byTool[toolName]; exists {
			t.Fatalf("duplicate individual tool %q", toolName)
		}
		byTool[toolName] = spec
	}
	return byTool
}
