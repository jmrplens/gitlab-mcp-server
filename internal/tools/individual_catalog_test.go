// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/elicitation"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamic"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/pipelines"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestLeaveOutClosedBlanks_ProjectedCall_IsPassedOnWithoutThem verifies that
// the call of a tool projected from the catalog reaches the SDK without the
// parameter it leaves out by giving it blank, in a request of its own: the
// one the client sent, which the middlewares outside this one hold, keeps its
// arguments. A tool the catalog does not project, and any other method, are
// passed on as they came.
func TestLeaveOutClosedBlanks_ProjectedCall_IsPassedOnWithoutThem(t *testing.T) {
	type input struct {
		Sort string `json:"sort,omitempty"`
	}
	routes := map[string]toolutil.ActionRoute{"gitlab_widget_list": {
		InputType: reflect.TypeFor[input](),
		InputSchema: map[string]any{"properties": map[string]any{
			"sort": map[string]any{"type": "string", "enum": []any{"asc", "desc"}},
		}},
	}}
	call := func(tool string) mcp.Request {
		return &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: tool, Arguments: json.RawMessage(`{"sort":""}`)}}
	}
	cases := []struct {
		name string
		req  mcp.Request
		want string
	}{
		{name: "a projected tool", req: call("gitlab_widget_list"), want: `{}`},
		{name: "a tool registered outside the catalog", req: call("gitlab_server"), want: `{"sort":""}`},
		{name: "another method", req: &mcp.ListToolsRequest{Params: &mcp.ListToolsParams{}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var passed mcp.Request
			handler := leaveOutClosedBlanks(routes)(func(_ context.Context, _ string, req mcp.Request) (mcp.Result, error) {
				passed = req
				return nil, nil //nolint:nilnil // the middleware reads neither
			})
			if _, err := handler(t.Context(), "tools/call", tc.req); err != nil {
				t.Fatal(err)
			}
			sent, isCall := tc.req.(*mcp.CallToolRequest)
			if !isCall {
				if passed != tc.req {
					t.Errorf("passed on %v, want the request as it came", passed)
				}
				return
			}
			got, _ := passed.(*mcp.CallToolRequest)
			if got == nil || string(got.Params.Arguments) != tc.want {
				t.Errorf("passed on %v, want the arguments %s", passed, tc.want)
			}
			if arguments := string(sent.Params.Arguments); arguments != `{"sort":""}` {
				t.Errorf("the client's own request now carries %s", arguments)
			}
		})
	}
}

// TestRegisterIndividualCatalogTools_GoldenSnapshotParity verifies RegisterIndividualCatalogTools when golden snapshot parity.
func TestRegisterIndividualCatalogTools_GoldenSnapshotParity(t *testing.T) {
	goldenPath := filepath.Join("testdata", "tools_individual.json")
	goldenData, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden file %s: %v", goldenPath, err)
	}
	var golden []toolSnapshot
	if unmarshalErr := json.Unmarshal(goldenData, &golden); unmarshalErr != nil {
		t.Fatalf("parse golden file %s: %v", goldenPath, unmarshalErr)
	}
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Enterprise: true, IncludeMCP: true})
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{PageSize: 2000, SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{
		IncludeStandaloneUtilities: true,
		SchemaCacheKey:             IndividualSchemaCacheKey(edition.Ultimate, edition.BuildEnterprise),
	})

	tools := listToolsFromServer(t, server)
	gotSnapshots := buildSnapshots(t, tools)
	registered := make(map[string]struct{}, len(gotSnapshots))
	for _, snapshot := range gotSnapshots {
		registered[snapshot.Name] = struct{}{}
	}
	wantSnapshots := make([]toolSnapshot, 0, len(gotSnapshots))
	for _, snapshot := range golden {
		if _, ok := registered[snapshot.Name]; ok {
			wantSnapshots = append(wantSnapshots, snapshot)
		}
	}

	compareSnapshotSlices(t, goldenPath, wantSnapshots, gotSnapshots)
}

// TestRegisterIndividualCatalogTools_BothBuildsInOneProcess_EachServeTheirOwnSchema
// registers one tool of a Community Edition instance, of an Enterprise Edition
// one without a license and of the first again, as an HTTP server of several
// instances does, and then one of a licensed self-managed instance, of
// GitLab.com at the same tier and of the first again. The compiled schemas are
// kept for the process, so a key that named the tier alone would serve the
// second of each three the schema of the first, and whichever came first in the
// process the other of the two is the wrong one.
func TestRegisterIndividualCatalogTools_BothBuildsInOneProcess_EachServeTheirOwnSchema(t *testing.T) {
	const listTool, enterpriseInput = "gitlab_mr_list", "approved_by_ids"
	const updateTool, dotComInput = "gitlab_group_update", "web_based_commit_signing_enabled"
	for _, tc := range []struct {
		name        string
		tool, input string
		tier        edition.Tier
		build       edition.Build
		want        bool
	}{
		{name: "Community Edition", tool: listTool, input: enterpriseInput, build: edition.BuildCommunity},
		{name: "Enterprise Edition without a license", tool: listTool, input: enterpriseInput, build: edition.BuildEnterprise, want: true},
		{name: "Community Edition again", tool: listTool, input: enterpriseInput, build: edition.BuildCommunity},
		{name: "Ultimate", tool: updateTool, input: dotComInput, tier: edition.Ultimate, build: edition.BuildEnterprise},
		{name: "GitLab.com Ultimate", tool: updateTool, input: dotComInput, tier: edition.Ultimate, build: edition.BuildGitLabDotCom, want: true},
		{name: "Ultimate again", tool: updateTool, input: dotComInput, tier: edition.Ultimate, build: edition.BuildEnterprise},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var client *gitlabclient.Client
			if tc.build == edition.BuildGitLabDotCom {
				client = newGitLabDotComClient(t)
			}
			catalog := mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: tc.tier, Build: tc.build})
			server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
			RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{
				AllowedToolNames: []string{tc.tool},
				SchemaCacheKey:   IndividualSchemaCacheKey(tc.tier, tc.build),
			})
			listed := listToolsFromServer(t, server)
			if len(listed) != 1 {
				t.Fatalf("listed %d tools, want %s alone", len(listed), tc.tool)
			}
			schema, err := json.Marshal(listed[0].InputSchema)
			if err != nil {
				t.Fatalf("encode the schema: %v", err)
			}
			if got := strings.Contains(string(schema), `"`+tc.input+`":`); got != tc.want {
				t.Errorf("the schema of %s offers %s = %t, want %t", tc.tool, tc.input, got, tc.want)
			}
		})
	}
}

// TestRegisterAll_CatalogBackedMatchesCatalogProjectionToolNames covers RegisterAll with table-driven subtests for catalog backed matches catalog projection tool names.
func TestRegisterAll_CatalogBackedMatchesCatalogProjectionToolNames(t *testing.T) {
	testCases := []struct {
		name       string
		client     *gitlabclient.Client
		enterprise bool
	}{
		{name: "free on an enterprise edition build", client: newTestClient(t, auditHandler())},
		{name: "self-managed enterprise", client: newTestClient(t, auditHandler()), enterprise: true},
		{name: "gitlab.com enterprise", client: newGitLabDotComClient(t), enterprise: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tier := edition.TierForEnterprise(tc.enterprise)
			catalog := mustBuildActionCatalog(t, tc.client, ActionCatalogOptions{Enterprise: tc.enterprise, Build: edition.BuildEnterprise, IncludeMCP: true})
			expectedServer := mcp.NewServer(&mcp.Implementation{Name: "expected", Version: "0.0.1"}, &mcp.ServerOptions{PageSize: 2000, SchemaCache: testSchemaCache})
			// The same schema cache key RegisterAll below passes, since this is
			// the same tier's catalog: the comparison is over tool names, and
			// registering the expected surface the way the real one registers
			// is what the test claims the two are equivalent apart from.
			RegisterIndividualCatalogTools(expectedServer, catalog, IndividualCatalogRegisterOptions{IncludeStandaloneUtilities: true, SchemaCacheKey: IndividualSchemaCacheKey(tier, edition.BuildEnterprise)})
			RegisterMetaStandaloneTools(expectedServer, tc.client, tier, edition.BuildEnterprise)
			expectedNames := toolNamesFromServer(t, expectedServer)

			catalogServer := mcp.NewServer(&mcp.Implementation{Name: "catalog", Version: "0.0.1"}, &mcp.ServerOptions{PageSize: 2000, SchemaCache: testSchemaCache})
			RegisterAll(catalogServer, tc.client, tier, edition.BuildEnterprise)
			catalogNames := toolNamesFromServer(t, catalogServer)

			missing, extra := diffStringSlices(expectedNames, catalogNames)
			if len(missing) > 0 || len(extra) > 0 {
				t.Fatalf("RegisterAll catalog projection name drift\nmissing: %v\nextra: %v", missing, extra)
			}
		})
	}
}

// TestRegisterIndividualCatalogTools_ExecutesCatalogHandler verifies RegisterIndividualCatalogTools when executes catalog handler.
func TestRegisterIndividualCatalogTools_ExecutesCatalogHandler(t *testing.T) {
	type echoInput struct {
		Value string `json:"value" jsonschema:"Value to echo,required"`
	}
	type echoOutput struct {
		Message string `json:"message"`
	}

	called := false
	catalog := testIndividualCatalog(t, toolutil.NewActionSpec("echo", toolutil.RouteAction(nil,
		func(_ context.Context, _ *gitlabclient.Client, input echoInput) (echoOutput, error) {
			called = true
			return echoOutput{Message: input.Value}, nil
		}), toolutil.ActionSpecOptions{
		ReadOnly:       true,
		Idempotent:     true,
		OpenWorld:      true,
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_echo", Title: "Echo", Description: "Echo a value."},
	}))

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{})
	session := connectServerForTools(t, server)
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "gitlab_test_echo",
		Arguments: map[string]any{"value": "hello"},
	})
	if err != nil {
		t.Fatalf("CallTool() error = %v", err)
	}
	if result.IsError {
		t.Fatalf("CallTool() IsError = true: %#v", result.Content)
	}
	if !called {
		t.Fatal("catalog handler was not called")
	}
	structured, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	var output echoOutput
	if unmarshalErr := json.Unmarshal(structured, &output); unmarshalErr != nil {
		t.Fatalf("unmarshal structured content: %v", unmarshalErr)
	}
	if output.Message != "hello" {
		t.Fatalf("output message = %q, want hello", output.Message)
	}
}

// TestRegisterIndividualCatalogTools_ReadOnlyAndSafeModePolicies verifies RegisterIndividualCatalogTools when read only and safe mode policies.
func TestRegisterIndividualCatalogTools_ReadOnlyAndSafeModePolicies(t *testing.T) {
	type input struct {
		Value string `json:"value" jsonschema:"Value,required"`
	}
	type output struct {
		Value string `json:"value"`
	}

	mutatingCalled := false
	readSpec := toolutil.NewActionSpec("read", toolutil.RouteAction(nil,
		func(_ context.Context, _ *gitlabclient.Client, input input) (output, error) {
			return output(input), nil
		}), toolutil.ActionSpecOptions{
		ReadOnly:       true,
		Idempotent:     true,
		OpenWorld:      true,
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_read", Title: "Read", Description: "Read a value."},
	})
	writeSpec := toolutil.NewActionSpec("write", toolutil.RouteAction(nil,
		func(_ context.Context, _ *gitlabclient.Client, input input) (output, error) {
			mutatingCalled = true
			return output(input), nil
		}), toolutil.ActionSpecOptions{
		ReadOnly:       false,
		Idempotent:     false,
		OpenWorld:      true,
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_write", Title: "Write", Description: "Write a value."},
	})
	catalog := testIndividualCatalog(t, readSpec, writeSpec)

	readOnlyServer := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(readOnlyServer, catalog, IndividualCatalogRegisterOptions{ReadOnlyOnly: true})
	readOnlyNames := toolNamesFromServer(t, readOnlyServer)
	if strings.Join(readOnlyNames, ",") != "gitlab_test_read" {
		t.Fatalf("read-only registered tools = %v, want only gitlab_test_read", readOnlyNames)
	}

	safeServer := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(safeServer, catalog, IndividualCatalogRegisterOptions{SafeMode: true})
	session := connectServerForTools(t, safeServer)
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "gitlab_test_write",
		Arguments: map[string]any{"value": "blocked"},
	})
	if err != nil {
		t.Fatalf("CallTool() error = %v", err)
	}
	if mutatingCalled {
		t.Fatal("mutating handler was called in safe mode")
	}
	if len(result.Content) == 0 {
		t.Fatalf("safe mode result content = %#v, want blocked preview", result.Content)
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("safe mode result content = %#v, want blocked preview", result.Content)
	}
	if preview, isPreview := toolutil.ParseSafeModePreview(text.Text); !isPreview || preview.Tool != "gitlab_test_write" {
		t.Fatalf("safe mode result text = %q, want a blocked preview naming gitlab_test_write", text.Text)
	}

	// The other half of what safe mode means: reads keep working. A mode that
	// intercepted every call would be read-only mode with a worse message, and
	// nothing about the blocked write above would say which of the two this is.
	readResult, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "gitlab_test_read",
		Arguments: map[string]any{"value": "served"},
	})
	if err != nil {
		t.Fatalf("CallTool(read) error = %v", err)
	}
	if readResult.IsError {
		t.Fatalf("safe mode intercepted a read-only action: %#v", readResult.Content)
	}
	readText, ok := readResult.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(readText.Text, "served") {
		t.Fatalf("safe mode read result = %#v, want the handler's own answer", readResult.Content)
	}
}

