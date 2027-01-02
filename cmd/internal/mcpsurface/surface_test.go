// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// surface_test.go covers the shared MCP introspection helpers the generator
// commands build on: the per-surface listings and the memo behind them, the
// pinned dynamic two-tool contract, resource and prompt discovery over a real
// in-memory round-trip, and project-root resolution; and it benchmarks what a
// served listing costs the processor, per tool, on every surface.
package mcpsurface

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	dynamictools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamic"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// newStubClientForTest builds the offline GitLab client the surface helpers run
// against and registers its shutdown with the test.
func newStubClientForTest(t *testing.T) *gitlabclient.Client {
	t.Helper()
	client, cleanup := NewStubClient()
	t.Cleanup(cleanup)
	return client
}

// TestDynamicTools_ExposesFindAndExecute verifies the shared helper exposes only
// the find and execute tools in deterministic order.
//
// The test lists the dynamic surface against the offline stub client and checks
// the execute input schema for action, params, and confirm fields. This protects
// the low-token dynamic contract every generated artifact describes.
func TestDynamicTools_ExposesFindAndExecute(t *testing.T) {
	dynamicTools := DynamicTools(newStubClientForTest(t))
	if len(dynamicTools) != 2 {
		t.Fatalf("len(DynamicTools()) = %d, want 2", len(dynamicTools))
	}
	names := []string{dynamicTools[0].Name, dynamicTools[1].Name}
	if names[0] != DynamicFindToolName || names[1] != DynamicExecuteActionToolName {
		t.Fatalf("dynamic tools = %v, want find before execute", names)
	}

	executeSchema, ok := dynamicTools[1].InputSchema.(map[string]any)
	if !ok {
		t.Fatalf("execute InputSchema has type %T, want map[string]any", dynamicTools[1].InputSchema)
	}
	executeProperties, ok := executeSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("execute InputSchema properties has type %T, want map[string]any", executeSchema["properties"])
	}
	for _, property := range []string{"action", "params", "confirm"} {
		t.Run(property, func(t *testing.T) {
			if _, exists := executeProperties[property]; !exists {
				t.Fatalf("execute InputSchema missing %q property: %v", property, executeProperties)
			}
		})
	}
	required, ok := executeSchema["required"].([]any)
	if !ok {
		t.Fatalf("execute InputSchema required has type %T, want []any", executeSchema["required"])
	}
	if !slices.Contains(required, any("action")) || !slices.Contains(required, any("params")) {
		t.Fatalf("execute InputSchema required = %v, want action and params", required)
	}
}

// TestSortDynamicTools_PutsFindBeforeExecute verifies the ordering helper is
// independent of registration order and sorts unknown names last.
//
// The input arrives reversed with an extra tool appended, and the expected
// result keeps find, then execute, then anything else by name. This keeps the
// generated files stable when the SDK changes list ordering.
func TestSortDynamicTools_PutsFindBeforeExecute(t *testing.T) {
	dynamicTools := []*mcp.Tool{
		{Name: "zzz_unexpected"},
		{Name: DynamicExecuteActionToolName},
		{Name: "aaa_unexpected"},
		{Name: DynamicFindToolName},
	}
	SortDynamicTools(dynamicTools)

	want := []string{DynamicFindToolName, DynamicExecuteActionToolName, "aaa_unexpected", "zzz_unexpected"}
	for i, name := range want {
		t.Run(name, func(t *testing.T) {
			if dynamicTools[i].Name != name {
				t.Fatalf("position %d = %q, want %q", i, dynamicTools[i].Name, name)
			}
		})
	}
}

// TestSortDynamicTools_AlreadyOrdered_LeavesTheOrderAlone verifies the
// comparator answers "no" as well as "yes": every pair of the sorted surface is
// asked in the order it already holds, so both comparisons — the ranked one and
// the fallback by name — have to report that the later entry does not precede
// the earlier one.
//
// A comparator that only ever says yes is one nothing has measured in the
// direction that keeps a sort from reversing what it was given.
func TestSortDynamicTools_AlreadyOrdered_LeavesTheOrderAlone(t *testing.T) {
	dynamicTools := []*mcp.Tool{
		{Name: DynamicFindToolName},
		{Name: DynamicExecuteActionToolName},
		{Name: "aaa_unexpected"},
		{Name: "zzz_unexpected"},
	}
	want := []string{DynamicFindToolName, DynamicExecuteActionToolName, "aaa_unexpected", "zzz_unexpected"}

	SortDynamicTools(dynamicTools)

	got := make([]string, len(dynamicTools))
	for i, tool := range dynamicTools {
		got[i] = tool.Name
	}
	if !slices.Equal(got, want) {
		t.Errorf("SortDynamicTools() reordered an already sorted surface: got %v, want %v", got, want)
	}
}

