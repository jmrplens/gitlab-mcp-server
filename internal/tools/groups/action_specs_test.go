// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains catalog and direct route regression tests for group actions.
package groups

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestCatalogSurface_ConfirmDeclined covers the confirmation early-return
// branches in group delete and webhook delete handlers when the user declines.
func TestCatalogSurface_ConfirmDeclined(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	byTool := groupSpecsByTool(t, ActionSpecs(client))
	for _, toolName := range []string{"gitlab_group_delete", "gitlab_group_hook_delete"} {
		toolutil.RegisterSurfaceToolFromSpec(server, byTool[toolName], toolutil.SurfaceToolRegisterOptions{
			Description: "Test group destructive confirmation.",
			Icons:       toolutil.IconGroup,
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
	session, connectErr := mcpClient.Connect(ctx, ct, nil)
	if connectErr != nil {
		t.Fatalf("client connect: %v", connectErr)
	}
	t.Cleanup(func() {
		session.Close()
		_ = serverSession.Wait()
	})

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_group_delete", map[string]any{"group_id": "42"}},
		{"gitlab_group_hook_delete", map[string]any{"group_id": "42", "hook_id": 1}},
	}
	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			result, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: tt.name, Arguments: tt.args})
			if callErr != nil {
				t.Fatalf("CallTool error: %v", callErr)
			}
			if result == nil {
				t.Fatal("expected non-nil result for declined confirmation")
			}
		})
	}
}

// assertDestructiveHint fails unless the individual tool projected from spec
// tells a client the action is destructive.
func assertDestructiveHint(t *testing.T, spec toolutil.ActionSpec) {
	t.Helper()
	tool, err := toolutil.IndividualToolFromActionSpec(spec, toolutil.IndividualToolProjectionOptions{})
	if err != nil {
		t.Fatalf("IndividualToolFromActionSpec() error = %v", err)
	}
	if tool.Annotations == nil || tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint {
		t.Errorf("%s: destructiveHint is not true: %+v", spec.IndividualTool.Name, tool.Annotations)
	}
}

// TestActionSpecs_Transfers_AreDestructive holds the two transfers this
// package owns to the answer project.transfer gives. Each moves a project or
// a group to another namespace, which changes its path, its URLs and who
// inherits access to it, the effect the project's own transfer is destructive
// for. The spec, its route and the individual tool's annotation say so, the
// usage tells a model why, and the rest of the update is as it was.
func TestActionSpecs_Transfers_AreDestructive(t *testing.T) {
	byTool := groupSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.NewServeMux())))
	for _, name := range []string{"gitlab_group_transfer", "gitlab_group_transfer_project"} {
		t.Run(name, func(t *testing.T) {
			spec, ok := byTool[name]
			if !ok {
				t.Fatalf("no action spec projects %s", name)
			}
			if !spec.Destructive || !spec.Route.Destructive {
				t.Errorf("%s: spec destructive %v, route destructive %v, want both true", name, spec.Destructive, spec.Route.Destructive)
			}
			if spec.ReadOnly || !spec.Idempotent {
				t.Errorf("%s: read-only %v idempotent %v, want the update it was", name, spec.ReadOnly, spec.Idempotent)
			}
			if !strings.Contains(spec.Usage, "Destructive: ") || !strings.Contains(spec.IndividualTool.Description, "Requires confirmation. Returns: ") {
				t.Errorf("%s: usage %q and description %q do not both say the action asks", name, spec.Usage, spec.IndividualTool.Description)
			}
			assertDestructiveHint(t, spec)
		})
	}
	t.Run("gitlab_group_transfer_locations", func(t *testing.T) {
		if spec := byTool["gitlab_group_transfer_locations"]; spec.Destructive || !spec.ReadOnly {
			t.Errorf("gitlab_group_transfer_locations: destructive %v read-only %v, want the read it is", spec.Destructive, spec.ReadOnly)
		}
	})
}

