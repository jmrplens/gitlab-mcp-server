// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// surface_tools_test.go covers the projection of standalone surface tools: the
// utility tools that are registered directly rather than through a meta-tool
// dispatcher, and what happens when one of them cannot be projected at all.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/surfaces"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestStandaloneToolsBeyond_NamesTheFlowsReadAPIDoesNotReach verifies the
// standalone tools a token carrying read_api and not api loses are the four
// guided creation flows, each of which posts, sorted, and never the project
// discovery helper, which reads; a token carrying api loses none.
func TestStandaloneToolsBeyond_NamesTheFlowsReadAPIDoesNotReach(t *testing.T) {
	want := []string{
		"gitlab_interactive_issue_create", "gitlab_interactive_mr_create",
		"gitlab_interactive_project_create", "gitlab_interactive_release_create",
	}
	if got := StandaloneToolsBeyond(finegrained.ClassicReadAPI); !slices.Equal(got, want) {
		t.Errorf("StandaloneToolsBeyond(read_api) = %v, want %v", got, want)
	}
	if got := StandaloneToolsBeyond(finegrained.ClassicAPI); len(got) != 0 {
		t.Errorf("StandaloneToolsBeyond(api) = %v, want none", got)
	}
}

// TestRegisterSurfaceTools_UnprojectableSpec_PanicsNamingTheTool verifies the
// failure mode a malformed surface tool spec has to have.
//
// These tools are part of the declared MCP surface, so a spec that cannot be
// projected is not a tool that quietly goes missing: it stops startup, and the
// panic names the tool so the spec can be found. Every real spec is compiled
// in, which is why the only way to reach this is a spec written here.
func TestRegisterSurfaceTools_UnprojectableSpec_PanicsNamingTheTool(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})

	defer func() {
		recovered := recover()
		if recovered == nil {
			t.Fatal("RegisterSurfaceTools accepted a spec that projects to nothing, so a declared tool would go missing silently")
		}
		err, ok := recovered.(error)
		if !ok {
			t.Fatalf("panic value = %v (%T), want an error", recovered, recovered)
		}
		if !strings.Contains(err.Error(), "gitlab_broken_surface_tool") {
			t.Errorf("panic = %q, want it to name the tool whose spec failed", err)
		}
	}()

	// A name and nothing else: the spec carries no description, no route and no
	// owner, so validation refuses it at the first field it reads.
	RegisterSurfaceTools(server, []actioncatalog.SurfaceToolSpec{{Name: "gitlab_broken_surface_tool"}}, "")
}

// TestRegisterMetaStandaloneTools_OutputSchemas_FollowTheInstance registers the
// standalone tools for two instances in one process, as an HTTP deployment that
// serves both does, and reads what each server lists for the project flow. The
// compiled schema of a tool is kept for the process, so a key that named the
// tool alone would list the keys of Ultimate to a Community Edition instance,
// or hide them from Ultimate, by which server was built first.
func TestRegisterMetaStandaloneTools_OutputSchemas_FollowTheInstance(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tier  edition.Tier
		build edition.Build
		lists bool
	}{
		{"Community Edition", edition.Free, edition.BuildCommunity, false},
		{"Ultimate", edition.Ultimate, edition.BuildEnterprise, true},
		{"Community Edition after Ultimate", edition.Free, edition.BuildCommunity, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := newListingServer()
			RegisterMetaStandaloneTools(server, nil, tc.tier, tc.build)
			listed, err := toolutil.ListRegisteredTools(t.Context(), server, "standalone")
			if err != nil {
				t.Fatalf("ListRegisteredTools() error = %v", err)
			}
			i := slices.IndexFunc(listed, func(tool *mcp.Tool) bool { return tool.Name == "gitlab_interactive_project_create" })
			if i < 0 {
				t.Fatal("gitlab_interactive_project_create is not listed")
			}
			schema := asMap(listed[i].OutputSchema)
			if _, both := schemaPropertyAt(schema, "path_with_namespace"); !both {
				t.Error("the schema lists no path_with_namespace, which every instance sends")
			}
			if _, lists := schemaPropertyAt(schema, "compliance_frameworks"); lists != tc.lists {
				t.Errorf("the schema lists compliance_frameworks = %t, want %t", lists, tc.lists)
			}
		})
	}
}

