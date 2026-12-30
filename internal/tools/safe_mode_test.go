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
	"net/http"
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
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/systemhooks"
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
			return safeModeHandler("gitlab_issue_create", toolutil.ActionRoute{})(ctx, req.(*mcp.CallToolRequest))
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
	handler := safeModeHandler("gitlab_bad_args", toolutil.ActionRoute{})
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
// call names, the compliance control's inside an element of a list, and the
// CI/CD variable's at the top.
func TestSafeMode_SecretParams_RedactedOnEverySurface(t *testing.T) {
	catalog, err := BuildActionCatalog(UnboundClient(false), ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	previewed := catalog.WithSafeModePreviews()
	routes := SafeModeRoutes(config.ToolSurfaceIndividual, catalog)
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
		{
			action: "compliance.requirement_create",
			tool:   "gitlab_compliance_requirement_create",
			params: `{"framework_id":7,"name":"Reviews","description":"Every change is reviewed","controls":[` +
				`{"name":"external_control","control_type":"external","external_url":"https://audit.example/gitlab","secret_token":"hm4c-s3cr3t"}]}`,
			secrets: []string{"hm4c-s3cr3t"},
			kept:    []string{"Every change is reviewed", "audit.example"},
		},
		{
			action:  "external_status_check.create_project",
			tool:    "gitlab_create_project_external_status_check",
			params:  `{"project_id":"7","name":"Audit","external_url":"https://svc:url-p4ss@check.example/status?token=url-t0ken"}`,
			secrets: []string{"url-p4ss", "url-t0ken"},
			kept:    []string{"Audit", "check.example/status"},
		},
		{
			action:  "external_status_check.update_project",
			tool:    "gitlab_update_project_external_status_check",
			params:  `{"project_id":"7","check_id":3,"name":"Audit","external_url":"https://svc:url-p4ss@check.example/status?token=url-t0ken"}`,
			secrets: []string{"url-p4ss", "url-t0ken"},
			kept:    []string{"Audit", "check.example/status"},
		},
		{
			action: "admin.offline_import_create",
			tool:   "gitlab_admin_offline_import_create",
			params: `{"bucket":"exports","export_prefix":"2026-export","s3_compatible_configuration":{"aws_access_key_id":"AKIAEXAMPLE","aws_secret_access_key":"wJalrXUtnFEMIexample","region":"eu-west-1","endpoint":"https://store:end-p4ss@minio.example/s3?sig=end-s1g"},` +
				`"entities":[{"source_type":"group_entity","source_full_path":"my-group","destination_namespace":"imported"}]}`,
			secrets: []string{"wJalrXUtnFEMIexample", "end-p4ss", "end-s1g"},
			kept:    []string{"AKIAEXAMPLE", "minio.example/s3", "my-group"},
		},
		{
			action:  "project.integration_set_jira",
			tool:    "gitlab_set_jira_integration",
			params:  `{"project_id":"7","url":"https://web:jira-p4ss@jira.example/base","api_url":"https://api.jira.example/rest?key=jira-k3y","username":"bot","password":"jira-t0ken"}`,
			secrets: []string{"jira-p4ss", "jira-k3y", "jira-t0ken"},
			kept:    []string{"jira.example/base", "api.jira.example/rest", "bot"},
		},
		{
			action:  "project.integration_set_group_datadog",
			tool:    "gitlab_set_group_datadog_integration",
			params:  `{"group_id":"7","api_key":"dd-k3y","api_url":"https://dd:dd-p4ss@api.datadog.example/v1?token=dd-t0ken","datadog_env":"production"}`,
			secrets: []string{"dd-k3y", "dd-p4ss", "dd-t0ken"},
			kept:    []string{"api.datadog.example/v1", "production"},
		},
	}
	for _, tc := range cases {
		t.Run(string(tc.action), func(t *testing.T) {
			t.Run("dispatcher", func(t *testing.T) {
				echoed := dispatcherSafeModePreview(t, previewed, tc.action, tc.params)
				checkSecretPreview(t, "dispatcher", echoed, tc.secrets, tc.kept)
			})
			t.Run("individual wrapped", func(t *testing.T) {
				if routes[tc.tool].InputType == nil {
					t.Fatalf("SafeModeRoutes names no input type for %s", tc.tool)
				}
				server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
				RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{AllowedToolNames: []string{tc.tool}})
				if wrapped := WrapMutatingToolsForSafeModeExcept(t.Context(), server, nil, routes); wrapped != 1 {
					t.Fatalf("wrapped %d tools, want %s alone", wrapped, tc.tool)
				}
				checkSecretPreview(t, "individual", extractText(t, callTool(t, server, tc.tool, json.RawMessage(tc.params))), tc.secrets, tc.kept)
				checkUnvalidatedArgumentsPreview(t, server, tc.tool, tc.params, tc.secrets, tc.kept)
			})
			t.Run("individual handler", func(t *testing.T) {
				server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
				RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{AllowedToolNames: []string{tc.tool}, SafeMode: true})
				checkSecretPreview(t, "individual", extractText(t, callTool(t, server, tc.tool, json.RawMessage(tc.params))), tc.secrets, tc.kept)
			})
		})
	}
}