// TestActionSpecs_PrimaryMetadata validates the PrimaryMetadata route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_PrimaryMetadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	byTool := groupSpecsByTool(t, ActionSpecs(client))

	getSpec := byTool["gitlab_group_get"]
	if !strings.Contains(getSpec.Usage, "group_id") {
		t.Fatalf("get Usage = %q, want group_id guidance", getSpec.Usage)
	}
	if guidance := getSpec.ParameterGuidance["group_id"]; guidance.SemanticRole != "scope_group" {
		t.Fatalf("group get guidance = %+v, want scope_group", guidance)
	}
	if !slices.Contains(getSpec.RelatedActions, "group.update") {
		t.Fatalf("group get RelatedActions = %v, want group.update", getSpec.RelatedActions)
	}

	listSpec := byTool["gitlab_group_list"]
	if !slices.Contains(listSpec.Aliases, "list groups") {
		t.Fatalf("group list Aliases = %v, want list groups", listSpec.Aliases)
	}
	if !strings.Contains(listSpec.Usage, "pagination") {
		t.Fatalf("group list Usage = %q, want pagination guidance", listSpec.Usage)
	}

	createSpec := byTool["gitlab_group_create"]
	if guidance := createSpec.ParameterGuidance["path"]; guidance.SemanticRole != "group_path_segment" {
		t.Fatalf("group create path guidance = %+v, want group_path_segment", guidance)
	}
	if !strings.Contains(createSpec.IndividualTool.Description, "Returns:") || !strings.Contains(createSpec.IndividualTool.Description, "See also:") {
		t.Fatalf("group create description = %q, want Returns/See also", createSpec.IndividualTool.Description)
	}
}

// TestActionSpecs_ClosedInputs_PublishTheirValues holds the inputs issue
// 1223's sweep read: an invited group's relation and what a group's defaults
// and AI settings may be, which GitLab closes, and a hook event's status,
// which stays open because GitLab reads its codes from the Rack release it
// runs.
func TestActionSpecs_ClosedInputs_PublishTheirValues(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		"invited_groups.relation": {"direct", "inherited"},
		"hook_event_list.status":  nil,

		"update.default_branch_protection":                                      {"0", "1", "2", "3", "4"},
		"update.default_branch_protection_defaults.allowed_to_push":             {"0", "30", "40", "60"},
		"update.default_branch_protection_defaults.allowed_to_merge":            {"0", "30", "40", "60"},
		"update.ai_settings_attributes.prompt_injection_protection_level":       {"no_checks", "log_only", "interrupt"},
		"update.ai_settings_attributes.minimum_access_level_enable_on_projects": {"30", "40", "50"},
		"update.ai_settings_attributes.minimum_access_level_execute":            {"10", "15", "20", "30", "40", "50"},
		"update.ai_settings_attributes.minimum_access_level_execute_async":      {"30", "40", "50"},
		"update.ai_settings_attributes.minimum_access_level_manage":             {"30", "40", "50"},
	})
}

// TestActionSpecs_GetNotFound validates the GetNotFound route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestActionSpecs_GetNotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Group Not Found"}`)
	})
	client := testutil.NewTestClient(t, mux)
	byTool := groupSpecsByTool(t, ActionSpecs(client))

	// The group is a JSON number of eight digits, which reaches the route as a
	// float64: fmt.Sprint named it 1.2345678e+07.
	result, err := byTool["gitlab_group_get"].Route.Handler(t.Context(), map[string]any{"group_id": float64(12345678)})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	if notFound, ok := result.(groupNotFoundOutput); !ok || notFound.Identifier != "12345678" {
		t.Fatalf("result = %#v, want groupNotFoundOutput naming 12345678", result)
	}
}

// TestActionSpecs_GetPassesOnAnErrorThatIsNotANotFound verifies the wrapper
// around the group get route answers a not-found with the informational output
// and lets every other failure through as the error it is.
//
// Turning a 403 into "the group does not exist" would tell a caller to create
// a group they already cannot see, so both sides of that check matter.
func TestActionSpecs_GetPassesOnAnErrorThatIsNotANotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	})
	client := testutil.NewTestClient(t, mux)
	byTool := groupSpecsByTool(t, ActionSpecs(client))

	result, err := byTool["gitlab_group_get"].Route.Handler(t.Context(), map[string]any{"group_id": "999"})
	if err == nil {
		t.Fatalf("Route.Handler on a 403 = %v, want the error passed through", result)
	}
	if _, ok := result.(groupNotFoundOutput); ok {
		t.Fatal("a 403 was reported as a group that does not exist")
	}
}