// TestStandaloneSurfaceToolSpecsFor_AnUnreadBuild_IsWhatTheInstanceImplies
// verifies the guided flows are pruned for the build an instance is known to
// run though nobody read it: the host name tells GitLab.com and a paid tier
// tells Enterprise Edition, and any other instance is taken for one that has
// neither's keys.
func TestStandaloneSurfaceToolSpecsFor_AnUnreadBuild_IsWhatTheInstanceImplies(t *testing.T) {
	for _, tc := range []struct {
		name   string
		client *gitlabclient.Client
		tier   edition.Tier
		// enterprise is whether the keys every Enterprise Edition sends are
		// listed, and dotcom whether the ones GitLab.com alone sends are.
		enterprise, dotcom bool
	}{
		{name: "GitLab.com", client: newGitLabDotComClient(t), tier: edition.Free, enterprise: true, dotcom: true},
		{name: "a self-managed instance at Free", tier: edition.Free},
		{name: "a self-managed instance at Premium", tier: edition.Premium, enterprise: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			specs := StandaloneSurfaceToolSpecsFor(tc.client, tc.tier, edition.BuildUnknown)
			i := slices.IndexFunc(specs, func(spec actioncatalog.SurfaceToolSpec) bool { return spec.Name == "gitlab_interactive_project_create" })
			if i < 0 {
				t.Fatal("gitlab_interactive_project_create has no spec")
			}
			schema := specs[i].Route.OutputSchema
			if _, lists := schemaPropertyAt(schema, "compliance_frameworks"); lists != tc.enterprise {
				t.Errorf("the schema lists compliance_frameworks = %t, want %t", lists, tc.enterprise)
			}
			if _, lists := schemaPropertyAt(schema, "web_based_commit_signing_enabled"); lists != tc.dotcom {
				t.Errorf("the schema lists web_based_commit_signing_enabled = %t, want %t", lists, tc.dotcom)
			}
		})
	}
}

// TestRegisterAll_ListAnswerWithKeysItsSchemaLeavesOut_IsServedWhole verifies
// that leaving a key out of the entries of a list takes nothing from the
// answer: a Community Edition session reads a member list whose entries carry
// the email and the seat its schema does not describe, and the tool answers
// with both rather than with a validation error of its own.
func TestRegisterAll_ListAnswerWithKeysItsSchemaLeavesOut_IsServedWhole(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(w, http.StatusOK, `[{"id":7,"username":"alex","email":"alex@example.com","is_using_seat":true}]`)
	}))
	server := newListingServer()
	RegisterAll(server, client, edition.Free, edition.BuildCommunity)

	result := callTool(t, server, "gitlab_project_members_list", json.RawMessage(`{"project_id":"43"}`))
	if result.IsError {
		t.Fatalf("gitlab_project_members_list answered an error: %q", extractText(t, result))
	}
	members, _ := asMap(result.StructuredContent)["members"].([]any)
	if len(members) != 1 {
		t.Fatalf("members = %v, want the one GitLab sent", members)
	}
	member := asMap(members[0])
	if member["email"] != "alex@example.com" || member["is_using_seat"] != true {
		t.Errorf("member = %v, want the email and the seat GitLab sent", member)
	}
}

// refusalActionID matches a dotted token that could be offered as an action
// ID. The refusal a guided flow gives spells no other: the one tool name in it
// has no dot, and each of its sentences ends in a dot followed by a space or a
// line break.
var refusalActionID = regexp.MustCompile(`\b[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*\b`)