// checkUnvalidatedArgumentsPreview calls the wrapped tool with arguments the
// SDK hands a raw handler without validating them: the call's object sent as
// a JSON string, as some clients send it, which must be previewed as that
// object with its secrets redacted, and the secrets sent as an array, which
// must not be echoed at all.
func checkUnvalidatedArgumentsPreview(t *testing.T, server *mcp.Server, tool, params string, secrets, kept []string) {
	t.Helper()
	stringified, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal params as a string: %v", err)
	}
	checkSecretPreview(t, "individual, stringified arguments", extractText(t, callTool(t, server, tool, stringified)), secrets, kept)
	array, err := json.Marshal(secrets)
	if err != nil {
		t.Fatalf("marshal secrets as an array: %v", err)
	}
	echoed := extractText(t, callTool(t, server, tool, array))
	for _, secret := range secrets {
		if strings.Contains(echoed, secret) {
			t.Errorf("individual preview of array arguments echoes the secret %q:\n%s", secret, echoed)
		}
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

// TestSafeModeRoutes_MapsWhatTheWrapperCanWrap verifies the map
// [WrapMutatingToolsForSafeModeExcept] redacts by: every standalone utility
// on every surface, by its tool name, and on the individual surface every
// projected tool to the input of the action registration bound it to, the
// first in registration order, so a name two actions declare redacts by the
// action that runs. The meta surface maps no catalog group, since its
// dispatchers are exempt from wrapping and preview per action.
func TestSafeModeRoutes_MapsWhatTheWrapperCanWrap(t *testing.T) {
	catalog, err := BuildActionCatalog(UnboundClient(false), ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	individual := routeInputTypes(SafeModeRoutes(config.ToolSurfaceIndividual, catalog))
	meta := routeInputTypes(SafeModeRoutes(config.ToolSurfaceMeta, catalog))
	for _, spec := range StandaloneSurfaceToolSpecs(UnboundClient(false)) {
		t.Run(spec.Name, func(t *testing.T) {
			for surface, types := range map[string]map[string]reflect.Type{"individual": individual, "meta": meta} {
				t.Run(surface, func(t *testing.T) {
					// A missing entry and a nil type both leave the wrapper
					// echoing the tool's arguments unredacted, and a nil
					// InputType on the spec would compare equal to either.
					got, mapped := types[spec.Name]
					if !mapped || got == nil {
						t.Fatalf("%s maps %s to no input type (mapped %v), so its preview echoes every argument", surface, spec.Name, mapped)
					}
					if got != spec.Route.InputType {
						t.Errorf("%s maps %s to %v, want %v", surface, spec.Name, got, spec.Route.InputType)
					}
				})
			}
		})
	}
	checkIndividualMapAgainstRegistration(t, catalog, individual)
	if _, mapped := meta["gitlab_ci_variable"]; mapped {
		t.Error("meta maps the gitlab_ci_variable dispatcher, which the wrapper exempts")
	}
}

// TestSafeModeRoutes_IndividualWithoutACatalog_MapsTheStandaloneToolsAlone
// verifies that a server built with no catalog still redacts the previews of
// the utilities registered beside it, rather than failing on the absent one.
func TestSafeModeRoutes_IndividualWithoutACatalog_MapsTheStandaloneToolsAlone(t *testing.T) {
	got := routeInputTypes(SafeModeRoutes(config.ToolSurfaceIndividual, nil))
	want := map[string]reflect.Type{}
	for _, spec := range StandaloneSurfaceToolSpecs(UnboundClient(false)) {
		want[spec.Name] = spec.Route.InputType
	}
	if len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("SafeModeRoutes(individual, nil) maps %v, want the standalone tools alone: %v", got, want)
	}
}

// routeInputTypes returns the input type of each route of routes, by tool
// name, which is what the preview redacts by.
func routeInputTypes(routes map[string]toolutil.ActionRoute) map[string]reflect.Type {
	types := make(map[string]reflect.Type, len(routes))
	for name, route := range routes {
		types[name] = route.InputType
	}
	return types
}

// TestSafeMode_UnservableEnum_RefusedOnTheWrappedIndividualTool verifies
// issue 1508 on the individual surface as the server serves it in safe mode,
// where the wrapper replaces the catalog handler and its enum guard: a member
// added with an access level no served schema lists (35) is refused as the
// guard refuses it, whether the arguments come as an object or as a JSON
// string holding one, rather than previewed as a call that would run, while a
// level the enum lists is previewed.
func TestSafeMode_UnservableEnum_RefusedOnTheWrappedIndividualTool(t *testing.T) {
	catalog, err := BuildActionCatalog(UnboundClient(false), ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	const tool = "gitlab_project_member_add"
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{AllowedToolNames: []string{tool}})
	if wrapped := WrapMutatingToolsForSafeModeExcept(t.Context(), server, nil, SafeModeRoutes(config.ToolSurfaceIndividual, catalog)); wrapped != 1 {
		t.Fatalf("wrapped %d tools, want %s alone", wrapped, tool)
	}
	object := `{"project_id":"7","user_id":3,"access_level":35}`
	stringified, err := json.Marshal(object)
	if err != nil {
		t.Fatalf("marshal arguments as a string: %v", err)
	}
	cases := []struct {
		name      string
		arguments json.RawMessage
		refused   bool
	}{
		{name: "level no served schema lists", arguments: json.RawMessage(object), refused: true},
		{name: "level no served schema lists, stringified", arguments: stringified, refused: true},
		{name: "level the enum lists", arguments: json.RawMessage(`{"project_id":"7","user_id":3,"access_level":30}`)},
		{name: "arguments that hold no object", arguments: json.RawMessage(`[35]`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := extractText(t, callTool(t, server, tool, tc.arguments))
			previewed := strings.Contains(text, toolutil.SafeModeHint)
			if previewed == tc.refused {
				t.Errorf("%s answered (previewed %v), want refused %v:\n%s", tool, previewed, tc.refused, text)
			}
			if tc.refused && !strings.Contains(text, "access_level") {
				t.Errorf("%s refusal does not name access_level:\n%s", tool, text)
			}
		})
	}
}

// checkIndividualMapAgainstRegistration holds the individual map to what
// registration did rather than to a rerun of the loop that builds it: it
// registers catalog as the individual surface does and, for every tool name,
// finds the action whose projection is the tool registration served, by its
// input schema, and requires the map to name that action's input type. A name
// two actions declare is where the two could part, so at least one such name
// must be met.
func checkIndividualMapAgainstRegistration(t *testing.T, catalog *actioncatalog.Catalog, individual map[string]reflect.Type) {
	t.Helper()
	opts := IndividualCatalogRegisterOptions{IncludeStandaloneUtilities: true}
	// One page holds the whole Ultimate surface, as cmd/server sets it.
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{PageSize: 2000, SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(server, catalog, opts)
	tools, err := toolutil.ListRegisteredTools(t.Context(), server, "safe-mode-map")
	if err != nil {
		t.Fatalf("ListRegisteredTools() error = %v", err)
	}
	served := map[string]string{}
	for _, tool := range tools {
		served[tool.Name] = canonicalSchemaJSON(t, tool.InputSchema)
	}
	candidates := map[string][]actioncatalog.Action{}
	for _, action := range individualRegistrationOrder(catalog) {
		if name := strings.TrimSpace(action.IndividualTool.Name); name != "" {
			candidates[name] = append(candidates[name], action)
		}
	}
	shared := 0
	for _, name := range slices.Sorted(maps.Keys(candidates)) {
		schema, registered := served[name]
		if !registered {
			t.Errorf("registration served no tool %s, which the catalog projects", name)
			continue
		}
		if len(candidates[name]) == 1 {
			if individual[name] != candidates[name][0].Route.InputType {
				t.Errorf("individual maps %s to %v, want the input of %s, %v", name, individual[name], candidates[name][0].ID, candidates[name][0].Route.InputType)
			}
			continue
		}
		shared++
		t.Run("shared "+name, func(t *testing.T) {
			checkSharedToolNameMapping(t, name, schema, candidates[name], individual[name], opts)
		})
	}
	if shared == 0 {
		t.Error("no tool name is declared by two actions, so nothing tells the map from a rerun of its own loop; check what the catalog declares")
	}
}

// checkSharedToolNameMapping requires mapped, the input type the individual
// map names for the tool name several candidates declare, to be the input of
// a candidate whose projection is the input schema registration served.
func checkSharedToolNameMapping(t *testing.T, name, servedSchema string, candidates []actioncatalog.Action, mapped reflect.Type, opts IndividualCatalogRegisterOptions) {
	t.Helper()
	var bound []reflect.Type
	var ids []string
	for _, action := range candidates {
		if canonicalSchemaJSON(t, mustIndividualToolFromCatalogAction(action, nil, opts).InputSchema) == servedSchema {
			bound = append(bound, action.Route.InputType)
			ids = append(ids, string(action.ID))
		}
	}
	if len(bound) == 0 {
		t.Fatalf("no action declaring %s projects the input schema registration served", name)
	}
	if !slices.Contains(bound, mapped) {
		t.Errorf("individual maps %s to %v, want the input of the action registration bound, %v (%s)", name, mapped, bound, strings.Join(ids, ", "))
	}
}

// canonicalSchemaJSON encodes schema as JSON with its members in one order,
// so a schema read back from tools/list compares equal to the one a
// projection builds.
func canonicalSchemaJSON(t *testing.T, schema any) string {
	t.Helper()
	encoded, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	var decoded any
	if err = json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}
	canonical, err := json.Marshal(decoded)
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	return string(canonical)
}

// secretNamedFieldExceptions are the input fields the gate reads as carrying
// a credential that do not carry one, by declaring type and JSON name, each
// with the reason. An entry that names no field of any input fails the gate,
// so the list cannot outlive the fields it excuses.
var secretNamedFieldExceptions = map[string]string{
	"toolutil.KeysetPaginationInput.page_token":                  "the opaque keyset cursor GitLab returned for the next page, which grants nothing a caller could not list again",
	"workitemrest.CursorPage.page_token":                         "the opaque keyset cursor GitLab returned for the next page, which grants nothing a caller could not list again",
	"compliancepolicy.PolicyPageInput.page_token":                "the opaque keyset cursor GitLab returned for the next page, which grants nothing a caller could not list again",
	"cicatalog.BundledComponentListInput.page_token":             "the opaque keyset cursor GitLab returned for the next page, which grants nothing a caller could not list again",
	"organizations.UserListInput.page_token":                     "the opaque keyset cursor GitLab returned for the next page, which grants nothing a caller could not list again",
	"packages.PipelineListInput.page_token":                      "the opaque keyset cursor GitLab returned for the next page, which grants nothing a caller could not list again",
	"pipelines.ListMineInput.page_token":                         "the opaque keyset cursor GitLab returned for the next page, which grants nothing a caller could not list again",
	"orbit.EntityContextInput.tokens":                            "references to GitLab objects such as WorkItem[1], which the Orbit API calls tokens",
	"projects.UpdateInput.ci_id_token_sub_claim_components":      "the names of the claims GitLab builds an ID token's sub claim from, not a token",
	"uploads.DeleteBySecretInput.secret":                         "the path segment GitLab names an upload by, printed in every Markdown link to the file; it identifies the file and grants nothing the link does not",
	"uploads.DownloadBySecretInput.secret":                       "the path segment GitLab names an upload by, printed in every Markdown link to the file; it identifies the file and grants nothing the link does not",
	"groupmarkdownuploads.DeleteBySecretAndFilenameInput.secret": "the path segment GitLab names an upload by, printed in every Markdown link to the file; it identifies the file and grants nothing the link does not",
	"groupmarkdownuploads.DownloadBySecretInput.secret":          "the path segment GitLab names an upload by, printed in every Markdown link to the file; it identifies the file and grants nothing the link does not",
	"issues.MetricImageUploadInput.url":                          "the link GitLab shows beside the metric image to every reader of the issue; GitLab fetches nothing from it",
	"alertmanagement.UploadMetricImageInput.url":                 "the link GitLab shows beside the metric image to every reader of the alert; GitLab fetches nothing from it",
	"cicatalog.PublishComponent.spec":                            "the component's spec header, the input declarations every user of the published component reads",
	"compliancepolicy.PolicyCreateFields.policy_scope":           "the projects, groups and frameworks a policy applies to, which GitLab compiles into scope_rego",
	"compliancepolicy.PolicyUpdateFields.policy_scope":           "the projects, groups and frameworks a policy applies to, which GitLab compiles into scope_rego",
	"vulnerabilities.AdvancedFilterInput.authorization":          "a filter over the privileges a component requires, one of STANDARD, ELEVATED and UNKNOWN",
	"vulnerabilities.GroupExportCreateInput.report_data":         "the report components a PDF embeds, keys GitLab defines and discards when unknown",
	"vulnerabilities.ProjectExportCreateInput.report_data":       "the report components a PDF embeds, keys GitLab defines and discards when unknown",
	"workitemsavedviews.CreateInput.display_settings":            "a saved view's UI layout, whose camelCase keys GitLab validates and refuses when unknown",
	"workitemsavedviews.UpdateInput.display_settings":            "a saved view's UI layout, whose camelCase keys GitLab validates and refuses when unknown",
	"features.SetInput.value":                                    "the state a feature flag is set to, true, false or a percentage, under the flag's own name",
}

// secretDescriptionPhrases are what a field's own jsonschema description says
// when the field carries a credential its name does not spell: a bare key
// beside a certificate is its private key, and a URL may carry the user and
// token it authenticates with.
var secretDescriptionPhrases = []string{
	"private key", "never answers it back", "never returned", "write-only",
	"treat them as secret", "treat as secret:", "embedded credentials", "user:token",
}

// secretURLDeclarers are the words of an input type's package-qualified name
// (systemhooks.AddInput, projects.ConfigurePullMirrorInput) that make a URL it
// takes one that can authenticate: a mirror's remote, an import's source, an
// export's upload destination, a webhook's receiver, which GitLab stores
// encrypted because its user, query or path often carries the receiver's
// token, and a virtual registry's upstream, the remote registry GitLab pulls
// from with whatever credentials its URL holds. The package counts, since a
// package such as bulkimports or systemhooks is about the one thing its types'
// names leave unsaid.
var secretURLDeclarers = []string{"mirror", "import", "export", "upload", "hook", "upstream"}

// credentialFieldReason returns why the field of declaring, spelt jsonName,
// reads as carrying a credential, and "" when it does not. A field that cannot
// carry text never does. A field named value does when the struct declaring
// it is a CI/CD variable, whose value is the secret GitLab masks, or a
// webhook's URL variable or custom header, which GitLab stores write-only
// because they carry the receiver's credentials, and, in the input of an
// action that writes, when the struct also declares a name, which makes it a
// name and value pair whose name can say it is a credential; a value that is
// none of these is read by the rules every other field is. Any field
// does when its name is a credential's ([toolutil.IsCredentialName]), and, in
// the input of an action that writes, whose safe-mode preview echoes it, when
// its description says it carries one, when it is a free-form map passed to
// GitLab as sent, whose members the struct does not spell and so cannot
// declare, or when it is a URL of an input that mirrors, imports, uploads or
// sets a webhook, by its package-qualified type name ([secretURLDeclarers]),
// which can carry the user and token it authenticates with.
func credentialFieldReason(declaring reflect.Type, field reflect.StructField, jsonName string, write bool) string {
	if !secretFieldCarrier(field.Type) {
		return ""
	}
	name := strings.ToLower(jsonName)
	declaringName := strings.ToLower(declaring.String())
	if name == "value" {
		if strings.Contains(declaringName, "variable") || strings.Contains(declaringName, "header") {
			return "the value of a CI/CD variable or a webhook header"
		}
		if write && declaresJSONName(declaring, "name") {
			return "the value of a name and value pair, a credential when its name is one's"
		}
		// Any other value is read by the rules below, so a free-form
		// value map or a described credential is not let through by its name.
	}
	if toolutil.IsCredentialName(name) {
		return "named like a credential"
	}
	if !write {
		return ""
	}
	description := strings.ToLower(field.Tag.Get("jsonschema"))
	for _, phrase := range secretDescriptionPhrases {
		if strings.Contains(description, phrase) {
			return "described as carrying a credential (" + phrase + ")"
		}
	}
	if freeFormMap(field.Type) {
		return "a free-form map whose members the struct does not spell"
	}
	if name == "url" || strings.HasSuffix(name, "_url") {
		for _, word := range secretURLDeclarers {
			if strings.Contains(declaringName, word) {
				return "a URL of a " + word + " input, which can carry the credential it authenticates with"
			}
		}
	}
	return ""
}

// declaresJSONName reports whether struct rt declares a member encoding/json
// decodes the JSON name into, its own or one an untagged embed promotes.
func declaresJSONName(rt reflect.Type, jsonName string) bool {
	for field := range rt.Fields() {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if field.Anonymous && name == "" {
			embedded := field.Type
			for embedded.Kind() == reflect.Pointer {
				embedded = embedded.Elem()
			}
			if embedded.Kind() == reflect.Struct && declaresJSONName(embedded, jsonName) {
				return true
			}
			continue
		}
		if name == "" {
			name = field.Name
		}
		if strings.EqualFold(name, jsonName) {
			return true
		}
	}
	return false
}

// freeFormMap reports whether ft is a map whose values are not structs, so
// its members carry whatever the caller names rather than fields a struct
// could tag.
func freeFormMap(ft reflect.Type) bool {
	for ft.Kind() == reflect.Pointer {
		ft = ft.Elem()
	}
	if ft.Kind() != reflect.Map {
		return false
	}
	elem := ft.Elem()
	for elem.Kind() == reflect.Pointer {
		elem = elem.Elem()
	}
	return elem.Kind() != reflect.Struct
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

// secretFieldWalk is what one walk of the action inputs collects: tagged maps
// every field carrying the secret tag to the tag's value, and seen holds every
// key the rule reads as a credential, tagged or not, so the caller can tell a
// stale exception. write says the action whose input is walked writes, which
// is when a safe-mode preview echoes it.
type secretFieldWalk struct {
	tagged map[string]string
	seen   map[string]bool
	write  bool
}

// untaggedSecretFields walks rt as encoding/json decodes into it and reports
// every field [credentialFieldReason] reads as a credential that does not
// carry the secret tag, by declaring type and JSON name, with the reason.
func untaggedSecretFields(rt reflect.Type, visiting map[reflect.Type]bool, walk secretFieldWalk, report func(key, reason string)) {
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
		promoted := field.Anonymous && name == ""
		if name == "" {
			name = field.Name
		}
		key := rt.String() + "." + name
		if toolutil.IsSecretField(field) {
			walk.tagged[key] = field.Tag.Get(toolutil.SecretTag)
			continue
		}
		if promoted {
			untaggedSecretFields(field.Type, visiting, walk, report)
			continue
		}
		if reason := credentialFieldReason(rt, field, name, walk.write); reason != "" {
			walk.seen[key] = true
			if _, excused := secretNamedFieldExceptions[key]; !excused {
				report(key, reason)
			}
			continue
		}
		untaggedSecretFields(field.Type, visiting, walk, report)
	}
}

// secretFieldExpectations are input fields that must carry the secret tag in
// the mode named, whatever the rule above reads of them: the ones a review of
// issue 2000 found untagged, each a credential the rule did not then see, and
// the CI/CD variable value the e2e scenario previews, and the free-form maps
// and URLs whose credentials only a mode can reach. Removing a tag, or
// changing its mode, fails the gate even if the rule were narrowed again.
var secretFieldExpectations = map[string]string{
	"civariables.CreateInput.value":                        toolutil.SecretTagWhole,
	"pages.CreateDomainInput.key":                          toolutil.SecretTagWhole,
	"pages.UpdateDomainInput.key":                          toolutil.SecretTagWhole,
	"clusteragents.URLConfigCreateInput.client_key":        toolutil.SecretTagWhole,
	"integrations.JiraConnectSubscribeInput.jwt":           toolutil.SecretTagWhole,
	"terraformstates.WriteInput.state":                     toolutil.SecretTagWhole,
	"integrations.SetIntegrationInput.config":              toolutil.SecretTagNames,
	"integrations.SetGroupIntegrationInput.config":         toolutil.SecretTagNames,
	"settings.UpdateInput.settings":                        toolutil.SecretTagNames,
	"pipelinetriggers.RunInput.variables":                  toolutil.SecretTagValues,
	"pipelinetriggers.RunInput.inputs":                     toolutil.SecretTagNames,
	"pipelines.CreateInput.inputs":                         toolutil.SecretTagNames,
	"jobs.PlayInput.job_inputs":                            toolutil.SecretTagNames,
	"projects.ConfigurePullMirrorInput.url":                toolutil.SecretTagURL,
	"projectimportexport.ImportGitInput.import_url":        toolutil.SecretTagURL,
	"projectimportexport.ImportFromURLInput.url":           toolutil.SecretTagURL,
	"projectmirrors.AddInput.url":                          toolutil.SecretTagURL,
	"projects.CreateInput.import_url":                      toolutil.SecretTagURL,
	"projects.UpdateInput.import_url":                      toolutil.SecretTagURL,
	"projectimportexport.ScheduleExportUploadInput.url":    toolutil.SecretTagURL,
	"projectimportexport.ScheduleExportInput.upload_url":   toolutil.SecretTagURL,
	"externalstatuschecks.CreateProjectInput.external_url": toolutil.SecretTagURL,
	"externalstatuschecks.UpdateProjectInput.external_url": toolutil.SecretTagURL,
	"bulkimports.S3CompatibleConfiguration.endpoint":       toolutil.SecretTagURL,
	"integrations.SetJiraInput.url":                        toolutil.SecretTagURL,
	"integrations.SetJiraInput.api_url":                    toolutil.SecretTagURL,
	"integrations.SetGroupDatadogInput.api_url":            toolutil.SecretTagURL,
	"projects.AddHookInput.url":                            toolutil.SecretTagWhole,
	"projects.EditHookInput.url":                           toolutil.SecretTagWhole,
	"groups.HookInput.url":                                 toolutil.SecretTagWhole,
	"groups.AddHookInput.url":                              toolutil.SecretTagWhole,
	"systemhooks.AddInput.url":                             toolutil.SecretTagWhole,
	"systemhooks.EditInput.url":                            toolutil.SecretTagWhole,
	"auditevents.StreamSettings.url":                       toolutil.SecretTagWhole,
	"auditevents.StreamCreateFields.secret_token":          toolutil.SecretTagWhole,
	"auditevents.StreamUpdateFields.secret_token":          toolutil.SecretTagWhole,
	"auditevents.StreamHeaderInput.value":                  toolutil.SecretTagWhole,
	"auditevents.StreamHeaderUpdateInput.value":            toolutil.SecretTagWhole,
	"securefiles.CreateInput.content_base64":               toolutil.SecretTagWhole,
	"pipelineschedules.InputObject.value":                  toolutil.SecretTagByName,
	"compliancepolicy.ActionInput.value":                   toolutil.SecretTagNames,
}

// untaggedActionSecretFields walks the input of every action of either
// instance class with [untaggedSecretFields] into walk, and returns each
// untagged credential by key with the actions that take it and the reason
// the rule gave.
func untaggedActionSecretFields(t *testing.T, walk secretFieldWalk) (missing map[string][]string, reasons map[string]string) {
	t.Helper()
	missing = map[string][]string{}
	reasons = map[string]string{}
	// sequential: collects the fields of both instance classes into one map, which the caller's subtests report once per field
	for _, dotcom := range []bool{false, true} {
		for _, group := range everyDeclaringSpecGroup(t, UnboundClient(dotcom)) {
			for _, spec := range group.Actions {
				if spec.Route.InputType == nil {
					continue
				}
				specWalk := walk
				specWalk.write = !spec.ReadOnly
				untaggedSecretFields(spec.Route.InputType, map[reflect.Type]bool{}, specWalk, func(key, reason string) {
					action := group.ToolName + " " + spec.Name
					reasons[key] = reason
					if !slices.Contains(missing[key], action) {
						missing[key] = append(missing[key], action)
					}
				})
			}
		}
	}
	return missing, reasons
}

// TestActionInputs_SecretNamedFields_CarryTheSecretTag holds every input type
// any action of either instance class takes, the gitlab_server group's and
// the standalone utilities' included, to declaring its credentials: a field
// [credentialFieldReason] reads as carrying a token, a password, a key, a
// CI/CD variable's value, credentials in a free-form map or in a URL carries
// the secret tag or is excused in secretNamedFieldExceptions with the reason
// it does not. The tag is what a safe-mode preview redacts and what the served
// input schema marks writeOnly, so a credential left untagged is echoed back
// in the preview of a blocked call (issue 2000). Every tag names a mode
// [toolutil.SecretTag] defines, and every field of secretFieldExpectations
// carries the mode it names.
func TestActionInputs_SecretNamedFields_CarryTheSecretTag(t *testing.T) {
	walk := secretFieldWalk{tagged: map[string]string{}, seen: map[string]bool{}}
	missing, reasons := untaggedActionSecretFields(t, walk)
	for _, key := range slices.Sorted(maps.Keys(missing)) {
		t.Run(key, func(t *testing.T) {
			t.Errorf("%s reads as a credential (%s) and carries no secret tag (taken by %s); tag it, or excuse it in secretNamedFieldExceptions with the reason it carries none",
				key, reasons[key], strings.Join(missing[key], ", "))
		})
	}
	for _, key := range slices.Sorted(maps.Keys(secretNamedFieldExceptions)) {
		t.Run("exception "+key, func(t *testing.T) {
			if !walk.seen[key] {
				t.Errorf("secretNamedFieldExceptions excuses %s, which no action input declares untagged; remove the entry", key)
			}
		})
	}
	known := []string{toolutil.SecretTagWhole, toolutil.SecretTagValues, toolutil.SecretTagNames, toolutil.SecretTagURL, toolutil.SecretTagByName}
	for _, key := range slices.Sorted(maps.Keys(walk.tagged)) {
		t.Run("tag "+key, func(t *testing.T) {
			if !slices.Contains(known, walk.tagged[key]) {
				t.Errorf("%s carries secret:%q, which names no mode; use one of %v", key, walk.tagged[key], known)
			}
		})
	}
	for _, key := range slices.Sorted(maps.Keys(secretFieldExpectations)) {
		t.Run("expected "+key, func(t *testing.T) {
			if got, tagged := walk.tagged[key]; !tagged || got != secretFieldExpectations[key] {
				t.Errorf("%s carries secret:%q (tagged %v), want secret:%q", key, got, tagged, secretFieldExpectations[key])
			}
		})
	}
}

// The planted inputs below each carry one field a reason of
// [credentialFieldReason] reads as a credential, untagged and tagged, so the
// gate's own rule is held to reporting it: the catalog walk alone stays green
// when the rule is narrowed and no catalog field happens to need it.
type (
	plantedNamedToken struct {
		Token string `json:"token"`
	}
	plantedNamedTokenTagged struct {
		Token string `json:"token" secret:"true"`
	}
	plantedNamedTokenNumber struct {
		Token int `json:"token"`
	}
	plantedVariableValue struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	plantedPairValue struct {
		Name  string `json:"name"`
		Value any    `json:"value"`
	}
	plantedPairValueTagged struct {
		Name  string `json:"name"`
		Value any    `json:"value" secret:"by_name"`
	}
	plantedFreeFormValue struct {
		Type  string         `json:"type"`
		Value map[string]any `json:"value"`
	}
	plantedDescribedKey struct {
		Key string `json:"key" jsonschema:"The certificate's private key"`
	}
	plantedFreeFormMap struct {
		Config map[string]any `json:"config"`
	}
	plantedFreeFormMapTagged struct {
		Config map[string]any `json:"config" secret:"names"`
	}
	plantedMirrorURL struct {
		URL string `json:"url"`
	}
	plantedHookURL struct {
		TargetURL string `json:"target_url"`
	}
	plantedPlainURL struct {
		URL string `json:"url"`
	}
	plantedNestedPassword struct {
		Inner plantedInnerPassword `json:"inner"`
	}
	plantedInnerPassword struct {
		Password string `json:"password"`
	}
	plantedPromotedPassword struct {
		plantedInnerPassword
	}
)

// TestUntaggedSecretFields_PlantedFields_ReportEachReason verifies the rule
// TestActionInputs_SecretNamedFields_CarryTheSecretTag applies to the catalog
// reports a planted credential for every reason it gives, and nothing once
// the field is tagged: a name in any input, the value of a CI/CD variable in
// any input, and in the input of a write the value of a name and value pair,
// a description that says it carries one, a free-form map and the URL of a
// mirror or a webhook, at any depth and through a promoted embed. The same
// field in a read, a URL of any other input and a number named like a
// credential report nothing.
func TestUntaggedSecretFields_PlantedFields_ReportEachReason(t *testing.T) {
	tests := []struct {
		name  string
		rt    reflect.Type
		write bool
		want  []string
	}{
		{name: "named like a credential, read", rt: reflect.TypeFor[plantedNamedToken](), want: []string{"tools.plantedNamedToken.token"}},
		{name: "named like a credential, tagged", rt: reflect.TypeFor[plantedNamedTokenTagged](), write: true},
		{name: "named like a credential, a number", rt: reflect.TypeFor[plantedNamedTokenNumber](), write: true},
		{name: "variable value, read", rt: reflect.TypeFor[plantedVariableValue](), want: []string{"tools.plantedVariableValue.value"}},
		{name: "pair value, write", rt: reflect.TypeFor[plantedPairValue](), write: true, want: []string{"tools.plantedPairValue.value"}},
		{name: "pair value, read", rt: reflect.TypeFor[plantedPairValue]()},
		{name: "pair value, tagged", rt: reflect.TypeFor[plantedPairValueTagged](), write: true},
		{name: "free-form value map, write", rt: reflect.TypeFor[plantedFreeFormValue](), write: true, want: []string{"tools.plantedFreeFormValue.value"}},
		{name: "free-form value map, read", rt: reflect.TypeFor[plantedFreeFormValue]()},
		{name: "described as a credential, write", rt: reflect.TypeFor[plantedDescribedKey](), write: true, want: []string{"tools.plantedDescribedKey.key"}},
		{name: "described as a credential, read", rt: reflect.TypeFor[plantedDescribedKey]()},
		{name: "free-form map, write", rt: reflect.TypeFor[plantedFreeFormMap](), write: true, want: []string{"tools.plantedFreeFormMap.config"}},
		{name: "free-form map, read", rt: reflect.TypeFor[plantedFreeFormMap]()},
		{name: "free-form map, tagged", rt: reflect.TypeFor[plantedFreeFormMapTagged](), write: true},
		{name: "mirror URL, write", rt: reflect.TypeFor[plantedMirrorURL](), write: true, want: []string{"tools.plantedMirrorURL.url"}},
		{name: "hook URL, write", rt: reflect.TypeFor[plantedHookURL](), write: true, want: []string{"tools.plantedHookURL.target_url"}},
		{name: "mirror URL, read", rt: reflect.TypeFor[plantedMirrorURL]()},
		{name: "URL of another input", rt: reflect.TypeFor[plantedPlainURL](), write: true},
		{name: "nested", rt: reflect.TypeFor[plantedNestedPassword](), want: []string{"tools.plantedInnerPassword.password"}},
		{name: "promoted", rt: reflect.TypeFor[plantedPromotedPassword](), want: []string{"tools.plantedInnerPassword.password"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			walk := secretFieldWalk{tagged: map[string]string{}, seen: map[string]bool{}, write: tt.write}
			var got []string
			untaggedSecretFields(tt.rt, map[reflect.Type]bool{}, walk, func(key, _ string) { got = append(got, key) })
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Errorf("untaggedSecretFields(%s, write=%v) reported %v, want %v", tt.rt, tt.write, got, tt.want)
			}
		})
	}
}

