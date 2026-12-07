// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// safe_mode_test.go contains unit tests for GITLAB_MCP_SAFE_MODE behavior:
// WrapMutatingToolsForSafeMode intercepts mutating tools and returns a
// SafeModePreview, while read-only tools continue to call the real handler.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/mcpotel"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestRemoveNonReadOnlyTools_RemovesMutatingToolsOnly verifies read-only mode
// on the individual surface: every tool that does not advertise itself as
// read-only is removed, the read-only ones stay, and a server that cannot
// be listed removes nothing.
func TestRemoveNonReadOnlyTools_RemovesMutatingToolsOnly(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	noop := func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	}
	server.AddTool(&mcp.Tool{Name: "gitlab_read", Description: "read", InputSchema: map[string]any{"type": "object"}, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, noop)
	server.AddTool(&mcp.Tool{Name: "gitlab_write", Description: "write", InputSchema: map[string]any{"type": "object"}}, noop)
	server.AddTool(&mcp.Tool{Name: "gitlab_unannotated", Description: "unannotated", InputSchema: map[string]any{"type": "object"}, Annotations: &mcp.ToolAnnotations{}}, noop)

	if removed := RemoveNonReadOnlyTools(context.Background(), server); removed != 2 {
		t.Fatalf("RemoveNonReadOnlyTools() = %d, want 2", removed)
	}
	remaining, err := toolutil.ListRegisteredTools(context.Background(), server, "readonly-check")
	if err != nil {
		t.Fatalf("ListRegisteredTools() error = %v", err)
	}
	if len(remaining) != 1 || remaining[0].Name != "gitlab_read" {
		t.Fatalf("remaining tools = %v, want only gitlab_read", remaining)
	}
	if removed := RemoveNonReadOnlyTools(context.Background(), nil); removed != 0 {
		t.Fatalf("RemoveNonReadOnlyTools(nil server) = %d, want 0", removed)
	}
}

// TestWrapMutatingToolsForSafeMode_ReadOnlyToolPassesThrough verifies that
// read-only tools are not wrapped by SafeMode and still call the real handler.
func TestWrapMutatingToolsForSafeMode_ReadOnlyToolPassesThrough(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	called := false
	server.AddTool(&mcp.Tool{
		Name:        "gitlab_list_projects",
		Description: "List projects",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		InputSchema: &map[string]any{"type": "object"},
	}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		called = true
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "real result"}},
		}, nil
	})

	wrapped := WrapMutatingToolsForSafeMode(t.Context(), server)
	if wrapped != 0 {
		t.Fatalf("expected 0 tools wrapped, got %d", wrapped)
	}

	result := callTool(t, server, "gitlab_list_projects", nil)
	if !called {
		t.Fatal("expected real handler to be called for read-only tool")
	}
	text := extractText(t, result)
	if text != "real result" {
		t.Fatalf("expected 'real result', got %q", text)
	}
}