// TestRegisterIndividualCatalogTools_NextSteps_NameTheIndividualTool verifies
// that a next step an individual tool serves names the action by the
// individual tool it is registered as, and that a step naming an action this
// registration left out, or one no catalog holds, is left as it was written
// (issue 1325).
//
// No individual tool is named by a canonical ID and no rule derives the name
// from one, so the hint the formatter wrote, "Use action '<id>'", named
// nothing the model could call. Excluding the target tool is what proves the
// rewrite asks what was registered rather than what the catalog declares.
func TestRegisterIndividualCatalogTools_NextSteps_NameTheIndividualTool(t *testing.T) {
	tests := []struct {
		name    string
		exclude []string
		want    string
	}{
		{name: "a registered target", want: "- Use gitlab_test_hints_get to read one"},
		{name: "an excluded target", exclude: []string{"gitlab_test_hints_get"}, want: "- Use action 'test_hints.get' to read one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			catalog := hintProbeCatalog(t)
			server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
			RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{ExcludeToolNames: tt.exclude})

			text := callForText(t, server, "gitlab_test_hints_list", map[string]any{})
			want := strings.ReplaceAll(tt.want, "test_hints.get", metaProbeGetID(t, catalog))
			for _, fragment := range []string{want, "- Use action 'other.missing' to do something else"} {
				t.Run(fragment, func(t *testing.T) {
					if !strings.Contains(text, fragment) {
						t.Errorf("text = %q, want it to contain %q", text, fragment)
					}
				})
			}
		})
	}
}

// metaProbeGetID returns the canonical ID of the get action of
// [hintProbeCatalog].
func metaProbeGetID(t *testing.T, catalog *actioncatalog.Catalog) string {
	t.Helper()
	for _, action := range catalog.Actions() {
		if action.Name == "get" {
			return string(action.ID)
		}
	}
	t.Fatal("the probe catalog holds no get action")
	return ""
}

// TestIndividualActionCalls_FirstActionOwnsASharedName verifies that a tool
// name two actions declare resolves for the first of them in registration
// order, which is the one registration binds it to, and for no other, and that
// an action declaring no name is not answered (issue 1325). Resolving the
// second would send a model to a tool that runs a different action.
func TestIndividualActionCalls_FirstActionOwnsASharedName(t *testing.T) {
	route := toolutil.RouteAction(nil, func(_ context.Context, _ *gitlabclient.Client, _ struct{}) (struct{}, error) {
		return struct{}{}, nil
	})
	spec := func(action, tool string) toolutil.ActionSpec {
		return toolutil.NewActionSpec(action, route, toolutil.ActionSpecOptions{
			ReadOnly: true, OwnerPackage: "tools",
			IndividualTool: toolutil.IndividualToolSpec{Name: tool, Title: "T", Description: "Probe."},
		})
	}
	catalog := testIndividualCatalog(t, spec("first", "gitlab_test_shared"), spec("second", "gitlab_test_shared"), spec("nameless", ""))
	ids := map[string]string{}
	for _, action := range catalog.Actions() {
		ids[action.Name] = string(action.ID)
	}

	calls := IndividualActionCalls(catalog)
	if name, ok := calls(ids["first"]); !ok || name != "gitlab_test_shared" {
		t.Errorf("calls(first) = %q, %t, want gitlab_test_shared, true", name, ok)
	}
	for _, action := range []string{"second", "nameless"} {
		t.Run(action, func(t *testing.T) {
			if name, ok := calls(ids[action]); ok {
				t.Errorf("calls(%s) = %q, true, want it unanswered", action, name)
			}
		})
	}
}

// TestRegisterIndividualCatalogTools_EditionFilters covers RegisterIndividualCatalogTools with table-driven subtests for edition filters.
func TestRegisterIndividualCatalogTools_EditionFilters(t *testing.T) {
	newSpec := func(name string, opts toolutil.ActionSpecOptions) toolutil.ActionSpec {
		opts.ReadOnly = true
		opts.Idempotent = true
		opts.OpenWorld = true
		opts.OwnerPackage = "tools"
		opts.IndividualTool = toolutil.IndividualToolSpec{Name: "gitlab_test_" + name, Title: toolutil.TitleFromName("gitlab_test_" + name), Description: "Test tool."}
		return toolutil.NewActionSpec(name, toolutil.RouteAction(nil,
			func(_ context.Context, _ *gitlabclient.Client, _ struct{}) (struct{}, error) {
				return struct{}{}, nil
			}), opts)
	}

	catalog := testIndividualCatalog(
		t,
		newSpec("base", toolutil.ActionSpecOptions{}),
		newSpec("enterprise", toolutil.ActionSpecOptions{Edition: "premium"}),
		newSpec("dotcom", toolutil.ActionSpecOptions{GitLabDotComOnly: true}),
		newSpec("selfmanaged", toolutil.ActionSpecOptions{SelfManagedOnly: true}),
		newSpec("build", toolutil.ActionSpecOptions{EnterpriseBuildOnly: true}),
	)

	testCases := []struct {
		name string
		opts IndividualCatalogRegisterOptions
		want []string
	}{
		{name: "base", opts: IndividualCatalogRegisterOptions{ApplyEditionFilters: true}, want: []string{"gitlab_test_base", "gitlab_test_selfmanaged"}},
		{name: "enterprise", opts: IndividualCatalogRegisterOptions{ApplyEditionFilters: true, Enterprise: true}, want: []string{"gitlab_test_base", "gitlab_test_build", "gitlab_test_enterprise", "gitlab_test_selfmanaged"}},
		{name: "gitlab.com free", opts: IndividualCatalogRegisterOptions{ApplyEditionFilters: true, GitLabDotCom: true}, want: []string{"gitlab_test_base", "gitlab_test_build", "gitlab_test_dotcom"}},
		{name: "gitlab.com enterprise", opts: IndividualCatalogRegisterOptions{ApplyEditionFilters: true, Enterprise: true, GitLabDotCom: true}, want: []string{"gitlab_test_base", "gitlab_test_build", "gitlab_test_dotcom", "gitlab_test_enterprise"}},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
			RegisterIndividualCatalogTools(server, catalog, tc.opts)
			names := toolNamesFromServer(t, server)
			if strings.Join(names, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("registered tools = %v, want %v", names, tc.want)
			}
		})
	}
}

// TestRegisterIndividualCatalogTools_AllowExcludeAndDuplicateTools verifies
// allow lists, exclude lists, and duplicate individual tool names are resolved
// deterministically.
//
// The catalog contains keep, skip, excluded, and duplicate actions. Registration
// should include allowed tools, remove explicitly excluded tools, and register a
// duplicate tool name only once.
func TestRegisterIndividualCatalogTools_AllowExcludeAndDuplicateTools(t *testing.T) {
	newSpec := func(actionName, toolName string) toolutil.ActionSpec {
		return toolutil.NewActionSpec(actionName, toolutil.RouteAction(nil,
			func(_ context.Context, _ *gitlabclient.Client, _ struct{}) (struct{}, error) {
				return struct{}{}, nil
			}), toolutil.ActionSpecOptions{
			ReadOnly:       true,
			Idempotent:     true,
			OpenWorld:      true,
			OwnerPackage:   "tools",
			IndividualTool: toolutil.IndividualToolSpec{Name: toolName, Title: toolutil.TitleFromName(toolName), Description: "Test tool."},
		})
	}

	catalog := testIndividualCatalog(
		t,
		newSpec("keep", "gitlab_test_keep"),
		newSpec("skip", "gitlab_test_skip"),
		newSpec("excluded", "gitlab_test_excluded"),
		newSpec("duplicate_a", "gitlab_test_duplicate"),
		newSpec("duplicate_b", "gitlab_test_duplicate"),
	)

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{
		AllowedToolNames: []string{"gitlab_test_keep", "gitlab_test_excluded", "gitlab_test_duplicate"},
		ExcludeToolNames: []string{"gitlab_test_excluded"},
	})

	names := toolNamesFromServer(t, server)
	if strings.Join(names, ",") != "gitlab_test_duplicate,gitlab_test_keep" {
		t.Fatalf("registered tools = %v, want duplicate once and keep", names)
	}
}

// TestRegisterIndividualCatalogTools_SkipsIneligibleGroup verifies individual
// projection ignores catalog groups that are not eligible for the selected
// surface.
//
// The test builds a runtime utility group without standalone utility opt-in and
// expects no tools to be registered. This prevents internal maintenance surfaces
// from leaking into individual mode by default.
func TestRegisterIndividualCatalogTools_SkipsIneligibleGroup(t *testing.T) {
	spec := toolutil.NewActionSpec("runtime", toolutil.RouteAction(nil,
		func(_ context.Context, _ *gitlabclient.Client, _ struct{}) (struct{}, error) {
			return struct{}{}, nil
		}), toolutil.ActionSpecOptions{
		ReadOnly:       true,
		Idempotent:     true,
		OpenWorld:      true,
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_runtime", Title: "Runtime", Description: "Runtime utility."},
	})
	group, err := actioncatalog.GroupFromSpecs(actioncatalog.GroupOptions{
		ToolName:     "gitlab_test_runtime",
		OwnerPackage: "tools",
		SurfaceKind:  actioncatalog.SurfaceKindRuntimeUtility,
	}, []toolutil.ActionSpec{spec})
	if err != nil {
		t.Fatalf("GroupFromSpecs() error = %v", err)
	}
	catalog := actioncatalog.NewCatalog()
	if err = catalog.AddGroup(group); err != nil {
		t.Fatalf("AddGroup() error = %v", err)
	}

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{})
	if names := toolNamesFromServer(t, server); len(names) != 0 {
		t.Fatalf("registered tools = %v, want none", names)
	}
}

// TestRegisterIndividualCatalogTools_DestructiveConfirmationDeclined verifies a
// declined elicitation prevents destructive catalog handlers from executing.
//
// The in-memory MCP client always declines the confirmation request. The test
// expects cancellation text and asserts the destructive handler was never called,
// preserving the safety guard for individual tool projection.
func TestRegisterIndividualCatalogTools_DestructiveConfirmationDeclined(t *testing.T) {
	called := false
	spec := toolutil.NewActionSpec("delete", toolutil.RouteAction(nil,
		func(_ context.Context, _ *gitlabclient.Client, _ struct{}) (struct{}, error) {
			called = true
			return struct{}{}, nil
		}), toolutil.ActionSpecOptions{
		Destructive:    true,
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_delete", Title: "Delete", Description: "Delete test."},
	})
	catalog := testIndividualCatalog(t, spec)
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{})

	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	serverSession, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "decline"}, nil
		},
	})
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		_ = serverSession.Close()
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		session.Close()
		_ = serverSession.Close()
	})

	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "gitlab_test_delete", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("CallTool() error = %v", err)
	}
	if called {
		t.Fatal("destructive handler executed after declined confirmation")
	}
	// A decline reads as a decline: the message tells the model the user said
	// no, which is a different next move from a dialog that was dismissed.
	if !strings.Contains(result.Content[0].(*mcp.TextContent).Text, "declined") {
		t.Fatalf("result = %#v, want a message saying the user declined", result.Content)
	}
}

// TestRegisterIndividualCatalogTools_ForgedRequestState_FailsClosed verifies
// the destructive guard's own failure path: when the confirmation state cannot
// be read at all, the call fails rather than proceeding.
//
// A requestState this server never issued is the shape that matters, because it
// is the one an attacker can send. Reading it fails, and the only safe answer to
// "I cannot tell whether this was confirmed" is to refuse: a guard that fell
// through to the handler on an unreadable state would be a guard anyone could
// switch off by sending garbage.
func TestRegisterIndividualCatalogTools_ForgedRequestState_FailsClosed(t *testing.T) {
	var called atomic.Bool
	spec := toolutil.NewActionSpec("delete", toolutil.RouteAction(nil,
		func(_ context.Context, _ *gitlabclient.Client, _ struct{}) (struct{}, error) {
			called.Store(true)
			return struct{}{}, nil
		}), toolutil.ActionSpecOptions{
		Destructive:    true,
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_delete", Title: "Delete", Description: "Delete test."},
	})
	catalog := testIndividualCatalog(t, spec)
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{})

	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	serverSession, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirmed": true}}, nil
		},
	})
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		_ = serverSession.Close()
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		session.Close()
		_ = serverSession.Close()
	})

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:         "gitlab_test_delete",
		Arguments:    map[string]any{},
		RequestState: "not-a-state-this-server-issued",
	})

	// The SDK surfaces a handler's coded error as a transport error or as an
	// error result depending on the negotiated revision; what must not happen
	// is a successful call.
	if err == nil && (result == nil || !result.IsError) {
		t.Fatalf("a forged requestState was accepted (result = %+v); the guard can be bypassed by sending one", result)
	}
	if called.Load() {
		t.Error("the destructive route ran despite a confirmation that could not be read")
	}
}

