// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// argumentSchema offers arguments wherever a document can pass one: a root
// field, a nested connection beside its paging, a list of input objects, and
// an input object under an input object.
const argumentSchema = `
type Query {
  project(fullPath: ID!, archived: Boolean): Project
  search(filters: [FilterInput!]): Project
}

input FilterInput { key: String! negated: Boolean }

type Project {
  id: ID!
  issues(first: Int, after: String, last: Int, before: String, state: String, search: String): IssueConnection
  sha(format: String): String
}

type IssueConnection { nodes: [Issue!] }
type Issue { id: ID! }

type Mutation { edit(input: EditInput!): EditPayload }
input EditInput { clientMutationId: String id: ID! title: String nested: NestedInput }
input NestedInput { ref: ID position: Int }
type EditPayload { errors: [String!]! project: Project }
`

// argumentsFixture sends every form an argument takes: a variable, a literal,
// a list of input objects, an input object under another, an input object
// passed whole as a variable, and an argument one document passes and its
// sibling leaves out. Both fragments are reached, one inline.
const argumentsFixture = `package sent

import "fixture/gql"

const first = @@
query($path: ID!) {
  project(fullPath: $path) {
    ... on Project { issues(first: 20, state: "opened") { nodes { id } } }
    ...Bits
  }
}
fragment Bits on Project { id sha }
@@

const second = @@
query { search(filters: [{key: "a"}]) { id sha(format: "SHORT") } }
@@

const edit = @@
mutation { edit(input: {id: "1", nested: {ref: "2"}}) { errors } }
@@

const editWhole = @@
mutation($input: EditInput!) { edit(input: $input) { errors } }
@@

type projectResponse struct {
	Data struct {
		Project *struct {
			ID     string  @@json:"id"@@
			SHA    *string @@json:"sha"@@
			Issues *struct {
				Nodes []struct{ ID string @@json:"id"@@ } @@json:"nodes"@@
			} @@json:"issues"@@
		} @@json:"project"@@
	} @@json:"data"@@
}

type searchResponse struct {
	Data struct {
		Search *struct {
			ID  string  @@json:"id"@@
			SHA *string @@json:"sha"@@
		} @@json:"search"@@
	} @@json:"data"@@
}

type editResponse struct {
	Data struct {
		Edit *struct{ Errors []string @@json:"errors"@@ } @@json:"edit"@@
	} @@json:"data"@@
}

func send(service gql.Service) {
	var project projectResponse
	var search searchResponse
	var one, two editResponse
	_, _ = service.Do(gql.GraphQLQuery{Query: first}, &project)
	_, _ = service.Do(gql.GraphQLQuery{Query: second}, &search)
	_, _ = service.Do(gql.GraphQLQuery{Query: edit}, &one)
	_, _ = service.Do(gql.GraphQLQuery{Query: editWhole}, &two)
}
`

// argumentsLeftOut is every argument the fixture leaves out, in the order the
// run reports them. Neither the paging of the connection nor the mutation's
// clientMutationId is one, nor is sha's format, which a sibling passes, nor
// any field of the input object passed whole.
var argumentsLeftOut = []string{
	"EditInput.title",
	"FilterInput.negated",
	"NestedInput.position",
	"Project.issues(search)",
	"Query.project(archived)",
}

// answeringAll declares every argument the fixture leaves out.
func answeringAll() []argumentDeclaration {
	return []argumentDeclaration{
		{Package: "fixture/sent", SchemaType: "Query", Field: "project", Argument: "archived", Category: categoryLookup, Reason: "the project is named"},
		{Package: "fixture/sent", SchemaType: "Project", Field: "issues", Argument: declaredSegment, Category: categoryLookup, Reason: "a count"},
		{Package: "fixture/sent", SchemaType: declaredSegment, Argument: declaredSegment, Category: categoryOtherWrite, Reason: "the rest"},
	}
}

// runArguments runs the audit over the fixture with the declarations given and
// returns its status, both streams and the report it wrote.
func runArguments(t *testing.T, verbose bool, declarations []argumentDeclaration) (status int, stdout, stderr string, report sentReport) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sent.json")
	var out, errOut bytes.Buffer
	status = run(auditRun{
		dir:                  fixtureModule(t, map[string]string{"sent": argumentsFixture}),
		patterns:             []string{"./..."},
		schemaPath:           schemaFile(t, argumentSchema),
		reportPath:           path,
		verbose:              verbose,
		argumentDeclarations: declarations,
	}, &out, &errOut)
	content, err := os.ReadFile(path) //#nosec G304 -- a path this test wrote
	if err != nil {
		t.Fatalf("read the report: %v; stdout:\n%s\nstderr:\n%s", err, out.String(), errOut.String())
	}
	if decoded := json.Unmarshal(content, &report); decoded != nil {
		t.Fatalf("decode the report: %v", decoded)
	}
	return status, out.String(), errOut.String(), report
}

// TestRun_Arguments_UndeclaredOneFailsTheRun verifies the whole walk: every
// argument the schema offers where a document could pass it, and that no
// document of the package does, is named once and fails the run, and nothing
// else is.
func TestRun_Arguments_UndeclaredOneFailsTheRun(t *testing.T) {
	status, stdout, stderr, report := runArguments(t, false, nil)

	if status != 1 {
		t.Fatalf("run() = %d, want 1; stdout:\n%s\nstderr:\n%s", status, stdout, stderr)
	}
	places := make([]string, 0, len(report.Arguments))
	for _, gap := range report.Arguments {
		places = append(places, gap.place())
	}
	if !slices.Equal(places, argumentsLeftOut) {
		t.Errorf("the report holds %q, want %q", places, argumentsLeftOut)
	}
	// The report a reader opens after such a run says what failed it.
	if gating := report.Check.Gating; !strings.Contains(gating, "fails the run in every package") || !strings.Contains(gating, "argument_declarations.go") {
		t.Errorf("report check gating = %q, want it to say that an undeclared argument fails the run and what answers it", gating)
	}
	for _, want := range []string{
		"sent Project.issues(search), a String: GitLab takes it in first (sent/sent.go:",
		"sent EditInput.title, a String: GitLab takes it in edit (sent/sent.go:",
		"0 stale declaration(s), 5 argument(s) no document passes and nothing declares (",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr lacks %q:\n%s", want, stderr)
			}
		})
	}
}

