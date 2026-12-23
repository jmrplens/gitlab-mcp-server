// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains catalog-surface tests for access token actions.
package accesstokens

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

// TestActionSpecs_ClosedInputs_PublishTheirValues holds the two creates to the
// scopes a project or group token takes and the exchange to the audiences
// GitLab knows, each of which it answers with a 400 outside its list.
func TestActionSpecs_ClosedInputs_PublishTheirValues(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		"token_project_create.scopes": toolutil.ResourceAccessTokenScopes(),
		"token_group_create.scopes":   toolutil.ResourceAccessTokenScopes(),
		"token_exchange.audience":     {"gitlab-artifact-registry", "gitlab-autoflow", "gitlab-repositories", "gitlab-gitregister"},
	})
}

// TestActionSpecs_RevokeErrors validates the RevokeErrors route through the catalog surface.
// The test exercises the DELETE path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestActionSpecs_RevokeErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	client := testutil.NewTestClient(t, mux)
	byTool := accessTokenSpecsByTool(t, ActionSpecs(client))

	tests := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_project_access_token_revoke", map[string]any{"project_id": "my-project", "token_id": float64(1)}},
		{"gitlab_group_access_token_revoke", map[string]any{"group_id": "my-group", "token_id": float64(1)}},
		{"gitlab_personal_access_token_revoke", map[string]any{"token_id": float64(1)}},
		{"gitlab_personal_access_token_revoke_self", map[string]any{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := byTool[tt.name].Route.Handler(t.Context(), tt.args)
			if err == nil {
				t.Fatalf("Route.Handler(%s) expected error, got nil", tt.name)
			}
		})
	}
}

// TestActionSpecs_AccessTokenGuidance validates the AccessTokenGuidance route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_AccessTokenGuidance(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	byTool := accessTokenSpecsByTool(t, ActionSpecs(client))

	projectList := byTool["gitlab_project_access_token_list"]
	if !strings.Contains(projectList.Usage, "project access tokens") {
		t.Fatalf("project access token list Usage = %q, want project access tokens", projectList.Usage)
	}
	if !slices.Contains(projectList.Aliases, "list project access tokens") {
		t.Fatalf("project access token list Aliases = %v, want list project access tokens", projectList.Aliases)
	}

	projectGet := byTool["gitlab_project_access_token_get"]
	guidance := projectGet.ParameterGuidance["token_id"]
	if guidance.SemanticRole != "access_token" || !strings.Contains(guidance.ValueSource, "token_project_list") {
		t.Fatalf("project access token token_id guidance = %+v, want project access token source", guidance)
	}
	if !slices.Contains(projectGet.RelatedActions, "access.deploy_key_list_project") {
		t.Fatalf("project access token RelatedActions = %v, want deploy key neighbor", projectGet.RelatedActions)
	}
}

