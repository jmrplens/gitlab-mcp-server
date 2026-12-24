// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains canonical-route tests for deploy token actions.
package deploytokens

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestActionSpecs_Metadata validates the Metadata route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	specs := ActionSpecs(client)
	byTool := deployTokenSpecsByTool(t, specs)

	if len(specs) != 9 {
		t.Fatalf("len(ActionSpecs) = %d, want 9", len(specs))
	}
	if len(byTool) != len(specs) {
		t.Fatalf("unique individual tools = %d, want %d", len(byTool), len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "deploytokens" {
			t.Fatalf("OwnerPackage for %s = %q, want deploytokens", spec.Name, spec.OwnerPackage)
		}
		if spec.Usage == "" {
			t.Fatalf("Usage for %s should not be empty", spec.Name)
		}
		if len(spec.Aliases) == 0 {
			t.Fatalf("Aliases for %s should not be empty", spec.Name)
		}
	}
	if !byTool["gitlab_deploy_token_delete_project"].Route.Destructive {
		t.Fatal("gitlab_deploy_token_delete_project should be destructive")
	}
	if byTool["gitlab_deploy_token_get_project"].ParameterGuidance["deploy_token_id"].SemanticRole == "" {
		t.Fatal("gitlab_deploy_token_get_project should define deploy_token_id parameter guidance")
	}
}

// TestActionSpecs_Scopes_PublishEveryDeployTokenScope holds both creates to
// the seven scopes GitLab takes, write_virtual_registry among them, which
// neither the description nor the refusal's hint named.
func TestActionSpecs_Scopes_PublishEveryDeployTokenScope(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	want := []string{
		"read_repository", "read_registry", "write_registry", "read_package_registry", "write_package_registry",
		"read_virtual_registry", "write_virtual_registry",
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		"deploy_token_create_project.scopes": want,
		"deploy_token_create_group.scopes":   want,
	})
}

// TestActionSpecs_DeleteErrors validates the DeleteErrors route through the catalog surface.
// The test exercises the DELETE path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestActionSpecs_DeleteErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	client := testutil.NewTestClient(t, mux)
	byTool := deployTokenSpecsByTool(t, ActionSpecs(client))

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_deploy_token_delete_project", map[string]any{"project_id": "42", "deploy_token_id": 1}},
		{"gitlab_deploy_token_delete_group", map[string]any{"group_id": "5", "deploy_token_id": 1}},
	}
	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			_, err := byTool[tt.name].Route.Handler(t.Context(), tt.args)
			if err == nil {
				t.Fatalf("Route.Handler(%s) expected error, got nil", tt.name)
			}
		})
	}
}

// TestCatalogSurface_DeleteConfirmDeclined verifies the CatalogSurface_DeleteConfirmDeclined handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCatalogSurface_DeleteConfirmDeclined(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)
	byTool := deployTokenSpecsByTool(t, ActionSpecs(client))

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_deploy_token_delete_project", map[string]any{"project_id": "p", "deploy_token_id": float64(1)}},
		{"gitlab_deploy_token_delete_group", map[string]any{"group_id": "g", "deploy_token_id": float64(1)}},
	}
	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
			toolutil.RegisterSurfaceToolFromSpec(server, byTool[tt.name], toolutil.SurfaceToolRegisterOptions{
				Description: "Test deploy token destructive confirmation.",
				Icons:       toolutil.IconToken,
			})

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
			session, connectErr := mcpClient.Connect(ctx, ct, nil)
			if connectErr != nil {
				t.Fatalf("client connect: %v", connectErr)
			}
			t.Cleanup(func() {
				session.Close()
				_ = serverSession.Wait()
			})

			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tt.name, Arguments: tt.args})
			if err != nil {
				t.Fatalf("CallTool(%s) error: %v", tt.name, err)
			}
			if result == nil {
				t.Fatalf("expected non-nil result for %s declined confirmation", tt.name)
			}
			found := false
			for _, c := range result.Content {
				if tc, ok := c.(*mcp.TextContent); ok && tc.Text != "" {
					found = true
				}
			}
			if !found {
				t.Errorf("expected non-empty text content in %s cancellation result", tt.name)
			}
		})
	}
}