// TestSortDynamicTools_EqualEntries_KeepTheirInputOrder verifies both
// comparisons are strict at the one point where strictness is observable: two
// entries the order table ranks the same, and two entries with the same name.
//
// Neither may report that it precedes the other. A comparator that does is no
// longer a strict ordering, and the stable sort swaps the pair, so the same
// registrations would be published in one order or the other depending on how
// they happened to arrive. Stability is why this is [sort.SliceStable] rather
// than [sort.Slice], and asserting it is what says so.
func TestSortDynamicTools_EqualEntries_KeepTheirInputOrder(t *testing.T) {
	dynamicTools := []*mcp.Tool{
		{Name: "aaa_unexpected", Description: "unknown-first"},
		{Name: "aaa_unexpected", Description: "unknown-second"},
		{Name: DynamicFindToolName, Description: "find-first"},
		{Name: DynamicFindToolName, Description: "find-second"},
	}
	want := []string{
		DynamicFindToolName + ": find-first",
		DynamicFindToolName + ": find-second",
		"aaa_unexpected: unknown-first",
		"aaa_unexpected: unknown-second",
	}

	SortDynamicTools(dynamicTools)

	got := make([]string, len(dynamicTools))
	for i, tool := range dynamicTools {
		got[i] = tool.Name + ": " + tool.Description
	}
	if !slices.Equal(got, want) {
		t.Errorf("SortDynamicTools() = %v, want equal entries in the order they arrived: %v", got, want)
	}
}

// TestValidateDynamicToolContract_RejectsDrift verifies the dynamic tool
// contract accepts the canonical pair and fails on every way it can drift.
//
// A rename, a dropped tool, an extra tool, or a swapped order all have to abort
// generation: the alternative is silently rewriting every generated artifact
// around a surface nobody meant to change.
func TestValidateDynamicToolContract_RejectsDrift(t *testing.T) {
	tests := []struct {
		name    string
		tools   []*mcp.Tool
		wantErr bool
	}{
		{
			name:  "canonical pair",
			tools: []*mcp.Tool{{Name: DynamicFindToolName}, {Name: DynamicExecuteActionToolName}},
		},
		{
			name:    "missing tool",
			tools:   []*mcp.Tool{{Name: DynamicExecuteActionToolName}},
			wantErr: true,
		},
		{
			name:    "renamed tool",
			tools:   []*mcp.Tool{{Name: DynamicFindToolName}, {Name: "gitlab_renamed"}},
			wantErr: true,
		},
		{
			name:    "extra tool",
			tools:   []*mcp.Tool{{Name: DynamicFindToolName}, {Name: DynamicExecuteActionToolName}, {Name: "gitlab_extra"}},
			wantErr: true,
		},
		{
			name:    "swapped order",
			tools:   []*mcp.Tool{{Name: DynamicExecuteActionToolName}, {Name: DynamicFindToolName}},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateDynamicToolContract(tt.tools)
			if tt.wantErr && err == nil {
				t.Fatalf("ValidateDynamicToolContract(%s) error = nil, want an error", tt.name)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("ValidateDynamicToolContract(%s) error = %v", tt.name, err)
			}
		})
	}
}

// TestResources_IncludesToolManifestTemplate verifies resource discovery sees
// the unified tool manifest template alongside the regular resources.
func TestResources_IncludesToolManifestTemplate(t *testing.T) {
	res, templates := Resources(newStubClientForTest(t))
	if len(res) == 0 {
		t.Fatal("Resources() returned no static resources")
	}
	wantTemplates := map[string]bool{
		"gitlab://tools/{id}": false,
	}
	for _, template := range templates {
		if template.URITemplate == "gitlab://schema/meta/{tool}/{action}" || template.URITemplate == "gitlab://schema/dynamic/{action}" {
			t.Fatalf("Resources() exposed legacy schema template %s: %v", template.URITemplate, templates)
		}
		if _, ok := wantTemplates[template.URITemplate]; ok {
			wantTemplates[template.URITemplate] = true
		}
	}
	for uri, found := range wantTemplates {
		if !found {
			t.Fatalf("Resources() templates missing %s: %v", uri, templates)
		}
	}
}

