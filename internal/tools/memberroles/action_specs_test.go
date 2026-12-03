// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains canonical-route tests for custom member role actions.
package memberroles

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	actionSpecRoleJSON     = `{"id":1,"name":"custom_role","base_access_level":30,"description":"A custom role"}`
	actionSpecRoleListJSON = `[{"id":1,"name":"custom_role","base_access_level":30}]`
)

// TestActionSpecs_CallAllRoutes exercises every member role tool through its canonical route.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	byTool := memberRoleSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, memberRolesActionHandler())))

	tests := []struct {
		tool string
		args map[string]any
	}{
		{"gitlab_list_instance_member_roles", map[string]any{}},
		{"gitlab_create_instance_member_role", map[string]any{"name": "r", "base_access_level": 30}},
		{"gitlab_delete_instance_member_role", map[string]any{"member_role_id": 1}},
		{"gitlab_list_group_member_roles", map[string]any{"group_id": "mygroup"}},
		{"gitlab_create_group_member_role", map[string]any{"group_id": "mygroup", "name": "r", "base_access_level": 30}},
		{"gitlab_delete_group_member_role", map[string]any{"group_id": "mygroup", "member_role_id": 1}},
		{"gitlab_member_role_list_admin", map[string]any{}},
		{"gitlab_member_role_create_admin", map[string]any{"name": "r", "read_admin_users": true}},
		{"gitlab_member_role_delete_admin", map[string]any{"member_role_id": 1}},
	}

	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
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

// TestActionSpecs_MutationErrors verifies delete routes propagate backend errors.
func TestActionSpecs_MutationErrors(t *testing.T) {
	byTool := memberRoleSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	}))))

	tests := []struct {
		tool string
		args map[string]any
	}{
		{"gitlab_delete_instance_member_role", map[string]any{"member_role_id": 1}},
		{"gitlab_delete_group_member_role", map[string]any{"group_id": "mygroup", "member_role_id": 1}},
		{"gitlab_member_role_delete_admin", map[string]any{"member_role_id": 1}},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			_, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err == nil {
				t.Fatal("expected route error")
			}
		})
	}
}

// TestActionSpecs_DeleteOutput verifies delete routes preserve their success messages.
func TestActionSpecs_DeleteOutput(t *testing.T) {
	byTool := memberRoleSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, memberRolesActionHandler())))

	tests := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"gitlab_delete_instance_member_role", map[string]any{"member_role_id": 1}, "Successfully deleted instance member role 1."},
		{"gitlab_delete_group_member_role", map[string]any{"group_id": "mygroup", "member_role_id": 1}, "Successfully deleted member role 1 from group mygroup."},
		{"gitlab_member_role_delete_admin", map[string]any{"member_role_id": 1}, "Successfully deleted admin role 1."},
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
				t.Fatalf("delete message = %q, want %q", out.Message, tt.want)
			}
		})
	}
}

// TestCatalogSurface_DeleteConfirmDeclined covers destructive confirmation when the user declines.
func TestCatalogSurface_DeleteConfirmDeclined(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	byTool := memberRoleSpecsByTool(t, ActionSpecs(client))

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	for _, toolName := range []string{"gitlab_delete_instance_member_role", "gitlab_delete_group_member_role", "gitlab_member_role_delete_admin"} {
		toolutil.RegisterSurfaceToolFromSpec(server, byTool[toolName], toolutil.SurfaceToolRegisterOptions{
			Description: "Test member role destructive confirmation.",
			Icons:       toolutil.IconSecurity,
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
		tool string
		args map[string]any
	}{
		{"gitlab_delete_instance_member_role", map[string]any{"member_role_id": float64(1)}},
		{"gitlab_delete_group_member_role", map[string]any{"group_id": "g", "member_role_id": float64(1)}},
		{"gitlab_member_role_delete_admin", map[string]any{"member_role_id": float64(1)}},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			result, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: tt.tool, Arguments: tt.args})
			if callErr != nil {
				t.Fatalf("CallTool(%s) error: %v", tt.tool, callErr)
			}
			if result == nil {
				t.Fatalf("expected non-nil result for %s declined confirmation", tt.tool)
			}
			foundText := false
			for _, content := range result.Content {
				if text, ok := content.(*mcp.TextContent); ok && text.Text != "" {
					foundText = true
				}
			}
			if !foundText {
				t.Errorf("expected non-empty text content in %s cancellation result", tt.tool)
			}
		})
	}
}