// TestWrapMutatingToolsForSafeMode_MutatingToolReturnsPreview verifies that
// mutating tools return a SafeModePreview instead of executing.
func TestWrapMutatingToolsForSafeMode_MutatingToolReturnsPreview(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	var mutatingCalls atomic.Int64
	server.AddTool(&mcp.Tool{
		Name:        "gitlab_create_issue",
		Description: "Create an issue",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false},
		InputSchema: &map[string]any{"type": "object"},
	}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		mutatingCalls.Add(1)
		return nil, errors.New("mutating handler must not run in safe mode")
	})

	wrapped := WrapMutatingToolsForSafeMode(t.Context(), server)
	if wrapped != 1 {
		t.Fatalf("expected 1 tool wrapped, got %d", wrapped)
	}

	args := json.RawMessage(`{"project_id":123,"title":"Bug report"}`)
	result := callTool(t, server, "gitlab_create_issue", args)

	if n := mutatingCalls.Load(); n != 0 {
		t.Errorf("mutating handler was called %d time(s) in safe mode", n)
	}
	// The preview IS an error result. The tool did not run, so it produced none
	// of the output its schema describes, and a tool that declares an
	// outputSchema must return structured results conforming to it. A plain
	// success carrying only prose would violate that on every mutating tool at
	// once. The preview is the card the text content carries, asserted whole.
	if !result.IsError {
		t.Fatal("safe mode intercepted the call without marking the result as an error, so a tool declaring an outputSchema returned neither structured content nor an error")
	}

	text := extractText(t, result)
	want := "## " + toolutil.EmojiStop + " Safe mode blocked gitlab_create_issue\n\n" +
		"- **Status**: blocked\n" +
		"- **Mode**: safe\n" +
		"- **Tool**: `gitlab_create_issue`\n" +
		"\n### Parameters\n\n" +
		"```json\n{\"project_id\":123,\"title\":\"Bug report\"}\n```\n" +
		"\n---\n\U0001F4A1 **Next steps:**\n- " + toolutil.SafeModeHint + "\n"
	if text != want {
		t.Errorf("preview card:\n got %q\nwant %q", text, want)
	}
	preview, isPreview := toolutil.ParseSafeModePreview(text)
	if !isPreview || preview.Tool != "gitlab_create_issue" || preview.Hint != toolutil.SafeModeHint {
		t.Errorf("ParseSafeModePreview() = %+v, %v; want the preview read back", preview, isPreview)
	}
	// The individual surface is the one an HTTP deployment started with
	// --safe-mode answers on as often as any other, and the hint it reads back
	// named only the stdio variable, which changes nothing while the flag
	// stands. It names both spellings, read back from the card as a client
	// sees it rather than from the constant.
	if !strings.Contains(preview.Hint, "--safe-mode=false") || !strings.Contains(preview.Hint, "GITLAB_MCP_SAFE_MODE=false") {
		t.Errorf("preview hint = %q, want it to name both --safe-mode=false and GITLAB_MCP_SAFE_MODE=false", preview.Hint)
	}
	var params map[string]any
	if err := json.Unmarshal(preview.Params, &params); err != nil {
		t.Fatalf("failed to unmarshal params: %v", err)
	}
	if params["project_id"] != float64(123) {
		t.Errorf("expected project_id 123, got %v", params["project_id"])
	}
}

// TestWrapMutatingToolsForSafeModeExcept_ExemptToolKeepsItsHandler verifies the
// exemption list: a mutating tool named there is left alone and still runs.
//
// It is what lets safe mode keep the flows that exist to ask the user something
// rather than to change GitLab: wrapping one of those would answer a
// confirmation prompt with a preview of itself.
func TestWrapMutatingToolsForSafeModeExcept_ExemptToolKeepsItsHandler(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	var calls atomic.Int64
	server.AddTool(&mcp.Tool{
		Name:        "gitlab_interactive_create_issue",
		Description: "Create an issue interactively",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false},
		InputSchema: &map[string]any{"type": "object"},
	}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ran"}}}, nil
	})

	exempt := map[string]struct{}{"gitlab_interactive_create_issue": {}}
	if wrapped := WrapMutatingToolsForSafeModeExcept(t.Context(), server, exempt, nil); wrapped != 0 {
		t.Fatalf("wrapped %d tool(s), want the exempt one left alone", wrapped)
	}

	result := callTool(t, server, "gitlab_interactive_create_issue", json.RawMessage(`{}`))

	if calls.Load() != 1 {
		t.Errorf("the exempt tool's handler ran %d time(s), want once", calls.Load())
	}
	if result.IsError {
		t.Errorf("result = %+v, want the tool's own answer rather than a safe-mode preview", result)
	}
}

// TestWrapMutatingToolsForSafeMode_NilAnnotations verifies that tools with nil
// annotations are treated as mutating and get wrapped.
func TestWrapMutatingToolsForSafeMode_NilAnnotations(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	var handlerCalls atomic.Int64
	server.AddTool(&mcp.Tool{
		Name:        "gitlab_delete_project",
		Description: "Delete a project",
		InputSchema: &map[string]any{"type": "object"},
	}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		handlerCalls.Add(1)
		return nil, errors.New("wrapped handler must not run in safe mode")
	})

	wrapped := WrapMutatingToolsForSafeMode(t.Context(), server)
	if wrapped != 1 {
		t.Fatalf("expected 1 tool wrapped, got %d", wrapped)
	}

	result := callTool(t, server, "gitlab_delete_project", nil)
	if n := handlerCalls.Load(); n != 0 {
		t.Errorf("wrapped handler was called %d time(s) in safe mode", n)
	}
	preview, isPreview := toolutil.ParseSafeModePreview(extractText(t, result))
	if !isPreview {
		t.Fatalf("safe mode did not answer with a preview card: %s", extractText(t, result))
	}
	if preview.Status != "blocked" {
		t.Errorf("expected status 'blocked', got %q", preview.Status)
	}
}