// TestRegisterIndividualCatalogTools_InputRequiredResultSurfaced verifies
// that individualCatalogHandler surfaces an *elicitation.InputRequiredError
// returned by a route handler as a successful tool result instead of a
// JSON-RPC error. This is the multi round-trip (MRTR) elicitation contract:
// a wizard-style action's first invocation has no answer yet, so it queues
// an input request and must return normally (result, nil error) so the SDK
// client middleware can retry the call with the user's answer attached.
// Without this branch, a pending MRTR elicitation would surface to the
// client as a tool call error instead of the input-required result the
// protocol expects, breaking every interactive elicitation tool.
//
// The in-memory client accepts the elicitation prompt, so the SDK's
// middleware completes the full round trip inside one CallTool invocation:
// the first internal call hits individualCatalogHandler's
// InputRequiredResultFromError branch and returns the queued input
// request, the client answers it, and the retry reaches the handler's
// success path.
func TestRegisterIndividualCatalogTools_InputRequiredResultSurfaced(t *testing.T) {
	var called atomic.Bool
	spec := toolutil.NewActionSpec("confirm_thing", toolutil.RouteActionWithRequest(nil,
		func(ctx context.Context, req *mcp.CallToolRequest, _ *gitlabclient.Client, _ struct{}) (struct{}, error) {
			fl, err := elicitation.FlowFromRequest(ctx, req)
			if err != nil {
				return struct{}{}, err
			}
			confirmed, confirmErr := fl.Confirm(ctx, "confirm", i18n.Verbatim("Proceed?"))
			if confirmErr != nil {
				if errors.Is(confirmErr, elicitation.ErrInputPending) {
					// Mirrors elicitationtools.flowError: a pending MRTR answer
					// must surface as *elicitation.InputRequiredError, not a
					// plain error, so individualCatalogHandler returns the
					// queued input-required result instead of failing the call.
					return struct{}{}, fl.PendingError()
				}
				return struct{}{}, confirmErr
			}
			// The answer itself has to be read. Discarding it would let the
			// handler complete on a form the user submitted with the box
			// unticked, and this test would still pass — while asserting
			// nothing about the value that came back.
			if !confirmed {
				return struct{}{}, errors.New("confirmation was not accepted")
			}
			called.Store(true)
			return struct{}{}, nil
		}), toolutil.ActionSpecOptions{
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_confirm_thing", Title: "Confirm Thing", Description: "Confirm thing test."},
	})
	catalog := testIndividualCatalog(t, spec)
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{})

	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	serverSession, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	var answered atomic.Int32
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			answered.Add(1)
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirmed": true}}, nil
		},
	})
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		_ = serverSession.Close()
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		session.Close()
		_ = serverSession.Close()
	})

	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "gitlab_test_confirm_thing", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("CallTool() error = %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if !called.Load() {
		t.Fatal("route handler never reached completion after the MRTR round trip; input-required branch may not have surfaced correctly")
	}
	// Exactly one: the handler suspended, the client answered, and the retry
	// replayed that answer from the request state instead of asking again. A
	// count of zero would mean the round trip never happened and the handler
	// completed some other way; more than one would mean the replay is not
	// working and a multi-step flow would re-prompt on every round.
	if got := answered.Load(); got != 1 {
		t.Errorf("elicitation responses = %d, want exactly 1", got)
	}
}

// TestMustIndividualToolFromCatalogAction_DescriptionFallbacks verifies
// individual tool descriptions use the action's own description, then the
// individual snapshot's description for the tool's name, then callbacks,
// usage text, then title fallback.
//
// Each table case constructs a catalog action with different description inputs
// and expects the projected MCP tool description to follow the fallback order
// used by generated individual tools. The first two cases name a tool the
// embedded individual snapshot describes and also carry a callback and a usage
// line beside the description they expect, so a projection that let the
// snapshot override the action's own description, or looked the snapshot up
// only when the action had one, would answer with a later step instead. Every
// real action's description matches its snapshot row whenever the snapshot is
// fresh, so without these two cases no test could tell the first two steps
// apart.
func TestMustIndividualToolFromCatalogAction_DescriptionFallbacks(t *testing.T) {
	newAction := func(name, usage string) actioncatalog.Action {
		return actioncatalog.Action{
			Name: name,
			Route: toolutil.ActionRoute{
				Handler:      func(context.Context, map[string]any) (any, error) { return nil, nil },
				InputSchema:  map[string]any{"type": "object"},
				OutputSchema: map[string]any{"type": "object"},
			},
			Usage:        usage,
			OwnerPackage: "tools",
			IndividualTool: toolutil.IndividualToolSpec{
				Name:  "gitlab_test_" + name,
				Title: toolutil.TitleFromName("gitlab_test_" + name),
			},
		}
	}
	const snapshotTool = "gitlab_create_user"
	snapshotDescription := catalogIndividualToolDescriptions[snapshotTool]
	if snapshotDescription == "" {
		t.Fatalf("the embedded individual snapshot holds no description for %s", snapshotTool)
	}
	generated := IndividualCatalogRegisterOptions{DescriptionForTool: func(actioncatalog.Action) string {
		return "Generated description."
	}}
	explicitAction := newAction("explicit", "Use this catalog action.")
	explicitAction.IndividualTool.Name = snapshotTool
	explicitAction.IndividualTool.Description = "Explicit description."
	snapshotAction := newAction("snapshot", "Use this catalog action.")
	snapshotAction.IndividualTool.Name = snapshotTool

	tests := []struct {
		name string
		actioncatalog.Action
		opts IndividualCatalogRegisterOptions
		want string
	}{
		{
			name:   "explicit description before the snapshot",
			Action: explicitAction,
			opts:   generated,
			want:   "Explicit description.",
		},
		{
			name:   "snapshot description before the callback",
			Action: snapshotAction,
			opts:   generated,
			want:   snapshotDescription,
		},
		{
			name:   "custom description callback",
			Action: newAction("custom", ""),
			opts: IndividualCatalogRegisterOptions{DescriptionForTool: func(actioncatalog.Action) string {
				return "Generated description."
			}},
			want: "Generated description.",
		},
		{
			name:   "usage fallback",
			Action: newAction("usage", "Use this catalog action."),
			want:   "Use this catalog action.",
		},
		{
			name:   "title fallback",
			Action: newAction("title", ""),
			want:   "Test Title.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tool := mustIndividualToolFromCatalogAction(tt.Action, nil, tt.opts)
			if tool.Description != tt.want {
				t.Fatalf("Description = %q, want %q", tool.Description, tt.want)
			}
		})
	}
}

// TestMustIndividualToolFromCatalogAction_InvalidActionPanics verifies invalid
// catalog actions fail during individual tool projection.
//
// The action lacks an output schema, so projection should panic instead of
// registering a malformed MCP tool that would fail later at runtime.
func TestMustIndividualToolFromCatalogAction_InvalidActionPanics(t *testing.T) {
	action := actioncatalog.Action{
		Name: "broken",
		Route: toolutil.ActionRoute{
			Handler:     func(context.Context, map[string]any) (any, error) { return struct{}{}, nil },
			InputSchema: map[string]any{"type": "object"},
		},
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_broken", Title: "Broken"},
	}
	assertPanics(t, func() { _ = mustIndividualToolFromCatalogAction(action, nil, IndividualCatalogRegisterOptions{}) })
}

// TestActionSpecFromCatalogAction_FormatTheCatalogLeftOff_StaysOff verifies
// that a spec rebuilt from a catalog action keeps the input schema the catalog
// holds, and that the individual tool projected from it serves that schema.
//
// The catalog action's schema is the one its spec derived, overrides included,
// and the action carries no overrides of its own. A property named email with
// no format is what an invitation's spec leaves after unsetting the central
// email format, since its email takes several addresses. Deriving the schema
// again from the action would run the central formats over it with no
// override to stop them and put the format back, on the individual surface
// alone, while meta and dynamic serve the catalog's schema as it is.
func TestActionSpecFromCatalogAction_FormatTheCatalogLeftOff_StaysOff(t *testing.T) {
	email := map[string]any{"type": "string", "description": "Email address to invite, or several separated by commas"}
	schema := map[string]any{"type": "object", "properties": map[string]any{"email": email}}
	action := actioncatalog.Action{
		Name: "invite",
		Route: toolutil.ActionRoute{
			Handler:      func(context.Context, map[string]any) (any, error) { return struct{}{}, nil },
			InputSchema:  schema,
			OutputSchema: map[string]any{"type": "object"},
		},
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_invite", Title: "Invite"},
	}

	spec := actionSpecFromCatalogAction(action)
	specProps, _ := spec.Route.InputSchema["properties"].(map[string]any)
	specEmail, _ := specProps["email"].(map[string]any)
	if format, has := specEmail["format"]; has {
		t.Errorf("rebuilt spec's email format = %v, want none: the catalog's schema carries none", format)
	}
	if specEmail["description"] != email["description"] {
		t.Errorf("rebuilt spec's email description = %v, want the catalog's %v", specEmail["description"], email["description"])
	}

	tool := mustIndividualToolFromCatalogAction(action, nil, IndividualCatalogRegisterOptions{})
	served, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatalf("marshal served input schema: %v", err)
	}
	if strings.Contains(string(served), `"format"`) {
		t.Errorf("served individual input schema = %s, want no format on email", served)
	}

	if _, has := email["format"]; has {
		t.Error("the catalog action's own email property was given a format")
	}
}

// TestRegisterIndividualCatalogTools_InvitationEmail_PublishesNoFormat verifies
// that the two invitation tools the individual surface serves publish their
// email with no format, as the meta and dynamic surfaces do, while a tool
// whose email is one address keeps the central email format.
//
// GitLab splits an invitation's email on commas and checks each address, so
// a format, which names one value, would describe the list it takes as a
// single address. The golden snapshot parity tests hold the same schemas, but
// only with the freshness comparisons checked, and the stack that unset the
// format shipped with them deferred.
func TestRegisterIndividualCatalogTools_InvitationEmail_PublishesNoFormat(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
	})
	session := newMCPSession(t, handler, true)
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	served := make(map[string]*mcp.Tool, len(result.Tools))
	for _, tool := range result.Tools {
		served[tool.Name] = tool
	}

	tests := []struct {
		name       string
		wantFormat string
	}{
		{name: "gitlab_group_invite"},
		{name: "gitlab_project_invite"},
		{name: "gitlab_create_user", wantFormat: "email"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tool, ok := served[tt.name]
			if !ok {
				t.Fatalf("the individual surface serves no %s", tt.name)
			}
			schema, marshalErr := json.Marshal(tool.InputSchema)
			if marshalErr != nil {
				t.Fatalf("marshal %s input schema: %v", tt.name, marshalErr)
			}
			var decoded struct {
				Properties map[string]map[string]any `json:"properties"`
			}
			if decodeErr := json.Unmarshal(schema, &decoded); decodeErr != nil {
				t.Fatalf("decode %s input schema: %v", tt.name, decodeErr)
			}
			email, ok := decoded.Properties["email"]
			if !ok {
				t.Fatalf("%s publishes no email parameter", tt.name)
			}
			format, has := email["format"]
			if tt.wantFormat == "" {
				if has {
					t.Errorf("%s email format = %v, want none: it takes several addresses separated by commas", tt.name, format)
				}
				return
			}
			if format != tt.wantFormat {
				t.Errorf("%s email format = %v (declared %t), want %q", tt.name, format, has, tt.wantFormat)
			}
		})
	}
}

// TestIndividualCatalogActionReadOnly_AnnotationOverride verifies that the
// read-only decision registration makes honors an individual annotation
// override only where the override narrows.
//
// An override that declares a mutating action read-only is ignored: this helper
// is what safe mode branches on and what the ReadOnlyOnly filter follows, so
// honoring it would let a spec silently widen --read-only and --safe-mode on
// one surface while the dynamic and meta surfaces removed the same action.
// An override that declares a read-only action mutating is honored, because it
// only ever removes access.
func TestIndividualCatalogActionReadOnly_AnnotationOverride(t *testing.T) {
	truth, falsehood := true, false
	tests := []struct {
		name     string
		action   actioncatalog.Action
		wantRead bool
	}{
		{
			name:     "no override follows the catalog",
			action:   actioncatalog.Action{ReadOnly: false},
			wantRead: false,
		},
		{
			name: "read-only claim on a mutating action is ignored",
			action: actioncatalog.Action{ReadOnly: false, IndividualTool: toolutil.IndividualToolSpec{
				AnnotationOverrides: toolutil.IndividualToolAnnotationOverrides{ReadOnly: &truth},
			}},
			wantRead: false,
		},
		{
			name: "mutating claim on a read-only action is honored",
			action: actioncatalog.Action{ReadOnly: true, IndividualTool: toolutil.IndividualToolSpec{
				AnnotationOverrides: toolutil.IndividualToolAnnotationOverrides{ReadOnly: &falsehood},
			}},
			wantRead: false,
		},
		{
			name: "read-only claim on a read-only action changes nothing",
			action: actioncatalog.Action{ReadOnly: true, IndividualTool: toolutil.IndividualToolSpec{
				AnnotationOverrides: toolutil.IndividualToolAnnotationOverrides{ReadOnly: &truth},
			}},
			wantRead: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := individualCatalogActionReadOnly(tt.action); got != tt.wantRead {
				t.Errorf("individualCatalogActionReadOnly() = %t, want %t", got, tt.wantRead)
			}
		})
	}
}

// TestRegisterIndividualCatalogTools_NilInputs verifies nil server or catalog
// inputs are ignored without panicking.
func TestRegisterIndividualCatalogTools_NilInputs(t *testing.T) {
	RegisterIndividualCatalogTools(nil, nil, IndividualCatalogRegisterOptions{})
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(server, nil, IndividualCatalogRegisterOptions{})
}

