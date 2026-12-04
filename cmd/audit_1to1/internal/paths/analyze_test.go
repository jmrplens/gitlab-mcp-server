// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"encoding/json"
	"errors"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/structs"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/actionrequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/graphqldocs"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/requestinventory"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/freshness"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/e2ecalls"
	_ "github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/serialtypecheck" // serial type-checking under -race, golang/go#81122
)

// stubInputs replaces the four inputs with fixtures, so a case can describe a
// tree rather than wait for one: the committed inventory, the catalog compiled
// into the binary, the type-checked read of every GraphQL document, and the
// documentation comparison, which would otherwise ask a planted root for an
// oracle and a live record it does not hold.
func stubInputs(t *testing.T, rows []requestinventory.Row, actions []requestinventory.Action, documents graphqldocs.Result) {
	t.Helper()
	inventory, catalog, graphQL, endpoints := readInventory, catalogActions, auditGraphQL, auditEndpoints
	t.Cleanup(func() {
		readInventory, catalogActions, auditGraphQL, auditEndpoints = inventory, catalog, graphQL, endpoints
	})
	readInventory = func(string) (requestinventory.Inventory, error) {
		return requestinventory.Inventory{Note: "fixture", Requests: rows}, nil
	}
	catalogActions = func() ([]requestinventory.Action, error) { return actions, nil }
	auditGraphQL = func(graphqldocs.Options) (graphqldocs.Result, error) { return documents, nil }
	auditEndpoints = func(string, []requestinventory.Row) (EndpointCheck, error) {
		return EndpointCheck{Ran: true}, nil
	}
}

// withPlantedTables empties the declaration tables that read a live record,
// for a case that plants one: every entry of the real tables is about the real
// tree, and against a planted record each would be stale and fail the run for
// a reason the case is not about.
func withPlantedTables(t *testing.T) {
	t.Helper()
	stubTypeGrainInputs(t, structs.Pairings{}, nil, nil)
	withPaginationDeclarations(t, nil)
	withKeysetDeclarations(t, nil)
}

// oneRow is an inventory with one recorded request in it, which is enough for
// every case that is not about the inventory.
var oneRow = []requestinventory.Row{
	{Package: "internal/tools/issues", Kind: requestinventory.KindREST, Method: "GET", Path: "/projects/:id/issues"},
}

// repoRoot walks up from the test's working directory to the module root, so
// the one case that audits this repository can name it.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("working directory: %v", err)
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no go.mod above %s", dir)
		}
		dir = parent
	}
}

// decode reads a report back out of the JSON Run produced.
func decode(t *testing.T, content []byte) Report {
	t.Helper()
	var report Report
	if err := json.Unmarshal(content, &report); err != nil {
		t.Fatalf("the report is not JSON: %v\n%s", err, content)
	}
	return report
}

// TestRun_ACleanTree_PassesTheGateAndCountsWhatItSaw verifies the passing
// shape: no finding, and a summary that says how much of the catalog the
// recording could see rather than only that nothing failed.
func TestRun_ACleanTree_PassesTheGateAndCountsWhatItSaw(t *testing.T) {
	root := t.TempDir()
	makeToolsPackage(t, root, "issues")
	withDeclarations(t, map[string]silentOwnerDeclaration{})
	stubInputs(t, oneRow,
		[]requestinventory.Action{{ID: "issue.list", Owner: "issues"}},
		graphqldocs.Result{Documents: []graphqldocs.Document{{Name: "query"}}})

	content, clean, err := Run(root, Options{})
	if err != nil {
		t.Fatalf("Run() error = %v, want nil", err)
	}
	if !clean {
		t.Errorf("Run() reported findings on a clean tree:\n%s", content)
	}
	if !strings.HasSuffix(string(content), "\n") {
		t.Error("the report does not end in a newline")
	}
	report := decode(t, content)
	if report.Summary.CatalogActions != 1 || report.Summary.ActionsObserved != 1 || report.Summary.GraphQLDocuments != 1 {
		t.Errorf("summary = %+v, want the one action observed and the one document read", report.Summary)
	}
	if report.Inventory != requestinventory.Path {
		t.Errorf("report names the inventory %q, want %q", report.Inventory, requestinventory.Path)
	}
	if report.Endpoints.Ran {
		t.Error("the documentation comparison ran without being asked for")
	}
}