// TestWrapMutatingToolsForSafeMode_MixedTools verifies that only mutating tools
// are wrapped when a mix of read-only and mutating tools are registered.
func TestWrapMutatingToolsForSafeMode_MixedTools(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})

	readOnlyCalled := false
	server.AddTool(&mcp.Tool{
		Name:        "gitlab_get_issue",
		Description: "Get an issue",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		InputSchema: &map[string]any{"type": "object"},
	}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		readOnlyCalled = true
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "issue data"}},
		}, nil
	})

	var mutatingCalls atomic.Int64
	server.AddTool(&mcp.Tool{
		Name:        "gitlab_update_issue",
		Description: "Update an issue",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false},
		InputSchema: &map[string]any{"type": "object"},
	}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		mutatingCalls.Add(1)
		return nil, errors.New("mutating handler must not run in safe mode")
	})

	wrapped := WrapMutatingToolsForSafeMode(t.Context(), server)
	if wrapped != 1 {
		t.Fatalf("expected 1 tool wrapped, got %d", wrapped)
	}

	result := callTool(t, server, "gitlab_get_issue", nil)
	if !readOnlyCalled {
		t.Fatal("read-only handler should have been called")
	}
	if extractText(t, result) != "issue data" {
		t.Fatalf("unexpected read-only result: %s", extractText(t, result))
	}

	result = callTool(t, server, "gitlab_update_issue", nil)
	if n := mutatingCalls.Load(); n != 0 {
		t.Errorf("mutating handler was called %d time(s) in safe mode", n)
	}
	preview, isPreview := toolutil.ParseSafeModePreview(extractText(t, result))
	if !isPreview {
		t.Fatalf("safe mode did not answer with a preview card: %s", extractText(t, result))
	}
	if preview.Tool != "gitlab_update_issue" {
		t.Errorf("expected tool 'gitlab_update_issue', got %q", preview.Tool)
	}
}

// TestSafeModeHandler_RecordsTheInterceptionAsARefusal verifies that an
// individual tool intercepted by safe mode reaches telemetry as a safe_mode
// refusal, as the dispatcher surfaces' previews already did, rather than as an
// ordinary failing call nobody can count.
func TestSafeModeHandler_RecordsTheInterceptionAsARefusal(t *testing.T) {
	recorder := recordSpans(t)
	handler := mcpotel.Middleware(mcpotel.Options{Surface: "individual"})(
		func(ctx context.Context, _ string, req mcp.Request) (mcp.Result, error) {
			return safeModeHandler("gitlab_issue_create", nil)(ctx, req.(*mcp.CallToolRequest))
		},
	)
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "gitlab_issue_create", Arguments: json.RawMessage(`{"project_id":"1"}`)}}
	if _, err := handler(context.Background(), "tools/call", req); err != nil {
		t.Fatalf("tools/call error = %v", err)
	}

	spans := recorder.Ended()
	if len(spans) != 1 {
		t.Fatalf("recorded %d spans, want 1", len(spans))
	}
	if got := spanString(spans[0], mcpotel.AttrRefusalReason); got != toolutil.RefusalSafeMode {
		t.Errorf("refusal reason = %q, want %q", got, toolutil.RefusalSafeMode)
	}
}

// TestSafeModeHandler_MarshalError verifies invalid raw arguments are surfaced
// as an MCP tool error result rather than a Go error.
func TestSafeModeHandler_MarshalError(t *testing.T) {
	handler := safeModeHandler("gitlab_bad_args", nil)
	result, err := handler(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
		Name:      "gitlab_bad_args",
		Arguments: json.RawMessage(`{`),
	}})
	if err != nil {
		t.Fatalf("safeModeHandler() error = %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("safeModeHandler() result = %+v, want error result", result)
	}
	if text := extractText(t, result); text != "safe mode: failed to marshal preview" {
		t.Fatalf("safe mode text = %q", text)
	}
}