// TestPrompts_ReturnsDescribedPrompts verifies prompt discovery returns the
// registered set with the metadata generated artifacts render.
//
// Every prompt must carry a name and a description, because a blank one would
// ship to the marketplace listing and to llms.txt as an empty entry.
func TestPrompts_ReturnsDescribedPrompts(t *testing.T) {
	list := Prompts(newStubClientForTest(t))
	if len(list) == 0 {
		t.Fatal("Prompts() returned no prompts, want the registered set")
	}
	for _, prompt := range list {
		if prompt.Name == "" || prompt.Description == "" {
			t.Fatalf("prompt %q is missing name or description", prompt.Name)
		}
	}
}

// TestSession_ListsWhatSetupRegistered verifies the session is connected to the
// server setup ran against, and that the returned cleanup shuts both ends down.
//
// The setup callback registers one throwaway tool rather than a real catalog, so
// this asserts the wiring alone: what setup put on the server is what a
// tools/list over the returned session comes back with.
func TestSession_ListsWhatSetupRegistered(t *testing.T) {
	session, cleanup := Session(func(server *mcp.Server) {
		mcp.AddTool(server,
			&mcp.Tool{Name: "probe", Description: "A tool registered only by this test."},
			func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
				return nil, nil, nil
			})
	})
	defer cleanup()

	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools() error: %v", err)
	}
	if len(result.Tools) != 1 || result.Tools[0].Name != "probe" {
		t.Fatalf("ListTools() = %v, want only the tool setup registered", result.Tools)
	}
}

// TestNewGitLabComClient_UsesPublicHost verifies the GitLab.com client is pinned
// to the public host rather than to whatever GITLAB_URL points at, which is what
// keeps generated output identical between a developer machine and CI.
func TestNewGitLabComClient_UsesPublicHost(t *testing.T) {
	t.Setenv("GITLAB_URL", "https://gitlab.example.com")

	client := NewGitLabComClient()
	if !client.IsGitLabDotCom() {
		t.Error("NewGitLabComClient() is not configured for GitLab.com")
	}
	got := client.GL().BaseURL().String()
	if !strings.HasPrefix(got, config.DefaultGitLabURL) {
		t.Errorf("base URL = %q, want it under %q", got, config.DefaultGitLabURL)
	}
}