// TestRun_TheFourFindings_FailTheGate verifies what R-PATH gates on, one
// finding at a time, since a gate that fails for the wrong reason is as bad as
// one that does not fail.
func TestRun_TheFourFindings_FailTheGate(t *testing.T) {
	cases := []struct {
		name     string
		arrange  func(t *testing.T, root string)
		wantJSON string
	}{
		{
			name: "a package that recorded nothing and declared nothing",
			arrange: func(t *testing.T, root string) {
				t.Helper()
				makeToolsPackage(t, root, "forgotten")
				withDeclarations(t, map[string]silentOwnerDeclaration{})
				stubInputs(t, oneRow, []requestinventory.Action{{ID: "widget.list", Owner: "forgotten"}}, graphqldocs.Result{})
			},
			wantJSON: `"undeclared_silent_packages": 1`,
		},
		{
			name: "a document the schema refuses",
			arrange: func(t *testing.T, root string) {
				t.Helper()
				makeToolsPackage(t, root, "issues")
				withDeclarations(t, map[string]silentOwnerDeclaration{})
				stubInputs(t, oneRow, []requestinventory.Action{{ID: "issue.list", Owner: "issues"}}, graphqldocs.Result{
					Documents: []graphqldocs.Document{{Name: "listVulnerabilities"}},
					Refusals: []graphqldocs.Refusal{{
						Document: graphqldocs.Document{Package: "internal/tools/vulnerabilities", Name: "listVulnerabilities", Position: token.Position{Filename: "v.go", Line: 12}},
						Reasons:  []string{`Cannot query field "hasSolutions"`},
					}},
				})
			},
			wantJSON: `"graphql_refused": 1`,
		},
		{
			name: "a declaration that no longer holds",
			arrange: func(t *testing.T, root string) {
				t.Helper()
				makeToolsPackage(t, root, "issues")
				withDeclarations(t, map[string]silentOwnerDeclaration{
					"retired": {Category: categoryRecordedElsewhere, Reason: "recorded a request since"},
				})
				stubInputs(t, oneRow, []requestinventory.Action{{ID: "issue.list", Owner: "issues"}}, graphqldocs.Result{})
			},
			wantJSON: `"stale_declarations": 1`,
		},
		{
			// An owner that names no package under internal/tools is a hole
			// this gate can never fail on any other way: nothing could have
			// recorded a request for those actions, so the silence check has
			// nothing to say about them and no declaration excuses them.
			name: "an action whose owner names no package",
			arrange: func(t *testing.T, root string) {
				t.Helper()
				makeToolsPackage(t, root, "issues")
				withDeclarations(t, map[string]silentOwnerDeclaration{})
				stubInputs(t, oneRow, []requestinventory.Action{
					{ID: "issue.list", Owner: "issues"},
					{ID: "ghost.list", Owner: "nowhere"},
				}, graphqldocs.Result{})
			},
			wantJSON: `"actions_unmapped": 1`,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			root := t.TempDir()
			testCase.arrange(t, root)

			content, clean, err := Run(root, Options{})
			if err != nil {
				t.Fatalf("Run() error = %v, want the finding in the report", err)
			}
			if clean {
				t.Errorf("Run() reported clean:\n%s", content)
			}
			if !strings.Contains(string(content), testCase.wantJSON) {
				t.Errorf("the report does not carry %s:\n%s", testCase.wantJSON, content)
			}
		})
	}
}