// callTool invokes a tool via an ephemeral in-memory MCP session and returns
// the result.
func callTool(t *testing.T, server *mcp.Server, name string, args json.RawMessage) *mcp.CallToolResult {
	t.Helper()
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()

	sess, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { sess.Close() })

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-caller", Version: "0"}, nil)
	clientSess, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { clientSess.Close() })

	result, err := clientSess.CallTool(ctx, &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		t.Fatalf("CallTool(%s) error: %v", name, err)
	}
	return result
}

// extractText returns the text from the first TextContent in a CallToolResult.
func extractText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if len(result.Content) == 0 {
		t.Fatal("expected at least one content item")
	}
	tc, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("expected TextContent, got %T", result.Content[0])
	}
	return tc.Text
}

// TestSafeModeAndReadOnlyFilters_WithoutAServer_ChangeNothing covers what both
// registration-time filters do when the surface cannot be listed.
//
// They work by listing the registered tools through an ephemeral in-memory
// session, and that inspection is the one thing that can fail. Reporting zero
// is the honest answer — nothing was wrapped, nothing was removed — and it is
// logged rather than swallowed, because a deployment that asked for safe mode
// and silently got none is worse than one that fails.
func TestSafeModeAndReadOnlyFilters_WithoutAServer_ChangeNothing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		apply func() int
	}{
		{name: "safe mode wraps nothing", apply: func() int { return WrapMutatingToolsForSafeMode(context.Background(), nil) }},
		{name: "safe mode with exemptions wraps nothing", apply: func() int {
			return WrapMutatingToolsForSafeModeExcept(context.Background(), nil, map[string]struct{}{"gitlab_issue": {}}, nil)
		}},
		{name: "read-only removes nothing", apply: func() int { return RemoveNonReadOnlyTools(context.Background(), nil) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.apply(); got != 0 {
				t.Errorf("filter reported %d tools changed on a server it could not inspect", got)
			}
		})
	}
}

// TestSafeMode_SecretParams_RedactedOnEverySurface verifies issue 2000 on the
// real catalog: a blocked call to an action whose input declares secrets is
// previewed with each of them redacted and everything else as sent, on the
// dispatcher surfaces (the catalog's per-action preview the meta and dynamic
// tools run), on the individual surface as the server wraps it after
// registration, and on the individual handler's own safe-mode branch. The
// offline export's secret sits one object down, inside the configuration the
// call names, and the CI/CD variable's at the top.
func TestSafeMode_SecretParams_RedactedOnEverySurface(t *testing.T) {
	catalog, err := BuildActionCatalog(UnboundClient(false), ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	previewed := catalog.WithSafeModePreviews()
	inputTypes := SafeModeInputTypes(config.ToolSurfaceIndividual, catalog)
	cases := []struct {
		action  actioncatalog.ActionID
		tool    string
		params  string
		secrets []string
		kept    []string
	}{
		{
			action:  "ci_variable.create",
			tool:    "gitlab_ci_variable_create",
			params:  `{"project_id":"7","key":"DEPLOY_KEY","value":"s3cr3t-v4lue"}`,
			secrets: []string{"s3cr3t-v4lue"},
			kept:    []string{"DEPLOY_KEY"},
		},
		{
			action:  "admin.offline_export_create",
			tool:    "gitlab_admin_offline_export_create",
			params:  `{"bucket":"exports","aws_s3_configuration":{"aws_access_key_id":"AKIAEXAMPLE","aws_secret_access_key":"wJalrXUtnFEMIexample","region":"eu-west-1"},"entities":[{"full_path":"my-group"}]}`,
			secrets: []string{"wJalrXUtnFEMIexample"},
			kept:    []string{"AKIAEXAMPLE", "my-group"},
		},
	}
	for _, tc := range cases {
		t.Run(string(tc.action), func(t *testing.T) {
			t.Run("dispatcher", func(t *testing.T) {
				echoed := dispatcherSafeModePreview(t, previewed, tc.action, tc.params)
				checkSecretPreview(t, "dispatcher", echoed, tc.secrets, tc.kept)
			})
			t.Run("individual wrapped", func(t *testing.T) {
				if inputTypes[tc.tool] == nil {
					t.Fatalf("SafeModeInputTypes names no input type for %s", tc.tool)
				}
				server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
				RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{AllowedToolNames: []string{tc.tool}})
				if wrapped := WrapMutatingToolsForSafeModeExcept(t.Context(), server, nil, inputTypes); wrapped != 1 {
					t.Fatalf("wrapped %d tools, want %s alone", wrapped, tc.tool)
				}
				checkSecretPreview(t, "individual", extractText(t, callTool(t, server, tc.tool, json.RawMessage(tc.params))), tc.secrets, tc.kept)
			})
			t.Run("individual handler", func(t *testing.T) {
				server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
				RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{AllowedToolNames: []string{tc.tool}, SafeMode: true})
				checkSecretPreview(t, "individual", extractText(t, callTool(t, server, tc.tool, json.RawMessage(tc.params))), tc.secrets, tc.kept)
			})
		})
	}
}

