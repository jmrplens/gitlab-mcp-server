// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains canonical-route tests for user actions.
package users

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/events"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestActionSpecs_CreateRunnerAccessLevel_PublishesBothOfThem holds the
// access level of a runner created for the token's user to the two GitLab
// has.
func TestActionSpecs_CreateRunnerAccessLevel_PublishesBothOfThem(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(newUserActionSpecClient(t)) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{"create_runner.access_level": {"not_protected", "ref_protected"}})
}

// TestActionSpecs_CreateAndModify_OfferNoParamGitLabIgnores verifies that the
// user create and modify inputs offer neither skype nor job_title: lib/api/
// users.rb declares neither on POST /users or PUT /users/:id, so Grape drops
// both and a caller who set one changed nothing. client-go v3.18.0 deprecated
// both options for the same reason.
func TestActionSpecs_CreateAndModify_OfferNoParamGitLabIgnores(t *testing.T) {
	byTool := userSpecsByTool(t, ActionSpecs(newUserActionSpecClient(t)))
	for _, tool := range []string{"gitlab_create_user", "gitlab_modify_user"} {
		t.Run(tool, func(t *testing.T) {
			props, _ := byTool[tool].Route.InputSchema["properties"].(map[string]any)
			for _, param := range []string{"skype", "job_title"} {
				t.Run(param, func(t *testing.T) {
					if _, offered := props[param]; offered {
						t.Errorf("%s offers %s, a param GitLab does not declare", tool, param)
					}
				})
			}
		})
	}
}

// TestActionSpecs_Create_OffersNoComputeMinutesLimit verifies that the user
// create offers neither compute minutes limit and the user modify offers both:
// POST /users declares them, and Users::BuildService keeps of an
// administrator's params only the ones admin_create_params lists, which
// neither is among, so a caller who set one on the create changed nothing.
func TestActionSpecs_Create_OffersNoComputeMinutesLimit(t *testing.T) {
	byTool := userSpecsByTool(t, ActionSpecs(newUserActionSpecClient(t)))
	for tool, want := range map[string]bool{"gitlab_create_user": false, "gitlab_modify_user": true} {
		t.Run(tool, func(t *testing.T) {
			props, _ := byTool[tool].Route.InputSchema["properties"].(map[string]any)
			for _, param := range []string{"shared_runners_minutes_limit", "extra_shared_runners_minutes_limit"} {
				t.Run(param, func(t *testing.T) {
					if _, offered := props[param]; offered != want {
						t.Errorf("%s offers %s = %t, want %t", tool, param, offered, want)
					}
				})
			}
		})
	}
}

// TestActionSpecs_UserIdentifiers_TakeAnIDOrAUsername verifies the schema of
// user_id on the three actions whose route GitLab resolves by the ID or the
// username of a user: it takes a string or an integer, stays required, and its
// description says it takes either. It took an integer alone, which the sdk
// scope of the 1:1 audit declared tracked until the widening (issue 1602).
func TestActionSpecs_UserIdentifiers_TakeAnIDOrAUsername(t *testing.T) {
	byTool := userSpecsByTool(t, ActionSpecs(newUserActionSpecClient(t)))
	for _, tool := range []string{"gitlab_get_user_status", "gitlab_list_user_contribution_events", "gitlab_list_ssh_keys_for_user"} {
		t.Run(tool, func(t *testing.T) {
			schema := byTool[tool].Route.InputSchema
			props, _ := schema["properties"].(map[string]any)
			userID, _ := props["user_id"].(map[string]any)
			if types := schemaStrings(userID["type"]); !slices.Equal(types, []string{"string", "integer"}) {
				t.Errorf("user_id type = %v, want [string integer]", userID["type"])
			}
			if description, _ := userID["description"].(string); !strings.Contains(description, "ID or username") {
				t.Errorf("user_id description = %q, want it to say the field takes an ID or username", description)
			}
			if required := schemaStrings(schema["required"]); !slices.Contains(required, "user_id") {
				t.Errorf("required = %v, want user_id in it", schema["required"])
			}
		})
	}
}

// schemaStrings returns the strings a schema keyword lists, whichever of the
// two slice types the schema keeps them in, and nil for anything else.
func schemaStrings(value any) []string {
	switch list := value.(type) {
	case []string:
		return list
	case []any:
		names := make([]string, 0, len(list))
		for _, raw := range list {
			if name, ok := raw.(string); ok {
				names = append(names, name)
			}
		}
		return names
	}
	return nil
}

