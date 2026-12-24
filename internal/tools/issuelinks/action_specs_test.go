// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains canonical-route tests for issue link actions.
package issuelinks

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

// TestActionSpecs_LinkType_PublishesTheThreeRelations holds the link a create
// makes to the relations GitLab has between two issues.
func TestActionSpecs_LinkType_PublishesTheThreeRelations(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{"link_create.link_type": {"relates_to", "blocks", "is_blocked_by"}})
}

// TestActionSpecs_CallAllRoutes exercises every issue link tool through its canonical route.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	byTool := issueLinkSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, issueLinksActionHandler())))

	tests := []struct {
		tool string
		args map[string]any
	}{
		{"gitlab_issue_link_list", map[string]any{"project_id": "42", "issue_iid": 10}},
		{"gitlab_issue_link_get", map[string]any{"project_id": "42", "issue_iid": 10, "issue_link_id": 99}},
		{"gitlab_issue_link_create", map[string]any{"project_id": "42", "issue_iid": 10, "target_project_id": "42", "target_issue_iid": "20", "link_type": "relates_to"}},
		{"gitlab_issue_link_delete", map[string]any{"project_id": "42", "issue_iid": 10, "issue_link_id": 99}},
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

// TestActionSpecs_ErrorPaths verifies canonical routes propagate backend errors.
func TestActionSpecs_ErrorPaths(t *testing.T) {
	byTool := issueLinkSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))))

	tests := []struct {
		tool string
		args map[string]any
	}{
		{"gitlab_issue_link_list", map[string]any{"project_id": "1", "issue_iid": 1}},
		{"gitlab_issue_link_get", map[string]any{"project_id": "1", "issue_iid": 1, "issue_link_id": 1}},
		{"gitlab_issue_link_create", map[string]any{"project_id": "1", "issue_iid": 1, "target_project_id": "2", "target_issue_iid": 3}},
		{"gitlab_issue_link_delete", map[string]any{"project_id": "1", "issue_iid": 1, "issue_link_id": 1}},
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

// TestActionSpecs_GetNotFound verifies the get route reports missing links as errors.
func TestActionSpecs_GetNotFound(t *testing.T) {
	byTool := issueLinkSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))))

	_, err := byTool["gitlab_issue_link_get"].Route.Handler(t.Context(), map[string]any{
		"project_id": "42", "issue_iid": 1, "issue_link_id": 999,
	})
	if err == nil {
		t.Fatal("expected route error for missing issue link")
	}
}

// TestActionSpecs_DeleteOutput verifies the delete route preserves its success message.
func TestActionSpecs_DeleteOutput(t *testing.T) {
	byTool := issueLinkSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, issueLinksActionHandler())))

	result, err := byTool["gitlab_issue_link_delete"].Route.Handler(t.Context(), map[string]any{
		"project_id": "42", "issue_iid": 10, "issue_link_id": 99,
	})
	if err != nil {
		t.Fatalf("Route.Handler(gitlab_issue_link_delete) error: %v", err)
	}
	out, ok := result.(toolutil.DeleteOutput)
	if !ok {
		t.Fatalf("Route.Handler(gitlab_issue_link_delete) returned %T, want toolutil.DeleteOutput", result)
	}
	if out.Message != "Successfully deleted issue link." {
		t.Fatalf("delete message = %q", out.Message)
	}
}

// TestCatalogSurface_DeleteConfirmDeclined covers destructive confirmation when the user declines.
func TestCatalogSurface_DeleteConfirmDeclined(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	byTool := issueLinkSpecsByTool(t, ActionSpecs(client))

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	toolutil.RegisterSurfaceToolFromSpec(server, byTool["gitlab_issue_link_delete"], toolutil.SurfaceToolRegisterOptions{
		Description: "Test issue link destructive confirmation.",
		Icons:       toolutil.IconLink,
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
		Name:      "gitlab_issue_link_delete",
		Arguments: map[string]any{"project_id": "42", "issue_iid": 1, "issue_link_id": 1},
	})
	if err != nil {
		t.Fatalf("CallTool error: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result for declined confirmation")
	}
}

// TestActionSpecs_Metadata verifies the 1:1 R-META metadata: action-specific
// Usage (no generic placeholder), natural-language aliases, canonical
// RelatedActions cross-links, ParameterGuidance, and IndividualTool.Description
// with "Returns:" / "See also:" guidance for every issue link tool.
// assertIssueLinkSpecMetadata checks one spec for the metadata every issue
// link tool must carry: a specific Usage, natural-language aliases, a
// RelatedActions cross-link to issue.get, parameter guidance, and the
// Returns/See also description.
func assertIssueLinkSpecMetadata(t *testing.T, tool string, spec toolutil.ActionSpec) {
	t.Helper()
	if spec.Usage == "" || strings.Contains(spec.Usage, "domain action") {
		t.Errorf("%s: generic or empty Usage: %q", tool, spec.Usage)
	}
	// Must have at least one natural-language alias beyond the canonical name.
	if len(spec.Aliases) < 2 {
		t.Errorf("%s: missing natural-language aliases: %v", tool, spec.Aliases)
	}
	if len(spec.RelatedActions) == 0 {
		t.Errorf("%s: missing RelatedActions", tool)
	}
	if !slices.Contains(spec.RelatedActions, actionIssueGet) {
		t.Errorf("%s: RelatedActions should cross-link %q: %v", tool, actionIssueGet, spec.RelatedActions)
	}
	if len(spec.ParameterGuidance) == 0 {
		t.Errorf("%s: missing ParameterGuidance", tool)
	}
	desc := spec.IndividualTool.Description
	if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, "See also:") {
		t.Errorf("%s: IndividualTool.Description missing Returns/See also: %q", tool, desc)
	}
}

func TestActionSpecs_Metadata(t *testing.T) {
	byTool := issueLinkSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, issueLinksActionHandler())))

	for _, tool := range []string{
		"gitlab_issue_link_list", "gitlab_issue_link_get",
		"gitlab_issue_link_create", "gitlab_issue_link_delete",
	} {
		t.Run(tool, func(t *testing.T) {
			assertIssueLinkSpecMetadata(t, tool, byTool[tool])
		})
	}
}

func issueLinksActionHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case r.Method == http.MethodGet && path == pathIssueLinks:
			testutil.RespondJSON(w, http.StatusOK, issueRelationJSON)
		case r.Method == http.MethodGet && path == pathIssueLink99:
			testutil.RespondJSON(w, http.StatusOK, issueLinkJSON)
		case r.Method == http.MethodPost && path == pathIssueLinks:
			testutil.RespondJSON(w, http.StatusCreated, issueLinkJSON)
		case r.Method == http.MethodDelete && path == pathIssueLink99:
			testutil.RespondJSON(w, http.StatusOK, issueLinkJSON)
		default:
			http.NotFound(w, r)
		}
	})
}

func issueLinkSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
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
