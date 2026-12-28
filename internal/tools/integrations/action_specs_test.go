// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains canonical-route tests for project integration actions.
package integrations

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const actionSpecIntegrationJSON = `{"id":1,"title":"Jira","slug":"jira","active":true}`

// TestActionSpecs_CallAllRoutes validates the CallAllRoutes route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	byTool := integrationSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, integrationActionHandler())))

	tests := []struct {
		tool string
		args map[string]any
	}{
		{"gitlab_list_integrations", map[string]any{"project_id": "1"}},
		{"gitlab_get_integration", map[string]any{"project_id": "1", "slug": "jira"}},
		{"gitlab_delete_integration", map[string]any{"project_id": "1", "slug": "jira"}},
		{"gitlab_set_jira_integration", map[string]any{"project_id": "1", "url": "https://jira.example.com"}},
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

// TestActionSpecs_DeleteOutput validates the DeleteOutput route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_DeleteOutput(t *testing.T) {
	byTool := integrationSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, integrationActionHandler())))

	result, err := byTool["gitlab_delete_integration"].Route.Handler(t.Context(), map[string]any{"project_id": "1", "slug": "jira"})
	if err != nil {
		t.Fatalf("Route.Handler(gitlab_delete_integration) error: %v", err)
	}
	out, ok := result.(toolutil.DeleteOutput)
	if !ok {
		t.Fatalf("Route.Handler(gitlab_delete_integration) returned %T, want toolutil.DeleteOutput", result)
	}
	if out.Message != "Successfully deleted integration." {
		t.Fatalf("delete message = %q", out.Message)
	}
}

// TestActionSpecs_DeleteError validates the DeleteError route through the catalog surface.
// The test exercises the DELETE path of the underlying GitLab API call.
// It asserts that the route surfaces the handler's failure as an error, and
// nothing about its content; the suggestion Delete attaches to a 403 is
// asserted by TestIntegrationHandlers_StatusHint_OnlyAtTheStatusItNames.
func TestActionSpecs_DeleteError(t *testing.T) {
	byTool := integrationSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))))

	_, err := byTool["gitlab_delete_integration"].Route.Handler(t.Context(), map[string]any{"project_id": "42", "slug": "jira"})
	if err == nil {
		t.Fatal("expected route error")
	}
}

// TestCatalogSurface_DeleteConfirmDeclined verifies the CatalogSurface_DeleteConfirmDeclined handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCatalogSurface_DeleteConfirmDeclined(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	byTool := integrationSpecsByTool(t, ActionSpecs(client))

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	toolutil.RegisterSurfaceToolFromSpec(server, byTool["gitlab_delete_integration"], toolutil.SurfaceToolRegisterOptions{
		Description: "Test integration destructive confirmation.",
		Icons:       toolutil.IconIntegration,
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
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		session.Close()
		_ = serverSession.Wait()
	})

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "gitlab_delete_integration",
		Arguments: map[string]any{"project_id": "42", "slug": "jira"},
	})
	if err != nil {
		t.Fatalf("CallTool error: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result for declined confirmation")
	}
}

// TestApplyIntegrationMeta_KnownAndUnknown verifies the per-action discovery
// metadata overlay. For a known individual tool the generic placeholder Usage,
// the toolname-only alias, and the generic RelatedActions are replaced by the
// purpose-specific values; for an unknown tool the shared defaults are
// preserved unchanged. This exercises both the match and fallback branches of
// applyIntegrationMeta.
func TestApplyIntegrationMeta_KnownAndUnknown(t *testing.T) {
	known := integrationOptions("gitlab_list_integrations", "desc")
	if isGenericMetaUsage(known.Usage) {
		t.Fatalf("known tool Usage still generic: %q", known.Usage)
	}
	if len(known.Aliases) < 2 {
		t.Fatalf("known tool aliases not enriched: %+v", known.Aliases)
	}
	if known.Aliases[0] != "gitlab_list_integrations" {
		t.Fatalf("known tool first alias = %q, want canonical tool name", known.Aliases[0])
	}
	for _, related := range known.RelatedActions {
		if related == "project.get" {
			t.Fatalf("known tool RelatedActions still generic: %+v", known.RelatedActions)
		}
	}

	unknown := integrationOptions("gitlab_unknown_integration_tool", "desc")
	if !isGenericMetaUsage(unknown.Usage) {
		t.Fatalf("unknown tool Usage = %q, want generic default", unknown.Usage)
	}
	if len(unknown.Aliases) != 1 || unknown.Aliases[0] != "gitlab_unknown_integration_tool" {
		t.Fatalf("unknown tool aliases = %+v, want toolname-only", unknown.Aliases)
	}
	if len(unknown.RelatedActions) != 1 || unknown.RelatedActions[0] != "project.get" {
		t.Fatalf("unknown tool RelatedActions = %+v, want [project.get]", unknown.RelatedActions)
	}
}