// TestCredentialFieldReason_URLDeclarer_ReadsThePackageQualifiedName verifies
// the URL rule reads an input's package-qualified type name, as the
// contributor page states: systemhooks.AddInput names no declarer word in its
// type, only in its package, and its url is still read as a webhook URL.
// The planted inputs live in package tools, whose name holds no declarer, so
// they cannot tell the two readings apart.
func TestCredentialFieldReason_URLDeclarer_ReadsThePackageQualifiedName(t *testing.T) {
	rt := reflect.TypeFor[systemhooks.AddInput]()
	if strings.Contains(strings.ToLower(rt.Name()), "hook") {
		t.Fatalf("%s names a declarer in its type, so it no longer tells the package apart", rt)
	}
	field, found := rt.FieldByName("URL")
	if !found {
		t.Fatalf("%s has no URL field", rt)
	}
	if reason := credentialFieldReason(rt, field, "url", true); !strings.Contains(reason, "hook input") {
		t.Errorf("credentialFieldReason(%s.url) = %q, want the URL of a hook input", rt, reason)
	}
}

// TestServedInputSchemas_SecretFields_AreWriteOnly verifies writeOnly reaches
// what a client is served rather than only the schema inputSchemaForType
// builds: the individual tool gitlab_ci_variable_create and the meta tool
// gitlab_ci_variable's create definition under the full parameter schema mode
// mark the variable's value writeOnly and leave its key unmarked. The compact
// mode keeps only a parameter's type, enum and additionalProperties, which the
// security page states.
func TestServedInputSchemas_SecretFields_AreWriteOnly(t *testing.T) {
	t.Run("individual", func(t *testing.T) {
		checkVariableSchemaWriteOnly(t, servedIndividualVariableSchema(t), []string{"properties"}, true)
	})
	for _, tt := range []struct {
		mode      string
		writeOnly bool
	}{
		{mode: toolutil.MetaParamSchemaFull, writeOnly: true},
		{mode: toolutil.MetaParamSchemaCompact, writeOnly: false},
	} {
		t.Run("meta "+tt.mode, func(t *testing.T) {
			t.Cleanup(toolutil.SetMetaParamSchemaModeScoped(tt.mode))
			checkVariableSchemaWriteOnly(t, servedMetaVariableSchema(t), []string{"$defs", "create", "properties"}, tt.writeOnly)
		})
	}
}