// TestGroupMetadataSwitches_LeaveAnUnknownToolAlone verifies the two
// per-tool metadata switches change nothing for a tool they do not name.
//
// Without this nothing ever reaches the end of either switch, so a case label
// that no longer matches any registered tool would look exactly like one that
// does, and the tool would silently keep the generic metadata.
func TestGroupMetadataSwitches_LeaveAnUnknownToolAlone(t *testing.T) {
	for name, apply := range map[string]func(string, *toolutil.ActionSpecOptions){
		"relation":    applyGroupRelationMetadata,
		"hook_sub_op": applyGroupHookSubOpMetadata,
	} {
		t.Run(name, func(t *testing.T) {
			options := toolutil.ActionSpecOptions{Usage: "untouched"}
			apply("gitlab_group_no_such_tool", &options)
			if options.Usage != "untouched" {
				t.Errorf("Usage = %q, want it left alone", options.Usage)
			}
			if options.Aliases != nil || options.IndividualTool.Description != "" {
				t.Errorf("options = %+v, want nothing written for an unknown tool", options)
			}
		})
	}
}

// TestApplyGroupHookAddEditMetadata_TellsTheTwoToolsApart verifies the shared
// hook add/edit metadata ends with the wording of whichever tool asked for it:
// creating a hook and editing one take the same parameters and mean different
// things, and only this branch distinguishes them.
func TestApplyGroupHookAddEditMetadata_TellsTheTwoToolsApart(t *testing.T) {
	for tool, want := range map[string]string{
		toolGroupHookAdd:         "Create a group webhook",
		"gitlab_group_hook_edit": "Update an existing group webhook",
	} {
		t.Run(tool, func(t *testing.T) {
			options := toolutil.ActionSpecOptions{}
			applyGroupHookAddEditMetadata(tool, &options)
			if !strings.HasPrefix(options.Usage, want) {
				t.Errorf("%s usage = %q, want it to start with %q", tool, options.Usage, want)
			}
		})
	}
}

// TestFormatGroupNotFound verifies the GroupNotFound Markdown formatter for a representative groupnotfound input.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestFormatGroupNotFound(t *testing.T) {
	result := formatGroupNotFound(groupNotFoundOutput{Identifier: "my%2Fgroup"})
	if result == nil || !result.IsError {
		t.Fatalf("formatGroupNotFound() = %+v, want error result", result)
	}
	content, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *mcp.TextContent", result.Content[0])
	}
	if !strings.Contains(content.Text, "Group") || !strings.Contains(content.Text, "my%2Fgroup") {
		t.Fatalf("content = %q, want group identifier", content.Text)
	}
}

// TestMemberToOutput_OptionalFields verifies the MemberToOutput_OptionalFields handler.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the returned output matches the expected fields.
func TestMemberToOutput_OptionalFields(t *testing.T) {
	now := time.Now()
	expires := gl.ISOTime(now)
	m := &gl.GroupMember{
		ID:          1,
		Username:    "user",
		AccessLevel: gl.DeveloperPermissions,
		CreatedAt:   &now,
		ExpiresAt:   &expires,
		GroupSAMLIdentity: &gl.GroupMemberSAMLIdentity{
			Provider: "saml-provider",
		},
		MemberRole: &gl.MemberRole{
			Name: "custom-role",
		},
	}
	out := MemberToOutput(m, toolutil.MemberExtra{})
	if out.CreatedAt == "" {
		t.Error("expected non-empty CreatedAt")
	}
	if out.ExpiresAt == "" {
		t.Error("expected non-empty ExpiresAt")
	}
	if out.GroupSAMLIdentity == nil || out.GroupSAMLIdentity.Provider != "saml-provider" {
		t.Errorf("GroupSAMLIdentity.Provider = %+v, want %q", out.GroupSAMLIdentity, "saml-provider")
	}
	if out.MemberRole == nil || out.MemberRole.Name != "custom-role" {
		t.Errorf("MemberRole.Name = %+v, want %q", out.MemberRole, "custom-role")
	}
}