// dispatcherSafeModePreview runs the previewed catalog's handler for action
// with the JSON object rawParams, as the meta and dynamic dispatchers do, and
// returns the Markdown card of the preview it answers with.
func dispatcherSafeModePreview(t *testing.T, previewed *actioncatalog.Catalog, id actioncatalog.ActionID, rawParams string) string {
	t.Helper()
	var params map[string]any
	if err := json.Unmarshal([]byte(rawParams), &params); err != nil {
		t.Fatalf("params: %v", err)
	}
	action, ok := previewed.Action(id)
	if !ok {
		t.Fatalf("catalog has no action %s", id)
	}
	result, err := action.Route.Handler(t.Context(), params)
	if err != nil {
		t.Fatalf("preview error = %v", err)
	}
	preview, isPreview := result.(toolutil.SafeModePreview)
	if !isPreview {
		t.Fatalf("result = %T, want a safe-mode preview", result)
	}
	return toolutil.FormatSafeModePreviewMarkdown(preview)
}

// checkSecretPreview holds the preview text echoed on surface to carrying
// none of secrets, the redaction placeholder, and every value of kept.
func checkSecretPreview(t *testing.T, surface, echoed string, secrets, kept []string) {
	t.Helper()
	for _, secret := range secrets {
		if strings.Contains(echoed, secret) {
			t.Errorf("%s preview echoes the secret %q:\n%s", surface, secret, echoed)
		}
	}
	if !strings.Contains(echoed, toolutil.RedactedSecretValue) {
		t.Errorf("%s preview carries no %s placeholder:\n%s", surface, toolutil.RedactedSecretValue, echoed)
	}
	for _, value := range kept {
		if !strings.Contains(echoed, value) {
			t.Errorf("%s preview dropped %q, which is not secret:\n%s", surface, value, echoed)
		}
	}
}

