// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// meta_tool_test.go contains unit tests for the meta-tool dispatch mechanism
// including action validation, parameter unmarshalling, and the wrapAction
// and wrapVoidAction generic helpers.
package tools

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncompat"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamic"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projects"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/uploads"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// fmtUnexpectedErr is the format string used when an unexpected error occurs.
	fmtUnexpectedErr = "unexpected error: %v"
)

// TestMakeMetaHandler_EmptyAction verifies that MakeMetaHandler returns a
// descriptive tool error when the action field is empty.
func TestMakeMetaHandler_EmptyAction(t *testing.T) {
	routes := actionMap{
		"create": route(func(_ context.Context, _ map[string]any) (any, error) {
			return "created", nil
		}),
	}

	handler := toolutil.MakeMetaHandler("test_tool", routes, markdownForResult)
	input := MetaToolInput{Action: ""}

	result, raw, err := handler(context.Background(), nil, input)
	if err != nil {
		t.Fatalf("unexpected protocol error: %v", err)
	}
	if raw != nil {
		t.Fatalf("raw result = %#v, want nil", raw)
	}
	if got := metaErrorText(t, result); got != "test_tool: 'action' is required. Valid actions: create" {
		t.Errorf("unexpected error: %s", got)
	}
}

// TestMakeMetaHandler_UnknownAction verifies that MakeMetaHandler returns a
// descriptive tool error listing valid actions when an unknown action is provided.
func TestMakeMetaHandler_UnknownAction(t *testing.T) {
	routes := actionMap{
		"create": route(func(_ context.Context, _ map[string]any) (any, error) {
			return "created", nil
		}),
		"list": route(func(_ context.Context, _ map[string]any) (any, error) {
			return "listed", nil
		}),
	}

	handler := toolutil.MakeMetaHandler("test_tool", routes, markdownForResult)
	input := MetaToolInput{Action: "destroy"}

	result, raw, err := handler(context.Background(), nil, input)
	if err != nil {
		t.Fatalf("unexpected protocol error: %v", err)
	}
	if raw != nil {
		t.Fatalf("raw result = %#v, want nil", raw)
	}
	if got := metaErrorText(t, result); got != `test_tool: unknown action "destroy". Valid actions: create, list` {
		t.Errorf("unexpected error: %s", got)
	}
}

func metaErrorText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if result == nil || !result.IsError {
		t.Fatalf("result = %#v, want IsError result", result)
	}
	if len(result.Content) == 0 {
		t.Fatal("error result content is empty")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T, want TextContent", result.Content[0])
	}
	return text.Text
}

// TestMakeMetaHandler_ValidAction verifies that MakeMetaHandler dispatches
// to the correct handler and returns its result.
func TestMakeMetaHandler_ValidAction(t *testing.T) {
	routes := actionMap{
		"get": route(func(_ context.Context, params map[string]any) (any, error) {
			return params["id"], nil
		}),
	}

	handler := toolutil.MakeMetaHandler("test_tool", routes, func(any) *mcp.CallToolResult {
		return toolutil.SuccessResult("ok")
	})
	input := MetaToolInput{
		Action: "get",
		Params: map[string]any{"id": "42"},
	}

	_, result, err := handler(context.Background(), nil, input)
	if err != nil {
		t.Fatalf(fmtUnexpectedErr, err)
	}
	if result != "42" {
		t.Errorf("expected 42, got %v", result)
	}
}