// TestRegisterIndividualCatalogTools_NilServerWithACatalogRegistersNothing is
// the half of the nil guard a pair of nils cannot reach.
//
// A nil server with nothing to register proves nothing: both inputs have to be
// checked, and only a catalog carrying a projectable action makes the server
// half decide anything. Without it the loop reaches mcp.AddTool, which reads
// the server's schema cache before it does anything else and takes the process
// down with it.
func TestRegisterIndividualCatalogTools_NilServerWithACatalogRegistersNothing(t *testing.T) {
	catalog := testIndividualCatalog(t, toolutil.NewActionSpec("get", toolutil.RouteAction(nil,
		func(_ context.Context, _ *gitlabclient.Client, _ struct{}) (struct{}, error) {
			return struct{}{}, nil
		}), toolutil.ActionSpecOptions{
		ReadOnly:       true,
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_nil_server", Title: "Nil server", Description: "Nil server probe."},
	}))

	RegisterIndividualCatalogTools(nil, catalog, IndividualCatalogRegisterOptions{})
}

// TestRegisterIndividualCatalogTools_SchemaCacheKeyDecidesWhatIsCompiled covers
// what the option is for: with a key, the tool's compiled schemas are kept for
// the process under it, so every later server built for the same tier registers
// the same tool without recompiling; with no key, nothing is cached at all.
//
// The second half is not a formality. The key is assembled as
// "<key>|<tool name>", so an empty key does not produce an empty one: it
// produces "|<tool name>", which caches perfectly well under a name that says
// nothing about the tier or surface the schema was pruned for. Whether
// compilation happens has to follow the key the caller gave, not the string
// that concatenation happens to make.
func TestRegisterIndividualCatalogTools_SchemaCacheKeyDecidesWhatIsCompiled(t *testing.T) {
	t.Run("a cache key keeps the compiled schema under it", func(t *testing.T) {
		toolName := "gitlab_test_schema_cached"
		registerIndividualToolForCaching(t, toolName, "zzz-schema-probe")
		if !schemaCacheHolds(t, "zzz-schema-probe|"+toolName) {
			t.Error("nothing was cached under the key registration was given, so every server rebuilding this surface recompiles the schema")
		}
	})

	t.Run("no cache key caches nothing", func(t *testing.T) {
		toolName := "gitlab_test_schema_uncached"
		registerIndividualToolForCaching(t, toolName, "")
		if schemaCacheHolds(t, "|"+toolName) {
			t.Error("a schema was cached under a key the caller never asked for, which would serve it to any surface whose tool has this name")
		}
	})
}

// registerIndividualToolForCaching registers one individual tool named toolName
// with the given schema cache key.
func registerIndividualToolForCaching(t *testing.T, toolName, cacheKey string) {
	t.Helper()
	catalog := testIndividualCatalog(t, toolutil.NewActionSpec("get", toolutil.RouteAction(nil,
		func(_ context.Context, _ *gitlabclient.Client, _ struct{}) (struct{}, error) {
			return struct{}{}, nil
		}), toolutil.ActionSpecOptions{
		ReadOnly:       true,
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: toolName, Title: "Cached", Description: "Schema cache probe."},
	}))
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{SchemaCacheKey: cacheKey})
}

// schemaCacheHolds reports whether the process schema cache already holds an
// input schema for key.
//
// It asks by compiling a schema of its own under the same key: the cache
// answers the first writer's schema to everyone afterwards, so getting its own
// probe schema back means nothing was there. The probe writes the key it
// misses, so each caller must use a key of its own.
func schemaCacheHolds(t *testing.T, key string) bool {
	t.Helper()
	probe := &mcp.Tool{InputSchema: map[string]any{
		"type":       "object",
		"properties": map[string]any{"schema_cache_probe_only": map[string]any{"type": "string"}},
	}}
	toolutil.CompileToolSchemas(probe, key)
	compiled, err := json.Marshal(probe.InputSchema)
	if err != nil {
		t.Fatalf("marshal probed schema: %v", err)
	}
	return !strings.Contains(string(compiled), "schema_cache_probe_only")
}

// TestIndividualCatalogGroupEligible_SurfaceAndEditionGates verifies group
// surface and edition gates used before individual tool projection.
//
// Every surface kind is named and every gate is asserted in both directions,
// because each decides whether a domain exists for a client and the catalog uses
// only some of them today: the interactive and GitLab-action kinds reach this
// from the dynamic and elicitation surfaces rather than from the collected
// domain groups, and a gate that only ever refuses is indistinguishable from one
// that always refuses.
func TestIndividualCatalogGroupEligible_SurfaceAndEditionGates(t *testing.T) {
	cases := []struct {
		name  string
		group actioncatalog.Group
		opts  IndividualCatalogRegisterOptions
		want  bool
	}{
		{
			name:  "a meta group is always eligible",
			group: actioncatalog.Group{SurfaceKind: actioncatalog.SurfaceKindMetaGroup},
			want:  true,
		},
		{
			name:  "an ordinary GitLab action group is always eligible",
			group: actioncatalog.Group{SurfaceKind: actioncatalog.SurfaceKindGitLabAction},
			want:  true,
		},
		{
			name:  "a runtime utility needs the opt-in",
			group: actioncatalog.Group{SurfaceKind: actioncatalog.SurfaceKindRuntimeUtility},
		},
		{
			name:  "a runtime utility with the opt-in",
			group: actioncatalog.Group{SurfaceKind: actioncatalog.SurfaceKindRuntimeUtility},
			opts:  IndividualCatalogRegisterOptions{IncludeStandaloneUtilities: true},
			want:  true,
		},
		{
			name:  "an interactive utility needs the opt-in",
			group: actioncatalog.Group{SurfaceKind: actioncatalog.SurfaceKindInteractiveUtility},
		},
		{
			name:  "an interactive utility with the opt-in",
			group: actioncatalog.Group{SurfaceKind: actioncatalog.SurfaceKindInteractiveUtility},
			opts:  IndividualCatalogRegisterOptions{IncludeStandaloneUtilities: true},
			want:  true,
		},
		{
			name:  "a dynamic controller belongs to no individual surface",
			group: actioncatalog.Group{SurfaceKind: actioncatalog.SurfaceKindDynamicController},
			opts:  IndividualCatalogRegisterOptions{IncludeStandaloneUtilities: true},
		},
		{
			name:  "an unknown surface kind is refused",
			group: actioncatalog.Group{SurfaceKind: "unknown"},
			opts:  IndividualCatalogRegisterOptions{IncludeStandaloneUtilities: true},
		},
		{
			name:  "an enterprise-only group without enterprise mode",
			group: actioncatalog.Group{SurfaceKind: actioncatalog.SurfaceKindMetaGroup, EnterpriseOnly: true},
			opts:  IndividualCatalogRegisterOptions{ApplyEditionFilters: true},
		},
		{
			name:  "an enterprise-only group on an enterprise instance",
			group: actioncatalog.Group{SurfaceKind: actioncatalog.SurfaceKindMetaGroup, EnterpriseOnly: true},
			opts:  IndividualCatalogRegisterOptions{ApplyEditionFilters: true, Enterprise: true},
			want:  true,
		},
		{
			name:  "a GitLab.com-only group off GitLab.com",
			group: actioncatalog.Group{SurfaceKind: actioncatalog.SurfaceKindMetaGroup, GitLabDotComOnly: true},
			opts:  IndividualCatalogRegisterOptions{ApplyEditionFilters: true, Enterprise: true},
		},
		{
			name:  "a GitLab.com-only group on GitLab.com",
			group: actioncatalog.Group{SurfaceKind: actioncatalog.SurfaceKindMetaGroup, GitLabDotComOnly: true},
			opts:  IndividualCatalogRegisterOptions{ApplyEditionFilters: true, Enterprise: true, GitLabDotCom: true},
			want:  true,
		},
		{
			name:  "an enterprise-only group with the filters off",
			group: actioncatalog.Group{SurfaceKind: actioncatalog.SurfaceKindMetaGroup, EnterpriseOnly: true, GitLabDotComOnly: true},
			want:  true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := individualCatalogGroupEligible(tc.group, tc.opts); got != tc.want {
				t.Errorf("individualCatalogGroupEligible() = %t, want %t", got, tc.want)
			}
		})
	}
}

// TestIndividualRegistrationOrder_LeavesOutWhatRegistrationSkips pins that the
// order a tool name is resolved against lists the groups registration visits and
// no others.
//
// The two walks have to agree on the set as well as the order: a group the
// individual surface never projects (the dynamic controller pair is one) has no
// individual tool name, so an action of it appearing in this list could only
// shadow the name of an action that does.
func TestIndividualRegistrationOrder_LeavesOutWhatRegistrationSkips(t *testing.T) {
	catalog := testIndividualCatalog(t, toolutil.NewActionSpec("get", toolutil.RouteAction(nil,
		func(_ context.Context, _ *gitlabclient.Client, _ struct{}) (struct{}, error) {
			return struct{}{}, nil
		}), toolutil.ActionSpecOptions{
		ReadOnly:       true,
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_projected", Title: "Projected", Description: "Projected."},
	}))
	controller := actioncatalog.NewGroup(actioncatalog.GroupOptions{
		ToolName:     "gitlab_test_controller",
		OwnerPackage: "tools",
		SurfaceKind:  actioncatalog.SurfaceKindDynamicController,
	})
	controller.SetAction(actioncatalog.Action{
		Name:         "find",
		OwnerPackage: "tools",
		Route:        toolutil.ActionRoute{InputSchema: map[string]any{"type": "object"}},
	})
	if err := catalog.AddGroup(controller); err != nil {
		t.Fatalf("AddGroup() error = %v", err)
	}

	ordered := actionIDsInOrder(individualRegistrationOrder(catalog))

	if !slices.Equal(ordered, []string{"test.get"}) {
		t.Errorf("registration order = %v, want only the action the individual surface projects", ordered)
	}
}

// TestRegisterIndividualCatalogTools_GroupFormatterRendersTheResult pins that a
// group's own formatter reaches the individual surface too.
//
// Both dispatchers prefer it and fall back to the shared Markdown renderer, and
// a group that declares one declares it for every surface it appears on: a
// formatter honored on the meta surface and dropped here would render the same
// action two ways depending on how the deployment was configured.
func TestRegisterIndividualCatalogTools_GroupFormatterRendersTheResult(t *testing.T) {
	const sentinel = "rendered by the group's own formatter"

	spec := toolutil.NewActionSpec("get", toolutil.RouteAction(nil,
		func(_ context.Context, _ *gitlabclient.Client, _ struct{}) (struct{}, error) {
			return struct{}{}, nil
		}), toolutil.ActionSpecOptions{
		ReadOnly:       true,
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_formatted", Title: "Formatted", Description: "Formatted."},
	})
	group, err := actioncatalog.GroupFromSpecs(actioncatalog.GroupOptions{
		ToolName:     "gitlab_test_formatted_group",
		Title:        "Formatted",
		Description:  "Formatter probe group.",
		OwnerPackage: "tools",
		SurfaceKind:  actioncatalog.SurfaceKindMetaGroup,
		FormatResult: func(any) *mcp.CallToolResult {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: sentinel}}}
		},
	}, []toolutil.ActionSpec{spec})
	if err != nil {
		t.Fatalf("GroupFromSpecs() error = %v", err)
	}
	catalog := actioncatalog.NewCatalog()
	if addErr := catalog.AddGroup(group); addErr != nil {
		t.Fatalf("AddGroup() error = %v", addErr)
	}

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{})
	session := connectServerForTools(t, server)

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "gitlab_test_formatted", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("CallTool() error = %v", err)
	}
	if len(result.Content) == 0 {
		t.Fatal("the tool returned no content at all")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T, want TextContent", result.Content[0])
	}
	if !strings.Contains(text.Text, sentinel) {
		t.Errorf("content = %q, want the group's declared formatter to have rendered it", text.Text)
	}
}

// TestRegisterIndividualCatalogTools_DestructiveConfirmationGranted covers the
// other side of the destructive guard: a call that carries the confirmation runs.
//
// A guard is only half tested by watching it refuse. The confirm parameter is
// how a model proceeds after the user has approved, and it is the only way
// through for a client that cannot be prompted, so a guard that refused it too
// would make every destructive tool unusable rather than unsafe.
func TestRegisterIndividualCatalogTools_DestructiveConfirmationGranted(t *testing.T) {
	called := false
	spec := toolutil.NewActionSpec("delete", toolutil.RouteAction(nil,
		func(_ context.Context, _ *gitlabclient.Client, _ struct{}) (struct{}, error) {
			called = true
			return struct{}{}, nil
		}), toolutil.ActionSpecOptions{
		Destructive:    true,
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_confirmed_delete", Title: "Delete", Description: "Delete test."},
	})
	catalog := testIndividualCatalog(t, spec)
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterIndividualCatalogTools(server, catalog, IndividualCatalogRegisterOptions{})
	session := connectServerForTools(t, server)

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "gitlab_test_confirmed_delete",
		Arguments: map[string]any{"confirm": true},
	})
	if err != nil {
		t.Fatalf("CallTool() error = %v", err)
	}
	if result.IsError {
		t.Fatalf("CallTool() IsError = true: %#v", result.Content)
	}
	if !called {
		t.Error("the destructive handler did not run for a call that carried the confirmation")
	}
}