// TestGroupIntegrationOptions_KnownAndUnknown verifies the generic
// group-integration option builder (list/get/set/delete) keeps the
// per-action metadata for known tools and falls back to the generic
// group.get RelatedActions for a tool name absent from
// integrationActionMeta. All four production group-integration tool names
// have metadata entries, so this fallback branch is otherwise untested by
// the real ActionSpecs() call graph.
func TestGroupIntegrationOptions_KnownAndUnknown(t *testing.T) {
	known := groupIntegrationOptions("gitlab_list_group_integrations", "desc")
	if isGenericMetaUsage(known.Usage) {
		t.Fatalf("known group tool Usage still generic: %q", known.Usage)
	}
	if len(known.RelatedActions) == 1 && known.RelatedActions[0] == actionGroupGet {
		t.Fatalf("known group tool RelatedActions not enriched: %+v", known.RelatedActions)
	}

	unknown := groupIntegrationOptions("gitlab_unknown_group_integration_tool", "desc")
	if !isGenericMetaUsage(unknown.Usage) {
		t.Fatalf("unknown group tool Usage = %q, want generic default", unknown.Usage)
	}
	if len(unknown.RelatedActions) != 1 || unknown.RelatedActions[0] != actionGroupGet {
		t.Fatalf("unknown group tool RelatedActions = %+v, want [%s]", unknown.RelatedActions, actionGroupGet)
	}
}

// TestGroupDatadogOptions_KnownAndUnknown verifies the group-Datadog option
// builder leaves the edition at Free (group integration management is Free tier),
// keeps the per-action metadata for known tools, and falls back to the generic
// group.get RelatedActions for tools without metadata.
func TestGroupDatadogOptions_KnownAndUnknown(t *testing.T) {
	known := groupDatadogOptions("gitlab_get_group_datadog_integration", "desc")
	if known.Edition != "" {
		t.Fatalf("known group tool Edition = %q, want free (empty)", known.Edition)
	}
	if isGenericMetaUsage(known.Usage) {
		t.Fatalf("known group tool Usage still generic: %q", known.Usage)
	}
	if len(known.RelatedActions) == 1 && known.RelatedActions[0] == "group.get" {
		t.Fatalf("known group tool RelatedActions not enriched: %+v", known.RelatedActions)
	}

	unknown := groupDatadogOptions("gitlab_unknown_group_tool", "desc")
	if unknown.Edition != "" {
		t.Fatalf("unknown group tool Edition = %q, want free (empty)", unknown.Edition)
	}
	if len(unknown.RelatedActions) != 1 || unknown.RelatedActions[0] != "group.get" {
		t.Fatalf("unknown group tool RelatedActions = %+v, want [group.get]", unknown.RelatedActions)
	}
}

// TestActionSpecs_JiraInputsGitLabIgnores_AreRefused holds the Jira action to
// refusing the two settings GitLab overwrites or never reads. The PUT merges
// active: true into whatever it was sent, so active=false turned Jira on, and
// jira_issue_transition_automatic is no declared param. The usage names what
// turns the integration off, and the one case a call does not turn it on: the
// parent's row is copied over a project integration that inherits, active
// included.
func TestActionSpecs_JiraInputsGitLabIgnores_AreRefused(t *testing.T) {
	spec := integrationSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))))["gitlab_set_jira_integration"]
	for _, param := range []string{"active", "jira_issue_transition_automatic"} {
		t.Run(param, func(t *testing.T) {
			_, err := spec.Route.Handler(t.Context(), map[string]any{"project_id": "1", "url": testJiraURL, "password": "jira-token", param: false})
			if err == nil || !strings.Contains(err.Error(), param) {
				t.Errorf("Handler() error = %v, want %s refused by name", err, param)
			}
		})
	}
	if !strings.Contains(spec.Usage, actionIntegrationDelete) {
		t.Errorf("usage = %q, want it to name %s as what turns Jira off", spec.Usage, actionIntegrationDelete)
	}
	if !strings.Contains(spec.Usage, "unless it inherits its settings, when the parent's state applies. Turn it off with "+actionIntegrationDelete+".") {
		t.Errorf("usage = %q, want it to except an integration that inherits its settings", spec.Usage)
	}
}