// TestProjectRoot_FindsGoMod verifies the walk up from the package directory
// lands on the directory holding go.mod.
func TestProjectRoot_FindsGoMod(t *testing.T) {
	root, err := ProjectRoot()
	if err != nil {
		t.Fatalf("ProjectRoot() error: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "go.mod")); statErr != nil {
		t.Fatalf("ProjectRoot() = %q, which holds no go.mod: %v", root, statErr)
	}
}

// TestProjectRoot_NotFound verifies the walk reports an error instead of
// returning the filesystem root when no go.mod exists above the caller.
func TestProjectRoot_NotFound(t *testing.T) {
	t.Chdir(t.TempDir())

	if _, err := ProjectRoot(); err == nil {
		t.Fatal("ProjectRoot() error = nil, want an error in a tree without go.mod")
	}
}

// TestProjectRoot_RemovedWorkingDirectory_ReturnsError verifies the walk
// reports the os.Getwd failure when the process's working directory was
// removed: getcwd(3) then fails with ENOENT regardless of privilege, which
// is what makes the branch reproducible in a test.
func TestProjectRoot_RemovedWorkingDirectory_ReturnsError(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	t.Chdir(gone)
	// Windows refuses to remove a process's working directory, and macOS
	// keeps answering getcwd from the path it remembers, so on neither can
	// the failure be produced this way: both skip rather than report the
	// operating system's design as a defect here.
	if err := os.RemoveAll(gone); err != nil {
		t.Skipf("this platform will not remove the working directory: %v", err)
	}
	if _, err := os.Getwd(); err == nil {
		t.Skip("this platform's getcwd still answers after the working directory is removed")
	}

	_, err := ProjectRoot()
	if err == nil || !strings.Contains(err.Error(), "get working directory") {
		t.Fatalf("ProjectRoot() error = %v, want the working-directory error", err)
	}
}

// TestMetaTools_CarriesWhatTheServerRegistersForTheSurface verifies the meta
// listing is the served one.
//
// cmd/server builds the meta catalog with IncludeMCP, so gitlab_server is on
// the surface a client sees; the RegisterAllMeta convenience that was deleted
// with issue 616 built without it and was one tool
// short, which is how the published meta counts came to say 33 where the binary
// serves 34. The standalone elicitation tools are asserted alongside it because
// they are the other half of what the server registers here.
func TestMetaTools_CarriesWhatTheServerRegistersForTheSurface(t *testing.T) {
	listed := MetaTools(newStubClientForTest(t), edition.Free)

	names := map[string]bool{}
	for _, tool := range listed {
		names[tool.Name] = true
	}
	for _, want := range []string{"gitlab_server", "gitlab_issue", "gitlab_discover_project"} {
		t.Run(want, func(t *testing.T) {
			if !names[want] {
				t.Errorf("MetaTools(Free) does not carry %q", want)
			}
		})
	}
	interactive := 0
	for name := range names {
		if strings.HasPrefix(name, "gitlab_interactive_") {
			interactive++
		}
	}
	if interactive == 0 {
		t.Error("MetaTools(Free) carries no gitlab_interactive_* tool, so the standalone utilities were not registered")
	}
}

// TestMetaTools_WidensWithTheTier verifies the tier is an argument rather than
// something read from the environment: the Ultimate listing is a strict
// superset of the Free one.
func TestMetaTools_WidensWithTheTier(t *testing.T) {
	client := newStubClientForTest(t)
	free := MetaTools(client, edition.Free)
	ultimate := MetaTools(client, edition.Ultimate)

	if len(ultimate) <= len(free) {
		t.Fatalf("len(MetaTools(Ultimate)) = %d, len(MetaTools(Free)) = %d, want the wider tier to carry more", len(ultimate), len(free))
	}
	widest := map[string]bool{}
	for _, tool := range ultimate {
		widest[tool.Name] = true
	}
	for _, tool := range free {
		if !widest[tool.Name] {
			t.Errorf("MetaTools(Ultimate) is missing %q, which the Free surface carries", tool.Name)
		}
	}
}

// TestIndividualTools_ProjectsTheDeclaredToolNames verifies the individual
// listing is the projected surface, including the gitlab_server_* tools the
// maintenance group contributes to it.
func TestIndividualTools_ProjectsTheDeclaredToolNames(t *testing.T) {
	listed := IndividualTools(newStubClientForTest(t), edition.Ultimate)
	// The floor is the SDK's own default page rather than a round number: a
	// server that forgets ServerOptions.PageSize serves exactly
	// mcp.DefaultPageSize tools and a cursor for the rest, which is the
	// truncation two of this package's predecessors shipped for years. Any
	// floor at or below it would accept that first page as a full surface.
	if len(listed) <= mcp.DefaultPageSize {
		t.Fatalf("len(IndividualTools(Ultimate)) = %d, want more than the SDK's default page of %d", len(listed), mcp.DefaultPageSize)
	}

	names := map[string]bool{}
	for _, tool := range listed {
		names[tool.Name] = true
	}
	for _, want := range []string{"gitlab_issue_list", "gitlab_server_status"} {
		t.Run(want, func(t *testing.T) {
			if !names[want] {
				t.Errorf("IndividualTools(Ultimate) does not carry %q", want)
			}
		})
	}
}

// TestRequireCompleteListing_CursorPresent_Panics verifies a truncated listing
// stops the caller instead of being described as the whole surface. The live
// listings can only reach the quiet branch while listPageSize covers them, so
// the loud one is driven directly.
func TestRequireCompleteListing_CursorPresent_Panics(t *testing.T) {
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		requireCompleteListing("individual tools", "next-page", mcp.DefaultPageSize)
	}()

	if recovered == nil {
		t.Fatal("requireCompleteListing with a next cursor did not panic")
	}
	message, _ := recovered.(string)

	for _, want := range []string{"individual tools", "stopped after 1000 entries", "listPageSize"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(message, want) {
				t.Errorf("panic message %q does not mention %q", message, want)
			}
		})
	}
}