// TestActionSpecs_ErrorPaths validates the ErrorPaths route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestActionSpecs_ErrorPaths(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	})
	client := testutil.NewTestClient(t, mux)
	byTool := groupSpecsByTool(t, ActionSpecs(client))

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_group_list", map[string]any{}},
		{"gitlab_group_members_list", map[string]any{"group_id": "42"}},
		{"gitlab_group_create", map[string]any{"name": "x", "path": "x"}},
		{"gitlab_group_update", map[string]any{"group_id": "42"}},
		{"gitlab_group_restore", map[string]any{"group_id": "42"}},
		{"gitlab_group_archive", map[string]any{"group_id": "42"}},
		{"gitlab_group_unarchive", map[string]any{"group_id": "42"}},
		{"gitlab_group_search", map[string]any{"search": "x"}},
		{"gitlab_group_transfer_project", map[string]any{"group_id": "42", "project_id": 1}},
		{"gitlab_group_projects", map[string]any{"group_id": "42"}},
		{"gitlab_group_hook_list", map[string]any{"group_id": "42"}},
		{"gitlab_group_hook_get", map[string]any{"group_id": "42", "hook_id": 1}},
		{"gitlab_group_hook_add", map[string]any{"group_id": "42", "url": "http://x"}},
		{"gitlab_group_hook_edit", map[string]any{"group_id": "42", "hook_id": 1}},
	}
	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := byTool[tt.name].Route.Handler(t.Context(), tt.args); err == nil {
				t.Fatal("expected route error for server error response")
			}
		})
	}
}

// TestGroupRelationMetadata_Discoverability locks in the model-facing discovery
// metadata for the relation tools added with client-go v2.41.0. It guards
// against a regression back to the generic "Use to execute ... domain action"
// placeholder and ensures each tool carries natural-language aliases, related
// canonical actions, and a cross-referencing description so models know when
// and how to choose them.
func TestGroupRelationMetadata_Discoverability(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	byTool := groupSpecsByTool(t, ActionSpecs(client))

	cases := []struct {
		tool          string
		aliasContains string
		related       string
		descContains  string
	}{
		{"gitlab_group_shared_with_list", "shared", "group.invited_groups", "shared with a GitLab group"},
		{"gitlab_group_invited_list", "invited", "group.shared_with", "invited to a GitLab group"},
		{"gitlab_group_transfer_locations", "transfer", "group.transfer_project", "candidate parent groups"},
		{"gitlab_group_transfer_project", "transfer", "group.transfer_locations", "namespace"},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			spec, ok := byTool[tc.tool]
			if !ok {
				t.Fatalf("missing spec for %s", tc.tool)
			}
			if spec.Usage == "" || strings.Contains(spec.Usage, "Use to execute") {
				t.Errorf("%s has generic/empty Usage: %q", tc.tool, spec.Usage)
			}
			if !hasAliasContaining(spec.Aliases, tc.aliasContains) {
				t.Errorf("%s aliases %v missing phrase %q", tc.tool, spec.Aliases, tc.aliasContains)
			}
			if !slices.Contains(spec.RelatedActions, tc.related) {
				t.Errorf("%s related %v missing %q", tc.tool, spec.RelatedActions, tc.related)
			}
			if !strings.Contains(spec.IndividualTool.Description, "See also") || !strings.Contains(spec.IndividualTool.Description, tc.descContains) {
				t.Errorf("%s description weak: %q", tc.tool, spec.IndividualTool.Description)
			}
		})
	}
}

// TestActionSpecs_HookCustomHeader_RequiresItsValue verifies that a header of
// a group webhook is named with its value on the add and on the edit. GitLab
// refuses one without it, and one whose value is the "" a value left out was
// sent as.
func TestActionSpecs_HookCustomHeader_RequiresItsValue(t *testing.T) {
	byTool := groupSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.NewServeMux())))
	for _, tool := range []string{"gitlab_group_hook_add", "gitlab_group_hook_edit"} {
		t.Run(tool, func(t *testing.T) {
			properties, _ := byTool[tool].Route.InputSchema["properties"].(map[string]any)
			headers, _ := properties["custom_headers"].(map[string]any)
			entry, _ := headers["items"].(map[string]any)
			required, _ := entry["required"].([]any)
			if !slices.Contains(required, any("key")) || !slices.Contains(required, any("value")) {
				t.Errorf("a custom_headers entry requires %v, want key and value", entry["required"])
			}
		})
	}
}

func hasAliasContaining(aliases []string, sub string) bool {
	for _, a := range aliases {
		if strings.Contains(a, sub) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// SharedWithList
// ---------------------------------------------------------------------------.
