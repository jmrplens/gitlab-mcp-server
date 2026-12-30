// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// served_test.go covers the check that runs once when a session starts.
//
// Two halves. The comparison itself is pure and is tested with lists: what it
// reports, what it ignores, and what it says when the two sides differ. The
// expectation it compares against is built from the real assemblers, so the
// assertions about it are about the rules registration applies after a catalog
// is built rather than about a fixture.

package harness

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	gitlabtools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
)

// TestDeclaredCapabilities_ReadsWhatTheServerSaid checks the rule that keeps a
// session from calling a method the server never declared, which is what the
// minimal capability surface answers "method not found" to. A missing
// declaration is read as serving everything, so a listing that then fails is
// reported rather than skipped in silence.
func TestDeclaredCapabilities_ReadsWhatTheServerSaid(t *testing.T) {
	cases := []struct {
		name   string
		result *mcp.InitializeResult
		want   listable
	}{
		{
			name:   "no initialize result",
			result: nil,
			want:   listable{tools: true, resources: true, prompts: true},
		},
		{
			name:   "no capabilities",
			result: &mcp.InitializeResult{},
			want:   listable{tools: true, resources: true, prompts: true},
		},
		{
			name: "the full surface declares all three",
			result: &mcp.InitializeResult{Capabilities: &mcp.ServerCapabilities{
				Tools:     &mcp.ToolCapabilities{},
				Resources: &mcp.ResourceCapabilities{},
				Prompts:   &mcp.PromptCapabilities{},
			}},
			want: listable{tools: true, resources: true, prompts: true},
		},
		{
			name: "the minimal surface declares no prompts",
			result: &mcp.InitializeResult{Capabilities: &mcp.ServerCapabilities{
				Tools:     &mcp.ToolCapabilities{},
				Resources: &mcp.ResourceCapabilities{},
			}},
			want: listable{tools: true, resources: true},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := declaredCapabilities(testCase.result); got != testCase.want {
				t.Errorf("declaredCapabilities() = %+v, want %+v", got, testCase.want)
			}
		})
	}
}

// TestCheckServedTools_TheSameSet_Passes checks the ordinary case: a session
// serving what the assemblers say it should is accepted.
func TestCheckServedTools_TheSameSet_Passes(t *testing.T) {
	expected := surfaceExpectation{
		tools:      []string{"gitlab_issue", "gitlab_project"},
		standalone: []string{"gitlab_discover_project"},
	}

	err := checkServedTools(SurfaceMeta, []string{"gitlab_discover_project", "gitlab_issue", "gitlab_project"}, expected)
	if err != nil {
		t.Fatalf("checkServedTools() = %v, want nil", err)
	}
}

// TestCheckServedTools_Differences_AreReportedBothWays checks that the report
// names what is missing and what is extra.
//
// Both halves matter and they mean different things: a tool the assemblers
// expect and the server did not register is a tool no test can reach, and one
// the server registered that the assemblers do not know about is a tool
// nothing in the catalog accounts for.
func TestCheckServedTools_Differences_AreReportedBothWays(t *testing.T) {
	expected := surfaceExpectation{tools: []string{"gitlab_issue", "gitlab_admin"}}

	err := checkServedTools(SurfaceMeta, []string{"gitlab_issue", "gitlab_surprise"}, expected)

	if err == nil {
		t.Fatal("checkServedTools() accepted two different sets")
	}
	for _, want := range []string{"gitlab_admin", "gitlab_surprise", "expected and not served", "served and not expected"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("the report does not mention %q:\n%v", want, err)
			}
		})
	}
}

// TestCheckServedTools_StandaloneNames_AreIgnoredOnBothSides checks that the
// tools registered outside the catalog are left out of the comparison whether
// they were served, expected, or both.
//
// Both sides, because the standalone tools come from
// RegisterMetaStandaloneTools on meta and individual alike rather than from
// either catalog: removing them from one side alone would make the filtering
// itself the difference. The actions behind them are accounted for by
// standaloneActions, which the tests below pin.
func TestCheckServedTools_StandaloneNames_AreIgnoredOnBothSides(t *testing.T) {
	expected := surfaceExpectation{
		tools:      []string{"gitlab_issue", "gitlab_discover_project"},
		standalone: []string{"gitlab_discover_project", "gitlab_interactive_issue_create"},
	}

	err := checkServedTools(SurfaceIndividual, []string{"gitlab_issue", "gitlab_interactive_issue_create"}, expected)
	if err != nil {
		t.Fatalf("checkServedTools() = %v, want the standalone names ignored on both sides", err)
	}
}