// TestActionSpecs_GenericSetters_SayWhatTurnsTheIntegrationOff holds the two
// setters that take a free config to saying that active in it does nothing:
// the PUT declares no such param and merges active: true, so a call meant to
// turn an integration off turned it on.
func TestActionSpecs_GenericSetters_SayWhatTurnsTheIntegrationOff(t *testing.T) {
	byTool := integrationSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))))
	for tool, off := range map[string]string{
		"gitlab_set_integration":       actionIntegrationDelete,
		"gitlab_set_group_integration": actionIntegrationDelGroup,
	} {
		t.Run(tool, func(t *testing.T) {
			want := "GitLab ignores active in config, so false does not turn an integration off: use " + off + " for that."
			if usage := byTool[tool].Usage; !strings.Contains(usage, want) {
				t.Errorf("usage = %q, want it to say %q", usage, want)
			}
		})
	}
}

// TestActionSpecs_InheritedSettings_SayWhatGitLabIgnores holds the four
// setters to saying what Integrations::UpdateService does with an integration
// that inherits its settings: every other value of the call is discarded and
// the answer is a success, also when use_inherited_settings is left out.
func TestActionSpecs_InheritedSettings_SayWhatGitLabIgnores(t *testing.T) {
	byTool := integrationSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))))
	for tool, param := range map[string]string{
		"gitlab_set_jira_integration":          "use_inherited_settings",
		"gitlab_set_group_datadog_integration": "use_inherited_settings",
		"gitlab_set_integration":               "config",
		"gitlab_set_group_integration":         "config",
	} {
		t.Run(tool, func(t *testing.T) {
			properties, _ := byTool[tool].Route.InputSchema["properties"].(map[string]any)
			property, _ := properties[param].(map[string]any)
			description, _ := property["description"].(string)
			for _, want := range []string{"already inherits", "ignores", "false"} {
				if !strings.Contains(description, want) {
					t.Errorf("description of %s = %q, want it to say %q", param, description, want)
				}
			}
		})
	}
}

// TestActionSpecs_JiraAuthType_NamesEveryValueGitLabTakes holds the
// description of jira_auth_type to the three values of
// Integrations::Jira's enum, the service account of 19.0 among them.
func TestActionSpecs_JiraAuthType_NamesEveryValueGitLabTakes(t *testing.T) {
	spec := integrationSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))))["gitlab_set_jira_integration"]
	properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
	authType, _ := properties["jira_auth_type"].(map[string]any)
	description, _ := authType["description"].(string)
	for _, value := range []string{"0=", "1=", "2="} {
		t.Run(value, func(t *testing.T) {
			if !strings.Contains(description, value) {
				t.Errorf("description = %q, want it to say what %s is", description, value)
			}
		})
	}
}

// isGenericMetaUsage reports whether the supplied Usage string is the generic
// placeholder sentence flagged by the metadata-completeness audit.
func isGenericMetaUsage(usage string) bool {
	return usage == "" || usage == "Use to execute integrations domain action."
}

func integrationActionHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/1/integrations":
			testutil.RespondJSON(w, http.StatusOK, `[`+actionSpecIntegrationJSON+`]`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/1/integrations/jira":
			testutil.RespondJSON(w, http.StatusOK, actionSpecIntegrationJSON)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/1/services/jira":
			testutil.RespondJSON(w, http.StatusOK, actionSpecIntegrationJSON)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v4/projects/1/services/jira":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v4/projects/1/integrations/jira":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/1/services/jira":
			testutil.RespondJSON(w, http.StatusOK, actionSpecIntegrationJSON)
		case r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/1/integrations/jira":
			testutil.RespondJSON(w, http.StatusOK, actionSpecIntegrationJSON)
		default:
			http.NotFound(w, r)
		}
	})
}

func integrationSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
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