// TestRequireCompleteListing_NoCursor_Returns verifies a complete listing is
// waved through, which is the branch every live listing takes.
func TestRequireCompleteListing_NoCursor_Returns(t *testing.T) {
	requireCompleteListing("prompts", "", 37)
}

// TestListSurface_ServesOneListingPerKey verifies the memo: two calls with the
// same client, surface and tier hand back the very same slice, and a different
// tier is a different key rather than a cache hit. Registering a full surface
// costs seconds, and every caller only reads the result.
func TestListSurface_ServesOneListingPerKey(t *testing.T) {
	client := newStubClientForTest(t)

	first := MetaTools(client, edition.Premium)
	second := MetaTools(client, edition.Premium)
	if len(first) == 0 {
		t.Fatal("MetaTools(Premium) returned no tools")
	}
	if &first[0] != &second[0] {
		t.Error("MetaTools returned a fresh listing on the second call, want the memoized one")
	}

	other := MetaTools(client, edition.Free)
	if len(other) != 0 && len(first) != 0 && &other[0] == &first[0] {
		t.Error("MetaTools(Free) was served the Premium listing, so the tier is not part of the cache key")
	}
}

// TestListSurface_RepeatedKey_RegistersTheSurfaceOnce verifies the memo by
// counting registrations rather than by comparing what came back: one key
// registers once however often it is asked for, and a key that differs
// registers again.
//
// Counting is what makes the assertion cheap, and cheap is the point. The
// listings this memo fronts carry some 1091 tools, so a lookup that stopped
// memoizing would still hand every caller the right surface and would show up
// only as a package that takes minutes instead of seconds — which is how a
// mutation of this lookup survives a suite that measures nothing about it. The
// setup here registers one throwaway tool, so the assertion is about the memo
// and costs nothing to make.
func TestListSurface_RepeatedKey_RegistersTheSurfaceOnce(t *testing.T) {
	// A surface no config.ToolSurface* constant spells, so these entries can
	// never be handed to a caller asking for a real one.
	const surface = "mcpsurface-test-counting"

	registrations := 0
	setup := func(server *mcp.Server) {
		registrations++
		mcp.AddTool(server,
			&mcp.Tool{Name: "probe", Description: "A tool registered only by this test."},
			func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
				return nil, nil, nil
			})
	}

	key := listKey{surface: surface, tier: edition.Free}
	otherKey := listKey{surface: surface, tier: edition.Premium}
	t.Cleanup(func() {
		listedTools.Delete(key)
		listedTools.Delete(otherKey)
	})

	first := listSurface(key, setup)
	if len(first) != 1 || first[0].Name != "probe" {
		t.Fatalf("listSurface() = %v, want the one tool setup registered", first)
	}
	if registrations != 1 {
		t.Fatalf("setup ran %d times for the first call, want 1", registrations)
	}

	second := listSurface(key, setup)
	if registrations != 1 {
		t.Errorf("setup ran %d times over two calls for one key, want the second to be served from the memo", registrations)
	}
	if len(second) != 1 || &second[0] != &first[0] {
		t.Errorf("the second call for one key returned %v, want the very slice the first call stored", second)
	}

	listSurface(otherKey, setup)
	if registrations != 2 {
		t.Errorf("setup ran %d times after a second key, want one registration per key", registrations)
	}
}