// TestMemberRoleOptions_UnknownActionKeepsGenericDefaults verifies that an
// action name with no entry in memberRoleActionMeta falls through to the
// generic catalog defaults (no panic, generic Usage, single alias).
func TestMemberRoleOptions_UnknownActionKeepsGenericDefaults(t *testing.T) {
	opts := memberRoleOptions("nonexistent_action", "gitlab_unknown_member_role")
	if opts.Usage != "Use to execute memberroles domain action." {
		t.Fatalf("Usage = %q, want generic default", opts.Usage)
	}
	if len(opts.Aliases) != 1 || opts.Aliases[0] != "gitlab_unknown_member_role" {
		t.Fatalf("Aliases = %v, want only the individual tool name", opts.Aliases)
	}
	if len(opts.RelatedActions) != 0 {
		t.Fatalf("RelatedActions = %v, want none", opts.RelatedActions)
	}
	if len(opts.ParameterGuidance) != 0 {
		t.Fatalf("ParameterGuidance = %v, want none", opts.ParameterGuidance)
	}
	if opts.IndividualTool.Description != "" {
		t.Fatalf("Description = %q, want empty", opts.IndividualTool.Description)
	}
}

// TestMemberRoleOptions_AnEntryReplacesOnlyWhatItFills verifies a metadata
// entry whose fields are all empty leaves the generic Usage and alias the
// catalog defaults set, which an unconditional copy would blank, and that an
// entry filling every field replaces each of them. The entry is added under a
// name no action has and removed afterwards.
func TestMemberRoleOptions_AnEntryReplacesOnlyWhatItFills(t *testing.T) {
	const name = "test_only_action"
	t.Cleanup(func() { delete(memberRoleActionMeta, name) })

	memberRoleActionMeta[name] = memberRoleActionMetaEntry{}
	empty := memberRoleOptions(name, "gitlab_test_only")
	if empty.Usage != "Use to execute memberroles domain action." || len(empty.Aliases) != 1 || empty.Aliases[0] != "gitlab_test_only" {
		t.Errorf("an empty entry gave Usage %q and Aliases %v, want the generic defaults", empty.Usage, empty.Aliases)
	}

	guidance := map[string]toolutil.ParameterGuidance{"name": {ValueSource: "typed by the caller"}}
	memberRoleActionMeta[name] = memberRoleActionMetaEntry{
		usage: "Does the test thing.", aliases: []string{"test alias"}, related: []string{actionMRListGroup},
		guidance: guidance, description: "Tests things.",
	}
	full := memberRoleOptions(name, "gitlab_test_only")
	if full.Usage != "Does the test thing." || len(full.Aliases) != 1 || full.Aliases[0] != "test alias" ||
		len(full.RelatedActions) != 1 || full.RelatedActions[0] != actionMRListGroup ||
		full.ParameterGuidance["name"].ValueSource != "typed by the caller" || full.IndividualTool.Description != "Tests things." {
		t.Errorf("a full entry gave %+v, want every field it fills", full)
	}
}

// TestMemberRoleActionMeta_AllActionsHaveRichMetadata verifies every canonical
// member role action carries non-generic Usage, natural-language Aliases, and a
// "Returns: … See also: …" individual-tool description (1:1 audit R-META).
func TestMemberRoleActionMeta_AllActionsHaveRichMetadata(t *testing.T) {
	specs := ActionSpecs(testutil.NewTestClient(t, memberRolesActionHandler()))
	for _, spec := range specs {
		t.Run(spec.IndividualTool.Name, func(t *testing.T) {
			if spec.Usage == "" || spec.Usage == "Use to execute memberroles domain action." {
				t.Errorf("Usage = %q, want action-specific text", spec.Usage)
			}
			hasNLAlias := false
			for _, a := range spec.Aliases {
				if !strings.HasPrefix(a, "gitlab_") {
					hasNLAlias = true
					break
				}
			}
			if !hasNLAlias {
				t.Errorf("Aliases = %v, want at least one natural-language alias", spec.Aliases)
			}
			if !strings.Contains(spec.IndividualTool.Description, "Returns:") || !strings.Contains(spec.IndividualTool.Description, "See also:") {
				t.Errorf("Description = %q, want Returns:/See also: structure", spec.IndividualTool.Description)
			}
			if len(spec.RelatedActions) == 0 {
				t.Errorf("RelatedActions empty for %s", spec.IndividualTool.Name)
			}
		})
	}
}

func memberRolesActionHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case r.Method == http.MethodGet && (path == "/api/v4/member_roles" || path == "/api/v4/admin_member_roles" || strings.Contains(path, "/groups/") && strings.HasSuffix(path, "/member_roles")):
			testutil.RespondJSON(w, http.StatusOK, actionSpecRoleListJSON)
		case r.Method == http.MethodPost:
			testutil.RespondJSON(w, http.StatusCreated, actionSpecRoleJSON)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
}

func memberRoleSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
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