// TestStringSet_TrimsAndSkipsEmpty verifies stringSet normalizes configured
// allow and deny lists.
func TestStringSet_TrimsAndSkipsEmpty(t *testing.T) {
	if got := stringSet(nil); got != nil {
		t.Fatalf("stringSet(nil) = %+v, want nil", got)
	}
	set := stringSet([]string{" gitlab_get_project ", "", "\t", "gitlab_list_projects"})
	if len(set) != 2 {
		t.Fatalf("stringSet size = %d, want 2", len(set))
	}
	if _, ok := set["gitlab_get_project"]; !ok {
		t.Fatal("trimmed tool name missing from set")
	}
}

// testIndividualCatalog supports test individual catalog assertions in tools tests.
func testIndividualCatalog(t *testing.T, specs ...toolutil.ActionSpec) *actioncatalog.Catalog {
	t.Helper()
	group, err := actioncatalog.GroupFromSpecs(actioncatalog.GroupOptions{
		ToolName:     "gitlab_test",
		Title:        "Test",
		Description:  "Test catalog group.",
		OwnerPackage: "tools",
		SurfaceKind:  actioncatalog.SurfaceKindMetaGroup,
	}, specs)
	if err != nil {
		t.Fatalf("GroupFromSpecs() error = %v", err)
	}
	catalog := actioncatalog.NewCatalog()
	if addGroupErr := catalog.AddGroup(group); addGroupErr != nil {
		t.Fatalf("AddGroup() error = %v", addGroupErr)
	}
	return catalog
}

// listToolsFromServer supports list tools from server assertions in tools tests.
func listToolsFromServer(t *testing.T, server *mcp.Server) []*mcp.Tool {
	t.Helper()
	session := connectServerForTools(t, server)
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}
	return result.Tools
}

// connectServerForTools supports connect server for tools assertions in tools tests.
func connectServerForTools(t *testing.T, server *mcp.Server) *mcp.ClientSession {
	t.Helper()
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	_, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// diffStringSlices supports diff string slices assertions in tools tests.
func diffStringSlices(want, got []string) ([]string, []string) {
	wantSet := make(map[string]struct{}, len(want))
	for _, name := range want {
		wantSet[name] = struct{}{}
	}
	gotSet := make(map[string]struct{}, len(got))
	for _, name := range got {
		gotSet[name] = struct{}{}
	}
	missing := make([]string, 0)
	for name := range wantSet {
		if _, ok := gotSet[name]; !ok {
			missing = append(missing, name)
		}
	}
	extra := make([]string, 0)
	for name := range gotSet {
		if _, ok := wantSet[name]; !ok {
			extra = append(extra, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	return missing, extra
}

// TestIndividualToolAnnotations_AgreeWithCatalogClassification is the audit
// that makes a surface-dependent safety classification impossible.
//
// It walks every action in the full Ultimate catalog, projects each one to the
// individual tool a client is actually served, and asserts that no tool claims
// to be safer than the catalog says the action is: readOnlyHint may not be true
// for an action the catalog calls mutating, and idempotentHint may not be true
// for one the catalog calls non-repeatable. It also asserts that the read-only
// decision registration makes for that action is the same bit the client is
// shown, since --read-only and safe mode consult one and gateways trust the
// other.
//
// An invariant over the whole catalog rather than a named-tool assertion: a
// per-tool test can be silenced by adding a name to an allow-list, and the
// defect it exists to catch (system_hook_test, read-only on the individual
// surface and mutating on the other two) was introduced one spec at a time.
func TestIndividualToolAnnotations_AgreeWithCatalogClassification(t *testing.T) {
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	opts := IndividualCatalogRegisterOptions{IncludeStandaloneUtilities: true}

	found := map[string][]annotationViolation{}
	for _, group := range catalog.Groups() {
		for _, action := range group.ActionsInOrder() {
			if strings.TrimSpace(action.IndividualTool.Name) == "" {
				continue
			}
			tool := mustIndividualToolFromCatalogAction(action, group.Icons, opts)
			if tool.Annotations != nil {
				recordAnnotationViolations(found, tool, action)
			}
		}
	}

	checks := []struct {
		name   string
		detail string
	}{
		{
			name:   checkReadOnlyClaim,
			detail: "an operator's --read-only keeps these on the individual surface and removes them everywhere else",
		},
		{
			name:   checkIdempotentClaim,
			detail: "idempotentHint invites a model to retry a call whose side effect repeats",
		},
		{
			name:   checkReadOnlyBit,
			detail: "safe mode reads one and the gateway trusts the other",
		},
		{
			name:   checkDestructiveHint,
			detail: "the handler asks for confirm exactly when Route.Destructive is true, and a client deciding from destructiveHint whether to ask its user has to be told the same",
		},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			for _, v := range found[check.name] {
				t.Errorf("tool %s (action %s) served %s that disagrees with the catalog's %t: %s", v.tool, v.action, v.hint, v.catalog, check.detail)
			}
		})
	}
}

// The invariants [TestIndividualToolAnnotations_AgreeWithCatalogClassification]
// holds, each the name of its subtest and the key its violations are filed
// under.
const (
	checkReadOnlyClaim   = "no tool claims readOnlyHint for a mutating action"
	checkIdempotentClaim = "no tool claims idempotentHint for a non-repeatable action"
	checkReadOnlyBit     = "the read-only bit registration uses is the bit the client is served"
	checkDestructiveHint = "destructiveHint is the confirmation the handler demands"
)

// annotationViolation is one annotation an individual tool is served that
// disagrees with the catalog classification of its action.
type annotationViolation struct {
	tool    string
	action  string
	hint    string
	catalog bool
}

// recordAnnotationViolations files each annotation tool is served that
// disagrees with the catalog classification of action under the invariant it
// breaks.
func recordAnnotationViolations(found map[string][]annotationViolation, tool *mcp.Tool, action actioncatalog.Action) {
	record := func(check, hint string, catalog bool) {
		found[check] = append(found[check], annotationViolation{tool.Name, string(action.ID), hint, catalog})
	}
	if tool.Annotations.ReadOnlyHint && !action.ReadOnly {
		record(checkReadOnlyClaim, "readOnlyHint", action.ReadOnly)
	}
	if tool.Annotations.IdempotentHint && !action.Idempotent {
		record(checkIdempotentClaim, "idempotentHint", action.Idempotent)
	}
	if individualCatalogActionReadOnly(action) != tool.Annotations.ReadOnlyHint {
		record(checkReadOnlyBit, "readOnlyHint", action.ReadOnly)
	}
	served := tool.Annotations.DestructiveHint != nil && *tool.Annotations.DestructiveHint
	if served != action.Route.Destructive {
		record(checkDestructiveHint, "destructiveHint", action.Route.Destructive)
	}
}

// TestRegisterIndividualCatalogTools_ReadOnlyRemovesSystemHookTest pins the one
// action GT-03 was found on, behaviourally, against the real catalog.
//
// gitlab_test_system_hook makes GitLab deliver a test event to the hook's
// configured URL, which is an outbound side effect rather than a read, so
// --read-only must remove it on the individual surface exactly as it already
// does on the dynamic and meta ones. The default-mode subtest is the control:
// the tool is still there when the operator did not ask for it to go.
func TestRegisterIndividualCatalogTools_ReadOnlyRemovesSystemHookTest(t *testing.T) {
	const toolName = "gitlab_test_system_hook"
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	tests := []struct {
		name         string
		opts         IndividualCatalogRegisterOptions
		wantRegister bool
	}{
		{name: "default mode registers it", opts: IndividualCatalogRegisterOptions{SchemaCacheKey: IndividualSchemaCacheKey(edition.Ultimate, edition.BuildEnterprise)}, wantRegister: true},
		{name: "read-only mode removes it", opts: IndividualCatalogRegisterOptions{ReadOnlyOnly: true, SchemaCacheKey: IndividualSchemaCacheKey(edition.Ultimate, edition.BuildEnterprise)}, wantRegister: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{PageSize: 2000, SchemaCache: testSchemaCache})
			RegisterIndividualCatalogTools(server, catalog, tt.opts)
			registered := slices.Contains(toolNamesFromServer(t, server), toolName)
			if registered != tt.wantRegister {
				t.Errorf("%s registered = %t, want %t", toolName, registered, tt.wantRegister)
			}
		})
	}
}

// TestIndividualCatalogHandler_UpstreamResponseBody_IsNotReflected verifies
// that the individual-surface dispatcher contains a GitLab error before it
// becomes tool output and before it is logged.
//
// It is the same hole the standalone dispatcher had, and it needs its own test
// because it is a second copy of the same few lines: a route that wraps
// client-go's error with fmt.Errorf never reaches the wrapping helpers, so
// whatever a proxy answered, an nginx or WAF page naming hosts inside the
// deployment, reached the model and the "tool call failed" line verbatim.
func TestIndividualCatalogHandler_UpstreamResponseBody_IsNotReflected(t *testing.T) {
	const internalHost = "gitlab-internal-11.corp.invalid"
	target, parseErr := url.Parse("https://gitlab.example.com/api/v4/projects/42")
	if parseErr != nil {
		t.Fatalf("url.Parse() error = %v", parseErr)
	}
	// The prefix is verbatim what client-go writes into Message when the body
	// is not JSON, which a proxy error page never is.
	upstream := &gl.ErrorResponse{
		Response: &http.Response{
			StatusCode: http.StatusBadGateway,
			Request:    &http.Request{Method: http.MethodGet, URL: target},
		},
		Message: "failed to parse unknown error format: <html><body>nginx/1.25.3 upstream " + internalHost + ":8080</body></html>",
	}
	spec := toolutil.NewActionSpec("get", toolutil.RouteFunc(
		func(context.Context, struct{}) (struct{}, error) {
			return struct{}{}, fmt.Errorf("project %q not found on GitLab: %w", "group/project", upstream)
		},
	), toolutil.ActionSpecOptions{
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_get", Title: "Test Get", Description: "Test get."},
	})
	catalog := testIndividualCatalog(t, spec)
	actions := catalog.Actions()
	if len(actions) != 1 {
		t.Fatalf("catalog.Actions() length = %d, want 1", len(actions))
	}
	handler := individualCatalogHandler("gitlab_test_get", actions[0], markdownForResult, IndividualCatalogRegisterOptions{})

	_, _, err := handler(context.Background(), nil, map[string]any{})
	if err == nil {
		t.Fatal("handler() error = nil, want the route's failure")
	}
	if strings.Contains(err.Error(), internalHost) {
		t.Errorf("handler() error = %q, want no upstream response body", err.Error())
	}
	if !strings.Contains(err.Error(), "not found on GitLab") {
		t.Errorf("handler() error = %q, want the handler's own context kept", err.Error())
	}
	if !errors.Is(err, upstream) {
		t.Error("errors.Is(handler() error, upstream) = false, want the cause still reachable")
	}
}

// pointerHintedOutput is a test-only output type whose formatter is
// registered by value while its route returns a pointer to it, the shape of a
// handler that returns *ListOutput and used to have a formatter the coverage
// test could see and the runtime never called.
type pointerHintedOutput struct {
	toolutil.HintableOutput
	Name string `json:"name"`
}

func init() {
	toolutil.RegisterMarkdown(func(o pointerHintedOutput) string {
		var b strings.Builder
		c := toolutil.NewCard(&b, "Thing "+o.Name)
		c.Field("Name", o.Name)
		c.End("Use action 'thing.get' to read it again")
		return b.String()
	})
}

// TestIndividualCatalogHandler_PointerOutput_IsFormattedAnnotatedAndHinted
// verifies the individual dispatcher's tail on the case the registry used to
// miss: a route returning a pointer to a type whose formatter is registered
// by value is rendered through that formatter, the text block carries the
// content kind the spec declares, and the hints the card ends with reach the
// structured output's next_steps, which WithHints with an `any` output used
// to drop.
func TestIndividualCatalogHandler_PointerOutput_IsFormattedAnnotatedAndHinted(t *testing.T) {
	spec := toolutil.NewActionSpec("get", toolutil.RouteFunc(
		func(context.Context, struct{}) (*pointerHintedOutput, error) {
			return &pointerHintedOutput{Name: "p"}, nil
		},
	), toolutil.ActionSpecOptions{
		OwnerPackage:   "tools",
		ContentKind:    toolutil.ActionSpecContentDetail,
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_pointer_get", Title: "Test Pointer Get", Description: "Test pointer get."},
	})
	catalog := testIndividualCatalog(t, spec)
	handler := individualCatalogHandler("gitlab_test_pointer_get", catalog.Actions()[0], markdownForResult, IndividualCatalogRegisterOptions{})

	result, structured, err := handler(context.Background(), nil, map[string]any{})
	if err != nil || result == nil || result.IsError {
		t.Fatalf("handler() = result:%+v err:%v, want a formatted success", result, err)
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok || text.Annotations != toolutil.ContentDetail {
		t.Errorf("first block = %+v, want the card annotated with the detail preset the spec declares", result.Content[0])
	}
	if want := "## Thing p\n\n- **Name**: p\n\n---\n\U0001F4A1 **Next steps:**\n- Use action 'thing.get' to read it again\n"; text != nil && text.Text != want {
		t.Errorf("text:\n got %q\nwant %q", text.Text, want)
	}
	out, ok := structured.(*pointerHintedOutput)
	if !ok || len(out.NextSteps) != 1 || out.NextSteps[0] != "Use action 'thing.get' to read it again" {
		t.Errorf("structured = %+v, want the pointer with its next_steps set", structured)
	}
}

// embeddedIssueURI is what issue.get must embed for project 42, issue 7 on
// every surface.
const embeddedIssueURI = "gitlab://project/42/issue/7"

// embeddedResourceBackend answers the one GitLab request issue.get makes.
func embeddedResourceBackend() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects/42/issues/7":
			respondJSON(w, http.StatusOK, `{"id":1,"iid":7,"project_id":42,"title":"Embed me","state":"opened","web_url":"https://gitlab.example.com/g/p/-/issues/7"}`)
		case "/api/v4/version":
			respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
		default:
			http.NotFound(w, r)
		}
	})
}