// TestMetaCatalog_GroupBoardListAsksForTheIssueBoardsOnEveryTier verifies that
// gitlab_group/group_board_list requests the group's issue boards on every
// licensing tier.
//
// A licensed catalog also routes epic_board_list on gitlab_group, and an alias
// mapping the first name to the second used to send the call to
// /groups/:id/epic_boards on Premium and Ultimate. The mock answers any path
// and records the one asked, so the test fails on the request rather than on a
// rendering.
func TestMetaCatalog_GroupBoardListAsksForTheIssueBoardsOnEveryTier(t *testing.T) {
	for _, tier := range []edition.Tier{edition.Free, edition.Premium, edition.Ultimate} {
		t.Run(tier.String(), func(t *testing.T) {
			var asked atomic.Value
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked.Store(r.URL.Path)
				testutil.RespondJSON(w, http.StatusOK, `[]`)
			}))
			catalog, err := BuildActionCatalog(client, ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise})
			if err != nil {
				t.Fatalf("BuildActionCatalog(%s) error = %v", tier, err)
			}
			handler := toolutil.MakeMetaHandler("gitlab_group", catalog.ActionMaps()["gitlab_group"], markdownForResult)

			result, _, err := handler(context.Background(), nil, MetaToolInput{Action: "group_board_list", Params: map[string]any{"group_id": "7"}})
			if err != nil {
				t.Fatalf(fmtUnexpectedErr, err)
			}
			if result != nil && result.IsError {
				t.Fatalf("group_board_list returned a tool error: %#v", result.Content)
			}
			if got, _ := asked.Load().(string); got != "/api/v4/groups/7/boards" {
				t.Fatalf("group_board_list asked GitLab for %q, want /api/v4/groups/7/boards", got)
			}
		})
	}
}

// sameHandlerActionAliases lists the compatibility aliases whose spelling the
// catalog also registers as an action of its own, because one handler was given
// both names. The dispatcher leaves such a call alone by design, and nothing is
// lost by that: the name the caller used runs the handler the alias points at.
var sameHandlerActionAliases = map[string]string{
	// user.me is user.current registered under a friendlier name: both route
	// to users.Current.
	"me": "user.current",
}

// TestActionAliases_SpellNoActionOfTheirOwn verifies that no compatibility
// alias is the name of a different action, on any licensing tier.
//
// An alias is another spelling of one action. A name the catalog routes as an
// action of its own, or a canonical ID, is not a spelling of anything else:
// rewriting it runs a handler the caller did not name, which is what
// group_board_list did on a licensed instance until the dispatcher stopped
// rewriting routed names. The dispatcher guard keeps the meta surface safe
// either way; this keeps the table honest for the readers that apply it
// without knowing the catalog.
func TestActionAliases_SpellNoActionOfTheirOwn(t *testing.T) {
	for _, tier := range []edition.Tier{edition.Free, edition.Premium, edition.Ultimate} {
		t.Run(tier.String(), func(t *testing.T) {
			catalog, err := BuildActionCatalog(nil, ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise, IncludeMCP: true})
			if err != nil {
				t.Fatalf("BuildActionCatalog(%s) error = %v", tier, err)
			}
			names := make(map[string]struct{})
			for _, action := range catalog.Actions() {
				names[string(action.ID)] = struct{}{}
				names[action.Name] = struct{}{}
			}
			for name := range names {
				target, ok := actioncompat.NormalizeActionAlias(name)
				if !ok || target == name || sameHandlerActionAliases[name] == target {
					continue
				}
				t.Errorf("alias %q -> %q: %q is an action of its own", name, target, name)
			}
		})
	}
}