// TestListSurface_KeysOnTheInstanceClassRatherThanTheClient verifies what the
// client contributes to the key: its instance class and nothing else. A second
// self-managed client — a different pointer, a different stub URL — is served
// the first one's listing, because the catalog beneath keys on the same bool
// and a closed session hands back tool definitions that no binding reaches. A
// GitLab.com client is a different key, since that instance registers Orbit.
//
// Keying on the pointer instead was correct and finer than the value it named:
// a command holding two clients for one instance class paid for the surface
// twice, which is what made a package of five listing tests take twice as long
// as the one surface they all describe.
func TestListSurface_KeysOnTheInstanceClassRatherThanTheClient(t *testing.T) {
	first := MetaTools(newStubClientForTest(t), edition.Ultimate)
	if len(first) == 0 {
		t.Fatal("MetaTools(Ultimate) returned no tools")
	}

	sameClass := MetaTools(newStubClientForTest(t), edition.Ultimate)
	if len(sameClass) == 0 {
		t.Fatal("MetaTools(Ultimate) on a second self-managed client returned no tools")
	}
	if &first[0] != &sameClass[0] {
		t.Error("a second self-managed client registered the surface again, want the memoized listing")
	}

	dotcom := MetaTools(NewGitLabComClient(), edition.Ultimate)
	if len(dotcom) == 0 {
		t.Fatal("MetaTools(Ultimate) on the GitLab.com client returned no tools")
	}
	if &dotcom[0] == &first[0] {
		t.Error("the GitLab.com client was served the self-managed listing, so the instance class is not part of the cache key")
	}
}

// TestIndividualTools_FreeTier_DescribesEachInstanceClassByItsOwnBuild
// verifies the Free listings of GitLab.com and of a self-managed instance,
// taken in one process, each keep their own schemas: GitLab.com runs the
// Enterprise Edition build, which takes approved_by_ids in a merge request
// list without a license, and a described self-managed Free instance is
// Community Edition, which has no such param. The compiled schemas are kept
// under a key, so the two listings may not share one (whichever is taken first
// would describe the other).
func TestIndividualTools_FreeTier_DescribesEachInstanceClassByItsOwnBuild(t *testing.T) {
	for _, tc := range []struct {
		name   string
		client *gitlabclient.Client
		want   bool
	}{
		{"self-managed", newStubClientForTest(t), false},
		{"GitLab.com", NewGitLabComClient(), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listed := IndividualTools(tc.client, edition.Free)
			at := slices.IndexFunc(listed, func(tool *mcp.Tool) bool { return tool.Name == "gitlab_mr_list" })
			if at < 0 {
				t.Fatal("the Free individual surface lists no gitlab_mr_list")
			}
			schema, _ := listed[at].InputSchema.(map[string]any)
			properties, _ := schema["properties"].(map[string]any)
			if _, got := properties["approved_by_ids"]; got != tc.want {
				t.Errorf("gitlab_mr_list takes approved_by_ids = %t, want %t", got, tc.want)
			}
		})
	}
}

// TestSession_AppliesTheServedSchemaChain verifies a listing carries the two
// transformations cmd/server installs: the lockdown's additionalProperties on
// every object node, and the pagination bounds on page and per_page.
//
// A listing that applies neither, or only the first, measures and documents a
// schema no client ever receives, which is what the token footprint did.
func TestSession_AppliesTheServedSchemaChain(t *testing.T) {
	type paged struct {
		Page    int `json:"page,omitempty" jsonschema:"page number"`
		PerPage int `json:"per_page,omitempty" jsonschema:"items per page"`
	}

	session, cleanup := Session(func(server *mcp.Server) {
		mcp.AddTool(server,
			&mcp.Tool{Name: "probe", Description: "A tool registered only by this test."},
			func(context.Context, *mcp.CallToolRequest, paged) (*mcp.CallToolResult, any, error) {
				return nil, nil, nil
			})
	})
	defer cleanup()

	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools() error: %v", err)
	}
	if len(result.Tools) != 1 {
		t.Fatalf("ListTools() returned %d tools, want 1", len(result.Tools))
	}

	raw, err := json.Marshal(result.Tools[0].InputSchema)
	if err != nil {
		t.Fatalf("marshal input schema: %v", err)
	}
	var schema struct {
		AdditionalProperties *bool `json:"additionalProperties"`
		Properties           struct {
			Page struct {
				Minimum *float64 `json:"minimum"`
			} `json:"page"`
			PerPage struct {
				Minimum *float64 `json:"minimum"`
				Maximum *float64 `json:"maximum"`
			} `json:"per_page"`
		} `json:"properties"`
	}
	if unmarshalErr := json.Unmarshal(raw, &schema); unmarshalErr != nil {
		t.Fatalf("unmarshal input schema: %v", unmarshalErr)
	}

	if schema.AdditionalProperties == nil || *schema.AdditionalProperties {
		t.Errorf("additionalProperties = %v, want false: the lockdown did not run", schema.AdditionalProperties)
	}
	if schema.Properties.Page.Minimum == nil || *schema.Properties.Page.Minimum != 1 {
		t.Errorf("page.minimum = %v, want 1: the pagination enrichment did not run", schema.Properties.Page.Minimum)
	}
	if schema.Properties.PerPage.Maximum == nil || *schema.Properties.PerPage.Maximum != 100 {
		t.Errorf("per_page.maximum = %v, want 100: the pagination enrichment did not run", schema.Properties.PerPage.Maximum)
	}
}