// embeddedResourcesOf returns the resource blocks a tool result carries.
func embeddedResourcesOf(result *mcp.CallToolResult) []*mcp.EmbeddedResource {
	var found []*mcp.EmbeddedResource
	for _, content := range result.Content {
		if embedded, ok := content.(*mcp.EmbeddedResource); ok {
			found = append(found, embedded)
		}
	}
	return found
}

// assertEmbeddedIssue checks the block issue.get embeds: one resource, the
// canonical URI, JSON, and a payload that is the issue itself.
func assertEmbeddedIssue(t *testing.T, surface string, result *mcp.CallToolResult) {
	t.Helper()
	if result.IsError {
		t.Fatalf("%s: issue.get returned an error result: %+v", surface, result.Content)
	}
	embedded := embeddedResourcesOf(result)
	if len(embedded) != 1 {
		t.Fatalf("%s: embedded resources = %d, want 1", surface, len(embedded))
	}
	res := embedded[0].Resource
	if res.URI != embeddedIssueURI || res.MIMEType != "application/json" {
		t.Errorf("%s: embedded resource = %q %q, want %q application/json", surface, res.URI, res.MIMEType, embeddedIssueURI)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(res.Text), &payload); err != nil || payload["iid"] != float64(7) {
		t.Errorf("%s: embedded payload = %q (err %v), want the issue with iid 7", surface, res.Text, err)
	}
}

// newDynamicMCPSession builds a fresh find/execute session over the same
// canonical catalog cmd/server hands the dynamic surface, with the given
// GitLab backend, at the Free tier.
func newDynamicMCPSession(t *testing.T, handler http.Handler) *mcp.ClientSession {
	t.Helper()
	return newTierDynamicMCPSession(t, handler, edition.Free)
}

// newTierDynamicMCPSession is newDynamicMCPSession over the catalog the given
// tier serves, for an action a Free instance does not have.
func newTierDynamicMCPSession(t *testing.T, handler http.Handler, tier edition.Tier) *mcp.ClientSession {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client, err := gitlabclient.NewClient(&config.Config{GitLabURL: srv.URL, GitLabToken: "test-token", DisableRetries: true})
	if err != nil {
		t.Fatalf("create test gitlab client: %v", err)
	}
	catalog, err := BuildActionCatalog(client, ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	dynamic.RegisterCatalogFindExecuteTools(server, catalog)
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, connectErr := server.Connect(ctx, st, nil); connectErr != nil {
		t.Fatalf("server connect: %v", connectErr)
	}
	session, connectErr := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil).Connect(ctx, ct, nil)
	if connectErr != nil {
		t.Fatalf("client connect: %v", connectErr)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// TestEmbeddedResource_GetEmbedsOnEverySurface verifies the feature the
// setting promises: a get action whose spec declares a canonical resource
// embeds it on the individual, meta and dynamic surfaces alike, with the URI
// expanded from the call's parameters and the output as payload. The
// individual surface is this file's module; the other two go through the
// same dispatcher-side embedding and are driven here so one test holds the
// three surfaces to one answer.
func TestEmbeddedResource_GetEmbedsOnEverySurface(t *testing.T) {
	backend := embeddedResourceBackend()
	params := map[string]any{"project_id": "42", "issue_iid": 7}

	t.Run("individual", func(t *testing.T) {
		session := newMCPSession(t, backend, false)
		result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "gitlab_issue_get", Arguments: params})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		assertEmbeddedIssue(t, "individual", result)
	})
	t.Run("meta", func(t *testing.T) {
		session := newMetaMCPSession(t, backend, false)
		result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "gitlab_issue", Arguments: map[string]any{"action": "get", "params": params}})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		assertEmbeddedIssue(t, "meta", result)
	})
	t.Run("dynamic", func(t *testing.T) {
		session := newDynamicMCPSession(t, backend)
		result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "gitlab_execute_action", Arguments: map[string]any{"action": "issue.get", "params": params}})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		assertEmbeddedIssue(t, "dynamic", result)
	})
}

// TestProtectedEnvironmentApprovalRule_NamingNoGrantee_IsRefusedOnEverySurface
// asks each surface to protect a project environment and a group's tier with
// an approval rule that names a count and no grantee, and requires every one
// to refuse it with nothing sent to GitLab.
//
// GitLab refuses such a rule, and the three surfaces reach that refusal by
// different paths: the individual tool's item schema, the handler behind the
// meta tool, and the handler behind execute after the dynamic surface's
// compatibility normalization. Two decoding steps on the way used to give the
// rule the Maintainer role, toolutil's for meta and dynamic and actioncompat's
// for dynamic alone, so the call reached GitLab granting approval to a role
// the caller never named.
func TestProtectedEnvironmentApprovalRule_NamingNoGrantee_IsRefusedOnEverySurface(t *testing.T) {
	var posts atomic.Int32
	backend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		respondJSON(w, http.StatusCreated, `{"name":"staging","deploy_access_levels":[{"access_level":40}]}`)
	})
	rule := []any{map[string]any{"required_approvals": 1}}
	maintainers := []any{map[string]any{"access_level": 40}}
	project := map[string]any{"project_id": "42", "name": "staging", "deploy_access_levels": maintainers, "approval_rules": rule}
	group := map[string]any{"group_id": "7", "name": "staging", "deploy_access_levels": maintainers, "approval_rules": rule}
	individual := newMCPSession(t, backend, true)
	meta := newMetaMCPSession(t, backend, true)
	execute := newTierDynamicMCPSession(t, backend, edition.Ultimate)

	tests := []struct {
		name      string
		session   *mcp.ClientSession
		params    *mcp.CallToolParams
		schemaful bool
	}{
		{
			name: "individual project", session: individual, schemaful: true,
			params: &mcp.CallToolParams{Name: "gitlab_protected_environment_protect", Arguments: project},
		},
		{
			name: "individual group", session: individual, schemaful: true,
			params: &mcp.CallToolParams{Name: "gitlab_group_protected_environment_protect", Arguments: group},
		},
		{
			name: "meta project", session: meta,
			params: &mcp.CallToolParams{Name: "gitlab_environment", Arguments: map[string]any{"action": "protected_protect", "params": project}},
		},
		{
			name: "meta group", session: meta,
			params: &mcp.CallToolParams{Name: "gitlab_group", Arguments: map[string]any{"action": "protected_env_protect", "params": group}},
		},
		{
			name: "dynamic project", session: execute,
			params: &mcp.CallToolParams{Name: "gitlab_execute_action", Arguments: map[string]any{"action": "environment.protected_protect", "params": project}},
		},
		{
			name: "dynamic group", session: execute,
			params: &mcp.CallToolParams{Name: "gitlab_execute_action", Arguments: map[string]any{"action": "group.protected_env_protect", "params": group}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := posts.Load()
			result, callErr := tt.session.CallTool(context.Background(), tt.params)
			if sent := posts.Load() - before; sent != 0 {
				t.Errorf("%d POST(s) reached GitLab, want none", sent)
			}
			assertApprovalRuleRefused(t, tt.params.Name, result, callErr, tt.schemaful)
		})
	}
}

// assertApprovalRuleRefused holds one surface's answer to an approval rule
// naming no grantee: the schema's refusal on the individual surface, as an
// error or an error result, and elsewhere a tool error whose words name the
// rule, which no hint a GitLab refusal is wrapped with carries.
func assertApprovalRuleRefused(t *testing.T, tool string, result *mcp.CallToolResult, callErr error, schemaful bool) {
	t.Helper()
	const noGrantee = "approval_rules[0] names none of access_level, user_id or group_id"
	if schemaful {
		if callErr == nil && (result == nil || !result.IsError) {
			t.Fatalf("CallTool(%s) = %+v, want the schema's refusal", tool, result)
		}
		return
	}
	if callErr != nil {
		t.Fatalf("CallTool(%s) error = %v, want a tool error naming the rule", tool, callErr)
	}
	if !result.IsError || !strings.Contains(extractTextContent(result), noGrantee) {
		t.Fatalf("CallTool(%s) = isError %t, %q, want a tool error containing %q", tool, result.IsError, extractTextContent(result), noGrantee)
	}
}

// TestEmbeddedResource_EncodedProjectPath_EmbedsTheURIThatReadsIt calls
// issue.get with the project given URL-encoded, the form most project_id
// descriptions offer, and requires each surface to embed the URI a resource
// read resolves to the same project.
//
// The handler decodes "group%2Fproject" before it calls GitLab, but the meta
// and individual dispatchers used to expand the embedded URI from the raw
// arguments, which escaped the percent again: gitlab://project/group%252Fproject
// reads back as the project literally named group%2Fproject, which does not
// exist. The dynamic surface normalises its arguments before dispatch and was
// right already; it is driven here so the three are held to one answer.
func TestEmbeddedResource_EncodedProjectPath_EmbedsTheURIThatReadsIt(t *testing.T) {
	backend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects/group/project/issues/7":
			respondJSON(w, http.StatusOK, `{"id":1,"iid":7,"project_id":42,"title":"Embed me","state":"opened","web_url":"https://gitlab.example.com/group/project/-/issues/7"}`)
		case "/api/v4/version":
			respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
		default:
			http.NotFound(w, r)
		}
	})
	params := map[string]any{"project_id": "group%2Fproject", "issue_iid": 7}
	const want = "gitlab://project/group%2Fproject/issue/7"

	surfaces := []struct {
		name string
		call func(t *testing.T) (*mcp.CallToolResult, error)
	}{
		{"individual", func(t *testing.T) (*mcp.CallToolResult, error) {
			t.Helper()
			return newMCPSession(t, backend, false).CallTool(t.Context(), &mcp.CallToolParams{Name: "gitlab_issue_get", Arguments: params})
		}},
		{"meta", func(t *testing.T) (*mcp.CallToolResult, error) {
			t.Helper()
			return newMetaMCPSession(t, backend, false).CallTool(t.Context(), &mcp.CallToolParams{Name: "gitlab_issue", Arguments: map[string]any{"action": "get", "params": params}})
		}},
		{"dynamic", func(t *testing.T) (*mcp.CallToolResult, error) {
			t.Helper()
			return newDynamicMCPSession(t, backend).CallTool(t.Context(), &mcp.CallToolParams{Name: "gitlab_execute_action", Arguments: map[string]any{"action": "issue.get", "params": params}})
		}},
	}
	for _, surface := range surfaces {
		t.Run(surface.name, func(t *testing.T) {
			result, err := surface.call(t)
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			if result.IsError {
				t.Fatalf("issue.get returned an error result: %+v", result.Content)
			}
			embedded := embeddedResourcesOf(result)
			if len(embedded) != 1 || embedded[0].Resource.URI != want {
				var got []string
				for _, e := range embedded {
					got = append(got, e.Resource.URI)
				}
				t.Errorf("embedded resources = %q, want exactly %q", got, want)
			}
		})
	}
}

// TestEmbeddedResource_SettingOffEmbedsNothing verifies the kill switch:
// with embedding disabled the same call carries no resource block, on every
// surface. It flips a process-wide switch, so it does not run in parallel.
func TestEmbeddedResource_SettingOffEmbedsNothing(t *testing.T) {
	toolutil.EnableEmbeddedResources(false)
	t.Cleanup(func() { toolutil.EnableEmbeddedResources(true) })
	backend := embeddedResourceBackend()
	params := map[string]any{"project_id": "42", "issue_iid": 7}

	calls := []struct {
		surface string
		call    func(t *testing.T) *mcp.CallToolResult
	}{
		{"individual", func(t *testing.T) *mcp.CallToolResult {
			t.Helper()
			result, err := newMCPSession(t, backend, false).CallTool(context.Background(), &mcp.CallToolParams{Name: "gitlab_issue_get", Arguments: params})
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			return result
		}},
		{"meta", func(t *testing.T) *mcp.CallToolResult {
			t.Helper()
			result, err := newMetaMCPSession(t, backend, false).CallTool(context.Background(), &mcp.CallToolParams{Name: "gitlab_issue", Arguments: map[string]any{"action": "get", "params": params}})
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			return result
		}},
		{"dynamic", func(t *testing.T) *mcp.CallToolResult {
			t.Helper()
			result, err := newDynamicMCPSession(t, backend).CallTool(context.Background(), &mcp.CallToolParams{Name: "gitlab_execute_action", Arguments: map[string]any{"action": "issue.get", "params": params}})
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			return result
		}},
	}
	for _, tc := range calls {
		t.Run(tc.surface, func(t *testing.T) {
			result := tc.call(t)
			if result.IsError {
				t.Fatalf("issue.get returned an error result: %+v", result.Content)
			}
			if embedded := embeddedResourcesOf(result); len(embedded) != 0 {
				t.Errorf("embedded resources = %d with the setting off, want none", len(embedded))
			}
		})
	}
}