// TestActionAliases_EveryAliasResolvesOnTheGroupThatOwnsIt drives every
// compatibility alias through the meta dispatcher's own resolver, against the
// route map of the catalog group that really owns its canonical action.
//
// It exists because a table nothing can reach reads as coverage. The alias
// table the meta surface consulted until this test was written was keyed by
// legacy spelling and valued by canonical ID, while a group's route map is
// keyed by bare action names, so about ninety of its ninety-three entries
// could never match: `milestone.get` was listed and resolved on no surface.
// Holding each entry to firing on a real group is what makes that class of
// silence fail here instead of in a client.
func TestActionAliases_EveryAliasResolvesOnTheGroupThatOwnsIt(t *testing.T) {
	catalog, err := BuildActionCatalog(nil, ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog(ultimate) error = %v", err)
	}
	catalog, err = dynamic.AddStandaloneCatalog(catalog, nil, dynamic.StandaloneOptions{})
	if err != nil {
		t.Fatalf("AddStandaloneCatalog() error = %v", err)
	}

	type owner struct {
		tool   string
		action string
	}
	owners := make(map[string]owner)
	routesByTool := make(map[string]toolutil.ActionMap)
	for _, group := range catalog.Groups() {
		routesByTool[group.ToolName] = group.ActionMap()
		for _, action := range group.ActionsInOrder() {
			owners[string(action.ID)] = owner{tool: group.ToolName, action: action.Name}
		}
	}

	for _, alias := range actioncompat.ActionAliases() {
		t.Run(alias.Alias, func(t *testing.T) {
			target, known := owners[alias.Canonical]
			if !known {
				t.Fatalf("alias %q targets %q, which no catalog group builds at Ultimate", alias.Alias, alias.Canonical)
			}
			want := target.action
			// A spelling the same tool already routes runs its own handler
			// rather than being rewritten, which is the guard that stopped
			// group_board_list mis-routing.
			if sameHandlerActionAliases[alias.Alias] == alias.Canonical {
				want = alias.Alias
			}
			if got := toolutil.NormalizeActionAlias(alias.Alias, routesByTool[target.tool]); got != want {
				t.Fatalf("%s: NormalizeActionAlias(%q) = %q, want %q", target.tool, alias.Alias, got, want)
			}
		})
	}
}

// TestUnmarshalParams_ValidStruct verifies that unmarshalParams correctly
// deserializes a params map into the target struct type.
func TestUnmarshalParams_ValidStruct(t *testing.T) {
	params := map[string]any{
		"project_id": "group/repo",
	}

	input, err := unmarshalParams[projects.GetInput](params)
	if err != nil {
		t.Fatalf(fmtUnexpectedErr, err)
	}
	if input.ProjectID != "group/repo" {
		t.Errorf("expected group/repo, got %s", input.ProjectID)
	}
}

// TestUnmarshalParams_NilParams verifies that nil params unmarshal to a
// zero-value struct without error.
func TestUnmarshalParams_NilParams(t *testing.T) {
	_, err := unmarshalParams[projects.GetInput](nil)
	if err != nil {
		t.Fatalf("nil params should unmarshal to zero-value struct, got error: %v", err)
	}
}