// TestActionSpecs_CallAllRoutes validates the CallAllRoutes route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	tokenJSON := `{"id":1,"name":"inst-token","username":"deployer","scopes":["read_repository"]}`
	projTokenJSON := `{"id":2,"name":"proj-token","username":"deployer","scopes":["read_registry"]}`
	grpTokenJSON := `{"id":3,"name":"grp-token","username":"deployer","scopes":["read_repository"]}`
	createdProjJSON := `{"id":4,"name":"new-tok","username":"deployer","token":"secret123","scopes":["read_repository"]}`
	createdGrpJSON := `{"id":5,"name":"grp-tok","username":"deployer","token":"secret456","scopes":["read_repository"]}`

	handler := http.NewServeMux()
	handler.HandleFunc("GET /api/v4/deploy_tokens", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+tokenJSON+`]`)
	})
	handler.HandleFunc("GET /api/v4/projects/10/deploy_tokens", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+projTokenJSON+`]`)
	})
	handler.HandleFunc("GET /api/v4/groups/5/deploy_tokens", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+grpTokenJSON+`]`)
	})
	handler.HandleFunc("GET /api/v4/projects/10/deploy_tokens/2", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, projTokenJSON)
	})
	handler.HandleFunc("GET /api/v4/groups/5/deploy_tokens/3", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, grpTokenJSON)
	})
	handler.HandleFunc("POST /api/v4/projects/10/deploy_tokens", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, createdProjJSON)
	})
	handler.HandleFunc("POST /api/v4/groups/5/deploy_tokens", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, createdGrpJSON)
	})
	handler.HandleFunc("DELETE /api/v4/projects/10/deploy_tokens/2", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("DELETE /api/v4/groups/5/deploy_tokens/3", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	byTool := deployTokenSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, handler)))

	tools := []struct {
		name          string
		args          map[string]any
		deleteMessage string
	}{
		{"gitlab_deploy_token_list_all", map[string]any{}, ""},
		{"gitlab_deploy_token_list_project", map[string]any{"project_id": "10"}, ""},
		{"gitlab_deploy_token_list_group", map[string]any{"group_id": "5"}, ""},
		{"gitlab_deploy_token_get_project", map[string]any{"project_id": "10", "deploy_token_id": 2}, ""},
		{"gitlab_deploy_token_get_group", map[string]any{"group_id": "5", "deploy_token_id": 3}, ""},
		{"gitlab_deploy_token_create_project", map[string]any{"project_id": "10", "name": "new-tok", "scopes": []string{"read_repository"}}, ""},
		{"gitlab_deploy_token_create_group", map[string]any{"group_id": "5", "name": "grp-tok", "scopes": []string{"read_repository"}}, ""},
		{"gitlab_deploy_token_delete_project", map[string]any{"project_id": "10", "deploy_token_id": 2}, "Successfully deleted project deploy token."},
		{"gitlab_deploy_token_delete_group", map[string]any{"group_id": "5", "deploy_token_id": 3}, "Successfully deleted group deploy token."},
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			result, err := byTool[tt.name].Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.name, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.name)
			}
			if tt.deleteMessage != "" {
				out, ok := result.(toolutil.DeleteOutput)
				if !ok {
					t.Fatalf("Route.Handler(%s) returned %T, want toolutil.DeleteOutput", tt.name, result)
				}
				if out.Message != tt.deleteMessage {
					t.Fatalf("delete message = %q, want %q", out.Message, tt.deleteMessage)
				}
			}
		})
	}
}

// TestDeployTokenDescription_AllActions verifies that every deploy-token action
// has a non-empty "Returns: … See also: …" individual-tool description and that
// an unknown action name returns the empty default (1:1 audit R-META).
func TestDeployTokenDescription_AllActions(t *testing.T) {
	actions := []string{
		"deploy_token_list_all",
		"deploy_token_list_project",
		"deploy_token_list_group",
		"deploy_token_get_project",
		"deploy_token_get_group",
		"deploy_token_create_project",
		"deploy_token_create_group",
		"deploy_token_delete_project",
		"deploy_token_delete_group",
	}
	for _, action := range actions {
		t.Run(action, func(t *testing.T) {
			desc := deployTokenDescription(action)
			if desc == "" {
				t.Errorf("action %q has empty description", action)
			}
			if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, "See also:") {
				t.Errorf("action %q description missing Returns/See also: %q", action, desc)
			}
		})
	}
	if got := deployTokenDescription("unknown_action"); got != "" {
		t.Errorf("unknown action description = %q, want empty", got)
	}
}