// TestEmbeddedResource_EveryGetThatHasAResourceDeclaresIt pins the catalog
// side: each action whose entity has a gitlab:// resource template declares
// that template, so a new get action with a resource cannot ship silent, and
// no declared template names a parameter the action lacks (the spec
// validator refuses that, but this reads the served catalog).
func TestEmbeddedResource_EveryGetThatHasAResourceDeclaresIt(t *testing.T) {
	want := map[string]string{
		"project.get":                    "gitlab://project/{project_id}",
		"project.board_get":              "gitlab://project/{project_id}/board/{board_id}",
		"project.label_get":              "gitlab://project/{project_id}/label/{label_id}",
		"project.milestone_get":          "gitlab://project/{project_id}/milestone/{milestone_iid}",
		"group.get":                      "gitlab://group/{group_id}",
		"group.group_label_get":          "gitlab://group/{group_id}/label/{label_id}",
		"group.group_milestone_get":      "gitlab://group/{group_id}/milestone/{milestone_iid}",
		"issue.get":                      "gitlab://project/{project_id}/issue/{issue_iid}",
		"merge_request.get":              "gitlab://project/{project_id}/mr/{merge_request_iid}",
		"pipeline.get":                   "gitlab://project/{project_id}/pipeline/{pipeline_id}",
		"job.get":                        "gitlab://project/{project_id}/job/{job_id}",
		"branch.get":                     "gitlab://project/{project_id}/branch/{branch_name}",
		"tag.get":                        "gitlab://project/{project_id}/tag/{tag_name}",
		"release.get":                    "gitlab://project/{project_id}/release/{tag_name}",
		"repository.commit_get":          "gitlab://project/{project_id}/commit/{sha}",
		"environment.get":                "gitlab://project/{project_id}/environment/{environment_id}",
		"environment.deployment_get":     "gitlab://project/{project_id}/deployment/{deployment_id}",
		"feature_flags.feature_flag_get": "gitlab://project/{project_id}/feature_flag/{name}",
		"access.deploy_key_get":          "gitlab://project/{project_id}/deploy_key/{deploy_key_id}",
		"wiki.get":                       "gitlab://project/{project_id}/wiki/{slug}",
		"snippet.get":                    "gitlab://snippet/{snippet_id}",
		"snippet.project_get":            "gitlab://project/{project_id}/snippet/{snippet_id}",
	}
	catalog, err := BuildActionCatalog(nil, ActionCatalogOptions{Tier: edition.Ultimate})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	declared := map[string]string{}
	for _, group := range catalog.Groups() {
		for _, action := range group.ActionsInOrder() {
			if action.EmbeddedResource != "" {
				declared[string(action.ID)] = action.EmbeddedResource
			}
		}
	}
	for id, template := range want {
		t.Run(id, func(t *testing.T) {
			if got := declared[id]; got != template {
				t.Errorf("%s embedded resource = %q, want %q", id, got, template)
			}
		})
	}
	for _, id := range sortedKeys(declared) {
		if _, known := want[id]; !known {
			t.Errorf("%s declares %q but is not in this table; add it so the documented list stays complete", id, declared[id])
		}
	}
	if len(declared) != len(want) {
		t.Errorf("%d actions declare a canonical resource, want %d: %s", len(declared), len(want), strings.Join(sortedKeys(declared), ", "))
	}
}

// sortedKeys returns a map's keys in order, for stable failure messages.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// fineGrainedSession binds a client carrying phase A over a table that denies
// test.delete, serves test.lookup over GraphQL and serves test.read with two
// parts empty, one of them only for a call that includes tracked_ref, which is
// what a fine-grained session's requests carry.
func fineGrainedSession() context.Context {
	client := gitlabclient.NewUnboundClient("https://gitlab.example.com")
	client.SetAuthority(finegrained.Unevaluated(&finegrained.Table{
		Version: "19.4.1-ee",
		Actions: []finegrained.Requirement{
			{ID: "test.delete", Denied: &finegrained.Denial{Cause: finegrained.CauseMutationUndeclared, Element: "thingDelete", Effect: finegrained.EffectRefused}},
			{ID: "test.lookup", GraphQL: true},
			{ID: "test.read", GraphQL: true, Degraded: []uint32{0, 1}},
		},
		Elements: []finegrained.Element{
			{Path: "thing.links", Type: "ThingLink", Undeclared: true, Effect: finegrained.EffectNull},
			{Path: "thing.trackedRef", Type: "TrackedRef", Undeclared: true, Include: "tracked_ref", Effect: finegrained.EffectNull},
		},
	}, finegrained.FallbackNone, ""))
	return gitlabclient.WithClient(context.Background(), client)
}

// TestIndividualCatalogHandler_FineGrained_WithholdsBeforeSafeModeAndConfirmation
// verifies the individual dispatcher refuses an action a fine-grained session
// may not run before safe mode would preview it and before its confirmation
// would be asked for, so the session is told it is withheld rather than shown
// a preview of something its token cannot do, and the route never runs.
func TestIndividualCatalogHandler_FineGrained_WithholdsBeforeSafeModeAndConfirmation(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "false")
	var ran atomic.Bool
	spec := toolutil.NewActionSpec("delete", toolutil.RouteFunc(func(context.Context, struct{}) (string, error) {
		ran.Store(true)
		return "deleted", nil
	}), toolutil.ActionSpecOptions{
		Destructive:    true,
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_delete", Title: "Test Delete", Description: "Test delete."},
	})
	action := testIndividualCatalog(t, spec).Actions()[0]
	for _, safeMode := range []bool{true, false} {
		t.Run(fmt.Sprintf("safe mode %v", safeMode), func(t *testing.T) {
			handler := individualCatalogHandler("gitlab_test_delete", action, markdownForResult, IndividualCatalogRegisterOptions{SafeMode: safeMode})
			result, structured, err := handler(fineGrainedSession(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "gitlab_test_delete"}}, map[string]any{})
			if err != nil || structured != nil || result == nil || !result.IsError {
				t.Fatalf("handler() = (%+v, %+v, %v), want the withheld answer", result, structured, err)
			}
			text := result.Content[0].(*mcp.TextContent).Text
			if !strings.HasPrefix(text, `action "test.delete" exists but is not available to a fine-grained personal access token`) {
				t.Errorf("handler() text = %q", text)
			}
		})
	}
	if ran.Load() {
		t.Error("the withheld route ran")
	}
}

// alternativesInput is the input of the test actions whose schema states a
// choice of alternatives: label_id or name, and cn or filter.
type alternativesInput struct {
	LabelID string `json:"label_id,omitempty"`
	Name    string `json:"name,omitempty"`
	CN      string `json:"cn,omitempty"`
	Filter  string `json:"filter,omitempty"`
}

// TestIndividualCatalogHandler_DestructiveCallCompletingNoAlternative_IsRefusedBeforeConfirmation
// verifies that an individual tool whose action is destructive refuses a call
// completing none of the action's alternative groups before it asks for the
// call to be confirmed, naming the choice in the words the dynamic execute
// refuses it with, and still asks for the confirmation of a call that
// completes a group.
//
// The served schema carries no root anyOf or oneOf, which the Anthropic
// Messages API refuses, so the SDK no longer refuses such a call before the
// handler runs, and the confirmation came first: a user was asked to approve
// a call its handler then refused, or a client that cannot prompt was told to
// send it again with confirm=true. A call completing two groups of a oneOf is
// left to the handler, as the dynamic execute leaves it, since the branches
// count a name by its value and this check by its presence. An action that is
// not destructive asks for no confirmation, so its handler refuses first, in
// its own words; safe mode previews before either.
func TestIndividualCatalogHandler_DestructiveCallCompletingNoAlternative_IsRefusedBeforeConfirmation(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "false")
	var ran atomic.Bool
	handlerFor := func(t *testing.T, destructive bool, override toolutil.InputSchemaOverride, opts IndividualCatalogRegisterOptions) mcp.ToolHandlerFor[map[string]any, any] {
		t.Helper()
		spec := toolutil.NewActionSpec("delete", toolutil.RouteFunc(func(context.Context, alternativesInput) (string, error) {
			ran.Store(true)
			return "deleted", nil
		}), toolutil.ActionSpecOptions{
			Destructive:          destructive,
			OwnerPackage:         "tools",
			InputSchemaOverrides: []toolutil.InputSchemaOverride{override},
			IndividualTool:       toolutil.IndividualToolSpec{Name: "gitlab_test_delete", Title: "Test Delete", Description: "Test delete."},
		})
		return individualCatalogHandler("gitlab_test_delete", testIndividualCatalog(t, spec).Actions()[0], markdownForResult, opts)
	}
	const confirmation = "Confirm gitlab_test_delete? This action may be irreversible."
	tests := []struct {
		name        string
		destructive bool
		override    toolutil.InputSchemaOverride
		opts        IndividualCatalogRegisterOptions
		input       map[string]any
		want        string
		wantRan     bool
	}{
		{name: "none of an anyOf", destructive: true, override: toolutil.SchemaAnyOfRequired("label_id", "name"), input: map[string]any{}, want: "gitlab_test_delete: invalid params. Missing one of label_id or name."},
		{name: "none of a oneOf", destructive: true, override: toolutil.SchemaOneOfRequired("cn", "filter"), input: map[string]any{}, want: "gitlab_test_delete: invalid params. Missing exactly one of cn or filter."},
		{name: "one of an anyOf is confirmed", destructive: true, override: toolutil.SchemaAnyOfRequired("label_id", "name"), input: map[string]any{"name": "bug"}, want: confirmation},
		{name: "two of a oneOf are confirmed", destructive: true, override: toolutil.SchemaOneOfRequired("cn", "filter"), input: map[string]any{"cn": "admins", "filter": "(uid=a)"}, want: confirmation},
		{name: "none of an anyOf under safe mode is previewed", destructive: true, override: toolutil.SchemaAnyOfRequired("label_id", "name"), opts: IndividualCatalogRegisterOptions{SafeMode: true}, input: map[string]any{}, want: "Safe mode"},
		{name: "none of an anyOf on an action that is not destructive reaches its handler", override: toolutil.SchemaAnyOfRequired("label_id", "name"), input: map[string]any{}, want: "deleted", wantRan: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ran.Store(false)
			handler := handlerFor(t, tc.destructive, tc.override, tc.opts)
			result, _, err := handler(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "gitlab_test_delete", Arguments: json.RawMessage(`{}`)}}, tc.input)
			if err != nil || result == nil || len(result.Content) == 0 {
				t.Fatalf("handler() = (%+v, %v), want a result", result, err)
			}
			if text := result.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, tc.want) {
				t.Errorf("handler() text = %q, want it to carry %q", text, tc.want)
			}
			if result.IsError == tc.wantRan {
				t.Errorf("handler() IsError = %t, want %t", result.IsError, !tc.wantRan)
			}
			if got := ran.Load(); got != tc.wantRan {
				t.Errorf("the route ran = %t, want %t", got, tc.wantRan)
			}
		})
	}
}

// enumLevelInput is the input of a destructive test action whose level the
// catalog states an integer set for, an enum no served schema carries.
type enumLevelInput struct {
	Level int `json:"level" jsonschema:"Level,required"`
}

// TestDestructiveCall_UnservableEnumOutsideTheSet_IsRefusedBeforeConfirmation
// verifies the individual tool and the dynamic execute refuse a destructive
// call whose value lies outside an integer set before they ask a person to
// confirm it, in the enum guard's words, and still ask for the confirmation
// of a call whose value is in the set. The guard sits in the route's handler,
// which runs only after the confirmation, so without the check before it a
// person was asked to approve a call the handler then refused.
func TestDestructiveCall_UnservableEnumOutsideTheSet_IsRefusedBeforeConfirmation(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "false")
	var ran atomic.Bool
	spec := toolutil.NewActionSpec("delete", toolutil.RouteFunc(func(context.Context, enumLevelInput) (string, error) {
		ran.Store(true)
		return "deleted", nil
	}), toolutil.ActionSpecOptions{
		Destructive:          true,
		OwnerPackage:         "tools",
		InputSchemaOverrides: []toolutil.InputSchemaOverride{toolutil.SchemaPropertyOverride("level", map[string]any{"enum": []any{10, 20}})},
		IndividualTool:       toolutil.IndividualToolSpec{Name: "gitlab_test_delete", Title: "Test Delete", Description: "Test delete."},
	})
	catalog := testIndividualCatalog(t, spec)
	individual := individualCatalogHandler("gitlab_test_delete", catalog.Actions()[0], markdownForResult, IndividualCatalogRegisterOptions{})
	registry := dynamic.NewRegistryFromCatalog(catalog)
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "gitlab_test_delete", Arguments: json.RawMessage(`{}`)}}
	const refusal = "level is 15, which is not one of the values it takes. Send one of 10, 20"
	for _, tc := range []struct {
		name    string
		level   int
		dynamic string
		indiv   string
	}{
		{"a level outside the set", 15, "gitlab_execute_action/test.delete: invalid params for this action: " + refusal, "gitlab_test_delete: invalid params for this action: " + refusal},
		{"a level in the set", 20, "is destructive. Re-send with confirm=true", "Confirm gitlab_test_delete? This action may be irreversible."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ran.Store(false)
			result, _, err := individual(context.Background(), req, map[string]any{"level": tc.level})
			if err != nil || result == nil || len(result.Content) == 0 {
				t.Fatalf("individual = (%+v, %v), want a result", result, err)
			}
			if text := result.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, tc.indiv) {
				t.Errorf("individual text = %q, want it to carry %q", text, tc.indiv)
			}
			result, _, err = registry.Execute(context.Background(), nil, dynamic.ExecuteInput{Action: "test.delete", Params: map[string]any{"level": tc.level}})
			if err != nil || result == nil || len(result.Content) == 0 {
				t.Fatalf("dynamic = (%+v, %v), want a result", result, err)
			}
			if text := result.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, tc.dynamic) {
				t.Errorf("dynamic text = %q, want it to carry %q", text, tc.dynamic)
			}
			if ran.Load() {
				t.Error("the route ran, want neither call to reach it")
			}
		})
	}
}