// servedIndividualVariableSchema returns the input schema the individual
// surface lists for gitlab_ci_variable_create.
func servedIndividualVariableSchema(t *testing.T) any {
	t.Helper()
	catalog, err := BuildActionCatalog(UnboundClient(false), ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{AllowedToolNames: []string{"gitlab_ci_variable_create"}})
	tools, err := toolutil.ListRegisteredTools(t.Context(), server, "served-write-only")
	if err != nil {
		t.Fatalf("ListRegisteredTools() error = %v", err)
	}
	if len(tools) != 1 {
		t.Fatalf("listed %d tools, want gitlab_ci_variable_create alone", len(tools))
	}
	return tools[0].InputSchema
}

// servedMetaVariableSchema returns the input schema the meta surface lists
// for gitlab_ci_variable under the parameter schema mode in force.
func servedMetaVariableSchema(t *testing.T) any {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
	})
	result, err := newIsolatedMetaMCPSession(t, handler, true).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	index := slices.IndexFunc(result.Tools, func(tool *mcp.Tool) bool { return tool.Name == "gitlab_ci_variable" })
	if index < 0 {
		t.Fatal("the meta surface lists no gitlab_ci_variable")
	}
	return result.Tools[index].InputSchema
}

// checkVariableSchemaWriteOnly holds the CI/CD variable's properties, found
// under path in the served schema, to marking value writeOnly as wantValue
// says and never marking key.
func checkVariableSchemaWriteOnly(t *testing.T, schema any, path []string, wantValue bool) {
	t.Helper()
	data, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	var props map[string]any
	if err = json.Unmarshal(data, &props); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}
	for _, key := range path {
		next, isObject := props[key].(map[string]any)
		if !isObject {
			t.Fatalf("served schema has no object at %v: %s", path, data)
		}
		props = next
	}
	for name, want := range map[string]bool{"value": wantValue, "key": false} {
		prop, isObject := props[name].(map[string]any)
		if !isObject {
			t.Fatalf("served schema has no %s property under %v: %v", name, path, props)
		}
		if got := prop["writeOnly"] == true; got != want {
			t.Errorf("served %s writeOnly = %v, want %v", name, got, want)
		}
	}
}