// TestActionSpecs_CallRoutes exercises user actions through their canonical routes.
func TestActionSpecs_CallRoutes(t *testing.T) {
	byTool := userSpecsByTool(t, ActionSpecs(newUserActionSpecClient(t)))

	tests := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"current_user", "gitlab_user_current", map[string]any{}},
		{"list_users", "gitlab_list_users", map[string]any{}},
		{"get_user", "gitlab_get_user", map[string]any{"user_id": 42}},
		{"get_user_status", "gitlab_get_user_status", map[string]any{"user_id": 42}},
		{"set_user_status", "gitlab_set_user_status", map[string]any{"emoji": "coffee", "message": "Working"}},
		{"list_ssh_keys", "gitlab_list_ssh_keys", map[string]any{}},
		{"list_emails", "gitlab_list_emails", map[string]any{}},
		{"list_contribution_events", "gitlab_list_user_contribution_events", map[string]any{"user_id": 42}},
		{"get_associations_count", "gitlab_get_user_associations_count", map[string]any{"user_id": 42}},
		{"block_user", "gitlab_block_user", map[string]any{"user_id": 42}},
		{"unblock_user", "gitlab_unblock_user", map[string]any{"user_id": 42}},
		{"ban_user", "gitlab_ban_user", map[string]any{"user_id": 42}},
		{"unban_user", "gitlab_unban_user", map[string]any{"user_id": 42}},
		{"activate_user", "gitlab_activate_user", map[string]any{"user_id": 42}},
		{"deactivate_user", "gitlab_deactivate_user", map[string]any{"user_id": 42}},
		{"approve_user", "gitlab_approve_user", map[string]any{"user_id": 42}},
		{"reject_user", "gitlab_reject_user", map[string]any{"user_id": 42}},
		{"disable_2fa", "gitlab_disable_two_factor", map[string]any{"user_id": 42}},
		{"create_user", "gitlab_create_user", map[string]any{"email": "new@test.com", "name": "New", "username": "newu"}},
		{"modify_user", "gitlab_modify_user", map[string]any{"user_id": 42, "bio": "Updated"}},
		{"delete_user", "gitlab_delete_user", map[string]any{"user_id": 42}},
		{"list_ssh_keys_for_user", "gitlab_list_ssh_keys_for_user", map[string]any{"user_id": 42}},
		{"get_ssh_key", "gitlab_get_ssh_key", map[string]any{"key_id": 1}},
		{"get_ssh_key_for_user", "gitlab_get_ssh_key_for_user", map[string]any{"user_id": 42, "key_id": 1}},
		{"add_ssh_key", "gitlab_add_ssh_key", map[string]any{"title": "k", "key": "ssh-rsa AAA"}},
		{"add_ssh_key_for_user", "gitlab_add_ssh_key_for_user", map[string]any{"user_id": 42, "title": "k", "key": "ssh-rsa AAA"}},
		{"delete_ssh_key", "gitlab_delete_ssh_key", map[string]any{"key_id": 1}},
		{"delete_ssh_key_for_user", "gitlab_delete_ssh_key_for_user", map[string]any{"user_id": 42, "key_id": 1}},
		{"current_user_status", "gitlab_current_user_status", map[string]any{}},
		{"get_activities", "gitlab_get_user_activities", map[string]any{}},
		{"get_memberships", "gitlab_get_user_memberships", map[string]any{"user_id": 42}},
		{"create_runner", "gitlab_create_user_runner", map[string]any{"runner_type": "instance_type"}},
		{"delete_identity", "gitlab_delete_user_identity", map[string]any{"user_id": 42, "provider": "ldap"}},
		{"create_svc", "gitlab_create_service_account", map[string]any{"name": "svc", "username": "svc"}},
		{"list_svc", "gitlab_list_service_accounts", map[string]any{}},
		{"create_pat", "gitlab_create_current_user_pat", map[string]any{"name": "pat", "scopes": []string{"api"}}},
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