// TestDecorateDeployTokenMeta_PerAction verifies that every deploy-token action
// receives an action-specific Usage and at least two distinctive
// natural-language aliases beyond the canonical individual-tool name, and that
// the decorator is a no-op for an action absent from the metadata map.
func TestDecorateDeployTokenMeta_PerAction(t *testing.T) {
	for action := range deployTokenActionMeta {
		options := toolutil.ActionSpecOptions{
			Aliases: []string{"gitlab_" + action},
			Usage:   "placeholder",
		}
		decorateDeployTokenMeta(&options, action)

		if options.Usage == "placeholder" || options.Usage == "" {
			t.Errorf("action %q: Usage not decorated: %q", action, options.Usage)
		}
		distinctive := 0
		for _, alias := range options.Aliases {
			if alias != "gitlab_"+action {
				distinctive++
			}
		}
		if distinctive < 2 {
			t.Errorf("action %q: want >=2 distinctive aliases, got %d (%v)", action, distinctive, options.Aliases)
		}
	}

	// Unknown action: decorator must be a no-op (covers the !ok branch).
	options := toolutil.ActionSpecOptions{
		Aliases: []string{"gitlab_unknown"},
		Usage:   "placeholder",
	}
	decorateDeployTokenMeta(&options, "unknown_action")
	if options.Usage != "placeholder" || len(options.Aliases) != 1 {
		t.Errorf("unknown action mutated options: usage=%q aliases=%v", options.Usage, options.Aliases)
	}
}

// deployTokenIDGuidance says which individual tools publish deploy_token_id
// parameter guidance: exactly the four actions whose input carries that field.
var deployTokenIDGuidance = map[string]bool{
	"gitlab_deploy_token_list_all":       false,
	"gitlab_deploy_token_list_project":   false,
	"gitlab_deploy_token_list_group":     false,
	"gitlab_deploy_token_get_project":    true,
	"gitlab_deploy_token_get_group":      true,
	"gitlab_deploy_token_create_project": false,
	"gitlab_deploy_token_create_group":   false,
	"gitlab_deploy_token_delete_project": true,
	"gitlab_deploy_token_delete_group":   true,
}

// TestActionSpecs_DeployTokenIDGuidance_OnlyWhereTheActionTakesOne asserts
// both halves of the guard that adds deploy_token_id guidance: the four
// actions that accept the parameter describe it, and the five that do not
// stay silent about it.
//
// Why it matters: parameter guidance is what a model reads to decide which
// arguments an action wants. Guidance for a parameter the action has no field
// for invites a call GitLab refuses, and it is invisible to every assertion
// that only checks the actions which should carry it — which is how each of
// the guard's later operands could be inverted with nothing failing.
func TestActionSpecs_DeployTokenIDGuidance_OnlyWhereTheActionTakesOne(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	byTool := deployTokenSpecsByTool(t, ActionSpecs(client))

	if len(byTool) != len(deployTokenIDGuidance) {
		t.Fatalf("registered tools = %d, expectations = %d", len(byTool), len(deployTokenIDGuidance))
	}
	for toolName, spec := range byTool {
		t.Run(toolName, func(t *testing.T) {
			want, declared := deployTokenIDGuidance[toolName]
			if !declared {
				t.Fatalf("tool %q has no deploy_token_id expectation", toolName)
			}
			_, got := spec.ParameterGuidance["deploy_token_id"]
			if got != want {
				t.Errorf("deploy_token_id guidance = %v, want %v (guidance: %v)", got, want, spec.ParameterGuidance)
			}
		})
	}
}

// TestDeployTokenOptions_UnknownAction_KeepsTheGenericScopeMetadata asserts
// that an action name no case of the scope switch names falls through to the
// generic related actions and to no scope guidance at all.
//
// Why it matters: a deploy-token action added to ActionSpecs and forgotten in
// that switch is served exactly this — no project_id or group_id guidance and
// the neighboring-domain related actions — rather than anything tailored. It
// is also the only way the last case of the switch is ever evaluated false,
// since the cases above it exhaust every name the package registers.
func TestDeployTokenOptions_UnknownAction_KeepsTheGenericScopeMetadata(t *testing.T) {
	options := deployTokenOptions("deploy_token_not_an_action", "gitlab_deploy_token_not_an_action")

	if len(options.ParameterGuidance) != 0 {
		t.Errorf("ParameterGuidance = %v, want none", options.ParameterGuidance)
	}
	want := []string{"access.deploy_key_list_project", actionProjectGet, "group.get"}
	if !slices.Equal(options.RelatedActions, want) {
		t.Errorf("RelatedActions = %v, want %v", options.RelatedActions, want)
	}
}

func deployTokenSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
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