// TestStandaloneSurfaceToolSpecs_GuidedFlowRefusal_NamesAnActionTheCatalogServes
// verifies that every guided flow, refused on a client that cannot elicit,
// names itself by the ID the catalog serves it under and offers in its place
// exactly one action this catalog serves, on the Free catalog every flow is
// served on.
//
// Both IDs are spelled inside elicitationtools, which imports the four domain
// packages but never sees the IDs they are aggregated under, since the domain
// half is added here, and never sees the one the flows themselves are
// aggregated under either, since internal/tools/surfaces adds that. No source
// gate holds the IDs in the sentence: cmd/audit_action_ids reads the message
// toolutil.ErrorResult is handed, but the refusal is a format whose IDs are
// parameters of it, which that rule passes over as values the sentence
// reports, and the e2e scenario quotes only the issue flow's. This is where
// all four meet the catalog. The flow's ID is held to the one the standalone assembly gives the
// spec that was driven, not merely to some served ID, because a refusal naming
// a sibling flow would read as served and be wrong. The flows are driven with
// no request on the context, which is a client without elicitation, so each
// ends at its first prompt.
func TestStandaloneSurfaceToolSpecs_GuidedFlowRefusal_NamesAnActionTheCatalogServes(t *testing.T) {
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{})
	client := testutil.NewTestClient(t, http.NotFoundHandler())
	flowCatalog, err := surfaces.AddToolCatalog(nil, StandaloneSurfaceToolSpecs(client), surfaces.CatalogOptions{})
	if err != nil {
		t.Fatalf("assembling the standalone catalog: %v", err)
	}
	args := map[string]map[string]any{
		"gitlab_interactive_issue_create":   {"project_id": "42"},
		"gitlab_interactive_mr_create":      {"project_id": "42"},
		"gitlab_interactive_release_create": {"project_id": "42"},
		"gitlab_interactive_project_create": {},
	}

	flows := 0
	for _, spec := range StandaloneSurfaceToolSpecs(client) {
		if spec.GroupToolName != "gitlab_interactive" {
			continue
		}
		flows++
		t.Run(spec.Name, func(t *testing.T) {
			params, known := args[spec.Name]
			if !known {
				t.Fatalf("guided flow %s has no arguments in this table, so its refusal is held to nothing: add it", spec.Name)
			}
			text := guidedFlowRefusal(t, spec, params)
			ids := refusalActionID.FindAllString(text, -1)
			if len(ids) != 2 {
				t.Fatalf("%s: refusal names %d action IDs %v, want two, the flow's and its alternative's:\n%s", spec.Name, len(ids), ids, text)
			}
			assertRefusalNamesItsFlow(t, spec, text, ids[0], flowCatalog)
			if _, served := catalog.Action(actioncatalog.ActionID(ids[1])); !served {
				t.Errorf("%s: refusal offers %s, which the Free catalog does not serve:\n%s", spec.Name, ids[1], text)
			}
		})
	}
	if flows != len(args) {
		t.Errorf("found %d guided flows, want the %d this table names", flows, len(args))
	}
}

// guidedFlowRefusal drives one guided flow with no request on the context,
// which is a client without elicitation, and returns the text of the refusal
// it answers with.
func guidedFlowRefusal(t *testing.T, spec actioncatalog.SurfaceToolSpec, params map[string]any) string {
	t.Helper()
	out, err := spec.Route.Handler(context.Background(), params)
	if err != nil {
		t.Fatalf("%s: a client without elicitation got an error instead of the refusal: %v", spec.Name, err)
	}
	result := spec.FormatResult(out)
	if result == nil || !result.IsError {
		t.Fatalf("%s: result = %+v, want the refusal", spec.Name, result)
	}
	return extractTextContent(result)
}

// assertRefusalNamesItsFlow holds the ID a refusal names itself by to the one
// the standalone assembly serves the refused flow under, and its text to the
// tool name the meta and individual surfaces register that flow as.
func assertRefusalNamesItsFlow(t *testing.T, spec actioncatalog.SurfaceToolSpec, text, named string, flowCatalog *actioncatalog.Catalog) {
	t.Helper()
	flow := spec.BaseDomain + "." + spec.ActionName
	if named != flow {
		t.Errorf("%s: refusal names itself %s, want %s, the ID the flow it refused is served under:\n%s", spec.Name, named, flow, text)
	}
	if _, served := flowCatalog.Action(actioncatalog.ActionID(named)); !served {
		t.Errorf("%s: refusal names itself %s, which the standalone catalog does not serve:\n%s", spec.Name, named, text)
	}
	if !strings.Contains(text, spec.Name) {
		t.Errorf("%s: refusal does not give the tool name the meta and individual surfaces register the flow under:\n%s", spec.Name, text)
	}
}