// TestActionSpecs_PrimaryMetadata verifies richer metadata for core user actions.
func TestActionSpecs_PrimaryMetadata(t *testing.T) {
	byTool := userSpecsByTool(t, ActionSpecs(newUserActionSpecClient(t)))

	currentSpec := byTool["gitlab_user_current"]
	if !slices.Contains(currentSpec.Aliases, "who am i") {
		t.Fatalf("current Aliases = %v, want who am i", currentSpec.Aliases)
	}
	if !strings.Contains(currentSpec.Usage, "authenticated user profile") {
		t.Fatalf("current Usage = %q", currentSpec.Usage)
	}

	listSpec := byTool["gitlab_list_users"]
	if guidance := listSpec.ParameterGuidance["search"]; guidance.ExampleBinding == "" {
		t.Fatalf("list search guidance = %+v, want example binding", guidance)
	}
	if !slices.Contains(listSpec.RelatedActions, "user.create") {
		t.Fatalf("list RelatedActions = %v, want user.create", listSpec.RelatedActions)
	}

	getSpec := byTool["gitlab_get_user"]
	if guidance := getSpec.ParameterGuidance["user_id"]; guidance.SemanticRole != "scope_user" {
		t.Fatalf("get user_id guidance = %+v, want scope_user", guidance)
	}
	if !strings.Contains(getSpec.IndividualTool.Description, "Returns:") || !strings.Contains(getSpec.IndividualTool.Description, "See also:") {
		t.Fatalf("get description = %q, want Returns/See also", getSpec.IndividualTool.Description)
	}

	createSpec := byTool["gitlab_create_user"]
	if !slices.Contains(createSpec.Aliases, "create user") {
		t.Fatalf("create Aliases = %v, want create user", createSpec.Aliases)
	}
	if guidance := createSpec.ParameterGuidance["email"]; guidance.SemanticRole != "email_address" {
		t.Fatalf("create email guidance = %+v, want email_address", guidance)
	}
}

// TestActionSpecs_GetUserNotFound verifies get_user preserves NotFoundResult details.
func TestActionSpecs_GetUserNotFound(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 User Not Found"}`)
	}))
	byTool := userSpecsByTool(t, ActionSpecs(client))

	// A JSON number of eight digits, which reaches the route as a float64: %v
	// named it 3.1234567e+07.
	result, err := byTool["gitlab_get_user"].Route.Handler(t.Context(), map[string]any{"user_id": float64(31234567)})
	if err != nil {
		t.Fatalf("Route.Handler(gitlab_get_user) error: %v", err)
	}
	out, ok := result.(userNotFoundOutput)
	if !ok {
		t.Fatalf("Route.Handler(gitlab_get_user) returned %T, want userNotFoundOutput", result)
	}
	if out.Identifier != "ID 31234567" {
		t.Fatalf("identifier = %q", out.Identifier)
	}
}

// TestActionSpecs_GetUserForbiddenIsReturnedAsAnError verifies that the
// not-found wrapper answers only a 404. Both halves of its guard matter: with
// the error check alone, any failure would be reported to the model as a user
// that does not exist, which is the wrong instruction for a permission the
// caller could ask for.
func TestActionSpecs_GetUserForbiddenIsReturnedAsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	byTool := userSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_get_user"].Route.Handler(t.Context(), map[string]any{"user_id": 42})
	if err == nil {
		t.Fatalf("Route.Handler(gitlab_get_user) = %#v, want the 403 as an error", result)
	}
	if _, isNotFound := result.(userNotFoundOutput); isNotFound {
		t.Errorf("Route.Handler(gitlab_get_user) returned %T, want no not-found output for a 403", result)
	}
}

// TestActionSpecs_InputSchemaOverridesReachTheSpec verifies that the enum
// constraints a tool declares are carried on its spec, and that a tool
// declaring none is left with none. Nothing else reads these back: they are
// built in one branch and handed to the catalog, so a spec that silently lost
// them would publish a free-text field where a closed set was meant.
func TestActionSpecs_InputSchemaOverridesReachTheSpec(t *testing.T) {
	byTool := userSpecsByTool(t, ActionSpecs(newUserActionSpecClient(t)))

	listOverrides := byTool["gitlab_list_users"].InputSchemaOverrides
	if len(listOverrides) != 2 {
		t.Fatalf("gitlab_list_users overrides = %+v, want the order_by and two_factor enums", listOverrides)
	}
	if got := byTool["gitlab_get_user"].InputSchemaOverrides; len(got) != 0 {
		t.Errorf("gitlab_get_user overrides = %+v, want none", got)
	}
}