// TestRun_Arguments_Declared_PassAndAreListedUnderVerbose verifies that a
// table answering every argument lets the run pass, with the count on its
// summary and each answer listed with its reason under -v alone.
func TestRun_Arguments_Declared_PassAndAreListedUnderVerbose(t *testing.T) {
	const answer = "    declared  sent Query.project(archived), a Boolean: GitLab takes it in first ("
	for _, testCase := range []struct {
		name    string
		verbose bool
	}{{"quiet", false}, {"verbose", true}} {
		t.Run(testCase.name, func(t *testing.T) {
			status, stdout, stderr, report := runArguments(t, testCase.verbose, answeringAll())

			if status != 0 || stderr != "" {
				t.Fatalf("run() = %d, want 0 and nothing on stderr; stderr:\n%s", status, stderr)
			}
			if !strings.Contains(stdout, ", 5 argument(s) left out, every one declared (") {
				t.Errorf("stdout lacks the count of the arguments left out:\n%s", stdout)
			}
			if listed := strings.Contains(stdout, answer) && strings.Contains(stdout, "              the project is named\n"); listed != testCase.verbose {
				t.Errorf("the answers are listed = %t, want %t:\n%s", listed, testCase.verbose, stdout)
			}
			for _, gap := range report.Arguments {
				if !gap.declared() {
					t.Errorf("%s is reported with no answer", gap.place())
				}
			}
		})
	}
}

// TestRun_Arguments_StaleDeclaration_FailsTheRun verifies that a declaration
// for an argument a document passes is named with its file and fails the run,
// in the report as on stderr.
func TestRun_Arguments_StaleDeclaration_FailsTheRun(t *testing.T) {
	stale := argumentDeclaration{Package: "fixture/sent", SchemaType: "Project", Field: "issues", Argument: "state", Category: categoryLookup, Reason: "passed"}
	status, _, stderr, report := runArguments(t, false, append([]argumentDeclaration{stale}, answeringAll()...))

	if status != 1 {
		t.Errorf("run() = %d, want 1", status)
	}
	if want := "argument_declarations.go: fixture/sent Project.issues(state) is declared as an argument no document passes"; !strings.Contains(stderr, want) {
		t.Errorf("stderr lacks %q:\n%s", want, stderr)
	}
	if !slices.Equal(report.UnusedDeclarations, []string{"fixture/sent Project.issues(state)"}) {
		t.Errorf("the report names %q as unused, want the one stale declaration", report.UnusedDeclarations)
	}
}

// TestRunSDK_Arguments_AreFiledUnderTheServiceAndHeldToTheirTable verifies
// the client-go half asks the same question: an argument a reached document
// leaves out fails the run until the service's table answers it, and is
// written to the report. An argument a function nothing reaches leaves out
// is not asked about.
func TestRunSDK_Arguments_AreFiledUnderTheServiceAndHeldToTheirTable(t *testing.T) {
	sdl := strings.Replace(sdkSchema, "project(fullPath: ID!)", "project(fullPath: ID!, archived: Boolean)", 1)
	if sdl == sdkSchema {
		t.Fatal("the client-go schema declares no project field to give an argument")
	}
	answers := []argumentDeclaration{
		{Package: "fixture/sdk.ProjectsService", SchemaType: "Query", Field: "project", Argument: "archived", Category: categoryLookup, Reason: "the project is named"},
		{Package: "fixture/sdk", SchemaType: "Query", Field: "project", Argument: "archived", Category: categoryLookup, Reason: "the project is named"},
	}
	for _, testCase := range []struct {
		name      string
		arguments []argumentDeclaration
		status    int
		want      string
	}{
		{"undeclared", nil, 1, "sdk.ProjectsService Query.project(archived), a Boolean: GitLab takes it in getProject ("},
		{"declared", answers, 0, " and 2 argument(s), every one declared ("},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			tables := sdkDeclared
			tables.arguments = testCase.arguments
			path := filepath.Join(t.TempDir(), "sdk.json")
			var out, errOut bytes.Buffer
			status := runSDK(auditRun{
				dir: sdkFixtureRoot(t, "", "callers"), patterns: []string{"./callers/..."}, schemaPath: schemaFile(t, sdl),
				reportPath: path, sdk: true, sdkDeclarations: tables,
			}, &out, &errOut)

			if status != testCase.status || !strings.Contains(out.String()+errOut.String(), testCase.want) {
				t.Errorf("runSDK() = %d, want %d and %q; stdout:\n%s\nstderr:\n%s", status, testCase.status, testCase.want, out.String(), errOut.String())
			}
			content, err := os.ReadFile(path) //#nosec G304 -- a path this test wrote
			if err != nil {
				t.Fatalf("read the report: %v", err)
			}
			var report sdkReport
			if decoded := json.Unmarshal(content, &report); decoded != nil || len(report.Arguments) != 2 {
				t.Errorf("the report holds %d argument(s) (%v), want one for each of the two units", len(report.Arguments), decoded)
			}
		})
	}
}