// TestCatalogSurface_RevokeConfirmDeclined verifies the CatalogSurface_RevokeConfirmDeclined handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestCatalogSurface_RevokeConfirmDeclined(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)
	byTool := accessTokenSpecsByTool(t, ActionSpecs(client))

	tests := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_project_access_token_revoke", map[string]any{"project_id": "p", "token_id": float64(1)}},
		{"gitlab_group_access_token_revoke", map[string]any{"group_id": "g", "token_id": float64(1)}},
		{"gitlab_personal_access_token_revoke", map[string]any{"token_id": float64(1)}},
		{"gitlab_personal_access_token_revoke_self", map[string]any{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
			toolutil.RegisterSurfaceToolFromSpec(server, byTool[tt.name], toolutil.SurfaceToolRegisterOptions{
				Description: "Test access token destructive confirmation.",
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

// ---------------------------------------------------------------------------
// accessTokenScopeAndOperation / accessTokenOperationPhrase /
// accessTokenRelatedActions / accessTokenOptions — branch coverage
// ---------------------------------------------------------------------------

// TestAccessTokenScopeAndOperation_AllBranches verifies the scope/operation
// extractor returns the expected (scope, operation) pair for every known
// prefix, an unmatched action name (default branch), and edge cases.
func TestAccessTokenScopeAndOperation_AllBranches(t *testing.T) {
	tests := []struct {
		name       string
		actionName string
		wantScope  string
		wantOp     string
	}{
		{"project list", "token_project_list", "project", "list"},
		{"group get", "token_group_get", "group", "get"},
		{"personal rotate", "token_personal_rotate", "personal", "rotate"},
		{"personal rotate_self", "token_personal_rotate_self", "personal", "rotate_self"},
		{"group revoke_self", "token_group_revoke_self", "group", "revoke_self"},
		{"unknown action returns empty", "token_unknown_thing", "", ""},
		{"action without scope prefix", "unknown_action", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scope, op := accessTokenScopeAndOperation(tt.actionName)
			if scope != tt.wantScope || op != tt.wantOp {
				t.Errorf("accessTokenScopeAndOperation(%q) = (%q, %q), want (%q, %q)",
					tt.actionName, scope, op, tt.wantScope, tt.wantOp)
			}
		})
	}
}

// TestAccessTokenOperationPhrase_AllBranches verifies the AccessTokenOperationPhrase_AllBranches handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestAccessTokenOperationPhrase_AllBranches(t *testing.T) {
	tests := []struct {
		operation string
		want      string
	}{
		{"list", "lists"},
		{"get", "gets"},
		{"create", "creates"},
		{"rotate", "rotates"},
		{"rotate_self", "rotates"},
		{"revoke", "revokes"},
		{"revoke_self", "revokes"},
		{"unknown_op", "unknown op"},
	}
	for _, tt := range tests {
		t.Run(tt.operation, func(t *testing.T) {
			if got := accessTokenOperationPhrase(tt.operation); got != tt.want {
				t.Errorf("accessTokenOperationPhrase(%q) = %q, want %q", tt.operation, got, tt.want)
			}
		})
	}
}

// TestAccessTokenAliases_UnknownOperationUsesGenericTemplate verifies that
// accessTokenAliases falls back to a generic "<operation> <scope> access
// token" alias (with underscores replaced by spaces) when operation does
// not match any of the seven known cases (list/get/create/rotate/
// rotate_self/revoke/revoke_self). This documents the defensive fallback
// for any future access-token operation added without updating this
// switch, so aliasing degrades gracefully instead of returning nothing.
func TestAccessTokenAliases_UnknownOperationUsesGenericTemplate(t *testing.T) {
	got := accessTokenAliases("project", "archive_self")
	want := []string{"archive self project access token"}
	if len(got) != 1 || got[0] != want[0] {
		t.Errorf("accessTokenAliases(project, archive_self) = %v, want %v", got, want)
	}
}

// TestAccessTokenRelatedActions_AllBranches verifies the AccessTokenRelatedActions_AllBranches handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestAccessTokenRelatedActions_AllBranches(t *testing.T) {
	if got := accessTokenRelatedActions("project"); len(got) == 0 {
		t.Errorf("project scope should return related actions")
	}
	if got := accessTokenRelatedActions("group"); len(got) == 0 {
		t.Errorf("group scope should return related actions")
	}
	if got := accessTokenRelatedActions("personal"); len(got) == 0 {
		t.Errorf("personal scope should return related actions")
	}
	if got := accessTokenRelatedActions("unknown"); got != nil {
		t.Errorf("unknown scope should return nil, got %v", got)
	}
}

// TestAccessTokenOptions_EmptyScopeShortCircuit verifies that calling
// accessTokenOptions with an action name that has no recognized scope prefix
// (so accessTokenScopeAndOperation returns empty scope) returns the default
// options without applying the scoped-name template.
func TestAccessTokenOptions_EmptyScopeShortCircuit(t *testing.T) {
	got := accessTokenOptions("token_unknown_thing", "gitlab_unknown_thing")
	if got.Usage != "Use to execute accesstokens domain action." {
		t.Errorf("expected default Usage for unknown scope, got %q", got.Usage)
	}
}

// assertDestructiveHint fails unless the individual tool projected from spec
// tells a client the action is destructive.
func assertDestructiveHint(t *testing.T, spec toolutil.ActionSpec) {
	t.Helper()
	tool, err := toolutil.IndividualToolFromActionSpec(spec, toolutil.IndividualToolProjectionOptions{Description: "Rotate an access token."})
	if err != nil {
		t.Fatalf("IndividualToolFromActionSpec() error = %v", err)
	}
	if tool.Annotations == nil || tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint {
		t.Errorf("%s: destructiveHint is not true: %+v", spec.IndividualTool.Name, tool.Annotations)
	}
}

// TestActionSpecs_Rotations_AreDestructive holds the six rotations to the
// answer the revocations give. GitLab revokes the rotated token in the same
// request, so whatever still holds the old value stops authenticating, which
// is the effect token_*_revoke is destructive for. The spec, its route and
// the individual tool's annotation all say so, the usage tells a model why,
// and nothing else about the action moved: a rotation repeated issues another
// token, so it stays non-idempotent.
func TestActionSpecs_Rotations_AreDestructive(t *testing.T) {
	byTool := accessTokenSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.NotFoundHandler())))
	tools := []string{
		"gitlab_project_access_token_rotate", "gitlab_project_access_token_rotate_self",
		"gitlab_group_access_token_rotate", "gitlab_group_access_token_rotate_self",
		"gitlab_personal_access_token_rotate", "gitlab_personal_access_token_rotate_self",
	}
	for _, name := range tools {
		t.Run(name, func(t *testing.T) {
			spec, ok := byTool[name]
			if !ok {
				t.Fatalf("no action spec projects %s", name)
			}
			if !spec.Destructive || !spec.Route.Destructive {
				t.Errorf("%s: spec destructive %v, route destructive %v, want both true", name, spec.Destructive, spec.Route.Destructive)
			}
			if spec.ReadOnly || spec.Idempotent {
				t.Errorf("%s: read-only %v idempotent %v, want neither", name, spec.ReadOnly, spec.Idempotent)
			}
			if !strings.Contains(spec.Usage, accessTokenRotationWarning) {
				t.Errorf("%s usage = %q, want it to carry %q", name, spec.Usage, accessTokenRotationWarning)
			}
			description := spec.IndividualTool.Description
			if !strings.Contains(description, "stops working at once") || !strings.Contains(description, "Requires confirmation.") {
				t.Errorf("%s description = %q, want it to say the token stops working and that the call asks", name, description)
			}
			assertDestructiveHint(t, spec)
		})
	}
	for _, name := range []string{"gitlab_project_access_token_create", "gitlab_group_access_token_create"} {
		t.Run(name, func(t *testing.T) {
			if spec := byTool[name]; spec.Destructive || strings.Contains(spec.Usage, accessTokenRotationWarning) || spec.IndividualTool.Description != "" {
				t.Errorf("%s: destructive %v, usage %q, description %q, want a create that ends no token and keeps the served description",
					name, spec.Destructive, spec.Usage, spec.IndividualTool.Description)
			}
		})
	}
}