// TestNewStubClientWithToken_AnswersTheVersionProbe verifies the stub client is
// pointed at the in-process server and that the server stops with the cleanup.
func TestNewStubClientWithToken_AnswersTheVersionProbe(t *testing.T) {
	client, cleanup := NewStubClientWithToken("probe-token")
	t.Cleanup(cleanup)

	version, err := client.Ping(context.Background())
	if err != nil {
		t.Fatalf("Ping() error: %v", err)
	}
	if version != "17.0.0" {
		t.Errorf("version = %q, want 17.0.0", version)
	}
}

// TestNewStubClientWithToken_ClientFailurePanics verifies the constructor
// closes its stub server and panics when the client cannot be built. The only
// input construction validates is a URL httptest allocated a line earlier, so
// the seam is the one way to reach the branch.
func TestNewStubClientWithToken_ClientFailurePanics(t *testing.T) {
	original := newGitLabClient
	t.Cleanup(func() { newGitLabClient = original })

	wantErr := errors.New("boom")
	newGitLabClient = func(*config.Config) (*gitlabclient.Client, error) {
		return nil, wantErr
	}

	defer func() {
		recovered := recover()
		if recovered == nil {
			t.Error("NewStubClientWithToken() returned normally, want a panic when the client cannot be built")
			return
		}
		message, ok := recovered.(string)
		if !ok {
			t.Errorf("panic value = %#v, want a string", recovered)
			return
		}
		if !strings.Contains(message, wantErr.Error()) {
			t.Errorf("panic = %q, want it to carry %q", message, wantErr.Error())
		}
		if !strings.Contains(message, "mcpsurface") {
			t.Errorf("panic = %q, want it to name the package that failed", message)
		}
	}()

	NewStubClientWithToken("probe-token")
}

// listingSurface is one served tool surface whose listing
// [BenchmarkServedListing_OverStreamableHTTP_ProcessorPerTool] weighs, with the
// meta parameter-schema mode it is served under.
type listingSurface struct {
	name       string
	schemaMode string
	setup      func(*mcp.Server)
}

// listingSurfaces are the surfaces a listing can be served from at Free and
// at Ultimate, each registered as [DynamicTools], [MetaTools] and
// [IndividualTools] register it: dynamic, meta under each of its three
// parameter-schema modes, and individual. The meta modes are here because they
// are the served configurations whose listing grows most per tool, which is
// what the process's listing bucket assumes does not change a tool's cost
// much.
func listingSurfaces(client *gitlabclient.Client) []listingSurface {
	var out []listingSurface
	for _, tier := range []edition.Tier{edition.Free, edition.Ultimate} {
		dynamic := DynamicCatalog(client, tier.IsEnterprise())
		out = append(out, listingSurface{
			name: "dynamic/" + tier.String(), schemaMode: config.MetaParamSchemaOpaque,
			setup: func(s *mcp.Server) { dynamictools.RegisterCatalogFindExecuteTools(s, dynamic) },
		})
		for _, mode := range []string{config.MetaParamSchemaOpaque, config.MetaParamSchemaCompact, config.MetaParamSchemaFull} {
			out = append(out, listingSurface{
				name: "meta-" + mode + "/" + tier.String(), schemaMode: mode,
				setup: func(s *mcp.Server) {
					catalog := cmdutil.Must(tools.BuildActionCatalog(client, tools.ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise, IncludeMCP: true}))
					tools.RegisterMetaCatalog(s, catalog)
					tools.RegisterMetaStandaloneTools(s, client, tier, edition.BuildEnterprise)
				},
			})
		}
		out = append(out, listingSurface{
			name: "individual/" + tier.String(), schemaMode: config.MetaParamSchemaOpaque,
			setup: func(s *mcp.Server) {
				catalog, _, err := tools.SharedIndividualCatalog(client, &config.ServerConfig{Tier: tier, Build: edition.BuildEnterprise})
				cmdutil.MustDo(err)
				tools.RegisterIndividualCatalogTools(s, catalog, tools.IndividualCatalogRegisterOptions{
					IncludeStandaloneUtilities: true,
					SchemaCacheKey:             tools.IndividualSchemaCacheKey(tier, edition.BuildEnterprise),
				})
				tools.RegisterMetaStandaloneTools(s, client, tier, edition.BuildEnterprise)
			},
		})
	}
	return out
}