// TestActionSpecs_SSHKeyExpiry_ServesATimestampFormat verifies both SSH key
// creations publish expires_at as a date-time. The parameter is a DateTime at
// GitLab and the handler now sends the instant it is given, while the
// canonical format for expires_at is a date, which would tell a model to drop
// the time of day the key is meant to expire at.
func TestActionSpecs_SSHKeyExpiry_ServesATimestampFormat(t *testing.T) {
	byTool := userSpecsByTool(t, ActionSpecs(newUserActionSpecClient(t)))
	for _, tool := range []string{"gitlab_add_ssh_key", "gitlab_add_ssh_key_for_user"} {
		t.Run(tool, func(t *testing.T) {
			properties, _ := byTool[tool].Route.InputSchema["properties"].(map[string]any)
			expiresAt, _ := properties["expires_at"].(map[string]any)
			if format := expiresAt["format"]; format != "date-time" {
				t.Errorf("expires_at format = %v, want date-time", format)
			}
		})
	}
}

// TestActionSpecs_RunnerTokenTimes_ServeATimestampFormat verifies that the
// runner creation publishes the expiry and the rotation deadline of its token
// as a date and time, for a model to send the instant and not a date.
func TestActionSpecs_RunnerTokenTimes_ServeATimestampFormat(t *testing.T) {
	spec := userSpecsByTool(t, ActionSpecs(newUserActionSpecClient(t)))["gitlab_create_user_runner"]
	properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
	for _, name := range []string{"token_expires_at", "token_rotation_deadline"} {
		t.Run(name, func(t *testing.T) {
			property, _ := properties[name].(map[string]any)
			if property["format"] != "date-time" {
				t.Errorf("%s format = %v, want date-time", name, property["format"])
			}
		})
	}
}

// TestActionSpecs_ColorSchemeOutsideTheSet_IsRefusedBeforeAnyRequest verifies
// that the user edit holds color_scheme_id to the seven schemes GitLab has,
// which it validates the user against, and refuses another one naming them.
func TestActionSpecs_ColorSchemeOutsideTheSet_IsRefusedBeforeAnyRequest(t *testing.T) {
	spec := userSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))))["gitlab_modify_user"]
	_, err := spec.Route.Handler(t.Context(), map[string]any{"user_id": 42, "color_scheme_id": 8})
	const want = "color_scheme_id is 8, which is not one of the values it takes. Send one of 1, 2, 3, 4, 5, 6, 7"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Handler() error = %v, want it to say %q", err, want)
	}
}

// TestActionSpecs_ContributionEvents_ServesTheEventFilterValues verifies that
// user.contribution_events serves the same action and target_type overrides
// as the two listings of the events package. Its route declares the same
// event_filter_params and reaches the same EventsFinder, so GitLab filters it
// on the same sets, and a copy of its own would drift from theirs: the served
// enum must hold wiki, which GitLab accepts, and not epic, which it refuses.
func TestActionSpecs_ContributionEvents_ServesTheEventFilterValues(t *testing.T) {
	spec := userSpecsByTool(t, ActionSpecs(newUserActionSpecClient(t)))["gitlab_list_user_contribution_events"]

	if !reflect.DeepEqual(spec.InputSchemaOverrides, events.FilterSchemaOverrides()) {
		t.Errorf("overrides = %+v, want events.FilterSchemaOverrides()", spec.InputSchemaOverrides)
	}
	properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
	targetType, _ := properties["target_type"].(map[string]any)
	enum, _ := targetType["enum"].([]any)
	if !slices.Contains(enum, any("wiki")) || slices.Contains(enum, any("epic")) {
		t.Errorf("served target_type enum = %v, want wiki and not epic", enum)
	}
}