// TestCheckServedTools_ManyDifferences_AreTruncated checks that a session
// differing wholesale reports a count rather than a thousand names.
func TestCheckServedTools_ManyDifferences_AreTruncated(t *testing.T) {
	expected := surfaceExpectation{}
	served := make([]string, 0, missingDiffLimit*3)
	for i := range missingDiffLimit * 3 {
		served = append(served, "gitlab_tool_"+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}

	err := checkServedTools(SurfaceIndividual, served, expected)

	if err == nil {
		t.Fatal("checkServedTools() accepted a session serving tools nothing expected")
	}
	if want := fmt.Sprintf("(and %d more)", len(served)-missingDiffLimit); !strings.Contains(err.Error(), want) {
		t.Errorf("a difference of %d names was not truncated to the count %q:\n%v", len(served), want, err)
	}
}

// TestCheckServedTools_DifferenceAtTheLimit_IsNotTruncated is the boundary of
// the same rule: a difference of exactly the limit is listed whole, with no
// count of names it left out, because it left out none.
func TestCheckServedTools_DifferenceAtTheLimit_IsNotTruncated(t *testing.T) {
	served := make([]string, 0, missingDiffLimit)
	for i := range missingDiffLimit {
		served = append(served, fmt.Sprintf("gitlab_tool_%02d", i))
	}

	err := checkServedTools(SurfaceIndividual, served, surfaceExpectation{})

	if err == nil {
		t.Fatal("checkServedTools() accepted a session serving tools nothing expected")
	}
	if strings.Contains(err.Error(), "more)") {
		t.Errorf("a difference of exactly %d names was truncated:\n%v", missingDiffLimit, err)
	}
	if !strings.Contains(err.Error(), served[len(served)-1]) {
		t.Errorf("the last of the %d names is missing from the report:\n%v", missingDiffLimit, err)
	}
}

// TestPromptSpecOf_ArgumentsWithAHole_SplitAndTheHoleSkipped checks the split a sweep
// binds prompt arguments by, and that a nil entry in a listing is passed over
// rather than read.
func TestPromptSpecOf_ArgumentsWithAHole_SplitAndTheHoleSkipped(t *testing.T) {
	spec := promptSpecOf(&mcp.Prompt{Name: "summarize", Arguments: []*mcp.PromptArgument{
		nil,
		{Name: "project_id", Required: true},
		{Name: "since"},
	}})

	if spec.Name != "summarize" || !slices.Equal(spec.Required, []string{"project_id"}) || !slices.Equal(spec.Optional, []string{"since"}) {
		t.Errorf("promptSpecOf() = %+v, want project_id required and since optional", spec)
	}
}

// TestTemplateVariables_Templates_NamesEachVariableInOrder pins what a
// template variable is, for the completion sweep and the denominator alike: a
// braced name, the reserved "+" of a path variable dropped, in the order they
// appear, and nothing read past a brace that is never closed.
func TestTemplateVariables_Templates_NamesEachVariableInOrder(t *testing.T) {
	cases := []struct {
		template string
		want     []string
	}{
		{template: "gitlab://user/current"},
		{template: "gitlab://project/{project_id}", want: []string{"project_id"}},
		{template: "gitlab://project/{project_id}/mr/{merge_request_iid}/notes", want: []string{"project_id", "merge_request_iid"}},
		{template: "gitlab://project/{project_id}/file/{ref}/{+path}", want: []string{"project_id", "ref", "path"}},
		{template: "gitlab://x/{a}{b}", want: []string{"a", "b"}},
		{template: "gitlab://x/{a}/{unclosed", want: []string{"a"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.template, func(t *testing.T) {
			if got := TemplateVariables(testCase.template); !slices.Equal(got, testCase.want) {
				t.Errorf("TemplateVariables() = %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestCompletionReferences_PromptsAndTemplates_ListEveryArgumentOnce checks
// the completion denominator a session line carries: every argument of every
// prompt, required and optional alike, and every variable of every template,
// each spelled the way a completion call names its target, sorted and listed
// once however many listings name it.
func TestCompletionReferences_PromptsAndTemplates_ListEveryArgumentOnce(t *testing.T) {
	served := servedSets{
		promptSpecs: []PromptSpec{
			{Name: "summarize", Required: []string{"project_id"}, Optional: []string{"since"}},
			{Name: "triage", Optional: []string{"label"}},
			{Name: "status"},
		},
		templates: []string{
			"gitlab://project/{project_id}/file/{ref}/{+path}",
			"gitlab://tools/{id}",
			"gitlab://tools/{id}",
		},
		resources: []string{"gitlab://user/current"},
	}

	want := []string{
		completionCallTarget("gitlab://project/{project_id}/file/{ref}/{+path}", "path"),
		completionCallTarget("gitlab://project/{project_id}/file/{ref}/{+path}", "project_id"),
		completionCallTarget("gitlab://project/{project_id}/file/{ref}/{+path}", "ref"),
		completionCallTarget("gitlab://tools/{id}", "id"),
		completionCallTarget("summarize", "project_id"),
		completionCallTarget("summarize", "since"),
		completionCallTarget("triage", "label"),
	}
	if got := completionReferences(served); !slices.Equal(got, want) {
		t.Errorf("completionReferences() =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	if got := completionReferences(servedSets{}); len(got) != 0 {
		t.Errorf("completionReferences() of a session serving nothing = %q, want none", got)
	}
}

// TestActionIDSet_IsTheExcludedActionsASessionDeclinesUnnamed checks the set
// a session keeps of the actions the operator excluded by name: every ID once,
// nothing for no list, and the lookup [Withheld] asks it, which accepts the
// meta surface's enum refusal for those actions alone (issue 1282).
func TestActionIDSet_IsTheExcludedActionsASessionDeclinesUnnamed(t *testing.T) {
	if got := actionIDSet(nil); got != nil {
		t.Errorf("actionIDSet(nil) = %v, want nil", got)
	}
	set := actionIDSet([]string{"issue.list", "issue.create", "issue.list"})
	if len(set) != 2 {
		t.Errorf("actionIDSet() = %v, want two IDs", set)
	}
	s := &Session{conn: &sessionConn{served: servedSets{excluded: set}}}
	for id, want := range map[ActionID]bool{"issue.list": true, "issue.create": true, "issue.get": false} {
		t.Run(string(id), func(t *testing.T) {
			if got := s.excludedByName(id); got != want {
				t.Errorf("excludedByName(%s) = %t, want %t", id, got, want)
			}
		})
	}
}

// TestDifference_ReportsOnlyWhatIsMissingAndDeduplicates pins the set helper
// the report is built on.
func TestDifference_ReportsOnlyWhatIsMissingAndDeduplicates(t *testing.T) {
	cases := []struct {
		name string
		a    []string
		b    []string
		want []string
	}{
		{name: "nothing missing", a: []string{"one", "two"}, b: []string{"two", "one"}, want: nil},
		{name: "one missing", a: []string{"one", "two"}, b: []string{"one"}, want: []string{"two"}},
		{name: "duplicates collapse", a: []string{"two", "two"}, b: []string{"one"}, want: []string{"two"}},
		{name: "empty b", a: []string{"one"}, b: nil, want: []string{"one"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := difference(testCase.a, testCase.b); !slices.Equal(got, testCase.want) {
				t.Errorf("difference(%v, %v) = %v, want %v", testCase.a, testCase.b, got, testCase.want)
			}
		})
	}
}

// TestExpectedSurface_EachSurface_NamesWhatItRegisters checks the three
// assembler calls against what each surface actually registers.
//
// The dynamic surface registers two tools whatever the catalog holds, the meta
// surface one per group, and the individual surface one per action that
// declares a name. Getting any of those wrong would make every session of that
// surface abort with a difference that is the harness's own.
func TestExpectedSurface_EachSurface_NamesWhatItRegisters(t *testing.T) {
	inst := stubInstance(t)

	cases := []struct {
		name    string
		surface Surface
		check   func(*testing.T, surfaceExpectation)
	}{
		{
			name:    "dynamic",
			surface: SurfaceDynamic,
			check: func(t *testing.T, expected surfaceExpectation) {
				t.Helper()
				if len(expected.tools) != 2 {
					t.Errorf("the dynamic surface expects %v, want the two find and execute tools", expected.tools)
				}
				if _, found := expected.actions["issue.list"]; !found {
					t.Error("the dynamic catalog does not carry issue.list")
				}
			},
		},
		{
			name:    "meta",
			surface: SurfaceMeta,
			check: func(t *testing.T, expected surfaceExpectation) {
				t.Helper()
				if !slices.Contains(expected.tools, "gitlab_issue") {
					t.Errorf("the meta surface does not expect gitlab_issue: %v", expected.tools)
				}
				if slices.Contains(expected.tools, "gitlab_issue_list") {
					t.Error("the meta surface expects an individual tool name")
				}
				assertServesTheStandaloneActions(t, expected)
			},
		},
		{
			name:    "individual",
			surface: SurfaceIndividual,
			check: func(t *testing.T, expected surfaceExpectation) {
				t.Helper()
				if !slices.Contains(expected.tools, "gitlab_issue_list") {
					t.Error("the individual surface does not expect gitlab_issue_list")
				}
				if _, found := expected.actions["server.health_check"]; found {
					t.Error("the individual surface expects server.health_check, which declares no individual tool")
				}
				if _, found := expected.actions["repository.file_history"]; found {
					t.Error("the individual surface expects repository.file_history, whose tool name repository.commit_list owns")
				}
				assertServesTheStandaloneActions(t, expected)
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := ServerConfig{Surface: testCase.surface}.normalized()
			expected, err := expectedSurface(inst, cfg.Surface, serverConfigFor(inst, cfg, inst.credential()), inst.credential().authority)
			if err != nil {
				t.Fatalf("expectedSurface(%s): %v", testCase.surface, err)
			}
			testCase.check(t, expected)
		})
	}
}

// TestIndividualRegistrations_ReadOnlyMode_KeepsOnlyTheReads checks the step
// the individual surface takes after its catalog is built.
//
// Read-only mode is applied there by removing registered tools whose
// annotation says they write, rather than by filtering the catalog as the
// other two surfaces do. An expectation that skipped it would name every write
// tool the server removed, and every read-only session would abort.
func TestIndividualRegistrations_ReadOnlyMode_KeepsOnlyTheReads(t *testing.T) {
	inst := stubInstance(t)
	serverCfg := serverConfigFor(inst, ServerConfig{Surface: SurfaceIndividual, Mode: ModeReadOnly}.normalized(), inst.credential())
	catalog, _, err := gitlabtools.SharedIndividualCatalog(inst.client, serverCfg)
	if err != nil {
		t.Fatalf("assembling the individual catalog: %v", err)
	}

	all, _ := individualRegistrations(catalog, false)
	reads, readActions := individualRegistrations(catalog, true)

	if len(reads) >= len(all) {
		t.Fatalf("read-only mode kept %d of %d individual tools, want fewer", len(reads), len(all))
	}
	if !slices.Contains(reads, "gitlab_issue_list") {
		t.Error("read-only mode removed gitlab_issue_list, which reads")
	}
	if slices.Contains(reads, "gitlab_project_delete") {
		t.Error("read-only mode kept gitlab_project_delete, which writes")
	}
	if _, found := readActions["project.delete"]; found {
		t.Error("the read-only action set carries project.delete")
	}
}

// TestServerConfigFor_ReadAPICredential_NarrowsTheSurface checks that the
// expectation is built through the same narrowing the binary applies.
//
// A token carrying read_api and not api is served what read_api reaches
// whatever the deployment asked for, and the operator's read-only switch is
// left as the session asked for it. An expectation built without that call
// would name every tool GitLab refuses read_api, and every session using such
// a credential would abort with a difference that is not the server's.
func TestServerConfigFor_ReadAPICredential_NarrowsTheSurface(t *testing.T) {
	inst := stubInstance(t)

	cases := []struct {
		name     string
		scopes   []string
		narrowed bool
	}{
		{name: "read_api only", scopes: []string{"read_api"}, narrowed: true},
		{name: "api", scopes: []string{"api"}, narrowed: false},
		{name: "undetected", scopes: nil, narrowed: false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			serverCfg := serverConfigFor(inst, ServerConfig{}.normalized(), credentialFacts{scopes: testCase.scopes, tier: inst.facts.Tier})
			if serverCfg.ReadAPIOnly != testCase.narrowed || serverCfg.ReadOnly {
				t.Errorf("ReadAPIOnly = %t and ReadOnly = %t, want %t and false for scopes %v",
					serverCfg.ReadAPIOnly, serverCfg.ReadOnly, testCase.narrowed, testCase.scopes)
			}
		})
	}
}

// TestExpectedSurface_TheBuild_DecidesTheFreeActions checks that what the
// harness expects of a Free session follows the build of the instance, on every
// surface: an action only an Enterprise Edition build has is expected there and
// not on Community Edition, and is spelled on both, so that [Withheld] can send
// it to the instance that does not have it.
func TestExpectedSurface_TheBuild_DecidesTheFreeActions(t *testing.T) {
	const id ActionID = "release.evidence_create"
	inst := stubInstance(t)
	for _, surface := range AllSurfaces() {
		for build, want := range map[edition.Build]bool{edition.BuildEnterprise: true, edition.BuildCommunity: false, edition.BuildUnknown: false} {
			t.Run(string(surface)+"/"+build.String(), func(t *testing.T) {
				cfg := serverConfigFor(inst, ServerConfig{Surface: surface}.normalized(), credentialFacts{scopes: []string{"api"}, build: build})
				expectation, err := expectedSurface(inst, surface, cfg, nil)
				if err != nil {
					t.Fatalf("expectedSurface() error = %v", err)
				}
				if _, served := expectation.actions[id]; served != want {
					t.Errorf("a Free session on the build %s is expected to serve %s = %t, want %t", build, id, served, want)
				}
			})
		}
	}
	projected, err := newProjection(edition.Free, false)
	if err != nil {
		t.Fatalf("newProjection() error = %v", err)
	}
	if _, known := projected.lookup(id); !known {
		t.Errorf("the projection of a Free instance cannot spell %s", id)
	}
}

// TestServerConfigFor_CredentialTier_DecidesTheCatalog checks that the tier
// the expectation is built at is the credential's and not the run's: a token
// that could read no license is served the Free catalog on a licensed
// instance, and the expectation for it must name the Free groups only.
func TestServerConfigFor_CredentialTier_DecidesTheCatalog(t *testing.T) {
	inst := stubInstance(t)
	inst.facts.Tier, inst.facts.Build = edition.Ultimate, edition.BuildEnterprise

	licensed := serverConfigFor(inst, ServerConfig{Surface: SurfaceMeta}.normalized(), inst.credential())
	unlicensed := serverConfigFor(inst, ServerConfig{Surface: SurfaceMeta}.normalized(), credentialFacts{tier: edition.Free, build: edition.BuildEnterprise})

	if licensed.Tier != edition.Ultimate || unlicensed.Tier != edition.Free {
		t.Fatalf("tiers = %s and %s, want the credential's: ultimate and free", licensed.Tier, unlicensed.Tier)
	}
	withLicense, err := expectedSurface(inst, SurfaceMeta, licensed, nil)
	if err != nil {
		t.Fatalf("expectedSurface(ultimate): %v", err)
	}
	withoutLicense, err := expectedSurface(inst, SurfaceMeta, unlicensed, nil)
	if err != nil {
		t.Fatalf("expectedSurface(free): %v", err)
	}
	if len(withoutLicense.tools) >= len(withLicense.tools) {
		t.Errorf("the Free expectation names %d groups and the Ultimate one %d, and Free is a subset",
			len(withoutLicense.tools), len(withLicense.tools))
	}
	if slices.Contains(withoutLicense.tools, "gitlab_vulnerability") {
		t.Error("the Free expectation names gitlab_vulnerability, a licensed group")
	}
}

// TestServerConfigFor_CarriesTheShapeTheBinaryBuilt checks the mapping from a
// harness configuration to the server configuration the assemblers take.
func TestServerConfigFor_CarriesTheShapeTheBinaryBuilt(t *testing.T) {
	inst := stubInstance(t)

	serverCfg := serverConfigFor(inst, ServerConfig{
		Surface:      SurfaceMeta,
		Mode:         ModeSafe,
		Capabilities: CapabilitiesMinimal,
		ExcludeTools: []string{"gitlab_issue"},
	}.normalized(), credentialFacts{scopes: []string{"api"}, tier: inst.facts.Tier})

	cases := []struct {
		name string
		got  any
		want any
	}{
		{name: "surface", got: serverCfg.ToolSurface, want: config.ToolSurfaceMeta},
		{name: "capabilities", got: serverCfg.CapabilitySurface, want: config.CapabilitySurfaceMinimal},
		{name: "safe mode", got: serverCfg.SafeMode, want: true},
		{name: "read-only", got: serverCfg.ReadOnly, want: false},
		{name: "tier", got: serverCfg.Tier, want: inst.facts.Tier},
		{name: "instance", got: serverCfg.GitLabURL, want: inst.facts.URL},
		{name: "exclusions", got: strings.Join(serverCfg.ExcludeTools, ","), want: "gitlab_issue"},
		// Normalization has already turned the session's empty value into the
		// binary's own default, so what the expectation is built from and what
		// the child serves are the same word.
		{name: "schema mode", got: serverCfg.MetaParamSchema, want: config.DefaultMetaParamSchema},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if testCase.got != testCase.want {
				t.Errorf("%s = %v, want %v", testCase.name, testCase.got, testCase.want)
			}
		})
	}
}

// TestServerConfigFor_PinnedSchemaMode_ReachesTheAssemblers checks that a
// session asking for a schema mode is answered with one.
//
// It was the default outright until a model was the reader of these schemas,
// and the expectation the served-set check compares is built from this same
// configuration: a harness that kept passing the default while the child
// served compact would compare the right names against the wrong surface, and
// the names are all that check compares, so nothing would have said so.
func TestServerConfigFor_PinnedSchemaMode_ReachesTheAssemblers(t *testing.T) {
	inst := stubInstance(t)

	serverCfg := serverConfigFor(inst,
		ServerConfig{Surface: SurfaceMeta, MetaParamSchema: MetaParamSchemaCompact}.normalized(),
		credentialFacts{scopes: []string{"api"}, tier: inst.facts.Tier})

	if serverCfg.MetaParamSchema != config.MetaParamSchemaCompact {
		t.Errorf("MetaParamSchema = %q, want %q", serverCfg.MetaParamSchema, config.MetaParamSchemaCompact)
	}
}

// TestStandaloneToolNames_AreTheOnesRegisteredOutsideTheCatalog pins the list
// the comparison ignores, so a tool moving into the catalog is noticed here
// rather than as an unexplained difference in every session.
func TestStandaloneToolNames_AreTheOnesRegisteredOutsideTheCatalog(t *testing.T) {
	client := gitlabclient.NewUnboundClient("https://gitlab.invalid")

	names := standaloneToolNames(client)

	if len(names) == 0 {
		t.Fatal("no standalone tools were named, and the binary registers several")
	}
	if !slices.Contains(names, "gitlab_discover_project") {
		t.Errorf("gitlab_discover_project is not among the standalone tools: %v", names)
	}
	if !slices.IsSorted(names) {
		t.Errorf("the standalone names are not sorted: %v", names)
	}
}

// standaloneActionIDs are the five standalone utilities the binary registers,
// sorted.
var standaloneActionIDs = []ActionID{
	"discover_project.resolve",
	"interactive.issue_create",
	"interactive.mr_create",
	"interactive.project_create",
	"interactive.release_create",
}

// assertServesTheStandaloneActions checks that a meta or individual
// expectation serves every standalone utility, which neither catalog names and
// both surfaces register.
func assertServesTheStandaloneActions(t *testing.T, expected surfaceExpectation) {
	t.Helper()
	for _, id := range standaloneActionIDs {
		t.Run(string(id), func(t *testing.T) {
			if _, found := expected.actions[id]; !found {
				t.Errorf("the expectation does not serve %s, which the surface registers as a tool of its own", id)
			}
		})
	}
}

// TestStandaloneActions_EachConfiguration_FollowTheVisibilityPass replays, one configuration at a
// time, what the binary's visibility pass leaves of the standalone tools on
// the meta and individual surfaces.
//
// The group name and the canonical ID are the cases worth reading. Until
// issue 911 the pass on these two surfaces matched registered names exactly,
// so both removed nothing here while the dynamic surface honored the group
// name, and the harness followed the binary. Both now remove what they name
// on every surface, by the catalog's own rule. These cases pin the answers
// that rule's resolver gives, as the harness receives them, so they fail if
// the resolver or the harness's use of it changes. They cannot see the
// visibility pass drift away from the resolver: that is held by the
// toolvisibility TestApply_ExcludeTools_* tests and by cmd/server's
// TestCreateServer_StandaloneUtilities_ExcludedByEveryNameOnEverySurface.
func TestStandaloneActions_EachConfiguration_FollowTheVisibilityPass(t *testing.T) {
	made := freeProjection(t)
	everything := standaloneActionIDs

	cases := []struct {
		name      string
		serverCfg config.ServerConfig
		want      []ActionID
	}{
		{name: "default", serverCfg: config.ServerConfig{}, want: everything},
		{name: "safe mode previews and removes nothing", serverCfg: config.ServerConfig{SafeMode: true}, want: everything},
		{
			name: "read-only keeps the one that reads", serverCfg: config.ServerConfig{ReadOnly: true},
			want: []ActionID{"discover_project.resolve"},
		},
		{
			name: "a read_api token keeps the one GitLab serves it", serverCfg: config.ServerConfig{ReadAPIOnly: true},
			want: []ActionID{"discover_project.resolve"},
		},
		{
			name: "an excluded tool name goes", serverCfg: config.ServerConfig{ExcludeTools: []string{"gitlab_interactive_mr_create"}},
			want: []ActionID{"discover_project.resolve", "interactive.issue_create", "interactive.project_create", "interactive.release_create"},
		},
		{
			name: "the group name removes every guided flow", serverCfg: config.ServerConfig{ExcludeTools: []string{"gitlab_interactive"}},
			want: []ActionID{"discover_project.resolve"},
		},
		{
			name: "the canonical id removes the one flow it names", serverCfg: config.ServerConfig{ExcludeTools: []string{"interactive.mr_create"}},
			want: []ActionID{"discover_project.resolve", "interactive.issue_create", "interactive.project_create", "interactive.release_create"},
		},
		{
			name: "the discovery id removes discovery", serverCfg: config.ServerConfig{ExcludeTools: []string{"discover_project.resolve"}},
			want: []ActionID{"interactive.issue_create", "interactive.mr_create", "interactive.project_create", "interactive.release_create"},
		},
		{
			name: "an entry naming nothing removes nothing", serverCfg: config.ServerConfig{ExcludeTools: []string{"gitlab_interactive_issue"}},
			want: everything,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := slices.Sorted(maps.Keys(standaloneActions(made, &testCase.serverCfg)))
			if !slices.Equal(got, testCase.want) {
				t.Errorf("standaloneActions() = %v, want %v", got, testCase.want)
			}
		})
	}
}

// TestListedFor_FineGrainedPhaseB_ServesCallsTheListingLeavesOut checks the
// two action sets a session is held to. A credential with no authority is
// listed and served the same actions. A fine-grained token in phase B whose
// grant reaches nothing is listed only what its grant reaches, while its call
// guard still serves the actions GitLab answers on a public project or group,
// so a session can be sent such a call even though no listing shows it; and an
// action no fine-grained token reaches is in neither set.
func TestListedFor_FineGrainedPhaseB_ServesCallsTheListingLeavesOut(t *testing.T) {
	table := actiongrants.Table()
	every := func() map[ActionID]struct{} {
		actions := make(map[ActionID]struct{}, len(table.Actions))
		for i := range table.Actions {
			actions[ActionID(table.Actions[i].ID)] = struct{}{}
		}
		return actions
	}

	classic := listedFor(surfaceExpectation{actions: every()}, nil, nil)
	if !maps.Equal(classic.actions, classic.callable) || len(classic.callable) != len(table.Actions) {
		t.Errorf("with no authority: %d listed and %d served, want both %d", len(classic.actions), len(classic.callable), len(table.Actions))
	}

	authority := finegrained.Judge(table, finegrained.Reading{Grant: finegrained.Grant{}, Version: table.Version})
	if authority.Phase() != finegrained.PhaseGranted {
		t.Fatalf("an empty grant at the recorded release is phase %v, want B", authority.Phase())
	}
	got := listedFor(surfaceExpectation{actions: every()}, authority, nil)
	servedOnly := 0
	for id := range got.callable {
		decision := authority.Decide(string(id))
		if !decision.Callable {
			t.Errorf("%s is served though the call guard refuses it", id)
		}
		if _, listed := got.actions[id]; !listed {
			servedOnly++
		}
	}
	for id := range got.actions {
		if _, served := got.callable[id]; !served || !authority.Lists(string(id)) {
			t.Errorf("%s is listed but not served, or listed though the authority leaves it out", id)
		}
	}
	if servedOnly == 0 {
		t.Error("no action is served without being listed, so the call guard's public reads are not in the served set")
	}
	for i := range table.Actions {
		if row := &table.Actions[i]; row.Denied != nil {
			if _, served := got.callable[ActionID(row.ID)]; served {
				t.Errorf("%s is denied to every fine-grained token and still served", row.ID)
			}
		}
	}
}

// TestExpectedSurface_AssemblerThatFails_StopsTheExpectation checks that each
// surface's expectation is refused, naming the catalog, when the assembler it
// is read from cannot build one, and that a surface nothing serves is refused
// too. A session built on an empty expectation would refuse every call as not
// served, which reads as a server that registered nothing.
func TestExpectedSurface_AssemblerThatFails_StopsTheExpectation(t *testing.T) {
	inst := stubInstance(t)
	cause := errors.New("the catalog would not assemble")
	failing := func(*gitlabclient.Client, *config.ServerConfig) (*actioncatalog.Catalog, gitlabtools.WithheldActions, error) {
		return nil, gitlabtools.WithheldActions{}, cause
	}
	previousDynamic, previousMeta, previousIndividual := assembleDynamicCatalog, assembleMetaCatalog, assembleIndividualCatalog
	t.Cleanup(func() {
		assembleDynamicCatalog, assembleMetaCatalog, assembleIndividualCatalog = previousDynamic, previousMeta, previousIndividual
	})
	assembleDynamicCatalog = failing
	assembleMetaCatalog = failing
	assembleIndividualCatalog = func(*gitlabclient.Client, *config.ServerConfig) (*actioncatalog.Catalog, []string, error) {
		return nil, nil, cause
	}

	for _, surface := range AllSurfaces() {
		t.Run(string(surface), func(t *testing.T) {
			serverCfg := serverConfigFor(inst, ServerConfig{Surface: surface}.normalized(), inst.credential())

			_, err := expectedSurface(inst, surface, serverCfg, nil)

			if !errors.Is(err, cause) {
				t.Fatalf("expectedSurface(%s) error = %v, want the assembler's own", surface, err)
			}
			if want := "assemble the " + string(surface) + " catalog"; !strings.Contains(err.Error(), want) {
				t.Errorf("the error %q does not say %q", err, want)
			}
		})
	}

	t.Run("a surface nothing serves", func(t *testing.T) {
		_, err := expectedSurface(inst, Surface("carrier pigeon"), &config.ServerConfig{}, nil)
		if err == nil || !strings.Contains(err.Error(), "unknown tool surface") {
			t.Errorf("expectedSurface(unknown) error = %v, want the surface refused by name", err)
		}
	})
}

// TestExpectedSurface_ProjectionThatCannotBeBuilt_FailsTheExpectation checks
// that a meta or individual expectation whose standalone half cannot be read
// is refused rather than returned without it: a session built on the rest
// would refuse every standalone call as not served, which reads as a server
// that forgot to register them.
//
// The failure is planted under a key no other test of this package builds,
// Premium on GitLab.com, and put back when the test ends.
func TestExpectedSurface_ProjectionThatCannotBeBuilt_FailsTheExpectation(t *testing.T) {
	key := projectionKey{tier: edition.Premium, dotcom: true}
	failing := &projectionEntry{err: errors.New("the projection would not build")}
	failing.once.Do(func() {})
	previous, hadPrevious := projections.Swap(key, failing)
	t.Cleanup(func() {
		if hadPrevious {
			projections.Store(key, previous)
			return
		}
		projections.Delete(key)
	})

	inst := &instance{
		client: gitlabclient.NewUnboundClient("https://" + gitlabclient.GitLabDotComHost),
		facts:  runtimeFacts{URL: "https://" + gitlabclient.GitLabDotComHost, Tier: edition.Premium},
	}
	for _, surface := range []Surface{SurfaceMeta, SurfaceIndividual} {
		t.Run(string(surface), func(t *testing.T) {
			serverCfg := serverConfigFor(inst, ServerConfig{Surface: surface}.normalized(), inst.credential())

			_, err := expectedSurface(inst, surface, serverCfg, nil)

			if !errors.Is(err, failing.err) {
				t.Fatalf("expectedSurface(%s) error = %v, want the projection's own", surface, err)
			}
			if !strings.Contains(err.Error(), "standalone") {
				t.Errorf("the error %q does not say which half of the expectation failed", err)
			}
		})
	}
}