// TestDestructiveCall_HardDeleteNobodyIsAskedAbout_RefusalNamesWhatItDestroys
// drives user.delete over the served catalog with a client that cannot
// elicit, on the three surfaces. The refusal is then all a person is shown
// before confirm=true answers every question the action has, so one that names
// the action alone would have them approve the deletion of an account without
// being told that hard_delete takes the user's contributions and the groups
// they alone own with it. A deletion without the flag destroys neither, and
// its refusal says neither. No call here reaches GitLab.
func TestDestructiveCall_HardDeleteNobodyIsAskedAbout_RefusalNamesWhatItDestroys(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "false")
	const (
		effect = "Delete user 42 together with everything they contributed? GitLab deletes their personal projects, issues, merge requests," +
			" comments and other contributions, and every group they alone own with the projects in it. No call brings any of it back."
		resend        = " Re-send with confirm=true only after the user explicitly approves this operation."
		cannotPrompt  = " The connected client cannot prompt for confirmation."
		dynamicOpens  = `gitlab_execute_action: action "user.delete" is destructive.`
		metaOpens     = "Confirm gitlab_user/delete? This action may be irreversible."
		individualAsk = "Confirm gitlab_delete_user? This action may be irreversible."
	)
	surfaces := []struct {
		name    string
		session func(*testing.T) *mcp.ClientSession
		tool    string
		args    func(params map[string]any) map[string]any
		opens   string
		closes  string
	}{
		{
			name: "dynamic", tool: "gitlab_execute_action", opens: dynamicOpens, closes: resend,
			session: func(t *testing.T) *mcp.ClientSession {
				t.Helper()
				return newDynamicMCPSession(t, testutil.ForbiddenHandler(t))
			},
			args: func(params map[string]any) map[string]any {
				return map[string]any{"action": "user.delete", "params": params}
			},
		},
		{
			name: "meta", tool: "gitlab_user", opens: metaOpens, closes: cannotPrompt + resend,
			session: func(t *testing.T) *mcp.ClientSession {
				t.Helper()
				return newMetaMCPSession(t, testutil.ForbiddenHandler(t), false)
			},
			args: func(params map[string]any) map[string]any {
				return map[string]any{"action": "delete", "params": params}
			},
		},
		{
			name: "individual", tool: "gitlab_delete_user", opens: individualAsk, closes: cannotPrompt + resend,
			session: func(t *testing.T) *mcp.ClientSession {
				t.Helper()
				return newMCPSession(t, testutil.ForbiddenHandler(t), false)
			},
			args: func(params map[string]any) map[string]any { return params },
		},
	}
	calls := []struct {
		name   string
		params map[string]any
		says   string
	}{
		{name: "hard_delete true", params: map[string]any{"user_id": 42, "hard_delete": true}, says: " " + effect},
		{name: "hard_delete false", params: map[string]any{"user_id": 42, "hard_delete": false}},
		{name: "hard_delete omitted", params: map[string]any{"user_id": 42}},
	}
	for _, surface := range surfaces {
		t.Run(surface.name, func(t *testing.T) {
			session := surface.session(t)
			for _, call := range calls {
				t.Run(call.name, func(t *testing.T) {
					result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: surface.tool, Arguments: surface.args(call.params)})
					if err != nil {
						t.Fatalf("CallTool() error = %v", err)
					}
					if !result.IsError {
						t.Fatal("the call was not refused")
					}
					if got, want := extractText(t, result), surface.opens+call.says+surface.closes; !strings.Contains(got, want) {
						t.Errorf("refusal =\n%q\nwant it to carry\n%q", got, want)
					}
				})
			}
		})
	}
}

// TestIndividualCatalogHandler_FineGrained_NotesAGraphQLNotFound verifies the
// individual dispatcher hands a fine-grained session a GraphQL action's
// not-found error with the note that the token may be what cannot see the
// object, and a classic session the error as the handler wrote it.
func TestIndividualCatalogHandler_FineGrained_NotesAGraphQLNotFound(t *testing.T) {
	spec := toolutil.NewActionSpec("lookup", toolutil.RouteFunc(func(context.Context, struct{}) (string, error) {
		return "", errors.New(`lookup: thing "7" not found`)
	}), toolutil.ActionSpecOptions{
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_lookup", Title: "Test Lookup", Description: "Test lookup."},
	})
	handler := individualCatalogHandler("gitlab_test_lookup", testIndividualCatalog(t, spec).Actions()[0], markdownForResult, IndividualCatalogRegisterOptions{})
	_, _, err := handler(fineGrainedSession(), nil, map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "not found may mean this token cannot see it") {
		t.Errorf("fine-grained error = %v, want the null note after it", err)
	}
	_, _, err = handler(context.Background(), nil, map[string]any{})
	if err == nil || err.Error() != `lookup: thing "7" not found` {
		t.Errorf("classic error = %v, want the handler's own", err)
	}
}

// TestIndividualCatalogHandler_FineGrained_NotesOnlyThePartsAskedFor verifies
// the individual dispatcher hands the note on what GitLab leaves empty the
// call's own arguments, as the other two dispatchers do: the part behind
// tracked_ref is named for a call that includes it and for no other.
func TestIndividualCatalogHandler_FineGrained_NotesOnlyThePartsAskedFor(t *testing.T) {
	spec := toolutil.NewActionSpec("read", toolutil.RouteFunc(func(context.Context, struct {
		Include []string `json:"include,omitempty"`
	},
	) (string, error) {
		return "read", nil
	}), toolutil.ActionSpecOptions{
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_read", Title: "Test Read", Description: "Test read."},
	})
	format := func(any) *mcp.CallToolResult {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "One thing."}}}
	}
	handler := individualCatalogHandler("gitlab_test_read", testIndividualCatalog(t, spec).Actions()[0], format, IndividualCatalogRegisterOptions{})
	for name, tc := range map[string]struct {
		input map[string]any
		named bool
	}{
		"nothing included": {input: map[string]any{}},
		"included":         {input: map[string]any{"include": []any{"tracked_ref"}}, named: true},
	} {
		t.Run(name, func(t *testing.T) {
			result, _, err := handler(fineGrainedSession(), nil, tc.input)
			if err != nil {
				t.Fatal(err)
			}
			text := result.Content[0].(*mcp.TextContent).Text
			if !strings.Contains(text, "thing { links }") {
				t.Errorf("text %q does not name the part every call asks for", text)
			}
			if got := strings.Contains(text, "trackedRef"); got != tc.named {
				t.Errorf("text names trackedRef: %t, want %t: %q", got, tc.named, text)
			}
		})
	}
}

// TestIndividualSettingsUpdate_ObjectSetting_ReachesGitLab verifies that a
// setting that takes an object is sent through the individual surface, whose
// schema closes every object to the members it names, so that one described
// without its members took nothing but an empty object and the call was refused
// before the handler ran.
func TestIndividualSettingsUpdate_ObjectSetting_ReachesGitLab(t *testing.T) {
	var sent atomic.Pointer[map[string]any]
	session := newMCPSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/api/v4/application/settings" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode the body: %v", err)
		}
		sent.Store(&body)
		testutil.RespondJSON(w, http.StatusOK, `{"id":1,"sign_in_restrictions":{"email_otp_enabled":true}}`)
	}))
	settings := map[string]any{"sign_in_restrictions": map[string]any{"email_otp_enabled": true, "session_expire_from_init": false}}

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "gitlab_update_settings", Arguments: map[string]any{"settings": settings}})
	if err != nil || result.IsError {
		t.Fatalf("CallTool() = %+v, %v, want the settings updated", result, err)
	}
	if body := sent.Load(); body == nil || !reflect.DeepEqual(*body, settings) {
		t.Errorf("GitLab was sent %v, want %v", body, settings)
	}
}

// TestIndividualCatalogTools_RequireWhatTheRouteSchemaRequires holds the three
// surfaces to one answer about which parameters an action needs. The meta and
// dynamic surfaces serve the catalog route's schema ([toolutil.MetaActionSchema]
// is what both read), and the individual tool is projected from the same
// route, so a parameter required on one of them and optional on another is a
// call one surface refuses and another sends. It is asked of every action the
// individual surface projects, at every tier on both instance classes, because
// a tier prunes properties from the route schema and the individual surface
// must not bring a pruned one back as required.
func TestIndividualCatalogTools_RequireWhatTheRouteSchemaRequires(t *testing.T) {
	for _, tier := range []edition.Tier{edition.Free, edition.Premium, edition.Ultimate} {
		for _, dotCom := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s gitlab.com=%v", tier, dotCom), func(t *testing.T) {
				var client *gitlabclient.Client
				if dotCom {
					client = newGitLabDotComClient(t)
				}
				catalog := mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise, IncludeMCP: true})
				var disagreements []string
				for _, action := range individualRegistrationOrder(catalog) {
					if strings.TrimSpace(action.IndividualTool.Name) == "" {
						continue
					}
					tool := mustIndividualToolFromCatalogAction(action, nil, IndividualCatalogRegisterOptions{})
					individual := requiredNames(tool.InputSchema)
					route := requiredNames(toolutil.MetaActionSchema(action.Route))
					if !slices.Equal(individual, route) {
						disagreements = append(disagreements, fmt.Sprintf("%s (%s): individual %v, route %v", action.ID, action.IndividualTool.Name, individual, route))
					}
				}
				if len(disagreements) > 0 {
					t.Errorf("%d actions require different parameters on the individual surface than on the route schema:\n%s", len(disagreements), strings.Join(disagreements, "\n"))
				}
			})
		}
	}
}

// requiredNames returns a schema's top-level required list sorted, whichever
// of the two slice types the schema carries it in.
func requiredNames(schema any) []string {
	object, _ := schema.(map[string]any)
	var names []string
	switch required := object["required"].(type) {
	case []string:
		names = append(names, required...)
	case []any:
		for _, raw := range required {
			if name, ok := raw.(string); ok {
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	return names
}

// TestIndividualAndMetaCalls_AFailureTheFormatterReports_IsLoggedAsOne drives
// the outputs whose Markdown formatter marks the result as an error, a read that
// found nothing, a protection rule that misses what was asked and a wait that
// timed out, and holds the log record to the result the client gets. Their
// handlers return no error, so a record written before formatting said each of
// them had worked.
func TestIndividualAndMetaCalls_AFailureTheFormatterReports_IsLoggedAsOne(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/protected_branches") {
			testutil.RespondJSON(w, http.StatusCreated, `{"id":1,"name":"main","push_access_levels":[{"id":2,"access_level":40}],"merge_access_levels":[{"id":3,"access_level":40}],"allow_force_push":false}`)
			return
		}
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	catalog := mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: edition.Free})
	catalogAction := func(id actioncatalog.ActionID) actioncatalog.Action {
		action, ok := catalog.Action(id)
		if !ok {
			t.Fatalf("%s is not in the catalog", id)
		}
		return action
	}
	waited := testIndividualCatalog(t, toolutil.NewActionSpec("wait", toolutil.RouteFunc(
		func(context.Context, struct{}) (pipelines.WaitOutput, error) {
			return pipelines.WaitOutput{TimedOut: true}, nil
		},
	), toolutil.ActionSpecOptions{
		OwnerPackage:   "tools",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_wait", Title: "Test Wait", Description: "Test wait."},
	})).Actions()[0]

	for _, tc := range []struct {
		name   string
		action actioncatalog.Action
		params map[string]any
	}{
		{"a branch that is not there", catalogAction("branch.get"), map[string]any{"project_id": "42", "branch_name": "gone"}},
		{"a rule that misses what was asked", catalogAction("branch.protect"), map[string]any{"project_id": "42", "branch_name": "main", "push_access_level": 30}},
		{"a wait that timed out", waited, map[string]any{}},
	} {
		for surface, call := range map[string]func() (*mcp.CallToolResult, any, error){
			"individual": func() (*mcp.CallToolResult, any, error) {
				return individualCatalogHandler("gitlab_test", tc.action, markdownForResult, IndividualCatalogRegisterOptions{})(t.Context(), nil, maps.Clone(tc.params))
			},
			"meta": func() (*mcp.CallToolResult, any, error) {
				return toolutil.MakeMetaHandler("gitlab_test", toolutil.ActionMap{"run": tc.action.Route}, markdownForResult)(t.Context(), nil, toolutil.MetaToolInput{Action: "run", Params: maps.Clone(tc.params)})
			},
		} {
			t.Run(tc.name+", "+surface, func(t *testing.T) {
				var buf bytes.Buffer
				original := slog.Default()
				slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
				t.Cleanup(func() { slog.SetDefault(original) })

				result, _, err := call()
				if err != nil || result == nil || !result.IsError {
					t.Fatalf("result = %+v, %v; want an error result", result, err)
				}
				if out := buf.String(); !strings.Contains(out, `"is_error":true`) {
					t.Errorf("the call is logged as %s, want is_error true", out)
				}
			})
		}
	}
}