// TestActionSpecs_EveryToolHasDiscoveryMetadata verifies the property that
// makes the metadata lookup's miss branch unreachable: every individual tool
// this package registers is either named in the switch or has an entry in
// userToolMetadata. A tool falling through both would be served the
// placeholder usage line, which says only that it executes a users action.
func TestActionSpecs_EveryToolHasDiscoveryMetadata(t *testing.T) {
	const placeholder = "Use to execute users domain action."

	for _, spec := range ActionSpecs(newUserActionSpecClient(t)) {
		t.Run(spec.IndividualTool.Name, func(t *testing.T) {
			if spec.Usage == placeholder {
				t.Errorf("%s Usage is the placeholder; add an entry to userToolMetadata", spec.IndividualTool.Name)
			}
			if spec.IndividualTool.Description == "" {
				t.Errorf("%s has no individual-tool description", spec.IndividualTool.Name)
			}
		})
	}
}

// TestUserOptionsForAction_UnlistedTool_KeepsThePlaceholder pins the miss
// branch the previous test proves no registered tool reaches: a tool named
// neither in the switch nor in userToolMetadata keeps the placeholder usage
// and its own name as its only alias, rather than inheriting some other
// tool's metadata.
func TestUserOptionsForAction_UnlistedTool_KeepsThePlaceholder(t *testing.T) {
	const tool = "gitlab_not_a_user_tool"

	options := userOptionsForAction("mystery", tool)
	if options.Usage != "Use to execute users domain action." {
		t.Errorf("Usage = %q, want the placeholder", options.Usage)
	}
	if !slices.Equal(options.Aliases, []string{tool}) {
		t.Errorf("Aliases = %v, want only %q", options.Aliases, tool)
	}
	if len(options.RelatedActions) != 0 || options.IndividualTool.Description != "" {
		t.Errorf("RelatedActions = %v, Description = %q, want neither", options.RelatedActions, options.IndividualTool.Description)
	}
}

// TestFormatUserNotFound verifies not-found result formatting for user lookups.
func TestFormatUserNotFound(t *testing.T) {
	result := formatUserNotFound(userNotFoundOutput{Identifier: "ID 999"})
	if result == nil || !result.IsError {
		t.Fatalf("formatUserNotFound() = %+v, want error result", result)
	}
	content, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *mcp.TextContent", result.Content[0])
	}
	if !strings.Contains(content.Text, "User") || !strings.Contains(content.Text, "ID 999") {
		t.Fatalf("content = %q, want user identifier", content.Text)
	}
}

// TestCatalogSurface_DeleteConfirmDeclined covers destructive confirmation when the user declines.
func TestCatalogSurface_DeleteConfirmDeclined(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	byTool := userSpecsByTool(t, ActionSpecs(client))

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	toolutil.RegisterSurfaceToolFromSpec(server, byTool["gitlab_delete_user"], toolutil.SurfaceToolRegisterOptions{
		Description: "Test user destructive confirmation.",
		Icons:       toolutil.IconUser,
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

	result, callErr := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "gitlab_delete_user",
		Arguments: map[string]any{"user_id": 42},
	})
	if callErr != nil {
		t.Fatalf("CallTool error: %v", callErr)
	}
	if result == nil {
		t.Fatal("expected non-nil result for declined confirmation")
	}
}