// TestSafeModeInputTypes_MapsWhatTheWrapperCanWrap verifies the map
// [WrapMutatingToolsForSafeModeExcept] redacts by: every standalone utility
// on every surface, by its tool name, and on the individual surface every
// projected tool to the input of the action registration bound it to, the
// first in registration order, so a name two actions declare redacts by the
// action that runs. The meta surface maps no catalog group, since its
// dispatchers are exempt from wrapping and preview per action.
func TestSafeModeInputTypes_MapsWhatTheWrapperCanWrap(t *testing.T) {
	catalog, err := BuildActionCatalog(UnboundClient(false), ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	individual := SafeModeInputTypes(config.ToolSurfaceIndividual, catalog)
	meta := SafeModeInputTypes(config.ToolSurfaceMeta, catalog)
	for _, spec := range StandaloneSurfaceToolSpecs(UnboundClient(false)) {
		t.Run(spec.Name, func(t *testing.T) {
			for surface, types := range map[string]map[string]reflect.Type{"individual": individual, "meta": meta} {
				t.Run(surface, func(t *testing.T) {
					if got := types[spec.Name]; got != spec.Route.InputType {
						t.Errorf("%s maps %s to %v, want %v", surface, spec.Name, got, spec.Route.InputType)
					}
				})
			}
		})
	}
	bound := map[string]bool{}
	for _, action := range individualRegistrationOrder(catalog) {
		name := strings.TrimSpace(action.IndividualTool.Name)
		if name == "" || bound[name] {
			continue
		}
		bound[name] = true
		if individual[name] != action.Route.InputType {
			t.Errorf("individual maps %s to %v, want the input of %s, %v", name, individual[name], action.ID, action.Route.InputType)
		}
	}
	if _, mapped := meta["gitlab_ci_variable"]; mapped {
		t.Error("meta maps the gitlab_ci_variable dispatcher, which the wrapper exempts")
	}
}

// secretNameTokens are the words of a JSON field name that say the field
// carries a credential, matched against the name split at its underscores.
var secretNameTokens = map[string]bool{
	"token": true, "tokens": true, "password": true, "passwords": true, "secret": true, "secrets": true,
	"passphrase": true, "credential": true, "credentials": true, "apikey": true, "cvc": true, "cvv": true,
}

// secretNameSubstrings are the multi-word spellings of a credential that no
// single token of the name says alone.
var secretNameSubstrings = []string{"api_key", "private_key", "access_key", "json_key", "card_number", "service_account_key", "secret_key", "webhook_url"}

// secretNameMetadataSuffixes are the last words of a name that is about a
// credential rather than the credential itself: its ID, its expiry, its name,
// its type, its scopes or a switch.
var secretNameMetadataSuffixes = map[string]bool{
	"id": true, "ids": true, "at": true, "name": true, "names": true, "type": true, "types": true,
	"scope": true, "scopes": true, "enabled": true, "description": true, "days": true, "count": true,
}

// secretNamedFieldExceptions are the input fields named like a credential
// that do not carry one, by declaring type and JSON name, each with the
// reason. An entry that names no field of any input fails the gate, so the
// list cannot outlive the fields it excuses.
var secretNamedFieldExceptions = map[string]string{
	"toolutil.KeysetPaginationInput.page_token":                  "the opaque keyset cursor GitLab returned for the next page, which grants nothing a caller could not list again",
	"workitemrest.CursorPage.page_token":                         "the opaque keyset cursor GitLab returned for the next page, which grants nothing a caller could not list again",
	"organizations.UserListInput.page_token":                     "the opaque keyset cursor GitLab returned for the next page, which grants nothing a caller could not list again",
	"packages.PipelineListInput.page_token":                      "the opaque keyset cursor GitLab returned for the next page, which grants nothing a caller could not list again",
	"pipelines.ListMineInput.page_token":                         "the opaque keyset cursor GitLab returned for the next page, which grants nothing a caller could not list again",
	"orbit.EntityContextInput.tokens":                            "references to GitLab objects such as WorkItem[1], which the Orbit API calls tokens",
	"projects.UpdateInput.ci_id_token_sub_claim_components":      "the names of the claims GitLab builds an ID token's sub claim from, not a token",
	"uploads.DeleteBySecretInput.secret":                         "the path segment GitLab names an upload by, printed in every Markdown link to the file; it identifies the file and grants nothing the link does not",
	"uploads.DownloadBySecretInput.secret":                       "the path segment GitLab names an upload by, printed in every Markdown link to the file; it identifies the file and grants nothing the link does not",
	"groupmarkdownuploads.DeleteBySecretAndFilenameInput.secret": "the path segment GitLab names an upload by, printed in every Markdown link to the file; it identifies the file and grants nothing the link does not",
	"groupmarkdownuploads.DownloadBySecretInput.secret":          "the path segment GitLab names an upload by, printed in every Markdown link to the file; it identifies the file and grants nothing the link does not",
}

// secretNamedField reports whether the field jsonName of the struct declaring
// is named like a credential: one of its words is a credential word, or it
// carries a credential's multi-word spelling, and its last word does not make
// it metadata about one. A field named value is a credential when the struct
// declaring it is a CI/CD variable, whose value is the secret GitLab masks, or
// a webhook's URL variable or custom header, which GitLab stores write-only
// because they carry the receiver's credentials.
func secretNamedField(declaring reflect.Type, jsonName string) bool {
	name := strings.ToLower(jsonName)
	if name == "value" {
		declaringName := strings.ToLower(declaring.String())
		return strings.Contains(declaringName, "variable") || strings.Contains(declaringName, "header")
	}
	words := strings.Split(name, "_")
	if secretNameMetadataSuffixes[words[len(words)-1]] {
		return false
	}
	for _, word := range words {
		if secretNameTokens[word] {
			return true
		}
	}
	for _, spelling := range secretNameSubstrings {
		if strings.Contains(name, spelling) {
			return true
		}
	}
	return false
}

// secretFieldCarrier reports whether a field of type ft can carry a
// credential's text: a string, a list or map of them, or a value of any type.
// A switch or a number named like a credential is about one.
func secretFieldCarrier(ft reflect.Type) bool {
	for ft.Kind() == reflect.Pointer {
		ft = ft.Elem()
	}
	switch ft.Kind() {
	case reflect.String, reflect.Interface:
		return true
	case reflect.Slice, reflect.Array, reflect.Map:
		return secretFieldCarrier(ft.Elem())
	}
	return false
}

// untaggedSecretFields walks rt as encoding/json decodes into it and reports
// every field named like a credential that does not carry the secret tag, by
// declaring type and JSON name. seen holds every such key met, tagged or not,
// so the caller can tell a stale exception.
func untaggedSecretFields(rt reflect.Type, visiting map[reflect.Type]bool, seen map[string]bool, report func(key string)) {
	for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice || rt.Kind() == reflect.Array || rt.Kind() == reflect.Map {
		rt = rt.Elem()
	}
	if rt.Kind() != reflect.Struct || visiting[rt] {
		return
	}
	visiting[rt] = true
	defer delete(visiting, rt)
	for field := range rt.Fields() {
		if field.PkgPath != "" && !field.Anonymous {
			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if field.Anonymous && name == "" {
			untaggedSecretFields(field.Type, visiting, seen, report)
			continue
		}
		if name == "" {
			name = field.Name
		}
		if toolutil.IsSecretField(field) {
			continue
		}
		if secretNamedField(rt, name) && secretFieldCarrier(field.Type) {
			key := rt.String() + "." + name
			seen[key] = true
			if _, excused := secretNamedFieldExceptions[key]; !excused {
				report(key)
			}
			continue
		}
		untaggedSecretFields(field.Type, visiting, seen, report)
	}
}

// TestActionInputs_SecretNamedFields_CarryTheSecretTag holds every input type
// any action of either instance class takes, the gitlab_server group's and
// the standalone utilities' included, to declaring its credentials: a field
// whose name says it carries a token, a password, a key or a CI/CD variable's
// value carries `secret:"true"` or is excused in secretNamedFieldExceptions
// with the reason it does not. The tag is what a safe-mode preview redacts and
// what the served input schema marks writeOnly, so a credential left untagged
// is echoed back in the preview of a blocked call (issue 2000).
func TestActionInputs_SecretNamedFields_CarryTheSecretTag(t *testing.T) {
	seen := map[string]bool{}
	missing := map[string][]string{}
	// sequential: collects the fields of both instance classes into one map, which the subtests below report once per field
	for _, dotcom := range []bool{false, true} {
		for _, group := range everyDeclaringSpecGroup(t, UnboundClient(dotcom)) {
			for _, spec := range group.Actions {
				if spec.Route.InputType == nil {
					continue
				}
				untaggedSecretFields(spec.Route.InputType, map[reflect.Type]bool{}, seen, func(key string) {
					action := group.ToolName + " " + spec.Name
					if !slices.Contains(missing[key], action) {
						missing[key] = append(missing[key], action)
					}
				})
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(missing)) {
		t.Run(key, func(t *testing.T) {
			t.Errorf("%s is named like a credential and carries no secret:\"true\" tag (taken by %s); tag it, or excuse it in secretNamedFieldExceptions with the reason it carries none",
				key, strings.Join(missing[key], ", "))
		})
	}
	for _, key := range slices.Sorted(maps.Keys(secretNamedFieldExceptions)) {
		t.Run("exception "+key, func(t *testing.T) {
			if !seen[key] {
				t.Errorf("secretNamedFieldExceptions excuses %s, which no action input declares untagged; remove the entry", key)
			}
		})
	}
}