// listingRequest is one tools/list as a 2026-07-28 client sends it.
const listingRequest = `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{` +
	`"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`

// servedOverHTTP serves what setup registers the way cmd/server serves it by
// default: the go-sdk streamable HTTP handler, stateless and answering with an
// event stream, behind the served-schema chain [Session] applies, with the
// whole catalog in one page.
func servedOverHTTP(setup func(*mcp.Server)) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "mcpsurface", Version: "0.0.1"},
		&mcp.ServerOptions{PageSize: listPageSize, Capabilities: &mcp.ServerCapabilities{}})
	setup(server)
	toolutil.LockdownInputSchemas(server)
	toolutil.EnrichPaginationConstraints(server)
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true})
}

// postListing asks handler for one listing and returns what it answered.
func postListing(b *testing.B, handler http.Handler) *httptest.ResponseRecorder {
	b.Helper()
	req := httptest.NewRequestWithContext(b.Context(), http.MethodPost, "/mcp", strings.NewReader(listingRequest))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "tools/list")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		b.Fatalf("tools/list answered %d: %.300s", rec.Code, rec.Body.String())
	}
	return rec
}

// listedToolCount reads how many tools the event stream of one listing
// carries.
func listedToolCount(b *testing.B, body string) int {
	b.Helper()
	for line := range strings.SplitSeq(body, "\n") {
		data, isData := strings.CutPrefix(line, "data: ")
		if !isData {
			continue
		}
		var message struct {
			Result struct {
				Tools []json.RawMessage `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(data), &message); err != nil {
			b.Fatalf("decoding the listing: %v", err)
		}
		return len(message.Result.Tools)
	}
	b.Fatalf("the listing carried no data line: %.300s", body)
	return 0
}

// BenchmarkServedListing_OverStreamableHTTP_ProcessorPerTool weighs one
// tools/list in processor time, per listing and per tool listed, on every
// surface and meta parameter-schema mode at Free and at Ultimate.
//
// It is the measurement the process's listing bucket (register row RTC-007,
// tenancy.CatalogProcessRate and CatalogProcessBurst) is sized from: the
// bucket counts tools because a listing's cost follows the tools it carries,
// and this is what says whether it still does. Run it with
//
//	go test -run '^$' -bench BenchmarkServedListing -benchtime 20x ./cmd/internal/mcpsurface/
//
// and read ns/tool. The first listing of each surface is answered before the
// clock starts, since it is the one that applies the schema middlewares. The
// processor is held to one core while it runs, so the collector's work lands
// on the same core as the listing and the wall time it reports is the
// processor time the listing costs, which is what a bucket refilling in tools
// a second spends.
func BenchmarkServedListing_OverStreamableHTTP_ProcessorPerTool(b *testing.B) {
	client, cleanup := NewStubClient()
	b.Cleanup(cleanup)
	for _, surface := range listingSurfaces(client) {
		b.Run(surface.name, func(b *testing.B) {
			restore := tools.SetMetaParamSchemaScoped(surface.schemaMode)
			defer restore()
			handler := servedOverHTTP(surface.setup)
			warm := postListing(b, handler)
			listed := listedToolCount(b, warm.Body.String())
			defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
			for b.Loop() {
				postListing(b, handler)
			}
			perListing := float64(b.Elapsed().Nanoseconds()) / float64(b.N)
			b.ReportMetric(float64(listed), "tools")
			b.ReportMetric(float64(warm.Body.Len()), "bytes")
			b.ReportMetric(perListing/1e6, "ms/listing")
			b.ReportMetric(perListing/float64(listed), "ns/tool")
		})
	}
}