// TestMarkdownForResult_ManagementOutputs verifies management outputs have markdown formatters.
func TestMarkdownForResult_ManagementOutputs(t *testing.T) {
	tests := []struct {
		name   string
		result any
	}{
		{"admin", AdminActionOutput{UserID: 42, Action: "blocked", Success: true}},
		{"delete_user", DeleteOutput{UserID: 42, Deleted: true}},
		{"delete_ssh_key", DeleteSSHKeyOutput{KeyID: 1, Deleted: true}},
		{"activities", UserActivitiesOutput{}},
		{"memberships", UserMembershipsOutput{}},
		{"runner", UserRunnerOutput{ID: 101, Token: "glrt-abc"}},
		{"delete_identity", DeleteUserIdentityOutput{UserID: 42, Provider: "ldap", Deleted: true}},
		{"service_accounts", ServiceAccountListOutput{}},
		{"current_pat", CurrentUserPATOutput{ID: 10, Name: "pat", Active: true, Scopes: []string{"api"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			callResult := toolutil.MarkdownForResult(tt.result)
			if callResult == nil {
				t.Fatal("MarkdownForResult returned nil")
			}
			if len(callResult.Content) == 0 {
				t.Fatal("MarkdownForResult returned no content")
			}
		})
	}
}

func newUserActionSpecClient(t *testing.T) *gitlabclient.Client {
	t.Helper()

	userJSON := `{"id":42,"username":"testuser","email":"test@example.com","name":"Test User","state":"active","web_url":"https://gitlab.example.com/testuser","avatar_url":"https://gitlab.example.com/avatar.png","is_admin":false,"bio":"Developer"}`
	statusJSON := `{"emoji":"coffee","message":"Working","availability":"busy"}`
	sshKeyJSON := `{"id":1,"title":"key","key":"ssh-rsa AAA","created_at":"2026-01-01T00:00:00Z"}`

	handler := http.NewServeMux()
	handler.HandleFunc("GET /api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, userJSON)
	})
	handler.HandleFunc("GET /api/v4/users", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+userJSON+`]`)
	})
	handler.HandleFunc("GET /api/v4/users/42", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, userJSON)
	})
	handler.HandleFunc("GET /api/v4/users/42/status", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, statusJSON)
	})
	handler.HandleFunc("PUT /api/v4/user/status", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, statusJSON)
	})
	handler.HandleFunc("GET /api/v4/user/keys", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+sshKeyJSON+`]`)
	})
	handler.HandleFunc("GET /api/v4/user/emails", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"email":"test@example.com","confirmed_at":"2026-01-01T00:00:00Z"}]`)
	})
	handler.HandleFunc("GET /api/v4/users/42/events", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":100,"project_id":10,"action_name":"pushed","target_type":"Project","created_at":"2026-06-01T12:00:00Z"}]`)
	})
	handler.HandleFunc("GET /api/v4/users/42/associations_count", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"groups_count":5,"projects_count":12,"issues_count":45,"merge_requests_count":30}`)
	})
	// GitLab answers each state change with the bool block, unblock and
	// deactivate read, true when it changed the state.
	for _, action := range []string{"block", "unblock", "ban", "unban", "activate", "deactivate", "approve"} {
		handler.HandleFunc("POST /api/v4/users/42/"+action, func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusCreated, "true")
		})
	}
	handler.HandleFunc("POST /api/v4/users/42/reject", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler.HandleFunc("PATCH /api/v4/users/42/disable_two_factor", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("POST /api/v4/users", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, userJSON)
	})
	handler.HandleFunc("PUT /api/v4/users/42", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, userJSON)
	})
	handler.HandleFunc("DELETE /api/v4/users/42", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("GET /api/v4/users/42/keys", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+sshKeyJSON+`]`)
	})
	handler.HandleFunc("GET /api/v4/user/keys/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, sshKeyJSON)
	})
	handler.HandleFunc("GET /api/v4/users/42/keys/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, sshKeyJSON)
	})
	handler.HandleFunc("POST /api/v4/user/keys", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, sshKeyJSON)
	})
	handler.HandleFunc("POST /api/v4/users/42/keys", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, sshKeyJSON)
	})
	handler.HandleFunc("DELETE /api/v4/user/keys/1", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("DELETE /api/v4/users/42/keys/1", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("GET /api/v4/user/status", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, statusJSON)
	})
	handler.HandleFunc("GET /api/v4/user/activities", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[]`)
	})
	handler.HandleFunc("GET /api/v4/users/42/memberships", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"source_id":1,"source_name":"proj","source_type":"Project","access_level":30}]`)
	})
	handler.HandleFunc("POST /api/v4/user/runners", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":101,"token":"glrt-abc"}`)
	})
	handler.HandleFunc("DELETE /api/v4/users/42/identities/ldap", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("POST /api/v4/service_accounts", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, userJSON)
	})
	handler.HandleFunc("GET /api/v4/service_accounts", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":1,"username":"svc-1","name":"Service 1"}]`)
	})
	handler.HandleFunc("POST /api/v4/user/personal_access_tokens", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":10,"name":"pat","active":true,"token":"glpat-t","scopes":["api"],"revoked":false,"user_id":1}`)
	})

	return testutil.NewTestClient(t, handler)
}

func userSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		toolName := spec.IndividualTool.Name
		if toolName == "" {
			t.Fatalf("spec %s missing IndividualTool.Name", spec.Name)
		}
		if _, exists := byTool[toolName]; exists {
			if toolName == "gitlab_user_current" {
				continue
			}
			t.Fatalf("duplicate individual tool %q", toolName)
		}
		byTool[toolName] = spec
	}
	return byTool
}