// TestExcludedStandaloneTools_EverySpelling_ResolvesToTheRegisteredNames
// verifies the resolver the meta and individual visibility pass, the warning
// about entries that named nothing and the end-to-end harness all ask,
// against the standalone utilities the server actually registers.
//
// Each spelling an operator may write for a standalone utility is held to the
// tools it removes: the group name every guided flow, a tool name or a
// canonical action ID the one tool it names. Until issue 911 only the tool
// name removed anything on the meta and individual surfaces, and the
// canonical ID removed nothing anywhere. The names come back sorted, and an
// entry reaching nothing comes back unmatched in the operator's order, since
// that half becomes the warning an operator reads against their own file. A
// catalog group name and a prefix of a flow's name reach nothing, because the
// rule matches whole names and a standalone utility is not in any catalog
// group.
func TestExcludedStandaloneTools_EverySpelling_ResolvesToTheRegisteredNames(t *testing.T) {
	t.Parallel()

	flows := []string{
		"gitlab_interactive_issue_create",
		"gitlab_interactive_mr_create",
		"gitlab_interactive_project_create",
		"gitlab_interactive_release_create",
	}
	cases := []struct {
		name          string
		exclude       []string
		wantTools     []string
		wantUnmatched []string
	}{
		{name: "the group name", exclude: []string{"gitlab_interactive"}, wantTools: flows},
		{name: "a flow's canonical ID", exclude: []string{"interactive.issue_create"}, wantTools: []string{"gitlab_interactive_issue_create"}},
		{name: "a flow's tool name", exclude: []string{"gitlab_interactive_issue_create"}, wantTools: []string{"gitlab_interactive_issue_create"}},
		{name: "discovery's canonical ID", exclude: []string{"discover_project.resolve"}, wantTools: []string{"gitlab_discover_project"}},
		{name: "discovery's tool name", exclude: []string{"gitlab_discover_project"}, wantTools: []string{"gitlab_discover_project"}},
		{
			name:      "two IDs come back sorted by tool name",
			exclude:   []string{"interactive.release_create", "interactive.issue_create"},
			wantTools: []string{"gitlab_interactive_issue_create", "gitlab_interactive_release_create"},
		},
		{name: "a catalog group name", exclude: []string{"gitlab_issue"}, wantUnmatched: []string{"gitlab_issue"}},
		{name: "a prefix of a flow's name", exclude: []string{"gitlab_interactive_issue"}, wantUnmatched: []string{"gitlab_interactive_issue"}},
		{
			name:          "entries naming nothing keep the operator's order",
			exclude:       []string{"gitlab_zzz", "interactive.mr_create", "gitlab_aaa"},
			wantTools:     []string{"gitlab_interactive_mr_create"},
			wantUnmatched: []string{"gitlab_zzz", "gitlab_aaa"},
		},
		{name: "no entries", exclude: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tools, unmatched := ExcludedStandaloneTools(tc.exclude)
			if !slices.Equal(tools, tc.wantTools) {
				t.Errorf("ExcludedStandaloneTools(%v) tools = %v, want %v", tc.exclude, tools, tc.wantTools)
			}
			if !slices.Equal(unmatched, tc.wantUnmatched) {
				t.Errorf("ExcludedStandaloneTools(%v) unmatched = %v, want %v", tc.exclude, unmatched, tc.wantUnmatched)
			}
		})
	}
}

// TestExcludedStandaloneTools_SpecsThatDoNotAssemble_PanicsNamingTheResolution
// verifies the failure mode the resolver has to have: a standalone spec that
// cannot be assembled stops startup, as [RegisterSurfaceTools] stops it over
// the same spec, and the panic says it was the exclusion being resolved.
//
// The specs are compiled in, so the resolver is replaced here: nothing an
// operator configures reaches this branch. Sequential, because the seam is a
// package variable the parallel tests read.
func TestExcludedStandaloneTools_SpecsThatDoNotAssemble_PanicsNamingTheResolution(t *testing.T) {
	original := excludedStandaloneSpecs
	excludedStandaloneSpecs = func([]actioncatalog.SurfaceToolSpec, []string) (map[string]struct{}, []string, error) {
		return nil, nil, errors.New("the specs would not assemble")
	}
	t.Cleanup(func() { excludedStandaloneSpecs = original })

	defer func() {
		recovered := recover()
		err, ok := recovered.(error)
		if !ok {
			t.Fatalf("panic value = %v (%T), want an error naming the resolution", recovered, recovered)
		}
		if !strings.Contains(err.Error(), "resolve --exclude-tools against the standalone utilities") || !strings.Contains(err.Error(), "the specs would not assemble") {
			t.Errorf("panic = %q, want it to name the resolution and its cause", err)
		}
	}()

	ExcludedStandaloneTools([]string{"gitlab_interactive"})
	t.Error("ExcludedStandaloneTools returned over specs that could not be assembled, so a malformed utility would be served unexcluded")
}