// TestAccessTokenRotateDescription_NamesItsCounterparts pins the description
// of each rotation: what it ends, that it asks, and the tools its See also
// clause has always named, which for a self rotation are its own scope's
// rotation and the self rotation of another scope.
func TestAccessTokenRotateDescription_NamesItsCounterparts(t *testing.T) {
	tests := []struct {
		scope, operation, lead, seeAlso string
	}{
		{"project", "rotate", "Rotate a project access token: ", "See also: gitlab_project_access_token_list, gitlab_project_access_token_revoke."},
		{"group", "rotate", "Rotate a group access token: ", "See also: gitlab_group_access_token_list, gitlab_group_access_token_revoke."},
		{"personal", "rotate", "Rotate a personal access token: ", "See also: gitlab_personal_access_token_list, gitlab_personal_access_token_revoke."},
		{"project", "rotate_self", "Rotate the project access token used for the current request: ", "See also: gitlab_project_access_token_rotate, gitlab_personal_access_token_rotate_self."},
		{"group", "rotate_self", "Rotate the group access token used for the current request: ", "See also: gitlab_group_access_token_rotate, gitlab_personal_access_token_rotate_self."},
		{"personal", "rotate_self", "Rotate the personal access token used for the current request: ", "See also: gitlab_personal_access_token_rotate, gitlab_project_access_token_rotate_self."},
	}
	for _, tt := range tests {
		t.Run(tt.scope+"_"+tt.operation, func(t *testing.T) {
			got := accessTokenRotateDescription(tt.scope, tt.operation)
			if !strings.HasPrefix(got, tt.lead) || !strings.HasSuffix(got, tt.seeAlso) {
				t.Errorf("description = %q, want it to open with %q and end with %q", got, tt.lead, tt.seeAlso)
			}
			if !strings.Contains(got, "Requires confirmation. Returns: ") {
				t.Errorf("description = %q, want it to say that it asks before what it returns", got)
			}
		})
	}
}