// TestRun_TheRefusedDocument_IsNamedWhereAReaderCanOpenIt verifies that a
// refusal carries what a person needs to act on it, since a count of refused
// documents is not something anybody can fix.
func TestRun_TheRefusedDocument_IsNamedWhereAReaderCanOpenIt(t *testing.T) {
	root := t.TempDir()
	makeToolsPackage(t, root, "issues")
	withDeclarations(t, map[string]silentOwnerDeclaration{})
	stubInputs(t, oneRow, []requestinventory.Action{{ID: "issue.list", Owner: "issues"}}, graphqldocs.Result{
		Documents: []graphqldocs.Document{{Name: "listVulnerabilities"}},
		Refusals: []graphqldocs.Refusal{{
			Document: graphqldocs.Document{Package: "internal/tools/vulnerabilities", Position: token.Position{Filename: "v.go", Line: 12}},
			Reasons:  []string{"first", "second"},
		}},
	})

	content, _, err := Run(root, Options{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	report := decode(t, content)
	if len(report.GraphQLRefusals) != 1 {
		t.Fatalf("refusals = %+v, want one", report.GraphQLRefusals)
	}
	refusal := report.GraphQLRefusals[0]
	if refusal.Package != "internal/tools/vulnerabilities" || refusal.Document != "an inline document" || !strings.Contains(refusal.Position, "v.go:12") {
		t.Errorf("refusal = %+v, want the package, the label and the position", refusal)
	}
	if len(refusal.Reasons) != 2 {
		t.Errorf("reasons = %v, want every objection under the document", refusal.Reasons)
	}
}

// TestRun_GapsOnly_KeepsTheWorkAndDropsTheContext verifies the flag every scope
// carries: a declared silence is context, and a work list that carries it is a
// work list nobody reads.
//
// An unmapped owner stays, because it is work: the catalog names a package
// that is not one, so the recording could never have covered those actions.
// It used to be filtered out here while the gate ignored it too, which made
// forgetting to name an owner the one way to leave the gate with nothing to
// say.
func TestRun_GapsOnly_KeepsTheWorkAndDropsTheContext(t *testing.T) {
	root := t.TempDir()
	makeToolsPackage(t, root, "declared")
	makeToolsPackage(t, root, "forgotten")
	withDeclarations(t, map[string]silentOwnerDeclaration{
		"declared": {Category: categoryRecordedElsewhere, Reason: "these handlers live in another package altogether"},
	})
	stubInputs(t, oneRow, []requestinventory.Action{
		{ID: "a.list", Owner: "declared"},
		{ID: "b.list", Owner: "forgotten"},
		{ID: "c.list", Owner: "nowhere"},
	}, graphqldocs.Result{})

	full, _, err := Run(root, Options{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	gaps, _, err := Run(root, Options{GapsOnly: true})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if len(decode(t, full).SilentOwners) != 3 {
		t.Errorf("the full report lists %+v, want all three owners", decode(t, full).SilentOwners)
	}
	owners := decode(t, gaps).SilentOwners
	if len(owners) != 2 || owners[0].Package != "forgotten" || owners[1].Package != "nowhere" {
		t.Errorf("the gaps-only report lists %+v, want the undeclared and the unmapped owner", owners)
	}
	t.Run("the summary still counts everything", func(t *testing.T) {
		if decode(t, gaps).Summary.ActionsSilent != 2 {
			t.Errorf("summary = %+v, want the counts unchanged by the filter", decode(t, gaps).Summary)
		}
	})
}

// TestRun_GapsOnly_KeepsTheKeysetWorkAndDropsItsDeclaredFindings verifies the
// flag on the keyset half of R-PAGE: a list a route declaration answers is
// context, so -gaps-only leaves it out while the full report keeps it, and the
// summary counts the half's findings by problem either way.
func TestRun_GapsOnly_KeepsTheKeysetWorkAndDropsItsDeclaredFindings(t *testing.T) {
	withPaginationDeclarations(t, nil)
	withKeysetDeclarations(t, []keysetRouteDeclaration{{
		Route: "GET /projects/:id/anonymous", Category: categoryKeysetNotFollowable, Reason: "only a signed-out caller reaches it",
	}})
	withDeclarations(t, map[string]silentOwnerDeclaration{})
	root := recordIn(t, map[string]response{
		"GET /projects/:id/anonymous": cursorRoute,
		"GET /projects/:id/things":    {Params: []string{"id", "page", "per_page"}},
	})
	makeToolsPackage(t, root, "things")
	writeActionRequests(t, root, []actionrequests.RecordAction{
		sending("thing.list", "things.List", "GET /projects/:id/things"),
		sending("thing.search", "things.Search", "GET /projects/:id/anonymous"),
	})
	stubInputs(t, []requestinventory.Row{
		{Package: "internal/tools/things", Kind: requestinventory.KindREST, Method: "GET", Path: "/projects/:project_id/things"},
	}, []requestinventory.Action{
		listAction("thing.list", "things", reflect.TypeFor[fixturePaginatedListOutput](), withPageToken),
		listAction("thing.search", "things", reflect.TypeFor[fixturePaginatedListOutput](), withoutPageToken),
	}, graphqldocs.Result{})

	full, _, err := Run(root, Options{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	gaps, _, err := Run(root, Options{GapsOnly: true})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if got := decode(t, full).Pagination.Keyset.Findings; len(got) != 2 {
		t.Errorf("the full report lists %+v, want the offset finding and the declared list", got)
	}
	kept := decode(t, gaps).Pagination.Keyset.Findings
	if len(kept) != 1 || kept[0].Action != "thing.list" || kept[0].Problem != keysetOnOffsetRoute {
		t.Errorf("the gaps-only report lists %+v, want the one finding no declaration answers", kept)
	}
	t.Run("the summary counts the half by problem", func(t *testing.T) {
		summary := decode(t, gaps).Summary
		got := []int{
			summary.PageTokenActions, summary.PageTokenOnKeysetRoutes, summary.PageTokenOnOffsetRoutes,
			summary.KeysetRoutesNotOffered, summary.KeysetNoNextPageToken, summary.KeysetNeverFollowed,
			summary.KeysetFindingsUndeclared,
		}
		if want := []int{1, 0, 1, 1, 0, 0, 1}; !slices.Equal(got, want) {
			t.Errorf("keyset summary = %v, want %v", got, want)
		}
	})
}

// TestRun_GapsOnly_DropsTheListingsOfClientGosDocuments verifies the same flag
// on the SDK section: the shells client-go writes, whether the collector
// rendered them or left them shells, are a listing of what was read rather
// than work, so the report audit-1to1-paths and CI print leaves both out while
// the full report keeps them and the summary counts every document either way.
func TestRun_GapsOnly_DropsTheListingsOfClientGosDocuments(t *testing.T) {
	root := t.TempDir()
	withDeclarations(t, map[string]silentOwnerDeclaration{})
	stubInputs(t, oneRow, nil, graphqldocs.Result{})
	shell := "query ListWorkItems($fullPath: ID!{{ if .Decls }}, {{ .Decls }}{{ end }}) { x }"
	documents := []graphqldocs.Document{
		assembled(sdkDocument("listWorkItemsQueryShell", "workitems.go", shell), graphqldocs.AssembledByTemplate, shell,
			"t is not a package variable, so the template set it holds is built when a function runs"),
		assembled(sdkDocument("", "terraform_states.go", `query { project(fullPath: "projectFullPath") { name } }`),
			graphqldocs.AssembledByFormat, "query { project(fullPath: %q) { name } }", ""),
	}
	withSDKSeams(t, foundPairings,
		func(string) ([]graphqldocs.Document, error) { return documents, nil },
		func(got []graphqldocs.Document, _ graphqldocs.Options) (graphqldocs.Result, error) {
			return graphqldocs.Result{Documents: got}, nil
		})

	full, _, err := Run(root, Options{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	gaps, _, err := Run(root, Options{GapsOnly: true})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	t.Run("the full report lists both", func(t *testing.T) {
		sdk := decode(t, full).SDKGraphQL
		if len(sdk.Templates) != 1 || len(sdk.Rendered) != 1 {
			t.Errorf("sdk_graphql = %+v, want the shell and the rendering listed", sdk)
		}
	})
	t.Run("the gaps-only report lists neither", func(t *testing.T) {
		sdk := decode(t, gaps).SDKGraphQL
		if len(sdk.Templates) != 0 || len(sdk.Rendered) != 0 {
			t.Errorf("sdk_graphql = %+v, want the listings dropped", sdk)
		}
	})
	t.Run("the summary still counts every document", func(t *testing.T) {
		if got := decode(t, gaps).Summary.SDKGraphQLDocuments; got != 2 {
			t.Errorf("summary counts %d documents, want 2", got)
		}
	})
}

// TestRun_AnEndToEndRecord_AnswersTheObservationQuestionPerAction verifies the
// wiring of the one input that sharpens this dimension's weakest number.
//
// The observation check gates at package grain because nothing on the wire
// names an action, and the number it prints reads far stronger than it is. An
// end-to-end run names one, so when a record is offered the report says which
// actions were themselves seen issuing a request and which ran without issuing
// one. It changes no verdict: the record is a byproduct of a Docker session
// that CI does not schedule, and a gate that failed for its absence would fail
// every push.
func TestRun_AnEndToEndRecord_AnswersTheObservationQuestionPerAction(t *testing.T) {
	root := t.TempDir()
	makeToolsPackage(t, root, "issues")
	withDeclarations(t, map[string]silentOwnerDeclaration{})
	stubInputs(t, oneRow, []requestinventory.Action{
		{ID: "issue.list", Owner: "issues"},
		{ID: "issue.get", Owner: "issues"},
	}, graphqldocs.Result{})
	withE2ERecord(t, func(string) ([]e2ecalls.Record, error) {
		return []e2ecalls.Record{
			dispatchRecordOf("4bf92f3577b34da6a3ce929d0e0e4731", "issue.list", 1, ""),
			dispatchRecordOf("4bf92f3577b34da6a3ce929d0e0e4732", "issue.get", 0, ""),
		}, nil
	})

	content, clean, err := Run(root, Options{E2ECallsDir: "dist/e2e-calls"})
	if err != nil {
		t.Fatalf("Run() error = %v, want nil", err)
	}
	if !clean {
		t.Errorf("the end-to-end record changed the gate's verdict:\n%s", content)
	}
	report := decode(t, content)
	if !report.E2E.Ran {
		t.Fatalf("the report did not read the record: %+v", report.E2E)
	}
	if report.Summary.E2EActionsObserved != 1 || report.Summary.E2EActionsSilent != 1 {
		t.Errorf("summary = %+v, want one action seen issuing and one that ran without", report.Summary)
	}

	t.Run("gaps-only keeps the lead and drops the context", func(t *testing.T) {
		gaps, _, gapsErr := Run(root, Options{GapsOnly: true, E2ECallsDir: "dist/e2e-calls"})
		if gapsErr != nil {
			t.Fatalf("Run() error = %v, want nil", gapsErr)
		}
		observation := decode(t, gaps).E2E
		if len(observation.Issuing) != 0 {
			t.Errorf("the gaps-only report lists %v as issuing, want the observed actions dropped", observation.Issuing)
		}
		if len(observation.Silent) != 1 || observation.Silent[0] != "issue.get" {
			t.Errorf("the gaps-only report lists %v, want the action that ran and issued nothing", observation.Silent)
		}
	})
}

// TestRun_TheDocumentationComparison_RunsWhenAskedFor verifies the switch and
// the root it is handed. A run that does not ask reads no oracle, which is what
// a planted tree without one needs; one that asks reads it under the root the
// run audits, and gates on the endpoints no declaration accounts for. The
// undocumented endpoint stubbed here is declared by nothing, so the gate fails
// and the run that never compared anything passes.
func TestRun_TheDocumentationComparison_RunsWhenAskedFor(t *testing.T) {
	root := t.TempDir()
	makeToolsPackage(t, root, "issues")
	withDeclarations(t, map[string]silentOwnerDeclaration{})
	stubInputs(t, oneRow, []requestinventory.Action{{ID: "issue.list", Owner: "issues"}}, graphqldocs.Result{})
	called := 0
	var askedRoot string
	original := auditEndpoints
	t.Cleanup(func() { auditEndpoints = original })
	auditEndpoints = func(at string, _ []requestinventory.Row) (EndpointCheck, error) {
		called++
		askedRoot = at
		return EndpointCheck{Ran: true, Undocumented: []Endpoint{{Method: "GET", Path: "/nowhere"}}}, nil
	}

	_, cleanWithout, err := Run(root, Options{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if called != 0 {
		t.Errorf("the comparison ran %d time(s) without being asked for, want none", called)
	}
	if !cleanWithout {
		t.Error("the gate failed on a comparison that never ran")
	}

	content, clean, err := Run(root, Options{CheckEndpoints: true})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if called != 1 || askedRoot != root {
		t.Errorf("the comparison ran %d time(s) on %q when asked for, want once on %q", called, askedRoot, root)
	}
	if clean {
		t.Error("an endpoint no declaration accounts for passed the gate")
	}
	summary := decode(t, content).Summary
	if summary.UndocumentedEndpoints != 1 || summary.UndeclaredEndpoints != 1 {
		t.Errorf("summary = %+v, want the endpoint counted as undocumented and undeclared", summary)
	}
	t.Run("the work list keeps it", func(t *testing.T) {
		gaps, _, gapsErr := Run(root, Options{GapsOnly: true, CheckEndpoints: true})
		if gapsErr != nil {
			t.Fatalf("Run() error = %v", gapsErr)
		}
		if found := decode(t, gaps).Endpoints.Undocumented; len(found) != 1 || found[0].Path != "/nowhere" {
			t.Errorf("the gaps-only report lists %+v, want the undeclared endpoint", found)
		}
	})
}

// TestRun_TheCommittedOracle_JudgesEveryRecordedEndpointOffline verifies the
// comparison from the oracle a root commits to the verdict, with nothing
// stubbed between them and no network (issue 1688).
//
// Before the oracle was committed this could not be asked offline at all: the
// run read the page listing from a cache nothing filled, and stopped. The
// planted case is the one that matters, an endpoint the oracle does not spell
// and no declaration answers, which fails the gate naming the endpoint and
// the package that sends it. The documented endpoint passes, a declaration
// answers its endpoint, and a declaration that answers nothing is stale.
func TestRun_TheCommittedOracle_JudgesEveryRecordedEndpointOffline(t *testing.T) {
	issues := requestinventory.Row{Package: "internal/tools/issues", Kind: requestinventory.KindREST, Method: "GET", Path: "/projects/:project_id/issues"}
	widgets := requestinventory.Row{Package: "internal/tools/issues", Kind: requestinventory.KindREST, Method: "GET", Path: "/projects/:project_id/widgets"}
	widgetDeclaration := endpointDeclaration{Shape: "/projects/*/widgets", Category: categoryDocumentedElsewhere, Reason: "documented under doc/user"}
	cases := []struct {
		name         string
		rows         []requestinventory.Row
		declarations []endpointDeclaration
		wantClean    bool
		wantUnnamed  string
		wantStale    string
	}{
		{name: "an endpoint neither the oracle nor a declaration accounts for", rows: []requestinventory.Row{issues, widgets}, wantUnnamed: widgets.Path},
		{name: "the documented endpoint", rows: []requestinventory.Row{issues}, wantClean: true},
		{name: "the declared endpoint", rows: []requestinventory.Row{issues, widgets}, declarations: []endpointDeclaration{widgetDeclaration}, wantClean: true},
		{name: "a declaration that answers nothing", rows: []requestinventory.Row{issues}, declarations: []endpointDeclaration{widgetDeclaration}, wantStale: widgetDeclaration.Shape},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			withPlantedTables(t)
			root := oracleRoot(t, encodeOracle(t, fixtureRef,
				DocumentedEndpoint{Method: "GET", Path: "/projects/:id/issues", Areas: []string{"issues"}}))
			makeToolsPackage(t, root, "issues")
			withDeclarations(t, map[string]silentOwnerDeclaration{})
			stubInputs(t, testCase.rows, []requestinventory.Action{{ID: "issue.list", Owner: "issues"}}, graphqldocs.Result{})
			auditEndpoints = checkEndpoints
			withEndpointDeclarations(t, testCase.declarations)

			content, clean, err := Run(root, Options{CheckEndpoints: true})
			if err != nil {
				t.Fatalf("Run() error = %v, want the endpoints judged", err)
			}

			report := decode(t, content)
			if clean != testCase.wantClean {
				t.Errorf("clean = %t, want %t: %+v", clean, testCase.wantClean, report.Summary)
			}
			var unnamed []Endpoint
			for _, endpoint := range report.Endpoints.Undocumented {
				if !endpoint.declared() {
					unnamed = append(unnamed, endpoint)
				}
			}
			switch {
			case testCase.wantUnnamed == "" && len(unnamed) != 0:
				t.Errorf("undeclared = %+v, want none", unnamed)
			case testCase.wantUnnamed != "" && (len(unnamed) != 1 || unnamed[0].Path != testCase.wantUnnamed || !slices.Equal(unnamed[0].Packages, []string{"internal/tools/issues"})):
				t.Errorf("undeclared = %+v, want %s named with the package that sends it", unnamed, testCase.wantUnnamed)
			}
			stale := report.StaleDeclarations
			if (testCase.wantStale == "") != (len(stale) == 0) || (testCase.wantStale != "" && !strings.HasPrefix(stale[0], testCase.wantStale+" ")) {
				t.Errorf("stale = %v, want %q named", stale, testCase.wantStale)
			}
		})
	}
}

// TestRun_ADeclaredEndpoint_PassesAndIsNotWork verifies the other half of the
// endpoint gate: a shape the declaration table accounts for is reported with
// its reason, kept out of the work list, and does not fail the run.
func TestRun_ADeclaredEndpoint_PassesAndIsNotWork(t *testing.T) {
	root := t.TempDir()
	makeToolsPackage(t, root, "issues")
	withDeclarations(t, map[string]silentOwnerDeclaration{})
	stubInputs(t, oneRow, []requestinventory.Action{{ID: "issue.list", Owner: "issues"}}, graphqldocs.Result{})
	original := auditEndpoints
	t.Cleanup(func() { auditEndpoints = original })
	withEndpointDeclarations(t, []endpointDeclaration{
		{Shape: "/orbit/...", Category: categoryUndocumentedAPI, Reason: "experimental and documented nowhere"},
	})
	auditEndpoints = func(string, []requestinventory.Row) (EndpointCheck, error) {
		found, unused := classifyUndocumented([]Endpoint{{Method: "GET", Path: "/orbit/status"}})
		return EndpointCheck{Ran: true, Undocumented: found, UnusedDeclarations: unused}, nil
	}

	content, clean, err := Run(root, Options{CheckEndpoints: true})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	report := decode(t, content)

	if !clean {
		t.Errorf("a declared endpoint failed the gate: %+v", report.Summary)
	}
	if len(report.Endpoints.Undocumented) != 1 || report.Endpoints.Undocumented[0].Category != categoryUndocumentedAPI {
		t.Errorf("undocumented = %+v, want the declaration's category on it", report.Endpoints.Undocumented)
	}
	gaps, _, err := Run(root, Options{GapsOnly: true, CheckEndpoints: true})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if found := decode(t, gaps).Endpoints.Undocumented; len(found) != 0 {
		t.Errorf("the gaps-only report lists %+v, want a declared endpoint dropped", found)
	}
}

// TestRun_ADeclarationThatMatchesNothing_IsAFinding verifies that an endpoint
// declaration outlives nothing: once the documentation spells the endpoint out,
// or nothing issues it any more, the excuse left behind is itself reported.
func TestRun_ADeclarationThatMatchesNothing_IsAFinding(t *testing.T) {
	root := t.TempDir()
	makeToolsPackage(t, root, "issues")
	withDeclarations(t, map[string]silentOwnerDeclaration{})
	stubInputs(t, oneRow, []requestinventory.Action{{ID: "issue.list", Owner: "issues"}}, graphqldocs.Result{})
	original := auditEndpoints
	t.Cleanup(func() { auditEndpoints = original })
	auditEndpoints = func(string, []requestinventory.Row) (EndpointCheck, error) {
		return EndpointCheck{Ran: true, UnusedDeclarations: []string{"/orbit/..."}}, nil
	}

	content, clean, err := Run(root, Options{CheckEndpoints: true})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if clean {
		t.Error("a declaration that accounts for nothing passed the gate")
	}
	if stale := decode(t, content).StaleDeclarations; len(stale) != 1 || !strings.Contains(stale[0], "/orbit/...") {
		t.Errorf("stale = %v, want the unused declaration named", stale)
	}
}

// TestRun_TheNestedKeysAPartLeavesOut_AreCountedApartFromTheTopLevel verifies
// the three figures the summary gives the reverse comparison one level down,
// which a reader weighs the nested list by: how many keys the part under
// head_widget sends that it does not publish, how many of them a declaration
// answers, and how many the client-go struct under the same key does not carry
// either. The widget also sends a top-level key it does not publish, so each
// figure differs from its top-level twin, and the three differ from one
// another.
func TestRun_TheNestedKeysAPartLeavesOut_AreCountedApartFromTheTopLevel(t *testing.T) {
	pairing := structs.Pairings{
		ClientGoDir: "/client-go",
		Outputs: []structs.OutputPairing{{
			Package: "widgets", MCPType: "Output", SDKType: "Widget", SDKNested: map[string][]string{"head_widget": {"archived"}},
		}},
	}
	stubTypeGrainInputs(t, pairing, nil, widgetRoutes)
	declaredUnsurfaced = []sentDeclaration{{
		Package: "internal/tools/widgets", Type: "PartOutput", Under: "head_widget", Entity: widgetPartEntity, Field: "archived",
		Category: categoryCompactRow, Reason: "the part leaves it to the widget action",
	}}
	root := recordIn(t, map[string]response{"GET /api/v4/widgets": {
		Entity:   widgetEntity,
		Response: []string{"head_widget", "id", "title"},
		Nested:   map[string][]string{"head_widget": {"archived", "color", "id", "state"}},
	}})
	writeToolsPackage(t, root, "widgets", widgetListSource)
	withDeclarations(t, map[string]silentOwnerDeclaration{})
	stubInputs(t, nil, nil, graphqldocs.Result{})

	content, _, err := Run(root, Options{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	summary := decode(t, content).Summary
	top := [3]int{summary.TypedUnsurfacedFields, summary.TypedUnsurfacedDeclared, summary.TypedUnsurfacedNotInSDK}
	nested := [3]int{summary.TypedNestedUnsurfaced, summary.TypedNestedSentDeclared, summary.TypedNestedNotInSDK}
	if top != [3]int{1, 0, 1} || nested != [3]int{3, 1, 2} {
		t.Errorf("top level = %v, nested = %v (fields, declared, not in client-go); want [1 0 1] and [3 1 2]", top, nested)
	}
}

// TestRun_ASentFieldNoDeclarationAnswers_FailsTheGate holds the package grain
// of the sent comparison to the gate it joined (issue 1688): the widget list
// sends a title the widgets package publishes nowhere, which is a finding
// somebody has to decide about, and the run fails until a declaration answers
// it.
//
// The planted finding is the shape the real tree carried unnoticed: four
// packages read GET /version to choose a route, and the fourteen keys of the
// metadata they publish nowhere stood as findings while the gate passed. The
// two correct cases are the declaration that answers it, which passes, and a
// second declaration beside it that answers nothing, which is stale.
func TestRun_ASentFieldNoDeclarationAnswers_FailsTheGate(t *testing.T) {
	answer := sentDeclaration{
		Package: "internal/tools/widgets", Entity: widgetEntity, Field: "title",
		Category: categoryReadForItsOwnUse, Reason: "the package reads the list to count the widgets",
	}
	gone := sentDeclaration{
		Package: "internal/tools/widgets", Entity: widgetEntity, Field: "tint",
		Category: categoryReadForItsOwnUse, Reason: "a key the entity no longer sends",
	}
	cases := []struct {
		name           string
		declarations   []sentDeclaration
		wantClean      bool
		wantUndeclared int
		wantStale      int
	}{
		{name: "a field no declaration answers", wantUndeclared: 1},
		{name: "the field a declaration answers", declarations: []sentDeclaration{answer}, wantClean: true},
		{name: "a declaration that answers nothing", declarations: []sentDeclaration{answer, gone}, wantStale: 1},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			withPlantedTables(t)
			declaredUnsurfaced = testCase.declarations
			root := recordIn(t, map[string]response{"GET /api/v4/widgets": {
				Entity:   widgetEntity,
				Response: []string{"head_widget", "id", "title"},
			}})
			writeToolsPackage(t, root, "widgets", widgetListSource)
			withDeclarations(t, map[string]silentOwnerDeclaration{})
			stubInputs(t, []requestinventory.Row{
				{Package: "internal/tools/widgets", Kind: requestinventory.KindREST, Method: "GET", Path: "/widgets"},
			}, nil, graphqldocs.Result{})

			content, clean, err := Run(root, Options{})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}

			summary := decode(t, content).Summary
			if clean != testCase.wantClean {
				t.Errorf("clean = %t, want %t: %+v", clean, testCase.wantClean, summary)
			}
			got := [4]int{summary.UnsurfacedFields, summary.UnsurfacedDeclared, summary.UnsurfacedUndeclared, summary.StaleDeclarations}
			if want := [4]int{1, 1 - testCase.wantUndeclared, testCase.wantUndeclared, testCase.wantStale}; got != want {
				t.Errorf("sent counts = %v (fields, declared, undeclared, stale), want %v", got, want)
			}
		})
	}
}

// TestRun_AnInputItCannotRead_Fails verifies that every way the audit fails to
// run at all is reported as an error, never as a tree with nothing wrong with
// it.
func TestRun_AnInputItCannotRead_Fails(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(t *testing.T)
		want    string
	}{
		{
			name: "no committed inventory",
			arrange: func(t *testing.T) {
				t.Helper()
				original := readInventory
				t.Cleanup(func() { readInventory = original })
				readInventory = func(string) (requestinventory.Inventory, error) {
					return requestinventory.Inventory{}, errors.New("read the request inventory: no such file")
				}
			},
			want: "read the request inventory",
		},
		{
			name: "a catalog that will not build",
			arrange: func(t *testing.T) {
				t.Helper()
				original := catalogActions
				t.Cleanup(func() { catalogActions = original })
				catalogActions = func() ([]requestinventory.Action, error) { return nil, errors.New("catalog is broken") }
			},
			want: "build action catalog",
		},
		{
			name: "source the document audit cannot read",
			arrange: func(t *testing.T) {
				t.Helper()
				original := auditGraphQL
				t.Cleanup(func() { auditGraphQL = original })
				auditGraphQL = func(graphqldocs.Options) (graphqldocs.Result, error) {
					return graphqldocs.Result{}, errors.New("load packages")
				}
			},
			want: "read the GraphQL documents",
		},
		{
			name: "a documentation oracle it cannot read",
			arrange: func(t *testing.T) {
				t.Helper()
				original := auditEndpoints
				t.Cleanup(func() { auditEndpoints = original })
				auditEndpoints = func(string, []requestinventory.Row) (EndpointCheck, error) {
					return EndpointCheck{}, errors.New("no such file")
				}
			},
			want: "compare the recorded endpoints",
		},
		{
			// A run that names a shard directory asked for the per-action
			// answer, and one that cannot be read gives it none. It used to
			// exit 0 with the reason inside the report (issue 1688).
			name: "an end-to-end record it cannot read",
			arrange: func(t *testing.T) {
				t.Helper()
				withE2ERecord(t, func(string) ([]e2ecalls.Record, error) {
					return nil, errors.New("read shard directory dist/e2e-calls: no such file or directory")
				})
			},
			want: "read the end-to-end call record",
		},
		{
			name: "a report that will not marshal",
			arrange: func(t *testing.T) {
				t.Helper()
				original := marshalIndent
				t.Cleanup(func() { marshalIndent = original })
				marshalIndent = func(any, string, string) ([]byte, error) { return nil, errors.New("no") }
			},
			want: "marshal report",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			root := t.TempDir()
			makeToolsPackage(t, root, "issues")
			withDeclarations(t, map[string]silentOwnerDeclaration{})
			stubInputs(t, oneRow, []requestinventory.Action{{ID: "issue.list", Owner: "issues"}}, graphqldocs.Result{})
			// Every input is asked for and every one but the case's own
			// answers, so the error is the one the case planted.
			withE2ERecord(t, func(string) ([]e2ecalls.Record, error) { return nil, nil })
			testCase.arrange(t)

			content, clean, err := Run(root, Options{CheckEndpoints: true, E2ECallsDir: "dist/e2e-calls"})

			if err == nil {
				t.Fatalf("Run() error = nil, want one naming %q", testCase.want)
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Errorf("Run() error = %q, want it to name %q", err, testCase.want)
			}
			if content != nil || clean {
				t.Errorf("Run() = %q/%v, want nothing and a failed gate", content, clean)
			}
		})
	}
}

// recordingDirEnv is internal/testutil.InventoryDirEnv, spelled again rather
// than imported: that package embeds the pinned GraphQL schema and
// net/http/httptest, and this test needs one string from it. The same reason
// keeps cmd/gen_request_inventory from importing it.
const recordingDirEnv = "GITLAB_MCP_TEST_INVENTORY_DIR"

// TestRun_TheRealTree_PassesItsOwnGate verifies the dimension against this
// repository, which is the only case that can catch an input this scope reads
// wrongly: a committed inventory it cannot parse, a catalog owner it cannot
// map, or a declaration table that has drifted from the tree.
//
// It skips while the suite is being run to record a new inventory, because the
// committed one is then the output under construction rather than an input to
// judge. Without that, adding a domain package deadlocked its own fix: the
// suite failed here because the committed inventory did not know the package
// yet, and `make gen-request-inventory` stops at the failing suite before it
// ever merges the shards that would have taught it. The gate itself still runs
// in `make audit-1to1-paths`, in `make analyze` and in CI.
//
// It is also deferred below a stack's top, where the committed inventory is
// stale on purpose: a layer that adds a domain package would otherwise fail
// here on a package the inventory refreshed at the top has not recorded yet.
func TestRun_TheRealTree_PassesItsOwnGate(t *testing.T) {
	freshness.SkipIfDeferred(t)
	if dir := os.Getenv(recordingDirEnv); dir != "" {
		t.Skipf("%s=%s: the committed inventory is being regenerated by this very run", recordingDirEnv, dir)
	}

	content, clean, err := Run(repoRoot(t), Options{CheckEndpoints: true})
	if err != nil {
		t.Fatalf("Run() error = %v, want the real tree audited", err)
	}
	report := decode(t, content)
	if !clean {
		t.Errorf("the repository fails its own R-PATH gate: %+v\nsilent owners: %+v\nrefusals: %+v\nstale: %v",
			report.Summary, report.SilentOwners, report.GraphQLRefusals, report.StaleDeclarations)
	}
	if report.Summary.CatalogActions == 0 || report.Summary.InventoryRows == 0 || report.Summary.GraphQLDocuments == 0 {
		t.Errorf("summary = %+v, want all three inputs to have been read", report.Summary)
	}
	// The endpoint comparison has to have read the committed oracle for its
	// declarations to have been judged at all, which is what nothing did while
	// it needed the network.
	endpoints := report.Endpoints
	if !endpoints.Ran || endpoints.Oracle != DocEndpointsFile || endpoints.DocumentedEndpoints == 0 || endpoints.RecordedEndpoints == 0 {
		t.Errorf("endpoints = ran %t, oracle %q, %d documented, %d recorded; want the committed oracle read against the inventory",
			endpoints.Ran, endpoints.Oracle, endpoints.DocumentedEndpoints, endpoints.RecordedEndpoints)
	}
	// Every package-grain sent finding is answered, and the gate is what
	// holds that now, so the two figures request-paths.md quotes as equal are.
	if sent := report.Summary; sent.UnsurfacedFields == 0 || sent.UnsurfacedFields != sent.UnsurfacedDeclared {
		t.Errorf("sent = %d fields, %d declared; want every finding answered", sent.UnsurfacedFields, sent.UnsurfacedDeclared)
	}
	// The floor counts an action as accounted for when its owner recorded
	// something or when its owner's silence is declared, rather than by
	// observation alone. Measured the other way it sat sixteen actions above
	// today's number, so declaring one more package the size of adminspecs
	// would have failed this test for doing exactly what the declaration table
	// is for.
	accounted := report.Summary.ActionsObserved + report.Summary.ActionsSilent - report.Summary.UndeclaredActions
	if accounted*10 < report.Summary.CatalogActions*9 {
		t.Errorf("only %d of %d catalog actions are owned by a package that recorded a request or declared why it did not; the recording has regressed",
			accounted, report.Summary.CatalogActions)
	}
	// The keyset half has to have run for its route declarations to have been
	// held to the tree at all, and the summary quotes its findings: each
	// figure is the count of the findings it names.
	keyset := report.Pagination.Keyset
	if !keyset.Ran || keyset.Offering == 0 || keyset.OnKeyset == 0 {
		t.Errorf("keyset half = ran %t, %d offering page_token, %d on keyset routes; want it run over the catalog",
			keyset.Ran, keyset.Offering, keyset.OnKeyset)
	}
	problems := map[string]int{}
	for _, finding := range keyset.Findings {
		problems[finding.Problem]++
	}
	summary := report.Summary
	got := []int{
		summary.PageTokenActions, summary.PageTokenOnKeysetRoutes, summary.PageTokenOnOffsetRoutes,
		summary.KeysetRoutesNotOffered, summary.KeysetNoNextPageToken, summary.KeysetNeverFollowed,
		summary.KeysetFindingsUndeclared,
	}
	want := []int{
		keyset.Offering, keyset.OnKeyset, problems[keysetOnOffsetRoute],
		problems[keysetNotOffered], problems[keysetNoNextPageToken], problems[keysetNeverFollowed],
		keyset.undeclared(),
	}
	if !slices.Equal(got, want) {
		t.Errorf("keyset summary = %v, want the counts of the findings it names, %v", got, want)
	}
}