// TestWrapAction_Integration verifies that wrapAction properly deserializes
// params and calls the underlying typed handler against a mock GitLab API.
func TestWrapAction_Integration(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/42", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		respondJSON(w, http.StatusOK, `{
			"id": 42,
			"name": "test-project",
			"path_with_namespace": "group/test-project",
			"visibility": "private",
			"default_branch": "main",
			"web_url": "https://gitlab.example.com/group/test-project",
			"description": "A test project"
		}`)
	})

	client := newTestClient(t, mux)
	action := wrapAction(client, projects.Get)

	result, err := action(context.Background(), map[string]any{
		"project_id": "42",
	})
	if err != nil {
		t.Fatalf(fmtUnexpectedErr, err)
	}

	out, ok := result.(projects.Output)
	if !ok {
		t.Fatalf("expected projects.Output, got %T", result)
	}
	if out.Name != "test-project" {
		t.Errorf("expected test-project, got %s", out.Name)
	}
}

// TestWrapVoidAction_Integration verifies that wrapVoidAction properly
// deserializes params and returns nil result for void handlers.
func TestWrapVoidAction_Integration(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/42/uploads/5", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	client := newTestClient(t, mux)
	action := wrapVoidAction(client, uploads.Delete)

	result, err := action(context.Background(), map[string]any{
		"project_id": "42",
		"upload_id":  float64(5),
	})
	if err != nil {
		t.Fatalf(fmtUnexpectedErr, err)
	}
	if result != nil {
		t.Errorf("expected nil result for void action, got %v", result)
	}
}

// TestValidActions_StringSorted verifies that validActionsString returns
// action names in alphabetical order, separated by commas.
func TestValidActions_StringSorted(t *testing.T) {
	routes := actionMap{
		"delete": route(nil),
		"create": route(nil),
		"list":   route(nil),
	}

	got := validActionsString(routes)
	expected := "create, delete, list"
	if got != expected {
		t.Errorf("expected %q, got %q", expected, got)
	}
}

// TestPackageMeta_UnmarshalErrors covers register_meta.go:2200-2240
// (unmarshalParams error branches in 6 inline package meta-tool action closures).
func TestPackageMeta_UnmarshalErrors(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	if err := registerMetaSurface(server, client, edition.Free); err != nil {
		t.Fatalf("registerMetaSurface() error = %v", err)
	}

	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()

	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	session, connectErr := mcpClient.Connect(ctx, ct, nil)
	if connectErr != nil {
		t.Fatalf("client connect: %v", connectErr)
	}
	t.Cleanup(func() { session.Close() })

	// Each action receives type-incompatible params to trigger unmarshalParams error.
	actions := []string{
		"publish", "download", "delete", "file_delete",
		"publish_and_link", "publish_directory",
	}
	for _, action := range actions {
		t.Run(action, func(t *testing.T) {
			result, err := session.CallTool(ctx, &mcp.CallToolParams{
				Name: "gitlab_package",
				Arguments: map[string]any{
					"action": action,
					"params": map[string]any{
						"project_id": []int{1, 2, 3},
					},
				},
			})
			if err != nil {
				t.Fatalf("CallTool error: %v", err)
			}
			if !result.IsError {
				t.Error("expected IsError=true for invalid params")
			}
		})
	}
}

// TestSetMetaParamSchema_PropagatesToMetaToolSchema verifies that
// SetMetaParamSchema toggles the global mode read by toolutil.MetaToolSchema,
// so all sub-package meta-tool registrations honor the configured mode.
func TestSetMetaParamSchema_PropagatesToMetaToolSchema(t *testing.T) {
	t.Cleanup(SetMetaParamSchemaScoped("opaque"))

	routes := actionMap{
		"create": route(func(_ context.Context, _ map[string]any) (any, error) {
			return "ok", nil
		}),
	}

	SetMetaParamSchema("full")
	schema := toolutil.MetaToolSchema(routes)
	if _, hasDefinitions := schema["$defs"]; !hasDefinitions {
		t.Errorf("full mode should emit the per-action definitions, got keys=%v", keysOf(schema))
	}

	SetMetaParamSchema("opaque")
	schema = toolutil.MetaToolSchema(routes)
	if _, hasDefinitions := schema["$defs"]; hasDefinitions {
		t.Errorf("opaque mode should not emit the per-action definitions, got keys=%v", keysOf(schema))
	}

	SetMetaParamSchema("garbage")
	schema = toolutil.MetaToolSchema(routes)
	if _, hasDefinitions := schema["$defs"]; hasDefinitions {
		t.Errorf("unknown mode should fall back to opaque, got keys=%v", keysOf(schema))
	}
}

// keysOf returns the map keys for failure messages in schema-mode tests.
func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// metaSessionWithMode sets the active param-schema mode, registers meta-tools
// on a FRESH isolated session, and resets the mode on cleanup so other tests
// see the default (opaque). It must not use the shared meta session: the mode
// shapes the tool schemas at registration time, so a cached registration
// would leak one mode's schemas into the other modes' assertions.
func metaSessionWithMode(t *testing.T, mode string, handler http.Handler) *mcp.ClientSession {
	t.Helper()
	t.Cleanup(SetMetaParamSchemaScoped(mode))
	return newIsolatedMetaMCPSession(t, handler, false)
}

// TestMetaSchema_DispatchParity verifies that the same {action, params}
// payload reaches the same handler in opaque, compact, and full modes and
// returns the same response body. A successful but divergent response in
// one mode would otherwise pass undetected.
func TestMetaSchema_DispatchParity(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
		case "/api/v4/projects/42":
			respondJSON(w, http.StatusOK, `{"id":42,"name":"test","path_with_namespace":"g/test","visibility":"private","default_branch":"main","web_url":"https://example.com","description":"d"}`)
		default:
			http.NotFound(w, r)
		}
	})

	collectText := func(result *mcp.CallToolResult) string {
		t.Helper()
		var sb strings.Builder
		for _, c := range result.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				sb.WriteString(tc.Text)
			}
		}
		return sb.String()
	}

	responses := map[string]string{}
	for _, mode := range []string{"opaque", "compact", "full"} {
		t.Run(mode, func(t *testing.T) {
			session := metaSessionWithMode(t, mode, handler)
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
				Name: "gitlab_project",
				Arguments: map[string]any{
					"action": "get",
					"params": map[string]any{"project_id": "42"},
				},
			})
			if err != nil {
				t.Fatalf("CallTool(%s): %v", mode, err)
			}
			if result.IsError {
				t.Fatalf("CallTool(%s) returned error result", mode)
			}
			responses[mode] = collectText(result)
		})
	}

	// All three modes must return the same payload because dispatch is
	// independent of the advertised InputSchema shape.
	if responses["opaque"] != responses["compact"] {
		t.Errorf("opaque vs compact response differ:\n  opaque=%q\n  compact=%q", responses["opaque"], responses["compact"])
	}
	if responses["opaque"] != responses["full"] {
		t.Errorf("opaque vs full response differ:\n  opaque=%q\n  full=%q", responses["opaque"], responses["full"])
	}
}

// TestMetaTool_RootAlternativeMiss_IsRefusedByTheHandlerNamingTheParams
// drives three actions that state alternatives at the root of their schema,
// a snippet create, the LDAP group link and a token create that takes scopes
// or granular_scopes, through their meta tool under the compact and full
// parameter schema modes, with a placeholder in every required input and no
// name of any group, and then with the names of two groups, and requires the
// refusal their handler gives, which names a name of every group, before any
// request reaches GitLab.
//
// Under full the params check used to hold such a call to the oneOf as well,
// and refused it first with the validator's "oneOf: did not validate against
// any of [<anonymous schema> ...]", which names no parameter (issue 1884). It
// now leaves the root alternatives to the handler, whose words
// TestEveryRootAlternative_IsRefusedByTheHandlerBeforeAnyRequest holds every
// such action to.
func TestMetaTool_RootAlternativeMiss_IsRefusedByTheHandlerNamingTheParams(t *testing.T) {
	var requests atomic.Int64
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		respondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	})
	schemas := make(map[string]map[string]any)
	for _, action := range mustBuildActionCatalog(t, newTestClient(t, handler), ActionCatalogOptions{Tier: edition.Ultimate}).Actions() {
		schemas[string(action.ID)] = action.Route.InputSchema
	}
	calls := []rootAlternativeCall{
		{id: "snippet.create", tool: "gitlab_snippet", action: "create"},
		{id: "group.ldap_link_add", tool: "gitlab_group", action: "ldap_link_add"},
		{id: "user.create_current_user_pat", tool: "gitlab_user", action: "create_current_user_pat"},
	}
	for _, mode := range []string{toolutil.MetaParamSchemaCompact, toolutil.MetaParamSchemaFull} {
		t.Run(mode, func(t *testing.T) {
			t.Cleanup(SetMetaParamSchemaScoped(mode))
			session := newIsolatedMetaMCPSession(t, handler, true)
			for _, call := range calls {
				t.Run(call.id, func(t *testing.T) {
					schema := schemas[call.id]
					groups := actioncatalog.RequiredParamAlternatives(schema)
					if len(groups) < 2 || !actioncatalog.RequiredParamAlternativesExclusive(schema) {
						t.Fatalf("%s states alternatives %v, want two or more exclusive groups", call.id, groups)
					}
					required := withPlaceholders(schema, map[string]any{}, requiredInputs(schema)...)
					attempts := []struct {
						name   string
						params map[string]any
					}{
						{name: "naming no group", params: required},
						{name: "naming two groups", params: withPlaceholders(schema, required, slices.Concat(groups[0], groups[1])...)},
					}
					for _, attempt := range attempts {
						t.Run(attempt.name, func(t *testing.T) {
							requests.Store(0)
							text := callRootAlternativeMiss(t, session, call, attempt.params)
							assertRefusalNamesEveryGroup(t, call.id+" "+attempt.name, text, groups)
							if got := requests.Load(); got != 0 {
								t.Errorf("%s %s sent %d request(s) before refusing, want none", call.id, attempt.name, got)
							}
						})
					}
				})
			}
		})
	}
}

// rootAlternativeCall names a catalog action that states alternatives at the
// root of its schema, and the meta tool and action that serve it.
type rootAlternativeCall struct {
	id, tool, action string
}

// withPlaceholders returns a copy of params with a [schemaPlaceholder] under
// each of names, read from the properties of schema.
func withPlaceholders(schema, params map[string]any, names ...string) map[string]any {
	props, _ := schema["properties"].(map[string]any)
	params = maps.Clone(params)
	for _, name := range names {
		prop, _ := props[name].(map[string]any)
		params[name] = schemaPlaceholder(name, prop)
	}
	return params
}

// callRootAlternativeMiss calls call's meta tool through session with params
// and returns the text of the refusal it answers, failing the test when the
// call is not refused.
func callRootAlternativeMiss(t *testing.T, session *mcp.ClientSession, call rootAlternativeCall, params map[string]any) string {
	t.Helper()
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      call.tool,
		Arguments: map[string]any{"action": call.action, "params": params},
	})
	if err != nil {
		t.Fatalf("CallTool(%s, %s): %v", call.tool, call.action, err)
	}
	return metaErrorText(t, result)
}

// assertRefusalNamesEveryGroup requires text, the refusal of the call named by
// label, to name a name of every one of groups and not to be the params
// check's, whose summary of a failed oneOf names none.
func assertRefusalNamesEveryGroup(t *testing.T, label, text string, groups [][]string) {
	t.Helper()
	for _, group := range groups {
		if !slices.ContainsFunc(group, func(param string) bool { return namesParam(text, param) }) {
			t.Errorf("%s refusal %q, want one naming one of %v", label, text, group)
		}
	}
	if strings.Contains(text, "oneOf") || strings.Contains(text, "params do not match") {
		t.Errorf("%s refusal %q is the params check's, want the handler's", label, text)
	}
}

// namesParam reports whether text names param as a whole identifier, so that
// "granular_scopes" does not count as naming "scopes": the characters on each
// side of a match must not be letters, digits or underscores.
func namesParam(text, param string) bool {
	isIdent := func(r byte) bool {
		return r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
	}
	for from := 0; ; {
		i := strings.Index(text[from:], param)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(param)
		if (start == 0 || !isIdent(text[start-1])) && (end == len(text) || !isIdent(text[end])) {
			return true
		}
		from = start + 1
	}
}

// TestNamesParam_MatchesWholeIdentifiersOnly holds namesParam to whole
// identifiers, so a refusal that names only granular_scopes is not read as
// naming scopes too.
func TestNamesParam_MatchesWholeIdentifiersOnly(t *testing.T) {
	cases := []struct {
		name, text, param string
		want              bool
	}{
		{"embedded in a longer name", "granular_scopes is required", "scopes", false},
		{"the longer name itself", "granular_scopes is required", "granular_scopes", true},
		{"alone between quotes", "one of 'scopes' or 'granular_scopes' is required", "scopes", true},
		{"at the end", "missing scopes", "scopes", true},
		{"absent", "group_id is required", "scopes", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := namesParam(tc.text, tc.param); got != tc.want {
				t.Errorf("namesParam(%q, %q) = %v, want %v", tc.text, tc.param, got, tc.want)
			}
		})
	}
}

// schemaPlaceholder returns a placeholder for the property name, whose schema
// is prop, that the schema accepts down to its items: a list holds one
// placeholder item, and an object with properties carries a placeholder in
// each property it requires. Every other value is [placeholderParam]'s. The
// meta params check under full holds a list's items to their schema, so an
// empty object in a list of objects is refused there before any handler runs.
func schemaPlaceholder(name string, prop map[string]any) any {
	typ, _ := prop["type"].(string)
	if types, ok := prop["type"].([]any); ok {
		for _, candidate := range types {
			if s, _ := candidate.(string); s != "null" {
				typ = s
			}
		}
	}
	switch typ {
	case "array":
		items, _ := prop["items"].(map[string]any)
		return []any{schemaPlaceholder(name, items)}
	case "object":
		props, _ := prop["properties"].(map[string]any)
		value := make(map[string]any)
		for _, field := range requiredInputs(prop) {
			fieldProp, _ := props[field].(map[string]any)
			value[field] = schemaPlaceholder(field, fieldProp)
		}
		return value
	}
	return placeholderParam(name, prop)
}

// TestMetaSchema_InlineModesAdvertiseEachActionsParams verifies that ListTools
// in compact and full mode emits the per-action params definitions in the
// meta-tool InputSchema, while opaque mode does not, and that no mode lists a
// combinator or a conditional at the root, which the Anthropic Messages API
// refuses for the whole tool list. This is the LLM-facing visible difference.
func TestMetaSchema_InlineModesAdvertiseEachActionsParams(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
	})

	cases := []struct {
		mode            string
		wantDefinitions bool
	}{
		{"opaque", false},
		{"compact", true},
		{"full", true},
	}
	for _, c := range cases {
		t.Run(c.mode, func(t *testing.T) {
			schema := listedInputSchema(t, metaSessionWithMode(t, c.mode, handler), "gitlab_project")
			definitions, hasDefinitions := schema["$defs"].(map[string]any)
			if hasDefinitions != c.wantDefinitions {
				t.Errorf("mode=%s: per-action definitions present = %v, want %v", c.mode, hasDefinitions, c.wantDefinitions)
			}
			if _, defined := definitions["get"]; c.wantDefinitions && !defined {
				t.Errorf("mode=%s: no definition of the get action's params among %d", c.mode, len(definitions))
			}
			if found := toolutil.RootCombinators(schema); len(found) > 0 {
				t.Errorf("mode=%s: the envelope lists %v at its root", c.mode, found)
			}
		})
	}
}

// listedInputSchema returns the input schema session lists for the tool
// named name, as the map a client decodes it into.
func listedInputSchema(t *testing.T, session *mcp.ClientSession, name string) map[string]any {
	t.Helper()
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	for _, tool := range result.Tools {
		if tool.Name != name {
			continue
		}
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok {
			t.Fatalf("%s InputSchema is not a map: %T", name, tool.InputSchema)
		}
		return schema
	}
	t.Fatalf("%s not in tools list", name)
	return nil
}

// TestMetaParamSchema_ReportsTheSelectedMode verifies the package's reader
// of the meta parameter-schema mode follows its scoped setter.
func TestMetaParamSchema_ReportsTheSelectedMode(t *testing.T) {
	defer SetMetaParamSchemaScoped("compact")()
	if got := MetaParamSchema(); got != "compact" {
		t.Errorf("MetaParamSchema() = %q, want compact", got)
	}
}
